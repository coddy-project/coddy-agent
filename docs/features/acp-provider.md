# ACP agent as a model

A `type: acp` provider runs a local program that speaks the [Agent Client Protocol](https://agentclientprotocol.com) on stdio - `claude-agent-acp`, `codex-acp`, `opencode acp`, `zcode-acp-server`, `pi-acp`, another `coddy acp` - and serves it as a model. You pick it in the model selector like any other model, and every surface shows its answer as it streams: the console, the web UI, ACP editors, the Telegram gateway.

The agent behind the model is a whole agent. It brings its own system prompt, its own tools and whatever sandbox it has, and it runs them in the session's workspace. Coddy sends it the conversation, shows what it reports, and asks you when it asks for permission. Coddy does not forward its MCP servers, rules or skills to the agent: the agent never calls a Coddy tool, so a turn on such a model is one request and one answer.

## Configure

```yaml
providers:
  - name: claude
    type: acp
    acp:
      command: claude-agent-acp
      modes: {plan: plan, ask: plan}
models:
  - model: claude/default
```

`acp.command` is the program, looked up on `PATH`, and `acp.args` its arguments. The model id after the provider name selects one of the agent's own models: `default` keeps the model the agent starts with, and anything else must be a model the agent offers (Settings lists them, see [Settings and the dry run](#settings-and-the-dry-run)). A model id may contain slashes, as `coddy acp` names its models (`coddy/neuraldeep/qwen3.8-27b`).

Coddy advertises the parameterized model picker capability (`clientCapabilities._meta.parameterizedModelPicker`) to every agent. An agent that does not know the key ignores it; one that knows it may expose a base model and its parameters as separate session options instead of serialized model variants such as `grok-4.7[context=256k,reasoning_effort=high,fast=true]`. A saved id of that serialized form keeps working: Coddy selects its base model (`grok-4.7`) and applies the serialized parameters through the parameter options the agent exposes, so the id keeps its old meaning. A parameter the agent no longer exposes is left at the agent's own value; the serialization also carried single-value parameters that cannot take another value. Use the plain base model id instead when the agent's own preserved parameter choices should stand. An exact model id an agent still offers is always selected as-is. `default` remains the Coddy sentinel for the agent's own current model; when the agent itself offers a model literally named `default`, Settings lists that model as `default[]` so it can still be selected.

| Agent | `command` / `args` | Sign-in | `modes.plan` / `modes.ask` |
| --- | --- | --- | --- |
| Claude Code | `claude-agent-acp` | the Claude CLI login | `plan` |
| Codex | `codex-acp` | `auth_method: api-key` with `OPENAI_API_KEY` in `env`, or a ChatGPT login of the Codex CLI | `read-only` |
| OpenCode | `opencode`, `[acp]` | OpenCode's own providers | `plan` |
| ZCode | `zcode-acp-server` (with `process: per_session`) | ZCode's own provider file | `plan` |
| Coddy | `coddy`, `[acp]` | its own `config.yaml` (give it a `CODDY_HOME` of its own in `env`) | `plan` / `ask` |
| Pi | `pi-acp` | Pi's own Google AI Ultra login (`/login google-ai-ultra`) | none; leave `modes` unset |

Another Coddy as the agent reads a `config.yaml` of its own and offers the models listed there. The screenshots on this page run this row.

```yaml
providers:
  - name: coddy
    type: acp
    acp:
      command: coddy
      args: [acp]
      env:
        CODDY_HOME: ~/.coddy-agent
      modes: {plan: plan, ask: ask}
models:
  - model: coddy/default
  - model: coddy/neuraldeep/qwen3.8-27b
```

A leading `~` in the command, an argument, `cwd` or an `env` value is your home folder.

The other keys of the `acp` block:

- `env` - variables added to the environment the agent starts with. The agent inherits Coddy's environment, so an `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` Coddy has may take precedence over the agent's own login; set the variable here, to a value or to an empty string, to choose what the agent sees.
- `cwd` - a fixed folder for the agent and every session it opens. When it is empty, each session opens in the workspace of the Coddy session it serves. `${CWD}` in any value is that workspace, and the agent is then started once per workspace.
- `auth_method` - the id of the authentication method Coddy passes to the ACP `authenticate` call after the agent starts, for an agent that refuses sessions until a client authenticates it. `codex-acp` with an API key needs `api-key`.
- `permissions` - `ask` (default), `allow` or `deny`, see [Permissions](#permissions).
- `modes` - the agent's own mode for each Coddy mode, see [Plan and ask mode](#plan-and-ask-mode).
- `process` - `shared` (default) or `per_session`, see [The agent process](#the-agent-process).
- `system_prompt` - optional literal text appended to the agent's system instructions, subject to ACP v1 capability support, as described below.
- `idle_timeout_ms` - how long the agent stays up after its last call; 0 means sixty minutes.

On the provider row, `proxy` reaches the agent as its environment: `inherit` (the default) leaves Coddy's proxy variables as they are, `ALL_PROXY` included, `none` removes them, and a proxy URL sets `HTTPS_PROXY` and `HTTP_PROXY`, sets `NO_PROXY` to the loopback addresses and removes `ALL_PROXY`, so the agent's own local traffic stays direct. Whether the agent honours them is up to the agent. `timeout_ms`, when positive, bounds each prompt. `api_base`, `api_key` and `api_key_command` are not read.

## Pi

Sign in to Google AI Ultra inside Pi with `/login google-ai-ultra`. Coddy connects to Pi through `pi-acp`. Model calls do not use Pi's Google token. Put `pi-acp` on `PATH`. If `pi` is not on `PATH`, set `PI_ACP_PI_COMMAND` to the path to `pi`.

```yaml
providers:
  - name: pi
    type: acp
    acp:
      command: pi-acp
      # env: {PI_ACP_PI_COMMAND: pi}
      permissions: ask
models:
  - model: pi/default
```

`pi/default` uses the model Pi starts with. To select another model, use an id Pi offers, as described in [Settings and the dry run](#settings-and-the-dry-run).

Pi runs its own tools. `permissions: ask` applies only to permission requests Pi sends to Coddy; Coddy cannot intercept actions Pi performs without asking. Pi's session options are thinking levels, not read-only modes, so leave `modes` unset. Coddy refuses plan and ask turns when their mode mapping is unset.

## Pi and Google AI Ultra

A row whose command is `pi-acp` (a path such as `/usr/local/bin/pi-acp` counts, and so do `pi-acp.exe` and `pi-acp.cmd`) shows the Google AI Ultra monthly allowance in the usage panel: the console footer, `/usage`, the web UI and `GET /coddy/providers/{name}/usage`. Coddy runs `pi auth print-bearer-token --provider google-ai-ultra`, then reads `remainingPercentage` and `resetTime` from `https://generativelanguage.googleapis.com/v1alpha:getUsagePerUserQuota`. The bearer is used for that one GET. It is not logged, it is not put in the usage snapshot, and model calls stay on unmodified `pi-acp`. Coddy does not sign in to Google.

`PI_ACP_PI_COMMAND` in the row's `acp.env` or the inherited environment overrides the `pi` executable. Without it, Coddy uses the `pi` program next to `pi-acp` when the command is a path, otherwise `pi` on the effective `PATH`. Sign in inside Pi with `/login google-ai-ultra`, not through Coddy's `/login`.

The panel is one window, `month`. Percent used is 100 minus `remainingPercentage`. This is the monthly subscription allowance, separately from model-call limits. Per-model `usedPercentage` values are shares of that same pool, not separate caps, so they are not shown. A missing `remainingPercentage` is a failed read. Other ACP commands are not read. Set `providers[].usage_limits_panel: false` in YAML to stop the read. The Settings switch stays hidden for type `acp`, because that switch is chosen by provider type and this source is the `pi-acp` command only.

![Pi usage panel with 40% remaining and 60% of the monthly allowance used](../assets/acp-provider/pi-usage-month-dark-1280.png)

*An example Google AI Ultra monthly allowance with 40% remaining and 60% used.*

The account is provider-wide. Rows whose `command`, `acp.cwd`, or `acp.env` contains `${CWD}` cannot select one shared Pi profile, so Coddy does not read their quota. Arguments in `args` do not affect this check.

`acp.env` configures only the spawned Pi process. The quota GET uses `providers[].proxy`, never `acp.env`. Coddy expands a leading `~` in the Pi process environment as it does for ACP.

## A session on an agent

A Coddy session is bound to one ACP session of the agent. The first turn opens it and sends the conversation so far; every later turn sends only the new message, and the agent keeps its own history, tool results included. Coddy's own system prompt is not sent: the agent has its own, and Coddy's describes tools the agent cannot call. To opt in to additional system-level instructions, set `providers[].acp.system_prompt` to literal text. Coddy sends only that text as `systemPrompt` with `mode: append` on `session/new`, `session/load` and `session/resume`, only when the agent advertises ACP v1 `sessionCapabilities.systemPrompt`. A configured prompt with no support fails session setup; Coddy never sends it as user text. Coddy does not implicitly include its own prompt, secrets or rules. The config loader expands `$VAR` and `${VAR}` in raw YAML as it does for other settings; write `$$` for a literal dollar sign. ACP performs no further interpolation. Do not put secrets in this text. The agent determines how to apply the appended instructions. The runtime block Coddy adds to every turn (the time, the todo checklist) is sent after the message.

![ACP provider settings with an example system prompt](../assets/acp-provider/acp-provider-system-prompt-dark-1280.png)

*The optional system prompt field in ACP provider settings.*

After a process restart, Coddy uses a durable journal to restore a compatible agent session when the agent supports it and the recorded history and defaults make restoration safe. Otherwise, when safe, it opens a new ACP session and replays the conversation. A rewind, edited message, compaction, workspace change or regenerate can also require a new session. A prompt with an uncertain outcome is not sent again, even after a restart.

What the agent reports while it works:

- its text streams as the answer and its reasoning as reasoning;
- each of its tool calls is a tool row like those of Coddy's own tools, titled by what it works on (`Read README.md`, `read notes.txt`), with what it was given and what it produced. A call the agent announces by the tool's name alone is titled by the programmatic tool name when the agent reports one (`fs_read_file README.md`), which is what tells the same kind of call apart on an agent whose titles are that bare; without it the row appears once the agent names the file or the command it works on, or when the call ends. These are the agent's own tools; Coddy does not run them;
- an answer the agent ends without any text reads `(the agent finished without a message)`, and one it stops short of an ordinary end says why, for example `(the agent stopped: it reached its output limit)`.

![The agent's answer under its two tool calls, the test run open with its command and its output](../assets/acp-provider/acp-provider-answer-dark-1280.png)

*An answer of an agent: its tool calls are rows of their own, the test run open with its command and its output.*

The transcript keeps a bounded preview of each call, and the session stores its full output separately: the rows come back after a reload, in the console and in an editor that loads the session, and a row's full output is a click away.

An agent writes a line, runs a tool, writes the next line, and all of it is one answer. The rows stand where that happened: the transcript records how much of the answer stood written when each call was announced and cuts the answer there, so a turn read back after a reload looks as it did while it ran. A session written by an older Coddy has no such marks, and its calls stand before the whole answer, as they did then.

When the agent later supplies a more specific title, Coddy stores it. Standard ACP plan entries update the session checklist. The supervisor, compaction summary, conversation replay and export use bounded excerpts of stored agent reports; Coddy does not verify the reported actions. **Run plan** sends the selected saved plan document to the agent.

The line a finished turn leaves under its answer - how long it ran and how much it wrote - carries no generation speed here. An agent streams its answer around waits of its own, so what it writes per second says nothing about a model.

The model id selects the agent's model through the agent's model option, the session's reasoning level sets the agent's reasoning option when that option offers a value of the same name, and the session's mode selects the agent's mode through `acp.modes`. An agent that puts a boolean thinking toggle into the reasoning category beside the option that carries the levels keeps it as a toggle: its `false` and `true` are not treated as levels unless the toggle is the only reasoning option. A turn that names no reasoning level undoes the level an earlier turn wrote, restoring the value the same option held before the override; an option the agent has since moved, replaced or removed is left to the agent. A model or mode a turn does not name goes back to what the session started with, so a choice of an earlier turn never sticks.

A message written while the agent works goes to the [message queue](message-queue.md), and a **steer** one is read at once: such a turn is one call with no step of Coddy's inside it, so its step boundary is the agent's prompt. Coddy interrupts that prompt and starts the turn again carrying the message, the way Stop with a waiting queue does by hand. The agent keeps its own ACP session and goes on from what it had done, and its answer so far stays in the transcript. A message that asked to wait for the turn changes nothing: the agent finishes first.

Stop cancels the agent's prompt the way the protocol asks. The agent's work so far stays in the answer, the next message goes on in the same session, and the cancelled prompt is never sent again: a request that would repeat it fails instead, since the agent may already have acted on it. When the agent does not confirm the cancellation within ten seconds, Coddy closes its ACP session (the next message starts a new one from the transcript) and leaves the prompt twenty more seconds to end; after that it stops the agent process, which with `process: shared` also ends the prompts of the other sessions it serves.

## Plan and ask mode

In plan and ask mode a session promises not to write. The agent's tools are not Coddy's, so Coddy keeps that promise by putting the agent into one of its own read-only modes: `acp.modes.plan` and `acp.modes.ask` name it (the table above has the mode of each agent). If the key for the session's mode is not set, the turn is refused with a message naming the key, and `coddy --dry-run` warns about it.

On top of that, every permission request the agent sends in plan or ask mode is refused, including `switch_mode`, whatever `acp.permissions` says. If an agent supplies plan text with a refused mode switch and then cancels its prompt, Coddy returns that text; in plan mode it also saves a plan document and reports an error if saving fails. An agent that writes without asking (Claude's `bypassPermissions`, ZCode's `yolo`, or a tool you allowed always earlier) is held only by the mode.

## Permissions

Coddy applies `PreToolUse` hooks to permission requests the agent sends and, when enabled, checks execute requests with the decision system. A hook can deny a request or force a prompt; a decision check can also force a prompt, even under automatic approval. If the session is in plan or ask mode, or if `acp.permissions` is `deny`, Coddy refuses the request before running `PreToolUse` or checking the command. If a hook returns `allow` or the decision system finds the command safe, Coddy can approve the call once without prompting, even under `acp.permissions: ask`. This never applies to a mode switch or a request that requires explicit confirmation. Forced prompts do not offer allow always. A hook cannot rewrite an agent-side call; a requested rewrite is refused. These checks cannot block actions the agent takes without asking. `PostToolUse` observes bounded output when the agent reports a completed call; it cannot change the call.

`acp.permissions` sets the default for requests that pass those checks:

- `ask` - you answer, in the same prompt Coddy's own tools use, on whatever surface holds the session. The prompt stands under the row of the agent's call (the console and an editor title it `Agent:` and the call's title), shows what the agent said about the call, and offers three choices - allow, allow always when the agent offers it, and reject. The web UI labels them Allow, Allow always and Reject; the other surfaces show the names the agent gives them. Under the `bypass` permission mode the request is allowed without asking, and under `accept_edits` an edit is, unless a check forces a prompt or refuses it;
- `allow` - requests are allowed once unless a check forces a prompt or refuses them;
- `deny` - every request is refused.

![The permission prompt of an agent's write request in the web UI, with its Allow, Allow always and Reject choices](../assets/acp-provider/acp-provider-permission-dark-1280.png)

*The agent asks to write a file: the prompt stands under the call's row, as it does for Coddy's own tools.*

A `switch_mode` request in agent mode requires an explicit one-time approval, even under automatic approval. A request nobody answers is refused, not cancelled, so the agent goes on with its turn. Allow always is the agent's own "always": the agent keeps it on its own side. Coddy keeps an ACP-only, in-memory session grant when an unambiguous execute request with an exact command is explicitly allowed always. The prompt names the local provider row, session directory, process directory and exact command; only the same row, process configuration, directories and exact command can reuse it. Coddy tool grants are separate, and ask-every-time turns do not use or create these grants. Automatic approval requires an allow-once option; an allow-always option requires an explicit choice.

The Telegram bot approves the tool calls of its chat agent without asking, since the admin who set the bot up decided that. An agent's request is not one of them, so the bot asks in the chat with buttons, as it does for a subagent, and the tap decides.

## What an agent does not do

An agent answers inside a session. Coddy can also send its advertised `/compact` command as maintenance, as described in [Context compaction](compaction.md#agent-side-compaction). Other calls outside a session's turn do not reach it:

- local compaction skips an `acp` model in its summarizer chain and needs another configured summarizer; agent-side compaction is separate;
- titles and tags of a new chat use `agent.model` (or, when it is not set, the first configured model); when that is an `acp` model, they use the first model in alphabetical order that is not;
- the goal check needs `supervisor.model` set to another model, and the memory subagent `memory.model`: a delegation to the memory subagent does not run on an agent otherwise;
- Improve prompt in the web UI's composer uses the first model in alphabetical order that is not an agent;
- `/v1/chat/completions` and `/v1/responses` with an `acp` model as a direct model answer 400; the agent profiles (`agent`, `plan`, `ask`) work with it;
- a restricted subagent cannot use an ACP-backed model, even with a mode mapping, because Coddy cannot enforce its tool policy;
- a turn a messenger restricts (a sender who is not an admin of the bot) is refused: the restriction holds Coddy's tools, not the agent's.

When the agent sends `usage_update`, the context ring shows the tokens in use (`used`) and the window size (`size`) for that model only. Coddy tracks token consumption separately.

## The agent process

One agent process serves every session of a provider row (one per workspace when a value of the block names `${CWD}`), each session in an ACP session of its own. It starts on the first call, stays up for `idle_timeout_ms` after the last one, and stops with Coddy (`coddy serve`, `coddy acp`, the console). A process that dies is started again on the next call; Coddy restores a compatible safe session when possible, otherwise it replays the transcript in a new session when safe.

`process: per_session` gives every Coddy session a process of its own. `zcode-acp-server` needs it for two sessions to answer at once: it runs one prompt at a time per process.

An agent can be another Coddy (`coddy acp`), which can have `acp` rows of its own. Each Coddy passes `CODDY_ACP_DEPTH` one higher to the agent it starts, and a Coddy whose own `CODDY_ACP_DEPTH` is 3 starts no agent, so a chain of agents that start each other ends after three.

The agent may call none of the protocol's file system and terminal methods (`fs/*`, `terminal/*`): Coddy advertises neither capability, and the agent reads, writes and runs commands with its own tools.

## Settings and the dry run

In Settings → LLM providers, a row of type `acp` shows the ACP agent block in place of the API fields.

![Settings, LLM providers: a row of type acp that runs coddy acp with a CODDY_HOME of its own](../assets/acp-provider/acp-provider-settings-dark-1280.png)

*An `acp` row that runs `coddy acp`: the command, its argument and the agent's own `CODDY_HOME`.*

The Models list at the end of the row asks the saved row's agent for its models: save the row first, since the form does not start a program it has not saved. `default` is the model the agent starts with, and the others are the models it offers. As on every provider row, the plus adds `<row>/<id>` to Logical models and the check takes it out again.

![Settings, LLM providers: the Models list of the coddy row with default, neuraldeep/qwen3.8-27b and neuraldeep/gemma-4-31b](../assets/acp-provider/acp-provider-models-dark-1280.png)

*The models `coddy acp` offers. `default` and `neuraldeep/qwen3.8-27b` are in Logical models, the plus adds `neuraldeep/gemma-4-31b`.*

A logical model of the row is a model of the composer's selector like any other, shown by the model's name with the full id in its tooltip.

![The composer's model selector with default and qwen3.8-27b, the two logical models of the coddy row](../assets/acp-provider/acp-provider-model-picker-dark-1280.png)

*The model selector with the two logical models of the `coddy` row.*

`coddy --dry-run` starts each agent, opens a session to read its models, checks that the configured model ids are among them, accepts a serialized variant id when the agent offers its base model, and warns about a missing `modes.plan` or `modes.ask`.

## Cursor provider

Cursor uses the same ACP transport through its own provider type. Install Cursor's `agent` CLI on the machine running Coddy. Before the first session, sign in through the Cursor card or Settings → LLM providers in the web UI, or run `agent login` in a terminal. A minimal configuration is:

```yaml
providers:
  - name: cursor
    type: cursor
models:
  - model: cursor/default
```

The Cursor preset in the web UI and console creates a Cursor provider row. Existing `type: acp` rows continue to use standard ACP; a command or authentication method does not turn one into a Cursor provider. Settings shows a compact Cursor account control, not the generic ACP agent block. It shows the CLI connection status and offers sign-in and sign-out. Sign-out runs `agent logout` and affects every row and terminal using the same native CLI profile. Coddy does not read or copy Cursor credentials. If `agent login` succeeds but `agent status` cannot confirm the account, the sign-in result is completed with `connected:false` and an error; Coddy does not assume the account is connected.

![Cursor provider settings](../assets/acp-provider/cursor-provider-settings-dark-1280.png)

*The Cursor account field uses the shared compact provider-auth controls.*

![Cursor provider settings showing sample team spending without all limit fields](../assets/acp-provider/cursor-team-spending-partial-dark-1280.png)

*When Cursor omits limit fields, Coddy marks the data as incomplete rather than implying unlimited spending.*

Settings and onboarding list models through `agent models`, retaining bracketed IDs returned by the CLI. The CLI does not enumerate parameter values; enter supported overrides in the model ID. Personal CLI quota is not reported. For a saved Cursor row, **Check team spending** explicitly requests the signed-in member's spending using a separate `NAME_CURSOR_ADMIN_API_KEY` on the server and the saved proxy. For CLI sign-in, status, sign-out and model discovery, explicit proxy URLs must use HTTP or HTTPS.

The Cursor provider handles Cursor's questions, plans and todo updates through the session's question and plan surfaces. It shows reported subagent tasks as tool rows. When Cursor supplies valid inline image data, Coddy displays the image; otherwise it shows a tool row with the reported path without reading it. A plan is saved in the session and accepted without an additional confirmation.

Cursor runs as a local agent with its own tools and inherits the process environment. Coddy handles permission requests the agent sends, but cannot intercept actions the agent performs without asking. Plan and ask modes rely on the agent's read-only modes, as described above. Use this provider only when you trust the agent and the workspace access you give it.

### Use Cursor on a Swarm node

1. On the machine running the Coddy node, install Cursor's `agent` CLI and sign in under the OS account that runs `coddy serve`. Add the Cursor provider and `cursor/default` model shown above to that node's configuration;
2. [Join the node to your relay](../operate/swarm.md#running-one). In the web UI, connect to the relay and select the node on the **Swarm** map;
3. Close the map, start a new chat, and choose `cursor/default` from **Model** in the composer.

The relay forwards the chat to the node. The node runs `agent acp` in the session's workspace and uses its own Cursor CLI profile. Configure Cursor on the node, not on the relay or the machine running the browser. The map shows Coddy nodes; it does not list Cursor-managed environments or worker pools.

## Troubleshooting

- `authentication required; set acp.auth_method to one of: ...` - the agent wants a client to authenticate it. Sign the agent in on its own, or set the method it lists (with the key it reads in `env`).
- `acp.modes.ask of provider "..." is not set` (or `acp.modes.plan`) - the session is in that mode; set a read-only mode of the agent for it.
- `the agent's last prompt in this conversation ended without a clear outcome` - a request repeated the last message after a cancelled or failed prompt the agent may have acted on, and Coddy did not send it again. Send a new message.
- `exited` with the agent's stderr - the agent stopped. The next call starts it again; run the command by hand to see why.
- `Session is not active` from ZCode - two sessions asked one ZCode process at once; set `process: per_session`.
