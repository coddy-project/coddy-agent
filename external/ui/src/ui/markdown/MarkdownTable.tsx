import {
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { useT } from "../i18n/I18nProvider";

// A 920px column needs a 1048px scrollport to gain 48px on each side.
const MIN_GAIN_PX = 48;
const SCROLLPORT_INSET_PX = 16;

type Expansion = { room: number; shift: number; expanded: boolean };

function TableGlyph({ expanded }: { expanded: boolean }) {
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
      <path d="M13.5 2.5 9.2 6.8M2.5 13.5 6.8 9.2" />
      <path
        d={
          expanded
            ? "M9.4 2.9v3.9h3.9M6.6 13.1V9.2H2.7"
            : "M9.8 2.5h3.7v3.7M6.2 13.5H2.5V9.8"
        }
      />
    </svg>
  );
}

export function MarkdownTable({ children }: { children?: ReactNode }) {
  const { t } = useT();
  const frameRef = useRef<HTMLDivElement>(null);
  const [layout, setLayout] = useState<Expansion | null>(null);
  const expanded = layout?.expanded ?? false;

  useLayoutEffect(() => {
    const frame = frameRef.current;
    const wrapper = frame?.parentElement;
    const port = frame?.closest<HTMLElement>(".chat-scroll");
    const column = frame?.closest<HTMLElement>(".messages-inner");
    if (
      !frame ||
      !wrapper ||
      !port ||
      !column ||
      typeof ResizeObserver === "undefined"
    )
      return;

    // The observer's initial delivery batches layout across the transcript.
    // Most tables fit: don't read any ancestor geometry or render them again.
    const shell = port.closest(".shell-main");
    let dock: MutationObserver | undefined;
    const measure = () => {
      if (
        !wrapper.classList.contains("is-expanded") &&
        frame.scrollWidth <= frame.clientWidth + 1
      ) {
        setLayout(null);
        return;
      }
      const left = port.getBoundingClientRect().left + port.clientLeft;
      // On wide screens Tasks takes the margin without resizing the column
      // or the scrollport. Only overflowing tables need to track that change.
      if (shell && !dock) {
        dock = new MutationObserver(measure);
        dock.observe(shell, { attributeFilter: ["class"] });
      }
      const panel = shell?.classList.contains("shell-tasks-open")
        ? shell.querySelector(":scope > .bgtasks-panel")
        : null;
      const right = Math.min(
        left + port.clientWidth,
        panel?.getBoundingClientRect().left ?? Infinity,
      );
      const col = column.getBoundingClientRect();
      const room = Math.floor(
        Math.min(col.left - left, right - col.right) - SCROLLPORT_INSET_PX,
      );
      if (room < MIN_GAIN_PX) {
        setLayout(null);
        return;
      }
      // Lists and block quotes can indent just one side of the table.
      const box = wrapper.getBoundingClientRect();
      const shift = (col.left + col.right - box.left - box.right) / 2;
      setLayout((prev) =>
        prev?.room === room && prev.shift === shift
          ? prev
          : { room, shift, expanded: prev?.expanded ?? false },
      );
    };
    const observer = new ResizeObserver(measure);
    observer.observe(frame);
    observer.observe(port);
    observer.observe(column);
    const table = frame.querySelector("table");
    if (table) observer.observe(table);
    return () => {
      observer.disconnect();
      dock?.disconnect();
    };
  }, []);

  useLayoutEffect(() => {
    const frame = frameRef.current;
    const wrapper = frame?.parentElement;
    if (!frame || !wrapper?.classList.contains("is-expanded")) return;
    // min-width: 100% masks a shorter replacement in the expanded frame.
    // Only on a content update, measure at the original width before paint.
    wrapper.classList.remove("is-expanded");
    const fits = frame.scrollWidth <= frame.clientWidth + 1;
    wrapper.classList.add("is-expanded");
    if (fits) setLayout(null);
  }, [children]);

  return (
    <div
      className={expanded ? "md-table is-expanded" : "md-table"}
      style={
        layout?.expanded
          ? ({
              "--md-table-room": `${layout.room}px`,
              "--md-table-shift": `${layout.shift}px`,
            } as CSSProperties)
          : undefined
      }
    >
      {layout && (
        <div className="md-table-head">
          <button
            type="button"
            className="md-table-expand"
            aria-pressed={expanded}
            onClick={() => setLayout({ ...layout, expanded: !expanded })}
          >
            <TableGlyph expanded={expanded} />
            {t(expanded ? "markdown.table.collapse" : "markdown.table.expand")}
          </button>
        </div>
      )}
      <div className="md-table-scroll" ref={frameRef}>
        <table>{children}</table>
      </div>
    </div>
  );
}
