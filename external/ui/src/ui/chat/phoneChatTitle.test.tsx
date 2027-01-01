import type { BackgroundTask } from "../tasks/types";
import { NavRail } from "../nav/NavRail";
import { PhoneChatToolsProvider } from "../nav/phoneChatTools";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { onOpenCanvas } from "../canvas/canvasBus";
import * as breakpoints from "../shellBreakpoint";
import { ChatScreen } from "./ChatScreen";
import { CapabilitiesContext, capabilitiesOfInfo } from "../capabilities";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.cookie = "coddy_phone_title_hidden=; Path=/; Max-Age=0";
  delete document.documentElement.dataset.telegramMiniApp;
});

const browse = vi.fn();
const retryTerminal = vi.fn();
const plain = {
  path: "/demo",
  name: "demo",
  is_git_repo: false,
  is_worktree: false,
};
function chat(
  sessionId = "sess_phone",
  loadingFile = false,
  tasks: BackgroundTask[] = [],
) {
  return (
    <ChatScreen
      title="Checklist"
      sessionId={sessionId}
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      workspaceLocked={!!sessionId}
      filesOpen={loadingFile}
      sessionLoading={loadingFile}
      workspaceCtx={sessionId ? plain : null}
      onWorkspacePickFolder={() => {}}
      onOpenFiles={browse}
      onOpenTerminal={() => {}}
      onRetryTerminalCapabilities={retryTerminal}
      backgroundTasks={tasks}
      onOpenBackgroundTasks={() => {}}
      items={
        sessionId && !loadingFile
          ? [{ type: "user_message", id: "1", content: "Check the layout" }]
          : []
      }
      draft="Keep this draft"
      tokenUsage={null}
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
    />
  );
}

test("the phone opens the chat canvas on demand without replacing the draft", async () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  const read = vi.fn(() =>
    Response.json({ session_id: "sess_phone", file: "notes.canvas" }),
  );
  vi.stubGlobal("fetch", async (url: string) =>
    String(url).endsWith("/canvas") ? read() : Response.json({ items: [] }),
  );
  const opened = vi.fn();
  const off = onOpenCanvas(opened);
  try {
    vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
    render(app("sess_phone"));
    expect(screen.queryByTestId("chat-views-canvas")).toBeNull();
    fireEvent.click(screen.getByTestId("nav-more"));
    expect(read).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("menuitem", { name: "Open chat canvas" }));
    await waitFor(() =>
      expect(opened).toHaveBeenCalledWith("notes.canvas", ""),
    );
    expect(read).toHaveBeenCalledOnce();
    expect(screen.getByDisplayValue("Keep this draft")).toBeInTheDocument();
  } finally {
    off();
  }
});

test("phone More follows the target terminal capability and explains a denial", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  const { rerender } = render(
    <CapabilitiesContext.Provider
      value={{ status: "ready", terminal: "available" }}
    >
      {app("sess_a")}
    </CapabilitiesContext.Provider>,
  );
  fireEvent.click(screen.getByTestId("nav-more"));
  expect(screen.getByTestId("nav-chat-terminal")).toBeVisible();
  for (const capabilities of [
    {},
    { terminal: "unknown" },
    { terminal: "future" },
  ]) {
    rerender(
      <CapabilitiesContext.Provider
        value={capabilitiesOfInfo({ capabilities })}
      >
        {app("sess_a")}
      </CapabilitiesContext.Provider>,
    );
    expect(screen.getByTestId("nav-chat-terminal")).not.toHaveAttribute(
      "aria-disabled",
      "true",
    );
  }
  rerender(
    <CapabilitiesContext.Provider
      value={{ status: "ready", terminal: "policy" }}
    >
      {app("sess_a")}
    </CapabilitiesContext.Provider>,
  );
  expect(screen.getByTestId("nav-chat-terminal")).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  expect(
    screen.getByText("This action is blocked by host policy."),
  ).toBeVisible();
  fireEvent.click(screen.getByTestId("nav-chat-terminal"));
  expect(screen.getByTestId("nav-chat-terminal")).toBeVisible();
  rerender(
    <CapabilitiesContext.Provider value={{ status: "failed" }}>
      {app("sess_a")}
    </CapabilitiesContext.Provider>,
  );
  expect(screen.getByText(/Could not check this server/)).toBeVisible();
  fireEvent.click(screen.getByTestId("nav-terminal-retry"));
  expect(retryTerminal).toHaveBeenCalled();
  rerender(
    <CapabilitiesContext.Provider value={{ status: "legacy" }}>
      {app("sess_a")}
    </CapabilitiesContext.Provider>,
  );
  expect(screen.queryByTestId("nav-chat-terminal")).toBeNull();
});

function app(id: string, tasks: BackgroundTask[] = []) {
  return (
    <PhoneChatToolsProvider>
      <NavRail
        onNewChat={() => {}}
        onOpenHistory={() => {}}
        historyOpen={false}
        onOpenScheduler={() => {}}
        schedulerOpen={false}
        schedulerActiveCount={2}
        onOpenSettings={() => {}}
        settingsOpen={false}
        canWidenRail={false}
        railLabelsWide={false}
        onToggleRailLabels={() => {}}
      />
      {chat(id, false, tasks)}
    </PhoneChatToolsProvider>
  );
}

test("the phone keeps Scheduler beside History from the start screen into a chat", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  const { rerender } = render(app(""));
  const scheduler = screen.getByTestId("nav-scheduler");
  expect(scheduler).toHaveAccessibleName("Scheduler jobs, 2 active runs");
  expect(document.documentElement.dataset.phoneChatScroll).toBeUndefined();
  fireEvent.click(screen.getByTestId("nav-more"));
  expect(screen.queryByTestId("nav-chat-tasks")).toBeNull();
  expect(
    screen.queryByRole("menuitem", { name: /canvas|scheduler/i }),
  ).toBeNull();
  rerender(app("sess_a"));
  expect(screen.getByTestId("nav-scheduler")).toBe(scheduler);
  rerender(app(""));
  expect(screen.getByTestId("nav-scheduler")).toBe(scheduler);
});

test("the phone can hide and restore chat tools while writing", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  render(app("sess_a"));
  const toggle = () => screen.getByTestId("phone-chat-tools-toggle");
  expect(toggle()).toHaveAttribute("aria-controls", "phone-chat-tools");
  expect(toggle()).toHaveAccessibleName("Hide chat title");
  expect(screen.queryByTestId("chat-views-terminal")).toBeNull();
  const editor = screen.getByDisplayValue("Keep this draft");
  expect(screen.queryByTestId("chat-views-files")).toBeNull();
  expect(screen.queryByTestId("chat-views-tasks")).toBeNull();
  const files = screen.getByTestId("workspace-bar-repo");
  const title = screen.getByText("Checklist");
  expect(toggle().querySelector(".coddy-chevron--down")).toBeNull();
  act(() => editor.focus());
  expect(files).toBeVisible();
  expect(fireEvent.mouseDown(toggle())).toBe(false);
  fireEvent.click(toggle());
  expect(screen.getByTestId("nav-history")).toBeVisible();
  expect(screen.getByTestId("nav-scheduler")).toHaveAccessibleName(
    "Scheduler jobs, 2 active runs",
  );
  expect(screen.getByTestId("nav-scheduler-active-count")).toHaveTextContent(
    "2",
  );
  expect(toggle()).toHaveAttribute("aria-expanded", "false");
  expect(toggle()).toHaveAccessibleName("Show chat title");
  expect(title.closest("#phone-chat-tools")).toHaveAttribute("inert");
  expect(toggle().querySelector(".coddy-chevron--left")).not.toBeNull();
  expect(files).toBeVisible();
  fireEvent.click(files);
  expect(browse).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByTestId("composer-expand"));
  fireEvent.click(toggle());
  expect(files).toBeVisible();
  expect(title.closest("#phone-chat-tools")).not.toHaveAttribute("inert");
  expect(editor).toHaveFocus();
  expect(editor).toHaveValue("Keep this draft");
});

test("the phone remembers the title visibility across chats and reloads", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  const { rerender, unmount } = render(app("sess_a"));
  const toggle = () => screen.getByTestId("phone-chat-tools-toggle");
  fireEvent.click(toggle());
  rerender(app("sess_b"));
  expect(toggle()).toHaveAttribute("aria-expanded", "false");
  expect(screen.getByTestId("workspace-bar-repo")).toBeVisible();
  rerender(app(""));
  expect(screen.queryByTestId("phone-chat-tools-toggle")).toBeNull();
  unmount();
  const next = render(app("sess_c"));
  expect(toggle()).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(toggle());
  next.unmount();
  render(app("sess_a"));
  expect(toggle()).toHaveAttribute("aria-expanded", "true");
});

test.each(["tablet", "telegram"])("%s keeps the usual header", (surface) => {
  document.cookie = "coddy_phone_title_hidden=1; Path=/";
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(
    surface === "telegram",
  );
  if (surface === "telegram")
    document.documentElement.dataset.telegramMiniApp = "true";
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  render(app("sess_a"));
  expect(screen.getByRole("main")).not.toHaveAttribute("data-phone-workspace");
  expect(
    screen.getByText("Checklist").closest("#phone-chat-tools"),
  ).not.toHaveAttribute("inert");
  expect(screen.queryByTestId("phone-chat-tools-toggle")).toBeNull();
  expect(screen.queryByTestId("nav-scheduler")).toBeNull();
  expect(screen.getByTestId("chat-views-terminal")).toBeVisible();
  expect(screen.queryByTestId("chat-views-canvas")).toBeNull();
  expect(screen.getByTestId("chat-views-files")).toBeVisible();
});

test("a new phone chat offers the folder menu before the workspace loads", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  render(chat(""));
  expect(screen.getByRole("main")).toHaveAttribute("data-phone-workspace");
  fireEvent.click(screen.getByTestId("composer-workspace-chip"));
  expect(screen.getByTestId("workspace-open-folder")).toBeVisible();
});

test("a phone opening a file uses the compact bar before the transcript arrives", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  const { rerender } = render(chat("sess_file", true));
  expect(document.documentElement.dataset.phoneChatScroll).toBe("inner");
  rerender(chat("sess_file"));
  expect(document.documentElement.dataset.phoneChatScroll).toBe("inner");
});

test("system tasks leave the phone Tasks action in More", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  const task: BackgroundTask = {
    id: "bg_1",
    session_id: "sess_a",
    kind: "agent",
    label: "Verify",
    agent: { name: "goal-verifier", system: true },
    status: "running",
    started_at: "2026-09-18T10:00:00Z",
    timeout_seconds: 900,
    output_bytes: 0,
    output_truncated: false,
    elapsed_seconds: 5,
    overdue: false,
    running: true,
  };
  const { rerender } = render(app("sess_a", [task]));
  fireEvent.click(screen.getByTestId("nav-more"));
  expect(screen.queryByTestId("chat-views-tasks")).toBeNull();
  expect(screen.getByTestId("nav-chat-tasks")).toBeVisible();
  rerender(app("sess_a", [{ ...task, agent: { name: "explore" } }]));
  expect(screen.getByTestId("chat-views-tasks")).toBeVisible();
  expect(screen.queryByTestId("nav-chat-tasks")).toBeNull();
});
