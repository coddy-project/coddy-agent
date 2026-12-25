import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from "react";
import type { CanvasFrame, CanvasItem, CanvasSide, NodeChange } from "./api";
import type { CameraStore } from "./cameraStore";
import type { Rect } from "./camera";
import { insideGroup, isImageFile, sideAnchor, type Point } from "./jsonCanvas";
import { useT } from "../i18n/I18nProvider";

export const sides: CanvasSide[] = ["top", "right", "bottom", "left"];
export function boardPoint(
  el: HTMLElement,
  camera: CameraStore,
  x: number,
  y: number,
) {
  const box = el.getBoundingClientRect();
  const c = camera.get();
  return {
    x: Math.round((x - box.left - c.x) / c.scale),
    y: Math.round((y - box.top - c.y) / c.scale),
  };
}
export function targetId(el: Element) {
  const d = el.closest<HTMLElement>(
    "[data-node-id],[data-edge-id],[data-frame-id]",
  )?.dataset;
  return d?.nodeId ?? d?.frameId ?? d?.edgeId;
}
export function interactive(el: Element) {
  // The Files window itself is a dialog; only dialogs inside the board own the pointer.
  return !!el.closest(
    "a,button,input,textarea,select,[contenteditable=true],.canvas-board [role=dialog]",
  );
}
type Node = CanvasFrame | CanvasItem;
type Event = ReactPointerEvent<HTMLDivElement>;
type Start = {
  id: number;
  node: Node;
  at: Point;
  scale: number;
  moving: boolean;
  clone: boolean;
  members: Node[];
  resize?: number;
  side?: CanvasSide;
};
function isMac() {
  return /Mac|iPhone|iPad/.test(navigator.platform);
}
function distance(
  s: Start,
  e: Event,
): { width: number; height: number } | { dx: number; dy: number } {
  const step = (isMac() ? e.ctrlKey : e.altKey) ? 1 : 20;
  // Preserve an imported offset when moved by exactly a whole grid step.
  const delta = (pos: number, px: number) =>
    (px / s.scale) % step === 0
      ? px / s.scale
      : Math.round((pos + px / s.scale) / step) * step - pos;
  const n = s.node;
  if (s.resize !== undefined) {
    const frame = "path" in n;
    let width = Math.max(
      frame ? 320 : 60,
      n.width + delta(n.width, e.clientX - s.at.x),
    );
    let height = Math.max(
      frame ? 320 : 40,
      n.height + delta(n.height, e.clientY - s.at.y),
    );
    if (s.resize > 0) {
      width = Math.max(width, Math.ceil(40 * s.resize));
      height = Math.round(width / s.resize);
    }
    return { width, height };
  }
  return {
    dx: delta(n.x, e.clientX - s.at.x),
    dy: delta(n.y, e.clientY - s.at.y),
  };
}
function closestSide(rect: Rect, p: Point) {
  const dist = (side: CanvasSide) => {
    const a = sideAnchor(rect, side);
    return Math.hypot(a.x - p.x, a.y - p.y);
  };
  return sides.reduce((a, b) => (dist(a) < dist(b) ? a : b));
}

export function useCanvasGestures(args: {
  nodes: Node[];
  selection: Set<string>;
  camera: CameraStore;
  enabled: boolean;
  place: (moves: NodeChange[]) => void;
  clone: (ids: string[], dx: number, dy: number) => void;
  edge: (
    fromNode: string,
    fromSide: CanvasSide,
    toNode: string,
    toSide: CanvasSide,
  ) => void;
  select: (ids: string[]) => void;
  openMenu: (p: Point, id?: string) => void;
}) {
  const { t } = useT();
  const { camera, nodes, selection, enabled } = args;
  const start = useRef<Start | null>(null);
  const hold = useRef<{ id: number; at: Point; timer: number } | null>(null);
  const [drag, setDrag] = useState<{
    ids: Set<string>;
    dx: number;
    dy: number;
  } | null>(null);
  const [resize, setResize] = useState<{
    id: string;
    width: number;
    height: number;
  } | null>(null);
  const [wire, setWire] = useState<{ a: Point; b: Point } | null>(null);
  const moved = useRef(false);
  function stopHold() {
    if (hold.current) window.clearTimeout(hold.current.timer);
    hold.current = null;
  }
  useEffect(() => stopHold, []);
  const cancel = useCallback((id?: number) => {
    if (id === undefined || hold.current?.id === id) stopHold();
    if (id !== undefined && start.current?.id !== id) return;
    start.current = null;
    setDrag(null);
    setResize(null);
    setWire(null);
  }, []);
  useEffect(() => {
    const blur = () => cancel();
    // Before the drag threshold there is no capture. A release outside the
    // board must still retire this press before the next pointer move.
    const released = (event: PointerEvent) => cancel(event.pointerId);
    window.addEventListener("blur", blur);
    window.addEventListener("pointerup", released);
    window.addEventListener("pointercancel", released);
    return () => {
      window.removeEventListener("blur", blur);
      window.removeEventListener("pointerup", released);
      window.removeEventListener("pointercancel", released);
    };
  }, [cancel]);
  function down(e: Event) {
    cancel();
    moved.current = false;
    if (e.button !== 0) return;
    const target = e.target as Element;
    const handle = target.closest<HTMLElement>("[data-grip]");
    if (!handle && interactive(target)) return;
    const id = handle?.dataset.grip ?? targetId(target);
    const at = { x: e.clientX, y: e.clientY };
    if (e.pointerType === "touch" && (id || target === e.currentTarget))
      hold.current = {
        id: e.pointerId,
        at,
        timer: window.setTimeout(() => {
          start.current = null;
          moved.current = true;
          args.openMenu(at, id);
        }, 550),
      };
    if (!enabled || !id) return;
    const node = nodes.find((n) => n.id === id);
    if (!node) return;
    const ids = new Set(selection.has(id) ? [...selection] : [id]);
    for (const n of nodes)
      if (ids.has(n.id) && "type" in n && n.type === "group")
        for (const member of insideGroup(n, nodes)) ids.add(member);
    const s: Start = {
      id: e.pointerId,
      node,
      at,
      scale: camera.get().scale,
      moving: false,
      clone: isMac() ? e.altKey : e.ctrlKey,
      members: nodes.filter((n) => ids.has(n.id)),
    };
    if (handle) {
      e.preventDefault();
      if (handle.dataset.side) s.side = handle.dataset.side as CanvasSide;
      else {
        const image = "file" in node && node.file && isImageFile(node.file);
        const img = image
          ? Array.from(
              e.currentTarget.querySelectorAll<HTMLImageElement>(
                ".canvas-node-image",
              ),
            ).find((i) => targetId(i) === id)
          : null;
        s.resize = image
          ? img?.naturalHeight
            ? img.naturalWidth / img.naturalHeight
            : node.width / node.height
          : 0;
      }
      e.currentTarget.setPointerCapture?.(e.pointerId);
    }
    start.current = s;
  }
  function move(e: Event) {
    if (e.pointerType === "mouse" && !(e.buttons & 1)) {
      cancel(e.pointerId);
      return;
    }
    const h = hold.current;
    if (h && Math.hypot(e.clientX - h.at.x, e.clientY - h.at.y) > 4) stopHold();
    const s = start.current;
    if (!enabled || !s || s.id !== e.pointerId) return;
    if (!s.moving) {
      if (Math.abs(e.clientX - s.at.x) + Math.abs(e.clientY - s.at.y) < 4)
        return;
      stopHold();
      s.moving = true;
      moved.current = true;
      e.currentTarget.setPointerCapture?.(e.pointerId);
    }
    if (s.side) {
      setWire({
        a: sideAnchor(s.node, s.side),
        b: boardPoint(e.currentTarget, camera, e.clientX, e.clientY),
      });
      return;
    }
    const d = distance(s, e);
    if ("width" in d) setResize({ id: s.node.id, ...d });
    else setDrag({ ids: new Set(s.members.map((n) => n.id)), ...d });
  }
  function up(e: Event) {
    stopHold();
    const s = start.current;
    if (!s || s.id !== e.pointerId) return;
    start.current = null;
    setWire(null);
    setResize(null);
    setDrag(null);
    if (!enabled || e.type === "pointercancel" || !s.moving) return;
    if (s.side) {
      const p = boardPoint(e.currentTarget, camera, e.clientX, e.clientY);
      const hit = targetId(
        document.elementFromPoint?.(e.clientX, e.clientY) ??
          (e.target as Element),
      );
      const dest =
        nodes.find((n) => n.id === hit) ??
        [...nodes]
          .reverse()
          .find(
            (n) =>
              n.id !== s.node.id &&
              p.x >= n.x &&
              p.x <= n.x + n.width &&
              p.y >= n.y &&
              p.y <= n.y + n.height,
          );
      if (dest && dest.id !== s.node.id)
        args.edge(s.node.id, s.side, dest.id, closestSide(dest, p));
      return;
    }
    const d = distance(s, e);
    if ("width" in d) {
      args.place([
        {
          id: s.node.id,
          ...d,
          expect: { width: s.node.width, height: s.node.height },
        },
      ]);
      return;
    }
    if (!d.dx && !d.dy) return;
    if (s.clone || (isMac() ? e.altKey : e.ctrlKey))
      args.clone(
        s.members.map((n) => n.id),
        d.dx,
        d.dy,
      );
    else
      args.place(
        s.members.map((n) => ({
          id: n.id,
          x: n.x + d.dx,
          y: n.y + d.dy,
          expect: { x: n.x, y: n.y },
        })),
      );
    if (!selection.has(s.node.id)) args.select([s.node.id]);
  }
  const handles = nodes
    .filter((n) => selection.has(n.id))
    .map((n) => {
      const r = resize?.id === n.id ? resize : n;
      const offset = drag?.ids.has(n.id) ? drag : null;
      return (
        <div
          key={n.id}
          className="canvas-edit-outline"
          style={{
            left: n.x + (offset?.dx ?? 0),
            top: n.y + (offset?.dy ?? 0),
            width: r.width,
            height: r.height,
          }}
        >
          {enabled && selection.size === 1 ? (
            <>
              {sides.map((side) => (
                <button
                  type="button"
                  className="canvas-edit-grip"
                  key={side}
                  data-grip={n.id}
                  data-side={side}
                  aria-label={`${t("canvas.edit.connect")} (${t(`canvas.edit.${side}`)})`}
                />
              ))}
              <button
                type="button"
                className="canvas-edit-grip is-resize"
                data-grip={n.id}
                data-testid="canvas-edit-resize"
                aria-label={t("canvas.edit.resize")}
              />
            </>
          ) : null}
        </div>
      );
    });
  const line = wire ? (
    <svg className="canvas-edges canvas-edit-wire">
      <line
        x1={wire.a.x}
        y1={wire.a.y}
        x2={wire.b.x}
        y2={wire.b.y}
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  ) : null;
  return { down, move, up, cancel, drag, resize, moved, handles, line };
}
