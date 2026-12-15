# Environment variables

Every variable the `coddy` binary reads, grouped by area, with the file that reads it and the page that explains the feature around it. Precedence is the same everywhere: a command-line flag wins over the environment, and the environment wins over `config.yaml` and the built-in default. Two mechanisms feed the environment before anything below is consulted. `$CODDY_HOME/.env` is read at startup (`internal/config/dotenv.go`) and sets only the variables that are not already set, so the shell, Docker or systemd always win over the file. `${VAR}` references inside `config.yaml` are expanded from the process environment when the file loads (`internal/config/expand.go`); `$$` stands for a literal dollar and `${CWD}` is a session placeholder, not an environment reference. The variables that exist only for the test suite, the example harnesses and CI are listed at the end and are not part of the product surface.

## Paths and configuration

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_HOME` | `internal/config/paths.go` | The state directory: `config.yaml`, `sessions/`, `skills/`, provider credentials under `providers/`, trust receipts, `.env`. Default `~/.coddy`; the `--home` flag wins over it. | [Configuration](../getting-started/configuration.md#config-file-location-and-paths) |
| `CODDY_CWD` | `internal/config/paths.go` | The working directory of a session whose client sends none, made absolute at startup. Default: the process working directory; the `--cwd` flag wins. | [Configuration](../getting-started/configuration.md#config-file-location-and-paths) |
| `CODDY_COMPUTER_USE` | `internal/tools/export.go` | Set to `native` for Win32 desktop control without Python. Any other nonempty value disables both drivers. | [Computer use](../features/tool-scripts.md#computer-use) |
| `CODDY_COMPUTER_USE_PYTHON` | `internal/tools/export.go` | Absolute path to a trusted Python 3 interpreter with PyAutoGUI and Pillow. Enables host desktop control. Disabled by default. | [Computer use](../features/tool-scripts.md#computer-use) |
| `CODDY_CONFIG` | `internal/config/paths.go` | The configuration file to load. Default `$CODDY_HOME/config.yaml`; the `--config` flag wins. | [Configuration](../getting-started/configuration.md#config-file-location-and-paths) |

`${CODDY_HOME}` inside `config.yaml` is substituted with the resolved home when the file is read (`internal/config/expand.go`), whatever the variable itself holds.

## Providers and keys

A provider's key is resolved in this order: the literal `api_key`, the stdout of `api_key_command`, then the variable `NAME_API_KEY`, where `NAME` is the provider name upper-cased with hyphens turned into underscores (`rpa` becomes `RPA_API_KEY`, `my-lab` becomes `MY_LAB_API_KEY`). The name is built by `config.ProviderAPIKeyEnvVarName` in `internal/config/providers.go`, and every surface that reports where a credential comes from (`coddy providers list`, the NeuralDeep sign-in over HTTP, the usage cache) calls the same function. A `codex` row resolves no key: it signs in with ChatGPT, reads none of the three and runs no `api_key_command`.

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `NAME_CURSOR_ADMIN_API_KEY` | `external/httpserver/cursor_usage_http.go` | Optional Cursor Team Admin API key for the saved provider row named `NAME`. A Settings action uses it only on request to read the signed-in CLI account’s team spending over the saved proxy. It is separate from CLI login and personal usage. Normalize `NAME` as for `NAME_API_KEY`; ambiguous row names are refused. | [HTTP API](http-api.md) |
| `NAME_API_KEY` | `internal/config/providers.go` (`EffectiveAPIKey`) | Fallback key for the provider `name` when `api_key` and `api_key_command` yield nothing. Read when a request is built, not when the file loads. The command safety check reads the one of its neuraldeep row, `NEURALDEEP_API_KEY` when no such row is configured. | [Configuration](../getting-started/configuration.md#full-configuration-schema), [Command safety](../features/decisions.md#the-credential) |
| `OPENAI_API_KEY` | `internal/config/config.go` | Besides the `NAME_API_KEY` rule for a provider named `openai`: when the file configures no `providers` and no `models` at all, the loader synthesises an `openai` provider with the model `openai/gpt-5.4` from this key. | [Configuration](../getting-started/configuration.md#full-configuration-schema), [Docker](../getting-started/docker.md#docker-compose) |
| `ANTHROPIC_API_KEY` | `internal/config/config.go` | The same bootstrap for an `anthropic` provider with `anthropic/claude-sonnet-4-6`, tried when `OPENAI_API_KEY` is empty. | [Configuration](../getting-started/configuration.md#full-configuration-schema) |
| `BRAVE_API_KEY` | `internal/config/tools.go` (`ToolSettings`) | The Brave Search API key when `tools.websearch.brave_api_key` is empty; with a key the `brave` engine uses the official API instead of the public result page. Read when a turn builds its tool settings, so nothing has to be written into `config.yaml`. | [Web search](../features/web-search.md#the-brave-search-api-key) |
| `DEEPSEEK_API_KEY` | `internal/config/tools.go` (`ToolSettings`) | The DeepSeek Search API key when `tools.websearch.deepseek_api_key` is empty. The `deepseek` engine has no public page to scrape, so without a key it is unavailable. Read when a turn builds its tool settings, so nothing has to be written into `config.yaml`. | [Web search](../features/web-search.md#engines) |
| `TELEGRAM_BOT_TOKEN` | `internal/config/gateway.go` (`EffectiveToken`) | The bot token when `gateways.telegram.token` is empty. | [Telegram gateway](../surfaces/gateway.md#quick-start-telegram) |
| `PACHCA_BOT_TOKEN` | `internal/config/gateway.go` (`PachcaGatewayConfig.EffectiveToken`) | The Pachca bot token when `gateways.pachca.token` is empty. | [Pachca gateway](../surfaces/pachca.md#configuration) |
| `KIMI_CODE_HOME` | `internal/llm/kimi_cli_auth.go` | Kimi CLI state directory used for the eligible subscription fallback. Default `~/.kimi-code`; Coddy reads the access token without changing it. | [Kimi](../features/kimi.md#sign-in-and-cli-fallback) |
| `CODEX_HOME` | `internal/llm/codex_auth.go` | The Codex CLI state directory whose `auth.json` a `type: codex` provider falls back to when no Coddy-managed login exists. Default `~/.codex`. | [Configuration](../getting-started/configuration.md#config-file-location-and-paths) |
| `CODDY_CODEX_BASE_URL` | `internal/llm/codex_auth.go` | Overrides the Codex backend endpoint for the whole process; `api_base` is ignored for `type: codex` on purpose, so a configuration file can never redirect an OAuth token. The account usage read derives its host from the same endpoint. | [Configuration](../getting-started/configuration.md#config-file-location-and-paths) |
| `CODDY_CODEX_CACHE_DIAGNOSTICS` | `internal/llm/codex_cache_diagnostics.go` | `1` enables Codex request and result-eviction diagnostics at `agent.codex_cache=debug`. Off by default. | [Codex cache diagnostics](#codex-cache-diagnostics) |
| `CODDY_NEURALDEEP_HUB_URL` | `internal/llm/neuraldeep_auth.go` | The hub that issues keys during `coddy providers login neuraldeep` and answers the usage panel, overriding the deployment derived from `api_base`. | [Configuration](../getting-started/configuration.md) |
| `CODDY_NEURALDEEP_BASE_URL` | `internal/llm/neuraldeep_auth.go` | The API base every NeuralDeep request goes to, overriding `api_base`. Meant for stands and tests. | [Console](../surfaces/console.md#testing) |
| `CODDY_OPENCODE_BASE_URL` | `internal/llm/opencode.go` | The OpenCode inference and catalog base, overriding `api_base` (Go or Console). Meant for stands and tests. | [OpenCode](../features/opencode.md#the-two-gateways) |
| `CODDY_OPENCODE_CONSOLE_URL` | `internal/llm/opencode_oauth.go` | The Console base for device login, account discovery and token refresh. Defaults to `https://opencode.ai/console`. Meant for stands and tests; independent of the inference override. | [OpenCode](../features/opencode.md#sign-in-with-an-account) |
| `CODDY_DEVIN_API_SERVER_URL` | `internal/llm/devin_auth.go` | The Devin API server every `type: devin` request goes to (the user JWT, the model catalog, chat, the account usage read) and the fallback of the sign-in code exchange, for the whole process. `api_base` is ignored for `type: devin`, so a configuration file cannot redirect a session token. Meant for stands and tests. | [Devin](../features/devin.md#stands-and-tests) |
| `CODDY_DEVIN_WEBAPP_URL`, `CODDY_DEVIN_API_URL` | `internal/llm/devin_auth.go` | The sign-in page host (`https://app.devin.ai`) and the Devin API that exchanges the sign-in code for a session token (`https://api.devin.ai`) during `coddy providers login devin`. Meant for stands and tests. | [Devin](../features/devin.md#stands-and-tests) |
| `CODDY_ACP_DEPTH` | `internal/llm/acp_pool.go` | Set by Coddy in the environment of an agent a `type: acp` provider starts: one more than its own value (absent means 0). A Coddy started that way (`coddy acp` behind an `acp` row) refuses to start an agent of its own at 3, so agents that start each other stop. Not meant to be set by hand. | [ACP agent as a model](../features/acp-provider.md#the-agent-process) |
| `CODDY_DEVIN_CLI_CREDENTIALS` | `internal/llm/devin_auth.go` | The Devin CLI `credentials.toml` a `type: devin` provider falls back to when no Coddy-managed login exists. Default: `$XDG_DATA_HOME/devin/credentials.toml` or `~/.local/share/devin/credentials.toml`, whichever exists. | [Devin](../features/devin.md#where-the-session-token-comes-from) |
| `CODDY_GROK_AUTH_FILE` | `internal/llm/grok.go` | The Grok CLI `auth.json`. Coddy reads it only for a `type: grok` row eligible to use the CLI login, on the default endpoint and without an API key. Default `~/.grok/auth.json`. | [Grok](../features/grok.md#configuration) |
| `CODDY_GROK_BIN` | `internal/llm/grok.go` | Program whose `--version` supplies `x-grok-client-version` when `CODDY_GROK_CLIENT_VERSION` is empty. Default: `~/.grok/bin/grok` when that file exists, otherwise `grok` on `PATH`. | [Grok](../features/grok.md#configuration) |
| `CODDY_GROK_CLIENT_VERSION` | `internal/llm/grok.go` | Value of the `x-grok-client-version` header. When empty, Coddy runs `grok --version`. | [Grok](../features/grok.md#configuration) |
| `SSH_AUTH_SOCK` | `internal/tools/ssh/agent.go` | The SSH agent socket `ssh_run_command` tries before key files; unset or unreachable means key files only. | [Configuration](../getting-started/configuration.md#ssh-remote-execution) |
| `BROWSER`, `NO_BROWSER` | `internal/platform/browser.go` | Whether `coddy providers login` may open a browser, and with what. `BROWSER` names the opener (`none` opts out; a `%` template or a `:` list is ignored and the openers on `PATH` are tried instead); a set `NO_BROWSER` opts out. On Linux `DISPLAY` or `WAYLAND_DISPLAY` must be set, and an SSH session (`SSH_CONNECTION`, `SSH_TTY` or `SSH_CLIENT` set) counts as having no browser on every platform. | [Security and trust](../operate/security.md#secrets) |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | `internal/netx/dial.go` (Go's `http.ProxyFromEnvironment`) | The proxy for the HTTP transports `internal/netx` builds when the section they serve sets no `proxy` of its own; an explicit `proxy` replaces them. `http_request` and `webfetch` honour them too, unless a call passes its own `proxy` (or `direct`), and so do every request of an LLM provider row and the Telegram bot, unless `providers[].proxy` or `gateways.telegram.proxy` is `none` or a proxy URL. The lowercase spellings (`http_proxy`, `https_proxy`, `no_proxy`) are read too; when both spellings of one are set, the uppercase one wins, for a swarm tunnel `internal/netx` dials as for the requests beside it. `ALL_PROXY` is not read. | [Swarm](../operate/swarm.md#encryption-and-proxies), [Provider proxy](../getting-started/configuration.md#provider-proxy), [Telegram gateway](../surfaces/gateway.md#proxy) |

### Codex cache diagnostics

For a short capture, set `CODDY_CODEX_CACHE_DIAGNOSTICS=1` in the Coddy process environment
or `$CODDY_HOME/.env`. Add this entry under `logger.levels` in `config.yaml`:

```yaml
logger:
  levels:
    - component: agent.codex_cache
      level: debug
```

Keep the other logger settings. If Coddy runs as a service, [restart it](../operate/serve.md#picking-up-a-configuration-change)
to pick up the environment. Unset the variable or remove the `.env` entry and restart when you finish.

Join `codex cache projection`, `codex cache wire`, and `codex cache usage` by `call_id` within
one process. The first counts result substitutions. The second compares the serialized request
with an earlier send. The third reports the provider's input, cached input, and output token counts.
A zero cached count can also mean the provider omitted it.

For a user prompt or an automatic continuation after a background task finishes, Coddy reserves
`comparison_scope: turn` for the first main call it monitors. On those `codex cache wire` records,
`turn_kind` is `user` or `background_wake`. If a cross-turn comparison is available,
`previous_turn_kind` identifies the kind of turn that supplied the baseline.

Coddy retains a hash snapshot from the last eligible step of the preceding eligible turn in the
same session. The step must be a successful non-recovery call with one inspectable send on a
confirmed route. A later ineligible step on that route can leave this baseline intact. Coddy compares only on a matching route and
never falls back to an older turn.
For later requests in the same turn, `comparison_scope` is `step` and refers to the previous step,
including runs that answer queued `steer` messages. Operator `after_turn` prompts taken from the queue
at the turn boundary start a new comparison, including an operator's `/goal` that runs the model.
A kickoff or resume queued by the model's `session_goal` tool is auxiliary even when dispatched
after an interrupt. It can log its own steps, but does not read or replace the cross-turn baseline.
Other auxiliary requests, extension prompts, subagent turns, and loops resumed after a permission
decision also leave this baseline alone.

![How Codex wire diagnostics choose a baseline across turns](../assets/diagrams/codex-cache-baseline.png)

When a comparison is available, `previous_call_id` identifies the baseline call and `elapsed_ms`
measures the time between sends. `common_items` counts matching whole serialized `input` items
from the start. `first_diff` is the zero-based index of the first difference, or `-1` if the arrays
match. These fields describe the request sent; only the usage record reports cached tokens.

- `instructions_changed` covers only the top-level `instructions` field;
- `dynamic_instructions_changed` identifies changes to that field when both calls use
  [dynamic Responses instructions](config.md#responses-instructions-and-reasoning-replay);
- `stable_prefix_changed` flags a rewrite or truncation of the earlier `input` or a change to
  request options, tools, instruction routing or legacy top-level instructions. Appending input
  or changing only dynamic instructions does not set it;
- `instruction_routing_changed` flags a switch to or from dynamic instructions;
- `leading_instructions_changed` reports whether a `developer` or `system` message at `input[0]`
  was added, removed, or changed;
- `tools_changed` covers the top-level `tools` field, `options_changed` covers all top-level
  fields except `input`, `instructions`, and `tools`, and `field_layout_changed` covers the
  names and order of top-level fields.

In `codex cache wire`, `runtime_mode` names the request's runtime path and
`runtime_fallback_reason` explains a fallback. `replay_envelopes_sent`, `replay_items_sent` and
`replay_reasoning_items_sent` count verified envelopes, original output items and original
reasoning items in the outgoing request, respectively.
`reasoning_items_sent` includes reasoning sent without an envelope. `local_rejections` counts
envelopes or legacy reasoning records that Coddy did not use, by reason.
`codex cache replay capture` explains why a completed response did not come with an envelope.
The separate
`codex cache replay storage` record distinguishes confirmed persistence from an envelope in live
history with no confirmed write, or a discarded envelope. Persistence does not imply that Coddy
sent the envelope in a later request.

If the backend reports `input_transformations`, `codex cache input transformations` counts them.
`reasoning_prefix_mismatch_removed` counts reasoning items the backend removed for a prefix mismatch.
If the list of transformations is nonempty, Coddy does not create a replay envelope, even when dynamic instructions are enabled.
The log contains no item identifiers, prompt text or encrypted reasoning.

If Coddy cannot compare, the record includes `baseline_reason`. Examples include:

- `no_retained_baseline` for a new or reopened session, or when diagnostics were disabled or the
  baseline was evicted;
- `external_history_change` when another Coddy process changed the session history;
- `scope_changed`, `route_switched`, or `route_not_observed` when the request scope or route no
  longer matches or that route is outside the diagnostics;
- `recovery`, `call_failed`, `retry_send`, `retried_send`, or `turn_cancelled` when no eligible
  send is available for the comparison;
- `body_limit`, `item_limit`, `redirected`, or `route_unconfirmed` when Coddy cannot inspect the
  body within the limits or confirm direct delivery.

Baselines live only in process memory. The store holds at most 32 sessions and evicts idle
entries to make room. These records omit raw request and response content, digests, credentials,
and session and provider identifiers. Share only these diagnostic records: other log messages
can include raw provider errors. The capture adds work to large requests and inspects at most
8 MiB and 8,192 `input` items per send. Leave it off during normal operation.

## Remote, HTTP and swarm

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_HTTP_TOKEN` | `cmd/coddy/serve.go` | The bearer token `coddy serve` requires on `/v1/*` and `/coddy/*` when `--auth-token` is absent; `httpserver.auth_token` comes after both. A token from the flag or the environment survives a hot reload without being written to the file. | [Remote mode](../operate/remote.md#the-token), [HTTP API](../reference/http-api.md#authentication-optional) |
| `CODDY_HTTP_USER` | `external/httpserver/serve.go` | The account name of the web UI sign-in form. With `CODDY_HTTP_PASSWORD` it enables the form on its own, the way `CODDY_HTTP_TOKEN` enables the bearer gate, and wins over `httpserver.login.user` in the file. An explicit `httpserver.login.enable: false` still switches the form off. | [Remote mode](../operate/remote.md#the-sign-in-form), [HTTP API](../reference/http-api.md#web-ui-sign-in-optional) |
| `CODDY_HTTP_PASSWORD` | `external/httpserver/serve.go` | The password behind `CODDY_HTTP_USER`, in plaintext. It is hashed with argon2id as the server starts and never written into `config.yaml`, which is why `$CODDY_HOME/.env` is its natural home. There is no flag for it: a password on a command line is visible in `ps`. | [Remote mode](../operate/remote.md#the-sign-in-form), [HTTP API](../reference/http-api.md#web-ui-sign-in-optional) |
| `CODDY_REMOTE_TOKEN` | `internal/remote/resolve.go` | The token the console and `coddy acp` send with `--remote` when neither `--remote-token` nor the `token` of the matching `httpserver.remotes` entry gives one. | [Remote mode](../operate/remote.md#the-token) |
| `CODDY_SWARM_TOKEN` | `external/swarm/serve.go`, read in `cmd/coddy/serve.go` | The bearer token clients present to the relay when `--swarm-auth-token` is absent; `swarm.auth_token` comes after both. | [Swarm](../operate/swarm.md#security), [config.yaml reference](../reference/config.md#related-environment-variables) |
| `CODDY_SWARM_PAIRING_TOKEN` | `external/swarm/serve.go`, read in `cmd/coddy/serve.go` | The credential a node presents to register when `--swarm-pairing-token` is absent; appended to `swarm.pairing_tokens` on every reload. | [Swarm](../operate/swarm.md#security), [config.yaml reference](../reference/config.md#related-environment-variables) |
| `CODDY_PACHCA_API_BASE` | `internal/config/gateway.go`, read in `external/gateway/pachca/bot.go` and `internal/dryrun/network.go` | The API base the Pachca gateway and the `--dry-run` probe talk to instead of `https://api.pachca.com/api/shared/v1`: a test server or a stand on this machine. | [Pachca gateway](../surfaces/pachca.md#running-it) |
| `CODDY_TELEGRAM_API_BASE` | `internal/config/gateway.go`, read in `external/gateway/telegram/bot.go` and `internal/dryrun/network.go` | The Bot API origin the Telegram gateway and the `--dry-run` probe talk to instead of `https://api.telegram.org`: a self-hosted Bot API server, or the offline stand [tgfake](../contributing/tgfake.md). | [Telegram gateway](../surfaces/gateway.md#debugging-against-a-fake-bot-api), [Configuration](../getting-started/configuration.md#dry-run-probing-what-the-file-points-at) |
| `CODDY_SERVE_ROLE` | `internal/serve/daemon.go` | Set by `coddy serve --daemon` on the processes it re-executes, to `dispatcher` or `worker`, so each half knows which one it is. `service` tells a foreground `coddy serve` that a service manager starts it again, so a configuration change that moves a listen address ends it with status 75 instead of waiting for a manual restart; the systemd unit of `coddy serve install` sets it, and a supervisor of your own may. Do not set `dispatcher` or `worker` by hand. | [Restarting itself](../operate/serve.md#restarting-itself) |
| `CODDY_UI_THEME`, `CODDY_UI_WALLPAPER` | `internal/config/ui_defaults.go`, served in `GET /coddy/info` | The web UI defaults every browser starts with: `CODDY_UI_THEME` names the theme a browser without the `coddy_ui_theme` cookie opens on, `CODDY_UI_WALLPAPER` a file of the server's wallpaper gallery shown while the browser has picked no background of its own. A visitor's own choice always wins. | [Web UI](../surfaces/web-ui.md) |

## Updates

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_UPDATE_NOTES` | `internal/update/notes.go` | `0`, `false`, `no` or `off` keeps `coddy update` from printing the releases between the old and the new version, the same effect as `--no-notes`. | [Update](../getting-started/update.md#what-changed) |

## Variables passed to hooks

A hook process inherits Coddy's whole environment and gets these on top (`internal/hooks/runner.go`).

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_PROJECT_DIR`, `CLAUDE_PROJECT_DIR` | the hook process | The session working directory, under both names so a Claude Code hook works unchanged. | [Hooks](../features/hooks.md#what-a-hook-receives) |
| `CODDY_SESSION_ID` | hooks and `run_command` | The ID of the session that started the hook or shell command. | [Hooks](../features/hooks.md#what-a-hook-receives) |
| `CODDY_HOOK_EVENT` | the hook process | The event name, such as `PreToolUse`. | [Hooks](../features/hooks.md#what-a-hook-receives) |
| `CODDY_HOME` | the hook process | The resolved state directory, when known. | [Hooks](../features/hooks.md#what-a-hook-receives) |

MCP servers started over stdio get Coddy's environment plus the `env` map of their definition (`internal/mcp/client.go`), whose values went through the same `${VAR}` expansion as the rest of the configuration.

## Console and terminal

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_LANG` | `internal/docs/lang.go` (`LangFromEnv`) | The language of the documentation the console's F1 help, `coddy docs` and the console's turns read (`ru` or `en`, any spelling of a locale), before the locale variables below; the way to choose on a system that sets none of them, Windows included. `coddy docs --lang` wins over it. | [Built-in documentation](../features/built-in-docs.md#languages) |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | `internal/docs/lang.go` (`LangFromEnv`) | The terminal's locale, read in that order when `CODDY_LANG` is not set: the first one set picks the documentation language (`ru_RU.UTF-8` is Russian; `C`, an untranslated language or none is English). | [Built-in documentation](../features/built-in-docs.md#languages) |
| `COLORFGBG` | `external/cli/run.go` | With `--theme auto`, a background of `7` or `15` selects the light theme; anything else falls back to dark. | [Console](../surfaces/console.md#flags) |
| `COLORTERM` | `external/cli/theme.go` | `truecolor` or `24bit` switches the console palette to 24-bit colour. | [Console](../surfaces/console.md) |
| `SSH_CONNECTION`, `SSH_TTY` | `external/cli/tui/terminal.go` | A lone Escape is resolved after 100 ms over SSH and 10 ms locally. | [Keyboard](keyboard.md) |
| `COLUMNS` | `internal/skills/commands.go` | The width of the `coddy skills list` table; default 100, values under 40 are ignored. | [Skills](../features/skills.md) |

## Android (Termux)

Read by the Android build only (`internal/platform/android.go`, `android_init.go`), where Termux exports them. None needs setting by hand.

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `TERMUX__PREFIX`, `PREFIX` | `internal/platform/android.go` | The Termux prefix, the first of the two that holds an absolute path; default `/data/data/com.termux/files/usr`. Coddy takes `etc/tls/cert.pem` and `tmp` from it, and the programs of its `bin` for a `/bin/...` or `/usr/bin/...` path. | [Android (Termux)](../getting-started/android.md#what-coddy-adapts-on-android) |
| `TERMUX_APP__DATA_DIR`, `TERMUX_APP__LEGACY_DATA_DIR` | `internal/platform/android.go` | The app data directory under both its names. A program under it is started through `/system/bin/linker64` when Coddy itself was; without the variables, the directory the prefix sits in stands for it. | [Android (Termux)](../getting-started/android.md#what-coddy-adapts-on-android) |
| `SSL_CERT_FILE` | Go's `crypto/x509` | Set to `$PREFIX/etc/tls/cert.pem` when unset and the file exists, so the Termux CA bundle is trusted next to Android's store. | [Android (Termux)](../getting-started/android.md#what-coddy-adapts-on-android) |
| `TMPDIR` | Go's `os.TempDir` | Set to `$PREFIX/tmp` when unset: Go's Android default, `/data/local/tmp`, is not writable by an app. | [Android (Termux)](../getting-started/android.md#what-coddy-adapts-on-android) |
| `TERMUX_EXEC__PROC_SELF_EXE` | the child process | Set for a program Coddy starts through the system linker to that program's path, which `/proc/self/exe` does not name then; dropped for every other child. | [Android (Termux)](../getting-started/android.md#what-coddy-adapts-on-android) |

## Docker and compose

These are read by the compose files and the `Dockerfile`, not by the binary. Inside the container the image sets `CODDY_HOME=/home/user/.coddy`, `CODDY_CWD=/workspace` and `CODDY_CONFIG=/home/user/.coddy.yaml`, and both compose files override `CODDY_CONFIG` with the mounted `/home/user/.coddy/config.yaml`.

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_IMAGE` | `docker-compose.yml` | The image to run; default `ghcr.io/coddy-project/coddy-agent:latest`. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_COMMAND` | `docker-compose.yml`, `docker-compose.dev.yml` | The command line of the container; default `serve -H 0.0.0.0 -P 12345`. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_HTTP_BIND` | both compose files | The host address the port is published on; `127.0.0.1` by default, `0.0.0.0` opens it to the network. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_HTTP_PORT` | both compose files | The host port published onto the container's 12345. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_CONFIG`, `CODDY_CWD`, `CODDY_HOME` | both compose files | On the host, the paths mounted as the config file, the workspace and the state directory (defaults `./config.yaml`, `./workspace`, `./coddy_home`). | [Docker](../getting-started/docker.md#docker-compose) |
| `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, `TELEGRAM_BOT_TOKEN` | both compose files | Passed through from the host into the container, empty when unset. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_VERSION`, `CODDY_BUILD_TAGS` | `docker-compose.dev.yml` | The tag and the comma-separated build tags of a locally built image. | [Docker](../getting-started/docker.md#docker-compose) |

## Development, tests and CI

None of these is read by a released binary. They exist for contributors and are listed so a grep of the tree does not turn up an undocumented name.

| Variable | Read by | Meaning | Documented in |
|---|---|---|---|
| `CODDY_HOOK_LINT`, `CODDY_HOOK_FORMAT`, `CODDY_HOOK_DOCS`, `CODDY_HOOK_TESTS`, `CODDY_HOOK_SKIP` | `scripts/checks.sh`, run by `.githooks/pre-commit` | The commit gate: `CODDY_HOOK_LINT=0` skips the linter, `CODDY_HOOK_FORMAT=0` the Prettier check of the SPA (run when the commit stages SPA files), `CODDY_HOOK_DOCS=0` the documentation check, `CODDY_HOOK_TESTS=fast|full|matrix` adds tests, `CODDY_HOOK_SKIP=1` bypasses the gate. | [Agent notes](../../AGENTS.md) |
| `CODDY_UI_BACKEND` | `external/ui/vite.config.ts` | The `coddy serve` origin the Vite dev server proxies `/v1`, `/coddy`, `/swarm`, `/docs` and `/openapi.*` to while working on the SPA. | [Assets index](../assets/INDEX.md) |
| `CODDY_LIVE_MODEL`, `NEURALDEEP_API_KEY` | `internal/agent/live_neuraldeep_test.go` | Enable the live probe against a NeuralDeep endpoint; the test is skipped without both. | the file header |
| `NEURALDEEP_API_KEY` | `internal/llm/decisions_live_test.go`, `internal/agent/decisions_live_e2e_test.go` | Enable the live probes against the real decisions endpoint: the transport probe and the full-turn end-to-end probe, both skipped without the key. | [Command safety](../features/decisions.md#testing) |
| `CODDY_BIN`, `CODDY_CONFIG`, `CODDY_HOME`, `CODDY_CWD`, `SESSION_ROOT`, `SESSION_ID`, `BASE_URL`, `MODEL`, `WORK_DIR`, `CODDY_CHAT_PROFILE`, `NEURALDEEP_API_KEY`, `RPA_API_KEY` | the harness scripts under `examples/` | Which binary, configuration, server and model an end-to-end script drives; each script's docstring lists its own. | [Examples](../../examples/README.md) |
| `CODDY_TGFAKE_BIN` | `examples/gateway/tg_e2e_offline.sh`, `examples/shared/wake_e2e_common.py`, `examples/cli/capture_wake.py`, `external/ui/scripts/telegram-mini-app-check.mjs`; set by the **Telegram stand (tgfake)** CI job | A prebuilt tgfake binary to start instead of building `github.com/EvilFreelancer/tgfake/cmd/tgfake` at the version `go.mod` pins. | [Integration tests with tgfake](../contributing/tgfake.md) |
| `GITHUB_TOKEN` | `.github/workflows/*.yaml` | The GitHub Actions token used by the release, image and tag-on-merge jobs. The binary does not read it: `coddy update` talks to the releases API anonymously. | the workflow files |
| `GO_WANT_MCP_HELPER`, `GO_WANT_MCP_MARKER`, `GO_WANT_TRUST_MARKER`, `GO_WANT_CONFIG_RELOAD_MCP`, `CODDY_MCP_MARKER_FILE`, `MCP_HELPER_TOKEN`, `TRUST_MARKER_FILE` | MCP and trust tests in `internal/mcp`, `internal/session` and `external/httpserver` | Make a test binary re-execute itself as a stub MCP server and report where it ran. | the test files |
| `CODDY_NETX_PROXY_PARITY` | `internal/netx` tests | Makes the test binary re-execute itself as the child that compares the proxy `netx` dials a tunnel through with the one `net/http` sends the requests beside it through, both spellings of every proxy variable set. | the test file |
| `CODDY_TEST_DOTENV_A`, `CODDY_TEST_DOTENV_B`, `CODDY_TEST_DOTENV_C`, `CODDY_EXPAND_TEST`, `CODDY_CHECK_TEST_PORT` | `internal/config` tests | Fixtures for the `.env` loader, the `${VAR}` expansion and the `-t` check. | the test files |
| `CODDY_TEST_HOME`, `CODDY_TEST_WORKSPACE`, `CODDY_TEST_SESSIONS_ROOT`, `CODDY_TEST_SKILLS_DIR`, `CODDY_TEST_PREFERRED_SESSION_ID`, `CODDY_TEST_ACP_HELPER`, `CODDY_TEST_MCP_HELPER`, `CODDY_TEST_HTTP_SETTINGS_MCP_HELPER`, `CODDY_TEST_SLOW_MCP_STARTED`, `CODDY_PROJECT_MCP_STARTED` | the BDD harnesses and stub helpers under `cmd/coddy`, `internal/agent`, `internal/mcp` and `external/httpserver` | Point a test binary that re-executes itself at the temporary home, workspace and session root of the scenario, and let a stub MCP server report that it started. | the test files |
| `RELEASE_SIGNING_KEY` | `cmd/releasesign`, `.github/workflows/release-binaries.yaml` | The secret key that signs the `SHA256SUMS` of a release; a repository secret, never a variable of a running Coddy. | [Build](../contributing/build.md#signing-releases) |
| `SEC_SCANNERS`, `SEC_FAIL_TRIVY`, `SEC_FAIL_SEMGREP`, `SEC_FAIL_GOVULNCHECK`, `GOVULNCHECK_TAGS`, `SEC_DOCKER`, `SEMGREP_CONFIGS` | `scripts/security-scan.sh` | Which AppSec scanners `make security` runs, where the gate stands (`CRITICAL` for trivy vulnerability/secret findings, off for semgrep, a called vulnerable function for govulncheck), the build tags govulncheck loads the code with, whether the pinned docker fallback is allowed, and which registry packs semgrep loads. | [AppSec scanning](../contributing/security-scanning.md) |
| `SEMGREP_APP_TOKEN` | `scripts/security-scan.sh`, passed to semgrep | Optional Semgrep registry token: lifts anonymous rate limits and enables Pro rules. Fork pull requests never see it. | [AppSec scanning](../contributing/security-scanning.md) |
