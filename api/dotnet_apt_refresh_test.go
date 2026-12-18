package api

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests use the fake package manager of dotnet_package_runner_test.go.
// Ubuntu installs up to v1.5.4 ran a plain "apt-get update", so an unrelated
// source that could not be fetched was only a warning. The strict refresh
// must keep that working while still failing early for the .NET source.

const (
	strictAptUpdateCall  = "apt-get update -qq -o APT::Update::Error-Mode=any | https_proxy="
	lenientAptUpdateCall = "apt-get update -qq | https_proxy="
)

func requireHelperCalls(t *testing.T, dir string, want ...string) {
	t.Helper()
	calls := readHelperCalls(t, dir)
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("package commands =\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestUbuntuDotNetInstallContinuesWhenOnlyAnUnrelatedSourceFails(t *testing.T) {
	runner, dir, progress := newHelperPackageCommandRunner(t, "update-other-source-fails")
	if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0"); err != nil {
		t.Fatalf("install stopped at an unrelated source: %v", err)
	}
	requireHelperCalls(t, dir,
		"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
		"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
		strictAptUpdateCall,
		lenientAptUpdateCall,
		"apt-get install -y dotnet-runtime-9.0 | https_proxy=",
	)
	if !strings.Contains(progress.all(), "与 .NET 无关") || !strings.Contains(progress.all(), "https://download.docker.com/") {
		t.Fatalf("progress does not report the ignored source:\n%s", progress.all())
	}
}

func TestUbuntuDotNetInstallStopsWhenTheDotNetSourceFails(t *testing.T) {
	for _, mode := range []string{"update-dotnet-source-fails", "update-unknown-failure"} {
		t.Run(mode, func(t *testing.T) {
			runner, dir, _ := newHelperPackageCommandRunner(t, mode)
			err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0")
			if err == nil || !strings.Contains(err.Error(), "apt-get update 失败") || !strings.Contains(err.Error(), "Some index files failed to download") {
				t.Fatalf("error = %v, want the refresh failure with apt's output", err)
			}
			if mode == "update-dotnet-source-fails" && !strings.Contains(err.Error(), "ppa.launchpadcontent.net/dotnet/backports") {
				t.Fatalf("error %q does not show the failing .NET source", err)
			}
			requireHelperCalls(t, dir,
				"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
				"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
				strictAptUpdateCall,
			)
		})
	}
}

func TestUbuntuDotNetInstallFailureNamesTheIgnoredSources(t *testing.T) {
	runner, _, _ := newHelperPackageCommandRunner(t, "update-other-source-fails-install-fails")
	err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0")
	if err == nil || !strings.Contains(err.Error(), "Unable to locate package dotnet-runtime-9.0") ||
		!strings.Contains(err.Error(), "已忽略") || !strings.Contains(err.Error(), "https://download.docker.com/") {
		t.Fatalf("error = %v, want the install failure together with the ignored source", err)
	}
}

func useFakeDotNetRepairAptConfig(t *testing.T) *[]string {
	t.Helper()
	var steps []string
	oldWrite, oldRemove := writeDotNetBackportsPreferenceFile, removeMicrosoftDotNetSourceFiles
	writeDotNetBackportsPreferenceFile = func() error { steps = append(steps, "write preference"); return nil }
	removeMicrosoftDotNetSourceFiles = func() { steps = append(steps, "remove microsoft sources") }
	t.Cleanup(func() { writeDotNetBackportsPreferenceFile, removeMicrosoftDotNetSourceFiles = oldWrite, oldRemove })
	return &steps
}

const (
	repairSetupCalls = "dpkg -r packages-microsoft-prod | https_proxy=\n" +
		"apt-get install -y --no-install-recommends software-properties-common | https_proxy=\n" +
		"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy="
	repairRuntimeCalls = "apt-get remove -y dotnet* aspnet* netstandard* | https_proxy=\n" +
		"apt-get autoremove -y | https_proxy=\n" +
		"apt-get install -y dotnet-runtime-6.0 dotnet-runtime-8.0 dotnet-runtime-9.0 | https_proxy="
)

// The repair removes every installed .NET package before reinstalling them.
// A refresh that fails after that would leave rooms of every .NET server type
// without a runtime, so the sources are set up and refreshed first.
func TestUbuntuDotNetRepairRefreshesSourcesBeforeRemovingRuntimes(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "ok")
	steps := useFakeDotNetRepairAptConfig(t)
	if err := runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"); err != nil {
		t.Fatal(err)
	}
	requireHelperCalls(t, dir, strings.Split(repairSetupCalls+"\n"+strictAptUpdateCall+"\n"+repairRuntimeCalls, "\n")...)
	if strings.Join(*steps, ", ") != "remove microsoft sources, write preference" {
		t.Fatalf("apt configuration steps = %v", *steps)
	}
}

func TestUbuntuDotNetRepairKeepsRuntimesWhenTheRefreshFails(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "update-dotnet-source-fails")
	useFakeDotNetRepairAptConfig(t)
	err := runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports")
	if err == nil || !strings.Contains(err.Error(), "已安装的 .NET 运行时尚未改动") || !strings.Contains(err.Error(), "ppa.launchpadcontent.net/dotnet/backports") {
		t.Fatalf("error = %v, want a refresh failure that says the runtimes are untouched", err)
	}
	requireHelperCalls(t, dir, strings.Split(repairSetupCalls+"\n"+strictAptUpdateCall, "\n")...)
}

func TestUbuntuDotNetRepairContinuesWhenOnlyAnUnrelatedSourceFails(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "update-other-source-fails")
	useFakeDotNetRepairAptConfig(t)
	if err := runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"); err != nil {
		t.Fatalf("repair stopped at an unrelated source: %v", err)
	}
	requireHelperCalls(t, dir, strings.Split(repairSetupCalls+"\n"+strictAptUpdateCall+"\n"+lenientAptUpdateCall+"\n"+repairRuntimeCalls, "\n")...)
}

func TestUbuntuDotNetRepairReturnsActionErrorsUnwrapped(t *testing.T) {
	runner, _, _ := newHelperPackageCommandRunner(t, "dpkg-interrupted")
	useFakeDotNetRepairAptConfig(t)
	message := requireActionError(t, runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"), "dpkg --configure -a")
	if strings.Contains(message, "| output=") {
		t.Fatalf("the instruction is buried in raw output: %q", message)
	}
}

func TestDebianDotNetInstallScopesTheRefreshFailureToTheMicrosoftSource(t *testing.T) {
	oldDownload := downloadDebianDotNetRepoPackageFile
	t.Cleanup(func() { downloadDebianDotNetRepoPackageFile = oldDownload })
	downloadDebianDotNetRepoPackageFile = func(string) (string, error) {
		path := filepath.Join(t.TempDir(), "packages-microsoft-prod.deb")
		return path, os.WriteFile(path, []byte("fake repository package"), 0600)
	}
	repoCall := func(calls []string) string {
		if len(calls) == 0 || !strings.HasPrefix(calls[0], "dpkg --force-confmiss -i ") {
			t.Fatalf("first command = %v, want the repository package install", calls)
		}
		return calls[0]
	}

	t.Run("unrelated source", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "update-other-source-fails")
		err := installDebianDotNetRuntime(runner, "install", "9.0")
		// The final check runs the host's dotnet; only the package steps matter here.
		if err != nil && strings.Contains(err.Error(), "更新 Debian 软件包列表失败") {
			t.Fatalf("install stopped at an unrelated source: %v", err)
		}
		calls := readHelperCalls(t, dir)
		requireHelperCalls(t, dir, repoCall(calls), strictAptUpdateCall, lenientAptUpdateCall,
			"apt-get install -y --no-remove dotnet-runtime-9.0 | https_proxy=")
	})

	t.Run("Microsoft source", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "update-microsoft-source-fails")
		err := installDebianDotNetRuntime(runner, "install", "9.0")
		if err == nil || !strings.Contains(err.Error(), "更新 Debian 软件包列表失败") || !strings.Contains(err.Error(), "packages.microsoft.com/debian/12") {
			t.Fatalf("error = %v, want the refresh failure naming the Microsoft source", err)
		}
		var exitErr interface{ ExitCode() int }
		if !errors.As(err, &exitErr) {
			t.Fatalf("error %v does not wrap the apt-get exit status", err)
		}
		calls := readHelperCalls(t, dir)
		requireHelperCalls(t, dir, repoCall(calls), strictAptUpdateCall)
	})
}

func TestAptUpdateSourceFailureLines(t *testing.T) {
	output := strings.Join([]string{
		"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease",
		"Err:2 https://download.docker.com/linux/ubuntu noble InRelease",
		"  Could not connect to download.docker.com:443",
		"W: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect",
		"E: Some index files failed to download. They have been ignored, or old ones used instead.",
	}, "\r\n")
	lines := aptUpdateSourceFailureLines(output)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Err:2 https://download.docker.com/") || !strings.HasPrefix(lines[1], "W: Failed to fetch") {
		t.Fatalf("failure lines = %q", lines)
	}
	if mentionsDotNetAptSource(output) {
		t.Fatal("an unrelated source was taken for the .NET source")
	}
	for _, source := range []string{
		"E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/jammy/InRelease",
		"E: The repository 'http://ppa.launchpad.net/dotnet/backports/ubuntu jammy Release' does not have a Release file.",
		"E: Failed to fetch https://PACKAGES.microsoft.com/debian/12/prod/dists/bookworm/InRelease",
	} {
		if !mentionsDotNetAptSource(source) {
			t.Fatalf("%q was not recognised as a .NET source", source)
		}
	}
	// Another PPA on the same Launchpad host is not the .NET PPA.
	if mentionsDotNetAptSource("E: Failed to fetch https://ppa.launchpadcontent.net/someone/tools/ubuntu/dists/noble/InRelease") {
		t.Fatal("another PPA was taken for the .NET PPA")
	}
}
