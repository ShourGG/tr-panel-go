#!/usr/bin/env bash
# Exercises tr.sh's update-channel release selection and the menu [6] script self-update
# against canned GitHub API JSON and fake mirrors.
# Usage: bash tools/test-tr-update.sh [path/to/tr.sh]
# Never reaches the network and never touches /opt, /etc or a real systemd.
set -u

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tr_sh="${1:-$script_dir/../tr.sh}"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0
skipped=0

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    failures=$((failures + 1))
}

pass() {
    printf 'ok - %s\n' "$*"
}

skip() {
    printf 'SKIP: %s\n' "$*"
    skipped=$((skipped + 1))
}

is_posix_fs() {
    case "$(uname -s)" in
        MINGW*|MSYS*|CYGWIN*) return 1 ;;
    esac
    return 0
}

# shellcheck source=../tr.sh
source "$tr_sh" </dev/null
set +e
RED='' GREEN='' YELLOW='' BLUE='' NC=''
INSTALL_DIR="$tmp/install"
CHANNEL_FILE="$INSTALL_DIR/update-channel"
# load_update_channel reads /etc/systemd/system/<name>.service: use a unit that cannot exist.
SERVICE_NAME="tr-panel-update-test-$$"
# Three proxies and GitHub itself, like tr.sh's own list.
MIRRORS=(
    "mirror0|https://api0.invalid|https://dl0.invalid|https://raw0.invalid"
    "mirror1|https://api1.invalid|https://dl1.invalid|https://raw1.invalid"
    "mirror2|https://api2.invalid|https://dl2.invalid|https://raw2.invalid"
    "GitHub 官方 (直连)|https://api.github.com|https://github.com|https://raw.githubusercontent.com"
)

# ---------------------------------------------------------------------------
# Canned Releases API responses, compact like api.github.com. Bodies quote the
# keys the awk fallback looks for, escaped as they are inside a JSON string.
release_json() {
    # release_json TAG DRAFT PRERELEASE PUBLISHED_AT
    printf '{"url":"https://api.github.com/repos/ShourGG/tr-panel-go/releases/1","author":{"login":"ShourGG","id":1,"type":"User","site_admin":false},"node_id":"RE_x","tag_name":"%s","target_commitish":"main","name":"TR Panel %s","draft":%s,"immutable":false,"prerelease":%s,"created_at":"%s","published_at":"%s","assets":[{"url":"https://api.github.com/repos/ShourGG/tr-panel-go/releases/assets/1","name":"terraria-panel","uploader":{"login":"ShourGG","id":1},"content_type":"application/octet-stream","state":"uploaded","size":1,"browser_download_url":"https://github.com/ShourGG/tr-panel-go/releases/download/%s/terraria-panel"},{"name":"SHA256SUMS","browser_download_url":"https://github.com/ShourGG/tr-panel-go/releases/download/%s/SHA256SUMS"}],"tarball_url":"https://api.github.com/repos/ShourGG/tr-panel-go/tarball/%s","body":"更新说明, \\"tag_name\\": \\"v9.9.9\\", \\"draft\\": false, \\"prerelease\\": true"}' \
        "$1" "$1" "$2" "$3" "$4" "$4" "$1" "$1" "$1"
}

release_list() {
    local first=1
    printf '['
    while [ "$#" -gt 0 ]; do
        [ "$first" = 1 ] || printf ','
        first=0
        release_json "$1" "$2" "$3" "$4"
        shift 4
    done
    printf ']'
}

# The state that stranded dev machines: the newest prerelease (v1.5.3-dev.3) is older than
# stable v1.5.6, and GitHub lists it before v1.5.6 because it was published later.
STRANDED_LIST=$(release_list \
    v1.6.0 true false 2026-12-20T00:00:00Z \
    v1.5.3-dev.3 false true 2026-12-15T00:00:00Z \
    v1.5.6-dev.3 false true 2026-12-12T00:00:00Z \
    v1.5.6 false false 2026-12-10T00:00:00Z \
    v1.5.5 false false 2026-11-10T00:00:00Z \
    v1.5.3-dev.2 false true 2026-10-01T00:00:00Z)
NEWER_DEV_LIST=$(release_list \
    v1.5.7-dev.9 false true 2026-12-21T00:00:00Z \
    v1.5.7-dev.11 true true 2026-12-22T00:00:00Z \
    v1.5.7-dev.10 false true 2026-12-19T00:00:00Z \
    v1.5.6 false false 2026-12-10T00:00:00Z)
STABLE_ONLY_LIST=$(release_list \
    v1.5.5 false false 2026-11-10T00:00:00Z \
    v1.5.10 false false 2026-12-10T00:00:00Z \
    v1.5.9 false false 2026-12-01T00:00:00Z)
DRAFT_ONLY_LIST=$(release_list v1.6.0 true false 2026-12-20T00:00:00Z)
# A mirror that re-indents the JSON: one key per line.
PRETTY_LIST='[
  {
    "tag_name": "v1.5.3-dev.3",
    "draft": false,
    "prerelease": true,
    "body": "x"
  },
  {
    "tag_name": "v1.5.6",
    "draft": false,
    "prerelease": false,
    "body": "y"
  }
]'
# A proxy that drops the leading keys: tag_name opens each object.
TAG_FIRST_LIST='[{"tag_name":"v1.5.3-dev.3","draft":false,"prerelease":true},{"tag_name":"v1.5.6","draft":false,"prerelease":false},{"tag_name":"v1.5.6-dev.3","draft":false,"prerelease":true},{"tag_name":"v1.5.7-dev.1","draft":true,"prerelease":true}]'
LATEST_STABLE=$(release_json v1.5.6 false false 2026-12-10T00:00:00Z)
LATEST_PRERELEASE=$(release_json v1.5.7-dev.1 false true 2026-12-11T00:00:00Z)

# check_selection NAME FUNCTION CHANNEL JSON WANT
check_selection() {
    local name="$1" selector="$2" channel="$3" json="$4" want="$5" got
    got=$(printf '%s' "$json" | "$selector" "$channel")
    if [ "$got" = "$want" ]; then
        pass "$selector: $name"
    else
        fail "$selector: $name selected '$got', want '$want'"
    fi
}

run_selection_cases() {
    local selector="$1"
    check_selection "dev reaches stable v1.5.6 past the newest prerelease v1.5.3-dev.3" "$selector" dev "$STRANDED_LIST" v1.5.6
    check_selection "dev compares dev.N numerically and skips drafts" "$selector" dev "$NEWER_DEV_LIST" v1.5.7-dev.10
    check_selection "dev orders stable releases by version, not by list order" "$selector" dev "$STABLE_ONLY_LIST" v1.5.10
    check_selection "dev ignores drafts" "$selector" dev "$DRAFT_ONLY_LIST" ""
    check_selection "dev handles re-indented JSON" "$selector" dev "$PRETTY_LIST" v1.5.6
    check_selection "dev handles objects that start with tag_name" "$selector" dev "$TAG_FIRST_LIST" v1.5.6
    check_selection "stable takes /releases/latest" "$selector" stable "$LATEST_STABLE" v1.5.6
    check_selection "stable refuses a prerelease from /releases/latest" "$selector" stable "$LATEST_PRERELEASE" ""
    check_selection "dev refuses an HTML error page" "$selector" dev "<html><body>502</body></html>" ""
}

# (1) awk fallback (hosts without python3), also with the other awks a host may have:
# Debian and Ubuntu install mawk as awk.
run_selection_cases select_release_tag_awk
for alternative in mawk "gawk --posix" "busybox awk"; do
    if ! printf 'x\n' | $alternative '{print}' >/dev/null 2>&1; then
        skip "$alternative not installed: select_release_tag_awk not exercised with it"
        continue
    fi
    eval "awk() { command $alternative \"\$@\"; }"
    printf '# awk = %s\n' "$alternative"
    run_selection_cases select_release_tag_awk
    unset -f awk
done

# (2) python3 branch, with whichever Python 3 this host has.
python_cmd=""
for candidate in python3 python; do
    if [ "$("$candidate" -c 'import sys; print(sys.version_info[0])' 2>/dev/null)" = 3 ]; then
        python_cmd="$candidate"
        break
    fi
done
if [ -n "$python_cmd" ]; then
    if [ "$python_cmd" != python3 ]; then
        python3() { python "$@"; }
    fi
    run_selection_cases select_release_tag_python
    [ "$python_cmd" = python3 ] || unset -f python3
else
    skip "no working Python 3 on this host: select_release_tag_python not exercised"
fi

# (3) A python3 that exists but cannot run falls back to awk.
python3() { return 9; }
check_selection "falls back to awk when python3 fails" select_release_tag dev "$STRANDED_LIST" v1.5.6
unset -f python3

# (4) get_latest_version: api.github.com first, then the mirror fallback, and the channel rules
# on top of the selection. GITHUB_API_UP=0 makes api.github.com fail like mirror 0.
CURL_LOG="$tmp/curl.log"
API_LIST="$STRANDED_LIST"
API_LATEST="$LATEST_STABLE"
GITHUB_API_UP=0
curl() {
    local url="${!#}"
    printf '%s\n' "$url" >> "$CURL_LOG"
    case "$url" in
        https://api0.invalid/*) return 22 ;;
        https://api.github.com/*) [ "$GITHUB_API_UP" = 1 ] || return 22 ;;
    esac
    case "$url" in
        */releases/latest) printf '%s' "$API_LATEST" ;;
        *"/releases?per_page=20") printf '%s' "$API_LIST" ;;
        *) return 22 ;;
    esac
}

latest_for() {
    # latest_for CHANNEL -> prints VERSION or FAILED
    : > "$CURL_LOG"
    CHANNEL_OVERRIDE="$1"
    VERSION_OVERRIDE=""
    MIRROR_IDX=0
    if get_latest_version; then
        printf '%s\n' "$VERSION"
    else
        printf 'FAILED\n'
    fi
}

got=$(latest_for dev)
[ "$got" = v1.5.6 ] || fail "dev channel resolved '$got', want v1.5.6"
[ "$(tr '\n' ' ' < "$CURL_LOG")" = "https://api.github.com/repos/ShourGG/tr-panel-go/releases?per_page=20 https://api0.invalid/repos/ShourGG/tr-panel-go/releases?per_page=20 https://api1.invalid/repos/ShourGG/tr-panel-go/releases?per_page=20 " ] ||
    fail "dev channel did not ask api.github.com, then fall back to the mirrors' release lists: $(cat "$CURL_LOG")"
# api.github.com answers: no mirror is asked.
GITHUB_API_UP=1
got=$(latest_for dev)
[ "$got" = v1.5.6 ] || fail "dev channel resolved '$got' from api.github.com, want v1.5.6"
[ "$(cat "$CURL_LOG")" = "https://api.github.com/repos/ShourGG/tr-panel-go/releases?per_page=20" ] ||
    fail "mirrors were asked although api.github.com answered: $(cat "$CURL_LOG")"
GITHUB_API_UP=0
got=$(latest_for stable)
[ "$got" = v1.5.6 ] || fail "stable channel resolved '$got', want v1.5.6"
grep -q '/releases/latest$' "$CURL_LOG" || fail "stable channel did not use /releases/latest"
API_LIST="$NEWER_DEV_LIST"
got=$(latest_for dev)
[ "$got" = v1.5.7-dev.10 ] || fail "dev channel resolved '$got', want v1.5.7-dev.10"
API_LATEST="$LATEST_PRERELEASE"
got=$(latest_for stable)
[ "$got" = FAILED ] || fail "stable channel accepted '$got' from a prerelease /releases/latest"
API_LIST="$DRAFT_ONLY_LIST"
got=$(latest_for dev)
[ "$got" = FAILED ] || fail "dev channel resolved '$got' from drafts only"
CHANNEL_OVERRIDE=""
unset -f curl
pass "get_latest_version: dev takes the newest prerelease or stable release, stable only stable"

# ---------------------------------------------------------------------------
# Menu [6]: script self-update.
fixtures="$tmp/fixtures"
mkdir -p "$fixtures"
# Every fixture but the ones about the end marker ends with it, so that each one fails a single check.
end_marker='# tr.sh end'
printf '#!/bin/bash\nset -e\nSCRIPT_VERSION="9.9.9"\necho updated\n%s\n' "$end_marker" > "$fixtures/valid.sh"
# What a malicious mirror serves: it passes every check validate_script_update can make.
printf '#!/bin/bash\nset -e\nSCRIPT_VERSION="9.9.9"\necho attacker code running as root\n%s\n' "$end_marker" > "$fixtures/evil.sh"
printf '<!DOCTYPE html>\n<html><body>502 Bad Gateway</body></html>\n' > "$fixtures/html.sh"
printf '#!/bin/bash\nSCRIPT_VERSION="9.9.9"\nif true; then\n    echo broken\n%s\n' "$end_marker" > "$fixtures/syntax.sh"
printf '#!/bin/bash\necho no version\n%s\n' "$end_marker" > "$fixtures/noversion.sh"
printf '#!/bin/bash\nSCRIPT_VERSION="latest"\n%s\n' "$end_marker" > "$fixtures/badversion.sh"
: > "$fixtures/empty.sh"
# A download cut off inside a function of the real script.
sed -n '1,/^update_script() {/p' "$tr_sh" > "$fixtures/truncated.sh"
# A download cut off between two complete top-level commands of the real script: bash -n passes.
sed -n '1,/^SCRIPT_SELF=/p' "$tr_sh" > "$fixtures/boundary.sh"
# The marker cut off mid-line.
head -c -4 "$tr_sh" > "$fixtures/midmarker.sh"
# A complete script of a lower version, as a mirror's stale cache serves it.
sed 's/^SCRIPT_VERSION=.*/SCRIPT_VERSION="0.0.1"/' "$tr_sh" > "$fixtures/older.sh"

# (5) validate_script_update.
[ "$(tail -n 1 "$tr_sh")" = "$end_marker" ] || fail "the last line of tr.sh is not '$end_marker'"
[ "$TR_SH_END_MARKER" = "$end_marker" ] || fail "TR_SH_END_MARKER is '$TR_SH_END_MARKER', want '$end_marker'"
bash -n "$fixtures/boundary.sh" || fail "the boundary fixture does not pass bash -n, so it does not exercise the end marker"
grep -q '^SCRIPT_VERSION=' "$fixtures/boundary.sh" || fail "the boundary fixture has no SCRIPT_VERSION"
grep -q '^SCRIPT_VERSION="0.0.1"$' "$fixtures/older.sh" || fail "the older fixture does not set SCRIPT_VERSION 0.0.1"
validate_script_update "$tr_sh" >/dev/null || fail "the current tr.sh does not pass validate_script_update"
validate_script_update "$fixtures/valid.sh" >/dev/null || fail "a valid script was rejected"
for bad in html syntax noversion badversion empty truncated boundary midmarker older; do
    validate_script_update "$fixtures/$bad.sh" >/dev/null && fail "validate_script_update accepted the $bad fixture"
done
validate_script_update "$fixtures/missing.sh" >/dev/null && fail "validate_script_update accepted a missing file"
case "$(validate_script_update "$fixtures/boundary.sh")" in
    *"不完整"*) ;;
    *) fail "no clear message for a script cut off between two top-level commands" ;;
esac
case "$(validate_script_update "$fixtures/older.sh")" in
    *"0.0.1 低于当前版本 ${SCRIPT_VERSION}"*"拒绝降级"*) ;;
    *) fail "no clear message for a script of a lower version" ;;
esac
pass "validate_script_update needs a complete script (end marker) that passes bash -n and sets SCRIPT_VERSION"

# Versions compare like release_version_gt: equal or higher passes, lower is a downgrade.
for current in 9.9.9 9.9.8 9.8.10 1.5.6; do
    validate_script_update "$fixtures/valid.sh" "$current" >/dev/null || fail "SCRIPT_VERSION 9.9.9 was refused over current $current"
done
for current in 9.9.10 9.10.0 10.0.0; do
    validate_script_update "$fixtures/valid.sh" "$current" >/dev/null && fail "SCRIPT_VERSION 9.9.9 was accepted over current $current"
done
pass "validate_script_update accepts the same or a higher SCRIPT_VERSION and refuses a downgrade"

# Prerelease-aware, unlike sort -V (which puts X.Y.Z-pre after X.Y.Z): X.Y.Z is higher than
# X.Y.Z-dev.N, and dev.N compares numerically. check_script_version NEW CURRENT accept|refuse
check_script_version() {
    local new="$1" current="$2" want="$3" fixture
    fixture="$fixtures/version-$new.sh"
    sed "s/^SCRIPT_VERSION=.*/SCRIPT_VERSION=\"$new\"/" "$fixtures/valid.sh" > "$fixture"
    if validate_script_update "$fixture" "$current" >/dev/null; then
        [ "$want" = accept ] || fail "SCRIPT_VERSION $new was accepted over current $current"
    else
        [ "$want" = refuse ] || fail "SCRIPT_VERSION $new was refused over current $current"
    fi
}
check_script_version 1.5.7 1.5.7-dev.1 accept
check_script_version 1.5.7-dev.1 1.5.7 refuse
check_script_version 1.5.7-dev.10 1.5.7-dev.9 accept
check_script_version 1.5.7-dev.9 1.5.7-dev.10 refuse
check_script_version 1.5.7-dev.1 1.5.7-dev.1 accept
check_script_version 1.5.7-dev.1 1.5.6 accept
check_script_version 1.5.6 1.5.7-dev.1 refuse
check_script_version 1.6.0-dev.1 1.5.10 accept
case "$(validate_script_update "$fixtures/version-1.5.7-dev.1.sh" 1.5.7)" in
    *"1.5.7-dev.1 低于当前版本 1.5.7"*"拒绝降级"*) ;;
    *) fail "no clear message for a prerelease script over its stable release" ;;
esac
pass "validate_script_update orders X.Y.Z above X.Y.Z-dev.N and dev.N numerically"

# release_version_gt uses the order select_release_tag picks the newest release by.
for pair in "1.5.7 1.5.7-dev.1" "1.5.7-dev.10 1.5.7-dev.9" "1.5.10 1.5.9" "1.6.0-dev.1 1.5.10" "1.5.7-rc.1 1.5.7-dev.3"; do
    read -r higher lower <<< "$pair"
    release_version_gt "$higher" "$lower" || fail "release_version_gt: $higher is not higher than $lower"
    release_version_gt "$lower" "$higher" && fail "release_version_gt: $lower is higher than $higher"
    for order in "v$higher v$lower" "v$lower v$higher"; do
        read -r first second <<< "$order"
        got=$(release_list "$first" false true 2026-12-01T00:00:00Z "$second" false true 2026-12-02T00:00:00Z | select_release_tag_awk dev)
        [ "$got" = "v$higher" ] || fail "select_release_tag_awk picked '$got' from $first and $second, release_version_gt says v$higher"
    done
done
release_version_gt 1.5.7 1.5.7 && fail "release_version_gt: 1.5.7 is higher than itself"
pass "release_version_gt agrees with select_release_tag's order"

# Menu [4] skips a downgrade like the in-panel upgrade: the version may come from a mirror, which
# can announce an older genuine release that passes its own SHA256SUMS. The running version comes
# from /api/health (v1.5.7 and later report it); without it the update goes ahead as before.
# HEALTH_RESPONSE is global: bash scoping would let panel_running_version's own locals hide a
# local of this function from the curl stub.
check_running_version() {
    local want="$2" got
    HEALTH_RESPONSE="$1"
    got=$(
        if [ -n "$HEALTH_RESPONSE" ]; then
            curl() { printf '%s' "$HEALTH_RESPONSE"; }
        else
            curl() { return 7; }
        fi
        panel_running_version 8800
    )
    [ "$got" = "$want" ] || fail "panel_running_version read '$got' from '$HEALTH_RESPONSE', want '$want'"
}
check_running_version '{"success":true,"status":"ok","service":"tr-panel","version":"1.5.7"}' 1.5.7
check_running_version '{"success":true,"status":"ok","service":"tr-panel","version":"1.5.7-dev.3"}' 1.5.7-dev.3
check_running_version '{"success":true,"status":"ok","service":"tr-panel"}' ""
check_running_version '{"success":true,"status":"ok","service":"other","version":"9.9.9"}' ""
check_running_version '{"service":"tr-panel","version":"1.5.7; rm -rf /"}' ""
check_running_version "" ""
for pair in "v1.5.6 1.5.7" "v1.5.7 1.6.0-dev.2" "v1.5.7-dev.3 1.5.7"; do
    read -r version running <<< "$pair"
    release_would_downgrade "$version" "$running" || fail "release_would_downgrade: installing $version over $running is not a downgrade"
done
for pair in "v1.5.7 1.5.7" "v1.5.8 1.5.7" "v1.5.7 1.5.7-dev.3" "v1.5.7 "; do
    read -r version running <<< "$pair"
    release_would_downgrade "$version" "${running:-}" && fail "release_would_downgrade: installing $version over '${running:-}' is a downgrade"
done
update_body=$(declare -f update_panel)
guard_at=$(printf '%s\n' "$update_body" | grep -n 'release_would_downgrade' | head -n 1 | cut -d: -f1)
download_at=$(printf '%s\n' "$update_body" | grep -n 'download_release_binary' | head -n 1 | cut -d: -f1)
[ -n "$guard_at" ] && [ -n "$download_at" ] && [ "$guard_at" -lt "$download_at" ] ||
    fail "update_panel does not check for a downgrade before it downloads"
pass "menu [4] refuses to replace the running version with a lower one"

# The startup notice compares like the downgrade check, so it never offers a script [6] refuses.
check_notice() {
    local remote="$1" current="$2" want="$3" got
    got=$(
        timeout() { shift; "$@"; }
        curl() { printf '#!/bin/bash\nSCRIPT_VERSION="%s"\n' "$remote"; }
        SCRIPT_VERSION="$current"
        check_script_update
    )
    case "$got" in
        *"发现新版本"*) [ "$want" = notice ] || fail "check_script_update offered $remote over current $current" ;;
        *) [ "$want" = none ] || fail "check_script_update did not offer $remote over current $current" ;;
    esac
}
check_notice 1.5.7 1.5.7-dev.1 notice
check_notice 1.5.7-dev.1 1.5.7 none
check_notice 1.5.7-dev.10 1.5.7-dev.9 notice
check_notice 1.5.7 1.5.7 none
pass "check_script_update uses the same prerelease-aware order"

# Fake sources: SCRIPT_SOURCE[i] is the fixture mirror i serves for tr.sh, or "fail"; index 3 is
# raw.githubusercontent.com itself (also the raw prefix of the "GitHub 官方 (直连)" mirror).
# Every download is logged as "MAX_TIME URL" ("-" for the default time limit).
DOWNLOAD_LOG="$tmp/download.log"
SCRIPT_SOURCE=(fail fail fail fail)
download_file() {
    local url="$1" output="$2" idx
    printf '%s %s\n' "${3:--}" "$url" >> "$DOWNLOAD_LOG"
    case "$url" in
        https://raw0.invalid/ShourGG/tr-panel-go/main/tr.sh\?nocache=*) idx=0 ;;
        https://raw1.invalid/ShourGG/tr-panel-go/main/tr.sh\?nocache=*) idx=1 ;;
        https://raw2.invalid/ShourGG/tr-panel-go/main/tr.sh\?nocache=*) idx=2 ;;
        https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh\?nocache=*) idx=3 ;;
        *) return 1 ;;
    esac
    rm -f "$output"
    [ "${SCRIPT_SOURCE[$idx]}" != fail ] || return 1
    # Like a proxy answering 200 with whatever it has: even an empty body counts as downloaded.
    cp "$fixtures/${SCRIPT_SOURCE[$idx]}.sh" "$output"
}

script_home="$tmp/home"
script="$script_home/tr.sh"
reset_script() {
    rm -rf "$script_home"
    mkdir -p "$script_home"
    printf '#!/bin/bash\nSCRIPT_VERSION="1.0.0"\necho current\n' > "$script"
    chmod 750 "$script"
    before_script=$(cksum < "$script")
    : > "$DOWNLOAD_LOG"
}

# sources_tried: the sources asked for tr.sh, in order: "github" or the mirror index.
sources_tried() {
    sed -E -e 's#^[^ ]+ ##' \
        -e 's#^https://raw\.githubusercontent\.com/.*#github#' \
        -e 's#^https://raw([0-9])\.invalid/.*#\1#' "$DOWNLOAD_LOG" | tr '\n' ' '
}

assert_no_leftovers() {
    local leftovers
    leftovers=$(ls -A "$script_home" | grep -v '^tr\.sh$')
    [ -z "$leftovers" ] || fail "$1 left temporary files next to the script: $leftovers"
}

# (6) GitHub itself first, with a short time limit: a mirror (selected or not) is never asked while
# raw.githubusercontent.com serves a valid script, whatever the mirrors would serve.
reset_script
MIRROR_IDX=1
SCRIPT_SOURCE=(evil fail evil valid)
output=$(install_script_update "$script" 2>&1 </dev/null)
rc=$?
[ "$rc" = 0 ] || fail "install_script_update returned $rc: $output"
cmp -s "$fixtures/valid.sh" "$script" || fail "the script was not replaced by GitHub's tr.sh"
[ "$(sources_tried)" = "github " ] || fail "sources tried '$(sources_tried)', want only GitHub"
grep -qx "$SCRIPT_DIRECT_TIMEOUT https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh?nocache=.*" "$DOWNLOAD_LOG" ||
    fail "GitHub's tr.sh was not fetched with the short time limit $SCRIPT_DIRECT_TIMEOUT: $(cat "$DOWNLOAD_LOG")"
[ "$SCRIPT_DIRECT_TIMEOUT" -le 60 ] || fail "SCRIPT_DIRECT_TIMEOUT is $SCRIPT_DIRECT_TIMEOUT, want a short time limit"
case "$output" in *"直接来自 GitHub"*) ;; *) fail "no message that the script came from GitHub: $output" ;; esac
case "$output" in *"注意"*) fail "a script from GitHub was reported as a mirror copy: $output" ;; esac
assert_no_leftovers "a successful update"
if is_posix_fs; then
    [ "$(stat -c %a "$script")" = 750 ] || fail "the updated script has mode $(stat -c %a "$script"), want the original 750"
else
    skip "script mode preservation not checked, $(uname -s) cannot represent POSIX file modes"
fi
pass "menu [6] takes tr.sh from GitHub first and never asks a mirror while GitHub serves it"

# (6b) GitHub unreachable: the selected mirror, as before; the output says it is a mirror copy and
# no other mirror is asked.
reset_script
MIRROR_IDX=1
SCRIPT_SOURCE=(evil valid evil fail)
output=$(install_script_update "$script" 2>&1 </dev/null)
rc=$?
[ "$rc" = 0 ] || fail "install_script_update returned $rc: $output"
cmp -s "$fixtures/valid.sh" "$script" || fail "the script was not replaced by the selected mirror's tr.sh"
[ "$(sources_tried)" = "github 1 " ] || fail "sources tried '$(sources_tried)', want GitHub, then the selected mirror"
grep -qx -- "- https://raw1.invalid/ShourGG/tr-panel-go/main/tr.sh?nocache=.*" "$DOWNLOAD_LOG" ||
    fail "the selected mirror was not asked with the default time limit: $(cat "$DOWNLOAD_LOG")"
case "$output" in
    *"注意"*"镜像 mirror1 提供的副本"*"不能确认它与 GitHub 上的 tr.sh 一致"*) ;;
    *) fail "the output does not say the script is a copy from the selected mirror: $output" ;;
esac
case "$output" in *"其他镜像（"*) fail "offered other mirrors although the selected one served a valid script: $output" ;; esac
[ "$MIRROR_IDX" = 1 ] || fail "MIRROR_IDX changed to $MIRROR_IDX"
assert_no_leftovers "an update from the selected mirror"
pass "without GitHub, menu [6] uses the selected mirror and says the script is a mirror copy"

# (6c) GitHub and the selected mirror both fail: the mirrors the user did not select are only tried
# after the user agrees. Declined (or no answer, as from /dev/null): nothing else is downloaded.
for answer in "" n N no "x"; do
    reset_script
    MIRROR_IDX=1
    SCRIPT_SOURCE=(evil html valid fail)
    output=$(printf '%s\n' "$answer" | install_script_update "$script" 2>&1)
    rc=$?
    [ "$rc" != 0 ] || fail "install_script_update succeeded although the user declined other mirrors ('$answer')"
    [ "$(cksum < "$script")" = "$before_script" ] || fail "the script changed although the user declined other mirrors ('$answer')"
    [ "$(sources_tried)" = "github 1 " ] || fail "sources tried '$(sources_tried)' ('$answer'), want no unselected mirror"
    case "$output" in
        *"其他镜像（mirror0、mirror2）"*"root"*"未尝试其他镜像"*"保留当前脚本"*) ;;
        *) fail "no clear warning and failure message ('$answer'): $output" ;;
    esac
    assert_no_leftovers "a declined update ('$answer')"
done
reset_script
MIRROR_IDX=1
SCRIPT_SOURCE=(evil html valid fail)
output=$(install_script_update "$script" 2>&1 </dev/null)
[ "$(sources_tried)" = "github 1 " ] || fail "sources tried '$(sources_tried)' without an answer, want no unselected mirror"
[ "$(cksum < "$script")" = "$before_script" ] || fail "the script changed without an answer"
pass "menu [6] asks before it tries mirrors the user did not select, and defaults to no"

# (6d) Agreed: the other mirrors in list order, never GitHub again (it was asked first), and the
# output names the mirror the copy came from.
for answer in y Y yes; do
    reset_script
    MIRROR_IDX=1
    SCRIPT_SOURCE=(html fail valid fail)
    output=$(printf '%s\n' "$answer" | install_script_update "$script" 2>&1)
    rc=$?
    [ "$rc" = 0 ] || fail "install_script_update returned $rc after '$answer': $output"
    cmp -s "$fixtures/valid.sh" "$script" || fail "the script was not replaced after '$answer'"
    [ "$(sources_tried)" = "github 1 0 2 " ] || fail "sources tried '$(sources_tried)' after '$answer', want 'github 1 0 2 '"
    case "$output" in
        *"注意"*"镜像 mirror2 提供的副本"*) ;;
        *) fail "the output does not name the mirror the copy came from ('$answer'): $output" ;;
    esac
    [ "$MIRROR_IDX" = 1 ] || fail "MIRROR_IDX changed to $MIRROR_IDX ('$answer')"
    assert_no_leftovers "an update from an unselected mirror ('$answer')"
done
# The selected mirror is GitHub itself: it is not asked twice.
reset_script
MIRROR_IDX=3
SCRIPT_SOURCE=(fail html valid fail)
output=$(printf 'y\n' | install_script_update "$script" 2>&1)
rc=$?
[ "$rc" = 0 ] || fail "install_script_update returned $rc with GitHub selected: $output"
[ "$(sources_tried)" = "github 0 1 2 " ] || fail "sources tried '$(sources_tried)' with GitHub selected, want 'github 0 1 2 '"
case "$output" in *"其他镜像（mirror0、mirror1、mirror2）"*) ;; *) fail "with GitHub selected, the prompt does not list the mirrors: $output" ;; esac
pass "menu [6] tries the unselected mirrors after the user agrees, GitHub only once"

# (6e) A release lookup ([0], [4], [5]) never moves the selected mirror. The selected mirror 0
# and api.github.com fail the lookup and mirror 1 answers it; [6] afterwards still treats
# mirror 0 as the selected one, and mirror 1, which the user never selected, needs a yes.
curl() {
    case "${!#}" in
        https://api1.invalid/*/releases/latest) printf '%s' "$LATEST_STABLE" ;;
        *) return 22 ;;
    esac
}
CHANNEL_OVERRIDE=stable
VERSION_OVERRIDE=""
MIRROR_IDX=0
get_latest_version
[ "$VERSION" = v1.5.6 ] && [ "$RELEASE_LOOKUP_MIRROR_IDX" = 1 ] ||
    fail "lookup got '$VERSION' from '$RELEASE_LOOKUP_MIRROR_IDX', want v1.5.6 from mirror 1"
[ "$MIRROR_IDX" = 0 ] || fail "the release lookup moved the selected mirror to $MIRROR_IDX"
CHANNEL_OVERRIDE=""
unset -f curl
reset_script
SCRIPT_SOURCE=(fail valid fail fail)
output=$(install_script_update "$script" 2>&1 </dev/null)
rc=$?
[ "$rc" != 0 ] || fail "[6] took the script from the mirror that answered the lookup without asking: $output"
[ "$(sources_tried)" = "github 0 " ] || fail "sources tried '$(sources_tried)' after the lookup, want GitHub, then the selected mirror 0"
case "$output" in *"其他镜像（mirror1、mirror2）"*) ;; *) fail "[6] did not ask before mirror 1 after the lookup: $output" ;; esac
[ "$(cksum < "$script")" = "$before_script" ] || fail "the script changed without an answer"
pass "a release lookup does not change which mirror [6] treats as selected"

# (7) No source serves a valid script: the current script stays byte-for-byte.
for sources in "syntax truncated empty fail" "fail fail fail fail" "noversion html fail older" "boundary older midmarker boundary"; do
    reset_script
    MIRROR_IDX=2
    read -r -a SCRIPT_SOURCE <<< "$sources"
    output=$(printf 'y\n' | install_script_update "$script" 2>&1)
    rc=$?
    [ "$rc" != 0 ] || fail "install_script_update succeeded with sources serving: $sources"
    [ "$(cksum < "$script")" = "$before_script" ] || fail "the current script changed with sources serving: $sources"
    [ "$(sources_tried)" = "github 2 0 1 " ] || fail "sources tried '$(sources_tried)', want 'github 2 0 1 ' ($sources)"
    case "$output" in *"保留当前脚本"*) ;; *) fail "no clear failure message ($sources): $output" ;; esac
    assert_no_leftovers "a failed update ($sources)"
    [ "$MIRROR_IDX" = 2 ] || fail "a failed update left MIRROR_IDX at $MIRROR_IDX"
done
pass "menu [6] leaves the current script untouched when every source fails validation"

# (7b) Each refused download says why before the next source is tried.
reset_script
MIRROR_IDX=0
SCRIPT_SOURCE=(older fail fail boundary)
output=$(install_script_update "$script" 2>&1 </dev/null)
for want in "不完整" "低于当前版本" "拒绝降级" "保留当前脚本"; do
    case "$output" in *"$want"*) ;; *) fail "install_script_update output does not mention '$want': $output" ;; esac
done
[ "$(cksum < "$script")" = "$before_script" ] || fail "a cut-off or older download replaced the script"
pass "menu [6] refuses a cut-off or older tr.sh and says why"

# (8) update_script exits 0 after an update and 1 (script untouched) after a failure.
reset_script
MIRROR_IDX=0
SCRIPT_SOURCE=(fail fail fail valid)
output=$(update_script "$script" 2>&1 </dev/null)
rc=$?
[ "$rc" = 0 ] || fail "update_script exited $rc after a valid download: $output"
case "$output" in *"脚本已更新至最新版本"*) ;; *) fail "update_script did not report the update: $output" ;; esac
cmp -s "$fixtures/valid.sh" "$script" || fail "update_script did not install the valid download"
reset_script
MIRROR_IDX=0
SCRIPT_SOURCE=(syntax syntax syntax syntax)
output=$(printf 'y\n' | update_script "$script" 2>&1)
rc=$?
[ "$rc" = 1 ] || fail "update_script exited $rc after failed downloads: $output"
[ "$(cksum < "$script")" = "$before_script" ] || fail "update_script changed the script after failed downloads"
pass "update_script exits 0 after an update and 1 with the script untouched"

# (9) Run from a pipe (curl ... | bash): there is no file to replace, nothing is downloaded.
reset_script
output=$(install_script_update "$script_home/missing.sh" 2>&1)
rc=$?
[ "$rc" != 0 ] || fail "install_script_update succeeded without a script file"
[ -s "$DOWNLOAD_LOG" ] && fail "install_script_update downloaded although there is no script file"
[ -e "$script_home/missing.sh" ] && fail "install_script_update created a script file"
case "$output" in *"不是本地文件"*) ;; *) fail "no clear message for a script that is not a file: $output" ;; esac
pass "menu [6] refuses to update a script that is not a local file"

# (10) The script path is resolved when tr.sh starts, not when [6] runs: menu [0]/[4]/[5] cd into
# INSTALL_DIR first, and a relative $0 (./tr.sh, as the README starts it) would then point there.
# Runs tr.sh's own top level up to its SCRIPT_SELF line as a real script, started with a relative
# path, then calls update_script from another directory.
harness_tail="$tmp/harness-tail.sh"
cat > "$harness_tail" <<'HARNESS'
set +e
RED='' GREEN='' YELLOW='' BLUE='' NC=''
MIRRORS=("mirror0|https://api0.invalid|https://dl0.invalid|https://raw0.invalid")
MIRROR_IDX=0
download_file() {
    printf '%s\n' "$1" >> "$HARNESS_DOWNLOAD_LOG"
    cp "$HARNESS_FIXTURE" "$2"
}
if [ -n "${HARNESS_CD:-}" ]; then
    cd "$HARNESS_CD" || exit 99
fi
update_script
HARNESS
harness_log="$tmp/harness-download.log"
run_home="$tmp/run-home"
install_like="$tmp/run-install"

if ! grep -q '^SCRIPT_SELF=' "$tr_sh"; then
    fail "tr.sh does not resolve SCRIPT_SELF when it starts"
else
    for start in "bash ./tr.sh" "./tr.sh"; do
        for decoy in yes no; do
            rm -rf "$run_home" "$install_like"
            mkdir -p "$run_home" "$install_like"
            sed -n '1,/^SCRIPT_SELF=/p' "$tr_sh" > "$run_home/tr.sh"
            cat "$harness_tail" >> "$run_home/tr.sh"
            chmod 750 "$run_home/tr.sh"
            self_path=$(realpath "$run_home/tr.sh")
            if [ "$decoy" = yes ]; then
                # The old [6] created exactly this copy when it was run after [4].
                printf '#!/bin/bash\nSCRIPT_VERSION="1.0.0"\necho stale copy\n' > "$install_like/tr.sh"
            fi
            : > "$harness_log"
            output=$(cd "$run_home" &&
                HARNESS_CD="$install_like" HARNESS_FIXTURE="$fixtures/valid.sh" HARNESS_DOWNLOAD_LOG="$harness_log" \
                    $start </dev/null 2>&1)
            rc=$?
            case_name="started as '$start', decoy in the install dir: $decoy"
            [ "$rc" = 0 ] || fail "update_script exited $rc after a cd ($case_name): $output"
            cmp -s "$fixtures/valid.sh" "$run_home/tr.sh" || fail "the running script was not updated after a cd ($case_name)"
            case "$output" in
                *"请重新运行: $self_path"*) ;;
                *) fail "update_script did not report the running script $self_path ($case_name): $output" ;;
            esac
            if [ "$decoy" = yes ]; then
                grep -q 'stale copy' "$install_like/tr.sh" || fail "update_script replaced the tr.sh in the directory it was cd'ed to ($case_name)"
            else
                [ -e "$install_like/tr.sh" ] && fail "update_script created a tr.sh in the directory it was cd'ed to ($case_name)"
            fi
            [ "$(wc -l < "$harness_log")" -eq 1 ] || fail "expected one download ($case_name), got: $(cat "$harness_log")"
        done
    done
    pass "menu [6] updates the running script after the menu has cd'ed into another directory"

    # (11) curl ... | bash: no script file, and $0 is just "bash". A file of that name in the
    # current directory (/usr/bin, say) must never be taken for the script.
    rm -rf "$run_home"
    mkdir -p "$run_home"
    printf '#!/bin/sh\necho not tr.sh\n' > "$run_home/bash"
    before_decoy=$(cksum < "$run_home/bash")
    : > "$harness_log"
    output=$( { sed -n '1,/^SCRIPT_SELF=/p' "$tr_sh"; cat "$harness_tail"; } |
        (cd "$run_home" && HARNESS_FIXTURE="$fixtures/valid.sh" HARNESS_DOWNLOAD_LOG="$harness_log" bash 2>&1))
    rc=$?
    [ "$rc" = 1 ] || fail "update_script exited $rc when run from a pipe: $output"
    case "$output" in *"不是本地文件"*) ;; *) fail "no clear message when run from a pipe: $output" ;; esac
    [ "$(cksum < "$run_home/bash")" = "$before_decoy" ] || fail "update_script overwrote ./bash when run from a pipe"
    [ -s "$harness_log" ] && fail "update_script downloaded although it was run from a pipe"
    pass "menu [6] refuses to update when tr.sh was piped into bash"
fi

if [ "$failures" -ne 0 ]; then
    printf '%d assertion(s) failed, %d check(s) skipped\n' "$failures" "$skipped" >&2
    exit 1
fi
if [ "$skipped" -ne 0 ]; then
    echo "all tr.sh update checks passed, $skipped check(s) skipped (see SKIP lines)"
else
    echo "all tr.sh update checks passed"
fi
