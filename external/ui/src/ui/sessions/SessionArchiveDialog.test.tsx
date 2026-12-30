import { SessionsSidebar } from "./SessionsSidebar";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  SessionArchiveDialog,
  type ArchiveIntent,
} from "./SessionArchiveDialog";
import type { ArchiveRequest } from "./sessionArchive";

beforeEach(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
});

const source = {
  id: "source",
  title: "Archived chat",
  tags: ["release", "review"],
  cwd: "/source",
  model: "source-model",
  createdAt: "2026-01-01T12:00:00Z",
  updatedAt: "2026-01-01T12:00:00Z",
  files: 2,
  bytes: 42,
  dependencies: ["/not/copied"],
  excluded: ["search.txt", "subagents/sess_notes/search.txt"],
  modelAvailable: false,
};

function mount(
  request: ArchiveRequest,
  intent: ArchiveIntent,
  models = ["local-model"],
) {
  const onImported = vi.fn();
  render(
    <SessionArchiveDialog
      intent={intent}
      projects={[{ id: "saved", name: "Project B" }]}
      models={models}
      node="relay/node-b"
      request={request}
      resolveProject={async () => "/destination"}
      onClose={vi.fn()}
      onImported={onImported}
    />,
  );
  return onImported;
}

it("keeps just the chat summary visible until the export details are opened", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValue(Response.json(source));
  mount(request, { kind: "export", id: "source" });
  const preview = await screen.findByTestId("session-archive-preview");
  expect(preview).toHaveTextContent("Archived chat");
  expect(screen.getByText("release")).toBeVisible();
  expect(screen.getByText("review")).toBeVisible();
  expect(preview.querySelector("time")).toHaveAttribute(
    "datetime",
    source.updatedAt,
  );
  const toggle = screen.getByRole("button", {
    name: "Details",
    expanded: false,
  });
  const details = document.getElementById(
    toggle.getAttribute("aria-controls")!,
  );
  expect(details).not.toBeVisible();
  fireEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(details).toBeVisible();
  expect(screen.getByText(/^search\.txt/).textContent).toBe(
    source.excluded.join("\n"),
  );
  for (const value of [
    "relay/node-b",
    source.cwd,
    source.model,
    "search.txt",
    "/not/copied",
    "42",
  ]) {
    expect(details).toHaveTextContent(value);
  }
  fireEvent.click(toggle);
  expect(details).not.toBeVisible();
  expect(request).toHaveBeenCalledTimes(1);
});

it("handles an older, untagged chat without exposing raw metadata in the summary", async () => {
  mount(
    async () =>
      Response.json({
        ...source,
        title: "",
        tags: undefined,
        createdAt: "",
        updatedAt: "",
      }),
    { kind: "export", id: "source" },
  );
  const preview = await screen.findByTestId("session-archive-preview");
  expect(preview).toHaveTextContent("Untitled session");
  expect(preview.querySelector("time")).toBeNull();
  expect(preview.querySelector(".session-tag")).toBeNull();
});

it("folds the details again when a different ZIP is selected", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(Response.json({ ...source, title: "Second chat" }));
  mount(request, { kind: "import", cwd: "/destination" });
  const picker = screen.getByLabelText("ZIP archive");
  const pick = (name: string) =>
    fireEvent.change(picker, { target: { files: [new File(["zip"], name)] } });
  pick("first.zip");
  fireEvent.click(await screen.findByRole("button", { name: "Details" }));
  expect(screen.getByText(source.cwd)).toBeVisible();
  pick("second.zip");
  expect(await screen.findByText("Second chat")).toBeVisible();
  expect(screen.getByRole("button", { name: "Details" })).toHaveAttribute(
    "aria-expanded",
    "false",
  );
});

it("previews source metadata, accepts an explicit project, and opens the new id", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(
      Response.json(
        { ...source, id: "new-id", cwd: "/destination" },
        { status: 201 },
      ),
    );
  const onImported = mount(request, { kind: "import", cwd: "/destination" });
  expect(screen.getByText(/relay\/node-b/)).toBeVisible();
  expect(request).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText("Project"), {
    target: { value: "saved" },
  });
  expect(screen.getByLabelText("Project")).toHaveValue("saved");
  const file = new File(["zip"], "story.zip");
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [file] },
  });
  expect(await screen.findByText("Archived chat")).toBeVisible();
  expect(screen.getByText("review")).toBeVisible();
  expect(screen.getByText(/\/not\/copied/)).not.toBeVisible();
  fireEvent.click(
    screen.getByRole("button", { name: "Details", expanded: false }),
  );
  expect(screen.getByText(/\/not\/copied/)).toBeVisible();
  expect(screen.getByText(/relay\/node-b/)).toBeVisible();
  const restore = screen.getByRole("button", {
    name: "Restore as new session",
  });
  expect(restore).toBeDisabled();
  fireEvent.change(screen.getByLabelText("Destination model"), {
    target: { value: "local-model" },
  });
  fireEvent.click(restore);
  await waitFor(() =>
    expect(onImported).toHaveBeenCalledWith(
      expect.objectContaining({ id: "new-id" }),
      "saved",
    ),
  );
  expect(request.mock.lastCall?.[0]).toBe(
    "/coddy/sessions/import?cwd=%2Fdestination&projectId=saved&model=local-model",
  );
  expect(request.mock.lastCall?.[1]?.body).toBe(file);
});

it("shows the server refusal and can retry and cancel the export preview", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(
      Response.json(
        { error: { message: "A descendant is still running" } },
        { status: 409 },
      ),
    )
    .mockImplementationOnce(
      (_path, init) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener(
            "abort",
            () => reject(init.signal?.reason),
            { once: true },
          );
        }),
    );
  mount(request, { kind: "export", id: "source" });
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "A descendant is still running",
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel transfer" }));
  expect(request.mock.lastCall?.[1]?.signal?.aborted).toBe(true);
  expect(await screen.findByRole("button", { name: "Close" })).toBeVisible();
});

it("requires a configured chat model when the archive model is unavailable", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValue(Response.json(source));
  mount(request, { kind: "import", cwd: "/dest" }, []);
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "story.zip")] },
  });
  expect(
    await screen.findByRole("button", { name: "Restore as new session" }),
  ).toBeDisabled();
  expect(screen.getByRole("alert")).toHaveTextContent(
    /configure a chat model/i,
  );
});

function renderHistory(
  groupMode: "project" | "workspace" | "tag",
  empty = false,
) {
  const request = vi
    .fn<ArchiveRequest>()
    .mockImplementation(async () =>
      Response.json({ ...source, modelAvailable: true }),
    );
  const history = (empty: boolean) => (
    <SessionsSidebar
      open
      sessionId=""
      onNewChatInWorkspace={vi.fn()}
      sessions={
        empty
          ? []
          : [
              {
                id: "row",
                title: "A chat",
                cwd: "/work/Project B",
                workspaceGroupId: "saved",
                workspaceGroupName: "Project B",
              },
            ]
      }
      groupMode={groupMode}
      searchDraft=""
      onSearchDraftChange={vi.fn()}
      onSearchClear={vi.fn()}
      hasMore={false}
      loadingMore={false}
      onLoadMore={vi.fn()}
      onPick={vi.fn()}
      onDelete={vi.fn()}
      archive={{
        node: "local",
        scope: "local",
        models: [],
        request,
        resolveProject: async () => "/dest",
        onImported: vi.fn(),
      }}
    />
  );
  const { rerender } = render(history(empty));
  return { request, refresh: (empty: boolean) => rerender(history(empty)) };
}

it("offers export but never import in the session menu", async () => {
  const { request } = renderHistory("tag");
  expect(screen.queryByTestId(/^session-group-menu-/)).not.toBeInTheDocument();
  fireEvent.click(screen.getByTestId("session-menu-row"));
  expect(
    screen.queryByRole("menuitem", { name: /Import session/ }),
  ).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("menuitem", { name: "Export" }));
  await screen.findByText("Archived chat");
  expect(request.mock.lastCall?.[0]).toBe(
    "/coddy/sessions/row/export?preview=1",
  );
});

it("uses the same menu trigger for folders and sessions, not the new-chat button", () => {
  renderHistory("workspace");
  const folder = screen.getByTestId("session-group-menu-cwd:/work/Project B");
  const session = screen.getByTestId("session-menu-row");
  expect(folder).toHaveClass("session-row-menu-trigger");
  expect(session).toHaveClass("session-row-menu-trigger");
  expect(folder).not.toHaveClass("session-group-new");
});

it("imports into the folder from its menu, not the project of a chat in it", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue(Response.json({ groups: [] })),
  );
  const { request } = renderHistory("workspace");
  const trigger = screen.getByTestId("session-group-menu-cwd:/work/Project B");
  expect(trigger.nextElementSibling).toBe(
    screen.getByTestId("session-group-new-cwd:/work/Project B"),
  );
  fireEvent.click(trigger);
  expect(
    screen.queryByRole("menuitem", { name: "Export" }),
  ).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("menuitem", { name: /Import session/ }));
  expect(await screen.findByLabelText("Destination folder")).toHaveValue(
    "/work/Project B",
  );
  expect(screen.getByLabelText("Project")).toHaveValue("");
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "story.zip")] },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Restore as new session" }),
  );
  await waitFor(() =>
    expect(request.mock.lastCall?.[0]).toBe(
      "/coddy/sessions/import?cwd=%2Fwork%2FProject+B",
    ),
  );
});

it("does not reopen an old folder menu when a removed group returns", () => {
  const { refresh } = renderHistory("workspace");
  fireEvent.click(screen.getByTestId("session-group-menu-cwd:/work/Project B"));
  expect(screen.getByRole("menu")).toBeVisible();
  refresh(true);
  refresh(false);
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
});

it("keeps just one actions menu when keyboard focus moves to a session", () => {
  renderHistory("workspace");
  fireEvent.click(screen.getByTestId("session-group-menu-cwd:/work/Project B"));
  const sessionTrigger = screen.getByTestId("session-menu-row");
  sessionTrigger.focus();
  fireEvent.click(sessionTrigger);
  expect(screen.getAllByRole("menu")).toHaveLength(1);
  expect(screen.getByRole("menuitem", { name: "Export" })).toBeVisible();
});

it("opens the folder menu at the pointer without folding the group or starting a transfer", () => {
  const { request } = renderHistory("workspace");
  const heading = screen.getByTestId(
    "session-group-toggle-cwd:/work/Project B",
  );
  fireEvent.contextMenu(heading, { clientX: 45, clientY: 62 });
  expect(screen.getByRole("menu")).toHaveStyle({ left: "45px", top: "62px" });
  expect(
    screen.getByRole("menuitem", { name: /Import session/ }),
  ).toHaveFocus();
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(heading).toHaveAttribute("aria-expanded", "true");
  expect(request).not.toHaveBeenCalled();
});

it.each([false, true])(
  "has no import in the History header, project heading or empty state (empty: %s)",
  (empty) => {
    vi.stubGlobal("fetch", vi.fn().mockReturnValue(new Promise(() => {})));
    renderHistory("project", empty);
    expect(
      screen.queryByRole("button", { name: /Import session/ }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId(/^session-group-menu-/),
    ).not.toBeInTheDocument();
  },
);

it.each([undefined, "1"])(
  "caps the Blob fallback even with Content-Length %s",
  async (length) => {
    vi.stubGlobal("showSaveFilePicker", undefined);
    const chunk = new Uint8Array(1024 * 1024);
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        for (let i = 0; i < 65; i++) controller.enqueue(chunk);
        controller.close();
      },
    });
    const request = vi
      .fn<ArchiveRequest>()
      .mockResolvedValueOnce(Response.json(source))
      .mockResolvedValueOnce(
        new Response(body, {
          headers: {
            "Content-Type": "application/zip",
            ...(length ? { "Content-Length": length } : {}),
          },
        }),
      );
    mount(request, { kind: "export", id: "source" });
    fireEvent.click(await screen.findByRole("button", { name: "Export" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      /64 MiB.*streaming/i,
    );
    expect(
      screen.queryByRole("link", { name: "Save ZIP" }),
    ).not.toBeInTheDocument();
  },
);

it("uses the session ID when the download has no filename header", async () => {
  vi.stubGlobal("showSaveFilePicker", undefined);
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(
      new Response("zip", { headers: { "Content-Type": "application/zip" } }),
    );
  mount(request, { kind: "export", id: "source" });
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  expect(await screen.findByRole("link", { name: "Save ZIP" })).toHaveAttribute(
    "download",
    "coddy-session-source.zip",
  );
});

it.each([false, true])(
  "rejects an HTML download without saving it (picker: %s)",
  async (picker) => {
    const createWritable = vi.fn(async () => new WritableStream());
    vi.stubGlobal(
      "showSaveFilePicker",
      picker ? vi.fn(async () => ({ createWritable })) : undefined,
    );
    const request = vi
      .fn<ArchiveRequest>()
      .mockResolvedValueOnce(Response.json(source))
      .mockResolvedValueOnce(
        new Response("<title>Sign in</title>", {
          headers: { "Content-Type": "text/html" },
        }),
      );
    mount(request, { kind: "export", id: "source" });
    fireEvent.click(await screen.findByRole("button", { name: "Export" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Archive transfer failed",
    );
    expect(createWritable).not.toHaveBeenCalled();
    expect(
      screen.queryByRole("link", { name: "Save ZIP" }),
    ).not.toBeInTheDocument();
  },
);
