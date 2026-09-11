# tModLoader graceful stop and world-pair QA (2026-08-26)

## Scope

Disposable WSL Ubuntu 24.04 only. No formal server deployment, restart, or
production traffic was used.

The change is in `utils/process.go`: tModLoader now receives one `exit` command
and gets a bounded 60-second graceful-stop window. The generic `save` then
`exit` sequence with a five-second wait is not used for tModLoader, because
`exit` itself performs the final `.wld`/`.twld` save.

## Evidence

Targeted Windows contract test:

```text
GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go test -count=1 ./utils -v
PASS
```

The regression helper waits six seconds after `exit`, records the received
commands, and writes a marker only after graceful completion. The test passed
and observed exactly `exit` (no preceding `save`).

Linux amd64 candidate:

```text
D:\CodexData\terraria-panel-tmod-stop-fix-r1-20260826
SHA-256 401DD3DFD67B91D216ECAE9EE0E72CF05CC70865273CEC1132253E61EFC50B23
```

World persistence/restart run:

- Harness: `D:\CodexData\tmodloader-world-persistence-e2e-run6-20260826.sh`
- QA root: `/mnt/d/CodexData/tr-panel-tmod-world-persistence-e2e-run6-20260826`
- Evidence: `D:\CodexData\tmodloader-world-persistence-e2e-run6-20260826.jsonl`
- Evidence SHA-256: `04A7734C0732E0484209A8A2C4501E45EAA960EF93BC424E4C36896369DC0A7A`
- Result: `status=PASS`
- Three tModLoader stops returned `tModLoader server exited normally`; no
  `SIGKILL` marker was present in the panel log.
- `.wld` and `.twld` remained present through restart, `.twld.bak` rotated as
  expected, the PID changed on restart, the game port closed, and room delete
  removed the room directory and log.

Running-delete run:

- Harness: `D:\CodexData\terraria-running-delete-e2e-r4-20260826.sh`
- QA root: `/mnt/d/CodexData/tr-panel-running-delete-e2e-r4-20260826`
- Evidence: `D:\CodexData\terraria-running-delete-e2e-r4-20260826.jsonl`
- Evidence SHA-256: `85611CFDD3C4B59B4AAED11197CA5123D5FF5A85440B848414A6C3A67E4647F1`
- Result: `RUNNING_DELETE_E2E=PASS`
- Vanilla, TShock, and tModLoader direct DELETE all released PID, port, room
  row, room directory, and room log. The tModLoader DELETE path completed in
  about 11.15 seconds and logged normal graceful exit, with no `SIGKILL`.

Vanilla-world conversion run:

- Harness: `D:\CodexData\tmodloader-world-conversion-e2e-run3-20260826.sh`
- QA root: `/mnt/d/CodexData/tr-panel-tmod-world-conversion-e2e-run3-20260826`
- Evidence: `D:\CodexData\tmodloader-world-conversion-e2e-run3-20260826.jsonl`
- Evidence SHA-256: `085E648225586AC02682EB0D4B08CBB0DE039FC210D1A27776651A6DC80B7053`
- Result: `status=PASS`
- A non-empty shared `.wld` source was copied into the room, tModLoader
  generated the `.twld` sidecar, the source hash stayed unchanged, restart
  preserved the pair, and the final stop completed gracefully.

## Remaining boundary

This proves the isolated package and small-world lifecycle. It does not prove
large worlds whose save exceeds 60 seconds, non-NTFS atomic publication,
non-empty mod profiles with mod-specific save hooks, or formal server behavior.
