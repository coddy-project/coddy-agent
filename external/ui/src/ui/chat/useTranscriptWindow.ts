import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react";
import { motionIsReduced } from "../theme/uiSimple";
import { flushSync } from "react-dom";

import { opensTurn } from "./backgroundWake";
import {
  CHUNK_ROWS,
  growRenderWindowDown,
  growRenderWindowUp,
  INITIAL_ROWS,
  MAX_ROWS,
  OPENING_RENDER_WINDOW,
  resolveRenderWindow,
  rowIndexById,
  tailRenderWindow,
  TRIM_SLACK_ROWS,
  trimBottomTo,
  trimRenderWindowBottom,
  trimRenderWindowTop,
  trimTopTo,
  type MeasuredRow,
  type RenderWindow,
} from "./transcriptRenderWindow";
import type { TranscriptItem } from "./types";

/**
 * Whether the render window runs here. It measures rows, so it needs a real
 * layout engine; jsdom, which has none, lacks IntersectionObserver too, and
 * there the whole list renders as it always did.
 */
export function transcriptWindowSupported(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.IntersectionObserver === "function"
  );
}

/** A row is looked up by the id MessageList stamps on it. */
function rowSelector(id: string): string {
  const escaped =
    typeof CSS !== "undefined" && typeof CSS.escape === "function"
      ? CSS.escape(id)
      : id.replace(/["\\]/g, "\\$&");
  return `[data-row-id="${escaped}"]`;
}

/**
 * How far a jump scrolls so the bubble lands in the visible band between the
 * header and the dock. A bubble that fits in the band is centered in it; one
 * taller than the band is aligned by its top edge, so a jump to a message
 * above the viewport starts the reader at its first line instead of a
 * cropped middle.
 */
export function jumpScrollDelta(
  rect: { top: number; bottom: number },
  top: number,
  bottom: number,
): number {
  if (rect.bottom - rect.top >= bottom - top) return rect.top - top;
  return (rect.top + rect.bottom - top - bottom) / 2;
}

function preloadMargin(top: number, bottom: number) {
  return Math.max(400, bottom - top);
}

/**
 * Keeps a bounded slice of a transcript in the DOM (issue #338).
 *
 * The window opens on the last rows and grows by a chunk per frame toward the
 * edge the reader approaches, until that edge is a screen away or the list
 * ends; at the top of the list it asks for an older page. Past `MAX_ROWS` it
 * drops rows on the far side that lie more than a screen out of view. A change
 * above the visible area keeps the first visible row where it was, so nothing
 * moves under the reader in any engine (WebKit does not anchor scrolling by
 * itself). While the window reaches the newest row it is attached to the tail
 * and new rows join it.
 */
export function useTranscriptWindow(p: {
  items: TranscriptItem[];
  /** The conversation on screen; a new one opens on its last rows. */
  resetKey: string;
  enabled: boolean;
  /** `.messages-inner`, whose direct children are the rows. */
  listRef: RefObject<HTMLElement | null>;
  /** `.chat-scroll` on the split shell. */
  scrollerRef: RefObject<HTMLElement | null>;
  /** The stacked shell scrolls the document instead. */
  docScroll: boolean;
  /** The server holds history above the first row. */
  hasOlder: boolean;
  olderLoading: boolean;
  /** The last read of the page above failed: the window waits for the
   *  reader's Retry instead of asking again every frame. */
  olderFailed: boolean;
  onLoadOlder: () => void;
  /** The reader follows the newest message: a change above keeps the bottom
   *  in place rather than the first visible row. */
  stickToBottomRef: RefObject<boolean>;
  /** Something at the tail waits for the reader. Keep the newest rows mounted
   *  separately when the window moves away from the tail. */
  pinTail?: boolean;
}): {
  start: number;
  end: number;
  pinnedIndices: readonly number[];
  attached: boolean;
  /** The window reaches the first loaded row. */
  atHead: boolean;
  isAttached: () => boolean;
  isAtHead: () => boolean;
  topSentinelRef: RefObject<HTMLDivElement | null>;
  bottomSentinelRef: RefObject<HTMLDivElement | null>;
  /** Renders the rows above the window now (the "earlier" control). */
  showEarlier: () => void;
  /** Puts the window back on the newest rows; `then` runs once it is. */
  attachToTail: (then?: () => void) => void;
  /** Puts a bounded slice on the first loaded rows; `then` runs once it is. */
  attachToHead: (then?: () => void) => void;
  /** Mounts and reveals a loaded row; false when it has no rendered article. */
  jumpToRow: (id: string, smooth?: boolean) => boolean;
} {
  const { items, enabled } = p;
  const [win, setWin] = useState<RenderWindow>(OPENING_RENDER_WINDOW);
  const [jumpPinnedId, setJumpPinnedId] = useState<string | null>(null);
  const [lastKey, setLastKey] = useState(p.resetKey);
  // Remember the first rendered row while the window's start is still implicit
  // or dangling (for example a sparse tail page shorter than INITIAL_ROWS): if
  // older rows prepend above it, pin startId to that row so prepended rows
  // enter only through commitAbove/captureAnchor instead of shifting the view.
  const [unanchoredHeadId, setUnanchoredHeadId] = useState<string | null>(() =>
    enabled && items.length > 0 && items.length <= INITIAL_ROWS
      ? items[0]!.id
      : null,
  );
  let activeWin = win;
  let activeUnanchoredHeadId = unanchoredHeadId;
  if (lastKey !== p.resetKey) {
    activeWin = OPENING_RENDER_WINDOW;
    activeUnanchoredHeadId = null;
    setLastKey(p.resetKey);
    setWin(OPENING_RENDER_WINDOW);
    setJumpPinnedId(null);
    setUnanchoredHeadId(null);
  }
  const index = useMemo(() => rowIndexById(items), [items]);
  const startAnchored =
    activeWin.startId !== null && index.has(activeWin.startId);
  if (enabled && !startAnchored && activeUnanchoredHeadId !== null) {
    const movedTo = index.get(activeUnanchoredHeadId);
    if (movedTo !== undefined && movedTo > 0) {
      const anchored: RenderWindow = {
        startId: activeUnanchoredHeadId,
        endId: activeWin.endId,
        start: movedTo,
        end:
          activeWin.endId === null
            ? items.length
            : Math.max(movedTo, activeWin.end),
      };
      activeWin = anchored;
      activeUnanchoredHeadId = null;
      setWin(anchored);
      setUnanchoredHeadId(null);
    }
  }
  const range = useMemo(
    () =>
      enabled
        ? resolveRenderWindow(items, index, activeWin)
        : { start: 0, end: items.length },
    [enabled, items, index, activeWin],
  );
  const nextUnanchoredHeadId =
    enabled &&
    !(activeWin.startId !== null && index.has(activeWin.startId)) &&
    range.start === 0 &&
    items.length > 0
      ? items[0]!.id
      : null;
  if (nextUnanchoredHeadId !== activeUnanchoredHeadId) {
    setUnanchoredHeadId(nextUnanchoredHeadId);
  }
  const attached = !enabled || activeWin.endId === null;
  const waitingIndices = useMemo(() => {
    const waiting: number[] = [];
    for (let i = items.length - 1; i >= 0; i--) {
      const item = items[i]!;
      if (opensTurn(item)) break;
      if (
        (item.type === "question_prompt" ||
          item.type === "permission_prompt") &&
        !item.resolved
      ) {
        waiting.push(i);
      }
    }
    return waiting;
  }, [items]);
  const pinnedIndices = useMemo(() => {
    const pinned = new Set<number>();
    const pin = (i: number) => {
      if (i < range.start || i >= range.end) pinned.add(i);
    };
    waitingIndices.forEach(pin);
    if (p.pinTail || waitingIndices.length > 0) {
      for (
        let i = Math.max(range.end, items.length - INITIAL_ROWS);
        i < items.length;
        i++
      ) {
        pin(i);
      }
    }
    const focused = jumpPinnedId === null ? undefined : index.get(jumpPinnedId);
    if (focused !== undefined) pin(focused);
    return [...pinned].sort((a, b) => a - b);
  }, [index, items.length, jumpPinnedId, p.pinTail, range, waitingIndices]);

  const topSentinelRef = useRef<HTMLDivElement | null>(null);
  const bottomSentinelRef = useRef<HTMLDivElement | null>(null);
  const latest = useRef({ items, index, range, attached, p });
  useLayoutEffect(() => {
    latest.current = { items, index, range, attached, p };
  });
  const anchorRef = useRef<
    { pinBottom: true } | { pinBottom: false; id: string; top: number } | null
  >(null);
  const afterAttachRef = useRef<(() => void) | null>(null);
  const afterHeadRef = useRef<(() => void) | null>(null);
  const frameRef = useRef<number | null>(null);

  useLayoutEffect(() => {
    anchorRef.current = null;
    afterAttachRef.current = null;
    afterHeadRef.current = null;
  }, [p.resetKey]);

  const viewport = useCallback((): { top: number; bottom: number } => {
    const { p: cur } = latest.current;
    if (cur.docScroll) {
      const vv = window.visualViewport;
      const top = vv ? vv.offsetTop : 0;
      return { top, bottom: top + (vv ? vv.height : window.innerHeight) };
    }
    const el = cur.scrollerRef.current;
    if (!el) return { top: 0, bottom: window.innerHeight };
    const r = el.getBoundingClientRect();
    return { top: r.top, bottom: r.bottom };
  }, []);

  const measureRows = useCallback((): MeasuredRow[] => {
    const list = latest.current.p.listRef.current;
    if (!list) return [];
    const out: MeasuredRow[] = [];
    for (const el of Array.from(list.children)) {
      const id = (el as HTMLElement).dataset?.rowId;
      if (!id) continue;
      const r = el.getBoundingClientRect();
      out.push({ id, top: r.top, bottom: r.bottom });
    }
    return out;
  }, []);

  // What must not move when the rows above change: the newest message for a
  // reader who follows it, otherwise the first row in view where it stands.
  const captureAnchor = useCallback(() => {
    if (latest.current.p.stickToBottomRef.current) {
      anchorRef.current = { pinBottom: true };
      return;
    }
    const { top } = viewport();
    const row = measureRows().find((r) => r.bottom > top);
    anchorRef.current = row
      ? { pinBottom: false, id: row.id, top: row.top }
      : null;
  }, [measureRows, viewport]);

  // A change above the visible area is measured and committed in one task:
  // were the commit left to React's scheduler, the reader could scroll in
  // between, and keeping the row where it stood before would undo that scroll.
  const commitAbove = useCallback(
    (next: RenderWindow) => {
      captureAnchor();
      flushSync(() => setWin(next));
    },
    [captureAnchor],
  );

  // A row the reader is typing in stays: a plan being edited, an answer
  // being written. Focus on a button - a copy control clicked before
  // scrolling away - holds nothing, and keeping its row would let the window
  // grow without bound.
  const focusedRowId = useCallback((): string | null => {
    const list = latest.current.p.listRef.current;
    const active = document.activeElement as HTMLElement | null;
    if (!list || !active || !list.contains(active)) return null;
    const editable =
      active.isContentEditable ||
      active instanceof HTMLTextAreaElement ||
      active instanceof HTMLSelectElement ||
      (active instanceof HTMLInputElement &&
        !["button", "checkbox", "radio", "submit", "reset"].includes(
          active.type,
        ));
    if (!editable) return null;
    const row = (active as HTMLElement).closest?.("[data-row-id]");
    return row instanceof HTMLElement ? (row.dataset.rowId ?? null) : null;
  }, []);

  // One look per frame: grow toward the edge the reader nears, and past the
  // bound drop rows on the other side in the same commit, so a reader
  // scrolling without pause does not outrun the trim.
  const check = useCallback(() => {
    frameRef.current = null;
    const cur = latest.current;
    if (!cur.p.enabled) return;
    const list = cur.p.listRef.current;
    if (!list) return;
    const { top: vTop, bottom: vBottom } = viewport();
    const margin = preloadMargin(vTop, vBottom);
    const len = cur.items.length;
    let range = cur.range;
    let next: RenderWindow | null = null;
    let above = false;
    let grewUp = false;

    const topS = topSentinelRef.current?.getBoundingClientRect();
    if (topS && topS.bottom > vTop - margin) {
      if (range.start > 0) {
        next = growRenderWindowUp(cur.items, range, cur.attached);
        range = {
          start: Math.max(0, range.start - CHUNK_ROWS),
          end: range.end,
        };
        above = true;
        grewUp = true;
      } else if (cur.p.hasOlder && !cur.p.olderLoading && !cur.p.olderFailed) {
        cur.p.onLoadOlder();
      }
    }
    if (!next) {
      const botS = bottomSentinelRef.current?.getBoundingClientRect();
      if (range.end < len && botS && botS.top < vBottom + margin) {
        next = growRenderWindowDown(cur.items, range);
        range = {
          start: range.start,
          end: Math.min(len, range.end + CHUNK_ROWS),
        };
      }
    }
    if (range.end - range.start > MAX_ROWS + TRIM_SLACK_ROWS) {
      const rows = measureRows().filter(({ id }) => {
        const i = cur.index.get(id);
        return i !== undefined && i >= cur.range.start && i < cur.range.end;
      });
      const focused = focusedRowId();
      const attached = next ? next.endId === null : cur.attached;
      const newStart = grewUp
        ? range.start
        : trimTopTo(rows, cur.index, range, vTop, margin, focused);
      if (newStart > range.start) {
        next = trimRenderWindowTop(cur.items, range, attached, newStart);
        above = true;
      } else {
        const newEnd = trimBottomTo(
          rows,
          cur.index,
          range,
          vBottom,
          margin,
          focused,
        );
        if (newEnd < range.end) {
          next = trimRenderWindowBottom(cur.items, range, newEnd);
        }
      }
    }
    if (!next) return;
    if (above) commitAbove(next);
    else setWin(next);
  }, [commitAbove, focusedRowId, measureRows, viewport]);

  const schedule = useCallback(() => {
    if (frameRef.current !== null) return;
    frameRef.current = requestAnimationFrame(check);
  }, [check]);

  useEffect(
    () => () => {
      if (frameRef.current !== null) cancelAnimationFrame(frameRef.current);
      frameRef.current = null;
    },
    [],
  );

  // After every commit of a new slice: keep the anchor row still, run a
  // pending jump, then look again - a sentinel still in range grows the window
  // by another chunk next frame, which is what renders a long transcript in
  // short tasks instead of one long one.
  useLayoutEffect(() => {
    if (!enabled) return;
    const anchor = anchorRef.current;
    anchorRef.current = null;
    const list = p.listRef.current;
    if (anchor?.pinBottom) {
      if (p.docScroll) {
        const doc = document.scrollingElement ?? document.documentElement;
        window.scrollTo({ top: doc.scrollHeight, left: 0, behavior: "auto" });
      } else if (p.scrollerRef.current) {
        const el = p.scrollerRef.current;
        el.scrollTop = el.scrollHeight - el.clientHeight;
      }
    } else if (anchor && list) {
      const el = list.querySelector(rowSelector(anchor.id));
      if (el) {
        const delta = el.getBoundingClientRect().top - anchor.top;
        if (Math.abs(delta) >= 0.5) {
          if (p.docScroll) {
            window.scrollBy(0, delta);
          } else if (p.scrollerRef.current) {
            p.scrollerRef.current.scrollTop += delta;
          }
        }
      }
    }
    if (attached && afterAttachRef.current) {
      const then = afterAttachRef.current;
      afterAttachRef.current = null;
      then();
    }
    if (range.start === 0 && afterHeadRef.current) {
      const then = afterHeadRef.current;
      afterHeadRef.current = null;
      then();
    }
    schedule();
  }, [
    enabled,
    range.start,
    range.end,
    attached,
    p.listRef,
    p.docScroll,
    p.scrollerRef,
    schedule,
  ]);

  // Anything that can bring an edge into range asks for a look.
  useEffect(() => {
    if (enabled) schedule();
  }, [enabled, items, p.hasOlder, p.olderLoading, schedule]);

  useEffect(() => {
    if (!enabled) return undefined;
    const target: HTMLElement | Window | null = p.docScroll
      ? window
      : p.scrollerRef.current;
    const onScroll = () => schedule();
    target?.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    const io = new IntersectionObserver(() => schedule(), {
      root: p.docScroll ? null : p.scrollerRef.current,
      rootMargin: "600px 0px",
    });
    if (topSentinelRef.current) io.observe(topSentinelRef.current);
    if (bottomSentinelRef.current) io.observe(bottomSentinelRef.current);
    return () => {
      target?.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      io.disconnect();
    };
  }, [
    enabled,
    p.docScroll,
    p.scrollerRef,
    schedule,
    range.start > 0 || p.hasOlder,
    range.end < items.length,
    attached,
  ]);

  const showEarlier = useCallback(() => {
    const cur = latest.current;
    if (cur.range.start > 0) {
      commitAbove(
        growRenderWindowUp(cur.items, cur.range, cur.attached, CHUNK_ROWS),
      );
      return;
    }
    if (cur.p.hasOlder && !cur.p.olderLoading) cur.p.onLoadOlder();
  }, [commitAbove]);

  const attachToTail = useCallback((then?: () => void) => {
    const cur = latest.current;
    if (cur.attached) {
      then?.();
      return;
    }
    anchorRef.current = null;
    afterHeadRef.current = null;
    afterAttachRef.current = then ?? null;
    setJumpPinnedId(null);
    setWin(tailRenderWindow(cur.items));
  }, []);

  const attachToHead = useCallback(
    (then?: () => void) => {
      const cur = latest.current;
      if (!cur.p.enabled || cur.range.start === 0) {
        then?.();
        return;
      }
      const focused = focusedRowId();
      anchorRef.current = null;
      afterAttachRef.current = null;
      afterHeadRef.current = then ?? null;
      setJumpPinnedId(focused);
      setWin(
        growRenderWindowDown(cur.items, { start: 0, end: 0 }, INITIAL_ROWS),
      );
    },
    [focusedRowId],
  );

  const isAttached = useCallback(() => latest.current.attached, []);
  const isAtHead = useCallback(() => latest.current.range.start === 0, []);

  const jumpToRow = useCallback(
    (id: string, smooth = false): boolean => {
      const cur = latest.current;
      const target = cur.index.get(id);
      if (target === undefined || !cur.p.listRef.current) return false;
      // Give the target room on both sides before centering. Otherwise a
      // scroll clamped at the slice edge becomes the next prepend's anchor.
      const start = Math.max(0, target - 2 * INITIAL_ROWS);
      const end = Math.min(cur.items.length, target + 2 * INITIAL_ROWS + 1);
      let replaced = false;
      if (cur.p.enabled && (start < cur.range.start || end > cur.range.end)) {
        replaced = true;
        const focused = focusedRowId();
        anchorRef.current = null;
        afterAttachRef.current = null;
        afterHeadRef.current = null;
        flushSync(() => {
          setJumpPinnedId(focused);
          setWin({
            startId: cur.items[start]?.id ?? null,
            endId:
              end === cur.items.length
                ? null
                : (cur.items[end - 1]?.id ?? null),
            start,
            end,
          });
        });
      }
      const row = cur.p.listRef.current?.querySelector(rowSelector(id));
      const article =
        row?.tagName === "ARTICLE" ? row : row?.querySelector("article");
      if (!(article instanceof HTMLElement)) return false;
      cur.p.stickToBottomRef.current = false;
      if (!article.hasAttribute("tabindex"))
        article.setAttribute("tabindex", "-1");
      const bubble = article.querySelector<HTMLElement>(":scope > .msg-user");
      if (bubble && !article.classList.contains("prompt-jump-focus")) {
        article.classList.add("prompt-jump-focus");
        article.addEventListener(
          "blur",
          () => article.classList.remove("prompt-jump-focus"),
          { once: true },
        );
      }
      article.focus({ preventScroll: true });
      const reduced = motionIsReduced();
      if (reduced && bubble) {
        bubble.classList.add("prompt-target");
        window.setTimeout(() => bubble.classList.remove("prompt-target"), 1600);
      }
      // A smooth scroll can be interrupted when the window trims rows, so it
      // is only for a close jump that left the window where it was; a jump
      // that replaced the window, and every jump under reduced motion, lands
      // in one step, before the next trim.
      let behavior: ScrollBehavior =
        smooth && !replaced && !reduced ? "smooth" : "instant";
      const root = cur.p.scrollerRef.current;
      const header = root?.querySelector(".chat-header");
      const dock = root?.parentElement?.querySelector(".chat-bottom");
      if (root && header && dock) {
        const top = header.getBoundingClientRect().bottom;
        const bottom = Math.min(
          window.innerHeight,
          dock.getBoundingClientRect().top,
        );
        const rect = (bubble ?? article).getBoundingClientRect();
        const delta = jumpScrollDelta(rect, top, bottom);
        // Prepending rows restores the scroll anchor and cancels native motion.
        const edge = topSentinelRef.current;
        if (behavior === "smooth" && edge && delta < 0) {
          const view = viewport();
          if (
            edge.getBoundingClientRect().bottom - delta >
            view.top - preloadMargin(view.top, view.bottom)
          )
            behavior = "instant";
        }
        if (cur.p.docScroll) window.scrollBy({ top: delta, behavior });
        else if (typeof root.scrollBy === "function")
          root.scrollBy({ top: delta, behavior });
        else root.scrollTop += delta;
      } else
        article.scrollIntoView?.({
          block: "center",
          inline: "nearest",
          behavior: behavior === "smooth" ? "smooth" : "auto",
        });
      if (!reduced && bubble && typeof bubble.animate === "function") {
        bubble.animate(
          [
            {
              backgroundColor:
                "color-mix(in srgb, var(--accent) 25%, transparent)",
            },
            { backgroundColor: getComputedStyle(bubble).backgroundColor },
          ],
          { duration: 1600, easing: "ease-out" },
        );
      }
      return true;
    },
    [focusedRowId, viewport],
  );

  return {
    start: range.start,
    end: range.end,
    pinnedIndices,
    attached,
    atHead: range.start === 0,
    isAttached,
    isAtHead,
    topSentinelRef,
    bottomSentinelRef,
    showEarlier,
    attachToTail,
    attachToHead,
    jumpToRow,
  };
}
