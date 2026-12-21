#!/usr/bin/env bash
# Exercises which port tr.sh writes into the systemd unit when it installs or reinstalls the panel:
# menu [0] and [5], --install (also with --version, as tr.sh and the README advise) and --init.
# Without --port, a reinstall keeps the PORT of the existing unit; --port always wins.
# Runs tr.sh's own argument parsing and menu with fake systemd, downloads and health checks.
# Usage: bash tools/test-tr-install-port.sh [path/to/tr.sh]
# Never reaches the network and never touches /opt, /etc or a real systemd.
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

INSTALL_DIR_T="$tmp/install"
UNIT_T="$tmp/tr-panel.service"
LOG_T="$tmp/calls.log"
OS_RELEASE_T="$tmp/os-release"
printf 'ID=ubuntu\nVERSION_ID="24.04"\nVERSION_CODENAME=noble\nPRETTY_NAME="Ubuntu 24.04 LTS"\n' > "$OS_RELEASE_T"

# The harness runs tr.sh as `bash tr.sh ARGS...` does: it sources the functions (stopping at
# tr.sh's own "sourced" guard), replaces everything that would touch the system, and then runs
# tr.sh's main flow (argument parsing and menu) with the harness's arguments.
harness="$tmp/harness.sh"
cat > "$harness" <<'HARNESS'
source "$TR_SH" </dev/null
RED='' GREEN='' YELLOW='' BLUE='' NC=''
INSTALL_DIR="$T_INSTALL_DIR"
CHANNEL_FILE="$INSTALL_DIR/update-channel"
SERVICE_NAME="tr-panel-port-test"
log() { printf '%s\n' "$*" >> "$T_LOG"; }
check_root() { :; }
service_unit_file() { printf '%s' "$T_UNIT"; }
# T_SYSTEMD_ENV and T_SYSTEMD_ENV_FILE stand for the configuration systemd has loaded for the panel
# (`systemctl show -p Environment` / `-p EnvironmentFiles`); unset, the panel's unit is not loaded.
systemctl() {
    log "systemctl $*"
    case "$1" in
        cat) [ -f "$T_UNIT" ]; return ;;
        is-active) return 3 ;;
        show)
            case "$*" in
                *"-p Environment --value"*) printf '%s\n' "${T_SYSTEMD_ENV:-}" ;;
                *"-p EnvironmentFiles --value"*)
                    [ -z "${T_SYSTEMD_ENV_FILE:-}" ] || printf '%s (ignore_errors=no)\n' "$T_SYSTEMD_ENV_FILE" ;;
                *) printf '\n' ;;
            esac
            ;;
    esac
    return 0
}
check_install_requirements() { :; }
check_systemd_manager() { :; }
load_update_channel() { UPDATE_CHANNEL=stable; }
get_latest_version() { VERSION="${VERSION_OVERRIDE:-v9.9.9}"; }
download_release_binary() { log "download $1"; printf 'new-binary %s\n' "$1" > "$2"; }
wait_for_service_health() { log "health ${2:-$PORT}"; return 0; }
check_init_port() { log "port-check $PORT"; return 0; }
panel_process_has_external_steam_api_key() { return 1; }
openssl() { printf 'generated-jwt-secret\n'; }
timeout() { return 1; }
hostname() { printf '192.0.2.10\n'; }
clear() { :; }
check_script_update() { :; }
uname() { printf 'x86_64\n'; }
flock() { return 0; }
dpkg-query() { printf 'installed'; }
apt-get() { log "apt-get $*"; }
# --init reads /etc/os-release and locks /run/lock: point both into the sandbox.
eval "$(declare -f initialize_server | sed -e "s#/etc/os-release#\$T_OS_RELEASE#g" -e "s#/run/lock/tr-panel-init.lock#\$T_INSTALL_DIR.init.lock#g")"
source <(sed -n '/^SCRIPT_SELF=/,$p' "$TR_SH")
HARNESS

# write_unit PORT_LINE: an existing unit as install_service writes it, with PORT_LINE as its port.
write_unit() {
    cat > "$UNIT_T" <<EOF
[Unit]
Description=TR Panel Go Service

[Service]
WorkingDirectory=$INSTALL_DIR_T
ExecStart=$INSTALL_DIR_T/tr-panel
$1
Environment="JWT_SECRET=jwt-fixture-secret"
Environment="UPDATE_CHANNEL=stable"
EOF
}

reset_sandbox() {
    rm -rf "$INSTALL_DIR_T" "$UNIT_T" "$INSTALL_DIR_T.init.lock"
    : > "$LOG_T"
    if [ "$1" = existing ]; then
        mkdir -p "$INSTALL_DIR_T"
        printf 'old-binary\n' > "$INSTALL_DIR_T/tr-panel"
        write_unit "${2:-Environment=\"PORT=9000\"}"
    fi
}

# run_tr [ENV=VALUE...] -- ARGS...: runs tr.sh's main flow with ARGS; stdin is MENU_INPUT.
MENU_INPUT=""
run_tr() {
    local -a env_args=()
    while [ "$1" != -- ]; do
        env_args+=("$1")
        shift
    done
    shift
    output=$(printf '%b' "$MENU_INPUT" | env TR_SH="$tr_sh" T_INSTALL_DIR="$INSTALL_DIR_T" T_UNIT="$UNIT_T" T_LOG="$LOG_T" \
        T_OS_RELEASE="$OS_RELEASE_T" "${env_args[@]}" bash "$harness" "$@" 2>&1)
    rc=$?
}

unit_ports() {
    grep -E '^Environment="?PORT=' "$UNIT_T" 2>/dev/null | tr '\n' ' '
}

# assert_installed_on NAME PORT: tr.sh succeeded, wrote PORT into the unit (once) and checked the
# panel's health on it.
assert_installed_on() {
    local name="$1" port="$2"
    [ "$rc" = 0 ] || fail "$name: exited $rc: $output"
    [ "$(unit_ports)" = "Environment=\"PORT=$port\" " ] || fail "$name: the unit sets '$(unit_ports)', want PORT=$port"
    [ "$(grep '^health ' "$LOG_T" | sort -u)" = "health $port" ] ||
        fail "$name: health checks '$(grep '^health ' "$LOG_T" | tr '\n' ' ')', want only port $port"
    grep -qx 'Environment="JWT_SECRET=jwt-fixture-secret"' "$UNIT_T" || [ "${3:-}" = fresh ] ||
        fail "$name: the rewritten unit lost the JWT secret"
    case "$output" in *"http://192.0.2.10:$port"*) ;; *) fail "$name: the access URL is not on port $port: $output" ;; esac
}

# (1) Without --port, every path that rewrites an existing unit keeps its port: --install (also the
# advised --install --version), the automatic install, and menu [0] and [5].
for args in "--install" "--install --version v9.9.8" "--install --version=v9.9.8 --mirror=1" "--install --channel dev"; do
    reset_sandbox existing
    MENU_INPUT=""
    # shellcheck disable=SC2086
    run_tr -- $args
    assert_installed_on "$args" 9000
    case "$output" in *"沿用现有 service 的端口 9000"*) ;; *) fail "$args: the output does not say that the port 9000 is kept: $output" ;; esac
done
reset_sandbox existing
run_tr TR_PANEL_AUTO_INSTALL=1 --
assert_installed_on "TR_PANEL_AUTO_INSTALL=1" 9000
for choice in 0 5; do
    reset_sandbox existing
    MENU_INPUT="$choice\n\n11\n"
    run_tr --
    MENU_INPUT=""
    assert_installed_on "menu [$choice]" 9000
    case "$output" in *"沿用现有 service 的端口 9000"*) ;; *) fail "menu [$choice] does not say that the port 9000 is kept: $output" ;; esac
done
grep -q '^download v9.9.9$' "$LOG_T" || fail "menu [5] did not reinstall the panel: $(cat "$LOG_T")"
pass "[0], [5], --install and --install --version keep the port of the existing unit"

# (2) --port always wins, and says which port it replaces.
for args in "--install --port 9100" "--install --port=9100 --version v9.9.8"; do
    reset_sandbox existing
    # shellcheck disable=SC2086
    run_tr -- $args
    assert_installed_on "$args" 9100
    case "$output" in *"使用 --port 指定的端口 9100（现有 service 的端口 9000 将改为 9100）"*) ;; *) fail "$args: no clear message for the port change: $output" ;; esac
done
reset_sandbox existing
run_tr -- --install --port 9000
assert_installed_on "--install --port 9000" 9000
case "$output" in *"将改为"*) fail "--port equal to the existing port reported a change: $output" ;; esac
pass "an explicit --port replaces the existing unit's port"

# (3) Without an existing unit the default port is used, or --port.
reset_sandbox fresh
run_tr -- --install
assert_installed_on "fresh --install" 8800 fresh
case "$output" in *"使用默认端口 8800"*) ;; *) fail "fresh --install does not say it uses the default port: $output" ;; esac
reset_sandbox fresh
run_tr -- --install --port 9100
assert_installed_on "fresh --install --port 9100" 9100 fresh
# The leading-zero spelling of a port is normalized like validate_port does.
reset_sandbox existing 'Environment="PORT=09000"'
run_tr -- --install
assert_installed_on "existing PORT=09000" 9000
pass "a fresh install uses the default port or --port"

# assert_refused NAME [SUGGESTED_PORT]: tr.sh stopped before downloading or changing anything, and
# said which command to run (with SUGGESTED_PORT, or a placeholder when it cannot tell the port).
assert_refused() {
    local name="$1" suggested="${2:-<端口>}"
    [ "$rc" != 0 ] || fail "$name: tr.sh accepted the unit: $output"
    [ "$(cksum < "$UNIT_T")" = "$before_unit" ] || fail "$name: tr.sh changed the unit"
    grep -q '^download ' "$LOG_T" && fail "$name: tr.sh downloaded a release"
    grep -qx 'old-binary' "$INSTALL_DIR_T/tr-panel" || fail "$name: tr.sh replaced the binary"
    case "$output" in *"bash tr.sh --install --port $suggested"*) ;; *) fail "$name: the message does not give the command with --port $suggested: $output" ;; esac
}

# (4) A PORT that tr.sh cannot read is never replaced by a guess: nothing is downloaded or changed
# until --port says which port to use. The refusal gives the full --install --port command (menu
# [0] and [5] cannot take --port), with the last PORT the unit sets when it is a valid port.
# systemd uses the last PORT assignment, so a unit with several is unreadable too: keeping its
# first one would move the panel off the port it runs on.
unreadable_lines=(
    'Environment=PORT=9000'
    '  Environment="PORT=9000"'
    'Environment="PORT=70000"'
    'Environment="PORT=0"'
    'Environment="TZ=UTC" "PORT=9000"'
    $'Environment="PORT=8800"\nEnvironment="PORT=9000"'
    $'Environment="PORT=9000"\nEnvironment=PORT=9100'
)
unreadable_suggestions=(9000 9000 '<端口>' '<端口>' 9000 9000 9100)
for i in "${!unreadable_lines[@]}"; do
    line="${unreadable_lines[$i]}"
    reset_sandbox existing "$line"
    before_unit=$(cksum < "$UNIT_T")
    run_tr -- --install
    assert_refused "--install over an unreadable PORT ($line)" "${unreadable_suggestions[$i]}"
    case "$output" in *"无法识别"*) ;; *) fail "no clear message for an unreadable PORT ($line): $output" ;; esac
    run_tr -- --install --port 9200
    assert_installed_on "--install --port 9200 over an unreadable PORT ($line)" 9200
done
for choice in 0 5 auto; do
    reset_sandbox existing $'Environment="PORT=8800"\nEnvironment="PORT=9000"'
    before_unit=$(cksum < "$UNIT_T")
    if [ "$choice" = auto ]; then
        run_tr TR_PANEL_AUTO_INSTALL=1 --
    else
        MENU_INPUT="$choice\n\n11\n"
        run_tr --
        MENU_INPUT=""
    fi
    assert_refused "[$choice] over two PORT lines" 9000
done
# With the unit loaded, the port systemd sets is suggested rather than a guess from the file.
reset_sandbox existing 'Environment=PORT=9000'
before_unit=$(cksum < "$UNIT_T")
run_tr T_SYSTEMD_ENV='PORT=9100 JWT_SECRET=jwt-fixture-secret' -- --install
assert_refused "--install over an unreadable PORT that a drop-in overrides" 9100
# A variable that only ends in PORT is not the panel's port.
reset_sandbox existing 'Environment="TR_PORT=1"'
run_tr -- --install
assert_installed_on "a unit with TR_PORT only" 8800
pass "an unreadable PORT in the existing unit stops the install until --port is given"

# (4b) The port systemd actually gives the panel can come from outside the unit file: a drop-in
# (systemctl edit), an EnvironmentFile= (it overrides Environment=), or a unit edited without
# daemon-reload. Rewriting the unit cannot change that port, and the health check and rollback would
# check the wrong one, so tr.sh stops unless the port it writes is the one systemd uses.
loaded_env='PORT=9000 JWT_SECRET=jwt-fixture-secret UPDATE_CHANNEL=stable'
for args in "--install" "--install --port 9100" "menu 0" "menu 5"; do
    reset_sandbox existing 'Environment="PORT=8800"'
    before_unit=$(cksum < "$UNIT_T")
    case "$args" in
        menu*) MENU_INPUT="${args#menu }\n\n11\n"; run_tr T_SYSTEMD_ENV="$loaded_env" --; MENU_INPUT="" ;;
        # shellcheck disable=SC2086
        *) run_tr T_SYSTEMD_ENV="$loaded_env" -- $args ;;
    esac
    assert_refused "$args with a drop-in PORT" 9000
    case "$output" in *"实际给面板设置的端口是 9000"*"中的端口是 8800"*"drop-in"*) ;; *) fail "$args: no clear message for the drop-in PORT: $output" ;; esac
done
reset_sandbox existing 'Environment="PORT=8800"'
run_tr T_SYSTEMD_ENV="$loaded_env" -- --install --port 9000
assert_installed_on "--install --port 9000 with a drop-in PORT=9000" 9000
# A loaded unit whose PORT is the file's own is no override: it is kept, and --port still changes it.
reset_sandbox existing
run_tr T_SYSTEMD_ENV="$loaded_env" -- --install
assert_installed_on "--install with the loaded unit's own PORT" 9000
reset_sandbox existing
run_tr T_SYSTEMD_ENV="$loaded_env" -- --install --port 9100
assert_installed_on "--install --port 9100 with the loaded unit's own PORT" 9100
# A unit without PORT gets the default port only when systemd does not set another one.
reset_sandbox existing 'Environment="TZ=UTC"'
before_unit=$(cksum < "$UNIT_T")
run_tr T_SYSTEMD_ENV="$loaded_env" -- --install
assert_refused "--install over a unit without PORT and a drop-in PORT=9000" 9000
case "$output" in *"中没有设置 PORT"*) ;; *) fail "the message does not say that the unit sets no PORT: $output" ;; esac
reset_sandbox existing 'Environment="TZ=UTC"'
run_tr T_SYSTEMD_ENV='PORT=8800' -- --install
assert_installed_on "--install over a unit without PORT and a drop-in PORT=8800" 8800
# An EnvironmentFile= PORT wins over Environment=; an empty PORT makes the panel use 8800.
env_file="$tmp/panel.env"
for env_line in 'PORT="9300"|9300' "export PORT='9300'|9300" 'PORT=|8800' 'PORT=abc|<端口>'; do
    printf 'TZ=UTC\n%s\n' "${env_line%|*}" > "$env_file"
    reset_sandbox existing
    before_unit=$(cksum < "$UNIT_T")
    run_tr T_SYSTEMD_ENV="$loaded_env" T_SYSTEMD_ENV_FILE="$env_file" -- --install
    assert_refused "--install with an EnvironmentFile= ${env_line%|*}" "${env_line#*|}"
done
printf 'PORT=9300\n' > "$env_file"
reset_sandbox existing
run_tr T_SYSTEMD_ENV="$loaded_env" T_SYSTEMD_ENV_FILE="$env_file" -- --install --port 9300
assert_installed_on "--install --port 9300 with an EnvironmentFile= PORT=9300" 9300
pass "a PORT that systemd takes from outside the unit stops the install unless the written port matches it"

# (5) --init: a fresh server gets the default port or --port (checked for conflicts first); an
# existing unit is never rewritten, and the plan shows its port.
reset_sandbox fresh
run_tr -- --init
assert_installed_on "fresh --init" 8800 fresh
grep -qx 'port-check 8800' "$LOG_T" || fail "fresh --init did not check port 8800: $(cat "$LOG_T")"
reset_sandbox fresh
run_tr -- --init --port 9100 --steamcmd-deps
assert_installed_on "fresh --init --port 9100" 9100 fresh
grep -qx 'port-check 9100' "$LOG_T" || fail "fresh --init --port 9100 did not check port 9100: $(cat "$LOG_T")"
for args in "--init" "--init --check"; do
    reset_sandbox existing
    before_unit=$(cksum < "$UNIT_T")
    # shellcheck disable=SC2086
    run_tr -- $args
    [ "$rc" = 0 ] || fail "$args with a healthy existing panel exited $rc: $output"
    [ "$(cksum < "$UNIT_T")" = "$before_unit" ] || fail "$args rewrote the existing unit"
    grep -q '^download ' "$LOG_T" && fail "$args downloaded a release for an existing panel"
    case "$output" in *"计划端口 9000"*) ;; *) fail "$args does not plan the existing port 9000: $output" ;; esac
done
case "$output" in *"检测到现有面板安装或数据"*) ;; *) fail "--init --check did not report the existing panel: $output" ;; esac
pass "--init keeps an existing unit and plans its port"

if [ "$failures" -ne 0 ]; then
    printf '%d assertion(s) failed\n' "$failures" >&2
    exit 1
fi
echo "all tr.sh install port checks passed"
