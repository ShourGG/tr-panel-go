# Frontend Browser QA (Current Candidate, 2026-08-29)

## Scope

- Environment: Chromium through the Playwright skill, against a disposable WSL panel on `http://localhost:18976`.
- Panel candidate: `D:\CodexData\terraria-panel-current-qa-20260829`.
- Panel candidate SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`.
- Browser harness: `qa-wip-frontend-ui-e2e.mjs`.
- Browser evidence: `D:\CodexData\terraria-frontend-ui-e2e-20260829\evidence.json`.
- Evidence SHA-256: `C85C68EA724965F0B443F6A2AC85AC67DC749B70EC599FFFE146121874C62151`.
- The disposable panel was stopped after the run; no production service or traffic was touched.

## Result

The admin login flow succeeded and 200 route combinations were exercised:

- panel modes: `rooms` and `plugin-server`;
- themes: `light` and `dark`;
- viewport widths: `390`, `768`, `1024`, and `1440`;
- route coverage: dashboard, rooms, players, install, workshop, logs, statistics, files, backup, schedule, system, profile, and plugin-server/TShock DB views.

Observed gate counters:

| Check | Result |
| --- | --- |
| Login and token setup | PASS |
| `pageerror` | `0` |
| console error/warning | `0` |
| HTTP 4xx/5xx responses | `0` |
| navigation errors | `0` |
| horizontal overflow | `0` |
| light/dark class mismatch | `0` |
| screenshots | `49` |

Fourteen `net::ERR_ABORTED` request events were observed for the background
`update-info`, `install-info`, and `system-info` calls while the test changed
routes. The panel access log returned HTTP 200 for those requests; they were
navigation cancellation events, not failed responses or page errors.

## Boundary

This closes the current-candidate admin browser geometry/theme/error gate. It
does not prove an ordinary non-admin account, data-rich room/plugin workflows,
real player interactions, or the final frozen candidate. Those remain release
gates and must be rerun after the worktree is frozen.
