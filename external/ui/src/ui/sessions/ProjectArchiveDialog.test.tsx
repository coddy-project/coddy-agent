import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProjectArchiveDialog } from "./ProjectArchiveDialog";

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const info = {
  kind: "project" as const,
  id: "p",
  name: "Project",
  cwd: "/private/p",
  roots: [],
  files: 2,
  bytes: 42,
  chats: 1,
  archived: 0,
  requiredBytes: 42,
  review: "review-token",
};
const zip = () =>
  new Response("zip", { headers: { "Content-Type": "application/zip" } });

it("shows the owner before uploading a supplied ZIP and opens a restored chat only on request", async () => {
  const file = new File(["zip"], "project.zip", { type: "application/zip" });
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(
      Response.json({ ...info, sessionIds: ["chat-1"] }, { status: 201 }),
    );
  const open = vi.fn();
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file }}
      node="remote/node"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={open}
    />,
  );
  expect(screen.getByText("remote/node")).toBeVisible();
  expect(request).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await screen.findByText("/private/p");
  expect(request.mock.calls[0]![0]).toBe("/coddy/projects/import?preview=1");
  expect(request.mock.calls[0]![1].body).toBe(file);
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  await screen.findByRole("button", { name: "Open restored chat" });
  expect(open).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Open restored chat" }));
  expect(open).toHaveBeenCalledWith(
    expect.objectContaining({ sessionIds: ["chat-1"] }),
    true,
  );
});

it("exports the reviewed project through the native save hook", async () => {
  const response = zip();
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(response);
  const save = vi.fn(async () => {});
  vi.stubGlobal("coddyArchiveSave", save);
  render(
    <ProjectArchiveDialog
      intent={{ kind: "export", id: "p" }}
      node="remote/node"
      projects={[{ id: "p", name: "Project" }]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  await screen.findByText("/private/p");
  fireEvent.click(screen.getByRole("button", { name: "Export" }));
  await waitFor(() => expect(save).toHaveBeenCalled());
  expect(request.mock.calls[1]![0]).toContain("review=review-token");
  expect(save).toHaveBeenCalledWith(
    response,
    expect.stringMatching(/\.zip$/),
    expect.any(AbortSignal),
  );
});

it("cancels a preview and ignores a late answer", async () => {
  let finish!: (response: Response) => void;
  const request = vi.fn().mockReturnValue(
    new Promise<Response>((resolve) => {
      finish = resolve;
    }),
  );
  const file = new File(["zip"], "story.zip");
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file }}
      node="remote"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel transfer" }));
  expect(request.mock.calls[0]![1].signal.aborted).toBe(true);
  finish(Response.json(info));
  await waitFor(() =>
    expect(
      screen.queryByTestId("project-archive-preview"),
    ).not.toBeInTheDocument(),
  );
});

it("hands a detected session ZIP to the existing session workflow", async () => {
  const file = new File(["zip"], "session.zip");
  const session = vi.fn();
  const request = vi.fn().mockResolvedValue(Response.json({ kind: "session" }));
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file }}
      node="remote"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={session}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await waitFor(() => expect(session).toHaveBeenCalledWith(file));
  expect(request).toHaveBeenCalledTimes(1);
});

it("previews source and explicitly opts in to non-sensitive dotfiles", async () => {
  const request = vi.fn().mockResolvedValue(Response.json(info));
  render(
    <ProjectArchiveDialog
      intent={{ kind: "export" }}
      node="remote"
      projects={[{ id: "p", name: "Project" }]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.change(screen.getByLabelText("Project"), {
    target: { value: "p" },
  });
  fireEvent.click(screen.getByLabelText("Source files only"));
  fireEvent.click(
    screen.getByLabelText("Include hidden files except excluded paths"),
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await screen.findByText("/private/p");
  expect(request.mock.calls[0]![0]).toBe(
    "/coddy/projects/p/export?preview=1&source=1&dotfiles=1",
  );
});

it("refreshes the project list when the result is closed with the header button", async () => {
  const file = new File(["zip"], "project.zip");
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(
      Response.json({ ...info, sessionIds: [] }, { status: 201 }),
    );
  const imported = vi.fn();
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file }}
      node="local"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={imported}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await screen.findByText("/private/p");
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  await screen.findByRole("button", { name: "Open project" });
  fireEvent.click(screen.getAllByRole("button", { name: "Close" })[0]!);
  expect(imported).toHaveBeenCalledWith(
    expect.objectContaining({ id: "p" }),
    false,
  );
});

it("explains when a workspace lock prevents opening an empty restored project", async () => {
  const file = new File(["zip"], "project.zip");
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(
      Response.json({ ...info, sessionIds: [] }, { status: 201 }),
    );
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file }}
      node="local"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
      projectOpenBlocked
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await screen.findByText("/private/p");
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  expect(
    await screen.findByText(
      "Leave the locked workspace before opening this project.",
    ),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Open project" })).toBeDisabled();
});

it("offers a verified local copy only in the export preview and closes after forgetting it", async () => {
  let finish!: (response: Response) => void;
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(
      Response.json({
        revision: "rev",
        location: "/copies/main",
        roots: 1,
        files: 2,
        bytes: 42,
        chats: 3,
        shared: 0,
      }),
    )
    .mockReturnValueOnce(
      new Promise<Response>((resolve) => {
        finish = resolve;
      }),
    );
  const close = vi.fn();
  render(
    <ProjectArchiveDialog
      intent={{ kind: "export", id: "p" }}
      node="local"
      localCopy
      projects={[{ id: "p", name: "Project" }]}
      models={[]}
      request={request}
      onClose={close}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Forget saved entry" }),
  );
  expect(request).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByRole("button", { name: "Confirm forgetting" }));
  expect(screen.getByRole("button", { name: "Export" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Close" })).toBeDisabled();
  fireEvent(
    screen.getByRole("dialog"),
    new Event("cancel", { cancelable: true }),
  );
  expect(close).not.toHaveBeenCalled();
  finish(new Response(null, { status: 204 }));
  await waitFor(() => expect(close).toHaveBeenCalledOnce());
  expect(request).toHaveBeenLastCalledWith(
    "/coddy/projects/p/copy?revision=rev&confirm=forget",
    expect.objectContaining({ method: "DELETE" }),
  );
});

it("clears the old conflict and displays the actual destination after renaming", async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ ...info, conflict: true }))
    .mockResolvedValueOnce(
      Response.json(
        { ...info, cwd: "/copies/new/main", name: "New project" },
        { status: 201 },
      ),
    );
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file: new File(["zip"], "source.zip") }}
      node="local"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  await screen.findByRole("alert");
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "New project" },
  });
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Import" }));
  expect(await screen.findByText("/copies/new/main")).toBeVisible();
  expect(screen.queryByText("/private/p")).toBeNull();
});

it("requires a fresh review after a stale export", async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json(info))
    .mockResolvedValueOnce(new Response("stale", { status: 409 }))
    .mockResolvedValueOnce(Response.json({ ...info, review: "fresh" }))
    .mockResolvedValueOnce(zip());
  vi.stubGlobal(
    "coddyArchiveSave",
    vi.fn(async () => {}),
  );
  render(
    <ProjectArchiveDialog
      intent={{ kind: "export", id: "p" }}
      node="local"
      projects={[{ id: "p", name: "Project" }]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Preview archive" }),
  );
  fireEvent.click(await screen.findByRole("button", { name: "Export" }));
  expect(request.mock.calls[3]![0]).toContain("review=fresh");
});

it("rejects malformed preview arrays", async () => {
  const request = vi
    .fn()
    .mockResolvedValue(Response.json({ ...info, roots: "bad" }));
  render(
    <ProjectArchiveDialog
      intent={{ kind: "export", id: "p" }}
      node="local"
      projects={[]}
      models={[]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Export" })).toBeNull();
});

it("does not reuse a model override when a different file is previewed", async () => {
  const request = vi.fn().mockImplementation(async () => Response.json(info));
  render(
    <ProjectArchiveDialog
      intent={{ kind: "import", file: new File(["zip"], "first.zip") }}
      node="local"
      projects={[]}
      models={["replacement"]}
      request={request}
      onClose={vi.fn()}
      onSession={vi.fn()}
      onImported={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  fireEvent.change(await screen.findByLabelText("Destination model"), {
    target: { value: "replacement" },
  });
  fireEvent.change(screen.getByLabelText("ZIP archive"), {
    target: { files: [new File(["zip"], "second.zip")] },
  });
  fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
  expect(await screen.findByLabelText("Destination model")).toHaveValue("");
});
