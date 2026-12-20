# Tool scripts

The agent can use [`run_evals_tool`](../reference/tools.md#tool-scripts) to call several tools from one JavaScript script. Use it to filter, join or summarize results before they reach the model. Coddy sends the script's returned JSON to the model as one tool result and keeps intermediate results inside the script.

Start a request with `/run-evals` to give the model the [bundled skill](skills.md) with syntax and examples. For example, `/run-evals Find contracts with a positive balance and check the last payment date for each one`.

## Call contract

`run_evals_tool` takes an argument object with a required `code` string and an optional `timeout_seconds` integer (1-3600, default 60). The `code` string is the **body of an async JavaScript function**. Write `await` and `return` directly in the body, without an enclosing function or module. Return a JSON-serializable value, such as an object, array, string, number, boolean or `null`.

```json
{"code":"const text = await tools.call('read', { path: 'README.md' }); return { firstLine: text.split('\\n')[0] };"}
```

Call a tool with `await tools.call(name, args)`. Pass the argument object itself, not a JSON string or a wrapper. Built-in tools and extension tools return strings. For an MCP call, pass the tool's `server__tool` name and use its input schema. Coddy returns MCP `structuredContent` when present. Otherwise it parses the text as JSON, or returns the text as a string if it is not JSON. Scripts do not receive binary attachments. Call the tool directly if you need the attachment. `tools.call` rejects on a call error, so use `try`/`catch` around the `await` to handle it.

![Tool script flow from the model through the JavaScript sandbox and back](../assets/diagrams/tool-scripts.png)

*The script consumes nested tool results and returns one JSON value to the model.*

## Computer use

The optional `computer_use` tool controls the desktop of the machine running Coddy. Use a separate graphical login session on the host. A screenshot can include other windows and notifications. It goes to the model provider and can remain in the session history. Check which window has focus before sending keys, especially after answering a permission prompt.

Desktop control is off by default. To enable it, add this top-level section to `config.yaml`:

```yaml
computer_use:
  enable: true
```

![Computer use settings and screen access notice](../assets/tool-scripts/computer-use-settings-dark-1280.png)

*Open Computer use in Settings. Builds without the `computeruse` tag hide this section.*

The full build includes the `computeruse` build tag. For a web UI build with desktop control, use `make build TAGS="http ui computeruse"`. Use Agent mode and a model with `multimodal: true`. Include both tools in a restricted toolset. Subagents cannot inherit desktop control.

- Windows uses Win32 on the primary display. Hold Escape to stop the next input. Moving the pointer between actions stops the batch;
- macOS uses CoreGraphics on the primary display. Grant Screen Recording and Accessibility permissions;
- Linux Xorg requires a local display with XTEST. Text input accepts printable ASCII and depends on the active layout;
- Linux Wayland requires RemoteDesktop, ScreenCast and Screenshot portals and one unscaled monitor at origin `(0,0)`. Coddy requests keyboard, pointer and monitor consent for each script before input. The screenshot portal may ask separately for each capture and may leave a screenshot file. Coddy does not fall back to XWayland. The cursor position is unknown (`-1`); after input Coddy takes one snapshot instead of repeated polling.

Start with a screenshot through `run_evals_tool`.

```json
{"computer_use":true,"code":"return await computer.screenshot()"}
```

JavaScript receives metadata. The model sees the last JPEG with the script result. Use pixels from the top left of that image. Coddy limits the longer side to 1600 pixels. If a button is at (420, 260), send a new script.

```json
{"computer_use":true,"max_actions":2,"code":"await computer.move(420,260); return await computer.click()"}
```

Set `max_actions` to the number of desktop calls needed (1-10, default 1). Await each call in order. The usual permission modes and hooks apply. A nested hook that requires a prompt blocks the call. A failed action stops further desktop input in that script. Check a fresh screenshot before retrying. An earlier action can already have taken effect.

| JavaScript | Effect |
| --- | --- |
| `move(x,y)`, `click(x,y)`, `doubleClick(x,y)`, `rightClick(x,y)` | Use the last frame's coordinates. After `move`, a click on the same object can reuse the point. |
| `drag(x,y,toX,toY)`, `scroll(x,y,steps)` | Drag with the left button or scroll 1 to 20 steps. Negative values scroll down. |
| `type(text)`, `press("ctrl+a")` | Type up to 256 characters or press a shortcut. Windows supports Unicode. Linux accepts printable ASCII. |
| `waitForChange(ms)` | Compare for a new change over 1-5000 ms, default 1500. Except on Wayland, input already waits up to 450 ms for a repaint. Check `changed` and the picture. |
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

A script can use `tools.call` for any tool available to the agent on this turn except `run_evals_tool` itself. For example, `webfetch` returns the text of a public page and `http_request` returns an HTTP response with status and headers. Neither requires an MCP server. In Plan, Ask and an `explore` run, `http_request` accepts only `GET` and `HEAD` without a body, file uploads or `output_file`.

Coddy checks each nested call. If the toolset lists only `run_evals_tool` and `webfetch`, the script cannot call `http_request`, even in `bypass` mode. Mode, subagent and turn restrictions and [MCP switches](mcp.md#enable--disable-switches) still apply. After switching workspaces or reloading configuration, finish the script. Start a new script for subsequent calls.

Coddy runs [tool hooks](hooks.md) and checks permissions on the arguments after any hook rewrite. If a call needs operator approval, `tools.call` rejects without opening a prompt. In that case, call the tool directly. Hook annotations on nested calls do not enter the script data or the model response.

The script runs in QuickJS compiled to WebAssembly, with no direct shell, filesystem or network access. The script's `read` accepts regular text files up to 4 MiB. Scripted `grep` and `glob` use the built-in walker rather than ripgrep, so they skip hidden files and do not apply `.gitignore`.

Stopping the turn cancels the script and its outstanding calls. Neither cancellation nor an error rolls back side effects from calls already dispatched.

## Limits and tests

The source and the final returned JSON each have a 64 KiB limit. For each nested call, the JSON arguments and the JSON result each have a 2 MiB limit. Before decoding a nested MCP response, Coddy limits the raw `result` field to 4 MiB including attachments. Each tool name can occupy up to 1024 bytes. The tool names and JSON arguments of all outstanding calls can occupy up to 8 MiB combined. The 4 MiB file limit is a separate read guard, so a plain text result from a smaller file can still exceed the JSON result limit.

`parallelMap` accepts an integer concurrency from 1 to 128. Coddy runs at most 32 tool calls at once, allows up to 128 pending calls and caps the script at 10,000 calls total. Await **every** call before returning. Pending calls cause an error. Catch errors inside each callback as in the example. When an outer `catch` runs, other callbacks may still have calls in flight. A turn deadline can stop the script before `timeout_seconds` elapses.

The [runtime tests](../../internal/evalscript/evalscript_test.go) cover script execution. The [agent tests](../../internal/agent/run_evals_test.go) cover tool access. The [end-to-end scenarios](../../features/run_evals_tool.feature) check that the model receives only the final result for both built-in and MCP calls.
