# Isolated systemd Installer QA Evidence (2026-08-26)

## Scope

- Environment: local WSL `Ubuntu-24.04` only, with `systemd` as PID 1.
- Harness: `qa-wip-systemd-install-e2e.sh`.
- QA unit: `tr-panel-systemd-qa-r5.service`.
- QA install directory: `/opt/tr-panel-systemd-qa-r5`.
- QA HTTP port: `18881`.
- Candidate panel: `D:\CodexData\terraria-panel-running-delete-e2e-r3-20260826`.
- Candidate SHA-256: `B26C393F100E6F6E80D0BFC8BDB9688BA2B490E4C4973A2600CEAF6AE4FE7BC0`.
- Evidence JSONL: `D:\CodexData\terraria-systemd-install-e2e-r5-20260826.jsonl`.
- Evidence JSONL SHA-256: `AB46FA8FF59BA7C17B5D72484509754815F5A8449A5C1AAC40ADD4FED50ED82A`.

The harness rejects reused QA roots, evidence files, install paths, service
files, registrations, and ports. It only touches its `tr-panel-systemd-qa-r5`
unit and `/opt/tr-panel-systemd-qa-r5` directory. The existing production-name
`tr-panel.service` was observed as `inactive` before the run and its state was
asserted unchanged after cleanup. No remote host, formal server deployment,
production port, restart, or production traffic was used.

## Product Fixes Covered

`tr.sh` now:

- rejects a release binary when `sha256sum` or `SHA256SUMS` is unavailable;
- preserves and uses binary and systemd-unit rollback copies for menu updates;
- checks service health after a menu update and restores the old release on a
  failed health check;
- parses `Environment="PORT=..."` with a strict systemd-unit parser for both
  menu updates and rollback health checks;
- treats public-IP discovery as display-only, so a completed install does not
  return failure when public lookup is unreachable;
- uses LF line endings and passes `bash -n` in the Linux QA environment.

## Result

`SYSTEMD_INSTALL_E2E=PASS`

| Flow | Assertions passed |
|---|---|
| Initial `--install` | SHA-256 verified, unit enabled and active, HTTP health passed, expected binary hash installed, generated unit contract valid |
| Healthy `--install` upgrade | New candidate hash installed, service healthy, unit valid, rollback binary and unit artifacts retained, data/world/backup sentinels preserved |
| Interactive menu update | Option `4` installed a separate candidate hash, then service health, unit contract, and sentinels all passed |
| Broken `--install` update | Command returned nonzero; previous menu-upgrade hash, active service, HTTP health, unit contract, and sentinels were restored |
| Broken interactive menu update | Command returned nonzero; the same previous hash, service, health, unit, and sentinels were restored |
| Missing `SHA256SUMS` via `--install` | Command returned nonzero before replacement; prior healthy binary, service, health, and sentinels remained |
| Missing `SHA256SUMS` via menu update | Command returned nonzero before replacement; prior healthy binary, service, health, unit, and sentinels remained |
| Cleanup | QA unit and install directory removed, port `18881` closed, production-name service state unchanged |

## Credential Handling

- JSONL record count: 58.
- Harness retained-text credential scan: zero unredacted Bearer, setup/auth,
  `ADMIN_TOKEN`, JSON secret/token/password, or `JWT_SECRET` patterns.
- This document deliberately omits all generated secret values.

## Earlier Attempts

- `r1` proved initial install/start/health but exposed that a failed optional
  public-IP lookup caused `set -e` to return failure after a successful install.
- `r2` and `r3` proved initial and noninteractive upgrade flows; their menu
  input environment used `TERM=dumb`, causing `clear` to exit before option 4.
- `r4` reached option 4 and exposed the incorrect `cut -d= -f2` parsing of
  `Environment="PORT=18881"`.
- `r5` is the final complete PASS after fixing those product and harness issues.
