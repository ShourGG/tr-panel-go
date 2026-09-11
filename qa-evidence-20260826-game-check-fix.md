# `/api/game/check` nested Vanilla fix evidence

Date: 2026-08-26 (Asia/Shanghai)

## Change

- `api/game.go`: `CheckGameInstalled` now reuses `checkVanillaInstalled()` and `checkTModLoaderInstalled()` instead of duplicating flat-path checks.
- `api/game_check_contract_test.go`: added a nested-version/platform regression test. The test uses `1458/Linux/TerrariaServer.bin.x86_64` on Linux and the equivalent Windows layout on Windows.

## Verification

- Native Windows targeted test:

  ```powershell
  $env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
  $env:JWT_SECRET='qa-only-secret-...'
  go test ./api -run 'TestCheckGameInstalled' -count=1
  ```

  Result: package `terraria-panel/api` passed.

- A Linux amd64 binary was built from the modified tree and run in an isolated WSL data directory on port `18833`. The only installed game artifact was:

  `data/servers/vanilla/1458/Linux/TerrariaServer.bin.x86_64`

- After isolated register/login, `GET /api/game/check` returned:

  ```json
  {"data":{"anyInstalled":true,"tmodloader":false,"tshock":false,"vanilla":true},"success":true}
  ```

- Panel log recorded the recursive binary path and the QA process was stopped after verification. No formal server was touched.

## Remaining boundary

- The real Linux endpoint is fixed for the nested layout. Full release/regression testing still remains before any new tag; `v1.5.1-dev.23` is unchanged.

