import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { CanvasComposerProvider } from "../chat/CanvasComposer";
import { Composer } from "../chat/Composer";
import { CanvasBoard, resetCanvasDraftsForTests } from "./CanvasBoard";
import * as sketches from "./sketch";
import { BRIDGE_PROTOCOL } from "./bridgeProtocol";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  resetCanvasDraftsForTests();
});

const sessionId = "sess_1";
const file = "demo.canvas";
const chatText = "Unrelated chat draft";
const field = () => document.querySelector<HTMLTextAreaElement>("#composer")!;
const send = () => fireEvent.click(document.querySelector("#btn-send")!);
const click = (id: string) => fireEvent.click(screen.getByTestId(id));

async function openBoard(sketch = false, busy = false) {
  const onStop = vi.fn();
  const onSend = vi.fn();
  const onChatSend = vi.fn();
  const frame = {
    id: "item",
    path: "index.html",
    width: 600,
    height: 400,
    x: 0,
    y: 0,
    gen: 1,
    stamp: "s1",
    url: "/coddy/canvas/tok.sig/index.html",
    expires_at: new Date(Date.now() + 3600000).toISOString(),
  };
  const board = {
    session_id: sessionId,
    file,
    revision: 1,
    stamp: "r",
    frames: [frame],
    trust: { policy: "ask", digest: "d", trusted: true },
    items: sketch
      ? [
          {
            id: "s",
            type: "file",
            file: "sketch.svg",
            sketch: true,
            x: 0,
            y: 0,
            width: 60,
            height: 40,
          },
        ]
      : [],
    edges: [],
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json(board)),
  );
  render(
    <CanvasComposerProvider>
      <CanvasBoard
        {...{ file, sessionId, onSend }}
        onClose={vi.fn()}
        onStop={onStop}
        busy={busy}
        epoch={0}
        focusFrameId=""
        focusSeq={0}
      />
      <Composer
        sessionId={sessionId}
        isEmpty={false}
        mode="agent"
        modes={["agent"]}
        value={chatText}
        onChange={vi.fn()}
        onModeChange={vi.fn()}
        onSend={onChatSend}
      />
    </CanvasComposerProvider>,
  );
  await waitFor(() => expect(document.querySelector("iframe")).toBeTruthy());
  const source = document.querySelector("iframe")!.contentWindow;
  function post(data: Record<string, unknown>) {
    fireEvent(
      window,
      new MessageEvent("message", {
        source,
        data: { proto: BRIDGE_PROTOCOL, gen: 1, ...data },
      }),
    );
  }
  click("canvas-mode-comment");
  post({ type: "ready" });
  function pick(id: string) {
    post({
      type: "pick",
      tag: "p",
      id,
      selector: `#${id}`,
      html: `<p>${id}</p>`,
      rect: { x: 1, y: 2, width: 50, height: 12 },
    });
    fireEvent.change(screen.getByTestId("canvas-popover-note"), {
      target: { value: `Fix ${id}` },
    });
    click("canvas-popover-add");
  }
  return { pick, onSend, onChatSend, onStop };
}

test("one composer opens with inline picks and sends only the remaining element", async () => {
  const { pick, onSend, onChatSend } = await openBoard();
  pick("first");
  pick("second");
  pick("third");
  expect(screen.getByTestId("canvas-compose-count")).toHaveTextContent("3");
  expect(field()).toHaveValue(chatText);
  click("canvas-compose-open");
  expect(document.querySelectorAll("#composer")).toHaveLength(1);
  expect(screen.getByTestId("canvas-bar")).toContainElement(field());
  expect(field().value).toContain("second");
  const chips = screen.getAllByTestId("canvas-pick");
  expect(chips).toHaveLength(3);
  fireEvent.click(within(chips[1]!).getByRole("button", { hidden: true }));
  expect(field().value).not.toContain("second");
  field().setSelectionRange(field().value.length, field().value.length);
  fireEvent.keyDown(field(), { key: "Backspace" });
  expect(screen.getAllByTestId("canvas-pick")).toHaveLength(1);
  fireEvent.change(field(), {
    target: { value: field().value + " Keep blue." },
  });
  click("canvas-compose-close");
  expect(field()).toHaveValue(chatText);
  expect(screen.getByTestId("canvas-compose-count")).toHaveTextContent("1");
  click("canvas-compose-open");
  expect(field().value).toContain("Keep blue.");
  send();
  expect(onChatSend).not.toHaveBeenCalled();
  expect(onSend).toHaveBeenCalledOnce();
  const text = onSend.mock.calls[0]![0];
  expect(text).toContain("Fix first");
  expect(text).toContain("<p>first</p>");
  expect(text).toContain("Keep blue.");
  expect(text).not.toMatch(/second|third|×/);
});

test("a sketch can be sent without typing or removed before sending", async () => {
  vi.spyOn(sketches, "readSketch").mockResolvedValue({
    shapes: [
      { kind: "pen", color: "#abcdef", width: 4, points: [{ x: 0, y: 0 }] },
    ],
    over: [],
  });
  const { onSend } = await openBoard(true);
  function ask() {
    fireEvent.contextMenu(document.querySelector('[data-node-id="s"]')!);
    fireEvent.click(screen.getByText("Ask Coddy"));
  }
  ask();
  expect(screen.getByText("sketch.svg")).toBeTruthy();
  click("canvas-sketch-remove");
  expect(document.querySelector("#btn-send")).toBeDisabled();
  ask();
  expect(field()).toHaveValue("");
  send();
  await waitFor(() => expect(onSend).toHaveBeenCalledOnce());
  expect(onSend.mock.calls[0]![0]).toContain("sketch.svg");
});

test("text between two picks refers to the same elements after sending", async () => {
  const { pick, onSend } = await openBoard();
  pick("first");
  click("canvas-compose-open");
  fireEvent.change(field(), {
    target: { value: field().value + " wider than " },
  });
  pick("second");
  send();
  expect(onSend.mock.calls[0]![0]).toMatch(
    /Fix first[\s\S]*wider than[\s\S]*Fix second/,
  );
});

test("select all and delete removes both picks and the surrounding text", async () => {
  const { pick } = await openBoard();
  pick("one");
  pick("two");
  click("canvas-compose-open");
  field().select();
  const native = fireEvent.keyDown(field(), { key: "Backspace" });
  if (native) fireEvent.change(field(), { target: { value: "" } });
  expect(field()).toHaveValue("");
  expect(screen.queryByTestId("canvas-pick")).toBeNull();
  expect(document.querySelector("#btn-send")).toBeDisabled();
});

test("a labelled lock next to Chat holds the pages without covering the composer", async () => {
  await openBoard();
  const lock = screen.getByRole("button", { name: "Hold pages" });
  expect(lock).toHaveAttribute(
    "title",
    "Stop the pages of this board until you let them run again",
  );
  expect(lock.querySelector("svg")).toBeTruthy();
  expect(lock.textContent).toBe("");
  expect(screen.getByTestId("canvas-bar")).toContainElement(lock);
  click("canvas-compose-open");
  fireEvent.click(lock);
  await waitFor(() =>
    expect(
      vi
        .mocked(fetch)
        .mock.calls.some(([uri]) => String(uri).includes("/canvas/untrust")),
    ).toBe(true),
  );
});

test("a minimized message with picks still lets the user stop the turn", async () => {
  const { pick, onStop } = await openBoard(false, true);
  pick("first");
  click("canvas-stop");
  expect(onStop).toHaveBeenCalledOnce();
  expect(screen.getByTestId("canvas-compose-count")).toHaveTextContent("1");
});

test("deleting the first marker with its space leaves the next marker live", async () => {
  const { pick, onSend } = await openBoard();
  pick("first");
  pick("second");
  click("canvas-compose-open");
  const next = screen.getAllByTestId("canvas-pick")[1]!.textContent! + " ";
  fireEvent.change(field(), { target: { value: next, selectionStart: 0 } });
  expect(screen.getByTestId("canvas-pick")).toHaveTextContent("second");
  send();
  expect(onSend.mock.calls[0]![0]).toContain("Fix second");
});

test("pasting a copy of the last marker before the first keeps the live markers in place", async () => {
  const { pick, onSend } = await openBoard();
  pick("first");
  pick("second");
  click("canvas-compose-open");
  const prefix =
    screen.getAllByTestId("canvas-pick")[1]!.textContent! + " copied ";
  fireEvent.change(field(), {
    target: { value: prefix + field().value, selectionStart: prefix.length },
  });
  expect(screen.getAllByTestId("canvas-pick")[0]).toHaveTextContent("first");
  send();
  expect(onSend.mock.calls[0]![0]).toMatch(
    /copied[\s\S]*Fix first[\s\S]*Fix second/,
  );
});

test("minimizing while the sketch is prepared keeps the draft and reports the cancelled send", async () => {
  let finish!: (data: Awaited<ReturnType<typeof sketches.readSketch>>) => void;
  vi.spyOn(sketches, "readSketch")
    .mockResolvedValueOnce({
      shapes: [
        { kind: "pen", color: "#abcdef", width: 4, points: [{ x: 0, y: 0 }] },
      ],
      over: [],
    })
    .mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
  const { onSend } = await openBoard(true);
  await waitFor(() =>
    expect(document.querySelector('[data-node-id="s"]')).toBeTruthy(),
  );
  fireEvent.contextMenu(document.querySelector('[data-node-id="s"]')!);
  fireEvent.click(screen.getByText("Ask Coddy"));
  send();
  expect(document.querySelector("#btn-send")).toBeDisabled();
  click("canvas-compose-close");
  finish({
    shapes: [
      { kind: "pen", color: "#abcdef", width: 4, points: [{ x: 0, y: 0 }] },
    ],
    over: [],
  });
  expect(await screen.findByRole("alert")).toHaveTextContent("not sent");
  expect(onSend).not.toHaveBeenCalled();
  click("canvas-compose-open");
  expect(screen.getByTestId("canvas-sketch-remove")).toBeTruthy();
});

test("Chat and the lock stay to the left of the toggle in both states", async () => {
  await openBoard();
  const controls = () =>
    Array.from(
      document.querySelectorAll<HTMLElement>(".canvas-compose-tools > button"),
      (el) => el.dataset.testid,
    );
  expect(controls()).toEqual([
    "canvas-chat",
    "canvas-hold",
    "canvas-compose-open",
  ]);
  click("canvas-compose-open");
  expect(controls()).toEqual([
    "canvas-chat",
    "canvas-hold",
    "canvas-compose-close",
  ]);
});
