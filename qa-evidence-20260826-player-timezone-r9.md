# Player Statistics Timezone QA (r9)

- Date: 2026-08-26 (Asia/Shanghai)
- Scope: disposable WSL panel and TShock 6.1.0 room only. No formal server
  deployment, restart, or production traffic was performed.
- Source change under test: `api/player.go` parses SQLite's UTC-naive
  `CURRENT_TIMESTAMP` values as UTC, then converts them to the local display
  zone; explicitly offset timestamps retain their offset.

## Focused Tests

```text
$env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
$env:JWT_SECRET='<ephemeral qa secret>'
go test ./api -run 'Test(ParsePlayerTime|GetPlayers|Player)' -count=1
ok   terraria-panel/api
```

## Fresh Protocol 319 E2E

The panel was rebuilt from the current working tree as a Linux amd64 static
binary and run in a new disposable WSL root. The Terraria 319 client joined
slot 3, completed WorldInfo/PlayerSpawn, remained connected for 20 seconds,
left normally, and populated `players`, `player_sessions`, and `player_stats`.
The player, stats, overview, and all three ranking endpoints returned success;
join/leave monitor markers were present and no parser errors were logged.

The explicit assertion recorded in the JSONL evidence is:

```json
{
  "apiLastSeen": "2026-08-26T17:02:15+08:00",
  "sqliteLastSeenUtcNaive": "2026-08-26 09:02:15",
  "sameInstant": true
}
```

Stop/delete then removed the room directory, room log, generated config, PID,
and game listener. No process or QA port remained.

## Immutable Evidence

| Artifact | SHA-256 |
| --- | --- |
| `D:\CodexData\terraria-panel-player-e2e-r9-20260826` | `9105B87684396B62EB3B070CBBF0222C728FB3514471E2CC7BFD2CBD58BE3F57` |
| `D:\CodexData\terraria-player-stats-e2e-r9-20260826.jsonl` | `BD019092B4931F9A8C4B4BB09A9077E61576982C266B5C8FBB6A2F3162A68579` |
| `D:\CodexData\terraria-player-stats-e2e-r9-20260826.sh` | `6CC2D03BB150D429F81DEC71D52B2F60BFC5346EA4EEEFB3C77FE5B66D9FA0C1` |
| `D:\CodexData\terraria-player-stats-e2e-r9-room.log` | `202CEDC9C36D3E94EECF740E0D290B8C8EC7C007124647DBBE4A42A4A32E99F6` |
| `D:\CodexData\terraria-player-stats-e2e-r9-panel.log` | `DFC1F1CCD66CFFDE2746789B7943FC6465F5FD1F431A5D420364A013C86CE910` |

The run script's raw-log label retained historical r8 filenames; the r9-named
copies above are byte-identical copies from this r9 run. The JSONL evidence and
hashes are the authoritative run record.
