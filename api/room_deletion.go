package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"terraria-panel/config"
	"terraria-panel/roomcoord"
	"terraria-panel/storage"
)

const (
	roomDeletionJournalVersion = 2
	roomDeletionJournalSuffix  = ".journal.json"
	roomDeletionPayloadSuffix  = ".payload"
	roomDeletionSequenceFile   = ".creation-sequence"
	roomDeletionLockNamespace  = "room-deletion"
)

type roomDeletionPhase string

const (
	roomDeletionPhaseCreated        roomDeletionPhase = "created"
	roomDeletionPhaseStaging        roomDeletionPhase = "staging"
	roomDeletionPhaseStaged         roomDeletionPhase = "staged"
	roomDeletionPhaseDBCommitted    roomDeletionPhase = "db_committed"
	roomDeletionPhaseRestoring      roomDeletionPhase = "restoring"
	roomDeletionPhaseRestorePending roomDeletionPhase = "restore_pending"
	roomDeletionPhaseRestored       roomDeletionPhase = "restored"
	roomDeletionPhaseCleanupPending roomDeletionPhase = "cleanup_pending"
	roomDeletionPhasePurged         roomDeletionPhase = "purged"
)

type roomDeletionArtifactState string

const (
	roomDeletionArtifactPlanned  roomDeletionArtifactState = "planned"
	roomDeletionArtifactMoved    roomDeletionArtifactState = "moved"
	roomDeletionArtifactRestored roomDeletionArtifactState = "restored"
)

var (
	roomDeletionRename    = os.Rename
	roomDeletionRemoveAll = os.RemoveAll
	// Test-only seam for the narrow interval between the durable planned
	// artifact record and the final source identity check. Production leaves it
	// as a no-op; contract tests use it to model an external path replacement.
	roomDeletionBeforeStageRename = func(string, string) error { return nil }
	// The local half of the namespace lock serializes goroutines even when the
	// configured database is in-memory and the OS-backed lock is disabled.
	roomDeletionNamespaceMu sync.Mutex
)

type roomDeletionArtifact struct {
	Original string                    `json:"original"`
	Staged   string                    `json:"staged"`
	Kind     string                    `json:"kind"`
	State    roomDeletionArtifactState `json:"state,omitempty"`
}

// roomDeletionManifest is the durable state machine. The canonical copy is a
// sibling of the payload directory, so a partial RemoveAll cannot erase the
// only recovery record.
type roomDeletionManifest struct {
	Version       int    `json:"version"`
	TransactionID string `json:"transactionId"`
	RoomID        int    `json:"roomId"`
	// CreationSequence is assigned from the durable journal namespace rather
	// than from wall-clock time. It is the only ordering signal trusted when a
	// room has more than one recovery journal; CreatedAt remains diagnostic and
	// may move backwards with a host clock adjustment.
	CreationSequence uint64                 `json:"creationSequence,omitempty"`
	Phase            roomDeletionPhase      `json:"phase"`
	CreatedAt        time.Time              `json:"createdAt"`
	UpdatedAt        time.Time              `json:"updatedAt"`
	Quarantine       string                 `json:"quarantine"`
	Artifacts        []roomDeletionArtifact `json:"artifacts"`
	CleanupAttempts  int                    `json:"cleanupAttempts,omitempty"`
	LastRestoreError string                 `json:"lastRestoreError,omitempty"`
	LastCleanupError string                 `json:"lastCleanupError,omitempty"`
}

type roomDeletionTransaction struct {
	roomID     int
	id         string
	root       string
	quarantine string
	// quarantineInfo is the identity observed when the transaction was
	// created or loaded. Destructive cleanup must not follow a path that was
	// replaced after the journal was validated.
	quarantineInfo os.FileInfo
	manifestPath   string
	manifest       roomDeletionManifest
	artifacts      []roomDeletionArtifact
}

type roomDeletionRollbackResult struct {
	RestoreError error
	CleanupError error
	JournalError error
}

// RoomDeletionReconcileReport describes startup work without treating a
// retryable private-data purge as a completed cleanup.
type RoomDeletionReconcileReport struct {
	Restored       int
	Purged         int
	CleanupPending []RoomDeletionPendingCleanup
}

type RoomDeletionPendingCleanup struct {
	RoomID     int
	Journal    string
	Quarantine string
	Error      string
}

func RoomDeletionDurabilityMode() string {
	return roomDeletionDirectorySyncMode
}

func roomDeletionRoot() string {
	return filepath.Join(config.DataDir, ".delete-quarantine")
}

// roomDeletionPendingForRoom is intentionally read-only and does not acquire
// the deletion namespace. The coordinator calls it while holding the room OS
// lock; taking namespace second would invert DELETE's namespace -> room order.
// A peer that already owns namespace cannot mutate this room until the caller
// releases its room lock, so a canonical journal observed here is stable enough
// to trigger the ordered recovery path.
func roomDeletionPendingForRoom(roomID int) (bool, error) {
	if roomID <= 0 {
		return false, nil
	}
	root := roomDeletionRoot()
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("检查房间删除事务目录失败: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(rootInfo) {
		return false, fmt.Errorf("房间删除事务目录不是受信任的真实目录: %s", root)
	}
	freezeRoomDeletionFileInfo(rootInfo)
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, fmt.Errorf("读取房间删除事务目录失败: %w", err)
	}
	currentRootInfo, err := os.Lstat(root)
	if err != nil {
		return false, fmt.Errorf("复核房间删除事务目录失败: %w", err)
	}
	if !currentRootInfo.IsDir() || currentRootInfo.Mode()&os.ModeSymlink != 0 ||
		managedPathIsReparsePoint(currentRootInfo) || !roomDeletionSameFile(rootInfo, currentRootInfo) {
		return false, fmt.Errorf("房间删除事务目录在探测期间被替换: %s", root)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, roomDeletionJournalSuffix) {
			continue
		}
		transactionID := strings.TrimSuffix(name, roomDeletionJournalSuffix)
		parsedRoomID, parseErr := parseRoomDeletionTransactionID(transactionID)
		if parseErr != nil {
			if strings.HasPrefix(name, fmt.Sprintf("room-%d-", roomID)) {
				return false, fmt.Errorf("房间 %d 的删除事务清单文件名无效 %s: %w", roomID, name, parseErr)
			}
			continue
		}
		if parsedRoomID != roomID {
			continue
		}
		path := filepath.Join(root, name)
		info, infoErr := os.Lstat(path)
		if infoErr != nil {
			return false, fmt.Errorf("检查房间 %d 的删除事务清单失败 %s: %w", roomID, path, infoErr)
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || managedPathIsReparsePoint(info) {
			return false, fmt.Errorf("房间 %d 的删除事务清单不是受信任的普通文件: %s", roomID, path)
		}
		return true, nil
	}
	return false, nil
}

func recoverPendingRoomDeletionForPeer(roomID int) error {
	store := roomStorage
	if store == nil {
		return errors.New("房间删除事务动态恢复失败: room storage 未初始化")
	}
	unlock, err := lockRoomDeletionNamespace()
	if err != nil {
		return err
	}
	defer unlock()

	report, reconcileErr := reconcileRoomDeletionTransactionsForRoomLocked(store, roomID)
	if reconcileErr != nil {
		return reconcileErr
	}
	for _, pending := range report.CleanupPending {
		if pending.RoomID == roomID {
			return fmt.Errorf("房间 %d 删除事务数据已处理但清理仍待重试: %s", roomID, pending.Error)
		}
	}
	pending, probeErr := roomDeletionPendingForRoom(roomID)
	if probeErr != nil {
		return probeErr
	}
	if pending {
		return fmt.Errorf("房间 %d 删除事务动态恢复后仍有 canonical journal", roomID)
	}
	return nil
}

func lockRoomDeletionNamespace() (func(), error) {
	roomDeletionNamespaceMu.Lock()
	processUnlock, err := roomcoord.AcquireProcessNamespaceLock(roomDeletionLockNamespace)
	if err != nil {
		roomDeletionNamespaceMu.Unlock()
		return nil, fmt.Errorf("获取房间删除事务跨进程锁失败: %w", err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			processUnlock()
			roomDeletionNamespaceMu.Unlock()
		})
	}, nil
}

func newRoomDeletionTransaction(roomID int) (*roomDeletionTransaction, error) {
	unlock, err := lockRoomDeletionNamespace()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return newRoomDeletionTransactionLocked(roomID)
}

// newRoomDeletionTransactionLocked requires the deletion namespace lock. The
// DELETE handler uses it while holding the lock for the full destructive state
// machine; tests and isolated callers use newRoomDeletionTransaction instead.
func newRoomDeletionTransactionLocked(roomID int) (*roomDeletionTransaction, error) {
	root := roomDeletionRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("创建删除隔离目录失败: %w", err)
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("检查删除隔离目录失败: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("删除隔离目录不是受信任的真实目录: %s", root)
	}
	if err := roomDeletionSyncDirectory(filepath.Dir(root)); err != nil {
		return nil, fmt.Errorf("同步删除隔离目录父目录失败: %w", err)
	}
	transactions, err := loadRoomDeletionTransactionsLocked()
	if err != nil {
		return nil, fmt.Errorf("检查既有房间删除事务失败: %w", err)
	}
	for _, transaction := range transactions {
		if transaction.roomID == roomID {
			return nil, fmt.Errorf("房间 %d 仍有未完成删除事务 %s，请先恢复或清理", roomID, transaction.id)
		}
	}

	for attempt := 0; attempt < 8; attempt++ {
		id, err := newRoomDeletionTransactionID(roomID)
		if err != nil {
			return nil, err
		}
		quarantine := filepath.Join(root, id+roomDeletionPayloadSuffix)
		if err := os.Mkdir(quarantine, 0700); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("创建房间删除事务失败: %w", err)
		}
		if err := roomDeletionSyncDirectory(root); err != nil {
			_ = os.Remove(quarantine)
			return nil, fmt.Errorf("同步房间删除事务目录失败: %w", err)
		}
		quarantineInfo, infoErr := os.Lstat(quarantine)
		if infoErr != nil {
			_ = os.Remove(quarantine)
			return nil, fmt.Errorf("检查房间删除事务 payload 失败: %w", infoErr)
		}
		freezeRoomDeletionFileInfo(quarantineInfo)

		now := time.Now().UTC()
		creationSequence, sequenceErr := nextRoomDeletionCreationSequence(root, transactions)
		if sequenceErr != nil {
			_ = os.Remove(quarantine)
			return nil, sequenceErr
		}
		transaction := &roomDeletionTransaction{
			roomID:         roomID,
			id:             id,
			root:           root,
			quarantine:     quarantine,
			quarantineInfo: quarantineInfo,
			manifestPath:   filepath.Join(root, id+roomDeletionJournalSuffix),
			manifest: roomDeletionManifest{
				Version:          roomDeletionJournalVersion,
				TransactionID:    id,
				RoomID:           roomID,
				CreationSequence: creationSequence,
				Phase:            roomDeletionPhaseCreated,
				CreatedAt:        now,
				UpdatedAt:        now,
				Quarantine:       quarantine,
			},
		}
		if err := transaction.writeManifest(); err != nil {
			_ = os.Remove(quarantine)
			return nil, err
		}
		return transaction, nil
	}
	return nil, errors.New("创建房间删除事务失败: 无法分配唯一事务ID")
}

func newRoomDeletionTransactionID(roomID int) (string, error) {
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("生成房间删除事务ID失败: %w", err)
	}
	return fmt.Sprintf("room-%d-%s", roomID, hex.EncodeToString(random[:])), nil
}

func nextRoomDeletionCreationSequence(root string, transactions []*roomDeletionTransaction) (uint64, error) {
	sequencePath := filepath.Join(root, roomDeletionSequenceFile)
	var highest uint64
	if payload, err := os.ReadFile(sequencePath); err == nil {
		parsed, parseErr := strconv.ParseUint(strings.TrimSpace(string(payload)), 10, 64)
		if parseErr != nil {
			return 0, fmt.Errorf("读取房间删除事务 creationSequence 失败: %w", parseErr)
		}
		highest = parsed
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("读取房间删除事务 creationSequence 文件失败: %w", err)
	}
	for _, transaction := range transactions {
		if transaction == nil {
			continue
		}
		if transaction.manifest.CreationSequence > highest {
			highest = transaction.manifest.CreationSequence
		}
	}
	if highest == ^uint64(0) {
		return 0, errors.New("房间删除事务 creationSequence 已耗尽")
	}
	next := highest + 1
	if err := writeRoomDeletionFileDurable(sequencePath, []byte(fmt.Sprintf("%d\n", next)), 0600); err != nil {
		return 0, fmt.Errorf("持久化房间删除事务 creationSequence 失败: %w", err)
	}
	return next, nil
}

func (transaction *roomDeletionTransaction) stage(original, kind string) error {
	info, err := os.Lstat(original)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查 %s 失败: %w", kind, err)
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return fmt.Errorf("%s 不是普通文件或目录", kind)
	}
	if managedPathIsReparsePoint(info) || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s 不是受信任的真实文件或目录", kind)
	}
	freezeRoomDeletionFileInfo(info)
	parentSnapshot, snapshotErr := snapshotRoomDeletionParents(original)
	if snapshotErr != nil {
		return fmt.Errorf("检查 %s 父路径失败: %w", kind, snapshotErr)
	}
	if err := syncRoomDeletionArtifact(original, info); err != nil {
		return fmt.Errorf("同步 %s 失败: %w", kind, err)
	}

	artifact := roomDeletionArtifact{
		Original: original,
		Staged:   filepath.Join(transaction.quarantine, fmt.Sprintf("%02d-%s", len(transaction.artifacts), kind)),
		Kind:     kind,
		State:    roomDeletionArtifactPlanned,
	}
	transaction.artifacts = append(transaction.artifacts, artifact)
	transaction.manifest.Phase = roomDeletionPhaseStaging
	if err := transaction.writeManifest(); err != nil {
		transaction.artifacts = transaction.artifacts[:len(transaction.artifacts)-1]
		return err
	}
	if err := roomDeletionBeforeStageRename(original, artifact.Staged); err != nil {
		return fmt.Errorf("暂存 %s 前置检查失败: %w", kind, err)
	}
	if err := validateRoomDeletionParents(parentSnapshot); err != nil {
		return fmt.Errorf("暂存 %s 前父路径身份已变化: %w", kind, err)
	}
	currentInfo, identityErr := validateRoomDeletionSourceIdentity(original, info)
	if identityErr != nil {
		return fmt.Errorf("暂存 %s 前源身份已变化: %w", kind, identityErr)
	}
	if err := syncRoomDeletionArtifact(original, currentInfo); err != nil {
		return fmt.Errorf("再次同步 %s 失败: %w", kind, err)
	}
	if err := transaction.validateQuarantineIdentity(); err != nil {
		return fmt.Errorf("暂存 %s 前隔离目录身份已变化: %w", kind, err)
	}

	if err := roomDeletionRename(original, artifact.Staged); err != nil {
		return fmt.Errorf("暂存 %s 失败: %w", kind, err)
	}
	if err := syncRoomDeletionRenameParents(original, artifact.Staged); err != nil {
		return fmt.Errorf("同步已暂存的 %s 失败: %w", kind, err)
	}
	transaction.artifacts[len(transaction.artifacts)-1].State = roomDeletionArtifactMoved
	if err := transaction.writeManifest(); err != nil {
		return fmt.Errorf("记录已暂存的 %s 失败: %w", kind, err)
	}
	return nil
}

type roomDeletionParentSnapshot struct {
	path string
	info os.FileInfo
}

func snapshotRoomDeletionParents(path string) ([]roomDeletionParentSnapshot, error) {
	current, err := filepath.Abs(filepath.Dir(filepath.Clean(path)))
	if err != nil {
		return nil, err
	}
	snapshots := make([]roomDeletionParentSnapshot, 0, 8)
	for {
		info, statErr := os.Lstat(current)
		if statErr != nil {
			return nil, statErr
		}
		if !info.IsDir() || managedPathIsReparsePoint(info) || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("父路径不是受信任的真实目录: %s", current)
		}
		freezeRoomDeletionFileInfo(info)
		snapshots = append(snapshots, roomDeletionParentSnapshot{path: current, info: info})
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return snapshots, nil
}

func validateRoomDeletionParents(snapshots []roomDeletionParentSnapshot) error {
	for _, snapshot := range snapshots {
		current, err := os.Lstat(snapshot.path)
		if err != nil {
			return fmt.Errorf("检查父路径 %s 失败: %w", snapshot.path, err)
		}
		if !current.IsDir() || managedPathIsReparsePoint(current) || current.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("父路径不是受信任的真实目录: %s", snapshot.path)
		}
		if !roomDeletionSameFile(snapshot.info, current) {
			return fmt.Errorf("父路径已被替换: %s", snapshot.path)
		}
	}
	return nil
}

func validateRoomDeletionSourceIdentity(path string, expected os.FileInfo) (os.FileInfo, error) {
	current, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !current.Mode().IsRegular() && !current.IsDir() {
		return nil, fmt.Errorf("源不是普通文件或目录")
	}
	if managedPathIsReparsePoint(current) || current.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("源不是受信任的真实文件或目录")
	}
	if !roomDeletionSameSource(expected, current) {
		return nil, fmt.Errorf("源对象已被替换: %s", path)
	}
	return current, nil
}

func roomDeletionSameSource(expected, current os.FileInfo) bool {
	if expected == nil || current == nil || expected.IsDir() != current.IsDir() || expected.Mode().Type() != current.Mode().Type() {
		return false
	}
	if !roomDeletionSameFile(expected, current) {
		return false
	}
	// A replacement can receive a recycled file index on some Windows
	// filesystems. For regular files, the size is an additional inexpensive
	// discriminator; a content change with the same size remains allowed and is
	// still covered by the lifecycle lock held by DELETE.
	if !expected.IsDir() && expected.Size() != current.Size() {
		return false
	}
	return true
}

// os.Lstat on Windows returns a lazily-populated FileInfo. Force its file ID
// while the path still refers to the object we inspected; otherwise a later
// Lstat after replacement could populate the original FileInfo with the new
// object's identity and make the TOCTOU check compare the replacement to
// itself.
func freezeRoomDeletionFileInfo(info os.FileInfo) {
	if info != nil {
		_ = roomDeletionSameFile(info, info)
	}
}

func (transaction *roomDeletionTransaction) markStaged() error {
	transaction.manifest.Phase = roomDeletionPhaseStaged
	return transaction.writeManifest()
}

func (transaction *roomDeletionTransaction) markDBCommitted() error {
	transaction.manifest.Phase = roomDeletionPhaseDBCommitted
	return transaction.writeManifest()
}

func (transaction *roomDeletionTransaction) writeManifest() error {
	if err := transaction.validateQuarantineIdentity(); err != nil {
		return fmt.Errorf("校验删除隔离目录身份失败: %w", err)
	}
	transaction.manifest.RoomID = transaction.roomID
	transaction.manifest.TransactionID = transaction.id
	transaction.manifest.Quarantine = transaction.quarantine
	transaction.manifest.Artifacts = append([]roomDeletionArtifact(nil), transaction.artifacts...)
	transaction.manifest.UpdatedAt = time.Now().UTC()
	if transaction.manifest.CreatedAt.IsZero() {
		transaction.manifest.CreatedAt = transaction.manifest.UpdatedAt
	}
	payload, err := json.MarshalIndent(transaction.manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("编码删除事务清单失败: %w", err)
	}
	payload = append(payload, '\n')
	if err := writeRoomDeletionFileDurable(transaction.manifestPath, payload, 0600); err != nil {
		return fmt.Errorf("持久化删除事务清单失败: %w", err)
	}

	// This mirror keeps older tooling readable. Reconciliation only trusts the
	// external canonical journal above.
	if info, statErr := os.Lstat(transaction.quarantine); statErr == nil && info.IsDir() {
		compatibilityPath := filepath.Join(transaction.quarantine, "manifest.json")
		if err := writeRoomDeletionFileDurable(compatibilityPath, payload, 0600); err != nil {
			return fmt.Errorf("持久化删除事务兼容清单失败: %w", err)
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("检查删除隔离目录失败: %w", statErr)
	}
	return nil
}

func writeRoomDeletionFileDurable(path string, payload []byte, mode fs.FileMode) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(directory, ".room-delete-journal-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	removeTemporary := true
	defer func() {
		_ = temporary.Close()
		if removeTemporary {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(mode); err != nil {
		return err
	}
	if _, err := temporary.Write(payload); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	removeTemporary = false
	if err := syncRoomDeletionRegularFile(path); err != nil {
		return err
	}
	return roomDeletionSyncDirectory(directory)
}

func syncRoomDeletionArtifact(path string, info fs.FileInfo) error {
	if info.Mode().IsRegular() {
		return syncRoomDeletionRegularFile(path)
	}
	var directories []string
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			mounted, mountErr := managedPathIsMountPoint(current)
			if mountErr != nil {
				return fmt.Errorf("检查挂载边界 %s 失败: %w", current, mountErr)
			}
			if mounted {
				return fmt.Errorf("拒绝处理挂载目录: %s", current)
			}
			directories = append(directories, current)
			return nil
		}
		if entry.Type().IsRegular() {
			return syncRoomDeletionRegularFile(current)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for index := len(directories) - 1; index >= 0; index-- {
		if err := roomDeletionSyncDirectory(directories[index]); err != nil {
			return err
		}
	}
	return nil
}

func syncRoomDeletionRenameParents(original, staged string) error {
	parents := []string{filepath.Dir(original), filepath.Dir(staged)}
	if sameRoomDeletionPath(parents[0], parents[1]) {
		parents = parents[:1]
	}
	for _, parent := range parents {
		if err := roomDeletionSyncDirectory(parent); err != nil {
			return err
		}
	}
	return nil
}

func (transaction *roomDeletionTransaction) rollback() roomDeletionRollbackResult {
	result := roomDeletionRollbackResult{}
	// Do not inspect or move any staged artifact until the quarantine directory
	// still resolves to the identity recorded with the journal. Otherwise a
	// replaced directory could be renamed into an official room path.
	if err := transaction.validateQuarantineIdentity(); err != nil {
		result.JournalError = fmt.Errorf("校验删除隔离目录身份失败: %w", err)
		return result
	}
	if err := validateRoomDeletionPayload(transaction.quarantine, transaction.artifacts); err != nil {
		result.JournalError = fmt.Errorf("校验删除隔离 payload 失败: %w", err)
		return result
	}
	transaction.manifest.Phase = roomDeletionPhaseRestoring
	transaction.manifest.LastRestoreError = ""
	if err := transaction.writeManifest(); err != nil {
		result.JournalError = err
		// A replacement between the initial check and the journal write must
		// stop recovery before any staged path is inspected or moved. Preserve
		// the historical behavior for unrelated journal I/O failures, where
		// attempting artifact restoration is still safer than leaving data in
		// quarantine without a recovery attempt.
		if identityErr := transaction.validateQuarantineIdentity(); identityErr != nil {
			return result
		}
	}

	var restoreError error
	for index := len(transaction.artifacts) - 1; index >= 0; index-- {
		artifact := transaction.artifacts[index]
		stagedExists, stagedErr := roomDeletionPathExists(artifact.Staged)
		originalExists, originalErr := roomDeletionPathExists(artifact.Original)
		if stagedErr != nil {
			restoreError = errors.Join(restoreError, fmt.Errorf("检查暂存的 %s 失败: %w", artifact.Kind, stagedErr))
			continue
		}
		if originalErr != nil {
			restoreError = errors.Join(restoreError, fmt.Errorf("检查 %s 原路径失败: %w", artifact.Kind, originalErr))
			continue
		}
		switch {
		case stagedExists && originalExists:
			restoreError = errors.Join(restoreError, fmt.Errorf("无法恢复 %s: 原路径已被重新创建", artifact.Kind))
		case stagedExists:
			if err := transaction.validateQuarantineIdentity(); err != nil {
				restoreError = errors.Join(restoreError, fmt.Errorf("恢复 %s 前隔离目录身份已变化: %w", artifact.Kind, err))
				continue
			}
			if _, err := snapshotRoomDeletionParents(artifact.Original); err != nil {
				restoreError = errors.Join(restoreError, fmt.Errorf("恢复 %s 前原路径父目录不可信: %w", artifact.Kind, err))
				continue
			}
			if err := roomDeletionRename(artifact.Staged, artifact.Original); err != nil {
				restoreError = errors.Join(restoreError, fmt.Errorf("恢复 %s 失败: %w", artifact.Kind, err))
				continue
			}
			if err := syncRoomDeletionRenameParents(artifact.Staged, artifact.Original); err != nil {
				restoreError = errors.Join(restoreError, fmt.Errorf("同步已恢复的 %s 失败: %w", artifact.Kind, err))
				continue
			}
			transaction.artifacts[index].State = roomDeletionArtifactRestored
		case originalExists:
			// A moved artifact whose staged path disappeared is ambiguous: the
			// original may have been restored before a crash, or an external
			// actor may have recreated the official path. Without a persisted
			// source identity, do not mark it restored and purge the journal.
			// Planned artifacts never moved, while restored artifacts already
			// have a durable post-rename state, so those two states are safe.
			if artifact.State == roomDeletionArtifactMoved {
				restoreError = errors.Join(restoreError, fmt.Errorf("无法确认 %s 原路径身份: 暂存路径不存在但事务仍标记为 moved", artifact.Kind))
				continue
			}
			transaction.artifacts[index].State = roomDeletionArtifactRestored
		default:
			restoreError = errors.Join(restoreError, fmt.Errorf("无法恢复 %s: 原路径和暂存路径均不存在", artifact.Kind))
		}
	}

	result.RestoreError = restoreError
	transaction.manifest.LastRestoreError = errorString(restoreError)
	if restoreError != nil {
		transaction.manifest.Phase = roomDeletionPhaseRestorePending
		if err := transaction.writeManifest(); err != nil {
			result.JournalError = errors.Join(result.JournalError, err)
		}
		return result
	}

	transaction.manifest.Phase = roomDeletionPhaseRestored
	if err := transaction.writeManifest(); err != nil {
		result.JournalError = errors.Join(result.JournalError, err)
		return result
	}
	result.CleanupError = transaction.removePayloadAndJournal()
	return result
}

func (transaction *roomDeletionTransaction) purge() error {
	return transaction.removePayloadAndJournal()
}

func (transaction *roomDeletionTransaction) removePayloadAndJournal() error {
	if err := transaction.validateQuarantineIdentity(); err != nil {
		return fmt.Errorf("删除清理前隔离目录身份校验失败: %w", err)
	}
	if err := validateRoomDeletionPayload(transaction.quarantine, transaction.artifacts); err != nil {
		return fmt.Errorf("删除清理前隔离 payload 校验失败: %w", err)
	}
	transaction.manifest.Phase = roomDeletionPhaseCleanupPending
	transaction.manifest.CleanupAttempts++
	transaction.manifest.LastCleanupError = ""
	if err := transaction.writeManifest(); err != nil {
		return fmt.Errorf("记录删除清理待处理状态失败: %w", err)
	}

	if err := roomDeletionRemoveAll(transaction.quarantine); err != nil {
		// RemoveAll may have removed the directory before reporting a late
		// filesystem error. In that case the original identity is gone and the
		// canonical journal must remain writable so the retry state is durable.
		if _, statErr := os.Lstat(transaction.quarantine); errors.Is(statErr, os.ErrNotExist) {
			transaction.quarantineInfo = nil
		}
		cleanupError := fmt.Errorf("清理删除隔离 payload 失败: %w", err)
		transaction.manifest.LastCleanupError = cleanupError.Error()
		if journalErr := transaction.writeManifest(); journalErr != nil {
			return errors.Join(cleanupError, fmt.Errorf("记录清理失败状态失败: %w", journalErr))
		}
		return cleanupError
	}
	if _, statErr := os.Lstat(transaction.quarantine); statErr == nil {
		cleanupError := fmt.Errorf("清理删除隔离 payload 返回成功但目录仍存在")
		transaction.manifest.LastCleanupError = cleanupError.Error()
		_ = transaction.writeManifest()
		return cleanupError
	} else if !errors.Is(statErr, os.ErrNotExist) {
		cleanupError := fmt.Errorf("检查已清理的删除隔离目录失败: %w", statErr)
		transaction.manifest.LastCleanupError = cleanupError.Error()
		_ = transaction.writeManifest()
		return cleanupError
	}
	transaction.quarantineInfo = nil
	if err := roomDeletionSyncDirectory(transaction.root); err != nil {
		cleanupError := fmt.Errorf("同步已清理的删除隔离目录失败: %w", err)
		transaction.manifest.LastCleanupError = cleanupError.Error()
		_ = transaction.writeManifest()
		return cleanupError
	}

	transaction.manifest.Phase = roomDeletionPhasePurged
	if err := transaction.writeManifest(); err != nil {
		return fmt.Errorf("记录删除清理完成状态失败: %w", err)
	}
	if err := os.Remove(transaction.manifestPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		transaction.manifest.LastCleanupError = err.Error()
		_ = transaction.writeManifest()
		return fmt.Errorf("移除已完成的删除事务清单失败: %w", err)
	}
	if err := roomDeletionSyncDirectory(transaction.root); err != nil {
		return fmt.Errorf("同步已完成的删除事务清单目录失败: %w", err)
	}
	return nil
}

func roomDeletionPathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func generatedRoomConfigPaths(roomID int) []string {
	configDir := filepath.Join(config.DataDir, "configs")
	return []string{
		filepath.Join(configDir, fmt.Sprintf("room-%d-config.txt", roomID)),
		filepath.Join(configDir, fmt.Sprintf("room-%d-tshock.properties", roomID)),
		tModLoaderRoomConfigPath(roomID),
	}
}

func stageRoomDeletionArtifacts(transaction *roomDeletionTransaction, roomID int) error {
	if err := transaction.stage(config.RoomLogFile(roomID), "room-log"); err != nil {
		return err
	}
	if err := transaction.stage(filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID)), "room-directory"); err != nil {
		return err
	}
	for index, path := range generatedRoomConfigPaths(roomID) {
		if err := transaction.stage(path, fmt.Sprintf("generated-config-%d", index+1)); err != nil {
			return err
		}
	}
	return transaction.markStaged()
}

// ReconcileRoomDeletionTransactions must run after the room database is open
// and before schedulers, routers, monitors, or plugin services can mutate room
// state. The database row is authoritative even if the journal phase lags a
// crash: an existing row is restored, an absent row is purged.
func ReconcileRoomDeletionTransactions(store storage.RoomStorage) (RoomDeletionReconcileReport, error) {
	report := RoomDeletionReconcileReport{}
	if store == nil {
		return report, errors.New("房间删除事务恢复失败: room storage 未初始化")
	}
	unlock, err := lockRoomDeletionNamespace()
	if err != nil {
		return report, err
	}
	defer unlock()
	return reconcileRoomDeletionTransactionsLocked(store)
}

func reconcileRoomDeletionTransactionsLocked(store storage.RoomStorage) (RoomDeletionReconcileReport, error) {
	return reconcileRoomDeletionTransactionsForRoomLocked(store, 0)
}

// reconcileRoomDeletionTransactionsForRoomLocked always validates the complete
// journal graph, but a positive targetRoomID mutates only that room. Dynamic
// peer recovery can be triggered while a caller holds other room mutation
// locks; acquiring those rooms in the callback would invert the caller's
// existing multi-room order and deadlock. Startup passes zero and recovers all
// rooms before any service can hold a room lock.
func reconcileRoomDeletionTransactionsForRoomLocked(store storage.RoomStorage, targetRoomID int) (RoomDeletionReconcileReport, error) {
	report := RoomDeletionReconcileReport{}
	transactions, err := loadRoomDeletionTransactionsLocked()
	if err != nil {
		return report, err
	}
	// Validate the complete journal graph before taking the first room lock or
	// restoring any official path. A per-room check is insufficient: an earlier
	// room could otherwise be restored successfully before a later room exposes
	// an overlapping staged owner, leaving startup in a partially-mutated state.
	if dependencyErr := validateRoomDeletionRecoveryDependencies(transactions); dependencyErr != nil {
		return report, fmt.Errorf("房间删除事务全局依赖无法确认: %w", dependencyErr)
	}

	var recoveryError error
	for start := 0; start < len(transactions); {
		roomID := transactions[start].roomID
		end := start + 1
		for end < len(transactions) && transactions[end].roomID == roomID {
			end++
		}
		roomTransactions := transactions[start:end]
		if targetRoomID > 0 && roomID != targetRoomID {
			start = end
			continue
		}
		unlock, lockErr := roomcoord.AcquireLifecycleForRecovery(roomID)
		if lockErr != nil {
			recoveryError = errors.Join(recoveryError, fmt.Errorf("事务 %s 无法获取房间 %d 恢复锁: %w", roomTransactions[0].id, roomID, lockErr))
			start = end
			continue
		}
		room, lookupErr := store.GetByID(roomID)
		if lookupErr != nil {
			unlock()
			recoveryError = errors.Join(recoveryError, fmt.Errorf("事务 %s 无法确认房间 %d 数据库状态: %w", roomTransactions[0].id, roomID, lookupErr))
			start = end
			continue
		}
		if room != nil {
			for _, transaction := range roomTransactions {
				result := transaction.rollback()
				if result.RestoreError != nil || result.JournalError != nil {
					recoveryError = errors.Join(recoveryError, fmt.Errorf("事务 %s 恢复失败: %w", transaction.id, errors.Join(result.RestoreError, result.JournalError)))
					break
				}
				report.Restored++
				if result.CleanupError != nil {
					report.CleanupPending = append(report.CleanupPending, pendingRoomDeletionCleanup(transaction, result.CleanupError))
					break
				}
			}
			unlock()
			start = end
			continue
		}
		// The database row is already gone.  A crash can still leave the
		// completed runtime-finalization receipt behind, and a later room-ID
		// reuse must not inherit it.  Clear that receipt before purging the
		// journal payload; on failure keep the transaction on disk and fail
		// startup closed so the next attempt can retry the cleanup.
		if markerErr := forgetRuntimeFinalization(roomID); markerErr != nil {
			unlock()
			recoveryError = errors.Join(recoveryError,
				fmt.Errorf("事务 %s 对应房间 %d 已删除，但 runtime marker 清理失败: %w", roomTransactions[0].id, roomID, markerErr))
			start = end
			continue
		}

		for _, transaction := range roomTransactions {
			cleanupErr := transaction.purge()
			if cleanupErr != nil {
				report.CleanupPending = append(report.CleanupPending, pendingRoomDeletionCleanup(transaction, cleanupErr))
				break
			}
			report.Purged++
		}
		unlock()
		start = end
	}
	return report, recoveryError
}

// reconcileExistingRoomDeletionTransactions restores and removes every older
// transaction for a room before DELETE is allowed to create a new one. The
// caller must hold the deletion namespace lock and then the room lifecycle
// lock, in that order.
func reconcileExistingRoomDeletionTransactions(roomID int) (*roomDeletionTransaction, roomDeletionRollbackResult, error) {
	transactions, err := loadRoomDeletionTransactionsLocked()
	if err != nil {
		return nil, roomDeletionRollbackResult{}, err
	}
	roomTransactions := make([]*roomDeletionTransaction, 0)
	for _, transaction := range transactions {
		if transaction.roomID == roomID {
			roomTransactions = append(roomTransactions, transaction)
		}
	}
	if dependencyErr := validateRoomDeletionRecoveryDependencies(roomTransactions); dependencyErr != nil {
		return nil, roomDeletionRollbackResult{}, dependencyErr
	}
	for _, transaction := range roomTransactions {
		result := transaction.rollback()
		if result.RestoreError != nil || result.CleanupError != nil || result.JournalError != nil {
			return transaction, result, nil
		}
	}
	return nil, roomDeletionRollbackResult{}, nil
}

func pendingRoomDeletionCleanup(transaction *roomDeletionTransaction, err error) RoomDeletionPendingCleanup {
	return RoomDeletionPendingCleanup{
		RoomID:     transaction.roomID,
		Journal:    transaction.manifestPath,
		Quarantine: transaction.quarantine,
		Error:      errorString(err),
	}
}

var errRoomDeletionAmbiguousOrder = errors.New("房间删除事务顺序无法证明")

// orderRoomDeletionTransactions groups journals by room and orders each group
// newest-first using the persisted creation sequence. Wall-clock timestamps are
// intentionally not used for a multi-journal group: equal timestamps and clock
// rollback make them an unsafe recovery decision. Legacy journals without a
// sequence remain readable when they are the only journal for a room, but a
// group containing multiple such journals is held for manual recovery.
func orderRoomDeletionTransactions(transactions []*roomDeletionTransaction) error {
	if len(transactions) < 2 {
		return nil
	}

	sort.SliceStable(transactions, func(left, right int) bool {
		if transactions[left] == nil {
			return false
		}
		if transactions[right] == nil {
			return true
		}
		return transactions[left].roomID < transactions[right].roomID
	})

	for start := 0; start < len(transactions); {
		if transactions[start] == nil {
			return fmt.Errorf("%w: 空事务记录", errRoomDeletionAmbiguousOrder)
		}
		roomID := transactions[start].roomID
		end := start + 1
		for end < len(transactions) && transactions[end] != nil && transactions[end].roomID == roomID {
			end++
		}
		if end-start > 1 {
			seen := make(map[uint64]string, end-start)
			for _, transaction := range transactions[start:end] {
				sequence := transaction.manifest.CreationSequence
				if sequence == 0 {
					return fmt.Errorf("%w: 房间 %d 的事务 %s 缺少 creationSequence，拒绝按时间或随机 ID 猜测", errRoomDeletionAmbiguousOrder, roomID, transaction.id)
				}
				if previous, exists := seen[sequence]; exists {
					return fmt.Errorf("%w: 房间 %d 的事务 %s 与 %s 使用重复 creationSequence=%d", errRoomDeletionAmbiguousOrder, roomID, previous, transaction.id, sequence)
				}
				seen[sequence] = transaction.id
			}
		}
		start = end
	}

	// At this point every multi-journal room has a unique non-zero sequence.
	// Sorting other rooms deterministically is harmless because reconciliation
	// takes and releases their lifecycle locks one group at a time.
	sort.SliceStable(transactions, func(left, right int) bool {
		leftTransaction := transactions[left]
		rightTransaction := transactions[right]
		if leftTransaction.roomID != rightTransaction.roomID {
			return leftTransaction.roomID < rightTransaction.roomID
		}
		if leftTransaction.manifest.CreationSequence != rightTransaction.manifest.CreationSequence {
			return leftTransaction.manifest.CreationSequence > rightTransaction.manifest.CreationSequence
		}
		if !leftTransaction.manifest.CreatedAt.Equal(rightTransaction.manifest.CreatedAt) {
			return leftTransaction.manifest.CreatedAt.After(rightTransaction.manifest.CreatedAt)
		}
		if !leftTransaction.manifest.UpdatedAt.Equal(rightTransaction.manifest.UpdatedAt) {
			return leftTransaction.manifest.UpdatedAt.After(rightTransaction.manifest.UpdatedAt)
		}
		return leftTransaction.id > rightTransaction.id
	})
	return nil
}

// validateRoomDeletionRecoveryDependencies performs a read-only preflight for
// a room before the first rollback mutates an official path. Two still-present
// staged copies for the same original path are an overlapping journal graph;
// choosing one would silently discard data, so recovery stops with both
// journals intact.
func validateRoomDeletionRecoveryDependencies(transactions []*roomDeletionTransaction) error {
	type stagedOwner struct {
		original      string
		transactionID string
	}
	// Keep the owner list instead of using a raw filepath map. On Windows,
	// filepath.Clean preserves case, while the filesystem treats aliases such
	// as DATA\\Rooms and data\\rooms as the same path. Compare through
	// sameRoomDeletionPath so duplicate staged owners cannot bypass the check.
	stagedOwners := make([]stagedOwner, 0, len(transactions))
	for _, transaction := range transactions {
		if transaction == nil {
			return fmt.Errorf("%w: 空事务记录", errRoomDeletionAmbiguousOrder)
		}
		for _, artifact := range transaction.artifacts {
			exists, err := roomDeletionPathExists(artifact.Staged)
			if err != nil {
				return fmt.Errorf("检查事务 %s 的暂存 %s 失败: %w", transaction.id, artifact.Kind, err)
			}
			if !exists {
				continue
			}
			original := filepath.Clean(artifact.Original)
			for _, previous := range stagedOwners {
				if !sameRoomDeletionPath(previous.original, original) {
					continue
				}
				return fmt.Errorf("%w: 房间 %d 的事务 %s 与 %s 同时持有原路径 %s 的暂存副本", errRoomDeletionAmbiguousOrder, transaction.roomID, previous.transactionID, transaction.id, original)
			}
			stagedOwners = append(stagedOwners, stagedOwner{original: original, transactionID: transaction.id})
		}
	}
	return nil
}

func loadRoomDeletionTransactions() ([]*roomDeletionTransaction, error) {
	unlock, err := lockRoomDeletionNamespace()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return loadRoomDeletionTransactionsLocked()
}

func loadRoomDeletionTransactionsLocked() ([]*roomDeletionTransaction, error) {
	root := roomDeletionRoot()
	rootInfo, statErr := os.Lstat(root)
	if errors.Is(statErr, os.ErrNotExist) {
		return nil, nil
	}
	if statErr != nil {
		return nil, fmt.Errorf("检查房间删除事务目录失败: %w", statErr)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("房间删除事务目录不是受信任的真实目录: %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("读取房间删除事务目录失败: %w", err)
	}

	journalPaths := make([]string, 0)
	journalIDs := make(map[string]struct{})
	payloadPaths := make(map[string]string)
	temporaryPaths := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(root, name)
		info, infoErr := os.Lstat(path)
		if infoErr != nil {
			return nil, fmt.Errorf("检查房间删除事务命名空间失败 %s: %w", path, infoErr)
		}
		switch {
		case strings.HasSuffix(name, roomDeletionJournalSuffix):
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("房间删除事务清单不是受信任的普通文件: %s", path)
			}
			transactionID := strings.TrimSuffix(name, roomDeletionJournalSuffix)
			if _, err := parseRoomDeletionTransactionID(transactionID); err != nil {
				return nil, fmt.Errorf("房间删除事务清单文件名无效 %s: %w", path, err)
			}
			journalPaths = append(journalPaths, path)
			journalIDs[transactionID] = struct{}{}
		case strings.HasSuffix(name, roomDeletionPayloadSuffix):
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("房间删除事务 payload 不是受信任的真实目录: %s", path)
			}
			transactionID := strings.TrimSuffix(name, roomDeletionPayloadSuffix)
			if _, err := parseRoomDeletionTransactionID(transactionID); err != nil {
				return nil, fmt.Errorf("房间删除事务 payload 目录名无效 %s: %w", path, err)
			}
			payloadPaths[transactionID] = path
		case isRoomDeletionJournalTemporary(name):
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("房间删除事务临时清单不是受信任的普通文件: %s", path)
			}
			temporaryPaths = append(temporaryPaths, path)
		case name == roomDeletionSequenceFile:
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("房间删除事务 creationSequence 文件不是受信任的普通文件: %s", path)
			}
			payload, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil, fmt.Errorf("读取房间删除事务 creationSequence 文件失败 %s: %w", path, readErr)
			}
			if _, parseErr := strconv.ParseUint(strings.TrimSpace(string(payload)), 10, 64); parseErr != nil {
				return nil, fmt.Errorf("房间删除事务 creationSequence 文件无效 %s: %w", path, parseErr)
			}
		default:
			return nil, fmt.Errorf("房间删除事务目录包含未知保留项: %s", path)
		}
	}

	emptyOrphans := make([]string, 0)
	for transactionID, payloadPath := range payloadPaths {
		if _, paired := journalIDs[transactionID]; paired {
			continue
		}
		payloadEntries, readErr := os.ReadDir(payloadPath)
		if readErr != nil {
			return nil, fmt.Errorf("读取孤儿房间删除 payload 失败 %s: %w", payloadPath, readErr)
		}
		if len(payloadEntries) != 0 {
			return nil, fmt.Errorf("发现缺少 canonical journal 的非空房间删除 payload，拒绝启动以保护私有数据: %s", payloadPath)
		}
		emptyOrphans = append(emptyOrphans, payloadPath)
	}

	removedNamespaceEntry := false
	for _, path := range append(emptyOrphans, temporaryPaths...) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("清理无数据的房间删除事务残留失败 %s: %w", path, err)
		}
		removedNamespaceEntry = true
	}
	if removedNamespaceEntry {
		if err := roomDeletionSyncDirectory(root); err != nil {
			return nil, fmt.Errorf("同步已清理的房间删除事务目录失败: %w", err)
		}
	}
	sort.Strings(journalPaths)
	transactions := make([]*roomDeletionTransaction, 0, len(journalPaths))
	for _, journalPath := range journalPaths {
		transaction, err := loadRoomDeletionTransaction(journalPath)
		if err != nil {
			return nil, err
		}
		transactions = append(transactions, transaction)
	}
	if err := orderRoomDeletionTransactions(transactions); err != nil {
		return nil, err
	}
	return transactions, nil
}

func loadRoomDeletionTransaction(journalPath string) (*roomDeletionTransaction, error) {
	journalInfo, err := os.Lstat(journalPath)
	if err != nil {
		return nil, fmt.Errorf("检查房间删除事务清单失败 %s: %w", journalPath, err)
	}
	if !journalInfo.Mode().IsRegular() || journalInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("房间删除事务清单不是受信任的普通文件: %s", journalPath)
	}
	payload, err := os.ReadFile(journalPath)
	if err != nil {
		return nil, fmt.Errorf("读取房间删除事务清单失败 %s: %w", journalPath, err)
	}
	var manifest roomDeletionManifest
	if err := json.Unmarshal(payload, &manifest); err != nil {
		return nil, fmt.Errorf("解析房间删除事务清单失败 %s: %w", journalPath, err)
	}
	if manifest.Version != roomDeletionJournalVersion {
		return nil, fmt.Errorf("房间删除事务清单版本不受支持 %s: %d", journalPath, manifest.Version)
	}
	if manifest.RoomID <= 0 || strings.TrimSpace(manifest.TransactionID) == "" {
		return nil, fmt.Errorf("房间删除事务清单无效 %s: roomId/transactionId 缺失", journalPath)
	}
	if err := validateRoomDeletionTransactionID(manifest.RoomID, manifest.TransactionID); err != nil {
		return nil, fmt.Errorf("房间删除事务清单无效 %s: %w", journalPath, err)
	}
	if err := validateRoomDeletionPhase(manifest.Phase); err != nil {
		return nil, fmt.Errorf("房间删除事务清单无效 %s: %w", journalPath, err)
	}
	if manifest.CleanupAttempts < 0 {
		return nil, fmt.Errorf("房间删除事务清单无效 %s: cleanupAttempts 不能为负数", journalPath)
	}
	root := roomDeletionRoot()
	expectedJournal := filepath.Join(root, manifest.TransactionID+roomDeletionJournalSuffix)
	expectedQuarantine := filepath.Join(root, manifest.TransactionID+roomDeletionPayloadSuffix)
	if !sameRoomDeletionPath(journalPath, expectedJournal) || !sameRoomDeletionPath(manifest.Quarantine, expectedQuarantine) {
		return nil, fmt.Errorf("房间删除事务路径不匹配 %s", journalPath)
	}
	if err := validateRoomDeletionArtifacts(manifest.RoomID, expectedQuarantine, manifest.Artifacts); err != nil {
		return nil, fmt.Errorf("房间删除事务清单不安全 %s: %w", journalPath, err)
	}
	if err := validateRoomDeletionPayload(expectedQuarantine, manifest.Artifacts); err != nil {
		return nil, fmt.Errorf("房间删除事务 payload 不安全 %s: %w", journalPath, err)
	}
	var quarantineInfo os.FileInfo
	if info, statErr := os.Lstat(expectedQuarantine); statErr == nil {
		quarantineInfo = info
		freezeRoomDeletionFileInfo(quarantineInfo)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("检查房间删除事务 payload 身份失败 %s: %w", journalPath, statErr)
	}
	return &roomDeletionTransaction{
		roomID:         manifest.RoomID,
		id:             manifest.TransactionID,
		root:           root,
		quarantine:     expectedQuarantine,
		quarantineInfo: quarantineInfo,
		manifestPath:   expectedJournal,
		manifest:       manifest,
		artifacts:      append([]roomDeletionArtifact(nil), manifest.Artifacts...),
	}, nil
}

// validateQuarantineIdentity performs an operation-time identity check. A
// journal is durable, but its path can still be swapped by another actor after
// startup validation. os.SameFile catches replacement by another real
// directory as well as the simpler symlink/reparse case.
func (transaction *roomDeletionTransaction) validateQuarantineIdentity() error {
	if transaction == nil {
		return errors.New("删除事务为空")
	}
	current, err := os.Lstat(transaction.quarantine)
	if transaction.quarantineInfo == nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("payload 目录在加载后意外出现")
	}
	if err != nil {
		return err
	}
	if !current.IsDir() || current.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("payload 不是受信任的真实目录: %s", transaction.quarantine)
	}
	if !roomDeletionSameFile(transaction.quarantineInfo, current) {
		return fmt.Errorf("payload 目录已被替换: %s", transaction.quarantine)
	}
	return nil
}

func validateRoomDeletionTransactionID(roomID int, transactionID string) error {
	parsedRoomID, err := parseRoomDeletionTransactionID(transactionID)
	if err != nil {
		return err
	}
	if parsedRoomID != roomID {
		return fmt.Errorf("transactionId 与 roomId 不匹配")
	}
	return nil
}

func parseRoomDeletionTransactionID(transactionID string) (int, error) {
	if !strings.HasPrefix(transactionID, "room-") {
		return 0, fmt.Errorf("transactionId 前缀无效")
	}
	remainder := strings.TrimPrefix(transactionID, "room-")
	separator := strings.IndexByte(remainder, '-')
	if separator <= 0 {
		return 0, fmt.Errorf("transactionId 格式无效")
	}
	roomID, err := strconv.Atoi(remainder[:separator])
	if err != nil || roomID <= 0 || strconv.Itoa(roomID) != remainder[:separator] {
		return 0, fmt.Errorf("transactionId roomId 无效")
	}
	prefix := fmt.Sprintf("room-%d-", roomID)
	randomSuffix := strings.TrimPrefix(transactionID, prefix)
	if len(randomSuffix) != 24 || randomSuffix != strings.ToLower(randomSuffix) {
		return 0, fmt.Errorf("transactionId 随机后缀格式无效")
	}
	if _, err := hex.DecodeString(randomSuffix); err != nil {
		return 0, fmt.Errorf("transactionId 随机后缀不是十六进制: %w", err)
	}
	return roomID, nil
}

func validateRoomDeletionPhase(phase roomDeletionPhase) error {
	switch phase {
	case roomDeletionPhaseCreated,
		roomDeletionPhaseStaging,
		roomDeletionPhaseStaged,
		roomDeletionPhaseDBCommitted,
		roomDeletionPhaseRestoring,
		roomDeletionPhaseRestorePending,
		roomDeletionPhaseRestored,
		roomDeletionPhaseCleanupPending,
		roomDeletionPhasePurged:
		return nil
	default:
		return fmt.Errorf("未知删除事务阶段 %q", phase)
	}
}

func validateRoomDeletionArtifacts(roomID int, quarantine string, artifacts []roomDeletionArtifact) error {
	allowed := map[string]string{
		"room-log":       config.RoomLogFile(roomID),
		"room-directory": filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID)),
	}
	for index, path := range generatedRoomConfigPaths(roomID) {
		allowed[fmt.Sprintf("generated-config-%d", index+1)] = path
	}
	seenKinds := make(map[string]struct{}, len(artifacts))
	lastKindOrder := -1
	kindOrder := map[string]int{
		"room-log":           0,
		"room-directory":     1,
		"generated-config-1": 2,
		"generated-config-2": 3,
		"generated-config-3": 4,
	}
	for index, artifact := range artifacts {
		expectedOriginal, ok := allowed[artifact.Kind]
		if !ok || !sameRoomDeletionPath(artifact.Original, expectedOriginal) {
			return fmt.Errorf("artifact %q original 路径不允许", artifact.Kind)
		}
		if _, duplicate := seenKinds[artifact.Kind]; duplicate {
			return fmt.Errorf("artifact %q 重复", artifact.Kind)
		}
		seenKinds[artifact.Kind] = struct{}{}
		order := kindOrder[artifact.Kind]
		if order <= lastKindOrder {
			return fmt.Errorf("artifact %q 顺序无效", artifact.Kind)
		}
		lastKindOrder = order
		expectedStaged := filepath.Join(quarantine, fmt.Sprintf("%02d-%s", index, artifact.Kind))
		if !sameRoomDeletionPath(artifact.Staged, expectedStaged) {
			return fmt.Errorf("artifact %q staged 路径不匹配", artifact.Kind)
		}
		switch artifact.State {
		case roomDeletionArtifactPlanned, roomDeletionArtifactMoved, roomDeletionArtifactRestored:
		default:
			return fmt.Errorf("artifact %q 状态无效: %q", artifact.Kind, artifact.State)
		}
	}
	return nil
}

func validateRoomDeletionPayload(quarantine string, artifacts []roomDeletionArtifact) error {
	quarantineInfo, err := os.Lstat(quarantine)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查 payload 目录失败: %w", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && (!quarantineInfo.IsDir() || quarantineInfo.Mode()&os.ModeSymlink != 0) {
		return fmt.Errorf("payload 不是受信任的真实目录: %s", quarantine)
	}

	expectedEntries := make(map[string]string, len(artifacts))
	for _, artifact := range artifacts {
		expectedEntries[filepath.Base(artifact.Staged)] = artifact.Kind
	}
	entries, err := os.ReadDir(quarantine)
	if err != nil {
		return fmt.Errorf("读取 payload 目录失败: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(quarantine, name)
		if name == "manifest.json" || isRoomDeletionJournalTemporary(name) {
			info, statErr := os.Lstat(path)
			if statErr != nil {
				return fmt.Errorf("检查 payload 内部文件 %q 失败: %w", name, statErr)
			}
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("payload 内部文件 %q 不是受信任的普通文件", name)
			}
			continue
		}
		if _, expected := expectedEntries[name]; !expected {
			return fmt.Errorf("payload 包含 journal 未列出的顶层项 %q", name)
		}
	}
	for name, kind := range expectedEntries {
		if _, statErr := os.Lstat(filepath.Join(quarantine, name)); statErr == nil {
			continue
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("检查 artifact %q 失败: %w", kind, statErr)
		}
		// A missing staged path is valid only because rollback also checks the
		// canonical original path. This covers a crash after a successful restore.
	}
	for _, artifact := range artifacts {
		info, statErr := os.Lstat(artifact.Staged)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return fmt.Errorf("检查 artifact %q 失败: %w", artifact.Kind, statErr)
		}
		if artifact.Kind == "room-directory" {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("artifact %q 不是受信任的真实目录", artifact.Kind)
			}
			if err := rejectRoomDeletionMountedDirectories(artifact.Staged); err != nil {
				return fmt.Errorf("artifact %q 包含不安全挂载: %w", artifact.Kind, err)
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("artifact %q 不是受信任的普通文件", artifact.Kind)
		}
	}
	return nil
}

func rejectRoomDeletionMountedDirectories(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			return nil
		}
		mounted, err := managedPathIsMountPoint(path)
		if err != nil {
			return err
		}
		if mounted {
			return fmt.Errorf("拒绝处理挂载目录: %s", path)
		}
		return nil
	})
}

func isRoomDeletionJournalTemporary(name string) bool {
	return strings.HasPrefix(name, ".room-delete-journal-") && strings.HasSuffix(name, ".tmp")
}

func sameRoomDeletionPath(left, right string) bool {
	leftAbsolute, leftErr := filepath.Abs(filepath.Clean(left))
	rightAbsolute, rightErr := filepath.Abs(filepath.Clean(right))
	if leftErr != nil || rightErr != nil {
		return false
	}
	return roomDeletionPathsEqual(leftAbsolute, rightAbsolute)
}

func logRoomDeletionCleanupPending(report RoomDeletionReconcileReport) {
	for _, pending := range report.CleanupPending {
		log.Printf("[WARN] 房间 %d 删除清理仍待处理: journal=%s quarantine=%s error=%s", pending.RoomID, pending.Journal, pending.Quarantine, pending.Error)
	}
}
