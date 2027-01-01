import React from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { ConfirmProvider } from "./components/useConfirm";
import { initLocale } from "./i18n/i18n";
import type { TranscriptItem } from "./chat/types";
import type { SessionRow } from "./sessions/types";
import {
  readWorkspaceAtRecents,
  recordWorkspaceAtRecent,
  WORKSPACE_AT_RECENTS_NO_SESSION_KEY,
} from "./skills/workspaceAtRecents";

// Issue #357: the first message of a new chat is on screen in the frame it is
// sent, under a line saying the session is being prepared, even while the
// folder and the branch picked on the start screen are still being applied;
// and when they cannot be, the chat says so and the text goes back to the
// composer.

vi.mock("./nav/NavRail", () => ({
  NavRail: () => null,
}));

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    sessionId?: string;
    title?: string;
    onTitleSave?: (title: string) => void;
    items?: TranscriptItem[];
    draft?: string;
    generating?: boolean;
    onSend?: (text: string) => void;
    onWorkspacePickFolder?: (path: string) => void;
    onWorkspacePickBranch?: (branch: string, worktree: boolean) => void;
    chatWorkspacePath?: string;
    startNotice?: string;
    workspaceGroupControl?: React.ReactNode;
  }) => (
    <div>
      <output data-testid="title">{props.title}</output>
      <button
        type="button"
        data-testid="rename"
        onClick={() => props.onTitleSave?.("Manual title")}
      >
        rename
      </button>
      <output data-testid="session">{props.sessionId || "home"}</output>
      <output data-testid="chat-workspace">{props.chatWorkspacePath}</output>
      <output data-testid="start-notice">{props.startNotice ?? ""}</output>
      <output data-testid="draft">{props.draft ?? ""}</output>
      <output data-testid="generating">
        {props.generating ? "yes" : "no"}
      </output>
      <ul data-testid="items">
        {(props.items ?? []).map((it) => (
          <li key={it.id} data-type={it.type}>
            {it.type === "user_message"
              ? it.content
              : it.type === "system_notice"
                ? it.message
                : ""}
          </li>
        ))}
      </ul>
      <button
        type="button"
        data-testid="pick-data"
        onClick={() => props.onWorkspacePickFolder?.(DATA_WORKSPACE)}
      >
        data
      </button>
      <button
        type="button"
        data-testid="pick-branch"
        onClick={() => props.onWorkspacePickBranch?.("release", true)}
      >
        release
      </button>
      {props.workspaceGroupControl}
      <button
        type="button"
        data-testid="send"
        onClick={() => props.onSend?.("hello there")}
      >
        send
      </button>
    </div>
  ),
}));

vi.mock("./sessions/SessionsSidebar", () => ({
  SessionsSidebar: (props: { sessions: SessionRow[] }) => (
    <ul data-testid="history">
      {props.sessions.map((s) => (
        <li
          key={s.id}
          data-testid={`row-${s.id}`}
          data-project-id={s.workspaceGroupId}
          data-project-name={s.workspaceGroupName}
        >
          {s.title ?? ""}
        </li>
      ))}
    </ul>
  ),
}));

const DEFAULT_WORKSPACE = "/projects/default";
const DATA_WORKSPACE = "/projects/data";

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

function ctx(path: string) {
  return json({
    path,
    name: path.split("/").at(-1),
    is_git_repo: false,
    is_worktree: false,
  });
}

let answerWorkspace: (res: Response) => void = () => {};
let responsesPosted = 0;
// Held when a test needs describe to answer after the workspace did.
let holdDescribe = false;
let answerTitlePatch: ((res: Response) => void) | null;
const titlePatchAnswers = new Map<string, (res: Response) => void>();
let responseSessionId = "";
let holdTitlePatch: boolean;
let answerDescribe: (body: unknown) => void = () => {};
const namedSessions: string[] = [];

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const raw = String(input);
    const url = new URL(raw, "http://coddy.test");
    if (raw === "/coddy/events") return heldStream();
    if (raw === "/v1/models") return json({ data: [] });
    if (raw.startsWith("/coddy/sessions?")) {
      return json({
        sessions: [...titlePatchAnswers.keys()].map((id) => ({
          id,
          title: "",
        })),
      });
    }
    if (url.pathname === "/coddy/workspace/folders") {
      return json({ path: "/projects/docs", parent: "/projects", folders: [] });
    }
    if (url.pathname === "/coddy/workspace/group") {
      if (
        init?.method === "PUT" &&
        url.searchParams.get("expectedRevision") === "" &&
        conflict
      ) {
        return json(
          { error: { message: "Project exists" }, current: savedGroup },
          409,
        );
      }
      if (
        init?.method === "PUT" &&
        !JSON.parse(String(init.body)).folders.length
      ) {
        return json({ ...savedGroup, folders: undefined });
      }
      return json(savedGroup);
    }
    if (url.pathname === "/coddy/workspace/context") {
      // The session does not exist until the first workspace write.
      if (new Headers(init?.headers).has("X-Coddy-Session-ID"))
        return json({}, 404);
      return ctx(url.searchParams.get("path") || DEFAULT_WORKSPACE);
    }
    if (/^\/coddy\/sessions\/[^/]+\/activity$/.test(url.pathname)) {
      // No turn ran: the server never took the send.
      const id = decodeURIComponent(url.pathname.split("/")[3] ?? "");
      return json({ sessionId: id, turnActive: false });
    }
    if (/^\/coddy\/sessions\/[^/]+\/workspace$/.test(url.pathname)) {
      void init;
      return new Promise<Response>((resolve) => {
        answerWorkspace = resolve;
      });
    }
    if (url.pathname === "/coddy/describe") {
      if (holdDescribe) {
        return new Promise<Response>((resolve) => {
          answerDescribe = (body) => resolve(json(body));
        });
      }
      return json({ object: "coddy.describe", short: "", tags: [] });
    }
    if (
      init?.method === "PATCH" &&
      /^\/coddy\/sessions\/[^/]+$/.test(url.pathname)
    ) {
      // The server never admitted the send: it has no such session. A name
      // sent to it is what the tests look for.
      const body = JSON.parse(String(init.body ?? "{}")) as {
        title?: string;
        titleIfUnpinned?: boolean;
      };
      if (holdTitlePatch && body.title) {
        if (!body.titleIfUnpinned) return json({ title: body.title });
        return new Promise<Response>((resolve) => {
          answerTitlePatch = resolve;
          titlePatchAnswers.set(
            decodeURIComponent(url.pathname.split("/")[3]!),
            resolve,
          );
        });
      }
      if (body.title) namedSessions.push(url.pathname);
      return json({ error: { message: "session not found" } }, 404);
    }
    if (raw === "/v1/responses") {
      responsesPosted++;
      const response = heldStream();
      if (responseSessionId)
        response.headers.set("X-Coddy-Session-ID", responseSessionId);
      return response;
    }
    return json({}, 404);
  },
);

beforeEach(() => {
  initLocale("en");
  localStorage.clear();
  history.replaceState(null, "", "/");
  answerWorkspace = () => {};
  responsesPosted = 0;
  conflict = false;
  holdDescribe = false;
  holdTitlePatch = false;
  answerTitlePatch = null;
  titlePatchAnswers.clear();
  responseSessionId = "";
  answerDescribe = () => {};
  namedSessions.length = 0;
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

async function startOnPickedFolder() {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(([u]) =>
        String(u).startsWith("/coddy/workspace/context"),
      ),
    ).toBe(true),
  );
  fireEvent.click(screen.getByTestId("pick-data"));
}

const workspacePosts = () =>
  fetchMock.mock.calls.filter(
    ([input, init]) =>
      /^\/coddy\/sessions\/[^/]+\/workspace$/.test(String(input)) &&
      (init as RequestInit | undefined)?.method === "POST",
  );

const rows = () =>
  [...screen.getByTestId("items").querySelectorAll("li")].map((li) => ({
    type: li.getAttribute("data-type"),
    text: li.textContent,
  }));

test("the first message shows while the picked folder is still being applied", async () => {
  await startOnPickedFolder();
  fireEvent.click(screen.getByTestId("send"));

  await waitFor(() =>
    expect(rows()).toContainEqual({
      type: "user_message",
      text: "hello there",
    }),
  );
  // Nothing has answered: the workspace is still being applied and the turn
  // has not been asked for, and the chat already says it is at work.
  expect(responsesPosted).toBe(0);
  expect(screen.getByTestId("generating").textContent).toBe("yes");

  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(responsesPosted).toBe(1));
});

// The workspace did not take: a retry from a chat created without it would go
// into another workspace, so the start screen comes back with the picks and
// the text, and says why the message was not sent.
test("a folder that cannot be applied brings the start screen back with the picks and the text", async () => {
  await startOnPickedFolder();
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() =>
    expect(rows()).toContainEqual({
      type: "user_message",
      text: "hello there",
    }),
  );

  answerWorkspace(
    json({ error: { message: "folder not found: /projects/data" } }, 400),
  );

  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe("home"),
  );
  expect(screen.getByTestId("start-notice").textContent).toContain(
    "folder not found: /projects/data",
  );
  expect(screen.getByTestId("draft").textContent).toBe("hello there");
  await waitFor(() =>
    expect(screen.getByTestId("chat-workspace").textContent).toBe(
      DATA_WORKSPACE,
    ),
  );
  expect(rows()).toEqual([]);
  expect(responsesPosted).toBe(0);

  // Sending again applies the picks again, for a session of its own.
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() =>
    expect(screen.getByTestId("start-notice").textContent).toBe(""),
  );
  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(responsesPosted).toBe(1));
});

const failWorkspace = () =>
  answerWorkspace(
    json({ error: { message: "folder not found: /projects/data" } }, 400),
  );

async function sendFirstMessage(): Promise<string> {
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() =>
    expect(rows()).toContainEqual({
      type: "user_message",
      text: "hello there",
    }),
  );
  return screen.getByTestId("session").textContent ?? "";
}

function goTo(hash: string) {
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

// The chat the failed send opened never reached the server: a name describe
// finds for it afterwards neither puts it back in History nor is sent to a
// session that does not exist.
test("a name that arrives after the folder failed adds no chat to History", async () => {
  holdDescribe = true;
  await startOnPickedFolder();
  const sid = await sendFirstMessage();
  expect(sid).toMatch(/^sess_/);

  failWorkspace();
  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe("home"),
  );
  goTo("#/history");
  await waitFor(() => expect(screen.getByTestId("history")).toBeTruthy());

  answerDescribe({
    object: "coddy.describe",
    short: "Late name",
    tags: ["late"],
  });
  await new Promise((resolve) => setTimeout(resolve, 100));

  expect(screen.queryByTestId(`row-${sid}`)).toBeNull();
  expect(namedSessions).toEqual([]);
});

// The "@" picks made on the start screen move to the chat a send opens; a
// send that never left takes them back with the text.
test("the @ recents of the start screen stay there when the folder failed", async () => {
  recordWorkspaceAtRecent(WORKSPACE_AT_RECENTS_NO_SESSION_KEY, {
    path_rel: "src/main.go",
    kind: "file",
  });
  await startOnPickedFolder();
  const sid = await sendFirstMessage();
  expect(readWorkspaceAtRecents(sid).map((r) => r.path_rel)).toEqual([
    "src/main.go",
  ]);

  failWorkspace();
  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe("home"),
  );

  expect(
    readWorkspaceAtRecents(WORKSPACE_AT_RECENTS_NO_SESSION_KEY).map(
      (r) => r.path_rel,
    ),
  ).toEqual(["src/main.go"]);
  expect(readWorkspaceAtRecents(sid)).toEqual([]);
});

// The operator went back to the start screen while the folder was being
// applied: the text still comes back, to the composer in front of them.
test("the text comes back when the operator left the chat before the folder failed", async () => {
  await startOnPickedFolder();
  await sendFirstMessage();
  goTo("#/");
  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe("home"),
  );
  expect(screen.getByTestId("draft").textContent).toBe("");

  failWorkspace();

  await waitFor(() =>
    expect(screen.getByTestId("draft").textContent).toBe("hello there"),
  );
  expect(screen.getByTestId("start-notice").textContent).toContain(
    "folder not found: /projects/data",
  );
  expect(responsesPosted).toBe(0);
});

test.each([200, 400, 503])(
  "a fast first send resolves the inherited folder (initial status %s)",
  async (status) => {
    let attempts = 0;
    const linked = "/projects/linked";
    const passthrough = fetchMock.getMockImplementation()!;
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    fetchMock.mockImplementation(async (input, init) => {
      if (
        String(input) ===
        "/coddy/workspace/context?path=" + encodeURIComponent(linked)
      ) {
        await held;
        if (++attempts === 1 && status !== 200) return json({}, status);
        return json({
          path: linked,
          is_worktree: true,
          is_git_repo: true,
          repo_root: DATA_WORKSPACE,
        });
      }
      return passthrough(input, init);
    });
    try {
      history.replaceState(
        null,
        "",
        `/?desktop_workspace=${encodeURIComponent(linked)}#/`,
      );
      render(
        <ConfirmProvider>
          <App />
        </ConfirmProvider>,
      );
      await waitFor(() =>
        expect(screen.getByTestId("chat-workspace").textContent).toBe(linked),
      );
      await sendFirstMessage();
      await act(async () => release());
      const expected = status === 400 ? DEFAULT_WORKSPACE : DATA_WORKSPACE;
      await waitFor(() => expect(workspacePosts()).toHaveLength(1));
      expect(JSON.parse(String(workspacePosts()[0]?.[1]?.body))).toEqual({
        path: expected,
      });
      answerWorkspace(ctx(expected));
      await waitFor(() => expect(responsesPosted).toBe(1));
    } finally {
      fetchMock.mockImplementation(passthrough);
    }
  },
);

test("an explicit worktree survives focus and the first send", async () => {
  const passthrough = fetchMock.getMockImplementation()!;
  fetchMock.mockImplementation(async (input, init) => {
    if (
      String(input) ===
      "/coddy/workspace/context?path=" + encodeURIComponent(DATA_WORKSPACE)
    ) {
      return json({
        path: DATA_WORKSPACE,
        is_git_repo: true,
        is_worktree: true,
        repo_root: "/projects/main",
      });
    }
    return passthrough(input, init);
  });
  try {
    await startOnPickedFolder();
    await act(async () => {
      window.dispatchEvent(new Event("focus"));
    });
    await sendFirstMessage();
    expect(JSON.parse(String(workspacePosts()[0]?.[1]?.body))).toEqual({
      path: DATA_WORKSPACE,
    });
    answerWorkspace(ctx(DATA_WORKSPACE));
    await waitFor(() => expect(responsesPosted).toBe(1));
  } finally {
    fetchMock.mockImplementation(passthrough);
  }
});

test.each([false, true])(
  "a fast first send keeps the draft route until desktop resolution (navigate away: %s)",
  async (navigateAway) => {
    history.replaceState(
      null,
      "",
      "/?desktop_workspace=%2Fprojects%2Fdefault&desktop_workspace_pending=1#/",
    );
    render(
      <ConfirmProvider>
        <App />
      </ConfirmProvider>,
    );
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(([input]) =>
          String(input).startsWith("/coddy/workspace/context"),
        ),
      ).toBe(true),
    );
    fireEvent.click(screen.getByTestId("send"));
    await waitFor(() =>
      expect(screen.getByTestId("generating").textContent).toBe("yes"),
    );

    expect(workspacePosts()).toHaveLength(0);
    expect(responsesPosted).toBe(0);
    const sid = screen.getByTestId("session").textContent;
    expect(sid).toMatch(/^sess_/);
    // The shell discards a pending handoff as soon as the frame names a session.
    expect(window.location.hash).toBe("#/");
    if (navigateAway) goTo("#/history");

    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          data: {
            channel: "coddy.desktop",
            type: "workspace-resolved",
            path: DATA_WORKSPACE,
          },
          origin: window.location.origin,
          source: window.parent,
        }),
      );
    });

    await waitFor(() => expect(workspacePosts()).toHaveLength(1));
    expect(window.location.hash).toBe(
      navigateAway ? "#/history" : `#/s/${sid}`,
    );
    expect(JSON.parse(String(workspacePosts()[0]?.[1]?.body ?? "{}"))).toEqual({
      path: DATA_WORKSPACE,
    });
    answerWorkspace(ctx(DATA_WORKSPACE));
    await waitFor(() => expect(responsesPosted).toBe(1));
  },
);

test("a draft route applies the desktop folder written into its address", async () => {
  history.replaceState(null, "", "/#/");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() =>
    expect(screen.getByTestId("chat-workspace").textContent).toBe(
      "/projects/default",
    ),
  );
  fireEvent.click(screen.getByTestId("pick-data"));
  await waitFor(() =>
    expect(screen.getByTestId("chat-workspace").textContent).toBe(
      DATA_WORKSPACE,
    ),
  );

  act(() => {
    history.replaceState(
      null,
      "",
      "/?desktop_workspace=%2Fprojects%2Fdefault#/draft/draft_test",
    );
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });

  await waitFor(() =>
    expect(screen.getByTestId("chat-workspace").textContent).toBe(
      "/projects/default",
    ),
  );
});

test("a manual folder picked while desktop resolution is pending wins over the late answer", async () => {
  history.replaceState(
    null,
    "",
    "/?desktop_workspace=%2Fprojects%2Fdefault&desktop_workspace_pending=1#/",
  );
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(([input]) =>
        String(input).startsWith("/coddy/workspace/context"),
      ),
    ).toBe(true),
  );
  fireEvent.click(screen.getByTestId("pick-data"));
  expect(screen.getByTestId("chat-workspace").textContent).toBe(DATA_WORKSPACE);
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() =>
    expect(screen.getByTestId("generating").textContent).toBe("yes"),
  );

  await waitFor(() => expect(workspacePosts()).toHaveLength(1));
  expect(JSON.parse(String(workspacePosts()[0]?.[1]?.body ?? "{}"))).toEqual({
    path: DATA_WORKSPACE,
  });

  act(() => {
    window.dispatchEvent(
      new MessageEvent("message", {
        data: {
          channel: "coddy.desktop",
          type: "workspace-resolved",
          path: "/projects/late",
        },
        origin: window.location.origin,
        source: window.parent,
      }),
    );
  });
  expect(
    fetchMock.mock.calls.some(([input]) =>
      String(input).includes(encodeURIComponent("/projects/late")),
    ),
  ).toBe(false);

  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(responsesPosted).toBe(1));
});

test("the home tab uses the localized new-chat label and the picked workspace", async () => {
  initLocale("ru");
  await startOnPickedFolder();
  await waitFor(() => expect(document.title).toBe("Новый чат · data"));
});

test.each([false, true])(
  "describe previews instantly but the pinned title wins (manual rename: %s)",
  async (manualRename) => {
    holdDescribe = true;
    holdTitlePatch = true;
    await startOnPickedFolder();
    await sendFirstMessage();
    await act(async () => answerWorkspace(ctx(DATA_WORKSPACE)));
    await waitFor(() => expect(responsesPosted).toBe(1));
    await act(async () => answerDescribe({ short: "Suggested title" }));
    await waitFor(() => expect(answerTitlePatch).not.toBeNull());
    expect(screen.getByTestId("title").textContent).toBe("Suggested title");
    expect(document.title).toBe("Suggested title · data");
    if (manualRename) {
      fireEvent.click(screen.getByTestId("rename"));
      await waitFor(() => expect(document.title).toBe("Manual title · data"));
    }
    await act(async () =>
      answerTitlePatch?.(json({ title: "Already pinned" })),
    );
    const kept = manualRename ? "Manual title" : "Already pinned";
    expect(screen.getByTestId("title").textContent).toBe(kept);
    expect(document.title).toBe(`${kept} · data`);
  },
);

test("overlapping suggestions keep separate History previews across navigation and ID remapping", async () => {
  holdDescribe = true;
  holdTitlePatch = true;
  responseSessionId = "sess_admitted_first";
  await startOnPickedFolder();
  const provisional = await sendFirstMessage();
  expect(provisional).not.toBe(responseSessionId);
  await act(async () => answerDescribe({ short: "First preview" }));
  expect(screen.getByTestId("title").textContent).toBe("First preview");
  await act(async () => answerWorkspace(ctx(DATA_WORKSPACE)));
  const first = responseSessionId;
  await waitFor(() => expect(titlePatchAnswers.has(first)).toBe(true));
  expect(screen.getByTestId("title").textContent).toBe("First preview");

  goTo("#/");
  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe("home"),
  );
  responseSessionId = "sess_admitted_second";
  await sendFirstMessage();
  await act(async () => answerWorkspace(ctx(DATA_WORKSPACE)));
  await waitFor(() =>
    expect(screen.getByTestId("session").textContent).toBe(responseSessionId),
  );
  await act(async () => answerDescribe({ short: "Second preview" }));
  await waitFor(() =>
    expect(titlePatchAnswers.has(responseSessionId)).toBe(true),
  );
  goTo(`#/s/${responseSessionId}?history=1`);
  await waitFor(() =>
    expect(screen.getByTestId(`row-${responseSessionId}`).textContent).toBe(
      "Second preview",
    ),
  );
  expect(screen.getByTestId(`row-${first}`).textContent).toBe("First preview");

  await act(async () =>
    titlePatchAnswers.get(first)?.(json({ title: "First kept" })),
  );
  expect(screen.getByTestId("title").textContent).toBe("Second preview");
  expect(screen.getByTestId(`row-${first}`).textContent).toBe("First kept");
  await act(async () =>
    titlePatchAnswers.get(responseSessionId)?.(json({ error: "denied" }, 403)),
  );
  expect(screen.getByTestId("title").textContent).toBe("New chat");
  expect(screen.getByTestId(`row-${responseSessionId}`).textContent).toBe("");
});

let conflict = false;
const savedGroup = {
  id: "a".repeat(64),
  revision: "b".repeat(64),
  name: "Product",
  folders: [
    {
      name: "docs",
      path: "/projects/docs",
      access: "instructions",
      instructions: "on_demand",
    },
  ],
};

async function loadProjectGroup() {
  fireEvent.click(await screen.findByTestId("workspace-group-control"));
  expect(
    fetchMock.mock.calls.some(([input]) =>
      String(input).includes("/workspace/group"),
    ),
  ).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "Load saved project" }));
  await screen.findByDisplayValue("Product");
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
}

const projectWrites = () =>
  fetchMock.mock.calls.filter(
    ([url, init]) =>
      String(url).startsWith("/coddy/workspace/group?") &&
      init?.method === "PUT",
  );

async function draftProject(withExtraFolder = true) {
  await startOnPickedFolder();
  fireEvent.click(await screen.findByTestId("workspace-group-control"));
  if (withExtraFolder) {
    fireEvent.click(screen.getByRole("button", { name: "Add folder" }));
    const open = await screen.findByTestId("workspace-modal-open");
    await waitFor(() => expect(open).not.toBeDisabled());
    fireEvent.click(open);
  }
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "Product" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(projectWrites()).toHaveLength(0);
}

test("the first chat saves a new project and appears under its ID in History", () =>
  checkFirstProject(true));

test("the first message saves and binds a project with only the primary folder", () =>
  checkFirstProject(false));

async function checkFirstProject(withExtraFolder: boolean) {
  holdDescribe = true;
  await draftProject(withExtraFolder);
  const group = withExtraFolder ? savedGroup : { ...savedGroup, folders: [] };
  const sid = await sendFirstMessage();
  await waitFor(() => expect(workspacePosts()).toHaveLength(1));
  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(workspacePosts()).toHaveLength(2));
  expect(projectWrites()).toHaveLength(1);
  const request = new URL(String(projectWrites()[0]![0]), "http://coddy.test");
  expect(request.searchParams.get("expectedRevision")).toBe("");
  expect(request.searchParams.get("path")).toBe(DATA_WORKSPACE);
  expect(JSON.parse(String(projectWrites()[0]![1]?.body))).toEqual({
    name: group.name,
    folders: group.folders,
  });
  expect(JSON.parse(String(workspacePosts()[1]![1]?.body))).toEqual({ group });
  expect(responsesPosted).toBe(0);
  answerWorkspace(json({ path: DATA_WORKSPACE, group }));
  await waitFor(() => expect(responsesPosted).toBe(1));
  // Observe the optimistic heading before the first list refresh answers.
  const passthrough = fetchMock.getMockImplementation()!;
  fetchMock.mockImplementation(async (input, init) =>
    String(input).startsWith("/coddy/sessions?")
      ? heldStream()
      : passthrough(input, init),
  );
  try {
    goTo(`#/s/${sid}?history=1`);
    const row = await screen.findByTestId(`row-${sid}`);
    expect(row).toHaveAttribute("data-project-id", savedGroup.id);
    expect(row).toHaveAttribute("data-project-name", "Product");
  } finally {
    fetchMock.mockImplementation(passthrough);
  }
}

test("declining a project replacement restores the draft without sending or describing it", async () => {
  conflict = true;
  await draftProject();
  await sendFirstMessage();
  await waitFor(() => expect(workspacePosts()).toHaveLength(1));
  answerWorkspace(ctx(DATA_WORKSPACE));
  fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
  await waitFor(() =>
    expect(screen.getByTestId("session")).toHaveTextContent("home"),
  );
  expect(screen.getByTestId("draft")).toHaveTextContent("hello there");
  expect(
    await screen.findByTestId("workspace-group-control"),
  ).toHaveTextContent("Product");
  expect(workspacePosts()).toHaveLength(1);
  expect(projectWrites()).toHaveLength(1);
  expect(responsesPosted).toBe(0);
  expect(fetchMock.mock.calls.some(([url]) => url === "/coddy/describe")).toBe(
    false,
  );
});

test("an explicitly loaded group is applied after the folder and branch and before the first prompt", async () => {
  await startOnPickedFolder();
  fireEvent.click(screen.getByTestId("pick-branch"));
  await loadProjectGroup();
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() => expect(workspacePosts()).toHaveLength(1));
  expect(JSON.parse(String(workspacePosts()[0]?.[1]?.body))).toEqual({
    path: DATA_WORKSPACE,
  });
  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(workspacePosts()).toHaveLength(2));
  expect(JSON.parse(String(workspacePosts()[1]?.[1]?.body))).toEqual({
    branch: "release",
    worktree: true,
  });
  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(workspacePosts()).toHaveLength(3));
  expect(JSON.parse(String(workspacePosts()[2]?.[1]?.body))).toEqual({
    group: savedGroup,
  });
  expect(responsesPosted).toBe(0);
  answerWorkspace(json({ path: DATA_WORKSPACE, group: savedGroup }));
  await waitFor(() => expect(responsesPosted).toBe(1));
});

test("a group apply error leaves the prompt unsent", async () => {
  await startOnPickedFolder();
  await loadProjectGroup();
  fireEvent.click(screen.getByTestId("send"));
  await waitFor(() => expect(workspacePosts()).toHaveLength(1));
  answerWorkspace(ctx(DATA_WORKSPACE));
  await waitFor(() => expect(workspacePosts()).toHaveLength(2));
  answerWorkspace(json({ error: { message: "invalid dependency" } }, 400));
  await waitFor(() =>
    expect(screen.getByTestId("start-notice").textContent).toContain(
      "invalid dependency",
    ),
  );
  expect(responsesPosted).toBe(0);
  expect(
    fetchMock.mock.calls.some(([input]) => input === "/coddy/describe"),
  ).toBe(false);
});
