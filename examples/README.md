# Examples and e2e harnesses

## Naming

Paired HTTP, ACP, and console (CLI) scripts share the same stem after the
prefix; the CLI twins live in **`cli/`** and drive the interactive TUI in a
pty (see the CLI section below):

| Stem | HTTP | ACP |
|------|------|-----|
| **`smoke_gateway`** | **`httpserver/http_smoke_gateway.py`** | **`acp/acp_smoke_gateway.py`** |
| **`e2e_models`** | **`httpserver/http_e2e_models.py`** | **`acp/acp_e2e_models.py`** |
| **`e2e_web`** | **`httpserver/http_e2e_web.py`** | **`acp/acp_e2e_web.py`** |
| **`e2e_todo`** | **`httpserver/http_e2e_todo.py`** | **`acp/acp_e2e_todo.py`** |
| **`e2e_memory`** | **`httpserver/http_e2e_memory.py`** (a `remember` turn persisted by the memory subagent, the `memory` task row and its read-only child transcript) | **`acp/acp_e2e_memory.py`** (a seeded note recalled, a `remember` turn persisted, the fact asked again in a fresh session so it can only come from disk, the child bundle under `subagents/`) |
| **`e2e_background`** | **`httpserver/http_e2e_background.py`** (task list, live output, stop, 404) | **`acp/acp_e2e_background.py`** (persisted `background/<id>/meta.json` plus `output.log`) |
| **`e2e_preview_publish`** | **`httpserver/http_e2e_preview_publish.py`** (self-contained: the scripted model of tgfake and a **`coddy serve`** with **`tools.preview_publish`** on, so the published-preview origin runs as its subsystem; publishing asks for permission and the answer goes over **`POST /coddy/sessions/{id}/permission`**, the address is under the configured **`public_url`** and the fixed origin answers it, a dot-file of the project is neither copied nor served and the root is never listed, the copy does not follow the project, republishing under the same name keeps the address, **`preview_unpublish`** ends it) | - |
| **`e2e_preview_server`** | **`httpserver/http_e2e_preview_server.py`** (asked in an operator's words to run a folder on a web server, the model calls **`preview_server`**: the address in the answer, the running **`server`** task with its **`url`** and no hard timeout, the page and its ES module over http with a script content type, an edit served fresh, `.env` hidden, the request log as the task output, stop taking the address down) | - |
| **`e2e_background_wake`** | **`httpserver/http_e2e_background_wake.py`** (self-boots **`coddy serve`** on the scripted model of **tgfake**, no key: a failing command started with **`notify_on_finish`** wakes the agent; **`background_wake`** on **`GET /coddy/events`**, the woken turn's relay opening with the **`background_wake`** frame, the marker in **`GET .../messages`**, the task row's **`notify_on_finish`**; then the woken turn's permission prompt answered through **`POST .../permission`**) | **`acp/acp_e2e_background_wake.py`** (self-boots **`coddy acp`** on the same model: the **`background_wake`** update and the quoted note outside any **`session/prompt`**, no user message for the instruction, **`session/request_permission`** inside the woken turn, **`session/load`** replaying the wake) |
| **`e2e_subagents`** | **`httpserver/http_e2e_subagents.py`** (trust route, `spawn_agent` run as an `agent` task, read-only child transcript, parent-only History, catalog with declared bounds; then a detached child's permission prompt: `pending_permission` on the task row, `subagent_permission` on `GET /coddy/events`, answered against the child session) | **`acp/acp_e2e_subagents.py`** (`coddy agents trust`, persisted `agent` task plus the child bundle inside the parent's, with the parent link) |
| **`e2e_hooks`** | **`httpserver/http_e2e_hooks.py`** (catalog with the held project file, the notice row in the transcript, `POST /coddy/hooks/trust` then a turn that runs the approved hook, `untrust`) | **`acp/acp_e2e_hooks.py`** (user-scope `PreToolUse` / `PostToolUse` recorder hooks see a real `run_command`, the project-scope hook stays held until `coddy hooks trust .coddy/hooks.json`, then runs on the next turn) |
| **`e2e_toolcalls_persist`** | **`httpserver/http_e2e_toolcalls_persist.py`** | **`acp/acp_e2e_toolcalls_persist.py`** |
| **`e2e_compact`** | **`httpserver/http_e2e_compact.py`** (`/compact` prompt + REST endpoint); **`httpserver/http_e2e_compact_auto.py`** (self-boots a server whose model has no `max_context_tokens`: the `GET /v1/models` window equals the provider's listing and every `usage_update` size, and the session compacts by itself); **`httpserver/http_e2e_compact_clients.py`** (the sender, a second tab on the composer stream and an idle viewer all read the context usage fall after `/compact`, REST compact and an automatic compaction); **`httpserver/http_e2e_compact_chain_recall.py`** (a measurement, not part of `test_httpserver.sh`: how many seeded facts survive repeated compactions, by round, with the summary rows and the cached input tokens; run it with a binary from `main` and one from a change, same `RECALL_SEED`, and compare) | **`acp/acp_e2e_compact.py`** (also auto threshold via tiny-window config) |
| **`e2e_skills_slash`** | **`httpserver/http_e2e_skills_slash.py`** | **`acp/acp_e2e_skills_slash.py`** |
| **`e2e_rules`** | **`httpserver/http_e2e_rules.py`** | **`acp/acp_e2e_rules.py`** |
| **`e2e_mentions`** | **`httpserver/http_e2e_mentions.py`** (`GET /coddy/workspace/file`, `attachments[].source.startLine`/`endLine`, the typed `@file:N-M` grammar, `400` for lines past the end) | **`acp/acp_e2e_mentions.py`** (typed `@file:N-M`, a `resource` with a `#L5-5` URI fragment, refused range past the end) |
| **`e2e_config`** | **`httpserver/http_e2e_config.py`** (stage, confirm-commit, rollback; server config ends unchanged) | **`acp/acp_e2e_config.py`** (temp config copy; staged file, commit snapshot, rollback) |
| **`e2e_scheduler_api`** | **`httpserver/http_e2e_scheduler_api.py`** | (REST is HTTP-only) |
| **`e2e_scheduler_agent`** | **`httpserver/http_e2e_scheduler_agent.py`** | **`acp/acp_e2e_scheduler_agent.py`** |
| **`e2e_plan_files`** | **`httpserver/http_e2e_plan_files.py`** | **`acp/acp_e2e_plan_files.py`** |
| **`e2e_ask_mode`** | **`httpserver/http_e2e_ask_mode.py`** (ask profile reads, never writes; agent on the same session writes) | **`acp/acp_e2e_ask_mode.py`** (`session/set_mode` ask, then agent) |
| **`e2e_remote`** | **`httpserver/http_e2e_remote.py`** (self-boots authenticated + local servers) | (HTTP-only) |
| **`e2e_login`** | **`httpserver/http_e2e_login.py`** (self-boots servers behind the web UI sign-in: the account from `CODDY_HTTP_USER` / `CODDY_HTTP_PASSWORD` and from `coddy serve set-password`, the anonymous 401s, the cookie, the CSRF refusal, config redaction, sign-out, bearer parity, `login.enable: false`) | (HTTP-only) |

## Layout

| Path | Role |
|------|------|
| **`config.demo.yaml`** | Shared YAML for demos (models, scheduler, skills dirs, logger placeholder **`__E2E_LOG_PATH__`** where scripts rewrite it). It names no permission mode, which is not configuration: a script that renders it into a temporary home writes **`{"permissionMode": "bypass"}`** into **`<home>/permission-mode.json`** before Coddy starts. |
| **`build_coddy.sh`** | **`make build TAGS="http scheduler memory cli gateway"`** then **`./build/coddy -v`**. |
| **`httpserver/`** | HTTP Python harnesses, **`test_httpserver.sh`**, **`docker.sh`**. |
| **`acp/`** | ACP Python harnesses and **`test_acp.sh`**. |
| **`cli/`** | Console TUI harnesses and **`test_cli.sh`** (pty-driven, Linux-only), plus **`cli_e2e_windows_service.py`** (native elevated Windows SCM lifecycle and daemon fallback). |
| **`gateway/`** | **`tg_e2e_offline.sh`** (wrapper **`test_gateway.sh`**): the Telegram bot against the fake Bot API and scripted model of **[tgfake](https://github.com/EvilFreelancer/tgfake)**, no Telegram and no LLM involved (bash, Git Bash on Windows included). |
| **`prometheus/`** | **`coddy-rules.yml`**, the alert rules for the exporter of **`coddy serve`**, and **`coddy-rules.test.yml`**, their **`promtool test rules`** cases (CI runs them from a pinned `prom/prometheus` image). |
| **`grafana/`** | **`coddy-dashboard.json`**, the Grafana dashboard over the exporters of one or many **`coddy serve`** processes (a swarm: every agent and relay is a target), and **`docker-compose.yaml`** with **`targets.yml`**, Prometheus and Grafana on the host network with the dashboard and the rules of **`prometheus/`** provisioned (`docs/operate/monitoring.md`, *The Grafana dashboard*). |
| **`shared/`** | **`scheduler_e2e_common.py`**, **`plan_e2e_common.py`**, **`ask_e2e_common.py`** for paired e2e harnesses; **`wake_e2e_common.py`**, the stand of the **`e2e_background_wake`** scripts (the scripted model of **tgfake** with a tool rule, a home and a config pointing at it, **`coddy serve`** on demand). |
| **`skills_fixture/`** | Bundled skill for slash-command HTTP demo (copied into **`$CODDY_HOME/skills_fixture`** by **`test_httpserver.sh`**). |
| **`agents_fixture/`** | Project-scope subagent definitions: **`.coddy/agents/marker-reporter.md`** (read-only, reports the `MARKER:` line of a named file), which each **`e2e_subagents`** script copies into its work dir and approves before the spawn, and **`.coddy/agents/echo-runner.md`** (`permission_mode: ask`, `background: true`, runs one named command), which the HTTP script approves for its detached-prompt phase. |

## Request latency experiment

`diagnostics/request-latency` is a Go example, not a Coddy subcommand. It compares synthetic context sizes and reasoning levels through the configured provider's normal proxy/authentication path. It requires `-live`, never reads session history, and stops on the first error without retry. The fixed plan is capped at 12 calls and an 8 MiB message-content budget. Run its offline tests with `go test ./examples/diagnostics/request-latency`.

See [A long session becomes slower](../docs/getting-started/troubleshooting.md#a-long-session-becomes-slower) for the live command, timing definitions, context-window checks and Codex output-limit caveat. It is deliberately not part of the normal e2e runners or test suite's live work.

## Telegram offline stand

```bash
./examples/build_coddy.sh
./examples/test_gateway.sh                        # boots tgfake --llm and coddy serve --gateway, sends "hello", checks the reply, /clear then /resume back, then a background wake: the woken turn's note and answer in the chat
TG_E2E_KEEP=1 ./examples/test_gateway.sh             # leaves both running and prints the chat page URL
RICH_MESSAGES=true ./examples/test_gateway.sh
```

Knobs: **`TG_PORT`** (18790), **`LLM_DELAY`** (50ms), **`TG_VERBOSE`** (one line per Bot API call), **`CODDY_BIN`**, **`TG_E2E_METRICS=1`** (also turns the Prometheus exporter on and scrapes it after the chat; needs a binary built with **`TAGS="gateway metrics"`**), **`CODDY_TGFAKE_BIN`** (a prebuilt tgfake; unset builds the version **`go.mod`** pins). The same variable feeds every script here that starts tgfake (**`shared/wake_e2e_common.py`**, **`cli/capture_wake.py`**, `npm run check:telegram`). Guides: [Integration tests with tgfake](../docs/contributing/tgfake.md), [Debugging against a fake Bot API](../docs/surfaces/gateway.md#debugging-against-a-fake-bot-api).

## HTTP gateway

From the repository root:

```bash
./examples/build_coddy.sh
./examples/test_httpserver.sh
```

Optional port: **`./examples/test_httpserver.sh 19900`**.

**`test_httpserver.sh`** order: **`http_smoke_gateway`**, **`http_e2e_scheduler_api`** (REST CRUD plus on-disk **`$CODDY_HOME/scheduler/*.md`**), **`http_e2e_models`**, **`http_e2e_web`**, **`http_e2e_todo`**, **`http_e2e_memory`**, **`http_e2e_skills_slash`**, **`http_e2e_rules`**, **`http_e2e_mentions`** (ranged `@file:3-4` attaches only those lines, both as `attachments[].source` and typed), **`http_e2e_background`**, **`http_e2e_preview_server`**, **`http_e2e_preview_publish`** (self-contained: no key), **`http_e2e_subagents`** (`POST /coddy/subagents/marker-reporter/trust`, `spawn_agent` run as an `agent` task with its child session, read-only child transcript, parent-only History, catalog with declared bounds; then the `echo-runner` fixture asks for its command after the parent's reply, and the prompt is read from `pending_permission` on the task row, replayed by `GET /coddy/events`, answered against the child session and announced settled), **`http_e2e_toolcalls_persist`**, **`http_e2e_compact`**, **`http_e2e_compact_auto`** (a model without `max_context_tokens` compacts at the window its provider reports, the one the web UI ring shows; SKIP without a NeuralDeep key), **`http_e2e_compact_clients`** (three clients of one session read the context usage fall after every kind of compaction; SKIP without a key), **`http_e2e_scheduler_agent`**, **`http_e2e_plan_files`** (plan mode **`plan_write`** to **`plans/e2e-plan.plan.md`**, then **`metadata.runPlanSlug`**), **`http_e2e_ask_mode`** (**`model: ask`** reads the note and refuses the write, **`model: agent`** on the same session writes it), **`http_e2e_config`** (staged uci-like config edit, Russian confirm-commit, rollback from the snapshot; the server config ends the script unchanged), **`http_e2e_remote`** (auth gate, config redaction, workspace parity, local fallback), **`http_e2e_login`** (the web UI sign-in: the form from the environment and from `coddy serve set-password`, an anonymous browser refused, the cookie opening the API and the event stream, a cross-site write refused, sign-out, a bearer client unaffected), **`http_e2e_background_reap`** (a background process that outlived a killed coddy is found and reaped). All steps run every time and need a working models backend where the LLM is called.

Docker-only smoke:

```bash
./examples/httpserver/docker.sh
```

## ACP stdio

```bash
./examples/build_coddy.sh
./examples/test_acp.sh
```

Order: **`acp_smoke_gateway`**, **`acp_e2e_models`**, **`acp_e2e_web`**, **`acp_e2e_todo`**, **`acp_e2e_skills_slash`**, **`acp_e2e_rules`**, **`acp_e2e_mentions`** (typed `@file:3-4` and a `#L5-5` resource fragment hydrate only those lines), **`acp_e2e_config`** (staged config edit into a temp config copy, Russian confirm-commit, rollback), **`acp_e2e_memory`**, **`acp_e2e_background`**, **`acp_e2e_subagents`** (`coddy agents trust` before the spawn, persisted `agent` task plus the child bundle nested in the parent's, linked back to it), **`acp_e2e_hooks`** (user-scope recorder hooks around a real `run_command`, a held project hook approved with `coddy hooks trust` mid-session), **`acp_e2e_toolcalls_persist`**, **`acp_e2e_compact`**, **`acp_e2e_scheduler_agent`**, **`acp_e2e_plan_files`** (plan file on disk plus run via **`_meta.coddy.dev/runPlanSlug`**), **`acp_e2e_ask_mode`** (**`session/set_mode`** **`ask`**: read-only tool calls and no artifact, then **`agent`** writes it), **`acp_remote`** (the ACP client against a remote `coddy serve`), **`acp_e2e_remote_subagents`** (a project definition approved on the server through `POST /coddy/subagents/{name}/trust`, then a `spawn_agent` run whose call streams back to the remote ACP client and whose child session is persisted server-side only).

Environment overrides: **`CODDY_BIN`**, **`CODDY_CONFIG`**, **`SESSION_ROOT`**, **`SESSION_ID`**, **`BASE_URL`**, **`MODEL`**, etc. (see each script docstring).

**`acp/provider_e2e.sh`** is not part of **`test_acp.sh`**: it checks the other direction, Coddy as the ACP client of a local agent (the **`acp`** provider type, **`docs/features/acp-provider.md`**). For each of **`claude-agent-acp`**, **`codex-acp`**, **`opencode acp`**, **`zcode-acp-server`** and **`coddy acp`** found on **`PATH`** it writes an **`acp`** row into a temporary home and runs **`coddy -p`** three times: an answer in agent mode, the next turn of the same conversation (**`-c`**), an answer in ask mode. It calls real models through the agents, so each agent must already be able to answer on its own; **`ACP_E2E_AGENTS`**, **`ACP_E2E_<AGENT>_ENV`** and **`ACP_E2E_CHILD_CODDY_HOME`** are described in its header.

The scripts that run **`coddy acp`** with the operator's own home (no **`--home`**, no **`CODDY_HOME`**: **`acp_smoke_gateway`**, **`acp_e2e_models`**, **`acp_e2e_web`**, **`acp_e2e_todo`**, **`acp_e2e_mentions`**, **`acp_e2e_config`**, **`acp_e2e_background`**, **`acp_e2e_toolcalls_persist`**, **`acp_e2e_compact`**, **`acp_e2e_plan_files`**, **`acp_e2e_ask_mode`**) leave its **`permission-mode.json`** alone, so their sessions start in the mode the operator chose last (**`ask`** without the file) and the scripts allow every **`session/request_permission`** themselves. The others make a temporary home and start it in **`bypass`**, except **`acp_e2e_background_wake`**, whose stand starts it in **`ask`**.

## Single demos

```bash
export CODDY_BIN="$PWD/build/coddy"
export BASE_URL="http://127.0.0.1:19876/v1"
export CODDY_HOME=...   # for http_e2e_scheduler_api when not using test_httpserver.sh
export WORK_DIR=...
python3 examples/httpserver/http_smoke_gateway.py
```

**`http_e2e_scheduler_agent.py`** expects an already running **`coddy serve`** and **`BASE_URL`**, **`CODDY_HOME`**, **`WORK_DIR`** matching that process (as set by **`test_httpserver.sh`**).

## Console TUI e2e (`cli/`)

`./examples/test_cli.sh` runs every console scenario against a live model
(default **`MODEL=neuraldeep/qwen3.8-27b`**; the provider key resolves from
**`NEURALDEEP_API_KEY`**, or the runner copies that single line from
`~/.coddy/.env` into each script's temp `CODDY_HOME/.env`).

The driver (**`cli/cli_tui_driver.py`**) spawns `coddy cli --plain --theme
dark` in a pty via **pexpect** and emulates the screen with **pyte** —
Linux-only, and the python deps are mandatory (no silent skip):

```bash
python3 -m pip install -r examples/cli/requirements.txt
```

Every script gets an isolated temp `CODDY_HOME` and workdir; assertions
target persisted session artifacts (`sessions/<id>/...`) plus deterministic
screen chrome. Knobs: `CLI_E2E_ONLY=<stem>` (one script),
`CLI_E2E_CORE=1` (fast subset), `CLI_E2E_KEEP=1` (keep temp dirs),
`CLI_E2E_TIMEOUT` (per-script seconds, default 600).

CLI twins cover: smoke, models, web, todo, skills slash, rules, mentions (ranged `@file:3-4`), memory,
background, background wake (`cli_e2e_background_wake.py`: no model at all - the scripted model of
tgfake - the local console woken into a turn that shows nothing of its own and a `/tasks` row
that says `woke the agent`, its permission modal, then the same over `--remote` against a
self-booted `coddy serve`), one-shot input (`cli_e2e_print_input.py`: no model at all - a scripted
model the script serves itself records every request - prompts piped into `-p`, read with `-i` and
redirected into `-p -` arriving byte for byte, piped data attached under a typed prompt, a
`while read` loop kept whole by `--no-stdin`, refused input sending nothing, and a bare `-p` on a
pty), the message queue (`cli_e2e_queue.py`: no model at all - the first-use question, steer and
after-turn messages, `/queue drop` into the input, the deferred prompt answered after the turn),
MCP servers of every kind (`cli_e2e_mcp_servers.py`: no model at all - a native program the script
compiles with `go`, an npm package started through the real `npx -y` from a local folder, a
streamable HTTP and an SSE server the script serves, their tools called in one turn, `/mcp`
listing all four as connected),
subagents (`coddy agents trust` then a `spawn_agent` run), toolcalls
persist, compact, plan files, ask mode, scheduler agent, plus
console-unique permissions (ask-mode modal) and resume (transcript replay).
REST-only surfaces (`e2e_scheduler_api`, `e2e_remote`,
`e2e_background_reap`) have no console equivalent.

Startup timing and the MCP connect: `cli/cli_e2e_startup.py` holds the bounds CI enforces (the
first frame with a stdio server that never answers, and with 300 skills plus a skill source that
never answers, which the start must not contact), `cli/bench_tui_startup.py` times the
console from spawn to its first frame in the same pty (the demo config with
an empty, a real and a synthetic skill set), `cli/bench_tui_real.py` does it
on a private copy of the operator's `~/.coddy` (the home itself is never
written), and `cli/capture_mcp.py` renders the two captures of the console
connecting its servers after the first frame, with `cli/mcp_stub_server.py`
as the stdio server that answers at once or never. The numbers behind the
change are in `docs/plans/console-mcp-startup.md`, and the result file of the
demo-config run it quotes is committed under `cli/bench_results/`.

## `swarm/`

`swarm_e2e.py` boots a real swarm - three `coddy serve` relays wired into a ring, one agent
that the relay dials and one that can only dial out - and checks that a client drives a node
two relays away, that every session arrives in one labelled list, that a session id shared by
two agents stays two sessions, that search reaches both the work and the machine, that the
ring is reported once with the short route chosen, that the control plane stays off the
mounts, and that a node which dies becomes a warning rather than an error.

`swarm_relay_agent_e2e.py` is self-contained and offline: real `coddy serve` processes against
scripted loopback OpenAI stubs, with no external model involved. The stand is a dual-role relay
(`--swarm` and `--http=true` in one process) with two workers and a connecting agent. It checks
that a bearer token accepted by both the relay and the HTTP policies gets `agent: true` and the
agent API on the swarm port while swarm-only, pairing and absent credentials are refused, and
that a relay booted with `--http=false` serves no agent API. It also checks remote coordination
- `swarm_nodes` and `swarm_dispatch` reaching both workers, including a nested coordination
through a relay named in `httpserver.remotes` - the background dispatch waking the original
session when its task finishes, and one worker messaging another over `swarm_message`,
`swarm_peers` and `swarm_inbox`.

For a read-only JavaScript dispatch example, see [scripts on other nodes](../docs/operate/swarm.md#read-only-scripts-on-other-nodes). The guide covers explicit parent joins and the destination HTTP opt-in.

`examples/test_swarm.sh` runs both harnesses. Needs `build/coddy` built with `-tags "http swarm"`.
