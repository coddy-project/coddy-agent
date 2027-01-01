# Session export (`/export`)

The built-in `/export` command writes the current conversation to a file inside the session workspace. It runs the way `/compact` and `/plugin` do: deterministically, without a model turn, on every prompt surface (the console TUI, ACP editors, the web UI composer, `POST /v1/responses`). The command follows qwen-code's `/export`; the trimming options follow the export dialog of OpenCode-based tools such as Kilo Code.

## Transfer a session archive

Use a full session archive to resume a chat on another Coddy server or restore a saved copy. `/export` and `coddy sessions export` still write transcripts with the same defaults and options. Coddy cannot restore transcripts or support reports.

1. In **History**, open the saved chat row's **⋮** menu and choose **Export**. If the chat is busy, wait for the turn and background tasks to finish. Check the preview and click **Export** once. The button animates while export is in progress. Coddy starts the download automatically and closes the preview when it hands off the archive. For a large export, the browser may open a file picker so Coddy can write the ZIP to the selected file as it downloads.
2. On the destination server, open **History** and select **Group by → Folder**. Click **⋮** immediately to the left of **+**, or right-click the destination folder heading, and choose **Import session**. The dialog fills in the full folder path and defaults to **No project**. If you choose a saved project, Coddy fills in its primary folder from the receiving server. If Coddy cannot find the project folder, enter its absolute path for the server to verify. Selecting **No project** again restores the original folder. Check the destination node before selecting the ZIP: selecting the file uploads it to that node for preview.
3. Check the destination folder and model. Coddy selects the archived model by name if it is available, or the receiving server's default chat model otherwise. You can choose a different model. Destination controls and unavailable-model notices stay visible regardless of **Details**. Click **Import** to create a separate copy with new session IDs. After import, Coddy closes **History** and opens the new chat. Import does not start a model turn or restart tasks. To continue, send a message in the imported chat.

To import into a saved project, choose **Import session** from its **⋮** menu. Coddy selects that project and looks up its primary folder. If History is empty or the destination has no heading, open the History filter menu and choose **Import project**. Select the session archive and preview it to open the existing session import dialog. You can also use [the HTTP import endpoint](../reference/http-api.md#portable-session-archives) to send the raw ZIP with an optional project ID. For project and source archives, see [Projects](workspace-groups.md).

Both previews show the chat title, any tags, and the date and time of the last update. **Details** starts collapsed and holds the node, original folder, model, file count, size, exclusions, and dependencies. Export **Details** also includes a privacy note.

![Export preview with tags and Details collapsed](../assets/session-export/export-preview-dark-1280.png)

*The export preview opens with Details collapsed.*

![Archive import preview with the destination folder and model](../assets/session-export/import-preview-dark-1280.png)

*Check the destination folder and model before restoring the session.*

The diagram shows the web UI restore flow.

![Session archive transfer from source chat to preview and restore on the destination server](../assets/diagrams/session-archive.png)

### Shell and console archives

In a shell, export a stored session and restore a separate copy. Quote paths and project names containing spaces.

```bash
coddy sessions export sess_123 --format zip --out "team archive.zip"
coddy sessions import "team archive.zip" -p "My Project"
coddy sessions import --project "My Project" "team archive.zip"
coddy sessions import "team archive.zip" --project ./Orbit
```

ZIP export requires `--out`. If you omit `--format`, Coddy infers ZIP from a `.zip` output extension. Export does not overwrite existing files. ZIP cannot use `--no-tools` or `--no-thinking`. The command reports the entry count. CLI import creates a separate session without starting a model turn. It reports the destination and entry count, then prints a `coddy cli --session-id ...` command. Coddy selects the archived model if available, then the configured default chat model, then the first available chat model. Without `--project`, the destination is the terminal's current directory. `--sessions-dir` sets the folder for storing session bundles.

In the interactive console, use these commands in the current chat.

```text
/export zip "team archive.zip"
/export "team archive.zip"
/import "team archive.zip"
/import "team archive.zip" -p "My Project"
/import --project "My Project" "team archive.zip"
/import "team archive.zip" --project ./Orbit
```

`/export zip` without a path writes `coddy-session.zip`. It does not overwrite an existing file. Quote arguments containing spaces. Inside a quoted argument, type the enclosing quote twice to include it in the value. Backslashes are literal. Wait until the session is idle. ZIP operations report the entry count and do not start a model turn. Transcript export is unchanged.

In either interface, you can put `-p` or `--project` with its value before or after the ZIP path. The value names a saved project or an existing folder. A name without a path selects a matching saved project before a same-named folder. Duplicate project names or an unavailable project folder cause an error. For an older project, Coddy also checks saved session history. Use `./Orbit` to select the folder without associating it with a project.

In the CLI, relative ZIP and destination paths start at the terminal's current directory. In a local console, a relative ZIP path starts at the active chat's folder. In a remote or attached console, it starts at the console client's current directory. A relative console destination starts at the active chat's folder on the server. The console sends the archive itself to the server, not a file path.

With an explicit project or folder, console `/import` restores a separate session and reports its ID and entry count. To open the session, run the `/resume <id>` command printed by the console. Without a project, `/import` in the interactive console appends the archive contents to the **current chat**. This merge is distinct from CLI and web UI import, which restore separate sessions. The current model, permissions and active plan remain in place. Imported messages appear in the transcript but are not sent to the model during import. They may be part of the context on the next turn. Tools are not re-executed. The current active todo list remains in place, and the imported active todo list is archived. Coddy keeps the text of imported summaries. These summaries do not hide the target chat history. The merge does not adopt the source rewind history or transplant root spending statistics; assets, plans, calls and tasks receive fresh names to avoid collisions.

![Console archive import into the current chat](../assets/session-export/console-import-dark-1280.png)

*Import the contents of a ZIP into the current console chat.*

### Archive format and scope

An archive uses classic ZIP without ZIP64 or comments. The root `manifest.json` identifies the format as `coddy.session`, version `1`, and lists each portable file by relative path, byte size and SHA-256 digest. Coddy rejects unsupported archive versions. The payload can include the saved transcript, tool calls and results, uploaded files and artifacts, plans and todos, saved background task logs, and nested subagent sessions. It can carry historical session statistics, but Coddy does not backfill them into the destination server's spending statistics. New turns count as local usage.

The archive covers one root chat. It does not copy files from the primary project folder, worktrees or external folders, or copy server configuration. Recreate any workspace dependencies on the destination. Source paths in the preview are for reference. Runtime state, permission grants and overrides, locks and provider handles do not carry over. The manifest lists unrecognized files skipped during export under `excluded`.

Coddy checks the manifest, digests and allowed path layout. It rejects unsafe paths, links, unexpected entries and untrusted system-role messages. SHA-256 verifies integrity, not authorship. Import only archives from sources you trust. The ZIP is not encrypted or scrubbed of sensitive content. Prompts, tool logs and attachments may contain credentials or private data.

### Limits

- 10,000 ZIP entries excluding the manifest and 256 sessions including the root and its nested subagents;
- 1 GiB unpacked and 512 MiB per file, with 64 MiB limits for messages, the UI log and the rewind tail;
- 4 MiB for the manifest and other parsed metadata; JSON documents have a limit of 32,768 array elements along with other structural checks.

Without a streaming save picker, the browser falls back to a Blob download capped at 64 MiB. Use the [HTTP API](../reference/http-api.md#portable-session-archives) with `curl` for larger downloads.

## Usage

```text
/export [md|html|json|jsonl] [path] [--no-tools] [--no-thinking]
```

| Command | Result |
|---------|--------|
| `/export` | `coddy-export-<timestamp>.md` in the workspace |
| `/export json` | `coddy-export-<timestamp>.json` in the workspace |
| `/export md chat.md` | `chat.md` |
| `/export chat.html` | `chat.html`; the extension picks the format |
| `/export notes/` | markdown into `notes/`, created when missing |
| `/export md chat.md --no-tools --no-thinking` | the conversation text only |

The reply names the file relative to the workspace and gives its full path. The timestamp is UTC, for example `coddy-export-2026-09-06T12-34-56Z.md`. A generated name is reserved with an exclusive create, so when it is already taken (a second export within the same second, even from another session sharing the workspace) the file gets the next free `-2`, `-3`, ... suffix before the extension. Words after the command are whitespace-separated, so consecutive spaces or tabs inside a path collapse to one space.

### Format

The first word after `/export` is the format when it names one: `md` (or `markdown`), `html`, `json`, `jsonl`. Without it the target's extension decides (`.md`, `.markdown`, `.html`, `.htm`, `.json`, `.jsonl`); an empty target or a directory exports markdown. A bare word that is neither a format nor an existing directory is refused, so `/export yaml` reports the supported formats instead of creating a file called `yaml`.

### Path

- A relative path resolves against the session workspace (the folder shown in the composer's workspace chip or the console footer). An absolute path is accepted when it points inside that workspace.
- An existing directory, a path ending with `/`, or `.` receives the generated file name. Any other path names the file; missing parent directories are created.
- Targets that leave the workspace, through `..` or through a symlink, are refused. Every filesystem step runs through an `os.Root` opened on the workspace: Go refuses a symbolic link that leads outside the root at the time of each operation, so a link that appears between the pre-check and the write is refused as well. Per the `os.Root` contract, filesystem boundaries and bind mounts below the workspace are not checked.
- An explicit name is written to a fresh temporary file that is renamed over the target, so an existing regular file is replaced and never keeps wider permissions. A target that is a directory, a symlink, or any other non-regular file is refused.
- On POSIX systems the file is created with owner-only permissions (`0600`). Windows has no equivalent mode bits: there the file inherits the ACL of its directory.

### Options

- `--no-tools` leaves out tool calls and their results. An assistant row that only called tools disappears with them.
- `--no-thinking` leaves out the model's reasoning.
- Options may appear anywhere after the command. An unknown `--option` is refused with the usage line.

## What the file holds

The export is built before the `/export` row lands in the transcript, so the file holds the conversation up to the command. The command and its reply are appended afterwards like every other built-in; export again to include them.

**Header.** Session id, title (pinned, or derived from the first prompt), workspace path, git branch when the workspace is a checkout, model, time of the first message, export time, message and user-turn counts, and the token totals from the session's `stats.json` when present.

**Entries**, in transcript order:

| Type | Content |
|------|---------|
| `user` | The prompt text, verbatim. Hydrated `@` mentions (`<coddy_attachment>` blocks) and uploaded files are reduced to an attachment list of paths and names; their bodies are not copied, and the gap they leave is closed. |
| `assistant` | Reasoning, text, and tool calls paired with their results by `tool_call_id`; a call that returned a picture (`read` on an image file, an MCP tool's image block, [Images](images.md)) lists it under `pictures` by the copy kept with the session's assets. A copy of a picture or an uploaded file is named where the session's directory is now, even when the directory moved after the file was saved. A row with no text, reasoning, or calls (a cancelled turn) is skipped. |
| `tool_result` | A result whose call is not in the transcript. |
| `compaction_summary` | A summary row inserted by `/compact` or automatic compaction. |
| `plan_document` | A plan document row with its slug, name, and file path. |

## Formats

**Markdown** (`md`): a header list, then `## User` and `## Assistant · <model> · <time>` sections. Reasoning sits in a collapsed `<details>` block, each tool call becomes `### Tool call: <name>` with fenced input (pretty-printed JSON) and result. Fences grow when the content itself holds backticks, so code in tool output stays intact.

**HTML** (`html`): one self-contained page with inline CSS, light and dark palettes through `prefers-color-scheme`, no scripts. Every value is escaped and text is shown in pre-wrapped blocks; markdown in assistant replies is kept verbatim rather than rendered.

**JSON** (`json`): one document.

```json
{
  "version": 1,
  "session": {
    "id": "sess_...", "title": "...", "cwd": "/path", "git_branch": "main", "model": "openai/gpt-5.6-terra",
    "started_at": "2026-09-06T10:00:00Z", "exported_at": "2026-09-06T12:00:00Z",
    "message_count": 8, "user_turns": 3,
    "token_usage": {"input_tokens": 1200, "output_tokens": 300, "total_tokens": 1500}
  },
  "entries": [
    {"type": "user", "created_at": "...", "text": "...", "attachments": [{"path": "README.md", "name": "README.md"}]},
    {"type": "assistant", "created_at": "...", "model": "...", "reasoning": "...", "text": "...",
     "tool_calls": [{"id": "call_1", "name": "read", "input": {"path": "README.md"}, "result": "..."},
                    {"id": "call_2", "name": "read", "input": {"path": "shot.png"}, "result": "...",
                     "pictures": [{"path": "/home/me/.coddy/sessions/<id>/assets/shot-1a2b3c4d5e6f7a8b.png", "name": "shot.png"}]}]},
    {"type": "compaction_summary", "created_at": "...", "model": "...", "text": "..."},
    {"type": "plan_document", "created_at": "...", "text": "...", "plan": {"slug": "...", "name": "...", "path": "..."}}
  ]
}
```

Empty fields are omitted, with one exception: `tool_calls[].result` is present as `""` when the tool returned nothing and absent when the transcript holds no result for the call (a cancelled or still running turn). `tool_calls[].input` is the call's JSON arguments, or a JSON string when the model produced arguments that are not valid JSON. `tool_result` entries carry `tool_call_id` and `text`.

**JSON Lines** (`jsonl`): the first line is the header, `{"type":"session","version":1,...}` with the same fields as `session` above; every following line is one entry.

## From the shell: `coddy sessions export`

The same export is available without a running agent, the way `coddy plugin` twins `/plugin`:

```bash
coddy sessions export <session-id> [--format md|html|json|jsonl] [--out <path>] [--no-tools] [--no-thinking] [--sessions-dir <path>]
```

- `<session-id>` is a folder id from `coddy sessions list`, or a prefix that matches exactly one stored session; an ambiguous prefix lists the candidates.
- The file lands in the current directory by default. `--out` names a file or a directory anywhere (absolute paths included); missing directories are created. The format follows `--format`, else the `--out` extension, else markdown, with the same rules as the chat command.
- `--no-tools` and `--no-thinking` trim the document exactly like the chat options. `--sessions-dir` points at another sessions root.
- The command prints `Session exported to <format>: <full path> (<n> transcript entries)` and exits non-zero on an unknown session, a bad format, or a write failure. Flags may come before or after the id.
- The document is the same as the chat export: the title, model and git branch come from the stored `session.json` and the workspace it names, the token totals from its `stats.json`.

## Where the command is listed

`skills.BuiltinCommands` publishes `export` next to `compact` and `plugin`, so it reaches the ACP `available_commands_update` catalog, `GET /coddy/commands`, the composer's **Commands** group, and a console in `--remote` mode without further wiring.

## Limitations

- The file lands on the machine that runs the agent. For transcript export with `coddy serve` on another host, or the console in `--remote` mode, look for it in the server's workspace; the reply prints the full path.
- The Telegram gateway answers only its own commands (`/clear`, `/help`, `/model`, `/context`, `/resume`, `/start`) and the settings commands (`/agent`, `/plan`, `/ask`, `/reasoning`, `/think`, `/nothink`), and drops other slash commands, so `/export` is unavailable there.
- Subagent sessions never run built-in commands: a child prompt that starts with `/export` is an ordinary task for the child.

## Code

- `internal/session/transcript_export.go`: the document (`BuildExportDocument`), the renderers (`RenderExport`), target resolution (`ResolveExportRequest`, `ResolveExportTarget`), and the guarded write (`WriteExportFile`, `ExportSession`).
- `internal/agent/export_command.go`: parsing and the reply; `Agent.Run` dispatches the command before the ReAct loop.
- `cmd/coddy/sessions.go`: the `coddy sessions export` subcommand (`PrepareExportOutput` maps `--out` onto an output root, `FileStore.ResolveSessionID` accepts a unique id prefix); spec `features/session_export_cli.feature`, harness `cmd/coddy/bdd_sessions_export_test.go`.
- `features/session_export.feature`: the happy-path specification, driven over `POST /v1/responses` by `external/httpserver/bdd_session_export_test.go` (runs under `-tags http`); escapes, symlinks, unknown formats and options are covered by the unit tests next to the code.
