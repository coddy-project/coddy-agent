import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  cleanup,
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { CanvasBoard, resetCanvasDraftsForTests } from "./CanvasBoard";

const card = { type: "text", x: 0, y: 0, width: 140, height: 80 };
const board = {
  file: "test.canvas",
  stamp: "original",
  frames: [],
  metadata: { startNode: "a" },
  items: [
    { ...card, id: "a", text: "Begin" },
    { ...card, id: "b", text: "Review", x: 200 },
    {
      ...card,
      type: "group",
      id: "g",
      label: "Archive",
      x: 400,
      width: 300,
      height: 240,
      collapsed: true,
    },
    { ...card, id: "inside", text: "Previous release", x: 410, y: 100 },
    { ...card, id: "boundary", text: "At boundary", x: 400, y: 0 },
  ],
  edges: [
    { id: "ab", fromNode: "a", toNode: "b", label: "Go" },
    { id: "bi", fromNode: "b", toNode: "inside", label: "Continue" },
  ],
};
const writes: unknown[] = [];
let patchResult: (() => Response | Promise<Response>) | undefined;
let readBoard:
  | typeof board
  | (Omit<typeof board, "frames"> & { frames: object[] });
beforeEach(() => {
  resetCanvasDraftsForTests();
  writes.length = 0;
  patchResult = undefined;
  readBoard = board;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method && init.method !== "GET" && !url.includes("/open?"))
        writes.push([
          init.method,
          url.split("/canvas/")[1]?.split("?")[0],
          JSON.parse(String(init.body)),
        ]);
      if (init?.method === "PATCH" && patchResult) return patchResult();
      return Response.json(readBoard);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
async function open(focusFrameId = "", readOnly = false) {
  render(
    <CanvasBoard
      file={board.file}
      sessionId="s"
      busy={false}
      focusFrameId={focusFrameId}
      focusSeq={1}
      epoch={0}
      readOnly={readOnly}
      onClose={vi.fn()}
      onStop={vi.fn()}
      onSend={vi.fn()}
    />,
  );
  await screen.findByText("Begin");
  return screen.getByTestId("canvas-board");
}
const row = (name: string) => screen.getByRole("button", { name });
test("primary mouse down on the empty board prevents native dragging", async () => {
  const surface = await open();
  const event = new MouseEvent("pointerdown", {
    bubbles: true,
    cancelable: true,
    button: 0,
    buttons: 1,
  });
  Object.defineProperties(event, {
    pointerType: { value: "mouse" },
    pointerId: { value: 1 },
    isPrimary: { value: true },
  });
  fireEvent(surface, event);
  expect(event.defaultPrevented).toBe(true);
});
test("a folded group hides only strictly enclosed members and their edges, peek stays local", async () => {
  await open();
  expect(screen.queryByText("Previous release")).toBeNull();
  expect(screen.queryByText("Continue")).toBeNull();
  expect(screen.getByText("At boundary")).toBeTruthy();
  fireEvent.click(screen.getByText("Archive"));
  expect(screen.getByText("Previous release")).toBeTruthy();
  fireEvent.click(screen.getByText("Archive"));
  expect(screen.queryByText("Previous release")).toBeNull();
  expect(writes).toEqual([]);
});
test("search reveals a hidden member in a locked view, without saving it", async () => {
  const surface = await open("", true);
  fireEvent.keyDown(surface, { key: "а", code: "KeyF", ctrlKey: true });
  const search = screen.getByRole("searchbox");
  fireEvent.change(search, { target: { value: "PREVIOUS" } });
  fireEvent.keyDown(search, { key: "Enter" });
  expect(screen.queryByRole("searchbox")).toBeNull();
  expect(screen.getByText("Previous release")).toBeTruthy();
  expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
    left: "410px",
  });
  expect(writes).toEqual([]);
});
test("a node address targets an ordinary card and opens its folded parents", async () => {
  await open("inside");
  await waitFor(() =>
    expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
      left: "410px",
    }),
  );
  expect(writes).toEqual([]);
});
test("Shift+Arrow selects the nearest card; focus and Escape do not clear selection together", async () => {
  const surface = await open();
  fireEvent.click(screen.getByText("Begin"));
  fireEvent.keyDown(surface, { key: "ArrowRight", shiftKey: true });
  expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
    left: "200px",
  });
  fireEvent.click(screen.getByTestId("canvas-edit-menu"));
  fireEvent.click(row("Focus"));
  expect(document.querySelector(".canvas-dim")).toBeTruthy();
  fireEvent.keyDown(surface, { key: "Escape" });
  expect(document.querySelector(".canvas-dim")).toBeNull();
  expect(document.querySelector(".canvas-edit-outline")).toBeTruthy();
  expect(writes).toEqual([]);
});
test.each([false, true])(
  "plain arrows pan an unselected board in screen pixels (Comment: %s)",
  async (comment) => {
    const surface = await open();
    if (comment) fireEvent.click(screen.getByTestId("canvas-mode-comment"));
    const world = screen.getByTestId("canvas-world");
    const before = world.style.transform;
    const [x = 0, y, scale] = before.match(/-?\d+(?:\.\d+)?/g)!.map(Number);
    expect(
      fireEvent.keyDown(surface, { key: "ArrowRight", altKey: true }),
    ).toBe(true);
    expect(world.style.transform).toBe(before);
    expect(fireEvent.keyDown(surface, { key: "ArrowRight" })).toBe(false);
    await waitFor(() =>
      expect(world.style.transform).toBe(
        `translate(${x - 32}px, ${y}px) scale(${scale})`,
      ),
    );
    expect(fireEvent.keyDown(surface, { key: "ArrowLeft" })).toBe(false);
    await waitFor(() => expect(world.style.transform).toBe(before));
    expect(writes).toEqual([]);
  },
);
test("a held arrow moves a selected card one board pixel per event with one undo", async () => {
  patchResult = () => Response.json({ revision: 1, undo: "move" });
  const surface = await open();
  fireEvent.keyDown(surface, { key: "+" });
  fireEvent.click(screen.getByText("Begin"));
  for (let i = 0; i < 4; i++) {
    expect(
      fireEvent.keyDown(surface, { key: "ArrowRight", repeat: i > 0 }),
    ).toBe(false);
    expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
      left: `${i + 1}px`,
    });
  }
  expect(writes).toEqual([]);
  fireEvent.keyUp(surface, { key: "ArrowRight" });
  const undo = screen.getByTestId("canvas-edit-undo");
  await waitFor(() => expect(undo).toBeEnabled());
  await waitFor(() =>
    expect(writes).toEqual([
      [
        "PATCH",
        "nodes",
        { nodes: [{ id: "a", x: 4, y: 0, expect: { x: 0, y: 0 } }] },
      ],
    ]),
  );
  fireEvent.click(undo);
  expect(writes[1]).toEqual(["POST", "restore", { undo: "move" }]);
});
test("adjacent arrow presses preserve every step while a write is pending", async () => {
  let accept!: (response: Response) => void;
  const first = new Promise<Response>((resolve) => {
    accept = resolve;
  });
  let count = 0;
  patchResult = () =>
    ++count === 1 ? first : Response.json({ revision: count });
  const surface = await open();
  fireEvent.click(screen.getByText("Begin"));
  for (let i = 0; i < 3; i++) {
    fireEvent.keyDown(surface, { key: "ArrowRight" });
    fireEvent.keyUp(surface, { key: "ArrowRight" });
  }
  expect(writes).toHaveLength(1);
  expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
    left: "3px",
  });
  await act(async () => accept(Response.json({ revision: 1 })));
  expect(writes).toEqual(
    [0, 1, 2].map((x) => [
      "PATCH",
      "nodes",
      { nodes: [{ id: "a", x: x + 1, y: 0, expect: { x, y: 0 } }] },
    ]),
  );
});
test("a conflicting nudge clears the preview and drops dependent moves", async () => {
  let reject!: (response: Response) => void;
  const first = new Promise<Response>((resolve) => {
    reject = resolve;
  });
  patchResult = () => first;
  const surface = await open();
  fireEvent.click(screen.getByText("Begin"));
  for (let i = 0; i < 2; i++) {
    fireEvent.keyDown(surface, { key: "ArrowRight" });
    fireEvent.keyUp(surface, { key: "ArrowRight" });
  }
  expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
    left: "2px",
  });
  await act(async () => reject(new Response("conflict", { status: 409 })));
  expect(writes).toHaveLength(1);
  expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
    left: "0px",
  });
});
test("nudging a folded group uses the same membership as dragging", async () => {
  readBoard = {
    ...board,
    frames: [
      {
        id: "f",
        path: "docs/page.html",
        root: "docs",
        width: 100,
        height: 100,
        x: 570,
        y: 30,
        stamp: "one",
        gen: 0,
        url: "/coddy/canvas/f/page.html",
        expires_at: "",
      },
    ],
  };
  const surface = await open("g");
  fireEvent.keyDown(surface, { key: "ArrowUp" });
  fireEvent.keyUp(surface, { key: "ArrowUp" });
  expect(writes.filter((write) => (write as unknown[])[0] === "PATCH")).toEqual(
    [
      [
        "PATCH",
        "nodes",
        {
          nodes: [
            { id: "f", x: 570, y: 29, expect: { x: 570, y: 30 } },
            { id: "g", x: 400, y: -1, expect: { x: 400, y: 0 } },
            { id: "inside", x: 410, y: 99, expect: { x: 410, y: 100 } },
            { id: "boundary", x: 400, y: -1, expect: { x: 400, y: 0 } },
          ],
        },
      ],
    ],
  );
});
test.each([false, true])(
  "arrows navigate a locked board with one selected card (shift: %s)",
  async (shiftKey) => {
    const surface = await open("", true);
    fireEvent.click(screen.getByText("Begin"));
    fireEvent.keyDown(surface, { key: "ArrowRight", shiftKey });
    expect(document.querySelector(".canvas-edit-outline")).toHaveStyle({
      left: "200px",
    });
    expect(writes).toEqual([]);
  },
);
test("presentation uses the start slide, follows edges, reveals a folded member and walks back without writes", async () => {
  const surface = await open();
  fireEvent.click(screen.getByTestId("canvas-edit-menu"));
  fireEvent.click(row("Present"));
  const controls = screen.getByTestId("canvas-presentation");
  expect(controls).toHaveTextContent("Begin");
  fireEvent.keyDown(surface, { key: "ArrowRight" });
  expect(controls).toHaveTextContent("Review");
  fireEvent.click(surface);
  expect(controls).toHaveTextContent("Previous release");
  fireEvent.keyDown(surface, { key: "PageUp" });
  expect(controls).toHaveTextContent("Review");
  fireEvent.keyDown(surface, { key: "Escape" });
  expect(screen.queryByTestId("canvas-presentation")).toBeNull();
  expect(writes).toEqual([]);
});
test("expand patches the stored key with an expectation; flip checks the board stamp", async () => {
  await open();
  fireEvent.contextMenu(screen.getByText("Archive"));
  fireEvent.click(row("Expand group"));
  expect(writes[0]).toEqual([
    "PATCH",
    "nodes",
    { nodes: [{ id: "g", collapsed: null, expect: { collapsed: true } }] },
  ]);
  fireEvent.click(screen.getByText("Begin"));
  fireEvent.click(screen.getByText("Review"), { shiftKey: true });
  fireEvent.contextMenu(screen.getByText("Begin"));
  fireEvent.click(row("Flip horizontally"));
  expect(writes[1]).toEqual([
    "POST",
    "organize",
    { action: "horizontal", ids: ["a", "b"], stamp: "original" },
  ]);
});
test("the edge style picker submits a supported dash pattern", async () => {
  await open();
  fireEvent.contextMenu(screen.getByText("Go"));
  fireEvent.click(row("Color and line"));
  fireEvent.change(screen.getByLabelText("Line pattern"), {
    target: { value: "short-dashed" },
  });
  expect(writes[0]).toEqual([
    "PATCH",
    "edges",
    {
      edges: [
        {
          id: "ab",
          styleAttributes: { path: "short-dashed" },
          expect: { "styleAttributes.path": null },
        },
      ],
    },
  ]);
});

test("slide keys still work when Next owns keyboard focus", async () => {
  await open();
  fireEvent.click(screen.getByTestId("canvas-edit-menu"));
  fireEvent.click(row("Present"));
  fireEvent.click(row("Next"));
  fireEvent.keyDown(row("Next"), { key: "ArrowLeft" });
  expect(screen.getByTestId("canvas-presentation")).toHaveTextContent("Begin");
});
test("forks follow label order, skip travelled choices and fall back to the last edge", async () => {
  const { nextStep } = await import("./CanvasNavigation");
  const edges = ["2", "1", "10", ""].map((label) => ({
    label,
    id: label || "last",
    fromNode: "a",
    toNode: "b",
  }));
  const visited = ["a"];
  for (const travelled of [
    [],
    ["1"],
    ["1", "10"],
    ["1", "10", "2"],
    ["1", "10", "2", "last"],
  ])
    expect(nextStep(edges, { visited, travelled })?.edge.id).toBe(
      ["1", "10", "2", "last", "last"][travelled.length],
    );
  expect(nextStep(edges, { visited: ["b"], travelled: [] })).toBeUndefined();
  expect(nextStep(edges.slice(0, 1), { visited, travelled: [] })?.fork).toBe(
    false,
  );
});

test("dragging a card leaves the collapsed group's bar in place", async () => {
  await open();
  const node = screen.getByText("Begin");
  for (const type of ["pointerdown", "pointermove"])
    fireEvent(
      node,
      new MouseEvent(type, {
        bubbles: true,
        clientX: type === "pointerdown" ? 0 : 40,
      }),
    );
  expect(screen.getByTestId("canvas-group")).toHaveAttribute(
    "data-folded",
    "true",
  );
});
test("matches a note arriving after the query was entered", async () => {
  let resolveNote!: (response: Response) => void;
  const note = new Promise<Response>((resolve) => {
    resolveNote = resolve;
  });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url.includes("/workspace/text")
        ? note
        : Response.json({
            ...board,
            items: [
              ...board.items,
              { ...card, id: "note", type: "file", file: "brief.md" },
            ],
          }),
    ),
  );
  const surface = await open();
  fireEvent.keyDown(surface, { ctrlKey: true, key: "f" });
  fireEvent.change(screen.getByRole("searchbox"), {
    target: { value: "milestone" },
  });
  resolveNote(
    Response.json({
      lines: ["Release milestone"],
      next_offset: 1,
      offset: 0,
      has_more: false,
      etag: "e",
    }),
  );
  await screen.findByRole("button", { name: /milestone/ });
});
test("does not steal the browser shortcut for a wider search", async () => {
  const surface = await open();
  fireEvent.keyDown(surface, { ctrlKey: true, shiftKey: true, key: "F" });
  expect(screen.queryByRole("searchbox")).toBeNull();
});
test("refits the search result rather than the whole board after resize", async () => {
  let resize = () => {};
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(cb: () => void) {
        resize = cb;
      }
      observe() {}
      disconnect() {}
    },
  );
  const surface = await open();
  const { act } = await import("@testing-library/react");
  Object.defineProperties(surface, {
    clientWidth: { configurable: true, value: 900 },
    clientHeight: { value: 600 },
  });
  act(resize);
  const world = surface.querySelector<HTMLElement>(".canvas-world")!;
  fireEvent.keyDown(surface, { ctrlKey: true, key: "f" });
  const field = screen.getByRole("searchbox");
  fireEvent.change(field, { target: { value: "Begin" } });
  fireEvent.keyDown(field, { key: "Enter" });
  await waitFor(() => expect(world.style.transform).toContain("translate"));
  Object.defineProperty(surface, "clientWidth", { value: 920 });
  act(resize);
  await waitFor(() => expect(world.style.transform).toContain("390px"));
});
test("a committed move with failed trust cleanup shows a warning, not a retry", async () => {
  await open();
  vi.mocked(fetch).mockImplementation(async (url) =>
    String(url).includes("/encapsulate")
      ? Response.json({
          stamp: "new",
          revision: 2,
          id: "moved",
          warning: "trust_prune_failed",
        })
      : Response.json(board),
  );
  fireEvent.contextMenu(screen.getByText("Begin"));
  fireEvent.click(row("Move to new board"));
  fireEvent.click(row("Move to new board"));
  await screen.findByText(/Moved the selection/);
});

test("Back discards a fork choice even after walking a single outgoing edge", async () => {
  const edges = [
    { id: "ab", fromNode: "a", toNode: "b", label: "1" },
    { id: "ac", fromNode: "a", toNode: "inside", label: "2" },
    { id: "ba", fromNode: "b", toNode: "a" },
  ];
  vi.mocked(fetch).mockImplementation(async () =>
    Response.json({ ...board, edges }),
  );
  await open();
  fireEvent.click(screen.getByTestId("canvas-edit-menu"));
  fireEvent.click(row("Present"));
  for (const [button, current] of [
    ["Next", "Review"],
    ["Next", "Begin"],
    ["Next", "Previous release"],
    ["Back", "Begin"],
    ["Back", "Review"],
    ["Next", "Begin"],
    ["Next", "Review"],
  ] as const) {
    fireEvent.click(row(button));
    expect(
      screen
        .getByTestId("canvas-presentation")
        .querySelector("[aria-live]")
        ?.textContent?.split(" → ")[0],
    ).toBe(current);
  }
  expect(writes).toEqual([]);
});
