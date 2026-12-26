import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { CanvasBoard, resetCanvasDraftsForTests } from "./CanvasBoard";
import {
  canvasField,
  canvasSend,
  openCanvasComposer,
  renderCanvasWithComposer,
  typeInCanvasComposer,
} from "./canvasComposerHarness";
import type { CanvasBoard as Board, CanvasItem } from "./api";
import * as sketches from "./sketch";

const card: CanvasItem = {
  id: "a",
  type: "text",
  x: 0,
  y: 0,
  width: 260,
  height: 140,
  text: "**One**",
};
const file = "data/a.canvas";
let board: Board;
let conflict = false;
const writes: {
  route: string;
  method: string;
  body: Record<string, unknown>;
}[] = [];
const props = {
  sessionId: "s",
  file,
  epoch: 0,
  focusFrameId: "",
  focusSeq: 0,
  busy: false,
  onSend: vi.fn(),
  onStop: vi.fn(),
  onClose: vi.fn(),
};
const surface = () => screen.getByTestId("canvas-board");
const node = (id = "a") => document.querySelector(`[data-node-id="${id}"]`)!;
const editor = () => screen.getByTestId("canvas-edit-source");
async function mount() {
  const view = render(<CanvasBoard {...props} />);
  await screen.findByText("One");
  return view;
}
function change() {
  fireEvent.doubleClick(node());
  fireEvent.change(editor(), { target: { value: "my draft" } });
}
function drag(el: Element, x: number, y: number, keys: MouseEventInit = {}) {
  for (const type of ["pointerdown", "pointermove", "pointerup"])
    fireEvent(
      el,
      new MouseEvent(type, {
        bubbles: true,
        clientX: type === "pointerdown" ? 0 : x,
        clientY: type === "pointerdown" ? 0 : y,
        ...keys,
      }),
    );
}
async function undo() {
  await waitFor(() =>
    expect(
      screen.getByTestId("canvas-edit-undo").hasAttribute("disabled"),
    ).toBe(false),
  );
  fireEvent.keyDown(surface(), { key: "z", ctrlKey: true });
  expect(writes.at(-1)).toEqual({
    method: "POST",
    route: "restore",
    body: { undo: "token" },
  });
}
beforeEach(() => {
  resetCanvasDraftsForTests();
  conflict = false;
  writes.length = 0;
  board = {
    session_id: "s",
    file,
    current: true,
    revision: 1,
    stamp: "one",
    frames: [],
    items: [
      { ...card },
      { ...card, id: "b", x: 500, type: "file", file: "two.md", text: "" },
    ],
    edges: [{ id: "ab", fromNode: "a", toNode: "b", label: "opens" }],
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const route =
        /\/canvas\/(nodes|edges|restore|links|delete|sketches)\?file=data%2Fa.canvas/.exec(
          url,
        )?.[1];
      if (route) {
        writes.push({
          route,
          method: init!.method!,
          body: JSON.parse(String(init?.body)),
        });
        return conflict
          ? Response.json({ error: { message: "conflict" } }, { status: 409 })
          : Response.json({
              stamp: "two",
              revision: 2,
              undo: "token",
              id: "c",
            });
      }
      if (url.includes("/workspace/text"))
        return Response.json({ lines: ["two"], has_more: false });
      return Response.json(board);
    }),
  );
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
test("double click creates a default card and opens its Markdown source", async () => {
  await mount();
  fireEvent.doubleClick(surface(), { clientX: 60, clientY: 120 });
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "POST",
    body: { type: "text", x: 60, y: 120 },
  });
  await screen.findByTestId("canvas-edit-source");
  fireEvent.keyDown(editor(), { key: "Escape" });
  await undo();
});
test("Escape cancels, blur saves once with the whole original source", async () => {
  await mount();
  change();
  fireEvent.keyDown(editor(), { key: "Escape" });
  expect(writes).toEqual([]);
  change();
  fireEvent.blur(editor());
  expect(writes).toEqual([
    {
      route: "nodes",
      method: "PATCH",
      body: {
        nodes: [{ id: "a", text: "my draft", expect: { text: card.text } }],
      },
    },
  ]);
  await undo();
});
test("unmount saves, a refused save persists as a conflict until Keep mine", async () => {
  const v = await mount();
  change();
  conflict = true;
  v.unmount();
  await act(async () => {});
  expect(writes).toHaveLength(1);
  conflict = false;
  await mount();
  await screen.findByText("Copy");
  expect((editor() as HTMLTextAreaElement).value).toBe("my draft");
  fireEvent.blur(editor());
  expect(writes).toHaveLength(1);
  fireEvent.click(screen.getByText("Keep mine"));
  expect(writes).toHaveLength(2);
});
test("poll does not overwrite a draft; Keep mine recreates a deleted card", async () => {
  const v = await mount();
  change();
  board.items.shift();
  board.stamp = "other";
  v.rerender(<CanvasBoard {...props} epoch={1} />);
  await screen.findByText("Copy");
  expect((editor() as HTMLTextAreaElement).value).toBe("my draft");
  fireEvent.click(screen.getByText("Keep mine"));
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "POST",
    body: { type: "text", text: "my draft" },
  });
});
test("truncated card and label stay out of the editor", async () => {
  Object.assign(board.items[0]!, { truncated: true });
  Object.assign(board.edges[0]!, { truncated: true });
  await mount();
  fireEvent.doubleClick(node());
  fireEvent.doubleClick(screen.getByText("opens"));
  expect(screen.queryByTestId("canvas-edit-source")).toBeNull();
  fireEvent.contextMenu(node());
  expect(screen.getByText("Open in Files")).toBeTruthy();
});
test("edit an edge label", async () => {
  await mount();
  fireEvent.doubleClick(screen.getByText("opens"));
  fireEvent.change(editor(), { target: { value: "1" } });
  fireEvent.blur(editor());
  expect(writes[0]).toMatchObject({
    route: "edges",
    method: "PATCH",
    body: { edges: [{ id: "ab", label: "1", expect: { label: "opens" } }] },
  });
  await undo();
});
test("delete a selection in one write", async () => {
  await mount();
  fireEvent.click(node());
  fireEvent.click(node("b"), { shiftKey: true });
  fireEvent.keyDown(surface(), { key: "Delete" });
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({
    route: "delete",
    body: {
      nodes: [
        { id: "a", edges: ["ab"] },
        { id: "b", edges: ["ab"] },
      ],
    },
  });
  await undo();
});
test.each(["MacIntel", "Linux"])(
  "%s clone and no-snap modifiers",
  async (platform) => {
    vi.spyOn(navigator, "platform", "get").mockReturnValue(platform);
    await mount();
    const mac = platform === "MacIntel";
    drag(node(), 37, 22, { altKey: mac, ctrlKey: !mac });
    expect(writes[0]).toMatchObject({
      route: "nodes",
      method: "POST",
      body: { clone: ["a"], dx: 40, dy: 20 },
    });
    await undo();
    await act(async () => {});
    drag(node(), 37, 22, { altKey: !mac, ctrlKey: mac });
    expect(writes.at(-1)).toMatchObject({
      method: "PATCH",
      body: { nodes: [{ id: "a", x: 37, y: 22 }] },
    });
  },
);
test("expand on the left", async () => {
  await mount();
  fireEvent.contextMenu(node());
  fireEvent.click(screen.getByText("Add connected card"));
  fireEvent.click(screen.getByText("Left"));
  expect(writes[0]).toMatchObject({
    method: "POST",
    body: { type: "text", edge: { from: "a", fromSide: "left" } },
  });
  expect(Number(writes[0]!.body.x)).toBeLessThan(-260);
});
test("resize floor and undo", async () => {
  await mount();
  fireEvent.click(node());
  drag(screen.getByTestId("canvas-edit-resize"), -500, -500);
  expect(writes[0]).toMatchObject({
    body: {
      nodes: [
        { id: "a", width: 60, height: 40, expect: { width: 260, height: 140 } },
      ],
    },
  });
  await undo();
});
test.each([
  ["Pull outgoing links", "out"],
  ["Pull backlinks", "in"],
])("%s", async (name, dir) => {
  await mount();
  fireEvent.contextMenu(node("b"));
  fireEvent.click(screen.getByText(name!));
  expect(writes[0]).toMatchObject({ route: "links", body: { node: "b", dir } });
  await undo();
});
test("read only blocks keyboard, pointer, Draw and restore", async () => {
  Object.assign(board, { readOnly: true, agentUndo: "token" });
  await mount();
  fireEvent.doubleClick(surface());
  fireEvent.doubleClick(node());
  fireEvent.click(node());
  drag(node(), 100, 100);
  fireEvent.keyDown(surface(), { key: "Delete" });
  fireEvent.keyDown(surface(), { key: "z", ctrlKey: true });
  expect(screen.queryByTestId("canvas-mode-draw")).toBeNull();
  expect(writes).toEqual([]);
});
test("agent undo from the last read", async () => {
  Object.assign(board, { agentUndo: "token" });
  await mount();
  await undo();
});
test("F requests fullscreen on the pane without replacing the board", async () => {
  Object.defineProperty(document, "fullscreenEnabled", {
    configurable: true,
    value: true,
  });
  try {
    await mount();
    const pane = screen.getByTestId("canvas-view");
    pane.requestFullscreen = vi.fn(async () => {});
    fireEvent.keyDown(surface(), { key: "f" });
    expect(pane.requestFullscreen).toHaveBeenCalledOnce();
  } finally {
    Reflect.deleteProperty(document, "fullscreenEnabled");
  }
});
function addPage() {
  board.frames.push({
    id: "f",
    path: "docs/one.html",
    root: "docs",
    width: 800,
    height: 600,
    x: 1000,
    y: 0,
    stamp: "one",
    gen: 0,
    url: "/coddy/canvas/f/one.html",
    expires_at: "",
  });
  board.edges.push({ id: "af", fromNode: "a", toNode: "f" });
}
test("a mixed deletion omits the frame edge, deletes the frame separately, then restores only the receipt", async () => {
  addPage();
  await mount();
  fireEvent.click(node());
  fireEvent.click(screen.getByTestId("canvas-frame-bar"), { shiftKey: true });
  fireEvent.keyDown(surface(), { key: "Delete" });
  await waitFor(() =>
    expect(
      vi
        .mocked(fetch)
        .mock.calls.some(
          ([url, init]) =>
            String(url).includes("/frames/f?file=") &&
            init?.method === "DELETE",
        ),
    ).toBe(true),
  );
  expect(writes).toMatchObject([
    {
      route: "delete",
      body: { nodes: [{ id: "a", edges: ["ab"] }], frames: ["f"] },
    },
  ]);
  await undo();
});
test("resize a frame no smaller than 320 by 320", async () => {
  addPage();
  await mount();
  fireEvent.click(screen.getByTestId("canvas-frame-bar"));
  drag(screen.getByTestId("canvas-edit-resize"), -900, -900);
  expect(writes[0]).toMatchObject({
    body: { nodes: [{ id: "f", width: 320, height: 320 }] },
  });
  await undo();
});
test("drag a side grip to the left of another node", async () => {
  await mount();
  fireEvent.click(node());
  drag(document.querySelector('[data-side="right"]')!, 501, 70);
  expect(writes[0]).toMatchObject({
    route: "edges",
    method: "POST",
    body: { fromNode: "a", fromSide: "right", toNode: "b", toSide: "left" },
  });
  await undo();
});
test("typing on an empty card survives a poll omitting its empty text", async () => {
  const v = await mount();
  fireEvent.doubleClick(surface());
  await screen.findByTestId("canvas-edit-source");
  fireEvent.change(editor(), { target: { value: "new" } });
  board.items.push({
    id: "c",
    type: "text",
    x: 0,
    y: 0,
    width: 260,
    height: 140,
  });
  board.revision = 2;
  v.rerender(<CanvasBoard {...props} epoch={1} />);
  await waitFor(() => expect(node("c")).not.toBeNull());
  expect(screen.queryByText("Keep mine")).toBeNull();
  fireEvent.blur(editor());
  expect(writes.at(-1)).toMatchObject({
    body: { nodes: [{ id: "c", text: "new", expect: { text: "" } }] },
  });
});
test("a long press opens a touch menu and its read-only view blocks edits", async () => {
  await mount();
  vi.useFakeTimers();
  const e = new MouseEvent("pointerdown", {
    clientX: 368,
    clientY: 512,
    bubbles: true,
  });
  Object.defineProperty(e, "pointerType", { value: "touch" });
  fireEvent(surface(), e);
  act(() => vi.advanceTimersByTime(600));
  fireEvent.pointerUp(surface());
  fireEvent.click(screen.getByText("New card"), { detail: 1 });
  expect(writes).toEqual([]);
  fireEvent.click(screen.getByText("Read-only view"));
  fireEvent.doubleClick(node());
  drag(node(), 30, 30);
  expect(writes).toEqual([]);
  expect(screen.queryByTestId("canvas-mode-draw")).toBeNull();
  fireEvent.click(screen.getByTestId("canvas-edit-menu"));
  fireEvent.click(screen.getByText("Enable editing"));
  expect(screen.getByTestId("canvas-mode-draw")).toBeTruthy();
});
test("re-edit an existing blank card when GET omits its required text", async () => {
  board.items.push({
    id: "c",
    type: "text",
    x: 0,
    y: 0,
    width: 260,
    height: 140,
  });
  await mount();
  fireEvent.doubleClick(node("c"));
  fireEvent.change(editor(), { target: { value: "content" } });
  fireEvent.blur(editor());
  expect(writes[0]).toMatchObject({
    body: { nodes: [{ id: "c", text: "content", expect: { text: "" } }] },
  });
});
test.each([null, ""])(
  "expect the original optional label (%s), distinct from required empty text",
  async (label) => {
    const edge = board.edges[0]!;
    if (label === null) delete edge.label;
    else edge.label = label;
    await mount();
    fireEvent.doubleClick(document.querySelector(".canvas-edge-hit")!);
    fireEvent.change(editor(), { target: { value: "new" } });
    fireEvent.blur(editor());
    expect(writes[0]).toMatchObject({
      body: { edges: [{ id: "ab", label: "new", expect: { label } }] },
    });
  },
);
test("a 409 on blur keeps the typed source across close and retries against the latest value", async () => {
  const v = await mount();
  change();
  conflict = true;
  board.items[0]!.text = "server";
  board.stamp = "two";
  fireEvent.blur(editor());
  await screen.findByText("Keep mine");
  await screen.findByText("server");
  v.unmount();
  expect(writes).toHaveLength(1);
  conflict = false;
  render(<CanvasBoard {...props} />);
  await screen.findByText("server");
  expect((editor() as HTMLTextAreaElement).value).toBe("my draft");
  fireEvent.click(screen.getByText("Keep mine"));
  expect(writes.at(-1)).toMatchObject({
    body: {
      nodes: [{ id: "a", text: "my draft", expect: { text: "server" } }],
    },
  });
  await undo();
});
test("truncated card opens the file source instead of entering the editor", async () => {
  board.items[0]!.truncated = true;
  const onOpenSource = vi.fn();
  render(<CanvasBoard {...props} onOpenSource={onOpenSource} />);
  await screen.findByText("One");
  fireEvent.contextMenu(node());
  fireEvent.click(screen.getByText("Open in Files"));
  expect(onOpenSource).toHaveBeenCalledOnce();
  expect(writes).toHaveLength(0);
});
test.each(["docs/page.html", "docs/page.md"])(
  "add %s to the board using the right route",
  async (path) => {
    await mount();
    fireEvent.contextMenu(surface(), { clientX: 60, clientY: 100 });
    fireEvent.click(screen.getByText("Add file"));
    fireEvent.change(screen.getByLabelText("Add file"), {
      target: { value: path },
    });
    fireEvent.click(screen.getByText("Add"));
    if (path.endsWith(".html")) {
      expect(
        vi
          .mocked(fetch)
          .mock.calls.some(
            ([url, init]) =>
              String(url).includes("/canvas/frames?file=") &&
              init?.method === "POST" &&
              JSON.parse(String(init.body)).path === path,
          ),
      ).toBe(true);
      expect(writes).toHaveLength(0);
    } else {
      expect(writes[0]).toMatchObject({
        route: "nodes",
        method: "POST",
        body: { type: "file", file: path, x: 60, y: 100 },
      });
      await undo();
    }
  },
);
test("Add link rejects a script URL before sending", async () => {
  await mount();
  fireEvent.contextMenu(surface());
  fireEvent.click(screen.getByText("Add link"));
  const input = screen.getByLabelText("Add link");
  fireEvent.change(input, { target: { value: "javascript:alert(1)" } });
  fireEvent.click(screen.getByText("Add"));
  expect(writes).toHaveLength(0);
  fireEvent.change(input, { target: { value: "https://example.test/" } });
  fireEvent.click(screen.getByText("Add"));
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "POST",
    body: { type: "link", url: "https://example.test/" },
  });
  await undo();
});
test("clear group label with null", async () => {
  board.items.push({
    id: "group",
    type: "group",
    x: 0,
    y: 0,
    width: 400,
    height: 300,
    label: "Group",
  });
  await mount();
  fireEvent.doubleClick(node("group"));
  fireEvent.change(editor(), { target: { value: "" } });
  fireEvent.blur(editor());
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "PATCH",
    body: { nodes: [{ id: "group", label: null, expect: { label: "Group" } }] },
  });
  await undo();
});

test("the Files dialog does not block double-click editing or the board menu", async () => {
  render(
    <div role="dialog">
      <CanvasBoard {...props} />
    </div>,
  );
  await screen.findByText("One");
  fireEvent.contextMenu(node());
  expect(screen.queryByText("Add connected card")).not.toBeNull();
  fireEvent.keyDown(surface(), { key: "Escape" });
  fireEvent.doubleClick(surface(), { clientX: 60, clientY: 100 });
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "POST",
    body: { type: "text", x: 60, y: 100 },
  });
  await screen.findByTestId("canvas-edit-source");
});
test("a card dragged in the Files dialog persists a snapped position", async () => {
  render(
    <div role="dialog">
      <CanvasBoard {...props} />
    </div>,
  );
  await screen.findByText("One");
  drag(screen.getByText("One"), 41, 0);
  expect(writes[0]).toMatchObject({
    route: "nodes",
    method: "PATCH",
    body: { nodes: [{ id: "a", x: 40, y: 0 }] },
  });
});
test("wheel changes the camera without mutating layers on an ordinary board", async () => {
  await mount();
  const board = surface();
  const world = screen.getByTestId("canvas-world");
  const before = world.style.transform;
  const mutations: MutationRecord[] = [];
  const observer = new MutationObserver((records) =>
    mutations.push(
      ...records.filter(
        ({ target }) =>
          target !== world &&
          target !== board &&
          !(target as Element).closest(".zoom-controls"),
      ),
    ),
  );
  observer.observe(board, { subtree: true, attributes: true, childList: true });
  fireEvent.wheel(board, { deltaY: -100, clientX: 45, clientY: 34 });
  await waitFor(() => expect(world.style.transform).not.toBe(before));
  observer.disconnect();
  expect(mutations.map((m) => m.attributeName)).toEqual([]);
});
function contact(
  el: Element,
  type: string,
  x: number,
  id = 1,
  kind = "touch",
  buttons = 1,
) {
  const e = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX: x,
    clientY: 20,
    buttons,
  });
  Object.defineProperties(e, {
    pointerId: { value: id },
    pointerType: { value: kind },
  });
  fireEvent(el, e);
}
test("Delete from a menu and Backspace from a frame button never remove the selection", async () => {
  addPage();
  await mount();
  fireEvent.click(node());
  fireEvent.contextMenu(node("b"));
  fireEvent.keyDown(screen.getByText("Pull backlinks"), { key: "Delete" });
  fireEvent.keyDown(surface(), { key: "Escape" });
  fireEvent.keyDown(screen.getByTestId("canvas-frame-reload"), {
    key: "Backspace",
  });
  expect(writes).toEqual([]);
});
test("an open source editor disables the menu and prior undo", async () => {
  board.agentUndo = "old";
  await mount();
  change();
  expect(screen.getByTestId("canvas-edit-menu")).toBeDisabled();
  expect(screen.getByTestId("canvas-edit-undo")).toBeDisabled();
  fireEvent.keyDown(editor(), { key: "Escape" });
  expect(screen.getByTestId("canvas-edit-menu")).toBeEnabled();
  expect(screen.getByTestId("canvas-edit-undo")).toBeEnabled();
});
test("pinching across two cards cancels the first drag and moves only the camera", async () => {
  await mount();
  contact(node(), "pointerdown", 10);
  contact(node(), "pointermove", 30);
  contact(node("b"), "pointerdown", 110, 2);
  contact(node("b"), "pointermove", 190, 2);
  contact(node("b"), "pointerup", 190, 2);
  contact(node(), "pointerup", 30);
  expect(writes).toEqual([]);
  await waitFor(() =>
    expect(screen.getByTestId("canvas-world").style.transform).toContain(
      "scale(2)",
    ),
  );
});
test("a short diagonal drag cancels the pending hold menu", async () => {
  await mount();
  vi.useFakeTimers();
  contact(node(), "pointerdown", 10);
  const e = new MouseEvent("pointermove", {
    bubbles: true,
    clientX: 12,
    clientY: 22,
    buttons: 1,
  });
  Object.defineProperties(e, {
    pointerType: { value: "touch" },
    pointerId: { value: 1 },
  });
  fireEvent(node(), e);
  act(() => vi.advanceTimersByTime(600));
  expect(screen.queryByText("Add connected card")).toBeNull();
});
test.each(["blur", "lostpointercapture", "hover", "outside"])(
  "a stale drag after %s cannot submit a move",
  async (reason) => {
    await mount();
    contact(node(), "pointerdown", 10, 1, "mouse");
    if (reason !== "outside") contact(surface(), "pointermove", 45, 1, "mouse");
    if (reason === "blur") fireEvent(window, new Event("blur"));
    else if (reason === "hover")
      contact(surface(), "pointermove", 65, 1, "mouse", 0);
    else if (reason === "outside")
      contact(document.body, "pointerup", 90, 1, "mouse", 0);
    else contact(surface(), "lostpointercapture", 45, 1, "mouse");
    contact(surface(), "pointermove", 80, 1, "mouse");
    contact(surface(), "pointerup", 80, 1, "mouse", 0);
    expect(writes).toEqual([]);
  },
);
test("a poll during drag does not change the original expected position", async () => {
  const v = await mount();
  contact(node(), "pointerdown", 10);
  board.items[0]!.x = 80;
  board.stamp = "two";
  v.rerender(<CanvasBoard {...props} epoch={1} />);
  await waitFor(() => expect((node() as HTMLElement).style.left).toBe("80px"));
  contact(node(), "pointermove", 50);
  contact(node(), "pointerup", 50);
  expect(writes[0]?.body).toMatchObject({
    nodes: [{ id: "a", x: 40, y: 0, expect: { x: 0, y: 0 } }],
  });
});
test("undo waits for all pending writes, then uses server revision rather than arrival order", async () => {
  board.agentUndo = "old";
  await mount();
  const orig = vi.mocked(fetch).getMockImplementation()!;
  const replies: ((r: Response) => void)[] = [];
  vi.mocked(fetch).mockImplementation((url, init) =>
    String(url).includes("/canvas/nodes?")
      ? new Promise<Response>((resolve) => replies.push(resolve))
      : orig(url, init),
  );
  drag(node(), 40, 0);
  drag(node("b"), 60, 0);
  expect(replies).toHaveLength(2);
  const undoButton = screen.getByTestId("canvas-edit-undo");
  expect(undoButton).toBeDisabled();
  await act(async () =>
    replies[1]!(Response.json({ undo: "newer", revision: 3, stamp: "three" })),
  );
  expect(undoButton).toBeDisabled();
  fireEvent.keyDown(surface(), { key: "z", ctrlKey: true });
  expect(writes).toEqual([]);
  await act(async () =>
    replies[0]!(Response.json({ undo: "older", revision: 2, stamp: "two" })),
  );
  expect(undoButton).toBeEnabled();
  fireEvent.click(undoButton);
  expect(writes[0]?.body).toEqual({ undo: "newer" });
  await waitFor(() => expect(undoButton).toBeEnabled());
  fireEvent.click(undoButton);
  expect(writes[1]?.body).toEqual({ undo: "older" });
});
test("a restored sketch chip cannot send its text alone before the board loads", async () => {
  vi.spyOn(sketches, "readSketch").mockResolvedValue({
    shapes: [
      { kind: "pen", color: "#abcdef", width: 4, points: [{ x: 0, y: 0 }] },
    ],
    over: [],
  });
  board.items.push({
    id: "s",
    type: "file",
    file: "sketch.svg",
    sketch: true,
    x: 0,
    y: 0,
    width: 60,
    height: 40,
  });
  const onSend = vi.fn();
  // The mounted composer asks the command catalog: it gets a real answer,
  // not the catch-all board.
  const orig = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((url, init) =>
    String(url).includes("/coddy/commands")
      ? Promise.resolve(Response.json({ items: [] }))
      : orig(url, init),
  );
  const v = renderCanvasWithComposer({ ...props, onSend });
  await waitFor(() => expect(node("s")).not.toBeNull());
  fireEvent.contextMenu(node("s"));
  // Ask Coddy opens the composer itself, with the sketch chip.
  fireEvent.click(screen.getByText("Ask Coddy"));
  await waitFor(() =>
    expect(screen.getByTestId("canvas-bar")).toContainElement(canvasField()),
  );
  typeInCanvasComposer("tidy");
  v.unmount();
  vi.mocked(fetch).mockImplementation(() => new Promise<Response>(() => {}));
  renderCanvasWithComposer({ ...props, onSend });
  // The board reads forever; the draft's composer is opened again by hand.
  await openCanvasComposer();
  fireEvent.click(canvasSend());
  expect(onSend).not.toHaveBeenCalled();
  expect(screen.getByTestId("canvas-sketch-remove")).toBeTruthy();
  expect(canvasField()).toHaveValue("tidy");
});
test("lost implicit capture on a card retires the press before the drag starts", async () => {
  await mount();
  contact(node(), "pointerdown", 10);
  contact(node(), "lostpointercapture", 10);
  contact(surface(), "pointermove", 60);
  contact(surface(), "pointerup", 60);
  expect(writes).toEqual([]);
});
test("a touch released off the blank board must not leave the hold timer armed", async () => {
  await mount();
  vi.useFakeTimers();
  contact(surface(), "pointerdown", 10);
  contact(document.body, "pointerup", 10);
  act(() => vi.advanceTimersByTime(600));
  expect(screen.queryByText("New card")).toBeNull();
});
