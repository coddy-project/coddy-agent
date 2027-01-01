import { SessionsSidebar } from "./SessionsSidebar";
import {
  act,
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
  vi.restoreAllMocks();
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
  options: Partial<Parameters<typeof SessionArchiveDialog>[0]> = {},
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
      {...options}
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
  const onImported = mount(request, { kind: "import", cwd: "/other" });
  expect(screen.getByText(/relay\/node-b/)).toBeVisible();
  expect(request).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText("Project"), {
    target: { value: "saved" },
  });
  expect(screen.getByLabelText("Project")).toHaveValue("saved");
  await waitFor(() =>
    expect(screen.getByLabelText("Destination folder")).toHaveValue(
      "/destination",
    ),
  );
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
    name: "Import",
  });
  expect(screen.getByLabelText("Destination model")).toHaveValue("local-model");
  expect(restore).toBeEnabled();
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
  expect(await screen.findByRole("button", { name: "Import" })).toBeDisabled();
  expect(screen.getByRole("alert")).toHaveTextContent(
    /configure a chat model/i,
  );
});

function renderHistory(
  groupMode: "project" | "workspace" | "tag",
  { empty = false, withEdits = false } = {},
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
      {...(withEdits && {
        onPin: vi.fn(),
        onTitleSave: vi.fn(),
        onTagsSave: vi.fn(),
      })}
      onArchive={vi.fn()}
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

it("groups export separately between tags and archive, without import", async () => {
  const { request } = renderHistory("tag", { withEdits: true });
  expect(screen.queryByTestId(/^session-group-menu-/)).not.toBeInTheDocument();
  fireEvent.click(screen.getByTestId("session-menu-row"));
  expect(
    screen.queryByRole("menuitem", { name: /Import session/ }),
  ).not.toBeInTheDocument();
  const action = screen.getByRole("menuitem", { name: "Export" });
  const archive = screen.getByRole("menuitem", { name: "Archive" });
  expect(action.previousElementSibling).toBe(
    screen.getByRole("menuitem", { name: "Tags" }),
  );
  expect(action.nextElementSibling).toBe(archive);
  expect(action).toHaveClass("starts-group");
  expect(archive).toHaveClass("starts-group");
  fireEvent.click(action);
  await screen.findByText("Archived chat");
  expect(request.mock.lastCall?.[0]).toBe(
    "/coddy/sessions/row/export?preview=1",
  );
});

it("opens the full session menu above the trigger when 180px below cannot fit it", () => {
  renderHistory("tag", { withEdits: true });
  const trigger = screen.getByTestId("session-menu-row");
  const rect = new DOMRect(30, window.innerHeight - 206, 26, 26);
  vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(rect);
  fireEvent.click(trigger);
  const menu = screen.getByRole("menu");
  expect(menu.style.top).toBe("");
  expect(parseFloat(menu.style.bottom)).toBeGreaterThanOrEqual(
    window.innerHeight - rect.top,
  );
});

it.each([
  { y: 140, edge: "top", offset: 172, maxHeight: 170 },
  { y: 200, edge: "bottom", offset: 156, maxHeight: 186 },
])(
  "scrolls the menu on the roomier side (trigger at $y)",
  ({ y, edge, offset, maxHeight }) => {
    vi.stubGlobal("innerHeight", 350);
    renderHistory("tag", { withEdits: true });
    const trigger = screen.getByTestId("session-menu-row");
    vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(
      new DOMRect(30, y, 26, 26),
    );
    fireEvent.click(trigger);
    expect(screen.getByRole("menu")).toHaveStyle({
      [edge]: `${offset}px`,
      maxHeight: `${maxHeight}px`,
      overflowY: "auto",
    });
  },
);

it("omits the leading separator when Export is the first action", () => {
  renderHistory("tag");
  fireEvent.click(screen.getByTestId("session-menu-row"));
  const action = screen.getByRole("menuitem", { name: "Export" });
  expect(action.previousElementSibling).toBeNull();
  expect(action).not.toHaveClass("starts-group");
  expect(screen.getByRole("menuitem", { name: "Archive" })).toHaveClass(
    "starts-group",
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
  fireEvent.click(screen.getByRole("menuitem", { name: "Import session" }));
  expect(await screen.findByLabelText("Destination folder")).toHaveValue(
    "/work/Project B",
  );
  expect(screen.getByLabelText("Project")).toHaveValue("");
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "story.zip")] },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Import" }));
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
  expect(request.mock.calls.map(([url]) => url)).toEqual([
    "/coddy/workspace/groups",
  ]);
  request.mockClear();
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
    renderHistory("project", { empty });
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
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  },
);

it("uses the native archive saver before the browser picker or buffered download", async () => {
  const save = vi.fn(async () => {});
  const picker = vi.fn();
  vi.stubGlobal("coddyArchiveSave", save);
  vi.stubGlobal("showSaveFilePicker", picker);
  const response = zipResponse();
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(
      Response.json({ ...source, bytes: 90 * 1024 * 1024 }),
    )
    .mockResolvedValueOnce(response);
  const onClose = vi.fn();
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(picker).not.toHaveBeenCalled();
  expect(save).toHaveBeenCalledWith(
    response,
    "coddy-session-source.zip",
    expect.any(AbortSignal),
  );
});

function zipResponse() {
  return new Response("zip", {
    headers: { "Content-Type": "application/zip" },
  });
}

it("downloads once and closes after the ZIP arrives, even without a file picker", async () => {
  vi.stubGlobal("showSaveFilePicker", undefined);
  vi.stubGlobal(
    "URL",
    class extends URL {
      static createObjectURL = vi.fn(() => "blob:archive");
      static revokeObjectURL = vi.fn();
    },
  );
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  let finish!: (r: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockReturnValueOnce(pending);
  const onClose = vi.fn();
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  const submit = await screen.findByRole("button", { name: "Export" });
  fireEvent.click(submit);
  expect(submit).toBeDisabled();
  expect(submit).toHaveAttribute("aria-busy", "true");
  fireEvent.click(submit);
  expect(onClose).not.toHaveBeenCalled();
  expect(click).not.toHaveBeenCalled();
  await act(async () => finish(zipResponse()));
  await waitFor(() => expect(click).toHaveBeenCalledTimes(1));
  expect(request).toHaveBeenCalledTimes(2);
  expect(click.mock.contexts[0]).toMatchObject({
    href: "blob:archive",
    download: "coddy-session-source.zip",
  });
  expect(onClose).toHaveBeenCalledTimes(1);
  expect(URL.revokeObjectURL).not.toHaveBeenCalled();
});

it("does not ask for a file picker before downloading a small ZIP", async () => {
  const picker = vi.fn();
  vi.stubGlobal("showSaveFilePicker", picker);
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(zipResponse());
  mount(request, { kind: "export", id: "source" });
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  await waitFor(() => expect(click).toHaveBeenCalledOnce());
  expect(picker).not.toHaveBeenCalled();
});

it("uses native sharing only on explicit request and closes on success", async () => {
  const share = vi.fn(async () => {});
  vi.stubGlobal("navigator", { canShare: () => true, share });
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(zipResponse());
  const onClose = vi.fn();
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  fireEvent.click(await screen.findByRole("button", { name: "Share ZIP" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(click).not.toHaveBeenCalled();
  expect(share).toHaveBeenCalledWith({
    files: [expect.objectContaining({ name: "coddy-session-source.zip" })],
  });
});

it("checks the actual ZIP before sharing and keeps Export available if the file is refused", async () => {
  const share = vi.fn();
  vi.stubGlobal("navigator", {
    canShare: ({ files }: { files: File[] }) =>
      files[0]?.name === "session.zip",
    share,
  });
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(zipResponse());
  const onClose = vi.fn();
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  fireEvent.click(await screen.findByRole("button", { name: "Share ZIP" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/share.*Export/);
  expect(screen.getByRole("button", { name: "Export" })).toBeEnabled();
  expect(share).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
});

it("clears a failed project lookup when leaving that project, not when uploading a ZIP", async () => {
  mount(
    async () => Response.json(source),
    { kind: "import", cwd: "/original" },
    ["local-model"],
    {
      resolveProject: async () => {
        throw new Error("lookup failed");
      },
    },
  );
  const select = (value: string) =>
    fireEvent.change(screen.getByLabelText("Project"), { target: { value } });
  select("saved");
  await screen.findByText(/lookup failed/);
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "example.zip")] },
  });
  await screen.findByText(source.title);
  expect(screen.getByRole("alert")).toHaveTextContent("lookup failed");
  select("");
  expect(screen.queryByText(/lookup failed/)).not.toBeInTheDocument();
});

it("keeps the preview on cancellation and ignores a late ZIP", async () => {
  const onClose = vi.fn();
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => {});
  let finish!: (r: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockReturnValueOnce(pending);
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  const submit = await screen.findByRole("button", { name: "Export" });
  fireEvent.click(submit);
  fireEvent.click(screen.getByRole("button", { name: "Cancel transfer" }));
  await act(async () => finish(zipResponse()));
  await waitFor(() => expect(submit).toBeEnabled());
  expect(onClose).not.toHaveBeenCalled();
  expect(click).not.toHaveBeenCalled();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("streams large archives to the picker and closes only after the write", async () => {
  const writes: number[] = [];
  const onClose = vi.fn();
  const stream = new WritableStream<Uint8Array>({
    write(chunk) {
      writes.push(chunk.length);
    },
    close() {
      expect(onClose).not.toHaveBeenCalled();
    },
  });
  const picker = vi.fn(async () => ({ createWritable: async () => stream }));
  vi.stubGlobal("showSaveFilePicker", picker);
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(
      Response.json({ ...source, bytes: 90 * 1024 * 1024 }),
    )
    .mockResolvedValueOnce(zipResponse());
  mount(request, { kind: "export", id: "source" }, [], { onClose });
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
  expect(writes).toEqual([3]);
  expect(picker).toHaveBeenCalledOnce();
});

it("shows the saved model, resets an override for a new file, and falls back to the server default", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json({ ...source, modelAvailable: true }))
    .mockResolvedValueOnce(Response.json({ ...source, model: "unavailable" }));
  mount(
    request,
    { kind: "import", cwd: "/original" },
    ["first", "source-model", "server-default"],
    { defaultModel: "server-default" },
  );
  const model = screen.getByLabelText("Destination model");
  const pick = (name: string) =>
    fireEvent.change(screen.getByLabelText("ZIP archive"), {
      target: { files: [new File(["zip"], name)] },
    });
  pick("first.zip");
  await screen.findByText(source.title);
  expect(model).toHaveValue("source-model");
  fireEvent.change(model, { target: { value: "first" } });
  expect(model).toHaveValue("first");
  pick("second.zip");
  await screen.findByText(source.title);
  expect(model).toHaveValue("server-default");
  expect(screen.queryByText(/use archived model/i)).not.toBeInTheDocument();
});

it("never applies a late project folder to a different project or the standalone folder", async () => {
  let finish!: (p: string) => void;
  const pending = new Promise<string>((resolve) => {
    finish = resolve;
  });
  const resolveProject = vi
    .fn()
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce("/new");
  mount(
    async () => Response.json(source),
    { kind: "import", cwd: "/original" },
    ["local-model"],
    {
      resolveProject,
      projects: [
        { id: "slow", name: "Slow" },
        { id: "fast", name: "Fast" },
      ],
    },
  );
  const folder = screen.getByLabelText("Destination folder");
  const select = (value: string) =>
    fireEvent.change(screen.getByLabelText("Project"), { target: { value } });
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "example.zip")] },
  });
  await screen.findByText(source.title);
  select("slow");
  expect(folder).toHaveValue("");
  expect(screen.getByRole("button", { name: "Import" })).toBeDisabled();
  select("fast");
  await waitFor(() => expect(folder).toHaveValue("/new"));
  await act(async () => finish("/stale"));
  expect(folder).toHaveValue("/new");
  select("");
  expect(folder).toHaveValue("/original");
});

it("requires a manual project path if no folder is known instead of sending the previous one", async () => {
  mount(
    async () => Response.json(source),
    { kind: "import", cwd: "/original" },
    ["local-model"],
    { resolveProject: async () => undefined },
  );
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "example.zip")] },
  });
  await screen.findByText(source.title);
  fireEvent.change(screen.getByLabelText("Project"), {
    target: { value: "saved" },
  });
  await screen.findByText(/Enter the absolute path to the project folder/);
  const folder = screen.getByLabelText("Destination folder");
  expect(folder).toHaveValue("");
  const submit = screen.getByRole("button", { name: "Import" });
  expect(submit).toBeDisabled();
  fireEvent.change(folder, { target: { value: "/manual" } });
  expect(submit).toBeEnabled();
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
      .mockResolvedValueOnce(
        Response.json({ ...source, bytes: 90 * 1024 * 1024 }),
      )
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
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  },
);
