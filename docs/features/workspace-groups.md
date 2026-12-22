# Multi-folder projects

A project brings several folders into one chat. Choose the primary folder and add the others. Coddy records the paths and settings for that session. Editing or deleting the saved project leaves existing chats unchanged.

![Project editor with catalog-api and handbook folders](../assets/workspace-groups/workspace-groups-editor-dark-1280.png)

The primary folder comes first. Open **Advanced settings** for any folder and select its dependencies under **Depends on**. Folders with identical names appear as full paths. For additional folders, you can also choose the access level, instruction loading mode, branch and MCP tools here.

![Workspace group from saved definition to session and delegated project](../assets/diagrams/workspace-groups.png)

Coddy resolves the paths when you apply the project. When you delegate a task, Coddy checks trust in the target project and enforces the parent session’s limits.

## Save and use a project

In a new chat, select the primary folder, open **Project** and add folders. The question mark next to **Project** opens this guide in a new tab without closing the editor. Hover over a button at the bottom left or focus it to see its action. Choose **Save project** to reuse it in other chats. **Load saved project** opens it in the editor. Choose **Apply** to use the project in this chat before the first message.

![Project editor on a phone with the storage icons and Apply in one row](../assets/workspace-groups/workspace-groups-editor-dark-390.png)

*On a phone, tap the floppy disk to save the project for later or **Apply** to use it in this chat. To close the editor without applying changes, tap the cross or press Escape.*

The [example definition](../../examples/workspace/group.json) assumes sibling directories `storefront`, `catalog-api` and `handbook`. Adjust the paths and branch to match your machine. From the repository containing the example, run:

```bash
coddy workspace set --cwd /projects/commerce/storefront --file examples/workspace/group.json
coddy workspace show --cwd /projects/commerce/storefront
coddy acp --cwd /projects/commerce/storefront --workspace-group
```

Coddy stores one project per primary folder under `${CODDY_HOME}/workspace-groups`. Linked worktrees share that project. Use `--workspace-group` for new local console or ACP sessions. Reopening a session restores its own settings. The editor still supplies ACP `additionalDirectories` separately. Run `coddy workspace forget --cwd /projects/commerce/storefront` to remove the saved project without deleting project files or changing existing sessions.

In the API, `group` describes the project’s folders. `GET /coddy/workspace/group?path=<cwd>` reads the saved definition, `PUT` saves a Group JSON body and `DELETE` forgets it. An absent definition returns `{"folders":[]}`. Before the first prompt, `POST /coddy/sessions/{id}/workspace` with `{"group": ...}` applies a group to a root session. Send it separately from path and branch changes. `GET /coddy/workspace/context` may include the group of an existing session. See the [HTTP API](../reference/http-api.md).

When you group History by project, you can press **+** next to a project name as soon as the heading appears. Coddy looks up the project by ID and starts a chat with its current saved settings. If the project was deleted, the button disappears once the list loads. The heading stays in place. **No project** has no **+** button.

![History grouped by project](../assets/workspace-groups/workspace-groups-history-dark-1280.png)

*History grouped by project. A chat started without a project stays under **No project** even if you add its folder to a project later.*

## Folders and instructions

Each folder has a unique `name`, a `path`, and optional `description`, `branch`, `access`, `instructions`, `dependsOn` and `mcpTools`. Paths can be relative to the primary directory and must exist. Folders cannot overlap each other or the primary directory. `main` names the primary project in dependency lists; dependencies must name members and cannot form cycles. They describe relationships, not execution order.

`access` defaults to `instructions`. This adds instructions without granting file permissions. With `workspace`, you can delegate to the project. Its files count as workspace files, so `accept_edits` can approve edits there without asking. `read_only` narrows the entire parent agent session to `read`, `glob`, `grep` and `print_tree`, subject to narrower restrictions; commands, writes and delegation are unavailable. This restriction is not an operating-system sandbox.

`instructions` defaults to `on_demand`. `startup` loads standing project instructions and always-on project rules at startup. `on_demand` loads relevant project instructions and rules when paths are reached, scoped to that project. `off` disables automatic extra instructions and rules in the parent; it does not prohibit explicit skill loading or delegation. Creating a worktree requires a reachable Git remote named `origin`. You can reuse an existing worktree offline. A `branch` requires `workspace` access and resolves to a worktree when the group is applied, not when it is saved.

## Skills, delegation and trust

With `workspace` access, the parent can explicitly call `load_skill` with `{"project":"catalog-api","name":"check"}` for a project-local skill. That call does not apply the skill's model or reasoning overrides. See [Skills](skills.md).

`spawn_agent` accepts `project` to run a child in a `workspace`-access folder. A custom agent is looked up in the target project's catalog and its target-project digest must pass the subagent trust policy. The child loads its normal skills and rules for its own working directory. Parent restrictions still apply. See [Subagents](subagents.md).

List the exact MCP tool names the child may use in `mcpTools`, such as `catalog__lookup`. Coddy checks trust for the server in the target project and applies the mode, tool and permission limits of both sessions. Parent ACP-supplied servers are not passed to the target project. Group membership alone grants no MCP trust.
