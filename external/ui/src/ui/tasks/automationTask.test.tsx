import { cleanup, fireEvent, render, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { deriveLiveStatus } from "../chat/liveStatus";
import { I18nProvider } from "../i18n/I18nProvider";
import { setLocale, t } from "../i18n/i18n";
import { ToolCallMessage } from "../messages/ToolCallMessage";
import { BackgroundTasksPanel } from "./BackgroundTasksPanel";
import { automationTask } from "./automationTask";

const code = 'const tag = "<img src=x>";\nreturn { tag };\n';
const description = "Collect the labels";
const call = {
  type: "tool_call",
  id: "row",
  toolCallId: "call_1",
  title: "run_evals_tool",
  status: "in_progress",
  argsText: JSON.stringify({ code, description, timeout_seconds: 90 }),
  startedAtMs: Date.UTC(2026, 0, 1),
} as const;

afterEach(() => {
  cleanup();
  setLocale("en");
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test.each([
  ["pending", "подготавливаю задачу по автоматизации"],
  ["in_progress", "выполняю задачу автоматизации"],
] as const)(
  "the live line and the row describe %s automation",
  (status, phrase) => {
    setLocale("ru");
    const item = { ...call, status };
    const { container } = render(
      <I18nProvider>
        <ToolCallMessage {...item} />
      </I18nProvider>,
    );
    expect(container.querySelector("summary")).toHaveTextContent(phrase);
    expect(t(deriveLiveStatus([item]).key)).toBe(phrase);
  },
);

test("an automation row uses the task card, highlighting but never interpreting the source", () => {
  vi.spyOn(Date, "now").mockReturnValue(call.startedAtMs + 12_000);
  const { container, rerender } = render(<ToolCallMessage {...call} />);
  const card = container.querySelector<HTMLElement>(".bgtask-card")!;
  expect(card).toBeInTheDocument();
  expect(container.querySelector("summary")).toHaveTextContent(description);
  expect(card.querySelector(".bgtask-card-label")).toHaveTextContent(
    description,
  );
  expect(card.querySelector(".bgtask-tag")).not.toHaveTextContent("shell");
  expect(card.querySelector(".bgtask-card-meta")).toHaveTextContent(
    /Running.*12s.*90s/,
  );
  expect(card.querySelector(".bgtask-card-command-text")?.textContent).toBe(
    code,
  );
  expect(card.querySelector(".hljs-keyword")).toHaveTextContent("const");
  expect(card.querySelector(".md-copy")).toBeInTheDocument();
  expect(
    card.querySelector("img, [role=progressbar], .bgtask-card-output"),
  ).toBeNull();
  expect(container.querySelector(".permission-preview")).toBeNull();
  rerender(
    <ToolCallMessage
      {...call}
      status="completed"
      durationMs={17700}
      resultText={'{"count":3}'}
    />,
  );
  expect(card.querySelector(".bgtask-card-output")).toHaveTextContent(
    '{"count":3}',
  );
  expect(card.querySelector(".bgtask-card-foot")).toHaveTextContent(
    "Succeeded",
  );
  expect(container.querySelector(".tool-result-pre, .tool-record")).toBeNull();
});

test("a restored script recovers truncated source instead of highlighting the preview", () => {
  const load = vi.fn(async () => {});
  const script = `${code.repeat(20)}\n`;
  const argsText = JSON.stringify({ code: script, description });
  const { container, rerender } = render(
    <ToolCallMessage
      {...call}
      argsText={argsText.slice(0, 200)}
      onFetchToolCallFull={load}
    />,
  );
  expect(load).toHaveBeenCalledWith(call.toolCallId);
  expect(container.querySelector(".bgtask-card")).toBeNull();
  rerender(
    <ToolCallMessage
      {...call}
      argsText={argsText}
      onFetchToolCallFull={load}
    />,
  );
  expect(
    container.querySelector(".bgtask-card-command-text")?.textContent,
  ).toBe(script);
  expect(load).toHaveBeenCalledTimes(1);
});

test("a refused launch shows the error but creates no task", () => {
  const row = {
    ...call,
    status: "failed" as const,
    argsText: JSON.stringify({ code, description, background: true }),
    resultText: "Background tasks are disabled",
  };
  expect(automationTask(row)).toBeNull();
  const { container } = render(<ToolCallMessage {...row} />);
  expect(container.querySelector(".bgtask-card")).toBeNull();
  expect(container).toHaveTextContent(row.resultText);
});

test("a detached script is a single pool card even before its first poll", () => {
  const row = {
    ...call,
    status: "completed" as const,
    argsText: JSON.stringify({ code, description, background: true }),
    resultText: `Started background task bg_7: ${description}\nHard timeout 1m.`,
  };
  expect(automationTask(row)).toBeNull();
  const { container, rerender } = render(<ToolCallMessage {...row} />);
  expect(container.querySelectorAll(".bgtask-card")).toHaveLength(1);
  expect(container.querySelector(".bgtask-tag")).toHaveTextContent("JS");
  expect(container).not.toHaveTextContent("Started background task");
  expect(container.querySelector(".permission-preview")).toBeNull();
  rerender(
    <ToolCallMessage
      {...row}
      backgroundTask={{
        id: "bg_7",
        session_id: "s",
        tool_call_id: row.toolCallId,
        kind: "automation",
        command: code,
        label: description,
        status: "succeeded",
        running: false,
        started_at: new Date(call.startedAtMs).toISOString(),
        elapsed_seconds: 12,
        timeout_seconds: 60,
        output_bytes: 0,
        output_truncated: false,
        overdue: false,
        exit_code: 0,
      }}
    />,
  );
  expect(container.querySelectorAll(".bgtask-card")).toHaveLength(1);
  if (!container.querySelector(".hljs-keyword"))
    fireEvent.click(
      within(container).getByText(description, {
        selector: ".bgtask-card-label",
      }),
    );
  expect(container.querySelector(".hljs-keyword")).toHaveTextContent("const");
  expect(
    container.querySelector(".bgtask-card-command-text")?.textContent,
  ).toBe(code);
  expect(container.querySelector(".bgtask-card-foot")).not.toHaveTextContent(
    /exit/i,
  );
});

test.each([
  ["failed", "Failed"],
  ["cancelled", "Stopped"],
])(
  "%s calls without a description keep the code, desktop options and outcome",
  (status, outcome) => {
    const { container } = render(
      <ToolCallMessage
        {...call}
        status={status}
        argsText={JSON.stringify({ code, computer_use: true, max_actions: 3 })}
        resultText="Call interrupted"
      />,
    );
    const card = container.querySelector<HTMLElement>(".bgtask-card")!;
    expect(card?.querySelector(".bgtask-card-label")).toHaveTextContent(
      "Automation task",
    );
    expect(card).toHaveTextContent(t("toolField.computer_use"));
    expect(card).toHaveTextContent(t("toolField.max_actions"));
    expect(card).toHaveTextContent("Call interrupted");
    expect(card).toHaveTextContent(outcome);
  },
);

test("a script in Tasks uses inline output, never the background process API", () => {
  const loadOutput = vi.fn();
  const panel = (running: boolean) => (
    <BackgroundTasksPanel
      open
      tasks={[
        {
          id: "automation:call_1",
          session_id: "s",
          kind: "automation",
          label: description,
          started_at: new Date(call.startedAtMs).toISOString(),
          status: running ? "running" : "succeeded",
          running,
          elapsed_seconds: 12,
          timeout_seconds: 90,
          output_bytes: 0,
          output_truncated: false,
          overdue: false,
          automation: { code, output: running ? "" : "42" },
        },
      ]}
      listError={null}
      loading={false}
      nowMs={Date.now()}
      loadOutput={loadOutput}
      onStopTask={vi.fn()}
      onOpenSession={vi.fn()}
      onClose={vi.fn()}
      onClearFinished={vi.fn()}
    />
  );
  const { container, rerender } = render(panel(true));
  fireEvent.click(within(container).getByText(description));
  expect(
    container.querySelector(".bgtask-stop-icon, .bgtask-card-output"),
  ).toBeNull();
  expect(container.querySelector(".hljs-keyword")).toHaveTextContent("const");
  rerender(panel(false));
  expect(container.querySelector(".bgtask-card-output")).toHaveTextContent(
    "42",
  );
  expect(loadOutput).not.toHaveBeenCalled();
});
