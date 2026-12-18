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
