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
import { resetDashboardConfigForTests } from "./dashboard/config";
import { initLocale } from "./i18n/i18n";
import { resetSettingsConfigForTests } from "./settings/settingsConfigStore";

// The mounted chat exposes its draft to verify that closing the dock preserves it.
vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    draft?: string;
    onDraftChange?: (value: string) => void;
  }) => (
    <>
      <div data-testid="chat-screen-stub" />
      <output data-testid="chat-draft">{props.draft || ""}</output>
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

const SID = "sess_a";
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const heldStream = () =>
  new Response(new ReadableStream<Uint8Array>({ start: () => {} }), {
    headers: { "Content-Type": "text/event-stream" },
  });

const dashboardSchema = {
  type: "object",
  properties: {
    enable: { type: "boolean", default: true },
    idle_window_hours: { type: "integer" },
    show_provider_limits: { type: "boolean", default: true },
    refresh_interval_seconds: { type: "integer", maximum: 3600 },
  },
};
let config: {
  dashboard?: {
    enable?: boolean;
    show_provider_limits?: boolean;
    refresh_interval_seconds?: number;
  };
};
let configRead: Promise<void> | undefined;

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path === "/coddy/events") return heldStream();
    if (path === "/v1/models")
      return json({
        data: [{ id: "demo/local", owned_by: "openai" }],
      });
    if (path.startsWith("/coddy/dashboard"))
      return json({
        activeCount: 1,
        sessions: [{ id: SID, title: "A chat", status: "idle" }],
      });
    if (path.startsWith("/coddy/sessions?"))
      return json({ sessions: [{ id: SID, title: "A chat" }] });
    if (path.startsWith(`/coddy/sessions/${SID}/messages`))
      return json({ session_id: SID, messages: [] });
    if (path === "/coddy/config/schema")
      return json({
        type: "object",
        properties: { dashboard: dashboardSchema },
      });
    if (path === "/coddy/config/validate") return json({ ok: true });
    if (path === "/coddy/config") {
      if (init?.method === "PUT") {
        config = JSON.parse(String(init.body));
        return json({ ok: true });
      }
      await configRead;
      return json(config);
    }
    if (path.startsWith("/coddy/slash-commands")) return json({ items: [] });
    if (path === `/coddy/sessions/${SID}` && init?.method === "PATCH")
      return json({ id: SID, archived: true });
    return json({}, 404);
  },
);

beforeEach(() => {
  initLocale("en");
  localStorage.clear();
  config = {};
  configRead = undefined;
  resetDashboardConfigForTests();
  resetSettingsConfigForTests();
  history.replaceState(null, "", `/#/s/${SID}`);
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  history.replaceState(null, "", "/");
});

test("dashboard is a dock over the current chat", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  fireEvent.click(screen.getByTestId("type-in-chat"));
  fireEvent.click(await screen.findByTestId("nav-dashboard"));
  const board = await screen.findByTestId("dashboard-view");
  expect(
    board.closest(".docs-dock-cluster.dashboard-dock-cluster"),
  ).not.toBeNull();
  expect(screen.getByTestId("chat-screen-stub")).toBeTruthy();
  expect(screen.getByTestId("chat-draft").textContent).toBe(
    "the chat's own draft",
  );
  expect(screen.queryByTestId("dashboard-new-chat")).toBeNull();
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
  expect(screen.getByTestId("chat-draft").textContent).toBe(
    "the chat's own draft",
  );
});

test("the shell backdrop closes the dashboard and returns to the chat", async () => {
  const { container } = render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("chat-screen-stub");
  fireEvent.click(await screen.findByTestId("nav-dashboard"));
  await screen.findByTestId("dashboard-view");
  const backdrop = container.querySelector(".backdrop.is-open");
  expect(backdrop).not.toBeNull();
  fireEvent.click(backdrop!);
  await waitFor(() => expect(window.location.hash).toBe(`#/s/${SID}`));
});

test("closing a directly opened dashboard returns home", async () => {
  history.replaceState(null, "", "/#/dashboard");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("dashboard-view");
  fireEvent.keyDown(document.body, { key: "Escape" });
  await waitFor(() => expect(window.location.hash).toBe("#/"));
});

// Settings is lazy-loaded and may still be compiling on a busy runner.
const findDashboardSwitch = () =>
  screen.findByRole(
    "switch",
    { name: "Show the dashboard" },
    { timeout: 5000 },
  );

test("the disabled direct route waits for config and opens the Dashboard settings", async () => {
  let releaseConfig!: () => void;
  config = { dashboard: { enable: false } };
  configRead = new Promise((resolve) => {
    releaseConfig = resolve;
  });
  history.replaceState(null, "", "/#/dashboard");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await screen.findByTestId("dashboard-view");
  releaseConfig();
  await screen.findByTestId("dashboard-disabled");
  expect(
    fetchMock.mock.calls.some(([url]) =>
      String(url).startsWith("/coddy/dashboard"),
    ),
  ).toBe(false);
  expect(screen.queryByTestId("nav-dashboard")).not.toBeInTheDocument();
  fireEvent.click(screen.getByTestId("dashboard-open-settings"));
  await findDashboardSwitch();
  expect(window.location.hash).toBe("#/settings/dashboard");
  const tab = screen.getByTestId("settings-tab-dashboard");
  expect(tab).toHaveAttribute("aria-current", "page");
  expect(
    screen.getByRole("link", { name: "Open help for this panel" }),
  ).toHaveAttribute("href", "#/docs/surfaces/dashboard#settings");
});

test("saving Dashboard settings rereads config and updates the rail and board", async () => {
  history.replaceState(null, "", "/#/settings/dashboard");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  const enabled = await findDashboardSwitch();
  const limits = screen.getByRole("switch", { name: "Show provider limits" });
  const interval = screen.getByRole("spinbutton", {
    name: "Refresh interval (seconds)",
  });
  expect(limits).toBeChecked();
  fireEvent.click(limits);
  fireEvent.change(interval, { target: { value: "30" } });
  fireEvent.click(enabled);
  fireEvent.click(screen.getByTestId("settings-save"));
  await waitFor(() =>
    expect(config.dashboard).toMatchObject({
      enable: false,
      show_provider_limits: false,
      refresh_interval_seconds: 30,
    }),
  );
  await waitFor(() =>
    expect(screen.queryByTestId("nav-dashboard")).not.toBeInTheDocument(),
  );

  fireEvent.click(enabled);
  fireEvent.click(screen.getByTestId("settings-save"));
  const dashboardItem = await screen.findByTestId("nav-dashboard");
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  fireEvent.click(dashboardItem);
  await screen.findByTestId("dashboard-card");
  expect(
    screen.queryByRole("region", { name: "Provider limits" }),
  ).not.toBeInTheDocument();
  const boardReads = () =>
    fetchMock.mock.calls.filter(([url]) =>
      String(url).startsWith("/coddy/dashboard"),
    ).length;
  expect(boardReads()).toBe(1);
  await act(() => vi.advanceTimersByTimeAsync(29_999));
  expect(boardReads()).toBe(1);
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(boardReads()).toBe(2);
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
