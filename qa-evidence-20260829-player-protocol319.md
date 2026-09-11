# Player Protocol QA (2026-08-29)

- Scope: disposable WSL Ubuntu-24.04 panel and TShock 6.1.0 room only.
- No formal server deployment, restart, production traffic, commit, push, tag, or Release was performed.
- Panel candidate: `D:\CodexData\terraria-panel-current-qa-20260829`
- Panel candidate SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`
- TShock package: `D:\CodexData\terraria-tshock6-qa-20260826\TShock-6.1.0.zip`
- TShock package SHA-256: `C4A63624E49422E46967C4CB6A72B698ACB96DCC645E5B1DAAA0F00E2CB98DB9`
- Harness: `qa-wip-player-stats-e2e.sh` (SHA-256 `8415517523580600600529BB7728A41CC614E3CC74EEAA01324BE5907ECA0938`)
- Bot source was tested in the disposable copy `D:\CodexData\terraria-bot-1.4.5-qa-protocol1456-20260829`; the repository bot source was not changed.
- Linux bot source SHA-256: `420A706622AD08881B66FC7A9FA63377B40664DA4679DCB6963146BF707D654A`
- Linux bot DLL SHA-256: `D7D9A1DDD931674A412DECA5B830A2A2A9483A38CC80AE55C27C7A6D9C0EDA1A`

## Protocol Finding

The TShock binary reports Terraria `1.4.5.6`, but its accepted network protocol identifier is `Terraria319`.

- An isolated run using `Terraria1456Release` was rejected immediately with packet `type=2`, `LegacyMultiplayer.4`; the raw server log says the client version differs. No player slot was assigned and all player tables stayed empty.
- After changing only the disposable bot copy back to `Terraria319` and rebuilding it, the same current panel candidate accepted the connection. This corrects the earlier queue assumption that `Terraria1456Release` was required.

Failed-run evidence:

- JSONL: `D:\CodexData\terraria-player-stats-e2e-protocol1456-20260829.jsonl`
- JSONL SHA-256: `DDBC8A8CD5383FE5D36E6377CD441932218B1DE0A811AEB06670F7B7EE16709A`
- Result: `LegacyMultiplayer.4`, no join/leave, `players=0`, `player_sessions=0`, `player_stats=0`.

## Passing Run

- QA root: `D:\CodexData\tr-panel-tshock6-player-e2e-protocol319-20260829`
- Panel port: `18968`
- TShock port: `11090`
- Player: `QA319Diag5`
- Room reached `running` and listened on port `11090`.
- Bot exit code was `0`; it received a slot, completed WorldInfo/PlayerSpawn, and stayed connected for 21 seconds.
- TShock log contained both `QA319Diag5(N/A)加入了服务器。` and `QA319Diag5离开了游戏。`.
- Final SQLite rows: one player (`offline`), one finalized session (`duration=21`), and one stats row (`login_count=1`, `total_play_time=21`).
- API checks passed: `/api/players`, `/api/stats/players`, `/api/stats/overview`, and playtime/login-count/recent ranking endpoints all returned the player and success payloads.
- Panel monitor markers for join and leave were present; no player/session/parser error markers were present.
- `POST /api/rooms/1/stop` and `DELETE /api/rooms/1` both returned success.
- After teardown, room directory, room log, generated room config, and ports `18968`/`11090` were absent/closed.

Passing artifacts:

- JSONL: `D:\CodexData\terraria-player-stats-e2e-protocol319-20260829.jsonl`
- JSONL SHA-256: `F4063DCF0C4D495D030C76ABBA62B6C2A7B8BC24C153A6EC6A01FF9ACEE36F59`
- Room log: `D:\CodexData\terraria-player-stats-e2e-protocol319-20260829-room.log`
- Room log SHA-256: `50287CC926C3C5DAD9FE6D9B3DCA27EBB577DEA62F64BE252DB8585A49634B38`
- Panel log: `D:\CodexData\terraria-player-stats-e2e-protocol319-20260829-panel.log`
- Panel log SHA-256: `F79DD77930F2849E7ED0B1050E21F2317DF615BC7F8FAC7577ED48E1E34A4D10`

## Remaining Gate

This closes the current-candidate TShock 6 player protocol/statistics path at disposable WSL scope. It does not close the final release gate: the final frozen Linux amd64 candidate must be rerun, and Vanilla/tModLoader player coverage, duplicate-event idempotence, DELETE races, frontend Playwright, Linux/systemd, race tests, and other queued filesystem/lifecycle boundaries remain outstanding.
