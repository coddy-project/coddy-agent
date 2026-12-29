# Troubleshooting

What to check when a step of the [Quickstart](quickstart.md) does not go as written: the binary is not found, the configuration does not load, a provider rejects the key, a port is busy, a surface is missing from the build, a bot or a hook stays silent. Each section names the symptom, the usual cause and the fix, and the last one lists what to collect before asking for help. The commands are the same on every platform unless a section says otherwise.

## The binary is not found after the install

**Symptom.** `coddy: command not found` in the terminal that ran the installer, or an editor reports that it cannot start `coddy acp`.

**Cause.** `install.sh` places the binary in `~/.local/bin` and writes a guarded block into the rc file of your login shell that adds the directory to `PATH`; the terminal you installed from has not re-read that file. On Windows `install.ps1` adds `%LOCALAPPDATA%\Programs\coddy` to the user `PATH`, and again the installing terminal does not see it. Editors and other harnesses may spawn the agent through `cmd /c` or `sh -c` without the user `PATH` at all.

**Fix.** Open a new terminal, or refresh the one you have:

```bash
source ~/.zshrc            # or ~/.bashrc
export PATH="$HOME/.local/bin:$PATH"
coddy -v
```

```powershell
$env:Path = [Environment]::GetEnvironmentVariable("Path","User") + ";" + [Environment]::GetEnvironmentVariable("Path","Machine")
coddy -v
```

Give ACP clients the absolute path of the binary instead of relying on `PATH` (`/home/you/.local/bin/coddy`, `%LOCALAPPDATA%\Programs\coddy\coddy.exe`). When several copies exist, `which coddy` names the one a shell runs; update that one with `coddy update`. `make install` from a clone lands in the same `~/.local/bin` for a non-root user. Details: [Install](install.md).

## The configuration does not load, or `coddy -t` reports errors

**Symptom.** A command exits with `load config: ...`, `coddy -t` prints lines that start with the file path, or a setting you wrote has no effect.

**Cause.** The loader reads `--config` or `$CODDY_HOME/config.yaml` (`~/.coddy` by default) and runs on built-in defaults when that file is missing. A `config.yaml` in the current directory is not read unless you name it, so a file edited in the wrong place changes nothing. It decodes leniently: an unknown or misspelled key (`enabled` for `enable`) is ignored rather than rejected, and a value of the wrong shape surfaces later as odd behaviour. A file that fails to parse is recovered from `config.yaml.bak` on a normal load; the check below does not do that, so it reports the file on disk.

**Fix.** Run the check the way the failing command would load the file; `--config PATH` and `--home DIR` select it as for a start:

```bash
coddy -t
coddy serve -t
```

Every problem is printed as `file:line:column: what is wrong`, with an indented `fix:` line and, where the schema has one, a `doc:` line. A syntax error names the line whose arrival stops the file parsing, not the line the parser blames, and a start prints the same line. The exit status is 1 on errors; warnings (`yes` for a boolean, a missing `# yaml-language-server:` header) never fail the check, and a missing file is an error. When the file is clean, go one step further:

```bash
coddy --dry-run                 # the problems and one status line
coddy --dry-run --test-config   # the config report and every probe
```

`--dry-run` probes what the file names: the directories, each provider's model list, the executables of stdio MCP servers, the Telegram token, and for `coddy serve` the listen addresses. Report formats and rules: [Configuration](configuration.md#checking-the-file-from-the-command-line).

## The provider rejects the key or the model id

**Symptom.** A turn ends with an authentication error or an unknown-model error from the provider; `coddy --dry-run` reports `providers[<name>]: cannot reach ...` or `models[<id>]: not in the model list of provider <name>`; `coddy providers list` prints a line that starts with `!`.

**Cause.** Three things have to line up. The first segment of every `models[].model` must equal a `providers[].name` (letters, digits, hyphen and underscore, starting with a letter), and `agent.model` must be one of the `models` entries; the loader reports `models[...]: unknown provider` otherwise. The key is resolved in a fixed order: a literal `api_key` or a `${VAR}` reference expanded when the file loads, then the stdout of `api_key_command`, then the `NAME_API_KEY` environment variable, `NAME` being the provider name in upper case with hyphens turned into underscores (`my-proxy` reads `MY_PROXY_API_KEY`). A reference to a variable that is not set expands to nothing, and the request leaves without a credential. A `type: openai` row with no `api_base` talks to OpenAI itself; a local or third-party server needs `api_base` with `/v1`, and the model id must be one that server lists.

**Fix.**

```bash
coddy providers list     # every provider with the credential source requests actually use
coddy --dry-run          # asks each provider for its model list, checks every models[] entry
```

`providers list` warns about an `openai` row aimed at the official endpoint with nothing to present; `--dry-run` names the address it tried and, for a model the server does not list, the ids it does list (a warning, since some servers serve more than they list). Put the key in `~/.coddy/.env` (`OPENAI_API_KEY=sk-...`), which is read before the file and never overrides the shell. A NeuralDeep row whose key was rejected is repaired with `coddy providers login neuraldeep`, a Codex row with `coddy providers login codex`. Field reference: [config.yaml reference](../reference/config.md#providers).

## Port 12345 is busy, or the API is not served

**Symptom.** `coddy serve` exits with a bind error, `coddy serve --dry-run` reports the `httpserver` address together with the line that set it, or `http://127.0.0.1:12345/` refuses the connection while the process runs.

**Cause.** The address comes from `-H` / `-P`, then `httpserver.host` / `httpserver.port`, then `127.0.0.1:12345`. Another process holds the port - often a `coddy serve --daemon` started earlier - or the HTTP API is switched off for this process with `httpserver.enable: false` or `--http=false`. The default bind is loopback, so a browser on another machine is refused by design.

**Fix.**

```bash
coddy serve status            # a daemon already up? then: coddy serve stop
coddy serve --dry-run         # binds each listen address once and releases it
coddy serve -P 12346          # or httpserver.port in the file
```

For access from other machines bind wider and require a token: `coddy serve -H 0.0.0.0 --auth-token <secret>` (also `CODDY_HTTP_TOKEN` or `httpserver.auth_token`); without a token the process warns that it is reachable without authentication. A listen address is the one setting a running process cannot adopt: under `--daemon` the worker restarts on the new address by itself (exit status 75 asks the dispatcher for a replacement), and so does the systemd user service of `coddy serve install`; in the foreground restart it yourself. Under `--daemon` a port that is held is reported in the terminal that typed the command and retried until it frees. See [coddy serve and the daemon](../operate/serve.md) and [HTTP API](../reference/http-api.md#cli-flags).

## A surface is missing from the build

**Symptom.** `coddy serve` refuses to start with `<key> is true but this binary has no <surface> support (rebuild with -tags <tag>)`; bare `coddy` prints the usage instead of opening the console and `coddy cli` answers `interactive console is not built in`; `coddy serve` with nothing enabled says `no subsystem is enabled`.

**Cause.** The console, the HTTP API, the web UI, the scheduler, the memory subagent, the messenger gateway, the swarm relay and the Prometheus exporter are Go build tags. A plain `make build` (or `go build`, or `go install ...@latest`) produces the lean ACP binary without them. `coddy serve` treats an enabled subsystem the binary cannot run as an error rather than a warning, so a bot that would otherwise be silently offline is refused by name.

**Fix.** Use a release build - the GitHub Release archives, the `.deb` and `.rpm` packages and the Homebrew cask are built with every tag, and the Docker image ships the API, the web UI, the scheduler, the memory subagent, the console and the gateway - or build it yourself:

```bash
make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop computeruse"
```

`ui` needs Node.js and npm (the Makefile runs `ui-build` first). `coddy serve --dry-run` reports a surface this binary was not built with without starting anything. Tag reference: [Build from source](../contributing/build.md#build-tags-reference).

## The web UI answers with the API but no page

**Symptom.** `GET /` returns a short plaintext 404 while `/docs/`, `/v1/models` and the rest of the API work.

**Cause.** Either the binary was linked with `http` but without `ui` - the single-page app is embedded at build time from assets that `make ui-build` generates with npm - or `ui.enable: false` runs the server in API-only mode on purpose.

**Fix.** Rebuild with both tags, `make build TAGS="http ui"` at least, with Node.js and npm on `PATH`; check `ui.enable` in the file. After a rebuild a normal browser reload picks up the new assets. Release binaries carry the UI. See [Build from source](../contributing/build.md) and [HTTP API](../reference/http-api.md).

## An MCP server does not start

**Symptom.** The session starts, but a warning names a server as skipped and its tools are missing from the model's list; under **Settings -> MCP servers** the server shows a shield button.

**Cause.** A server declared in `<workspace>/.coddy/mcp.json` arrived with the checkout, so under the default policy `mcp.project_trust: ask` it stays cold until you approve that exact declaration for that workspace; the warning names the server, the workspace, the digest and the command that approves it, and rewriting an approved entry withdraws the approval. Servers from `config.yaml` and `~/.coddy/mcp.json` are not gated, but their command still has to be on `PATH`, and a server marked `disabled: true` (`"disabled": true` in an mcp.json) is not connected. A server that fails to start never blocks the session: it proceeds with a warning.

**Fix.**

```bash
coddy mcp list               # scope, trust state and the command of every merged server
coddy mcp trust <name>       # prints the declaration, then records the receipt
coddy --dry-run              # resolves stdio commands in PATH, contacts remote servers
```

`coddy mcp list` and `trust` take `--cwd DIR` for another workspace. Over HTTP the same decisions are `POST /coddy/mcp/{name}/trust` and the shield in the web UI. `coddy serve --mcp-project-trust allow` (or `coddy acp`) overrides the policy for one process, which is what a CI job uses. Receipts live in `~/.coddy/mcp-trust.json`. Guide: [MCP servers](../features/mcp.md#workspace-trust-for-project-local-servers).

## The Telegram bot is silent

**Symptom.** The bot never answers, or a `/model` or `/resume` tap changes nothing.

**Cause.** In order of frequency: the binary has no gateway tag (a startup error naming the tag); `gateways.telegram.enable` is true but no token could be resolved (the gateway refuses to start and says to set `gateways.telegram.token` or `TELEGRAM_BOT_TOKEN`); the sender is not allowed - `default_access: admins` or `group:<name>` drops everyone else silently, and `admins` must hold your numeric Telegram user id; the message is in a group and the bot was not addressed (in groups it reacts only to an @mention, a reply to its own message, or `/clear`); another process is polling the same bot, and Telegram hands each update to one long poll only. Text answered but taps ignored, with nothing at `debug`, was the subscription: Telegram remembers the last `allowed_updates` a bot asked for, and a token that once ran under another framework may be subscribed to messages alone. Coddy asks for `message` and `callback_query` on every poll since it hit this itself; `curl https://api.telegram.org/bot<token>/getWebhookInfo` shows what is in force.

**Fix.** `coddy --dry-run` checks the token against the Bot API and names the bot. A connected bot logs `telegram bot connected` at `info`. For a dropped update raise that one component:

```bash
coddy serve --log-level "info,gateway.telegram=debug"
```

or the same in the file under `logger.levels`. At `debug` every update is recorded with the reason it was dropped (access denied, an admin-only chat, a group message not addressed to the bot, a full queue). Silence at `warn` and nothing at `debug` means the update never arrived: check the token, the access lists and other pollers. Guide: [Telegram gateway](../surfaces/gateway.md#debugging-a-chat).

To separate Telegram from the bot, run the bot against the fake Bot API of [tgfake](https://github.com/EvilFreelancer/tgfake) with `CODDY_TELEGRAM_API_BASE` set: you send the messages from a page on your machine, every Bot API call is listed, and a fault can be injected on demand. Guide: [Debugging against a fake Bot API](../surfaces/gateway.md#debugging-against-a-fake-bot-api).

## Hooks or subagent definitions are ignored

**Symptom.** A hook in `<workspace>/.coddy/hooks.json` (or the Claude Code `.claude/settings.json`) never runs and the transcript shows a notice that a hooks file is held; `spawn_agent` answers that a definition comes from a project file that is not approved for this workspace; `coddy hooks list` or `coddy agents list` shows `needs_approval`.

**Cause.** Files at or under the session cwd are project scope and follow `hooks.project_trust` and `subagents.project_trust`. Under the default `ask` they are parsed and listed, but nothing runs or spawns until you approve that exact file for that workspace on the machine running Coddy; the receipt is bound to a digest of the file, so editing it asks again. Your own files (`~/.coddy/hooks.json`, `${CODDY_HOME}/agents`) never need approval. `hooks.enable: false` or `subagents.enable: false` switches the feature off entirely, only the `hooks` key of a Claude Code settings file is read, and `spawn_agent` is never offered in ask mode.

**Fix.**

```bash
coddy hooks list [--cwd DIR]
coddy hooks trust <file>        # e.g. .coddy/hooks.json
coddy agents list [--cwd DIR]
coddy agents trust <name>
```

Both `trust` commands print what they are about to approve and record the receipt (`~/.coddy/hooks-trust.json`, `~/.coddy/subagents-trust.json`). From a remote console or an ACP client the approval belongs on the server: `POST /coddy/hooks/trust` and `POST /coddy/subagents/{name}/trust` with the session workspace as `cwd`. The web UI's Settings > Subagents lists the definitions and approves a project one with the shield of its row, which records the receipt on the server for the workspace of the chat on screen. A checkout you already trust can run under `project_trust: allow`. Guides: [Hooks](../features/hooks.md#project-files-and-trust), [Subagents](../features/subagents.md#scopes-and-project-trust).

## A project marketplace is not synced

**Symptom.** A source or marketplace the project declares in `.coddy/marketplaces.json` is not used: `coddy plugin marketplace update` ends with a line like `? team/skills: declared by <workspace>/.coddy/marketplaces.json, not approved for this workspace`, `plugin install <plugin>@<name>` says the marketplace is not approved, and Settings > Skills shows the row with a note and its check button disabled.

**Cause.** That file arrives with the checkout and decides what is installed into `${CODDY_HOME}/skills`, so its entries follow `skills.project_trust`: under the default `ask` an entry takes effect only once you approve it for that workspace, and an approval is bound to the entry, so a checkout that rewrites it asks again. Under `deny` the entries are listed as switched off and never used.

**Fix.** Approve it in a terminal in the workspace, or with the shield of its row in Settings > Skills:

```bash
coddy plugin marketplace list            # what is declared, and what waits for approval
coddy plugin marketplace trust <name>    # a marketplace by name, a source by its address
coddy plugin install <source>            # a source; a plugin of a marketplace: coddy plugin install <plugin>@<name>
```

Approving installs nothing on its own: the install is the last command.

`/plugin` in a chat cannot approve one. A checkout you already trust can run under `skills.project_trust: allow`. Guide: [Skills](../features/skills.md#project-marketplaces-and-trust).

## A turn stops with a usage limit

**Symptom.** The turn ends with the provider's limit error; the console footer reads `limit reached (resets 20:59)` and the transcript says `Usage limit reached`.

**Cause.** A `429` that names a reset further away than the retry budget covers ends the turn by default. `agent.wait_for_limit_reset` is off because a waiting turn keeps the turn lock and the client stream open the whole time.

**Fix.** `/usage` in the console prints the account breakdown: every window with its percent and reset time, the cooldown, the wallet. Wait for the reset or switch models with `/model`. To have the turn wait by itself, set:

```yaml
agent:
  wait_for_limit_reset: true
  # wait_for_limit_reset_max_ms: 14400000   # at most 4 h per turn, the default
```

A top-level turn then waits for the reset, reports `Usage limit reached · resuming at 20:59` every 20 seconds, and re-issues the same call; Escape stops the wait like any turn. A key the hub rejects reads `key rejected` in the footer and is repaired with `coddy providers login neuraldeep`, or `/login neuraldeep` in the console. See [Console (TUI)](../surfaces/console.md) and the [`agent` reference](../reference/config.md#agent).

## A turn fails with a network error before the provider answers

**Symptom.** A turn ends with `LLM error: provider "<name>" (<address>): ...` and the message closes with `net/http: TLS handshake timeout`, `dial tcp ...: i/o timeout`, `connect: no route to host` or `connection reset by peer`.

**Cause.** The connection to the provider did not come up, or was cut before any output arrived: a saturated or flapping link (a large download in a background task on the same machine is enough), a VPN that reconnects, a proxy that stalls. Such a request never reached the server, so Coddy retries it with a backoff that starts at `agent.llm_retry_base_ms` and doubles, each retry drawing one slot from the `agent.llm_retry_max` shared per-step budget (default 3). That budget is shared between transport retries, first-token re-issues, and consecutive no-answer and output-limit recoveries for the same step; it resets when the model makes progress. The error reaches the turn only when every attempt failed. Two failures of the same family are not retried this way: a host name that does not resolve at all (`no such host`), which is a wrong `api_base` rather than a transient fault, and a stream cut after text was already shown, since a replay would show that text twice. When the retries are spent, or the stream broke after text, the turn itself still goes on: see [A provider fails in the middle of a turn](#a-provider-fails-in-the-middle-of-a-turn).

**Fix.** Check that the address in the error is the one you mean, then whether it answers from this machine:

```bash
coddy --dry-run          # asks every provider for its model list at the configured address
```

When the error still arrives after the retries, the link stayed down longer than the backoff covers. For an unstable link raise the budget; for a provider reachable only through a proxy set `proxy` on its row:

```yaml
agent:
  llm_retry_max: 5
  llm_retry_base_ms: 2000
providers:
  - name: my-proxy
    type: openai
    api_base: https://llm.example.com/v1
    proxy: socks5h://127.0.0.1:1080
```

The opposite case is as common: the machine names a proxy in `HTTPS_PROXY` - a corporate one, a local forwarder, a variable left over from another setup - and that proxy stalls or breaks the handshake while the provider itself is reachable directly. Every row follows that variable unless it says otherwise, so set `proxy: none` on the row that should go direct; the other rows keep the proxy. `coddy --dry-run` names the proxy the environment chose when a provider cannot be reached. More in [Provider proxy](configuration.md#provider-proxy).

```yaml
providers:
  - name: local
    type: openai
    api_base: http://192.168.1.20:8000/v1
    proxy: none
```

Field reference: [`agent`](../reference/config.md#agent), [`providers`](../reference/config.md#providers).

## A turn never answers, or ends with `stream stalled`

**Symptom.** The model starts answering and the text stops mid-sentence; after a while the turn ends with `LLM error: provider "<name>" (<address>): ... stream stalled: no data from the model for 5m0s`, and the text that did arrive stays in the transcript. Or a one-shot run (`coddy -p`) sits for a long time with no output at all, and when it is killed the session log says `generation was interrupted before producing a response (the model had been silent for 25m0s)`.

**Cause.** The stream went silent. The log alone does not establish where the delay occurred. Possible causes include a stuck worker behind a gateway, a proxy or a VPN tunnel that lost the far side without closing the connection, a request the gateway forgot. Coddy bounds that wait in three places:

- the first-token guard, `agent.llm_first_token_timeout_ms` (90 s by default, 5 min for Codex with `high`, `xhigh`, `max` or [Persistent](../features/codex-persistent.md) reasoning), cuts a streamed call that produced nothing and may re-issue it once when the retry allowance and step limit permit;
- the stream idle guard, `agent.llm_stream_idle_timeout_ms` (5 min), cuts a streamed answer whose server sent nothing for that long after its first bytes and keeps what arrived. The step then runs again after a pause, like any failure of the provider in the middle of a turn ([below](#a-provider-fails-in-the-middle-of-a-turn)), and the turn ends with the stall named only when that does not help either;
- HTTP/2 liveness pings close a connection whose peer stops answering within about 45 s, and the request is repeated - that is what tells a dead tunnel apart from a slow model.

When the first-token guard cancels a call without model output, `agent` logs one `WARN` with `reason=first_token_timeout`. The `recovery` field tells you what happened next. `first_token_retry` means the agent scheduled a retry, `max_turns` means the step limit prevented a retry, and `refused` means the run ended without a retry.

For example, `http_status=200 sse_events=1 last_event_type=response.created` means the server started the response but sent no model output. `first_byte_ms` measures the time to the first byte of the last recorded HTTP request. `sse_events` counts decoded Responses events across attempts in this call. `last_event_ms` measures the time from the start of the call to the last event. Unknown event types appear as `unknown`. Neither `response.created` nor keepalive comments extend the wait. A nonempty private reasoning delta stops the timer, but Coddy does not show or log its text.

Use `session`, `run_id` and `call_id` to identify the session, ReAct run and model call. Run and call numbers are local to the process. The record also includes `step` (starting at 1), `max_turns` (`0` means unlimited), `timeout` and `call_reason`. `retries_remaining` shows the shared retry allowance after any reservation. For example, `recovery=max_turns step=165 max_turns=165` means the agent reserved a retry but did not send the request. It does not explain why the model produced no output.

Neither guard applies to a model configured with `stream: false`: its answer arrives in one piece, so the only bound on that call is `providers[].timeout_ms`, and a run killed from outside reports how long the model had been silent.

**Fix.** A guard that fires on a healthy but slow model is a value to raise, not a bug: a large brief on a small server can spend minutes in prompt processing before the first token, and a long answer can pause for a while when the server is preempting requests. Set the guard to what the deployment needs, or to `0` to turn it off, and give a blocking model a request bound instead:

```yaml
agent:
  llm_first_token_timeout_ms: 600000   # ten minutes before the first token
  llm_stream_idle_timeout_ms: 600000   # ten minutes of silence mid-answer
providers:
  - name: slow-hub
    type: openai
    api_base: https://llm.example.com/v1
    timeout_ms: 3600000                # one hour for a stream: false model's whole request
```

With `-log-level debug` the console writes one `llm call finished` line per model call to its log (`logs/cli.log` under the Coddy home; `coddy serve` logs it where `logger.outputs` points), with the call's duration, the time to the first callback (`first_chunk`) and the callback count. A callback may contain usage metadata alone; it is not necessarily the model's first content.

Field reference: [`agent`](../reference/config.md#agent), [`providers`](../reference/config.md#providers).

## A long session becomes slower

Enable the `agent` debug component to separate local work from the provider call, for example with `-log-level 'info,agent=debug'`. Each model call has a `session` and a process-monotonic `call_id`. The existing `llm call finished` and `llm call usage` records carry the same keys.

The additional records contain timing metadata, never message bodies, URLs, headers, credentials or tool arguments:

- `llm request latency` reports `context_refresh_ms`, `outbound_projection_ms` (eviction, rules, images and turn-context projection), `pairing_ms` and `model_call_ms`. Optional `first_meaningful_ms`, `first_reasoning_ms`, `first_text_ms` and `first_tool_ms` distinguish content from usage-only callbacks. Optional `first_responses_event_ms` measures from trace start to the first decoded Responses SSE event across transport attempts within one model call, including `response.created` but excluding pings; that event need not contain model content. OpenAI Responses, Codex and OpenCode Responses use the shared decoder. Context refresh excludes initial system-prompt assembly and compaction itself;
- `llm http request latency` reports at most eight HTTP requests per call, with `request_bytes` (ContentLength, `-1` when unknown), `start_ms`, `round_trip_ms` and observed transport milestones. `sdk_prepare_ms` measures Codex SDK/client preparation including JSON encoding, not pure serialization. `connection_ms` is connection acquisition time; `wrote_request_ms` and `first_byte_ms` are offsets from HTTP transport entry. `round_trip_ms` ends at response headers or a transport error, not the end of the streamed answer. Protocol, status and connection reuse appear only when observed;
- `llm tool dispatch latency` reports `completion_to_dispatch_ms` from provider return to entry into the first executed tool call, before restriction, hook or permission checks. It includes intervening accounting, persistence, rule discovery and diagnostic logging, not tool execution or a permission wait.

These intervals overlap; do not add them together. First-byte time includes client/network/server work and is not server inference time. Headers and stream metadata can arrive before model content. ACP and custom non-HTTP providers have no HTTP milestones. Without agent debug logging, there is no latency collector or timing log. A first-token replay starts a new model call with a new collector. Transport retries share the call's collector; totals and dropped-record counts remain visible past its eight-record cap.

For a bounded live comparison, run the [synthetic Go example](../../examples/diagnostics/request-latency) from the repository root. It uses `config.LoadReadOnly` and the normal provider/authentication/proxy path, never a stored session. Choose a configured streaming model that offers both requested reasoning levels and has an explicit context window.

```bash
mkdir -p dist/request-latency
go run ./examples/diagnostics/request-latency -live \
  -config "$HOME/.coddy/config.yaml" -model codex/gpt-6.1-sol \
  > dist/request-latency/live.jsonl
```

The fixed plan makes at most 12 calls. Context pairs follow short/long/long/short order with an immediate identical repeat each; reasoning stays `xhigh`. The final two pairs hold short context fixed and compare `high` with `xhigh`. Defaults are 64 KiB and 1,800,000 archive bytes, an 8 MiB total message-content budget, a 120 s call deadline and a 30-minute overall bound. For a smaller configured window, reduce `-short-bytes` and `-long-bytes`. The window check uses a two-bytes/token fixture estimate plus headroom, not a tokenizer. Provider refusal, an invalid answer or excessive visible output stops the run without retry.

JSONL contains timing/token metadata and answer-validation results, never model text. Repeats observe cache reuse; they do not force a cache state. Compare actual input, cached, output and reasoning tokens, not fixture bytes alone. Reasoning levels use separate adapter instances, so Codex session headers may differ. Codex does not support the requested `-max-tokens` output cap; the example limits visible text/reasoning to 8192 bytes and cancels on excess, while hidden reasoning is bounded only by the deadline. This measures one synthetic model task, not the entire agent loop or the cause of a real session's cache behavior.

## A provider fails in the middle of a turn

**Symptom.** The answer stops mid-sentence, and the session log shows a notice such as `The provider failed mid-turn (... server error 500: litellm.MidStreamFallbackError ...). The turn went on after a 5s pause (recovery 1 of 2).` The turn then continues on its own. Before this, such a turn ended with the error and waited for the user to type "continue" ([issue #246](https://github.com/coddy-project/coddy-agent/issues/246)).

**Cause.** The provider's lane failed, not the request: a 5xx from a proxy whose fallback also failed, a connection cut, a stream gone silent. A connection the remote host closed reads `connection reset by peer` on Linux and `wsarecv: An existing connection was forcibly closed by the remote host.` on Windows; both are a cut ([issue #389](https://github.com/coddy-project/coddy-agent/issues/389)). An overloaded provider is a lane failure too ([issue #537](https://github.com/coddy-project/coddy-agent/issues/537)). An HTTP `529`, or an overload error the provider sends inside a stream it has already started (for instance `codex stream: received error while streaming: {... "code":"server_is_overloaded" ...}` or Anthropic's `overloaded_error`), is first retried like a `503` while no text has been shown. When those retries are spent, or the overload arrives after text, the turn takes the recovery described below. Before, such an error ended the turn at once. The Codex backend and the OpenCode gateway send the same overload in two more events of the Responses API, `response.failed` and a flat `error` event, which the provider's SDK hands to Coddy as they are. Coddy reads them by the same fields and retries the call the same way, and once the retries are spent the error reads `codex stream: server error 503: server_is_overloaded: ...` ([issue #602](https://github.com/coddy-project/coddy-agent/issues/602)). Before, it read `codex stream: server_is_overloaded: ...` and ended the turn without a retry. A stream event that arrives framed but ends inside its JSON is a cut too ([issue #384](https://github.com/coddy-project/coddy-agent/issues/384)): before the fix it surfaced as the decoder's own text, `codex stream: unexpected end of JSON input` or `openai stream: undecodable SSE frame: {"choices":...`, and ended the turn; now it reads `stream truncated: an event arrived with incomplete JSON (unexpected end of JSON input)` (Codex and Anthropic also spell the cut `invalid character '\n' in string`) or `stream truncated: an event arrived with incomplete JSON (undecodable SSE frame: {"choices":...)` on an OpenAI-compatible server, keeps the text already shown and takes the same recovery. `undecodable SSE frame:` followed by text that is not JSON at all (an HTML error page) means a server or a proxy wrote something else into the stream; the turn ends with that error, and it is not retried. A Codex turn that failed with `stream truncated: an event arrived with incomplete JSON (unexpected end of JSON input)` about five seconds after the model went quiet, recovery after recovery, was not a cut at all: the Codex backend sends a `: keep-alive` comment while the model is silent, and the reader took that comment for an event with nothing in it. Comments and frames without data are skipped now, as they always were on OpenAI-compatible servers. The resilient wrapper retries a call only while nothing has reached the user, so a failure after the first words, or one that outlasts its backoff, reaches the turn. The turn treats it as a breaker:

- the text the user already saw stays in the transcript, and the model is asked to go on from where it stopped rather than start over;
- the pause before the first recovery is five times `agent.llm_retry_base_ms` (5 s by default) and four times longer before each next one (20 s, 80 s), or the pause the provider asked for in `Retry-After` when that is longer, at most 2 minutes;
- after two recoveries in a row the breaker opens and the turn ends with the provider's error, and a call that succeeds closes it again. A subagent and a scheduled run, which nobody can tell to continue, ride out up to five in a row (about six minutes when their hard timeout and turn limit leave room) and write each reconnect into their task log ([Subagents](../features/subagents.md#when-the-provider-connection-drops)). A top-level turn keeps two even in `coddy -p`: whoever runs it sees the error and decides whether to run it again;
- a request the provider refused (a 4xx) is never repeated, a usage or rate limit (429) is left to the backoff and to [`wait_for_limit_reset`](#a-turn-stops-with-a-usage-limit), a Stop during the pause ends the turn as a stop (a deadline ends it with the provider's error), and `agent.llm_retry_max: 0` turns the recovery off together with every other retry.

**Fix.** Nothing is needed for a lane that recovers in seconds. For one that keeps failing, check the provider's status, or put the model behind a gateway with healthier deployments. A longer outage is a reason to raise `agent.llm_retry_base_ms`, which stretches the pauses. A subagent that failed this way keeps its transcript, and its report tells the parent to continue it with `spawn_agent` `resume` rather than start a second subagent on the same task ([Resuming a run](../features/subagents.md#resuming-a-run)).

## A turn ends with `context window exceeded`

**Symptom.** A turn ends with `context window exceeded: the provider refused the request because it does not fit the model's context window (...)`, and the provider's own answer closes the message, for instance `404 Not Found "Context limit is 49152 tokens; prompt=51402 leaves 0 output tokens, below the minimum 16"` or `This model's maximum context length is 8192 tokens`. Before this message, such a turn ended with `LLM error:` and the provider's text alone ([issue #490](https://github.com/coddy-project/coddy-agent/issues/490)).

**Cause.** The request outgrew the window of the model or of the server behind it. Coddy folds the earlier steps of a long turn at the compaction threshold and, when the provider refuses a request as too large, compacts the turn and asks again once, so this message means that did not help: there was nothing left to fold (the prompt and one step), a `PreCompact` hook vetoed the compaction, the summariser failed, or the provider refused the smaller request too. The log line before the message says which, and the message itself says `Coddy compacted this turn and asked again, but the provider refused the smaller request too` when a compaction ran. The same message appears at once when `compaction.auto_enable` or `compaction.enable` is false. A window set above what the server actually runs with makes this likelier: the trigger measures against `max_context_tokens`, and a local server started with a smaller context refuses the request before the trigger fires. The message shows Coddy's estimate of the request, the window it measured against and, when the provider's answer holds them, the provider's own figures.

**Fix.** Run `/compact`, which folds the history together with the prompt that was being answered, and continue the task; or start a new session; or split the task so that one turn reads less. When the provider's limit is below the window the message shows, set `max_context_tokens` of the model entry to the provider's figure so that automatic compaction starts in time ([The context window](../features/compaction.md#the-context-window)). If a single step brings more than the window holds, lower the output limits of the tools that produced it ([`tools.output_limits`](../reference/config.md#toolsoutput_limits)). Field reference: [`models`](../reference/config.md#models), [`compaction`](../reference/config.md#compaction); how the fold works is in [Few long turns](../features/compaction.md#few-long-turns).

## A turn stops before the task is done

**Symptom.** The agent stops working with the task unfinished, and a notice under the last answer says why: `Stopped after 40 steps, the step limit set by agent.max_turns. ...`, or `The answer was cut off at the model's output limit (max_tokens). ...`. The console prints the same line, `coddy -p` writes it to stderr, and a Telegram chat receives it as a message of its own ([issue #255](https://github.com/coddy-project/coddy-agent/issues/255)).

**Cause.** A limit ended the turn, not the model. `agent.max_turns` caps the ReAct steps of one turn at 165 by default. Set it to `0` only to explicitly disable the cap; a subagent takes its limit from its definition's `max_turns`, then `subagents.max_turns`. `max_tokens` on a model caps one answer.

A step that stops at `max_tokens` does not end the turn at once. A replay of the same request would hit the same cap, so the agent adds a short message at the end of the history and asks again. What the message says depends on where the step stopped:

- with no text and no tool call, a thinking model has spent the whole cap on reasoning. The agent leaves that empty step out of the next request, and the message asks the model to keep its reasoning short and to split a large file write or edit into several smaller tool calls;
- in the middle of an answer, the text stays in the history, because you already read it. The message asks the model to continue exactly where it stopped, without repeating what it wrote, and to keep the step short. The continuation streams after the text. The transcript keeps the two assistant messages exactly as they streamed, and the next turn's request, a reload of the web UI, a subagent's report and the reply of a non-streaming request join them into the one text they are;
- in the middle of a tool call, the arguments are cut off: they are not a complete JSON document. The agent does not run the call and does not ask you to approve it, its row closes as failed, and neither the transcript nor the next request carries it. Calls the model wrote whole before it run as usual. The message names the tool, says the call was cut off and not run, and asks the model to make it again as several smaller calls.

The agent asks up to twice in a row. Each retry takes one of the `agent.llm_retry_max` extra attempts and one step of `agent.max_turns`, and `agent.llm_retry_max: 0` turns the recovery off. A step that is not cut off starts the count again, and so does a new message from you. A cut-off step that also ran whole calls does not: those calls restart the `agent.llm_retry_max` allowance, but the step was cut off all the same. On the last step `agent.max_turns` allows there is no room for a retry, and the turn ends with the output-limit notice. A subagent and a scheduled run, which nobody can tell to continue, recover the same way. The turn ends with the notice only when the model is cut off again after those retries.

**Fix.** Send a message to let the agent continue, or raise the limit that the notice names. An output-limit notice after the retries means the model's `max_tokens` is too small for how it works: a thinking model needs room for its reasoning and the answer.

```yaml
agent:
  max_turns: 240        # a larger step limit for this task
models:
  - model: openai/gpt-5.6-terra
    max_tokens: 32000
```

Set `max_turns: 0` only when deliberately disabling the step cap.

## `brew` says `No Cask with this name exists`

**Symptom.** `brew install --cask https://github.com/coddy-project/coddy-agent/releases/latest/download/coddy.rb` prints `Cask 'coddy' is unavailable: No Cask with this name exists` and offers a cask with a similar name. Or `brew install --cask coddy` stops with `Refusing to load cask coddy-project/coddy-agent/coddy from untrusted tap coddy-project/coddy-agent`.

**Cause.** Current Homebrew loads a cask only out of a tap. It reads a URL or a path to a `.rb` file as a cask name, and no tap carries a cask by that name. A tap that is not Homebrew's own stays untrusted until you trust it or install from it by the full name.

**Fix.** Install from Coddy's tap by the full name; Homebrew adds the tap and trusts the cask:

```bash
brew install coddy-project/coddy-agent/coddy
```

A Coddy that an older Homebrew installed from the URL belongs to no tap, so `brew upgrade` never offers it a new release. Reinstall it from the tap; `brew uninstall` leaves `~/.coddy` in place:

```bash
brew uninstall --cask coddy
brew install coddy-project/coddy-agent/coddy
```

See [Install](install.md#macos-homebrew).

## The sessions disk is almost full

**Symptom.** **Settings → System** shows **Disk low** or **Disk full** beside the meter of the sessions disk, and the `CoddyDiskLow` rule of `examples/prometheus/coddy-rules.yml` fires after five minutes. **Cause.** Both warn when the disk that holds `sessions.dir` (`~/.coddy/sessions` unless set) has under 512 MiB free, a fixed value. Session bundles, with the files uploaded into them and their tool output, and a log file nothing rotates are what grow. **Fix.** In **Settings → Sessions** tick old sessions and delete them, or empty the archive ([Sessions](../features/sessions.md)). Cap the file of `logger.file` with `logger.rotation.max_size_mb` and `logger.rotation.max_files`, and trim the daemon's `~/.coddy/logs/serve.log`, which every restart appends to. The page reads the disk again within 15 seconds.

## `coddy update` refuses to overwrite a packaged binary

**Symptom.** `coddy update` changes nothing, names the package that owns the installation, prints the package manager command and exits 1; or it points at `brew upgrade`.

**Cause.** A `coddy` that `apt`, `dnf` or Homebrew put on disk is tracked by that tool's database. Overwriting `/usr/bin/coddy` in place would leave the database describing a build that is gone, and the next `apt upgrade` would quietly put the old version back. `coddy update` asks `dpkg-query -S` and `rpm -qf` who owns the file, and recognises a `Caskroom` or `Cellar` path as Homebrew's.

**Fix.**

```bash
sudo coddy update -y                                    # fetches the .deb or .rpm, verifies it, hands it to the package manager
sudo apt-get install ./coddy_<newer>_linux_amd64.deb    # or: sudo dnf install ./coddy_<newer>_linux_amd64.rpm
brew upgrade --cask coddy                               # the cask; a formula install takes: brew upgrade coddy
```

A copy under `~/.local/bin` or a build of your own is untouched by any of this and keeps updating itself. See [Update](update.md#installations-owned-by-a-package-manager).

## Termux says `has unexpected e_type: 2` or `Bad system call`

**Symptom.** In Termux on Android, `coddy` stops at once with `error: ".../coddy" has unexpected e_type: 2`. Or it starts, but a provider request fails with `x509: certificate signed by unknown authority` or `lookup ... on [::1]:53: ... connection refused`, or the process dies with `Bad system call`.

**Cause.** That is the Linux build. A Termux that targets Android 10 or later starts every program through Android's linker, which loads position-independent executables only, and the Linux build is a static one. Where Termux starts it directly, it looks for certificates and for `/etc/resolv.conf` at Linux paths Android does not have, and some Android versions forbid a system call it makes.

**Fix.** Install the Android build, `coddy_X.Y.Z_android_arm64.tar.gz` (or `_amd64` on x86_64), which the install script picks in Termux. Running the script again replaces the Linux binary in place:

```bash
curl -fsSL https://coddy.dev/install.sh | bash
coddy -v
```

In a Termux session that was open during the install, `coddy` is found only after `source ~/.bashrc` or in a new session. See [Android (Termux)](android.md).

## The Docker image stops with `exec format error` on an arm64 host

**Symptom.** On a Raspberry Pi, an arm64 server or any other `aarch64` host, `docker run ghcr.io/coddy-project/coddy-agent` exits at once with `exec /bin/coddy: exec format error`, although `docker image inspect` reports `Architecture: arm64`. A host with `qemu-user-static` registered runs the image anyway, slowly, under emulation.

**Cause.** The `linux/arm64` variant of the images published from 0.8.3 to 1.2.85 carries an x86-64 `/bin/coddy`: a default value on `ARG TARGETARCH` in the Dockerfile replaced the platform BuildKit was building for ([issue #482](https://github.com/coddy-project/coddy-agent/issues/482)). Docker labels a variant with the platform it was asked for, whatever binary is inside.

**Fix.** Pull an image published after 1.2.85, or build one on the host from the repository with BuildKit (see [Docker](docker.md#prerequisites)). To see what a variant carries, copy the binary out, since the image has no shell:

```bash
docker pull ghcr.io/coddy-project/coddy-agent:latest
c=$(docker create ghcr.io/coddy-project/coddy-agent:latest)
docker cp "$c:/bin/coddy" ./coddy-from-image && docker rm "$c"
file ./coddy-from-image   # ARM aarch64 on an arm64 host
```

A build from source that stops at the first `FROM` with `failed to parse platform` ran on the legacy builder: install the `buildx` plugin, or build with `docker buildx build`. See [Checking the platforms of the image](docker.md#checking-the-platforms-of-the-image).

## Windows notes

- **Paths.** The binary is `%LOCALAPPDATA%\Programs\coddy\coddy.exe`; config and sessions live under `%USERPROFILE%\.coddy\`. Use `$env:USERPROFILE`, not `$HOME`, which differs between Windows PowerShell and Git Bash.
- **Shell.** `run_command`, `api_key_command` and hooks run through `pwsh`, then Windows PowerShell, then `cmd.exe`, in that order of preference; Unix builds pick `bash`, then `sh`. Write commands for PowerShell.
- **`make`.** The Makefile needs a Unix-like shell: run it from Git Bash (or WSL, MSYS2), not from `cmd` or PowerShell. The `ui` tag also needs Node.js and npm on `PATH`.
- **`npm --prefix`.** When `make ui-build` fails with `npm error enoent ... open '...\package.json'`, the npm on the machine mishandles `--prefix`. Build the UI inside its directory, then let `make` pick up the prebuilt assets:

  ```bash
  (cd external/ui && npm install && npm run build:go)
  make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop computeruse"
  ```

- **Updates from scripts.** `coddy update -y` installs without asking and does not start Coddy, so it fits a CI step with no console.
- **Editing `config.yaml`.** Windows line endings and the byte order mark Notepad writes are read and dropped, and a save puts the file's line endings back, so editing the file in any Windows editor is safe. The exception is the encoding: a file saved as **Unicode** (UTF-16) rather than **UTF-8** is refused by name - `the file is UTF-16 LE text, not UTF-8` - and has to be re-saved. Notepad's Save As dialog has the encoding next to the Save button; most other editors call the right one "UTF-8 without BOM".
- **Editors.** Configure ACP clients with the absolute `coddy.exe` path (see the first section).

## Collect diagnostics

Before asking for help, gather what a reader needs to reproduce the setup without the secrets:

```bash
coddy -v                          # the version (dev when the build embedded none)
coddy -t                          # the config report; api_key and token values are never echoed
coddy --dry-run --test-config     # every probe, the ones that passed included
coddy providers list              # providers and the credential source each one uses
coddy mcp list                    # MCP servers, scope and trust state
coddy hooks list                  # hook files and their trust state
coddy agents list                 # subagent definitions and their trust state
coddy serve status                # the daemon: pid, config, log and worker
```

Logs follow the same knobs on every long-running command: `--log-level` takes a bare level (`debug`, `info`, `warn`, `error`) or a spec that raises one component, such as `info,gateway.telegram=debug`; `coddy acp` and `coddy serve` also take `--log-output stdout|stderr|file|both`, `--log-file` and `--log-format text|json`. The console never logs to the terminal: its records go to `<home>/logs/cli.log` (`--log-file` moves them). A daemon appends to `~/.coddy/logs/serve.log`. For a reproduction over the protocol:

```bash
coddy acp --log-level debug
```

The same settings persist under `logger` in `config.yaml` (`level`, `levels`, `outputs`, `file`, `format`). Reference: [Configuration](configuration.md), [`logger`](../reference/config.md#logger).
