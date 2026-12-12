import React, {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { Switch } from "../settings/Switch";
import {
  serverSnapshotTouchOnly,
  snapshotTouchOnly,
  subscribeTouchOnly,
} from "../shellBreakpoint";
import { createPortal } from "react-dom";
import { SchedulerIconPlus } from "../scheduler/schedulerToolbarIcons";
import {
  cleanPathInput,
  type WorkspaceFolderListing,
} from "./workspaceContext";
import { GitDialog } from "./GitDialog";

/** Whether a node takes typed text, so a "/" typed there is a character. */
function takesTypedText(node: Element | null): boolean {
  if (
    node instanceof HTMLTextAreaElement ||
    node instanceof HTMLSelectElement
  ) {
    return true;
  }
  if (node instanceof HTMLInputElement) {
    return !/^(checkbox|radio|button|submit|reset|range|color|file|image)$/.test(
      node.type,
    );
  }
  return node instanceof HTMLElement && node.isContentEditable;
}

type Props = {
  open: boolean;
  // Folder the browser starts in (usually the parent of the current workspace).
  startPath: string;
  onClose: () => void;
  onPick: (path: string) => void;
};

// WorkspaceFolderModal is the project-styled "Open folder" dialog: it browses
// the server-side filesystem via GET /coddy/workspace/folders and picks the
// currently browsed folder with the Open button. The path row is editable, and
// on Windows ".." out of a drive root reaches the drive list served as the
// ":drives:" pseudo-folder. New folder opens a small modal over the browser
// that creates a subfolder of the browsed directory (POST
// /coddy/workspace/folders) and steps into it, so a workspace can be started
// without leaving the SPA for a terminal.
export function WorkspaceFolderModal(props: Props) {
  const { t } = useT();
  const [listing, setListing] = useState<WorkspaceFolderListing | null>(null);
  const [error, setError] = useState("");
  // What the path field shows; empty on the drive level, which has no path.
  const [draft, setDraft] = useState("");
  // The nested "new folder" modal over the browser: shown on demand, holding
  // the typed name and its own failure note. The browser's listing error
  // stays behind it, so a creation failure does not read as a listing error.
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState("");
  const [createError, setCreateError] = useState("");
  const [creatingBusy, setCreatingBusy] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  // The folder-name filter over the listing on screen. Every navigation
  // (adopt) and every open of the dialog starts it empty again.
  const [filter, setFilter] = useState("");
  const filterInputRef = useRef<HTMLInputElement>(null);
  // Whether the filter field holds the cursor: its "/" badge shows only
  // while it does not (and the field is empty), as the Settings search does.
  const [filterFocused, setFilterFocused] = useState(false);
  const touchOnly = useSyncExternalStore(
    subscribeTouchOnly,
    snapshotTouchOnly,
    serverSnapshotTouchOnly,
  );
  const browseRequest = useRef(0);

  // adopt shows a listing the server just answered with, closing the new-folder
  // modal and the filter: both browsing and creating land on a folder the
  // dialog now displays whole. Re-listing the same directory for the
  // Show hidden toggle passes keepFilter instead: the directory did not
  // change, only which rows the server includes, so the query stays.
  const adopt = (next: WorkspaceFolderListing, keepFilter = false) => {
    setListing(next);
    setDraft(next.drives ? "" : next.path);
    setError("");
    setCreating(false);
    setNewName("");
    setCreateError("");
    if (!keepFilter) {
      setFilter("");
    }
  };

  const browse = async (
    path: string,
    includeHidden = showHidden,
    keepFilter = false,
  ) => {
    const request = ++browseRequest.current;
    try {
      const res = await fetch(
        "/coddy/workspace/folders?path=" +
          encodeURIComponent(path) +
          (includeHidden ? "&show_hidden=true" : ""),
      );
      if (!res.ok) {
        if (request === browseRequest.current) {
          setError(t("composer.folderModal.cannotList", { path }));
        }
        return;
      }
      const next = (await res.json()) as WorkspaceFolderListing;
      if (request !== browseRequest.current) {
        return;
      }
      adopt(next, keepFilter);
    } catch {
      if (request === browseRequest.current) {
        setError(t("composer.folderModal.cannotList", { path }));
      }
    }
  };

  // createFolder makes one subfolder of the browsed directory and steps into
  // the listing the server answers with. It shares the browse ticket, so an
  // answer that arrives after the user navigated elsewhere is dropped rather
  // than pulling the dialog back. A name that is already taken keeps the modal
  // open with the typed text, which is what the operator has to correct.
  const createFolder = async () => {
    const name = newName.trim();
    if (!listing || listing.drives || !name || creatingBusy) {
      return;
    }
    const parent = listing.path;
    const request = ++browseRequest.current;
    setCreatingBusy(true);
    setCreateError("");
    try {
      const res = await fetch("/coddy/workspace/folders", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: parent, name }),
      });
      if (request !== browseRequest.current) {
        return;
      }
      if (!res.ok) {
        setCreateError(
          res.status === 409
            ? t("composer.folderModal.folderExists", { name })
            : t("composer.folderModal.cannotCreate", { name }),
        );
        return;
      }
      adopt((await res.json()) as WorkspaceFolderListing);
    } catch {
      if (request === browseRequest.current) {
        setCreateError(t("composer.folderModal.cannotCreate", { name }));
      }
    } finally {
      setCreatingBusy(false);
    }
  };

  // Closing the modal drops the typed name and its failure note; while a
  // creation is in flight it stays (GitDialog guards Escape/backdrop too).
  const closeCreating = () => {
    if (creatingBusy) {
      return;
    }
    setCreating(false);
    setNewName("");
    setCreateError("");
  };

  useEffect(() => {
    if (props.open) {
      setListing(null);
      setError("");
      setDraft(props.startPath);
      setCreating(false);
      setNewName("");
      setCreateError("");
      setCreatingBusy(false);
      setFilter("");
      setShowHidden(false);
      void browse(props.startPath, false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.open, props.startPath]);

  // The trimmed, lower-cased query the listing filter below reads. Escape
  // and the clear button gate on the same value, so a whitespace-only
  // field is empty everywhere and consumes no Escape step.
  const query = filter.trim().toLocaleLowerCase();

  // Escape undoes one step: the folder filter, then the dialog, which it
  // cancels as the close control does. While the new-folder modal is open it
  // owns Escape itself (GitDialog), so this listener stands down.
  useEscapeCloses(props.open && !creating, () => {
    if (query) {
      setFilter("");
      return;
    }
    props.onClose();
  });

  // "/" puts the cursor in the filter, as it does in the Settings search:
  // unless a field already takes typed text (the path field, the new-folder
  // name), a modifier is held, or an IME composition is running. The drive
  // level has no filter field to focus.
  useEffect(() => {
    if (!props.open || creating || listing?.drives) {
      return undefined;
    }
    const onKey = (event: KeyboardEvent) => {
      if (
        event.key !== "/" ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        event.defaultPrevented ||
        event.isComposing ||
        event.keyCode === 229 ||
        takesTypedText(document.activeElement)
      ) {
        return;
      }
      const input = filterInputRef.current;
      if (input !== null && !input.disabled) {
        event.preventDefault();
        input.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [props.open, creating, listing?.drives]);

  const dialogRef = useRef<HTMLDivElement>(null);
  const newFolderNameId = useId();
  useLayoutEffect(() => {
    // While the new-folder modal is open it owns the focus (GitDialog
    // focuses its field and hands focus back to the + button on close);
    // the browser only reclaims a lost focus when no modal stands over it.
    if (creating) {
      return;
    }
    const dialog = dialogRef.current;
    if (dialog && !dialog.contains(document.activeElement)) {
      dialog.focus({ preventScroll: true });
    }
  });

  if (!props.open) {
    return null;
  }

  // A typed path that has not been visited yet turns the primary button into
  // "Go", so a pasted path is never mistaken for the folder being opened.
  const typed = cleanPathInput(draft);
  const pendingPath = typed && typed !== listing?.path ? typed : "";

  // The filter narrows the listing already on screen by folder name
  // (case-insensitive substring, the recent-folders semantics); it reads
  // nothing from disk, so nothing is fetched per keystroke.
  const visibleFolders = query
    ? (listing?.folders || []).filter((f) =>
        f.name.toLocaleLowerCase().includes(query),
      )
    : listing?.folders || [];

  // The one empty-state line under the rows, or "" while rows (or an error)
  // stand there. It is rendered into a status region mounted for the whole
  // dialog (below), so reaching it is announced instead of appearing muted
  // with its own mount.
  const emptyMessage =
    !listing || error || visibleFolders.length > 0
      ? ""
      : listing.drives
        ? t("composer.folderModal.noDrives")
        : query
          ? t("composer.folderModal.noMatch")
          : t("composer.folderModal.noSubfolders");

  return createPortal(
    <div
      className="workspace-modal-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          props.onClose();
        }
      }}
    >
      <div
        className="workspace-modal"
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={t("composer.folderModal.title")}
        data-testid="workspace-folder-modal"
        onKeyDown={(event) => {
          if (event.key !== "Tab" || event.defaultPrevented) return;
          const dialog = event.currentTarget;
          const stops = dialog.querySelectorAll<HTMLElement>(
            'button:not(:disabled), input:not(:disabled):not([tabindex="-1"])',
          );
          const first = stops[0];
          const last = stops[stops.length - 1];
          if (
            (event.shiftKey &&
              (event.target === first || event.target === dialog)) ||
            (!event.shiftKey && event.target === last)
          ) {
            event.preventDefault();
            (event.shiftKey ? last : first)?.focus();
          }
        }}
      >
        <div className="sessions-head workspace-modal-head">
          <span className="workspace-modal-title">
            {t("composer.folderModal.title")}
          </span>
          <button
            type="button"
            className="sessions-close"
            aria-label={t("composer.folderModal.close")}
            onClick={props.onClose}
          >
            ×
          </button>
        </div>
        <input
          className="workspace-modal-path"
          data-testid="workspace-modal-path"
          aria-label={t("composer.folderModal.pathLabel")}
          spellCheck={false}
          autoComplete="off"
          placeholder={
            listing?.drives
              ? t("composer.folderModal.drivesPlaceholder")
              : t("composer.folderModal.pathPlaceholder")
          }
          title={listing?.path || props.startPath}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && pendingPath) {
              e.preventDefault();
              void browse(pendingPath);
            }
          }}
        />
        {!listing?.drives ? (
          <div className="workspace-modal-filter-box">
            <input
              ref={filterInputRef}
              className="mode-menu-filter workspace-modal-filter"
              data-testid="workspace-modal-filter"
              aria-label={t("composer.folderModal.filterFolders")}
              placeholder={t("composer.folderModal.filterFolders")}
              spellCheck={false}
              autoComplete="off"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              onFocus={() => setFilterFocused(true)}
              onBlur={() => setFilterFocused(false)}
            />
            {!touchOnly && !filterFocused && filter === "" ? (
              <kbd className="workspace-modal-filter-kbd" aria-hidden="true">
                /
              </kbd>
            ) : null}
          </div>
        ) : null}
        {creating && listing ? (
          <GitDialog
            title={t("composer.folderModal.newFolder")}
            busy={creatingBusy}
            onClose={closeCreating}
          >
            <form
              className="git-create-form workspace-modal-create-form"
              data-testid="workspace-modal-create-form"
              onSubmit={(event) => {
                event.preventDefault();
                if (!creatingBusy) {
                  void createFolder();
                }
              }}
            >
              <p className="git-dialog-description">
                {t("composer.folderModal.newFolderIn", {
                  path: listing.path,
                })}
              </p>
              <label htmlFor={newFolderNameId}>
                {t("composer.folderModal.newFolderPlaceholder")}
              </label>
              <input
                id={newFolderNameId}
                className="workspace-modal-new-name"
                data-testid="workspace-modal-new-folder-name"
                placeholder={t("composer.folderModal.newFolderPlaceholder")}
                spellCheck={false}
                autoComplete="off"
                disabled={creatingBusy}
                aria-invalid={!!createError}
                value={newName}
                onChange={(e) => {
                  setNewName(e.target.value);
                  setCreateError("");
                }}
              />
              {createError ? (
                <p
                  className="git-dialog-error"
                  role="alert"
                  data-testid="workspace-modal-create-error"
                >
                  {createError}
                </p>
              ) : null}
              <footer className="git-dialog-actions">
                <button
                  type="button"
                  className="workspace-modal-btn"
                  disabled={creatingBusy}
                  onClick={closeCreating}
                >
                  {t("composer.folderModal.cancel")}
                </button>
                <button
                  type="submit"
                  className="workspace-modal-btn workspace-modal-btn--primary"
                  data-testid="workspace-modal-new-folder-create"
                  disabled={creatingBusy || !newName.trim()}
                >
                  {t(
                    creatingBusy
                      ? "git.creating"
                      : "composer.folderModal.newFolderCreate",
                  )}
                </button>
              </footer>
            </form>
          </GitDialog>
        ) : null}
        <div className="workspace-modal-list">
          {error ? <div className="mode-menu-empty">{error}</div> : null}
          {listing && listing.path !== listing.parent ? (
            <button
              type="button"
              className="workspace-modal-row workspace-modal-row--up"
              data-testid="workspace-modal-up"
              onClick={() => void browse(listing.parent)}
            >
              ..
            </button>
          ) : null}
          {visibleFolders.map((f) => (
            <button
              key={f.path}
              type="button"
              className={
                "workspace-modal-row" +
                (f.hidden ? " workspace-modal-row--hidden" : "")
              }
              data-testid={`workspace-modal-row-${f.name}`}
              title={f.path}
              onClick={() => void browse(f.path)}
            >
              <span
                className={
                  "workspace-chip-icon" +
                  (f.symlink && !listing?.drives
                    ? " workspace-modal-symlink-icon"
                    : "")
                }
                aria-hidden="true"
              >
                {listing?.drives ? (
                  <svg
                    viewBox="0 0 16 16"
                    width="12"
                    height="12"
                    fill="currentColor"
                  >
                    <path d="M2 3.25c0-.41.34-.75.75-.75h10.5c.41 0 .75.34.75.75v5.25H1.5V3.25Zm-.5 6.25h13c.28 0 .5.22.5.5v2.75c0 .41-.34.75-.75.75H1.75a.75.75 0 0 1-.75-.75V10c0-.28.22-.5.5-.5Zm10.25 1.25a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Z" />
                  </svg>
                ) : f.symlink ? (
                  // The folder glyph with a bent arrow cut out of its body
                  // (evenodd, so no mask and no id repeated per row): a link
                  // to a folder, not the folder itself.
                  <svg
                    viewBox="0 0 16 16"
                    width="12"
                    height="12"
                    fill="currentColor"
                    fillRule="evenodd"
                  >
                    <path d="M1.75 2.5h4.3l1.4 1.5h6.8c.41 0 .75.34.75.75v8c0 .41-.34.75-.75.75H1.75a.75.75 0 0 1-.75-.75v-9.5c0-.41.34-.75.75-.75ZM12.75 7.75 9.25 4.75v2h-5V12h2V8.75h3v2Z" />
                  </svg>
                ) : (
                  <svg
                    viewBox="0 0 16 16"
                    width="12"
                    height="12"
                    fill="currentColor"
                  >
                    <path d="M1.75 2.5h4.3l1.4 1.5h6.8c.41 0 .75.34.75.75v8c0 .41-.34.75-.75.75H1.75a.75.75 0 0 1-.75-.75v-9.5c0-.41.34-.75.75-.75Z" />
                  </svg>
                )}
              </span>
              <span className="workspace-modal-row-name">{f.name}</span>
              {f.symlink && f.target ? (
                <span className="workspace-modal-row-target">→ {f.target}</span>
              ) : null}
            </button>
          ))}
          <div
            className={emptyMessage ? "mode-menu-empty" : "sr-only"}
            data-testid="workspace-modal-no-match"
            role="status"
          >
            {emptyMessage}
          </div>
        </div>
        <div
          className="workspace-modal-actions"
          data-testid="workspace-modal-actions"
        >
          <button
            type="button"
            className="workspace-modal-btn workspace-modal-btn--add"
            data-testid="workspace-modal-new-folder"
            disabled={!listing || Boolean(listing.drives) || creating}
            title={t("composer.folderModal.newFolder")}
            aria-label={t("composer.folderModal.newFolder")}
            onClick={() => {
              setCreating(true);
              setNewName("");
              setCreateError("");
            }}
          >
            <SchedulerIconPlus />
          </button>
          <label className="workspace-modal-show-hidden">
            <Switch
              dataTestId="workspace-modal-show-hidden"
              checked={showHidden}
              ariaLabel={t("composer.folderModal.showHidden")}
              onChange={(next) => {
                setShowHidden(next);
                if (listing) {
                  // Same directory, only its hidden rows change: the typed
                  // filter stays over the re-listed folders.
                  void browse(listing.path, next, true);
                }
              }}
            />
            <span>{t("composer.folderModal.showHidden")}</span>
          </label>
          <button
            type="button"
            className="workspace-modal-btn"
            data-testid="workspace-modal-cancel"
            onClick={props.onClose}
          >
            {t("composer.folderModal.cancel")}
          </button>
          <button
            type="button"
            className="workspace-modal-btn workspace-modal-btn--primary"
            data-testid="workspace-modal-open"
            disabled={!listing || (!pendingPath && Boolean(listing.drives))}
            onClick={() => {
              if (pendingPath) {
                void browse(pendingPath);
                return;
              }
              if (listing && !listing.drives) {
                props.onPick(listing.path);
              }
            }}
          >
            {pendingPath
              ? t("composer.folderModal.go")
              : t("composer.folderModal.open")}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
