import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { BackgroundTask } from "../tasks/types";
import { BackgroundTasksPanel } from "../tasks/BackgroundTasksPanel";
import { ToolCallMessage } from "./ToolCallMessage";
import { MessageList } from "./MessageList";
import { StructuredToolCard } from "./StructuredToolCard";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const liveTask = {
  id: "bg_1",
  session_id: "parent",
  kind: "agent",
  label: "review",
  agent: { name: "reviewer", model: "test-model" },
  status: "succeeded",
  started_at: "",
  timeout_seconds: 0,
  running: false,
  elapsed_seconds: 12,
  overdue: false,
  output_bytes: 0,
  output_truncated: false,
} satisfies BackgroundTask;

test("background list renders the panel task identity in a read-only row", () => {
  render(
    <StructuredToolCard
      name="background_list"
      status="completed"
      argsText="{}"
      resultText="bg_1 [running] review (elapsed 2s)"
    />,
  );
  const row = screen.getByTestId("bgtask-row-bg_1");
  expect(within(row).getByTestId("bgtask-title-bg_1")).toHaveTextContent(
    "review",
  );
  expect(within(row).queryByRole("button")).not.toBeInTheDocument();
});

test("background output keeps the historical status and captured output", () => {
  render(
    <StructuredToolCard
      name="background_output"
      status="completed"
      argsText={'{"task_id":"bg_1"}'}
      resultText={"bg_1 [running] review (elapsed 2s)\n\ncaptured text"}
      task={liveTask}
    />,
  );
  const row = screen.getByTestId("bgtask-row-bg_1");
  expect(row.querySelector(".bgtask-dot--success")).not.toBeNull();
  expect(row).toHaveTextContent("test-model");
  expect(screen.getByText("Running")).toBeInTheDocument();
  expect(screen.getByText("captured text")).toBeInTheDocument();
});

test("background list never borrows metadata from a similar task id", () => {
  render(
    <StructuredToolCard
      name="background_list"
      status="completed"
      argsText="{}"
      resultText="bg_10 [running] review (elapsed 2s)"
      tasks={[liveTask]}
    />,
  );
  expect(screen.getByTestId("bgtask-row-bg_10")).not.toHaveTextContent(
    "test-model",
  );
});

test.each([
  [
    "run_command",
    '{"command":"go test ./...","background":true}',
    "Started background task bg_20: go test ./...",
    "go test ./...",
  ],
  [
    "spawn_agent",
    '{"agent":"reviewer","description":"Check notes","prompt":"Review","background":true}',
    "Started subagent reviewer as background task bg_20 (child session sess_review).",
    "reviewer",
  ],
])(
  "%s renders the panel task row only inside the expanded call",
  (title, argsText, resultText, label) => {
    render(
      <ToolCallMessage
        toolCallId="launch"
        title={title}
        argsText={argsText}
        resultText={resultText}
        status="completed"
      />,
    );
    expect(screen.getByTestId("tool-details-launch")).not.toHaveAttribute(
      "open",
    );
    fireEvent.click(screen.getByLabelText("Tool summary"));
    const row = screen.getByTestId("bgtask-row-bg_20");
    expect(row.closest("details")).toBe(
      screen.getByTestId("tool-details-launch"),
    );
    expect(row).toHaveTextContent(label);
    if (title === "spawn_agent") {
      expect(row).toHaveTextContent("Check notes");
      expect(document.querySelector(".spawn-agent-header")).toBeNull();
      expect(document.querySelector(".spawn-agent-prompt")).toBeNull();
      expect(within(row).getByRole("link")).toHaveAttribute(
        "href",
        "#/s/sess_review",
      );
    }
    expect(screen.getByTestId("tool-details-launch")).not.toHaveTextContent(
      "Started subagent",
    );
    expect(row.parentElement?.children).toHaveLength(1);
    expect(screen.queryByTestId("bgtask-stop-bg_20")).toBeNull();
    if (title === "run_command") {
      fireEvent.click(within(row).getByRole("button"));
      expect(within(row).getByTestId("bgtask-command-bg_20")).toHaveTextContent(
        label,
      );
    }
  },
);

test("a command launch opens its output on demand and folds independently", async () => {
  const task = {
    ...liveTask,
    kind: "command",
    label: "Check prices",
    command: "sh check.sh",
    exit_code: 1,
    status: "failed" as const,
  };
  const fetchTask = vi.fn(async () =>
    Response.json({ sessionId: "parent", task, output: "test failed" }),
  );
  vi.stubGlobal("fetch", fetchTask);
  render(
    <ToolCallMessage
      toolCallId="launch"
      title="run_command"
      status="completed"
      backgroundTask={task}
      argsText='{"command":"sh check.sh","background":true}'
      resultText={
        "Started background task bg_1: sh check.sh\nEstimated 30m, hard timeout 31m40s.\nYou will be woken with the outcome when it finishes, so you can end your turn now."
      }
    />,
  );
  fireEvent.click(screen.getByLabelText("Tool summary"));
  const row = screen.getByTestId("bgtask-row-bg_1");
  expect(row.parentElement?.children).toHaveLength(1);
  expect(fetchTask).not.toHaveBeenCalled();
  const button = within(row).getByRole("button");
  expect(button).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(button);
  expect(await within(row).findByText("test failed")).toBeInTheDocument();
  expect(fetchTask).toHaveBeenCalledWith(
    "/coddy/sessions/parent/background-tasks/bg_1",
    expect.anything(),
  );
  expect(button).toHaveAttribute("aria-expanded", "true");
  expect(within(row).getByTestId("bgtask-command-bg_1")).toHaveTextContent(
    "sh check.sh",
  );
  expect(
    within(row).getByTestId("bgtask-copy-command-bg_1"),
  ).toBeInTheDocument();
  fireEvent.click(button);
  expect(within(row).queryByText("test failed")).toBeNull();
  expect(button).toHaveAttribute("aria-expanded", "false");
  expect(row.closest("details")).toHaveAttribute("open");
});

test("a definition can background an agent even when the caller supplied no flag", () => {
  render(
    <ToolCallMessage
      toolCallId="agent"
      title="spawn_agent"
      status="completed"
      argsText='{"agent":"reviewer","prompt":"Review"}'
      resultText="Started subagent reviewer as background task bg_20 (child session sess_review)."
    />,
  );
  expect(screen.getByTestId("bgtask-row-bg_20")).not.toHaveAttribute(
    "data-task-card",
  );
});

test("a command adopted after its timeout keeps its partial output", () => {
  render(
    <ToolCallMessage
      toolCallId="cmd"
      title="run_command"
      status="completed"
      argsText='{"command":"make test"}'
      resultText={
        "Command still running after 30s. It was NOT cancelled: it now runs as background task bg_42 (hard timeout 1h).\nOutput captured so far:\nok sample"
      }
    />,
  );
  fireEvent.click(screen.getByLabelText("Tool summary"));
  const row = screen.getByTestId("bgtask-row-bg_42");
  expect(row).toHaveTextContent("make test");
  expect(row.parentElement?.children).toHaveLength(1);
  expect(row).not.toHaveTextContent("ok sample");
  fireEvent.click(within(row).getByRole("button", { expanded: false }));
  expect(within(row).getByTestId("bgtask-output-bg_42")).toHaveTextContent(
    "ok sample",
  );
});

test("tasks from a list open independently without changing the saved status", async () => {
  const fetchTask = vi.fn(async () => Response.json({ output: "report" }));
  vi.stubGlobal("fetch", fetchTask);
  render(
    <StructuredToolCard
      name="background_list"
      status="completed"
      argsText="{}"
      resultText={
        "bg_1 [running] review (elapsed 2s)\nbg_2 [running] docs (elapsed 1s)"
      }
      tasks={[liveTask, { ...liveTask, id: "bg_2", label: "docs" }]}
    />,
  );
  const first = screen.getByTestId("bgtask-row-open-bg_1");
  const second = screen.getByTestId("bgtask-row-open-bg_2");
  expect(first.querySelector(".coddy-chevron.is-open")).toBeNull();
  fireEvent.click(first);
  expect(await screen.findByText("report")).toBeInTheDocument();
  expect(first.querySelector(".coddy-chevron.is-open")).toBeInTheDocument();
  expect(second).toHaveAttribute("aria-expanded", "false");
  expect(fetchTask).toHaveBeenCalledOnce();
  expect(screen.getByTestId("bgtask-row-bg_1")).toHaveTextContent("Running");
});

const previewResult =
  "Preview server started: http://127.0.0.1:5000/\nServing /work/site as background task bg_1.";

test.each(["background_list", "preview_server"])(
  "%s uses metadata only from this conversation",
  (title) => {
    const other = {
      ...liveTask,
      session_id: "other",
      label: "Wrong conversation",
      agent: { name: "private", model: "private" },
    };
    render(
      <MessageList
        sessionId="parent"
        backgroundTasks={[other, liveTask]}
        items={[
          {
            type: "tool_call",
            id: "call",
            toolCallId: "call",
            title,
            status: "completed",
            argsText: "{}",
            resultText:
              title === "preview_server"
                ? previewResult
                : "bg_1 [succeeded] review (elapsed 12s)",
          },
        ]}
      />,
    );
    const row = screen.getByTestId("bgtask-row-bg_1");
    expect(row).toHaveTextContent("test-model");
    expect(row).not.toHaveTextContent("private");
    expect(row).not.toHaveAttribute("data-task-card");
  },
);

test("preview server distinguishes a launch record from current task state", () => {
  const props = {
    name: "preview_server",
    status: "completed",
    argsText: "{}",
    resultText: previewResult,
  };
  const { rerender } = render(<StructuredToolCard {...props} />);
  const row = () => screen.getByTestId("bgtask-row-bg_1");
  expect(row()).toHaveTextContent("At time of response");
  for (const status of ["running", "succeeded"] as const) {
    rerender(
      <StructuredToolCard
        {...props}
        tasks={[
          {
            ...liveTask,
            kind: "server",
            status,
            running: status === "running",
          },
        ]}
      />,
    );
    expect(row()).not.toHaveTextContent("At time of response");
    expect(row()).toHaveTextContent(
      status === "running" ? "Running" : "Succeeded",
    );
  }
});

test("the transcript and panel share the whole open task card", async () => {
  const task = {
    ...liveTask,
    started_at: "2026-01-01T10:13:27Z",
    finished_at: "2026-01-01T10:13:44Z",
    elapsed_seconds: 17,
    woke_agent: true,
    agent: {
      ...liveTask.agent,
      session_id: "sess_child",
      input_tokens: 200,
      output_tokens: 15,
    },
  };
  const output = "first line\nlast line";
  const loadOutput = vi.fn(async () => output);
  render(
    <>
      <BackgroundTasksPanel
        open
        tasks={[task]}
        listError={null}
        loading={false}
        nowMs={Date.now()}
        loadOutput={loadOutput}
        onClose={vi.fn()}
        onClearFinished={vi.fn()}
        onOpenSession={vi.fn()}
      />
      <ToolCallMessage
        title="background_output"
        toolCallId="lookup"
        status="completed"
        referencedTask={task}
        argsText='{"task_id":"bg_1"}'
        resultText={`bg_1 [succeeded] review (elapsed 18s, exit 0)\n\n${output}`}
      />
    </>,
  );
  fireEvent.click(screen.getByTestId("bgtask-finished-toggle"));
  fireEvent.click(screen.getByTestId("bgtask-open-bg_1"));
  fireEvent.click(screen.getByLabelText("Tool summary"));
  const side = screen.getByTestId("bgtask-card-bg_1");
  await waitFor(() =>
    expect(within(side).getByTestId("bgtask-output-bg_1").textContent).toBe(
      output,
    ),
  );
  const row = screen.getByTestId("bgtask-row-bg_1");
  expect(row).toHaveClass("is-open");
  expect(row.closest(".permission-preview")).toBeNull();
  expect(row.querySelector(".bgtask-card-meta-line")?.textContent).toBe(
    side.querySelector(".bgtask-card-meta-line")?.textContent,
  );
  expect(row.querySelector(".bgtask-card-body")?.textContent).toBe(
    side.querySelector(".bgtask-card-body")?.textContent,
  );
  expect(row.querySelector(".bgtask-notify")).not.toBeNull();
  const link = within(row).getByRole("link");
  expect(link).toHaveAttribute("href", "#/s/sess_child");
  expect(
    link.dispatchEvent(
      new MouseEvent("click", { bubbles: true, cancelable: true }),
    ),
  ).toBe(true);
  expect(within(row).getByTestId("bgtask-foot-bg_1")).toHaveTextContent(
    "Succeeded",
  );
  expect(row).not.toHaveTextContent("18s");
  expect(row).not.toHaveTextContent("exit 0");
  expect(loadOutput).toHaveBeenCalledTimes(1);
});

test("a truncated task log loads on first disclosure into its own viewport", async () => {
  const fetchFull = vi.fn(async () => {});
  const props = {
    title: "background_output",
    toolCallId: "tail",
    status: "completed",
    argsText: '{"task_id":"bg_1"}',
    resultText: "bg_1 [succeeded] review (elapsed 18s, exit 0)\n\nhead",
    resultWasTruncated: true,
    onFetchToolCallFull: fetchFull,
    referencedTask: liveTask,
  };
  const { rerender } = render(<ToolCallMessage {...props} />);
  expect(fetchFull).not.toHaveBeenCalled();
  fireEvent.click(screen.getByLabelText("Tool summary"));
  await waitFor(() => expect(fetchFull).toHaveBeenCalledWith("tail"));
  rerender(
    <ToolCallMessage {...props} fullResultText={`${props.resultText}\nend`} />,
  );
  const log = screen.getByTestId("bgtask-output-bg_1");
  expect(log.textContent).toBe("head\nend");
  expect(log.closest(".tool-result-viewport")).toBeNull();
  expect(screen.queryByTestId("tool-result-more")).toBeNull();
});

test("shell output puts the command, log and exit code inside the same card", () => {
  const { agent: _, ...base } = liveTask;
  const task = {
    ...base,
    kind: "command",
    label: "Run tests",
    command: "npm test",
    status: "failed" as const,
    exit_code: 1,
  };
  render(
    <StructuredToolCard
      name="background_wait"
      argsText='{"task_id":"bg_1"}'
      status="completed"
      task={task}
      resultText={
        "bg_1 [failed] Run tests (elapsed 12s, exit 1)\n\ntest failure"
      }
    />,
  );
  const row = screen.getByTestId("bgtask-row-bg_1");
  expect(within(row).getByTestId("bgtask-command-bg_1")).toHaveTextContent(
    "npm test",
  );
  expect(within(row).getByTestId("bgtask-output-bg_1")).toHaveTextContent(
    "test failure",
  );
  expect(within(row).getByTestId("bgtask-foot-bg_1")).toHaveTextContent(
    /Failed.*1/,
  );
  expect(screen.getAllByText("npm test")).toHaveLength(1);
  const toggle = within(row).getByRole("button", { expanded: true });
  fireEvent.click(toggle);
  expect(screen.queryByText("test failure")).toBeNull();
  fireEvent.click(toggle);
  expect(screen.getByText("test failure")).toBeInTheDocument();
});
