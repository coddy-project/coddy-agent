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
import {
  CODDY_WORKSPACE_DIR_COOKIE,
  CODDY_WORKTREE_COOKIE,
  readLastWorkspaceDir,
  readWorktreePref,
  writeLastWorkspaceDir,
} from "./chat/workspaceCookies";

vi.mock("./nav/NavRail", () => ({
  NavRail: (props: { onNewChat: () => void }) => (
    <button type="button" data-testid="new-chat" onClick={props.onNewChat}>
      New chat
    </button>
  ),
}));

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    sessionId?: string;
    workspaceCtx?: { path?: string; branch?: string } | null;
    worktreePref?: boolean;
    onWorktreeToggle?: () => void;
    onWorkspacePickFolder?: (path: string) => void;
    onWorkspacePickBranch?: (branch: string, worktree: boolean) => void;
    onWorkspaceCreateBranch?: (branch: string) => Promise<void>;
    onWorkspaceRefreshBranches?: () => Promise<{ status: string } | null>;
  }) => (
    <>
      <output
        data-testid="workspace-state"
        data-branch={props.workspaceCtx?.branch || ""}
        data-worktree={String(props.worktreePref === true)}
        data-remote={(
          (props.workspaceCtx as { remote_branches?: string[] } | null)
            ?.remote_branches || []
        ).join(",")}
      >
        {props.sessionId || "home"}:{props.workspaceCtx?.path || ""}
      </output>
      <button
        type="button"
        data-testid="toggle-worktree"
        onClick={() => props.onWorktreeToggle?.()}
      >
        worktree
      </button>
      <button
        type="button"
        data-testid="pick-folder"
        onClick={() => props.onWorkspacePickFolder?.("/projects/picked")}
      >
        pick
      </button>
      <button
        type="button"
        data-testid="pick-invalid-folder"
        onClick={() => props.onWorkspacePickFolder?.("/projects/gone")}
      >
        pick invalid
      </button>
      <button
        type="button"
        data-testid="pick-remote-branch"
        onClick={() => props.onWorkspacePickBranch?.("feat/fresh", false)}
      >
        pick branch
      </button>
      <button
        type="button"
        data-testid="create-branch"
        onClick={() =>
          void props.onWorkspaceCreateBranch?.("feature/new").catch(() => {})
        }
      >
        create
      </button>
      <button
        type="button"
        data-testid="refresh-branches"
        onClick={() => {
          void props.onWorkspaceRefreshBranches?.().then((outcome) => {
            document.body.dataset.refresh = outcome?.status ?? "none";
          });
        }}
      >
        refresh
      </button>
    </>
  ),
}));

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

const ACTIVE_WORKSPACE = "/projects/active";
const DEFAULT_WORKSPACE = "/home/user";
const MAIN_CHECKOUT = "/projects/main";
/** The branch the folder is on right now, as git would say; a test switches it. */
let headBranch = "main";
const LINKED_WORKTREE = "/projects/main/.coddy/worktrees/feat-x";

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path === "/coddy/events") return heldStream();
    if (path === "/v1/models") return json({ data: [] });
    if (path.startsWith("/coddy/sessions?")) return json({ sessions: [] });
    if (path.startsWith("/coddy/sessions/sess_wt/messages")) {
      return json({
        session_id: "sess_wt",
        messages: [{ role: "user", content: "hello" }],
      });
    }
    if (path.startsWith("/coddy/workspace/context?path=")) {
      const picked = decodeURIComponent(
        path.slice("/coddy/workspace/context?path=".length),
      );
      if (picked === "/projects/gone") {
        return json({ error: { message: "folder not found" } }, 400);
      }
      return json({
        path: picked,
        name: picked.split("/").at(-1),
        is_git_repo: true,
        is_worktree: picked === LINKED_WORKTREE,
        repo_root: MAIN_CHECKOUT,
        branch: picked === LINKED_WORKTREE ? "feat/x" : headBranch,
      });
    }
    if (path.startsWith("/coddy/sessions/sess_active/messages")) {
      return json({
        session_id: "sess_active",
        messages: [{ role: "user", content: "hello" }],
      });
    }
    if (
      path === "/coddy/workspace/context" ||
      path === "/coddy/workspace/context?home=true"
    ) {
      const sid = new Headers(init?.headers).get("X-Coddy-Session-ID");
      if (sid === "sess_wt") {
        return json({
          path: LINKED_WORKTREE,
          name: "feat-x",
          is_git_repo: true,
          is_worktree: true,
          repo_root: MAIN_CHECKOUT,
          branch: "feat/x",
        });
      }
      const selected =
        sid === "sess_active"
          ? ACTIVE_WORKSPACE
          : path.endsWith("?home=true")
            ? DEFAULT_WORKSPACE
            : "/server/cwd";
      return json({
        path: selected,
        name: selected.split("/").at(-1),
        is_git_repo: true,
        is_worktree: false,
        branch: headBranch,
      });
    }
    if (path.startsWith("/coddy/workspace/fetch")) {
      const query = path.includes("?path=")
        ? decodeURIComponent(path.slice(path.indexOf("?path=") + 6))
        : "";
      const sid = new Headers(init?.headers).get("X-Coddy-Session-ID");
      const where =
        query || (sid === "sess_active" ? ACTIVE_WORKSPACE : DEFAULT_WORKSPACE);
      return json({
        path: where,
        name: where.split("/").at(-1),
        is_git_repo: true,
        is_worktree: false,
        branch: headBranch,
        remote_branches: ["feat/fresh"],
        fetch: { status: "ok", remotes: ["origin"] },
      });
    }
    if (path === "/coddy/config") return json({});
    if (path.startsWith("/coddy/slash-commands")) return json({ items: [] });
    return json({}, 404);
  },
);

function clearCookies() {
  for (const name of [CODDY_WORKSPACE_DIR_COOKIE, CODDY_WORKTREE_COOKIE]) {
    document.cookie = `${name}=; Path=/; Max-Age=0`;
  }
}

beforeEach(() => {
  clearCookies();
  headBranch = "main";
  initLocale("en");
  localStorage.clear();
  history.replaceState(null, "", "/#/s/sess_active");
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  clearCookies();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

const PICKED = "/projects/picked";

function mountApp() {
  return render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
}

const state = () => screen.getByTestId("workspace-state");

test("creating a branch on home switches immediately in the selected folder", async () => {
  history.replaceState(null, "", "/#/");
  writeLastWorkspaceDir(PICKED);
  const passthrough = fetchMock.getMockImplementation()!;
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  fetchMock.mockImplementation(async (input, init) => {
    if (String(input).startsWith("/coddy/workspace/branches?")) {
      await held;
      return json({
        path: PICKED,
        name: "picked",
        branch: "feature/new",
        is_git_repo: true,
        is_worktree: false,
      });
    }
    return passthrough(input, init);
  });
  try {
    mountApp();
    await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
    fireEvent.click(screen.getByTestId("create-branch"));
    await act(async () => {
      window.dispatchEvent(new Event("focus"));
    });
    await act(async () => {
      release();
    });
    await waitFor(() =>
      expect(state().getAttribute("data-branch")).toBe("feature/new"),
    );
    const request = fetchMock.mock.calls.find(([url]) =>
      String(url).startsWith("/coddy/workspace/branches?"),
    )!;
    expect(String(request[0])).toContain(encodeURIComponent(PICKED));
    expect(JSON.parse(String(request[1]?.body))).toEqual({
      branch: "feature/new",
    });
  } finally {
    fetchMock.mockImplementation(passthrough);
  }
});

test("a desktop new-chat handoff wins over the shared last-picked folder once", async () => {
  writeLastWorkspaceDir(PICKED);
  history.replaceState(null, "", "/?desktop_workspace=%2Fprojects%2Fdesktop#/");
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe("home:/projects/desktop"),
  );
  expect(window.location.search).toBe("");
  expect(readLastWorkspaceDir()).toBe(PICKED);
});

test("an invalid draft folder clears its desktop handoff", async () => {
  history.replaceState(null, "", "/?desktop_workspace=%2Fprojects%2Fdesktop#/");
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe("home:/projects/desktop"),
  );
  fireEvent.click(screen.getByTestId("pick-invalid-folder"));
  await waitFor(() => expect(window.location.search).toBe(""));
});

test("a draft tells the desktop shell which folder it picked", async () => {
  history.replaceState(null, "", "/#/");
  const posted = vi.spyOn(window, "postMessage").mockImplementation(() => {});
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`),
  );
  fireEvent.click(screen.getByTestId("pick-folder"));
  await waitFor(() =>
    expect(state().textContent).toBe("home:/projects/picked"),
  );
  expect(posted).toHaveBeenCalledWith(
    {
      channel: "coddy.desktop",
      type: "workspace",
      path: "/projects/picked",
      manual: true,
    },
    window.location.origin,
  );
});

// The start screen opens on the folder last picked in this browser, not on the
// folder of the chat just left: what a new chat keeps is the operator's pick.
test("a new chat starts in the folder last picked in this browser, not the chat's", async () => {
  writeLastWorkspaceDir(PICKED);
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_active:${ACTIVE_WORKSPACE}`),
  );
  fireEvent.click(screen.getByTestId("new-chat"));
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
  // Never posted to the chat being left.
  expect(
    fetchMock.mock.calls.some(
      ([input, init]) =>
        String(input).includes("/workspace") &&
        (init as RequestInit | undefined)?.method === "POST",
    ),
  ).toBe(false);
});

test("a new chat restores the main checkout instead of a remembered worktree", async () => {
  history.replaceState(null, "", "/#/s/sess_wt");
  writeLastWorkspaceDir(LINKED_WORKTREE);
  headBranch = "master";
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_wt:${LINKED_WORKTREE}`),
  );
  fireEvent.click(screen.getByTestId("new-chat"));
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${MAIN_CHECKOUT}`),
  );
  expect(state().getAttribute("data-branch")).toBe("master");
  expect(readLastWorkspaceDir()).toBe(MAIN_CHECKOUT);
  fireEvent.click(screen.getByTestId("refresh-branches"));
  await waitFor(() => expect(fetchCalls()).toHaveLength(1));
  expect(String(fetchCalls()[0]![0])).toContain(
    encodeURIComponent(MAIN_CHECKOUT),
  );
  delete document.body.dataset.refresh;
});

test("a desktop worktree handoff opens its project without replacing another pick", async () => {
  writeLastWorkspaceDir(PICKED);
  history.replaceState(
    null,
    "",
    `/?desktop_workspace=${encodeURIComponent(LINKED_WORKTREE)}#/`,
  );
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${MAIN_CHECKOUT}`),
  );
  expect(state().getAttribute("data-branch")).toBe("main");
  expect(readLastWorkspaceDir()).toBe(PICKED);
});

test("the previous worktree is not shown while the home folder loads", async () => {
  history.replaceState(null, "", "/#/s/sess_wt");
  writeLastWorkspaceDir(MAIN_CHECKOUT);
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_wt:${LINKED_WORKTREE}`),
  );
  fireEvent.click(screen.getByTestId("new-chat"));
  expect(state().textContent).not.toContain(LINKED_WORKTREE);
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${MAIN_CHECKOUT}`),
  );
});

test("with no folder picked in this browser a new chat starts in the user home directory", async () => {
  history.replaceState(null, "", "/#/s/sess_wt");
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_wt:${LINKED_WORKTREE}`),
  );
  // The chat's linked worktree is its own: the next chat does not inherit it.
  fireEvent.click(screen.getByTestId("new-chat"));
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`),
  );
});

// The start screen names the branch the folder is on now: one switched with
// git switch in a terminal since the last chat shows when a new chat starts,
// and again when the page gets the focus back.
test("the start screen shows the branch the folder is on now", async () => {
  mountApp();
  await waitFor(() => expect(state().getAttribute("data-branch")).toBe("main"));
  headBranch = "feat/switched";
  fireEvent.click(screen.getByTestId("new-chat"));
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`),
  );
  await waitFor(() =>
    expect(state().getAttribute("data-branch")).toBe("feat/switched"),
  );
  headBranch = "fix/later";
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
  });
  await waitFor(() =>
    expect(state().getAttribute("data-branch")).toBe("fix/later"),
  );
  expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`);
});

// The folder picked and the worktree checkbox are this browser's: they hold
// across chats and reloads, the checkbox for every folder.
test("the folder picked and the worktree checkbox are remembered in this browser", async () => {
  history.replaceState(null, "", "/");
  const first = mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`),
  );
  fireEvent.click(screen.getByTestId("pick-folder"));
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
  expect(readLastWorkspaceDir()).toBe(PICKED);
  fireEvent.click(screen.getByTestId("toggle-worktree"));
  expect(state().getAttribute("data-worktree")).toBe("true");
  expect(readWorktreePref()).toBe(true);
  // Into a chat and back.
  await act(async () => {
    history.replaceState(null, "", "/#/s/sess_active");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_active:${ACTIVE_WORKSPACE}`),
  );
  fireEvent.click(screen.getByTestId("new-chat"));
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
  expect(state().getAttribute("data-worktree")).toBe("true");
  // A reload of the page keeps both.
  first.unmount();
  history.replaceState(null, "", "/");
  mountApp();
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
  expect(state().getAttribute("data-worktree")).toBe("true");
});

// A folder picked once and gone since: the start screen falls back to the
// user's home and forgets the missing pick.
test("a remembered folder that is gone falls back to the user home directory", async () => {
  writeLastWorkspaceDir("/projects/gone");
  history.replaceState(null, "", "/");
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`home:${DEFAULT_WORKSPACE}`),
  );
  expect(readLastWorkspaceDir()).toBe("");
});

const fetchCalls = () =>
  fetchMock.mock.calls.filter(([input]) =>
    String(input).startsWith("/coddy/workspace/fetch"),
  );

// Before a session exists the branch list belongs to the folder the new chat
// picked: the refresh is asked for that folder, and a branch already picked
// there stays the choice over the folder's own.
test("a new chat refreshes the branches of the folder it picked", async () => {
  writeLastWorkspaceDir(PICKED);
  history.replaceState(null, "", "/");
  mountApp();
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));
  fireEvent.click(screen.getByTestId("pick-remote-branch"));
  await waitFor(() =>
    expect(state().getAttribute("data-branch")).toBe("feat/fresh"),
  );

  fireEvent.click(screen.getByTestId("refresh-branches"));
  await waitFor(() => expect(document.body.dataset.refresh).toBe("ok"));

  const calls = fetchCalls();
  expect(calls).toHaveLength(1);
  const [input, init] = calls[0]!;
  expect(String(input)).toBe(
    "/coddy/workspace/fetch?path=" + encodeURIComponent(PICKED),
  );
  expect((init as RequestInit).method).toBe("POST");
  expect(
    new Headers((init as RequestInit).headers).get("X-Coddy-Session-ID"),
  ).toBeNull();
  expect(state().getAttribute("data-remote")).toBe("feat/fresh");
  expect(state().getAttribute("data-branch")).toBe("feat/fresh");
  expect(state().textContent).toBe(`home:${PICKED}`);
  delete document.body.dataset.refresh;
});

test("a session's branch list is refreshed for the session's folder", async () => {
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_active:${ACTIVE_WORKSPACE}`),
  );
  fireEvent.click(screen.getByTestId("refresh-branches"));
  await waitFor(() => expect(document.body.dataset.refresh).toBe("ok"));
  const [input, init] = fetchCalls()[0]!;
  expect(String(input)).toBe("/coddy/workspace/fetch");
  expect(
    new Headers((init as RequestInit).headers).get("X-Coddy-Session-ID"),
  ).toBe("sess_active");
  expect(state().getAttribute("data-remote")).toBe("feat/fresh");
  delete document.body.dataset.refresh;
});

test("a refresh the server refuses is reported as failed", async () => {
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_active:${ACTIVE_WORKSPACE}`),
  );
  fetchMock.mockImplementationOnce(async () =>
    json({ error: { message: "boom" } }, 500),
  );
  fireEvent.click(screen.getByTestId("refresh-branches"));
  await waitFor(() => expect(document.body.dataset.refresh).toBe("failed"));
  delete document.body.dataset.refresh;
});

// The start screen reads its folder again when the page gets the focus back.
// A read that lands while the fetch runs saw the refs from before it: the
// context the fetch answers with is the fresh one and is what the list shows,
// whether that read answers before the fetch or after it.
test("a context read during the refresh does not hide the fetched branches", async () => {
  writeLastWorkspaceDir(PICKED);
  history.replaceState(null, "", "/");
  mountApp();
  await waitFor(() => expect(state().textContent).toBe(`home:${PICKED}`));

  let releaseFetch: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    releaseFetch = resolve;
  });
  let releaseRead: () => void = () => {};
  const readHeld = new Promise<void>((resolve) => {
    releaseRead = resolve;
  });
  const passthrough = fetchMock.getMockImplementation()!;
  let reads = 0;
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith("/coddy/workspace/fetch")) {
      await held;
    }
    if (path.startsWith("/coddy/workspace/context?path=")) {
      reads += 1;
      // The second read answers only after the fetch did.
      if (reads === 2) {
        await readHeld;
      }
    }
    return passthrough(input, init);
  });

  fireEvent.click(screen.getByTestId("refresh-branches"));
  // A read that answers before the fetch.
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
  });
  await waitFor(() => expect(reads).toBe(1));
  // A read that is still out when the fetch answers.
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
  });
  await act(async () => {
    releaseFetch();
  });
  await waitFor(() => expect(document.body.dataset.refresh).toBe("ok"));
  expect(state().getAttribute("data-remote")).toBe("feat/fresh");
  await act(async () => {
    releaseRead();
  });
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(state().getAttribute("data-remote")).toBe("feat/fresh");
  fetchMock.mockImplementation(passthrough);
  delete document.body.dataset.refresh;
});

// The branch list stays pickable while its fetch runs. A branch picked then is
// the newer choice: the context the fetch read may be from before the
// checkout, and must not put the old branch back on the plate when it lands.
test("a branch picked while the remotes are fetched stays the choice", async () => {
  mountApp();
  await waitFor(() =>
    expect(state().textContent).toBe(`sess_active:${ACTIVE_WORKSPACE}`),
  );
  let releaseFetch: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    releaseFetch = resolve;
  });
  const passthrough = fetchMock.getMockImplementation()!;
  fetchMock.mockImplementation(async (input, init) => {
    const path = String(input);
    if (path.startsWith("/coddy/workspace/fetch")) {
      // Read before the checkout, answered after it.
      const answer = await passthrough(input, init);
      await held;
      return answer;
    }
    if (path === "/coddy/sessions/sess_active/workspace") {
      headBranch = "feat/fresh";
      return json({
        path: ACTIVE_WORKSPACE,
        name: "active",
        is_git_repo: true,
        is_worktree: false,
        branch: "feat/fresh",
      });
    }
    return passthrough(input, init);
  });

  fireEvent.click(screen.getByTestId("refresh-branches"));
  await waitFor(() => expect(fetchCalls()).toHaveLength(1));
  fireEvent.click(screen.getByTestId("pick-remote-branch"));
  await waitFor(() =>
    expect(state().getAttribute("data-branch")).toBe("feat/fresh"),
  );
  await act(async () => {
    releaseFetch();
  });
  await waitFor(() => expect(document.body.dataset.refresh).toBeTruthy());
  expect(state().getAttribute("data-branch")).toBe("feat/fresh");
  fetchMock.mockImplementation(passthrough);
  delete document.body.dataset.refresh;
});
