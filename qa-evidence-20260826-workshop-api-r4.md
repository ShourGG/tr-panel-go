# Workshop API / SteamCMD QA evidence (2026-08-26)

## Scope

- Environment: disposable WSL `Ubuntu-24.04` only.
- Harness: `qa-wip-workshop-steamcmd-e2e.sh`.
- Panel binary: `D:\\CodexData\\terraria-panel-workshop-e2e-r3-20260826`.
- Panel SHA-256: `5923FF8EE3DC5FC4DA939463A40C3D8ED44CC26862D0FBFEF5F59A194A9AE3E9`.
- QA root: `D:\\CodexData\\tr-panel-workshop-e2e-r4-20260826`.
- Panel port: `18853`.
- Workshop AppID: `1281930`.
- Workshop item: `2619954303` (`Recipe Browser`).
- Evidence JSONL: `D:\\CodexData\\terraria-workshop-api-e2e-r4-20260826.jsonl`.
- Evidence SHA-256: `13F095AA3690A504514ADF4765AF83F495E55CE83A8485FE860C43A3FF492889`.

No formal server deployment, restart, production port, or production traffic was used.

## Results

The disposable asynchronous `/api/mods` flow completed with `WORKSHOP_API_E2E=PASS`.

| Check | Result |
|---|---|
| Panel readiness and authentication | `GET /` 200, register 200, login 200 |
| SteamCMD before download | ready, `downloaded_mods=1` |
| Existing MOD replacement | previous `RecipeBrowser.tmod` was replaced |
| Real Workshop download | SteamCMD completed the real item download |
| File integrity | installed `RecipeBrowser.tmod` SHA-256 `5F4426D943E41D562B8A7A869387D935263D438714C307C54525ED46ECF3BFED` |
| tModLoader enable state | `enabled.json` contains `RecipeBrowser` |
| Workshop mapping | `workshop_mapping.json` maps `2619954303` to `RecipeBrowser` |
| MOD list API | `GET /api/mods` 200 and the installed MOD is enabled |
| Async progress cleanup | item and `downloading` list became empty |
| SteamCMD status after download | `GET /api/steamcmd/status` 200, `downloaded_mods=1` |
| Temporary replacement files | no `.mod-copy-*` or `.mod-backup-*` remained |

The evidence JSONL contains 16 records. A credential scan found no unredacted
token, password, secret, or bearer value.

## Code change

`api/steamcmd.go` now shares a deduplicated Workshop content-directory helper
between status reporting and MOD installation. Linux checks the panel-owned
SteamCMD tree plus `/root/Steam`, `$HOME/Steam`, and `$HOME/.steam/steam`;
Windows preserves the panel-owned tree and the existing C/D/E Steam locations.
The status count includes only valid numeric Workshop ID directories and
deduplicates IDs found in multiple roots.
