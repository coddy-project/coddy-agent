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
  caretToEndEpoch?: number;
}) {
  const [draft, setDraft] = useState(props.initialDraft ?? "");
  return (
    <SubagentMessageBox
      meta={meta}
      modes={["agent", "plan", "ask"]}
      draft={draft}
      onDraftChange={setDraft}
      onSend={async (text) => {
        await props.onSend(text);
        setDraft("");
      }}
      {...(props.caretToEndEpoch !== undefined
        ? { caretToEndEpoch: props.caretToEndEpoch }
        : {})}
    />
  );
}

test("expands the child field when requested", () => {
  const { container, rerender } = render(
    <SubagentMessageBox
      meta={meta}
      modes={["agent", "plan", "ask"]}
      draft=""
      onDraftChange={() => {}}
      onSend={async () => {}}
      expandRoomPx={() => 400}
      onExpandedChange={() => {}}
      expanded={false}
    />,
  );
  expect(container.querySelector(".composer-wrap--expanded")).toBeNull();
  rerender(
    <SubagentMessageBox
      meta={meta}
      modes={["agent", "plan", "ask"]}
      draft=""
      onDraftChange={() => {}}
      onSend={async () => {}}
      expandRoomPx={() => 400}
      onExpandedChange={() => {}}
      expanded
    />,
  );
  expect(container.querySelector(".composer-wrap--expanded")).not.toBeNull();
});

test("uses the shared composer field and disables send while it is empty", () => {
  render(<Box onSend={vi.fn(async () => {})} />);
  const field = screen.getByRole("textbox");
  expect(field).toHaveAttribute("placeholder", "Add a follow-up");
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
});

test("sends the trimmed text on Enter and clears the draft on success", async () => {
  const onSend = vi.fn(async (_text: string) => {});
  render(<Box onSend={onSend} initialDraft="  check the flag  " />);
  fireEvent.keyDown(screen.getByRole("textbox"), {
    key: "Enter",
  });
  await act(async () => {});
  expect(onSend).toHaveBeenCalledWith("check the flag");
  expect(screen.getByRole("textbox")).toHaveValue("");
});

test("Shift+Enter does not send", () => {
  const onSend = vi.fn(async (_text: string) => {});
  render(<Box onSend={onSend} initialDraft="still typing" />);
  fireEvent.keyDown(screen.getByRole("textbox"), {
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
  const sendBtn = screen.getByRole("button", { name: "Send" });
  fireEvent.click(sendBtn);
  await act(async () => {});
  expect(screen.getByRole("textbox")).toHaveValue("hold on");
  fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
  expect(onSend).toHaveBeenCalledTimes(1);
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
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await act(async () => {});
  expect(screen.getByRole("alert")).toHaveTextContent(
    "not a steerable subagent run",
  );
  expect(screen.getByRole("textbox")).toHaveValue("too late");
  expect(screen.getByRole("textbox")).not.toBeDisabled();
});

test("shows the child's settings as disabled composer controls", () => {
  render(
    <SubagentMessageBox
      meta={{
        ...meta,
        model: "local/child-model",
        reasoning: "high",
        mode: "plan",
        permissionMode: "accept_edits",
      }}
      modes={["agent", "plan", "ask"]}
      llmModels={["local/parent-model", "local/child-model"]}
      llmModelMultimodal
      draft="hello"
      onDraftChange={() => {}}
      onSend={async () => {}}
    />,
  );
  expect(screen.getByRole("button", { name: /plan, mode/i })).toBeDisabled();
  expect(
    screen.getByRole("button", { name: /child-model, model/i }),
  ).toBeDisabled();
  expect(
    screen.getByRole("button", { name: /high, reasoning/i }),
  ).toBeDisabled();
  expect(screen.getByTestId("composer-attach-btn")).toBeDisabled();
  expect(screen.getByTestId("composer-permission")).toBeDisabled();
  expect(screen.getByTestId("composer-permission")).toHaveTextContent(
    "Accept edits",
  );
  expect(screen.queryByText("parent-model")).not.toBeInTheDocument();
});
