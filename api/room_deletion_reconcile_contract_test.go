package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/models"
	"terraria-panel/roomcoord"
)

type roomDeletionReconcileStorage struct {
	roomExists bool
}

type countingRoomDeletionReconcileStorage struct {
	roomDeletionReconcileStorage
	lookups *int
}

func (storage countingRoomDeletionReconcileStorage) GetByID(id int) (*models.Room, error) {
	*storage.lookups++
	return storage.roomDeletionReconcileStorage.GetByID(id)
}

func (storage roomDeletionReconcileStorage) GetAll() ([]models.Room, error) {
	return nil, nil
}

func (storage roomDeletionReconcileStorage) GetByID(id int) (*models.Room, error) {
	if !storage.roomExists {
		return nil, nil
	}
	return &models.Room{ID: id, Name: "crash-recovery", ServerType: "tshock"}, nil
}

func (roomDeletionReconcileStorage) Create(*models.Room) error           { return nil }
func (roomDeletionReconcileStorage) Update(*models.Room) error           { return nil }
func (roomDeletionReconcileStorage) Delete(int) error                    { return nil }
func (roomDeletionReconcileStorage) UpdateStatus(int, string, int) error { return nil }
func (roomDeletionReconcileStorage) UpdateAdminToken(int, string) error  { return nil }

func TestRoomDeletionCrashRestartHelper(t *testing.T) {
	mode := os.Getenv("GO_ROOM_DELETE_CRASH_HELPER")
	if mode == "" {
		return
	}
	dataDir := os.Getenv("GO_ROOM_DELETE_CRASH_DATA")
	roomID, err := strconv.Atoi(os.Getenv("GO_ROOM_DELETE_CRASH_ROOM_ID"))
	if err != nil || roomID <= 0 || dataDir == "" {
		fmt.Fprintln(os.Stderr, "invalid crash helper environment")
		os.Exit(2)
	}
	config.DataDir = dataDir
	config.LogsDir = filepath.Join(dataDir, "logs")
	if err := roomcoord.ConfigureProcessLockDirectory(filepath.Join(dataDir, ".room-locks")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(11)
	}

	switch mode {
	case "hold-namespace":
		unlock, lockErr := lockRoomDeletionNamespace()
		if lockErr != nil {
			fmt.Fprintln(os.Stderr, lockErr)
			os.Exit(12)
		}
		defer unlock()
		_, _ = fmt.Fprintln(os.Stdout, "locked")
		_, _ = bufio.NewReader(os.Stdin).ReadByte()
	case "stage-first-crash":
		oldRename := roomDeletionRename
		roomDeletionRename = func(original, staged string) error {
			err := os.Rename(original, staged)
			if err == nil && strings.Contains(staged, roomDeletionPayloadSuffix) {
				os.Exit(86)
			}
			return err
		}
		deletion, createErr := newRoomDeletionTransaction(roomID)
		if createErr != nil {
			fmt.Fprintln(os.Stderr, createErr)
			os.Exit(3)
		}
		if stageErr := stageRoomDeletionArtifacts(deletion, roomID); stageErr != nil {
			fmt.Fprintln(os.Stderr, stageErr)
			os.Exit(4)
		}
		roomDeletionRename = oldRename
		os.Exit(5)
	case "stage-complete-crash":
		deletion, createErr := newRoomDeletionTransaction(roomID)
		if createErr != nil {
			fmt.Fprintln(os.Stderr, createErr)
			os.Exit(6)
		}
		if stageErr := stageRoomDeletionArtifacts(deletion, roomID); stageErr != nil {
			fmt.Fprintln(os.Stderr, stageErr)
			os.Exit(7)
		}
		os.Exit(87)
	case "restart-room-exists", "restart-room-absent":
		report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{
			roomExists: mode == "restart-room-exists",
		})
		if reconcileErr != nil {
			fmt.Fprintln(os.Stderr, reconcileErr)
			os.Exit(8)
		}
		if len(report.CleanupPending) != 0 {
			fmt.Fprintf(os.Stderr, "cleanup still pending: %#v\n", report.CleanupPending)
			os.Exit(9)
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown crash helper mode")
		os.Exit(10)
	}
}

func TestRoomDeletionReconciliationWaitsForIndependentNamespaceOwner(t *testing.T) {
	dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
	lockDirectory := filepath.Join(dataDir, ".room-locks")
	if err := roomcoord.ConfigureProcessLockDirectory(lockDirectory); err != nil {
		t.Fatalf("configure parent deletion process lock: %v", err)
	}
	t.Cleanup(func() { _ = roomcoord.ConfigureProcessLockDirectory("") })

	root := roomDeletionRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatalf("create deletion root: %v", err)
	}
	transactionID := fmt.Sprintf("room-%d-%024x", roomID, 1)
	orphanPayload := filepath.Join(root, transactionID+roomDeletionPayloadSuffix)
	if err := os.Mkdir(orphanPayload, 0700); err != nil {
		t.Fatalf("create in-flight empty payload: %v", err)
	}

	command := exec.Command(os.Args[0], "-test.run=^TestRoomDeletionCrashRestartHelper$", "--")
	command.Env = append(os.Environ(),
		"GO_ROOM_DELETE_CRASH_HELPER=hold-namespace",
		"GO_ROOM_DELETE_CRASH_DATA="+dataDir,
		"GO_ROOM_DELETE_CRASH_ROOM_ID="+strconv.Itoa(roomID),
	)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatalf("create namespace helper stdout: %v", err)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatalf("create namespace helper stdin: %v", err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("start namespace helper: %v", err)
	}
	cleanupHelper := true
	t.Cleanup(func() {
		if cleanupHelper {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("namespace helper did not acquire lock: line=%q err=%v", line, err)
	}

	type reconcileResult struct {
		report RoomDeletionReconcileReport
		err    error
	}
	reconciled := make(chan reconcileResult, 1)
	go func() {
		report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: false})
		reconciled <- reconcileResult{report: report, err: reconcileErr}
	}()
	select {
	case result := <-reconciled:
		t.Fatalf("reconciliation bypassed independent namespace owner: report=%#v err=%v", result.report, result.err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Stat(orphanPayload); err != nil {
		t.Fatalf("in-flight payload changed while namespace owner was active: %v", err)
	}

	if _, err := stdin.Write([]byte{'x'}); err != nil {
		t.Fatalf("release namespace helper: %v", err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("namespace helper failed: %v", err)
	}
	cleanupHelper = false
	select {
	case result := <-reconciled:
		if result.err != nil || result.report.Restored != 0 || result.report.Purged != 0 || len(result.report.CleanupPending) != 0 {
			t.Fatalf("reconciliation after namespace release: report=%#v err=%v", result.report, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reconciliation did not resume after namespace owner exited")
	}
	if _, err := os.Stat(orphanPayload); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty orphan payload was not cleaned after namespace release: %v", err)
	}
}

func TestRunningPeerRecoversCrashedDeleteBeforeNextMutation(t *testing.T) {
	testCases := []struct {
		name       string
		roomExists bool
		lifecycle  bool
	}{
		{name: "lifecycle rollback when row exists", roomExists: true, lifecycle: true},
		{name: "mutation purge when row is absent", roomExists: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
			if err := roomcoord.ConfigureProcessLockDirectory(filepath.Join(dataDir, ".room-locks")); err != nil {
				t.Fatalf("configure running peer process lock: %v", err)
			}
			t.Cleanup(func() { _ = roomcoord.ConfigureProcessLockDirectory("") })
			oldStorage := roomStorage
			roomStorage = roomDeletionReconcileStorage{roomExists: testCase.roomExists}
			t.Cleanup(func() { roomStorage = oldStorage })

			runRoomDeletionCrashHelper(t, dataDir, roomID, "stage-complete-crash", 87)
			assertExternalRoomDeletionJournal(t, dataDir)
			var (
				unlock func()
				err    error
			)
			if testCase.lifecycle {
				unlock, err = roomcoord.AcquireLifecycle(roomID)
			} else {
				unlock, err = roomcoord.AcquireMutation(roomID)
			}
			if err != nil {
				t.Fatalf("running peer mutation did not recover crashed DELETE: %v", err)
			}
			unlock()

			if testCase.roomExists {
				for path, want := range artifacts {
					got, readErr := os.ReadFile(path)
					if readErr != nil || string(got) != string(want) {
						t.Fatalf("running peer did not restore %s: got=%q err=%v", path, got, readErr)
					}
				}
			} else {
				for path := range artifacts {
					if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf("running peer recreated committed-delete artifact %s: %v", path, statErr)
					}
				}
			}
			assertNoRoomDeletionTransactionFiles(t, dataDir)
		})
	}
}

func TestRunningPeerFailsClosedWhenCrashedDeleteCannotRecover(t *testing.T) {
	dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
	if err := roomcoord.ConfigureProcessLockDirectory(filepath.Join(dataDir, ".room-locks")); err != nil {
		t.Fatalf("configure running peer process lock: %v", err)
	}
	t.Cleanup(func() { _ = roomcoord.ConfigureProcessLockDirectory("") })
	oldStorage := roomStorage
	roomStorage = roomDeletionReconcileStorage{roomExists: true}
	t.Cleanup(func() { roomStorage = oldStorage })
	runRoomDeletionCrashHelper(t, dataDir, roomID, "stage-complete-crash", 87)

	injected := errors.New("injected running-peer restore failure")
	oldRename := roomDeletionRename
	roomDeletionRename = func(string, string) error { return injected }
	t.Cleanup(func() { roomDeletionRename = oldRename })
	if _, err := roomcoord.AcquireMutation(roomID); !errors.Is(err, injected) {
		t.Fatalf("running peer mutation error=%v want injected recovery failure", err)
	}
	if held, waiters := roomcoord.StateForTesting(roomID); held || waiters != 0 {
		t.Fatalf("failed running-peer recovery leaked room lock: held=%v waiters=%d", held, waiters)
	}
	assertExternalRoomDeletionJournal(t, dataDir)

	roomDeletionRename = oldRename
	unlock, err := roomcoord.AcquireMutation(roomID)
	if err != nil {
		t.Fatalf("running peer recovery did not succeed after filesystem repair: %v", err)
	}
	unlock()
	assertNoRoomDeletionTransactionFiles(t, dataDir)
}

func TestRunningPeerRecoveryDoesNotMutateUnrelatedRoomJournal(t *testing.T) {
	dataDir, firstRoomID, _ := seedRoomDeletionCrashFixture(t)
	secondRoomID := firstRoomID + 1
	if err := roomcoord.ConfigureProcessLockDirectory(filepath.Join(dataDir, ".room-locks")); err != nil {
		t.Fatalf("configure running peer process lock: %v", err)
	}
	t.Cleanup(func() { _ = roomcoord.ConfigureProcessLockDirectory("") })
	oldStorage := roomStorage
	roomStorage = roomDeletionReconcileStorage{roomExists: true}
	t.Cleanup(func() { roomStorage = oldStorage })

	first, err := newRoomDeletionTransaction(firstRoomID)
	if err != nil {
		t.Fatalf("create unrelated pending transaction: %v", err)
	}
	second, err := newRoomDeletionTransaction(secondRoomID)
	if err != nil {
		t.Fatalf("create target pending transaction: %v", err)
	}
	firstJournalBefore, err := os.ReadFile(first.manifestPath)
	if err != nil {
		t.Fatalf("read unrelated journal before target recovery: %v", err)
	}

	unlock, err := roomcoord.AcquireMutation(secondRoomID)
	if err != nil {
		t.Fatalf("recover target room only: %v", err)
	}
	unlock()
	if _, err := os.Stat(second.manifestPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target journal survived dynamic recovery: %v", err)
	}
	firstJournalAfter, err := os.ReadFile(first.manifestPath)
	if err != nil {
		t.Fatalf("unrelated journal was removed by target recovery: %v", err)
	}
	if string(firstJournalAfter) != string(firstJournalBefore) {
		t.Fatal("unrelated journal changed during target-room recovery")
	}
	if _, err := os.Stat(first.quarantine); err != nil {
		t.Fatalf("unrelated payload changed during target-room recovery: %v", err)
	}

	report, err := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: true})
	if err != nil || report.Restored != 1 || len(report.CleanupPending) != 0 {
		t.Fatalf("cleanup unrelated journal report=%#v err=%v", report, err)
	}
	assertNoRoomDeletionTransactionFiles(t, dataDir)
}

func TestRoomDeletionRealCrashRestartRestoresWhenDatabaseRoomExists(t *testing.T) {
	dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	runRoomDeletionCrashHelper(t, dataDir, roomID, "stage-first-crash", 86)

	logPath := config.RoomLogFile(roomID)
	if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first rename was not persisted across process exit: %v", err)
	}
	assertExternalRoomDeletionJournal(t, dataDir)

	runRoomDeletionCrashHelper(t, dataDir, roomID, "restart-room-exists", 0)
	for path, want := range artifacts {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(want) {
			t.Fatalf("artifact was not restored after restart %s: got=%q err=%v", path, got, err)
		}
	}
	assertNoRoomDeletionTransactionFiles(t, dataDir)
}

func TestRoomDeletionRealCrashRestartPurgesWhenDatabaseRoomIsAbsent(t *testing.T) {
	dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	runRoomDeletionCrashHelper(t, dataDir, roomID, "stage-complete-crash", 87)
	for path := range artifacts {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("official artifact path survived completed staging %s: %v", path, err)
		}
	}
	assertExternalRoomDeletionJournal(t, dataDir)

	runRoomDeletionCrashHelper(t, dataDir, roomID, "restart-room-absent", 0)
	assertNoRoomDeletionTransactionFiles(t, dataDir)
	for path := range artifacts {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("purged transaction recreated official artifact %s: %v", path, err)
		}
	}
}

func TestRoomDeletionPartialPurgeRetainsExternalJournalAndRetries(t *testing.T) {
	dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	deletion, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(deletion, roomID); err != nil {
		t.Fatalf("stage deletion transaction: %v", err)
	}

	oldRemoveAll := roomDeletionRemoveAll
	partialRemovalObserved := false
	roomDeletionRemoveAll = func(path string) error {
		if sameRoomDeletionPath(path, deletion.quarantine) && !partialRemovalObserved {
			entries, readErr := os.ReadDir(path)
			if readErr != nil {
				return readErr
			}
			for _, entry := range entries {
				if entry.Name() == "manifest.json" {
					continue
				}
				if removeErr := os.RemoveAll(filepath.Join(path, entry.Name())); removeErr != nil {
					return removeErr
				}
				partialRemovalObserved = true
				break
			}
			return errors.New("injected failure after partial payload purge")
		}
		return os.RemoveAll(path)
	}
	t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })

	report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: false})
	if reconcileErr != nil {
		t.Fatalf("partial purge should remain retryable, got fatal error: %v", reconcileErr)
	}
	if !partialRemovalObserved || len(report.CleanupPending) != 1 || report.Purged != 0 {
		t.Fatalf("partial purge report = %#v, removalObserved=%v", report, partialRemovalObserved)
	}
	journalPayload, err := os.ReadFile(deletion.manifestPath)
	if err != nil {
		t.Fatalf("external journal was lost during partial RemoveAll: %v", err)
	}
	var manifest roomDeletionManifest
	if err := json.Unmarshal(journalPayload, &manifest); err != nil {
		t.Fatalf("decode retained external journal: %v", err)
	}
	if manifest.Phase != roomDeletionPhaseCleanupPending || manifest.LastCleanupError == "" || manifest.CleanupAttempts < 1 {
		t.Fatalf("retained cleanup state = %#v", manifest)
	}
	for path := range artifacts {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("committed deletion official path survived %s: %v", path, err)
		}
	}

	roomDeletionRemoveAll = oldRemoveAll
	retryReport, retryErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: false})
	if retryErr != nil || retryReport.Purged != 1 || len(retryReport.CleanupPending) != 0 {
		t.Fatalf("retry report=%#v err=%v", retryReport, retryErr)
	}
	assertNoRoomDeletionTransactionFiles(t, dataDir)
}

func TestRoomDeletionPurgeRefusesReplacedQuarantineDirectory(t *testing.T) {
	dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
	transaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(transaction, roomID); err != nil {
		t.Fatalf("stage deletion transaction: %v", err)
	}
	loaded, err := loadRoomDeletionTransaction(transaction.manifestPath)
	if err != nil {
		t.Fatalf("reload deletion transaction: %v", err)
	}

	// Simulate a concurrent replacement after the journal was validated. The
	// replacement is a real directory rather than a symlink so lexical and
	// Lstat-only checks cannot distinguish it from the original quarantine.
	heldQuarantine := loaded.quarantine + ".held"
	if err := os.Rename(loaded.quarantine, heldQuarantine); err != nil {
		t.Fatalf("hold original quarantine: %v", err)
	}
	if err := os.Mkdir(loaded.quarantine, 0700); err != nil {
		t.Fatalf("replace quarantine directory: %v", err)
	}
	sentinel := filepath.Join(loaded.quarantine, "must-survive")
	if err := os.WriteFile(sentinel, []byte("outside transaction"), 0600); err != nil {
		t.Fatalf("seed replacement sentinel: %v", err)
	}
	if err := loaded.purge(); err == nil {
		t.Fatal("purge accepted a replaced quarantine directory")
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("replacement directory was modified or removed: %v", err)
	}
	if _, err := os.Stat(loaded.manifestPath); err != nil {
		t.Fatalf("canonical journal was lost after identity mismatch: %v", err)
	}
	if _, err := os.Stat(heldQuarantine); err != nil {
		t.Fatalf("original quarantine was not retained for recovery: %v", err)
	}

	// Keep fixture cleanup deterministic even when the implementation under test
	// returns early on the identity mismatch.
	_ = os.RemoveAll(loaded.quarantine)
	_ = os.RemoveAll(heldQuarantine)
	_ = os.Remove(filepath.Join(dataDir, ".delete-quarantine", filepath.Base(loaded.manifestPath)))
}

func TestRoomDeletionRollbackRefusesReplacedQuarantineBeforeMovingArtifacts(t *testing.T) {
	dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
	transaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(transaction, roomID); err != nil {
		t.Fatalf("stage deletion transaction: %v", err)
	}
	loaded, err := loadRoomDeletionTransaction(transaction.manifestPath)
	if err != nil {
		t.Fatalf("reload deletion transaction: %v", err)
	}

	heldQuarantine := loaded.quarantine + ".held"
	if err := os.Rename(loaded.quarantine, heldQuarantine); err != nil {
		t.Fatalf("hold original quarantine: %v", err)
	}
	if err := os.Mkdir(loaded.quarantine, 0700); err != nil {
		t.Fatalf("replace quarantine directory: %v", err)
	}
	// Populate a path with the exact staged name. Without the operation-time
	// guard rollback would rename this replacement file into the official log.
	replacementArtifact := filepath.Join(loaded.quarantine, filepath.Base(loaded.artifacts[0].Staged))
	if err := os.WriteFile(replacementArtifact, []byte("must-not-be-restored"), 0600); err != nil {
		t.Fatalf("seed replacement artifact: %v", err)
	}

	result := loaded.rollback()
	if result.RestoreError != nil || result.JournalError == nil {
		t.Fatalf("rollback result=%#v, want identity journal error without artifact restore", result)
	}
	if _, err := os.Stat(config.RoomLogFile(roomID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replacement artifact was moved into official log path: %v", err)
	}
	if _, err := os.Stat(replacementArtifact); err != nil {
		t.Fatalf("replacement artifact was modified or removed: %v", err)
	}
	if _, err := os.Stat(loaded.manifestPath); err != nil {
		t.Fatalf("canonical journal was lost after rollback identity mismatch: %v", err)
	}
	if _, err := os.Stat(heldQuarantine); err != nil {
		t.Fatalf("original quarantine was not retained for recovery: %v", err)
	}

	_ = os.RemoveAll(loaded.quarantine)
	_ = os.RemoveAll(heldQuarantine)
	_ = os.Remove(filepath.Join(dataDir, ".delete-quarantine", filepath.Base(loaded.manifestPath)))
}

func TestRoomDeletionRollbackSeparatesRestoreFromCleanupFailure(t *testing.T) {
	_, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	deletion, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(deletion, roomID); err != nil {
		t.Fatalf("stage deletion transaction: %v", err)
	}
	oldRemoveAll := roomDeletionRemoveAll
	roomDeletionRemoveAll = func(path string) error {
		if sameRoomDeletionPath(path, deletion.quarantine) {
			return errors.New("injected empty payload cleanup failure")
		}
		return os.RemoveAll(path)
	}
	t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })

	rollback := deletion.rollback()
	if rollback.RestoreError != nil || rollback.JournalError != nil || rollback.CleanupError == nil {
		t.Fatalf("rollback classification: restore=%v cleanup=%v journal=%v", rollback.RestoreError, rollback.CleanupError, rollback.JournalError)
	}
	for path, want := range artifacts {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(want) {
			t.Fatalf("restored artifact changed %s: got=%q err=%v", path, got, err)
		}
	}
	if _, err := os.Stat(deletion.manifestPath); err != nil {
		t.Fatalf("cleanup failure lost external journal: %v", err)
	}
}

func TestRoomDeletionReconciliationRestoresNewestTransactionBeforeOlderCleanupJournal(t *testing.T) {
	testCases := []struct {
		name              string
		oldSuffix         string
		newSuffix         string
		oldLexicallyFirst bool
	}{
		{
			name:              "older cleanup journal sorts before newer staged journal",
			oldSuffix:         "000000000000000000000001",
			newSuffix:         "ffffffffffffffffffffffff",
			oldLexicallyFirst: true,
		},
		{
			name:              "newer staged journal sorts before older cleanup journal",
			oldSuffix:         "ffffffffffffffffffffffff",
			newSuffix:         "000000000000000000000001",
			oldLexicallyFirst: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
			oldTransaction, newTransaction := seedLegacyMultiJournalRoomDeletion(t, roomID)
			oldID := fmt.Sprintf("room-%d-%s", roomID, testCase.oldSuffix)
			newID := fmt.Sprintf("room-%d-%s", roomID, testCase.newSuffix)
			oldCreatedAt := time.Now().UTC().Add(-time.Hour)
			relabelRoomDeletionTransaction(t, oldTransaction, oldID, oldCreatedAt)
			relabelRoomDeletionTransaction(t, newTransaction, newID, oldCreatedAt.Add(30*time.Minute))

			if got := oldID < newID; got != testCase.oldLexicallyFirst {
				t.Fatalf("fixture lexical order old<new=%v want=%v", got, testCase.oldLexicallyFirst)
			}
			for path := range artifacts {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("new transaction did not hold official artifact %s: %v", path, err)
				}
			}

			loaded, err := loadRoomDeletionTransactions()
			if err != nil {
				t.Fatalf("load legacy multi-journal fixture: %v", err)
			}
			if len(loaded) != 2 || loaded[0].id != newID || loaded[1].id != oldID {
				t.Fatalf("recovery order=%v, want newest %s before older %s", roomDeletionTransactionIDs(loaded), newID, oldID)
			}

			report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: true})
			if reconcileErr != nil {
				t.Fatalf("multi-journal reconciliation failed: %v", reconcileErr)
			}
			if report.Restored != 2 || report.Purged != 0 || len(report.CleanupPending) != 0 {
				t.Fatalf("multi-journal reconciliation report=%#v", report)
			}
			for path, want := range artifacts {
				got, readErr := os.ReadFile(path)
				if readErr != nil || string(got) != string(want) {
					t.Fatalf("artifact was not restored exactly %s: got=%q err=%v", path, got, readErr)
				}
			}
			assertNoRoomDeletionTransactionFiles(t, dataDir)
		})
	}
}

func TestRoomDeletionReconciliationUsesSequenceWhenWallClockIsAmbiguous(t *testing.T) {
	testCases := []struct {
		name string
		old  time.Time
		new  time.Time
	}{
		{
			name: "equal timestamps",
			old:  time.Unix(1700000000, 123),
			new:  time.Unix(1700000000, 123),
		},
		{
			name: "clock moved backwards",
			old:  time.Unix(1700003600, 123),
			new:  time.Unix(1700000000, 123),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir, roomID, artifacts := seedRoomDeletionCrashFixture(t)
			oldTransaction, newTransaction := seedLegacyMultiJournalRoomDeletion(t, roomID)
			if oldTransaction.manifest.CreationSequence >= newTransaction.manifest.CreationSequence {
				t.Fatalf("creation sequence did not increase: old=%d new=%d", oldTransaction.manifest.CreationSequence, newTransaction.manifest.CreationSequence)
			}
			oldTransaction.manifest.CreatedAt = testCase.old
			newTransaction.manifest.CreatedAt = testCase.new
			if err := oldTransaction.writeManifest(); err != nil {
				t.Fatalf("rewrite old journal timestamps: %v", err)
			}
			if err := newTransaction.writeManifest(); err != nil {
				t.Fatalf("rewrite new journal timestamps: %v", err)
			}

			loaded, err := loadRoomDeletionTransactions()
			if err != nil {
				t.Fatalf("load ambiguous wall-clock fixture: %v", err)
			}
			if len(loaded) != 2 || loaded[0].id != newTransaction.id || loaded[1].id != oldTransaction.id {
				t.Fatalf("sequence recovery order=%v, want newest sequence before older", roomDeletionTransactionIDs(loaded))
			}
			report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: true})
			if reconcileErr != nil || report.Restored != 2 || len(report.CleanupPending) != 0 {
				t.Fatalf("sequence reconciliation report=%#v err=%v", report, reconcileErr)
			}
			for path, want := range artifacts {
				got, readErr := os.ReadFile(path)
				if readErr != nil || string(got) != string(want) {
					t.Fatalf("artifact was not restored after %s %s: got=%q err=%v", testCase.name, path, got, readErr)
				}
			}
			assertNoRoomDeletionTransactionFiles(t, dataDir)
		})
	}
}

func TestRoomDeletionReconciliationDoesNotAdvancePastNewerCleanupFailure(t *testing.T) {
	testCases := []struct {
		name       string
		roomExists bool
	}{
		{name: "rollback", roomExists: true},
		{name: "purge", roomExists: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
			older, newer := seedLegacyMultiJournalRoomDeletion(t, roomID)
			olderBefore, err := os.ReadFile(older.manifestPath)
			if err != nil {
				t.Fatalf("read older journal before recovery: %v", err)
			}

			oldRemoveAll := roomDeletionRemoveAll
			roomDeletionRemoveAll = func(path string) error {
				if sameRoomDeletionPath(path, newer.quarantine) {
					return errors.New("injected newer cleanup failure")
				}
				return os.RemoveAll(path)
			}
			t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })

			report, reconcileErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: testCase.roomExists})
			if reconcileErr != nil {
				t.Fatalf("retryable newer cleanup failure became fatal: %v", reconcileErr)
			}
			if len(report.CleanupPending) != 1 || report.CleanupPending[0].Journal != newer.manifestPath {
				t.Fatalf("cleanup pending report=%#v, want only newer journal", report)
			}
			if testCase.roomExists {
				if report.Restored != 1 || report.Purged != 0 {
					t.Fatalf("rollback report advanced past newer journal: %#v", report)
				}
			} else if report.Restored != 0 || report.Purged != 0 {
				t.Fatalf("purge report advanced past newer journal: %#v", report)
			}
			olderAfter, err := os.ReadFile(older.manifestPath)
			if err != nil {
				t.Fatalf("older journal was removed after newer cleanup failure: %v", err)
			}
			if string(olderAfter) != string(olderBefore) {
				t.Fatal("older journal changed before the newer transaction completed")
			}

			roomDeletionRemoveAll = oldRemoveAll
			retryReport, retryErr := ReconcileRoomDeletionTransactions(roomDeletionReconcileStorage{roomExists: testCase.roomExists})
			if retryErr != nil || len(retryReport.CleanupPending) != 0 {
				t.Fatalf("cleanup retry report=%#v err=%v", retryReport, retryErr)
			}
			if testCase.roomExists {
				if retryReport.Restored != 2 || retryReport.Purged != 0 {
					t.Fatalf("rollback retry did not finish newest-first: %#v", retryReport)
				}
			} else if retryReport.Restored != 0 || retryReport.Purged != 2 {
				t.Fatalf("purge retry did not finish newest-first: %#v", retryReport)
			}
			assertNoRoomDeletionTransactionFiles(t, dataDir)
		})
	}
}

func TestRoomDeletionReconciliationRejectsMultipleLegacyJournalsWithoutSequence(t *testing.T) {
	_, roomID, _ := seedRoomDeletionCrashFixture(t)
	oldTransaction, newTransaction := seedLegacyMultiJournalRoomDeletion(t, roomID)
	for _, transaction := range []*roomDeletionTransaction{oldTransaction, newTransaction} {
		payload, err := os.ReadFile(transaction.manifestPath)
		if err != nil {
			t.Fatalf("read legacy journal %s: %v", transaction.id, err)
		}
		var manifest roomDeletionManifest
		if err := json.Unmarshal(payload, &manifest); err != nil {
			t.Fatalf("decode legacy journal %s: %v", transaction.id, err)
		}
		manifest.CreationSequence = 0
		payload, err = json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			t.Fatalf("encode legacy journal %s: %v", transaction.id, err)
		}
		if err := os.WriteFile(transaction.manifestPath, append(payload, '\n'), 0600); err != nil {
			t.Fatalf("write legacy journal %s: %v", transaction.id, err)
		}
	}

	if _, err := loadRoomDeletionTransactions(); !errors.Is(err, errRoomDeletionAmbiguousOrder) {
		t.Fatalf("legacy multi-journal load error=%v, want errors.Is(errRoomDeletionAmbiguousOrder)", err)
	}
	for _, transaction := range []*roomDeletionTransaction{oldTransaction, newTransaction} {
		if _, err := os.Stat(transaction.manifestPath); err != nil {
			t.Fatalf("legacy journal was removed after ambiguity: %s: %v", transaction.manifestPath, err)
		}
	}
}

func TestRoomDeletionReconciliationRunsGlobalDependencyPreflightBeforeDatabaseLookup(t *testing.T) {
	_, roomID, artifacts := seedRoomDeletionCrashFixture(t)
	oldTransaction, newTransaction := seedOverlappingRoomDeletionJournals(t, roomID)
	if oldTransaction.manifest.CreationSequence == 0 || newTransaction.manifest.CreationSequence == 0 {
		t.Fatalf("fixture transactions lost creation sequence: old=%d new=%d", oldTransaction.manifest.CreationSequence, newTransaction.manifest.CreationSequence)
	}
	lookups := 0
	report, reconcileErr := ReconcileRoomDeletionTransactions(countingRoomDeletionReconcileStorage{
		roomDeletionReconcileStorage: roomDeletionReconcileStorage{roomExists: true},
		lookups:                      &lookups,
	})
	if reconcileErr == nil || !errors.Is(reconcileErr, errRoomDeletionAmbiguousOrder) {
		t.Fatalf("global dependency preflight error=%v, want ambiguous-order error", reconcileErr)
	}
	if lookups != 0 {
		t.Fatalf("database was queried before global dependency preflight: lookups=%d", lookups)
	}
	if report.Restored != 0 || report.Purged != 0 || len(report.CleanupPending) != 0 {
		t.Fatalf("global preflight mutated recovery report=%#v", report)
	}
	for path := range artifacts {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("global preflight unexpectedly restored official artifact %s: %v", path, err)
		}
	}
	if _, err := os.Stat(oldTransaction.manifestPath); err != nil {
		t.Fatalf("older journal was not preserved after global preflight: %v", err)
	}
	if _, err := os.Stat(newTransaction.manifestPath); err != nil {
		t.Fatalf("newer journal was not preserved after global preflight: %v", err)
	}
}

func TestRoomDeletionRecoveryDependenciesTreatCaseAliasesAsSamePath(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "Data", "Rooms", "Room-1")
	alias := filepath.Join(root, "data", "rooms", "room-1")
	if !sameRoomDeletionPath(original, alias) {
		t.Skip("filesystem path comparison is case-sensitive")
	}
	firstStaged := filepath.Join(root, "first.payload", "00-room-directory")
	secondStaged := filepath.Join(root, "second.payload", "00-room-directory")
	if err := os.MkdirAll(filepath.Dir(firstStaged), 0700); err != nil {
		t.Fatalf("create first staged path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(secondStaged), 0700); err != nil {
		t.Fatalf("create second staged path: %v", err)
	}
	if err := os.WriteFile(firstStaged, []byte("first"), 0600); err != nil {
		t.Fatalf("write first staged path: %v", err)
	}
	if err := os.WriteFile(secondStaged, []byte("second"), 0600); err != nil {
		t.Fatalf("write second staged path: %v", err)
	}
	err := validateRoomDeletionRecoveryDependencies([]*roomDeletionTransaction{
		{roomID: 1, id: "first", artifacts: []roomDeletionArtifact{{Original: original, Staged: firstStaged}}},
		{roomID: 2, id: "second", artifacts: []roomDeletionArtifact{{Original: alias, Staged: secondStaged}}},
	})
	if !errors.Is(err, errRoomDeletionAmbiguousOrder) {
		t.Fatalf("case-alias dependency error=%v, want ambiguous-order error", err)
	}
}

func seedOverlappingRoomDeletionJournals(t *testing.T, roomID int) (*roomDeletionTransaction, *roomDeletionTransaction) {
	t.Helper()
	oldTransaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create older overlapping deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(oldTransaction, roomID); err != nil {
		t.Fatalf("stage older overlapping deletion transaction: %v", err)
	}

	// Hide the first complete journal from the namespace long enough to create
	// a second transaction. Restore it afterwards so both journals retain their
	// own staged copies of every original path.
	holdingRoot := filepath.Join(filepath.Dir(oldTransaction.root), fmt.Sprintf(".room-delete-overlap-held-%d", roomID))
	if err := os.MkdirAll(holdingRoot, 0700); err != nil {
		t.Fatalf("create overlapping holding directory: %v", err)
	}
	hiddenPayload := filepath.Join(holdingRoot, filepath.Base(oldTransaction.quarantine))
	hiddenJournal := filepath.Join(holdingRoot, filepath.Base(oldTransaction.manifestPath))
	if err := os.Rename(oldTransaction.quarantine, hiddenPayload); err != nil {
		t.Fatalf("hide older overlapping payload: %v", err)
	}
	if err := os.Rename(oldTransaction.manifestPath, hiddenJournal); err != nil {
		t.Fatalf("hide older overlapping journal: %v", err)
	}
	for _, artifact := range oldTransaction.artifacts {
		source := filepath.Join(hiddenPayload, filepath.Base(artifact.Staged))
		if err := copyRoomDeletionFixturePath(source, artifact.Original); err != nil {
			t.Fatalf("restore official copy for newer overlap %s: %v", artifact.Kind, err)
		}
	}

	newTransaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create newer overlapping deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(newTransaction, roomID); err != nil {
		t.Fatalf("stage newer overlapping deletion transaction: %v", err)
	}
	if err := os.Rename(hiddenPayload, oldTransaction.quarantine); err != nil {
		t.Fatalf("restore older overlapping payload: %v", err)
	}
	if err := os.Rename(hiddenJournal, oldTransaction.manifestPath); err != nil {
		t.Fatalf("restore older overlapping journal: %v", err)
	}
	return oldTransaction, newTransaction
}

func copyRoomDeletionFixturePath(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(destination, info.Mode().Perm()); err != nil {
			return err
		}
		return filepath.WalkDir(source, func(current string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			relative, err := filepath.Rel(source, current)
			if err != nil {
				return err
			}
			target := destination
			if relative != "." {
				target = filepath.Join(destination, relative)
			}
			if entry.IsDir() {
				return os.MkdirAll(target, 0700)
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("fixture source contains symlink: %s", current)
			}
			payload, err := os.ReadFile(current)
			if err != nil {
				return err
			}
			return os.WriteFile(target, payload, 0600)
		})
	}
	payload, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	return os.WriteFile(destination, payload, info.Mode().Perm())
}

func TestRoomDeletionCreationSequenceDoesNotReuseAfterNamespaceIsPurged(t *testing.T) {
	_, firstRoomID, _ := seedRoomDeletionCrashFixture(t)
	first, err := newRoomDeletionTransaction(firstRoomID)
	if err != nil {
		t.Fatalf("create first transaction: %v", err)
	}
	firstSequence := first.manifest.CreationSequence
	if firstSequence == 0 {
		t.Fatal("first transaction has no creation sequence")
	}
	if err := first.purge(); err != nil {
		t.Fatalf("purge first empty transaction: %v", err)
	}

	second, err := newRoomDeletionTransaction(firstRoomID + 1)
	if err != nil {
		t.Fatalf("create second transaction after namespace purge: %v", err)
	}
	if second.manifest.CreationSequence <= firstSequence {
		t.Fatalf("creation sequence was reused after purge: first=%d second=%d", firstSequence, second.manifest.CreationSequence)
	}
	if rollback := second.rollback(); rollback.RestoreError != nil || rollback.CleanupError != nil || rollback.JournalError != nil {
		t.Fatalf("clean second transaction: %#v", rollback)
	}
}

func seedLegacyMultiJournalRoomDeletion(t *testing.T, roomID int) (*roomDeletionTransaction, *roomDeletionTransaction) {
	t.Helper()
	oldTransaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create older deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(oldTransaction, roomID); err != nil {
		t.Fatalf("stage older deletion transaction: %v", err)
	}

	oldRemoveAll := roomDeletionRemoveAll
	t.Cleanup(func() { roomDeletionRemoveAll = oldRemoveAll })
	roomDeletionRemoveAll = func(path string) error {
		if sameRoomDeletionPath(path, oldTransaction.quarantine) {
			return errors.New("injected older cleanup-pending payload")
		}
		return os.RemoveAll(path)
	}
	rollback := oldTransaction.rollback()
	roomDeletionRemoveAll = oldRemoveAll
	if rollback.RestoreError != nil || rollback.JournalError != nil || rollback.CleanupError == nil {
		t.Fatalf("older rollback classification: restore=%v cleanup=%v journal=%v", rollback.RestoreError, rollback.CleanupError, rollback.JournalError)
	}

	holdingRoot := filepath.Join(filepath.Dir(oldTransaction.root), fmt.Sprintf(".room-delete-held-%d", roomID))
	if err := os.MkdirAll(holdingRoot, 0700); err != nil {
		t.Fatalf("create transaction holding directory: %v", err)
	}
	hiddenPayload := filepath.Join(holdingRoot, filepath.Base(oldTransaction.quarantine))
	hiddenJournal := filepath.Join(holdingRoot, filepath.Base(oldTransaction.manifestPath))
	if err := os.Rename(oldTransaction.quarantine, hiddenPayload); err != nil {
		t.Fatalf("hide older payload: %v", err)
	}
	if err := os.Rename(oldTransaction.manifestPath, hiddenJournal); err != nil {
		t.Fatalf("hide older journal: %v", err)
	}

	newTransaction, err := newRoomDeletionTransaction(roomID)
	if err != nil {
		t.Fatalf("create newer deletion transaction: %v", err)
	}
	if err := stageRoomDeletionArtifacts(newTransaction, roomID); err != nil {
		t.Fatalf("stage newer deletion transaction: %v", err)
	}
	if err := os.Rename(hiddenPayload, oldTransaction.quarantine); err != nil {
		t.Fatalf("restore older payload fixture: %v", err)
	}
	if err := os.Rename(hiddenJournal, oldTransaction.manifestPath); err != nil {
		t.Fatalf("restore older journal fixture: %v", err)
	}
	return oldTransaction, newTransaction
}

func relabelRoomDeletionTransaction(t *testing.T, transaction *roomDeletionTransaction, transactionID string, createdAt time.Time) {
	t.Helper()
	oldQuarantine := transaction.quarantine
	oldManifestPath := transaction.manifestPath
	newQuarantine := filepath.Join(transaction.root, transactionID+roomDeletionPayloadSuffix)
	newManifestPath := filepath.Join(transaction.root, transactionID+roomDeletionJournalSuffix)
	if err := os.Rename(oldQuarantine, newQuarantine); err != nil {
		t.Fatalf("relabel transaction payload %s: %v", transactionID, err)
	}
	transaction.id = transactionID
	transaction.quarantine = newQuarantine
	transaction.manifestPath = newManifestPath
	transaction.manifest.CreatedAt = createdAt
	for index := range transaction.artifacts {
		transaction.artifacts[index].Staged = filepath.Join(newQuarantine, filepath.Base(transaction.artifacts[index].Staged))
	}
	if err := transaction.writeManifest(); err != nil {
		t.Fatalf("write relabeled transaction %s: %v", transactionID, err)
	}
	if err := os.Remove(oldManifestPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove old transaction journal %s: %v", transactionID, err)
	}
}

func roomDeletionTransactionIDs(transactions []*roomDeletionTransaction) []string {
	ids := make([]string, 0, len(transactions))
	for _, transaction := range transactions {
		ids = append(ids, transaction.id)
	}
	return ids
}

func TestRoomDeletionReconciliationRejectsCorruptJournalMappings(t *testing.T) {
	testCases := []struct {
		name   string
		mutate func(*roomDeletionManifest, *roomDeletionTransaction)
	}{
		{
			name: "unknown phase",
			mutate: func(manifest *roomDeletionManifest, _ *roomDeletionTransaction) {
				manifest.Phase = roomDeletionPhase("unexpected")
			},
		},
		{
			name: "unknown artifact state",
			mutate: func(manifest *roomDeletionManifest, _ *roomDeletionTransaction) {
				manifest.Artifacts[0].State = roomDeletionArtifactState("unexpected")
			},
		},
		{
			name: "compatibility manifest as staged payload",
			mutate: func(manifest *roomDeletionManifest, transaction *roomDeletionTransaction) {
				manifest.Artifacts[0].Staged = filepath.Join(transaction.quarantine, "manifest.json")
			},
		},
		{
			name: "artifact order changed",
			mutate: func(manifest *roomDeletionManifest, _ *roomDeletionTransaction) {
				manifest.Artifacts[0], manifest.Artifacts[1] = manifest.Artifacts[1], manifest.Artifacts[0]
			},
		},
		{
			name: "negative cleanup attempts",
			mutate: func(manifest *roomDeletionManifest, _ *roomDeletionTransaction) {
				manifest.CleanupAttempts = -1
			},
		},
		{
			name: "journal omits staged payload",
			mutate: func(manifest *roomDeletionManifest, _ *roomDeletionTransaction) {
				manifest.Artifacts = manifest.Artifacts[:len(manifest.Artifacts)-1]
			},
		},
		{
			name: "payload contains unlisted entry",
			mutate: func(_ *roomDeletionManifest, transaction *roomDeletionTransaction) {
				if err := os.WriteFile(filepath.Join(transaction.quarantine, "unlisted-private-data"), []byte("must not purge"), 0600); err != nil {
					panic(err)
				}
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, roomID, _ := seedRoomDeletionCrashFixture(t)
			transaction, err := newRoomDeletionTransaction(roomID)
			if err != nil {
				t.Fatalf("create deletion transaction: %v", err)
			}
			if err := stageRoomDeletionArtifacts(transaction, roomID); err != nil {
				t.Fatalf("stage deletion transaction: %v", err)
			}
			payload, err := os.ReadFile(transaction.manifestPath)
			if err != nil {
				t.Fatalf("read canonical journal: %v", err)
			}
			var manifest roomDeletionManifest
			if err := json.Unmarshal(payload, &manifest); err != nil {
				t.Fatalf("decode canonical journal: %v", err)
			}
			testCase.mutate(&manifest, transaction)
			payload, err = json.MarshalIndent(manifest, "", "  ")
			if err != nil {
				t.Fatalf("encode corrupt journal: %v", err)
			}
			if err := os.WriteFile(transaction.manifestPath, append(payload, '\n'), 0600); err != nil {
				t.Fatalf("write corrupt journal: %v", err)
			}

			if _, err := loadRoomDeletionTransaction(transaction.manifestPath); err == nil {
				t.Fatal("corrupt canonical journal was accepted")
			}
		})
	}
}

func TestRoomDeletionNamespaceReconciliationHandlesOnlySafeOrphans(t *testing.T) {
	t.Run("empty orphan payload and atomic temp are removed", func(t *testing.T) {
		dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
		root := filepath.Join(dataDir, ".delete-quarantine")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatalf("create quarantine root: %v", err)
		}
		transactionID := fmt.Sprintf("room-%d-%024x", roomID, 1)
		orphan := filepath.Join(root, transactionID+roomDeletionPayloadSuffix)
		if err := os.Mkdir(orphan, 0700); err != nil {
			t.Fatalf("create empty orphan payload: %v", err)
		}
		temporary := filepath.Join(root, ".room-delete-journal-fixture.tmp")
		if err := os.WriteFile(temporary, []byte("partial"), 0600); err != nil {
			t.Fatalf("create atomic journal temp: %v", err)
		}

		transactions, err := loadRoomDeletionTransactions()
		if err != nil || len(transactions) != 0 {
			t.Fatalf("load namespace transactions=%#v err=%v", transactions, err)
		}
		for _, path := range []string{orphan, temporary} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("safe orphan survived %s: %v", path, err)
			}
		}
	})

	testCases := []struct {
		name   string
		create func(t *testing.T, root, transactionID string) string
	}{
		{
			name: "nonempty orphan payload",
			create: func(t *testing.T, root, transactionID string) string {
				path := filepath.Join(root, transactionID+roomDeletionPayloadSuffix)
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatalf("create orphan payload: %v", err)
				}
				if err := os.WriteFile(filepath.Join(path, "private-world.wld"), []byte("preserve"), 0600); err != nil {
					t.Fatalf("write orphan private data: %v", err)
				}
				return path
			},
		},
		{
			name: "journal suffix directory",
			create: func(t *testing.T, root, transactionID string) string {
				path := filepath.Join(root, transactionID+roomDeletionJournalSuffix)
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatalf("create journal directory: %v", err)
				}
				return path
			},
		},
		{
			name: "payload suffix file",
			create: func(t *testing.T, root, transactionID string) string {
				path := filepath.Join(root, transactionID+roomDeletionPayloadSuffix)
				if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
					t.Fatalf("create payload file: %v", err)
				}
				return path
			},
		},
		{
			name: "unknown reserved entry",
			create: func(t *testing.T, root, _ string) string {
				path := filepath.Join(root, "unknown-private-data")
				if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
					t.Fatalf("create unknown entry: %v", err)
				}
				return path
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDir, roomID, _ := seedRoomDeletionCrashFixture(t)
			root := filepath.Join(dataDir, ".delete-quarantine")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatalf("create quarantine root: %v", err)
			}
			transactionID := fmt.Sprintf("room-%d-%024x", roomID, 2)
			preservedPath := testCase.create(t, root, transactionID)

			if _, err := loadRoomDeletionTransactions(); err == nil {
				t.Fatal("unsafe deletion namespace was accepted")
			}
			if _, err := os.Lstat(preservedPath); err != nil {
				t.Fatalf("unsafe namespace entry was not preserved: %v", err)
			}
		})
	}
}

func seedRoomDeletionCrashFixture(t *testing.T) (string, int, map[string][]byte) {
	t.Helper()
	oldDataDir, oldLogsDir := config.DataDir, config.LogsDir
	dataDir := filepath.Join(t.TempDir(), "data")
	config.DataDir = dataDir
	config.LogsDir = filepath.Join(dataDir, "logs")
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.LogsDir = oldLogsDir
	})
	roomID := 7301
	roomDir := filepath.Join(dataDir, "rooms", fmt.Sprintf("room-%d", roomID))
	configPaths := generatedRoomConfigPaths(roomID)
	artifacts := map[string][]byte{
		config.RoomLogFile(roomID):                    []byte("durable-room-log\n"),
		filepath.Join(roomDir, "Worlds", "world.wld"): []byte("durable-world\x00\x01"),
		configPaths[0]:                                []byte("password=one\n"),
		configPaths[1]:                                []byte("password=two\n"),
		configPaths[2]:                                []byte("password=three\n"),
	}
	for path, content := range artifacts {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatalf("create artifact parent: %v", err)
		}
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatalf("write artifact: %v", err)
		}
	}
	return dataDir, roomID, artifacts
}

func runRoomDeletionCrashHelper(t *testing.T, dataDir string, roomID int, mode string, wantExit int) {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestRoomDeletionCrashRestartHelper$", "--")
	command.Env = append(os.Environ(),
		"GO_ROOM_DELETE_CRASH_HELPER="+mode,
		"GO_ROOM_DELETE_CRASH_DATA="+dataDir,
		"GO_ROOM_DELETE_CRASH_ROOM_ID="+strconv.Itoa(roomID),
	)
	output, err := command.CombinedOutput()
	if wantExit == 0 {
		if err != nil {
			t.Fatalf("restart helper %s failed: %v\n%s", mode, err, output)
		}
		return
	}
	exitError, ok := err.(*exec.ExitError)
	if !ok || exitError.ExitCode() != wantExit {
		t.Fatalf("crash helper %s exit=%v want=%d\n%s", mode, err, wantExit, output)
	}
}

func assertExternalRoomDeletionJournal(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, ".delete-quarantine"))
	if err != nil {
		t.Fatalf("read quarantine root: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), roomDeletionJournalSuffix) {
			return
		}
	}
	t.Fatalf("no external room deletion journal in %#v", entries)
}

func assertNoRoomDeletionTransactionFiles(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, ".delete-quarantine"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("read quarantine root: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), roomDeletionJournalSuffix) || strings.HasSuffix(entry.Name(), roomDeletionPayloadSuffix) {
			t.Fatalf("room deletion transaction survived reconciliation: %s", entry.Name())
		}
	}
}
