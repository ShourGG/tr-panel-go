<div align="center">

<a href="https://github.com/ShourGG/tr-panel-go">
  <img src=".github/terraria-logo.png" width="96" height="96" alt="TR Panel Go Logo" />
</a>

# TR Panel Go

### 轻量、高性能、面向自部署的泰拉瑞亚全栈 Web 管理面板

*基于 Go 1.24 + Vue 3 构建 · 单文件零依赖部署 · 原版 / tModLoader / TShock 5 & 6 三端通吃*

<br/>

<!-- Row 1: Release, Downloads & License -->
[![Release](https://img.shields.io/github/v/release/ShourGG/tr-panel-go?style=for-the-badge&logo=github&color=22C55E&label=Release)](https://github.com/ShourGG/tr-panel-go/releases/latest)
[![Pre-Release](https://img.shields.io/github/v/release/ShourGG/tr-panel-go?include_prereleases&style=for-the-badge&logo=github&color=0EA5E9&label=Latest%20Tag)](https://github.com/ShourGG/tr-panel-go/releases)
[![Downloads](https://img.shields.io/github/downloads/ShourGG/tr-panel-go/total?style=for-the-badge&logo=icloud&logoColor=white&color=6366F1&label=Downloads)](https://github.com/ShourGG/tr-panel-go/releases)
[![License](https://img.shields.io/badge/License-CC%20BY--NC%204.0-64748B?style=for-the-badge&logo=creativecommons&logoColor=white)](LICENSE)

<!-- Row 2: Tech Stack Badges -->
[![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev/)
[![Gin](https://img.shields.io/badge/Gin-Web%20Framework-008ECF?style=for-the-badge&logo=gin&logoColor=white)](https://gin-gonic.com/)
[![Vue 3](https://img.shields.io/badge/Vue-3.4-4FC08D?style=for-the-badge&logo=vuedotjs&logoColor=white)](https://vuejs.org/)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.x-3178C6?style=for-the-badge&logo=typescript&logoColor=white)](https://www.typescriptlang.org/)
[![Vite](https://img.shields.io/badge/Vite-8.x-646CFF?style=for-the-badge&logo=vite&logoColor=white)](https://vite.dev/)
[![Tailwind CSS](https://img.shields.io/badge/Tailwind-3.x-06B6D4?style=for-the-badge&logo=tailwindcss&logoColor=white)](https://tailwindcss.com/)
[![SQLite](https://img.shields.io/badge/SQLite-3%20WAL-003B57?style=for-the-badge&logo=sqlite&logoColor=white)](https://www.sqlite.org/)

<!-- Row 3: Ecosystem & Capabilities -->
[![Vanilla](https://img.shields.io/badge/Terraria-Vanilla-10B981?style=flat-square&logo=steam&logoColor=white)](#功能全景)
[![tModLoader](https://img.shields.io/badge/Mod-tModLoader-8B5CF6?style=flat-square&logo=steam&logoColor=white)](#功能全景)
[![TShock](https://img.shields.io/badge/Plugin-TShock%205%20%26%206-F59E0B?style=flat-square&logo=dotnet&logoColor=white)](#功能全景)
[![SteamCMD](https://img.shields.io/badge/Workshop-SteamCMD-1B2838?style=flat-square&logo=steam&logoColor=white)](#功能全景)
[![Single Binary](https://img.shields.io/badge/Deploy-Single%20Binary%20~15MB-0284C7?style=flat-square&logo=linux&logoColor=white)](#快速安装)
[![WebSocket](https://img.shields.io/badge/Logs-WebSocket%20%3C50ms-14B8A6?style=flat-square)](#性能基准)
[![i18n](https://img.shields.io/badge/i18n-中文%20%2F%20English-EC4899?style=flat-square)](#核心亮点)
[![Theme](https://img.shields.io/badge/Theme-Light%20%2F%20Dark%20%2F%20Auto-334155?style=flat-square)](#核心亮点)
[![JWT](https://img.shields.io/badge/Auth-JWT%20%2B%20Ticket-E11D48?style=flat-square&logo=jsonwebtokens&logoColor=white)](#可选下载直出加速)
[![Monaco](https://img.shields.io/badge/Editor-Monaco%20Editor-007ACC?style=flat-square)](#技术栈)
[![ECharts](https://img.shields.io/badge/Charts-ECharts%206-AA344D?style=flat-square)](#技术栈)
[![Platform](https://img.shields.io/badge/OS-Ubuntu%2024.04%20%7C%20Debian%2012%20amd64-E95420?style=flat-square&logo=ubuntu&logoColor=white)](#快速安装)

<!-- Row 4: Live GitHub Metrics -->
[![Stars](https://img.shields.io/github/stars/ShourGG/tr-panel-go?style=flat-square&logo=github&color=FACC15&label=Stars)](https://github.com/ShourGG/tr-panel-go/stargazers)
[![Forks](https://img.shields.io/github/forks/ShourGG/tr-panel-go?style=flat-square&logo=github&color=38BDF8&label=Forks)](https://github.com/ShourGG/tr-panel-go/network/members)
[![Watchers](https://img.shields.io/github/watchers/ShourGG/tr-panel-go?style=flat-square&logo=github&color=A78BFA&label=Watchers)](https://github.com/ShourGG/tr-panel-go/watchers)
[![Open Issues](https://img.shields.io/github/issues/ShourGG/tr-panel-go?style=flat-square&logo=github&color=FB923C&label=Issues)](https://github.com/ShourGG/tr-panel-go/issues)
[![Closed Issues](https://img.shields.io/github/issues-closed/ShourGG/tr-panel-go?style=flat-square&logo=github&color=4ADE80&label=Closed)](https://github.com/ShourGG/tr-panel-go/issues?q=is%3Aissue+is%3Aclosed)
[![Pull Requests](https://img.shields.io/github/issues-pr/ShourGG/tr-panel-go?style=flat-square&logo=github&color=818CF8&label=PRs)](https://github.com/ShourGG/tr-panel-go/pulls)
[![Last Commit](https://img.shields.io/github/last-commit/ShourGG/tr-panel-go?style=flat-square&logo=git&logoColor=white&color=10B981&label=Last%20Commit)](https://github.com/ShourGG/tr-panel-go/commits/main)
[![Commit Activity](https://img.shields.io/github/commit-activity/m/ShourGG/tr-panel-go?style=flat-square&color=0EA5E9&label=Commits%2FMonth)](https://github.com/ShourGG/tr-panel-go/graphs/commit-activity)
[![Repo Size](https://img.shields.io/github/repo-size/ShourGG/tr-panel-go?style=flat-square&color=64748B&label=Repo%20Size)](https://github.com/ShourGG/tr-panel-go)
[![Code Size](https://img.shields.io/github/languages/code-size/ShourGG/tr-panel-go?style=flat-square&color=06B6D4&label=Code%20Size)](https://github.com/ShourGG/tr-panel-go)
[![Top Language](https://img.shields.io/github/languages/top/ShourGG/tr-panel-go?style=flat-square&color=00ADD8)](https://github.com/ShourGG/tr-panel-go)
[![Maintained](https://img.shields.io/badge/Maintained-Yes-22C55E?style=flat-square)](https://github.com/ShourGG/tr-panel-go/graphs/commit-activity)

<br/>

**[✨ 核心亮点](#核心亮点) · [🚀 快速安装](#快速安装) · [🖼️ 界面预览](#界面预览) · [🧩 功能全景](#功能全景) · [🛠️ 技术栈](#技术栈) · [⚡ 性能基准](#性能基准) · [📦 构建与发布](#本地构建与发布) · [💬 问题反馈](https://github.com/ShourGG/tr-panel-go/issues)**

</div>

---

<a id="核心亮点"></a>

## ✨ 核心亮点

**TR Panel Go** 是一款专为泰拉瑞亚（Terraria）开服玩家与服主打造的一体化 Web 管理面板，将 Vue 3 前端完整内嵌进单一 Go 二进制中，兼顾极致性能与开箱即用体验。

<table>
  <tr>
    <td width="33%" valign="top">
      <h4>⚡ 单文件零依赖部署</h4>
      静态编译纯 Go 二进制（约 15MB），完整内嵌前端资源，无需 Node.js / Docker / 外部数据库，一条命令即可落地 systemd 服务。
    </td>
    <td width="33%" valign="top">
      <h4>🎮 三端通吃 · 双模式切换</h4>
      同时支持 <b>原版 Terraria</b>、<b>tModLoader 模组服</b> 与 <b>TShock 5 / 6 插件服</b>；一键在「多房间模式」与「插件服模式」之间切换。
    </td>
    <td width="33%" valign="top">
      <h4>🧩 创意工坊 & 插件生态</h4>
      内置 SteamCMD 一键部署、创意工坊搜索下载、模组配置组管理、TShock 插件热管理、Monaco 可视化改配置与数据库直连。
    </td>
  </tr>
  <tr>
    <td width="33%" valign="top">
      <h4>📡 低延迟实时控制台</h4>
      基于 PTY 与 WebSocket 的实时终端流（延迟 &lt;50ms），支持 ANSI 彩色日志、实时过滤搜索与直接下发服务端命令。
    </td>
    <td width="33%" valign="top">
      <h4>🛡️ 运维自动化与安全</h4>
      内置 Cron 定时任务（自动备份/重启/清理/广播）、在线文件管理、短时下载票据、反代限流保护与 SQLite WAL 事务恢复。
    </td>
    <td width="33%" valign="top">
      <h4>🌐 双语界面 · 亮暗双主题</h4>
      原生支持 <b>简体中文 / English</b> 无缝切换、亮色 / 暗色 / 跟随系统三态主题，以及面板与安装脚本的自动版本检测更新。
    </td>
  </tr>
</table>

---

<a id="快速安装"></a>

## 🚀 快速安装

> [!IMPORTANT]
> **系统要求**：Linux `amd64`，支持 **Ubuntu 24.04 LTS** 和 **Debian 12**，需运行 systemd。请勿将 `80`、`443` 或已被其他服务占用的端口用作面板端口。

最小化 Debian 12 请先在 root shell 中运行 `apt-get update && apt-get install -y bash curl ca-certificates coreutils`。如使用 `wget` 下载安装脚本，还需安装 `wget`。

### 方式一：交互式安装脚本（推荐）

**使用 `wget`：**

```bash
wget -O tr.sh https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh && chmod +x tr.sh && ./tr.sh
```

**使用 `curl`：**

```bash
curl -o tr.sh https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh && chmod +x tr.sh && ./tr.sh
```

运行后选择 **`[0] 下载并启动`**，默认访问地址：`http://你的服务器IP:8800`。

### 方式二：服务器非交互一键安装

直接指定版本并自动下载、保留已有 `data` / 世界 / 备份、创建或更新 systemd 服务，并通过本机健康检查后返回成功：

```bash
rm -f /tmp/tr.sh && (curl -fsSL --retry 3 --connect-timeout 10 --max-time 30 https://gh-proxy.org/https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh -o /tmp/tr.sh || curl -fsSL --retry 3 --connect-timeout 10 --max-time 30 https://raw.githubusercontent.com/ShourGG/tr-panel-go/main/tr.sh -o /tmp/tr.sh) && chmod +x /tmp/tr.sh && /tmp/tr.sh --install --version v1.5.7
```

> [!TIP]
> 安装命令优先从 `gh-proxy.org` 获取脚本，获取失败时使用 GitHub 直连。安装脚本在查询版本、下载发布包或校验失败时会尝试其他镜像（校验规则见[面板更新的下载来源与校验](#面板更新的下载来源与校验)）。`--version` 可指定 [Releases](https://github.com/ShourGG/tr-panel-go/releases) 中的版本，省略时查询最新正式版。

> [!NOTE]
> 端口：新安装默认使用 8800；重装已安装的面板时（`--install`、`[0]`、`[5]`；`[4]` 不改动 service）沿用现有 service 中的端口。要指定或更换端口，在命令中加上 `--port`，例如 `--install --port 9000 --version v1.5.7`。脚本会在输出中注明所用的端口。以下情况脚本不做任何修改，并给出可以直接运行的 `--install --port` 命令：现有 service 中的端口无法识别（例如手动改成了其他写法，或有多行设置 `PORT`）；面板实际使用的端口被 drop-in（例如 `systemctl edit` 生成的 override.conf）或 `EnvironmentFile=` 覆盖，与 service 文件中的不同。

### 新机一键初始化

将上文下载的 `tr.sh` 放到 Ubuntu 24.04 或 Debian 12 的 `amd64` 服务器上。先查看安装计划，再在 root shell 中执行初始化（也可使用 sudo）。

```bash
bash ./tr.sh --init --check --port 8800 --steamcmd-deps
bash ./tr.sh --init --port 8800 --steamcmd-deps
```

`--check` 只检查系统、systemd、端口和所需的软件包。正式初始化会补齐缺失的依赖、安装面板并通过本机健康检查。`--steamcmd-deps` 会一起准备 SteamCMD 的 32 位运行库，SteamCMD 程序可在面板的「游戏安装」页准备。这些依赖都来自系统自带的 Ubuntu/Debian 软件源（或其镜像），更新软件包列表时按下文“SteamCMD 的 32 位运行库与软件源”的规则处理：安装要用到的系统软件源文件报错、或 apt 没有指明出错的软件源时，初始化停止；其他情况下脚本列出出错的软件源并继续，其中系统软件源会注明这次没有更新成功、沿用已有的软件包列表。再次执行初始化时，检测到健康的现有面板就会保留该实例。需要指定发行版时可追加 `--version v1.5.7`。

### Debian 12

原版服务端无需安装系统 .NET。面板从 Microsoft 的 Debian 12 软件源按需安装 TShock 5 的 .NET 6、TShock 6 的 .NET 9 和 tModLoader 的 .NET 8。TShock 的“修复 .NET 环境”会重装目标运行时及所需的启动组件，并保留其他 .NET 运行时。网络需要能访问 Debian 和 Microsoft 软件源，以及所选游戏服务端的下载站点。使用 Workshop 时还需访问 Steam 下载服务。

Linux 上，SteamCMD 初始化自更新会先使用 Valve 的 Akamai 更新源，失败后自动切换到 SteamCMD 内置源重试，每次尝试最多等待 15 分钟。若要让两次尝试都使用内置源，可在面板进程环境或工作目录的 `.env` 中设置 `STEAMCMD_UPDATE_CDN=default`，重启面板后再准备 SteamCMD。`STEAMCMD_UPDATE_CDN=akamai` 与默认配置一致。使用安装脚本部署时，面板的工作目录为 `/opt/tr-panel`。

### SteamCMD 的 32 位运行库与软件源

Linux 上 SteamCMD 需要 32 位运行库 lib32gcc-s1 和 lib32stdc++6。「游戏安装」页的一键准备会先安装它们；SteamCMD 已安装、只缺这两个运行库时，按钮显示为「补装 32 位运行库」，只补装运行库，不会重新下载 SteamCMD。

这两个软件包及其依赖 libc6-i386 都是 amd64 架构的软件包（64 位系统上的 32 位库，安装到 `/usr/lib32`），安装它们不需要 i386 架构。因此从 v1.5.7 起，一键准备不再执行 `dpkg --add-architecture i386`，只运行 `apt-get update` 和 `apt-get install -y lib32gcc-s1 lib32stdc++6`（`tr.sh --steamcmd-deps` 一直如此）。v1.5.6 及更早版本添加的 i386 架构会保留，apt 仍会下载各软件源的 i386 索引。只同步 amd64、但 Release 文件仍列出 i386 的镜像会对这些索引返回 404，apt 因此放弃更新整个套件，每次都沿用已有的软件包列表（见下文）：准备不会因此中断，但系统软件源一直得不到更新，安装可能因软件包列表过旧或缺失而失败。这时面板和 `tr.sh` 会提示移除 i386 架构：服务器上没有其他软件需要它时，执行 `sudo dpkg --remove-architecture i386`，之后 apt 不再下载 i386 索引，系统软件源即可正常更新（仍装有 i386 软件包时 dpkg 会拒绝移除）。

这两个软件包只来自系统自带的 Ubuntu/Debian 软件源或其镜像，所以只有这些软件源出错会中断准备。面板按 apt 的默认方式更新一次软件包列表（与 v1.5.6 的 `apt-get update` 相同，不像 .NET 安装那样先严格检查），再按结果处理：

- **其他软件源出错**：例如返回 404 的第三方源、没有 Release 文件或签名无效的软件源。面板在日志中记录 `[WARN] [SteamCMD]` 警告并列出这些软件源，然后继续安装；之后安装失败时，错误信息会一并列出它们。v1.5.6 遇到这种情况会直接失败。
- **apt 只给出警告的软件源**：连接超时、域名解析失败等暂时性的网络问题，apt 只给出 `W:` 警告并沿用已有的软件包列表。面板记录警告后继续安装，系统软件源也是如此（面板在 v1.5.6 中也会继续），日志中会单独写明“系统自带的软件源这次没有更新成功，沿用已有的软件包列表继续”；之后安装失败时，错误信息会列出这些软件源。
- **系统软件源报错**：apt 以 `E:` 报告安装要用到的系统软件源文件出错（例如 404、没有 Release 文件、签名无效、校验和不匹配）时，这一步失败。错误信息先列出这些文件，再另行列出同时没有更新成功的其他软件源。请确认服务器能访问这些软件源，或换用可以访问的镜像后重试。系统软件源中安装不直接读取的文件出错（见下文）不会中断准备，按上一条处理：apt 沿用该套件已有的软件包列表，日志写明是系统软件源这次没有更新成功。
- **看不出是哪个软件源出错**：apt 更新失败，但输出里没有指明软件源时（例如 apt 的更新钩子出错）同样会失败，请按其中的 `E:` 行修复。只提到软件源的其他警告（如 `Key is stored in legacy trusted.gpg keyring`）不算该软件源出错。

系统软件源按地址识别：路径以 `/ubuntu`、`/ubuntu-ports`、`/debian` 或 `/debian-security` 开头（如 `archive.ubuntu.com/ubuntu`、`security.debian.org/debian-security`、`mirrors.aliyun.com/ubuntu`），套件是当前版本的代号或它的 `-updates`、`-security`（Ubuntu 24.04 为 `noble`，Debian 12 为 `bookworm`）。在这些套件中，只有安装要用到的文件出错才会中断准备：整个套件的 `InRelease`/`Release` 文件，以及 `main` 组件的 `binary-amd64`、`binary-all` 软件包索引（这些运行库都在 `main` 中，都是 amd64 软件包）。套件中的其他文件出错不会中断准备，包括其他组件（如 `universe`）的索引，以及 `main` 中安装不直接读取的索引：`binary-i386`（例如只同步 amd64、但 Release 文件仍列出 i386 的镜像对它返回 404）、翻译（`i18n`）、AppStream 元数据（`dep11`）、command-not-found 元数据（`cnf`）、Contents 和源码索引（`source`）。但 apt 不会跳过这些文件：Release 文件列出的任何一个文件下载失败，apt 都会放弃这次对整个套件的更新，沿用该套件已有的软件包列表（包括 `main` 的 amd64 索引；从未更新成功过时则没有列表）。因此面板和 `tr.sh` 把它们记为系统软件源这次没有更新成功，而不是无关的软件源；之后安装失败时，错误信息会列出它们，出错的是 `binary-i386` 索引时还会提示移除 i386 架构（见上文）。这种识别有两类误判：路径更深的镜像（如 `example.com/pub/ubuntu`）会被当作其他软件源；地址结构与系统软件源相同的第三方软件源（如 `apt.kitware.com/ubuntu noble`、`archive.canonical.com/ubuntu noble partner`）会被当作系统软件源，整体无法更新时准备因此失败，错误信息会列出它的地址，修复或停用该软件源后重试即可；它的其他文件出错时，日志也会把它记为系统软件源没有更新成功。`tr.sh --init --steamcmd-deps` 安装初始化依赖时使用同样的规则。

### .NET 运行时安装慢或超时

TShock 5、tModLoader、TShock 6 分别需要 .NET 6、8、9。面板用 apt 安装：Ubuntu 22.04/24.04 使用 `ppa:dotnet/backports`（ppa.launchpadcontent.net），Debian 12 使用 packages.microsoft.com。服务器访问这些软件源很慢时（国内常见），安装进度会长时间停在 91%～93%。

- **总时限**：一次 .NET 安装或修复最多 30 分钟，其中各条 apt 命令共用这个时限，单条命令（如下载运行时）可以用满剩余时间。超时后安装停止，并提示可以怎么处理。要延长，在 `/opt/tr-panel/.env` 中设置 `TR_PANEL_DOTNET_INSTALL_TIMEOUT=60m`（也可以直接写分钟数，如 `60`）。
- **代理**：在 `/opt/tr-panel/.env` 中设置 `TR_PANEL_DOTNET_PROXY=http://代理主机:端口`，保存后重新安装。这个代理只用于 .NET 的安装和修复（apt-get、add-apt-repository 和下载 Microsoft 软件源包），以 `http_proxy`/`https_proxy` 环境变量传给这些命令，不会出现在命令行里，因此可以带用户名和密码。如果 `/etc/apt` 中已经配置了 `Acquire::http::Proxy`，apt 以该配置为准。云服务器的内网软件源镜像（如 `mirrors.tencentyun.com`、`mirrors.cloud.aliyuncs.com`）通常不能经外部代理访问，这时在 `.env` 中再加一行 `no_proxy=该镜像域名`（多个用逗号分隔），apt 会直连这些主机。
- **自行安装**：也可以用自己的镜像或代理先在服务器上装好运行时。`dotnet --list-runtimes` 能列出所需版本（如 `Microsoft.NETCore.App 9.0.x`）时，面板会跳过这一步。
- **dpkg 被中断**：提示 dpkg 上次运行被中断时，先在服务器上执行 `sudo dpkg --configure -a`，完成后再重试。
- **软件源报错**：更新软件包列表时先严格检查（`APT::Update::Error-Mode=any`）：.NET 软件源（`ppa.launchpadcontent.net` 上的 dotnet PPA 或 packages.microsoft.com）无法更新时，这一步立即失败，避免之后只报“找不到 dotnet-runtime 软件包”；只有其他软件源出错时（例如服务器访问不到的第三方源），面板记录警告，按 apt 的默认方式重新更新后继续安装，之后安装失败时会一并列出这些软件源。错误信息中看不出是哪个软件源出错时同样会失败，请按其中的 `E:` 行修复。
- **修复 .NET**：修复会先添加 .NET 软件源并更新软件包列表，成功后才卸载旧的 .NET 运行时再重新安装，所以软件源出错时，现有的运行时保持不变。
- **运行时检查超时**：`dotnet --list-runtimes` 没有及时返回时（例如 dotnet 位于无响应的网络挂载上），面板不会把 TShock 当成缺少运行时：创建或修改 TShock 房间时会提示检查超时（`SERVER_CHECK_TIMEOUT`），而不是“未安装”；房间表单中显示“检测超时”和说明，稍后重试即可。

面板每次开始 .NET 安装或修复时都会重新读取 `.env`，但只补充它还没有的变量：新添加的设置保存后直接重试即可生效，不需要重启面板；修改或删除面板已经读取过的设置，要执行 `systemctl restart tr-panel` 才生效。重启面板会停止所有运行中的房间，请在房间空闲时执行。

### 模组上传大小限制

「上传 MOD」默认最多接受 1024 MiB（1 GiB）的 `.tmod` 文件，并检查文件头，不是 tModLoader 生成的 `.tmod` 文件会被拒绝。要调整上限，在 `/opt/tr-panel/.env` 中设置 `MOD_UPLOAD_MAX_MB`（整数，单位 MiB，例如 `MOD_UPLOAD_MAX_MB=2048`）。面板每次上传前都会重新读取 `.env`，新添加的这一行保存后重新上传即可生效，不需要重启；修改面板已经读取过的值，则要重启面板（同样会停止运行中的房间）。通过 Nginx 等反向代理访问时，还要调大代理自身的上传大小限制和超时（如 `client_max_body_size`、`proxy_read_timeout`），否则大文件会在到达面板前被代理拒绝或中断。

### 脚本管理菜单一览

```text
[0]  下载并启动服务     [1]  启动服务
[2]  停止服务          [3]  重启服务
[4]  更新面板          [5]  强制更新
[6]  更新脚本          [7]  查看状态
[8]  查看日志          [9]  修改端口
[10] 卸载面板          [11] 退出
[12] 切换 GitHub 镜像   [13] 切换更新通道
[14] 设置 Steam API Key
```

> [!NOTE]
> 脚本每次启动会自动检测自身与面板是否有新版本，有更新时会给出醒目提示。

### 面板更新的下载来源与校验

面板内的「一键升级」和 `tr.sh` 的安装与更新（`--install`、`[0]`、`[4]`、`[5]`）按同一套规则下载和校验发布包：

- **版本信息**：面板先查询 `api.github.com`，失败时才改用第三方代理（`cors.isteed.cc`、`gh.noki.icu`）；`tr.sh` 同样先直接查询 `api.github.com`（超时较短），失败时才依次查询镜像（所选镜像优先）。代理或镜像可以返回任意版本号，因此下载地址始终固定为本仓库该版本的 GitHub Releases 地址，版本号必须是 `vX.Y.Z` 或 `vX.Y.Z-预发布标识`；stable 通道只接受不带 `-` 的版本号，不论版本信息是否把它标为预发布；dev 通道取开发预发布与正式版中版本最高的一个。更新提示中的「查看发布」链接同样固定为本仓库该版本的 GitHub 页面。
- **SHA256SUMS**：先不经镜像、直接从 `github.com` 获取（超时较短）；获取失败时才改用镜像，并且不使用提供版本信息的那个代理或镜像（同一主机上的其他镜像地址也不使用）。这样，即使某个代理宣布了一个伪造的版本，它也无法同时为自己的二进制提供配套的校验值。`github.com` 明确答复该版本没有 `SHA256SUMS`（HTTP 404/410，即本仓库没有这个版本）时直接拒绝，不会改用镜像。版本号由 `api.github.com` 直接给出时，所有镜像（包括所选镜像）都可以提供 `SHA256SUMS`；只有某个镜像代替 GitHub 给出版本号、而其他来源又都取不到 `SHA256SUMS` 时，`tr.sh` 才会拒绝并提示换镜像重试，或用 `tr.sh --install --version vX.Y.Z` 指定版本（不查询版本号，数据和端口保留）。直接来自 GitHub 的 `SHA256SUMS`（面板内升级时还包括与 GitHub API `digest` 一致的）是最终依据；镜像提供的 `SHA256SUMS` 如果与所有下载源的二进制都不一致（可能是错误或伪造的副本），会改用下一个镜像的 `SHA256SUMS` 再核对，单个镜像挡不住安装或升级。
- **二进制**：可以来自任何下载源（镜像优先，最后是 GitHub），但必须与上述 `SHA256SUMS` 中 `terraria-panel` 的 SHA-256 一致；不一致的下载源会被跳过，所有下载源都不一致时拒绝安装，当前版本保持不变。面板内升级时，如果版本信息直接来自 `api.github.com` 且附带 GitHub 计算的 `digest`（`sha256:...`），二进制还必须与该 digest 一致。面板内升级的每次下载都有总时限（`SHA256SUMS` 60 秒、二进制 10 分钟），一个卡住的下载源不会让升级一直挂起；面板和 `tr.sh` 的下载都有大小上限（二进制 256 MiB、`SHA256SUMS` 64 KiB），无尽的响应不会写满磁盘。
- **只能取自镜像时**：服务器无法访问 GitHub、`SHA256SUMS` 只能取自镜像时，校验只能确认下载完整，不能确认文件来自 GitHub 官方发布。面板的更新对话框会在升级成功后用黄色提示注明这一点和所用的镜像，并且不自动刷新页面，由你确认后刷新；`tr.sh` 的输出同样会注明。需要确认来源时，请在能访问 GitHub 的网络下更新。
- **不降级**：面板内升级和 `tr.sh` 的 `[4] 更新面板` 都会跳过比正在运行的版本更旧的版本（`[4]` 通过面板的 `/api/health` 读取运行中的版本，v1.5.7 起提供）。确需装回旧版本时，用 `tr.sh --install --version vX.Y.Z` 明确指定（数据和端口保留）。
- **手动升级命令**：在线升级失败时，更新对话框给出的手动命令只使用更新检查宣布的那个版本自己的 GitHub 下载地址，并在替换前用 `sha256sum -c` 校验；更新检查没有得到该版本可验证的下载地址时（例如版本信息来自异常的代理），对话框不提供手动命令，请改用 `tr.sh` 的 `[4]`。
- **更新脚本（`[6]`）**：新脚本以 root 身份运行，而校验只能确认它完整、版本不低于当前脚本，所以先不经镜像、直接从 `raw.githubusercontent.com` 获取；失败时才使用当前所选的镜像（`[12]` 或 `--mirror` 选择的镜像；安装和更新面板时自动改用过的其他镜像不算），并注明新脚本是镜像提供的副本；仍然失败时，其他镜像要你确认后才会尝试（默认不尝试）。新脚本的大小上限为 4 MiB。

### 房间控制台日志与玩家记录

面板从房间的控制台输出中识别玩家的加入、离开和 IP。v1.5.7 起，为了不让聊天内容或特殊的玩家名伪造这些记录：

- **日志标记**：房间日志文件（`/opt/tr-panel/logs/` 下）每行开头是面板写入的标记。`[STDOUT]` / `[STDERR]` 是服务器一次完整输出的一行；`[STDOUT+]` / `[STDERR+]` 是同一次输出中的多行之一（例如带换行的聊天、堆栈信息、过长行被切开的片段），永远不算玩家事件；`[STDOUT?]` / `[STDERR?]` 是边界无法确定的行，其中的加入或离开要等之后的完整行确认后才记录。网页上的控制台和日志统一显示为 `[STDOUT]` / `[STDERR]`；用 `grep` 等外部工具读取日志文件时会看到这些标记。
- **日志只读**：文件管理中的房间控制台日志只能查看，不能保存修改，以免手工改动伪造玩家事件。
- **玩家名原样保留**：解析时只去掉面板自己写入的一个标记，不再去掉 `: ` 提示符、颜色代码、日志标签或时间戳，所以 `> alice`、`[Info] Bob`、`12:34:56 Bob` 都是各自独立的玩家；包含 `: `（冒号加空格）或换行的玩家名不会作为加入、离开事件记录，也不会影响同名玩家。v1.5.7 之前已经被合并成一个玩家的记录不会自动拆分。
- **IP 只记录能确定的**：原版和 tModLoader 的加入行不带 IP，面板只在等待中的连接能唯一确定是这名玩家时才记录 IP，从不猜测；确定不了时这次会话不记录 IP（显示为未知），玩家资料保留上次已知的 IP。之后出现确切证据（例如其他候选连接断开）时会补上。注意：两名玩家的连接和加入相互重叠时（例如好友同时进入，tModLoader 同步模组较慢时很常见），两人的这次会话都可能一直没有 IP；没有对应加入或断开日志的待连接记录（例如名字含 `: ` 或换行的玩家、暂存未确认的加入、边界不确定的连接行、tModLoader 多行踢出提示）会在 3 分钟窗口内保留，期间间隔不足 3 分钟陆续进入的玩家会话同样不记录 IP，直到有 3 分钟无新加入将旧记录清空。TShock 在加入时会给出地址，不受影响。
- **兼容模式**：面板无法确认输出边界时（例如“监听端口”横幅的自检未通过、一次读取超过一个数据包、系统不支持 O_DIRECT 管道），该房间本次运行按 v1.5.6 的方式解析每一行，面板日志中会有 `mode=legacy` 的警告；此时聊天中用换行伪造的事件无法识别。
- **游玩时长**：会话时长按四舍五入计到秒（之前是直接舍去不足一秒的部分）；升级前已累计的总时长不会重新计算。
- **已知限制**：TShock 的颜色标签可能把一行输出拆开；在旧版服务器上停留在输入密码界面超过 3 分钟的连接会被遗忘，可能导致 IP 记错；面板重启后，重启前写入但尚未读取的日志行只能按文件时间推算离开时间；边界不确定的离开如果一直没有得到确认，只会让该玩家自己的游玩时长偏长。

### 创意工坊搜索：Steam Web API Key（可选）

面板不内置、也不提供共享的 Steam Web API Key（v1.5.2 起）。「创意工坊」页的在线搜索是可选功能，使用你自己的 `STEAM_API_KEY`。不想申请密钥也能安装模组：在创意工坊页的「按工坊 ID 安装」中填入工坊 ID 或 steamcommunity.com 链接，模组会通过 SteamCMD 匿名下载，不需要密钥。未配置密钥时，创意工坊页会显示这些说明和申请步骤。

申请前请注意：

- **密钥免费，但受限账号不能申请**：Steam 账号需在 Steam 商店累计消费至少 5 美元，否则属于受限账号，无法申请 Web API Key。
- **建议用小号申请**：Web API Key 能读取该账号的交易报价，泄露的密钥常被用于交易诈骗。

配置步骤：

1. 登录 Steam 后在 <https://steamcommunity.com/dev/apikey> 申请密钥（32 位十六进制字符）。
2. 任选一种方式保存密钥：
   - **脚本菜单（推荐）**：运行 `tr.sh`，选择 **`[14] 设置 Steam API Key`**。输入内容不会显示，格式会先校验。密钥保存到 `/opt/tr-panel/.env`（权限 `600`），然后重启面板并做健康检查。重启面板会停止所有运行中的房间（包括插件服和进行中的模组下载），面板重启后也不会自动启动它们，所以检测到这类进程（或无法确认）时，`[14]` 会先询问是否立即重启，默认不重启。选择不重启时密钥照样保存：运行中的面板每次读取配置（例如每次在线搜索）都会重新读取 `.env`，但只补充它还没有的变量，所以首次设置的密钥会在下一次在线搜索时自动生效，更换或清除已读取过的密钥则要在下次重启面板后生效；`[14]` 会按当时的情况说明何时生效。菜单中没有 `[14]` 时，先选择 `[6] 更新脚本`。
   - **手动配置**：在 `/opt/tr-panel/.env` 中写入一行（下面是示例假密钥）：

     ```bash
     STEAM_API_KEY=0123456789ABCDEF0123456789ABCDEF
     ```

     然后执行 `chmod 600 /opt/tr-panel/.env`。首次设置的密钥一般在下一次在线搜索时自动生效，无需重启；如果仍提示未配置，或替换、删除的是面板已读取过的密钥，再执行 `systemctl restart tr-panel`。重启同样会停止运行中的房间，请在房间空闲时执行。
3. 回到创意工坊页，点击「重试搜索」。

- **优先级**：面板从工作目录 `/opt/tr-panel` 读取 `.env`，但不会覆盖进程环境中已有的变量。如果 systemd service 或 drop-in 中设置了 `Environment="STEAM_API_KEY=..."`，以 service 中的值为准。`[0]` 下载并启动、`[5]` 强制更新和 `--install` 会把 service 中的 `STEAM_API_KEY` 迁移到 `.env`；`[14]` 保存或清除密钥时会移除 service 中的该行，并在 drop-in 等外部来源仍覆盖 `.env` 时给出警告。
- **更新与卸载**：`[4] 更新面板` 不会改动 `.env` 和 service；重装（`[0]`、`[5]`、`--install`）除上述迁移外不会改动 `.env`，更新失败回滚时 `.env` 中的密钥同样保留。`[10] 卸载面板` 会删除整个安装目录，包括 `.env`。
- **安全**：不要把密钥提交到仓库、贴到聊天或截图里。密钥泄露后，请在上述 Steam 页面撤销并重新申请，再用 `[14]` 更新。

#### 搜索结果、缓存与翻页

- **关键词搜索**：面板只向 Steam 发 1 次请求，取按相关度返回的前 100 个结果，在本地重新排序（标题匹配优先）后分页。同一关键词的所有页都来自这同一批结果，翻页、改每页数量都不会重复或遗漏。每个关键词最多能翻到 100 个结果，之后的结果翻不到，请换用更具体的关键词。不带关键词浏览时由 Steam 直接分页，总数最多显示 10000。
- **缓存**：查询结果缓存 30 分钟，保存在 `/opt/tr-panel/data/cache/workshop`，面板重启后仍按 Steam 返回结果的时间计算。Steam 暂时连不上或出错（超时、网络错误、限流、Steam 5xx 或返回的数据无效）时，如果有 7 天内的缓存，页面显示缓存结果并标注“结果可能不是最新（缓存于 …）”，没有缓存时提示查询失败。未配置密钥、密钥被拒绝（HTTP 401/403），或 Steam 以其他 4xx 拒绝请求（错误码 `STEAM_WORKSHOP_REQUEST_REJECTED`）属于配置问题，总是直接提示，不会改用缓存结果。
- **分页参数**：`GET /api/mods/search` 的 `page` 必须是 1–10000 的整数，`pageSize` 必须是 1–100 的整数（省略时分别为 1 和 20），否则返回 HTTP 400（错误码 `WORKSHOP_SEARCH_INVALID_PAGINATION`）。

#### 通过代理访问 Steam Web API

创意工坊搜索直接请求 `https://api.steampowered.com`，面板没有备用 API 端点或镜像设置。服务器访问 Steam 不稳定（例如国内线路经常超时）时，可以让面板通过代理访问：

1. 在 `/opt/tr-panel/.env` 中加入代理设置（下面是示例）：

   ```bash
   HTTPS_PROXY=http://127.0.0.1:7890
   NO_PROXY=192.168.0.0/16,10.0.0.0/8
   ```

   Steam Web API 使用 HTTPS，起作用的是 `HTTPS_PROXY`（`HTTP_PROXY` 只用于 `http://` 地址）。代理地址可以是 `http://`、`https://` 或 `socks5://`，省略协议时按 `http://` 处理，可以带用户名和密码（`http://user:pass@host:port`）。小写的 `https_proxy`、`no_proxy` 同样有效，大小写同时设置时以大写为准。
2. 执行 `systemctl restart tr-panel`。新增、修改或删除代理设置后都要重启面板：Go 只在面板发出第一个 HTTP(S) 请求时读取一次这些变量，之后不再重新读取，即使面板已经从 `.env` 读到了新值。重启会停止所有运行中的房间，请在房间空闲时操作。

注意：

- 代理对面板自身发出的 HTTP(S) 请求生效（检测公网 IP 的请求除外，见下一条），不只是创意工坊搜索，也包括服务端、插件等下载和版本检查。`localhost` 和回环地址（如 `127.0.0.1`）始终直连；其他不需要走代理的主机（如内网地址、云服务器的内网镜像）写进 `NO_PROXY`，用逗号分隔，可以是主机名、域名（同时匹配子域名）、IP 或 CIDR 网段。
- 面板检测服务器公网 IP 的请求不走代理，总是直连。服务器网卡上没有公网 IP 时（云服务器通常如此），面板通过外部网站（如 `api.ipify.org`）检测公网 IP，直连得到的是服务器自己的出口 IP，不会是代理的出口 IP。如果服务器只能通过代理访问外网，检测会失败，插件服页面显示“未配置公网IP”；服务器的出口 IP 与玩家连接用的 IP 不同时（例如经过 NAT 或端口转发），检测到的地址也不对。这两种情况请在 `.env` 中设置 `SERVER_IP=服务器公网IP`（修改后重启面板），面板会直接使用这个地址，不再检测。
- 面板启动的程序（SteamCMD、游戏服务端、.NET 安装用的 apt-get 等）也会继承这些变量，是否使用由程序自己决定。只想给 .NET 安装设置代理时，用前面的 `TR_PANEL_DOTNET_PROXY`。
- systemd service 或 drop-in 中的 `Environment="HTTPS_PROXY=..."` 优先于 `.env`。`[4] 更新面板` 不会改动 `.env`，代理设置会保留。

---

<a id="界面预览"></a>

## 🖼️ 界面预览

<table>
  <tr>
    <td align="center" width="50%"><b>🔐 登录界面</b></td>
    <td align="center" width="50%"><b>📊 仪表盘（房间模式 · v1.5.2）</b></td>
  </tr>
  <tr>
    <td><img src=".github/login.png" alt="登录界面"/></td>
    <td><img src=".github/dashboard.png" alt="仪表盘"/></td>
  </tr>
  <tr>
    <td align="center" width="50%"><b>🔌 插件服务器管理（TShock 模式）</b></td>
    <td align="center" width="50%"><b>🖥️ 安装脚本管理菜单</b></td>
  </tr>
  <tr>
    <td><img src=".github/plugin-server.png" alt="插件服务器管理"/></td>
    <td><img src=".github/script-menu.png" alt="安装脚本菜单"/></td>
  </tr>
</table>

---

<a id="功能全景"></a>

## 🧩 功能全景

| 功能域 | 核心能力 |
|---|---|
| **🏠 多房间与游戏管理** | 原版 / tModLoader / TShock 房间创建与启停控制 · 自定义世界大小 / 难度 / 邪恶类型 / 种子 · 现有世界导入与共享世界管理 · 一键安装/更新/卸载各版本服务端与 .NET 运行时修复 |
| **👥 玩家与统计分析** | 在线玩家实时列表与 IP 展示（只记录可确认的 IP） · 玩家会话历史与活动审计日志 · 踢出 / 封禁 / 解封命令 Outbox 事务追踪 · 支持 **小时 / 日 / 周 / 月** 颗粒度的游玩趋势与活跃排行图表 |
| **🧩 模组与创意工坊** | SteamCMD + 32 位运行库一键准备 · Steam 创意工坊在线搜索与下载 · 本地 MOD 上传（实时传输进度与服务端校验反馈） · 多套模组配置组（Profile）自由切换 |
| **🔌 TShock 插件服生态** | TShock 5 / 6 自动检测与兼容提示 · 插件上传、启用/禁用、卸载 · Monaco Editor 在线可视化编辑核心配置与插件配置 · TShock 数据库直连管理（用户 / 封禁 / 领地 / 传送点） |
| **🛠️ 运维工具与系统监控** | WebSocket 实时面板日志与服务端终端 · 在线文件管理器（上传 / 下载 / 压缩解压 / 重命名 / 在线编辑） · 手动与自动世界备份及恢复前校验 · Cron 定时任务调度 · CPU / 内存 / 磁盘 / 网络实时图表 |

---

<a id="技术栈"></a>

## 🛠️ 技术栈

| 层级 | 核心技术 | 说明 |
|---|---|---|
| **后端语言** | ![Go](https://img.shields.io/badge/Go-1.24+-00ADD8?style=flat-square&logo=go&logoColor=white) | 原生高并发、`CGO_ENABLED=0` 静态编译单文件 |
| **Web 与实时通信** | ![Gin](https://img.shields.io/badge/Gin-1.9-008ECF?style=flat-square&logo=gin&logoColor=white) ![WebSocket](https://img.shields.io/badge/gorilla-websocket-14B8A6?style=flat-square) | RESTful API、PTY 进程管理、低延迟日志推送 |
| **数据与调度** | ![SQLite](https://img.shields.io/badge/SQLite-WAL-003B57?style=flat-square&logo=sqlite&logoColor=white) ![Cron](https://img.shields.io/badge/robfig-cron%20v3-F59E0B?style=flat-square) | 纯 Go SQLite 驱动（零 CGO 依赖）、事务安全恢复、定时调度 |
| **安全与认证** | ![JWT](https://img.shields.io/badge/JWT-v5-E11D48?style=flat-square&logo=jsonwebtokens&logoColor=white) | JWT 登录鉴权、IP 限流、短时下载票据、路径越界防护 |
| **前端框架** | ![Vue 3](https://img.shields.io/badge/Vue-3.4-4FC08D?style=flat-square&logo=vuedotjs&logoColor=white) ![TS](https://img.shields.io/badge/TypeScript-5.x-3178C6?style=flat-square&logo=typescript&logoColor=white) ![Vite](https://img.shields.io/badge/Vite-8.x-646CFF?style=flat-square&logo=vite&logoColor=white) | Composition API、Pinia 状态管理、Vue Router、Vue I18n |
| **样式与可视化** | ![Tailwind](https://img.shields.io/badge/Tailwind%20CSS-3.x-06B6D4?style=flat-square&logo=tailwindcss&logoColor=white) ![ECharts](https://img.shields.io/badge/ECharts-6.x-AA344D?style=flat-square) ![Monaco](https://img.shields.io/badge/Monaco-Editor-007ACC?style=flat-square) | shadcn 风格组件原语、实时性能与统计图表、专业配置代码编辑器 |

<details>
<summary><b>📂 点击展开项目目录结构</b></summary>

```text
tr-panel-go/
├── main.go              # Go 服务主入口（//go:embed all:web/dist）
├── api/                 # HTTP / WebSocket 路由、房间/玩家/插件/工坊/文件安全接口与契约测试
├── db/                  # SQLite WAL 初始化与数据库迁移脚本
├── storage/             # 持久化数据访问层
├── services/            # 日志监听统计、TShock 配置与插件服服务
├── scheduler/           # Cron 定时任务调度器与执行器
├── roomcoord/           # 房间进程并发协调与跨进程锁
├── websocket/           # 实时广播中心
├── middleware/          # JWT 鉴权与请求限流中间件
├── frontend/            # Vue 3 + TypeScript + Vite 前端源码与路由契约测试
├── web/dist/            # Go 二进制实际内嵌的前端构建产物
├── tools/               # 本地测试、构建、哈希校验与 GitHub Release 发布脚本
└── tr.sh                # Linux 一键安装与服务管理脚本
```

</details>

---

<a id="性能基准"></a>

## ⚡ 性能基准

| 指标 | 实测表现 |
|---|---|
| API 平均响应时间 | `~100 ms` |
| 页面首次加载 | `~78 ms` |
| LCP（最大内容渲染） | `~105 ms` |
| WebSocket 实时日志延迟 | `< 50 ms` |
| 数据库查询优化幅度 | `50% – 80%` |
| 单文件打包体积（含完整前端） | `~15 MB` |

---

<a id="可选下载直出加速"></a>

## ⚙️ 可选：下载直出加速

<details>
<summary><b>点击展开反向代理与 Nginx <code>X-Accel-Redirect</code> 配置示例</b></summary>

如果面板部署在反向代理后面，只有代理的实际地址可以配置到 `TRUSTED_PROXIES`（例如 `TRUSTED_PROXIES=127.0.0.1,::1`）。未配置时面板不信任客户端提交的 `X-Forwarded-For`，限流按 TCP 对端地址计算，避免伪造请求头绕过 IP 限流。

面板默认由 Go 进程直接完成备份和文件下载；如果前面有 Nginx，也可开启 `X-Accel-Redirect` 让普通文件与备份 zip 由 Nginx 直出：

**`.env` 示例：**

```bash
DOWNLOAD_TICKET_TTL=90
DOWNLOAD_ACCEL_ENABLED=true
DOWNLOAD_ACCEL_TYPE=nginx
DOWNLOAD_ACCEL_BACKUP_PREFIX=/__downloads/backups
DOWNLOAD_ACCEL_DATA_PREFIX=/__downloads/data
```

**Nginx 示例：**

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

- 不配 Nginx 也能正常下载，面板会自动回退到 Go 直出；
- 目录打包下载、动态 zip 仍走 Go 流式输出；
- 下载链接使用短时票据，不再把长期登录 token 直接挂在 URL 上。

</details>

---

<a id="本地构建与发布"></a>

## 📦 本地构建与发布

<details>
<summary><b>点击展开完整本地构建、校验与 GitHub Release 发布流程</b></summary>

`web/dist` 是 Go 二进制嵌入的前端资源，`frontend/dist` 是同一产物的镜像。使用 `-PrepareFrontend` 生成并同步两份目录，再把它们与版本修改一起提交；正式打包会从干净提交重新构建前端、逐文件核对两份目录哈希，再生成 Linux `amd64` 单文件、`SHA256SUMS` 和 `build-manifest.json`。

先将 `frontend/package.json`、`frontend/package-lock.json`、`buildinfo/version.go` 和界面版本号统一为新版本，再执行：

```powershell
$version = 'v1.5.7'
.\tools\build-release.ps1 -Version $version -PrepareFrontend
git add -- buildinfo/version.go frontend/package.json frontend/package-lock.json frontend/src/views/layout/MainLayoutNew.vue frontend/dist web/dist
git commit -m "release: $version"
.\tools\build-release.ps1 -Version $version
```

推送合并后的提交和标签，运行 `.\tools\publish-release.ps1 -Version $version`（稳定版加 `-Stable`）即可自动校验标签、清单、SHA-256 并创建 GitHub Release。

</details>

---

## 📈 Star History

<div align="center">
  <a href="https://star-history.com/#ShourGG/tr-panel-go&Date">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=ShourGG/tr-panel-go&type=Date&theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=ShourGG/tr-panel-go&type=Date" />
      <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=ShourGG/tr-panel-go&type=Date" width="680" />
    </picture>
  </a>
</div>

---

## 📄 开源协议与作者

本项目采用 **[CC BY-NC 4.0](LICENSE)** 协议开源：

- ✅ 允许个人学习、非商业使用与署名二次分发
- ❌ **禁止商业使用** — 不得用于盈利项目或商业产品

由 **[ShourGG](https://github.com/ShourGG)** 独立开发与维护。如果这个项目帮到了你，欢迎点一个 ⭐ **Star** 支持！

<div align="center">

<br/>

[![Back to Top](https://img.shields.io/badge/⬆%20回到顶部-TR%20Panel%20Go-0284C7?style=for-the-badge)](#tr-panel-go)

</div>
