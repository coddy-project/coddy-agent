import React, {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { PanelHelp } from "../PanelHelp";
import { GitDialog } from "./GitDialog";
import { Switch } from "../settings/Switch";
import { createPortal } from "react-dom";
import { SchedulerIconPlus } from "../scheduler/schedulerToolbarIcons";
import {
  cleanPathInput,
  type WorkspaceFolderListing,
} from "./workspaceContext";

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
// ":drives:" pseudo-folder. New folder creates a subfolder of the browsed
// directory (POST /coddy/workspace/folders) and steps into it, so a workspace
// can be started without leaving the SPA for a terminal.
export function WorkspaceFolderModal(props: Props) {
  return props.open ? <FolderBrowser key={props.startPath} {...props} /> : null;
}

function FolderBrowser(props: Props) {
  const { t } = useT();
  const [listing, setListing] = useState<WorkspaceFolderListing | null>(null);
  const [error, setError] = useState("");
  // What the path field shows; empty on the drive level, which has no path.
  const [draft, setDraft] = useState(props.startPath);
  const [browsing, setBrowsing] = useState(false);
  const [creating, setCreating] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  // null means collapsed; an empty string is an open, unfiltered list.
  const [filter, setFilter] = useState<string | null>(null);
  const filterToggleRef = useRef<HTMLButtonElement>(null);
  const filterInputRef = useRef<HTMLInputElement>(null);
  const browseRequest = useRef(0);

  // Keep input typed during the initial load or a Show hidden refresh.
  const adopt = (next: WorkspaceFolderListing, requestedPath = next.path) => {
    const changed = listing
      ? listing.path !== next.path
      : requestedPath !== props.startPath;
    if (next.drives || changed) {
      setFilter(null);
    }
    setListing(next);
    setDraft(next.drives ? "" : next.path);
    setError("");
    setCreating(false);
  };

  const browse = async (path: string, includeHidden = showHidden) => {
    // A pending listing could otherwise replace the parent mid-creation.
    const request = ++browseRequest.current;
    setBrowsing(true);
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
      adopt(next, path);
    } catch {
      if (request === browseRequest.current) {
        setError(t("composer.folderModal.cannotList", { path }));
      }
    } finally {
      if (request === browseRequest.current) setBrowsing(false);
    }
  };

  useEffect(() => {
    void browse(props.startPath);
    // The browser remounts on each opening and start path change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const query = filter?.trim().toLocaleLowerCase();

  useEscapeCloses(!creating, () => {
    if (filter !== null) {
      setFilter(null);
      filterToggleRef.current?.focus();
      return;
    }
    props.onClose();
  });

  const dialogRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (creating) return;
    const dialog = dialogRef.current;
    if (dialog && !dialog.contains(document.activeElement)) {
      dialog.focus({ preventScroll: true });
    }
  });

  // A typed path that has not been visited yet turns the primary button into
  // "Go", so a pasted path is never mistaken for the folder being opened.
  const typed = cleanPathInput(draft);
  const pendingPath = typed && typed !== listing?.path ? typed : "";

  const folders = listing?.folders ?? [];
  const visibleFolders = query
    ? folders.filter((f) => f.name.toLocaleLowerCase().includes(query))
    : folders;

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
        inert={creating}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={t("composer.folderModal.title")}
        data-testid="workspace-folder-modal"
        onKeyDown={(event) => {
          if (event.defaultPrevented) return;
          if (
            event.key === "/" &&
            !event.ctrlKey &&
            !event.altKey &&
            !event.metaKey &&
            !event.nativeEvent.isComposing &&
            event.nativeEvent.keyCode !== 229 &&
            !(event.target instanceof HTMLInputElement) &&
            !listing?.drives
          ) {
            event.preventDefault();
            if (filter === null) setFilter("");
            else filterInputRef.current?.focus();
          }
          if (event.key !== "Tab") return;
          const dialog = event.currentTarget;
          const stops = dialog.querySelectorAll<HTMLElement>(
            'a[href], button:not(:disabled), input:not(:disabled):not([tabindex="-1"])',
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
          <div className="panel-title-row">
            <span className="workspace-modal-title">
              {t("composer.folderModal.title")}
            </span>
            <PanelHelp
              page="surfaces/web-ui#per-session-workspace-folder--branch--worktree"
              newTab
            />
          </div>
          <button
            type="button"
            className="sessions-close"
            aria-label={t("composer.folderModal.close")}
            onClick={props.onClose}
          >
            ×
          </button>
        </div>
        <div className="workspace-modal-path-row">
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
          {!listing?.drives && (
            <button
              type="button"
              ref={filterToggleRef}
              className={`sessions-filter-trigger${filter !== null ? " is-open" : ""}`}
              data-testid="workspace-modal-filter-toggle"
              aria-label={t("composer.folderModal.filterFolders")}
              title={`${t("composer.folderModal.filterFolders")} (/)`}
              aria-expanded={filter !== null}
              aria-keyshortcuts="/"
              onClick={() => setFilter(filter === null ? "" : null)}
            >
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M3 4h18l-7 9v6l-4 2v-8Z" />
              </svg>
            </button>
          )}
        </div>
        {filter !== null ? (
          <div className="workspace-modal-filter-box">
            <input
              ref={filterInputRef}
              autoFocus
              className="mode-menu-filter workspace-modal-filter"
              data-testid="workspace-modal-filter"
              aria-label={t("composer.folderModal.filterFolders")}
              placeholder={t("composer.folderModal.filterFolders")}
              spellCheck={false}
              autoComplete="off"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
            <kbd className="workspace-modal-filter-kbd" aria-hidden="true">
              /
            </kbd>
          </div>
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
            className={emptyMessage ? "mode-menu-empty" : undefined}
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
            disabled={!listing || listing.drives || browsing || creating}
            title={t("composer.folderModal.newFolder")}
            aria-label={t("composer.folderModal.newFolder")}
            onClick={(event) => {
              // Safari does not focus a clicked button. GitDialog restores its opener.
              event.currentTarget.focus();
              setCreating(true);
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
                void browse(listing?.path ?? props.startPath, next);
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
      {creating && listing && (
        <NewFolderDialog
          parent={listing.path}
          onCreated={adopt}
          onClose={() => setCreating(false)}
        />
      )}
    </div>,
    document.body,
  );
}

// Keep typing local to the form: the folder list can have thousands of rows.
function NewFolderDialog(props: {
  parent: string;
  onCreated: (listing: WorkspaceFolderListing) => void;
  onClose: () => void;
}) {
  const { t } = useT();
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useLayoutEffect(() => {
    if (error && !busy) input.current?.focus();
  }, [error, busy]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const folder = name.trim();
    if (!folder || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await fetch("/coddy/workspace/folders", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: props.parent, name: folder }),
      });
      if (res.status === 409) {
        setError(t("composer.folderModal.folderExists", { name: folder }));
      } else if (res.ok) {
        props.onCreated(await res.json());
      } else {
        setError(t("composer.folderModal.cannotCreate", { name: folder }));
      }
    } catch {
      setError(t("composer.folderModal.cannotCreate", { name: folder }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <GitDialog
      title={t("composer.folderModal.newFolder")}
      busy={busy}
      onClose={props.onClose}
    >
      <form
        className="git-create-form workspace-modal-create-form"
        data-testid="workspace-modal-create-form"
        onSubmit={submit}
      >
        <p className="git-dialog-description">
          {t("composer.folderModal.newFolderIn", { path: props.parent })}
        </p>
        <label htmlFor={id}>
          {t("composer.folderModal.newFolderPlaceholder")}
        </label>
        <input
          id={id}
          ref={input}
          data-testid="workspace-modal-new-folder-name"
          spellCheck={false}
          autoComplete="off"
          disabled={busy}
          aria-invalid={!!error}
          aria-describedby={error ? `${id}-error` : undefined}
          value={name}
          onChange={(event) => {
            setName(event.target.value);
            setError("");
          }}
        />
        {error && (
          <p
            id={`${id}-error`}
            className="git-dialog-error"
            role="alert"
            data-testid="workspace-modal-create-error"
          >
            {error}
          </p>
        )}
        <footer className="git-dialog-actions">
          <button
            type="button"
            className="workspace-modal-btn"
            disabled={busy}
            onClick={props.onClose}
          >
            {t("composer.folderModal.cancel")}
          </button>
          <button
            type="submit"
            className="workspace-modal-btn workspace-modal-btn--primary"
            data-testid="workspace-modal-new-folder-create"
            disabled={busy || !name.trim()}
          >
            {t(busy ? "git.creating" : "composer.folderModal.newFolderCreate")}
          </button>
        </footer>
      </form>
    </GitDialog>
  );
}
