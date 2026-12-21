import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { onOpenCanvas } from "../canvas/canvasBus";
import { ChatHeader } from "./ChatHeader";
import type { BackgroundTask } from "../tasks/types";
import { OpenRailScreen } from "../nav/railEscape.fakes";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("edit mode shows full-width title input class", () => {
  render(<ChatHeader title="Hello" editable onTitleSave={() => {}} />);

  fireEvent.click(screen.getByRole("button", { name: /chat title/i }));

  const input = screen.getByRole("textbox");
  expect(input).toHaveClass("chat-title-input");
});

// History open beside the chat: Escape in the title leaves the title, and
// History stays for the next one.
test("Escape leaves the title and not the drawer open beside the chat", () => {
  const onTitleSave = vi.fn();
  const closeHistory = vi.fn();
  render(
    <>
      <OpenRailScreen id="history" onClose={closeHistory} />
      <ChatHeader title="Hello" editable onTitleSave={onTitleSave} />
    </>,
  );
  fireEvent.click(screen.getByRole("button", { name: /chat title/i }));
  fireEvent.keyDown(screen.getByRole("textbox"), { key: "Escape" });
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(closeHistory).not.toHaveBeenCalled();
});

// The opener of the Tasks panel lives in the sticky header, so it does not scroll
// away with the transcript (docs/plans/turn-progress.md).

function task(over: Partial<BackgroundTask>): BackgroundTask {
  return {
    id: "bg_1",
    session_id: "sess",
    kind: "command",
    label: "make test",
    command: "make test",
    status: "running",
    started_at: "2026-09-18T10:00:00Z",
    timeout_seconds: 900,
    output_bytes: 0,
    output_truncated: false,
    elapsed_seconds: 5,
    overdue: false,
    running: true,
    ...over,
  };
}

test("the tasks control of a chat that never ran a task is a square with its dot, the name in the tooltip", () => {
  const onOpenTasks = vi.fn();
  render(<ChatHeader title="Hello" tasks={[]} onOpenTasks={onOpenTasks} />);
  const control = screen.getByTestId("chat-views-tasks");
  expect(control).not.toHaveClass("is-running");
  // The same square as Files around its icon: the dot, and no word beside it.
  expect(control).toHaveClass("chat-view-btn--icon");
  expect(control.querySelector(".bgtask-dot--muted")).toBeTruthy();
  expect(control.textContent).toBe("");
  expect(screen.queryByTestId("chat-views-tasks-count")).toBeNull();
  expect(control.getAttribute("aria-label")).toBe("Background tasks: none yet");
  expect(
    control.parentElement?.querySelector(".chat-view-tip")?.textContent,
  ).toBe("Background tasks: none yet");
  fireEvent.click(control);
  expect(onOpenTasks).toHaveBeenCalledTimes(1);
});

test("with tasks the control says how many are running out of how many there are", () => {
  render(
    <ChatHeader
      title="Hello"
      tasks={[
        task({ id: "bg_1" }),
        task({ id: "bg_2", status: "succeeded", running: false }),
        task({ id: "bg_3", status: "failed", running: false }),
        // A system task (the goal supervisor's own child): neither running nor total.
        task({
          id: "bg_4",
          kind: "agent",
          agent: { name: "goal-verifier", system: true },
        }),
      ]}
      onOpenTasks={() => {}}
    />,
  );
  const control = screen.getByTestId("chat-views-tasks");
  expect(control).toHaveClass("is-running");
  // The digits stand next to the dot, so the control is a square no longer.
  expect(control).not.toHaveClass("chat-view-btn--icon");
  expect(control.querySelector(".bgtask-dot--running")).toBeTruthy();
  expect(screen.getByTestId("chat-views-tasks-count").textContent).toBe(
    "1 / 3",
  );
  expect(control.getAttribute("aria-label")).toBe(
    "Background tasks: 1 running, 3 in total",
  );
  expect(
    control.parentElement?.querySelector(".chat-view-tip")?.textContent,
  ).toBe("Background tasks: 1 running, 3 in total");
});

test("once everything has finished the control keeps the total and drops the live mark", () => {
  render(
    <ChatHeader
      title="Hello"
      tasks={[
        task({ id: "bg_1", status: "succeeded", running: false }),
        task({ id: "bg_2", status: "failed", running: false }),
      ]}
      onOpenTasks={() => {}}
    />,
  );
  const control = screen.getByTestId("chat-views-tasks");
  expect(control).not.toHaveClass("is-running");
  expect(screen.getByTestId("chat-views-tasks-count").textContent).toBe(
    "0 / 2",
  );
  expect(control.getAttribute("aria-label")).toBe(
    "Background tasks: 0 running, 2 in total",
  );
});

test("without a way to open the panel the header has no views", () => {
  render(<ChatHeader title="Hello" tasks={[task({})]} />);
  expect(screen.queryByTestId("chat-views")).toBeNull();
});

// The views of a chat in its header - its files, its background tasks - are a
// row of buttons, the way the views of a session sit at the top of Claude's
// app, and icons at every width: Files its icon alone, Background tasks last
// with the dot and the counts, the full name in a tooltip; no tab strip inside
// a panel, no menu to open first. The edits open from git's count in the bar
// over the composer, never from the header.
function viewsHeader(
  over: Partial<React.ComponentProps<typeof ChatHeader>> = {},
) {
  return (
    <ChatHeader
      title="Hello"
      tasks={[
        task({ id: "bg_1" }),
        task({ id: "bg_2", status: "succeeded", running: false }),
      ]}
      onOpenTasks={() => {}}
      onOpenFiles={() => {}}
      {...over}
    />
  );
}

test("the header shows files and background tasks as buttons in a row", () => {
  render(viewsHeader());
  const row = screen.getByRole("toolbar", { name: "Views of this chat" });
  const buttons = Array.from(row.querySelectorAll("button"));
  // Background tasks stand at the right edge; no Edits button.
  expect(buttons.map((b) => b.getAttribute("data-testid"))).toEqual([
    "chat-views-files",
    "chat-views-tasks",
  ]);
  // Files: the icon alone, in a square; Tasks: the dot and the counts, the
  // word kept for a chat with no tasks yet. The names are in the tooltips.
  expect(buttons[0]!.querySelector("svg.chat-view-icon")).toBeTruthy();
  expect(buttons[0]).toHaveClass("chat-view-btn--icon");
  expect(buttons[0]!.textContent).toBe("");
  expect(buttons[1]!.querySelector("svg")).toBeNull();
  expect(buttons[1]!.querySelector(".bgtask-dot")).toBeTruthy();
  expect(buttons[1]).not.toHaveClass("chat-view-btn--icon");
  expect(screen.getByTestId("chat-views-tasks-count").textContent).toBe(
    "1 / 2",
  );
  const tips = Array.from(row.querySelectorAll('[role="tooltip"]')).map(
    (tip) => tip.textContent,
  );
  // The Files tooltip names its key.
  expect(tips[0]).toMatch(/^Workspace files \((Ctrl\+Shift\+F|⇧⌘F)\)$/);
  expect(tips[1]).toBe("Background tasks: 1 running, 2 in total");
  expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual(tips);
});

test("a button opens its view", () => {
  const onOpenTasks = vi.fn();
  const onOpenFiles = vi.fn();
  render(viewsHeader({ onOpenTasks, onOpenFiles }));
  fireEvent.click(screen.getByTestId("chat-views-files"));
  expect(onOpenFiles).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByTestId("chat-views-tasks"));
  expect(onOpenTasks).toHaveBeenCalledTimes(1);
});

test("the button of the view on show is pressed", () => {
  const { rerender } = render(viewsHeader());
  for (const id of ["tasks", "files"])
    expect(
      screen.getByTestId(`chat-views-${id}`).getAttribute("aria-pressed"),
    ).toBe("false");
  rerender(viewsHeader({ filesOpen: true }));
  expect(
    screen.getByTestId("chat-views-files").getAttribute("aria-pressed"),
  ).toBe("true");
  expect(screen.getByTestId("chat-views-files")).toHaveClass("is-active");
});

// Issue #435: while a new chat is being named, a shimmering bar stands where
// the title will be, never the first message ("/rpa-init") or "New chat".
test("a title being worked out shows a placeholder", () => {
  const { rerender } = render(
    <ChatHeader
      title="/rpa-init"
      titlePending
      editable
      onTitleSave={() => {}}
    />,
  );
  // A screen reader names the button by what is going on, not "Chat title".
  const btn = screen.getByRole("button", { name: /naming the chat/i });
  expect(btn).toHaveAttribute("aria-busy", "true");
  expect(screen.getByTestId("chat-title-pending")).toBeInTheDocument();
  expect(btn).not.toHaveTextContent("/rpa-init");

  rerender(
    <ChatHeader
      title="Repository onboarding"
      editable
      onTitleSave={() => {}}
    />,
  );
  expect(screen.queryByTestId("chat-title-pending")).toBeNull();
  expect(btn).not.toHaveAttribute("aria-busy");
  expect(btn).toHaveTextContent("Repository onboarding");
  expect(screen.getByRole("button", { name: /chat title/i })).toBe(btn);
});

test("the delegated badge shows only the role and the task stays editable", () => {
  const onTitleSave = vi.fn();
  const { rerender } = render(
    <ChatHeader
      title="agent reviewer: Audit"
      displayTitle="Audit"
      subagentName="reviewer"
      editable
      onTitleSave={onTitleSave}
    />,
  );
  const badge = screen.getByText("reviewer").closest(".chat-child-badge");
  expect(badge).toBeVisible();
  expect(badge).toHaveAttribute("title", "reviewer");
  expect(badge?.querySelector("svg")).toBeNull();
  expect(screen.queryByText("Subagent · reviewer")).toBeNull();
  const title = screen.getByRole("button", { name: /chat title/i });
  expect(title).toHaveTextContent(/^Audit$/);
  fireEvent.click(title);
  const input = screen.getByRole("textbox");
  expect(input).toHaveValue("agent reviewer: Audit");
  fireEvent.blur(input);
  expect(onTitleSave).not.toHaveBeenCalled();
  rerender(<ChatHeader title="Audit" />);
  expect(document.querySelector(".chat-child-badge")).toBeNull();
});

function canvasHeader(sessionId = "sess_a") {
  return viewsHeader({ sessionId });
}

test("the chat header opens the current canvas without adding a frame", async () => {
  const file = "design/shop & cart.canvas";
  const request = vi
    .fn()
    .mockResolvedValue(Response.json({ session_id: "sess_a", file }));
  vi.stubGlobal("fetch", request);
  const opened = vi.fn();
  const off = onOpenCanvas(opened);
  try {
    render(canvasHeader());
    expect(request).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Open chat canvas" }));
    await waitFor(() => expect(opened).toHaveBeenCalledWith(file, ""));
    expect(request).toHaveBeenCalledTimes(1);
    const [url, init] = request.mock.calls[0]!;
    expect(url).toBe("/coddy/sessions/sess_a/canvas");
    expect(init.method ?? "GET").toBe("GET");
  } finally {
    off();
  }
});

test.each([
  [200, "sess_a", "", "No canvas in this chat yet"],
  [404, "sess_a", "", "Canvas unavailable"],
  [200, "sess_b", "other.canvas", "Canvas unavailable"],
  [200, "sess_a", "other.html", "Canvas unavailable"],
])(
  "the canvas shortcut handles %i for %s / %s",
  async (status, session_id, file, message) => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(Response.json({ session_id, file }, { status })),
    );
    const opened = vi.fn();
    const off = onOpenCanvas(opened);
    try {
      render(canvasHeader());
      fireEvent.click(screen.getByTestId("chat-views-canvas"));
      expect(await screen.findByRole("status")).toHaveTextContent(message);
      expect(opened).not.toHaveBeenCalled();
    } finally {
      off();
    }
  },
);

test.each(["chat", "file", "round trip"])(
  "a late canvas lookup is ignored after navigation: %s",
  async (target) => {
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    vi.stubGlobal("fetch", vi.fn().mockReturnValue(pending));
    const opened = vi.fn();
    const off = onOpenCanvas(opened);
    try {
      const { rerender } = render(canvasHeader());
      fireEvent.click(screen.getByTestId("chat-views-canvas"));
      if (target === "chat") rerender(canvasHeader("sess_b"));
      else {
        window.history.replaceState(null, "", "#/s/sess_a/files?path=note.md");
        if (target === "round trip") {
          window.dispatchEvent(new HashChangeEvent("hashchange"));
          window.history.replaceState(null, "", "/");
        }
      }
      await act(async () =>
        finish(Response.json({ session_id: "sess_a", file: "old.canvas" })),
      );
      expect(opened).not.toHaveBeenCalled();
    } finally {
      window.history.replaceState(null, "", "/");
      off();
    }
  },
);
