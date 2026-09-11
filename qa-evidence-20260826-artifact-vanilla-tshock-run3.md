# Final Linux amd64 artifact isolated protocol QA

Date: 2026-08-26 (Asia/Shanghai)

## Scope

Disposable WSL Ubuntu 24.04 only. No formal server deployment, restart, or production traffic was used.

- Candidate artifact: `D:\\CodexData\\terraria-release-artifact-qa-20260826\\terraria-panel`
- Candidate SHA-256: `6dbba4784be3709d0f2044228d74d2f56e0fc805bbca7a2877a327a6032b80fc`
- QA root: `D:\\CodexData\\tr-panel-artifact-e2e-20260826-run3`
- Panel port: `18845`
- Vanilla game port: `11045`
- TShock game port: `11046`

## Results

The disposable `qa-wip-artifact-vanilla-tshock-e2e.sh` run completed with `ARTIFACT_E2E=PASS`.

Vanilla room:

- create/start: HTTP 200
- game listening: confirmed on `11045`
- WebSocket upgrade: HTTP 101
- first WebSocket frame: `connected`
- historical log tail: reached live state
- `version` command: HTTP 200; output observed in WebSocket and room log
- stop/delete: HTTP 200
- generated room directory/log/config cleanup: no leftovers

TShock room:

- create/start: HTTP 200
- game listening: confirmed on `11046`
- WebSocket upgrade: HTTP 101
- first WebSocket frame: `connected`
- historical log tail: reached live state
- `version` command: HTTP 200; output observed in WebSocket and room log
- stop/delete: HTTP 200
- generated room directory/log/config cleanup: no leftovers

## Harness correction

The first attempt was a harness false negative: TShock 5 emitted `侦听端口11044`, while the readiness helper only matched `正在侦听端口`. The helper now accepts both forms plus the English markers. The corrected run above is the authoritative result.

This evidence validates the candidate artifact protocol/cleanup path only. It does not prove tModLoader runtime, real-player protocol 319 statistics, independent systemd installation, frontend bundle correctness, or formal deployment.

