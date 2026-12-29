import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { useExtensionSlots } from "./ExtensionSlots";
import { ViewPreferences } from "./PortableViews";
import type { ExtensionEntry } from "./runtime";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("./ExtensionsProvider", () => ({
  useExtensions: () => ({
    refresh: async () => {},
    entries: [
      {
        id: "capture",
        enabled: true,
        api: 5,
        views: { recommendations: [{ id: "record-demo" }] },
      },
    ],
  }),
  extensionRequest: request,
}));
afterEach(() => {
  cleanup();
  request.mockReset();
  vi.unstubAllGlobals();
});

function Screen() {
  const slots = useExtensionSlots(
    {
      sessionId: "s",
      title: "",
      workspace: "",
      branch: "",
      generating: false,
      runningTasks: 0,
      changes: [],
    },
    {},
    0,
  );
  return (
    <>
      {slots.region("workspace.left")}
      {slots.region("composer.before")}
      {slots.region("chat.after")}
    </>
  );
}
test("a portable list sends the action, stable row and frame revision", async () => {
  request.mockImplementation(async () =>
    Response.json({
      token: "t",
      frames: [
        {
          key: "tree/main",
          title: "Tree",
          placement: "left",
          revision: 9,
          view: {
            type: "list",
            count: 100000,
            children: [
              {
                type: "draw",
                key: "file-1",
                height: 1,
                label: "file",
                commands: [{ x: 0, y: 0, text: "foo" }],
                regions: [
                  { id: "open", rect: [0, 0, 3, 1], label: "Open foo" },
                ],
              },
            ],
          },
        },
        {
          key: "rec/demo",
          title: "Review",
          placement: "afterTurn",
          revision: 10,
          offer: {
            description: "See changes",
            action: { target: "demo", command: "show", label: "View" },
          },
        },
      ],
    }),
  );
  render(<Screen />);
  fireEvent.click(await screen.findByRole("button", { name: "Open foo" }));
  await waitFor(() => expect(request).toHaveBeenCalledTimes(2));
  expect(JSON.parse(request.mock.calls[1]![1].body)).toMatchObject({
    token: "t",
    session: "s",
    input: { revision: 9, key: "tree/main", id: "open", rowKey: "file-1" },
  });
  expect(screen.getByText("See changes")).toBeTruthy();
});
test("surface switches respect the package allowlist", async () => {
  let resolve!: (response: Response) => void;
  request.mockImplementationOnce(
    () =>
      new Promise<Response>((done) => {
        resolve = done;
      }),
  );
  request.mockImplementation(async () => Response.json({}));
  const entry = {
    id: "test",
    sha256: "digest",
    views: {
      panels: [
        {
          id: "main",
          title: "One",
          surfaces: ["cli"],
          default_surfaces: ["cli"],
        },
      ],
    },
  } as ExtensionEntry;
  render(<ViewPreferences entry={entry} />);
  expect((screen.getByLabelText("Web UI") as HTMLInputElement).disabled).toBe(
    true,
  );
  const toggle = screen.getByLabelText("CLI") as HTMLInputElement;
  expect(toggle.disabled).toBe(true);
  fireEvent.click(toggle);
  expect(request).toHaveBeenCalledTimes(1);
  resolve(Response.json({}));
  await waitFor(() => expect(toggle.disabled).toBe(false));
  fireEvent.click(toggle);
  await waitFor(() => expect(toggle.checked).toBe(false));
  expect(request).toHaveBeenCalledTimes(2);
  expect(JSON.parse(request.mock.calls[1]![1].body)).toMatchObject({
    surface: "cli",
    visible: false,
    contribution: "main",
    sha256: "digest",
  });
});

test("Capture waits for a click and releases the chosen screen on unmount", async () => {
  const stop = vi.fn();
  const stream = { getVideoTracks: () => [], getTracks: () => [{ stop }] };
  const choose = vi.fn(async () => stream);
  vi.stubGlobal("navigator", {
    ...navigator,
    mediaDevices: { getDisplayMedia: choose },
  });
  vi.stubGlobal(
    "MediaRecorder",
    class {
      stream = stream;
      start() {}
    },
  );
  request.mockImplementation(async () =>
    Response.json({
      token: "t",
      frames: [
        {
          key: "capture/record-demo",
          title: "Capture",
          placement: "afterTurn",
          revision: 10,
          offer: {
            description: "See changes",
            action: {
              type: "run",
              target: "capture",
              command: "record",
              label: "Record demo",
            },
          },
        },
      ],
    }),
  );
  const { unmount } = render(<Screen />);
  const button = await screen.findByRole("button", { name: "Record demo" });
  expect(choose).not.toHaveBeenCalled();
  fireEvent.click(button);
  await waitFor(() =>
    expect(choose).toHaveBeenCalledWith({ video: true, audio: false }),
  );
  unmount();
  expect(stop).toHaveBeenCalledOnce();
});

test("a recommendation installs only the selected ZIP and requires digest approval", async () => {
  const offer = {
    description: "Open sample",
    action: {
      type: "installAndRun",
      target: "sample",
      command: "show",
      label: "View",
    },
  };
  request.mockImplementation(async (path: string) => {
    if (path === "/views")
      return Response.json({
        token: "t",
        frames: [
          {
            key: "rec/demo",
            title: "Sample",
            placement: "afterTurn",
            revision: 9,
            offer,
          },
        ],
      });
    return Response.json({
      id: "sample",
      version: "1",
      api: 5,
      sha256: "approved-digest",
      enabled: false,
      views: {},
      permissions: ["views.render"],
    });
  });
  render(<Screen />);
  await screen.findByText("Open sample");
  const picker = document.querySelector('input[type="file"]')!;
  fireEvent.change(picker, {
    target: { files: [new File(["zip"], "sample.zip")] },
  });
  await screen.findByText(/approved-digest/);
  expect(request).toHaveBeenCalledWith(
    "?expected_id=sample",
    expect.objectContaining({ method: "POST" }),
  );
  expect(request.mock.calls.some(([url]) => url === "/sample")).toBe(false);
  fireEvent.click(screen.getByText(/Accept risk and enable|extensions.accept/));
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/sample",
      expect.objectContaining({
        method: "PUT",
        body: JSON.stringify({
          sha256: "approved-digest",
          enabled: true,
          accept_risk: true,
        }),
      }),
    ),
  );
});

test("a stale reply stays available without binding to the next task", async () => {
  let revision = 1;
  request.mockImplementation(async (_path: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    if (body.input) revision++;
    return Response.json({
      token: "lease",
      accepted: false,
      frames: [
        {
          key: "tasks/main",
          title: "Tasks",
          placement: "left",
          revision,
          view: { type: "input", action: "reply", label: "Task " + revision },
        },
      ],
    });
  });
  render(<Screen />);
  const input = await screen.findByLabelText("Task 1");
  fireEvent.change(input, { target: { value: "manual reply" } });
  fireEvent.submit(input.closest("form")!);
  expect(
    ((await screen.findByLabelText("Task 2")) as HTMLInputElement).value,
  ).toBe("");
  expect(
    (screen.getByDisplayValue("manual reply") as HTMLInputElement).readOnly,
  ).toBe(true);
});

test("clears a reply only after the server confirms the action", async () => {
  let accept: (r: Response) => void = () => {};
  const lease = {
    token: "lease",
    frames: [
      {
        key: "tasks/main",
        title: "Tasks",
        placement: "left",
        revision: 1,
        view: { type: "input", action: "reply", label: "Answer" },
      },
    ],
  };
  request.mockImplementation(async (_path: string, init: RequestInit) => {
    if (JSON.parse(String(init.body)).input)
      return new Promise<Response>((resolve) => {
        accept = resolve;
      });
    return Response.json(lease);
  });
  render(<Screen />);
  const input = (await screen.findByLabelText("Answer")) as HTMLInputElement;
  fireEvent.change(input, { target: { value: "pending" } });
  fireEvent.submit(input.closest("form")!);
  expect(input.value).toBe("pending");
  accept(Response.json({ ...lease, accepted: true }));
  await waitFor(() => expect(input.value).toBe(""));
});

test("paging keys in a reply do not scroll its containing list", async () => {
  request.mockImplementation(async () =>
    Response.json({
      token: "lease",
      frames: [
        {
          key: "tasks/main",
          title: "Tasks",
          placement: "left",
          revision: 1,
          view: {
            type: "list",
            count: 10,
            children: [
              { type: "input", key: "task", action: "reply", label: "Reply" },
            ],
          },
        },
      ],
    }),
  );
  render(<Screen />);
  const input = (await screen.findByLabelText("Reply")) as HTMLInputElement;
  input.focus();
  fireEvent.change(input, { target: { value: "draft" } });
  expect(fireEvent.keyDown(input, { key: "PageDown" })).toBe(true);
  expect(request).toHaveBeenCalledTimes(1);
  expect(input.value).toBe("draft");
  expect(document.activeElement).toBe(input);
  fireEvent.keyDown(input.closest('[tabindex="0"]')!, { key: "PageDown" });
  await waitFor(() => expect(request).toHaveBeenCalledTimes(2));
  expect(JSON.parse(request.mock.calls[1]![1].body).input).toMatchObject({
    id: "$scroll",
    start: 1,
  });
});

test("an unchanged reply keeps focus, but a replaced snapshot does not inherit it", async () => {
  let revision = 1;
  let otherRevision = 1;
  request.mockImplementation(async () =>
    Response.json({
      token: "lease",
      frames: [
        {
          key: "tasks/main",
          title: "Tasks",
          placement: "left",
          revision,
          view: { type: "input", key: "task", action: "reply", label: "Reply" },
        },
        {
          key: "other/main",
          title: "Other",
          placement: "abovePrompt",
          revision: otherRevision,
          view: { type: "button", action: "refresh", label: "Refresh" },
        },
      ],
    }),
  );
  const { rerender } = render(<Screen />);
  const input = (await screen.findByLabelText("Reply")) as HTMLInputElement;
  input.focus();
  fireEvent.change(input, { target: { value: "first task's reply" } });
  rerender(<Screen />);
  expect(document.activeElement).toBe(input);
  expect(input.value).toBe("first task's reply");

  otherRevision++;
  await act(async () => fireEvent.click(screen.getByText("Refresh")));
  expect(document.activeElement).toBe(input);
  expect(input.value).toBe("first task's reply");

  revision++;
  await act(async () => fireEvent.click(screen.getByText("Refresh")));
  const recovery = screen.getByDisplayValue(
    "first task's reply",
  ) as HTMLInputElement;
  expect(recovery.readOnly).toBe(true);
  const replacement = screen
    .getAllByLabelText("Reply")
    .find((el) => el !== recovery) as HTMLInputElement;
  expect(replacement.value).toBe("");
  expect(document.activeElement).not.toBe(replacement);
});

test.each([
  ["new lease", "replacement", 1],
  ["new revision", "original", 2],
])("a queued reply cannot cross to a %s", async (_name, token, revision) => {
  let finishRefresh = (_response: Response) => {};
  const lease = (token: string, revision = 1) =>
    Response.json({
      token,
      frames: [
        {
          key: "tasks/main",
          title: "Tasks",
          placement: "left",
          revision,
          view: { type: "input", key: "task", action: "reply", label: "Reply" },
        },
        {
          key: "other/main",
          title: "Other",
          placement: "abovePrompt",
          revision: 1,
          view: { type: "button", action: "refresh", label: "Refresh" },
        },
      ],
    });
  request.mockImplementation(async (_path: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    if (body.input?.id === "refresh")
      return new Promise<Response>((resolve) => (finishRefresh = resolve));
    return lease(body.token || "original");
  });
  render(<Screen />);
  const input = await screen.findByLabelText("Reply");
  fireEvent.change(input, { target: { value: "original task's reply" } });
  fireEvent.click(screen.getByText("Refresh"));
  fireEvent.submit(input.closest("form")!);

  await act(async () => finishRefresh(lease(token, revision)));
  expect(
    request.mock.calls.some(
      ([, init]) => JSON.parse(init.body).input?.id === "reply",
    ),
  ).toBe(false);
  expect(
    (screen.getByDisplayValue("original task's reply") as HTMLInputElement)
      .readOnly,
  ).toBe(true);
  expect(
    (
      screen
        .getAllByLabelText("Reply")
        .find((el) => !(el as HTMLInputElement).readOnly) as HTMLInputElement
    ).value,
  ).toBe("");
});

test("releases the current lease after a failed panel request", async () => {
  const calls: { token: string; close?: boolean }[] = [];
  request.mockImplementation(async (_path: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    calls.push(body);
    if (body.close) return new Response(null, { status: 204 });
    if (body.token) throw new Error("offline");
    return Response.json({
      token: "lease",
      frames: [
        {
          key: "demo/main",
          title: "Panel",
          placement: "abovePrompt",
          revision: 1,
          view: { type: "button", action: "test", label: "Refresh" },
        },
      ],
    });
  });
  render(<Screen />);
  fireEvent.click(await screen.findByText("Refresh"));
  await waitFor(() =>
    expect(calls).toContainEqual({ session: "s", token: "lease", close: true }),
  );
});
