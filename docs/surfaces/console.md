# Interactive console TUI (`coddy` / `coddy cli`)

https://github.com/user-attachments/assets/446b3966-1d45-4e5d-99cf-b5b02db3e860

*A two-minute recording of a console session on 1.3.0: the header with the project's `AGENTS.md` and the skills, the footer with the account usage, the model picker, a picture read by the model, a git worktree for the feature, a `/goal` that a supervisor checks and the goal menu, a follow-up queued as a steer while the turn runs, a `/commit` skill, the built-in documentation on F1 and `coddy -c`. The file is in the repository as [console.mp4](../assets/video/console.mp4).*

The console surface is a terminal UI over the same machinery every other
surface uses: `session.Manager`, the agent runner, and ACP session updates.
Nothing agent-side is console-specific — the TUI is a fourth `UpdateSender`
next to ACP, HTTP, and the Telegram gateway.

Build: `make build TAGS=cli` (or any tag set including `cli`; the recommended
full binary is `make build TAGS="http ui scheduler memory cli gateway swarm metrics browser"`). In builds
without the tag, `coddy cli` explains how to rebuild and bare `coddy` keeps
printing usage.

Launch: bare `coddy` on a terminal (both stdin and stdout must be ttys —
pipes and CI keep the usage contract), explicitly `coddy cli [flags]`, or with
flag-style shortcuts routed to the console: `coddy -c` continues the latest
session in this folder and `coddy -p "..."` runs one non-interactive prompt
(`coddy -p -` and `coddy -i FILE` read it from stdin or from a file).
If `coddy serve` is running for the same agent home, interactive `coddy` connects to it over a Unix socket or Windows named pipe. It uses the service's session manager and opens new sessions in the folder where you launched the console. No public HTTP port or bearer token is needed. With no runtime running for that home, the console starts its own manager. An explicit `--remote` still selects the named server; `-p` does not probe for a local runtime.

Standalone startup runs before the terminal enters raw mode: the config, the session
store, the skills and the rule folders, then the first frame. The skills are
read from their folders only, never from the marketplaces of
`marketplaces.json`, so hundreds of installed skills cost a fraction of a
second and a marketplace that does not answer costs nothing ([Skills](../features/skills.md#when-skills-are-read)).
The configured MCP servers are **not** on that path, whatever starts them - a
program the config names, an npm package run through `npx`, a remote server
over streamable HTTP or SSE: they connect in the background once the console
has drawn, for a new session and for one resumed with `coddy -c` or
`/resume` alike, all at once and each under a 20-second bound, and the
footer counts them (`MCP 2/5`) until every one has answered. A prompt sent
before that waits for its tool list on the status line (`Connecting MCP
servers`), and Escape ends the wait like any other step. A server that fails
or that the trust gate holds is said once as a row of the visible transcript,
with what to do about it. A server that did not answer in time is tried
once more at the next prompt - the first start of an `npx` package can
outlast the bound while the package installs - and one that failed
otherwise, or twice, is not dialed again until its switch in `/mcp`, a
reload or a new session. Resuming a
session restores its current MCP notices after the transcript is cleared.
The servers of the global configuration start with the console, before its first
session asks for them, and stay up for the whole run, so `/new` and `/resume` find
them connected instead of starting them again; a project server is one process for
the sessions of its workspace ([MCP](../features/mcp.md#shared-servers)).
Nothing reads the workspace tree: nested `AGENTS.md` files are read on demand, from the folders
a tool enters (`docs/features/rules.md`), so a console opened in a home
directory (a macOS `~/Library` alone runs to hundreds of thousands of
entries) draws its frame at once instead of looking hung. The git branch in
the footer is read with a three-second bound for the same reason. A first
ctrl+c during startup cancels it; a second one ends the process the default
way instead of being swallowed.

Quitting the console (double ctrl+c, ctrl+d, `/quit` or `/exit`) prints a resume hint
after the terminal is restored:

```
session: sess_1a2b3c4d
continue: coddy cli --session-id sess_1a2b3c4d  (or: coddy -c)
```

A session is written to disk with its first prompt. A console started and
closed without one - or left with `/new` before anything was sent - leaves no
folder in the sessions root and no row in History, and prints no hint: there
is nothing to continue. The settings changed before that first prompt (the
model, the mode, the permission mode) are kept in memory and written with it.



In the interactive console, `/export zip` saves a portable ZIP. `/import` without a project adds its contents to the current chat. [Shell and console archives](../features/session-export.md#shell-and-console-archives).

## Signing in to a provider (`/login`)

A fresh install has no model provider Coddy can talk to: there is no
`config.yaml` yet (Homebrew, the Linux packages, a binary unpacked by hand), or
`install.sh` wrote the example one, whose `openai` row reads its key from
`OPENAI_API_KEY`. While no provider row can answer - none has a key in
`api_key`, `api_key_command` or its `NAME_API_KEY` variable, a stored sign-in,
an `acp` agent or, on an OpenAI- or Anthropic-compatible row, an `api_base` of
its own - the header says so in the warning colour and points at `/login`, and
the same line follows a turn that failed for that reason. A turn that failed
because the session's model runs on a provider with no key or sign-in is
followed by a line that names the provider and the way out: `/login <name>` for
a provider that signs in, its key for one that takes a key, ctrl+l for a model
of another provider.

![The first start on a fresh install: the header points at /login](../assets/screenshot-console-login-hint.png)

*The first start with no `config.yaml`: the line in the warning colour points at `/login`, and the footer names no model.*

### The provider picker

A console that starts with no provider that can answer opens the picker by
itself, before the first prompt, the way the web UI opens its own on a first
run ([Web UI](web-ui.md#first-run-onboarding)). It offers the same providers in
the same order, and the row it opens on is the same one:

| Row | What it is | What the console asks for |
|---|---|---|
| **NeuralDeep** | API key or account sign-in on either hub | the hub, then the device sign-in |
| **OpenCode** | OpenCode Go or Console with account sign-in | the gateway, then the device sign-in |
| **OpenAI** | GPT models and the OpenAI API | the API key |
| **Anthropic** | Claude models | the API key |
| **Codex** | your ChatGPT subscription through OAuth | the device sign-in, or nothing when this machine has one |
| **Devin** | Devin models with browser sign-in | the browser sign-in, or nothing when this machine has one |
| **Kimi** | Kimi Code API key or subscription, or Kimi Platform API key | the service and region, then device sign-in or an API key |
| **OpenAI-compatible** | Ollama, LM Studio, DeepSeek, Groq or any endpoint of your own | the address of the endpoint, then the API key |
| **Cursor** | the Cursor CLI agent on this machine, signed in through the web UI or `agent login` | nothing: the row runs `agent acp` |
| **ACP agent** | an agent of your own this machine runs: Claude Code, Codex, Gemini | the command that speaks ACP |

Kimi offers Kimi Code and Kimi Platform in global (`kimi.ai`, the default) and China (`kimi.com`) variants. Both accept API keys in configuration. The picker asks for a Platform key. For a subscription without a key it uses an eligible existing login or starts device sign-in. An existing `kimi` row with another mode or region is left unchanged. An eligible existing Kimi CLI login is read without modification from `KIMI_CODE_HOME` (default `~/.kimi-code`); its source is separate from a Coddy-managed login. Provider requests, including sign-in, use the row proxy.

![Kimi service selector in the console](../assets/console/kimi-picker-dark-1280.png)

*The console offers both services in both regions.*

Arrows move, typing filters, Enter takes the row and Escape puts the picker
away: the header keeps pointing at `/login`, which opens it again, so nothing
about it is a one-shot screen. A row that signs in runs the sign-in below; a
row that takes a key is asked for its endpoint where it has none of its own and
then for the key; an ACP agent is asked only for the command that starts it,
because the agent signs itself in and Coddy stores no credential for it. The
Cursor row already names its command, so the console asks nothing and goes on
to the agent's models. Every
field of the setup takes a paste from the terminal as well as typing, and Enter
confirms what the field holds. A key copied with the newline after it loses
that newline there. An empty answer at the key prompt changes no credential: a row
`config.yaml` already holds keeps its `api_key` or its `api_key_command`, and a
row with neither reads its `NAME_API_KEY` variable, which is how a local server
with no key works. Coddy then asks the provider what it serves, the way that row
asks it - the endpoint and the credential it already carries, unless the setup
named another endpoint - and offers that list; the model picked becomes
`models[]`, the session's model and, when nothing that can be run was named
before, `agent.model`. A provider that cannot be reached says why and the model
is named by hand instead, so a setup is never stuck behind a listing.

A Codex or a Devin sign-in is one account for every program on the machine, so
the picker looks for one before it asks for anything: with the Codex CLI's
`auth.json` or the Devin CLI's credentials already on disk, it says the
provider is signed in and goes straight to the models, and nothing is written
but the row and the model you pick. The other two sign-ins belong to the hub
they were taken from, and the picker has just asked which hub to use, so
NeuralDeep and OpenCode sign in every time. Only a sign-in counts: a key in
`DEVIN_API_KEY` or in `config.yaml` lets the row answer but is not one, and
the picker still signs in. One CLI login is one account and serves one row,
the only row of its type or, where several share it, the row named after the
type ([Several profiles of one provider
type](../getting-started/configuration.md#several-profiles-of-one-provider-type)).
The picker writes exactly that row, `codex` or `devin`, so the login it finds
is always the one meant for it, whatever else `config.yaml` lists; a row of
your own beside it keeps signing in for itself.

A provider `config.yaml` already lists keeps everything the picker does not ask
about - a credential helper, a proxy, a timeout - because only what the setup
answered is written. While the picker waits for a provider to list its models,
`/login` says so instead of opening a second list, and a permission or question
prompt that comes up then keeps the screen: the setup stops and says how to
start it again.

![The provider picker on the first start of a fresh install](../assets/cli-tui/login-provider-picker-dark-1280.png)

*The picker on a first start: NeuralDeep first and highlighted, the eight providers in the order the web UI shows them.*

### `/login`

`/login` opens that picker again at any time; a name after it skips the picker
and runs the sign-in of `coddy providers login` without leaving the console:

| Command | Signs in to | How |
|---|---|---|
| `/login` | the picker above | arrows, Enter, Escape |
| `/login neuraldeep` | NeuralDeep | device code: open the hub's page, confirm the code |
| `/login codex` | Codex (ChatGPT) | device code |
| `/login devin` | Devin | browser sign-in; the page sends the browser back to this machine |
| `/login opencode` | OpenCode | device code, then the organization on the page |
| `/login <name>` | a provider `config.yaml` lists | the sign-in of its type |

The console prints the page to open and the code to confirm, and opens the page
in this machine's browser when it has one; over SSH it prints the address only,
for any browser, a phone's included. Escape stops the sign-in. A Devin sign-in
whose browser runs on another machine completes from the address that browser
was sent back to: paste it into the editor and press Enter. The picker asks
which NeuralDeep deployment to sign in against, Russia or the international
mirror; `/login neuraldeep` takes the one the `neuraldeep` row's `api_base`
names, and the deployment for Russia when it names none
([NeuralDeep](../getting-started/configuration.md#neuraldeep)).

Once the sign-in succeeds, the console adds the provider row and every model the
account serves to `config.yaml`, and `agent.model` when none is set, the same
catalog `coddy providers login` adds. Then it loads the new configuration at
once: the footer names the model, ctrl+l lists the new models and the header
line is gone. When `agent.model` runs on a provider that cannot answer - the
example config's `openai` row with its key unset - the sign-in moves
`agent.model` to the provider it signed in, and the console moves the session
the same way and says so; a session on a provider that answers keeps its model,
and ctrl+l or `/model` picks one of the new ones. `coddy providers login` moves
`agent.model` the same way. Settings in the web UI add models one at a time instead, with the
plus next to each ([Web UI](web-ui.md#settings-provider-models)). A row of
another type, such as `openai` or `anthropic`, takes a key, and `/login` says
so; an `acp` agent signs in on its own. Over `--remote` the configuration is the
server's, so `/login` sends you there.

![The console after the picker signed in: the hub's page and the code, Signed in to NeuralDeep, what config.yaml gained, and the footer on the new model with its usage](../assets/cli-tui/login-signed-in-dark-1280.png)

*NeuralDeep taken from the picker on a fresh install: the page and the code, the account, the provider and its five models in `config.yaml`, and the footer on `neuraldeep/qwen3.8-27b` with the account usage.*


## Live file drafts

When the model prepares `write`, `edit`, or `apply_patch`, the tool card shows
**Generating**, the path once received, decoded content bytes and lines, and
raw argument bytes. The last counter keeps moving while an edit streams its
search text or another argument. These are amounts received, not a percentage
or a prediction of the final file size. The turn's token estimate includes
argument fragments as they arrive; provider usage replaces that estimate when
the call ends, without counting the complete arguments a second time.

![A write call generating file arguments](../assets/cli-tui/tool-progress-collapsed-dark-1280.png)

*The file has not been written: the model is still generating its arguments.*

`ctrl+o` shows the latest six lines of the draft, bounded to 1 KiB. For `edit`
this is `newString`; for `apply_patch` it is the patch text. The preview is not
an executed result. Supported tools can also show a bounded preview of their main
input, such as a command, search query or path, while the model generates it.

![A command being prepared in the console](../assets/console/tool-input-preparing-dark-1280.png)

*The model is still preparing the command; it has not started running.*

Updates are limited to five per second per call, with a final flush. The same metadata
travels over ACP and HTTP to a remote console. OpenAI-compatible, Anthropic,
Codex and Devin streams supply argument fragments; a provider without fragments
still shows the tool name and reports its arguments when complete.

![An expanded file draft](../assets/cli-tui/tool-progress-expanded-dark-1280.png)

*The bounded tail updates while generating; terminal control sequences are sanitized.*

Execution still waits for the complete call and the existing permission gate.
Cancelling an incomplete draft does not write a partial file. After execution,
the card shows the normal result and `ctrl+o` loads that result instead.

Capture this state without a provider or credentials:

```bash
make build TAGS=cli
CLI_E2E_COLS=148 CHROME=/path/to/chromium python3 examples/cli/capture_tool_progress.py /tmp/coddy-draft-shots
```


## Visual model

The layout replicates the pi coding agent's TUI (pi-mono `b1efcf7d7`,
v0.84.2, MIT, Mario Zechner — see the attribution note below) with colors
from the coddy SPA palette (`external/ui/src/styles/themes/`); this document is
the visual contract for the coddy console.

Top to bottom:

- **Header**: `coddy` (bold accent) + dim version; a dim hint line
  (`escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ctrl+o more`);
  while no provider can answer, a line in the warning colour that points at
  `/login` ([Signing in](#signing-in-to-a-provider-login)); `[Context]` (the documents the session's prompt carries:
  your and the workspace's `AGENTS.md` and `DESIGN.md` that exist, then the
  files `instructions.files` adds, each once; after them, in the warning
  colour, an `instructions.files` entry whose file the session cannot read,
  as `<path> (not read: <reason>)`, see
  [Rules](../features/rules.md#more-instruction-files)) and
  `[Skills]` (the loaded skills, the bundled ones first).
  `ctrl+o` expands the full hint list and adds `[Rules]` and `[MCP]` sections;
  `[MCP]` names the servers a session of this workspace starts: the enabled ones
  of `~/.coddy/mcp.json` and of the project's `.coddy/mcp.json` that the trust
  gate lets run.
- **Transcript**: user messages in full-width background boxes; assistant
  markdown (headings, bold/italic, inline code, ``` fences with borders,
  `│ ` quotes, lists, box-drawing tables, OSC 8 links); bare `http://` and
  `https://` URLs in assistant messages are links too. Use Ctrl-click to open
  links in terminals that support OSC 8; italic gray thinking
  blocks (collapse with `ctrl+t`); tool calls as background-tinted boxes
  (pending → success green tint / error red tint) with a bold title naming
  what the call acts on (`read <path>`, `$ command`, `load_skill <skill>`,
  `Searching the docs <query>`, `Reading the docs <page>`,
  `spawn_agent <subagent> · resume · <task> · background · timeout 300s`, where each
  part after the subagent appears only when the call passed it), preview
  capped at 10 lines, and `... (ctrl+o to expand)` reading the full result
  from `sessions/<id>/tool_calls/`. A `spawn_agent` box also carries the
  delegation itself: under the title, in dim italic, the prompt the child
  received, cut at the first of 10 written lines or 600 characters with
  `... (ctrl+o for the whole prompt)`. The child's report lands below it as
  the box body, so the task and the answer read as one block.

![An assistant message with a bare URL rendered as a terminal hyperlink](../assets/console-clickable-link-message-dark-1920.png)

*The plain-text URL is underlined as a clickable terminal link.*

- Generation speed follows the output token count, for example `1.2k tokens · 9.8 tok/s`. Each model call starts a fresh window: 200 tokens with a 50-token step, then 500 tokens with a 100-token step once the call has written 500. While streaming, speed appears at the call's 200th token and stays for the rest of the call, so a call shorter than that shows it only in the finished line. It refreshes every five seconds, including a partial step; a stalled stream keeps the last value. The measurement includes text, reasoning and tool arguments, from the first output delta to the last, and excludes tool execution, permission waits and time to the first token. Live token counts are estimates. When the turn finishes, is cancelled or fails, a caption is saved only if at least one model call has a measurable generation interval. It pairs total output tokens from all calls with the average across measured calls only; reopening the session restores it. Blocking (non-streaming) providers and ACP agent models have no measurable per-model streaming boundaries, so their live output counts have no speed. A streamed call delivered in a single output chunk has no measurable generation interval either: neither its tokens nor its time contribute to the speed average, but its output still counts toward the turn total. With no measurable call interval, live output counters still work, but no speed or persisted generation caption is produced. Speeds below 2 use two decimal places, below 10 one, and 10 or more none.
- **Status**: braille spinner `⠋⠙⠹...` at 80 ms with a live status line while a
  turn runs. The line leads with the turn's own numbers: how long the turn has
  been running, how many tokens the model has generated in it, how many
  background tasks run right now - `15m 08s · 13.5k tokens · 1 running task ·
  Thinking…`. Before the first token it is the clock and the phrase alone
  (`57s · Waiting for the model`), and the tasks appear only while something
  runs. A prompt sent while the session's configured MCP servers are still
  connecting opens on `Connecting MCP servers` instead, with a counter of
  its own, and goes back to waiting for the model when they have answered. The tokens are the agent's `turn_progress` update: the provider's
  figures for the calls that finished plus an estimate of the one in flight, so
  the count moves while the answer streams; a console attached over `--remote`
  receives the same update. Then comes the phrase of the current step and, for a
  step that runs something other than the model, a counter of its own (`2m 05s ·
  1.2k tokens · Running a command · 45s`, `Running a subagent · 40s` while a
  `spawn_agent` call is in flight); thinking, responding and waiting are covered
  by the turn clock. The line carries the phase and **nothing the step acts on** -
  no command, no path, no url: what a call acts on is named once, by the tool
  box above the line, so every phrase is complete on its own (`Running a
  command`, never `Running` waiting for a command to follow it). A plain wait
  escalates with time:
  `Waiting for the model` → `The model is taking longer than usual` (15 s) →
  `Still no response from the server` (60 s). While a permission or question
  modal is open the line shows `Waiting for your approval` / `Waiting for your
  answer` with **no** step counter (nothing is running), and after approval it
  returns to the gated tool with a restarted counter. Phrase table lives in
  `external/cli/status.go` (Go twin of the SPA's `liveStatus.ts`).
- **Plan widget**: current todo entries (`✓` done, `◐` active, `○` pending,
  `✗` failed) above the editor.
- **Editor**: multi-line input between full-width `─` rules (green while the
  buffer holds a `!!` command); wrap-aware
  cursor movement with sticky column; prompt history (up/down at edges, cap
  100); large pastes collapse into `[paste #N +K lines]` markers; scrolled
  content shows `─── ↑ N more ───` borders. Autocomplete: `/` commands on the
  first line and `@` mentions anywhere, `tab` forces path completion on a bare word.
  The `@` list asks the same search the web UI does (`GET /coddy/mentions`,
  in-process when local): the whole workspace ranked against what was typed, so a
  fragment of a name finds a file anywhere in the tree; the index is rebuilt when a
  mention starts, so a file written since the console started is offered and a
  deleted one is gone; a query starting with `/`, `~`, `./` or `../` browses that
  folder, anywhere on disk; `@session:`, `@rule:`, `@agent:` and `@coddy:` (the
  pages of the built-in documentation) list those kinds.
  A cut list says so on its scroll line, `(3/50 of 1204, type to narrow)`. A folder
  or a scheme row keeps the list open; a file ends the mention with a space, quoted
  when its path holds one (a quoted folder closes its quote ahead of the cursor, so
  the text names it even if no file follows). A mention may narrow a file to a line range,
  `@Dockerfile:21-31` or `@f.go#L21-31`, absolute paths included. In remote mode the
  list comes from the server that runs the session. The grammar, what each kind
  attaches and the limits are in [Mentions](../features/mentions.md).
- **Footer**: two dim lines. The first holds
  `cwd (git-branch) [• plan|ask] [• MCP N/M] [• N tasks running (/tasks)] [• accept edits|bypass]`
  on the left and `(provider) model [• reasoning] [• tools <preset>]` on the
  right, the reasoning level whenever the model has one; the second holds
  `↑in ↓out N.N%/ctx` (the tokens of the session and how much of the context
  window it fills) on the left and, under the model, the account usage
  described below. The permission mode closes the left side of the first line when it is not `ask`,
  `bypass` in the warning colour, so a session that approves everything never
  looks like one that asks; it is the mode of the session on screen, and
  `/new` and `/resume` move it, with the line of turn overrides, to the
  session entered. A setting changed for a number of turns adds a line
  in the accent colour under the second one, `next turn: model x • next 3
  turns: reasoning high` (`this turn` while the running turn holds it). The running-task note stays after the turn that started the tasks has
  ended, which is when the status line that counted them is gone. The MCP
  count is there only while a configured server is still connecting after
  the first frame - connected out of the ones being dialed, a held project
  declaration not counted - and leaves the line once every one has
  answered. When the first line does not fit, the notes stay whole: the path
  gives way first, then the model is cut.
  The right side of the second line shows while the active model's provider reports account
  usage (today: `neuraldeep`, read from the hub's `GET /v1/limits`; `codex`,
  read from the Codex backend's usage endpoint; `openai`, read with
  `GET {api_base}/limits` from the row's own `api_base`; `devin`, read from the
  seat-management status RPC, `opencode` on Go, read from `GET /inference/go/v1/usage`, and
  `pi-acp` ACP rows, read from the Google AI Ultra monthly allowance):
  `Pro • 3h 3% • week 7% • wallet -1 229 ₽`,
  the plan, each metered window as percent **used**, and the account's own
  ruble balance for NeuralDeep wallet keys. The reset times stay out of the
  footer: `/usage` prints them in your clock (time of day within 24 h, weekday
  within a week, date and time beyond), and so does a hit limit. NeuralDeep
  shows the day window only when it is above zero; Codex, Devin and OpenCode Go show every
  window they report, a zero one included. A Pi ACP row shows `month` as the percentage
  of the monthly Google AI Ultra allowance used, separately from model-call limits.
  Sign in with `/login google-ai-ultra` inside Pi, not with Coddy's `/login`. Codex windows are labelled by
  their upstream durations (`5h`, `week`, and feature-scoped entries such as
  `Fast model · week`); a Devin quota plan reads `day` and `week` (its
  remaining percents shown as used), an ACU plan reads `acu`, and a source
  with nothing to report reads `quota unavailable` rather than inventing
  numbers. A window at 80 % or more turns to the warning
  colour and a transcript notice says `You've used 82% of your NeuralDeep 3h
  limit · resets 20:59`, once per window and period; a hit limit replaces the
  windows with `limit reached (resets 20:59)` in the error colour (`rate
  limited (retry in 42s)` for a per-minute block, `key blocked`, `wallet
  empty` or `account blocked` for the ones no clock lifts) and posts `Usage
  limit reached` once. With `agent.wait_for_limit_reset` on, a turn that
  hits a limit the retries could never cover (a `429` naming a reset far
  ahead) waits for it instead of failing: the live status row reads `Usage
  limit reached · resuming at 20:59` without a running counter, the footer
  keeps the hub's numbers, and the same call runs again when the limit
  lifts (Esc stops the wait like any turn). A model on NeuralDeep's unlimited option (Qwen ∞)
  reads `∞ volume`. A rejected key reads `neuraldeep: key rejected,
  /login neuraldeep`; when the hub cannot be reached the last
  numbers stay with `(stale)`. On narrow terminals the wallet, the day, the
  week and the plan leave in that order. The numbers arrive from the session
  manager at session start and after every turn (`provider_usage` update,
  same on `--remote`); after `/model` the console asks its backend for the
  numbers of the new provider (from the cache when warm), once a window's
  reset passes it asks for a fresh read, and when the backend deferred a
  refresh by its pacing floor the console reads the cache again when the
  answer says so. Nothing polls otherwise. `usage_limits_panel: false` on
  the provider row switches the panel off: the line stays hidden, `/usage`
  says so, and no request goes to the hub for that row; a configuration
  reload re-reads the cache, so a switched panel follows without a restart.
  Design record: `docs/plans/neuraldeep-usage.md`.

![Completed turn with output tokens and average generation speed in the native console](../assets/generation-speed/generation-speed-console-completed-dark-1280.png)

*The native console keeps the completed turn's output count and average generation speed above the editor*

Rendering is pi's inline main-screen model: line-diff against the previous
frame, synchronized output (`ESC[?2026h/l`), per-line SGR + OSC 8 reset, a
zero-width APC cursor marker for IME hardware-cursor placement, 16 ms render
throttle with immediate renders after keystrokes.

## Commands and keys

Suggestions are available from the first completed reply. After a turn, the empty
editor can show a dim suggestion for the next prompt, including a one-word reply
in Russian such as "продолжай".
**Tab** or **Right** copies it into the draft; typing hides it. The extra model
call repeats the finished turn's own request - the same model and reasoning level,
its system prompt, complete history and tool definitions - with the suggestion
instruction appended as a request-only user message, so a provider that caches
prompts reads the turn's history back from its cache instead of paying for it
again. The turn-context block (the time, the git state) is left out, tools are
never executed and the transcript stays unchanged. Where the turn asked for no
reasoning, the call reserves up to 1024 output tokens, including reasoning, so a
model such as OpenCode's `beam-free` can finish before producing the hint; where
it did ask for reasoning, the turn's own output bound stays, because Anthropic
derives the thinking budget from `max_tokens` and a request whose thinking
parameters differ from the turn's reads none of its cached history. A turn the
provider did not serve from its cache gets no suggestion at all: Coddy reads the
turn's own usage, and over 10000 tokens of it processed rather than read back the
side call is not worth making. The reading applies where a provider reports what
it served from its cache, which the Messages API always does. Suggestions
are enabled by default; set `agent.prompt_suggestions: false` in `config.yaml` to
disable them, or use **Settings → ReAct loop → Prompt suggestions** in the web UI.
With `--remote`, the console fetches the hint from the server and reports whether
it was accepted. The server's `agent.prompt_suggestions` controls generation; no
local model or provider credentials are needed. Tab and Right work the same way.
A new remote turn, server configuration reload or reconnect retires an obsolete
hint and cancels a pending request. If the server does not provide the suggestion
route, the editor continues without a hint. Update both the server and console to
use this feature.

![A dim suggestion in a remote console](../assets/cli-tui/remote-suggestion-hint-dark-1280.png)

*A dim hint from the server, dark theme, 1280px. [Narrow view at 390px](../assets/cli-tui/remote-suggestion-hint-dark-390.png).*

![The remote suggestion accepted into the draft](../assets/cli-tui/remote-suggestion-accepted-dark-1280.png)

*The hint accepted with Tab into an editable draft, dark theme, 1280px. [Accepted with Right at 390px](../assets/cli-tui/remote-suggestion-accepted-dark-390.png).*

Start the first line with `/` and type any part of a command or skill name. The console searches the combined list without regard to case, including in `--remote` mode.

![Console suggestions for /init](../assets/cli-tui/slash-search-init-dark-1280.png)

*The exact match `init` comes first, followed by `init-db` and names that contain `init` later.*

Slash commands: the settings commands `/model`, `/reasoning` (`/effort`),
`/think`, `/nothink`, `/toolset`, `/agent`, `/plan`, `/ask` and `/permissions`, each with
`--once` or `--count=N` for the next turns only
([Session settings](../features/session-settings.md)); client-side `/resume`,
`/new`, `/login`, `/theme`, `/hotkeys`, `/queue`, `/usage`, `/update`, `/tasks`, `/mcp`, `/docs`, `/quit` (`/exit`), and a bare `/goal`, which opens
the goal menu; server-driven `/compact`, `/goal <objective>` and its `pause`, `resume` and `clear` forms, `/export`,
`/plugin`, `/worktree`, and every loaded skill (from the ACP available-commands catalog).
A bare `/model`, `/reasoning`, `/toolset` or `/permissions` opens its picker; with a value
the command is applied by the session manager and the footer shows the change,
and commands followed by a message apply to the turn that message starts. The
transcript gets a line only for a change the agent made itself, such as
`Model: stub/coddy-mini for this session` after its `switch_model` call. `/mode` is gone: the modes have their own commands.
`/toolset` is in the menu only while the configuration has a toolset preset, and
its picker lists the presets and `default`; the footer names the preset the
session runs with after the model and the level (`• tools coding`). A preset
added to the configuration brings both without a restart
([Toolsets](../getting-started/configuration.md#toolsets)).

**Pictures** - **ctrl+v** (**alt+v** where the terminal keeps ctrl+v for its own paste) takes the picture the clipboard holds and puts an `[image #N]` marker into the editor; the prompt that holds the marker carries the picture to a model marked `multimodal`. With an X display the picture first opens in a markup window - pencil, ellipse, rectangle, arrow, text, crop, rotate, undo - and Done attaches it as marked up. A picture a prompt was sent with from the web UI or Telegram shows as `[image #N]` too, and the web UI shows a picture pasted here as a picture ([Pasting and marking up pictures](../features/picture-markup.md)).

For a Codex model that offers [Persistent](../features/codex-persistent.md), the picker and footer show **∞ Persistent**. Type `/reasoning persistent` to select it. Escape interrupts a wait.

**Model memory** — the console is a surface of its own. A session-scoped pick
(`/model`, the picker, or `/model <id>` ahead of a prompt) is remembered in
`$CODDY_HOME/console-state.json` (`{"last_model": "..."}`), and every **new**
session (`/new`, a fresh launch) starts on it instead of `agent.model`. On the
console's very first use - no remembered pick yet - a new session starts on
the alphabetically first configured model. Reopened and resumed sessions keep
the model saved in their bundle, `--model` is a per-invocation override that
does not rewrite the memory, and `coddy -p` always follows the configuration.

![The console after /permissions bypass and a chained /model --once and /reasoning --count=3: bypass in the footer and the line of turn overrides, no line in the transcript](../assets/session-settings/session-settings-console-footer-dark.png)

*After `/permissions bypass` and `/model stub/coddy-mini --once /reasoning high --count=3`: `bypass` in the footer, the turn overrides under the model, nothing in the transcript.*

Enter on a slash suggestion applies and submits in one stroke. `/export [md|html|json|jsonl]
[path]` writes the transcript into the workspace (`docs/features/session-export.md`);
under `--remote` the file lands on the server. `/usage` forces a fresh read
of the active provider's account usage (on a row whose panel is switched
off it names the `usage_limits_panel` switch instead) and prints the
breakdown as a dim block, headed by the brand and, unless the row is named
after its type, the row (`Codex · codex-work`): every window with a ten-cell bar, its percent, counters and reset
time, the live requests-per-minute, the cooldown, the wallet with the last
30 days of spend, a `refresh in Ns (pacing)` line when the pacing
floor deferred the read, and the snapshot's age. OpenCode Go shows `5h`, `week` and `month`. A source reports only the
fields it has: Codex and Devin print the windows and the plan, never rpm,
cooldown or a wallet, and a source with nothing to report prints `quota
unavailable` rather than inventing numbers. Under `--remote` the
server's own key is read, so a `key rejected` line there is informational
(sign in on the server).

`/update` checks for a release even when automatic checks are off, shows `current -> latest`, the installation route and the release notes, and asks for confirmation before installing. It prints download, verification and installation progress, then asks you to exit and start Coddy again; the console never restarts itself. When the installation belongs to a package manager, Homebrew or a container, the command prints the reason and the command to run instead of trying `sudo` or replacing the binary. With `update.check` enabled, the header announces a known release as `update X.Y.Z available, /update`.

![Console update confirmation](../assets/console/update-confirmation-dark-1280.png)

*The console shows the release notes and installation route before confirmation.*

Under `--remote`, `/update` still updates the local console binary. `/update server` checks and updates the attached server through `POST /coddy/update`, then asks separately before `POST /coddy/update/restart`. The restart confirmation warns how many active sessions will be paused and how many background tasks will end; every session must be continued by hand. A server reached through a swarm relay mount uses the same command and routes. The header shows `server update X.Y.Z available, /update server` when the attached server knows a newer release.

`/mcp` opens a server list with scope, status and tool count, and `off` beside
a switched-off server whose status is a trust verdict. Enter opens a server's
controls for enable/disable, project trust and individual tools. Grant and
revoke are offered for a project server under `mcp.project_trust: ask` only,
like the shield of the web UI. Before an approval the console prints the whole
declaration above the choice - transport, command line or URL, the names of its
variables and headers, the workspace and the file - and the approval names that
declaration by its fingerprint, so a checkout rewritten in between is refused
rather than approved. Disabling a project server stores a switch under the
operator's home instead of editing the checkout, and a switch reaches the live
session at once: that server connects or closes, the others keep running. The
same menu works over `--remote` through the MCP management routes.

![The console /mcp server list with a disabled global server and an untrusted project server](../assets/mcp/mcp-console-dark-1280.png)

*`/mcp` shows both scopes and the trust state before opening a server's controls.*

The session goal ([Session goal and supervisor](../features/session-supervisor.md))
shows in the console as transcript rows, a footer note and a menu.
`/goal <objective>` goes to the session manager like any prompt: it sets the goal and starts working on it at once,
and so do `/goal pause`, `/goal resume` and `/goal clear`. A turn the
supervisor starts is a dim row in the transcript instead of the instruction
the model reads - `◎ Goal set: ...`, `◎ Goal continuation 1 of 10: <what the
check found>` with the remaining work under it, `◎ Goal resumed: ...` - live
and when the session is resumed, and a change the supervisor makes on its own
(`Goal blocked: <its question>`, `Goal complete: ...`) is one line, in the
warning colour for a goal that waits for the operator. While there is a goal
the footer names it after the notes of the first line: `◎ goal active 1/10
(/goal)` in the accent colour, `blocked` in the warning colour, `complete` in
green, `paused` and `limited` muted; on a narrow terminal the note drops the
command, then the count, before the path is cut to nothing. A bare `/goal`
opens the goal menu in place of the editor: the objective, the status and why,
the last check with its verdict, whether a verifier confirmed it and the work
it found remaining, the checklist the supervisor keeps, and the numbers -
continuations used of `supervisor.max_continuations`, checks, the time the
goal's turns ran and the tokens they spent against `supervisor.token_budget`.
**Pause** is offered while the supervisor works on the goal, **Resume** while it
is paused, blocked or out of budget (it sends `/goal resume`, which starts a
turn), and **Clear** asks before it removes the goal. The menu follows the goal
while it is open. Under `--remote` the menu reads and changes the goal through
`GET`, `PATCH` and `DELETE /coddy/sessions/{id}/goal`, and the footer follows
the `session_goal` events of the server, so a goal paused in a browser shows
here too.

![The console with a blocked session goal: the goal rows, the blocked notice, the goal menu and the footer note](../assets/session-supervisor/goal-console-blocked-dark-1280.png)

*A goal the supervisor continued once and then blocked on a question: the rows in the transcript, the goal menu over the editor and `◎ goal blocked (/goal)` in the footer.*

`/tasks` opens the background tasks of the session in the place of the editor
([Background tasks](../features/background-tasks.md#in-the-console)). The
agent has had `background_list`, `background_output` and `background_stop`
all along; this is the operator's side of the same pool. Every task is one
row: a status mark, a tag that says what stands behind it (`shell` for a
command, the agent's name for a subagent run, `memory` for a delegation to the
memory subagent), the title - the command, or what the agent was asked to do - and how
it is going (`1m 08s · est. 5m 00s`, `1m 30s` once it has ended), with the
model and the tokens of an agent run (`44s · qwen3.8-27b · 88.7k tokens`),
newest first, the way the web UI's Tasks panel lists them. A running task that
will wake the agent when it ends says `wakes the agent` in its row, where the
web UI's card has its bell. How a task ended
is its mark (`✓`, `✗`, `■`); the open task says it in words. **enter** opens
the task under the cursor: how it ended with the exit code and the duration
(`failed · exit 2 · 1m 30s`), its command, the child session of an agent run,
the error it ended with unless that is only the exit code again, and the last
lines of its output, read again while the task
runs and once more when it ends, for what it printed last. One output read is
in flight at a time, like the list read, so a slow server does not collect a
queue of them. **s** stops the task under the cursor or the open one, process group
and all; **r** reads everything again; **escape** leaves an open task first,
then the overlay. Under `--remote` the rows, the output and the stop go
through the server's REST routes, so the overlay manages the processes of the
machine the agent runs on. The list refreshes every 2.5 s while the overlay is
open, a turn runs or a task runs, and every 15 s otherwise; between turns the
footer keeps saying how many tasks still run.

A background task the agent started wakes it in this console when it ends,
unless the call set `notify_on_finish: false` ([Background tasks](../features/background-tasks.md#waking-the-agent-when-a-task-finishes)).

**F1** opens Coddy's own documentation in the place of the editor, read out of
the binary ([Built-in documentation](../features/built-in-docs.md#the-console-help)):
typing searches the sections, **enter** opens one at its section, **tab** moves
between sections, **n** and **p** turn the pages, **escape** goes back.
`/docs [words or page]` opens the same screen where the terminal keeps F1 for
itself (GNOME Terminal does), on a search or straight on a page:
`/docs features/mentions#completion`. The pages are in the terminal's language,
`CODDY_LANG` or the locale (`LC_ALL`, `LC_MESSAGES`, `LANG`), and so is the
documentation the console's turns attach and the agent reads.

![The console help on F1: the sections a search found](../assets/cli-tui/19-docs-search.png)

*F1, then `telegram proxy`: the sections found, the selected one with its address and snippet*
The woken turn runs like a typed one - the status line, the queue, a gated tool
asking in the permission modal - and shows nothing where the operator's message
would stand: the agent's answer follows the previous turn, as the work carrying
on, live and when `/resume` replays the session. `/tasks` is where the task
says it: `wakes the agent` while it runs, `woke the agent` once its end has
started the turn. A wake that lands while a turn, a `!!` command or a session
switch is in progress waits for it to end; one for a session the console has
left with `/new` or `/resume` waits until the operator comes back to that
session, and a dim line says once where it is waiting. `coddy -p` runs no
waker, so there the tool tells the model that nothing will wake it.

Submitting while a turn runs the first time asks for the default queue mode on
the status line: **1** steer, **2** after the turn, **Esc** puts the draft back.
The answer is saved as `agent.queue_mode` and the message is queued; one sent
with **Tab** still goes in the other mode, and a second message written before
the answer joins the first. Thereafter **Enter** uses that mode and **Tab** the
other: `steer` reaches the next ReAct step, while `after_turn` runs as a
separate prompt after the answer ([Message queue](../features/message-queue.md)).
Waiting messages appear above the input, numbered for `/queue` commands:

```
queued messages (2) · /queue to manage
1. [steer] check the Windows path too
2. [after_turn] and skip the integration suite
```

`/queue` lists them, `/queue mode <n> steer|after_turn` changes one, `/queue drop <n>` takes one back and puts its text into the input, ahead of anything typed since, and `/queue clear` empties
the queue. A message the turn reads, and an after-turn message as its prompt
starts, appear in the transcript as your message, with the files a mention
brought collapsed to the mention. `escape` cancels the turn and its unread steer messages; after-turn messages remain waiting without auto-starting. Under `--remote`, these controls also work for a turn another client
started on the same `coddy serve`: **Enter** queues text for that turn and
**Escape** requests cancellation. A successful cancel response acknowledges
the request; the server can still be releasing the turn.

The remote console reads the session's activity and queue on open and
reconnect, and receives changes through `GET /coddy/events`. Ordinary queue
deliveries keep the highest observed version. After a server restart, only
the latest fresh snapshot, with no intervening queue update, may lower that
version (including to zero). Recovery also fences delayed pre-restart replies
and notifications, so they cannot bring old rows back. This works even when
the restarted server is already running a turn. A failed read or crossed snapshot is re-read, with up to three attempts
and a short delay; a newer refresh or shutdown stops the old recovery. Queue reads have their own timeout budget, so a slow activity
read cannot use it up. Server activity stays separate
from the console's own prompt request: observing another client's turn does
not start or finish that request. These controls do not subscribe to the
other client's live transcript or transfer its permission/question dialogs.

If a turn ends between Enter and queue admission, the console restores the
submitted text alongside any newer draft rather than automatically starting
another prompt. Send it again once the session is idle.

![A remote console with Stop and queue controls for an externally started turn](../assets/message-queue/stop-queue-remote-tui-dark-1280.png)

*A remote console controlling an externally started turn: Enter queues a follow-up and Escape requests cancellation.*

This shared queue requires clients of the same server process. A bare local
console or local ACP process that shares only the sessions directory has its
own queue and answer channels; cross-process cancellation uses the bundle's
cancel marker. One-shot `-p/--prompt` callers retain their existing prompt
and non-interactive permission/question behavior.

`/reasoning` without an argument opens a selector with the active model's
available levels; selecting a value persists that level on the session.
`/reasoning <level>` immediately selects and persists that level instead.
`shift+tab` cycles through the same levels and persists its selection in the
same way. Models without reasoning levels report that reasoning is unavailable;
an unsupported direct value reports the levels that can be selected.

Agent self-configuration works as it does over ACP and HTTP: every turn
offers the staged config tools (`config_get`, `config_set`,
`config_changes`, `config_commit`, `config_revert`, `config_rollback`; see
**Agent self-configuration** in `docs/reference/config.md`), and a commit or
rollback hot-reloads the running console, so the model catalog (`ctrl+l`,
`ctrl+p`), the footer, and the header's `[Context]`, `[Skills]`, `[Rules]`,
and `[MCP]` sections follow the new file without a restart. MCP servers are
not in that file: the console watches `~/.coddy/mcp.json` and an edit of it
reaches the session within a couple of seconds ([MCP](../features/mcp.md#edits-made-outside-coddy)). `-p/--prompt`
offers the same tools; under `--remote` the server owns the reload.

| Key | Action |
|-----|--------|
| enter | send when idle; during a turn, queue the draft in `agent.queue_mode` (the first time asks which) |
| tab | during a turn with a draft, queue it in the other mode |
| shift+enter / ctrl+j | newline (backslash+enter also splits) |
| escape | interrupt the running turn (`HandleSessionCancel`), or stop a `!!` command or a `/login` sign-in |
| ctrl+c | clear editor; twice within 2 s exits |
| ctrl+d | exit when the editor is empty |
| ctrl+l | model selector |
| F1 | the built-in documentation: search, read, turn pages (`/docs` too) |
| ctrl+p / ctrl+shift+p | cycle configured models |
| shift+tab | cycle and persist the session reasoning level (models with `reasoning_levels`) |
| ctrl+o | expand header hints + last tool output + last `!!` block |
| ctrl+t | collapse/expand thinking blocks |
| up / down | history at the first/last line; cursor movement otherwise |

## Local shell (`!!`)

A submitted line that starts with `!!` is not a prompt. Coddy runs the rest of
it in the workspace with the shell `run_command` uses, and neither the command
nor its output is shown to the model, persisted in the session bundle, or
counted against the context window. This is pi's bash-mode prefix; pi's other
half, `!`, which feeds the output back to the model, is still deferred.

- the prefix counts at the start of the submitted line only; while the buffer
  holds a command the editor rules turn green. To send a prompt that really
  starts with `!!`, escape it once: `\!!careful` reaches the model as
  `!!careful`;
- output streams into its own transcript block: the last 10 lines while
  collapsed, the whole capture on `ctrl+o`, and a closing `exit N` when the
  command failed. Output is decoded and stripped of control sequences exactly
  like tool output, and only the last 256 KiB is kept (the block says how much
  it dropped), so a `tail -f` neither grows the console nor slows it down;
- there is no permission modal, and `ask` / `accept_edits` / `bypass` do not
  apply: the operator who typed the command is the principal, not the model.
  Plan mode restricts the agent's tools, not the terminal in front of you;
- `escape` kills the running command and the process group it leads, and so
  does quitting the console, so nothing keeps printing into the terminal coddy
  just gave back. Work the command deliberately detaches (`cmd &`, `nohup`)
  outlives it exactly as in your own shell: once the command itself exits the
  console has nothing left to stop. A second `escape` gives the console back
  when a kill cannot reap its target at all. There is no timeout and no
  adoption into the background task pool - that pool is agent-visible on
  purpose;
- one at a time: a `!!` line is refused while a turn runs, and while a command
  runs the console refuses prompts, another `!!`, and every modal (`/new`,
  `/resume`, `/permissions`, `/theme`, `ctrl+l`), each with a status line saying so -
  none of them queue. A modal would swallow `escape`, which is the only key
  that stops the command;
- the command reads from the null device, not from the terminal: an
  interactive program (`!!python`) sees EOF instead of stealing keystrokes
  from the editor;
- `--remote` refuses it. The session workspace lives on the server, so running
  the command on this machine would silently touch a different tree;
- `-p/--prompt` does not interpret the prefix: a one-shot prompt goes to the
  model verbatim.

The block belongs to the running console only. Reopening the session with
`-c`, `--session-id`, or `/resume` does not replay it, because nothing about a
`!!` command is written to disk.

Modals replace the editor while open: permission requests (the option list
comes from the agent's `permission.Options`), the question tool (single or
multi-select via space, and a free-text **Custom answer...** unless the question
sets `custom` to `false`; the typed text joins the options ticked beside it),
model/reasoning/permission/theme/session
selectors (`→ ` cursor, type-to-filter, `(i/n)` scroll indicator).

A selector sizes its list to the terminal when it opens and again on every
resize, so a short screen - a phone, a split pane - still shows what the choice
is about. Its borders, its title, the body a trust prompt or `/goal` prints
above the list, the help line, the scroll indicator and the footer under the
modal keep their rows; the list takes what is left, down to a single row, and
scrolls through the rest.

A background subagent keeps working after the turn that spawned it has ended,
and when it needs a permission it asks through the same modal, titled
`[subagent <name>] …`, between turns too. A permission or question that
arrives while another one is on screen waits for it instead of replacing it,
and a prompt whose asker gave up (the subagent was stopped or timed out) is
taken down. A subagent's prompt still open when the turn that spawned it ends
closes with that turn and reopens at once as the subagent's own, so it is
answered once. One-shot print mode exits with its turn, so a background
subagent there is refused with a reason instead.

The question modal spends every row on its option label and prints the
description of the highlighted option under the list, word-wrapped over the
whole width, so a sentence-long answer stays readable instead of being cut at
a column boundary. When the question is answered, its tool block shows the
questions with the chosen answers (`→ answer`, `→ (no answer)` for a dismissed
one) rather than the JSON the tool hands the model.

## Flags

`--config --home --cwd --sessions-dir` mirror the other subcommands.
`-t/--test-config` checks the config file the console would load against the
schema and the loader's rules, prints each problem with its line and how to fix
it, and exits with status 1 on errors (see
[config.md](../getting-started/configuration.md#checking-the-file-from-the-command-line)); it works in
lean builds without the `cli` tag as well. `--dry-run` goes one step further:
after that check it probes what the file points at - the directories it
names, every provider's model list (address and credential in one request),
the MCP commands, the Telegram token, the `--remote` target when one is
given - and exits with status 1 when a probe fails. Alone it prints only the
problems and a status line; together with `--test-config` it prints the config
check report and every probe (see
[config.md](../getting-started/configuration.md#dry-run-probing-what-the-file-points-at)).
`--session-id <id>` reopens (or creates) that session and replays its
transcript. `-c/--continue` reopens the most recent session recorded for this
folder, leaving out the runs of one-shot print mode, which only `-c -p`
continues (errors when none exists; mutually exclusive with `--session-id` and
`--resume`). `--resume` opens the session picker first and creates nothing
until you choose, print runs left out of it too (mutually exclusive with
`--session-id`; `--model`,
`--mode`, and `--permission-mode` apply to whichever session the picker
selects). `--model`, `--mode agent|plan|ask`, and
`--permission-mode ask|accept_edits|bypass` apply through the validated
manager config-option API before the UI starts, in every launch mode
(interactive, `--continue`, `--resume`, and `--prompt`), and they are written
to the session like a switch made in it, the permission mode included, so the
session keeps them when it is opened again, after a restart too; the permission
mode stays with that session and does not become the mode new sessions start
in, since a run from the command line is a task of its own. `--theme
dark|light|auto` (auto falls back COLORFGBG → dark). `--plain` disables
terminal queries, modifyOtherKeys, titles, and OSC 8 for deterministic
automation. Logging is forced away from the terminal into
`<home>/logs/cli.log` (`--log-file`, `--log-level`). `--log-level` takes a
bare level or a comma-separated spec that raises one subsystem on its own,
for example `--log-level "info,agent=debug"` (see
[config-reference.md](../reference/config.md#logger)).

## One-shot print mode (`-p/--prompt`)

`coddy -p "..."` (or `coddy cli --prompt "..."`) runs a single agent turn
without a terminal: assistant text streams to stdout, diagnostics go to
stderr, and the process exits non-zero on errors or a cancelled turn. No tty
is required, so it fits scripts and cron. The turn persists as a session
marked as a print run (`origin: print` in `session.json`), and `-c -p "..."`
continues it - tokens, files, and tool state carry over exactly like the
interactive console. The lists a person picks a conversation from leave print
runs out: the web UI's History until its **CLI runs** filter is chosen,
`/resume`, the interactive `coddy -c` and an editor's `session/list`
([Sessions](../features/sessions.md#tags-and-the-archive)). `coddy sessions
list` still lists them, so a run that timed out is found by its folder and
continued with `--session-id <id> -p "..."`. A session the run reopens (`-c`,
an existing `--session-id`) keeps the origin it had. Permission requests
resolve non-interactively: `bypass` allows, except a forced prompt (a hook's
`ask`, a command the decisions check did not clear), anything else rejects the
call with a note on stderr. The question tool returns empty answers. `--model`,
`--mode`, `--permission-mode`, `--session-id`, and `--continue` all combine
with `--prompt`; `--resume` does not (it needs the interactive picker).

`--ephemeral` deletes the run's session when the run ends, however it ends:
a failed setting, a failed turn and a cancelled one included. The session
exists while the run does, so subagents, background commands and tool
records work as in any run, and the deletion stops whatever the run left
running. A crash can leave the session behind, hidden like every print run.
A deletion that fails is a warning on stderr and leaves the exit status to
the turn. Under `--remote` the server deletes it. The flag is refused without
a one-shot prompt, and with `-c` or `--session-id`, whose sessions are not
the run's own to remove.

### Prompt from a file or stdin

A prompt does not have to pass through the command line, where the operating
system caps a single argument (128 KiB on Linux) and `$(< file)` loses the
file's trailing newlines. coddy reads it itself:

```bash
coddy -p - < brief.md          # the prompt on stdin
cat brief.md | coddy -p        # the same: a bare -p reads a pipe
coddy -i brief.md --mode ask   # the prompt from a named file
coddy -p -i brief.md           # the same, -p only asks for print mode
```

The prompt comes from exactly one place: the text after `-p`, stdin (`-p -`,
`-i -`, or a bare `-p` when stdin is not a terminal), or the file `-i`
names. `-p -` on a terminal says on stderr that it reads the prompt from it
and takes what is typed until ctrl+d. A prompt that is itself a coddy flag
(`-c`, `--mode`) needs the `-p=-c` spelling, since a bare `-p` followed by a
flag reads the prompt from stdin. It is sent exactly as read, line endings, trailing newlines and quotes
included, and it is read like typed text: an `@path` mention in it attaches
that file, and a leading `/skill` or `/model ...` works as it does in the
editor. A relative `-i` path resolves from the directory the command runs in,
as any shell argument does (`--cwd` moves the session, not the path).
Symlinks are followed, a FIFO such as `-i <(make report)` is read to its end,
and a directory is refused.

### Data piped under a prompt

When the prompt came from the command line or from `-i` and stdin is a pipe or
a redirected file, coddy reads stdin to its end and attaches it after the
prompt, the way `codex exec` appends a piped stdin:

```bash
git diff origin/main...HEAD | coddy -p "Review this change" --mode ask
make test 2>&1 | coddy -p "Why does the build fail?"
coddy -p "Summarize the incidents" < app.log
```

The model reads it as `<coddy_attachment path="stdin" name="stdin"
kind="stdin">`, and a transcript shows `[stdin]` in its place. It is data: an
`@` inside it reads no file and fetches no page, a `/command` inside it runs
nothing, so text from a source you do not control belongs here and not in the
prompt. A line on stderr says how much was attached, and blank input attaches
nothing. A terminal, `/dev/null` and a socket on stdin are never attached;
they are read only when the prompt itself is to come from stdin (`-p -`, and
for all but a terminal a bare `-p`, so a program that spawns coddy can write
the prompt into it).

This changes what an existing `coddy -p "..."` sends wherever its stdin
carries something else. Pass `--no-stdin` (or redirect `< /dev/null`) there:

- in a `while read -r f; do ...; done < list` loop, where the first run would
  read the rest of the list;
- behind `ssh host coddy -p ...`, which keeps stdin open (`ssh -n` works too);
- in a CI runner that feeds the job script to the shell on stdin, as GitLab's
  runners do: without the flag coddy would read the rest of the script, send it
  to the model, and the lines after it would never run;
- in a git hook that receives ref lines on stdin (`pre-push`, `pre-receive`),
  and in a container started with `docker run -i`;
- in Windows PowerShell, which has no `<` redirection.

A pipe that stays silent for 3 seconds gets one line on stderr saying the run
is waiting for input, and the run keeps waiting: a slow producer such as
`make` still gets its output attached, and a pipe nobody closes shows up as a
message instead of a silent hang.

### What is refused

The input is read and checked before the configuration loads, before a
session exists and before any request, so a refused run sends nothing and
exits 1:

- two prompts (`-p "text" -i brief.md`, `-p - -i brief.md`), a repeated `-p`
  or `-i`, an empty `-p ""`, or words left after the flags (`coddy -p fix the
  bug` stops on "the": quote the prompt);
- a missing or unreadable file, or a directory;
- text that is not UTF-8 (the error names the byte offset) or that holds a NUL
  byte. A UTF-8 byte order mark is dropped and UTF-16 with a byte order mark is
  decoded; any other encoding, UTF-16 without the mark included, needs
  converting first (`iconv -f cp1251 -t utf-8`);
- more than 8 MiB of prompt input, the prompt file and stdin together. Nothing
  is cut short to fit. The limit is on what coddy reads; whether a prompt that
  large fits is up to the model's context window.

Under `--remote` the client reads everything and sends the prompt as the
request's `input` and the piped data as a literal attachment of kind `stdin`.
The server trims whitespace around `input`, so the prompt's own leading and
trailing newlines do not survive the trip, while the attachment arrives byte
for byte. An `@` mention in a prompt file resolves on the server, in its
workspace.

## Remote mode (`--remote`)

`--remote <target>` points the console (interactive and `-p` print runs) at a
remote `coddy serve` server instead of running the agent in-process. The
target is a configured remote name (`httpserver.remotes`), a bare
`host:port` (scheme defaults to http), or a full http(s) URL. The bearer
token is the first of `--remote-token`, the `token` of the matching
`httpserver.remotes` entry (a node mount under a configured relay takes the
relay's) and `CODDY_REMOTE_TOKEN`. The same pair of flags works on
`coddy acp`, so an ACP editor can drive a remote coddy too.

Turns execute on the server in its workspace. For a turn this console starts,
the transcript, tool boxes, thinking, plan updates, token and context stats
stream back over SSE;
permission and question modals answer through the server's REST endpoints;
`ctrl+o` fetches full tool output from the server. The model selector lists
the remote catalog (`GET /v1/models`) and shows a session with no model of
its own on the row the server marks `default` (the server's `agent.model`, or
its first `models` row when `agent.model` names one it does not list),
and `/resume`, `-c`, and
`--session-id` operate on the server's session list (the local folder filter
does not apply). The settings commands change the server's session through
the same `PATCH /coddy/sessions/{id}` the browser uses, the permission mode
included: `/permissions`, `--permission-mode` and the dialog's session switch
all reach the server, and the footer follows the server's
`session_settings` events and, when a session is loaded, the snapshot the
server answers with. A change made before the server has the session
is held and sent as command lines ahead of the first prompt. `/reasoning`
and `shift+tab` persist the selected reasoning level on the server session. Sessions persist only on the server; the startup banner shows
`remote: <url>` and the exit hint prints a reconnect command with `--remote`
included.

With `--remote`, the server supplies the levels in `/reasoning` and the selection in the footer. If you also have a local model with the same ID, its defaults stay local.

Subagents run on the remote host: the definitions, the trust receipts and the
child sessions are the server's. Approve a project definition there (`coddy
agents trust` on the server, or `POST /coddy/subagents/{name}/trust`); the
local `coddy agents` subcommands do not take `--remote`. A child's permission
prompts reach the remote console like the parent's own, prefixed
`[subagent <name>]`, and the status line reads `Running a subagent` while
the child runs; the subagent that took the task is named by the tool box above
the line, which the status line never repeats. A background child that asks after the turn ended reaches the
console too: the server announces the prompt on its events stream and the
console opens the modal for the sessions it opened, answering the child
session; answered first in a browser or a chat, the modal closes. After reconnecting, the console reconciles the complete pending-request snapshot: prompts answered while offline close, while requests still waiting remain open without duplicate modals. An interrupted snapshot does not dismiss a pending request. The footer shows the local folder; the trust receipt is keyed
by the server-side session workspace (the server's default cwd for a session
the console created). A dropped connection leaves the server turn and its
child running; `/resume` shows the outcome once it ends, and an answer to a
prompt the server has already withdrawn is ignored. A turn the server woke on
its own in a session the console has open - a finished `notify_on_finish` task -
is followed on the session's composer relay, announced by `background_wake` on
the events stream - or, for a console that opens the session (`/resume`,
`--session-id`) while that turn is already running, by the `backgroundWake` of
the session's activity, and after a reconnect by the events stream's snapshot,
which picks the same turn up after the last frame shown: the answer and a
permission prompt reach the console as for a turn it started, and a prompt answered first in a browser
closes again. The console's own waker stays off under `--remote`: the tasks run
in the server's pool, and the server wakes the agent. Quitting the console
mid-turn waits briefly for the remote cancel to reach the server. See
`docs/features/subagents.md`, Remote mode.

## Subagent definitions (`coddy agents`)

Three subcommands manage the subagent definitions the agent may delegate to
(`docs/features/subagents.md`). They need no build tag, like `coddy mcp` and
`coddy rules`:

```
coddy agents list [--cwd DIR]
coddy agents trust <name> [--cwd DIR]
coddy agents untrust <name> [--cwd DIR]
```

`list` prints the workspace (in a linked git worktree also the main checkout its
approvals are kept for) and the effective `subagents.project_trust`, then
the catalog as a table with `NAME`, `SCOPE` (`builtin`, `user`, `project`),
`TRUST` (`trusted` or `needs_approval`), `FLAGS` (`hidden`, `model=…`,
`mode=…`), `DESCRIPTION` and `PATH` (`(embedded)` for built-ins), a `(total N)`
line, and a hint when project definitions await approval. `trust` prints the
effective declaration first (file, model, mode, permission mode, tool lists,
digest, receipt path) and then records a receipt for the file as it is on disk
right now, keyed by the canonical workspace (a linked git worktree uses its main
checkout's), the name and the file digest, in
`<home>/subagents-trust.json`; a built-in or user-scope name needs no approval
and the command says so. `untrust` withdraws a receipt. `--cwd` defaults to the
process working directory, resolved like `coddy mcp`. Under
`subagents.project_trust: deny` project files are not listed at all, and under
`allow` they need no receipt.

A request to continue a run adds `resume` after the name, as in `spawn_agent explore · resume`. The result below tells you whether the request succeeded.

![A resume request for a missing child session](../assets/cli-tui/subagent-resume-dark-1280.png)

In the console a `spawn_agent` call shows as a tool box whose title names the
subagent that took the task (`spawn_agent explore · find every caller`), with
the prompt the child received rendered under it and the child's report added as
the body when it comes back; the status line reads `Running a subagent`
with its elapsed counter for as long as the child runs, and the box title is
where the name is.

![A delegated run in the console transcript](../assets/cli-tui/13-subagent-delegation.png)

*A loaded skill and a delegated run: the box titles name the skill, and the
subagent with the task and the timeout it was given; the dim italic block is
the prompt the child received, and the child's report follows it*

A child's permission request, while its spawning turn is
still alive, opens the usual modal in the parent chat with the title prefixed
`[subagent <name>]`. `-c` never picks a child session, and a console prompt sent to one is refused with a message naming
the parent session. The web UI sends text and attachments through a separate route.

## Hook definition files (`coddy hooks`)

Three subcommands manage the hook definition files a session would load
(`docs/features/hooks.md`). They need no build tag, like `coddy agents`:

```
coddy hooks list [--cwd DIR]
coddy hooks trust <file> [--cwd DIR]
coddy hooks untrust <file> [--cwd DIR]
```

`list` prints the workspace (in a linked git worktree also the main checkout its
approvals are kept for) and the effective `hooks.project_trust`, then a
table with `FILE` (the name receipts use: the workspace-relative path for a
project file, the absolute path for the operator's own), `SCOPE` (`user`,
`project`), `TRUST` (`trusted` or `needs_approval`) and `HOOKS` (a summary such
as `PreToolUse(run_command); PostToolUse(*)`, or `invalid: <error>` for a file
that does not parse), a `(total N)` line, and a hint when project files await
approval. `trust` prints the hooks it is about to approve (event, matcher,
command) and records a receipt for the file as it is on disk right now, keyed
by the canonical workspace (a linked git worktree uses its main checkout's), the
file and its digest, in
`<home>/hooks-trust.json`; a user-scope file needs no approval and the command
says so, and an invalid file is refused. `untrust` withdraws a receipt. `--cwd`
defaults to the process working directory, resolved like `coddy mcp`. Under
`hooks.project_trust: deny` project files are not listed at all, and under
`allow` they need no receipt. A remote console (`--remote`) approves through
`POST /coddy/hooks/trust` on the server instead, because the receipt must live
on the machine running the hooks.

## Security

All text from outside the renderer — model output, tool previews, titles,
file names, skill and MCP names — is sanitized before display: ESC, C0
controls (except newline and tab), DEL, and C1 controls are stripped, so
model- or tool-supplied escape sequences can never reach the terminal. The
only control sequences in rendered lines are renderer-generated styling.

Permission mode `ask` renders every request as a modal; `bypass` short-circuits
exactly like the ACP `serverRef` path. The `!!` prefix has no permission gate
by design (see **Local shell**): it can only be reached from a submitted
editor buffer, never from model output, so nothing the model writes can start
a command through it. Project-local MCP servers still go
through the workspace trust gate; a server pending approval stays disconnected
and is visible via `coddy mcp list` (approve with `coddy mcp trust <name>`).

## Captures

![The launch line, header, editor and footer of a fresh console](../assets/screenshot-console-start.png)

*The launch line with the header, the `[Context]` and `[Skills]` sections, the editor and the footer with the account usage of the model's provider*

![The ctrl+l model selector](../assets/screenshot-console-models.png)

*The ctrl+l model selector: every configured model, the current one marked with the arrow*

![The first frame with the MCP count in the footer while a server is still connecting](../assets/cli-tui/21-mcp-connecting.png)

*The first frame: the console is drawn and takes keys while its MCP servers connect, and the footer counts them (`MCP 1/2`)*

![A prompt sent before the servers answered: the status line reads Connecting MCP servers](../assets/cli-tui/22-mcp-connecting-turn.png)

*A prompt sent before the servers answered waits for its tool list on the status line*

![The ctrl+l model selector in a nine-row terminal](../assets/cli-tui/23-short-terminal-selector.png)

*A nine-row terminal: the list gives up rows so the borders, the title, the highlighted model, the `(6/8)` scroll indicator, the help line and the footer all stay on screen*

![The usage footer with the account windows](../assets/cli-tui/09-usage-footer.png)

*The usage footer with the account windows*

![The footer warning as a window fills up](../assets/cli-tui/10-usage-warning.png)

*The footer warning as a window fills up*

![A limit hit: the turn waits for the reset](../assets/cli-tui/11-usage-blocked.png)

*A limit hit: the turn waits for the reset*

![The turn resuming after the reset](../assets/cli-tui/12-usage-resuming.png)

*The turn resuming after the reset*

![The status line of a running turn: 2s, 64 tokens, 1 running task, Responding](../assets/cli-tui/14-turn-progress.png)

*The status line of a running turn leads with its clock, the tokens generated in it and the running background task; the footer names the task as well*

![The /tasks overlay listing a running command](../assets/cli-tui/15-tasks-overlay.png)

*`/tasks`: the background tasks of the session in the place of the editor*

![A task opened in the /tasks overlay: its command and the last lines of its output](../assets/cli-tui/16-tasks-output.png)

*A task opened with enter: the command, the last lines of its output, and `s` to stop it*

![The /tasks overlay after a background wake: the running build wakes the agent, the failed test run woke it](../assets/cli-tui/17-tasks-wake.png)

*After a wake: the agent's answer follows its previous turn with nothing in between, and `/tasks` says which task woke it and which one will*

![The mention list for "@ment": a folder and four files ranked from across the tree, each with its kind](../assets/cli-tui/18-mention-list.png)

*`@ment`: the whole workspace ranked against the fragment, the kind of every row, and how many matched beyond the fifty the list holds*

Two capture sets exist, and they answer different questions.

`docs/assets/screenshot-console-*.png` are photographs of the running console
in a real **Konsole** window (1920 px wide, cropped to the used rows): the
launch line and header with `[Context]` / `[Skills]`
(`screenshot-console-start.png`), the `ctrl+l` model selector
(`screenshot-console-models.png`), and a finished turn with a tool box, a
thinking block, and the footer counters (`screenshot-console-chat.png`), plus
the first start of a fresh install, its header pointing at `/login`
(`screenshot-console-login-hint.png`, on an empty `CODDY_HOME`). Use
these in README and on the site: they show what a user actually sees in a
terminal emulator. They are taken on a clean `CODDY_HOME` with two skills of
its own and a small project with an `AGENTS.md`, so the header lists what a
new user sees.

`docs/assets/cli-tui/` holds PNGs rendered from the pyte buffer by one
`examples/cli/capture_*.py` script per feature, each driving the shared e2e
driver against a scripted stand-in model. Those are references for colors and
cell layout, not marketing images; regenerate the ones whose chrome changed.
`examples/cli/capture.py` renders the basic states (startup, the slash menu, the
model selector, a turn) for a comparison on your own machine; none of them is
committed. The four usage states
(`09-usage-footer`, `10-usage-warning`, `12-usage-resuming`,
`11-usage-blocked`) come from `examples/cli/capture_usage.py`, which stands
a fake hub `GET /limits` behind `CODDY_NEURALDEEP_BASE_URL`, plus one chat
completion that answers a `429` naming a reset far ahead for the waiting
turn, so no real key is needed; only their PNGs are kept.
`13-subagent-delegation` comes from `examples/cli/capture_subagent.py` the
same way: a local OpenAI-compatible endpoint scripts a `load_skill` call, a
`spawn_agent` call, the child's report and the parent's answer, so the shot
needs neither a provider nor a key. `18-mention-list` comes from
`examples/cli/capture_mentions.py`, which lays out the files of this
repository empty and under git in a temporary folder, with a temporary home,
and types `@ment` against a provider that is never asked anything.
`session-settings-console-footer-dark` comes from
`examples/cli/capture_settings.py`: `/permissions bypass`, then a chained
`/model --once /reasoning --count=3`, with a temporary home standing in for
`HOME` too, so the header lists the bundled skills only.
`login-provider-picker-dark-1280` and `login-signed-in-dark-1280` both come
from `examples/cli/capture_login.py`: the picker a fresh console opens by
itself on an empty `CODDY_HOME`, and then NeuralDeep taken from it, with the
hub and the API base pointed at a local stand-in that answers the device
sign-in, the account, the tier's models and the usage, so neither a hub nor a
key is needed. `23-short-terminal-selector` comes from
`examples/cli/capture_short_terminal.py`, which opens the `ctrl+l` selector in
a nine-row pty against a provider that only lists its models; `CODDY_BIN` and
`CLI_E2E_ROWS` point the same script at another binary or another height,
which is how the state before a fix is captured beside the state after it.


## Testing

- Unit + BDD: `go test -tags=cli ./...`; the happy-path spec is
  `features/cli_tui.feature` run by `external/cli/bdd_cli_tui_test.go`
  (stub runner, fake terminal — no LLM, no pty). The provider usage
  scenarios stand a fake hub `GET /limits` behind
  `CODDY_NEURALDEEP_BASE_URL` (process-wide, so the package stays
  sequential) and drive the manager's pacing clock with
  `SetProviderUsageClock`; `external/cli/usage_test.go` pins the footer
  wording, the drop order, the blocker copy, the sanitising of hub strings
  and the reset timer.
- One-shot input: `features/cli_prompt_input.feature`
  (`external/cli/bdd_prompt_input_test.go`) runs `cli.Run` in the test process
  with a pipe or a file as its stdin against a scripted model that records
  every request, and checks the prompt byte for byte, the stdin attachment and
  the transcript label; `external/cli/prompt_input_test.go` covers the flag
  rules, the stdin kinds, the decoding and the limit, and asserts that refused
  input never reaches the model. `examples/cli/cli_e2e_print_input.py` does
  the same with the built binary and a real shell: pipes, files, a 200 KiB
  prompt, a `while read` loop, and a bare `-p` on a pty.
- Real pty, no model: `examples/cli/cli_e2e_startup.py` opens the built
  binary in a pty (pexpect + pyte), waits for the first frame, types into the
  editor, clears it with ctrl+c and exits with the second one, then checks the
  resume hint and the exit status; a second case configures a stdio MCP
  server that never answers (`sleep 600`) and checks that the first frame
  still comes within seconds, with `MCP 0/1` in the footer, and that the
  console still leaves through double ctrl+c; a third one adds 300 installed
  skills and a source in `marketplaces.json` that accepts connections and
  never answers (issue #319), and checks that the first frame comes within two
  seconds, that a typed key is echoed and that the source was never
  contacted. Those two are the startup bounds CI enforces. The performance of the startup itself is
  measured, not gated: `make bench-cli-startup` times the first frame and a
  typed probe's echo across skill sets in the same pty, and
  `make bench-cli-startup-real` does it on a private copy of the operator's
  `~/.coddy`, MCP servers included, reporting when every server settled and
  which failed (`docs/plans/console-mcp-startup.md` keeps the numbers a
  change cited). CI runs it in the **`Surface end-to-end tests`** job on Linux and on `macos-latest` (job `test-macos`, which also runs the platform packages and
  the console suite on macOS), because the Go suite never opens a pty and the
  console's terminal path is exactly what differs between hosts.
- MCP servers of every kind on a real pty: `examples/cli/cli_e2e_mcp_servers.py`
  configures a native program (compiled from Go by the script and run by its
  path), an npm package started through the real `npx -y` from a local
  folder (no registry is asked), a remote server over streamable HTTP and one
  over SSE, and serves a scripted model that calls the tool of each in turn.
  It checks the first frame, the four tokens in the answer, what the model
  received from each server, and the four servers listed as connected in
  `/mcp`. It needs `go` and `npx` on `PATH`; CI runs it in the **`Surface end-to-end tests`** job on Linux. `features/cli_tui.feature` holds the same story in
  the Go suite for a program, streamable HTTP and SSE, and
  `features/mcp_tool_calls.feature` runs every kind, `npx` included, through
  a real ReAct turn of the HTTP surface.
- Message queue on a real pty, no model: `examples/cli/cli_e2e_queue.py`
  serves a scripted model whose first answer waits for the script, and checks
  the first-use question and the saved `agent.queue_mode`, Tab queueing the
  other mode, `/queue drop` putting a message back into the input, and, once
  the answer is released, the steer message read in the turn and the deferred
  one answered after it, shown between the two answers. CI runs it in the **`Surface end-to-end tests`** job on Linux.
- Live e2e: `./examples/test_cli.sh` drives the real binary in a pty
  (pexpect + pyte, Linux-only) against `neuraldeep/qwen3.8-27b` by default —
  see `examples/README.md`.

Stop/queue regression checklist for the interactive `--remote` console:

- Open a session whose turn another client started: Enter queues the text
  instead of attempting a second prompt; Escape sends cancellation.
- Reconnect while follow-ups are waiting: the queue read restores them
  without another mutation, and older HTTP/SSE versions do not replace newer ones.
- Observe an external turn starting or ending: its activity does not complete
  the console's own prompt request or attach a foreign transcript reader.
- Confirm that one-shot `-p` calls and permission/question modals retain their
  existing ownership and handling.

## Known v1 divergences from pi

Undo/yank-pop and jump-mode in the editor, kitty keyboard protocol
negotiation, inline images, pi's `!` bash mode (the half that feeds command
output back to the model: `!!` ships as described under **Local shell**, while
`!` needs a model-visible transcript record and stays deferred), pi's
`/settings` surface, and the session picker's scope/sort/rename controls. Theme switching rebuilds chrome; already-rendered transcript rows
keep their colors until the next session.

## Attribution

The TUI rendering model and visual design are ported from
[`pi-mono`](https://github.com/badlogic/pi-mono) `packages/tui` and
`packages/coding-agent` interactive mode (MIT License, Copyright (c) 2025
Mario Zechner), commit `b1efcf7d7`. The Go implementation in
`external/cli/tui` is an independent rewrite of the documented behavior.

## Service tier

![Service tier](../assets/service-tier/service-tier-console.png)

Use `/service-tier` to open the service tier menu for a supported model.
The footer shows the selected mode beside the model and reasoning level.
Use the arrow keys and Enter to select an option. An unset session shows Standard selected, with no separate Auto item.
You can also enter `/service-tier default` to explicitly select Standard or `/service-tier priority` for Fast.
`/service-tier reset` clears the selection, so Standard remains shown while the provider chooses.
The same control works through `--remote`.
A change during a turn applies to the next turn.

The console stores the last choice in `console-state.json` as `last_service_tier`.
A new session uses that choice only when its model offers it.
Opening an existing session restores that session's selection.
The console does not add a global YAML setting.
