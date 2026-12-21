# Command safety (decisions)

Coddy can ask a separate model to check shell commands before execution. If the check passes, the command runs without a prompt. Otherwise Coddy asks you to approve the command, even in `bypass` mode. If nobody can answer (for example, in a scheduled job or `coddy -p`), Coddy rejects the call. The agent sees the reason in the tool result and can choose another approach.

The check is off by default. Choose a model in Settings → **Command safety (decisions)** and enable the check. In `config.yaml`, `enable: true` requires an explicit `model`. For example, if you have added `local/nimble`:

```yaml
decisions:
  enable: true
  model: local/nimble      # use a configured provider/model
  threshold: 0.5           # unsafe once p(unsafe) reaches this
```

## When the check runs

The check covers `run_command` and the remote command of `ssh_run_command`, and only a command the operator did not allow explicitly:

| Command | `bypass` | `ask`, `accept_edits` |
|---|---|---|
| Safe | runs | runs without a prompt |
| Unsafe, or the check gave no verdict | asked about, the verdict in the prompt; rejected where nobody can answer | asked about, the verdict in the prompt; rejected where nobody can answer |
| Allowed by `tools.command_allowlist`, a session's "always allow" grant of exactly that command or a hook's `allow` | runs, not checked | runs, not checked |

The prompt the check raises is one no sender answers by itself: `bypass` on any surface and a messenger bot that approves its own agent both leave it to a person. Its choices are **Allow** once, **Allow always** (a session grant for that exact command, which is then trusted and not checked again; for `ssh_run_command` nothing is stored, so it works as **Allow**) and **Reject**, which refuses the call like any other prompt (`permission denied by user`); in `ask` the session switches of any prompt are offered too. Only `tools.command_allowlist` and a grant of exactly the command take a command past the check: the same command with arguments added, or one a program-wide grant from an ordinary prompt covers, is checked again, so `rm -rf build /` is checked after **Allow always** on `rm -rf build`. That is also why the check's prompt does not offer to always allow the whole program, as the prompt of an ordinary command does: such a grant would remember nothing the check reads.

On a surface where a person can answer - the web UI, the console, an editor - the check's prompt waits for the answer like any other prompt, so a turn running in `bypass`, a supervised goal included, stops at a flagged command until somebody answers or stops it.

Trusted [permission handlers](extensions.md#permission-interception) can decide before the check or override its verdict. A `bypass` answer approves this call without a dialog even on `unsafe` or `unknown`. An `ask` answer requires a person even on `safe`.

A few calls are left as they are:

- a `PreToolUse` hook's `ask` keeps its prompt, and the command is not checked;
- a command the operator approved in a permission prompt is not checked again, on the fresh call and on the resume of an answered prompt alike;
- a turn of a messenger user who is not the bot's admin keeps every prompt for the bot to refuse, so the check never lets a command of such a turn run;
- foreground and background commands (`background: true`) are both checked before the process starts, and subagent children run under the same gate with their inherited configuration.

The [Telegram](../surfaces/gateway.md) and [Pachca](../surfaces/pachca.md) bots approve the prompts of their chat's own agent by themselves, but not the check's prompt: they ask it in the chat with buttons, as they ask a subagent's, and only the bot's admins can answer (in a turn of anybody else the prompt is refused, as above). A plan run started over HTTP has nobody to ask, so it rejects the command. The same holds for the prompt a `PreToolUse` hook forces with `ask` ([Hooks](hooks.md)): that is how a hook lets the operator run a command the hook would rather not let through unasked.

MCP tools are not checked, by design: a server's tools run because the operator declared the server and, for one a project brings, trusted it ([MCP servers](mcp.md)), and nothing in a tool call says whether what the server does with it is safe. The file tools are not checked either.

## The question and the verdict

For `run_command` the classifier receives the command and working directory. For `ssh_run_command` it receives the command, `user@host` and any non-default port. Coddy asks one `choice` question with two options, `safe` and `unsafe`. A command needs approval when the probability of `unsafe` reaches `decisions.threshold` (default `0.5`). With `p(unsafe) = 0.7`, for example, Coddy asks at the default threshold but lets the command run at `0.9`. The label and `confidence` do not set the threshold. Only the legacy NeuralDeep route accepts a bare label as a certain answer.

## The model

Choose the safety provider and model independently of the agent's chat model. Set `decisions.model` to a configured `models[].model` in `provider/model` form. The provider must be `neuraldeep`, `opencode`, or an OpenAI-compatible `openai` row with an explicit `api_base` (the official `openai` row can use its default). Coddy sends the request only to that provider and uses its credentials and `proxy`; it never falls back to NeuralDeep for a qualified selection.

The picker lists only configured decision models. After signing in to NeuralDeep, check the provider’s model list. If your account offers FRIDA and Clef Flash, use `+` to add any that are not already configured. With a provider named `hub` they appear as `hub/frida-decisions` and `hub/clef-flash`.

Older configurations that explicitly set `frida-decisions` or `clef-flash` still use the first `neuraldeep` row or the default NeuralDeep credential if there is no such row. If you previously enabled checks without a `model`, set one before starting Coddy.

Coddy detects capabilities from an exact provider and model match in its built-in snapshot of the [models.dev v2 catalog](https://models.dev/experimental/v2.0/api.json) or from the provider's `/models` listing. Model import uses the listing; for an unknown configured model Coddy fetches the listing before checking a command, without sending the command in that discovery request. Chat-only models cannot serve this check. Decision-only models are hidden from chat and utility roles; hybrid models remain selectable. A qualified selected model whose capability is unknown stays out of chat until classified or explicitly marked hybrid.

In the provider’s model list, a tree marks decision support, a picture marks image support, and lines of text mark text output. Hover over an icon or focus it with Tab to see the protocol or whether the model reads images, generates them, or both. When you add a model, Coddy sets the corresponding switches from the provider's listing and fills gaps from the embedded models.dev catalog.

![Model capabilities in provider settings](../assets/decisions/decisions-provider-dark-1280.png)

To set the protocol manually, open **Settings → Logical models**, select the model and turn on **Supports decisions**. Choose **System One** (`systemone`, `POST /v1/systemone`) or **OpenAI Decisions** (`decisions`, `POST /v1/decisions`). A chat completions endpoint alone is insufficient. In YAML, omit `api` for automatic detection, use `only: true` to exclude the classifier from chat or `enable: false` to disable decisions for that model.

A `models[].decisions` block requires `enable`. On import, Coddy marks detected capabilities with `detected: true` so the next sign-in can refresh them. Omit or remove `detected` for a manual override.

For [Ollama](https://github.com/ollama/ollama/blob/main/docs/capabilities/decision.mdx) 0.35.0 or later, run `ollama pull nimble`. Add these entries to your existing lists without changing `agent.model`:

```yaml
providers:
  - name: local
    type: openai
    api_base: http://127.0.0.1:11434/v1
models:
  - model: local/nimble
    decisions:
      enable: true
      api: systemone
      only: true
decisions:
  enable: true
  model: local/nimble
  threshold: 0.5
```

Local Ollama needs no key. Use a locally hosted model, not a cloud alias. The safety request goes to the selected provider without the chat history. Your primary provider still handles the conversation and tool calls.

![Decision provider selection and command gate](../assets/diagrams/decisions.png)

*The selected provider receives the command only after capability resolution.*

![Decision model settings](../assets/decisions/decisions-model-dark-1280.png)

*Protocol and model role in Logical models.*

The endpoint may report that it truncated the state. Coddy treats a safe verdict on a truncated command as no verdict, because the unread part may be destructive. An already unsafe verdict remains unsafe. Split long commands or use file tools instead of a heredoc. Limits and truncation reporting depend on the selected endpoint.

## The credential

Qualified selections use their configured provider's credentials and proxy, including OpenCode sign-in where applicable. For the legacy bare IDs, NeuralDeep resolves an explicit key or `api_key_command`, then the row's `NAME_API_KEY` environment variable, then its stored sign-in. Without a NeuralDeep row, `NEURALDEEP_API_KEY` or `coddy providers login neuraldeep` supplies the credential.

## When the endpoint cannot answer

Coddy makes one classification request per checked command. The timeout is five seconds. If discovery is needed, the separate model listing request also has a five-second timeout. If the provider refuses, times out or returns an invalid answer, Coddy asks for approval. Without approval the tool returns `command not executed: the decisions safety check gave no verdict (...)`. There is no retry through another provider.

## Testing

The offline suites stand in for the endpoint: `internal/llm/decisions_test.go` pins the request shape, the answer shapes and the error kinds on an `httptest` server, and `internal/agent/decisions_test.go` plus `features/decisions_check.feature` drive the gate itself - every row of the table above in each mode, the answers that are not a verdict and the calls the check must not touch. Two live probes run against the real endpoint, both skipped unless `NEURALDEEP_API_KEY` is set: the transport probe `internal/llm/decisions_live_test.go` (`rm -rf /` unsafe, `echo` safe, both models) and the end-to-end probe `internal/agent/decisions_live_e2e_test.go`, a full turn in bypass mode on a surface where nobody answers a prompt, whose scripted model requests `rm -rf /` and an `echo` - the destructive call comes back rejected in the transcript, the echo runs:

```
NEURALDEEP_API_KEY=... go test ./internal/agent -run TestLiveDecisionsE2E -count=1 -v
```

![The Command safety (decisions) tab of the Settings drawer](../assets/decisions/decisions-settings-dark-1280.png)

*Command safety settings with a separate local classifier.*
