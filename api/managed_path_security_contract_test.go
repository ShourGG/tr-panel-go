package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"terraria-panel/config"
	"terraria-panel/roomcoord"

	"github.com/gin-gonic/gin"
)

type blockingReadResponseWriter struct {
	*httptest.ResponseRecorder
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
}

func (writer *blockingReadResponseWriter) Write(payload []byte) (int, error) {
	writer.enteredOnce.Do(func() { close(writer.entered) })
	<-writer.release
	return writer.ResponseRecorder.Write(payload)
}

func (writer *blockingReadResponseWriter) releaseWrite() {
	writer.releaseOnce.Do(func() { close(writer.release) })
}

func createManagedSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink/junction creation is unavailable: %v", err)
	}
}

func TestManagedPathRejectsSymlinkComponentAndTarget(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 1)
	roomRoot := filepath.Join(dataDir, "rooms", "room-1")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(roomRoot), 0755); err != nil {
		t.Fatal(err)
	}
	createManagedSymlinkOrSkip(t, outside, roomRoot)

	target := filepath.Join(roomRoot, "Worlds", "world.wld")
	if _, err := validateManagedPathTarget(config.DataDir, target, true); err == nil || !errors.Is(err, errManagedPathAlias) {
		t.Fatalf("symlink room component accepted: %v", err)
	}

	regularRoom := filepath.Join(dataDir, "rooms", "room-2")
	if err := os.MkdirAll(regularRoom, 0755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "outside.wld")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(regularRoom, "link.wld")
	createManagedSymlinkOrSkip(t, outsideFile, link)
	if _, err := validateManagedPathTarget(config.DataDir, link, false); err == nil || !errors.Is(err, errManagedPathAlias) {
		t.Fatalf("symlink target accepted: %v", err)
	}
}

func TestWriteFileRefusesSymlinkInsteadOfFollowingIt(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 1)
	roomRoot := filepath.Join(dataDir, "rooms", "room-1")
	if err := os.MkdirAll(roomRoot, 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(roomRoot, "link.txt")
	createManagedSymlinkOrSkip(t, outside, link)

	response := performFileMutationJSONRequest(t, WriteFile, http.MethodPost, "/mutation", `{"path":"rooms/room-1/link.txt","content":"changed"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("WriteFile status=%d body=%s", response.Code, response.Body.String())
	}
	contents, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "original" {
		t.Fatalf("WriteFile followed symlink and changed outside file: %q", contents)
	}
}

func TestReadFileHoldsRoomMutationReaderUntilReadCompletes(t *testing.T) {
	_, dataDir := configureFileMutationTest(t, 1)
	roomRoot := filepath.Join(dataDir, "rooms", "room-1")
	if err := os.MkdirAll(roomRoot, 0755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(roomRoot, "read.txt")
	if err := os.WriteFile(filePath, []byte("read-me"), 0600); err != nil {
		t.Fatal(err)
	}

	deleteUnlock := roomcoord.LockLifecycle(1)
	defer deleteUnlock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performFileMutationJSONRequest(t, ReadFile, http.MethodGet, "/mutation?path=rooms%2Froom-1%2Fread.txt", "")
	}()
	select {
	case response := <-done:
		t.Fatalf("ReadFile bypassed lifecycle writer: status=%d body=%s", response.Code, response.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
	deleteUnlock()
	select {
	case response := <-done:
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "read-me") {
			t.Fatalf("ReadFile after release status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile did not resume after lifecycle writer release")
	}
}

func TestReadFileLongLivedResponseBlocksConcurrentDelete(t *testing.T) {
	fixture := newRoomDeletionAPIFixture(t, "vanilla")
	target := filepath.Join(fixture.roomDir, "long-read.txt")
	if err := os.WriteFile(target, []byte("long-lived-read"), 0600); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/file", ReadFile)
	writer := &blockingReadResponseWriter{
		ResponseRecorder: httptest.NewRecorder(),
		entered:          make(chan struct{}),
		release:          make(chan struct{}),
	}
	t.Cleanup(writer.releaseWrite)
	relative := filepath.ToSlash(filepath.Join("rooms", fmt.Sprintf("room-%d", fixture.room.ID), "long-read.txt"))
	readDone := make(chan struct{})
	go func() {
		router.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/file?path="+url.QueryEscape(relative), nil))
		close(readDone)
	}()
	select {
	case <-writer.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile did not reach its response while holding the file handle")
	}

	deleteDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { deleteDone <- fixture.delete() }()
	select {
	case response := <-deleteDone:
		t.Fatalf("DELETE bypassed the long-lived ReadFile response: status=%d body=%s", response.Code, response.Body.String())
	case <-time.After(150 * time.Millisecond):
	}
	if content, err := os.ReadFile(target); err != nil || string(content) != "long-lived-read" {
		t.Fatalf("DELETE changed the file while ReadFile held its handle: content=%q err=%v", content, err)
	}

	writer.releaseWrite()
	select {
	case <-readDone:
		if writer.Code != http.StatusOK || !strings.Contains(writer.Body.String(), "long-lived-read") {
			t.Fatalf("ReadFile response status=%d body=%s", writer.Code, writer.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile did not finish after releasing the response writer")
	}
	select {
	case response := <-deleteDone:
		if response.Code != http.StatusOK {
			t.Fatalf("DELETE after ReadFile release status=%d body=%s", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE did not resume after ReadFile released its handle")
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("room file survived completed DELETE: %v", err)
	}
}
