# Tool scripts

The agent can use [`run_evals_tool`](../reference/tools.md#tool-scripts) to call several tools from one JavaScript script. Use it to filter, join or summarize results before they reach the model. Coddy sends the script's returned JSON to the model as one tool result and keeps intermediate results inside the script.

Start a request with `/run-evals` to give the model the [bundled skill](skills.md) with syntax and examples. For example, `/run-evals Find contracts with a positive balance and check the last payment date for each one`.

## Call contract

`run_evals_tool` takes an argument object with a required `code` string and an optional `timeout_seconds` integer (1-3600, default 60). The `code` string is the **body of an async JavaScript function**. Write `await` and `return` directly in the body, without an enclosing function or module. Return a JSON-serializable value, such as an object, array, string, number, boolean or `null`.

```json
{"code":"const text = await tools.call('read', { path: 'README.md' }); return { firstLine: text.split('\\n')[0] };"}
```

Call a tool with `await tools.call(name, args)`. Pass the argument object itself, not a JSON string or a wrapper. Built-in `read`, `grep`, `glob` and `print_tree` return strings. For an MCP call, pass the tool's `server__tool` name and use its input schema. Coddy returns MCP `structuredContent` when present. Otherwise it parses the text as JSON, or returns the text as a string if it is not JSON. Scripts do not receive binary attachments. Call the MCP tool directly if you need the attachment. `tools.call` rejects on a call error, so use `try`/`catch` around the `await` to handle it.

![Tool script flow from the model through the JavaScript sandbox and back](../assets/diagrams/tool-scripts.png)

*The script consumes nested tool results and returns one JSON value to the model.*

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

Coddy offers `run_evals_tool` in Agent mode by default. A [toolset](../getting-started/configuration.md#toolsets) can remove it. There is no separate configuration key or API for tool scripts.

The script runs in QuickJS compiled to WebAssembly, with no direct shell, filesystem or network access. The only built-in tools reachable through `tools.call` are `read`, `grep`, `glob` and `print_tree`. The script's `read` accepts regular text files up to 4 MiB. Scripted `grep` and `glob` use the built-in walker rather than ripgrep, so they skip hidden files and do not apply `.gitignore`. Other built-ins, including `run_evals_tool` itself, cannot be called from the script.

The script can also call enabled [MCP tools](mcp.md), including tools that write or change external state. [Disable MCP tools](mcp.md#enable--disable-switches) you do not want the agent to call. Coddy applies the same toolset, subagent and turn restrictions to nested calls as it does to direct calls. [Tool hooks](hooks.md) still apply. Hook annotations on nested calls do not enter the script data or the model response. If a nested call would ask the operator for permission, Coddy refuses that call instead of opening a prompt from the script.

Stopping the turn cancels the script and its outstanding calls. Neither cancellation nor an error rolls back side effects from calls already dispatched.

## Limits and tests

The source and the final returned JSON each have a 64 KiB limit. For each nested call, the JSON arguments and the JSON result each have a 2 MiB limit. Before decoding a nested MCP response, Coddy limits the raw `result` field to 4 MiB including attachments. Each tool name can occupy up to 1024 bytes. The tool names and JSON arguments of all outstanding calls can occupy up to 8 MiB combined. The 4 MiB file limit is a separate read guard, so a plain text result from a smaller file can still exceed the JSON result limit.

`parallelMap` accepts an integer concurrency from 1 to 128. Coddy runs at most 32 tool calls at once, allows up to 128 pending calls and caps the script at 10,000 calls total. Await **every** call before returning. Pending calls cause an error. Catch errors inside each callback as in the example. When an outer `catch` runs, other callbacks may still have calls in flight. A turn deadline can stop the script before `timeout_seconds` elapses.

The [runtime tests](../../internal/evalscript/evalscript_test.go) cover script execution. The [agent tests](../../internal/agent/run_evals_test.go) cover tool access. The [end-to-end scenario](../../features/run_evals_tool.feature) checks that the model receives one final observation without nested tool results.
