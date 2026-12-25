# Portable extensions for Coddy API v5

These seven packages target the interactive console and Web UI. Each folder contains one manifest and its sources. Use the repository's Go toolchain and Python 3 from the repository root.

```sh
python examples/extensions-v5/build.py
coddy extensions validate build/extensions-v5/filetree.zip
coddy extensions install build/extensions-v5/filetree.zip
coddy extensions list
```

Review the package and its permissions. Installation leaves it disabled. Enable the exact installed archive by replacing SHA256 below with the digest printed by `list`. You can also install individual ZIPs under **Settings → Extensions**.

```sh
coddy extensions enable filetree SHA256
coddy extensions view filetree main web off
coddy extensions view filetree main cli on
coddy extensions view filetree main web reset
coddy extensions disable filetree
coddy extensions remove filetree
```

In a running console use `/extensions`, `/extensions filetree/main web off` or `/extensions reload`. Use `/filetree` to focus, Tab or arrows to move, Enter to activate, Page Up or Page Down to scroll, Esc to return to the editor and `/filetree close` to hide the panel temporarily. Use `/filetree:filetree` if a command name collides. Wide terminals dock one active sidebar. Narrow terminals place the active sidebar above the prompt. Noninteractive runs do not mount panels.

| Package | Try it |
| --- | --- |
| [Context Monitor](context-monitor/main.js) | Run `/context` and send a prompt. Usage events update a short history of window utilization. |
| [FileTree](filetree/main.go) | Run `/filetree` and select a folder or file. The WASM renderer draws the visible rows, receives actions and requests a read-only text preview. Use Refresh after external changes. Enumeration considers the first 1,000 entries and skips hidden names and symlinks. Previews read at most 4 KiB. |
| [My Tasks](human-tasks/main.go) | Enable before starting an agent. Ask it to call `human_tasks_assign` with a title. Open `/my-tasks` and answer in the form. Review the draft and send it through the ordinary composer. The agent can list or withdraw open tasks by title. Storage is per session and holds up to five titles. |
| [Replay Theater](replay-theater/main.js) | Run `/replay` before a turn that uses the editor twice. Previous and Next browse successive applied changes. This is a bounded in-memory preview of the last completed turn. Shell edits and manual edits are outside the editor feed. |
| [Flightdeck](flightdeck/main.js) | Run `/flightdeck`. Observe tool counts, pending checks, subagents, window usage and recent events. Remote terminals receive a smaller set of turn, usage and tool updates. |
| [Demo suggestion](demo-suggestion/predicate.js) | Enable before installing Capture. After a successful UI edit, select the local Capture ZIP from the card. Check the ID, permissions and digest, approve it and click Record demo. The browser asks which source to share. |
| [Capture](capture/predicate.js) | In a browser with screen sharing, let the agent edit a UI file such as a .tsx or .css file. After the turn, click Record demo and choose a source. Stop, preview, then download or discard before leaving the view. No microphone or publication. Recording stops at two minutes or about 100 MiB. Screen contents may include private data. |

## Authoring

See [sdk.d.ts](sdk.d.ts) for portable UI constructors, payloads, callbacks and predicate results.

Set `api` to 5. Declare `views.surfaces` as `["cli","web"]` or a subset. A panel or recommendation can narrow that set. To start CLI-only while allowing Web UI, set `"default_surfaces":["cli"]` on the contribution. Saved settings override defaults within the allowed set. Preferences are shared only by clients using the same Coddy home. Hiding a panel leaves separately approved tools enabled.

Declare `views.render` for panels, `views.commands` for shortcuts and `views.recommend` for cards. Data access must appear in both package permissions and the renderer’s `uses`. Subscribe to events in `panel.events`. For example, `usage.changed` needs `usage.read`. See the [context manifest](context-monitor/manifest.json) and [flightdeck manifest](flightdeck/manifest.json).

Portable JavaScript runs synchronously in a separate QuickJS instance for each mounted panel. Export `activate({ui,views})` and register a factory by handler name. The controller provides `render(payload)` and optionally `init(payload)`, `onEvent(event)`, `onInput(input,payload)` and `range(payload)`. The host refreshes after inputs, events, viewport or storage changes. By default an input calls only the renderer. To also offer the response in the chat draft, request `views.draft` in both permissions and uses and pass `{draft:true}` as the third argument of `ui.Input`. Keep legacy browser code in `ui.entry` and portable modules in `views.entry`.

WASM uses the existing wazero ABI 1. The host sends `view.init`, `view.event`, `view.input`, `view.render` and `view.range`. A callback can return JSON `state` from init, event or input for later calls. Render returns `{view}`. Range returns `{rows}` for the half-open interval `[range.start, range.end)`. Each row needs a unique string key. One virtual list per panel is supported. Input is bound to the displayed frame revision, action ID and optional row key.

- Use `ui.Wasm("files")` for a nested region or `ui.VirtualList("tree",count,"files")` for custom rows. Declare `{"kind":"wasm","handler":"files","uses":["workspace.read"]}` in `views.renderers`. The parent must also request any shared data. See `TestCompiledExamplesEmbedded` in [the integration tests](../../internal/extensionviews/host_test.go).
- A `draw` node has a label, height in cells, text commands with x/y coordinates, and labelled hit regions with an id and `rect:[x,y,width,height]`. Web clicks include cell coordinates. The console uses focus and Enter. Raw terminal escapes and arbitrary HTML are rejected or rendered as text.
- A [recommendation](capture/manifest.json) can have a separate JS or WASM predicate. Export `registerRecommendations(on)` or handle `recommendation.test`. Return `{show:boolean,reason?:string}`. Only projected facts are supplied. Errors and malformed decisions suppress the card. Actions can focus a visible panel or start the host's browser Capture flow after consent. For a missing target, Web UI can ask for its ZIP and approval using `installAndRun`. The console uses manual installation. Cooldowns last for the current host.

## Verification

Build the examples first. In PowerShell run the following to include the actual WASM archives.

```powershell
$env:CODDY_TEST_V5_ZIPS = "1"
go test -count=1 ./internal/extensionviews ./internal/extensions
go test -tags "cli http" ./external/cli ./external/httpserver -run TestPortable
```

The [design plan](../../docs/plans/extensions-v5.md) also describes future work, including durable answer delivery, full remote workspace access, richer replay, automatic catalog installation, native recording adapters and publishing.
