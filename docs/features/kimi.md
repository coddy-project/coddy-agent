# Kimi

Connect Kimi Code to Coddy with an API key or subscription sign-in. To connect Kimi Platform, use a Kimi Platform API key.

![Kimi Code in the provider picker](../assets/web-ui/kimi-onboarding-dark-1280.png)

*Selecting Kimi defaults to Kimi Code on kimi.ai.*

![Kimi Platform in the provider picker on a phone](../assets/web-ui/kimi-onboarding-platform-dark-390.png)

*Platform mode asks for an API key.*

## Configuration

In a `type: kimi` provider configuration, `mode` selects the service. Coddy defaults to `subscription` for Kimi Code. Choose `platform` for Kimi Platform with an API key. The default region is `global`. Set `region: china` for mainland China. Configure model entries separately.

```yaml
providers:
  - name: kimi
    type: kimi
    mode: subscription
    region: global
```

For Kimi Platform, set `mode: platform`. In either mode, set `api_key`, `api_key_command` or the provider's `NAME_API_KEY` environment variable. Use a key issued for the service you selected: Kimi Code and Kimi Platform API keys are not interchangeable. In Kimi Code mode, an API key takes precedence over account credentials stored by Coddy or Kimi CLI. Subscription mode rejects `api_base`.

| Region | Kimi Code authorization | Kimi Code API | Platform API |
| --- | --- | --- | --- |
| `global` | `https://auth.kimi.ai` | `https://api.kimi.ai/coding/v1` | `https://api.moonshot.ai/v1` |
| `china` | `https://auth.kimi.com` | `https://api.kimi.com/coding/v1` | `https://api.moonshot.cn/v1` |

The model catalog carries a protocol for each model. For subscription models, Coddy supports Kimi, Anthropic and OpenAI Responses transports; Platform inference currently accepts the Kimi protocol only. Catalog metadata is tied to the model, mode and region. A protocol mismatch requires validation rather than silently changing the transport.

Kimi Code accepts only temperature 1 and refuses any other value with HTTP 400, whatever the model. Coddy therefore leaves a `temperature` written on a `models[]` row out of a subscription request. A temperature an API client sends on the request itself still reaches the endpoint, which refuses it unless it is 1. Platform is the Moonshot API, which takes the parameter, so a configured temperature reaches it.

## Sign-in and CLI fallback

To use a Kimi Code subscription instead of an API key, sign in with an OAuth device code. Run `coddy providers login kimi` or sign in from the provider form. Follow the verification link and enter the displayed code. Coddy stores the OAuth credentials after a successful sign-in. If you haven't saved the provider in the web UI yet, save the settings after signing in so the provider keeps its identity. Kimi Platform uses an API key and does not use this flow.

Signing out of Kimi Code in Coddy removes only the managed OAuth credential for the selected region. Coddy continues to use any API key configured for that provider.

When no API key or Coddy-managed credential exists, an eligible subscription row can read a Kimi CLI access token for the selected region. The eligible row is the only Kimi row, or the row named `kimi` when several exist. An invalid or uncertain managed credential does not fall back to the CLI account. Coddy reads the CLI credential without refreshing, modifying or deleting it. If the token expires or the server rejects it with HTTP 401, renew the login in Kimi CLI or sign in through Coddy. A token whose expiry is unknown is tried until the server rejects it. When CLI is the only source, sign out from Kimi CLI itself.

The CLI credential directory is `KIMI_CODE_HOME`, or `~/.kimi-code` when unset. The global and China credentials occupy separate files under its `credentials` directory.

When a model request uses OAuth credentials stored by Coddy, Coddy sends the device ID it saved at sign-in. With a CLI token it reads `device_id` from the CLI directory. With an API key, or if the CLI file is missing or invalid, Coddy uses its own process-local ID and leaves CLI files alone.

## Streamed tool calls

If a Kimi Chat Completions response omits the ID of an otherwise valid tool call, Coddy assigns one and keeps it with the result. If a call has no name or its arguments are not a JSON object, the agent runs none of the calls in that response. It can ask the model once to send a valid call, within the turn's step limit. If that fails again, the error identifies the call by its stream index and reports the finish reason and argument size without printing the arguments. An invalid tool call does not require signing in again.

When Kimi stops at its output limit, Coddy withholds the last announced tool call even if its arguments parse. For example, a `write` call may contain less file content than the model intended. Earlier complete calls can run; the agent asks the model to split the unfinished work into smaller calls.

## Usage and proxy

Subscription usage has four independent windows when the server supplies them: five hours, seven days, monthly total and monthly code. A missing window remains unknown. Booster wallet data is omitted; it is not displayed as a ruble balance. Platform mode does not provide subscription usage.

Provider requests use `providers[].proxy`, including device authorization, polling, refresh, model discovery, inference and usage. Omit it to inherit the process proxy, set `none` for a direct connection, or supply a proxy URL.

## Credential safety

Managed credentials are stored outside `config.yaml` under `$CODDY_HOME/providers/kimi-identities/<identity>/`, with separate region files. On Unix the files have owner-only permissions; on Windows they inherit the store directory's ACL. The non-secret identity in the provider row keeps a deleted and recreated row from inheriting the old managed login. Discarding an unsaved draft can leave an unused identity directory; inspect the configured identities and active drafts before removing one yourself. Coddy does not delete these directories automatically. Treat the credential directories as secrets. Subscription destinations are constrained to the selected region; do not send OAuth tokens to a Kimi Platform endpoint.

If you cancel a request after Coddy has started rotating managed tokens, Coddy lets that one OAuth exchange finish within its 30-second timeout and stores any new tokens it receives. If the response is lost or the outcome is uncertain, Coddy does not retry the exchange. Sign in again. If the OAuth server explicitly rejects a refresh with `temporarily_unavailable`, retry later with the same login. Token updates from different processes use a shared lock. Windows does not guarantee that a directory change survives sudden power loss.
