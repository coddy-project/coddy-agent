import { highlightLines, isHighlightable } from "../changes/highlightLine";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from "react";

import {
  applyMeasureProbeStyles,
  buildGutterRows,
  cursorLineIndex,
  lineHeightPxFromComputed,
  measureAllVisualRows,
  textareaTextWidthPx,
} from "./markdownLineGutter";

/** Default minimum logical rows (scheduler job body). */
export const MARKDOWN_LINE_EDITOR_MIN_ROWS = 10;

export type MarkdownLineEditorProps = {
  value: string;
  onChange: (v: string) => void;
  disabled?: boolean;
  readOnly?: boolean;
  "aria-label"?: string;
  placeholder?: string;
  /** Pad with blank logical lines up to this count (default 10). */
  minRows?: number;
  /** Extra root class, e.g. `md-line-editor--plan`. */
  className?: string;
  spellCheck?: boolean;
  language?: string;
  gutterTestId?: string;
  rootTestId?: string;
  /** Skip JS decorations and wrapping without replacing the native field. */
  plain?: boolean;
  /** One-based line requested by an external navigation, not by the caret. */
  scrollToLine?: number;
  /**
   * Optional per-line decoration: names the extra class a logical line
   * carries on its gutter number and its highlight band ("is-changed" for a
   * line edited against a baseline). Undefined or an empty string leaves the
   * line plain. Continuation rows of a wrapped line follow their line.
   */
  lineDecoration?: ((logicalLine: number) => string | undefined) | undefined;
};

export function MarkdownLineEditor(props: MarkdownLineEditorProps) {
  const minRows = props.minRows ?? MARKDOWN_LINE_EDITOR_MIN_ROWS;
  const rootRef = useRef<HTMLDivElement>(null);
  const gutterRef = useRef<HTMLDivElement>(null);
  const backdropRef = useRef<HTMLDivElement>(null);
  const taRef = useRef<HTMLTextAreaElement>(null);
  const measureRef = useRef<HTMLDivElement>(null);
  const lastJump = useRef<number | null>(null);
  const rowMeasureCacheRef = useRef(new Map<string, number>());
  const [activeLine, setActiveLine] = useState(0);
  const [visualRows, setVisualRows] = useState<number[]>([1]);
  const [lineHeightPx, setLineHeightPx] = useState(17.4);

  const rawLines = useMemo(
    () => (props.plain ? null : props.value.split("\n")),
    [props.plain, props.value],
  );

  const syntax = useMemo(
    () =>
      rawLines && props.language && isHighlightable(props.language)
        ? highlightLines(rawLines, props.language)
        : null,
    [props.language, rawLines],
  );
  const logicalCount = Math.max(rawLines?.length ?? 0, minRows);
  const gutterWidthCh = Math.max(String(logicalCount).length, 2) + 1;

  const gutterEntries = useMemo(
    () => (props.plain ? [] : buildGutterRows(visualRows)),
    [props.plain, visualRows],
  );

  const disabled = props.disabled === true || props.readOnly === true;

  const rootClass = [
    "md-line-editor",
    props.plain ? "md-line-editor--plain" : "",
    props.className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  const rootStyle = useMemo(
    () =>
      ({
        "--md-editor-line-px": `${lineHeightPx}px`,
      }) as CSSProperties,
    [lineHeightPx],
  );

  const syncActiveLine = useCallback(() => {
    const ta = taRef.current;
    if (!ta || props.plain) return;
    setActiveLine(cursorLineIndex(ta.value, ta.selectionStart));
  }, [props.plain]);

  const syncScroll = useCallback(() => {
    const ta = taRef.current;
    if (!ta) return;
    const top = ta.scrollTop;
    if (gutterRef.current) {
      gutterRef.current.scrollTop = top;
    }
    if (backdropRef.current) {
      backdropRef.current.scrollTop = top;
    }
  }, []);

  const { plain, scrollToLine } = props;
  const measure = useCallback(() => {
    const root = rootRef.current;
    const ta = taRef.current;
    if (!root || !ta) return;

    if (plain) {
      ta.style.removeProperty("height");
      root.style.removeProperty("height");
      if (scrollToLine == null || lastJump.current === scrollToLine) return;
      lastJump.current = scrollToLine;
      let end = -1;
      let rows = 0;
      const value = ta.value;
      while (rows < scrollToLine - 1) {
        end = value.indexOf("\n", end + 1);
        if (end < 0) break;
        rows++;
      }
      ta.scrollTop = rows * lineHeightPxFromComputed(getComputedStyle(ta));
      return;
    }

    ta.style.height = "0px";
    const cs = getComputedStyle(ta);
    const lhPx = lineHeightPxFromComputed(cs);
    const padY =
      (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
    const minTextareaPx = Math.ceil(lhPx * minRows + padY);
    const contentPx = ta.scrollHeight;
    const h = Math.max(contentPx, minTextareaPx);

    ta.style.height = `${h}px`;
    root.style.height = `${h}px`;
    const probe = measureRef.current;
    let counts: number[] | undefined;
    let rowPx = lhPx;
    if (probe && rawLines) {
      const textWidth = textareaTextWidthPx(ta);
      rowPx = applyMeasureProbeStyles(probe, ta, textWidth);
      setLineHeightPx(rowPx);
      counts = measureAllVisualRows(
        rawLines,
        textWidth,
        rowPx,
        probe,
        rowMeasureCacheRef.current,
      );
      while (counts.length < minRows) counts.push(1);
      const next = counts;
      setVisualRows((old) =>
        old.length === next.length && old.every((n, i) => n === next[i])
          ? old
          : next,
      );
    }

    const scroller = root.parentElement;
    if (
      !scroller ||
      !counts ||
      !rawLines ||
      scrollToLine == null ||
      lastJump.current === scrollToLine
    )
      return;
    lastJump.current = scrollToLine;
    // The wrapped editor's outer scroller moves; leave focus and selection
    // alone.
    const before = Math.max(0, scrollToLine - 1);
    let rows = 0;
    for (let i = 0; i < Math.min(before, rawLines.length - 1); i++)
      rows += counts[i]!;
    scroller.scrollTop = rows * rowPx;
  }, [minRows, plain, rawLines, scrollToLine]);

  useLayoutEffect(() => {
    measure();
  }, [props.value, disabled, measure]);

  useLayoutEffect(() => {
    syncActiveLine();
  }, [props.value, syncActiveLine]);

  useEffect(() => {
    let frame: number | null = null;
    // Measuring writes heights on both the field and the editor. Doing that
    // during ResizeObserver delivery can trigger WebKit's loop warning.
    const scheduleMeasure = () => {
      if (frame !== null) return;
      frame = requestAnimationFrame(() => {
        frame = null;
        measure();
      });
    };
    window.addEventListener("resize", scheduleMeasure);
    const root = rootRef.current;
    let ro: ResizeObserver | undefined;
    if (root && typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(scheduleMeasure);
      ro.observe(root.parentElement ?? root);
      if (taRef.current) ro.observe(taRef.current);
    }
    return () => {
      window.removeEventListener("resize", scheduleMeasure);
      ro?.disconnect();
      if (frame !== null) cancelAnimationFrame(frame);
    };
  }, [measure]);

  return (
    <div
      ref={rootRef}
      className={rootClass}
      style={rootStyle}
      data-testid={props.rootTestId}
    >
      {!props.plain && (
        <div
          ref={gutterRef}
          className="md-line-editor-gutter"
          style={{ width: `${gutterWidthCh}ch` }}
          aria-hidden
          data-testid={props.gutterTestId}
        >
          {gutterEntries.map((entry) => (
            <div
              key={`${entry.logicalLine}-${entry.visualIndex}`}
              className={[
                "md-line-editor-gutter-line",
                entry.logicalLine === activeLine ? "is-active" : "",
                entry.showNumber ? "" : "is-continuation",
                props.lineDecoration?.(entry.logicalLine) ?? "",
              ]
                .filter(Boolean)
                .join(" ")}
            >
              {entry.showNumber ? entry.logicalLine + 1 : ""}
            </div>
          ))}
        </div>
      )}
      <div className="md-line-editor-stack">
        <div ref={backdropRef} className="md-line-editor-backdrop" aria-hidden>
          {gutterEntries.map((entry) => (
            <div
              key={`hl-${entry.logicalLine}-${entry.visualIndex}`}
              className={[
                "md-line-editor-hl-band",
                entry.logicalLine === activeLine ? "is-current" : "",
                props.lineDecoration?.(entry.logicalLine) ?? "",
              ]
                .filter(Boolean)
                .join(" ")}
            />
          ))}
        </div>
        {syntax && rawLines && (
          <div
            className="md-line-editor-textarea files-editor-syntax"
            aria-hidden
          >
            {rawLines.map((line, i) => (
              <span key={i}>
                {syntax[i]?.map((part, k) => (
                  <span key={k} className={part.className}>
                    {part.text}
                  </span>
                )) ?? line}
                {i < rawLines.length - 1 ? "\n" : ""}
              </span>
            ))}
          </div>
        )}
        <textarea
          ref={taRef}
          className="md-line-editor-textarea"
          value={props.value}
          disabled={disabled}
          readOnly={props.readOnly}
          wrap={props.plain ? "off" : undefined}
          spellCheck={props.spellCheck ?? false}
          placeholder={props.placeholder}
          aria-label={props["aria-label"]}
          onChange={(ev) => {
            props.onChange(ev.target.value);
            syncActiveLine();
          }}
          onScroll={syncScroll}
          onClick={syncActiveLine}
          onKeyUp={syncActiveLine}
          onSelect={syncActiveLine}
          onFocus={syncActiveLine}
        />
        <div
          ref={measureRef}
          className="md-line-editor-hl-line md-line-editor-measure"
          aria-hidden
        />
      </div>
    </div>
  );
}
