# Extensions

The web UI can load operator-installed JavaScript extensions. Open **Settings → Extensions** at any time to install a ZIP and switch extensions on or off; the **Extensions** entry appears in the navigation menu (under **More** on a narrow screen) only once at least one extension is enabled.

An extension can add pages, panels and menu actions, process incoming turn data, observe lifecycle events and every stream frame, render tool calls and transcript rows, decorate permission prompts, paint with and override the app's theme colours, translate its own strings, add fields and sections to Settings and narrow the session list. The browser UI is available in all API versions. API v2 also runs WASM backends with agent tools, modes, commands, mentions and host capabilities. Native executables and marketplaces from the [extension issue](https://github.com/coddy-project/coddy-agent/issues/347) and [expanded specification](https://gist.github.com/hijera/95b016e1721608e8c3974fe3b80e29dc) are not implemented.

Start with [Your first JavaScript extension](../tutorials/first-extension.md) for a short walkthrough, or use the [example index](https://github.com/coddy-project/coddy-extentions/blob/main/README.md).

## Portable views in API v5

A package can provide a single view for the interactive console and Web UI. Use `views.surfaces` to allow `["web","cli"]` or one of them. A panel or recommendation can narrow that set and use `default_surfaces` to start on just one client. Operators can override the default per contribution in Settings or with `/extensions filetree/main web off`. Use `reset` to restore the manifest default. Coddy saves visibility preferences for the installed extension, not for individual chats.

In the web UI, `left` and `right` go to the corresponding workspace docks; `chat.after` and `afterTurn` go after the chat; `belowPrompt` and `footer` go to the workspace footer. `abovePrompt`, `spinner` and `overlay` currently render inline before the composer. In the console, `left` and `right` use a side dock at 100 columns or wider and render above the prompt on narrower terminals; `footer` and `belowPrompt` render below it, and other placements render above it unless the panel declares `overlay` with a command. The narrow console ignores the `overlay` fallback.

![FileTree panel on the left of the desktop workspace](../assets/extensions/filetree-panel-dark-1280.png)

*FileTree on the left of the desktop workspace.*

![FileTree panel above the composer on a narrow screen](../assets/extensions/filetree-panel-dark-390.png)

*FileTree above the composer on a narrow screen.*

In the console, run `/filetree` to focus the panel. Select a file with Tab or the arrow keys and press Enter to preview it. Esc returns focus to the prompt without closing the preview. Use `/filetree close` to hide the panel.

![FileTree previews README.md beside the output of the extensions command](../assets/extensions/filetree-console-dark-1280.png)

*After `/extensions filetree/main web off`, FileTree stays open in the console.*

Run `coddy extensions validate ZIP` and `coddy extensions install ZIP`, review the digest and permissions, then use `coddy extensions enable ID SHA256`. In the console type `/extensions` to inspect visibility. The [seven example packages and API reference](https://github.com/coddy-project/coddy-extentions/blob/e883abdcb1cf2fe1dbd0b04327ff9d10114d8e23/api-v5/README.md) cover JavaScript controllers, WASM drawing and virtual rows, interactive tasks, edit history and card predicates.

When the console connects to a local `coddy serve`, the service runs its panels so they receive edits from the same session. With `--remote`, the console only receives turn, tool and usage updates. If a folder moves, refresh its parent. After a panel error, focus the panel and press Enter to retry or use Retry in the Web UI.

In the console, Page Up and Page Down account for the height of each list item. After `/resume`, forms from the previous session close. A drawing region shortcut (`regions[].key`) takes a single Unicode code point, such as `я`. A panel with `workspace.read` receives the file list on its first render even when it subscribes to `file.editApplied`.

Use `/extensions focus filetree/main` to focus a panel by ID even if it has no command of its own. If the panel's storage changes, a new revision of the same frame arrives, or the local service disconnects during input, review the unconfirmed text and copy it before closing the recovery form. Coddy does not bind that text to a different task and adds a reply to the draft only after the host accepts it. Changing browser settings unrelated to authentication does not invalidate the panel token.

Workspace directory listing reads at most 1,000 entries before filtering dot names and symbolic links. File previews skip dot names and symbolic links and read at most 4,096 bytes.

For panels that accumulate events, subscribe to `history.gap`. On a gap, discard stale counters and mark the history incomplete. The host checks recommendations only for turns it observed from start to finish without gaps.

The host gives the entire guest refresh, including event processing, two seconds; a refresh mounting a new panel gets 30 seconds. QuickJS batches subscribed events in groups of up to 32 while preserving their order.

For concurrent updates, send `versioned: true` with `kv.get`. Pass the returned `version` as `if_match` in `kv.put`. If another writer has changed the value, the host returns `{"ok":false,"conflict":true}` and leaves the stored value intact. Read it again before retrying.

### Console layouts

Use `/extensions` to find the ID of an enabled panel. Only the operator can replace the chat or editor. One panel at a time can take over these areas or open a window. The header, footer, permission requests and questions stay under Coddy's control.

Try the Scratchpad example from the repository root. Replace `SHA256` with the digest printed by `install` after checking the permissions.

```sh
python3 -m zipfile -c scratchpad.zip examples/cli/extension-layout/manifest.json examples/cli/extension-layout/main.js
coddy extensions validate scratchpad.zip
coddy extensions install scratchpad.zip
coddy extensions enable scratchpad SHA256
```

Run `/extensions full scratchpad/notes` to replace both the transcript and the prompt. With an `input` selected, Enter sends the field to the panel, not to the model or shell. Tab and Shift+Tab move between controls when the field is empty. Scratchpad keeps the last six notes in memory until the controller unloads.

![Scratchpad with two notes and a third in the input field](../assets/extensions/scratchpad-full-dark-1280.png)

*The panel has its own field. Coddy keeps the original draft separate.*

Use `/extensions editor scratchpad/notes` to keep the transcript visible. To replace only the transcript, try `/extensions chat filetree/main` with FileTree enabled. F6 switches focus between that panel and the native prompt.

![Scratchpad editor below the output of a local command](../assets/extensions/scratchpad-editor-dark-1280.png)

*The command output stays visible while you edit a note.*

`/scratchpad` opens a centered window because the manifest sets `placement` to `overlay` and declares a command. Use `/extensions popup scratchpad/notes 31 7 62 10` to choose the column, row, width and height in terminal cells. Coordinates start at zero. Omit all four numbers to center the window. The minimum size is 12 columns by 5 rows. Coddy fits the window to the terminal on resize.

![Undo selected in the Scratchpad window over the transcript](../assets/extensions/scratchpad-popup-dark-1280.png)

*Clicking Undo removed the last note.*

`/extensions mouse on` enables left clicks on buttons, fields and drawing regions. The wheel pages through virtual lists. This requires a terminal with SGR mouse reporting. Mouse input is off by default. These layouts and mouse mode use the alternate screen.

When the panel has focus, press Esc to leave the layout. Ctrl+G restores the native layout and turns off mouse reporting. If the panel field still contains text, Coddy opens a recovery dialog so you can copy it. The original draft stays in the chat input. Switching sessions, disabling the panel or replacing its package ends the takeover.

## Install and enable

![Extensions settings with an installed package](../assets/extensions/extensions-settings-dark-1280.png)

*Extensions settings with the Hello package enabled.*

![Extensions settings on the light theme](../assets/extensions/extensions-settings-light-1280.png)

*The same settings on the light theme.*

1. Choose **Install ZIP** in **Settings → Extensions**. Installation checks the archive and stores it under `<home>/extensions/`. It leaves the extension disabled and executes no code.
2. Check the name, version and SHA-256. Read the source before enabling a package from someone else.
3. Choose **Enable**, then **Accept risk and enable**. The approval names the exact installed package digest. The page reloads and loads the extension.
4. Open the **Extensions** menu to use its pages and actions. **Manage extensions…** returns to the settings section.

**Enable extensions at your own risk.** Their JavaScript executes in the web app's origin, with access to chats, browser credentials and server APIs. It is not sandboxed. The warning describes the authority the code actually has; it does not turn the SDK into a permission boundary.

![Extension activation warning](../assets/extensions/extensions-approval-dark-1280.png)

*Enabling a package requires accepting the risk of running its code.*

Disabling or removing an extension reloads this page to unload executed code. Other open browsers check the list every 15 seconds and when focused; they reload after detecting revocation. Browser throttling can delay that check. Reload every affected browser yourself to revoke access immediately. A remote-environment switch also reloads the page once any extension code has been evaluated.

The packages and switches belong to the server, including when accessed through a remote environment or swarm relay. Assets use the same authenticated API as the rest of the application. JavaScript loading requires HTTPS or localhost, where the browser can verify SHA-256 with Web Crypto.

## Package format

A package is one ZIP, up to 32 MiB compressed, 64 MiB expanded and 128 entries. Put `manifest.json` at the root:

```json
{
  "api": 1,
  "id": "hello",
  "name": "Hello extension",
  "version": "1.0.0",
  "description": "A counter page",
  "ui": { "entry": "main.js", "styles": ["style.css"] }
}
```

The id uses lowercase ASCII letters, digits and hyphens, starts with a letter and has at most 32 characters. File names use ASCII letters, digits, underscores, hyphens, dots and `/` separators. Absolute paths, parent traversal, links and duplicate names ignoring case are refused. Archives are read in memory and never extracted into the workspace.

`ui.entry` names one prebuilt ES module exporting `activate(coddy)`. Bundle dependencies into that file: relative imports have no base inside its blob URL. HTML and CSS may be embedded as strings in the module, or shipped as files in the ZIP. `ui.styles` lists CSS files loaded with the extension; use an extension-specific class prefix to avoid changing unrelated UI.

Before the first app render, the browser fetches the enabled packages' `ui.styles` and the legacy engine's `ui.compat_styles` and installs them. Activation adopts the same nodes later, so nothing flashes or loads twice. This gate waits for CSS only, never for JavaScript evaluation or `activate()`; a stalled or broken asset gives up after five seconds and is reported on the extension card instead of holding the app off the screen.

The optional `permissions` array accepts up to 32 scopes. Coddy rejects packages that declare unknown scopes. API v5 adds `views.render`, `views.commands`, `views.draft`, `views.recommend`, `usage.read`, `changes.read`, `activity.read` and `agents.read` for panels and recommendations. Declare each renderer scope in both `permissions` and the renderer's `uses`. Browser code runs only after you enable the package. Host calls from a backend also check the calling tool's `uses`.

| Area | Other supported scopes |
| --- | --- |
| Browser and IDE | `ui.page`, `ui.alter`, `ide.actions` |
| Sessions | `sessions.read`, `sessions.assets.write`, `sessions.title`, `sessions.prompt`, `sessions.append`, `sessions.stop` |
| Workspace and processes | `workspace.switch`, `workspace.read`, `workspace.write`, `process.exec` |
| Storage and configuration | `kv`, `config.read`, `config.write`, `blobs` |
| Channels | `channels.listen`, `channels.serve`, `channels.deliver`, `channels.commands`, `messages.transform` |
| Events and automation | `events.publish`, `events.read`, `events.content.read`, `hooks.run`, `schedules.run` |
| Questions and permissions | `questions.ask`, `questions.answer`, `permissions.answer`, `permissions.decide` |
| Tools and context | `tools.execute`, `tools.call`, `context.submit`, `context.manage`, `llm.complete` |
| Network and API | `net.fetch`, `api.publish`, `crypto.hmac` |

`required_features` names the API capabilities the package needs, such as `composer.controls`, `stream.text`, `providers.upsert` or `theme.color`. `engines.coddy` holds space-separated semver comparisons, for example `>=1.4.23 <2.0.0`. Coddy checks both before it reads or imports the module. A missing feature or an incompatible host leaves an actionable error in Settings and runs no package code.

`coddy.host.info()` returns `{sdk_version, coddy_version, features}` so an extension can make its own capability decision. The public TypeScript declarations live in `external/ui/src/ui/extensions/sdk.d.ts`; the manifest schema is [`manifest.schema.json`](https://github.com/coddy-project/coddy-extentions/blob/main/manifest.schema.json).

The optional `ui.compat_styles` lists CSS files of the ZIP that load only on a legacy engine, layered over the ordinary styles. A modern engine never applies them; both are covered under the engine tier below.

The optional top-level `themes` array adds appearance themes without JavaScript registrations:

```json
{
  "themes": [
    {
      "id": "ocean",
      "name": "Ocean",
      "mode": "dark",
      "styles": ["ocean.css"],
      "swatch": { "bg": "#082f49", "accent": "#38bdf8", "text": "#e0f2fe" }
    }
  ]
}
```

A theme id is lowercase and becomes `ext:<extension id>/<theme id>` in the theme cookie and `data-theme`. `name` or `title` labels the swatch (the id is the fallback), `mode` is `dark` (the default) or `light`, and `styles` lists package CSS files to apply while the theme is selected. `swatch` is optional; the registry derives one from the mode. The selected theme's CSS loads before the first app render; other themes load when picked. A removed package, a duplicate or malformed theme, or a failed selected asset returns the app to the built-in Coddy System theme (`coddy-system`) and rewrites the cookie. The browser parses and validates this field from the package's `manifest.json`; install-time Go validation is not part of this phase.

An existing id cannot be overwritten. Remove the old package, install the new ZIP and approve its new digest. There is no automatic update or rollback in this version.

## JavaScript API

![A page opened by the Hello extension](../assets/extensions/extensions-page-dark-1280.png)

*An extension-owned page with HTML, CSS, a JavaScript counter and the theme swatches.*

```js
export function activate(coddy) {
  const page = coddy.ui.registerPage({
    id: "hello",
    title: "Hello",
    mount(element, api) {
      element.textContent = "Hello from an extension";
      return () => element.replaceChildren();
    }
  });
  const action = coddy.ui.registerMenuItem({
    id: "open",
    title: "Open Hello",
    onSelect: () => coddy.ui.openPage("hello")
  });
  action.update({ title: "Show Hello" });
  return () => { action.remove(); page.remove(); };
}
```

| API | Behavior |
| --- | --- |
| `coddy.api`, `coddy.id` | SDK version `1` and the owning extension id. |
| `coddy.signal` | Aborted when the extension's lifetime ends. Pass it to listeners and requests. |
| `coddy.host` | The reserved host channel: `host.api` is `1`, `await host.info()` returns `{sdk_version, coddy_version, features}`, `await host.capabilities()` names honoured manifest permissions, `await host.fireEvent({type, data})` publishes `extension_event` plus `ext.<id>.<type>` locally, and `await host.request({type, data, timeoutMs})` resolves with the answer or `null`. Event types match `^[a-z][a-z0-9-]{0,63}$`; `data` is one JSON value. |
| `coddy.assets.text(path)` | Fetch a UTF-8 asset from the exact enabled package through the authenticated API. |
| `coddy.net.fetch(url, options?)` | Send an HTTP(S) request from the Coddy server and receive a buffered `Response`. |
| `coddy.net.browserFetch(input, init?)`, `coddy.net.webSocket(url, protocols?, options?)` | Talk directly from the browser: a native streaming `Response`, or a WebSocket that closes with the extension. Browser CORS, cookie and WebSocket-header rules apply. |
| `coddy.events.on(type, listener)` | Observe `tabChanged`, `stepEnded`, `turnEnded`, `surfaceChanged`, `overlaysChanged`, `focusChanged`, `beforeUnload` or `configReloaded`, and `ext.<id>.<type>` events of other extensions. Returns a `remove()` handle. |
| `coddy.theme.get()` | The active theme: its id, `light`/`dark` mode and the resolved colours an extension paints with. A frozen snapshot. |
| `coddy.theme.onChange(listener)` | Observe every theme switch; the listener gets the new frozen snapshot. Returns a `remove()` handle. |
| `coddy.theme.getEffects()`, `coddy.theme.onEffectsChange(listener)` | Reduced motion and the engine tier. The listener hears changes only; its first read is the baseline. |
| `coddy.theme.tokens()`, `coddy.theme.tokenContractVersion` | Every token of the versioned host contract - name to computed value, empty values included. Contract version `1` pins the shape; styles an extension injects cannot add keys. |
| `coddy.theme.parseColor(value)`, `coddy.theme.formatColor(hsl)` | Parse hex, rgb(a), hsl(a), `color(srgb)`, `oklch` and computed browser colours into HSL, then format a transform for `override()`. |
| `coddy.theme.override(colors)` | Override theme tokens with CSS values until the handle removes them - the eight colour names, or any contract `--token` of `tokens()`. Unknown tokens are refused. Returns an `update`/`remove` handle. |
| `coddy.ui.registerToolRenderer({id, server?, tool?, mount})` | Replace the presentation of matching MCP and built-in tool calls; original details remain available. |
| `coddy.ui.registerMessageRenderer({id, match, mount})` | Draw transcript rows: matched host item types and `ext_frame` rows of frames the host has no row for. |
| `coddy.ui.registerPermissionPreview({id, tool?, mount})` | Add a view under the host's own preview on a permission card. The prompt stays the host's. |
| `coddy.settings.registerField(field)` | Add a scalar or component field to a Settings section - the host's or this extension's own. Returns an update/remove handle. |
| `coddy.settings.registerSection({id, title, weight?, mount?})` | Add a Settings section of this extension's own. Fields of the same extension may name it in `section`. |
| `coddy.settings.registerBlock({id, section, title, description?, match?, mount})` | Adds a declarative hand-drawn block to a host or extension section. `match(context)` may restrict it to one opened row; `mount(element, api, context)` receives the same frozen row metadata, with secret fields stripped. |
| `coddy.settings.renameRow(section, id, label)` | Retitles exactly one row without moving it or affecting any other row. |
| `coddy.experimental.settings.alterSections(fn)`, `alterRows(fn)` | Experimental whole-list transforms for section tabs and schema rows. They require `ui.alter`; built-in examples use targeted operations instead. |
| `coddy.settings.get(id)`, `coddy.settings.set(id, value)` | Read or save an extension-owned configuration value. Both are asynchronous; `set(id, null)` removes the stored value. |
| `coddy.ui.registerPage({id, title, mount})` | Add a page to the Extensions menu. `mount(element, api)` may return a cleanup function. |
| `coddy.ui.registerMenuItem({id, title, onSelect})` | Add a menu action. |
| `coddy.ui.registerPanel({id, title, placement, mount})`, `coddy.ui.openPanel(id)` | Add a surface of this extension's own - `"slide-over"`, `"full"` or `"drawer"` - and open it. One panel is open at a time. |
| `coddy.ui.anchor(name)`, `coddy.ui.onAnchor(name, fn)` | A named box of the host surface, or `null` while its surface is closed. `onAnchor` reports attach and detach and returns a `remove()` handle. |
| `coddy.ui.registerSessionFilter({id, title, filter?, mount?})` | Narrow the session list and draw a chip beside the host's filter controls. |
| `coddy.ui.engine()` | The engine tier of the shell: a frozen `{tier, chromiumMajor}`. |
| `coddy.ui.addCompatStyles(css)` | Layer a stylesheet over the host's, on a legacy engine only. Returns a `remove()` handle. |
| `handle.update(patch)`, `handle.remove()` | Update a registered page, action, panel or contribution, or remove it. Ids stay fixed and are namespaced by extension. A patch is validated like the registration and throws on a blank title or a missing callback. |
| `coddy.ui.openPage(id)` | Open a page owned by this extension in a dialog. |
| `coddy.stream.transformText({id, transform})` | Transform only assistant text deltas of supported chat protocols. Other frames pass through unchanged. |
| `coddy.stream.registerIncoming({id, transform})` | Raw transport middleware for extensions that explicitly need it. Process incoming turn payloads before the browser applies them. Returns a `remove()` handle. |
| `coddy.stream.onFrame({id, listener})` | Observe every frame of the live turn stream, including kinds the host does not parse. Read-only. Returns a `remove()` handle. |
| `coddy.i18n.locale()`, `coddy.i18n.t(key, vars?)` | The active host locale, and a lookup of this extension's own strings under `ext.<id>.`. |
| `coddy.i18n.registerMessages(locale, dict)`, `coddy.i18n.onChange(fn)` | Register one locale's strings and observe host locale changes. Both return a `remove()` handle. |
| `coddy.config.get(path?)` | The whole configuration document, or one dot path of it (`providers.0.name`). |
| `coddy.config.set(path, value)` | Writes one dot path - an object key, an array index, or `+` to append to an array - through the settings save transaction: a minimal write over the file as it is, comments preserved, the result installed. Requires the `config.write` scope. |
| `coddy.sessions.current()` | The session the address is on now, or null on the start screen. |
| `coddy.sessions.list(query?)`, `coddy.sessions.state(sessionId)` | The History listing: one page of session rows, or one row - title, folders, flags, pending prompts - for badges and buttons. |
| `coddy.sessions.messages(sessionId, {limit, before})`, `coddy.sessions.toolCalls(sessionId, {limit, before})` | One page of the transcript or of its tool calls, newest first. |
| `coddy.sessions.send({sessionId, text, files?, model?, reasoning?})` | Sends a prompt into the session; slash commands and @-mentions resolve on the server, `model` and `reasoning` set the session's choice. Resolves `{accepted, status, error}` - a turn already running answers `accepted: false`. Declares `sessions.prompt`. |
| `coddy.sessions.stop(sessionId)`, `coddy.sessions.rewind(sessionId)` | Stops the running turn; rewinds the session to before its last user prompt. |
| `coddy.sessions.onMessage(sessionId, listener)` | The live turn, decoded into `{type: "text", delta}`, `{type: "tool"}`, `{type: "tool_update"}`, `{type: "done"}` and `{type: "error"}`. Read-only - the turn stays the host's. |
| `coddy.composer.getText()`, `setText(text)`, `insertText(text)`, `attachFiles(files)` | The composer's draft and attachments: read and write the draft, insert around the caret, push files into the attachment row. |
| `coddy.composer.getMode()`, `setMode(mode)`, `getModel()`, `setModel(id)`, `getReasoning()`, `setReasoning(level)`, `getPermissionMode()` | The composer's picks - the mode (`agent`/`plan`/`ask`), the model, the reasoning level and the permission mode - read and set. |
| `coddy.composer.onDraftChange(fn)`, `onPaste(fn)`, `onDrop(fn)` | Draft changes; a paste or drop listener that returns `true` takes the event before the host's own attachment and mention handling. |
| `coddy.ui.registerComposerControl({id, placement, after?, before?, title?, order?, visible?, mount})` | Mounts a control into the composer. `after: "host/model"` or `before` targets one stable key; every unknown control keeps the host's own order. Returns an `update`/`remove` handle. |
| `coddy.ui.resetComposerControls()` | An explicit full takeover: hides host and other extensions' controls until the handle is removed. Requires `ui.alter`. |
| `coddy.experimental.ui.alterControls(fn)` | Experimental whole-list retitle, reorder, hide and drop. Built-in examples use targeted placement instead. |
| `coddy.nav.currentRoute()`, `openSession(id)`, `openScreen(screen)` | Where the app is, and where an extension may take it: a conversation, or the `home`, `history`, `settings` and `scheduler` screens the rail opens. |
| `coddy.chat.status()`, `onStatusChange(fn)` | What the chat is doing - the session, whether a turn runs, parsed `activity` and generation `progress` (start, output tokens, estimate flag, tokens per second), token usage, a pending permission or question - what a status line and badges draw from. |
| `coddy.models.list()` | The server's model catalog - the same rows Settings and the composer pickers fill themselves from - as frozen entries with `id` and what `/v1/models` reports beside it. |
| `coddy.providers.list()`, `coddy.providers.models(name)` | The configured provider catalog without credentials, and the models a saved provider advertises through its server-side credentials. Frozen rows; an upstream listing failure rejects. |
| `coddy.providers.upsert(provider)` | Creates or updates a provider by `name` and models by `model`, preserving omitted fields and installing both in one transaction. No numeric array indices. |
| `coddy.ui.openModal({id, title, mount})` | One modal at a time over the chat; Escape and the handle close it. |
| `coddy.ui.openOverlay({id, mount, position?})` | A free-floating box the app never dims - a pet, a toast; several may be open. |
| `coddy.ui.takeOverShell({id, mount})` | Takes the window: the host draws nothing of its own until `release()` or the extension goes away. |
| `coddy.tasks.list(sessionId)`, `get(sessionId, taskId)`, `stop(sessionId, taskId)`, `clearFinished(sessionId)` | The background-task pool the agent's work runs in - shell commands, subagent runs, memory runs - read over the routes the Tasks panel reads and stopped over the route it stops with. `get` also hands the task's output. |
| `coddy.chat.answerPermission(sessionId, toolCallId, optionId)` | Answers a pending permission prompt exactly as the host's card does: the allow and the deny halves of a say in tool execution; running the call itself stays the host's. |
| `coddy.sessions.rename(id, title)`, `setTags(id, tags)`, `pin(id, pinned)`, `archive(id, archived)`, `remove(id)` | The listing's own writes: title, tags, pin, archive and removal. |
| `coddy.hooks.register({id, into, mount})` | Fills a hook an interface element declared - `into` is `<owner>/<name>` - with your own block. Returns an `update`/`remove` handle. |
| `coddy.hooks.slot(name, element, handler?)` | Renders contributions and optionally handles targeted commands from other extensions. |
| `coddy.hooks.invoke(ref, payload)` | Calls a slot owner's handler without reading its DOM. |
| `coddy.hooks.list()` | The hooks the running registrations declared, as `{owner, hook}` - where a contribution can go. |
| `coddy.React` | The host's React instance for authors who need it. The page mount contract also works with plain DOM code. |

`activate` may return a cleanup function or a promise for one. The host gives activation 10 seconds. Failed activation removes its registrations, requests, styles and blob URL; the error appears in Settings. The host does not retry failed code on its own; the list refresh leaves a failed package alone. **Refresh** in **Settings → Extensions** asks again, and only for what failed before any code ran - a module whose code has already been evaluated still needs a page reload. Closing a page calls its mount cleanup. Disposal removes everything the extension holds: registrations, styles, compat styles and theme overrides. The first effects snapshot an extension reads is the baseline its `onEffectsChange` listeners are registered against; they hear a change, never the state the world was already in. Cleanup is cooperative and cannot revoke arbitrary same-origin JavaScript.

The [Hello example](https://github.com/coddy-project/coddy-extentions/blob/main/hello/manifest.json) includes a module, CSS and HTML. From `hello` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions), run:

```sh
python -m zipfile -c hello.zip manifest.json main.js style.css panel.html
```

Install the resulting ZIP through Settings. No Node.js runtime is needed on the server or in the browser.

## Navigation and completion events

![Workflow events page with completion counters](../assets/extensions/extensions-events-dark-1280.png)

*The example counts navigation changes, completed model steps and completed turns.*

```js
coddy.events.on("tabChanged", ({ from, to, sessionId }) => {
  console.log("Opened", to, "from", from, "chat", sessionId);
});
coddy.events.on("stepEnded", ({ sessionId, usage }) => {
  console.log("Model call finished", sessionId, usage.totalTokens);
});
coddy.events.on("turnEnded", async ({ sessionId, at }) => {
  console.log("Agent turn finished", sessionId, at);
});
```

| Event | Payload and source |
| --- | --- |
| `tabChanged` | `{from, to, sessionId}` for an app hash-route change: chats, Settings sections, Files, tasks and other sections. `from` and `to` are hashes; `sessionId` is the destination chat or `null`. The initial route, browser focus and switching to another browser tab do not emit it. |
| `stepEnded` | `{sessionId, sequence, transport, turnStartedAt, usage}` when a completed model call's `token_usage` frame reaches this browser. This is the end of the model response, before any tools it requested finish. `sequence` is the frame id or count, `transport` is `post` or `relay`, `turnStartedAt` is the server timestamp when known or `null`, and `usage` holds the original model-call counters. |
| `turnEnded` | `{sessionId, at}` from the app's existing shared `/coddy/events` connection when the whole turn ends, including cancellation or failure. It also covers turns started by another surface or in another chat. `at` is the server's timestamp. |
| `surfaceChanged` | `{surface, id, open}` when a single-slot surface opens or closes: `surface` is `page`, `panel`, `modal` or `shell`, `id` is its `<extension id>/<surface id>` key or `null` on the close. |
| `overlaysChanged` | `{ids}` whenever the set of open overlays changes, listing every open `<extension id>/<overlay id>` key. |
| `focusChanged` | `{focused}` when the browser window gains or loses focus. No initial snapshot is emitted. |
| `beforeUnload` | `{}` when the page starts unloading. It is observational and cannot cancel or delay the unload. |
| `configReloaded` | `{}` when the live configuration was replaced anywhere - a Settings save, the agent's `config_commit`, a skill install. Re-read what you drew from the configuration. |

These callbacks observe events; their return values do not cancel navigation or change the agent's control flow. They may start asynchronous work. The host consumes rejected promises, removes a failing listener and reports its error in Settings. Other listeners continue. Delivery runs by extension id in ascending ASCII order, then registration order. Each payload is a frozen copy.

Only events received while the listener is registered are delivered. Disconnecting or reaching EOF does not itself announce a completed turn. Step events follow streams this browser consumes; historical REST reads produce none. The host suppresses duplicate frame identities and turn-end timestamps within a bounded in-memory window. A reload resets it. Delivery order between the turn stream and shared server events is not guaranteed. Stream transforms do not rewrite the lifecycle payloads.

Remove a subscription with its `remove()` handle. The extension's lifetime signal removes its listeners too.

## Custom MCP cards

![Custom MCP card with original details below](../assets/extensions/extensions-mcp-card-dark-1280.png)

*The extension renders the demo status result and keeps the original call available.*

```js
coddy.ui.registerToolRenderer({
  id: "status-card", server: "demo", tool: "status",
  mount(element, call) {
    const title = document.createElement("strong");
    element.append(title);
    const update = (next) => {
      title.textContent = `${next.server}: ${next.status} - ${next.resultText}`;
    };
    update(call);
    return { update, dispose: () => title.remove() };
  }
});
```

`server` and `tool` match exact names; omit either or use `"*"` to match all names in that position. Both `server__tool` and `mcp__server__tool` are recognised. A built-in call - a name with no `server__tool` spelling - matches renderers by its own name with an empty server, so a renderer can take a host tool over; in the snapshot its `server` is `""` and its `tool` the plain name. More-specific registrations win, then extension id in ASCII order, then registration order.

`mount(element, call, api)` receives this extension's SDK and a frozen call snapshot: `sessionId`, `toolCallId`, `name`, `server`, `tool`, `status`, `argsText`, `resultText`, `resultWasTruncated`, `permissionWaiting`, `durationMs` and `startedAtMs`. Times are numbers in milliseconds, or `null` when absent. `resultText` is the full result when loaded, otherwise the preview. A renderer does not automatically fetch a full result.

Return `{update(call), dispose()}` to keep the same DOM while input, status or result changes. `mount` and `update` must finish synchronously. A mount that returns only cleanup, or nothing, is mounted again for changed data. The host runs cleanup on replacement, transcript-window unmount or extension disposal. A thrown error removes the failing registration and restores the next matching renderer or the normal view. Errors appear in Settings.

The host keeps **Original tool details** below the custom view, including raw input/output and the ordinary attachments. Permission and question prompts stay under host control. A custom card changes presentation in this browser; it changes no tool arguments, results, permissions or stored history.

## Drawing transcript rows

`coddy.ui.registerMessageRenderer` draws transcript rows of two kinds: an item type the host already draws, which only a renderer naming that type takes over, and `ext_frame`, a live frame the host has no row for.

A frame whose SSE event name the host has no row for becomes one live transcript item of type `ext_frame`, but only when a registered message renderer matches it; a frame nothing matches is dropped. An empty `event` names a text frame and is never one of these. `ext_frame` rows are live only: the server keeps the original history, and a later history read replaces them.

```js
coddy.ui.registerMessageRenderer({
  id: "usage-rows",
  match: "ext_frame:usage",
  mount(element, item) {
    element.textContent = `usage: ${item.data}`;
    return () => element.replaceChildren();
  }
});
```

`match` is a string or an array of item type names, `ext_frame:<event>`, `ext_frame` or `*`. `*` covers `ext_frame` rows only: a host row is drawn by the host unless a renderer names its type. The selection prefers `ext_frame:<event>`, then `ext_frame`, then an exact item type, then `*`; a tie goes to the extension id in ascending ASCII order and then to registration order.

`mount(element, item, api)` receives this extension's SDK and a frozen item: `sessionId`, `itemId`, `type`, `event` - the SSE event name of an `ext_frame` row, empty otherwise - and `data`, the item as JSON text or the raw frame payload. It follows the mount contract of a tool renderer: return a cleanup function or `{update(item), dispose()}`, and finish synchronously. A thrown error removes the failing renderer and the row falls back: a host row returns to the host's own drawing, an `ext_frame` row leaves the transcript.

## Decorating the permission card

```js
coddy.ui.registerPermissionPreview({
  id: "bash-note",
  tool: "bash",
  mount(element, call) {
    element.textContent = `About to run: ${call.argsText}`;
    return () => element.replaceChildren();
  }
});
```

`coddy.ui.registerPermissionPreview` decorates the host's permission card: the view sits under the host's own preview of the pending call. The prompt, its options and the choice stay the host's - a preview is presentation in this browser and changes no permission.

`tool` matches the call name, `"*"`, or is omitted for every prompt. A named tool beats `"*"`, which beats an unqualified preview; a tie goes to the extension id in ascending ASCII order and then to registration order.

`mount(element, call, api)` receives the frozen `ExtensionToolCall` snapshot of the pending call - `status` is `"pending"` and `permissionWaiting` is `true` - and follows the mount contract of a tool renderer. A thrown error removes the registration and the card falls back to the host's own view.

## Theme colours

![The Hello extension page on the light theme](../assets/extensions/extensions-page-light-1280.png)

*The same page on the light theme: its swatches are painted from `coddy.theme`, its button and labels from the theme's CSS variables.*

An extension's styles are injected into the app's document, so its CSS variables are the theme's colours whatever theme is active. Paint with these variables and every built-in or manifest theme follows.

| Variable | The colour of |
| --- | --- |
| `--bg` | The app ground and the page of an extension window. |
| `--text` | Primary text. |
| `--muted` | Secondary text and captions. |
| `--accent` | The accent: a selected control, a primary button. |
| `--coddy-danger` | Destructive actions and failures. |
| `--coddy-link` | Links in prose. |
| `--coddy-glass-panel-border` | The border of a card or panel. |
| `--coddy-glass-panel-bg` | The frosted ground of a card or panel. |

Drawing outside CSS - a canvas, a colour computed in code - reads the same palette through `coddy.theme`.

```js
const paint = (theme) => {
  label.textContent = `Theme: ${theme.id}`;
  context.fillStyle = theme.colors.accent;
};
paint(coddy.theme.get());
const watched = coddy.theme.onChange(paint);
```

`coddy.theme.get()` returns a frozen snapshot. `id` names the theme (for example, `coddy-system`, `dark` or `ext:demo/ocean`), `mode` is `light` or `dark`, and `colors` maps `bg`, `text`, `muted`, `accent`, `danger`, `link`, `border` and `surface` to computed colours (`rgb()` or `rgba()`, and `color(srgb ...)` for a token written with `color-mix()`) that a canvas and an element style can both use. `surface` is the frosted ground of `--coddy-glass-panel-bg`, `border` its border.

`coddy.theme.onChange(listener)` hands the new frozen snapshot on every theme switch and returns a `remove()` handle. Delivery runs by extension id in ascending ASCII order, then registration order. The host consumes rejected promises, removes a failing listener and reports its error in Settings, as it does for the lifecycle events. The lifetime signal removes listeners, and `get` and `onChange` stop with the lifetime the way registrations do. The [Hello example](https://github.com/coddy-project/coddy-extentions/blob/main/hello/main.js) paints its swatches this way.

`coddy.theme.getEffects()` returns a frozen `{reducedMotion, engine}` snapshot. `reducedMotion` is on when `prefers-reduced-motion` asks for it or the host root carries `data-effects="reduced"`; `engine` is the engine tier. `coddy.theme.onEffectsChange(listener)` returns a `remove()` handle and hands over the new snapshot only when it changes - the first read is the baseline listeners are registered against.

`coddy.theme.override(colors)` overrides theme tokens live and returns a handle with `update(colors)` and `remove()`. `colors` maps a token name - the eight colour names (`bg`, `text`, `muted`, `accent`, `danger`, `link`, `border` and `surface`) or any `--token` of `coddy.theme.tokens()` - to a CSS value. A value carrying `;`, `{`, `}` or `url(` is refused, and a value for one of the eight colour names must parse as a CSS colour. The override holds until the handle removes it, disposal removes it too, and a later registration of another extension wins the shared tokens. `coddy.theme.tokens()` returns the whole active token layer, name to computed value: the app paints from it, so overriding every colour token recolours the whole app.

`coddy.theme.parseColor(value)` turns hex, rgb(a), hsl(a), `color(srgb)`, `oklch` and computed browser colours into `{h, s, l}`, including tokens written with `var()` or `color-mix()`. `coddy.theme.formatColor(hsl)` returns a CSS colour accepted by `override()`, so an extension does not need its own colour parser.

The [Theme Lab example](https://github.com/coddy-project/coddy-extentions/blob/main/theme-lab/main.js) opens a slide-over panel with hue, saturation and lightness sliders that shift every colour token of the theme at once and a colour input per token, repainting the app in real time; its manifest declares `"permissions": ["ui.page"]`. The [NeuralDeep Setup example](https://github.com/coddy-project/coddy-extentions/blob/main/neuraldeep-onboarding/main.js) is an onboarding dialog of the same shape: it asks for a key, shows where to get one, and writes the `neuraldeep` provider and its `neuraldeep/qwen3.6-35b-a3b` model through `coddy.providers.upsert`, preserving every other provider field and using one transaction. From `theme-lab` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions), package it with the following command.

```sh
python -m zipfile -c theme-lab.zip manifest.json main.js style.css
```

## Engine tier and compatibility styles

The host tags the page root with `data-coddy-engine="modern|legacy"` at boot, before the first paint decision. A legacy engine is Chromium 110 or below: `:has()` needs 105, `color-mix()` needs 111, and the JCEF panels of IntelliJ 2022 ship Chromium 98-104. An engine that reports no Chromium version - Safari or Firefox - is kept modern. `coddy.ui.engine()` returns the frozen `{tier, chromiumMajor}` the detection found, `chromiumMajor` null when the engine names none.

`coddy.ui.addCompatStyles(css)` layers a stylesheet over the host's and returns a `remove()` handle. It applies on a legacy engine only; on a modern one nothing is injected and the cleanup belongs to the handle all the same. Disposal removes these stylesheets with the rest of the extension. The `ui.compat_styles` files of the manifest load the same way at activation: the correction a Chromium 110 shell needs, never applied where the ordinary stylesheet already draws what it would correct.

## Panels and anchor points

```js
const panel = coddy.ui.registerPanel({
  id: "theme-lab",
  title: "Theme Lab",
  placement: "slide-over",
  mount(element, api) {
    element.textContent = "Sliders go here";
    return () => element.replaceChildren();
  }
});
coddy.ui.registerMenuItem({
  id: "open-lab", title: "Theme Lab",
  onSelect: () => coddy.ui.openPanel("theme-lab")
});
```

`coddy.ui.registerPanel` gives an extension a surface of its own, and `coddy.ui.openPanel(id)` opens it. `placement` is `"slide-over"`, `"full"` or `"drawer"`; one panel is open at a time. Escape and the close button run the mount cleanup. The handle updates and removes the panel the way a page's does.

An anchor is a named box of the host surface: `composer.actions`, `composer.tabs`, `chat.header`, `nav.rail`, `statusline`, `sessions.toolbar`, `dashboard.toolbar` or `settings.footer`. `coddy.ui.anchor(name)` returns the box, or `null` while its surface is closed - the host mounts a box only while its surface is open. `coddy.ui.onAnchor(name, fn)` returns a `remove()` handle and calls `fn(boxOrNull)` on attach and detach, immediately with the box when it is already there.

Declare `dashboard.toolbar` in `required_features` and subscribe with `coddy.ui.onAnchor("dashboard.toolbar", fn)`. The box sits above the board columns even when provider limits are hidden. The callback receives `null` when the dashboard closes or is disabled. Remove your controls and cancel pending requests then. Use the `dashboard` section for settings fields. `coddy.settings.renameRow("dashboard", "refresh_interval_seconds", label)` takes the schema key, not the translated label.

![The Dashboard summary extension counts waiting and failed sessions](../assets/extensions/dashboard-toolbar-dark-1280.png)

## Hooks in interface elements

An interface element extends the API with its own description: a panel or page registration carries `hooks: ["summary", "actions"]`, and each name opens a slot other extensions fill. The declaring side renders `coddy.hooks.slot(name, element)` where the block belongs, and the contributing side answers with `coddy.hooks.register({id, into: "<owner>/<name>", mount})`. A slot draws nothing while no contribution matches, mounts them in owner-id order, and updates live: a contribution that arrives later mounts into the open slot, and one that leaves runs its cleanup and takes its box away - the boxes that stay keep their DOM and state.

A mount that throws is dropped with its registration and reported in Settings; its neighbours stay. `coddy.hooks.list()` names every declared hook, so an extension can look for places to contribute. The [`ok-coddy`](https://github.com/coddy-project/coddy-extentions/tree/main/ok-coddy) panel declares `hooks: ["tricks", "footer"]` and renders both slots; [`ok-coddy-addon`](https://github.com/coddy-project/coddy-extentions/tree/main/ok-coddy-addon) fills them - one more trick button and a footer note - without the panel knowing it exists.

## Strings of an extension

```js
coddy.i18n.registerMessages("en", { greeting: "Hello, {name}" });
coddy.i18n.registerMessages("ru", { greeting: "Здравствуйте, {name}" });
label.textContent = coddy.i18n.t("greeting", { name: title });
```

`coddy.i18n` holds the extension's own strings. `locale()` is the active host locale. `t(key, vars?)` looks up `ext.<id>.<key>` - keys are forced under that prefix - falling back from the active locale to `en` and then to the key itself, and fills `{name}` placeholders from `vars`. `registerMessages(locale, dict)` returns a `remove()` handle; re-registering a locale replaces its dictionary. `onChange(fn)` returns a `remove()` handle and fires when the host locale changes.

## Fields in existing Settings sections

![Extension field inside ReAct loop settings](../assets/extensions/extensions-field-dark-1280.png)

*The example adds MCP card badge to the existing ReAct loop section.*

```js
coddy.settings.registerField({
  id: "badge", section: "agent", title: "MCP card badge",
  type: "string", default: "CUSTOM MCP"
});
const badge = await coddy.settings.get("badge");
await coddy.settings.set("badge", "MY CARD");
```

The field id uses a lowercase letter followed by lowercase letters, digits or hyphens, at most 64 characters. `section` is an existing section id - the host's, such as `agent`, `mcp_servers`, `tools`, `appearance` or `extensions`, or one this extension registered (below). The title is required; `description` and `default` are optional. Types are `string`, `number` and `boolean`; a string field may declare an `enum` of choices. Defaults must match the type and choices.

Registered fields appear below the existing section controls, grouped under the extension id. They edit the same configuration draft as the normal fields and use its Save, Reload and unsaved-change handling. A default is displayed without writing it to disk. Removing a field or disabling its extension removes the control and keeps the saved value.

An extension can own a section of its own: `coddy.settings.registerSection({id, title, weight?, mount?})` returns an update/remove handle. The id follows the field-id pattern and the title is required. The section renders after the host's sections, and `weight` orders it among the extension sections. `mount(element, api)` draws free content above the section's fields. A field of the same extension may name the section in `section`; a field of another extension may not.

Targeted operations keep unrelated host rows stable. `coddy.settings.renameRow(section, id, label)` changes only the named row's title: it does not reorder the section, and a row added by a later Coddy release keeps the host's chosen position. The form and its search index apply the same rename.

Whole-list transforms live under `coddy.experimental.settings.alterSections(fn)` and `alterRows(fn)`. They can hide, retitle and reorder sections and rows and require `ui.alter`. Built-in examples do not use them. `coddy.ui.resetComposerControls()` is the separate explicit takeover for an interface that wants to replace every composer button; it hides host and other extensions' controls until its handle is removed.

A special block is declared with `coddy.settings.registerBlock({id, section, title, description?, match?, mount})`. Its `match(context)` receives the section id, the open row's name (or `null` outside a row form) and sanitized row metadata; credential and environment fields are stripped. The same context reaches `mount(element, api, context)`, so one registration can appear only for a provider of a chosen type. Mount is synchronous: start asynchronous work inside it and return a cleanup function. Declarative blocks join the host's landmark plan and experimental row alters, including search.

A field may draw itself: `type: "component"` takes `mount(element, api, state)` instead of a scalar type, where `state` is a frozen `{value, setValue}` of the ordinary scalar value. A component field edits the same configuration draft and persists like any other field - its values are ordinary scalars in `extension_values` - and `default` is optional.

Values live in the server's `config.yaml`, under `extension_values.<extension-id>.<field-id>`. They are ordinary readable configuration, not write-only secrets. Each extension may store at most 128 scalar fields; all extension values together are limited to 256 KiB. SDK-written strings preserve literal dollar signs. Existing YAML environment references follow the normal loader rules.

`get` reads the saved value, or the registered default when none is stored; unsaved form edits are not returned. `set` uses the normal authenticated config transaction and revision merge, preserves neighbouring values, then refreshes the Settings cache. It accepts scalar variables even without a registered control. Calls stop with the extension lifetime. Saving reloads configuration as an ordinary Settings save does. Passing `null` removes a key, so a registered default applies again.

The [Workflow tools example](https://github.com/coddy-project/coddy-extentions/blob/main/workflow-tools/main.js) combines events, a `demo__status` card and fields in ReAct loop and MCP servers settings. From `workflow-tools` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions), package it with the following command.

```sh
python -m zipfile -c workflow-tools.zip manifest.json main.js
```

## Provider-row blocks and uptime data

The [NeuralDeep Stability example](https://github.com/coddy-project/coddy-extentions/blob/main/neuraldeep-stability/main.js) registers one special block that appears only when the open provider has `type: "neuraldeep"`. It shows the overall status, per-component uptime and the last 30 daily history bars from `status.neuraldeep.ru/api/v2/uptime.json`, with a retry action and a link to the public status page. The request goes through the Coddy server's existing proxy, not browser CORS:

```js
const block = coddy.settings.registerBlock({
  id: "stability",
  section: "providers",
  title: "Stability",
  match: ({ row }) => row?.type === "neuraldeep",
  mount(element, api) {
    void (async () => {
      const response = await api.net.fetch(
        "https://status.neuraldeep.ru/api/v2/uptime.json",
      );
      const uptime = await response.json();
      // Draw uptime.components and uptime.history here.
    })();
  },
});
```

Package the example from `neuraldeep-stability` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions) with the following command.

```sh
python -m zipfile -c neuraldeep-stability.zip manifest.json main.js style.css
```

## Narrowing the session list

```js
coddy.ui.registerSessionFilter({
  id: "hide-archived",
  title: "Active only",
  filter: (row) => !row.archived
});
```

`coddy.ui.registerSessionFilter` narrows the History listing after the host's own filters and returns an update/remove handle. `filter(row)` receives the frozen row metadata - `id`, `title`, `cwd`, `repoRoot`, `archived`, `pinned`, `origin`, `tags` and `updatedAt` - and returns `false` to hide the row. Every registered filter must pass; a filter that throws loses its own say and the row stays.

`title` names the chip the filter shows, and an optional `mount(element, api)` draws that chip beside the host's filter controls, following the mount contract of a tool renderer. A filter narrows the rows already listed; it reloads nothing.

The host narrows first: the listing opens on the project of the open chat ([Web UI](../surfaces/web-ui.md#session-list)), and extension filters run on what is left.

## Server-side HTTP requests

Use `coddy.net.fetch` to call a local or external API through the Coddy server. The browser sends an authenticated request to Coddy; Go makes the target request and returns its status, headers and bytes inside JSON. The target needs no CORS headers. Target HTML and `Set-Cookie` headers never become an active response of the web app.

```js
const response = await coddy.net.fetch("http://127.0.0.1:8080/api/data", {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    Authorization: "Bearer target-service-key"
  },
  body: JSON.stringify({ query: "hello" }),
  signal: coddy.signal
});
if (!response.ok) throw new Error(`Target returned HTTP ${response.status}`);
const data = await response.json();
```

`localhost` and private network addresses refer to the machine running the selected Coddy server. With a remote environment or swarm relay, the request runs on that node. A normal browser `fetch` still runs from the browser's machine and follows browser network rules.

`options` accepts `method`, `headers`, `body` and `signal`. Supported methods are `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE` and `OPTIONS`; the default is `GET`. Bodies may be strings, `Blob`, `ArrayBuffer`, `Uint8Array` or `URLSearchParams`. `GET` and `HEAD` have no body. Read the buffered result with `text()`, `json()`, `arrayBuffer()` or `blob()`, or inspect `status`, `ok` and `headers`. Target HTTP errors resolve to a response; proxy failures reject the promise. The reconstructed response has an empty `url`; it does not expose a network stream.

Each call requires the exact enabled package digest. Disabling or removing a package through this server cancels its in-flight proxy requests. The SDK also cancels them when its lifetime or the caller's signal ends. Another process sharing the extension store is checked before dispatch and after reading the response. Calls have a 30-second timeout, at most 4 MiB of request bytes and 8 MiB of response bytes. The JSON request envelope is limited to 6 MiB, request headers to 32 KiB and response headers to 64 KiB. Cancellation cannot undo effects the target already received.

Only absolute `http:` and `https:` URLs without embedded credentials or fragments are accepted. Loopback, private and external targets are allowed, with normal TLS certificate validation. Redirects return their `3xx` response and `Location` header without being followed. The proxy uses no cookie jar, environment proxy or provider proxy. It forwards only headers the extension supplies, including an explicit target `Authorization`. Coddy's outer bearer token and browser cookies stay on the Coddy request. Caller-supplied cookies, routing headers, hop-by-hop headers, `Origin`, `Referer` and `Sec-*` headers are refused. Target cookies and hop-by-hop headers are omitted from the result.

Enabling an extension grants access to services reachable from the server, including its loopback and private network. The risk warning in Settings names that access. This SDK remains part of the approved code's authority; it does not isolate extensions from each other.

Network calls are asynchronous. Use them in activation or UI callbacks, or to refresh a cache that a synchronous incoming-stream processor reads. Do not return a network promise from `transform`.

![Calling a local API from an extension](../assets/extensions/extensions-network-dark-1280.png)

*Calling a local API through the Coddy server.*

The [Local API example](https://github.com/coddy-project/coddy-extentions/blob/main/local-api/main.js) provides a URL field, GET/POST requests and cancellation. From `local-api` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions), package it with the following command.

```sh
python -m zipfile -c local-api.zip manifest.json main.js
```

## Incoming stream data

![Extension loading and incoming data processing](../assets/diagrams/ui-extensions.png)

*Package approval, browser activation, the incoming payload chain and server-side HTTP requests.*

Use `coddy.stream.transformText({id, transform})` for assistant text. It receives only text deltas of supported chat protocols, including unnamed Chat Completions chunks and `response.output_text.delta`, and leaves every other frame and payload field untouched. The Stream tools example uses this semantic API rather than parsing SSE.

Register a raw processor with `coddy.stream.registerIncoming({id, transform})` only when you need the transport payload itself. The chain runs for fresh responses and for the composer relay when you follow or resume a turn. It also processes the last payload if the connection ends without a blank line.

Before reading a turn stream, the browser waits for its initial extension load for up to 11 seconds. If loading fails or exceeds that bound, the reader continues with the processors registered so far. Frames already consumed are not replayed to extensions that activate later.

```js
export function activate(coddy) {
  const processor = coddy.stream.registerIncoming({
    id: "annotate",
    transform(data, context) {
      if (context.event !== "tool_call_update") return;
      const payload = JSON.parse(data);
      const result = payload.content?.[0]?.content;
      if (typeof result?.text === "string") {
        result.text += "\nProcessed by my extension";
      }
      return JSON.stringify(payload);
    }
  });
  return () => processor.remove();
}
```

`transform(data, context)` receives the SSE data string and a frozen context:

| Field | Meaning |
| --- | --- |
| `sessionId` | The chat whose turn this reader follows. |
| `transport` | `"post"` for a fresh response; `"relay"` for a followed or resumed turn. |
| `event` | The SSE event name, such as `tool_call_update`; an empty string for ordinary response deltas. |
| `id` | The relay event id, or an empty string when the server sends none. |
| `ageMs` | The frame's replay age, when the relay provides it. |

Return a string to replace the payload, or `undefined` to observe it without replacing it. For JSON input, return valid JSON with the schema the event expects. You can change text, add fields or derive data for your own page. Keep the ids and versions the host needs to match tool calls, prompts and snapshots. Returning an empty string does not cancel an event.

The host orders processors by extension id in ascending ASCII order, then by registration order within that extension. Each processor receives the previous one's output. A thrown error, a promise or an invalid result removes the failing processor and shows its error in **Settings → Extensions**. The next processor receives the last valid payload. The host consumes a rejected promise but does not await it. Use synchronous callbacks that finish promptly; slow code blocks the browser.

The processor's `remove()` handle and `coddy.signal` end its registration. Frames without data, `[DONE]` and `desync` bypass the chain. A processor cannot replace event names, ids or replay ages, or generate `[DONE]`.

`coddy.stream.onFrame({id, listener})` observes the same stream at frame granularity and returns a `remove()` handle. Every frame of the live turn stream reaches the listener - including event kinds the host does not parse - as a frozen `{sessionId, transport, event, id, ageMs?, data}` copy, in registration order. Observation is read-only: a listener cannot rewrite or stop a frame. A listener that throws is removed and reported like a failing processor. This is how an extension sees an event kind that shipped after this SDK; a frame the host has no row for can also become a live `ext_frame` transcript row, which a message renderer draws.

Processing affects the live stream in this browser. The server keeps the original history and LLM context. A later history read can replace the transformed display with that original data. This API does not intercept outgoing requests, REST history, authentication, assets or the shared `/coddy/events` stream.

The [Stream tools example](https://github.com/coddy-project/coddy-extentions/blob/main/stream-tools/main.js) uppercases incoming assistant text and shows the last received frame on its own page.

![Processing incoming turn data in an extension](../assets/extensions/extensions-stream-dark-1280.png)

*Stream tools shows the incoming payload while the chat displays the transformed text.*

From `stream-tools` in a clone of the [coddy-extentions repository](https://github.com/coddy-project/coddy-extentions), package it with:

```sh
python -m zipfile -c stream-tools.zip manifest.json main.js
```

## Extensions API v2

API v2 adds server-side WASM backends, agent tools, custom modes, commands, mention providers and turn context. A package may be manifest-only, UI-only, backend-only or combine both sides. API 1 packages keep the existing browser behavior. A package on API 3 has all of this as well, plus what the next section adds. Coddy supports API versions 1 through 5 and rejects packages that require a later version.

![Extensions v2 package, backend runtime and browser WebAssembly paths](../assets/diagrams/extensions-v2.png)

*Static validation, wazero compilation, capability checks and frontend WebAssembly use the same approved ZIP.*

![Extensions v2 packages in Settings](../assets/extensions/extensions-v2-settings-dark-1280.png)

*Manifest-only, backend and browser packages share the same enable and approval lifecycle; only a package with a backend shows its runtime.*

A backend package names a WebAssembly file of the same ZIP:

```json
{
  "api": 2,
  "id": "demo",
  "name": "Demo backend",
  "version": "1.0.0",
  "backend": { "type": "wazero", "entry": "backend.wasm", "abi": 1 },
  "permissions": ["kv", "workspace.read"],
  "contributes": {
    "tools": [
      {
        "name": "demo_echo",
        "description": "Return data computed by the backend",
        "input_schema": { "type": "object" },
        "modes": ["agent", "plan", "demo/review"],
        "effect": "read",
        "uses": ["workspace.read"],
        "requires_permission": false,
        "kind": "read"
      }
    ],
    "modes": [
      {
        "id": "demo/review",
        "base": "ask",
        "label": { "en": "Demo review", "ru": "Demo-ревью" },
        "tools": ["demo_echo"],
        "prompt": { "file": "review.md", "inherit": true }
      }
    ]
  }
}
```

The manifest is validated before any WASM executes. Tool names use the extension id as a snake_case prefix and cannot contain the MCP separator `__`. A mode id is `<extension-id>/<name>` and uses `agent`, `plan`, `ask` or `empty` as its base. `empty` starts without built-in tools, MCP or subagents; the mode's own `tools` list defines its set. A custom prompt can append to the base prompt or replace the base text of that custom mode. Host identity, project instructions and safety blocks remain mandatory. A disabled custom mode falls back to `ask`.

A tool listed in a built-in `modes` array adds only itself. In `ask` and `plan`, including a custom mode based on either one, a tool whose declared effect is `write` or `execute` must keep the ordinary permission prompt; the manifest cannot combine such an effect with `requires_permission: false` there. An extension cannot remove or replace a built-in tool, change the permission engine, replace the ReAct loop or override a built-in command. Definitions and the execution-time mode check use the same resolved set. Toolsets and subagent restrictions still narrow it afterwards.

The backend answers `tool.call` with JSON containing `content`, optional `is_error`, `display`, `data` and `images`. `content` is the standalone text the model and every surface read. `display` supports UI-specific data, while `data` is opaque JSON for the extension's registered tool renderer. Both survive a reload through the tool-call store. Images use base64 and the ordinary session-asset and multimodal checks. The host applies the usual output limits.

On API 2, other backend operations are `command.run`, `prompt.context`, `mention.search`, `mention.resolve`, `event.notify`, `extension.request` and `http.request`. Prompt context travels in the trailing ephemeral turn-context message, never in the cached system prompt or the stored user message. A resolved mention is persisted with the message like any other mention. Commands run only for input that starts with `/`, can return `message`, `prompt` or `mode`, and have a two-minute backend budget. Custom HTTP APIs live at `/coddy/extensions/{id}/api/{path}` and require the enabled package digest. API 2 accepts inline base64 request bodies up to 2 MiB as before. API 3 accepts request bodies up to 128 MiB, with large bodies passed as blob handles, and can return bodies by handle as well. They remain machine APIs, not extension-hosted document surfaces: responses are forced to attachment disposition with `nosniff` and a sandboxing CSP so HTML or SVG cannot execute as Coddy-origin content, while fetch and other programmatic clients still read the bytes. `/coddy/modes` lists every mode, and `/coddy/extensions-events` provides backend and file-edit events over SSE.

### Backend host capabilities

The module has no ambient filesystem, process, network or credential access. `permissions` grant host operations; `uses` narrows them again for one tool call. Available groups include `workspace.read`, `workspace.write`, `workspace.switch`, `process.exec`, `net.fetch`, `sessions.read`, `sessions.prompt`, `sessions.title`, `sessions.assets.write`, `kv`, `events.publish`, `llm.complete`, `ide.actions` and `config.read`.

`grants.process.exec.programs` is a required allowlist for process execution. Programs run directly with an argument array, not through a shell, and return binary-safe base64 stdout and stderr. The child receives only a small non-secret runtime environment (paths, locale, temporary and platform directories, certificate locations and the SSH agent socket), never Coddy tokens, provider keys or proxy credentials. `grants.workspace.write.globs` is a required allowlist for writes, matching paths such as `**/*.md`; a write outside it is refused. Filesystem operations stay in the workspace and use rooted paths; in an event context without a workspace they fail closed rather than operating in the daemon's working directory. `contributes.workspace.ignore_dirs` prunes directories by literal name from workspace mentions, `print_tree`, `glob` and `grep`. KV values are JSON, at most 64 KiB each. The `global` scope is shared by the extension, while `project` and `session` scopes are isolated by workspace and session; every scope is limited to 1 MiB in total and is stored per extension under the Coddy home. `llm.complete` supports chat and raw completion on providers that implement it, with model selection, stop sequences and a private timeout; provider credentials and proxy settings stay in Coddy.

These scopes constrain the WASM backend only. JavaScript UI still runs in the application origin with the risk described above; backend sandboxing does not turn same-origin JavaScript into a permission boundary.

### Events, session actions and message transformation

Backend subscriptions use `contributes.events` and require `events.read`. The event vocabulary includes session creation/loading/viewing/closing/deletion, `turn.started`, `turn.first_answer`, `turn.ended`, `turn.cancelled`, `message.user_received`, `message.assistant_started`, `message.assistant_completed`, `message.appended`, `message.updated`, `step.started`, `step.completed`, `tool.started`, `tool.updated`, `tool.finished`, `permission.requested`, `permission.answered`, `question.asked` and `question.answered`. Events carry identifiers and metadata by default. `question.asked` includes question content and requires `events.content.read`. The stream is ephemeral, not a durable queue; reconnect and read the session when continuity matters.

In JavaScript, `coddy.events.onBackend(type, listener)` subscribes to these events over `/coddy/extensions-events`. The `events.read` declaration is checked by the SDK, but same-origin JavaScript remains outside the backend permission boundary. `sessions.onMessage` already decodes live text and tool rows for one session.

WASM and JavaScript share these action contracts:

| Action | Permission and behavior |
| --- | --- |
| `tools.call` | Calls `name` with JSON `arguments`; requires `tools.call` and a nonempty `grants.tools.allow` list (`*` or exact names). The call uses the ordinary mode, hook, permission, output-limit and tool-event path. |
| `questions.ask` | Publishes `question.asked` with a request id and waits for answers or a timeout; requires `questions.ask`. |
| `questions.answer` | Resolves an extension-owned question, or an ordinary pending question when the active surface supports it; requires `questions.answer`. Another extension cannot consume the wait entry. |
| `permissions.answer` | Resolves a pending permission through the active surface; requires `permissions.answer`. |
| `sessions.stop` | Cancels the named session through the ordinary cancellation path; requires `sessions.stop`. |
| `sessions.append` | Appends a nonempty user or assistant message of at most 1 MiB without rewriting earlier history; requires `sessions.append`. |
| `sessions.prompt` | Sends a prompt to the explicit session id, or the current backend session; requires `sessions.prompt`. |

The JavaScript counterparts are `coddy.tools.call`, `coddy.questions.ask`, `coddy.questions.answer`, `coddy.sessions.stop`, `coddy.sessions.append` and `coddy.sessions.send`. Existing `chat.answerPermission` answers permission prompts. Every action endpoint checks the enabled package digest.

A package with `contributes.message_transform: true` and the `messages.transform` permission receives a stateful `message.transform_begin`, `message.transform_delta` and `message.transform_end` lifecycle. One WASM instance per extension stays alive for the session turn, so the extension can assemble the incoming deltas itself. Delta calls carry `message_id`, `sequence`, the new `delta`, the current `text` and a `final` flag. The transformer answers with `patches`: `append` text, `replace` a range, or `clear`. Range offsets count Unicode code points and the patched text is capped at 1 MiB.

Transformers run in extension-id order, with a one-second budget per operation. Coddy applies their patches to the current text, emits one normalized `message_patch` update with an increasing `revision`, and persists and reuses the same final text. Clients ignore older revisions. A failed operation after visible patches rolls the message back to the full original text through a replacement, so the transcript cannot silently diverge. Interactive clients apply patches as they arrive; one-shot console output and the strict OpenAI `/v1/chat/completions` stream flush the patched result at the end because stdout and that protocol cannot retract earlier text. The browser-only `stream.transformText` remains display-only and does not alter the server transcript.

### Scheduled backend calls

With `scheduler.enable: true`, a package can declare `contributes.schedules[]` with `id`, `interval_seconds`, optional `timeout_seconds` and a JSON `payload`. The scheduler invokes `schedule.run` directly, without an LLM, agent turn or run transcript. Intervals use seconds, state persists through KV and one schedule never overlaps itself. The [`schedules.run` permission](../operate/scheduler.md#extension-schedules) and the scheduler build tag are required. See [`scheduled-task`](https://github.com/coddy-project/coddy-extentions/tree/main/scheduled-task).

### Extension channels

A v2 backend can expose Coddy through a host-managed channel beside Telegram and Pachca. The first driver is `telnet`. The package declares a numeric loopback listener and the `channels.listen` permission; WASM never binds a socket itself.

```json
{
  "api": 2,
  "id": "telnet",
  "name": "Telnet channel",
  "version": "1.0.0",
  "backend": { "type": "wazero", "entry": "backend.wasm", "abi": 1 },
  "permissions": ["channels.listen"],
  "contributes": {
    "channels": [
      { "id": "local", "driver": "telnet", "listen": "127.0.0.1:2323" }
    ]
  }
}
```

For every nonempty line, the host calls `channel.message` with the full channel id, driver, peer address and text. The backend returns `{"prompt":true}` to run that text through the shared session manager, `{"message":"..."}` for a local answer, or `{"ignore":true}` to stay silent. A prompt has a stable session per extension and channel, is mirrored into the web UI and uses the ordinary agent loop. Turns of one channel are serialized.

Telnet listeners accept only numeric loopback addresses, at most eight clients, 64 KiB per line and 1 MiB per answer. `/quit` and `/exit` close the client connection. The loopback peer has no operator permission surface: permission requests are answered as cancelled and structured questions are unavailable. Do not expose this unencrypted listener through a proxy or port forward. Enable, disable or change a channel and then restart `coddy serve`; the supervisor reads the enabled package set at startup.

The complete example is under [`telnet`](https://github.com/coddy-project/coddy-extentions/tree/main/telnet). Package `manifest.json` and `backend.wasm` from that directory, install and enable the ZIP, restart Coddy, then run `telnet 127.0.0.1 2323`. The server also accepts raw line-oriented TCP for tests and local tooling.

A full messenger adapter such as [M-G](https://github.com/mrbp-20/M-G) needs more than this line channel: chat/user identity and ACL persistence, attachments, delivery retries and platform-specific rendering. Polling can use scheduled backend calls; a long-lived service is a separate lifecycle capability. Those belong in a later channel driver or separate host capabilities; the Telnet driver does not hide that scope.

### WASM ABI and compilation

The ABI is versioned separately as `backend.abi: 1`. The guest exports `memory`, `coddy_alloc(size)` and `coddy_invoke(pointer, length)`. SDK guests also export `coddy_free(pointer)` so the host releases each invocation response after copying it. The guest imports `coddy.host_call(pointer, length)` from the host. Invocation and host-call payloads are JSON with bounded binary data. SDKs hide allocation and the packed pointer/length result from extension authors.

Coddy uses `wazero` with its compiler where the platform supports it and the interpreter elsewhere. `CompileModule` performs AOT compilation into machine code of the current OS and architecture. The compilation cache under `<home>/extensions/.wazero-cache` is shared across calls and persisted between restarts. It is tied to the platform and `wazero` version; it is not a portable bytecode artifact and is not part of the extension package. There is no separate build step or user action. The first uncached call pays compilation, later calls reuse it. Each invocation has a separate runtime, a 64 MiB memory limit, cancellation and the tool's timeout.

### WebAssembly in the browser

`coddy.assets.bytes(path)` returns the exact enabled package resource as an `ArrayBuffer`, alongside `assets.text()`. Use it directly with the browser's WebAssembly API:

```js
export async function activate(coddy) {
  const bytes = await coddy.assets.bytes("module.wasm");
  const { instance } = await WebAssembly.instantiate(bytes, {});
  coddy.ui.registerPage({
    id: "wasm-demo",
    title: "WASM demo",
    mount(element) {
      element.textContent = `2 + 3 = ${instance.exports.add(2, 3)}`;
    },
  });
}
```

No manifest key is needed for a frontend `.wasm` file. The complete `wasm-ui` example is under [`wasm-ui`](https://github.com/coddy-project/coddy-extentions/tree/main/wasm-ui); `wasm-backend` and the manifest-only `debug-mode` show the other package forms.


## Extensions API v3

API v3 is API v2 plus what a backend needs to carry a conversation between Coddy and a messenger: a backend that stays loaded while it is called many times a second, a network policy with host-side secret substitution, file bodies that stay outside the module's memory, and a clock. It is opt-in. A package asks for it with `"api": 3`, and packages on API 1 and 2 run as before. Coddy rejects packages with `api` above 5.

### A module built by a toolchain

The two backends of API v2 are written by hand in WAT. A backend on API 3 can come out of a real toolchain. Building the Go example requires Go 1.24 or newer for `wasip1` c-shared and `//go:wasmexport`; this repository uses the toolchain from `go.mod`. Go needs nothing beyond its standard library: a reactor built for `wasip1` exports `coddy_alloc` and `coddy_invoke` with `//go:wasmexport` and imports `coddy.host_call` with `//go:wasmimport`.

```bash
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -buildmode=c-shared -ldflags="-s -w" -o backend.wasm .
```

Coddy gives such a module WASI preview 1 when it imports it, calls `_initialize` when it exports it, and, on API 3, sets its clock by the system clock. (The clock wazero provides by itself advances by one millisecond per reading, which suits a module that never looks at it.) The Go heap is the linear memory, so a buffer whose address goes to the host is an ordinary slice kept alive until the host is done with it; an arena carved out of low addresses overwrites the program's own data. A module with `encoding/json` is about 4.4 MB, which fits the 32 MiB archive once zipped and the 64 MiB expanded limit as it is.

What the module writes to its standard streams is kept, the last 4 KiB of it, and goes into the error when the module dies. A Go module prints a panic and its stack trace there, which is the only account of why it stopped.

### One loaded backend, an instance per call

API 2 compiles the module and builds a wazero runtime for every call. For the small modules API v2 was written for that costs a few hundred microseconds; for a module of a real toolchain it is tens of milliseconds, and a backend that streams a turn into a messenger is called many times a second. On API 3 Coddy loads a backend once: one runtime, one compiled module, and an instance for every call. Measured on the Go module above, a call that builds its own runtime took about 68 ms and an instance of a loaded backend under 4 ms.

Nothing a call leaves in its instance is there for the next call: state that must outlive a call goes through `kv`. A call that dies, by a panic or a timeout, closes its instance alone and the backend keeps serving. When the package is replaced, the first call that comes with the new digest loads the new backend, and the old one closes once the calls in flight return. Every instance has the 64 MiB memory limit of API 2.

### Network policy and secrets

`backend.net` and `backend.secret_env` are what API 3 adds to the backend block:

```json
"backend": {
  "type": "wazero", "entry": "backend.wasm", "abi": 1,
  "net": { "hosts": ["platform-api2.max.ru"], "proxy": "inherit", "ca_file": "ca.pem" },
  "secret_env": ["MAX_BOT_TOKEN"]
}
```

| Key | What it does |
| --- | --- |
| `net.hosts` | When it names any host, `net.fetch` reaches only those: exact names, `*.example.org` for a domain with its subdomains, each with an optional port. At most 32. Without it every host is allowed, as on API 2. |
| `net.proxy` | `inherit` sends the requests of the backend through the proxy the Coddy process reads from `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY`. Empty and `none` connect directly, as on API 2. |
| `net.ca_file` | A PEM bundle inside the package. Its certificates join the system roots for the requests of this backend only. |
| `secret_env` | Up to 16 names of environment variables. Where a request names one as `${NAME}`, in a header value, URL, `json_body` or `json_blob` template, the host puts the value in. JSON templates use JSON-aware escaping. |

The host substitutes secrets when making a request and removes them from error messages and response headers before they reach the backend. The response body passes through unchanged, so a remote service can reflect a secret into the module. Use trusted endpoints and TLS to protect secrets in transit. A name in `secret_env` that is not set fails the request with `secret_unset` before anything is sent, and a `${NAME}` the package does not declare stays as written. Coddy reads `<home>/.env` when it starts and sets the variables that are not set yet, so a token can live there.

A package that asks for API 2 may carry neither key: the store refuses it.

### Requests of `net.fetch` on API 3

| Field | What it does |
| --- | --- |
| `timeout_ms` | Bounds the whole request, from 1000 to 120000. Zero and an absent field are the 30 seconds of API 2; a long poll holds a connection for about half a minute. |
| `body_handle` | Sends the content of a blob as the body instead of `base64`. |
| `multipart` | Assembles a `multipart/form-data` body out of parts, each a blob (`handle`, with `filename` and `mime`) or a text `value` of at most 64 KiB. At most 16 parts. The host sets `Content-Type` with its own boundary and sends a `Content-Length`. |
| `response_body` | `handle` writes the body of a successful answer into a new blob and answers with `handle` and `size` instead of `base64`. A failed answer stays inline, up to the 8 MiB of API 2. |
| `json_body` | A JSON template. The host replaces declared `${NAME}` secrets and validates the result before sending. |
| `json_blob` | `template` with one quoted `${BLOB_BASE64}` and `handle`. The host streams JSON around the blob's base64, up to 128 MiB, without buffering the file in guest memory. |

An API 2 backend is read as before: none of these fields means anything to it.

### Bodies by handle

A backend has 64 MiB of memory, and a messenger takes files of 250 MiB. A blob is a file the host keeps for the backend under `<home>/extension-data/<id>/blobs/`; the backend knows it by a handle, `blob_` followed by 32 hex digits, and never by a path.

| Host call | Request | Answer |
| --- | --- | --- |
| `blob.create` | `name`, `mime` | `handle`, `max_bytes` |
| `blob.write` | `handle`, `offset`, `base64` of at most 2 MiB | `size` |
| `blob.read` | `handle`, `offset`, `limit` of at most 2 MiB | `base64`, `size` |
| `blob.stat` | `handle` | `handle`, `name`, `mime`, `size`, `attached` |
| `blob.release` | `handle` | `ok` |
| `blob.publish` | `handle`, optional `ttl_ms` up to one hour | `path`, `expires_at`: a short-lived public read capability under `/coddy/extensions/<id>/blobs/<token>` |

**Host-call results are wrapped in `data` on the wire.** For example, `blob.create` answers `{"data":{"handle":"blob_..."}}`; read the handle from `data`, not from the top level. The Go SDK unwraps this envelope, so `Client.CreateBlob` returns the handle string directly.

A blob belongs to one package, and every instance of that package may use it: the one that downloaded an attachment and the one that later answers in the same conversation are two instances of one backend. One blob holds at most 512 MiB, one package 2 GiB in at most 64 blobs at a time, and a blob that no call touched for 24 hours is released with its file. The host refuses a write that would cross a cap before writing anything.

The scope is `blobs`.

### Time

| Host call | Request | Answer |
| --- | --- | --- |
| `time.now` | none | `unix_ms`, `iso` |
| `time.sleep` | `ms`, at most 600000 | `cancelled` |

A module on API 3 has the system clock and can sleep by itself, but wazero runs an instance on one thread, so a module that sleeps on its own clock spends that time on the processor. `time.sleep` waits on a timer of the host instead.

### Messenger channels

API 3 adds the `messenger` channel driver for a backend that connects out to a chat platform and stays in a long `channel.serve` call. The loopback Telnet driver is unchanged. A minimal manifest is:

![Messenger extension lifecycle and delivery through the shared session manager](../assets/diagrams/extensions-v3-messenger.png)

```json
{
  "api": 3,
  "id": "max",
  "name": "MAX",
  "version": "1",
  "backend": {"type": "wazero", "entry": "backend.wasm", "abi": 1},
  "permissions": ["channels.serve", "channels.deliver", "net.fetch", "blobs"],
  "contributes": {
    "channels": [{
      "id": "prod",
      "driver": "messenger",
      "features": {"measure": true},
      "limits": {"text_units": 4000, "writes_per_second": 2, "requests_per_second": 30},
      "retry": {"text_ms": [2000, 4000, 8000]}
    }]
  }
}
```

Both channel scopes are required. A messenger has no `listen` address: it makes outbound requests through `net.fetch`, subject to `backend.net`. `coddy serve` runs each enabled contribution as a separate `channel.messenger` subsystem. Before every start it invokes `channel.health` on the backend and requires `{"ok":true}`. It then drains the persistent outbox and starts `channel.serve`. If that call fails or returns while its context is live, the host waits five seconds and starts it again; a new call never overlaps the previous one. Cancelling the subsystem stops the call.

The payload of `channel.serve` contains `channel` (`max/prod` in the example), `driver`, and the resolved `limits`, `features` and `retry`. Defaults for limits are 4000 UTF-16 units, two writes per second per conversation and 30 backend calls per second. Default attachment limits are 50 MiB for a document, 250 MiB for video and 256 MiB for audio. Default text retries wait 2, 4 and 8 seconds.

The backend delivers an incoming message with a host call:

```json
{
  "operation": "channel.deliver",
  "data": {
    "channel": "max/prod",
    "peer": {"user_id": "19527334", "display": "Vladimir", "is_admin": true},
    "message": {"key": "mid.1", "text": "hello", "reply_to": {"key": "mid.0", "text": "earlier text"}}
  }
}
```

A group also carries `peer.chat_id` and `"is_group":true`. The host answers with `turn_id`, `session_id` and `queued`. `turn_id` is stable for the channel, conversation and message key. Among the 256 most recent deliveries of a live runner, a repeated or concurrent delivery of the same key shares the first turn and does not send its answer twice. A direct chat maps to one stable Coddy session per user; a group maps to one per `chat_id`. Sender display name, IDs, group status and admin status are passed to the model as untrusted turn context. In particular, `is_admin` does not grant host permissions.

The host runs the turn without the Telnet path's 30-second limit and sends the resulting answer back through backend operations:

| Operation | Direction and contract |
| --- | --- |
| `channel.send` | `conversation`, `peer`, `key`, `text`, `format`, optional `reply_to`, and `first` / `last` for the pieces of one answer. `format` is `markdown`, `html`, `reasoning`, or empty for plain text; the host normalizes `plain` to an empty value. Answer `{"ok":true,"message_key":"…"}`, or `{"ok":false,"error":{"code":"…","transient":true,"retry_after_ms":3000}}`. |
| `channel.file` | `conversation`, `peer`, `key`, `handle`, `name`, `mime`, `kind`, `size`, optional `caption` and `reply_to`. The backend streams the blob to the platform. A transient file error is retried only with `"replayable":true`, which says repeating cannot duplicate the upload. |
| `channel.edit` | `conversation`, `key`, `text` and `format`, idempotently changing an accepted message. Used for step updates and other in-place cards. |
| `channel.step` | With `features.steps`, a normalized tool call: `turn_id`, `key`, optional `message_key`, and `step{tool_call_id,name,kind,title,status,text,seq,started_at,finished_at}`. Answers with `message_key`. |
| `channel.typing` | The host sends `conversation` and `active:true` at the start of a turn and every `limits.typing_interval_ms` milliseconds (default 4000, range 100 to 60000). It sends `active:false` when the turn ends. |
| `channel.ask` | The host invokes the adapter with `kind`, `ask_id`, `text`, `options`, optional `user_id`, `custom`, `multiple` and `timeout_ms`. The adapter later sends the person's answer through the `channel.answer` host call. |
| `channel.answer` | The adapter sends a host call with the `operation`/`data` envelope. `data` contains `channel`, `ask_id`, `peer` and `choice`, `choices` or `text`. |
| `channel.stop` | The adapter sends a host call with `channel`, `peer` and the incoming `message.key`. The host cancels that turn and returns `stopped`, then sends a visible acknowledgement. |
| `channel.ask_cancel` | The host tells the adapter that a card timed out or was cancelled, so it can remove the keyboard. |
| `channel.command` | The adapter sends a host call with `peer` and `message{key,name,arguments}`. With `features.commands` and the `channels.commands` scope, the host runs a built-in or contributed command and answers with `kind`, `text`, optional `name`, `session_id`, and `options` for a menu. |
| `channel.measure` | With `features.measure`, receives `text` and `format` and answers with `units`, the UTF-16 length after the backend rendered the text. Without it the host measures the source text itself. |
| `channel.health` | Before a service start, answers `{"ok":true}`. As a host call during `channel.serve`, reports the host's `queue`, `inbox`, `last_delivery_at` and `errors`. |
| `channel.admins` | A host call with the `channels.serve` scope. Answers with the current `admins` array from the host-side channel policy, including after a config reload. |
| `channel.admitted` | With `channels.serve`, pass `channel` and `peer`. The host returns `admitted` as a boolean without creating a session or running a turn. |

### Cards and files require manifest opt-in

**Cards and files are disabled unless the channel manifest explicitly enables them.** The adapter's Go code cannot switch these capabilities on by itself:

| Manifest field | What it enables |
| --- | --- |
| `features.files` | Outgoing files through `channel.file`. Without it, an agent file is refused and the person receives a delivery warning. |
| `features.cards` | Interactive cards through `channel.ask`. Both this feature and the corresponding surface are required. |
| `permissions_surface` | Permission requests, together with `features.cards`. Without either switch, `RequestPermission` immediately returns `cancelled` with the reject option, so the agent reports that the action was refused. |
| `questions_surface` | Structured questions, together with `features.cards`. Without either switch, `RequestQuestion` reports that the channel does not support them. |
| `features.edit` | `channel.edit`; a channel without it cannot edit accepted messages. |
| `features.steps` | Structured tool-call progress through `channel.step`. |
| `features.commands` | Built-in and contributed commands through `channel.command`. |
| `features.stream` | Intermediate assistant text before the final answer. |
| `features.reasoning` | Reasoning chunks through the assistant stream. Requires `features.stream` too. |
| `features.typing` | `channel.typing`; no typing indicator is requested without it. |
| `features.measure` | `channel.measure`; without it the host counts UTF-16 units of the source text instead of the backend-rendered form. |

A missing capability combination leaves a warning in the Coddy log with the channel and the exact fields to add. The adapter must also implement the matching SDK interface. In particular, a card-capable adapter implements `Ask` to render the card and handles the later callback or polling event that carries the person's answer:

```json
{
  "driver": "messenger",
  "features": {"files": true, "cards": true, "steps": true, "commands": true, "stream": true, "reasoning": true, "edit": true, "typing": true, "measure": true},
  "permissions_surface": true,
  "questions_surface": true,
  "ask_timeout_ms": 300000
}
```

### A card answer is a separate channel.answer call

**The backend's return value from `channel.ask` is only an acknowledgement that the card was posted. It is not the person's answer and the host does not read a choice from it.** The host waits for the pending `ask_id` until a separate `channel.answer` arrives or the timeout expires. The adapter keeps polling or receiving callbacks after posting the card; when the person acts, it calls `channel.answer` with the same `ask_id` and the answering `peer`:

```json
{
  "operation": "channel.answer",
  "data": {
    "channel": "example/main",
    "ask_id": "ask_9f3c",
    "choice": "allow",
    "peer": {"chat_id": "chat-7", "user_id": "42", "is_group": true}
  }
}
```

Use `choices` for a multiple-choice answer or `text` for a custom written answer. The peer must belong to the card's conversation and, when the request names `user_id`, to that user. An unknown choice, the wrong person or a custom answer that was not offered is rejected without deleting the pending card. `channel.ask_cancel` settles a timed-out or cancelled card; an SDK adapter can implement `AskCancelAdapter` to remove its keyboard. The complete request/response example is in [`sdk/messenger/README.md`](../../sdk/messenger/README.md).

`channel.deliver` may set `"async":true`, which returns `accepted` and `turn_id` before the turn runs. A bounded in-memory inbox executes it in the background and deduplicates retries of the callback. Acceptance is not durable: a process restart can lose a queued turn. A permanent delivery failure produces a visible warning and does not stop `channel.serve`; transient failures use the persistent outbox. Expected command and delivery failures produce a short visible answer instead of silence; internal failures use a generic message and keep the detailed error in the Coddy log. When a backend returns `{"ok":false,"error":{...}}`, the runner returns that error instead of hiding it behind a generic `channel.serve returned` message. `channel.stop` cancels the active turn for `/stop` handling in an adapter, answers `{"ok":true,"stopped":true}` when it found one or `stopped:false` when there was none, and sends a visible acknowledgement through the ordinary delivery path. `stop_text` and `stop_idle_text` in channel settings override the default acknowledgements. A completed cancellation also writes one structured `interrupted_turn` record after the cancelled turn: the next model request is told not to resume the old request, while the web UI renders a system notice rather than a user bubble. Cancelling a turn leaves already-running background tasks under their own lifecycle; a task stopped explicitly is not allowed to wake the agent. `channel.answer` applies only the answer from the same conversation and, when named, the same user; late or invalid answers do not erase the pending card. `permissions_surface` and `questions_surface` opt in to permission and question cards, `ask_timeout_ms` bounds the wait. Incoming `message.attachments` and `reply_to.attachments` are read as blobs, checked against the manifest limits before reading, saved with unique names, and images reach the model as `ImageParts`. Agent files are collected from tool-image assets, generated images and `share_file` artifacts, sent through `channel.file`, and a failed file produces a visible warning instead of silence. UI-only `<coddy_file .../>` placement markers are removed by the host before measuring or sending any messenger text; the artifacts themselves still go through `channel.file`.

`workspace` and `workspaces` are optional workspace promises for the whole channel or a specific group chat. The path must be absolute: a relative path is refused before session creation. The directory must exist, and an existing session in a different directory is refused with both paths named. `webhook` declares generic `hmac-sha256` or `jwt-hs256` verification. The public endpoint is `POST /coddy/channels/<extension>/<channel>/webhook`; the host verifies the signature or JWT using the declared environment secret before invoking the backend. HMAC covers the raw body; a JWT bearer token authenticates the token and does not sign the body. Use TLS to protect the request in transit. Webhook bodies are capped at 2 MiB and travel as inline base64 after signature verification, and `blob.publish` gives URL-based messengers a short-lived public read capability served as an attachment with a sandboxing CSP.

The host cuts an answer to the measured limit, writes no faster than the declared rates, retries transient failures and uses the same `key` on every attempt. SDK adapter errors are permanent unless a `Failure` has `Transient: true`; the SDK marks host `network_error` failures transient. A transient failure after the retry budget parks each unsent piece under its own key in `<home>/extension-data/<extension>/channel-<channel>-outbox.json`; attachments have immutable snapshots beside it. The outbox holds at most 50 answers for 24 hours and tries a parked answer at most five times. The acknowledgement of the incoming message has `"queued":true` when its answer is parked.

### Tool steps and intermediate assistant messages

`channel.step` gives the adapter a state, not an instruction to post another message. A `tool_call_id` identifies the card, `seq` orders its states, and `message_key` links the next update to the accepted platform message. Duplicate or older states are acknowledged without another send, and a terminal `completed`, `failed` or `cancelled` state cannot regress. The host stores this relation in `<home>/extension-data/<extension>/channel-<channel>-steps.json`. A pending outbox keeps only the newest state of each call, so an undelivered `in_progress` can be replaced by `completed`. `/stop` settles unfinished calls as `cancelled` and suppresses late drafts.

With `features.stream`, ordinary assistant text is buffered by `MessageID` and delivered through `channel.send` after a tool boundary, a 700 ms quiet interval or the end of the turn. An empty `MessageID` uses the stable per-turn stream id `turn`. The final answer contains only text not already delivered; a failed stream publication remains pending for this final fallback. `features.reasoning` additionally allows `ContentTypeReasoning`; it is sent with the `reasoning` format so the adapter can mark it, and it never silently appears in the final answer. A channel without `edit` can use append-only steps and stream messages.

### Commands and session rebinding

The host answers `/help` and `/start` without calling the model. `channel.command` is the host-call counterpart of backend `command.run`. Built-in `/clear`, `/resume`, `/history`, `/context`, `/model`, `/mcp` and `/goal` use the session manager directly, while settings commands continue through the existing parser and turn pipeline. `/stop` stays on the adapter's immediate path. A result with `kind:"options"` and `name:"model"` or `name:"resume"` describes a menu: the adapter renders the options, returns the selection through another `channel.command`, and applies no command twice for the same callback. A result with `kind:"prompt"` is enqueued under `<message.key>:prompt`; the host immediately returns `kind:"answer"` with empty text and delivers the turn through the usual backend operations. The adapter therefore returns to polling or callback handling while the turn waits for a permission or question answer.

`/clear` starts a new session and keeps the old one. By default `/resume [id/title]` searches this chat's sessions. List ids from `admins` in `resume_all` to let those administrators search and open any server session. The channel list applies only to direct messages. Each group needs its own `chats.<id>.resume_all` list. Group members can see titles and replies. The host saves the selection in `<home>/extension-data/<extension>/channel-<channel>-sessions.json`. Revoking access returns the user to the chat's own session. The host checks the workspace and refuses to switch while either session has an active turn. See [examples and reply templates](messenger-extensions.md#commands-and-session-rebinding).

Access is decided by the host in `extensions.channels`, not by `Peer.is_admin`:

```yaml
extensions:
  channels:
    max/prod:
      admins: ["19527334"]
      resume_all: ["19527334"]
      default_access: allow
      require_workspace: true
      chats:
        "-82335173335206":
          access: admins
          users: ["19527335"]
          workspace: /srv/coddy/group
          presentation:
            steps: false
            narrative: false
            cards: false
            reasoning: false
```

`default_access: deny` requires an explicit allowed chat (or an administrator in a direct conversation), while `default_access: admins` allows only administrators. A group may use `access: admins` for the same restriction or `users` as an additional allowlist; non-empty `users` also narrows `access: allow` to those people plus administrators. Administrators get the channel's full tools. Other admitted users in groups and direct chats get only workspace-read tools and questions, with paths confined to the workspace; they cannot approve privileged actions themselves. `require_workspace: true` refuses a group without an effective workspace instead of falling back to the daemon's working directory. Numeric and negative chat ids work in `config_set` paths without quoting.

Access checks cover incoming messages, commands and `/stop`, not only configuration-changing commands. `/model`, `/mcp`, `/history`, `/resume` and `/clear` additionally require an administrator id. `workspace` must be absolute and overrides the channel's workspace promise for that group. The optional `presentation` block narrows output independently for each group: `steps` controls tool cards and command/path details, `narrative` controls intermediate assistant text, `cards` controls structured-question cards in that chat, and `reasoning` controls reasoning output. Omitted fields preserve the channel's existing behavior. Group permission requests go to every administrator's direct conversation even when `cards` is false for the group; the first answer settles the request and cancels the other cards. A short notice in the group says that approval was requested. Direct-chat permission refusals carry an explicit reason instead of claiming that the person rejected them.

`contributes.commands` supplies custom commands through the same dispatcher. `message` becomes a local answer, `prompt` runs a normal session turn through the existing send boundary, and `mode` changes the session mode. All contributed commands require an administrator from the host policy. Contributed commands cannot replace built-ins and remain subject to their manifest scopes.

For mirroring, the channel remembers its session-to-chat binding and sends final answers started in the web UI or another surface once, after a short settling window, with its own idempotent key. `coddy serve --daemon` runs every channel under the existing dispatcher; `status`, `stop` and `restart` manage it, and the Linux systemd and Windows Service integrations use the same subsystem.

The reusable Go SDK lives in `sdk/messenger`; independent example packages for MAX, Yandex Messenger, VK Teams, Viber, eXpress (Bot API and BotX), `express-botx`, Bitrix24 and the custom `command-example` live in the companion [`coddy-extentions`](https://github.com/coddy-project/coddy-extentions/tree/main/messenger-extensions) repository. Their adapters are separate WASM packages: adding or updating a messenger does not require a Coddy core change.

### Scopes of API 3

| Scope | Grants |
| --- | --- |
| `channels.serve` | `time.now`, `time.sleep`, `channel.health`, `channel.admitted` and `channel.admins`; required by a messenger channel service. |
| `channels.deliver` | `channel.deliver`: an incoming messenger message entering its Coddy session. Required by a messenger channel. |
| `channels.commands` | `channel.command`: built-in and contributed commands from a messenger adapter. |
| `blobs` | The `blob.*` calls. |
| `crypto.hmac` | HMAC-SHA256 with a declared environment secret and hex/base64 encodings. The key never enters the guest. |

`channel.ask` and `channel.file` are operation names, not permission scopes. A typical messenger declares `channels.serve`, `channels.deliver`, `channels.commands`, `blobs`, `kv` and `net.fetch` as needed. An unknown scope is refused at installation with the complete allowed-scope list in the error.

A package on API 1 or 2 that declares one of them is refused at installation, and a host call of API 3 is refused to a package on API 2 whatever scopes it holds. Every capability of API v2 - tools, modes, commands, mentions, events, schedules, prompt context and message transformation - works for a package on API 3 unchanged.

## Extensions API v4

Set `"api": 4` for synchronous WASM hooks, editor execution and context attached to one submission. API 1 through 3 packages continue to work. If `api` exceeds 5, installation reports the requested API and the supported range. The web client also checks the API before loading styles, themes or JavaScript from a newer server. The UI SDK keeps `coddy.api` at `1`. Use `required_features` to check specific capabilities.

### Workspace and submission context

- `await coddy.workspace.current()` returns the session's workspace context or the folder selected for a new chat. `listRecent()` returns this browser's recent folders. `lastSession()` returns the most recently updated unarchived root session in that exact folder or `null`.
- `pickFolder()` opens the folder picker and returns the path or `null` on cancel. `open(path)` checks the folder and opens a new chat there. `bind(path)` pins new chats in this window to the folder until the extension unloads. A linked checkout keeps its own path. Existing sessions keep their own folders. A send from a bound window fails on a workspace mismatch. This preference does not sandbox the browser or restrict other API clients.
- `relativize(paths)` returns slash-separated paths in the same order. All paths must exist inside the workspace after link resolution.

The embedding editor supplies `window.myEditorAdapter` in this example. Bundle the adapter with your extension or provide it through the IDE's own bridge.

```json
{
  "api": 4,
  "id": "editor",
  "name": "Editor",
  "version": "1.0.0",
  "ui": { "entry": "main.js" },
  "permissions": ["context.submit", "tools.execute"],
  "required_features": ["workspace.api", "composer.submit", "ide.editor"],
  "contributes": {
    "tool_executors": [
      { "id": "native", "tools": ["write", "edit", "apply_patch"], "handler": "editor", "timeout_ms": 60000 }
    ]
  }
}
```

```js
export async function activate(coddy) {
  const editor = window.myEditorAdapter
  if (!editor) return
  await coddy.workspace.bind(editor.workspace)
  coddy.composer.beforeSubmit(async ({ workspace, signal, attachContext }) => {
    if (workspace !== editor.workspace) return
    const text = await editor.selection(signal)
    if (text) attachContext(text)
  })
  const registration = coddy.ide.registerEditor("native", editor)
  return () => registration.remove()
}
```

`beforeSubmit` runs for the composer and `coddy.sessions.send`. It receives `sessionId`, `workspace`, `text`, `signal` and `attachContext`. A thrown error cancels submission. Context travels in the same request as the prompt, reaches the model in the ephemeral turn context and stays out of stored messages. Limit each contribution to 32 KiB and the combined encoded sections to 64 KiB. Only attach text the user intended to share with the provider.

### Editor execution

`registerEditor` accepts one adapter per window. Its `workspace` is the absolute session folder. The adapter implements these operations.

- `readDocument(path)` returns `{text, version, dirty, exists}`, including for a new file. Coddy computes `preview.path`, `before`, `after` and a disk version using its file tools. Files over 1 MiB, binary files and paths that cannot be previewed stay with local tools.
- `showDiff(edit)` opens native review and returns `"accept"` or `"reject"`. The SDK compares the document with the preview and rechecks the document version after review. Dirty or changed documents stop the edit.
- `applyEdit(edit)` must check `expectedVersion`, the workspace, `signal` and `deadline` immediately before changing the document, then save `preview.after` in one native `undoGroup`. `registration.undo(group)` calls the adapter's `undo(group)`. The IDE owns its undo stack.
- For a declared `read`, optional `read(call, signal)` returns the tool output from the editor, respecting the requested range. Without this method Coddy reads locally.

Only the submitting client receives the call. A decline before execution permits local dispatch. Rejection, a conflict, a lost reply or an uncertain save ends the call without repeating it locally. Subagents do not use the editor.

### WASM hooks

Declare `hooks.run` and a backend. Add `{"event":"FirstPrompt","handler":"context.first","fail_closed":true,"timeout_seconds":5}` to `contributes.hooks`. The handler names the WASM operation. Its payload and JSON answer follow the [hook contract](hooks.md), including `matcher`, `updatedInput`, `additionalContext` and decision priority. The agent runs file hooks first and extension hooks in declaration order. The global hook switch applies.

A WASM `PreToolUse` hook needs `permissions.decide` to approve a call. Without it, the hook can still deny the call or request a prompt. An approval does not carry over to arguments rewritten by a later hook.

For `ToolExecute` also declare `tools.execute`. Alternatively, declare a `tool_executors` entry with a WASM operation as `handler` in place of `editor` and grant `tools.execute`. A handler can answer `{"hookSpecificOutput":{"hookEventName":"ToolExecute","handled":true,"toolResult":"done"}}` after the permission check. Return `{}` only if no action was taken. Executor failures block local execution. The ordinary post-call hooks and output limits apply.

With `workspace.read`, a WASM `ToolExecute` handler also receives `preview` for supported file edits. An executor may use `{"status":"handled","output":"done"}`, `{"status":"declined"}`, `{"status":"error","error":"conflict"}` or `{"status":"unknown_outcome"}` instead of a hook answer. Only decline before taking any action.

### Run the API 4 examples

Follow the [setup instructions](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/README.md) to check out `coddy-extentions` and the matching Coddy SDK side by side. From the root of `coddy-extentions`, run `python api-v4/build.py`. Unpack `build/coddy-v4-examples.zip`. Install an inner ZIP in Settings > Extensions or review the generated `product.json` and [install the profile](product-profiles.md). The profile enables Workbench, Code and Cowork, FoxxyCode API and Review Desk.

In Review, click **Add #review** and send a message. The prefix adds a checklist to this request in the startup folder, even if another tab is active. When FoxxyCode API is enabled, Review Desk also passes the marked text to its WASM method and includes the SHA-256 digest. Send the next message without the prefix to skip both.

![Review Desk with a marked request](../assets/extensions/review-desk-composer-dark-1280.png)

The [example guide](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/README.md) covers six separate packages under `optional/`. Provider Studio customizes the provider list and setup fields. Project Desk combines project navigation with Code and Chat. Policy Lab demonstrates permission overrides and a preview without saving. Test it in a disposable folder. Editor Review needs an IDE bridge for native review and undo. Notice Inbox stores notification text in local extension storage.

### Provider catalog and onboarding

[Provider Studio](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/provider-studio/main.js) registers a gateway with a native OpenAI or Anthropic transport. Install `optional/provider-studio.zip` and restart onboarding from Settings > Appearance. Declare `providers.register.v1` and `onboarding.providers.v1` in `required_features`. The web and desktop UI share this catalog.

```js
const preset = coddy.providers.register({
  id: "studio", label: "Studio Local", description: "Local inference server",
  type: "openai", apiBase: "http://127.0.0.1:11434/v1", model: "qwen3:8b"
})
coddy.providers.configureList({ id: "priority", order: ["studio"] })
coddy.onboarding.configure({
  id: "setup", only: ["studio", "compatible"], order: ["studio"],
  fields: { studio: { apiKey: { hidden: true }, model: { required: true } } }
})
coddy.onboarding.registerField({
  id: "layout", provider: "studio", type: "select", label: "Starting view",
  options: ["Code", "Chat"]
})
```

- All four methods require API 4 and `ui.alter`. Registering a preset or extra field also requires `config.write`. Each returns a handle with `remove()`. Unloading removes the contributions. Saved connections stay in the configuration.
- `providers.register` adds a template in Settings and a card in onboarding. Use a unique lowercase ID, `openai` or `anthropic`, an HTTP(S) endpoint without credentials, query or fragment, and a model ID relative to the provider. Optional `multimodal` and `maxContextTokens` supply model defaults. Coddy handles model discovery, proxy settings, keys and requests. A saved name with a different endpoint or protocol blocks setup. Use `providers.upsert` for a direct configuration write.
- `providers.configureList` controls saved names and templates in Settings. `onboarding.configure` controls cards by preset ID. `only` limits the list, `hide` excludes entries and `order` moves names to the front. Other rows keep their relative order. If no cards remain, the picker falls back to the built-in catalog. The underlying configuration and `providers.list()` stay intact.
- `fields` maps card IDs to `apiKey`, `apiBase`, `proxy` and `model` controls. Set `label` and `placeholder`, or `hidden` or `required` where applicable. A custom endpoint stays visible and fixed. The compatible card accepts a typed URL. Only OpenAI and Anthropic transports support hiding or requiring a key. The host keeps its sign-in flow for account providers. Hiding the proxy preserves a saved proxy.
- `registerField` accepts `text`, `select` with string `options` or `boolean`. Use `default` for an initial value and `required` for nonempty text. Omit `provider` to show a field on every card. Save writes active fields into `extension_values.<owner>` in the same validated transaction. Use these fields for non-secret preferences only.

![Provider Studio setup](../assets/extensions/provider-studio-setup-dark-1280.png)
![Provider Studio on a phone](../assets/extensions/provider-studio-setup-dark-390.png)

### Foxxy Context Optimizer

Install [Foxxy Context Optimizer](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/foxxy-context-optimizer/main.js) from `optional/foxxy-context-optimizer.zip` by itself or with Project Desk. The extension selects a short Agent prompt for Chat and `#chat`, a read-only profile for `#lookup` and lazy tool discovery for Code. Prefixes stay in the message. Disable the extension and reload to restore the default catalog and prompt.

Declare `context.policy.v1` in `required_features` and grant `context.manage`. A composer callback also needs `context.submit` and `composer.submit`. This example sets defaults and narrows individual sends.

```js
coddy.tools.configureCatalog({
  strategy: "lazy", alwaysInclude: ["read", "grep", "glob"], discoveryTool: "tool_search"
})
coddy.tools.describe("read", { description: "Read a file by path.", compactSchema: true })
coddy.prompts.registerProfile({
  id: "light-chat", inherit: false, system: "Answer without tools.",
  includeSkills: false, includeToolInstructions: false
})
coddy.composer.beforeSubmit(ctx => {
  if (ctx.workspaceTab === "project-desk/chat" || ctx.text.startsWith("#chat ")) {
    ctx.tools.disableAll()
    ctx.setPromptProfile("light-chat")
  } else if (ctx.text.startsWith("#lookup ")) {
    ctx.tools.allowOnly(["read", "grep", "glob"])
  }
})
```

Registrations return a handle with `remove()` and expire on unload. Use `ctx.tools.configureCatalog({strategy:"eager"})` to send all permitted schemas for one turn. In lazy mode the model can call `tool_search` with `{query:"print_tree"}` or a keyword. An exact name or up to five matches appear on the next step. This can add a model call and change cache reuse. If a real tool owns that name or the active policy excludes search, Coddy sends the permitted catalog immediately. Compact schemas omit annotations. Execution still uses the original definitions and permission checks.

The built-in Agent template supports `inherit:false` to replace its working guidance. Project rules and host context remain. The other modes and operator templates keep their instructions. Coddy appends the profile's `system` text literally. The server checks each enabled extension's digest and intersects tool lists with mode, tab and workspace limits. Only one catalog, one profile and one description per tool can apply. Conflicts reject the send. Limits per request are 16 owners, 64 KiB of policies and 256 descriptions. Each list holds up to 256 tool names. Profile text can use 8192 bytes and each description 1024 bytes.

Open **Context** after a reply. With `sessions.read`, await `coddy.context.breakdown()` for the latest context, `coddy.tools.estimateTokens()` for its tool and MCP estimate and `coddy.context.cacheStats()` for cumulative usage. Each accepts a session ID and returns `null` if no statistics are available. Providers may omit cached input. `await coddy.context.estimate(text)` uses Coddy's local estimate. The screenshot uses a local test provider.

![Tool discovery and context estimates](../assets/extensions/foxxy-context-optimizer-dark-1280.png)

### Project Desk

Install [Project Desk](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/project-desk/main.js) from `optional/project-desk.zip` on its own. Search by folder or chat title on the current page. Each page holds up to 80 conversations. The list also includes pinned chats and recent folders. Select **Code** or **Chat** and use **+** beside a folder to start a conversation there. Code inherits the host's tools. Chat offers the model no tools. On a fresh start, **Code** is selected. The project list replaces the desktop rail. At the end of Projects, **Settings** opens the host settings and **Show Coddy navigation** brings back the rail and product tab.

The center keeps Coddy's chat and composer. Use **Hide details** or **Show details** on the left to toggle the right panel. Expand **Session info**, check background tasks or preview one of the first 100 changed files. **Review changes** opens the full list. On narrow screens, expand either panel above the chat.

![Code with projects and session details](../assets/extensions/project-desk-code-dark-1280.png)
![Searching the project list on a phone](../assets/extensions/project-desk-search-dark-390.png)

### Workspace tabs

An API 4 extension can add tabs above the chat. Each tab has a folder, a history filter and an optional list of agent tools. Declare `workspace.tabs.v1` in `required_features` and grant `ui.page`, `workspace.switch` and `sessions.read`. Pass absolute paths on the server. Use the paths from `coddy.workspace.pickFolder()` or `listRecent()`.

```js
const code = coddy.tabs.register({
  id: "code",
  title: "Code",
  workspace: "/srv/studio",
  tools: ["read", "edit", "write", "run_command"]
})
const cowork = coddy.tabs.register({
  id: "cowork",
  title: "Cowork",
  workspace: "/srv/research",
  tools: ["read", "glob", "grep", "websearch"]
})

await cowork.activate()
const chats = await cowork.listSessions({ limit: 20 })
if (chats.length) await cowork.openSession(chats[0].id)
```

With API 4, `ui.alter` and the `ui.navigation.v1` feature, an extension can hide either part of the native navigation. Both flags default to `false`.

```js
const navigation = coddy.ui.configureNavigation({
  hideRail: true,
  hideDefaultTab: true
})
function restoreNavigation() {
  navigation.remove()
}
```

`hideRail` hides the desktop side rail. The top bar on narrow screens and the swarm relay's navigation stay available. `hideDefaultTab` hides the product tab while the extension has at least one registered tab. The first matching tab in registration order becomes the default on a fresh start. Existing sessions and drafts retain their bindings. Each call replaces that extension's preferences. Removing the handle or unloading the extension releases only its own preferences. Other extensions can still request the same changes.

The [Code and Cowork example](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/workspace-tabs/main.js) starts with the current folder and another recent folder if available. Pick a folder for either tab in the Extensions menu. The example saves those choices in `extension_values.workspace-tabs`. A distribution can set `code` and `cowork` there in advance.

![Cowork with the Research folder selected](../assets/extensions/workspace-tabs-cowork-dark-1280.png)
![Code with the Studio folder on a phone](../assets/extensions/workspace-tabs-code-dark-390.png)

- `activate()` returns to the last chat viewed in that tab. On first activation it opens the first row in History or an empty composer. `newSession()` opens a fresh composer. `createSession()` returns a server session ID without navigating. Pass it to `coddy.sessions.send` with `sessions.prompt`. Empty chats enter History on their first message.
- `listSessions({ offset, limit, archive })` filters by folder and the key `extension-id/tab-id` before paging. `openSession(id)` checks both. Two tabs can share a folder while keeping their own chats and drafts. The product tab gives access to all history.
- `coddy.tabs.list()` and `current()` return registered tabs and the current tab, respectively. `activate(key)` selects one, `activate(null)` returns to the product tab and `onDidChange(fn)` subscribes to switches. Use `remove()` on the subscription or registration to release it. Unloading the extension removes its tabs and leaves saved chats intact.
- A session keeps the tab key and tool list it started with across restarts. Supply up to 256 exact names of built-in, extension or MCP tools. Omit `tools` to follow the host or pass `[]` to offer none. The server filters the model's tools and checks calls before execution. Mode, toolset, approvals and other restrictions still apply. Changes affect new chats. Tabs share the Coddy server, user credentials and OS permissions. A folder selects a working directory and does not sandbox commands or isolate secrets.

### API namespaces

An API 4 UI extension can publish a named group of methods in the current window. Add `api.namespaces.v1` to `required_features`. The registry leaves `window` and `coddy` intact. A package that only aliases SDK methods needs no backend.

```js
export function activate(coddy) {
  const { api: foxxycode, remove } = coddy.namespaces.register("foxxycode", {
    "workspace.current": { alias: "coddy.workspace.current" },
    "projects.recent": { alias: "workspace.listRecent" },
    "crypto.sha256": { wasm: "sha256" },
  })
  return remove
}
```

An alias runs on the caller's SDK. It preserves arguments, return values and the caller's permissions. The `coddy.` prefix is optional. Use 1-128 methods per registration and up to eight segments per method. Start each name with a lowercase ASCII letter and use up to 64 letters, digits or underscores. Coddy rejects duplicate namespaces, conflicting paths such as `a` and `a.b`, prototype names, `then` and the namespace `coddy`.

For WASM, also require `api.methods.v1`, declare a backend, add `api.publish` to `permissions` and set `"contributes": {"api_methods": [{"name": "sha256"}]}`. Declare up to 64 methods. The guest receives operation `api.call` with `payload` equal to `{"method":"sha256","args":["abc"]}` and returns one JSON value. A method can call the host only through its own `uses` list, a subset of the provider's permissions. An empty or omitted list grants no host calls. Validate all arguments in the guest. Anyone with access to the Coddy API can call a published method while the package is enabled, even after the UI removes a namespace.

Another extension can wait for the provider during parallel activation. Pin the owner ID and optionally the package `sha256`. The default timeout is 3000 ms. Pass `timeoutMs` to set 1-60000 ms.

```js
const foxxycode = await coddy.namespaces.waitFor("foxxycode", {
  owner: "foxxycode-api",
})
const workspace = await foxxycode.workspace.current()
const digest = await foxxycode.crypto.sha256("abc")
```

`get(name, options)` returns immediately with the API or `undefined`. A pin mismatch fails both lookups. `list()` returns names, owners, digests and method paths. TypeScript infers the registered alias signatures. Consumers can supply their shared interface to `waitFor<T>` or `get<T>`. Calling `remove()` or unloading the provider invalidates existing references. Unloading either side aborts pending WASM requests.

Build the [FoxxyCode example](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/foxxycode-api/main.js) with its [Go backend](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/foxxycode-api/main_wasip1.go), then install and enable the ZIP in Settings. It exposes six workspace methods and hashes UTF-8 text.

```sh
cd api-v4/foxxycode-api
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -buildmode=c-shared -ldflags="-s -w" -o backend.wasm .
zip foxxycode-api.zip manifest.json main.js backend.wasm
```

### Permission interception

Both events require API 4, a WASM backend, `hooks.run` and `permissions.decide`. Register the handlers in `contributes.hooks` for the tools you need. Trusted hook files accept the same events.

```json
[
  {"event":"PrePermissionDecision","matcher":"run_command|write","handler":"policy.before","fail_closed":true},
  {"event":"PostPermissionDecision","matcher":"run_command","handler":"policy.after","fail_closed":true}
]
```

The first event receives the arguments after `PreToolUse`, `permission_mode`, `requires_prompt` and `model_check`. A planned check also names `decision_model`. Return `{}` for the ordinary flow. An explicit decision settles this call before contacting the model. The second event runs only after a check was attempted. It also receives `verdict` (`safe`, `unsafe` or `unknown`) and `reason`.

Return `{"decision":"ask"}` to require a person even in bypass mode. Returning `{"decision":"bypass"}` approves this operation without a dialog, even after an unsafe verdict or a failed check. Grant this authority only to trusted extensions. Within each phase `deny` takes priority over `ask`, then `bypass`. The existing `hookSpecificOutput.permissionDecision` works too. Neither event changes arguments or the session mode. Explicit `PreToolUse` decisions, previously approved calls on resume, mandatory file transfers and `AskAlways` turns skip these handlers.

[Product profiles](product-profiles.md) bundle extensions and branding. Read the public profile from the optional `product` field of `await coddy.host.info()`.

### Declarative UI slots

For a searchable side panel, pass `search: { placeholder, empty }` to `registerSlot`. Coddy filters the loaded group titles and button labels locally. A group can expose a plus button with `create: { label, run }`. The label names the action for screen readers. Buttons and groups accept an optional `icon` from the [slot icon list](../../external/ui/src/ui/extensions/slots.ts).

Add `ui.slots.v1` to `required_features` and request `ui.page`. The [Workbench example](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/workbench/main.js) groups recent sessions by project, opens a changed file in a read-only tab and keeps the chat and permission prompts in Coddy. Zip `main.js` and `manifest.json` at the archive root to try it.

```js
const tools = coddy.ui.registerSlot({
  id: "tools",
  slot: "workspace.right",
  title: "Tools",
  view: ctx => [
    { type: "text", text: ctx.title },
    { type: "button", label: "Files", action: "files" },
    { type: "button", label: "Tasks", detail: String(ctx.runningTasks), action: "tasks" }
  ]
})
```

`coddy.ui.slots` lists the available positions. Pick a name instead of looking up a DOM element. Coddy renders the controls and handles themes, resizing and narrow screens.

- `workspace.left` and `workspace.right` group contributions into tabs. `width` suggests a desktop width from 180 to 900 pixels. Use `workspace.header` and `workspace.footer` for rows around the central column.
- `chat.header`, `chat.after` and `composer.before` place controls above the transcript, below it and above the input.
- `home.welcome` replaces the empty chat heading and requires `ui.alter`. Returning `[]` hides a contribution. If all welcome views fail or return nothing, the original heading stays.

`view` runs synchronously with a read-only snapshot of the session, workspace, branch, generation state, running task count and changes. Request `workspace.read` for `changes` and `file` previews. Use a workspace-relative path in an active session. Return `text`, `button`, `group`, `progress`, `code` or `file` items. A button can call a function, open a session with `{session: id}`, select one of your tabs with `{tab: id}` or invoke `newChat`, `history`, `settings`, `files`, `terminal`, `tasks` or `edits`. Use `tools.update({view})` after an asynchronous read and `tools.remove()` to unregister. Coddy removes slots on unload.

![Projects, chat and file preview](../assets/extensions/workbench-preview-dark-1280.png)
![Collapsed panels on a phone](../assets/extensions/workbench-preview-dark-390.png)

### Messenger notices

An API 4 messenger can set `features.notice` to `true` in its `contributes.channels` entry and implement `channel.notice` alongside `channel.send`. Keep `channels.serve` and `channels.deliver`. Both sources are off by default. Configure each channel separately in `config.yaml`.

```yaml
extensions:
  channels:
    "example/prod":
      background_notices: true
      scheduler_notices:
        - job: daily
          user_id: "42"
```

A route without `workspace` matches a user job. For a project job supply its absolute `workspace`. Set `chat_id` for a group and `target_id` for a specific destination. Coddy checks access and workspace restrictions again before retrying. Background notifications go to the bound owner of the session and contain the task label and status. Scheduler reports use the final answer or the run status.

`channel.notice` carries the usual message fields plus `kind` (`scheduler.report` or `background.completed`), `title`, `idempotency_key` and optional `attachments` with `key`, `name` and `mime`. With `features.files`, Coddy sends the bytes separately through `channel.file`. Ordinary rate limits, retries and the persistent outbox apply. Coddy remembers the last 4096 accepted or queued notices per channel. Each destination (`target_id`) in a conversation gets a separate notice ID. All pieces of the same report share that ID. Deduplicate each piece by `key` in the adapter too, since Coddy may restart between remote acceptance and recording the receipt.

## Gaps for alternative interfaces

An alternative interface built as an extension - the `ok-coddy` panel after the coddy-duck-prototype - draws its own surfaces, reads the theme layer, observes the live stream, and reaches the network, the configuration and the hook slots. What the API still owes such an interface is listed below by area. Every item marks where the work lands: **frontend** is the SPA layer of the SDK (wrappers, placements and registries over routes the server already serves), and **host** is Go and server work. Most of the conversation surface is frontend: the endpoints exist and the SPA already calls them.

### Conversation and sessions

These seven ship as `coddy.sessions` in this build; the entries below name what each one gives.

- **Send a prompt into a session** - a message or a file to the conversation feed (`sessions.prompt` of the specification) - frontend;
- **Read a transcript** - paged messages, tool calls and usage (`sessions.read`) - frontend;
- **Live messages, decoded** - a subscription that hands message rows as they stream, instead of raw frames the extension parses alone - frontend;
- **Stop, rewind and resume a turn** - frontend;
- **Create, open and delete sessions** - with `coddy.nav` below - frontend;
- **Session settings** - model, reasoning, mode: read and set - frontend;
- **Session state** - turn active, queued, a permission or question pending, for custom lists and badges - frontend.

### Composer

These ship as `coddy.composer`, targeted `registerComposerControl` placement, `resetComposerControls`, experimental `alterControls`, and the fine `composer` / `composer.model` / `composer.send` anchors.

- **`registerComposerControl` and chips** - buttons and selects in the composer's action rows (section 11 of the specification) - frontend;
- **Fine anchors** - `composer`, `composer.model`, `composer.send` beside the one `composer.actions` - frontend;
- **Draft control** - insert text and files, intercept paste and drop - frontend;
- **The composer's model, reasoning and mode** - read and set - frontend;
- **Targeted placement and full takeover** - `after`/`before` keeps unrelated controls in place, while `resetComposerControls()` is explicit; freeform `coddy.experimental.ui.alterControls` remains experimental - frontend.

### Navigation and surfaces

These ship as `coddy.nav`, `coddy.chat`, `openModal`/`openOverlay`, `takeOverShell` and the session writes. Surfaces at once mean one panel plus modals and overlays. Parsed activity, generation rate and usage feed the header and statusline anchors.

- **`coddy.nav`** - `openSession`, `openScreen`, `currentRoute`; the hash router is there - frontend;
- **`coddy.ui.openModal` and `openOverlay`** - modals, toasts, an always-on-top pet - frontend;
- **Several surfaces at once** - one panel and one page dialog are open at a time - frontend;
- **Shell takeover** - a true alternative interface replaces the app instead of drawing over it; the host must hand out its root and lifecycle - host;
- **Chat header and statusline data** - parsed activity, tokens per second and usage ship as `coddy.chat.status()` - frontend;
- **The session list beyond filtering** - pins, tags, rename, grouping, archive actions - frontend.

### Tools, agents and background work

Reading, stopping and clearing tasks and answering permission prompts ship as `coddy.tasks` and `coddy.chat.answerPermission`; an agent's own tools, spawning a subagent and handling a call from the interface stay with the host.

- **Own agent tools** (`contributes.tools[]` with execution in the ReAct loop) - ship in the v2 WASM backend;
- **A say in tool execution** - allow, deny or handle a call from the UI, the browser side of the PreToolUse `handled` outcome - host;
- **Subagents** - spawn, observe, approve - host;
- **Background tasks as an API** - list, stop, read output - frontend.

### Events and lifecycle

Surface openings and closings, window focus, unloading and the configuration swap ship as the `surfaceChanged`, `overlaysChanged`, `focusChanged`, `beforeUnload` and `configReloaded` events. Backend session, turn, tool, permission and question events ship on the extension event stream, and assistant text has a synchronous transform path.

- **The host event set** (`session.created`, `turn.started`, `tool.finished`, `question.asked`, ...) ships through backend subscriptions - host;
- **Synchronous hooks with a decision**, including `handled` on `ToolExecute`, ship in API 4;
- **Surface events** - opened, closed, focus and beforeunload ship; `beforeUnload` is observational and cannot cancel the unload - frontend.

### Settings and configuration

Targeted row renames, experimental tab-list and row alters, both catalogs and the configuration subscription ship as `coddy.settings.renameRow`, `coddy.experimental.settings.alterSections`, `alterRows`, `coddy.models.list()`, `coddy.providers` and the `configReloaded` event; declarative `registerBlock` contributions join the same plan.

- **Settings changes** - targeted `renameRow` preserves the host's order; whole-list section and row transforms are experimental (`ui.alter`) - frontend;
- **Complex field types** - lists and objects in the settings form - frontend, plus host persistence for non-scalar values;
- **Secrets** - a write-only store for keys; the configuration is ordinary readable configuration today - host;
- **The model and provider catalog** - both ship as `coddy.models.list()` and `coddy.providers` - frontend;
- **A `config.reloaded` subscription** - ships as the `configReloaded` event, which the shared stream's `config_reloaded` server event feeds.

### Network

Direct browser streaming and WebSocket ship as `coddy.net.browserFetch` and `coddy.net.webSocket`; only server-proxied streaming and per-call proxy routing remain on the host.

- **Streaming `net.fetch`** - SSE and chunked reads through the server proxy, which buffers 8 MiB for 30 seconds today - host; `browserFetch` streams directly where browser CORS allows - frontend;
- **WebSocket** - ships as the browser-native, lifetime-bound `coddy.net.webSocket` - frontend;
- **Per-call proxy routing** - through a provider's proxy or the corporate one - host.

### Theme and drawing

Token contract version `1` pins both the keys `theme.tokens()` returns and the names `theme.override()` accepts. Manifest styles preload before the first app render without waiting for activation, and manifest themes join the Appearance swatches with Coddy System (`coddy-system`) as the fallback on revocation.

- **Pre-paint** - the CSS-only preloader installs `ui.styles` and legacy `ui.compat_styles` before the first commit - frontend;
- **Manifest themes** (`themes[]` of the specification) - parsed in the SPA, added to the switcher and loaded on selection; install-time Go validation remains - frontend;
- **A frozen token contract** - the versioned shape and override allow-list ship - frontend.

### Trust

- **Enforcement of `permissions`** - backend host calls check scopes and per-tool `uses`; the same-origin JavaScript UI remains outside that boundary - host;
- **Revocation without a reload** - frontend for the cooperative part, host for isolation;
- **Sandboxed rendering** - the specification's later iframe option - frontend architecture.

### Platforms

- **The IDE action bridge** (`ide.actions`) - open a file, a terminal, a notification in the editor; `coddy.host.request` already carries the call and its answer, the shape the IDE tool-delegation bridge speaks - the contract is missing, the pieces are not;
- **Console, Telegram and `coddy -p`** - v2 backend tools, modes, commands and mentions work there; UI contributions remain browser-only - host;
- **Native executables and marketplaces** - the later phases of the specification - host.

Each of these lands with the phase of the specification that owns it. The frontend-marked conversation items are the ones that turn an interface mock into a working client.

## Known limitations

- `ext_frame` rows are live only. They are never persisted, and a later history read replaces them with the original data.
- `host.capabilities()` names honoured manifest permissions, while `host.info()` reports the SDK and Coddy versions and the feature contract. Compatibility checks run before module import.
- Backend `permissions`, grants and per-tool `uses` are enforced by the host. UI declarations do not sandbox same-origin JavaScript. `ide.actions` uses the host request bridge and the extension event stream.
- One panel is open at a time, whatever extension owns it.
- An anchor box is an empty div the host keeps at a named place, and the host mounts it only while its surface is open: `ui.anchor(name)` is `null` otherwise, and `ui.onAnchor` is how an extension waits for one.
