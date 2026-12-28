import React, {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useT } from "../i18n/I18nProvider";
import {
  MARKUP_PALETTE,
  penPressure,
  penSegments,
  arrowGeometry,
  type MarkupShape,
  type Pt,
} from "../markup/markupModel";
import { MarkupToolIcon, UndoIcon } from "../markup/markupIcons";
import { letter } from "./CanvasNavigation";
import {
  canvasWrite,
  type CanvasBoard,
  type CanvasEditResult,
  type CanvasItem,
} from "./api";
import type { CameraStore } from "./cameraStore";
import { pan, zoomAt, type Camera } from "./camera";
import { registerDrawGuard, leaveDraw } from "./drawGuard";
import {
  coveredNodes,
  hitShape,
  readSketch,
  shapeBounds,
  sketchTextBox,
  translateShape,
  type SketchData,
} from "./sketch";

type Tool = "move" | "eraser" | "pen" | "rect" | "ellipse" | "arrow" | "text";
type Props = {
  sessionId: string;
  file: string;
  board: CanvasBoard;
  camera: CameraStore;
  active: boolean;
  editing?: CanvasItem;
  onEdit: (item: CanvasItem) => void;
  onExit: () => void;
  onSaved: (result: CanvasEditResult) => void;
  onAsk: (item: CanvasItem, sketch: SketchData) => void;
  readOnly: boolean;
};

function Shape({
  shape,
  id,
  onDoubleClick,
}: {
  shape: MarkupShape;
  id?: string;
  onDoubleClick?: () => void;
}) {
  const common = {
    fill: "none",
    stroke: shape.color,
    strokeWidth: shape.kind === "text" ? 0 : shape.width,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    "data-node-id": id,
    onDoubleClick,
  };
  if (shape.kind === "text")
    return (
      <text
        {...common}
        fill={shape.color}
        stroke="none"
        x={shape.at.x}
        y={shape.at.y}
        dominantBaseline="text-before-edge"
        textLength={sketchTextBox(shape).width}
        lengthAdjust="spacingAndGlyphs"
        fontSize={shape.size}
        fontWeight="bold"
      >
        {shape.text}
      </text>
    );
  if (shape.kind === "pen") {
    if (shape.points.length === 1)
      return (
        <circle
          {...common}
          cx={shape.points[0]?.x}
          cy={shape.points[0]?.y}
          r={shape.width / 2}
          fill={shape.color}
        />
      );
    return (
      <g>
        {penSegments(shape).map((s, i) => (
          <path
            key={i}
            {...common}
            strokeWidth={s.width}
            d={`M ${s.from.x} ${s.from.y} ${s.ctrl ? `Q ${s.ctrl.x} ${s.ctrl.y}` : "L"} ${s.to.x} ${s.to.y}`}
          />
        ))}
      </g>
    );
  }
  if (shape.kind === "arrow") {
    const g = arrowGeometry(shape.a, shape.b, shape.width);
    return (
      <g>
        <path
          {...common}
          d={`M ${shape.a.x} ${shape.a.y} L ${g.shaftEnd.x} ${g.shaftEnd.y}`}
        />
        <polygon
          {...common}
          fill={shape.color}
          points={g.head.map((p) => `${p.x},${p.y}`).join(" ")}
        />
      </g>
    );
  }
  const x = Math.min(shape.a.x, shape.b.x),
    y = Math.min(shape.a.y, shape.b.y),
    w = Math.abs(shape.a.x - shape.b.x),
    h = Math.abs(shape.a.y - shape.b.y);
  return shape.kind === "rect" ? (
    <rect {...common} x={x} y={y} width={w} height={h} />
  ) : (
    <ellipse {...common} cx={x + w / 2} cy={y + h / 2} rx={w / 2} ry={h / 2} />
  );
}

export function CanvasDraw({
  sessionId,
  file,
  board,
  camera,
  active,
  editing,
  onEdit,
  onExit,
  onSaved,
  onAsk,
  readOnly,
}: Props) {
  const { t } = useT();
  const cam = useSyncExternalStore(
    (cb) => camera.subscribe(cb),
    () => camera.get(),
  );
  const [shapes, setShapes] = useState<MarkupShape[]>([]);
  const [history, setHistory] = useState<MarkupShape[][]>([]);
  const [tool, setTool] = useState<Tool>("pen");
  const [color, setColor] = useState("#ff3b30");
  const [recent, setRecent] = useState<string[]>(() => {
    try {
      const x: unknown = JSON.parse(
        localStorage.getItem("coddy.canvas.colors") || "[]",
      );
      return Array.isArray(x)
        ? x
            .filter(
              (v): v is string =>
                typeof v === "string" && /^#[0-9a-f]{6}$/i.test(v),
            )
            .slice(0, 8)
        : [];
    } catch {
      return [];
    }
  });
  const [palette, setPalette] = useState(false);
  const [selected, setSelected] = useState<number[]>([]);
  const [draft, setDraft] = useState<MarkupShape | null>(null);
  const [textDraft, setTextDraft] = useState<{
    at: Pt;
    value: string;
    color: string;
  } | null>(null);
  const textRef = useRef(textDraft);
  const [selectionBox, setSelectionBox] = useState<{ a: Pt; b: Pt } | null>(
    null,
  );
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const loadedRef = useRef(false);
  const [saving, setSaving] = useState(false);
  const savingRef = useRef(false);
  const [saved, setSaved] = useState<Map<string, SketchData>>(new Map());
  const sketchReads = useRef(new Map<string, Promise<SketchData>>());
  const surface = useRef<SVGSVGElement>(null);
  // Chromium can treat a quick stroke as a fling even with touch-action:none,
  // swallowing the next toolbar tap. Claim the touch on the drawing surface,
  // not its text field. React's delegated touchstart listener is passive.
  useEffect(() => {
    const layer = surface.current;
    if (!layer || !active || readOnly) return;
    const claimStroke = (event: TouchEvent) => {
      if (event.cancelable && !(event.target instanceof HTMLInputElement))
        event.preventDefault();
    };
    layer.addEventListener("touchstart", claimStroke, { passive: false });
    return () => layer.removeEventListener("touchstart", claimStroke);
  }, [active, readOnly]);
  const touches = useRef(new Map<number, Pt>());
  const pinch = useRef<{ camera: Camera; center: Pt; distance: number } | null>(
    null,
  );
  const pinchLocked = useRef(false);
  const textTap = useRef<{ pointer: number; start: Pt } | null>(null);
  const gesture = useRef<{
    start: Pt;
    base: MarkupShape[];
    indices: number[];
    pointer: number;
    last: Pt;
    erased: boolean;
  } | null>(null);
  const pending = useRef<((value: boolean) => void) | null>(null);
  const historyRef = useRef(history);
  const activeRef = useRef(active);
  activeRef.current = active;
  const shapesRef = useRef(shapes);
  const updateShapes = (next: MarkupShape[]) => {
    shapesRef.current = next;
    setShapes(next);
  };
  const updateHistory = (next: MarkupShape[][]) => {
    historyRef.current = next;
    setHistory(next);
  };
  const reset = () => {
    updateShapes([]);
    updateHistory([]);
    setSelected([]);
    setDraft(null);
    setSelectionBox(null);
    touches.current.clear();
    pinch.current = null;
    pinchLocked.current = false;
    textTap.current = null;
    textRef.current = null;
    setTextDraft(null);
    gesture.current = null;
  };
  const isDirty = () => !!historyRef.current.length || !!textRef.current?.value;
  useEffect(
    () =>
      registerDrawGuard(
        () => {
          if (!activeRef.current) return Promise.resolve(true);
          if (savingRef.current) return Promise.resolve(false);
          if (!isDirty()) return Promise.resolve(true);
          if (pending.current) return Promise.resolve(false);
          setAsking(true);
          return new Promise((resolve) => {
            pending.current = resolve;
          });
        },
        () => activeRef.current && (savingRef.current || isDirty()),
      ),
    [],
  );
  useEffect(
    () => () => {
      pending.current?.(false);
      pending.current = null;
    },
    [],
  );
  useEffect(() => {
    if (!active) return;
    const handler = (e: BeforeUnloadEvent) => {
      if (!savingRef.current && !isDirty()) return;
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", handler);
    return () => window.removeEventListener("beforeunload", handler);
  }, [active]);
  const read = (item: CanvasItem) => {
    // Share only pending reads. Later board refreshes can pick up rewrites
    // to the same SVG path, for which the canvas has no per-file stamp.
    const key = JSON.stringify([sessionId, item.file, item.x, item.y]);
    const reads = sketchReads.current;
    const pending = reads.get(key);
    if (pending) return pending;
    const request = readSketch(sessionId, item);
    reads.set(key, request);
    const done = () => reads.delete(key);
    void request.then(done, done);
    return request;
  };
  useLayoutEffect(() => {
    let cancelled = false;
    reset();
    loadedRef.current = active && !editing;
    setLoaded(loadedRef.current);
    setError("");
    if (active && editing) {
      void read(editing).then(
        (data) => {
          if (!cancelled) {
            updateShapes(data.shapes);
            loadedRef.current = true;
            setLoaded(true);
          }
        },
        (e) => {
          if (!cancelled) setError(String(e));
        },
      );
    }
    return () => {
      cancelled = true;
    };
  }, [active, editing?.id, editing?.file, file, sessionId]);
  useEffect(() => {
    let cancelled = false;
    const items = board.items.filter((n) => n.sketch && n.file);
    void Promise.all(
      items.map(async (item) => {
        try {
          return [item.id, await read(item)] as const;
        } catch {
          return null;
        }
      }),
    ).then((rows) => {
      if (!cancelled)
        setSaved(
          new Map(rows.filter((x): x is NonNullable<typeof x> => x !== null)),
        );
    });
    return () => {
      cancelled = true;
    };
  }, [board.items, sessionId]);
  const commit = (next: MarkupShape[], previous = shapesRef.current) => {
    updateHistory([...historyRef.current, previous]);
    updateShapes(next);
  };
  const canEdit = () =>
    active &&
    !readOnly &&
    loadedRef.current &&
    !savingRef.current &&
    !pending.current;
  const undo = () => {
    if (!canEdit() || gesture.current) return;
    const history = historyRef.current;
    const previous = history[history.length - 1];
    if (!previous) return;
    updateHistory(history.slice(0, -1));
    updateShapes(previous);
  };
  const finishText = (save: boolean) => {
    const current = textRef.current;
    if (!current || !canEdit()) return;
    textRef.current = null;
    setTextDraft(null);
    if (save && current.value)
      commit([
        ...shapesRef.current,
        {
          kind: "text",
          at: current.at,
          text: current.value,
          color: current.color,
          size: 24,
        },
      ]);
  };
  const placeText = (at: Pt) => {
    finishText(true);
    const next = { at, color, value: "" };
    textRef.current = next;
    setTextDraft(next);
  };
  const chooseColor = (value: string) => {
    setColor(value);
    const next = [value, ...recent.filter((c) => c !== value)].slice(0, 8);
    setRecent(next);
    try {
      localStorage.setItem("coddy.canvas.colors", JSON.stringify(next));
    } catch {
      /* storage may be disabled */
    }
  };
  const point = (e: React.PointerEvent): Pt => {
    const r = surface.current!.getBoundingClientRect();
    return {
      x: (e.clientX - r.left - cam.x) / cam.scale,
      y: (e.clientY - r.top - cam.y) / cam.scale,
    };
  };
  const down = (e: React.PointerEvent<SVGSVGElement>) => {
    if (!canEdit() || e.button !== 0 || e.target instanceof HTMLInputElement)
      return;
    if (e.pointerType === "touch") {
      const rect = e.currentTarget.getBoundingClientRect();
      touches.current.set(e.pointerId, {
        x: e.clientX - rect.left,
        y: e.clientY - rect.top,
      });
      if (touches.current.size >= 2) {
        e.stopPropagation();
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        const [a, b] = [...touches.current.values()];
        if (a && b && !pinch.current) {
          if (gesture.current) updateShapes(gesture.current.base);
          gesture.current = null;
          textTap.current = null;
          setDraft(null);
          setSelectionBox(null);
          pinchLocked.current = true;
          pinch.current = {
            camera: camera.get(),
            center: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 },
            distance: Math.hypot(a.x - b.x, a.y - b.y) || 1,
          };
        }
        return;
      }
      if (pinchLocked.current) return;
    }
    if (!e.isPrimary) return;
    e.stopPropagation();
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    if (tool === "text") {
      if (e.pointerType === "touch") {
        textTap.current = {
          pointer: e.pointerId,
          start: { x: e.clientX, y: e.clientY },
        };
      } else placeText(point(e));
      return;
    }
    if (gesture.current) return;
    const p = point(e),
      base = shapesRef.current;
    const hit = base
      .map((s, i) => (hitShape(s, p, 5 / cam.scale) ? i : -1))
      .filter((i) => i >= 0)
      .pop();
    let indices = selected;
    if (tool === "move") {
      indices =
        hit === undefined
          ? []
          : e.shiftKey
            ? selected.includes(hit)
              ? selected.filter((i) => i !== hit)
              : [...selected, hit]
            : selected.includes(hit)
              ? selected
              : [hit];
      setSelected(indices);
      if (hit === undefined) setSelectionBox({ a: p, b: p });
    }
    gesture.current = {
      start: p,
      base,
      indices,
      pointer: e.pointerId,
      last: p,
      erased: false,
    };
    if (tool === "eraser" && hit !== undefined) {
      gesture.current.erased = true;
      updateShapes(base.filter((_, i) => i !== hit));
    }
    if (tool === "pen") {
      const pressure = penPressure(e);
      setDraft({
        kind: "pen",
        color,
        width: 4,
        points: [p],
        ...(pressure === undefined ? {} : { pressures: [pressure] }),
      });
    }
    if (tool === "rect" || tool === "ellipse" || tool === "arrow")
      setDraft({ kind: tool, color, width: 4, a: p, b: p });
  };
  const movedPastTap = (e: React.PointerEvent, start: Pt) =>
    Math.hypot(e.clientX - start.x, e.clientY - start.y) > 4;
  const move = (e: React.PointerEvent<SVGSVGElement>) => {
    if (!canEdit()) return;
    if (e.pointerType === "touch" && touches.current.has(e.pointerId)) {
      const rect = e.currentTarget.getBoundingClientRect();
      touches.current.set(e.pointerId, {
        x: e.clientX - rect.left,
        y: e.clientY - rect.top,
      });
      if (pinchLocked.current) {
        e.stopPropagation();
        e.preventDefault();
        const [a, b] = [...touches.current.values()];
        const start = pinch.current;
        if (a && b && start) {
          const center = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
          const factor = Math.hypot(a.x - b.x, a.y - b.y) / start.distance;
          camera.move(
            pan(
              zoomAt(start.camera, factor, start.center),
              center.x - start.center.x,
              center.y - start.center.y,
            ),
          );
        }
        return;
      }
    }
    const tap = textTap.current;
    if (tap?.pointer === e.pointerId) {
      if (movedPastTap(e, tap.start)) textTap.current = null;
      return;
    }
    const g = gesture.current;
    if (!g || g.pointer !== e.pointerId) return;
    e.stopPropagation();
    const p = point(e);
    if (tool === "move" && g.indices.length)
      updateShapes(
        g.base.map((s, i) =>
          g.indices.includes(i)
            ? translateShape(s, p.x - g.start.x, p.y - g.start.y)
            : s,
        ),
      );
    else if (tool === "move") setSelectionBox({ a: g.start, b: p });
    else if (tool === "eraser") {
      const from = g.last;
      g.last = p;
      const steps = Math.min(
        4096,
        Math.max(
          1,
          Math.ceil((Math.hypot(p.x - from.x, p.y - from.y) * cam.scale) / 5),
        ),
      );
      const current = shapesRef.current;
      const crossed = (shape: MarkupShape) => {
        for (let i = 0; i <= steps; i++) {
          if (
            hitShape(
              shape,
              {
                x: from.x + ((p.x - from.x) * i) / steps,
                y: from.y + ((p.y - from.y) * i) / steps,
              },
              6 / cam.scale,
            )
          )
            return true;
        }
        return false;
      };
      const next = current.filter((s) => !crossed(s));
      if (next.length !== current.length) {
        g.erased = true;
        updateShapes(next);
      }
    } else
      setDraft((current) => {
        if (!current) return current;
        if (current.kind === "pen") {
          const pressure = penPressure(e);
          return {
            ...current,
            points: [...current.points, p],
            ...(current.pressures
              ? { pressures: [...current.pressures, pressure ?? 0.5] }
              : {}),
          };
        }
        if (current.kind === "text") return current;
        return { ...current, b: p };
      });
  };
  const up = (e: React.PointerEvent<SVGSVGElement>) => {
    if (e.pointerType === "touch") {
      touches.current.delete(e.pointerId);
      if (pinchLocked.current) {
        e.stopPropagation();
        if (!touches.current.size) {
          pinchLocked.current = false;
          pinch.current = null;
        }
        return;
      }
    }
    const tap = textTap.current;
    if (tap?.pointer === e.pointerId) {
      e.stopPropagation();
      textTap.current = null;
      if (canEdit() && tool === "text" && !movedPastTap(e, tap.start))
        placeText(point(e));
      return;
    }
    const g = gesture.current;
    if (!g || g.pointer !== e.pointerId) return;
    e.stopPropagation();
    if (!canEdit()) {
      cancelGesture();
      return;
    }
    gesture.current = null;
    if (draft) {
      commit([...g.base, draft], g.base);
      setDraft(null);
    } else if (tool === "move" && !g.indices.length) {
      const p = point(e);
      const x = Math.min(g.start.x, p.x),
        y = Math.min(g.start.y, p.y);
      const right = Math.max(g.start.x, p.x),
        bottom = Math.max(g.start.y, p.y);
      setSelected(
        g.base.flatMap((shape, i) => {
          const box = shapeBounds([shape]);
          return box &&
            box.x >= x &&
            box.y >= y &&
            box.x + box.width <= right &&
            box.y + box.height <= bottom
            ? [i]
            : [];
        }),
      );
      setSelectionBox(null);
    } else if (
      g.erased ||
      (tool === "move" &&
        g.indices.length &&
        (point(e).x !== g.start.x || point(e).y !== g.start.y))
    )
      updateHistory([...historyRef.current, g.base]);
  };
  const cancelGesture = () => {
    const g = gesture.current;
    if (!g) return false;
    updateShapes(g.base);
    setDraft(null);
    setSelectionBox(null);
    gesture.current = null;
    return true;
  };
  useEffect(() => {
    if (!active) return;
    const key = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (
        e.defaultPrevented ||
        e.isComposing ||
        el?.isContentEditable ||
        /^(INPUT|TEXTAREA|SELECT)$/.test(el?.tagName)
      )
        return;
      if (e.key === "Escape") {
        if (document.fullscreenElement || pending.current) return;
        e.preventDefault();
        e.stopImmediatePropagation();
        if (!cancelGesture())
          void leaveDraw().then((ok) => {
            if (ok) {
              reset();
              onExit();
            }
          });
        return;
      }
      if (!canEdit()) return;
      if (
        (e.ctrlKey || e.metaKey) &&
        !e.shiftKey &&
        !e.altKey &&
        letter(e, "z")
      ) {
        e.preventDefault();
        e.stopImmediatePropagation();
        undo();
        return;
      }
      if (!e.ctrlKey && !e.metaKey && !e.altKey) {
        const keys: Record<string, Tool> = {
          v: "move",
          e: "eraser",
          p: "pen",
          r: "rect",
          o: "ellipse",
          a: "arrow",
          t: "text",
        };
        const next = keys[e.key.toLowerCase()];
        if (next && !gesture.current && !textTap.current) {
          e.preventDefault();
          setTool(next);
        }
      }
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [active, onExit, readOnly]);
  const finish = async (send: boolean) => {
    if (!canEdit() || gesture.current || textTap.current) return;
    finishText(true);
    const shapes = shapesRef.current;
    if (!shapes.length) return;
    const over = coveredNodes(shapes, [
      ...board.items.filter((n) => n.id !== editing?.id),
      ...board.frames,
    ]);
    const body = {
      shapes,
      over,
      ...(editing ? { replace: editing.id, stamp: board.stamp } : {}),
    };
    const bytes = new TextEncoder().encode(JSON.stringify(body)).length;
    const bounds = shapeBounds(shapes);
    if (
      shapes.length > 5000 ||
      bytes > 1_000_000 ||
      !bounds ||
      bounds.width > 20000 ||
      bounds.height > 20000
    ) {
      setError(t("canvas.draw.tooLarge"));
      return;
    }
    savingRef.current = true;
    setSaving(true);
    setError("");
    try {
      const result = await canvasWrite(sessionId, file, "sketches", body);
      onSaved(result);
      if (send && result.id && result.file)
        onAsk(
          {
            id: result.id,
            type: "file",
            file: result.file,
            x: bounds.x,
            y: bounds.y,
            width: Math.max(60, bounds.width),
            height: Math.max(40, bounds.height),
          },
          { shapes, over: result.over ?? over },
        );
      reset();
      onExit();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  };
  const answer = (discard: boolean) => {
    setAsking(false);
    const resolve = pending.current;
    pending.current = null;
    if (discard) reset();
    resolve?.(discard);
  };
  const currentShapes = active ? [...shapes, ...(draft ? [draft] : [])] : [];
  const editDisabled = !loaded || readOnly || saving || asking;
  const saveDisabled = editDisabled || (!shapes.length && !textDraft?.value);
  return (
    <>
      <svg
        ref={surface}
        className={`canvas-draw-layer${active ? " is-active" : ""}`}
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={(e) => {
          if (textTap.current?.pointer === e.pointerId) textTap.current = null;
          touches.current.delete(e.pointerId);
          if (!touches.current.size) {
            pinch.current = null;
            pinchLocked.current = false;
          }
          if (gesture.current?.pointer === e.pointerId) cancelGesture();
        }}
      >
        <g transform={`translate(${cam.x} ${cam.y}) scale(${cam.scale})`}>
          {board.items
            .filter((n) => n.sketch && n.id !== editing?.id)
            .flatMap((n) =>
              (saved.get(n.id)?.shapes ?? []).map((s, i) => (
                <Shape
                  key={`${n.id}-${i}`}
                  shape={s}
                  id={n.id}
                  onDoubleClick={() => {
                    if (!active && !readOnly) onEdit(n);
                  }}
                />
              )),
            )}
          {currentShapes.map((s, i) => (
            <Shape key={`draft-${i}`} shape={s} />
          ))}
          {textDraft && (
            <foreignObject
              x={textDraft.at.x}
              y={textDraft.at.y}
              width={280}
              height={44}
            >
              <input
                autoFocus
                disabled={editDisabled}
                aria-label={t("canvas.draw.text")}
                value={textDraft.value}
                onChange={(e) => {
                  const current = textRef.current;
                  if (!current || !canEdit()) return;
                  const next = { ...current, value: e.target.value };
                  textRef.current = next;
                  setTextDraft(next);
                }}
                onBlur={() => finishText(true)}
                onKeyDown={(e) => {
                  if (e.key === "Escape" || e.key === "Enter") {
                    e.preventDefault();
                    e.stopPropagation();
                    finishText(e.key === "Enter");
                  }
                }}
              />
            </foreignObject>
          )}
          {selectionBox && (
            <rect
              x={Math.min(selectionBox.a.x, selectionBox.b.x)}
              y={Math.min(selectionBox.a.y, selectionBox.b.y)}
              width={Math.abs(selectionBox.b.x - selectionBox.a.x)}
              height={Math.abs(selectionBox.b.y - selectionBox.a.y)}
              fill="none"
              stroke="currentColor"
              strokeDasharray="5 5"
              strokeWidth={1 / cam.scale}
            />
          )}
        </g>
      </svg>
      {active && (
        <div
          className="canvas-draw-toolbar"
          role="toolbar"
          aria-label={t("canvas.draw.toolbar")}
        >
          {(
            [
              "move",
              "pen",
              "rect",
              "ellipse",
              "arrow",
              "text",
              "eraser",
            ] as Tool[]
          ).map((name) => (
            <button
              key={name}
              type="button"
              disabled={editDisabled}
              title={t(`canvas.draw.${name}`)}
              aria-label={t(`canvas.draw.${name}`)}
              aria-pressed={tool === name}
              onClick={() => {
                if (canEdit() && !gesture.current && !textTap.current)
                  setTool(name);
              }}
            >
              {name === "move" ? (
                "↖"
              ) : name === "eraser" ? (
                "⌫"
              ) : (
                <MarkupToolIcon tool={name} />
              )}
            </button>
          ))}
          <div className="canvas-draw-swatches">
            {MARKUP_PALETTE.map((c) => (
              <button
                key={c.id}
                type="button"
                disabled={editDisabled}
                aria-label={c.id}
                aria-pressed={color === c.color}
                onClick={() => chooseColor(c.color)}
                style={{ background: c.color }}
              />
            ))}
          </div>
          <button
            type="button"
            disabled={editDisabled}
            onClick={() => setPalette(!palette)}
            aria-label={t("canvas.draw.palette")}
          >
            ●
          </button>
          {palette && (
            <div className="canvas-draw-palette">
              {[...recent, "#2dd4bf", "#a855f7", "#ec4899", "#64748b"].map(
                (c, i) => (
                  <button
                    key={`${c}-${i}`}
                    type="button"
                    disabled={editDisabled}
                    aria-label={c}
                    style={{ background: c }}
                    onClick={() => chooseColor(c)}
                  />
                ),
              )}
              <input
                type="color"
                disabled={editDisabled}
                aria-label={t("canvas.draw.customColor")}
                value={color}
                onChange={(e) => chooseColor(e.target.value)}
              />
            </div>
          )}
          <button
            type="button"
            data-testid="canvas-draw-undo"
            aria-label={t("canvas.draw.undo")}
            aria-keyshortcuts="Control+Z Meta+Z"
            title={`${t("canvas.draw.undo")} (Ctrl+Z / ⌘Z)`}
            disabled={editDisabled || !history.length}
            onClick={undo}
          >
            <UndoIcon />
          </button>
          <button
            type="button"
            disabled={saving}
            onClick={() =>
              void leaveDraw().then((ok) => {
                if (ok) {
                  reset();
                  onExit();
                }
              })
            }
          >
            {t("canvas.draw.cancel")}
          </button>
          <button
            type="button"
            disabled={saveDisabled}
            onClick={() => void finish(false)}
          >
            {t("canvas.draw.done")}
          </button>
          <button
            type="button"
            disabled={saveDisabled}
            onClick={() => void finish(true)}
          >
            {t("canvas.draw.send")}
          </button>
          {error && <span role="alert">{error}</span>}
        </div>
      )}
      <ConfirmDialog
        container={document.fullscreenElement}
        open={asking}
        title={t("canvas.draw.exitQuestion")}
        ariaLabel={t("canvas.draw.exitQuestion")}
        cancelLabel={t("canvas.draw.keep")}
        confirmLabel={t("canvas.draw.discardAction")}
        variant="danger"
        onCancel={() => answer(false)}
        onConfirm={() => answer(true)}
      />
    </>
  );
}
