package scheduler

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
)

func TestBuildRestartCommandUsesNestedVanillaBinaryAndGeneratedConfig(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir := config.DataDir, config.ServersDir
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
	})

	serverDir := filepath.Join(config.ServersDir, "vanilla", "1458", "Linux")
	if runtime.GOOS == "windows" {
		serverDir = filepath.Join(config.ServersDir, "vanilla", "1458", "Windows")
	}
	if err := os.MkdirAll(serverDir, 0755); err != nil {
		t.Fatal(err)
	}
	serverName := "TerrariaServer.bin.x86_64"
	if runtime.GOOS == "windows" {
		serverName = "TerrariaServer.exe"
	}
	serverPath := filepath.Join(serverDir, serverName)
	if err := os.WriteFile(serverPath, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(config.DataDir, "configs", "room-18-config.txt")
	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("port=7788\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cmd, args, workDir, err := buildRestartCommand(&models.Room{ID: 18, ServerType: "vanilla"})
	if err != nil {
		t.Fatalf("build vanilla restart command: %v", err)
	}
	if cmd != serverPath {
		t.Fatalf("restart command=%q, want nested binary %q", cmd, serverPath)
	}
	if workDir != serverDir {
		t.Fatalf("restart workdir=%q, want %q", workDir, serverDir)
	}
	if len(args) != 2 || args[0] != "-config" || args[1] != configPath {
		t.Fatalf("restart args=%v, want [-config %s]", args, configPath)
	}
}

func TestBuildRestartCommandUsesRoomScopedTShockConfigPath(t *testing.T) {
	root := t.TempDir()
	oldDataDir, oldServersDir := config.DataDir, config.ServersDir
	config.DataDir = filepath.Join(root, "data")
	config.ServersDir = filepath.Join(root, "servers")
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.ServersDir = oldServersDir
	})

	roomDir := filepath.Join(config.DataDir, "rooms", "room-19")
	roomTShockDir := filepath.Join(roomDir, "tshock")
	if err := os.MkdirAll(roomTShockDir, 0755); err != nil {
		t.Fatal(err)
	}
	serverName := "TShock.Server"
	if runtime.GOOS == "windows" {
		serverName += ".exe"
	}
	serverPath := filepath.Join(roomTShockDir, serverName)
	if err := os.WriteFile(serverPath, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(config.DataDir, "configs", "room-19-tshock.properties")
	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("port=7799\n"), 0644); err != nil {
		t.Fatal(err)
	}

	room := &models.Room{ID: 19, ServerType: "tshock", Port: 7799, WorldFile: "world.wld"}
	cmd, args, workDir, err := buildRestartCommand(room)
	if err != nil {
		t.Fatalf("build TShock restart command: %v", err)
	}
	if runtime.GOOS == "windows" {
		if cmd != serverPath {
			t.Fatalf("restart command=%q, want %q", cmd, serverPath)
		}
	} else if cmd != serverPath && cmd != "dotnet" {
		t.Fatalf("restart command=%q, want native path or dotnet", cmd)
	}
	if workDir != roomTShockDir {
		t.Fatalf("restart workdir=%q, want %q", workDir, roomTShockDir)
	}
	joined := strings.Join(args, "\x00")
	for _, expected := range []string{"-config", configPath, "-configpath", roomTShockDir, "-worldpath", roomDir, "-port", "7799"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("restart args=%v missing %q", args, expected)
		}
	}
}

func TestBuildRestartCommandRejectsNilRoom(t *testing.T) {
	if _, _, _, err := buildRestartCommand(nil); err == nil {
		t.Fatal("nil room should be rejected")
	}
}

func TestRestartHandlerUsesSharedRestartLifecycleBeforeLegacyStop(t *testing.T) {
	store := &restartContractRoomStorage{room: &models.Room{ID: 22, ServerType: "vanilla", Status: "running"}}
	events := make([]string, 0, 2)
	handler := NewRestartHandler(store, func(roomID int) error {
		events = append(events, fmt.Sprintf("callback:%d", roomID))
		return nil
	})
	if err := handler.RestartRoom(22); err != nil {
		t.Fatalf("shared lifecycle restart: %v", err)
	}
	if !reflect.DeepEqual(events, []string{"callback:22"}) {
		t.Fatalf("shared restart callback events=%v, want callback only", events)
	}
	if len(store.statusUpdates) != 0 {
		t.Fatalf("shared restart path performed legacy status updates: %v", store.statusUpdates)
	}
}

type restartContractRoomStorage struct {
	room          *models.Room
	statusUpdates []string
}

func (s *restartContractRoomStorage) GetAll() ([]models.Room, error) { return nil, nil }
func (s *restartContractRoomStorage) GetByID(id int) (*models.Room, error) {
	if s.room == nil || s.room.ID != id {
		return nil, nil
	}
	copy := *s.room
	return &copy, nil
}
func (s *restartContractRoomStorage) Create(*models.Room) error { return nil }
func (s *restartContractRoomStorage) Update(*models.Room) error { return nil }
func (s *restartContractRoomStorage) Delete(int) error          { return nil }

func (s *restartContractRoomStorage) UpdateStatus(id int, status string, pid int) error {
	s.statusUpdates = append(s.statusUpdates, fmt.Sprintf("%d:%s:%d", id, status, pid))
	return nil
}
func (s *restartContractRoomStorage) UpdateAdminToken(int, string) error {
	return nil
}

func TestRestartHandlerRejectsMissingRoomWithoutPanicking(t *testing.T) {
	handler := NewRestartHandler(&backupContractRoomStorage{})
	if err := handler.RestartRoom(999); err == nil {
		t.Fatal("missing room should be rejected")
	}
}
