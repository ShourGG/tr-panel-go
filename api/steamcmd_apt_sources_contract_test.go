package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// v1.5.6 known issue: the SteamCMD dependency setup ran "apt-get update -y" and
// stopped at any source that apt-get update failed for, also one that has
// nothing to do with lib32gcc-s1 and lib32stdc++6 (a third-party repository
// answering 404 Not Found). The setup still runs one update in apt's default
// mode, but now goes on unless the update failed for the distribution's own
// archive or without naming a source; sources that apt only warned about
// (a transient failure, the archive included) do not stop it, as in v1.5.6.
// Of the archive, only the files the install reads stop it: the suite's
// InRelease or Release file and the main component's binary-amd64 and
// binary-all indexes. A failure of any other file of a suite of the archive
// goes on, but apt then keeps the old lists of the whole suite, so the setup
// reports it as the archive not refreshed, never as an unrelated source.
// The setup no longer adds the i386 architecture.
// These tests use the fake package commands of
// steamcmd_setup_log_contract_test.go and never run dpkg or apt-get.

const (
	steamCMDUpdateCall  = "apt-get update -q"
	steamCMDInstallCall = "apt-get install -y lib32gcc-s1 lib32stdc++6"

	// apt's default mode: a fetch failure is a warning unless it persists (a
	// 404 Not Found, a repository without a Release file or not signed).
	aptIndexFilesFailedWarning = "W: Some index files failed to download. They have been ignored, or old ones used instead."
	dockerSourceFailure        = "Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect to download.docker.com:443 (3.162.38.39), connection timed out"
	// The sources of the v1.5.5 QA run, see dotnet_apt_refresh_test.go.
	qaUnresolvableSourceFailure = "Failed to fetch http://trqa-nonexistent.invalid/ubuntu/dists/stable/InRelease  Could not resolve 'trqa-nonexistent.invalid'"
	qaNotFoundSourceFailure     = "E: Failed to fetch https://packages.microsoft.com/repos/trqa-nonexistent/dists/stable/main/binary-amd64/Packages  404  Not Found [IP: 13.107.213.74 443]"
	ubuntuArchiveTimeout        = "Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/InRelease  Could not connect to archive.ubuntu.com:80 (185.125.190.81), connection timed out"
	ubuntuSecurityTimeout       = "Failed to fetch http://security.ubuntu.com/ubuntu/dists/noble-security/InRelease  Could not connect to security.ubuntu.com:80 (91.189.91.83), connection timed out"
	archiveKeyringWarning       = "W: http://archive.ubuntu.com/ubuntu/dists/noble/InRelease: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg), see the DEPRECATION section in apt-key(8) for details."
	// A failing APT::Update::Post-Invoke-Success hook names no source.
	aptUnnamedUpdateFailure = "E: Problem executing scripts APT::Update::Post-Invoke-Success 'if /usr/bin/test -w /var/lib/command-not-found/ ; then fi'\nE: Sub-process returned an error code"

	steamCMDArchiveWarningLog   = "[WARN] [SteamCMD] 更新软件包列表：系统自带的 Ubuntu/Debian 软件源或其镜像这次没有更新成功，沿用已有的软件包列表继续安装："
	steamCMDUnrelatedWarningLog = "[WARN] [SteamCMD] 更新软件包列表：以下与 SteamCMD 32 位运行库无关的软件源更新失败，已忽略并继续："
	steamCMDArchiveProgressNote = "系统自带的软件源这次没有更新成功，沿用已有的软件包列表继续"
	steamCMDUnrelatedNote       = "部分与 32 位运行库无关的软件源更新失败，已忽略并继续"
	steamCMDI386Hint            = "i386 索引下载失败时 apt 不会更新整个套件；面板已不再需要 i386 架构，服务器上没有其他软件使用 i386 时，执行 sudo dpkg --remove-architecture i386 后系统软件源即可重新更新"

	// v1.5.7 review: an amd64-only mirror whose Release file still lists i386
	// answers 404 for the i386 index of main, which apt fetches on a server
	// where v1.5.6 added the i386 architecture. apt then cancels the update of
	// the whole suite and keeps its old lists.
	tencentI386NotFound = "E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-i386/Packages  404  Not Found [IP: 169.254.0.3 80]"
)

func aptOutput(lines ...string) string {
	return strings.Join(lines, "\n")
}

// fakeSteamCMDApt answers the package commands of the SteamCMD dependency
// steps: update is the output of apt-get update, install the one of apt-get
// install. As with apt, a command fails when it prints an "E:" line.
type fakeSteamCMDApt struct {
	update, install string
	// installed is called when apt-get install succeeds.
	installed func()
}

func (f fakeSteamCMDApt) run(args []string) (string, error) {
	commandLine := strings.Join(args, " ")
	var output string
	switch {
	case strings.HasPrefix(commandLine, "apt-get update"):
		output = f.update
	case strings.HasPrefix(commandLine, "apt-get install"):
		output = f.install
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "E:") {
			return output, errors.New("exit status 100")
		}
	}
	if strings.HasPrefix(commandLine, "apt-get install") && f.installed != nil {
		f.installed()
	}
	return output, nil
}

// useSteamCMDDistroCodename makes the setup see the given release.
func useSteamCMDDistroCodename(t *testing.T, codename string) {
	t.Helper()
	previous := steamCMDDistroCodename
	steamCMDDistroCodename = func() string { return codename }
	t.Cleanup(func() { steamCMDDistroCodename = previous })
}

func requireSteamCMDPackageCommands(t *testing.T, commands *[]string, want ...string) {
	t.Helper()
	if strings.Join(*commands, "\n") != strings.Join(want, "\n") {
		t.Fatalf("package commands =\n%s\nwant\n%s", strings.Join(*commands, "\n"), strings.Join(want, "\n"))
	}
}

// steamCMDWarnLines returns the panel log's [WARN] lines of the SteamCMD setup.
func steamCMDWarnLines(logs string) []string {
	var lines []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "[WARN] [SteamCMD]") {
			lines = append(lines, line)
		}
	}
	return lines
}

// requireSteamCMDUpdateWentOn checks the log and progress of dependency steps
// that went on to the install after an update with the given output.
func requireSteamCMDUpdateWentOn(t *testing.T, update, logs string, progress []string, notes ...string) {
	t.Helper()
	updateEnd := "完成"
	if strings.Contains(update, "\nE:") || strings.HasPrefix(update, "E:") {
		updateEnd = "失败"
	}
	// Each package command is still logged, one update only.
	assertLogLinesInOrder(t, logs, []string{
		"[SteamCMD] 更新软件包列表：执行 DEBIAN_FRONTEND=noninteractive " + steamCMDUpdateCall,
		"[SteamCMD] 更新软件包列表：" + updateEnd + "（DEBIAN_FRONTEND=noninteractive " + steamCMDUpdateCall + "）",
		"[SteamCMD] 安装 SteamCMD 32 位运行库：执行 DEBIAN_FRONTEND=noninteractive " + steamCMDInstallCall,
		"[SteamCMD] 安装 SteamCMD 32 位运行库：完成（DEBIAN_FRONTEND=noninteractive " + steamCMDInstallCall + "）",
	})
	want := []string{
		"更新软件包列表",
		"更新软件包列表：" + strings.Join(notes, "；") + "（软件源见面板日志）",
		"安装 SteamCMD 32 位运行库",
	}
	if strings.Join(progress, "|") != strings.Join(want, "|") {
		t.Fatalf("progress = %q, want %q", progress, want)
	}
}

func TestSteamCMDDependencyStepsContinueWhenOnlyUnrelatedSourcesFail(t *testing.T) {
	for _, tc := range []struct {
		name        string
		codename    string
		update      string
		ignored     []string
		notReported string
	}{
		{
			// apt's default mode turns a transient fetch failure into a warning.
			name:     "unreachable Docker source",
			codename: "noble",
			update:   aptOutput("W: "+dockerSourceFailure, aptIndexFilesFailedWarning),
			ignored:  []string{"W: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease"},
		},
		{
			// A 404 Not Found fails apt's default mode; up to v1.5.6 it
			// stopped the setup.
			name:     "third-party source answering 404",
			codename: "noble",
			update:   aptOutput("W: "+qaUnresolvableSourceFailure, qaNotFoundSourceFailure, aptIndexFilesFailedWarning),
			ignored:  []string{qaNotFoundSourceFailure, "W: " + qaUnresolvableSourceFailure},
		},
		{
			name:     "repository without a Release file",
			codename: "bookworm",
			update: aptOutput("E: The repository 'https://download.example.com/apt stable Release' does not have a Release file.",
				"N: Updating from such a repository can't be done securely, and is therefore disabled by default."),
			ignored: []string{"https://download.example.com/apt stable Release"},
		},
		{
			// The GPG warning names the source but is not a fetch failure;
			// the error line after it is.
			name:     "unsigned third-party repository",
			codename: "noble",
			update: aptOutput("W: GPG error: https://download.docker.com/linux/ubuntu noble InRelease: The following signatures couldn't be verified because the public key is not available: NO_PUBKEY 7EA0A9C3F273FCD8",
				"E: The repository 'https://download.docker.com/linux/ubuntu noble InRelease' is not signed."),
			ignored:     []string{"E: The repository 'https://download.docker.com/linux/ubuntu noble InRelease' is not signed."},
			notReported: "GPG error",
		},
		{
			// The .NET PPA the panel sets up itself has the release's suite.
			name:     "unreachable .NET PPA",
			codename: "noble",
			update: aptOutput("W: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease  Could not connect to ppa.launchpadcontent.net:443",
				aptIndexFilesFailedWarning),
			ignored: []string{"https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease"},
		},
		{
			// Suites of the archive that the libraries are not installed from
			// have InRelease files of their own: apt still refreshes the
			// release's suites.
			name:     "backports suite of the archive",
			codename: "noble",
			update: aptOutput("E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-backports/main/binary-i386/Packages  404  Not Found",
				aptIndexFilesFailedWarning),
			ignored:     []string{"ubuntu/dists/noble-backports/main/binary-i386/Packages"},
			notReported: "remove-architecture",
		},
		{
			// Only fetch failures say that a source failed; a warning about
			// the archive (here a legacy keyring) does not.
			name:        "warning about the archive",
			codename:    "noble",
			update:      aptOutput(archiveKeyringWarning, "W: "+dockerSourceFailure, aptIndexFilesFailedWarning),
			ignored:     []string{"https://download.docker.com/linux/ubuntu/dists/noble/InRelease"},
			notReported: "legacy trusted.gpg",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSteamCMDDistroCodename(t, tc.codename)
			commands := useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{update: tc.update}.run)
			logs := capturePanelLog(t)
			var progress []string
			err := runSteamCMDDependencySteps(func(step, _ int, stepName string) {
				progress = append(progress, stepName)
			})
			if err != nil {
				t.Fatalf("the setup stopped at an unrelated source: %v", err)
			}
			requireSteamCMDPackageCommands(t, commands, steamCMDUpdateCall, steamCMDInstallCall)
			requireSteamCMDUpdateWentOn(t, tc.update, logs.String(), progress, steamCMDUnrelatedNote)

			warnings := steamCMDWarnLines(logs.String())
			if len(warnings) != 1 || !strings.Contains(warnings[0], steamCMDUnrelatedWarningLog) {
				t.Fatalf("[WARN] lines = %q, want one naming the unrelated sources", warnings)
			}
			for _, ignored := range tc.ignored {
				if !strings.Contains(warnings[0], ignored) {
					t.Fatalf("warning %q does not name %q", warnings[0], ignored)
				}
			}
			if tc.notReported != "" && strings.Contains(warnings[0], tc.notReported) {
				t.Fatalf("a warning that is not a fetch failure was reported as a failed source: %s", warnings[0])
			}
		})
	}
}

// v1.5.7 review: a transient failure of the distribution's archive is only a
// warning in apt's default mode. v1.5.6 went on to the install with the lists
// apt already had, which usually succeeds; the setup must not stop there now.
// A failure of a file of an archive suite that the install does not read
// (the i386 index of an amd64-only mirror, a translation, an index of
// universe) goes on as well, but apt does not skip that file: it cancels the
// update of the whole suite and keeps its old lists (pkgAcqIndex::Failed
// aborts the suite's transaction). Both are reported as the archive not
// refreshed, never as unrelated sources; a failed i386 index says that the
// panel no longer needs the i386 architecture.
func TestSteamCMDDependencyStepsReportTheArchiveSuitesTheyDidNotRefresh(t *testing.T) {
	for _, tc := range []struct {
		name      string
		codename  string
		update    string
		archive   []string
		unrelated []string
		i386      bool
	}{
		{
			// The main archive points at a mirror that works, the security
			// archive is still security.ubuntu.com and times out.
			name:     "transient -security failure",
			codename: "noble",
			update:   aptOutput("W: "+ubuntuSecurityTimeout, aptIndexFilesFailedWarning),
			archive:  []string{"W: " + ubuntuSecurityTimeout},
		},
		{
			name:      "archive and Docker source timing out",
			codename:  "noble",
			update:    aptOutput("W: "+dockerSourceFailure, "W: "+ubuntuArchiveTimeout, aptIndexFilesFailedWarning),
			archive:   []string{"W: " + ubuntuArchiveTimeout},
			unrelated: []string{"W: " + dockerSourceFailure},
		},
		{
			name:     "translated apt message",
			codename: "noble",
			update: aptOutput("W: 无法下载 http://mirrors.aliyun.com/ubuntu/dists/noble/InRelease  无法发起与 mirrors.aliyun.com:80 (203.0.113.7) 的连接 - connect (110: 连接超时)",
				"W: 部分索引文件下载失败。如果忽略它们，那将转而使用旧的索引文件。"),
			archive: []string{"W: 无法下载 http://mirrors.aliyun.com/ubuntu/dists/noble/InRelease"},
		},
		{
			// The case of the v1.5.7 review: lib32gcc-s1, lib32stdc++6 and
			// libc6-i386 are amd64 packages, so the setup goes on, but the
			// noble-updates lists stay old until i386 is removed.
			name:     "amd64-only mirror without the i386 index of main",
			codename: "noble",
			update:   aptOutput(tencentI386NotFound, aptIndexFilesFailedWarning),
			archive:  []string{tencentI386NotFound},
			i386:     true,
		},
		{
			name:     "amd64-only mirror in apt's Err: lines",
			codename: "noble",
			update: aptOutput("Err:8 http://mirrors.tencentyun.com/ubuntu noble/main i386 Packages",
				"  404  Not Found [IP: 169.254.0.3 80]",
				"E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble/main/binary-i386/Packages.xz  404  Not Found [IP: 169.254.0.3 80]",
				aptIndexFilesFailedWarning),
			archive: []string{"Err:8 http://mirrors.tencentyun.com/ubuntu noble/main i386 Packages", "dists/noble/main/binary-i386/Packages.xz"},
			i386:    true,
		},
		{
			name:      "amd64-only mirror next to a third-party source answering 404",
			codename:  "noble",
			update:    aptOutput(tencentI386NotFound, qaNotFoundSourceFailure, aptIndexFilesFailedWarning),
			archive:   []string{tencentI386NotFound},
			unrelated: []string{qaNotFoundSourceFailure},
			i386:      true,
		},
		{
			name:     "translations and metadata of main",
			codename: "bookworm",
			update: aptOutput("E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/i18n/Translation-en  404  Not Found",
				"E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-updates/main/dep11/Components-amd64.yml  404  Not Found",
				"W: Failed to fetch http://security.debian.org/debian-security/dists/bookworm-security/main/source/Sources  Could not connect to security.debian.org:80",
				aptIndexFilesFailedWarning),
			archive: []string{"bookworm/main/i18n/Translation-en", "bookworm-updates/main/dep11/Components-amd64.yml", "bookworm-security/main/source/Sources"},
		},
		{
			// Another component of a suite of the archive is in the same
			// transaction as main. A repository with the archive's layout
			// and suites is taken for the archive (a known limit).
			name:     "index files of components other than main",
			codename: "noble",
			update: aptOutput("E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-amd64/Packages  404  Not Found",
				"E: Failed to fetch http://archive.canonical.com/ubuntu/dists/noble/partner/binary-amd64/Packages  404  Not Found",
				aptIndexFilesFailedWarning),
			archive: []string{"ubuntu/dists/noble/universe/binary-amd64/Packages", "archive.canonical.com/ubuntu/dists/noble/partner/"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSteamCMDDistroCodename(t, tc.codename)
			commands := useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{update: tc.update}.run)
			logs := capturePanelLog(t)
			var progress []string
			err := runSteamCMDDependencySteps(func(step, _ int, stepName string) {
				progress = append(progress, stepName)
			})
			if err != nil {
				t.Fatalf("the setup stopped at a file of the archive that the install does not need: %v", err)
			}
			requireSteamCMDPackageCommands(t, commands, steamCMDUpdateCall, steamCMDInstallCall)
			notes := []string{steamCMDArchiveProgressNote}
			if len(tc.unrelated) > 0 {
				notes = append(notes, steamCMDUnrelatedNote)
			}
			requireSteamCMDUpdateWentOn(t, tc.update, logs.String(), progress, notes...)

			// The archive is named, but never as an unrelated source.
			warnings := steamCMDWarnLines(logs.String())
			want := 1
			if len(tc.unrelated) > 0 {
				want = 2
			}
			if len(warnings) != want || !strings.Contains(warnings[0], steamCMDArchiveWarningLog) {
				t.Fatalf("[WARN] lines = %q, want the archive's warning first", warnings)
			}
			for _, archive := range tc.archive {
				if !strings.Contains(warnings[0], archive) {
					t.Fatalf("archive warning %q does not name %q", warnings[0], archive)
				}
			}
			if strings.Contains(warnings[0], steamCMDI386Hint) != tc.i386 {
				t.Fatalf("archive warning %q: i386 hint present = %v, want %v", warnings[0], !tc.i386, tc.i386)
			}
			if len(tc.unrelated) == 0 {
				return
			}
			if !strings.Contains(warnings[1], steamCMDUnrelatedWarningLog) {
				t.Fatalf("[WARN] lines = %q, want the unrelated sources in the second", warnings)
			}
			for _, unrelated := range tc.unrelated {
				if !strings.Contains(warnings[1], unrelated) {
					t.Fatalf("unrelated warning %q does not name %q", warnings[1], unrelated)
				}
			}
			for _, archive := range tc.archive {
				if strings.Contains(warnings[1], archive) {
					t.Fatalf("the archive was logged as an unrelated source: %s", warnings[1])
				}
			}
		})
	}
}

// The error lists under the archive's message only the lines that stop the
// setup; other sources that failed follow separately (v1.5.7 review: a
// Docker source listed first made it look like the cause).
func TestSteamCMDDependencyStepsStopWhenTheDistroArchiveFails(t *testing.T) {
	for _, tc := range []struct {
		name     string
		codename string
		update   string
		archive  string
		// others are the other failed sources the error lists after the
		// archive.
		others []string
	}{
		{
			// libc6-i386 must match the installed libc6, which comes from
			// -updates; it is in the amd64 index of main.
			name:     "cloud mirror of the -updates suite answering 404",
			codename: "noble",
			update:   aptOutput("E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages  404  Not Found [IP: 169.254.0.3 80]", aptIndexFilesFailedWarning),
			archive:  "http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages",
		},
		{
			// The i386 index failing next to the amd64 one does not hide it.
			name:     "amd64 and i386 indexes of main answering 404",
			codename: "noble",
			update: aptOutput("E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-i386/Packages  404  Not Found",
				"E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found",
				aptIndexFilesFailedWarning),
			archive: "http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages",
			others:  []string{"E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-i386/Packages  404  Not Found"},
		},
		{
			name:     "Debian mirror without the arch-all index of main",
			codename: "bookworm",
			update:   aptOutput("E: Failed to fetch https://mirrors.aliyun.com/debian/dists/bookworm/main/binary-all/Packages  404  Not Found", aptIndexFilesFailedWarning),
			archive:  "https://mirrors.aliyun.com/debian/dists/bookworm/main/binary-all/Packages",
		},
		{
			name:     "archive answering 404 next to an unreachable Docker source",
			codename: "noble",
			update: aptOutput("W: "+dockerSourceFailure,
				"E: Failed to fetch http://security.ubuntu.com/ubuntu/dists/noble-security/main/binary-amd64/Packages  404  Not Found",
				aptIndexFilesFailedWarning),
			archive: "http://security.ubuntu.com/ubuntu/dists/noble-security/main/binary-amd64/Packages",
			others:  []string{"W: " + dockerSourceFailure},
		},
		{
			// The case of the v1.5.7 review: the Docker source fails first.
			name:     "archive answering 404 after a Docker source answering 404",
			codename: "noble",
			update: aptOutput("E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  404  Not Found",
				"E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found",
				aptIndexFilesFailedWarning),
			archive: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found",
			others:  []string{"E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  404  Not Found"},
		},
		{
			// A suite of the archive that apt only warned about did not stop
			// the setup either.
			name:     "archive answering 404 next to a transient -security failure",
			codename: "noble",
			update: aptOutput("E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found",
				"W: "+ubuntuSecurityTimeout, aptIndexFilesFailedWarning),
			archive: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found",
			others:  []string{"W: " + ubuntuSecurityTimeout},
		},
		{
			name:     "Debian security archive with a hash sum mismatch",
			codename: "bookworm",
			update:   aptOutput("E: Failed to fetch http://security.debian.org/debian-security/dists/bookworm-security/main/binary-amd64/by-hash/SHA256/0123456789abcdef  Hash Sum mismatch", aptIndexFilesFailedWarning),
			archive:  "http://security.debian.org/debian-security/dists/bookworm-security/main/binary-amd64/by-hash/SHA256/0123456789abcdef",
		},
		{
			name:     "Debian mirror without a Release file",
			codename: "bookworm",
			update:   "E: The repository 'https://mirrors.aliyun.com/debian bookworm-updates Release' does not have a Release file.",
			archive:  "https://mirrors.aliyun.com/debian bookworm-updates Release",
		},
		{
			name:     "unsigned archive",
			codename: "noble",
			update: aptOutput("W: GPG error: http://archive.ubuntu.com/ubuntu noble-security InRelease: The following signatures were invalid: EXPKEYSIG 871920D1991BC93C",
				"E: The repository 'http://archive.ubuntu.com/ubuntu noble-security InRelease' is not signed."),
			archive: "http://archive.ubuntu.com/ubuntu noble-security InRelease",
		},
		{
			name:     "translated apt message",
			codename: "noble",
			update:   "E: 仓库 “http://mirrors.aliyun.com/ubuntu noble Release” 没有 Release 文件。",
			archive:  "“http://mirrors.aliyun.com/ubuntu noble Release”",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSteamCMDDistroCodename(t, tc.codename)
			commands := useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{update: tc.update}.run)
			logs := capturePanelLog(t)
			err := runSteamCMDDependencySteps(func(int, int, string) {})
			if err == nil {
				t.Fatal("the setup went on although the distribution's archive could not be refreshed")
			}
			message := err.Error()
			for _, want := range []string{"更新软件包列表 失败: exit status 100", "系统自带的 Ubuntu/Debian 软件源或其镜像无法更新", "无法更新的软件源：", tc.archive} {
				if !strings.Contains(message, want) {
					t.Fatalf("error %q does not contain %q", message, want)
				}
			}
			// The first line is the step's own message; apt's output follows.
			summary, _, _ := strings.Cut(message, "\n")
			_, listed, _ := strings.Cut(summary, "无法更新的软件源：")
			cause, others, separate := strings.Cut(listed, "。另外以下软件源也没有更新成功：")
			if !strings.Contains(cause, tc.archive) {
				t.Fatalf("error summary %q does not list %q as the archive's failure", summary, tc.archive)
			}
			if separate != (len(tc.others) > 0) {
				t.Fatalf("error summary %q: other sources listed = %v, want %v", summary, separate, len(tc.others) > 0)
			}
			for _, other := range tc.others {
				if strings.Contains(cause, other) || !strings.Contains(others, other) {
					t.Fatalf("error summary %q does not list %q apart from the archive's failure", summary, other)
				}
			}
			if strings.Contains(summary, "remove-architecture") {
				t.Fatalf("error summary %q suggests removing i386 although the archive itself failed", summary)
			}
			requireSteamCMDPackageCommands(t, commands, steamCMDUpdateCall)
			if warnings := steamCMDWarnLines(logs.String()); len(warnings) != 0 {
				t.Fatalf("a stopped setup logged sources as ignored: %q", warnings)
			}
		})
	}
}

func TestSteamCMDDependencyStepsStopWhenTheUpdateFailureNamesNoSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		update string
		// fetched is the source the error lists as not refreshed as well.
		fetched string
	}{
		{name: "unnamed failure", update: aptUnnamedUpdateFailure},
		{
			// v1.5.7 review: a warning that names a source without saying it
			// failed (a legacy keyring notice) must not be presented as the
			// failing source.
			name:   "unnamed failure with a keyring warning about the archive",
			update: aptOutput(archiveKeyringWarning, aptUnnamedUpdateFailure),
		},
		{
			name:    "unnamed failure next to a source apt could not fetch",
			update:  aptOutput("W: "+dockerSourceFailure, aptIndexFilesFailedWarning, aptUnnamedUpdateFailure),
			fetched: "W: " + dockerSourceFailure,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSteamCMDDistroCodename(t, "noble")
			commands := useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{update: tc.update}.run)
			logs := capturePanelLog(t)
			err := runSteamCMDDependencySteps(func(int, int, string) {})
			if err == nil || !strings.Contains(err.Error(), "更新软件包列表 失败: exit status 100（apt 没有指明是哪个软件源出错") ||
				!strings.Contains(err.Error(), "Post-Invoke-Success") {
				t.Fatalf("error = %v, want the failure with apt's output", err)
			}
			requireSteamCMDPackageCommands(t, commands, steamCMDUpdateCall)
			if warnings := steamCMDWarnLines(logs.String()); len(warnings) != 0 {
				t.Fatalf("a stopped setup logged sources as ignored: %q", warnings)
			}

			// The first line is the step's own message; apt's output follows.
			summary, _, _ := strings.Cut(err.Error(), "\n")
			for _, unwanted := range []string{"已忽略", "此前无法更新", "legacy trusted.gpg"} {
				if strings.Contains(summary, unwanted) {
					t.Fatalf("error summary %q contains %q", summary, unwanted)
				}
			}
			if tc.fetched == "" {
				if strings.Contains(summary, "也没有更新成功") {
					t.Fatalf("error summary %q lists sources although none failed to fetch", summary)
				}
				return
			}
			if !strings.Contains(summary, "另外以下软件源这次也没有更新成功："+tc.fetched) {
				t.Fatalf("error summary %q does not list %q", summary, tc.fetched)
			}
		})
	}

	// apt-get that does not run prints nothing; its error says why.
	t.Run("apt-get missing", func(t *testing.T) {
		useSteamCMDDistroCodename(t, "noble")
		useFakeSteamCMDPackageCommands(t, func(args []string) (string, error) {
			if args[0] == "apt-get" {
				return "", errors.New(`exec: "apt-get": executable file not found in $PATH`)
			}
			return "", nil
		})
		err := runSteamCMDDependencySteps(func(int, int, string) {})
		if err == nil || err.Error() != `更新软件包列表 失败: exec: "apt-get": executable file not found in $PATH` {
			t.Fatalf("error = %v, want the step's error alone", err)
		}
	})
}

func TestSteamCMDDependencyInstallFailureListsTheFailedSources(t *testing.T) {
	const installOutput = "E: Unable to locate package lib32gcc-s1"
	for _, tc := range []struct {
		name   string
		update string
		listed string
	}{
		{
			name:   "unrelated sources",
			update: aptOutput("W: "+qaUnresolvableSourceFailure, qaNotFoundSourceFailure, aptIndexFilesFailedWarning),
			listed: "（更新软件包列表时以下软件源无法更新，已忽略：" + qaNotFoundSourceFailure + "；W: " + qaUnresolvableSourceFailure + "）",
		},
		{
			// A server whose lists of the archive are missing or stale: apt
			// only warned about the archive, and the install fails.
			name:   "archive apt only warned about",
			update: aptOutput("W: "+ubuntuArchiveTimeout, aptIndexFilesFailedWarning),
			listed: "（更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：W: " + ubuntuArchiveTimeout + "）",
		},
		{
			// v1.5.7 review: the i386 index of an amd64-only mirror kept the
			// lists of noble-updates old; it is not listed as ignored.
			name:   "amd64-only mirror next to a third-party source answering 404",
			update: aptOutput(tencentI386NotFound, qaNotFoundSourceFailure, aptIndexFilesFailedWarning),
			listed: "（更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：" + tencentI386NotFound +
				"。" + steamCMDI386Hint + "。另外以下软件源无法更新，已忽略：" + qaNotFoundSourceFailure + "）",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSteamCMDDistroCodename(t, "noble")
			commands := useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{update: tc.update, install: installOutput}.run)
			fake := useFakeSteamCMDSetup(t, true, false)
			hooks := fake.hooks()
			hooks.installDependencies = runSteamCMDDependencySteps
			currentSteamCMDSetupHooks = func() steamCMDSetupHooks { return hooks }
			logs := capturePanelLog(t)

			if code, body := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI); code != http.StatusAccepted {
				t.Fatalf("install = %d %v", code, body)
			}
			waitForSteamCMDSetupToFinish(t)
			requireSteamCMDPackageCommands(t, commands, steamCMDUpdateCall, steamCMDInstallCall)

			setup := getSteamCMDSetupStatus()
			message, _ := setup["error"].(string)
			listed := tc.listed
			if setup["success"] != false || message != "安装 SteamCMD 32 位运行库 失败: exit status 100"+listed+"\n"+installOutput {
				t.Fatalf("setup = %v, want the install failure with the failed sources and apt's output", setup)
			}
			logged := logs.String()
			if count := strings.Count(logged, installOutput); count != 1 {
				t.Fatalf("panel log holds the install output %d times, want once:\n%s", count, logged)
			}
			assertLogLinesInOrder(t, logged, []string{
				"[SteamCMD] 安装 SteamCMD 32 位运行库：失败（DEBIAN_FRONTEND=noninteractive " + steamCMDInstallCall + "）: exit status 100\n" + installOutput,
				"SteamCMD 准备失败: 安装 SteamCMD 32 位运行库 失败: exit status 100" + listed + "（命令输出见上方 [SteamCMD] 日志）",
			})
		})
	}
}

// The dependency-only setup of v1.5.6 (SteamCMD ready, 32-bit libraries
// missing) completes on a server with an unrelated broken source.
func TestSteamCMDDependencyOnlySetupCompletesWithAnUnrelatedBrokenSource(t *testing.T) {
	useSteamCMDDistroCodename(t, "noble")
	fake := useFakeSteamCMDSetup(t, true, false)
	useFakeSteamCMDPackageCommands(t, fakeSteamCMDApt{
		update: aptOutput("W: "+qaUnresolvableSourceFailure, qaNotFoundSourceFailure, aptIndexFilesFailedWarning),
		installed: func() {
			fake.mu.Lock()
			fake.depsInstalled = true
			fake.mu.Unlock()
		},
	}.run)
	hooks := fake.hooks()
	hooks.installDependencies = runSteamCMDDependencySteps
	currentSteamCMDSetupHooks = func() steamCMDSetupHooks { return hooks }
	logs := capturePanelLog(t)

	if code, body := callSteamCMDHandler(t, http.MethodPost, InstallSteamCMDAPI); code != http.StatusAccepted {
		t.Fatalf("install = %d %v", code, body)
	}
	waitForSteamCMDSetupToFinish(t)
	setup := getSteamCMDSetupStatus()
	if setup["success"] != true || setup["step"] != steamCMDDependenciesOnlySteps || setup["total"] != steamCMDDependenciesOnlySteps {
		t.Fatalf("setup = %v, want a finished dependency-only setup", setup)
	}
	if _, _, steamCMDInstalls := fake.snapshot(); steamCMDInstalls != 0 {
		t.Fatal("the dependency-only setup downloaded SteamCMD")
	}
	assertLogLinesInOrder(t, logs.String(), []string{
		steamCMDUnrelatedWarningLog,
		"SteamCMD 32 位运行库补装完成（SteamCMD 已就绪，未重新下载）",
	})
}

// want: the line names a file of the archive that the install needs, whose
// failure stops the setup (mentionsDistroArchiveAptSource). suite: it names a
// file of a suite of the archive, whose failure keeps the suite's old lists
// (mentionsDistroArchiveAptSuite, true whenever want is). i386: the file is a
// binary-i386 index of such a suite (mentionsDistroArchiveAptI386Index).
func TestSteamCMDDistroArchiveAptSources(t *testing.T) {
	for _, tc := range []struct {
		line     string
		codename string
		want     bool
		suite    bool
		i386     bool
	}{
		{line: "E: " + ubuntuArchiveTimeout, codename: "noble", want: true},
		{line: "W: " + ubuntuSecurityTimeout, codename: "noble", want: true},
		{line: "E: Failed to fetch https://mirrors.aliyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages  404  Not Found", codename: "noble", want: true},
		{line: "E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages.xz  404  Not Found", codename: "noble", want: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/by-hash/SHA256/0123456789abcdef  Hash Sum mismatch", codename: "noble", want: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/binary-all/Packages  404  Not Found", codename: "bookworm", want: true},
		{line: "E: Failed to fetch http://ports.ubuntu.com/ubuntu-ports/dists/noble/InRelease", codename: "noble", want: true},
		{line: "E: Failed to fetch HTTP://ARCHIVE.UBUNTU.COM/UBUNTU/DISTS/NOBLE/InRelease", codename: "Noble", want: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-updates/Release.gpg", codename: "bookworm", want: true},
		{line: "Err:2 http://azure.archive.ubuntu.com/ubuntu noble-updates InRelease", codename: "noble", want: true},
		{line: "Err:7 http://archive.ubuntu.com/ubuntu noble-updates/main amd64 Packages", codename: "noble", want: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/InRelease", codename: "bookworm", want: true},
		{line: "E: The repository 'http://mirrors.cloud.aliyuncs.com/debian-security bookworm-security Release' does not have a Release file.", codename: "bookworm", want: true},
		// Index files of main that the install does not read: lib32gcc-s1,
		// lib32stdc++6 and libc6-i386 are amd64 packages, so the i386 index
		// (fetched where the i386 architecture was added) does not stop the
		// setup, nor do translations, metadata, Contents and sources. They
		// are still files of the suite: apt keeps its old lists.
		{line: "E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-i386/Packages  404  Not Found [IP: 169.254.0.3 80]", codename: "noble", suite: true, i386: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-i386/by-hash/SHA256/0123456789abcdef  Hash Sum mismatch", codename: "noble", suite: true, i386: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/i18n/Translation-en  404  Not Found", codename: "noble", suite: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-updates/main/dep11/Components-amd64.yml  404  Not Found", codename: "noble", suite: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-security/main/cnf/Commands-amd64  404  Not Found", codename: "noble", suite: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/source/Sources  404  Not Found", codename: "bookworm", suite: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/Contents-amd64  404  Not Found", codename: "bookworm", suite: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/Contents-amd64  404  Not Found", codename: "noble", suite: true},
		{line: "Err:8 http://archive.ubuntu.com/ubuntu noble-updates/main i386 Packages", codename: "noble", suite: true, i386: true},
		{line: "Err:9 http://archive.ubuntu.com/ubuntu noble/main Translation-en", codename: "noble", suite: true},
		{line: "Err:10 http://archive.ubuntu.com/ubuntu noble/main amd64 c-n-f Metadata", codename: "noble", suite: true},
		// Suites that lib32gcc-s1, lib32stdc++6 and libc6-i386 are not installed
		// from, and another release.
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-backports/InRelease", codename: "noble"},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-proposed/InRelease", codename: "noble"},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/jammy-updates/InRelease", codename: "noble"},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-backports/InRelease", codename: "bookworm"},
		// Components other than main, in the same transaction as main.
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-i386/Packages  404  Not Found", codename: "noble", suite: true, i386: true},
		{line: "E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-amd64/Packages  404  Not Found", codename: "noble", suite: true},
		{line: "Err:11 http://archive.ubuntu.com/ubuntu noble/universe amd64 Packages", codename: "noble", suite: true},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/non-free-firmware/binary-amd64/Packages  404  Not Found", codename: "bookworm", suite: true},
		{line: "E: Failed to fetch http://archive.canonical.com/ubuntu/dists/noble/partner/binary-amd64/Packages  404  Not Found", codename: "noble", suite: true},
		// Third-party repositories.
		{line: "E: " + dockerSourceFailure, codename: "noble"},
		{line: "E: Failed to fetch https://download.docker.com/linux/debian/dists/bookworm/InRelease", codename: "bookworm"},
		{line: "E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease", codename: "noble"},
		{line: "E: Failed to fetch https://packages.microsoft.com/ubuntu/24.04/prod/dists/noble/InRelease", codename: "noble"},
		{line: "E: Failed to fetch https://packages.microsoft.com/debian/12/prod/dists/bookworm/InRelease", codename: "bookworm"},
		{line: "E: Failed to fetch https://esm.ubuntu.com/apps/ubuntu/dists/noble-apps-security/InRelease", codename: "noble"},
		{line: "E: Failed to fetch https://apt.postgresql.org/pub/repos/apt/dists/noble-pgdg/InRelease", codename: "noble"},
		{line: "E: " + qaUnresolvableSourceFailure, codename: "noble"},
		{line: qaNotFoundSourceFailure, codename: "noble"},
		// Known limits of recognizing the archive by its layout (see
		// distroArchiveAptFile and README.md): a mirror below a longer path
		// is not recognized, and a third-party repository with the archive's
		// layout and suites is taken for the archive (above: partner).
		{line: "E: Failed to fetch http://mirror.example/pub/ubuntu/dists/noble/InRelease", codename: "noble"},
		{line: "E: The repository 'https://apt.kitware.com/ubuntu noble Release' does not have a Release file.", codename: "noble", want: true},
		{line: "E: Failed to fetch http://archive.canonical.com/ubuntu/dists/noble/InRelease  404  Not Found", codename: "noble", want: true},
		// Without a codename every suite of the archive layout counts.
		{line: "E: " + qaUnresolvableSourceFailure, want: true},
		{line: "E: " + dockerSourceFailure},
		{line: "E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/binary-i386/Packages  404  Not Found", suite: true, i386: true},
	} {
		if got := mentionsDistroArchiveAptSource([]string{tc.line}, tc.codename); got != tc.want {
			t.Errorf("needed file of the archive in %q (codename %q) = %v, want %v", tc.line, tc.codename, got, tc.want)
		}
		if got := mentionsDistroArchiveAptSuite([]string{tc.line}, tc.codename); got != (tc.want || tc.suite) {
			t.Errorf("suite of the archive in %q (codename %q) = %v, want %v", tc.line, tc.codename, got, tc.want || tc.suite)
		}
		if got := mentionsDistroArchiveAptI386Index([]string{tc.line}, tc.codename); got != tc.i386 {
			t.Errorf("i386 index of the archive in %q (codename %q) = %v, want %v", tc.line, tc.codename, got, tc.i386)
		}
	}
}

// QA run-3-matrix M2: when one repository lacks a Release file, real Ubuntu
// 24.04 "apt-get update -q" exits 100 before ListUpdate emits W: lines, so a
// second unreachable repository only appears as an "Err:" line (which -qq
// suppressed). Both unrelated repositories must be named in the warning.
func TestSteamCMDRefreshNamesErrAndERepositoriesFromQuietLevelOneOutput(t *testing.T) {
	useSteamCMDDistroCodename(t, "noble")
	realUpdateQOutput := aptOutput(
		"Ign:1 http://127.0.0.1:9/nonexistent stable InRelease",
		"Hit:2 http://archive.ubuntu.com/ubuntu noble InRelease",
		"Ign:6 https://packages.microsoft.com/repos/trqa-nonexistent stable InRelease",
		"Err:7 https://packages.microsoft.com/repos/trqa-nonexistent stable Release",
		"  404  Not Found [IP: 13.107.246.74 443]",
		"Err:1 http://127.0.0.1:9/nonexistent stable InRelease",
		"  Could not connect to 127.0.0.1:9 (127.0.0.1). - connect (111: Connection refused)",
		"E: The repository 'https://packages.microsoft.com/repos/trqa-nonexistent stable Release' does not have a Release file.",
	)
	useFakeSteamCMDPackageCommands(t, func(args []string) (string, error) {
		if strings.Join(args, " ") == steamCMDUpdateCall {
			return realUpdateQOutput, errors.New("exit status 100")
		}
		return "ok", nil
	})
	logs := capturePanelLog(t)
	if err := runSteamCMDDependencySteps(func(int, int, string) {}); err != nil {
		t.Fatalf("unrelated broken sources stopped setup: %v", err)
	}
	for _, want := range []string{"packages.microsoft.com/repos/trqa-nonexistent", "http://127.0.0.1:9/nonexistent"} {
		if !strings.Contains(logs.String(), steamCMDUnrelatedWarningLog) || !strings.Contains(logs.String(), want) {
			t.Fatalf("warning log missing %q:\n%s", want, logs.String())
		}
	}
}
