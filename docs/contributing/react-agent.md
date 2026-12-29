# ReAct Agent: Design Specification

## Role in Coddy

Coddy is modeled as **harness plus execution engine**. This document specifies that engine -

- the **ReAct loop** in `internal/agent` that turns prompts and tools into streamed turns,
- default **coding-agent** behavior - tool registry, `agent`, `plan`, and `ask` modes, permission gates.

The same harness may use a narrower tool surface or different clients (automation, not only IDEs).

The ReAct flow and message contract below stay stable for any ACP-speaking session.

## What is ReAct?

ReAct (Reasoning + Acting) is an agent paradigm where the LLM alternates between:
- **Thought** - internal reasoning about what to do next
- **Action** - calling a tool or producing output
- **Observation** - receiving the result of the action

Reference: https://arxiv.org/abs/2210.03629

## ReAct Loop Implementation

### System Prompt Structure

Templates are **`internal/prompts/agent.md`**, **`plan.md`**, and **`ask.md`** (embedded by default or overridden via **`prompts.dir`**). They use Go **`text/template`**.

![The request Coddy sends the model, top to bottom: the tool definitions, the blocks of the system message, the history and the turn context, each marked with what changes it](../assets/diagrams/system-prompt.png)
*The logical request blocks. The trailing block shows the legacy layout; Responses models with dynamic instructions split runtime guidance from user data.*

For Responses models with `dynamic_instructions`, the first `input` item is a `developer` message.
It contains the rendered mode template, standing project rules, session notes, environment, hook
context from `SessionStart` and `UserPromptSubmit`, and the surface's standing instructions.
Tool definitions travel separately in `tools`. Changes to these inputs can still break the prefix.

The Web UI's Worktree policy and the working directory in a **bundled** template are not part of
that first item. When Worktree is enabled in the Web UI and available in the Git workspace,
its policy is in runtime instructions even before `worktree_open`; the next step sees the new
directory. A workspace switch still reloads project instructions. If
they differ, the prefix also differs. A template under `prompts.dir` keeps `{{.CWD}}` wherever it
renders it, so a change of directory still changes its leading text. In a Git workspace this line
can duplicate the live path in the runtime context. `prompts.dir` replaces the mode template; it
does not change where Coddy sends its other prompt blocks.

Without dynamic instructions, the directory line and Worktree policy keep their legacy placement.
The official Codex endpoint still gets standing text as a `developer` item. Other Responses
endpoints without this capability get it in top-level `instructions`.

Rendered order matches the markdown files roughly as follows:

```
You are Coddy, an AI coding agent ...   identity line, see "Agent identity" below
Working directory: {{.CWD}}
{{.SubagentRole}}                       ## Your role as a subagent, in a child session only
## Mode: Agent | Plan | Ask             capabilities, how to work, how to plan
                                        (plan mode lists {{.DiscardedPlans}} here)
{{.Subagents}}                          the subagent catalog, when the session may spawn
{{.Skills}}                             ## Slash commands: the skill catalog and the load_skill hint;
                                        a /name body rides in the user message, load_skill returns one
{{.PlanContext}}                        agent mode: the plan an approved turn implements
{{.Rules}}                              AGENTS.md and DESIGN.md of the agent home, then of the
                                        workspace, then the rules that always apply
## Project instructions
{{.Instructions}}                       the files of instructions.files
## Session memory
{{.Memory}}                             the session's notes

<environment_context>                   appended outside the template
<os>...</os>
<arch>...</arch>
<shell>...</shell>
</environment_context>
## Hook context                         appended: SessionStart and this turn's UserPromptSubmit
...                                     appended: the surface block of the web UI or a messenger
```

The environment block is appended outside the configurable template so OS and shell facts cannot be accidentally omitted by a custom prompt.

Coddy sends complete permitted tool names, descriptions and schemas through the request's native tool definitions. Bundled mode, memory and goal-verifier templates omit the duplicate Markdown catalog from the system prompt. Custom templates can still render `{{.Tools}}`; this explicitly adds the catalog to the system prompt alongside the native definitions. Tool permissions and execution stay the same.

Context estimates count the complete serialized native definitions, including names and descriptions, plus any catalog a custom template renders. Earlier estimates counted only the native input schemas in addition to the catalog. The corrected estimate can show a larger tool category even though the bundled system prompt is smaller.

### The system prompt is frozen for the turn

**`buildSystemPromptParts`** (**`internal/agent/system_prompt.go`**) builds the system message at the
start of a turn. Ordinary steps repeat it byte for byte. A workspace switch or compaction can
rebuild it; so can toolset changes and resuming after a permission prompt. A template that prints
the clock or checklist rebuilds it on every step (see the next section).

The reason is the provider's prompt cache. A provider caches a request by its **prefix** - the tool
definitions, then the messages from the start - and the first byte that differs from the previous
request throws away everything cached behind it. The system message sits in front of the whole
conversation, so a wall clock with seconds in it, or a checklist row a tool had just rewritten, used
to make a fifty-thousand-token history look new on every single request. Alibaba's gateway caches in
blocks of 1024 tokens; a difference inside the first block leaves **`cached_tokens`** at zero no
matter how much identical history follows.

### The turn context block

Coddy builds `<turn_context>` at the send boundary in **`internal/agent/turn_context.go`**. The block
is never stored in the transcript. Where it goes depends on the adapter:

| Request path | What Coddy sends |
| --- | --- |
| Legacy | One trailing `user` message with the clock, Git workspace, current checklist in agent mode, running background tasks, and any extra runtime data. |
| Responses with dynamic instructions | Top-level `instructions` with host guidance, the clock and validated workspace facts. Coddy sends the checklist count and the IDs of running or queued tasks. When the relevant tools are available, the model can read the details with `coddy_todo_plan_read` or `background_list` (`background_output` reads a task's output by ID). |
| User data with dynamic instructions | A trailing `user` item only when there is data to send: unvalidated Git paths or refs, browser panel context, `FirstPrompt` hook output, extension prompt context, or checklist and task details that the model cannot read with a tool. This text carries only user-message authority. |
| Responses with lossless replay and fixed instructions | Fixed standing instructions and a compact `user` item for current state. The first item contains all groups; later items contain only the groups that changed. |

The clock is stamped with the system prompt and reused until it is rebuilt. Validated Git facts
include the current directory, main checkout, default branch when known, and linked worktree status.
For bundled templates
in a non-Git workspace, Coddy also supplies the validated working directory in dynamic
`instructions`. If the path fails validation, tools still resolve relative paths from the current
directory; `print_tree` with no path reports the exact path when that tool is offered. Custom
mode templates do not get this non-Git fallback automatically.

`dynamic_instructions` and `lossless_replay` are separate Responses capabilities. Changing only
host runtime `instructions` does not change Coddy's ordered-input fingerprint. A trailing `user`
item, even though it leaves the preceding prefix unchanged, is part of the original request's
fingerprint. When it is absent from the replayed history, Coddy cannot reuse the response's opaque
items and falls back to the canonical transcript. That is different from a provider cache miss;
matching the fingerprint does not guarantee a cache hit on the provider.

With fixed instructions, Coddy stores the new runtime item with the completed response in the private session bundle. If the prefix, assistant row and provider scope match, Coddy replays that item before the original response items. An omitted group is unchanged; an empty group clears its earlier state. Arbitrary temporary data is not kept in this history.

With fixed instructions, Coddy checks the loaded, trusted hooks for tool calls and subagent
starts before continuing a replay chain. A change to their effective configuration starts a new
chain. For project hooks, Coddy also checks the workspace scripts covered by the trust receipt.
For user hooks, the fingerprint covers the loaded declaration. Editing a user hook script without
changing its declaration does not start a new chain.

Coddy does not run hooks to compute the fingerprint or reuse their decisions. It checks each new
tool call against the current execution rules. Coddy sends the full runtime block if it cannot
identify the hook policy or if synchronous hooks could intercept every available tool that reads
the required runtime data.

A **rule a tool call activates** - a glob rule whose pattern matches a file the call reads or writes,
the nested **`AGENTS.md`** and **`DESIGN.md`** of the folders it enters - is not in the block. It
rides in the **result of that call** (**`toolCallRules`**, **`internal/agent/rules_activation.go`**),
kept in the transcript row's own **`Rules`** field so the output a surface shows and the result
eviction replaces stays the tool's own, and joined to the content only at the same send boundary
(**`withToolRules`**). Written once with the result, it is replayed byte for byte by every later
request, where the block would have sent it again on every step and the next turn's system prompt
would have taken it in. A rule the model can already read with the same text - in an earlier result
or message it is still sent - is not attached again; one a compaction folded away, or whose file has
changed since, comes back with the next matching call, and a call on the rule document itself does
not get it back as a rule. The rules and instructions blocks of the system prompt themselves are rendered once per rules
generation of the session (**`standingParts`**, **`session.RulesPrompt`**), so an **`AGENTS.md`**
edited mid-session does not move **`messages[0]`** either; a compaction starts the next generation.
See [Rules and the prompt cache](../features/rules.md#rules-and-the-prompt-cache).

A custom template that references **`{{.UTCNow}}`** or **`{{.TodoList}}`** is re-rendered before each
model call. Coddy omits **both** clock and checklist from runtime in that case, even if the
template references only one of them. Other applicable sections still arrive. The reference check
uses the template source, not the rendered result, so even a reference in an unexecuted branch can
select this behavior. Leaving both out lets the runtime supply them without changing the leading
system text.

There is no `turn_context` template file or setting. The host owns the wrapper, section order and
which data stays out of developer instructions. The supported additions are:

- A [v2 extension](../features/extensions.md#extensions-api-v2) can declare `contributes.prompt_context`
  and return `context` text from `prompt.context` for its selected modes. Coddy calls the enabled
  backend when it builds runtime context. Each invocation has a two-second deadline; text over
  16 KiB is discarded. The extension adds data but cannot replace a host section or raise the
  text's authority.
- A [`FirstPrompt` hook](../features/hooks.md) can add data to the first accepted turn. It is not a
  per-step callback. `SessionStart` and `UserPromptSubmit` hook context instead goes in the system
  message and can change the leading prefix.
- A surface integrated in Go can supply a turn-only `session.PromptRunOpts.SurfaceTurnContext`
  section. The browser panel uses this mechanism. It is not an arbitrary text field in HTTP
  metadata. Like extension and `FirstPrompt` text, it remains user data.

### The other half: result eviction

A stable system message preserves only the beginning of the prefix. Result eviction
(**`internal/agent/result_eviction.go`**) replaces results with placeholders in the middle
of the request history. For `read` and `grep`, **`compaction.result_eviction.start_percent`**
(default 50) delays age-based eviction only when the sending transport captured an explicitly
configured `max_context_tokens`. With no configured limit, or if the transport can fall back
to another model, age-based eviction runs without waiting for the threshold. The usual
batching rules still apply (**`resultEvictionBatch`**). The estimate uses the unpruned history,
so eviction cannot push it below the threshold.

A built-in filesystem change can make affected `read` and `grep` results stale even below
the threshold, provided both the result and the change have recorded paths. Listings still
use the ordinary resolved context window. With `result_eviction.enable` and the opt-in
`command_preview` enabled, Coddy previews new text-only `run_command` results when the
request offers `keep_result`. The original output must be at least 8192 bytes and exceed
`min_result_bytes`. Results with appended hook feedback stay whole. The first request
and every replay show up to 1024 bytes from each end at UTF-8 boundaries and an opaque
identifier. Age, `start_percent` and later settings changes do not alter this choice. A direct `keep_result` call
with only `command_id` returns the retained original as a new tool result without rerunning
the command or rewriting the preview. The reference lasts in the session until compaction
removes the original; bytes already truncated cannot be recovered. If the
provider refuses a request as too large, Coddy bypasses the threshold for the rest of the
turn (**`Agent.evictionForced`**). The summary row from a fold inside a turn
(**`compact_in_turn.go`**) starts with that turn's prompt.

When the summarizer is the session's model, **`compact_cached.go`** builds the request from
the turn's conversation up to the compaction boundary and appends the summary brief as a
request-only message. The provider can reuse the matching prefix if it is still cached.
With `command_preview` and `restore_on_compaction` both enabled at fold time, and `result_eviction.enable` on, the same-model cached-prefix request can append omitted command output within spare input budget, newest first, if `keep_result` is offered and permitted. It skips already recovered results, never reruns commands and adds no passes. Other-model or flattened fallbacks and ACP-native compaction do not get this extra text. Old previews stay unchanged. The suffix can send sensitive omitted output to the session provider and increase uncached input and latency; a summary remains lossy. A high cache hit does not prove recall, and the same cached prefix with a new suffix can have a lower hit percentage. Both switches default to false. See [compaction.md](../features/compaction.md) for the combinations and practical trade-offs.

### Reading the cache hit

Providers report the cached share of a request as
**`usage.prompt_tokens_details.cached_tokens`** (OpenAI-compatible) or
**`cache_read_input_tokens`** (Anthropic). Coddy carries it as
**`llm.Response.CachedInputTokens`**, a part of **`llm.Response.InputTokens`**, which counts the
whole prompt the way OpenAI's **`prompt_tokens`** does: Anthropic's **`input_tokens`**,
**`cache_creation_input_tokens`** and **`cache_read_input_tokens`** are added together. It logs
both per call:

```
export CODDY_LOG_LEVEL=debug   # or logger.levels: {agent: debug}
# msg="llm call usage" input_tokens=6044 cached_input_tokens=5120 output_tokens=12
```

Low **`cached_input_tokens`** on consecutive steps can point to a changed prefix but does
not prove it. If a provider omits the field, Coddy reports zero even when the cache was used.

### Agent identity

**Every system prompt Coddy sends opens by naming the product.** The sentence lives in **`internal/prompts/identity.go`** as **`prompts.Identity`** (**`"You are Coddy, an AI coding agent."`**), and **`prompts.WithIdentity`** is what puts it there.

Why it exists: an LLM gateway cannot tell one OpenAI-compatible client from another by the wire protocol, so gateways attribute traffic by matching the **opening of the system prompt** against a table of known products (**`"You are Claude Code…"`**, **`"You are Cline…"`**). Coddy used to open with a generic sentence and was therefore invisible in that kind of analytics. Treat **`prompts.Identity`** as a published contract: gateways key on the **`you are coddy`** substring, and rewording it silently drops Coddy out of their reports until they catch up.

Where it is applied:

- **`buildSystemPrompt`** (`internal/agent/system_prompt.go`), last step before the context breakdown — covers agent, plan, and ask modes, a user's own **`prompts.dir`** template, and the render fallback;
- **`buildCompactionRequest`** (`internal/agent/compact.go`) — the summarizer is its own request with its own system prompt;
- the auxiliary HTTP prompts: chat-title generation (`external/httpserver/coddy_coddy.go`) and prompt enhancement (`external/httpserver/enhance_prompt.go`); the memory subagent's template (`external/memory/prompts/memory_agent.md`) is rendered by `buildSystemPromptParts` through the `PromptTemplate` of its child session, so it opens with the identity line by itself.

Two properties the tests lock (`internal/prompts/identity_test.go`, `internal/agent/identity_prompt_test.go`):

1. the marker lands within the **first 220 characters**, because that is the prefix a gateway inspects — a long **`{{.CWD}}`** must not push it out;
2. the line appears **exactly once**. The built-in templates already open with **`You are Coddy, …`**, so **`WithIdentity`** detects the marker and returns them untouched instead of stacking a second identity line on top.

A custom **`prompts.dir`** template does **not** need to name Coddy: the line is prepended for it automatically.

### Tool Calling via Function Calling API

Modern LLMs support native function/tool calling. The agent uses this instead of
text-based ReAct prompting:

1. Tools are defined as JSON Schema objects and passed to the LLM API
2. LLM returns structured tool call requests (not raw text)
3. Agent executes the requested tools
4. Results are appended to conversation as `tool` role messages
5. LLM continues reasoning with tool results in context

This approach is more reliable than text parsing and supported by all major providers
(OpenAI, Anthropic, Ollama with compatible models).

### Conversation Message Structure

```
messages: [
  { role: "system",    content: <system_prompt> },
  { role: "user",      content: <user_prompt> },
  { role: "assistant", content: "", tool_calls: [{ id: "call_1", name: "read", args: {...} }] },
  { role: "tool",      tool_call_id: "call_1", content: <file_contents> },
  { role: "assistant", content: "", tool_calls: [{ id: "call_2", name: "write", args: {...} }] },
  { role: "tool",      tool_call_id: "call_2", content: "OK" },
  { role: "assistant", content: <final_answer> }
]
```

### Loop Steps

```
1. BUILD_MESSAGES
   - Load applicable skills and project rules for current context (separate prompt sections)
   - Build system prompt once for the turn (`buildSystemPromptParts`: template + TemplateData; the built-in templates print neither the clock nor the todo checklist, the turn context block carries them)
   - Skill bodies are already in the history: on Run entry, before the user turn is persisted, Run appends the body of each skill the typed text invokes as `/name` to that message as a `<coddy_attachment kind="skill">` element (`invokedSkillBlocks`), so later requests replay the same bytes and the prefix cache holds. Surfaces leave the element out of the transcript (`mention.ForDisplay`, `stripCoddyAttachments.ts`); queued follow-ups get their skill bodies the same way.
   - Prepend system to session history (user turn already persisted on Run entry)

2. LLM_CALL
   - Send messages + tool definitions to LLM provider
   - Receive response: may contain text + tool_calls

3. STREAM_RESPONSE
   - For each text chunk: send session/update(agent_message_chunk)
   - For each tool_call: send session/update(tool_call, status=pending)

4. EXECUTE_TOOLS (if any tool calls)
   - For each tool_call sequentially inside one assistant message:
     a. Send session/update(tool_call_update, status=in_progress)
     b. If requires permission: session/request_permission -> wait for response
     c. Execute tool (built-in or MCP)
     d. Send session/update(tool_call_update, status=completed|failed, content=result)
     e. Append tool result to conversation history

5. REFRESH_TURN_CONTEXT
   - messages[0] is not rewritten: the system message stays as the turn rendered it, and what moved since (wall clock, todo checklist, running background tasks) is rebuilt by `buildTurnContext` and appended after the history at the send boundary
   - A template under `prompts.dir` that prints `{{.UTCNow}}` or `{{.TodoList}}` is the exception: it is re-rendered before every call, and its block carries no clock or checklist
   - An automatic compaction or a workspace switch re-renders the system message for the new history or workspace, and a turn resumed after a permission prompt renders it again on entry; no other step of the turn does
   - Next loop iteration repeats from step 2

6. CHECK_COMPLETION
   - If no tool calls in last response -> DONE (stopReason: end_turn)
   - If turn_count >= max_turns -> DONE (stopReason: max_turns;
     the turn's stop notice names the key that set the limit). max_turns defaults
     to 165; an explicit 0 disables the step limit
   - Otherwise -> back to step 2

   Loop guard (**`agent.loop_guard`**, default on) can end the turn earlier:
   - A streamed response repeating the same passage **`loop_stream_repeat_cycles`** times
     in a row (answer text or reasoning) has its stream cancelled. The repeated run is
     stripped from the stored message, so it is never replayed to the model.
   - A tool call repeated **`loop_tool_repeat_limit`** times with identical canonical
     arguments is not executed; the model gets a result explaining why.
   - Either case first nudges the model to change course, up to **`loop_nudge_max`**
     times, then -> DONE (stopReason: agent_refused) with a notice.

   Recovery attempts and transport retries draw from the **`llm_retry_max`**
   shared budget (default 3). The initial model request for a step is not
   charged; each extra attempt or recovery, the provider recovery excepted,
   consumes one slot; the budget resets
   when the model makes progress (a tool call or an answered followup) — it is
   not a lifetime cap on all LLM calls in a turn. Per-strategy limits apply
   independently of the budget:

   - **Transport retries.** The resilient wrapper repeats on HTTP 429, 408,
     500, 502, 503, 504 and 529 (overloaded), on an overload the provider
     reports inside the stream (an error object whose decoded `type` or `code`
     says so: `service_unavailable_error`, `overloaded_error`,
     `server_is_overloaded`, or a numeric 503 or 529; the words of its message
     decide nothing), and on transport failures that left no output with the
     caller; each retry consumes one slot. The Codex, Anthropic and
     OpenAI-compatible streams read the same fields, and an overload that
     names no number counts as a 503. Any other in-band error is read by its
     numeric `code` (a number or a numeric string) on each of those streams:
     it is retried when the code is one of those statuses and is final
     otherwise, whatever status or connection phrase its message holds. A
     status is also read from the text of
     an untyped error, as a number with no digit in front of it (`529 `, not
     the end of `1529 tokens`). A cancellation, an unknown host, and any
     failure after output was emitted stay final. The Responses API's own
     failure events, `response.failed` (its error object rides on the
     response) and the flat `error` event (its `code` is a field of the
     event), are read by the same fields, so an overload there counts as a
     503 as well; any other failure they report is an untyped error, named by
     its `code` in front of its message and read by that text as above.
   - **First-token re-issue.** A streamed call the first-token guard
     (**`llm_first_token_timeout_ms`**) cuts with **nothing produced** is
     re-issued at most once, using a normal **`max_turns`** iteration. The
     re-issue is skipped after output was emitted or the caller cancelled.
     Consumes one slot.
   - **Empty-assistant re-issue.** A step that returns neither answer text nor
     a tool call is replayed once as the identical request; the empty assistant
     turn is removed from the LLM-facing message slice (the transcript keeps
     it, with signed thinking preserved). A reply stopped at `max_tokens` is
     not replayed: the same request would hit the same cap, and the
     output-limit recovery below handles it. Consumes one slot.
   - **Wording nudges.** If the re-issue also comes back empty, up to
     two nudges (**`maxEmptyAssistantContinuations`**) are sent, each consuming
     one slot and a normal **`max_turns`** iteration. The plain replay uses
     a normal iteration too; transport retries stay inside that iteration.
     The nudge projection also removes the empty assistant message from the
     LLM-facing history. If an auto-compaction rebuilds that history between
     attempts, the pending recovery projection and the nudges that still stand
     at its end are restored; a provider recovery rebuilds nothing, it runs the
     request that failed again. Signed reasoning stays in the transcript. After the budget or nudge limit is exhausted the turn
     ends with **`StopReasonRefused`**.
   - **Output-limit recovery.** A step that stops at `max_tokens`
     (`finish_reason: "length"`) does not end the turn and is never replayed,
     because the same request would hit the same cap. It is answered with a
     message appended at the end of the history, local to the request and
     never persisted, chosen by what the step left behind (output_limit.go):
     - Nothing to act on (no visible text, no tool call - only thinking, or
       nothing): **`outputLimitNudge`** - keep the reasoning short, split a
       large file write or edit into several smaller tool calls. The empty step
       stays in the transcript and is left out of every request of the turn.
     - Visible text that stops partway: **`outputLimitContinueNudge`** -
       continue exactly where it stopped without repeating, keep the step
       short. The text stays in the transcript and in the history, because the
       user read it. The continuation is the next assistant message, and the
       cut one is stored marked `truncated` (`llm.Message.Truncated`), both
       exactly as streamed, the whitespace at the join included
       (`session.StripAssistantContent`); a truncated text takes no placement
       markers of shared files, and the message that completes the answer
       closes with them.
       No event marks the seam: a live surface appends the chunks to the
       message it is drawing. These readers of the transcript join the two
       with nothing between, passing over a step that came back empty between
       them (`session.FollowsTruncated`): every history built from the
       transcript - the next turn's, and a rebuild within the turn after a
       compaction (`foldSplitAnswers` in `buildMessages`); a reloaded
       transcript in the
       web UI (`transcriptFromMessages.ts`), which keeps them apart only where
       the stream drew them apart - the continuation began with thinking of its
       own, or a notice stands between them; and the answer a turn hands over - a subagent's report,
       the reply of a non-streaming request, the Stop hook's
       `last_assistant_message` (`session.ContinuedAnswer`, without the
       placement markers). A paged read of the history never starts or ends a
       page between them (`session.PageMessages`). A replay to the console, an
       ACP client or a `--remote` console and an export show the parts as the
       messages they are stored as. Telegram and Pachca read
       nothing back: they stream the whole answer into one message. The goal
       supervisor's digest of a turn (`goal_digest.go`) does not join them: it
       reads each assistant message on its own, so the parts before the last
       are steps of the turn and the last part alone is its closing claim.
       Assistant messages that follow each other without that mark (the text
       before a cut-off tool call and the step after it, an answer a provider
       failure cut off and the step run again after it) are joined in the
       history with a blank line, so a later turn never sends two assistant
       messages in a row, which chat templates that insist on alternation
       refuse; a step with signed reasoning keeps its message. An answer of its
       own a provider failure cut off is not marked `truncated`: the stream
       ended wherever the failure hit it, and the step run again starts the
       answer over as often as it goes on from the last character. A part of a
       continued answer a provider failure cut off is marked: the step run
       again is asked to go on from it, so it stays one text with the rest.
       The requests of the turn itself are not touched: the local message
       stands between the two there.
     - A last tool call the output limit cut off (**`cutOffToolCall`**): its
       arguments are there and are not a whole JSON document. Empty arguments
       are a call that takes none and runs. **`cutOffToolCallNudge`** names the tool (a
       plain identifier only), says the call was cut off and not run, and asks
       for several smaller calls. Only the last call can be cut; an earlier
       call that does not parse is a model error and runs, and fails, as
       before. The cut call never runs - no permission prompt, no hooks - and
       is left out of the stored assistant message, so the tool-call pairing
       stays whole and no provider is sent half a JSON document. Its pending
       row closes as `failed` and its record in the tool-call store says why.
       The calls before it were written whole and run in order; their results
       come first, then the message.

     The history only grows at its end, so the cached prefix is untouched. The
     loop keeps one ordered list of the messages that stand at the end of the
     working history (**`standing`**): every recovery appends the message it
     sent, in the words it was sent in, and a step that leaves text or a tool
     call in the history clears it, since what came before was answered. A
     history rebuilt from the transcript between the attempts (an
     auto-compaction, or the compaction after a refused request) puts that list
     back (**`restoreRecoveries`**) and leaves the empty steps out again. At most
     **`maxOutputLimitRecoveries`** (2) cut-off steps in a row. Each consumes
     one slot and a normal **`max_turns`** iteration (on the last iteration the
     turn ends on the output limit, not on the step limit), so
     `llm_retry_max: 0` turns it off. A follow-up and a step that is not cut
     off reset the count; a cut-off step that also ran whole calls does not,
     though those calls restart the allowance. Subagents and scheduled runs
     take the same path. When the retries are spent the turn ends with
     **`StopReasonMaxTokens`** and a notice (**`outputLimitNotice`**).
   - **Provider recovery.** A call that failed because of the provider's lane
     (**`llm.IsTransientProviderError`**: an answer with HTTP 408, 500, 502,
     503, 504 or 529; an in-band error, on each of those three streams, that
     is an overload by the fields above or that carries one of those
     statuses as its numeric `code` - an in-band error of another kind, such
     as an `api_error` that names no status, stays final; a cut or
     silent stream - an event cut inside its JSON included, a stream frame that
     is not JSON at all not - output already emitted or not; a 429 is left to
     the wrapper and the limit wait)
     does not end the turn. The answer text and
     reasoning already streamed are kept as an assistant message without tool
     calls, a **`notice`** row goes to the UI log, and after a pause
     (**`providerRecoveryDelay`**: 5x then 20x **`llm_retry_base_ms`**, or a
     longer **`Retry-After`**, capped at 2 minutes) the step runs again on a
     fresh allowance as the request that failed, byte for byte, so the
     provider's cached prefix holds (issue #520): the working history is not
     rebuilt from the transcript, which would bring back the steps that came
     back empty and drop the messages the recoveries sent. When text was kept,
     the kept answer and an LLM-facing nudge to continue are appended to it.
     The nudge stands at the end of the history like the messages of the other
     recoveries (and like the loop guard's nudge), so a compaction before the
     step runs again puts it back after the kept answer instead of ending the
     request on that answer. At most **`maxProviderRecoveries`** (2) in a row; a successful call resets
     the count. Uses a normal **`max_turns`** iteration. It takes no slot of
     the shared budget: its own count bounds it, and `llm_retry_max: 0` turns
     it off.
   - **Overflow recovery.** A call the provider refused as larger than the
     model's window (**`llm.IsContextOverflow`**) with nothing streamed yet
     compacts the turn and runs the step again, once per step
     (**`maxOverflowRecoveries`**; a successful call resets it): earlier turns
     when a regular split fits the limit the refusal revealed, otherwise the
     steps of the turn itself, behind the prompt (**`internal/agent/compact_in_turn.go`**).
     It forces result eviction past its **`start_percent`** gate for the rest
     of the turn (**`Agent.evictionForced`**), writes a **`notice`** row, and
     uses a normal **`max_turns`** iteration. A second refusal of the same
     step, a fold that fails or has nothing to fold, and
     **`compaction.auto_enable: false`** end the turn with
     **`contextOverflowError`**.

   An explicit **`llm_retry_max: 0`** disables all of the above except the
   overflow recovery, which is a compaction and not a retry of the same
   request. The
   `loop_guard`, Stop hooks, fallback models, and `wait_for_limit_reset` are
   independent policies, each governed by their own settings.

   At `logger.level: debug`, each LLM call completion logs
   `msg="llm call finished"` with `provider_attempts` (total inner adapter
   calls including transport-layer retries), `transport_retries`, `call_reason`
   (one of `step`, `empty_reissue`, `empty_nudge`, `output_limit_nudge`,
   `first_token_retry`, `provider_recovery`, `loop_guard`, `quota_reset_wait`,
   `stop_hook`, `queued_followup`, `codex_continue`, `context_compaction`, `responses_context_compaction`,
   `context_overflow_recovery`), and
   `retries_remaining` (budget slots left after this call). Completion and usage
   records also carry `session` and a process-monotonic `call_id`. With the agent
   debug component enabled, `request_latency.go` emits correlated local, HTTP
   and dispatch timings without request content. See
   [A long session becomes slower](../getting-started/troubleshooting.md#a-long-session-becomes-slower)
   for the stage boundaries and the bounded synthetic comparison.

   Two guards bound a streamed call that stops answering. The first-token guard
   (**`llm_first_token_timeout_ms`**) cuts a call that produced nothing.
   It defaults to 90 seconds, or five minutes for Codex with `high`, `xhigh`,
   `max` or `persistent` reasoning. Ultra uses the effort Coddy sends to the
   model. The longer wait for `high`, `xhigh` and `max` does not increase
   the time allowed for rate-limit backoff. A nonempty private reasoning
   delta stops the timer without adding text to the transcript.
   The stream idle guard (**`llm_stream_idle_timeout_ms`**, five minutes, in
   **`internal/llm/transport.go`**) cuts a response whose server sent nothing
   for that long after its first bytes. The text the user already watched
   stream in is persisted like a truncation, and the turn ends with the stall
   named. Neither guard applies to a **`stream: false`** model, whose answer
   arrives in one piece: **`providers[].timeout_ms`** is the only bound on
   such a call, next to the HTTP/2 liveness pings that close a connection
   whose far side stopped answering.

7. FINAL_RESPONSE
   - Send session/prompt response with stopReason
```

## Mode-Specific Behavior

### Agent Mode

Embedded **`agent.md`** describes agent behavior (quality, shells, todos, git worktrees). Todo-related instructions reference **`coddy_todo_plan_*`** and **`coddy_todo_item_*`** tools offered through the native tool definitions. The **Git worktrees** block names **`.coddy/worktrees/<branch>`** as the place a worktree goes, the same directory the workspace switch of the HTTP surface uses ([Sessions](../features/sessions.md#git-worktrees)); without it the model picks a spot of its own and leaves an untracked folder at the repository root.

Representative builtins (excluding MCP-namespaced tools):

- `read`, `keep_result`, `write`, `edit`, `apply_patch`, `glob`, `grep`, `print_tree`
- `websearch`, `webfetch`, `http_request`
- `run_command` and the background tools (`background_list`, `background_output`, `background_wait`, `background_stop`, `background_reap`)
- Filesystem mutations: **`mkdir`**, **`rm`**, **`rmdir`**, **`touch`**, **`mv`** (subset may require permission paths)
- Session checklist: **`coddy_todo_plan_read`**, **`coddy_todo_plan_replace`**, **`coddy_todo_plan_archive`**, **`coddy_todo_item_add`**, **`coddy_todo_item_remove`**, **`coddy_todo_item_update`**, **`coddy_todo_item_move`**
- All MCP server tools (names **`serverName__toolName`**)

### Plan Mode

Embedded **`plan.md`** keeps the default **registry** surface read-oriented (no built-in writes or **coddy** todo tools in the advertised set). **`run_command`** and all **MCP** tools from configured servers are still available for inspection.

Representative builtins exposed to the LLM (registry allowlist):

- `read`, `keep_result`, `glob`, `grep`, `print_tree`
- `websearch`, `webfetch`, `http_request` (`GET` and `HEAD` only, no body, file uploads or `output_file`)
- `run_command` with `background_list`, `background_output`, `background_wait`, `background_stop`
- `plan_write`, `plan_list`, `plan_read`

The whole list is **`internal/agent.ToolSetForMode("plan")`** ([Operating modes](../features/modes.md#plan)).

Plus MCP tools (**`serverName__toolName`**). The allowlist is also enforced at execution time, so a call replayed from history that names a tool outside it is refused with a plan-mode notice instead of being executed. When ready to ship implementation work, prompts instruct switching the client to **`agent`** mode.

### Ask Mode

Embedded **`ask.md`** directs the assistant to answer from the repository and web without making changes. The registry allowlist (**`internal/agent.ToolSetForMode("ask")`**) includes **`read`**, **`keep_result`**, **`glob`**, **`grep`**, **`print_tree`**, **`websearch`**, **`webfetch`**, **`http_request`**, **`question`**, **`load_skill`**, **`coddy_docs_search`**, **`coddy_docs_read`** and **`run_evals_tool`**. `http_request` follows the same method and argument limits as in Plan. There is no shell, plan, todo or config tool and no **`spawn_agent`**. Enabled tools of connected MCP servers are offered directly and to scripts; MCP writes are not technically prevented. The builtin allowlist is enforced at execution time, while MCP names pass to the MCP layer. A plan mention or **`runPlanSlug`** metadata never starts a plan run in ask mode. A subagent child never runs in ask mode unless its parent's turn was already in ask mode, which cannot spawn; a memory child spawned while the session is read-only is built recall-only, with the three read-only tools of its six (**`memory.ToolNames(true)`**, [memory.md](../features/memory.md)).

## Built-in Tools Specification

The built-in tools, their arguments, the permission each one needs and the modes that offer it are listed in [Tools](../reference/tools.md). The schema the model is given is the **`InputSchema`** of each tool's constructor under **`internal/tools`** and the optional packages; **`internal/tools.NewRegistryFor`** builds the registry from them.

## Plan Update Format

Clients receive `session/update` notifications whose **`sessionUpdate`** field equals **`plan`**, carrying structured **`entries`**. Todolist tooling also persists the active checklist under **`todos/active.md`** in the bundle when session persistence is on (mirrors **`FormatPlanMarkdown`** / **`ParsePlanMarkdown`**).

Example payload:

```json
{
  "sessionUpdate": "plan",
  "entries": [
    { "content": "Read current auth module", "priority": "high", "status": "pending" },
    { "content": "Analyze JWT requirements", "priority": "high", "status": "pending" },
    { "content": "Write new auth implementation", "priority": "medium", "status": "pending" },
    { "content": "Update tests", "priority": "low", "status": "pending" }
  ]
}
```

Plan entries are updated as the agent progresses:
```json
{ "content": "Read current auth module", "priority": "high", "status": "completed" }
```

## Error Handling in ReAct Loop

- LLM API error: draw from the `agent.llm_retry_max` shared per-step budget (default 3; explicit 0 disables); transport retries, first-token re-issues, no-answer recoveries, and the output-limit recovery share the same pool; the budget resets on tool progress and is not a per-turn lifetime cap on all LLM calls
- LLM stream stalled (no bytes after the first ones for `llm_stream_idle_timeout_ms`): persist the partial answer, fail turn with the stall named; retried within the remaining shared budget only when nothing was delivered
- When a valid Responses stream ends with `content_filter`, Coddy keeps any allowed answer text. Already announced tool calls that the filter prevents from running get status `failed` in the session. Coddy excludes them from the history it sends to the model.
- Tool execution error: return error as observation, let LLM decide next step
- Permission denied: return "permission denied" observation
- Tool timeout: return "timeout" observation after configured timeout
- Context too long: summarize older messages, continue with summary
- Cancelled: abort all operations, return `cancelled` stop reason
