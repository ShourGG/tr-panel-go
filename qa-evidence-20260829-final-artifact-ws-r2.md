# Current Candidate Vanilla/TShock WebSocket QA (r2, 2026-08-29)

## Scope

- Environment: disposable WSL `Ubuntu-24.04`.
- Harness: `qa-wip-final-artifact-ws-e2e.sh`.
- Panel candidate: `D:\\CodexData\\terraria-panel-current-qa-20260829`.
- Panel candidate SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`.
- Panel port: `18971`; game ports: Vanilla `11095`, TShock `11096`.
- Evidence JSONL: `D:\\CodexData\\terraria-final-artifact-ws-e2e-r2-20260829.jsonl`.
- Evidence JSONL SHA-256: `36A8C20FA0FC74F8C7B2498F84BFF3B39AEE93E950FEA84E0FBF6C3BB4AFDBB2`.

No formal server deployment, production restart, production traffic, commit,
push, tag, or Release publication was performed.

## Result

`FINAL_ARTIFACT_WS_E2E=PASS`

Both Vanilla and TShock rooms passed:

- registration/login and room creation;
- real start to a listening process;
- WebSocket upgrade `101`, `connected`, and live log tail;
- `version` console command with the output observed through WebSocket;
- graceful stop and direct delete;
- process exit, port closure, API room removal, database row removal, room
  directory/log/config cleanup;
- evidence credential scan with `unredacted_matches=0`.

## Boundary

This is current-candidate disposable WSL evidence. It is not final frozen
Linux amd64 candidate evidence, and it does not cover tModLoader in this run,
live CDN/SteamCMD behavior, or formal production deployment.
