import { StrictMode, useMemo, useState } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { makeCanvasToken, normalizeTokenEdit } from "../canvas/canvasTokens";
import { useRightDockEscape } from "../components/useRightDock";
import { Composer, type QueueMode } from "./Composer";
import {
  CanvasComposerProvider,
  useCanvasComposerHost,
  type CanvasComposerHost,
} from "./CanvasComposer";

const token = makeCanvasToken("pick-1", "button#save", "Save button");
const canvasDraft = `Fix ${token.literal} here`;
const chatDraft = "The chat draft must stay in chat";
const boardFile = new File(["board"], "board.txt");
const chatFile = new File(["chat"], "chat.txt");

beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ items: [] })),
  );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type Submit = (value: string, files: File[], mode?: QueueMode) => void;
function Board({
  close,
  send,
  recordChange,
  sessionId,
  sending,
  hasSketch,
  initialValue,
}: {
  close: () => void;
  send: Submit;
  recordChange: CanvasComposerHost["onChange"];
  sessionId: string;
  sending: boolean;
  hasSketch: boolean;
  initialValue: string;
}) {
  const [target, setTarget] = useState<HTMLDivElement | null>(null);
  const [{ value, tokens }, setDraft] = useState({
    value: hasSketch ? "" : initialValue,
    tokens: !hasSketch && initialValue.includes(token.literal) ? [token] : [],
  });
  const [files, setFiles] = useState(hasSketch ? [] : [boardFile]);
  const host = useMemo<CanvasComposerHost | null>(
    () =>
      target
        ? {
            sessionId,
            target,
            value,
            onChange: (...args) => {
              recordChange(...args);
              const [next] = args;
              setDraft((draft) => {
                const edit = normalizeTokenEdit(
                  draft.value,
                  next,
                  draft.tokens,
                );
                return { value: edit.text, tokens: edit.tokens };
              });
            },
            files,
            setFiles,
            tokens,
            onHover: () => {},
            onClose: close,
            onSend: (mode?: QueueMode) => send(value, files, mode),
            sending,
            hasSketch,
          }
        : null,
    [
      sessionId,
      target,
      value,
      tokens,
      files,
      close,
      send,
      recordChange,
      sending,
      hasSketch,
    ],
  );
  useCanvasComposerHost(host);
  return <div ref={setTarget} data-testid="board-footer" />;
}

function setup({
  generating = false,
  sending = false,
  hasSketch = false,
  multimodal = true,
  initialValue = canvasDraft,
  sessionId = "sess_a",
} = {}) {
  const chatSend = vi.fn();
  const chatQueue = vi.fn();
  const boardSend = vi.fn<Submit>();
  const boardChange = vi.fn<CanvasComposerHost["onChange"]>();
  const closeFiles = vi.fn();
  function Harness() {
    const [open, setOpen] = useState(false);
    const [value, setValue] = useState(chatDraft);
    const [files, setFiles] = useState([chatFile]);
    useRightDockEscape(true, closeFiles);
    return (
      <CanvasComposerProvider>
        <button onClick={() => setOpen(true)}>Open board</button>
        <button onClick={() => setOpen(false)}>Leave tab</button>
        {open && (
          <Board
            close={() => setOpen(false)}
            send={boardSend}
            recordChange={boardChange}
            sessionId={sessionId}
            sending={sending}
            hasSketch={hasSketch}
            initialValue={initialValue}
          />
        )}
        <Composer
          sessionId="sess_a"
          isEmpty={false}
          mode="agent"
          modes={["agent", "plan"]}
          onModeChange={() => {}}
          value={value}
          onChange={setValue}
          onSend={chatSend}
          onQueue={chatQueue}
          queueMode="steer"
          generating={generating}
          llmModelMultimodal={multimodal}
          knownSkillNames={new Set(["find-skills"])}
          attachedFiles={files}
          onAttachedFilesChange={setFiles}
        />
      </CanvasComposerProvider>
    );
  }
  render(
    <StrictMode>
      <Harness />
    </StrictMode>,
  );
  const open = () =>
    fireEvent.click(screen.getByRole("button", { name: "Open board" }));
  const field = () => document.querySelector<HTMLTextAreaElement>("#composer")!;
  const send = () => document.querySelector<HTMLButtonElement>("#btn-send")!;
  return {
    open,
    field,
    send,
    chatSend,
    chatQueue,
    boardSend,
    boardChange,
    closeFiles,
  };
}

test("moves the single real composer, sending only the board draft and leaving its files to the host", () => {
  const { open, field, send, chatSend, boardSend, boardChange } = setup();
  open();
  const board = within(screen.getByTestId("board-footer"));
  expect(board.getByRole("textbox")).toBe(field());
  expect(document.querySelectorAll("#composer")).toHaveLength(1);
  expect(board.getByText(boardFile.name)).toBeInTheDocument();
  expect(screen.queryByText(chatFile.name)).not.toBeInTheDocument();
  fireEvent.change(field(), { target: { value: "Board only" } });
  expect(boardChange.mock.calls).toEqual([["Board only"]]);
  fireEvent.click(send());
  fireEvent.keyDown(field(), { key: "Enter" });
  expect(boardSend.mock.calls).toEqual([
    ["Board only", [boardFile], undefined],
    ["Board only", [boardFile], undefined],
  ]);
  expect(chatSend).not.toHaveBeenCalled();
  expect(board.getByText(boardFile.name)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Leave tab" }));
  expect(field()).toHaveValue(chatDraft);
  expect(screen.getByText(chatFile.name)).toBeInTheDocument();
});

test.each(["Backspace", "Delete"])(
  "%s removes the entire picked element in one edit",
  (key) => {
    const { open, field, boardChange } = setup();
    open();
    const start = canvasDraft.indexOf(token.literal);
    const offset = key === "Delete" ? start : start + token.literal.length;
    field().setSelectionRange(offset, offset);
    expect(fireEvent.keyDown(field(), { key })).toBe(false);
    expect(field()).toHaveValue("Fix  here");
    expect(field().selectionStart).toBe(start);
    expect(boardChange.mock.calls).toEqual([["Fix  here", start]]);
  },
);

test("exposes a named remove control outside aria-hidden text", () => {
  const { open, field, boardChange } = setup();
  open();
  const remove = screen.getByRole("button", { name: /^remove this element/i });
  remove.focus();
  expect(document.activeElement).toBe(remove);
  fireEvent.click(remove);
  expect(field()).toHaveValue("Fix  here");
  expect(boardChange.mock.calls).toEqual([
    ["Fix  here", canvasDraft.indexOf(token.literal)],
  ]);
});

test("queues to the board in the regular and alternate queue modes", () => {
  const { open, field, send, boardSend, chatQueue } = setup({
    generating: true,
  });
  open();
  expect(send()).toHaveAttribute("data-queue", "true");
  fireEvent.keyDown(field(), { key: "Enter" });
  fireEvent.keyDown(field(), { key: "Tab" });
  expect(boardSend.mock.calls).toEqual([
    [canvasDraft, [boardFile], "steer"],
    [canvasDraft, [boardFile], "after_turn"],
  ]);
  expect(chatQueue).not.toHaveBeenCalled();
});

test("focuses the board draft at its end without scrolling; Escape closes menu, board composer, then Files", () => {
  const { open, field, closeFiles } = setup();
  field().setSelectionRange(1, 1);
  const focus = vi.spyOn(HTMLTextAreaElement.prototype, "focus");
  open();
  expect(document.activeElement).toBe(field());
  expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
  expect(field().selectionStart).toBe(canvasDraft.length);
  expect(field().selectionEnd).toBe(canvasDraft.length);
  fireEvent.click(screen.getByRole("button", { name: "Agent, Mode" }));
  expect(screen.getByRole("menu")).toBeInTheDocument();
  fireEvent.keyDown(document.activeElement!, { key: "Escape" });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(screen.getByTestId("board-footer")).toContainElement(field());
  expect(closeFiles).not.toHaveBeenCalled();
  fireEvent.keyDown(document.body, { key: "Escape" });
  expect(screen.queryByTestId("board-footer")).not.toBeInTheDocument();
  expect(closeFiles).not.toHaveBeenCalled();
  fireEvent.keyDown(document.body, { key: "Escape" });
  expect(closeFiles).toHaveBeenCalledOnce();
});

test("ignores a host from another session", () => {
  const { open, field } = setup({ sessionId: "sess_b" });
  open();
  expect(screen.getByTestId("board-footer")).not.toContainElement(field());
  expect(field()).toHaveValue(chatDraft);
});

test("does not submit again while the host is sending", () => {
  const { open, field, send, boardSend, chatQueue } = setup({
    generating: true,
    sending: true,
  });
  open();
  expect(send()).toBeDisabled();
  fireEvent.keyDown(field(), { key: "Enter" });
  fireEvent.keyDown(field(), { key: "Tab" });
  expect(boardSend).not.toHaveBeenCalled();
  expect(chatQueue).not.toHaveBeenCalled();
});

test.each([false, true])(
  "a sketch alone can submit (running turn: %s)",
  (generating) => {
    const { open, field, send, chatSend, chatQueue, boardSend } = setup({
      generating,
      hasSketch: true,
    });
    open();
    expect(field()).toHaveValue("");
    expect(send()).toBeEnabled();
    fireEvent.keyDown(field(), { key: "Enter" });
    expect(boardSend.mock.calls).toEqual([
      ["", [], generating ? "steer" : undefined],
    ]);
    expect(chatSend).not.toHaveBeenCalled();
    expect(chatQueue).not.toHaveBeenCalled();
  },
);

test.each([false, true])(
  "keeps unsupported board files without submitting them (running turn: %s)",
  (generating) => {
    const { open, field, send, boardSend, chatSend, chatQueue } = setup({
      generating,
      multimodal: false,
    });
    open();
    expect(send()).toBeDisabled();
    fireEvent.click(send());
    fireEvent.keyDown(field(), { key: "Enter" });
    fireEvent.keyDown(field(), { key: "Tab" });
    expect(boardSend).not.toHaveBeenCalled();
    expect(chatSend).not.toHaveBeenCalled();
    expect(chatQueue).not.toHaveBeenCalled();
    expect(screen.getByText(boardFile.name)).toBeInTheDocument();
  },
);

function mockEnhance() {
  const fetchMock = vi.fn(async (url: string, _init?: RequestInit) =>
    url === "/coddy/enhance-prompt"
      ? Response.json({ text: "Improved without the reference" })
      : Response.json({ items: [] }),
  );
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

test("never sends live canvas references to prompt improvement", async () => {
  const fetchMock = mockEnhance();
  const { open, field } = setup();
  open();
  const enhance = screen.getByTestId("composer-enhance-btn");
  await act(async () => {
    fireEvent.click(enhance);
  });
  fireEvent.keyDown(field(), { key: "z", ctrlKey: true });
  expect(field()).toHaveValue(canvasDraft);
  expect(screen.queryAllByTestId("canvas-pick")).toHaveLength(1);
  expect(
    fetchMock.mock.calls.filter(([url]) => url === "/coddy/enhance-prompt"),
  ).toEqual([]);
  expect(enhance).toBeDisabled();
});

test("keeps prompt improvement and undo after the last canvas reference is removed", async () => {
  const fetchMock = mockEnhance();
  const { open, field } = setup();
  open();
  fireEvent.click(
    screen.getByRole("button", { name: /^remove this element/i }),
  );
  const enhance = screen.getByTestId("composer-enhance-btn");
  expect(enhance).toBeEnabled();
  await act(async () => {
    fireEvent.click(enhance);
  });
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/enhance-prompt",
    expect.objectContaining({ body: JSON.stringify({ text: "Fix  here" }) }),
  );
  expect(field()).toHaveValue("Improved without the reference");
  fireEvent.keyDown(field(), { key: "z", ctrlKey: true });
  expect(field()).toHaveValue("Fix  here");
});

test("renders one canvas chip alongside the usual slash and mention chips", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url.startsWith("/coddy/mentions/check")
        ? Response.json({
            mentions: [
              { token: "@README.md", typed: "@README.md", kind: "file" },
            ],
          })
        : Response.json({ items: [] }),
    ),
  );
  const initialValue = `${canvasDraft} with /find-skills and @README.md please`;
  const { open, field } = setup({ initialValue });
  open();
  await waitFor(() =>
    expect(screen.getAllByTestId("composer-at-chip")).toHaveLength(1),
  );
  expect(screen.getAllByTestId("composer-skill-chip")).toHaveLength(1);
  expect(screen.getAllByTestId("canvas-pick")).toHaveLength(1);
  expect(field()).toHaveValue(initialValue);
});

test.each([false, true])(
  "blocks an unavailable board with only a sketch (running turn: %s)",
  (generating) => {
    const { open, field, send, boardSend, chatSend, chatQueue } = setup({
      generating,
      hasSketch: true,
      sending: true,
    });
    open();
    expect(field()).toHaveValue("");
    expect(send()).toBeDisabled();
    fireEvent.click(send());
    fireEvent.keyDown(field(), { key: "Enter" });
    fireEvent.keyDown(field(), { key: "Tab" });
    expect(boardSend).not.toHaveBeenCalled();
    expect(chatSend).not.toHaveBeenCalled();
    expect(chatQueue).not.toHaveBeenCalled();
  },
);
