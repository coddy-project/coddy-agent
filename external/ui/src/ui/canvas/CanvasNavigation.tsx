import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react";
import type { CanvasBoard, CanvasEdge, CanvasFrame, CanvasItem } from "./api";
import type { Rect } from "./camera";
import { useT } from "../i18n/I18nProvider";
import { arrowStep } from "./useCanvasNudge";

type Node = CanvasItem | CanvasFrame;
type Entry = Node | CanvasEdge;
function title(n: Entry) {
  if ("path" in n) return n.title || n.path;
  if ("fromNode" in n) return n.label || n.id;
  return n.label || n.text || n.file || n.url || n.id;
}
export function letter(e: Pick<KeyboardEvent, "key" | "code">, key: string) {
  return /^[a-z]$/i.test(e.key)
    ? e.key.toLowerCase() === key
    : e.code === `Key${key.toUpperCase()}`;
}
function contains(g: Rect, n: Rect) {
  return (
    g.x < n.x &&
    g.y < n.y &&
    g.x + g.width > n.x + n.width &&
    g.y + g.height > n.y + n.height
  );
}
export function neighbour(n: Node, nodes: Node[], key: string) {
  const vertical = key === "ArrowUp" || key === "ArrowDown";
  const axis = vertical ? "y" : "x",
    len = vertical ? "height" : "width",
    other = vertical ? "x" : "y",
    span = vertical ? "width" : "height";
  const forward = key === "ArrowRight" || key === "ArrowDown";
  let best: Node | undefined,
    gap = Infinity,
    distance = Infinity;
  for (const c of nodes) {
    if (c === n || ("type" in c && c.type !== "file" && c.type !== "text"))
      continue;
    if (c[other] >= n[other] + n[span] || n[other] >= c[other] + c[span])
      continue;
    const d = forward ? c[axis] - n[axis] - n[len] : n[axis] - c[axis] - c[len];
    if (d < 0 || d > gap) continue;
    const centers = Math.hypot(
      c.x - n.x + (c.width - n.width) / 2,
      c.y - n.y + (c.height - n.height) / 2,
    );
    if (d < gap || centers < distance) {
      best = c;
      gap = d;
      distance = centers;
    }
  }
  return best;
}

type Walk = { visited: string[]; travelled: string[] };
// Advanced Canvas records only choices at forks. Back pops a choice even
// when the most recent step followed the only outgoing edge.
export function nextStep(edges: CanvasEdge[], walk: Walk) {
  const out = edges.filter((e) => e.fromNode === walk.visited.at(-1));
  if (!out.length) return;
  out.sort((a, b) =>
    a.label && b.label
      ? a.label.localeCompare(b.label)
      : Number(!!b.label) - Number(!!a.label),
  );
  const edge = out.find((e) => !walk.travelled.includes(e.id)) ?? out.at(-1)!;
  return { edge, fork: out.length > 1 };
}
function Search({
  entries,
  notes,
  choose,
  close,
}: {
  entries: Entry[];
  notes: Map<string, string>;
  choose: (entry: Entry) => void;
  close: () => void;
}) {
  const { t } = useT();
  const [query, setQuery] = useState("");
  const q = query.trim().toLowerCase();
  const matches = [];
  let first: Entry | undefined;
  for (const n of entries) {
    if (!q) break;
    const text = [title(n), notes.get(n.id), "path" in n ? n.path : ""].join(
      " ",
    );
    const at = text.toLowerCase().indexOf(q);
    if (at < 0) continue;
    first ??= n;
    const begin = Math.max(0, at - 28);
    matches.push(
      <button type="button" key={n.id} onClick={() => choose(n)}>
        {begin ? "…" : ""}
        {text.slice(begin, begin + 120)}
        {"truncated" in n && n.truncated ? ` (${t("canvas.edit.cut")})` : ""}
      </button>,
    );
    if (matches.length === 100) break;
  }
  return (
    <div
      role="dialog"
      aria-label={t("canvas.edit.search")}
      className="canvas-edit-menu canvas-find"
      onPointerDown={(e) => e.stopPropagation()}
    >
      <div>
        <input
          autoFocus
          type="search"
          value={query}
          aria-label={t("canvas.edit.search")}
          placeholder={t("canvas.edit.search")}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (first && e.key === "Enter" && !e.nativeEvent.isComposing)
              choose(first);
          }}
        />
        <button type="button" aria-label={t("canvas.cancel")} onClick={close}>
          ×
        </button>
      </div>
      {matches.length ? matches : q ? t("canvas.edit.noResults") : null}
    </div>
  );
}

export function useNavigation(o: {
  board: CanvasBoard | null;
  selection: Set<string>;
  select: (ids: string[]) => void;
  fit: (rects: Node[]) => void;
  boardRef: RefObject<HTMLDivElement | null>;
  message: (s: string) => void;
  focusId: string;
  focusSeq: number;
  fitAll: () => void;
}) {
  const { board, selection, select, fit, boardRef } = o;
  const { t } = useT();
  const [search, setSearch] = useState(false);
  const [focus, setFocus] = useState(false);
  const [peek, setPeek] = useState(new Set<string>());
  const [walk, setWalk] = useState<Walk>();
  const notes = useRef(new Map<string, string>());
  const [, refreshNotes] = useState(0);
  const onNote = useCallback((id: string, text: string) => {
    if (notes.current.get(id) === text) return;
    if (text) notes.current.set(id, text);
    else notes.current.delete(id);
    refreshNotes((n) => n + 1);
  }, []);
  const nodes = useMemo(
    () => (board ? [...board.items, ...board.frames] : []),
    [board],
  );
  const byId = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  const folded = useMemo(
    () =>
      board?.items.filter(
        (n) => n.type === "group" && n.collapsed && !peek.has(n.id),
      ) ?? [],
    [board, peek],
  );
  const hidden = useMemo(() => {
    const ids = new Set<string>();
    for (const g of folded)
      for (const n of nodes) if (contains(g, n)) ids.add(n.id);
    return ids;
  }, [nodes, folded]);
  useEffect(() => {
    if (!selection.size) setFocus(false);
    if ([...selection].some((id) => hidden.has(id)))
      select([...selection].filter((id) => !hidden.has(id)));
  }, [selection, hidden]);
  const visible = useMemo(
    () =>
      nodes
        .filter((n) => !hidden.has(n.id))
        .map((n) =>
          "type" in n && n.collapsed && !peek.has(n.id)
            ? { ...n, height: 36 }
            : n,
        ),
    [nodes, hidden, peek],
  );
  const edges = useMemo(
    () =>
      board?.edges.filter(
        (e) => !hidden.has(e.fromNode) && !hidden.has(e.toNode),
      ) ?? [],
    [board, hidden],
  );
  function toggleGroup(id: string) {
    setPeek((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    select([]);
  }
  function show(ids: string[]) {
    const targets = ids.flatMap((id) => byId.get(id) ?? []);
    const parents = folded.filter((g) => targets.some((n) => contains(g, n)));
    const revealed = new Set([...peek, ...parents.map((n) => n.id)]);
    if (parents.length) setPeek(revealed);
    fit(
      targets.map((n) =>
        "type" in n && n.collapsed && !revealed.has(n.id)
          ? { ...n, height: 36 }
          : n,
      ),
    );
  }
  function choose(n: Entry) {
    select([n.id]);
    show("fromNode" in n ? [n.fromNode, n.toNode] : [n.id]);
    closeSearch();
  }
  function closeSearch() {
    setSearch(false);
    boardRef.current?.focus({ preventScroll: true });
  }
  const last = useRef("");
  useEffect(() => {
    if (!board || !o.focusId) return;
    const key = `${o.focusId}:${o.focusSeq}`;
    if (last.current === key) return;
    last.current = key;
    const target = byId.get(o.focusId);
    if (target) {
      select([target.id]);
      show([target.id]);
    } else {
      o.message(t("canvas.edit.missing"));
      o.fitAll();
    }
  }, [board, o.focusId, o.focusSeq]);
  const current = walk?.visited.at(-1);
  const slide = current ? byId.get(current) : undefined;
  const next = walk && board ? nextStep(board.edges, walk) : undefined;
  const start = board?.metadata?.startNode;
  function present(ids: Set<string>) {
    const first =
      start && byId.has(start) ? start : [...ids].find((id) => byId.has(id));
    if (!first) {
      o.message(t("canvas.edit.noStart"));
      return;
    }
    setFocus(false);
    select([]);
    setWalk({ visited: [first], travelled: [] });
    show([first]);
  }
  function advance(back = false) {
    if (!walk) return;
    if (back) {
      if (walk.visited.length < 2) return;
      const visited = walk.visited.slice(0, -1);
      setWalk({ visited, travelled: walk.travelled.slice(0, -1) });
      show([visited.at(-1)!]);
    } else if (next && byId.has(next.edge.toNode)) {
      const { edge, fork } = next;
      setWalk({
        visited: [...walk.visited, edge.toNode],
        travelled: fork ? [...walk.travelled, edge.id] : walk.travelled,
      });
      show([edge.toNode]);
    }
  }
  function keyDown(e: KeyboardEvent, plainNeighbour = false) {
    if (e.defaultPrevented || e.nativeEvent.isComposing) return false;
    if (slide) {
      if (e.ctrlKey || e.metaKey || e.altKey) return false;
      if (["ArrowLeft", "PageUp"].includes(e.key)) advance(true);
      else if (
        ["ArrowRight", "ArrowDown", "ArrowUp", "PageDown"].includes(e.key)
      )
        advance();
      else return false;
    } else if (
      !e.shiftKey &&
      !e.altKey &&
      (e.ctrlKey || e.metaKey) &&
      letter(e, "f")
    )
      setSearch(true);
    else if (e.ctrlKey || e.metaKey || e.altKey) return false;
    else if (e.shiftKey && e.code === "Digit1") o.fitAll();
    else if (e.shiftKey && e.code === "Digit2") show([...selection]);
    else if (
      (e.shiftKey || plainNeighbour) &&
      arrowStep(e.key) &&
      selection.size === 1
    ) {
      const n = byId.get([...selection][0]!);
      const dest = n && neighbour(n, visible, e.key);
      if (!dest) return false;
      choose(dest);
    } else return false;
    e.preventDefault();
    return true;
  }
  const focused = focus && selection.size > 0;
  function escape() {
    if (slide) setWalk(undefined);
    else if (search) closeSearch();
    else if (focused) setFocus(false);
    else return false;
    return true;
  }
  function dim(id: string) {
    return focused && !selection.has(id);
  }
  const target = next && byId.get(next.edge.toNode);
  const overlay = search ? (
    <Search
      entries={[...nodes, ...(board?.edges ?? [])]}
      notes={notes.current}
      choose={choose}
      close={closeSearch}
    />
  ) : slide ? (
    <div
      className="canvas-presentation"
      data-testid="canvas-presentation"
      onKeyDown={(e) => keyDown(e)}
      onPointerDown={(e) => e.stopPropagation()}
    >
      <button
        type="button"
        disabled={walk?.visited.length === 1}
        onClick={() => advance(true)}
      >
        {t("canvas.edit.back")}
      </button>
      <span aria-live="polite">
        {title(slide).slice(0, 60)}
        {target
          ? ` → ${next?.edge.label ? next.edge.label + " · " : ""}${title(target).slice(0, 60)}`
          : ""}
      </span>
      <button type="button" disabled={!target} onClick={() => advance()}>
        {t("canvas.edit.next")}
      </button>
      <button type="button" onClick={() => setWalk(undefined)}>
        {t("canvas.edit.end")}
      </button>
    </div>
  ) : null;
  return {
    overlay,
    search,
    focus: focused,
    dim,
    toggleFocus: (ids: Set<string>) => {
      select([...ids]);
      setFocus(!focused);
    },
    onNote,
    hidden,
    visible,
    edges,
    peek,
    toggleGroup,
    show,
    slide,
    advance,
    present,
    keyDown,
    escape,
    find: () => setSearch(true),
  };
}
