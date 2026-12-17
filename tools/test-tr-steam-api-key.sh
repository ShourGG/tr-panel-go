#!/usr/bin/env bash
# Exercises the tr.sh Steam Web API key helpers against a temporary directory.
# Usage: bash tools/test-tr-steam-api-key.sh [path/to/tr.sh]
# Uses only fake keys; never touches /opt, /etc or a real systemd.
set -u

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tr_sh="${1:-$script_dir/../tr.sh}"
# FAKE_A is the documented fake key and the only key-shaped value here; menu input
# is validated, so it is the one typed into the menu. Migration and .env writes do
# not validate the format, so the other values are deliberately not key-shaped.
FAKE_A=0123456789ABCDEF0123456789ABCDEF
FAKE_A_LOWER=$(printf '%s' "$FAKE_A" | tr 'A-F' 'a-f')
FAKE_B=fake-steam-key-b
FAKE_C=fake-steam-key-c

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

# (1) Sourcing must only define functions: no menu, no install flow.
source_output=$(bash -c 'source "$1" </dev/null; declare -F configure_steam_api_key write_env_steam_api_key migrate_service_steam_api_key >/dev/null && echo DEFINED' _ "$tr_sh" 2>&1)
if [ "$source_output" = "DEFINED" ]; then
    pass "sourcing tr.sh defines the helpers without running the menu"
else
    fail "sourcing tr.sh printed unexpected output: $source_output"
fi

# shellcheck source=../tr.sh
source "$tr_sh" </dev/null
set +e
RED='' GREEN='' YELLOW='' BLUE='' NC=''
INSTALL_DIR="$tmp/install"
CHANNEL_FILE="$INSTALL_DIR/update-channel"
SERVICE_NAME="tr-panel"
UNIT="$tmp/tr-panel.service"
SYSTEMCTL_LOG="$tmp/systemctl.log"
HEALTH_RESULT=0
# Optional space-separated exit codes consumed one per health check (then HEALTH_RESULT).
HEALTH_SEQUENCE=""
check_root() { :; }
service_unit_file() { printf '%s' "$UNIT"; }
# The fake panel service: MainPID 0 means it is not running. Its cgroup lives
# under a temporary cgroup root (see fake_panel_cgroup).
FAKE_MAIN_PID=0
FAKE_CONTROL_GROUP=/system.slice/tr-panel.service
PANEL_CGROUP_FS_ROOT="$tmp/cgroup"
systemctl() {
    printf '%s\n' "$*" >> "$SYSTEMCTL_LOG"
    case "$1 ${3:-}" in
        "show MainPID") printf '%s\n' "$FAKE_MAIN_PID" ;;
        "show ControlGroup") printf '%s\n' "$FAKE_CONTROL_GROUP" ;;
        show\ *) printf '\n' ;;
    esac
    return 0
}
wait_for_service_health() {
    local next
    printf 'health %s %s\n' "$1" "${2:-}" >> "$SYSTEMCTL_LOG"
    if [ -n "$HEALTH_SEQUENCE" ]; then
        next=${HEALTH_SEQUENCE%% *}
        HEALTH_SEQUENCE=${HEALTH_SEQUENCE#"$next"}
        HEALTH_SEQUENCE=${HEALTH_SEQUENCE# }
        return "$next"
    fi
    return "$HEALTH_RESULT"
}
# Like systemd: every Environment= assignment left in the unit reaches the restarted process.
panel_process_has_external_steam_api_key() { grep -q 'STEAM_API_KEY=' "$UNIT" 2>/dev/null; }
ENV_FILE="$INSTALL_DIR/.env"

reset_sandbox() {
    rm -rf "$INSTALL_DIR" "$UNIT" "$SYSTEMCTL_LOG" "$PANEL_CGROUP_FS_ROOT"
    mkdir -p "$INSTALL_DIR"
    : > "$SYSTEMCTL_LOG"
    HEALTH_RESULT=0
    HEALTH_SEQUENCE=""
    FAKE_MAIN_PID=0
    FAKE_CONTROL_GROUP=/system.slice/tr-panel.service
}

# Starts the fake panel (MainPID 4242) with COUNT other processes in its cgroup,
# laid out like cgroup v2, a hybrid hierarchy or cgroup v1.
fake_panel_cgroup() {
    local layout="$1" count="$2" dir i
    FAKE_MAIN_PID=4242
    case "$layout" in
        v2) dir="$PANEL_CGROUP_FS_ROOT$FAKE_CONTROL_GROUP" ;;
        hybrid) dir="$PANEL_CGROUP_FS_ROOT/unified$FAKE_CONTROL_GROUP" ;;
        v1) dir="$PANEL_CGROUP_FS_ROOT/systemd$FAKE_CONTROL_GROUP" ;;
    esac
    mkdir -p "$dir"
    {
        printf '%s\n' "$FAKE_MAIN_PID"
        for ((i = 1; i <= count; i++)); do
            printf '%s\n' $((5000 + i))
        done
    } > "$dir/cgroup.procs"
}

# Hint printed by a fresh install when no key is configured.
OPTIONAL_KEY_HINT='在线搜索需要你自己的 Steam Web API Key（可选）'

count_key_lines() {
    grep -Ec '^[[:space:]]*(export[[:space:]]+)?STEAM_API_KEY[[:space:]]*=' "$1" 2>/dev/null || true
}

file_mode() {
    stat -c %a "$1" 2>/dev/null
}

is_posix_fs() {
    case "$(uname -s)" in
        MINGW*|MSYS*|CYGWIN*) return 1 ;;
    esac
    return 0
}

# Equivalent spellings of one STEAM_API_KEY assignment: systemd allows blanks around
# the first "=" and removes quotes inside a word, so all of these set the same value.
single_key_unit_lines=(
    "Environment=\"STEAM_API_KEY=$FAKE_B\""
    "Environment='STEAM_API_KEY=$FAKE_B'"
    "Environment=STEAM_API_KEY=$FAKE_B"
    "Environment=STEAM_API_KEY=\"$FAKE_B\""
    "Environment=STEAM_API_KEY='$FAKE_B'"
    "Environment = \"STEAM_API_KEY=$FAKE_B\""
    "  Environment=STEAM_API_KEY=$FAKE_B  "
)

write_unit() {
    cat > "$UNIT" <<EOF
[Service]
WorkingDirectory=$INSTALL_DIR
Environment="PORT=8800"
Environment="JWT_SECRET=jwt-fixture-secret"
$1
Environment="UPDATE_CHANNEL=stable"
EOF
}

# (2) Key format validation.
for key in "$FAKE_A" "$FAKE_A_LOWER"; do
    validate_steam_api_key "$key" || fail "valid key rejected: $key"
done
for key in "" "short" "$FAKE_B""${FAKE_A}0" "0123456789ABCDEF0123456789ABCDEG" "$FAKE_A " "0123456789ABCDEF 123456789ABCDEF"; do
    validate_steam_api_key "$key" && fail "invalid key accepted: '$key'"
done
pass "validate_steam_api_key accepts 32 hex characters only"

# (3) Writing replaces every existing key line and keeps the rest.
reset_sandbox
printf 'PORT=8800\n# comment\nSTEAM_API_KEY=old\n  export STEAM_API_KEY = older\nOTHER=value\n' > "$ENV_FILE"
write_env_steam_api_key "$ENV_FILE" "$FAKE_A" || fail "write_env_steam_api_key returned non-zero"
[ "$(count_key_lines "$ENV_FILE")" = 1 ] || fail "expected exactly one key line after set"
grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "new key line missing"
for line in 'PORT=8800' '# comment' 'OTHER=value'; do
    grep -qxF "$line" "$ENV_FILE" || fail "unrelated line lost: $line"
done
write_env_steam_api_key "$ENV_FILE" "$FAKE_B"
[ "$(count_key_lines "$ENV_FILE")" = 1 ] && grep -qx "STEAM_API_KEY=$FAKE_B" "$ENV_FILE" || fail "replacing the key failed"
before=$(cksum < "$ENV_FILE")
write_env_steam_api_key "$ENV_FILE" "$FAKE_B"
[ "$(cksum < "$ENV_FILE")" = "$before" ] || fail "writing the same key twice changed the file"
if is_posix_fs; then
    [ "$(file_mode "$ENV_FILE")" = 600 ] || fail ".env mode is $(file_mode "$ENV_FILE"), want 600"
fi
ls -A "$INSTALL_DIR" | grep -q '^\.env\.' && fail "temporary .env file left behind"
nested="$tmp/fresh/dir/.env"
write_env_steam_api_key "$nested" "$FAKE_A" && grep -qx "STEAM_API_KEY=$FAKE_A" "$nested" || fail "missing file and directory were not created"
write_env_steam_api_key "$ENV_FILE" "$FAKE_A bad" && fail "a key containing whitespace was written"
pass "write_env_steam_api_key replaces the key idempotently and keeps other lines"

# (3a) Under a UTF-8 locale GNU grep treats a file with non-UTF-8 bytes (a GBK comment) or a
#      NUL byte as binary and drops lines while still exiting 0. godotenv reads raw bytes, so
#      every other line must survive byte for byte. Uses its own file: (4) continues with $ENV_FILE.
locale_env="$tmp/locale/.env"
mkdir -p "$tmp/locale"
for locale in C.UTF-8 en_US.UTF-8; do
    printf 'PORT=8800\n# \xd6\xd0\xce\xc4 GBK comment\nR2_BUCKET=bucket\nSTEAM_API_KEY=old\nNUL_LINE=a\0b\nOTHER=value\n' > "$locale_env"
    printf 'PORT=8800\n# \xd6\xd0\xce\xc4 GBK comment\nR2_BUCKET=bucket\nNUL_LINE=a\0b\nOTHER=value\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$tmp/expected.env"
    LC_ALL=$locale write_env_steam_api_key "$locale_env" "$FAKE_A" || fail "$locale: write_env_steam_api_key returned non-zero for a non-UTF-8 .env"
    cmp -s "$locale_env" "$tmp/expected.env" || fail "$locale: a non-UTF-8 or NUL line was changed or dropped"
    LC_ALL=$locale env_file_has_steam_api_key "$locale_env" || fail "$locale: the key in a non-UTF-8 .env was not detected"
    LC_ALL=$locale write_env_steam_api_key "$locale_env" "" || fail "$locale: clearing a non-UTF-8 .env returned non-zero"
    printf 'PORT=8800\n# \xd6\xd0\xce\xc4 GBK comment\nR2_BUCKET=bucket\nNUL_LINE=a\0b\nOTHER=value\n' > "$tmp/expected.env"
    cmp -s "$locale_env" "$tmp/expected.env" || fail "$locale: clearing changed or dropped a non-UTF-8 or NUL line"
done
pass "write_env_steam_api_key keeps non-UTF-8 and NUL lines under a UTF-8 locale"

# (4) Clearing removes every key line; empty values do not count as configured.
write_env_steam_api_key "$ENV_FILE" ""
[ "$(count_key_lines "$ENV_FILE")" = 0 ] || fail "key lines remain after clear"
grep -qx 'OTHER=value' "$ENV_FILE" || fail "clear removed unrelated lines"
env_file_has_steam_api_key "$ENV_FILE" && fail "cleared file still reported as configured"
printf 'STEAM_API_KEY=""\n' > "$ENV_FILE"
env_file_has_steam_api_key "$ENV_FILE" && fail "quoted empty value reported as configured"
printf 'STEAM_API_KEY=\n' > "$ENV_FILE"
env_file_has_steam_api_key "$ENV_FILE" && fail "empty value reported as configured"
printf 'export STEAM_API_KEY="%s"\n' "$FAKE_A" > "$ENV_FILE"
env_file_has_steam_api_key "$ENV_FILE" || fail "quoted export form not reported as configured"
write_env_steam_api_key "$tmp/never-created/.env" "" || fail "clearing a missing file failed"
[ -e "$tmp/never-created" ] && fail "clearing a missing file created it"
pass "clearing removes the key and empty values are not configured"

# (5) Migration from a unit into .env: unit value wins, unit line removed.
for unit_line in "${single_key_unit_lines[@]}"; do
    reset_sandbox
    printf 'PORT=8800\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
    write_unit "$unit_line"
    output=$(migrate_service_steam_api_key "$UNIT" "$ENV_FILE" 2>&1) || fail "migration returned non-zero for: $unit_line"
    [ -z "$output" ] || fail "migration warned about a recognised line: $unit_line"
    grep -qx "STEAM_API_KEY=$FAKE_B" "$ENV_FILE" && [ "$(count_key_lines "$ENV_FILE")" = 1 ] || fail "unit key not migrated: $unit_line"
    grep -q 'STEAM_API_KEY' "$UNIT" && fail "unit still contains the key: $unit_line"
    grep -qx 'Environment="PORT=8800"' "$UNIT" && grep -qx 'Environment="JWT_SECRET=jwt-fixture-secret"' "$UNIT" || fail "migration damaged other unit lines"
done
reset_sandbox
printf 'PORT=8800\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
write_unit ''
before_env=$(cksum < "$ENV_FILE")
before_unit=$(cksum < "$UNIT")
migrate_service_steam_api_key "$UNIT" "$ENV_FILE" || fail "migration without unit key returned non-zero"
[ "$(cksum < "$ENV_FILE")" = "$before_env" ] && [ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "migration without unit key changed files"
migrate_service_steam_api_key "$tmp/missing.service" "$ENV_FILE" || fail "migration with a missing unit returned non-zero"
# The unit is rewritten right after the migration, so a key that shares an Environment= line
# with other variables is migrated too, in any quoting; the line itself is left to the rewrite.
for unit_line in "Environment=\"OTHER=1\" \"STEAM_API_KEY=$FAKE_C\"" \
    "Environment=\"TZ=Asia/Shanghai\" STEAM_API_KEY=$FAKE_C" \
    "Environment=OTHER=1 'STEAM_API_KEY=$FAKE_C'" \
    "Environment = OTHER=1 STEAM_API_KEY=\"$FAKE_C\""; do
    printf 'PORT=8800\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
    write_unit "$unit_line"
    before_unit=$(cksum < "$UNIT")
    output=$(migrate_service_steam_api_key "$UNIT" "$ENV_FILE" 2>&1) || fail "multi-variable unit key made migration fail: $unit_line"
    [ -z "$output" ] || fail "migration warned about a readable multi-variable line: $unit_line"
    grep -qx "STEAM_API_KEY=$FAKE_C" "$ENV_FILE" && [ "$(count_key_lines "$ENV_FILE")" = 1 ] || fail "multi-variable unit key not migrated: $unit_line"
    grep -qx 'PORT=8800' "$ENV_FILE" || fail "multi-variable migration dropped an .env line: $unit_line"
    [ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "multi-variable unit line was modified: $unit_line"
done
# Words systemd does not set STEAM_API_KEY from are not migrated: part of another quoted value,
# glued to a closing quote, or a line with unbalanced quotes (systemd ignores it). Warn without the value.
for unit_line in "Environment=\"OTHER=1 STEAM_API_KEY=$FAKE_C\"" \
    "Environment=\"OTHER=1\"STEAM_API_KEY=$FAKE_C" \
    "Environment=\"OTHER=1\" \"STEAM_API_KEY=$FAKE_C"; do
    printf 'PORT=8800\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
    before_env=$(cksum < "$ENV_FILE")
    write_unit "$unit_line"
    before_unit=$(cksum < "$UNIT")
    output=$(migrate_service_steam_api_key "$UNIT" "$ENV_FILE" 2>&1) || fail "unreadable unit key made migration fail: $unit_line"
    case "$output" in *"无法自动迁移"*"$INSTALL_DIR/rollback/"*"[14]"*) ;; *) fail "unreadable unit key was not reported with the backup location: $unit_line" ;; esac
    case "$output" in *"$FAKE_C"*) fail "warning printed the unit key: $unit_line" ;; esac
    [ "$(cksum < "$ENV_FILE")" = "$before_env" ] || fail "unreadable unit key changed .env: $unit_line"
    [ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "unreadable unit key line was modified: $unit_line"
done
# Single- and multi-variable lines together: the later assignment wins, as in systemd. Only
# the single-variable line is removed; the multi-variable line is left to the rewrite.
write_unit "Environment=\"STEAM_API_KEY=$FAKE_B\"
Environment=\"OTHER=1\" \"STEAM_API_KEY=$FAKE_C\""
output=$(migrate_service_steam_api_key "$UNIT" "$ENV_FILE" 2>&1) || fail "mixed unit key lines made migration fail"
[ -z "$output" ] || fail "mixed unit key lines produced a warning"
grep -qx "STEAM_API_KEY=$FAKE_C" "$ENV_FILE" || fail "the later multi-variable assignment did not win"
grep -qxF "Environment=\"OTHER=1\" \"STEAM_API_KEY=$FAKE_C\"" "$UNIT" || fail "multi-variable line was removed during migration"
grep -qxF "Environment=\"STEAM_API_KEY=$FAKE_B\"" "$UNIT" && fail "migrated single-variable line was kept"
write_unit "Environment=\"OTHER=1\" \"STEAM_API_KEY=$FAKE_C\"
Environment=\"STEAM_API_KEY=$FAKE_B\""
migrate_service_steam_api_key "$UNIT" "$ENV_FILE" || fail "mixed unit key lines (single last) made migration fail"
grep -qx "STEAM_API_KEY=$FAKE_B" "$ENV_FILE" || fail "the later single-variable assignment did not win"
pass "migrate_service_steam_api_key moves a unit key into .env"

# (5a) Only lines that set STEAM_API_KEY alone are removed; other variables on a shared line survive.
reset_sandbox
cat > "$UNIT" <<EOF
[Service]
Environment="PORT=8800"
Environment="STEAM_API_KEY=$FAKE_A"
Environment=STEAM_API_KEY=
Environment=STEAM_API_KEY="$FAKE_A"
Environment = 'STEAM_API_KEY='
Environment="STEAM_API_KEY=$FAKE_B" "TZ=Asia/Shanghai"
Environment="TZ=Asia/Shanghai" STEAM_API_KEY=$FAKE_C
EOF
service_unit_has_unmanaged_steam_api_key "$UNIT" || fail "multi-variable key lines were not detected"
remove_service_unit_steam_api_key "$UNIT" || fail "remove_service_unit_steam_api_key returned non-zero"
expected_unit=$(printf '[Service]\nEnvironment="PORT=8800"\nEnvironment="STEAM_API_KEY=%s" "TZ=Asia/Shanghai"\nEnvironment="TZ=Asia/Shanghai" STEAM_API_KEY=%s' "$FAKE_B" "$FAKE_C")
[ "$(cat "$UNIT")" = "$expected_unit" ] || fail "remove deleted the wrong unit lines: $(cat "$UNIT")"
for unit_line in "${single_key_unit_lines[@]}"; do
    write_unit "$unit_line"
    service_unit_has_unmanaged_steam_api_key "$UNIT" && fail "a single-variable key line was reported as unmanaged: $unit_line"
done
# systemd rejects a line with unbalanced quotes, so it must not be migrated as a key.
write_unit "Environment=\"STEAM_API_KEY=$FAKE_B'"
service_unit_has_unmanaged_steam_api_key "$UNIT" || fail "a key line with mismatched quotes was not reported"
[ -z "$(service_unit_steam_api_key "$UNIT")" ] || fail "a key line with mismatched quotes was parsed as a key"
write_unit "Environment=OLD_STEAM_API_KEY=$FAKE_B"
service_unit_has_unmanaged_steam_api_key "$UNIT" && fail "another variable ending in STEAM_API_KEY was reported"
write_unit '# Environment="OTHER=1" "STEAM_API_KEY=x"'
service_unit_has_unmanaged_steam_api_key "$UNIT" && fail "a commented-out line was reported as unmanaged"
service_unit_has_unmanaged_steam_api_key "$tmp/missing.service" && fail "a missing unit was reported as unmanaged"
pass "remove_service_unit_steam_api_key only removes single-variable key lines"

# (5b) A failed .env write must keep the key in the unit (no silent loss).
reset_sandbox
write_unit "Environment=\"STEAM_API_KEY=$FAKE_C\""
blocked_env="$tmp/blocked/.env"
mkdir -p "$tmp/blocked"
mktemp() { return 1; }
migrate_service_steam_api_key "$UNIT" "$blocked_env" && fail "migration reported success although .env could not be written"
unset -f mktemp
grep -q "STEAM_API_KEY=$FAKE_C" "$UNIT" || fail "failed migration removed the key from the unit"
pass "a failed migration leaves the unit key in place"

# (6) Menu [1]: stores the key, never echoes it, restarts and health-checks.
reset_sandbox
write_unit "Environment=\"STEAM_API_KEY=$FAKE_C\""
output=$(printf '1\n%s\n' "$FAKE_A" | configure_steam_api_key 2>&1)
rc=$?
[ "$rc" = 0 ] || fail "set flow returned $rc: $output"
grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "set flow did not store the key"
case "$output" in *"$FAKE_A"*|*"$FAKE_C"*) fail "set flow echoed a key" ;; esac
grep -q 'STEAM_API_KEY' "$UNIT" && fail "set flow left the overriding key in the unit"
grep -qx 'daemon-reload' "$SYSTEMCTL_LOG" && grep -qx 'restart tr-panel' "$SYSTEMCTL_LOG" || fail "set flow did not reload and restart"
grep -qx 'health 20 8800' "$SYSTEMCTL_LOG" || fail "set flow did not health-check the unit port"
case "$output" in *"新配置已生效"*) ;; *) fail "set flow did not report success" ;; esac
case "$output" in *"注意: 面板当前有"*|*"无法确认面板"*) fail "set flow asked about rooms although the panel was not running" ;; esac
# The intro presents the key as optional and names the limited-account requirement.
case "$output" in *"密钥是可选的"*"按工坊 ID 安装"*) ;; *) fail "menu intro does not say the key is optional" ;; esac
case "$output" in *"受限账号"*"5 美元"*) ;; *) fail "menu intro does not mention the limited-account requirement" ;; esac
if is_posix_fs; then
    [ "$(file_mode "$ENV_FILE")" = 600 ] || fail "menu-written .env mode is $(file_mode "$ENV_FILE")"
fi
pass "menu [1] stores the key without echoing it and restarts the panel"

# (6b) A key on a unit line that also sets other variables: reported, never edited.
reset_sandbox
write_unit "Environment=\"STEAM_API_KEY=$FAKE_C\" \"TZ=Asia/Shanghai\""
before_unit=$(cksum < "$UNIT")
output=$(printf '1\n%s\n' "$FAKE_A" | configure_steam_api_key 2>&1)
rc=$?
[ "$rc" = 0 ] || fail "set flow with a multi-variable unit line returned $rc"
[ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "set flow modified a unit line that also sets other variables"
grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "set flow with a multi-variable unit line did not store the key"
case "$output" in *"当前状态: 未配置"*) fail "status claimed no key although the unit sets one" ;; esac
case "$output" in *"手动从该行删除 STEAM_API_KEY"*) ;; *) fail "no manual-edit notice for the multi-variable unit line" ;; esac
case "$output" in *"$FAKE_A"*|*"$FAKE_C"*) fail "set flow with a multi-variable unit line echoed a key" ;; esac
case "$output" in *"仍有 STEAM_API_KEY"*) ;; *) fail "no warning that the unit still overrides .env" ;; esac
case "$output" in *"新配置已生效"*) fail "reported success although the unit still overrides .env" ;; esac
write_env_steam_api_key "$ENV_FILE" ""
: > "$SYSTEMCTL_LOG"
output=$(printf '2\n' | configure_steam_api_key 2>&1)
[ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "clear flow modified a unit line that also sets other variables"
grep -q 'restart' "$SYSTEMCTL_LOG" && fail "clear flow restarted although it could not change anything"
case "$output" in *"手动移除"*) ;; *) fail "clear flow did not point to the manual edit" ;; esac
pass "menu [14] leaves a multi-variable unit line intact and explains how to fix it"

# (7) Invalid input: no change, no restart, returns 0 (set -e safe).
reset_sandbox
write_unit ''
printf 'STEAM_API_KEY=%s\n' "$FAKE_B" > "$ENV_FILE"
before=$(cksum < "$ENV_FILE")
output=$(printf '1\nnot-a-key\n' | configure_steam_api_key 2>&1)
rc=$?
[ "$rc" = 0 ] || fail "invalid input returned $rc"
case "$output" in *"密钥格式无效"*) ;; *) fail "invalid input did not print the format error" ;; esac
case "$output" in *not-a-key*) fail "invalid input was echoed back" ;; esac
[ "$(cksum < "$ENV_FILE")" = "$before" ] || fail "invalid input changed .env"
grep -q 'restart' "$SYSTEMCTL_LOG" && fail "invalid input restarted the panel"
pass "menu [1] rejects malformed keys without side effects"

# (8) Menu [2]: clears the key and restarts.
output=$(printf '2\n' | configure_steam_api_key 2>&1)
[ "$(count_key_lines "$ENV_FILE")" = 0 ] || fail "clear flow left a key"
grep -qx 'restart tr-panel' "$SYSTEMCTL_LOG" || fail "clear flow did not restart"
pass "menu [2] clears the key and restarts the panel"

# (9) A failed .env write: error, no restart, no success text, unit key kept.
reset_sandbox
write_unit "Environment=\"STEAM_API_KEY=$FAKE_C\""
mktemp() { return 1; }
output=$(printf '1\n%s\n' "$FAKE_A" | configure_steam_api_key 2>&1)
rc=$?
unset -f mktemp
[ "$rc" != 0 ] || fail "failed write returned 0"
grep -q 'restart' "$SYSTEMCTL_LOG" && fail "failed write restarted the panel"
case "$output" in *"已保存"*|*"新配置已生效"*) fail "failed write printed success: $output" ;; esac
grep -q "STEAM_API_KEY=$FAKE_C" "$UNIT" || fail "failed write removed the unit key"
pass "a failed .env write does not restart or report success"

# (10) Failed health check after restart is reported, not hidden.
reset_sandbox
write_unit ''
HEALTH_RESULT=1
output=$(printf '1\n%s\n' "$FAKE_A" | configure_steam_api_key 2>&1)
rc=$?
[ "$rc" != 0 ] || fail "failed health check returned 0"
case "$output" in *"新配置已生效"*) fail "failed health check printed success" ;; esac
pass "a failed health check after restart is reported"

# (11) Without an installed unit the key is stored and no restart is attempted.
reset_sandbox
output=$(printf '1\n%s\n' "$FAKE_A" | configure_steam_api_key 2>&1)
rc=$?
[ "$rc" = 0 ] && grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "set flow without unit failed"
grep -q 'restart' "$SYSTEMCTL_LOG" && fail "set flow without unit tried to restart"
pass "menu [1] works before the panel service is installed"

# (11a) Processes a panel restart would stop: the service cgroup minus the panel itself.
reset_sandbox
[ "$(panel_service_child_process_count)" = 0 ] || fail "a stopped panel reported running processes"
for layout in v2 hybrid v1; do
    reset_sandbox
    fake_panel_cgroup "$layout" 0
    [ "$(panel_service_child_process_count)" = 0 ] || fail "$layout: the panel process itself was counted"
    fake_panel_cgroup "$layout" 3
    [ "$(panel_service_child_process_count)" = 3 ] || fail "$layout: counted $(panel_service_child_process_count) processes, want 3"
done
reset_sandbox
FAKE_MAIN_PID=4242
[ -z "$(panel_service_child_process_count)" ] || fail "an unreadable cgroup was reported as a count"
fake_panel_cgroup v2 2
FAKE_CONTROL_GROUP=""
[ -z "$(panel_service_child_process_count)" ] || fail "an unknown control group was reported as a count"
pass "panel_service_child_process_count counts the other processes in the panel cgroup"

# Feeds menu [14] its choice, optional key and optional restart answer
# ("EOF" sends no answer at all). Call it as `output=$(run_key_menu ...); rc=$?`.
run_key_menu() {
    local choice="$1" key="$2" answer="$3"
    {
        printf '%s\n' "$choice"
        [ -n "$key" ] && printf '%s\n' "$key"
        [ "$answer" != EOF ] && printf '%s\n' "$answer"
    } | configure_steam_api_key 2>&1
}

# (11b) Running rooms: [14] asks before restarting; the default (No) keeps the
#       saved key, skips the restart and says when the key takes effect.
for answer in EOF '' n N no 'maybe'; do
    reset_sandbox
    write_unit "Environment=\"STEAM_API_KEY=$FAKE_C\""
    fake_panel_cgroup v2 2
    output=$(run_key_menu 1 "$FAKE_A" "$answer")
    rc=$?
    [ "$rc" = 0 ] || fail "declined restart returned $rc (answer '$answer')"
    grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "declined restart lost the saved key (answer '$answer')"
    grep -q 'STEAM_API_KEY' "$UNIT" && fail "declined restart left the overriding key in the unit (answer '$answer')"
    grep -qx 'daemon-reload' "$SYSTEMCTL_LOG" || fail "declined restart skipped daemon-reload (answer '$answer')"
    grep -Eq '^(restart|stop|start)' "$SYSTEMCTL_LOG" && fail "declined restart still restarted the panel (answer '$answer')"
    grep -q '^health' "$SYSTEMCTL_LOG" && fail "declined restart ran a health check (answer '$answer')"
    case "$output" in *"面板当前有 2 个由它启动的进程"*"停止"*) ;; *) fail "no running-rooms warning (answer '$answer')" ;; esac
    case "$output" in *"面板未重启"*"下次重启面板后生效"*) ;; *) fail "declined restart did not say when the key takes effect (answer '$answer')" ;; esac
    case "$output" in *"新配置已生效"*|*"正在重启面板"*) fail "declined restart claimed a restart (answer '$answer')" ;; esac
    case "$output" in *"$FAKE_A"*|*"$FAKE_C"*) fail "declined restart printed a key (answer '$answer')" ;; esac
done
pass "menu [1] with running rooms keeps the key and does not restart by default"

# (11c) Running rooms and an explicit yes: restart and health check as before.
for answer in y Y yes; do
    reset_sandbox
    write_unit ''
    fake_panel_cgroup v2 1
    output=$(run_key_menu 1 "$FAKE_A" "$answer")
    rc=$?
    [ "$rc" = 0 ] || fail "confirmed restart returned $rc (answer '$answer')"
    grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "confirmed restart did not store the key"
    grep -qx 'restart tr-panel' "$SYSTEMCTL_LOG" || fail "confirmed restart did not restart (answer '$answer')"
    grep -qx 'health 20 8800' "$SYSTEMCTL_LOG" || fail "confirmed restart skipped the health check"
    case "$output" in *"面板当前有 1 个由它启动的进程"*) ;; *) fail "confirmed restart was not preceded by the warning" ;; esac
    case "$output" in *"新配置已生效"*) ;; *) fail "confirmed restart did not report success (answer '$answer')" ;; esac
    case "$output" in *"面板未重启"*) fail "confirmed restart said the panel was not restarted" ;; esac
    case "$output" in *"$FAKE_A"*) fail "confirmed restart printed the key" ;; esac
done
pass "menu [1] with running rooms restarts after an explicit yes"

# (11d) Clearing behaves the same: No keeps the cleared .env, yes restarts.
reset_sandbox
write_unit ''
printf 'OTHER=value\nSTEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
fake_panel_cgroup v2 1
output=$(run_key_menu 2 '' EOF)
rc=$?
[ "$rc" = 0 ] || fail "declined clear returned $rc"
[ "$(count_key_lines "$ENV_FILE")" = 0 ] && grep -qx 'OTHER=value' "$ENV_FILE" || fail "declined clear did not keep the cleared .env"
grep -q '^restart' "$SYSTEMCTL_LOG" && fail "declined clear restarted the panel"
case "$output" in *"面板未重启"*"下次重启面板后生效"*) ;; *) fail "declined clear did not say when it takes effect" ;; esac
case "$output" in *"$FAKE_A"*) fail "declined clear printed the old key" ;; esac
printf 'STEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
: > "$SYSTEMCTL_LOG"
output=$(run_key_menu 2 '' y)
[ "$(count_key_lines "$ENV_FILE")" = 0 ] || fail "confirmed clear left a key"
grep -qx 'restart tr-panel' "$SYSTEMCTL_LOG" || fail "confirmed clear did not restart"
pass "menu [2] with running rooms asks before restarting"

# (11e) A running panel whose cgroup cannot be read: ask as if rooms were running.
reset_sandbox
write_unit ''
FAKE_MAIN_PID=4242
output=$(run_key_menu 1 "$FAKE_A" EOF)
rc=$?
[ "$rc" = 0 ] && grep -qx "STEAM_API_KEY=$FAKE_A" "$ENV_FILE" || fail "unknown room state lost the key"
grep -q '^restart' "$SYSTEMCTL_LOG" && fail "unknown room state restarted without confirmation"
case "$output" in *"无法确认面板是否有运行中的房间"*) ;; *) fail "unknown room state was not reported" ;; esac
case "$output" in *"下次重启面板后生效"*) ;; *) fail "unknown room state did not say when the key takes effect" ;; esac

# A running panel without other processes restarts without asking.
reset_sandbox
write_unit ''
fake_panel_cgroup v2 0
output=$(run_key_menu 1 "$FAKE_A" EOF)
grep -qx 'restart tr-panel' "$SYSTEMCTL_LOG" || fail "an idle panel was not restarted"
case "$output" in *"注意: 面板当前有"*|*"无法确认面板"*|*"面板未重启"*) fail "an idle panel asked before restarting" ;; esac
case "$output" in *"新配置已生效"*) ;; *) fail "an idle panel restart did not report success" ;; esac
pass "menu [14] asks when the room state is unknown and not when the panel is idle"

# Runs a tr.sh install/update function like the menu does (set -e, own subshell)
# with release lookup, downloads and host tools stubbed out. Call it as
# `output=$(run_panel_flow ...); rc=$?`: a trailing || would disable set -e.
run_panel_flow() {
    (
        set -e
        check_install_requirements() { return 0; }
        load_update_channel() { UPDATE_CHANNEL=stable; }
        get_latest_version() { VERSION=v9.9.9; }
        download_release_binary() { printf 'new-binary\n' > "$2"; }
        timeout() { return 1; }
        hostname() { printf '127.0.0.1\n'; }
        openssl() { printf 'generated-jwt-secret\n'; }
        "$@"
    ) 2>&1
}

# (12) Reinstall and force update ([0], [5], --install all run install_service):
#      a key from the old unit moves to .env and survives the rewritten unit,
#      whichever equivalent spelling the old unit used.
for unit_line in "${single_key_unit_lines[@]}"; do
    reset_sandbox
    printf 'old-binary\n' > "$INSTALL_DIR/tr-panel"
    printf '# comment\nOTHER=value\n' > "$ENV_FILE"
    write_unit "$unit_line"
    output=$(run_panel_flow install_service)
    rc=$?
    [ "$rc" = 0 ] || fail "install_service returned $rc for [$unit_line]: $output"
    grep -qx 'new-binary' "$INSTALL_DIR/tr-panel" || fail "install_service did not install the new binary"
    grep -qx "STEAM_API_KEY=$FAKE_B" "$ENV_FILE" && [ "$(count_key_lines "$ENV_FILE")" = 1 ] || fail "install_service lost the unit key: $unit_line"
    for line in '# comment' 'OTHER=value'; do
        grep -qxF "$line" "$ENV_FILE" || fail "install_service dropped an .env line: $line"
    done
    grep -q 'STEAM_API_KEY' "$UNIT" && fail "the rewritten unit still sets STEAM_API_KEY: $unit_line"
    grep -q 'EnvironmentFile' "$UNIT" && fail "the rewritten unit uses EnvironmentFile="
    grep -qx "WorkingDirectory=$INSTALL_DIR" "$UNIT" || fail "the rewritten unit does not run in the install directory"
    grep -qx 'Environment="JWT_SECRET=jwt-fixture-secret"' "$UNIT" || fail "the rewritten unit lost the JWT secret"
    case "$output" in *"$FAKE_B"*) fail "install_service printed the key" ;; esac
    case "$output" in *"无法自动迁移"*) fail "install_service could not migrate: $unit_line" ;; esac
    case "$output" in *"$OPTIONAL_KEY_HINT"*) fail "install_service claimed that no key is configured: $unit_line" ;; esac
done
# A key on the JWT_SECRET line is migrated too, and the rollback copy of the old unit
# (which may still hold the key) is owner-only.
reset_sandbox
printf 'old-binary\n' > "$INSTALL_DIR/tr-panel"
cat > "$UNIT" <<EOF
[Service]
WorkingDirectory=$INSTALL_DIR
Environment="PORT=8800"
Environment="JWT_SECRET=jwt-fixture-secret" "STEAM_API_KEY=$FAKE_C"
Environment="UPDATE_CHANNEL=stable"
EOF
output=$(run_panel_flow install_service)
rc=$?
[ "$rc" = 0 ] || fail "install_service with a multi-variable key line returned $rc: $output"
grep -qx "STEAM_API_KEY=$FAKE_C" "$ENV_FILE" && [ "$(count_key_lines "$ENV_FILE")" = 1 ] || fail "install_service lost a key that shared the JWT_SECRET line"
grep -q 'STEAM_API_KEY' "$UNIT" && fail "the rewritten unit still sets STEAM_API_KEY (multi-variable line)"
grep -qx 'Environment="JWT_SECRET=jwt-fixture-secret"' "$UNIT" || fail "the rewritten unit lost the JWT secret from a multi-variable line"
case "$output" in *"$FAKE_C"*) fail "install_service printed the key from a multi-variable line" ;; esac
case "$output" in *"无法自动迁移"*|*"$OPTIONAL_KEY_HINT"*) fail "install_service did not migrate the multi-variable key line" ;; esac
service_backups=("$INSTALL_DIR"/rollback/tr-panel.*.service.bak)
[ -f "${service_backups[0]}" ] || fail "install_service did not back up the old unit"
if is_posix_fs; then
    for backup in "${service_backups[@]}"; do
        [ "$(file_mode "$backup")" = 600 ] || fail "service backup mode is $(file_mode "$backup"), want 600"
    done
fi
pass "install_service migrates a unit key into .env before rewriting the unit"

# (13) A key already in .env is left byte-for-byte untouched by a reinstall.
reset_sandbox
printf 'old-binary\n' > "$INSTALL_DIR/tr-panel"
printf '# comment\nexport STEAM_API_KEY="%s"\nOTHER=value\n' "$FAKE_A" > "$ENV_FILE"
write_unit ''
before_env=$(cksum < "$ENV_FILE")
output=$(run_panel_flow install_service)
rc=$?
[ "$rc" = 0 ] || fail "install_service with a key in .env returned $rc: $output"
[ "$(cksum < "$ENV_FILE")" = "$before_env" ] || fail "install_service modified an .env that already holds the key"
grep -qx "WorkingDirectory=$INSTALL_DIR" "$UNIT" || fail "the rewritten unit does not run in the install directory"
case "$output" in *"$FAKE_A"*) fail "install_service printed the key" ;; esac
case "$output" in *"$OPTIONAL_KEY_HINT"*) fail "install_service ignored the key in .env" ;; esac
pass "install_service keeps an existing .env key"

# (14) A failed update rolls back without losing the migrated key.
reset_sandbox
printf 'old-binary\n' > "$INSTALL_DIR/tr-panel"
write_unit "Environment=\"STEAM_API_KEY=$FAKE_B\""
HEALTH_SEQUENCE="1 0"
output=$(run_panel_flow install_service)
rc=$?
[ "$rc" != 0 ] || fail "a failed update returned 0"
case "$output" in *"旧版本已恢复"*) ;; *) fail "the failed update did not roll back: $output" ;; esac
grep -qx 'old-binary' "$INSTALL_DIR/tr-panel" || fail "rollback did not restore the old binary"
grep -qx "STEAM_API_KEY=$FAKE_B" "$ENV_FILE" || fail "rollback lost the key"
grep -qx "WorkingDirectory=$INSTALL_DIR" "$UNIT" || fail "the restored unit does not run in the install directory"
grep -q 'STEAM_API_KEY' "$UNIT" && fail "the restored unit brought back the migrated key line"
case "$output" in *"$FAKE_B"*) fail "the failed update printed the key" ;; esac
pass "a rolled-back update keeps the key in .env"

# (15) Menu [4] replaces only the binary: .env and the unit stay untouched.
for unit_line in '' "Environment=\"STEAM_API_KEY=$FAKE_B\""; do
    reset_sandbox
    printf 'old-binary\n' > "$INSTALL_DIR/tr-panel"
    printf 'STEAM_API_KEY=%s\n' "$FAKE_A" > "$ENV_FILE"
    write_unit "$unit_line"
    before_env=$(cksum < "$ENV_FILE")
    before_unit=$(cksum < "$UNIT")
    output=$(run_panel_flow update_panel)
    rc=$?
    [ "$rc" = 0 ] || fail "update_panel returned $rc: $output"
    grep -qx 'new-binary' "$INSTALL_DIR/tr-panel" || fail "update_panel did not install the new binary"
    [ "$(cksum < "$ENV_FILE")" = "$before_env" ] || fail "update_panel modified .env"
    [ "$(cksum < "$UNIT")" = "$before_unit" ] || fail "update_panel modified the unit (line: $unit_line)"
    case "$output" in *"$FAKE_A"*|*"$FAKE_B"*) fail "update_panel printed a key" ;; esac
    if is_posix_fs; then
        for backup in "$INSTALL_DIR"/rollback/tr-panel.*.service.bak; do
            [ "$(file_mode "$backup")" = 600 ] || fail "update_panel service backup mode is $(file_mode "$backup"), want 600"
        done
    fi
done
pass "menu [4] keeps the key in .env and in the unit"

# (16) A fresh install without a key points to menu [14] and creates no .env.
reset_sandbox
output=$(run_panel_flow install_service)
rc=$?
[ "$rc" = 0 ] || fail "fresh install returned $rc: $output"
[ -e "$ENV_FILE" ] && fail "a fresh install created .env"
grep -qx "WorkingDirectory=$INSTALL_DIR" "$UNIT" || fail "the fresh unit does not run in the install directory"
case "$output" in *"$OPTIONAL_KEY_HINT"*"[14]"*"按工坊 ID 安装"*) ;; *) fail "a fresh install did not point to menu [14]" ;; esac
pass "a fresh install without a key points to menu [14]"

if [ "$failures" -ne 0 ]; then
    printf '%d assertion(s) failed\n' "$failures" >&2
    exit 1
fi
echo "all tr.sh Steam API key checks passed"
