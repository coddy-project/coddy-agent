# Coddy embedded UI specification

Choose [Project](../features/workspace-groups.md) to work with multiple folders in a new chat. After you edit a project, each of its chats picks up the changes before its next prompt.

This page captures the original UI requirements and the intended end state. It is a functional spec and a design contract, with a screenshot of each surface next to the section that specifies it. The visual tokens and component contracts are in [DESIGN.md](../../DESIGN.md).

https://github.com/user-attachments/assets/604d01bb-b730-4ca5-9955-a7a593891054

*A two-minute recording of the web UI on 1.3.0: the model picker, a picture read by the model, a `/goal` that moves the work into a git worktree and that a supervisor confirms, the edits window with the patch of each file, the Files window, and a `/commit` skill from the slash menu. The file is in the repository as [web-ui.mp4](../assets/video/web-ui.mp4).*

## Constraints

- UI ships as static assets embedded into the `coddy` binary (build tag `http`).
- Runtime has no auth and no API key checks for the UI.
- UI must work over the same origin as `coddy serve`.
- UI localization is registry-driven; English is the default and **Russian (RU)** ships today, selectable from **Settings → Appearance → Language** (see below).
- Favicon matches [coddy.dev](https://coddy.dev/) (**`/coddy-favicon.svg`**, same mark as **`docs/assets/coddy-logo-mark-flat.svg`**, plus PNG/ICO fallbacks embedded with the SPA).

## Appearance (theme + language)

![Settings, Appearance tab: the theme swatches and the language picker](../assets/screenshot-fullhd-settings-appearance.png)

*Settings, Appearance tab: the theme swatches and the language picker*

![The simplified mode: Settings over a chat, the panels in solid colours, with no shadows or blur](../assets/web-ui/simple-mode-setting-dark-1280.png)

*The simplified mode: Settings over a chat, the panels in solid colours, with no shadows or blur*

![The Russian dictionary applied to the conversation: the chat header, the tool rows and the composer](../assets/localization-ru-wide.png)

*The Russian dictionary applied to the conversation: the chat header, the tool rows and the composer*

- **Default:** Coddy System (`coddy-system`), a dark midnight blue (`#09091c`) theme with lavender and dawn peach accents, unless a cookie or deployment default selects another theme; language resolves from **`navigator.language`** (RU if Russian, else EN).
- **Theme cookie:** **`coddy_ui_theme`** with the nine built-in theme ids (**`coddy-system`**, **`dark`**, **`light`**, **`midnight`**, **`solarized-dark`**, **`monokai`**, **`nord`**, **`rose-pine`**, **`neuraldeep`**) or an extension id **`ext:<owner>/<theme>`** (path **`/`**, **`SameSite=Lax`**, 1-year `Max-Age`).
- **Theme picker:** **Settings** (**`#/settings`**) → **Appearance** → theme swatch grid (**`data-testid="theme-swatch-<id>"`** inside **`appearance-theme-picker`**). Extension `themes[]` manifests add swatches beside the built-ins. Selection applies immediately and is client-side only (no config save); removing the selected extension theme falls back to Coddy System (`coddy-system`).
- **Deployment defaults:** **`CODDY_UI_THEME`** names the theme a browser without the cookie opens on, and **`CODDY_UI_WALLPAPER`** a file of the server's wallpaper gallery shown until the person picks a background; both travel in **`GET /coddy/info`** and apply only while the browser has made no choice of its own.
- **Simplified mode:** a switch under the theme grid (**`data-testid="appearance-simple-switch"`**) for a slow machine: solid-colour panels in every theme, with no shadows, blur, decorative gradients or animation. A selected wallpaper stays visible with its dimming. The (i) beside it says what it turns off. The choice is the cookie **`coddy_ui_simple`**, client-side only like the theme, and it applies before the first paint. The changing word on the start screen follows the theme accent in normal and simplified mode.
- **Wallpaper:** below the simplified-mode switch and above the language picker (**`data-testid="appearance-wallpaper"`**): two built-in space scenes and a compact server gallery with upload and delete controls; this browser remembers its selected background and dimming ([Wallpaper](#wallpaper)).
- **Language picker:** one native select **under the wallpaper block** (**`data-testid="appearance-language-select"`**) with **Auto** (resolves from **`navigator.language`**, stores no cookie) followed by every locale registered in **`locales.ts`**. The current registry renders **English** and **Русский**; changing the select applies the locale immediately.
- **Notifications:** below the language picker, turn on system notifications, [notification sounds](#notifications) and chat status on the tab icon independently.
- **Language cookie:** **`coddy_ui_lang`** stores a registered locale id (currently **`en`** or **`ru`**), with the same flags as the theme cookie. Choosing **Auto** clears it. Resolution order on load: **`?lang=<registered-id>`** in the URL (also persisted to the cookie) > cookie > **`navigator.language`**. Switching sets **`document.documentElement.lang`** and re-renders without a reload. The documentation follows it: the reader asks for its pages in that language (**`lang=`** on **`/coddy/docs*`**) and every turn names it (**`metadata.lang`**), so the agent reads and attaches Coddy's documentation in it too ([Built-in documentation](../features/built-in-docs.md#languages)). Nothing is written to the config.
- **i18n engine:** **`external/ui/src/ui/i18n/`** (**`translate`/`t`**, locale store, **`I18nProvider`** + **`useT()`**). **`locales.ts`** is the single registry for supported ids, picker labels, and dictionaries; picker generation, locale validation, bootstrap, and parity tests derive from it. **`main.tsx`** wraps the app plus shared confirmation provider in **`I18nProvider`**. **`useT()` falls back to `translate` outside a provider**, so components render in tests without wrapping; default-English values match the former hardcoded literals exactly.
- **Locale maintenance:** adding a locale requires its dictionary plus one **`locales.ts`** entry. Every registered dictionary must add or change the same key and interpolation tokens in one patch; **`messagesParity.test.ts`** enforces both.
- **Plural copy:** counted strings use **`translatePlural`** / **`tp(key, count)`** with one dictionary entry per CLDR category (**`key.one`**, **`key.few`**, **`key.many`**, **`key.other`**), so Russian declines the noun by the number instead of falling back to one form. Each locale must supply exactly the categories its own **`Intl.PluralRules`** produces; the parity test derives that set per locale.
- **Coverage:** Appearance + Settings surfaces are translated (Settings shell, sections, MCP, Skills, CodexAuth, ModelField/Picker, Combobox), schema-driven settings field labels and descriptions are translated too (see below), and the conversation surfaces are translated too: nav rail, hero title, composer (modes, model picker, attachments, slash/@ menus, environment and folder modals), message rendering (thinking, tool calls, compaction, copy controls), permission and question prompts, plan document card, History sidebar, scheduler drawer and job editor, background tasks panel, the env health banner, and the swarm screen with its topology graph. Shared destructive confirmations for drafts, chats, and scheduler jobs are translated as well.
- **Schema field localization:** settings sections rendered from the server JSON Schema (providers, models, agent, supervisor, tools, subagents, hooks, memory, compaction, scheduler, logger, gateways, sessions, and the parts of the Prompts tab) localize their field labels and descriptions client-side via **`settings/schemaI18n.ts`**: the dictionary key derives deterministically from the section id and the dotted field path (**`settings.schema.<section>.<path>.label` / `.desc`**, the parts of the Prompts tab, folded in from the `prompts` and `instructions` keys, as **`settings.schema.system.<child>.<path>`**). A key no dictionary defines falls back to the schema's own English text, so unmapped or newly added server fields never leak a raw key. Array item rows inherit the domain for their nested fields but keep their own fallback for the row label, so the enclosing fieldset legend and description are not repeated per row.
- **Settings shows one tab at a time**: Appearance and Skills are tabs of the same list as the configuration sections.
- **Persistence:** switching theme writes the cookie and sets **`document.documentElement.dataset.theme`**; reload must keep the chosen theme.
- **CSS contract:** **`--text`** and **`--bg`** on **`[data-theme="light"]`** are **`#18181b`** and **`#f8f8fa`**; glass panels use **`rgba(255, 255, 255, 0.9)`** (not dark tint). The retained Coddy palette uses **`:root`** / **`[data-theme="dark"]`**.

## First-run onboarding

The provider picker and **Settings** use the [capabilities of the selected node](../reference/http-api.md#capabilities-of-the-selected-node). An Android phone can control a server that has Cursor even when the on-device agent blocks external providers. If the server cannot find a default command, check its installation on that server or choose another provider. A custom command can still work. A host policy that blocks external commands also applies to custom commands.

Older servers may omit this information. Coddy keeps the existing controls and lets the server check the operation. Switching servers or reconnecting refreshes the checks. If a remote stops responding, reconnect to that server. Choosing Local changes where the next action runs.

![Cursor on a server that could not find the default command](../assets/web-ui/node-capabilities-missing-dark-1280.png)

![Provider settings keep the warning above Advanced settings, even when the group is open.](../assets/web-ui/provider-warning-open-dark-1280.png)

*Provider settings keep the warning above Advanced settings, even when the group is open.*

![The provider picker with Cursor selected](../assets/web-ui/onboarding-provider-dark-1280.png)

*The provider picker on a fresh Coddy home, with Cursor selected (Dark, 1280 px).*

![The provider picker on a phone with NeuralDeep selected](../assets/web-ui/onboarding-provider-dark-390.png)

*The provider picker on the phone tier, NeuralDeep selected and the next row showing through the edge (Dark, 390 px).*

- **When it opens.** `GET /coddy/onboarding/status` is read once per page load. The picker opens when config.yaml is absent, no providers or models are configured, no effective default model exists, or that model's provider has no usable credential source. The default is `agent.model`, or the alphabetically first `models[]` row when `agent.model` is empty. A keyless provider the agent does not use only appears in the informational `missing_api_keys` list and does not reopen the picker. A local OpenAI-compatible endpoint with its own `api_base` can be ready without a key. The status check never runs `api_key_command` or calls a provider.
- **Cursor account.** Settings shows the email reported by `agent status --format json`, when available. **Check team spending** is an explicit action for a saved Cursor row with a separate `NAME_CURSOR_ADMIN_API_KEY`. It uses the saved proxy and refuses a changed draft proxy. The result is team spending, not personal CLI quota; missing limits are shown as not reported, never as unlimited. The Admin key stays on the server.
- **Extension presets.** An enabled [API 4 extension](../features/extensions.md#provider-catalog-and-onboarding) can change the card list, add a gateway and collect non-secret preferences. The following list describes the default picker.
- **Provider presets.** NeuralDeep, OpenCode, OpenAI, Anthropic, Codex, Devin, Kimi, OpenAI-compatible, Cursor and ACP agent, in that order, with the card the dialog opens on, NeuralDeep, first. The whole catalog is on screen in one grid that scrolls: two rows stand open on a desktop and four on a phone, the row below shows through the edge and both edges fade into the panel by what lies past them - the top one appearing as the first rows go under it, the bottom one thinning as the end nears - so it is plain that there is more and the catalog still does not fill the dialog before a word of the form is read. The wheel or the bar reaches the rest. Two cards to a row at every width, a phone included, each row one fixed height so the window shows whole cards. One card covers every OpenAI-compatible endpoint, a local Ollama or LM Studio among them, and the ACP card takes the command of an agent this machine runs, writing `providers[].acp.command` and no credential at all. The Cursor card creates a `type: cursor` provider row and offers **Sign in with Cursor**, then **Open sign-in page**; Settings → LLM providers shows compact account actions without the generic ACP agent fields, plus connection status, sign-in and sign-out. Sign-out affects the shared Cursor CLI profile ([ACP agent as a model](../features/acp-provider.md#cursor-provider)). The console's picker offers the same catalog in the same order and opens on the same card ([Console](console.md#the-provider-picker)); both read it from the one list, `internal/providerpreset` and its TypeScript twin `onboarding/providerConfig.ts`, which a Go test holds to each other. Each preset carries a provider name, type, recommended model and, where relevant, an endpoint and environment-variable key placeholder. OpenCode offers the Go and Console gateways plus the existing device login. Select **Sign In with Devin** to start PKCE sign-in in your browser. If the browser cannot reach Coddy, paste the full redirect URL shown after sign-in into **Callback address**. If you enter an API key for either preset, Coddy uses it instead of the saved sign-in credentials. The OpenAI-compatible preset has no endpoint of its own, so **Save and continue** stays disabled until its API base URL is filled in; Ollama needs no key on its local endpoint, and no placeholder key is written for it.
- **Kimi.** The service selector offers Kimi Code and Kimi Platform, each for `kimi.ai` (global, default) or `kimi.com` (China). Kimi Code accepts its own API key, `api_key_command` or `NAME_API_KEY`; with no key it offers device sign-in and an eligible Kimi CLI login. Platform takes its own API key. Changing the Kimi service or region in onboarding clears any API key you typed but have not saved. An explicit Kimi Code key takes precedence over managed and CLI credentials. The form shows whether subscription credentials come from Coddy or Kimi CLI. The latter are read-only under `KIMI_CODE_HOME` (default `~/.kimi-code`). The current form proxy applies to sign-in. A returned `kimi_identity` belongs to the provider row and must be saved with it.
- **Advanced settings.** What a first run does not have to answer folds away behind **Advanced settings**, a fieldset of the kind the provider form of Settings uses, whose body keeps this form's left edge. It holds the proxy, the **API key** of a provider that signs in, and the endpoint of a preset whose pick is a refinement of a working default: OpenCode's two gateways. The NeuralDeep preset keeps its **Region** pick (**Russia** or **International**, the same two official deployments Settings offers) in the form itself, since it decides which hub the sign-in talks to. The OpenAI-compatible preset keeps its endpoint in the form, since it has none and **Save** waits for one. A first run never has to open it; opened, it holds a plain **Proxy URL** field, and what is typed there is the route of every request the row makes, the sign-in included. An empty field follows the system proxy. The **Ignore system proxy** switch is not here: turning the system proxy off for one row is tuning, and tuning lives in **Settings → LLM providers**.
- **Models and connection checks.** The dialog asks for no model. It reads `POST /coddy/providers/models` with the row as it stands in the form - an unsaved provider and a login that only exists on the server list their models the same way - and the row starts on the preset's own recommended model where the provider serves it, on the first model it does list where it does not, and on the recommended one when the provider listed nothing. A managed sign-in fetches as soon as it connects, and **Save and continue** - the dialog's one action - fetches once itself when nothing has, so an endpoint the operator brought is not written against a model it never served. That fetch is the connection check a **Test connection** button used to ask for by hand. The listed model carries its context window, catalog `max_tokens` and image support into the model entry. The model is changed afterwards in the composer or in **Settings → LLM providers**; a provider that cannot be reached is not an error here, and the row is still written.
- **One way in at a time.** The dialog shows one primary action, and which one it is follows the provider. One that signs in to an account puts **Sign In with NeuralDeep** in the actions row, where **Save and continue** would be, and nothing else to answer; typing a key into **Advanced settings** hands the action back to **Save and continue**, since a key is a decision not to use the account flow - the account line alone once it is connected, without the advisory notes or the **Sign Out** that belong to **Settings → LLM providers**; while the sign-in runs that place shows the wait as a line rather than a dead button, and once the account is connected the button becomes **Save and continue**, the device code and its link disappear, and the line naming the account is what remains. A provider that takes a key shows **Save and continue** from the start. Two buttons of equal weight, one beside the field and one at the foot, gave no sign that both were needed and in which order: its **API key** moves into **Advanced settings** beside the proxy, in reach for whoever already has a key, out of the way of whoever does not. A provider with no sign-in (OpenAI, Anthropic, any OpenAI-compatible endpoint) keeps the key as the form's own field; Codex has no key at all, and an ACP agent carries neither. An explicit key still wins over a stored login wherever both exist.
- **Leaving.** The dialog has no Skip button and no Test connection button; **Save and continue** is the one action. Clicking outside it closes it, and the tour and **Settings → Appearance → Restart onboarding** behave as before.
- **Saving.** Validate and PUT go through the ordinary `/coddy/config` flow. The selected provider and model are merged into the document read when the dialog opened: other providers, models and `agent.max_turns` are preserved. A managed NeuralDeep, OpenCode or Devin login leaves `api_key` and `api_key_command` out of the saved row so an old key cannot shadow it; Codex never writes either field. The app then refreshes its model metadata.

![The first step of the guided tour](../assets/web-ui/onboarding-tour-dark-1280.png)

*The guided tour spotlighting Settings (Dark, 1280 px).*

- **Guided tour.** Saving the provider, or closing the dialog by clicking outside it, starts a coach-mark tour once per browser, recorded in localStorage as `coddy.tourSeen`. Steps follow the order a first conversation happens in: the new-chat button, History, Settings, then the workspace chip, the composer, the model selector and Send. The scheduler is not part of a first conversation and has no step. Missing anchors are skipped, the spotlight follows resize and scroll, and Back, Next, Skip and Escape are supported.
- **Restart.** **Settings → Appearance → Restart onboarding** closes the drawer, clears the tour flag and opens the provider picker again. It is not offered on a swarm relay, whose settings have no agent onboarding.

![Restart onboarding in Settings → Appearance](../assets/web-ui/onboarding-restart-dark-1280.png)

*Restart onboarding below the notification settings (Dark, 1280 px).*

Automated checks: `features/onboarding_status.feature` with `external/httpserver/bdd_onboarding_test.go` and `onboarding_http_test.go`; `devin_auth_http_test.go` for the callback, callback paste, proxy and cancellation paths; the onboarding Vitest suites for the picker, non-destructive config merge, localized copy and tour.

## Session goal

When the session has a goal, a target mark sits on the plate over the composer, left of git's `+A −D` count, in the colour of the goal's status (in work, paused, needs you, done, budget used up); pointing at it shows the status and the objective. The folder plate is available even outside a Git repository and without a goal. The mark appears once `/goal` sets a goal. It opens the goal menu: the whole objective, the status and its reason, the supervisor's last check with a **verified** mark when the read-only verifier confirmed it, the requirement checklist, the continuations, checks, active time and tokens, then the model that checks it (**Checked by**) with the reasoning level of the check beside it (**Reasoning**: the level `/goal -r` chose, else the model's default level; no Reasoning for a model without levels), and the actions as icons, named in their tips: **Pause**, **Resume**, **Edit** (sends `/goal <new objective>` with the same checker, which replaces the goal and starts work) and **Clear** (asks first). A bare `/goal` sent from the composer opens the same menu and sends nothing; with no goal it offers a field to set one. The turns the supervisor starts show as one-line goal rows, not as your messages, live and after a reload. **Settings → Session goal** edits the `supervisor` keys. See [Session goal and supervisor](../features/session-supervisor.md).

## Settings: compaction model

In **Settings → Context compaction**, **Summarizer model** offers a searchable
dropdown of the logical models configured in the current settings document,
including unsaved model edits. Select a model or enter an identifier manually.
Clear the field to use the session model for summarization.

![Compaction model dropdown](../assets/compaction-model-open-dark-1280.png)

*Configured summarizer models in Settings → Context compaction (Dark, 1280 px).*

## Settings: Codex OAuth

- In **Settings → LLM providers**, a row with **`type: codex`** hides the generic **API base URL**, **API key**, and **API key command** fields and renders **Sign In with ChatGPT**. The sign-in works before Save, on a new row and on a saved row whose type picker was just switched to codex alike; the latter keeps only its **`proxy`** for the sign-in.
- The button starts **`POST /coddy/providers/{name}/codex-auth/device`**, refuses a verification address that is not on the official host before anything opens or links it, opens the official page in a new tab, and polls **`GET .../device/{loginID}`** until completion or failure. The one-time code sits in a read-only **Device code** field that can still be selected, with a **Copy code** button inset in the field and an **Open sign-in page** link beside it that reopens the page when the browser has blocked the automatic tab.
- While sign-in is pending, the account field shows a waiting message, as it does for Devin and Kimi. The cancel button on the right calls **`DELETE .../device/{loginID}`** for this attempt only. If you approve the code on the verification page after canceling, the server does not save a credential. Canceling keeps any saved credential; only **Sign out** removes it. If the attempt fails or expires, choose **Try signing in again** to start a new one. Connected state comes from **`GET /coddy/providers/{name}/codex-auth`**. A row the server's Codex CLI login does not serve (several codex rows: that login stands in for the row named **`codex`** only) is not connected until it signs in, and the field names the row the login serves (**`cli_login_row`** of the status). A row connected through that CLI login offers **Sign in with your own account** instead of a way out, and the replacement leaves the CLI login itself untouched. **Sign out** appears only for a Coddy-managed credential and deletes it through **`DELETE`**; a CLI login that still stands then shows as the compatibility connection again.
- OAuth tokens never enter the settings document or browser. They are stored by the server under **`$CODDY_HOME/providers/<name>/codex-auth.json`**.

![Codex device sign-in in the provider settings](../assets/web-ui/settings-codex-signin-dark-1280.png)

*Codex device sign-in awaiting confirmation (Dark, 1280 px).*

In **Settings → LLM providers**, select **Kimi Code** and enter its API key, or use **Sign in with Kimi**. An explicit key takes precedence over account credentials. The form adds the returned identity to the provider draft before showing the device code. While sign-in is pending, **Copy code** copies the code, **Open verification page** opens the verification page, and **Cancel sign-in** cancels the attempt. After confirmation, you may be prompted to save the provider settings before using the sign-in with the saved configuration. The **Kimi account** field shows whether credentials are managed by Coddy or Kimi CLI. **Sign out of Kimi account** removes only Coddy-managed OAuth credentials. A configured API key remains in effect. Sign out of CLI credentials in Kimi CLI. Sign-in uses the current proxy from the form, even if you have not saved it. Kimi Platform uses its own API keys. Before changing the Kimi service or region, clear the saved API key and key command. The key command is in Advanced settings.

![Kimi device sign-in in the provider settings](../assets/web-ui/settings-kimi-signin-dark-1280.png)

*Kimi device sign-in awaiting verification (Dark, 1280 px).*

## Settings: NeuralDeep sign-in

![A NeuralDeep provider row after Sign In, the hub-issued key in use](../assets/settings-neuraldeep-signin-dark-1280.png)

*A NeuralDeep provider row after Sign In, the hub-issued key in use*

![The region pick warning that the stored login came from the other deployment](../assets/settings-neuraldeep-endpoint-mismatch-wide.png)

*The region pick warning that the stored login came from the other deployment*

![NeuralDeep device sign-in awaiting confirmation in the provider settings](../assets/web-ui/settings-neuraldeep-device-dark-1280.png)

*NeuralDeep device sign-in awaiting confirmation: the code in a read-only field, Copy code inset, Open sign-in page and Cancel sign-in beside it (Dark, 1280 px).*

- In **Settings → LLM providers**, a row with **`type: neuraldeep`** shows a **Region** list instead of the text **API base URL** field. Its two official deployments are **Russia** (**`https://api.neuraldeep.ru/v1`**) and **International** (**`https://api.neuraldeep.tech/v1`**). Saving settings writes the selected endpoint to **`providers[].api_base`**. Device sign-in sends the current selection immediately, so it uses the selected hub without saving first. That holds for a saved row whose type picker was just switched to neuraldeep too, such as the **`openai`** row **`config.example.yaml`** ships: the sign-in is not refused for the type the row was saved with. Only the saved row's **`proxy`** carries over to the sign-in, since its saved endpoint and key belong to the previous type. A stored **`api_base`** that is not one of the two is flagged under the field and ignored by the server. The row keeps the manual **API key** field and renders **Sign In with NeuralDeep** below the region pick (**`NeuralDeepAuthField`**). Signing in is the no-paste alternative; an explicit key always wins and the widget says so instead of pretending the login is active (**`source`** from the status endpoint). When the key that wins is the server's **`<NAME>_API_KEY`** variable (**`OPENAI_API_KEY`** for a row named **`openai`**), the note names that variable instead of pointing at the empty **API key** field.
- In **Settings → LLM providers**, an OpenCode row offers **Sign In with OpenCode** below the Go/Console gateway picker. The device code stays in the form beside **Open sign-in page**, which opens Console when the operator asks for it, so the two codes can be compared before approving. Confirm the code and organization in Console; the row then shows the organization and **Sign Out**. Sign-in uses the current unsaved proxy; the login serves both gateways, and the picker decides where the row's requests go. **Save All** keeps the row settings; tokens stay on the server. See [OpenCode](../features/opencode.md#sign-in-from-settings);
- A Devin row in the same section has a **Devin account** field immediately after the provider type. **Sign In with Devin**, marked with an external-link icon, starts PKCE sign-in using the current unsaved proxy and opens the verification page. While sign-in is pending, one **Open sign-in page** link reopens it. If the browser cannot reach Coddy, paste the full redirect URL shown after Devin completes sign-in, not the sign-in page URL, into **Callback address** and select **Complete sign-in**. After completion, the setup fields disappear and the field shows the connected account. **Sign Out** appears for a Coddy-saved login; external credentials show their source. Tokens stay on the Coddy server. See [Devin](../features/devin.md#sign-in-from-settings);

![Devin browser sign-in in the provider settings](../assets/web-ui/settings-devin-signin-dark-1280.png)

*The Devin provider row with browser sign-in (Dark, 1280 px).*

- The button starts **`POST /coddy/providers/{name}/neuraldeep-auth/device`** (the hub's RFC 8628 device flow for client **`coddy`** - the browser and the Coddy server may be different machines), accepts only `/device` or the legacy `/app/device` on the selected region's official hub, opens the returned portal page in a new tab (with the code pre-filled when the hub supplies it), and polls **`GET .../device/{loginID}`** until completion or failure. While the hub waits, the field shows one **Waiting for confirmation from NeuralDeep…** line, and the one-time code sits in a read-only **Device code** field that can still be selected, with a **Copy code** button inset in it and icon-only **Open sign-in page** and **Cancel sign-in** controls beside it. Changing the provider or region requests cancellation of the original attempt. If the start request has not returned its ID yet, cancellation waits for that response and then targets the original attempt.
- Connected state comes from **`GET /coddy/providers/{name}/neuraldeep-auth`** (masked key only), read for the endpoint currently picked (**`?api_base=`**). When the stored login was issued by the other deployment's hub (**`hub`** differs from **`endpoint_hub`**), a note under the status says requests with it are rejected and asks to sign in again for this endpoint; the note is suppressed while an explicit key shadows the login. **Cancel sign-in** requests cancellation of this pending attempt through **`DELETE .../device/{loginID}`** without changing or revoking the saved key. After successful cancellation, a later confirmation stores nothing. If the attempt already completed, the server returns **`409`** and the form reads the status again. **Sign out** attempts to revoke the key on the hub, then deletes the local credential through **`DELETE`**.
- The key never enters the settings document or browser; it is stored by the server under **`$CODDY_HOME/providers/<name>/neuraldeep-auth.json`**. Tier models are added under **Logical models** from the **Models** list at the end of the provider form, which fetches the provider catalog with this login before the row is saved (see [Settings: provider models](#settings-provider-models)); the CLI flow (**`coddy providers login neuraldeep`**) and the console's **`/login`** append them all to the config automatically.

## Settings: provider proxy

![A provider row set to connect directly, its proxy URL field disabled](../assets/settings-provider-proxy-dark-1280.png)

*A provider row set to connect directly, its proxy URL field disabled*

- Every row in **Settings → LLM providers**, codex included, carries an **Ignore system proxy** switch above the **Proxy URL** field (**`ProxySettingField`**). Both edit **`providers[].proxy`**, the route of every request of the row: its completions, model list, account usage, OAuth/device sign-in and token refresh, and sign-out revoke ([Provider proxy](../getting-started/configuration.md#provider-proxy)). **Sign In** uses the value currently in the form before **Save all**: an absent value keeps the saved row route, a cleared field follows the system proxy, and `none` connects directly. This includes a saved row just switched to another provider type. The Telegram bot's **`gateways.telegram.proxy`** reads the same way and has the same pair in **Settings → Gateways**, in the Telegram block ([Telegram gateway](gateway.md#proxy)).
- The switch writes **`none`**: the row connects directly and ignores **`HTTPS_PROXY`**, **`HTTP_PROXY`** and **`NO_PROXY`** of the Coddy process. While it is on, the URL field is disabled and reads **Direct connection**.
- With the switch off, a URL in the field sends every request of the row through that proxy, and an empty field (or a stored **`inherit`**) reads **Follows the system proxy**, the default route.
- Turning the switch off brings back what the row held before it went on, for as long as the form is open. The document keeps one value, so after **Save** a row set to **`none`** no longer remembers the URL it replaced.
- The value travels through **`GET`** / **`PUT /coddy/config`** as written. A value that is neither a keyword nor a proxy URL is refused on **Save**, and the error names the accepted ones.

## Settings: provider models

![A provider's form: Provider settings, Advanced settings folded, the Models list](../assets/settings-provider-models-dark-1280.png)

*A provider's form ends with what the provider advertises: a plus files an id under Logical models, a check marks one already there and takes it out again, an amber id is one the provider no longer advertises.*

- A provider's form (**Settings → LLM providers → row**) is three blocks: **Provider settings** (id, type, endpoint, key, sign-in, the usage switch), **Advanced settings** (the credential command, the proxy, the request timeout), folded until its chevron is clicked, and **Models**.
- **API key visibility.** The editable key is masked initially. Its inline eye toggles visibility and remembers the choice for that provider and environment until the page reloads. The server still returns the key to the settings page.
- Renaming a provider id rewrites its logical model ids and updates `agent.model`, `memory.model`, `compaction.model`, `supervisor.model` and both fallback chains. Renaming a logical model id updates the same references. Deleting a provider removes its logical models, clears selectors that referenced them and drops their ids from `memory.fallback_models` and `compaction.fallback_models`. Models and references of other providers stay unchanged.
- **Models** lists what the provider advertises, fetched through **`POST /coddy/providers/models`** with the row exactly as the form holds it, so an unsaved row, a sign-in that exists only on disk and a provider the document does not have yet all list their models the way a saved row does (issue #335). The list is fetched when the form opens and again when the row becomes another provider, once its id or type has stopped changing; an edit to the endpoint, the key or the proxy waits for the refresh icon beside the **Models** title, which fetches at once with the row as it now stands. An automatic fetch never sends the credential command, so a command is not run half-typed: the refresh icon is the only fetch that runs it.
- Each row is the model id, its context window right of it (**`131k`**, the exact count in its tooltip), and a toggle. The window is the one the provider reports; for a model it reports no window for, it is the one Coddy's models catalog (below) has for the id. A plus adds **`provider/id`** to **Logical models** in the same unsaved document and writes that window into the new model's **Context window**; when the catalog has the same window for the id, its number for **Max tokens** comes with it, and **Multimodal** switched on for a model that reads images. A check says the model is there, and clicking it takes the model out again. Nothing reaches `config.yaml` until **Save all**. An id Logical models lists under this provider that the provider no longer advertises shows in amber, checked, the reason in its tooltip. A line under the title appears only when there is nothing to list: while fetching, on an error, for an empty answer, or for a row without an id and a type. Past eight models a filter field narrows the list.
- For [OpenCode](../features/opencode.md), the gateway's image support and starting output budget take priority over the embedded catalog. Coddy also fills in the advertised reasoning levels and default when you add a model.
- The models catalog is a table of the models of OpenAI, Anthropic and OpenCode, with its available context window, starting max tokens, and known image input and output modalities. It is built from [models.dev](https://models.dev) and embedded into the binary, so nothing is downloaded for it while Coddy runs, and a model newer than the build has no numbers until a later release. The list reads the modality metadata independently of the window. It takes the context and max-token numbers together only when the provider reports no window or the same window as the catalog, because the max tokens was worked out for the catalog's own window. For a model whose prompt and answer share the window it is at most 5% of the window, the space left above the default 95% compaction threshold, since a provider refuses a request whose prompt and max tokens do not fit the window together. A model with an input budget of its own gets its whole output limit. A session never reads the catalog: a model added with its numbers keeps them as its own settings, and the **Context window** field of a logical model shows what the provider reports.
- The open row is part of the address: **`#/settings/providers?id=demo`**, **`#/settings/models?id=demo%2Fqwen3.8-27b`**. Opening a row writes it, going back removes it, renaming the row rewrites it, and editing the address opens the row it names. The search adds `&field=<anchor>` for the setting it took you to ([Settings: search](#settings-search)). An address naming a row that does not exist shows the list and drops the name. While a row is open, the drawer's head reads **Provider settings** (or **Model settings**) behind a back arrow that returns to the list, on a desktop and on a phone alike.
- **Settings → Logical models → Add** opens a new model form. Coddy adds a row when you first edit a field. If you leave without changing anything, the list stays as it was. If you leave the provider or model id blank in an edited row, Coddy shows the row number when you click **Save**.
- **Settings → Logical models → row** is four blocks: **Model** (the provider, the model id, the context window, multimodal input), **Generation** (max tokens, temperature, streamed responses), **Reasoning** (the levels and the default) and **Tools** (the toolset a session on this model is offered its tools by). **Provider** is a combobox over the document's `providers[].name` rows (a name not listed yet can still be typed) and **Model id** a plain field; the two compose into `provider/id` on the first slash. Picking an id out of what the provider advertises happens in the provider's own form.
- **Context window (tokens)** asks the provider too. Left at 0, the model measures against the window the provider's listing reports (else 128000), so the field shows that number as its placeholder, for example **`131072, reported by demo`**, and writes nothing. The refresh icon beside it asks again and writes the number into `max_context_tokens`, which pins it; a note under the field says when the provider reports no window for the id or the request failed.

![The logical-model form: a plain model id and the context window the provider reports](../assets/settings-model-form-context-window-dark-1280.png)

![Logical models - #2](../assets/web-ui/logical-model-incomplete-dark-1280.png)

*A logical model is a provider plus the id its API expects; the context window comes from the provider.*

- **Tools** names the toolset of the model (**`models[].toolset`**, see [Toolsets](../getting-started/configuration.md#toolsets)): a list of the presets of the **Toolsets** tab and **None: every tool**. A toolset the presets no longer have stays on offer, so the form never changes it behind the operator's back, and the configuration check then reports it.
- **Settings → Toolsets** holds the presets (**`toolsets[]`**), a row per preset named by its **Name**: **Allowed tools**, then **Disallowed tools**, each a list of names with **Add** and a trash. An entry is free text, written as an exact tool name, `*` or a `prefix*`, and an MCP tool as `server__tool` (`context7__*` is every tool of that server). No endpoint lists the tools of a build, so the form offers no suggestions, and a name that matches no tool is saved like any other; `coddy -t` warns about it. A preset added in Settings starts with both lists empty, which offers everything the mode would, and a list emptied again is left out of `config.yaml`. Renaming a preset renames it on the models that name it.

![The Toolsets tab: a preset with the allowed tools of a small local model](../assets/settings-toolsets-dark-1280.png)

*A toolset: the allowlist of the tools a small local model needs, and a denylist applied after it.*

- The **Usage limits panel** switch (`providers[].usage_limits_panel`) appears for `neuraldeep`, `codex`, `devin`, `openai` and `opencode` on the Go gateway.
- Turn off **Enabled** (`providers[].enable`, on by default) to hide a provider's models from chat pickers. The provider list marks the row **Off**. Coddy keeps the credentials and model settings. A session that used this provider falls back to the first available chat model. An explicit request for a disabled model fails. The **Usage limits panel** switch works independently.
- The Settings drawer is 680px wide on a desktop: enough for three theme cards a row on **Appearance** and a readable measure for the forms.
- Automated checks: **`ProviderModelList.test.tsx`** (the fetch with the row as the form holds it and without the command, the refetch for a new id or type only, add and remove, the stale row, the error line, the context badge, the filter, the containment rules), **`ModelField.test.tsx`**, **`ContextWindowField.test.tsx`** (the reported window as the placeholder, the explicit fetch writing it, a late answer for a changed id dropped), **`SettingsArraySection.test.tsx`** (the address in both directions, the back link), **`SettingsSection.test.tsx`**, **`SettingsSection.providers.test.tsx`** and **`applyProvidersChange.test.ts`** (the form blocks, provider and model cascades through every selector and fallback chain, the Toolsets tab, the reported window and the usage switch), **`features/provider_models_web_ui.feature`** (**`external/ui/bdd_provider_models_ui_test.go`**), **`features/toolsets_web_ui.feature`** (**`external/ui/bdd_toolsets_ui_test.go`**), and on the API side **`features/provider_models_fetch.feature`** with **`external/httpserver/providers_models_http_test.go`**. Live check at **390px**: the provider form scrolls vertically only (`.settings-scroll` has `scrollWidth` equal to `clientWidth`), long ids ellipsize.

![The lab provider is off and its model is still configured](../assets/web-ui/provider-enable-off-dark-1280.png)

## Settings: tabs and form layout

- The tabs read in groups: **Appearance**, **Sessions** and **System** (a read-only page, see [System](#system-settings-tab)); where the models come from (**LLM providers**, **Logical models**, **Toolsets**); the loop that runs them (**ReAct loop**, **Session goal**, **Context compaction**, **Memory**); what the agent can do (**Command safety (decisions)**, **Tools and permissions**, **MCP servers**, **Skills**, **Subagents**, **Hooks**); what runs it without a person at the composer (**Scheduler**, **Gateways**); and the operation of the process (**Logger**, **Metrics**, **Browser**, **Authentication**, **Prompts**). **Authentication** manages the web sign-in account and the second step ([Settings: Authentication](#settings-authentication)). **Prompts** holds the prompt templates and the instruction files and is always last. **Metrics** (the Prometheus exporter) is offered only by a binary built with the `metrics` tag; any other binary leaves the tab out, and a save from its form keeps the `metrics` section in `config.yaml` as it was.
- **Sessions** edits where the session bundles are stored (**Storage**, `sessions.dir`) above the table of stored sessions; the table itself acts at once, the storage path saves with **Save all**.
- A tab's own **Enabled** switch opens the form, above every block (Subagents, Hooks, Memory, Context compaction, Scheduler). The other fields sit in fieldsets by meaning, for example **Model and turns**, **Retries**, **Stream timeouts**, **Loop guard** and **Usage limits** on **ReAct loop**; a list (definition directories, fallback models, component levels) is a block of its own beside them. Inside a nested block a list keeps its frame (the Telegram admins, user groups and per-chat overrides).
- A list of values is its inputs, each with a trash button, and **Add** under them: no per-row label and no rule between rows. An entry of a list of objects is a frame of its own, without a numbered title.
- A map of values, such as the **Default headers** of **HTTP requests** (`tools.http_request.default_headers`), is a row per entry: the name and the value side by side, a trash button, and **Add** under the rows. A row without a name stays on screen and out of the saved configuration; an empty value is saved, and for a header it means "leave this header out".
- Empty path fields show where the default leads (`${CODDY_HOME}/sessions`, `${CODDY_HOME}/memory`) or an example of what to write.
- Automated checks: **`SchemaForm.groups.test.tsx`** (the switch first, the catch-all group, a group placed at its first field, a later key kept, the lists), **`SchemaForm.map.test.tsx`** (a map's rows in the document's order, an edit in place, a row without a name, two rows with one name, a document replaced from outside), **`settingsSections.test.ts`** (the order, Prompts last, the Logger, Gateways and Scheduler tabs, the Sessions tab owning `sessions`), **`TestUISchemaRootPropertyOrder`** (`internal/config/jsondto_schema_test.go`), **`settingsDrawerRhythmCss.test.ts`** (a list row as tall as its input).

If `config.yaml` has no `tools` section, **Tools and permissions** shows the built-in defaults. **Background tasks** is on, the default timeout is 900 seconds, and **Web search** lists `brave` and `bing`. Saving another field leaves these defaults out of the file. An explicit `false` keeps a switch off, and `0` in `tools.output_limits` removes the corresponding limit.

![Background tasks in Tools and permissions](../assets/web-ui/tools-defaults-dark-1280.png)

*Background tasks with no `tools` section in `config.yaml`.*

## Privacy policy and bug reports

Open **Settings**. The bug and shield icons are at the bottom left. On a phone, go back to the section grid to see them.

![Report a bug and Privacy policy in Settings](../assets/web-ui/settings-privacy-policy-dark-1280.png)

*The bug icon opens the report dialog. The shield opens the privacy policy.*

Select the shield (**Privacy policy**) to open the [Coddy Agent privacy policy](https://coddy.dev/privacy/agent/) in a new tab. The mobile app shows its own policy even offline. You can also read the [Coddy Mobile privacy policy online](https://coddy.dev/privacy/mobile/).

Select the bug (**Report a bug**), then **Open GitHub**. The web UI and the desktop app open a blank issue form in a new tab. The mobile app opens it on a separate screen.

GitHub issues are public. You need a GitHub account to post. Do not include passwords, API keys or personal data. Coddy does not send the conversation to GitHub.

![Report a bug dialog in Settings](../assets/web-ui/response-report-open-dark-1280.png)

*Coddy shows the warning before opening GitHub.*

![Report a bug on a phone](../assets/web-ui/response-report-open-dark-390.png)

*The confirmation on a phone.*

## Settings: computer use

Builds with the `computeruse` tag show **Computer use** in Settings. The **Backend** field depends on the OS of the Coddy server, even if you open the web UI on another machine. With `auto`, `native` or no saved backend, Windows shows Win32 and macOS shows CoreGraphics. The field is read-only in this case. If you brought `wayland` or `xorg` over from Linux, Coddy marks the saved value as invalid. Choose `auto` to use the native driver.

On Linux, choose `auto`, `wayland` or `xorg`. If the saved backend is `native`, Coddy marks it as invalid until you select a Linux backend. The Wayland group appears directly below **Backend** only when you explicitly select `wayland`. Use this group to set the idle timeout for sharing (`computer_use.wayland.idle_timeout_seconds`, default 300 seconds, range 10-3600). When `auto` detects Wayland, Coddy uses the same settings even though the group is hidden.

![Wayland group below the backend selector in Computer use settings](../assets/web-ui/computer-use-wayland-dark-1280.png)

*Select `wayland` to change the idle timeout. Only desktop calls in this chat reset the timer.*

Each chat requests access separately on its first desktop call. Stopping generation does not stop sharing. To stop sharing immediately, revoke access on the desktop. [How to choose a monitor and check input permissions](../features/tool-scripts.md#computer-use).

## Settings: Responses capabilities

![Responses API model settings with Dynamic instructions set to Off and Lossless replay set to Inherit](../assets/web-ui/settings-responses-capabilities-dark-1280.png)

*An explicit Off for dynamic instructions and an inherited default for lossless replay.*

Open **Settings → Logical models**, select a model, and find **Responses API**. **Dynamic instructions** and **Lossless replay** each have three choices. **Inherit** uses the default for the model and endpoint and removes any override when you save the configuration. **On** and **Off** save explicit `true` and `false`, respectively. Changing one capability leaves the other unchanged.

**Use Responses API** still selects the protocol for a provider of type `openai`. The capability settings do not switch the protocol. See [Responses instructions and reasoning replay](../reference/config.md#responses-instructions-and-reasoning-replay) for the defaults and compatibility notes.

## Settings: search

![Settings drawer at 1280 px: the search field at the top of the section rail holding the query proxy, and in the content column the matching settings with the word proxy marked; the first, Proxy URL of the demo provider under LLM providers, Advanced settings, is highlighted](../assets/web-ui/settings-search-results-dark-1280.png)

*The query `proxy` on the wide drawer: the field at the top of the section rail and the matching settings in the place of the tab. The first result, the **Proxy URL** of the `demo` provider, is highlighted; the last three matched through their descriptions.*

![Settings on a 390 px phone: the search field holding the query proxy where the tiles start, and the matching settings below it in the place of the tiles, the demo provider's Proxy URL highlighted first](../assets/web-ui/settings-search-results-dark-390.png)

*The same query on a phone: the field stands over the tiles' place and the results take it. The **Proxy URL** of the `demo` provider is highlighted first.*

- **The field.** One search field finds a setting of any tab: a field, a block of fields, a tab, or a row of **LLM providers** or **Logical models**. On a drawer 1200px wide or more it is the first thing in the section rail; on a narrower screen (a tablet, a phone, the Telegram Mini App) it stands over the tiles. `/` with the focus outside a text field or a select, and no dialog open, puts the cursor in it (over a checkbox or a button it works). On a narrow screen with a section open, `/` goes back to the tiles first and focuses the field once it is drawn. A `/` badge inside the empty field says which key does this: it shows while the field is empty and does not have the focus, on every width (after a jump the focus sits in the setting, so the badge is back), it hides while the field has the focus or holds text, and a touch-only device never shows it. The field is disabled while the settings are read for the first time.
- **What is matched.** Every word of the query has to occur in the setting's own names, its config key, the names around it (its tab, its row and the blocks it stands in) or its descriptions, as the page draws them. Case does not matter and **ё** matches **е**; nothing else is folded, and nothing is fuzzy. `max_turns` and `agent.max_turns` find **Max turns**, and `timeout_ms` finds the timeout fields, in every language. Beside the config key only the page's language is matched, because a match is shown marked and text in another language is not on screen: on the Russian page `таймаут` finds the Russian names and the English names are not searched. The matched words are marked in the result.
- **Order and limit.** A result shows the setting's name, where it is (the tab, the row and the blocks, joined by `›`) and its config key. When a matched word occurs only in a second name, that name follows the primary name after a middle dot (`· Provider` for a model's id box). A setting found only through its description also shows the description, starting a little before the word. Results come in three groups, each in the order of the drawer: settings whose own names or config key hold every word (tabs and blocks first), then settings that needed the names around them, then those that needed a description. At most 50 results show, followed by a line that counts the rest: **N more settings match - add a word to narrow the list**. A query that matches nothing says **No matching settings; try other or fewer words**. A screen reader hears the number found, the shown results and the counted rest together, once typing pauses.
- **Rows.** A field of **LLM providers** or **Logical models** exists only inside an open row, so the search finds it once per row, under the row's name: `proxy` finds the proxy of every provider that has one. A row without a name and rows that share a name are not offered, since the address opens a row by its name and the server refuses to save two rows with one name. A field a row does not draw (the API key of a Codex provider, the usage panel of a type with no usage source) is not offered for that row.
- **Blocks of fields.** A block of fields is a result in its own right, found by its name: a group such as a provider's **Advanced settings** or the groups of **ReAct loop**, a nested object or a list, and the groups of a provider's or a model's row form. Choosing one opens its tab and its row, unfolds it when it is itself folded, scrolls to it, rings the whole block and puts the focus on the block.
- **Blocks written by hand.** The tabs with a hand-drawn block that the API fills are found by the block's heading and the description behind its (i), never by what the block holds: **Theme**, **Language** and **Notifications** on Appearance, **Session management**, **MCP discovery**, **Idle timeout (seconds)** and **MCP servers**, **Skill auto-discovery**, **Marketplaces** and **Installed skills**, **Definitions** on Subagents, the **Models** block of a provider row, and **This installation**, **Subsystems**, **Disk** and **Activity** on System. `mcp.project_trust` finds **MCP discovery** and `skills.auto_discovery` finds **Skill auto-discovery**. The session table's filters, the MCP toolbar and editor, the Skills install box and every record (a server, an installed skill, a subagent definition, a stored session, a provider's listed models) are not searched.
- **What a result opens.** Click or tap a result, or move with ArrowUp and ArrowDown and press Enter. The tab opens, and the row when the result has one; a folded block unfolds (a provider's **Advanced settings**); the setting scrolls into the middle of the panel (a block taller than the panel is aligned by its top, so its name and its first fields show, and a 12px margin keeps the ring from being cut at the panel's edge); a ring is painted around it for 1.6 seconds, a 2px accent outline standing 3px off the setting over a light wash, fading in and out (it holds still under reduced motion); and the focus moves. With a mouse the focus goes to the control named like the setting: **Proxy URL** puts the cursor in the URL input and not on the **Ignore system proxy** switch beside it, and a model's id box focuses the id input and not **Provider**. On a phone or any touch-only device, and for a row or a block, the focus goes to the setting's box instead, so the keyboard does not rise over the setting. A result that is a tab has no box to ring: the tab opens at its top and its panel takes the focus. Choosing the same result again does all of this again. A result in another tab unmounts the open tab, as a click on the rail does, so local work that a tab keeps outside the form (an MCP server's JSON being edited, a device sign-in waiting for its code) is lost the same way.
- **The kept query.** The query stays after a choice and the results hide, so they do not cover the setting. Click or tap the field, or press `/` outside a text field, and the results come back with the chosen one highlighted; ArrowDown and Enter then open the next. A click in the field while the results show leaves the highlighted result where it is. Emptying the field, with its clear button or by deleting the text, clears the search as Escape does. A click on the rail or a tap on a tile hides the results and keeps the query. Closing the drawer forgets it. While results show, the head reads **Settings** with no back arrow, even over an open row.
- **A link to a setting.** Choosing a result also writes the setting into the address, so it can be sent at once: `#/settings/agent?field=agent%3Amax_turns`, or `#/settings/providers?id=demo&field=providers%3Aproxy` for a setting of a list's row (`id=` is only for a row of **LLM providers** or **Logical models**, and the anchor is URL-encoded). The address is rewritten in place and adds no history entry. A result that is a tab writes no `field=`. The address loses the setting when you go elsewhere (a click on the rail or a tile, the head's back arrow, another row, closing the drawer), and the next choice replaces it. To share a setting, choose its result and copy the address. Opening such an address - a pasted link, a reload, a relay's own Settings, the Telegram Mini App - opens the tab and the row and takes you to the setting exactly as a choice does; an anchor the page does not know (a link from another version) only opens the tab and the row. The address names the setting, never the query.
- **Escape and Back.** With results showing, Escape clears the query wherever the focus is. In the field with the results hidden and a query in it, Escape clears the query. Otherwise the key is the drawer's ([Layout](#layout)). In the Telegram Mini App, Back takes the same steps: it clears a query whose results show, then goes back from a section to the tiles, then closes Settings as before. While results show, the tab under them reacts to no key, draws no tip or tag editor, and keeps its unsaved local work (an MCP server's JSON, a device sign-in waiting for its code, the Skills install query), which comes back when the results go.
- **Values.** The search reads names, config keys and descriptions, never values: a URL, a token, a prompt, or the name or value of a header finds nothing, and a secret's name is searchable while its value is not. The only values read are the names of the rows of the two lists, which the lists show anyway. Keys the form hides are not searched. Searching and choosing a result do not touch the form: unsaved changes and the highlighted Save stay as they were.
- **A tab the binary cannot run.** The drawer is drawn from the schema the server serves, and the server leaves out the settings of a feature the binary was built without: **Metrics** is there only in a binary built with the `metrics` build tag. Such a tab is not offered and its settings are not in the results, although the settings document still holds its keys and the form writes them back as they were.
- **A relay.** A relay's own Settings are searched the same way, over the relay's tabs (**Appearance**, **Swarm relay**, **Logger**; it has no **System** tab); a node reached through a relay is searched with its own schema.
- **Telegram's Notifications.** Inside the Telegram Mini App the Appearance tab does not draw the **Notifications** block, so the search offers no Notifications result either.
- Automated checks: **`settingsSearch.test.ts`** (words, the three groups and the limit, the marked words, the description line, the second name, rows without a name or sharing one, values never indexed, English and Russian, the Metrics tab found by name, key and description, a tab the server leaves out found by nothing, the System tab and its four blocks found with no status value indexed, a document with 40 providers and 200 models measured), **`SettingsSection.test.tsx`** (the drawing compared with the index on the served schema, tab by tab and row by row, in English, Russian and inside Telegram: every box once, the names and descriptions of every box, a mutation trio proving that a lost entry, a stale entry and a changed name fail it), **`scheduler/hashRoute.test.ts`** and **`App.settingsLink.test.tsx`** (the address written and read back with a row and without, a link opening its setting, a link from another version), **`SchemaForm.groups.test.tsx`** (the box of every field, an entry of a list of objects with none, a folded group opening when something inside it is revealed), **`components/useEscapeCloses.test.tsx`** (a layer in a hidden pane, `PanePortal`), **`Settings.test.tsx`** (`/` on a wide and a narrow screen, typing, choosing the same result twice, a provider row and its folded block, the focus of a mouse and of a touch, unsaved edits kept, Escape's steps, Telegram's Back, a tip, a tag editor and the Skills install results under shown results, an inline list edited after the index was built, no match, the status line, Russian, a relay and the Metrics tab with a binary that does not have it, a System block revealed after a late chunk), **`settingsFieldsetCss.test.ts`** (the ring that reduced motion keeps, the shared rules with the documentation search), **`TestUISchemaTestdataIsCurrent`** (`internal/config/jsondto_schema_test.go`: the checked copies of the served schemas the comparison reads) and **`features/web_ui_settings_search.feature`**. Browser checks: `npm run check:settings-search`, which CI runs in Chromium, under [Settings: opening and saving](#settings-opening-and-saving), and the `settings` scenario of [Checking the Telegram Mini App](#checking-the-telegram-mini-app), which is run by hand.

## Settings: opening and saving

![Save all green after a save, with no line of text above the tabs](../assets/settings-save-done-dark-1280.png)

*A save that went through: the Save button is green for two seconds, and nothing else on screen changes.*

![An edit not saved yet: Save stands out and the line before the buttons says Unsaved changes](../assets/settings-unsaved-dark-1280.png)

*An edit that is not saved yet: Save stands out, and the line before the buttons says so.*

![The same in the light theme](../assets/settings-unsaved-light-1280.png)

*The same in the light theme.*

- The drawer opens on the tab its address names at once. The app keeps the schema and the config it read the first time Settings opened in this page, so a later open draws the tab from that copy in its first frame instead of drawing the drawer empty and rebuilding it. The copy follows the server: every **`config_reloaded`** and every reconnect of the events stream read it again in the background.
- The very first open of the page has nothing to draw from yet. It shows the requested tab as a skeleton - grey fields, grey rows in the section rail or grey tiles on a narrow screen - and never the Appearance tab in its place.
- A form with no unsaved edits takes a newer copy as it arrives, so a change the agent or another browser made shows up in it. A form that holds unsaved edits keeps them; **Reload** takes what the server has and drops them (a field typed into while Reload is on its way keeps what was typed).
- A save puts what it wrote into the kept copy at once, so closing and reopening the drawer right after a save shows the saved values even before the server has been read again.
- **Save all** reports success on the button itself: it turns green for two seconds, without a line of text. A save the server refuses says why in words above the tabs, and the button stays as it was.
- A change in the form takes effect only after **Save all**, and the drawer says so while one waits: the button stands out - filled with the accent, with a ring around it - and the line before the buttons reads **Unsaved changes**. That covers a provider signed in through **Sign In with ChatGPT** or **Sign In with NeuralDeep** too: the sign-in stores the credential at once, but the provider row reaches `config.yaml` with the save. An edit put back as it was (a value typed back, a field cleared, a switch turned off again) is no edit, and the button goes back to its own look.
- Closing the drawer over unsaved edits, with its close button, with Escape or with a click beside it, asks first: **Save and close** or **Keep editing**; **Reload** remains the way to drop them. Reloading or closing the page over them asks the browser to confirm. A switch to another environment does not ask: the edits belong to the server being left, and **Save all** never sends them to another server (a page whose reload onto another server was stopped refuses the save and says to reload). An edit typed while a save is on its way stays unsaved against what that save wrote, and **Save and close** keeps the drawer open over it.
- A save writes into `config.yaml` what changed. A value you did not touch keeps its spelling - `${CODDY_HOME}/memory`, `~/.agents/skills`, `${OPENAI_API_KEY}`, quotes, a list written on one line - a provider or a model entry keeps only the fields it named (a renamed one too), and what the process runs differently from the file (a command-line flag, the relay address `coddy serve` fills in) stays out of it. The save keeps the file's indentation when all indentation steps use one width from two to nine spaces. It keeps blank lines between top-level sections. Blank lines directly after a keep-chomping block scalar (`|+` or `>+`) are not restored because YAML treats them as part of the scalar value. If indentation widths are mixed, the save uses the smallest detected width when it is between two and nine spaces; otherwise it uses two spaces. A single consistent width outside that range also falls back to two spaces. See [Configuration](../getting-started/configuration.md#environment-variable-references).
- What you did not touch is measured against what this browser read: the document names the configuration it came from, so when another browser, the agent or a hand edit saved something after you opened the form, your save leaves those values alone and writes only yours. A list you edited is written as you left it.
- Automated checks: **`Settings.unsaved.test.tsx`** with **`features/web_ui_settings_unsaved.feature`** (an edit highlighting Save until it is saved, an edit put back, closing and Escape over unsaved edits, leaving the page, no save into another server, edits and switches while a save runs, a newer copy reaching a form whose edit was put back), **`App.settingsUnsaved.test.tsx`** (a click on the backdrop asks first), **`settingsDirty.test.ts`** (what counts as an edit, an empty header value included), **`Settings.test.tsx`** (a second open drawn from the copy with no request, the skeleton on a wide and on a narrow screen and after a failed first read, a reload reaching an untouched form and never unsaved edits, the green Save button and the error line, a failed save after a green one, edits and a newer copy arriving while a save runs, Logical models opened as a list after a provider, a deep link to a row on the first open, the saved values on a reopen right after a save, edits typed during Reload), **`settingsConfigStore.test.ts`** (one read for every open, the reload notice, answers applied in order, a failed read keeping the copy, a copy older than a failed read read again, the saved document as the copy), **`settingsSaveStateCss.test.ts`** (the green and the highlight as states that reduced motion keeps, no success line, the skeleton tinted from the theme's text colour), **`features/config_save_round_trip.feature`** with **`external/httpserver/bdd_config_round_trip_test.go`** (a save without edits leaves the file byte for byte as it was, one edit changes one line, a save keeps indentation and blank lines between sections, a save from a browser that read the config earlier does not undo another save) and the save tests in **`internal/config/yaml_comments_test.go`**. Browser check: **`npm run check:settings-unsaved`** against a throwaway `coddy serve` (**`scripts/settings-unsaved-check.mjs`**: the highlighted Save and the line before it fit the footer and Save takes a tap, from 320px phones held both ways to a 1280px desktop, in English and Russian; it writes nothing).
- Browser check for the search: **`npm run check:settings-search`** (`scripts/settings-unsaved-check.mjs search`, with the assertions it shares with the Telegram check in `scripts/settings-search-assert.mjs`) drives an agent and a relay in a real browser, in English and Russian, from a 1280px desktop to phones held both ways. It searches config keys (`max_turns`, `proxy`, `temperature`, `pairing`), which match in every language, and picks each result by its anchor; the setting must be ringed, inside the visible part of its scroll area and holding the focus (the control named like the setting with a mouse, the box with no text control focused on a touch device), including the proxy inside a provider's folded **Advanced settings** with the cursor in the URL input and a setting in the model row the option names, and, on the relay's own page, `pairing` reaching the **Swarm relay** tab. It also holds the life of the query to account: kept after a choice and brought back by `/` or a tap with the chosen option selected, name matches before description matches for `proxy`, a click in the field keeping the highlight while Enter opens it, an emptied field clearing the search, a tab keeping its scroll position under the results, and Escape stepping back one layer at a time (the results, a row's back step, a query in the field, the drawer). It also checks the address with `field=`, opening a link, a search for a group and the `/` badge. It finds the **System** tab by its name and one of its blocks by its heading while the System chunk is held back 1,500 ms: the block is ringed and focused once the chunk arrives, and leaving before that cancels the jump. The stands are two coddy servers, each with its own `HOME` and `CODDY_HOME`, and no model is called. With `CODDY_BIN` set and `CODDY_SERVE_URL` not, the script starts both from that binary (built with `TAGS="http ui swarm"`; `scripts/settings-search-stands.mjs`) on free ports with temporary homes, gives the relay's client token through the environment and stops both at exit, failures included. The agent has one `openai` provider `demo` with no key and three logical models (`demo/qwen3-27b`, `demo/qwen3-8b`, `demo/llama-3`). With `CODDY_SERVE_URL` and `CODDY_RELAY_URL` it uses stands you started instead: an agent with a provider `demo` and two or more logical models, and a relay (`swarm.enable: true`) that asks for its client token even on loopback, which the script takes from `CODDY_RELAY_TOKEN`; before it opens a browser it checks both stands and stops with a plain message when the agent does not serve its schema, when `CODDY_RELAY_URL` is not set or does not answer as a relay, or when the relay refuses the token. CI runs the check in Chromium, in the **`Surface end-to-end tests`** job (`CODDY_BIN="$PWD/build/swarm/coddy" npm --prefix external/ui run check:settings-search`). WebKit (`CODDY_ENGINE=webkit`) and the `settings` scenario of `npm run check:telegram` stay manual: run them when the search, the drawer's layout, the hidden-tab mechanism or the Mini App's Back changes, and report the command, the engine and the outcome in the pull request.

## Settings: field descriptions

![The description of Max tokens in the tip above its (i)](../assets/settings-field-hint-dark-1280.png)

*Hovering the (i) beside a field's name shows what the field means, above it and over the page.*

- A settings form shows the names of its fields and the controls, nothing else. What a field means is behind the **(i)** right after its name. If the name wraps, the icon follows the last word on the last line. Hover it (or reach it with Tab) and the description appears above it; on a touch screen tap it. Moving away, Escape, a tap elsewhere or scrolling the form closes it. Fieldsets (the provider **Models** list, the Skills **Marketplaces**, **MCP discovery**, the Subagents **Definitions**, the object and list blocks of the generated forms) carry their description the same way, beside the legend.
- The tip is drawn over the whole page, not inside the settings panel, so it is never clipped by the panel and never adds a scrollbar to it. Text that reports a state (a fetch result, a sign-in code, a warning about a stored value) stays in the form under its control.
- Automated checks: **`FieldHint.test.tsx`**. Live check: hover an (i) at **1280px** and tap one at **390px**; the tip is a child of `<body>`, sits 8px above the (i) and centred on it, and `.settings-scroll` keeps `scrollWidth` equal to `clientWidth`.

## Settings: boolean switch fields

**ReAct loop → Prompt suggestions** controls the dim next-prompt hint in an empty composer.
It is enabled by default. After a turn, Coddy repeats that turn's own request: the
main system prompt, the complete history with tool calls and results, the tool
definitions and the same model and reasoning level, with the suggestion instruction
appended as a request-only user message. A provider that caches prompts therefore
reads the history back from its cache instead of paying for it again. Tools
are never executed and nothing enters the transcript. Two turns get no suggestion
at all: one that ended while this tab was hidden, since its composer shows the
hint to nobody, and one the provider did not serve from its cache, since the side
call would then read the whole history at the input price. **Tab** or **Right** copies
the suggestion into the draft. You can also double-click or double-tap the suggestion.
The suggestion stays as the placeholder while
you edit. Clearing the draft shows the same suggestion again, including after accepting
and editing it. Sending a message, starting another turn or switching context retires it.
Set `agent.prompt_suggestions: false`
in `config.yaml`, or turn the switch off and save, to stop generating suggestions in both
the web UI and consoles connected to this server, including `--remote` clients.
The change applies without restarting Coddy.

![The same suggestion after editing and clearing the draft](../assets/web-ui/prompt-suggestion-restored-dark-1280.png)

*The same suggestion after editing and clearing the draft, dark theme, 1280px. [Narrow view at 390px](../assets/web-ui/prompt-suggestion-restored-dark-390.png).*

![Prompt suggestions enabled in ReAct loop settings](../assets/web-ui/prompt-suggestions-on-dark-1280.png)

*Prompt suggestions enabled by default in ReAct loop settings, dark theme, 1280px. [Narrow view at 390px](../assets/web-ui/prompt-suggestions-on-dark-390.png).*

- Every on/off option in the settings forms renders through the shared **`SwitchField`** (**`external/ui/src/ui/settings/SwitchField.tsx`**): the **`Switch`** control and a label cell on one two-column grid (**`.settings-switch-field`**). This covers the schema-driven booleans of **`SchemaForm`** (for example **Logical models → Multimodal** and **Stream responses**, **Tools and permissions → Background tasks → Enabled**, the **Gateways → Telegram** flags) and the **Skills → Skill auto-discovery** row.
- The label sits level with the switch (vertical centres match within 1px, 8px gap), and the field's description is the (i) right after the label, as on every other field.
- The label is a real **`<label for>`**: clicking the text toggles the switch; clicking the (i) only opens the description. The switch is named by that label (**`aria-labelledby`**); when the visible text is state copy (**Enabled** / **Disabled**) the row passes an explicit **`ariaLabel`**, which takes precedence.
- Automated checks: **`SwitchField.test.tsx`** (structure and CSS rules), **`SchemaForm.switch.test.tsx`**, **`SkillsSection.autoDiscovery.test.tsx`**. Live check: open a model form at **1280px** and **390px**, and check that the switch is centred on the label block. The **(i)** sits 6px after the last word, even if the label wraps.

## Live configuration reloads

![The settings sheet with the tabbed navigation, ReAct loop tab](../assets/screenshot-fullhd-settings.png)

*The settings sheet with the tabbed navigation, ReAct loop tab: its fields in fieldsets by meaning*

- Coddy hot-reloads its own configuration, and not only from this page: the agent's **`config_commit`** / **`config_rollback`** tools rewrite it mid-turn, installing a skill rewrites it, another browser tab may be saving the settings form. Anything the SPA derives from the configuration - the composer **Model** picker, the **`multimodal`** attachment button, the slash-command names - was read once at boot and would otherwise stay stale until a page reload (issue **#161**).
- **`GET /coddy/events`** carries **`event: session_question_pending`** with only **`{object, sessionId}`** whenever an interactive `question` wait starts or settles. The event and the `questionPending` field are process-local to the Coddy server process that owns the interactive wait; **`event: config_reloaded`** after every swap of the live configuration. **`chat/serverEvents.ts`** turns these into the optional **`onQuestionPending`** and **`onConfigReloaded`** callbacks, delivered over the stream the tab shares with the other tabs (see [Server events shared across tabs](#server-events-shared-across-tabs)); **`App.tsx`** re-reads History for the former and bumps **`configEpoch`** for the latter. Both config-derived fetches - **`GET /v1/models`** and **`GET /coddy/slash-commands`** - depend on that counter, so they re-read together. The Settings **Save** button bumps the same counter through **`onConfigSaved`**, which is why a local save and a remote swap behave identically.
- The event carries no model list: what changed is already behind those two endpoints, and the server publishes it only after the new configuration is live, so the re-read cannot catch the outgoing one.
- When the events stream itself is unavailable (an older server, a proxy that eats SSE), nothing else re-reads the model list: the page falls back to exactly the behaviour it had before, stale until a reload. The stream is an optimisation here, not a guarantee, and no extra poll was added for it.
- The event also reads again the copy of the configuration the **Settings** drawer keeps (see [Settings: opening and saving](#settings-opening-and-saving)). An open form takes it only while it holds no edits of its own: refetching under unsaved edits would discard work, so those stay, and the **Reload** control in the form is the deliberate way to drop them.
- Automated checks: **`serverEvents.test.ts`** (the event reaches the callback, and is harmless without one), **`features/config_reload_broadcast.feature`** with **`external/httpserver/bdd_config_reload_test.go`** (the announcement reaches every open client, and the model list read on it already carries the new model), and **`external/httpserver/events_http_test.go`** (the frame shape, the guard against announcing a swap that did not happen, and the slash-command list being fresh at the moment of the announcement).

External browser sign-in redirects to the configured identity provider and does not use Coddy's local password, TOTP enrollment or recovery codes while enabled. Those local credentials remain stored. Signing out first ends the local session; an independently configured `httpserver.login.logout_url` may then navigate the browser to a static destination, without guaranteeing provider sign-out. See [Remote mode](../operate/remote.md#external-sign-in-through-the-browser).

![The external sign-in screen of the web UI: a card with a single sign-in link on the dark theme](../assets/web-ui/sign-in-oidc-dark-1280.png)

![The external sign-in screen at phone width](../assets/web-ui/sign-in-oidc-dark-390.png)

*The sign-in screen under external sign-in (OIDC): a single link to the issuer, no local credential routes - at 1280 and 390 px.*

## Settings: Authentication

The **Authentication** tab (`AuthenticationSection.tsx`, the `httpserver` config section) manages the web sign-in account in one place - the same account `coddy serve set-password` writes on the server, and nothing here needs the bearer token. Every control applies to the settings document except the enrollment calls, which write `config.yaml` on the server at once.

- **Account.** The **Enabled** switch, **Login**, write-only **Password** and **Session duration (hours)** stand in one column. An empty password keeps the stored hash; typing replaces it. The field placeholders name `CODDY_HTTP_USER` and `CODDY_HTTP_PASSWORD`, and the Account hint explains that environment credentials take precedence. The session duration defaults to 24 hours; zero uses a browser-session cookie and hides **Keep me signed in**. The server still expires such a session after 30 days.
- **Two-step verification.** A **Require one-time code** switch starts enrollment: **`POST /coddy/auth/totp/setup`** answers a fresh 160-bit secret, its canonical `otpauth://` URI and a QR picture (`data:image/png;base64,…`). The QR stands above the fields at every width and keeps its space during a refresh. The secret may be pasted in Base32 or Base16 (an ambiguous string reads as Base32), and the QR always carries the canonical Base32 form. The eye, **Copy secret key** and **Refresh secret key** controls sit inside the secret input. A bar and a fixed-width seconds counter stand beside **App code**; typing the six-digit code and pressing **Submit** sends **`POST /coddy/auth/totp/enable`**, which writes `totp_secret` and a first set of backup codes into `config.yaml` and answers the codes once. Enrollment needs the session cookie of the same origin, so a bearer token or another site cannot drive it.
- **Backup codes.** A separate **Backup codes** fieldset shows the number left unused and, once after issue, the codes with a reminder to save them. **Copy** and **Download** (`coddy-backup-codes.txt`) are offered while the codes are on screen; the server keeps SHA-256 hashes, so a later visit cannot show them again. **Generate new codes** asks for confirmation, then calls `POST /coddy/auth/backup-codes/regenerate` and invalidates the old set. **Edit secret** reopens enrollment, and **Remove TOTP** asks for confirmation before clearing the secret and codes. The config document reports `totp_configured`, `backup_codes_configured`, `backup_codes_count` and `backup_codes_generation`; a stored set whose generation no longer matches is not shown.

![Authentication enrollment with QR code and secret fields](../assets/web-ui/authentication-enrollment-dark-1280.png)

*Enrollment in Settings → Authentication.*

![Backup codes in a separate settings fieldset on desktop](../assets/web-ui/authentication-backup-codes-dark-1280.png)

![Backup codes in a separate settings fieldset on a phone](../assets/web-ui/authentication-backup-codes-dark-390.png)

*One-time backup codes in their own fieldset at 1280 and 390 px.*

![The External sign-in (OIDC) fieldset and the Logout URL field in Settings → Authentication](../assets/web-ui/settings-authentication-oidc-dark-1280.png)

*Authentication settings with external sign-in disabled and a stored logout URL.*

Sign-in itself is described under [Sign-in](#sign-in-httpserverlogin); the API is under [Web UI sign-in](../reference/http-api.md#web-ui-sign-in-optional) and [One-time codes](../operate/remote.md#one-time-codes).

## Sign-in (`httpserver.login`)

Off unless the server has an account, and a server without one renders exactly as it always did.

![The sign-in screen of the web UI: a card with user and password fields on the dark theme](../assets/webui-sign-in-dark-1280.png)

*The sign-in screen an anonymous browser gets when `httpserver.login` is configured.*

- **What decides:** **`AuthGate`** (**`external/ui/src/ui/auth/AuthGate.tsx`**, wrapping **`<App/>`** in **`main.tsx`**) calls **`GET /coddy/auth/me`** once on boot. **`login_required`** without **`authenticated`** renders **`SignInScreen`** instead of the app; anything else renders the app. While the answer is outstanding it renders a bare **`.auth-boot`** ground rather than the app, so the transcript is never shown and then yanked away.
- **A server that cannot answer** - a network error, or a **404** from a `coddy serve` built before this existed - is read as "no sign-in here", so an older server keeps working with a newer page.
- **The screen** (**`SignInScreen.tsx`**, **`.auth-screen`** / **`.auth-shell`** / **`.auth-card`**) is the whole page, not a dialog over a blurred transcript: there is nothing behind it to look at. The plain-text **`Coddy agent`** product name sits above the card, centred and outside it; the card holds the title, user, password, one error line (**`role="alert"`**), and a submit button disabled until both fields are filled, with no explanatory line under the title. Interface strings are dictionary keys (**`auth.signIn.*`**), the brand stays literal in both languages, and the card uses theme tokens only, so all nine themes and both languages carry it.
- **Password visibility.** The inline eye shows or hides the password. It starts hidden and remembers the choice until the page reloads.
- **The second step.** When the account asks for a one-time code, a correct password answers **`{second_factor, challenge}`** and the card turns into **Two-step verification** (**Step 2 of 2**): one code field, a countdown of the current authenticator period, **Verify and sign in**, and **Use a backup code** / **Use an authenticator code** to switch the field between the 6-digit code and a backup code. **Keep me signed in** on the password step requests the persistent cookie for the configured duration; leaving it unchecked uses a browser-session cookie. A zero duration hides the checkbox. **Back to login** drops the challenge. The verify call is the one that creates the session. Every completed verify attempt consumes the challenge, so a refused code returns the reader to the password step; a network error before an answer keeps it for an intentional retry.
- **The product name** is the plain text **`Coddy agent`** (**`.auth-wordmark`**), with no image or SVG. Its **`color: var(--text)`** follows the active built-in or extension theme, including custom **`ext:`** themes, and it needs no separate asset request.
- **After a successful sign-in** the page reloads: every list, stream and cached response on it was fetched by a browser with no session.
- **A session that ends while the page is open** - expired, rotated, signed out in another tab - brings the screen back: the local-origin **`fetch`** shim reports a **401** from any **`/v1/*`** or **`/coddy/*`** call (the **`/coddy/auth/*`** routes excepted) and the gate re-reads the state.
- **Signing out** is the last entry of the nav rail (**`data-testid="nav-sign-out"`**), shown only while a form is configured and this browser has passed it; its tooltip names the account. It posts **`/coddy/auth/logout`** and reloads **only when the server actually dropped the session** - the cookie is HttpOnly, so a page that cleared its own state after a refusal would be signed straight back in by the reload and the button would look broken rather than refused.
- **The side panel of Coddy for Browser signs itself in.** A page opened in the extension's frame with a ticket (**`?coddy_panel=`**) posts it to **`POST /coddy/auth/browser`** before the screen is drawn, once per page, and gets a session cookie of its own ([Coddy for Browser](../features/browser.md#the-side-panel)).
- **Remote environments are not gated here.** A remote is reached cross-origin with the bearer token from the environment selector, and a cookie of this origin would not travel with those calls; **`AuthGate`** passes straight through in remote mode.

Server behaviour, the cookie and the CSRF rule: [HTTP API](../reference/http-api.md#web-ui-sign-in-optional). Visual contract: [DESIGN.md](../../DESIGN.md).

## Installing the web UI as an app

The web UI is a web app a browser can install (issue [#508](https://github.com/coddy-project/coddy-agent/issues/508)). It carries a web app manifest (`/manifest.webmanifest`), icons for a home screen, a dock and a taskbar, and a service worker (`/sw.js`). An installed Coddy opens in a window of its own, with its own icon, and its title bar takes the colour of the theme picked in **Settings → Appearance**.

- **Chrome and Edge on a desktop** - the install icon at the right end of the address bar, or the install item of the browser's menu.
- **Chrome on Android** - **Add to Home screen** or **Install app** in the browser's menu.
- **Safari on macOS** - **File → Add to Dock**.
- **Safari on iPhone and iPad** - **Share → Add to Home Screen**.

A browser offers the install only on a secure page: `https://`, or `http://localhost` and `http://127.0.0.1` on the machine that runs `coddy serve`. A server reached by its network address over plain http (`http://192.168.1.10:12345`) stays an ordinary page; publish it behind a TLS proxy, as for the [Telegram Mini App](gateway.md#mini-app).

The installed app is the same page. It talks to the server that served it, keeps the sign-in of the browser it was installed from (a home-screen app on iPhone and iPad keeps a sign-in of its own, so you sign in there once more), and every environment, remote and relay works in it as in a tab. The service worker caches nothing: every request still goes to the server, a new build reaches the app on its next load, and with the server down the app shows the error a tab would.

## Notifications

![The three notification switches below the language picker](../assets/web-ui/notifications-setting-dark-1280.png)

*Turn on any of the three switches independently in Settings → Appearance → Notifications.*

**Chat status on the tab icon** needs no browser permission and works over plain HTTP. When the tab is in the background or you have another chat open, a lilac dot marks a finished turn and a red exclamation mark signals an error. A question mark pulses between light and dark when the agent needs an answer or permission. It stays still with reduced motion. The browser may slow the pulse in a background tab.

![The Coddy tab in Chromium after a turn, during a permission request and after an error](../assets/web-ui/tab-status-dark-1280.png)

*Left to right: turn finished, answer or permission needed, turn failed.*

Open the chat in the focused tab to clear its status. If other chats still have updates, a question mark takes priority over an exclamation mark, and an exclamation mark over a dot. Turn off the switch to clear all markers. The browser remembers the switch in the `coddy_ui_tab_blink` cookie.

**System notifications** tell you about events while Coddy is in the background. Turning them on asks the browser for permission. The browser remembers the switch in the `coddy_ui_notify` cookie.

A tab notifies about the chats it follows, the chat on screen and every chat you sent a prompt to from that tab, when:

- a turn ends: **The agent finished its turn.**, or the error a failed turn ended with;
- the agent asks for permission to run a tool: **Permission needed:** and the tool;
- the agent asks you a question: its first line;
- a background subagent of the chat asks for permission after the chat's turn ended.

The notification carries the chat's title, and a click on it brings the tab forward and opens the chat. Nothing is shown while you look at Coddy: not while its tab is visible in a focused window, and not while another window of the app has the focus. Several tabs of one browser that follow the same chat show one notification. The turns of a Telegram conversation, a scheduler run or a subagent's own session are not announced unless the tab shows their chat.

Limits of system notifications:

- Notifications need a secure page, like the install; on plain http the switch is off and says why.
- The browser's permission decides. While the browser blocks notifications for the site the switch stays off and says where to allow them (the site settings of the browser). Turning the switch off stops the notifications and leaves the permission as it is.
- A tab of Coddy has to be open, in the background or minimized. With every tab closed nothing is announced: notifications that reach a closed browser (Web Push) are not planned for now, and the design a contribution can follow is [docs/plans/pwa-push-notifications.md](../plans/pwa-push-notifications.md).
- Safari on iPhone and iPad shows notifications only to Coddy added to the home screen and opened from it.
- Inside the [Telegram Mini App](gateway.md#mini-app) none of the three switches is drawn: Telegram shows a Mini App's page no notifications and has no tab strip for the icon, so the whole **Notifications** block stays hidden.

**Notification sounds** are off by default. Turn them on to hear one short chime for the first event while Coddy is in the background. Further events stay quiet until you return to Coddy. To see which chats need attention without desktop banners, turn on **Chat status on the tab icon** and leave **System notifications** off.

The browser remembers your choice. Sounds need no notification permission. Keep a tab open. After a reload, your browser may require a click before it allows audio.

Without an active service worker, each tab checks its own focus. If several tabs are open, you may hear an extra chime.

The code is `external/ui/src/ui/pwa/` (`notificationSounds.ts` plays the chime, `attentionState.ts` coordinates tabs, `notifications.ts` shows a notice, `attentionTracker.ts` decides which events are worth one, `tabBlink.ts` shows chat status on the tab icon, `serviceWorker.ts` registers the worker) and `external/ui/public/sw.js`; the scenarios are `features/web_ui_installable_app.feature`.

## Wallpaper

![New chat with the Coddy System theme and Orbit wallpaper](../assets/web-ui/coddy-system-orbit-dark-1280.png)

*Coddy System with Orbit selected on the new chat screen.*

![Appearance settings with Orbit selected beside Spaceport](../assets/web-ui/wallpaper-setting-dark-1280.png)

*Orbit and Spaceport come first, followed by pictures from the server. The slider adjusts dimming.*

In **Settings → Appearance → Wallpaper**, choose **Orbit** or **Spaceport** with any theme. Both scenes are built into the web UI and remain available even if the server gallery is empty. Neither is selected automatically. The gallery shows small previews. The browser loads the full 3840 × 2160 image only for the selected scene. The image zooms out slightly as it appears unless simplified mode or reduced motion is on. Use **Upload picture** to add your own picture to the selected server. **Clear background** restores the theme background without deleting files. Each browser remembers its own choice and dimming.

Ask the agent to "Set hills.png as my wallpaper" or "Use the last picture you generated as my background". The `wallpaper_set` tool opens a preview in the chat that sent the request. Reopening history does not show it again. After you apply the wallpaper, you can undo the change at the top of the chat.

To choose a wallpaper in chat, ask the agent to draw a background or share a project image with `share_file`. Right-click the generated picture in chat or in the full-screen viewer. On a phone or tablet, tap the three dots on the picture or in the viewer toolbar. Choose **Use as wallpaper** next to **Save image**. For a shared project file, use the file card's menu. The preview keeps your current theme. Select the suggested theme tile to try it with the picture. Select the tile again to keep your theme. For a bright picture it suggests 65% dimming. The slider changes only the preview.

![Wallpaper preview with an optional Monokai tile and a dimming slider](../assets/web-ui/wallpaper-preview-dark-1280.png)

*The picture stays out of the gallery until you confirm.*

**Apply wallpaper** adds the original to the selected server's shared gallery and changes the background and dimming in this browser. It changes the theme only if you selected the tile. **Undo wallpaper** in the same menu restores the previous appearance unless you have since changed it or switched environments. If the previous extension theme is unavailable, Coddy shows a warning. Undo leaves the gallery file in place. For a custom palette, see [extension themes](../features/extensions.md).

- **Upload:** the server compares the file's bytes by SHA-256. If those bytes already exist, it returns that file's name, even when the chosen file has another name. Otherwise it adds a new picture to the sorted gallery. A name collision with different bytes gets a new name without replacing the existing file. An upload leaves an already selected background and its dimming unchanged. With no background selected, it selects the uploaded picture. A picture saved privately in this browser is not uploaded when the page opens; only choosing a file through the upload control sends it to the server.
- **Selection and deletion:** click a thumbnail to use that picture as the background. The gallery has three columns on the desktop shell and two on narrower widths and shows a scene name or filename under each thumbnail. Its active border marks the selection, without a separate duplicate preview. Thumbnails load as they approach the viewport, or immediately if the browser lacks `IntersectionObserver`. Each server-picture thumbnail has an unframed delete cross at the top right, in a 30px control with a 40px hit area, without a background or border. It appears on tile hover or when the cross itself has keyboard focus, and it stays visible on screens without hover. It opens **Delete "filename"?** with **Yes** and **No**; **Yes** receives the initial focus. The server file is deleted only after confirmation. Deleting the selected picture also clears this browser's background. Deleting another picture leaves the current background unchanged.
- **Display and dimming:** the picture lies on a fixed layer behind the page. CSS `cover` fills the viewport without stretching the image. Uploaded pictures stay centred. Each built-in scene has its own focal point for narrow screens. The conversation scrolls over the picture and does not move it. It covers the viewport and not the page, so a long conversation on a phone does not stretch it. The dimming slider lays the theme's canvas colour over it, from 0 to 90 % (40 % by default, cookie `coddy_ui_wallpaper_dim`). Simplified mode keeps the picture and dimming; glass, shadows and interface animation stay disabled.
- **Pictures:** Coddy imposes no file-size, dimension, pixel or frame limits. The server recognizes image headers and streams originals without pixel decoding or reading a whole file into memory. The browser must be able to read the selected picture; a failed read shows an error.
- **Browser storage:** the selected picture's bytes stay in IndexedDB; for a built-in scene, the browser stores only its id. The browser applies a new selection after the storage transaction commits. A failed write shows an error and keeps the previous background and selection indication. A later selection or an environment switch supersedes an older request. Without IndexedDB, the choice lasts only for the life of the page.
- **Bundled pictures:** on the first HTTP server startup with a configured home, before listening, Coddy records its one-time decision in `${CODDY_HOME}/.wallpapers-initialized` outside the gallery. If `${CODDY_HOME}/wallpapers` does not exist, it creates the directory and copies four embedded pictures into it: `dunes.png`, `hills.png`, `night.png` and `coddy-purple.png`. No background is selected automatically. If the gallery already exists, even if empty, Coddy leaves it unchanged and records that decision. Once the regular marker exists, Coddy does not restore deleted pictures or a deleted gallery. The marker is created before copying, so an interrupted first copy can leave an incomplete pack and will not be retried. Initialization errors are logged as warnings and the HTTP server continues to start. The pictures are embedded; no external download is made.
- **Server and authentication:** the gallery uses `${CODDY_HOME}/wallpapers` on the selected server (normally `~/.coddy/wallpapers`), sorted by name with case-sensitive comparison. Hidden files, links and subdirectories are omitted. The list request does not create a missing directory and returns an empty gallery; an upload creates it when needed. First-start initialization is separate from the list request. Loading, empty and failed reads have separate messages. Listing, thumbnails, selection, upload and deletion follow the active environment, including a remote server or a node through a swarm relay, with normal bearer-header or browser-cookie authentication and no tokens in image URLs. The server contacts no external picture service. See the [wallpaper API](../reference/http-api.md#wallpaper-gallery).

![Wallpaper deletion confirmation over the gallery, with Yes focused](../assets/web-ui/wallpaper-gallery-dark-1280.png)

*The deletion confirmation is open over the gallery. Yes has initial focus; the server file is removed only after confirmation.*

The code is `external/ui/src/ui/theme/backdropPrefs.ts` (browser storage and dimming), `wallpaperGallery.ts` (gallery reads, uploads and deletions), `BackdropSettings.tsx` (the controls) and the wallpaper rules in the stylesheet; the scenarios are `features/web_ui_wallpaper.feature` and `features/web_ui_wallpaper_gallery.feature`.

## Environment (local / remote server)

- **Rail item:** the environment is an item of the nav rail (**`nav/EnvironmentSwitcher.tsx`**, **`data-testid="nav-environment"`**) at its foot, below Settings and above **Sign out** when there is one, the last item otherwise; the composer has no environment chip. Its icon is the host - a laptop for this browser's own server, two chevrons pointing at each other, one a little above the other, for another host - with the active environment's dot on its corner; the tooltip reads **`Environment: <host>`**, the short host name of the machine the page's own server runs on (**`devbox`** for **`devbox.example.org`**, read from **`GET /coddy/info`**; **Local** until it is known), or the remote's name; the wide rail shows the name beside the icon, cut with an ellipsis when it is longer than the rail, the whole host name in its tooltip. On the top bar of a tablet or a phone it is one of the icons and never folds behind **More**. It opens a portal menu (**`data-testid="env-menu"`**, mode-menu family; a bottom sheet on the stacked shell) with an **Environment** section (**Local**) and a **Remote** section (configured remotes + **`Connect to…`**). On the desktop the menu opens beside the rail with its foot level with the item's, grows upward and stays inside the window; it is as tall as the room above the item's foot and scrolls past it, since a relay's agents and the hints under a remote that cannot be used can outgrow the window. The menu with every kind of remote is shown in [Remote mode](../operate/remote.md#the-environment-menu).
- **Select = connect:** choosing **Local** or a remote connects **immediately** (no confirm step); there is no per-select token prompt. Between two remotes the app starts over on the new one in place, without reloading the page (**`EnvScope`**, **`onEnvironmentSwitch`**); to or from Local the page reloads. A **bearer token** comes from the remote's `httpserver.remotes` entry when it carries one, else it is entered in **`Connect to…`** (name / URL / token) and remembered per-remote in the browser. A remote that refuses its token and has none in the configuration offers **Enter token**, which opens that form filled in for it.
- **Where each environment was left:** switching the environment starts the app over, so the route is remembered per environment (**`coddy_env_routes`**): back on Local the app opens the conversation Local was left in, a remote opens where it was left or at its home, and a relay's map never follows the app to a plain agent.
- **Reachability dots:** each remote is probed on menu open (**`env/remoteProbe.ts`**) - **green** when it answers and accepts the token, **red** when it does not, **amber** while probing; **Local** is always green. A red remote says why on a line under it: it does not answer, it refuses the token (an agent's **`httpserver.auth_token`**, a relay's **`swarm.auth_token`**), or the browser keeps its answer from the page, which is how a CORS setting that leaves this origin out looks from a browser (the line names the origin and the two keys, and, when the page itself is on a loopback address - the laptop's own `coddy serve` - the `allow_loopback` toggle that admits it on any port, **`isLoopbackOrigin`** in **`env/loopbackOrigin.ts`**). An agent is asked for **`GET /v1/models`**; a relay, which serves no **`/v1`**, is recognised by its public **`GET /swarm/info`** and its token is checked on **`GET /swarm/nodes`**, and a no-CORS request tells a remote that answers from one that does not.
- **A relay's agents:** once a relay accepts the token, its agents are listed under it (every hop deep, from **`GET /swarm/topology`**), each a menu item that enters that node through the relay.
- **An entry without a name** is shown by the name the remote reports (**`reportedName`** in **`env/remoteProbe.ts`**): a relay's name from its public **`GET /swarm/info`** (its host name unless **`swarm.name`** sets one), an agent's host name from **`GET /coddy/info`**. Its address stays on the right of the row; with no reported name the address is the name, and it is not said twice.
- **Purpose:** point the UI at a remote, already-running **`coddy serve`** server or swarm relay, or use the local one. Offered remotes come from the local server's **`httpserver.remotes`** (**`[{name, url, token?}]`**), read when the menu opens and again on every configuration reload; **`Connect to…`** takes an ad-hoc name/URL/token.
- **Client-side state:** the active env lives in **`localStorage`** key **`coddy_env`**; per-remote tokens in **`coddy_env_tokens`**. Never persisted to server config; leave empty for a remote without auth. Workspace **folder recents** are namespaced per environment (**`envStorageSuffix()`**) so each remote remembers its own last paths; **models** and defaults come from the remote's **`GET /v1/models`** after the reload.
- **Mechanism:** a global **`fetch`** shim (**`external/ui/src/ui/env/remoteEnv.ts`**, installed in **`main.tsx`**) rewrites same-origin API requests (**`/v1/*`**, **`/coddy/*`**, **`/openapi*`**) to the selected remote base URL and adds **`Authorization: Bearer <token>`**. Local mode is a transparent pass-through. Selecting an entry persists the choice and starts the app over (in place between two remotes, with a reload to or from Local) so all state re-fetches from the chosen backend; the SPA shell always loads from the local origin, so you can always switch back to **Local** from the chip even if the remote is down.
- **Images the browser loads by itself:** an **`<img>`** never goes through the shim, so a picture the server names by an API path - the thumbnail of an image a user message carries (**`preview_url`**) and its original (**`url`**) - would be asked of the page's own origin, without the token: through a swarm relay that origin serves no **`/coddy/`** route and the picture broke. In a remote environment those pictures are fetched through it instead (**`useApiImageSrc`** in **`external/ui/src/ui/env/apiImage.ts`**, the same **`remoteApiRequest`** mapping the shim uses: the base URL in front, the token in the **`Authorization`** header, never in a URL) and shown from an object URL that is released when the picture leaves the screen; until the bytes arrive the image has no **`src`** rather than a broken one. On the local origin, and for **`blob:`** / **`data:`** / other addresses, the URL is used as it is. The lightbox reads the original the same way when it opens.
- **CORS:** the remote must allow the UI's origin via **`httpserver.cors`** - exactly in **`allowed_origins`**, or with **`allow_loopback: true`** when the UI is served from the laptop's own `coddy serve` on a loopback address, whatever its port (see [http-api.md](../reference/http-api.md)). SSE re-attach (**`GET /coddy/sessions/{id}/composer-stream`**) is fetched (not `EventSource`), so the bearer header applies; that route also accepts **`?access_token=`** for external `EventSource` clients.
- **Failure surfacing (issue #60):** a `fetch()` to a remote that is unreachable / refused / TLS-or-DNS-failed / CORS-blocked rejects with a `TypeError` (no `Response`); the send flow's final `catch` now distinguishes that from the user's own `AbortError` and emits an error `system_notice` (**`remoteSendErrorMessage`**), and a readable `401/403` gets an auth-specific message (**`remoteHttpErrorMessage`**) instead of a bare status. Pure helpers live in **`external/ui/src/ui/env/remoteErrors.ts`**.
- **Active-env health (issues #60, #401):** a shared monitor (**`external/ui/src/ui/env/activeHealth.ts`**, started in **`main.tsx`**) probes the *selected* environment on load, on a 30 s interval, and on window focus, with the same probe as the menu (**`probeRemote`**): an agent's **`GET /v1/models`**, a relay's **`GET /swarm/info`** and **`GET /swarm/nodes`**. The composer chip dot is driven by that health (green up / red down / amber checking, **`.env-status`**), and **`EnvHealthBanner`** shows a persistent alert with a **Switch to Local** action when the active remote is down, refuses its token or answers in a way the browser keeps from the page, so the app never silently renders empty against a dead backend. The alert says which of the three it is and names the setting that fixes it: the agent's or the relay's token key, or the CORS key with this page's origin and, for a page on a loopback address, the `allow_loopback` key beside it (a node reached through a relay is answered by the relay's CORS). On the stacked shell the rail is a bar fixed at the top of the page and the alert hangs under it; its height (**`--coddy-env-banner-h`**) moves the page down, so the bar never covers it. Asked again - on the interval, on focus, or when the same remote is chosen again - a remote keeps its verdict until an answer changes it, so the alert does not blink off for the length of a probe; only the newest ask's answer is kept, and a token rotated in the configuration is asked with at once.

## Layout

![The wide rail with labels at 1920 px](../assets/nav-rail-wide-1920.png)

*The wide rail with labels at 1920 px; the environment item at its foot names the machine the page's server runs on*

![The same shell at 390 px: the rail becomes a top bar](../assets/nav-topbar-mobile-390.png)

*The same shell at 390 px: the rail becomes a top bar, the start screen fits the width*

![A chat on the mobile shell](../assets/screenshot-mobile-chat.png)

*A chat on a phone: the plate over the composer with git's count as a pill, the selector chips one line, Send in place*

Desktop layout

- **Brand** is **typography only** (**Coddy** and **agent**). **No** circular logo or icon before the brand text, regardless of older reference images that include a circle.
- Desktop nav is a **vertical panel** with rounding on the **right** edge (not a full-height center-pill). On **`min-width: 1920px`**, the wide rail header includes an icon with **horizontal lines** used **only** to **collapse** to narrow rail, not as a global navigation drawer.
- Left rail opens **chat history** from **History** under the brand. The **Coddy** menu opens [Statistics](../features/statistics.md); **New Chat** (**`data-testid="nav-new-chat"`**) starts a chat: a plus under the brand in the narrow rail, after it in the top bar and a labelled row above **History** in the wide rail.
- **Brand**, **History**, **Scheduler** (when linked), **Settings**, and each row in the **History** list use real fragment **`href`** values (**`#/`**, **`#/history`**, **`#/scheduler`**, **`#/scheduler/new`** (new job editor), **`#/settings`**, **`#/s/<sessionId>`**) so **middle-click** or **Ctrl/Cmd-click** opens a **new browser tab** on the same origin while another tab can keep streaming.
- Sessions list is **always** a **drawer overlay** with backdrop at **all** breakpoints and rail widths (**no** inline column beside the rail that would shrink the chat area). The panel heading and related chrome use the copy **History**. On the stacked shell the panel keeps the same band as the Scheduler's and Settings' drawers: 10 px from the sides, under the top strip, and 14 px from the foot or the screen's own bottom inset where there is one. The close control in its head and Escape are the ways back to the conversation.
- Optional rail **narrow versus wide** (icons plus labels) only when **`min-width: 1920px`**, persisted in **`coddy_nav_rail`** cookie (**`narrow`** default)
- Main chat area with streamed assistant output
- Right rail is out of scope for the current milestone

Wide screens

- **`min-width: 1920px`** may enable the rail widen control and cookie-backed layout (**see DESIGN.md**). **History** remains a **floating drawer** next to the measured nav column (**`--rail-shell-track-width`**); do not fix **`left`** with a static pixel constant for wide rails.

Mobile layout

- On mobile the left rail becomes a top bar to preserve horizontal space; the top bar is **`position: fixed`** at the viewport top (**`shell-main`** is padded with **`--coddy-mobile-top-inset`**) while the transcript scrolls in the document on a tablet and in the Telegram Mini App, and inside **`#messages`** in a nonempty phone chat outside the Mini App.
- On a phone the brand takes two lines, **Coddy** over **agent**, as in the narrow rail on a desktop.
- On **`max-width: 1199px`** (phones and tablets alike) the **Settings** drawer keeps one inline inset, **14px**, for every band it stacks: the **SETTINGS** head, the status band under it (shown only when loading failed or a save was refused), the section tiles, the opened section and the reload / save footer all start and end on the same edge. Check it by measuring `getBoundingClientRect().left` of `.settings-tile` and `.settings-body` against `.settings.drawer` - the two must agree.

Phone layout (**`max-width: 599px`**)

The shell has four tiers by the width of the window: a **phone** up to **599px**, a **tablet** from **600** to **1199px**, a **desktop** from **1200px** and a **wide** screen from **1920px** (the table is **Layout grid** in **`DESIGN.md`**). Tablets and desktops fit every control already; a phone does not, so the narrowest tier gets its own block, **`styles/shell/_phone.scss`**, and nothing in it applies above **599px**. **599px** is the edge the mobile platforms use for their compact window class: every phone in portrait is under it (Galaxy S21 at 360, iPhone 13 mini at 375, Honor X9d at 393), the smallest tablet in portrait is over it.

![A chat on a 375 px phone: a tool row named after an MCP tool wraps inside the transcript, and a long link breaks](../assets/phone-transcript-mcp-row-dark-375.png)

*A chat at 375 px: the MCP tool row wraps its label and moves its target and duration under it, and the long link in the answer breaks instead of widening the page.*

![Phone chat with its navigation and chat tools](../assets/views-toolbar-dark-390.png)

*The phone chat tools below the top bar (Dark, 390 px).*

- **Top bar and title.** On a phone outside the Telegram Mini App, the new chat and an existing chat share one compact top bar. **History** and **Scheduler** (if enabled) remain available in the same positions on that bar in both views. The title row has a separate **Prompt history** button. Tap the right arrow to hide this row, then the left arrow on the top bar to bring it back. The left arrow stays in place while the next chat loads. On a phone, panels such as Tasks and Docs open 8px below the bar, level with the chat title. Scrolling and typing do not change this choice. The choice is saved in the `coddy_phone_title_hidden` cookie for all chats in this browser and survives a reload. In Telegram and on other screens with a top bar, look for **Scheduler** in **More**. The bar also has a new chat button, the environment switcher and, on a relay, **Swarm**. **More** lists the remaining panels and **Sign out**. Choose an item, press **Escape** or click outside to close the menu.
- **Composer, plate.** The composer card has no chip row: the workspace is on the plate over it, one line whose folder and branch shrink with an ellipsis. On a phone and on any touch screen the plate's picks and the worktree checkbox are **36px** tall, and git's count keeps its slim framed look with an invisible **40px** hit area over it, so a finger can hit them; the improve-prompt wand stands in the field's top right corner.
- **Composer, selector chips.** The attach button of a multimodal model, then mode, model, reasoning and permission (this order on every width) form one horizontally scrolling strip that fades at its right edge without moving the chat sideways. The context ring and **Send** keep their size and do not overlap the chips. A long model name ends in an ellipsis.
- **Start screen.** The hero is one grid track that cannot grow past its container (**`grid-template-columns: minmax(0, 1fr)`**), so the page never scrolls sideways and the title stays centred.
- **Transcript.** On the stacked shell a row wider than the transcript used to scroll the page sideways - a tool row named after an MCP tool did it by 400px on a 360px phone, and so did a long link or identifier in an answer. Nothing in the transcript is wider than it now, at every width: a tool row with a target whose label leaves no room on its line moves the target, the failure marker and the duration under it together, a label longer than the row wraps inside it, and prose, links and inline code break where they have to, while tables and code blocks keep their width and scroll in their own box. Tool rows stay folded until tapped.
- **Settings.** The section tiles keep two columns, and a section's name wraps to two lines instead of ending in an ellipsis: a phone has no hover, so a name cut short was out of reach behind its tooltip.
- **Text fields** are at least **16px** on a phone and on any touch-only device (**`(any-hover: none) and (any-pointer: coarse)`**): iOS Safari zooms the page into a smaller field on focus and does not zoom back. The composer and its highlight mirror change together, since the mirror has to keep the textarea's metrics.
- At **599px** and below, a nonempty chat outside the Telegram Mini App scrolls inside **`#messages`** while the composer stays in normal flow below it. The shell follows the visual viewport, keeping the composer above an overlaying keyboard. The start screen, tablet and Telegram Mini App retain their previous layout. The viewport meta carries **`interactive-widget=resizes-content`**; where the document scrolls and the keyboard overlays it, the fixed dock rises by **`--coddy-keyboard-inset`**.
- **No keyboard by itself.** Opening the start screen or a chat, or closing History, does not focus the composer on a phone or a tablet (a touch-only device), since a focused field opens the on-screen keyboard; it comes when you tap the field. A desktop window, narrow or not, keeps the focus.

Check it live at **360**, **375**, **393** and **430px** on the start screen and in a chat, with the menus closed and with History open: **`document.documentElement.scrollWidth`** equals **`clientWidth`**, the **Send** button's rect intersects no **`.composer-tab`**, and the brand's rect intersects no icon of the top bar. At **600**, **834** and **1280px** the layout is the tablet's and the desktop's. The transcript is measured at every width of the grid by **`npm run check:overflow`** (see **Checking the transcript at every width of the grid** below). The CSS contract is pinned by **`phoneLayoutCss.test.ts`**, **`transcriptWrapCss.test.ts`** and **`layoutGridCss.test.ts`**, which fails on a width the stylesheet asks about that the grid does not list; the scenarios are **`features/web_ui_phone.feature`**.

Telegram Mini App (issue [#320](https://github.com/coddy-project/coddy-agent/issues/320))

![A conversation in the Telegram Mini App, half open, with the mode sheet over the docked composer](../assets/web-ui/telegram-mini-app-mode-dark-390.png)

*A conversation in a half-open Mini App: the mode sheet and the composer stay in the part Telegram shows.*

![The start screen in a Mini App opened from Telegram's light theme: Telegram's header and the web UI both light](../assets/web-ui/telegram-mini-app-start-light-390.png)

*Opened from Telegram's light theme with no theme picked in Coddy: the web UI follows it, and so does Telegram's header.*

A Telegram bot can open the web UI as its Mini App, from its menu button, from a `web_app` button or from a link. The Telegram gateway sets this up when `gateways.telegram.mini_app.url` names the web UI's public https address ([Mini App](gateway.md#mini-app) on the gateway page); you can also point a menu button at the web UI by hand in @BotFather. Inside Telegram the web UI changes in the ways below, and an ordinary browser sees none of them.

- **No script from telegram.org.** The web UI speaks Telegram's [web events](https://core.telegram.org/api/web-events) itself (`ui/telegram/bridge.ts`): through the `TelegramWebviewProxy` the mobile and desktop apps inject, or with the parent frame of Telegram Web, whose messages it sends to the parent's origin and takes from the parent at that origin only. `index.html` loads nothing from another origin, so a network that blocks telegram.org slows nobody's page.
- **Launch parameters.** Telegram puts them into the address (`#tgWebAppData=...&tgWebAppVersion=...`). The web UI reads them before anything else runs (`ui/telegram/launch.ts`), keeps them in the tab's `sessionStorage`, so a reload inside Telegram stays a Mini App, and takes them out of the address, so the router sees its own route and a link copied from the page does not carry the signed launch data. `?session=<id>`, the link the bot's `/app` gives, opens that conversation in a Mini App and in a plain browser alike. The launch data never stands for a user: you sign in as in a browser.
- **The window.** The web UI expands the Mini App to full height, turns off the vertical swipe that would fold it while you scroll the transcript (Telegram's header still folds it), and gives Telegram's header, background and bottom bar the colours of the theme, again whenever the theme changes. Until you pick a theme in **Settings → Appearance**, it follows Telegram's light or dark one.
- **Back.** Telegram's back button works as **Escape**: it closes the menu, sheet, dialog or screen on top, and in a conversation with nothing open it goes to the start screen. It never skips a question the agent asked you. On the start screen with nothing open Telegram shows **Close**, and Android's back key closes the Mini App.
- **A half-open window.** Telegram can show only the top part of a Mini App. The docked composer, the menus and pickers (bottom sheets, as everywhere on a phone), the confirmation dialog and the image viewer rise into the part Telegram shows, by the part it hides or by an on-screen keyboard, whichever is more, and the transcript's newest message stays above the composer. History, Settings and the other drawers keep their place, with their head and close button in sight. In fullscreen the top bar keeps clear of the status bar and of Telegram's own buttons.
- **Telegram Web.** web.telegram.org runs a Mini App in a frame of another site, where the browser does not keep the sign-in cookie. After a sign-in the server accepted and the browser dropped, the sign-in screen says so and links to Coddy in a tab of its own. The mobile and desktop apps give a Mini App a window of its own, where sign-in works as in a browser.

The module is `external/ui/src/ui/telegram/` with its own stylesheet, `telegram.css`; the scenarios are `features/web_ui_telegram_mini_app.feature`. To see it with no Telegram and no phone, open it from the offline stand: [Debugging against a fake Bot API](gateway.md#debugging-against-a-fake-bot-api) shows the stand by hand, and `npm run check:telegram` drives it end to end (*Checking the Telegram Mini App* below).

Header links

- GitHub link to `https://github.com/coddy-project/coddy-agent` (**new tab**, `rel=noopener`).
- API docs link to `/docs/` (**new tab**, `rel=noopener`).
- The version of the server the page is talking to, on the right (**`GET /coddy/info`**): a release reads **`v1.2.36`** and links to its notes on GitHub, a build between releases is shown as it is. In a remote environment or inside a node reached through a relay it is that server's version, not the page's.
- The three sit in the footer of the start screen (**GitHub** | **API docs** | **v1.2.36**, **`chat/HeroFooter.tsx`**) and are gone once a chat is open; the nav rail carries none of them.

Narrow-rail tooltips (desktop)

- When the rail has **no** wide labels, **hover tooltips** reinforce icon meaning (example **New Chat** on the plus, **History** on history). **Wide labeled rail** hides those tooltips; labels are the affordance.
- After opening **History**, the history trigger's tooltip must **not** stay visible if the pointer still hovers the rail (see **DESIGN.md**).

Closing a screen with Escape

- Every item of the rail but **Sign out** opens a screen over the chat: **History**, **Scheduler**, **Swarm**, **Docs** and **Settings**. **Escape** closes the one on screen the way its **×** does, and the address goes back to what was under it (the chat, the start screen, or where the reader was opened from), so a reload does not bring the screen back. The swarm screen over a chat closes as its backdrop does; on a relay the swarm map is the home screen and stays.
- It undoes one step at a time. What is nearer the key takes it first: an open menu (the ⋮ of a History row, the filter menu, **More** on a phone, the composer's **Mode**, **Model**, **Reasoning** and **Permission** menus, the environment, folder and branch menus), a picker or the context popover of the composer, the folder browser, the chat title being renamed, the (i) tip of a settings field, the open list of a settings combobox, the marketplace results under the Skills install search (Escape clears the search), the documentation search while it has text (the first Escape clears it, the next closes the reader), the settings search while its results show or its field holds a query (the first Escape clears the query, the next is the drawer's; [Settings: search](#settings-search)), a confirmation dialog, the image viewer. A screen with a step of its own takes that step before it closes, the step the arrow of its head takes: an open job of the scheduler, or its runs, goes back to the job list; an open row of Settings (a provider, a model) goes back to its list; a section of Settings on a phone or a tablet goes back to the tiles.
- An Escape that closed a screen goes no further: the question card of the chat under it keeps its questions (with no screen open, Escape skips them as before, and an Escape that closed a picker of the composer does not). A held key, Escape with a modifier and the Escape that ends an input method's composition close nothing.
- The rule is written once for every screen (**`nav/railEscape.ts`**, called by **`App.tsx`** with a table of every screen of the rail, typed by the rail's items), so a screen added to the rail later closes on Escape without a handler of its own and does not pass the type check without an entry in the table. A menu, a popover or a dialog closes on Escape through **`useEscapeCloses`** (**`components/useEscapeCloses.ts`**), which claims the key before the screen under it hears it. Contract: **`DESIGN.md`** (**Escape and the screens of the rail**); tests **`nav/railEscape.test.tsx`**, **`App.railEscape.test.tsx`**; scenarios **`features/web_ui_rail_escape.feature`**.

## Sessions

- Session id is generated client side only after the first message is sent from a new chat.
- Session id is persisted in the URL fragment.
  - Recommended format `#/s/<sessionId>`
- The browser tab shows **chat title · project**. On the dashboard it shows the board's card counts instead, one number per column in the board's order (**1/2/3/4** for four columns), and **Dashboard** alone until the board has an answer; leaving the board restores the chat title. It uses the same title as the chat header, including when you open an archived chat from a direct link. For a Git project, the tab names the main checkout even when the chat runs in a linked worktree. Outside Git, it uses the workspace folder name.
  ![The browser tab shows chat title and project.](../assets/web-ui/browser-tab-session-title-dark-1280.png)
  *The browser tab shows chat title · project.*
- If you start a chat with **+** next to a folder and switch to another chat, click the same **+** to get your text and attachments back. This works even if you attached a file without typing anything. You can also open the **Draft** row in History (`#/draft/<draftId>`). Sending the first message removes the row.
  ![A draft in the home folder](../assets/web-ui/chat-drafts-history-dark-1280.png)
  ![Text and an attachment in the home folder](../assets/web-ui/chat-drafts-composer-dark-1280.png)
- Each existing chat keeps its own unsent reply. Return to that chat to resume typing with its files attached. Replies in existing chats and all unsent attachments stay in memory until you reload or close the tab. When you leave a new chat, the browser saves its text and folder path in `localStorage` (`coddy_draft_sessions_v1`, scoped to the environment).
- Session id is sent in the `X-Coddy-Session-ID` header for chat transport.
- Session id validation matches `internal/session/ValidateFolderSessionID`.
- Session persisted files live under the session directory and are deleted together when the session is deleted.
  - `tool_calls/` tool call history
  - `stats.json` token usage totals

### Parallel sessions and generation cancel

- Several sessions may **stream at once**, each with its own **`POST /v1/responses`** and **`X-Coddy-Session-ID`**. The app keeps a **per-session shadow** transcript so rapid hash switches do not mis-route SSE updates; see **`pickStreamMutationBase`** in **`external/ui/src/ui/chat/streamMutationBase.ts`**.
- **Returning to a chat in History.** If the reply is still streaming in this tab, you can read the messages already received without waiting for the next update. If the chat opens on an empty screen, select the same row again to reload its messages. A chat with no messages opens on the start screen right away.
- Shadow transcripts are **bounded**: an LRU of **3** non-pinned sessions (**`ShadowTranscriptCache`** in **`external/ui/src/ui/chat/sessionTranscriptCache.ts`**). The viewed session and any session with a live stream are never evicted; an evicted session is re-fetched on the next visit with no extra request compared to today. Message rows and **`Markdown`** are memoized (**`React.memo`**, **`useStableHandler`**), so unchanged rows skip re-rendering while a token streams (**`MessageList`** maps the slice of the transcript window, see **Long sessions**; plan, permission and question rows are not memoized). Transcript rows carry no **`content-visibility`**: letting off-screen rows skip layout sized every row above the opening screen from a fallback guess, so the scrollport was short by about a sixth on a long session and scrolling up pushed the position down as the real heights arrived. See **`DESIGN.md`** (**Multi-session streaming and Stop**).
- **Server activity is separate from the local stream reader.** The UI reads **`GET /coddy/sessions/{id}/activity`** on session open and reconnect, regardless of whether the filtered or paginated **History** list includes that session. **`chat/useSessionTurnActivity`** skips both activity and queue hydration while this tab's own POST awaits admission. A running turn keeps **Stop** and queueing available even without a local reader; losing or closing the reader does not prove the turn ended. A **`turn_ended`** overlapping this tab's pending or admitted POST requires fresh REST activity confirmation before the UI declares idle.
- **Stop generation** always calls **`POST /coddy/sessions/{id}/cancel`** with **`{"continue_queue":true}`** and aborts this tab's streaming **`fetch`** of the turn right after sending it, not after the answer. A browser keeps six HTTP/1.1 connections per host across all of its tabs; with a few tabs of Coddy open, event and turn streams can hold every one of them, and the cancel request would wait for the connection this reader holds. The turn keeps running on the server without the reader. A failed request shows an error, keeps the running state and **Stop** available for a retry, and the tab rejoins the turn through the composer relay. With **`queueContinued: true`**, the UI reattaches through the composer relay to the same turn generation without waiting for another **`turn_started`**. It does not drain or resubmit queued messages locally. Without that flag, success acknowledges full cancellation; the UI waits for the server's turn completion or a fresh activity snapshot reporting idle before treating the session as stopped. Existing generation guards remain in place. The server persists **partial** assistant **`content`** for that turn when tokens had already arrived. **`GET /coddy/sessions/{id}/messages`** may return an older snapshot briefly; the UI **merges** with local shadow or visible rows when the response is only a prefix (**`mergeTranscriptPreferLocalSuffix`**, **`keepLocalTranscriptIfServerEmpty`** in **`external/ui/src/ui/chat/transcriptServerSnapshot.ts`**). The transcript is cleared on fetch failure **only** when the failed load targets the **currently viewed** session so Stop does not wipe the chat.

- **Tool calls keep their outcome.** When Stop interrupts a turn before a queued call starts, its saved result is `cancelled` / **not executed**. A call already running keeps its actual outcome: cancellation does not roll back side effects. For an older transcript with a missing result, the request sent to the provider gets a fixed placeholder that warns of an **unknown outcome**; the old transcript and its UI rows stay unchanged. A permission answer that arrives after a newer user message is stale: it clears that gate, records the call as cancelled when possible, and does not run the tool or rewrite the newer message. Malformed or ambiguous call IDs and results produce a local diagnostic instead of a provider `400`. Use **`/compact`** or start a new session to recover, and do not blindly replay a side-effecting call whose outcome is unknown.

![A failed cancellation remains retryable while the turn still runs](../assets/message-queue/stop-queue-cancel-failed-dark-1280.png)

*Cancellation failed; the turn still runs and Stop remains available for another attempt.*

Session title

- UI shows the session title in the chat header.
- When the title is missing, UI shows `New chat`.
- Title is editable inline. On blur the UI saves via `PATCH /coddy/sessions/{id}`.
- While a new chat is being named, the header shows a shimmering bar where the title will be instead of the first message ([Session list](#session-list)).

### Per-session model

![The stream switch of a model row in Settings](../assets/settings-model-stream-toggle-dark-1280.png)

*The stream switch of a model row in Settings*

- **New chat** defaults **Model** from cookie **`coddy_llm_model`** when it names a configured backend, else the alphabetically first YAML row. A typed **`/model <id>`** in a sent message is a pick on this surface too and writes the same cookie (turn-scoped **`--once`** / **`--count`** forms do not).
- **Opening a session** restores **Model** from the **`settings`** snapshot of **`GET /coddy/sessions/{id}/messages`** (the session's own model; the top-level **`model`** names what a running turn holds), never from the cookie: the cookie and the start page's pick are the default of a new chat only.
- Changing **Model** writes the cookie (default for the next **New chat**) and **`PATCH`** **`selectedModelId`** on the active session. ReAct turns still send **`metadata.model`** on **`POST /v1/responses`**.
- **Many models / long names** — backend ids are **`vendor/model`**. When more than one vendor is configured the menu groups rows under an uppercase vendor header and each row shows only the model name (full id stays in the row tooltip). The vendors keep the order of the configuration and each vendor's models read alphabetically, versions compared as numbers (**`gpt-5.6-luna`**, **`gpt-5.10`**, **`gpt-6-astra`**), so a model added to **`models[]`** later lands where its name puts it rather than at the bottom of its group; **Enter** in the filter takes the first row in that order. On desktop the list scrolls with a ~5-row cap. When there are **more than 5** backends a **filter input** appears at the top (auto-focused) that matches the vendor, model name, or full id (case-insensitive); **Enter** picks the first match, **Escape** closes, and an empty result shows a “No models match …” notice. Every menu of the composer (**Mode**, **Model**, **Reasoning**, **Permission**) closes on **Escape**, with the filter or without it, wherever the focus is. Filter/group/threshold logic is in **`chat/llmModelMenu.ts`** (unit-tested in **`llmModelMenu.test.ts`**; menu wiring covered by **`ComposerModelMenu.test.tsx`**).
- **Mobile sheet** — on narrow/mobile shells (the **`max-width: 1199px`** shell-stack breakpoint) the **Mode** / **Model** / **Reasoning** menus open as a **full-width bottom sheet** over a dimmed scrim — the same pattern as the slash (**`/`**) and **`@`** pickers — instead of a cramped anchored dropdown. The filter and grouping still apply inside the sheet. Desktop keeps the anchored dropdown.

### Per-session reasoning level

![The reasoning level dropdown in the composer, levels fetched from the provider](../assets/reasoning-levels-dark-1280.png)

*The reasoning level dropdown in the composer, levels fetched from the provider*

- A **Reasoning** selector appears in the composer next to **Model** **only** when the active model exposes **`reasoning_levels`** from **`GET /v1/models`** (reasoning models such as gpt-5 / o-series / Claude thinking models). Levels are derived from **`models[].reasoning_levels`** (Codex uses the account catalog before model-id detection when unset) and propagated through **`ModelInfo.reasoningLevels`** → **`llmReasoningLevels`** in **`App.tsx`** → **`Composer`**.
- **New chat** defaults the level from cookie **`coddy_llm_reasoning`**, then the model's **`reasoning_default`**, then **`medium`** (or the first offered level). **Opening a session** restores it from the snapshot's **`settings.reasoning`**, never from the cookie; a session running with thinking off shows **Off** when its logical model enabled **`allow_reasoning_off: true`**, and a session with no level of its own on a model with no **`reasoning_default`** shows **`medium`** or the first level, on entering and after every later snapshot, without sending it until a level is picked. The menu offers **Off** for a session whose snapshot names it. Switching to a model that does not offer the current level clamps it to a valid one (see **`pickReasoningLevel`** in **`chat/reasoningSelection.ts`**).
- Changing the level writes the cookie and **`PATCH`** **`selectedReasoning`** on the active session; ReAct turns also send **`metadata.reasoning`** on **`POST /v1/responses`** so a brand-new session applies it on the first turn.

### Session settings: permission chip, turn overrides, live mirror

![The composer after a bypass from the dialog: the selectors end with a red Bypass chip, followed by "neuraldeep/qwen3.6-35b-a3b, 2 turns left"](../assets/session-settings/session-settings-composer-bypass-dark-1280.png)

*The composer after the session was switched to bypass from a permission prompt and the model changed for two turns.*

- The composer mirrors the session's settings snapshot ([Session settings](../features/session-settings.md)): **`settings`** on **`GET /coddy/sessions/{id}/messages`** and on the **`PATCH /coddy/sessions/{id}`** answer, and **`event: session_settings`** on the turn stream and on **`GET /coddy/events`**. **`chat/sessionSettings.ts`** parses it; **`App.tsx`** keeps the highest **`version`** per session (**`isNewerSettings`**), so the same change arriving down both connections, or an answer arriving after the event of a later change, is applied once and never rolled back.
- **Mode**, **Model** and **Reasoning** follow a change made anywhere - a typed command, the permission dialog, the model's **`switch_model`**, a console or an editor on the same session. Every **`POST /v1/responses`** carries **`metadata.settingsVersion`**, the version the tab last applied; the server ignores the tab's **`model`** / **`reasoning`** / mode when a newer snapshot has been published since, so a stale tab cannot undo a change it has not seen.
- **Mode**, **Model** and **Reasoning** belong to the session on screen. A new chat starts with the mode and model you last picked in this browser. It also keeps the last reasoning level if the model supports it. If you have yet to pick a mode, it starts in **Agent**. When you open an existing session, the controls show that session's saved settings (**`settings.mode`** for the mode). While the opened session is loading, the selectors still show the session left, and a prompt would carry their mode, **`metadata.model`** and **`metadata.reasoning`** with no **`settingsVersion`** of the opened session, so the server would keep them: **Send** and **Enter** wait until the session's own snapshot is applied, and the draft stays in the field. A read that fails is tried again after 1, 3 and 9 seconds and then every 30 seconds while the chat stays open. After a **404** the browser checks again in one second. The address opens as a new chat only after two consecutive **404** responses. History lists one page at a time, so a session absent from the list may still exist. A message for a running turn still joins the queue, which carries none of them. Contract: **`App.settingsPerSession.test.tsx`**, **`Composer.sessionLoading.test.tsx`**, **`features/web_ui_session_settings.feature`**.

![Saved mode and reasoning level in a new chat](../assets/web-ui/new-chat-preferences-dark-1280.png)

*The new chat keeps Ask mode and High reasoning selected in the previous session. Dark theme, 1280 px.*

- The **permission chip** (**`data-testid="composer-permission"`**) is the last selector of the row, after **Model** and **Reasoning**: **Ask first**, **Accept edits** or **Bypass**, the last in red with a glow, its tooltip naming the mode new sessions start in (*new sessions start in: bypass*). Its menu calls **`PATCH`** **`permissionMode`**, and the session's new mode also becomes the mode new sessions start in. On a new chat - the start screen or a draft, before a session exists - the chip names the mode a new session starts in, the one chosen last on any surface: **`permissionMode`** of **`GET /coddy/info`**, read through the active environment (the local server, a remote, a node behind a relay's mount) and read again on every **`config_reloaded`** and every reconnect of **`GET /coddy/events`**, and moved by **`configuredPermissionMode`** of every newer **`event: session_settings`**, whichever session it is about. A pick there is held and sent as a **`/permissions <mode>`** line ahead of the first message unless it is that mode; while that mode is not known (no answer yet, a server that does not say) the pick is always sent, so an explicit **Ask first** while new sessions start in **`bypass`** is never dropped, and with no pick the mode the chip shows is sent, so the first turn never runs under a mode the page could not name. A first message the server never took keeps the pick for the next try into the same session. Contract: **`App.permissionDefault.test.tsx`**.
- The **toolset chip** (**`data-testid="composer-toolset"`**) follows the permission chip while the configuration has a toolset preset, and is not there otherwise: it names the toolset the session runs with (**All tools** for none) and its menu lists the presets and **All tools**, the choice going out as **`PATCH`** **`selectedToolset`** ([Toolsets](../getting-started/configuration.md#toolsets)). For an open session it reads **`toolset`** and **`toolsetChoices`** of the snapshot; on a new chat it reads the presets from **`toolsets`** of **`GET /coddy/info`** and names the toolset of the chosen model (**`toolset`** on its **`GET /v1/models`** row) until another is picked, and a pick there goes with the first message as **`metadata.toolset`**. Both are read again on **`config_reloaded`**, so a preset added in Settings brings the chip without a reload. Contract: **`App.toolset.test.tsx`**, **`Composer.test.tsx`**.

![The start screen on a small local model: after the permission chip, the toolset chip names coding, its menu open](../assets/session-settings/composer-toolset-dark-1280.png)

*A new chat on a model that names the coding toolset: the chip after the permission chip, with its menu of the presets and All tools.*

- The **overrides line** (**`data-testid="composer-overrides"`**) lists what is changed for the next turns (**`stub/qwen3.8-demo, 2 turns left`**, **`plan this turn`**), with the full list in its tooltip; it shrinks with an ellipsis on narrow shells rather than pushing the send button off the bar.
- A prompt of settings commands only runs no turn: the stream ends with **`coddy_meta.settings_only`**, the tab drops its optimistic user and assistant rows and re-reads the transcript. The change shows on the selectors and the overrides line, and the transcript gets no row for it.
- A **SYSTEM** notice row is left only by a change the agent made itself: its **`switch_model`** call, a skill's frontmatter (`Model: stub/qwen3.8-27b for this session`). What the user picks - a selector, a command, the permission dialog, the model and the mode a console or **`coddy -p`** started the session with - is on the selectors already; the rows a session saved by an earlier version holds for such changes are not shown.

### Settings: reasoning levels for a logical model

Functional checklist for **Settings -> Logical models -> Reasoning levels**
(**`ReasoningLevelsField.tsx`**, **`useReasoningLevels.ts`**):

- The field owns the three states of **`models[].reasoning_levels`** and names the current one in a status line: **key absent** (automatic detection), **`[]`** (the composer **Reasoning** selector is hidden for this model), and a **non-empty list** (exactly these levels are offered). The generic array editor cannot express the first state, so a model added through Settings could otherwise never go back to auto-detection.
- **Fetch reasoning levels** calls **`GET /coddy/config/reasoning-levels?model=<id>&provider_type=<type>`** with the id currently in the form - the entry does not have to be saved yet - and fills the list with what the gateway detects, under the same Codex remap the composer applies (**`minimal`** becomes **`none`**). **`provider_type`** is the type of the provider row the id points at, taken from the settings document being edited rather than from the saved config, so a provider that is not saved yet or whose type was just changed resolves the way it will after **Save**. The button is disabled until a model id is present. An **`acp`** provider is asked instead of guessed from the id: the levels are the values of the agent's **`thought_level`** option for the model it is currently on. The fetch does not select another of its models, so the agent's saved parameters stay as they are, and a different model is reported as nothing detected. A provider not saved yet cannot be asked because the request does not carry its agent command, so the field gets an inline error rather than levels guessed from the id.
- For Codex, each row suggests the levels returned by **Fetch reasoning levels**. You can remove a level and pick it again or type a value by hand. Changing the model ID or provider type clears the suggestions from that request.
- A model id with **no** reasoning family leaves the field untouched and says so. Writing **`[]`** there would read as the explicit opt-out and hide the selector, which is the opposite of what the button was asked for. A failed request reports the error inline and also leaves the field alone.
- The status line describes the list the operator is looking at before it repeats fetch feedback: once a level is present (fetched or added by hand) it reads as the override, and the "nothing detected" / error messages only apply while the key is still absent. Retyping the model id, or editing the list by hand (add, change, remove a level), clears that feedback and abandons any answer still in flight; an answer that arrives after the id changed, after a manual edit, or after the row was deleted from the list, is dropped rather than written over the operator's newer choice, and an answer that does land is written through the field's newest `onChange`, so a sibling field edited while the request was pending (for example the **Stream responses** switch) keeps its new value (**`useReasoningLevels`** tickets every request, so one that answers after the field moved on resolves to **`null`**).
- **Use auto-detected** appears whenever the key is present and removes it, so the next save omits **`reasoning_levels`** and detection resumes. Removing the last level by hand is the way to reach the **`[]`** opt-out on purpose.
- The **`[]`** opt-out and the auto-detect default survive a Settings save in both directions: **`ModelEntry.ReasoningLevels`** and **`ModelJSON.ReasoningLevels`** are **`*[]string`**, so an omitted key stays omitted in the written **`config.yaml`** instead of being serialized as **`reasoning_levels: []`**.

### Per-session workspace (folder / branch / worktree)

![Choose folder above the message field in a new chat](../assets/ui-folder-picker/folder-picker-loading-dark-1280.png)

*Choose folder opens the folder menu while Coddy loads the workspace details.*

![The Open folder dialog with the filter collapsed and its button beside the path, New folder and Show hidden on the left of the footer](../assets/ui-folder-picker/folder-picker-after-dark-1280.png)

*The Open folder dialog with the filter collapsed and its button beside the path, New folder and Show hidden on the left of the footer*

![The new-folder modal over the folder browser](../assets/ui-folder-picker/folder-picker-new-folder-modal-dark-1280.png)

*The new-folder modal over the folder browser*

![The Open folder dialog on a phone with the filter collapsed and its button beside the path, opened where History opens](../assets/ui-folder-picker/folder-picker-phone-dark-390.png)

*The Open folder dialog on a phone with the filter collapsed and its button beside the path, opened where History opens*

- Before the first message the folder, the branch and the worktree are **picks on the plate over the composer** (**`WorkspaceChips.tsx`** inside the plate's pick mode, helpers in **`chat/workspaceContext.ts`**): the **folder** (main project basename and path for a worktree, otherwise the current folder), the **branch** (current git branch) and a **worktree checkbox**, the last two only when the workspace is a git repository. The composer card itself has no chip row, so the field starts at its top. The session cwd remains inside its worktree.
- **One line**: on any screen, you can choose a folder in a new chat or open the file tree after switching chats without waiting for Git details. Long folder and branch names end in an ellipsis. Hovering over a selector or opening its menu highlights it. The Git count appears only after a session starts. On touch screens and phones, selectors and the checkbox are **36px** tall. The Git count has a **40px** touch target.
- Opening a chat reads its folder with **`GET /coddy/workspace/context`** and the **`X-Coddy-Session-ID`** header.
- **New chat folder**. On first use, Coddy opens the home directory (`~`) of the user running the server. Click the folder name above the composer to pick another folder. The browser remembers the last pick for each environment (`coddy_workspace_dir`). If that folder no longer exists, Coddy opens the home directory again. Drafts and folder buttons in History use their own paths. A remembered folder or Desktop handoff in a linked worktree opens the main checkout. A worktree you pick explicitly stays selected. The browser remembers the worktree checkbox across folders (`coddy_worktree`). Coddy checks the current branch again when the tab regains focus.
- **A new chat follows the folder it picked**: before the first message there is no session, and the pick is kept in **`App.tsx`** (**`pendingWorkspaceRef`**, mirrored in the **`pendingWorkspacePath`** state) and applied on the first send. Everything the composer lists while you type is asked for that folder: every cwd-scoped request (**`/coddy/slash-commands`**, **`/coddy/mentions`**, **`POST /coddy/mentions/check`**, **`/coddy/workspace/file`**) carries **`cwd=<folder>`** next to **`X-Coddy-Session-ID`** (helper **`chat/workspaceScope.ts`**), so the **`/`** menu lists that folder's **`.coddy/skills`**, **`@agent:`** its subagents and **`@`** its files. The known skill names that mark a **`/name`** as a skill in the composer and in the transcript follow the same folder: another pick drops them at once and asks again, and an answer for a folder left since is discarded; a slower preview of an earlier pick never paints over a later one. Settings → Skills and Subagents list the same folder.
- **The first message shows at once** (issue #357): the chat opens on it in the frame it is sent, with the live line under it reading `Preparing the session…`, while the folder and the branch picked on the start screen are applied and the server brings in the session's MCP servers. A folder or a branch that cannot be applied is not given up on silently: nothing is sent into another workspace, the start screen comes back as the message was sent from it - the picks, the text and the files in place - and says why under the composer (`The workspace could not be prepared: … The message was not sent.`), so sending again applies the picks again. The text waits on the start screen even when you went to another chat while the picks were being applied, and the chat that was never started does not stay in History.
- **Chosen once**: folder + branch + worktree are set before the conversation starts. Once the transcript has messages (**`workspaceLocked`**) the picks give way to [the plate of a running chat](#the-plate-over-the-composer), which names where the chat works; the server answers **409** to **`POST .../workspace`**, and a turn already in flight answers **409** as well. A running chat still moves through a turn: the agent's `worktree_open` and `worktree_exit`, and the `/worktree` command, including `/worktree exit` to return to the main checkout ([Git worktrees](../features/worktrees.md)).
- **The folder pick** opens the **Recent** menu (Claude Desktop style): MRU folders from **`localStorage`** **`coddy_workspace_recents_v1`** (**`chat/workspaceRecents.ts`**, at most 20, and a folder inside a linked worktree of a project already listed never adds a second row for the same project), current workspace marked with **✓**, a local filter field for a long recent list, then **`Open folder…`** at the bottom which opens the **folder browser modal** (**`WorkspaceFolderModal.tsx`**) fed by **`GET /coddy/workspace/folders?path=`**: rows navigate into folders, **`..`** goes up, **Open** picks the currently browsed folder, **Cancel** dismisses. The folder list is the dialog's only scrollport: it is the one child allowed to shrink (**`min-height: 0`**), so **Cancel** / **Open** stay reachable on a short browser window instead of being clipped by the dialog's height cap, and a wheel gesture past the last folder stays in the list instead of scrolling the page behind it. Verified in WebKit with **`external/ui/scripts/webkit-scroll-check.mjs`** (see below).
- **Filtering folders**: the filter starts collapsed. Click the funnel button to the right of the path or press **`/`** outside a text field, while the new-folder modal is closed, to focus the filter below the path. The empty field shows a **`/`** hint when unfocused, except on touch-only devices. Type any part of a name to filter the loaded folders, regardless of case. Typing sends no requests and never searches subfolders. The **`..`** row stays visible. If nothing matches, the list reads **No folders match**. Delete the text to restore the full list, or click the button again to also collapse the field. **Escape** closes the new-folder modal first when it is open, then clears and collapses the filter even if empty, then closes the dialog. **Show hidden** keeps the query. Changing folders, creating a folder or reopening the dialog clears and collapses the filter. The drive list has neither the button nor the field.
- **Size**: a centred card 560px wide (less on a narrow window) from the tablet width up; on a phone it opens where History opens, as the same glass panel under the top bar, so the folder list gets the full height of the screen. The head is drawn like the heads of History and the Scheduler, and the field, the rows and the buttons use the app's font.
- **Links to folders**: a directory symlink in the list carries an arrow on its folder icon and its target after the name (**`→ /path/to/target`**), so a link does not read as an ordinary folder; clicking it browses the link's path.
- **New folder**. Click **+** at the bottom left. A dialog shows the current folder's path. Enter a subfolder name and press **Enter** or click **Create folder**. On success, the browser shows the contents of the new folder from the **`POST /coddy/workspace/folders`** response. Click **Open** to select it. Before submitting, press **Escape**, click **×** or **Cancel**, or click outside the dialog to return focus to **+** and keep the filter. While the button reads **Creating…**, you cannot close the dialog or submit again. If the name is taken (**409**) or another error occurs, the path and name stay unchanged, a message appears below the field and focus returns to the name field. **+** is unavailable in the drive list and while the folder list loads.
- **Leaving the drive (Windows)** — **`..`** from a drive root opens the **drive level** (**`?path=:drives:`**, **`drives:true`** in the response): one row per volume (**`C:`**, **`D:`**, …), no **`..`** above it, and **Open** disabled because it is a place to navigate, not a workspace. The **path row is an editable field** (**`workspace-modal-path`**): typing or pasting a path and pressing **Enter** jumps there, surrounding quotes from Explorer's *Copy as path* are stripped (**`cleanPathInput`**), and while the field holds an unvisited path the primary button reads **Go** instead of **Open**, so a pasted path is never mistaken for the folder being opened. The browser starts at **`pathParent(ctx.path)`**, which keeps the current drive (it used to collapse Windows paths to **`/`**). Picking calls **`POST /coddy/sessions/{id}/workspace`** **`{"path"}`** — the session cwd switches and persists; skills, project rules, slash commands, configured MCP servers (re-dialed for the new workspace through its trust gate, the old workspace's closed) and the SessionStart hook context re-derive from the new cwd.
- **The branch pick** opens the branch list (current first, marked selected) with a local filter for long lists. Picking one posts **`{"branch", "worktree": <checkbox>}`**: in-place checkout by default, or a dedicated feature worktree under **`<repo>/.coddy/worktrees/<branch>/`** when the checkbox is on. With remotes configured, worktree creation fetches `origin`, starts a new branch from the fresh `origin/HEAD` default and refuses the default branch or one tracking it. With no remotes, a new branch starts at `HEAD`. Without the checkbox, selecting a branch already checked out in another worktree jumps there (including back to the main checkout).
- **The branch list is fresh**: every time it opens, the list shows the branches it already knows - the local ones and the remote ones as the last fetch left them - and fetches every configured remote of the repository in the background (**`POST /coddy/workspace/fetch`**, the folder the new chat picked or the session's). A spinner at the right end of the filter field says the fetch is running; the rows stay on screen and can be picked meanwhile, so the menu keeps the size it opened with. When the fetch answers, the list shows the branches as git has them after it, so a branch pushed since the last fetch joins the list without a terminal, and one deleted on its remote since leaves it (a local branch of that name stays, it is yours). A branch picked before the fetch answers stays the choice. Only a list with no branch to show yet reads **Fetching branches from the remotes…** while it waits. The fetch is `git fetch --all --prune` without tags: it only moves remote-tracking refs and never checks out, resets, merges or touches the working tree, the index, local branches or tags. It uses the repository's own credentials (a credential helper, the ssh agent) and never asks for one, in a terminal or in an askpass dialog; without the git binary only remotes that need no credentials, or take ssh keys from the agent, can be refreshed. The whole refresh is bounded to 20 seconds, past which it counts as failed.
- **Branches only on a remote** are in the same list as the local ones, in one alphabetical order after the current branch, named as a local branch would be (**`feature/search`**, not **`origin/feature/search`**) and marked with a cloud at the start of the row; a branch you already have locally is listed once, as the local one, and a name that several remotes carry is listed once too. Picking one creates the local branch tracking the remote one - origin's when origin has it, else that of the first remote by name - in place or in a worktree as the checkbox says; before the first message the plate shows the pick and the branch is made when the chat starts.
- **A failed refresh** (no network, a refused login, a remote that does not answer) keeps the list it had and says so in an amber note over it, **Could not refresh the remote branches. The list may be out of date.**, with git's first line of the reason under it and the whole of it in the note's tooltip. The workspace stays usable: the branches listed can still be picked.

![The branch list while the remotes are fetched: the branches it already knows stay listed and pickable, a small spinner at the right end of the filter field](../assets/ui-branch-menu/branch-menu-refreshing-dark-1280.png)

*While the remotes are fetched, the list stays and the spinner in the filter field marks the refresh*

![The branch list after the refresh: the current branch first, then local branches and branches only on a remote in one alphabetical list, a cloud opening each remote-only row](../assets/ui-branch-menu/branch-menu-remote-dark-1280.png)

*The branch list after the refresh: branches only on a remote are marked with a cloud*

![A refresh that failed: an amber note over the list with git's reason, the cached branches still listed and pickable](../assets/ui-branch-menu/branch-menu-fetch-failed-dark-1280.png)

*A refresh that failed keeps the cached list under a warning*

- **Worktree checkbox** (**`composer-worktree-checkbox`**, real **`input[type=checkbox]`**) is the worktree preference; when the session already runs inside a linked worktree it shows checked and disabled. The web UI sends `metadata.worktree: true` when the workspace is in a Git repository and the Worktree checkbox is checked. If the folder is already in a linked worktree or Git can open one there, the server adds a system instruction to work in a dedicated worktree on a branch for the task and not to create or switch branches in the main checkout.
- **History folder grouping** uses the main checkout path returned as `repoRoot` on each git session row. A conversation in `main` and conversations in its worktrees appear under one project heading, while each session keeps its own cwd. See [Git worktrees](../features/worktrees.md).
- **Pre-session (draft/home)**: picks are stored client-side, previewed via **`GET /coddy/workspace/context?path=`**, and applied to the new session id on first send before **`POST /v1/responses`**. Returning from a project conversation to the start screen keeps that conversation's folder as the next-chat preview; switching to another session drops pending picks.
- Errors (missing folder **400**, git conflicts / locked workspace **409**) keep the current chips; the context is re-fetched to stay truthful.
- Automated checks: **`chat/workspaceContext.test.ts`**, **`chat/workspaceRecents.test.ts`** (helpers), **`chat/WorkspaceChips.test.tsx`** (chips, menus, the refresh behind the open branch list, the warning, remote rows, modal, lock), **`App.workspaceHome.test.tsx`** (which folder a refresh is asked for, and that a branch picked during it stays the choice), the scenario of the branch list during a refresh in **`features/web_ui_menus.feature`**; backend behavior is specified executable in **`features/workspace_switching.feature`** (godog), the fetch itself in **`internal/gitws/remotes_test.go`** (every remote, prune, nothing local touched, the refspec guard, the deadline, both git backends).

### Branch creation and commit history

The branch menu offers **Create branch…**. Enter a branch name and choose **Create and switch**. Coddy creates a local branch at the checkout's current HEAD and switches immediately, before the first message. This action uses the current checkout even when the worktree checkbox is on. Git keeps uncommitted files when it can; an invalid or existing name leaves the dialog open with the error.

![The create branch dialog in the dark theme](../assets/web-ui/git-branch-create-open-dark-1280.png)

**Commit history** in the same menu opens the commit graph. After a conversation starts, click the branch name on the plate over the composer to open the graph. Creating or switching branches through the plate stays locked once the conversation starts.

The graph shows branch and merge lines, HEAD, local and remote branch labels, tags, commit descriptions, dates, authors and short hashes. It reads 100 commits at a time; **Load more** adds older commits, and **Refresh graph** starts again from the newest ones. It reads local history without fetching or changing the checkout. The UI checks `gitHistory` on the selected agent, including through nested Swarm relays, and uses `gitCli` for older agents that omit `gitHistory`.

![Commit history with a merge and branch labels in the dark theme](../assets/web-ui/git-graph-open-dark-1280.png)

On a phone the table scrolls horizontally inside the window. The title and close control stay in view. Both dialogs use the shared theme tokens and support Escape, keyboard focus within the dialog, and focus returning to the branch control.

![Commit history on a narrow screen](../assets/web-ui/git-graph-open-dark-390.png)

Run `npm run check:git` in `external/ui` after building with `http,ui`. The check uses an isolated repository and no LLM, drives both dialogs on wide and narrow screens in light and dark themes, and checks transcript alignment. Set `CODDY_ENGINE=webkit` to run it in WebKit.

## Session list

In **History**, group chats by project or folder and choose **Export project** from the heading's **⋮** menu. If the project has no chats, select it in the filter menu first. The filter menu also offers **Import project**, even when History is empty. A session ZIP opens the existing session import dialog; a project or source ZIP opens the project import preview. The selected node owns the operation. For the project archive options and destination, see [Projects](../features/workspace-groups.md).

In **History**, choose **Export** from the saved chat row's **⋮** menu to open **Export session**. To import, select **Group by → Folder** and choose **Import session** from **⋮** immediately to the left of **+** in the folder heading. The **Import session** dialog fills in the full folder path and defaults to **No project** in the **Project** field. Selecting a saved project fills in its primary folder from the server. Selecting **No project** restores the original folder. See [Session export](../features/session-export.md#transfer-a-session-archive) for exporting and importing archives, including what to do when History is empty.

![History grouped by folder, with a plus on the heading](../assets/sessions-history-grouping-dark-1280.png)

*Grouped by folder: the heading is the folder name, and the plus beside it starts a new chat in that workspace. The pinned row sits on top under Pinned*

![Folders with chats on later pages](../assets/web-ui/history-folders-dark-1280.png)

*The api folder appears before any of its chats have loaded.*

![Group and list controls in History](../assets/web-ui/history-groups-dark-1280.png)

*Load more reveals chats in this project. Load next page fetches the next part of History.*

![The pinned group, mid-drag by the row itself](../assets/sessions-history-pinned-dark-1280.png)

*Pinned conversations lead every mode as one group, dragged into order by the row itself; the row being moved fades and the one it would land on is picked out*

![History while a new chat started with a slash command is being named: a shimmering bar for its title and two for its tags](../assets/session-title-naming-dark-1280.png)

*The chat started with `/rpa-init` while the describe call works out its name: its History row holds a placeholder for the title and the tags instead of the command.*

![The row menu of one conversation](../assets/sessions-history-row-menu-dark-1280.png)

*One control per row: pin, rename and tags, then a rule and the two that take the conversation out of the list, with delete in the destructive colour*

![The tag editor of one conversation](../assets/sessions-history-tag-editor-dark-1280.png)

*The labels of one conversation: a cross on each chip, a box that offers the words this history already files under, and the folded spelling the typed one will be stored as*

![History search by reply text](../assets/web-ui/history-search-late-message-dark-1280.png)

*Searching for `lavender` finds a chat where the word first appears in the assistant's second reply.*

![The History filter menu](../assets/sessions-history-filters-dark-1280.png)

*Each row names its question and the answer in force; only a value moved off its default is coloured, and the choices open beside the row. Here **CLI runs** is chosen, and the list holds only the runs scripts started with `coddy -p`*

![The History filter menu on a phone](../assets/sessions-history-filters-phone-dark-390.png)

*On a phone neither side of the menu has room for a list, so the choices fold out under their row, inside the screen*

![The shared confirmation dialog before a chat is deleted](../assets/confirm-delete-chat-dark-1280.png)

*The shared confirmation dialog before a chat is deleted*

- **History** panel lists sessions via `GET /coddy/sessions` (still a **drawer**, not a persistent second column).
- Pagination uses `limit` and `cursor`, with **infinite scroll** for older rows.
- Press `/` to focus History search. When the field is empty and unfocused, you can also click the `/` button inside it. Once you type, the × button inside the field clears the query and keeps focus there.
- **History** searches without a model call. Enter words separated by spaces in any order. Each must occur somewhere in the same session. Coddy matches case-insensitive substrings in the ID, title, workspace path, tags and saved user and assistant messages. It skips automatic notices, compaction summaries, system messages, tool output, reasoning and attachment bodies. After a short pause, the browser sends **`q`** and gets session rows without message text. To search the archive, choose **Archived** or **All** under **Status**.
- **Projects** lists **All projects** first. Choose a project name to see only chats started in that project. Adding a folder to the group later does not bring its standalone chats into the project. Extensions can narrow the list further with `coddy.ui.registerSessionFilter` ([JavaScript extensions](../features/extensions.md)).
- **Everything that decides what the list shows is one control**: the sliders button at the right end of the search row opens a menu of filter rows (**`SessionsFilterMenu.tsx`**). It sits with the search because both narrow the list below; the drawer head keeps only its close button. Each row names its question and the answer in force, and its choices open beside it - hover a row with the mouse, or click or tap it, and the one before it folds; clicking the row the mouse has just opened keeps it open. The menu is rendered into the document rather than into the drawer, which clips what overflows it, so a submenu reaches past the drawer's edge. A list opens on whichever side has its whole width, the right first and the left near the window's edge; on a phone, where neither side has it, the choices fold out under their row inside the menu, and a tap on a row opens or folds it. The menu is never wider than the room left of its control, and with a list folded in it scrolls rather than run off the bottom of the screen.
  - **Projects** - **All projects** (the default), then the names of saved projects and projects from matching chats. The filter does not select a project for new chats.
  - **Status** - **Active** (the default), **Archived**, **All**: the **`archived`** query parameter.
  - **Environment** - **All**, **Local**, **Gateway**, **CLI runs**, then one row per configured remote. The first four narrow the listing of whichever server is being read (**`origin`**): every conversation, the ones opened on this host, the chats a messenger gateway is holding, or the runs of one-shot print mode (**`coddy -p`**), which every other row leaves out ([Sessions](../features/sessions.md#tags-and-the-archive)). They are a **filter**, so they reload nothing. A remote row is a **switch**: it points the whole app at that server, the same one the environment menu of the rail makes, and restores that environment's History preferences. Switching between remotes keeps the page open unless a JavaScript extension has loaded. Switching to or from Local reloads the page. The section is left out entirely when there is only one row to choose from.
  - **Group by** - **None**, **Date**, **Folder** (the default), **Projects**, **Tag**.
  - **Sort by** - **Last activity** (the default), **Date created**, **Name**: the **`sort`** parameter, each with the direction that reads naturally for its kind of value.

  A rule separates the rows that decide *what is listed* from the two that decide *how it is arranged*. A row's value is drawn in the **accent** colour only when it differs from the default. History remembers all five choices independently for Local, each remote and each swarm node. Local keeps its existing cookies (**`coddy_sessions_project`**, **`_group`**, **`_status`**, **`_origin`**, **`_sort`**). Remote choices live in **`localStorage`**, under keys of the form **`${cookie}::${envStorageSuffix()}`**. The suffix includes the full base URL and its path, without the environment name or token. A previously unused remote URL starts with the defaults and does not inherit Local's project filter. Returning to an environment restores its settings. Collapsed groups are stored separately per environment.
- **Grouping** preserves chat order within each group. History shows all headings with matching unpinned chats. If a group has no loaded chats yet, click its heading to load up to three pages, stopping at the first match. If it stays folded, click again to continue. If an extension filters individual chats, only chats it has checked contribute headings.
  - Each group initially shows up to ten chats. **Load more** reveals the next ten already loaded for that group. While any group has more rows to reveal, **Load next page** at the bottom of the list replaces automatic loading on scroll. Pinned chats and the ungrouped list have no such limit.
  - **Projects** puts chats started without a workspace group under **No project**. Pinned chats stay at the top.
  - **Date** buckets by local calendar day: **Today**, **Yesterday**, **Previous 7 days**, **Previous 30 days**, **Older**, and **No date** last for a bundle with no timestamp.
  - **Folder** groups chats by full path. When folder names match, each heading shows its path underneath. Click **+** next to a folder to resume its latest draft or start a new chat there.
  - **Tag** puts untagged sessions last.
- **What can be done to one conversation is behind its ⋮**: **Pin to the top**, **Rename** and **Tags** - the three that change where the row sits or what it says about itself - then below a rule **Archive** and **Delete**, the two that take the conversation out of the list, with delete in the destructive colour. An icon per action cost the title a button's width each and put a delete one mis-click away; inside the menu the actions have room for their words. One menu is open at a time, **Escape** closes it, and it is portaled out of the drawer so it is not cut off at the edge (it flips above the row near the foot of the window).
- **Pinned conversations are one group at the top**, headed **Pinned** and set apart by a rule, in every grouping mode: they are a single list the operator keeps by hand, not a stripe running through every group - the same conversation at the top *and* inside its folder would raise the question of which one dragging moves.
- **The pins are reordered by dragging the row itself**: with a mouse, press and move it (a plain click still opens the conversation); with a finger, hold the row for a moment, then drag (a quick swipe still scrolls the list). the drag is driven by **pointer events** (HTML5 drag-and-drop never starts from touch) and the list shows where the drop would land rather than a row following the pointer, which survives a scroll and costs no compositing layer. The dropped order is written with **`POST /coddy/sessions/pins/reorder`**, which takes the **whole** order, and a new pin goes **above** the ones already there. The row does not move on the client - the order is the server's answer - so the list is re-read after the change.
- **An archived conversation is dimmed in the list and cannot be written to**: its row is muted, and opening it replaces the composer with a notice saying it is archived and one button that takes it back out. Nothing is refused on the server - the archive is a shelf, not a lock - but leaving the composer there would invite a prompt that silently undoes the operator's own *not now*. The composer learns this from **`GET /coddy/sessions/{id}/messages`**, which carries **`archived`**: the session listing skips the archive, so the conversation on screen may be in no page the client holds.
- **Archiving** takes a conversation out of the working list without deleting it (**`PATCH`** with **`archived`**). The row leaves the list at once, the request goes behind it, and the list is not read again, so the rows scrolling has loaded and the place in the list stay where they were - the next conversation to archive is right there. A refused request puts the row back where it stood and says so on the row itself (*The conversation was not archived*), because the top of the list, where a list error shows, is usually out of view by then; the note goes when you try again or close History. A listing already on its way when the request settled cannot put the row back, and the next page starts one row earlier for each conversation archived out of the loaded part, so none falls between two pages. An archived row carries the archive **mark** beside its title - the state a conversation is in, not a label among its tags - and the same menu item puts it back. Archiving the conversation that is on screen swaps the composer for the same archived notice at once, and putting it back brings the composer back - the flag follows the **`PATCH`** answer, so it does not wait for the next transcript load. The **Status** filter remembers what it was set to, so a session put aside stays out of the way until the operator asks for it.
- **Tags** of a row render under its title as small chips (the title keeps the first line to itself). They are proposed by the title generation, edited by hand in the **Tags** editor of the row menu, and written by the model's own `session_describe` tool ([Sessions](../features/sessions.md#tags-and-the-archive)).
- **A chat being named** - the `POST /coddy/describe` call of a new chat's first message - shows a shimmering bar where its title will be, on its History row and in the chat header, and two short bars where its tags will be, instead of the first message (a `/rpa-init` token) or *New chat*. Both take the name and the tags the moment the call answers; an empty answer, a failure or 30 seconds without one end the placeholder too, and a name that arrives later still lands. The bars stand still under `prefers-reduced-motion`. A first message that runs a command is named by what the command does ([Sessions](../features/sessions.md#tags-and-the-archive)).
- **The tag editor is one component in both places that show tags** (**`SessionTagEditor.tsx`**): a cross on every chip, a box that offers the labels this history already uses (most used first, its own excluded, prefix matches leading), **Enter** to file what was typed, arrow keys and **Enter** to take a suggestion, **Backspace** on an empty box to drop the last chip, **Escape** to close. There is no Save: every change is a **`PATCH`** at once. The row takes the new set **before** the request, so a second gesture made while the first is still in flight builds on it instead of undoing it; the set the server answers with - folded to lower case, whitespace as hyphens, at most eight - then replaces it, so a chip never changes spelling one refresh later, and a refused write puts back what the row carried. The folded form of what is being typed is shown under the box only when it differs from what was typed.
- Indicators
  - A pulsing dot - the accent unread dot, a third darker - appears on every row whose turn is still running, the open conversation included. It also appears on a row with **background tasks still in flight and no turn running**, because detached work outlives the turn that started it and a row without the mark reads as finished; the dot's tooltip names which of the two it is. The count is **`backgroundRunning`** of the session listing (the model's own tasks, nothing finished, no system errand), and the listing is re-read on the turn events and on the drawer's poll, so a task that starts or ends **outside** a turn moves the dot on the next poll rather than at once. A turn waiting on a permission or a question shows that mark instead.
  - Every otherwise idle row has a transparent outline ring, so its title does not blend into a grouping heading. An accent dot replaces it only when a session completed while it was not the active chat. In simplified mode that finished-unread dot is translucent at half opacity; every other session mark keeps its usual look.
  - A turn that ends with a real error records **`lastErrorSeq`**. When its generation is newer than the session's read cursor, History shows a filled red dot; opening the session acknowledges it and changes the mark to a red outline. The outline stays until a later successful turn clears the error state. Both an unseen error and its acknowledged outline take precedence over the generic accent unread-completion dot.
  - A question mark icon appears when a session is waiting for user permission or an interactive question. It stays still: the turn is paused for a person rather than making progress. The question-pending event makes History re-read the session list immediately; the global event never carries question text, which stays on the composer stream.

![History rows with idle, unseen-error and viewed-error state dots](../assets/sessions-history-state-dots-dark-1280.png)

*History groups keep every row visually anchored: a finished session has a neutral outline, an unseen failed turn a filled red dot, and a viewed failure a red outline.*
- CRUD
  - Rename via `PATCH /coddy/sessions/{id}` setting `title`.
  - Delete via `DELETE /coddy/sessions/{id}`.
  - Create new chat starts on the home screen. Session id is created only on first send.

Session rename UX

- Title rename is done in the chat header, or from **Rename** in the row's **⋮** menu, which turns the row's title into a box with the name selected.
- On blur the UI saves via `PATCH /coddy/sessions/{id}`; **Enter** saves, **Escape** leaves the title alone.

Session delete UX

- Delete is a line of the row's **⋮** menu, set apart and in the destructive colour.
- Clicking delete shows one confirm dialog and then calls `DELETE /coddy/sessions/{id}`. The dialog opens with **Delete** focused here, so **Enter** finishes what the click started: **Delete** in the row's menu does one thing and the dialog asks about that one thing. Everywhere else the shared dialog still opens on **Cancel**, where a stray Enter must not confirm something nobody meant (**`initialFocus`** on **`confirm({...})`**).
- If the deleted session is **not** the one currently shown in the main chat, remove it from the list (and refresh from the server) and **keep the History drawer open**. Do not change the URL or clear the transcript for the session that stayed on screen.
- If the deleted session **is** the one currently shown, navigate to **new chat** (empty start screen, session hash cleared), **close** the History drawer, and clear composer-related state as for a normal home transition.
- Deleting more than one conversation at a time, and reading what each one cost, is **Settings -> Sessions** (below). History stays the place to *open* a session.

## Session dashboard

Open [Dashboard](dashboard.md) in the sidebar or at `#/dashboard`. The window over the chat groups the current server's sessions into four categories. When a turn ends but a subagent or background command is still running, the chat stays in **Working** with a **Background** label. On a phone, choose **More** > **Dashboard** and swipe sideways between columns.

Click a card to open the chat or right-click for actions. Hold Ctrl (Cmd on a Mac) to select several chats or Shift to select a range. Escape clears the selection or closes the window if nothing is selected.

## Settings: session management

![The session management table with the open conversation protected](../assets/sessions-management-table-dark-1280.png)

*Everything stored, the archive and the print runs included: a row says where it sits and what it is filed under, a terminal sign leads the title of a run `coddy -p` started, the **+** after its tags opens the same editor History uses, the two selects under the search narrow the archive and the source, the columns sort the whole listing, and the two icons beside the search are the only destructive controls*

**Settings -> Sessions** (**`#/settings/sessions_manager`**, **`SessionsManager.tsx`**, pure helpers in **`sessions/sessionManagerRows.ts`**) is the stored history as a table rather than a list to scroll, in a **Session management** fieldset whose (i) says what the table is for. It is a client-side tab like Appearance: the table reads and removes session bundles over **`/coddy/sessions`**, so it renders before the config schema has loaded. Its id is **`sessions_manager`** because **`sessions`** is already a config key - the storage directory, which this tab edits above the table (**Storage**) once the schema is in, saved with **Save all**.

- **Rows** come from **`GET /coddy/sessions?include_stats=true&include_print=true`**, 50 at a time with a **Load more** button. Each one shows the title with its **workspace** underneath, the **model** the session overrode (**`default`** when it never did, meaning whatever **`agent.model`** was at the time), the **message count**, the **total tokens** (input and output in the cell tooltip), and **created** / **updated** dates (the exact instant in the tooltip). A bundle stored before Coddy recorded a creation stamp shows **—** rather than a date invented from a later save.
- **Search** uses the History drawer's **`q`** filter, including multi-term matching across metadata and saved messages. The archive selector applies here too, and search input is debounced as you type.
- **Sorting** is the column headers: **Conversation** (title), **Msgs**, **Tokens**, **Created** and **Updated** are buttons, the sorted one carries a caret and an **`aria-sort`**. Clicking the column that is already sorted flips it; a different one starts where its kind of value reads naturally, a date or a count at its largest and a title at its first letter. The order goes to the server (**`sort`** and **`order`**) and applies to the **whole filtered listing before paging**, so **Load more** continues the sorted result rather than re-sorting a page.
- **The archive** is a select beside the search: **Working list** (the default), **Archive**, **Everything**. An archived row carries a neutral **archived** badge whose tooltip says when it was put aside. Conversations are archived from **History**, not here; this tab is where you look at what the archive holds and empty it.
- **The source** is a second select: **All sources** (the default), **Local**, **Gateway**, **CLI runs** (**`origin`**). Unlike History, the table lists the runs of one-shot print mode (**`coddy -p`**) with the rest, because this is where they are cleaned up, and such a row leads its title with a terminal sign whose tooltip reads **CLI run** ([Sessions](../features/sessions.md#tags-and-the-archive)). Both delete scopes reach print runs too.
- **Deleting is two scopes, never more**: a trash icon beside the search field removes the **ticked** rows (**`POST /coddy/sessions/bulk-delete`** with their ids), and an archive-box icon beside it empties the **archive** (**`scope: "archived"`**, with the open conversation named in **`except`** so the protection below holds even for a scope the server resolves), both behind the shared confirmation dialog. What each does is its **tooltip** and its accessible name, not a label on its face; the only text drawn is the **selection count** badge on the first, which a tooltip cannot show at a glance. The ticked rows are what the operator can see; the archive is a scope the server resolves, because the archive may hold more than the page does - which the confirmation says in words. There is no third button that reaches further than either.
- **Tags** render under the title as chips. Clicking one narrows the table to the conversations filed under it (**`tags`**), and a line under the toolbar says which tag is showing with a link that clears it.
- A row has **no delete of its own**: the tick and the one button are the whole per-row surface, so the scope of a destructive click is never ambiguous.
- **Emptying the page** is the header checkbox plus that one button. With more rows than a page holds, **Load more** first; the summary line under the table says how many are listed and how many are ticked.
- The **conversation you have open is protected** from every delete here, the archive scope included: its row is highlighted and marked **open**, its tick box is disabled with a tooltip saying why, the header checkbox passes over it, and emptying the archive spares it by name even when it is the one that was archived. The table cannot take the chat out from under you; close it or switch to another conversation first, then delete it from **History**.
- The **selection follows what the table shows**: the header checkbox ticks and unticks the rendered rows, and a search that hides a ticked row takes its tick with it (clearing the search brings the row back unticked). A destructive action never reaches a row that is off screen, and a tick cannot reappear later because it survived out of sight.
- A session that could not be removed - a turn of its tree was still running - is **reported** under the toolbar with its reason, and its row stays. The others are still gone: the request answers with **`deleted`** and **`failed`** separately.
- The list **re-reads after every delete**; nothing is reloaded. If the conversation on screen behind the panel was one of the deleted ones, the chat resets to a new one and Settings stays open on this tab.
- The table is the one horizontally scrollable element of the tab, so a narrow shell scrolls the columns instead of the page.

## Updating Coddy

In the web UI or desktop app, open **Update available** from the navigation rail. On a phone it is under **More**. On a server with a **System** tab, **Settings → System** also puts the update control next to the version. Open **Coddy updates** there to use **Check for updates** when automatic checks are off.

![Update available in the navigation rail](../assets/web-ui/update-rail-dark-1280.png)

*The arrow in the navigation rail opens the update dialog.*

The dialog shows the running version, the new release, its notes and the installation method. If Coddy cannot install the release in place, the dialog explains why and shows a command when one is available. The command is for you to run on the server. On a server without a password, anyone who can open the web UI can update it. When sign-in is configured, you must sign in first.

![The Coddy update dialog showing the versions, installation method and release notes](../assets/web-ui/update-dialog-dark-1280.png)

*Check the release notes and installation method before installing.*

Choose **Update** to start installation. If the server can restart from the web UI, review the counts of running sessions and background tasks before choosing **Restart now**. The restart pauses running sessions and keeps their partial answers. Continue them by hand once the server is back. Background tasks and preview servers stop. The page reconnects and reads the running version before it reports success.

On Windows or when the server requires a manual restart, the dialog reports that the update is staged. Exit Coddy and start it again manually. The dialog offers neither **Restart now** nor **Check for updates** while the update is staged.

## System (Settings tab)

**Settings → System** (**`#/settings/status`**, **`SystemSection.tsx`**) shows the state of the installation the web UI is talking to: what it is, how it was started, what runs, how much room the sessions disk has and what needs attention. It is a client-side tab in the head group, after **Sessions**, drawn before the schema loads and present in every `http ui` build; a relay's own home has none. It reads **`GET /coddy/status`** ([HTTP API](../reference/http-api.md#system-status)), so a node reached through a relay and a remote environment show that server, not the one that served the page. The version row opens the [update dialog](#updating-coddy). Update actions do not edit the configuration or mark Settings unsaved. It loads as a chunk of its own when the tab first opens.

![Settings → System at 1280 px: a band saying 3 need attention, Restart pending, Metrics exporter stopped and Relay unreachable, the note that the saved address applies after Coddy restarts, four charts of the last hour, then the installation, subsystems with a line about the relay, disk, activity and model providers](../assets/web-ui/system-attention-dark-1280.png)

*Settings → System with three items that need attention: a saved HTTP address that waits for a restart, the metrics exporter, which could not take its port and stopped, and a relay the node has not been registered with for over an hour, named in the warn line under the Subsystems rows. The blocks below the band are described in turn.*

- **Summary.** The first block. With problems it reads **N need attention** and lists them, each an item that moves the focus to its block: **Disk low** (**Disk full** at zero), a restart that is pending, a subsystem that stopped, a provider that keeps failing, **Relay unreachable** (it focuses the **Subsystems** heading). With none there is no summary at all: the blocks below already say so. **Partial** (a block could not be read, the disk for instance) and **stale** (the last refresh failed) always say what is missing or old, and partial combines with problems. It is the only live region of the page.
- **Restart notice.** A saved listen address (`httpserver.host`, `httpserver.port`, `swarm.host`, `swarm.port`) that the running process cannot adopt reads **Saved address `{address}` applies after Coddy restarts.**, with the address; another saved change that needs a fresh process, a surface that runs turns enabled in a process started without a session store, reads **A saved change applies after Coddy restarts.** Both link [Applying a saved address](../operate/serve.md#applying-a-saved-address). When a supervised process would restart into settings that cannot start, the notice reads **The saved settings can't start:** and the message of the check that refuses them.
- **This installation.** The version and revision (a release links its release notes), the build tags, the platform and Go version, how long it has run, **Started by** (the systemd service, the background daemon or the foreground) and the config file, with the home folder written as `~` and a button that copies its path. No other path is shown.
- **Subsystems.** One row for each subsystem the configuration enables: its state (running, starting, stopped, or kept: switched off and still running) and its address, a saved address that waits for a restart after the running one. The exporter's row says whether a scrape needs a token, never the token. A registration into a relay (`swarm.join`) that has been offline for 5 minutes adds a warn line for each relay, **Not registered with the relay `{relay}` for `{duration}`**.
- **Disk.** One meter (`role="meter"`) for the disk that holds the sessions, free space against its size. It warns below 512 MiB, the line the `CoddyDiskLow` rule of [Monitoring](../operate/monitoring.md#the-shipped-alert-rules) watches, and a failed read says **Not available**. The home volume is not shown. [Troubleshooting](../getting-started/troubleshooting.md#the-sessions-disk-is-almost-full) lists what to free.
- **Activity.** Turns running with the age of the oldest, the prompts waiting for an answer (permission prompts and questions), and unfinished background tasks by kind (commands, subagents, servers).
- **Last hour** and **Model providers since start** exist only in a binary built with the `metrics` tag, whatever `metrics.enable` says; without it neither is drawn and no placeholder stands in its place. **Last hour** is four charts in 15 second steps: model attempts a minute with the provider errors, attempt time, tokens a minute in and out, and turns running with background tasks. Successful attempts are drawn in the theme's green and errors in its red, so every theme keeps its own palette. A gap in a line is a sample with no value, and a time under a second is shown in milliseconds. The table gives each provider's attempts, provider errors in percent, average time and last failure since the process started. The series stay in memory and are cleared by a restart; [Monitoring](../operate/monitoring.md#the-system-page) says where they come from. On a phone each chart is a one-line sparkline with its latest value.

  ![Settings → System in the Light theme with nothing to report: no summary, the four charts of the last hour first, then the installation, subsystems, disk, activity and the table of model providers](../assets/web-ui/system-clear-light-1280.png)

  *Nothing needs attention, in the Light theme, after an hour of model traffic: each chart is an hour wide and starts where the samples start, so a process younger than an hour draws its lines on the right of the plot. The table gives each provider's attempts, errors, average time and last failure.*

  ![Settings → System on a 390 px phone: the attention band with three items, the saved-address notice and each chart as a one-line sparkline with its latest value](../assets/web-ui/system-attention-dark-390.png)

  *The same tab on a phone: each chart is a one-line sparkline with its latest value.*

  ![Settings → System of a binary built without the metrics tag: the installation, subsystems, disk and activity blocks, and no charts or providers table](../assets/web-ui/system-nometrics-dark-1280.png)

  *The tab of a binary built without the `metrics` tag: no charts, no providers table and no placeholder in their place.*

- **Attention badge.** The rail entry shows the number of items after its label, and the phone tile at its top right, where the tile's description reads **N need attention** in place of its blurb. There is no badge at zero, after a 404, a 401 or a failed read. The number is the length of the `attention` list of the status document the tab shows, so the two agree, and a relay that is offline counts once; the browser has no rule of its own. Settings reads the status once when it opens, and the badge then follows the reads the tab and **Save all** make: nothing polls for it, and nothing is read while Settings is closed. Through a relay mount it is the node's, in a remote environment the remote's.

  ![Settings on a 390 px phone: the tile grid with the System tile marked 3 and reading 3 need attention in place of its blurb](../assets/web-ui/system-badge-dark-390.png)

  *The phone's tile grid: the System tile carries the number and says it in words where its blurb stands.*

- **Refresh.** On open, then every 15 seconds while the tab is shown and the page is visible. The read Settings made when it opened serves as the tab's first read while it is under 5 seconds old; otherwise the tab reads at once. **Updated N s ago** at the foot is not live.
- **Entry points.** After **Save all** the drawer reads the status once, so a saved change that waits for a restart shows the notice at once; a server that answers 404 shows nothing.
- **Degraded states.** A server without the route (404) says **This server does not report its status** and names its version. A refused read (401) says so. A node that is offline behind a relay shows as offline with the time it was last seen: for a node that dials out to its relay, the moment that connection ended. A failed refresh keeps the last values, greyed, and the summary says stale. Only problems paint the summary in the warn tone, a clear reading draws none, and every other state is a muted notice. A block the document lacks says **Not available**, never zero.

  ![Settings → System after the server stopped: the band says it can't refresh and that the last values read are shown, and every value is greyed](../assets/web-ui/system-stale-dark-1280.png)

  *The server stopped after the tab loaded. The next refresh failed, so the band says the last values read are shown and the tab keeps them on screen, greyed.*

- **Search.** The tab is found by its name and description, and its four always-drawn blocks by their headings; no value is searched, and neither are the **Last hour** and **Model providers** headings, which depend on the build. A block result opens the tab, scrolls to the heading, rings it and focuses it, waiting for the chunk when it is late; leaving before it arrives cancels the jump ([Settings: search](#settings-search)).
- **Accessibility.** The summary items focus their block's heading, the meter has a name and values, and each chart is an image labelled with the metric and its latest value.
- Automated checks: **`SystemSection.test.tsx`** (every summary and degraded state, the meter, no charts without `metrics`, the focus targets, polling that stops when hidden, a remote environment), **`systemStatusApi.test.ts`** (answers applied in order, a switch of environment, a shared read, the reuse window), **`Settings.test.tsx`** (the badge: its reads, its number, none at zero or after a 404, the tile's and the rail's accessible text, a relay's home), **`features/system_status.feature`** and **`bdd_diagrams_test.go`** (the chunk stays under 20,000 B and `Sparkline` stays out of `app.js`).

## Server events shared across tabs

Every tab needs **`GET /coddy/events`**: turn starts and ends, queue changes, account usage, question-wait transitions and configuration reloads arrive there. A `session_question_pending` notification carries only `{object, sessionId}` on both lifecycle edges. The notification and `questionPending` are process-local to the Coddy server process that owns the interactive wait; the SPA re-reads session rows to obtain `questionPending`, while question text remains on the per-turn composer stream. Over plain HTTP/1.1 a browser keeps six connections to one host for all of its tabs, so when each tab held a stream of its own, six open tabs took every connection and no request from any tab could be sent - not a prompt, not a Stop, not a history read. The tabs of one environment now share a single connection.

- **SharedWorker** - where the browser has one (desktop Chrome, Edge, Firefox and Safari 16+, on plain http as well as https), **`events-worker.js`** holds the connection. Each tab connects a port and says hello; the first hello opens the stream, the last tab leaving closes it. A remote environment passes its address and bearer token with the hello, because the page's fetch shim does not reach into a worker.
- **Web Locks and BroadcastChannel** - where there is no SharedWorker, the tabs elect one of their own through **`navigator.locks`**; the tab holding the lock holds the stream and relays it on a **`BroadcastChannel`**. When that tab closes, the next one in line takes the lock and reports the stream down until its own connection is up. Web Locks exist only in secure contexts (https, **`localhost`**, **`127.0.0.1`**).
- **A stream per tab** - with neither, or when the worker fails to load or does not answer within five seconds, a tab keeps a connection of its own, as every tab did before. This is the only case in which many open tabs can still take all six connections: plain http on a network address in a browser without SharedWorker.
- **Scope** - tabs share only within one environment: the worker, the lock and the channel are named after the local server, or after a remote's address and a fingerprint of its token (never the token itself), plus a protocol number so tabs of different builds never meet.
- **What a tab hears** is what a connection of its own would give it: the connected state, one **`turn_started`** per running turn, **`ready`**, then live events. A tab that joins a stream already up gets the running turns and **`ready`** addressed to it alone, because **`ready`** makes a tab reconcile its sessions and give up any pending Stop, and the other tabs have nothing to reconcile. A 401 the worker or the elected tab received is passed on, so every tab returns to the sign-in screen.
- **Code** - **`chat/sharedServerEvents.ts`** picks the transport, **`chat/serverEventsHub.ts`** is the owner of the connection and the receiver in each tab, **`chat/eventsWorker.ts`** with **`chat/eventsWorkerHost.ts`** is the worker, and **`chat/serverEvents.ts`** parses the stream. Vite emits the worker as **`events-worker.js`** next to **`app.js`**, and the binary embeds it with the rest of the shell. Tests: **`chat/sharedServerEvents.test.ts`**, and the three-tab scenario in **`App.stopQueue.test.tsx`**.

## Chat transport

- Primary transport is `POST /v1/responses`.
- `stream: true` uses SSE.

Mode selection

- UI lets the user select a mode from `GET /v1/models` (at minimum `agent`, `plan`, and `ask`).
- Selected mode is sent as `model` field in `POST /v1/responses`.

SSE payloads

- Default SSE lines stream OpenAI like deltas.
- Named SSE events
  - `tool_call`
  - `tool_call_update`
  - `plan`
  - `token_usage` (the counters of a finished model call; **`reasoningTokens`** is the part of its output spent reasoning, when the provider reports it)
  - `usage_update` (`used` / `size` for the current model context; emitted again after compaction)
  - Default (no `event:`): chat completion chunk deltas, including `delta.content` and optional `delta.reasoning_content`, which carries the model's reasoning whichever field the provider sent it in (`reasoning_content`, `reasoning` or `thinking`)

When a Chat Completions provider sends the end of its reasoning and the start of its answer in one delta, Coddy shows the reasoning first. The first word of the answer stays together even if it spans two deltas.

When the model alternates between reasoning and answer text in one call, Coddy shows one **Thinking** row above the answer. The text stays in one bubble even if reasoning arrives in the middle of a word. The row shows the reasoning token count when the provider reports it. A tool call still separates the answer into parts. Reasoning and text that follow the tool appear below it. A pending tool update replayed from the stream's tail buffer does not reset the row's start time.

![Late reasoning above one complete answer](../assets/web-ui/late-reasoning-after-dark-1280.png)

*The first reasoning delta arrived after the answer started. Coddy shows it above a single answer bubble. Dark theme, 1280 px.*

## Long sessions

![The top of a long transcript while the page above it is read, dark theme at 1280 px](../assets/transcript-earlier-loading-dark-1280.png)

*The top of a long transcript while the page above it is read, dark theme at 1280 px*

A session can grow to thousands of messages, and the web UI used to read, map and render all of them before it showed anything: a session of 3306 messages took 7.5 s and a 5-second task on a desktop, 41 s and a 32-second task on a CPU slowed six times, the old phone of issue #338, with 94 thousand elements in the page. The web UI now holds a sliding window over the conversation.

- **The newest page first.** Opening a conversation reads `GET /coddy/sessions/{id}/messages?limit=60` - a page of about sixty messages that starts at the prompt of its turn - and the previews of that page's tool calls only (`GET .../tool-calls?from=&to=`). A short session arrives whole in that one read. The response's `window` says where the page sits, and the rows are numbered from it, so ids and edit indices are what a whole read gives ([HTTP API](../reference/http-api.md)).
- **A bounded slice on screen.** The transcript renders the last rows of what it holds and grows by a few rows per frame toward the edge the reader approaches, so no frame lays out a long stretch at once. Rows more than a screen out of view on the other side are dropped past about 130 - except a row the reader is typing in, and the newest rows while a permission or question prompt there waits for its answer, which keep their choices and typed text however far up the reader goes - and the row under the reader stays where it is: the window corrects the scroll position itself after every change above the visible area, because WebKit does not anchor scrolling. While the newest row is rendered the window follows new output; the scroll-to-bottom button puts a window left far up back on the newest rows and lands there at once.
- **Older pages on the way up.** At the top of what is held the page above is read - `?limit=80&before=<the first message held>` - and put in front. A control at the top of the transcript stands for what is above: **Show earlier messages** (a button for the keyboard; scrolling to it does the same), **Loading earlier messages…** while the page is read, and **Retry** after a failed read, which is not repeated until it is pressed.
- **Let go at the newest message.** Once the reader is back at the newest message and nothing runs in the session - no turn, no answer being sent, no prompt waiting - the older pages read on the way up are dropped, and a window that grew through many turns starts over from the newest page; so does it at the end of a turn, for a reader at the newest message or a session in the background, since a session that runs turn after turn is never idle for long. What is dropped is far above the screen, which stays on the newest message.
- **Reloads read the window, not the history.** The end of a turn, a permission answer, a relay that missed frames: each re-reads the live window from its first message (`?from=`), and older pages take no part in it. A history cut under the window - a rewind from another surface, announced by `session_rewound` or noticed as a history shorter than the window - starts the window over from the newest page.
- **Edits rewind the right prompt.** The edit control on a prompt names the index the server knows it by: the prompts before the window (`window.turnsBefore`) plus its position among the prompts held.
- **Several browsers, tabs and surfaces.** Every tab holds its own window and the server keeps no state about it, so one session can be open in several browsers, tabs and consoles at once. A turn another tab runs streams into this one as before; a reader deep in the history keeps their place while it runs and finds it at the newest message. The console and `--remote` clients read the history without a window and get all of it, as they always did.
- **Through a swarm relay.** Each read carries its page in the query string, which a relay's mount forwards to the node unchanged, through a tunnel too ([Swarm](../operate/swarm.md)).
- **What it costs.** Find in page sees only the rendered rows. A tool card opened and then scrolled far out of the window is closed when it comes back into it (a plan document keeps its state). A server that predates paged reads answers with the whole history, which the web UI then holds as one page.

On the same 3306-message session at CPU x6 in a phone viewport, the newest message is now on screen in 2.8 s, page load included, the longest task takes 0.9 s, and the page holds about 600 elements and 6 MB of heap; flicking up through the whole history keeps half the frames under 50 ms. **`npm run check:transcript`** measures it (see **Checking a long transcript** below).

## Prompt history

Press **Alt+↑** or **Alt+↓** (**Option+↑** or **Option+↓** on macOS) in the conversation or an empty composer to jump to the previous or next prompt. The draft stays unchanged. If the prompt is on an older page, **Prompt history** opens while Coddy loads it.

Press **↑** in the empty composer to copy your last message in this chat. Press **↑** again for older messages or **↓** for newer ones. One more **↓** after the newest message clears the field. If Coddy needs to load older messages, press **↑** again once they appear.

Coddy copies only the text without sending it. Files from the original message stay in the chat. Any files already attached to your draft stay attached. If you edit the text, select part of it or move the cursor away from the end, the arrow keys move the cursor as usual.

![The last message copied into the chat composer](../assets/web-ui/prompt-recall-dark-1280.png)

*After **↑**, the original message stays in the chat. You can edit the copy before sending it.*

While a chat loads, placeholders mark the conversation and the composer. The strip stays hidden until the prompt index is ready. If there are no prompts, the strip does not appear. If the list empties while open, it reads "No prompts yet."

On desktop, the first line appears just below the chat title on the right. Each new prompt adds a line below it. After five, the strip shows five prompts around the current one. The thicker line marks the current prompt. Swipe over the strip to scroll the chat. Select the strip to open **Prompt history**. The dialog lists your prompts in chat order, oldest first, and skips service turns. Each entry keeps its turn number, so the list can have gaps.

Type part of a preview or a turn number such as `#12` in the search field. Press `/` to focus the field. The × inside it clears the search. **Enter** jumps to the first match. **Escape** clears the search before it closes the window.

The tab remembers a separate filter for each chat. Search checks the first nonempty line of each prompt, up to 160 characters. The list shows at most two lines. If the message is taller than the chat viewport, the jump shows its beginning.

Local send times and smooth scrolling for nearby jumps are on by default. Hover over a time to see the date, seconds and time zone. Turn either option off in **Settings** below the close button. Messages without timestamps show no time. Jumps that replace the visible window are instant, as are all jumps when reduced motion is on.

The dialog highlights and focuses the visible prompt nearest the center of the chat. The help icon beside the title opens this guide. If only a reply is visible, it selects the prompt that started it. Use the arrow keys to browse or Home and End to reach the oldest and newest prompts. Choose an entry with a click or **Enter** to jump to that exact message. Coddy loads older transcript pages if needed, then focuses the message and highlights its text bubble. On desktop, the window stays open for repeated jumps. Drag the title bar to move it. The browser remembers its position. As you scroll the chat, the list moves just enough to keep the highlighted prompt in view. The title stays above the list. At the top or bottom of a long chat, the strip marks the first or last prompt. On phones and tablets, choosing a prompt closes the dialog. Press **Escape** while the list has focus to dismiss it.

![Prompt history dialog over a chat in the Dark theme](../assets/web-ui/prompt-history-open-dark-1280.png)

*Prompt history in an open chat, with the newest prompt at the bottom.*

## Transcript scroll-to-bottom

![The scroll-to-bottom button above the composer, dark theme at 1280 px](../assets/scroll-to-bottom-visible-dark-1280.png)

*The scroll-to-bottom button above the composer, dark theme at 1280 px*

Scrolling up in a long chat leaves the newest messages off screen, and dragging the scrollbar back is the only way down. A round control above the composer does it in one press.

- **When it is there** - the transcript follows new output while the scrollport sits within `TRANSCRIPT_BOTTOM_THRESHOLD_PX` (**80px**) of the end. The button appears exactly when that stops being true and goes away when it starts again, so seeing it means the transcript has something below the fold. It fades in and out on one mounted node (**~0.14s** in, **0.12s** out); hidden, it is `inert` and out of the tab order.
- **Where it sits** - inside the composer's own column (`.chat-bottom-inner`), against its right edge, `10px` above the docked block; under a composer it stands over the expand control, both 10px apart and centred on the improve-prompt wand's vertical line. That is one set of coordinates for every shell: the absolute desktop dock, the fixed tablet and Telegram composer, the in-flow phone composer, and the inset the background tasks panel reserves.
- **The jump** takes **220-460ms** by distance, on an ease-out curve: away at speed, settling into the last pixels rather than stopping dead. It is driven frame by frame (`transcriptJumpDurationMs` / `easeTranscriptJump` in `chat/transcriptScrollPosition.ts`), not handed to `scrollTo({ behavior: "smooth" })`, so the feel is the same in every engine. Arriving re-arms the follow, and the rest of the turn scrolls by itself again.
- **Streaming under a reader who scrolled away** - the position does not move and the button stays, because the distance to the end only grows. A jump started mid-turn re-reads the end on every frame, so it lands on the newest message rather than where the transcript ended when the button was pressed.
- **The reader always wins** - a wheel, a finger or a press on the scrollbar stops the travel where it is and brings the button straight back if they stopped short of the end.
- **Only down** - the button never moves the chat up. On a phone the end is measured against what is visible above the on-screen keyboard, and where the keyboard covers the page instead of shrinking it (iOS Safari) the composer and the button rise above it; the button used to stay under the keyboard there and send the page up by the keyboard's height.
- **Scroll surfaces** - the wide shell and a nonempty phone chat outside the Telegram Mini App scroll `.chat-scroll`; the tablet and Mini App scroll the document. The same module reads the distance and end position for each surface, driving the follow flag, the button and the jump.
- **`prefers-reduced-motion: reduce`** puts the transcript at the end in one step and drops the button's fade.
- **Accessible name and tooltip** are both `chat.scrollToBottom`; the empty hero never renders it.
- **Opening another conversation** lands on its newest message, wherever the last one was left: a History pick, a link to `#/s/<id>` or the back button after reading far up in one chat no longer opens the next one at the old offset (issue #342). The jump in the air is cancelled and the follow re-armed when the session id changes, before the new rows arrive.

## Long prompts in the composer

![The docked composer expanded over the chat, dark theme at 1280 px](../assets/composer-expanded-dark-1280.png)

*The docked composer expanded over the chat for a long prompt, its control one step under the title, dark theme at 1280 px*

Outside the Telegram Mini App on a phone up to and including 599px wide, the message field starts at one line (44px) on both the start screen and in a chat. A line break or wrapped text expands it to two lines; from the third line the field scrolls internally. You can still expand the field manually in a chat. On other screens, the message field starts at five lines on the start screen and two lines in a chat (76px minimum). It grows as you type or wrap text, up to **eight lines** or **40%** of the visible viewport, whichever is smaller. Longer drafts scroll inside the field. The field shrinks as you delete text and resizes when you open the keyboard, zoom or change the window width (issue #342, **`chat/composerHeight.ts`** and **`chat/useComposerFieldHeight.ts`**).

- **Expand** - tap the round button 10px above the composer to write or paste a long prompt (`data-testid="composer-expand"`, **Expand the message field** / **Collapse the message field**, `aria-pressed`). It lines up vertically with the wand and the jump to the newest message. The jump sits 10px above the expand button. When you expand the field, the jump disappears and the arrows point inward. The gaps above and below the expand button match. On a phone outside Telegram, hiding the title gives the field the space up to the top bar.
- **Pickers in an expanded field** - the skills, mention and command pickers open inside the field, at its foot over the composer's bar, and keep to its height; on phones and tablets they dim nothing behind them, expanded or not.
- **On-screen keyboard** - the expanded field ends above the keyboard: where the keyboard shrinks the page (Android) the window is shorter, and where it covers the page (iOS Safari) the composer is lifted above it and keeps to the visible area, under the title or under the top of what can be seen when the page was pushed up. On a phone too small for the field's minimum with the keyboard open, the field stays at its minimum.
- **Folding back** - the same control, **Escape** in the field (before Escape leaves an edit: folding loses nothing), sending or queueing the prompt, and opening another chat. The text stays as it was.
- **The start screen** grows with its text but has no expand control: the card stands in the middle of the page with room around it.

## Quoting the transcript

![A selection in an answer offering Quote, and a sent prompt showing its quotes, dark theme at 1280 px](../assets/transcript-quote-dark-1280.png)

*A selection in an answer offers Quote; a sent prompt shows the passages it quotes, dark theme at 1280 px*

Select text anywhere in the transcript - an answer, a prompt, a tool card - and a **Quote** button appears by the selection once it rests (`data-testid="transcript-quote"`, **`chat/TranscriptQuoteButton.tsx`**). With a mouse it stands above the selection; on a touch screen below it, since the browser's own selection menu takes the space above. It keeps between the chat header and the composer and leaves when the selection collapses or scrolls out of view. The chat's title, the composer and anything outside the transcript offer nothing, and neither does an archived chat, which has no composer.

- **What a press does** - the passage goes into the draft as Markdown quote lines (`> `, a bare `>` for a blank line), after what is already written with a blank line on both sides and an empty line under it to write on; the selection is cleared and the caret goes to the end of the draft (the field takes the focus wherever the app may focus it, so not on a phone, where focus opens the keyboard). Quote again and the passages pile up in the order they were taken (issue #342).
- **The draft is plain text** - a quote is part of the draft, so whatever keeps, queues or brings back a draft keeps its quotes too, and removing one is editing the text. The model reads it as a Markdown quote; the documentation reader's **Ask about the selection** quotes the same way (**`chat/quoteDraft.ts`**).
- **In the conversation** - a sent prompt shows the lines it quotes as quote blocks with a bar on the left, in a quieter tint than the text written around them (`data-testid="user-message-quote"`). Only a marker at the start of a line followed by a space or nothing opens a quote, so `>=5` stays text. Copy and the edit control still hand back the prompt exactly as it was sent.

## Composer primary action (`#btn-send`)

![The improve-prompt wand in the top right corner of the composer's field](../assets/composer-improve-prompt-dark-1280.png)

*The improve-prompt wand in the field's top right corner, lit while the draft has text*

### Context ring and breakdown

Select the question mark next to **Context** to open this section in the same tab.

![Help beside the Context title.](../assets/web-ui/context-help-dark-1280.png)

*Help beside the Context title.*

- **Hover** on **`.composer-context-tip-host`** shows the percentage and tokens in the current window, followed by its maximum. When the server reports neither a breakdown nor a percentage, the tooltip says the context usage is unavailable; it never substitutes cumulative session tokens.
- **Click** opens **`ContextBreakdownPopover`** beside the ring on wide viewports (**`context-breakdown-menu--portal`**); on stacked shell (**`max-width: 1199px`**) it uses the same bottom sheet as the slash / **`@`** pickers, over a dimming scrim of its own (**`context-breakdown-menu--sheet`**, **`slash-sheet-backdrop`**; the pickers' backdrop is transparent). **Escape** or **Close** dismisses; hover tooltip returns when closed.
- Legend keys map to **`contextBreakdown`** on **`GET /coddy/sessions/{id}/stats`** (`systemPrompt`, `toolDefinitions`, `rules`, `skills`, `mcp`, `conversation`). Live **`usage_update`** SSE replaces the displayed total immediately (including after `/compact` or automatic compaction), then the UI refreshes the detailed stats. Vitest: **`Composer.test.tsx`** (`click context ring opens breakdown popover`) and **`consumeComposerSse.order.test.ts`** (`usage_update replaces the displayed current context after compaction`).
- Below the window rows, **Input**, **Output** and **Cache** are cumulative counters of the session's completed model calls, not current-window occupancy. **Cache** is the part of **Input** the provider reported as served from its prompt cache; the row appears only after such a share is reported. The counters are restored from the session stats after a reload.

Shape and glyphs

- The control sits to the **right** of the context ring (**`.composer-icon`** on **`Composer.tsx`**).
- The hit target is a **perfect circle**: equal **width** and **height**, **`border-radius: 50%`**, **`box-sizing: border-box`** (currently **42×42px** in **`styles/composer/_send.scss`**). Do **not** ship a rounded square or squircle for this control unless the visual spec explicitly changes again.
- **Play** (**idle**, draft non-empty): an SVG triangle, **17x17px**, inside **`composer-send-glyph`**, its path set right of centre for optical balance.
- **Stop** (**while the session has an active turn, draft empty**): filled square **`.composer-stop-square`** (**14x14px**, centered in the **42px** circle). Stays in **`composer-bar-actions`** on the right, next to the context ring, even when this tab has no stream reader.
- **Queue** (**while the session has an active turn, draft or attachment present**): the **play** glyph returns on an accent fill (**`.composer-run-icon--queue`**, **`data-queue="true"`**). Emptying the field and attachments brings **Stop** back. See **Composer message queue** below.
- **Disabled** idle state when textarea is whitespace-only **and no files are attached** (**`:disabled`** on **`composer-send-play`**); an attachment alone unlocks Send (see **Composer file attachments (multimodal)**).

Behavior

- **Enter** submits when idle and queues the draft while the session has an active turn, on every device with a keyboard, a desktop window narrower than **1200px** included; **`Shift+Enter`** inserts a newline. **`Ctrl+Enter`** or **`Alt+Enter`** inserts a newline too, except on a line containing only **`````**, where it opens an empty fenced code block and puts the caret inside its monospace field; arrow keys naturally leave the block through its line boundary. What Enter does follows the input device, not the width: on a **touch-only** device (**`(any-hover: none) and (any-pointer: coarse)`**, a phone) Return inserts a newline and the primary button sends or queues, because a phone keyboard has no Shift+Enter; **`Cmd+Enter`** still sends from an attached keyboard. The textarea's **`enterkeyhint`** says the same to the on-screen keyboard (**`send`**, or **`enter`** on a touch-only device). Enter that confirms an input-method candidate (**`isComposing`**, **`keyCode` 229**) never sends. The rule is **`chat/composerEnter.ts`**. No key the input method is composing with reaches the rest of the composer either (the check opens the textarea's **`onKeyDown`** in **`Composer.tsx`**): the slash, **`@`**, command option and line-range pickers take no row, move no highlight and do not close on it, and Ctrl+Z does not restore the draft from before Improve prompt. A keydown counts as composing when it carries **`isComposing`**, or when it is a **`keyCode` 229** keydown within 100 ms of **`compositionend`**, the key Safari sends after ending a composition. Any other 229, which Android keyboards send for ordinary keys, works the pickers as an ordinary key, while the send rule above still declines an Enter that carries it.
- **Stop generation** always sends **`POST /coddy/sessions/{id}/cancel`** with **`{"continue_queue":true}`** and aborts the tab's own reader at once, so the request does not wait for a connection that reader holds. Failure remains visible and retryable, and the tab rejoins the running turn. **`queueContinued: true`** makes the tab reattach to the same generation; otherwise cancellation waits for server-confirmed idle. Partial assistant persistence and transcript merging follow [Parallel sessions and generation cancel](#parallel-sessions-and-generation-cancel); queue eligibility and fallback follow [Message queue](../features/message-queue.md#turn-boundaries-and-stop).
- **A send the server never took** comes back to the composer: the text, ahead of anything typed since, and the attached files. That covers a refusal by status (**409** busy, a **4xx** or **5xx**), a request that failed on the way (a dropped upload, a refused connection) and an attachment the browser could not read (a file moved or changed on disk after it was picked, a cloud photo not on the device), in which case nothing is sent. The optimistic bubble leaves the transcript, and a red notice says why, with the browser's reason or the server's message in parentheses (`Failed to fetch`, `request body too large`), so a failure that never reached the server, and therefore left nothing in its log, can still be told apart from a stopped server. After a request that failed on the way the transcript is not read again, since that read would wipe the notice; if the server did take the turn after all, the activity refresh attaches to it and its end reloads the transcript. The rule is **`streamResponses`** in **`App.tsx`**.
- **Improve prompt**: the compact **24×24px** wand button (**`data-testid="composer-enhance-btn"`**) stands in the **top right corner of the field**, 8px under the plate's seam and 12px from the card's edge (the two read alike), so the field and its placeholder start at the top of the card, the first line level with the wand; the text keeps clear of it, and git's count on the plate above ends on its right edge. It is not in the lower composer bar. It has `title` and accessible name **`Improve prompt`**, is disabled for blank drafts and while a request or generation is active, calls **`POST /coddy/enhance-prompt`**, and replaces the draft only on success. **Ctrl+Z** / **⌘Z** restores the pre-improvement draft; a failure leaves it unchanged and displays an inline error.

Regression

- Automated UI checks (**Playwright MCP** or **`@playwright/test`**) MAY assert **`#btn-send`** **`offsetWidth`** **≈** **`offsetHeight`** and computed **`border-radius`** **≥ half** **`min(width,height)`** (within sub-pixel tolerance).

## Composer message queue

The composer stays live while the agent works: a follow-up can steer the next ReAct step or wait for a separate prompt after the current answer. Full behaviour: [Message queue](../features/message-queue.md).

- **Queueing** - the first follow-up asks which mode **Enter** should use and saves it to `agent.queue_mode`. **Tab** uses the other mode. The primary control uses the Enter mode. The POST body carries **`text`**, **`mode`**, and optional **`inline_files`**; the composer clears both text and attachments. A message sent with **Tab** before the first answer still goes in the other mode once the mode is chosen. **Tab** belongs to an open slash or mention picker, even an empty one. A **409 no_active_turn** falls back to an ordinary prompt; other refusals restore the draft and files.
- **The list** — queued rows render as **`.composer-queue-item`** above the composer, with the mode and, for a message with images, a paperclip and their count (the queue names images and never carries their bytes). Click the mode to switch it through **PATCH**. The framed **×** removes the row through **DELETE** and returns its text to the composer, and its images from the **`inline_files`** of the answer; **404** means the agent read it first. After full cancellation, retained after-turn rows and unread batches already reserved by an accepted continuation remain visible.
- **Stop with queued messages** - **Stop generation** requests continuation for an eligible ordinary profile prompt run in the same server process. Once the current run has unwound and its partial assistant content and tool results have settled, the server appends all reserved messages as individual user rows in original FIFO order, including duplicates and retained images, regardless of queue mode. A fresh child run answers them under the same admission and generation, with one writer and no synthetic or combined user prompt. An empty queue or an unsupported path falls back to full cancellation. A second Stop before the reserved batch is read fully cancels the turn and retains that unread batch. Errors, external cancellation and shutdown do not resume it automatically. Later messages follow normal queue rules, and waiting state is still lost on process restart. Full eligibility and default client behavior are in [Message queue](../features/message-queue.md#turn-boundaries-and-stop).
- **Open and reconnect** - the UI reads **`GET /coddy/sessions/{id}/queue`** for the selected session alongside its activity snapshot. Existing waiting messages appear without another queue mutation, a live turn reader, or a matching row in **History**.
- **Staying in step** - clients of the same **`coddy serve`** receive **`event: message_queue`** with the whole queue and a **`version`** through the turn's stream and **`GET /coddy/events`**. HTTP responses carry the same snapshot. **`QueueDeliveryOrder`** keeps the newest version and fences restart recovery. A consumed steer message arrives as **`event: user_message`** where the agent read it, and an after-turn message the same way where its own prompt starts, so the second answer never runs on from the first.
- **Scope** - these are Stop and queue controls, not a shared session bus. Existing transcript relay and permission/question ownership stay unchanged. Separate local console or ACP processes sharing a sessions directory share the cancel marker, not their in-memory queues or answer channels.
- **Placeholder** — while generating, the field reads **`composer.placeholderQueue`** instead of the idle placeholder.
- **Attachments travel with the queued message.** An image reaches a multimodal model; the live bubble shows the picture at once, opening it from the session's assets (**`chat/queuedUserMessage.ts`**), and the transcript read after the turn brings its thumbnail.
- Vitest: **`composerQueue.test.tsx`**, **`queuedUserMessage.test.ts`**, **`App.stopQueue.test.tsx`** (taking a message back, text and image).

Functional regression checklist:

| Scenario | Expected |
| --- | --- |
| Open a running session absent from the current History search or page | The activity and queue reads restore Stop/queue controls and waiting messages. |
| Reconnect with messages already waiting, or lose the local turn reader | The queue hydrates without a new mutation; controls follow server activity rather than reader lifetime. |
| Make `/cancel` fail, then retry | The error stays visible, the tab rejoins the running turn through the relay, and Stop remains usable. A successful retry reattaches to the same generation when `queueContinued` is true; otherwise server completion confirms idle. |
| Open three tabs on one running session with an empty queue (six HTTP/1.1 connections to the host), press Stop in any of them | The cancel request reaches the server and the turn stops in every tab, with no "Could not stop generation" error. |
| Open six idle tabs of one server over plain http, then send a prompt from any of them | The prompt is sent at once: the tabs share one events connection, and a turn started in one tab shows Stop in every tab viewing that session. |
| Deliver a queue GET response after an SSE queue delivery crossed that read | The delivered list wins; a removed or consumed message does not reappear. Replayed `turn_started` events preserve the list and version. |
| Restart the server, then recover the queue through a fresh GET | With no delivery during the read, a lower version (including `0`) replaces stale state; mutation responses and own/relay stream queue frames from earlier recovery epochs are ignored. |
| Deliver an old `turn_ended` while this tab's next POST is pending or admitted | The UI confirms activity through fresh REST rather than marking the new turn idle; activity and queue hydration wait during admission. |
| Switch sessions while an activity or queue read is pending | A late response does not change the new session's controls or queue. |
| Press Stop during an eligible profile prompt with mixed-mode queued messages, duplicates and images | The partial answer and tool results settle before separate user rows appear in original FIFO order; the same admitted turn answers them through the relay without another client POST or `turn_started`. |
| Press Stop again before the accepted batch is read | Full cancellation wins, and the unread accepted batch is retained without automatic continuation. |
| Press Stop during a saved-plan run, direct completion, permission resume or supervisor command | The server uses full cancellation; it does not acknowledge a queue continuation. |

## Generating images in chat

![Native image generation from opt-in to chat](../assets/diagrams/chat-image-generation.png)

![The Image generation switch under Multimodal in the Model group](../assets/web-ui/model-image-generation-dark-1280.png)

*The Image generation switch under Multimodal in the Model group*

![Context menu of a generated image with Use as wallpaper next to Save image](../assets/web-ui/chat-image-generation-dark-1280.png)

*Open the [wallpaper preview](#wallpaper) from the picture menu.*

In **Settings → Logical models**, select a model. In the **Model** group, enable **Image generation**. The **Multimodal** switch controls attachments independently.

For `openai` with an API key and `codex`, chat automatically includes the Responses image generation tool on each turn with that model. Access depends on the model and account. For other providers, including Kimi and Devin, chat sends ordinary turns without this tool. Coddy rejects direct model requests with an explicit image generation flag.

Images are saved in the session and stay in the answer after a reload. The model does not automatically see them in later turns. To request an edit, download the picture and reattach it as input to a multimodal model.

## Composer file attachments (multimodal)

![A sent image restored as a thumbnail from the session bundle](../assets/composer-attachment-thumbnail-dark-1280.png)

*A sent image restored as a thumbnail from the session bundle*

- The paperclip button (**`data-testid="composer-file-input"`** hidden `<input type="file">` triggered by a visible icon button) appears in the composer **only** when the active model has **`multimodal: true`** from **`GET /v1/models`**. The flag is derived from **`models[].multimodal`** in YAML config and propagated through **`ModelInfo.multimodal`** → **`llmModelMultimodal`** in **`App.tsx`** → **`Composer`** prop.
- Besides the paperclip picker, files enter **`attachedFiles`** through two more ingress paths, both gated on **`llmModelMultimodal`**:
  - **Clipboard paste** in **`textarea#composer`**: image items (`kind === "file"`, `image/*`) are attached and the default paste is cancelled; plain-text paste is untouched. Pasted images get deterministic names **`pasted-<n>.<ext>`** (browsers name every clipboard image `image.png`). One pasted picture opens in the **markup editor** first (**`ui/markup/ImageMarkupDialog.tsx`**): **Done** attaches it as a PNG, **Cancel** or **Escape** attaches nothing ([Pasting and marking up pictures](../features/picture-markup.md#in-the-web-ui)). Several pictures pasted at once, and a browser that cannot draw on a canvas, attach at once.
  - **Drag & drop** onto **`.composer-card`**: dropped files attach like a picker selection; while files are dragged over the card it shows the **`.composer-card--dragover`** drop-target affordance.
- When the model is **not** multimodal, paste/drop rejection shows the transient inline notice **`.composer-attach-hint`** (`role="status"`, auto-clears after ~4s) instead of attaching.
- An `image/*` attachment is a **preview card**, not a chip: the picture fills a **128×96** card (**`.composer-attachment-card`** on the composer side, **`.msg-user-file-card`** in the sent bubble, `object-fit: cover`, 12px radius) so the operator can see what was attached. Hovering highlights the card, the cursor is **`zoom-in`**, and a click opens the image in the shared viewer (**`ui/components/ImageLightbox.tsx`**: zoom levels, **+ / - / 0**, drag to pan, wheel and pinch to zoom, **Esc**, portal into `document.body`). Non-image files and locked edit-mode chips keep the icon chip with the file name. A right click on the picture, in the card or in the viewer, offers **Copy image** and **Save image** ([Workspace files](#workspace-files) describes the menu).
  - In the composer the card's **remove** control (**`composer.removeAttachment`**) sits in its top-right corner and fades in on hover; it stays in the tab order and is visible on **`:focus-visible`**, and removing never opens the viewer. The picture the viewer opens is the local object URL - the file itself, at full size. The **pencil** in the top-left corner (**`composer.markupAttachment`**) opens the picture in the markup editor; Done replaces the attachment with the marked-up PNG, Cancel leaves it as it was.
  - The **sent user bubble** first renders an optimistic **`previewUrl`** blob in the card, then replaces it with the backend **`files[].preview_url`** after persistence; the blob URL is revoked at that point. What the card opens is **`files[].url`**, the original bytes from the session bundle; a message sent before that field existed opens its **`preview_url`** instead of losing the click. Reloading the dialog restores both through **`GET /coddy/sessions/{id}/messages`**.
- **Attachment-only send** is valid while the selected model is multimodal: **Send** (button or **Enter**) unlocks with attachments even when the draft is empty and submits **`onSend("", files)`**; the server accepts an empty-string `input` alongside `inline_files`. If the user switches to a non-multimodal model, existing chips remain visible with **`.composer-attachment-chip--disabled`**, attachment-only Send becomes disabled, and a text send omits and retains those files.
- The HTTP handler independently refuses a non-empty **`inline_files`** with **400** and **`error.param`** **`inline_files`** when the effective YAML model has **`multimodal`** false, before the provider or session assets are touched. This keeps a custom or stale client from silently losing the files.
- Attached files are held in **`attachedFiles: File[]`** state on **`Composer`**. Preview chips appear above the composer input showing file name and type icon (or thumbnail for images). Each file is copied into memory as it is attached (**`chat/attachmentCopy.ts`**): a dropped or pasted file can be only a path on disk, and a screenshot tool such as Spectacle deletes its temporary file at the next capture, which used to leave the earlier picture impossible to show or send. A file that cannot be read is taken off with a hint naming it, and the others stay.
- On send, **`App.tsx`** reads each file as a data URL via **`FileReader`** and includes **`inline_files: [{name, data_url}]`** in the **`POST /v1/responses`** body.
- **Agent / plan / ask turns**: when the effective model is multimodal, the server writes each file to **`~/.coddy/sessions/<id>/assets/`** (permissions **`0o444`**) and injects a **`<coddy_session_assets>`** XML block into the user message so the agent can **`read`** or **`cp`** those paths. A text file also goes to the model written out, up to its first 64 KB; a file that is neither a picture nor text (a PDF, an archive) is only named, never written out as text. Duplicate asset names get **`_1`**, **`_2`** suffixes (see `internal/session/assets.go` **`SavePartsToAssets`**).
- **Direct YAML model turns**: for a multimodal model, each file is saved under the session assets directory before it becomes an **`image_url`** content part sent inline to the provider.
- For any mode, decodable PNG/JPEG/GIF uploads get a read-only PNG preview bounded to **512 px** in **`assets/thumbnails/`**. **`GET /coddy/sessions/{id}/messages`** returns **`files`** metadata, **`preview_url`** and **`url`**; **`GET /coddy/sessions/{id}/assets/{name}/thumbnail`** serves the generated preview and **`GET /coddy/sessions/{id}/assets/{name}`** the original bytes, but **only when those bytes sniff as an image** - the file name never decides it, so no other attachment leaves the bundle. The user bubble strips the XML annotation via **`stripCoddyAttachmentsForUserDisplay`** and uses **`parseSessionAssetFiles`** only as a legacy fallback.
- After a **`PUT /coddy/config`** save in Settings, **`App.tsx`** bumps **`configEpoch`** → re-fetches **`/v1/models`** so the attachment button appears or disappears without a page reload. The same counter is bumped by **`event: config_reloaded`** on **`GET /coddy/events`**, so a change made outside this page has the same effect (see **Live configuration reloads**).

| Case | Expected | Automated check |
|------|----------|-----------------|
| FA1 | Paperclip visible only when `llmModelMultimodal` is true | `Composer.test.tsx` |
| FA2 | File chips render in user bubble after send | `stripCoddyAttachments.test.ts` |
| FA3 | Chips persist on reload via `parseSessionAssetFiles` | `stripCoddyAttachments.test.ts` |
| FA4 | Pasting an image attaches it as `pasted-<n>.<ext>` chip (multimodal only) | `Composer.test.tsx` |
| FA5 | Paste/drop with a non-multimodal model shows `composer-attach-hint` and attaches nothing | `Composer.test.tsx` |
| FA6 | Dropping files on `.composer-card` attaches them and toggles `composer-card--dragover` | `Composer.test.tsx` |
| FA7 | `image/*` attachments render a `composer-attachment-card` preview; non-image chips keep the icon | `Composer.test.tsx` |
| FA8 | Attachment alone unlocks Send/Enter and submits `onSend("", files)` | `Composer.test.tsx` |
| FA9 | Sent bubble renders `msg-user-file-thumb` from `previewUrl` (image only); metadata-only entries keep the icon | `UserMessage.test.tsx`, `optimisticUserFiles.test.ts` |
| FA10 | Switching to non-multimodal keeps chips disabled and text send omits them | `Composer.test.tsx` |
| FA11 | Backend thumbnail metadata replaces optimistic blobs and restores after reload | `sessionMessageFiles.test.ts`, `transcriptServerSnapshot.test.ts`, `server_test.go` |
| FA12 | A preview card opens the image enlarged, in the composer and in the sent bubble; the sent bubble opens `url` and falls back to `preview_url` | `Composer.test.tsx`, `UserMessage.test.tsx` |
| FA13 | Removing a composer preview card drops the attachment and opens nothing | `Composer.test.tsx` |
| FA14 | `GET .../assets/{name}` serves the original image bytes and refuses anything that does not sniff as an image | `coddy_session_asset_test.go` |

## Composer slash skills and mirror caret

Authoritative narrative and visual tokens live in **`DESIGN.md`** (slash picker, mirror contract, verification table). This section is the functional contract for regression.

Wire and draft

- **`textarea#composer`** holds **plain text** only. Invoked skills appear as **`/<name>`** tokens (space after picker selection). The UI **must not** persist **`[/<name>](coddy-skill:<name>)`** in the draft.
- First user turn on **`POST /v1/responses`** carries the same plain slash tokens as the composer value (no client-side markdown injection for skills in the request body).

Type any part of a name after `/`. The composer sends it as `q` to `GET /coddy/slash-commands` and searches built-in commands locally. In **Skills** and **Commands** separately, exact matches come first, then names starting with the query, then other matches. Case does not matter.

![Skills matching /init](../assets/web-ui/slash-search-init-dark-1280.png)

*`/init` and `/init-db` come before `/app-init`.*

Picker and segmentation

- **ArrowUp** and **ArrowDown** move through skills and commands. The list scrolls to keep the highlighted row in view, even when the pointer rests over another row. Focus stays in the composer.
- The **Commands** group lists the built-ins from **`GET /coddy/commands`** with their argument hint (**`.slash-row-hint`**). Picking **`/model`**, **`/reasoning`** or **`/permissions`** opens that composer selector instead of inserting text, and picking **`/agent`**, **`/plan`** or **`/ask`** switches the mode; a settings command typed out with its value is sent as prompt text and applied by the server.
- Typing **`/mcp`** in the composer opens **Settings → MCP servers** without sending a turn; words after the command are ignored, as in the console, while a word that only starts with it (`/mcpx`) is an ordinary prompt. The command appears beside `/docs` in the local Commands group; it works from the home composer and from a session.
- Menu visibility and **`prefix`** derive from **`slashMenuDraftAtCaret`** in **`external/ui/src/ui/skills/draftSlash.ts`** (line-start or whitespace before **`/`**, optional suffix, not inside fences or blockquotes).
- A draft emptied from outside - sent with **Send**, queued during a turn, run as a browser command - closes the slash, **`@`** and option menus with it: the textarea fires no change event for a value its parent set, so the composer watches the draft itself (**`Composer.test.tsx`**, **`features/web_ui_menus.feature`**).
- Mirror highlighting uses **`segmentComposerSlashSpans`** in **`external/ui/src/ui/skills/segmentComposerSlashSpans.ts`** (mid-line **`/`** supported; **`x/foo`** is not a command token).

Mirror and caret alignment

- Non-empty drafts: textarea text is drawn **transparent**; **`.composer-mirror-inner`** shows the visible line including **`.composer-skill-chip-inline`** (**`data-testid="composer-skill-chip"`**).
- Composer chips **must not** use horizontal **padding**, **margin**, or a **border** that changes inline width. Use **`box-shadow`** for outline. **`font-family`**, **`font-size`**, **`line-height`**, **`font-weight`**, **`letter-spacing`** on chip and **`#composer`** must match so the caret lines up. The scrollbar gutter is reserved by the stylesheet on both the textarea and the mirror (**`scrollbar-gutter: stable`**), the mirror scrolls itself with the field and takes its height, and it lines up again on a window resize and a change of screen density (**`DESIGN.md`**, *Composer mirror and caret sync*).

Transcript vs composer

- **`user_message`** bubbles render **plain text** only (**`msg-user-body`**, **`white-space: pre-wrap`**). No Markdown pipeline; known `/skill` tokens and workspace `@mention` tokens are compact copy controls that copy their literal source on click. Slash tokens such as **`/path/to`** and YAML blocks stay exactly as persisted, with line breaks preserved.
- Composer mirror chips (**`composer-skill-chip`**) apply **only** while editing **`#composer`**, not in the transcript.
- Persisted user turns may carry hydrated attachments as **`coddy_attachment`** XML with **`path`**, **`name`**, and CDATA file bodies (**`internal/agent`**). **`stripCoddyAttachmentsForUserDisplay`** replaces each XML block with a compact **`@path`** **only when** that path is **not** already present as an **`@`** mention in the surrounding text (**avoids duplication** because the persisted turn already repeats the **`@`** in the user text plus the hydrated block).

Verification use cases

| ID | Expectation | Primary automated check |
| --- | --- | --- |
| UC1 | One chip for **`asdfasf /find-skills asdfasdf`**, plain **`textarea.value`** | **`external/ui/src/ui/chat/Composer.test.tsx`** (`composer highlights plain slash token as chip while editing`) |
| UC2 | Mid-line menu open after whitespace | **`draftSlash.test.ts`** (`slashMenuDraftAtCaret works after whitespace mid-line`) |
| UC3 | **`x/foo`** no chip for **`/foo`** | **`segmentComposerSlashSpans.test.ts`** (`segmentComposerSlashSpans skips letter before slash`) |
| UC4 | Line-leading **`/foo`** chip | **`segmentComposerSlashSpans.test.ts`** (`segmentComposerSlashSpans line start slash`) |
| UC5 | **`stripCoddySkillMarkdownLinks`** on legacy paste | **`segmentComposerSlashSpans.test.ts`** (`stripCoddySkillMarkdownLinks restores plain slash token`) |
| UC6 | User bubble keeps **`hi /demo there`** plain (no **`coddy-skill-span`**) | **`UserMessage.test.tsx`** |
| UC7 | Multiline YAML / paths keep **`\\n`** layout in **`user-message-body`** | **`UserMessage.test.tsx`** |
| UC7b | Display-only **`slugSlashes`** (plain **`/`** and legacy mix) | **`segmentComposerSlashSpans.test.ts`** (`slugSlashesForUserBubbleMarkdown …`; composer / legacy only, not transcript) |
| UC8 | Live **`coddy serve`**: **`fontFamily`** parity chip vs **`#composer`**, caret **`selectionStart === value.length`** at EOL after fill | **Playwright MCP** **`browser_evaluate`** after **`make build TAGS="http ui"`** |
| UC9 | User bubble hides **`coddy_attachment`** bodies, shows **`@path`** only | **`UserMessage.test.tsx`**, **`stripCoddyAttachments.test.ts`** |

## Composer command options

Once **`/compact`** opens the draft, the composer completes what the command takes. Two dashes after it (**`/compact --`**) offer the options **`--model`** and **`--reasoning`** (a lone **`-`** offers nothing, since the instructions may be a list); after **`--model `** or **`--model=`** (or the short **`-m`**) the list holds the configured models (the ids the composer's model selector offers, **`props.llmModels`**), narrowed as the id is typed by a case-insensitive substring match, the broadest of the rules the server resolves a name by (a whole id or a model name without its provider wins first, see [Context compaction](../features/compaction.md#the-compact-command)). **ArrowDown** / **ArrowUp** move the highlight, **Enter** and **Tab** put the row into the draft with a space after it, **Escape** closes the list and leaves the draft alone. Picking **`--model`** opens the models at once.

After **`--reasoning `** (or **`-r`**) the list holds **`default`** and the levels of the model the draft's **`--model`** names. **`/goal`** takes the same two options: **`--model`**, completed from the configured models, and **`--reasoning`**, completed from **`default`** and the levels of the model the draft's **`--model`** names (resolved like the server does: the exact id, else the one id that contains it), or of the session's model when the draft names none (**`commandReasoningChoices`**). The levels come from **`GET /v1/models`** (**`reasoning_levels`** of every row, **`llmReasoningLevelsByModel`**). See [Session goal and supervisor](../features/session-supervisor.md#commands).

![The model list under the composer after /compact --model](../assets/compact-model-picker-open-dark-1280.png)

*The composer completing the value of `--model` (Dark, 1280 px).*

![The reasoning levels under the composer after /compact -m luna -r](../assets/compact-reasoning-picker-open-dark-1280.png)

*The composer completing `-r` with the levels of the model `-m` names (Dark, 1280 px).*

- The list is the third face of the picker shell (**`.slash-menu`**, the bottom sheet on the stacked shell), **`data-testid="command-arg-menu"`**, rows **`command-arg-row-<id>`**; it needs no request.
- Visibility, the replaced range and the typed prefix come from **`commandArgDraftAtCaret`** in **`external/ui/src/ui/skills/draftCommandArg.ts`**, which mirrors **`parseCompactCommand`** (**`internal/agent/compact.go`**) and **`ParseGoalCommand`** (**`internal/session/goal_command.go`**): the command opens the draft, options come first, and the first word that is not an option starts the instructions or the objective, where nothing is completed. A bare **`/compact `** or **`/goal `** opens nothing, so **Enter** still sends the command.
- Tests: **`draftCommandArg.test.ts`**, **`Composer.commandArg.test.tsx`**.

## Composer **`@`** mentions

- **`textarea#composer`** keeps plain **`input`** including every literal **`@`** mention, and **`POST /v1/responses`** sends that text as typed: the server resolves the mentions when the message is sent (**`internal/session/mentions.go`**, the grammar in **`internal/mention`**), the same resolver the console, ACP editors and the Telegram bot use. The composer no longer derives **`attachments`** from the draft; **`extractAtFileAttachments`** (**`external/ui/src/ui/skills/draftAt.ts`**) only feeds the recent picks. What a mention attaches and its limits: [Mentions](../features/mentions.md).
- The **`@`** menu asks **`GET /coddy/mentions`** (**`q`** = the text after **`@`**, **`limit=50`**; the first query after the picker opens adds **`refresh=1`**, so a file written a moment ago is offered). Rows are **`MentionRow`**s (**`external/ui/src/ui/skills/mentionRows.ts`**): **`kind`** (**`file`**, **`directory`**, **`session`**, **`rule`**, **`agent`**, **`plan`**, **`doc`**, **`scheme`**), **`insert`** (the text that replaces **`@`** plus the query), **`label`**, **`detail`** and **`continue`**. Each row leads with a kind label (**`.mention-kind`**, the meta kinds on the accent); a **`scheme`** row is **`@session:`**, **`@rule:`**, **`@agent:`** or **`@coddy:`** and narrows the search to that kind.
- Choosing a row replaces **`@`** plus the query with **`insert`**. A **`continue`** row (a folder, a scheme hint, a folder **`@rule:`** offers) adds no space and keeps the picker open on its new query - **`@src/`** lists what **`src/`** holds; any other row ends the mention with a space, quoted (**`@"my notes.md"`**) when the path holds one. A quoted folder (**`@"my notes/`**) closes its quote ahead of the caret, so the draft names the folder even if no file follows, and the next quoted pick takes that quote over (**`applyMentionRow`** in **`mentionRows.ts`**). A second answer for the same draft - the server's rows after the recent picks, a retry while the index builds - keeps the row the arrows moved to. **`Composer`** defers two **`updatePickerMenus`** ticks after a finished pick so the dropdown does not immediately reopen on the trailing space.
- **ArrowDown** / **ArrowUp** move the highlight (**`is-active`**, **`aria-selected`**, scrolled into view); **Enter** and **Tab** take the highlighted row. The picker works while a turn runs, so a queued follow-up can mention a file too.
- A query starting with **`/`**, **`~`**, **`./`** or **`../`** browses that folder on the server, anywhere on disk; a scheme-less query ranks the session's workspace (file name first, then path segments, then letters in order) and merges in the rules, subagents and plans whose names match. When the server matched more than the list holds, **`.mention-more`** (**`data-testid="mention-more"`**) says **`50 of 1204, type to narrow`** on the title row, which stays on screen however far the list scrolls; while the first index of the workspace is still being built the picker asks again every 400 ms, up to five times.
- An empty **`@`** prefix (caret right after **`@`**) shows the recent picks from **`localStorage`** (**`workspaceAtRecents`**) first, keyed by **`sessionId`** (or **`__no_session__`** before the first assigned id), then the server's answer to an empty query: the three scheme hints and the top of the workspace. Recent entries come from file and folder picks and from **`extractAtFileAttachments`** on successful profile sends (**`migrateWorkspaceAtRecents`** merges when the client generates or the server rotates **`X-Coddy-Session-ID`**).
- The draft lexer (**`atMenuDraftAtCaret`**) opens the menu on an **`@`** at line start or after whitespace, an opening bracket or a quote; it accepts **`~`** and **`+`**, a quoted prefix (**`@"my no`**, spaces allowed until the quote closes) and **`:`** right after **`session`**, **`rule`** or **`agent`**. Fenced code blocks, inline code spans and Markdown blockquote lines suppress it, in parity with **`draftSlash`** (**`inMarkdownFenceBeforeCaret`**, **`blockquoteLine`**).
- Mirror **`@`** styling uses **`segmentComposerMirrorSpans`** (**`composer-at-chip-inline`**, **`data-testid="composer-at-chip"`**). **`listAtPathSpans`** (**`draftAt.ts`**, built on **`parseMentions`**, the twin of **`internal/mention`**'s **`Parse`**) finds the tokens - a path, a folder, **`@session:<id>`**, **`@rule:<name>`**, **`@agent:<name>`**, a quoted path, a web page - and a token is chipped only when the server has said sending would attach it: 150 ms after typing stops the composer posts the draft to **`POST /coddy/mentions/check`**, which runs the resolver dry (nothing read, listed or fetched) and answers per token with the part that resolves (**`typed`**) and what it names. So **`@google/genai`** in **`npm install @google/genai`** stays text, **`compare @src/a.go b.go`** chips **`@src/a.go`** alone, and a token not answered for yet stays text; a row picked in the picker is chipped at once. The draft at the caret keeps its chip while the picker is open on it; text after the caret that is still inside the draft stays on the active token until the **`atMenuDraftAtCaret`** lexer breaks out. **`draftAt.test.ts`** reads **`internal/mention/testdata/grammar_cases.json`**, the cases the Go grammar is tested against.
- A query with zero matches keeps the picker open (**`Nothing matches`**) instead of collapsing the menu (**`composer-at-chip-inline`** hides for **`atNoMatch`**, same **`atIdx`**, **`prefix`** as the stale filter).
- Stacked-shell viewports (**`(max-width: 1199px)`**) render the mention and slash pickers as a **`slash-menu--sheet`** so the panel is usable on phones, over a transparent backdrop (**`slash-sheet-backdrop--clear`**) that closes it on a press outside and dims nothing.
- The user bubble collapses every **`<coddy_attachment>`** the message was sent with (**`stripCoddyAttachmentsForUserDisplay`**, the twin of **`mention.ForDisplay`**): back to the mention that brought it (the **`mention`** attribute, else **`path`**), or to nothing when the text already carries that mention; the body of a **`/skill`** and a rule a mentioned path pulled in show nothing. The scan walks CDATA sections, so a file that contains **`</coddy_attachment>`** cannot leak its tail into the bubble.

### Line ranges (**`@path:N-M`**)

- A mention may narrow a file to a **1-based inclusive** line range: **`@Dockerfile:21-31`**, or in the forms editors and code hosts write, **`#L21-31`**, **`#L21-L31`**, **`#L21`**, **`#21-31`**. **`listAtPathSpans`** absorbs the suffix, so the mirror chips the whole token as one **`composer-at-chip-inline`**; the range must end the token (**`:21-31x`** stays prose) and **`1 <= start <= end`**. **`internal/mention/grammar.go`** carries the same grammar server-side, and the two test suites share their literals (**`internal/mention/testdata/grammar_cases.json`**).
- Only those lines reach the model. The range rides **`acp.Resource.URI`** as a **`#L<start>-<end>`** fragment (**`lineRangeURI`** / **`sliceLines`** in **`internal/session/promptfiles.go`**) and **`resourceAttachmentXML`** (**`internal/agent/mentions.go`**, over **`mention.Attachment`**) turns it into **`<coddy_attachment path="..." name="..." lines="21-31">`**. An end past the last line clamps. A range the file cannot honour (zero, inverted, or starting past the last line) is never widened into the whole file: an explicit **`attachments[]`** range or a client **`resource`** with such a **`#L`** fragment is refused (**`ErrLineRange`**, HTTP **400**), and a range typed into the prompt text attaches a note naming how many lines the file has. The **`lines`** label is written only for a body that really is the slice; a **`source.literal`** or byte-offset (**`source.start`** / **`end`**) body travels without it. The picker preview is a snapshot taken when the panel opened; the lines that reach the model are read from disk at send time, and a session switch drops the preview. **`stripCoddyAttachmentsForUserDisplay`** collapses such a block back to **`@path:N-M`**; a plain mention never covers a ranged one of the same path, nor the other way round.
- Typing the **`:`** after a path closes the mention picker on its own (**`:`** is no **`MENU_PATH_CHAR`** outside the scheme hints) and opens the **line-range picker** in its place: **`atRangeDraftAtCaret`** / **`replaceAtRangeSuffix`** / **`highlightedRange`** in **`external/ui/src/ui/skills/draftAtRange.ts`**, panel **`data-testid="at-range-picker"`** rendered through the same portal / **`slash-menu--sheet`** chrome as the **`@`** menu. It previews the file (**`GET /coddy/workspace/file`**, one fetch per path, workspace files only: a range typed after an absolute path still reaches the model, without a preview) and highlights **`at-range-line--sel`** as the digits are typed; a start without an end highlights that one line.
- The composer text stays the only input - there are no number fields. On desktop the rows are buttons: **`mousedown`** anchors the range, dragging over rows extends it, and each step rewrites the suffix through **`replaceAtRangeSuffix`** (**`preventDefault`** keeps focus in the textarea). On **`isMobileShell`** the rows render as plain **`div`**s with no pointer handlers - a phone has no mouse to drag with, so the range is typed.
- A path that does not resolve leaves the panel closed, so **`@user:1-2`** in prose never opens an empty panel; the settled path is remembered so the next digit refetches nothing. **`Escape`** dismisses the panel and suppresses it for that mention until the draft moves on; **`Enter`** is left alone and still sends.

| Case | Expected | Automated check |
| --- | --- | --- |
| AR1 | **`@f.go:21-31`** chips as one token and attaches only those lines | **`draftAt.test.ts`**, **`internal/mention/mention_test.go`** (shared **`grammar_cases.json`**), **`features/at_line_range_mention.feature`** |
| AR2 | **`:21`**, **`:21-31x`**, **`:31-21`**, **`:0-5`** are not ranges | **`draftAt.test.ts`**, **`internal/mention/mention_test.go`** |
| AR3 | Colon opens the picker; digits move the highlight | **`Composer.test.tsx`**, **`draftAtRange.test.ts`** |
| AR4 | Desktop drag writes the range; mobile rows are not buttons | **`Composer.test.tsx`** |
| AR5 | Unresolvable path keeps the panel closed | **`Composer.test.tsx`** |
| AR6 | User bubble shows **`@path:N-M`** instead of the attachment body | **`stripCoddyAttachments.test.ts`** |

| Case | Expected | Automated check |
| --- | --- | --- |
| AT1 | Spaces inside paths ( **`readme copy.md`**, **`@"my notes.md"`** ) work in the picker draft and resolve server-side | **`draftAt.test.ts`**, **`features/mentions.feature`** |
| AT2 | The picker asks **`GET /coddy/mentions`** (**`refresh=1`** on open), names each kind and says how many matched | **`Composer.test.tsx`**, **`TestCoddyMentionsGet`** |
| AT3 | Arrow keys move the highlight; **Enter** inserts it with a space, also while a turn runs; a folder keeps the picker open | **`Composer.test.tsx`** |
| AT4 | **`@`** inside **`session/prompt`** text alone resolves (no duplicate when **`attachments`** or **`resource`** already has body text) | **`TestHydratePromptContentBlocksExpandsAtInText`**, **`features/mentions.feature`** |
| AT5 | The bubble collapses attachments back to the mentions that brought them, CDATA-aware | **`stripCoddyAttachments.test.ts`**, **`internal/mention/mention_test.go`** |

## Transcript message types

Each user message or agent reply is an article with a localized accessible name, "Your message" or "Agent reply" in English.
The same name appears at the start of the message as a native level 6 heading (`<h6>`).
The heading is visually hidden and does not change the layout or the Tab order.

Use your screen reader's heading navigation to find the start of a message.
In NVDA browse mode, press `6` for the next level 6 heading or `Shift+6` for the previous one.
`H` and `Shift+H` move through headings of all levels.
Markdown headings in replies keep their original levels, so `6` and `Shift+6` also stop at level 6 headings in replies.
These are screen-reader commands, not Coddy shortcuts.

Heading navigation reaches only messages currently rendered in the transcript.
In a long chat, use **Show earlier messages** at the top of the transcript to load more history.

![A thinking block expanded above the answer](../assets/thinking-block-open-dark-1280.png)

*A thinking block expanded above the answer*

![A long transcript with tool cards and answers](../assets/transcript-long-dialog-1280.png)

*A long transcript with tool cards and answers*

The chat transcript renders a flat list of UI message blocks. Each block has a `type` and a minimal set of required fields.

- `user_message`
  - Plain user input text (**no Markdown**; **`pre-wrap`** preserves line breaks).
- `background_wake`
  - The first row of a turn nobody typed: background tasks the model started ended and the server woke the agent (**`notify_on_finish`**, on by default) ([Background tasks](../features/background-tasks.md#what-the-woken-turn-looks-like)). It renders as **nothing**, neither a user bubble nor a note: the agent's answer follows the previous turn as the work carrying on, and the bell on the task's card in the Tasks panel says what woke it (*Woke the agent when it ended*).
  - Built from the **`background_wake`** frame of the relay while the turn streams and from the **`background_wake`** field of the message after a reload (**`parseBackgroundWakeTasks`** in **`chat/backgroundWake.ts`** reads both shapes). It opens a turn like a user message: the live status line counts from it, the next edit counts it the way the server counts user messages, and a failed woken turn offers no retry - nothing typed to send again.
- `thinking`
  - Renders model reasoning as a lightweight disclosure row.
  - Status `in_progress` shows label `thinking...` and a running clock.
  - Status `completed` shows label `thinking` with the measured duration (none when nothing was measured) and preserves the text for review.
  - When the provider reports what the reasoning cost, the tokens follow the duration: the short count the live status line uses, the exact number in its tooltip. The count comes from **`reasoningTokens`** of the **`token_usage`** event that ends the model call while the turn streams, and from **`reasoning_tokens`** of the assistant message after a reload. An OpenAI-compatible server reports it as **`usage.completion_tokens_details.reasoning_tokens`** and the Codex backend as **`output_tokens_details.reasoning_tokens`**; Anthropic and Devin do not break it out, and their rows show no count.
  - A provider that keeps the reasoning text to itself and reports only its cost (an OpenAI `o`-series model behind an aggregator) gets a row too, with the count and no text. It appears once the transcript is read from the server - when the turn ends, or on a reload in the middle of it, which keeps the text still streaming after the row; opened, it says the provider did not return the reasoning text.
  - Multiple `thinking` blocks may appear in one turn (reasoning can resume after tool calls).
- `tool_call`
  - A single tool execution row, same disclosure chrome as **thinking** / **memory** (**chevron**, **`thinking-label`**, **`thinking-dur`** for duration or **`-`**).
  - The label is what the agent is doing, not the function it called: the tool id is translated through the **`tool.name.*`** catalogue (**`reading a file`** / **`читаю файл`**, **`running a command`** / **`выполняю команду`**). A tool an MCP server serves is named by **`tool.name.mcp`** from its `server__tool` id - **`calling browser_navigate on the MCP server playwright`** / **`запускаю browser_navigate на MCP-сервере playwright`**, the `mcp__server__tool` spelling read the same way - and anything else without an entry keeps its raw id. **`read`** serves files and directories from one tool, so it says **`browsing a directory`** / **`просматриваю директорию`** only when the arguments prove it (**`recursive`**, **`show_hidden`**, or a path ending in a separator).
  - Next to the label, **`.tool-summary-target`** names the one thing the call acts on - the path it reads, the command it runs, the skill it loads - from the same **`toolCallTargetText`** the live status line uses. An MCP server names its own arguments, so a call of its that takes none of **`path`** / **`filePath`** / **`file_path`** / **`url`** / **`name`** shows the first argument that reads as a label instead: a non-empty single-line value of at most 120 characters, never a body. A Coddy tool keeps naming the argument it is documented to take. Label, target and duration share one line (**`.thinking-head`**): the target is what gives way, clipped with an ellipsis and carrying the full value as its **`title`**, so a long path never wraps the row onto a second line. A **`read`** of part of a file adds the lines it takes after the path, the way a mention writes them: **`read.go:120-180`** for **`offset`** 120 and **`limit`** 61, **`read.go:1-40`** for a limit alone, **`read.go:240-`** for an offset that reads to the end; a read of the whole file shows the path alone. The path gives way to the ellipsis and the range never does, and the tooltip carries both. The target, the **(failed)** marker and the duration are one group: when the label leaves the group too little of its line - an MCP tool's label names the server and the tool in a sentence - the whole group moves under the label, and a label longer than the row wraps inside it; the row is never wider than the transcript. Without a separate target, the duration follows the last word of the wrapped label when it fits and otherwise wraps normally.
  - A path is shown **relative to the directory the work is in** when that spelling is shorter (`relativeToolTarget`). The roots are the session's directory and the worktrees of its workspace, deepest match first, so a file inside a worktree reads against that worktree rather than against the checkout it hangs under. Only real paths are rewritten, never a command, a pattern, a url or a name, and the absolute path stays in the row's `title` and in the expanded card. The live status line names no path at all: it carries the phase of the step and nothing it acts on.
  - While **`pending`** or **`in_progress`**, the summary label uses a **`...`** suffix (for example **`reading a file...`**). **`startedAtMs`** drives a live duration until the tool finishes.
  - When a structured preview and a returned body are both present, they touch and share the outer corners as one continuous execution card; there is no gap, duplicate border, header or divider between them. The body carries no **Result** label: it is the only thing under the call.
  - A **failed** call says so on its summary row - **`.tool-failed-marker`** (**`data-testid="tool-failed-marker"`**) renders **(failed)** / **(ошибка)** in the theme's deletion red between the target and the duration - so the failure reads while the row is still collapsed, instead of being a coloured dot inside the expanded body.
  - Details reuse the permission card's tool-specific preview without approval actions. **read**, **grep**, **glob**, and **print_tree** receive compact structured argument previews; unknown tools keep a styled monospace fallback. In **run_command** and **ssh_run_command**, the copy button sits beside the command after the **`$`** prompt (**`data-testid="tool-preview-copy"`** in the transcript, **`permission-prompt-copy`** in a permission prompt). The header gives the server's interpreter for a local call (**`shell`** from **`GET /coddy/workspace/context`**, held in **`chat/hostShell.ts`**) or the host and optional port for SSH. For a call with **no arguments**, the result appears directly below the action. If the call has no output, is still running, failed or was cancelled, the status bar (**`data-testid="tool-action-preview"`**) shows its state. **load_skill** shows no argument card at all, because the summary row already names the skill. Large **`write`** / **`write_file`** code previews and **`apply_patch`** / **`edit`** diffs use the shared measured viewport: **More…** appears only for real overflow, preserves the card height while enabling internal scrolling, and **Less** clips the body again and returns it to the top. A command block and every other preview without that toggle is never capped, on a phone either, so a long command wraps above its output instead of spilling over it. Generic returned bodies remain plain text. Completed **`load_skill`** calls render Markdown; the supported structured tools render dedicated cards described below. Failed calls keep the raw monospace panel. If truncated (19 content lines plus **`...`**), apply the capped result viewport (~20 lines) with **overflow-y** hidden until **More…**; **More…** (**`data-testid="tool-result-more"`**) performs **GET `/coddy/sessions/{id}/tool-calls/{toolCallId}`**, then enables **overflow-y auto** at the same height and becomes **Less** (**`data-testid="tool-result-less"`**); **Less** restores the clipped preview without a second GET while **fullResultText** stays in memory. Both preview and result controls use the shared left-aligned **`tool-overflow-toggle`** tab button.

![Tool call label](../assets/web-ui/tool-label-wrap-dark-390.png)

*Without a separate target, the duration follows the label's last line.*

## Live status next to the typing dots

For the whole of a running turn, streaming text included, a Coddy-logo work indicator carries a live status line (`TypingDotsMessage.tsx`, pure derivation in `chat/liveStatus.ts`, visual contract in `DESIGN.md`).

The indicator replaces the three bouncing dots with a 14px SVG (`coddy-work-indicator`). Its cropped logo `viewBox` optically matches the workspace `FolderIcon`. The root SVG stays still, and the dim inner ring (`coddy-work-indicator-ring`) stays fixed. The outer C contour (`coddy-work-indicator-c`) rotates and grows from a short arc to a near-full circle, then shrinks, looping continuously. The CSS animation `coddy-work-orbit` rotates the contour; `coddy-work-arc` changes its `stroke-dasharray` and `stroke-dashoffset`. It has no plate, background or shadow, and the row height stays unchanged. Under `prefers-reduced-motion: reduce` and in the invisible idle slot, the indicator uses a static Coddy C with the fixed inner ring. The row keeps its `typing-dots` and `typing-dots-status*` hooks; timers, status phrases and task counts are unchanged.

![The Coddy-logo work indicator beside the live status line](../assets/work-indicator-dark-1280.png)

*The outer C rotates, grows and shrinks around the fixed dim inner ring*

![A running turn: 18s, 99 tokens, 1 running task, Writing the answer](../assets/turn-progress-live-line-dark-1280.png)

*The live line of a running turn: the turn clock, the generated tokens, the running background task and what the agent is doing*

![The first message of a new chat on screen at once, the live line reading Preparing the session while the session's MCP server starts](../assets/session-start-preparing-dark-1280.png)

*A new chat three seconds after its first message: the message is on screen, the chat already named, and the live line says the session is being prepared while its MCP server starts*

![The working status without a todo checklist, below the last answer and above the composer](../assets/web-ui/live-status-spacing-working-dark-1280.png)

*The working status without a checklist, above the composer*

- The turn's own numbers lead the line: how long the turn has been running, how many tokens the model has generated in it, how many background tasks are running right now (`15m 08s · 13.5k tokens · 1 running task · Thinking…`). Before the first token the line is the clock and the phrase alone (`57s · Waiting for the model`), and the tasks segment appears only while something runs. It is a button: it opens the [Tasks panel](../features/background-tasks.md#ui).
- On phones up to 599 px wide, the task count reads `1 task` or `2 tasks`, including after the turn ends. Russian uses `1 задача`, `2 задачи`, `5 задач`. The button keeps its full accessible name. Tablets and desktops keep the full running-task label.
![Compact task count on a phone](../assets/web-ui/phone-task-count-dark-390.png)

*The phone's live line with the task count beside time and tokens.*

- Generation speed follows the output token count, for example `1.2k tokens · 9.8 tok/s`. Each model call starts a fresh window: 200 tokens with a 50-token step, then 500 tokens with a 100-token step once the call has written 500. While streaming, speed appears at the call's 200th token and stays for the rest of the call, so a call shorter than that shows it only in the finished line. It refreshes every five seconds, including a partial step; a stalled stream keeps the last value. The measurement includes text, reasoning and tool arguments, from the first output delta to the last, and excludes tool execution, permission waits and time to the first token. Live token counts are estimates. When the turn finishes, is cancelled or fails, a caption is saved when the turn wrote output. It pairs total output tokens from all calls with the average across measured calls when available; reopening the session restores it. Blocking (non-streaming) providers and ACP agent models have no measurable per-model streaming boundaries, so their live output counts have no speed. A streamed call delivered in a single output chunk has no measurable generation interval either: neither its tokens nor its time contribute to the speed average, but its output still counts toward the turn total. With no measurable call interval, live output counters still work, but the persisted generation caption has no speed. Speeds below 2 use two decimal places, below 10 one, and 10 or more none.

![Generation speed during streaming](../assets/generation-speed/generation-speed-live-dark-1280.png)

*The live line shows generation speed immediately after the output token count*

- A finished turn keeps the same line without the phrase of the step: the Coddy mark at rest, how long the turn ran, the tokens and the average speed (`1m 21s · 1.2k tokens · 9.8 tok/s`). Hover over it for the time it finished. While tasks the turn started still run, the same line ends with their count and the mark keeps turning.

![The finished turn's line](../assets/generation-speed/generation-speed-completed-dark-1280.png)

*The finished turn's line stays after a reload*

- When the turn has ended and background tasks it started are still running, the indicator stays at the tail of the transcript with the count and nothing else (`1 running task`): no clock and no tokens, because there is no turn to time. It opens the same panel, and it goes as soon as the last task finishes.
- Between turns an empty, transparent slot keeps the live line's room. The live line uses the same padding with or without a checklist, matching the spacing of the surrounding transcript rows. The slot and the tasks-only line stand above the checklist when it is shown.
- The clock and the tokens are the server's: the agent publishes `turn_progress` on the turn stream ([HTTP API](../reference/http-api.md)) and keeps the same numbers behind `GET /coddy/sessions/{id}/activity`, which a reloaded tab reads, so the clock carries on where it was. `chat/turnProgress.ts` folds the two sources: a reading names its turn by the server's `startedAt` and is dated by the turn's age on the server's clock, so the newer reading wins whichever way it came - an activity answer read before the stream's last frame and delivered after it is dropped, and an answer a throttled tab handles seconds late is still the same turn. The tab drops the numbers when the turn ends and on any activity read that finds the session idle, so the next turn never opens on the previous turn's clock. A server that predates `turn_progress` leaves the clock counting from the turn's user message, without tokens.
- The phrase of the current step, and a step counter when the step runs something other than the model - a tool call (`2m 05s · 1.2k tokens · Running a command · 45s`). Waiting, thinking and writing are covered by the turn clock. On a phone the line takes two rows: the turn's numbers next to the indicator and the phrase under them, so the numbers stay where they stand when the turn ends.
- **The line carries the phase and nothing the step acts on.** No path, no command, no pattern, no url: what a step acts on is named once, on the transcript row above the line. So every phrase is complete on its own - `Running a command`, never `Running` waiting for a command to follow it - and a phrase that reads as a fragment fails the dictionary check in every locale (`external/ui/src/ui/i18n/statusPhrases.test.ts`). A phrase too long for the row ellipsizes rather than wrapping it.
- Priority: unresolved permission prompt → unresolved question prompt → running tool call (an `in_progress` call beats a later announced `pending` one) → in-progress thinking (`Thinking…`) → answer text as the turn's newest row (`Writing the answer`) → waiting on the model. The line always carries a phrase beside the indicator. (A delegation to the memory subagent shows here as its `spawn_agent` tool call; the `Working with memory` phrase belongs to the child's own `coddy_memory_*` tools, not to the parent turn.)
- The two prompt states render **no** step counter: nothing is running while the operator decides. The turn clock keeps counting.
- A plain wait escalates with time: `Waiting for the model` → `The model is taking longer than usual` (15 s, `typing-dots-status--slow`) → `Still no response from the server` (60 s).
- Before that, a turn that has shown nothing since its message reads `Preparing the session…` until the server reports it talks to its model: the first `turn_progress` of a turn carries the `preparing` phase while the turn brings in its MCP servers and waits for its model's context window (`withPreparingPhase` in `chat/liveStatus.ts`). The wait does not escalate meanwhile, since it is not the model that is slow.
- A tool Coddy does not define takes the generic `Running a tool`, which says nothing about a call an MCP server serves, so that one phrase names the server and the tool instead - `Calling browser_navigate on the MCP server playwright`. That is the identity of the step, not its arguments; what the call acts on is read on the transcript row above, which names the server and the tool as well.
- Derivation scans back to the last `user_message`, so a stale `in_progress` row from a finished turn never drives the label. The console twin of the phrase table lives in `external/cli/status.go`.

## Tool call card (bundled SPA, current)

While the model generates arguments for a supported tool, the row can show a bounded preview of its main input, such as a command, search query or path. For `run_evals_tool`, `preview_server` and `spawn_agent`, it can show `description`, but not the script code or subagent prompt. For `run_command` and `ssh_run_command`, the first non-empty `description` or `command` encountered is shown without switching fields during streaming; the model is instructed to put `description` first. Once all arguments are parsed, `description` supplies the title regardless of order. The preview is a draft, not a tool result. The call still waits for complete arguments and the usual permission check before execution. Providers that do not stream argument fragments cannot show this preview until the arguments are complete.

![The command preview in the tool row and the Preparing a command label in the live footer](../assets/web-ui/live-command-preparing-dark-1280.png)

*While the model streams the arguments, the tool row shows the command so far and the live footer reads Preparing a command.*

![The permission card of an edit: the diff, then Allow, Allow always, the two session switches and Reject](../assets/screenshot-tool-previews-dark.png)

*The permission card of an edit: the diff it is about to apply, then the answers, the two session switches before Reject*

![A long tool result collapsed behind More and expanded with Less](../assets/screenshot-tool-previews-overflow-dark.png)

*A long tool result collapsed behind More and expanded with Less*

The expanded preview omits a header that repeats the action or short target already on the summary row. Paths that do not fit or open a file, metadata, warnings and copy controls remain available. A permission prompt keeps the label needed to confirm the action. Built-in tool names use localized labels; standard JSON arguments use readable localized field labels. Unknown tools and fields retain their names, and external data and command output retain their text.

![Expanded tool previews in the transcript](../assets/web-ui/tool-previews-expanded-dark-1280.png)

*Expanded tool previews in the transcript.*

The scheduler tools (`coddy_scheduler_*`) have a card of their own instead of their JSON: the bar names the job and what happened to it (*resumed*, *run started*, *was not running*, *created*, *updated*, *deleted*), a job read or created is shown as its fields - description, schedule with its human reading, state, next run, mode, model, folder - with the instruction rendered as Markdown, the job list as one row per job and the runs of a job as one row per run with its status and duration.

Every other built-in tool that answers in a known shape, and every tool of an MCP server, has a card too (`StructuredToolCard.tsx`, the parsing in `chat/structuredToolDisplay.ts`), instead of its JSON arguments over the text it wrote for the model:

- `http_request` names the address it really fetched, query included, and everything that changes where it went or what it trusted: the call's headers with credential-bearing ones masked (the headers `tools.http_request.default_headers` adds to every request are not arguments of the call; its permission prompt lists them), the body (its kind, its file or form fields, and the JSON or text it sent), the proxy with its credentials hidden, a skipped certificate check in the failure colour, followed redirects, the timeout, the output file and the rationale. The response - status, masked headers, the body in monospace, the tool's notes - sits under a rule;
- `switch_model` shows the model, the reasoning level and how long it applies, as the tool reported them after the switch;
- Expand a background command or subagent launch to see one card, just as in the Tasks panel. Select the heading with the chevron to show or hide the output. Each card in `background_list` opens independently. **Stop task** and **Clear** stay in the panel. The list shows the status at the time of the response. A lookup by ID also shows the current status in this chat. If it has changed, the earlier status is marked "At time of response". `background_output` and `background_wait` open the card with the saved output scrolled to the last line. Only the panel polls for new output. `preview_server` shows a link to the page, the task and when it stops;
- `coddy_docs_search` links each hit into the documentation reader, and `coddy_docs_read` renders the section it read with a link to it and its line range;
- `plan_list` / `plan_read` / `plan_write` show the plans, a plan's name and overview over its body, and the plan a write wrote; `session_describe` the title, the tags and what changed; the `config_*` tools their answer as fields, with the values the server redacted; the `coddy_memory_*` tools a `.md` note as a document and search hits as rows; `keep_result` and `compact_context` their arguments as fields;
- an MCP server's call shows its server and tool in the bar, its arguments as fields, and its answer by its shape: a JSON object as fields, other JSON indented, Markdown as a document, anything else as monospace text. Numbers and JSON are shown as the server wrote them, never printed back from a parsed value: an id past 2^53 such as `12345678901234567891` is not rounded, a repeated key is a row per value, and an escape such as `\u00e9` stays in the indented JSON (`chat/jsonSource.ts`). The same holds for the arguments and for the JSON body of `http_request`.

A failed or cancelled call, and one whose arguments do not parse, keeps the raw panels. For a truncated task log, expanding the row loads the full saved output. Other truncated answers use **More…** / **Less** below the card body so the header row stays in view.

![Read-only background task cards in the transcript](../assets/web-ui/tool-previews-background-dark-1280.png)

*Background task cards in the transcript.*

In the parent chat, expand `subagent_steer` to see the instruction and any attached files. The row shows the subagent's name when available, otherwise its session ID. Use **Copy message** to copy just the text. **Added to queue** means the server accepted the instruction. It does not tell you whether the subagent has read it. Select **Show transcript** to open the child chat.

![An instruction and two files queued for the reviewer](../assets/web-ui/subagent-steer-expanded-dark-1280.png)

*The parent sends the reviewer an updated checklist.*

In a subagent chat, `subagent_peers` lists other subagents and incoming messages separately. The `subagent_message` row identifies the recipient by session ID. Expand it to read the message and see any attachments. **Added to queue** does not mean the recipient has read the message.

![A foreground subagent launch, a peer list and a queued message](../assets/web-ui/subagent-peers-expanded-dark-1280.png)

*The send action shows the recipient's session ID once, next to the action label.*

If the model reaches its output limit before it finishes the arguments, Coddy skips that call. Earlier calls may already have changed files. The card shows `max_tokens` when known. Reasoning can use part of this budget. Raise `models[].max_tokens` in **Settings** or lower the reasoning level, then retry. For a large file, ask the model to write it in parts.

![A tool row cut off at the output limit: the limit and the guidance instead of an error](../assets/web-ui/tool-output-limit-dark-1280.png)

*Coddy skipped a write at the 4096-token limit*

![Structured cards in the dark transcript: an http request through a proxy, the background task list and a task's output](../assets/web-ui/tool-structured-cards-dark-1280.png)

*An http request, the background task list and a task's output*

![A read of screenshot.png: the picture previewed under the row, then the answer](../assets/read-image-preview-dark-1280.png)

*A picture the model was shown, previewed under the read's row*

A call that returned a picture - a `read` of an image file, an MCP tool's screenshot ([Images](../features/images.md)) - previews it under its row or its MCP card: one card per picture, the size of a sent attachment, seen with the row closed, that opens the original in the viewer the documentation reader uses. While the turn runs the card comes from `_meta.coddy.images` of the call's final update, after a reload from the `files` of the tool row, and the bytes go through the environment like an attachment's, so a remote server or a relay shows it too. It is the copy Coddy kept with the session, so a file overwritten later still previews as the call returned it. The card shows the copy's thumbnail, bounded to 512 px on its longest edge; older persisted thumbnails are not regenerated and may be smaller. A picture with none (a WebP, which the server cannot decode, or one over 16 megapixels, whose decode would cost too much) fills the card with the original. A failed call shows no card.

![Documentation search and read cards and the session filing card](../assets/web-ui/tool-structured-documents-dark-1280.png)

*A documentation search, the section it read and the session's title and tags*

![MCP calls in the transcript: arguments as fields, a JSON answer as fields under a rule, a Markdown answer as a document](../assets/web-ui/tool-mcp-cards-dark-1280.png)

*MCP calls: the arguments as fields, a JSON answer under them, a Markdown answer below*

![Structured cards on a narrow screen](../assets/web-ui/tool-structured-cards-dark-390.png)

*The same cards at 390px: the bar wraps rather than clipping the address*

![Scheduler calls in the transcript: a job read as its fields, a resume and a run as their outcome](../assets/scheduler-tool-cards-dark-1280.png)

*Scheduler calls in the transcript: a job read as its fields, a resume and a run as their outcome*

`share_file` gives the agent an explicit, permission-gated way to hand a report or other workspace file back to the operator. A successful call renders a downloadable file card under its tool row. The browser downloads an immutable copy kept in the session bundle, so the link does not follow later workspace changes; in a remote environment the same action fetches through the configured bearer-authenticated API route. A missing copy stays visible as unavailable rather than becoming a broken image or link.

When a later assistant answer refers to verified shared files, their cards render inline with that answer. Adjacent file markers form one responsive row, which wraps on narrow screens and keeps a 16px gap before the next paragraph; a row that ends the answer leaves the gap above the answer's copy button and time to their own 8px. A card is 134x140px (at most 118x132px on a phone, two to a row). Image artifacts show a thumbnail from their verified inline preview URL; non-image files keep their type tile. Every card keeps the same actions menu: **Mention in chat** puts the file's path into the composer as an `@` mention, **Copy** opens a submenu that copies the absolute path, the relative path or the file name, and **Download** saves the copy. On a desktop the submenu opens beside the menu under the pointer, on a click and on the right arrow, and the left arrow or Escape goes back to **Copy**; on a phone, a tablet or a touch screen the menu is one list, the three ways to copy under a **Copy** heading. Its **⋮** sits in the top right corner level with the extension badge in the top left, shows under the pointer, and is always shown on a phone or another screen without hover; the menu opens under it (above it near the bottom of the window), stays inside the window, follows the card while the page scrolls, and closes on a second press of **⋮**, a press elsewhere, **Escape**, **Tab** (the focus moving on from **⋮**), or when the card scrolls out of sight - out of the window, or under the chat's title or the composer. In a window shorter than the menu its items scroll. A right click on a card opens the same menu.

A click on a card opens the file it was copied from in a tab of the [Files window](#workspace-files), and so does a click on the thumbnail of a picture. The card opens it only while the file is in the chat's workspace: the listing of the transcript says where each source is (**`sourceState`**, [HTTP API](../reference/http-api.md)), and the card checks once more on the click. When the file was deleted from the workspace, the card says **File deleted** with its name struck through, a click opens nothing and **Mention in chat** is disabled, while the paths can still be copied and the copy downloaded; the thumbnail of a picture then opens the copy in the shared image lightbox. A file of another folder (the chat moved to a worktree after the file was shared) cannot be opened from the card either; its menu says the file is not in this chat's workspace.

![A shared file card whose source was deleted from the workspace: the name struck through and File deleted under it](../assets/web-ui/shared-file-deleted-dark-1280.png)

*A shared file whose source was deleted: the card says so, and the copy can still be downloaded from its menu*

![A shared file card inline in an answer, its actions menu open under the trigger and the Copy submenu beside it](../assets/web-ui/shared-file-menu-open-dark-1280.png)

*A shared file card inline in an answer, its actions menu open under the trigger and the Copy submenu beside it*

When `spawn_agent` continues a run with `resume`, the header reads **resuming a subagent** instead of **starting a subagent**, even when the card is collapsed. Select **Show transcript** on the task card in the chat or the Tasks panel to open the child session. When that link is available, the launch card has no separate prompt or launch notice underneath it.

If there is no link or the launch failed, the `spawn_agent` row names the subagent. Expand the row to read the task description and prompt. **Copy message** copies the prompt without the description or timeout. A continuation with files alone lists their names instead of a prompt. **More…** opens a long prompt in a scrollable area and **Less** collapses it. A prompt that fits has no button. The timeout sets the limit in seconds. The time beside the tool name shows how long it ran. If the history preview cuts off the arguments, the UI requests them in full once per incomplete preview, even while the call is running. If loading or parsing fails, the original text stays visible.

The active-turn badge of **History** and **Scheduler** sits over the item's icon, on its top right corner, in every shape of the rail: icon-only, labelled (wide) and the rows of the phone's **More** menu; it never follows the label. History counts each eligible active parent conversation once, whether its own turn is running or it has a running background process or subagent. Child transcripts never appear in the History list, and neither the list nor its badge enumerates `subagents/` directories. A scheduler run is counted on **Scheduler** alone. The Scheduler's count is read when the page opens and again at every turn's start and end, whether or not the Scheduler is open.

The happy path is in `features/spawn_agent_card.feature`, run by the `http,ui` godog harness through the React DOM test in `SpawnAgentCard.test.tsx`. Edge cases cover invalid arguments, absent/invalid timeouts, escaped prompt text, and history fetch failure.

Authoritative behaviour matches **`DESIGN.md`** tool timeline plus this checklist.

| Concern | Current behaviour |
| --- | --- |
| Component | **`ToolCallMessage.tsx`** - **`thinking-row coddy-tool-call-row`**, **`details.thinking-details.coddy-tool-details`**, **`data-testid`**: **`tool-details-{toolCallId}`** |
| Summary | Same pattern as **thinking** (**`thinking-summary`**, **`thinking-left`**, **`thinking-chevron`**), with **`thinking-label`**, **`.tool-summary-target`**, the failure **`.tool-failed-marker`** and **`thinking-dur`** inside **`.thinking-head`**, wrapping as described above; on a backgrounded **`run_command`** that duration is the task's clock (**`data-testid="tool-bgtask-elapsed-<id>"`**); **`aria-label="Tool summary"`** |
| Label | **`toolDisplayName`** (**`messages/toolDisplayName.ts`**) over the **`tool.name.*`** dictionary entries; a **`server__tool`** name (**`mcp__`** prefix accepted) reads through **`tool.name.mcp`** as *calling {tool} on the MCP server {server}*, and any other unknown id falls through to itself. **`background: true`** on a **`run_command`** picks **`tool.name.run_command_background`** (*running a command in the background* / *выполняю команду в фоне*), read only from complete arguments |
| Args | Shared **`PermissionToolPreview`** (no approval actions; the copy button sits inside a command block or in the corner of a field preview without a header, **`data-testid="tool-preview-copy"`**); large **write** / **write_file**, **apply_patch**, and **edit** bodies keep measured **More…** (**`data-testid="tool-preview-more"`**) / **Less** (**`data-testid="tool-preview-less"`**) overflow controls |
| Result | Generic output uses **`div.tool-call-result-card`**, **`aria-label="Tool result"`**, with inner **`pre.tool-result-pre`** and no header row; completed structured todo and **`plan_exit`** cards suppress redundant boilerplate results; **`load_skill`** renders Markdown, and supported tools and MCP calls use **`StructuredToolCard`** (**`data-testid="structured-tool-card"`**) |
| Markdown | Not used for tool **result** or **user** bubbles; **assistant** still uses Markdown per below |
| List merge | **`App.tsx`** **`loadMessages`** merges **`GET /coddy/sessions/{id}/tool-calls`** rows into **`resultText`**, **`resultWasTruncated`**, timing |
| Full text | First result **More…**, or automatic incomplete-args recovery for restored **`apply_patch`** / **`write`** / **`write_file`** / **`edit`** cards in any status - **`GET /coddy/sessions/{id}/tool-calls/{toolCallId}`**, using JSON **`result`** and **`args`** (same object includes **`meta`**). Transcript reconciles never replace complete args with the truncated 200-char **`argsPreview`** (**`pickRicherToolArgs`**), so live cards keep full previews across permission answers |
| Pictures | **`ToolImagePreviews.tsx`** under the row, outside the **`details`**: **`.tool-images`**, one **`button.tool-image-card`** per picture (**`data-testid="tool-image-open"`**, thumbnail **`tool-image-thumb`**) that opens **`ImageLightbox`**; only on a completed call, from **`images`** of the row (**`_meta.coddy.images`** live, the tool row's **`files`** after a reload) |
| CSS | **`styles/chat/_tool-rows.scss`**: transparent **`.coddy-tool-call-body`**, **`.tool-call-result-card`**, **`thinking-details:not([open])` body hidden**, **`.tool-images`** / **`.tool-image-card`**, plus result viewport / toggle classes above; shared **`.permission-preview*`** in **`_permission.scss`** and **`_tool-cards.scss`** beside it |

- `assistant_message`
  - Final assistant output text for the turn, after tool calls.
  - An answer carries no copy control and no time under it, finished or not: that row appeared as a turn ended and pushed the todo checklist and the live line down by its height. When an answer was written is the tooltip of the answer. A user's message keeps its copy control, its edit control and its time.

## Tool permission card

The inline approval gate is implemented by **PermissionPromptSection** and **PermissionPromptPreview**.

- Render the card only for a pending permission request. Read-only tools render their normal timeline row only; there is no informational no-approval card, checkmark, or explanatory sentence.
- Header: human action question plus one raw tool-id badge. The preview header is reserved for the path, shell, or operation scope so the tool name is not duplicated.
- Actions use the server-provided labels unchanged (**Allow**, **Allow always**, optional **Always allow `<program>`**, **Reject**). The options list is rendered from the SSE payload, so a fourth button needs no client change beyond layout.
- While the session asks, the server adds the session switches before **Reject**: **Bypass for this session** (**`allow_session_bypass`**, drawn in red, **`permission-prompt-btn--session-bypass`**) and, for a file write, **Allow edits for this session** (**`allow_session_accept_edits`**, **`permission-prompt-btn--session-edits`**). Either approves the call and switches the session, and the permission chip follows from the settings event ([Session settings](../features/session-settings.md#switching-from-the-permission-dialog)).
- The program-wide option only reaches the client for **run_command** on a single plain invocation. Its label already names the exact grant (**`curl`**, **`git status`**), so the card must render it verbatim rather than re-deriving a program name.
- Match the prompt to its **tool_call** by **toolCallId** and prefer that row’s **argsText**; fall back to **Arguments:** content in the permission payload.
- A turn the server woke on its own asks here too. Its prompt arrives on the composer relay the tab follows, is persisted as the session's pending prompt (so a reload restores it like any other), and the first answer from any client - this tab, another one, a console following the turn - settles it.
- **apply_patch** and **edit** render old/new line gutters and theme-aware added/deleted/context rows. Other filesystem mutation tools and **run_command** use compact structured previews rather than JSON.
- The collapsed preview is measured after layout. Show **More…** only when **scrollHeight > clientHeight**; keep the viewport bounded, switch it to internal vertical scrolling, and change the button to **Less**. Returning to the collapsed state restores clipping and re-measures overflow. The shared button is left-aligned; on phones it has a **36px** minimum height.
- Restored write permission prompts include **rm** and **rmdir** alongside the other filesystem mutation tools.

Automated checks:

- **external/ui/src/ui/chat/permissionToolPreview.test.ts**
- **external/ui/src/ui/chat/PermissionPromptSection.test.tsx**
- **external/ui/src/ui/messages/MessageList.test.tsx**

## Question card

![A question card: two questions, the options the model offered and a field for your own answer under each](../assets/web-ui/question-card-own-answer-dark-1280.png)

*A question ends with Other…, a field for an answer of your own, unless the model turned it off*

When the agent asks you something with the `question` tool, the card under its row lists each question's options behind their letters and ends the question with **Other…**, a field for an answer of your own, in single and multiple choice alike. The field follows the question's `custom` flag, which is on by default, since the options a model offers often miss what you mean. The model turns it off with `custom: false` only when the answer must be one of its options, a yes-or-no confirmation for example, and then the question lists its options alone. In a multiple-choice question the text you type joins the options you ticked. **Continue** or Return sends the answers, **Skip** or Escape skips the questions, and the tool row above the card keeps the whole offer with the letters you took marked.

A question without the flag offers the field too, so a server of an older version that leaves the flag out gets the same card. The console offers the same answer as **Custom answer...** ([Console](console.md)).

Automated checks:

- **external/ui/src/ui/chat/QuestionPromptSection.test.tsx**
- **external/ui/src/ui/messages/ToolCallMessage.test.tsx**
- **features/web_ui_question_own_answer.feature**

## Message editing and history rewind

Follow-up prompts reserve 34px above the bubble, matching the footer room below it (28px for the controls plus a 6px gap). Including the transcript row gap, ordinary text prompts have 44px above and below on desktop and 46px on the stacked shell; attachments add their own space. The first logical prompt keeps its existing spacing, even when older history is outside the rendered window.

![Follow-up prompt spacing and the Copy, Edit message and time footer](../assets/web-ui/user-message-controls-dark-1280.png)

*Follow-up prompts have matching space above and below; Copy comes before the circular-arrow edit control.*

Editing a sent message rewrites the conversation in place: the history is rewound to that message and the edited text is sent in the same session - no sibling conversation, nothing to navigate.

- Every user bubble carries an edit control (**`.msg-user-edit`**, **`data-testid="user-message-edit"`**, tooltip and accessible name **Edit message**) in **`.msg-user-foot`**. Its icon is a bare counterclockwise circular arrow with the same **`.msg-copy-icon-btn`** styling as Copy, always visible and in flow. The footer order is optional **Undo edit**, **Copy message**, **Edit message**, then the time. The edit control loads that message back into the composer draft (attachment chips are recovered from the persisted session-assets annotation) and records the 0-based **user** message index being edited. It does not rewind history until the edited message is sent.
- While a message is loaded for an edit, the composer says so: a banner above the card (**`.composer-edit-banner`**, **`data-testid="composer-edit-banner"`**) names it (**Editing message**, the start of its text, *Sending rewinds the conversation to this message*), the send button's accessible name becomes **Send edit**, the bubble is outlined (**`.msg-user-stack--editing`**) and every row after it is faded, since sending removes exactly those rows. **Escape** in the field (once no picker or popover claimed it) or the banner's cross (**`data-testid="composer-edit-cancel"`**) leaves the edit and puts back the draft and attachments the edit control replaced; another message's edit control switches the edit to that message and keeps the same draft to return to. Sending the edit gives that draft back too, so a follow-up written before using the edit control is not lost.
- Sending that draft calls **`POST /coddy/sessions/{id}/rewind`** with **`{"userMessageIndex"}`**. The draft and the editing state stay until the rewind lands - a failed request surfaces as a UI-log error row and nothing is lost.
- On **200** the client drops the shadow transcript and the persisted permission prompts of the removed tail, reloads the kept prefix from **`GET .../messages`**, and sends the edited text as the next turn of the same session.
- The server truncates **`messages.json`** at the edit point, moves the **`tool_calls/`** entries and **`ui_log`** rows of the removed turns into the undo snapshot (**`rewind_undo/`**, removed once a later prompt or another rewind retires it), and clears a pending permission prompt whose tool call left the transcript. **`session_rewound`** on **`GET /coddy/events`** tells every other tab or surface holding the session to reload the same way.
- A sent edit can be taken back while **`GET .../messages`** carries **`rewindUndo`**: the edited prompt carries **Undo edit** in its foot (**`.msg-user-undo-edit`**, **`data-testid="user-message-undo-edit"`**) and the banner slot says **Message edited** with **Undo** (**`data-testid="composer-undo-banner"`**, hidden by its cross for that edit; the prompt's control stays). Undo stops the edited turn if it still runs, calls **`POST /coddy/sessions/{id}/rewind/undo`**, and reloads the transcript; a refusal is an error row. Sending another prompt ends the undo, as it does on the server. File changes the removed turns made are not reverted, and both controls say so.

![The edit banner above the composer while a sent message is being edited](../assets/web-ui/message-edit-banner-dark-1280.png)

*Editing a sent message: the banner names it, the bubble is outlined and the turns sending will remove are faded.*

![The undo banner after an edit was sent](../assets/web-ui/message-edit-undo-dark-1280.png)

*After the edit is sent, Undo on the prompt and in the banner restores the conversation as it was.*

Automated checks:

- **internal/session/rewind_test.go** (in-place truncation, artifact cleanup, refusals)
- **features/session_rewind.feature** + **external/httpserver/bdd_rewind_test.go** (the endpoint's happy path)
- **external/ui/src/ui/messages/userMsgIndices.test.ts** (the index an edit names, a wake counting as a turn)
- **external/ui/src/ui/messages/MessageList.test.tsx** (the index an edit names when the transcript holds only the end of a long history, see **Long sessions**)
- **external/ui/src/ui/messages/UserMessage.test.tsx** (edit control visibility, the editing mark, Undo edit)
- **external/ui/src/ui/chat/Composer.editBanner.test.tsx** (the edit and undo banners, Escape, the send button's name)
- **external/ui/src/ui/App.messageEdit.test.tsx** (cancelling restores the draft, Undo restores the conversation)
- **internal/session/rewind_undo_test.go**, **features/session_rewind_undo.feature** and **external/httpserver/coddy_rewind_undo_test.go** (the kept tail, when the undo ends, stopping the edited turn)

## Background tasks panel

Screenshot: `docs/assets/screenshot-fullhd-tasks.png`.

The panel is docked **inside the session**, to the right of the transcript (`.bgtasks-panel`), not a shell drawer: a task belongs to the chat that started it. On `min-width: 1200px` the chat column yields only what the panel actually covers, so opening the panel on a wide window leaves the transcript and composer where they were. The route is `#/s/<sessionId>/tasks`, so a reload restores the chat and the panel together; closing writes `#/s/<sessionId>` back. A link that names a task (`#/s/<sessionId>/tasks/<task_id>`) still opens that card, and the address then drops the id. Pool tasks come from `/coddy/sessions/{id}/background-tasks*` (see `docs/features/background-tasks.md`); synchronous automation cards come from the loaded transcript.

- It **polls** rather than listening on SSE, because a background task outlives the turn that started it: every 2.5s while anything runs, every 15s otherwise. A poll against an unreachable server yields a normal error result, never an unhandled rejection.
- **Every pool task is one card** (`TaskCard`): status dot, a tag (`taskTag`: `shell`, the agent's name, `memory`, `server`), the title (`taskTitle`: the command, or the description of an agent run without the `agent <name>:` prefix the pool writes) and a meta line (`taskMetaLine`: elapsed against the estimate while it runs, `20s · 12:50` afterwards - the outcome is the dot's colour, and in words only in the open card's foot). An agent run carries the model and the tokens its calls spent at the right of the meta line (`agentUsage`: `agent.model` by its short name, `agent.input_tokens` plus `agent.output_tokens`), dropping under the status whole when the two do not fit; the full model id and the input / output split are the opener's `title`. Under both, on a row of its own, the card carries the way into the task, and at most one of them: an agent run carries **Show transcript** (`.bgtask-card-transcript`, `data-testid="bgtask-open-transcript-<id>"`), which opens the child session at `#/s/<child id>` the way a History pick does; a running preview server carries its address (`.bgtask-card-link`, `data-testid="bgtask-link-<id>"`, `target="_blank"`, `rel="noopener noreferrer"`), which opens the page in a new tab and wraps whole rather than truncating when it is long. The card does not have to be expanded for either, and, like Stop, both stand above the card's own click surface so they never expand it. Show transcript is plain text with a title saying why until the row carries `agent.session_id`, and a modifier click on the link opens the chat in a new tab; a server that has stopped carries no address, because the page it named is gone. Running cards stand at the top under no heading of their own - everything above the **Finished N** counter is running - and add Stop, a **bell** after the title (`.bgtask-notify`, `data-testid="bgtask-notify-<id>"`, `title` and accessible name *Wakes the agent when it ends*) when the task carries `notify_on_finish`, and, only when the model supplied `expected_seconds`, a progress bar. A finished card keeps the bell when the row carries `woke_agent` - its end started a turn - with *Woke the agent when it ended*: the woken turn shows nothing in the transcript, so the card is where the web UI says what woke the agent.
- **The card is one control and opens in place.** The opener button is stretched over the card's summary, so a click anywhere expands it and the summary tints under the pointer; Stop is a sibling above that surface and never toggles the card. The open card shows the command with a copy control (neither an agent run nor a preview server has a shell behind it, and nothing is shown there), the error unless it only repeats the exit code (`taskErrorText`), the output in a box with its own scroll, and once the task has finished a foot with the outcome and the exit code (`Failed · Exit code 2`; no exit code for an agent run or a preview server: the pool's code for them is synthetic). How long the task ran and the way into the task are the summary's and are not said again inside the card. Any number of cards are open at once, each reading its own output through the panel's `loadOutput` (again every 2.5 s while its task runs, once more when it ends); there is no detail pane. Which cards are open is the panel's state, not the address: the route is `#/s/<id>/tasks`, and a link that still names a task (`#/s/<id>/tasks/<task_id>`) opens that card through the panel's `focus` prop, after which the address drops the id. The pointer names its chat and is good for one use (`onFocusHonoured`): every session numbers its tasks from `bg_1` and the panel unmounts with the drawer, so a pointer the shell kept would open a card again on the next opening, in whichever chat is on screen.
- **Finished N** is a counter; expanding it shows the same cards, capped at 40 rendered with a note naming what stays on disk - a card that is open is shown wherever it stands, so a link to an early task of a long session does not open a card nobody can see - and an open card whose task has just ended opens the section with it. **Clear** deletes finished pool history for the session and hides finished inline automation cards in the current browser tab only; it does not delete their transcript calls.
- **Automation** (`run_evals_tool`) appears as a task card in the transcript and in this panel. The optional `description` supplies the title; without it the title is localized as **Automation task**. An open card shows JavaScript with syntax highlighting and a copy control, followed by output and the outcome when available, without a duplicate generic arguments table or result. The live line and transcript distinguish preparing from running. A synchronous call is derived from the loaded transcript of this chat and counted once here; it has no individual Stop or notification bell. Its timeout defaults to 60 seconds and is a timeout, not a duration estimate. With `background: true`, automation is a pool task with a normal `bg_` ID, estimate, notification and Stop controls as applicable; the transcript and pool representations count as one task.
- Ordering is purely by start time, newest first, among the live cards and inside the finished history alike.
- The **opener** is the **Tasks** button at the right edge of the sticky chat header (`chat-views-tasks`), not a nav rail entry. It is rendered from the first message as a square with the dot, shows `running / total` next to the dot once the chat has tasks (`1 / 3`) at every width, and is a toggle with `aria-pressed`. While a turn runs the live status line names the running tasks and opens the same panel. Both count through `countTasks` (`tasks/taskStatus.ts`), which leaves out system tasks, the runs the runtime starts on its own behalf (the goal verifier); a delegation to the [memory subagent](../features/memory.md) is an ordinary agent task and is counted. Nothing is rendered under the transcript.
- On `max-width: 1199px` the panel takes the screen, the cards take more padding, Stop grows to 30px and the output box to 46vh.
- A transcript `run_command` row that started a task reads like any other command row: the label says it is a background run (*running a command in the background*) and the duration slot carries the task's ticking clock instead of the call's meaningless `0ms`. The outcome is **not** on the row - status, estimate, exit code and error are read on the task's card in this panel. Expanding the row keeps the clock and adds no task controls: Stop is on the task's card. Driven by the same poll.
- An agent task is read without opening its card: the model, the tokens, the elapsed time and **Show transcript** are all on the folded card. Opening it adds only the child's live progress log, which ends with the `=== subagent report ===` block. A preview server reads the same way - its address is on the folded card - and opening it adds only the request log.

Automated checks:

- **external/ui/src/ui/tasks/taskStatus.test.ts** (timing, progress, overdue, poll cadence, start-time ordering, grouping, agent task helpers)
- **external/ui/src/ui/tasks/BackgroundTasksPanel.test.tsx** (one card shape for every task, the tag and the title, the card as one control with Stop apart, expanding in place with the command, copy, output and foot, several cards open at once, a card the shell points at, output re-read while a task runs, the finished counter, Clear, Show transcript on the folded card and said once, empty and error states)
- **external/ui/src/ui/tasks/api.test.ts** (paths, headers, offline degradation)
- **external/ui/src/ui/chat/ChatHeader.test.tsx** (the Files and Tasks buttons, task counts excluding system tasks, tooltips and `aria-pressed`), **external/ui/src/ui/changes/workingCopy.test.tsx** (one read of git's report per chat, read again on the server's word, a finished tool call and the page's focus) and **ChatScreen.test.tsx** (the toggle, the count on the plate only while git reports changes, nothing under the transcript)
- **external/ui/src/ui/tasks/backgroundTaskCss.test.ts** (panel docking, the tag, the stretched click surface with Stop above it, the hover tint, the bounded output box, the header control, the live line on a phone, reduced motion)
- **external/ui/src/ui/messages/ToolCallMessage.test.tsx** (the background row: its label, the task clock in the duration slot, and that no outcome leaks onto the row)

### Subagent definitions

**Settings > Subagents** is a hybrid tab like Skills (section kind `subagents` in `settingsSections.ts`, `SubagentsSection.tsx`): the schema-driven form of the `subagents` config section (`enable`, `dirs`, `project_trust`, `max_concurrent`, `max_depth`, `default_timeout_seconds`, `max_turns`; labels from `settings.schema.subagents.*`) is saved with the rest of the document, and below it a **Definitions** fieldset lists the catalog of `GET /coddy/subagents` for the workspace of the chat on screen (`chatWorkspacePath` from `App.tsx`: the session's folder, or the folder picked before the first message; without one the server answers for its default workspace). The tab does not print that path.

- Each row reuses the MCP list chrome: the name, a scope badge (`built in`, `global` for user definitions or `local` for project definitions), `hidden`, the description as plain text and the file.
- Under `project_trust: ask` a project definition carries the shield of the MCP tab (`subagent-trust-<name>`): amber while it is not approved, plain once it is. Clicking it approves the file for that workspace with `POST /coddy/subagents/{name}/trust`, naming the `digest` the row showed, so a file the checkout rewrote since is refused (409) and the error is shown above the list; clicking an approved one withdraws the receipt. The list is read again after either. A definition still awaiting a receipt also carries an amber `needs approval` badge whose tooltip names the shield and `coddy agents trust <name>`. Built-in and user definitions, and every definition under `allow` or `deny`, have no shield.
- **Declared bounds**, collapsed on every row (`subagentDeclaredFacts` in `settings/subagentCatalog.ts`): model, mode, permissions, allowed and denied tools and skills, timeout, max turns, runs detached and instructions size, with every undeclared bound shown as inherited. Long paths and tool lists wrap inside the panel (`.settings-subagents-section` rules) instead of widening it.

![Settings Subagents catalog](../assets/subagents/settings-subagents-catalog-dark-1280.png)

A background subagent that needs a permission after the turn that spawned it has ended asks in the chat of its parent session: the prompt waits at the end of the conversation in the same card an inline prompt uses, the subagent named in its head (`SubagentPermissionCards`, `chat/SubagentPermissionCard.tsx`). The chat reads it from `pending_permission` on the session's background task rows, re-reads those rows on the `subagent_permission` event of `GET /coddy/events` (the task poll is the fallback), and answers against the **child** session with `POST /coddy/sessions/{child}/permission`. A prompt answered elsewhere first - a console attached over `--remote`, a Telegram chat - leaves the chat on the next read. See `docs/features/subagents.md` (Detached runs). A prompt the child raised while the parent was still replying shows first as an inline card of that turn; when the turn ends before it is answered, the relay withdraws that copy and raises the prompt again at the end of the chat, so the inline card is retired with its stream and the card at the end is the one that answers.

Multiple requests keep the transcript's 10px spacing. A new request scrolls into view when you are following the end of the chat; reading older messages keeps your position. Routine task refreshes do not move the viewport.

![Two background permission cards with the standard transcript spacing](../assets/subagents/chat-permissions-spaced-dark-1280.png)

*Two background subagents of one turn asking for permission at the end of the parent chat, Dark theme, 1280px wide.*

![A background subagent asking for permission in its parent chat](../assets/subagents/chat-subagent-permission-dark-1280.png)

Automated checks:

- **external/ui/src/ui/settings/subagentCatalog.test.ts** (inherited and declared facts, formatting, scope badge keys)
- **external/ui/src/ui/settings/subagentsApi.test.ts** (workspace in the query, normalised catalog, server error messages, offline)
- **external/ui/src/ui/settings/SubagentsSection.test.tsx** (rows with scope, description and file, the shield of a project definition under ask approving the file with the digest shown and withdrawing the receipt, a refused approval, no shield under allow or deny nor on a built-in or user definition, the needs-approval badge, declared bounds behind a disclosure, failed load, Russian copy)
- **external/ui/src/ui/settings/subagentsCatalogCss.test.ts** (the catalog cannot outgrow the panel, facts label column, amber badge)
- **external/ui/src/ui/settings/SettingsSection.test.tsx** (the subagents kind keeps its form and asks about the session workspace)
- **external/ui/src/ui/chat/SubagentPermissionCard.test.tsx** (answered against the child session, only waiting tasks and oldest first, nothing while none waits, title prefix, Russian copy)
- **external/ui/src/ui/chat/ChatScreen.test.tsx** (the prompt waits at the end of the parent chat and answering re-reads the tasks)
- **external/ui/src/ui/chat/serverEvents.test.ts** (a `subagent_permission` frame names the chat it belongs to)
- **external/ui/src/ui/chat/relayedPermissionPrompts.test.ts** (the unresolved prompts a finished turn relayed for its subagents are retired with its stream; the parent's own prompts stay)

### Hooks

**Settings > Hooks** is a schema-driven object tab (`settings-tab-hooks`): the `hooks` config section (`enable`, `files`, `project_trust`, `default_timeout_seconds`, `stop_loop_limit`, `max_output_chars`) with localized labels and blurbs (`settings.section.hooks.*`, `settings.schema.hooks.*`) and the defaults of `SchemaExampleConfigJSON` as placeholders. Definitions themselves live in JSON files (`docs/features/hooks.md`); the tab edits where they are read from and how project files are trusted.

![Settings Hooks tab](../assets/screenshot-fullhd-settings-hooks.png)

A held project hooks file surfaces in the transcript as a **notice-level system row**: `GET /coddy/sessions/{id}/messages` carries it in `uiLog` with `level: "notice"`, the SPA renders it with the same `SystemNoticeMessage` as an error row (`system_notice` transcript item, `level: "notice"`) in a calmer blue palette, `role="status"` instead of `role="alert"`, the copy control, and **no retry control** even when the row is the last item. Rows with any other level stay invisible rather than mis-rendered.

![Held hooks file notice](../assets/screenshot-hooks-notice-dark.png)

- **external/ui/src/ui/messages/SystemNoticeMessage.test.tsx** (notice row: status role, notice class, no retry)
- **external/ui/src/ui/settings/settingsSections.test.ts** (translated label and blurb for the `hooks` config tab)

## Views of a chat

A chat has four views beside the conversation: **Files**, **Terminal**, **Tasks** and **Edits**. On tablets, desktops and in Telegram, the chat header has Terminal and Tasks buttons. At any width, select the folder above the composer to open Files. If there is no folder button, as in archived and child chats, use **Files** in the header. The Tasks button shows the running and total counts when tasks exist. Git's count on the [plate over the composer](#the-plate-over-the-composer) opens Edits.

In the compact phone layout outside Telegram, the title row shows a task count only when there are tasks. If the count is absent or the title is hidden, choose **More → Background tasks**. In an existing chat, **More → Terminal** stays visible even when the title is hidden. If the selected node lacks a shell, the menu explains why the terminal is unavailable. If the selected agent has no `git` executable, it uses its built-in Git backend for the graph, worktrees and Edits.

![A running chat with Terminal and Tasks in the header and the workspace plate over the composer](../assets/views-toolbar-dark-1280.png)

*Terminal and Tasks in the chat header, with the folder and git count on the plate over the composer.*

![Terminal and background tasks in the More menu on a phone](../assets/web-ui/phone-more-tasks-dark-390.png)

*On a phone, **More** offers Terminal and, when the title has no task count or is hidden, Background tasks.*

`Ctrl+Shift+F`
(`Cmd+Shift+F` on a Mac) opens and closes the Files window from anywhere in a chat,
the composer included.

## Terminal window

On a phone outside Telegram, choose **More → Terminal** in an existing chat. On tablets, desktops and in Telegram, use **Open the terminal** in the chat header. Both open a shell in a window of its own, over
the conversation. It is not a view of the dock: opening the files or the background
tasks does not close it, Escape does not take it away, and nothing dims the chat
behind it, so a command can be watched while the conversation goes on.

On a desktop it is a **small window you move and resize**. Drag its head to move it,
any of its eight edges and corners to resize it, and use **Maximize** in the head (or
a double click on the head) to send it to the edges of the browser window and back.
Where it stood and whether it was maximized are remembered in this browser, and a
window remembered from a larger screen opens inside a smaller one instead of off it.
On a tablet or a phone it is **the whole screen**: there is no room for a window to be
dragged around, so the head carries no Maximize.

The shell starts in that chat's workspace and belongs to the chat: closing the window
and opening it again keeps `cd`, environment changes and the output already printed.
Enter runs a command from the prompt, with no separate Run button; a command is one
line. Up and Down walk the last 100 commands of this chat, kept in this browser across
closing and reopening the window, and the shell's own history is on as well, so
`history` lists what was typed here. **Restart** stops that shell and starts a clean
one.

It works the same on Linux, macOS and Windows, where the shell is PowerShell or
`cmd.exe` and its output is read in the console code page, so text that is not ASCII
arrives as text rather than as mojibake. PowerShell prints its own prompt before each
command it reads, so there the transcript is the shell's rather than Coddy's. What it is **not** is a terminal device: a
program that draws a screen (an editor, `top`) has nothing to draw on, and what a
command prints is shown as text with its colour codes stripped. The last 512 KiB of
output is kept.

A shell that ends stays on screen with the reason it stopped, and the next command you
run starts a fresh one. The server stops every shell when its HTTP surface shuts down,
and a sweep of its own stops one that nobody has read or written for 30 minutes, so a
chat whose terminal was opened once does not keep a process for the life of the server.

## Canvas

To open the current board in **Files**, send `/canvas` on its own in an existing parent chat. If you add words or attachments, the agent receives a regular message.

A `.canvas` file of the workspace opens in the Files window as a board, in its own
tab: live frames, each a page of the workspace running in a sandbox, the file's cards,
groups and edges, and a compact **Message Coddy** control that opens the chat composer
over the board. For a non-empty draft without marked elements, the button reads **Continue writing**.
Permission and question cards appear above the button when the composer
is minimized and above the composer when it is open. The Files window opens on it by itself when the agent
puts a page on a canvas (never on a phone), from the canvas_show card of the transcript
and from **Open on canvas** in the window's **More** menu for an HTML file; its address
is the window's, `#/s/<id>/files?path=<file>.canvas`. The board's top left switches
**Interact** and **Comment**, plus **Draw** when the board is editable; its top right holds the zoom controls, the same as the
picture viewer's and the swarm map's (minus, the level, plus; the wheel zooms at the
pointer), and **Preview** in **More** shows the file's JSON instead. While a board
shows, the window is opaque and the chat it covers drops its glass: a blur over or
under a moving board is drawn again on every frame. The guide is
[Canvas](../features/canvas.md).

![A .canvas file in the Files window in the light theme: two frames of one page, the board controls](../assets/canvas/canvas-board-light-1280.png)

*A .canvas file in the Files window, in the light theme.*

## Workspace files

The **Files** window shows the session's workspace over the chat, the way the
documentation reader does: the tree on the left, the files opened from it as tabs on
the right. Click the folder above the composer or, if there is none, **Files** in the chat header.
You can also press `Ctrl+Shift+F` or click a workspace mention in a sent message, a file tool's path, the card of a shared file or a path an answer names. Its address keeps the file and an
optional line, `#/s/<id>/files?path=notes/readme.md&line=15`, so a reload opens it
there. Escape or the close button returns to the chat and gives the focus back to
what opened the window; whatever the dock showed stays under it, on a phone or a
tablet too, and a click beside the window closes it the same way. Reopened, the window
shows the files it had open, each at its line, and the address names the one on show. Once a chat starts, click the main folder above the composer to open its Files tree at any width, even outside a Git repository and regardless of remembered tabs. Opening a file or canvas directly shows that file.

A path an answer names opens the same way. Written as inline code (`internal/foo.go:12`), as the target of a link or in the prose (internal/foo.go), it becomes a link once the server says it is a file of the chat's workspace (**`POST /coddy/sessions/{id}/workspace/stat`**). The link opens the file in a tab, on the line when the path names one (`:12`, `#L12`), and its address is the window's own, so a middle click opens the file in a new browser tab. A path in prose needs a folder and an extension, since prose is full of words with a slash; inline code may be a name alone (`README.md`, `Makefile`). A folder, a path outside the workspace, a name the workspace does not have and every path of an answer still arriving keep their original form. Inline code stays ordinary text. Select inline-code text and use the browser's normal copy command to copy it. Paths are asked about only in a chat; the documentation and a canvas card show them as text.

Inline code in an answer is ordinary text inside the sentence, not a separate copy control. A screen reader encounters it in the sentence, and copying uses normal text selection. A fenced code block has a separate copy button.

![An answer whose paths are links to the Files window: a path in inline code with a line, a path in the prose and a link](../assets/web-ui/answer-file-links-dark-1280.png)

*Paths in an answer: inline code, prose and a link open in a tab of the Files window; code that is not a file keeps its look*

![The Files window: the workspace tree beside two open files, README.md on show as its source with numbered lines](../assets/workspace-files-window-dark-1280.png)

*The Files window over a chat: folders first in the tree, the open files as tabs*

Additional captures: [Light theme, 1280 px](../assets/workspace-files-window-light-1280.png)
and [phone, 390 px](../assets/workspace-files-window-dark-390.png).

The tree lists folders first, then files, and loads each folder as it opens. The
filter above it searches the **whole workspace by name**, folders nobody opened
included, with the same index as the composer's `@` picker; Escape clears it. The
window's **⋮** menu shows hidden files (dotfiles, `node_modules`, `vendor`), wraps
long lines, switches an SVG or an HTML file between what it draws and its source
(**Preview**), and for the file on show reloads it, copies its path or downloads it.
Showing hidden files does not restrict access: an explicit workspace path may still
open a hidden file. Symlinks and special files are listed with ↗ but are not opened.
The tree switch at the left of the head folds the tree away, and the arrows at the
right expand the window over the whole screen. The open files stay open for the life
of the page, so closing and reopening the window finds them where they were. Tabs that
do not fit scroll sideways with the wheel or a swipe, and the tab on show is brought
into view.

An open file is its content and nothing over it: the tab names it, so the window shows
no second name, no size or time and no switch of views over the file. The read preview shows
numbered line windows, a line's number level with its text; a line an address or a
link names is scrolled to, not marked. A long file
scrolls through without the old 512 KiB file limit: the next lines are read as you near
the end of those on screen, so there are no pages to click. Markdown is text like any other: its source, line by line, so a
picture or HTML in it is a line to read and nothing is loaded or run. Raster images
have fit and actual size controls; images above 20 MiB remain downloadable.

While a file loads, static placeholder rows fill its content area without moving the tabs or tree. Editable source text opens directly in the editor. Syntax highlighting updates as you type. Large files use an unwrapped editor that draws gutter marks only for visible lines. The gutter and line band mark differences from the text loaded when you opened the editor. Reverting a line removes its mark. Autosave waits about 800 ms after you stop typing and saves one revision at a time. Use `Ctrl+Z` or `Cmd+Z` to undo, or **Read only** in the `⋯` menu to return to the preview. Drafts survive switching files within the page but are not stored across page reloads.

If the file changes elsewhere, the editor keeps your draft and offers to reload the latest version. Reloading replaces the draft. The editor preserves the charset, BOM and uniform LF, CRLF or CR line endings. Mixed line endings, unsupported encodings and binary content are not editable. The limit is 4 MiB both on disk and in decoded UTF-8, and 50,000 logical lines. Switch from an HTML or SVG rendering to source to edit it. Canvas and board views are not text editors.

Use **New file** or **New folder** in the `⋯` menu to create an entry in the selected folder, or at the workspace root if no folder is selected. Select an entry in the tree before using **Rename** or **Delete** in the `⋯` menu. Rename keeps the entry in the same folder and never replaces an existing entry. Delete requires confirmation. You can rename or delete editable text files and can delete folders only when they are empty.

![A text file being edited in the Files window, with changed lines marked in the gutter and line band](../assets/web-ui/files-text-editing-dark-1280.png)

*Editing source text in the Files window, with changed-line marks*

![The Files window on a phone while editing text, with changed lines marked in the gutter and line band](../assets/web-ui/files-text-editing-dark-390.png)

*Editing source text on a phone with changed-line marks*

A right click on a picture opens a menu with **Copy
image** and **Save image**, here and everywhere else the web UI shows a picture: an
attachment or a tool's picture in the chat, a diagram, the documentation and the
full-screen viewer. **Copy image** puts the picture on the clipboard as a PNG, an SVG
drawn at its own size; it is offered only where the browser lets a page write a
picture there, which a page served over plain HTTP from another host does not.
**Save image** downloads the picture, a file of the workspace under its own name.
Escape closes the menu and leaves the viewer under it open. A picture from another
site keeps the browser's own menu.

![The Files window with the menu a right click opens on a picture: Copy image and Save image](../assets/workspace-files-window-image-menu-dark-1280.png)

*The menu of a picture in the Files window*

Source is coloured with the grammars of the chat's code blocks, in the active theme's
colours, so a language the chat colours (Dart, Elixir, Haskell, Scala, PowerShell, a `Dockerfile`, a `Jenkinsfile`,
`CMakeLists.txt` and the rest) is coloured in the window too; the grammar is chosen by
the file's extension or name, never guessed. The lines on screen are coloured as one
text, so a block comment or a string that spans lines keeps its colour on every line.
A line longer than 4096 characters, a minified bundle for example, stays plain, and
past 200,000 characters on screen the text is shown without colour.

![The Files window showing an SVG drawing of the workspace as a picture](../assets/workspace-files-window-svg-dark-1280.png)

*An SVG opens as a picture; **Preview** in the ⋮ menu switches it to its source*

An **SVG** opens as a picture and an **HTML** file as its source; **Preview** in the
⋮ menu switches the kind to its other view, and the browser remembers the choice for
every file of that kind. The picture of an SVG is an image of its bytes, so a script
in it never runs and nothing it links to is loaded. An HTML page is drawn in a
sandboxed frame that runs no script, submits no form, opens no window and loads
nothing from the network: its inline styles and embedded `data:` pictures show, while
its scripts, stylesheet links and relative pictures do not, and a link out of the page
does nothing. The page draws on a white canvas whatever the theme, as a browser tab
would show it. A page longer than 2,000,000 characters is not drawn; its source still
is.

![The Files window drawing an HTML report of the workspace in a sandboxed frame](../assets/workspace-files-window-html-preview-dark-1280.png)

*An HTML page with **Preview** on: its own styles apply, its scripts never run*

Audio and video use native controls and byte ranges, including on an authenticated
remote server and through a swarm relay, which carries the file's temporary signed
address to the node without vouching for it ([Swarm](../operate/swarm.md)). The
address expires after one hour; **Reload** renews it.

A **PDF** opens in the browser's own viewer, the one it uses for a PDF opened from a
link (Chrome, Edge, Firefox and Safari on a computer have one). Its bytes come through
the same authenticated reader as a picture, up to 50 MiB, so a remote server and a
swarm relay work too. A browser without a viewer of its own, Chrome on Android for
one, offers the PDF as a download, as does a PDF the window could not read. Other
binary formats can be downloaded safely.

![The Files window showing a one-page PDF in the browser's own viewer](../assets/workspace-files-window-pdf-dark-1280.png)

*A PDF in the browser's own viewer*

Returning to the page or finishing a tool call checks the open file and the open folders again. A file that
did not change is not read again, so the text stays where it is and a sound or a
film keeps playing; a changed file shows *This file changed. The preview has been refreshed.* and starts over at its top
instead of combining lines from different versions. Folders keep the rows **Load
more files** added, and a folder that is gone folds away. The filter offers files of
the workspace only, never paths above it or elsewhere on the disk. Selected remote environments apply to file previews and session image thumbnails. On a phone the window shows the tree or the file, one at a
time: a file picked in the tree takes its place, and the tree switch brings the tree
back.

## Edits of a chat

The edits of a chat are what git reports for its folder: every tracked file that
differs from `HEAD`, staged or not, and every new file git does not ignore. Nothing is
recorded per turn, so a file written by the `edit` tool, by a shell command or by an
editor beside Coddy reads the same, and a folder that is not in a git repository has
no edits to show. Without the `git` binary on PATH the server answers through its
built-in implementation (go-git); that one detects no renames, so a staged rename
reads as a deletion plus an addition.

- Data comes from `GET /coddy/sessions/{id}/changes`. One copy per chat
  (`changes/workingCopy.ts`) serves every view that shows it: git's count on the
  plate over the composer and the edits window. It is read when
  the chat opens, after every turn of any chat (`event: turn_ended` on
  `GET /coddy/events`, whichever surface ran the turn: chats share folders, so another
  chat's turn moves this one's too), after a discard (`event: session_changes`),
  shortly after a burst of finished tool calls, and when the page gets the focus back,
  since the folder may have been edited elsewhere. A failed read keeps the last answer
  on screen, since a restarting server must not look like a clean folder, and the
  edits window says why the read failed when it has nothing to show yet.
- New files are read up to 500 of them and 2 MB each; the edits window says how many
  it left out. A repository nested in the folder is one entry, the way
  git lists it: nothing in it is read or discarded. Files git ignores never appear.
- When the session runs in a subfolder of a repository, only that subfolder is
  reported, by paths relative to it.

### The plate over the composer

![A running chat in a linked worktree: the plate joined to the top of the composer names the repository, the worktree's branch, and git's count framed at its right edge](../assets/workspace-bar-worktree-dark-1280.png)

*The plate over the composer of a chat that runs in a linked worktree*

Before the first message the plate offers the folder, the branch and the worktree as a
choice ([Per-session workspace](#per-session-workspace-folder--branch--worktree)); there
is no git count before a session. Once a chat runs, where it works is a fact rather than
a choice, and the plate names it (`WorkspaceBar.tsx`). The plate looks like a queued message and is joined to the top edge of the composer card,
the card's top border being the seam between them. On the left it names the
repository (the main checkout's name in a linked worktree, with the full path in the
tooltip) and the branch; at the right edge, while the folder has uncommitted changes,
git's `+A −D` for it. The count sits in a light frame so it reads as a button; on hover
the frame and the ground brighten, and it opens the edits window. A chat that runs in a
linked worktree shows the same branch icon, and the tooltip names the worktree's
folder. There is no worktree-exit button or leave dialog at any width. Return with
`/worktree exit --keep`, `/worktree exit --remove` or `/worktree exit --remove --force`,
or ask the agent to use `worktree_exit` ([Git worktrees](../features/worktrees.md)).
The plate reads where the chat works again as soon as the agent's `worktree_open` or
`worktree_exit` has finished, while the turn still runs, and after every turn of the chat, so it
follows those tools and the `/worktree` command without a reload. The count's right edge is the
improve-prompt wand's under it, and on a phone or a touch screen the count keeps its slim
look with an invisible 40px hit area laid over it.

In a project chat, the button with the project name has no folder count. It opens
the current saved settings for that project. To change an additional folder's
permissions, open its **Advanced settings**. **Save project** saves those and
other shared settings without changing the chat's project. The editor checks the
project ID and saved revision, so a chat cannot save to a replaced or deleted
project. Each chat in the project picks up the changes on its next request.

### The edits window

The edits have one view: a window over the chat (`EditsView.tsx`) holding every diff
of the folder's uncommitted changes in one scrollable document. It is framed and
headed the way the [Files window](#workspace-files) is, in the same place and at
the same distance from the edges of the browser window: on the left of its head the
tree switch and the title **Edits** over the folder's name and git's `+A −D`, on the
right the **⋮** menu, the expand button and the close button. The menu holds **Side by
side** (the split view, not offered on a phone or a tablet, where every diff reads
inline), **Collapse all diffs** / **Expand all diffs** and **Discard all**. Git's count on the plate
over the composer opens the window; Escape, the close button or a click beside it puts
it away. Its address is `#/s/<id>/changes`, so a reload opens it again. There is no dock
face for the edits: the dock beside the chat holds the background tasks, and stays as
it was under the window.

On the left the tree lists the changed files and only them, git's uncommitted changes
in the folders they sit in, each with git's letter at the end of its row (**A** added,
**M** modified, **D** deleted). The diffs follow in the same order. Its filter narrows the list by path; a
file picked there scrolls the diffs to it, highlights its card with an accent frame and stays put while the diffs above it are
still loading. Selecting a Viewed file unfolds its body without clearing the Viewed mark. As you scroll, the tree marks the file at the top, scrolling itself
to keep that row in view when the list is long. On a
phone the window opens on the diffs and the tree switch brings the list over them.

A file section has a sticky header: the chevron and name, which fold the diff, then copy-path and **Expand all lines** beside the name. The source/rich switch for Markdown stands to the right of the counts or sizes. Images and other binary files have no source/rich switch.
Git's `+a −b`, **Viewed** and a three-dot file-actions menu close the row. Checking **Viewed** folds the file and remembers its
content digest in this browser; when the file changes, the digest changes and the mark is withdrawn,
even if the line counts stayed the same. Unchecking it expands the file again, and reopening the window restores the collapsed state. The window header shows `viewed / total` with a circular progress indicator. On a phone only the compact counts are visible; the full summary remains in the accessible name and tooltip. It turns green when every listed file is viewed, and a changed digest immediately removes that file from the count. The line numbers stand in
cells as wide as the file's longest number, so the code of every row, a removed or an added one
included, starts at one edge; inside a change the removed lines come first, then the added ones,
the way git writes them. Between hunks and at the file ends, arrows reveal 10 more lines up, down,
or in both directions; **Expand all lines** reveals the whole file with its diff and becomes **Collapse all lines**. Collapsing restores the original hunks and discards context revealed through either control without folding the file card. A patch the server
truncated offers no context controls. When expansion makes two hunks contiguous, their separator disappears. In a folder with nothing to show it says
so: clean, or not in a git repository.

A large diff is not rendered automatically. A diff is large when its patch has more than 1000 lines, the file has more than 1000 additions and deletions combined, or the patch exceeds 128 * 1024 characters. The note offers **Show diff**. This protection also applies to the Markdown rich diff; switching between rich and source cannot bypass it. A different version that is also large stays hidden until you ask for it too, while a small revision renders on its own again. Individual lines that are too long are not syntax-highlighted even when you show the diff, and neither is a fenced code block holding one in the rich diff, because minified lines can stall the grammar.

![A large diff hidden behind an explicit Show diff button](../assets/session-changes-large-diff-hidden-dark-1280.png)

*A large diff stays out of the DOM until the reader asks for it*

![The large diff note on a phone](../assets/session-changes-large-diff-hidden-dark-390.png)

*The large diff note wraps on a phone*

For any binary file, compact byte sizes with the exact count in the tooltip replace the line counts:
green for an addition, red for a deletion, and old red beside new green for a modification.
Each side renders by its own type, so an image replaced by text shows the old image beside the new
text. Rich preview shows the image itself. A modified
image has a red-framed **Before** beside a green-framed **After**; an added or deleted image shows
only the version that exists. Its coloured version label and loaded width and height stand outside the image frame as `W … · H …`. Images scale down to 320px high without changing their proportions. Markdown rich preview renders only the new version through the
ordinary Markdown component. On a phone the header wraps and before/after panels stack in one column.

![The file controls for reviewing a source diff](../assets/session-changes-review-controls-dark-1280.png)

*Source and rich diff, context expansion and Viewed in a file header*

![The same file controls on a phone](../assets/session-changes-review-controls-dark-390.png)

*The file header wraps on a phone*

![The before and after versions of a modified image](../assets/session-changes-image-rich-dark-1280.png)

*Rich image diff with exact byte sizes and framed before and after versions*

![The image versions stacked on a phone](../assets/session-changes-image-rich-dark-390.png)

*Before and after images use one column on a phone*

![The edits window: the changed files in the tree on the left, one section per changed file on the right](../assets/session-changes-review-window-dark-1280.png)

*The edits window over the folder's uncommitted changes: the tree of the changed files beside every diff in one scrollable document*

**Discard changes** and **Delete file** live in the file's three-dot menu, immediately right of
**Viewed**, and each asks first in the shared confirmation dialog. The menu is portaled, so it also works while the file is folded. Discard puts that file back at
`HEAD`; delete removes it from the working folder, leaving a tracked file reported as deleted.
**Discard all** in the window menu discards every change. The discard confirmation says whether the file
goes back to its last committed content or, new since that commit, is deleted; Escape
there answers the question and leaves the window open. Then the page posts
`.../changes/revert` with `{"paths":[...]}` or `{"all":true}`: a tracked file gets its
content and index entry from `HEAD` back, a file `HEAD` does not hold is deleted along
with any folder it leaves empty, and files git ignores are never touched. A turn running in
that folder, in this chat or in another one working there, refuses the discard
(**409**); so does a file git no longer reports - committed or put
back meanwhile - and then nothing of the request is applied. Delete posts `.../changes/delete`
with `{"paths":[...]}` under the same change-set and running-turn guards. A commit is not offered.

Code is coloured by `lowlight` (highlight.js behind a tree API, the same engine
`rehype-highlight` gives the markdown renderer), so the `hljs-*` styles already
in the stylesheet apply and the viewer never injects markup. The grammar comes
from the file extension via `diffLanguage.ts`; an unknown extension renders as
plain text rather than being guessed at.

The detail route reads only the file it was asked for (`gitws.WorktreeChangeFor`):
the viewer loads one patch at a time, and resolving the whole set per request meant a
git subprocess per changed file on every one of them. A new file is only read once
git has named it, so the route cannot be pointed at an arbitrary file. When git's
report moves, the window reads again only the files whose state moved.

Automated checks:

- **external/ui/src/ui/changes/workingCopy.test.tsx** (one read for every view of a chat, the reads on the server's word, a tool call and the page's focus, a failed read, a folder in no repository, another environment)
- **external/ui/src/ui/chat/WorkspaceBar.test.tsx** (the repository, the branch and the worktree in its tooltip, the count and its language)
- **external/ui/src/ui/changes/sessionChangesText.test.ts** (path splitting) and **plurals.test.ts** (file counts by locale)
- **external/ui/src/ui/changes/largeDiff.test.ts** and **DiffFileSection.test.tsx** (size thresholds, explicit rendering, changed patches and the Markdown rich-mode guard)
- **external/ui/src/ui/changes/diffRows.test.ts** (unified and split row building, uneven runs, hunk gaps)
- **external/ui/src/ui/changes/contextExpansion.test.ts** (10-line expansion in every direction, overlap, file ends and expand all) and **viewedFiles.test.ts** (Viewed keyed by content digest)
- **external/ui/src/ui/changes/richDiff.test.ts** (rich formats, authenticated image addresses and byte sizes)
- **external/ui/src/ui/changes/fileTree.test.ts** (directory grouping and single-child chain collapsing)
- **external/ui/src/ui/changes/EditsView.test.tsx** (the frame and head of the Files window, the menu: side by side, collapse all, discard all; the tree of the changed files only, its filter, a pick scrolled to and marked; copy path, the skipped banner, the no-git notice, colouring on and off, a re-read only of the files that moved, discarding a file and everything after a question)
- **external/ui/src/ui/changes/diffLanguage.test.ts** + **highlightLine.test.ts** (grammar choice, that colouring reproduces the line exactly, and long lines remain plain)
- **internal/linediff** (unified diff and line stats; Myers' O(ND) algorithm in linear space, so a scattered edit in a large file stays a scattered edit - the old LCS table had to be abandoned above a size cap and reported such a file as a whole rewrite. The search is bounded by `snakeBudget`, which only a pair that is both enormous and almost entirely different can exhaust; that pair falls back to a wholesale replacement)
- **internal/gitws** (`changes_test.go`, `backend_test.go`: every scenario with the git binary and again with it hidden from PATH - working-copy statuses, untracked files and the read caps, .gitignore, whitespace-preserving blob reads, a nested repository, discarding a file, a subfolder or everything, and paths outside the change set refused before anything is touched; renames with the binary only)
- **features/session_changes.feature** (end to end over a repository: a turn edits a file and git reports it, an edit made outside the agent too, the viewer reads the diff, one file and then everything is discarded)

### Subagent transcripts

A child transcript opens from the Tasks panel or by URL and stays out of History. Attach files in the child composer and send them with text or on their own. The request uses `POST /coddy/sessions/{childID}/subagent-message`. Attach up to four nonempty files, 4 MiB each and 8 MiB total. Safe names such as `отчёт.pdf` and `report (final).pdf` are kept. Raster images require a multimodal child model. SVG is sent as a document and does not require vision. A live child in this server receives steering in its own run, at any nesting depth. For Cursor CLI and ACP, the message waits for the current provider prompt to finish and goes into the next prompt of the same run, without interrupting the provider. A finished native child can resume in the same transcript only through its original, promptable parent. `subagent.directMessage` in the messages response tells the UI whether to offer a composer. Scheduler and system runs, and live runs owned by another process, stay read-only. Once their runs end, nested children and children using ACP or Cursor CLI have read-only transcripts. A stopped run or one that reaches its step limit can discard unread steering. Generic `POST /v1/responses`, ACP `session/prompt`, console prompts, run-plan requests and background wakes remain refused for children. The header pill shows only the agent name, for example **general**, without an icon or a Subagent prefix. The short task label, such as **Check Linux builds**, appears to its right. An eligible child uses the shared composer layout; unsupported controls remain visible but disabled. Above the message box, the back-to-parent control is on the left and expand on the right. Ineligible children retain a read-only notice. When the child's effective model is a configured backend model, both the child composer and the read-only notice offer the context ring. The ring measures the child session's own breakdown against its own model's window: `contextWindow` from that session's stats when the stats identify this model, otherwise the model's `maxContextTokens`. Click, Enter or Space opens the same breakdown popover with the cumulative token rows; **Compact now** stays unavailable, and opening the ring only refreshes stats. If the model is not a configured backend, the notice keeps the model line and navigation link without a ring. See [Subagents](../features/subagents.md#child-sessions).

![Child session context breakdown](../assets/subagent-context-open-dark-1280.png)

*Context breakdown in a child session.*

Automated checks:

- **external/ui/src/ui/chat/subagentTranscript.test.ts** (marker parsing, bare `readOnly`)
- **external/ui/src/ui/chat/SubagentReadOnlyNotice.test.tsx** (copy with and without a name, parent link href, same-tab open vs modifier click, child context ring and popover)
- **external/ui/src/ui/chat/ChatScreen.test.tsx** (eligible children get the message box; other children retain the notice)
- **external/ui/src/ui/chat/subagentReadOnlyCss.test.ts** (notice and link use theme tokens)
- **external/ui/src/ui/chat/PlanDocumentSection.test.tsx** (a card without action handlers has no footer, a read-only editor and no autosave)
- **external/ui/src/ui/messages/MessageList.test.tsx** (plan card on a read-only transcript renders without Run plan and Discard)
- **external/ui/src/ui/i18n/messagesParity.test.ts** (new keys exist in every dictionary)
- **external/ui/src/ui/settings/settingsSections.test.ts** (translated label and blurb for the `subagents` config tab, which is a hybrid tab keeping its schema key)

## Live token usage

- UI must show token counters while the agent is working.
- Counters update when SSE event `token_usage` arrives.
- Update granularity is per completed backend model call, not per generated token.
- UI restores token counters after restart via `GET /coddy/sessions/{id}/stats`.

## Provider account usage

![The usage popover under the context counter](../assets/ui-usage/usage-popover-dark-1280.png)

*The usage popover under the context counter*

![The usage panel switch on the provider row](../assets/ui-usage/settings-usage-panel-dark-1280.png)

*The usage panel switch on the provider row*

![A window exhausted: the composer reports the reset time](../assets/ui-usage/usage-blocked-dark-1280.png)

*A window exhausted: the composer reports the reset time*

![A Codex subscription in the usage section](../assets/subscription-usage/codex-usage-dark-1280.png)

*A Codex subscription in the usage section: duration-labelled windows and a feature-scoped entry*

![A Devin subscription in the usage section](../assets/subscription-usage/devin-usage-dark-1280.png)

*A Devin subscription in the usage section: daily and weekly quota meters*

![The Codex usage section on a phone](../assets/subscription-usage/codex-usage-dark-390.png)

*The Codex usage section as a bottom sheet on a phone*

![The Devin usage section on a phone](../assets/subscription-usage/devin-usage-dark-390.png)

*The Devin usage section as a bottom sheet on a phone*

- When the selected model's provider reports account usage, the **context popover** (the context ring next to Send)
  ends with a **usage section**, the way Claude Desktop lists its plan
  limits under the context window: the provider and plan (with the row
  next to the brand, **`Codex · codex-work · Plus`**, unless the row is
  named after its type, so several profiles of one type are told apart),
  one meter per
  metered window with its reset time in the browser's clock, the label in
  the UI language and the percent used, the wallet in rubles, and a note
  when something changed: a hit limit with its reset (or the cause of a
  block no clock lifts), a model on the provider's unlimited option, a
  rejected login, a stale read, a turn waiting for the reset. The windows
  shown are the ones the source reports: NeuralDeep's session/week/day,
  Codex's duration-labelled windows (`5h`, `week`, and feature-scoped
  entries such as `Fast model · week`), Devin's `day`/`week` quota meters
  or its `ACU` meter, and the five-hour, weekly and monthly limits of OpenCode Go. A source with no quota to report shows the plan with
  a `quota unavailable` note, never an invented meter. Only NeuralDeep
  hides a day meter at zero and reports a wallet. At 80 % the
  meter turns amber and a **banner** above the composer says `You've used
  85% of your NeuralDeep 3h limit · resets 20:59`, dismissable per provider
  row, window and period; on a block the banner turns to the error tone: a
  timed block reads `Usage limit reached · Resets 20:59`, an empty wallet,
  a blocked key or account and a rate limit name their cause; while the
  agent waits for the reset it reads `Usage limit reached · Auto-resuming
  at 20:59`. The banner is opaque in every theme, so the chat scrolling
  under the composer never reads through it, and when it appears over a
  chat that was at its newest message the chat moves up to keep that
  message in view.
- The row's **Usage limits panel** switch in Settings → LLM providers
  (`providers[].usage_limits_panel`, on by default) hides the section and
  the banner and stops the reads behind them: the route then answers
  `unsupported` with `disabled: true`, and the hook drops the snapshot it
  showed for that row.
- Data comes from **`GET /coddy/providers/{name}/usage`** (session open,
  model change, after each finished turn of the viewed session, one read
  after a window's reset, one cache read when the server deferred a refresh)
  and from **`event: provider_usage`** on **`GET /coddy/events`** between
  turns. Nothing polls otherwise; snapshots order by the server's read time,
  so a slow answer never brings older numbers back. Visual contract:
  **`DESIGN.md`** (**Context popover usage section and usage banner**); design record
  **`docs/plans/neuraldeep-usage.md`**.

## Markdown rendering

- Generic tool outputs stay raw monospace text; supported document and structured cards render Markdown or fields within **`ToolCallMessage`**.
- **User** messages are plain text with preserved line breaks (**`UserMessage`**).
- **Assistant** messages may contain Markdown.
- UI renders Markdown with fenced code blocks and syntax highlighting.
- The extended language registry covers the [63-language NeuralDeep audit](../contributing/syntax-highlighting-audit.md), including Pascal/Delphi, GML, assembly, PowerShell, GDScript, HLSL, WGSL, COBOL, and VBA. See the audit for exact labels and limitations: PL/SQL/OpenCL/CUDA receive base-language coloring, while UnrealScript/TADS/URQ remain plain text. Captured responses are tested offline without credentials.
- `vue` fences highlight component markup and ordinary `<script>` / `<style>` contents as JavaScript / CSS. Vue interpolations and `lang="ts"`, SCSS, or other preprocessors do not have dedicated Vue-aware parsing.
- `postcss` fences use the CSS highlighter, including selectors, properties, numbers, and comments. Plugin-specific PostCSS syntax may remain uncolored.
- Label fences with the language (for example `js`, `css`, `html`, `json`, `ts`, `python`, or `go`) to enable highlighting. Unlabelled or unsupported languages stay plain text. Highlighting also works while an answer is streaming.
- Code colors follow all eight appearance themes immediately when switching themes. Each theme defines the shared `--syntax-*` palette in its file under `external/ui/src/styles/themes/`; no separate syntax-theme setting is needed.
- Each code block has a copy button that copies only that block content.
- **Wide tables.** If a Markdown table scrolls horizontally, click the arrow icon beside the header to see more columns without widening the surrounding text. Hover over the icon or focus it with the keyboard to see **Expand table** or **Collapse table**. The button appears when the chat has at least 48px to spare on each side of the reading column after a 16px inset. **Collapse table** restores the original width. If you narrow the window or open a panel that takes up that space, the table collapses and the button disappears. In an expanded table, long text wraps within each cell. If the columns still don't fit, you can scroll horizontally inside the table.

![Expanded Markdown table with the Collapse table tooltip beside the header](../assets/web-ui/table-expand-dark-1280.png)
*A table wider than the transcript column, expanded into the free room beside it.*
- Mermaid and SVG fences are drawn as pictures and LaTeX as formulas: see [Diagrams and formulas](#diagrams-and-formulas).
- A picture or a video from another site (`![](https://...)`) is not fetched when the message renders: it shows as a button with its alt text and the host, **Load the picture from <host>**, and a click loads it. Rendering it at once would make the browser send the address, with whatever its path or query carries, as soon as the answer appears, and an answer can follow instructions from a README, a web page or a tool result. A picture of this server, a relative one and a `data:` picture load at once. The same holds for canvas cards; the documentation reader, which ships with Coddy, loads its screenshots and videos at once. A Mermaid block whose text holds shape data (`A@{ img: "https://..." }`) can fetch an address as it is drawn, so it shows its source and **Draw the diagram**; every other diagram is drawn at once, and a reply's directive or front matter cannot set a font, a theme, a stylesheet or HTML labels.

![Mermaid consent](../assets/web-ui/mermaid-consent-dark-1280.png)

*A diagram with an external image waits for a click before it draws.*

## Diagrams and formulas

An answer that holds a diagram or a formula shows it drawn, not as source. This covers what an agent writes when asked to "draw the flow" or "show the formula": a Mermaid fence, an SVG fence, and LaTeX between dollars or LaTeX's own delimiters. The web UI and the Telegram Mini App draw them; the console, ACP clients and the messenger bots keep the text.

![A Mermaid flowchart drawn in an answer, with the MMD and SVG buttons and the source switch in its head](../assets/web-ui/diagrams-flowchart-dark-1280.png)
*A Mermaid fence in an answer: drawn by default, its source one click away.*

![The source of a long Mermaid diagram, scrolling in its box, the source switch lit and the copy button in the corner of the text](../assets/web-ui/diagrams-source-dark-1280.png)
*The source switch pressed: the diagram's text with its copy button.*

- **What is drawn.** A fence labelled **`mermaid`** (flowcharts, sequence, class, state, ER, Gantt, pie, mindmap and the rest of what Mermaid draws) and a fence labelled **`svg`**. Any other label stays a code block: an **`xml`** fence that happens to hold an `<svg>` is not drawn.
- **The block.** A head row names the kind (**Mermaid diagram**, **SVG image**) and carries, on the right, the formats to save it as and the source switch. **MMD** saves the Mermaid source (**`diagram.mmd`**) and **SVG** the drawn picture (**`diagram.svg`**); an SVG fence has **SVG** only, which saves its source (**`image.svg`**). The source switch is an icon of angle brackets, off by default, so the picture is what you see; pressed, it shows the source with a copy button in the top right corner of the text, and a source longer than about twenty lines scrolls in its box. A click on the picture opens it in the image viewer with zoom and pan.
- **Errors.** A diagram Mermaid cannot parse shows its source with the reason under the head (**Could not draw the picture: Parse error on line 3: ... Expecting ..., got ...**), and the source switch stays pressed and disabled. If the renderer cannot be loaded at all (offline, a page older than the binary), the block shows the source with **Could not load the diagram renderer: reload the page**.
- **Streaming.** A fence that is still arriving is drawn when it first appears and then again once its text has not changed for 300 ms, so Mermaid is not run on every token of a half-written diagram.
- **Themes.** A diagram takes all its colours from the active appearance and is drawn again when the theme changes: nodes are tinted with the accent, edges are the text colour, and pie slices, chart series and git branches use the theme's accent and syntax colours, each kept far enough from the surface that the slice stands out and its label reads (4.5:1). This holds in all nine themes. An SVG is drawn as written.

![A Gantt chart and a pie chart drawn in the dark theme, slices in the theme's accent and syntax colours](../assets/web-ui/diagrams-charts-dark-1280.png)
*Charts take the theme's colours: the dark theme...*

![The same Gantt chart and pie chart in the light theme](../assets/web-ui/diagrams-charts-light-1280.png)
*...and the light one.*

- **Safety.** The picture is an `<img>` with the SVG as a `data:` URL: an SVG drawn that way runs no script, loads nothing from the network and cannot style the page, so an SVG the model wrote is shown as it is. Mermaid runs with **`securityLevel: "strict"`**.

![Inline and display formulas typeset by KaTeX, with the source switch on each display block](../assets/web-ui/diagrams-formulas-dark-1280.png)
*Inline and display formulas; a price in the same paragraph stays text.*

- **Formulas.** **`$...$`** and **`\(...\)`** are inline formulas; **`$$...$$`**, **`\[...\]`** and a **`math`** fence are display formulas. For display formulas, prefer the opening and closing **`$$`** each on a line of its own. At the unindented top level, a display formula is also recovered when TeX touches the opener or closer, including a standalone **`$$x$$`** line. **`$$x$$`** followed by prose on the same line stays inline. KaTeX typesets them (no **`\href`**, **`\url`** or **`\includegraphics`**: untrusted commands are off), building the formula's nodes itself in the page (**`katex.render`**), so no HTML string made from an answer is ever parsed. A display formula has the same head as a diagram with the source switch only (the source view carries the copy button), and scrolls sideways when it is wider than the transcript. An inline formula shows its source as a tooltip and copies it, dollars included, on a click (or Enter / Space). A **`\[...\]`** inside a quote or a list item stays on its line (typeset inline) rather than breaking the quote or the list, and LaTeX delimiters inside fenced or indented code are left as they are; a pair never spans a blank line, a new list item or a change of quote depth. Escaped brackets in prose (`a\[0\]`, `\(see below\)`) stay text.
- **Dollars that are not math.** A single-dollar span is a formula only when no space follows the opening dollar or precedes the closing one and no letter or digit touches either dollar from outside (Pandoc's rule), and when it does not open as **`${NAME}`**. So "it costs $5 and $10", **`${CODDY_HOME}/hooks.json`**, **`$HOME$PATH`** and an argon2 hash stay text. Dollars inside code spans and fences are never math. Bad TeX shows KaTeX's own red source rather than an error.
- **The agent knows.** Every turn the web UI sends names it (**`metadata.surface: "webui"`**), and the server adds a block to that turn's system prompt: the web UI draws **`mermaid`** and **`svg`** fences and typesets LaTeX, so a diagram, a chart or a formula is the answer when it says more than prose would, and colours are left to the theme. The block belongs to the turn and is never stored; the console, the remote console, the messenger bots and API clients do not get it and keep answering in text. A session used from the web UI and from another surface in turn pays for it with a cache miss on the switching turn.
- **Where.** Everywhere the web UI renders Markdown: answers, thinking, tool cards, the plan card and the documentation reader.
- **Loading.** Mermaid and KaTeX are not part of **`app.js`**. They are separate files under **`/chunks/`** (content-hashed names, embedded in the binary like the rest of the SPA), fetched the first time a page shows a diagram or a formula and then cached by the browser for good. A chat with neither downloads nothing extra.
- **Code.** **`ui/markdown/DiagramBlock.tsx`** (the block), **`ui/markdown/pictureRender.ts`** (Mermaid's configuration, the theme palette, the SVG sizing and the cache), **`ui/markdown/MathFormula.tsx`** (KaTeX), **`ui/markdown/mathDelimiters.ts`** (LaTeX delimiters and the dollar rule), **`ui/markdown/renderers.ts`** (the on-demand imports). Tests: **`ui/markdown/DiagramsAndMath.test.tsx`**, **`ui/markdown/mathDelimiters.test.ts`**, **`features/web_ui_diagrams.feature`**; browser check: **`npm run check:diagrams`** (see [Checking diagrams and formulas](#checking-diagrams-and-formulas)).

## Markdown line editor (shared)

Implemented as **`MarkdownLineEditor`** (`external/ui/src/ui/markdown/MarkdownLineEditor.tsx`). Used for:

- Scheduler job **`body (markdown)`** (`SchedulerJobEditorSheet`, default **`minRows`** **10**).
- Plan document card markdown mode (`PlanDocumentSection`, **`minRows`** **4**, class **`md-line-editor--plan`**).

Behaviour (see **`DESIGN.md`**, **Markdown line editor**):

- Full parent width; editor height follows content (minimum logical rows); **no** scrollbar on the inner **`textarea`**.
- Gutter shows one number per **logical** line (`\n`-separated). Wrapped visual lines leave **blank** gutter cells (no duplicate numbers).
- Caret logical line: highlight spans **all** visual rows of that line; active gutter number tinted.
- Wrap measurement uses a hidden probe with the same font and text width as the textarea; visual rows = **`ceil(height / lineHeight)`**.
- Long unbreakable tokens wrap (**`overflow-wrap: anywhere`**); no horizontal scroll inside the editor.

Automated checks:

- `external/ui/src/ui/markdown/MarkdownLineEditor.test.tsx`
- `external/ui/src/ui/markdown/markdownLineGutter.test.ts`

## Plan document card (plan mode transcript)

Transcript type **`plan_document`** renders **`PlanDocumentSection`** in the main chat column (not a right rail).

Data and API:

- Persisted in **`messages.json`**; hydrated fields include **`slug`**, **`name`**, **`overview`**, **`content`**, optional **`body`**, **`path`**, **`discarded`**.
- Body edit: **`PUT /coddy/sessions/{id}/plans/{slug}`** with **`{ "body": "<markdown>" }`** (debounced autosave).
- Discard: **`DELETE /coddy/sessions/{id}/plans/{slug}`** sets **`discarded: true`**; card remains visible, controls disabled.
- Run plan: client triggers implementation run (metadata / prompt; see **`docs/reference/acp-protocol.md`**). Run plan is disabled while the session has an active turn. When the turn ends, you can run the plan again unless you discarded it.

![Disabled Run plan button](../assets/web-ui/run-plan-active-dark-1280.png)

*Run plan is unavailable while Coddy implements the plan.*

UI requirements:

- Collapsed: title, one-line description, **Discard** and **Run plan** in footer; title **`title`** tooltip = absolute plan file path when known.
- Expanded: **Preview** default (rendered markdown via **`Markdown`**); eye toggle switches to **`MarkdownLineEditor`**.
- Content pane grows with document length for **both** preview and markdown (**no** inner max-height scroll on the pane).
- Expanded desktop (**`min-width: 640px`**): title row and action buttons share the top row; body full width below.
- Editor body excludes YAML frontmatter (client **`planEditorBody`**); preview uses the same body text.
- Subagent child transcript: **`MessageList`** passes neither **`onPlanDocumentRun`** nor **`onPlanDocumentDiscard`**; the card then renders without its footer (**`.plan-document-card--readonly`**), the markdown editor is read-only and no autosave is scheduled. Each footer button appears only when its own handler exists.

Automated checks:

- `external/ui/src/ui/chat/PlanDocumentSection.test.tsx`
- `external/ui/src/ui/messages/MessageList.test.tsx` (handler forwarding, read-only transcript)

## Todo checklist under the transcript

![The todo checklist under the newest message: two items done, the item in progress marked, one item pending](../assets/web-ui/todo-checklist-running-dark-1280.png)

*The todo checklist under the newest message*

While the session keeps a todo checklist with work left in it, the newest end of the conversation shows the whole list, below the live status line and above the composer. Every item carries the mark its tool row uses: a ticked square for a completed item, an empty square for a pending one, a half-filled circle for the item in progress. An item in progress carries a still mark of its own, an accent ring with a dot in it, so the list says which item the agent is on now without drawing the eye. On a desktop the card is as wide as its text, within the width of the other cards; on a phone it takes the whole column. The card uses the transcript's row gap without extra spacing, folded or expanded.

- The list shows while an item is pending or in progress. Once every item is completed, failed or cancelled, it stays only until the turn that closed the last item ends: an idle chat with a finished list shows nothing, although the session keeps the list until the agent replaces or archives it.
- The list comes with every read of the transcript (**`todoPlan`** of **`GET /coddy/sessions/{id}/messages`**), so a reloaded tab shows it at once, and the **`plan`** frames of a running turn move it as the agent ticks items off. A design plan that **`plan_write`** publishes on the same event is not the checklist and does not show here.
- A click on the list's head, **Todo list** with the count of items done, folds the list down to the items in progress; with none in progress only the head stays. Another click unfolds it, and the browser keeps the choice for every chat.
- A change of status, a new item, folding and the list leaving move smoothly instead of jumping. Under reduced motion every state appears at once.
- The list belongs to the newest end of the transcript: a reader who scrolled up into the older pages of a long session sees it again once back at the end.
- Automated checks: **`messages/TodoChecklistMessage.test.tsx`**, **`messages/todoChecklistCss.test.ts`**, **`App.todoChecklist.test.tsx`**, **`features/todo_checklist_web_ui.feature`**.

## Todo checklist (tool card)

![The checklist of the todo tools: the plan replaced in one call, then one item marked in progress](../assets/todo-tool-preview-dark.png)

*The checklist of the todo tools: the plan replaced in one call, then one item marked in progress*

- The **`coddy_todo_*`** tools show their checklist as the preview of their transcript row (**`chat/todoToolPreview.ts`**). The web UI does not read **`GET /coddy/sessions/{id}/plan`** (**`PUT`**, **`POST .../plan/archive`**): the list under the transcript comes with the transcript read, and the routes stay for other clients.
- Distinct from the **`plan_document`** transcript card above.

## Long term memory

Memory tree roots

- `global`
- `workspace`

Tree API

- `GET /coddy/sessions/{id}/memory/tree`
  - Without `root` returns the roots list.
  - With `root` and optional `path` lists children.
- Only `.md` and `.txt` files are listed.
- Path traversal must be rejected.

File API

- `GET /coddy/sessions/{id}/memory/file` reads.
- `PUT /coddy/sessions/{id}/memory/file` writes.

## MCP servers (Settings tab)

![Idle timeout between the trust policy and the MCP server list](../assets/web-ui/mcp-idle-timeout-dark-1280.png)

- `GET /coddy/mcp` backs the list: merged global `~/.coddy/mcp.json` + project
  `./.coddy/mcp.json` servers (config.yaml declares none), each with `source`
  (`global` / `local` scope badge), `origin` (`home` / `project`) and
  `source_path` (the real file, which is what the badge tooltip names), probe
  `status`, and its tool inventory.
- Status dot per server: connected (green), error (red, tooltip shows the probe
  error), disabled (gray), unknown transport type (amber, `unsupported`),
  awaiting workspace approval (amber, `needs_approval`), refused by
  `mcp.project_trust: deny` (red, `denied`).
- A row leads with its chevron and the status dot, with no glyph of its own, and
  the expanded tools and the trust note start where the name does. On a phone
  the controls wrap under the name and its command line, so a name is read whole
  instead of a few letters beside four 40px buttons.
- **MCP discovery** saves `mcp.project_trust` immediately through `POST /coddy/mcp/project-trust`.
- **Idle timeout (seconds)** (`mcp.idle_timeout_seconds`) sets how long an MCP server stays up after the last session releases it. Enter `0` to stop it immediately or clear the field to restore the 300-second default. Click **Save all sections**.
- Workspace trust for project-local rows (`gated: true`): a shield button
  (`mcp-trust-{name}`) posts `POST /coddy/mcp/{name}/trust|untrust`, an approval
  carrying the row's `fingerprint` so a declaration the checkout rewrote since the
  listing is refused (`409`, shown as the tab's error) instead of approved, and a
  `needs_approval` row carries a note (`mcp-trust-note-{name}`) with the
  `source_path` it was declared in plus the declaration the approval covers
  (`.mcp-trust-facts`, from `declarationFacts` in `mcpServerJson.ts`):
  transport, `runs` (command + args) or `contacts` (url), the **names** of the
  env vars and headers, the variables of the Coddy process its values read
  (`reads`, from the row's `reads`), and the workspace. Values are never rendered. The shield
  renders **only under `ask`** (`showsTrustControl` in `mcpServerJson.ts`):
  `allow` starts every project server anyway and `deny` starts none, so there is
  no per-server decision left to offer. Such a row is not probed, so it lists no
  tools; the command line stays visible because it is what the operator
  approves. The shield is absent for `global` rows and disabled under `denied`.
- Server switch toggles `POST /coddy/mcp/{name}/enable|disable`; a global entry's
  switch persists into the file that defines it, a project entry's into
  `<home>/mcp-overrides.json`, leaving the checkout alone. Live sessions connect or
  close that one server and keep the others running.
- A listing the server cannot build (`GET /coddy/mcp` answers an error, or the
  request never arrives) is reported above the list (`mcp-load-error`) with the
  server's message, which names the file when `mcp-overrides.json` cannot be parsed,
  instead of reading as "no servers configured"; a refresh that fails keeps the rows
  the tab already showed.
- Expanding a row lists tools with per-tool switches
  (`POST /coddy/mcp/{name}/tools/{tool}/enable|disable`); tool switches are
  locked while the server is disabled.
- Every row is editable, both scopes. Delete calls `DELETE /coddy/mcp/{name}`, Edit
  opens the JSON editor card inline with the scope pinned to the owning file.
- The list carries no env or header value, only `<redacted>` in its place, so the
  editor of a row starts from the placeholders and says under the JSON what they do
  (`mcp-editor-values-hint`): one left as it is keeps the stored value, a new value
  replaces it, a removed key is deleted. Save sends the row's `fingerprint`
  (`PUT /coddy/mcp/{name}?scope=…&fingerprint=…`); when the file holds another
  declaration by then the server answers `409`, the card stays open with
  `mcp.error.saveChanged` and the list is read again, and the entry has to be
  reopened to be edited.
- Add server opens the editor prefilled with a Cursor-style entry template and
  a Local/Global scope picker (default Local); Save issues
  `PUT /coddy/mcp/{name}?scope=local|global` after client-side validation
  (`mcpServerJson.ts`: JSON object, `command` or `url` required, name without
  `__`, spaces, or path separators).
- Refresh re-probes all servers via `GET /coddy/mcp?refresh=1`.
- List refreshes never unmount the list (initial-load-only placeholder), so the
  drawer scroll position is preserved.
- The tab does not participate in the settings document Save all flow.

## Skill marketplaces (Settings tab)

**Settings > Skills** keeps its form (auto-discovery, `skills.dirs`, and `skills.project_trust` in a
**Marketplace discovery** fieldset of its own, saved with the rest of the settings) and the installed
skills, and between them a **Marketplaces** fieldset (`MarketplacesEditor.tsx`, helpers in
`settings/marketplaces.ts`). Like the MCP tab it is API-driven and never part of the settings
document: what it lists is declared in `~/.coddy/marketplaces.json`, the project's
`.coddy/marketplaces.json` and Coddy itself, read through `GET /coddy/skills/sources` for the session
on screen (`X-Coddy-Session-ID`), and every action applies at once.

- One row per entry, in the order the entries take effect: the key (a marketplace's name, a source's
  address), a kind badge (**all plugins** for a source, **catalog** for a marketplace, whose address
  sits under the name) and an origin badge (**built in**, **yours**, **from the project**) whose
  tooltip names the declaring file.
- The built-in catalog `rpa-skills` (its address `EvilFreelancer/rpa-skills` under the name) carries
  a shield that cannot be clicked (always trusted) and a disabled delete button; it is checked for
  updates like any row.
- Under `skills.project_trust: ask` a project row carries the MCP shield: amber while the entry
  waits for approval, plain once approved. Clicking it posts `POST /coddy/skills/sources/trust` with
  the row's `fingerprint` (an entry the checkout rewrote since is refused with 409 and the message is
  shown above the list), or `untrust` for an approved one; the list is read again after either. A
  row still waiting is dimmed, says which file declares it and that it is neither read nor installed
  until approved, and its check button is disabled. Under `deny` its note says the policy switched it off and
  there is no shield; under `allow` project rows are in effect and have none either.
- A row's check button checks that row, `POST /coddy/skills/sync?source=<key>`; the refresh icon
  beside the **Marketplaces** heading checks every row, the way the provider's **Models** list
  refreshes, `POST /coddy/skills/sync`; neither installs anything. Both refresh the installed list and flash a
  check mark, a line above the list says how many updates the check found or that every installed
  skill is up to date (after the check of one row, every skill installed from it), a list the check
  could not read is named in an error line instead of being called up to date, and a refresh that
  fails says so and leaves the buttons usable. The check of a
  held row is disabled, its title asks for the approval first, or under `deny` names the policy.
- A row installs nothing: a source is installed whole as it is added (or with
  `coddy plugin install <source>`), and the plugins of a catalog from the install search.
- Delete is `DELETE /coddy/skills/sources?source=<key>&origin=<row origin>`: it edits the file of
  that row only, so removing your entry never touches the project's checked-in copy.
- The add field declares a source with `POST /coddy/skills/sources` and `sync: true`, so it is
  installed whole as it is added, in your file or, with **This project**, in the project's, which
  approves it for that workspace as it is written.
  **This project** is available once the chat has a session: before its first message the server
  would take its own default folder, not the one on screen, so the picker stays on your file.
- A chat kept as a draft in the browser has no session on the server: the list and its actions then
  send no `X-Coddy-Session-ID` and answer for the server's default workspace (the MCP tab does the
  same). A save of the settings reads the list again, so the rows follow a changed
  `skills.project_trust`; the Subagents catalog does the same for `subagents.project_trust`.
- After a check, each installed skill a newer version is published for carries a download button
  (`POST /coddy/skills/{name}/update`), and the list has one **Update N skills** button over all of
  them (`POST /coddy/skills/update`), shown only while there is something to update. Neither
  installs a skill that is not installed.
- The install search of **Installed skills** reads the marketplaces in effect when the field is
  focused and lists the plugins that match what is typed and are not installed, under the field;
  the list is scrolled into view when it opens, since the field sits low in the Settings panel. A
  marketplace or a source it could not read is named in the list instead of being left out
  silently.
- The install search (`GET /coddy/skills/available`), the update check (`GET /coddy/skills/updates`)
  and both updates go to the same session, so a project marketplace approved there is offered and
  one held there is neither checked nor updated from.
- On a phone the row's controls wrap under the key and the add field takes the full width.

![Settings, Skills: the marketplaces list](../assets/skills/skills-marketplaces-dark-1280.png)

Automated checks:

- **external/ui/src/ui/settings/MarketplacesEditor.test.tsx** (rows with kind, origin and file, the built-in row's disabled shield and delete, a held project row with its note, disabled check and shield, approval with the fingerprint and its withdrawal, a refused approval, a denied row, add with the scope and the install, remove by key, the check of one and of all (the refresh icon of the heading) with what it found, Russian copy); **external/ui/src/ui/settings/SkillsSection.workspace.test.tsx** (a check that finds newer versions offers **Update N skills**, which updates them for the viewed session)
- **external/httpserver/server_test.go** (`TestCoddySkillsSourcesSyncDelete`, `TestCoddySkillsNewRoutesEdgeCases`: the routes, the scopes, 409 on a rewritten entry, 400 on syncing a held one)
- **features/skills_marketplace.feature**, **features/skills_marketplace_trust.feature** (a project marketplace waits for its approval, then installs into the Coddy home; a check reports a newer version and installs nothing; an update installs it)

## Swarm screen

![The swarm screen with relays, nodes and rings](../assets/swarm/map-dark-1280.png)

*The swarm screen: this machine, the attached relay and the nodes one and two hops away*

Guide: `docs/operate/swarm.md`. Visual contract: `DESIGN.md` (**Swarm screen**).

- The **Swarm** rail entry appears only where `GET /swarm/info` answers, so a plain
  agent never shows it. It sits at the foot of the rail, above **Docs** and **Settings**.
- On a relay the swarm map **is** the home screen: no composer, no `ChatScreen`,
  no History entry and no Scheduler entry, because a relay holds no sessions of
  its own. The environment menu stays at the foot of the rail there too, in the
  map's empty and error states as well, so an unavailable relay does not remove
  the way to change environments.
- **Clicking a node on the map switches to it** and leaves the map open over
  it, the node now ringed; what to do there is the next click. There is no list
  of nodes under the map and no filter chips: from a node, every ordinary screen
  (chat, history, scheduler, settings, workspace) works against it, and
  **Swarm** in the rail returns to the relay. The node the app is on, and the
  relay on its own map, are not buttons.
- A switch between two remotes does not reload the page: the app starts over on
  the new one in place, the map drawn at once from its last picture, the rail
  as it was.
- The map rings the node the app is on (on the relay itself, the relay's card)
  and draws the route to it from the attached relay as one connected accent path; everything off that route
  recedes. Every relay on that route has an outline, and the current relay has
  the stronger current-node outline. Hovering another node previews where a click would take you, and its
  tooltip names what the drawing shows: what the node is, whether it dials out,
  what it is doing. The map writes words under a node only for trouble
  (*offline*, *no route*) and counts a relay's links on its card; wires carry
  no arrowheads, and a wire is named only when the relay knows the node under
  another name.
- Each node says what it is doing: a session count when idle, a running count
  while a turn is in flight, and *needs an answer* when something there waits on
  a permission prompt. A running node pulses, a waiting node pulses differently,
  and the hops to a running node carry a travelling dash. All of it comes from
  `GET /swarm/sessions` and all of it stops under `prefers-reduced-motion`.
- Search runs on the relay, not in the browser, so it reaches nodes this
  browser cannot dial. Matching sessions appear as rows under the map only while
  there is a query; a row opens that session on its node. Nodes that did not
  answer are listed as warnings above the map rather than dropped.
- On a phone (below 1200 px) the screen opens under the top bar and above the
  dimmed backdrop, so taps reach the map, the search and the nodes; tapping the
  top bar's own entries still leaves it.
- **Tree** is the default map layout. **Graph** is a deterministic rooted
  top-down graph for rings and cross-links, rooted at the relay or, when drawn,
  at the local computer that starts the connection. It follows route depth
  softly rather than with rigid hop rows, and uses smooth links. Selecting Tree
  or Graph is browser-only state in localStorage key `coddy_swarm_layout`; a
  saved legacy `star` value migrates to Graph, and an absent, blocked or invalid
  value selects Tree. No server configuration changes.
- The map starts fitted. The buttons of its Tree/Graph selector and zoom controls -
  **Zoom out**, the level and **Zoom in**, the same controls as the picture
  viewer's and a `.canvas` board's - have a 28px height at every viewport width; the level shows the zoom as a percentage once the operator zooms or pans,
  the fit glyph while the map is fitted, and a click on it fits the graph. Wheel zoom follows the pointer, drag pans in both axes even when fitted,
  two-finger pinch zooms, and drag/pinch gestures do not open nodes. When
  focused, **`+`** / **`=`**, **`-`** and **`0`** zoom in, zoom out and fit. Fit,
  a relay change, or a layout change resets the camera; polling refits only an
  untouched camera and otherwise preserves the operator's pan and zoom within
  changed bounds.
- Built with `-tags "swarm ui"` the relay serves this SPA at its own address;
  without the `ui` tag its root explains how to rebuild.

![Swarm layout and zoom buttons at 390 px](../assets/web-ui/swarm-layout-controls-compact-dark-390.png)

*Layout and zoom buttons have the same height.*

## Documentation screen

![The documentation reader at 1280 px](../assets/built-in-docs/reader-page-dark-1280.png)

*The documentation reader: contents, the page, the sections of the page*

Guide: `docs/features/built-in-docs.md`. Visual contract: `DESIGN.md` (**Documentation screen**).

- Click **?** beside a window title to open its guide. For example, **?** in
  [Dashboard](dashboard.md) opens the guide to session statuses. Press **Escape**
  to return to the dashboard. If you have unsaved changes in Settings, the guide
  opens in a new tab so you can keep editing.
- **Docs** in the rail (above Settings), **F1** anywhere in the app, or an address
  **`#/docs/<page>#<section>`** opens the reader (**`ui/docs/DocsView.tsx`**) in the
  same glass dock the swarm screen uses, one width for both (**`--coddy-dock-width`**).
  The pages are read from the server the page came from, whatever environment is active:
  on a remote, a node or a relay the reader still shows the local binary's own
  documentation. A relay that serves its own page has none, so there the rail leaves
  **Docs** out. The rail entry reopens the page the
  reader was left on; **`#/docs`** alone settles on the first page of the
  contents with **`replaceState`**, so Back does not return to an empty reader.
  **F1** again, **Escape** or the **×** control closes it and returns to where it was
  opened from (a chat, the swarm screen, the scheduler); a click on the backdrop closes it too.
- **`/docs [words or page]`** in the composer is the console's command, run in the
  browser (**`ui/docs/docsCommand.ts`**, **`Composer`** **`onDocsCommand`**): the
  draft is cleared and nothing is sent, while a turn runs as well. Alone it
  reopens the book; an argument with a **`/`**, **`#`** or scheme, or the exact title
  of the page **`GET /coddy/docs/page`** resolves it to, opens that page at its
  section; any other words open the reader with the search typed in and its hits
  open (**`searchSeed`**). The Commands group of the slash menu lists **`/docs`**
  beside the server's commands.
- The data comes from **`GET /coddy/docs`** (contents), **`GET /coddy/docs/page`**
  (one page with its headings and neighbours) and **`GET /coddy/docs/search`**
  (**`ui/docs/api.ts`**), through the environment shim like every other route, so
  a remote environment shows the documentation of the binary it talks to.
- Every page, section, hit and neighbour is a real **`href`**: following one adds
  a history entry (Back and Forward move between pages read), a middle click opens
  a new tab, and the **`#`** after a section heading is that section's address. A
  **`coddy:<page>#<section>`** link in any rendered Markdown - a page, or an answer
  of the agent - becomes **`#/docs/<page>#<section>`** (**`docsHrefFromCoddyLink`**
  in **`scheduler/hashRoute.ts`**, used by **`markdown/Markdown.tsx`**). A malformed
  escape in a pasted address is kept as typed rather than taking the router down.
- Headings get the anchors the server computed, paired by level and text
  (**`assignHeadingIds`** in **`ui/docs/docsReader.ts`**), then the reader scrolls to
  the section the address names. **On this page** follows the section being read as
  the page scrolls; below 1280 px it is left out, below 1200 px the contents fold
  into a **Contents** button above the page. There the search and the page
  stretch across the sheet, and **On this page** stays: from 900 px it stands
  to the right of the page as on the desktop, below that it folds into a second
  button under **Contents** that a section link closes again. On the desktop the
  search ends where the text does, a classic scrollbar of the page included. In
  the contents the pages of a group sit to the right of the group's title.
- The header sits on the columns of the page: the title over the contents, the
  search box over the text, **Ask the agent** and the close control over the
  outline. The header does not scroll: the page scrolls in the body under it
  (**`.docs-body`**), so its scrollbar starts below the search box. The reader
  grows no wider than its three columns (1350 px) and stays centred, so the
  outline keeps to the text on a wide window.
- The search box (**`/`** focuses it; the reader opens with the keyboard on the
  page, so the arrow and page keys scroll it) searches as it is typed, 120 ms after
  the last key, and drops the hits under itself while the contents stay: page ›
  section, and the snippet with the matched words marked. It is a combobox: Up and
  Down move the selection (**`aria-activedescendant`**), Enter opens the selected
  hit and folds the list away, Escape clears the search; in an empty box Escape
  closes the reader.
- A click on an image of the page opens it over everything (**`ui/components/ImageLightbox.tsx`**,
  rendered into the body): fitted first, **`+`** / **`-`** / the buttons zoom from
  100% to 300%, a click on the image toggles fitted and 200%, **`0`** fits again,
  Escape or the close control closes it. A zoomed image is **dragged** with the
  mouse, a pen or one finger (the cursor is the open hand, closed while it holds),
  the **wheel** over the image zooms around the pointer rather than scrolling the
  stage or the page behind it (a wheel down over a fitted image does nothing), and
  on a touch screen a **pinch** of two fingers zooms
  continuously between the fitted size and 300%, keeping the point between them
  where it is; a press that travelled pans and does not also toggle the zoom, so
  the click still works for a press that stayed put. The buttons and the keys keep
  the 100 / 150 / 200 / 300 ladder and take the next level above or below wherever
  a pinch left the picture. The controls are the shared zoom controls of the
  canvas and the swarm map (**`ui/components/ZoomControls.tsx`**), in the viewer's
  bar beside the close control, and the wheel follows the same rule
  (**`ui/components/zoom.ts`**: 500 pixels of wheel double the picture). A video of a page
  (a Markdown image whose file is **`.mp4`**, **`.webm`** or **`.mov`**, which is
  what the server makes of a GitHub attachment line) plays in a **`<video>`**
  fetched from GitHub at the release.
- **`@coddy:<page>#<section>`** is a link to the reader in a sent message
  (**`UserMessage.tsx`**) and in an answer (**`markdown/remarkDocMentions.ts`**),
  read with the grammar of mentions (**`ui/docs/docMentions.ts`**); code stays code.
- **Ask the agent** starts a new chat (**`askAboutDocs`** in
  **`App.tsx`**) whose draft mentions the page, or the section being read; with
  text selected on the page it quotes the selection and mentions the section the
  selection sits in (**`askDraftFor`**, **`sectionAnchorAt`**). The button keeps
  the selection by not taking focus on mouse down, and is disabled while the next
  page loads; the page on screen stays, dimmed, until it arrives. On a relay, where
  there is no chat, the button is not shown.

![Mobile zoom controls](../assets/web-ui/zoom-controls-dark-390.png)

*Zoom controls stay compact on the mobile layout.*

## Swagger

- Swagger UI is served under `/docs/`.
- OpenAPI spec is served under `/openapi.yaml` and `/openapi.json`.
- Swagger UI assets must be embedded, no CDN.

## Development workflow

- Edit TypeScript sources under `external/ui/src/`.
- Use `npm --prefix external/ui run dev` to iterate without rebuilding the Go binary.
- Build and sync embed assets with `npm --prefix external/ui run build:go`.
- **`make build TAGS="http ui"`** runs the UI build step (**make ui-build**) before linking the embedded bundle.

### Reproducing a Safari report without a Mac

Playwright ships the WebKit build Safari is cut from, and its version tracks Safari's (**`playwright install webkit`** pulls WebKit **26.x** for Safari **26.x**), so a Safari layout report is reproducible on Linux. **`external/ui/scripts/webkit-scroll-check.mjs`** drives a running **`coddy serve`** in that engine and asserts the scroll invariants of the folder browser dialog across short viewports: nothing laid out past the dialog's height cap, the action buttons inside the dialog, the list scrolling on a wheel gesture, and the overscroll staying in the dialog. It also opens **Settings → System** (`#/settings/status`) on the server's own document and on a crowded one, scrolls the panel to its end and checks that the last block, the footer and the copy button are in sight and that every summary item focuses its block; **`CODDY_ENGINE=chromium`** runs it in Chromium.

```bash
cd external/ui && npm i --no-save playwright && npx playwright install webkit
```

```bash
CODDY_URL=http://127.0.0.1:12345 CODDY_FOLDER=/a/folder/with/many/subdirs npm --prefix external/ui run check:webkit
```

**`CODDY_ENGINE=chromium`** runs the same assertions in Chromium, which separates a WebKit-only regression from a layout bug every engine shares. The script is not part of **`make test`**: it needs a browser download and a live server. **`npm ci`** and **`make ui-build`** prune the unsaved **`playwright`** install, so re-run the install line after a rebuild.

### Checking the fold chevron against its label

The chevron is an SVG whose ink is centred in its viewBox (**`DESIGN.md`**, *Chevron*), because as a text glyph its ink sat wherever the platform's font put it and the reports of a chevron riding above its label kept coming back. Where a mark actually lands is a layout fact, and jsdom has none, so the vitest suite cannot answer it. **`external/ui/scripts/chevron-align-check.mjs`** measures it in a real engine: for a thinking row, a tool row and the Tasks panel's **Finished N** toggle it compares the ink centre of the chevron with the ink centre of the label's text (a **`Range`** over the text node, so neither the element's padding nor a line height of its own can hide the error), and exits non-zero when they differ by more than **1px**.

It drives **`src/chevron-align-check.html`**, a stand that mounts those three surfaces from the real components against the real stylesheet, so it needs a **`vite`** dev server and no backend at all.

```bash
cd external/ui && npm i --no-save playwright && npx playwright install chromium
```

```bash
cd external/ui && npx vite --port 5241 &
CODDY_UI_URL=http://127.0.0.1:5241 npm --prefix external/ui run check:chevron
```

**`CODDY_ENGINE=webkit`** (or **`firefox`**) runs the same measurements in another engine, and **`CODDY_CHEVRON_TOLERANCE_PX`** raises the allowance. Like the WebKit harness above, this one is **not part of `make test`**: it is a manual check, run when a change touches the chevron, the rows it sits on or the type around them.

### Checking the line numbers of a diff

Every line number cell of a diff in the edits window is as wide as the file's longest number (**`DESIGN.md`**, *Edits of a chat*), because a cell sized by its own number put the code of a removed or an added line, whose other cell is blank, a few pixels left of the context around it. How wide a cell is drawn is a layout fact, and jsdom has none, so the vitest suite cannot answer it. **`external/ui/scripts/diff-gutter-check.mjs`** measures it in a real engine: in the unified view and in each column of the split view it reads where the code of every row starts, and exits non-zero when two rows differ by more than **0.5px** or when a line number does not fit its cell.

It drives **`src/diff-gutter-check.html`**, a stand that mounts one file of the edits window from the real component against the real stylesheet, with removed and added lines and numbers of two to four digits, so it needs a **`vite`** dev server and no backend at all.

```bash
cd external/ui && npm i --no-save playwright && npx playwright install chromium
```

```bash
cd external/ui && npx vite --port 5242 &
CODDY_UI_URL=http://127.0.0.1:5242 npm --prefix external/ui run check:diff-gutter
```

**`CODDY_ENGINE=webkit`** (or **`firefox`**) runs the same measurements in another engine, and **`CODDY_DIFF_GUTTER_TOLERANCE_PX`** raises the allowance. It is **not part of `make test`**: run it when a change touches the diff rows of the edits window, their line numbers or their type.

### Checking the composer caret at every zoom

The composer's textarea keeps the caret and paints its glyphs transparent; the mirror under it draws the draft with its chips (**`DESIGN.md`**, *Composer mirror and caret sync*). When the two lay the text out differently - a text box of another width wraps a line at another word, a scroll offset snapped to another device pixel moves the lines - the caret stands away from the text the user reads. That showed under a browser's page zoom and after a window was dragged to a monitor of another density, in Chrome and Yandex Browser alike. **`external/ui/scripts/composer-caret-check.mjs`** measures it in a real engine: for every case it screenshots the field twice, the textarea's glyphs painted red with the mirror hidden and then the mirror's, and fails when any pixel differs. The cases are a new chat and a docked chat at 1280 px and a phone at 390 px, device scale factors 1 to 3, page zoom 110% to 175% (emulated with the root's CSS **`zoom`**, which keeps the scrollbar in device pixels the way a page zoom does), a draft that scrolls and one that does not, the field scrolled part of the way back with the wheel, a zoom changed after typing and, in Chromium, a density changed under the open page with no resize of the window.

It drives **`src/composer-caret-check.html`**, a stand that mounts the real **`Composer`** against the real stylesheet, so it needs a **`vite`** dev server and no backend at all.

```bash
cd external/ui && npm i --no-save playwright && npx playwright install chromium
```

```bash
cd external/ui && npx vite --port 5241 &
CODDY_UI_URL=http://127.0.0.1:5241 npm --prefix external/ui run check:caret
```

**`CODDY_ENGINE=webkit`** (or **`firefox`**) runs it in another engine, **`CODDY_BROWSER_PATH`** points it at an installed Chromium (Yandex Browser's binary included), and **`CODDY_CARET_TOLERANCE`** raises the count of pixels that may differ. Firefox skips the zoom changed after typing: it keeps a fractional scroll offset in a textarea and rounds a div's when only the CSS **`zoom`** changes, which its own page zoom, a change of density, does not do. Like the other harnesses here, it is a manual check, run when a change touches the composer's field, its mirror or the type around them.

### Checking long prompts and quotes

Run **`external/ui/scripts/long-prompts-check.mjs`** against **`coddy serve`** to check the layout in a browser (issue #342). It tests mouse input at 1280 px and touch at 390x844, 320x568 and 844x390. It measures the field as text wraps, checks the height limit and focus, and expands the field with both resizing and overlay keyboards. On phones it also folds the title and checks that the editor gains space without losing the draft. The script checks spacing around the controls, the skills picker, horizontal overflow, quoting a selection with **Quote**, and opening a second chat at its newest message after scrolling up in the first.

It needs a server with two sessions, each longer than two screens and with a paragraph in an answer: the first two of **`GET /coddy/sessions`**, or the ids in **`CODDY_SESSIONS`**. A stand that cannot show what a check measures stops with exit status 2 and says why, rather than passing on nothing.

```bash
cd external/ui && npm i --no-save playwright && npx playwright install chromium webkit
```

```bash
CODDY_URL=http://127.0.0.1:18081 npm --prefix external/ui run check:long-prompts
```

**`CODDY_ENGINE=webkit`** runs it in WebKit, which is where a tap on Quote used to do nothing (a cancelled **`pointerdown`** costs a touch its click there). **`CODDY_BROWSER_PATH`** points Chromium at an installed browser. Run it when a change touches the composer's height, the expand control, the Quote button or the jumps of the transcript.

### Checking a long transcript

Whether a long conversation opens at once and scrolls without jumps is a question of layout and time that jsdom cannot answer. **`external/ui/scripts/transcript-window-check.mjs`** answers it against the real binary: it writes a session of 3306 messages (about 9 MB, the size of issue #338) and a short one to a scratch home, serves a scripted OpenAI-compatible model of its own, starts a **`coddy serve`** node with the web UI and a **`coddy serve --swarm`** relay that mounts it, and drives Chromium under CPU throttling (x4 by default). It checks, and prints as a table:

- **opening** at 390 and 1280 px: the first read is the newest page, the newest message is on screen and at the bottom within the budget, no task blocks the page past it, the DOM holds a bounded slice, the heap stays small;
- **scrolling up** through the history: older pages arrive, the row under the reader never moves by more than rounding (also with the engine's own scroll anchoring switched off, which is WebKit's case), frame times, the window stays bounded, no row id repeats; the scroll-to-bottom button then returns to the newest message and older pages are read again on the next scroll up, having been let go;
- **the phone chat** at 390 px, where `#messages` scrolls;
- **an edit** of a prompt on an older page names the index the server knows (the rewind is intercepted);
- **a failed read** of the page above waits for **Retry** instead of asking again every frame, and **Retry** reads it;
- **a question the model asks** stays mounted, with the answer picked, while the reader goes far up the history and back;
- **a short session** is read whole and every row is reachable;
- **two browsers** on one session: one reads far up while the other runs a turn and then rewinds it, and the reader follows both without a whole read;
- **a swarm relay**: the same reads through the relay's mount.

```bash
make build TAGS="http ui swarm"
npm --prefix external/ui i --no-save playwright && npx --prefix external/ui playwright install chromium
CODDY_BIN=build/coddy npm --prefix external/ui run check:transcript
```

**`CODDY_CPU_THROTTLE`** sets the slowdown (**`1`** turns it off), **`CODDY_BUDGET_SCALE`** multiplies the time budgets for a slow machine, **`CODDY_SCENARIOS`** runs some of the scenarios (**`open`**, **`scroll`**, **`phone`**, **`edit`**, **`retry`**, **`prompt`**, **`short`**, **`two-browsers`**, **`swarm`**), **`CODDY_ENGINE=webkit`** runs them in WebKit (without the throttling, long task and heap readings, which are Chromium's), **`CODDY_BROWSER_PATH`** points at an installed Chromium and **`CODDY_E2E_KEEP=1`** leaves the stand running. CI runs it at full speed in the **`Surface end-to-end tests`** job. Run it when a change touches the transcript window, the messages or tool-calls routes, or what a transcript row renders.

### Checking the message queue through a swarm relay

Whether a queued message reaches the model in the right mode, and whether every browser sees it, is a question for the real binary with a turn genuinely running. **`external/ui/scripts/queue-modes-check.mjs`** answers it: it serves a scripted OpenAI-compatible model that keeps its opening answers open until the script releases them, starts a **`coddy serve`** node with no **`agent.queue_mode`** and a **`coddy serve --swarm`** relay that mounts it, and drives Chromium through the relay's mount while a second browser watches the same session on the node directly. It checks:

- **the first-use question** appears for the first message written during a turn, and its answer is saved as **`agent.queue_mode`** in the node's **`config.yaml`** through the relay;
- **Tab** queues the other mode with an image, the queue names the image and never carries its bytes, and the other browser sees both rows;
- **a mode switch** (PATCH) and **taking a message back** (its text and image return to the draft) work through the relay;
- **after the answer** the model reads the steer message, then the deferred one as a prompt of its own with its image, and the live transcript shows the deferred message above its answer;
- **the image loads through the relay**: its thumbnail after the turn and after a reload, the original in the lightbox, with no asset asked of the relay's own origin and no URL carrying the token;
- **Stop** keeps an after-turn message waiting without starting it, and it runs after the next answer;
- **Settings → ReAct loop** shows the saved mode.

```bash
make build TAGS="http ui swarm"
npm --prefix external/ui i --no-save playwright && npx --prefix external/ui playwright install chromium
CODDY_BIN=build/coddy npm --prefix external/ui run check:queue
```

**`CODDY_SHOTS_DIR`** also takes the screenshots of [Message queue](../features/message-queue.md) on a second node reached directly, **`CODDY_BROWSER_PATH`** points at an installed Chromium, **`CODDY_PORT_BASE`** moves its four ports and **`CODDY_E2E_KEEP=1`** leaves the stand running. CI runs it in the **`Surface end-to-end tests`** job, after the transcript check.

### Checking the views of a chat through a swarm relay

The view buttons, the dock and the Files window are checked against the real binary by
**`external/ui/scripts/files-check.mjs`**: it serves a scripted model whose first
answer writes a file through the `write` tool, starts a **`coddy serve`** node that
asks for a bearer token and a **`coddy serve --swarm`** relay that mounts it with its
own client token, and drives a browser through the relay's mount only. It checks:

- **the desktop header** shows Terminal and Tasks, with no Edits button. The folder above the composer opens Files instead of a second button in the header. The pressed view is brighter without using the accent, and a second press puts it away;
- **the plate over the composer** names the repository and the branch, is joined to
  the top of the composer card with the same left and right edges, carries git's count
  at its right edge with no outline, and lightens the count's background on hover; a
  chat in a clean folder has the plate without a count;
- **the edits window** opens from the count, with the file the turn wrote and its
  address, and Escape puts it away; **the dock** shows the background tasks, with no
  tab strip anywhere; every icon beside a word sits on the middle of its lowercase
  letters, at every width;
- **discarding** a file from the edits window asks first, goes through the relay, and
  with nothing left the window says the folder is clean and the count leaves the
  plate;
- **the Files window** opens over the chat with the filter focused, lists folders
  first, finds a file three folders down by name, opens files as tabs with nothing over
  the file, shows a README as its source with no picture loaded, loads a picture of the
  workspace through the relay, expands over the rail, closes
  on Escape, opens and closes on `Ctrl+Shift+F` with its tabs kept, and opens a
  mention of the conversation at its line;
- **the kinds the window draws**: a comment over three lines is coloured on each; an
  SVG opens as a picture read through the relay, its script never runs and the beacon
  it names is never fetched, and **Preview** turned off shows its source; an HTML file
  opens as its source, **Preview** draws it in a frame with `sandbox=""` that fills the
  file's place, its own style applies, its script never runs and nothing it names is
  fetched; a PDF opens in the browser's own viewer from a `blob:` address, in a frame
  with no sandbox (the run takes the full Chromium for this, since the headless shell
  has no PDF viewer, and checks the download notice instead where it has none);
- **a sound plays through the relay** from its signed address alone, the address
  answers a range with no header, a forged one is refused by the node, and
  **Download** saves the file under its name;
- **on a phone** the window fits the screen, shows a file opened by its address
  without the tree, Files and Tasks are 40 px squares beside the title, an icon and a dot,
  and the plate stays joined to the composer card with the count at its right edge;
- **from another origin** (the node's own web UI with the relay as its environment)
  the window reads through the relay, a `HEAD` with `If-None-Match` passes the
  relay's preflight, the `ETag` is readable, and an open file is revalidated;
- **the System tab** of the node through the relay, of the node opened directly and of a
  remote environment chosen in the switcher, each against that server's own
  `GET /coddy/status`, and of a node that stopped: offline with its last-seen time, the
  tab that was open greyed and stale. Every stand runs with its own `HOME` and `TMPDIR`,
  no inherited `CODDY_*` variable and an explicit `--cwd`;
- **session archives**: through a direct Remote connection and through a Swarm relay, one click
  downloads the ZIP. Both dialogs show progress until the server responds. Import opens the new
  session on the intended node with its attachment and model. The Remote scenario also checks
  that selecting a different saved project updates the destination folder;
- **at every tier of the grid** (600 to 1920 px), in English and in Russian, the
  window fits the viewport with the tree beside the file, and the view buttons sit
  beside the title in one row, two squares the height of the top bar's buttons.

```bash
make build TAGS="http ui swarm"
npm --prefix external/ui i --no-save playwright && npx --prefix external/ui playwright install chromium
CODDY_BIN=build/coddy npm --prefix external/ui run check:files
```

**`CODDY_ENGINE=webkit`** runs it in WebKit, **`CODDY_SHOTS_DIR`** also takes the
screenshots of this page on a third node reached directly, **`CODDY_BROWSER_PATH`**
points at an installed Chromium, **`CODDY_PORT_BASE`** moves its four ports and
**`CODDY_E2E_KEEP=1`** leaves the stand running. CI runs it in the
**`Surface end-to-end tests`** job, after the message
queue check.

### Checking the Telegram Mini App

`npm run check:telegram` (`external/ui/scripts/telegram-mini-app-check.mjs`) opens the web UI as a Telegram Mini App with no Telegram. It starts [tgfake](../contributing/tgfake.md) with its scripted model and a real `coddy serve` whose bot talks to the stand, and drives the stand's chat page, which opens the bot's `/app` button in its phone frame. The bot's `admins` name the stand's chat, because the web UI opens only for a bot's admins. It checks the menu button and `/app`; what the Mini App asks of the client (expand, swipes off, the header colour, ready last); an address free of the launch data; the half-open window, entered while the transcript is parked at its newest message (the composer and that message in sight, nothing wider than the page, the chat title still sticky); the mode sheet and the start screen's context sheet inside the visible part; Back; Telegram's light theme; and the sign-in note in a cross-site frame (the stand's page on `localhost`, the web UI on `127.0.0.1`). The `settings` scenario checks the [Settings search](#settings-search) in a context of its own, a 390x844 touch phone created for it, and asserts the touch-only media query before relying on it. It opens Settings, searches `max_turns` and picks the result: the setting is ringed and its box holds the focus, so no keyboard rises. Back from the section leaves the tiles with the query in the field and the results hidden; a tap on the field shows the results again, and Back clears the query and leaves the tiles; Back once more closes Settings. With Settings reopened, the label of the Appearance tile finds the **Theme** block, and nothing finds **Notifications**, since the Mini App draws none. CI does not run this scenario; run it by hand when the search or the Mini App's Back changes. The `system` scenario opens **Settings → System** from its tile at 390 px and checks its four blocks against the stand's own `GET /coddy/status`, with no sideways scroll.

```bash
make build TAGS="http ui gateway"
cd external/ui
npm i --no-save playwright && npx playwright install chromium   # once
CODDY_BIN=../../build/coddy npm run check:telegram
```

`CODDY_BROWSER_PATH` points at an installed Chromium instead of Playwright's download, `CODDY_SCENARIOS` runs some of `bot`, `open`, `half`, `sheets`, `theme`, `signin` and `settings`, `CODDY_SCREENSHOTS` writes the captures this page and the gateway page show, and `CODDY_E2E_KEEP=1` leaves the stand running for a look.

### Checking diagrams and formulas

Whether Mermaid draws, whether the browser decodes the picture, whether KaTeX's fonts arrive and whether a picture fits the transcript are facts of a real engine. **`external/ui/scripts/diagram-check.mjs`** opens **`src/diagram-check.html`**, a stand that mounts an answer with six Mermaid diagrams (a flowchart, a sequence diagram, a mindmap, a Gantt chart, a pie and a class diagram), an SVG, a broken diagram, inline and display formulas and a price from the real components against the real stylesheet, in all nine themes at **360** and **1280px**, and fails when a picture is not drawn or sticks out of the column, the broken diagram does not name its error, a formula is not typeset, KaTeX's font did not load, the price became a formula, the page scrolls sideways, Mermaid and KaTeX were not fetched on demand, or anything was logged as an error.

```bash
cd external/ui && npx vite --port 5247 &
CODDY_UI_URL=http://127.0.0.1:5247 npm --prefix external/ui run check:diagrams
```

The stand also takes **`?theme=<id>`**, **`?lang=ru`** and **`?case=<name>`** (one answer of the stand) for screenshots. **`CODDY_BROWSER_PATH`** and **`CODDY_ENGINE=webkit`** work as in the checks above. It is **not part of `make test`**: run it when a change touches the Markdown renderers, their styles or the build of the chunks.

### Checking the canvas through a swarm relay

The canvas is checked against the real binary by
**`external/ui/scripts/canvas-check.mjs`**: a scripted model puts a shop page of the
workspace on a canvas, edits its script and reads the browser's report, a node that
asks for a bearer token sits behind a relay with its own client token, and the browser
reaches the node through the relay's mount only. It checks that the Files window opens
by itself on the `.canvas` file the page went on, with the **Message Coddy** button at the bottom of the board,
that the page's module script runs in an opaque origin with the parent and the API out
of reach, that a pick in Comment mode enters the draft and expands into the chat prompt on send, that the page's
console error reaches `canvas_inspect`, that an edit reloads only the frame whose files
moved, that the wheel zooms the board without drawing anything on it again and with
the window's blur off, in about one frame of the screen, that a page which navigated
away says so and its old address stops working, that a frame's address opened as a
tab of its own is still sandboxed and refused by an open node, that the window and the
board's controls fit every tier of the grid in English and in Russian, and that an
Obsidian `.canvas` file opened in the window becomes the chat's canvas: its page runs,
its cards, group and edges are drawn, a dragged card and a resized frame move in the
file with the keys Coddy does not know kept, an edit of the file elsewhere shows on the
open board, and Preview shows the file's JSON.

```bash
make build TAGS="http ui swarm"
cd external/ui && npm i --no-save playwright
CODDY_BROWSER_PATH=/usr/bin/chromium npm run check:canvas
```

**`CODDY_SHOTS_DIR`** writes the screenshots of this page and of the canvas guide, and
**`CODDY_ENGINE=webkit`** runs it in WebKit. It is **not part of `make test`**: run it
when a change touches `external/ui/src/ui/canvas/`, `internal/canvas`, the canvas routes
or the relay's mount.

### Checking the transcript at every width of the grid

A row wider than the transcript scrolls the whole page sideways on the stacked shell, and whether a row fits is a layout fact jsdom cannot answer. **`external/ui/scripts/phone-overflow-check.mjs`** measures it in a real engine at the verification widths of the grid (**360**, **375**, **393**, **430**, **599**, **600**, **834**, **1199**, **1280px**) in both shipped languages, after the fonts have loaded and the rows' animations have ended: the page must not scroll sideways, nothing may stick out of **`.messages-inner`** except inside a box the reader can scroll sideways (a table, a code block; a box that only clips excuses nothing), every tool row keeps its duration inside the row and its target, marker and duration on one line, no target is narrower than its first 24px, the line range of a **`read`** of part of a file is shown whole however long its path, and the rows with a short label keep one line at every width. It exits non-zero on any of them.

The script ends with one check that is not about width. On an emulated iPhone it takes **`navigator.clipboard`** away from the page, as a page served over plain HTTP from another machine lacks it, and taps the copy control of the code block and of the user message. The page starts scrolled and the control starts focused. A tap at the centre of each control has to reach the control itself. The check fails unless each control puts its whole text where a paste into a field finds it, copies it from a selection of that text in a read-only text area at 16px or more, and leaves no text area behind and the focus, the scroll position and the zoom as the tap found them. The code block must say **Copied**. Playwright's WebKit runs on a Mac, not on iOS, so the check cannot see how iOS selects text or zooms into a field.

It drives **`src/phone-overflow-check.html`**, a stand that mounts the rows that used to overflow - tool rows named after MCP tools (one answering with a JSON document that carries an unbroken token, failed ones with long durations), a long command, a built-in tool whose output is one unbroken line, an answer with a table, a code block, a long link and a long identifier, a user message of one unbroken word - from the real components against the real stylesheet, in a column with the chat's margins and its 920px desktop stripe, every tool row open, so it needs a **`vite`** dev server and no backend.

```bash
cd external/ui && npx vite --port 5241 &
CODDY_UI_URL=http://127.0.0.1:5241 npm --prefix external/ui run check:overflow
```

The Playwright install is the one of the chevron check above. **`CODDY_BROWSER_PATH`** points the script at an installed browser (**`/usr/bin/chromium`**) instead of the one Playwright downloads, and **`CODDY_ENGINE=webkit`** runs it in WebKit. It is **not part of `make test`**: run it when a change touches the transcript's rows, the Markdown styles or the grid.

### Checking the shared file cards

The card of a shared file clips what overflows it (its thumbnail to its corners), so its actions menu is rendered into the document and placed from **⋮** (**`DESIGN.md`**, *Shared file cards*); while the menu was inside the card, a click on **⋮** drew nothing. Whether a menu can be seen and reached, and where a mark lands, are layout facts jsdom cannot answer. **`external/ui/scripts/artifact-card-check.mjs`** measures them in a real engine, in a wide and a narrow desktop window and on emulated phones (touch, no hover) of **390**, **360** and **320px** held upright and **844** and **568px** on their side, in both shipped languages: every card is its design size, **⋮** is level with the extension badge and mirrors it across the card, its dots are centred in it, it shows under the pointer and always on a touch screen, a click or a tap opens one menu inside the window whose every item answers the pointer at its centre and none is cut off, the menu takes the focus, a second press, a press elsewhere and **Escape** (which hands the focus back to **⋮**) close it, a right click opens it, near the bottom of the window it opens upward, it follows its card through a scroll and closes once the card has left the window or a layer covers **⋮** (as the chat's sticky title and the docked composer do), a window shorter than the menu keeps it inside and scrolls its items, the copy button under an answer that ends with cards stands only its own margin below them, and the page never scrolls sideways. It exits non-zero on any of them.

It drives **`src/artifact-card-check.html`**, a stand that mounts a row of cards inline in an answer, one under a **`share_file`** row and one ending an answer at the foot of a long page from the real components against the real stylesheet, so it needs a **`vite`** dev server and no backend.

```bash
cd external/ui && npx vite --port 5243 &
CODDY_UI_URL=http://127.0.0.1:5243 npm --prefix external/ui run check:artifacts
```

The Playwright install is the one of the chevron check above. **`CODDY_BROWSER_PATH`** and **`CODDY_ENGINE=webkit`** (or **`firefox`**) work as in the checks above, and **`CODDY_ARTIFACT_TOLERANCE_PX`** raises the **1px** allowance. It is **not part of `make test`**: run it when a change touches the shared file cards, their menu or their styles.

### Checking the simplified mode

The mode of **Settings → Appearance** is a matter of computed styles, which jsdom does not have. **`npm run check:simple`** turns the switch, reloads and changes the theme, then reads every element of the start screen, a transcript, a running turn, the History drawer, Settings and the documentation, in every theme at 1280, 800 and 390 px. It fails on a soft shadow, a blur, a decorative gradient, a mask, a transition, a running animation or a panel the transcript shows through. A selected wallpaper keeps its native image and dimming; it does not restore glass, shadows or interface animation. It starts its own **`coddy serve`** and a scripted model, so it needs no provider.

```bash
make build TAGS="http ui"
CODDY_BIN="$PWD/build/coddy" npm --prefix external/ui run check:simple
```

The Playwright install is the one of the chevron check above. **`CODDY_BROWSER_PATH`** works as in the checks above, and **`CODDY_SHOTS_DIR`** writes the screenshots of the run there.

**`npm run bench:simple`** measures what the mode saves: it runs the same scenes with the mode off and on and reports the frame rate, the long frames and the browser's CPU time, on all cores and on one.

## UI test scenarios

These scenarios are intended to be automated via Playwright against the Vite dev server.

- Desktop navigation has no width toggle
  - Given viewport width is 1200-1919px
  - When the app loads
  - Then `data-testid="nav-history"` is visible
  - And no `.rail-toggle-width` is present

- Escape closes the screen the rail opened
  - Given a chat is open at `#/s/<sessionId>`
  - When the user opens **Docs**, **Settings**, **History** or **Scheduler** from the rail and presses Escape
  - Then the screen closes and the address is `#/s/<sessionId>` again
  - When a row of **Settings** is open (`#/settings/models?id=<model>`) and the user presses Escape
  - Then the row's form goes back to the list, and the next Escape closes Settings
  - When the documentation search has text and the user presses Escape in it
  - Then the search is cleared and the reader stays; the next Escape closes it

- Sessions are drawer only
  - Given any desktop viewport
  - When the app loads
  - Then `data-testid="sessions"` is not visible
  - When user clicks `data-testid="nav-history"`
  - Then `data-testid="sessions"` becomes visible
  - When user clicks `data-testid="sessions-close"`
  - Then the sessions drawer is hidden

- Mobile uses top bar and single line brand
  - Given viewport width is at most 1199px
  - When the app loads
  - Then the nav width toggle is not present
  - And the nav rail height is 78px
  - And sessions can still be opened from **History** in the top bar

- A phone fits the start screen and the chat
  - Given viewport width is 360, 390 or 430px
  - When the start screen loads, and again in a chat
  - Then `document.documentElement.scrollWidth` equals `clientWidth`
  - And the `#btn-send` rect intersects no visible part of a `.composer-tab`
  - And the `.rail-brand` rect intersects no top bar icon
  - And every top bar icon lies inside the pill; More lists Dashboard, Scheduler and Docs when available
  - And `textarea#composer` computes to 16px
  - When the viewport is 768 or 1280px
  - Then the composer rows wrap and the top bar looks as before the phone block

- Enter follows the input device
  - Given a desktop browser window 390px wide
  - When the user types a draft and presses Enter
  - Then the draft is sent
  - When the user presses Ctrl+Enter in the middle of a draft
  - Then a newline appears at the caret and nothing is sent
  - Given a touch-only device (Playwright context with `isMobile` and `hasTouch`)
  - When the user presses Return
  - Then a newline is inserted, and the Send button sends

- Tool calls survive restart
  - Given a session has tool calls executed
  - When the user reloads the page
  - Then tool call cards are visible in the transcript
  - And expanding a tool card shows its preview with the output joined under it, or the tool's structured card, without approval buttons
  - And if the server marked the preview truncated, **More…** then **Less** behave as in the table above; if not truncated, there is no overflow-toggle row and no **`tool-result-viewport--tall`** on the result panel

- Tool result truncation (Playwright MCP)
  - Given a persisted session whose tool output on disk exceeds the preview line cap
  - When the user opens the tool card and clicks **More…**
  - Then the button becomes **Less**, full lines are available inside the same max-height scrollable panel, and **`.tool-result-viewport--scroll`** has **`scrollHeight`** greater than **`clientHeight`**
  - When the user clicks **Less**
  - Then the preview shows the capped text ending in **`...`**, **`overflow-y`** is hidden on **`.tool-result-viewport--clip`**, and **More…** appears again

- Context usage survives restart
  - Given a session has a saved context breakdown
  - When the user reloads the page
  - Then the context ring's tooltip shows the saved window usage and maximum

- Memory subagent in the Tasks panel (Playwright MCP)
  - Given **`memory.enable: true`** on the **`coddy serve`** process and at least one Markdown file under global or workspace memory so recall can run
  - When the model delegates to the memory subagent through **`spawn_agent`** with **`agent: "memory"`**
  - Then the Tasks panel shows an ordinary agent task tagged **memory**, the Tasks button counts it, and its card opens the child transcript
  - When the user opens the Tasks panel
  - Then a task labelled **`memory: <first line of the message>`** carries the **memory** tag (**`bgtask-tag-<id>`**), its card offers **Show transcript** to the child session without being opened, and its open card shows the child's log ending with **`=== subagent report ===`** and the delivery line

For Playwright MCP against a live gateway, start **`make build TAGS="http ui memory"`** then **`./build/coddy serve`** with a disposable **`--home`** so config can enable memory; open **`http://127.0.0.1:<port>/`**, navigate to a session, send a prompt, open the Tasks panel and assert the **memory** badge on the run's row.

### Provider client identity

Open an OpenAI-compatible or Anthropic-compatible provider in **Settings → LLM providers**
and expand **Advanced settings**. **User-Agent** offers the protocol SDK identity
(`OpenAI/Go` or `Anthropic/Go`, the default) and **Coddy/version**. The latter sends
`Coddy/<running version>` for blocking and streaming requests and model discovery.
The model list uses the unsaved choice; save the provider to apply it to new model calls.
Other provider types hide the selector.

![OpenAI-compatible provider User-Agent selector](../assets/web-ui/provider-user-agent-openai-dark-1280.png)

*The OpenAI-compatible provider with Coddy selected.*

![Anthropic-compatible provider User-Agent selector](../assets/web-ui/provider-user-agent-anthropic-dark-1280.png)

*The Anthropic-compatible provider offers its own SDK identity by default.*

## Anthropic prompt cache

In **LLM providers**, open an Anthropic provider and expand **Advanced settings**. **Prompt cache TTL** defaults to **5 minutes**. Choose **1 hour** to reuse the same prefix across longer pauses. A one-hour write costs more than a five-minute write. See [Estimated cost and export](../features/statistics.md#estimated-cost-and-export).

![Prompt cache TTL in the Anthropic provider settings](../assets/web-ui/anthropic-cache-hour-dark-1280.png)

*The provider requests a one-hour cache entry for both the system prompt and the conversation prefix.*

## Service tier

The selector is available for Codex and for OpenAI providers using the official `https://api.openai.com/v1` API base (with or without a trailing slash), not compatible endpoints such as Ollama. With an empty `api_base`, `OPENAI_BASE_URL` applies when set; otherwise the official endpoint is used. A forward `proxy` does not change this decision.

![Service tier](../assets/service-tier/service-tier-dark.png)
![Service tier](../assets/service-tier/service-tier-light.png)
![Service tier](../assets/service-tier/service-tier-narrow.png)

For supported models, the composer shows **Service tier** beside the model controls.
Choose **Standard**, **Fast**, **Ultrafast**, or **Flex** from the options the server offers.
An unset session shows one selected Standard item and omits the parameter; there is no separate Auto item.
Explicitly selecting Standard sends `default`, including after Fast.
`gpt-6.2-sol` and `gpt-6.2-astra` offer only Standard and Fast.
The menu shows your selection, which can differ from the tier the provider actually uses.
Another client of the same session receives the change.
A change during a turn applies to the next turn.

The browser remembers your last selection for new chats.
An existing chat keeps its saved selection.
A model that does not offer the remembered value leaves the session unset and shows Standard.
Opening a chat or receiving another client's change does not replace the browser preference.
