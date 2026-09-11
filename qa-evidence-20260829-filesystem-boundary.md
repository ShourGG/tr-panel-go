# 文件系统边界与长句柄 QA（2026-08-29）

## 范围与约束

- 工作区：`D:\codex重要记忆对话\泰拉瑞亚`
- 分支：`main`
- 版本：`v1.5.1-dev.23`
- 共享工作树仍为受保护脏树；没有 `reset`、`checkout`、`clean`、commit、push、tag、Release、正式部署、正式重启或生产流量。
- 本证据只覆盖隔离测试、故障注入和本机/WSL 文件系统能力，不把它当正式服务器证明。

## 本轮修复/加固

1. Linux 使用 `statx(STATX_MNT_ID)` 识别 managed path 下的嵌套 mount/bind mount；配置根本身可以位于独立文件系统，但 root 以下新增 mount 会被拒绝。
2. room deletion staging、rollback、purge 对 room-directory 的递归 payload 增加 mount boundary 检查；检测到 nested mount 时保留 canonical journal，不执行跨边界清理。
3. Windows 增加 junction（reparse point）契约，覆盖 managed path 和 plugin directory；junction 不再依赖 `SeCreateSymbolicLinkPrivilege`。
4. 增加跨设备 `EXDEV` staging 故障注入，确认 DELETE 不误删官方文件、不提交数据库删除、不留下不可追踪 journal。
5. 增加长期 `ReadFile` 响应与并发 DELETE 契约，确认 room mutation reader 锁贯穿响应写出，DELETE 必须等 reader 释放后才完成。

## Windows amd64 结果

测试日志：`D:\CodexData\terraria-filesystem-boundary-windows-20260829.log`

命令（临时 QA 环境变量）：

```powershell
$env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
$env:JWT_SECRET='terraria-qa-secret-20260829-long-enough'
go test -count=1 -v ./api -run 'TestManagedPath|TestPluginPath|TestReadFileLongLivedResponseBlocksConcurrentDelete|TestDeleteRoomCrossDeviceRenameFailurePreservesArtifactsAndJournalSafety|TestRoomDeletionPartialPurgeRetainsExternalJournalAndRetries'
```

结果：`PASS`。

- Windows junction managed-path rejection：PASS。
- Windows junction plugin-path rejection：PASS。
- 长期 ReadFile 响应阻塞并发 DELETE：PASS。
- `syscall.EXDEV` 暂存失败回滚：PASS。
- 部分 `RemoveAll` 保留 external journal 并可重试：PASS。
- 旧的普通 symlink 用例在本机因没有 `SeCreateSymbolicLinkPrivilege` 为 `SKIP`；这不计为 Windows symlink PASS，junction 用例提供了可运行的 reparse-point 证据。
- API Windows 交叉编译 `go test -c` 产物成功生成后已删除；没有留下测试可执行文件。

## Linux amd64 / WSL 结果

使用本地 WSL `Ubuntu-24.04` 的 root 测试进程和 Go `go1.24.6 linux/amd64` 运行 mount 契约；同一组 API 代码已交叉编译为 Linux amd64。

- managed path 拒绝 nested bind mount：PASS。
- plugin path 拒绝 root 以下 bind mount：PASS。
- 配置 root 位于 `/dev/shm` 这类独立 mount 时允许使用：PASS。
- DELETE staging 遇 nested bind mount：PASS，官方 room 行和外部 sentinel 保留，事务不提交。
- staging 后新增 nested bind mount，purge/rollback 拒绝跨边界清理并保留 canonical journal：PASS。
- Linux symlink、plugin symlink、TShock SQLite symlink escape/pinning 契约：PASS。
- Linux `ReadFile` 长句柄、部分 purge、`EXDEV` 故障注入：PASS。

独立能力探针还确认：

- 当前非 root WSL 用户不能执行 `mount --bind`（权限不足）；root 测试进程可以创建并卸载 bind mount。
- `/tmp` 与 `/dev/shm` 的文件系统 mount ID 不同；原生 `os.rename` 跨两者返回 `EXDEV`。

## 当前结论

文件系统边界这一项的代码和隔离证据已基本闭环：

- symlink：Linux PASS；Windows 普通 symlink 仍受权限限制未确认，Windows junction PASS。
- reparse/junction：Windows PASS。
- nested/bind mount：Linux root WSL PASS；非特权环境只确认了能力限制。
- cross-device rename：真实 Linux `EXDEV` 能力已确认，应用层 `EXDEV` 故障注入 PASS。
- 长期读句柄与 DELETE：Windows、Linux focused PASS。
- multi-journal/partial purge/crash ordering：既有 contract 与本轮回归 PASS。

因此第四项可以从“实现缺口”转为“跨环境边界记录已完成”，但不能把特权 Linux mount 证据扩展成任意生产主机证明。剩余的最终门禁仍必须在**同一个最终冻结 Linux amd64 candidate hash**上重跑。

## 后续回归补充

- 当前源码在 Windows amd64、`GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 下重新执行 `go test -count=1 ./...`，全包 PASS；日志：`D:\CodexData\terraria-windows-full-20260829.log`，SHA-256 `B41BDEEABF81E17A589EAA5ECB9F3900028545A0A99D8F795F00B1DDABB14CBF`。
- 同一环境重新执行 `go vet ./...`，无输出、退出码 `0`；`git diff --check` 通过，受影响 Go 文件 `gofmt -l` 为空。
- 新候选二进制已通过 ELF 头和 manifest/hash 一致性复核；但 WSL 服务仍返回 `Wsl/Service/CreateInstance/E_UNEXPECTED`，所以新候选的真实游戏/浏览器/systemd/Workshop 全链尚未宣称通过。

## 仍未完成的门禁

1. 从当前受保护脏树生成唯一最终 Linux amd64 candidate，并冻结 hash/manifest。
2. 在该 hash 上重跑 Vanilla、TShock、tModLoader、玩家协议 319、scheduler、running DELETE、multi-journal、frontend、systemd、Workshop/SteamCMD 和 race gates。
3. 前端 data-rich 普通用户/插件工作流与最终 candidate 复测。
4. durable outbox acknowledgement/replay、跨进程 TOCTOU/locking、PTY/pipe late-writer 等仍未全部闭环。
5. 最终 checksum/release review；正式服务器部署、正式重启、生产流量依然明确排除。
