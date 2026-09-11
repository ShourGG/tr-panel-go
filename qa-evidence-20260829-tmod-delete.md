# tModLoader Scheduler and Runtime Delete QA (2026-08-29)

- Scope: disposable WSL Ubuntu-24.04 runs against the current QA panel candidate only.
- No formal server deployment, restart, production traffic, commit, push, tag, or Release was performed.
- Panel candidate: `D:\CodexData\terraria-panel-current-qa-20260829`
- Panel candidate SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`

## tModLoader Scheduler

- QA root: `D:\CodexData\tr-panel-tmod-scheduler-e2e-20260829`
- Panel port: `18969`; tModLoader port: `11091`
- Package: `D:\CodexData\tmodloader-runtime-qa-20260826\package`
- `tModLoader.dll` SHA-256: `0585F4EBB022708A5D2A52BA92C6B4A4F812154D0333B384EF64D2DBD4F5B124`
- The room reached `running`, created a non-empty `.wld` and `.twld` pair, and listened on port `11091`.
- A real restart task completed with PID replacement `1050 -> 1229`; the task log endpoint returned two entries and no failure count.
- The world pair remained present and the shared `tModLoader.dll` hash did not change after restart.
- Stop and delete returned HTTP 200; room directory and room log were absent afterward, while the shared package remained intact.

Artifacts:

- JSONL: `D:\CodexData\terraria-tmod-scheduler-e2e-20260829.jsonl`
- JSONL SHA-256: `0285B037514378C451A5A3997AFDE56F9A66DF7E00090E44D05286F285C45731`
- Panel log SHA-256: `0425A3DC3BB1D2F6C6B7C40B7845E05221B6E1CFB0D7591B716561C475F402EC`
- Harness: `qa-wip-tmod-scheduler-e2e.sh` (SHA-256 `EA68A005C390C6D4E1F75927A607F76173AC0811D98E13CB3EF57BC4DF8E85C3`)

## Three-Type Runtime Delete

- QA root: `D:\CodexData\tr-panel-running-delete-e2e-20260829`
- Panel port: `18970`; runtime ports: Vanilla `11092`, TShock `11093`, tModLoader `11094`
- The harness copied both .NET 8.0.30 and .NET 9.0.19 into an isolated runtime root and verified both were visible.
- Each room was started to a real listening state and then deleted directly while running.
- Vanilla: PID `1090`, direct DELETE HTTP 200, PID gone, port closed, API room missing, DB room rows `0`, room/log/config absent.
- TShock: PID `1227`, direct DELETE HTTP 200, PID gone, port closed, API room missing, DB room rows `0`, room/log/config absent.
- tModLoader: PID `1481`, direct DELETE HTTP 200, PID gone, port closed, API room missing, DB room rows `0`, room/log/config absent.
- Shared Vanilla server, TShock server/plugins, tModLoader DLL, and sentinel shared world were preserved byte-for-byte by SHA-256.
- Evidence secret scan reported `unredacted_matches=0`.

Artifacts:

- JSONL: `D:\CodexData\terraria-running-delete-e2e-20260829.jsonl`
- JSONL SHA-256: `CF5A2C325EA4A160C46827CD63E3372E59CEA0ADFA1CAF0812C051C79FF068C4`
- Panel log SHA-256: `03FBAF6FE223CE0316E3500BC61222DC8035A46F37BC297B842764F9AE35F739`
- Harness: `qa-wip-running-delete-e2e.sh` (SHA-256 `F7D345C71038D0DD2F0D6A7B09F03418204E49CEC9BD365935A59D471262D7B0`)

## tModLoader Real Runtime (r3)

- QA root: `D:\CodexData\tr-panel-tmod-real-runtime-e2e-r3-20260829`
- Panel port: `18973`; tModLoader port: `11098`
- The current QA candidate reached a real tModLoader listener with PID `1224`; listener ownership was verified against the isolated process tree and command line.
- WebSocket upgrade returned `101`, the live tail connected, and a real `version` command produced the observed `tModLoader v2026.6.3.6` frame and file-log append.
- Graceful stop returned HTTP 200 without `SIGKILL`/forced-termination markers; non-empty `.wld`/`.twld` files and backups were retained.
- A second start replaced PID `1224 -> 1368`; running DELETE returned HTTP 200 and released PID, port, API room, database row, room directory, log, and config artifacts.
- The shared tModLoader DLL/archive and immutable package tree were byte-for-byte unchanged. Final cleanup reported `isolated_processes_remaining=[]`; one outer harness shell carrying the QA path was explicitly classified as external and ignored. Credential scan reported `unredacted_matches=0`.
- Functional path and complete disposable-Wsl E2E gate: `PASS` for this current candidate. This remains non-final evidence because the worktree is dirty and the candidate manifest has `finalFrozenCandidate=false`.

Artifacts:

- JSONL: `D:\CodexData\terraria-tmod-real-runtime-e2e-r3-20260829.jsonl`
- JSONL SHA-256: `9DE59A49895EF4D20E2CE0912BF0245FF673E7EE4CA93FC84889CC964632513D`
- Run log SHA-256: `B802AF3503972A0C3A1D9653CCBE2783793A454AB1290FF6C0EFE7FAABB6A242`
- Harness: `qa-wip-tmod-real-runtime-e2e.sh` (SHA-256 `1F344645E1D4E3263B33131A63E90B406310D9C8EFCE6FAD102CE827790BC4AF`)

## Remaining Limits

These runs close only current-candidate disposable WSL scheduler, tModLoader runtime, and running-delete paths. They do not prove final frozen-candidate behavior, Linux/systemd installation, frontend Playwright gates, race tests, cross-process TOCTOU/locking, symlink/junction/mount boundaries, long-lived handles, or all queued Workshop/TShock 5/outbox cases. Production deployment and production restart remain explicitly excluded.
