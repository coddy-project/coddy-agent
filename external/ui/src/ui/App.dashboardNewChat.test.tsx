import React from "react";
import {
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
  readLastWorkspaceDir,
} from "./chat/workspaceCookies";

/**
 * The board's new-chat dialog starts a chat of its own, even when a
 * conversation is open under the board: a folder picked in it belongs to the
 * new chat, never to the chat the operator came from.
 */

// The chat the board opened over: stubbed, but it shows and writes the draft of
// its own composer, which is what the command tests compare against.
vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    draft?: string;
    onDraftChange?: (value: string) => void;
    workspaceCtx?: { path?: string } | null;
  }) => (
    <>
      <div data-testid="chat-screen-stub" />
      <output data-testid="chat-draft">{props.draft || ""}</output>
      <output data-testid="chat-workspace">
        {props.workspaceCtx?.path || ""}
      </output>
      <button
        type="button"
        data-testid="type-in-chat"
        onClick={() => props.onDraftChange?.("the chat's own draft")}
      >
        type in the chat
      </button>
    </>
  ),
}));

// The leaf the dialog shares with the start screen: stubbed so the test can
// read what the dialog was given and press the picks the real chips would make.
vi.mock("./chat/HeroComposer", () => ({
  HeroComposer: (props: {
    value: string;
    onChange?: (value: string) => void;
    onSend?: (text: string, files?: File[]) => void;
    workspaceCtx?: { path?: string; branch?: string } | null;
    onWorkspacePickFolder?: (path: string) => void;
    llmModel?: string;
    llmReasoning?: string;
    mode?: string;
    permissionMode?: string;
    onLlmModelChange?: (id: string) => void;
    onLlmReasoningChange?: (level: string) => void;
    onModeChange?: (mode: string) => void;
    onPermissionModeChange?: (mode: string) => void;
    serviceTierControl?: {
      value?: string;
      onChange: (value: string) => void;
    };
    toolsetControl?: { value?: string; onChange: (value: string) => void };
    workspacePath?: string;
    onDocsCommand?: (arg: string) => void;
    onMCPCommand?: () => void;
  }) => (
    <>
      <output data-testid="new-chat-workspace">
        {props.workspaceCtx?.path || ""}
      </output>
      <output data-testid="new-chat-branch">
        {props.workspaceCtx?.branch || ""}
      </output>
      <output data-testid="new-chat-model">{props.llmModel || ""}</output>
      <output data-testid="new-chat-reasoning">
        {props.llmReasoning || ""}
      </output>
      <output data-testid="new-chat-mode">{props.mode || ""}</output>
      <output data-testid="new-chat-permission">
        {props.permissionMode || ""}
      </output>
      <output data-testid="new-chat-tier">
        {props.serviceTierControl?.value || ""}
      </output>
      <output data-testid="new-chat-toolset">
        {props.toolsetControl?.value || ""}
      </output>
      <output data-testid="new-chat-workspace-path">
        {props.workspacePath || ""}
      </output>
      <textarea
        aria-label="new chat text"
        data-testid="new-chat-text"
        value={props.value}
        onChange={(e) => props.onChange?.(e.target.value)}
      />
      <button
        type="button"
        data-testid="send-new-chat"
        onClick={() => props.onSend?.("hello from the board")}
      >
        send
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-folder"
        onClick={() => props.onWorkspacePickFolder?.("/projects/picked")}
      >
        pick folder
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-folder-second"
        onClick={() => props.onWorkspacePickFolder?.("/projects/second")}
      >
        pick second folder
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-model"
        onClick={() => props.onLlmModelChange?.("mid-model")}
      >
        pick model
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-default-toolset"
        onClick={() => props.toolsetControl?.onChange("default")}
      >
        pick default toolset
      </button>
      <button
        type="button"
        data-testid="open-new-chat-docs"
        onClick={() => props.onDocsCommand?.("")}
      >
        docs
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-reasoning"
        onClick={() => props.onLlmReasoningChange?.("high")}
      >
        pick level
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-mode"
        onClick={() => props.onModeChange?.("plan")}
      >
        pick mode
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-permission"
        onClick={() => props.onPermissionModeChange?.("bypass")}
      >
        pick permission
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-tier"
        onClick={() => props.serviceTierControl?.onChange("priority")}
      >
        pick tier
      </button>
      <button
        type="button"
        data-testid="pick-new-chat-toolset"
        onClick={() => props.toolsetControl?.onChange("readonly")}
      >
        pick toolset
      </button>
      <button
        type="button"
        data-testid="open-new-chat-mcp"
        onClick={() => props.onMCPCommand?.()}
      >
        mcp
      </button>
    </>
  ),
}));

const SID = "sess_a";
const LOADING_SID = "sess_b";
const SESSION_WORKSPACE = "/projects/active";
// What the conversation under the board runs at: the board's dialog must
// neither show these nor write them back.
const CHAT_MODEL = "zeta-model";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const bodyOf = (init?: RequestInit) => {
  try {
    return JSON.parse(String((init as RequestInit)?.body ?? "{}"));
  } catch {
    return {};
  }
};

const heldStream = () =>
  new Response(new ReadableStream<Uint8Array>({ start: () => {} }), {
    headers: { "Content-Type": "text/event-stream" },
  });

/** A transcript read that never answers: the chat stays `sessionLoading`. */
const heldJson = () =>
  new Promise<Response>(() => {}) as unknown as Promise<Response>;

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path === "/coddy/events") return heldStream();
    if (path === "/v1/models")
      return json({
        data: [
          { id: "agent", owned_by: "coddy", profile: true },
          {
            id: "alpha-model",
            owned_by: "openai",
            reasoning_levels: ["low", "high"],
            reasoning_default: "low",
            service_tier_choices: ["default", "priority"],
          },
          {
            id: "zeta-model",
            owned_by: "openai",
            reasoning_levels: ["low", "high"],
            reasoning_default: "low",
            service_tier_choices: ["default", "priority"],
          },
          {
            id: "mid-model",
            owned_by: "openai",
            reasoning_levels: ["low", "high"],
            reasoning_default: "high",
            service_tier_choices: ["default", "priority"],
            toolset: "readonly",
          },
        ],
      });
    if (path === "/coddy/info")
      return json({ toolsets: ["default", "readonly"] });
    if (path.startsWith("/coddy/dashboard"))
      return json({
        activeCount: 1,
        sessions: [{ id: SID, title: "A chat", status: "idle" }],
      });
    if (path.startsWith("/coddy/sessions?"))
      return json({ sessions: [{ id: SID, title: "A chat" }] });
    if (path.startsWith(`/coddy/sessions/${LOADING_SID}/messages`))
      return heldJson();
    if (path.startsWith(`/coddy/sessions/${SID}/messages`))
      return json({
        session_id: SID,
        messages: [],
        settings: {
          sessionId: SID,
          version: 3,
          model: CHAT_MODEL,
          reasoning: "high",
          mode: "plan",
          permissionMode: "bypass",
          configuredPermissionMode: "ask",
          toolset: "readonly",
          toolsetChoices: ["default", "readonly"],
          serviceTier: "priority",
          serviceTierChoices: ["default", "priority"],
        },
      });
    if (path.startsWith("/coddy/workspace/context?path=")) {
      const picked = decodeURIComponent(
        path.slice("/coddy/workspace/context?path=".length),
      );
      return json({
        path: picked,
        name: picked.split("/").at(-1),
        is_git_repo: true,
        branch: picked === "/projects/second" ? "release" : "main",
      });
    }
    if (path === "/coddy/workspace/context") {
      const sid = new Headers(init?.headers).get("X-Coddy-Session-ID");
      const where = sid ? SESSION_WORKSPACE : "/projects/default";
      return json({
        path: where,
        name: where.split("/").at(-1),
        is_git_repo: true,
        branch: "main",
      });
    }
    if (path === "/coddy/config") return json({});
    if (path.startsWith("/coddy/slash-commands")) return json({ items: [] });
    if (path.startsWith(`/coddy/sessions/${SID}/workspace`))
      return json({ path: "/projects/moved" });
    if (
      /^\/coddy\/sessions\/[^/]+\/workspace$/.test(path) &&
      (init?.method ?? "") === "POST"
    ) {
      const picked = (bodyOf(init) as { path?: string })?.path ?? "";
      return json({
        path: picked,
        name: picked.split("/").at(-1),
        is_git_repo: true,
        branch: "main",
      });
    }
    if (path === `/coddy/sessions/${SID}` && (init?.method ?? "") === "PATCH")
      return json({
        id: SID,
        archived: (bodyOf(init) as { archived?: boolean })?.archived ?? true,
      });
    if (path.startsWith("/coddy/describe"))
      return json({ short: "A name", tags: [] });
    return json({}, 404);
  },
);

/** Every cookie a dialog control can write: a test starts with none of them. */
const CONTROL_COOKIES = [
  CODDY_WORKSPACE_DIR_COOKIE,
  "coddy_worktree",
  "coddy_llm_model",
  "coddy_llm_reasoning",
  "coddy_chat_mode",
  "coddy_service_tier",
];
const clearControlCookies = () => {
  for (const name of CONTROL_COOKIES) {
    document.cookie = `${name}=; Path=/; Max-Age=0`;
  }
};

// The default transport, so a test that defers one route cannot leave its own
// implementation behind for the tests that follow.
const defaultFetchImpl = fetchMock.getMockImplementation()!;

beforeEach(() => {
  clearControlCookies();
  fetchMock.mockImplementation(defaultFetchImpl);
  initLocale("en");
  localStorage.clear();
  history.replaceState(null, "", `/#/s/${SID}`);
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  clearControlCookies();
  history.replaceState(null, "", "/");
});

test("a folder picked in the board's new-chat dialog belongs to the new chat, not the open one", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");

  history.replaceState(null, "", "/#/dashboard");
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await screen.findByTestId("dashboard-view", {}, { timeout: 5000 });

  fireEvent.click(await screen.findByTestId("dashboard-new-chat"));
  await screen.findByTestId("dashboard-new-chat-dialog");
  fireEvent.click(await screen.findByTestId("pick-new-chat-folder"));

  // The pick is the new chat's, so the open conversation is never moved...
  expect(
    fetchMock.mock.calls.some(
      ([input, init]) =>
        String(input) === `/coddy/sessions/${SID}/workspace` &&
        (init as RequestInit | undefined)?.method === "POST",
    ),
  ).toBe(false);
  // ... and it is remembered for the next start.
  expect(readLastWorkspaceDir()).toBe("/projects/picked");
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-workspace").textContent).toBe(
      "/projects/picked",
    ),
  );

  // Going back to the chat it was opened over, that conversation still names its
  // own folder in its plate: the pick never passed through the page's shared
  // pending-workspace state, whose answer the chat under the board would show.
  // Once for the dialog, once for the board.
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-new-chat-dialog")).toBeNull(),
  );
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-view")).toBeNull(),
  );
  expect(screen.getByTestId("chat-workspace").textContent).toBe(
    SESSION_WORKSPACE,
  );
});

test("a folder switch in the board's new-chat dialog brings that folder's branch", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");

  history.replaceState(null, "", "/#/dashboard");
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await screen.findByTestId("dashboard-view", {}, { timeout: 5000 });

  fireEvent.click(await screen.findByTestId("dashboard-new-chat"));
  await screen.findByTestId("dashboard-new-chat-dialog");

  fireEvent.click(await screen.findByTestId("pick-new-chat-folder"));
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-workspace").textContent).toBe(
      "/projects/picked",
    ),
  );
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-branch").textContent).toBe("main"),
  );

  // The branch of the folder picked before belongs to that folder: the plate
  // shows the branch the new folder is on, not the one left behind.
  fireEvent.click(await screen.findByTestId("pick-new-chat-folder-second"));
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-workspace").textContent).toBe(
      "/projects/second",
    ),
  );
  expect(screen.getByTestId("new-chat-branch").textContent).toBe("release");
});

test("Escape drops the board's selection first and closes the board next", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  history.replaceState(null, "", "/#/dashboard");
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await screen.findByTestId("dashboard-view", {}, { timeout: 5000 });

  fireEvent.click(await screen.findByTestId("dashboard-card"), {
    ctrlKey: true,
  });
  expect(await screen.findByTestId("dashboard-selection")).toBeTruthy();

  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-selection")).toBeNull(),
  );
  expect(screen.getByTestId("dashboard-view")).toBeTruthy();

  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-view")).toBeNull(),
  );
  expect(window.location.hash).toBe(`#/s/${SID}`);
});

/** Opens the board over the chat in the address and its new-chat dialog. */
async function openDialog() {
  history.replaceState(null, "", "/#/dashboard");
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await screen.findByTestId("dashboard-view", {}, { timeout: 5000 });
  fireEvent.click(await screen.findByTestId("dashboard-new-chat"));
  await screen.findByTestId("dashboard-new-chat-dialog");
}

/** Any write that would change the conversation under the board. Reading the
 *  chat marks it active, which is a write of its own and not what this is about. */
const writesToOpenChat = () =>
  fetchMock.mock.calls.filter(([input, init]) => {
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    const body = String((init as RequestInit | undefined)?.body ?? "");
    return (
      // The exact session: a new chat's id starts with "sess_" too, and one of
      // them can begin with the very letters of this id.
      new RegExp(`^/coddy/sessions/${SID}($|[/?])`).test(String(input)) &&
      method !== "GET" &&
      !body.includes("markActivityRead")
    );
  });

test("the dialog opens on the browser's defaults, not on the chat under the board", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  // The conversation the board opens over runs at its own settings.
  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(([input]) =>
        String(input).startsWith(`/coddy/sessions/${SID}/messages`),
      ),
    ).toBe(true),
  );

  await openDialog();

  // A new chat begins from the defaults - the alphabetically first backend,
  // with no model cookie written - never from the chat that happens to be open.
  expect(screen.getByTestId("new-chat-model").textContent).toBe("alpha-model");
});

test("a control in the dialog writes the browser's default and never the open chat", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  await openDialog();

  fireEvent.click(await screen.findByTestId("pick-new-chat-model"));
  fireEvent.click(screen.getByTestId("pick-new-chat-reasoning"));
  fireEvent.click(screen.getByTestId("pick-new-chat-mode"));
  fireEvent.click(screen.getByTestId("pick-new-chat-permission"));
  fireEvent.click(screen.getByTestId("pick-new-chat-tier"));
  fireEvent.click(screen.getByTestId("pick-new-chat-toolset"));

  // The dialog moved its own picker, so the choice is its composer's. The pick
  // is deliberately a model the conversation under the board does not run at.
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-model").textContent).toBe("mid-model"),
  );
  // And the conversation under the board took no write at all.
  expect(writesToOpenChat()).toEqual([]);
});

test("a send from the dialog goes out while the chat under it is loading, on a session of its own", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");

  // Another conversation opens and its transcript never answers: the page is
  // loading a chat the board's dialog has nothing to do with.
  history.replaceState(null, "", `#/s/${LOADING_SID}`);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await openDialog();

  fireEvent.change(screen.getByTestId("new-chat-text"), {
    target: { value: "hello from the board" },
  });
  fireEvent.click(screen.getByTestId("send-new-chat"));

  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(([input]) => String(input) === "/v1/responses"),
    ).toBe(true),
  );
  const [, init] = fetchMock.mock.calls.find(
    ([input]) => String(input) === "/v1/responses",
  )!;
  const sent = new Headers((init as RequestInit).headers);
  const sid = sent.get("X-Coddy-Session-ID") || "";
  // The send carries the new chat's id, not the loading one, not the old one.
  expect(sid).not.toBe("");
  expect(sid).not.toBe(SID);
  expect(sid).not.toBe(LOADING_SID);
  expect(writesToOpenChat()).toEqual([]);
});

test("a command in the dialog clears the dialog's draft and leaves the chat's alone", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  // The conversation under the board has a draft of its own.
  fireEvent.click(await screen.findByTestId("type-in-chat"));
  expect(screen.getByTestId("chat-draft").textContent).toBe(
    "the chat's own draft",
  );

  await openDialog();
  fireEvent.change(screen.getByTestId("new-chat-text"), {
    target: { value: "a draft typed on the board" },
  });

  // Both commands run in the dialog: they take the dialog's text with them, and
  // never the draft of the conversation the board sits over. The command opens
  // another screen over the chat, so the chat's own draft is read after coming
  // back to it.
  const chatDraft = () => {
    history.replaceState(null, "", `#/s/${SID}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    return screen.getByTestId("chat-draft").textContent;
  };
  for (const button of ["open-new-chat-mcp", "open-new-chat-docs"]) {
    fireEvent.click(screen.getByTestId(button));
    await waitFor(() => screen.getByTestId("chat-draft"));
    expect(chatDraft()).toBe("the chat's own draft");
    await openDialog();
    expect(screen.getByTestId("new-chat-text").textContent).toBe("");
  }
  expect(writesToOpenChat()).toEqual([]);
});

/** Defers one route until the test releases it. */
function deferred(routeMatch: (path: string) => boolean) {
  let release: (() => void) | null = null;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  return {
    gate,
    release: () => release?.(),
    matches: routeMatch,
  };
}

test("models that arrive after the board opened still reach the dialog", async () => {
  // The board is opened before /v1/models answers: reading the defaults once at
  // that moment would leave the dialog with no model at all.
  const models = deferred((p) => p === "/v1/models");
  const base = fetchMock.getMockImplementation()!;
  fetchMock.mockImplementation(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      if (models.matches(String(input))) {
        await models.gate;
        return json({
          data: [
            {
              id: "alpha-model",
              owned_by: "openai",
              reasoning_levels: ["low", "high"],
              reasoning_default: "high",
            },
            { id: "zeta-model", owned_by: "openai" },
          ],
        });
      }
      return base(input, init);
    },
  );

  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  await openDialog();
  models.release();

  await waitFor(() =>
    expect(screen.getByTestId("new-chat-model").textContent).toBe(
      "alpha-model",
    ),
  );
  // The level is the one the row that arrived names as the model's own.
  expect(screen.getByTestId("new-chat-reasoning").textContent).toBe("high");
});

test("opening the dialog again starts the selectors over", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  await openDialog();
  fireEvent.click(await screen.findByTestId("pick-new-chat-permission"));
  fireEvent.click(screen.getByTestId("pick-new-chat-toolset"));
  fireEvent.click(screen.getByTestId("pick-new-chat-folder"));
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-permission").textContent).toBe(
      "bypass",
    ),
  );
  expect(screen.getByTestId("new-chat-toolset").textContent).toBe("readonly");

  // Close it, then ask the board for a chat again.
  fireEvent.click(
    screen.getByRole("button", { name: /Close the new chat dialog/ }),
  );
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-new-chat-dialog")).toBeNull(),
  );
  await openDialog();

  // The next chat starts over: the mode and the toolset are not the last
  // dialog's, and the branch choice of its workspace is gone with them.
  expect(screen.getByTestId("new-chat-permission").textContent).toBe("ask");
  expect(screen.getByTestId("new-chat-toolset").textContent).toBe("default");
  // A model picked in the dialog stays the browser's default for the next chat -
  // that is what the start screen does with the same cookie.
  expect(screen.getByTestId("new-chat-model").textContent).toBe("alpha-model");
});

const callsTo = (match: (path: string) => boolean, method?: string) =>
  fetchMock.mock.calls.filter(([input, init]) => {
    if (!match(String(input))) return false;
    return !method || (init as RequestInit | undefined)?.method === method;
  });

test("the send from the dialog carries the dialog's own choices", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  await openDialog();

  fireEvent.click(await screen.findByTestId("pick-new-chat-model"));
  fireEvent.click(screen.getByTestId("pick-new-chat-mode"));
  fireEvent.click(screen.getByTestId("pick-new-chat-permission"));
  fireEvent.click(screen.getByTestId("pick-new-chat-tier"));
  fireEvent.click(screen.getByTestId("pick-new-chat-default-toolset"));
  fireEvent.click(screen.getByTestId("pick-new-chat-folder"));
  // The plate is scoped to the pick at once, before its preview has answered.
  await waitFor(() =>
    expect(screen.getByTestId("new-chat-workspace-path").textContent).toBe(
      "/projects/picked",
    ),
  );
  fireEvent.click(screen.getByTestId("send-new-chat"));

  await waitFor(() =>
    expect(
      callsTo((p) => p === "/v1/responses", "POST").length,
    ).toBeGreaterThan(0),
  );
  const [, init] = callsTo((p) => p === "/v1/responses", "POST")[0]!;
  const headers = new Headers((init as RequestInit).headers);
  const newSid = headers.get("X-Coddy-Session-ID") || "";
  expect(newSid).not.toBe(SID);
  const body = bodyOf(init as RequestInit) as {
    model: string;
    input: string;
    metadata: Record<string, unknown>;
  };
  // Every one of these is the dialog's pick, not the open chat's setting.
  expect(body.model).toBe("plan");
  expect(body.metadata.model).toBe("mid-model");
  expect(body.metadata.service_tier).toBe("priority");
  // "default" chosen by hand is a choice of its own, so it travels.
  expect(body.metadata.toolset).toBe("default");
  // A permission picked for the new chat rides in as the command.
  expect(body.input.startsWith("/permissions bypass\n")).toBe(true);

  // The folder picked in the dialog is applied to the chat being created, and
  // never to the conversation the board sits over.
  const workspacePosts = callsTo(
    (p) => /\/coddy\/sessions\/[^/]+\/workspace$/.test(p),
    "POST",
  );
  expect(
    workspacePosts.some(
      ([input, winit]) =>
        String(input) === `/coddy/sessions/${newSid}/workspace` &&
        (bodyOf(winit as RequestInit) as { path?: string }).path ===
          "/projects/picked",
    ),
  ).toBe(true);
  expect(
    workspacePosts.some(([input]) =>
      String(input).startsWith(`/coddy/sessions/${SID}`),
    ),
  ).toBe(false);

  // The name of the new chat is described with the dialog's model, not the
  // model of the conversation under the board.
  await waitFor(() =>
    expect(
      callsTo((p) => p.startsWith("/coddy/describe"), "POST").length,
    ).toBeGreaterThan(0),
  );
  const describeCall = callsTo(
    (p) => p.startsWith("/coddy/describe"),
    "POST",
  )[0];
  const describeBody = bodyOf(describeCall?.[1] as RequestInit) as {
    model?: string;
  };
  expect(describeBody.model).toBe("mid-model");
});

/** Opens the board the way the rail does, so the way back is remembered. */
async function openBoardFromRail() {
  fireEvent.click(await screen.findByTestId("nav-dashboard"));
  await screen.findByTestId("dashboard-view", {}, { timeout: 5000 });
}

test("closing the board after archiving its chat goes to the start screen", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  await openBoardFromRail();
  expect(window.location.hash).toBe("#/dashboard");

  // Archive the very conversation the board was opened from.
  fireEvent.contextMenu(
    await screen.findByRole("button", { name: "Open session A chat" }),
    { clientX: 40, clientY: 50 },
  );
  fireEvent.click(screen.getByTestId("dashboard-menu-archive-sess_a"));
  const dialog = await screen.findByTestId("app-confirm-dialog");
  await waitFor(async () => {
    fireEvent.click(withinConfirmArchive(dialog));
  });
  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(
        ([input, init]) =>
          String(input) === `/coddy/sessions/${SID}` &&
          (init as RequestInit)?.method === "PATCH",
      ),
    ).toBe(true),
  );

  // Closing the board must not lead back into the archive it just put away.
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() => expect(window.location.hash).toBe("#/"));
});

function withinConfirmArchive(dialog: HTMLElement) {
  return Array.from(dialog.querySelectorAll("button")).find((b) =>
    /Archive/.test(b.textContent || ""),
  )!;
}

/**
 * Holds /v1/responses until the test releases it. `settled` says the answer was
 * handed back, so a test that proves nothing moved waits for the send's own tail
 * rather than for a guessed pause.
 */
function holdResponses() {
  let release: (() => void) | null = null;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let settled = false;
  const base = fetchMock.getMockImplementation()!;
  fetchMock.mockImplementation(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/v1/responses") {
        await gate;
        settled = true;
        return new Response("", {
          headers: { "Content-Type": "text/event-stream" },
        });
      }
      return base(input, init);
    },
  );
  return { release: () => release?.(), settled: () => settled };
}

/** Waits for the held answer and lets the send's continuation run out. */
async function settleSend(held: { settled: () => boolean }) {
  await waitFor(() => expect(held.settled()).toBe(true));
  await new Promise((resolve) => setTimeout(resolve, 30));
}

async function sendFromDialogAndHold() {
  await openDialog();
  fireEvent.click(screen.getByTestId("send-new-chat"));
  // The send is under way: the POST is out and has not been answered.
  await waitFor(() =>
    expect(
      callsTo((p) => p === "/v1/responses", "POST").length,
    ).toBeGreaterThan(0),
  );
}

test("closing the board before the answer opens the chat the send created", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  const held = holdResponses();
  await sendFromDialogAndHold();

  // The reader only closed the board, back to the chat it was opened over: that
  // is no choice of a place, so the new chat opens when the server takes it.
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() =>
    expect(screen.queryByTestId("dashboard-view")).toBeNull(),
  );
  held.release();

  await waitFor(() => {
    const hash = window.location.hash;
    expect(hash.startsWith("#/s/")).toBe(true);
    expect(hash).not.toBe(`#/s/${SID}`);
  });
});

test("a place the operator chose after the send is not taken away", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  const held = holdResponses();
  await sendFromDialogAndHold();

  // They went to the settings while the send was out: the answer must not
  // close the screen they opened.
  history.replaceState(null, "", "/#/settings");
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await waitFor(() => expect(window.location.hash).toBe("#/settings"));
  held.release();
  await settleSend(held);
  expect(window.location.hash).toBe("#/settings");
});

test("another chat opened while the send was out stays open", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  const held = holdResponses();
  await sendFromDialogAndHold();

  // The reader chose a conversation of their own before the answer came: the
  // board's send must not move them out of it.
  history.replaceState(null, "", `#/s/${LOADING_SID}`);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  held.release();
  await settleSend(held);
  expect(window.location.hash).toBe(`#/s/${LOADING_SID}`);
});
