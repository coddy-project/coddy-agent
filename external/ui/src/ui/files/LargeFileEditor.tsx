import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { highlightLines, isHighlightable } from "../changes/highlightLine";

// Matches the fixed, unwrapped line height in _files.scss.
const ROW_PX = 20;

/** A native unwrapped textarea with decorations only for the visible rows. */
export function LargeFileEditor(props: {
  value: string;
  language: string;
  label: string;
  changed: Set<number> | null;
  scrollToLine: number;
  onChange: (value: string) => void;
}) {
  const field = useRef<HTMLTextAreaElement>(null);
  const [offset, setOffset] = useState({ top: 0, left: 0 });
  const [height, setHeight] = useState(600);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    const resize = () => setHeight(el.clientHeight);
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const lines = useMemo(() => props.value.split("\n"), [props.value]);
  const lastJump = useRef<number | null>(null);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el || lastJump.current === props.scrollToLine) return;
    lastJump.current = props.scrollToLine;
    el.scrollTop =
      (Math.min(lines.length, Math.max(1, props.scrollToLine)) - 1) * ROW_PX;
    setOffset({ top: el.scrollTop, left: el.scrollLeft });
  }, [lines.length, props.scrollToLine]);
  const row = ROW_PX;
  const start = Math.max(0, Math.floor(offset.top / row));
  const visible = useMemo(
    () => lines.slice(start, start + Math.ceil(height / row) + 2),
    [lines, start, height],
  );
  const syntax = useMemo(
    () =>
      isHighlightable(props.language)
        ? highlightLines(visible, props.language)
        : null,
    [visible, props.language],
  );
  return (
    <div className="files-large-editor" data-testid="files-line-editor">
      <div className="files-large-gutter" aria-hidden>
        <div style={{ transform: `translateY(${start * row - offset.top}px)` }}>
          {visible.map((_, i) => (
            <div
              key={start + i}
              className={
                props.changed?.has(start + i) ? "is-changed" : undefined
              }
            >
              {start + i + 1}
            </div>
          ))}
        </div>
      </div>
      <div className="files-large-field">
        {syntax && (
          <div aria-hidden className="files-large-mirror files-editor-syntax">
            <div
              style={{
                transform: `translate(${-offset.left}px,${start * row - offset.top}px)`,
              }}
            >
              {visible.map((line, i) => (
                <div key={start + i}>
                  {syntax[i]?.map((part, k) => (
                    <span key={k} className={part.className}>
                      {part.text}
                    </span>
                  )) ?? line}
                </div>
              ))}
            </div>
          </div>
        )}
        <textarea
          ref={field}
          wrap="off"
          spellCheck={false}
          aria-label={props.label}
          value={props.value}
          onChange={(e) => props.onChange(e.currentTarget.value)}
          onScroll={(e) =>
            setOffset({
              top: e.currentTarget.scrollTop,
              left: e.currentTarget.scrollLeft,
            })
          }
        />
      </div>
    </div>
  );
}
