import React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { CanvasDraw } from "./CanvasDraw";
import { CameraStore } from "./cameraStore";
import { canvasWrite, type CanvasBoard, type CanvasItem } from "./api";
import { readSketch, type SketchData } from "./sketch";
import { ru } from "../i18n/messages/canvasDraw";
import { hasDrawGuard, leaveDraw } from "./drawGuard";

vi.mock("./api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./api")>()),
  canvasWrite: vi.fn(),
}));
vi.mock("./sketch", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./sketch")>()),
  readSketch: vi.fn(),
}));
afterEach(() => {
  cleanup();
  Object.defineProperty(document, "fullscreenElement", {
    configurable: true,
    value: null,
  });
  vi.resetAllMocks();
  vi.restoreAllMocks();
});

function pointer(
  target: Element,
  type: string,
  x: number,
  y: number,
  pointerType = "pen",
  id = 1,
) {
  const e = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX: x,
    clientY: y,
    button: 0,
  });
  Object.defineProperties(e, {
    pointerId: { value: id },
    isPrimary: { value: id === 1 },
    pointerType: { value: pointerType },
    pressure: { value: 0.8 },
  });
  return fireEvent(target, e);
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const sketch: CanvasItem = {
  id: "old",
  type: "file",
  sketch: true,
  file: "sketch.svg",
  x: 0,
  y: 0,
  width: 60,
  height: 40,
};
const sketchData: SketchData = {
  shapes: [
    { kind: "pen", points: [{ x: 10, y: 10 }], color: "#ff3b30", width: 4 },
  ],
  over: [],
};

function drawing(editing?: CanvasItem) {
  const props = {
    sessionId: "s",
    file: "a.canvas",
    board: {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: editing ? [editing] : [],
      frames: [],
      edges: [],
    },
    camera: new CameraStore(),
    active: true,
    onEdit: vi.fn(),
    onExit: vi.fn(),
    onSaved: vi.fn(),
    onAsk: vi.fn(),
    readOnly: false,
  };
  const view = render(
    <CanvasDraw {...props} {...(editing ? { editing } : {})} />,
  );
  const layer = view.container.querySelector(".canvas-draw-layer")!;
  const capture = vi.fn();
  Object.defineProperty(layer, "setPointerCapture", { value: capture });
  return { ...view, ...props, layer, capture };
}

describe("CanvasDraw", () => {
  it("distinguishes undoing a step from exiting Draw", async () => {
    const { layer, onExit } = drawing();
    const undo = screen.getByRole("button", { name: "Undo last action" });
    expect(undo).toHaveAttribute("title", expect.stringContaining("Ctrl+Z"));
    expect(undo).toBeDisabled();
    expect(undo.querySelector("svg")).not.toBeNull();
    expect(ru["canvas.draw.cancel"]).toBe("Выйти");
    for (const x of [10, 30]) {
      pointer(layer, "pointerdown", x, 20);
      pointer(layer, "pointerup", x, 20);
    }
    fireEvent.click(undo);
    const expectFirstMark = () => {
      expect(layer.querySelectorAll("circle")).toHaveLength(1);
      expect(layer.querySelector("circle")).toHaveAttribute("cx", "10");
    };
    expectFirstMark();
    const exit = screen.getByRole("button", { name: "Exit" });
    fireEvent.click(exit);
    expect(await screen.findByRole("dialog")).toHaveAccessibleName(
      "Exit drawing mode?",
    );
    const stay = screen.getByRole("button", { name: "Stay" });
    await waitFor(() => expect(stay).toHaveFocus());
    fireEvent.click(stay);
    expect(onExit).not.toHaveBeenCalled();
    expectFirstMark();
    fireEvent.click(exit);
    fireEvent.click(
      await screen.findByRole("button", { name: "Exit without saving" }),
    );
    await waitFor(() => expect(onExit).toHaveBeenCalledOnce());
    expect(canvasWrite).not.toHaveBeenCalled();
  });
  it.each([{ ctrlKey: true }, { metaKey: true }])(
    "undoes a stroke with KeyZ on a Russian layout (%o)",
    (modifier) => {
      const { layer, onExit } = drawing();
      pointer(layer, "pointerdown", 10, 20);
      pointer(layer, "pointerup", 10, 20);
      const shortcut = { key: "я", code: "KeyZ", ...modifier };
      expect(fireEvent.keyDown(layer, shortcut)).toBe(false);
      expect(layer.querySelector("circle")).toBeNull();
      expect(onExit).not.toHaveBeenCalled();
      expect(canvasWrite).not.toHaveBeenCalled();
    },
  );
  it("leaves text undo and modified shortcuts alone", () => {
    const { layer } = drawing();
    pointer(layer, "pointerdown", 10, 20);
    pointer(layer, "pointerup", 10, 20);
    const shortcut = { key: "z", code: "KeyZ", ctrlKey: true };
    for (const extra of [
      { shiftKey: true },
      { altKey: true },
      { isComposing: true },
    ]) {
      expect(fireEvent.keyDown(layer, { ...shortcut, ...extra })).toBe(true);
    }
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    pointer(layer, "pointerdown", 20, 30);
    expect(fireEvent.keyDown(screen.getByRole("textbox"), shortcut)).toBe(true);
    expect(layer.querySelectorAll("circle")).toHaveLength(1);
  });
  it("blocks edits and saves until an existing sketch loads", async () => {
    const read = deferred<SketchData>();
    vi.mocked(readSketch).mockReturnValue(read.promise);
    const { layer } = drawing(sketch);
    pointer(layer, "pointerdown", 30, 30);
    pointer(layer, "pointerup", 30, 30);
    expect(layer.querySelector("circle")).toBeNull();
    expect(screen.getByRole("button", { name: "Done" })).toBeDisabled();
    await act(async () => read.resolve(sketchData));
    expect(layer.querySelectorAll("circle")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Done" })).toBeEnabled();
  });

  it("keeps a failed read uneditable and lets the user cancel", async () => {
    vi.mocked(readSketch).mockRejectedValue(new Error("unreadable"));
    const { layer, onExit } = drawing(sketch);
    expect(await screen.findByRole("alert")).toHaveTextContent("unreadable");
    pointer(layer, "pointerdown", 30, 30);
    pointer(layer, "pointerup", 30, 30);
    expect(screen.getByRole("button", { name: "Done" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Exit" }));
    await waitFor(() => expect(onExit).toHaveBeenCalledOnce());
  });

  it("shares a pending read across board refreshes and reads a new sketch file", async () => {
    const read = deferred<SketchData>();
    const readSvg = vi.mocked(readSketch).mockReturnValueOnce(read.promise);
    readSvg.mockResolvedValue(sketchData);
    const { rerender, board, ...view } = drawing(sketch);
    rerender(
      <CanvasDraw
        {...view}
        editing={sketch}
        board={{ ...board, items: [{ ...sketch }] }}
      />,
    );
    expect(readSvg).toHaveBeenCalledOnce();
    await act(async () => read.resolve(sketchData));
    const replacement = { ...sketch, file: "replaced.svg" };
    rerender(
      <CanvasDraw
        {...view}
        active={false}
        board={{ ...board, items: [replacement] }}
      />,
    );
    await waitFor(() =>
      expect(readSvg).toHaveBeenLastCalledWith("s", replacement),
    );
  });

  it("blocks immediate navigation after erasing from a loaded sketch", async () => {
    vi.mocked(readSketch).mockResolvedValue(sketchData);
    const { layer } = drawing(sketch);
    await waitFor(() => expect(layer.querySelector("circle")).not.toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Eraser" }));
    pointer(layer, "pointerdown", 10, 10);
    let guarded = false;
    act(() => {
      pointer(layer, "pointerup", 10, 10);
      guarded = hasDrawGuard();
    });
    expect(guarded).toBe(true);
  });

  it("locks edits and navigation during one write and keeps a failed save retryable", async () => {
    const first = deferred<Awaited<ReturnType<typeof canvasWrite>>>();
    const write = vi.mocked(canvasWrite);
    write.mockReturnValueOnce(first.promise).mockResolvedValueOnce({
      stamp: "v2",
      revision: 2,
    });
    const { layer, onExit, onSaved } = drawing();
    pointer(layer, "pointerdown", 20, 20);
    pointer(layer, "pointerup", 20, 20);
    const done = screen.getByRole("button", { name: "Done" });
    const send = screen.getByRole("button", { name: "Send" });
    // Both handlers can run before React applies the disabled state.
    act(() => {
      done.click();
      send.click();
    });
    expect(write).toHaveBeenCalledOnce();
    expect(onExit).not.toHaveBeenCalled();
    expect(await leaveDraw()).toBe(false);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    pointer(layer, "pointerdown", 50, 50);
    pointer(layer, "pointerup", 50, 50);
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(layer.querySelectorAll("circle")).toHaveLength(1);
    await act(async () => first.reject(new Error("write failed")));
    expect(screen.getByRole("alert")).toHaveTextContent("write failed");
    pointer(layer, "pointerdown", 50, 50);
    pointer(layer, "pointerup", 50, 50);
    fireEvent.click(done);
    await waitFor(() => expect(onSaved).toHaveBeenCalledOnce());
    expect(write.mock.calls[1]?.[3]).toMatchObject({
      shapes: [{ points: [{ x: 20, y: 20 }] }, { points: [{ x: 50, y: 50 }] }],
    });
    expect(onExit).toHaveBeenCalledOnce();
  });

  it("does not consume input pointer events and commits text before placing another field", () => {
    const { layer, capture } = drawing();
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    pointer(layer, "pointerdown", 20, 30);
    const input = screen.getByRole("textbox");
    fireEvent.change(input, { target: { value: "first" } });
    expect(pointer(input, "pointerdown", 25, 30)).toBe(true);
    expect(capture).toHaveBeenCalledTimes(1);
    expect(input).toHaveValue("first");
    pointer(layer, "pointerdown", 50, 60);
    expect(layer.querySelector("text")).toHaveTextContent("first");
    expect(layer.querySelector("text")).toHaveAttribute("textLength", "84");
    expect(screen.getByRole("textbox")).toHaveValue("");
    expect(screen.getByRole("textbox")).toHaveFocus();
  });

  it("places touch text only after a completed single tap, not a pinch or cancel", () => {
    const { layer } = drawing();
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    pointer(layer, "pointerdown", 20, 30, "touch");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    pointer(layer, "pointerdown", 40, 30, "touch", 2);
    pointer(layer, "pointerup", 40, 30, "touch", 2);
    pointer(layer, "pointerup", 20, 30, "touch");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    pointer(layer, "pointerdown", 20, 30, "touch");
    pointer(layer, "pointercancel", 20, 30, "touch");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    pointer(layer, "pointerdown", 20, 30, "touch");
    pointer(layer, "pointermove", 40, 30, "touch");
    pointer(layer, "pointerup", 40, 30, "touch");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    pointer(layer, "pointerdown", 20, 30, "touch");
    pointer(layer, "pointerup", 20, 30, "touch");
    expect(screen.getByRole("textbox")).toBeInTheDocument();
  });
  it("erases a whole mark crossed between pointer samples and undoes it", () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const view = render(
      <CanvasDraw
        sessionId="s"
        file="a.canvas"
        board={board}
        camera={new CameraStore()}
        active
        onEdit={vi.fn()}
        onExit={vi.fn()}
        onSaved={vi.fn()}
        onAsk={vi.fn()}
        readOnly={false}
      />,
    );
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    pointer(layer, "pointerdown", 50, 50);
    pointer(layer, "pointerup", 50, 50);
    fireEvent.click(screen.getByRole("button", { name: "Eraser" }));
    pointer(layer, "pointerdown", 0, 50);
    pointer(layer, "pointermove", 100, 50);
    pointer(layer, "pointerup", 100, 50);
    expect(layer.querySelector("circle")).toBeNull();
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(layer.querySelector("circle")).not.toBeNull();
  });
  it("claims touch strokes so Chromium does not swallow the next toolbar tap as a fling stop", () => {
    const props = {
      sessionId: "s",
      file: "a.canvas",
      camera: new CameraStore(),
      board: {
        session_id: "s",
        file: "a.canvas",
        current: true,
        revision: 1,
        stamp: "v1",
        items: [],
        frames: [],
        edges: [],
      },
      onEdit: vi.fn(),
      onExit: vi.fn(),
      onSaved: vi.fn(),
      onAsk: vi.fn(),
      readOnly: false,
    };
    const view = render(<CanvasDraw {...props} active />);
    const surface = view.container.querySelector(".canvas-draw-layer")!;
    const touch = (el: Element) =>
      fireEvent.touchStart(el, { cancelable: true });
    expect(touch(surface)).toBe(false);
    expect(touch(screen.getByRole("button", { name: "Exit" }))).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    Object.defineProperty(surface, "setPointerCapture", { value: vi.fn() });
    pointer(surface, "pointerdown", 10, 10);
    expect(touch(screen.getByRole("textbox"))).toBe(true);
    view.rerender(<CanvasDraw {...props} active={false} />);
    expect(touch(surface)).toBe(true);
  });
  it("uses two fingers to pan without adding a stroke", () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const camera = new CameraStore();
    const view = render(
      <CanvasDraw
        sessionId="s"
        file="a.canvas"
        board={board}
        camera={camera}
        active
        onEdit={vi.fn()}
        onExit={vi.fn()}
        onSaved={vi.fn()}
        onAsk={vi.fn()}
        readOnly={false}
      />,
    );
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    const touch = (type: string, id: number, x: number, y: number) => {
      const event = new MouseEvent(type, {
        bubbles: true,
        cancelable: true,
        button: 0,
        clientX: x,
        clientY: y,
      });
      Object.defineProperties(event, {
        pointerId: { value: id },
        pointerType: { value: "touch" },
        isPrimary: { value: id === 1 },
      });
      fireEvent(layer, event);
    };
    touch("pointerdown", 1, 20, 20);
    touch("pointerdown", 2, 40, 20);
    touch("pointermove", 1, 40, 40);
    touch("pointermove", 2, 60, 40);
    touch("pointerup", 1, 40, 40);
    touch("pointerup", 2, 60, 40);
    expect(camera.get().x).toBeCloseTo(20);
    expect(camera.get().y).toBeCloseTo(20);
    expect(hasDrawGuard()).toBe(false);
  });
  it("keeps dirty marks when the guard is dismissed and undo clears the guard", async () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const view = render(
      <CanvasDraw
        sessionId="s"
        file="a.canvas"
        board={board}
        camera={new CameraStore()}
        active
        onEdit={vi.fn()}
        onExit={vi.fn()}
        onSaved={vi.fn()}
        onAsk={vi.fn()}
        readOnly={false}
      />,
    );
    expect(hasDrawGuard()).toBe(false);
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    pointer(layer, "pointerdown", 20, 30);
    pointer(layer, "pointerup", 20, 30);
    expect(hasDrawGuard()).toBe(true);
    let answer!: Promise<boolean>;
    act(() => {
      answer = leaveDraw();
    });
    fireEvent.click(await screen.findByRole("button", { name: "Stay" }));
    expect(await answer).toBe(false);
    expect(hasDrawGuard()).toBe(true);
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(hasDrawGuard()).toBe(false);
  });
  it("labels the safe action as continuing, not saving", () => {
    expect(ru["canvas.draw.keep"]).toBe("Остаться");
    expect(ru["canvas.draw.discardAction"]).toBe("Выйти без сохранения");
  });
  it("opens the discard dialog inside the fullscreen pane", async () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const view = render(
      <div data-testid="pane">
        <CanvasDraw
          sessionId="s"
          file="a.canvas"
          board={board}
          camera={new CameraStore()}
          active
          onEdit={vi.fn()}
          onExit={vi.fn()}
          onSaved={vi.fn()}
          onAsk={vi.fn()}
          readOnly={false}
        />
      </div>,
    );
    const pane = screen.getByTestId("pane");
    Object.defineProperty(document, "fullscreenElement", {
      configurable: true,
      value: pane,
    });
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    pointer(layer, "pointerdown", 20, 30);
    pointer(layer, "pointerup", 20, 30);
    fireEvent.click(screen.getByRole("button", { name: "Exit" }));
    expect(pane.contains(await screen.findByRole("dialog"))).toBe(true);
    Object.defineProperty(document, "fullscreenElement", {
      configurable: true,
      value: null,
    });
  });
  it("edits text on the board without a browser prompt", () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const prompt = vi.spyOn(window, "prompt").mockImplementation(() => null);
    const view = render(
      <CanvasDraw
        sessionId="s"
        file="a.canvas"
        board={board}
        camera={new CameraStore()}
        active
        onEdit={vi.fn()}
        onExit={vi.fn()}
        onSaved={vi.fn()}
        onAsk={vi.fn()}
        readOnly={false}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Text" }));
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    pointer(layer, "pointerdown", 20, 30);
    expect(prompt).not.toHaveBeenCalled();
    const input = screen.getByRole("textbox");
    fireEvent.change(input, { target: { value: "p" } });
    expect(hasDrawGuard()).toBe(true);
    fireEvent.keyDown(input, { key: "p" });
    expect(screen.getByRole("button", { name: "Text" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(
      view.container.querySelector(".canvas-draw-layer text")?.textContent,
    ).toBe("p");
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(view.container.querySelector(".canvas-draw-layer text")).toBeNull();
    prompt.mockRestore();
  });
  it("saves pen points and pressure in board units at zoom 2", async () => {
    const board: CanvasBoard = {
      session_id: "s",
      file: "a.canvas",
      current: true,
      revision: 1,
      stamp: "v1",
      items: [],
      frames: [],
      edges: [],
    };
    const camera = new CameraStore();
    camera.move({ x: 10, y: 20, scale: 2 });
    vi.mocked(canvasWrite).mockResolvedValue({
      id: "new",
      file: "sketch.svg",
      stamp: "v2",
      revision: 2,
    });
    const onSaved = vi.fn();
    const view = render(
      <CanvasDraw
        sessionId="s"
        file="a.canvas"
        board={board}
        camera={camera}
        active
        onEdit={vi.fn()}
        onExit={vi.fn()}
        onSaved={onSaved}
        onAsk={vi.fn()}
        readOnly={false}
      />,
    );
    const layer = view.container.querySelector(".canvas-draw-layer")!;
    Object.defineProperty(layer, "setPointerCapture", { value: vi.fn() });
    pointer(layer, "pointerdown", 30, 60);
    pointer(layer, "pointermove", 50, 80);
    pointer(layer, "pointerup", 50, 80);
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(canvasWrite).toHaveBeenCalled());
    expect(vi.mocked(canvasWrite).mock.calls[0]?.[3]).toMatchObject({
      shapes: [
        {
          kind: "pen",
          points: [
            { x: 10, y: 20 },
            { x: 20, y: 30 },
          ],
          pressures: [0.8, 0.8],
        },
      ],
      over: [],
    });
    expect(onSaved).toHaveBeenCalledOnce();
  });
});
