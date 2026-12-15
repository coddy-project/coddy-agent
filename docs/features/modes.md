# Operating modes

A session runs in one of three modes, `agent`, `plan` or `ask`. The mode decides which tools the model is offered on a turn and, for `plan` and `ask`, which calls may run at all. This page lists what each mode allows, how plan mode hands its document over to implementation, how plan and ask mode are enforced when a call executes, and how to switch on every surface. The mode is separate from the permission mode (`ask`, `accept_edits`, `bypass`), which decides when the agent prompts before a command, file write or HTTP request; the two combine.

## The three modes

### `agent`

The default, made for implementing, refactoring, debugging and running things. The model is offered every built-in in the registry - the read tools of the other two modes plus file writes and edits, the shell with its background tasks, the todo checklist, the staged config tools, the plan tools and `spawn_agent`, plus the full [`http_request`](http-requests.md) tool - and the tools of every connected MCP server. Which of those calls prompt you first is the permission mode's business, not the operating mode's.

### `plan`

Made for design documents, specs and the investigation that precedes a change. The model is offered a fixed allowlist:

- `read`, `keep_result`, `glob`, `grep` and `print_tree` for the repository;
- `websearch` and `webfetch` for the web, plus `http_request` for `GET` and `HEAD` without a body, file uploads or `output_file`;
- `run_command`, with `background_list`, `background_output`, `background_wait` and `background_stop`, so a slow read-only command need not be waited on;
- `question`, and the read-only `config_get` and `config_changes` (staging and committing a configuration change stay in agent mode);
- `plan_write`, `plan_list` and `plan_read` for the plan document;
- `load_skill`, and `spawn_agent`, whose child stays in plan mode;
- `coddy_docs_search` and `coddy_docs_read` for Coddy's own documentation ([Built-in documentation](built-in-docs.md));
- `run_evals_tool` for scripts using offered tools;
- the tools of connected MCP servers.

No built-in file writes and no todo tools: once the plan is ready, implementation happens in agent mode. The same list is enforced again when a call runs (see [Plan and ask mode at execution time](#plan-and-ask-mode-at-execution-time)).

### `ask`

Made for questions about the codebase, review, diagnosis and web research. The built-in allowlist includes `read`, `keep_result`, `glob`, `grep`, `print_tree`, `websearch`, `webfetch`, `http_request` (with the same limits as in plan mode), `question`, `load_skill`, `coddy_docs_search`, `coddy_docs_read` and `run_evals_tool`. There is no shell, plan, todo or config tool and no `spawn_agent`. Enabled tools of connected MCP servers are also offered, directly and through `run_evals_tool`. The prompt directs read-only use, but MCP writes are not technically prevented.

### What they share

The allowlists are fixed in `internal/agent.ToolSetForMode`; agent mode is unrestricted. `load_skill` exists only while `skills.auto_discovery` is on, and `spawn_agent` only while `subagents.enable` is; a subagent definition's own `mode` applies only under an agent-mode parent. Each mode renders its own system prompt from the embedded `agent.md`, `plan.md` or `ask.md`, replaceable through `prompts.dir` with `prompts.agent_prompt`, `plan_prompt` and `ask_prompt` ([config reference](../reference/config.md#prompts)). A toolset - the one the session picked with `/toolset` or the one its model names - can narrow the offer further ([Toolsets](../getting-started/configuration.md#toolsets)); the mode's list always applies first and a toolset never adds a tool to it. The choice is stored with the session in `session.json`.

Enabled API v2 extensions can add modes through `contributes.modes[]`. A custom mode uses `agent`, `plan`, `ask` or `empty` as its base and may add its own tools and prompt. Extension tools can also join a built-in mode through their `modes` list. The same resolved policy controls the model's tool definitions and execution-time checks on every surface. `GET /coddy/modes` lists the modes; `/v1/models` marks their rows with `profile: true`. If a custom mode's extension is disabled or removed, the session falls back to `ask`. See [Extensions](extensions.md#extensions-api-v2).

![Custom Debug and Review modes in the composer](../assets/extensions/extensions-custom-mode-dark-1280.png)

*Modes contributed by enabled extensions appear in the same menu as the built-in modes.*

![The mode menu in the web UI composer](../assets/modes-menu-dark-1280.png)

*The Mode menu of the web UI composer lists Agent, Plan and Ask; the model, the reasoning level and the permission mode follow it on the row.*

## Plan mode and the plan document

In plan mode the model records its design with `plan_write`, which writes `plans/<slug>.plan.md` into the session bundle: YAML frontmatter (`name`, `overview`, `todos`) and a markdown body. `plan_list` and `plan_read` find and reread those files. After every `plan_write` Coddy publishes a `plan` session update whose checklist entries come from the frontmatter, so any ACP client shows a preview, and persists a `plan_document` row in `messages.json` for the web UI.

The web UI renders that row as the plan document card in the chat column:

- **Collapsed**: the title (`name`, else the slug, with the file path as tooltip), a one-line description, and **Discard** and **Run plan** in the footer.
- **Expanded**: the rendered markdown by default; the eye toggle switches to the markdown line editor, which holds the body without the frontmatter and autosaves through `PUT /coddy/sessions/{id}/plans/{slug}` about 600 ms after the last keystroke. The pane grows with the document instead of scrolling inside itself.
- **Discard** (`DELETE` on the same route) marks the plan discarded: the card stays in the transcript, muted, with its controls disabled, and the plan leaves the plan-mode system prompt.
- **Run plan** sends the next prompt with `metadata.runPlanSlug` (`_meta` `coddy.dev/runPlanSlug` over ACP). Run plan is disabled while the session has an active turn. When the turn ends, you can run the plan again unless you discarded it. Coddy switches the session to agent mode, injects the plan body into the system prompt and runs the turn. The switch is the session's like `/agent`: a mode override armed with `--once` or `--count=N`, `/plan` or `/ask`, ends with it, so the plan is carried out in agent mode and never under the plan or ask tool set ([Session settings](session-settings.md)). A session in ask mode refuses to run a plan (below). The session todo list is not filled from the plan. The plan body stays with that turn for as long as it can still be continued - a turn stopped on a permission prompt renders its system prompt again when the answer arrives, so the text is held in the bundle (`pending_plan_context.json`) and released once the turn is over.
- In a subagent child transcript the card has no footer and its editor is read-only.

The portable route, for a client without that hook, is to switch to agent mode and mention `@plans/<slug>.plan.md` in the prompt. Details: [Web UI](../surfaces/web-ui.md#plan-document-card-plan-mode-transcript), [ACP protocol](../reference/acp-protocol.md#design-plans-plan-mode).

![The plan document card in the web UI, with Discard and Run plan](../assets/plan-document-card-dark-1280.png)

*The card `plan_write` leaves in a plan-mode chat: the plan's name and summary with Discard and Run plan; the model's answer below repeats the plan.*

## Plan and ask mode at execution time

Both restricted modes limit what the model is offered, and both check every tool call against their list again when it is about to execute. A model can replay a call from earlier history recorded in another mode, or name a tool it was never shown, and a provider can ignore the list it was given. A call outside the set is not executed:

- the tool result is `error: tool "write" is not available in Ask mode because it is not read-only` in ask mode, and `error: tool "write" is not available in Plan mode because it is outside the plan tool set; the user can switch to Agent mode to use it` in plan mode. The model is re-prompted with that refusal;
- over HTTP the stream carries the call as cancelled with the same text;
- approving such a pending call with *allow always* records no grant, and the same check runs when a permission answer resumes the call, so a write approved after the session moved to plan or ask mode is refused too.

Plan and ask mode check the arguments of `http_request` as well as its name, including in scripts. Allowed requests still follow the normal [HTTP permission rules](http-requests.md#permissions). A script cannot prompt for approval; call the tool directly if approval is needed.

Both modes pass MCP tool names to the MCP layer, as in agent mode. A call to a disconnected server or a disabled tool is rejected there ([MCP servers](mcp.md#permission-model)). Workspace trust and toolset restrictions still apply, including to scripted calls.

The remaining ask boundaries apply to built-in tools. A `metadata.runPlanSlug` on `POST /v1/responses` with `model` `ask` is answered with `409` before the turn starts, and the same hook over ACP is refused with an error. A `@plans/<slug>.plan.md` mention is inlined as reading material rather than run, also in a turn that `/ask --once` or `--count=N` puts in ask mode and in a turn that `/agent --once` lends an ask session. The memory subagent recalls but never saves. `spawn_agent` is not offered, so an ask turn cannot delegate. The deterministic operator commands typed as the prompt (`/compact`, `/plugin`) are outside this boundary. The happy paths are `features/plan_mode.feature`, `features/ask_mode.feature` and `features/ask_mode_http.feature`.

![The composer in ask mode](../assets/modes-pill-hero-dark-1280.png)

*The composer in ask mode: the pill takes the green outline of the mode, plan mode takes the orange one.*

## Switching on each surface

| Surface | How |
|---|---|
| Web UI | the **Mode** pill in the composer, next to **Model**, or `/agent`, `/plan`, `/ask` typed or picked from the `/` menu; the pill's choice travels as the top-level `model` of `POST /v1/responses`; the pill shows the mode of the session on screen and a new chat starts in `agent` ([Session settings](session-settings.md#web-ui)) |
| Console | `/agent`, `/plan` or `/ask` in the chat, or `--mode agent\|plan\|ask` at launch, which also combines with `-c`, `--resume` and `-p`; in `--remote` mode the command switches the server's session |
| ACP | `session/set_config_option` with `configId` `mode` and `value` `agent`, `plan` or `ask` (preferred), or the legacy `session/set_mode` with `modeId`; the agent answers with `current_mode_update` and `config_option_update`, and `session/new` advertises the three in `configOptions` and `modes` |
| HTTP API | `model` set to `agent`, `plan` or `ask` on `POST /v1/responses` or `POST /v1/chat/completions`; `GET /v1/models` lists the three with `owned_by` `coddy`, and `metadata.model` picks the backend |
| Telegram | `/agent`, `/plan` or `/ask` |
| Scheduler | `mode:` in the job file frontmatter, `agent` when omitted |

Every command also takes `--once` or `--count=N`, which switches the mode for the next turn or the next N turns and then returns to the session's own: `/plan --once how would you split this package?` plans one answer and leaves the session in agent mode. The commands work the same over ACP and HTTP, sent as the start of the prompt text ([Session settings](session-settings.md)).

A one-shot run picks the mode the same way: `coddy --mode ask -p "..."` is prompted to answer without changing the workspace; MCP tools can still write. Surface guides: [Console (TUI)](../surfaces/console.md), [Web UI](../surfaces/web-ui.md), [ACP protocol](../reference/acp-protocol.md), [HTTP API](../reference/http-api.md), [Telegram gateway](../surfaces/gateway.md), [Scheduler](../operate/scheduler.md).
