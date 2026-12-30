import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { I18nProvider } from "../i18n/I18nProvider";
import { setLocale } from "../i18n/i18n";
import type { TranscriptItem } from "../chat/types";
import { MessageList } from "./MessageList";
import { copyText } from "../clipboard";
import { transcriptLaunchTask } from "../tasks/transcriptTask";

vi.mock("../clipboard", () => ({ copyText: vi.fn(async () => true) }));

const child = "sess_5ec6984b1c62d7cfba21097a";
const message = "Read the notes.\n  Keep the original headings.";
const receipt = "Queued steering in the child's current run.";
const launch = `Started subagent explore as background task bg_1 (child session ${child}).`;
const task = {
  ...transcriptLaunchTask("spawn_agent", launch, {}, "Check the docs")!,
  session_id: "parent",
};
type Call = Extract<TranscriptItem, { type: "tool_call" }>;
const steer: Call = {
  type: "tool_call",
  id: "steer",
  toolCallId: "steer",
  title: "subagent_steer",
  status: "completed",
  argsText: JSON.stringify({ session_id: child, message }),
  resultText: receipt + "\n",
};
function show(call: Partial<Call> = {}, tasks = [task], prior: Call[] = []) {
  render(
    <I18nProvider>
      <MessageList
        sessionId="parent"
        backgroundTasks={tasks}
        items={[...prior, { ...steer, ...call }]}
        renderStart={prior.length}
      />
    </I18nProvider>,
  );
  const row = screen.getByTestId("tool-details-steer");
  fireEvent.click(row.querySelector("summary")!);
  return row;
}
afterEach(() => {
  cleanup();
  setLocale("en");
  vi.clearAllMocks();
});

test("steering reads as one message to the named child", () => {
  setLocale("ru");
  const row = show();
  expect(screen.getByTestId("tool-summary-target")).toHaveTextContent(
    "explore",
  );
  expect(row).not.toHaveTextContent(child);
  const card = screen.getByTestId("steer-card");
  expect(card).toHaveTextContent("Check the docs");
  expect(card.textContent).toContain(message);
  expect(card).toHaveTextContent("Добавлено в очередь");
  expect(row).not.toHaveTextContent(/Queued steering|Сессия|Прочитано/);
  expect(within(card).getByText("Показать транскрипт")).toHaveAttribute(
    "href",
    `#/s/${child}`,
  );
  fireEvent.click(
    within(card).getByRole("button", { name: "Копировать сообщение" }),
  );
  expect(copyText).toHaveBeenCalledWith(message);
});

test("a saved launch outside the visible window supplies the original recipient", () => {
  const row = show(
    {},
    [{ ...task, label: "New run", id: "bg_2" }],
    [
      {
        ...steer,
        id: "launch",
        toolCallId: "launch",
        title: "spawn_agent",
        argsText: JSON.stringify({
          agent: "explore",
          description: "Earlier review",
        }),
        resultText: launch,
      },
    ],
  );
  expect(row).toHaveTextContent("Earlier review");
  expect(row).not.toHaveTextContent("New run");
  expect(screen.getByTestId("tool-summary-target")).toHaveTextContent(
    "explore",
  );
});

test("the matching task fills a truncated launch; a later resume does not", () => {
  const row = show(
    {},
    [{ ...task, label: "New run", id: "bg_2" }, task],
    [
      {
        ...steer,
        id: "spawn",
        toolCallId: "spawn",
        title: "spawn_agent",
        argsText: '{"agent":"explore","prompt":"partial...',
        resultText: launch,
      },
    ],
  );
  expect(row).toHaveTextContent("Check the docs");
  expect(row).not.toHaveTextContent("New run");
});

test("a files-only steer keeps its paths without borrowing another parent's title", () => {
  const row = show(
    {
      argsText: JSON.stringify({
        session_id: child,
        files: ["notes/read me.md", "asset:shot.png"],
      }),
    },
    [{ ...task, session_id: "other" }],
  );
  expect(row).not.toHaveTextContent(/explore|Check the docs/);
  expect(row).toHaveTextContent("notes/read me.md");
  expect(row).toHaveTextContent("asset:shot.png");
  expect(row.textContent?.split(child)).toHaveLength(2);
  expect(row).toHaveTextContent("Added to queue");
  expect(row.querySelector("a")).toHaveAttribute("href", `#/s/${child}`);
  expect(screen.queryByTestId("tool-preview-copy")).toBeNull();
});

test.each([
  ["failed", "not your child"],
  ["in_progress", ""],
  ["completed", receipt + "\nCheck the destination."],
] as const)(
  "%s without an exact receipt never claims success",
  (status, resultText) => {
    const row = show({ status, resultText }, []);
    expect(row.textContent).toContain(message);
    expect(row).not.toHaveTextContent("Added to queue");
    if (resultText) expect(row.textContent).toContain(resultText);
    expect(row.querySelector("a")).toBeNull();
  },
);

test("unexpected arguments and duplicate keys keep the ordinary field preview", () => {
  const row = show({
    argsText: `{"session_id":"${child}","message":"first","message":"last","other":"third"}`,
  });
  expect(row).toHaveTextContent("first");
  expect(row).toHaveTextContent("last");
  expect(row).toHaveTextContent("third");
  expect(screen.queryByTestId("steer-card")).toBeNull();
});
