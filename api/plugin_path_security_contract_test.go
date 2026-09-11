package api

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terraria-panel/config"

	"github.com/gin-gonic/gin"
)

func TestValidatePluginFileNameRejectsWindowsAliasesAndAcceptsOrdinaryDLLs(t *testing.T) {
	for _, name := range []string{"Fixture.dll", "My Plugin.DLL", "name..part.dll"} {
		if got, err := validatePluginFileName(name); err != nil || got != name {
			t.Fatalf("valid plugin name %q rejected: got=%q err=%v", name, got, err)
		}
	}
	for _, name := range []string{
		"", ".", "..", ".dll", "../Fixture.dll", `..\Fixture.dll`, "nested/Fixture.dll", `nested\Fixture.dll`,
		"Fixture.txt", " Fixture.dll", "Fixture.dll ", "Fixture.dll:stream", "Fixture<.dll", "Fixture>.dll",
		"Fixture\".dll", "Fixture|.dll", "Fixture?.dll", "Fixture*.dll", "CON.dll", "PRN.dll", "AUX.dll",
		"NUL.dll", "COM1.dll", "LPT9.dll", "Fixture\x00.dll",
	} {
		if got, err := validatePluginFileName(name); err == nil {
			t.Fatalf("unsafe plugin name %q accepted as %q", name, got)
		}
	}
}

func TestNormalizePluginConfigRelativePathRejectsTraversalAndWindowsAliases(t *testing.T) {
	for _, value := range []string{"../config.json", `..\config.json`, "/outside/config.json", `C:\outside\config.json`, "plugin/config.json:stream", "CON/config.json", "plugin/../config.json", "plugin//config.json"} {
		if got := normalizePluginConfigRelativePath(value); got != "" {
			t.Fatalf("unsafe config path %q normalized to %q", value, got)
		}
	}
	for _, value := range []string{"config.json", "Plugins/Example.json", "sscconfig.json"} {
		if got := normalizePluginConfigRelativePath(value); got != value {
			t.Fatalf("ordinary config path %q normalized to %q", value, got)
		}
	}
}

func TestPluginPathRejectsSymlinkParentBeforeDirectoryCreation(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(external, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	requested := filepath.Join(alias, "ServerPlugins")
	if err := ensurePluginDirectory(requested); err == nil {
		t.Fatal("symlink parent accepted")
	}
	if _, err := os.Stat(filepath.Join(external, "ServerPlugins")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink parent caused external directory creation: %v", err)
	}
}

func TestAtomicPluginWritePublishesCompleteFileAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Fixture.dll")
	if err := atomicWritePluginBytes(target, []byte("complete-plugin"), 0644); err != nil {
		t.Fatalf("atomic plugin write: %v", err)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "complete-plugin" {
		t.Fatalf("published plugin content=%q err=%v", content, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".panel-plugin-*")); len(matches) != 0 {
		t.Fatalf("temporary plugin files remain: %v", matches)
	}
}

func TestAtomicPluginCopyRejectsSymlinkSource(t *testing.T) {
	dir := t.TempDir()
	external := filepath.Join(t.TempDir(), "external.dll")
	if err := os.WriteFile(external, []byte("external"), 0600); err != nil {
		t.Fatalf("write external source: %v", err)
	}
	link := filepath.Join(dir, "link.dll")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := atomicCopyPluginFile(link, filepath.Join(dir, "copy.dll")); err == nil {
		t.Fatal("symlink source accepted")
	}
}

func TestPluginConfigResolveRejectsSymlinkRootAndTarget(t *testing.T) {
	oldServersDir := config.ServersDir
	defer func() { config.ServersDir = oldServersDir }()
	base := t.TempDir()
	config.ServersDir = base
	root := filepath.Join(base, "tshock")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatalf("create config root: %v", err)
	}
	if _, _, err := resolvePluginConfigPath("../outside.json"); err == nil {
		t.Fatal("traversal config path accepted")
	}
	external := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(external, []byte("outside"), 0600); err != nil {
		t.Fatalf("write external config: %v", err)
	}
	link := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Dir(external), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, _, err := resolvePluginConfigPath("alias/outside.json"); err == nil {
		t.Fatal("symlink config target accepted")
	}
}

func TestMultipartPluginFilenameAliasesAreRejectedByCommonReader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, filename := range []string{`../Fixture.dll`, `..\Fixture.dll`, `Fixture.dll:stream`, `Fixture.txt`, " Fixture.dll"} {
		t.Run(strings.ReplaceAll(filename, "\\", "_"), func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", filename)
			if err != nil {
				t.Fatalf("create multipart part: %v", err)
			}
			_, _ = part.Write([]byte("plugin"))
			_ = writer.Close()
			request := httptest.NewRequest(http.MethodPost, "/plugins", &body)
			request.Header.Set("Content-Type", writer.FormDataContentType())
			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = request
			if _, ok := getUploadedPluginFile(context); ok {
				t.Fatalf("unsafe multipart filename %q accepted", filename)
			}
		})
	}
}
