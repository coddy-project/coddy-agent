# Messenger extensions

API 3 messenger channels are independent WASM packages. Coddy supplies session
management, a long-lived service supervisor, file and retry handling, verified
webhooks and daemon operation. Platform adapters live in
[`messenger-extensions`](https://github.com/coddy-project/coddy-extentions/tree/main/messenger-extensions),
not in Coddy's core.

![Messenger extension lifecycle and delivery through the shared session manager](../assets/diagrams/extensions-v3-messenger.png)
*The extension owns its platform connection; the host owns sessions, turns, delivery limits and the persistent outbox.*

## Independent packages

| Package | Incoming transport | Outgoing transport |
| --- | --- | --- |
| `max` | `GET /updates` long polling with a persistent marker | Text, quoted files, uploads with message-only retries, edit, typing and inline cards |
| `yandex` | `messages/getUpdates` long polling with a persistent offset | `sendText` with `payload_id`, multipart `sendFile`, `getFile`, typing |
| `vkteams` | `events/get` long polling with a persistent event id | `sendText` with `request-id`, multipart `sendFile`, file download and chat actions |
| `viber` | Signed callback at `POST /coddy/channels/viber/main/webhook` | `send_message` text/picture/file, media download and `blob.publish` media URLs |
| `express` | Signed Bot API callback at `POST /coddy/channels/express/main/webhook` | Direct BotX token request and `notifications/direct` |
| `express-botx` | No polling; use `express` for a direct Bot API callback | `lavr/express-botx` `/healthz` and `/api/v1/send` |
| `bitrix24` | `imbot.v2.Event.get` in `fetch` mode with a persistent offset | `Chat.Message.send` and `File.upload` |
| `command-example` | No platform traffic | Custom `command-example-echo` (local answer) and `command-example-prompt` (normal session turn) |

The two eXpress variants are separate packages: `express` implements the signed
Bot API callback and direct BotX calls, and `express-botx` delegates outgoing
delivery to the separate `lavr/express-botx` HTTP service.

## Build and connect

Clone [`coddy-extentions`](https://github.com/coddy-project/coddy-extentions)
next to `coddy-agent`, then run from that checkout:

```bash
PYTHON=python messenger-extensions/build.sh
```

The script creates eight ZIPs under `build/messenger-extensions/`. Every ZIP
contains its own `manifest.json` and `backend.wasm`, so a platform can be
installed, enabled, upgraded or removed independently. Packages are up to 32
MiB compressed and 64 MiB expanded.

Declare packages in `config.yaml`:

```yaml
extensions:
  packages:
    - path: ../coddy-extentions/build/messenger-extensions/max.zip
    - path: ../coddy-extentions/build/messenger-extensions/yandex.zip
    - path: ../coddy-extentions/build/messenger-extensions/viber.zip
    - path: ../coddy-extentions/build/messenger-extensions/bitrix24.zip
    - path: ../coddy-extentions/build/messenger-extensions/command-example.zip
```

Paths are relative to the configuration file. Packages are enabled by default;
set `enabled: false` to install disabled. An existing different digest is never
replaced automatically. Restart `coddy serve` after changing this list. The
agent can create a package and register it through the ordinary configuration
transaction, which approves only the exact installed digest. The same package
list is editable in **Settings → Extensions**, beside the installed catalog:

![Extension package paths and the installed catalog in Settings](../assets/messenger-extensions/extension-packages-dark-1280.png)
*Two configured packages: Yandex enabled and Viber installed disabled.*

Secrets belong in `<home>/.env`: `MAX_BOT_TOKEN`, `YANDEX_OAUTH_TOKEN`, `VK_TEAMS_TOKEN`,
`VIBER_AUTH_TOKEN`, `EXPRESS_SECRET_KEY`, `EXPRESS_BOTX_API_KEY`,
`BITRIX_BOT_TOKEN` and `BITRIX_WEBHOOK_TOKEN`. The extension manifest names only
the environment variable; the host substitutes the value without directly exposing it to the guest. A remote
service can still reflect it in a response body, which reaches the guest unchanged.
Use trusted endpoints and TLS to protect secrets in transit.

## Files and conversations

Incoming and quoted attachments are checked against channel limits before
reading. They are saved with unique names under `.coddy/messenger/<session-id>/`
in the session workspace. Images reach the model as image inputs, including
images from a replied-to message. Other documents receive a safe path in the
prompt. Agent files are collected from tool images, generated images and
`share_file` artifacts. Within a turn the host sends each path once. If a tool
image and an artifact have different paths, the host sends one copy when their
names, sizes and SHA-256 digests match. A failed upload shows a warning.

`workspace` and `workspaces` are optional workspace promises for the whole
channel or a particular group. The path must be absolute; a relative path is
refused before session creation. A promised directory must exist, and a resumed
session in another directory is refused with both paths named. Sender identity
is passed as untrusted turn context. A permission or structured question can be
sent with `channel.ask` when `permissions_surface` or `questions_surface` is
enabled; `channel.answer` binds the answer to the right conversation and user
and enforces its timeout.

Permission cards show the call title or tool name, followed by the first
nonempty text block from the permission prompt. This can be the rationale,
arguments or an HTTP request. An ellipsis after 1,200 characters marks a
truncated preview. For a group request, administrators receive the details
in direct messages even when the group hides steps and cards. The group
receives only the approval notice.

The host splits rendered UTF-16 text, applies per-channel and per-conversation
rates, retries transient failures with the same idempotency key and persists
unsent text and immutable file snapshots in the outbox. `async:true` lets a
webhook return `accepted` before the turn runs. The bounded inbox is in memory,
so a restart can lose an accepted turn; the outgoing outbox is separate. `channel.stop` cancels the
active turn, and the mirror sends a final answer started in another surface
once, after a settling window.

## Tool steps and intermediate messages

With `features.steps`, `channel.step` carries normalized tool-call states. `tool_call_id` identifies the card, `seq` orders updates and `message_key` links them to the accepted platform message. The host persists the relation in `channel-<channel>-steps.json`, acknowledges duplicates without another send and keeps only the newest state in the outbox. Terminal states cannot regress, and `/stop` settles unfinished calls.

When a group hides tool steps (`presentation.steps: false`), the first failed call in a turn triggers one plain `channel.send` notice, even with `cards: false`. The host sends only `tool_failure_text`. Tool names, commands, paths and error output stay out of the notice. With steps visible the failure appears on the card. The separate `approval_requested_text` tells the chat when a request goes to administrators for approval.

With `features.stream`, intermediate assistant text is buffered by `MessageID` and sent after a tool boundary, 700 ms of quiet or the end of the turn. `features.reasoning` additionally allows reasoning chunks with the `reasoning` format. The final answer contains only text not already delivered. The MAX package implements in-place step cards, paged details, a 12-card turn budget and explicit reasoning markers.

Follow-up work for scheduler and background notices is tracked in [#842](https://github.com/coddy-project/coddy-agent/issues/842).

## Commands and session rebinding

Enable `features.commands` and grant `channels.commands` to use `channel.command`. The host checks access and answers `/help` and `/start` without calling the model. Unknown commands can start a turn. Before answering an adapter-local command, call `Client.Admitted(ctx, peer)` in the Go SDK or pass `channel` and `peer` to `channel.admitted` with the `channels.serve` scope. Reply only on `admitted:true`. The check creates no session. When the host refuses an operation for a missing grant, it logs a WARN with the extension id and operation name.

`/context` shows the session title, model, context window and token usage in direct chats. In groups it shows the session id instead of the title; the id also stands in for a missing title in direct chats. `/goal` starts a turn. Only administrators can use `/clear`, `/resume`, `/history`, `/model` and `/mcp`. `/clear` starts a new session and keeps the old history. For `kind:"options"`, display the menu and send the selected id in the next `channel.command` call.

`/history <session_id>` returns up to the last 15 user and assistant messages, newest first, with each message capped at 3,500 UTF-16 units. For example, after `/resume`, pass its `session_id` to `channel.command` with `name: "history"`. The response includes `history.title`, `total`, `lines` (role, timestamp when available and text) and `has_more`. The last field also reports a truncated message or additional preview text omitted from the plain-text `Text` fallback. Tool output and reasoning stay private.

Use `/history <session_id> 0` for the first page. The host returns `history.page`, `pages`, `text` and `has_more`. Each page holds up to 3,500 UTF-16 units. Only messages longer than a page are split. Reading leaves the current session unchanged. The host checks administrator rights, session access and workspace restrictions on every request. An explicit `/history` request publishes the session title and history in the chat. Everyone in a group can read them.

By default `/resume` lists only this chat's sessions. To allow access to all server sessions, list the administrators in `resume_all`. Here Alice can browse all sessions in direct messages and Bob can do so in the `team` group. **Everyone in a group can see the bot's replies, including a title and history requested with `/history`.**

```yaml
extensions:
  channels:
    max/prod:
      admins: ["alice", "bob"]
      resume_all: ["alice"]
      chats:
        team:
          access: admins
          resume_all: ["bob"]
```

The menu labels each session by source. In direct chats, `/resume` shows titles in the menu and confirmation and accepts an id, id prefix or part of a title as a search query. In groups, it hides all titles, shows ids in the menu and confirmation, and searches only by id or id prefix. When `workspace` or `workspaces` promises a directory, the menu includes only sessions in that directory. The host searches the full accessible list. Without `message.page_size`, it returns at most 100 options; `resume_limit_text` asks the user to narrow a longer list.

For paginated `/resume` calls, set `message.page_size` to 1-100 and `message.page` to a zero-based page number. The response includes `page` (0 when omitted), `pages` and `total`. If the requested page is no longer available, the host returns the last page. It checks access on every request. MAX shows up to 10 options per page without an overall 100-result limit. Search queries are not repeated across pages; when a search has more than 10 matches, refine it. The host saves the selection in `channel-<channel>-sessions.json` and checks access on each use. The host rechecks the current workspace promise whenever a command opens a saved selection or mirrors an answer. Other participants continue in the chat's own session. The host refuses to switch to a different session if a turn is running there or its workspace differs from the one configured for the channel or group. Admitted non-administrators can ask questions and read within the workspace.

During a turn, you can start a new session with `/clear` or switch to another session with `/resume`. The turn continues in the previous session. Coddy stops sending its tool updates, streamed text, notices and final answer to the chat. If you send a message to a busy session, Coddy replies with `session_busy_text`.

Set reply text in the channel's `settings` in `manifest.json`. For example, `"context_header_template": "Context for {title}"`. Blank values keep the English defaults. `/start` defaults to the `/help` text.

| Reply | Keys and placeholders |
| --- | --- |
| `/help`, `/start` | `help_text`, `start_text` |
| `/clear`, `/stop` | `clear_text`, `stop_text`, `stop_idle_text` |
| Tool failure and approval notices | `tool_failure_text`, `approval_requested_text` |
| `/history` | `history_usage_text`, `history_unavailable_text`, `history_empty_text`, `history_user_text`, `history_assistant_text` |
| `/resume` | `resume_choose_text`, `resume_empty_text`, `resume_limit_text`, `resume_busy_text`, `resume_denied_text`, `resume_missing_template` (`{query}`), `resumed_template` (`{title}`), `resume_workspace_template` (`{actual}`, `{expected}`) |
| Source | `resume_label_template` (`{source}`, `{title}`), `resume_here_text`, `resume_web_text`, `resume_local_text` |
| `/context` | `context_header_template` (`{title}`), `context_model_template` (`{model}`), `context_window_template` (`{tokens}`), `context_empty_text`, `context_row_template` (`{label}`, `{tokens}`), `context_total_template` (`{tokens}`) |
| Rows | `context_conversation_text`, `context_system_prompt_text`, `context_tools_text`, `context_rules_text`, `context_skills_text`, `context_mcp_text`, `context_subagents_text` |
| `/model` | `model_choose_text`, `model_empty_text`, `model_switched_template` (`{model}`) |
| `/mcp` | `mcp_header_text`, `mcp_usage_text`, `mcp_enabled_text`, `mcp_disabled_text`, `mcp_switched_template` (`{name}`, `{status}`) |
| Errors | `command_error_text`, `message_error_text`, `session_busy_text`, `admin_required_text`, `mode_admin_required_text`, `chat_denied_text`, `user_denied_text`, `group_user_denied_text` |

All contributed commands require a host-policy administrator. Custom commands use `contributes.commands`: `message` answers locally, `prompt` uses the normal session turn and `mode` changes the session mode. MAX renders model and resume choices as inline buttons.

## Public webhooks and file APIs

`webhook` declares generic `hmac-sha256` or `jwt-hs256` verification, the header
and the environment secret. The host verifies the request before calling the
guest. HMAC signs the raw body, while a JWT bearer token does not sign the body.
Use TLS to protect webhook requests in transit. `GET /coddy/extensions/<id>/blobs/<token>` serves a short-lived public
blob capability from `blob.publish`; the token expires, and the file remains
available to the platform until then. Viber uses this for URL attachments.

The extension HTTP API accepts inline base64 bodies up to 2 MiB on API 2 and up to 128 MiB on API 3, with large v3 bodies passed as blob handles. Webhook bodies are capped at 2 MiB. `json_body` substitutes declared secrets with JSON-aware escaping in a JSON template.
`json_blob` streams a blob into one quoted `${BLOB_BASE64}` marker without
holding the file in guest memory. `crypto.hmac` signs with a declared
environment secret without exposing it.

## Run as a daemon

All channels run in the existing supervisor:

```bash
coddy serve --daemon
coddy serve status
coddy serve restart
coddy serve stop
```

On Linux, `coddy serve install` installs and starts the systemd user service.
On Windows it registers the native Windows Service. A failed backend restarts
inside the worker after five seconds; a failed worker is replaced by the
dispatcher. See [Running Coddy as a daemon](../operate/serve.md).

## Implement another messenger

Use `sdk/messenger`. Implement `Serve` and `Send`; add `SendFile`, `Webhook`,
`Health`, `Edit`, `Typing`, `Ask` or `Measure` only when the platform supports
them. Generic adapter errors are permanent unless a `Failure` has `Transient: true`;
the SDK marks host `network_error` failures transient. Card support needs `features.cards: true` together with
`permissions_surface: true` or `questions_surface: true` in the manifest. The SDK has no platform endpoints. A new adapter needs no Coddy core
change: put it beside a v3 manifest and build it with the same command as the
examples. The package contracts and tests in the companion
[`messenger-extensions`](https://github.com/coddy-project/coddy-extentions/tree/main/messenger-extensions)
repository show polling, signed callbacks, token refresh, multipart uploads, JSON blobs,
idempotency and file downloads.
