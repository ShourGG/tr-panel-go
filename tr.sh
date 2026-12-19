#!/bin/bash

#                        _oo0oo_
#                       o8888888o
#                       88" . "88
#                       (| -_- |)
#                       0\  =  /0
#                     ___/`---'\___
#                   .' \\|     |// '.
#                  / \\|||  :  |||// \
#                 / _||||| -:- |||||- \
#                |   | \\\  - /// |   |
#                | \_|  ''\---/''  |_/ |
#                \  .-\__  '-'  ___/-. /
#              ___'. .'  /--.--\  `. .'___
#           ."" '<  `.___\_<|>_/___.' >' "".
#          | | :  `- \`.;`\ _ /`;.`/ - ` : | |
#          \  \ `_.   \_ __\ /__ _/   .-` /  /
#      =====`-.____`.___ \_____/___.-`___.-'=====
#                        `=---='
# 
# 
#      ~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~
# 
#            佛祖保佑       永不宕机     永无BUG
# 
#        佛曰:  
#                写字楼里写字间，写字间里程序员；  
#                程序人员写程序，又拿程序换酒钱。  
#                酒醒只在网上坐，酒醉还来网下眠；  
#                酒醉酒醒日复日，网上网下年复年。  
#                但愿老死电脑间，不愿鞠躬老板前；  
#                奔驰宝马贵者趣，公交自行程序员。  
#                别人笑我忒疯癫，我笑自己命太贱；  
#                不见满街漂亮妹，哪个归得程序员？

set -e

# 脚本版本
SCRIPT_VERSION="1.5.6"

# 定义变量
INSTALL_DIR="/opt/tr-panel"
SERVICE_NAME="tr-panel"
PORT=8800
UPDATE_CHANNEL="stable"
CHANNEL_OVERRIDE=""
CHANNEL_FILE="${INSTALL_DIR}/update-channel"

# ────────── GitHub 镜像支持 ──────────
# 镜像列表：名称|API前缀|下载前缀|Raw前缀
MIRRORS=(
    "gh-proxy.org (推荐)|https://gh-proxy.org/https://api.github.com|https://gh-proxy.org/https://github.com|https://gh-proxy.org/https://raw.githubusercontent.com"
    "cors.isteed.cc|https://cors.isteed.cc/https://api.github.com|https://cors.isteed.cc/https://github.com|https://cors.isteed.cc/https://raw.githubusercontent.com"
    "gh.noki.icu|https://gh.noki.icu/https://api.github.com|https://gh.noki.icu/https://github.com|https://gh.noki.icu/https://raw.githubusercontent.com"
    "GitHub 官方 (直连)|https://api.github.com|https://github.com|https://raw.githubusercontent.com"
)

# 当前选中的镜像索引（默认 0 = gh-proxy.org）
MIRROR_IDX=0
VERSION_OVERRIDE=""
BACKUP_BINARY=""
BACKUP_SERVICE=""
BACKUP_CHANNEL=""
ROLLBACK_CHANNEL_STATE=0
CHANNEL_FILE_WAS_PRESENT=0
DOWNLOAD_TIMEOUT=180
DOWNLOAD_RETRIES=3
# 代理可能先返回 Content-Length 后长时间不发送正文；低速保护让脚本及时切换下一个源。
DOWNLOAD_SPEED_LIMIT=1
DOWNLOAD_SPEED_TIME=20

validate_version_tag() {
    [[ "${1:-}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]
}

validate_mirror_index() {
    [[ "${1:-}" =~ ^[0-9]+$ ]] && [ "$1" -ge 0 ] && [ "$1" -lt "${#MIRRORS[@]}" ]
}

get_mirror_api()      { echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f2; }
get_mirror_download() { echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f3; }
get_mirror_raw()      { echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f4; }

version_is_prerelease() {
    case "${1:-}" in
        *-*) return 0 ;;
        *) return 1 ;;
    esac
}

apply_version_channel() {
    if [ -n "$CHANNEL_OVERRIDE" ]; then
        UPDATE_CHANNEL="$CHANNEL_OVERRIDE"
    elif version_is_prerelease "$1"; then
        UPDATE_CHANNEL="dev"
    fi
}

normalize_update_channel() {
    local channel=$(echo "$1" | tr '[:upper:]' '[:lower:]' | xargs)
    if [ "$channel" = "dev" ]; then
        echo "dev"
    else
        echo "stable"
    fi
}

load_update_channel() {
    local service_file="/etc/systemd/system/${SERVICE_NAME}.service"
    local detected=""

    if [ -f "$service_file" ]; then
        detected=$(grep '^Environment="UPDATE_CHANNEL=' "$service_file" 2>/dev/null | tail -1 | cut -d'"' -f2 | cut -d'=' -f2)
    fi

    if [ -z "$detected" ] && [ -f "$CHANNEL_FILE" ]; then
        detected=$(cat "$CHANNEL_FILE" 2>/dev/null)
    fi

    UPDATE_CHANNEL=$(normalize_update_channel "$detected")
    if [ -n "$CHANNEL_OVERRIDE" ]; then
        UPDATE_CHANNEL="$CHANNEL_OVERRIDE"
    fi
}

save_update_channel() {
    mkdir -p "$INSTALL_DIR"
    echo "$UPDATE_CHANNEL" > "$CHANNEL_FILE"

    local service_file="/etc/systemd/system/${SERVICE_NAME}.service"
    if [ -f "$service_file" ]; then
        if grep -q '^Environment="UPDATE_CHANNEL=' "$service_file"; then
            sed -i "s/^Environment=\"UPDATE_CHANNEL=.*/Environment=\"UPDATE_CHANNEL=${UPDATE_CHANNEL}\"/" "$service_file"
        else
            sed -i "/^Environment=\"JWT_SECRET=/a Environment=\"UPDATE_CHANNEL=${UPDATE_CHANNEL}\"" "$service_file"
        fi

        systemctl daemon-reload
        if systemctl list-unit-files | grep -q "^${SERVICE_NAME}\.service"; then
            systemctl restart "$SERVICE_NAME" >/dev/null 2>&1 || true
        fi
    fi
}

select_update_channel() {
    check_root
    load_update_channel

    echo ""
    echo -e "${BLUE}========== 切换更新通道 ==========${NC}"
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        echo -e "  ${GREEN}[1] 开发板 dev  (当前)${NC}"
        echo "  [0] 正式版 stable"
    else
        echo -e "  ${GREEN}[0] 正式版 stable  (当前)${NC}"
        echo "  [1] 开发板 dev"
    fi
    echo ""
    read -p "请选择更新通道 [0-1]（回车保持当前）: " channel_idx

    if [ -z "$channel_idx" ]; then
        return
    fi

    case "$channel_idx" in
        0) UPDATE_CHANNEL="stable" ;;
        1) UPDATE_CHANNEL="dev" ;;
        *)
            echo -e "${RED}无效选择${NC}"
            return
            ;;
    esac

    save_update_channel
    echo -e "${GREEN}更新通道已切换为: ${UPDATE_CHANNEL}${NC}"
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        echo -e "${YELLOW}当前机器将只跟踪开发预发布版本${NC}"
    else
        echo -e "${YELLOW}当前机器将只跟踪正式稳定版本${NC}"
    fi
    echo ""
}

select_mirror() {
    echo ""
    echo -e "${BLUE}========== 选择 GitHub 镜像 ==========${NC}"
    echo -e "${YELLOW}如果下载速度慢或无法连接 GitHub，请选择镜像加速${NC}"
    echo ""
    local i=0
    for m in "${MIRRORS[@]}"; do
        local name=$(echo "$m" | cut -d'|' -f1)
        if [ $i -eq $MIRROR_IDX ]; then
            echo -e "  ${GREEN}[$i] $name  (当前)${NC}"
        else
            echo "  [$i] $name"
        fi
        i=$((i+1))
    done
    echo ""
    read -p "请选择镜像 [0-$((${#MIRRORS[@]}-1))]（回车保持当前）: " idx
    if [ -n "$idx" ] && [ "$idx" -ge 0 ] 2>/dev/null && [ "$idx" -lt "${#MIRRORS[@]}" ] 2>/dev/null; then
        MIRROR_IDX=$idx
        local name=$(echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f1)
        echo -e "${GREEN}已切换到: $name${NC}"
    fi
    echo ""
}

# 从 GitHub API 获取最新版本号（失败则报错退出，不使用写死的兜底版本）
mirror_attempt_order() {
    local selected="$((10#$1))"
    local idx
    printf '%s\n' "$selected"
    for ((idx = 0; idx < ${#MIRRORS[@]}; idx++)); do
        if [ "$idx" != "$selected" ]; then
            printf '%s\n' "$idx"
        fi
    done
}

query_release_tag() {
    local api_base="$1"
    local response
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        response=$(curl -fsSL --connect-timeout 5 --max-time 15 \
            "${api_base}/repos/ShourGG/tr-panel-go/releases?per_page=20" 2>/dev/null) || return 1
        if command -v python3 >/dev/null 2>&1; then
            printf '%s' "$response" | python3 -c '
import json, re, sys
data = json.load(sys.stdin)
def key(item):
    tag = item.get("tag_name", "")
    match = re.fullmatch(r"v(\d+)\.(\d+)\.(\d+)(?:-[^.]+\.(\d+))?", tag)
    if not match:
        return (-1, -1, -1, -1, item.get("published_at", ""))
    return tuple(int(part or 0) for part in match.groups()) + (item.get("published_at", ""),)
items = [item for item in data if not item.get("draft") and item.get("prerelease")]
items.sort(key=key, reverse=True)
print(items[0].get("tag_name", "") if items else "")
' 2>/dev/null
        else
            # GitHub 默认以每条 Release 的发布顺序返回，按对象边界读取首个预发布。
            printf '%s\n' "$response" |
                sed -E 's/,[[:space:]]*("(tag_name|draft|prerelease)"[[:space:]]*:)/,\n\1/g' |
                awk '
                /"tag_name"[[:space:]]*:/ {split($0, fields, "\""); tag = fields[4]}
                /"draft"[[:space:]]*:[[:space:]]*true/ {draft = 1}
                /"prerelease"[[:space:]]*:[[:space:]]*true/ {
                    if (tag != "" && !draft) {print tag; exit}
                }
                /"prerelease"[[:space:]]*:/ {tag = ""; draft = 0}
            '
        fi
    else
        response=$(curl -fsSL --connect-timeout 5 --max-time 15 \
            "${api_base}/repos/ShourGG/tr-panel-go/releases/latest" 2>/dev/null) || return 1
        if command -v python3 >/dev/null 2>&1; then
            printf '%s' "$response" |
                python3 -c '
import json, sys
release = json.load(sys.stdin)
if not release.get("draft") and not release.get("prerelease"):
    print(release.get("tag_name", ""))
' 2>/dev/null
        else
            [[ "$response" =~ ^[[:space:]]*\{ ]] || return 1
            if printf '%s\n' "$response" | grep -qE '"(draft|prerelease)"[[:space:]]*:[[:space:]]*true'; then
                return 1
            fi
            printf '%s\n' "$response" |
                grep -oE '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' |
                head -n 1 | cut -d'"' -f4
        fi
    fi
}

get_latest_version() {
    local original_idx="$MIRROR_IDX"
    local idx
    local candidate
    VERSION=""
    load_update_channel

    if [ -n "$VERSION_OVERRIDE" ]; then
        if ! validate_version_tag "$VERSION_OVERRIDE"; then
            echo -e "${RED}错误: --version 不是合法的 release tag${NC}" >&2
            return 1
        fi
        VERSION="$VERSION_OVERRIDE"
        return 0
    fi

    while IFS= read -r idx; do
        MIRROR_IDX="$idx"
        if candidate=$(query_release_tag "$(get_mirror_api)") && validate_version_tag "$candidate"; then
            if [ "$UPDATE_CHANNEL" = "stable" ] && version_is_prerelease "$candidate"; then
                continue
            fi
            if [ "$UPDATE_CHANNEL" = "dev" ] && ! version_is_prerelease "$candidate"; then
                continue
            fi
            VERSION="$candidate"
            return 0
        fi
    done < <(mirror_attempt_order "$original_idx")

    MIRROR_IDX="$original_idx"
    return 1
}

print_missing_channel_release_error() {
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        echo -e "${RED}错误: 当前 dev 通道没有可用的开发预发布版本${NC}"
        echo -e "${YELLOW}请先发布一个 prerelease，例如 v1.3.18-dev.1${NC}"
        echo -e "${YELLOW}或者先切回 stable 通道再更新面板${NC}"
    else
        echo -e "${RED}错误: 无法获取 stable 通道的正式版本，请检查网络连接或切换镜像 [选项 12]${NC}"
    fi
}

# 构建下载 URL
get_release_download_url() {
    local version="$1"
    local filename="$2"
    if ! validate_version_tag "$version"; then
        echo -e "${RED}错误: 拒绝使用非法 release tag${NC}" >&2
        return 1
    fi
    case "$filename" in
        terraria-panel|SHA256SUMS) ;;
        *)
            echo -e "${RED}错误: 拒绝下载未声明的 release 资产${NC}" >&2
            return 1
            ;;
    esac
    local dl_base=$(get_mirror_download)
    echo "${dl_base}/ShourGG/tr-panel-go/releases/download/${version}/${filename}"
}

# 构建 raw 文件 URL
get_raw_url() {
    local path="$1"
    local raw_base=$(get_mirror_raw)
    echo "${raw_base}/ShourGG/tr-panel-go/main/${path}"
}

# 下载文件时统一设置超时和重试，避免网络异常让一键安装永久卡住。
download_file() {
    local url="$1"
    local output="$2"
    rm -f "$output"

    if command -v curl >/dev/null 2>&1; then
        curl -fL --retry "$DOWNLOAD_RETRIES" --retry-delay 2 --retry-all-errors \
            --connect-timeout 10 --max-time "$DOWNLOAD_TIMEOUT" \
            --speed-limit "$DOWNLOAD_SPEED_LIMIT" --speed-time "$DOWNLOAD_SPEED_TIME" \
            -o "$output" "$url" || return 1
    elif command -v wget >/dev/null 2>&1; then
        wget --tries="$DOWNLOAD_RETRIES" --timeout=30 --dns-timeout=10 \
            --connect-timeout=10 --read-timeout="$DOWNLOAD_SPEED_TIME" -O "$output" "$url" || return 1
    else
        echo -e "${RED}错误: 需要安装 wget 或 curl${NC}"
        return 1
    fi

    [ -s "$output" ]
}

# 当前镜像失败时自动尝试其它已配置镜像，并校验 release 资产。
download_release_binary() {
    local version="$1"
    local output="$2"
    local original_idx="$MIRROR_IDX"
    local idx
    local binary_url
    local checksum_url
    local checksum_file="$output.sha256"
    local expected
    local actual

    if ! command -v sha256sum >/dev/null 2>&1; then
        echo -e "${RED}错误: 缺少 sha256sum，拒绝安装未校验的二进制${NC}"
        return 1
    fi

    while IFS= read -r idx; do
        MIRROR_IDX="$idx"
        binary_url=$(get_release_download_url "$version" "terraria-panel") || break
        checksum_url=$(get_release_download_url "$version" "SHA256SUMS") || break
        if download_file "${checksum_url}?nocache=$(date +%s%N)" "$checksum_file"; then
            expected=$(awk '{sub(/\r$/, "", $2); if ($2 == "terraria-panel") {print $1; exit}}' "$checksum_file")
            if [[ "$expected" =~ ^[0-9A-Fa-f]{64}$ ]]; then
                echo -e "${BLUE}下载地址: ${binary_url}${NC}"
                if download_file "${binary_url}?nocache=$(date +%s%N)" "$output"; then
                    actual=$(sha256sum "$output" | awk '{print $1}')
                    if [ "${expected,,}" = "$actual" ]; then
                        echo -e "${GREEN}SHA-256 校验通过: ${actual}${NC}"
                        rm -f "$checksum_file"
                        return 0
                    fi
                fi
            fi
        fi
        echo -e "${YELLOW}当前源的下载或校验失败，尝试下一个下载源...${NC}"
        rm -f "$output" "$checksum_file"
    done < <(mirror_attempt_order "$original_idx")

    MIRROR_IDX="$original_idx"
    rm -f "$output" "$checksum_file"
    echo -e "${RED}错误: 所有下载源均无法通过 TR Panel ${version} 下载校验${NC}"
    return 1
}

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

# 检查是否为root用户
check_root() {
    if [ "$EUID" -ne 0 ]; then 
        echo -e "${RED}错误: 请使用 root 用户或 sudo 运行此脚本${NC}"
        exit 1
    fi
}

validate_port() {
    if ! [[ "$PORT" =~ ^[0-9]{1,5}$ ]] || [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
        echo -e "${RED}错误: 端口必须是 1-65535 之间的数字${NC}"
        exit 2
    fi
    PORT=$((10#$PORT))
}

check_systemd_manager() {
    if ! command -v systemctl >/dev/null 2>&1 || \
       ! systemctl show --property=Version --value >/dev/null 2>&1; then
        echo -e "${RED}错误：无法连接正在运行的 systemd 系统管理器。${NC}" >&2
        return 1
    fi
}

check_install_requirements() {
    local tool
    for tool in curl sha256sum; do
        if ! command -v "$tool" >/dev/null 2>&1; then
            echo -e "${RED}错误：缺少 ${tool}。请在启用 systemd 的系统上安装 curl、ca-certificates 和 coreutils 后重试。${NC}" >&2
            return 1
        fi
    done

    check_systemd_manager
}

get_service_port() {
    local service_file="$1"
    sed -n 's/^Environment="PORT=\([0-9][0-9]*\)"$/\1/p' "$service_file" | head -n 1
}

service_owns_health_port() {
    local health_port="${1:-$PORT}"
    local main_pid
    main_pid=$(systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || true)
    if ! [[ "$main_pid" =~ ^[1-9][0-9]*$ ]]; then
        return 1
    fi

    if command -v ss >/dev/null 2>&1; then
        ss -H -ltnp 2>/dev/null | awk -v wanted=":${health_port}" -v owner="pid=${main_pid}" '
            $4 ~ (wanted "$") && $0 ~ (owner "([,)]|$)") { found = 1 }
            END { exit(found ? 0 : 1) }
        '
        return $?
    fi

    # Minimal Linux images may omit ss; correlate the listening socket inode
    # with the systemd MainPID directly through procfs in that case.
    local port_hex table local_addr state inode fd
    printf -v port_hex '%04X' "$health_port"
    for table in /proc/net/tcp /proc/net/tcp6; do
        [ -r "$table" ] || continue
        while read -r _ local_addr _ state _ _ _ _ _ inode _; do
            [ "$state" = "0A" ] || continue
            [ "${local_addr##*:}" = "$port_hex" ] || continue
            for fd in /proc/$main_pid/fd/*; do
                if [ "$(readlink "$fd" 2>/dev/null)" = "socket:[$inode]" ]; then
                    return 0
                fi
            done
        done < "$table"
    done
    return 1
}

panel_health_response() {
    local health_port="${1:-$PORT}"
    local response

    # New releases expose a storage-independent probe outside the login and
    # general API rate limiters. Keep the check-users fallback so a failed
    # upgrade can still prove that an older restored binary is healthy.
    response=$(curl -fsS --noproxy '*' --max-time 2 "http://127.0.0.1:${health_port}/api/health" 2>/dev/null || true)
    if printf '%s' "$response" | grep -Eq '"success"[[:space:]]*:[[:space:]]*true' && \
       printf '%s' "$response" | grep -Eq '"status"[[:space:]]*:[[:space:]]*"ok"' && \
       printf '%s' "$response" | grep -Eq '"service"[[:space:]]*:[[:space:]]*"tr-panel"'; then
        return 0
    fi

    response=$(curl -fsS --noproxy '*' --max-time 2 "http://127.0.0.1:${health_port}/api/auth/check-users" 2>/dev/null) || return 1

    # The root page is an embedded HTML shell and can be served by any HTTP
    # process.  Require the public JSON probe's stable response contract so a
    # foreign listener cannot make an incomplete service look healthy.
    printf '%s' "$response" | grep -Eq '"success"[[:space:]]*:[[:space:]]*true' || return 1
    printf '%s' "$response" | grep -Eq '"hasUsers"[[:space:]]*:[[:space:]]*(true|false)' || return 1
    printf '%s' "$response" | grep -Eq '"userCount"[[:space:]]*:[[:space:]]*[0-9]+' || return 1
}

wait_for_service_health() {
    local attempts="${1:-20}"
    local health_port="${2:-$PORT}"
    local attempt
    for attempt in $(seq 1 "$attempts"); do
        if systemctl is-active --quiet "$SERVICE_NAME" && service_owns_health_port "$health_port" && panel_health_response "$health_port"; then
            return 0
        fi
        sleep 1
    done
    return 1
}

check_init_port() {
    local listeners
    if ! listeners=$(ss -H -ltn "sport = :$PORT"); then
        echo '无法检查面板端口占用。' >&2
        return 1
    fi
    if [ -n "$listeners" ]; then
        printf '端口 %s 已被占用，请用 --port 指定其他端口。\n' "$PORT" >&2
        return 1
    fi
}

initialize_server() {
    local check_only="$1" steamcmd_deps="$2"
    local ID= VERSION_ID= PRETTY_NAME= package package_status existing_port init_lock
    local existing_install=0
    local service_file="/etc/systemd/system/${SERVICE_NAME}.service"
    local -a packages=(curl ca-certificates coreutils openssl iproute2) missing=()
    local -a apt_opts=(-o Acquire::Retries=2 -o Acquire::http::Timeout=15 -o Acquire::https::Timeout=15)

    validate_port
    if [ -n "$VERSION_OVERRIDE" ] && ! validate_version_tag "$VERSION_OVERRIDE"; then
        echo "无效的版本标签：$VERSION_OVERRIDE" >&2
        return 2
    fi
    if [ -r /etc/os-release ]; then
        . /etc/os-release
    fi
    case "$ID:$VERSION_ID:$(uname -m)" in
        ubuntu:24.04:x86_64|debian:12:x86_64) ;;
        *) echo '初始化支持 Ubuntu 24.04 和 Debian 12 的 x86_64 系统。' >&2; return 1 ;;
    esac
    check_systemd_manager || return 1
    if ! command -v apt-get >/dev/null 2>&1 || ! command -v dpkg-query >/dev/null 2>&1; then
        echo '初始化需要 apt-get 与 dpkg-query。' >&2
        return 1
    fi
    if [ "$steamcmd_deps" = 1 ]; then
        packages+=(libc6-i386 lib32gcc-s1 lib32stdc++6)
    fi
    for package in "${packages[@]}"; do
        package_status=$(dpkg-query -W -f='${db:Status-Status}' "$package" 2>/dev/null || true)
        if [ "$package_status" != installed ]; then
            missing+=("$package")
        fi
    done

    printf '系统 %s，systemd 可用，计划端口 %s。\n' "${PRETTY_NAME:-$ID $VERSION_ID}" "$PORT"
    if [ "${#missing[@]}" -gt 0 ]; then
        printf '待安装的依赖：%s\n' "${missing[*]}"
    else
        echo '所需依赖均已安装。'
    fi

    if [ "$check_only" != 1 ]; then
        check_root
        # Serialize package setup, the existence check, and initial service creation.
        exec {init_lock}>/run/lock/tr-panel-init.lock || return 1
        if ! flock -n "$init_lock"; then
            echo '无法取得 TR Panel 初始化锁，请确认 flock 可用且没有其他初始化正在运行。' >&2
            return 1
        fi
    fi

    if [ -e "$INSTALL_DIR/tr-panel" ] || [ -d "$INSTALL_DIR/data" ] || \
       systemctl cat "${SERVICE_NAME}.service" >/dev/null 2>&1; then
        existing_install=1
        echo '检测到现有面板安装或数据。'
    elif command -v ss >/dev/null 2>&1; then
        check_init_port || return 1
    elif [ "$check_only" = 1 ]; then
        echo '安装 iproute2 后将检查端口占用。'
    fi
    if [ "$check_only" = 1 ]; then
        return 0
    fi

    if [ "${#missing[@]}" -gt 0 ]; then
        if ! apt-get "${apt_opts[@]}" update -qq -o APT::Update::Error-Mode=any || \
           ! DEBIAN_FRONTEND=noninteractive apt-get "${apt_opts[@]}" -o DPkg::Lock::Timeout=60 \
             install -y --no-install-recommends --no-remove "${missing[@]}"; then
            echo '依赖安装失败，面板初始化已停止。' >&2
            return 1
        fi
    fi

    if [ "$existing_install" = 1 ]; then
        existing_port=$(get_service_port "$service_file" 2>/dev/null || true)
        if [[ "$existing_port" =~ ^[1-9][0-9]{0,4}$ ]] && wait_for_service_health 1 "$existing_port"; then
            printf '面板已初始化并通过健康检查，监听端口 %s。\n' "$existing_port"
            return 0
        fi
        echo '检测到已有面板文件或服务。请检查当前实例，恢复或更新时使用 --install。' >&2
        return 1
    fi

    check_init_port || return 1
    install_service
}

rollback_install() {
    local restored_port=""
    local restored_binary
    echo -e "${RED}安装后的健康检查失败，开始恢复旧版本...${NC}"
    if [ -n "$BACKUP_BINARY" ] && [ -f "$BACKUP_BINARY" ]; then
        # The failed candidate may still be running. Replacing its inode
        # avoids writing to an executable with ETXTBSY.
        if ! restored_binary=$(mktemp "$INSTALL_DIR/tr-panel.restore.XXXXXX"); then
            echo -e "${RED}错误：无法创建回滚临时文件。${NC}" >&2
            return 1
        fi
        if ! cp "$BACKUP_BINARY" "$restored_binary" || ! chmod +x "$restored_binary" || \
            ! mv -f "$restored_binary" "$INSTALL_DIR/tr-panel"; then
            rm -f "$restored_binary"
            echo -e "${RED}错误：无法恢复旧版本二进制。${NC}" >&2
            return 1
        fi
    else
        rm -f "$INSTALL_DIR/tr-panel"
    fi
    rm -f "$INSTALL_DIR/tr-panel.new" "$INSTALL_DIR/tr-panel.new.sha256"
    if [ -n "$BACKUP_SERVICE" ] && [ -f "$BACKUP_SERVICE" ]; then
        cp -f "$BACKUP_SERVICE" "$(service_unit_file)"
        restored_port=$(get_service_port "$BACKUP_SERVICE")
    fi
    systemctl daemon-reload 2>/dev/null || true
    if [ "$ROLLBACK_CHANNEL_STATE" = "1" ]; then
        if [ "$CHANNEL_FILE_WAS_PRESENT" = "1" ] && [ -n "$BACKUP_CHANNEL" ] && [ -f "$BACKUP_CHANNEL" ]; then
            cp -f "$BACKUP_CHANNEL" "$CHANNEL_FILE"
        else
            rm -f "$CHANNEL_FILE"
        fi
    fi
    if [ -z "$BACKUP_SERVICE" ] || [ -z "$restored_port" ]; then
        systemctl disable --now "$SERVICE_NAME" >/dev/null 2>&1 || true
        rm -f "$(service_unit_file)"
        systemctl daemon-reload 2>/dev/null || true
        cd / 2>/dev/null || true
        rmdir "$INSTALL_DIR/rollback" "$INSTALL_DIR" 2>/dev/null || true
        echo -e "${RED}错误: 没有可恢复的旧 service，已清理失败安装${NC}"
        return 1
    fi
    PORT="$restored_port"
    # A repeatedly failing candidate can trip systemd's start-limit-hit.  Clear
    # that transient unit failure before attempting to bring the old release
    # back, otherwise a freed port still leaves rollback inactive.
    systemctl reset-failed "$SERVICE_NAME" 2>/dev/null || true
    systemctl restart "$SERVICE_NAME" 2>/dev/null || true
    if wait_for_service_health 20 "$restored_port"; then
        echo -e "${GREEN}旧版本已恢复，回滚后的健康检查通过${NC}"
        return 0
    fi
    echo -e "${RED}错误: 旧版本已尝试恢复，但回滚后的健康检查仍失败${NC}"
    return 1
}

# 版本比较函数
version_gt() {
    test "$(printf '%s\n' "$@" | sort -V | head -n 1)" != "$1"
}

# 检查脚本更新
check_script_update() {
    # 获取远程版本号（超时1秒）
    REMOTE_VERSION=$(timeout 1 curl -s --connect-timeout 1 --max-time 1 "$(get_raw_url 'tr.sh')" 2>/dev/null | grep "^SCRIPT_VERSION=" | head -1 | cut -d'"' -f2)
    
    if [ -z "$REMOTE_VERSION" ]; then
        return
    fi
    
    # 比较版本
    if version_gt "$REMOTE_VERSION" "$SCRIPT_VERSION"; then
        echo -e "${YELLOW}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
        echo -e "${YELLOW}  发现新版本${NC}"
        echo -e "${YELLOW}  当前版本: ${SCRIPT_VERSION}${NC}"
        echo -e "${YELLOW}  最新版本: ${REMOTE_VERSION}${NC}"
        echo -e "${YELLOW}  建议选择 [6] 更新脚本${NC}"
        echo -e "${YELLOW}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
        echo ""
    fi
}

# 显示菜单
show_menu() {
    clear
    load_update_channel
    
    # 检查服务状态
    if systemctl is-active --quiet $SERVICE_NAME 2>/dev/null; then
        STATUS="${GREEN}[运行中]${NC}"
    else
        STATUS="${RED}[已停止]${NC}"
    fi
    
    echo "========================================="
    echo "  TR Panel 管理脚本 v${SCRIPT_VERSION}"
    echo "  https://github.com/ShourGG/tr-panel-go"
    echo "========================================="
    echo -e "服务状态: $STATUS"
    echo ""
    
    # 检查脚本更新
    check_script_update
    
    echo -e "${YELLOW}系统要求：Linux x86_64，Ubuntu 24.04 或 Debian 12，启用 systemd。${NC}"
    echo -e "${BLUE}更新通道: ${UPDATE_CHANNEL}${NC}"
    echo ""
    echo "————————————————————————————————————————"
    echo "[0]: 下载并启动服务 (Download and start)"
    echo "————————————————————————————————————————"
    echo "[1]: 启动服务 (Start service)"
    echo "[2]: 停止服务 (Stop service)"
    echo "[3]: 重启服务 (Restart service)"
    echo "————————————————————————————————————————"
    echo "[4]: 更新面板 (Update panel)"
    echo "[5]: 强制更新 (Force update)"
    echo "[6]: 更新脚本 (Update script)"
    echo "————————————————————————————————————————"
    echo "[7]: 查看状态 (View status)"
    echo "[8]: 查看日志 (View logs)"
    echo "[9]: 修改端口 (Change port)"
    echo "[10]: 卸载面板 (Uninstall)"
    echo "————————————————————————————————————————"
    local mirror_name=$(echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f1)
    echo -e "[12]: 切换 GitHub 镜像 (当前: ${GREEN}${mirror_name}${NC})"
    echo -e "[13]: 切换更新通道 (当前: ${GREEN}${UPDATE_CHANNEL}${NC})"
    echo "[14]: 设置 Steam API Key (Set Steam Web API key)"
    echo "[11]: 退出脚本 (Exit)"
    echo "————————————————————————————————————————"
    echo ""
}

# 下载并启动
install_service() {
    local unit_file
    check_root
    validate_port
    check_install_requirements || return 1
    load_update_channel
    BACKUP_BINARY=""
    BACKUP_SERVICE=""
    BACKUP_CHANNEL=""
    ROLLBACK_CHANNEL_STATE=1
    CHANNEL_FILE_WAS_PRESENT=0
    echo -e "${GREEN}[1/6] 创建安装目录并保留现有数据...${NC}"
    mkdir -p "$INSTALL_DIR" "$INSTALL_DIR/rollback"
    cd "$INSTALL_DIR"

    if [ -f "$CHANNEL_FILE" ]; then
        CHANNEL_FILE_WAS_PRESENT=1
        BACKUP_CHANNEL="$INSTALL_DIR/rollback/update-channel.$(date +%Y%m%d_%H%M%S).bak"
        cp -f "$CHANNEL_FILE" "$BACKUP_CHANNEL"
    fi

    if ! get_latest_version; then
        print_missing_channel_release_error
        exit 1
    fi
    apply_version_channel "$VERSION"
    echo -e "${GREEN}[2/6] 下载 TR Panel ${VERSION}...${NC}"
    if ! download_release_binary "$VERSION" tr-panel.new; then
        exit 1
    fi

    # 新 service 不再写入 STEAM_API_KEY：在替换任何文件之前，先把旧 service 中手动添加的
    # 密钥迁移到 .env（面板各版本都会从工作目录读取 .env）。失败时不做任何替换，以免丢失密钥。
    unit_file=$(service_unit_file)
    if ! migrate_service_steam_api_key "$unit_file" "$(steam_api_key_env_file)"; then
        rm -f tr-panel.new tr-panel.new.sha256
        echo -e "${RED}错误: 无法把 service 中的 STEAM_API_KEY 迁移到 $(steam_api_key_env_file)，当前安装未被修改${NC}"
        exit 1
    fi

    echo -e "${GREEN}[3/6] 备份旧二进制并原子替换...${NC}"
    if [ -f tr-panel ]; then
        BACKUP_BINARY="$INSTALL_DIR/rollback/tr-panel.$(date +%Y%m%d_%H%M%S).bak"
        cp -f tr-panel "$BACKUP_BINARY"
    else
        BACKUP_BINARY=""
    fi
    if [ -f "$unit_file" ]; then
        BACKUP_SERVICE="$INSTALL_DIR/rollback/${SERVICE_NAME}.$(date +%Y%m%d_%H%M%S).service.bak"
        cp -f "$unit_file" "$BACKUP_SERVICE"
        # 旧 service 中可能仍有 STEAM_API_KEY 等密钥，备份只允许 root 读取。
        chmod 600 "$BACKUP_SERVICE"
    else
        BACKUP_SERVICE=""
    fi
    chmod +x tr-panel.new
    mv -f tr-panel.new tr-panel

    echo -e "${GREEN}[4/6] 创建 systemd 服务...${NC}"
    # 生成随机 JWT_SECRET（若服务文件已存在则复用旧密钥）
    EXISTING_SECRET=$(grep 'JWT_SECRET=' "$unit_file" 2>/dev/null | cut -d'"' -f2 | cut -d'=' -f2)
    if [ -n "$EXISTING_SECRET" ]; then
        JWT_SECRET="$EXISTING_SECRET"
    else
        JWT_SECRET=$(openssl rand -hex 32 2>/dev/null || cat /proc/sys/kernel/random/uuid | tr -d '-' | head -c 64)
    fi
    cat > "$unit_file" <<EOF
[Unit]
Description=TR Panel Go Service
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/tr-panel
Restart=always
RestartSec=10
Environment="PORT=$PORT"
Environment="JWT_SECRET=$JWT_SECRET"
Environment="UPDATE_CHANNEL=$UPDATE_CHANNEL"

[Install]
WantedBy=multi-user.target
EOF
    echo "$UPDATE_CHANNEL" > "$CHANNEL_FILE"

    echo -e "${GREEN}[5/6] 启动服务...${NC}"
    systemctl daemon-reload
    systemctl enable $SERVICE_NAME
    systemctl restart $SERVICE_NAME 2>/dev/null || systemctl start $SERVICE_NAME

    echo -e "${GREEN}[6/6] 等待服务健康...${NC}"
    if ! wait_for_service_health 20; then
        if ! rollback_install; then
            echo -e "${RED}错误: 面板服务启动失败，且旧版本回滚健康检查也失败${NC}"
        fi
        echo -e "${RED}错误: 面板服务启动失败，查看 journalctl -u ${SERVICE_NAME}${NC}"
        exit 1
    fi

    echo ""
    echo -e "${GREEN}=========================================${NC}"
    echo -e "${GREEN}  安装完成${NC}"
    echo -e "${GREEN}=========================================${NC}"
    echo ""
    # 公网 IP 仅用于展示；外网不可达时不能让已成功的安装返回失败。
    PUBLIC_IP=$(timeout 3 curl -s --max-time 3 ifconfig.me 2>/dev/null || timeout 3 curl -s --max-time 3 ip.sb 2>/dev/null || true)
    LOCAL_IP=$(hostname -I | awk '{print $1}')
    echo -e "内网访问: ${GREEN}http://${LOCAL_IP}:${PORT}${NC}"
    if [ -n "$PUBLIC_IP" ]; then
        echo -e "公网访问: ${GREEN}http://${PUBLIC_IP}:${PORT}${NC}"
    fi
    # 密钥也可能来自 drop-in 等外部来源（优先于 .env），此时不提示。
    if ! env_file_has_steam_api_key "$(steam_api_key_env_file)" && ! panel_process_has_external_steam_api_key; then
        echo ""
        echo -e "${BLUE}提示: 创意工坊在线搜索需要你自己的 Steam Web API Key（可选），可在脚本菜单 [14] 中设置；不配置也能按工坊 ID 安装模组。${NC}"
    fi
    echo ""
}

# 启动服务
start_service() {
    check_root
    systemctl start $SERVICE_NAME
    echo -e "${GREEN}服务已启动${NC}"
}

# 停止服务
stop_service() {
    check_root
    systemctl stop $SERVICE_NAME
    echo -e "${YELLOW}服务已停止${NC}"
}

# 重启服务
restart_service() {
    check_root
    systemctl restart $SERVICE_NAME
    echo -e "${GREEN}服务已重启${NC}"
}

# 更新面板
update_panel() {
    check_root
    check_install_requirements || return 1
    BACKUP_CHANNEL=""
    ROLLBACK_CHANNEL_STATE=0
    CHANNEL_FILE_WAS_PRESENT=0
    load_update_channel
    echo -e "${BLUE}当前更新通道: ${UPDATE_CHANNEL}${NC}"
    if ! get_latest_version; then
        print_missing_channel_release_error
        return 1
    fi
    apply_version_channel "$VERSION"
    local service_file
    local service_port
    service_file=$(service_unit_file)
    if [ ! -f "$INSTALL_DIR/tr-panel" ] || [ ! -f "$service_file" ]; then
        echo -e "${RED}错误: 未找到已安装的面板或 service，请先执行安装${NC}"
        return 1
    fi
    service_port=$(get_service_port "$service_file")
    if ! [[ "$service_port" =~ ^[0-9]+$ ]] || [ "$service_port" -lt 1 ] || [ "$service_port" -gt 65535 ]; then
        echo -e "${RED}错误: 当前 service 中的 PORT 无效，拒绝更新${NC}"
        return 1
    fi
    PORT="$service_port"
    echo -e "${GREEN}开始更新面板 ${VERSION}...${NC}"

    cd "$INSTALL_DIR"
    if ! download_release_binary "$VERSION" tr-panel.new; then
        rm -f tr-panel.new tr-panel.new.sha256
        echo -e "${RED}下载或校验失败，当前服务未被替换${NC}"
        return 1
    fi

    mkdir -p "$INSTALL_DIR/rollback"
    BACKUP_BINARY="$INSTALL_DIR/rollback/tr-panel.$(date +%Y%m%d_%H%M%S).bak"
    BACKUP_SERVICE="$INSTALL_DIR/rollback/${SERVICE_NAME}.$(date +%Y%m%d_%H%M%S).service.bak"
    cp -f tr-panel "$BACKUP_BINARY"
    cp -f "$service_file" "$BACKUP_SERVICE"
    # 旧 service 中可能仍有 STEAM_API_KEY 等密钥，备份只允许 root 读取。
    chmod 600 "$BACKUP_SERVICE"
    chmod +x tr-panel.new

    if ! systemctl stop "$SERVICE_NAME"; then
        rm -f tr-panel.new tr-panel.new.sha256
        echo -e "${RED}错误: 无法停止当前服务，已保留旧版本${NC}"
        return 1
    fi
    if ! mv -f tr-panel.new tr-panel; then
        rm -f tr-panel.new tr-panel.new.sha256
        systemctl start "$SERVICE_NAME" 2>/dev/null || true
        if wait_for_service_health 20 "$PORT"; then
            echo -e "${RED}错误: 替换二进制失败，旧版本服务已恢复${NC}"
        else
            echo -e "${RED}错误: 替换二进制失败，旧版本服务恢复失败${NC}"
        fi
        return 1
    fi

    systemctl daemon-reload
    systemctl start "$SERVICE_NAME" 2>/dev/null || true
    if wait_for_service_health 20 "$PORT"; then
        echo -e "${GREEN}更新完成，当前版本: ${VERSION}${NC}"
        return 0
    fi

    if rollback_install; then
        echo -e "${RED}新版本健康检查失败，已恢复旧版本${NC}"
    else
        echo -e "${RED}错误: 新版本健康检查失败，且旧版本恢复失败${NC}"
    fi
    return 1
}

# 强制更新
force_update() {
    check_root
    echo -e "${YELLOW}强制更新面板...${NC}"
    # 保留 data、rooms、servers、backups 和 JWT_SECRET；安装流程会原子替换二进制。
    install_service
}

# 更新脚本
update_script() {
    echo -e "${GREEN}更新脚本...${NC}"
    SCRIPT_URL="$(get_raw_url 'tr.sh')?nocache=$(date +%s)"
    echo -e "${BLUE}下载地址: ${SCRIPT_URL}${NC}"
    SCRIPT_PATH=$(realpath "$0")
    SCRIPT_TMP="${SCRIPT_PATH}.new"
    if download_file "$SCRIPT_URL" "$SCRIPT_TMP"; then
        chmod +x "$SCRIPT_TMP"
        mv -f "$SCRIPT_TMP" "$SCRIPT_PATH"
    else
        rm -f "$SCRIPT_TMP"
        echo -e "${RED}错误: 脚本下载失败，保留当前脚本${NC}"
        exit 1
    fi
    echo -e "${GREEN}脚本已更新至最新版本，请重新运行: $SCRIPT_PATH${NC}"
    exit 0
}

# 查看状态
view_status() {
    systemctl status $SERVICE_NAME
}

# 查看日志
view_logs() {
    journalctl -u $SERVICE_NAME -f
}

# 修改端口
change_port() {
    check_root
    echo -e "${YELLOW}当前端口: ${PORT}${NC}"
    echo ""
    read -p "请输入新端口 (1-65535): " NEW_PORT
    
    if ! [[ "$NEW_PORT" =~ ^[0-9]+$ ]] || [ "$NEW_PORT" -lt 1 ] || [ "$NEW_PORT" -gt 65535 ]; then
        echo -e "${RED}错误: 端口必须是 1-65535 之间的数字${NC}"
        return
    fi
    
    # 更新systemd服务配置
    sed -i "s/Environment=\"PORT=[0-9]*\"/Environment=\"PORT=${NEW_PORT}\"/" /etc/systemd/system/${SERVICE_NAME}.service
    
    # 更新脚本中的默认端口
    sed -i "s/^PORT=.*/PORT=${NEW_PORT}/" "$0"
    
    # 重启服务
    systemctl daemon-reload
    systemctl restart $SERVICE_NAME
    
    echo -e "${GREEN}端口已修改为: ${NEW_PORT}${NC}"
    echo -e "访问地址: ${GREEN}http://$(hostname -I | awk '{print $1}'):${NEW_PORT}${NC}"
    
    PORT=$NEW_PORT
}
# ────────── Steam Web API Key（创意工坊搜索） ──────────
# 密钥保存在 $INSTALL_DIR/.env，由面板通过 godotenv 从工作目录读取
# （每个由本脚本生成的 service 都设置了 WorkingDirectory=$INSTALL_DIR）。
# 不使用 systemd 的 EnvironmentFile=：它会覆盖 Environment=，若 .env 由
# .env.example 复制而来，会悄悄替换 service 中的 PORT 和 JWT_SECRET。
# godotenv 不覆盖进程环境中已存在的变量（空值也不覆盖），所以 service 或
# drop-in 中的 Environment="STEAM_API_KEY=..." 优先于 .env：重装时会迁移它，
# 菜单 [14] 会删除它（只删除单独设置 STEAM_API_KEY 的行；与其他变量写在同一行等
# 无法识别的设置只提示、不修改，以免删掉同一行的其他变量），并在重启后检查是否仍有外部来源覆盖 .env。
# 面板运行期间每次读取配置（config.Load：启动时，以及每次在线搜索等请求）都会重新执行
# godotenv.Load()，同样只补充进程中还没有的变量：进程中还没有 STEAM_API_KEY 时，写入 .env 的
# 密钥会在下一次在线搜索时自动生效，无需重启；一旦读取过（值为空也算），更换或清除都要重启面板后
# 才生效。菜单 [14] 不重启面板时按这个规则提示（见 running_panel_steam_api_key_state），只在能确认时
# 说"已经读取过"或"没有读取过"，否则两种情况都说明；重启后仍会覆盖 .env 的 systemd 设置
# （见 steam_api_key_override_after_restart）也会提示。
# 这些函数可能经由 `|| true` 或 `if !` 调用，此时 set -e 不生效，因此每一步都显式检查。
# 任何输出都不包含密钥本身。

steam_api_key_env_file() {
    printf '%s/.env' "$INSTALL_DIR"
}

service_unit_file() {
    printf '/etc/systemd/system/%s.service' "$SERVICE_NAME"
}

validate_steam_api_key() {
    [[ "${1:-}" =~ ^[0-9A-Fa-f]{32}$ ]]
}

# .env 中是否有非空的 STEAM_API_KEY（支持 export 前缀和引号）。
# .env 按字节处理（LC_ALL=C grep -a），见 write_env_steam_api_key。
env_file_has_steam_api_key() {
    local env_file="$1"
    [ -f "$env_file" ] || return 1
    LC_ALL=C grep -aEq "^[[:space:]]*(export[[:space:]]+)?STEAM_API_KEY[[:space:]]*=[[:space:]]*[\"']?[^[:space:]\"'#]" "$env_file"
}

# .env 中是否有 STEAM_API_KEY 行，值为空也算：godotenv 会把空值也设置到进程环境中。
env_file_sets_steam_api_key() {
    local env_file="$1"
    [ -f "$env_file" ] || return 1
    LC_ALL=C grep -aEq '^[[:space:]]*(export[[:space:]]+)?STEAM_API_KEY[[:space:]]*=' "$env_file"
}

# 原子替换 .env 中的 STEAM_API_KEY，保留其他所有行；KEY 为空表示清除。文件权限 600。
write_env_steam_api_key() {
    local env_file="$1" key="${2:-}"
    local env_dir tmp rc=0
    if [ -n "$key" ] && [[ "$key" == *[[:space:]]* ]]; then
        return 1
    fi
    if [ -z "$key" ] && [ ! -e "$env_file" ]; then
        return 0
    fi
    env_dir=$(dirname "$env_file")
    mkdir -p "$env_dir" || return 1
    # mktemp 以 0600 创建临时文件，写入密钥前不存在其他用户可读的窗口。
    tmp=$(mktemp "$env_dir/.env.XXXXXX") || return 1
    if [ -f "$env_file" ]; then
        # 按字节过滤：在 UTF-8 locale 下，GNU grep 会把含非 UTF-8 字节（如 GBK 注释）或 NUL 的
        # 文件当作二进制，悄悄丢掉这些行却仍返回 0；godotenv 按原始字节读取，这些行本来是有效的。
        LC_ALL=C grep -a -Ev '^[[:space:]]*(export[[:space:]]+)?STEAM_API_KEY[[:space:]]*=' "$env_file" > "$tmp" || rc=$?
        # grep 没有输出任何行时返回 1（例如文件只有密钥），这不是错误。
        if [ "$rc" -gt 1 ]; then
            rm -f "$tmp"
            return 1
        fi
    fi
    if [ -n "$key" ] && ! printf 'STEAM_API_KEY=%s\n' "$key" >> "$tmp"; then
        rm -f "$tmp"
        return 1
    fi
    if ! chmod 600 "$tmp" || ! mv -f "$tmp" "$env_file"; then
        rm -f "$tmp"
        return 1
    fi
}

# 只设置 STEAM_API_KEY 一个变量的 Environment= 行（值可为空）。systemd 允许 "=" 两侧有空格，
# 并会去掉词内成对的引号，因此以下写法都等价，都会被识别：
#   Environment="STEAM_API_KEY=V"   Environment='STEAM_API_KEY=V'   Environment=STEAM_API_KEY=V
#   Environment=STEAM_API_KEY="V"   Environment=STEAM_API_KEY='V'   Environment = "STEAM_API_KEY=V"
# 只有这种行可以整行迁移或删除；同一行中还有其他变量时，删除整行会丢失那些变量。
STEAM_API_KEY_UNIT_VALUE_RE="[^\"'[:space:]]*"
STEAM_API_KEY_UNIT_LINE_RE="^[[:space:]]*Environment[[:space:]]*=[[:space:]]*(\"STEAM_API_KEY=${STEAM_API_KEY_UNIT_VALUE_RE}\"|'STEAM_API_KEY=${STEAM_API_KEY_UNIT_VALUE_RE}'|STEAM_API_KEY=(\"${STEAM_API_KEY_UNIT_VALUE_RE}\"|'${STEAM_API_KEY_UNIT_VALUE_RE}'|${STEAM_API_KEY_UNIT_VALUE_RE}))[[:space:]]*\$"

# 输出 service 文件中单变量 STEAM_API_KEY 行的值（取最后一个非空值）。
# 只解析上面那种单变量行：这种行的值里没有引号和空白，去掉所有引号和空白后即为
# Environment=STEAM_API_KEY=V。
service_unit_steam_api_key() {
    local unit_file="$1"
    [ -f "$unit_file" ] || return 0
    sed -n -E "/${STEAM_API_KEY_UNIT_LINE_RE}/{s/[\"'[:space:]]//g;s/^Environment=STEAM_API_KEY=//;/./p;}" "$unit_file" | tail -n 1
}

# service 中是否有无法安全自动修改的 STEAM_API_KEY 设置，例如
# Environment="STEAM_API_KEY=..." "TZ=Asia/Shanghai"。只做匹配，不输出值。
service_unit_has_unmanaged_steam_api_key() {
    local unit_file="$1"
    [ -f "$unit_file" ] || return 1
    grep -E '^[[:space:]]*Environment[[:space:]]*=(.*[^A-Za-z0-9_])?STEAM_API_KEY=' "$unit_file" | grep -Evq "$STEAM_API_KEY_UNIT_LINE_RE"
}

# 输出 service 中所有 Environment= 行里 STEAM_API_KEY 的值（按出现顺序取最后一个非空值），
# 包括与其他变量写在同一行的设置，例如 Environment="JWT_SECRET=..." "STEAM_API_KEY=V"。
# 只供重装使用：service 随后会被整体重写，所以只取值、不修改这些行；菜单 [14] 不修改 service
# 的其余部分，仍只用 service_unit_steam_api_key。xargs 按 shell 的引号规则拆词，与 systemd
# 拆分 Environment= 的方式一致（相邻的引号部分合并为一个词，引号内的空格不拆分）；
# 引号不配对的行 systemd 会忽略，这里也跳过。值中不能有空白和引号（合法的密钥不含这些字符）。
service_unit_steam_api_key_any_line() {
    local unit_file="$1" line words word value="" key=""
    [ -f "$unit_file" ] || return 0
    while IFS= read -r line || [ -n "$line" ]; do
        [[ "$line" =~ ^[[:space:]]*Environment[[:space:]]*=(.*)$ ]] || continue
        words=$(printf '%s\n' "${BASH_REMATCH[1]}" | xargs -n 1 printf '%s\n' 2>/dev/null) || continue
        while IFS= read -r word; do
            case "$word" in
                STEAM_API_KEY=*) value="${word#STEAM_API_KEY=}" ;;
                *) continue ;;
            esac
            if [[ "$value" =~ ^[^[:space:]\"\']+$ ]]; then
                key="$value"
            fi
        done <<< "$words"
    done < "$unit_file"
    if [ -n "$key" ]; then
        printf '%s\n' "$key"
    fi
}

# 只删除单变量的 STEAM_API_KEY 行；其他行（包括与其他变量同行的设置）保持原样。
remove_service_unit_steam_api_key() {
    local unit_file="$1"
    [ -f "$unit_file" ] || return 0
    grep -Eq "$STEAM_API_KEY_UNIT_LINE_RE" "$unit_file" || return 0
    sed -i -E "/${STEAM_API_KEY_UNIT_LINE_RE}/d" "$unit_file"
}

# 重装时把 service 中的 STEAM_API_KEY 迁移到 .env。service 中的值是运行时实际生效的值，
# 所以它会替换 .env 中不同的旧值。service 随后会被整体重写，所以与其他变量写在同一行的
# 密钥也一并迁移（那些行留给重写处理，这里只删除单变量行）。先写 .env，成功后才删除
# service 中的行，任何一步失败都不会让密钥同时从两处消失。
migrate_service_steam_api_key() {
    local unit_file="$1" env_file="$2" unit_key
    unit_key=$(service_unit_steam_api_key_any_line "$unit_file")
    if [ -z "$unit_key" ]; then
        # 仍有取不出值的设置（例如引号不配对）：只提示，不输出值。重写 service 后它不再生效。
        if service_unit_has_unmanaged_steam_api_key "$unit_file"; then
            echo -e "${YELLOW}警告: ${unit_file} 中有无法识别格式的 STEAM_API_KEY 设置，无法自动迁移，重写 service 后将不再生效。旧 service 会备份到 ${INSTALL_DIR}/rollback/（权限 600）；如需在线搜索，请之后在菜单 [14] 中重新设置${NC}" >&2
        fi
        return 0
    fi
    write_env_steam_api_key "$env_file" "$unit_key" || return 1
    unit_key=""
    remove_service_unit_steam_api_key "$unit_file"
}

# /proc/<pid>/environ 只包含进程启动时的环境；面板通过 godotenv 读取的 .env 不会出现在其中。
# 因此在这里找到 STEAM_API_KEY，说明有外部来源（service 文件、drop-in、EnvironmentFile=、
# systemd 全局环境）覆盖 .env。
# 只做匹配，不输出值。
panel_process_has_external_steam_api_key() {
    local main_pid
    main_pid=$(systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || true)
    [[ "$main_pid" =~ ^[1-9][0-9]*$ ]] || return 1
    [ -r "/proc/$main_pid/environ" ] || return 1
    tr '\0' '\n' < "/proc/$main_pid/environ" | grep -q '^STEAM_API_KEY='
}

# 运行中的面板是否已经读取过 STEAM_API_KEY（值为空也算），用于说明不重启时修改何时生效。
# 必须在修改 .env 之前调用。只有能确认时才输出 absent 或 loaded：
#   absent  - 面板未运行；或启动环境中没有这个变量，且 .env 自面板启动以来没有改过、其中也没有
#             STEAM_API_KEY 行（.env 不存在时看安装目录：目录自启动以来没有变化，说明 .env 期间
#             从未存在过）。新密钥会在下一次在线搜索时自动生效
#   loaded  - 启动环境中有这个变量（外部来源），或 .env 中的 STEAM_API_KEY 行在面板启动前就已存在、
#             之后没有改过（启动时的 config.Load 已经读取了它）。更换或清除要重启面板后才生效
#   unknown - .env（或手动删除 .env 后的安装目录）在面板启动后改过，期间可能读取过密钥；
#             或无法确定面板启动时间
running_panel_steam_api_key_state() {
    local env_file="$1" main_pid now uptime mtime reference
    main_pid=$(systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || true)
    if ! [[ "$main_pid" =~ ^[1-9][0-9]*$ ]]; then
        echo absent
        return 0
    fi
    if panel_process_has_external_steam_api_key; then
        echo loaded
        return 0
    fi
    reference="$env_file"
    [ -e "$env_file" ] || reference=$(dirname "$env_file")
    # 先取当前时间再取运行时长，估算的启动时间只会偏早；再留 2 秒抵消秒级取整。
    now=$(date +%s)
    uptime=$(ps -o etimes= -p "$main_pid" 2>/dev/null | tr -d '[:space:]')
    mtime=$(stat -L -c %Y "$reference" 2>/dev/null)
    if ! [[ "$now" =~ ^[0-9]+$ && "$uptime" =~ ^[0-9]+$ && "$mtime" =~ ^[0-9]+$ ]] ||
        [ "$mtime" -gt $((now - uptime - 2)) ]; then
        echo unknown
    elif env_file_sets_steam_api_key "$env_file"; then
        echo loaded
    else
        echo absent
    fi
}

# 输出重启面板后仍会给面板进程设置 STEAM_API_KEY、从而覆盖 .env 的 systemd 来源（只输出来源，
# 不输出值）；没有则不输出。必须在 daemon-reload 之后调用：此时 service 文件中本脚本能管理的行
# 已经删除，剩下的是无法自动修改的行（例如与其他变量写在同一行）、drop-in、EnvironmentFile=
# 和 systemd 全局环境。
steam_api_key_override_after_restart() {
    local unit_file="$1" env_file="$2" sources=() file joined=""
    if service_unit_has_unmanaged_steam_api_key "$unit_file" ||
        systemctl show -p Environment --value "$SERVICE_NAME" 2>/dev/null | grep -Eq '(^|[[:space:]"])STEAM_API_KEY='; then
        sources+=("service 文件或 drop-in 中的 Environment=")
    fi
    while IFS= read -r file; do
        file="${file%% (ignore_errors=*}"
        file="${file#-}"
        [ -n "$file" ] && [ -r "$file" ] || continue
        # 用户自己把 .env 配成 EnvironmentFile= 时，它不是覆盖 .env 的来源。
        [ -e "$env_file" ] && [ "$file" -ef "$env_file" ] && continue
        if LC_ALL=C grep -aEq '^[[:space:]]*(export[[:space:]]+)?STEAM_API_KEY[[:space:]]*=' "$file"; then
            sources+=("EnvironmentFile=${file}")
        fi
    done < <(systemctl show -p EnvironmentFiles --value "$SERVICE_NAME" 2>/dev/null || true)
    if systemctl show-environment 2>/dev/null | grep -q '^STEAM_API_KEY='; then
        sources+=("systemd 全局环境（systemctl show-environment）")
    fi
    [ "${#sources[@]}" -gt 0 ] || return 0
    for file in "${sources[@]}"; do
        joined="${joined:+${joined}、}${file}"
    done
    [ -z "$joined" ] || printf '%s\n' "$joined"
}

# 不重启面板时，说明刚保存（set）或清除（clear）的设置何时生效。STATE 见 running_panel_steam_api_key_state；
# OVERRIDE 是 steam_api_key_override_after_restart 的输出，非空时重启也不会让 .env 中的设置生效。
steam_api_key_change_pending_message() {
    local action="$1" state="$2" override="${3:-}"
    local restart_hint="（例如在房间空闲时选择菜单 [3] 重启服务）"
    if [ -n "$override" ]; then
        case "$action/$state" in
            set/absent)
                echo "面板未重启。新密钥会在下一次在线搜索时生效，但只到面板下次重启为止：重启后 ${override} 中的 STEAM_API_KEY 优先于 .env。" ;;
            set/*)
                echo "面板未重启。${override} 中的 STEAM_API_KEY 优先于 .env：面板重启后使用的也是那里的值，而不是刚保存的新密钥。" ;;
            *)
                echo "面板未重启。${override} 中的 STEAM_API_KEY 优先于 .env：即使重启面板，在线搜索仍会使用那里的密钥。" ;;
        esac
        return 0
    fi
    case "$action/$state" in
        set/absent)
            echo "面板未重启。运行中的面板尚未读取过 STEAM_API_KEY，新密钥会在下一次在线搜索时自动生效，无需重启。" ;;
        set/loaded)
            echo "面板未重启。运行中的面板已经读取过 STEAM_API_KEY，重启前会继续使用旧的设置；新密钥在下次重启面板后生效${restart_hint}。" ;;
        set/*)
            echo "面板未重启。无法确认运行中的面板是否已经读取过 STEAM_API_KEY：如果没有，新密钥会在下一次在线搜索时自动生效；如果读取过，新密钥在下次重启面板后生效${restart_hint}。" ;;
        clear/absent)
            echo "面板未重启。运行中的面板尚未读取过 STEAM_API_KEY，清除已生效，无需重启。" ;;
        clear/loaded)
            echo "面板未重启。运行中的面板已经读取过 STEAM_API_KEY，重启前会继续使用旧密钥；清除在下次重启面板后生效${restart_hint}。" ;;
        *)
            echo "面板未重启。无法确认运行中的面板是否已经读取过 STEAM_API_KEY：如果读取过，重启前它会继续使用旧密钥，清除在下次重启面板后生效${restart_hint}。" ;;
    esac
}

# 游戏房间、插件服、SteamCMD 下载等都是面板用 exec.Command 直接启动的子进程，与面板在同一个
# systemd cgroup 中。本脚本生成的 service 没有设置 KillMode=，即默认的 control-group：
# systemctl restart/stop 会终止该 cgroup 中的所有进程。面板启动时不会接管旧进程，也不会自动启动房间。
PANEL_CGROUP_FS_ROOT="/sys/fs/cgroup"

# 输出面板 service 的 cgroup 中除主进程外的进程数，即重启面板时会被一并停止的进程数。
# 面板未运行时输出 0；无法读取 cgroup 时不输出任何内容，调用方按“可能有”处理。
panel_service_child_process_count() {
    local main_pid cgroup procs_file pid count=0
    main_pid=$(systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || true)
    if ! [[ "$main_pid" =~ ^[1-9][0-9]*$ ]]; then
        echo 0
        return 0
    fi
    cgroup=$(systemctl show -p ControlGroup --value "$SERVICE_NAME" 2>/dev/null || true)
    [[ "$cgroup" == /* ]] || return 0
    # 依次尝试 cgroup v2、hybrid 的 unified 层级和 v1 的 systemd 层级。
    for procs_file in "$PANEL_CGROUP_FS_ROOT$cgroup/cgroup.procs" \
        "$PANEL_CGROUP_FS_ROOT/unified$cgroup/cgroup.procs" \
        "$PANEL_CGROUP_FS_ROOT/systemd$cgroup/cgroup.procs"; do
        [ -r "$procs_file" ] || continue
        while read -r pid; do
            if [[ "$pid" =~ ^[0-9]+$ ]] && [ "$pid" != "$main_pid" ]; then
                count=$((count + 1))
            fi
        done < "$procs_file"
        echo "$count"
        return 0
    done
}

# 重启会停止面板启动的所有进程。检测到这类进程或无法确认时先询问，默认不重启；返回 0 表示可以重启。
# 可选的 NOTE 在询问前显示（例如说明本次修改无需重启即可生效）。
confirm_panel_restart_with_running_rooms() {
    local note="${1:-}" running confirm=""
    running=$(panel_service_child_process_count)
    if [ "$running" = 0 ]; then
        return 0
    fi
    if [ -n "$running" ]; then
        echo -e "${YELLOW}注意: 面板当前有 ${running} 个由它启动的进程在运行（游戏房间、插件服或进行中的模组下载等）。重启面板会同时停止它们，在线玩家会断开连接，面板重启后也不会自动启动房间。${NC}"
    else
        echo -e "${YELLOW}注意: 无法确认面板是否有运行中的房间。如果有，重启面板会同时停止它们，在线玩家会断开连接，面板重启后也不会自动启动房间。${NC}"
    fi
    if [ -n "$note" ]; then
        echo -e "${GREEN}${note}${NC}"
    fi
    read -r -p "现在重启面板吗？[y/N]: " confirm || confirm=""
    case "$confirm" in
        y|Y|yes|YES|Yes) return 0 ;;
    esac
    return 1
}

# ACTION 为 set 或 clear；STATE 是修改 .env 之前 running_panel_steam_api_key_state 的结果。
restart_panel_after_steam_api_key_change() {
    local unit_file="$1" action="$2" state="$3" health_port note="" color="$YELLOW" override=""
    if [ ! -f "$unit_file" ]; then
        if [ "$action" = clear ]; then
            echo -e "${YELLOW}面板服务尚未安装，无需重启${NC}"
        else
            echo -e "${YELLOW}面板服务尚未安装，密钥会在安装并启动面板后生效${NC}"
        fi
        return 0
    fi
    # 先 daemon-reload：即使暂不重启，下次重启也会用到已移除 STEAM_API_KEY 的 service。
    systemctl daemon-reload 2>/dev/null || true
    if [ "$action/$state" = set/absent ]; then
        note="新密钥无需重启即可生效：运行中的面板会在下一次在线搜索时读取它。"
    fi
    if ! confirm_panel_restart_with_running_rooms "$note"; then
        override=$(steam_api_key_override_after_restart "$unit_file" "$(steam_api_key_env_file)")
        [ "$state" = absent ] && [ -z "$override" ] && color="$GREEN"
        echo -e "${color}$(steam_api_key_change_pending_message "$action" "$state" "$override")${NC}"
        if [ -n "$override" ]; then
            echo -e "${YELLOW}警告: 请从上述来源中删除 STEAM_API_KEY（查看：systemctl cat ${SERVICE_NAME}、systemctl show-environment），执行 systemctl daemon-reload 后再重启面板，.env 中的设置才会生效。${NC}"
        fi
        return 0
    fi
    echo -e "${GREEN}正在重启面板...${NC}"
    if ! systemctl restart "$SERVICE_NAME"; then
        echo -e "${RED}错误: 面板重启失败，请查看 journalctl -u ${SERVICE_NAME}${NC}"
        return 1
    fi
    health_port=$(get_service_port "$unit_file")
    if ! wait_for_service_health 20 "${health_port:-$PORT}"; then
        echo -e "${RED}错误: 面板重启后健康检查未通过，请查看 journalctl -u ${SERVICE_NAME}${NC}"
        return 1
    fi
    if panel_process_has_external_steam_api_key; then
        echo -e "${YELLOW}警告: 面板已重启，但其启动环境中仍有 STEAM_API_KEY（来自 service 文件、drop-in、EnvironmentFile= 或 systemd 全局环境），它会覆盖 .env 中的设置。请检查 systemctl cat ${SERVICE_NAME} 和 systemctl show-environment。${NC}"
        return 0
    fi
    echo -e "${GREEN}面板已重启，新配置已生效${NC}"
}

# 设置或清除 Steam Web API Key
configure_steam_api_key() {
    check_root
    local env_file unit_file choice key="" unit_has_key=0 unit_unmanaged=0 action key_state
    env_file=$(steam_api_key_env_file)
    unit_file=$(service_unit_file)
    [ -n "$(service_unit_steam_api_key "$unit_file")" ] && unit_has_key=1
    service_unit_has_unmanaged_steam_api_key "$unit_file" && unit_unmanaged=1

    echo "========== Steam Web API Key（创意工坊搜索，可选） =========="
    echo "密钥是可选的：只有创意工坊在线搜索需要你自己的密钥；不配置也能按工坊 ID 安装模组（SteamCMD 匿名下载）。"
    echo "申请免费，但 Steam 受限账号（在 Steam 商店累计消费不足 5 美元）不能申请。"
    echo "申请地址: https://steamcommunity.com/dev/apikey"
    echo "保存位置: ${env_file}（权限 600，面板更新/重装不会覆盖）"
    if env_file_has_steam_api_key "$env_file"; then
        echo -e "当前状态: ${GREEN}已配置${NC}"
    elif [ "$unit_has_key" = 1 ]; then
        echo -e "当前状态: ${GREEN}已配置（在 service 文件中）${NC}"
    elif [ "$unit_unmanaged" = 1 ]; then
        echo -e "当前状态: ${YELLOW}service 文件中有 STEAM_API_KEY 设置（无法自动修改）${NC}"
    else
        echo -e "当前状态: ${YELLOW}未配置${NC}"
    fi
    if [ "$unit_has_key" = 1 ]; then
        echo -e "${YELLOW}注意: ${unit_file} 中设置了 STEAM_API_KEY，它优先于 .env；保存或清除时会把它从 service 中移除${NC}"
    fi
    if [ "$unit_unmanaged" = 1 ]; then
        echo -e "${YELLOW}注意: ${unit_file} 中有无法识别格式的 STEAM_API_KEY 设置（例如与其他变量写在同一行），它优先于 .env。为避免误删同一行的其他设置，本菜单不会修改这一行；请手动从该行删除 STEAM_API_KEY，然后执行 systemctl daemon-reload 并重启面板${NC}"
    fi
    echo ""
    echo "[1] 设置或替换密钥"
    echo "[2] 清除密钥"
    echo "[直接回车] 返回"
    read -r -p "请选择: " choice || choice=""

    case "$choice" in
        1)
            read -r -s -p "请粘贴 32 位 Steam Web API Key（输入内容不会显示）: " key || key=""
            echo ""
            key="${key//[[:space:]]/}"
            if ! validate_steam_api_key "$key"; then
                unset key
                echo -e "${RED}错误: 密钥格式无效，应为 32 位十六进制字符（0-9、A-F）。未做任何修改。${NC}"
                return 0
            fi
            action=set
            key_state=$(running_panel_steam_api_key_state "$env_file")
            if ! write_env_steam_api_key "$env_file" "$key"; then
                unset key
                echo -e "${RED}错误: 无法写入 ${env_file}，未做任何修改，面板未重启${NC}"
                return 1
            fi
            unset key
            echo -e "${GREEN}密钥已保存到 ${env_file}${NC}"
            ;;
        2)
            if ! env_file_has_steam_api_key "$env_file" && [ "$unit_has_key" = 0 ]; then
                if [ "$unit_unmanaged" = 1 ]; then
                    echo -e "${YELLOW}.env 中没有密钥，未做任何修改；service 文件中的 STEAM_API_KEY 需要按上面的说明手动移除${NC}"
                else
                    echo "当前未配置密钥，无需清除"
                fi
                return 0
            fi
            action=clear
            key_state=$(running_panel_steam_api_key_state "$env_file")
            if ! write_env_steam_api_key "$env_file" ""; then
                echo -e "${RED}错误: 无法更新 ${env_file}，未做任何修改，面板未重启${NC}"
                return 1
            fi
            echo -e "${GREEN}已从 ${env_file} 清除密钥${NC}"
            ;;
        "")
            return 0
            ;;
        *)
            echo -e "${RED}无效选择${NC}"
            return 0
            ;;
    esac

    # .env 已写入成功，才移除 service 中优先级更高的旧值。
    if ! remove_service_unit_steam_api_key "$unit_file"; then
        echo -e "${RED}错误: 无法从 ${unit_file} 移除 STEAM_API_KEY，它仍会覆盖 .env；面板未重启${NC}"
        return 1
    fi
    restart_panel_after_steam_api_key_change "$unit_file" "$action" "$key_state"
}

# 卸载面板
uninstall() {
    check_root
    echo -e "${RED}确认卸载 TR Panel? (y/n)${NC}"
    read -r confirm
    if [ "$confirm" = "y" ]; then
        systemctl stop $SERVICE_NAME
        systemctl disable $SERVICE_NAME
        rm -f /etc/systemd/system/${SERVICE_NAME}.service
        rm -rf $INSTALL_DIR
        systemctl daemon-reload
        echo -e "${GREEN}卸载完成${NC}"
    fi
}

# 被 source 时（例如 tools/test-tr-steam-api-key.sh）只加载上面的函数，不进入安装流程或菜单。
# bash tr.sh、curl ... | bash 和 bash <(...) 都会继续执行下面的主流程。
if [[ "${BASH_SOURCE[0]:-$0}" != "$0" ]]; then
    return 0
fi

# 非交互初始化与安装
if [ "${1:-}" = "--init" ] || [ "${1:-}" = "--install" ] || [ "${TR_PANEL_AUTO_INSTALL:-}" = "1" ]; then
    init_mode=0
    init_check=0
    init_steamcmd_deps=0
    [ "${1:-}" = "--init" ] && init_mode=1
    shift || true
    while [ "$#" -gt 0 ]; do
        case "$1" in
            --check|--steamcmd-deps)
                if [ "$init_mode" -ne 1 ]; then
                    printf '%s 仅用于 --init。\n' "$1" >&2
                    exit 2
                fi
                if [ "$1" = "--check" ]; then
                    init_check=1
                else
                    init_steamcmd_deps=1
                fi
                shift
                ;;
            --port)
                if [ "$#" -lt 2 ]; then
                    echo -e "${RED}错误: --port 需要一个端口值${NC}"
                    exit 2
                fi
                PORT="$2"
                shift 2
                ;;
            --port=*)
                PORT="${1#*=}"
                shift
                ;;
            --version)
                if [ "$#" -lt 2 ]; then
                    echo -e "${RED}错误: --version 需要一个版本标签${NC}"
                    exit 2
                fi
                VERSION_OVERRIDE="$2"
                shift 2
                ;;
            --version=*)
                VERSION_OVERRIDE="${1#*=}"
                shift
                ;;
            --channel)
                if [ "$#" -lt 2 ]; then
                    echo -e "${RED}错误: --channel 需要 stable 或 dev${NC}"
                    exit 2
                fi
                CHANNEL_OVERRIDE=$(normalize_update_channel "$2")
                shift 2
                ;;
            --channel=*)
                CHANNEL_OVERRIDE=$(normalize_update_channel "${1#*=}")
                shift
                ;;
            --mirror=*)
                MIRROR_IDX="${1#*=}"
                if ! validate_mirror_index "$MIRROR_IDX"; then
                    echo -e "${RED}错误: 无效的镜像索引${NC}"
                    exit 2
                fi
                shift
                ;;
            *)
                echo -e "${RED}未知参数: $1${NC}"
                exit 2
                ;;
        esac
    done
    if [ "$init_mode" = 1 ]; then
        initialize_server "$init_check" "$init_steamcmd_deps"
        exit $?
    fi
    install_service
    exit $?
fi

# 主循环
while true; do
    show_menu
    read -p "请输入选择 (Please enter your selection) [0-14]: " choice
    
    case $choice in
        0)
            install_service
            read -p "按回车键继续..."
            ;;
        1)
            start_service
            read -p "按回车键继续..."
            ;;
        2)
            stop_service
            read -p "按回车键继续..."
            ;;
        3)
            restart_service
            read -p "按回车键继续..."
            ;;
        4)
            update_panel
            read -p "按回车键继续..."
            ;;
        5)
            force_update
            read -p "按回车键继续..."
            ;;
        6)
            update_script
            ;;
        7)
            view_status
            read -p "按回车键继续..."
            ;;
        8)
            view_logs
            ;;
        9)
            change_port
            read -p "按回车键继续..."
            ;;
        10)
            uninstall
            read -p "按回车键继续..."
            ;;
        11)
            echo -e "${GREEN}退出脚本${NC}"
            exit 0
            ;;
        12)
            select_mirror
            read -p "按回车键继续..."
            ;;
        13)
            select_update_channel
            read -p "按回车键继续..."
            ;;
        14)
            configure_steam_api_key || true
            read -p "按回车键继续..."
            ;;
        *)
            echo -e "${RED}无效选择${NC}"
            read -p "按回车键继续..."
            ;;
    esac
done
