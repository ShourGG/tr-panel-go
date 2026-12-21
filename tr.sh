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
# --port 明确指定端口时为 1。否则安装和重装（[0]、[5]、--install）沿用现有 service 中的 PORT，
# 不会把非默认端口上的面板悄悄移到上面的默认端口（见 resolve_install_port）。
PORT_FROM_CLI=0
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
# SHA256SUMS 先直连 GitHub 获取（见 fetch_release_checksum）：文件很小，用较短的时限，GitHub 不通时尽快改用镜像。
GITHUB_DIRECT_DOWNLOAD="https://github.com"
CHECKSUM_DIRECT_TIMEOUT=15
CHECKSUM_DIRECT_RETRIES=1
# 菜单 [6] 先直连 raw.githubusercontent.com 获取 tr.sh（见 install_script_update），同样用较短的时限。
GITHUB_DIRECT_RAW="https://raw.githubusercontent.com"
SCRIPT_DIRECT_TIMEOUT=30
SCRIPT_DIRECT_RETRIES=1
# get_latest_version 先直接查询 api.github.com（不经镜像，时限 LOOKUP_DIRECT_TIMEOUT 秒），GitHub 不可用时才查询镜像。
GITHUB_DIRECT_API="https://api.github.com"
LOOKUP_DIRECT_TIMEOUT=10
# get_latest_version 查询版本时实际应答的来源：github（api.github.com 直接应答）或镜像索引；
# --version 指定版本时为空（没有查询）。
RELEASE_LOOKUP_MIRROR_IDX=""
# 下载大小上限（与面板内升级相同）：无尽的响应不能写满存放世界和备份的磁盘。见 download_file。
RELEASE_BINARY_MAX_BYTES=$((256 * 1024 * 1024))
RELEASE_CHECKSUMS_MAX_BYTES=$((64 * 1024))
SCRIPT_MAX_BYTES=$((4 * 1024 * 1024))
# download_file 最近一次下载的 HTTP 状态码（只有 curl 提供；没有收到响应时为空或 000）。
DOWNLOAD_HTTP_STATUS=""
RELEASE_CHECKSUM=""
RELEASE_CHECKSUM_SOURCE=""
# download_release_binary 期间各下载源交付的二进制：RELEASE_BINARY_DELIVERED[镜像索引] 是其 SHA-256，
# 下载失败时为 "-"。换用下一份 SHA256SUMS 时据此跳过已知不一致或下载失败的源，不再重复下载。
RELEASE_BINARY_DELIVERED=()
# 代理可能先返回 Content-Length 后长时间不发送正文；低速保护让脚本及时切换下一个源。
DOWNLOAD_SPEED_LIMIT=1
DOWNLOAD_SPEED_TIME=20

validate_version_tag() {
    [[ "${1:-}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]
}

validate_mirror_index() {
    [[ "${1:-}" =~ ^[0-9]+$ ]] && [ "$1" -ge 0 ] && [ "$1" -lt "${#MIRRORS[@]}" ]
}

get_mirror_raw()      { echo "${MIRRORS[$MIRROR_IDX]}" | cut -d'|' -f4; }

# mirror_field IDX FIELD：镜像 IDX 的第 FIELD 列（1 名称、2 API 前缀、3 下载前缀、4 Raw 前缀）。
mirror_field() { echo "${MIRRORS[$1]}" | cut -d'|' -f"$2"; }

# url_host URL：URL 的主机名（小写，不含端口）。
url_host() {
    printf '%s\n' "$1" | sed -E 's~^[A-Za-z][A-Za-z0-9+.-]*://([^/?#@]*@)?(\[[^]]*\]|[^/?#:]*).*~\2~' | tr '[:upper:]' '[:lower:]'
}

# 镜像 IDX 的下载前缀就是 GitHub 本身（GitHub 官方直连）时返回 0。
mirror_is_github() {
    [ "$(mirror_field "$1" 3)" = "$GITHUB_DIRECT_DOWNLOAD" ]
}

# 镜像 IDX 的 Raw 前缀就是 raw.githubusercontent.com 本身时返回 0。
mirror_raw_is_github() {
    [ "$(mirror_field "$1" 4)" = "$GITHUB_DIRECT_RAW" ]
}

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
        echo -e "${YELLOW}当前机器将跟踪开发预发布与正式版本中的最新版本${NC}"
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

# 版本顺序（select_release_tag_awk 与 release_version_gt 共用，与 python3 分支一致）：parse_tag 把
# vX.Y.Z[-标签[.N]] 拆成 (X, Y, Z, 是否正式版, 标签, N)，is_newer 依次比较：正式版高于同号预发布，
# 预发布先比标签名，再按 .N 的数字比较（dev.10 > dev.9）。不符合该格式的 tag 由 parse_tag 返回 0。
RELEASE_VERSION_AWK='
function parse_tag(tag, v,    dash, base, pre, dot, parts) {
    if (tag !~ /^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9]+)?)?$/) return 0
    dash = index(tag, "-")
    if (dash) {
        base = substr(tag, 2, dash - 2)
        pre = substr(tag, dash + 1)
    } else {
        base = substr(tag, 2)
        pre = ""
    }
    split(base, parts, "[.]")
    v[1] = parts[1] + 0; v[2] = parts[2] + 0; v[3] = parts[3] + 0
    if (pre == "") {
        v[4] = 1; v[5] = ""; v[6] = -1
    } else {
        v[4] = 0
        dot = index(pre, ".")
        if (dot) {
            v[5] = substr(pre, 1, dot - 1); v[6] = substr(pre, dot + 1) + 0
        } else {
            v[5] = pre; v[6] = -1
        }
    }
    return 1
}
function is_newer(a, b,    i) {
    for (i = 1; i <= 4; i++) if (a[i] != b[i]) return (a[i] > b[i])
    if (a[5] != b[5]) return (a[5] > b[5])
    return (a[6] > b[6])
}
'

# 从 Releases API 返回的 JSON（标准输入）中选出通道对应的 release tag，打印到标准输出。
# dev：/releases 列表里所有非草稿版本（预发布与正式版）中语义版本最高者，
#      例如 v1.5.6 > v1.5.6-dev.3 > v1.5.3-dev.3，dev.N 按数字比较；
# stable：/releases/latest 返回的单个非草稿、非预发布版本。
# 优先用 python3 解析；没有 python3 或它无法运行时退回 awk。
select_release_tag() {
    local channel="$1"
    local response
    response=$(cat)
    if command -v python3 >/dev/null 2>&1 &&
        printf '%s' "$response" | select_release_tag_python "$channel"; then
        return 0
    fi
    printf '%s\n' "$response" | select_release_tag_awk "$channel"
}

select_release_tag_python() {
    python3 -c '
import json, re, sys
channel = sys.argv[1]
data = json.load(sys.stdin.buffer)
if channel != "dev":
    if isinstance(data, dict) and not data.get("draft") and not data.get("prerelease"):
        print(data.get("tag_name", ""))
    sys.exit(0)
pattern = re.compile(r"v([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z-]+)(?:\.([0-9]+))?)?")
best = None
for item in data if isinstance(data, list) else []:
    if not isinstance(item, dict) or item.get("draft"):
        continue
    tag = item.get("tag_name")
    match = pattern.fullmatch(tag) if isinstance(tag, str) else None
    if not match:
        continue
    major, minor, patch, label, number = match.groups()
    # 正式版高于同版本号的预发布；预发布先比标签名，再按 .N 的数字比较。
    key = (int(major), int(minor), int(patch), label is None, label or "", -1 if number is None else int(number))
    if best is None or key > best[0]:
        best = (key, tag)
if best:
    print(best[1])
' "$1" 2>/dev/null
}

select_release_tag_awk() {
    local channel="$1"
    local response
    response=$(cat)
    if [ "$channel" != "dev" ]; then
        [[ "$response" =~ ^[[:space:]]*\{ ]] || return 1
        if printf '%s\n' "$response" | grep -qE '"(draft|prerelease)"[[:space:]]*:[[:space:]]*true'; then
            return 1
        fi
        printf '%s\n' "$response" |
            grep -oE '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' |
            head -n 1 | cut -d'"' -f4
        return 0
    fi
    # GitHub 每条 Release 内依次出现 tag_name、draft、prerelease；先按这些键断行（键也可能紧跟在 { 之后），
    # 再在每条 Release 的 prerelease 处比较版本，与 python3 分支的排序规则一致。
    printf '%s\n' "$response" |
        sed -E 's/([,{])[[:space:]]*("(tag_name|draft|prerelease)"[[:space:]]*:)/\1\n\2/g' |
        awk "$RELEASE_VERSION_AWK"'
        /"tag_name"[[:space:]]*:/ {split($0, fields, "\""); tag = fields[4]}
        /"draft"[[:space:]]*:[[:space:]]*true/ {draft = 1}
        /"prerelease"[[:space:]]*:/ {
            if (tag != "" && !draft && parse_tag(tag, candidate) && (best == "" || is_newer(candidate, top))) {
                best = tag
                for (i = 1; i <= 6; i++) top[i] = candidate[i]
            }
            tag = ""; draft = 0
        }
        END {if (best != "") print best}
    '
}

# query_release_tag API_BASE [MAX_TIME]：从 API_BASE（api.github.com 或镜像的 API 前缀）查询当前通道的版本号。
query_release_tag() {
    local api_base="$1"
    local max_time="${2:-15}"
    local endpoint="releases/latest"
    local response
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        endpoint="releases?per_page=20"
    fi
    response=$(curl -fsSL --connect-timeout 5 --max-time "$max_time" \
        "${api_base}/repos/ShourGG/tr-panel-go/${endpoint}" 2>/dev/null) || return 1
    printf '%s' "$response" | select_release_tag "$UPDATE_CHANNEL"
}

# release_tag_fits_channel TAG：TAG 是合法的 release tag 且属于当前通道时返回 0。
# stable 只接受正式版；dev 接受预发布与正式版中较新的那个（select_release_tag 已选出）。
release_tag_fits_channel() {
    validate_version_tag "$1" || return 1
    if [ "$UPDATE_CHANNEL" = "stable" ] && version_is_prerelease "$1"; then
        return 1
    fi
    return 0
}

# 查询当前通道的最新版本，放进 VERSION。先直接查询 api.github.com（时限 LOOKUP_DIRECT_TIMEOUT 秒）：GitHub 给出的
# 版本号不排除任何镜像提供校验值。GitHub 不可用时才依次查询镜像（当前所选的优先）。镜像可以宣布任意版本号，所以
# 记下是谁应答的（RELEASE_LOOKUP_MIRROR_IDX），download_release_binary 不会再向它要校验值。
# 不改变 MIRROR_IDX：它只表示用户所选的镜像（[12]、--mirror），菜单 [6] 据此决定哪个镜像无需确认。
get_latest_version() {
    local idx
    local candidate
    VERSION=""
    RELEASE_LOOKUP_MIRROR_IDX=""
    load_update_channel

    if [ -n "$VERSION_OVERRIDE" ]; then
        if ! validate_version_tag "$VERSION_OVERRIDE"; then
            echo -e "${RED}错误: --version 不是合法的 release tag${NC}" >&2
            return 1
        fi
        VERSION="$VERSION_OVERRIDE"
        return 0
    fi

    if candidate=$(query_release_tag "$GITHUB_DIRECT_API" "$LOOKUP_DIRECT_TIMEOUT") && release_tag_fits_channel "$candidate"; then
        VERSION="$candidate"
        RELEASE_LOOKUP_MIRROR_IDX="github"
        return 0
    fi

    while IFS= read -r idx; do
        # api.github.com 已经直接查询过。
        if [ "$(mirror_field "$idx" 2)" = "$GITHUB_DIRECT_API" ]; then
            continue
        fi
        if candidate=$(query_release_tag "$(mirror_field "$idx" 2)") && release_tag_fits_channel "$candidate"; then
            VERSION="$candidate"
            RELEASE_LOOKUP_MIRROR_IDX="$idx"
            return 0
        fi
    done < <(mirror_attempt_order "$MIRROR_IDX")

    return 1
}

print_missing_channel_release_error() {
    if [ "$UPDATE_CHANNEL" = "dev" ]; then
        echo -e "${RED}错误: 无法获取 dev 通道的版本（开发预发布或正式版），请检查网络连接或切换镜像 [选项 12]${NC}"
    else
        echo -e "${RED}错误: 无法获取 stable 通道的正式版本，请检查网络连接或切换镜像 [选项 12]${NC}"
    fi
}

# 构建下载 URL：get_release_download_url VERSION FILENAME [IDX]，IDX 是镜像索引（默认当前镜像 MIRROR_IDX）。
get_release_download_url() {
    local version="$1"
    local filename="$2"
    local idx="${3:-$MIRROR_IDX}"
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
    if ! validate_mirror_index "$idx"; then
        echo -e "${RED}错误: 无效的镜像索引${NC}" >&2
        return 1
    fi
    echo "$(mirror_field "$idx" 3)/ShourGG/tr-panel-go/releases/download/${version}/${filename}"
}

# 构建 raw 文件 URL
get_raw_url() {
    local path="$1"
    local raw_base=$(get_mirror_raw)
    echo "${raw_base}/ShourGG/tr-panel-go/main/${path}"
}

# 下载文件时统一设置超时和重试，避免网络异常让一键安装永久卡住。
# download_file URL OUTPUT [MAX_TIME [RETRIES [MAX_BYTES]]]：MAX_TIME 是每次传输的时限（秒，默认 DOWNLOAD_TIMEOUT），
# RETRIES 是重试次数（默认 DOWNLOAD_RETRIES），MAX_BYTES 是文件大小上限（字节，默认不限）。
# 有上限时，下载在子 shell 中以 ulimit -f 运行：写到上限的 curl/wget 被内核终止，文件不会超过上限（curl 低于 8.4 时
# --max-filesize 只检查 Content-Length，挡不住没有长度的无尽响应）；下载后再按 MAX_BYTES 检查，超过则删除并返回 1。
# ulimit -f 限制进程写入的每一个普通文件，所以下载器的 stdout 和 stderr 都接到管道上（-w 的状态码进命令替换，
# 进度和错误信息由不受限的 relay_download_output 转到 stderr）：tr.sh 的输出重定向到已超过上限的日志文件时，
# 下载器写进度不会被 SIGXFSZ 终止。
# 最终响应的 HTTP 状态码放进 DOWNLOAD_HTTP_STATUS（只有 curl 提供）。
download_file() {
    local url="$1"
    local output="$2"
    local max_time="${3:-$DOWNLOAD_TIMEOUT}"
    local retries="${4:-$DOWNLOAD_RETRIES}"
    local max_bytes="${5:-}"
    local connect_timeout=10
    local read_timeout="$DOWNLOAD_SPEED_TIME"
    local wget_timeout=30
    local file_limit=""
    local status=""
    local rc=0
    local -a size_args=()
    local -a wget_progress=()
    [ "$max_time" -lt "$connect_timeout" ] && connect_timeout="$max_time"
    [ "$max_time" -lt "$read_timeout" ] && read_timeout="$max_time"
    [ "$max_time" -lt "$wget_timeout" ] && wget_timeout="$max_time"
    DOWNLOAD_HTTP_STATUS=""
    rm -f "$output"
    if [ -n "$max_bytes" ]; then
        # bash 的 ulimit -f 以 1024 字节为单位；上限比 MAX_BYTES 至少多一个字节，超出与否由下面的大小检查判断。
        file_limit=$((max_bytes / 1024 + 1))
        size_args=(--max-filesize "$max_bytes")
    fi

    if command -v curl >/dev/null 2>&1; then
        status=$(
            exec 4>&1
            (
                if [ -n "$file_limit" ]; then
                    ulimit -c 0 2>/dev/null || true
                    ulimit -f "$file_limit" 2>/dev/null || true
                fi
                curl -fL --retry "$retries" --retry-delay 2 --retry-all-errors \
                    --connect-timeout "$connect_timeout" --max-time "$max_time" \
                    --speed-limit "$DOWNLOAD_SPEED_LIMIT" --speed-time "$DOWNLOAD_SPEED_TIME" \
                    "${size_args[@]}" -w '%{http_code}' -o "$output" "$url"
            ) 2>&1 >&4 4>&- | relay_download_output 4>&-
            exit "${PIPESTATUS[0]}"
        ) || rc=$?
        # 重试时 curl 只在最后输出一次状态码；只取最后三位，以防万一。
        [ -n "$status" ] && DOWNLOAD_HTTP_STATUS="${status: -3}"
        # 63：Content-Length 已超过 --max-filesize。
        [ "$rc" = 63 ] && rc=0 && file_limit="exceeded"
    elif command -v wget >/dev/null 2>&1; then
        # wget 的 --tries=0 表示无限重试。
        [ "$retries" -ge 1 ] || retries=1
        # stderr 换成管道后 wget 默认改用逐点进度；在终端上运行时仍显示进度条。
        [ -t 2 ] && wget_progress=(--progress=bar:force)
        (
            if [ -n "$file_limit" ]; then
                ulimit -c 0 2>/dev/null || true
                ulimit -f "$file_limit" 2>/dev/null || true
            fi
            wget --tries="$retries" --timeout="$wget_timeout" --dns-timeout="$connect_timeout" \
                --connect-timeout="$connect_timeout" --read-timeout="$read_timeout" "${wget_progress[@]}" -O "$output" "$url"
        ) 2>&1 | relay_download_output
        rc="${PIPESTATUS[0]}"
    else
        echo -e "${RED}错误: 需要安装 wget 或 curl${NC}"
        return 1
    fi

    if [ -n "$max_bytes" ] && { [ "$file_limit" = exceeded ] || { [ -f "$output" ] && [ "$(wc -c < "$output")" -gt "$max_bytes" ]; }; }; then
        rm -f "$output"
        echo -e "${YELLOW}下载内容超过 ${max_bytes} 字节的上限，已丢弃: ${url%%\?*}${NC}"
        return 1
    fi
    if [ "$rc" != 0 ]; then
        return 1
    fi
    [ -s "$output" ]
}

# relay_download_output：把 download_file 中下载器的进度和错误信息原样转到 stderr。它不在 ulimit -f 之下，
# 写入已超过上限的日志文件也不受影响；stderr 不可写时丢弃余下的内容，下载器不会因管道断开而失败。
relay_download_output() {
    cat >&2 2>/dev/null || cat >/dev/null
}

# release_checksum_from_file FILE：打印 SHA256SUMS 中 terraria-panel 的 SHA-256（小写）；
# 没有有效条目（例如镜像返回的错误页）时返回 1。兼容 v1.5.4 及以前发布的 CRLF 换行。
release_checksum_from_file() {
    local expected
    expected=$(awk '{sub(/\r$/, "", $2); if ($2 == "terraria-panel") {print $1; exit}}' "$1" 2>/dev/null)
    [[ "$expected" =~ ^[0-9A-Fa-f]{64}$ ]] || return 1
    printf '%s\n' "${expected,,}"
}

# fetch_release_checksum SOURCE VERSION FILE：从 SOURCE 下载 release 的 SHA256SUMS 到 FILE。SOURCE 为 github 时
# 直连 github.com（不经镜像，时限 CHECKSUM_DIRECT_TIMEOUT 秒），否则是镜像索引。成功时把 terraria-panel 的
# SHA-256 放进 RELEASE_CHECKSUM、来源放进 RELEASE_CHECKSUM_SOURCE（github 或镜像名称）并删除 FILE；
# 下载失败或没有有效条目（例如镜像返回的错误页）时返回 1。github.com 明确答复 404/410（本仓库没有这个版本或
# 它没有 SHA256SUMS）时返回 2：这不是 GitHub 不可用，download_release_binary 不再向镜像要校验值。
fetch_release_checksum() {
    local source="$1"
    local version="$2"
    local checksum_file="$3"
    local url
    local max_time=""
    local retries=""

    RELEASE_CHECKSUM=""
    RELEASE_CHECKSUM_SOURCE=""
    if [ "$source" = github ]; then
        validate_version_tag "$version" || return 1
        url="${GITHUB_DIRECT_DOWNLOAD}/ShourGG/tr-panel-go/releases/download/${version}/SHA256SUMS"
        max_time="$CHECKSUM_DIRECT_TIMEOUT"
        retries="$CHECKSUM_DIRECT_RETRIES"
        echo -e "${BLUE}校验文件（GitHub 直连）: ${url}${NC}"
    else
        url=$(get_release_download_url "$version" "SHA256SUMS" "$source") || return 1
        echo -e "${BLUE}校验文件: ${url}${NC}"
    fi
    if download_file "${url}?nocache=$(date +%s%N)" "$checksum_file" "$max_time" "$retries" "$RELEASE_CHECKSUMS_MAX_BYTES" &&
        RELEASE_CHECKSUM=$(release_checksum_from_file "$checksum_file"); then
        rm -f "$checksum_file"
        if [ "$source" = github ]; then
            RELEASE_CHECKSUM_SOURCE="github"
        else
            RELEASE_CHECKSUM_SOURCE=$(mirror_field "$source" 1)
        fi
        return 0
    fi
    rm -f "$checksum_file"
    RELEASE_CHECKSUM=""
    if [ "$source" = github ]; then
        case "$DOWNLOAD_HTTP_STATUS" in
            404 | 410) return 2 ;;
        esac
    fi
    return 1
}

# try_release_binary_sources VERSION OUTPUT START_IDX：按 mirror_attempt_order START_IDX 依次从各下载源
# 下载二进制到 OUTPUT，直到有一个与 RELEASE_CHECKSUM 一致。每个源交付了什么记在 RELEASE_BINARY_DELIVERED 中，
# 换用下一份 SHA256SUMS 时，已知交付了其他文件或下载失败的源不再重复下载。没有一致的二进制时返回 1，不留下 OUTPUT。
# 不改变 MIRROR_IDX（用户所选的镜像）。
try_release_binary_sources() {
    local version="$1"
    local output="$2"
    local original_idx="$3"
    local idx
    local delivered
    local binary_url
    local actual
    local -a order

    mapfile -t order < <(mirror_attempt_order "$original_idx")
    for idx in "${order[@]}"; do
        delivered="${RELEASE_BINARY_DELIVERED[$idx]:-}"
        if [ "$delivered" = "-" ]; then
            echo -e "${YELLOW}跳过 $(mirror_field "$idx" 1)：此前已无法从它下载二进制${NC}"
            continue
        fi
        if [ -n "$delivered" ] && [ "$delivered" != "$RELEASE_CHECKSUM" ]; then
            echo -e "${YELLOW}跳过 $(mirror_field "$idx" 1)：它提供的二进制（SHA-256 ${delivered}）与这份 SHA256SUMS 不一致${NC}"
            continue
        fi
        binary_url=$(get_release_download_url "$version" "terraria-panel" "$idx") || return 1
        echo -e "${BLUE}下载地址: ${binary_url}${NC}"
        if download_file "${binary_url}?nocache=$(date +%s%N)" "$output" "" "" "$RELEASE_BINARY_MAX_BYTES"; then
            actual=$(sha256sum "$output" | awk '{print $1}')
            RELEASE_BINARY_DELIVERED[$idx]="$actual"
            if [ "$RELEASE_CHECKSUM" = "$actual" ]; then
                echo -e "${GREEN}SHA-256 校验通过: ${actual}${NC}"
                return 0
            fi
            echo -e "${YELLOW}SHA-256 不一致（SHA256SUMS: ${RELEASE_CHECKSUM}，下载文件: ${actual}）${NC}"
        else
            RELEASE_BINARY_DELIVERED[$idx]="-"
        fi
        echo -e "${YELLOW}当前源的下载或校验失败，尝试下一个下载源...${NC}"
        rm -f "$output"
    done
    return 1
}

# 下载并校验 release 二进制，信任规则与面板内升级（api/system.go 的 installVerifiedPanelRelease）相同。
# 版本号可能来自镜像（get_latest_version 依次查询各镜像的 API），而镜像可以宣布任意版本，所以：
# 1. SHA256SUMS 先直连 GitHub 获取（fetch_release_checksum github）。GitHub 提供的 SHA256SUMS 是最终依据：
#    没有下载源的二进制与它一致就拒绝安装。
# 2. GitHub 不可用时才按 mirror_attempt_order 取自镜像，跳过应答版本查询的镜像（RELEASE_LOOKUP_MIRROR_IDX）
#    以及与它同一主机的镜像：宣布版本的镜像不能再为它的二进制提供校验值。某个镜像的 SHA256SUMS 没有任何下载源的
#    二进制与之一致时（错误或伪造的副本），改用下一个镜像的 SHA256SUMS 再核对，单个镜像挡不住安装。
#    github.com 明确答复没有这个版本的 SHA256SUMS（404/410）不算 GitHub 不可用：直接拒绝，不再问镜像。
# 3. 二进制可以来自任何下载源（应答版本查询的镜像优先，否则当前所选的镜像优先，失败时依次尝试其他镜像），
#    但必须与所用的 SHA256SUMS 一致。
# SHA256SUMS 只能取自镜像时，校验只能确认下载完整，不能确认来自 GitHub 官方发布，输出中会注明。
# 不改变 MIRROR_IDX（用户所选的镜像）。
download_release_binary() {
    local version="$1"
    local output="$2"
    local start_idx="$MIRROR_IDX"
    local checksum_file="$output.sha256"
    local lookup_host=""
    local tried_checksums=" "
    local found_checksum=0
    local github_rc=0
    local idx
    local -a order

    if ! command -v sha256sum >/dev/null 2>&1; then
        echo -e "${RED}错误: 缺少 sha256sum，拒绝安装未校验的二进制${NC}"
        return 1
    fi
    if ! validate_version_tag "$version"; then
        echo -e "${RED}错误: 拒绝使用非法 release tag${NC}" >&2
        return 1
    fi

    rm -f "$output" "$checksum_file"
    RELEASE_BINARY_DELIVERED=()
    # 版本号由某个镜像应答时（api.github.com 不可用），二进制先从该镜像下载：它刚应答过，当前所选的镜像可能不可用。
    if validate_mirror_index "$RELEASE_LOOKUP_MIRROR_IDX" && ! mirror_is_github "$RELEASE_LOOKUP_MIRROR_IDX"; then
        start_idx="$RELEASE_LOOKUP_MIRROR_IDX"
    fi

    fetch_release_checksum github "$version" "$checksum_file" || github_rc=$?
    if [ "$github_rc" = 0 ]; then
        if try_release_binary_sources "$version" "$output" "$start_idx"; then
            echo -e "${GREEN}校验所用的 SHA256SUMS 直接来自 GitHub${NC}"
            return 0
        fi
        rm -f "$output"
        echo -e "${RED}错误: 所有下载源均无法通过 TR Panel ${version} 下载校验${NC}"
        return 1
    fi
    if [ "$github_rc" = 2 ]; then
        rm -f "$output" "$checksum_file"
        echo -e "${RED}错误: GitHub 上没有 TR Panel ${version} 的 SHA256SUMS（HTTP ${DOWNLOAD_HTTP_STATUS}）：本仓库没有这个版本或它没有发布校验文件，版本号可能来自异常或被篡改的镜像。拒绝安装，也不会改用镜像提供的 SHA256SUMS${NC}"
        return 1
    fi
    echo -e "${YELLOW}无法直接从 GitHub 获取 SHA256SUMS，改用镜像...${NC}"

    if validate_mirror_index "$RELEASE_LOOKUP_MIRROR_IDX"; then
        lookup_host=$(url_host "$(mirror_field "$RELEASE_LOOKUP_MIRROR_IDX" 2)")
    fi
    mapfile -t order < <(mirror_attempt_order "$start_idx")
    for idx in "${order[@]}"; do
        # GitHub 直连已经试过。
        if mirror_is_github "$idx"; then
            continue
        fi
        if [ "$idx" = "$RELEASE_LOOKUP_MIRROR_IDX" ] ||
            { [ -n "$lookup_host" ] && [ "$(url_host "$(mirror_field "$idx" 3)")" = "$lookup_host" ]; }; then
            echo -e "${YELLOW}跳过 $(mirror_field "$idx" 1)：版本信息由它提供，不再由它提供校验值${NC}"
            continue
        fi
        fetch_release_checksum "$idx" "$version" "$checksum_file" || continue
        found_checksum=1
        case "$tried_checksums" in
            *" $RELEASE_CHECKSUM "*)
                echo -e "${YELLOW}镜像 ${RELEASE_CHECKSUM_SOURCE} 的 SHA256SUMS 与已核对过的一份相同，不再重复核对${NC}"
                continue
                ;;
        esac
        tried_checksums+="$RELEASE_CHECKSUM "
        if try_release_binary_sources "$version" "$output" "$start_idx"; then
            echo -e "${YELLOW}注意: 无法直接从 GitHub 获取 SHA256SUMS，校验所用的是镜像 ${RELEASE_CHECKSUM_SOURCE} 提供的副本：只能确认下载完整，不能确认文件来自 GitHub 官方发布${NC}"
            return 0
        fi
        echo -e "${YELLOW}没有下载源的二进制与镜像 ${RELEASE_CHECKSUM_SOURCE} 提供的 SHA256SUMS 一致（可能是该镜像的错误或伪造副本），改用下一个镜像的 SHA256SUMS...${NC}"
    done

    RELEASE_CHECKSUM=""
    rm -f "$output" "$checksum_file"
    if [ "$found_checksum" = 0 ]; then
        echo -e "${RED}错误: 无法从 GitHub 或其他镜像获取 TR Panel ${version} 的有效 SHA256SUMS，拒绝安装未校验的二进制${NC}"
        if validate_mirror_index "$RELEASE_LOOKUP_MIRROR_IDX"; then
            echo -e "${YELLOW}版本号是 api.github.com 无法访问时由镜像 $(mirror_field "$RELEASE_LOOKUP_MIRROR_IDX" 1) 提供的，按规则不再由它提供校验值。${NC}"
            echo -e "${YELLOW}可以稍后重试、用 [12] 换一个镜像，或指定版本重新安装（不查询版本，所有镜像都可以提供校验值，数据和端口保留）: bash tr.sh --install --version ${version}${NC}"
        fi
    else
        echo -e "${RED}错误: 所有下载源均无法通过 TR Panel ${version} 下载校验${NC}"
    fi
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

# 匹配 service 文件或 drop-in 中设置 PORT 的 Environment= 行，不论写法（包括与其他变量写在同一行的）；
# 不匹配 TR_PORT 这类只是以 PORT 结尾的变量。
SERVICE_PORT_ASSIGNMENT_RE='^[[:space:]]*Environment[[:space:]]*=(.*[^A-Za-z0-9_])?PORT='

# normalize_port_number VALUE：VALUE 是 1-65535 的端口（可带前导零）时打印其十进制值，否则返回 1。
normalize_port_number() {
    [[ "${1:-}" =~ ^[0-9]{1,5}$ ]] || return 1
    [ "$((10#$1))" -ge 1 ] && [ "$((10#$1))" -le 65535 ] || return 1
    printf '%s\n' "$((10#$1))"
}

# service_file_port UNIT_FILE：打印 UNIT_FILE 中面板的 PORT（十进制，1-65535）。UNIT_FILE 不存在或没有设置 PORT 时
# 返回 1。只有 UNIT_FILE 恰好有一行设置 PORT、且它就是 install_service 写入的 Environment="PORT=N" 时才认得出端口，
# 其他情况返回 2：手动改成其他写法（例如 Environment=PORT=9000）、不是有效端口，或者有多行设置 PORT
# （systemd 以最后一个为准，只认第一行会把面板移到别的端口）。
service_file_port() {
    local unit_file="$1"
    local port assignments
    [ -f "$unit_file" ] || return 1
    assignments=$(grep -Ec "$SERVICE_PORT_ASSIGNMENT_RE" "$unit_file" || true)
    [ "${assignments:-0}" != 0 ] || return 1
    [ "$assignments" = 1 ] || return 2
    port=$(get_service_port "$unit_file")
    [ -n "$port" ] || return 2
    normalize_port_number "$port" || return 2
}

# service_file_last_port UNIT_FILE：打印 UNIT_FILE 中最后一个 PORT 设置的端口（systemd 以最后一个为准），
# 认不出有效端口时不输出。只用于提示中建议的命令。
service_file_last_port() {
    local value
    value=$(grep -E "$SERVICE_PORT_ASSIGNMENT_RE" "$1" 2>/dev/null |
        grep -oE '(^|[^A-Za-z0-9_])PORT=[0-9]+("|[[:space:]]|$)' | tail -n 1 || true)
    value="${value##*PORT=}"
    normalize_port_number "${value%%[^0-9]*}" || true
}

# service_effective_port：打印 systemd 已加载的配置给面板设置的 PORT。EnvironmentFile= 中的设置优先于
# Environment=，各自都以最后一个为准；Environment= 包括 service 文件和 drop-in（例如 systemctl edit 生成的
# override.conf）中的设置。有效端口打印十进制值，空值打印面板的默认端口 8800，其他值原样打印；
# 面板服务没有加载或没有设置 PORT 时不输出。
service_effective_port() {
    local port="" found=0 file value
    value=$(systemctl show -p Environment --value "$SERVICE_NAME" 2>/dev/null |
        grep -oE '(^|[[:space:]"])PORT=[^[:space:]"]*' | tail -n 1 || true)
    if [ -n "$value" ]; then
        found=1
        port="${value#*PORT=}"
    fi
    while IFS= read -r file; do
        file="${file%% (ignore_errors=*}"
        file="${file#-}"
        [ -n "$file" ] && [ -r "$file" ] || continue
        value=$(LC_ALL=C sed -n -E 's/^[[:space:]]*(export[[:space:]]+)?PORT[[:space:]]*=[[:space:]]*(.*)$/=\2/p' "$file" 2>/dev/null |
            tail -n 1 || true)
        [ -n "$value" ] || continue
        found=1
        value="${value#=}"
        value="${value%$'\r'}"
        value="${value%"${value##*[![:space:]]}"}"
        case "$value" in
            \"*\") value="${value#\"}"; value="${value%\"}" ;;
            \'*\') value="${value#\'}"; value="${value%\'}" ;;
        esac
        port="$value"
    done < <(systemctl show -p EnvironmentFiles --value "$SERVICE_NAME" 2>/dev/null || true)
    [ "$found" = 1 ] || return 0
    # 面板把空的 PORT 当作没有设置，使用默认端口 8800（config.Load）。
    [ -n "$port" ] || port=8800
    normalize_port_number "$port" || printf '%s\n' "$port"
}

# print_port_override_error UNIT_FILE FILE_PORT EFFECTIVE_PORT：systemd 实际给面板设置的 PORT 不是来自
# UNIT_FILE 时的提示，见 resolve_install_port。FILE_PORT 为空表示 UNIT_FILE 不存在或没有设置 PORT。
print_port_override_error() {
    local unit_file="$1" file_port="$2" effective_port="$3" suggestion='<端口>' file_state
    normalize_port_number "$effective_port" >/dev/null && suggestion="$effective_port"
    if [ -n "$file_port" ]; then
        file_state="${unit_file} 中的端口是 ${file_port}"
    elif [ -f "$unit_file" ]; then
        file_state="${unit_file} 中没有设置 PORT"
    else
        file_state="${unit_file} 不存在"
    fi
    echo -e "${RED}错误: systemd 实际给面板设置的端口是 ${effective_port}，而 ${file_state}：PORT 被 drop-in 或 EnvironmentFile= 覆盖，或者 service 文件修改后还没有执行 systemctl daemon-reload（查看: systemctl cat ${SERVICE_NAME}）。重写 service 文件改变不了面板实际使用的端口，为免面板换端口或健康检查检查错误的端口，未做任何修改。${NC}"
    echo -e "${YELLOW}沿用实际端口请运行: bash tr.sh --install --port ${suggestion}；要改用其他端口，请先删除覆盖 PORT 的设置，执行 systemctl daemon-reload 后重试。${NC}"
}

# resolve_install_port UNIT_FILE：决定 install_service 写入 service 的端口，并打印所用端口及来源。
# --port 明确指定时用它（PORT_FROM_CLI=1）；否则沿用 UNIT_FILE 中的 PORT，重装、强制更新和
# --install --version 都不会改变面板的端口；没有现有 service（或它没有设置 PORT）时用默认值 PORT。
# 以下情况不猜测，什么都不改并返回 1，提示中给出可以直接运行的 --install --port 命令（菜单 [0]、[5] 无法指定 --port）：
# - 没有 --port，而现有 service 的 PORT 无法识别（见 service_file_port）；
# - systemd 实际给面板设置的 PORT（见 service_effective_port）不是 UNIT_FILE 中的 PORT（来自 drop-in、
#   EnvironmentFile=，或者 UNIT_FILE 修改后还没有 daemon-reload），又与要写入的端口不同：重写 UNIT_FILE
#   改变不了它，健康检查和回滚都会检查错误的端口。
resolve_install_port() {
    local unit_file="$1"
    local existing_port="" effective_port="" suggestion hint
    local rc=0
    existing_port=$(service_file_port "$unit_file") || rc=$?
    effective_port=$(service_effective_port)
    if [ "$PORT_FROM_CLI" = 1 ]; then
        validate_port
        # rc=2 时 systemd 的 PORT 可能正来自 UNIT_FILE 中无法识别的那一行，重写后由 --port 取代，不能算作覆盖。
        if [ "$rc" != 2 ] && [ -n "$effective_port" ] && [ "$effective_port" != "$existing_port" ] &&
            [ "$effective_port" != "$PORT" ]; then
            print_port_override_error "$unit_file" "$existing_port" "$effective_port"
            return 1
        fi
        if [ "$rc" = 0 ] && [ "$existing_port" != "$PORT" ]; then
            echo -e "${YELLOW}使用 --port 指定的端口 ${PORT}（现有 service 的端口 ${existing_port} 将改为 ${PORT}）${NC}"
        else
            echo -e "${BLUE}使用 --port 指定的端口 ${PORT}${NC}"
        fi
        return 0
    fi
    case "$rc" in
        0|1)
            if [ "$rc" = 0 ]; then
                PORT="$existing_port"
            else
                validate_port
            fi
            if [ -n "$effective_port" ] && [ "$effective_port" != "$PORT" ]; then
                print_port_override_error "$unit_file" "$existing_port" "$effective_port"
                return 1
            fi
            if [ "$rc" = 0 ]; then
                echo -e "${BLUE}沿用现有 service 的端口 ${PORT}（要更换端口请用 bash tr.sh --install --port <端口>）${NC}"
            else
                echo -e "${BLUE}使用默认端口 ${PORT}（可用 bash tr.sh --install --port <端口> 指定）${NC}"
            fi
            ;;
        *)
            suggestion='<端口>'
            hint='填入面板实际使用的端口'
            if normalize_port_number "$effective_port" >/dev/null; then
                suggestion="$effective_port"
                hint="${effective_port} 是 systemd 当前给面板设置的端口"
            elif [ -z "$effective_port" ] && suggestion=$(service_file_last_port "$unit_file") && [ -n "$suggestion" ]; then
                hint="${suggestion} 是该文件中最后一个 PORT 设置，systemd 以它为准"
            else
                suggestion='<端口>'
            fi
            echo -e "${RED}错误: 无法识别 ${unit_file} 中的 PORT：本脚本只认得一行 Environment=\"PORT=端口\"，手动改过写法、有多行设置 PORT 或不是有效端口时都无法识别。为免改变面板端口，未做任何修改。${NC}"
            echo -e "${YELLOW}请确认端口后运行: bash tr.sh --install --port ${suggestion}（${hint}；重装会把它写成本脚本认得的格式）${NC}"
            return 1
            ;;
    esac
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

# panel_running_version [PORT]：正在运行的面板在 /api/health 中报告的版本号（不带 v）。面板没有运行、
# 不是 TR Panel，或是不报告版本的旧版本（v1.5.6 及以前）时输出为空。
panel_running_version() {
    local health_port="${1:-$PORT}"
    local response
    local version
    response=$(curl -fsS --noproxy '*' --max-time 2 "http://127.0.0.1:${health_port}/api/health" 2>/dev/null) || return 0
    printf '%s' "$response" | grep -Eq '"service"[[:space:]]*:[[:space:]]*"tr-panel"' || return 0
    version=$(printf '%s' "$response" | grep -oE '"version"[[:space:]]*:[[:space:]]*"[^"]*"' | head -n 1 | cut -d'"' -f4)
    if [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]; then
        printf '%s\n' "$version"
    fi
}

# release_would_downgrade VERSION RUNNING：要安装的 release VERSION 低于正在运行的版本 RUNNING 时返回 0
# （按 release_version_gt 比较）。RUNNING 为空（不知道正在运行的版本）时返回 1。
release_would_downgrade() {
    [ -n "${2:-}" ] || return 1
    release_version_gt "$2" "${1#v}"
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

# The packages of --init, the 32-bit SteamCMD libraries of --steamcmd-deps
# included, all come from the main component of the distribution's own
# archive. As in the panel's SteamCMD setup (refreshSteamCMDPackageLists in
# api/steamcmd.go), the package lists are refreshed once in apt's default mode,
# and only a failure of that archive that the install cannot do without (an
# error line naming its InRelease or Release file or the amd64 or all package
# index of main, see apt_lines_name_distro_archive), or one that names no
# source, stops the initialization. Any other failure is reported and the
# install goes on:
#   - A failure of another file of a suite of the archive (the i386 index of
#     an amd64-only mirror, a translation, an index of universe) or one apt
#     only warns about (a timeout or DNS failure of the archive): apt does not
#     skip such a file, it cancels the update of the whole suite and keeps the
#     old lists of the suite (see apt_lines_name_distro_archive_suite).
#     APT_STALE_ARCHIVE_SOURCES keeps those lines.
#   - A failure of any other source (an unreachable third-party repository,
#     one answering 404 Not Found): APT_IGNORED_SOURCES keeps those lines.
# Both are listed again when the install fails.
APT_STALE_ARCHIVE_SOURCES=""
APT_IGNORED_SOURCES=""

# APT_I386_ARCHITECTURE_HINT follows a failed binary-i386 index of the
# archive (apt_lines_name_distro_archive_i386_index). apt fetches it only
# where the i386 architecture was added, for example by the panel's SteamCMD
# setup up to v1.5.6; an amd64-only mirror whose Release file still lists
# i386 answers 404 Not Found, and apt then keeps the old lists of the whole
# suite on every update.
APT_I386_ARCHITECTURE_HINT='i386 索引下载失败时 apt 不会更新整个套件；面板已不再需要 i386 架构，服务器上没有其他软件使用 i386 时，执行 sudo dpkg --remove-architecture i386 后系统软件源即可重新更新。'

# apt_update_source_lines prints the lines of apt-get update output $1 that
# start with one of the prefixes $2 (an extended regex such as 'E|Err') and
# name a source by URL.
apt_update_source_lines() {
    printf '%s\n' "$1" | tr -d '\r' | sed -E 's/^[[:space:]]+//' | grep -E "^($2):.*://" || true
}

# apt_update_fetch_warning_lines prints the "W:" lines of apt-get update output
# $1 that report a source apt could not fetch ("Failed to fetch", "无法下载" in
# apt's zh_CN translation). Other warnings that name a source, such as a
# legacy trusted.gpg keyring notice, do not mean that it failed.
apt_update_fetch_warning_lines() {
    apt_update_source_lines "$1" 'W' | grep -E 'Failed to fetch |无法下载 ' || true
}

# apt_distro_archive_file_needed reports whether the install needs the file of
# a suite of the distribution's archive whose path after dists/<suite>/ has
# the parts $@ (lower case): the suite itself, its InRelease or Release file,
# or the binary-amd64 or binary-all index of main. The packages of --init are
# Architecture: amd64 or all, lib32gcc-s1, lib32stdc++6 and libc6-i386
# included (the 64-bit system's packages of the 32-bit libraries, which is
# why --steamcmd-deps does not add the i386 architecture). apt-get install
# does not read the other index files of main: binary-i386 (fetched where the
# i386 architecture was added, for example by the panel's SteamCMD setup up
# to v1.5.6, and missing from amd64-only mirrors), the translations (i18n),
# the AppStream (dep11) and command-not-found (cnf) metadata, the Contents
# files and the source index. apt still fetches each of them that the suite's
# Release file lists, and when one fails it keeps the old lists of the whole
# suite.
apt_distro_archive_file_needed() {
    case "$#:${1:-}" in
        0:) return 0 ;;
        1:inrelease|1:release|1:release.gpg) return 0 ;;
        1:*) return 1 ;;
    esac
    [ "$1" = main ] || return 1
    case "$2" in
        binary-amd64|binary-all) return 0 ;;
    esac
    return 1
}

# apt_lines_match_distro_archive MODE LINES CODENAME reports whether one of
# LINES names a file of a suite of the archive of the running release
# CODENAME (VERSION_CODENAME), or of a mirror of it, that MODE accepts:
#   needed  a file the install needs (apt_distro_archive_file_needed)
#   suite   any file of the suite
#   i386    a binary-i386 index of any component
# The archive is a URL whose path starts with ubuntu, ubuntu-ports, debian or
# debian-security, with the suite CODENAME, CODENAME-updates or
# CODENAME-security, which lib32gcc-s1 and libc6-i386 are installed from.
# Suite and file follow dists/ in the URL (dists/noble/InRelease,
# dists/noble-updates/main/binary-amd64/Packages) or the URL, as in
# "'http://archive.ubuntu.com/ubuntu noble Release'" and in apt's
# "Err:7 http://archive.ubuntu.com/ubuntu noble/main amd64 Packages".
# Third-party repositories put the distribution's name deeper in the path
# (download.docker.com/linux/ubuntu, PPAs, packages.microsoft.com/ubuntu/24.04/prod)
# or use suites of their own; one with the archive's layout and suites
# (apt.kitware.com/ubuntu noble) counts as the archive. Without a codename any
# suite counts. The rule is the one of the panel's distroArchiveAptFile
# (api/steamcmd.go).
apt_lines_match_distro_archive() {
    local mode="$1" codename="${3,,}" line field path suite kind index
    local -a fields segments parts
    while IFS= read -r line; do
        line=$(printf '%s' "${line,,}" | sed "s/['\"]/ /g; s/‘/ /g; s/’/ /g; s/“/ /g; s/”/ /g")
        read -r -a fields <<< "$line"
        for index in "${!fields[@]}"; do
            field="${fields[$index]}"
            case "$field" in
                *://*/*) ;;
                *) continue ;;
            esac
            path="${field#*://}"
            path=$(printf '%s' "${path#*/}" | sed -E 's#^/+##; s#(/|\.|,|;|:|\)|：|）)+$##')
            IFS=/ read -r -a segments <<< "$path"
            case "${segments[0]:-}" in
                ubuntu|ubuntu-ports|debian|debian-security) ;;
                *) continue ;;
            esac
            parts=()
            if [ "${#segments[@]}" -eq 1 ]; then
                # The suite follows the URL: the whole suite ("noble Release")
                # or an index file of a component ("noble/main amd64 Packages",
                # "noble/main Translation-en").
                suite="${fields[$((index + 1))]:-}"
                suite="${suite%%[.,;:)]*}"
                suite="${suite%/}"
                if [[ "$suite" == */* ]]; then
                    parts=("${suite#*/}" "")
                    kind="${fields[$((index + 3))]:-}"
                    if [ "${kind%%[.,;:)]*}" = packages ]; then
                        parts[1]="binary-${fields[$((index + 2))]:-}"
                    fi
                    suite="${suite%%/*}"
                fi
            elif [ "${#segments[@]}" -ge 3 ] && [ "${segments[1]}" = dists ]; then
                suite="${segments[2]}"
                parts=("${segments[@]:3}")
            else
                continue
            fi
            if [ -n "$codename" ]; then
                case "$suite" in
                    "$codename"|"$codename-updates"|"$codename-security") ;;
                    *) continue ;;
                esac
            fi
            case "$mode" in
                suite) return 0 ;;
                needed) apt_distro_archive_file_needed "${parts[@]}" && return 0 ;;
                i386) [ "${parts[1]:-}" = binary-i386 ] && return 0 ;;
            esac
        done
    done <<< "$2"
    return 1
}

# apt_lines_name_distro_archive reports whether one of the lines $1 names a
# file of the archive of release $2 that the install needs (the panel's
# mentionsDistroArchiveAptSource): its failure stops the initialization. An
# index file of a component other than main (dists/noble/universe/...) does
# not count, nor does one of main that the install does not read
# (dists/noble/main/binary-i386/Packages).
apt_lines_name_distro_archive() {
    apt_lines_match_distro_archive needed "$1" "$2"
}

# apt_lines_name_distro_archive_suite reports whether one of the lines $1
# names any file of a suite of the archive of release $2 (the panel's
# mentionsDistroArchiveAptSuite). When a file that the suite's InRelease or
# Release file lists cannot be fetched, apt cancels the update of the whole
# suite (pkgAcqIndex::Failed aborts the transaction of its InRelease): it
# keeps the old lists of the suite, the amd64 index of main included, or has
# none if it never fetched them.
apt_lines_name_distro_archive_suite() {
    apt_lines_match_distro_archive suite "$1" "$2"
}

# apt_lines_name_distro_archive_i386_index reports whether one of the lines $1
# names a binary-i386 index of a suite of the archive of release $2, see
# APT_I386_ARCHITECTURE_HINT.
apt_lines_name_distro_archive_i386_index() {
    apt_lines_match_distro_archive i386 "$1" "$2"
}

# refresh_package_lists runs apt-get update for --init with the release
# codename $1 and the apt options that follow, once and in apt's default mode
# (see APT_IGNORED_SOURCES). There is no strict update with
# APT::Update::Error-Mode=any first: it would stop at a transient failure of
# the archive and make apt wait out each connection timeout twice.
refresh_package_lists() {
    local codename="$1" output status=0 failures="" fetch_warnings line archive="" others=""
    shift
    APT_STALE_ARCHIVE_SOURCES=""
    APT_IGNORED_SOURCES=""
    output=$(apt-get "$@" update -qq 2>&1) || status=$?
    [ -z "$output" ] || printf '%s\n' "$output" >&2
    fetch_warnings=$(apt_update_fetch_warning_lines "$output")
    if [ "$status" -ne 0 ]; then
        failures=$(apt_update_source_lines "$output" 'E|Err')
        if [ -z "$failures" ]; then
            echo '更新软件包列表失败：apt 没有指明是哪个软件源出错，请按上面的 E: 行修复后重试。' >&2
            if [ -n "$fetch_warnings" ]; then
                printf '另外以下软件源这次也没有更新成功：\n%s\n' "$fetch_warnings" >&2
            fi
            return 1
        fi
        if apt_lines_name_distro_archive "$failures" "$codename"; then
            # List as the cause only the error lines that stop the
            # initialization; the other failed sources, and those apt only
            # warned about, follow apart.
            while IFS= read -r line; do
                if apt_lines_name_distro_archive "$line" "$codename"; then
                    archive+="$line"$'\n'
                else
                    others+="$line"$'\n'
                fi
            done <<< "$failures"
            [ -z "$fetch_warnings" ] || others+="$fetch_warnings"$'\n'
            printf '更新软件包列表失败：系统自带的 Ubuntu/Debian 软件源或其镜像无法更新，初始化需要的依赖要从这里安装，请确认服务器能访问它后重试。无法更新的软件源：\n%s' "$archive" >&2
            if [ -n "$others" ]; then
                printf '另外以下软件源也没有更新成功：\n%s' "$others" >&2
            fi
            return 1
        fi
    fi
    while IFS= read -r line; do
        [ -n "$line" ] || continue
        if apt_lines_name_distro_archive_suite "$line" "$codename"; then
            APT_STALE_ARCHIVE_SOURCES+="$line"$'\n'
        else
            APT_IGNORED_SOURCES+="$line"$'\n'
        fi
    done <<< "$(printf '%s\n%s' "$failures" "$fetch_warnings")"
    if [ -n "$APT_STALE_ARCHIVE_SOURCES" ]; then
        printf '警告：系统自带的 Ubuntu/Debian 软件源或其镜像这次没有更新成功，沿用已有的软件包列表继续安装：\n%s' "$APT_STALE_ARCHIVE_SOURCES" >&2
        if apt_lines_name_distro_archive_i386_index "$APT_STALE_ARCHIVE_SOURCES" "$codename"; then
            printf '%s\n' "$APT_I386_ARCHITECTURE_HINT" >&2
        fi
    fi
    if [ -n "$APT_IGNORED_SOURCES" ]; then
        printf '警告：以下软件源与初始化需要的依赖无关，更新失败已忽略并继续：\n%s' "$APT_IGNORED_SOURCES" >&2
    fi
    return 0
}

# install_init_packages installs the missing packages of --init ($2...) on the
# release with codename $1.
install_init_packages() {
    local codename="$1"
    local -a apt_opts=(-o Acquire::Retries=2 -o Acquire::http::Timeout=15 -o Acquire::https::Timeout=15)
    shift
    if ! refresh_package_lists "$codename" "${apt_opts[@]}"; then
        echo '依赖安装失败，面板初始化已停止。' >&2
        return 1
    fi
    if ! DEBIAN_FRONTEND=noninteractive apt-get "${apt_opts[@]}" -o DPkg::Lock::Timeout=60 \
         install -y --no-install-recommends --no-remove "$@"; then
        if [ -n "$APT_STALE_ARCHIVE_SOURCES" ]; then
            printf '更新软件包列表时系统自带的软件源没有更新成功，安装沿用了已有的软件包列表：\n%s' "$APT_STALE_ARCHIVE_SOURCES" >&2
            if apt_lines_name_distro_archive_i386_index "$APT_STALE_ARCHIVE_SOURCES" "$codename"; then
                printf '%s\n' "$APT_I386_ARCHITECTURE_HINT" >&2
            fi
        fi
        if [ -n "$APT_IGNORED_SOURCES" ]; then
            printf '更新软件包列表时以下软件源无法更新，已忽略：\n%s' "$APT_IGNORED_SOURCES" >&2
        fi
        echo '依赖安装失败，面板初始化已停止。' >&2
        return 1
    fi
}

initialize_server() {
    local check_only="$1" steamcmd_deps="$2"
    local ID= VERSION_ID= VERSION_CODENAME= PRETTY_NAME= package package_status existing_port init_lock
    local existing_install=0
    local service_file
    local -a packages=(curl ca-certificates coreutils openssl iproute2) missing=()

    service_file=$(service_unit_file)
    validate_port
    # 初始化不改动已有的 service（见下文）；计划端口与 install_service 一致：没有 --port 时是现有 service 的端口。
    if [ "$PORT_FROM_CLI" != 1 ] && existing_port=$(service_file_port "$service_file"); then
        PORT="$existing_port"
    fi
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
        install_init_packages "$VERSION_CODENAME" "${missing[@]}" || return 1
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

# 版本比较函数（sort -V）。sort -V 把 X.Y.Z-pre 排在 X.Y.Z 之后，比较可能带预发布后缀的版本请用 release_version_gt。
version_gt() {
    test "$(printf '%s\n' "$@" | sort -V | head -n 1)" != "$1"
}

# release_version_gt A B：A 高于 B 时返回 0。A、B 可带或不带 v 前缀，按 select_release_tag 的版本顺序
# （RELEASE_VERSION_AWK）比较：X.Y.Z 高于 X.Y.Z-dev.N，dev.10 高于 dev.9。任一方不是
# X.Y.Z 或 X.Y.Z-标签[.N] 时退回 version_gt。
release_version_gt() {
    local result
    result=$(awk -v a="v${1#v}" -v b="v${2#v}" "$RELEASE_VERSION_AWK"'
        BEGIN {
            if (!parse_tag(a, va) || !parse_tag(b, vb)) print "unparsed"
            else if (is_newer(va, vb)) print "gt"
            else print "le"
        }' 2>/dev/null)
    case "$result" in
        gt) return 0 ;;
        le) return 1 ;;
    esac
    version_gt "$1" "$2"
}

# 检查脚本更新
check_script_update() {
    # 获取远程版本号（超时1秒）
    REMOTE_VERSION=$(timeout 1 curl -s --connect-timeout 1 --max-time 1 "$(get_raw_url 'tr.sh')" 2>/dev/null | grep "^SCRIPT_VERSION=" | head -1 | cut -d'"' -f2)
    
    if [ -z "$REMOTE_VERSION" ]; then
        return
    fi
    
    # 比较版本（与 [6] 的降级检查使用同一顺序）
    if release_version_gt "$REMOTE_VERSION" "$SCRIPT_VERSION"; then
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
    unit_file=$(service_unit_file)
    resolve_install_port "$unit_file" || return 1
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
    local running_version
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
    # 与面板内升级一样跳过降级：版本号可能来自镜像（api.github.com 不可用时），镜像可以宣布一个较旧的正式发布，
    # 而较旧的发布也能通过它自己的 SHA256SUMS 校验。需要装回旧版本时，用 --install --version 明确指定。
    running_version=$(panel_running_version "$PORT")
    if release_would_downgrade "$VERSION" "$running_version"; then
        echo -e "${YELLOW}当前运行的面板版本 ${running_version} 高于 ${UPDATE_CHANNEL} 通道查询到的 ${VERSION}，已跳过降级，面板未改动${NC}"
        echo -e "${YELLOW}如确需安装 ${VERSION}，请运行（数据和端口保留）: bash tr.sh --install --version ${VERSION}${NC}"
        return 0
    fi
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

# tr.sh 的最后一行。下载被截断在两条顶层命令之间时 bash -n 仍会通过，只有这行会缺失。
TR_SH_END_MARKER="# tr.sh end"

# 新脚本必须非空、以 TR_SH_END_MARKER 结尾（完整下载）、通过 bash -n 语法检查，
# 且 SCRIPT_VERSION 不低于当前版本（默认 $SCRIPT_VERSION，按 release_version_gt 比较：
# 1.5.7 高于 1.5.7-dev.N），防止镜像返回的错误页、截断内容或过期缓存覆盖当前脚本。
# 不通过时打印原因并返回 1。
validate_script_update() {
    local file="$1"
    local current_version="${2:-$SCRIPT_VERSION}"
    local new_version

    if [ ! -s "$file" ]; then
        echo -e "${YELLOW}下载的脚本为空或不存在${NC}"
        return 1
    fi
    if [ "$(tail -n 1 "$file")" != "$TR_SH_END_MARKER" ]; then
        echo -e "${YELLOW}下载的脚本不完整（最后一行不是 ${TR_SH_END_MARKER}），可能被截断或不是 tr.sh${NC}"
        return 1
    fi
    if ! bash -n "$file" 2>/dev/null; then
        echo -e "${YELLOW}下载的脚本未通过 bash -n 语法检查${NC}"
        return 1
    fi
    new_version=$(grep -m 1 '^SCRIPT_VERSION=' "$file" | cut -d'"' -f2)
    if ! [[ "$new_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]; then
        echo -e "${YELLOW}下载的脚本缺少有效的 SCRIPT_VERSION${NC}"
        return 1
    fi
    if [ -n "$current_version" ] && release_version_gt "$current_version" "$new_version"; then
        echo -e "${YELLOW}下载的脚本版本 ${new_version} 低于当前版本 ${current_version}，可能是镜像的过期缓存，拒绝降级${NC}"
        return 1
    fi
    return 0
}

# script_raw_url IDX：镜像 IDX 上本仓库 main 分支的 tr.sh 地址。
script_raw_url() {
    echo "$(mirror_field "$1" 4)/ShourGG/tr-panel-go/main/tr.sh"
}

# fetch_script_update URL FILE [MAX_TIME [RETRIES]]：把 URL 下载到 FILE 并用 validate_script_update 校验；
# 通过时返回 0，否则删除 FILE 并返回 1。
fetch_script_update() {
    local url="$1"
    local script_tmp="$2"
    echo -e "${BLUE}下载地址: ${url}${NC}"
    if download_file "${url}?nocache=$(date +%s%N)" "$script_tmp" "${3:-}" "${4:-}" "$SCRIPT_MAX_BYTES" && validate_script_update "$script_tmp"; then
        return 0
    fi
    rm -f "$script_tmp"
    return 1
}

# 菜单 [6]：把新脚本下载到临时文件，校验通过后才在同一目录内原子替换，并保留原脚本的权限；任何一步失败都不改动当前脚本。
# 新脚本会以 root 身份运行，而 validate_script_update 只能确认它完整、版本不低，不能确认它来自本仓库，所以来源有先后：
# 1. 先不经镜像、直接从 raw.githubusercontent.com 获取（时限 SCRIPT_DIRECT_TIMEOUT 秒）；
# 2. 失败时才用当前所选的镜像（[12] 切换），成功时注明脚本是该镜像提供的副本；
# 3. 仍然失败时，其他镜像（用户没有选择的第三方服务）要用户确认后才会依次尝试，默认不尝试。
install_script_update() {
    local script_path="$1"
    local tmp_dir
    local script_tmp
    local source_name=""
    local idx
    local names=""
    local confirm=""
    local -a others=()

    if [ -z "$script_path" ] || [ ! -f "$script_path" ]; then
        echo -e "${RED}错误: 当前脚本不是本地文件（例如通过 curl | bash 运行），无法原地更新，请重新下载 tr.sh${NC}"
        return 1
    fi
    # 临时目录与脚本在同一文件系统，mv 才是原子替换；mktemp -d 建的目录权限为 700，他人无法抢先放置同名文件。
    if ! tmp_dir=$(mktemp -d "$(dirname "$script_path")/.tr.sh.update.XXXXXX"); then
        echo -e "${RED}错误: 无法在脚本所在目录创建临时目录，保留当前脚本${NC}"
        return 1
    fi
    script_tmp="$tmp_dir/tr.sh"

    if fetch_script_update "${GITHUB_DIRECT_RAW}/ShourGG/tr-panel-go/main/tr.sh" "$script_tmp" "$SCRIPT_DIRECT_TIMEOUT" "$SCRIPT_DIRECT_RETRIES"; then
        source_name="github"
    else
        echo -e "${YELLOW}无法直接从 GitHub 获取通过校验的 tr.sh${NC}"
        if validate_mirror_index "$MIRROR_IDX" && ! mirror_raw_is_github "$MIRROR_IDX"; then
            echo -e "${YELLOW}改用当前所选的镜像 $(mirror_field "$MIRROR_IDX" 1)...${NC}"
            if fetch_script_update "$(script_raw_url "$MIRROR_IDX")" "$script_tmp"; then
                source_name=$(mirror_field "$MIRROR_IDX" 1)
            fi
        fi
    fi

    if [ -z "$source_name" ]; then
        for ((idx = 0; idx < ${#MIRRORS[@]}; idx++)); do
            if [ "$idx" = "$MIRROR_IDX" ] || mirror_raw_is_github "$idx"; then
                continue
            fi
            others+=("$idx")
            names+="${names:+、}$(mirror_field "$idx" 1)"
        done
        if [ "${#others[@]}" -gt 0 ]; then
            echo -e "${YELLOW}GitHub 和当前所选的镜像都未能提供通过校验的 tr.sh。${NC}"
            echo -e "${YELLOW}其他镜像（${names}）是你没有选择的第三方服务：它们提供的脚本只能校验完整性和版本号，不能确认与 GitHub 上的 tr.sh 一致，而 tr.sh 以 root 身份运行。${NC}"
            read -r -p "仍要依次尝试这些镜像吗？[y/N]: " confirm || confirm=""
            case "$confirm" in
                [yY] | [yY][eE][sS])
                    for idx in "${others[@]}"; do
                        if fetch_script_update "$(script_raw_url "$idx")" "$script_tmp"; then
                            source_name=$(mirror_field "$idx" 1)
                            break
                        fi
                        echo -e "${YELLOW}该镜像未能提供通过校验的脚本，尝试下一个...${NC}"
                    done
                    ;;
                *)
                    echo -e "${YELLOW}未尝试其他镜像${NC}"
                    ;;
            esac
        fi
    fi

    if [ -z "$source_name" ]; then
        rm -rf "$tmp_dir"
        echo -e "${RED}错误: 未能获取通过校验的脚本，保留当前脚本；可以用 [12] 切换镜像后重试${NC}"
        return 1
    fi
    if ! chmod --reference="$script_path" "$script_tmp" || ! mv -f "$script_tmp" "$script_path"; then
        rm -rf "$tmp_dir"
        echo -e "${RED}错误: 替换脚本失败，保留当前脚本${NC}"
        return 1
    fi
    rm -rf "$tmp_dir"
    if [ "$source_name" = github ]; then
        echo -e "${GREEN}新脚本直接来自 GitHub（raw.githubusercontent.com）${NC}"
    else
        echo -e "${YELLOW}注意: 无法直接从 GitHub 获取 tr.sh，新脚本是镜像 ${source_name} 提供的副本：只校验了完整性与版本号，不能确认它与 GitHub 上的 tr.sh 一致${NC}"
    fi
    return 0
}

# 更新脚本：默认更新启动时解析好的 SCRIPT_SELF，不能在这里解析 $0——此时 shell 可能已经 cd 到安装目录。
update_script() {
    local script_path
    echo -e "${GREEN}更新脚本...${NC}"
    script_path=$(realpath "${1:-${SCRIPT_SELF:-}}" 2>/dev/null) || script_path=""
    if ! install_script_update "$script_path"; then
        exit 1
    fi
    echo -e "${GREEN}脚本已更新至最新版本，请重新运行: $script_path${NC}"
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

# 趁主流程还没有 cd（菜单 [0]/[4]/[5] 会进入安装目录），把正在运行的脚本解析成绝对路径，供菜单 [6] 更新脚本使用。
# curl ... | bash 运行时 BASH_SOURCE 为空、没有脚本文件，SCRIPT_SELF 留空，[6] 会拒绝原地更新。
SCRIPT_SELF=$(realpath "${BASH_SOURCE[0]:-}" 2>/dev/null) || SCRIPT_SELF=""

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
                PORT_FROM_CLI=1
                shift 2
                ;;
            --port=*)
                PORT="${1#*=}"
                PORT_FROM_CLI=1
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

# 下面这一行必须是文件的最后一行：菜单 [6] 只接受以它结尾的脚本（见 validate_script_update），
# 在两条顶层命令之间被截断的下载同样能通过 bash -n，只有缺少这行才能被识别出来。
# tr.sh end
