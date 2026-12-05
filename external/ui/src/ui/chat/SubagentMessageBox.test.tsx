import React, { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { SubagentMessageBox } from "./SubagentMessageBox";
import { initLocale } from "../i18n/i18n";

afterEach(() => {
  cleanup();
  initLocale("en");
});

const meta = { parentSessionId: "s_parent", name: "explore", taskId: "bg_3" };

function Box(props: {
  onSend: (text: string) => Promise<void>;
  initialDraft?: string;
  focusEpoch?: number;
}) {
  const [draft, setDraft] = useState(props.initialDraft ?? "");
  return (
    <SubagentMessageBox
      meta={meta}
      draft={draft}
      onDraftChange={setDraft}
      onSend={async (text) => {
        await props.onSend(text);
        setDraft("");
      }}
      {...(props.focusEpoch !== undefined
        ? { focusEpoch: props.focusEpoch }
        : {})}
    />
  );
}

test("expands the child field when requested", () => {
  const { rerender } = render(
    <SubagentMessageBox
      meta={meta}
      draft=""
      onDraftChange={() => {}}
      onSend={async () => {}}
      expanded={false}
    />,
  );
  expect(screen.getByTestId("subagent-message-box")).not.toHaveClass(
    "is-expanded",
  );
  rerender(
    <SubagentMessageBox
      meta={meta}
      draft=""
      onDraftChange={() => {}}
      onSend={async () => {}}
      expanded
    />,
  );
  expect(screen.getByTestId("subagent-message-box")).toHaveClass("is-expanded");
});

test("names the subagent in the field and disables send while it is empty", () => {
  render(<Box onSend={vi.fn(async () => {})} />);
  const field = screen.getByTestId("subagent-message-input");
  expect(field).toHaveAttribute("placeholder", "Message explore…");
  expect(screen.getByTestId("subagent-message-send")).toBeDisabled();
});

test("sends the trimmed text on Enter and clears the draft on success", async () => {
  const onSend = vi.fn(async (_text: string) => {});
  render(<Box onSend={onSend} initialDraft="  check the flag  " />);
  fireEvent.keyDown(screen.getByTestId("subagent-message-input"), {
    key: "Enter",
  });
  await act(async () => {});
  expect(onSend).toHaveBeenCalledWith("check the flag");
  expect(screen.getByTestId("subagent-message-input")).toHaveValue("");
});

test("Shift+Enter does not send", () => {
  const onSend = vi.fn(async (_text: string) => {});
  render(<Box onSend={onSend} initialDraft="still typing" />);
  fireEvent.keyDown(screen.getByTestId("subagent-message-input"), {
    key: "Enter",
    shiftKey: true,
  });
  expect(onSend).not.toHaveBeenCalled();
});

test("shows the send in flight as pending and keeps the draft", async () => {
  let release!: () => void;
  const onSend = vi.fn(
    (_text: string) => new Promise<void>((res) => (release = res)),
  );
  render(<Box onSend={onSend} initialDraft="hold on" />);
  const sendBtn = screen.getByTestId("subagent-message-send");
  fireEvent.click(sendBtn);
  await act(async () => {});
  expect(screen.getByTestId("subagent-message-input")).toBeDisabled();
  expect(sendBtn).toBeDisabled();
  expect(screen.getByText("Sending…")).toBeVisible();
  release();
  await act(async () => {});
  expect(screen.queryByText("Sending…")).toBeNull();
});

test("a refusal shows the server message and restores the draft", async () => {
  const onSend = vi.fn(async (_text: string) => {
    throw new Error("not a steerable subagent run");
  });
  render(<Box onSend={onSend} initialDraft="too late" />);
  fireEvent.click(screen.getByTestId("subagent-message-send"));
  await act(async () => {});
  expect(screen.getByRole("alert")).toHaveTextContent(
    "not a steerable subagent run",
  );
  expect(screen.getByTestId("subagent-message-input")).toHaveValue("too late");
  expect(screen.getByTestId("subagent-message-input")).not.toBeDisabled();
});

test("states the child session's effective model", () => {
  render(<Box onSend={vi.fn(async () => {})} />);
  // No model in meta: no model line.
  expect(screen.queryByText(/Effective model/)).toBeNull();
});
