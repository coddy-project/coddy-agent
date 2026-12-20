import {
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { IconExpand, IconRestore } from "../files/windowIcons";
import { useT } from "../i18n/I18nProvider";

// A 920px column needs a 1048px scrollport to gain 48px on each side.
const MIN_GAIN_PX = 48;
const SCROLLPORT_INSET_PX = 16;
// The row padding and scrollport inset already leave 30px beside the frame.
// A further 16px fits the 28px button, a 6px gap and 12px to the edge.
const ACTION_RESERVE_PX = 16;

type Expansion = { room: number; shift: number; expanded: boolean };

export function MarkdownTable({ children }: { children?: ReactNode }) {
  const { t } = useT();
  const frameRef = useRef<HTMLDivElement>(null);
  const [layout, setLayout] = useState<Expansion | null>(null);
  const expanded = layout?.expanded ?? false;
  const label = t(
    expanded ? "markdown.table.collapse" : "markdown.table.expand",
  );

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
              "--md-table-room": `${layout.room - ACTION_RESERVE_PX}px`,
              "--md-table-shift": `${layout.shift}px`,
            } as CSSProperties)
          : undefined
      }
    >
      {layout && (
        <span className="rail-tip-host md-table-action">
          <button
            type="button"
            className="md-table-expand"
            aria-label={label}
            aria-pressed={expanded}
            onClick={() => setLayout({ ...layout, expanded: !expanded })}
          >
            {expanded ? <IconRestore /> : <IconExpand />}
          </button>
          <span className="rail-tip" role="tooltip" aria-hidden="true">
            {label}
          </span>
        </span>
      )}
      <div className="md-table-scroll" ref={frameRef}>
        <table>{children}</table>
      </div>
    </div>
  );
}
