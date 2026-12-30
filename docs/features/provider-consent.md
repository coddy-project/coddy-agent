# Consent to share data with providers

An app that embeds Coddy can require consent before the first provider request, including sign-in and model discovery. Ordinary Coddy installations have no extra prompt. A YAML edit, a remote server or an extension cannot install or replace the host's Go callback.

![How the host decision controls each provider dispatch](../assets/diagrams/provider-consent.png)

## Install the policy

Import `github.com/EvilFreelancer/coddy-agent/sdk/providerconsent` and `sync/atomic`. Call `Install` once before starting Coddy, including any startup probes. Abort startup on error. Use separate processes for independent hosts. This example allows HTTP requests to one exact origin and denies the provider command classes listed below.

```go
var approved atomic.Bool
err := providerconsent.Install(func(r providerconsent.Recipient) bool {
    return r.Kind == providerconsent.HTTP &&
        r.Origin == "https://models.example.org" && approved.Load()
})
if err != nil {
    return err
}
```

The host owns the notice, the local controls and the private record. Keep the callback fast and safe for concurrent calls. Do not prompt from the callback. Bind acceptance to the host, the disclosed recipients and the notice version. Start with `false`. Restore `true` only for an exact match. Ask again if the recipients or notice change. A missing, unreadable or ambiguous record grants nothing.

Save acceptance before setting `approved` to `true`. On withdrawal set it to `false` **before** writing. Serialize changes. If saving fails, keep blocking, report the unsaved decision and offer to retry the write. Reading the record does not retry a failed write. To survive a restart, persist a pending refusal before replacing the old receipt. If storage rejects every write, warn that the previous acceptance may return after restart.

Keep the notice, retry, withdrawal and turn cancellation controls available offline. Use a native bridge or an authenticated local endpoint pinned to the app's origin. Never send that endpoint through the selected [remote environment](../operate/remote.md) or follow a redirect. Coddy adds no consent route to its public API.

## What the callback covers

| Recipient | When Coddy asks |
| --- | --- |
| `HTTP` | Each provider `RoundTrip`, including redirects, retries, device login, token refresh and revocation, catalogs, context windows, usage and streaming. Also before the Devin and NeuralDeep browser login handoff. |
| `ACP` | Before starting an [ACP provider](acp-provider.md) or Cursor agent and before writing to it, including prompts and tool replies. Session cancellation and close stay available. |
| `CredentialHelper`, `CursorCLI`, `GrokCLI`, `PiCLI` | Before running `api_key_command`, Cursor account or model commands, the Grok version probe or the Pi token helper. |

HTTP recipients contain only the scheme, host and explicit port. An exact match distinguishes `https://models.example.org` from `https://models.example.org:443`. Sign-in and usage can go to different origins from the model. The same check covers images, command checks, compaction, prompt suggestions, session titles, goal reviews, subagents and scheduled turns. It does not change the prompt or the provider's proxy. A transport's internal recovery within one admitted `RoundTrip` belongs to that request.

Each command class covers all configured executables of that kind. Deny the class if the host cannot trust them. Coddy cannot police a child process or a browser after handing it work. Set separate policies for proxies, TLS, tools, MCP, extensions and remote connections.

## After withdrawal

An admitted request or stream may finish. The next covered send fails with `providerconsent.ErrDenied` at dispatch, even on an existing client. Withdrawal does not empty the [queue](message-queue.md), reject pending permissions or stop a running tool. Remove unwanted messages. To stop the turn, use `POST /coddy/sessions/{id}/cancel` on the server running it. For ACP, cancel rather than relying on a local refusal. The policy blocks even a negative permission reply, so the child may still be waiting. Local withdrawal cannot recall sent data, stop a remote turn, disconnect a remote or revoke credentials at the issuer.
