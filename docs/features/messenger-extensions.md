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
`share_file` artifacts, and are delivered by the backend. A failed upload has a
visible warning instead of silence.

`workspace` and `workspaces` are optional workspace promises for the whole
channel or a particular group. The path must be absolute; a relative path is
refused before session creation. A promised directory must exist, and a resumed
session in another directory is refused with both paths named. Sender identity
is passed as untrusted turn context. A permission or structured question can be
sent with `channel.ask` when `permissions_surface` or `questions_surface` is
enabled; `channel.answer` binds the answer to the right conversation and user
and enforces its timeout.

The host splits rendered UTF-16 text, applies per-channel and per-conversation
rates, retries transient failures with the same idempotency key and persists
unsent text and immutable file snapshots in the outbox. `async:true` lets a
webhook return `accepted` before the turn runs. The bounded inbox is in memory,
so a restart can lose an accepted turn; the outgoing outbox is separate. `channel.stop` cancels the
active turn, and the mirror sends a final answer started in another surface
once, after a settling window.

## Tool steps and intermediate messages

With `features.steps`, `channel.step` carries normalized tool-call states. `tool_call_id` identifies the card, `seq` orders updates and `message_key` links them to the accepted platform message. The host persists the relation in `channel-<channel>-steps.json`, acknowledges duplicates without another send and keeps only the newest state in the outbox. Terminal states cannot regress, and `/stop` settles unfinished calls.

With `features.stream`, intermediate assistant text is buffered by `MessageID` and sent after a tool boundary, 700 ms of quiet or the end of the turn. `features.reasoning` additionally allows reasoning chunks with the `reasoning` format. The final answer contains only text not already delivered. The MAX package implements in-place step cards, paged details, a 12-card turn budget and explicit reasoning markers.

Follow-up work for scheduler and background notices is tracked in [#842](https://github.com/coddy-project/coddy-agent/issues/842).

## Commands and session rebinding

With `features.commands` and the `channels.commands` scope, `channel.command` runs `/clear`, `/resume`, `/context`, `/model`, `/mcp`, `/goal`, settings commands and `contributes.commands` through the shared session manager. `kind:"options"` describes a menu with the command `name` and option ids; the adapter returns the selection through another `channel.command`. Ordinary answers use the shared outbox.

`/clear` creates a new session without deleting the old one. `/resume` binds the conversation to one of its previously bound sessions without moving history or exposing sessions of other chats and surfaces. The mapping persists in `channel-<channel>-sessions.json`, and switching is refused during an active turn. `/model`, `/mcp`, `/resume` and `/clear` require an administrator from the host-side `extensions.channels` policy; chat access and per-group absolute workspaces are configured there as well.
Admitted non-administrators in direct chats and groups have workspace-restricted
read tools and questions.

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
