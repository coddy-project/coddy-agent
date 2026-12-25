import { readWholeTextExact } from "../files/api";
import {
  arrowGeometry,
  type MarkupShape,
  type Pt,
} from "../markup/markupModel";
import type { CanvasItem } from "./api";

export type SketchData = { shapes: MarkupShape[]; over: string[] };
type Box = { x: number; y: number; width: number; height: number };
export const MAX_SKETCH_SIDE = 20_000;
const MAX_BOARD_COORDINATE = 10_000_000 + MAX_SKETCH_SIDE;
const MAX_PEN_POINTS = 100_000;
const MAX_LABEL_UNITS = 1_000_000;

export function translateShape(
  shape: MarkupShape,
  x: number,
  y: number,
): MarkupShape {
  const move = (p: Pt): Pt => ({ x: p.x + x, y: p.y + y });
  if (shape.kind === "pen") return { ...shape, points: shape.points.map(move) };
  if (shape.kind === "text") return { ...shape, at: move(shape.at) };
  return { ...shape, a: move(shape.a), b: move(shape.b) };
}

function point(value: unknown, limit: number): value is Pt {
  if (!value || typeof value !== "object") return false;
  const p = value as Pt;
  return (
    Number.isFinite(p.x) &&
    Number.isFinite(p.y) &&
    Math.abs(p.x) <= limit &&
    Math.abs(p.y) <= limit
  );
}

export function isSketchPosition(value: unknown): value is Pt {
  return point(value, MAX_BOARD_COORDINATE);
}

function validShape(value: unknown, limit: number): value is MarkupShape {
  if (!value || typeof value !== "object") return false;
  const s = value as MarkupShape;
  if (typeof s.color !== "string" || !/^#[0-9a-f]{6}$/i.test(s.color))
    return false;
  if (s.kind === "text")
    return (
      point(s.at, limit) &&
      Number.isFinite(s.size) &&
      s.size >= 1 &&
      s.size <= 256 &&
      typeof s.text === "string" &&
      s.text.length <= 20000
    );
  if (!Number.isFinite(s.width) || s.width < 0.1 || s.width > 256) return false;
  if (s.kind === "pen")
    return (
      Array.isArray(s.points) &&
      s.points.length > 0 &&
      s.points.length <= MAX_PEN_POINTS &&
      s.points.every((p) => point(p, limit)) &&
      (s.pressures === undefined ||
        (Array.isArray(s.pressures) &&
          s.pressures.length === s.points.length &&
          s.pressures.every((p) => Number.isFinite(p) && p >= 0 && p <= 1)))
    );
  return (
    ["rect", "ellipse", "arrow"].includes(s.kind) &&
    point(s.a, limit) &&
    point(s.b, limit)
  );
}

function validShapes(shapes: unknown, limit: number): shapes is MarkupShape[] {
  if (!Array.isArray(shapes) || !shapes.length || shapes.length > 5000)
    return false;
  let points = 0;
  let labelUnits = 0;
  for (const shape of shapes) {
    if (!validShape(shape, limit)) return false;
    if (shape.kind === "pen") points += shape.points.length;
    if (shape.kind === "text") labelUnits += shape.text.length;
    if (points > MAX_PEN_POINTS || labelUnits > MAX_LABEL_UNITS) return false;
  }
  return true;
}

/** Validate both file-derived and live sketch geometry before a raster pass. */
export function checkedSketchBounds(shapes: unknown): Box {
  if (!validShapes(shapes, MAX_BOARD_COORDINATE))
    throw new Error("Invalid sketch metadata");
  const bounds = shapeBounds(shapes);
  if (
    !bounds ||
    ![bounds.width, bounds.height].every(
      (n) => Number.isFinite(n) && n <= MAX_SKETCH_SIDE,
    )
  ) {
    throw new Error("Sketch geometry is too large");
  }
  return bounds;
}

export function parseSketch(xml: string, origin: Pt): SketchData {
  if (!isSketchPosition(origin)) throw new Error("Invalid sketch origin");
  if (xml.length > 4_000_000) throw new Error("Sketch is too large");
  const doc = new DOMParser().parseFromString(xml, "image/svg+xml");
  const root = doc.documentElement;
  if (
    root.localName !== "svg" ||
    root.getAttribute("data-coddy-sketch") !== "1" ||
    doc.querySelector("parsererror")
  )
    throw new Error("Invalid sketch");
  const shapes: unknown = JSON.parse(
    root.getAttribute("data-coddy-shapes") || "null",
  );
  const over: unknown = JSON.parse(
    root.getAttribute("data-coddy-over") || "[]",
  );
  if (
    !validShapes(shapes, MAX_SKETCH_SIDE) ||
    !Array.isArray(over) ||
    over.length > 50 ||
    !over.every((id) => typeof id === "string")
  )
    throw new Error("Invalid sketch metadata");
  const moved = shapes.map((s) => translateShape(s, origin.x, origin.y));
  checkedSketchBounds(moved);
  return { shapes: moved, over };
}

export async function readSketch(
  sessionId: string,
  item: CanvasItem,
): Promise<SketchData> {
  if (!item.file) throw new Error("Sketch file is missing");
  const snapshot = await readWholeTextExact(sessionId, item.file);
  return parseSketch(snapshot.content, item);
}

function distance(p: Pt, a: Pt, b: Pt): number {
  const dx = b.x - a.x,
    dy = b.y - a.y;
  const t = Math.max(
    0,
    Math.min(
      1,
      ((p.x - a.x) * dx + (p.y - a.y) * dy) / (dx * dx + dy * dy || 1),
    ),
  );
  return Math.hypot(p.x - a.x - t * dx, p.y - a.y - t * dy);
}

/** The label box the SVG writer reserves, in board units. */
export function sketchTextBox(s: Extract<MarkupShape, { kind: "text" }>): Box {
  let codePoints = 0;
  for (const _ of s.text) codePoints++;
  return { ...s.at, width: s.size * codePoints * 0.7, height: s.size };
}

function ellipseDistance(
  dx: number,
  dy: number,
  rx: number,
  ry: number,
): number {
  const a = Math.max(rx, ry),
    b = Math.min(rx, ry);
  const x = Math.abs(rx >= ry ? dx : dy),
    y = Math.abs(rx >= ry ? dy : dx);
  if (a === b) return Math.abs(Math.hypot(x, y) - a);
  if (a * a === 0) return Math.hypot(x, y);
  if (x === 0) return Math.abs(y - b);
  const delta = (a - b) * (a + b);
  const ax = a * x,
    by = b * y;
  if (by === 0) {
    // On the major axis the closest point can be on either side of it.
    if (x >= delta / a) return Math.abs(a - x);
    const u = ax / delta;
    return Math.hypot(a * u - x, b * Math.sqrt(1 - u * u));
  }
  // The nearest point in this quadrant is the root of a monotone equation
  // for the ellipse normal. Shift by b² to avoid cancellation near its pole.
  let low = by,
    high = Math.hypot(ax, by);
  for (let i = 0; i < 48; i++) {
    // Geometric bisection also contracts a very large ratio on thin ellipses.
    const mid =
      high > 2 * low && low > 0
        ? Math.sqrt(low) * Math.sqrt(high)
        : low + (high - low) / 2;
    if (mid === low || mid === high) break;
    if (Math.hypot(ax / (delta + mid), by / mid) > 1) low = mid;
    else high = mid;
  }
  return Math.hypot((a * ax) / (delta + high) - x, (b * by) / high - y);
}

export function hitShape(s: MarkupShape, p: Pt, tolerance = 4): boolean {
  if (s.kind === "text") {
    const box = sketchTextBox(s);
    return (
      box.width > 0 &&
      p.x >= box.x - tolerance &&
      p.y >= box.y - tolerance &&
      p.x <= box.x + box.width + tolerance &&
      p.y <= box.y + box.height + tolerance
    );
  }
  const r =
    tolerance + s.width * (s.kind === "pen" && s.pressures ? 0.825 : 0.5);
  if (s.kind === "pen")
    return s.points.some((v, i) => distance(p, v, s.points[i + 1] ?? v) <= r);
  if (s.kind === "arrow") {
    const g = arrowGeometry(s.a, s.b, s.width);
    return (
      distance(p, s.a, s.b) <= r ||
      g.head.some((v, i) => distance(p, v, g.head[(i + 1) % 3]!) <= r)
    );
  }
  const left = Math.min(s.a.x, s.b.x),
    right = Math.max(s.a.x, s.b.x),
    top = Math.min(s.a.y, s.b.y),
    bottom = Math.max(s.a.y, s.b.y);
  if (s.kind === "rect")
    return [
      [
        { x: left, y: top },
        { x: right, y: top },
      ],
      [
        { x: right, y: top },
        { x: right, y: bottom },
      ],
      [
        { x: right, y: bottom },
        { x: left, y: bottom },
      ],
      [
        { x: left, y: bottom },
        { x: left, y: top },
      ],
    ].some(([a, b]) => a && b && distance(p, a, b) <= r);
  const rx = (right - left) / 2,
    ry = (bottom - top) / 2;
  if (!rx || !ry) return distance(p, s.a, s.b) <= r;
  const dx = p.x - (left + right) / 2,
    dy = p.y - (top + bottom) / 2;
  if (Math.abs(dx) > rx + r || Math.abs(dy) > ry + r) return false;
  return ellipseDistance(dx, dy, rx, ry) <= r;
}

export function shapeBounds(shapes: readonly MarkupShape[]): Box | null {
  let left = Infinity,
    top = Infinity,
    right = -Infinity,
    bottom = -Infinity;
  for (const s of shapes) {
    if (s.kind === "text") {
      const box = sketchTextBox(s);
      left = Math.min(left, box.x);
      top = Math.min(top, box.y);
      right = Math.max(right, box.x + box.width);
      bottom = Math.max(bottom, box.y + box.height);
      continue;
    }
    const points =
      s.kind === "pen"
        ? s.points
        : s.kind === "arrow"
          ? [s.a, s.b, ...arrowGeometry(s.a, s.b, s.width).head]
          : [s.a, s.b];
    const pad = s.width * (s.kind === "pen" && s.pressures ? 0.825 : 0.5);
    for (const p of points) {
      left = Math.min(left, p.x - pad);
      top = Math.min(top, p.y - pad);
      right = Math.max(right, p.x + pad);
      bottom = Math.max(bottom, p.y + pad);
    }
  }
  return Number.isFinite(left)
    ? { x: left, y: top, width: right - left, height: bottom - top }
    : null;
}

export function coveredNodes(
  shapes: readonly MarkupShape[],
  nodes: readonly (Box & { id: string })[],
): string[] {
  const b = shapeBounds(shapes);
  if (!b) return [];
  const cx = b.x + b.width / 2,
    cy = b.y + b.height / 2;
  return nodes
    .filter(
      (n) =>
        n.x <= b.x + b.width &&
        n.x + n.width >= b.x &&
        n.y <= b.y + b.height &&
        n.y + n.height >= b.y,
    )
    .slice()
    .sort(
      (a, b) =>
        Math.hypot(a.x + a.width / 2 - cx, a.y + a.height / 2 - cy) -
        Math.hypot(b.x + b.width / 2 - cx, b.y + b.height / 2 - cy),
    )
    .slice(0, 50)
    .map((n) => n.id);
}
