# Grok

Use an xAI Grok subscription as a model provider. Sign in with the Grok CLI. Coddy reads that login and sends it to the official Grok CLI proxy.

## Configuration

```yaml
providers:
  - name: grok
    type: grok
models:
  - model: grok/grok-4.7
    max_context_tokens: 256000
```

An empty `api_base` is `https://cli-chat-proxy.grok.com/v1`. A key from `api_key`, `api_key_command` or the row's `NAME_API_KEY` is sent as-is, and the CLI auth file is not opened. With no key, Coddy reads `~/.grok/auth.json` (or `CODDY_GROK_AUTH_FILE`) and sends that token only to `cli-chat-proxy.grok.com`. Another `api_base` needs an explicit key. `CODDY_GROK_BASE_URL` redirects every Grok row in the process, including where the CLI token may go; it is for a test stand.

Each request sends `x-grok-client-version`. The value is `CODDY_GROK_CLIENT_VERSION`, or the version `grok --version` prints. Coddy looks for `~/.grok/bin/grok` when that file exists, otherwise `grok` on `PATH`. `CODDY_GROK_BIN` names another program.

`user_agent` is ignored. The CLI context window for these models is 256000 tokens. Set `max_context_tokens` on the model row when that bound should apply.

## Sign-in

Sign in with the Grok CLI (`grok`). Coddy has no device login of its own for this provider. When the access token is inside 45 seconds of `expires_at`, Coddy refreshes it at the issuer recorded in the auth file and writes back `key`, `refresh_token` and `expires_at`. Other fields in the file stay. The Grok CLI does not take Coddy's refresh lock, so a refresh can still race the CLI.
