# Isolated systemd Installer QA (r10, 2026-08-29)

## Scope

- Environment: local WSL `Ubuntu-24.04`, with `systemd` as PID 1.
- Harness: `qa-wip-systemd-install-e2e.sh`.
- QA unit: `tr-panel-systemd-qa-r10.service`.
- QA install directory: `/opt/tr-panel-systemd-qa-r10`.
- QA ports: `20681` and `20682`.
- Input panel candidate: `D:\CodexData\terraria-panel-live-entries-linux-qa-20260829-214311\terraria-panel`.
- Input panel SHA-256: `F78AEBD35325F71D7E538FAF8655F729ED66B5F6CFB783A248F8A12F2B31549F`.
- Evidence JSONL: `D:\CodexData\terraria-systemd-install-e2e-r10-20260826.jsonl`.
- Evidence JSONL SHA-256: `4421EDDA0AD0DFED98C5844E905487851352C45C11D1619430752EE4592534E9`.
- Harness run log: `D:\CodexData\terraria-systemd-install-e2e-r10-20260829.log`.
- Harness run log SHA-256: `9D5D8E20E642554A858AEA1E5A9936E39133D349A9B10C4A388AAC7206B8A6FE`.
- Harness SHA-256: `D5EF12E6D0CA3034F9FC8A8282E323005FE408576B580C0ECB12A09B2FF0B018`.
- Outer WSL/Bash wrapper result: `__HARNESS_RC=0`; unified process exit code `0`.

The run used only QA-derived names, directories, unit, and ports. The
protected `tr-panel.service` was `inactive` before and after the run. No
formal server deployment, production restart, production traffic, commit,
push, tag, or Release publication was performed.

## Result

`SYSTEMD_INSTALL_E2E=PASS`

The current `f78aebd...1549f` candidate passed all of these isolated checks:

- broken first install returned nonzero and removed generated binary, unit,
  registration, channel, install directory, and listener artifacts;
- initial install activated and enabled the QA service, passed `/api/health`,
  and installed the exact candidate hash;
- rollback to a healthy old unit on alternate port `20682` restored the old
  service and later restored the primary port `20681`;
- a non-listening candidate and a foreign HTTP listener were rejected without
  accepting arbitrary HTTP `200` as panel health, and the old service recovered;
- noninteractive and menu-driven healthy upgrades passed with rollback
  artifacts and data/world/backup sentinels preserved;
- broken noninteractive and menu upgrades returned nonzero and restored the
  previous healthy binary, unit, health contract, and sentinels;
- missing `SHA256SUMS` was rejected by both entry points before replacement;
- generated unit contract, `MainPID` listener ownership, enablement, and port
  transitions were validated;
- QA unit, install directory, listeners, and temporary artifacts were removed;
- retained-text credential scan reported `unredacted_matches=0`.

## Independent Post-check

- `systemctl is-active tr-panel.service`: `inactive`.
- `tr-panel-systemd-qa-r10.service`: absent after cleanup.
- `/opt/tr-panel-systemd-qa-r10`: absent after cleanup.
- TCP `20681` and `20682`: closed after cleanup.
- Evidence input and installed initial hash both equal the current candidate
  `F78AEBD...1549F`.

## Boundary

This proves the current candidate against the local WSL/systemd harness. It
does not prove a separate Linux host, live GitHub/CDN download behavior, or
formal production deployment. Those remain separate release gates.
