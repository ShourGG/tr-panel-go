package api

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"terraria-panel/config"
)

func TestSteamCMDStateRequiresSuccessfulInitializationMarker(t *testing.T) {
	oldDataDir := config.DataDir
	t.Cleanup(func() { config.DataDir = oldDataDir })
	config.DataDir = t.TempDir()

	_, launcherPath, runtimePath := getSteamCMDPaths()
	if err := os.MkdirAll(filepath.Dir(launcherPath), 0755); err != nil {
		t.Fatalf("create SteamCMD directory: %v", err)
	}
	if err := os.WriteFile(launcherPath, []byte("launcher"), 0755); err != nil {
		t.Fatalf("create SteamCMD launcher: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(filepath.Dir(runtimePath), 0755); err != nil {
			t.Fatalf("create SteamCMD runtime directory: %v", err)
		}
		if err := os.WriteFile(runtimePath, []byte("runtime"), 0755); err != nil {
			t.Fatalf("create SteamCMD runtime: %v", err)
		}
	}

	installed, ready, _, _, message := getSteamCMDState()
	if !installed {
		t.Fatal("SteamCMD should be reported as installed when the launcher exists")
	}
	if ready {
		t.Fatal("SteamCMD must not be ready before successful initialization marker exists")
	}
	if !strings.Contains(message, "初始化") {
		t.Fatalf("state message = %q, want initialization guidance", message)
	}

	if err := markSteamCMDReady(); err != nil {
		t.Fatalf("write SteamCMD ready marker: %v", err)
	}
	installed, ready, _, _, message = getSteamCMDState()
	if !installed || !ready {
		t.Fatalf("SteamCMD state after marker = installed:%v ready:%v message:%q", installed, ready, message)
	}
}

func TestSteamCMDWorkshopContentDirsIncludeRuntimeDefaults(t *testing.T) {
	steamcmdDir := filepath.Join(t.TempDir(), "steamcmd")
	homeDir := filepath.Join(t.TempDir(), "home")

	linuxDirs := steamCMDWorkshopContentDirsForRuntime("linux", steamcmdDir, homeDir)
	for _, want := range []string{
		filepath.Join(steamcmdDir, "steamapps", "workshop", "content", TMODLOADER_APPID),
		filepath.Join("/root/Steam", "steamapps", "workshop", "content", TMODLOADER_APPID),
		filepath.Join(homeDir, "Steam", "steamapps", "workshop", "content", TMODLOADER_APPID),
		filepath.Join(homeDir, ".steam", "steam", "steamapps", "workshop", "content", TMODLOADER_APPID),
	} {
		if !containsPath(linuxDirs, want) {
			t.Fatalf("linux Workshop content dirs = %v, missing %q", linuxDirs, want)
		}
	}

	windowsDirs := steamCMDWorkshopContentDirsForRuntime("windows", steamcmdDir, homeDir)
	for _, steamRoot := range []string{
		filepath.FromSlash("C:/Program Files (x86)/Steam"),
		filepath.FromSlash("D:/Steam"),
		filepath.FromSlash("E:/Steam"),
	} {
		want := filepath.Join(steamRoot, "steamapps", "workshop", "content", TMODLOADER_APPID)
		if !containsPath(windowsDirs, want) {
			t.Fatalf("windows Workshop content dirs = %v, missing %q", windowsDirs, want)
		}
	}
}

func TestCountSteamCMDDownloadedModsDeduplicatesValidWorkshopDirectories(t *testing.T) {
	firstRoot := t.TempDir()
	secondRoot := t.TempDir()
	for _, path := range []string{
		filepath.Join(firstRoot, "2619954303"),
		filepath.Join(firstRoot, "3000000000"),
		filepath.Join(secondRoot, "2619954303"),
		filepath.Join(secondRoot, "not-a-workshop-id"),
	} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatalf("create Workshop fixture %s: %v", path, err)
		}
	}
	if err := os.WriteFile(filepath.Join(firstRoot, "steamapps.txt"), []byte("not a Workshop directory"), 0644); err != nil {
		t.Fatalf("write non-directory fixture: %v", err)
	}

	if got := countSteamCMDDownloadedMods([]string{firstRoot, secondRoot}); got != 2 {
		t.Fatalf("downloaded Workshop count = %d, want 2", got)
	}
}

func containsPath(paths []string, want string) bool {
	for _, path := range paths {
		if path == want {
			return true
		}
	}
	return false
}
