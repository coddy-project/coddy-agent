# Projects and folders

A project needs only a name and a primary folder. All its chats share the same settings. If you rename the project, old and new chats stay under one heading in History.

![Project editor with catalog-api and handbook folders](../assets/workspace-groups/workspace-groups-editor-dark-1280.png)

The primary folder comes first. Open **Advanced settings** for any folder and select its dependencies under **Depends on**. Folders with identical names appear as full paths. For additional folders, you can also choose the access level, instruction loading mode, branch and MCP tools here.

![Workspace group from saved definition to session and delegated project](../assets/diagrams/workspace-groups.png)

Each chat picks up changes before its next prompt. A running task keeps the settings it started with. If a saved folder is missing or its path now points elsewhere, Coddy blocks the request. When you delegate a task, Coddy checks trust in the target project and enforces the parent session’s limits.

## Save and use a project

In a new chat, select the primary folder, open **Project** and enter a **Project name**. You can add other folders later. Removing the last additional folder keeps the project and its chats together in History.

![Project editor with just the primary folder](../assets/workspace-groups/workspace-groups-primary-dark-1280.png)

*Choose **Apply** to use the project in this chat or **Save project** to keep it for later.*

The question mark next to **Project** opens this guide in a new tab without closing the editor. Hover over a button at the bottom left or focus it to see its action.

Choose **Apply** to select a project for this chat. Coddy saves a new project automatically when you send the first message. If the folder already has a saved project, Coddy asks before replacing it. Cancel to keep your message as a draft. To save before sending a message, click the floppy disk (**Save project**).

In a new chat, choose **Load saved project** to edit an existing project. Both **Save project** and **Apply** update its settings. **Apply** also selects the project for this chat.

In an existing chat, click the project name above the composer. To change an additional folder's permissions, open **Advanced settings** for that folder, choose **Folder access** and click **Save project**. If someone else changed the project, reopen the editor to get the latest settings. Clicking the main folder instead opens its file tree.

![Editing folder access from a project chat](../assets/workspace-groups/workspace-groups-access-dark-1280.png)

*The chat editor saves changes to the same project. It cannot switch the chat to a different project.*

![Project editor on a phone with the storage icons and Apply in one row](../assets/workspace-groups/workspace-groups-editor-dark-390.png)

*On a phone, tap the floppy disk to save the project for later or **Apply** to use it in this chat. To close the editor without applying changes, tap the cross or press Escape.*

![Coddy asks before replacing a saved project](../assets/workspace-groups/workspace-groups-replace-dark-1280.png)

For a single folder, the JSON file for `coddy workspace set` can contain just `{"name":"Catalog"}`. The [example definition](../../examples/workspace/group.json) assumes sibling directories `storefront`, `catalog-api` and `handbook`. Adjust the paths and branch to match your machine. From the repository containing the example, run:

```bash
coddy workspace set --cwd /projects/commerce/storefront --file examples/workspace/group.json
coddy workspace show --cwd /projects/commerce/storefront
coddy acp --cwd /projects/commerce/storefront --workspace-group
```

Coddy stores one project per primary folder under `${CODDY_HOME}/workspace-groups`. Linked worktrees share that project. Use `--workspace-group` for new local console or ACP sessions. The editor still supplies ACP `additionalDirectories` separately. Run `coddy workspace forget --cwd /projects/commerce/storefront` to remove the saved project without deleting its files. If you forget a project or replace it with a different one, existing chats keep their last applied settings.

The API calls the set of project folders a `group`. `GET /coddy/workspace/group?path=<cwd>` returns the saved project or `{"folders":[]}` if none exists. On `PUT`, pass the last `revision` as `expectedRevision` to keep the project ID and avoid overwriting a newer edit. `DELETE` forgets the project. Before the first prompt, send `POST /coddy/sessions/{id}/workspace` with `{"group": ...}` for a root session, separately from path and branch changes. `GET /coddy/workspace/context` may include the group of an existing session. See the [HTTP API](../reference/http-api.md).

When you group History by project, you can press **+** next to a project name as soon as the heading appears. Coddy looks up the project by ID and starts a chat with its current saved settings. If the project was deleted, the button disappears once the list loads. The heading stays in place. **No project** has no **+** button.

![History grouped by project](../assets/workspace-groups/workspace-groups-history-dark-1280.png)

*History grouped by project. A chat started without a project stays under **No project** even if you add its folder to a project later.*

## Transfer a project ZIP

In **History**, choose **Group by → Projects** or **Group by → Folder**, then open **⋮** beside the project or folder name. If the project has no chats, select it under **Projects** in the filter menu to show its heading. For a folder with chats from several projects, Coddy asks which one to export. For a single chat, see [Session export](session-export.md#transfer-a-session-archive).

![Project menu in History](../assets/workspace-groups/project-archive-menu-dark-1280.png)

*The project menu offers **Import session** and **Export project**.*

1. Choose **Export project**. If prompted, select the project and click **Preview archive**. The full project ZIP includes eligible files and saved chats, including archived chats. Choose **Source files only** for a plain source ZIP without chats. In that mode, select **Include hidden files except excluded paths** to include ordinary dotfiles;
2. Check the roots, file and chat counts, exclusions, warnings and blocked items. Wait for busy chats and resolve blocked roots before exporting. Select **Export** to download the ZIP;
3. On the destination node, open the **History** filter menu and choose **Import project**. This works even when History is empty. Select the ZIP and preview it. For a project or source ZIP, choose a project name and optionally a destination model. If the name already exists, choose another. Import creates a new project; choose whether to open it or its restored chat. A session ZIP opens the existing session import dialog instead.

![Project archive export and import flow](../assets/diagrams/project-archive.png)

*The receiving node classifies the ZIP before import.*

The full project format uses `manifest.json` with `format: "coddy.project"`, version `1`, and content-addressed `blobs/`. It preserves the portable project structure and exported chats. A source-only ZIP is a plain file tree; multiple source roots are placed under `main/` and `folder-N/` in that ZIP. On import, a plain source ZIP becomes one primary folder, so those entries do not become separate project roots. Session ZIPs use their own format and import route. See [Portable project archives](../reference/http-api.md#portable-project-archives) for HTTP requests.

The receiving server creates a copy under `<home>/project-copies/<generated>/main`, with additional roots alongside it for a full project archive. It assigns new identities; it does not overwrite the original project. Branch selections, MCP tool lists and trust approvals do not transfer. Review the imported project and approve any project-local integrations separately. An instructions-only root contributes its top-level `AGENTS.md` and `DESIGN.md`, when present, rather than its other files.

Full projects include ordinary dotfiles. Source ZIPs include them only when selected. If exclusions leave no files or folders, the preview blocks the source download. Coddy skips symbolic links, `.git`, `.coddy`, private keys and known credential paths such as `.env`, `.npmrc`, `.yarnrc.yml` and `.gitcookies`. Review other files and chats before sharing. ZIPs are not encrypted, and a filename filter cannot find secrets inside files.

Missing or protected roots and additional roots that need a separate branch checkout block export. Repeat the preview if files change. Import rejects encrypted ZIPs, unsafe paths, links and names that collide after case folding or Unicode normalization. Limits are 1 GiB of expanded data, 512 MiB per source file, 10,000 files and a 4 MiB manifest.

On an authenticated direct loopback connection, preview an export of a restored project to see its size and how many chats and other projects have identifiable references to its folders. **Forget saved entry** removes only the saved definition after confirmation. The files remain at the displayed path. The original ZIP and chats stay intact. Delete selected chats separately in History. Check who else uses the folders before removing any files manually.

## Folders and instructions

Each additional folder has a unique `name`, a `path`, and optional `description`, `branch`, `access`, `instructions`, `dependsOn` and `mcpTools`. Paths can be relative to the primary directory and must exist. Folders cannot overlap each other or the primary directory. `main` names the primary project in dependency lists; dependencies must name members and cannot form cycles. They describe relationships, not execution order.

`access` defaults to `instructions`. This adds instructions without granting file permissions. With `workspace`, you can delegate to the project. Its files count as workspace files, so `accept_edits` can approve edits there without asking. `read_only` narrows the entire parent agent session to `read`, `glob`, `grep` and `print_tree`, subject to narrower restrictions; commands, writes and delegation are unavailable. This restriction is not an operating-system sandbox.

`instructions` defaults to `on_demand`. `startup` loads standing project instructions and always-on project rules at startup. `on_demand` loads relevant project instructions and rules when paths are reached, scoped to that project. `off` disables automatic extra instructions and rules in the parent; it does not prohibit explicit skill loading or delegation. Creating a worktree requires a reachable Git remote named `origin`. You can reuse an existing worktree offline. A `branch` requires `workspace` access and resolves to a worktree when the group is applied, not when it is saved.

## Skills, delegation and trust

With `workspace` access, the parent can explicitly call `load_skill` with `{"project":"catalog-api","name":"check"}` for a project-local skill. That call does not apply the skill's model or reasoning overrides. See [Skills](skills.md).

`spawn_agent` accepts `project` to run a child in a `workspace`-access folder. A custom agent is looked up in the target project's catalog and its target-project digest must pass the subagent trust policy. The child loads its normal skills and rules for its own working directory. Parent restrictions still apply. See [Subagents](subagents.md).

List the exact MCP tool names the child may use in `mcpTools`, such as `catalog__lookup`. Coddy checks trust for the server in the target project and applies the mode, tool and permission limits of both sessions. Parent ACP-supplied servers are not passed to the target project. Group membership alone grants no MCP trust.
