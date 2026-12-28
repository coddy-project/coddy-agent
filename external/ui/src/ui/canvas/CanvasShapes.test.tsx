import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { CanvasEdges, CanvasNode } from "./CanvasNodes";
import type { CanvasItem } from "./api";

const files = vi.hoisted(() => ({
  acquire: vi.fn(() => ({
    promise: Promise.resolve("blob:canvas-picture"),
    release: vi.fn(),
  })),
  read: vi.fn(() => Promise.resolve("The loaded note")),
}));
vi.mock("../files/objectUrl", () => ({
  acquireObjectUrl: files.acquire,
  RASTER_IMAGE_TYPE: /image/,
}));
vi.mock("../files/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../files/api")>()),
  readWholeText: files.read,
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const item: CanvasItem = {
  id: "card",
  type: "text",
  text: "A card",
  x: 0,
  y: 0,
  width: 180,
  height: 100,
};
const props = { sessionId: "s", dx: 0, dy: 0, version: "v", dragging: false };

test("draws the eight shapes, ignores unknown shapes and bounds database ink", () => {
  const { rerender } = render(<CanvasNode {...props} item={item} />);
  for (const shape of [
    "rectangle",
    "pill",
    "diamond",
    "parallelogram",
    "circle",
    "predefined-process",
    "document",
    "database",
  ]) {
    rerender(
      <CanvasNode {...props} item={{ ...item, styleAttributes: { shape } }} />,
    );
    expect(screen.getByTestId("canvas-node").dataset.shape).toBe(shape);
    expect(screen.getByText("A card")).toBeTruthy();
  }
  const database = screen.getByTestId("canvas-node").querySelector("svg");
  expect(database?.getAttribute("viewBox")).toBe("0 0 180 100");
  expect(database?.querySelector("path")?.getAttribute("d")).toMatch(/^M 1 /);
  rerender(
    <CanvasNode
      {...props}
      item={{ ...item, styleAttributes: { shape: "hexagon" } }}
    />,
  );
  expect(screen.getByTestId("canvas-node").dataset.shape).toBe("rectangle");
});

test("suppresses invisible group decoration and uses an in-box label when folded", () => {
  const group: CanvasItem = { ...item, type: "group", label: "Topic" };
  const { rerender } = render(
    <CanvasNode
      {...props}
      item={{ ...group, styleAttributes: { border: "invisible" } }}
    />,
  );
  expect(screen.queryByText("Topic")).toBeNull();
  rerender(<CanvasNode {...props} item={{ ...group, height: 36 }} folded />);
  expect(screen.getByText("Topic").closest("[data-folded='true']")).toBe(
    screen.getByTestId("canvas-group"),
  );
});

test("applies a supported text alignment without passing arbitrary styles through", () => {
  const draw = (textAlign: string) => (
    <CanvasNode {...props} item={{ ...item, styleAttributes: { textAlign } }} />
  );
  const { rerender } = render(draw("center"));
  expect(screen.getByTestId("canvas-node").dataset.textAlign).toBe("center");
  rerender(draw("url(https://example.invalid)"));
  expect(screen.getByTestId("canvas-node").dataset.textAlign).toBeUndefined();
});

test("leases only workspace picture backgrounds and does not load them while folded", async () => {
  const group = {
    ...item,
    type: "group",
    label: "Topic",
    backgroundStyle: "repeat",
  } as const;
  const draw = (background: string, folded = false) => (
    <CanvasNode {...props} item={{ ...group, background }} folded={folded} />
  );
  const { rerender } = render(draw("https://example.invalid/a.png"));
  for (const path of [
    ".hidden/a.png",
    "folder/.hidden/a.png",
    "../a.png",
    "C:/a.png",
    "/a.png",
    "a.html",
  ])
    rerender(draw(path));
  rerender(draw("assets/tile.png", true));
  expect(files.acquire).not.toHaveBeenCalled();
  rerender(draw("assets/tile.png"));
  await waitFor(() =>
    expect(
      screen
        .getByTestId("canvas-group")
        .querySelector("[data-background-style='repeat']"),
    ).toBeTruthy(),
  );
  expect(files.acquire.mock.calls).toHaveLength(1);
  const lease = files.acquire.mock.results[0]!.value;
  rerender(draw("assets/tile.png", true));
  expect(lease.release).toHaveBeenCalledOnce();
});

test("reports loaded Markdown to search and clears it on unmount", async () => {
  const onNote = vi.fn();
  const { unmount } = render(
    <CanvasNode
      {...props}
      item={{ ...item, type: "file", file: "notes/topic.md" }}
      onNote={onNote}
    />,
  );
  await waitFor(() =>
    expect(onNote).toHaveBeenCalledWith("card", "The loaded note"),
  );
  unmount();
  expect(onNote).toHaveBeenLastCalledWith("card", "");
});

test("draws diamond arrowheads on a long-dashed path and preserves its full hit path", () => {
  render(
    <CanvasEdges
      edges={[
        {
          id: "e",
          fromNode: "a",
          toNode: "b",
          styleAttributes: { path: "long-dashed", arrow: "diamond" },
        },
      ]}
      rects={
        new Map([
          ["a", item],
          ["b", { ...item, x: 300 }],
        ])
      }
      selection={new Set()}
    />,
  );
  const edge = screen
    .getByTestId("canvas-edges")
    .querySelector("[data-line='long-dashed']")!;
  expect(
    edge
      .querySelector(".canvas-edge-arrow")
      ?.getAttribute("points")
      ?.split(" "),
  ).toHaveLength(4);
  expect(edge.querySelector(".canvas-edge-hit")?.getAttribute("d")).toBe(
    edge.querySelector(".canvas-edge")?.getAttribute("d"),
  );
});

test.each([
  ["dashed", "dashed"],
  ["unknown", "solid"],
])(
  "preserves legacy lines and rejects unsupported styles: %s",
  (path, line) => {
    render(
      <CanvasEdges
        edges={[
          {
            id: "e",
            fromNode: "a",
            toNode: "b",
            styleAttributes: { path, arrow: "square" },
          },
        ]}
        rects={
          new Map([
            ["a", item],
            ["b", { ...item, x: 300 }],
          ])
        }
        selection={new Set()}
      />,
    );
    const edge = screen
      .getByTestId("canvas-edges")
      .querySelector("[data-edge-id='e']");
    expect(edge?.getAttribute("data-line")).toBe(line);
    expect(
      edge
        ?.querySelector(".canvas-edge-arrow")
        ?.getAttribute("points")
        ?.split(" "),
    ).toHaveLength(3);
  },
);

test("focus dims the path and label of edges outside the node selection", () => {
  render(
    <CanvasEdges
      focus
      edges={[
        { id: "inside", fromNode: "a", toNode: "b", label: "Inside" },
        { id: "outside", fromNode: "b", toNode: "c", label: "Outside" },
      ]}
      rects={
        new Map([
          ["a", item],
          ["b", { ...item, x: 300 }],
          ["c", { ...item, x: 600 }],
        ])
      }
      selection={new Set(["a", "b", "outside"])}
    />,
  );
  const svg = screen.getByTestId("canvas-edges");
  expect(
    Array.from(svg.querySelectorAll(".canvas-dim"), (edge) =>
      edge.getAttribute("data-edge-id"),
    ),
  ).toEqual(["outside"]);
  expect(screen.getByText("Outside").classList.contains("canvas-dim")).toBe(
    true,
  );
  expect(screen.getByText("Inside").classList.contains("canvas-dim")).toBe(
    false,
  );
});
