# Console TUI design

This contract applies to `external/cli/`. Use the [design index](../../DESIGN.md) for other surfaces.

## Layout and input

- Preserve the console's top-to-bottom order: header and session context, transcript, input, and footer. Use terminal cell widths for wrapping and clipping rather than browser breakpoints.
- Keep transcript states distinguishable: user messages have a full-width background, thinking is dim and collapsible, and tool rows show their outcome and a bounded preview.
- A tool call is preparing while its arguments stream and executing once they complete. The status line says so: "Preparing a command" / "Preparing an automation task" / "Preparing a tool call" ("Generating file arguments" for the file-writing tools) while pending, the executing verb of `statusVerbForTool` from the in_progress update on. The preparing phrases are localized into the terminal's documentation language; the rest of the console reads English.
- While the arguments of a non-writing tool stream, the box shows the human-readable snapshot of them (`input_preview` of the `toolInputProgress` meta: the partial task title, command, query or path), dim, replaced wholesale by each frame and dropped when the call leaves pending. A writing tool keeps its own draft row instead. The snapshot is display-only: the completed argument JSON still arrives with the in_progress update.
- For a local or SSH command, preview server, subagent or automation script, use the optional `description` as a short title. Keep the actual input in the box, bounded when collapsed. `ctrl+o` shows the full input. In `/tasks`, a preview server keeps its saved title; open it to see its URL and directory.
- Before changing shortcuts or focus behavior, check [Commands and keys](../../docs/surfaces/console.md#commands-and-keys). The [Visual model](../../docs/surfaces/console.md#visual-model) describes the full layout, status lines, and rendering details.

## Rendering and dialogs

- The same backing slice and length returned from `Render` means unchanged. Stable components must not return fresh equal slices.
- Never mutate component-owned rendered slices during frame decoration. Invalidate or release caches on Clear, child removal, width changes, and zero-child transitions; test A -> A -> B at terminal output.
- Only the question modal uses `DescriptionBelow`; other selectors keep the default layout. Completed question tools render question and answer pairs through `questionReadout`, not raw JSON.

## Session archives

- `/export team.zip` and `/export zip [path]` write a ZIP on the console client. `/import team.zip` appends to the active chat and refreshes the transcript in place without starting a turn. Escape cancels an archive operation; the console keeps its current session until it finishes.
- `/import team.zip --project Orbit` restores a separate chat. The destination can be a saved project name or a folder relative to the active session on the host. A successful restore prints the new ID and `/resume <id>` without switching chats. Quote paths and project names containing spaces.
- Relative ZIP paths use the active session folder in the in-process console and the client launch folder with `--remote`. Completion offers ZIP paths on the client, plus saved project names and destination folders in the in-process console. With `--remote`, type the destination manually; the console never looks up remote folders on the client.
- `coddy cli --session-id <id>` reopens the saved folder and bindings when no CWD or workspace-group override was requested. The launch folder is the default for a new ID only.

## Verification

Use terminal-output assertions for repaint regressions. Run `go test -tags=cli ./external/cli/...` for focused coverage. See the [console test guide](../../docs/surfaces/console.md#testing) for the BDD harness and real-PTY checks.
