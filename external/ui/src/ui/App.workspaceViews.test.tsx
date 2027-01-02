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
import { t } from "./i18n/i18n";
import { resetSettingsConfigForTests } from "./settings/settingsConfigStore";
import { shellStackMaxWidthMediaQuery } from "./shellBreakpoint";
import { clearFileEditingSessions } from "./files/fileEditing";
import { forgetOpenFiles } from "./files/FilesView";
import { openCanvas } from "./canvas/canvasBus";
import { registerDrawGuard } from "./canvas/drawGuard";

vi.mock("./canvas/CanvasBoard", () => ({
  default: (props: {
    busy: boolean;
    multimodal?: boolean;
    onSend: (text: string, giveBack: () => void, files: File[]) => void;
  }) => (
    <div
      data-testid="canvas-view"
      data-busy={props.busy}
      data-multimodal={props.multimodal}
    >
      <button
        type="button"
        onClick={() =>
          props.onSend("Sketch prompt for plan and ask", () => {}, [
            new File(["png bytes"], "flow-1.png", { type: "image/png" }),
          ])
        }
      >
        Send sketch fixture
      </button>
    </div>
  ),
}));

/**
 * Background tasks open in the dock beside the chat. Edits and files open in
 * separate windows over the chat, each with an address of its own.
 */

let useRealChatScreen = false;

vi.mock("./chat/ChatScreen", async (importOriginal) => {
  const { ChatScreen } =
    await importOriginal<typeof import("./chat/ChatScreen")>();
  return {
    ChatScreen: (props: React.ComponentProps<typeof ChatScreen>) =>
      useRealChatScreen ? (
        <ChatScreen {...props} />
      ) : (
        <div data-testid="chat-screen-stub">
          <button
            type="button"
            data-testid="open-tasks"
            onClick={() => props.onOpenBackgroundTasks?.()}
          >
            Open tasks
          </button>
          <button
            type="button"
            data-testid="open-edits"
            onClick={() => props.onOpenEdits?.()}
          >
            Open edits
          </button>
          <button
            type="button"
            data-testid="open-files"
            onClick={() => props.onOpenFiles?.()}
          >
            Open files
          </button>
          <button
            type="button"
            data-testid="open-terminal"
            onClick={() => props.onOpenTerminal?.()}
          >
            Open terminal
          </button>
        </div>
      ),
  };
});

const SID = "sess_views";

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

async function baseFetch(input: RequestInfo | URL, init?: RequestInit) {
  const path = String(input);
  if (path === "/coddy/events") return heldStream();
  if (path.startsWith("/coddy/sessions?")) {
    return json({
      active_count: 1,
      sessions: [{ id: SID, title: "A chat" }],
    });
  }
  if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
    return json({ session_id: SID, messages: [] });
  }
  if (path.startsWith(`/coddy/sessions/${SID}/changes`)) {
    return json({
      session_id: SID,
      vcs: "git",
      files: [
        {
          path: "notes.txt",
          status: "modified",
          additions: 1,
          deletions: 0,
          binary: false,
          truncated: false,
        },
      ],
      totals: { files: 1, additions: 1, deletions: 0 },
    });
  }
  if (path === `/coddy/sessions/${SID}/terminal`) {
    return json({
      object: "coddy.terminal",
      shell: "/bin/bash",
      output: "",
      running: true,
    });
  }
  if (path.includes("/workspace/tree")) {
    return json({
      entries: [
        {
          name: "notes.txt",
          path_rel: "notes.txt",
          kind: "file",
          size_bytes: 10,
          mod_time: "2026-10-05T12:00:00Z",
        },
      ],
      has_more: false,
      next_cursor: "",
    });
  }
  if (path.includes("/workspace/raw") && init?.method === "HEAD") {
    return new Response(null, {
      headers: {
        ETag: '"v1"',
        "Content-Type": "text/plain; charset=utf-8",
        "Content-Length": "22",
        "Last-Modified": "Mon, 05 Oct 2026 12:00:00 GMT",
      },
    });
  }
  if (path.includes("/workspace/text") && path.includes("whole=1")) {
    return json({
      content: "first note\nsecond note",
      charset: "utf-8",
      newline: "lf",
      bom: false,
      final_newline: false,
      edit_etag: '"v1"',
      etag: '"v1"',
      line_count: 2,
      size_bytes: 22,
      mod_time: "2026-10-05T12:00:00Z",
    });
  }
  if (path.includes("/workspace/text")) {
    return json({
      path_rel: "notes.txt",
      lines: ["first note", "second note"],
      offset: 0,
      next_offset: 2,
      has_more: false,
      etag: '"v1"',
    });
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
  fetchMock.mockClear();
  fetchMock.mockImplementation(baseFetch);
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  useRealChatScreen = false;
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
  document.cookie = "coddy_files_preview=; Path=/; Max-Age=0";
});

function mountAt(hash: string) {
  history.replaceState(null, "", `/${hash}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
}

const boardHash = `#/s/${SID}/files?path=flow.canvas`;
const chatHash = `#/s/${SID}`;
const editsHash = `${chatHash}/changes`;

function useWorkspaceChat(archived = false) {
  useRealChatScreen = true;
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
      return json({
        session_id: SID,
        archived,
        cwd: "/work/project",
        messages: [{ role: "user", content: "Start the chat" }],
      });
    }
    if (path.startsWith("/coddy/workspace/context")) {
      return json({
        path: "/work/project",
        name: "project",
        is_git_repo: true,
        is_worktree: false,
      });
    }
    return baseFetch(input, init);
  });
}

test("an archived chat without a folder shortcut opens Files from the header", async () => {
  useWorkspaceChat(true);
  mountAt(chatHash);
  await screen.findByTestId("archived-session-notice");
  expect(screen.queryByTestId("workspace-bar-repo")).toBeNull();
  expect(screen.getByTestId("chat-views-tasks")).toBeVisible();
  fireEvent.click(screen.getByTestId("chat-views-files"));
  expect(await screen.findByTestId("files-view")).toBeVisible();
  expect(window.location.hash).toBe(`${chatHash}/files`);
});

test("the folder chip opens Files for the desktop chat and follows browser history", async () => {
  useWorkspaceChat();
  history.pushState(null, "", `/${chatHash}`);
  mountAt(chatHash);
  await screen.findByText("Start the chat");
  const chip = await screen.findByTestId("workspace-bar-repo");
  expect(screen.queryByTestId("chat-views-files")).toBeNull();
  expect(screen.getByTestId("chat-views-terminal")).toBeVisible();
  fireEvent.click(chip);
  expect(window.location.hash).toBe(`${chatHash}/files`);
  expect(await screen.findByTestId("files-view")).toBeInTheDocument();
  act(() => history.back());
  await waitFor(() => {
    expect(window.location.hash).toBe("");
    expect(screen.queryByTestId("files-view")).not.toBeInTheDocument();
  });
  act(() => history.forward());
  await waitFor(() => {
    expect(window.location.hash).toBe(`${chatHash}/files`);
    expect(screen.getByTestId("files-view")).toBeInTheDocument();
  });
});

async function switchWhileContextLoads(branch?: string) {
  useRealChatScreen = true;
  const other = "sess_notes";
  const cwd = "/work/notes";
  let release!: () => void;
  const pending = new Promise<void>((resolve) => (release = resolve));
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith("/coddy/sessions?")) {
      return json({
        sessions: [
          { id: SID, cwd: "/work/code" },
          { id: other, cwd },
        ],
      });
    }
    if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
      return json({
        session_id: SID,
        messages: [{ role: "user", content: "First chat" }],
      });
    }
    if (path.startsWith(`/coddy/sessions/${other}/messages`)) {
      return json({
        session_id: other,
        messages: [{ role: "user", content: "Second chat" }],
      });
    }
    if (path.startsWith("/coddy/workspace/context")) {
      if (new Headers(init?.headers).get("X-Coddy-Session-ID") === other) {
        await pending;
        return json({
          path: "/work/journal",
          name: "journal",
          is_git_repo: !!branch,
          branch,
          is_worktree: false,
        });
      }
      return json({
        path: "/work/code",
        name: "code",
        is_git_repo: true,
        branch: "main",
      });
    }
    return baseFetch(input, init);
  });
  mountAt(chatHash);
  await screen.findByTestId("workspace-bar-branch");
  await act(async () => {
    window.location.hash = `#/s/${other}`;
  });
  await screen.findByText("Second chat");
  const chip = screen.getByTestId("workspace-bar-repo");
  expect(chip).toHaveAttribute("title", cwd);
  expect(chip).toHaveTextContent("notes");
  expect(screen.queryByTestId("workspace-bar-branch")).toBeNull();
  expect(screen.queryByTestId("chat-views-files")).toBeNull();
  fireEvent.click(chip);
  expect(window.location.hash).toBe(`#/s/${other}/files`);
  await act(async () => release());
  await waitFor(() => expect(chip).toHaveAttribute("title", "/work/journal"));
  expect(chip).toHaveTextContent("journal");
  expect(screen.getByTestId("workspace-bar-repo")).toBe(chip);
  expect(screen.queryByTestId("chat-views-files")).toBeNull();
}

test("switching chats keeps the new folder available before its workspace context arrives", async () => {
  await switchWhileContextLoads();
  expect(screen.queryByTestId("workspace-bar-branch")).toBeNull();
});

test("the branch after switching belongs to the new chat", async () => {
  await switchWhileContextLoads("feature/journal");
  expect(screen.getByTestId("workspace-bar-branch")).toHaveTextContent(
    "feature/journal",
  );
});

test("Files stays available by session ID when the folder is unknown and context fails", async () => {
  useRealChatScreen = true;
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
      return json({
        session_id: SID,
        messages: [{ role: "user", content: "Check my files" }],
      });
    }
    if (path.startsWith("/coddy/workspace/context")) return json({}, 503);
    return baseFetch(input, init);
  });
  mountAt(chatHash);
  const chip = await screen.findByTestId("workspace-bar-repo");
  expect(chip).toHaveAccessibleName(t("files.showTree"));
  expect(screen.queryByTestId("chat-views-files")).toBeNull();
  fireEvent.click(chip);
  expect(await screen.findByTestId("files-view")).toBeVisible();
  expect(window.location.hash).toBe(`${chatHash}/files`);
});

test("a new chat offers the folder picker before its workspace context arrives", async () => {
  useRealChatScreen = true;
  let release!: () => void;
  const pending = new Promise<void>((resolve) => (release = resolve));
  fetchMock.mockImplementation(async (input, init) => {
    if (String(input).startsWith("/coddy/workspace/context")) {
      await pending;
      return json({
        path: "/work/code",
        name: "code",
        is_git_repo: true,
        branch: "main",
      });
    }
    return baseFetch(input, init);
  });
  mountAt("");
  const chip = screen.getByTestId("composer-workspace-chip");
  fireEvent.click(chip);
  expect(screen.getByTestId("workspace-open-folder")).toBeVisible();
  expect(screen.queryByTestId("composer-branch-chip")).toBeNull();
  await act(async () => release());
  expect(await screen.findByTestId("composer-branch-chip")).toHaveTextContent(
    "main",
  );
  expect(screen.getByTestId("composer-workspace-chip")).toBe(chip);
  expect(screen.getByTestId("workspace-open-folder")).toBeVisible();
});

test("cancelled Draw navigation restores the node address", async () => {
  const nodeHash = `${boardHash}&node=card-1`;
  mountAt(nodeHash);
  await screen.findByTestId("canvas-view");
  const unregister = registerDrawGuard(
    async () => false,
    () => true,
  );
  try {
    history.replaceState(null, "", chatHash);
    fireEvent(window, new Event("hashchange"));
    await waitFor(() => expect(window.location.hash).toBe(nodeHash));
  } finally {
    unregister();
  }
});

test.each([
  ["header", chatHash],
  ["backdrop", chatHash],
  ["hotkey", chatHash],
  ["edits", editsHash],
  ["back", chatHash],
  ["different file hash", `${chatHash}/files?path=notes.txt`],
  ["other session hash", "#/s/sess_other/files?path=other.canvas"],
])("dirty Draw protects App navigation through %s", async (action, next) => {
  mountAt(boardHash);
  const board = await screen.findByTestId("canvas-view");
  let dirty = true;
  let settle!: (discard: boolean) => void;
  const ask = vi.fn(
    () =>
      new Promise<boolean>((resolve) => {
        settle = (discard) => {
          if (discard) dirty = false;
          resolve(discard);
        };
      }),
  );
  const unregister = registerDrawGuard(ask, () => dirty);
  const go = () => {
    switch (action) {
      case "header":
        fireEvent.click(screen.getByTestId("open-files"));
        break;
      case "backdrop":
        fireEvent.click(document.querySelector(".backdrop.is-open")!);
        break;
      case "hotkey":
        fireEvent.keyDown(document, {
          code: "KeyF",
          ctrlKey: true,
          shiftKey: true,
        });
        break;
      case "edits":
        fireEvent.click(screen.getByTestId("open-edits"));
        break;
      default:
        history.replaceState(null, "", next);
        fireEvent(window, new Event("hashchange"));
    }
  };
  try {
    go();
    expect(ask).toHaveBeenCalledTimes(1);
    go();
    expect(ask).toHaveBeenCalledTimes(1);
    expect(board).toBeInTheDocument();
    await act(async () => settle(false));
    expect(board).toBeInTheDocument();
    expect(window.location.hash).toBe(boardHash);

    go();
    expect(ask).toHaveBeenCalledTimes(2);
    await act(async () => settle(true));
    await waitFor(() => expect(board).not.toBeInTheDocument());
    expect(window.location.hash).toBe(next);
    expect(ask).toHaveBeenCalledTimes(2);
  } finally {
    unregister();
  }
});

test.each([
  { mode: "plan", busy: false },
  { mode: "ask", busy: false },
  { mode: "ask", busy: true },
])(
  "Files sends the sketch PNG in $mode (queued: $busy)",
  async ({ mode, busy }) => {
    const submissions: { path: string; body: unknown }[] = [];
    fetchMock.mockImplementation(async (input, init) => {
      const path = String(input);
      if (path === "/v1/models") {
        return json({
          data: [{ id: "vision", owned_by: "fake", multimodal: true }],
        });
      }
      if (path.startsWith(`/coddy/sessions/${SID}/messages`)) {
        return json({
          session_id: SID,
          selectedModelId: "vision",
          settings: {
            sessionId: SID,
            version: 1,
            mode,
            model: "vision",
            permissionMode: "ask",
            configuredPermissionMode: "ask",
          },
          messages: [],
        });
      }
      if (path === `/coddy/sessions/${SID}/activity`) {
        return json({ sessionId: SID, turnActive: busy });
      }
      if (
        path === "/v1/responses" ||
        (path.endsWith("/queue") && init?.method === "POST")
      ) {
        submissions.push({ path, body: JSON.parse(String(init?.body)) });
        return path.endsWith("/queue")
          ? json({ messages: [], version: 1 })
          : heldStream();
      }
      return baseFetch(input, init);
    });
    mountAt(`#/s/${SID}`);
    await screen.findByTestId("chat-screen-stub");
    act(() => openCanvas("design/flow.canvas"));
    const board = await screen.findByTestId("canvas-view");
    await waitFor(() => {
      expect(board.dataset.busy).toBe(String(busy));
      expect(board.dataset.multimodal).toBe("true");
    });
    fireEvent.click(
      within(board).getByRole("button", { name: "Send sketch fixture" }),
    );
    await waitFor(() =>
      expect(submissions).toEqual([
        {
          path: busy ? `/coddy/sessions/${SID}/queue` : "/v1/responses",
          body: expect.objectContaining({
            [busy ? "text" : "input"]: "Sketch prompt for plan and ask",
            ...(!busy && { model: mode }),
            inline_files: [
              {
                name: "flow-1.png",
                data_url: "data:image/png;base64,cG5nIGJ5dGVz",
              },
            ],
          }),
        },
      ]),
    );
  },
);

const pressEscape = (
  target: Element = document.activeElement ?? document.body,
) => fireEvent.keyDown(target, { key: "Escape" });

test("a normal file address after closing a canvas open respects the saved JSON preference", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  mountAt(`#/s/${SID}`);
  await screen.findByTestId("chat-screen-stub");
  act(() => openCanvas("design/flow.canvas"));
  await screen.findByTestId("canvas-view");
  fireEvent.click(screen.getByTestId("files-close"));
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  await act(async () => {
    window.location.hash = `#/s/${SID}/files?path=design%2Fflow.canvas`;
  });
  await screen.findByTestId("files-view");
  await waitFor(() => expect(screen.queryByTestId("canvas-view")).toBeNull());
  expect(document.cookie).toContain("!canvas");
});

test("the edits open in their window, and the address names them", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-edits"));
  const win = await screen.findByTestId("edits-view");
  expect(within(win).getByText(t("changes.viewer.title"))).toBeTruthy();
  // No dock face for the edits: the window is their only view.
  expect(screen.queryByTestId("changes-panel")).toBeNull();
  expect(screen.queryByTestId("bgtasks-panel")).toBeNull();
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}/changes`));
});

test("an edits address opens the window, and Escape closes it", async () => {
  mountAt(`#/s/${SID}/changes`);
  await screen.findByTestId("edits-view");
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("edits-view")).toBeNull());
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
});

// The edits window sits over the chat like the Files window: the shell's
// backdrop covers the chat under it, and a click there puts it away.
test("a click on the backdrop beside the edits window puts it away", async () => {
  mountAt(`#/s/${SID}/changes`);
  await screen.findByTestId("edits-view");
  const backdrop = document.querySelector(".backdrop") as HTMLElement;
  expect(backdrop).toHaveClass("is-open");
  fireEvent.click(backdrop);
  await waitFor(() => expect(screen.queryByTestId("edits-view")).toBeNull());
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
});

test("the background tasks open in the dock with no tab strip", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-tasks"));
  const panel = await screen.findByTestId("bgtasks-panel");
  expect(within(panel).getByText(t("tasks.panelTitle"))).toBeTruthy();
  expect(document.querySelector('[role="tablist"]')).toBeNull();
});

test("the terminal opens in a window of its own and closes by its own control", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-terminal"));
  const terminal = await screen.findByTestId("terminal-panel");
  expect(terminal.getAttribute("role")).toBe("dialog");
  // A window over the chat, not a row of the composer block under it.
  expect(terminal.closest('[data-testid="chat-screen-stub"]')).toBeNull();
  expect(screen.getByTestId("chat-screen-stub")).toBeTruthy();
  expect(within(terminal).getByRole("textbox")).toBeTruthy();
  fireEvent.click(within(terminal).getByLabelText(t("terminal.close")));
  await waitFor(() =>
    expect(screen.queryByTestId("terminal-panel")).toBeNull(),
  );
});

test("the terminal stays open while the files and the tasks come and go", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-terminal"));
  await screen.findByTestId("terminal-panel");
  fireEvent.click(await screen.findByTestId("open-tasks"));
  await screen.findByTestId("bgtasks-panel");
  expect(screen.getByTestId("terminal-panel")).toBeTruthy();
  fireEvent.click(screen.getByTestId("open-files"));
  await screen.findByTestId("files-view");
  expect(screen.getByTestId("terminal-panel")).toBeTruthy();
  // Escape belongs to the layers of the chat; the window outlives them.
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  expect(screen.getByTestId("terminal-panel")).toBeTruthy();
});

test("the files open in a window over the chat, not in the dock, and Escape closes it", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-files"));
  const win = await screen.findByTestId("files-view");
  expect(win.getAttribute("role")).toBe("dialog");
  expect(screen.queryByTestId("changes-panel")).toBeNull();
  expect(screen.queryByTestId("bgtasks-panel")).toBeNull();
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}/files`));
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
});

test("a files address opens the window on its file", async () => {
  mountAt(`#/s/${SID}/files?path=notes.txt&line=2`);
  const win = await screen.findByTestId("files-view");
  expect(
    await within(win).findByRole("textbox", { name: t("files.edit.editor") }),
  ).toHaveValue("first note\nsecond note");
  expect(within(win).getByRole("tab", { selected: true }).textContent).toBe(
    "notes.txt",
  );
});

test("over the background tasks the files window is the first thing Escape takes away", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-tasks"));
  await screen.findByTestId("bgtasks-panel");
  fireEvent.click(screen.getByTestId("open-files"));
  await screen.findByTestId("files-view");
  expect(screen.getByTestId("bgtasks-panel")).toBeTruthy();
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  expect(screen.getByTestId("bgtasks-panel")).toBeTruthy();
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("bgtasks-panel")).toBeNull());
});

test("Ctrl+Shift+F opens the files window, and closes it", async () => {
  mountAt(`#/s/${SID}`);
  await screen.findByTestId("chat-screen-stub");
  // Matched on the key's place, so the Russian layout opens it too.
  await act(async () => {
    fireEvent.keyDown(document.body, {
      key: "А",
      code: "KeyF",
      ctrlKey: true,
      shiftKey: true,
    });
  });
  await screen.findByTestId("files-view");
  await act(async () => {
    fireEvent.keyDown(document.body, {
      key: "F",
      code: "KeyF",
      ctrlKey: true,
      shiftKey: true,
    });
  });
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
});

test("a click beside the files window closes it and gives the address back to the chat", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-files"));
  await screen.findByTestId("files-view");
  fireEvent.click(document.querySelector(".backdrop.is-open")!);
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
});

// The stacked shell shows the dock over the chat; the files window opens over
// the dock and leaves it there.
test("on the stacked shell the files window opens over the background tasks and leaves them open", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === shellStackMaxWidthMediaQuery,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-tasks"));
  await screen.findByTestId("bgtasks-panel");
  fireEvent.click(screen.getByTestId("open-files"));
  await screen.findByTestId("files-view");
  await act(async () => new Promise((r) => setTimeout(r, 30)));
  expect(screen.getByTestId("bgtasks-panel")).toBeTruthy();
  pressEscape();
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
  expect(screen.getByTestId("bgtasks-panel")).toBeTruthy();
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}/tasks`));
});

test("the files window opened over the edits window takes its place", async () => {
  mountAt(`#/s/${SID}`);
  fireEvent.click(await screen.findByTestId("open-edits"));
  await screen.findByTestId("edits-view");
  fireEvent.click(screen.getByTestId("open-files"));
  await screen.findByTestId("files-view");
  expect(screen.queryByTestId("edits-view")).toBeNull();
});

test("an edits address over the files window puts the files away", async () => {
  mountAt(`#/s/${SID}/files?path=notes.txt`);
  await screen.findByTestId("files-view");
  await act(async () => {
    window.location.hash = `#/s/${SID}/changes`;
  });
  await screen.findByTestId("edits-view");
  await waitFor(() => expect(screen.queryByTestId("files-view")).toBeNull());
});

// An address that names a file opens the window before the chat's workspace
// context answers. The folder becoming known must not build the window again:
// the second window read the open file a second time, after the first had
// shown it.
test("the chat's folder arriving after a files address does not open the window again", async () => {
  let answerContext: (() => void) | null = null;
  const contextAnswered = new Promise<void>((resolve) => {
    answerContext = resolve;
  });
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith("/coddy/workspace/context")) {
      await contextAnswered;
      return json({
        path: "/work/project",
        name: "project",
        is_git_repo: false,
        is_worktree: false,
      });
    }
    return baseFetch(input, init);
  });
  mountAt(`#/s/${SID}/files?path=notes.txt&line=2`);
  const win = await screen.findByTestId("files-view");
  expect(
    await within(win).findByRole("textbox", { name: t("files.edit.editor") }),
  ).toHaveValue("first note\nsecond note");
  const textReads = () =>
    fetchMock.mock.calls.filter(([input]) =>
      String(input).includes("/workspace/text"),
    ).length;
  expect(textReads()).toBe(2);
  await act(async () => {
    answerContext!();
    await contextAnswered;
    await new Promise((r) => setTimeout(r, 30));
  });
  expect(screen.getByTestId("files-view")).toBe(win);
  expect(textReads()).toBe(2);
});

test("an open canvas tab keeps its board on a tab switch but a direct address opens JSON", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  mountAt(`#/s/${SID}`);
  await screen.findByTestId("chat-screen-stub");
  act(() => openCanvas("design/flow.canvas"));
  await screen.findByTestId("canvas-view");
  const address = window.location.hash;
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByRole("tab", { name: "notes.txt", selected: true });
  fireEvent.click(screen.getByRole("tab", { name: "flow.canvas" }));
  await screen.findByTestId("canvas-view");
  fireEvent.click(screen.getByRole("tab", { name: "notes.txt" }));
  await screen.findByRole("tab", { name: "notes.txt", selected: true });
  await act(async () => {
    window.location.hash = address;
  });
  await screen.findByRole("tab", { name: "flow.canvas", selected: true });
  expect(screen.queryByTestId("canvas-view")).toBeNull();
  expect(document.cookie).toContain("!canvas");
});
