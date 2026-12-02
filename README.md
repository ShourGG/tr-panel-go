<div align="center">

<img src="https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/.github/terraria-logo.png" width="80" alt="TR Panel Logo" />

# TR Panel Go

**轻量、高性能的泰拉瑞亚服务器管理面板**

*基于 Go 构建 · 单文件部署 · 面向自部署*

<br/>

[![Go Version](https://img.shields.io/badge/Go-1.21+-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://golang.org)
[![License](https://img.shields.io/badge/License-CC%20BY--NC%204.0-lightgrey?style=for-the-badge)](LICENSE)
[![Release](https://img.shields.io/github/v/release/ShourGG/tr-panel-go?style=for-the-badge&color=brightgreen&logo=github)](https://github.com/ShourGG/tr-panel-go/releases)

[![Stars](https://img.shields.io/github/stars/ShourGG/tr-panel-go?style=flat-square&logo=github&label=Stars)](https://github.com/ShourGG/tr-panel-go/stargazers)
[![Forks](https://img.shields.io/github/forks/ShourGG/tr-panel-go?style=flat-square&logo=github&label=Forks)](https://github.com/ShourGG/tr-panel-go/network)
[![Issues](https://img.shields.io/github/issues/ShourGG/tr-panel-go?style=flat-square&logo=github&label=Issues)](https://github.com/ShourGG/tr-panel-go/issues)
[![Last Commit](https://img.shields.io/github/last-commit/ShourGG/tr-panel-go?style=flat-square&logo=github&label=Last%20Commit)](https://github.com/ShourGG/tr-panel-go/commits)
[![Code Size](https://img.shields.io/github/languages/code-size/ShourGG/tr-panel-go?style=flat-square&label=Code%20Size)](https://github.com/ShourGG/tr-panel-go)
[![Top Language](https://img.shields.io/github/languages/top/ShourGG/tr-panel-go?style=flat-square)](https://github.com/ShourGG/tr-panel-go)

<br/>

[快速安装](#快速安装) · [界面预览](#界面预览) · [功能特性](#功能特性) · [技术栈](#技术栈) · [问题反馈](https://github.com/ShourGG/tr-panel-go/issues)

</div>

---

## 项目简介

**TR Panel Go** 是一款专为泰拉瑞亚游戏服务器设计的 Web 管理面板，提供可视化界面和 Go 后端服务。

- **高性能**：Go 原生并发，API 响应 ~100ms，页面加载 ~78ms
- **零依赖部署**：前端静态资源内嵌进单一可执行文件，`wget` 即装即用
- **双模式支持**：原版泰拉瑞亚房间管理 + TShock 插件服模式无缝切换
- **国际化**：完整中英文双语界面
- **版本自检**：面板与脚本均支持自动检测新版本并提示更新

---

## 快速安装

> **系统要求：** Linux `amd64`，Ubuntu 24.04 或 Debian 12，需要正在运行的 systemd。Debian 12 的 .NET 自动配置需要包含此分支改动的版本。

**快速安装（wget）**

```bash
wget -O tr.sh https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh && chmod +x tr.sh && ./tr.sh
```

**快速安装（curl）**

```bash
curl -o tr.sh https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh && chmod +x tr.sh && ./tr.sh
```

运行后选择 **`[0] 下载并启动`**，默认访问端口：**`8800`**

**服务器非交互一键安装**

发布后可以直接执行下面一条命令。它会下载指定版本、保留已有 `data` / 世界 / 备份、创建或更新 systemd 服务，并通过本机 HTTP 检查后再报告成功：

```bash
rm -f /tmp/tr.sh && (curl -fsSL --retry 3 --connect-timeout 10 --max-time 30 https://ghfast.top/https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh -o /tmp/tr.sh || curl -fsSL --retry 3 --connect-timeout 10 --max-time 30 https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh -o /tmp/tr.sh) && chmod +x /tmp/tr.sh && /tmp/tr.sh --install --port 8800 --version v1.5.2
```

如果使用 GitHub 直连较慢，把 `--version` 后的标签换成已发布的版本即可；不要把 `80`、`443` 或已被其他程序占用的 `7500` 当作面板端口。

### 新机一键初始化

将本分支的 `tr.sh` 放到 Ubuntu 24.04 或 Debian 12 的 `amd64` 测试机上。先查看安装计划，再执行初始化。

```bash
bash ./tr.sh --init --check --port 8800 --steamcmd-deps
sudo bash ./tr.sh --init --port 8800 --steamcmd-deps
```

`--check` 只检查系统、systemd、端口和所需的软件包。正式初始化会补齐缺失的依赖、安装面板并通过本机健康检查。`--steamcmd-deps` 会一起准备 SteamCMD 的 32 位运行库，SteamCMD 程序可在面板的「游戏安装」页准备。再次执行初始化时，检测到健康的现有面板就会保留该实例。需要指定发行版时可追加 `--version v1.5.2`。在 Debian 12 上使用自动 .NET 安装需要包含该功能的面板版本。

### Debian 12

在最小化 Debian 12（Bookworm）上，先以 root 安装脚本的依赖。

```bash
apt-get update
apt-get install -y bash curl ca-certificates coreutils
```

原版服务端无需安装系统 .NET。面板从 Microsoft 的 Debian 12 软件源按需安装 TShock 5 的 .NET 6、TShock 6 的 .NET 9 和 tModLoader 的 .NET 8。TShock 的“修复 .NET 环境”会重装目标运行时及所需的启动组件，并保留其他 .NET 运行时。网络需要能访问 Debian 和 Microsoft 软件源，以及所选游戏服务端的下载站点。使用 Workshop 时还需访问 Steam 下载服务。

Linux 上 SteamCMD 首次自更新较慢时，可在面板进程环境或工作目录的 `.env` 中设置 `STEAMCMD_UPDATE_CDN=akamai`。使用安装脚本部署时，工作目录为 `/opt/tr-panel`。重启面板后再准备 SteamCMD，首次尝试将使用 Valve 的 Akamai 更新源，失败后自动使用 SteamCMD 默认源重试。此设置仅用于 SteamCMD 初始化的自更新阶段。

### 本地构建与发布

`web/dist` 是 Go 二进制嵌入的前端资源，`frontend/dist` 是同一产物的镜像。使用 `-PrepareFrontend` 生成并同步两份目录，再把它们与版本修改一起提交。正式打包从这个干净的提交重新构建前端，逐文件核对两份目录，然后生成 Linux `amd64` 单文件、`SHA256SUMS` 和构建清单。

先将 `frontend/package.json`、`frontend/package-lock.json`、`buildinfo/version.go` 和界面版本号统一为新版本。准备好候选分支后执行以下命令。

```powershell
$version = 'v1.5.2'
.\tools\build-release.ps1 -Version $version -PrepareFrontend
git add -- buildinfo/version.go frontend/package.json frontend/package-lock.json frontend/src/views/layout/MainLayoutNew.vue frontend/dist web/dist
git commit -m "release: $version"
.\tools\build-release.ps1 -Version $version
```

GitHub 发布前，将验收通过的提交合入主分支。如果合入产生新提交，从最终提交重新打包。推送该提交和对应的新标签后，运行 `tools/publish-release.ps1 -Version $version`，稳定版额外传入 `-Stable`。发布脚本会核对远端标签、清单、校验和及二进制内嵌的提交，并拒绝覆盖已有 GitHub Release。


---

## 界面预览

<table>
  <tr>
    <td align="center"><b>登录界面</b></td>
    <td align="center"><b>仪表盘</b></td>
  </tr>
  <tr>
    <td><img src=".github/login.png" alt="登录页面"/></td>
    <td><img src=".github/dashboard.png" alt="仪表盘"/></td>
  </tr>
  <tr>
    <td align="center"><b>插件服务器管理</b></td>
    <td align="center"><b>安装脚本菜单</b></td>
  </tr>
  <tr>
    <td><img src=".github/plugin-server.png" alt="插件服务器"/></td>
    <td><img src=".github/script-menu.png" alt="脚本菜单"/></td>
  </tr>
</table>

---

## 功能特性

### 服务器管理
- 多房间实例创建、启停控制与状态监控
- WebSocket 实时日志推送，延迟 <50ms
- TShock 版本自动检测与适配

### 玩家管理
- 在线玩家列表与实时状态
- 会话记录、历史统计、活动审计
- 踢出、封禁等管理操作

### 插件生态
- 插件安装、卸载、热重载
- 插件配置文件可视化编辑（Monaco Editor）
- TShock 数据库直连管理

### 系统功能
- 在线文件管理器（上传 / 下载 / 编辑 / 删除）
- 自动备份与恢复
- 定时任务调度（cron 表达式）
- CPU / 内存 / 磁盘 / 网络实时监控图表

---

## 技术栈

| 层级 | 技术 |
|------|------|
| 后端语言 | Go 1.21+ |
| Web 框架 | Gin |
| 实时通信 | gorilla/websocket |
| 数据库 | SQLite 3 |
| 认证 | JWT Token |
| 任务调度 | robfig/cron |
| 前端框架 | Vue 3 + TypeScript |
| UI 组件 | Tailwind CSS + shadcn/ui |
| 代码编辑器 | Monaco Editor |
| 图表 | ECharts |

---

## 可选：下载直出加速

如果面板部署在反向代理后面，只有代理的实际地址可以配置到 `TRUSTED_PROXIES`，例如
`TRUSTED_PROXIES=127.0.0.1,::1`。未配置时面板不信任客户端提交的
`X-Forwarded-For`，限流按 TCP 对端地址计算，避免伪造请求头绕过 IP 限流。

面板默认可以直接由 Go 进程完成备份下载、文件下载。  
如果你前面还有 Nginx，也可以开启 `X-Accel-Redirect`，让备份 zip 和文件管理里的普通文件由 Nginx 直出，减轻 Go 进程压力。

`.env` 示例：

```bash
DOWNLOAD_TICKET_TTL=90
DOWNLOAD_ACCEL_ENABLED=true
DOWNLOAD_ACCEL_TYPE=nginx
DOWNLOAD_ACCEL_BACKUP_PREFIX=/__downloads/backups
DOWNLOAD_ACCEL_DATA_PREFIX=/__downloads/data
```

Nginx 示例：

```nginx
location /__downloads/backups/ {
    internal;
    alias /opt/tr-panel/data/backups/;
}

location /__downloads/data/ {
    internal;
    alias /opt/tr-panel/data/;
}
```

说明：

- 不配 Nginx 也能正常下载，面板会自动回退到 Go 直出
- 目录打包下载、动态 zip 下载仍然走 Go 流式输出
- 下载链接改为短时票据，不再把长期登录 token 直接挂在 URL 上

---

## 性能基准

| 指标 | 数值 |
|------|------|
| API 平均响应时间 | ~100ms |
| 页面首次加载 | ~78ms |
| LCP（最大内容渲染） | ~105ms |
| 数据库查询优化幅度 | 50–80% |
| 打包产物大小 | ~15MB（含完整前端） |

---

## 脚本管理菜单

```
[0]  下载并启动服务     [1]  启动服务
[2]  停止服务          [3]  重启服务
[4]  更新面板          [5]  强制更新
[6]  更新脚本          [7]  查看状态
[8]  查看日志          [9]  修改端口
[10] 卸载面板          [11] 退出
```

> 脚本会在每次启动时自动检测自身是否有新版本，有更新时醒目提示。

---

## 开源协议

本项目采用 [CC BY-NC 4.0](LICENSE) 协议。

- 允许个人学习、非商业使用与二次分发
- **禁止商业使用** — 不得用于盈利项目或商业产品

---

## 作者

由 **[ShourGG](https://github.com/ShourGG)** 独立开发与维护。

如果这个项目对你有帮助，欢迎点个 Star 支持。

---

<div align="center">

[回到顶部](#tr-panel-go)

</div>
