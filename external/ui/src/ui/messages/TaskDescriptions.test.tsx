import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { buildPermissionToolPreview } from "../chat/permissionToolPreview";
import { ToolCallMessage } from "./ToolCallMessage";

const description = "Run the smoke tests";
const command = "make test TAGS='http ui'";
const call = { toolCallId: "cmd", status: "completed" as const };
const summary = () => screen.getByTestId("tool-summary-target");

afterEach(cleanup);

test.each(["run_command", "ssh_run_command"])(
  "%s shows the goal, but approves and copies the original command",
  (title) => {
    const argsText = JSON.stringify({
      command,
      host: "ops@example.org",
      description,
    });
    render(
      <ToolCallMessage
        {...call}
        title={title}
        argsText={argsText}
        resultText="ok"
      />,
    );
    expect(summary().textContent).toBe(description);
    expect(screen.getByTestId("permission-preview-viewport")).toHaveTextContent(
      command,
    );
    const preview = buildPermissionToolPreview({
      sessionId: "session",
      toolCall: {
        toolCallId: "cmd",
        title: `Run: ${title}`,
        kind: title,
        content: [
          {
            type: "content",
            content: { type: "text", text: `Arguments: ${argsText}` },
          },
        ],
      },
      options: [],
    });
    expect(preview).toMatchObject({
      kind: "shell",
      text: command,
      copyText: command,
    });
    if (title === "ssh_run_command")
      expect(preview.header).toContain("ops@example.org");
  },
);

test.each([true, false])(
  "command title survives a launch or handoff without a poll (background=%s)",
  (background) => {
    const resultText = background
      ? `Started background task bg_20: ${description}`
      : "Command still running after 30s. It was NOT cancelled: it now runs as background task bg_20 (hard timeout 1h).\nOutput captured so far:\nok sample";
    render(
      <ToolCallMessage
        {...call}
        title="run_command"
        argsText={JSON.stringify({ description, command, background })}
        resultText={resultText}
      />,
    );
    fireEvent.click(screen.getByLabelText("Tool summary"));
    const row = screen.getByTestId("bgtask-row-bg_20");
    expect(row).toHaveTextContent(description);
    fireEvent.click(within(row).getByRole("button", { expanded: false }));
    expect(within(row).getByTestId("bgtask-command-bg_20").textContent).toBe(
      command,
    );
  },
);

test.each(["", "bg_1"])(
  "spawn_agent summary keeps the agent and names the task (resume=%s)",
  (resume) => {
    render(
      <ToolCallMessage
        {...call}
        title="spawn_agent"
        argsText={JSON.stringify({
          agent: "explore",
          prompt: "Read the README",
          description: "Check the installation steps",
          resume,
        })}
      />,
    );
    expect(summary()).toHaveTextContent("explore");
    expect(summary()).toHaveTextContent("Check the installation steps");
    expect(screen.getByLabelText("Agent prompt")).toHaveTextContent(
      "Read the README",
    );
  },
);

test("a preview launch has a title and keeps its path and address", () => {
  render(
    <ToolCallMessage
      {...call}
      title="preview_server"
      argsText={JSON.stringify({
        description: "Preview the help page",
        path: "site/help.html",
      })}
      resultText={
        "Preview server started: http://localhost:9000/help.html\nServing site as background task bg_1."
      }
    />,
  );
  expect(summary()).toHaveTextContent("Preview the help page");
  expect(screen.getByTestId("bgtask-row-bg_1")).toHaveTextContent(
    "Preview the help page",
  );
  expect(screen.getByText("site/help.html")).toBeInTheDocument();
  expect(screen.getByText("http://localhost:9000/help.html")).toHaveAttribute(
    "href",
    "http://localhost:9000/help.html",
  );
});

test("the summary treats titles as plain text and falls back when empty", () => {
  const renderCall = (description: unknown) => (
    <ToolCallMessage
      {...call}
      title="run_command"
      argsText={JSON.stringify({ command, description })}
    />
  );
  const { rerender } = render(renderCall("  Run\n\tthe\u202esmoke  tests "));
  expect(summary().textContent).toBe(description);
  for (const empty of [null, "\t\u200e", 42]) {
    rerender(renderCall(empty));
    expect(summary().textContent).toBe(command);
  }
});

test("reusing a preview server does not retitle the original task", () => {
  render(
    <ToolCallMessage
      {...call}
      title="preview_server"
      argsText={JSON.stringify({
        description: "Open the other page",
        path: "site/help.html",
      })}
      resultText={
        "The preview server for this directory is already running: http://localhost:9000/help.html\nServing site as background task bg_1."
      }
    />,
  );
  expect(summary()).toHaveTextContent("Open the other page");
  const task = screen.getByTestId("bgtask-row-bg_1");
  expect(task).toHaveTextContent("site");
  expect(task).not.toHaveTextContent("Open the other page");
});

test("a restored long command recovers its title and exact input", () => {
  const load = vi.fn(async () => {});
  const script = "printf '" + "x".repeat(200) + "'";
  const args = JSON.stringify({ command: script, description });
  const row = (argsText: string) => (
    <ToolCallMessage
      {...call}
      title="run_command"
      argsText={argsText}
      onFetchToolCallFull={load}
    />
  );
  const { rerender } = render(row(args.slice(0, 200)));
  expect(load).toHaveBeenCalledWith(call.toolCallId);
  rerender(row(args));
  expect(summary().textContent).toBe(description);
  expect(screen.getByTestId("permission-preview-viewport")).toHaveTextContent(
    script,
  );
});

test.each(['{"background":true}', '{"background":true,"command":"make...'])(
  "a launch without complete arguments never offers the title as a command: %s",
  (argsText) => {
    const resultText = `Started background task bg_20: ${description}\nHard timeout 30s.\nCommand: ${command}`;
    render(
      <ToolCallMessage
        {...call}
        title="run_command"
        argsText={argsText}
        resultText={resultText}
      />,
    );
    expect(screen.queryByTestId("bgtask-row-bg_20")).toBeNull();
    expect(screen.getByLabelText("Tool result")).toHaveTextContent(
      `Command: ${command}`,
    );
  },
);
