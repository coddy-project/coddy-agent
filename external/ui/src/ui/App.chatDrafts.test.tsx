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
import { writeLastWorkspaceDir } from "./chat/workspaceCookies";
import { readClientDraftSessions } from "./sessions/draftSessions";

vi.mock("./nav/NavRail", () => ({
  NavRail: ({
    onOpenHistory,
    onNewChat,
  }: {
    onOpenHistory: () => void;
    onNewChat: () => void;
  }) => (
    <>
      <button onClick={onNewChat}>New chat</button>
      <button onClick={onOpenHistory}>History</button>
    </>
  ),
}));

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    sessionId: string;
    chatWorkspacePath: string;
    draft: string;
    onSend: (text: string, files?: File[]) => void;
    onDraftChange: (text: string) => void;
    attachedFiles: File[];
    onAttachedFilesChange: (files: File[]) => void;
  }) => (
    <>
      <output data-testid="owner">
        {props.sessionId || props.chatWorkspacePath}
      </output>
      <button
        onClick={() => {
          props.onAttachedFilesChange([]);
          props.onSend(props.draft, props.attachedFiles);
        }}
      >
        Send
      </button>
      <textarea
        data-testid="text"
        value={props.draft}
        onChange={(e) => props.onDraftChange(e.target.value)}
      />
      <input
        data-testid="file"
        type="file"
        onChange={(e) =>
          props.onAttachedFilesChange(Array.from(e.target.files ?? []))
        }
      />
      <output data-testid="files">
        {props.attachedFiles.map((f) => f.name).join(",")}
      </output>
    </>
  ),
}));

const home = { path: "/home/user", name: "user" };
const rows = [
  { id: "sess_a", title: "First", cwd: "/a/repo" },
  { id: "sess_b", title: "Second", cwd: "/b/repo" },
];

let answer: (() => Promise<Response>) | undefined;
const workspaceWrites: unknown[] = [];

beforeEach(() => {
  answer = undefined;
  workspaceWrites.length = 0;
  initLocale("en");
  localStorage.clear();
  writeLastWorkspaceDir("");
  history.replaceState(null, "", "/#/s/sess_a?history=1");
  const sessions = [...rows];
  vi.stubGlobal(
    "fetch",
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname === "/coddy/events")
        return new Response(new ReadableStream());
      if (url.pathname === "/coddy/sessions")
        return Response.json({ sessions });
      if (url.pathname === "/coddy/workspace/groups")
        return Response.json({ groups: [] });
      if (url.pathname === "/coddy/projects/import") {
        return Response.json(
          {
            kind: "project",
            id: "f".repeat(64),
            name: "Restored",
            cwd: "/restored",
            roots: [],
            files: 1,
            bytes: 42,
            chats: 1,
            archived: 0,
            requiredBytes: 42,
            ...(url.searchParams.has("preview")
              ? {}
              : url.searchParams.get("name") === "Empty"
                ? {
                    sessionIds: [],
                    group: { id: "f".repeat(64), name: "Empty", folders: [] },
                  }
                : { sessionIds: ["restored"] }),
          },
          { status: url.searchParams.has("preview") ? 200 : 201 },
        );
      }
      if (url.pathname === "/coddy/sessions/import") {
        const preview = url.searchParams.has("preview");
        expect(url.searchParams.get("cwd")).toBe(preview ? null : "/a/repo");
        expect(url.searchParams.has("projectId")).toBe(false);
        if (!preview)
          expect(url.searchParams.get("model")).toBe("server-default");
        const row = {
          id: preview ? "source" : "restored",
          title: "Imported",
          cwd: preview ? "/source" : "/destination",
        };
        if (!preview) sessions.push(row);
        return Response.json(
          {
            ...row,
            model: "local",
            files: 1,
            bytes: 42,
            updatedAt: "2026-01-01T00:00:00Z",
          },
          { status: preview ? 200 : 201 },
        );
      }
      if (init?.method === "DELETE") return Response.json({}, { status: 500 });
      if (url.pathname.endsWith("/workspace")) {
        const body = JSON.parse(String(init?.body));
        workspaceWrites.push(body);
        return Response.json(body);
      }
      if (url.pathname === "/v1/responses") {
        if (answer) return answer();
        sessions.push({
          id: "sess_sent",
          title: "Quick",
          cwd: home.path,
        });
        return new Response("data: [DONE]\n\n", {
          headers: {
            "X-Coddy-Session-ID": "sess_sent",
            "Content-Type": "text/event-stream",
          },
        });
      }
      if (url.pathname.endsWith("/messages"))
        return Response.json({
          session_id: url.pathname.split("/")[3],
          messages: [{ role: "user", content: "sent" }],
        });
      if (
        url.pathname === "/coddy/workspace/context" &&
        url.searchParams.get("home") === "true"
      )
        return Response.json(home);
      if (url.pathname === "/coddy/workspace/context")
        return Response.json({
          path: url.searchParams.get("path") || "/default",
        });
      if (url.pathname === "/v1/models")
        return Response.json({
          data: [{ id: "first" }, { id: "server-default", default: true }],
        });
      return Response.json({}, { status: 404 });
    },
  );
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  writeLastWorkspaceDir("");
  history.replaceState(null, "", "/");
});

const field = () => screen.getByTestId("text") as HTMLTextAreaElement;
const files = () => screen.getByTestId("files").textContent;
const type = (value: string) =>
  fireEvent.change(field(), { target: { value } });
const attach = (name: string) =>
  fireEvent.change(screen.getByTestId("file"), {
    target: { files: [new File(["contents"], name)] },
  });
async function pick(testId: string, owner: string) {
  if (!screen.queryByTestId("sessions"))
    fireEvent.click(screen.getByText("History"));
  const button = await screen.findByTestId(testId);
  await act(async () => {
    fireEvent.click(button);
  });
  await waitFor(() =>
    expect(screen.getByTestId("owner").textContent).toBe(owner),
  );
}
const plus = (path: string) => pick(`session-group-new-cwd:${path}`, path);
async function newChat() {
  fireEvent.click(screen.getByText("New chat"));
  await waitFor(() =>
    expect(screen.getByTestId("owner").textContent).toBe(home.path),
  );
}
const chat = (id: string) => pick(`session-row-${id}`, id);

test("the folder plus restores its draft and files after visiting another chat", async () => {
  await plus("/a/repo");
  type("  first\n  line  ");
  attach("one.txt");
  await chat("sess_b");
  expect(field().value).toBe("");
  expect(files()).toBe("");
  expect(
    within(screen.getByTestId("session-group-cwd:/a/repo")).getByText(
      "Draft: first",
    ),
  ).toBeTruthy();
  await plus("/b/repo");
  expect(field().value).toBe("");
  type("second");
  await plus("/a/repo");
  expect(field().value).toBe("  first\n  line  ");
  expect(files()).toBe("one.txt");
  type("revised");
  await chat("sess_b");
  expect(readClientDraftSessions()).toHaveLength(2);
  const id = readClientDraftSessions().find(
    (r) => r.draftText === "revised",
  )!.localId;
  writeLastWorkspaceDir("/b/repo");
  await pick(`session-row-${id}`, "/a/repo");
  expect(field().value).toBe("revised");
  expect(files()).toBe("one.txt");
});

test("a first chat starts in the home directory and its plus restores files", async () => {
  await newChat();
  attach("solo.txt");
  await chat("sess_b");
  expect(files()).toBe("");
  await plus(home.path);
  expect(files()).toBe("solo.txt");
  await plus("/b/repo");
  expect(files()).toBe("");
});

test("each chat keeps its own unsent text and files", async () => {
  await chat("sess_a");
  type("A");
  attach("one.txt");
  await chat("sess_b");
  expect(field().value).toBe("");
  expect(files()).toBe("");
  type("B");
  await chat("sess_a");
  expect(field().value).toBe("A");
  expect(files()).toBe("one.txt");
  type("");
  await chat("sess_b");
  expect(field().value).toBe("B");
  await chat("sess_a");
  expect(field().value).toBe("");
  expect(readClientDraftSessions()).toEqual([]);
});

test("the first send uses the home directory and consumes its draft", async () => {
  await newChat();
  type("quick question");
  await chat("sess_b");
  await plus(home.path);
  expect(field().value).toBe("quick question");
  fireEvent.click(screen.getByText("Send"));
  await waitFor(() =>
    expect(screen.getByTestId("owner").textContent).toBe("sess_sent"),
  );
  expect(readClientDraftSessions()).toEqual([]);
  expect(workspaceWrites).toEqual([{ path: home.path }]);
  cleanup();
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(screen.getByText("History"));
  await screen.findByTestId("session-row-sess_sent");
  expect(
    within(screen.getByTestId(`session-group-cwd:${home.path}`)).getByTestId(
      "session-row-sess_sent",
    ),
  ).toBeTruthy();
  await plus(home.path);
  expect(field().value).toBe("");
});

test("clearing a resumed draft removes its History row", async () => {
  await plus("/a/repo");
  type("temporary");
  await chat("sess_b");
  await plus("/a/repo");
  type("");
  await chat("sess_b");
  expect(readClientDraftSessions()).toEqual([]);
});

test("a refused first send after switching restores the folder draft, not the current chat", async () => {
  let reject!: () => void;
  answer = vi.fn(
    () =>
      new Promise<Response>((resolve) => {
        reject = () =>
          resolve(
            Response.json({ error: { message: "busy" } }, { status: 409 }),
          );
      }),
  );
  await plus("/a/repo");
  type("first");
  attach("one.txt");
  await chat("sess_b");
  await plus("/a/repo");
  type("updated");
  fireEvent.click(screen.getByText("Send"));
  await waitFor(() => expect(answer).toHaveBeenCalled());
  await chat("sess_b");
  type("another");
  await act(async () => reject());
  expect(field().value).toBe("another");
  expect(files()).toBe("");
  await plus("/a/repo");
  expect(field().value).toBe("updated");
  expect(files()).toBe("one.txt");
});

async function confirmDelete(id: string) {
  fireEvent.click(screen.getByTestId(`session-menu-${id}`));
  fireEvent.click(screen.getByTestId(`session-menu-delete-${id}`));
  const dialog = await screen.findByTestId("app-confirm-dialog");
  await act(async () => {
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
  });
}

test("a refused deletion leaves the unsent reply and attachments in the chat", async () => {
  await chat("sess_a");
  type("keep me");
  attach("one.txt");
  await confirmDelete("sess_a");
  expect(field().value).toBe("keep me");
  expect(files()).toBe("one.txt");
  expect(screen.getByTestId("session-row-error-sess_a")).toBeTruthy();
});

test("deleting the active draft does not recreate it on leaving", async () => {
  await plus("/a/repo");
  type("discard me");
  attach("one.txt");
  await chat("sess_b");
  const id = readClientDraftSessions()[0]!.localId;
  await pick(`session-row-${id}`, "/a/repo");
  await confirmDelete(id);
  await plus("/a/repo");
  expect(field().value).toBe("");
  expect(files()).toBe("");
  expect(readClientDraftSessions()).toEqual([]);
});

test("restoring an archive opens its new id without consuming a workspace draft", async () => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  try {
    await plus("/a/repo");
    type("draft still here");
    attach("one.txt");
    if (!screen.queryByTestId("sessions"))
      fireEvent.click(screen.getByText("History"));
    fireEvent.click(
      await screen.findByTestId("session-group-menu-cwd:/a/repo"),
    );
    fireEvent.click(
      await screen.findByTestId("session-group-import-cwd:/a/repo"),
    );
    expect(await screen.findByLabelText("Destination folder")).toHaveValue(
      "/a/repo",
    );
    expect(screen.getByLabelText("Project")).toHaveValue("");
    expect(screen.getByLabelText("Destination folder")).toBeEnabled();
    expect(screen.getByLabelText("Project")).toBeEnabled();
    fireEvent.change(await screen.findByLabelText("ZIP archive"), {
      target: { files: [new File(["zip"], "story.zip")] },
    });
    await screen.findByText("Imported");
    expect(screen.getByLabelText("Destination model")).toHaveValue(
      "server-default",
    );
    fireEvent.click(await screen.findByRole("button", { name: "Import" }));
    await waitFor(() =>
      expect(screen.getByTestId("owner")).toHaveTextContent("restored"),
    );
    expect(screen.queryByTestId("sessions")).not.toBeInTheDocument();
    expect(window.location.hash).toBe("#/s/restored");
    expect(field().value).toBe("");
    await plus("/a/repo");
    expect(field().value).toBe("draft still here");
    expect(files()).toBe("one.txt");
  } finally {
    cleanup();
    Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
    Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
  }
});

test("opening a restored project chat preserves the current draft", async () => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  await plus("/a/repo");
  type("unfinished draft");
  attach("draft.txt");
  window.dispatchEvent(
    new CustomEvent("coddy:import-zip", {
      detail: new File(["zip"], "project.zip", { type: "application/zip" }),
    }),
  );
  const preview = await screen.findByRole("button", {
    name: "Preview archive",
  });
  fireEvent.click(preview);
  await screen.findByText("/restored");
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Open restored chat" }),
  );
  await waitFor(() =>
    expect(screen.getByTestId("owner")).toHaveTextContent("restored"),
  );
  await plus("/a/repo");
  expect(field().value).toBe("unfinished draft");
  expect(files()).toBe("draft.txt");
});

test("opening an empty restored project from a chat keeps the chat draft", async () => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  await chat("sess_a");
  type("unsent reply");
  attach("reply.txt");
  act(() =>
    window.dispatchEvent(
      new CustomEvent("coddy:import-zip", {
        detail: new File(["zip"], "empty.zip"),
      }),
    ),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Preview archive" }),
  );
  await screen.findByText("/restored");
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "Empty" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  fireEvent.click(await screen.findByRole("button", { name: "Open project" }));
  await waitFor(() =>
    expect(screen.getByTestId("owner")).toHaveTextContent("/restored"),
  );
  await chat("sess_a");
  expect(field()).toHaveValue("unsent reply");
  expect(files()).toBe("reply.txt");
});
