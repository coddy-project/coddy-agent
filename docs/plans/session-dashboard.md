# Session dashboard

A dashboard screen that answers "what is going on right now" on **one** Coddy
server: which sessions are working, which wait on the reader, which failed and
which finished, with a provider-usage strip on top and a "Create chat" button
that opens the composer the SPA already has.

Status: planned.

## Scope

In scope:

- `GET /coddy/dashboard` on the current server.
- The Dashboard rail item, its screen, the new-chat dialog and the settings.
- `dashboard.enable` and `dashboard.idle_window_hours` in `config.yaml`.

Out of scope (decided with the operator):

- Swarm aggregation. The dashboard is per server: after switching to node A the
  SPA talks to A and shows A's sessions. No fan-out, no `SessionRef`, no node
  chips, no merging of duplicate ids.
- Branch names on cards.
- Auto-refreshing provider limits: the strip loads on first open and on the
  refresh button only.
- Subagent sessions: root conversations only, like History.

## Decisions

- **Status priority** `waiting > working > error > idle`, classified on the
  server so every client agrees:
  - `waiting`: `permissionPending` or `questionPending`;
  - `working`: `turnActive` or `backgroundRunning > 0`;
  - `error`: `lastErrorSeq > 0` and not waiting or working;
  - `idle`: everything else inside the idle window.
- **"Finished" is idle**, as the operator asked, with an `unread` flag the card
  draws as a dot.
- **Idle window from the server's own config** (default 24 h). Each server has
  its own config, which is exactly what a per-node dashboard wants; no query
  parameter.
- **No cache in v1.** Model and todo are read per request with a per-request
  memo; a short TTL only helps several concurrent clients and the poll is 10 s
  apart. Measure first, cache after a profile.
- **Elapsed time** uses `mgr.TurnStartedAt` for turns this process runs; a turn
  held by another process omits it and the card falls back to `updatedAt`.
- **One source of truth**: the scan and enrichment of `coddySessionsList` moves
  into a helper both endpoints call.

## API

`GET /coddy/dashboard?limit=50` (http tag, same auth as the other coddy routes)

```json
{
  "object": "coddy.dashboard",
  "generatedAt": "2026-12-10T14:32:49Z",
  "activeCount": 4,
  "idleWindowHours": 24,
  "sessions": [
    {
      "id": "sess_...",
      "title": "Index optimisation",
      "status": "working",
      "model": "grok-4.7",
      "cwd": "/work/api",
      "repoRoot": "/work/api",
      "updatedAt": "2026-12-10T14:30:00Z",
      "turnStartedAt": "2026-12-10T14:28:00Z",
      "turnElapsedMs": 120000,
      "todoDone": 0,
      "todoTotal": 4,
      "unread": true,
      "pinned": false,
      "backgroundRunning": 0,
      "permissionPending": false,
      "questionPending": false
    }
  ]
}
```

Order: status priority, then `updatedAt` descending. `limit` default 50, max
100. Rows carry no `error` text: the card shows the state, the chat shows the
failure.

Provider limits stay on the existing `GET /coddy/providers/usage`, called by the
SPA for the current server only.

## Config

```yaml
dashboard:
  enable: true          # the Dashboard rail item and screen
  idle_window_hours: 24 # how long a finished session stays in the done column
```

Carries the whole config chain: schema, `make docs`, `make site-schema`,
`UISchemaMap()`, `config.example.yaml` and the bundled `configure-coddy` skill.

## UI

- `external/ui/src/ui/dashboard/`: `DashboardView.tsx` (columns, polling while
  visible), `SessionCard.tsx`, `ProviderStrip.tsx` (manual refresh, reuses the
  `ProviderUsage` types of `chat/providerUsage`), `NewChatDialog.tsx` (the
  existing composer in a modal), `DashboardSettings.tsx`.
- Rail item in `NavRail.tsx`, route `#/dashboard` in `App.tsx`.
- Settings: the panel on the screen plus the schema-driven Settings section, so
  a disabled dashboard can be turned back on.
- Styles: a new partial under `styles/screens/`, tokens and theme variables only.
- Poll every 10 s while the tab is visible; stop when hidden.

## Tests

- `features/session_dashboard.feature` with a godog harness in
  `external/httpserver`: a working session, a waiting one, a failed one and a
  finished one land in their columns, and a subagent session never appears.
- Go unit tests: status priority, idle window cut-off, unread flag, limit, and
  the empty workspace.
- SPA vitest: card states, polling stops when hidden, settings switch writes the
  config, the dialog opens the composer.
- Browser check at 390 and 1280 px, screenshots for the PR and the docs page.

## Docs

A section in `docs/surfaces/web-ui.md`, its Russian translation, the screenshot
of the real surface, and the contract in `specs/ui/workspace.md`. The config
reference is generated.

## Estimate

Medium-large. The backend is small; the bulk is the screen, the dialog, the
settings, the dictionaries, the tests and the documentation.

## Checklist

- [ ] BDD feature and failing harness test for `GET /coddy/dashboard`
- [ ] Shared session-scan helper extracted from `coddySessionsList`
- [ ] `GET /coddy/dashboard` handler with status classification
- [ ] Go unit tests for status priority, root-only scope, idle window, unread flag
- [ ] `openapi.go` entry and `docs/reference/http-api.md`
- [ ] Config `dashboard` section, schema, UI schema and `configure-coddy` skill
- [ ] `make docs` and the site schema/docs publication
- [ ] Dashboard screen with four columns, cards and 10 s polling
- [ ] Provider cards with manual refresh on the current server
- [ ] New-chat dialog reusing the existing composer
- [ ] Dashboard settings panel and Settings section for enable and idle window
- [ ] English and Russian dictionaries
- [ ] Stylesheet partial on existing tokens
- [ ] SPA tests for card states, polling, settings and the dialog
- [ ] Documentation page, nav entry, Russian translation and screenshot
- [ ] `DESIGN.md` and `specs/ui` contract updates
- [ ] `make test`, `make lint` and the browser layout check
