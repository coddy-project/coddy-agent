# Tools

A [workspace group](../features/workspace-groups.md) with a `read_only` folder restricts the whole parent agent session to the file-reading tools `read`, `glob`, `grep` and `print_tree`, subject to any narrower restrictions.

The built-in tools the model can call, their arguments, permissions and the modes that expose them. Names, argument names and permission flags are taken from the constructors under `internal/tools` and the optional packages; `internal/tools.NewRegistryFor` builds the registry from them, and `internal/agent.ToolSetForMode` in `internal/agent/toolsets.go` decides which definitions each mode sends to the model. Agent mode is unrestricted; plan and ask carry fixed allowlists, and both re-check their list at execution time so a call replayed from history cannot cross it. The reasoning behind the modes is in [Operating modes](../features/modes.md#the-three-modes); how to add a tool is in [Custom tools](../contributing/custom-tools.md).

Enabled API v2 extensions add their `contributes.tools[]` to the same registry and permission gate. Their `modes` list controls access to built-in and custom modes; the mode is checked again at execution time. Structured `display`, `data` and images travel beside the model-readable `content`. See [Extensions API v2](../features/extensions.md#extensions-api-v2).

## Permissions

The Permission column uses the classes the gate in `internal/agent/react.go` applies under the session's permission mode (`ask` until another is chosen, `accept_edits`, `bypass`; see [Security and trust](../operate/security.md#permission-modes-and-prompts)):

- `none`: never prompts;
- `write`: the file-write class - prompts under `ask` unless the path was granted in this session, auto-approved under `bypass` and, inside the workspace, under `accept_edits`;
- `command`: `run_command` - prompts unless the command is covered by `tools.command_allowlist` or a session grant (including the program-wide grants a prompt can store, see [Background tasks](../features/background-tasks.md#permissions)); `bypass` skips the prompt;
- `config`: `config_commit` and `config_rollback` - prompts under `ask` and `accept_edits`, since a commit can start MCP processes and change the permission policy itself; only `bypass` skips it;
- `canvas`: `canvas_edit` uses a separate permission check. Additions to the chat's current board run without asking. In `ask`, editing or removing anything the agent did not add in this turn prompts, including edges a removal would take with it. In `accept_edits`, those edits run without asking but those removals still prompt. Working on another board prompts in either mode, except for additions covered by a session grant for that board. `bypass` skips the standard prompt. A hook can still require approval;
- `http`: `http_request` - prompts under `ask` and `accept_edits` unless the destination is in `tools.http_request.allowlist` or was approved in this session and everything the request carries (local files, a proxy, an unchecked certificate, and under `ask` the file it saves) was approved with it; `bypass` skips it ([HTTP requests](../features/http-requests.md#permissions));
- `always`: tools that set `RequiresPermission` outside those classes - the permission mode does not change them, and only a PreToolUse hook answering `allow` skips the prompt.

## Files

A path handed to a filesystem tool is absolute, relative to the session working directory, or rooted at the current user's home when it starts with `~` (`~/notes.md`), the same expansion an `@` mention uses. The shell form `~user` is not expanded; write that user's absolute path instead.

The browser tool is offered in Agent mode when `browser.enable` is true, in a binary built with the `browser` tag. It reaches the browsers connected to this server, to the server of this machine (under its `browser.serve_remote`) and to the servers of `browser.remotes`.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `browser` | Work in the user's browser through the Coddy for Browser extension: list the connected browsers and the tabs in reach, open, read and act on a tab, move files between a page and the workspace ([Coddy for Browser](../features/browser.md)) | `action`, `browser_id`, `tab_id`, `params`, `path` | always, plus the website approval in the extension | agent |

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `read` | Read a file as text with an optional 1-based line range, or list a directory; text in another encoding (UTF-16, a legacy code page) is converted to UTF-8. For a model with `models[].multimodal: true`, a PNG, JPEG, GIF or WebP file (told by its content) is accepted as a picture when it is valid and within the 32 MiB local image-file limit, a GIF as its first frame with a canvas of at most 16 megapixels; the request-wide picture window and provider wire projections decide what is sent, and the web UI and a Telegram chat show the kept copy too ([Images](../features/images.md)). Any other binary file (a PDF, an archive), and a picture for a model without `multimodal`, is refused with its type and size | `path`, `offset`, `limit`, `recursive`, `show_hidden`, `keep` | none | agent, plan, ask |
| `keep_result` | Pin a page or grep result, or return retained command output as a new result by opaque `command_id`, without rerunning the command or rewriting its earlier preview ([Context compaction](../features/compaction.md#result-eviction)) | `path`, `offset`, `limit`, `pattern`, `command_id` | none | agent, plan, ask |
| `glob` | Find files by glob pattern, newest first, at most 100 paths | `pattern`, `path` | none | agent, plan, ask |
| `grep` | Regular-expression search over file contents | `pattern`, `path`, `glob`, `case_sensitive`, `max_results`, `keep` | none | agent, plan, ask |
| `print_tree` | Print a directory tree like `tree` | `path`, `depth` | none | agent, plan, ask |
| `edit` | Replace an exact text range; line endings are preserved | `path`, `oldString`, `newString`, `replaceAll` | write | agent |
| `write` | Create or overwrite a file; parent directories are created | `path`, `content` | write | agent |
| `apply_patch` | Apply a unified diff or a Codex V4A patch | `path`, `patch` | write | agent |
| `mkdir` | Create a directory; `parents` works like `mkdir -p` | `path`, `parents` | write | agent |
| `rmdir` | Remove an empty directory | `path` | write | agent |
| `touch` | Create an empty file or refresh its modification time | `path`, `create_parents` | write | agent |
| `rm` | Remove a file, or a whole tree with `recursive` | `path`, `recursive` | write | agent |
| `mv` | Move or rename; destination parents are created | `src`, `dst` | write | agent |

`write`, `edit`, `apply_patch` and the copy `mv` makes across disks replace a file atomically: the new content goes into a temporary file in the same folder, which takes the place of the target once it is written and flushed. A write that fails half way (a full disk) leaves the file as it was, and the error the model reads says so. A killed process leaves either the old content or all of the new, and one killed before the rename leaves a temporary file named `<name>.<random>~` beside the file. The new file keeps the permissions of the old one (its mode, its POSIX ACL on Linux, its DACL, its hidden, system and not-indexed attributes and its creation time on Windows), while its owner becomes the user Coddy runs as. A symlink is written through: the link stays and the file it points to changes. A file with several hard links becomes a new file under the name that was written, the other names keep the old content, and the result line says so. A named pipe or a device is written in place, and so is a link to a file that does not exist yet, which has no old content to keep.

## Shell and background tasks

The `background_*` tools are registered only while `tools.background` is enabled (the default), and `preview_server` while `tools.preview_server` is enabled as well. `preview_publish` and `preview_unpublish` are registered only where an operator turned `tools.preview_publish` on, since without an artifact root there is nowhere to publish to. `canvas_show`, `canvas_inspect` and `canvas_edit` are registered while `tools.canvas.enable` is on (the default). The guide is [Background tasks](../features/background-tasks.md#model-facing-surface).

`run_command`, `ssh_run_command`, `preview_server`, `spawn_agent` and `run_evals_tool` accept an optional `description`. The model is instructed to put a short title of 3-5 words in the user's language before the command, path, prompt or code; neither the field nor the word count is required. The title affects display, not execution or `permission_rationale`. Approval prompts and expanded cards retain the exact command. For `run_command`, the title also labels a task started with `background: true` or handed to the pool after a foreground timeout. For `spawn_agent`, it applies to both new runs and `resume`. Reusing a `preview_server` leaves the existing server title unchanged.

![A short task title and the command in the console](../assets/console/tool-title-completed-dark-1280.png)

*The console shows the task title above the command. Press `Ctrl+O` to expand a long command or script.*

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `run_command` | Run a shell command in the workspace through the host shell; optional `cwd` changes the directory for this command only. `background: true` returns a task id and wakes the agent on completion by default where available. A foreground command that outlives its timeout is handed to the pool and also wakes on completion by default; `notify_on_finish: false` disables either wake | `description`, `command`, `cwd`, `permission_rationale`, `timeout_seconds`, `background`, `notify_on_finish`, `expected_seconds` | command | agent, plan |
| `share_file` | Copy one regular, non-symlink file from the workspace into the current persisted session as an immutable downloadable artifact. The copy is content-addressed, capped at 25 MiB (100 MiB per session), and does not enter model prompt content or transcript exports. Paths containing `..` are refused. For a wallpaper proposal, share a raster picture and let the user preview it in chat. It is unavailable to subagents. | `path` | always | agent |
| `wallpaper_set` | At the user's request, preview a wallpaper in the active web chat. Pass either a workspace-relative picture path (`path`) or the name of an image generated in this session (`name`). Workspace pictures are copied to the session under the `share_file` limits. Gallery upload and application require confirmation. Unavailable in subagents and `run_evals_tool`. | `path` or `name` | always | agent |
| `worktree_open` | Move the session into the [worktree](../features/worktrees.md) that holds a branch, or open one for it (new branches start at the fetched default branch of `origin`, or at this checkout's `HEAD` with `base: "head"` or no remotes); with `path` instead, enter an existing worktree, a detached one too, creating and fetching nothing. A `branch` written as `<remote>/<name>` opens the local `<name>` tracking that remote branch. A new worktree gets a copy of the ignored files the main checkout's `.worktreeinclude` names, listed in `included` | `branch` or `path`, `base` | always | agent |
| `worktree_list` | List the worktrees of the session's repository, the main checkout first, with where each stands: branch, last commit, uncommitted and unpushed changes, ahead and behind the default branch, locked or gone, which one is the session's and which other sessions work in each | none | none | agent, plan, ask |
| `git_tool` | Run one [Git operation](#git-operations) in the session folder, with or without the `git` executable | `action`, `paths`, `branch`, `revision`, `message`, `url`, `staged`, `limit`, `offset` | always | agent |
| `git_branch_list` | List local branches in the session repository without changing it | none | none | agent, plan, ask |
| `git_branch_create` | Create a local branch at the session checkout HEAD without switching or overwriting | `branch` | always | agent |
| `worktree_exit` | Move the session from its [worktree](../features/worktrees.md) back to the main checkout. `action` `auto` (the default) removes the worktree and its branch when it holds nothing of its own and keeps it otherwise, saying why in `kept`; `keep` keeps it; `remove` removes it or refuses: removal is refused with uncommitted changes unless `discard_changes` (they are kept as a snapshot under `refs/coddy/worktree-snapshots/`, which `git stash apply --index` brings back), and always on commits no branch, remote branch or tag holds, with initialised submodules or a git repository of its own inside it, for a locked worktree, while another session of this process or a background task works in it, and for a worktree Coddy did not open; the branch goes too only when another branch, a remote branch or a tag holds every commit of it | `action`, `discard_changes` | always | agent |
| `background_list` | List the session's background tasks with status, elapsed time and estimate | none | none | agent, plan |
| `background_output` | Return the captured stdout and stderr of a task | `task_id`, `tail_lines` | none | agent, plan |
| `background_wait` | Wait for a task to finish, bounded by a default and a maximum | `task_id`, `timeout_seconds` | none | agent, plan |
| `background_stop` | Terminate a task and everything it spawned | `task_id` | none | agent, plan |
| `background_reap` | Find and kill processes of this session that outlived the run which started them | none | always | agent |
| `preview_server` | Serve a directory of the project as a static website on a free localhost port and return the address for the user to open; the server is a background task that runs until it is stopped ([Preview server](../features/preview-server.md)) | `description`, `path`, `timeout_seconds` | none | agent |
| `preview_publish` | Copy a directory of the project into the configured artifact root and return the address the deployment's reverse proxy serves it under; `name` republishes at the same address, `ttl_seconds` `0` keeps it until it is unpublished ([Published previews](../features/published-previews.md)) | `path`, `name`, `ttl_seconds` | always | agent |
| `preview_unpublish` | Take a published preview down by its `name` or the `id` in its address; only what this session published | `name`, `id` | none | agent |
| `canvas_show` | Put an HTML page of the workspace on a canvas, a `.canvas` file (JSON Canvas, Obsidian's format) the web UI opens in its Files window, as a live frame at a device size or a custom one, or point a frame at it; without `file` the page goes on the chat's canvas or a new `canvas/<folder>.canvas`, and a `.canvas` file as `path` makes that file the chat's canvas ([Canvas](../features/canvas.md)) | `path`, `file`, `title`, `device`, `width`, `height`, `root`, `frame` | none | agent |
| `canvas_inspect` | Read what the browser running a canvas frame reported: loaded or not, its title, console errors and warnings, uncaught exceptions; waits for a report on the current files; `file` names the canvas, default the chat's | `file`, `frame`, `wait_seconds` | none | agent |
| `canvas_edit` | Apply a batch of node and edge operations to an existing `.canvas` board in one write. Use `canvas_show` to add a live page. Undo does not restore a removed frame or its attached edges ([Canvas](../features/canvas.md)). | `file`, `ops` | canvas | agent |
| `ssh_run_command` | Run a foreground command on a remote host over SSH, using the agent socket and then key files ([Configuration](../getting-started/configuration.md#ssh-remote-execution)) | `description`, `host`, `command`, `port`, `timeout_seconds`, `permission_rationale` | always | agent |

On Bash hosts, `run_command` reads the exported environment from a fresh interactive Bash before every foreground or background command. The probe runs without a controlling terminal, even when Coddy starts from a terminal. Changes to `~/.bashrc`, such as `nvm` updating `PATH`, therefore apply without restarting Coddy. `ssh_run_command` uses the same fresh environment to locate `SSH_AUTH_SOCK` before it tries key files. If Bash is unavailable, its startup files fail, or the one-second environment probe expires, Coddy falls back to the environment of its own process. The requested command itself still runs non-interactively; startup-file aliases and functions are not imported into it.

## Git operations

`git_tool` runs one action per call in Agent mode. Coddy uses the system `git` when it can find it and go-git otherwise. A failed operation does not switch backends. Use `worktree_open` and `worktree_exit` to move the session between checkouts.

- Inspect the checkout with `status`, `diff`, `log`, `show`, `branches`, `refs`, `tags`, `remotes` (names only) or `worktrees`. `log` takes `offset` and `limit` (default 20, maximum 100). `show` accepts `HEAD` or a full commit ID in `revision`.
- `init` starts a repository on `main` unless you pass another `branch`. `clone` needs an empty session folder and a `url`. `branch_create` creates a local branch at `HEAD` without switching. `switch` selects an existing local branch in a clean checkout. `tag_create` takes a new tag name in `revision` and makes a lightweight tag at `HEAD`.
- `add` and `unstage` take up to 100 literal file paths relative to the session folder. For example, `{"action":"add","paths":["src/main.go"]}` stages one file. Check `{"action":"diff","staged":true}` before `commit` with a `message`. The commit includes the entire index, even files staged earlier.
- `fetch`, `pull` and `push` take one `branch` and the exact `url` of `origin`. Use HTTPS without credentials, `ssh://git@host/path` or an absolute path to a local bare repository. `pull` and `push` require the current branch. `merge` takes a local `branch`. `pull` and `merge` only fast-forward a clean checkout.

Run `switch`, `commit`, `merge`, `fetch`, `pull` and `push` from the checkout root. The tool accepts no shell commands, extra Git flags or force option. If the operation requires hooks, file filters or signing, follow the repository's normal workflow instead. If moving the clone into the session folder fails, Coddy reports where it kept the files.

![Confirm staging a file in Git](../assets/git-tool-approval-dark-1280.png)

*In Ask first mode, Coddy shows which file `git_tool` will stage before you approve `add`.*

## Web

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `websearch` | Search several engines at once and merge the results, reporting each engine's outcome | `query`, `page`, `max_results`, `site` | none | agent, plan, ask |
| `webfetch` | Download a public page and return its main text as Markdown; private networks and localhost are refused, every redirect included | `url`, `timeout_seconds`, `max_chars` | none | agent, plan, ask |
| `http_request` | Send any HTTP or HTTPS request, like curl, and return the status line, headers and body, or save the body to a file ([HTTP requests](../features/http-requests.md)) | `url`, `method`, `query`, `headers`, one of `body` / `body_base64` / `body_file` / `json` / `form` / `form_data`, `output_file`, `follow_redirects`, `proxy`, `verify_tls`, `timeout_seconds`, `permission_rationale` | http | agent (full), plan and ask (`GET`/`HEAD` only, no body, file uploads or `output_file`) |

`websearch` asks the engines named in `tools.websearch.engines` (Brave then Bing by default) and reports each one's outcome next to the results, so an engine that answered a challenge page is named rather than counted as nothing found; a search where every engine was turned away fails instead of returning an empty list. Which engines exist, how the relevance gate discards an unrelated result set, and how to point it at your own SearXNG: [Web search](../features/web-search.md).

`http_request` is the tool for everything else over HTTP: APIs, services on localhost, uploads and downloads. It refuses no address, which is why it is gated; `webfetch` shares its client and differs in the SSRF guard, the fixed `GET` and the Markdown conversion ([HTTP requests](../features/http-requests.md#webfetch-on-the-same-client)). Headers the operator wants on every request, such as a browser `User-Agent`, go into `tools.http_request.default_headers`, which only `http_request` sends and a call's own `headers` override ([Default headers](../features/http-requests.md#default-headers)).

## Interaction, skills and subagents

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `clock.curr_time` | Read the current UTC time. | none | none | main agent in [Codex Persistent mode](../features/codex-persistent.md) |
| `clock.sleep` | Wait up to 12 hours. A steer message or cancellation interrupts the wait. | `duration_ms` (1 to 43200000) | none | main agent in Codex Persistent mode |
| `send_message_to_user_async` | Post an update while the turn continues. | `message` | none | main agent in Codex Persistent mode |
| `request_user_input_async` | Show questions in chat and continue independent work. | `questions[]` with `title` and optional `options[]` | none | main agent in Codex Persistent mode |
| `question` | Ask the user one or more multiple-choice questions and wait for the answers; a question also takes an answer the user types unless it sets `custom` to `false`, so the model offers no "Other" option of its own | `questions[]` of `header`, `question`, `options[]` (`label`, `description`), `multiple`, `custom` (default `true`) | none (the turn waits for the user) | agent, plan, ask |
| `load_skill` | Load the full instructions of a catalogued skill by name; registered only while `skills.auto_discovery` is on ([Skills](../features/skills.md)) | `name`, `project` | none | agent, plan, ask |
| `coddy_docs_search` | Search Coddy's own documentation, built into the binary, with BM25 over the sections, in English or Russian ([Built-in documentation](../features/built-in-docs.md#the-agents-tools)) | `query`, `limit`, `lang` | none | agent, plan, ask |
| `coddy_docs_read` | Read a page or a section of that documentation, or its contents without a page, in the turn's language unless `lang` names one; long pages come in parts | `page`, `offset`, `lang` | none | agent, plan, ask |
| `spawn_agent` | Delegate a self-contained task to a subagent, waiting for its report or running it as a background task. A detached child wakes the parent on completion by default where available; `notify_on_finish: false` disables it. `resume` continues a finished run in its own child session instead of starting over, and `isolation: "worktree"` runs the child in a git worktree of its own ([Subagents](../features/subagents.md#the-spawn_agent-tool)). `skills` takes exact slash-command names without `/` and further limits the skills available in the target workspace under the definition's limits and, for nested runs, the parent's. Coddy skips names outside the allowed set and unavailable skills without warning. `[]` disables all skills; JSON `null` is invalid. On `resume`, Coddy reapplies the current limits using the new list or the last explicit list. If none was supplied, the call adds no limit. | `agent`, `prompt`, `files`, `description`, `model`, `reasoning`, `skills`, `background`, `expected_seconds`, `timeout_seconds`, `notify_on_finish`, `isolation`, `resume`, `project` | with files: operator approval and access to `read` | agent, plan (the child of a plan-mode parent stays in plan mode); hidden in ask, at `subagents.max_depth` unless the session's own definition declared a `spawns` allowlist, and where no runtime exists, such as a scheduled run |
| `subagent_steer` | Queue text or files for your own immediate child in its current run. Does not resume finished runs. | `session_id`, `message`, `files` | with files: operator approval and access to `read` | parent with `spawn_agent` and runtime steering |
| `subagent_peers` | List live direct siblings and retrieve pending peer messages. | none | none | live native child, subject to its effective tool set |
| `subagent_message` | Queue text and optional file snapshots for a direct sibling with matching authority; delivery depends on the recipient polling `subagent_peers` ([Subagents](../features/subagents.md#child-sessions)). | `session_id`, `message`, `files` | none | live native child, subject to its effective tool set |
| `switch_model` | Change the model or reasoning level only when the user asks; applies from the next request for the session by default, or only this turn with `scope: turn` ([Session settings](../features/session-settings.md#changing-the-model-on-request)) | `model`, `reasoning`, `scope` (`session` or `turn`) | none | agent, plan, ask; never offered to a subagent |
| `session_goal` | Read, set, pause, resume or clear the session goal only when the user asks. `set` and `resume` start work at the current turn's boundary; `model` and `reasoning` choose the supervisor, not the worker ([Session goal and supervisor](../features/session-supervisor.md#commands)) | `action` (`show` by default, `set`, `pause`, `resume`, `clear`), `objective`, `model`, `reasoning`, `then_file` | none | agent; never offered to a subagent |
| `session_search` | Search other local chats in this workspace. The web UI uses [History matching](../features/sessions.md#tags-and-the-archive); scheduled runs match metadata only. Returns up to 20 metadata rows without messages. `truncated` is `true` if more match | `query` required unless `active_only: true` | `always` in the web UI; [folder-scoped grant](../operate/scheduler.md#job-folders-and-chat-handoffs) in `existing` or `existing_and_new` mode | Agent mode in the web UI or the authorized run itself, not its children |

## Todo checklist

The session's plan document as a checklist, persisted in the bundle and shown as the ACP `plan` update ([Sessions](../features/sessions.md#the-todo-checklist)). Agent mode only.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `coddy_todo_plan_read` | Read the checklist without changing it; with no checklist it answers with a note that none is active and names `coddy_todo_plan_replace`, never an empty result | none | none | agent |
| `coddy_todo_plan_replace` | Replace the whole checklist from Markdown | `markdown` | none | agent |
| `coddy_todo_plan_archive` | Finalise the checklist: incomplete items are marked completed and the plan is archived | none | none | agent |
| `coddy_todo_item_add` | Add one item, at the end or after an index | `content`, `status`, `after_index` | none | agent |
| `coddy_todo_item_remove` | Remove one item by zero-based index | `index` | none | agent |
| `coddy_todo_item_update` | Change the content or the status of one item | `index`, `content`, `status` | none | agent |
| `coddy_todo_item_move` | Move one row | `from_index`, `to_index` | none | agent |

## Design plans

Plan documents live at `plans/<slug>.plan.md` inside the session bundle ([Operating modes](../features/modes.md#plan-mode-and-the-plan-document), [ACP protocol](../reference/acp-protocol.md#design-plans-plan-mode)).

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `plan_write` | Write or replace a plan document | `slug`, `content` | none | agent, plan |
| `plan_list` | List the plan documents of the session | none | none | agent, plan |
| `plan_read` | Read one plan document | `slug` | none | agent, plan |
| `plan_exit` | Switch the session from plan mode to agent mode | none | none | agent (not in the plan allowlist) |

## Context

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `compact_context` | Fold the older history into a summary so the session keeps fitting the model's context window ([Context compaction](../features/compaction.md#the-model-can-ask-for-it)) | `instructions`, `model` (the summariser for this one call, passed only when the user named one: a configured model id, its name without the provider, or a part of one that matches exactly one) | none | agent, plan; not in ask; hidden when `compaction.enable` is false |

## The session's own filing

The title a conversation is listed under and the tags it is grouped by ([Sessions](../features/sessions.md#tags-and-the-archive)). The session the tool files is the one it runs in - a subagent files its own child session, never its parent's.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|------|---------|-------------------|------------|-------|
| `session_describe` | Read the session's title and tags, and change either; called with no arguments it only reports them | `title`, `tags`, `add_tags`, `remove_tags` | none | agent, plan; not in ask |

## Self-configuration

Staged edits to the live `config.yaml` ([config.yaml reference](../reference/config.md#agent-self-configuration)). The editing family is offered only when the surface wired a configuration reloader; without one, `config_get` is the only member left.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `config_get` | Read a redacted value by dotted uci-style path; `.` is the whole file | `path` | none | agent, plan |
| `config_changes` | List the staged commands a commit would apply | none | none | agent, plan |
| `config_set` | Stage uci-like commands against the active file: `set <path>=<value>`, `add_list <path>=<value>`, `del_list <path>=<value>`, `delete <path>` | `commands[]` | none | agent |
| `config_revert` | Discard staged commands, all of them or those under a path | `path` | none | agent |
| `config_commit` | Validate the batch, snapshot the previous file and apply; hot-reloads the running process | none | config | agent |
| `config_rollback` | Restore the snapshot written by the last commit | none | config | agent |

## Scheduler

Compiled in with the `scheduler` tag and registered only while the scheduler is enabled (`internal/tools/scheduler_hook.go`, `external/scheduler/tools/register.go`). `job_id` is the file basename; every per-job tool takes `scope`, `user` (default, `${CODDY_HOME}/scheduler`) or `project` (`<session cwd>/.coddy/scheduler`, a job that runs only once the operator approved it; no tool approves one); the job fields are those of the frontmatter ([Scheduler](../operate/scheduler.md#tools-when-scheduler-is-enabled)). Agent mode only.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `coddy_scheduler_jobs_list` | List the user jobs and the project jobs of the session's workspace and of the workspaces the scheduler runs, each with its scope and trust | `include_body` | none | agent |
| `coddy_scheduler_chat_handoff` | Hand a task to a local chat in the run folder. [Grant and request example](../operate/scheduler.md#job-folders-and-chat-handoffs). | `task`, `request_id`; `session_id` or `new_chat` as allowed by the grant | Operator grant, run tool policy | Granted scheduled run only |
| `coddy_scheduler_job_get` | Load one job | `scope`, `job_id` | none | agent |
| `coddy_scheduler_job_runs` | List the runs of a job, newest first: the task under the job session, the run session that holds the transcript, trigger, status and timing | `scope`, `job_id`, `limit` | none | agent |
| `coddy_scheduler_job_create` | Create a job file | `scope`, `job_id`, `description`, `schedule`, `paused`, `cwd`, `model`, `mode`, `agent`, `permission_mode`, `body` | always | agent |
| `coddy_scheduler_job_replace` | Replace every field of a job | `scope`, `job_id`, `description`, `schedule`, `paused`, `cwd`, `model`, `mode`, `agent`, `permission_mode`, `body` | always | agent |
| `coddy_scheduler_job_patch` | Change only the given fields, optionally renaming the job. [Configure chat access](../operate/scheduler.md#job-folders-and-chat-handoffs) in a separate call after saving the job. | `scope`, `job_id`, `new_job_id`, `description`, `schedule`, `paused`, `cwd`, `model`, `mode`, `agent`, `permission_mode`, `body`; for chat access only `job_id`, `chat_handoff`, optional `scope` | `always` for job edits; `chat_handoff` requires explicit operator approval even in `bypass` | agent; `chat_handoff` in an interactive root chat only |
| `coddy_scheduler_job_pause`, `coddy_scheduler_job_resume` | Set or clear `paused` | `scope`, `job_id` | always | agent |
| `coddy_scheduler_job_delete` | Delete a job, its `.state` sidecar and its run history when no run is in flight | `scope`, `job_id` | always | agent |
| `coddy_scheduler_job_run` | Start one run now, as a background agent task under the job session; answers with the task and the run session | `scope`, `job_id` | always | agent |
| `coddy_scheduler_job_cancel` | Stop the run of a job that is in flight | `scope`, `job_id` | always | agent |

## Swarm

In builds with the `swarm` tag, Agent mode can discover nodes and dispatch work through a running local relay or a named remote relay with a client credential. The peer tools use the joined node's live leases instead. See [Delegating work across the swarm](../operate/swarm.md#delegating-work-across-the-swarm) for setup and limits.

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `swarm_nodes` | Read the relay's topology and list the reachable node routes | optional `relay` | none | agent |
| `swarm_dispatch` | Run 1-8 tasks in parallel; return results in task order or background task IDs | `tasks[]` with `prompt`, optional `node` and `session_id`, or with `code`, `node` and optional `timeout_seconds`; optional `relay` or `join`, `background`, `notify_on_finish` | always | agent; unavailable to subagents and in confined workspaces |
| `swarm_peers` | List direct siblings and routes down to child tiers across active joins | none (`{}`) | none | agent |
| `swarm_message` | Send a message to a sibling without starting a turn | `to`, `message`; optional `relay` | always | agent; unavailable to subagents and in confined workspaces |
| `swarm_inbox` | Return and remove all queued messages for this node on the selected relay | optional `relay` | always | agent; unavailable to subagents and in confined workspaces |

Code tasks use the local or named `relay`, or an explicit `join` selected from `swarm_peers`. `join` does not accept `prompt` or `session_id`. Scripts run without a model and return compact JSON text rather than a session ID.

## Memory subagent

With the `memory` tag and `memory.enable` on, the model delegates to the memory subagent on demand through `spawn_agent` with `agent: "memory"`, an ordinary child agent run in the background task pool, and these are its tools: they are registered into that child's registry only (`internal/agent/memory_hooks.go`, `external/memory/tools`), so the main model never sees them. A recall-only child (an ask-mode turn) gets the first three, every other child all six. Paths are `scope:relative/path.md` ([Long-term memory](../features/memory.md#the-tools)).

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `coddy_memory_search` | Rank the notes under the chosen roots against a query | `query`, `scope` | none | memory child |
| `coddy_memory_list` | List directories and notes one level under a path | `path` | none | memory child |
| `coddy_memory_read` | Read one note | `path` | none | memory child |
| `coddy_memory_mkdir` | Create nested folders under a scope | `path` | none | memory child |
| `coddy_memory_save` | Write or overwrite a note | `title`, `body`, `scope`, `relative_path` | none | memory child |
| `coddy_memory_delete` | Delete a note or a folder with everything under it, never a root | `path` | none | memory child |

## Tool scripts

| Tool | Purpose | Arguments (short) | Permission | Modes |
|---|---|---|---|---|
| `run_evals_tool` | Run JavaScript synchronously and return one JSON value. With `background: true`, return an [`automation` task ID](../features/tool-scripts.md#run-in-the-background) immediately and run with a restricted set of nested tools. `description` supplies a short title in the user's language. | `description`, `code`, `timeout_seconds`, `background`, `expected_seconds`, `notify_on_finish`, `computer_use`, `max_actions` | Toolsets, permissions, hooks and MCP switches apply. Desktop scripts request permission for 1-10 calls. | Synchronous: agent, plan, ask. Background: Agent mode in the main session only, with no turn restrictions or `computer_use`. |
| `computer_use` | [Capture a frame, inspect windows or use the mouse and keyboard](../features/tool-scripts.md#computer-use) | `action`, `window`, `region`, `ref`, `x`, `y`, `to_x`, `to_y`, `steps`, `key`, `text`, `timeout_ms` | Requires `computer_use.enable: true`, the `computeruse` build tag, a multimodal model and permission | agent |

## MCP tools

Every enabled tool of every connected MCP server joins the same function-calling list under the name `server__tool`, with the server's own input schema and a description prefixed with `[server]` (`internal/mcp/client.go`; [MCP servers](../features/mcp.md#tool-namespacing)). Because `__` is the separator, a server name may not contain it. The definitions are appended in all three built-in modes; the name passes the mode check and the MCP layer decides about the call. The ask prompt directs read-only use, but MCP writes are not technically prevented. A call whose name contains `__` bypasses the registry: the agent routes it to the owning server and applies the `default` output limit to the result. There is no built-in permission prompt for MCP calls; whether a server may start is the workspace trust decision, and the per-server and per-tool disable switches bound what a running server may do ([MCP servers](../features/mcp.md#permission-model)).

Such a call reads as an action like every built-in one rather than as its registry id: the transcript row and the console box say *calling `browser_navigate` on the MCP server `playwright`* (Russian: *запускаю browser_navigate на MCP-сервере playwright*), and the live status line spends its target on `playwright/browser_navigate`, since the generic verb cannot say what the call does. The `mcp__server__tool` spelling other agents use is read the same way. Beside the label the row names what the call acts on, from its `path`, `url` or `name` argument as for a built-in tool; a server that names its arguments otherwise falls back to the first one that reads as a label - single-line, not a body ([Web UI](../surfaces/web-ui.md#tool-call-card-bundled-spa-current)).

## What runs before a tool call

Operator hooks see every call, MCP tools included, before the permission gate and whatever the permission mode ([Hooks](../features/hooks.md#what-a-hook-answers)). A `PreToolUse` hook answering `permissionDecision: deny` stops the call; it is never executed and the model reads `blocked by hook: <reason>` as the tool result. `allow` skips the prompt a tool would otherwise raise, `ask` forces one even under `accept_edits` or `bypass`, and `updatedInput` replaces the argument object before the call runs. Several matching hooks all run, and the most restrictive decision wins.

A `toolsets[]` preset narrows the tools a session is offered with `tools` and `disallowed_tools`; a model names its preset, and a session can pick another with `/toolset` ([Toolsets](../getting-started/configuration.md#toolsets)), for a small-window local model that should not carry the schemas of tools it never calls. The names above are the names those lists take, and MCP tools match as `server__tool` or `server__*`. A call to a tool the request that produced it did not offer is refused after the mode's own check and before any hook or permission prompt, with `error: tool "<name>" is not offered: this session runs with the toolset "<name>" ...` as the result.

A subagent's tool set is narrowed from the parent's ([Subagents](../features/subagents.md#how-capabilities-narrow)): a definition's `tools` and `disallowed_tools` only remove names, and `question`, the five config editing tools and `plan_exit` are excluded from every child, so a child can neither ask the user nor rewrite the configuration nor leave plan mode. Results are capped by `tools.output_limits` before they reach the model, for built-in and MCP tools alike.
