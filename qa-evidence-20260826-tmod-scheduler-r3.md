# tModLoader scheduler runtime QA evidence (2026-08-26)

## Scope

- Environment: disposable WSL `Ubuntu-24.04` only.
- Harness: `qa-wip-tmod-scheduler-e2e.sh`.
- Panel binary: `D:\\CodexData\\terraria-panel-tmod-scheduler-e2e-r2-20260826`.
- Panel SHA-256: `F8A7EDFB47A82533D0B22341605B169CC60997BAF72264C3B5CC2E5DAC0CC156`.
- tModLoader package: `D:\\CodexData\\tmodloader-runtime-qa-20260826\\package`.
- tModLoader DLL SHA-256: `0585F4EBB022708A5D2A52BA92C6B4A4F812154D0333B384EF64D2DBD4F5B124`.
- Runtime: isolated `.NET 8.0.30` from `D:\\CodexData\\dotnet8-qa`.
- QA root: `D:\\CodexData\\tr-panel-tmod-scheduler-e2e-r3-20260826`.
- Panel port: `18855`.
- Game port: `11051`.
- Evidence JSONL: `D:\\CodexData\\terraria-tmod-scheduler-e2e-r3-20260826.jsonl`.
- Evidence SHA-256: `E388FD2D7E8821D624D2031799B9841A9085CCE62F0C984108D8CFB64C579DE2`.

No formal server deployment, restart, production port, or production traffic was used.

## Results

The disposable tModLoader scheduler flow completed with
`TMOD_SCHEDULER_E2E=PASS`.

| Check | Result |
|---|---|
| Panel readiness and authentication | register and login succeeded |
| Initial tModLoader start | room entered `running`; PID `76836` |
| Real world generation | `Worlds/qa-tmod-scheduler.wld` created, 2,965,986 bytes |
| Modded sidecar | `Worlds/qa-tmod-scheduler.twld` existed after startup |
| Game listener | TCP `11051` accepted connections |
| Scheduler task | restart task executed successfully; task logs count `2` |
| Scheduler restart lifecycle | PID changed `76836 -> 77199` |
| Restart world preservation | `.wld` remained valid at 2,966,100 bytes and `.twld` remained present |
| Shared installation preservation | tModLoader DLL hash stayed unchanged |
| Stop and delete | both API operations returned HTTP 200 |
| Room cleanup | room directory and room log were removed |
| Shared package boundary | `tModLoader.dll` remained after room deletion with the original hash |

The evidence JSONL contains 22 records. A credential scan found no unredacted
token, password, secret, or bearer value. The earlier r2 attempt is retained
separately as an environment prerequisite failure: it used .NET 9 only while
the package requires .NET 8; it is not included in this PASS result.
