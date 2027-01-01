import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ArchiveRequest } from "./sessionArchive";
import { SessionsSidebar } from "./SessionsSidebar";

beforeEach(() => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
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

const project = { id: "p", name: "Project" };
const chat = {
  id: "chat",
  title: "Chat",
  cwd: "/project",
  workspaceGroupId: project.id,
  workspaceGroupName: project.name,
};
function catalog(groups = [project]) {
  return vi.fn(async (url: string) =>
    url === "/coddy/workspace/groups"
      ? Response.json({ groups })
      : new Response(null, { status: 404 }),
  );
}
function history(
  request: ArchiveRequest,
  sessions = [chat],
  groupMode: "project" | "workspace" = "project",
  selected = false,
  groupHints: (typeof chat)[] = [],
) {
  return render(
    <SessionsSidebar
      open
      sessionId=""
      sessions={sessions}
      groupHints={groupHints}
      groupMode={groupMode}
      projectFilter={selected ? "project:p" : "all"}
      onProjectFilterChange={vi.fn()}
      searchDraft=""
      onSearchDraftChange={vi.fn()}
      onSearchClear={vi.fn()}
      hasMore={!!groupHints.length}
      loadingMore={false}
      onLoadMore={vi.fn()}
      onPick={vi.fn()}
      onDelete={vi.fn()}
      archive={{
        node: "relay/a/b",
        scope: "remote",
        request,
        resolveProject: async (id) =>
          id === project.id ? "/primary" : undefined,
        models: [],
        onImported: vi.fn(),
      }}
    />,
  );
}

it("keeps Import project in the filters even with no chats, without extra archive buttons", async () => {
  const request = catalog();
  history(request, []);
  expect(screen.queryByTestId("history-empty-import")).toBeNull();
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  expect(screen.queryByText("Export project")).toBeNull();
  fireEvent.click(screen.getByRole("menuitem", { name: "Import project" }));
  expect(
    await screen.findByRole("dialog", { name: "Import project" }),
  ).toBeVisible();
  expect(screen.getByText("relay/a/b")).toBeVisible();
  expect(screen.getByLabelText("ZIP archive")).toHaveAttribute(
    "accept",
    ".zip,application/zip,application/x-zip-compressed",
  );
  expect(request.mock.calls.map(([url]) => url)).toEqual([
    "/coddy/workspace/groups",
  ]);
});

it.each(["project", "workspace"] as const)(
  "puts export next to Import session in the %s menu and previews just that project",
  async (mode) => {
    const request = catalog();
    history(request, [chat], mode);
    expect(screen.queryByRole("button", { name: "Export project" })).toBeNull();
    const button = await screen.findByTestId(/^session-group-menu-/);
    if (mode === "project")
      expect(button).toHaveAccessibleName("Actions for project Project");
    expect(button).toHaveClass("session-row-menu-trigger");
    fireEvent.click(button);
    expect(
      screen.getByRole("menuitem", { name: "Import session" }),
    ).toBeVisible();
    fireEvent.click(
      await screen.findByRole("menuitem", { name: "Export project" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "Export project" }),
    ).toBeVisible();
    expect(screen.queryByLabelText("Project")).toBeNull();
    expect(request).toHaveBeenCalledWith(
      "/coddy/projects/p/export?preview=1",
      expect.any(Object),
    );
  },
);

it("opens the project menu at the pointer and preselects the saved project for a session", async () => {
  history(catalog());
  await screen.findByTestId("session-group-menu-project:p");
  fireEvent.contextMenu(screen.getByTestId("session-group-toggle-project:p"), {
    clientX: 32,
    clientY: 100,
  });
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Import session" }),
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Project")).toHaveValue("p"),
  );
  expect(screen.getByLabelText("Destination folder")).toHaveValue("/primary");
});

it("keeps a selected saved project with no chats reachable without listing every empty project", async () => {
  history(
    catalog([project, { id: "q", name: "Other" }]),
    [],
    "workspace",
    true,
  );
  const heading = await screen.findByTestId("session-group-toggle-project:p");
  expect(heading).toHaveAttribute("aria-haspopup", "menu");
  expect(heading).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(heading);
  expect(heading).toHaveAttribute("aria-expanded", "true");
  expect(screen.queryByText("Other")).toBeNull();
  expect(
    screen.getByRole("menuitem", { name: "Export project" }),
  ).toBeVisible();
});

it.each([false, true])(
  "asks which project when a folder contains two projects (second off-page: %s)",
  async (offPage) => {
    const request = catalog([
      project,
      { id: "q", name: "Second" },
      { id: "z", name: "Unrelated" },
    ]);
    const second = {
      ...chat,
      id: "two",
      workspaceGroupId: "q",
      workspaceGroupName: "Second",
    };
    history(
      request,
      offPage ? [chat] : [chat, second],
      "workspace",
      false,
      offPage ? [second] : [],
    );
    fireEvent.click(screen.getByTestId("session-group-menu-cwd:/project"));
    fireEvent.click(
      await screen.findByRole("menuitem", { name: "Export project" }),
    );
    const select = await screen.findByLabelText("Project");
    expect(select).toHaveValue("");
    expect(select).toHaveTextContent("Second");
    expect(select).not.toHaveTextContent("Unrelated");
    expect(request.mock.calls.map(([url]) => url)).toEqual([
      "/coddy/workspace/groups",
    ]);
    fireEvent.change(select, { target: { value: "q" } });
    fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
    await waitFor(() =>
      expect(request).toHaveBeenLastCalledWith(
        "/coddy/projects/q/export?preview=1",
        expect.any(Object),
      ),
    );
  },
);

it.each(["workspace", "project"] as const)(
  "keeps forgotten projects out of the %s menu",
  async (mode) => {
    const request = catalog([]);
    history(request, [chat], mode);
    if (mode === "workspace") {
      fireEvent.click(screen.getByTestId("session-group-menu-cwd:/project"));
      expect(
        screen.getByRole("menuitem", { name: "Import session" }),
      ).toBeVisible();
    }
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith(
        "/coddy/workspace/groups",
        expect.any(Object),
      ),
    );
    expect(screen.queryByTestId("session-group-menu-project:p")).toBeNull();
    expect(screen.queryByText("Export project")).toBeNull();
  },
);

it("does not fall back from an offline owner to local fetch", async () => {
  const local = vi.fn();
  vi.stubGlobal("fetch", local);
  const request = vi.fn().mockRejectedValue(new Error("offline"));
  history(request);
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  await screen.findByRole("alert");
  expect(screen.queryByTestId("session-group-menu-project:p")).toBeNull();
  expect(local).not.toHaveBeenCalled();
});
