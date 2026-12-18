# Messenger extension SDK

`messenger` is the platform-neutral Go SDK for API 3 and 4 channel extensions. It contains no messenger-specific endpoints or credentials. A package supplies its own `manifest.json` and `backend.wasm`; Coddy supplies sessions, turns, retries, blobs and delivery limits.

## Manifest capabilities are explicit

**Cards and files do not work until the channel manifest enables them. Implementing an SDK method alone is not enough.**

| Manifest field | Required for |
| --- | --- |
| `features.notice` | API 4 `channel.notice` through `NoticeAdapter.Notice`. The [local inbox](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/notice-inbox/main_wasip1.go) saves each piece by key. |
| `features.files` | `channel.file` and outgoing agent files. |
| `features.cards` | Any interactive card through `channel.ask`. |
| `permissions_surface` | Permission cards. Requires `features.cards` too. |
| `questions_surface` | Structured question cards. Requires `features.cards` too. |
| `features.edit` | `channel.edit`. |
| `features.steps` | Structured tool-call states through `channel.step`. |
| `features.commands` | Built-in and contributed commands through `channel.command`. |
| `features.stream` | Intermediate assistant messages through `channel.send`. |
| `features.reasoning` | Reasoning chunks through the assistant stream. Requires `features.stream` too. |
| `features.typing` | `channel.typing` at turn start, every `limits.typing_interval_ms` milliseconds (default 4000), and once with `active:false` at the end. |
| `features.measure` | `channel.measure` on the backend-rendered text. Without it, the host measures the source text. |

Without `permissions_surface` or `features.cards`, `RequestPermission` immediately returns `cancelled` with the reject option, and the agent reports that the action was refused. Without `questions_surface` or `features.cards`, `RequestQuestion` reports that structured questions are unavailable. Without `features.files`, an outgoing file is refused and the person receives a delivery warning.

Declare every capability the adapter implements:

```json
{
  "driver": "messenger",
  "features": {"files": true, "cards": true, "steps": true, "commands": true, "stream": true, "reasoning": true, "edit": true, "typing": true, "measure": true},
  "permissions_surface": true,
  "questions_surface": true,
  "ask_timeout_ms": 300000
}
```

The adapter must also implement the matching Go interface: `FileAdapter`, `AskAdapter`, `EditAdapter`, `TypingAdapter`, `StepAdapter` or `MeasureAdapter`.

`channel.ask` and `channel.file` are operation names, not permission scopes. A messenger declares only the scopes it uses, typically `channels.serve`, `channels.deliver`, `blobs`, `kv` and `net.fetch`. An unknown scope is rejected at installation with the complete allowed list in the error.

## Cards use two operations

**`Ask` posts a card. `Client.Answer` answers it. Returning from `Ask` does not supply the person's choice.**

The flow is:

1. Coddy calls the adapter's `Ask` with an `ask_id`, text, options and timeout. The adapter posts the platform card and returns `nil`; the resulting `{"ok":true}` only acknowledges the post.
2. The host keeps the permission or question pending. The adapter continues its polling loop or webhook processing.
3. A button callback or a later text message arrives. The adapter calls `Client.Answer` with the same `ask_id` and the answering `peer`.
4. A timeout or cancellation calls `AskCancel` when the adapter implements `AskCancelAdapter`, allowing it to remove the keyboard.

```go
func (a *adapter) Ask(ctx context.Context, client *messenger.Client, request messenger.AskRequest) error {
    buttons := make([]Button, 0, len(request.Options))
    for _, option := range request.Options {
        buttons = append(buttons, Button{
            Text:    option.Label,
            Payload: "ask:" + request.AskID + ":" + option.ID,
        })
    }
    // postInlineKeyboard is the adapter's platform-specific send operation.
    return a.postInlineKeyboard(ctx, request.Conversation, request.Text, buttons)
}

func (a *adapter) onButton(ctx context.Context, client *messenger.Client, askID, choice string, peer messenger.Peer) error {
    return client.Answer(ctx, messenger.AskAnswer{
        AskID:  askID,
        Choice: choice,
        Peer:   peer,
    })
}

func (a *adapter) onCustomAnswer(ctx context.Context, client *messenger.Client, askID, text string, peer messenger.Peer) error {
    return client.Answer(ctx, messenger.AskAnswer{
        AskID: askID,
        Text:  text,
        Peer:  peer,
    })
}

func (a *adapter) AskCancel(ctx context.Context, client *messenger.Client, channel, askID string) error {
    return a.removeKeyboard(ctx, channel, askID)
}
```

`Client.Answer` fills in the channel id from the client. Permission cards require exactly one offered `Choice`. For multiple-choice questions, set `Choices` instead. The `peer` must identify the card's conversation and, when the original request has `user_id`, that exact user. Invalid or late answers do not close a valid pending card.

A synchronous result returned by a custom `channel.ask` ABI implementation is also only an acknowledgement. The host obtains the answer exclusively from `channel.answer`; an adapter that returns `{"choice":"allow"}` from `channel.ask` without calling `channel.answer` leaves the card waiting until it expires.

See the complete MAX implementation in [`messenger-extensions/max/adapter.go`](https://github.com/coddy-project/coddy-extentions/blob/main/messenger-extensions/max/adapter.go), including button callbacks, custom answers and keyboard cancellation.

## Steps and intermediate messages

Implement `StepAdapter` to receive normalized tool-call states through `channel.step`:

```go
func (a *adapter) Step(ctx context.Context, client *messenger.Client, request messenger.StepRequest) (messenger.StepResponse, error) {
    if request.MessageKey == "" {
        return a.postStepCard(ctx, request)
    }
    if err := a.editStepCard(ctx, request.MessageKey, request.Step); err != nil {
        return messenger.StepResponse{}, err
    }
    return messenger.StepResponse{MessageKey: request.MessageKey}, nil
}
```

`tool_call_id` identifies the card, `seq` orders its states and `message_key` links updates to the accepted platform message. Duplicate and older states are acknowledged without another send; a terminal state cannot regress. The host persists this relation in `channel-<channel>-steps.json`. The outbox keeps only the newest state of a call, and `/stop` settles unfinished calls as `cancelled`.

With `features.stream`, assistant text is buffered by `MessageID` and delivered after a tool boundary, a quiet interval or the end of the turn. The final answer contains only text not already delivered. With `features.reasoning`, reasoning chunks additionally arrive with `format: "reasoning"`; mark them explicitly on the platform and keep the feature disabled by default for user-facing messengers. Both capabilities are opt-in. UI-only `<coddy_file .../>` markers are stripped by the host before text measurement and delivery, so adapters do not need their own filter.

The MAX example implements step cards, in-place updates, paged details, a per-turn card budget and reasoning markers in [`messenger-extensions/max/steps.go`](https://github.com/coddy-project/coddy-extentions/blob/main/messenger-extensions/max/steps.go).

## Commands and session rebinding

Call `Client.Command` for a platform command instead of implementing built-ins in every adapter:

```go
result, err := client.Command(ctx, messenger.CommandRequest{
    Peer: peer,
    Message: messenger.CommandMessage{Key: incomingKey, Name: "resume", Arguments: query},
})
if err != nil {
    return err
}
```

`kind:"answer"` returns text for `channel.send`. `kind:"options"` includes `name` and `options`: render those buttons and call `Client.Command` again with the selected option id as `arguments`. When a command produces `kind:"prompt"`, the host enqueues it with the key `<message.key>:prompt` and immediately returns `kind:"answer"` with empty text. Return to polling or callback handling; the host delivers the streamed and final answer through the usual backend operations, so permission and question callbacks can arrive while that turn is waiting.

For a command the adapter handles itself, call `Client.Admitted(ctx, peer)` first. Reply only when it returns `true, nil`. The `channel.admitted` host operation uses `channels.serve` and takes `channel` and `peer`. It checks access without creating a session or starting a turn. Unknown names sent to `Client.Command` can start a model turn.

The host answers `/help` and `/start` locally. See [channel settings](../../docs/features/messenger-extensions.md#commands-and-session-rebinding) for reply templates and `resume_all` access. Other built-ins are `/clear`, `/resume`, `/history`, `/context`, `/model`, `/mcp` and `/goal`; existing settings commands use the ordinary parser. `/stop` remains on the immediate adapter path. `contributes.commands` uses `message`, `prompt` and `mode` through the same dispatcher.

For `/resume` lists, set `message.page_size` to 1–100 to enable pagination. `message.page` is zero-based and defaults to 0. The host rechecks the caller's current access on each request, then clamps an oversized page to the last available page. A paginated options result reports `page`, `pages` and `total` (the current page, page count and total number of options). An omitted `page` in the result means 0. Without `page_size`, the host keeps the legacy limit of 100 options.

For navigation, send `/resume` with the requested page, the page size and empty `arguments`. Never replay a nonempty search query for navigation: the host may find a single match and select it. In groups, `/resume` uses session IDs only, including option labels, and does not look up titles. `/context` shows the session ID instead of the title.

Administrators can still request history explicitly, including in groups. Pass the selected `SessionID` as the `Arguments` of `history`. Read `result.History.Lines` for a preview (up to 15 messages, newest first). Append a space and a zero-based page number to the id for `History.Text`, `Page`, `Pages` and `HasMore`. Check for a nil `History` before rendering. Always send the peer who clicked the button so the host can recheck access.

`/clear` creates a new session without deleting the old one. `/resume` rebinds the conversation without moving history. Bindings persist in `channel-<channel>-sessions.json` and cannot change during an active turn. Contributed commands, `/model`, `/mcp`, `/history`, `/resume` and `/clear` require an administrator from the host-side `extensions.channels` policy; `Peer.is_admin` is not an authorization decision.

`Client.Admins` returns the current administrator ids from that policy and follows config reloads. In groups, host-side `access: admins` restricts prompts to administrators, while `users` adds an allowlist. Non-admins have read-only workspace access in both direct and group conversations. For groups and non-admins, permission requests go to every administrator's direct conversation and the first answer cancels the rest, even when question cards are disabled for the group. `require_workspace` refuses groups without an effective workspace.

## Blob responses use a data envelope

On the ABI wire, a successful host call carries its result inside `data`. For example, `blob.create` answers:

```json
{"data":{"handle":"blob_0123456789abcdef0123456789abcdef"}}
```

Read `handle` from `data`, not from the top level. The Go SDK unwraps this envelope, so `Client.CreateBlob` returns the handle string directly. The same rule applies to the other blob calls.

## Related contracts

- [`docs/features/extensions.md`](../../docs/features/extensions.md) - the complete channel and manifest contract.
- [`messenger-extensions/README.md`](https://github.com/coddy-project/coddy-extentions/blob/main/messenger-extensions/README.md) - building and installing independent packages.
- `Client.Deliver` - incoming messages; `Async: true` acknowledges admission to an in-memory queue, not durable delivery. A restart loses queued work and recent deduplication keys.
- Return `&messenger.Failure{Transient: true}` for retryable errors. The SDK treats host `network_error` as transient and ordinary adapter errors as permanent. Set `Replayable` only if repeating an upload cannot duplicate it.
- `Client.Stop` - cancels the active turn. The host sends the visible acknowledgement itself and returns whether a turn was found. `Client.StopMessage` additionally supplies the incoming platform key for idempotent acknowledgements; `Client.StopWithResult` returns `stopped` and `queued` to the adapter.
- Text formats are `markdown`, `html`, `reasoning` and an empty string for plain text. The host normalizes `plain` to the empty value; an adapter must not pass an unknown format through to the platform.
- The host runtime cancels a long-running invocation and closes its WASM instance. Adapters that need graceful cleanup should wait on cancel-aware host calls such as `Client.Sleep`; `messenger.Cancel` is available for cancellation initiated inside the guest.
- `workspace` and `workspaces` - absolute paths only; a relative path is refused before session creation, and the directory must already exist.
- `Client.CreateBlob`, `Client.ReadBlob`, `Client.PublishBlob` - file bodies without large base64 payloads in guest memory.
