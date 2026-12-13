# Grok

The `grok` provider uses OpenAI Chat Completions to reach the Grok CLI proxy. You need a key the proxy accepts or a compatible xAI login in the Grok CLI.

## Configuration

```yaml
providers:
  - name: grok
    type: grok
models:
  - model: grok/grok-4.7
    max_context_tokens: 256000
```

The default endpoint is `https://cli-chat-proxy.grok.com/v1`. Set a key for any other `api_base`. If `api_key`, `api_key_command` or `NAME_API_KEY` supplies a key, Coddy skips the CLI file. Coddy stops a redirect that changes the scheme, host or port.

Coddy sets `x-grok-client-version` from `CODDY_GROK_CLIENT_VERSION` or runs `grok --version`. It uses `CODDY_GROK_BIN` if set, then `~/.grok/bin/grok` if present, otherwise `grok` on `PATH`. Coddy ignores `user_agent`. Replace the example model and context limit with a model from `grok models` and its limit.

## Sign-in

Run `grok login` and check the result with `grok whoami`. Signing in does not guarantee your plan includes the model. If several rows use `type: grok`, only the row named `grok` can use the CLI login.

Coddy expects exactly one matching account in `~/.grok/auth.json` or `CODDY_GROK_AUTH_FILE`, with `oidc_issuer` set to `https://auth.x.ai`, a `key` and an `expires_at` timestamp. Coddy does not send Cursor tokens to xAI. Use a regular file of at most 1 MiB, accessible only to its owner on Unix.

On the first request within 45 seconds of expiry or later, Coddy uses `oidc_client_id` and `refresh_token` to refresh at `https://auth.x.ai/oauth2/token`. If either field is missing, run `grok login` again. Coddy updates `key`, `expires_at` and, if the server rotates it, `refresh_token`. Avoid changing accounts in the CLI during refresh. Only Coddy processes share the lock.

## Grok Build over ACP

If Grok Build uses a Cursor profile, let the CLI handle authentication. With Grok Build 2.0.13 you can run the [agent over ACP](acp-provider.md) in a separate process without the shared leader:

```yaml
providers:
  - name: grok-acp
    type: acp
    acp:
      command: grok
      args: [agent, --no-leader, stdio]
      permissions: deny
models:
  - model: grok-acp/grok-4.7
```

Grok Build runs its own tools instead of Coddy's. `permissions: deny` rejects permission requests Grok Build sends to Coddy. It cannot block actions the agent takes without asking. If you need a proxy, set `proxy` alongside `type` on the provider row.
