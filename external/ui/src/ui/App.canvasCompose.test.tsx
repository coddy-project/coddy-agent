import React from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { ConfirmProvider } from "./components/useConfirm";
import { initLocale } from "./i18n/i18n";
import { resetSettingsConfigForTests } from "./settings/settingsConfigStore";
import { forgetOpenFiles } from "./files/FilesView";
import { clearFileEditingSessions } from "./files/fileEditing";
import { openCanvas } from "./canvas/canvasBus";

/**
 * The board shares the chat's composer: a canvas send carries the bar's queue
 * mode ahead of the chat default, and neither a first send nor a queued steer
 * with files touches the draft and the attachments of the main composer. A
 * refused send comes back through giveBack alone, never into the chat draft.
 */

type Send = (
  text: string,
  giveBack: (reason?: string) => void,
  files?: File[],
  mode?: string,
) => void;

const boardSends: { text: string; files: File[]; mode?: string }[] = [];
let lastGiveBack: ((reason?: string) => void) | null = null;
let giveBackCalls = 0;

vi.mock("./canvas/CanvasBoard", () => ({
  default: (props: { busy: boolean; onSend: Send }) => (
    <div data-testid="canvas-view" data-busy={props.busy}>
      <button
        type="button"
        data-testid="board-send-plain"
        onClick={() => {
          giveBackCalls = 0;
          const giveBack = () => {
            giveBackCalls += 1;
          };
          lastGiveBack = giveBack;
          boardSends.length = 0;
          props.onSend("canvas first send", giveBack, [
            new File(["png"], "board-1.png", { type: "image/png" }),
          ]);
        }}
      >
        send
      </button>
      <button
        type="button"
        data-testid="board-send-steer"
        onClick={() => {
          giveBackCalls = 0;
          const giveBack = () => {
            giveBackCalls += 1;
          };
          lastGiveBack = giveBack;
          props.onSend(
            "canvas steer",
            giveBack,
            [new File(["png"], "board-2.png", { type: "image/png" })],
            "steer",
          );
        }}
      >
        steer
      </button>
      <button
        type="button"
        data-testid="board-send-default"
        onClick={() => {
          giveBackCalls = 0;
          const giveBack = () => {
            giveBackCalls += 1;
          };
          lastGiveBack = giveBack;
          props.onSend("canvas queued", giveBack, []);
        }}
      >
        queued
      </button>
    </div>
  ),
}));

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    draft: string;
    attachedFiles: File[];
    onDraftChange: (text: string) => void;
    onAttachedFilesChange: (files: File[]) => void;
  }) => (
    <div data-testid="chat-screen-stub">
      <textarea
        data-testid="chat-draft"
        value={props.draft}
        onChange={(e) => props.onDraftChange(e.target.value)}
      />
      <output data-testid="chat-files">
        {props.attachedFiles.map((f) => f.name).join(",")}
      </output>
      <button
        type="button"
        data-testid="attach-chat-file"
        onClick={() =>
          props.onAttachedFilesChange([
            ...props.attachedFiles,
            new File(["chat"], "chat-1.txt", { type: "text/plain" }),
          ])
        }
      >
        attach
      </button>
    </div>
  ),
}));

const SID = "sess_canvas_compose";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function heldStream() {
  return new Response(new ReadableStream<Uint8Array>({ start: () => {} }), {
    headers: { "Content-Type": "text/event-stream" },
  });
}

let busy = false;
let queueStatus = 201;
const queuePosts: { text?: string; mode?: string }[] = [];
const responsePosts: { input?: string }[] = [];

async function baseFetch(input: RequestInfo | URL, init?: RequestInit) {
  const path = String(input);
  if (path === "/coddy/events") return heldStream();
  if (path.startsWith("/coddy/sessions?")) {
    return json({ active_count: 1, sessions: [{ id: SID, title: "A chat" }] });
  }
  if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
    return json({ session_id: SID, messages: [] });
  }
  if (path === `/coddy/sessions/${SID}/activity`) {
    return json({ sessionId: SID, turnActive: busy });
  }
  if (path === `/coddy/sessions/${SID}/queue` && init?.method === "POST") {
    queuePosts.push(JSON.parse(String(init.body)));
    if (queueStatus !== 201) {
      return json(
        { error: { code: "queue_full", message: "full" } },
        queueStatus,
      );
    }
    return json({ messages: [], version: 1 }, 201);
  }
  if (path === "/v1/responses") {
    responsePosts.push(JSON.parse(String(init?.body ?? "{}")));
    return heldStream();
  }
  if (path === "/v1/models") {
    return json({
      data: [{ id: "vision", owned_by: "fake", multimodal: true }],
    });
  }
  if (path.includes("/workspace/tree")) {
    return json({ entries: [], has_more: false, next_cursor: "" });
  }
  return json({}, 404);
}

const fetchMock = vi.fn(baseFetch);

beforeEach(() => {
  resetSettingsConfigForTests();
  forgetOpenFiles();
  clearFileEditingSessions();
  initLocale("en");
  localStorage.clear();
  Element.prototype.scrollIntoView = vi.fn();
  history.replaceState(null, "", "/");
  busy = false;
  queueStatus = 201;
  queuePosts.length = 0;
  responsePosts.length = 0;
  boardSends.length = 0;
  giveBackCalls = 0;
  lastGiveBack = null;
  fetchMock.mockClear();
  fetchMock.mockImplementation(baseFetch);
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

async function mountWithBoard() {
  history.replaceState(null, "", `/#/s/${SID}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  act(() => openCanvas("design/flow.canvas"));
  return screen.findByTestId("canvas-view");
}

function draftEl() {
  return screen.getByTestId("chat-draft") as HTMLTextAreaElement;
}

test("the bar's queue mode wins over the chat default", async () => {
  busy = true;
  const board = await mountWithBoard();
  await waitFor(() => expect(board.dataset.busy).toBe("true"));
  fireEvent.click(within(board).getByTestId("board-send-steer"));
  await waitFor(() => expect(queuePosts.length).toBe(1));
  expect(queuePosts[0]?.mode).toBe("steer");
  expect(queuePosts[0]?.text).toBe("canvas steer");
});

test("without a bar mode the chat default applies", async () => {
  busy = true;
  const board = await mountWithBoard();
  await waitFor(() => expect(board.dataset.busy).toBe("true"));
  fireEvent.click(within(board).getByTestId("board-send-default"));
  await waitFor(() => expect(queuePosts.length).toBe(1));
  expect(queuePosts[0]?.mode).toBe("after_turn");
});

test("a queued canvas send with files keeps the chat draft and its attachments", async () => {
  busy = true;
  const board = await mountWithBoard();
  fireEvent.change(draftEl(), { target: { value: "chat draft stays" } });
  fireEvent.click(screen.getByTestId("attach-chat-file"));
  await waitFor(() => expect(board.dataset.busy).toBe("true"));
  fireEvent.click(within(board).getByTestId("board-send-steer"));
  await waitFor(() => expect(queuePosts.length).toBe(1));
  expect(draftEl().value).toBe("chat draft stays");
  expect(screen.getByTestId("chat-files").textContent).toBe("chat-1.txt");
});

test("a first canvas send with files keeps the chat draft and its attachments", async () => {
  busy = false;
  const board = await mountWithBoard();
  fireEvent.change(draftEl(), { target: { value: "chat draft stays" } });
  fireEvent.click(screen.getByTestId("attach-chat-file"));
  fireEvent.click(within(board).getByTestId("board-send-plain"));
  await waitFor(() => expect(responsePosts.length).toBe(1));
  expect(responsePosts[0]?.input).toBe("canvas first send");
  expect(draftEl().value).toBe("chat draft stays");
  expect(screen.getByTestId("chat-files").textContent).toBe("chat-1.txt");
});

test("a refused canvas queue send returns through giveBack only", async () => {
  busy = true;
  queueStatus = 429;
  const board = await mountWithBoard();
  fireEvent.change(draftEl(), { target: { value: "chat draft stays" } });
  await waitFor(() => expect(board.dataset.busy).toBe("true"));
  fireEvent.click(within(board).getByTestId("board-send-default"));
  await waitFor(() => expect(giveBackCalls).toBe(1));
  // Never copied into the main draft.
  expect(draftEl().value).toBe("chat draft stays");
});
