# TShock SQLite Lock and File Identity QA (2026-08-26)

Scope is disposable/local only. No formal server deployment, restart, or production traffic was performed.

## Changes

- `api/tshock_db.go` now recognizes the `go-sqlite` primary `SQLITE_BUSY` result code through its `Code()` method.
- TShock mutation handlers (`CreateTShockUser`, `UpdateTShockUser`, `DeleteTShockUser`, `AddTShockBan`, and `RemoveTShockBan`) return a stable HTTP `503` response with `code=TSHOCK_DB_BUSY`, `retryable=true`, and `Retry-After: 1` after the driver's default busy wait. Driver internals are not exposed in the response body.
- No custom retry loop, WAL mode, or new busy-timeout configuration was added. The observed driver default remains approximately 5 seconds.
- Existing room path validation and platform-specific link-count checks were not weakened.

## Windows evidence

Environment: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0`, disposable `JWT_SECRET`.

- Focused lock/path log: `D:\CodexData\terraria-tshock-lock-identity-windows-final-20260826.log`
  - SHA-256: `ED48886008FF334166C07153FD4D751586D4CA4C4077FB9EB01D5C26C322627C`
  - traversal and absolute escape rejected;
  - existing hardlink rejected;
  - symlink tests explicitly skipped because this token lacks `SeCreateSymbolicLinkPrivilege`;
  - short lock waits and duration boundary pass;
  - five concurrent mutations held beyond the driver timeout all returned `503 / TSHOCK_DB_BUSY` around 5.05 seconds.
- Full API test log: `D:\CodexData\terraria-tshock-api-windows-full-20260826.log`
  - SHA-256: `FCC585F21F0CED311E776608DD5270DF8ADD2ED7C5D487366436AE3442FFCB8E`
  - `go test -count=1 ./api`: pass.
- Vet log: `D:\CodexData\terraria-tshock-api-windows-vet-r2-20260826.log`
  - SHA-256: `51EBD6485D9FC0608189959DFCB124DE4808BB05754136A057699A304B9622F1`
  - `go vet ./api`: `exit=0`.
- Pre-change behavior probe (for comparison only): `D:\CodexData\terraria-tshock-busy-legacy-windows-r2-20260826.log`
  - SHA-256: `C95D9F0E3F9DB0F68EFF4E663DEF7423FDE1CB29403C09C2656852F142EA42CC`
  - 5.087 s, HTTP 500, body contained `database is locked (5) (SQLITE_BUSY)`.

## Linux evidence

- Cross-compiled test ELF: `D:\CodexData\terraria-tshock-lock-identity-linux-amd64-final-20260826.test`
  - SHA-256: `1C799ACAD00684ABF1841BD2D5C97865798719192607BDBABBCC1B7C0B3EA70E`
- Focused Linux log: `D:\CodexData\terraria-tshock-lock-identity-linux-final-20260826.log`
  - SHA-256: `AF7161E9CC1D82C1C2A09604DCD2E06665F549E5F8AD238C53535C723EF3AA86`
  - path and lock focused tests pass; the same five mutations returned `503 / TSHOCK_DB_BUSY` around 5.05 seconds.
- Linux all-package run was not accepted as a TShock gate because an unrelated existing Workshop fixture assertion failed:
  `TestWorkshopFaultMatrixAsyncSteamCMDFailures/nonzero_exit_with_stderr` expected `Workshop item failed` but received a fixture process error. The TShock focused sections in that run passed.

## Identity/TOCTOU audit (unresolved)

The current design validates a canonical path string before `sql.Open`; it does not bind the validation to the file descriptor used by SQLite.

- On Linux, an audit probe created a hardlink to the validated database after validation, then demonstrated a later panel write was visible through the external alias.
- On Linux, an audit probe renamed a validated ancestor and replaced it with a symlink before open, then demonstrated the canonical string followed the replacement to the external database.
- On Windows, the post-validation hardlink probe reproduced the same exposure. Symlink reproduction was skipped due missing privilege, so Windows symlink behavior remains unverified.

These are deliberate residual gaps, not passing security claims. Closing them would require handle-relative/open-by-identity semantics (or an equivalent trusted-directory/ACL boundary), not another string or link-count check.

## Remaining gaps

- No evidence yet for real TShock active write load, long transactions, WAL/journal modes, starvation, or lock durations materially beyond the driver's five-second timeout. The stable 503 mapping is proven; retry/WAL/configuration policy remains intentionally undecided.
- `inspectSQLiteSchema` and read-only endpoints still collapse some busy/lock errors into readiness/schema responses; only mutation HTTP contracts were changed here.
- `tshock_file_identity_other.go` cannot report link count on non-Windows/Linux platforms.
- Windows symlink focused tests require a disposable runner with symlink privilege.

## Rollback material

- `D:\CodexData\terraria-tshock-lock-pre-20260826-212534.zip`
  - SHA-256: `520F3B4B04C2E0C2D15F74A5538E83BE25217C9B1831303BA6D481EE6AF13521`
- `D:\CodexData\terraria-tshock-lock-pre-20260826-212534.patch`
  - SHA-256: `6DA102C1FF3BA44EC7DC311AA777267CA78AEC75290E6945209B159F591237D5`
