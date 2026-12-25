import { PanelHelp } from "../PanelHelp";
import {
  discardFileEditingIn,
  endFileEditing,
  mutateWithFileEditing,
  moveFileEditingIn,
  useFileEditing,
} from "./fileEditing";
import {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { addFrame, isCanvasFile, isCanvasPage } from "../canvas/api";
import type { CanvasChatProps } from "../canvas/CanvasBoard";
import { hasDrawGuard, leaveDraw } from "../canvas/drawGuard";
import { copyText } from "../clipboard";
import { useT } from "../i18n/I18nProvider";
import { Chevron } from "../components/Chevron";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { useRightDockEscape } from "../components/useRightDock";
import { composerAutoFocusAllowed } from "../chat/composerFocus";
import { onEnvironmentSwitch } from "../env/remoteEnv";
import { phoneMaxWidthMediaQuery } from "../shellBreakpoint";
import { FileEntryDialog } from "./FileEntryDialog";
import { FilePreview, folderOf, nameOf } from "./FilePreview";
import {
  mediaUrl,
  mutateWorkspaceEntry,
  readTree,
  rereadTree,
  searchFiles,
} from "./api";
import { nameInset, rowInset } from "./treeGeometry";
import {
  previewKindOf,
  readPreviewPrefs,
  writePreviewPrefs,
} from "./previewPrefs";
import type { FileEntry, FileHit, TreePage } from "./api";
import {
  IconExpand,
  IconFile,
  IconFolder,
  IconFolderSmall,
  IconMore,
  IconRestore,
  IconSearch,
  IconTree,
} from "./windowIcons";

// A .canvas file's board is code a chat needs only once one is open: a chunk
// of its own (features/web_ui_diagrams.feature holds app.js to a budget).
const CanvasBoard = lazy(() => import("../canvas/CanvasBoard"));

/** A frame of a .canvas file to show, asked for again whenever seq moves. */
export interface CanvasFocus {
  file: string;
  frame: string;
  seq: number;
}

const idleCanvas: CanvasChatProps = {
  epoch: 0,
  busy: false,
  onSend: (_text, giveBack) => giveBack(),
  onStop: () => {},
};

/** The files a window had open, per chat and workspace, for the life of the page. */
interface OpenFiles {
  tabs: string[];
  active: string;
  /** The line each open file was on. */
  lines: Record<string, number>;
}
const openFilesMemory = new Map<string, OpenFiles>();

/** Forgets every chat's open files: another environment, or a fresh test. */
export function forgetOpenFiles(): void {
  openFilesMemory.clear();
}

// The paths of one server mean nothing on another.
onEnvironmentSwitch(forgetOpenFiles);

// A chat's workspace is chosen once, before its first message, so the chat
// alone names its files; the window remounts when it learns the folder.
function memoryKey(sessionId: string): string {
  return sessionId;
}

/** The last segment of the workspace folder, the way the window names it. */
/** A phone shows the tree or a file, one at a time (styles/screens/_files-narrow.scss). */
function onPhone(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia(phoneMaxWidthMediaQuery).matches
  );
}

function folderName(path: string): string {
  const trimmed = path.replace(/[\\/]+$/, "");
  return trimmed.split(/[\\/]/).pop() || trimmed;
}

/**
 * The Files window: the session's workspace in a window over the chat, opened
 * the way the documentation is (the views menu of the chat header, a file path
 * in the conversation, Ctrl+Shift+F, the composer's Files chip, the address
 * `#/s/<id>/files?path=&line=`).
 *
 * The tree on the left loads one folder at a time; its filter searches the
 * whole workspace by name. A file picked there, or a path clicked in the
 * conversation, opens in a tab on the right, and the tabs outlive the window
 * for the life of the page, so reopening it finds the files where they were.
 */
export function FilesView(props: {
  sessionId: string;
  /** The session's workspace folder: named under the title, and the scope of the search. */
  workspacePath?: string;
  /** The file to show, and its line: an address or a link asked for it. */
  initialPath?: string;
  initialLine?: number;
  /** Bumps with every request to show a file, so a path asked for again opens again. */
  openSeq?: number;
  /** Bumps when a tool call of the turn finishes, so open files are checked again. */
  toolActivity?: number;
  onClose: () => void;
  /** Reports the file and line on show, for the address. */
  onNavigate?: (path: string, line: number) => void;
  /** What a .canvas file's board needs of the chat: its turn, its prompts,
   *  how a message of the board goes. */
  canvas?: CanvasChatProps;
  /** The frame the agent's last show points at. */
  canvasFocus?: CanvasFocus;
}) {
  const { t } = useT();
  const { sessionId } = props;
  const workspacePath = props.workspacePath || "";
  const key = memoryKey(sessionId);

  const [tabs, setTabs] = useState<string[]>(() => {
    const kept = openFilesMemory.get(key)?.tabs ?? [];
    const asked = props.initialPath || "";
    return asked && !kept.includes(asked) ? [...kept, asked] : kept;
  });
  const [active, setActive] = useState<string>(
    () => props.initialPath || openFilesMemory.get(key)?.active || "",
  );
  // The line on show per open file: an address names one, a tab keeps its own.
  const [lines, setLines] = useState<Record<string, number>>(() => ({
    ...(openFilesMemory.get(key)?.lines ?? {}),
    ...(props.initialPath
      ? { [props.initialPath]: props.initialLine || 1 }
      : {}),
  }));
  // On a phone a file asked for by its address shows at once, not under the tree.
  const [treeOpen, setTreeOpen] = useState(
    () =>
      !(onPhone() && (props.initialPath || openFilesMemory.get(key)?.active)),
  );
  const [expandedWindow, setExpandedWindow] = useState(false);
  const [hidden, setHidden] = useState(false);
  const [readOnly, setReadOnly] = useState<Set<string>>(new Set());
  const [selectedEntry, setSelectedEntry] = useState<{
    path: string;
    kind: "file" | "directory";
  } | null>(() =>
    props.initialPath ? { path: props.initialPath, kind: "file" } : null,
  );
  const [entryDialog, setEntryDialog] = useState<{
    action: "create" | "rename";
    kind: "file" | "directory";
    path: string;
  } | null>(null);
  const [entryBusy, setEntryBusy] = useState(false);
  const [entryError, setEntryError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<{
    path: string;
    kind: "file" | "directory";
  } | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  const currentFiles = useRef({ tabs, active, lines });
  currentFiles.current = { tabs, active, lines };
  const { onClose, onNavigate } = props;
  const navigateRef = useRef(onNavigate);
  navigateRef.current = onNavigate;
  const pendingLeave = useRef<{
    proceed: () => void;
    keep: (() => void) | undefined;
  } | null>(null);
  const activeEditor = useFileEditing(sessionId, active);
  const [wrap, setWrap] = useState(true);
  // Whether an SVG and an HTML file show what they draw or their source,
  // remembered in this browser for every file of the kind.
  const [previewPrefs, setPreviewPrefs] = useState(readPreviewPrefs);
  const canvasPreviewRef = useRef(previewPrefs.canvas);
  canvasPreviewRef.current = previewPrefs.canvas;
  const [canvasOverrides, setCanvasOverrides] = useState<Set<string>>(() =>
    props.canvasFocus?.file === props.initialPath && props.initialPath
      ? new Set([props.initialPath])
      : new Set(),
  );
  const lastOpenSeq = useRef(props.openSeq);
  const clearCanvasOverride = useCallback((path: string) => {
    setCanvasOverrides((prev) => {
      if (!prev.has(path)) return prev;
      const next = new Set(prev);
      next.delete(path);
      return next;
    });
  }, []);
  const [epoch, setEpoch] = useState(0);
  const [menuOpen, setMenuOpen] = useState(false);
  const [notice, setNotice] = useState("");
  // The frame a board opens on: the agent's last show, or a page this window
  // just put on a canvas.
  const [focus, setFocus] = useState<CanvasFocus>(
    () => props.canvasFocus ?? { file: "", frame: "", seq: 0 },
  );
  const askedFocus = props.canvasFocus;

  const filterRef = useRef<HTMLInputElement | null>(null);
  const moreRef = useRef<HTMLButtonElement | null>(null);

  useEffect(
    () => () => {
      pendingLeave.current = null;
    },
    [],
  );

  const afterDraw = useCallback((proceed: () => void, keep?: () => void) => {
    const pending = pendingLeave.current;
    if (pending) {
      // The address can change while the dialog is up. Follow only the most
      // recent external request, without asking again.
      if (keep) Object.assign(pending, { proceed, keep });
      return;
    }
    if (!hasDrawGuard()) {
      proceed();
      return;
    }
    const request = { proceed, keep };
    pendingLeave.current = request;
    const finish = (discard: boolean) => {
      if (pendingLeave.current !== request) return;
      pendingLeave.current = null;
      if (discard) request.proceed();
      else request.keep?.();
    };
    void leaveDraw().then(finish, (err: unknown) => {
      if (pendingLeave.current !== request) return;
      setNotice(err instanceof Error ? err.message : String(err));
      finish(false);
    });
  }, []);

  useEffect(() => {
    const kept: Record<string, number> = {};
    for (const path of tabs) if (lines[path]) kept[path] = lines[path];
    openFilesMemory.set(key, { tabs, active, lines: kept });
  }, [key, tabs, active, lines]);

  // Opened without a file, the window shows the one it was on; the address
  // learns it, so a reload comes back to it.
  useEffect(() => {
    if (!props.initialPath && active)
      props.onNavigate?.(active, lines[active] || 1);
    // Once, as the window opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A path clicked in the conversation while the window is open opens it here.
  const askedPath = props.initialPath || "";
  const askedLine = props.initialLine || 1;
  const askedSeq = props.openSeq;
  useEffect(() => {
    if (!askedPath) return;
    const sameFile = currentFiles.current.active === askedPath;
    const freshOpen = lastOpenSeq.current !== askedSeq || !sameFile;
    lastOpenSeq.current = askedSeq;
    const opensSource =
      freshOpen && askedFocus?.file !== askedPath && !canvasPreviewRef.current;
    const openAskedFile = () => {
      // A tab switch already selected its file before the address caught up.
      if (freshOpen && askedFocus?.file !== askedPath)
        clearCanvasOverride(askedPath);
      if (askedFocus) {
        setFocus(askedFocus);
        setCanvasOverrides((prev) => new Set(prev).add(askedFocus.file));
      }
      setTabs((prev) =>
        prev.includes(askedPath) ? prev : [...prev, askedPath],
      );
      setActive(askedPath);
      if (onPhone()) setTreeOpen(false);
      setLines((prev) => ({ ...prev, [askedPath]: askedLine }));
    };
    if (sameFile && !opensSource && !pendingLeave.current?.keep) {
      openAskedFile();
    } else {
      afterDraw(openAskedFile, () => {
        const { active, lines } = currentFiles.current;
        navigateRef.current?.(active, lines[active] || 1);
      });
    }
  }, [
    askedPath,
    askedLine,
    askedSeq,
    askedFocus,
    afterDraw,
    clearCanvasOverride,
  ]);

  // The filter takes the focus as the window opens, unless that would open an
  // on-screen keyboard; closing gives the focus back to whatever opened it.
  useEffect(() => {
    const opener =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    if (composerAutoFocusAllowed()) {
      filterRef.current?.focus({ preventScroll: true });
    }
    return () => {
      if (opener?.isConnected) opener.focus({ preventScroll: true });
    };
  }, []);

  // Escape closes the window when nothing nearer took it: the filter clears
  // itself first, the menu closes itself first.
  const closeWindow = useCallback(
    () => afterDraw(onClose),
    [afterDraw, onClose],
  );
  useRightDockEscape(true, closeWindow);
  useEscapeCloses(menuOpen, () => {
    setMenuOpen(false);
    moreRef.current?.focus({ preventScroll: true });
  });

  const lineOf = (path: string) => lines[path] || 1;

  const open = (path: string, line = 1) => {
    const proceed = () => {
      clearCanvasOverride(path);
      setTabs((prev) => (prev.includes(path) ? prev : [...prev, path]));
      setActive(path);
      setSelectedEntry({ path, kind: "file" });
      if (onPhone()) setTreeOpen(false);
      setLines((prev) => ({ ...prev, [path]: line }));
      navigateRef.current?.(path, line);
    };
    if (path === currentFiles.current.active && previewPrefs.canvas) proceed();
    else afterDraw(proceed);
  };

  const show = (path: string) => {
    const proceed = () => {
      setActive(path);
      setSelectedEntry({ path, kind: "file" });
      navigateRef.current?.(path, currentFiles.current.lines[path] || 1);
    };
    if (path === active) proceed();
    else afterDraw(proceed);
  };

  const closeTab = (path: string) => {
    const proceed = () => {
      clearCanvasOverride(path);
      const { tabs, active, lines } = currentFiles.current;
      const at = tabs.indexOf(path);
      const rest = tabs.filter((p) => p !== path);
      setTabs(rest);
      if (path === active) {
        const next = rest[Math.min(at, rest.length - 1)] || "";
        setActive(next);
        navigateRef.current?.(next, lines[next] || 1);
      }
    };
    if (path === active) afterDraw(proceed);
    else proceed();
  };

  const entryTarget =
    selectedEntry ?? (active ? { path: active, kind: "file" as const } : null);
  const createFolder =
    selectedEntry?.kind === "directory" ? selectedEntry.path : "";

  const remapEntryPath = (path: string, from: string, to: string) => {
    if (path === from) return to;
    return path.startsWith(`${from}/`)
      ? `${to}${path.slice(from.length)}`
      : path;
  };

  const submitEntryDialog = async (name: string) => {
    const dialog = entryDialog;
    if (!dialog || entryBusy) return;
    setEntryBusy(true);
    setEntryError("");
    try {
      const ok = await mutateWithFileEditing(sessionId, "", async () => {
        if (dialog.action === "create") {
          const target = dialog.path ? `${dialog.path}/${name}` : name;
          await mutateWorkspaceEntry(sessionId, {
            action: "create",
            kind: dialog.kind,
            path_rel: target,
          });
          setEntryDialog(null);
          setSelectedEntry({ path: target, kind: dialog.kind });
          setEpoch((n) => n + 1);
          if (dialog.kind === "file") open(target);
          return true;
        }
        const to = `${folderOf(dialog.path)}${name}`;
        await mutateWorkspaceEntry(sessionId, {
          action: "rename",
          kind: dialog.kind,
          path_rel: dialog.path,
          new_name: name,
        });
        moveFileEditingIn(sessionId, dialog.path, to);
        const remap = (path: string) => remapEntryPath(path, dialog.path, to);
        setTabs((prev) => prev.map(remap));
        setLines((prev) => {
          const next: Record<string, number> = {};
          for (const [path, line] of Object.entries(prev))
            next[remap(path)] = line;
          return next;
        });
        setReadOnly((prev) => new Set([...prev].map(remap)));
        const { active, lines } = currentFiles.current;
        if (active) {
          const nextActive = remap(active);
          if (nextActive !== active) {
            setActive(nextActive);
            props.onNavigate?.(
              nextActive,
              lines[nextActive] || lines[active] || 1,
            );
          }
        }
        setSelectedEntry((prev) =>
          prev
            ? { ...prev, path: remap(prev.path) }
            : { path: to, kind: dialog.kind },
        );
        setEntryDialog(null);
        setEpoch((n) => n + 1);
        return true;
      });
      if (!ok) setEntryError(t("files.entry.draftConflict"));
    } catch (err) {
      setEntryError(err instanceof Error ? err.message : String(err));
    } finally {
      setEntryBusy(false);
    }
  };

  const deleteSelectedEntry = async () => {
    const target = deleteTarget;
    if (!target || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteError("");
    try {
      const ok = await mutateWithFileEditing(sessionId, "", async () => {
        await mutateWorkspaceEntry(sessionId, {
          action: "delete",
          kind: target.kind,
          path_rel: target.path,
        });
        discardFileEditingIn(sessionId, target.path);
        const affected = (path: string) =>
          path === target.path || path.startsWith(`${target.path}/`);
        const { tabs, active, lines } = currentFiles.current;
        const rest = tabs.filter((path) => !affected(path));
        const activeAt = tabs.findIndex((path) => path === active);
        setTabs(rest);
        setLines((prev) => {
          const next = { ...prev };
          for (const path of Object.keys(next))
            if (affected(path)) delete next[path];
          return next;
        });
        setReadOnly((prev) => {
          const next = new Set<string>();
          for (const path of prev) if (!affected(path)) next.add(path);
          return next;
        });
        if (active && affected(active)) {
          const nextActive =
            rest[Math.min(Math.max(activeAt, 0), rest.length - 1)] || "";
          setActive(nextActive);
          props.onNavigate?.(
            nextActive,
            nextActive ? lines[nextActive] || 1 : 1,
          );
        }
        setSelectedEntry((prev) => (prev && affected(prev.path) ? null : prev));
        setDeleteTarget(null);
        setEpoch((n) => n + 1);
        return true;
      });
      if (!ok) setDeleteError(t("files.entry.draftConflict"));
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleteBusy(false);
    }
  };

  const download = async () => {
    if (!active) return;
    try {
      const url = await mediaUrl(sessionId, active, true);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.rel = "noopener noreferrer";
      anchor.referrerPolicy = "no-referrer";
      anchor.click();
    } catch (err) {
      setNotice(err instanceof Error ? err.message : String(err));
    }
  };

  const copyPath = () => {
    if (active) void copyText(active);
  };

  // Tabs whose names collide say which folder they come from.
  const repeatedNames = useMemo(() => {
    const seen = new Map<string, number>();
    for (const path of tabs) {
      const name = nameOf(path);
      seen.set(name, (seen.get(name) || 0) + 1);
    }
    return seen;
  }, [tabs]);

  const workspaceName = workspacePath ? folderName(workspacePath) : "";
  const activeKind = active ? previewKindOf(active) : null;
  const showingPreview = activeKind
    ? previewPrefs[activeKind] ||
      (activeKind === "canvas" && canvasOverrides.has(active))
    : false;
  const togglePreview = () => {
    if (!activeKind) return;
    const proceed = () => {
      const next = { ...previewPrefs, [activeKind]: !showingPreview };
      clearCanvasOverride(active);
      setPreviewPrefs(next);
      writePreviewPrefs(next);
    };
    if (activeKind === "canvas" && showingPreview) afterDraw(proceed);
    else proceed();
  };

  return (
    <div
      className={"files-dock-cluster" + (expandedWindow ? " is-expanded" : "")}
      data-testid="files-view"
      role="dialog"
      aria-label={t("files.title")}
    >
      <div className="files-header">
        <div className="files-title-block">
          <button
            type="button"
            className={"files-icon-btn" + (treeOpen ? " is-active" : "")}
            data-testid="files-toggle-tree"
            aria-pressed={treeOpen}
            aria-label={t(treeOpen ? "files.hideTree" : "files.showTree")}
            title={t(treeOpen ? "files.hideTree" : "files.showTree")}
            onClick={() => setTreeOpen((v) => !v)}
          >
            <IconTree />
          </button>
          <div className="files-title-text">
            <div className="panel-title-row">
              <h2 className="files-title">{t("files.title")}</h2>
              <PanelHelp page="surfaces/web-ui#workspace-files" newTab />
            </div>
            {workspaceName ? (
              <p
                className="files-subtitle"
                title={t("files.workspace", { path: workspacePath })}
              >
                {workspaceName}
              </p>
            ) : null}
          </div>
        </div>
        <div className="files-actions">
          <div className="files-more-host">
            <button
              type="button"
              ref={moreRef}
              className={"files-icon-btn" + (menuOpen ? " is-active" : "")}
              data-testid="files-more"
              aria-label={t("files.more")}
              title={t("files.more")}
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={() => setMenuOpen((v) => !v)}
            >
              <IconMore />
            </button>
            {menuOpen ? (
              <>
                <button
                  type="button"
                  className="mode-menu-backdrop"
                  aria-hidden="true"
                  tabIndex={-1}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    setMenuOpen(false);
                  }}
                />
                <div
                  className="mode-menu files-more-menu"
                  role="menu"
                  aria-label={t("files.more")}
                >
                  <button
                    type="button"
                    role="menuitem"
                    className="mode-item files-menu-item"
                    data-testid="files-new-file"
                    onClick={() => {
                      setEntryError("");
                      setEntryDialog({
                        action: "create",
                        kind: "file",
                        path: createFolder,
                      });
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden />
                    {t("files.menu.newFile")}
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mode-item files-menu-item"
                    data-testid="files-new-folder"
                    onClick={() => {
                      setEntryError("");
                      setEntryDialog({
                        action: "create",
                        kind: "directory",
                        path: createFolder,
                      });
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden />
                    {t("files.menu.newFolder")}
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mode-item files-menu-item"
                    data-testid="files-rename"
                    disabled={!entryTarget}
                    onClick={() => {
                      if (!entryTarget) return;
                      setEntryError("");
                      setEntryDialog({
                        action: "rename",
                        kind: entryTarget.kind,
                        path: entryTarget.path,
                      });
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden />
                    {t("files.menu.rename")}
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="mode-item files-menu-item"
                    data-testid="files-delete"
                    disabled={!entryTarget}
                    onClick={() => {
                      if (!entryTarget) return;
                      setDeleteError("");
                      setDeleteTarget(entryTarget);
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden />
                    {t("files.menu.delete")}
                  </button>
                  <div className="files-menu-sep" role="separator" />
                  <button
                    type="button"
                    role="menuitemcheckbox"
                    aria-checked={hidden}
                    className="mode-item files-menu-item"
                    onClick={() => {
                      setHidden((v) => !v);
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden>
                      {hidden ? "✓" : ""}
                    </span>
                    {t("files.hidden")}
                  </button>
                  <button
                    type="button"
                    role="menuitemcheckbox"
                    aria-checked={wrap}
                    className="mode-item files-menu-item"
                    onClick={() => {
                      setWrap((v) => !v);
                      setMenuOpen(false);
                    }}
                  >
                    <span className="files-menu-check" aria-hidden>
                      {wrap ? "✓" : ""}
                    </span>
                    {t("files.wrap")}
                  </button>
                  {active && (readOnly.has(active) || activeEditor) ? (
                    <button
                      type="button"
                      role="menuitemcheckbox"
                      aria-checked={readOnly.has(active)}
                      className="mode-item files-menu-item"
                      onClick={() => {
                        const path = active;
                        if (readOnly.has(path)) {
                          setReadOnly((previous) => {
                            const next = new Set(previous);
                            next.delete(path);
                            return next;
                          });
                        } else {
                          void endFileEditing(sessionId, path, () => {
                            setReadOnly((previous) =>
                              new Set(previous).add(path),
                            );
                            setEpoch((n) => n + 1);
                          });
                        }
                        setMenuOpen(false);
                      }}
                    >
                      <span className="files-menu-check" aria-hidden>
                        {readOnly.has(active) ? "✓" : ""}
                      </span>
                      {t("files.menu.readOnly")}
                    </button>
                  ) : null}
                  {activeKind ? (
                    <button
                      type="button"
                      role="menuitemcheckbox"
                      aria-checked={showingPreview}
                      className="mode-item files-menu-item"
                      data-testid="files-preview"
                      onClick={() => {
                        togglePreview();
                        setMenuOpen(false);
                      }}
                    >
                      <span className="files-menu-check" aria-hidden>
                        {showingPreview ? "✓" : ""}
                      </span>
                      {t("files.preview")}
                    </button>
                  ) : null}
                  {active ? (
                    <>
                      <div className="files-menu-sep" role="separator" />
                      <button
                        type="button"
                        role="menuitem"
                        className="mode-item files-menu-item"
                        onClick={() => {
                          setMenuOpen(false);
                          setEpoch((n) => n + 1);
                        }}
                      >
                        <span className="files-menu-check" aria-hidden />
                        {t("files.reload")}
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        className="mode-item files-menu-item"
                        onClick={() => {
                          setMenuOpen(false);
                          copyPath();
                        }}
                      >
                        <span className="files-menu-check" aria-hidden />
                        {t("files.copyPath")}
                      </button>
                      <button
                        type="button"
                        role="menuitem"
                        className="mode-item files-menu-item"
                        data-testid="files-download"
                        onClick={() => {
                          setMenuOpen(false);
                          void download();
                        }}
                      >
                        <span className="files-menu-check" aria-hidden />
                        {t("files.download")}
                      </button>
                      {isCanvasPage(active) ? (
                        <button
                          type="button"
                          role="menuitem"
                          className="mode-item files-menu-item"
                          data-testid="files-open-on-canvas"
                          onClick={() => {
                            setMenuOpen(false);
                            // The page joins the chat's canvas (a new
                            // canvas/<folder>.canvas when it has none) as a
                            // frame of its own, or the frame it already has,
                            // and that file opens on it.
                            void addFrame(sessionId, "", { path: active }).then(
                              (res) => {
                                open(res.file);
                                setCanvasOverrides((prev) =>
                                  new Set(prev).add(res.file),
                                );
                                setFocus((f) => ({
                                  file: res.file,
                                  frame: res.frame.id,
                                  seq: f.seq + 1,
                                }));
                              },
                              (err: unknown) =>
                                setNotice(
                                  err instanceof Error
                                    ? err.message
                                    : String(err),
                                ),
                            );
                          }}
                        >
                          <span className="files-menu-check" aria-hidden />
                          {t("canvas.openOnCanvas")}
                        </button>
                      ) : null}
                    </>
                  ) : null}
                </div>
              </>
            ) : null}
          </div>
          <button
            type="button"
            className={"files-icon-btn" + (expandedWindow ? " is-active" : "")}
            data-testid="files-expand"
            aria-pressed={expandedWindow}
            aria-label={t(expandedWindow ? "files.restore" : "files.expand")}
            title={t(expandedWindow ? "files.restore" : "files.expand")}
            onClick={() => setExpandedWindow((v) => !v)}
          >
            {expandedWindow ? <IconRestore /> : <IconExpand />}
          </button>
          <button
            type="button"
            className="sessions-close files-close"
            data-testid="files-close"
            aria-label={t("files.close")}
            onClick={closeWindow}
          >
            ×
          </button>
        </div>
      </div>
      <div
        className={
          "files-layout" +
          (treeOpen ? " has-tree" : "") +
          (active ? " has-file" : "")
        }
      >
        {treeOpen ? (
          <FilesSidebar
            sessionId={sessionId}
            workspacePath={workspacePath}
            hidden={hidden}
            active={active}
            selected={selectedEntry?.path || ""}
            epoch={epoch}
            activity={props.toolActivity || 0}
            filterRef={filterRef}
            onOpen={(path) => open(path)}
            onSelect={(path, kind) => setSelectedEntry({ path, kind })}
          />
        ) : null}
        <section className="files-main" aria-label={t("files.openFiles")}>
          {notice ? (
            <p role="alert" className="files-note">
              {notice}
            </p>
          ) : null}
          {tabs.length > 0 ? (
            <TabStrip active={active} count={tabs.length}>
              {tabs.map((path) => {
                const name = nameOf(path);
                const repeated = (repeatedNames.get(name) || 0) > 1;
                return (
                  <div
                    key={path}
                    className={
                      "files-tab" + (path === active ? " is-active" : "")
                    }
                    title={path}
                  >
                    <button
                      type="button"
                      role="tab"
                      aria-selected={path === active}
                      className="files-tab-name"
                      onClick={() => show(path)}
                      onAuxClick={(e) => {
                        if (e.button === 1) closeTab(path);
                      }}
                    >
                      {name}
                      {repeated ? (
                        <span className="files-tab-dir">
                          {" "}
                          {folderOf(path).replace(/\/$/, "")}
                        </span>
                      ) : null}
                    </button>
                    <button
                      type="button"
                      className="files-tab-close"
                      aria-label={t("files.closeTab", { name })}
                      onClick={() => closeTab(path)}
                    >
                      ×
                    </button>
                  </div>
                );
              })}
            </TabStrip>
          ) : null}
          {active && isCanvasFile(active) && showingPreview ? (
            <Suspense fallback={null}>
              <CanvasBoard
                key={active}
                sessionId={sessionId}
                file={active}
                focusFrameId={focus.file === active ? focus.frame : ""}
                focusSeq={focus.file === active ? focus.seq : 0}
                {...(props.canvas ?? idleCanvas)}
                onClose={closeWindow}
                onOpenSource={togglePreview}
              />
            </Suspense>
          ) : active ? (
            <FilePreview
              key={active}
              sessionId={sessionId}
              path={active}
              line={lineOf(active)}
              wrap={wrap}
              previewOnly={readOnly.has(active)}
              preview={activeKind ? previewPrefs[activeKind] : false}
              epoch={epoch}
              activity={props.toolActivity || 0}
            />
          ) : (
            <div className="files-empty" data-testid="files-empty">
              <IconFolder />
              <p className="files-empty-title">{t("files.empty.title")}</p>
              <p className="files-empty-hint">{t("files.empty.hint")}</p>
            </div>
          )}
        </section>
      </div>
      {entryDialog ? (
        <FileEntryDialog
          title={
            entryDialog.action === "create"
              ? t(
                  entryDialog.kind === "file"
                    ? "files.entry.newFile"
                    : "files.entry.newFolder",
                )
              : t("files.entry.renameTitle", {
                  name: nameOf(entryDialog.path),
                })
          }
          description={
            entryDialog.action === "create"
              ? entryDialog.path
                ? t("files.entry.createInFolder", { folder: entryDialog.path })
                : t("files.entry.createInRoot")
              : t("files.entry.renameDescription")
          }
          initialName={
            entryDialog.action === "rename" ? nameOf(entryDialog.path) : ""
          }
          submitLabel={
            entryDialog.action === "create"
              ? t("files.entry.create")
              : t("files.entry.rename")
          }
          busy={entryBusy}
          error={entryError}
          onSubmit={submitEntryDialog}
          onClose={() => {
            if (!entryBusy) {
              setEntryDialog(null);
              setEntryError("");
            }
          }}
        />
      ) : null}
      {deleteTarget ? (
        <ConfirmDialog
          open
          title={t("files.entry.deleteTitle", {
            name: nameOf(deleteTarget.path),
          })}
          message={t(
            deleteTarget.kind === "directory"
              ? "files.entry.deleteDirectory"
              : "files.entry.deleteFile",
          )}
          confirmLabel={t("common.delete")}
          cancelLabel={t("common.cancel")}
          variant="danger"
          ariaLabel={t("files.entry.deleteTitle", {
            name: nameOf(deleteTarget.path),
          })}
          confirming={deleteBusy}
          onConfirm={() => void deleteSelectedEntry()}
          onCancel={() => {
            if (!deleteBusy) {
              setDeleteTarget(null);
              setDeleteError("");
            }
          }}
          dataTestId="files-delete-confirm"
        >
          {deleteError ? (
            <p className="git-dialog-error" role="alert">
              {deleteError}
            </p>
          ) : null}
        </ConfirmDialog>
      ) : null}
    </div>
  );
}

/**
 * The strip of open files. Tabs that do not fit scroll sideways, with no
 * scrollbar and no arrows: the wheel turned over the strip moves it sideways,
 * a finger swipes it, an end that has more fades out, and the tab on show is
 * brought into view whenever it changes.
 */
function TabStrip(props: {
  active: string;
  count: number;
  children: React.ReactNode;
}) {
  const { t } = useT();
  const stripRef = useRef<HTMLDivElement | null>(null);
  const [ends, setEnds] = useState({ left: false, right: false });

  const measure = useCallback(() => {
    const strip = stripRef.current;
    if (!strip) return;
    const left = strip.scrollLeft > 1;
    const right = strip.scrollLeft + strip.clientWidth < strip.scrollWidth - 1;
    setEnds((prev) =>
      prev.left === left && prev.right === right ? prev : { left, right },
    );
  }, []);

  useEffect(() => {
    const strip = stripRef.current;
    if (!strip) return undefined;
    measure();
    // A vertical wheel over the strip moves it sideways; the page under it
    // does not scroll. Not passive, so the default can be held back.
    const onWheel = (event: WheelEvent) => {
      if (Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
      if (strip.scrollWidth <= strip.clientWidth) return;
      event.preventDefault();
      strip.scrollLeft += event.deltaY;
      measure();
    };
    strip.addEventListener("wheel", onWheel, { passive: false });
    const ro =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(measure);
    ro?.observe(strip);
    return () => {
      strip.removeEventListener("wheel", onWheel);
      ro?.disconnect();
    };
  }, [measure]);

  // The tab on show is brought into the strip's view, by the strip alone, so
  // nothing around the window scrolls with it.
  useLayoutEffect(() => {
    const strip = stripRef.current;
    const tab = strip?.querySelector<HTMLElement>(".files-tab.is-active");
    if (!strip || !tab) return;
    const start = tab.offsetLeft;
    const end = start + tab.offsetWidth;
    if (start < strip.scrollLeft)
      strip.scrollLeft = Math.max(0, start - TAB_MARGIN_PX);
    else if (end > strip.scrollLeft + strip.clientWidth) {
      strip.scrollLeft = end - strip.clientWidth + TAB_MARGIN_PX;
    }
    measure();
  }, [props.active, props.count, measure]);

  return (
    <div className="files-tabs-bar">
      <div
        ref={stripRef}
        className={
          "files-tabs" +
          (ends.left ? " has-more-left" : "") +
          (ends.right ? " has-more-right" : "")
        }
        role="tablist"
        aria-label={t("files.openFiles")}
        onScroll={measure}
      >
        {props.children}
      </div>
    </div>
  );
}

/** How much room a tab brought into view keeps from the strip's edge. */
const TAB_MARGIN_PX = 8;

/**
 * The left column of the window: the filter over the tree. The tree reads one
 * folder at a time; the filter asks the workspace index, so it finds a file in
 * a folder nobody opened.
 */
function FilesSidebar(props: {
  sessionId: string;
  workspacePath: string;
  hidden: boolean;
  active: string;
  selected: string;
  epoch: number;
  activity: number;
  filterRef: React.RefObject<HTMLInputElement | null>;
  onOpen: (path: string) => void;
  onSelect: (path: string, kind: "file" | "directory") => void;
}) {
  const { t } = useT();
  const { sessionId, hidden } = props;
  const [directories, setDirectories] = useState<Map<string, TreePage>>(
    new Map(),
  );
  const [expanded, setExpanded] = useState(new Set([""]));
  const [treeError, setTreeError] = useState("");
  const [filter, setFilter] = useState("");
  const [hits, setHits] = useState<FileHit[] | null>(null);
  const [searching, setSearching] = useState(false);

  // The latest tree, for a refresh that should not restart on every expansion.
  const expandedRef = useRef(expanded);
  expandedRef.current = expanded;
  const directoriesRef = useRef(directories);
  directoriesRef.current = directories;

  // Coming back to the page reads the open folders again: a tool or another
  // program may have added or removed files meanwhile.
  const [focusTick, setFocusTick] = useState(0);
  useEffect(() => {
    const refresh = () => setFocusTick((n) => n + 1);
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, []);

  // Every open folder, read again as far as it was read (the pages "Load
  // more" added stay). A folder that is gone or refused is folded away rather
  // than failing the rest of the tree.
  useEffect(() => {
    const abort = new AbortController();
    const dirs = [...expandedRef.current];
    void Promise.allSettled(
      dirs.map((dir) =>
        rereadTree(
          sessionId,
          dir,
          directoriesRef.current.get(dir)?.entries.length || 0,
          hidden,
          abort.signal,
        ),
      ),
    ).then((results) => {
      if (abort.signal.aborted) return;
      const gone = new Set<string>();
      results.forEach((result, i) => {
        if (result.status === "rejected") gone.add(dirs[i]!);
      });
      setTreeError(
        gone.has("")
          ? String((results[dirs.indexOf("")] as PromiseRejectedResult).reason)
          : "",
      );
      // Merged, not replaced: a folder opened or paged while this read was on
      // its way keeps what it loaded.
      setDirectories((prev) => {
        const next = new Map(prev);
        results.forEach((result, i) => {
          if (result.status === "fulfilled") next.set(dirs[i]!, result.value);
          else next.delete(dirs[i]!);
        });
        return next;
      });
      if (gone.size > 0) {
        setExpanded((prev) => {
          const kept = new Set(
            [...prev].filter((d) => d === "" || !gone.has(d)),
          );
          return kept.size === prev.size ? prev : kept;
        });
      }
    });
    return () => abort.abort();
  }, [sessionId, hidden, props.epoch, props.activity, focusTick]);

  // A folder opened for the first time is read on its own; the others stay.
  const load = (dirs: string[]) => {
    for (const dir of dirs) {
      if (directoriesRef.current.has(dir)) continue;
      void readTree(sessionId, dir, "", hidden).then(
        (page) => setDirectories((prev) => new Map(prev).set(dir, page)),
        () =>
          setExpanded((prev) => {
            const next = new Set(prev);
            next.delete(dir);
            return next;
          }),
      );
    }
  };

  const query = filter.trim();
  useEffect(() => {
    // The hits of the query before are never shown for this one.
    setHits(null);
    if (!query) {
      setSearching(false);
      return;
    }
    const abort = new AbortController();
    setSearching(true);
    const timer = window.setTimeout(() => {
      void searchFiles(sessionId, props.workspacePath, query, abort.signal)
        .then((found) => {
          if (!abort.signal.aborted) setHits(found);
        })
        .catch(() => {
          if (!abort.signal.aborted) setHits([]);
        })
        .finally(() => {
          if (!abort.signal.aborted) setSearching(false);
        });
    }, 120);
    return () => {
      window.clearTimeout(timer);
      abort.abort();
    };
  }, [sessionId, props.workspacePath, query]);

  const toggle = (dir: string) => {
    const opening = !expanded.has(dir);
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(dir)) next.delete(dir);
      else next.add(dir);
      return next;
    });
    if (opening) load([dir]);
  };

  // A folder found by the filter opens in the tree with every folder above it.
  const reveal = (dir: string) => {
    setFilter("");
    const parts = dir.split("/");
    const chain = parts.map((_, i) => parts.slice(0, i + 1).join("/"));
    setExpanded((prev) => new Set([...prev, ...chain]));
    load(chain);
  };

  const loadMore = async (dir: string, page: TreePage) => {
    try {
      const next = await readTree(sessionId, dir, page.next_cursor, hidden);
      setDirectories((prev) => {
        const current = prev.get(dir);
        // A refresh read the folder again meanwhile: its rows already go on
        // from somewhere else, and these would repeat them.
        if (current && current.next_cursor !== page.next_cursor) return prev;
        return new Map(prev).set(dir, {
          ...next,
          entries: [...(current ?? page).entries, ...next.entries],
        });
      });
    } catch (err) {
      setTreeError(String(err));
    }
  };

  const row = (entry: FileEntry, depth: number) => {
    const isDir = entry.kind === "directory";
    const isLink = entry.kind === "symlink";
    const unopenable = isLink || entry.kind === "special";
    return (
      <li key={entry.path_rel} role="none">
        <button
          type="button"
          role="treeitem"
          aria-expanded={isDir ? expanded.has(entry.path_rel) : undefined}
          aria-selected={entry.path_rel === props.selected}
          className={
            "files-tree-row" +
            (entry.path_rel === props.active ? " is-active" : "") +
            (entry.path_rel === props.selected ? " is-selected" : "")
          }
          style={{ paddingLeft: rowInset(depth) }}
          title={isLink ? t("files.link") : entry.path_rel}
          disabled={unopenable}
          onClick={() => {
            if (isDir) {
              props.onSelect(entry.path_rel, "directory");
              toggle(entry.path_rel);
            } else props.onOpen(entry.path_rel);
          }}
        >
          <span className="files-tree-glyph" aria-hidden>
            {isDir ? (
              <Chevron open={expanded.has(entry.path_rel)} />
            ) : (
              <IconFile path={entry.path_rel} />
            )}
          </span>
          <span className="files-tree-name">{entry.name}</span>
          {isLink ? (
            <span className="files-tree-link" aria-hidden>
              ↗
            </span>
          ) : null}
        </button>
        {isDir && expanded.has(entry.path_rel)
          ? level(entry.path_rel, depth + 1)
          : null}
      </li>
    );
  };

  const level = (dir: string, depth: number): React.ReactNode => {
    const page = directories.get(dir);
    if (!page) return null;
    return (
      <ul className="files-tree-level" role={depth ? "group" : "tree"}>
        {page.entries.map((entry) => row(entry, depth))}
        {page.has_more ? (
          <li role="none">
            <button
              type="button"
              className="files-tree-more"
              style={{ paddingLeft: nameInset(depth) }}
              onClick={() => void loadMore(dir, page)}
            >
              {t("files.moreEntries")}
            </button>
          </li>
        ) : null}
      </ul>
    );
  };

  return (
    <aside className="files-sidebar">
      <div className="files-filter">
        <IconSearch />
        <input
          ref={props.filterRef}
          type="search"
          value={filter}
          placeholder={t("files.search")}
          aria-label={t("files.search")}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setFilter(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape" && filter) {
              // This Escape is the filter's: the window stays for the next one.
              e.preventDefault();
              setFilter("");
            }
          }}
        />
      </div>
      <div className="files-tree" data-testid="files-tree">
        {treeError ? (
          <p role="alert" className="files-note">
            {treeError}
          </p>
        ) : null}
        {hits ? (
          hits.length > 0 ? (
            <ul
              className="files-tree-level"
              role="listbox"
              aria-label={t("files.search")}
            >
              {hits.map((hit) => (
                <li key={`${hit.kind}:${hit.path}`} role="none">
                  <button
                    type="button"
                    role="option"
                    aria-selected={hit.path === props.active}
                    className={
                      "files-tree-row files-hit" +
                      (hit.path === props.active ? " is-active" : "")
                    }
                    title={hit.path}
                    onClick={() =>
                      hit.kind === "directory"
                        ? reveal(hit.path)
                        : props.onOpen(hit.path)
                    }
                  >
                    <span className="files-tree-glyph" aria-hidden>
                      {hit.kind === "directory" ? (
                        <IconFolderSmall />
                      ) : (
                        <IconFile path={hit.path} />
                      )}
                    </span>
                    <span className="files-tree-name">{hit.path}</span>
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="files-note">
              {searching ? t("files.searching") : t("files.noMatches")}
            </p>
          )
        ) : query ? (
          <p className="files-note">{t("files.searching")}</p>
        ) : (
          level("", 0)
        )}
      </div>
    </aside>
  );
}
