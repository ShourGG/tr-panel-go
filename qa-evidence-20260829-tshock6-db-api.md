# TShock 6 SQLite/API E2E (Current Candidate)

- Date: 2026-08-29 (Asia/Shanghai)
- Scope: disposable WSL `Ubuntu-24.04` panel and TShock 6.1.0 room
- Formal server deployment, restart, and production traffic: not performed
- QA root: `D:\\CodexData\\tr-panel-tshock6-db-api-e2e-20260829-r4`
- Panel port: `18965`
- Room port: `11086`

## Inputs

- Panel candidate: `D:\\CodexData\\terraria-panel-current-qa-20260829`
- Panel candidate SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`
- QA script: `qa-wip-tshock6-db-api-e2e-20260829.sh`
- QA script SHA-256: `7FD4D2C177B878C5870CB20A890A14D1598FE57704FC0D61E52F7CBE630D8636`
- TShock package: `D:\\CodexData\\terraria-tshock6-qa-20260826\\root`
- .NET runtime: `D:\\CodexData\\dotnet9-qa` (`Microsoft.NETCore.App 9.0.19`)

## Command

```text
wsl.exe -d Ubuntu-24.04 -u root -- bash -lc 'PANEL_OVERRIDE=/mnt/d/CodexData/terraria-panel-current-qa-20260829 QA_ROOT=/mnt/d/CodexData/tr-panel-tshock6-db-api-e2e-20260829-r4 PANEL_PORT=18965 GAME_PORT=11086 /mnt/d/codex重要记忆对话/泰拉瑞亚/qa-wip-tshock6-db-api-e2e-20260829.sh'
```

## Observed Results

| Check | Result |
| --- | --- |
| Panel readiness | `GET /` 200 |
| Registration/login | `200/200`, both `success=true` |
| Game check | `tshock=true`, `vanilla=false`, `tmodloader=false` |
| Room start | HTTP 200; TShock 6.1.0 listening on `11086` |
| Room console/WebSocket | Upgrade `101`, `connected`, `version` output received |
| Initial room API reads | `users`, `bans`, `regions`, `warps`, `logs`, `stats`: HTTP 200 and `success=true`; room scope present; missing optional `Logs` table reported explicitly |
| User create/read | HTTP 200; row visible through room API; JSON omitted `password`; nullable fields normalized to empty strings |
| User update/delete | HTTP 200; UUID/group update and deletion confirmed by direct SQLite queries |
| Ban create/read | HTTP 200; active UUID ban visible with ticket, ticks, formatted dates, and `banType=uuid` |
| Ban removal | HTTP 200; direct SQLite query confirmed the row remained and expiration was updated |
| Direct SQLite commit | Room `tshock.sqlite` queries confirmed user and ban mutations, using explicit connection close in the harness |
| Stop/delete | HTTP `200/200`; room directory, generated TShock config, and panel room log absent afterward |
| Sensitive-data scan | No credentials or setup code included in this evidence |
| Final result | `TSHOCK6_DB_API_E2E=PASS` |

## Boundary

This closes the current-candidate TShock 6 room-scoped SQLite/API path. The fixture-based global/plugin-server scope check also passes in `api/tshock_db_tshock6_fixture_contract_test.go`. TShock 5, real panel installation/download for both major versions, and the remaining scheduler/player/tModLoader/systemd/frontend gates remain queued.
