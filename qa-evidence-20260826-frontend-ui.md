# Frontend Playwright QA - 2026-08-26

## Scope

- Target: isolated local panel on `127.0.0.1:18881`, built from the final
  embedded frontend after the version-label fix.
- Data directory: `D:\CodexData\terraria-ui-qa-20260826-final`.
- No formal server was restarted or modified.
- Admin account was created only in the isolated QA database.

## Version-label bug and fix

The browser initially showed `v1.5.1-dev.13` in the desktop layout while the
published release was `v1.5.1-dev.23`. The source-only change was:

```diff
-const CURRENT_VERSION = '1.5.1-dev.13'
+const CURRENT_VERSION = '1.5.1-dev.23'
```

File: external frontend source
`D:\Web项目制作\泰拉瑞亚面板1版 - 副本\frontend\src\views\layout\MainLayoutNew.vue`.

The rebuilt `dist` was copied to both tracked embedded trees:

- `frontend/dist`
- `web/dist`

The old literal is absent from both trees. The new bundle contains
`1.5.1-dev.23`.

The external frontend worktree already contained unrelated user edits. The
audit changed only the current working-tree `CURRENT_VERSION` value; no other
source files in that external worktree were reverted or cleaned.

## Build and contract gates

- `npm run build`: passed (`vue-tsc --noEmit` and Vite production build).
- `npm run test:contracts`: passed, 5/5 tests.
- Build output contained 114 files in the external and each tracked `dist`
  tree.
- Dist backup created before sync:
  `D:\CodexData\terraria-ui-dist-backup-20260826-b`.

## Browser matrix

Authenticated admin routes were loaded at viewport widths `390`, `768`,
`1024`, and `1440`:

`/dashboard`, `/rooms`, `/players`, `/install`, `/modconfig`, `/workshop`,
`/stats`, `/server-logs`, `/rooms/1/logs`, `/files`, `/backup`, `/schedule`,
`/system`, `/profile`.

Plugin-mode routes were also loaded at all four widths:

`/plugin-server`, `/plugin-server/config`, `/plugin-server/console`,
`/plugin-config`, `/tshock-db`.

For every route/width load, navigation completed, no page errors or failed
requests were observed, and API responses were below HTTP 400. At desktop
widths, the visible version label was `v1.5.1-dev.23`; `v1.5.1-dev.13` was not
present.

Theme and route guard checks:

- Theme cycle changed DOM class/storage through `light -> dark -> auto`.
- Rooms mode redirected `/plugin-server/config` to `/dashboard`.
- Plugin mode redirected `/rooms` to `/plugin-server`.
- Clearing the token redirected a protected route to `/login`.
- Server log page opened an authenticated WebSocket and displayed the connected
  state plus initial log frames.
- Interaction smoke on the rebuilt bundle: server-log auto-scroll toggled
  `false -> true`, a non-matching log filter produced `已过滤: 0`, stats range
  changed to `7d`, and no console/page errors were emitted during these steps.

## Geometry observations (not treated as failures)

At 390px, the following data tables are wider than the viewport but are inside
intentional horizontal-scroll containers:

- `/players`: table width about 391px, parent `.overflow-x-auto`.
- `/stats`: table width about 568px, parent `.overflow-x-auto`.
- `/files`: table width about 572px, parent `.overflow-x-auto`.
- `/tshock-db`: tab row extends to about 443px, parent `overflow-x-auto`.
- `/plugin-server/config`: the component-status row extends beyond 768px and
  1024px by design inside its `overflow-x-auto` status-card container.

The document itself remained at viewport width (`body.scrollWidth ===
viewport`) and no page-level horizontal overflow occurred. These should be
reviewed for mobile ergonomics in a later UI pass, but they are not evidence of
an API or runtime failure.

## Remaining coverage gaps

This is frontend/runtime QA only. It does not prove real Vanilla/TShock game
startup, Workshop failure/retry behavior, scheduler execution, player-log
ingestion, or Linux `tr.sh` installation. Formal production deployment remains
out of scope.
