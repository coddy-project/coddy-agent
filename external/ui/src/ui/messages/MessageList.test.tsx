import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { MessageList } from "./MessageList";
import type { TranscriptItem } from "../chat/types";
import { stripCoddyAttachmentsForUserDisplay } from "../skills/stripCoddyAttachments";

vi.mock("../skills/stripCoddyAttachments", { spy: true });

afterEach(() => cleanup());

test.each(["background_wait", "background_output", "background_stop"])(
  "%s resolves a task only in the displayed session",
  (title) => {
    const items: TranscriptItem[] = [
      {
        id: "t",
        type: "tool_call",
        toolCallId: "call",
        title,
        status: "in_progress",
        argsText: '{"task_id":"bg_1","timeout_seconds":10}',
      },
    ];
    const task = {
      id: "bg_1",
      session_id: "other",
      kind: "agent",
      label: "agent general: Review the patch",
      agent: { name: "general" },
      status: "running" as const,
      started_at: "2026-01-01T00:00:00Z",
      timeout_seconds: 300,
      output_bytes: 0,
      output_truncated: false,
      elapsed_seconds: 1,
      overdue: false,
      running: true,
    };
    const { rerender } = render(
      <MessageList
        items={items}
        sessionId="current"
        backgroundTasks={[task]}
      />,
    );
    fireEvent.click(screen.getByLabelText("Tool summary"));
    expect(screen.queryByText("Review the patch")).toBeNull();
    rerender(
      <MessageList
        items={items}
        sessionId="current"
        backgroundTasks={[{ ...task, session_id: "current" }]}
      />,
    );
    expect(screen.getByText("Review the patch")).toBeInTheDocument();
    expect(screen.getByText("general")).toBeInTheDocument();
    rerender(
      <MessageList items={items} sessionId="current" backgroundTasks={[]} />,
    );
    expect(screen.queryByText("Review the patch")).toBeNull();
    expect(screen.getByTestId("tool-summary-target")).toHaveTextContent("bg_1");
    const card = screen.getByTestId("structured-tool-card");
    expect(card).toHaveTextContent("10s");
    expect(card).not.toHaveTextContent("bg_1");
  },
);

test("renders system error notice", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    {
      id: "s1",
      type: "system_notice",
      level: "error",
      message: "LLM error: context exceeded",
    },
  ];

  render(<MessageList items={items} />);

  expect(screen.getByRole("alert")).toBeInTheDocument();
  expect(screen.getByText("System")).toBeInTheDocument();
  expect(screen.getByText("LLM error: context exceeded")).toBeInTheDocument();
});

test("renders user, assistant, and tool call items", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    { id: "a1", type: "assistant_message", content: "Hi" },
    {
      id: "t1",
      type: "tool_call",
      toolCallId: "call_1",
      title: "read_file",
      kind: "read",
      status: "completed",
      argsText: '{"path":"a.txt"}',
      resultText: "OK",
    },
  ];

  render(<MessageList items={items} />);

  expect(screen.getByText("Hello")).toBeInTheDocument();
  expect(screen.getByText("Hi")).toBeInTheDocument();
  expect(screen.getByText("read_file")).toBeInTheDocument();
  expect(screen.getByLabelText("Tool summary")).toBeInTheDocument();
});

test("permission preview uses the matching tool call arguments", () => {
  const patch = [
    "--- a/src/app.ts",
    "+++ b/src/app.ts",
    "@@ -1,2 +1,2 @@",
    "-oldValue();",
    "+newValue();",
    " keep();",
  ].join("\n");
  const permissionPayload = {
    sessionId: "sess_x",
    toolCall: {
      toolCallId: "call_patch",
      title: "Run: apply_patch",
      kind: "write",
      content: [
        {
          type: "content",
          content: { type: "text", text: "Update the requested component" },
        },
      ],
    },
    options: [
      { optionId: "allow", name: "Allow", kind: "allow_once" },
      { optionId: "allow_always", name: "Allow always", kind: "allow_always" },
      { optionId: "reject", name: "Reject", kind: "reject_once" },
    ],
  };
  const items: TranscriptItem[] = [
    {
      id: "tool_patch",
      type: "tool_call",
      toolCallId: "call_patch",
      title: "apply_patch",
      kind: "write",
      status: "in_progress",
      argsText: JSON.stringify({ path: "src/app.ts", patch }),
    },
    {
      id: "permission_patch",
      type: "permission_prompt",
      payload: permissionPayload,
    },
  ];

  render(<MessageList items={items} />);

  expect(screen.getByText("Apply this patch?")).toBeTruthy();
  const approvalDiff = within(
    screen.getByTestId("permission-prompt-card"),
  ).getByLabelText("Patch preview");
  expect(within(approvalDiff).getByText("oldValue();")).toBeTruthy();
  expect(within(approvalDiff).getByText("newValue();")).toBeTruthy();
  expect(screen.queryByText("Update the requested component")).toBeNull();
});

test("Run plan stays disabled until the turn ends", () => {
  const items: TranscriptItem[] = [
    {
      id: "p1",
      type: "plan_document",
      slug: "demo-plan",
      name: "Demo plan",
      overview: "Short overview",
      content: "# Hello\n\nSteps",
      expanded: true,
    },
  ];
  const onRun = vi.fn();
  const onDiscard = vi.fn();

  const props = {
    items,
    sessionId: "sess_1",
    onPlanDocumentRun: onRun,
    onPlanDocumentDiscard: onDiscard,
  };
  const { rerender } = render(<MessageList {...props} />);
  const run = screen.getByRole("button", { name: /run plan/i });
  fireEvent.click(run);
  expect(onRun).toHaveBeenCalledWith("demo-plan");
  rerender(<MessageList {...props} generating />);
  expect(run).toBeDisabled();
  fireEvent.click(run);
  expect(onRun).toHaveBeenCalledTimes(1);
  expect(screen.getByRole("button", { name: /discard/i })).toBeEnabled();

  rerender(<MessageList {...props} generating={false} />);
  expect(run).toBeEnabled();
  fireEvent.click(screen.getByRole("button", { name: /discard/i }));
  expect(onDiscard).toHaveBeenCalledWith("p1", "demo-plan");
});

test("plan document on a read-only transcript renders without Run plan and Discard", () => {
  // A subagent child transcript passes neither handler (like onEdit), so the
  // card must not show controls that would do nothing.
  const items: TranscriptItem[] = [
    {
      id: "p1",
      type: "plan_document",
      slug: "demo-plan",
      name: "Demo plan",
      overview: "Short overview",
      content: "# Hello\n\nSteps",
      expanded: true,
    },
  ];

  render(<MessageList items={items} sessionId="sess_0a1b2c" />);

  expect(screen.getByText("Demo plan")).toBeInTheDocument();
  expect(document.querySelector(".plan-document-card--readonly")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /run plan/i })).toBeNull();
  expect(screen.queryByRole("button", { name: /discard/i })).toBeNull();
});

// The live line is on screen for the whole turn and always says what is happening,
// in general words at least: it used to drop its text under a reasoning row and to
// vanish altogether once the turn had written any text, which read as a turn that
// had stopped.
test("the live line names reasoning under a reasoning row", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
    {
      id: "t1",
      type: "thinking",
      status: "in_progress",
      content: "weighing the options",
      startedAtMs: Date.now() - 4000,
    },
  ];

  render(<MessageList items={items} generating />);

  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Thinking…",
  );
});

test("the live line stays while the answer streams and names it", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
    {
      id: "a1",
      type: "assistant_message",
      content: "The price",
      streaming: true,
    },
  ];

  render(<MessageList items={items} generating />);

  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Writing the answer",
  );
});

test("the live line stays under text written earlier in the turn", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
    {
      id: "a1",
      type: "assistant_message",
      content: "Checking.",
      streaming: true,
    },
    {
      id: "t1",
      type: "tool_call",
      toolCallId: "tc1",
      title: "webfetch",
      status: "in_progress",
      argsText: '{"url":"https://coddy.dev/"}',
      startedAtMs: Date.now(),
    },
  ];

  render(<MessageList items={items} generating />);

  expect(screen.getByTestId("typing-dots")).toBeInTheDocument();
  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Fetching a page",
  );
});

test("a finished turn carries no live line", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
    { id: "a1", type: "assistant_message", content: "Done." },
  ];

  render(<MessageList items={items} />);

  expect(screen.queryByTestId("typing-dots")).toBeNull();
});

test("the live line still speaks when the transcript is not already saying it", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
  ];

  render(<MessageList items={items} generating />);

  expect(screen.getByTestId("typing-dots-status")).toBeInTheDocument();
});

test("tool call message uses thinking-row wrapper next to thinking row", () => {
  const items: TranscriptItem[] = [
    {
      id: "t1",
      type: "tool_call",
      toolCallId: "call_1",
      title: "write_file",
      kind: "write",
      status: "completed",
      argsText: '{"path":"a.txt","content":"hi"}',
      resultText: "OK",
    },
    {
      id: "r1",
      type: "thinking",
      status: "completed",
      content: "thinking",
      durationMs: 10,
    },
  ];

  render(<MessageList items={items} />);

  const wrapper = screen.getByText("writing a file").closest(".thinking-row");
  expect(wrapper).toBeTruthy();
  expect(wrapper).toHaveClass("coddy-tool-call-row");

  // Tool and thinking are sibling foldout rows (same stack rhythm as messages-inner gap).
  expect(wrapper?.nextElementSibling).toHaveClass("thinking-row");
});

test("stopping a wait shows a short notice without the model instruction", () => {
  render(
    <MessageList
      items={[
        {
          id: "stop_m4",
          type: "system_notice",
          level: "notice",
          message: "Do not resume.",
        },
      ]}
    />,
  );
  expect(screen.getByText("Turn stopped.")).toBeTruthy();
  expect(screen.queryByText("Do not resume.")).toBeNull();
  expect(screen.queryByTestId("system-message-retry")).toBeNull();
});

test("retry button surfaces only on the last system_notice", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    { id: "s1", type: "system_notice", level: "error", message: "first error" },
    { id: "u2", type: "user_message", content: "Again" },
    {
      id: "s2",
      type: "system_notice",
      level: "error",
      message: "model did not respond",
    },
  ];
  render(<MessageList items={items} onRetryLast={() => {}} />);
  expect(screen.getAllByTestId("system-message-retry")).toHaveLength(1);
});

test("no retry button when onRetryLast is not provided", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    { id: "s1", type: "system_notice", level: "error", message: "oops" },
  ];
  render(<MessageList items={items} />);
  expect(screen.queryByTestId("system-message-retry")).toBeNull();
});

test("untouched memoized rows skip re-render when another item streams", () => {
  const onEdit = vi.fn();
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    { id: "a1", type: "assistant_message", content: "strea", streaming: true },
  ];
  const { rerender } = render(<MessageList items={items} onEdit={onEdit} />);
  const userRenders = vi.mocked(stripCoddyAttachmentsForUserDisplay).mock.calls
    .length;
  expect(userRenders).toBeGreaterThan(0);

  // Streaming delta: only the assistant item gets a new object reference.
  const next: TranscriptItem[] = [
    items[0]!,
    {
      id: "a1",
      type: "assistant_message",
      content: "streaming",
      streaming: true,
    },
  ];
  rerender(<MessageList items={next} onEdit={onEdit} />);
  expect(vi.mocked(stripCoddyAttachmentsForUserDisplay).mock.calls.length).toBe(
    userRenders,
  );
  expect(screen.getByText("streaming")).toBeInTheDocument();
});

test("compaction summary renders as a foldout, not a user bubble", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
    { id: "c1", type: "compaction", summary: "Key facts preserved here." },
  ];
  render(<MessageList items={items} />);
  expect(screen.getByText("context compacted")).toBeInTheDocument();
  expect(
    screen.getByLabelText("Context compacted summary"),
  ).toBeInTheDocument();
  expect(screen.getByText(/Key facts preserved here/)).toBeInTheDocument();
});

test("no answer carries an action row, finished or still running", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Go" },
    {
      id: "a1",
      type: "assistant_message",
      content: "Reading the file.",
      createdAtUtc: "2026-01-01T10:00:00.000Z",
    },
    {
      id: "t1",
      type: "tool_call",
      toolCallId: "call_1",
      title: "read",
      kind: "read",
      status: "completed",
      argsText: '{"path":"a.txt"}',
      resultText: "OK",
    },
    {
      id: "a2",
      type: "assistant_message",
      content: "Done.",
      createdAtUtc: "2026-01-01T10:00:04.000Z",
    },
    { id: "u2", type: "user_message", content: "Next" },
    { id: "a3", type: "assistant_message", content: "Working on it." },
  ];

  for (const generating of [false, true]) {
    const { container } = render(
      <MessageList items={items} generating={generating} />,
    );
    expect(
      container.querySelectorAll(".msg-assistant .msg-copy-icon-btn"),
    ).toHaveLength(0);
    expect(container.querySelectorAll(".msg-assistant time")).toHaveLength(0);
    cleanup();
  }
});

// An assistant row holding nothing but whitespace is zero pixels tall and still
// takes the column's gap, which reads as a hole between the rows around it.
test("a whitespace-only assistant row takes no place in the transcript", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "Hello" },
    {
      id: "t1",
      type: "tool_call",
      toolCallId: "tc1",
      title: "read",
      status: "completed",
    },
    { id: "a1", type: "assistant_message", content: "\n\n", streaming: true },
    {
      id: "t2",
      type: "tool_call",
      toolCallId: "tc2",
      title: "read",
      status: "completed",
    },
  ];
  const { container } = render(<MessageList items={items} />);
  // The live line's empty slot shares the stack's layout and is no answer.
  expect(
    container.querySelectorAll(".msg-assistant-stack:not(.typing-dots-slot)"),
  ).toHaveLength(0);
});

test("a woken turn shows neither a note nor a user bubble, only the agent carrying on", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "start the tests" },
    {
      id: "a1",
      type: "assistant_message",
      content: "Started them in the background.",
    },
    {
      id: "w1",
      type: "background_wake",
      tasks: [
        {
          id: "bg_3",
          kind: "command",
          label: "make test",
          status: "failed",
          exitCode: 2,
          durationMs: 90000,
        },
      ],
    },
    { id: "a2", type: "assistant_message", content: "The tests failed." },
  ];
  const { container } = render(<MessageList items={items} />);
  expect(screen.getByText("The tests failed.")).toBeInTheDocument();
  // One user bubble: the one somebody typed. Nothing names the wake.
  expect(container.querySelectorAll(".msg-user")).toHaveLength(1);
  expect(container.textContent).not.toContain("bg_3");
  expect(container.textContent).not.toContain("make test");
  expect(container.querySelector('[role="note"]')).toBeNull();
});

test("a message typed after a wake is edited by the index the server knows it by", () => {
  const onEdit = vi.fn();
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "start the tests" },
    {
      id: "w1",
      type: "background_wake",
      tasks: [{ id: "bg_3", status: "failed" }],
    },
    { id: "u2", type: "user_message", content: "fix it" },
  ];
  render(<MessageList items={items} onEdit={onEdit} />);
  const edits = screen.getAllByTestId("user-message-edit");
  expect(edits).toHaveLength(2);
  fireEvent.click(edits[1]!);
  // The server counts the wake as user message 1, so "fix it" is message 2.
  expect(onEdit).toHaveBeenCalledWith("fix it", 2);
});

test("a goal turn is a goal row, not a user bubble, and a later prompt keeps the server's index", () => {
  const onEdit = vi.fn();
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "make the tests pass" },
    { id: "a1", type: "assistant_message", content: "First pass done." },
    {
      id: "g1",
      type: "goal_turn",
      turn: {
        kind: "continue",
        index: 1,
        limit: 10,
        objective: "make the tests pass",
        reason: "two tests still fail",
        remaining: ["fix the parser", "fix the lexer"],
      },
    },
    { id: "a2", type: "assistant_message", content: "Fixed both." },
    { id: "u2", type: "user_message", content: "thanks" },
  ];
  const { container } = render(<MessageList items={items} onEdit={onEdit} />);
  const row = screen.getByTestId("goal-turn-row");
  expect(row).toHaveTextContent(
    "Goal continuation 1 of 10: two tests still fail",
  );
  expect(row).toHaveTextContent("2 items left");
  // The items the check left open fold out under the row.
  expect(within(row).getByText("fix the parser")).toBeInTheDocument();
  // Two user bubbles: the ones somebody typed; no edit control on the row.
  expect(container.querySelectorAll(".msg-user")).toHaveLength(2);
  expect(within(row).queryByTestId("user-message-edit")).toBeNull();
  const edits = screen.getAllByTestId("user-message-edit");
  expect(edits).toHaveLength(2);
  fireEvent.click(edits[1]!);
  // The goal turn is user message 1 on the server, so "thanks" is message 2.
  expect(onEdit).toHaveBeenCalledWith("thanks", 2);
});

test("a kickoff row without open items is a plain line", () => {
  const items: TranscriptItem[] = [
    {
      id: "g1",
      type: "goal_turn",
      turn: {
        kind: "kickoff",
        index: 0,
        limit: 10,
        objective: "ship the release",
        reason: "",
        remaining: [],
      },
    },
  ];
  render(<MessageList items={items} />);
  const row = screen.getByTestId("goal-turn-row");
  expect(row).toHaveTextContent("Goal set: ship the release");
  expect(row.querySelector("details")).toBeNull();
  expect(row.dataset.goalKind).toBe("kickoff");
});

test("a window renders its slice of the rows, each one stamped with its id", () => {
  const items: TranscriptItem[] = Array.from({ length: 10 }, (_, i) => ({
    id: `a${i}`,
    type: "assistant_message" as const,
    content: `answer ${i}`,
  }));
  const { container } = render(
    <MessageList
      items={items}
      renderStart={6}
      renderEnd={9}
      generating={true}
    />,
  );
  expect(
    [...container.querySelectorAll("[data-row-id]")].map(
      (el) => (el as HTMLElement).dataset.rowId,
    ),
  ).toEqual(["a6", "a7", "a8"]);
  // The live line belongs under the newest row, which this slice stops short of.
  expect(container.querySelector("[data-testid=typing-dots]")).toBeNull();
});

test("the live line stands above the todo checklist, only at the newest end of the transcript", async () => {
  const items: TranscriptItem[] = Array.from({ length: 4 }, (_, i) => ({
    id: `a${i}`,
    type: "assistant_message" as const,
    content: `answer ${i}`,
  }));
  const todoPlan = [
    { content: "Fix the parser", status: "in_progress" },
    { content: "Run the whole suite", status: "pending" },
  ];
  const { container, rerender } = render(
    <MessageList items={items} generating={true} todoPlan={todoPlan} />,
  );
  const checklist = screen.getByTestId("todo-checklist");
  const dots = screen.getByTestId("typing-dots");
  // The checklist is the final row, below the live line.
  expect(dots.previousElementSibling).toHaveAttribute("data-row-id", "a3");
  expect(dots.nextElementSibling).toBe(checklist);
  expect(checklist.nextElementSibling).toBeNull();
  expect(screen.getAllByTestId("typing-dots")).toHaveLength(1);

  // A window cut short of the newest row leaves the tail out, the list too.
  rerender(
    <MessageList
      items={items}
      renderStart={0}
      renderEnd={2}
      generating={true}
      todoPlan={todoPlan}
    />,
  );
  expect(screen.queryByTestId("todo-checklist")).toBeNull();
  expect(screen.queryByTestId("typing-dots")).toBeNull();

  // Idle, the list with work left stays.
  rerender(<MessageList items={items} todoPlan={todoPlan} />);
  expect(screen.getByTestId("todo-checklist")).toBeInTheDocument();

  // Idle and finished, nothing is left to follow: the card plays its exit.
  rerender(
    <MessageList
      items={items}
      todoPlan={todoPlan.map((e) => ({ ...e, status: "completed" }))}
    />,
  );
  expect(screen.getByTestId("todo-checklist")).toHaveClass("is-leaving");
  await waitFor(() =>
    expect(screen.queryByTestId("todo-checklist")).toBeNull(),
  );
});

test("a finished checklist leaves once a queued prompt starts, though the turn never ended", async () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "fix the parser" },
    { id: "a1", type: "assistant_message", content: "Working on it." },
  ];
  const open = [{ content: "Fix the parser", status: "in_progress" }];
  const done = [{ content: "Fix the parser", status: "completed" }];
  const { rerender } = render(
    <MessageList items={items} generating={true} todoPlan={open} />,
  );
  // The answer ticks the last item: the list stays while the turn writes.
  rerender(<MessageList items={items} generating={true} todoPlan={done} />);
  expect(screen.getByTestId("todo-checklist")).toBeInTheDocument();
  // The next queued message runs inside the same admitted turn, so
  // generating stays on; its prompt is a new turn for the list.
  rerender(
    <MessageList
      items={[
        ...items,
        { id: "u2", type: "user_message", content: "and the docs" },
      ]}
      generating={true}
      todoPlan={done}
    />,
  );
  expect(screen.getByTestId("todo-checklist")).toHaveClass("is-leaving");
  await waitFor(() =>
    expect(screen.queryByTestId("todo-checklist")).toBeNull(),
  );
});

test("an edit names the prompt by the server's index when the list holds only the end of the history", () => {
  const onEdit = vi.fn();
  const items: TranscriptItem[] = [
    {
      id: "a_before",
      type: "assistant_message",
      content: "the end of an older turn",
    },
    { id: "u_375", type: "user_message", content: "the first prompt held" },
    { id: "wake_376", type: "background_wake", tasks: [] },
    { id: "u_377", type: "user_message", content: "typed after a wake" },
  ];
  render(<MessageList items={items} userMsgIndexBase={374} onEdit={onEdit} />);
  const edits = screen.getAllByTestId("user-message-edit");
  fireEvent.click(edits[1]!);
  expect(onEdit).toHaveBeenLastCalledWith("typed after a wake", 376);
  fireEvent.click(edits[0]!);
  expect(onEdit).toHaveBeenLastCalledWith("the first prompt held", 374);
});

test("the prompt being edited is marked and Undo sits on the prompt of an undoable edit", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "first" },
    { id: "a1", type: "assistant_message", content: "one" },
    { id: "u2", type: "user_message", content: "second" },
    { id: "a2", type: "assistant_message", content: "two" },
  ];
  const onUndoEdit = vi.fn();
  const { container } = render(
    <MessageList
      items={items}
      onEdit={() => {}}
      editingUserMsgIdx={0}
      rewindUndoUserMsgIdx={1}
      onUndoEdit={onUndoEdit}
    />,
  );
  const stacks = container.querySelectorAll(".msg-user-stack");
  expect(stacks[0]).toHaveClass("msg-user-stack--editing");
  expect(stacks[1]).not.toHaveClass("msg-user-stack--editing");
  const undo = screen.getAllByTestId("user-message-undo-edit");
  expect(undo).toHaveLength(1);
  expect(stacks[1]!.contains(undo[0]!)).toBe(true);
  fireEvent.click(undo[0]!);
  expect(onUndoEdit).toHaveBeenCalledTimes(1);
});

// Issue #357: under a message just sent, before the turn has said anything or
// while it says it is preparing (its MCP servers, its model's context window),
// the live line says the session is being prepared, not that the model is.
test("the live line says the session is being prepared until the turn talks to its model", () => {
  const items: TranscriptItem[] = [
    { id: "u1", type: "user_message", content: "hi" },
  ];
  const { rerender } = render(<MessageList items={items} generating />);
  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Preparing the session…",
  );

  const startedAtMs = Date.now();
  rerender(
    <MessageList
      items={items}
      generating
      turnProgress={{
        startedAtMs,
        outputTokens: 0,
        estimated: false,
        phase: "preparing",
      }}
    />,
  );
  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Preparing the session…",
  );

  rerender(
    <MessageList
      items={items}
      generating
      turnProgress={{ startedAtMs, outputTokens: 0, estimated: false }}
    />,
  );
  expect(screen.getByTestId("typing-dots-status")).toHaveTextContent(
    "Waiting for the model",
  );
});

test("renders an image-only assistant row", () => {
  render(
    <MessageList
      items={[
        {
          id: "a1",
          type: "assistant_message",
          content: "",
          files: [
            {
              name: "result.png",
              mimeType: "image/png",
              url: "/coddy/sessions/s/assets/result.png",
            },
          ],
        },
      ]}
    />,
  );
  expect(
    screen.getByRole("button", { name: "Open generated image result.png" }),
  ).toBeVisible();
});
