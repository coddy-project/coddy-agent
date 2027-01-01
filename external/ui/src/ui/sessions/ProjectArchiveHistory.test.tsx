import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SessionsSidebar } from "./SessionsSidebar";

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

function history(request: typeof fetch, empty = true) {
  return render(
    <SessionsSidebar
      open
      sessionId=""
      sessions={
        empty
          ? []
          : [
              {
                id: "chat",
                title: "Chat",
                cwd: "/project",
                workspaceGroupId: "p",
                workspaceGroupName: "Project",
              },
            ]
      }
      groupMode="project"
      searchDraft=""
      onSearchDraftChange={vi.fn()}
      onSearchClear={vi.fn()}
      hasMore={false}
      loadingMore={false}
      onLoadMore={vi.fn()}
      onPick={vi.fn()}
      onDelete={vi.fn()}
      archive={{
        node: "relay/a/b",
        scope: "remote",
        request,
        resolveProject: async () => undefined,
        models: [],
        onImported: vi.fn(),
      }}
    />,
  );
}

it("opens import from empty History and names the owner before preview", async () => {
  const request = vi.fn().mockResolvedValue(Response.json({ groups: [] }));
  history(request);
  fireEvent.click(screen.getByTestId("history-empty-import"));
  expect(await screen.findByText("relay/a/b")).toBeVisible();
  expect(screen.getByLabelText("ZIP archive")).toHaveAttribute(
    "accept",
    ".zip,application/zip,application/x-zip-compressed",
  );
  expect(
    request.mock.calls.every(([url]) => url === "/coddy/workspace/groups"),
  ).toBe(true);
});

it("offers import and export in History filters and loads projects through the owner", async () => {
  const request = vi
    .fn()
    .mockResolvedValue(
      Response.json({ groups: [{ id: "p", name: "Project" }] }),
    );
  history(request);
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  fireEvent.click(screen.getByTestId("history-export-project"));
  const picker = await screen.findByLabelText("Project");
  await waitFor(() => expect(picker).toHaveTextContent("Project"));
  expect(request).toHaveBeenCalledWith(
    "/coddy/workspace/groups",
    expect.any(Object),
  );
});

it("does not fall back to local fetch when the remote catalog fails", async () => {
  const local = vi.fn();
  vi.stubGlobal("fetch", local);
  const request = vi.fn().mockRejectedValue(new Error("offline"));
  history(request);
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  fireEvent.click(screen.getByTestId("history-export-project"));
  await screen.findByLabelText("Project");
  await waitFor(() => expect(request).toHaveBeenCalled());
  expect(local).not.toHaveBeenCalled();
});

it("opens export from a visible project heading", async () => {
  const request = vi
    .fn()
    .mockResolvedValue(
      Response.json({ groups: [{ id: "p", name: "Project" }] }),
    );
  history(request, false);
  const button = await screen.findByTestId("project-export-p");
  expect(button).toHaveClass("session-group-new");
  fireEvent.click(button);
  expect(
    await screen.findByRole("dialog", { name: "Export project" }),
  ).toBeVisible();
});
