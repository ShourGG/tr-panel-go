#!/usr/bin/env bash
# Exercises the trust rules of tr.sh's release download (download_release_binary,
# fetch_release_checksum, try_release_binary_sources, and get_latest_version's record of the
# mirror that answered the release lookup) against fake curl and wget shims that serve canned files.
# Usage: bash tools/test-tr-release-download.sh [path/to/tr.sh]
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

if ! command -v sha256sum >/dev/null 2>&1; then
    skip "sha256sum not installed: download_release_binary refuses to run without it"
    exit 0
fi

# shellcheck source=../tr.sh
source "$tr_sh" </dev/null
set +e
RED='' GREEN='' YELLOW='' BLUE='' NC=''
INSTALL_DIR="$tmp/install"
CHANNEL_FILE="$INSTALL_DIR/update-channel"
# load_update_channel reads /etc/systemd/system/<name>.service: use a unit that cannot exist.
SERVICE_NAME="tr-panel-release-download-test-$$"
# Three proxies and GitHub itself, like tr.sh's own list.
MIRRORS=(
    "mirror0|https://api0.invalid|https://dl0.invalid|https://raw0.invalid"
    "mirror1|https://api1.invalid|https://dl1.invalid|https://raw1.invalid"
    "mirror2|https://api2.invalid|https://dl2.invalid|https://raw2.invalid"
    "GitHub 官方 (直连)|https://api.github.com|https://github.com|https://raw.githubusercontent.com"
)

# ---------------------------------------------------------------------------
# Fixtures: the genuine release and the one a malicious proxy forges for the same
# (made-up) tag, each with a SHA256SUMS that lists its own binary.
fixtures="$tmp/fixtures"
mkdir -p "$fixtures"
TAG=v9.9.9
{ printf 'genuine terraria-panel\n'; seq 1 2000; } > "$fixtures/genuine"
{ printf 'forged terraria-panel\n'; seq 1 2000; } > "$fixtures/forged"
GENUINE_SHA=$(sha256sum "$fixtures/genuine" | awk '{print $1}')
FORGED_SHA=$(sha256sum "$fixtures/forged" | awk '{print $1}')
printf '%s  build-manifest.json\n%s  terraria-panel\n' "$(printf '{}' | sha256sum | awk '{print $1}')" "$GENUINE_SHA" > "$fixtures/genuine.sums"
printf '%s  terraria-panel\n' "$FORGED_SHA" > "$fixtures/forged.sums"
# A well-formed SHA256SUMS whose terraria-panel entry no source's binary matches (a broken or
# malicious mirror copy).
printf '%s  terraria-panel\n' "$(printf 'another build' | sha256sum | awk '{print $1}')" > "$fixtures/wrong.sums"
printf '<!DOCTYPE html>\n<html><body>429 Too Many Requests</body></html>\n' > "$fixtures/ratelimit.html"

GITHUB_SUMS="https://github.com/ShourGG/tr-panel-go/releases/download/$TAG/SHA256SUMS"
GITHUB_PANEL="https://github.com/ShourGG/tr-panel-go/releases/download/$TAG/terraria-panel"
sums_url() { printf 'https://dl%s.invalid/ShourGG/tr-panel-go/releases/download/%s/SHA256SUMS\n' "$1" "$TAG"; }
panel_url() { printf 'https://dl%s.invalid/ShourGG/tr-panel-go/releases/download/%s/terraria-panel\n' "$1" "$TAG"; }

# ---------------------------------------------------------------------------
# Fake web: WEB[url] is the fixture served at url (query string ignored); any other
# url fails like a 404 does with curl -f. Every request is logged as "TOOL TIMEOUT URL".
declare -A WEB
REQUEST_LOG="$tmp/requests.log"
: > "$REQUEST_LOG"

fake_fetch() {
    local url="${1%%\?*}" output="$2" body
    printf '%s %s %s\n' "$3" "$4" "$url" >> "$REQUEST_LOG"
    body="${WEB[$url]:-}"
    [ -n "$body" ] || return 22
    if [ -n "$output" ]; then
        cp "$fixtures/$body" "$output"
    else
        cat "$fixtures/$body"
    fi
}

curl() {
    local output="" max_time="-" url="${!#}"
    while [ "$#" -gt 1 ]; do
        case "$1" in
            -o) output="$2"; shift 2; continue ;;
            --max-time) max_time="$2"; shift 2; continue ;;
        esac
        shift
    done
    fake_fetch "$url" "$output" curl "$max_time"
}

wget() {
    local output="" timeout="-" url="${!#}" arg
    for arg in "$@"; do
        case "$arg" in --timeout=*) timeout="${arg#--timeout=}" ;; esac
    done
    while [ "$#" -gt 1 ]; do
        case "$1" in -O) output="$2"; shift 2; continue ;; esac
        shift
    done
    fake_fetch "$url" "$output" wget "$timeout"
}

# HIDE_CURL=1 makes download_file see no curl, so that it takes its wget branch.
HIDE_CURL=0
command() {
    if [ "$HIDE_CURL" = 1 ] && [ "${1:-}" = -v ] && [ "${2:-}" = curl ]; then
        return 1
    fi
    builtin command "$@"
}

reset_web() {
    WEB=()
    : > "$REQUEST_LOG"
    HIDE_CURL=0
}

# requests URL: how often URL was requested.
requests() {
    grep -c " $1\$" "$REQUEST_LOG"
}

# request_order: the requested URLs, one line each, shortened to "github:ASSET" or "dlN:ASSET".
request_order() {
    sed -E -e 's#^[^ ]+ [^ ]+ ##' \
        -e 's#^https://github\.com/.*/([^/]+)$#github:\1#' \
        -e 's#^https://dl([0-9])\.invalid/.*/([^/]+)$#dl\1:\2#' "$REQUEST_LOG" | tr '\n' ' '
}

out_dir="$tmp/out"
mkdir -p "$out_dir"
OUT="$out_dir/tr-panel.new"

# download LOOKUP_IDX: download_release_binary for TAG after the release lookup was answered
# by mirror LOOKUP_IDX ("" for --version, which looks nothing up). get_latest_version leaves
# MIRROR_IDX at the mirror that answered, so downloads start there.
download() {
    rm -f "$OUT" "$OUT.sha256"
    RELEASE_LOOKUP_MIRROR_IDX="$1"
    MIRROR_IDX="${1:-0}"
    output=$(download_release_binary "$TAG" "$OUT" 2>&1)
    rc=$?
}

assert_installed() {
    local name="$1" want="$2"
    [ "$rc" = 0 ] || fail "$name: download_release_binary returned $rc: $output"
    cmp -s "$fixtures/$want" "$OUT" || fail "$name: the downloaded binary is not the $want one"
    [ -e "$OUT.sha256" ] && fail "$name: left $OUT.sha256 behind"
}

assert_refused() {
    local name="$1"
    [ "$rc" != 0 ] || fail "$name: download_release_binary accepted the download: $output"
    [ -e "$OUT" ] && fail "$name: left $OUT behind"
    [ -e "$OUT.sha256" ] && fail "$name: left $OUT.sha256 behind"
}

# (1) A proxy answered the release lookup with a made-up tag and serves a forged binary with a
# SHA256SUMS that lists it. GitHub and the other mirrors cannot confirm that SHA256SUMS: refused,
# and the proxy is never even asked for its SHA256SUMS.
reset_web
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
download 0
assert_refused "forged release from the lookup proxy"
[ "$(requests "$(sums_url 0)")" = 0 ] || fail "the proxy that answered the release lookup was asked for SHA256SUMS: $(request_order)"
[ "$(requests "$(panel_url 0)")" = 0 ] || fail "a binary was downloaded without a SHA256SUMS: $(request_order)"
[ "$(request_order)" = "github:SHA256SUMS dl1:SHA256SUMS dl2:SHA256SUMS " ] ||
    fail "SHA256SUMS requests '$(request_order)', want GitHub, then the other mirrors"
case "$output" in *"跳过 mirror0"*"无法从 GitHub 或其他镜像获取"*) ;; *) fail "no clear message for a refused release: $output" ;; esac
pass "a forged release that only the lookup proxy vouches for is refused without asking it for SHA256SUMS"

# (1b) A mirror entry on the lookup proxy's host is passed over too, whatever its path.
saved_mirrors=("${MIRRORS[@]}")
MIRRORS[2]="mirror2-on-proxy-host|https://api2.invalid|https://API0.invalid:8443/dl|https://raw2.invalid"
same_host_sums="https://API0.invalid:8443/dl/ShourGG/tr-panel-go/releases/download/$TAG/SHA256SUMS"
reset_web
WEB[$same_host_sums]=forged.sums
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
download 0
assert_refused "forged release, a mirror on the lookup proxy's host"
[ "$(requests "$same_host_sums")" = 0 ] || fail "a mirror on the lookup proxy's host was asked for SHA256SUMS: $(cat "$REQUEST_LOG")"
[ "$(requests "$(sums_url 1)")" = 1 ] || fail "mirror 1 was not asked for SHA256SUMS: $(cat "$REQUEST_LOG")"
case "$output" in *"跳过 mirror2-on-proxy-host"*) ;; *) fail "no message for the skipped mirror on the proxy's host: $output" ;; esac
MIRRORS=("${saved_mirrors[@]}")
pass "a mirror on the lookup proxy's host is not asked for SHA256SUMS either"

# (2) SHA256SUMS straight from GitHub (short timeout, no mirror in front): the lookup proxy's
# forged binary is refused, the genuine one from the next mirror is installed.
reset_web
WEB[$GITHUB_SUMS]=genuine.sums
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
WEB[$(panel_url 1)]=genuine
download 0
assert_installed "forged binary from the lookup proxy" genuine
[ "$(request_order)" = "github:SHA256SUMS dl0:terraria-panel dl1:terraria-panel " ] ||
    fail "requests '$(request_order)', want GitHub's SHA256SUMS, then the binaries of mirror 0 and 1"
grep -qx "curl $CHECKSUM_DIRECT_TIMEOUT $GITHUB_SUMS" "$REQUEST_LOG" ||
    fail "GitHub's SHA256SUMS was not fetched with the short timeout $CHECKSUM_DIRECT_TIMEOUT: $(cat "$REQUEST_LOG")"
grep -qx "curl $DOWNLOAD_TIMEOUT $(panel_url 1)" "$REQUEST_LOG" ||
    fail "the binary was not fetched with the download timeout $DOWNLOAD_TIMEOUT: $(cat "$REQUEST_LOG")"
[ "$CHECKSUM_DIRECT_TIMEOUT" -le 20 ] || fail "CHECKSUM_DIRECT_TIMEOUT is $CHECKSUM_DIRECT_TIMEOUT, want a short timeout"
case "$output" in *"SHA-256 不一致"*"直接来自 GitHub"*) ;; *) fail "no clear messages for the refused and the verified binary: $output" ;; esac
case "$output" in *"注意"*) fail "a binary verified against GitHub's SHA256SUMS was reported as a mirror copy: $output" ;; esac
pass "SHA256SUMS comes from GitHub first and a forged binary from the lookup proxy is refused"

# (3) The binary may come from any source, the lookup proxy included, as long as it matches.
reset_web
WEB[$GITHUB_SUMS]=genuine.sums
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=genuine
download 0
assert_installed "genuine binary relayed by the lookup proxy" genuine
[ "$(request_order)" = "github:SHA256SUMS dl0:terraria-panel " ] || fail "requests '$(request_order)'"
pass "a genuine binary relayed by the lookup proxy is installed"

# (4) Nothing but the forged binary: refused.
reset_web
WEB[$GITHUB_SUMS]=genuine.sums
WEB[$(panel_url 0)]=forged
download 0
assert_refused "only a forged binary"
[ "$(request_order)" = "github:SHA256SUMS dl0:terraria-panel dl1:terraria-panel dl2:terraria-panel github:terraria-panel " ] ||
    fail "requests '$(request_order)', want every source tried for the binary"
case "$output" in *"所有下载源均无法通过"*) ;; *) fail "no clear message when no binary matches: $output" ;; esac
pass "a forged binary is refused when no source has the genuine one"

# (5) GitHub unreachable: SHA256SUMS from the first other mirror whose copy lists the binary
# (an error page does not), never from the lookup proxy; the output says it was a mirror copy.
reset_web
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
WEB[$(sums_url 1)]=ratelimit.html
WEB[$(sums_url 2)]=genuine.sums
WEB[$(panel_url 2)]=genuine
download 0
assert_installed "GitHub unreachable" genuine
[ "$(request_order)" = "github:SHA256SUMS dl1:SHA256SUMS dl2:SHA256SUMS dl0:terraria-panel dl1:terraria-panel dl2:terraria-panel " ] ||
    fail "requests '$(request_order)'"
case "$output" in
    *"注意"*"镜像 mirror2 提供的副本"*"只能确认下载完整"*"不能确认文件来自 GitHub 官方发布"*) ;;
    *) fail "the output does not say that only a mirror copy of SHA256SUMS was checked: $output" ;;
esac
pass "without GitHub, SHA256SUMS comes from another mirror and the output says it is a mirror copy"

# (5b) GitHub unreachable and the first eligible mirror serves a well-formed SHA256SUMS that no
# binary matches: that mirror alone must not block the install. The next mirror's SHA256SUMS is
# checked, the lookup proxy is still never asked, and only a source whose binary matched the new
# SHA256SUMS is downloaded again (the others are known to differ or to fail).
reset_web
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=genuine
WEB[$(sums_url 1)]=wrong.sums
WEB[$(sums_url 2)]=genuine.sums
WEB[$(panel_url 2)]=genuine
WEB[$GITHUB_PANEL]=genuine
download 0
assert_installed "a mirror with a wrong SHA256SUMS before a good one" genuine
[ "$(request_order)" = "github:SHA256SUMS dl1:SHA256SUMS dl0:terraria-panel dl1:terraria-panel dl2:terraria-panel github:terraria-panel dl2:SHA256SUMS dl0:terraria-panel " ] ||
    fail "requests '$(request_order)', want mirror 2's SHA256SUMS after mirror 1's matched no binary"
[ "$(requests "$(sums_url 0)")" = 0 ] || fail "the lookup proxy was asked for SHA256SUMS: $(request_order)"
case "$output" in
    *"没有下载源的二进制与镜像 mirror1 提供的 SHA256SUMS 一致"*"注意"*"镜像 mirror2 提供的副本"*) ;;
    *) fail "no clear messages for a mirror SHA256SUMS that matched no binary: $output" ;;
esac
pass "a mirror's SHA256SUMS that matches no binary is not final: the next mirror's is checked"

# (5c) Every eligible mirror's SHA256SUMS matches no binary: refused, and a binary already known to
# differ (or a source known to fail) is not downloaded again for the next SHA256SUMS; a SHA256SUMS
# identical to one already checked is not checked again.
for second in forged.sums wrong.sums; do
    reset_web
    WEB[$(panel_url 0)]=genuine
    WEB[$(sums_url 1)]=wrong.sums
    WEB[$(sums_url 2)]=$second
    WEB[$(panel_url 2)]=genuine
    download 0
    assert_refused "no mirror SHA256SUMS matches a binary ($second)"
    [ "$(request_order)" = "github:SHA256SUMS dl1:SHA256SUMS dl0:terraria-panel dl1:terraria-panel dl2:terraria-panel github:terraria-panel dl2:SHA256SUMS " ] ||
        fail "requests '$(request_order)' ($second), want every binary downloaded once"
    case "$output" in *"所有下载源均无法通过"*) ;; *) fail "no clear message when no SHA256SUMS matches ($second): $output" ;; esac
done
case "$output" in *"与已核对过的一份相同"*) ;; *) fail "no message for a SHA256SUMS identical to one already checked: $output" ;; esac
pass "binaries are not downloaded again for a later SHA256SUMS they are known not to match"

# (5d) GitHub's own SHA256SUMS is final: when no binary matches it, no mirror is asked for another one.
reset_web
WEB[$GITHUB_SUMS]=wrong.sums
WEB[$(sums_url 1)]=genuine.sums
WEB[$(panel_url 0)]=genuine
WEB[$(panel_url 1)]=genuine
WEB[$(panel_url 2)]=genuine
WEB[$GITHUB_PANEL]=genuine
download 0
assert_refused "GitHub's SHA256SUMS matches no binary"
[ "$(request_order)" = "github:SHA256SUMS dl0:terraria-panel dl1:terraria-panel dl2:terraria-panel github:terraria-panel " ] ||
    fail "requests '$(request_order)', want no mirror SHA256SUMS after GitHub's"
pass "GitHub's own SHA256SUMS is final"

# (6) --version looked nothing up: every mirror may supply SHA256SUMS once GitHub fails.
reset_web
WEB[$(sums_url 0)]=genuine.sums
WEB[$(panel_url 0)]=genuine
download ""
assert_installed "--version without GitHub" genuine
[ "$(request_order)" = "github:SHA256SUMS dl0:SHA256SUMS dl0:terraria-panel " ] || fail "requests '$(request_order)'"
pass "with --version (no lookup) the selected mirror may supply SHA256SUMS after GitHub"

# (7) The lookup came from api.github.com itself: no mirror is passed over, and GitHub's own
# SHA256SUMS is not asked for twice.
reset_web
WEB[$(sums_url 0)]=genuine.sums
WEB[$(panel_url 0)]=genuine
download 3
assert_installed "lookup from api.github.com" genuine
[ "$(request_order)" = "github:SHA256SUMS dl0:SHA256SUMS github:terraria-panel dl0:terraria-panel " ] || fail "requests '$(request_order)'"
pass "a lookup answered by api.github.com passes no mirror over"

# (8) The same rules with wget instead of curl.
reset_web
HIDE_CURL=1
WEB[$GITHUB_SUMS]=genuine.sums
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
WEB[$(panel_url 1)]=genuine
download 0
assert_installed "wget" genuine
[ "$(request_order)" = "github:SHA256SUMS dl0:terraria-panel dl1:terraria-panel " ] || fail "wget: requests '$(request_order)'"
grep -qx "wget $CHECKSUM_DIRECT_TIMEOUT $GITHUB_SUMS" "$REQUEST_LOG" ||
    fail "wget: GitHub's SHA256SUMS was not fetched with the short timeout: $(cat "$REQUEST_LOG")"
grep -q '^curl ' "$REQUEST_LOG" && fail "wget: curl was used although it is hidden"
reset_web
HIDE_CURL=1
WEB[$(sums_url 0)]=forged.sums
WEB[$(panel_url 0)]=forged
download 0
assert_refused "wget: forged release from the lookup proxy"
[ "$(requests "$(sums_url 0)")" = 0 ] || fail "wget: the lookup proxy was asked for SHA256SUMS"
pass "download_file's wget branch follows the same rules"

# (9) get_latest_version records which mirror answered the lookup (here mirror 1, after mirror 0
# failed), and download_release_binary then never takes SHA256SUMS from it.
latest_json='{"url":"x","tag_name":"v9.9.9","draft":false,"prerelease":false,"assets":[]}'
printf '%s' "$latest_json" > "$fixtures/latest.json"
reset_web
WEB[https://api1.invalid/repos/ShourGG/tr-panel-go/releases/latest]=latest.json
WEB[$(sums_url 1)]=forged.sums
WEB[$(panel_url 1)]=forged
CHANNEL_OVERRIDE=""
VERSION_OVERRIDE=""
MIRROR_IDX=0
get_latest_version
lookup_rc=$?
[ "$lookup_rc" = 0 ] && [ "$VERSION" = "$TAG" ] || fail "get_latest_version returned $lookup_rc with '$VERSION', want $TAG"
[ "$RELEASE_LOOKUP_MIRROR_IDX" = 1 ] || fail "RELEASE_LOOKUP_MIRROR_IDX is '$RELEASE_LOOKUP_MIRROR_IDX', want 1 (the mirror that answered)"
[ "$MIRROR_IDX" = 1 ] || fail "MIRROR_IDX is '$MIRROR_IDX', want the mirror that answered"
rm -f "$OUT" "$OUT.sha256"
output=$(download_release_binary "$VERSION" "$OUT" 2>&1)
rc=$?
assert_refused "forged release announced through get_latest_version"
[ "$(requests "$(sums_url 1)")" = 0 ] || fail "the mirror that answered get_latest_version was asked for SHA256SUMS: $(request_order)"
VERSION_OVERRIDE="$TAG"
get_latest_version
[ -z "$RELEASE_LOOKUP_MIRROR_IDX" ] || fail "--version left RELEASE_LOOKUP_MIRROR_IDX at '$RELEASE_LOOKUP_MIRROR_IDX'"
VERSION_OVERRIDE=""
pass "get_latest_version records the mirror that answered and download_release_binary skips it for SHA256SUMS"

# (10) An invalid tag is refused before anything is downloaded.
reset_web
WEB[$GITHUB_SUMS]=genuine.sums
for bad in "v9.9.9/../../../attacker" "9.9.9" "v9.9.9?x=1" ""; do
    rm -f "$OUT"
    output=$(download_release_binary "$bad" "$OUT" 2>&1)
    rc=$?
    [ "$rc" != 0 ] || fail "download_release_binary accepted tag '$bad'"
done
[ -s "$REQUEST_LOG" ] && fail "invalid tags led to requests: $(cat "$REQUEST_LOG")"
pass "an invalid tag is refused before any request"

# (11) url_host, which decides whether a mirror shares the lookup proxy's host.
for pair in "https://gh-proxy.org/https://api.github.com gh-proxy.org" \
    "https://CORS.isteed.cc:443/https://github.com cors.isteed.cc" \
    "https://api.github.com api.github.com" \
    "http://user@gh.noki.icu:8080/x gh.noki.icu"; do
    set -- $pair
    [ "$(url_host "$1")" = "$2" ] || fail "url_host '$1' = '$(url_host "$1")', want '$2'"
done
pass "url_host extracts the host of a mirror prefix"

if [ "$failures" -ne 0 ]; then
    printf '%d assertion(s) failed, %d check(s) skipped\n' "$failures" "$skipped" >&2
    exit 1
fi
if [ "$skipped" -ne 0 ]; then
    echo "all tr.sh release download checks passed, $skipped check(s) skipped (see SKIP lines)"
else
    echo "all tr.sh release download checks passed"
fi
