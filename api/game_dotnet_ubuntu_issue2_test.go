//go:build linux

package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue2UbuntuDotNetRefreshesPackageListsOnce(t *testing.T) {
	info, _, err := detectSupportedDotNetRepo()
	if err != nil || info.ID != "ubuntu" {
		t.Skip("Ubuntu-specific command sequence")
	}

	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("ISSUE2_DOTNET_COMMAND_LOG", filepath.Join(bin, "calls"))
	t.Setenv("ISSUE2_DOTNET_READY", filepath.Join(bin, "ready"))
	for name, script := range map[string]string{
		"dotnet":             "if [ -e \"$ISSUE2_DOTNET_READY\" ]; then printf 'Microsoft.NETCore.App 9.0.23 [/test/runtime]\\n'; fi",
		"dpkg-query":         "exit 1",
		"apt-get":            "printf 'apt-get %s\\n' \"$*\" >> \"$ISSUE2_DOTNET_COMMAND_LOG\"\ncase \"$*\" in *dotnet-runtime-9.0*) : > \"$ISSUE2_DOTNET_READY\";; esac",
		"add-apt-repository": "printf 'add-apt-repository %s\\n' \"$*\" >> \"$ISSUE2_DOTNET_COMMAND_LOG\"\ncase \" $* \" in *' --no-update '*|*' -n '*) ;; *) printf 'apt-get update (implicit)\\n' >> \"$ISSUE2_DOTNET_COMMAND_LOG\";; esac",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := installDotNetRuntimeForAction("tshock6", "install", "9.0"); err != nil {
		t.Fatalf("install runtime through command fixtures: %v", err)
	}
	t.Cleanup(func() { clearActiveGameTask("tshock6") })
	calls, err := os.ReadFile(os.Getenv("ISSUE2_DOTNET_COMMAND_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(calls), "apt-get update "); count != 1 {
		t.Fatalf("Ubuntu setup should refresh package metadata once, got %d:\n%s", count, calls)
	}
}
