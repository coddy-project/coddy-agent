import React from "react";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { ConfirmProvider } from "./components/useConfirm";
import { EnvScope } from "./env/EnvScope";
import { connectRemote, environmentKey, getEnv, setEnv } from "./env/remoteEnv";
import { initLocale } from "./i18n/i18n";
import type { TranscriptItem } from "./chat/types";
import type { SessionRow } from "./sessions/types";

const PARENT = "sess_parent";
const CHILD = "sess_child";
const GRANDCHILD = "sess_grandchild";
const NEW_SESSION = "sess_new";
const JOB = "sess_job";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

type ChatProps = {
  sessionId?: string;
  sessionLoading?: boolean;
  items?: TranscriptItem[];
  title?: string;
  headerTitle?: string;
  onTitleSave?: (title: string) => void;
  onOpenSession?: (sessionId: string) => void;
  onSubagentMessage?: (text: string) => Promise<void>;
  subagentModelCapabilities?: {
    multimodal?: boolean;
    imageGeneration?: boolean;
  };
  maxContextTokens?: number;
  contextModels?: { id: string }[];
  sessionContextWindow?: { model: string; tokens: number } | null;
  subagentTranscript?: { model?: string } | null;
};

let chat: ChatProps = {};
let sidebarOnPick: ((id: string) => void) | undefined;
let sidebarSessions: SessionRow[] = [];

vi.mock("./nav/NavRail", () => ({
  NavRail: () => null,
}));

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: ChatProps) => {
    chat = props;
    return (
      <div>
        <output data-testid="loading">
          {props.sessionLoading ? "yes" : "no"}
        </output>
        <output data-testid="transcript">
          {(props.items ?? [])
            .map((item) =>
              item.type === "user_message" ? item.content : item.id,
            )
            .join("|")}
        </output>
      </div>
    );
  },
}));

vi.mock("./sessions/SessionsSidebar", () => ({
  SessionsSidebar: (props: {
    sessions: SessionRow[];
    onPick: (id: string) => void;
  }) => {
    sidebarOnPick = props.onPick;
    sidebarSessions = props.sessions;
    return (
      <ul data-testid="history">
        {props.sessions.map((session) => (
          <li key={session.id}>{session.id}</li>
        ))}
      </ul>
    );
  },
}));

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

function messagesFor(sid: string, title = titles[sid]) {
  return json({
    title,
    archived: sid === NEW_SESSION,
    ...(sid === JOB
      ? { schedulerJob: { jobId: "backup" }, readOnly: true }
      : {}),
    messages: [{ role: "user", content: `message in ${sid}` }],
    ...(sid === CHILD || sid === GRANDCHILD
      ? {
          subagent: {
            parentSessionId: sid === GRANDCHILD ? CHILD : PARENT,
            name: sid === GRANDCHILD ? "explore" : "general",
            directMessage: true,
          },
          readOnly: true,
          model: "local/child-model",
        }
      : {}),
  });
}

let storedIds: string[];
let titles: Record<string, string>;
let historyTitles: Record<string, string>;
let manualTitlePatches: Array<{
  title: string;
  env: string;
  resolve: (response: Response) => void;
}> | null;
let holdChildWorkspace: boolean;
let answerChildWorkspace: (response: Response) => void;
let parentMessageReads: Array<ReturnType<typeof deferred<Response>>>;
let holdParentMessages: boolean;
let failParentStats: boolean;
let modelsBody: unknown = {
  data: [
    { id: "local/base" },
    { id: "local/child-model", multimodal: true, image_generation: true },
  ],
};
let statsBody: unknown = { stats: {} };

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://coddy.test");
    const path = url.pathname;
    if (path === "/coddy/events") {
      return new Response(new ReadableStream<Uint8Array>({ start: () => {} }), {
        headers: { "Content-Type": "text/event-stream" },
      });
    }
    if (path === "/v1/models") return json(modelsBody);
    if (String(input).startsWith("/coddy/sessions?")) {
      return json({
        sessions: storedIds.map((id) => ({
          id,
          title: historyTitles[id] ?? id,
        })),
        hasMore: false,
      });
    }
    const match = path.match(/^\/coddy\/sessions\/([^/]+)(.*)$/);
    if (match) {
      const sid = decodeURIComponent(match[1]!);
      const suffix = match[2]!;
      if (!suffix && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body)) as { title?: string };
        if (body.title && manualTitlePatches) {
          const gate = deferred<Response>();
          manualTitlePatches.push({
            title: body.title,
            env: environmentKey(getEnv()),
            resolve: gate.resolve,
          });
          return gate.promise;
        }
        return json({ title: "Server-kept name" });
      }
      if (suffix === "/messages") {
        if (sid === PARENT && holdParentMessages) {
          const gate = deferred<Response>();
          parentMessageReads.push(gate);
          return gate.promise;
        }
        return messagesFor(sid);
      }
      if (suffix === "/tool-calls") return json({ toolCalls: [] });
      if (suffix === "/stats") {
        if (sid === PARENT && failParentStats) {
          throw new TypeError("stats connection lost");
        }
        return json(statsBody);
      }
      if (suffix === "/activity") {
        return json({ sessionId: sid, turnActive: false });
      }
      if (suffix === "/background-tasks") return json({ data: [], running: 0 });
      if (suffix === "/queue") return json({ messages: [] });
    }
    if (path === "/coddy/workspace/context") {
      const sid = new Headers(init?.headers).get("X-Coddy-Session-ID");
      if (sid === CHILD && holdChildWorkspace) {
        return new Promise<Response>((resolve) => {
          answerChildWorkspace = resolve;
        });
      }
      if (sid === PARENT) {
        return json({
          path: "/code/project/.coddy/worktrees/linked",
          repo_root: "/code/project",
        });
      }
      if (sid === NEW_SESSION) return json({ path: "/workspace/archive" });
      return json({});
    }
    return json({});
  },
);

function historyReadCount() {
  return fetchMock.mock.calls.filter(([input]) =>
    String(input).startsWith("/coddy/sessions?"),
  ).length;
}

function mount() {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
}

async function openSession(sid: string) {
  await act(async () => chat.onOpenSession?.(sid));
}

beforeEach(() => {
  initLocale("en");
  localStorage.clear();
  storedIds = [PARENT];
  titles = {};
  historyTitles = {};
  manualTitlePatches = null;
  holdChildWorkspace = false;
  answerChildWorkspace = () => {};
  document.title = "Initial title";
  parentMessageReads = [];
  holdParentMessages = false;
  failParentStats = false;
  modelsBody = {
    data: [
      { id: "local/base" },
      { id: "local/child-model", multimodal: true, image_generation: true },
    ],
  };
  statsBody = { stats: {} };
  chat = {};
  sidebarOnPick = undefined;
  sidebarSessions = [];
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  setEnv({ mode: "local" });
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

test("picking another session refreshes an already open History drawer", async () => {
  history.replaceState(null, "", `/#/s/${PARENT}?history=1`);
  mount();
  await waitFor(() =>
    expect(sidebarSessions.map((row) => row.id)).toEqual([PARENT]),
  );
  await waitFor(() =>
    expect(screen.getByTestId("loading").textContent).toBe("no"),
  );
  expect(historyReadCount()).toBe(1);

  storedIds = [NEW_SESSION, CHILD, PARENT];
  await act(async () => sidebarOnPick?.(CHILD));

  await waitFor(() =>
    expect(sidebarSessions.map((row) => row.id)).toEqual([
      NEW_SESSION,
      CHILD,
      PARENT,
    ]),
  );
  expect(historyReadCount()).toBe(2);
});

test.each([
  ["a transient 404", () => json({}, 404)],
  ["a transient 503", () => json({}, 503)],
  [
    "an empty page of a nonempty history",
    () => json({ messages: [], window: { offset: 0, total: 1 } }),
  ],
] as const)("opening retries %s without a second pick", async (_, first) => {
  holdParentMessages = true;
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  vi.useFakeTimers();
  const response = first();
  await act(async () => parentMessageReads[0]!.resolve(response));
  expect(chat.sessionLoading).toBe(true);
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(parentMessageReads).toHaveLength(2);
  if (!response.ok) {
    const activations = fetchMock.mock.calls.filter(([url]) =>
      String(url).includes("activate_mcp=1"),
    );
    expect(activations).toHaveLength(2);
  }
  await act(async () => parentMessageReads[1]!.resolve(messagesFor(PARENT)));
  expect(chat.sessionLoading).toBe(false);
  expect(screen.getByTestId("transcript").textContent).toBe(
    `message in ${PARENT}`,
  );
});

const emptySession = () =>
  json({ messages: [], window: { offset: 0, total: 0 } });

test.each(["History", "link"])(
  "a fast empty session never inherits the previous messages via %s",
  async (via) => {
    history.replaceState(null, "", `/#/s/${NEW_SESSION}?history=1`);
    mount();
    await waitFor(() => expect(chat.sessionLoading).toBe(false));
    expect(chat.items).toHaveLength(1);
    holdParentMessages = true;
    vi.useFakeTimers();
    if (via === "History") await act(async () => sidebarOnPick?.(PARENT));
    else await toggleHistory(true);
    await act(async () => parentMessageReads[0]!.resolve(emptySession()));
    expect(chat.sessionLoading).toBe(false);
    expect(chat.items).toHaveLength(0);
    expect(parentMessageReads).toHaveLength(1);
  },
);

test("only a settled empty chat reopens on a second History pick", async () => {
  holdParentMessages = true;
  history.replaceState(null, "", `/#/s/${PARENT}?history=1`);
  mount();
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  await act(async () => sidebarOnPick?.(PARENT));
  expect(parentMessageReads).toHaveLength(1);
  await act(async () => parentMessageReads[0]!.resolve(emptySession()));
  expect(chat.sessionLoading).toBe(false);
  expect(chat.items).toHaveLength(0);
  await act(async () => sidebarOnPick?.(PARENT));
  expect(parentMessageReads).toHaveLength(2);
  expect(chat.sessionLoading).toBe(true);
  await act(async () => parentMessageReads[1]!.resolve(messagesFor(PARENT)));
  expect(chat.sessionLoading).toBe(false);
  expect(chat.items).toHaveLength(1);
  await act(async () => sidebarOnPick?.(PARENT));
  expect(parentMessageReads).toHaveLength(2);
});

test.each([CHILD, GRANDCHILD])(
  "a message to %s posts only to that child and refreshes its transcript",
  async (target) => {
    history.replaceState(null, "", `/#/s/${target}`);
    mount();
    await waitFor(() => expect(chat.onSubagentMessage).toBeTypeOf("function"));
    await waitFor(() =>
      expect(chat.subagentModelCapabilities).toMatchObject({
        multimodal: true,
        imageGeneration: true,
      }),
    );
    fetchMock.mockClear();
    await act(async () => chat.onSubagentMessage!("Check Windows too"));
    const posts = fetchMock.mock.calls.filter(
      ([, init]) => init?.method === "POST",
    );
    expect(posts).toHaveLength(1);
    expect(String(posts[0]![0])).toBe(
      `/coddy/sessions/${target}/subagent-message`,
    );
    expect(JSON.parse(String(posts[0]![1]?.body))).toEqual({
      text: "Check Windows too",
    });
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(([url]) =>
          String(url).includes(`/coddy/sessions/${target}/messages`),
        ),
      ).toBe(true),
    );
    await openSession(PARENT);
    await waitFor(() => expect(chat.onSubagentMessage).toBeUndefined());
  },
);

test("a failed stats read cannot strand the parent chat on its loading skeleton", async () => {
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() =>
    expect(screen.getByTestId("loading").textContent).toBe("no"),
  );
  await openSession(CHILD);
  await waitFor(() =>
    expect(screen.getByTestId("transcript").textContent).toBe(
      `message in ${CHILD}`,
    ),
  );

  failParentStats = true;
  await openSession(PARENT);

  await waitFor(() =>
    expect(screen.getByTestId("loading").textContent).toBe("no"),
  );
  expect(screen.getByTestId("transcript").textContent).toBe(
    `message in ${PARENT}`,
  );
});

test("returning from a subagent transcript clears the parent's loading state across a stale read", async () => {
  holdParentMessages = true;
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));

  await openSession(CHILD);
  await waitFor(() =>
    expect(screen.getByTestId("transcript").textContent).toBe(
      `message in ${CHILD}`,
    ),
  );
  await openSession(PARENT);
  await waitFor(() => expect(parentMessageReads).toHaveLength(2));

  parentMessageReads[0]!.resolve(messagesFor(PARENT));
  parentMessageReads[1]!.resolve(messagesFor(PARENT));

  await waitFor(() =>
    expect(screen.getByTestId("loading").textContent).toBe("no"),
  );
  expect(screen.getByTestId("transcript").textContent).toBe(
    `message in ${PARENT}`,
  );
});

test("an archived deep link uses the by-ID title even when History changes", async () => {
  titles[NEW_SESSION] = "Archived conversation";
  history.replaceState(null, "", `/#/s/${NEW_SESSION}?history=1`);
  mount();
  await waitFor(() =>
    expect(document.title).toBe("Archived conversation · archive"),
  );
  expect(chat.title).toBe("Archived conversation");
  expect(sidebarSessions.map((row) => row.id)).toEqual([PARENT]);

  storedIds = [NEW_SESSION]; // A later History read supplies a stale row.
  await act(async () => {
    history.replaceState(null, "", `/#/s/${NEW_SESSION}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await act(async () => {
    history.replaceState(null, "", `/#/s/${NEW_SESSION}?history=1`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() =>
    expect(sidebarSessions.map((row) => row.title)).toEqual([NEW_SESSION]),
  );
  expect(chat.title).toBe("Archived conversation");
  expect(document.title).toBe("Archived conversation · archive");
});

test("a switched chat never borrows the previous title or project while its reads settle", async () => {
  titles[PARENT] = "Parent conversation";
  holdChildWorkspace = true;
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() =>
    expect(document.title).toBe("Parent conversation · project"),
  );
  await openSession(CHILD);
  await waitFor(() => expect(document.title).toBe("Subagent general"));
  expect(chat.title).toBe("Subagent general");
  await act(async () =>
    answerChildWorkspace(json({ path: "/workspace/child" })),
  );
  expect(document.title).toBe("Subagent general · child");

  holdParentMessages = true;
  await openSession(PARENT);
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  expect(chat.title).not.toContain("Subagent");
  expect(document.title).not.toContain("child");
  await openSession(NEW_SESSION);
  await waitFor(() => expect(chat.sessionId).toBe(NEW_SESSION));
  await act(async () =>
    parentMessageReads[0]!.resolve(messagesFor(PARENT, "Late title")),
  );
  expect(chat.title).toBe("New chat");
  expect(document.title).toBe("New chat · archive");
});

test.each(["", "agent general:"])(
  "a child with no task label uses its visible role as the desktop title (%s)",
  async (title) => {
    titles[CHILD] = title;
    history.replaceState(null, "", `/#/s/${CHILD}`);
    mount();
    await waitFor(() => expect(chat.headerTitle).toBe(""));
    expect(document.documentElement.dataset.coddyDesktopSession).toBe(CHILD);
    expect(document.documentElement.dataset.coddyDesktopTitle).toBe("general");
    expect(chat.title).toBe(title || "Subagent general");
  },
);

test("a child task label is header-only and leaves the browser title unchanged", async () => {
  titles[CHILD] = "agent general: Check Linux builds";
  holdChildWorkspace = true;
  history.replaceState(null, "", `/#/s/${CHILD}`);
  mount();
  await waitFor(() => expect(chat.headerTitle).toBe("Check Linux builds"));
  expect(chat.title).toBe("agent general: Check Linux builds");
  expect(document.documentElement.dataset.coddyDesktopSession).toBe(CHILD);
  expect(document.documentElement.dataset.coddyDesktopTitle).toBe(
    "Check Linux builds",
  );
  expect(document.title).toBe("agent general: Check Linux builds");
  await act(async () =>
    answerChildWorkspace(json({ path: "/workspace/project" })),
  );
  expect(document.title).toBe("agent general: Check Linux builds · project");
});

test.each([undefined, ""])(
  "History bootstraps the title but an explicit empty by-ID title clears it (%s)",
  async (title) => {
    holdParentMessages = true;
    history.replaceState(null, "", `/#/s/${PARENT}`);
    mount();
    await waitFor(() => expect(parentMessageReads).toHaveLength(1));
    expect(chat.title).toBe(PARENT);
    await act(async () =>
      parentMessageReads[0]!.resolve(messagesFor(PARENT, title)),
    );
    expect(chat.title).toBe(title === undefined ? PARENT : "New chat");
    expect(document.title).toBe(`${chat.title} · project`);
  },
);

test("a late messages response cannot overwrite the title from a successful rename", async () => {
  holdParentMessages = true;
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  await act(async () => chat.onTitleSave?.("Proposed name"));
  expect(chat.title).toBe("Server-kept name");
  await act(async () =>
    parentMessageReads[0]!.resolve(messagesFor(PARENT, "Stale title")),
  );
  expect(chat.title).toBe("Server-kept name");
  expect(document.title).toBe("Server-kept name · project");

  await openSession(CHILD);
  await openSession(PARENT);
  await waitFor(() => expect(parentMessageReads).toHaveLength(2));
  await act(async () =>
    parentMessageReads[1]!.resolve(messagesFor(PARENT, "Newer server title")),
  );
  expect(chat.title).toBe("Newer server title");
  expect(document.title).toBe("Newer server title · project");
});

test("an explicitly unnamed scheduler session keeps its job label", async () => {
  titles[JOB] = "";
  history.replaceState(null, "", `/#/s/${JOB}`);
  mount();
  await waitFor(() => expect(document.title).toBe("Job backup"));
  expect(chat.title).toBe("Job backup");
});

test("the tab uses the app name if both session title and workspace are unknown", async () => {
  history.replaceState(null, "", "/#/s/sess_unknown");
  mount();
  await waitFor(() =>
    expect(screen.getByTestId("transcript").textContent).toBe(
      "message in sess_unknown",
    ),
  );
  expect(chat.title).toBe("New chat");
  expect(document.title).toBe("Coddy Agent");
});

test("manual renames for the same chat reach the server in intent order", async () => {
  const patches: NonNullable<typeof manualTitlePatches> = [];
  manualTitlePatches = patches;
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(chat.title).toBe(PARENT));
  await act(async () => {
    chat.onTitleSave?.("First rename");
    chat.onTitleSave?.("Second rename");
  });
  expect(patches.map(({ title }) => title)).toEqual(["First rename"]);
  await act(async () => patches[0]!.resolve(json({ title: "First kept" })));
  expect(chat.title).toBe("First kept");
  expect(patches.map(({ title }) => title)).toEqual([
    "First rename",
    "Second rename",
  ]);
  await act(async () => patches[1]!.resolve(json({ title: "Second kept" })));
  expect(chat.title).toBe("Second kept");
  expect(document.title).toBe("Second kept · project");
});

test("a changed History row revalidates the viewed title without adopting the row's title", async () => {
  titles[PARENT] = "Original";
  historyTitles[PARENT] = "Original";
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(document.title).toBe("Original · project"));
  const reads = () =>
    fetchMock.mock.calls.filter(([input]) =>
      String(input).startsWith(`/coddy/sessions/${PARENT}/messages`),
    );
  expect(reads()).toHaveLength(1);

  holdParentMessages = true;
  historyTitles[PARENT] = "Listed change";
  await act(async () => {
    history.replaceState(null, "", `/#/s/${PARENT}?history=1`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() => expect(sidebarSessions[0]?.title).toBe("Listed change"));
  expect(chat.title).toBe("Original");
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  await act(async () =>
    parentMessageReads[0]!.resolve(messagesFor(PARENT, "Externally renamed")),
  );
  expect(chat.title).toBe("Externally renamed");
  expect(document.title).toBe("Externally renamed · project");
  expect(reads()).toHaveLength(2);
});

test("a pending History title read cannot overwrite a confirmed local rename", async () => {
  titles[PARENT] = "Original";
  historyTitles[PARENT] = "Original";
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(document.title).toBe("Original · project"));

  holdParentMessages = true;
  historyTitles[PARENT] = "Stale History row";
  await act(async () => {
    history.replaceState(null, "", `/#/s/${PARENT}?history=1`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));

  await act(async () => chat.onTitleSave?.("Local rename"));
  expect(chat.title).toBe("Server-kept name");
  await act(async () =>
    parentMessageReads[0]!.resolve(messagesFor(PARENT, "Stale title response")),
  );
  expect(chat.title).toBe("Server-kept name");
  expect(document.title).toBe("Server-kept name · project");
});

const REMOTE_A = "https://first.example";
const REMOTE_B = "https://second.example";

test("queued manual renames cannot follow an in-place remote switch", async () => {
  const patches: NonNullable<typeof manualTitlePatches> = [];
  manualTitlePatches = patches;
  setEnv({ mode: "remote", baseUrl: REMOTE_A, token: "first-token" });
  history.replaceState(null, "", `/#/s/${PARENT}`);
  render(
    <EnvScope>
      <ConfirmProvider>
        <App />
      </ConfirmProvider>
    </EnvScope>,
  );
  await waitFor(() => expect(chat.title).toBe(PARENT));
  await act(async () => {
    chat.onTitleSave?.("First server in flight");
    chat.onTitleSave?.("First server queued");
  });
  expect(patches.map(({ title }) => title)).toEqual(["First server in flight"]);

  await act(async () =>
    connectRemote(REMOTE_B, "second-token", undefined, {
      rememberToken: false,
    }),
  );
  await openSession(PARENT);
  await waitFor(() => expect(chat.title).toBe(PARENT));
  await act(async () => chat.onTitleSave?.("Second server rename"));
  expect(patches.map(({ env }) => env)).toEqual([
    `remote:${REMOTE_A}`,
    `remote:${REMOTE_B}`,
  ]);
  await act(async () =>
    patches[1]!.resolve(json({ title: "Second server kept" })),
  );
  await act(async () =>
    patches[0]!.resolve(json({ title: "First server kept" })),
  );
  expect(patches.map(({ title }) => title)).toEqual([
    "First server in flight",
    "Second server rename",
  ]);
  expect(chat.title).toBe("Second server kept");
});

async function toggleHistory(open: boolean) {
  await act(async () => {
    history.replaceState(null, "", `/#/s/${PARENT}${open ? "?history=1" : ""}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

test("the next History refresh retries a failed title read", async () => {
  titles[PARENT] = historyTitles[PARENT] = "Original";
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(document.title).toBe("Original · project"));

  holdParentMessages = true;
  historyTitles[PARENT] = "Renamed elsewhere";
  await toggleHistory(true);
  await waitFor(() => expect(parentMessageReads).toHaveLength(1));
  await act(async () =>
    parentMessageReads[0]!.resolve(new Response(null, { status: 503 })),
  );
  expect(parentMessageReads).toHaveLength(1);
  expect(document.title).toBe("Original · project");

  await toggleHistory(false);
  await toggleHistory(true);
  await waitFor(() => expect(parentMessageReads).toHaveLength(2));
  await act(async () =>
    parentMessageReads[1]!.resolve(messagesFor(PARENT, "Renamed elsewhere")),
  );
  expect(document.title).toBe("Renamed elsewhere · project");
});

test("a History title returning to its previous value revalidates a local rename", async () => {
  const patches: NonNullable<typeof manualTitlePatches> = [];
  manualTitlePatches = patches;
  titles[PARENT] = historyTitles[PARENT] = "Original";
  history.replaceState(null, "", `/#/s/${PARENT}`);
  mount();
  await waitFor(() => expect(document.title).toBe("Original · project"));
  await toggleHistory(true);
  await waitFor(() => expect(sidebarSessions[0]?.title).toBe("Original"));

  await act(async () => chat.onTitleSave?.("Local rename"));
  await act(async () => patches[0]!.resolve(json({ title: "Local rename" })));
  expect(document.title).toBe("Local rename · project");

  titles[PARENT] = historyTitles[PARENT] = "Original";
  await toggleHistory(false);
  await toggleHistory(true);
  await waitFor(() => expect(sidebarSessions[0]?.title).toBe("Original"));

  await waitFor(() => expect(document.title).toBe("Original · project"));
});

test.each(["keep viewing", "switch chat", "switch remote"])(
  "History coalesces changes while a title read is held: %s",
  async (action) => {
    if (action === "switch remote")
      setEnv({ mode: "remote", baseUrl: REMOTE_A, token: "first-token" });
    titles[PARENT] = historyTitles[PARENT] = "Original";
    history.replaceState(null, "", `/#/s/${PARENT}`);
    mount();
    await waitFor(() => expect(chat.title).toBe("Original"));
    holdParentMessages = true;
    for (const title of ["First hint", "Intermediate hint", "Latest hint"]) {
      await toggleHistory(false);
      historyTitles[PARENT] = title;
      await toggleHistory(true);
      await waitFor(() => expect(sidebarSessions[0]?.title).toBe(title));
      expect(parentMessageReads).toHaveLength(1);
    }
    if (action === "switch chat") await openSession(CHILD);
    if (action === "switch remote") {
      // Leave this App mounted to expose the interval before EnvScope remounts.
      await act(async () =>
        setEnv({ mode: "remote", baseUrl: REMOTE_B, token: "second-token" }),
      );
    }
    await act(async () =>
      parentMessageReads[0]!.resolve(
        messagesFor(PARENT, "First canonical title"),
      ),
    );
    if (action !== "keep viewing") {
      expect(parentMessageReads).toHaveLength(1);
      expect(chat.title).toBe(
        action === "switch chat" ? "Subagent general" : "Original",
      );
      return;
    }
    await waitFor(() => expect(parentMessageReads).toHaveLength(2));
    expect(chat.title).toBe("First canonical title");
    await act(async () =>
      parentMessageReads[1]!.resolve(
        messagesFor(PARENT, "Latest canonical title"),
      ),
    );
    expect(chat.title).toBe("Latest canonical title");
    // The listed title still differs. Seeing the same hint again must not loop.
    await toggleHistory(false);
    await toggleHistory(true);
    expect(parentMessageReads).toHaveLength(2);
  },
);

test("the first stats read keeps the session context window", async () => {
  modelsBody = {
    data: [
      { id: "agent", owned_by: "coddy", max_context_tokens: 128000 },
      { id: "alpha/first", owned_by: "alpha", max_context_tokens: 111000 },
      {
        id: "local/child-model",
        owned_by: "local",
        max_context_tokens: 128000,
      },
    ],
  };
  statsBody = {
    stats: {},
    contextWindow: { model: "local/child-model", tokens: 200000 },
  };
  history.replaceState(null, "", `/#/s/${CHILD}`);
  mount();

  await waitFor(() => expect(chat.maxContextTokens).toBe(200000));
  expect(chat.sessionContextWindow).toEqual({
    model: "local/child-model",
    tokens: 200000,
  });
  expect(chat.subagentTranscript?.model).toBe("local/child-model");
  const ids = (chat.contextModels ?? []).map((row) => row.id);
  expect(ids).toContain("local/child-model");
  expect(ids).not.toContain("agent");
});
