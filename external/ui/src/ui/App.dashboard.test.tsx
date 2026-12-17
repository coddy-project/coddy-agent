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
    if (path === "/coddy/config") return json({});
    if (path.startsWith("/coddy/slash-commands")) return json({ items: [] });
    if (path === `/coddy/sessions/${SID}` && init?.method === "PATCH")
      return json({ id: SID, archived: true });
    return json({}, 404);
  },
);

beforeEach(() => {
  initLocale("en");
  localStorage.clear();
  history.replaceState(null, "", `/#/s/${SID}`);
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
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
