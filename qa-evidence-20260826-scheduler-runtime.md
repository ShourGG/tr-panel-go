# Scheduler runtime QA evidence (2026-08-26)

## Scope

- Environment: disposable WSL `Ubuntu-24.04`, no formal server access.
- Harness: `qa-wip-scheduler-runtime.sh`.
- QA root (latest rerun): `/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4`.
- Prior QA root retained for comparison: `/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run3`.
- Panel binary rebuilt from the current worktree: `/mnt/d/CodexData/terraria-game-check-qa/terraria-panel-scheduler-current`.
- Vanilla package: `/mnt/d/CodexData/terraria-game-install-20260826/vanilla`.
- TShock package: `/mnt/d/CodexData/terraria-tshock6-qa-20260826/root` (`6.1.0`).
- World fixture: `/mnt/d/CodexData/tr-panel-tshock-db-qa-20260826/data/servers/tshock/qa-global.wld`.
- Run log (latest rerun): `/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4.log`.

## Harness correction

The request helper previously called `json.loads()` on every successful response. The panel root returns the embedded HTML shell, so a healthy HTTP 200 raised `JSONDecodeError`; the readiness loop swallowed that exception and reported `panel not ready`. The helper now returns `{raw: ...}` for non-JSON bodies and still decodes API JSON normally. This was a QA harness defect, not a panel readiness defect.

The cleanup fixture is created after both rooms are stopped. This prevents the active room log writer from refreshing the old log fixture's mtime while cleanup is running. The harness now asserts that both stale fixtures are removed and that restart PIDs change.

## Command

```bash
# Rebuild the Linux amd64 QA binary from the current worktree (Windows host):
$env:CGO_ENABLED='0'; $env:GOOS='linux'; $env:GOARCH='amd64'
go build -trimpath '-ldflags=-s -w -X terraria-panel/buildinfo.Version=1.5.1-dev.23' -o D:\CodexData\terraria-game-check-qa\terraria-panel-scheduler-current .

wsl -d Ubuntu-24.04 -u root -- bash -lc 'cd "/mnt/d/codex重要记忆对话/泰拉瑞亚" && WORLD_FIXTURE=/mnt/d/CodexData/tr-panel-tshock-db-qa-20260826/data/servers/tshock/qa-global.wld QA_ROOT=/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4 PORT=18840 VANILLA_PORT=11037 TSHOCK_PORT=11038 PANEL_OVERRIDE=/mnt/d/CodexData/terraria-game-check-qa/terraria-panel-scheduler-current VANILLA_PACKAGE=/mnt/d/CodexData/terraria-game-install-20260826/vanilla TSHOCK_PACKAGE=/mnt/d/CodexData/terraria-tshock6-qa-20260826/root DOTNET_ROOT=/mnt/d/CodexData/dotnet9-qa ./qa-wip-scheduler-runtime.sh > /mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4.log 2>&1; rc=$?; cat /mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4.log; echo HARNESS_EXIT=$rc; exit $rc'
bash -n ./qa-wip-scheduler-runtime.sh
sha256sum /mnt/d/CodexData/terraria-game-check-qa/terraria-panel-scheduler-current
sha256sum /mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4.log
ps/ss check for QA process and ports
grep scheduler lines from `/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4/data/logs/panel.log`
find `/mnt/d/CodexData/tr-panel-scheduler-e2e-20260826-run4/data`
```

## Results

| Scenario | Evidence | Result |
|---|---|---|
| Panel readiness and auth | `REGISTER_HTTP=200`, `LOGIN_HTTP=200` | PASS |
| Two real rooms | Vanilla room `1`, TShock room `2`; both reached `running` | PASS |
| All-room scheduled restart | six-field `*/5 * * * * *`, `roomIds:[1,2]`; task `successCount=1`, `failedCount=0` | PASS |
| Restart lifecycle | Latest run PIDs `{1:953,2:965}` -> `{1:985,2:992}`; task log status `success` | PASS |
| Legacy custom command | scalar `roomId:2`, command `version`; task `successCount=1`, `failedCount=0` | PASS |
| All-room broadcast | `roomIds:[0]`, message `qa-scheduler-broadcast`; task `successCount=1`, `failedCount=0`; panel log shows sends to rooms 1 and 2 | PASS |
| Room log cleanup | old `room-1.log`, 10 days old, selected room `1`; `OLD_LOG_EXISTS=False` | PASS |
| Backup cleanup | old `room-1_qa-old.zip`, 10 days old, selected room `1`; `OLD_BACKUP_EXISTS=False` | PASS |
| Task execution logs | restart, custom command, broadcast records include `running` then `success`, no error message | PASS |
| QA teardown | no matching room processes and no listeners on ports `11037`, `11038`, `18840` after exit | PASS |

Latest panel binary SHA-256 (rebuilt from current worktree):

```text
8406f2f9c53f7fb88e7983f2a518b645d114d525864b00791d26ac504d889b57
```

Latest run log SHA-256:

```text
992370f840ed3d34bc5ffb0847dd9208366bd04bfbe6006135a819497717d5ee
```

## Conclusion

The isolated scheduler runtime path is confirmed for the tested Vanilla + TShock 6 pair: real cron tick, multi-room restart, PID replacement, legacy scalar `roomId`, all-room broadcast, custom command, and selected log/backup cleanup all passed. The shared restart callback path in `main.go`/`api/room.go`/`scheduler/handlers.go` was exercised successfully.

This does not close the full scheduler queue. tModLoader was not included in this run, player join/leave/session accounting was not exercised, and final-release-binary protocol evidence remains a separate gate. Formal server deployment, restart, and production traffic were not performed.
