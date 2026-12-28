# Codex Persistent mode

Use **∞ Persistent** to let Codex work through a long task, report progress and wait for an external event in the same turn. The turn runs in Coddy. Keep the process running and allow for several model calls against your ChatGPT quota.

## Choose Persistent

Sign in with ChatGPT on a `codex` provider. Choose **∞ Persistent** in the composer's reasoning menu. In the console, open `/reasoning` or type `/reasoning persistent`. Choose another level to switch back.

Use `/reasoning persistent --once` for a single turn or `/reasoning persistent --count=3` for the next three. The Web UI and console show **∞ Persistent** with the turns it applies to. The session then returns to its previous level.

![The Web UI reasoning menu with Persistent](../assets/codex-persistent/persistent-menu-dark-1280.png)

*The ∞ symbol marks Persistent in the reasoning menu.*

![The console picker with Persistent selected](../assets/codex-persistent/persistent-console-dark-1280.png)

*Press Enter to confirm the highlighted level.*

If your model supports Persistent and the menu omits it, add `persistent` to the model's `reasoning_levels` list. For example, set `reasoning_levels: [low, medium, high, persistent]`. Keep any other levels you want to use. An empty list hides the picker.

## Reply or stop

The agent can post progress or ask a question while it continues independent work. To answer during the task, send a [steer message](message-queue.md). This wakes a waiting agent. A message queued for after the turn stays in the queue. A question grants no permission to run a tool.

Use **Stop generation** in the Web UI or press Escape in the console to cancel the running turn. This also interrupts a wait. The Web UI shows **Turn stopped.** in the transcript. Work already completed stays in the session.

## How a turn continues

![One Persistent turn across several ChatGPT streams](../assets/diagrams/persistent-turn.png)

*Coddy starts the next step when a tool returns or Codex explicitly leaves the turn open.*

On the ChatGPT endpoint, Coddy sends `reasoning.effort: disabled`, instructions for Persistent mode, the UTC time and a planning deadline. Each request streams with `store: false`. Coddy sends the history and tool results again on the next step. It does not create a public Responses API background job.

The main agent can use [four additional tools](../reference/tools.md#interaction-skills-and-subagents) if its mode and toolset allow them. A single `clock.sleep` can last up to 12 hours. No model stream stays open during the wait. An explicit `end_turn: false` on a completed response asks for another step. A final answer without that flag ends the turn. Repeated empty continuations stop with an error.

## Time limits

Coddy reads the planning interval and its renewal period from the model catalog. Without a budget it uses 24 hours and renews the deadline after 12 hours. The deadline helps the model plan. It never resets `agent.max_turns` or extends a caller's timeout.

A streamed Persistent call waits up to five minutes for its first output by default. An explicit `agent.llm_first_token_timeout_ms` takes precedence. The usual `agent.llm_stream_idle_timeout_ms` applies after output starts. Setting either guard to `0` disables that guard.
