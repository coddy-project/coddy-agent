# ACP Protocol Reference

For a new local ACP session, `--workspace-group` explicitly opts into the saved [workspace group](../features/workspace-groups.md). ACP `additionalDirectories` remains a separate client-supplied list.

## Overview

Coddy implements ACP as the **wire contract for the harness**. ACP standardizes how clients (for example editors, scripts, or orchestrators) talk to an agent process. The stock configuration presents a **coding agent**, but transports and RPC methods are generic harness surface area - initialize, session lifecycle, `session/prompt`, permission flows, and MCP-related options.

Reference: https://agentclientprotocol.com/protocol/overview

## Transport

All messages are newline-delimited JSON objects sent via **stdin/stdout**.

```
stdin  -> messages from Client to Agent
stdout -> messages from Agent to Client (responses + notifications)
stderr -> agent logs (not protocol messages)
```

## Message Types

### Request (Client to Agent)

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "session/prompt",
  "params": { ... }
}
```

### Response (Agent to Client)

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": { ... }
}
```

### Error Response

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "error": {
    "code": -32602,
    "message": "unknown mode \"turbo\" (agent, plan, ask)"
  }
}
```

Coddy answers with the codes ACP names for the case, and the standard JSON-RPC code for everything else:

| Code | When |
|---|---|
| `-32700` | the line is not JSON |
| `-32600` | the line is not a JSON-RPC request |
| `-32601` | a method this agent does not implement |
| `-32602` | a value the method does not accept: an unknown `modeId`, `configId` or value, a malformed `additionalDirectories` entry |
| `-32002` | a session-scoped method naming a session this agent does not hold, with `data.sessionId` carrying the requested id |
| `-32603` | anything else that failed inside the agent |

A client reads `-32002` as "this session is gone" - reopen it with `session/load` or drop it - and `-32602` as its own mistake, so a session scoped request made against a session that was closed, deleted or never opened is never reported as an agent failure.

### Notification (Agent to Client, no response expected)

```json
{
  "jsonrpc": "2.0",
  "method": "session/update",
  "params": { ... }
}
```

## Stdio clients (Coddy-specific)

Hand-written scripts that drive **`coddy acp`** over a pipe should implement the following behaviors. Reference harness: **`examples/acp/acp_e2e_todo.py`**.

1. **Nil `result` and `omitempty`** - JSON-RPC success payloads are produced with `result` omitted when the Go handler returns a **`nil`** pointer (for example **`session/set_mode`**). A response line may contain only **`jsonrpc`**, **`id`**, and neither **`result`** nor **`error`**. Treat any object with a matching **`id`** and no **`method`** as the completion of your outstanding request.
2. **Interleaved `session/update`** - After **`session/prompt`**, the agent streams many notifications before the final response. Read stdout line by line until the line for your request **`id`** arrives; handle **`session/request_permission`** or **`elicitation/create`** (**`session/request_question`** for a client without elicitation) in between by writing a client response with the same **`id`**.
3. **Stdout buffering** - When stdout is not a TTY, output can be block-buffered. Wrap the binary with **`stdbuf -oL -eL`** (or equivalent) so lines appear as they are written.
4. **Concurrent request handlers** - Outstanding requests are dispatched asynchronously. Do not send a second RPC until you have consumed the response for the previous one if your client assumes strict ordering.

## Protocol Flow

```
Client                          Agent
  |                               |
  |-------- initialize ---------->|
  |<------- initialize resp ------|
  |                               |
  |-------- session/new --------->|
  |<------- session/new resp -----|
  |                               |
  |-------- session/prompt ------>|
  |<------- session/update -------|  (notifications: plan, available_commands_update, chunks, tool_calls)
  |<------- session/update -------|
  |<------- session/update -------|
  |<------- session/prompt resp --|  (stopReason: end_turn)
  |                               |
```

## Methods

### `initialize`

Negotiate protocol version and exchange capabilities.

**Request params:**
```json
{
  "protocolVersion": 1,
  "clientCapabilities": {
    "fs": {
      "readTextFile": true,
      "writeTextFile": true
    },
    "terminal": true,
    "elicitation": {
      "form": {}
    },
    "session": {
      "notices": {}
    }
  },
  "clientInfo": {
    "name": "example-acp-client",
    "title": "Example ACP Client",
    "version": "1.0.0"
  }
}
```

A client that renders form elicitation says so in `clientCapabilities.elicitation.form`. Coddy then asks its questions as `elicitation/create` rather than as the Coddy-only `session/request_question`, so any editor that implements the standard shows them.

**Response result:**
```json
{
  "protocolVersion": 1,
  "agentCapabilities": {
    "loadSession": true,
    "sessionCapabilities": {
      "list": {},
      "delete": {},
      "additionalDirectories": {},
      "resume": {},
      "close": {},
      "systemPrompt": {}
    },
    "promptCapabilities": {
      "image": false,
      "audio": false,
      "embeddedContext": true
    },
    "mcpCapabilities": {
      "http": true,
      "sse": false
    }
  },
  "agentInfo": {
    "name": "coddy-agent",
    "title": "Coddy Agent",
    "version": "0.1.0"
  },
  "authMethods": []
}
```

`authMethods` is a list of objects tagged by `type` (`agent`, `env`, `terminal`), as ACP defines it. Coddy needs no sign-in of its own, so the list is always empty.

A client that says it renders the standard notice - `clientCapabilities.session.notices` - is sent its live lines as `notice` updates, and Coddy's own updates then carry an empty `notice` field, so one line is never shown twice. A client that does not keeps reading the field, as before.

### `session/new`

Create a new conversation session.

**Request params:**
```json
{
  "cwd": "/home/user/project",
  "additionalDirectories": ["/home/user/other"],
  "mcpServers": [
    {
      "name": "my-mcp",
      "command": "/path/to/mcp-server",
      "args": ["--stdio"],
      "env": []
    }
  ],
  "systemPrompt": {
    "mode": "append",
    "content": [{ "type": "text", "text": "You are a code review specialist." }]
  }
}
```

`additionalDirectories` names workspace roots the session works in beside `cwd`. Each path is absolute, and a request naming an entry that is not is refused; the list is the complete one: a request that omits it or sends an empty list starts the session with no extra roots. The roots are kept with the session, reported back on `session/list`, and treated as part of the workspace where Coddy decides whether a path is one the session may reach - the mention resolver and the checks that keep a confined turn inside its workspace.

`systemPrompt` is the client's own system-level instructions for the session, accepted on `session/new`, `session/load` and `session/resume` and advertised as `sessionCapabilities.systemPrompt`. Coddy applies **append** mode only: the text follows its own instructions - under a `## Client system instructions` heading at the end of the system prompt - and never replaces them, so the tool guidance, the project rules and the safety text stay. `override` is not advertised, and a request that names it is refused with `-32602` before a session is created, loaded or resumed, as is an empty `content` or a block that is not text.

The block is kept with the session in `session.json` (`acpSystemPrompt`): a client that reopens a session without resending it keeps the instructions it set, and one that sends a different block replaces them, which is written at once. It is read on every turn rather than folded into the history, so a compaction cannot lose it.

**Response result:**

Coddy returns both **Session Config Options** (preferred by modern ACP clients) and the legacy **`modes`** field for compatibility. Clients that support `configOptions` should use them for mode and model selection.

```json
{
  "sessionId": "sess_abc123def456",
  "configOptions": [
    {
      "id": "mode",
      "name": "Session mode",
      "description": "Agent runs tools; Plan focuses on design without execution.",
      "category": "mode",
      "type": "select",
      "currentValue": "agent",
      "options": [
        {
          "value": "agent",
          "name": "Agent",
          "description": "Execute tasks with full tool access"
        },
        {
          "value": "plan",
          "name": "Plan",
          "description": "Plan and design without code execution"
        }
      ]
    },
    {
      "id": "model",
      "name": "Model",
      "description": "LLM used for this session.",
      "category": "model",
      "type": "select",
      "currentValue": "openai/gpt-5.6-terra",
      "options": [
        {
          "value": "openai/gpt-5.6-terra",
          "name": "gpt-5.6-terra",
          "description": "openai"
        }
      ]
    },
    {
      "id": "reasoning",
      "name": "Reasoning",
      "description": "Controls the reasoning effort used for this session.",
      "category": "thought_level",
      "type": "select",
      "currentValue": "medium",
      "options": [
        { "value": "low", "name": "low" },
        { "value": "medium", "name": "medium" },
        { "value": "high", "name": "high" }
      ]
    },
    {
      "id": "permission_mode",
      "name": "Permission mode",
      "description": "Controls when the agent asks for user approval before running tools.",
      "category": "_permission_mode",
      "type": "select",
      "currentValue": "ask",
      "options": [
        {
          "value": "ask",
          "name": "Ask",
          "description": "Always ask before running commands or writing files"
        },
        {
          "value": "accept_edits",
          "name": "Accept edits",
          "description": "Auto-approve file writes inside the workspace; ask before running commands"
        },
        {
          "value": "bypass",
          "name": "Bypass",
          "description": "Never ask for permission"
        }
      ]
    }
  ],
  "modes": {
    "currentModeId": "agent",
    "availableModes": [
      {
        "id": "agent",
        "name": "Agent",
        "description": "Execute tasks with full tool access"
      },
      {
        "id": "plan",
        "name": "Plan",
        "description": "Plan and design without code execution"
      },
      {
        "id": "ask",
        "name": "Ask",
        "description": "Answer questions from the repository without changing anything"
      }
    ]
  }
}
```

The `model` option is present only when the `models` list in the agent config is non-empty. The effective default model is `agent.model` until a pick changes it through this option - the user's own choice, or the remembered surface pick an interactive client stamps on a newly minted session (the console and the web UI each keep their own; see [Configuration](../getting-started/configuration.md)). Each listed `value` matches the YAML `models[].model` string (`provider_name/api_model_id`).

### `session/load`

Reloads a persisted session by `sessionId`. The agent restores `session.json` and `messages.json`, rebuilds skills and MCP connections from the request, replays prior user and assistant turns (and tool call summaries) via `session/update`, sends a `plan` update if `todos/active.md` exists, and sends `available_commands_update` once the response is on the wire. A replayed user message reads as it was typed: the attachments its mentions brought are collapsed back to those mentions (`@src/app.go:3-5`), never their bodies.

The replay precedes the response here, as ACP requires, and that is safe because the client named the session itself. Reopening a bundle through **`session/new`** (`coddy acp --session-id <id>`) is the other way round: the client only learns the id from the response, so the replay waits for it. Anything written earlier would arrive for a session the client has not registered.

**Request params** (per ACP, `cwd`, `sessionId`, and `mcpServers` are required):

```json
{
  "sessionId": "sess_abc123def456",
  "cwd": "/home/user/project",
  "additionalDirectories": [],
  "mcpServers": []
}
```

`additionalDirectories` here is the complete extra-root list for the loaded session, as on `session/new`: an omitted or empty list loads the session with none.

**Response result:** `modes` and `configOptions` like `session/new`.

### `session/resume`

Brings a stored session back **without** replaying its transcript. A client that keeps its own copy of the history - one that already listed the session and showed it - resumes it and gets how to drive it, not what was said before. `session/load` is the one that replays.

**Request params** (per ACP, `cwd` and `sessionId` are required):

```json
{
  "sessionId": "sess_abc123def456",
  "cwd": "/home/user/project",
  "additionalDirectories": ["/home/user/other"],
  "mcpServers": []
}
```

**Response result:** `modes` and `configOptions` like `session/new`. No `session/update` carrying the history precedes it.

Advertised as `sessionCapabilities.resume`. A session that is already live is resumed in place rather than rebuilt, which is what keeps a running turn and its bundle from ending up with two writers.

### `session/delete`

Removes a session and every bundle nested under it - a subagent run recorded inside it goes with it. A turn running on the session is cancelled and awaited first, and a subagent task of the tree is stopped before its bundle is removed, so nothing recreates what was just deleted.

**Request params:**
```json
{
  "sessionId": "sess_abc123def456"
}
```

**Response result:** `{}`

Advertised as `sessionCapabilities.delete`. This is what an editor calls on a row of `session/list`.

### `session/close`

Lets go of a session this connection holds: a turn running on it is cancelled and awaited, and the state the process keeps for it is freed. The bundle on disk stays where it is, so the same session can be loaded again later - close is what an editor calls when it puts a conversation away, and delete is what it calls when the conversation is gone.

**Request params:**
```json
{
  "sessionId": "sess_abc123def456"
}
```

**Response result:** `{}`

Advertised as `sessionCapabilities.close`. Closing is idempotent, as ACP asks: a session that is not active any more - never opened by this process, already closed, or deleted - answers with the same empty object. A prompt sent to a closed session is answered `-32002`, since the session is no longer live here.

### `session/list`

Lists persisted sessions found under the configured sessions root (see README), newest first. The response includes `sessionId`, `cwd`, `title`, and `updatedAt` per entry; child sessions of subagent runs and scheduler runs are omitted.

The optional `cwd` narrows the list to one workspace. It names a folder, not a string: the path is cleaned, its symlinks are resolved when the folder exists, and Windows and macOS compare it case-insensitively. A session keeps the cwd its client gave it, and two clients often spell the same folder differently - the console stores the logical `$PWD` of a symlinked checkout while an editor sends the physical path it resolved, and a Windows client may lower-case the drive letter - so a session created by one is still listed for the other. Sessions of a parent or a child folder are not included: a console started in a subfolder of the workspace is not among the workspace's sessions. `coddy sessions list --cwd` and `GET /coddy/sessions?cwd=` apply the same rule.

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "method": "session/list",
  "params": { "cwd": "/home/user/project" }
}
```

Each row carries the `additionalDirectories` the session was given when the list is non-empty, so a client that shows a session knows the roots it works in without loading it. The list is the complete one and is omitted for a session that has none.

### Disk layout (Coddy)

When the process is started with a writable sessions root (default **`$CODDY_HOME/sessions`**), each bundle is `<root>/<sessionId>/` with:

- `session.json` - id, cwd, mode, model override, reasoning level, the permission mode an ordinary session was switched to (`sessionPermissionMode`) or a subagent's child session ran under (`permissionMode`, a record never read back), agent memory, derived or pinned title (`titlePinned`), timestamps, optional **`activitySeq`** / **`readActivitySeq`** / **`lastErrorSeq`** for composer activity and error-state sync across HTTP surfaces (the last is the activity generation of the latest real turn failure, or zero when clear)
- `messages.json` - LLM message history (roles user, assistant, tool)
- `assets/` - reserved for future session-scoped files
- `todos/active.md` - current todo checklist synced from plan tools
- `todos/archive/todo-<nanos>.md` - archived list when a completed list is replaced
- `plans/<slug>.plan.md` - design plan files (YAML frontmatter + markdown body), written in plan mode via **`plan_write`**

The server always advertises **`loadSession`** when a store is configured (`coddy acp` and **`coddy serve`** open a **`FileStore`** at startup).

### Design plans (plan mode)

Plan mode uses standard ACP only. The agent saves files with tools **`plan_write`** / **`plan_list`** (not JSON-RPC extensions).

After **`plan_write`**, Coddy publishes:

- **`session/update`** with `sessionUpdate: "plan"` and checklist **`entries`** from the file frontmatter (preview for any ACP client)
- **`_meta`** on that update: `coddy.dev/planSlug`, `coddy.dev/planKind: "design"` (opt-in; distinguishes design plans from live todo checklist updates)
- A persisted **`plan_document`** row in **`messages.json`** for the bundled UI (also visible as assistant markdown in chat when the model summarizes the plan)

**Run plan** (start implementation) without a custom `_coddy/*` method:

1. **Coddy-aware** - `session/prompt` with `_meta`:

```json
{
  "sessionId": "sess_…",
  "prompt": [{ "type": "text", "text": "Implement the plan." }],
  "_meta": { "coddy.dev/runPlanSlug": "my-feature" }
}
```

Coddy switches to **agent** mode, injects the plan body into the system prompt, and runs the turn. Session todo (`todos/active.md`) is **not** auto-filled from the design plan. In **ask** mode the hook is refused with an error and a `@plans/<slug>.plan.md` mention is only inlined as reading material: switch the mode first, then run.

2. **Portable** - client sets `mode` to **agent**, then `session/prompt` referencing `@plans/<slug>.plan.md` or text like *implement the plan my-feature*.

HTTP **`POST /v1/responses`** accepts the same hook via JSON **`metadata.runPlanSlug`** (bundled UI). CRUD for plan files is HTTP-only under **`/coddy/sessions/{id}/plans`** (not part of core ACP).

### `session/prompt`

Send a user message, starts the ReAct loop.

**Request params:**
```json
{
  "sessionId": "sess_abc123def456",
  "prompt": [
    {
      "type": "text",
      "text": "Refactor the auth module to use JWT"
    }
  ],
  "_meta": {
    "coddy.dev/runPlanSlug": "optional-slug-for-run-plan"
  }
}
```

**Response result:**
```json
{
  "stopReason": "end_turn"
}
```

Stop reasons: `end_turn` | `max_tokens` | `max_turns` | `agent_refused` | `cancelled`

**Mentions and context blocks.** Coddy advertises `promptCapabilities.embeddedContext`, so a client such as Zed sends what its mention menu picked as content blocks next to the text:

- a `resource` with `text` is attached as sent (Zed includes unsaved edits). A `file://` one is named by its path - relative when it lies in the session's `cwd` - and a line fragment (`#L10-20`, `#L10:20`, `#L10-L20`, `#L10`) labels the attachment with those lines; a query such as Zed's `?symbol=` is dropped;
- a `resource` without `text` is read from disk, anywhere the client names it: a file, a line range of it, or a folder's listing. A missing file or lines past the end fail the prompt, since the client asked for them explicitly;
- a `resource_link` (the block every ACP agent must accept) to a local file or folder is read like a mention of it; a link Coddy cannot open itself - an editor-internal URI, a web address - reaches the model as a line naming it.

`@` mentions typed into a `text` block are resolved the way every surface resolves them - files anywhere on disk, folders, line ranges, `@session:<id>`, `@rule:<name>`, `@agent:<name>`, `@coddy:<page>#<section>`, web pages - into attachments of the same user message ([Mentions](../features/mentions.md)). A mention never fails the prompt: one that names nothing stays prose.

### Subagent runs and child sessions (Coddy-specific)

Nothing protocol-level changes when the agent delegates to a subagent (`docs/features/subagents.md`). The parent's `tool_call` / `tool_call_update` rows carry the `spawn_agent` call and its result; the child runs in its own session and **its updates never reach the ACP client**: the child's progress goes to the background task's output log, so an editor is never sent `session/update` for a session id it did not create. The one message a client can receive on a child's behalf is a `session/request_permission` while the spawning turn is still in flight; it arrives with the **parent's** `sessionId` and a `toolCall.title` prefixed `[subagent <name>]`, and is answered like any other. After that turn has returned, a child's requests are denied without reaching the client.

ACP treats child sessions as read-only transcripts. `session/list` omits them, `session/load` replays one like any other bundle, and `session/prompt` against a child's id returns an error naming the parent (`subagent sessions are read-only transcripts: sess_… belongs to sess_…`); the run-plan `_meta` hook is covered by the same guard. Nothing about the id says which is which - the bundle's `subagentRun` metadata does.

### `session/cancel`

Cancel an ongoing prompt turn (notification).

```json
{
  "jsonrpc": "2.0",
  "method": "session/cancel",
  "params": {
    "sessionId": "sess_abc123def456"
  }
}
```

For a writable session bundle, Coddy also writes a small on-disk cancel signal so another **`coddy`** process (for example **`coddy serve`** while **`coddy acp`** runs the turn) can observe cooperative cancellation between poll ticks during the turn. The in-process turn still ends via the same **`TurnCtx`** cancel hook when the session is loaded in this process.

### `session/set_mode`

Switch between agent modes (legacy API). Prefer `session/set_config_option` with `configId` `mode` when the client supports Session Config Options.

**Request params:**
```json
{
  "sessionId": "sess_abc123def456",
  "modeId": "plan"
}
```

**Response result:** `null`

When the mode changes, the agent also sends a `session/update` with `config_option_update` so clients using config options stay in sync (for example, the displayed default model may change if no session model override is set).

### `session/set_config_option`

Change a session configuration option (ACP Session Config Options). Supported options: **`mode`**, **`model`**, **`reasoning`** (offered when the session's model has levels), **`toolset`** (offered while the configuration has a `toolsets[]` preset: the presets and `default`, [Toolsets](../getting-started/configuration.md#toolsets)), **`permission_mode`**. Every change goes through the same setter as the settings commands and the other surfaces, so a browser or a console watching the session sees it ([Session settings](../features/session-settings.md)).

**Request params:**
```json
{
  "sessionId": "sess_abc123def456",
  "configId": "permission_mode",
  "value": "accept_edits"
}
```

Valid `permission_mode` values: `ask` | `accept_edits` | `bypass`. The mode is the session's own and is persisted in its `session.json`, so a restart of the agent keeps it. A new session starts in the mode chosen last on any surface, this option included, and in `ask` until anything was chosen: Coddy keeps that choice in `${CODDY_HOME}/permission-mode.json`, and `config.yaml` has no key for it ([Security and trust](../operate/security.md#permission-modes-and-prompts)). The option is advertised in the `_permission_mode` category, the reasoning level in `thought_level`, the toolset in `_toolset`.

A change for the next turns only has no config option: send the settings command as the start of the prompt text (`/model <id> --once review this`, `/nothink --count=3`), and the agent takes it off before the turn starts.

**Response result:** full `configOptions` array with updated `currentValue` fields:

```json
{
  "configOptions": [ ... ]
}
```

Unknown `configId` or a `value` not listed under that option yields a JSON-RPC error (invalid params).

## Notifications (Agent -> Client)

All sent via `session/update` method with a `sessionUpdate` discriminator field.

### `plan` - Agent execution plan

```json
{
  "sessionUpdate": "plan",
  "entries": [
    { "content": "Read auth module", "priority": "high", "status": "pending" },
    { "content": "Design JWT structure", "priority": "high", "status": "pending" },
    { "content": "Implement changes", "priority": "medium", "status": "pending" }
  ]
}
```

### `available_commands_update` - Slash commands

After **`session/new`** and **`session/load`**, Coddy lists its slash commands. The built-in commands lead the list, the same rows as **`GET /coddy/commands`**: the settings commands (**`model`**, **`reasoning`**, **`think`**, **`nothink`**, **`toolset`** while the configuration has a toolset preset, **`agent`**, **`plan`**, **`ask`**, **`permissions`**), then **`compact`** while compaction is enabled, **`export`** and **`plugin`**. The skills follow, from the same **`ListSkills`** pipeline as **`GET /coddy/slash-commands`**, without one named like a built-in or its alias. The response that registers the session is written before this notification, so clients do not discard the catalog as an update for an unknown session. Rows use ACP **`name`**, **`description`** and, for a settings command, **`input.hint`** with its argument and flags ([slash commands](https://agentclientprotocol.com/protocol/slash-commands)). The agent may repeat this notification whenever the catalog changes.

```json
{
  "sessionUpdate": "available_commands_update",
  "availableCommands": [
    { "name": "model", "description": "Switch the model for this session, or for the next turns with --once / --count=N", "input": { "hint": "<model id> [--once|--count=N]" } },
    { "name": "demo", "description": "Runs the demo checklist" }
  ]
}
```

### `agent_message_chunk` - Text response chunk

```json
{
  "sessionUpdate": "agent_message_chunk",
  "messageId": "msg_12",
  "content": {
    "type": "text",
    "text": "I'll start by reading the current auth module..."
  }
}
```

`messageId` names the message the chunk belongs to: every chunk of one message carries the same id, and a client reads a change of id as the start of the next message. `user_message_chunk` carries it too. The id is the position the message holds in the session's history, so a message streamed live is replayed under the same id when the session is loaded again - unless a compaction inserted a summary row before it, which moves every later position.

### `tool_call` - Tool call started

```json
{
  "sessionUpdate": "tool_call",
  "toolCallId": "call_001",
  "title": "Reading auth.go",
  "name": "read",
  "kind": "read",
  "status": "pending"
}
```

`name` is the programmatic tool name beside the human-readable `title`: the built-in tool a call runs (`run_command`, `read`, `write`), or the tool an MCP server exposes. It carries no authorization meaning - the permission gate decides what runs, not this field.

### `tool_call_update` - Tool call status update

```json
{
  "sessionUpdate": "tool_call_update",
  "toolCallId": "call_001",
  "status": "completed",
  "content": [
    {
      "type": "content",
      "content": { "type": "text", "text": "File contents: ..." }
    }
  ]
}
```

Tool call statuses: `pending` | `in_progress` | `completed` | `failed` | `cancelled`

Tool call kinds are values of the ACP `ToolKind` enum, and Coddy sends no other: `edit` for `write`, `edit`, `apply_patch`, `mkdir`, `touch`, `config_commit` and `config_rollback`; `delete` for `rm` and `rmdir`; `move` for `mv`; `execute` for `run_command` and `ssh_run_command`; `search` for `glob`, `grep` and `coddy_docs_search`; `fetch` for `webfetch`, `websearch` and `http_request`; `read` for the other reading tools; `other` for everything else, MCP tools included. The same kind goes into the `toolCall` of `session/request_permission`.

### Coddy-specific session updates: `token_usage`, `usage_update`, `provider_usage`

Coddy sends four `session/update` kinds the ACP specification does not
define; a client that ignores unknown kinds keeps working.

A context compaction is not one of them: it is an ordinary message row of the session, replayed with the rest of the history, and Coddy does not use the standard ID-addressed `compaction_update` entity. One shape on disk is what keeps the fold, the replay and every surface reading the same transcript.

- **`turn_progress`** carries the turn clock and output tokens. Optional `tokensPerSecond` reports generation speed; `completed: true` marks the final update, including a stopped or failed turn; when present, the rate is the average across measured model calls. Saved averages replay on session load. Blocking (non-streaming) providers, ACP agent models and calls delivered in a single output chunk contribute no tokens or time to the speed average; output counts still include them. With no measurable call interval, live output counts remain available, but the rate is omitted and no generation caption is saved. When an average exists, its saved caption pairs total output tokens from all calls with the rate across measured calls only. The same calculation powers the console and web UI.
- **`token_usage`** after every completed model call: `inputTokens`,
  `outputTokens` of that call and `totalTokens` accumulated over the turn.
  `usageKnown` says whether the call's usage is known; `false` means the
  numeric fields do not establish complete usage, even if they are nonzero.
  `true` includes an explicitly reported zero. The field is optional for
  compatibility with older senders. The flag describes this call, not the
  completeness of `totalTokens` across earlier calls in the turn.
  Optional `sessionUsageKnown` reports whether accumulated usage for the whole
  session is complete. Once a call's usage is unknown, it remains `false` even
  if a later call has `usageKnown: true`. Older servers may omit the field;
  clients treat its absence as known for compatibility.
  `inputTokens` is the whole prompt of the call, the part served from the
  provider's prompt cache included; that part is `cachedInputTokens`, omitted
  when the provider reported none. `reasoningTokens` is the part of
  `outputTokens` the call spent reasoning, omitted when the provider does not
  break it out.
- **`usage_update`** when the context window occupancy changes (a model call,
  manual or automatic compaction): `used` and `size` in tokens.
- **`provider_usage`**: the account quota behind the session's model
  provider, so a client can draw a status bar like the quota under the model
  in the console's footer. Sent at session ready and after every turn (never for a subagent
  child), once the provider has a usage source and the row's panel is on
  (`providers[].usage_limits_panel`, default true); the types with a source
  today are `neuraldeep` (the hub's read-only `GET /v1/limits`), `codex`
  (the Codex backend's usage endpoint), `devin` (the seat-management
  status RPC), `opencode` (Go only, `GET /inference/go/v1/usage`) and `openai` (`GET {api_base}/limits` of the row's own
  `api_base`, in NeuralDeep schema-1 form or with the `coddy` member another
  Coddy adds). NeuralDeep's `kimi` member contributes its subscription windows
  to the same list. The snapshot is account-wide
  and cached by the manager (20 s, a 15 s floor between reads); relative
  durations (`resetInSec`, `retryInSec`, `rate.resetInSec`) are corrected for
  the snapshot's age when it is delivered. No dollar figure and no credential
  ever appear. HTTP clients read the same shape from
  `GET /coddy/providers/{name}/usage` (see `docs/reference/http-api.md`). With
  `agent.wait_for_limit_reset` on, a turn that hits a limit the retries
  could never cover sends the same update itself every 20 s while it waits,
  with `blocked`, `retryAt`, `retryInSec` and `resuming: true`; it then
  re-issues the call, and the next turn-end snapshot replaces the update:
  `{"sessionUpdate": "provider_usage", "provider": "neuraldeep",
  "providerType": "neuraldeep", "blocked": true, "retryAt":
  "2026-09-06T20:59:59Z", "retryInSec": 767, "resuming": true}`.

```json
{
  "sessionUpdate": "provider_usage",
  "provider": "neuraldeep",
  "providerType": "neuraldeep",
  "observedAt": "2026-09-06T17:47:02Z",
  "fetchedAt": "2026-09-06T17:47:10Z",
  "plan": "pro",
  "keyName": "coddy",
  "windows": [
    {"id": "session", "label": "3h", "used": 407, "limit": 15000, "remaining": 14593,
     "usedPercent": 2.71, "resetsAt": "2026-09-06T17:59:59Z", "resetInSec": 777},
    {"id": "week", "label": "week", "used": 9981, "limit": 150000, "remaining": 140019,
     "usedPercent": 6.65, "resetsAt": "2026-09-07T00:00:00Z", "resetInSec": 22378},
    {"id": "day", "label": "day", "usedPercent": 0, "resetsAt": "2026-09-07T00:00:00Z", "resetInSec": 22378}
  ],
  "rate": {"used": 2, "limit": 120, "remaining": 118, "resetInSec": 58},
  "wallet": {"balanceRub": -1229.24, "spentRub30d": 2000.74},
  "blocked": false,
  "unlimitedModels": ["qwen3.6-35b-a3b"],
  "blockedModels": [{"model": "kimi-k2.6", "blocker": "kimi_budget_exhausted",
                     "retryAt": "2026-10-09T20:15:41Z", "retryInSec": 2860119}]
}
```

`blocked: true` comes with `blockers` (`session_exhausted`, `week_exhausted`,
`rpm_exhausted`, `session_cooldown`, `abuse_cooldown`,
`daily_capacity_exhausted`, `key_blocked`, `key_cap_blocked`, `wallet_empty`,
`user_blocked`) and, for the timed ones, `retryAt` / `retryInSec`.
`unlimited: true` marks a key without volume windows; `unlimitedModels` lists
upstream model ids that bypass them on a metered key (a client compares the
part of the model selector after the first `/`). `blockedModels` is the mirror
image: model ids the key may **not** call now, each with its `blocker` and,
when the gate is timed, `retryAt` / `retryInSec`. Such a gate covers part of
the catalogue rather than the chat class, so `blocked` stays `false` and the
account answers for every other model - a client that reads `blocked` alone
shows a healthy account while every request to the selected model is refused.
Match the list the way `unlimitedModels` is matched. A failed read keeps the
previous windows with `stale: true` and `error` (`unavailable`, `invalid`),
except a rejected key: `error: unauthorized` comes without windows, since
numbers read with a key the hub no longer honours are not the account's
numbers any more. `unsupported: true` is answered by the REST route for a
provider type without a source, and together with `disabled: true` for a row
whose usage limits panel is switched off (`providers[].usage_limits_panel:
false`); such a row is never read and the update is never sent for it.

### `background_wake` - A turn nobody typed

A task the model started with `notify_on_finish` wakes the agent when it ends ([Background tasks](../features/background-tasks.md#waking-the-agent-when-a-task-finishes)). Under `coddy acp` the woken turn runs with the client as its sender: its `session/update` notifications arrive outside any `session/prompt` the client sent, and a gated tool inside it is asked with `session/request_permission` like any other. The turn opens with this update, sent before its first message is persisted and in its place: the message is the instruction the model reads, and it is not sent as a `user_message_chunk`, live or on `session/load`.

| Field | Meaning |
|---|---|
| `tasks` | every task the turn reports, in the order they finished |
| `tasks[].id` | the task id (`bg_3`) |
| `tasks[].kind` | `command` or `agent` |
| `tasks[].label` | the command, or the description of a subagent run |
| `tasks[].agent` | the subagent definition behind an agent run |
| `tasks[].status` | `succeeded`, `failed`, `timed_out` or `stopped` |
| `tasks[].exitCode` | the exit code of a command; an agent run's is the pool's and says nothing |
| `tasks[].durationMs` | how long the task ran |
| `tasks[].error` | what went wrong, when the pool recorded something |

```json
{"sessionUpdate": "background_wake", "tasks": [{"id": "bg_3", "kind": "command", "label": "make test", "status": "failed", "exitCode": 2, "durationMs": 90000, "error": "exit status 2"}]}
```

An editor that renders only the standard updates would show an answer nobody asked for, so `coddy acp` follows the update with the same wake as a quoted `agent_message_chunk` at the head of the answer, live and on `session/load`:

```text
> Woken by a finished background task: bg_3 make test, failed, exit 2, 1m 30s
```

`coddy acp --remote` replays a woken turn of the server the same way on `session/load`; it does not follow the server's woken turns live.

### `notice` - A line for the person, not the transcript

The standard live notice, sent only to a client that advertised `clientCapabilities.session.notices` at initialize. It carries what a person should see now and what no transcript should keep: a settings change the agent made itself (`Model: qwen3.8-27b for this session`), a goal that paused because a usage limit was reached.

```json
{
  "sessionUpdate": "notice",
  "severity": "info",
  "title": "Model: qwen3.8-27b for this session"
}
```

`severity` is `info`, `warning` or `error` and is a presentation hint only. `title` stands alone; `description` adds a detail a client may show under it. A notice is not part of the history, so `session/load` never replays one: a client that attaches to a running turn sees the notices that arrive after it.

The same line is carried by the `notice` field of the `session_settings` and `session_goal` updates, which every other surface reads. A client that advertised the capability gets one or the other, never both: its `session_settings` and `session_goal` updates arrive with an empty `notice` field, and the line follows as a `notice`.

### `session_info_update` - The session was renamed

Sent whenever the title the session is listed under moves: the name its first message derived, a name the agent pinned with `session_describe`, a rename an operator made on another surface. A client that keeps a session list in step with the agent renames it along with them instead of showing the name it was created with.

```json
{
  "sessionUpdate": "session_info_update",
  "title": "Ship the release",
  "updatedAt": "2026-10-24T09:12:33Z"
}
```

`title` is always on the wire - a rename carries the new name, and a session nobody names any more carries `null`, which clears the name rather than leaving it standing. `updatedAt` is when the agent announced the change.

The first announcement of a session goes out once the client has registered it, after the `session/new`, `session/load` or `session/resume` response: a rename in that window is about a session the client has not seen yet, and is published with the rest rather than ahead of it.

### `current_mode_update` - Mode changed

```json
{
  "sessionUpdate": "current_mode_update",
  "currentModeId": "agent"
}
```

### `config_option_update` - Session config options changed

Sent after `session/set_config_option`, after `session/set_mode`, or whenever the agent updates session config options to match runtime state (so UI stays aligned).

```json
{
  "sessionUpdate": "config_option_update",
  "configOptions": [
    {
      "id": "mode",
      "name": "Session mode",
      "category": "mode",
      "type": "select",
      "currentValue": "agent",
      "options": [ ... ]
    },
    {
      "id": "model",
      "name": "Model",
      "category": "model",
      "type": "select",
      "currentValue": "openai/gpt-5.6-terra",
      "options": [ ... ]
    },
    {
      "id": "permission_mode",
      "name": "Permission mode",
      "category": "_permission_mode",
      "type": "select",
      "currentValue": "accept_edits",
      "options": [ ... ]
    }
  ]
}
```

## Permission Requests (Agent -> Client, expects response)

These requests are sent when `permission_mode` is `ask` (commands and writes) or `accept_edits` (commands, and writes outside the workspace or into a `.git` folder). Under `bypass` the agent sends `session/request_permission` only for a prompt no mode answers by itself: a `PreToolUse` hook's `ask` and a shell command the [decisions check](../features/decisions.md) did not clear. Set the mode via `session/set_config_option` or a `/permissions` command in the prompt; a new session starts in the mode chosen last.

Under `ask`, a request that belongs to the session itself carries two more options of kind `allow_always` before Reject: `allow_session_bypass` (**Bypass for this session**) and, for a file write, `allow_session_accept_edits` (**Allow edits for this session**). Choosing one approves the call and switches the session's permission mode, which the agent announces with `config_option_update`. A request relayed from a subagent, one a hook forced, and `config_commit` / `config_rollback` do not carry them.


```json
{
  "jsonrpc": "2.0",
  "id": 10,
  "method": "session/request_permission",
  "params": {
    "sessionId": "sess_abc123def456",
    "toolCall": {
      "toolCallId": "call_002",
      "title": "Run: go build ./...",
      "name": "run_command",
      "kind": "execute",
      "status": "pending",
      "content": [
        { "type": "text", "text": "Execute: go build ./..." }
      ]
    },
    "options": [
      { "optionId": "allow", "name": "Allow", "kind": "allow_once" },
      { "optionId": "allow_always", "name": "Allow always", "kind": "allow_always" },
      { "optionId": "reject", "name": "Reject", "kind": "reject_once" }
    ]
  }
}
```

**Response:** the protocol nests the outcome in its own object, which is what editors such as Zed send:

```json
{
  "jsonrpc": "2.0",
  "id": 10,
  "result": {
    "outcome": { "outcome": "selected", "optionId": "allow" }
  }
}
```

A dismissed request answers `{ "outcome": { "outcome": "cancelled" } }`. Coddy also accepts the flat form its own surfaces and some editor extensions send (`{"outcome": "selected", "optionId": "allow"}`), and reads both the same way: the call proceeds unless the outcome is `cancelled` or the chosen `optionId` is `reject`. Picking `allow_always` (or the program-wide `allow_always_<program>` option) also stores a session grant, so the same command does not ask again.

## Elicitation (Agent -> Client, expects response)

Used by the **`question`** tool. Same inbound JSON-RPC pattern as permission requests (client must reply with the same **`id`**).

A client that advertised `clientCapabilities.elicitation.form` is asked through **`elicitation/create`**, the standard way, which such a client renders as a form. A client that never said so keeps getting the Coddy-only **`session/request_question`** described below, so nothing that cannot render a form is sent one.

```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "method": "elicitation/create",
  "params": {
    "sessionId": "sess_abc123def456",
    "toolCallId": "call_003",
    "message": "Pick a stack",
    "mode": "form",
    "requestedSchema": {
      "type": "object",
      "properties": {
        "q1": {
          "type": "string",
          "title": "Pick a stack",
          "enum": ["Go", "Rust"]
        }
      },
      "required": ["q1"]
    }
  }
}
```

One form field per question, named `q1`, `q2` and so on in the order the tool asked them. With ten questions or more the numbers are zero-padded (`q01`, `q02`), so that a client, which renders the fields in the order of the JSON object, still shows them in the order asked. How a question becomes a field:

| Question | Field |
| --- | --- |
| options, and the answer must be one of them (`custom: false`) | a picker: `enum` when no option describes itself, `oneOf` when one does |
| options, several may be chosen (`multiple: true`) | a multi-select `array` carrying the same choices as its `items`; when the user may also answer in their own words (`custom`, the default), an optional text field named after it with `_other` added (`q1_other`) sits beside it, and neither field is required |
| options, and the user may answer in their own words (`custom`, the default) | free text, with the option labels listed in the field's description as suggestions |

A form cannot offer a picker and an escape from it on one field, so a question that allows the user's own answer becomes free text rather than a closed picker. That keeps the contract the model relies on: **an answer that matches no option label is the text the user typed**, and nothing the user writes is rejected for not being one of the offered labels.

**Response:**
```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "result": {
    "action": "accept",
    "content": { "q1": "Rust" }
  }
}
```

`action` is `accept`, `decline` or `cancel`. On `accept` the values of `content` become the answers - one entry for a single-valued field, one per selection for a multi-select, followed by the text of its `_other` field when the user typed one. Coddy checks the values again, as ACP asks of an agent. A question that must be answered with one of its options keeps only the labels it offered, whatever the client let through. A declined or cancelled form answers with no picks at all, which the tool reports to the model as an unanswered question rather than as a failure.

### `session/request_question` - the fallback

Coddy's own question request, kept for a client that does not implement elicitation. The payload is the questions as the tool asked them and the answer is one array of choices per question, where an entry that matches no option label is the text the user typed. A JSON-RPC error, an unreadable result, or a result without `answers` reaches the model as a tool error rather than an empty answer.

```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "method": "session/request_question",
  "params": {
    "sessionId": "sess_abc123def456",
    "requestId": "q_1730000000000",
    "toolCallId": "call_003",
    "questions": [
      {
        "question": "Pick a stack",
        "options": [{ "label": "Go" }, { "label": "Rust" }]
      }
    ]
  }
}
```

**Response:**
```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "result": {
    "answers": [["Go"]]
  }
}
```

## Client Filesystem Methods

The agent can call these methods on the client (if client supports them):

### `fs/read_text_file`

```json
{
  "jsonrpc": "2.0",
  "id": 5,
  "method": "fs/read_text_file",
  "params": { "path": "/absolute/path/to/file.go" }
}
```

### `fs/write_text_file`

```json
{
  "jsonrpc": "2.0",
  "id": 6,
  "method": "fs/write_text_file",
  "params": {
    "path": "/absolute/path/to/file.go",
    "content": "package main\n..."
  }
}
```

## Service tier

The option is available for Codex and for OpenAI providers using the official `https://api.openai.com/v1` API base (with or without a trailing slash), not compatible endpoints such as Ollama. With an empty `api_base`, `OPENAI_BASE_URL` applies when set; otherwise the official endpoint is used. A forward `proxy` does not change this decision.

A supported model offers the `service_tier` select option in the `model_config` category.
Use `session/set_config_option` with a value from that option.
The option has no separate Auto or empty item. An unset session reports `default` as the current option and omits the request parameter.
Selecting `default` explicitly requests Standard, including after Fast; `priority` requests Fast.
The empty value remains a compatibility reset: it clears the session selection and omits the parameter.
The option uses `ultrafast` for Ultrafast and `flex` for Flex where available. `gpt-6.2-sol` and `gpt-6.2-astra` offer only `default` and `priority`.
The session stores the selection and publishes it through `config_option_update` and session settings.
An unknown session value returns invalid params.
A model change clears a selection that the new model cannot offer.
