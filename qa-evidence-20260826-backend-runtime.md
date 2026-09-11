# Backend and Runtime QA Evidence

Date: 2026-08-26 (Asia/Shanghai)

## Scope

This run covered the local release artifact, isolated panel instances, and
temporary Terraria/TShock installations. The formal server was not restarted,
modified, deployed, or otherwise touched.

Repository state at the start of the run:

- HEAD: `3c55bbd`
- tag: `v1.5.1-dev.23`
- previously published artifact SHA-256:
  `2ae786ba434186db7879546f09809415e78c268bb5cd47f3f793baed6168a89b`

Existing uncommitted work and `qa-wip-*` snapshots were preserved.

## Go test suite

The final host-native test invocation was:

```powershell
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
$env:JWT_SECRET='<ephemeral-qa-secret-with-32-plus-bytes>'
go test -count=1 ./...
```

All Go packages passed, including `api`, `scheduler`, `services`, `storage`,
`utils`, and `websocket`. The targeted contracts also passed for vanilla
installation and binary lookup, TShock 5/6 detection and atomic install,
nullable TShock users, Workshop URL/retry/timeout/invalid-JSON/stale-cache
handling, mod-download progress, room cleanup, scheduler room IDs, player
join/leave parsing and statistics contracts.

An earlier attempt to execute Windows test binaries while `GOOS=linux` was set
failed with `%1 is not a valid Win32 application`; this was a cross-compiled
test execution mismatch on the Windows host, not a source test failure.

## Release artifact smoke

The final Linux amd64 ELF was started in an isolated WSL Ubuntu 24.04 process:

- panel port: `18823`
- data directory: `/tmp/tr-panel-release-qa-20260826`
- root page: HTTP 200
- registration page: HTTP 200
- login page: HTTP 200
- `GET /api/rooms`: HTTP 200
- `GET /api/system/panel-status`: HTTP 200
- binary profile: Linux amd64, statically linked
- SHA-256 matched the published artifact above
- the clean build previously reported `vcs.modified=false`

No formal service was restarted.

## Vanilla real room test

Official Terraria dedicated-server 1458 was downloaded from:

`https://terraria.org/api/download/pc-dedicated-server/terraria-server-1458.zip`

Persistent QA artifacts and install paths:

- archive/cache: `D:\CodexData\terraria-game-artifacts-20260826`
- extracted install: `D:\CodexData\terraria-game-install-20260826`
- binary: `D:\CodexData\terraria-game-install-20260826\vanilla\1458\Linux\TerrariaServer.bin.x86_64`

An isolated panel at `D:\CodexData\tr-panel-e2e-20260826-c` used port `18827`.
Room `#1` was `vanilla` on game port `10997`.

- `POST /api/rooms/1/start` returned success.
- `ss` confirmed `10997` listening.
- `POST /api/rooms/1/command` with `version` returned success.
- `POST /api/rooms/1/stop` returned success.
- `DELETE /api/rooms/1` returned success.
- The panel log showed world generation completed.
- Deletion removed the room directory, room log, and `room-1-config.txt`.

### Confirmed defect: game-check misses nested vanilla installs

With the same working 1458 binary above, `GET /api/game/check` returned:

```json
{"data":{"anyInstalled":true,"tmodloader":false,"tshock":true,"vanilla":false},"success":true}
```

The room still started successfully because the runtime path uses the recursive
`findVanillaServerBinary()` lookup. The check path only looked for the flat
`servers/vanilla/TerrariaServer.exe` or `servers/vanilla/TerrariaServer`
locations. The next repair should make `/api/game/check` reuse the same nested
lookup as installation/startup.

## TShock 5.2.4 real tests

TShock 5.2.4 was downloaded from the GitHub release mirror and unpacked under
the same persistent QA artifact/install roots. The .NET 6 runtime used for the
test was installed at `D:\CodexData\dotnet6-qa`.

### Standalone startup

An independent TShock process ran in
`D:\CodexData\terraria-tshock-global-qa-20260826` on game port `10999`.
It started successfully and generated `config.json`, `tshock.sqlite`, and a
world file. This proves the official TShock package and runtime can execute in
the isolated WSL environment.

### Panel room lifecycle

The isolated panel above created room `#2` (`tshock`) on game port `10998`.

- `POST /api/rooms/2/start` returned success.
- `10998` was listening.
- Logs contained TerrariaAPI, `TShock 5.2.4.0`, the one-time `/setup` marker,
  and execution of `/version`.
- The command API with `version` returned success.
- `POST /api/rooms/2/stop` returned success.
- `DELETE /api/rooms/2` returned success.
- Deletion removed the room directory, room log, and
  `room-2-tshock.properties`.

The setup token itself is intentionally omitted from this document.

### Nullable users API and redaction

On an isolated panel at port `18829`, the real TShock SQLite schema was seeded
with a fixture whose `UUID`, `LastAccessed`, and `KnownIPs` columns were NULL.
`GET /api/tshock-db/users` returned success and normalized those fields to empty
strings. The response contained `total=1`, username `qa-nullable`, and no
password field; a response-key scan found `password_key_count=0`.

The bootstrap response reported `schemaReady=true` with
`missingTables=["Logs"]`, because this TShock build has no `Logs` table. Current
code treats the presence of `Users` as sufficient readiness. Whether the
readiness check should require the complete expected schema remains a follow-up
decision.

## Items not proven in this run

These are evidence gaps, not claims of failure or completion:

1. TShock 6 was not installed and started against a real package.
2. The scheduler tests use fake handlers; multiple real rooms were not driven by
   a live cron tick.
3. Player statistics were validated with fixtures and log-parser contracts, not
   a real player connection through join, leave, persistence, and UI.
4. Workshop/SteamCMD tests use mocked transport failures, retries, timeouts, and
   stale-cache responses; no live truncated/mirror-failure injection was run.
5. `tr.sh --install --version v1.5.1-dev.23` was not executed in a disposable
   Linux/systemd environment.
6. A final-release Vanilla/TShock WebSocket `101 Switching Protocols` was not
   reconfirmed in this run (the earlier tModLoader QA has that evidence).
7. The global `/api/tshock-db/users` endpoint only searches
   `servers/tshock/tshock.sqlite`; a room-scoped SQLite database is not accepted
   because the endpoint has no `roomId` contract. This is a design/coverage gap
   to resolve explicitly, not a confirmed runtime crash.

## Workshop replacement follow-up

The existing `copyModFile` path already stages a download in a same-directory
temporary file and validates the copied size. This follow-up repaired the
remaining Windows replacement edge case in `api/mod.go`:

- when the destination `.tmod` already exists, it is moved to a unique sibling
  backup before the staged file is installed;
- if installation fails, the backup is moved back to the original destination;
- if rollback itself fails, the returned error includes both failures;
- a cleanup failure after a successful install is logged as a warning instead of
  falsely reporting the download as failed, leaving the backup for recovery.

Added contract coverage in `api/mod_workshop_file_contract_test.go`:

- existing destination replacement produces the new payload on the host;
- an injected failure on the replacement rename restores the old payload and
  leaves no `.mod-copy-*` or `.mod-backup-*` artifacts.

Validation command:

```powershell
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
$env:JWT_SECRET='<ephemeral-qa-secret-with-32-plus-bytes>'
go test -count=1 ./api -run 'Test(BuildSteamWorkshop|FetchSteamWorkshop|SearchWorkshop|CopyModFile|ModProgress|WorkshopID|DeleteMod)'
go test -count=1 ./api
```

Both commands passed. This is deterministic local file-contract evidence; a
live SteamCMD download and mirror/truncation fault injection remain unverified.
After the replacement change, the complete Windows-target command
`go test -count=1 ./...` also passed.

## Cleanup and preservation

The temporary WSL panel/TShock processes started for this run were stopped and
no process matching the QA roots (`/mnt/d/CodexData`, `terraria-game`, or
`TShock`) remained at cleanup time. The persistent artifact and log directories
were retained for reproduction. The existing formal process
`/opt/tr-panel/tr-panel` was not killed, restarted, or modified.
