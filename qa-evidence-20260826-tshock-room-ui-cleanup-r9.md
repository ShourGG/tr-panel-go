# TShock Room UI Cleanup QA

Date: 2026-08-26 (Asia/Shanghai)

## Root Cause Of r4/r5 Failure

The failed disposable runs did not show a permanent Go-side SQLite leak. The
panel log recorded:

```text
room.go:352: [ERROR] 删除房间目录失败: unlinkat .../room-1/tshock/tshock.sqlite: permission denied
room.go:366: [INFO] 房间删除成功: ID=1
```

Only the TShock room database survived; the concurrent Vanilla room directory
was removed. The failing orchestrator used three blocks of
`with sqlite3.connect(room_db) as database:`. Python's sqlite connection
context manager commits or rolls back a transaction but does not close the
connection. The final `database` variable therefore retained an open handle
until the orchestrator exited. Windows/WSL drvfs rejected the panel's
`unlinkat` while that handle was open. A two-second delay did not change the
result. The panel process itself had no room database descriptor in
`/proc/<pid>/fd` during a held failure.

The QA harness now calls `database.close()` after each seed/migration block.
The current source also treats a real room-directory deletion error as
`409 ROOM_DIRECTORY_DELETE_FAILED` and leaves the room row for retry instead
of returning a false success.

## Current-Source Disposable R9

- Scope: disposable WSL only; no formal server deployment, restart, or traffic.
- Panel: `D:\CodexData\terraria-panel-tshock-room-ui-current-r9`
- Panel SHA-256: `DADFB15F37D62B7F1D03EC8982AFFAE3F63EDACCF42E23DEAA591F34C37A241C`
- Port: `18863`
- API evidence: `D:\CodexData\terraria-tshock-room-ui-evidence-r9-20260826\tshock-room-api-evidence.json`
- API evidence SHA-256: `3E621F6722161C21BCA59A69A25882F9BE7F5CC9153C4584CEE5BA357A88071E`
- Playwright summary: `D:\CodexData\terraria-tshock-room-ui-evidence-r9-20260826\tshock-room-ui-playwright-summary.json`
- Playwright summary SHA-256: `2D30BBF0288E2EF5BD0194E4550C12221BDF41E626F1F46641134EE4945E728B`
- Seeded room DB SHA-256 before delete: `667B54524AC0DB461C23DBE6ED48C168600447215223B10B1E9FC1DB441FA3A2`

The API and Playwright checks passed for room-scoped bootstrap, Users/Bans/
Regions/Warps/Logs/Stats, CRUD and isolation, TShock 6 schema compatibility,
invalid database paths, and all four viewports (`390`, `768`, `1024`, `1440`).
There were no page errors, console errors, failed responses, or horizontal
overflow. Immediately after `DELETE /api/rooms/1`, the harness recorded
`roomDirAfterDelete=false` and `roomDbAfterDelete=false`; the Vanilla room was
also deleted and the successful disposable root was removed.

## Focused Go Tests

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 JWT_SECRET=<ephemeral>
go test ./api -run 'Test(DeleteRoomRemovesPrivateArtifactsForAllServerTypes|DeleteRoomReportsDirectoryCleanupFailure|TShock)' -count=1 -v
```

Result: `PASS terraria-panel/api` (all selected tests passed, 1.214s).

The cleanup contract covers Vanilla, TShock, and tModLoader private artifacts,
shared-installation preservation, and the injected directory-failure path.

