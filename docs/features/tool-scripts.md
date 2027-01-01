# Tool scripts

The agent can use [`run_evals_tool`](../reference/tools.md#tool-scripts) to call several tools from one JavaScript script. Use it to filter, join or summarize results before they reach the model. For a synchronous run, Coddy sends the script's returned JSON to the model as one tool result and keeps intermediate results inside the script.

Start a request with `/run-evals` to give the model the [bundled skill](skills.md) with syntax and examples. For example, `/run-evals Find contracts with a positive balance and check the last payment date for each one`.

## Call contract

`run_evals_tool` takes an argument object with a required `code` string and optional `description` and `timeout_seconds` fields. `timeout_seconds` takes an integer from 1 to 3600 (default 60). The `code` string is the **body of an async JavaScript function**. Write `await` and `return` directly in the body, without an enclosing function or module. Return a JSON-serializable value, such as an object, array, string, number, boolean or `null`.

```json
{"description":"Read the first line of the README","code":"const text = await tools.call('read', { path: 'README.md' }); return { firstLine: text.split('\\n')[0] };"}
```

Call a tool with `await tools.call(name, args)`. Pass the argument object itself, not a JSON string or a wrapper. Built-in tools and extension tools return strings. For an MCP call, pass the tool's `server__tool` name and use its input schema. Coddy returns MCP `structuredContent` when present. Otherwise it parses the text as JSON, or returns the text as a string if it is not JSON. Scripts do not receive binary attachments. Call the tool directly if you need the attachment. `tools.call` rejects on a call error, so use `try`/`catch` around the `await` to handle it.

![Tool script flow from the model through the JavaScript sandbox and back](../assets/diagrams/tool-scripts.png)

*A synchronous script consumes nested tool results and returns one JSON value to the model.*

## Script cards

Scripts run synchronously by default. The optional `description` supplies the task title. The model is instructed to put it before `code` in the user's language, usually in 3-5 words. That word count is not a limit. If omitted, the interface supplies a title in its own language.

The web UI shows a `JS` task card in the chat and in **Background tasks**. Expand the card to see syntax-highlighted JavaScript, a copy control and the output. The chat does not repeat the output in a generic result row. The panel counts synchronous runs from the loaded transcript of this chat only. They have no individual Stop control or wake bell. **Clear** hides finished synchronous runs from the panel in the current browser tab without removing them from the transcript.

![Running script card with JavaScript in the chat and Tasks panel](../assets/tool-scripts/automation-running-dark-1280.png)

*The same script run in the chat and in Background tasks.*

## Run in the background

Set `background: true` to start a [background task](background-tasks.md#model-facing-surface) of kind `automation` and get a standard `bg_N` task ID immediately.

```json
{"description":"Read the README heading","background":true,"expected_seconds":5,"timeout_seconds":30,"code":"const text = await tools.call('read', {path: 'README.md'}); return {heading: text.split('\\n')[0]};"}
```

In **Background tasks**, expand the card to see the output. Select **Stop task** on the card to cancel a running script. The agent can check status with `background_list`, collect output with `background_output` or `background_wait`, and stop the task with `background_stop`. `notify_on_finish` defaults to `true` where the surface supports waking the agent. `expected_seconds` is an estimate only. The separate `timeout_seconds` sets the execution deadline (1-3600 seconds, default 60), subject to the pool's cap. The task reports an outcome without a synthetic exit code.

Background scripts require Agent mode in the main session. Restricted turns and `computer_use` do not support background execution. A background script can use MCP tools and resources from current connections, local reads and searches, `websearch`, `webfetch`, `http_request`, synchronous `run_command` and `ssh_run_command`, and `background_list`, `background_wait` and `background_output`. Nested background calls, editors, other mutating tools, session tools and extension tools are unavailable. Coddy still checks the offered tool set, permissions, hooks and MCP switches. After Coddy reloads the configuration, a script can use a replacement connection only if it matches the original MCP server configuration and workspace binding. Calls that need approval reject without prompting.

## Computer use

The optional `computer_use` tool controls the desktop of the machine running Coddy. Use a separate graphical login session on the host. A screenshot can include other windows and notifications. The model provider receives the screenshot. On Wayland the frame is temporary. With other backends a copy can remain in the session history. Check which window has focus before sending keys, especially after answering a permission prompt.

Desktop control is off by default. To enable it, add this top-level section to `config.yaml`:

```yaml
computer_use:
  enable: true
```

The section also carries optional settings, shown with their defaults:

```yaml
computer_use:
  enable: false
  backend: auto        # auto, xorg, wayland or native (native is Windows and macOS)
  wayland:
    idle_timeout_seconds: 300 # 10-3600, time since the last desktop call
  screenshot:
    resolution: source    # frame size: source, a preset or custom WIDTHxHEIGHT
    jpeg_quality: 88      # 1-100, scaled frames only
    settle_timeout_ms: 450 # 0-5000, the repaint wait after input
  input:
    allow_mouse: true
    allow_keyboard: true  # both off means observation only
  safety:
    action_timeout_seconds: 60 # 1-300, the deadline of one desktop call
  scripts:
    allow_scripts: true   # false keeps direct computer_use calls only
    max_actions: 10       # 1-10, the upper bound of a script's max_actions
    default_actions: 1    # 1 up to max_actions
```

![Computer use settings and screen access notice](../assets/tool-scripts/computer-use-settings-dark-1280.png)

*Open Computer use in Settings. Builds without the `computeruse` tag hide this section.*

The full build includes the `computeruse` build tag. For a web UI build with desktop control, use `make build TAGS="http ui computeruse"`. Use Agent mode and a model with `multimodal: true`. Include both tools in a restricted toolset. Subagents cannot inherit desktop control.

- Windows uses Win32 on the primary display. Hold Escape to stop the next input. Moving the pointer between actions stops the batch;
- macOS uses CoreGraphics on the primary display. Grant Screen Recording and Accessibility permissions;
- Linux Xorg requires a local display with XTEST. Printable ASCII goes in as keystrokes resolved against the primary keyboard layout. Text with other characters, and any typing while a non-primary layout group is active, is inserted through AT-SPI at the caret of the focused editable control in the active window. The insertion needs an accessibility-enabled application, refuses to run while the control holds a text selection and fails with an error rather than typing wrong characters, so Unicode input is not guaranteed;
- Linux Wayland needs the ScreenCast portal, PipeWire and the system GStreamer installation. Input also requires the RemoteDesktop portal. The `computeruse` build tag covers Wayland without any extra tag.

On Linux, if the Coddy process has no `DISPLAY`, `WAYLAND_DISPLAY` or `XDG_SESSION_TYPE=wayland`, each `computer_use` call checks the systemd user manager's `Environment` property for a Wayland session over the existing local D-Bus. If GNOME imports the session variables into systemd after Coddy starts, you don't need to restart Coddy.

**Wayland access.** On the first desktop call in each chat, Coddy asks for permission through the desktop portal. Choose one monitor at 100% scale. It can be anywhere in a multi-monitor layout. Frame and pointer coordinates start at the top left of that monitor. Selecting a monitor does not guarantee isolation. Keystrokes go to the focused window, even on another monitor.

With `computer_use.input.allow_mouse` and `computer_use.input.allow_keyboard` both off, Coddy uses ScreenCast alone and skips `SelectDevices`. Otherwise, Coddy requests only the enabled devices through `RemoteDesktop.SelectDevices`. For example, mouse-only control needs no keyboard permission. If the portal denies even one requested device, the session is view-only. Coddy blocks all input, including AT-SPI insertion.

With keyboard permission, Coddy sends printable ASCII as keysyms. The result depends on the compositor and active layout. Coddy sends physical key codes for Ctrl+A, Ctrl+C and Ctrl+V. For text with other characters, Coddy checks keyboard permission and looks for exactly one active window with a focused editable control. AT-SPI insertion fails if the control has a text selection. Unicode input is not guaranteed. Check the result on the next frame.

**When sharing ends.** Each chat needs its own permission. The portal session stays open between scripts and replies, even if you stop generation or a script fails. The desktop sharing indicator remains visible while sharing is active. By default, Coddy closes the session after 300 idle seconds (`computer_use.wayland.idle_timeout_seconds`, range 10-3600). Only desktop calls in that chat reset the timer. Messages and other tools do not.

To stop sharing immediately, revoke access on the desktop. Coddy also closes the session and stops GStreamer when the portal connection or stream drops, Coddy unloads the chat, you switch backends or you disable computer use. The next Wayland call requests permission again. Coddy saves no restore tokens.

**How Coddy captures frames.** Coddy opens a PipeWire connection for the selected stream through `ScreenCast.OpenPipeWireRemote`. The system `/usr/bin/gst-launch-1.0` reads the stream through `pipewiresrc` (requires `keepalive-time` and `on-disconnect`) and sends RGBA frames to Coddy in memory. It also needs `identity`, `videorate`, `videoconvert`, `multipartmux` and `fdsink`. Coddy never uses the Screenshot portal or falls back to XWayland, even if the stream fails. The pointer position is unknown (`-1`). After input Coddy takes one frame without repeated polling.

GStreamer delivers at most 5 frames per second. While sharing is idle, Coddy still reads and discards frames. It skips PNG and JPEG encoding and adds nothing to history, but processing the stream still consumes resources.

The final Wayland frame sent to the model is temporary. Coddy does not save it in `assets/` or any other chat files. It appears in neither history nor previews. Other backends retain their existing storage behavior.

![Portal consent, streaming and closing a Wayland session in one chat](../assets/diagrams/wayland-sharing.png)

*Scripts in the same chat share one stream. Once sharing ends, the next desktop call asks for permission again.*

Start with a screenshot through `run_evals_tool`.

```json
{"computer_use":true,"code":"return await computer.screenshot()"}
```

JavaScript receives metadata. The model sees the last frame with the script result. Use pixels from the top left of that image. `screenshot.resolution` controls the frame size. The default `source` sends the frame as captured, without resizing and as a lossless PNG, so `screenshot.jpeg_quality` does not apply. A custom WIDTHxHEIGHT value is a bounding box the frame is scaled down to fit, keeping the aspect ratio without upscaling, cropping or changing the OS resolution, so a 4:3 desktop in a "1280x720" box comes out as 960x720; a scaled frame is encoded as JPEG at `screenshot.jpeg_quality`. Each side must be between 240 and 4096 pixels and the area no larger than 4096x2160. In Settings the "Screenshot scaling" field is editable and offers presets, "Native size" among them. Pick one and adjust its numbers or type a custom size; clearing the field restores `source`. If a button is at (420, 260), send a new script.

```json
{"computer_use":true,"max_actions":2,"code":"await computer.move(420,260); return await computer.click()"}
```

Set `max_actions` to the number of desktop calls needed. Its default comes from `scripts.default_actions` (1 out of the box) and its upper bound from `scripts.max_actions` (10 out of the box, at most 10). With `scripts.allow_scripts: false` desktop scripting is unavailable and only direct `computer_use` calls remain. Await each call in order. The usual permission modes and hooks apply. A nested hook that requires a prompt blocks the call. A failed action stops further desktop input in that script. Check a fresh screenshot before retrying. An earlier action can already have taken effect.

| JavaScript | Effect |
| --- | --- |
| `move(x,y)`, `click(x,y)`, `doubleClick(x,y)`, `rightClick(x,y)` | Use the last frame's coordinates. After `move`, a click on the same object can reuse the point. |
| `drag(x,y,toX,toY)`, `scroll(x,y,steps)` | Drag with the left button or scroll 1 to 20 steps. Negative values scroll down. |
| `type(text)`, `press("ctrl+a")` | Type up to 256 characters or press a shortcut. Windows supports Unicode. On Linux, printable ASCII goes in as keystrokes and text with other characters is inserted through AT-SPI where the application allows it, failing with an error rather than typing wrong characters. Check the typed result on the frame. |
| `waitForChange(ms)` | Compare for a new change over 1-5000 ms, default 1500. Except on Wayland, input already waits for a repaint up to `screenshot.settle_timeout_ms` (450 ms by default). Check `changed` and the picture. |
| `zoom(x,y,width,height)`, `region(x,y,width,height)` | Zoom captures a crop specified in full-frame pixels. Repeat the same rectangle with `computer.region(...).click(x,y)` to use pixels from that crop. |

On Windows, call `return await computer.windows()` to list visible windows. Select an ID from that list or a unique exact title with `const app = computer.window(id)`. Call `await app.focus()` to request focus, then use `app.screenshot()`, `app.click(x,y)` or `app.type(text)`. A window must be in the foreground. Window coordinates include its frame. `app.controls()` lists up to 200 visible Win32 child controls. Use `app.click({ref})` with a current entry. Custom-drawn controls may appear only in the picture. Window targeting checks focus and pointer location but cannot isolate the desktop or prevent a shortcut from switching apps.

The same operations are available through `tools.call("computer_use", args)`. The wrapper parses the JSON string for you. For direct calls, use `action` with `screenshot`, `move`, `click`, `double_click`, `right_click`, `drag`, `scroll`, `type`, `key`, `wait` or, on native Windows, `windows`, `focus` and `controls`.

## MCP resources

If you know the URI, call `await tools.readResource(server, uri)`. Pass the name of a connected MCP server that advertises `resources`. Coddy sends `resources/read` over the same authenticated connection. Even for `https:` or `file:` URIs, Coddy asks the server for the data without opening the URI itself.

If a tool returns a `resource_link`, use `await tools.callWithLinks(name, args)` instead of `tools.call`. It calls the MCP tool once and returns `{ value, links }`. `value` is the usual tool result. Each link has a `uri` and an optional `name`. The script chooses which links to follow.

```javascript
const { links } = await tools.callWithLinks("contracts__lookup", { id: "C-101" });
if (!links.length) throw new Error("Missing contract link");
const contract = await tools.readResource("contracts", links[0].uri);
return { status: contract.status };
```

`readResource` parses each text block as JSON when possible and otherwise keeps the string. One block gives you its value. Multiple blocks give you an array in response order. An empty `contents` array returns `[]`. A binary resource or a server error rejects the promise.

To browse one page, call `await tools.listResources(server)`. Use `page.resources` for the entries and pass `page.nextCursor` as the second argument for the next page. Stop when the cursor is absent or repeats. A link can point to a resource outside the list.

Toolsets, subagents and hooks identify these operations as `server__resources/read` and `server__resources/list`. A toolset that allows only `run_evals_tool` cannot read resources. Each request counts toward the script's call and size limits.

If an MCP tool and a resource operation share the same full name, Coddy blocks the resource operation. For example, if `contracts` offers a tool named `resources/read`, you can still call that tool with `tools.call` and list resources with `tools.listResources`, but `tools.readResource` is unavailable on that server.

## Example: summarize contracts

Suppose an enabled MCP server named `contracts` offers `get_contract`, which accepts `{ id }` and returns a record with `status` and `renewalDate`. The following `code` body looks up three records, runs at most two lookups at a time and keeps a failed lookup from discarding the other results.

```javascript
const ids = ["C-101", "C-102", "C-103"];
return await parallelMap(ids, 2, async (id) => {
  try {
    const contract = await tools.call("contracts__get_contract", { id });
    if (!contract || typeof contract !== "object") {
      throw new Error("Expected a contract record");
    }
    return { id, status: contract.status, renewalDate: contract.renewalDate };
  } catch (error) {
    return { id, error: String(error) };
  }
});
```

`parallelMap(items, concurrency, fn)` takes an array and calls `fn(item, index)` for each entry with at most `concurrency` callbacks active. It returns results in input order. Without a `catch` inside the callback, a rejection rejects `parallelMap`; it does not undo the calls that have already run.

## Access and permissions

Coddy offers `run_evals_tool` by default in Agent, Plan and Ask. Scripts can use enabled MCP tools in all three modes. Ask and the built-in [`explore` subagent](subagents.md#built-ins) direct read-only use, but MCP tools can still write. `explore` can batch reads and searches with built-ins and inherited MCP tools, including restricted HTTP lookups through `http_request`. Its scripts cannot make shell or built-in file-write calls. A [toolset](../getting-started/configuration.md#toolsets) can exclude `run_evals_tool`. There is no separate configuration key or API for tool scripts.

A synchronous script can use `tools.call` for any tool available to the agent on this turn except `run_evals_tool` itself. For example, `webfetch` returns the text of a public page and `http_request` returns an HTTP response with status and headers. Neither requires an MCP server. In Plan, Ask and an `explore` run, `http_request` accepts only `GET` and `HEAD` without a body, file uploads or `output_file`.

Coddy checks each nested call. If the toolset lists only `run_evals_tool` and `webfetch`, the script cannot call `http_request`, even in `bypass` mode. Mode, subagent and turn restrictions and [MCP switches](mcp.md#enable--disable-switches) still apply. After switching workspaces or reloading configuration, finish the script. Start a new script for subsequent calls.

Coddy runs [tool hooks](hooks.md) and checks permissions on the arguments after any hook rewrite. If a call needs operator approval, `tools.call` rejects without opening a prompt. In that case, call the tool directly. Hook annotations on nested calls do not enter the script data or the model response.

The script runs in QuickJS compiled to WebAssembly, with no direct shell, filesystem or network access. The script's `read` accepts regular text files up to 4 MiB. Scripted `grep` and `glob` use the built-in walker rather than ripgrep, so they skip hidden files and do not apply `.gitignore`.

Stopping the turn cancels a synchronous script and its outstanding calls. Neither cancellation nor an error rolls back side effects from calls already dispatched.

## Limits and tests

The source and the final returned JSON each have a 64 KiB limit. For each nested call, the JSON arguments and the JSON result each have a 2 MiB limit. Before decoding a nested MCP response, Coddy limits the raw `result` field to 4 MiB including attachments. Each tool name can occupy up to 1024 bytes. The tool names and JSON arguments of all outstanding calls can occupy up to 8 MiB combined. The 4 MiB file limit is a separate read guard, so a plain text result from a smaller file can still exceed the JSON result limit.

`parallelMap` accepts an integer concurrency from 1 to 128. Coddy runs at most 32 tool calls at once, allows up to 128 pending calls and caps the script at 10,000 calls total. Await **every** call before returning. Pending calls cause an error. Catch errors inside each callback as in the example. When an outer `catch` runs, other callbacks may still have calls in flight. A turn deadline can stop a synchronous script before `timeout_seconds` elapses.

The [runtime tests](../../internal/evalscript/evalscript_test.go) cover script execution. The [agent tests](../../internal/agent/run_evals_test.go) cover tool access. The [end-to-end scenarios](../../features/run_evals_tool.feature) check that the model receives only the final result for both built-in and MCP calls.
