# Current r18 Vanilla/TShock console and WebSocket E2E

Date: 2026-08-30 (Asia/Shanghai)

This was a disposable, non-production run. It did not deploy or restart a formal server and did not use production traffic.

## Candidate

- Binary: `D:\CodexData\terraria-panel-player-command-qa-20260830-r18\terraria-panel`
- SHA-256: `7C591FA847FAA3B2039E9EA5CE687B9C6FB96BEF23BF52BE508A7089D6F0AE95`
- QA root: `D:\CodexData\tr-panel-final-artifact-ws-e2e-current-r18`
- Evidence JSONL: `D:\CodexData\terraria-final-artifact-ws-e2e-current-r18.jsonl`
- Evidence SHA-256: `E345E0D845EAC1EB737B489F109556EFDEF5E0CE05A72E9EECF5FB8558524C29`
- Panel port: `18899`
- Vanilla port: `11099`
- TShock port: `11100`
- TShock runtime: .NET `9.0.19`

The test-only real PTY timeout contract was added after r18 was built. No product source changed, and the product binary hash remained unchanged.

## Real Vanilla 1.4.5.8

- Registration and login returned HTTP 200.
- Room creation and startup returned HTTP 200.
- The room reached `running` with PID `4752`, and TCP port `11099` listened.
- The room-log WebSocket upgraded with HTTP 101, emitted `connected`, and reached the live tail.
- `POST /api/rooms/1/command` with `version` returned HTTP 200.
- The command result was observed through the live WebSocket stream.
- Stop and DELETE returned HTTP 200.
- The PID exited, port closed, API and SQLite room rows disappeared, and the room directory, room log, Vanilla config, and TShock config had no leftovers.

## Real TShock 6.1.0

- Room creation and startup returned HTTP 200.
- The room reached `running` with PID `4933`, and TCP port `11100` listened.
- The room-log WebSocket upgraded with HTTP 101, emitted `connected`, and reached the live tail.
- `POST /api/rooms/2/command` with `version` returned HTTP 200 through the PTY-backed command transport.
- The command result was observed through the live WebSocket stream.
- Stop and DELETE returned HTTP 200.
- The PID exited, port closed, API and SQLite room rows disappeared, and all generated room/config/log artifacts checked by the harness were absent.

## Transport gates

- Windows `go test ./utils -count=1`: PASS (`23.538s`).
- Linux Go `1.24.4` `go test -race ./utils -count=1`: PASS (`32.119s`), with no data-race report.
- New Linux-only `TestSendCommandContextTimesOutAndPoisonsRealPTY`: PASS under `-race`; a real PTY with a non-reading child timed out in a bounded window, poisoned/closed the transport, and rejected the second command.
- Evidence secret scan: `unredacted_matches=0`.

## Verdict and remaining scope

The current r18 product binary has disposable real-server proof for unified Vanilla pipe and TShock PTY console delivery plus live WebSocket output. This does not make r18 a frozen release candidate.

## Current r18 tModLoader runtime

- QA root: `D:\CodexData\tr-panel-tmod-real-runtime-e2e-current-r18`
- Evidence JSONL: `D:\CodexData\terraria-tmod-real-runtime-e2e-current-r18.jsonl`
- Evidence SHA-256: `98D3BB714887AB3392DAC0C55332938F082C3B1F7AF9A17870B4765DAFCEB274`
- Panel log SHA-256: `1B73A2C4364D89FAACF7670FF997AFCF3E4B10A3F8555C0106DD8622CA01C7D1`
- QA manifest SHA-256: `30DF45B25174163191D3A1F86891E10104E8590079CF27C63AD0AC341D608F24`; it explicitly states `finalFrozenCandidate=false`.
- tModLoader `2026.6.3.6` reached `running`; PID `1178` owned listener `11101` and its command line belonged to the isolated root.
- WebSocket returned HTTP 101, reached live tail, and delivered the real `version` response; the room file log also appended the response.
- Explicit stop completed in `8.958s` without `SIGKILL`/forced-stop markers. Non-empty `.wld` and `.twld` were saved, and their prior revisions appeared as `.bak` files.
- A second start replaced PID `1178 -> 1319`; running DELETE completed in `11.031s`, then released PID, port, API row, SQLite row, room directory, log, and configs.
- The shared and isolated package trees remained byte-for-byte unchanged; final process cleanup was empty and the credential scan reported zero matches.

The current r18 product binary therefore has disposable real-server console/WebSocket proof for Vanilla, TShock 6, and tModLoader, plus lifecycle cleanup proof for all three. It remains a dirty non-final candidate.

## Current r18 multi-room scheduler runtime

- QA root: `D:\CodexData\tr-panel-scheduler-e2e-current-r18`
- Run log: `D:\CodexData\terraria-scheduler-e2e-current-r18.log`
- Run-log SHA-256: `F37ED9C470157E9567AB067571D662F74FAAAF4624EAA68DADBF398F79626E5B`
- Harness SHA-256: `6394DF9BE2075E2FFF9658E101DD034FCCECC7A2CA7809E0DF097B133E589B5E`
- Real Vanilla and TShock rooms reached `running`; listener ownership matched panel PIDs `1014` and `1023`.
- A six-field cron restart targeted both room IDs. The task completed `1/1 success`, changed both PIDs to `1101` and `1108`, and both new PIDs owned the expected listener ports.
- A legacy scalar `roomId` custom-command task completed `1/1 success`; TShock recorded `Server执行了/version` and `TShock: 6.1.0.0`.
- An all-room `roomIds:[0]` broadcast task completed `1/1 success`. The executor log records sends to room 1 and room 2; the TShock room log records `/broadcast qa-scheduler-broadcast` and the resulting server broadcast.
- Manually triggered `cleanup_log` and `cleanup_backup` tasks removed ten-day-old room-scoped fixtures. Restart, command, and broadcast task-log endpoints each contained a terminal `success` record.
- Cleanup released panel/game ports and left no isolated process using the QA root.

Still queued: TShock 5 clean install/runtime; SteamCMD/CDN fault injection; player/frontend final reruns; Linux systemd/upgrade/rollback; final unique candidate, checksums, manifest, and release review. Formal deployment, formal restart, production traffic, commit, push, tag, and GitHub Release remain unexecuted.
