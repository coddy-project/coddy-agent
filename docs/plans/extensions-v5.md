# Extensions API v5 for the console and Web UI

**Status** Initial implementation on top of API 4 at `586762712`. See the [example packages and implementation notes](https://github.com/coddy-project/coddy-extentions/blob/9955f093ed9aeec3a3b1ba8de8ac7087c57d8c42/api-v5/README.md) for the current contract and [portable SDK types](https://github.com/coddy-project/coddy-extentions/blob/9955f093ed9aeec3a3b1ba8de8ac7087c57d8c42/api-v5/sdk.d.ts) for callback signatures. Sections 1–7 describe the full target. The following table distinguishes the running features from the remaining work.

| Area | Available | Remaining |
| --- | --- | --- |
| Host | API 5 validation and approval, independent Web UI and CLI preferences, private per-session feeds, QuickJS controllers, WASM ABI 1, frame revisions | Full feature negotiation, development reload on file change and performance gates |
| Layout | Web side tabs and inline slots, console sidebar or narrow inline fallback, forms, one virtual list per panel, text drawing and hit regions | Native terminal overlay and mouse handling, additional drawing primitives and multiple independently scrolling lists |
| Human tasks | Session KV, assign/list/withdraw tools, editable answer drafts | Durable outbox, deduplication and confirmed delivery across clients |
| Replay and activity | Bounded in-memory editor history, stepping, agent, tool, permission and usage events | Seek/playback timeline, durable history, comprehensive remote events |
| FileTree | Rooted directory navigation, previews and virtual rows with WASM input | Git metadata, search, follow and full remote workspace access |
| Recommendations and Capture | JS and WASM predicates, explicit ZIP selection and digest approval, browser recording, local preview, save and discard | Trusted catalog, native recorder and publication adapters |

## 1. What a user should be able to do

- Install one ZIP, open its task panel in the console, hide that panel in the Web UI and keep the extension's tools available.
- Use FileTree beside a conversation on a wide terminal and open it as a focused overlay on a narrow one. Scroll a large tree without allocating a component for every file.
- Run a panel written entirely in WASM. Its author controls layout, visible rows, drawing, selection, keyboard and pointer behavior. The same package can also use built-in controls and a JavaScript controller.
- Review the edits made during one turn, watch subagents work, or answer an assigned task while the agent continues.
- See a dismissible offer to record a demo only when it is relevant. Inspect the package, choose what to record, preview locally and decide separately whether to publish.

Use these workflows as acceptance tests for a public SDK. Keep example-specific logic in extension packages. Claude Code mods provide behavioral references. Running their source unchanged would require a separate compatibility layer.

## 2. Package and compatibility

Keep the existing ZIP, SHA-256 approval, `manifest.json`, browser `ui.entry`, WASM `backend.entry` and ABI 1. Add a portable `views` section. Its controller is optional. A dedicated renderer can use the existing backend entry through a restricted invocation. A package can ship only portable JavaScript, only WASM, or a combination with the existing Web UI module. TypeScript authors bundle to one JS module before packaging.

Example of a WASM-only package with two panels and an optional recommendation. All paths refer to files inside the approved ZIP.

```json
{
  "api": 5,
  "id": "review-desk",
  "name": "Review Desk",
  "version": "1.0.0",
  "permissions": [
    "views.render", "views.commands", "views.recommend",
    "changes.read", "workspace.read"
  ],
  "backend": { "type": "wazero", "entry": "review.wasm", "abi": 1 },
  "views": {
    "surfaces": ["web", "cli"],
    "panels": [
      {
        "id": "replay",
        "title": "Replay",
        "surfaces": ["web", "cli"],
        "default_surfaces": ["cli"],
        "placement": "right",
        "fallback": "overlay",
        "command": "replay",
        "events": ["turn.completed", "file.editApplied"],
        "renderer": {
          "kind": "wasm",
          "handler": "replay",
          "uses": ["changes.read", "workspace.read"]
        }
      },
      {
        "id": "summary",
        "title": "Summary",
        "surfaces": ["web"],
        "placement": "chat.after",
        "events": ["turn.completed"],
        "renderer": { "kind": "wasm", "handler": "summary", "uses": [] }
      }
    ],
    "recommendations": [
      {
        "id": "record-demo",
        "surfaces": ["web", "cli"],
        "when": { "event": "turn.completed", "hasChanges": true },
        "predicate": { "kind": "wasm", "handler": "offer-demo" },
        "title": "Show reviewers what changed",
        "description": "Record a demo and preview it before sharing.",
        "action": { "type": "installAndRun", "target": "capture", "command": "record" },
        "cooldown_seconds": 86400
      }
    ]
  }
}
```

For a portable JS panel set `views.entry` to `views/main.js` and use `"renderer": {"kind":"js","handler":"monitor","uses":[]}`. Bind the declared name in `activate(coddy)`. The host owns the mapping from handler names to contributions. Names in a returned view cannot register new permissions, commands or entry points.

### Surface selection

Use **one parameter, `surfaces`**, for panels, individual virtual lists, cards, commands and recommendations. The values are `web` (including a desktop window hosting the SPA) and `cli` (interactive console). Print mode, ACP without a UI, gateways and background jobs never mount views. A remote terminal is still `cli`. Placement and available features are separate from surface identity.

| Declaration on a panel | Result before user preferences |
| --- | --- |
| `"surfaces": ["cli"]` | Console only |
| `"surfaces": ["web"]` | Web UI only |
| `"surfaces": ["web", "cli"]` | Both |
| Both with `"default_surfaces": ["cli"]` | Initially console only. The user can also enable the Web UI panel. |
| Omitted | Inherit the parent's allowed surfaces. At the root the default is both. |

1. Validate nonempty, unique, known values. A child can narrow its parent. Reject a wider manifest declaration, an empty array, or defaults outside the allowed set. For dynamic children filter against the mounted parent's effective set. A nested list cannot turn on a hidden panel.
2. Resolve a contribution only if the package digest is enabled, the surface is allowed, required features are present and policy permits it. Apply a saved user choice if present, otherwise `default_surfaces` or the allowed set. Operator restrictions always win. A preference may hide all surfaces.
3. Add independent **Web UI** and **CLI** switches per contribution in Settings > Extensions and `/extensions`. Show an unsupported target as unavailable with a reason. Include Reset to defaults. Store explicit choices by operator profile, extension ID, contribution ID and surface at the owning installation. Persist outside the checkout. Preserve choices across approved updates only for surviving IDs and supported targets. A choice grants no package approval.
4. Keep visibility, whether a panel is currently open, and backing service lifetime separate. Closing a panel releases its view instance. Disabling a surface also removes its commands, shortcuts, listeners and pending UI work. Tools and explicit backend services follow their own enablement. A hidden panel gets no data. An active status badge or recommendation needs its own declared subscription.
5. Apply the filter **before** loading a controller, invoking WASM, querying data or testing a predicate. If other views share a controller, release only the hidden handler. Scope this guarantee to portable contributions. Existing same-origin `ui.entry` modules retain their Web UI trust model and must be disclosed separately.
6. In standalone CLI and Web UI sharing one home, propagate preference changes by store revision. For `--remote`, label the local CLI and server Web UI as separate installations. Only expose switches the current operator can change. Never copy a remote package, approval or setting into the local installation automatically.

### Compatibility work

- Extend `internal/extensions/store.go`, add `manifest_v5.go`, validate archive paths, entries, unique IDs, command collisions, event names, handler kinds, permissions and per-handler `uses`. Cover the portable-only case in entry digest calculation. Bind every asset lookup to the approved package SHA. Reject v5 fields and grants in older manifests.
- Audit exact version comparisons in v4 method publishing, backend HTTP dispatch, context policy, workspace tabs, namespaces and provider catalog. Use an explicit supported range plus the relevant feature and permission checks. Keep v1-v4 behavior and the browser SDK's existing `coddy.api` contract. Check future versions before evaluating scripts or styles.
- Update the manifest schema and example builders in [coddy-extentions](https://github.com/coddy-project/coddy-extentions), Go validators, web compatibility checks and TypeScript declarations together. Add per-view `required_features` for `views.wasm.v1`, `views.draw.v1`, `views.virtualList.v1`, `changes.steps.v1` and `capture.browser.v1`. A missing view feature disables that contribution with a diagnostic. Preserve package-wide `required_features` for mandatory dependencies.
- Reserve built-ins and existing server commands. Offer `/<extension-id>:<command>` for conflicts. Show the resolved name in completion and help. A local view command neither starts a model turn nor enters the prompt queue.

## 3. Execution model

```text
Session manager, tool events, workspace and usage snapshots
                   |
       scoped event and query adapters
                   |
     view host (policy, state, generation, budgets)
       |                                      |
   JS controller in QuickJS             WASM ABI 1 handler
       |                                      |
       +------ validated view and actions ----+
                   |
       Go console TUI or Web UI React components
                   |
        scoped input back to the view host
```

**Ownership.** Put wire types, validators and lifecycle code in an untagged Go package such as `internal/extensionviews`. Keep package loading and invocation in `internal/extensions`. Use small interfaces for session queries, storage and actions to avoid import cycles. The `cli` and `http` adapters own their respective transports. A lean build must compile without either adapter.

**Local console.** Run the portable controller and WASM locally. Route events from `external/cli/updates.go` after stale-session checks, plus typed subscriptions for data absent from ACP. Add mount points in `App.buildTree`, command handling in `slash.go` and completion in `slashCatalog`. Schedule work after the first frame. Use `postUI` to commit immutable snapshots. Keep guest calls, network traffic, directory scans and diff computation outside the UI loop and `Render(width)`.

**Web UI.** Run portable code in the server's view host. The SPA receives validated descriptions and returns typed actions. Reuse v4 slots in `external/ui/src/ui/extensions` for placement and implement a React renderer for the additional nodes. A WASM-only ZIP needs no browser module. Each browser tab has a separate view instance. Mutations of shared records use revisions and idempotency keys.

**Remote and attached CLI.** The CLI loads approved local view code. Session data comes from the attached session owner through authenticated adapters. Use server-side tools and domain methods only when installed and approved there. Require matching package identity, digest and declared method for extension-specific calls. Where unavailable, show an explicit reduced mode. Resolve paths on the session owner. Keep screen capture on the machine that owns the chosen display.

**Transport proposal.** Add authenticated view open, input, snapshot and close operations under `/coddy/extensions/{id}/views` and a private stream of view revisions for web clients. Open returns a random view handle, negotiated features, generation, revision and initial snapshot. Bind each handle to the authenticated owner, session, tab, contribution, surface and package digest. Authorize every input, query and reconnect. Use a last-seen revision for resync and expire abandoned handles. Keep private view data off the broadcast extension event bus. Define any new remote session queries separately. Document routes, status codes, limits and stream payloads in OpenAPI and the HTTP guide alongside implementation.

**Lifecycle.** Serialize work per instance. Assign a generation on mount, session switch, reload or digest change. Stamp every asynchronous result with generation and revision. Drop late results, cancel workers and timers, release focus and clear caches on unmount, revocation and exit. On reconnect obtain a fresh snapshot before consuming deltas. Keep an instance's transient state separate from session records and explicit durable storage.

## 4. Authoring and rendering

### Portable JavaScript

Reuse the QuickJS/wazero dependencies from `internal/evalscript`. Its current runner creates a runtime for a single evaluation. Factor out initialization and limits while keeping that tool's semantics. Give each active portable controller one isolated VM per digest, session and client, a serial worker and a shared compilation cache. Reset the execution budget for every callback. Expose a narrow SDK without ambient filesystem, shell, network, terminal or browser access.

An example controller for a declared Context Monitor panel follows. The host generates events and binds the returned view to the panel's placement.

```js
export function activate(coddy) {
  coddy.views.register("monitor", () => {
    const samples = []
    return {
      onEvent(event) {
        if (event.type !== "usage.changed" || !event.data.size) return
        const { used, size } = event.data
        samples.push(Math.round(100 * used / size))
        if (samples.length > 12) samples.shift()
        coddy.views.invalidate()
      },
      render() {
        return coddy.ui.Row([
          coddy.ui.Text("Context"),
          coddy.ui.Sparkline(samples)
        ])
      }
    }
  })
}
```

Give the SDK a view-scoped handle for invalidation and queries. Keep callbacks inside the VM. Serialize only action IDs. Provide `dispose` for cooperative cleanup and enforce host cleanup even if it throws. Test synchronous loops, pending promises, timers and shutdown while a callback is awaiting data.

### Native controls and layout

- Support `left`, `right`, `overlay`, `abovePrompt`, `belowPrompt`, `footer`, `spinner`, `chat.after` and `afterTurn`. Map side placements to Web UI workspace tabs. Anchor `afterTurn` to an immutable turn ID. Keep cards outside model history. Remove an anchor's cards on rewind.
- Start with `Row`, `Column`, `Box`, `Text`, `Badge`, `Button`, `Input`, `Select`, `Progress`, `Sparkline`, `ActionCard` and `VirtualList`. Build `Tree`, `Diff`, `Tabs`, `Table` and `Timeline` over the same primitives. Expose semantic theme roles, accessible names, keyboard equivalents and text fallbacks.
- Let users resize, collapse and switch tabbed panels on either side. Preserve the conversation's minimum width. When space runs out, use the declared overlay or inline fallback and preserve selection and scroll anchor. Restore focus to the previous owner on close. Permission, question and sign-in dialogs always take precedence.
- The host clips to terminal cell widths, handles wide characters and combining marks, owns cursor placement and escapes untrusted control sequences. Web uses measured fonts and CSS pixels. Invalidate on width, scale, theme or content change. Reuse the same rendered slice for an unchanged CLI component and never mutate a returned slice.

### Custom WASM rendering and input

A developer may supply the entire panel, a region within a native panel, or the renderer for a virtual list's visible rows. Support all three without a JS intermediary. A JS controller may delegate a region to a declared WASM handler by ID. Declare additional handlers under `views.renderers` with the same `kind`, `handler`, `uses` and optional `surfaces` restrictions. Reject unknown references, cycles and cross-extension calls.

Reuse the ABI 1 invocation envelope. The host chooses the operation and injects the approved handler, instance and session. These are private operations, separate from the public v4 `api.call` route.

| Operation | Input | Result |
| --- | --- | --- |
| `view.init` | Surface, capabilities, dimensions, preferences | Initial state and optional queries |
| `view.event` | Typed session event, action result or query result and current state | Updated state, invalidation and requested effects |
| `view.render` | State, theme, viewport and revision | Native nodes, custom drawing commands, or a mixture |
| `view.range` | List ID, data revision, range, columns and state | Stable row keys, visible row views or drawing commands, count or cursor |
| `view.input` | Focused action, local pointer coordinates, key, selection or scroll and state | Handled flag, updated state, focus or scroll request, effects and invalidation |
| `view.dispose` | Close reason and last state | Best-effort cleanup acknowledgement |
| `recommendation.test` | Projected read-only facts for one candidate | Visibility decision only |

The current `internal/extensions/guest.go` creates a fresh instance per invocation. Start with **host-owned, opaque per-view state** returned by update operations and supplied on the next call. Cache compiled modules. Keep large files, lists and images behind scoped handles. Rendering and range requests read immutable state. Only the serial update path advances state. Profile before adding persistent WASM instances. Resetting a view must never rely on guest globals.

Example request payload for a FileTree list using the handler `files`. The viewport is half-open and the interval already includes overscan.

```json
{
  "handler": "files",
  "surface": "cli",
  "listId": "paths",
  "revision": 17,
  "viewport": { "unit": "cell", "width": 36, "height": 12 },
  "range": { "start": 80, "end": 96 },
  "state": { "root": "dir-4", "selected": "f81" }
}
```

One returned row can use a custom drawing surface. Coordinates are relative to that row. The host translates and clips them.

```json
{
  "key": "f81",
  "view": {
    "type": "draw",
    "height": 1,
    "label": "Modified manager.go",
    "commands": [
      { "op": "text", "x": 1, "y": 0, "text": "M", "role": "warning" },
      { "op": "text", "x": 4, "y": 0, "text": "manager.go", "role": "accent" }
    ],
    "regions": [
      { "id": "open", "rect": [0, 0, 36, 1], "label": "Open manager.go", "key": "Enter" }
    ]
  }
}
```

- Support clipped text runs, fills, lines, rectangles, theme styles and named hit regions. Negotiate `cell` and `px` units explicitly. Provide text measurement and a portable cell grid in both clients. Add optional pixel drawing for Web UI with a declared fallback. Require accessible labels and focus targets. Reject raw ANSI, HTML, shell fragments, callback code, invalid sizes and out-of-bounds hit regions.
- For the example above, a click or Enter produces `view.input` with `listId=paths`, `rowKey=f81`, `action=open` and `revision=17`. Validate against the last committed region map. Let WASM decide whether to expand, select, preview or request a diff. The host verifies every effect, fetches data asynchronously and returns the result through `view.event`. Redraw only the invalidated region. Never send global keystrokes or another component's input.
- Keep `view.render`, `view.range` and predicates free of side effects. Prefetch data through explicit read queries from init, event or input. Require both the package permission and handler `uses`, plus the host's session policy. Gate writes, prompt submission, tool invocation and capture separately. A draw command cannot approve a permission or trigger an effect.
- Start with a 64 KiB state budget, 256 KiB serialized response, 2,048 nodes or drawing operations per result, depth 24, 128 hit regions, 64 MiB guest memory and a 100 ms warm callback deadline. Measure cold compilation separately. Bound aggregate memory and active workers per client and server. Cancel obsolete work. Retain the last good frame after a transient fault, disable its actions if stale, then suspend the failing view after three consecutive faults. Provide retry and diagnostics. Clear cached data immediately on revocation.

### Virtual lists and trees

1. Allow a native data provider with a WASM row renderer, a JS provider, or a WASM handler controlling both the data window and drawing. The host always owns scrolling, focus, clipping and the maximum requested range. Expose range and scroll events to custom handlers.
2. Start with fixed-height rows and up to four overscan rows per side. Batch visible items into one call per range. Keep a bounded page cache keyed by view, list, data revision, width, theme and range. Coalesce wheel events. Drop stale results after a fast scroll or filter change.
3. Accept either an exact count or paginated cursors with `hasMore`. Preserve the selected key and first visible anchor across refreshes. Flatten only expanded nodes, fetch folders lazily and use stable file IDs or normalized relative paths. For wrapped diffs add measured heights and a prefix index after fixed-height lists pass.
4. Virtualize both the terminal output and browser DOM. Test 100,000 logical items with a 30-row viewport. A single fixed-height request must cover at most 38 rows. Verify bounded guest calls and cache size, keyboard navigation to the last row, fast reverse scrolling, resizing and deletion of the selected item.

## 5. Session data, commands and effects

Expose `coddy.on`, `coddy.commands`, `coddy.session`, `coddy.prompt`, `coddy.storage`, `coddy.backend`, `coddy.workspace`, `coddy.git`, `coddy.changes`, `coddy.agents` and `coddy.usage` as projections of the same host contract available to WASM. Document JS names alongside wire operations in one schema. A method missing on a surface returns a typed unsupported result and is visible in capability discovery.

| Source | Proposed events or queries | Access and delivery |
| --- | --- | --- |
| Session and queue | `session.start/resume/end`, `turn.started/completed/failed/cancelled`, queue snapshot and submit | Filter by active session. Require `sessions.prompt` for user-initiated submissions. |
| Model and usage | `model.requestStarted/firstToken/requestCompleted`, `usage.changed`, `context.compacted`, provider limits | `usage.read`. Include source and estimate flags. Omit unknown cost, TTFT and limits. |
| Tools and permissions | `tool.started/completed/failed/cancelled`, `permission.requested/resolved` | `activity.read` for redacted summaries. Separate grants for arguments and output. Observers have no decision authority. |
| Subagents | `agent.spawned/progress/completed/failed`, snapshot of active and recent children | `agents.read` within the owning session. Keep child rows out of root history. |
| Workspace | `workspace.changed`, `workspace.tree/read/stat/search`, `git.branch/status/diff` | `workspace.read` and existing root and path checks. Bound searches and page results. |
| Edits | `file.editApplied`, `changes.list/get` | `changes.read` for metadata. Also require `workspace.read` for content or patches. |
| Private extension records | Task changes, delivery receipts, backend method results | Owner, approved digest and session checks. Expose only explicitly declared methods and events. |

Use an envelope with `eventId`, increasing per-session `sequence`, `sessionId`, `timestamp`, `type`, `data` and, where applicable, `turnId`, `agentId`, `parentAgentId`, `requestId` and `toolCallId`. Derive IDs at the source. Deduplicate local and mirrored updates. Coalesce progress and usage. Never rely on a best-effort event queue for task answers or replay history. On gaps re-query authoritative records and show an incomplete range if records have expired.

### Edits and replay

The existing `/coddy/sessions/{id}/changes` describes Git differences from HEAD, including manual edits. `internal/agent/extensions.go` receives before and after text but `FileEditEventData` deliberately publishes only metadata. Preserve that boundary.

- Record successful `write`, `edit` and `apply_patch` operations at the commit point when an authorized journal consumer is active. Include editor executors and extension writes once they can supply verified results. Associate each step with the session, turn, agent, call, relative path, order and content digests. Share an edit ID across producers to prevent double counting.
- Keep a bounded private journal on the session owner. Initially retain the active and last completed turn, up to 256 steps and 8 MiB per session, in memory. Report eviction, truncation, binary data and missing preimages. Expire records on rewind past the step, session disposal or grant loss. Never broadcast file bodies. Offer a paged read-only patch by opaque change ID.
- Distinguish a proposed or failed edit from a committed one. Preserve repeated edits to a file in order. External shell or manual changes may refresh FileTree but cannot be attributed to an agent step without evidence. Playback only moves the review cursor.

### Human tasks and delivery

Use backend tools `assign_task`, `list_tasks` and `withdraw_task` with durable records scoped to the extension, project and owning session. Assigning returns immediately. Support do, answer and choose tasks, rejection with a reason, withdrawal, duplicate detection and an optional cap on open tasks. Warn before sending likely secrets. Keep pending tasks through compaction. Offer explicit adoption from a closed session and never redirect an answer away from a live owner.

Have the backend perform an atomic revision check when a client answers. Store an outbox entry with an idempotency key before delivery. Send immediately when idle, otherwise batch at a safe turn boundary or offer Send now through existing queue controls. Mark delivered only on acknowledgement. Recover pending deliveries after reconnect. A user answering a task does not grant tool permissions.

## 6. Recommendations and Capture

### Who decides whether to show a card

Support static rules, an optional JavaScript or WASM **predicate**, and a separate action. A recommendation has an owner that supplies the decision and a target that supplies the action. The two can be different packages.

| Owner | Allowed decision |
| --- | --- |
| Trusted catalog entry for an uninstalled package | Host-evaluated declarative rules or a named built-in host predicate from an allowlist |
| Enabled and approved recommending extension | Its declared JS or WASM predicate, including when its target is absent |
| Disabled, revoked, missing or incompatible predicate provider | Skip the recommendation and report the reason in diagnostics |

Never fetch or execute code from an uninstalled target to decide whether to promote it. The example manifest uses Review Desk as the approved owner and Capture as the target. For a fresh install without Review Desk, Coddy can ship the equivalent static recommendation or built-in predicate in its curated catalog. A catalog may reference a separately approved provider by ID and declared recommendation handler, subject to that provider's explicit export and the operator's policy.

### Evaluation order

1. On a declared event, filter by surface, enabled recommendation sources, user preference, feature availability, dismissal, cooldown and active session. Skip while a sensitive modal owns the screen. Suppress offers for commands that cannot run on this surface even after installation.
2. Evaluate `when` as a conjunction of typed conditions such as event, successful outcome, presence of changes and target availability. No predicate means a matching rule is sufficient. A predicate can veto a match. It cannot override policy, a dismissal or a failed rule.
3. Supply a frozen snapshot with surface, event, turn ID, outcome, aggregate change counts by category, available capture sources and target state. Build it from fields authorized for this owner. Redact unavailable fields. Never include secret values, raw prompts, environment variables or file contents. Compute categories in the host or consume authorized summaries.
4. Invoke `recommendation.test` for WASM or a named JS handler in a fresh restricted context for JS. Expose a pure SDK, no general host imports, timers, storage writes, network, process execution or model calls. Isolate evaluation from the active controller and its mutable globals. Apply an instruction budget, 50 ms warm deadline and 4 KiB result limit. Schedule off the UI thread.
5. Accept only `{ "show": true }` or `{ "show": false }` with an optional bounded diagnostic reason code. On timeout, unknown facts required by the rule, exception, malformed response or changed generation, suppress the card. Do not fall back to showing it. Cache once per owner digest, rule, session, turn, surface and facts revision. Invalidate on relevant state changes.
6. Rank eligible offers by host priority and stable ID. Show at most one per turn per surface. Distinguish dismiss for this turn, snooze, never suggest this offer and disable recommendations. Persist opt-outs per profile, owner, rule and surface. Recheck target, owner, permissions and the anchor at click time.

A JS alternative to the manifest's WASM predicate uses `"predicate": {"kind":"js","handler":"offer-demo","entry":"views/recommend.js"}`. Validate this entry as part of the same ZIP. The pure module may register multiple named decision functions.

```js
export function registerRecommendations(on) {
  on("offer-demo", facts => ({
    show: facts.outcome === "completed" &&
      (facts.changes?.uiFiles ?? 0) > 0 &&
      facts.captureSources.includes("browser") &&
      facts.targetState !== "blocked"
  }))
}
```

The example shows the offer after a UI edit when browser capture is available. Tests must also cover a documentation-only change, an unavailable recorder, an unknown category, an explicitly hidden surface, a false predicate and a stale result after switching sessions.

### Card and action lifecycle

Provide a host-rendered `ActionCard` with icon, title, explanation, primary and secondary actions, close affordance and accessible label. Support `afterTurn`, `chat.after` and `abovePrompt`. A terminal user can focus the card, activate it with Enter and dismiss with Escape. Reflow buttons on narrow screens. Show the owner, target and installation requirement. Keep action text separate from the predicate response.

For the screenshot scenario the title is "Show reviewers what changed" and the primary action is "Record demo". Show copy in the current locale. Use the same card for a locally installed extension with a `run` action. For `installAndRun` resolve a reviewed target and command ID through the trusted catalog. Present package source, digest and requested permissions. Fetch and verify the selected artifact, require approval for that digest, then invoke only the declared command after the user's gesture. A disabled package requires explicit re-enablement. A changed digest requires a new review. Without a trusted distribution source, offer manual ZIP selection and validate its identity before continuing. Cancellation and failed installation leave the session usable.

### Recording is a separate capability

1. Implement terminal replay first using a bounded timeline of redacted frames or semantic updates. Label it as terminal replay. It cannot capture another application.
2. Add a negotiated `coddy.capture` provider interface with `sources`, `start`, `stop`, `cancel`, `preview`, `save` and `discard`. Use a browser picker for a browser-owned recording and a local OS adapter or explicitly approved recorder for desktop capture. Show only supported sources. A remote server cannot choose a local window. Keep audio off by default.
3. Require a fresh user action and source consent. Show a host-owned recording indicator and stop control, suspend sensitive prompts where possible and warn that real screen recordings can contain private material. Limit time, disk use and retention. Keep binary data out of JSON and use short-lived owner-scoped handles. Clean up after cancellation, crash or expiry.
4. Preview on the recording device. Offer save, discard or a separate publication flow that names the destination and requires confirmation. Granting capture does not authorize an upload. Test the complete path with a fake recorder and fake publisher before adding platform adapters.

## 7. Implementation sequence and acceptance gates

Each row is a reviewable milestone. Ship behind negotiated features until the corresponding gates pass. Keep the public API ceiling at 4 until the v5 validator, activation checks and minimum host are ready together.

| Step | Work and ownership | Exit test |
| --- | --- | --- |
| 1. Manifest and preferences | Add v5 fixtures, schema, compatibility matrix, approval checks, surface resolution and preference storage in `internal/extensions`. | Mixed, JS-only and WASM-only ZIPs validate. V1-v4 fixtures still load. Future APIs and cross-surface escalation fail before execution. |
| 2. Host and CLI | Build the portable host, QuickJS bridge, activation and cancellation, local commands, diagnostics, inline slots and Context Monitor. | The first frame never waits for compilation. Usage updates redraw one widget. Two sessions do not share counters. A looping callback stops. |
| 3. Web and layout | Add the authenticated transport, web adapter, both sets of visibility controls, side panels, overlay fallback, focus and forms. | With both clients open, hide a single panel on Web UI and keep it active on CLI. Reset, restart, resize and switch sessions. Verify no hidden subscriptions. |
| 4. WASM and virtualization | Add private ABI operations, drawing validation, hit testing, range requests, virtual lists, trees and an SDK test harness. | A WASM-only package draws, scrolls and handles keyboard and pointer input on both surfaces. A second fixture embeds a WASM region in a JS panel. |
| 5. Human in the Loop | Connect tools, private events, durable records, forms, outbox and the existing queue. | Assign while working, withdraw, reply while busy, race two clients, reconnect and verify one delivery to the correct session. |
| 6. Replay Theater | Add the edit journal, diff renderer, playback controls and `/replay`. | Edit a file twice, fail a third edit and change it manually. Show the two successful steps in order. Navigating cannot change disk contents. |
| 7. FileTree | Expose workspace and Git adapters, follow/pin, search, preview, active file highlighting and `/filetree`. | Browse a paged tree locally and remotely, follow a workspace change and inspect a diff. Test restricted paths and stale reads. Optional guards go through v4 policy hooks. |
| 8. Flightdeck | Add correlated model, permission and child-agent events, compact status, detail cards, time axis and `/flightdeck`. | Run parallel children and a denied tool, reconnect and compare totals against source events. Missing cost remains unknown. Observing cannot delay a decision. |
| 9. Recommendations | Implement rules, JS and WASM predicates, opt-outs, cards, trusted target resolution and a fake Capture target. | Show the offer on eligible surfaces only. Verify a missing target executes no code before approval. Cover deny, timeout, dismissal, changed digest and cancelled install. |
| 10. Capture | Deliver terminal replay, then one real browser provider, local preview, save and separately authorized publication. | Start, stop, preview, discard and retry. A failed or cancelled flow uploads nothing. Document device support before adding desktop providers. |
| 11. Distribution | Publish SDK types, fixtures, example ZIP build recipes, operator and author guides, and migration notes. | Build all examples from public SDK declarations in a clean checkout. Each works without private host patches. |

### Operator and developer workflow

- Add `coddy extensions list/install/enable/disable/remove/validate` and interactive `/extensions` with surface switches, reload, errors and resource usage. Separate install from enable. Keep the existing server installation route. Document command changes in usage, completions and the man page.
- Provide an explicit development directory mode with opt-in reload. Never autoload a checkout's code. In normal mode an asset change invalidates approval. Include an emergency start option that suppresses portable views while leaving unrelated services under their own policy.
- Provide a local fixture runner with deterministic clocks, fake services, recorded event sequences, viewport sizes, theme changes and action injection. Publish the view schema, JS types, ABI fixtures and minimal examples for a native widget, a WASM list and a pure recommendation predicate.
- Keep a conformance suite for [Human in the Loop](https://github.com/tzafrir/human-in-the-loop), [Replay Theater](https://github.com/anthropics/claude-code-playground/tree/main/claude-code/mods/replay-theater), [FileTree](https://github.com/data-goblin/claude-code-filetree), [Flightdeck](https://github.com/scasella/claude-flightdeck) and the Capture card described above. Use the [Claude Code mod interface](https://code.claude.com/docs/en/plugins/mods/interface) as a reference for interaction patterns.

### Verification before release

- **Contract and permissions.** Table-test all surface combinations, missing features, hidden controllers, malformed ZIPs, unsupported versions, stale handles and revocation during a query. Fuzz view trees, hit maps, ranges, handler results and predicates. Verify empty grants deny access even when the same package has privileged backend tools.
- **Rendering.** Use real PTY output at 80, 120 and 180 columns, including wide glyphs, focus return, an unchanged frame followed by a changed one and zero-child transitions. Verify light and dark Web UI, mobile layout, accessibility, browser tab isolation and reconnect. Capture examples on real surfaces for the feature guides.
- **Performance.** Measure startup with zero, one and several enabled mods, cold and cached compilation, first usable frame, input-to-paint latency, guest work per scroll, memory after repeated mounts and revocation. A previous local QuickJS probe timed 1,000 small events including JSON decoding at about 44-48 ms. It excluded terminal rendering, browser transport and real workloads. Establish separate budgets from representative traces before freezing defaults.
- **Regression.** Run `go test ./internal/extensions ./internal/evalscript ./internal/extensionviews` after the new package exists, `go test -tags=cli ./external/cli/...`, HTTP and remote integration tests, `make ui-test`, `make ui-typecheck`, `make test` and `make test-race`. Run `make test-cache` for queued answers and prompt changes. Check lean, CLI-only, HTTP-only and shipped builds.
- **Documentation and rollback.** Update both language guides, the SDK reference, architecture diagram and example index. Check generated docs and OpenAPI. Roll back by disabling the affected feature, cancelling live handles and retaining existing v1-v4 approvals. An older host must report an unsupported v5 package without executing it or silently downgrading its manifest.
