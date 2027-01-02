import { useSyncExternalStore, useState, type ReactNode } from "react";
import { GitGraphDialog } from "./GitGraphDialog";
import { useT } from "../i18n/I18nProvider";
import { getLocale } from "../i18n/i18n";
import { hasEdits, type WorkingCopy } from "../changes/workingCopy";
import {
  folderChipLabel,
  type WorkspaceBranchFetch,
  type WorkspaceContext,
} from "./workspaceContext";
import { FitMiddleText } from "./FitMiddleText";
import { BranchIcon, FolderIcon } from "./workspaceIcons";
import {
  boundWorkspace,
  subscribeWorkspaceBinding,
} from "../extensions/workspace";
import { WorkspaceChips } from "./WorkspaceChips";
import { WorkspaceGroupControl } from "./WorkspaceGroupControl";
import {
  capabilityBlocked,
  gitHistoryStatus,
  useCapabilities,
} from "../capabilities";

export { middleTruncate } from "./workspaceContext";

/** What the plate needs to offer the folder, the branch and the worktree as a choice. */
export type WorkspacePick = {
  worktreePref: boolean;
  onPickFolder: (path: string) => void;
  onPickBranch: (branch: string, worktree: boolean) => void;
  onCreateBranch?: ((name: string) => Promise<void>) | undefined;
  onWorktreeToggle: () => void;
  /** Fetches the remotes while the branch list shows (see WorkspaceChips). */
  onRefreshBranches?: (() => Promise<WorkspaceBranchFetch | null>) | undefined;
  /** The menus open upward from a docked composer, downward on the start screen. */
  opensUp: boolean;
};

/**
 * The plate over the composer, joined to the top of the composer card: where
 * the chat works. Before the chat starts (`pick`) that is still a choice - the
 * folder and the branch are buttons that open their menus and the worktree a
 * checkbox (WorkspaceChips), the branch and the worktree only in a git
 * repository. Once the chat runs it is a fact: the repository, its branch -
 * the tooltip naming the worktree when the chat runs in a linked one - and, at
 * the right edge in a light frame, what git reports as changed there, which
 * opens the edits window. Git's count waits for a session. The goal mark of a
 * session with a goal (`goal`, the composer's) stands left of the count.
 */
export function WorkspaceBar(props: {
  context: WorkspaceContext;
  workingCopy?: WorkingCopy | undefined;
  onOpenEdits?: (() => void) | undefined;
  onBrowseFiles?: (() => void) | undefined;
  pick?: WorkspacePick | undefined;
  goal?: ReactNode;
  groupControl?: ReactNode;
}) {
  const { t, tp } = useT();
  const capabilities = useCapabilities();
  const historyStatus = gitHistoryStatus(capabilities);
  const unavailable =
    capabilities.status === "loading" || capabilities.status === "failed"
      ? capabilities.status
      : null;
  const historyBlocked = !!unavailable || capabilityBlocked(historyStatus);
  const [graphOpen, setGraphOpen] = useState(false);
  const ctx = props.context;
  const locked = useSyncExternalStore(
    subscribeWorkspaceBinding,
    boundWorkspace,
    boundWorkspace,
  );
  const number = new Intl.NumberFormat(getLocale());
  const branch = ctx.branch || t("workspace.detached");
  const copy = props.workingCopy;
  const showEdits =
    !props.pick && !!copy && props.onOpenEdits !== undefined && hasEdits(copy);
  const totals = copy?.changes.totals;

  return (
    <div
      className={`workspace-bar${props.pick || props.onBrowseFiles ? " workspace-bar--pick" : ""}`}
      role="group"
      aria-label={t("workspaceBar.label")}
      data-testid="workspace-bar"
    >
      {props.pick && !locked ? (
        <WorkspaceChips
          context={ctx}
          worktreePref={props.pick.worktreePref}
          onPickFolder={props.pick.onPickFolder}
          onPickBranch={props.pick.onPickBranch}
          onCreateBranch={props.pick.onCreateBranch}
          onWorktreeToggle={props.pick.onWorktreeToggle}
          {...(props.pick.onRefreshBranches
            ? { onRefreshBranches: props.pick.onRefreshBranches }
            : {})}
          opensUp={props.pick.opensUp}
        />
      ) : (
        <>
          {props.onBrowseFiles ? (
            <button
              type="button"
              className="workspace-bar-item workspace-bar-repo workspace-bar-pick"
              title={ctx.path}
              aria-label={
                ctx.path
                  ? `${t("files.showTree")}: ${folderChipLabel(ctx)}`
                  : t("files.showTree")
              }
              data-testid="workspace-bar-repo"
              onClick={props.onBrowseFiles}
            >
              <FolderIcon />
              <span className="workspace-bar-text">{folderChipLabel(ctx)}</span>
            </button>
          ) : (
            <span
              className="workspace-bar-item workspace-bar-repo"
              title={ctx.path}
              data-testid="workspace-bar-repo"
            >
              <FolderIcon />
              <span className="workspace-bar-text">{folderChipLabel(ctx)}</span>
            </span>
          )}
          {ctx.is_git_repo ? (
            <button
              type="button"
              className="workspace-bar-item workspace-bar-branch workspace-bar-pick"
              aria-label={`${t("git.graph")}: ${branch}`}
              aria-haspopup="dialog"
              disabled={historyBlocked}
              onClick={() => setGraphOpen(true)}
              title={
                historyBlocked
                  ? t(`capability.${unavailable ?? historyStatus}`)
                  : ctx.is_worktree
                    ? t("workspaceBar.worktreeTitle", {
                        path: ctx.path,
                        branch,
                      })
                    : t("workspaceBar.branchTitle", { branch })
              }
              data-testid="workspace-bar-branch"
            >
              <BranchIcon worktree={ctx.is_worktree === true} />
              <FitMiddleText className="workspace-bar-text" text={branch} />
            </button>
          ) : null}
        </>
      )}
      {props.pick ? (
        props.groupControl
      ) : ctx.group ? (
        <WorkspaceGroupControl
          key={ctx.group.id || ctx.path}
          path={ctx.path}
          group={ctx.group}
        />
      ) : null}
      {props.goal}
      {graphOpen && !historyBlocked ? (
        <GitGraphDialog path={ctx.path} onClose={() => setGraphOpen(false)} />
      ) : null}
      {showEdits && totals ? (
        <button
          type="button"
          className="workspace-bar-edits"
          aria-label={tp("workspaceBar.editsLabel", totals.files)}
          title={tp("workspaceBar.editsLabel", totals.files)}
          data-testid="workspace-bar-edits"
          onClick={() => props.onOpenEdits?.()}
        >
          <span className="changes-add">
            {"+" + number.format(totals.additions)}
          </span>
          <span className="changes-del">
            {"−" + number.format(totals.deletions)}
          </span>
        </button>
      ) : null}
    </div>
  );
}
