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
SCRIPT_VERSION="1.5.2"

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
        cp -f "$BACKUP_SERVICE" "/etc/systemd/system/${SERVICE_NAME}.service"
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
        rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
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
    echo "[11]: 退出脚本 (Exit)"
    echo "————————————————————————————————————————"
    echo ""
}

# 下载并启动
install_service() {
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

    echo -e "${GREEN}[3/6] 备份旧二进制并原子替换...${NC}"
    if [ -f tr-panel ]; then
        BACKUP_BINARY="$INSTALL_DIR/rollback/tr-panel.$(date +%Y%m%d_%H%M%S).bak"
        cp -f tr-panel "$BACKUP_BINARY"
    else
        BACKUP_BINARY=""
    fi
    if [ -f "/etc/systemd/system/${SERVICE_NAME}.service" ]; then
        BACKUP_SERVICE="$INSTALL_DIR/rollback/${SERVICE_NAME}.$(date +%Y%m%d_%H%M%S).service.bak"
        cp -f "/etc/systemd/system/${SERVICE_NAME}.service" "$BACKUP_SERVICE"
    else
        BACKUP_SERVICE=""
    fi
    chmod +x tr-panel.new
    mv -f tr-panel.new tr-panel

    echo -e "${GREEN}[4/6] 创建 systemd 服务...${NC}"
    # 生成随机 JWT_SECRET（若服务文件已存在则复用旧密钥）
    EXISTING_SECRET=$(grep 'JWT_SECRET=' /etc/systemd/system/${SERVICE_NAME}.service 2>/dev/null | cut -d'"' -f2 | cut -d'=' -f2)
    if [ -n "$EXISTING_SECRET" ]; then
        JWT_SECRET="$EXISTING_SECRET"
    else
        JWT_SECRET=$(openssl rand -hex 32 2>/dev/null || cat /proc/sys/kernel/random/uuid | tr -d '-' | head -c 64)
    fi
    cat > /etc/systemd/system/${SERVICE_NAME}.service <<EOF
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
    local service_file="/etc/systemd/system/${SERVICE_NAME}.service"
    local service_port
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
    read -p "请输入选择 (Please enter your selection) [0-13]: " choice
    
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
        *)
            echo -e "${RED}无效选择${NC}"
            read -p "按回车键继续..."
            ;;
    esac
done
