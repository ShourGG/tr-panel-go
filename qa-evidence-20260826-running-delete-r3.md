# Running Delete Lifecycle QA Evidence (2026-08-26)

## Scope

- Environment: disposable WSL `Ubuntu-24.04` only.
- Harness: `qa-wip-running-delete-e2e.sh`.
- No formal server deployment, restart, production port, or production traffic was used.
- The harness rejects an existing QA root or evidence file, uses no `rm -rf`,
  and only terminates recorded PIDs whose command line belongs to its own QA
  root.
- QA root: `D:\CodexData\tr-panel-running-delete-e2e-r3-20260826`.
- Panel binary: `D:\CodexData\terraria-panel-running-delete-e2e-r3-20260826`.
- Panel SHA-256: `B26C393F100E6F6E80D0BFC8BDB9688BA2B490E4C4973A2600CEAF6AE4FE7BC0`.
- Evidence JSONL: `D:\CodexData\terraria-running-delete-e2e-r3-20260826.jsonl`.
- Evidence SHA-256: `97F5EF3166EDB6B6C2F273D56238FB5A4E675F7DE2F685BF4468871D8E034896`.

The isolated runtime root combined `.NET 8.0.30` and `.NET 9.0.19`. This is
required because tModLoader needs .NET 8 while the TShock 6 installation check
requires .NET 9. The runtime root is inside the disposable QA directory.

## Result

`RUNNING_DELETE_E2E=PASS`

| Server type | Runtime proof before delete | Direct delete result | Cleanup result |
|---|---|---|---|
| Vanilla | `running`, TCP `11061`, PID `90477` | HTTP 200 | PID gone; port closed; API record absent; SQLite room row zero; room directory, room log, and generated config absent |
| TShock 6.1.0 | `running`, TCP `11062`, PID `90579` | HTTP 200 | PID gone; port closed; API record absent; SQLite room row zero; room directory, room log, and generated config absent |
| tModLoader | `running`, TCP `11063`, PID `90836` | HTTP 200 | PID gone; port closed; API record absent; SQLite room row zero; room directory, room log, and generated config absent |

For all three rows, the first lifecycle action after confirming `running` was
`DELETE /api/rooms/:id`; the harness did not issue `/stop` first.

The shared-boundary snapshot remained byte-identical after every delete:

- Vanilla `TerrariaServer.bin.x86_64`: SHA-256
  `0E69E1B66B01F2E9308324A538E850A4BD3987B8DA362CD0ACAB2E9FBCAE0811`.
- TShock `TShock.Server`: SHA-256
  `26147974BA4C8606CD9D021BA50C8AF1CB1DA47E2DF3AA767CDF369C8C1334F2`.
- TShock shared `ServerPlugins` tree: 4 files, SHA-256
  `1DF10809A28A32FB56D7AA1ED7276A38FDB4C5FB14C04421616253822D8D8651`.
- tModLoader `tModLoader.dll`: SHA-256
  `0585F4EBB022708A5D2A52BA92C6B4A4F812154D0333B384EF64D2DBD4F5B124`.
- Shared world sentinel: SHA-256
  `A06E20F4ADE4B3325DCB135EB3C484302B58D1F5703A5A5A8D8CF04E612876BB`.
- The shared global TShock SQLite path was absent before the run and remained
  absent after every delete.

After the harness exit, its recorded panel and room PIDs were all gone and
ports `18860`, `11061`, `11062`, and `11063` were closed. No room directory,
room log, or generated room config remained.

## Credential Handling

The JSONL has 28 records. Its credential scan found zero unredacted Bearer,
TShock setup/auth, or `ADMIN_TOKEN` markers. The harness sanitizes retained
text logs before exit; the post-run scan of saved `.log`, `.txt`, and `.jsonl`
files also found zero such markers.

## Earlier Harness Attempts

- r1 stopped before room creation because its generated username exceeded the
  product's 20-character username limit. This was a harness input error.
- r2 proved Vanilla direct delete, then TShock start returned HTTP 409 because
  only .NET 8 was available. This was the expected TShock 6 runtime
  prerequisite, not a room-delete failure.
- r3 is the final PASS run for this lifecycle gate.
