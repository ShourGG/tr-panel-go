# Workshop / SteamCMD Real Download QA (2026-08-29)

## Scope

- Environment: disposable WSL `Ubuntu-24.04` only.
- Panel candidate: `D:\CodexData\terraria-panel-live-entries-linux-qa-20260829-214311\terraria-panel`.
- Panel candidate SHA-256: `F78AEBD35325F71D7E538FAF8655F729ED66B5F6CFB783A248F8A12F2B31549F`.
- Harness: `qa-wip-workshop-steamcmd-e2e.sh`.
- Harness SHA-256: `1C447D0862950B52CEF1C62EAFB5136146790DE09301756D0850115CA421724F`.
- SteamCMD source: `D:\CodexData\steamcmd-real-workshop-20260826`.
- SteamCMD launcher SHA-256: `8923D31A856A9B7FF77B3976CAFA8BFCA62C4D61EE8369184FE4F1DA2194FE7E`.
- QA root: `D:\CodexData\tr-panel-workshop-e2e-live-20260829-001500`.
- Isolated SteamCMD HOME: `D:\CodexData\steamcmd-home-workshop-live-20260829-001500`.
- Panel port: `20781`.
- Workshop AppID/item: `1281930 / 2619954303` (`Recipe Browser`).
- Expected installed MOD SHA-256: `5F4426D943E41D562B8A7A869387D935263D438714C307C54525ED46ECF3BFED`.
- Evidence JSONL: `D:\CodexData\terraria-workshop-e2e-live-20260829-001500.jsonl`.
- Evidence JSONL SHA-256: `F61015C2F4780E20DF9721932BDC712CFC46AB899A9F0B53EBA1139425158887`.
- Harness log: `D:\CodexData\terraria-workshop-e2e-live-20260829-001500.log`.
- Harness log SHA-256: `E1216DB664DAD8CBDE98D5AE236482621D7A5553710FC6A0F804FE9E450F380A`.
- Outer WSL/Bash wrapper result: `__HARNESS_RC=0`; unified process exit code `0`.

No Steam account, production data directory, production process, production
port, formal deployment, production restart, production traffic, commit,
push, tag, or Release publication was used.

## Results

`WORKSHOP_API_E2E=PASS`

| Check | Result |
| --- | --- |
| Panel readiness/authentication | `GET /` 200; register/login 200 |
| SteamCMD initial state | ready; isolated HOME contained no Workshop item; `downloaded_mods=0` |
| Existing MOD replacement | old `RecipeBrowser.tmod` retained until successful replacement; hash changed |
| Real SteamCMD download | actual `workshop_download_item 1281930 2619954303` completed in isolated HOME |
| File integrity | installed `RecipeBrowser.tmod` size `367520`, SHA-256 exact match |
| Enabled state | `enabled.json` contains `RecipeBrowser` |
| Workshop mapping | `workshop_mapping.json` maps `2619954303` to `RecipeBrowser` |
| MOD list API | `GET /api/mods` 200 and installed item enabled |
| Progress lifecycle | `downloading -> installing(92) -> completed(100)`; terminal item and downloading list cleared |
| SteamCMD status after | ready; `downloaded_mods=1` |
| Temporary replacement artifacts | no `.mod-copy-*` or `.mod-backup-*` remained |
| Credential scan | log, evidence JSONL, and panel log had zero unredacted matches |
| Teardown | no QA panel/SteamCMD process; port `20781` closed |

## Independent Post-check

- The final MOD file independently hashes to
  `5F4426D943E41D562B8A7A869387D935263D438714C307C54525ED46ECF3BFED`.
- `enabled.json` and `workshop_mapping.json` exist in the QA data root.
- The isolated SteamCMD Workshop tree contains the downloaded item and its
  `2025.9/RecipeBrowser.tmod` payload.
- No process whose executable path is under the QA root remains.
- The QA port has no listener.

## Boundary

This closes the real SteamCMD/Workshop success, replacement, checksum,
progress cleanup, status counting, and disposable teardown path for the
current candidate. The separate local fault matrix still covers injected
non-zero exit, timeout, empty/truncated copy, rename rollback, backup cleanup,
HTTP retry, and stale-progress cases. Live mirror rate limiting, a live CDN
partial response, and filesystem-specific rename behavior remain separate
boundary tests.
