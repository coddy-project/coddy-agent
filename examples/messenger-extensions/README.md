# Messenger extensions

These are independent API 3 WASM packages. Coddy supplies session management,
long-lived service supervision, attachment storage, delivery retries, webhook
verification and daemon management. No platform is built into Coddy itself.

## Build

```bash
PYTHON=python examples/messenger-extensions/build.sh
```

The script creates one ZIP per platform under `build/messenger-extensions/`.
Each package contains only `manifest.json` and its own `backend.wasm` and can be
installed, enabled, replaced or removed independently of the others.

## Install from `config.yaml`

```yaml
extensions:
  packages:
    - path: ../build/messenger-extensions/max.zip
    - path: ../build/messenger-extensions/yandex.zip
    - path: ../build/messenger-extensions/vkteams.zip
    - path: ../build/messenger-extensions/viber.zip
    - path: ../build/messenger-extensions/express.zip
    - path: ../build/messenger-extensions/express-botx.zip
    - path: ../build/messenger-extensions/bitrix24.zip
```

Paths are relative to the configuration file. A package is enabled by default;
set `enabled: false` to install it disabled. An existing different digest is
never replaced automatically. Start or restart `coddy serve` after editing the
package list.

Secrets belong in `<home>/.env`, not in the ZIP or in `config.yaml`. The agent
can create a package and add it to this list through the normal configuration
transaction. The store approves only the exact digest installed by that
transaction.

## Platforms

| Package | Incoming | Outgoing | Required settings and secrets |
| --- | --- | --- | --- |
| `max` | Long polling `GET /updates` with a persistent marker | Text, quoted files, uploads with message-only retries, edit, typing and inline cards | `MAX_BOT_TOKEN`. Optional `base_url` and comma-separated `admin_ids`. |
| `yandex` | Long polling `messages/getUpdates` with a persistent offset | `sendText` with `payload_id`, `sendFile` multipart, `getFile`, typing | `YANDEX_OAUTH_TOKEN`. Optional `base_url` override. |
| `vkteams` | Long polling `events/get` with a persistent event id | `sendText` with `request-id`, `sendFile`, file download, chat actions | `VK_TEAMS_TOKEN`. Optional `base_url` override. |
| `viber` | Signed callback at `POST /coddy/channels/viber/main/webhook` | `send_message` text/picture/file, media download | `VIBER_AUTH_TOKEN`; `public_base_url` in the manifest must be the public HTTPS origin of this Coddy instance. Set that same callback URL in Viber. |
| `express` | Signed Bot API callback at `POST /coddy/channels/express/main/webhook` | Direct BotX token request and `notifications/direct`, including file bodies | `EXPRESS_SECRET_KEY`; set `base_url` and `bot_id` in the manifest. The webhook JWT audience is the bot id. |
| `express-botx` | No polling; use the native `express` package when direct Bot API callbacks are needed | `lavr/express-botx` `/healthz` and `/api/v1/send`, including file bodies | `EXPRESS_BOTX_API_KEY`; `service_url` in the manifest. |
| `bitrix24` | `imbot.v2.Event.get` in `fetch` mode with a persistent offset | `Chat.Message.send` and `File.upload` | `BITRIX_BOT_TOKEN` and `BITRIX_WEBHOOK_TOKEN`; set `base_url` to the incoming-webhook URL and `bot_id` in the manifest. |

The two eXpress variants cover different transports: `express` implements the
signed Bot API callback plus direct BotX calls, while `express-botx` delegates
outgoing delivery to the separate `lavr/express-botx` service.

## Files and HTTP APIs

The channel contract carries text, quoted attachments and files in both
directions. Agent files are collected from session assets and `share_file`
artifacts. Incoming files are saved with unique names under
`.coddy/messenger/<session-id>/` in the session workspace. Files larger than a
channel's declared limit are refused before upload.

The generic extension HTTP API accepts bodies up to 128 MiB. Large bodies are
passed to the guest as blob handles rather than base64. `net.fetch` also
supports `json_body` with host-side secret substitution and `json_blob`, which
streams a blob into one quoted `${BLOB_BASE64}` marker without holding the file
in guest memory.

`blob.publish` issues a short-lived public read capability. Viber uses it for
its URL-based file messages. The public origin is configured by the extension;
it is never inferred from an unverified request.

## Run as a daemon

Every channel runs inside the existing `coddy serve` supervisor:

```bash
coddy serve --daemon
coddy serve status
coddy serve restart
coddy serve stop
```

On Linux, `coddy serve install` installs and starts the systemd user service.
On Windows it registers the native Windows Service. A channel backend that
fails is restarted inside the worker after five seconds, and a failed worker is
restarted by the dispatcher.

## Implement another messenger

Use `sdk/messenger`. An extension implements `Serve` and `Send`; optional
interfaces add `SendFile`, `Webhook`, `Health`, `Edit`, `Typing`, `Ask` and
`Measure`. The host supplies polling/network calls, blob storage, idempotent
outgoing keys, retries, permission/question cards and session mirroring. A new
platform needs no Coddy core change: put its adapter beside a v3 manifest and
build it with the same command as these examples.

### Cards and files checklist

**Implementing `SendFile` or `Ask` does not enable the capability by itself.**
Set `features.files` for files, and set both `features.cards` and the relevant
`permissions_surface` or `questions_surface` for cards. Permission requests are
otherwise cancelled immediately, structured questions are unavailable, and an
outgoing file ends in a visible delivery warning.

**`Ask` only posts the card.** Its return value is an acknowledgement, not the
person's answer. Deliver the later button callback or custom text through
`Client.Answer`, which calls `channel.answer` with the same `ask_id` and `peer`.
The host waits for that separate operation until the answer or timeout. See
[`sdk/messenger/README.md`](../../sdk/messenger/README.md) for the complete
manifest and callback example.
