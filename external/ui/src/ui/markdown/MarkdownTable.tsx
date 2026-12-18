import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { useT } from "../i18n/I18nProvider";

/**
 * A GFM table in Markdown.
 *
 * The table keeps its width and scrolls inside its own frame. When that frame
 * overflows the reading column and the chat scrollport leaves free room beside
 * the column, a control above the frame widens it symmetrically into that room
 * and back. `--md-table-room` is the free width on one side, measured from the
 * chat scrollport and the column: the expanded frame never passes the
 * scrollport's edges, so nothing is clipped and the page never scrolls
 * sideways. Where there is no room to gain - a phone, a dock that leaves the
 * column the whole chat area, a table that fits the column - there is no
 * control and the table scrolls as it always did.
 */

/** The width one side of the column must gain before the control is offered:
 *  less than this reveals no column and is not worth a toggle. */
const MIN_GAIN_PX = 48;

/** What the expanded frame keeps clear of the chat scrollport's edges. */
const SCROLLPORT_INSET_PX = 16;

/** The free room on one side of the column inside the chat scrollport, in px
 *  (0 when the surface is not the transcript or gives the column no room). */
function freeRoom(frame: HTMLElement): number {
  const port = frame.closest<HTMLElement>(".chat-scroll");
  const column = frame.closest<HTMLElement>(".messages-inner");
  if (!port || !column) return 0;
  const portRect = port.getBoundingClientRect();
  const columnRect = column.getBoundingClientRect();
  // The scrollport's padding box: clientWidth leaves out a classic vertical
  // scrollbar (and a stable gutter), so the room equals what is drawn.
  const portLeft = portRect.left + port.clientLeft;
  const portRight = portLeft + port.clientWidth;
  const room =
    Math.min(columnRect.left - portLeft, portRight - columnRect.right) -
    SCROLLPORT_INSET_PX;
  return room > 0 ? Math.floor(room) : 0;
}

function ExpandGlyph() {
  return (
    <svg
      className="md-table-expand-glyph"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M9.8 2.5h3.7v3.7" />
      <path d="M13.5 2.5 9.2 6.8" />
      <path d="M6.2 13.5H2.5v-3.7" />
      <path d="M2.5 13.5 6.8 9.2" />
    </svg>
  );
}

function CollapseGlyph() {
  return (
    <svg
      className="md-table-expand-glyph"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M13.5 2.5 9.2 6.8" />
      <path d="M9.4 2.9v3.9h3.9" />
      <path d="M2.5 13.5 6.8 9.2" />
      <path d="M6.6 13.1V9.2H2.7" />
    </svg>
  );
}

export function MarkdownTable(props: { children?: ReactNode }) {
  const { t } = useT();
  const frameRef = useRef<HTMLDivElement | null>(null);
  const [room, setRoom] = useState(0);
  const [offered, setOffered] = useState(false);
  const [expanded, setExpanded] = useState(false);
  // What the stylesheet applies right now: the measurement reads it back so
  // an expanded frame is compared by the column it sits in, not its own.
  const roomRef = useRef(0);
  const expandedRef = useRef(false);

  const measure = useCallback(() => {
    const frame = frameRef.current;
    if (!frame) return;
    const nextRoom = freeRoom(frame);
    const columnWidth = expandedRef.current
      ? frame.clientWidth - 2 * roomRef.current
      : frame.clientWidth;
    const overflows = frame.scrollWidth > columnWidth + 1;
    const nextOffered = overflows && nextRoom >= MIN_GAIN_PX;
    roomRef.current = nextRoom;
    setRoom(nextRoom);
    setOffered(nextOffered);
    // A screen that loses its room takes the control and the expansion with
    // it; the table falls back to the column it fits by scrolling.
    if (!nextOffered && expandedRef.current) {
      expandedRef.current = false;
      setExpanded(false);
    }
  }, []);

  useLayoutEffect(() => {
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const frame = frameRef.current;
    if (!frame) return;
    const observer = new ResizeObserver(measure);
    observer.observe(frame);
    const table = frame.querySelector("table");
    if (table) observer.observe(table);
    const port = frame.closest<HTMLElement>(".chat-scroll");
    if (port) observer.observe(port);
    const column = frame.closest<HTMLElement>(".messages-inner");
    if (column) observer.observe(column);
    return () => observer.disconnect();
  }, [measure]);

  const toggle = useCallback(() => {
    expandedRef.current = !expandedRef.current;
    setExpanded(expandedRef.current);
  }, []);

  return (
    <div
      className={"md-table" + (expanded ? " is-expanded" : "")}
      style={
        expanded
          ? ({ "--md-table-room": `${room}px` } as CSSProperties)
          : undefined
      }
    >
      {offered ? (
        <div className="md-table-head">
          <button
            type="button"
            className="md-table-expand"
            aria-pressed={expanded}
            onClick={toggle}
          >
            {expanded ? <CollapseGlyph /> : <ExpandGlyph />}
            {t(expanded ? "markdown.table.collapse" : "markdown.table.expand")}
          </button>
        </div>
      ) : null}
      <div className="md-table-scroll" ref={frameRef}>
        <table>{props.children}</table>
      </div>
    </div>
  );
}
