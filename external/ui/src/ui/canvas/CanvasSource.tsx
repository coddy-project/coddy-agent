import {
  useEffect,
  useLayoutEffect,
  useRef,
  useSyncExternalStore,
} from "react";
import { copyText } from "../clipboard";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { HttpError } from "../files/api";
import { useT } from "../i18n/I18nProvider";
import {
  canvasWrite,
  type CanvasBoard,
  type CanvasEdge,
  type CanvasItem,
  type CanvasEditResult,
} from "./api";
import type { Rect } from "./camera";
import { edgeShape } from "./jsonCanvas";

type Source = CanvasItem | CanvasEdge;
type Draft = {
  source: Source;
  value: string;
  rect: Rect;
  conflict?: boolean;
  saving?: boolean;
  createdAt?: number;
  error?: string;
};
// Like the prompt draft, a refused save outlives the Files tab. The response
// may arrive after the tab was closed and opened again.
const edits = new Map<string, Draft>();
const listeners = new Set<() => void>();
function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
function store(key: string, value: Draft | null) {
  if (value) edits.set(key, value);
  else edits.delete(key);
  for (const notify of listeners) notify();
}
export function resetSources() {
  edits.clear();
}
function field(s: Source) {
  return !("type" in s) || s.type === "group"
    ? "label"
    : s.type === "link"
      ? "url"
      : s.type;
}
function original(s: Source) {
  // GET omits empty strings. A text card always has text; a label is optional.
  if ("type" in s && s.type === "text") return s.text ?? "";
  return "type" in s ? (s[field(s)] ?? null) : (s.label ?? null);
}
function lookup(board: CanvasBoard, source: Source) {
  return ("type" in source ? board.items : board.edges).find(
    (n) => n.id === source.id,
  );
}
function changed(d: Draft, board: CanvasBoard) {
  const now = lookup(board, d.source);
  if (!now) return d.createdAt === undefined || board.revision >= d.createdAt;
  return (
    now.truncated ||
    field(now) !== field(d.source) ||
    original(now) !== original(d.source)
  );
}

export function useCanvasSource(
  key: string,
  sessionId: string,
  file: string,
  board: CanvasBoard | null,
  readOnly: boolean,
  rects: ReadonlyMap<string, Rect>,
  saved: (r: CanvasEditResult) => void,
  reload: () => void,
) {
  const { t } = useT();
  const draft = useSyncExternalStore(subscribe, () => edits.get(key));
  const conflict =
    draft &&
    (draft.conflict || !!(board && !board.error && changed(draft, board)));
  useEffect(() => {
    if (draft && conflict && !draft.conflict && !draft.saving)
      store(key, { ...draft, conflict: true });
  }, [key, draft, conflict]);
  function begin(source: Source, createdAt?: number) {
    if (readOnly || source.truncated || edits.has(key)) return;
    const mid = "fromNode" in source ? edgeShape(source, rects, 1)?.mid : null;
    const rect =
      "type" in source
        ? source
        : {
            x: (mid?.x ?? 0) - 130,
            y: (mid?.y ?? 0) - 25,
            width: 260,
            height: 50,
          };
    store(key, {
      source,
      value: original(source) ?? "",
      rect,
      ...(createdAt !== undefined ? { createdAt } : {}),
    });
  }
  function cancel() {
    if (!edits.get(key)?.saving) store(key, null);
  }
  function save(force = false) {
    const d = edits.get(key);
    if (
      !d ||
      d.saving ||
      readOnly ||
      !board ||
      (!force && (d.conflict || changed(d, board)))
    )
      return;
    const { source, value } = d;
    if (!force && value === (original(source) ?? "")) {
      cancel();
      return;
    }
    const now = lookup(board, source);
    const prop = field(source);
    if (force && now && (now.truncated || field(now) !== prop)) return;
    const route = "type" in source ? "nodes" : "edges";
    const patch = {
      id: source.id,
      [prop]: prop === "label" && !value ? null : value,
      expect: { [prop]: original(force && now ? now : source) },
    };
    const pending = { ...d, saving: true };
    store(key, pending);
    const write =
      force && !now && "type" in source
        ? canvasWrite(sessionId, file, "nodes", {
            type: source.type,
            x: source.x,
            y: source.y,
            width: source.width,
            height: source.height,
            [prop]: value,
            color: source.color,
          })
        : canvasWrite(sessionId, file, route, { [route]: [patch] }, "PATCH");
    void write.then(
      (result) => {
        if (edits.get(key) === pending) store(key, null);
        saved(result);
      },
      (err: unknown) => {
        if (edits.get(key) === pending)
          store(key, {
            ...d,
            conflict: true,
            error:
              err instanceof HttpError && err.status === 409 ? "" : String(err),
          });
        reload();
      },
    );
  }
  const leave = useRef(save);
  useLayoutEffect(() => {
    leave.current = save;
  });
  useLayoutEffect(() => () => leave.current(), [key]);
  useEscapeCloses(!!draft && !document.fullscreenElement, cancel);
  if (!draft || !board)
    return { begin, active: false, editor: null, notice: null };
  const current = lookup(board, draft.source);
  const r = rects.get(draft.source.id) ?? draft.rect;
  const editor = (
    <textarea
      className="canvas-edit-source"
      data-testid="canvas-edit-source"
      autoFocus
      aria-label={t("canvas.edit.source")}
      style={{
        left: r.x,
        top: r.y,
        width: Math.max(160, r.width),
        height: Math.max(48, r.height),
      }}
      value={draft.value}
      readOnly={readOnly || !!draft.saving}
      onChange={(e) => store(key, { ...draft, value: e.target.value })}
      onBlur={() => save()}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Escape") {
          e.preventDefault();
          cancel();
        } else if (
          e.key === "Enter" &&
          (field(draft.source) !== "text" || e.ctrlKey || e.metaKey)
        ) {
          e.preventDefault();
          save();
        }
      }}
    />
  );
  const notice =
    conflict && !draft.saving ? (
      <div role="alert" className="canvas-edit-notice">
        {draft.error || t("canvas.edit.conflict")}
        <button
          type="button"
          onClick={() =>
            void copyText(draft.value).then((ok) => {
              if (!ok && edits.get(key) === draft)
                store(key, { ...draft, error: t("canvas.edit.copyFailed") });
            })
          }
        >
          {t("canvas.edit.copy")}
        </button>
        {!readOnly &&
        (current
          ? !current.truncated && field(current) === field(draft.source)
          : "type" in draft.source) ? (
          <button type="button" onClick={() => save(true)}>
            {t("canvas.edit.keep")}
          </button>
        ) : null}
        <button type="button" onClick={cancel}>
          {t("canvas.cancel")}
        </button>
      </div>
    ) : null;
  return { begin, active: true, editor, notice };
}
