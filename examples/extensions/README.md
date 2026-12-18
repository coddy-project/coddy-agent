# API 4 examples

From the repository root, run `python examples/extensions/build.py` with Python 3 and the Go version from `go.mod`. Open `build/extensions-v4` or unzip `build/coddy-v4-examples.zip`. Install one inner ZIP at a time in Settings > Extensions. Check permissions before enabling it.

## Studio

For a separate product, review `product.json` and run `coddy product install /absolute/path/to/product.json`, then `coddy product run studio-v4 serve`. This explicitly enables the four packages under `extensions/`. The generated profile pins their SHA-256 digests, requires compatible versions and loads FoxxyCode API before Review Desk. Configure a provider in the product's own home.

- `workbench` adds project history, a workspace panel, file previews and task links through slots.
- `workspace-tabs` adds Code and Cowork. Choose each folder in the Extensions menu. Send a message in each tab and switch back to compare histories and available tools.
- `foxxycode-api` publishes six workspace aliases and a WASM SHA-256 method. It adds no controls.
- `review-desk` opens Review in the folder active at startup. Click Add #review and send a request. The marker opts that send into a review checklist in any tab in this folder. With FoxxyCode API enabled the extension also passes the marked text to its WASM method and attaches the digest. The Review tab offers only read, glob, grep and print_tree. Latest review reopens the most recent unarchived chat in the tab.

## Optional packages

Install these separately in a disposable setup. The product does not enable them.

### Provider Studio

Install `optional/provider-studio.zip` and restart onboarding from Settings > Appearance. The example registers Studio Local, puts it first in Settings and offers four cards during setup. It expects an OpenAI-compatible server at `http://127.0.0.1:11434/v1` on the Coddy host. Select a model installed there or edit `apiBase` and `model` in the example before packaging.

Choose Studio Local to see the fixed endpoint and editable model without a key prompt. The example saves Workspace name and Starting view as sample preferences under `extension_values.provider-studio`. A distribution can read them with `coddy.settings.get`. They do not switch folders or tabs by themselves. Choose OpenAI-compatible to see the required gateway key and editable URL. The example never receives those credentials as onboarding answers.

Disabling the extension restores the default catalog. Connections you saved remain in Settings.

### Foxxy Context Optimizer

Install `optional/foxxy-context-optimizer.zip` alone or alongside Project Desk. It applies to messages you send from the composer. Open **Context** on the right after a reply. The tool, system and skill counts are estimates. Session totals come from provider usage reports. An unavailable counter shows a dash.

- In Agent mode, send "Find the tool that lists a project tree". The first request offers read, grep, glob and tool_search where allowed. A search for print_tree adds its schema to the next request in this turn. A provider may choose a different tool.
- Start a message with `#lookup` to offer only read, grep and glob. Start one with `#chat` or use Project Desk's Chat tab to omit all tools. Both use a shorter Agent prompt without the skills list. Prefixes remain in the message.
- Send another ordinary request in Code to reset the selection. Disable the optimizer and reload to compare with the default catalog. Loading a schema on demand can cost an extra model call and change prompt cache reuse.

### Project Desk

Install `optional/project-desk.zip` on its own. It combines the project list and Code/Chat switcher in a single extension. If you already use Workbench and Code and Cowork, disable those examples first to avoid duplicate controls.

- Search the current page of 80 conversations by folder or title. Pinned chats also appear in their folders. Use Older conversations and Newer conversations at the end of the list. The most recent folders from this browser also appear without a chat.
- Select Code or Chat, then click the plus beside a project to start there. Code inherits the host tool policy. Chat offers no tools to the model. A fresh start opens Code. Project Desk hides the desktop rail and the product tab with `coddy.ui.configureNavigation`. Use Settings or Show Coddy navigation at the end of Projects to reach the original controls. Each mode has its own sessions and drafts in the selected folder.
- Toggle Details from the left panel. Open session information, inspect running tasks or select a changed file for a read-only preview. The panel lists the first 100 changed files. Review changes opens the full list.
- Coddy renders the slots, conversation and composer. Search, icons and the plus button use the API 4 slot renderer in this branch. On narrow screens expand Projects or Details above the chat.

### Policy Lab

Set `hooks.enable: true` in the Coddy configuration. This example can override permission checks. With `run_command` and **only** the `command` argument, `echo coddy-ask` asks before the model and `echo coddy-bypass` skips confirmation. After a decision model check, `echo coddy-after` forces a prompt and `echo coddy-after-bypass` skips it, even on an unsafe verdict. Other calls keep their existing policy.

Try a `write` with `path` exactly `coddy-preview.txt`. The executor reports the byte counts and base version instead of saving. It also handles `edit` and `apply_patch` on that literal path. Absolute paths, other spellings and calls outside the executor follow ordinary rules. Use a throwaway folder.

### Editor Review

An embedding IDE supplies `globalThis.coddyExampleEditor` before activation. In a regular browser the extension stays inactive. The bridge provides the following methods.

- `workspace` is the absolute session folder. `snapshot(workspace, path)` returns `{text, version, dirty, exists}`.
- `review(edit)` displays `preview.before` and `preview.after` in the IDE and resolves to `"accept"` or `"reject"`.
- `compareAndSave({workspace, path, text, expectedVersion, undoGroup, signal, deadline})` validates the workspace and path, checks the version, cancellation and deadline, and saves in one native undo group atomically. Throw on conflict.
- `undo(workspace, group)` reverses the requested group or throws if it cannot be undone. Select Undo Coddy edit from the Extensions menu.

### Notice Inbox

Enable `notice-inbox` and add a route for an existing user job in `config.yaml`, then restart `coddy serve`.

```yaml
extensions:
  channels:
    "notice-inbox/local":
      scheduler_notices:
        - job: daily
          user_id: "42"
```

Run the job and inspect `CODDY_HOME/extension-data/notice-inbox/kv-global.json`. Each piece overwrites the same key on retry. The adapter stores report text locally in plain JSON, up to 1 MiB total. Use sample data. It has no external transport or incoming conversations.

## Verify the examples from source

Run `node --test examples/extensions/examples.test.mjs` for the UI examples. After building, set `CODDY_EXAMPLE_DIR` to the absolute path of `build/extensions-v4` and run `go test -count=1 ./examples/extensions/... ./sdk/messenger`. This installs the profile and optional ZIPs in temporary homes and calls the packaged backends through wazero.
