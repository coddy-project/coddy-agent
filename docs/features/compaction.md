# Context compaction

A model reads a bounded context window, and a working session outgrows it: every exchange, every tool result and every file page stays in the transcript. Compaction keeps long sessions inside the window without losing the record. Older history is folded into a generated summary that the model reads in place of the original rows, the most recent turns stay verbatim, and a second, cheaper mechanism collapses the file pages and search results the model has moved past. Both are projections built when a request goes to the model: the transcript on disk keeps every original message and every full result.

![How one compaction runs: what starts it, the steps of CompactSession, where the cut goes, what the summarizer reads, the summarizer chain and its passes, and what follows](../assets/diagrams/compaction-flow.png)
*Every local compaction trigger ends in `CompactSession`: it cuts at a boundary, lets the `PreCompact` hooks veto, asks the session's own model to summarize the conversation it has just read - or folds a flattened head through the chain of summarizers in passes - and inserts one summary row there. The chain of rows and its merge are drawn in [Summaries form a chain](#summaries-form-a-chain).*

## The /compact command

```text
/compact [-m|--model <id>] [-r|--reasoning <level>] [instructions]
```

The built-in `/compact` runs on every prompt surface - the console, ACP editors, the web UI composer and `POST /v1/responses` - the way `/export` and `/plugin` do: it is recognised before the text becomes a message, without a turn of the main model. It is listed in the command catalog (`GET /coddy/commands`, the ACP `available_commands_update`) only while `compaction.enable` is true. Anything after the command is handed to the summariser as additional instructions, so `/compact focus on the file paths and the failing test` steers what the summary keeps. Ask mode does not restrict it: the command is an operator action, outside the read-only boundary.

`--model <id>` (or `--model=<id>`) names the summariser for that one compaction, whatever `compaction.model` says: `/compact --model hub/qwen3-coder keep the file paths`. The id is a `models[].model` in any letter case, the model name without its provider (`qwen3-coder` for `hub/qwen3-coder`, even beside a longer `hub/qwen3-coder-next`), or a part of one id that matches exactly one configured model - `--model qwen` is enough while a single model has `qwen` in its id. The named model goes to the head of the summariser chain and the configured chain stays behind it, so a provider that is down still falls back as described under [A history larger than one summarization request](#a-history-larger-than-one-summarization-request). A name that matches no model, or more than one, compacts nothing and answers with the configured ids. `--reasoning <level>` (or `--reasoning=<level>`) sets the reasoning level the summary is written at: a level the summariser's model offers - the model `--model` names, else `compaction.model`, else the session's - or `default` for the model's own. Fallback models of the chain that do not offer the level run at their own. `-m` and `-r` are the short spellings: `/compact -m qwen -r high keep the file paths`. Options come first: the first word that is not an option starts the instructions, which may then mention `--model` freely; only `--` words, `-m` and `-r` are options, so instructions written as a list (`- keep the paths`) stay instructions. In the web UI the composer completes the options and their values - the models, and the levels of the model `--model` names - see [the web UI page](../surfaces/web-ui.md#composer-command-options).

A manual compaction is forced. It folds whatever exists: when the configured number of kept turns leaves nothing to summarise, it retries with fewer kept turns, down to none, so even a short conversation compacts. The command text is persisted as a user row so the transcript shows it, and the reply is one line:

```text
Context compacted: 14 message(s) summarized, 6 kept verbatim. Summarizer: hub/qwen3-coder.
Nothing was compacted: unknown model "qwn" (configured: openai/gpt-4o, hub/qwen3-coder). Usage: /compact [-m|--model <id>] [-r|--reasoning <level>] [instructions]. ...
Nothing to compact: there is no earlier conversation to summarize yet, or nothing new since the last compaction.
Compaction is disabled in the configuration (compaction.enable: false).
```

Over HTTP the same action is `POST /coddy/sessions/{id}/compact` with an optional body `{"instructions": "...", "model": "...", "reasoning": "..."}` (`model` is the command's `--model`, `reasoning` its `--reasoning`); it answers with the summary, the message counts and the `model` that wrote it, `400` when compaction is disabled, `model` names no single configured model or `reasoning` is a level the summariser does not offer, `409` while a turn holds the session, while it is being deleted and for a read-only child session ([HTTP API](../reference/http-api.md)). It runs as a turn of the session, so `GET /coddy/events` announces its start and end and a browser tab viewing the session reloads what changed.

## Agent-side compaction

`/compact --agent` asks the matching live ACP or Cursor session to compact its own context. It accepts no other options or instructions. The session must explicitly advertise the exact command `compact` in its latest `available_commands_update`; Coddy sends a standalone `/compact` prompt to that same session, not the local history. This is an ACP v1 advertised slash command, not ACP v2 compaction. Ordinary `/compact` remains local and uses a non-ACP summarizer.

When `compaction.enable` and `compaction.auto_enable` permit automatic compaction, Coddy sends that command before the next user question if the same live session's latest valid reading satisfies `100 * used / size >= compaction.threshold_percent`, with `size > 0`. For example, 950 used out of 1000 is 95%, the default threshold. A repeat requires a new reading below the threshold before usage reaches it again. Coddy never uses historical `session/load` replay, a new session or a stopped prompt for this trigger. Missing or invalid usage, a revoked command or an uncertain session also skips it; Coddy does not estimate agent usage from the transcript.

`PreCompact` can veto the operation, and `PostCompact` receives the command response. No tools are automatically approved for these maintenance prompts. An agent's response does not guarantee that its context actually shrank.

## Automatic compaction

For local compaction, the agent compares context usage with the session model's window. For a canonical request, Coddy pairs the provider's positive `input_tokens` count (including cached input) with its own positive estimate of that same request at send time. For the same model, Coddy adds any growth over the send-time estimate to the measured count. If the send-time estimate was too high, Coddy adds a 10% margin on that growth, rounded up to a whole token and capped at the original overestimate. If the measured count equals or exceeds the send-time estimate, Coddy adds no margin. If the estimate shrinks, Coddy keeps the measured count until a fresh measurement. If the next response omits `input_tokens`, Coddy keeps the last valid pair. Coddy clears the pair after compaction or a history rewind or undo.

If the model is unknown or has no matching pair, Coddy uses the raw estimate. It includes the system prompt, tool definitions and schemas, rules, skills, MCP, message text, tool arguments, reasoning and images. The `used` field of ACP `usage_update` and the web context ring show projected window usage. The raw estimates by category and billing are unchanged.

At `compaction.threshold_percent` (95 by default), older history is compacted before the next model call: before the first call of a turn, after a permission answer, between rounds as tool results grow the context, and before the first call to a newly selected model whose window may be smaller ([Session settings](session-settings.md#what-happens-when-you-send-one)). Automatic compaction is enabled by default. Set `compaction.auto_enable: false` to disable it while keeping manual compaction. With automatic compaction off, the model can still request compaction through `compact_context` if the tool is available. Any failure - a summariser error, a hook veto - is logged and the turn continues uncompacted.

Changing the default threshold does not change `max_tokens` for existing models. If the provider counts the prompt and the requested answer against one window, leave room for both. For example, with a 200,000-token window and `max_tokens: 40000`, set `compaction.threshold_percent: 80` to keep the previous margin. At 95%, only 10,000 tokens remain for the answer.

For Responses with `lossless_replay: true` and `dynamic_instructions: false`, the trigger estimates the next projected request instead. It counts every item that occupies the window, including cached input, replayed reasoning and runtime updates. If replay does not apply, it counts the canonical fallback instead of both representations. Provider-reported usage remains a separate measurement.

In a fallback chain, Coddy checks each attempted model against its own context window before sending the request. A Chat Completions attempt uses the canonical projection above, with the raw estimate if there is no pair for the attempted model. An append-only Responses attempt uses its own projected input. If the threshold triggers a fold, Coddy rebuilds the request and resumes at that model without trying the earlier models again. The same step does not trigger a second threshold fold. This applies to lists such as `memory.fallback_models`, not to the choice of summarizer in `compaction.fallback_models`.

### The context window

The compaction trigger, `usage_update` in the console, and `GET /v1/models` for the web context ring use the same order to choose a context window:

1. the model entry's `max_context_tokens`;
2. the window the provider's model listing reports for the model: `limit.context` (the NeuralDeep hub), `context_length` (OpenRouter), `max_model_len` (vLLM), `max_context_length` (LM Studio), `max_input_tokens` (Anthropic), `max_context_tokens` (another Coddy's `GET /v1/models`) or `context_window` (the Codex catalog, where it is the window Codex itself works with, 272000 for every model it serves today; the larger `max_context_window` next to it is only the ceiling Codex lets its own `model_context_window` setting raise that to, and Coddy does not read it). The listing is read for `neuraldeep`, `devin`, `codex` and `anthropic` providers and for `openai` providers with an explicit `api_base`, never for api.openai.com, whose listing carries no window. It is read when a turn starts, when the model list is served and when a session switches to the model, with a turn waiting at most three seconds for a listing that has never answered - the step after a switch in the middle of a turn waits the same way before it measures - and it is trusted for an hour; a failed read is retried after five minutes, or at the next read once the row signs in or out from Settings;
3. 128000.

Set `max_context_tokens` when the provider reports no window, or a larger one than the deployment actually serves (a local server started with a smaller context).

### Few long turns

Automatic compaction keeps `keep_recent_turns` user turns verbatim when the window holds more than that. When it does not - a session of a few long agent turns, where the context outgrows the window without many prompts - it keeps fewer, down to the prompt being answered, which it never folds.

With only that prompt in the window there is no earlier turn to fold, and a turn that is one prompt followed by dozens of tool steps - many of them parallel `glob`, `grep` or `read` calls returning kilobytes each - can outgrow a small window on its own. At the threshold the trigger then folds the **earlier steps of that turn**. A step is one assistant message with the tool results that follow it, so ten parallel calls are one step and a batch is never cut between its call and its results. The steps before the cut go to the same summariser as any other compaction - the same chain of models, the same passes for a history larger than one request, the same `PreCompact` and `PostCompact` hooks, which see the trigger `auto` - and the latest steps stay verbatim.

The prompt being answered cannot go into the summary: a model that is not told what it was asked answers nothing. The summary row that replaces the steps therefore begins with the prompt, word for word, then a line saying what the text above it is, then the summary:

```text
<the prompt, verbatim>

The text above is the message this turn started with, verbatim. Coddy compacted the conversation before this point, including the earlier steps of the work on it. Summary of the compacted part:

<the summary>
```

The line does not say who wrote that message, because not every turn opens with a prompt you typed: the [session supervisor](session-supervisor.md) starts its goal turns with an instruction of its own, and a finished background task wakes a turn with a notice. Each of them says what it is in its first words, so the line can stay the same for all three.

The row follows the summary rows of earlier compactions, when there are any, and opens what the model reads of the turn, so every later request carries the prompt. A prompt that is itself a pasted log is cut in the middle to a tenth of the window (300 tokens at least), with a marker that says how many characters went; the transcript keeps the whole text, and the pictures attached to the prompt stay on the original message and are not copied onto the row. When the turn is folded again, a new row is added after the first and summarises only the steps since it; the prompt stays at the start of the first row, so the window holds one copy of it. A turn folded so many times that its rows outgrow their share of the window has them merged, and the merged row begins with the prompt in their place ([Summaries form a chain](#summaries-form-a-chain)).

A message you queue while the turn is running is a follow-up to that turn, not a turn of its own, and Coddy marks it so in the transcript (`follow_up` in `messages.json`); a follow-up that a [Stop hook](hooks.md#events) submitted counts as one too. The mark is what tells the prompt being answered from the follow-ups after it, even one that repeats the prompt word for word, and it survives a restart of Coddy. The text at the start of the row is therefore always the message the turn opened with. A follow-up that falls into the folded steps is summarised with them, and one among the latest steps stays where it is, as an ordinary message. The turn's steps are counted from the prompt, and automatic compaction never cuts at a follow-up, so it cannot fold the prompt into a plain summary. A transcript written before the mark existed has none, and its last user message counts as the prompt.

How many steps stay is decided by a budget, with a cap of four steps. The fold aims the next request at half of the share of the window that triggers compaction - 40% of the window at `threshold_percent: 80` - less what every request carries besides the conversation (the system prompt, the tool definitions, the rules), less the summary rows already in the window ([Summaries form a chain](#summaries-form-a-chain)) and less the prompt at the start of the row. The latest steps that fit stay, up to the cap, and the latest step always stays. Without such an aim, a fold that kept four large steps would leave the request over the threshold and fold again at the very next step. The summary itself is not in the budget: the half that the aim leaves free pays for it. A turn with one step has nothing earlier to fold, and the turn logs that once and continues. The fold and the recovery below have no switch of their own: they are part of automatic compaction, and `compaction.auto_enable: false` turns them off with it.

A fold can leave the request over the threshold when what every request carries besides the conversation (the system prompt, the tool definitions, the rules) or the latest step is too large for the window, and the next step would then fold again: a summariser call and a summary of a summary per step. After each automatic fold Coddy therefore estimates the next request, and when it is still at or above the threshold, the turn makes no more automatic folds; the log says so once, with the numbers. The rest of the turn is left to the recovery from a refused request below. The trigger measures the context by the provider's own count of the last request, so this estimate, and the aim of the fold above, are scaled the same way: by how many tokens the provider counted for each one Coddy estimated for that request. A provider that counts denser than the estimate would otherwise see a fold keep steps that land over the real threshold. The remedy for a turn that stops folding is a larger window, a higher `threshold_percent`, or fewer tools and rules.

#### When the provider refuses a request

The threshold is measured against the window Coddy knows. A server can serve less than that window (a local server started with a smaller context), count denser than Coddy's estimate, or receive one step that does not fit the room left. When the provider refuses a request because it does not fit the model's window, the turn does not end there: Coddy compacts the turn and asks the same step again, once.

- It recognises the refusal by the `context_length_exceeded` code, in an answer of any status, and by the wording of OpenAI-compatible servers, Anthropic, llama.cpp, vLLM and Gemini, the wording only in a 400, 404, 413 or 422 answer, or in an error that carries no status at all (a frame inside a stream, a Codex failure event): a rate limit (429) or an outage (5xx) that mentions tokens is not one, and "too many tokens" counts only where a status says the request was refused. A body the OpenAI client drops from its error - vLLM's flat `{"object":"error",...}`, plain text, Codex's `{"detail": ...}` - is read from the response.
- A request that already streamed something to the client is never asked again, whatever it was refused for.
- The fold aims under the limit the refusal revealed, in Coddy's own units: the window, lowered to the limit the provider names, scaled by how much more the provider counted than Coddy estimated, and never above the estimate of the refused request. The aim is the same half of the threshold share of that limit. The floor is no step at all, not one: the request is already over the limit, so even the latest step goes if nothing else fits. The one exception is an answer the output limit cut off that the model is being asked to go on from: its parts and the empty steps after them stay verbatim, because the model goes on from the last word of the text and the answer the turn hands over joins the parts. When the turn holds nothing but that answer, nothing is folded and the refusal ends the turn.
- When the window holds earlier turns and the turn in progress, from its prompt on, fits what is left, Coddy folds the earlier turns the way a regular compaction does, and the prompt stays an ordinary message. Otherwise it folds inside the turn, as above.
- [Result eviction](#result-eviction) starts at once for the rest of that turn, whatever `start_percent` says: the gate protects the provider's prompt cache, and a provider that refused the request has no use for the cache of something it will not read. The next turn starts with the gate back.
- The retry is once per step. A call that succeeds renews it, so two different steps can each be recovered, and the same step refused again ends the turn. The session log gets a notice that says the request was refused and asked again, and the agent log records the sizes (`estimatedTokens`, `providerTokens`, `providerLimit`, `limitTokens`). A Stop during the compaction ends the turn as a stop; a shutdown or a deadline ends it with the refusal's explanation and `(the compaction after the refusal was interrupted: ...)`.

When there is nothing to fold, a hook vetoes the compaction, the summariser fails, the smaller request is refused too, or `compaction.auto_enable` is false, the turn ends with an error that says so, in place of the provider's bare answer:

```text
context window exceeded: the provider refused the request because it does not fit the model's context window (Coddy estimated about 38000 tokens; the window is 49152 tokens; the provider counted 51402 tokens against a limit of 49152); run /compact, start a new session or split the task into smaller steps: provider "local" (http://127.0.0.1:8080/v1): openai stream: ...
```

The message gives Coddy's own estimate of the request and the window it measures against, adds the sizes the provider reported when its answer holds them, and ends with the provider's answer unchanged. After a compaction that did not help, it also says `Coddy compacted this turn and asked again, but the provider refused the smaller request too`. When the provider's limit is below the window Coddy works with, or the window was never set and defaults to 128000, it also tells you to set `models[].max_context_tokens` to the window the server really serves, so that the next compaction starts earlier. The provider's status stays on the error, so the HTTP API answers a client with the same 400 or 404 as before. `/compact` folds the history, the prompt that was being answered included. [Result eviction](#result-eviction) takes the oldest directory listings and web results out of a request once the context reaches `start_percent`, so a long run of `glob` and `print_tree` calls fits a small window for longer (issue #490).

## The model can ask for it

The threshold is a guess made before a call; the model is the one that knows what it just read. A build log it pasted, a file it no longer needs, a search that returned far more than expected - the model sees the context fill and can fold the history itself with the `compact_context` tool, instead of waiting for the trigger or for the operator to type `/compact`:

```json
{"instructions": "keep the file paths and the failing test", "model": "hub/qwen3-coder"}
```

`instructions` is optional and steers the summary exactly as the text after `/compact` does. `model` is optional too and is the command's `--model`: the tool's description lists the configured models, so "compact the context with qwen" in a prompt becomes a call that names that model, and a name that matches nothing comes back as the tool's error with the configured ids, for the model to correct. The assistant message carrying the call itself is never folded, so its result always answers a call the provider can see, even when the model compacts in the first turn of a session. The call behaves like a manual compaction - it folds whatever exists - and the tool answers with the same line the command does, so the model reads back what it did and continues on the shortened history: the loop rebuilds the request from the folded transcript before its next call. When the fold takes the prompt being answered with it - in the first turn of a session, with nothing else to fold - the prompt goes into the summary like everything else: the tool is the model's own choice, and what keeps a long turn's prompt verbatim is the automatic fold inside the turn. The tool is offered in agent and plan mode, and hidden entirely when `compaction.enable` is false. Ask mode does not get it, because every tool offered there is read-only; the operator's `/compact` and the automatic trigger still work in that mode.

## A history larger than one summarization request

Before any of it, the head is deduplicated: a line the conversation already carried verbatim is dropped, keeping the first copy where it stands, and each entry says how many repeats went. A session fills its window by repeating itself - the same build log pasted after every attempt, the same file read a dozen times - and the summariser learns nothing from the second copy while paying for it in full (issue #273). Short lines are left alone: a closing brace and a bare number are structure, and dropping them would mangle the code the summary has to read.

Folding used to be one call: the whole head of the conversation in a single request to the summariser. That holds while the session is near the window it is measured against, and stops holding exactly when compaction matters most. A session that ran far past its window - a model that kept reading large files, an automatic trigger that never fired because the window was unknown - arrives at `/compact` with a history several times the summariser's own window, and the provider refuses the request:

```text
compaction LLM call: 400 Bad Request: this model's maximum context length is exceeded
```

That left the session stuck: too large to send, and the only thing that could shrink it was the call that would not go out.

A summariser that refuses is not the end of it either. `compaction.fallback_models` lists the models tried, in order, when the one before them fails, and the session's own model is always in the chain, once: last, unless `compaction.model` or the list already gives it an earlier place - so a `compaction.model` pointing at a deployment that is down, overloaded or gone no longer leaves a full session with no way out (issue #247).

Such a history is now folded in passes. Each pass carries the summary of everything folded so far plus the next run of transcript, both sized against the summariser's own context window (`compaction.model`'s, when it names another model), and answers with one summary covering both. The last pass's answer is what goes into the transcript, so a compaction that took seven calls leaves the session looking exactly like one that took a single call. A pass the provider refuses as too large is retried with half of its transcript, at most three times per summariser. A single entry too large even on its own is sent with its middle elided, head and tail kept - the fold makes progress rather than stopping on the one message it exists to fold away. A 400 or a 413 that no phrase recognises is cut once before the pass moves on, because a server worded in a way Coddy has not seen must not leave a full session with no way out. Any other refusal - a rejected key, an outage, a limit - is not about size and fails the same way at half the size, so the pass goes to the next summariser of the chain at once. Passes are sized with the estimate the automatic trigger uses (three ASCII characters to a token, one token for every other character), and each retry is logged at warn level as `compaction pass refused as too large` (`compaction pass refused with a status that can mean too large` for the single cut of an unrecognised refusal) with the tokens the fold estimated and the tokens the provider reported, which tells a window set too high from an estimate that fell short. `POST /coddy/sessions/{id}/compact` reports the passes as `steps`.

## What the session shows while it runs

Every local compaction, whichever way it started, draws the row a tool call draws: announced as `compact_context` when it begins, updated with the pass it is on while a multi-pass fold runs (`compacting context: pass 3 of 7`), and closed with what it folded. Before this the session simply went quiet for as long as the summariser took, which a fold of several calls over a large history makes hard to sit through.

Before a merge, the same ACP row shows `merging earlier summaries`, with the pass number for a multi-pass merge. The `compaction summary merge` log entry records how many rows Coddy selected, the estimated chain size before and after, the target for the summary text, elapsed time and provider calls. The count excludes retries inside the provider client. This entry contains no conversation text, summaries or instructions.

![The compact_context row while a compaction runs](../assets/compaction/compact-row-running-dark-1280.png)
*`/compact` sent from the composer: the row says the context is being compacted while the summarizer writes, under the turns it is about to fold. Captured from the running UI.*

The row a compaction draws for itself is live: it reaches whoever is watching the session - the composer that sent `/compact`, a second browser tab, a console on `--remote` - and what stays in the transcript afterwards is the compaction summary row. A compaction the model asked for is different, because there the row already exists: the `compact_context` call reuses it, so the passes appear under the call that ordered them, and it stays in the transcript like any other tool call.

## What is kept and what is summarised

The boundary is the `keep_recent_turns`-th most recent user message (2 by default). Everything from that message on - the user turns, the replies and the tool activity after each - stays verbatim. Everything before it goes to the summariser - as the turn's own messages on the cached path below, or as a flattened transcript with tool calls rendered as labelled lines - and is replaced in the model's view by one summary row inserted at the boundary. A summary written earlier is not summarised again ([Summaries form a chain](#summaries-form-a-chain)). `keep_recent_turns: 0` summarises the whole window. When the window holds only the turn being answered, the boundary is a step of that turn instead, as [Few long turns](#few-long-turns) describes. The automatic boundary is always a user turn that began before the prompt being answered: a message you queued during the turn is part of it, and compaction does not cut there.

The summary is requested from `compaction.model` when set, otherwise from the session's model. The request asks, in order, for the user's goals and constraints, the decisions taken and the approaches rejected, the state of the work, the exact paths, names, commands and values that matter, and the open questions and next steps. The result-eviction projection below is applied to the history first, so a page, search or listing the model had already moved past is not summarised in full.

The project rules a tool result or a message carried are not summarised: a rule the summary folds away comes back with the next tool call or mention that touches a matching path, and one the kept tail still carries comes again only if its file has changed. A row written inside a turn repeats the prompt as it was sent, so a rule that a mention attached to the prompt counts as delivered and is not attached a second time; when the cap on the prompt cut such a rule through, the next match attaches it whole. A compaction is also the moment the standing rules are read again - the `AGENTS.md` and `DESIGN.md` pairs, the rules that always apply and the files of `instructions.files` - so an edit made to them during the session reaches the next system prompt ([Rules and the prompt cache](rules.md#rules-and-the-prompt-cache)).

### The summariser reads the conversation, not a copy of it

When the summariser is the session's own model, which is the default, Coddy builds the request from the turn's conversation up to the compaction boundary, with the turn's system message, tool definitions and provider parameters. It appends the summary brief as a request-only message, so the brief never reaches the transcript. The provider can reuse the matching prefix if it is still cached. If the raw estimate of a canonical summary request does not fit, Coddy also checks whether the estimated prefix is no larger than the measured request's send-time estimate and whether the full measured input plus the summary brief and reserved output fit in the window.

If the last request's full measured input leaves too little room for the summary, Coddy can use the preceding measurement for the same model in the session, if available, to check a shorter prefix. It adds any positive growth over the earlier local estimate, with the usual margin, to that measured input. It still reserves room for the summary brief and reply. This only checks whether the cached summary request fits; it does not change the compaction threshold or context accounting.

For append-only Responses, Coddy checks the authenticated scope, request options and ordered prefix before sending a cached fold. If it cannot prove the match, it uses the flattened fold. The next main request carries a fresh runtime checkpoint if the fold broke the replay chain. Prompt suggestions also require a matching prefix and are skipped if it cannot be reproduced.

For Codex, the cached-prefix request keeps the turn's `session_id` when the route, credential file, ChatGPT workspace and identified user stay the same, even if the provider is rebuilt. If the token does not identify a user or the ChatGPT workspace in the token does not match the workspace recorded for the account, the ID is not shared across provider instances. The derived ID has the shape of a UUIDv4. A flattened-transcript request uses a separate ID. An `openai` row with `use_api: true` behaves the same way: a cached-prefix summary keeps the turn's `prompt_cache_key`, while a flattened-transcript summary omits it.

In a thirty-turn `BenchmarkCompactionCacheSplit` run, reusing the prefix for summaries and batching eviction cut fresh input from 841k to 425k tokens compared with flattening every summary request and evicting results one at a time. With cached input priced at one tenth of fresh input, the benchmark estimated a drop from 962k to 596k fresh-token equivalents. This is a modeled cost, not a provider price or a live cache measurement.

The flattened request is still what a fold sends in every other case, with the passes, the retries and the chain of fallback models that [A history larger than one summarization request](#a-history-larger-than-one-summarization-request) describes:

- `compaction.model`, or `/compact --model`, names another model;
- `/compact --reasoning` asks for a level the turn did not run at: the level is written by the chain's own provider, and it is also something a provider keys its cache on;
- the session has not sent a request in this process, for example when `/compact` runs immediately after a restart;
- the head of the compaction window does not match the head of the turn's request, for example when the picture budget or tool-call pairing changes which messages can be sent together;
- the request no longer fits the window, which a model switched mid-session can cause;
- the model answers with a tool call instead of a summary, or with nothing.

Each of them chooses the fallback request rather than failing the compaction, as does a cached request the provider refuses; when a summariser answers, the summary row goes in at the same boundary. The agent log says which request a fold made, `compaction summarized the conversation the turn had sent` or `compaction summarized a flattened transcript`. The merge of the chain is asked for the same way, unless it has to take a turn's prompt off the row it absorbs, and it matters most there: the rows a merge retells are the longest ones in the window.

Nothing is deduplicated on the cached path. The flattened path can drop repeated lines to fit the summariser's window.

### Summaries form a chain

A compaction folds only what came after the last summary row and adds its row after it; the rows written before stay exactly as they were. The model reads them all after the system prompt ([System prompt structure](../contributing/react-agent.md#system-prompt-structure)), oldest first, then the turns kept verbatim. The summariser reads them too: on the cached path they are simply the first messages of the request, where the model already reads them, and the instruction tells it to continue them rather than repeat them. A flattened request rebuilds them as a section of its own ahead of the transcript, and their size then comes off what one summarization request may carry: they take at most half of it, and when they do not fit, the oldest of them are left out of that request. The chain itself stays as it is either way.

![The compaction summary chain: the transcript on disk, what the model reads, how the next block is written and how the earliest blocks are merged](../assets/diagrams/compaction-chain.png)
*An ordinary compaction adds one block. Only a successful merge replaces the older blocks in the model's window. Every row stays on disk.*

Retelling the previous summary at every compaction, as Coddy did before, wore away the details of the earliest turns, one retelling after another, and changed the opening of every request, so the provider's prompt cache was lost from the first message on. With the chain, the requests between two compactions open with the same bytes up to the end of the last summary row, and a compaction only adds after it.

When summaries take more than 33% of the session model's window, Coddy tries to reduce the chain to half that share. A successful merge changes the start of the next request, so leaving room below the threshold helps preserve the cache across subsequent compactions. Coddy selects at least two of the oldest summaries and estimates that their replacement will be as long as the longest one. If that still leaves the chain above the target, it takes more rows, always leaving the newest block untouched. If a selected row carries the prompt of the current turn, Coddy puts it verbatim at the start of the merged row. The window keeps one copy.

For a 258,400-token window the target is 42,636 tokens for the whole chain. If untouched blocks take 11,102 tokens and the heading takes 24, that leaves 31,510 for the text. Coddy also subtracts the space for any prompt it must carry forward. The model gets this target in Coddy's estimated tokens and a request not to exceed the longest summary. If no room remains, Coddy asks for the shortest summary that still lets the session continue. Only the last, request-only instruction changes on the cached path. The flattened request gives the same guidance. The provider's output limit stays unchanged.

Coddy inserts the merged row right after the last row it replaces only if the estimated chain size falls. The chain can still exceed the target. If the merge saves nothing, is cancelled or hits the output limit even on an intermediate pass, the window keeps the old summaries and the new block. The compaction itself is complete and its outcome explains why the rows stayed separate. Coddy does not repeat the merge to meet the target or recover a truncated answer. With no new conversation, `/compact` does not retell the chain.

A session compacted before the chain existed has one summary row at the start of its window, and it is read as the first row of a chain: the next compaction adds after it.

## The summary row and the context estimate

The summary row is a user-role message flagged `compaction_summary` that starts with `The earlier conversation was compacted. Summary of the compacted part:`. Every row a compaction writes is flagged `compaction_block` as well (a merged row is not), and one with a row before it starts with `The conversation after the summary above was compacted as well. Summary of the compacted part:`. The model's window is the chain - every summary row back to the latest one without `compaction_block` (a merged row, or one written before the chain existed), or back to the first one when they all carry it - then the messages after the last row; the messages the rows cover stay in `messages.json` for the transcript only. A fold inside a turn writes a row that begins with the prompt instead, followed by the line `The text above is the message this turn started with, verbatim. Coddy compacted the conversation before this point, including the earlier steps of the work on it. Summary of the compacted part:` ([Few long turns](#few-long-turns)). The row is flagged the same way. When the last row of the chain is followed by an assistant message, it stands for the turn whose prompt it carries, so the next prompt folds the steps after it as an earlier turn. Everything that reads a row finds the same boundary in it: the first occurrence of that line splits the opening message from the summary. The [session supervisor](session-supervisor.md) labels the part in front of it `[the message this turn started with]` and reads the part after it as the worker's claims, each clipped on its own, so a long prompt cannot push the summary out of its evidence digest, nor a long summary the prompt. A prompt that itself quotes the preamble line is the one input the boundary can misread. `PreCompact` hooks run before either trigger and may veto it, `PostCompact` hooks receive the summary ([Hooks](hooks.md#events)). They run only for a compaction that has something to fold: a step over the threshold with nothing earlier to fold no longer wakes them.

After a compaction the context estimate is recomputed and published as a `usage_update` with `used` and `size`, which is what the composer's context ring and the console footer's context percentage show; `GET /coddy/sessions/{id}/stats` returns the same breakdown by category. Every client of a shared session reads the smaller number: the tab that sent the turn from its own stream, another tab watching the turn from `GET /coddy/sessions/{id}/composer-stream` (the same frames), and a tab that only views the session from the stats it reloads when `turn_ended` arrives. A compaction folds the turns before the kept tail, so the numbers fall when the bulk of the context sits in older turns; a large last message stays verbatim until newer turns push it past `keep_recent_turns`.

The foot of the Context popover, under its list, says when compaction starts by itself: the configured threshold and what it comes to in tokens, such as **Auto-compact at 80% · 104.8k** (an explicitly configured `threshold_percent`), or **Auto-compact is off** with `auto_enable: false`. **Compact now** beside it starts the same `POST /coddy/sessions/{id}/compact` action as `/compact`, shows progress and refreshes the transcript and context indicator when it finishes.

![Context popover with the manual compaction action and configured threshold](../assets/compaction/context-popover-threshold-dark-1280.png)
*Context popover rendered from the running web UI at 1280px.*

The web UI also updates the session's context window from `usage_update.size` on either stream. If a provider listing arrives after `/v1/models` returned the 128000 fallback, the ring adopts the reported window without a reload. Stats refreshes preserve that live window; selecting a different model or saving the configuration uses the model listing until a fresh usage update arrives. A window received for one session never changes another session's ring.

![Context using the fallback window](../assets/compaction/context-window-before-dark-1280.png)
*Before the provider answers: the same 120000 tokens fill 93.8% of the fallback window. Captured from the running UI with a stand-in provider.*

![Context using the late provider window](../assets/compaction/context-window-after-dark-1280.png)
*After the stream reports a 262144-token window: 45.8%, without reloading. Narrow layout: [before](../assets/compaction/context-window-before-dark-390.png) and [after](../assets/compaction/context-window-after-dark-390.png).*

## What the transcript shows

In the web UI the summary is a foldout row labelled **context compacted**, styled like the thinking disclosure, whose body renders the summary - what is now in the model's context. The body starts after the preamble, so a row written inside a turn does not repeat its prompt there: the prompt stays the user row at the top of the turn. The row sits at the boundary, above the turns kept verbatim, not at the end of the chat; after a forced compaction of a short session it is the last row. The `/compact` command and its one-line reply are ordinary user and assistant rows. `GET /coddy/sessions/{id}/messages` returns every original row, the summary carrying `compaction_summary: true` (and `compaction_block: true` when it continues the chain), and an export writes it as a `compaction_summary` entry ([Session export](session-export.md)). An ACP client, and with it the console, sees a plain row on replay as a user message beginning with `The earlier conversation was compacted.`, and a row that continues the chain as one beginning with `The conversation after the summary above was compacted as well.`. A row written inside a turn is replayed from its preamble on, as a user message beginning with `The text above is the message this turn started with`, because the prompt in front of it was already replayed at its own place and a client would show it twice.

## Result eviction

Paging a large file, running a wide search or listing a dozen folders would otherwise pin every result in the context for the rest of the session. Result eviction collapses the results the model has moved past to short placeholders when the request is built, so the tool call and its result stay paired for the provider while the bulk is gone. Two groups have independent windows: `read` and `grep`; and the listing tools `glob`, `print_tree`, `websearch` and `webfetch`:

```text
[evicted: internal/agent/react.go lines 1-200, not marked as useful; re-read if this range is needed again]
[evicted: grep "maybeAutoCompact" in internal/agent, not marked as useful; re-run the search if needed]
[evicted: internal/agent/react.go was modified after this read; re-read for current contents]
[evicted: glob "**/*.go" in internal/agent (312 lines); re-run if needed]
[evicted: print_tree of internal/session (87 lines); re-run if needed]
[evicted: websearch "godog parallel scenarios" (24 lines); re-run if needed]
[evicted: webfetch https://example.com/docs (140 lines); re-fetch if needed]
[evicted: glob "**/*.go" in internal/agent is stale after internal/agent/new.go was modified; re-run if needed]
```

Results leave the working window a batch of four at a time rather than one per step. Replacing a result in the middle of the history breaks prefix reuse from the changed message onward. In one session with long file reads, a single replacement required reprocessing about 32000 tokens, while the step itself added 90. Between batch boundaries, age eviction alone does not rewrite the replayed prefix. Under the ordinary batching rule, age-based eviction can keep up to three extra results beyond `keep_recent`. Listing steps also leave in batches. With `keep_recent: 0`, eligible unpinned reads and searches collapse without waiting for a batch.

Coddy can defer the first batch of age-based `read` and `grep` eviction to preserve the prefix for the summary request. This applies only when neither `keep_recent` nor `start_percent` is set and automatic compaction is enabled and uses the session's own model. This applies to canonical requests, not append-only Responses, and requires a known, explicitly configured `max_context_tokens`. The deferral does not apply when the request can fall back to another model. Coddy's local estimate for the last request to that same model must already have reached the compaction threshold, while the provider's measured input for that request is at least 50% of the window and below the compaction threshold.

With the default `keep_recent` of 2, the deferral keeps up to nine eligible results instead of five. When the tenth arrives, the ordinary rule evicts both batches at once. If Coddy has already sent a request with age-based eviction, a later measurement does not restore the evicted results. The deferral leaves staleness after file changes, pins, listings, explicit settings and forced eviction after context overflow unchanged. Keeping more results in the prefix can increase billable cache reads, so the deferral does not guarantee savings.

A `read` or `grep` result survives when it is inside the working window - the `keep_recent` most recent candidates (2 by default, so a read and a grep can be compared, plus any results retained by batching) - or when the model marked it useful: `keep: true` on the `read` or `grep` call itself, or a later `keep_result` call naming the page (`path`, optionally `offset` and `limit`) or the search (`pattern`, optionally `path`). For a page or search, `keep_result` reads nothing; the call recorded in the history is the pin. When a built-in filesystem tool records a completed mutation, eligible earlier reads and searches covering the actual targets become stale, even if pinned. Coddy records resolved read paths and grep roots when the tools run, so a later write through a different path can still invalidate a result. Writes through a symlink can also invalidate observations of its resolved target. Moving or removing a symlink affects the link, not its target. If a cross-device move copies the source to the destination but cannot remove the source, only the destination is recorded as changed. Denied calls, hook-supplied results and synthetic replies are not proof of a mutation. Detection is best effort: external writes, partial failures and alias targets outside the recorded grep roots may go unnoticed. Results at or below `min_result_bytes` (2000) are never candidates. The descriptions of `read`, `grep` and `keep_result` tell the model that an unmarked result collapses to a placeholder and goes stale after a write, and how to pin one; the prompt of each mode says the same and adds that a collapsed result comes back by repeating the call. `keep_result` is offered in every mode, ask mode included. The listing tool descriptions do not mention eviction. The placeholder itself names the call to repeat.

A listing is cheap to ask for again, so it has no marks, and its window counts steps. A step is one assistant message with the results of every call it made: ten parallel `glob` and `print_tree` calls are one step. The results of the three most recent steps that hold a listing stay whole, and up to three more while the next batch fills; those of older steps collapse to a placeholder that repeats the pattern, query or URL and says how many lines the result had. The latest step that holds a listing always keeps its results, so a listing the model has just asked for reaches it instead of being collapsed in the next request and asked for again. The two windows are independent: a listing takes no place in the `keep_recent` window of reads and greps, and a read does not push a listing out of the step window. A `glob` or `print_tree` result also goes stale, and then collapses with a "stale after" placeholder even inside the window, because the list may no longer match the disk. Any successful write below the folder a `glob` or `print_tree` listed, to the folder itself or to a folder around it (a file written, edited, created or removed below it, the folder moved or removed) makes the listing stale. A search or a page describes the web, not the workspace, and no write makes it stale. Results at or below `min_result_bytes` are not candidates here either. Staleness compares paths case-sensitively except on Windows, so on a case-insensitive macOS volume a write spelled with different case does not make an earlier read, grep or listing stale.

**Choosing how models see command output**

Under **Settings > Context compaction > Tool result eviction**, **Preview command output** (`command_preview`) and **Restore command output during compaction** (`restore_on_compaction`) both default to off. These settings apply across models using Coddy's command results, not just to the selected model. Both require `compaction.result_eviction.enable: true` (the default).

![Command output settings](../assets/compaction/command-preview-enabled-dark-1280.png)

*The second switch changes what the summarizer can read, not what the model sees during an ordinary turn.*

The table assumes settings stay the same from the command to the fold. Turning previews off before compaction leaves earlier previews intact and disables automatic restoration.

| `command_preview` | `restore_on_compaction` | Available immediately | Available for the summary |
| --- | --- | --- | --- |
| `false` | `false` | Full retained output | The same output |
| `false` | `true` | Full retained output | Nothing to restore |
| `true` | `false` | Both ends, the rest on demand | Previews and results retrieved with `keep_result` |
| `true` | `true` | Both ends, the rest on demand | Also omitted sections, subject to permissions and space |

Suppose a deployment log contains a rollback ID halfway through. Leave previews off if the model needs that ID to decide what to do now. Otherwise the model must ask for the full result to see it. Some models do this more readily than others. Restoration at compaction cannot help a decision made before the fold.

For long, repetitive logs, enable previews to leave room for other work. Enable restoration as well if details may matter after compaction. This can send previously hidden output, including sensitive data, to the session provider even when the model did not ask for it. A summary can still omit facts.

**What happens on send and at compaction**

![Retained command output, the stable preview on ordinary turns and the optional suffix in the summary request](../assets/diagrams/command-preview.png)

*Restoration changes only the temporary instruction at the end of the summary request. The earlier preview stays in place.*

When `keep_result` is available, Coddy previews new text-only `run_command` results from the first send. The original must be at least 8192 bytes and exceed `min_result_bytes`. The model sees up to 1024 bytes from each end at UTF-8 boundaries and an opaque identifier. Results with images or appended hook feedback stay whole. MCP results are unaffected.

Calling `keep_result` directly with only `{"command_id":"..."}` appends the retained text as a new tool result without rerunning the command. Neither `start_percent`, age nor a settings change alters an earlier preview. The identifier works only in the same session until compaction removes the original from the active history. It cannot recover bytes already lost to output limits.

With both switches on and `keep_result` offered and permitted, Coddy can append omitted text after the existing prefix in a summary request to the session model. It considers the newest commands in the part being folded first, skips output already recovered and includes only sections that fit in full. After reserving room for the answer, Coddy allows at most 32 KiB including escaping. The supplement can be smaller or empty when space is tight. It adds no model calls. Another summarizer model, a standalone fallback request without the prefix and ACP-native compaction do not receive this supplement.

A permission decision hook, `PreToolUse` or `ToolExecute` matching `keep_result` disables automatic restoration. The model can still request the result through a normal `keep_result` call subject to those checks.

A high cache-hit rate does not mean the model remembers hidden facts. Extra text at the end preserves the prefix but needs processing. The cached percentage can fall even if the cached token count stays the same. A larger request can take longer and cost more.

In a synthetic experiment we checked 20 values from messages and four logs. Two logs were recovered with `keep_result` before compaction. After compaction both models returned 20/20 values with full output and 18/20 with previews. Adding the missing sections of the other two logs at fold time brought recall back to 20/20. Cached token counts stayed the same as with previews, with about 7,400 more uncached tokens. This illustrates one run per condition on two models at 74,000-82,000 input tokens, not a guarantee of accuracy or savings.

The listing tool set and its three-step floor are fixed. `result_eviction.enable` enables listing eviction, and `start_percent` gates it by age and staleness.

Eviction is the second projection over the same history: the persisted transcript keeps every result in full, and `GET /coddy/sessions/{id}/tool-calls/{toolCallId}` serves it. It complements `tools.output_limits`, the per-tool line caps that bound a result when it is produced ([config.yaml reference](../reference/config.md#toolsoutput_limits)).

## Configuration

```yaml
compaction:
  enable: true             # master switch: the command and the automatic trigger
  auto_enable: true        # false keeps manual compaction; no threshold trigger, no fold inside a turn, no retry after a refusal
  threshold_percent: 95    # auto-compact at this percent of the model's context window (1..100)
  keep_recent_turns: 2     # user turns kept verbatim; 0 summarises everything
  model: ""                # models[].model for the summariser; empty = the session's model
  instructions: ""         # standing guidance for every summary request
  fallback_models: []      # summarisers tried in order when the one before fails; the session's model is always in the chain
  result_eviction:
    enable: true           # read, grep and listings; required for command previews
    command_preview: false # opt in to previews of eligible run_command output
    restore_on_compaction: false # add omitted output to eligible cached-prefix summaries
    keep_recent: 2         # fewest recent read/grep results kept intact; they leave the window four at a time
    min_result_bytes: 2000 # results at or below this size are never evicted
    start_percent: 50      # wait for this share of the window before age-based eviction
```

| Key | Default | Meaning |
|---|---|---|
| `enable` | `true` | compaction at all: the command, the REST route and the automatic trigger |
| `auto_enable` | `true` | automatic compaction: the threshold trigger, the fold of a long turn's earlier steps and the compaction and retry after a request the provider refused as too large; manual actions remain available when false |
| `threshold_percent` | `95` | the automatic trigger, as a percent of the model's [context window](#the-context-window) for local compaction, or `100 * used / size` from the live agent's `usage_update` with `size > 0` for [agent-side compaction](#agent-side-compaction) |
| `keep_recent_turns` | `2` | user turns (with the activity after each) that stay verbatim |
| `model` | `""` | a `models[].model` for the summariser when the session's model should not summarise its own history |
| `instructions` | `""` | what to preserve on every compaction; up to 1024 Unicode code points |
| `fallback_models` | `[]` | the summarisers tried, in order, when the one before them fails; the session's model is always in the chain, last unless it already has an earlier place in it ([A history larger than one summarization request](#a-history-larger-than-one-summarization-request)) |
| `result_eviction.enable` | `true` | collapse superseded `read`, `grep` and listing results; required for command previews |
| `result_eviction.command_preview` | `false` | show eligible new command output as a stable preview from its first send |
| `result_eviction.restore_on_compaction` | `false` | add omitted preview text within spare input budget on eligible same-model cached-prefix folds |
| `result_eviction.keep_recent` | `2` | the fewest most recent `read` and `grep` results kept as the working window; above zero, ordinary batching keeps up to three more. With both eviction settings omitted, the [first batch can be deferred](#result-eviction) |
| `result_eviction.min_result_bytes` | `2000` | results at or below this size are left alone |
| `result_eviction.start_percent` | `50` | for `read` and `grep`, delays age eviction only if the sending transport has an explicitly configured `max_context_tokens` and cannot fall back to another model; for listings, gates both age and staleness using the ordinary window; `0` removes the threshold |

To ask the summarizer to keep the source of each quote, add a standing instruction to `config.yaml`:

```yaml
compaction:
  instructions: |-
    Keep the speaker and the source message or file path with every quotation.
    Remove duplicate log excerpts. Keep the final error and the command that produced it.
```

The instruction supplements the built-in brief on manual and automatic compaction, on recovery from an oversized request, and when merging older summaries. Directions from `/compact`, `compact_context` or the HTTP request follow the standing instruction and can refine it for that call. An omitted, empty or whitespace-only value leaves the request unchanged.

Each model that writes a summary receives the text, including fallback models. Keep secrets out of it. The `config.yaml` loader expands environment variables before checking the length; write `$$` for a literal `$`. For an exact quote, follow the saved reference back to the original: a merge reads summaries, not the source messages.

![Standing instructions in the Context compaction settings](../assets/compaction/summary-instructions-dark-1280.png)

Replacing a result in the middle of the replayed history breaks prefix reuse
from that point on. The `start_percent` threshold delays age-based eviction of
`read` and `grep` when the transport sending the request has an explicitly
configured `max_context_tokens`. Coddy captures that value when it builds the
transport. With no configured limit, or if the transport can fall back to
another model, age-based eviction runs without waiting for the threshold.
Catalog metadata and the default window do not set this threshold.

Below the threshold, Coddy replaces an eligible read or search with a stale-result
placeholder only when both the observation and a matching built-in filesystem
change have recorded paths. Older results without recorded paths still use the
legacy checks once the age gate opens. For listing tools, the threshold still
uses the ordinary [context window](#the-context-window), including its fallback. See
[The turn context block](../contributing/react-agent.md#the-turn-context-block)
for how Coddy keeps changes to turn context out of the system prompt.

The field table with types and validation is in the [config.yaml reference](../reference/config.md#compaction). The web UI exposes these keys under Settings on the **Context compaction** tab (`#/settings/compaction`). It shows the defaults when the keys are absent from YAML and preserves explicit values.

![Context compaction defaults in Settings](../assets/compaction/compaction-defaults-dark-1280.png)
*Settings with automatic compaction enabled and the default 95% threshold, without explicit YAML keys.*

## Testing

- Executable specs in `features/`: `prompt_cache_compaction.feature` (the summarization request continuing the request the turn last sent, its tools and system message, the chain's rows travelling as the messages they are, the flattened transcript a summarizer on another model gets, and results collapsing in batches; harness `internal/agent/bdd_prompt_cache_compaction_test.go`, part of `make test-cache`), `context_compaction.feature` (the kept turns, the summary in the next request, the smaller context over ACP, a history folded in passes with the row the client watches, a summarization request refused as too large and asked again with less, a turn that ends with an explanation when the provider keeps refusing a request as larger than the window after Coddy compacted the turn and asked again, and the model folding its own history through `compact_context`; harness `internal/agent/bdd_compaction_test.go`), `context_in_turn_compaction.feature` (one long turn of parallel reads that stays inside a small window through several folds, every request carrying the prompt, a follow-up typed during that turn that never takes the prompt's place, a goal turn the supervisor started whose summary rows do not call its instruction the user's request, and a request the provider refuses as too large that is compacted and asked again; harness `internal/agent/bdd_in_turn_compaction_test.go`), `context_compaction_command.feature` (`/compact` over the prompt surface and the REST endpoint; `external/httpserver/bdd_compaction_http_test.go`), `context_compaction_auto.feature` (a prompt over the threshold compacts before the reply, and a model without `max_context_tokens` compacts at the window its provider reports, the one `GET /v1/models` shows; `external/httpserver/bdd_compaction_auto_test.go`), `context_result_eviction.feature` (marked pages and searches survive, unmarked ones collapse, old directory listings collapse while the latest steps survive, the output limit; `internal/agent/bdd_result_eviction_test.go`).
- Unit tests: `internal/session/compaction_test.go` (the split index and the visible window, the chain of summary rows and where it starts, the `@session:` digest of a chain and of one too long for it, which keeps the newest rows and the request of a long turn), `internal/agent/compact_chain_test.go` (a row written before the chain continued by a block, the earlier rows shown to the summariser and not retold, nothing to fold after the chain, a second `/compact` with nothing said since the first, the earlier rows sent to a smaller summariser as a run of the newest), `internal/agent/compact_merge_budget_test.go` (body budget, prefix preservation, cancellation, truncated replies and size checks), `internal/agent/compact_merge_test.go` (how many rows a merge retells, the rows of the turn in progress merged last, where the merged row goes, no second merge right after one, a failed merge leaving the compaction done, one long turn folded twenty times kept within its share with the prompt once, the earlier rows fitted to a smaller summariser, a chain larger than a new window merged after the compaction, a merged row as long as the rows it retells still leaving the chain at the aim, the turn's prompt counted when a merge takes the row that carries it), `internal/session/compaction_turn_test.go` (the prompt the turn opened with found past the follow-ups and their mark surviving a restart, the step boundary of a turn with a parallel batch never split, the automatic split never cutting at a follow-up, the layout of the in-turn row and the boundary every reader of it shares, its ACP replay and the supervisor's digest), `internal/remote/follow_test.go` (the same replay in the console's remote mode), `internal/agent/compact_in_turn_test.go` (the choice of the boundary under the budget, the floors of the automatic trigger and of a recovery, the regular split a recovery prefers, the prompt cap and its marker, one copy of the prompt across chained folds, the trigger's fallback to the in-turn fold, the aim scaled by the provider's count, no more automatic folds after one that stayed over the threshold, `PreCompact` hooks not run when nothing can be folded, the rules a row's prompt carries), `internal/agent/context_overflow_test.go` (the message and the turn that ends with it, the limit a refusal reveals, the retry once per step and its reset, no retry after streamed output, a cancel during the recovery, the forced eviction and its scope, the switches that turn the recovery off), `internal/agent/prompt_cache_compaction_test.go` (one long turn: below the eviction gate the history only grows, above it only listing results turn into placeholders, and a fold inside the turn is the only other rewrite; then the summarizer's own request: the recorded request it repeats, the flattened transcript it falls back to without one, after a tool call and under a window too small, the merge over the same prefix, and the arithmetic of the batch; part of `make test-cache`), `internal/session/context_window_test.go` (the resolution order, which providers are asked, the listing cache and its bounded wait), `internal/llm/model_list_test.go` (the window fields of a listing), `internal/llm/context_overflow_test.go` (the refusals of the OpenAI and Anthropic clients read as they arrive, in-stream frames and errors that are only text, what is not an overflow, the sizes read out of a refusal, no retry), `internal/agent/react_test.go` (the threshold, the fewer kept turns, the resumed turn), `internal/agent/compact_fold_test.go` (the pass budget and its floor, where a pass is cut, an entry elided because it does not fit alone, the retry on a pass refused as too large and the failover on any other refusal, and the prompt being answered surviving `keep_recent_turns: 0`), `internal/agent/result_eviction_test.go` (pins, staleness, placeholders; the step window of listings and a fan-out as one step, their staleness after a write under the listed folder, their gate against the window the session works with, the tool-call pairing over generated histories), `internal/config/compaction_test.go` (defaults and validation).
- Live, against a real provider:
  - `examples/httpserver/http_e2e_compact_auto.py` boots its own `coddy serve` with a model that has no `max_context_tokens`, checks that the web UI's window, the stream's `usage_update` and the trigger agree, and that the session compacts without `/compact`;
  - `examples/httpserver/http_e2e_compact_clients.py` plays three clients of one session - the sender, a second tab on the composer stream, an idle viewer on the stats - and checks that all of them read the context usage fall after `/compact`, after `POST .../compact` (announced on `GET /coddy/events`) and after an automatic compaction;
  - `examples/cli/cli_e2e_compact.py` drives the console in a pty and checks that the footer's context percentage falls after `/compact` and stays down on the next turn;
  - `examples/httpserver/http_e2e_compact_chain_recall.py` also reports, for every fold of its run, the request it made (`cached` or `flattened`) and what the provider counted for it: the input tokens and the part it served from its prompt cache.
- Benchmark: `make test-perf BENCH=BenchmarkCompactionCacheSplit` runs a session of thirty turns that folds several times and reports what it costs a provider that caches by prefix - the raw tokens, the cached and the fresh part, the bill in units of one fresh token, and the requests that rewrote a message rather than adding to one.
