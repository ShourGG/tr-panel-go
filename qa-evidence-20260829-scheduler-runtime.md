# Scheduler Multi-room Runtime QA (Current Candidate)

- Date: 2026-08-29 (Asia/Shanghai)
- Scope: disposable WSL `Ubuntu-24.04`; Vanilla 1.4.5.8 + TShock 6.1.0 rooms
- Formal server deployment, restart, and production traffic: not performed
- QA root: `D:\CodexData\tr-panel-scheduler-e2e-live-20260829-234000`
- Run log: `D:\CodexData\terraria-scheduler-e2e-live-20260829-234000.log`
- Panel port: `20571`; game ports: `12571` (Vanilla), `12572` (TShock)
- Outer WSL/Bash wrapper result: `__HARNESS_RC=0`; unified process exit code `0`

## Inputs

- Panel candidate: `D:\CodexData\terraria-panel-live-entries-linux-qa-20260829-214311\terraria-panel`
- Panel candidate SHA-256: `F78AEBD35325F71D7E538FAF8655F729ED66B5F6CFB783A248F8A12F2B31549F`
- Harness: `qa-wip-scheduler-runtime.sh`
- Harness SHA-256: `6394DF9BE2075E2FFF9658E101DD034FCCECC7A2CA7809E0DF097B133E589B5E`
- Run log SHA-256: `DC9128CD8C9AA922E51DEB4D9AA8D00E293920C661B743C67FD0DA4CD0F9A775`
- SQLite snapshot SHA-256: `0F9BD42D832A7BB4C6FE671C92CCDD7661308F2CB99829F843957A90A79F1F0C`
- Vanilla fixture SHA-256: `E5961BACEAEEF9CDF64B1B24089016E6307C4F858EA223477DD13705ECA100DB`
- TShock fixture SHA-256: `9287FC5CD9F8790A3D174D6AA017B73A92651DA6EE38DE344CAC4C4484C9CE91`

## Results

| Check | Result |
| --- | --- |
| Panel registration/login | HTTP `200/200` |
| Initial listener ownership | Vanilla `12571 -> PID 1013`; TShock `12572 -> PID 1023` |
| Single scheduled restart | six-field `*/5 * * * * *`, `roomIds:[1,2]`; task disabled after first success; `runCount=1`, `successCount=1`, `failedCount=0` |
| Restarted listener ownership | Vanilla `12571 -> PID 1101`; TShock `12572 -> PID 1108` |
| Legacy scalar command | `roomId:2`, `version`; TShock log contains `Server执行了/version` and `TShock: 6.1.0.0` |
| All-room broadcast | `roomIds:[0]`, message `qa-scheduler-broadcast`; panel log records sends to rooms 1 and 2 |
| Room log cleanup | ten-day-old `room-1.log` removed by executor |
| Backup cleanup | ten-day-old `room-1_qa-old.zip` removed by executor |
| SQLite task state | tasks 1-5 all `last_run_status=success`, `success_count=1`, `failed_count=0`; no non-success terminal log |
| Final room state | both rooms `stopped`, `pid=0`, `process_generation=0` |
| Teardown | no QA-root process; ports `20571`, `12571`, `12572` have no listener |
| Evidence credential scan | `0` matches for bearer token, token JSON, JWT secret, password, or generated QA password patterns |
| Final result | `SCHEDULER_MULTIROOM_E2E=PASS` |

## Harness Corrections Proven By This Run

- The old outer wrapper allowed PowerShell to expand `${PIPESTATUS[0]}`. The fixed invocation passes it to Bash unchanged and returned `0`.
- One shared world fixture allowed a Vanilla 1.4.5.8 world to reach TShock 1.4.5.6 as `LaterVersion`. The harness now accepts a separate `TSHOCK_WORLD_FIXTURE`.
- Room `status=running` was too weak. Initial and post-restart checks now require `ss` listener ownership by the exact room PID.
- The five-second restart task previously remained enabled while readiness was checked, continuously changing process generations. It is now disabled immediately after the first successful tick.
- The custom-command gate now requires the real TShock `/version` output, not only a successful task row.

## Boundary

This proves the scheduler multi-room restart, legacy `roomId`, all-room broadcast, custom command, selected cleanup paths, PID/listener ownership, and teardown for candidate `F78AEBD...1549F`. It does not replace tModLoader scheduler coverage, systemd install/rollback, Workshop/SteamCMD fault injection, filesystem-boundary testing, or the final frozen-candidate rerun.
