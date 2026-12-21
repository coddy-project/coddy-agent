import {
  type RefObject,
  useMemo,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { createPortal, flushSync } from "react-dom";
import {
  subscribeShellStack,
  snapshotShellStack,
  serverSnapshotShellStack,
} from "../shellBreakpoint";
import { PanelHelp } from "../PanelHelp";
import { useT } from "../i18n/I18nProvider";
import { userMsgIndices } from "../messages/userMsgIndices";
import { promptLabel } from "./promptLabel";
import type { TranscriptItem } from "./types";

type HistoryProps = {
  scroller: RefObject<HTMLElement | null>;
  sessionId: string;
  items: TranscriptItem[];
  base: number;
  olderLoad: "idle" | "loading" | "error";
  loadOlder: () => void;
  jump: (id: string) => boolean;
};
type Entry = { turn: number; text: string; id?: string };
const STEP = 7;
const POSITION_KEY = "coddy.promptHistory.position";
function placeHistory(el: HTMLDialogElement, x: number, y: number) {
  el.style.setProperty("--history-x", `${x}px`);
  el.style.setProperty("--history-y", `${y}px`);
}
const ROW_HEIGHT = 56;
const WINDOW_ROWS = 40;
function windowStart(index: number, count: number) {
  return Math.max(0, Math.min(index - 5, count - WINDOW_ROWS));
}

export function PromptHistory(props: HistoryProps) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const title = t("chat.prompts.title");
  const { sessionId, base, items, scroller } = props;
  const needsIndex = base > 0;
  const [index, setIndex] = useState<Entry[] | null>(null);
  const [attempt, retry] = useState(0);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!needsIndex) return;
    setFailed(false);
    const controller = new AbortController();
    async function read() {
      // Limit the fallback response from servers predating the index.
      const response = await fetch(
        `/coddy/sessions/${encodeURIComponent(sessionId)}/messages?prompts=1&limit=1`,
        {
          headers: { "X-Coddy-Session-ID": sessionId },
          signal: controller.signal,
        },
      );
      if (!response.ok) throw new Error("Prompt history unavailable");
      const { prompts } = await response.json();
      if (
        !Array.isArray(prompts) ||
        !prompts.every(
          (p) =>
            Number.isSafeInteger(p?.turn) &&
            p.turn >= 0 &&
            typeof p.text === "string",
        )
      )
        throw new Error("Missing prompt index");
      if (!controller.signal.aborted) setIndex(prompts);
    }
    const frame = requestAnimationFrame(
      () =>
        void read().catch(() => {
          if (!controller.signal.aborted) setFailed(true);
        }),
    );
    return () => {
      cancelAnimationFrame(frame);
      controller.abort();
    };
  }, [sessionId, needsIndex, attempt]);

  const entries = useMemo(() => {
    const turns = userMsgIndices(items, base);
    const result: Entry[] = index?.filter((p) => p.turn < base) ?? [];
    for (const row of items) {
      if (row.type !== "user_message" || row.content.startsWith("[Stop hook] "))
        continue;
      result.push({
        turn: turns.get(row.id)!,
        id: row.id,
        text: row.content || row.files?.[0]?.name || "",
      });
    }
    return result;
  }, [items, base, index]);
  const { active, select } = useActivePrompt(scroller, entries, items);
  const pending = needsIndex && !index && !failed;
  const [start, setStart] = useState(0);
  useLayoutEffect(() => {
    const el = button.current;
    if (!el) return;
    el.scrollTop = Math.max(0, active * STEP - el.clientHeight / 2 + STEP / 2);
    setStart(Math.max(0, Math.floor(el.scrollTop / STEP) - 4));
  }, [active, entries.length, pending]);
  if (pending && !open)
    return (
      <div
        className="prompt-rail prompt-rail-skeleton chat-skeleton-bar"
        aria-hidden="true"
      />
    );
  if (!entries.length && !open && !failed) return null;
  return (
    <div className="prompt-rail">
      {entries.length > 0 ? (
        <button
          className="prompt-rail-button"
          type="button"
          title={title}
          aria-label={title}
          aria-haspopup="dialog"
          aria-expanded={open}
          ref={button}
          onScroll={(event) =>
            setStart(
              Math.max(0, Math.floor(event.currentTarget.scrollTop / STEP) - 4),
            )
          }
          onClick={() => setOpen(!open)}
        >
          <span
            aria-hidden="true"
            className="prompt-rail-track"
            style={{ height: Math.max(1, entries.length) * STEP }}
          >
            {entries.slice(start, start + 40).map(({ turn, text }, i) => (
              <span
                key={turn}
                aria-hidden="true"
                data-prompt-turn={turn}
                className={turn === entries[active]?.turn ? "is-current" : ""}
                style={{
                  top: (start + i) * STEP,
                  width: `${7 + Math.min(14, Math.round(text.length / 3))}px`,
                }}
              />
            ))}
          </span>
        </button>
      ) : failed ? (
        <button type="button" onClick={() => retry((n) => n + 1)}>
          {t("chat.transcriptEarlier.retry")}
        </button>
      ) : null}
      {open &&
        createPortal(
          <HistoryDialog
            {...props}
            jump={(id) => {
              if (!props.jump(id)) return false;
              select(id);
              return true;
            }}
            entries={entries}
            current={entries[active]?.turn}
            failed={failed}
            retry={() => retry((n) => n + 1)}
            loading={pending}
            close={(restoreFocus = true) => {
              setOpen(false);
              if (restoreFocus) button.current?.focus({ preventScroll: true });
            }}
          />,
          document.body,
        )}
    </div>
  );
}

function HistoryDialog({
  entries: all,
  current,
  retry,
  failed,
  loading,
  base,
  olderLoad,
  loadOlder,
  jump,
  close,
}: HistoryProps & {
  entries: Entry[];
  current: number | undefined;
  retry: () => void;
  failed: boolean;
  loading: boolean;
  close: (restoreFocus?: boolean) => void;
}) {
  const { t } = useT();
  const stacked = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const drag = useRef<{ id: number; x: number; y: number } | null>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const [jumpFailed, setJumpFailed] = useState(false);
  const [target, setTarget] = useState<number | null>(null);

  useLayoutEffect(() => {
    const el = dialog.current!;
    if (!stacked) {
      try {
        const saved = JSON.parse(localStorage.getItem(POSITION_KEY) ?? "null");
        if (Number.isFinite(saved?.x) && Number.isFinite(saved?.y))
          placeHistory(el, saved.x, saved.y);
      } catch {
        // Missing or invalid browser storage leaves the initial CSS position.
      }
    }
    if (stacked && el.showModal) el.showModal();
    else el.open = true;
    return () => el.close?.();
  }, [stacked]);
  const [query, setQuery] = useState("");
  const searchable = all.length > 8;
  const searchRef = useRef<HTMLInputElement>(null);
  const [searchFocused, setSearchFocused] = useState(false);
  useEffect(() => {
    if (!searchable) return;
    function shortcut(e: KeyboardEvent) {
      if (
        e.key !== "/" ||
        e.defaultPrevented ||
        e.metaKey ||
        e.ctrlKey ||
        e.altKey ||
        e.isComposing ||
        e.keyCode === 229
      )
        return;
      const active = document.activeElement;
      if (
        active?.closest('input,textarea,select,[role="textbox"]') ||
        (active instanceof HTMLElement && active.isContentEditable)
      )
        return;
      if (
        !dialog.current?.contains(active) &&
        document.querySelector(
          '[aria-modal="true"],[role="menu"],dialog[open]:not(.prompt-history)',
        )
      )
        return;
      e.preventDefault();
      searchRef.current?.focus();
    }
    window.addEventListener("keydown", shortcut);
    return () => window.removeEventListener("keydown", shortcut);
  }, [searchable]);
  const needle = searchable ? query.trim().toLowerCase() : "";
  const entries = useMemo(() => {
    if (!needle) return all;
    if (/^#\d+$/.test(needle))
      return all.filter((entry) => entry.turn + 1 === Number(needle.slice(1)));
    return all.filter(({ id, text }) =>
      (id ? promptLabel(text) : text).toLowerCase().includes(needle),
    );
  }, [all, needle]);
  const selected = entries.findIndex((entry) => entry.turn === current);
  const [offset, setOffset] = useState(() =>
    windowStart(selected, entries.length),
  );
  const start = Math.min(offset, Math.max(0, entries.length - WINDOW_ROWS));
  const previews = useMemo(
    () =>
      entries.slice(start, start + WINDOW_ROWS).map(({ turn, id, text }) => ({
        turn,
        text: id ? promptLabel(text) : text,
      })),
    [entries, start],
  );
  const historyList = useRef<HTMLOListElement>(null);
  const focused = useRef(false);
  useLayoutEffect(() => {
    if (!needle) return;
    setOffset(0);
    if (historyList.current) historyList.current.scrollTop = 0;
  }, [needle]);
  // Only a change of active prompt follows the transcript. Browsing history
  // itself must not scroll it back to the selection or steal chat focus.
  useLayoutEffect(() => {
    const list = historyList.current;
    if (
      needle ||
      stacked ||
      !focused.current ||
      selected < 0 ||
      !list?.clientHeight
    )
      return;
    const top = selected * ROW_HEIGHT;
    const bottom = top + ROW_HEIGHT + 12;
    const next = Math.max(
      0,
      Math.min(top, Math.max(list.scrollTop, bottom - list.clientHeight)),
    );
    if (next === list.scrollTop) return;
    list.scrollTop = next;
    setOffset(windowStart(Math.floor(next / ROW_HEIGHT), entries.length));
  }, [selected, stacked, entries.length, needle]);
  useLayoutEffect(() => {
    const el = dialog.current!;
    if (focused.current) return;
    if (!entries.length) {
      el.querySelector("button")?.focus();
      return;
    }
    if (
      selected >= 0 &&
      (selected < start || selected >= start + WINDOW_ROWS)
    ) {
      setOffset(windowStart(selected, entries.length));
      return;
    }
    const row =
      el.querySelector<HTMLButtonElement>("li button[aria-current]") ??
      el.querySelector<HTMLButtonElement>("li button");
    row?.focus({ preventScroll: true });
    row?.scrollIntoView?.({ block: "center" });
    focused.current = !loading;
  }, [selected, start, entries.length, loading]);
  function choose(turn: number) {
    setJumpFailed(false);
    setTarget(turn);
    if (turn < base && olderLoad === "error") loadOlder();
  }
  const targetId = all.find((e) => e.turn === target)?.id;
  const missing = target !== null && target >= base && !targetId;
  useEffect(() => {
    if (target === null || missing) return;
    if (targetId) {
      const frame = requestAnimationFrame(() => {
        // A native modal makes everything outside it inert, including the article.
        const el = dialog.current;
        if (stacked) el?.close?.();
        setTarget(null);
        if (jump(targetId)) {
          if (stacked) close(false);
        } else {
          setJumpFailed(true);
          if (stacked) el?.showModal?.();
        }
      });
      return () => cancelAnimationFrame(frame);
    }
    if (olderLoad === "idle") loadOlder();
  }, [target, targetId, missing, olderLoad, loadOlder, close, jump, stacked]);
  const error =
    jumpFailed ||
    missing ||
    (base > 0 && failed) ||
    (target !== null && olderLoad === "error");
  return (
    <dialog
      ref={dialog}
      className="prompt-history"
      aria-label={t("chat.prompts.title")}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          close();
          return;
        }
        const li = (e.target as HTMLElement).closest("li");
        if (!li) return;
        const i = Number(li.getAttribute("aria-posinset")) - 1;
        const next = (
          {
            ArrowUp: i - 1,
            ArrowDown: i + 1,
            Home: 0,
            End: entries.length - 1,
          } as Record<string, number>
        )[e.key];
        if (!Number.isInteger(next)) return;
        e.preventDefault();
        if (next === undefined || next < 0 || next >= entries.length) return;
        if (next < start || next >= start + WINDOW_ROWS)
          flushSync(() => setOffset(windowStart(next, entries.length)));
        dialog.current
          ?.querySelector<HTMLButtonElement>(
            `li[aria-posinset="${next + 1}"] button`,
          )
          ?.focus();
      }}
      onCancel={() => close()}
      onClick={(e) => {
        if (stacked && e.target === e.currentTarget) close();
      }}
    >
      <header
        className="sessions-head"
        onPointerDown={(e) => {
          if (
            stacked ||
            e.button !== 0 ||
            !e.isPrimary ||
            (e.target as HTMLElement).closest("button,a")
          )
            return;
          const rect = dialog.current!.getBoundingClientRect();
          drag.current = {
            id: e.pointerId,
            x: e.clientX - rect.left,
            y: e.clientY - rect.top,
          };
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          const origin = drag.current;
          if (stacked || origin?.id !== e.pointerId || !origin) return;
          placeHistory(
            dialog.current!,
            e.clientX - origin.x,
            e.clientY - origin.y,
          );
        }}
        onLostPointerCapture={(e) => {
          if (drag.current?.id !== e.pointerId) return;
          drag.current = null;
          if (stacked || !dialog.current) return;
          const { x, y } = dialog.current.getBoundingClientRect();
          try {
            localStorage.setItem(POSITION_KEY, JSON.stringify({ x, y }));
          } catch {
            // Moving the window still works when storage is unavailable.
          }
        }}
      >
        <span>{t("chat.prompts.title")}</span>
        <PanelHelp
          page="surfaces/web-ui#prompt-history"
          onNavigate={() => close()}
        />
        <button
          className="sessions-close"
          type="button"
          aria-label={t("common.close")}
          onClick={() => close()}
        >
          ×
        </button>
      </header>
      {searchable && (
        <div className="sessions-search-row">
          <div className="history-search-field">
            <input
              type="search"
              ref={searchRef}
              onFocus={() => setSearchFocused(true)}
              onBlur={() => setSearchFocused(false)}
              className="sessions-search-input"
              aria-keyshortcuts="/"
              value={query}
              aria-label={t("chat.prompts.find")}
              placeholder={t("chat.prompts.find")}
              onChange={(e) => setQuery(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing) return;
                if (e.key === "Escape" && query) {
                  e.preventDefault();
                  e.stopPropagation();
                  setQuery("");
                  return;
                }
                if (e.key === "Enter" || e.key === "ArrowDown") {
                  e.preventDefault();
                  const first = entries[0];
                  if (!first) return;
                  if (e.key === "Enter") choose(first.turn);
                  else {
                    flushSync(() => setOffset(0));
                    historyList.current?.querySelector("button")?.focus();
                  }
                }
              }}
            />
            {(query || !searchFocused) && (
              <button
                type="button"
                className="history-search-action"
                aria-label={t(
                  query ? "sessions.clearSearch" : "sessions.focusSearch",
                )}
                onClick={() => {
                  searchRef.current?.focus();
                  setQuery("");
                }}
              >
                {query ? "×" : <kbd aria-hidden="true">/</kbd>}
              </button>
            )}
          </div>
        </div>
      )}
      {error ? (
        <div role="alert">
          {t("chat.transcriptEarlier.failed")}{" "}
          {failed && (
            <button type="button" onClick={retry}>
              {t("chat.transcriptEarlier.retry")}
            </button>
          )}
        </div>
      ) : (target !== null && !targetId) || loading ? (
        <div role="status">{t("chat.transcriptEarlier.loading")}</div>
      ) : !entries.length ? (
        <div>{t(needle ? "chat.prompts.noMatch" : "chat.prompts.empty")}</div>
      ) : null}
      <ol
        ref={historyList}
        onScroll={(e) => {
          const el = e.currentTarget;
          const first = Math.floor(el.scrollTop / ROW_HEIGHT);
          const next = windowStart(first, entries.length);
          if (next === start) return;
          const focusedRow = el.contains(document.activeElement)
            ? document.activeElement?.closest("li")
            : null;
          const i = Number(focusedRow?.getAttribute("aria-posinset")) - 1;
          if (focusedRow && (i < next || i >= next + WINDOW_ROWS)) {
            flushSync(() => setOffset(next));
            el.querySelector<HTMLButtonElement>(
              `li[aria-posinset="${Math.min(first + 2, entries.length)}"] button`,
            )?.focus({ preventScroll: true });
          } else setOffset(next);
        }}
      >
        {previews.map(({ turn, text }, i) => (
          <li
            key={turn}
            style={{
              height: ROW_HEIGHT,
              marginTop: i === 0 ? start * ROW_HEIGHT : undefined,
              marginBottom:
                i === previews.length - 1
                  ? (entries.length - start - previews.length) * ROW_HEIGHT
                  : undefined,
            }}
            aria-posinset={start + i + 1}
            aria-setsize={entries.length}
          >
            <button
              type="button"
              aria-current={turn === current ? "true" : undefined}
              onClick={() => choose(turn)}
            >
              <span>{turn + 1}</span>
              <bdi>{text || t("chat.prompts.attachment")}</bdi>
            </button>
          </li>
        ))}
      </ol>
    </dialog>
  );
}

// Prefer the visible prompt nearest the center, even when its prompt has
// already left the virtual window. The rail itself never scrolls the chat.
function useActivePrompt(
  scroller: RefObject<HTMLElement | null>,
  entries: Entry[],
  items: TranscriptItem[],
) {
  const [turn, setTurn] = useState(entries.at(-1)?.turn);
  // At either end there may not be enough content to center the selection.
  const selectedAt = useRef<number | null>(null);
  const position = () => window.scrollY + (scroller.current?.scrollTop ?? 0);
  function select(id: string) {
    selectedAt.current = position();
    setTurn(entries.find((entry) => entry.id === id)?.turn);
  }
  useEffect(() => {
    const root = scroller.current;
    const list = root?.querySelector(".messages-inner");
    const header = root?.querySelector(".chat-header");
    if (!root || !list || !header) return;
    // A window can contain only tool/answer rows of a distant prompt.
    const positions = new Map<string, number>();
    const firstLoaded = entries.findIndex((entry) => entry.id);
    let owner = (firstLoaded < 0 ? entries.length : firstLoaded) - 1;
    for (const item of items) {
      if (entries[owner + 1]?.id === item.id) owner++;
      positions.set(item.id, Math.max(0, owner));
    }
    let frame = 0;
    const measure = () => {
      frame = 0;
      if (selectedAt.current === position()) return;
      selectedAt.current = null;
      // A slice edge is not a conversation edge while its sentinel is mounted.
      const viewport =
        root.scrollHeight > root.clientHeight
          ? root
          : document.scrollingElement;
      if (viewport && viewport.clientHeight > 0) {
        const end = viewport.scrollHeight - viewport.clientHeight;
        if (
          viewport.scrollTop >= end - 1 &&
          !list.querySelector(".transcript-window-edge")
        ) {
          setTurn(entries.at(-1)?.turn);
          return;
        }
        if (
          viewport.scrollTop <= 1 &&
          !list.querySelector(".transcript-earlier")
        ) {
          setTurn(entries[0]?.turn);
          return;
        }
      }
      const top = header.getBoundingClientRect().bottom;
      const dock = root.parentElement?.querySelector(".chat-bottom");
      const bottom = Math.min(
        window.innerHeight,
        root.getBoundingClientRect().bottom || Infinity,
        dock?.getBoundingClientRect().top || Infinity,
      );
      const center = (top + bottom) / 2;
      let active = entries.length - 1;
      let nearest = Infinity;
      let hasPrompt = false;
      for (
        let row = list.lastElementChild;
        row;
        row = row.previousElementSibling
      ) {
        const id = row.getAttribute("data-row-id");
        const i = positions.get(id ?? "");
        if (i === undefined) continue;
        const isPrompt = entries[i]?.id === id;
        if (hasPrompt && !isPrompt) continue;
        const rect = row.getBoundingClientRect();
        if (rect.top >= bottom || rect.bottom <= top) continue;
        const bubble = isPrompt
          ? row.querySelector(".msg-user")?.getBoundingClientRect()
          : null;
        const box = bubble?.height ? bubble : rect;
        const distance = Math.abs(center - (box.top + box.bottom) / 2);
        if ((isPrompt && !hasPrompt) || distance < nearest) {
          active = i;
          nearest = distance;
          hasPrompt = isPrompt;
        }
      }
      setTurn(entries[active]?.turn);
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(measure);
    };
    schedule();
    root.addEventListener("scroll", schedule);
    window.addEventListener("scroll", schedule);
    window.addEventListener("resize", schedule);
    const observer = new MutationObserver(schedule);
    observer.observe(list, { childList: true });
    return () => {
      observer.disconnect();
      cancelAnimationFrame(frame);
      root.removeEventListener("scroll", schedule);
      window.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
    };
  }, [entries, scroller, items]);
  const pos = entries.findIndex((entry) => entry.turn === turn);
  return { active: pos < 0 ? entries.length - 1 : pos, select };
}
