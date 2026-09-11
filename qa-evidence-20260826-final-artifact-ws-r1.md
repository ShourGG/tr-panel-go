# Final Candidate WebSocket QA Evidence (2026-08-26)

## Scope

- Environment: disposable WSL `Ubuntu-24.04` only.
- Harness: `qa-wip-final-artifact-ws-e2e.sh`.
- QA root: `D:\CodexData\tr-panel-final-artifact-ws-e2e-r1-20260826`.
- Panel binary: `D:\CodexData\terraria-panel-running-delete-e2e-r3-20260826`.
- Panel SHA-256: `B26C393F100E6F6E80D0BFC8BDB9688BA2B490E4C4973A2600CEAF6AE4FE7BC0`.
- Evidence JSONL: `D:\CodexData\terraria-final-artifact-ws-e2e-r1-20260826.jsonl`.
- Evidence SHA-256: `96C4D7176C5153582BACE0D763F69E7B0572FA6EFCB76D6549A081FC7B912432`.
- The harness used an isolated copy of `.NET 9.0.19` because the TShock 6
  installation check requires it.

No formal server deployment, restart, production port, or production traffic
was used. The harness rejects a reused root/evidence path, has no active
`rm -rf` command, and only targets recorded PIDs under its own QA root.

## Result

`FINAL_ARTIFACT_WS_E2E=PASS`

| Server type | Runtime proof | WebSocket and command proof | Cleanup proof |
|---|---|---|---|
| Vanilla | `running`, TCP `11071`, PID `92759` | HTTP upgrade `101`, `connected`, live-tail marker, `version` command HTTP 200, post-command version log observed | `stop` and `DELETE` HTTP 200; PID gone; port closed; API record absent; SQLite room row zero; room directory, log, and generated config absent |
| TShock 6.1.0 | `running`, TCP `11072`, PID `92907` | HTTP upgrade `101`, `connected`, live-tail marker, `version` command HTTP 200, post-command version log observed | `stop` and `DELETE` HTTP 200; PID gone; port closed; API record absent; SQLite room row zero; room directory, log, and generated config absent |

The WebSocket client validates the RFC 6455 accept key in addition to the HTTP
101 status. It drains historic messages after the live-tail marker before
issuing `version`, so the recorded version output is causally after the
console command rather than startup history.

## Post-Run Verification

- JSONL record count: 25.
- Evidence credential scan: zero unredacted Bearer, TShock setup/auth, or
  `ADMIN_TOKEN` markers.
- Retained `.log`, `.txt`, and `.jsonl` scan: zero such markers after harness
  sanitization.
- Recorded panel and room PIDs were all gone after exit.
- Ports `18861`, `11071`, and `11072` were closed after exit.
- No room directory, room log, or generated room config remained in the QA
  root.
