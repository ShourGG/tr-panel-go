# 玩家命令语法与真实 TShock 回执 QA（disposable）

日期：2026-08-30（Asia/Shanghai）  
工作区：`D:\codex重要记忆对话\泰拉瑞亚`  
源码工作树：共享脏树，未执行 reset/checkout/clean；未部署正式服务器。

## 代码合同

新增/调整：

- `api/player.go`
  - `buildPlayerKickCommand` 与 ban/unban builder 统一校验玩家名、分隔符和 `maxRoomCommandLength`；
  - `KickPlayer` 改为使用统一 builder。
- `api/player_command_outbox_admin.go`
  - 显式 retry 的 kick 路径改用统一 builder。
- `api/player_command_quote_contract_test.go`
  - 覆盖 Vanilla kick、Vanilla ban、TShock `/ban add`、`/ban del`；
  - 覆盖空格、Unicode、引号、反斜杠、reason 特殊字符、换行/NUL、超长命令。

验证命令（Windows 编译目标，非发布构建）：

```powershell
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
$env:JWT_SECRET='terraria-panel-contract-test-secret-20260830'
$env:GIN_MODE='test'
go test ./api -run 'TestBuildPlayerCommands|TestFormatPlayerConsoleArgument|TestValidatePlayerCommandField|TestRetryPlayerCommandOutboxCreatesImmutableChildAndUsesCurrentIdentity' -count=1 -timeout=120s
```

结果：`ok terraria-panel/api`。

随后设置 `GOTMPDIR=D:\CodexData\terraria-go-tmp-current-20260830`、`GOCACHE=D:\CodexData\terraria-go-cache-20260829` 后：

```text
go test ./... -count=1 -timeout=900s  PASS
go vet ./...                                  PASS
git diff --check                              PASS
```

## 真实 TShock 6 disposable 观察

脚本：`qa-wip-player-command-grammar-e2e.sh`  
当前源码构建（仅 disposable）：

- binary：`D:\CodexData\terraria-panel-player-command-qa-20260830`
- SHA-256：`87C91E0CD7FE009A607FC9D52393318601D1A17408BA2AF0D7C30AE3202194A3`
- TShock：`D:\CodexData\terraria-tshock6-qa-20260826\root`（6.1.0）
- .NET：`D:\CodexData\dotnet9-qa`
- bot：`D:\CodexData\terraria-bot-1.4.5-qa\bin\Release\net9.0\terraria-bot.dll`

成功证据（QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r6`）：

- Protocol 319 bot 使用玩家名 `QA Cmd Space` 成功进服；
- `POST /api/players/1/ban` 返回 HTTP 200；
- durable outbox 记录：
  - `command=/ban add "QA Cmd Space" "griefing \\"evidence\\""`；
  - `status=completed`、`dispatch_outcome=sent`、`written_bytes=48`、`attempts=1`；
- TShock 新日志明确出现：
  - `Server执行了/ban add "QA Cmd Space" "griefing \\"evidence\\""。`
  - `已封禁，回执号码1...`、`已封禁，回执号码2...`；
  - `QA Cmd Space离开了游戏。`

这证明当前 `/ban add` 的引号、空格、reason 引号/反斜杠在真实 TShock 6 控制台中被接受，并且 transport write 后有服务端回执。

## 未闭环/需要后续修复或复跑

1. TShock 服务端缓存 `PlayerBans`：通过 panel 的 `DELETE /api/tshock-db/bans/:ticketNumber` 将 SQLite 记录过期化后，运行中的 TShock 仍用内存缓存拒绝同一 bot；必须重启房间才重新读取。当前 API 的“解封成功”不能单独作为“运行时立即放行”证明。
2. 因上述缓存行为，本次真实脚本未完成原玩家的 `/ban del` 与随后 `/kick` 全链路。需要后续决定并实现“DB ban mutation 与运行时 reload/console mutation”的一致策略，再用同一 disposable candidate 复跑。
3. 本证据只覆盖 TShock 6 的真实 `/ban add`；Vanilla `kick`、TShock 5、TShock 6 `/ban del` 的真实 acknowledgement 仍是 queued。现有单元合同不等于真实服务端语义证明。
4. 任何 retry/ack/reconciliation 接入生产 outbox 前，必须先解决上述运行时缓存和 command-vs-SQLite 非原子窗口；当前未部署、未重启正式服务、未切流、未 commit/push/release。

## 2026-08-30 continuation（本轮非生产修复）

本轮针对上面的已知缺口继续收口，但不把合同测试结果升级成正式闭环：

- `api/player.go`
  - TShock `/ban del` 统一改为 numeric ticket grammar：`/ban del <ticketNumber>`；删除旧的按玩家名构造路径；
  - `UnbanPlayer` 不再用 panel 玩家 `online` 标志决定是否同步运行时。玩家被 TShock ban 踢下线后，只要房间仍以同一 PID/generation 运行，仍会读取 room-scoped `PlayerBans` 并逐 ticket 发命令；房间停止时才走本地状态路径；
  - 运行时 numeric unban 允许 offline player 通过最后的持久化身份检查，但 kick/ban retry 仍要求 online；
  - 新增不依赖玩家行的 room command identity transport，供 room-scoped TShock ban mutation 使用；
  - `RemoveTShockBan` 在 running room 不再直接把 SQLite 过期化当作运行时成功，而是发 `/ban del <ticket>` 并等待数据库反映过期；未观察到回执时返回 `TSHOCK_RUNTIME_SYNC_UNCERTAIN`，保留原记录供人工核查。
- `api/player_tshock_ban.go`
  - 新增 room-scoped active-ticket 解析；以玩家 IP/name 作直接锚点，按 reason/operator/5 秒 TShock tick 窗口聚类 UUID/IP sibling ticket；
  - 发现同一 cluster 混入另一个直接 IP/name 身份时 fail closed，返回“关联不唯一”，不猜票据。
- 合同覆盖：numeric builder、offline unban、多 ticket outbox、混合玩家 cluster 拒绝、running TShock DB-only mutation 不报假成功；retry fixture 已改为 numeric ticket 并覆盖 offline target。
- `qa-wip-player-command-grammar-e2e.sh` 已改为：ban 后读取 numeric tickets → 保持房间运行 → `POST /api/players/:id/unban` → 等待 TShock runtime expiry log → reconnect → kick；不再使用“DB DELETE + restart”作为 unban 证据。

本轮验证（`TEMP/TMP=D:\\CodexData\\terraria-test-temp-20260830`，避免 C: 临时盘已满）：

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./api -count=1 -timeout=240s  PASS（79.740s）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./... -count=1 -timeout=300s  PASS
go vet ./...                                                              PASS
gofmt -l touched files                                                     CLEAN
git diff --check                                                           PASS
```

仍未完成：

1. 以上新代码尚未用**重建后的新 disposable binary**复跑真实 TShock 6 `/ban del`、reconnect、kick；已有 binary/hash 只代表旧 `/ban add` 证据，不能冒充本轮 candidate。
2. TShock 真实 runtime expiry log、多个 sibling ticket 的服务端回执、命令 ACK/reconciliation 以及真实 Vanilla/tModLoader grammar 仍 queued。
3. Linux amd64/race/systemd、协议 319 玩家完整链、DELETE multi-journal fresh rerun、frontend 真实 payload/viewport 和唯一 final candidate 仍 queued。
4. 本轮没有正式服务器部署/重启/生产流量/切流，也没有 commit、push、tag 或 Release；`v1.5.1-dev.23` 和共享脏工作树保持不变。

## 2026-08-30 real candidate rerun（r9，非生产 disposable）

先用当前工作树重建了两个隔离候选：

- Windows amd64：`D:\CodexData\terraria-panel-player-command-qa-20260830-r7`；SHA-256 `E60B72691E556FA3294BA665CEB112AD2F5BD1FABA992AD22D51F1EF82A108D9`。经 WSL interop 启动时，Go 进程未收到 bash 导出的 `JWT_SECRET`，面板自检拒绝启动；这是 harness/进程环境问题，不是业务断言失败，失败 root 保留在 `D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r7`。
- Linux amd64（WSL 原生执行）：`D:\CodexData\terraria-panel-player-command-qa-20260830-linux-r8`；SHA-256 `E6E383D5483462D02DC1F2F61D81D3070EF85F92949CDE83E6E0BB264FD5FE92`。

使用修正后的 disposable 脚本：`qa-wip-player-command-grammar-e2e-r9.sh`，QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r9`。脚本额外要求 reconnect 后出现新的 TShock `进入了游戏` 回执并等待 2 秒，避免玩家行已变 online 但 TCP handshake 尚未完成时提前发 kick；同时按 action 正确收集 outbox rows。

真实 TShock 6.1.0 / Protocol 319 结果：**全链路通过**。

- `POST /api/players/1/ban`：HTTP 200；outbox `id=1`，`/ban add "QA Cmd Space" "griefing \\"evidence\\""`，`sent/completed`，`writtenBytes=48`。
- TShock 创建两个 active numeric ticket：`#1 uuid:<...>`、`#2 ip:127.0.0.1`；玩家被服务端踢下线并记录 `QA Cmd Space离开了游戏`。
- offline player `POST /api/players/1/unban`：HTTP 200；建立两个 durable rows：
  - `id=2`：`/ban del 1`，`sent/completed`；
  - `id=3`：`/ban del 2`，`sent/completed`。
- TShock room log 明确回执：`Server执行了/ban del 1/2`、`用户服务器后台解除了封禁1/2`、`封禁1/2已解除`；没有重启房间，也没有 DB-only DELETE。
- bot 在运行中的同一房间重新连接成功；随后 `POST /api/players/1/kick` HTTP 200，outbox `id=4` 命令为 `kick "QA Cmd Space"`，TShock 回执 `已被踢出`、`Server以'不当行为。'为理由踢出了 QA Cmd Space`、第二次 `离开了游戏`。
- 最终 root 中保留 panel log、room-1.log、两个 bot log、TShock room-scoped SQLite 和完整命令行输出。

这次把 TShock 6 的 `/ban add` → 多 numeric ticket → offline `/ban del` runtime sync → reconnect → `/kick` 真实闭环从 queued 提升为 **disposable E2E confirmed**。仍不能外推为正式发布候选：Windows interop 环境问题尚未产品化处理，Vanilla/tModLoader 真实 ACK、Linux/race/systemd、DELETE 多日志 crash window、frontend 和唯一 release candidate 仍在队列；正式服务器部署/重启/流量、切流、commit/push/tag/Release 仍未执行。

补充复验：

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./api -run 'Test(FindActiveTShockBanTickets|UnbanPlayerDispatchesEveryTShockTicketForOfflinePlayer|RemoveTShockBanDoesNotClaimSQLiteOnlySuccessWhileRoomIsRunning|RetryPlayerCommandOutboxSupportsKickAndUnbanFinalizers|BuildPlayerCommands)' -count=1 -timeout=240s  PASS（4.620s）
```

曾有一次 focused test 因临时目录尚未创建而被 `t.TempDir()` 拒绝，补建 `D:\CodexData\terraria-test-temp-20260830-r9` 后立即通过；不属于代码失败。

## 2026-08-30 SSC/account candidate rerun（r12，非生产 disposable）

在 account ticket 强绑定代码加入后，重新执行了最新工作树的完整验证：

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./api -count=1 -timeout=300s  PASS（76.414s）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./... -count=1 -timeout=600s  PASS
go vet ./...                                                               PASS
gofmt -l touched files                                                      CLEAN
```

最新 Linux amd64 disposable candidate：

- binary：`D:\CodexData\terraria-panel-player-command-qa-20260830-r11`
- SHA-256：`6F2C1725BEF10A9315D1D648CF83093FF44E9E621E0395C256DBF2253A6BB034`
- TShock：6.1.0，Protocol 319；SSC `sscconfig.json` 在隔离 shared tree 中显式启用；
- QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r12`。

真实结果：**SSC/account 链路全通过**。

- bot `QA Cmd Space` 在真实 TShock 中执行 `/register`、`/login`，日志确认 `QA Cmd Space已成功登录账号QA Cmd Space`；
- 认证状态下 `/ban add "QA Cmd Space" "griefing \"evidence\""` 生成三张 active ticket：
  - `#1 acc:QA Cmd Space`；
  - `#2 uuid:6497725D9B40D9DE888454ECE99F468931A65C0D8543828BFC19A5D0C878EF72E818A8E54E691C7FD3392C22DF8032C170DD97401F33B2F517C3E303D705D732`；
  - `#3 ip:127.0.0.1`；
- offline `POST /api/players/1/unban` 逐条发出 `/ban del 1`、`/ban del 2`、`/ban del 3`，三条均收到 TShock `封禁<N>已解除` 回执；
- 同一房间不重启，bot 重新连接成功；
- 为覆盖重连后的账号状态，第二次认证 `/ban add` 又生成 `#4/#5/#6` 的 `acc`/`uuid`/`ip` 三联票，offline unban 再次逐条 ACK；
- 最后重新连接后 `POST /api/players/1/kick` HTTP 200，TShock 日志确认实际踢出并记录第三次离开。

本次同时证明了 `Users.Username == acc:<account>` 与唯一 `uuid:<sibling>` 的真实绑定场景；没有使用 SQLite 直接过期来冒充运行时同步。r10/r11 仅为超时调试根，r12 为通过根；均属 disposable，未触碰正式服务器。

仍未完成：Vanilla/tModLoader 真实 ACK、outbox replay/reconciliation 最终矩阵、PTY/pipe late-writer 与跨进程 TOCTOU、DELETE multi-journal crash windows、TShock install/upgrade/rollback 和高压 SQLite、前端真实 payload/viewport、唯一 final candidate 与正式发布流程。正式部署、正式重启、生产流量、切流、commit/push/tag/Release、版本号修改均未执行。

## 2026-08-30 durable candidate verification（r14，非生产 disposable）

对当前 durable ticket identity 工作树重建并复跑：

- candidate binary：`D:\CodexData\terraria-panel-player-command-qa-20260830-r13`；SHA-256 `F6A193DEEF8144E30BA569A8E25D8EABDF67EDF078BA0E4180F346E6BA8F58A6`；
- QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r14`；
- TShock `6.1.0`，协议 `319`，SSC 开启；
- 原始输出：`panel.log`、`room-log-final.txt`、三个 bot log，以及 `data/panel.db` 均保留在 QA root。

真实流程通过：

1. bot `QA Cmd Space` 执行 `/register`、`/login`，TShock 记录成功登录；
2. 两次认证 `/ban add` 分别产生 `#1/#2/#3` 和 `#4/#5/#6` 的 `acc`、`uuid`、`ip` 三联票；
3. 两次 offline unban 均逐条发送 `/ban del 1/2/3`、`/ban del 4/5/6`，TShock 对每张票返回“用户服务器后台解除了封禁<N> / 封禁<N>已解除”；
4. 房间不重启，bot 两次重新连接；最后 `/kick "QA Cmd Space"` 被 TShock 实际执行并记录离开；
5. panel SQLite 中 `player_tshock_ban_tickets` 真实存在并写入 6 行，`player_command_outbox` 中 9 行均为 `completed` 且 `dispatch_outcome=sent`。

边界和待修复：

- r14 没有在 ban 后修改 panel 玩家 IP/直接身份，因此只能确认 durable capture 已写入，不能把这次 unban 宣称为“真实运行时只走 durable lookup”；IP 变化后的真实 disposable E2E 仍 queued（合同测试已覆盖）；
- 6 条 durable 映射在 TShock 已解除后仍为 `resolved_at=NULL`。当前实现把 TShock `PlayerBans` 活跃状态作为真值，未建立 panel-side resolved/reconciliation 回写合同；这项列入下一轮修复/验证；
- panel log 唯一业务 warning 是 disposable 初始化时缺少 `data/servers/tshock/config.json`，随后房间配置自动创建且流程通过；需要单独确认安装/初始化流程是否应消除该 warning，不能当作本轮命令链通过的业务失败。

r14 仍是隔离证据，不代表 final candidate、正式部署或发布。正式服务器部署/重启/生产流量/切流、commit/push/tag/Release、版本号修改均未执行。

## 2026-08-30 runtime ACK closure（r17，非生产 disposable）

本轮修复了 r14 暴露的 panel-side 收尾缺口，并在最新工作树上重建 Linux amd64 disposable candidate：

- candidate binary：`D:\CodexData\terraria-panel-player-command-qa-20260830-r17`；
- SHA-256：`6B921D5E96011E3DAE768DA1783196E793019E6DE110C155B7A79C4726979117`；
- QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r17`；
- TShock：6.1.0，SSC 开启，Protocol 319；房间端口 `11097`，panel 端口 `18897`。

代码变化：

- `executePlayerCommandWithOutbox` 新增可选的 `beforeFinalize` 阶段。命令写入并持久化为 `sent` 后，先做 bounded runtime ACK，再打开本地 finalizer 事务；ACK 失败保留 `sent` 证据，不伪造 `completed`。
- TShock unban 每张 numeric ticket 等待 room-scoped `PlayerBans` 记录消失或 `Expiration <= now`，确认后才写 `player_tshock_ban_tickets.resolved_at`；映射写失败或 runtime ACK 超时分别返回持久化不确定/ACK 不确定。
- outbox retry 的 `unban` 路径复用相同 runtime ACK 和 durable mapping 收尾。
- 合同 fixture 显式注入即时 ACK，仅用于 fake process；另有 ACK 超时合同验证 panel 玩家仍保持 banned、outbox 保留 `sent/dispatch_outcome=sent`。

真实隔离 E2E：

1. bot `QA Cmd Space` 进入 TShock 6，`/ban add "QA Cmd Space" "griefing \"evidence\""` 返回 ticket `#1 uuid`、`#2 ip`，玩家被实际踢出；
2. 直接把 panel SQLite 中玩家 IP 从 `127.0.0.1` 改为 `198.51.100.77`，随后仍通过 durable ticket snapshot 找到原始票据；
3. 运行中的同一 PID/generation 逐票发送 `/ban del 1`、`/ban del 2`，TShock 日志对两张票均出现 `用户服务器后台解除了封禁` 和 `封禁<N>已解除`，房间未重启；
4. bot 重连成功；再次完成 SSC/account 登录，生成 `#3 acc`、`#4 uuid`、`#5 ip` 三联票，逐票 ACK 解封；
5. 最终重连后 `/kick "QA Cmd Space"` 实际生效并记录离开。

QA root SQLite 核对：

- `player_tshock_ban_tickets` 共 5 行，5 行 `resolved_at IS NOT NULL`；
- `player_command_outbox` 共 8 行，8 行为 `status=completed`、`dispatch_outcome=sent`；
- 最终 panel 玩家为 `is_banned=0`、`status=online`；
- `panel.log` 未出现先前的“无法复制默认配置”业务 warning；room log 仍有 TShock 自身的 interactive-mode difficulty flag warning，需与 panel 初始化行为分开处理。

本轮门禁：

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./api -count=1 -timeout=420s  PASS（约 69.7s，独立复跑）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test ./... -count=1 -timeout=600s PASS
go vet ./...                                                               PASS
gofmt -l touched files                                                     CLEAN
git diff --check                                                           PASS
```

一次更早的 API 全量长日志运行只留下 `FAIL` 结尾且没有可复现断言；随后在同一环境独立复跑通过，未将前一次结果写成通过证据。

仍未闭环：

1. r17 是 disposable E2E，尚未在最终唯一冻结 candidate 上复跑 Vanilla/TShock/tModLoader 全链、Linux systemd、frontend Playwright、SteamCMD/CDN/filesystem 和 release manifest/checksum；
2. outbox replay/人工 ack/reconciliation 的跨进程 TOCTOU、PTY/pipe late-writer、poison/quarantine 以及 DELETE multi-journal 全 crash window 仍 queued；
3. TShock 5、真实 Vanilla/tModLoader command ACK、安装/升级/回滚和高压 SQLite 仍 queued；
4. 正式服务器部署、正式重启、生产流量、切流、commit/push/tag/Release、版本号修改均未执行。

## 2026-08-30 current-worktree candidate rerun (r18, disposable)

本轮使用包含 durable `database_identity`、late ACK recovery 和本地 finalizer 的当前共享工作树重建了全新 Linux amd64 candidate；未复用或覆盖 r17。

- candidate binary：`D:\CodexData\terraria-panel-player-command-qa-20260830-r18\terraria-panel`
- SHA-256：`7C591FA847FAA3B2039E9EA5CE687B9C6FB96BEF23BF52BE508A7089D6F0AE95`
- QA root：`D:\CodexData\tr-panel-player-command-grammar-e2e-20260830-r18`
- TShock：6.1.0；Protocol 319；SSC enabled；panel port `18898`；game port `11098`
- 原始输出：`panel.log`、`data/logs/room-1.log`、`room-log-final.txt`、三个 bot log、`data/panel.db`、room-scoped `tshock.sqlite` 均保留在 QA root。

### 真实流程

1. `QA Cmd Space` 通过 Protocol 319 进入同一 TShock room，并完成 SSC `/register`/`/login`。
2. 第一次 `POST /api/players/1/ban` 发送 `/ban add "QA Cmd Space" "griefing \\"evidence\\""`；TShock 返回 numeric tickets `#1 uuid`、`#2 ip`，玩家被实际踢出。
3. 直接把 panel 玩家 IP 从 `127.0.0.1` 改为 `198.51.100.77`，随后 offline unban 仍从 durable snapshot 找到原始票据，逐条发送 `/ban del 1`、`/ban del 2`；两条均收到 TShock `用户服务器后台解除了封禁` / `封禁<N>已解除` 回执。
4. 不重启房间，bot 在同一 PID/generation 下重新连接；第二次认证 ban 生成 `#3 acc`、`#4 uuid`、`#5 ip` 三联票，offline unban 逐条收到 runtime ACK。
5. 再次重连后发送 `kick "QA Cmd Space"`；TShock 实际踢出玩家并记录离开。

### 持久化核对

- `player_tshock_ban_tickets`：5 行；5 行 `database_identity <> ''`；5 行 `resolved_at IS NOT NULL`。本次 identity 示例：`linux:45:300000069fb94`。
- `player_command_outbox`：8 行；8 行均为 `status=completed`、`dispatch_outcome=sent`，包括 2 次 ban、5 次 numeric unban 和 1 次 kick；每条 `written_bytes > 0`。
- 最终 panel 玩家：`is_banned=0`、`status=online`。
- room log 计数：`服务器已启动=1`、`/ban add=2`、`/ban del=5`、`/kick=1`；未出现重启标记，未使用 SQLite 直接 DELETE 冒充 runtime ACK。

### 结论与边界

这次把当前工作树的 TShock 6.1.0 `ban -> 多 numeric ticket -> durable identity 解析 -> offline runtime unban -> resolved finalizer -> reconnect -> kick` 提升为 **disposable E2E confirmed**。该结论只适用于 r18 隔离 candidate，不等同于最终发布候选或正式环境闭环。

panel log 仍记录一次 disposable 初始化时 shared tree 缺少 `data/servers/tshock/config.json` 的 warning；房间随后自动生成配置且命令链通过。该 warning 作为安装/初始化流程待查项单独保留。

仍未闭环：Vanilla/tModLoader/TShock 5 真实 ACK，outbox replay/人工 recovery 的跨进程 TOCTOU、PTY/pipe late-writer、transport ownership/poison/quarantine，DELETE multi-journal crash windows，Linux race/systemd，安装升级回滚、高压 SQLite，frontend 多 viewport，最终唯一 candidate 与 release manifest/checksum。正式服务器部署、正式重启、生产流量、切流、commit/push/tag/Release、版本号修改均未执行。
