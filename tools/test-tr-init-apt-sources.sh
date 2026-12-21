#!/usr/bin/env bash
# Exercises the dependency install of tr.sh --init (install_init_packages) with a
# fake apt-get. The package lists are refreshed once in apt's default mode:
# sources other than the distribution's own archive that fail are reported and
# ignored; a suite of the archive that apt only warns about, or whose other
# files fail (the i386 index of an amd64-only mirror, a translation), is
# reported as not refreshed (apt keeps the old lists of the whole suite) and
# the install goes on; an error line naming a file of the archive that the
# install needs (the suite's InRelease or Release file, the binary-amd64 or
# binary-all index of main), or a failure that names no source, stops the
# initialization.
# Usage: bash tools/test-tr-init-apt-sources.sh [path/to/tr.sh]
# Never runs the real apt-get.
set -u

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tr_sh="${1:-$script_dir/../tr.sh}"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    failures=$((failures + 1))
}

pass() {
    printf 'ok - %s\n' "$*"
}

# shellcheck source=../tr.sh
source "$tr_sh" </dev/null
set +e

CALLS="$tmp/calls"
# Output of the fake apt-get for the update and the install. As with apt, a
# command fails when its output has an "E:" line.
UPDATE_OUTPUT=""
INSTALL_OUTPUT=""
apt-get() {
    local args="$*" call output=""
    case "$args" in
        *" update -qq") call=update; output="$UPDATE_OUTPUT" ;;
        *" install -y --no-install-recommends --no-remove "*)
            call="install ${args##*--no-remove } (DEBIAN_FRONTEND=${DEBIAN_FRONTEND:-})"
            output="$INSTALL_OUTPUT"
            ;;
        *) call="unexpected: $args" ;;
    esac
    printf '%s\n' "$call" >> "$CALLS"
    # apt prints its E: and W: lines on stderr.
    [ -z "$output" ] || printf '%s\n' "$output" >&2
    if printf '%s\n' "$output" | grep -q '^E:'; then
        return 100
    fi
    return 0
}

INSTALL_CALL='install lib32gcc-s1 lib32stdc++6 (DEBIAN_FRONTEND=noninteractive)'
INDEX_FILES_FAILED_W='W: Some index files failed to download. They have been ignored, or old ones used instead.'
DOCKER_FAILURE="Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  Could not connect to download.docker.com:443 (3.162.38.39), connection timed out"
# The sources of the v1.5.5 QA run (see api/dotnet_apt_refresh_test.go).
QA_UNRESOLVABLE="Failed to fetch http://trqa-nonexistent.invalid/ubuntu/dists/stable/InRelease  Could not resolve 'trqa-nonexistent.invalid'"
QA_NOT_FOUND='E: Failed to fetch https://packages.microsoft.com/repos/trqa-nonexistent/dists/stable/main/binary-amd64/Packages  404  Not Found [IP: 13.107.213.74 443]'
ARCHIVE_TIMEOUT='Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/InRelease  Could not connect to archive.ubuntu.com:80 (185.125.190.81), connection timed out'
SECURITY_TIMEOUT='Failed to fetch http://security.ubuntu.com/ubuntu/dists/noble-security/InRelease  Could not connect to security.ubuntu.com:80 (91.189.91.83), connection timed out'
ARCHIVE_NOT_FOUND='E: Failed to fetch http://security.ubuntu.com/ubuntu/dists/noble-security/main/binary-amd64/Packages  404  Not Found'
UPDATES_MIRROR_NOT_FOUND='E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages  404  Not Found [IP: 169.254.0.3 80]'
I386_NOT_FOUND='E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-i386/Packages  404  Not Found [IP: 169.254.0.3 80]'
KEYRING_WARNING='W: http://archive.ubuntu.com/ubuntu/dists/noble/InRelease: Key is stored in legacy trusted.gpg keyring (/etc/apt/trusted.gpg), see the DEPRECATION section in apt-key(8) for details.'
UNNAMED_FAILURE=$(printf '%s\n%s' \
    "E: Problem executing scripts APT::Update::Post-Invoke-Success 'if /usr/bin/test -w /var/lib/command-not-found/ ; then fi'" \
    'E: Sub-process returned an error code')
ARCHIVE_WARNED='警告：系统自带的 Ubuntu/Debian 软件源或其镜像这次没有更新成功，沿用已有的软件包列表继续安装：'
UNRELATED_WARNED='警告：以下软件源与初始化需要的依赖无关，更新失败已忽略并继续'
ARCHIVE_STOPPED='更新软件包列表失败：系统自带的 Ubuntu/Debian 软件源或其镜像无法更新'
OTHERS_LISTED='另外以下软件源也没有更新成功：'
I386_HINT='面板已不再需要 i386 架构，服务器上没有其他软件使用 i386 时，执行 sudo dpkg --remove-architecture i386 后系统软件源即可重新更新'

# run_install CODENAME: install_init_packages for the 32-bit SteamCMD libraries.
run_install() {
    : > "$CALLS"
    install_init_packages "$1" lib32gcc-s1 lib32stdc++6 > "$tmp/stdout" 2> "$tmp/stderr"
    status=$?
    calls=$(paste -sd '|' "$CALLS")
    stderr=$(cat "$tmp/stderr")
}

# expect NAME STATUS CALLS [TEXT...]: the last run_install exited with STATUS,
# ran CALLS ("|"-separated) and printed every TEXT on stderr.
expect() {
    local name="$1" want_status="$2" want_calls="$3" text ok=1
    shift 3
    if [ "$status" != "$want_status" ]; then
        fail "$name: exit status $status, want $want_status; stderr: $stderr"
        ok=0
    fi
    if [ "$calls" != "$want_calls" ]; then
        fail "$name: apt-get calls '$calls', want '$want_calls'"
        ok=0
    fi
    for text in "$@"; do
        if [[ "$stderr" != *"$text"* ]]; then
            fail "$name: stderr lacks '$text': $stderr"
            ok=0
        fi
    done
    [ "$ok" = 0 ] || pass "$name"
}

# expect_not NAME TEXT...: the last run_install printed none of TEXT on stderr.
expect_not() {
    local name="$1" text
    shift
    for text in "$@"; do
        if [[ "$stderr" == *"$text"* ]]; then
            fail "$name: stderr has '$text': $stderr"
        fi
    done
}

UPDATE_OUTPUT="" INSTALL_OUTPUT=""
run_install noble
expect 'a clean refresh installs right away' 0 "update|$INSTALL_CALL"
expect_not 'a clean refresh' '警告' '依赖安装失败'

# Unrelated sources: a transient failure is only a warning in apt's default mode.
UPDATE_OUTPUT=$(printf '%s\n%s' "W: $DOCKER_FAILURE" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an unreachable Docker source is ignored with a warning' 0 "update|$INSTALL_CALL" \
    "$UNRELATED_WARNED" 'https://download.docker.com/linux/ubuntu/dists/noble/InRelease'
expect_not 'an unreachable Docker source' '依赖安装失败' "$ARCHIVE_WARNED"

# A 404 Not Found fails apt's default mode, but not the initialization.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "W: $QA_UNRESOLVABLE" "$QA_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a third-party source answering 404 is ignored' 0 "update|$INSTALL_CALL" \
    "$UNRELATED_WARNED" "$QA_NOT_FOUND" "W: $QA_UNRESOLVABLE"

# The .NET PPA the panel sets up has the release's suite, but is not the archive.
UPDATE_OUTPUT='W: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease  Could not connect'
run_install noble
expect 'an unreachable PPA is ignored' 0 "update|$INSTALL_CALL" "$UNRELATED_WARNED" 'ppa.launchpadcontent.net/dotnet/backports'

# A suite of the archive that the packages are not installed from has an
# InRelease file of its own: apt still refreshes the release's suites.
UPDATE_OUTPUT='E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-backports/main/binary-i386/Packages  404  Not Found'
run_install noble
expect 'a failing backports suite of the archive is ignored' 0 "update|$INSTALL_CALL" "$UNRELATED_WARNED" 'dists/noble-backports'
expect_not 'a failing backports suite of the archive' "$ARCHIVE_WARNED" "$I386_HINT"

# Files of a suite of the archive that the install does not read do not stop
# the initialization, but apt does not skip them either: when one that the
# Release file lists fails, apt cancels the update of the whole suite and
# keeps its old lists (v1.5.7 review). They are reported as the archive's.
UPDATE_OUTPUT='E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-amd64/Packages  404  Not Found'
run_install noble
expect 'a failing universe index keeps the old lists of the suite' 0 "update|$INSTALL_CALL" "$ARCHIVE_WARNED" 'dists/noble/universe'
expect_not 'a failing universe index' "$UNRELATED_WARNED" "$I386_HINT" '依赖安装失败'

# The case of the v1.5.7 review: an amd64-only mirror whose Release file still
# lists i386 answers 404 for the i386 index of main (fetched where the i386
# architecture was added). lib32gcc-s1, lib32stdc++6 and libc6-i386 are amd64
# packages, so the initialization goes on, with the old noble-updates lists.
UPDATE_OUTPUT=$(printf '%s\n%s' "$I386_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an amd64-only mirror without the i386 index of main keeps the old lists' 0 "update|$INSTALL_CALL" \
    "$ARCHIVE_WARNED" 'http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-i386/Packages' "$I386_HINT"
expect_not 'an amd64-only mirror without the i386 index of main' '依赖安装失败' "$ARCHIVE_STOPPED" "$UNRELATED_WARNED"

UPDATE_OUTPUT='E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-i386/Packages  404  Not Found'
run_install noble
expect 'a missing i386 index of universe suggests removing i386' 0 "update|$INSTALL_CALL" "$ARCHIVE_WARNED" "$I386_HINT"

# Metadata of main that apt-get install does not read.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s\n%s' \
    'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/i18n/Translation-en  404  Not Found' \
    'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-updates/main/dep11/Components-amd64.yml  404  Not Found' \
    'W: Failed to fetch http://security.debian.org/debian-security/dists/bookworm-security/main/source/Sources  Could not connect to security.debian.org:80' \
    "$INDEX_FILES_FAILED_W")
run_install bookworm
expect 'translations and metadata of main keep the old lists' 0 "update|$INSTALL_CALL" "$ARCHIVE_WARNED" \
    'bookworm/main/i18n/Translation-en' 'bookworm-updates/main/dep11/Components-amd64.yml' 'bookworm-security/main/source/Sources'
expect_not 'translations and metadata of main' '依赖安装失败' "$UNRELATED_WARNED" "$I386_HINT"

UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$I386_NOT_FOUND" "$QA_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an amd64-only mirror next to a third-party source answering 404 goes on with both warnings' 0 "update|$INSTALL_CALL" \
    "$ARCHIVE_WARNED" "$UNRELATED_WARNED" "$I386_HINT"
unrelated_part=${stderr#*"$UNRELATED_WARNED"}
if [[ "$unrelated_part" == *'mirrors.tencentyun.com'* ]]; then
    fail 'the i386 index of the archive was reported as an unrelated source'
fi

# Only fetch failures name failed sources; a keyring notice does not.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$KEYRING_WARNING" "W: $DOCKER_FAILURE" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a keyring notice about the archive is not a failure' 0 "update|$INSTALL_CALL" "$UNRELATED_WARNED"
expect_not 'a keyring notice about the archive' "$ARCHIVE_WARNED"
if [[ "$APT_IGNORED_SOURCES" == *'legacy trusted.gpg'* ]]; then
    fail 'a keyring notice was kept as an ignored source'
fi

# The archive apt only warns about (v1.5.7 review): apt keeps its lists.
UPDATE_OUTPUT=$(printf '%s\n%s' "W: $SECURITY_TIMEOUT" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a transient -security failure goes on with a warning' 0 "update|$INSTALL_CALL" \
    "$ARCHIVE_WARNED" "W: $SECURITY_TIMEOUT"
expect_not 'a transient -security failure' "$UNRELATED_WARNED" '依赖安装失败'

UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "W: $DOCKER_FAILURE" "W: $ARCHIVE_TIMEOUT" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'the archive and a Docker source timing out go on with both warnings' 0 "update|$INSTALL_CALL" \
    "$ARCHIVE_WARNED" "$UNRELATED_WARNED"
unrelated_part=${stderr#*"$UNRELATED_WARNED"}
if [[ "$unrelated_part" == *'archive.ubuntu.com'* ]]; then
    fail 'the archive was reported as an unrelated source'
fi

UPDATE_OUTPUT=$(printf '%s\n%s' 'W: 无法下载 http://mirrors.aliyun.com/ubuntu/dists/noble/InRelease  无法发起与 mirrors.aliyun.com:80 (203.0.113.7) 的连接' \
    'W: 部分索引文件下载失败。如果忽略它们，那将转而使用旧的索引文件。')
run_install noble
expect 'a translated transient archive failure goes on with a warning' 0 "update|$INSTALL_CALL" "$ARCHIVE_WARNED" 'mirrors.aliyun.com/ubuntu'

# Persistent failures of the distribution's archive.

# expect_cause NAME CAUSE [OTHER...]: the stop message of the last run_install
# lists CAUSE as the archive's failure, and each OTHER apart from it.
expect_cause() {
    local name="$1" cause="$2" listed causes others="" other ok=1
    shift 2
    listed=${stderr#*"$ARCHIVE_STOPPED"}
    causes=${listed%%"$OTHERS_LISTED"*}
    if [[ "$listed" == *"$OTHERS_LISTED"* ]]; then
        others=${listed#*"$OTHERS_LISTED"}
    fi
    if [[ "$causes" != *"$cause"* ]]; then
        fail "$name: the archive's failure '$cause' is not listed as the cause: $listed"
        ok=0
    fi
    if [ "$#" -eq 0 ] && [ -n "$others" ]; then
        fail "$name: other sources are listed: $others"
        ok=0
    fi
    for other in "$@"; do
        if [[ "$causes" == *"$other"* ]] || [[ "$others" != *"$other"* ]]; then
            fail "$name: '$other' is not listed apart from the archive's failure: $listed"
            ok=0
        fi
    done
    [[ "$listed" != *remove-architecture* ]] || { fail "$name: suggests removing i386"; ok=0; }
    [ "$ok" = 0 ] || pass "$name: lists the cause apart"
}

UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "W: $DOCKER_FAILURE" "$ARCHIVE_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an archive answering 404 stops the initialization' 1 'update' \
    "$ARCHIVE_STOPPED" "$ARCHIVE_NOT_FOUND" '依赖安装失败，面板初始化已停止。'
expect_not 'an archive answering 404' '警告'
expect_cause 'an archive answering 404' "$ARCHIVE_NOT_FOUND" "W: $DOCKER_FAILURE"

# v1.5.7 review: a third-party source failing first is not listed as the cause.
DOCKER_NOT_FOUND='E: Failed to fetch https://download.docker.com/linux/ubuntu/dists/noble/InRelease  404  Not Found'
ARCHIVE_AMD64_NOT_FOUND='E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages  404  Not Found'
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$DOCKER_NOT_FOUND" "$ARCHIVE_AMD64_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an archive answering 404 after a Docker source answering 404 stops the initialization' 1 'update' "$ARCHIVE_STOPPED"
expect_cause 'an archive answering 404 after a Docker source answering 404' "$ARCHIVE_AMD64_NOT_FOUND" "$DOCKER_NOT_FOUND"

# A suite of the archive that apt only warned about did not stop it either.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$ARCHIVE_AMD64_NOT_FOUND" "W: $SECURITY_TIMEOUT" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'an archive answering 404 next to a transient -security failure stops the initialization' 1 'update' "$ARCHIVE_STOPPED"
expect_cause 'an archive answering 404 next to a transient -security failure' "$ARCHIVE_AMD64_NOT_FOUND" "W: $SECURITY_TIMEOUT"

# libc6-i386 must match the installed libc6, which comes from -updates; it is
# in the amd64 index of main.
UPDATE_OUTPUT=$(printf '%s\n%s' "$UPDATES_MIRROR_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a cloud mirror of the -updates suite answering 404 stops the initialization' 1 'update' \
    "$ARCHIVE_STOPPED" "$UPDATES_MIRROR_NOT_FOUND"
expect_cause 'a cloud mirror of the -updates suite answering 404' "$UPDATES_MIRROR_NOT_FOUND"

# The i386 index failing next to the amd64 one does not hide it.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$I386_NOT_FOUND" "$UPDATES_MIRROR_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'the amd64 and i386 indexes of main answering 404 stop the initialization' 1 'update' \
    "$ARCHIVE_STOPPED" "$UPDATES_MIRROR_NOT_FOUND"
expect_cause 'the amd64 and i386 indexes of main answering 404' "$UPDATES_MIRROR_NOT_FOUND" "$I386_NOT_FOUND"

UPDATE_OUTPUT='E: Failed to fetch https://mirrors.aliyun.com/debian/dists/bookworm/main/binary-all/Packages  404  Not Found'
run_install bookworm
expect 'a Debian mirror without the arch-all index of main stops the initialization' 1 'update' \
    '系统自带的 Ubuntu/Debian 软件源' 'dists/bookworm/main/binary-all/Packages'

UPDATE_OUTPUT="E: The repository 'https://mirrors.aliyun.com/debian-security bookworm-security Release' does not have a Release file."
run_install bookworm
expect 'a Debian security mirror without a Release file stops the initialization' 1 'update' \
    '系统自带的 Ubuntu/Debian 软件源' 'https://mirrors.aliyun.com/debian-security bookworm-security'

UPDATE_OUTPUT='E: 仓库 “http://mirrors.tencentyun.com/ubuntu noble-updates Release” 没有 Release 文件。'
run_install noble
expect 'a translated archive failure stops the initialization' 1 'update' '系统自带的 Ubuntu/Debian 软件源'

# Failures that name no source.
UPDATE_OUTPUT="$UNNAMED_FAILURE"
run_install noble
expect 'a failure naming no source stops the initialization' 1 'update' 'apt 没有指明是哪个软件源出错' 'Post-Invoke-Success'
expect_not 'a failure naming no source' '另外以下软件源' '警告'

UPDATE_OUTPUT=$(printf '%s\n%s' "$KEYRING_WARNING" "$UNNAMED_FAILURE")
run_install noble
expect 'a failure naming no source next to a keyring notice stops the initialization' 1 'update' 'apt 没有指明是哪个软件源出错'
expect_not 'a failure naming no source next to a keyring notice' '另外以下软件源' '警告' '已忽略'

UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "W: $DOCKER_FAILURE" "$INDEX_FILES_FAILED_W" "$UNNAMED_FAILURE")
run_install noble
expect 'a failure naming no source lists the sources apt could not fetch' 1 'update' \
    'apt 没有指明是哪个软件源出错' '另外以下软件源这次也没有更新成功' "W: $DOCKER_FAILURE"

# The install itself fails after sources failed: the message lists them.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "W: $QA_UNRESOLVABLE" "$QA_NOT_FOUND" "$INDEX_FILES_FAILED_W")
INSTALL_OUTPUT='E: Unable to locate package lib32gcc-s1'
run_install noble
expect 'a failed install lists the ignored sources' 1 "update|$INSTALL_CALL" \
    'E: Unable to locate package lib32gcc-s1' '更新软件包列表时以下软件源无法更新，已忽略：' \
    "W: $QA_UNRESOLVABLE" "$QA_NOT_FOUND" '依赖安装失败，面板初始化已停止。'

UPDATE_OUTPUT=$(printf '%s\n%s' "W: $ARCHIVE_TIMEOUT" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a failed install lists the archive apt only warned about' 1 "update|$INSTALL_CALL" \
    '更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：' "W: $ARCHIVE_TIMEOUT" '依赖安装失败，面板初始化已停止。'
expect_not 'a failed install after the archive apt only warned about' '已忽略' "$I386_HINT"

# v1.5.7 review: the i386 index of an amd64-only mirror kept the lists of
# noble-updates old; it is not listed as ignored, and the hint follows.
UPDATE_OUTPUT=$(printf '%s\n%s\n%s' "$I386_NOT_FOUND" "$QA_NOT_FOUND" "$INDEX_FILES_FAILED_W")
run_install noble
expect 'a failed install after a missing i386 index suggests removing i386' 1 "update|$INSTALL_CALL" \
    '更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：' '更新软件包列表时以下软件源无法更新，已忽略：' \
    "$I386_HINT" '依赖安装失败，面板初始化已停止。'
install_part=${stderr#*'E: Unable to locate package lib32gcc-s1'}
ignored_part=${install_part#*'已忽略：'}
if [[ "$ignored_part" == *'mirrors.tencentyun.com'* ]] || [[ "$ignored_part" != *"$QA_NOT_FOUND"* ]]; then
    fail "a failed install lists the i386 index of the archive as ignored: $install_part"
fi
if [[ "$install_part" != *"$I386_HINT"* ]]; then
    fail "a failed install does not repeat the i386 hint: $install_part"
fi
INSTALL_OUTPUT=""

# Which sources count as the archive (the same cases as the panel's
# TestSteamCMDDistroArchiveAptSources).
# archive_case NEEDED CODENAME LINE [SUITE [I386]]: LINE names a file of the
# archive that the install needs (NEEDED, apt_lines_name_distro_archive), any
# file of a suite of the archive (SUITE, apt_lines_name_distro_archive_suite;
# yes when NEEDED is) and a binary-i386 index of one (I386); yes or no.
archive_case() {
    local want="$1" codename="$2" line="$3" want_suite="${4:-$1}" want_i386="${5:-no}"
    local got=no got_suite=no got_i386=no
    apt_lines_name_distro_archive "$line" "$codename" && got=yes
    apt_lines_name_distro_archive_suite "$line" "$codename" && got_suite=yes
    apt_lines_name_distro_archive_i386_index "$line" "$codename" && got_i386=yes
    if [ "$got/$got_suite/$got_i386" = "$want/$want_suite/$want_i386" ]; then
        pass "archive=$want suite=$want_suite i386=$want_i386 ($codename): $line"
    else
        fail "archive=$got suite=$got_suite i386=$got_i386, want $want/$want_suite/$want_i386 ($codename): $line"
    fi
}
archive_case yes noble "E: $ARCHIVE_TIMEOUT"
archive_case yes noble "W: $SECURITY_TIMEOUT"
archive_case yes noble 'E: Failed to fetch https://mirrors.aliyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages  404  Not Found'
archive_case yes noble 'E: Failed to fetch http://mirrors.tencentyun.com/ubuntu/dists/noble-updates/main/binary-amd64/Packages.xz  404  Not Found'
archive_case yes noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/by-hash/SHA256/0123456789abcdef  Hash Sum mismatch'
archive_case yes bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/binary-all/Packages  404  Not Found'
archive_case yes noble 'E: Failed to fetch http://ports.ubuntu.com/ubuntu-ports/dists/noble/InRelease'
archive_case yes Noble 'E: Failed to fetch HTTP://ARCHIVE.UBUNTU.COM/UBUNTU/DISTS/NOBLE/InRelease'
archive_case yes bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-updates/Release.gpg'
archive_case yes noble 'Err:2 http://azure.archive.ubuntu.com/ubuntu noble-updates InRelease'
archive_case yes noble 'Err:7 http://archive.ubuntu.com/ubuntu noble-updates/main amd64 Packages'
archive_case yes bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/InRelease'
archive_case yes bookworm "E: The repository 'http://mirrors.cloud.aliyuncs.com/debian-security bookworm-security Release' does not have a Release file."
# Index files of main that the install does not read: they do not stop the
# initialization, but are files of the suite (apt keeps its old lists).
archive_case no noble "$I386_NOT_FOUND" yes yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/binary-i386/by-hash/SHA256/0123456789abcdef  Hash Sum mismatch' yes yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/main/i18n/Translation-en  404  Not Found' yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-updates/main/dep11/Components-amd64.yml  404  Not Found' yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-security/main/cnf/Commands-amd64  404  Not Found' yes
archive_case no bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/source/Sources  404  Not Found' yes
archive_case no bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/Contents-amd64  404  Not Found' yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/Contents-amd64  404  Not Found' yes
archive_case no noble 'Err:8 http://archive.ubuntu.com/ubuntu noble-updates/main i386 Packages' yes yes
archive_case no noble 'Err:9 http://archive.ubuntu.com/ubuntu noble/main Translation-en' yes
archive_case no noble 'Err:10 http://archive.ubuntu.com/ubuntu noble/main amd64 c-n-f Metadata' yes
# Suites that the packages are not installed from, and another release.
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-backports/InRelease'
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble-proposed/InRelease'
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/jammy-updates/InRelease'
archive_case no bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm-backports/InRelease'
# Components other than main, in the same transaction as main.
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-i386/Packages  404  Not Found' yes yes
archive_case no noble 'E: Failed to fetch http://archive.ubuntu.com/ubuntu/dists/noble/universe/binary-amd64/Packages  404  Not Found' yes
archive_case no noble 'Err:11 http://archive.ubuntu.com/ubuntu noble/universe amd64 Packages' yes
archive_case no bookworm 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/non-free-firmware/binary-amd64/Packages  404  Not Found' yes
archive_case no noble 'E: Failed to fetch http://archive.canonical.com/ubuntu/dists/noble/partner/binary-amd64/Packages  404  Not Found' yes
# Third-party repositories.
archive_case no noble "E: $DOCKER_FAILURE"
archive_case no bookworm 'E: Failed to fetch https://download.docker.com/linux/debian/dists/bookworm/InRelease'
archive_case no noble 'E: Failed to fetch https://ppa.launchpadcontent.net/dotnet/backports/ubuntu/dists/noble/InRelease'
archive_case no noble 'E: Failed to fetch https://packages.microsoft.com/ubuntu/24.04/prod/dists/noble/InRelease'
archive_case no bookworm 'E: Failed to fetch https://packages.microsoft.com/debian/12/prod/dists/bookworm/InRelease'
archive_case no noble 'E: Failed to fetch https://esm.ubuntu.com/apps/ubuntu/dists/noble-apps-security/InRelease'
archive_case no noble 'E: Failed to fetch https://apt.postgresql.org/pub/repos/apt/dists/noble-pgdg/InRelease'
archive_case no noble "E: $QA_UNRESOLVABLE"
archive_case no noble "$QA_NOT_FOUND"
# Known limits of recognizing the archive by its layout (see README.md); the
# partner component above is one.
archive_case no noble 'E: Failed to fetch http://mirror.example/pub/ubuntu/dists/noble/InRelease'
archive_case yes noble "E: The repository 'https://apt.kitware.com/ubuntu noble Release' does not have a Release file."
archive_case yes noble 'E: Failed to fetch http://archive.canonical.com/ubuntu/dists/noble/InRelease  404  Not Found'
# Without a codename every suite of the archive layout counts.
archive_case yes '' "E: $QA_UNRESOLVABLE"
archive_case no '' "E: $DOCKER_FAILURE"
archive_case no '' 'E: Failed to fetch http://deb.debian.org/debian/dists/bookworm/main/binary-i386/Packages  404  Not Found' yes yes

# initialize_server hands the release codename from /etc/os-release to the install.
init_source=$(declare -f initialize_server)
if [[ "$init_source" == *'install_init_packages "$VERSION_CODENAME" "${missing[@]}"'* ]] &&
   [[ "$init_source" == *'VERSION_CODENAME='* ]] &&
   [[ "$init_source" != *'APT::Update::Error-Mode'* ]]; then
    pass 'initialize_server installs its missing packages through install_init_packages'
else
    fail 'initialize_server does not install its missing packages through install_init_packages with VERSION_CODENAME'
fi

# The 32-bit SteamCMD libraries are amd64 packages: --steamcmd-deps installs
# them without adding the i386 architecture, as the panel's setup does now.
if [[ "$(declare -f initialize_server install_init_packages)" != *add-architecture* ]]; then
    pass 'the initialization does not add the i386 architecture'
else
    fail 'the initialization adds the i386 architecture'
fi

if [ "$failures" -gt 0 ]; then
    printf '%d failure(s)\n' "$failures" >&2
    exit 1
fi
echo 'all tr.sh init package-source checks passed'
