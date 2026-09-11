# Isolated systemd Installer QA Evidence r8 (2026-08-26)

## Scope

- Environment: local WSL `Ubuntu-24.04`, with `systemd` as PID 1.
- Harness: `qa-wip-systemd-install-e2e.sh`.
- QA unit: `tr-panel-systemd-qa-r8.service`.
- QA install directory: `/opt/tr-panel-systemd-qa-r8`.
- Candidate and restored ports: `18881` and `18882`.
- Initial compatibility binary: `D:\CodexData\terraria-panel-running-delete-e2e-r3-20260826`.
- Initial binary SHA-256: `B26C393F100E6F6E80D0BFC8BDB9688BA2B490E4C4973A2600CEAF6AE4FE7BC0`.
- Evidence JSONL: `D:\CodexData\terraria-systemd-install-e2e-r8-20260826.jsonl`.
- Evidence records: `106`.
- Evidence SHA-256: `685AD36D82878E7F4D4F27E7EB9C64A542FAC719AF7F23330794A0A69976F8DA`.

This run used only the QA-derived unit, directories, and ports. The protected
production-name `tr-panel.service` was `inactive` before and after the run.
There was no remote host access, formal deployment, production restart, or
production traffic.

## Product Contracts Covered

`tr.sh` now:

- verifies that the systemd `MainPID` owns the configured listening socket;
- probes the storage-independent `/api/health` contract first and retains the
  legacy `/api/auth/check-users` fallback for rollback to older binaries;
- rejects arbitrary HTTP 200 listeners as panel health;
- clears `start-limit-hit` before restoring an old unit;
- restores and checks the port parsed from the old unit, even when it differs
  from the requested candidate port;
- removes a failed first-install binary, generated unit, channel file, empty
  rollback directory, and empty install directory when no old service exists;
- preserves existing data/world/backup sentinels during upgrades and rollback;
- rejects unverified release assets when `SHA256SUMS` is missing.

The Go router also registers `/api/health` outside both API rate limiters. The
focused Go contract sent 80 requests from one client IP and received the stable
JSON contract every time without initialized storage.

## Result

`SYSTEMD_INSTALL_E2E=PASS`

| Flow | Evidence established |
|---|---|
| Failed first install with no old service | Nonzero exit; generated binary, `.new`, unit, registration, channel file, empty install directory, and listener removed |
| Initial install | Service active; legacy health fallback valid; expected binary hash installed; unit enabled and valid |
| Broken candidate with old unit on `18882` | Candidate on `18881` rejected; old binary/unit restored; health passed on `18882`; candidate port closed; sentinels preserved |
| Harness return to `18881` | Old port closed; unit, health, and binary hash revalidated |
| Foreign HTTP listener plus active non-listening candidate | Install rejected; listener could not satisfy PID ownership; restored service passed after conflict release |
| Healthy noninteractive and menu upgrades | Candidate hashes, health, unit, enablement, rollback artifacts, and sentinels verified |
| Broken noninteractive and menu upgrades | Both returned nonzero and restored the prior healthy hash, service, unit, and data |
| Missing `SHA256SUMS` | Both entry points rejected the candidate before replacement and retained the healthy service |
| Cleanup | QA unit and install directory absent; ports `18881` and `18882` closed; protected service state unchanged |

## Boundaries

- The initial binary is a prior isolated QA artifact, not the final Linux
  amd64 release candidate. It intentionally proves backward-compatible health
  fallback and installer behavior.
- The generated good/broken releases are deterministic harness fixtures. They
  do not prove live GitHub mirror, CDN, or production host behavior.
- When a foreign process continues to hold the old service's port, no restored
  service can bind that port. This run proves rejection, artifact restoration,
  and successful recovery after the deliberate conflict is released.
- Formal deployment, restart, traffic verification, commit, push, tag, and
  Release publication remain excluded.

## Cleanup And Credential Check

- `tr-panel-systemd-qa-r8.service`: absent/inactive after cleanup.
- `/opt/tr-panel-systemd-qa-r8`: absent after cleanup.
- TCP `18881`: closed after cleanup.
- TCP `18882`: closed after cleanup.
- Protected `tr-panel.service`: `inactive` before and after.
- Retained-text credential scan: `0` unredacted matches.
