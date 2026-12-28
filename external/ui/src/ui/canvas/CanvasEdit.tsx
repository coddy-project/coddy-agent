import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent as ReactMouseEvent,
  type KeyboardEvent as ReactKeyboardEvent,
  type RefObject,
} from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { copyText } from "../clipboard";
import { canvasNodeLink, openCanvasNode } from "./nodeLink";
import { letter, useNavigation } from "./CanvasNavigation";
import { CanvasStylePicker } from "./CanvasStylePicker";
import { useT } from "../i18n/I18nProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { HttpError, searchFiles } from "../files/api";
import { openWorkspaceFile } from "../files/fileBus";
import {
  addFrame,
  canvasWrite,
  isCanvasPage,
  isCanvasFile,
  removeFrame,
  type CanvasBoard,
  type CanvasEdge,
  type CanvasEditResult,
  type CanvasItem,
  type CanvasSide,
  type NodeChange,
} from "./api";
import { type Rect } from "./camera";
import { type CameraStore } from "./cameraStore";
import { isNoteFile, safeLinkUrl, type Point } from "./jsonCanvas";
import { boardPoint, interactive, sides, targetId } from "./useCanvasGestures";
import { resetSources, useCanvasSource } from "./CanvasSource";

type Receipt = { token: string; revision: number };
type History = { stack: Receipt[]; pending: number; undoing: boolean };
const histories = new Map<string, History>();
const empty: History = { stack: [], pending: 0, undoing: false };
const listeners = new Set<() => void>();
function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => {
    listeners.delete(notify);
  };
}
function historyFor(key: string) {
  return histories.get(key) ?? empty;
}
function update(key: string, change: Partial<History>) {
  histories.set(key, { ...historyFor(key), ...change });
  for (const notify of listeners) notify();
}
function beginWrite(key: string) {
  update(key, { pending: historyFor(key).pending + 1 });
  return () => update(key, { pending: historyFor(key).pending - 1 });
}
const locked = new Set<string>();
export function resetCanvasEdits() {
  histories.clear();
  locked.clear();
  resetSources();
}
function record(key: string, revision: number, token?: string) {
  const { stack } = historyFor(key);
  if (!token || stack.some((r) => r.token === token)) return;
  // Responses can cross in flight. Undo must follow commit order, not arrival.
  update(key, {
    stack: [...stack, { token, revision }]
      .sort((a, b) => a.revision - b.revision)
      .slice(-50),
  });
}
type Route = Parameters<typeof canvasWrite>[2];
type Menu = {
  at: Point;
  point: Point;
  id?: string | undefined;
  panel?: "file" | "link" | "expand" | "style" | "export" | "connections";
};
function deleteBody(board: CanvasBoard, ids: Set<string>) {
  const frames = board.frames.filter((f) => ids.has(f.id)).map((f) => f.id);
  const nodes = board.items
    .filter((n) => ids.has(n.id))
    .map(
      ({
        id,
        note: _note,
        sketch: _sketch,
        rank: _rank,
        background: _background,
        backgroundStyle: _mode,
        zIndex: _z,
        collapsed: _collapsed,
        truncated,
        ...expect
      }) => {
        if (truncated) {
          delete expect.text;
          delete expect.label;
        }
        const edges = board.edges
          .filter(
            (e) =>
              (e.fromNode === id || e.toNode === id) &&
              !frames.includes(e.fromNode) &&
              !frames.includes(e.toNode),
          )
          .map((e) => e.id);
        return { id, expect, edges };
      },
    );
  const edges = board.edges
    .filter(
      (e) =>
        ids.has(e.id) &&
        !frames.includes(e.fromNode) &&
        !frames.includes(e.toNode),
    )
    .map(({ id, truncated, ...expect }) => {
      if (truncated) delete expect.label;
      return { id, expect };
    });
  return { nodes, edges, frames, stamp: board.stamp };
}
function nextCard(source: Rect, side: CanvasSide) {
  return {
    x: Math.round(
      side === "left"
        ? source.x - 320
        : side === "right"
          ? source.x + source.width + 60
          : source.x + (source.width - 260) / 2,
    ),
    y: Math.round(
      side === "top"
        ? source.y - 200
        : side === "bottom"
          ? source.y + source.height + 60
          : source.y + (source.height - 140) / 2,
    ),
  };
}

type Options = {
  sessionId: string;
  file: string;
  key: string;
  board: CanvasBoard | null;
  reload: () => void;
  camera: CameraStore;
  boardRef: RefObject<HTMLDivElement | null>;
  rects: ReadonlyMap<string, Rect>;
  drawing: boolean;
  readOnly: boolean;
  onRemoved: (id: string) => void;
  onAsk: (item: CanvasItem) => void;
  onDraw: (item: CanvasItem) => void;
  onOpenSource?: (() => void) | undefined;
  fit: Parameters<typeof useNavigation>[0]["fit"];
  fitAll: () => void;
  focusId: string;
  focusSeq: number;
};
export function useCanvasEdit(o: Options) {
  const {
    key,
    sessionId,
    file,
    board,
    reload,
    boardRef,
    camera,
    rects,
    drawing,
  } = o;
  const { t } = useT();
  const [lock, setLock] = useState(locked.has(key));
  const [selection, setSelection] = useState(new Set<string>());
  const [menu, setMenu] = useState<Menu | null>(null);
  const [message, setMessage] = useState("");
  const { stack, pending, undoing } = useSyncExternalStore(subscribe, () =>
    historyFor(key),
  );
  const select = (ids: string[]) => setSelection(new Set(ids));
  const nav = useNavigation({ ...o, selection, select, message: setMessage });
  const [confirm, setConfirm] = useState<{
    action: "delete" | "encapsulate";
    ids: Set<string>;
    stamp: string;
  }>();
  const permanent = o.readOnly || !!board?.readOnly;
  const readOnly = !!nav.slide || permanent || lock || !board || !!board.error;
  useEffect(() => {
    if (!board) return;
    const ids = new Set(
      [...board.frames, ...board.items, ...board.edges].map((n) => n.id),
    );
    setSelection((sel) =>
      [...sel].every((id) => ids.has(id))
        ? sel
        : new Set([...sel].filter((id) => ids.has(id))),
    );
  }, [board]);
  useEffect(() => {
    if (board?.agentUndo) record(key, board.revision, board.agentUndo);
  }, [board?.agentUndo, key]);
  const saved = useCallback(
    (r: CanvasEditResult) => {
      record(key, r.revision, r.undo);
      reload();
      if (r.warning === "trust_prune_failed")
        setMessage(t("canvas.edit.trustWarning"));
      else if (r.skipped?.length)
        setMessage(t("canvas.edit.skipped", { items: r.skipped.join(", ") }));
    },
    [key, reload, t],
  );
  const error = useCallback(
    (err: unknown) => {
      setMessage(
        err instanceof HttpError && err.status === 409
          ? t("canvas.edit.stale")
          : String(err),
      );
      reload();
    },
    [reload, t],
  );
  const source = useCanvasSource(
    key,
    sessionId,
    file,
    board,
    readOnly,
    rects,
    saved,
    reload,
  );
  const write = useCallback(
    (
      route: Route,
      body: unknown,
      method: "POST" | "PATCH" = "POST",
      done?: (r: CanvasEditResult) => void,
      rejected?: () => void,
    ) => {
      if (readOnly || drawing || undoing || source.active)
        return Promise.resolve(false);
      setMessage("");
      const end = beginWrite(key);
      return canvasWrite(sessionId, file, route, body, method)
        .then(
          (r) => {
            saved(r);
            done?.(r);
            return true;
          },
          (err: unknown) => {
            error(err);
            rejected?.();
            return false;
          },
        )
        .finally(end);
    },
    [
      sessionId,
      file,
      key,
      readOnly,
      drawing,
      undoing,
      source.active,
      saved,
      error,
    ],
  );
  const canWrite = !readOnly && !drawing && !source.active && !undoing;
  const token = stack.at(-1)?.token;
  function undo() {
    const current = historyFor(key);
    if (
      !token ||
      !canWrite ||
      current.pending ||
      current.undoing ||
      current.stack.at(-1)?.token !== token
    )
      return;
    update(key, { undoing: true });
    setMessage("");
    const drop = () =>
      update(key, {
        stack: historyFor(key).stack.filter((r) => r.token !== token),
      });
    void canvasWrite(sessionId, file, "restore", { undo: token })
      .then(
        () => {
          drop();
          reload();
        },
        (err: unknown) => {
          if (err instanceof HttpError && err.status === 409) drop();
          error(err);
        },
      )
      .finally(() => update(key, { undoing: false }));
  }
  function create(p: Point, edge?: { from: string; fromSide: CanvasSide }) {
    write("nodes", { type: "text", ...p, edge }, "POST", (r) => {
      if (r.id) {
        select([r.id]);
        source.begin(
          { type: "text", id: r.id, ...p, width: 260, height: 140, text: "" },
          r.revision,
        );
      }
    });
  }
  function clone(ids: string[], dx = 40, dy = 40) {
    write("nodes", { clone: ids, dx, dy }, "POST", (r) => {
      if (r.ids) select(Object.values(r.ids));
    });
  }
  function patch(nodes: NodeChange[], rejected?: () => void) {
    return write("nodes", { nodes }, "PATCH", undefined, rejected);
  }
  function edge(
    fromNode: string,
    fromSide: CanvasSide,
    toNode: string,
    toSide: CanvasSide,
  ) {
    write("edges", { fromNode, fromSide, toNode, toSide });
  }
  async function remove(ids: Set<string>, confirmed = false) {
    if (!board || !canWrite || !ids.size) return;
    if (
      !confirmed &&
      board.items.some((n) => n.type === "group" && ids.has(n.id))
    ) {
      setConfirm({ action: "delete", ids, stamp: board.stamp });
      return;
    }
    const body = deleteBody(board, ids);
    const end = beginWrite(key);
    try {
      if (body.nodes.length || body.edges.length)
        saved(await canvasWrite(sessionId, file, "delete", body));
      for (const id of body.frames) {
        await removeFrame(sessionId, file, id);
        o.onRemoved(id);
      }
      select([]);
      if (body.frames.length) reload();
    } catch (err) {
      error(err);
    } finally {
      end();
    }
  }
  function toggle(id: string, multi: boolean) {
    const ids = multi ? new Set(selection) : new Set<string>();
    if (ids.has(id)) ids.delete(id);
    else ids.add(id);
    setSelection(ids);
  }
  function openMenu(p: Point, id?: string) {
    const el = boardRef.current;
    if (!el || drawing || source.active) return;
    const r = el.getBoundingClientRect();
    setMenu({
      id,
      at: { x: p.x - r.left, y: p.y - r.top },
      point: boardPoint(el, camera, p.x, p.y),
    });
  }
  function context(e: ReactMouseEvent<HTMLDivElement>) {
    const el = e.target as Element;
    if (drawing || interactive(el) || el.closest("img") || source.active)
      return;
    const id = targetId(el);
    if (id || el === e.currentTarget) {
      e.preventDefault();
      openMenu({ x: e.clientX, y: e.clientY }, id);
    }
  }
  function click(e: ReactMouseEvent<HTMLDivElement>) {
    if (drawing || source.active || interactive(e.target as Element)) return;
    const id = targetId(e.target as Element);
    if (
      id &&
      !e.shiftKey &&
      board?.items.some((n) => n.id === id && n.type === "group" && n.collapsed)
    )
      nav.toggleGroup(id);
    else if (id) toggle(id, e.shiftKey);
    else if (e.target === e.currentTarget) select([]);
  }
  function double(e: ReactMouseEvent<HTMLDivElement>) {
    if (!canWrite || interactive(e.target as Element)) return;
    if (e.target === e.currentTarget) {
      create(boardPoint(e.currentTarget, camera, e.clientX, e.clientY));
      return;
    }
    const id = targetId(e.target as Element);
    const it =
      board?.items.find((n) => n.id === id) ??
      board?.edges.find((n) => n.id === id);
    if (it && !("type" in it && it.type === "file")) source.begin(it);
  }
  function keyDown(e: ReactKeyboardEvent<HTMLDivElement>) {
    if (
      drawing ||
      source.active ||
      e.nativeEvent.isComposing ||
      e.defaultPrevented
    )
      return;
    if ((e.ctrlKey || e.metaKey) && letter(e, "z") && !e.shiftKey) {
      e.preventDefault();
      undo();
    } else if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      void remove(selection);
    } else if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
      e.preventDefault();
      menuButton();
    }
  }
  useEscapeCloses(
    !drawing &&
      !source.active &&
      !confirm &&
      !!(menu || selection.size || message || nav.search || nav.slide),
    () => {
      if (menu) close();
      else if (nav.escape()) return;
      else if (message) setMessage("");
      else select([]);
    },
  );
  function menuButton() {
    const el = boardRef.current;
    if (!el) return;
    const box = el.getBoundingClientRect();
    openMenu(
      { x: box.left + box.width / 2, y: box.top + box.height / 2 },
      selection.values().next().value,
    );
  }
  const menuRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!menu || !el || !boardRef.current) return;
    const b = boardRef.current;
    el.style.left = `${Math.max(4, Math.min(menu.at.x, b.clientWidth - el.offsetWidth - 5))}px`;
    el.style.top = `${Math.max(4, Math.min(menu.at.y, b.clientHeight - el.offsetHeight - 5))}px`;
    el.querySelector<HTMLElement>("input,button")?.focus({
      preventScroll: true,
    });
  }, [menu, boardRef]);
  function panel(name: Menu["panel"]) {
    if (menu && name) setMenu({ ...menu, panel: name });
  }
  function close() {
    setMenu(null);
    boardRef.current?.focus({ preventScroll: true });
  }
  const id = menu?.id;
  const item = board?.items.find((n) => n.id === id);
  const line = board?.edges.find((n) => n.id === id);
  const frame = board?.frames.find((n) => n.id === id);
  const target = item ?? line;
  const chosen = id && !selection.has(id) ? new Set([id]) : selection;
  const menuRow = (name: string, action: () => void) => (
    <button
      type="button"
      key={name}
      onClick={() => {
        close();
        action();
      }}
    >
      {t(`canvas.edit.${name}`)}
    </button>
  );
  function pull(dir: "in" | "out") {
    write("links", { node: id, dir }, "POST", (r) => {
      setMessage(
        t("canvas.edit.added", { count: r.added?.length ?? 0 }) +
          (r.skipped?.length
            ? " " + t("canvas.edit.skipped", { items: r.skipped.join(", ") })
            : ""),
      );
    });
  }
  function addFile(path: string) {
    if (!menu || !canWrite) return;
    close();
    if (isCanvasPage(path)) {
      const end = beginWrite(key);
      void addFrame(sessionId, file, { path }).then(reload, error).finally(end);
    } else write("nodes", { type: "file", file: path, ...menu.point });
  }
  function style(value: string | null, attr?: string) {
    const styled = target ?? frame;
    if (!styled) return;
    const change = attr
      ? {
          styleAttributes: { [attr]: value },
          expect: {
            [`styleAttributes.${attr}`]:
              target?.styleAttributes?.[attr] ?? null,
          },
        }
      : { color: value, expect: { color: styled.color ?? null } };
    close();
    const route = line ? "edges" : "nodes";
    write(route, { [route]: [{ id, ...change }] }, "PATCH");
  }
  function organize(action: string, ids: string[]) {
    write("organize", { action, ids, stamp: board?.stamp }, "POST", (r) => {
      if (r.id) select([r.id]);
    });
  }
  async function download(format: "svg" | "png", transparent = false) {
    const el = boardRef.current;
    if (!el || !board) return;
    try {
      const { exportBoard } = await import("./exportBoard");
      await exportBoard(
        {
          ...board,
          items: board.items
            .filter((n) => !nav.hidden.has(n.id))
            .map((n) =>
              n.collapsed
                ? nav.peek.has(n.id)
                  ? { ...n, collapsed: false }
                  : { ...n, height: 36 }
                : n,
            ),
          frames: board.frames.filter((n) => !nav.hidden.has(n.id)),
          edges: nav.edges,
        },
        el,
        chosen,
        format,
        transparent,
      );
    } catch {
      setMessage(t("canvas.edit.exportFailed"));
    }
  }
  function rows() {
    if (!menu) return null;
    if (menu.panel === "expand" && id) {
      const r = rects.get(id);
      return r
        ? sides.map((side) =>
            menuRow(side, () =>
              create(nextCard(r, side), { from: id, fromSide: side }),
            ),
          )
        : null;
    }
    if (menu.panel === "file" || menu.panel === "link")
      return (
        <AddInput
          sessionId={sessionId}
          file={menu.panel === "file"}
          add={(value) => {
            if (menu.panel === "file") addFile(value);
            else {
              close();
              write("nodes", { type: "link", url: value, ...menu.point });
            }
          }}
        />
      );
    if (menu.panel === "style")
      return (
        <CanvasStylePicker
          type={
            line
              ? "edge"
              : frame
                ? "frame"
                : item?.type === "group"
                  ? "group"
                  : "node"
          }
          attributes={target?.styleAttributes}
          change={style}
        />
      );
    if (menu.panel === "export")
      return (
        <>
          {menuRow("svg", () => download("svg"))}
          {menuRow("png", () => download("png"))}
          {menuRow("transparent", () => download("png", true))}
        </>
      );
    if (menu.panel === "connections")
      return (
        <>
          {(["incoming", "outgoing", "both"] as const).map((dir) =>
            menuRow(dir, () =>
              select(
                nav.edges
                  .filter(
                    (e) =>
                      (dir !== "incoming" && chosen.has(e.fromNode)) ||
                      (dir !== "outgoing" && chosen.has(e.toNode)),
                  )
                  .map((e) => e.id),
              ),
            ),
          )}
        </>
      );
    const viewRows = (
      <>
        {menuRow("present", () => nav.present(chosen))}
        <button type="button" onClick={() => panel("export")}>
          {t(
            chosen.size ? "canvas.edit.exportSelection" : "canvas.edit.export",
          )}
        </button>
      </>
    );
    const nodeIds = [...chosen].filter((k) => rects.has(k));
    const start = board?.metadata?.startNode;
    if (!id)
      return (
        <>
          {canWrite ? (
            <>
              {menuRow("new", () => create(menu.point))}
              <button type="button" onClick={() => panel("file")}>
                {t("canvas.edit.file")}
              </button>
              <button type="button" onClick={() => panel("link")}>
                {t("canvas.edit.link")}
              </button>
              {menuRow("group", () =>
                write("nodes", {
                  type: "group",
                  ...menu.point,
                  width: 600,
                  height: 400,
                }),
              )}
            </>
          ) : null}
          {viewRows}
          {!permanent
            ? menuRow(lock ? "unlock" : "lock", () => {
                if (lock) locked.delete(key);
                else locked.add(key);
                setLock(!lock);
              })
            : t("canvas.edit.lock")}
        </>
      );
    return (
      <>
        {menuRow(
          selection.size && !selection.has(id) ? "addSelection" : "select",
          () => toggle(id, !selection.has(id)),
        )}
        {target?.truncated ? (
          <button
            type="button"
            onClick={() => {
              close();
              if (o.onOpenSource) o.onOpenSource();
              else openWorkspaceFile(file);
            }}
          >
            {t("canvas.node.openInFiles")}
          </button>
        ) : null}
        {item?.sketch ? menuRow("ask", () => o.onAsk(item)) : null}
        {rects.has(id) ? (
          <>
            {menuRow("fit", () => nav.show(nodeIds))}
            {menuRow(nav.focus ? "unfocus" : "focus", () =>
              nav.toggleFocus(chosen),
            )}
            {menuRow(
              "copyLink",
              () =>
                void copyText(canvasNodeLink(sessionId, file, id)).then((ok) =>
                  setMessage(
                    t(ok ? "canvas.edit.copied" : "canvas.edit.copyFailed"),
                  ),
                ),
            )}
            {item?.file && isCanvasFile(item.file) && !item.note
              ? menuRow("open", () => openCanvasNode(sessionId, item.file!, ""))
              : null}
            <button type="button" onClick={() => panel("connections")}>
              {t("canvas.edit.connected")}
            </button>
          </>
        ) : null}
        {viewRows}
        {canWrite ? (
          <>
            {item?.type === "group"
              ? menuRow(item.collapsed ? "unfold" : "fold", () =>
                  patch([
                    {
                      id,
                      collapsed: item.collapsed ? null : true,
                      expect: { collapsed: item.collapsed ?? null },
                    },
                  ]),
                )
              : null}
            {line ? (
              menuRow("reverse", () =>
                organize(
                  "reverse",
                  [...chosen].filter((k) => !rects.has(k)),
                ),
              )
            ) : (
              <>
                {menuRow(start === id ? "clearStart" : "start", () =>
                  write(
                    "metadata",
                    {
                      startNode: start === id ? null : id,
                      expect: { startNode: start ?? null },
                    },
                    "PATCH",
                  ),
                )}
                {menuRow("around", () => organize("group", nodeIds))}
                {nodeIds.length === 2
                  ? menuRow(
                      board?.items.some(
                        (n) => n.type === "group" && nodeIds.includes(n.id),
                      )
                        ? "swapPositions"
                        : "swap",
                      () => organize("swap", nodeIds),
                    )
                  : null}
                {nodeIds.length > 1 ? (
                  <>
                    {menuRow("horizontal", () =>
                      organize("horizontal", nodeIds),
                    )}
                    {menuRow("vertical", () => organize("vertical", nodeIds))}
                  </>
                ) : null}
                {menuRow("encapsulate", () =>
                  setConfirm({
                    action: "encapsulate",
                    ids: new Set(nodeIds),
                    stamp: board!.stamp,
                  }),
                )}
              </>
            )}
            {target &&
            !target.truncated &&
            !(item?.file && isCanvasPage(item.file))
              ? menuRow("edit", () =>
                  item?.sketch ? o.onDraw(item) : source.begin(target),
                )
              : null}
            {item?.file && isNoteFile(item.file) ? (
              <>
                {menuRow("out", () => pull("out"))}
                {menuRow("in", () => pull("in"))}
              </>
            ) : null}
            {!line ? (
              <button type="button" onClick={() => panel("expand")}>
                {t("canvas.edit.expand")}
              </button>
            ) : null}
            {item
              ? menuRow("clone", () =>
                  clone([...chosen].filter((k) => rects.has(k))),
                )
              : null}
            {(target || frame) && !item?.sketch ? (
              <button type="button" onClick={() => panel("style")}>
                {t("canvas.edit.style")}
              </button>
            ) : null}
            {menuRow("delete", () => void remove(chosen))}
          </>
        ) : null}
      </>
    );
  }
  const overlay = (
    <>
      {nav.overlay}
      {confirm ? (
        <ConfirmDialog
          open
          container={document.fullscreenElement}
          ariaLabel={t(`canvas.edit.${confirm.action}`)}
          title={t(
            confirm.action === "delete"
              ? "canvas.edit.confirmDelete"
              : "canvas.edit.confirmMove",
          )}
          confirmLabel={t(`canvas.edit.${confirm.action}`)}
          variant="danger"
          onCancel={() => setConfirm(undefined)}
          onConfirm={() => {
            setConfirm(undefined);
            if (!canWrite || !board || board.stamp !== confirm.stamp) {
              setMessage(t("canvas.edit.stale"));
              return;
            }
            if (confirm.action === "delete") void remove(confirm.ids, true);
            else
              write(
                "encapsulate",
                { ids: [...confirm.ids], stamp: confirm.stamp },
                "POST",
                (r) => select(r.id ? [r.id] : []),
              );
          }}
        />
      ) : null}
      {menu ? (
        <>
          <div
            className="canvas-edit-backdrop"
            onPointerDown={close}
            onContextMenu={(e) => {
              e.preventDefault();
              close();
            }}
          />
          <div
            role="dialog"
            aria-label={t("canvas.edit.menu")}
            className="canvas-edit-menu"
            ref={menuRef}
          >
            {rows()}
          </div>
        </>
      ) : null}
      {source.notice ??
        (message ? (
          <div className="canvas-edit-notice" role="status">
            {message}
            <button
              type="button"
              onClick={() => setMessage("")}
              aria-label={t("canvas.cancel")}
            >
              ×
            </button>
          </div>
        ) : null)}
    </>
  );
  const toolbar =
    !drawing && !nav.slide ? (
      <>
        <button
          type="button"
          className="canvas-mode-btn"
          data-testid="canvas-search"
          aria-label={t("canvas.edit.search")}
          title={t("canvas.edit.search")}
          disabled={source.active}
          onClick={nav.find}
        >
          <svg
            width="16"
            height="16"
            viewBox="0 0 24 24"
            stroke="currentColor"
            strokeWidth="2"
            fill="none"
            aria-hidden="true"
          >
            <circle cx="10" cy="10" r="7" />
            <path d="M15 15L22 22" />
          </svg>
        </button>
        <button
          type="button"
          className="canvas-mode-btn"
          title={t("canvas.edit.menu")}
          data-testid="canvas-edit-menu"
          aria-label={t("canvas.edit.menu")}
          disabled={source.active || undoing}
          onClick={menuButton}
        >
          ⋯
        </button>
        {!readOnly ? (
          <button
            type="button"
            className="canvas-mode-btn"
            data-testid="canvas-edit-undo"
            aria-label={t("canvas.edit.undo")}
            title={t("canvas.edit.undo")}
            disabled={!token || !canWrite || pending > 0}
            onMouseDown={(e) => e.preventDefault()}
            onClick={undo}
          >
            ↶
          </button>
        ) : null}
      </>
    ) : null;
  return {
    nav,
    saved,
    error,
    select,
    selection,
    toolbar,
    overlay,
    readOnly,
    canWrite,
    keyboardBlocked: !!(menu || confirm || source.active || nav.search),
    active: source.active,
    editor: source.editor,
    patch,
    remove,
    edge,
    clone,
    click,
    double,
    context,
    keyDown,
    openMenu,
  };
}

function AddInput({
  file,
  sessionId,
  add,
}: {
  file: boolean;
  sessionId: string;
  add: (value: string) => void;
}) {
  const { t } = useT();
  const [value, setValue] = useState("");
  const [paths, setPaths] = useState<string[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!file) return;
    const ac = new AbortController();
    const timer = setTimeout(() => {
      void searchFiles(sessionId, "", value, ac.signal).then(
        (h) => {
          if (!ac.signal.aborted) {
            setPaths(h.filter((p) => p.kind === "file").map((p) => p.path));
            setError("");
          }
        },
        (err: unknown) => {
          if (!ac.signal.aborted) setError(String(err));
        },
      );
    }, 120);
    return () => {
      clearTimeout(timer);
      ac.abort();
    };
  }, [file, sessionId, value]);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (value.trim() && (file || safeLinkUrl(value))) add(value.trim());
      }}
    >
      <label>
        {t(file ? "canvas.edit.file" : "canvas.edit.link")}
        <input
          type={file ? "text" : "url"}
          value={value}
          onChange={(e) => setValue(e.target.value)}
          required
        />
      </label>
      <button
        type="submit"
        disabled={!value.trim() || (!file && !safeLinkUrl(value))}
      >
        {t("canvas.edit.add")}
      </button>
      {error ? <p role="alert">{error}</p> : null}
      {paths.map((path) => (
        <button type="button" key={path} onClick={() => add(path)}>
          {path}
        </button>
      ))}
    </form>
  );
}
