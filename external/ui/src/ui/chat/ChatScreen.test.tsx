import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  within,
  screen,
  waitFor,
} from "@testing-library/react";
import { ChatScreen } from "./ChatScreen";
import type { BackgroundTask } from "../tasks/types";
import type { TranscriptItem } from "./types";
import {
  phoneMaxWidthMediaQuery,
  shellStackMaxWidthMediaQuery,
} from "../shellBreakpoint";

afterEach(() => cleanup());

test("new background permission prompts follow the reader at the bottom, but polling does not", () => {
  const common = {
    title: "Audit",
    sessionId: "sess_parent",
    heroAccentVerb: "know" as const,
    heroComposerFocusEpoch: 0,
    onTitleSave: () => {},
    items: [{ type: "user_message" as const, id: "u1", content: "audit" }],
    draft: "",
    tokenUsage: null,
    mode: "agent",
    modes: ["agent"],
    onModeChange: () => {},
    onDraftChange: () => {},
    onSend: () => {},
  };
  const task: BackgroundTask = {
    id: "bg_1",
    session_id: "sess_parent",
    kind: "agent",
    label: "writer",
    status: "running",
    started_at: "2026-09-14T10:00:00Z",
    timeout_seconds: 900,
    output_bytes: 0,
    output_truncated: false,
    elapsed_seconds: 1,
    overdue: false,
    running: true,
    agent: { name: "writer", session_id: "sess_child" },
    pending_permission: {
      sessionId: "sess_child",
      toolCall: { toolCallId: "call_1", title: "Run: run_command" },
      options: [],
    },
  };
  const { container, rerender } = render(
    <ChatScreen {...common} backgroundTasks={[]} />,
  );
  const scroller = container.querySelector("#messages") as HTMLElement;
  Object.defineProperties(scroller, {
    scrollHeight: { configurable: true, value: 2000 },
    clientHeight: { configurable: true, value: 500 },
  });
  scroller.scrollTop = 1500;
  fireEvent.scroll(scroller);
  Object.defineProperty(scroller, "scrollHeight", {
    configurable: true,
    value: 2300,
  });
  rerender(<ChatScreen {...common} backgroundTasks={[task]} />);
  // The last reachable position: scrollHeight less the viewport.
  expect(scroller.scrollTop).toBe(1800);
  // A freshly fetched row with the same prompt must not move the viewport.
  scroller.scrollTop = 1000;
  rerender(
    <ChatScreen
      {...common}
      backgroundTasks={[{ ...task, elapsed_seconds: 2 }]}
    />,
  );
  expect(scroller.scrollTop).toBe(1000);
  // A reader inspecting older messages keeps their position on a new prompt.
  scroller.scrollTop = 300;
  fireEvent.scroll(scroller);
  rerender(
    <ChatScreen
      {...common}
      backgroundTasks={[
        {
          ...task,
          pending_permission: {
            ...task.pending_permission!,
            toolCall: { toolCallId: "call_2" },
          },
        },
      ]}
    />,
  );
  expect(scroller.scrollTop).toBe(300);
});

test("empty hero shows headline with accent span", () => {
  const { getByTestId, getByRole } = render(
    <ChatScreen
      title=""
      sessionId=""
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
    />,
  );

  expect(getByRole("heading", { level: 1 })).toHaveTextContent(
    "What do you want to know?",
  );
  expect(getByTestId("hero-title-accent")).toHaveTextContent("know");
  expect(getByRole("textbox")).toHaveFocus();
});

test("active chat wraps title in chat-title-column aligned with composer column", () => {
  const { container } = render(
    <ChatScreen
      title="Hi"
      sessionId="s1"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "1", content: "x" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
    />,
  );

  const col = container.querySelector(".chat-title-column");
  expect(col).toBeTruthy();
  expect(col?.querySelector(".chat-header")).toBeTruthy();
});

test("disabled attachments survive the empty-to-active composer transition", async () => {
  const common = {
    title: "",
    sessionId: "",
    heroAccentVerb: "know" as const,
    heroComposerFocusEpoch: 0,
    onTitleSave: () => {},
    draft: "",
    tokenUsage: null,
    mode: "agent",
    modes: ["agent", "plan"],
    llmModels: ["openai/vision", "openai/text"],
    llmModel: "openai/vision",
    onLlmModelChange: () => {},
    onModeChange: () => {},
    onDraftChange: () => {},
    onSend: () => {},
  };
  const { rerender } = render(
    <ChatScreen {...common} items={[]} llmModelMultimodal={true} />,
  );
  fireEvent.change(screen.getByTestId("composer-file-input"), {
    target: {
      files: [new File(["img"], "photo.png", { type: "image/png" })],
    },
  });
  await waitFor(() => screen.getByRole("button", { name: "Remove photo.png" }));

  rerender(
    <ChatScreen
      {...common}
      sessionId="s1"
      items={[{ type: "user_message", id: "1", content: "hello" }]}
      llmModel="openai/text"
      llmModelMultimodal={false}
    />,
  );

  expect(
    screen
      .getByRole("button", { name: "Remove photo.png" })
      .closest(".composer-attachment-chip"),
  ).toHaveClass("composer-attachment-chip--disabled");
});

const childTranscript = {
  parentSessionId: "s_parent",
  name: "explore",
  taskId: "bg_3",
};

test("a subagent transcript replaces the docked composer with a read-only notice", () => {
  const onOpenSession = vi.fn();
  const { container } = render(
    <ChatScreen
      title="agent explore"
      sessionId="sess_0a1b2c"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "1", content: "survey the repo" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      subagentTranscript={childTranscript}
      onOpenSession={onOpenSession}
    />,
  );

  expect(container.querySelector(".composer-card")).toBeNull();
  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Read-only transcript of subagent explore",
  );
  fireEvent.click(screen.getByTestId("subagent-readonly-parent-link"));
  expect(onOpenSession).toHaveBeenCalledWith("s_parent");
});

test("the notice also takes the hero composer's slot on an empty child transcript", () => {
  const { container } = render(
    <ChatScreen
      title=""
      sessionId="sess_0a1b2c"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      subagentTranscript={childTranscript}
    />,
  );

  expect(container.querySelector(".composer-card")).toBeNull();
  expect(screen.getByTestId("subagent-readonly-notice")).toBeInTheDocument();
});

test("a direct-message child keeps the message box instead of the read-only notice", async () => {
  const onSubagentMessage = vi.fn(async () => {});
  render(
    <ChatScreen
      title="agent explore"
      sessionId="sess_0a1b2c"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "1", content: "survey the repo" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      subagentTranscript={{ ...childTranscript, directMessage: true }}
      onSubagentMessage={onSubagentMessage}
    />,
  );

  expect(screen.queryByTestId("subagent-readonly-notice")).toBeNull();
  fireEvent.change(screen.getByRole("textbox"), {
    target: { value: "continue the survey" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() =>
    expect(onSubagentMessage).toHaveBeenCalledWith(
      "continue the survey",
      undefined,
    ),
  );
});

const childBreakdown = {
  systemPrompt: 1000,
  toolDefinitions: 0,
  rules: 0,
  skills: 0,
  mcp: 0,
  subagents: 0,
  conversation: 19000,
  estimatedTotal: 20000,
};

test("the docked child notice shows the ring for the session model", () => {
  const { container } = render(
    <ChatScreen
      title="agent explore"
      sessionId="sess_0a1b2c"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "1", content: "survey the repo" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      subagentTranscript={{ ...childTranscript, model: "zeta/child" }}
      contextModels={[{ id: "zeta/child", maxContextTokens: 128000 }]}
      sessionContextWindow={{ model: "zeta/child", tokens: 200000 }}
      contextBreakdown={childBreakdown}
    />,
  );

  expect(container.querySelector(".composer-card")).toBeNull();
  expect(
    container.querySelector(
      ".chat-bottom [data-testid=composer-context-ring-host]",
    ),
  ).toBeTruthy();
  expect(screen.getByRole("tooltip").textContent ?? "").toContain("200k");
});

test("the hero scheduler notice shows the same ring", () => {
  const { container } = render(
    <ChatScreen
      title=""
      sessionId="sess_0a1b2c"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      subagentTranscript={{
        ...childTranscript,
        scheduler: { jobId: "backup", trigger: "manual" },
        model: "zeta/child",
      }}
      contextModels={[{ id: "zeta/child", maxContextTokens: 128000 }]}
      sessionContextWindow={{ model: "zeta/child", tokens: 200000 }}
      contextBreakdown={childBreakdown}
    />,
  );

  expect(container.querySelector(".hero-composer .composer-card")).toBeNull();
  expect(
    container.querySelector(
      ".hero-composer [data-testid=composer-context-ring-host]",
    ),
  ).toBeTruthy();
});

// A background subagent asks after its parent turn ended. The chat of that parent
// session is where the person reads the conversation, so the prompt waits at the
// end of it, inside the transcript column - not in a panel that is closed by
// default - and answering it re-reads the task rows.
test("a background subagent's prompt waits at the end of its parent chat", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockImplementation(() => Promise.resolve({ ok: true, status: 204 })),
  );
  const refreshed = vi.fn();
  const { container } = render(
    <ChatScreen
      title="Audit"
      sessionId="sess_parent"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "1", content: "audit it" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      backgroundTasks={[
        {
          id: "bg_1",
          session_id: "sess_parent",
          kind: "agent",
          label: "agent writer: audit",
          status: "running",
          started_at: "2026-09-14T10:00:00Z",
          timeout_seconds: 900,
          output_bytes: 0,
          output_truncated: false,
          elapsed_seconds: 5,
          overdue: false,
          running: true,
          agent: { name: "writer", session_id: "sess_child" },
          pending_permission: {
            sessionId: "sess_child",
            toolCall: {
              toolCallId: "call_7",
              title: "[subagent writer] Run: run_command",
            },
            options: [
              { optionId: "allow", name: "Allow once", kind: "allow_once" },
              { optionId: "reject", name: "Reject", kind: "reject_once" },
            ],
            agent_name: "writer",
          },
        },
      ]}
      onOpenBackgroundTasks={() => {}}
      onBackgroundTasksChanged={refreshed}
    />,
  );

  const card = screen.getByTestId("subagent-permission-bg_1");
  expect(container.querySelector(".messages-inner")?.contains(card)).toBe(true);
  fireEvent.click(screen.getByTestId("subagent-permission-reject-bg_1"));
  await waitFor(() => expect(refreshed).toHaveBeenCalledTimes(1));
  vi.unstubAllGlobals();
});

const scrollBase = {
  title: "Long chat",
  sessionId: "s1",
  heroAccentVerb: "know" as const,
  heroComposerFocusEpoch: 0,
  onTitleSave: () => {},
  draft: "",
  tokenUsage: null,
  mode: "agent",
  modes: ["agent", "plan"],
  onModeChange: () => {},
  onDraftChange: () => {},
  onSend: () => {},
};

const firstTurn: TranscriptItem[] = [
  { type: "user_message", id: "u1", content: "explain the layout" },
  { type: "assistant_message", id: "a1", content: "a very long answer" },
];

/** jsdom lays nothing out, so the scroll viewport is given real metrics by hand. */
function transcriptViewport(
  container: HTMLElement,
  metrics: { scrollHeight: number; clientHeight: number },
): HTMLElement {
  const el = container.querySelector("#messages") as HTMLElement;
  expect(el).toBeTruthy();
  Object.defineProperty(el, "scrollHeight", {
    value: metrics.scrollHeight,
    configurable: true,
  });
  Object.defineProperty(el, "clientHeight", {
    value: metrics.clientHeight,
    configurable: true,
  });
  return el;
}

/** The button never unmounts, so "shown" is a state on it, not its presence. */
function scrollButtonShown(): boolean {
  return (
    screen.getByTestId("chat-scroll-bottom").getAttribute("data-visible") ===
    "true"
  );
}

function scrollTopButtonShown(): boolean {
  return (
    screen.getByTestId("chat-scroll-top").getAttribute("data-visible") ===
    "true"
  );
}

function renderScrollChat(
  initial: Partial<React.ComponentProps<typeof ChatScreen>> = {},
  metrics = { scrollHeight: 1200, clientHeight: 400 },
) {
  let current: React.ComponentProps<typeof ChatScreen> = {
    ...scrollBase,
    items: firstTurn,
    ...initial,
  };
  const view = render(<ChatScreen {...current} />);
  const viewport = transcriptViewport(view.container, metrics);
  const update = (next: Partial<React.ComponentProps<typeof ChatScreen>>) => {
    current = { ...current, ...next };
    view.rerender(<ChatScreen {...current} />);
  };
  return { ...view, viewport, update };
}

test("the scroll-to-top button appears away from the start and returns the transcript to the first message", async () => {
  const { viewport, update } = renderScrollChat();

  // Parked at the newest message: only the jump up is offered.
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollTopButtonShown()).toBe(true));
  expect(scrollButtonShown()).toBe(false);

  const up = screen.getByTestId("chat-scroll-top");
  expect(up.closest(".chat-bottom-inner")).toBeTruthy();
  expect(up).toHaveAccessibleName("Scroll to the first message");
  expect(up).toHaveAttribute("title", "Scroll to the first message");

  const frames = fakeFrameClock();
  try {
    fireEvent.click(up);
    frames.advance(220);
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(true);

    // Growth while reading the start does not pull the reader back down.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 1600,
      configurable: true,
    });
    const withMore: TranscriptItem[] = [
      ...firstTurn,
      { type: "assistant_message", id: "a2", content: "more output" },
    ];
    update({ items: withMore });
    expect(viewport.scrollTop).toBe(0);
    expect(scrollButtonShown()).toBe(true);

    // Returning with the down button re-attaches and follows subsequent growth.
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(460);
    expect(viewport.scrollTop).toBe(1200);
    expect(scrollButtonShown()).toBe(false);
    expect(scrollTopButtonShown()).toBe(true);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 2000,
      configurable: true,
    });
    update({
      items: [
        ...withMore,
        { type: "assistant_message", id: "a3", content: "even more" },
      ],
    });
    expect(viewport.scrollTop).toBe(1600);
  } finally {
    frames.restore();
  }
});

test("scrolling up reveals the scroll-to-bottom button, which returns the transcript to the newest message", async () => {
  const { container } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });

  // Parked at the newest message: nothing to jump back to.
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);
  expect(scrollButtonShown()).toBe(false);

  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  const button = screen.getByTestId("chat-scroll-bottom");
  // It rides with the composer column, above the input area.
  expect(button.closest(".chat-bottom-inner")).toBeTruthy();
  expect(button).toHaveAccessibleName("Scroll to the latest message");

  const frames = fakeFrameClock();
  try {
    fireEvent.click(button);
    // 600px of travel is the shortest budget, 220ms. `1200 - 400` of viewport
    // is the last reachable scrollTop.
    frames.advance(220);
    expect(viewport.scrollTop).toBe(800);
    expect(scrollButtonShown()).toBe(false);
  } finally {
    frames.restore();
  }
});

/**
 * jsdom hands out animation frames in a late burst, so the jump gets a clock of
 * its own here: frames run when the test says so, on the same reading of
 * `performance.now()` the animation started from.
 */
function fakeFrameClock() {
  let now = 0;
  let nextHandle = 0;
  const pending = new Map<number, FrameRequestCallback>();
  const raf = vi
    .spyOn(window, "requestAnimationFrame")
    .mockImplementation((cb) => {
      nextHandle += 1;
      pending.set(nextHandle, cb);
      return nextHandle;
    });
  const caf = vi
    .spyOn(window, "cancelAnimationFrame")
    .mockImplementation((handle) => {
      pending.delete(handle);
    });
  const clock = vi.spyOn(performance, "now").mockImplementation(() => now);
  return {
    advance(ms: number) {
      now += ms;
      const due = [...pending.values()];
      pending.clear();
      act(() => {
        for (const cb of due) cb(now);
      });
    },
    pendingFrames: () => pending.size,
    restore() {
      raf.mockRestore();
      caf.mockRestore();
      clock.mockRestore();
    },
  };
}

test("the jump travels over several frames and settles on the newest message", async () => {
  const { container } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 4000,
    clientHeight: 400,
  });
  // The reader was at the end and went up to the top.
  viewport.scrollTop = 3600;
  fireEvent.scroll(viewport);
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  const frames = fakeFrameClock();
  try {
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    // 3600px of travel takes the full 460ms budget. Halfway through the time
    // the ease-out has already covered seven eighths of the distance, and the
    // rest of it is the settle.
    frames.advance(230);
    expect(viewport.scrollTop).toBe(3150);
    expect(scrollButtonShown()).toBe(false);

    frames.advance(230);
    expect(viewport.scrollTop).toBe(3600);
    expect(frames.pendingFrames()).toBe(0);
    expect(scrollButtonShown()).toBe(false);
  } finally {
    frames.restore();
  }
});

test("the reader reaching for the wheel cancels a jump still in the air", async () => {
  const { container } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 8000,
    clientHeight: 400,
  });
  // The reader was at the end and went up to the top.
  viewport.scrollTop = 7600;
  fireEvent.scroll(viewport);
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  const frames = fakeFrameClock();
  try {
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(115);
    const stoppedAt = viewport.scrollTop;
    expect(stoppedAt).toBeGreaterThan(0);
    expect(stoppedAt).toBeLessThan(7600);

    fireEvent.wheel(window);
    expect(frames.pendingFrames()).toBe(0);
    // The travel is over where the reader stopped it, and the button is back
    // because the transcript is parked short of the end.
    expect(viewport.scrollTop).toBe(stoppedAt);
    expect(scrollButtonShown()).toBe(true);

    frames.advance(460);
    expect(viewport.scrollTop).toBe(stoppedAt);
  } finally {
    frames.restore();
  }
});

test("a conversation opened after the reader scrolled up in another one lands on its newest message", async () => {
  const { container, rerender } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  // Another conversation straight from the cache of transcripts: the same
  // scroller, new rows, and the offset the last one was read at.
  Object.defineProperty(viewport, "scrollHeight", {
    value: 1600,
    configurable: true,
  });
  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s2"
      items={[
        { type: "user_message", id: "s2-u1", content: "another chat" },
        { type: "assistant_message", id: "s2-a1", content: "its answer" },
      ]}
    />,
  );
  await waitFor(() => expect(viewport.scrollTop).toBe(1200));
  expect(scrollButtonShown()).toBe(false);

  // And one read from the server after a skeleton: the scroller is new.
  rerender(
    <ChatScreen {...scrollBase} sessionId="s3" items={[]} sessionLoading />,
  );
  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s3"
      items={[
        { type: "user_message", id: "s3-u1", content: "a third chat" },
        { type: "assistant_message", id: "s3-a1", content: "its answer" },
      ]}
    />,
  );
  const reopened = transcriptViewport(container, {
    scrollHeight: 900,
    clientHeight: 400,
  });
  reopened.scrollTop = 0;
  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s3"
      items={[
        { type: "user_message", id: "s3-u1", content: "a third chat" },
        { type: "assistant_message", id: "s3-a1", content: "its answer" },
        { type: "assistant_message", id: "s3-a2", content: "and more" },
      ]}
    />,
  );
  await waitFor(() => expect(reopened.scrollTop).toBe(500));
  expect(scrollButtonShown()).toBe(false);

  // A scroll event between the switch and the new rows - the old rows still
  // fading out at the offset they were read at - does not decide for it.
  reopened.scrollTop = 100;
  fireEvent.scroll(reopened);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));
  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s4"
      items={[
        { type: "user_message", id: "s3-u1", content: "a third chat" },
        { type: "assistant_message", id: "s3-a1", content: "its answer" },
        { type: "assistant_message", id: "s3-a2", content: "and more" },
      ]}
    />,
  );
  fireEvent.scroll(reopened);
  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s4"
      items={[
        { type: "user_message", id: "s4-u1", content: "a fourth chat" },
        { type: "assistant_message", id: "s4-a1", content: "its answer" },
      ]}
    />,
  );
  await waitFor(() => expect(reopened.scrollTop).toBe(500));
  expect(scrollButtonShown()).toBe(false);
});

test("output arriving while the reader is scrolled up keeps the button and the reading position", async () => {
  const { container, rerender } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  Object.defineProperty(viewport, "scrollHeight", {
    value: 2000,
    configurable: true,
  });
  rerender(
    <ChatScreen
      {...scrollBase}
      items={[
        ...firstTurn,
        { type: "assistant_message", id: "a2", content: "more output" },
      ]}
    />,
  );

  expect(viewport.scrollTop).toBe(200);
  expect(scrollButtonShown()).toBe(true);
});

test("a transcript still following the newest output shows no button", async () => {
  const { container, rerender } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);

  Object.defineProperty(viewport, "scrollHeight", {
    value: 2000,
    configurable: true,
  });
  rerender(
    <ChatScreen
      {...scrollBase}
      items={[
        ...firstTurn,
        { type: "assistant_message", id: "a2", content: "more output" },
      ]}
    />,
  );

  expect(viewport.scrollTop).toBe(1600);
  await waitFor(() => expect(scrollButtonShown()).toBe(false));
});

/**
 * The block over the transcript (the usage banner, the composer) is measured by
 * a ResizeObserver: a stand-in the test can fire, and a height it can set.
 */
function composerBlock(container: HTMLElement) {
  const host = container.querySelector(".chat-bottom-inner") as HTMLElement;
  expect(host).toBeTruthy();
  return {
    grow(height: number) {
      host.getBoundingClientRect = () =>
        ({
          height,
          width: 0,
          top: 0,
          left: 0,
          right: 0,
          bottom: height,
          x: 0,
          y: 0,
        }) as DOMRect;
      act(() => resizeCallbacks.forEach((cb) => cb()));
    },
  };
}

const resizeCallbacks: Array<() => void> = [];
class ResizeObserverStandIn {
  private readonly fire: () => void;
  constructor(cb: ResizeObserverCallback) {
    this.fire = () => cb([], this as unknown as ResizeObserver);
  }
  observe() {
    resizeCallbacks.push(this.fire);
  }
  unobserve() {}
  disconnect() {
    const at = resizeCallbacks.indexOf(this.fire);
    if (at >= 0) resizeCallbacks.splice(at, 1);
  }
}

// The usage read answers after the transcript is on screen, so the banner rises
// over a transcript already parked at its newest message. The reserve under the
// transcript grows with it; a transcript that stays where it was then has its
// last lines under the banner, which is opaque.
test("a banner rising over the composer keeps a transcript at the newest message there", () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 1260,
      configurable: true,
    });
    composerBlock(container).grow(250);

    expect(viewport.scrollTop).toBe(860);
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

test("a banner rising over the composer leaves a reader who scrolled up where they are", () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 1260,
      configurable: true,
    });
    composerBlock(container).grow(250);

    expect(viewport.scrollTop).toBe(200);
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

// The tail of the transcript changes its height with no new item: the todo
// checklist comes in, folds and leaves by its height, the live line comes and
// goes.
// A transcript parked at its newest message stays there through all of it;
// the follow used to run on new items only, so the checklist growing after
// it left the last line under the composer and the reader no longer at the
// end, and nothing followed after that.
test("the transcript growing by itself keeps a transcript at the newest message there", () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 1350,
      configurable: true,
    });
    act(() => resizeCallbacks.forEach((cb) => cb()));

    expect(viewport.scrollTop).toBe(950);
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

// The follow's own scroll event is read a frame later, when the transcript
// may have grown again (the next rows of an opening conversation, the
// checklist coming in): the position is where the follow put it, below the
// new end. That is content growing under a parked reader, not the reader
// leaving, and the next follow takes it to the end.
test("a scroll event the follow caused, read after the transcript grew again, keeps it at the newest message", async () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    act(() => resizeCallbacks.forEach((cb) => cb()));
    expect(viewport.scrollTop).toBe(800);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 1350,
      configurable: true,
    });
    fireEvent.scroll(viewport);
    act(() => resizeCallbacks.forEach((cb) => cb()));

    expect(viewport.scrollTop).toBe(950);
    await waitFor(() => expect(scrollButtonShown()).toBe(false));
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

// A row the reader opens near the end grows the transcript too, but that is
// the reader's own doing: following it took the row's head off the screen.
// The transcript stays where it is and says it is no longer at the end.
test("a row the reader opens does not pull the transcript to its end", async () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    act(() => resizeCallbacks.forEach((cb) => cb()));
    expect(viewport.scrollTop).toBe(800);

    const row = container.querySelector(".messages-inner [data-row-id]")!;
    fireEvent.pointerDown(row);
    Object.defineProperty(viewport, "scrollHeight", {
      value: 1350,
      configurable: true,
    });
    act(() => resizeCallbacks.forEach((cb) => cb()));

    expect(viewport.scrollTop).toBe(800);
    await waitFor(() => expect(scrollButtonShown()).toBe(true));
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

test("the transcript growing by itself leaves a reader who scrolled up where they are", () => {
  vi.stubGlobal("ResizeObserver", ResizeObserverStandIn);
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);

    Object.defineProperty(viewport, "scrollHeight", {
      value: 1350,
      configurable: true,
    });
    act(() => resizeCallbacks.forEach((cb) => cb()));

    expect(viewport.scrollTop).toBe(200);
  } finally {
    resizeCallbacks.length = 0;
    vi.unstubAllGlobals();
  }
});

// The button takes the reader to the newest message, which is below them. A
// measurement that puts "the bottom" above where the page already is (an
// on-screen keyboard that lets the page scroll past the old end) must not send
// them back up the transcript.
test("the scroll-to-bottom button never moves the transcript up", async () => {
  const { container } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));

  // The page went on past the end the transcript measures (800).
  viewport.scrollTop = 900;
  fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
  expect(viewport.scrollTop).toBe(900);
  await waitFor(() => expect(scrollButtonShown()).toBe(false));
});

// iOS Safari keeps innerHeight when its keyboard opens and shrinks only the
// visual viewport, so the composer block, fixed to the layout viewport's
// bottom, rode under the keyboard with the scroll-to-bottom button on it. The
// stacked shell lifts it by what the keyboard covers.
test("on the stacked shell the composer block rises above an overlaying keyboard", () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("max-width: 1199px"),
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
  const vv = Object.assign(new EventTarget(), {
    height: window.innerHeight,
    offsetTop: 0,
    scale: 1,
  });
  Object.defineProperty(window, "visualViewport", {
    value: vv,
    configurable: true,
  });
  const root = document.documentElement;
  try {
    const { unmount } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    expect(root.style.getPropertyValue("--coddy-keyboard-inset")).toBe("0px");
    vv.height = window.innerHeight - 320;
    act(() => {
      vv.dispatchEvent(new Event("resize"));
    });
    expect(root.style.getPropertyValue("--coddy-keyboard-inset")).toBe("320px");
    unmount();
    expect(root.style.getPropertyValue("--coddy-keyboard-inset")).toBe("");
  } finally {
    Object.defineProperty(window, "visualViewport", {
      value: undefined,
      configurable: true,
    });
    vi.unstubAllGlobals();
  }
});

test("the empty hero has no scroll-to-bottom button", () => {
  render(<ChatScreen {...scrollBase} sessionId="" title="" items={[]} />);
  expect(screen.queryByTestId("chat-scroll-bottom")).toBeNull();
  expect(screen.queryByTestId("chat-scroll-top")).toBeNull();
});

test("scroll jump visibility mirrors the 80px edge bands and respects withheld older pages", async () => {
  const { viewport, update } = renderScrollChat(
    {},
    { scrollHeight: 300, clientHeight: 400 },
  );

  // Short fitting transcript: neither jump is shown; both stay inert.
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);
  expect(scrollTopButtonShown()).toBe(false);
  expect(scrollButtonShown()).toBe(false);
  expect(screen.getByTestId("chat-scroll-top").hasAttribute("inert")).toBe(
    true,
  );
  expect(screen.getByTestId("chat-scroll-bottom").hasAttribute("inert")).toBe(
    true,
  );

  Object.defineProperty(viewport, "scrollHeight", {
    value: 1200,
    configurable: true,
  });
  for (const [top, up, down] of [
    [79, false, true],
    [80, true, true],
    [720, true, true],
    [721, true, false],
  ] as const) {
    viewport.scrollTop = top;
    fireEvent.scroll(viewport);
    expect(scrollTopButtonShown()).toBe(up);
    expect(scrollButtonShown()).toBe(down);
  }

  // Withheld older pages override top proximity even at scrollTop 0.
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);
  expect(scrollTopButtonShown()).toBe(false);
  update({ transcriptHasOlder: true, olderTranscriptLoad: "idle" });
  await waitFor(() => expect(scrollTopButtonShown()).toBe(true));
  expect(scrollButtonShown()).toBe(true);
});

function stubTranscriptMetrics(metrics: {
  scrollHeight: number;
  clientHeight: number;
}) {
  const prevScrollHeight = Object.getOwnPropertyDescriptor(
    HTMLElement.prototype,
    "scrollHeight",
  );
  const prevClientHeight = Object.getOwnPropertyDescriptor(
    HTMLElement.prototype,
    "clientHeight",
  );
  Object.defineProperty(HTMLElement.prototype, "scrollHeight", {
    configurable: true,
    get() {
      return (this as HTMLElement).id === "messages"
        ? metrics.scrollHeight
        : (prevScrollHeight?.get?.call(this) ?? 0);
    },
  });
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get() {
      return (this as HTMLElement).id === "messages"
        ? metrics.clientHeight
        : (prevClientHeight?.get?.call(this) ?? 0);
    },
  });
  return () => {
    if (prevScrollHeight) {
      Object.defineProperty(
        HTMLElement.prototype,
        "scrollHeight",
        prevScrollHeight,
      );
    } else {
      delete (HTMLElement.prototype as { scrollHeight?: unknown }).scrollHeight;
    }
    if (prevClientHeight) {
      Object.defineProperty(
        HTMLElement.prototype,
        "clientHeight",
        prevClientHeight,
      );
    } else {
      delete (HTMLElement.prototype as { clientHeight?: unknown }).clientHeight;
    }
  };
}

test("desktop open from an empty shell with older pages follows to the newest message", () => {
  const metrics = { scrollHeight: 1652, clientHeight: 900 };
  const restore = stubTranscriptMetrics(metrics);
  const onAtTail = vi.fn();
  try {
    const { container, rerender } = render(
      <ChatScreen
        {...scrollBase}
        items={[]}
        sessionLoading={true}
        transcriptHasOlder={false}
        onReaderAtTailChange={onAtTail}
      />,
    );

    rerender(
      <ChatScreen
        {...scrollBase}
        items={firstTurn}
        sessionLoading={false}
        transcriptHasOlder={true}
        olderTranscriptLoad="idle"
        onReaderAtTailChange={onAtTail}
      />,
    );

    const viewport = container.querySelector("#messages") as HTMLElement;
    expect(viewport).toBeTruthy();
    expect(viewport.scrollTop).toBe(752);
    expect(scrollButtonShown()).toBe(false);
    expect(scrollTopButtonShown()).toBe(true);
    expect(onAtTail).toHaveBeenLastCalledWith(true);
    expect(onAtTail).not.toHaveBeenCalledWith(false);

    metrics.scrollHeight = 1989;
    rerender(
      <ChatScreen
        {...scrollBase}
        items={[
          ...firstTurn,
          { type: "assistant_message", id: "a2", content: "more output" },
        ]}
        sessionLoading={false}
        transcriptHasOlder={true}
        olderTranscriptLoad="idle"
        onReaderAtTailChange={onAtTail}
      />,
    );

    expect(viewport.scrollTop).toBe(1089);
    expect(scrollButtonShown()).toBe(false);
    expect(scrollTopButtonShown()).toBe(true);
    expect(onAtTail).toHaveBeenLastCalledWith(true);
  } finally {
    restore();
  }
});

test("hasOlder-only changes update scroll-to-top while parked at the newest message", () => {
  const metrics = { scrollHeight: 300, clientHeight: 400 };
  const restore = stubTranscriptMetrics(metrics);
  try {
    const { container, rerender } = render(
      <ChatScreen
        {...scrollBase}
        items={firstTurn}
        transcriptHasOlder={false}
      />,
    );
    const viewport = container.querySelector("#messages") as HTMLElement;
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(false);

    rerender(
      <ChatScreen
        {...scrollBase}
        items={firstTurn}
        transcriptHasOlder={true}
        olderTranscriptLoad="idle"
      />,
    );
    expect(scrollTopButtonShown()).toBe(true);
    expect(scrollButtonShown()).toBe(false);

    rerender(
      <ChatScreen
        {...scrollBase}
        items={firstTurn}
        transcriptHasOlder={false}
        olderTranscriptLoad="idle"
      />,
    );
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(false);

    metrics.scrollHeight = 1200;
    rerender(
      <ChatScreen
        {...scrollBase}
        items={[
          ...firstTurn,
          { type: "assistant_message", id: "a2", content: "more output" },
        ]}
        transcriptHasOlder={false}
        olderTranscriptLoad="idle"
      />,
    );
    expect(viewport.scrollTop).toBe(800);
    expect(scrollButtonShown()).toBe(false);
    expect(scrollTopButtonShown()).toBe(true);
  } finally {
    restore();
  }
});

test("scroll-to-top shares the motion clock, honors reduced motion, and cancels on wheel or scroll keys", async () => {
  const { viewport } = renderScrollChat(
    {},
    { scrollHeight: 4000, clientHeight: 400 },
  );
  viewport.scrollTop = 3600;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollTopButtonShown()).toBe(true));

  const frames = fakeFrameClock();
  try {
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    frames.advance(230);
    // Ease-out cubic halfway through covers 7/8 of 3600 -> 450px remaining.
    expect(viewport.scrollTop).toBe(450);

    // Wheel cancels mid-flight where it stands and restores visibility.
    fireEvent.wheel(window);
    expect(frames.pendingFrames()).toBe(0);
    expect(viewport.scrollTop).toBe(450);
    expect(scrollTopButtonShown()).toBe(true);
    frames.advance(460);
    expect(viewport.scrollTop).toBe(450);

    // Keyboard scroll key cancels mid-flight too.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    frames.advance(100);
    const stoppedAt = viewport.scrollTop;
    expect(stoppedAt).toBeGreaterThan(0);
    expect(stoppedAt).toBeLessThan(450);
    fireEvent.keyDown(window, { key: "PageDown" });
    expect(frames.pendingFrames()).toBe(0);
    frames.advance(460);
    expect(viewport.scrollTop).toBe(stoppedAt);
  } finally {
    frames.restore();
  }

  // Reduced motion lands at 0 in one step with no animation frame.
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("prefers-reduced-motion"),
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    })),
  );
  const reducedFrames = fakeFrameClock();
  try {
    viewport.scrollTop = 1200;
    fireEvent.scroll(viewport);
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(reducedFrames.pendingFrames()).toBe(0);
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
  } finally {
    reducedFrames.restore();
    vi.unstubAllGlobals();
  }
});

test("scroll-to-top loads multiple older pages, reports not-at-tail first, and stops on cancel or generation reset", async () => {
  const events: string[] = [];
  const onAtTail = vi.fn((atTail: boolean) => events.push(`tail:${atTail}`));
  const onLoadOlder = vi.fn(() => events.push("load"));
  const page3: TranscriptItem[] = [
    { type: "user_message", id: "m200", content: "page 3" },
    { type: "assistant_message", id: "m201", content: "latest" },
  ];
  const page2: TranscriptItem[] = [
    { type: "user_message", id: "m100", content: "page 2" },
    ...page3,
  ];
  const page1: TranscriptItem[] = [
    { type: "assistant_message", id: "m0", content: "First note." },
    ...page2,
  ];

  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat({
      items: page3,
      transcriptGeneration: 1,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
      onLoadOlderTranscript: onLoadOlder,
      onReaderAtTailChange: onAtTail,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);
    events.length = 0;

    // Clicking up reports not-at-tail before requesting the first older page.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(events).toEqual(["tail:false", "load"]);

    // While in-flight, another click does not duplicate the request.
    update({ olderTranscriptLoad: "loading" });
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Page 2 arrives with more older pages remaining -> continues to page 1.
    update({ items: page2, olderTranscriptLoad: "idle" });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);

    // Page 1 arrives with no older pages left -> lands at the start.
    update({ items: page1, transcriptHasOlder: false });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(true);

    // Cancellation by down button while an older page load is held in middle.
    viewport.scrollTop = 400;
    fireEvent.scroll(viewport);
    onLoadOlder.mockClear();
    update({ items: page3, transcriptHasOlder: true });
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    update({ olderTranscriptLoad: "loading" });
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    update({ items: page2, olderTranscriptLoad: "idle" });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Cancellation by wheel on the up button while an older page load is held.
    onLoadOlder.mockClear();
    update({ items: page3, transcriptHasOlder: true });
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    update({ olderTranscriptLoad: "loading" });
    fireEvent.wheel(screen.getByTestId("chat-scroll-top"), { deltaY: -46 });
    update({ items: page2, olderTranscriptLoad: "idle" });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Cancellation by transcriptGeneration change on the same session.
    onLoadOlder.mockClear();
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    update({ olderTranscriptLoad: "loading" });
    update({ transcriptGeneration: 2 });
    update({
      items: page1,
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Subsequent navigation still works after cancellation.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    frames.advance(460);
    expect(viewport.scrollTop).toBe(0);

    // Switching session cancels a pending page jump and lands on newest.
    viewport.scrollTop = 400;
    fireEvent.scroll(viewport);
    onLoadOlder.mockClear();
    update({ sessionId: "s1", items: page3, transcriptHasOlder: true });
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    update({
      sessionId: "s2",
      items: [
        { type: "user_message", id: "s2-u1", content: "next chat" },
        { type: "assistant_message", id: "s2-a1", content: "reply" },
      ],
      transcriptGeneration: 1,
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
  } finally {
    frames.restore();
  }
});

test("scroll-to-top with the render window enabled keeps readerAtTail false until the head slice commits", () => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const allItems: TranscriptItem[] = Array.from({ length: 40 }, (_, i) => ({
    type: i === 0 || i % 2 === 1 ? "assistant_message" : "user_message",
    id: `m${i}`,
    content: i === 0 ? "First note: a garden through the seasons." : `msg ${i}`,
  }));
  const onAtTail = vi.fn();
  const onLoadOlder = vi.fn();
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat(
      {
        items: allItems.slice(20),
        transcriptHasOlder: true,
        olderTranscriptLoad: "idle",
        onLoadOlderTranscript: onLoadOlder,
        onReaderAtTailChange: onAtTail,
      },
      { scrollHeight: 2000, clientHeight: 400 },
    );
    viewport.scrollTop = 1600;
    fireEvent.scroll(viewport);
    expect(screen.queryByText(/First note/)).toBeNull();
    expect(screen.getByText("msg 39")).toBeTruthy();

    onAtTail.mockClear();
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onAtTail).toHaveBeenCalledWith(false);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    update({ olderTranscriptLoad: "loading" });
    update({ items: allItems.slice(10), olderTranscriptLoad: "idle" });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
    expect(onAtTail).not.toHaveBeenCalledWith(true);

    // Final page arrives while the old attached tail (32..40) is still mounted.
    // Position reports must stay paused until attachToHead commits the head slice.
    update({ olderTranscriptLoad: "loading" });
    update({
      items: allItems,
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    expect(onAtTail).not.toHaveBeenCalledWith(true);
    expect(screen.getByText(/First note/)).toBeTruthy();
    expect(screen.queryByText("msg 39")).toBeNull();
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(true);

    // Jumping down re-attaches to the newest rows and reports tail again.
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    expect(screen.getByText("msg 39")).toBeTruthy();
    expect(screen.queryByText(/First note/)).toBeNull();
    expect(viewport.scrollTop).toBe(1600);
    expect(onAtTail).toHaveBeenLastCalledWith(true);
  } finally {
    frames.restore();
    vi.unstubAllGlobals();
  }
});

test("scroll-to-top error keeps position, shows status without looping, and retries on click", () => {
  const onLoadOlder = vi.fn();
  const onAtTail = vi.fn();
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat({
      transcriptHasOlder: true,
      olderTranscriptLoad: "error",
      onLoadOlderTranscript: onLoadOlder,
      onReaderAtTailChange: onAtTail,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);

    // An ordinary non-jump prefetch error does not show the jump error status.
    expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();

    // Start a jump from idle, then fail an intermediate page.
    update({ olderTranscriptLoad: "idle" });
    onAtTail.mockClear();
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    expect(onAtTail).toHaveBeenLastCalledWith(false);

    update({ olderTranscriptLoad: "loading" });
    update({ olderTranscriptLoad: "error" });

    // Reader stays where they are, error status appears near up, no auto-retry loop.
    expect(viewport.scrollTop).toBe(800);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    expect(onAtTail).not.toHaveBeenCalledWith(true);
    const status = screen.getByTestId("chat-scroll-top-error");
    expect(status).toHaveAttribute("role", "status");
    expect(status).toHaveTextContent("Earlier messages did not load.");
    expect(within(status).getByRole("button", { name: "Retry" })).toBeTruthy();

    // Clicking up once retries explicitly and lands on the first message.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
    expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();

    update({ olderTranscriptLoad: "loading" });
    update({
      items: [
        { type: "assistant_message", id: "m0", content: "First note." },
        ...firstTurn,
      ],
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
  } finally {
    frames.restore();
  }
});

test("stacked document scroll uses window scroll for the jump to the first message", async () => {
  const setPhone = stubPhoneTier();
  setPhone(false);
  const frames = fakeFrameClock();
  const prevScrollY = Object.getOwnPropertyDescriptor(window, "scrollY");
  const prevInnerHeight = Object.getOwnPropertyDescriptor(
    window,
    "innerHeight",
  );
  const prevDocHeight = Object.getOwnPropertyDescriptor(
    document.documentElement,
    "scrollHeight",
  );
  let y = 900;
  Object.defineProperty(window, "scrollY", {
    get: () => y,
    configurable: true,
  });
  Object.defineProperty(window, "innerHeight", {
    value: 500,
    configurable: true,
  });
  Object.defineProperty(document.documentElement, "scrollHeight", {
    value: 1400,
    configurable: true,
  });
  const scrollTo = vi
    .spyOn(window, "scrollTo")
    .mockImplementation((arg?: ScrollToOptions | number) => {
      if (typeof arg === "object" && arg?.top !== undefined) y = arg.top;
    });
  try {
    render(<ChatScreen {...scrollBase} items={firstTurn} />);
    fireEvent.scroll(window);
    await waitFor(() => expect(scrollTopButtonShown()).toBe(true));
    expect(scrollButtonShown()).toBe(false);

    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    frames.advance(460);
    expect(y).toBe(0);
    expect(scrollTo).toHaveBeenLastCalledWith({
      top: 0,
      left: 0,
      behavior: "auto",
    });
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(true);

    // Panning visualViewport.offsetTop while layout scrollY is 0 must not show a useless up arrow.
    const vv = { height: 500, offsetTop: 200, scale: 1 };
    Object.defineProperty(window, "visualViewport", {
      value: vv,
      configurable: true,
    });
    try {
      y = 0;
      fireEvent.scroll(window);
      expect(scrollTopButtonShown()).toBe(false);
      expect(scrollButtonShown()).toBe(true);

      // Bottom metrics still account for visualViewport.offsetTop (700 + 200 + 500 === 1400).
      y = 700;
      fireEvent.scroll(window);
      expect(scrollButtonShown()).toBe(false);
      expect(scrollTopButtonShown()).toBe(true);
    } finally {
      Object.defineProperty(window, "visualViewport", {
        value: undefined,
        configurable: true,
      });
    }
  } finally {
    cleanup();
    scrollTo.mockRestore();
    frames.restore();
    if (prevScrollY) Object.defineProperty(window, "scrollY", prevScrollY);
    if (prevInnerHeight)
      Object.defineProperty(window, "innerHeight", prevInnerHeight);
    if (prevDocHeight)
      Object.defineProperty(
        document.documentElement,
        "scrollHeight",
        prevDocHeight,
      );
    else
      delete (document.documentElement as { scrollHeight?: unknown })
        .scrollHeight;
    vi.unstubAllGlobals();
  }
});

test("scroll-to-top continues across invisible pages via transcriptOffset and stops without spinning on no progress", () => {
  const onLoadOlder = vi.fn();
  const visiblePage: TranscriptItem[] = [
    { type: "user_message", id: "m81", content: "visible" },
    { type: "assistant_message", id: "m82", content: "latest" },
  ];
  const firstPage: TranscriptItem[] = [
    { type: "assistant_message", id: "m0", content: "first" },
    ...visiblePage,
  ];
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat({
      items: visiblePage,
      transcriptHasOlder: true,
      transcriptOffset: 81,
      olderTranscriptLoad: "idle",
      onLoadOlderTranscript: onLoadOlder,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);

    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Older page of system rows maps no new visible items, but raw offset advances 81 -> 1.
    update({ olderTranscriptLoad: "loading" });
    update({
      items: visiblePage,
      transcriptOffset: 1,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
    });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);

    // If a subsequent load returns to idle without advancing offset, stop instead of spinning.
    update({ olderTranscriptLoad: "loading" });
    update({
      items: visiblePage,
      transcriptOffset: 1,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
    });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);

    // Explicit click resumes and lands once offset reaches 0.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(3);
    update({ olderTranscriptLoad: "loading" });
    update({
      items: firstPage,
      transcriptOffset: 0,
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    frames.advance(460);
    expect(viewport.scrollTop).toBe(0);
    expect(scrollTopButtonShown()).toBe(false);
  } finally {
    frames.restore();
  }
});

test("scroll-to-top on a fitting transcript retains the first page without reporting tail or showing arrows", () => {
  const onLoadOlder = vi.fn();
  const onAtTail = vi.fn();
  const firstRow: TranscriptItem = {
    type: "assistant_message",
    id: "m0",
    content: "first note",
  };
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat(
      {
        items: firstTurn,
        transcriptHasOlder: true,
        transcriptOffset: 1,
        olderTranscriptLoad: "idle",
        onLoadOlderTranscript: onLoadOlder,
        onReaderAtTailChange: onAtTail,
      },
      { scrollHeight: 300, clientHeight: 400 },
    );
    viewport.scrollTop = 0;
    fireEvent.scroll(viewport);
    onAtTail.mockClear();

    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onAtTail).toHaveBeenCalledWith(false);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    // Final page arrives; all three rows still fit in the viewport so top and bottom bands overlap.
    update({ olderTranscriptLoad: "loading" });
    update({
      items: [firstRow, ...firstTurn],
      transcriptOffset: 0,
      transcriptHasOlder: false,
      olderTranscriptLoad: "idle",
    });
    fireEvent.scroll(viewport);

    expect(onAtTail).not.toHaveBeenCalledWith(true);
    expect(scrollTopButtonShown()).toBe(false);
    expect(scrollButtonShown()).toBe(false);

    // Streaming growth past the viewport does not re-enable following, and reveals the down arrow.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 1200,
      configurable: true,
    });
    update({
      items: [
        firstRow,
        ...firstTurn,
        { type: "assistant_message", id: "a2", content: "more output" },
      ],
    });
    expect(viewport.scrollTop).toBe(0);
    expect(onAtTail).not.toHaveBeenCalledWith(true);
    expect(scrollButtonShown()).toBe(true);
    expect(scrollTopButtonShown()).toBe(false);

    // Explicit jump down re-attaches to tail and resumes following.
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(460);
    expect(viewport.scrollTop).toBe(800);
    expect(onAtTail).toHaveBeenLastCalledWith(true);
    expect(scrollButtonShown()).toBe(false);
  } finally {
    frames.restore();
  }
});

test("resizing viewport height 888 -> 300 -> 888 after landing at true first preserves held-at-first on desktop and phone and syncs the down arrow", () => {
  const firstRow: TranscriptItem = {
    type: "assistant_message",
    id: "m0",
    content: "first note",
  };
  for (const phone of [false, true]) {
    const setPhone = phone ? stubPhoneTier() : null;
    const observers = new Map<Element, () => void>();
    vi.stubGlobal(
      "ResizeObserver",
      class {
        private target?: Element;
        constructor(private readonly notify: () => void) {}
        observe(target: Element) {
          this.target = target;
          observers.set(target, this.notify);
        }
        disconnect() {
          if (this.target) observers.delete(this.target);
        }
      },
    );
    const onLoadOlder = vi.fn();
    const onAtTail = vi.fn();
    const frames = fakeFrameClock();
    try {
      const { viewport, update } = renderScrollChat(
        {
          items: firstTurn,
          transcriptHasOlder: true,
          transcriptOffset: 1,
          olderTranscriptLoad: "idle",
          onLoadOlderTranscript: onLoadOlder,
          onReaderAtTailChange: onAtTail,
        },
        { scrollHeight: 441, clientHeight: 888 },
      );
      const portResize = () => observers.get(viewport);
      expect(portResize()).toBeTypeOf("function");

      viewport.scrollTop = 0;
      fireEvent.scroll(viewport);
      onAtTail.mockClear();

      fireEvent.click(screen.getByTestId("chat-scroll-top"));
      expect(onLoadOlder).toHaveBeenCalledTimes(1);
      expect(onAtTail).toHaveBeenCalledWith(false);

      update({ olderTranscriptLoad: "loading" });
      update({
        items: [firstRow, ...firstTurn],
        transcriptOffset: 0,
        transcriptHasOlder: false,
        olderTranscriptLoad: "idle",
      });
      expect(onAtTail).not.toHaveBeenCalledWith(true);
      expect(scrollTopButtonShown()).toBe(false);
      expect(scrollButtonShown()).toBe(false);

      // Shrink viewport 888 -> 300 (gap 141 >= 80): down arrow must appear without reporting tail or scrolling.
      Object.defineProperty(viewport, "clientHeight", {
        value: 300,
        configurable: true,
      });
      act(() => portResize()?.());
      expect(viewport.scrollTop).toBe(0);
      expect(scrollButtonShown()).toBe(true);
      expect(scrollTopButtonShown()).toBe(false);
      expect(onAtTail).not.toHaveBeenCalledWith(true);

      // Restore viewport 300 -> 888: held-at-first survives so tail is still not reported and before=1 is not repeated.
      Object.defineProperty(viewport, "clientHeight", {
        value: 888,
        configurable: true,
      });
      act(() => portResize()?.());
      expect(viewport.scrollTop).toBe(0);
      expect(scrollButtonShown()).toBe(false);
      expect(scrollTopButtonShown()).toBe(false);
      expect(onAtTail).not.toHaveBeenCalledWith(true);
      expect(onLoadOlder).toHaveBeenCalledTimes(1);

      // Surface tier switch also preserves held-at-first; real reader movement clears it.
      if (setPhone) {
        setPhone(false);
        expect(onAtTail).not.toHaveBeenCalledWith(true);
        setPhone(true);
        expect(onAtTail).not.toHaveBeenCalledWith(true);
      }

      // Real scroll movement away from 0 releases held-at-first and resumes tail reporting at bottom.
      Object.defineProperty(viewport, "clientHeight", {
        value: 300,
        configurable: true,
      });
      act(() => portResize()?.());
      viewport.scrollTop = 141;
      fireEvent.scroll(viewport);
      expect(onAtTail).toHaveBeenLastCalledWith(true);
      expect(scrollButtonShown()).toBe(false);
    } finally {
      cleanup();
      frames.restore();
      vi.unstubAllGlobals();
    }
  }
});

test("outgoing loading or fading chat hides and blocks scroll jump and older-page controls", () => {
  const onLoadOlder = vi.fn();
  const { viewport, update } = renderScrollChat({
    items: firstTurn,
    transcriptHasOlder: true,
    transcriptOffset: 80,
    olderTranscriptLoad: "idle",
    onLoadOlderTranscript: onLoadOlder,
  });
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  expect(scrollTopButtonShown()).toBe(true);
  expect(scrollButtonShown()).toBe(true);

  update({ sessionLoading: true, sessionFadingOut: true });
  expect(scrollTopButtonShown()).toBe(false);
  expect(scrollButtonShown()).toBe(false);
  fireEvent.click(screen.getByTestId("chat-scroll-top"));
  expect(onLoadOlder).not.toHaveBeenCalled();
});

test("keyboard scroll keys and touchmove on the up button cancel held jumps while preserving button activation and editable controls", () => {
  const onLoadOlder = vi.fn();
  const page2: TranscriptItem[] = [
    { type: "user_message", id: "m100", content: "page 2" },
    ...firstTurn,
  ];
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat({
      items: firstTurn,
      transcriptHasOlder: true,
      transcriptOffset: 197,
      olderTranscriptLoad: "idle",
      onLoadOlderTranscript: onLoadOlder,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);
    const up = screen.getByTestId("chat-scroll-top");
    const composer = screen.getByRole("textbox");

    for (const trigger of [
      () => {
        up.focus();
        fireEvent.keyDown(up, { key: "PageUp" });
      },
      () => {
        up.focus();
        fireEvent.keyDown(up, { key: "Home" });
      },
      () => {
        fireEvent.touchStart(up);
        fireEvent.touchMove(up);
      },
    ]) {
      onLoadOlder.mockClear();
      update({
        items: firstTurn,
        transcriptOffset: 197,
        transcriptHasOlder: true,
        olderTranscriptLoad: "idle",
      });
      fireEvent.click(up);
      expect(onLoadOlder).toHaveBeenCalledTimes(1);
      update({ olderTranscriptLoad: "loading" });

      trigger();

      // Resolving the held request must not issue another page or snap scrollTop to 0.
      update({
        items: page2,
        transcriptOffset: 117,
        transcriptHasOlder: true,
        olderTranscriptLoad: "idle",
      });
      frames.advance(460);
      expect(onLoadOlder).toHaveBeenCalledTimes(1);
      expect(viewport.scrollTop).toBe(800);
    }

    // Space/Enter on the button, a tap (touchStart without touchMove), and PageUp inside the composer do not cancel.
    onLoadOlder.mockClear();
    update({
      items: firstTurn,
      transcriptOffset: 197,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
    });
    fireEvent.click(up);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    update({ olderTranscriptLoad: "loading" });

    fireEvent.keyDown(up, { key: " " });
    fireEvent.keyDown(up, { key: "Enter" });
    fireEvent.touchStart(up);
    fireEvent.keyDown(composer, { key: "PageUp" });

    update({
      items: page2,
      transcriptOffset: 117,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
    });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
  } finally {
    frames.restore();
  }
});

test("scroll-to-top failure after content grew syncs down-button visibility while keeping offset and retry", () => {
  const onLoadOlder = vi.fn();
  const onAtTail = vi.fn();
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat({
      items: firstTurn,
      transcriptHasOlder: true,
      transcriptOffset: 80,
      olderTranscriptLoad: "idle",
      onLoadOlderTranscript: onLoadOlder,
      onReaderAtTailChange: onAtTail,
    });
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);
    expect(scrollButtonShown()).toBe(false);
    onAtTail.mockClear();

    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    expect(onAtTail).toHaveBeenLastCalledWith(false);
    update({ olderTranscriptLoad: "loading" });

    // Content grows while the older page request is in flight.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 2000,
      configurable: true,
    });
    update({
      items: [
        ...firstTurn,
        { type: "assistant_message", id: "a2", content: "grew while loading" },
      ],
    });

    // Request fails: keep scrollTop, sync down-button visibility, keep error banner, no tail release or retry loop.
    update({ olderTranscriptLoad: "error" });
    expect(viewport.scrollTop).toBe(800);
    expect(scrollButtonShown()).toBe(true);
    expect(scrollTopButtonShown()).toBe(true);
    expect(onAtTail).not.toHaveBeenCalledWith(true);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    const retry = within(screen.getByTestId("chat-scroll-top-error")).getByRole(
      "button",
      { name: "Retry" },
    );
    fireEvent.click(retry);
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
    expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();
  } finally {
    frames.restore();
  }
});

test("scroll-to-top failure survives anchor-compensation scrolls and resizes until explicit takeover or retry", () => {
  const observers = new Map<Element, () => void>();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private target?: Element;
      constructor(private readonly notify: ResizeObserverCallback) {}
      observe(target: Element) {
        this.target = target;
        observers.set(target, () =>
          this.notify([], this as unknown as ResizeObserver),
        );
      }
      disconnect() {
        if (this.target) observers.delete(this.target);
      }
    },
  );
  const onLoadOlder = vi.fn();
  const onAtTail = vi.fn();
  const page2: TranscriptItem[] = [
    { type: "user_message", id: "m117", content: "older page" },
    ...firstTurn,
  ];
  const frames = fakeFrameClock();
  try {
    const { viewport, update } = renderScrollChat(
      {
        items: firstTurn,
        transcriptHasOlder: true,
        transcriptOffset: 197,
        olderTranscriptLoad: "idle",
        onLoadOlderTranscript: onLoadOlder,
        onReaderAtTailChange: onAtTail,
      },
      { scrollHeight: 300, clientHeight: 400 },
    );
    viewport.scrollTop = 0;
    fireEvent.scroll(viewport);
    onAtTail.mockClear();

    // Start ↑ on a sparse initial page, load before=197, then immediately fail before=117.
    fireEvent.click(screen.getByTestId("chat-scroll-top"));
    expect(onLoadOlder).toHaveBeenCalledTimes(1);
    expect(onAtTail).toHaveBeenLastCalledWith(false);
    update({ olderTranscriptLoad: "loading" });
    update({
      items: page2,
      transcriptOffset: 117,
      transcriptHasOlder: true,
      olderTranscriptLoad: "idle",
    });
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
    update({ olderTranscriptLoad: "loading" });
    update({ olderTranscriptLoad: "error" });
    expect(screen.getByTestId("chat-scroll-top-error")).toBeInTheDocument();

    // Internal anchor compensation shifts scrollTop and fires pure scroll + ResizeObserver.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 2800,
      configurable: true,
    });
    viewport.scrollTop = 2400;
    fireEvent.scroll(viewport);
    act(() => {
      for (const notify of observers.values()) notify();
    });

    expect(screen.getByTestId("chat-scroll-top-error")).toBeInTheDocument();
    expect(onAtTail).not.toHaveBeenCalledWith(true);
    expect(onLoadOlder).toHaveBeenCalledTimes(2);

    // Retry still works, and a second failure stays through pure scroll events.
    fireEvent.click(
      within(screen.getByTestId("chat-scroll-top-error")).getByRole("button", {
        name: "Retry",
      }),
    );
    expect(onLoadOlder).toHaveBeenCalledTimes(3);
    expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();
    update({ olderTranscriptLoad: "loading" });
    update({ olderTranscriptLoad: "error" });
    expect(screen.getByTestId("chat-scroll-top-error")).toBeInTheDocument();
    viewport.scrollTop = 2300;
    fireEvent.scroll(viewport);
    expect(screen.getByTestId("chat-scroll-top-error")).toBeInTheDocument();

    // Explicit keyboard/pointer takeover dismisses the error without spuriously releasing tail,
    // and subsequent scroll at bottom resumes normal tail reporting.
    for (const takeOver of [
      () => fireEvent.wheel(viewport, { deltaY: -40 }),
      () => fireEvent.pointerDown(viewport),
      () => fireEvent.keyDown(window, { key: "PageUp" }),
    ]) {
      takeOver();
      expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();
      expect(onAtTail).not.toHaveBeenCalledWith(true);

      // Re-arm failure to verify the next input kind.
      fireEvent.click(screen.getByTestId("chat-scroll-top"));
      update({ olderTranscriptLoad: "loading" });
      update({ olderTranscriptLoad: "error" });
      expect(screen.getByTestId("chat-scroll-top-error")).toBeInTheDocument();
    }

    fireEvent.mouseDown(viewport);
    expect(screen.queryByTestId("chat-scroll-top-error")).toBeNull();
    viewport.scrollTop = 2400;
    fireEvent.scroll(viewport);
    expect(onAtTail).toHaveBeenLastCalledWith(true);
  } finally {
    frames.restore();
    vi.unstubAllGlobals();
  }
});

test("transcript column growth and collapse while not following updates arrow visibility without moving or releasing tail", () => {
  const observers = new Map<Element, () => void>();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private target?: Element;
      constructor(private readonly notify: () => void) {}
      observe(target: Element) {
        this.target = target;
        observers.set(target, this.notify);
      }
      disconnect() {
        if (this.target) observers.delete(this.target);
      }
    },
  );
  const onAtTail = vi.fn();
  try {
    const { container, viewport } = renderScrollChat(
      {
        items: firstTurn,
        transcriptHasOlder: true,
        transcriptOffset: 20,
        onReaderAtTailChange: onAtTail,
      },
      { scrollHeight: 1200, clientHeight: 400 },
    );
    const column = container.querySelector(".messages-inner")!;
    const columnResize = () => observers.get(column);
    expect(columnResize()).toBeTypeOf("function");

    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);
    expect(scrollButtonShown()).toBe(true);
    expect(onAtTail).toHaveBeenLastCalledWith(false);
    onAtTail.mockClear();

    // Content collapse brings the bottom into band: hide down arrow without moving or releasing tail.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 560,
      configurable: true,
    });
    act(() => columnResize()?.());
    expect(viewport.scrollTop).toBe(200);
    expect(scrollButtonShown()).toBe(false);
    expect(onAtTail).not.toHaveBeenCalledWith(true);

    // Content growth pushes the bottom out of band again: reveal down arrow without pulling reader.
    Object.defineProperty(viewport, "scrollHeight", {
      value: 1400,
      configurable: true,
    });
    act(() => columnResize()?.());
    expect(viewport.scrollTop).toBe(200);
    expect(scrollButtonShown()).toBe(true);
    expect(onAtTail).not.toHaveBeenCalledWith(true);
  } finally {
    vi.unstubAllGlobals();
  }
});

function stubPhoneTier() {
  const phone = Object.assign(new EventTarget(), { matches: true });
  vi.stubGlobal("matchMedia", (query: string) =>
    query === phoneMaxWidthMediaQuery
      ? phone
      : Object.assign(new EventTarget(), {
          matches: query === shellStackMaxWidthMediaQuery,
        }),
  );
  return (matches: boolean) => {
    act(() => {
      phone.matches = matches;
      phone.dispatchEvent(new Event("change"));
    });
  };
}

test("nonempty phone chat follows and jumps on #messages, not the document", async () => {
  stubPhoneTier();
  const frames = fakeFrameClock();
  const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    expect(document.documentElement.dataset.phoneChatScroll).toBe("inner");
    expect(
      viewport.parentElement?.style.getPropertyValue("--chat-composer-reserve"),
    ).toBe("0px");
    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);
    await waitFor(() => expect(scrollButtonShown()).toBe(true));
    viewport.scrollTop = 800;
    fireEvent.scroll(window);
    expect(scrollButtonShown()).toBe(true);
    viewport.scrollTop = 200;
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(220);
    expect(viewport.scrollTop).toBe(800);
    expect(scrollButtonShown()).toBe(false);
    expect(scrollTo).not.toHaveBeenCalled();
  } finally {
    cleanup();
    scrollTo.mockRestore();
    frames.restore();
    vi.unstubAllGlobals();
  }
});

test("phone chat sizes to the visual viewport and tears down on tier and hero transitions", () => {
  const setPhone = stubPhoneTier();
  const vv = Object.assign(new EventTarget(), {
    height: window.innerHeight - 300.75,
    offsetTop: 20.25,
    scale: 1,
  });
  vi.stubGlobal("visualViewport", vv);
  const root = document.documentElement;
  const height = () => root.style.getPropertyValue("--coddy-phone-chat-height");
  const inset = () => root.style.getPropertyValue("--coddy-keyboard-inset");
  try {
    const { rerender, unmount } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    expect(height()).toBe(`${window.innerHeight - 280}px`);
    expect(inset()).toBe("281px");

    vv.offsetTop += 30;
    act(() => vv.dispatchEvent(new Event("scroll")));
    expect(height()).toBe(`${window.innerHeight - 250}px`);
    expect(inset()).toBe("251px");

    vv.scale = 2;
    vv.height = 100;
    act(() => vv.dispatchEvent(new Event("resize")));
    expect(height()).toBe(`${window.innerHeight - 250}px`);
    expect(inset()).toBe("0px");
    vv.scale = 1;
    vv.height = Number.NaN;
    act(() => vv.dispatchEvent(new Event("resize")));
    expect(height()).toBe(`${window.innerHeight - 250}px`);
    expect(inset()).toBe("0px");

    vv.height = window.innerHeight - vv.offsetTop;
    setPhone(false);
    expect(root.dataset.phoneChatScroll).toBeUndefined();
    expect(height()).toBe("");
    act(() => vv.dispatchEvent(new Event("resize")));
    expect(height()).toBe("");
    setPhone(true);
    expect(root.dataset.phoneChatScroll).toBe("inner");
    expect(height()).toBe(`${window.innerHeight}px`);

    rerender(<ChatScreen {...scrollBase} items={[]} />);
    expect(root.dataset.phoneChatScroll).toBeUndefined();
    expect(height()).toBe("");
    expect(inset()).toBe("0px");
    rerender(<ChatScreen {...scrollBase} items={firstTurn} />);
    expect(root.dataset.phoneChatScroll).toBe("inner");
    unmount();
    act(() => vv.dispatchEvent(new Event("scroll")));
    expect(root.dataset.phoneChatScroll).toBeUndefined();
    expect(height()).toBe("");
    expect(inset()).toBe("");
  } finally {
    cleanup();
    vi.unstubAllGlobals();
  }
});

test("a phone chat without VisualViewport uses innerHeight and follows only while parked during dock resizes", () => {
  stubPhoneTier();
  vi.stubGlobal("visualViewport", undefined);
  const observers = new Map<Element, () => void>();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private target?: Element;
      constructor(private readonly notify: () => void) {}
      observe(target: Element) {
        this.target = target;
        observers.set(target, this.notify);
      }
      disconnect() {
        if (this.target) observers.delete(this.target);
      }
    },
  );
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    const height = () =>
      document.documentElement.style.getPropertyValue(
        "--coddy-phone-chat-height",
      );
    expect(height()).toBe(`${window.innerHeight}px`);
    vi.stubGlobal("innerHeight", 640);
    fireEvent.resize(window);
    expect(height()).toBe("640px");

    const resize = observers.get(viewport);
    expect(resize).toBeTypeOf("function");
    viewport.scrollTop = 800;
    fireEvent.scroll(viewport);
    Object.defineProperty(viewport, "clientHeight", { value: 250 });
    act(() => resize?.());
    expect(viewport.scrollTop).toBe(950);

    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);
    Object.defineProperty(viewport, "clientHeight", { value: 400 });
    act(() => resize?.());
    expect(viewport.scrollTop).toBe(200);
    expect(scrollButtonShown()).toBe(true);
  } finally {
    cleanup();
    vi.unstubAllGlobals();
  }
});

test("changing tier cancels pending writes to the old scrollport", () => {
  const setPhone = stubPhoneTier();
  setPhone(false);
  const frames = fakeFrameClock();
  const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    frames.advance(16); // One of the two document-follow frames is still pending.
    setPhone(true);
    expect(viewport.scrollTop).toBe(800);
    frames.advance(16);
    expect(scrollTo).not.toHaveBeenCalled();

    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    frames.advance(50);
    const jumpPosition = viewport.scrollTop;
    expect(jumpPosition).toBeGreaterThan(200);
    expect(jumpPosition).toBeLessThan(800);
    setPhone(false);
    frames.advance(500);
    frames.advance(16);
    expect(viewport.scrollTop).toBe(jumpPosition);
    expect(scrollTo).toHaveBeenCalled();
  } finally {
    cleanup();
    scrollTo.mockRestore();
    frames.restore();
    vi.unstubAllGlobals();
  }
});

test("Telegram phone chat keeps document scrolling and the keyboard inset", () => {
  stubPhoneTier();
  vi.stubGlobal(
    "visualViewport",
    Object.assign(new EventTarget(), {
      height: window.innerHeight - 300,
      offsetTop: 0,
      scale: 1,
    }),
  );
  const root = document.documentElement;
  root.dataset.telegramMiniApp = "true";
  try {
    const { container } = render(
      <ChatScreen {...scrollBase} items={firstTurn} />,
    );
    expect(root.dataset.phoneChatScroll).toBeUndefined();
    expect(root.style.getPropertyValue("--coddy-phone-chat-height")).toBe("");
    expect(root.style.getPropertyValue("--coddy-keyboard-inset")).toBe("300px");
    const viewport = transcriptViewport(container, {
      scrollHeight: 1200,
      clientHeight: 400,
    });
    viewport.scrollTop = 200;
    fireEvent.scroll(viewport);
    expect(scrollButtonShown()).toBe(false);
  } finally {
    cleanup();
    delete root.dataset.telegramMiniApp;
    vi.unstubAllGlobals();
  }
});

// The live line and the chip share one count of running tasks (taskStatus.ts).
function turnLineScreen(
  over: Partial<React.ComponentProps<typeof ChatScreen>>,
): React.ReactElement {
  const finished: BackgroundTask = {
    id: "bg_1",
    session_id: "sess_turn",
    kind: "command",
    label: "go build ./...",
    command: "go build ./...",
    status: "succeeded",
    started_at: "2026-09-18T10:00:00Z",
    timeout_seconds: 900,
    output_bytes: 0,
    output_truncated: false,
    elapsed_seconds: 5,
    overdue: false,
    running: false,
  };
  return (
    <ChatScreen
      title="Build"
      sessionId="sess_turn"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[{ type: "user_message", id: "u1", content: "build it" }]}
      draft=""
      tokenUsage={null}
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      onDraftChange={() => {}}
      onSend={() => {}}
      generating={true}
      onStop={() => {}}
      backgroundTasks={[finished]}
      onOpenBackgroundTasks={() => {}}
      {...over}
    />
  );
}

test("the live line of a running turn carries the server's clock and token count", () => {
  render(
    turnLineScreen({
      turnProgress: {
        startedAtMs: Date.now() - 125_000,
        outputTokens: 1_200,
        estimated: true,
      },
    }),
  );
  expect(screen.getByTestId("typing-dots-turn-elapsed").textContent).toBe(
    "2m 05s",
  );
  expect(screen.getByTestId("typing-dots-turn-tokens").textContent).toBe(
    "1.2k tokens",
  );
});

test("until the server reports progress the turn clock counts from the user's message", () => {
  render(
    turnLineScreen({
      items: [
        {
          type: "user_message",
          id: "u1",
          content: "build it",
          createdAtUtc: new Date(Date.now() - 57_000).toISOString(),
        },
      ],
    }),
  );
  expect(screen.getByTestId("typing-dots-turn-elapsed").textContent).toBe(
    "57s",
  );
  expect(screen.queryByTestId("typing-dots-turn-tokens")).toBeNull();
});

test("the live line of a running turn names the running tasks and opens the Tasks panel", () => {
  const onOpen = vi.fn();
  const running: BackgroundTask = {
    id: "bg_2",
    session_id: "sess_turn",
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
  };
  const system: BackgroundTask = {
    ...running,
    id: "bg_3",
    kind: "agent",
    agent: { name: "goal-verifier", system: true },
  };
  const memory: BackgroundTask = {
    ...running,
    id: "bg_4",
    kind: "agent",
    agent: { name: "memory" },
  };
  render(
    turnLineScreen({
      backgroundTasks: [running, system, memory],
      onOpenBackgroundTasks: onOpen,
    }),
  );
  // A spawned memory child is an ordinary agent task and is counted; only the
  // runtime's own system tasks are left out.
  expect(screen.getByTestId("typing-dots-turn-tasks").textContent).toBe(
    "2 running tasks",
  );
  fireEvent.click(screen.getByTestId("typing-dots-turn-tasks"));
  expect(onOpen).toHaveBeenCalledTimes(1);
});

test("the transcript ends with the conversation: the way to the tasks is the header control", () => {
  render(turnLineScreen({ generating: false }));
  expect(screen.queryByTestId("bgtask-chip")).toBeNull();
  expect(screen.getByTestId("chat-views-tasks")).toBeInTheDocument();
});

test("the Tasks button opens the Tasks panel and puts it away again", () => {
  const onOpen = vi.fn();
  const onClose = vi.fn();
  const { rerender } = render(
    turnLineScreen({
      generating: false,
      onOpenBackgroundTasks: onOpen,
      onCloseBackgroundTasks: onClose,
    }),
  );
  fireEvent.click(screen.getByTestId("chat-views-tasks"));
  expect(onOpen).toHaveBeenCalledTimes(1);
  rerender(
    turnLineScreen({
      generating: false,
      onOpenBackgroundTasks: onOpen,
      onCloseBackgroundTasks: onClose,
      backgroundTasksOpen: true,
    }),
  );
  fireEvent.click(screen.getByTestId("chat-views-tasks"));
  expect(onClose).toHaveBeenCalledTimes(1);
  expect(onOpen).toHaveBeenCalledTimes(1);
});

/** What git reports for the session's folder: n changed files. */
function stubSessionChanges(n: number, vcs = "git") {
  const fetchMock = vi.fn(async (input: unknown) => {
    const url = String(input);
    if (url.includes("/changes")) {
      return new Response(
        JSON.stringify({
          sessionId: "sess_turn",
          vcs,
          files: Array.from({ length: n }, (_, i) => ({
            path: `f${i}.txt`,
            status: "modified",
            additions: 1,
            deletions: 0,
            binary: false,
            truncated: false,
          })),
          totals: { files: n, additions: n, deletions: 0 },
          skipped: 0,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response("{}", { status: 404 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

// The edits open from git's count in the bar over the composer, which is
// there only while git reports changes; the header has no Edits button.
test("the count of the edits is there only while git reports changes", async () => {
  stubSessionChanges(0);
  const { unmount } = render(turnLineScreen(workspaceProps(true)));
  await screen.findByTestId("workspace-bar");
  await act(async () => new Promise((r) => setTimeout(r, 20)));
  expect(screen.queryByTestId("workspace-bar-edits")).toBeNull();
  expect(screen.queryByTestId("chat-views-edits")).toBeNull();
  unmount();
  stubSessionChanges(2);
  render(turnLineScreen(workspaceProps(true)));
  await screen.findByTestId("workspace-bar-edits");
  expect(screen.queryByTestId("chat-views-edits")).toBeNull();
  vi.unstubAllGlobals();
});

const repoCtx = {
  path: "/home/me/src/coddy-agent",
  name: "coddy-agent",
  is_git_repo: true,
  is_worktree: false,
  repo_root: "/home/me/src/coddy-agent",
  branch: "feat/session-changes",
  branches: ["main", "feat/session-changes"],
};

function workspaceProps(locked: boolean) {
  return {
    generating: false,
    onOpenEdits: () => {},
    workspaceCtx: repoCtx,
    workspaceLocked: locked,
    worktreePref: false,
    onWorkspacePickFolder: () => {},
    onWorkspacePickBranch: () => {},
    onWorktreeToggle: () => {},
  };
}

test("a linked worktree's plate has no exit button and still opens the edits", async () => {
  stubSessionChanges(2);
  const onOpenEdits = vi.fn();
  const onSend = vi.fn();
  try {
    render(
      turnLineScreen({
        ...workspaceProps(true),
        workspaceCtx: {
          ...repoCtx,
          path: "/home/me/src/coddy-agent/.coddy/worktrees/feat-session-changes",
          name: "feat-session-changes",
          is_worktree: true,
        },
        onOpenEdits,
        onSend,
      }),
    );
    const edits = await screen.findByTestId("workspace-bar-edits");
    fireEvent.click(edits);
    expect(onOpenEdits).toHaveBeenCalledTimes(1);
    expect(onSend).not.toHaveBeenCalled();
    expect(screen.queryByTestId("workspace-bar-leave")).toBeNull();
    expect(screen.queryByTestId("leave-worktree-dialog")).toBeNull();
    expect(
      within(screen.getByTestId("workspace-bar")).getAllByRole("button"),
    ).toEqual([
      screen.getByRole("button", {
        name: "Commit history: feat/session-changes",
      }),
      edits,
    ]);
  } finally {
    vi.unstubAllGlobals();
  }
});

// Once the chat runs, where it works is a fact: a plate joined to the top of
// the composer card names the repository and the branch and counts git's
// changes at its right edge, and the composer carries no workspace chips.
test("a running chat names its repository, branch and changes over the composer", async () => {
  stubSessionChanges(2);
  const onOpenEdits = vi.fn();
  render(turnLineScreen({ ...workspaceProps(true), onOpenEdits }));
  const bar = screen.getByTestId("workspace-bar");
  expect(within(bar).getByTestId("workspace-bar-repo").textContent).toBe(
    "coddy-agent",
  );
  expect(within(bar).getByTestId("workspace-bar-branch").textContent).toBe(
    "feat/session-changes",
  );
  const edits = await within(bar).findByTestId("workspace-bar-edits");
  expect(edits.textContent).toBe("+2−0");
  fireEvent.click(edits);
  expect(onOpenEdits).toHaveBeenCalledWith();
  // The plate is the card's top: right before it, the card joined to it, and
  // the card has no folder chips.
  const card = document.querySelector(".composer-card")!;
  expect(bar.nextElementSibling).toBe(card);
  expect(card).toHaveClass("composer-card--joined");
  // The count is the last thing on the plate, at its right edge.
  expect(bar.lastElementChild).toBe(edits);
  expect(screen.queryByTestId("composer-workspace-chip")).toBeNull();
  expect(screen.queryByTestId("composer-branch-chip")).toBeNull();
  expect(screen.queryByTestId("composer-files")).toBeNull();
  vi.unstubAllGlobals();
});

// The plate is git's: a running chat in a folder outside any repository has
// no branch and no count to show, so it has no plate at all.
test("a running chat in a folder with no git has no plate over the composer", () => {
  stubSessionChanges(0);
  const plain = {
    path: "/tmp/plain",
    name: "plain",
    is_git_repo: false,
    is_worktree: false,
  };
  render(turnLineScreen({ ...workspaceProps(true), workspaceCtx: plain }));
  expect(screen.queryByTestId("workspace-bar")).toBeNull();
  expect(document.querySelector(".composer-card")).not.toHaveClass(
    "composer-card--joined",
  );
  vi.unstubAllGlobals();
});

// Before the first message the plate over the composer is a choice: the
// folder and the branch are picks, the worktree a checkbox, and git's count
// waits for the chat to start.
test("before the chat starts the folder, branch and worktree are picks on the plate", () => {
  stubSessionChanges(2);
  render(turnLineScreen(workspaceProps(false)));
  const plate = screen.getByTestId("workspace-bar");
  expect(plate).toHaveClass("workspace-bar--pick");
  expect(within(plate).getByTestId("composer-workspace-chip").tagName).toBe(
    "BUTTON",
  );
  expect(within(plate).getByTestId("composer-branch-chip").tagName).toBe(
    "BUTTON",
  );
  expect(within(plate).getByTestId("composer-worktree-checkbox")).toBeTruthy();
  expect(within(plate).queryByTestId("workspace-bar-edits")).toBeNull();
  vi.unstubAllGlobals();
});

test("the turn has ended and its tasks have not: the tail keeps the dots and the count", () => {
  const onOpen = vi.fn();
  const running: BackgroundTask = {
    id: "bg_4",
    session_id: "sess_turn",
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
  };
  render(
    turnLineScreen({
      generating: false,
      backgroundTasks: [running],
      onOpenBackgroundTasks: onOpen,
    }),
  );
  expect(screen.getByTestId("typing-dots")).toBeInTheDocument();
  expect(screen.getByTestId("typing-dots-turn-tasks").textContent).toBe(
    "1 running task",
  );
  // No turn to time: the clock and the tokens are not on this line.
  expect(screen.queryByTestId("typing-dots-turn-elapsed")).toBeNull();
  expect(screen.queryByTestId("typing-dots-turn-tokens")).toBeNull();
  fireEvent.click(screen.getByTestId("typing-dots-turn-tasks"));
  expect(onOpen).toHaveBeenCalledTimes(1);
});

test("a finished turn whose tasks have finished too leaves the tail quiet", () => {
  render(turnLineScreen({ generating: false }));
  expect(screen.queryByTestId("typing-dots")).toBeNull();
});

// Issue #338. jsdom lays nothing out, so the transcript window stays off here
// and every row renders; what is left to hold is the control at the top.
test("the top of a transcript with history above offers it, says it is loading, and retries", () => {
  const onLoadOlder = vi.fn();
  const { rerender } = render(
    <ChatScreen
      {...scrollBase}
      items={firstTurn}
      transcriptHasOlder={true}
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={onLoadOlder}
    />,
  );
  const control = screen.getByTestId("transcript-earlier");
  // It stands above the first row, inside the transcript's column.
  expect(control.parentElement?.classList.contains("messages-inner")).toBe(
    true,
  );
  expect(control.nextElementSibling?.getAttribute("data-row-id")).toBe("u1");
  fireEvent.click(
    screen.getByRole("button", { name: "Show earlier messages" }),
  );
  expect(onLoadOlder).toHaveBeenCalledTimes(1);

  rerender(
    <ChatScreen
      {...scrollBase}
      items={firstTurn}
      transcriptHasOlder={true}
      olderTranscriptLoad="loading"
      onLoadOlderTranscript={onLoadOlder}
    />,
  );
  expect(screen.getByRole("status")).toHaveTextContent(
    "Loading earlier messages…",
  );

  rerender(
    <ChatScreen
      {...scrollBase}
      items={firstTurn}
      transcriptHasOlder={true}
      olderTranscriptLoad="error"
      onLoadOlderTranscript={onLoadOlder}
    />,
  );
  expect(screen.getByRole("alert")).toHaveTextContent(
    "Earlier messages did not load.",
  );
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(onLoadOlder).toHaveBeenCalledTimes(2);
});

test("a transcript holding its whole history has nothing above it", () => {
  render(<ChatScreen {...scrollBase} items={firstTurn} />);
  expect(screen.queryByTestId("transcript-earlier")).toBeNull();
});

test("the reader reaching the newest message is reported, and leaving it too", () => {
  const onAtTail = vi.fn();
  const { container } = render(
    <ChatScreen
      {...scrollBase}
      items={firstTurn}
      onReaderAtTailChange={onAtTail}
    />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  expect(onAtTail).toHaveBeenLastCalledWith(false);
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);
  expect(onAtTail).toHaveBeenLastCalledWith(true);
});

/** jsdom has no layout for a range; the quote button needs a box to stand by. */
function stubRangeBox() {
  const had = Object.getOwnPropertyDescriptor(
    Range.prototype,
    "getBoundingClientRect",
  );
  Object.defineProperty(Range.prototype, "getBoundingClientRect", {
    configurable: true,
    value: () =>
      ({
        top: 300,
        bottom: 320,
        left: 100,
        right: 300,
        width: 200,
        height: 20,
        x: 100,
        y: 300,
        toJSON: () => ({}),
      }) as DOMRect,
  });
  return () => {
    if (had)
      Object.defineProperty(Range.prototype, "getBoundingClientRect", had);
    else
      delete (Range.prototype as { getBoundingClientRect?: unknown })
        .getBoundingClientRect;
  };
}

function selectText(node: Node) {
  const range = document.createRange();
  range.selectNodeContents(node);
  const sel = document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
  act(() => {
    document.dispatchEvent(new Event("selectionchange"));
  });
}

test("selecting text in an answer offers Quote, which adds it to the draft as a quote after what is already there", async () => {
  const restore = stubRangeBox();
  const onDraftChange = vi.fn();
  try {
    render(
      <ChatScreen
        {...scrollBase}
        title="Flushing"
        draft="Why is that?"
        onDraftChange={onDraftChange}
        items={[
          { type: "user_message", id: "u1", content: "how does it stream" },
          {
            type: "assistant_message",
            id: "a1",
            content: "The stream must flush after every frame.",
          },
        ]}
      />,
    );

    // The chat's title is not the transcript: nothing to quote there.
    selectText(screen.getByText("Flushing"));
    await new Promise((r) => setTimeout(r, 200));
    expect(screen.queryByRole("button", { name: "Quote" })).toBeNull();

    selectText(screen.getByText("The stream must flush after every frame."));
    const quote = await screen.findByRole("button", { name: "Quote" });
    expect(quote).toHaveAttribute(
      "title",
      "Quote the selected text in your message",
    );
    fireEvent.click(quote);

    expect(onDraftChange).toHaveBeenCalledWith(
      "Why is that?\n\n> The stream must flush after every frame.\n\n",
    );
    expect(document.getSelection()?.rangeCount ?? 0).toBe(0);
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Quote" })).toBeNull(),
    );
  } finally {
    restore();
    document.getSelection()?.removeAllRanges();
  }
});

test("the expand control stands under the jump to the newest message, which an expanded composer hides, and another chat opens folded", async () => {
  const { container, rerender } = render(
    <ChatScreen {...scrollBase} items={firstTurn} />,
  );
  const viewport = transcriptViewport(container, {
    scrollHeight: 1200,
    clientHeight: 400,
  });
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);
  const expand = screen.getByTestId("composer-expand");
  // Its own circle in the composer's column, in the slot right over the
  // composer; the stylesheet puts the jump a slot higher when it is there.
  const dock = expand.closest(".chat-bottom-inner");
  expect(dock).not.toBeNull();
  expect(expand.closest(".composer-card")).toBeNull();
  expect(expand).toHaveAccessibleName("Expand the message field");
  expect(expand).toHaveAttribute("aria-pressed", "false");
  const up = screen.getByRole("button", {
    name: "Scroll to the first message",
  });
  expect(up.parentElement).toBe(dock);
  expect(up).toHaveAttribute("title", "Scroll to the first message");

  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  await waitFor(() => expect(scrollButtonShown()).toBe(true));
  expect(screen.getByTestId("chat-scroll-bottom").parentElement).toBe(dock);

  // Expanded, the transcript is under the composer: both jumps are hidden and inert.
  fireEvent.click(expand);
  expect(expand).toHaveAccessibleName("Collapse the message field");
  expect(expand).toHaveAttribute("aria-pressed", "true");
  expect(scrollButtonShown()).toBe(false);
  expect(scrollTopButtonShown()).toBe(false);
  expect(up).toHaveAttribute("aria-hidden", "true");
  expect(up).toHaveAttribute("tabindex", "-1");
  expect(up.hasAttribute("inert")).toBe(true);
  expect(container.querySelector(".composer-wrap--expanded")).not.toBeNull();

  rerender(
    <ChatScreen
      {...scrollBase}
      sessionId="s2"
      items={[{ type: "user_message", id: "s2-u1", content: "another chat" }]}
    />,
  );
  expect(screen.getByTestId("composer-expand")).toHaveAttribute(
    "aria-pressed",
    "false",
  );
  expect(container.querySelector(".composer-wrap--expanded")).toBeNull();
});
test("conditional composer controls follow the child, not the parent", () => {
  const props = {
    ...scrollBase,
    items: firstTurn,
    sessionId: "child-a",
    onSubagentMessage: async () => {},
    llmModel: "local/parent",
    llmModelMultimodal: true,
    toolsetControl: {
      value: "parent-tools",
      choices: ["parent-tools"],
      onChange: vi.fn(),
    },
    serviceTierControl: { value: "flex", choices: ["flex"], onChange: vi.fn() },
    subagentTranscript: {
      ...childTranscript,
      directMessage: true,
      model: "local/child",
      toolset: "child-tools",
      toolsetChoices: ["child-tools", "default"],
      serviceTier: "fast",
      serviceTierChoices: ["default", "fast"],
    },
  };
  const { rerender } = render(
    <ChatScreen
      {...props}
      subagentModelCapabilities={{ multimodal: true, imageGeneration: true }}
    />,
  );
  expect(screen.getByTestId("composer-toolset")).toHaveTextContent(
    "child-tools",
  );
  expect(screen.getByTestId("composer-toolset")).toBeDisabled();
  expect(
    screen.getByRole("button", { name: /fast, service tier/i }),
  ).toBeDisabled();
  expect(screen.getByTestId("composer-imagegen")).toBeDisabled();
  expect(screen.getByTestId("composer-attach-btn")).toBeEnabled();

  rerender(
    <ChatScreen
      {...props}
      sessionId="child-b"
      subagentTranscript={{
        ...childTranscript,
        directMessage: true,
        model: "local/text",
      }}
    />,
  );
  expect(screen.queryByTestId("composer-toolset")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /service tier/i }),
  ).not.toBeInTheDocument();
  expect(screen.queryByTestId("composer-imagegen")).not.toBeInTheDocument();
  expect(screen.getByTestId("composer-attach-btn")).toBeEnabled();
});

test("child drafts and quotes stay with their own session", async () => {
  const restore = stubRangeBox();
  const props = {
    ...scrollBase,
    items: firstTurn,
    subagentTranscript: { ...childTranscript, directMessage: true },
    onSubagentMessage: async () => {},
  };
  try {
    const { rerender } = render(<ChatScreen {...props} sessionId="A" />);
    fireEvent.change(screen.getByRole("textbox"), {
      target: { value: "draft A" },
    });
    rerender(<ChatScreen {...props} sessionId="B" />);
    selectText(screen.getByText("a very long answer"));
    fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
    expect(screen.getByRole("textbox")).toHaveValue("> a very long answer\n\n");
    rerender(<ChatScreen {...props} sessionId="A" />);
    expect(screen.getByRole("textbox")).toHaveValue("draft A");
    rerender(<ChatScreen {...props} sessionId="B" />);
    expect(screen.getByRole("textbox")).toHaveValue("> a very long answer\n\n");
  } finally {
    restore();
    document.getSelection()?.removeAllRanges();
  }
});

test("a delayed child send does not disable or clear another child's draft", async () => {
  let release!: () => void;
  const onSubagentMessage = vi.fn(
    () =>
      new Promise<void>((resolve) => {
        release = resolve;
      }),
  );
  const props = {
    ...scrollBase,
    items: firstTurn,
    subagentTranscript: { ...childTranscript, directMessage: true },
    onSubagentMessage,
  };
  const { rerender } = render(<ChatScreen {...props} sessionId="A" />);
  fireEvent.change(screen.getByRole("textbox"), {
    target: { value: "draft A" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  rerender(<ChatScreen {...props} sessionId="B" />);
  const input = screen.getByRole("textbox");
  expect(input).not.toBeDisabled();
  fireEvent.change(input, { target: { value: "draft B" } });
  await act(async () => release());
  expect(input).toHaveValue("draft B");
  rerender(<ChatScreen {...props} sessionId="A" />);
  expect(screen.getByRole("textbox")).toHaveValue("");
});

test("an accepted send preserves a newer quoted revision of the same draft", async () => {
  const restore = stubRangeBox();
  let release!: () => void;
  const onSubagentMessage = () =>
    new Promise<void>((resolve) => {
      release = resolve;
    });
  const props = {
    ...scrollBase,
    items: firstTurn,
    subagentTranscript: { ...childTranscript, directMessage: true },
    onSubagentMessage,
  };
  try {
    render(<ChatScreen {...props} sessionId="A" />);
    fireEvent.change(screen.getByRole("textbox"), {
      target: { value: "draft A" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    selectText(screen.getByText("a very long answer"));
    fireEvent.click(await screen.findByRole("button", { name: "Quote" }));
    await act(async () => release());
    expect(screen.getByRole("textbox")).toHaveValue(
      "draft A\n\n> a very long answer\n\n",
    );
  } finally {
    restore();
    document.getSelection()?.removeAllRanges();
  }
});

test("child attachment drafts stay with their session", () => {
  const props = {
    ...scrollBase,
    items: firstTurn,
    subagentTranscript: { ...childTranscript, directMessage: true },
    onSubagentMessage: async () => {},
  };
  const { rerender } = render(<ChatScreen {...props} sessionId="A" />);
  fireEvent.change(screen.getByTestId("composer-file-input"), {
    target: { files: [new File(["x"], "a.txt", { type: "text/plain" })] },
  });
  expect(screen.getByText("a.txt")).toBeInTheDocument();
  rerender(<ChatScreen {...props} sessionId="B" />);
  expect(screen.queryByText("a.txt")).not.toBeInTheDocument();
  rerender(<ChatScreen {...props} sessionId="A" />);
  expect(screen.getByText("a.txt")).toBeInTheDocument();
});

test("direct-message child opens its own context breakdown without compaction", () => {
  const refresh = vi.fn();
  render(
    <ChatScreen
      {...scrollBase}
      sessionId="child-context"
      items={firstTurn}
      subagentTranscript={{
        ...childTranscript,
        directMessage: true,
        model: "local/child",
      }}
      onSubagentMessage={async () => {}}
      contextModels={[
        { id: "local/child", maxContextTokens: 200000 },
        { id: "local/parent", maxContextTokens: 1000000 },
      ]}
      sessionContextWindow={{ model: "local/child", tokens: 200000 }}
      maxContextTokens={1000000}
      contextBreakdown={childBreakdown}
      onContextRingOpen={refresh}
      compactionSettings={{ enabled: true, autoEnabled: true, threshold: 80 }}
    />,
  );
  const ring = screen.getByTestId("composer-context-ring-host");
  expect(ring).toHaveAttribute("role", "button");
  expect(ring).toHaveAccessibleName(/context usage/i);
  expect(ring).not.toHaveAttribute("aria-disabled");
  expect(screen.getByRole("tooltip")).toHaveTextContent("200k");
  fireEvent.keyDown(ring, { key: "Enter" });
  expect(refresh).toHaveBeenCalledOnce();
  expect(screen.getByTestId("context-breakdown-usage-row")).toHaveTextContent(
    "200k",
  );
  expect(screen.getByTestId("context-breakdown-compact")).toBeDisabled();
});
