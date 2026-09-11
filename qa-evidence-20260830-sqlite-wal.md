# SQLite WAL / concurrency QA evidence

- Date: 2026-08-30 (Asia/Shanghai)
- Workspace: `D:\codex重要记忆对话\泰拉瑞亚`
- Branch: `main`
- Source baseline: `3c55bbd68753a833f814bb8683ce844957569399` (`origin/main`)
- Version: `v1.5.1-dev.23`
- Worktree: shared dirty tree; this is source-candidate evidence only.
- Formal server deployment, production restart/traffic, commit, push, tag, and
  GitHub Release were not performed.

## Change under test

`db.Init` now opens file-backed panel SQLite with connection-scoped
`journal_mode(WAL)` and `busy_timeout(5000)` DSN pragmas. The DSN is used so
every pooled physical connection receives the same settings; issuing PRAGMA via
`DB.Exec` would only configure one selected connection.

## Contracts

- `TestInitConfiguresPanelSQLiteWALAndBusyTimeout`
  - reports `journal_mode=wal` and `busy_timeout=5000` ms.
- `TestPanelSQLiteWALAllowsReadDuringLongWriterTransaction`
  - an independent reader completes while a pinned writer holds a long
    `BEGIN EXCLUSIVE` transaction in WAL mode.
- `TestPanelSQLiteConcurrentWritesDoNotLoseRows`
  - 32 concurrent inserts complete without errors and all 32 rows are present.

## Verification

Windows amd64 (explicitly overriding the inherited Linux `GOOS` environment):

```powershell
$env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
$env:JWT_SECRET='terraria-panel-contract-test-secret-20260830'; $env:GIN_MODE='test'
go test ./... -count=1 -timeout=900s
```

Result: all packages passed, including `api`, `db`, `roomcoord`,
`scheduler`, `services`, `storage`, `utils`, and `websocket`.

Linux amd64 race (Go 1.25.0 archive SHA-256
`2852af0cb20a13139b3448992e69b868e50ed0f8a1e5940ee1de9e19a123b613`):

```bash
bash qa-wip-linux-race-current.sh
```

Result: all race-covered packages passed: `api`, `config`, `db`, `middleware`,
`roomcoord`, `scheduler`, `services`, `storage`, `utils`, and `websocket`.

## Fresh Linux artifact smoke

Built from the same current source tree with Windows Go cross-compilation:

```powershell
$env:GOOS='linux'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
go build -trimpath -o D:\CodexData\terraria-panel-linux-amd64-qa-current-20260830-wal ./
```

- Binary: `D:\CodexData\terraria-panel-linux-amd64-qa-current-20260830-wal`
- SHA-256: `2F359A0363701C977F366F88A406D563F27220072EB7A1FFA896709D3927AF82`
- Disposable root: `D:\CodexData\tr-panel-artifact-e2e-fs-boundary-20260830-wal`
- Ports: panel `18982`, Vanilla `11121`, TShock `11122`
- Harness: `qa-wip-artifact-vanilla-tshock-e2e.sh`
- Result: `ARTIFACT_E2E=PASS`; no listener or panel process remained after cleanup.

## Boundary classification

This closes only the panel SQLite WAL/busy/concurrent-write contract on the
current source tree. It does not close TShock SQLite busy/WAL under live server
writes, long transactions, high-contention fault injection, filesystem
identity/TOCTOU, the final Linux amd64 candidate rebuild, or release gating.

## Follow-up TShock and installation rollback work

- Added `api/tshock_sqlite.go` and routed TShock bootstrap/schema, database
  management, stats, user, and ban handlers through `openTShockSQLite`.
- TShock connections receive `busy_timeout=5000ms` on every pooled connection,
  with a bounded per-handle pool (`max open=4`, `max idle=2`). TShock does not
  force WAL during request bootstrap because changing journal mode requires an
  exclusive lock and can make a live database appear uninitialized.
- `TestOpenTShockSQLiteAppliesBusyTimeoutToEachPhysicalConnection` passed for
  four pinned physical connections. Existing TShock lock-wait and stable
  `503/TSHOCK_DB_BUSY` contracts also passed.
- Reworked `uninstallTShockKeepData` to stage retained data beside the target,
  publish by rename, and keep an explicit rollback path. A copy/restore failure
  no longer destroys the only existing TShock database/world/plugin tree.
  `TestUninstallTShockKeepDataPublishesRetainedDataAtomically` passed.

These changes are still source-candidate evidence. They do not close the full
TShock install/upgrade/rollback chain or final-candidate acceptance.

## TShock 5 disposable installation matrix (2026-08-30 continuation)

The current source now exposes the production TShock installer through an internal
hooked transaction wrapper; the production entry point still supplies the real
downloader, finalizer, validators, marker writers, and atomic directory publisher.
This only makes failure stages deterministic for QA and does not change the
production sequence.

Contracts added in `api/tshock_install_atomic_contract_test.go`:

- `TestTShock5DisposableArchiveExtractionUsesLocalHTTPFixture` served a local
  ZIP fixture and verified download, extraction, core files, and archive cleanup.
- `TestTShock5DisposableInstallUpgradeAndFailureMatrix/new install publishes a complete TShock 5 tree`
  verified the fresh install publishes core files and both version markers.
- `.../upgrade preserves user data and replaces only program files` verified the
  new core replaces the old program while plugins, `tshock.sqlite`, Worlds, and
  root `.wld` data survive.
- `.../incomplete package leaves the old installation untouched` verified core
  validation fails before publication and no stage directory remains.
- `.../publish failure rolls the old directory back` injected the second rename
  failure, observed the rollback rename, and verified the old core/sentinel were
  restored with no stage or previous directory leak.

Focused command (Windows amd64, CGO disabled, ephemeral QA JWT secret):

```powershell
$env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
$env:JWT_SECRET='terraria-panel-contract-test-secret-20260830'; $env:GIN_MODE='test'
go test ./api -run 'TestTShock5Disposable|Test(ValidateStagedTShockInstallation|CopyMissingTShockCoreFiles|ReplaceTShockInstallationDirectory|CopyTShockUserData|UninstallTShockKeepData)' -count=1 -timeout=120s
```

Result: `ok terraria-panel/api`.

Full Windows source-candidate rerun after the change:

```powershell
go test ./... -count=1 -timeout=900s
```

Result: all packages passed (`api`, `config`, `db`, `middleware`, `roomcoord`,
`scheduler`, `services`, `storage`, `utils`, `websocket`; packages without tests
reported no test files).

Boundary: this closes a disposable TShock 5 package/install/upgrade/failure-
rollback contract on the current source tree. It does not close real TShock 5
network/CDN installation, Linux .NET 6 runtime installation, final-candidate
rebuild, frontend final gate, or any formal-server operation.
