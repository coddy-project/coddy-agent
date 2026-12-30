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
  cwd: "/source",
  model: "source-model",
  createdAt: "2026-01-01T12:00:00Z",
  updatedAt: "2026-01-01T12:00:00Z",
  files: 2,
  bytes: 42,
  dependencies: ["/not/copied"],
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

it("previews source metadata, preselects the project, and opens the new id", async () => {
  const request = vi
    .fn<ArchiveRequest>()
    .mockResolvedValueOnce(Response.json(source))
    .mockResolvedValueOnce(
      Response.json(
        { ...source, id: "new-id", cwd: "/destination" },
        { status: 201 },
      ),
    );
  const onImported = mount(request, { kind: "import", projectId: "saved" });
  expect(screen.getByLabelText("Project")).toHaveValue("saved");
  const file = new File(["zip"], "story.zip");
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [file] },
  });
  expect(await screen.findByText("Archived chat")).toBeVisible();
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
  mount(request, { kind: "import" }, []);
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

it.each([true, false])(
  "retains the row project while the catalog loads (exists: %s)",
  async (exists) => {
    let resolveCatalog!: (response: Response) => void;
    const catalog = new Promise<Response>((resolve) => {
      resolveCatalog = resolve;
    });
    vi.stubGlobal("fetch", vi.fn().mockReturnValue(catalog));
    const request = vi
      .fn<ArchiveRequest>()
      .mockResolvedValue(Response.json({ ...source, modelAvailable: true }));
    render(
      <SessionsSidebar
        open
        sessionId=""
        sessions={[{ id: "row", title: "A chat", workspaceGroupId: "saved" }]}
        groupMode="none"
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
      />,
    );
    fireEvent.click(screen.getByTestId("session-menu-row"));
    fireEvent.click(screen.getByTestId("session-menu-import-row"));
    fireEvent.change(await screen.findByLabelText("ZIP archive"), {
      target: { files: [new File(["zip"], "story.zip")] },
    });
    const restore = await screen.findByRole("button", {
      name: "Restore as new session",
    });
    expect(screen.getByLabelText("Project")).toHaveValue("saved");
    expect(restore).toBeDisabled();
    resolveCatalog(
      Response.json({
        groups: exists ? [{ id: "saved", name: "Project B" }] : [],
      }),
    );
    if (exists) {
      await screen.findByRole("option", { name: "Project B" });
      expect(restore).toBeEnabled();
    } else {
      expect(restore).toBeDisabled();
      expect(await screen.findByRole("alert")).toHaveTextContent(
        /project is no longer available/i,
      );
    }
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
    fireEvent.click(
      await screen.findByRole("button", { name: "Download archive" }),
    );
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
  fireEvent.click(
    await screen.findByRole("button", { name: "Download archive" }),
  );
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
    fireEvent.click(
      await screen.findByRole("button", { name: "Download archive" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Archive transfer failed",
    );
    expect(createWritable).not.toHaveBeenCalled();
    expect(
      screen.queryByRole("link", { name: "Save ZIP" }),
    ).not.toBeInTheDocument();
  },
);
