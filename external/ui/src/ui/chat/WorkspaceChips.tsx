import React, {
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { createPortal } from "react-dom";
import {
  branchChipVisible,
  branchRows,
  firstLine,
  folderChipLabel,
  isWorktreeBadgeActive,
  pathBasename,
  pathParent,
  type WorkspaceBranchFetch,
  type WorkspaceContext,
} from "./workspaceContext";
import {
  BranchIcon,
  FolderIcon,
  PlusIcon,
  RemoteBranchIcon,
} from "./workspaceIcons";
import {
  projectRecents,
  pushWorkspaceRecent,
  readWorkspaceRecents,
  type WorkspaceRecent,
} from "./workspaceRecents";
import { WorkspaceFolderModal } from "./WorkspaceFolderModal";
import { CreateBranchDialog } from "./CreateBranchDialog";
import { GitGraphDialog } from "./GitGraphDialog";
import { FitMiddleText } from "./FitMiddleText";
import {
  serverSnapshotShellStack,
  snapshotShellStack,
  subscribeShellStack,
} from "../shellBreakpoint";
import { useT } from "../i18n/I18nProvider";
import { choiceProps, useChoicePopup } from "./useChoicePopup";
import {
  capabilityBlocked,
  capabilityOf,
  gitHistoryStatus,
  useCapabilities,
  worktreeRestriction,
  CapabilitiesRetryContext,
} from "../capabilities";

type Props = {
  context: WorkspaceContext | null;
  worktreePref: boolean;
  onPickFolder: (path: string) => void;
  onPickBranch: (branch: string, worktree: boolean) => void;
  onWorktreeToggle: () => void;
  /**
   * Fetches the workspace's remotes while the branch list shows the branches
   * the context already holds: it resolves once the context handed in is the
   * one read after the fetch, with the outcome to report. Without it the list
   * shows the context as it is.
   */
  onRefreshBranches?: () => Promise<WorkspaceBranchFetch | null>;
  onCreateBranch?: ((name: string) => Promise<void>) | undefined;
  // Anchored dropdown direction; the docked composer opens the menu upward.
  opensUp?: boolean;
};

type MenuKind = "folder" | "branch";

/** Where the refresh of the open branch list stands. */
type BranchRefresh =
  | { state: "idle" }
  | { state: "loading" }
  | { state: "done"; outcome: WorkspaceBranchFetch | null };

// WorkspaceChips renders the picks of the plate over the composer before a
// chat starts (WorkspaceBar, pick mode): the folder (recent folders + "Open
// folder…" browser), the branch (the branch list) and the worktree checkbox,
// the last two only inside a git repository. They are items of the plate's
// row, a lighter ground showing they are buttons. Once the chat runs the
// workspace is a fact and the plate names it without these.
export function WorkspaceChips(props: Props) {
  const { t } = useT();
  const capabilities = useCapabilities();
  const retryCapabilities = useContext(CapabilitiesRetryContext);
  const gitStatus = capabilityOf(capabilities, "git");
  const worktreeStatus = capabilityOf(capabilities, "worktree");
  const historyStatus = gitHistoryStatus(capabilities);
  const unavailable =
    capabilities.status === "loading" || capabilities.status === "failed"
      ? capabilities.status
      : null;
  const historyBlocked = !!unavailable || capabilityBlocked(historyStatus);
  const gitBlocked = !!unavailable || capabilityBlocked(gitStatus);
  const worktreeBlocked = gitBlocked || capabilityBlocked(worktreeStatus);
  const pickRestriction = worktreeRestriction(capabilities, props.worktreePref);
  const [gitDialog, setGitDialog] = useState<"create" | "graph" | null>(null);
  const folderTrigger = useRef<HTMLButtonElement>(null);
  const branchTrigger = useRef<HTMLButtonElement>(null);
  const closeGitDialog = () => {
    setGitDialog(null);
    branchTrigger.current?.focus({ preventScroll: true });
  };
  const [menuFilter, setMenuFilter] = useState("");
  const [recents, setRecents] = useState<WorkspaceRecent[]>([]);
  const [folderModalOpen, setFolderModalOpen] = useState(false);
  const [branchRefresh, setBranchRefresh] = useState<BranchRefresh>({
    state: "idle",
  });
  // Each opening of the branch list owns one refresh: an answer that arrives
  // after the list closed, or after it was opened again, is dropped.
  const refreshSeq = useRef(0);
  const isMobileShell = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const menuUseSheet = isMobileShell;
  const menu = useChoicePopup<MenuKind>({
    onClose: resetMenu,
    fallbackFocus: () => folderTrigger.current,
    onOpen: (kind) => {
      resetMenu();
      if (kind === "folder") setRecents(readWorkspaceRecents());
      else startBranchRefresh();
    },
  });
  const menuOpen = menu.opening?.kind;
  const menuAnchorRect = menu.opening?.rect;
  const closeMenu = menu.close;
  function resetMenu() {
    refreshSeq.current++;
    setBranchRefresh({ state: "idle" });
    setMenuFilter("");
  }

  const ctx = props.context;
  const hasContext = ctx !== null;
  useLayoutEffect(() => {
    if (hasContext) return;
    setGitDialog(null);
    setFolderModalOpen(false);
  }, [hasContext]);
  if (!ctx) {
    return null;
  }

  // The branch list opens with what the context already holds - the local
  // branches and the remote ones as the last fetch left them - while the
  // remotes are fetched in the background, so a branch pushed since the last
  // fetch joins the list when the fetch answers; a failed fetch keeps the
  // list it had and the menu says so.
  function startBranchRefresh() {
    const refresh = props.onRefreshBranches;
    if (!refresh) {
      return;
    }
    const seq = refreshSeq.current;
    setBranchRefresh({ state: "loading" });
    const settle = (outcome: WorkspaceBranchFetch | null) => {
      if (seq === refreshSeq.current) {
        setBranchRefresh({ state: "done", outcome });
      }
    };
    refresh().then(settle, () => settle({ status: "failed" }));
  }

  const pickFolder = (path: string) => {
    props.onPickFolder(path);
    setRecents(pushWorkspaceRecent({ path, name: pathBasename(path) || path }));
    if (folderModalOpen) closeFolderModal();
    else closeMenu();
  };

  function closeFolderModal() {
    setFolderModalOpen(false);
    folderTrigger.current?.focus({ preventScroll: true });
  }

  // The current workspace always appears in the Recent list (checked).
  const currentPath =
    ctx.is_worktree && ctx.repo_root ? ctx.repo_root : ctx.path;
  const projects = projectRecents(ctx, recents);
  const recentRows =
    !currentPath || projects.some((r) => r.path === currentPath)
      ? projects
      : projectRecents(ctx, [
          { path: currentPath, name: folderChipLabel(ctx) },
          ...projects,
        ]);
  const filter = menuFilter.trim().toLocaleLowerCase();
  const filteredRecents = filter
    ? recentRows.filter((row) => row.name.toLocaleLowerCase().includes(filter))
    : recentRows;
  const branches = branchRows(ctx);
  const filteredBranches = filter
    ? branches.filter((row) => row.name.toLocaleLowerCase().includes(filter))
    : branches;
  // The cloud of a remote-only branch opens its row; while the list has any,
  // every row keeps that slot, so the names stay in one column as a filter
  // narrows the list.
  const markSlot = branches.some((row) => row.remoteOnly);
  const refreshing = branchRefresh.state === "loading";
  const refreshFailure =
    branchRefresh.state === "done" && branchRefresh.outcome?.status === "failed"
      ? branchRefresh.outcome
      : null;

  const dirClass = props.opensUp ? "opens-up" : "opens-down";
  const menuStyle =
    menuUseSheet || !menuAnchorRect
      ? undefined
      : props.opensUp
        ? {
            left: menuAnchorRect.left,
            bottom: window.innerHeight - menuAnchorRect.top + 8,
          }
        : { left: menuAnchorRect.left, top: menuAnchorRect.bottom + 8 };

  const showBranch = branchChipVisible(ctx);
  const worktreeActive = isWorktreeBadgeActive(ctx, props.worktreePref);
  const worktreeHint = ctx.is_worktree
    ? t("workspace.worktreeActiveTitle")
    : worktreeBlocked
      ? t(
          `capability.${unavailable ?? (gitBlocked ? gitStatus : worktreeStatus)}`,
        )
      : t("workspace.worktreeInactiveTitle");

  return (
    <div className="workspace-bar-picks">
      <button
        type="button"
        className={`workspace-bar-item workspace-bar-repo workspace-bar-pick${menuOpen === "folder" ? " is-open" : ""}`}
        data-testid="composer-workspace-chip"
        title={ctx.is_worktree && ctx.repo_root ? ctx.repo_root : ctx.path}
        ref={folderTrigger}
        {...menu.triggerProps("folder", "dialog")}
      >
        <FolderIcon />
        <span className="workspace-bar-text">{folderChipLabel(ctx)}</span>
      </button>

      {showBranch ? (
        <button
          type="button"
          className={`workspace-bar-item workspace-bar-branch workspace-bar-pick${menuOpen === "branch" ? " is-open" : ""}`}
          data-testid="composer-branch-chip"
          ref={branchTrigger}
          disabled={gitBlocked}
          title={
            gitBlocked
              ? t(`capability.${unavailable ?? gitStatus}`)
              : ctx.branch || t("workspace.detached")
          }
          aria-label={`${t("workspace.branchPicker")}: ${ctx.branch || t("workspace.detached")}`}
          {...menu.triggerProps("branch", "dialog")}
        >
          <BranchIcon worktree={ctx.is_worktree === true} />
          <FitMiddleText
            className="workspace-bar-text"
            text={ctx.branch || t("workspace.detached")}
          />
        </button>
      ) : null}

      {showBranch ? (
        <label
          className={`workspace-bar-check${worktreeActive ? " is-active" : ""}${ctx.is_worktree ? " is-locked" : ""}`}
          data-testid="composer-worktree-chip"
          title={worktreeHint}
        >
          <input
            type="checkbox"
            className="workspace-bar-checkbox"
            data-testid="composer-worktree-checkbox"
            checked={worktreeActive}
            title={worktreeHint}
            disabled={
              ctx.is_worktree || (worktreeBlocked && !props.worktreePref)
            }
            onChange={() => props.onWorktreeToggle()}
          />
          <span className="workspace-bar-text">{t("workspace.worktree")}</span>
        </label>
      ) : null}

      {showBranch && capabilities.status === "failed" && retryCapabilities ? (
        <button
          type="button"
          className="workspace-bar-item workspace-bar-pick"
          onClick={retryCapabilities}
          title={t("capability.failed")}
        >
          {t("capability.retry")}
        </button>
      ) : null}

      {menuOpen &&
      !(menuOpen === "branch" && gitBlocked) &&
      (menuUseSheet || menuAnchorRect)
        ? createPortal(
            <>
              <button
                type="button"
                className={`mode-menu-backdrop ${menuUseSheet ? "mode-menu-backdrop--scrim" : ""}`}
                aria-hidden="true"
                tabIndex={-1}
                onMouseDown={(e) => {
                  e.preventDefault();
                  closeMenu();
                }}
              />
              <div
                className={`mode-menu workspace-menu ${menuUseSheet ? "mode-menu--sheet" : `mode-menu--portal ${dirClass}`}`}
                {...menu.popupProps(
                  "dialog",
                  t(
                    menuOpen === "folder"
                      ? "workspace.folderPicker"
                      : "workspace.branchPicker",
                  ),
                )}
                data-testid={
                  menuOpen === "folder"
                    ? "workspace-folder-menu"
                    : "workspace-branch-menu"
                }
                style={menuStyle}
              >
                {menuOpen === "folder" ? (
                  <>
                    <div className="mode-menu-group-label">
                      {t("workspace.recent")}
                    </div>
                    <input
                      className="mode-menu-filter"
                      data-testid="workspace-recent-filter"
                      value={menuFilter}
                      placeholder={t("workspace.filterRecent")}
                      aria-label={t("workspace.filterRecent")}
                      {...menu.filterProps(filteredRecents.length)}
                      onChange={(event) => setMenuFilter(event.target.value)}
                    />
                    <div
                      className="mode-menu-scroll"
                      {...menu.listProps(
                        t("workspace.recent"),
                        filteredRecents.length,
                      )}
                    >
                      {filteredRecents.map((r) => (
                        <button
                          key={r.path}
                          type="button"
                          {...choiceProps(
                            r.path === currentPath,
                            true,
                            "mode-item workspace-recent-item",
                          )}
                          data-testid={`workspace-recent-row-${r.name}`}
                          title={r.path}
                          onClick={() => {
                            if (r.path !== currentPath) {
                              pickFolder(r.path);
                            } else {
                              closeMenu();
                            }
                          }}
                        >
                          <span className="workspace-recent-name">
                            {r.name}
                          </span>
                          {r.path === currentPath ? (
                            <span
                              className="workspace-recent-check"
                              aria-hidden="true"
                            >
                              ✓
                            </span>
                          ) : null}
                        </button>
                      ))}
                      {filteredRecents.length === 0 ? (
                        <div
                          className="mode-menu-empty"
                          data-testid="workspace-recent-empty"
                          role="status"
                        >
                          {t("workspace.noRecentMatch")}
                        </div>
                      ) : null}
                    </div>
                    <div className="workspace-menu-sep" aria-hidden="true" />
                    <button
                      type="button"
                      data-choice-action
                      className="mode-item workspace-open-folder"
                      data-testid="workspace-open-folder"
                      onClick={() => {
                        closeMenu(false);
                        setFolderModalOpen(true);
                      }}
                    >
                      {t("workspace.openFolder")}
                    </button>
                  </>
                ) : null}
                {menuOpen === "branch" ? (
                  <>
                    <div className="workspace-branch-filter">
                      <input
                        className="mode-menu-filter"
                        data-testid="workspace-branch-filter"
                        value={menuFilter}
                        placeholder={t("workspace.filterBranches")}
                        aria-label={t("workspace.filterBranches")}
                        {...menu.filterProps(filteredBranches.length)}
                        onChange={(event) => setMenuFilter(event.target.value)}
                      />
                      {refreshing ? (
                        <span
                          className="workspace-branch-refreshing"
                          data-testid="workspace-branch-refreshing"
                          role="status"
                        >
                          <span
                            className="workspace-branch-spinner"
                            aria-hidden="true"
                          />
                          <span className="sr-only">
                            {t("workspace.fetchingBranches")}
                          </span>
                        </span>
                      ) : null}
                    </div>
                    {worktreeBlocked || historyBlocked ? (
                      <div className="workspace-branch-warning" role="status">
                        {worktreeStatus === "missing" &&
                        historyStatus === "missing"
                          ? t("capability.gitMissing")
                          : t(
                              `capability.${worktreeBlocked ? worktreeStatus : historyStatus}`,
                            )}
                      </div>
                    ) : null}
                    {refreshFailure ? (
                      <div
                        className="workspace-branch-warning"
                        data-testid="workspace-branch-refresh-warning"
                        role="status"
                        title={refreshFailure.error || undefined}
                      >
                        <span>{t("workspace.fetchFailed")}</span>
                        {firstLine(refreshFailure.error) ? (
                          <span className="workspace-branch-warning-detail">
                            {firstLine(refreshFailure.error)}
                          </span>
                        ) : null}
                      </div>
                    ) : null}
                    <div
                      className="mode-menu-scroll"
                      {...menu.listProps(
                        t("workspace.branchPicker"),
                        filteredBranches.length,
                      )}
                    >
                      {filteredBranches.map(({ name, remoteOnly }) => (
                        <button
                          key={name}
                          type="button"
                          {...choiceProps(
                            name === ctx.branch,
                            true,
                            "mode-item workspace-branch-item",
                          )}
                          title={
                            pickRestriction
                              ? t(`capability.${pickRestriction}`)
                              : remoteOnly
                                ? `${name}\n${t("workspace.remoteOnlyHint")}`
                                : name
                          }
                          data-testid={`workspace-branch-row-${name}`}
                          disabled={!!pickRestriction}
                          onClick={() => {
                            if (name !== ctx.branch) {
                              props.onPickBranch(name, props.worktreePref);
                            }
                            closeMenu();
                          }}
                        >
                          {markSlot ? (
                            <span className="workspace-branch-mark">
                              {remoteOnly ? (
                                <RemoteBranchIcon
                                  label={t("workspace.remoteOnly")}
                                />
                              ) : null}
                            </span>
                          ) : null}
                          <span className="workspace-branch-name">{name}</span>
                        </button>
                      ))}
                      {branches.length === 0 ? (
                        refreshing ? (
                          <div
                            className="mode-menu-empty"
                            data-testid="workspace-branch-refreshing-empty"
                            role="status"
                          >
                            {t("workspace.fetchingBranches")}
                          </div>
                        ) : (
                          <div className="mode-menu-empty" role="status">
                            {t("workspace.noBranches")}
                          </div>
                        )
                      ) : null}
                      {branches.length > 0 && filteredBranches.length === 0 ? (
                        <div
                          className="mode-menu-empty"
                          data-testid="workspace-branch-empty"
                          role="status"
                        >
                          {t("workspace.noBranchesMatch")}
                        </div>
                      ) : null}
                    </div>
                    <div className="workspace-menu-sep" aria-hidden="true" />
                    {props.onCreateBranch ? (
                      <button
                        type="button"
                        data-choice-action
                        className="mode-item workspace-git-action"
                        onClick={() => {
                          closeMenu(false);
                          setGitDialog("create");
                        }}
                      >
                        <span
                          className="workspace-git-action-icon"
                          aria-hidden="true"
                        >
                          <PlusIcon />
                        </span>
                        <span className="workspace-git-action-label">
                          {t("git.createMenu")}
                        </span>
                      </button>
                    ) : null}
                    <button
                      type="button"
                      data-choice-action
                      className="mode-item workspace-git-action"
                      disabled={historyBlocked}
                      title={
                        historyBlocked
                          ? t(`capability.${unavailable ?? historyStatus}`)
                          : undefined
                      }
                      onClick={() => {
                        closeMenu(false);
                        setGitDialog("graph");
                      }}
                    >
                      <span
                        className="workspace-git-action-icon"
                        aria-hidden="true"
                      >
                        <BranchIcon className="" />
                      </span>
                      <span className="workspace-git-action-label">
                        {t("git.graph")}
                      </span>
                    </button>
                  </>
                ) : null}
              </div>
            </>,
            document.body,
          )
        : null}

      {!gitBlocked && gitDialog === "create" && props.onCreateBranch ? (
        <CreateBranchDialog
          onCreate={props.onCreateBranch}
          onClose={closeGitDialog}
        />
      ) : null}
      {!gitBlocked && !historyBlocked && gitDialog === "graph" ? (
        <GitGraphDialog path={ctx.path} onClose={closeGitDialog} />
      ) : null}
      <WorkspaceFolderModal
        open={folderModalOpen}
        startPath={pathParent(ctx.path)}
        onClose={closeFolderModal}
        onPick={pickFolder}
      />
    </div>
  );
}
