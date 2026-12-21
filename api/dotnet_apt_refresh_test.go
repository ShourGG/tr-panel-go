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

// The Ubuntu install uses the dotnet/backports PPA only. A Microsoft
// repository that cannot be fetched (microsoft-prod.list from Microsoft's older
// .NET instructions, VS Code, Azure CLI) is an unrelated source there, as it
// was in v1.5.4.
func TestUbuntuDotNetInstallIgnoresAFailingMicrosoftSource(t *testing.T) {
	for _, mode := range []string{"update-ubuntu-microsoft-source-fails", "update-microsoft-source-fails"} {
		t.Run(mode, func(t *testing.T) {
			runner, dir, progress := newHelperPackageCommandRunner(t, mode)
			if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 22.04", "ppa:dotnet/backports", "8.0"); err != nil {
				t.Fatalf("install stopped at a Microsoft source it does not use: %v", err)
			}
			requireHelperCalls(t, dir,
				"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
				"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
				strictAptUpdateCall,
				lenientAptUpdateCall,
				"apt-get install -y dotnet-runtime-8.0 | https_proxy=",
			)
			if !strings.Contains(progress.all(), "与 .NET 无关") || !strings.Contains(progress.all(), "https://packages.microsoft.com/") {
				t.Fatalf("progress does not report the ignored Microsoft source:\n%s", progress.all())
			}
		})
	}
}

// Warnings name sources that were refreshed (here a legacy-keyring notice for
// the .NET sources themselves); only error lines say a source failed.
func TestDotNetRefreshIgnoresWarningsThatNameTheDotNetSource(t *testing.T) {
	requireOnlyTheUnrelatedSourceReported := func(t *testing.T, progress *recordedProgress) {
		t.Helper()
		all := progress.all()
		if !strings.Contains(all, "与 .NET 无关") || !strings.Contains(all, "https://download.docker.com/") {
			t.Fatalf("progress does not report the failed unrelated source:\n%s", all)
		}
		if strings.Contains(all, "legacy trusted.gpg keyring") {
			t.Fatalf("a warning was reported as a failed source:\n%s", all)
		}
	}

	t.Run("ubuntu", func(t *testing.T) {
		runner, dir, progress := newHelperPackageCommandRunner(t, "update-other-source-fails-dotnet-warnings")
		if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 22.04", "ppa:dotnet/backports", "8.0"); err != nil {
			t.Fatalf("install stopped at a warning: %v", err)
		}
		requireHelperCalls(t, dir,
			"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
			"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
			strictAptUpdateCall,
			lenientAptUpdateCall,
			"apt-get install -y dotnet-runtime-8.0 | https_proxy=",
		)
		requireOnlyTheUnrelatedSourceReported(t, progress)
	})

	t.Run("debian", func(t *testing.T) {
		runner, dir, progress := newHelperPackageCommandRunner(t, "update-other-source-fails-dotnet-warnings")
		warning, _, err := runner.refreshDotNetPackageLists(92, "更新 Debian 软件包列表", dotNetAptSourcesForRepo(debianDotNetRepo))
		if err != nil {
			t.Fatalf("refresh stopped at a warning: %v", err)
		}
		if !strings.Contains(warning, "https://download.docker.com/") || strings.Contains(warning, "packages.microsoft.com") {
			t.Fatalf("ignored sources = %q, want only the failed unrelated source", warning)
		}
		requireHelperCalls(t, dir, strictAptUpdateCall, lenientAptUpdateCall)
		requireOnlyTheUnrelatedSourceReported(t, progress)
	})
}

// A failed strict update that names its sources only in warnings goes on when
// a warning reports a fetch failure (apt without APT::Update::Error-Mode=any).
// v1.5.7 review: any warning with a URL used to count, so a legacy-keyring
// notice turned a failure that names no source into "ignored" sources.
func TestDotNetRefreshTakesOnlyFetchFailureWarningsForFailedSources(t *testing.T) {
	t.Run("fetch failure", func(t *testing.T) {
		runner, dir, progress := newHelperPackageCommandRunner(t, "update-other-source-fails-only-in-warnings")
		warning, _, err := runner.refreshDotNetPackageLists(92, "更新软件包列表", ubuntuDotNetAptSources)
		if err != nil {
			t.Fatalf("refresh stopped at an unrelated source: %v", err)
		}
		if !strings.HasPrefix(warning, "W: Failed to fetch https://download.docker.com/") {
			t.Fatalf("ignored sources = %q, want the Docker source", warning)
		}
		requireHelperCalls(t, dir, strictAptUpdateCall, lenientAptUpdateCall)
		if !strings.Contains(progress.all(), "与 .NET 无关") {
			t.Fatalf("progress does not report the ignored source:\n%s", progress.all())
		}
	})

	t.Run("keyring notice", func(t *testing.T) {
		runner, dir, progress := newHelperPackageCommandRunner(t, "update-unknown-failure-key-warning")
		warning, output, err := runner.refreshDotNetPackageLists(92, "更新软件包列表", ubuntuDotNetAptSources)
		if err == nil || !strings.Contains(output, "Post-Invoke-Success") {
			t.Fatalf("error = %v, output %q, want the failure with apt's output", err, output)
		}
		if warning != "" {
			t.Fatalf("ignored sources = %q, want none", warning)
		}
		requireHelperCalls(t, dir, strictAptUpdateCall)
		if strings.Contains(progress.all(), "已忽略") {
			t.Fatalf("progress reports a keyring notice as an ignored source:\n%s", progress.all())
		}
	})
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

// v1.5.5 QA: a third-party source that answers 404 Not Found fails apt's
// default mode too. The panel reported it as "已忽略并继续" after the strict
// update and then stopped the install because the lenient update exited 100.
// apt still refreshed the lists of every other source, so only a failure of
// the .NET source (or one that names no source) may stop the install.
func TestUbuntuDotNetInstallContinuesWhenAnUnrelatedSourceFailsPersistently(t *testing.T) {
	for _, mode := range []string{"update-other-source-404", "update-other-source-no-release-file"} {
		t.Run(mode, func(t *testing.T) {
			runner, dir, progress := newHelperPackageCommandRunner(t, mode)
			if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0"); err != nil {
				t.Fatalf("install stopped at an unrelated source after reporting it as ignored: %v", err)
			}
			requireHelperCalls(t, dir,
				"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
				"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
				strictAptUpdateCall,
				lenientAptUpdateCall,
				"apt-get install -y dotnet-runtime-9.0 | https_proxy=",
			)
			all := progress.all()
			if !strings.Contains(all, "已忽略并继续") || !strings.Contains(all, "trqa-nonexistent.invalid") {
				t.Fatalf("progress does not report the ignored sources:\n%s", all)
			}
		})
	}
}

func TestUbuntuDotNetRepairContinuesWhenAnUnrelatedSourceFailsPersistently(t *testing.T) {
	runner, dir, _ := newHelperPackageCommandRunner(t, "update-other-source-404")
	useFakeDotNetRepairAptConfig(t)
	if err := runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"); err != nil {
		t.Fatalf("repair stopped at an unrelated source: %v", err)
	}
	requireHelperCalls(t, dir, strings.Split(repairSetupCalls+"\n"+strictAptUpdateCall+"\n"+lenientAptUpdateCall+"\n"+repairRuntimeCalls, "\n")...)
}

func TestDebianDotNetInstallContinuesWhenAnUnrelatedSourceFailsPersistently(t *testing.T) {
	oldDownload := downloadDebianDotNetRepoPackageFile
	t.Cleanup(func() { downloadDebianDotNetRepoPackageFile = oldDownload })
	downloadDebianDotNetRepoPackageFile = func(string) (string, error) {
		path := filepath.Join(t.TempDir(), "packages-microsoft-prod.deb")
		return path, os.WriteFile(path, []byte("fake repository package"), 0600)
	}
	runner, dir, _ := newHelperPackageCommandRunner(t, "update-other-source-404")
	err := installDebianDotNetRuntime(runner, "install", "9.0")
	// The final check runs the host's dotnet; only the package steps matter here.
	if err != nil && strings.Contains(err.Error(), "更新 Debian 软件包列表失败") {
		t.Fatalf("install stopped at an unrelated source: %v", err)
	}
	calls := readHelperCalls(t, dir)
	if len(calls) == 0 || !strings.HasPrefix(calls[0], "dpkg --force-confmiss -i ") {
		t.Fatalf("first command = %v, want the repository package install", calls)
	}
	requireHelperCalls(t, dir, calls[0], strictAptUpdateCall, lenientAptUpdateCall,
		"apt-get install -y --no-remove dotnet-runtime-9.0 | https_proxy=")
}

// The second update still decides for the .NET source: if it fails now, or
// fails without naming any source, the install stops with apt's output.
func TestDotNetInstallStopsWhenTheSecondUpdateFailsForDotNetOrAnUnknownReason(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{mode: "update-other-source-404-dotnet-fails-lenient", want: "ppa.launchpadcontent.net/dotnet/backports"},
		{mode: "update-other-source-404-unnamed-lenient-failure", want: "Post-Invoke-Success"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			runner, dir, _ := newHelperPackageCommandRunner(t, tc.mode)
			err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0")
			if err == nil || !strings.Contains(err.Error(), "apt-get update 失败") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want the refresh failure with %q from apt's output", err, tc.want)
			}
			requireHelperCalls(t, dir,
				"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
				"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
				strictAptUpdateCall,
				lenientAptUpdateCall,
			)
		})
	}

	// The Ubuntu PPA is an unrelated source for the Debian install.
	runner, _, _ := newHelperPackageCommandRunner(t, "update-other-source-404-dotnet-fails-lenient")
	if _, _, err := runner.refreshDotNetPackageLists(92, "更新 Debian 软件包列表", dotNetAptSourcesForRepo(debianDotNetRepo)); err != nil {
		t.Fatalf("Debian refresh stopped at the Ubuntu .NET PPA: %v", err)
	}
}

func TestAptUpdateSourceFailureLines(t *testing.T) {
	output := strings.Join([]string{
		"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease",
		"Err:2 https://download.docker.com/linux/ubuntu noble InRelease",
		"  Could not connect to download.docker.com:443",
		"W: https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg)",
		"E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect",
		"E: Some index files failed to download. They have been ignored, or old ones used instead.",
	}, "\r\n")
	lines := aptUpdateSourceFailureLines(output)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Err:2 https://download.docker.com/") || !strings.HasPrefix(lines[1], "E: Failed to fetch https://download.docker.com/") {
		t.Fatalf("failure lines = %q", lines)
	}
	// Only warnings that report a fetch failure count as failed sources; the
	// legacy-keyring notice names a source that was refreshed.
	if warnings := aptUpdateFetchWarningLines(output); len(warnings) != 0 {
		t.Fatalf("fetch failure warnings = %q, want none", warnings)
	}
	fetchWarnings := aptUpdateFetchWarningLines(strings.Join([]string{
		"W: https://download.docker.com/linux/ubuntu/dists/noble/InRelease: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg)",
		"W: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect to download.docker.com:443",
		"W: GPG error: https://download.docker.com/linux/ubuntu noble InRelease: The following signatures couldn't be verified because the public key is not available: NO_PUBKEY 7EA0A9C3F273FCD8",
		"W: 无法下载 http://mirrors.aliyun.com/ubuntu/dists/noble/InRelease  无法发起与 mirrors.aliyun.com:80 (203.0.113.7) 的连接",
		"W: Some index files failed to download. They have been ignored, or old ones used instead.",
		"E: Failed to fetch https://packages.microsoft.com/repos/code/dists/stable/InRelease  404  Not Found",
	}, "\n"))
	if len(fetchWarnings) != 2 || !strings.HasPrefix(fetchWarnings[0], "W: Failed to fetch https://download.docker.com/") || !strings.HasPrefix(fetchWarnings[1], "W: 无法下载 http://mirrors.aliyun.com/") {
		t.Fatalf("fetch failure warnings = %q", fetchWarnings)
	}
	if mentionsAptSource(lines, ubuntuDotNetAptSources) {
		t.Fatal("a warning about the .NET PPA was taken for a .NET source failure")
	}

	ubuntu, debian := dotNetAptSourcesForRepo("ppa:dotnet/backports"), dotNetAptSourcesForRepo(debianDotNetRepo)
	for _, tc := range []struct {
		line           string
		ubuntu, debian bool
	}{
		{line: "E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/jammy/InRelease", ubuntu: true},
		{line: "E: The repository 'http://ppa.launchpad.net/dotnet/backports/ubuntu jammy Release' does not have a Release file.", ubuntu: true},
		{line: "E: Failed to fetch https://PACKAGES.microsoft.com/debian/12/prod/dists/bookworm/InRelease", debian: true},
		// Microsoft repositories that the .NET install of neither distribution uses.
		{line: "E: Failed to fetch https://packages.microsoft.com/ubuntu/22.04/prod/dists/jammy/InRelease"},
		{line: "E: Failed to fetch https://packages.microsoft.com/repos/azure-cli/dists/bookworm/InRelease"},
		// Another PPA on the same Launchpad host is not the .NET PPA.
		{line: "E: Failed to fetch https://ppa.launchpadcontent.net/someone/tools/ubuntu/dists/noble/InRelease"},
	} {
		lines := aptUpdateSourceFailureLines(tc.line)
		if got := mentionsAptSource(lines, ubuntu); got != tc.ubuntu {
			t.Errorf("Ubuntu .NET source in %q = %v, want %v", tc.line, got, tc.ubuntu)
		}
		if got := mentionsAptSource(lines, debian); got != tc.debian {
			t.Errorf("Debian .NET source in %q = %v, want %v", tc.line, got, tc.debian)
		}
	}
}

// add-apt-repository ships with Ubuntu server images. Installing
// software-properties-common anyway fails on a system with unmet
// dependencies, which a broken mixed .NET install leaves behind.
func TestUbuntuDotNetStepsSkipSoftwarePropertiesCommonWhenAddAptRepositoryExists(t *testing.T) {
	haveAddAptRepository := func(runner *packageCommandRunner) {
		runner.lookPath = func(name string) (string, error) {
			if name != "add-apt-repository" {
				t.Errorf("unexpected PATH lookup %q", name)
			}
			return "/usr/bin/add-apt-repository", nil
		}
	}

	t.Run("install", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "ok")
		haveAddAptRepository(runner)
		if err := runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0"); err != nil {
			t.Fatal(err)
		}
		requireHelperCalls(t, dir,
			"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
			strictAptUpdateCall,
			"apt-get install -y dotnet-runtime-9.0 | https_proxy=",
		)
	})

	// As in v1.5.4, removing the old .NET packages clears the broken state
	// before anything is installed.
	t.Run("repair with unmet dependencies", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "unmet-dependencies")
		haveAddAptRepository(runner)
		useFakeDotNetRepairAptConfig(t)
		if err := runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"); err != nil {
			t.Fatalf("repair of a broken .NET install failed: %v", err)
		}
		requireHelperCalls(t, dir,
			"dpkg -r packages-microsoft-prod | https_proxy=",
			"add-apt-repository -y --no-update ppa:dotnet/backports | https_proxy=",
			strictAptUpdateCall,
			"apt-get remove -y dotnet* aspnet* netstandard* | https_proxy=",
			"apt-get autoremove -y | https_proxy=",
			"apt-get install -y dotnet-runtime-6.0 dotnet-runtime-8.0 dotnet-runtime-9.0 | https_proxy=",
		)
	})
}

// When apt still refuses an install because of unmet dependencies, the error
// says how to fix the system instead of showing apt's output only.
func TestDotNetStepsExplainUnmetDependencies(t *testing.T) {
	t.Run("repair", func(t *testing.T) {
		runner, dir, _ := newHelperPackageCommandRunner(t, "unmet-dependencies")
		useFakeDotNetRepairAptConfig(t)
		message := requireActionError(t, runUbuntuDotNetRepairSteps(runner, "ppa:dotnet/backports"),
			"安装 software-properties-common 失败", "Unmet dependencies", "sudo apt --fix-broken install", "apt-get remove 'dotnet*'")
		if strings.Contains(message, "| output=") {
			t.Fatalf("the instruction is buried in raw output: %q", message)
		}
		// The installed runtimes are left alone.
		requireHelperCalls(t, dir,
			"dpkg -r packages-microsoft-prod | https_proxy=",
			"apt-get install -y --no-install-recommends software-properties-common | https_proxy=",
		)
	})

	t.Run("install", func(t *testing.T) {
		runner, _, _ := newHelperPackageCommandRunner(t, "unmet-dependencies")
		runner.lookPath = func(string) (string, error) { return "/usr/bin/add-apt-repository", nil }
		requireActionError(t, runUbuntuDotNetInstallSteps(runner, "ubuntu 24.04", "ppa:dotnet/backports", "9.0"),
			"安装 .NET 9.0 Runtime 失败", "sudo apt --fix-broken install")
	})

	for _, output := range []string{
		"E: Unmet dependencies. Try 'apt --fix-broken install' with no packages (or specify a solution).",
		"E: Unmet dependencies. Try 'apt-get -f install' with no packages (or specify a solution).",
		"E: 有未能满足的依赖关系。请尝试不指明软件包的名字来运行“apt --fix-broken install”(也可以指定一个解决办法)。",
	} {
		if !isAptUnmetDependenciesError(output) {
			t.Errorf("not detected: %q", output)
		}
	}
	// A request apt cannot resolve is not a broken system; apt's output says why.
	if isAptUnmetDependenciesError("The following packages have unmet dependencies:\n dotnet-runtime-9.0 : Depends: dotnet-host\nE: Unable to correct problems, you have held broken packages.") {
		t.Error("an unresolvable request was taken for a broken system")
	}
}
