# TShock 6 Panel E2E QA

- Date: 2026-08-26 (Asia/Shanghai)
- Scope: disposable WSL `Ubuntu-24.04` panel and TShock 6 runtime only
- Production deployment, restart, and production traffic were not performed.
- QA root: `D:\CodexData\tr-panel-tshock6-e2e-20260826`
- Panel port: `18836`
- Room port: `11006`

## Immutable Inputs

- TShock package: `D:\CodexData\terraria-tshock6-qa-20260826\TShock-6.1.0.zip`
- TShock package SHA-256: `C4A63624E49422E46967C4CB6A72B698ACB96DCC645E5B1DAAA0F00E2CB98DB9`
- QA panel binary SHA-256: `B7AA453343501D14BEECF61D19FD188923C2CA193ED9EB63669C34F2F929FF87`
- QA script SHA-256: `B1FE8E8C97149FCC7F46685069139DF623C1305ADA4838F954CBA44769FBAF07`
- .NET runtime: `D:\CodexData\dotnet9-qa`, `Microsoft.NETCore.App 9.0.19`

## Command

```text
wsl -d Ubuntu-24.04 -u root -- bash -lc 'cd /mnt/d/codex重要记忆对话/泰拉瑞亚 && ./qa-wip-tshock6-panel-e2e.sh'
```

The script uses a dependency-free Python RFC 6455 client. This avoids the repository `websocket/` package directory shadowing an unavailable global `websocket-client` installation. The script has an exit trap that only targets processes whose command path is under the disposable QA root.

## Observed Results

| Check | Result |
| --- | --- |
| Panel readiness | `GET /` returned `200` |
| Registration | `HTTP 200`, `success=true` |
| Login | `HTTP 200`, `success=true` |
| `/api/game/check` | `HTTP 200`; `tshock=true`, `vanilla=false`, `tmodloader=false` |
| Room creation | `HTTP 200`; room `1`, server type `tshock`, port `11006` |
| Room start | `HTTP 200` |
| TShock runtime | Room log contained `TShock 6.1.0.0` and listening on port `11006` |
| Room-log WebSocket upgrade | `HTTP/1.1 101 Switching Protocols` |
| WebSocket welcome | `type=connected` |
| `version` command | `POST /api/rooms/1/command` returned `HTTP 200`, `success=true`, `serverType=tshock` |
| WebSocket command evidence | Realtime stream received a message matching TShock `6.1.0` / version output |
| Room-log assertions | TShock 6, listening, and version checks all `True` |
| Stop | `POST /api/rooms/1/stop` returned `HTTP 200` |
| Delete | `DELETE /api/rooms/1` returned `HTTP 200` |
| Generated config cleanup | `room-1-tshock.properties`: absent |
| Room directory cleanup | `data/rooms/room-1`: absent |
| Room log cleanup | `data/logs/room-1.log`: absent |
| Process/port cleanup | No target TShock/panel process; ports `18836` and `11006` closed |

## Current-Source Recheck

After the scheduler, room lifecycle, token-path, TShock SQLite, and Workshop changes in the working tree, a fresh Linux amd64 binary was built from the current source:

- Binary: `D:\CodexData\terraria-game-check-qa\terraria-panel-current`
- Binary SHA-256: `CF6590DE3E730A92C517FF7268A276978820E4C48C6CE1B12D7340260011591A`
- Script SHA-256 for this rerun: `D6F51E819CB1254DB6A1186E3B7545D71025ED7F23FF9BFFF94DDE0ABC230727`
- Invocation: `PANEL_OVERRIDE=/mnt/d/CodexData/terraria-game-check-qa/terraria-panel-current ./qa-wip-tshock6-panel-e2e.sh`

The current-source run again passed registration/login, `game/check` with `tshock=true`, TShock 6.1.0 room creation/start, real listening state, WebSocket `HTTP/1.1 101 Switching Protocols`, `connected` frame, `version` command, realtime version log, stop/delete, generated-config cleanup, room-directory cleanup, and room-log cleanup. It was disposable WSL only and did not touch the formal server.

## Sensitive Data Handling

The captured QA output and this evidence intentionally omit the JWT, QA password, TShock `/setup` code, and any bearer token. The disposable raw panel log at `D:\CodexData\tr-panel-tshock6-e2e-20260826\panel.log` may contain runtime-generated values and is not part of the repository evidence or a release artifact.

## Remaining Scope

This closes the TShock 6 panel command/WebSocket/stop/delete path in WSL. It does not prove the separate TShock 6 users/schema contract, room-scoped database API design, an independent Linux amd64 host, real player join/leave statistics, or production deployment.
