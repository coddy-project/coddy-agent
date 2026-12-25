import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { URL, pathToFileURL } from "node:url";
import { describe, expect, it } from "vitest";
import {
  hitShape,
  parseSketch,
  translateShape,
  coveredNodes,
  shapeBounds,
} from "./sketch";

describe("canvas sketch geometry", () => {
  it("reads the Go writer golden without importing outline paths", () => {
    const moduleURL = new URL(import.meta.url);
    const localModule =
      moduleURL.protocol === "file:"
        ? moduleURL
        : pathToFileURL(resolve(process.cwd(), `.${moduleURL.pathname}`));
    const svg = readFileSync(
      new URL(
        "../../../../../internal/canvas/testdata/sketch-golden.svg",
        localModule,
      ),
      "utf8",
    );
    const doc = new DOMParser().parseFromString(svg, "image/svg+xml");
    expect(
      doc.querySelectorAll('[data-coddy-outline="1"]').length,
    ).toBeGreaterThan(0);
    expect(doc.querySelector("script")).toBeNull();
    expect(parseSketch(svg, { x: 0, y: 0 }).shapes[0]).toMatchObject({
      points: [
        { x: 2, y: 2 },
        { x: 12, y: 22 },
      ],
      pressures: [0.2, 0.8],
    });
    const data = parseSketch(svg, { x: 98, y: 198 });
    expect(data.over).toEqual(["covered"]);
    expect(data.shapes.map((shape) => shape.kind)).toEqual([
      "pen",
      "ellipse",
      "rect",
      "arrow",
      "text",
    ]);
    expect(data.shapes[0]).toEqual({
      kind: "pen",
      color: "#ffffff",
      width: 2,
      points: [
        { x: 100, y: 200 },
        { x: 110, y: 220 },
      ],
      pressures: [0.2, 0.8],
    });
    expect(data.shapes[1]).toMatchObject({
      a: { x: 101, y: 202 },
      b: { x: 103, y: 204 },
    });
    expect(data.shapes[4]).toMatchObject({
      at: { x: 101, y: 202 },
      text: '<&"</text><script>',
    });
  });
  it("reads local sketch metadata in board coordinates and rejects unmarked SVG", () => {
    const xml = `<svg xmlns="http://www.w3.org/2000/svg" data-coddy-sketch="1" data-coddy-over='["a"]' data-coddy-shapes='[{"kind":"pen","color":"#ffffff","width":2,"points":[{"x":1,"y":2},{"x":4,"y":5}],"pressures":[0.2,0.8]}]'><path data-coddy-outline="1"/></svg>`;
    const data = parseSketch(xml, { x: 10, y: 20 });
    expect(data.over).toEqual(["a"]);
    expect(data.shapes[0]).toMatchObject({
      points: [
        { x: 11, y: 22 },
        { x: 14, y: 25 },
      ],
      pressures: [0.2, 0.8],
    });
    expect(() => parseSketch("<svg/>", { x: 0, y: 0 })).toThrow();
  });
  it("hits strokes rather than a shape's whole box", () => {
    const rect = {
      kind: "rect",
      color: "#000000",
      width: 2,
      a: { x: 0, y: 0 },
      b: { x: 100, y: 100 },
    } as const;
    expect(hitShape(rect, { x: 50, y: 0 }, 3)).toBe(true);
    expect(hitShape(rect, { x: 50, y: 50 }, 3)).toBe(false);
    expect(translateShape(rect, 5, -2)).toMatchObject({
      a: { x: 5, y: -2 },
      b: { x: 105, y: 98 },
    });
  });
  it("uses board-space distance to the rim of very eccentric ellipses", () => {
    const ellipse = {
      kind: "ellipse",
      color: "#000000",
      width: 2,
      a: { x: -500, y: -10 },
      b: { x: 500, y: 10 },
    } as const;
    expect(hitShape(ellipse, { x: 700, y: 0 })).toBe(false);
    expect(hitShape(ellipse, { x: 300, y: 0 })).toBe(false);
    expect(hitShape(ellipse, { x: 504, y: 0 })).toBe(true);
    expect(hitShape(ellipse, { x: 300, y: 11 })).toBe(true);
    expect(
      hitShape(
        { ...ellipse, a: { x: -10, y: -500 }, b: { x: 10, y: 500 } },
        { x: 0, y: 700 },
      ),
    ).toBe(false);
  });
  it("uses the writer's Unicode code-point count for label bounds and hits", () => {
    const label = {
      kind: "text",
      at: { x: 5, y: 6 },
      size: 20,
      color: "#000000",
      text: "😀W",
    } as const;
    expect(shapeBounds([label])).toEqual({ x: 5, y: 6, width: 28, height: 20 });
    expect(hitShape(label, { x: 32, y: 15 }, 0)).toBe(true);
    expect(hitShape(label, { x: 35, y: 15 }, 0)).toBe(false);
  });
  it("rejects forged origins, path spans and coerced colors", () => {
    const svg = (color: string, x: number) =>
      `<svg xmlns="http://www.w3.org/2000/svg" data-coddy-sketch="1" data-coddy-shapes='[{"kind":"pen","color":${color},"width":2,"points":[{"x":2,"y":2},{"x":${x},"y":2}]}]'/>`;
    expect(() =>
      parseSketch(svg('"#ffffff"', 40), { x: Infinity, y: 0 }),
    ).toThrow();
    expect(() =>
      parseSketch(svg('"#ffffff"', 9_000_000), { x: 0, y: 0 }),
    ).toThrow();
    expect(() => parseSketch(svg('["#ffffff"]', 40), { x: 0, y: 0 })).toThrow();
  });
  it("finds intersecting board nodes in distance order", () => {
    const shapes = [
      {
        kind: "arrow",
        color: "#000000",
        width: 2,
        a: { x: 0, y: 0 },
        b: { x: 100, y: 100 },
      },
    ] as const;
    expect(
      coveredNodes(
        [...shapes],
        [
          { id: "far", x: 90, y: 90, width: 5, height: 5 },
          { id: "near", x: 45, y: 45, width: 10, height: 10 },
          { id: "out", x: 200, y: 200, width: 10, height: 10 },
        ],
      ),
    ).toEqual(["near", "far"]);
  });
});
