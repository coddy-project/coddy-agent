import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { ToolCallMessage } from "./ToolCallMessage";
import { initLocale } from "../i18n/i18n";
import type { BackgroundTask } from "../tasks/types";

afterEach(() => {
  cleanup();
  initLocale("en");
  vi.restoreAllMocks();
});

const args = JSON.stringify({
  agent: "explore",
  description: "Investigate tests and agents",
  prompt: "Inspect the project.\n1. Find tests.\n2. Describe the agents.",
  model: "neuraldeep/qwen3.8-27b",
  reasoning: "high",
  timeout_seconds: 120,
});

/** jsdom has no layout: what a prompt measures is what the test says it does. */
function promptHeights(start: { scrollHeight: number; clientHeight: number }) {
  let now = start;
  const scroll = vi
    .spyOn(Element.prototype, "scrollHeight", "get")
    .mockImplementation(() => now.scrollHeight);
  const client = vi
    .spyOn(Element.prototype, "clientHeight", "get")
    .mockImplementation(() => now.clientHeight);
  return {
    set(next: { scrollHeight: number; clientHeight: number }) {
      now = next;
    },
    restore() {
      scroll.mockRestore();
      client.mockRestore();
    },
  };
}

function agentTask(over: Partial<BackgroundTask> = {}): BackgroundTask {
  return {
    id: "bg_spawn",
    session_id: "parent",
    kind: "agent",
    label: "agent explore: inspect the project",
    agent: { name: "explore" },
    status: "running",
    started_at: "2026-10-01T12:00:00Z",
    timeout_seconds: 120,
    output_bytes: 0,
    output_truncated: false,
    elapsed_seconds: 0,
    overdue: false,
    running: true,
    ...over,
  };
}

test("spawn_agent displays identity and bottom model/reasoning/timeout metadata", () => {
  render(
    <ToolCallMessage
      toolCallId="spawn-1"
      title="spawn_agent"
      status="completed"
      argsText={args}
      resultText="Found 12 tests."
      durationMs={77000}
    />,
  );
  expect(screen.getByLabelText("Agent details")).toBeInTheDocument();
  expect(screen.getByTestId("tool-summary-target")).toHaveTextContent(
    "explore",
  );
  const card = screen.getByLabelText("Agent details");
  expect(card).not.toHaveTextContent("explore");
  expect(card).toHaveClass("agent-message-card");
  expect(card.querySelector(".spawn-agent-icon")).toBeNull();
  expect(screen.getByText("Investigate tests and agents")).toBeInTheDocument();
  expect(screen.getByLabelText("Agent prompt").textContent).toBe(
    JSON.parse(args).prompt,
  );
  const meta = screen.getByTestId("spawn-agent-meta");
  expect(meta).toHaveTextContent("neuraldeep/qwen3.8-27b");
  expect(meta).toHaveTextContent("High");
  expect(meta).toHaveTextContent("Timeout 120s");
  expect(meta.querySelector("svg")).toBeNull();
  expect(screen.queryByTestId("permission-preview-viewport")).toBeNull();
  expect(screen.getByLabelText("Tool result")).toHaveTextContent(
    "Found 12 tests.",
  );
});

test.each([
  ["en", "bg_5", "resuming a subagent"],
  ["ru", "sess_child", "продолжаю работу субагента"],
] as const)("%s names a resume in the tool header", (locale, resume, label) => {
  initLocale(locale);
  render(
    <ToolCallMessage
      toolCallId="resume"
      title="spawn_agent"
      status="completed"
      argsText={JSON.stringify({ ...JSON.parse(args), resume })}
    />,
  );
  const row = screen.getByTestId("tool-details-resume");
  expect(row.querySelector("summary")).toHaveTextContent(label);
  expect(row).not.toHaveTextContent(resume);
});

test.each([
  { files: undefined, prompt: undefined },
  { files: ["notes.md"], prompt: undefined },
  { files: ["notes.md"], prompt: "  " },
])(
  "a resume without prompt text keeps the ID out of the preview: %j",
  ({ files, prompt }) => {
    render(
      <ToolCallMessage
        toolCallId="no-prompt"
        title="spawn_agent"
        status={files ? "completed" : "failed"}
        argsText={JSON.stringify({
          agent: "explore",
          resume: "sess_child",
          prompt,
          files,
        })}
      />,
    );
    const row = screen.getByTestId("tool-details-no-prompt");
    expect(row.querySelector("summary")).toHaveTextContent(
      "resuming a subagent",
    );
    expect(row).not.toHaveTextContent("sess_child");
    expect(screen.queryByTestId("permission-preview-viewport")).toBeNull();
    if (files) expect(row).toHaveTextContent("notes.md");
  },
);

test.each([undefined, "  ", 42])("no resume for %s", (resume) => {
  render(
    <ToolCallMessage
      toolCallId="fresh"
      title="spawn_agent"
      status="completed"
      argsText={JSON.stringify({ ...JSON.parse(args), resume })}
    />,
  );
  expect(screen.getByText("starting a subagent")).toBeInTheDocument();
});

test("spawn agent prompt expands through the shared localized overflow control", () => {
  promptHeights({ scrollHeight: 160, clientHeight: 60 });
  render(
    <ToolCallMessage
      toolCallId="spawn-prompt"
      title="spawn_agent"
      status="completed"
      argsText={JSON.stringify({
        agent: "explore",
        prompt: "First line\n".repeat(40),
      })}
    />,
  );

  const prompt = screen.getByLabelText("Agent prompt");
  expect(prompt).toHaveClass("spawn-agent-prompt--collapsed");
  expect(screen.getByRole("button", { name: "More…" })).toHaveClass(
    "tool-overflow-toggle",
  );
  expect(prompt).toHaveAttribute("aria-expanded", "false");

  fireEvent.click(screen.getByRole("button", { name: "More…" }));
  expect(prompt).toHaveClass("spawn-agent-prompt--scroll");
  expect(prompt).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByRole("button", { name: "Less" })).toHaveClass(
    "tool-overflow-toggle",
  );

  fireEvent.click(screen.getByRole("button", { name: "Less" }));
  expect(prompt).toHaveClass("spawn-agent-prompt--collapsed");
  expect(prompt).toHaveAttribute("aria-expanded", "false");
});

test("the task card alone links to the child transcript", () => {
  render(
    <ToolCallMessage
      toolCallId="spawn-transcript"
      resultText={
        "Started subagent explore as background task bg_spawn (child session sess_child).\nHard timeout 30m.\nYou will be woken with the outcome when it finishes, so you can end your turn now."
      }
      title="spawn_agent"
      status="completed"
      argsText={args}
      backgroundTask={agentTask({
        agent: { name: "explore", session_id: "sess_child" },
      })}
    />,
  );
  expect(screen.queryByTestId("spawn-agent-open-transcript")).toBeNull();
  const link = screen.getByText("Show transcript");
  expect(link).toHaveAttribute("href", "#/s/sess_child");
  expect(screen.getByTestId("bgtask-row-bg_spawn")).toContainElement(link);
  expect(screen.queryByLabelText("Agent details")).toBeNull();
  expect(screen.queryByLabelText("Tool result")).toBeNull();
  expect(
    screen.getByTestId("tool-details-spawn-transcript"),
  ).not.toHaveTextContent("sess_child");
});

test("a resumed child with a saved transcript needs no second card or More button", () => {
  render(
    <ToolCallMessage
      toolCallId="continued"
      title="spawn_agent"
      status="completed"
      argsText={JSON.stringify({
        agent: "explore",
        resume: "sess_child",
        files: ["file.txt"],
      })}
      resultText="Resumed subagent explore as background task bg_20 (child session sess_child)."
      resultWasTruncated
      onFetchToolCallFull={vi.fn()}
    />,
  );
  expect(screen.getByText("Show transcript")).toHaveAttribute(
    "href",
    "#/s/sess_child",
  );
  expect(screen.queryByLabelText("Agent details")).toBeNull();
  expect(screen.queryByTestId("tool-result-more")).toBeNull();
  expect(screen.queryByLabelText("Tool result")).toBeNull();
});

test("a failed launch preserves its prompt and error even with linked task metadata", () => {
  render(
    <ToolCallMessage
      toolCallId="failed"
      title="spawn_agent"
      status="failed"
      argsText={args}
      resultText="Launch failed"
      backgroundTask={agentTask({
        agent: { name: "explore", session_id: "sess_child" },
      })}
    />,
  );
  expect(screen.getByLabelText("Agent prompt")).toBeInTheDocument();
  expect(screen.getByLabelText("Tool result")).toHaveTextContent(
    "Launch failed",
  );
});

test("a prompt that fits has no More control", () => {
  const heights = promptHeights({ scrollHeight: 60, clientHeight: 60 });
  try {
    render(
      <ToolCallMessage
        toolCallId="spawn-short"
        title="spawn_agent"
        status="completed"
        argsText={args}
      />,
    );
    expect(screen.queryByRole("button", { name: "More…" })).toBeNull();
  } finally {
    heights.restore();
  }
});

test("the More control follows the prompt's overflow as the card resizes", () => {
  const heights = promptHeights({ scrollHeight: 60, clientHeight: 60 });
  const observers: (() => void)[] = [];
  const original = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    constructor(private readonly cb: () => void) {
      observers.push(() => this.cb());
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  try {
    render(
      <ToolCallMessage
        toolCallId="spawn-resize"
        title="spawn_agent"
        status="completed"
        argsText={args}
      />,
    );
    expect(screen.queryByRole("button", { name: "More…" })).toBeNull();
    heights.set({ scrollHeight: 160, clientHeight: 60 });
    act(() => observers.forEach((notify) => notify()));
    expect(screen.getByRole("button", { name: "More…" })).toBeInTheDocument();
  } finally {
    globalThis.ResizeObserver = original;
    heights.restore();
  }
});

test("restored truncated spawn args are fetched once and replaced with the card", async () => {
  const fetchFull = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(
    <ToolCallMessage
      toolCallId="spawn-2"
      title="spawn_agent"
      status="completed"
      argsText={'{"agent":"explore","prompt":"Inspect...'}
      onFetchToolCallFull={fetchFull}
    />,
  );
  await waitFor(() => expect(fetchFull).toHaveBeenCalledOnce());
  expect(screen.getByTestId("permission-preview-viewport")).toBeInTheDocument();
  rerender(
    <ToolCallMessage
      toolCallId="spawn-2"
      title="spawn_agent"
      status="completed"
      argsText={args}
      onFetchToolCallFull={fetchFull}
    />,
  );
  expect(screen.getByLabelText("Agent prompt")).toBeInTheDocument();
  expect(fetchFull).toHaveBeenCalledOnce();
});

test.each(["null", "[]", "{", '{"agent":123,"prompt":{}}'])(
  "invalid spawn args remain readable: %s",
  (argsText) => {
    render(
      <ToolCallMessage
        toolCallId="bad"
        title="spawn_agent"
        status="failed"
        argsText={argsText}
      />,
    );
    expect(screen.queryByLabelText("Agent details")).toBeNull();
    expect(
      screen.getByTestId("permission-preview-viewport"),
    ).toBeInTheDocument();
  },
);

test.each([undefined, -1, 0, "120"])(
  "invalid or absent timeout is omitted: %s",
  (timeout_seconds) => {
    render(
      <ToolCallMessage
        toolCallId="optional"
        kind="spawn_agent"
        status="in_progress"
        argsText={JSON.stringify({
          agent: "explore",
          prompt: "<script>alert(1)</script>",
          timeout_seconds,
        })}
      />,
    );
    expect(screen.getByLabelText("Agent prompt").textContent).toBe(
      "<script>alert(1)</script>",
    );
    expect(screen.queryByText(/Timeout/)).toBeNull();
    expect(
      screen.queryByLabelText("Agent details")?.querySelector("script"),
    ).toBeNull();
  },
);

test("failed automatic argument fetch preserves the fallback", async () => {
  const fetchFull = vi.fn().mockRejectedValue(new Error("offline"));
  render(
    <ToolCallMessage
      toolCallId="offline"
      title="spawn_agent"
      status="completed"
      argsText="truncated..."
      onFetchToolCallFull={fetchFull}
    />,
  );
  await waitFor(() => expect(fetchFull).toHaveBeenCalledOnce());
  expect(screen.getByTestId("permission-preview-viewport")).toHaveTextContent(
    "truncated...",
  );
});

test("spawn agent labels follow the Russian locale", () => {
  initLocale("ru");
  render(
    <ToolCallMessage
      toolCallId="ru"
      title="spawn_agent"
      status="completed"
      argsText={args}
    />,
  );
  expect(screen.getByLabelText("Сведения об агенте")).toBeInTheDocument();
  expect(screen.getByLabelText("Промпт агента")).toHaveTextContent(
    "Inspect the project.",
  );
  expect(screen.getByText("Таймаут 120 с")).toHaveAttribute(
    "title",
    "Максимальное время работы агента",
  );
});
