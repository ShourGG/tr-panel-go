# Isolated systemd Installer QA (r9, 2026-08-29)

## Scope

- Environment: local WSL `Ubuntu-24.04`, with `systemd` as PID 1.
- Harness: `qa-wip-systemd-install-e2e.sh`.
- QA unit: `tr-panel-systemd-qa-r9.service`.
- QA install directory: `/opt/tr-panel-systemd-qa-r9`.
- QA ports: `18881` and `18882`.
- Input panel candidate: `D:\\CodexData\\terraria-panel-current-qa-20260829`.
- Input panel SHA-256: `FFCA9197F27290A7B10955ACC89A4C57D6EFD7AC0E2A5A41548DF31993E3EFBE`.
- Evidence JSONL: `D:\\CodexData\\terraria-systemd-install-e2e-r9-20260826.jsonl`.
- Evidence JSONL SHA-256: `7BCBBC2CA199B7C7BEDDCB7C2D605E27189BF44A99DE48C66BBD97ECD88422F5`.

The run used only QA-derived names, directories, units, and ports. The
protected `tr-panel.service` was inactive before and after the run. No formal
server deployment, production restart, production traffic, commit, push, tag,
or Release publication was performed.

## Result

`SYSTEMD_INSTALL_E2E=PASS`

The current candidate passed all of the following isolated checks:

- failed first install with a broken candidate and cleanup of generated files;
- initial install, service activation, health contract, enablement, and hash;
- rejection of a non-listening candidate and restoration of the old service;
- rejection of a foreign listener that did not belong to the panel PID;
- restoration of the primary port after an alternate-port rollback;
- noninteractive upgrade and menu-driven upgrade;
- broken noninteractive and menu upgrades with healthy rollback;
- missing `SHA256SUMS` rejection without replacing the healthy service;
- preservation of data/world/backup sentinels across upgrade and rollback;
- QA unit, install directory, listener, and temporary artifact cleanup;
- retained-text credential scan with `unredacted_matches=0`.

## Boundary

This proves the current candidate against the local WSL/systemd harness. It
does not prove a separate Linux host, live GitHub/CDN download behavior, or
formal production deployment. Those remain separate release gates.
