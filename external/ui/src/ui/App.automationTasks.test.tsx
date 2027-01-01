import React from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { ConfirmProvider } from "./components/useConfirm";
import { initLocale } from "./i18n/i18n";
import { tasksPollIntervalMs } from "./tasks/taskStatus";
import type { BackgroundTask } from "./tasks/types";

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: ({ backgroundTasks }: { backgroundTasks: BackgroundTask[] }) => (
    <output
      data-testid="chat-task-count"
      data-running={backgroundTasks.filter((task) => task.running).length}
    >
      {backgroundTasks.length}
    </output>
  ),
}));

const sid = "sess_automation";
const call = {
  id: "call_script",
  type: "function",
  function: {
    name: "run_evals_tool",
    arguments: JSON.stringify({ code: "return 42;" }),
  },
};

function mount() {
  history.replaceState(null, "", `/#/s/${sid}/tasks`);
  return render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
});

test("counts a transcript automation and clears it only in this tab", async () => {
  initLocale("en");
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, _init?: RequestInit) => {
      const path = String(input);
      if (path === "/coddy/events") {
        return new Response(new ReadableStream<Uint8Array>(), {
          headers: { "Content-Type": "text/event-stream" },
        });
      }
      if (path.startsWith(`/coddy/sessions/${sid}/messages`)) {
        return Response.json({
          session_id: sid,
          messages: [
            { role: "assistant", tool_calls: [call] },
            { role: "tool", tool_call_id: call.id, content: "42" },
          ],
        });
      }
      if (path === `/coddy/sessions/${sid}/background-tasks`) {
        return Response.json({ data: [], running: 0 });
      }
      return Response.json({}, { status: 404 });
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const first = mount();
  await waitFor(() =>
    expect(screen.getByTestId("chat-task-count").textContent).toBe("1"),
  );
  fireEvent.click(await screen.findByTestId("bgtask-clear-finished"));
  expect(screen.getByTestId("chat-task-count").textContent).toBe("0");
  expect(
    fetchMock.mock.calls.some(([, init]) => init?.method === "DELETE"),
  ).toBe(false);

  first.unmount();
  fetchMock.mockClear();
  mount();
  await waitFor(() =>
    expect(
      fetchMock.mock.calls.some(([input]) =>
        String(input).includes("/messages"),
      ),
    ).toBe(true),
  );
  await waitFor(() =>
    expect(screen.getByTestId("chat-task-count").textContent).toBe("0"),
  );
  expect(screen.queryByTestId("bgtask-clear-finished")).toBeNull();
});

test("moves live automation under Finished and does not carry it to another chat", async () => {
  initLocale("en");
  const otherSid = "sess_no_automation";
  let relay: ReadableStreamDefaultController<Uint8Array> | undefined;
  let releasePreviousPool: ((response: Response) => void) | undefined;
  let otherPoolRead = false;
  const send = (event: string, data: unknown) => {
    relay!.enqueue(
      new TextEncoder().encode(
        `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`,
      ),
    );
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path === "/coddy/events") {
        return new Response(new ReadableStream<Uint8Array>(), {
          headers: { "Content-Type": "text/event-stream" },
        });
      }
      if (path.includes("/activity")) {
        return Response.json({
          sessionId: path.includes(`/${sid}/`) ? sid : otherSid,
          turnActive: path.includes(`/${sid}/`),
        });
      }
      if (path.includes("/messages")) return Response.json({ messages: [] });
      if (path.includes("/background-tasks")) {
        if (path.includes(`/${sid}/`)) {
          return new Promise<Response>((resolve) => {
            releasePreviousPool = resolve;
          });
        }
        otherPoolRead = true;
        return Response.json({ data: [], running: 0 });
      }
      if (path.includes("/composer-stream")) {
        return new Response(
          new ReadableStream<Uint8Array>({
            start(controller) {
              relay = controller;
            },
          }),
          {
            headers: { "Content-Type": "text/event-stream" },
          },
        );
      }
      return Response.json({}, { status: 404 });
    }),
  );
  mount();
  await waitFor(() => {
    expect(relay).toBeDefined();
    expect(releasePreviousPool).toBeDefined();
  });
  act(() => {
    send("tool_call", {
      toolCallId: call.id,
      title: "run_evals_tool",
      status: "pending",
    });
    send("tool_call_update", {
      toolCallId: call.id,
      status: "in_progress",
      content: [{ content: { text: call.function.arguments } }],
    });
  });
  await waitFor(() =>
    expect(
      screen.getByTestId("chat-task-count").getAttribute("data-running"),
    ).toBe("1"),
  );
  expect(screen.queryByTestId("bgtask-clear-finished")).toBeNull();
  act(() =>
    send("tool_call_update", {
      toolCallId: call.id,
      status: "completed",
      content: [{ content: { text: "42" } }],
    }),
  );
  await screen.findByTestId("bgtask-clear-finished");
  expect(
    screen.getByTestId("chat-task-count").getAttribute("data-running"),
  ).toBe("0");
  expect(screen.getByTestId("chat-task-count").textContent).toBe("1");
  act(() => {
    history.replaceState(null, "", `/#/s/${otherSid}/tasks`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() =>
    expect(screen.getByTestId("chat-task-count").textContent).toBe("0"),
  );
  await waitFor(() => expect(otherPoolRead).toBe(true));
  await act(async () =>
    releasePreviousPool!(
      Response.json({
        running: 1,
        data: [
          {
            id: "bg_previous",
            session_id: sid,
            kind: "shell",
            label: "Previous chat",
            running: true,
          },
        ],
      }),
    ),
  );
  expect(screen.getByTestId("chat-task-count").textContent).toBe("0");
  expect(screen.queryByTestId("bgtask-clear-finished")).toBeNull();
});

test.each([false, true])(
  "applies overlapping pool polls in response order (newer first: %s)",
  async (newerFirst) => {
    initLocale("en");
    const intervals = vi.spyOn(window, "setInterval");
    const pending: Array<(response: Response) => void> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input);
        if (path === `/coddy/sessions/${sid}/background-tasks`) {
          return new Promise<Response>((resolve) => pending.push(resolve));
        }
        if (path.startsWith(`/coddy/sessions/${sid}/messages`)) {
          return Response.json({ messages: [] });
        }
        return Response.json({}, { status: 404 });
      }),
    );

    mount();
    await waitFor(() => expect(pending).toHaveLength(1));
    const poll = intervals.mock.calls.find(
      ([, delay]) => delay === tasksPollIntervalMs(0),
    )?.[0];
    expect(typeof poll).toBe("function");
    act(() => (poll as () => void)());
    expect(pending).toHaveLength(2);

    const complete = async (index: number) => {
      const data = Array.from({ length: index + 1 }, (_, i) => ({
        id: `bg_${i}`,
        session_id: sid,
        kind: "shell",
        label: `Task ${i}`,
        running: false,
        started_at: "2026-01-01T00:00:00Z",
      }));
      await act(async () =>
        pending[index]!(Response.json({ data, running: 0 })),
      );
    };
    const count = () => screen.getByTestId("chat-task-count").textContent;
    await complete(newerFirst ? 1 : 0);
    expect(count()).toBe(newerFirst ? "2" : "1");
    await complete(newerFirst ? 0 : 1);
    expect(count()).toBe("2");
  },
);
