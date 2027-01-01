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
import { writeLastWorkspaceDir } from "./chat/workspaceCookies";
import { setEnv } from "./env/remoteEnv";

vi.mock("./terminal/TerminalPanel", () => ({
  TerminalPanel: () => (
    <div data-testid="test-terminal-panel">Terminal panel</div>
  ),
}));

/**
 * The start screen has no session, so no settings snapshot says which
 * permission mode the first turn will run under. GET /coddy/info names the one
 * a new session starts in (the mode chosen last on any surface): the chip shows it, and
 * a mode picked there rides in with the first message as `/permissions <mode>`
 * whenever it is not that mode - an explicit "Ask first" under a bypass
 * configuration included, and any pick while the server has not said.
 */

const MODEL = "fake/alpha-model";
const SESSION = "sess_existing";

/** What GET /coddy/info names; null answers 404 (a server that says nothing). */
let infoMode: string | null;
/** The configured mode the stored session's snapshot names. */
let sessionConfiguredMode: string;
/** Whether the next POST /v1/responses fails before any answer. */
let failNextPost: boolean;
let posted: Array<{ input?: string }>;
/** While set, GET /coddy/info waits for it before it answers. */
let holdInfo: Promise<void> | null;
let infoOverrides: Array<Promise<Response>>;
// The start screen's footer also reads /coddy/info on a cold mount.
let worktreePolicy: "available" | "policy" | undefined;
/** While set, the first send's workspace POST waits for it. */
let holdWorkspace: Promise<void> | null;
let gitWorkspace = false;

/** A promise a test settles when it wants. */
function deferred() {
  let release = () => {};
  const promise = new Promise<void>((r) => {
    release = r;
  });
  return { promise, release };
}
let version: number;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function emptyStream() {
  return new Response(
    new ReadableStream<Uint8Array>({ start: (c) => c.close() }),
    { headers: { "Content-Type": "text/event-stream" } },
  );
}

/** The server-events stream, held open so a test can push a frame into it. */
let eventsController: ReadableStreamDefaultController<Uint8Array> | null = null;
function eventsStream() {
  return new Response(
    new ReadableStream<Uint8Array>({
      start: (c) => {
        eventsController = c;
      },
    }),
    { headers: { "Content-Type": "text/event-stream" } },
  );
}

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path === "/coddy/events") return eventsStream();
    if (path === "/coddy/info") {
      const override = infoOverrides.shift();
      if (override) return override;
      if (holdInfo) await holdInfo;
      return infoMode === null
        ? json({}, 404)
        : json({
            object: "coddy.info",
            version: "1.2.3",
            hostname: "box",
            permissionMode: infoMode,
            capabilities: worktreePolicy && { worktree: worktreePolicy },
          });
    }
    if (path === "/v1/responses") {
      if (failNextPost) {
        failNextPost = false;
        throw new TypeError("Failed to fetch");
      }
      posted.push(JSON.parse(String(init?.body)));
      return emptyStream();
    }
    if (path === "/v1/models") {
      return json({
        data: [
          { id: "agent", owned_by: "coddy", max_context_tokens: 128000 },
          { id: MODEL, owned_by: "fake", max_context_tokens: 128000 },
        ],
      });
    }
    if (path.startsWith("/coddy/sessions?")) {
      return json({ sessions: [{ id: SESSION, title: SESSION }] });
    }
    const match = path.match(/^\/coddy\/sessions\/([^/?]+)(.*)$/);
    if (match) {
      const sid = decodeURIComponent(match[1]!);
      const suffix = match[2]!.split("?")[0];
      if (suffix === "/messages" && sid === SESSION) {
        return json({
          model: MODEL,
          selectedModelId: MODEL,
          // An existing session that runs under ask, whatever is configured.
          settings: {
            sessionId: sid,
            version: ++version,
            model: MODEL,
            reasoning: "",
            reasoningChoices: [],
            mode: "agent",
            permissionMode: "ask",
            configuredPermissionMode: sessionConfiguredMode,
            overrides: [],
          },
          messages: [{ role: "user", content: `prompt in ${sid}` }],
        });
      }
      if (suffix === "/messages") return json({ messages: [] });
      if (suffix === "/composer-stream") return emptyStream();
      if (suffix === "/tool-calls") return json({ toolCalls: [] });
      if (suffix === "/stats") return json({ stats: {} });
      if (suffix === "/background-tasks") return json({ data: [], running: 0 });
      if (suffix === "/workspace") {
        if (holdWorkspace) await holdWorkspace;
        return json({ cwd: "/projects/app", is_git_repo: false });
      }
      if (suffix === "/activity")
        return json({ sessionId: sid, turnActive: false });
      if (!suffix) return json({});
    }
    if (path === "/coddy/config") return json({});
    if (path.startsWith("/coddy/slash-commands")) return json({ items: [] });
    if (path.startsWith("/coddy/workspace/context"))
      return json(
        gitWorkspace
          ? {
              path: "/workspace",
              name: "workspace",
              is_git_repo: true,
              is_worktree: false,
              branch: "main",
              branches: ["main", "feature"],
            }
          : { cwd: "/workspace", is_git_repo: false },
      );
    return json({}, 404);
  },
);

beforeEach(() => {
  eventsController = null;
  infoMode = "bypass";
  sessionConfiguredMode = "bypass";
  failNextPost = false;
  holdInfo = null;
  infoOverrides = [];
  worktreePolicy = undefined;
  holdWorkspace = null;
  gitWorkspace = false;
  posted = [];
  version = 10;
  initLocale("en");
  localStorage.clear();
  document.cookie = "coddy_llm_model=; Path=/; Max-Age=0";
  document.cookie = "coddy_workspace_dir=; Path=/; Max-Age=0";
  document.cookie = "coddy_worktree=; Path=/; Max-Age=0";
  history.replaceState(null, "", "/");
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
});

// As in App.sessionSettings.test.tsx, the stub stays for the whole file: a
// turn a test started ends after the test does, and its last reads must still
// meet the stub rather than the real fetch of a torn-down page.

const permissionChip = () => screen.getByTestId("composer-permission");
const settle = () => act(async () => new Promise((r) => setTimeout(r, 50)));
const infoReads = () =>
  fetchMock.mock.calls.filter((c) => String(c[0]) === "/coddy/info").length;

async function mountHome() {
  history.replaceState(null, "", "/");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: /(?:^|, )Model$/ }),
    ).toHaveTextContent("alpha-model"),
  );
  await settle();
}

async function pickPermission(label: string) {
  fireEvent.click(permissionChip());
  const items = await screen.findAllByText(label);
  fireEvent.click(items[items.length - 1]!);
  await waitFor(() => expect(permissionChip()).toHaveTextContent(label));
}

async function send(text: string) {
  posted = [];
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: text },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(posted.length).toBeGreaterThan(0));
  return posted[0]!.input;
}

async function pushEvent(name: string, data: unknown) {
  await act(async () => {
    eventsController?.enqueue(
      new TextEncoder().encode(
        `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`,
      ),
    );
    await new Promise((r) => setTimeout(r, 0));
  });
}

test("the start screen's chip names the permission mode the server is configured with", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  // Untouched, the chip names the configured mode: nothing rides in with the
  // first message, which runs under that mode anyway.
  expect(await send("hello")).toBe("hello");
});

test("target info failure, retry and stale responses do not retain terminal access", async () => {
  const first = deferred();
  const stale = deferred();
  infoOverrides.push(
    Promise.resolve(json({ capabilities: { terminal: "available" } })),
  );
  history.replaceState(null, "", `/#/s/${SESSION}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByText(`prompt in ${SESSION}`);
  const terminal = await screen.findByTestId("chat-views-terminal");
  await waitFor(() =>
    expect(terminal).not.toHaveAttribute("aria-disabled", "true"),
  );
  infoOverrides.push(
    stale.promise.then(() => json({ capabilities: { terminal: "available" } })),
  );
  await pushEvent("config_reloaded", {});
  await waitFor(() =>
    expect(terminal).toHaveAttribute("aria-disabled", "true"),
  );
  infoOverrides.push(first.promise.then(() => json({}, 503)));
  await pushEvent("config_reloaded", {});
  await act(async () => first.release());
  fireEvent.click(terminal);
  expect(await screen.findByText(/Could not check this server/)).toBeVisible();
  infoOverrides.push(
    Promise.resolve(json({ capabilities: { terminal: "policy" } })),
  );
  fireEvent.click(screen.getByText("Retry capability check"));
  await waitFor(() =>
    expect(terminal).toHaveAttribute("aria-disabled", "true"),
  );
  await act(async () => stale.release());
  fireEvent.click(terminal);
  expect(
    await screen.findByText("This action is blocked by host policy."),
  ).toBeVisible();
});

test("an info response from the previous environment cannot enable terminal", async () => {
  const pending = deferred();
  infoOverrides.push(
    pending.promise.then(() =>
      json({ capabilities: { terminal: "available" } }),
    ),
  );
  history.replaceState(null, "", `/#/s/${SESSION}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByText(`prompt in ${SESSION}`);
  const terminal = await screen.findByTestId("chat-views-terminal");
  expect(terminal).toHaveAttribute("aria-disabled", "true");
  act(() =>
    setEnv({ mode: "remote", baseUrl: "https://different.invalid", token: "" }),
  );
  await act(async () => pending.release());
  expect(terminal).toHaveAttribute("aria-disabled", "true");
  act(() => setEnv({ mode: "local" }));
});

test("a same-target info refresh preserves an open terminal until the host denies it", async () => {
  infoOverrides.push(
    Promise.resolve(json({ capabilities: { terminal: "available" } })),
  );
  history.replaceState(null, "", `/#/s/${SESSION}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByText(`prompt in ${SESSION}`);
  const terminal = await screen.findByTestId("chat-views-terminal");
  await waitFor(() =>
    expect(terminal).not.toHaveAttribute("aria-disabled", "true"),
  );
  fireEvent.click(terminal);
  await screen.findByTestId("test-terminal-panel");
  const pending = deferred();
  infoOverrides.push(
    pending.promise.then(() =>
      json({ capabilities: { terminal: "available" } }),
    ),
  );
  await pushEvent("config_reloaded", {});
  expect(screen.getByTestId("test-terminal-panel")).toBeVisible();
  await act(async () => pending.release());
  expect(screen.getByTestId("test-terminal-panel")).toBeVisible();
  infoOverrides.push(
    Promise.resolve(json({ capabilities: { terminal: "policy" } })),
  );
  await pushEvent("config_reloaded", {});
  await waitFor(() =>
    expect(screen.queryByTestId("test-terminal-panel")).toBeNull(),
  );
});

test("a server without the info route keeps legacy workspace actions", async () => {
  gitWorkspace = true;
  infoMode = null;
  await mountHome();
  expect(screen.getByTestId("composer-worktree-checkbox")).toBeEnabled();
});

test("a requested worktree without a branch pick never silently falls back to the main checkout", async () => {
  gitWorkspace = true;
  document.cookie = "coddy_worktree=1; Path=/";
  worktreePolicy = "policy";
  await mountHome();
  expect(screen.getByTestId("composer-worktree-checkbox")).toBeChecked();
  expect(
    screen.getByTestId("composer-worktree-checkbox"),
  ).toHaveAccessibleDescription("This action is blocked by host policy.");
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "isolated change" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await settle();
  expect(posted).toHaveLength(0);
  expect(
    await screen.findByText(
      /This action is blocked by host policy\. The message was not sent\./,
    ),
  ).toBeVisible();
  expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(
    "isolated change",
  );
  fireEvent.click(screen.getByTestId("composer-worktree-checkbox"));
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(posted).toHaveLength(1));
});

test("a pending worktree branch is not sent after the target denies worktrees", async () => {
  gitWorkspace = true;
  document.cookie = "coddy_worktree=1; Path=/";
  worktreePolicy = "available";
  await mountHome();
  fireEvent.click(await screen.findByTestId("composer-branch-chip"));
  fireEvent.click(await screen.findByTestId("workspace-branch-row-feature"));
  worktreePolicy = "policy";
  await pushEvent("config_reloaded", {});
  await waitFor(() =>
    expect(
      screen.getByTestId("composer-worktree-checkbox").parentElement,
    ).toHaveAttribute("title", "This action is blocked by host policy."),
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "hello" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(
    await screen.findByText(/This action is blocked by host policy/),
  ).toBeVisible();
  expect(posted).toHaveLength(0);
  expect(
    fetchMock.mock.calls.filter(
      ([url, init]) =>
        String(url).endsWith("/workspace") &&
        JSON.stringify(init?.body).includes("feature"),
    ),
  ).toHaveLength(0);
  expect(document.cookie).toContain("coddy_worktree=1");
});

test("an explicit Ask first under a bypass configuration rides in with the first message", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  await pickPermission("Accept edits");
  await pickPermission("Ask first");
  expect(await send("hello")).toBe("/permissions ask\nhello");
});

test("a pick of another mode rides in with the first message", async () => {
  // The chip's default reading aside: the first send already holds the id of
  // the session it creates, which is no reason to leave the pick behind.
  infoMode = null;
  await mountHome();
  await pickPermission("Accept edits");
  expect(await send("hello")).toBe("/permissions accept_edits\nhello");
});

test("a pick of the configured mode sends nothing extra", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  await pickPermission("Accept edits");
  await pickPermission("Bypass");
  expect(await send("hello")).toBe("hello");
});

test("a pick made while the server does not say its mode is sent", async () => {
  infoMode = null;
  await mountHome();
  // Nothing known: the chip keeps its default, and a pick of that very mode is
  // still sent, because the server may be configured with another one.
  expect(permissionChip()).toHaveTextContent("Ask first");
  await pickPermission("Accept edits");
  await pickPermission("Ask first");
  expect(await send("hello")).toBe("/permissions ask\nhello");
});

test("a configuration reload moves the start screen's chip, never a pick", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));

  const before = infoReads();
  infoMode = "accept_edits";
  await pushEvent("config_reloaded", {
    object: "coddy.config_reloaded",
    at: "2026-10-08T00:00:00Z",
  });
  await waitFor(() => expect(infoReads()).toBeGreaterThan(before));
  await waitFor(() =>
    expect(permissionChip()).toHaveTextContent("Accept edits"),
  );

  // A pick stays what the operator chose across the next reload, and it is
  // compared with the mode the server has now.
  await pickPermission("Bypass");
  infoMode = "bypass";
  const again = infoReads();
  await pushEvent("config_reloaded", {
    object: "coddy.config_reloaded",
    at: "2026-10-08T00:00:01Z",
  });
  await waitFor(() => expect(infoReads()).toBeGreaterThan(again));
  await settle();
  expect(permissionChip()).toHaveTextContent("Bypass");
  expect(await send("hello")).toBe("hello");
});

test("a session switched elsewhere moves the start screen's chip, never a pick", async () => {
  // A new session starts in the mode chosen last on any surface (#512): every
  // settings snapshot names it, whichever session it is about.
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  const snapshot = (v: number, configured: string) => ({
    sessionId: "sess_elsewhere",
    settings: {
      sessionId: "sess_elsewhere",
      version: v,
      model: MODEL,
      reasoning: "",
      reasoningChoices: [],
      mode: "agent",
      permissionMode: configured,
      configuredPermissionMode: configured,
      overrides: [],
    },
    notice: "",
    source: "api",
  });
  await pushEvent("session_settings", snapshot(500, "accept_edits"));
  await waitFor(() =>
    expect(permissionChip()).toHaveTextContent("Accept edits"),
  );
  // An older snapshot does not move it back.
  await pushEvent("session_settings", snapshot(400, "ask"));
  await settle();
  expect(permissionChip()).toHaveTextContent("Accept edits");
  expect(await send("hello")).toBe("hello");
});

test("a new chat after a session starts from the mode configured now", async () => {
  infoMode = "ask";
  sessionConfiguredMode = "ask";
  history.replaceState(null, "", `/#/s/${SESSION}`);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByText(`prompt in ${SESSION}`);
  await settle();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Ask first"));

  // The configuration moved to bypass while the session was on screen: its
  // snapshot, read before, still names ask as the configured mode.
  const before = infoReads();
  infoMode = "bypass";
  await pushEvent("config_reloaded", {
    object: "coddy.config_reloaded",
    at: "2026-10-08T00:00:00Z",
  });
  await waitFor(() => expect(infoReads()).toBeGreaterThan(before));
  await settle();
  // The session keeps its own mode.
  expect(permissionChip()).toHaveTextContent("Ask first");

  fireEvent.click(screen.getByTestId("nav-new-chat"));
  await settle();
  expect(permissionChip()).toHaveTextContent("Bypass");
  expect(await send("hello")).toBe("hello");
});

test("a first message the server never took keeps the pick for the next try", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  await pickPermission("Ask first");

  failNextPost = true;
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "hello" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  // The prompt comes back to the composer (Recoverable composer sends).
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(
      "hello",
    ),
  );
  await settle();
  expect(permissionChip()).toHaveTextContent("Ask first");

  posted = [];
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(posted.length).toBeGreaterThan(0));
  expect(posted[0]!.input).toBe("/permissions ask\nhello");
});

test("a first message sent before the server names its mode carries the mode the chip shows", async () => {
  // A server that does not say (an older one, a read that failed): the chip
  // reads Ask first, and the first turn has to run under what it read rather
  // than under whatever the configuration holds.
  infoMode = null;
  await mountHome();
  expect(permissionChip()).toHaveTextContent("Ask first");
  expect(await send("hello")).toBe("/permissions ask\nhello");
});

test("the next message of the chat carries no pick", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  await pickPermission("Ask first");
  expect(await send("hello")).toBe("/permissions ask\nhello");
  await settle();
  // The server took the pick with the first message; a second copy would
  // undo any later change of the session's mode.
  expect(await send("and then")).toBe("and then");
});

test("a first message sent while the mode is read again waits for the answer", async () => {
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  // The configuration moved to ask; its read is held while the operator sends.
  const info = deferred();
  holdInfo = info.promise;
  infoMode = "ask";
  const before = infoReads();
  await pushEvent("config_reloaded", {
    object: "coddy.config_reloaded",
    at: "2026-10-08T00:00:00Z",
  });
  await waitFor(() => expect(infoReads()).toBeGreaterThan(before));
  posted = [];
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "hello" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await settle();
  info.release();
  holdInfo = null;
  await waitFor(() => expect(posted.length).toBeGreaterThan(0));
  // The stale Bypass on the chip is not pinned to the new session.
  expect(posted[0]!.input).toBe("hello");
});

test("a pick made while the first send applies its folder rides in with it", async () => {
  writeLastWorkspaceDir("/projects/app");
  await mountHome();
  await waitFor(() => expect(permissionChip()).toHaveTextContent("Bypass"));
  const workspace = deferred();
  holdWorkspace = workspace.promise;
  posted = [];
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "hello" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await settle();
  expect(
    fetchMock.mock.calls.some((c) => String(c[0]).endsWith("/workspace")),
  ).toBe(true);
  // The folder is still being applied: the session the send creates exists
  // only in the page so far.
  await pickPermission("Ask first");
  workspace.release();
  holdWorkspace = null;
  await waitFor(() => expect(posted.length).toBeGreaterThan(0));
  expect(posted[0]!.input).toBe("/permissions ask\nhello");
});
