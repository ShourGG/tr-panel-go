# Workshop / SteamCMD fault-matrix QA evidence (2026-08-26)

## Scope

- Environment: local Windows disposable test fixtures only.
- No Steam account, production data directory, production process, production
  port, formal server deployment, or production traffic was used.
- The SteamCMD executable is replaced by a child test process. The child writes
  only the requested fixture under a per-test `t.TempDir()` and can exit
  non-zero, hang until cancellation, or leave an empty/partial artifact.
- Workshop API retries use an injected `http.RoundTripper`; this is a local
  simulation of HTTP 429, connection reset, and successful recovery, not a
  claim about a live Steam mirror.

## Commands and artifacts

```powershell
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
$env:JWT_SECRET='qa-secret-32-bytes-minimum-terraria'
go test ./api -run 'TestWorkshopFaultMatrix' -count=1 -json |
  Set-Content -LiteralPath D:\CodexData\terraria-workshop-fault-matrix-test-20260826.jsonl -Encoding utf8
go test ./api -count=1
go test ./... -count=1
```

The first command exited `0`; all matrix tests passed. The saved JSONL is:

- `D:\CodexData\terraria-workshop-fault-matrix-test-r2-20260826.jsonl`
- SHA-256: `FE4D24E8F47EADF78B3764A39D14A2F77BE025D81B3C8E70899A68D2C28DA6BE`

At the time of this run the edited source hashes were:

- `api/mod.go`: `A8B7326A373AC7A0F10E6C30BD408DC921E862654022D0FF11C17409C652FDC2`
- `api/mod_workshop_fault_matrix_contract_test.go`:
  `BFD721359649F6817E8645B17FFEA0CD603C577512DF7BF6F5DC0B947031B00C`

The second command exited `0` (`terraria-panel/api`, `11.819s`). The repository
wide command also exited `0`; API, config, middleware, scheduler, services,
storage, utils, and websocket packages all passed (packages without tests were
reported as `[no test files]`).

## Matrix results

| Case | Injection | Assertions | Result |
|---|---|---|---|
| Invalid Workshop ID | Empty, short, path traversal, and URL-shaped IDs | HTTP 400; no SteamCMD path reached; no download state | PASS |
| SteamCMD non-zero exit | Child emits stdout plus `ERROR` stderr and exits 23 | Async request accepted; status becomes `failed`; stderr is present in progress message; old target remains | PASS |
| SteamCMD timeout | Child emits diagnostics then sleeps; command timeout is 80 ms | Context kills command and classifies `SteamCMD 下载超时`; completion is under 2 s; old target remains | PASS |
| Empty download | Child exits 0 but leaves zero-byte `.tmod` | Install is rejected with `MOD 源文件为空`; old target remains; replacement artifacts absent | PASS |
| Truncated copy | `modFileCopy` fixture returns only 4 of 36 bytes | Size guard reports `复制期间发生变化`; old target remains; `.mod-copy-*`/`.mod-backup-*` absent | PASS |
| Existing-target replacement failure | Second rename (staged file -> target) fails | Third rename restores backup; exact old payload is restored; three rename calls observed; artifacts absent | PASS |
| Successful replacement | Child emits success and writes a non-empty `.tmod` | New payload replaces old target; `enabled.json` and `workshop_mapping.json` persist; progress reaches 100/completed | PASS |
| Backup cleanup failure | Post-install backup removal returns injected error | New target is kept and exactly one old-payload `.mod-backup-*` is retained for manual recovery; staged temp is absent | PASS (intentional recovery policy) |
| HTTP retry recovery | Local transport returns 429, connection reset, then 200 | Exactly three attempts; valid Workshop payload returned | PASS |
| Progress cleanup | Cleanup delay overridden to 200 ms in disposable tests | `downloadingMods` is cleared and terminal progress entry disappears for every async case | PASS |

## Code changes exercised

`api/mod.go` keeps the production cleanup retention at 15 seconds but exposes a
test-only injection variable, allows the copy primitive to be fault-injected,
and preserves the last copy/install error when no candidate can be installed.
Thus empty/truncated/replacement failures no longer collapse into the vague
`未找到 MOD 文件` message. A failed post-install backup removal remains a
warning and deliberately keeps the backup for recovery, matching the existing
commented policy.

## Remaining boundary

This closes the local/disposable fault matrix. It does **not** prove behavior
against a live Steam CDN mirror under rate limiting, a real SteamCMD partial
download, or filesystem-specific rename semantics on a non-NTFS host. The
existing real Workshop success evidence remains separate:
`qa-evidence-20260826-workshop-api-r4.md` with evidence JSONL SHA-256
`13F095AA3690A504514ADF4765AF83F495E55CE83A8485FE860C43A3FF492889`.
