import { useState } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { persistWorkspaceGroup } from "../chat/workspaceGroup";
import { SessionsSidebar } from "./SessionsSidebar";
import {
  DEFAULT_PROJECT_FILTER,
  isSessionProjectFilter,
  type SessionProjectFilter,
} from "./projectFilter";
import type { SessionRow } from "./types";
import type { SessionGroupMode } from "./sessionGroups";
import {
  readSessionPref,
  SESSION_PREF_COOKIES,
  writeSessionPref,
} from "./sessionPrefs";

const id = "a".repeat(64);
const other = "b".repeat(64);
const cwd = "/repo";
const sessions = [
  { id: "standalone", title: "Standalone", cwd },
  { id: "linked", title: "Linked", cwd: "/wt", repoRoot: cwd },
  {
    id: "selected",
    title: "Selected",
    cwd,
    workspaceGroupId: id,
    workspaceGroupName: "Storefront",
  },
  {
    id: "another",
    title: "Another",
    cwd,
    workspaceGroupId: other,
    workspaceGroupName: "Billing",
  },
];
function History({
  rows = sessions,
  onNewChatInProject = vi.fn(),
  groupHints,
  error = null,
  loadingMore = false,
  searchDraft = "",
  initialGroupMode = "none",
  hasMore = false,
  onLoadMore = () => {},
}: {
  rows?: SessionRow[];
  onNewChatInProject?: (id: string) => void;
  groupHints?: SessionRow[];
  error?: string | null;
  loadingMore?: boolean;
  searchDraft?: string;
  initialGroupMode?: SessionGroupMode;
  hasMore?: boolean;
  onLoadMore?: () => void;
}) {
  const [projectFilter, setFilter] = useState<SessionProjectFilter>(
    () =>
      readSessionPref(SESSION_PREF_COOKIES.project, isSessionProjectFilter) ??
      DEFAULT_PROJECT_FILTER,
  );
  const [groupMode, setMode] = useState<SessionGroupMode>(initialGroupMode);
  return (
    <SessionsSidebar
      open
      sessionId=""
      sessions={rows}
      onNewChatInProject={onNewChatInProject}
      {...(groupHints ? { groupHints } : {})}
      error={error}
      projectFilter={projectFilter}
      onProjectFilterChange={(filter) => {
        setFilter(filter);
        writeSessionPref(SESSION_PREF_COOKIES.project, filter);
      }}
      groupMode={groupMode}
      onGroupModeChange={setMode}
      onDelete={vi.fn()}
      onPick={vi.fn()}
      searchDraft={searchDraft}
      onSearchDraftChange={vi.fn()}
      onSearchClear={vi.fn()}
      hasMore={hasMore}
      loadingMore={loadingMore}
      onLoadMore={onLoadMore}
    />
  );
}
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  document.cookie = `${SESSION_PREF_COOKIES.project}=; Path=/; Max-Age=0`;
});
function open(section: string) {
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  fireEvent.click(screen.getByTestId(`sessions-filter-section-${section}`));
  return within(screen.getByTestId(`sessions-filter-submenu-${section}`));
}
test("History filters and groups chats by the project selected at creation", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({
      groups: [
        { id, name: "Storefront" },
        { id: "c".repeat(64), name: "Unused" },
      ],
    }),
  );
  render(<History />);
  const projects = open("project");
  await projects.findByText("Unused");
  expect(
    projects
      .getAllByRole("menuitemradio")
      .map((item) => item.querySelector("span")?.textContent),
  ).toEqual(["All projects", "Billing", "Storefront", "Unused"]);
  fireEvent.click(projects.getByText("Storefront"));
  expect(screen.getByText("Selected")).toBeInTheDocument();
  for (const name of ["Standalone", "Linked", "Another"])
    expect(screen.queryByText(name)).toBeNull();
  fireEvent.click(open("project").getByText("All projects"));
  fireEvent.click(open("group").getByText("Projects"));
  expect(
    screen.getByText("Storefront").closest(".session-group"),
  ).toHaveTextContent("Selected");
  const ungrouped = screen.getByText("No project").closest(".session-group");
  expect(ungrouped).toHaveTextContent("Standalone");
  expect(ungrouped).toHaveTextContent("Linked");
  expect(ungrouped).not.toHaveTextContent("Selected");
});

test("History shows the new chat button before the saved projects arrive", async () => {
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  vi.stubGlobal("fetch", () => pending);
  const start = vi.fn();
  render(<History initialGroupMode="project" onNewChatInProject={start} />);
  const button = screen.getByTestId(`session-group-new-project:${id}`);
  button.focus();
  fireEvent.click(button);
  expect(start).toHaveBeenCalledExactlyOnceWith(id);
  expect(screen.queryByTestId("session-group-new-no-project")).toBeNull();

  await act(async () => {
    finish(Response.json({ groups: [{ id, name: "Storefront" }] }));
  });
  expect(screen.getByTestId(`session-group-new-project:${id}`)).toBe(button);
  expect(button).toHaveFocus();
  const deleted = screen.getByTestId(`session-group-toggle-project:${other}`);
  expect(deleted.nextElementSibling).toHaveClass("session-group-new-space");
  expect(deleted.nextElementSibling).toHaveAttribute("aria-hidden", "true");
  expect(screen.queryByTestId(`session-group-new-project:${other}`)).toBeNull();
});

test("an open History offers the first project chat without reopening the panel", async () => {
  const project = { id, name: "Renamed", revision: "v1", folders: [] };
  let saved = false;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url === "/coddy/workspace/groups")
      return Response.json({ groups: saved ? [project] : [] });
    if (init?.method === "PUT") {
      saved = true;
      return Response.json(project);
    }
    return Response.json({ folders: [] });
  });
  render(<History initialGroupMode="project" />);
  const button = `session-group-new-project:${id}`;
  await waitFor(() => expect(screen.queryByTestId(button)).toBeNull());
  await act(async () => {
    await persistWorkspaceGroup(
      cwd,
      { name: "Renamed", folders: [] },
      async () => false,
    );
  });
  expect(await screen.findByTestId(button)).toHaveAccessibleName(
    "New chat · Renamed",
  );
});

test("History starts a new chat only from a saved project heading", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({ groups: [{ id, name: "Storefront" }] }),
  );
  const start = vi.fn();
  render(<History initialGroupMode="project" onNewChatInProject={start} />);
  const button = await screen.findByTestId(`session-group-new-project:${id}`);
  expect(button).toHaveAccessibleName("New chat · Storefront");
  await waitFor(() =>
    expect(screen.getAllByTestId(/^session-group-new-/)).toEqual([button]),
  );
  fireEvent.click(button);
  expect(start).toHaveBeenCalledExactlyOnceWith(id);
  expect(screen.getByText("Selected")).toBeInTheDocument();
});

test("starting a chat from an off-page project leaves its heading folded", async () => {
  stubPaging();
  vi.stubGlobal("fetch", async () =>
    Response.json({ groups: [{ id, name: "Storefront" }] }),
  );
  const start = vi.fn();
  const loadMore = vi.fn();
  render(
    <History
      initialGroupMode="project"
      rows={[]}
      groupHints={[sessions[2]!]}
      hasMore
      onLoadMore={loadMore}
      onNewChatInProject={start}
    />,
  );
  fireEvent.click(await screen.findByTestId(`session-group-new-project:${id}`));
  expect(start).toHaveBeenCalledExactlyOnceWith(id);
  expect(loadMore).not.toHaveBeenCalled();
  expect(
    screen.getByTestId(`session-group-toggle-project:${id}`),
  ).toHaveAttribute("aria-expanded", "false");
});

test.each(["hidden rows", "saved projects"])(
  "project headings use the same labels as the filter when names collide with %s",
  async (source) => {
    const saved = source === "saved projects";
    vi.stubGlobal("fetch", async () =>
      Response.json({
        groups: saved ? [{ id: other, name: "Storefront" }] : [],
      }),
    );
    const rows = saved
      ? sessions.filter((row) => row.workspaceGroupId !== other)
      : sessions.map((row) =>
          row.workspaceGroupId === other
            ? { ...row, workspaceGroupName: "Storefront" }
            : row,
        );
    writeSessionPref(SESSION_PREF_COOKIES.project, `project:${id}`);
    render(<History rows={rows} initialGroupMode="project" />);

    expect(await screen.findByText("Storefront (aaaaaa)")).toBeInTheDocument();
    const projects = open("project");
    expect(
      await projects.findByText("Storefront (bbbbbb)"),
    ).toBeInTheDocument();
    expect(projects.getByText("Storefront (aaaaaa)")).toBeInTheDocument();
    expect(
      screen.getByTestId(`session-group-toggle-project:${id}`),
    ).toHaveTextContent("Storefront (aaaaaa)");
    expect(screen.queryByTestId(`session-group-project:${other}`)).toBeNull();
  },
);

test("a persisted project missing from the catalog has a fallback and can be cleared", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({ groups: [{ id: "c".repeat(64), name: "Saved project" }] }),
  );
  writeSessionPref(SESSION_PREF_COOKIES.project, `project:${id}`);
  const rows = sessions.filter((row) => row.workspaceGroupId !== id);
  render(<History rows={rows} />);

  expect(screen.getByTestId("sessions-empty")).toBeInTheDocument();
  const projects = open("project");
  expect(await projects.findByText("Saved project")).toBeInTheDocument();
  expect(
    screen.getByTestId("sessions-filter-section-project"),
  ).toHaveTextContent("Selected project");
  expect(projects.queryByRole("menuitemradio", { checked: true })).toBeNull();
  fireEvent.click(projects.getByText("All projects"));
  expect(await screen.findByText("Another")).toBeInTheDocument();
  expect(
    readSessionPref(SESSION_PREF_COOKIES.project, isSessionProjectFilter),
  ).toBe(DEFAULT_PROJECT_FILTER);
});

test("a project filter keeps paging when the first page contains no matches", () => {
  const observe = vi.fn();
  const disconnect = vi.fn();
  const firstPage = sessions.filter((row) => row.workspaceGroupId !== id);
  let intersect: (() => void) | undefined;
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(callback: IntersectionObserverCallback) {
        intersect = () =>
          callback(
            [{ isIntersecting: true } as IntersectionObserverEntry],
            this as unknown as IntersectionObserver,
          );
      }
      observe = observe;
      disconnect = disconnect;
    },
  );

  writeSessionPref(SESSION_PREF_COOKIES.project, `project:${id}`);
  const onLoadMore = vi.fn();
  const { container, rerender } = render(
    <History rows={firstPage} hasMore onLoadMore={onLoadMore} />,
  );
  expect(screen.queryByTestId("sessions-empty")).toBeNull();
  expect(screen.queryByTestId("session-row-selected")).toBeNull();
  expect(screen.queryByTestId("session-row-another")).toBeNull();
  const sentinel = container.querySelector(".sessions-scroll-sentinel");
  expect(sentinel).not.toBeNull();
  expect(observe).toHaveBeenCalledExactlyOnceWith(sentinel);
  act(() => intersect!());
  expect(onLoadMore).toHaveBeenCalledTimes(1);

  rerender(<History rows={sessions} onLoadMore={onLoadMore} />);
  expect(screen.getByTestId("session-row-selected")).toBeInTheDocument();
  expect(screen.queryByTestId("session-row-another")).toBeNull();
  expect(screen.queryByTestId("sessions-empty")).toBeNull();
  expect(disconnect).toHaveBeenCalledTimes(1);
});

function stubPaging() {
  const observe = vi.fn();
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe = observe;
      disconnect() {}
    },
  );
  return observe;
}

test("Folder shows off-page paths before scrolling and opens them on demand", () => {
  stubPaging();
  writeSessionPref(SESSION_PREF_COOKIES.project, `project:${id}`);
  const onLoadMore = vi.fn();
  const folder = { id: "late", cwd: "/old/repo", workspaceGroupId: id };
  const { rerender } = render(
    <History
      initialGroupMode="workspace"
      hasMore
      onLoadMore={onLoadMore}
      groupHints={[
        folder,
        { id: "hidden", cwd: "/hidden", workspaceGroupId: other },
        { id: "dup", cwd, workspaceGroupId: id },
      ]}
    />,
  );
  expect(screen.queryByText("hidden")).toBeNull();
  expect(screen.getAllByText("repo")).toHaveLength(2);
  expect(screen.getByText(folder.cwd)).toBeInTheDocument();
  const heading = screen.getByTestId(`session-group-toggle-cwd:${folder.cwd}`);
  expect(heading).toHaveAttribute("aria-expanded", "false");
  expect(onLoadMore).not.toHaveBeenCalled();
  fireEvent.click(heading);
  expect(onLoadMore).toHaveBeenCalledTimes(1);
  rerender(
    <History
      rows={[...sessions, { ...sessions[2]!, id: "old", cwd: folder.cwd }]}
    />,
  );
  expect(screen.getAllByText("repo")).toHaveLength(2);
  expect(heading).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByTestId("session-row-old")).toBeInTheDocument();
});

test("a failed folder page stops loading and the heading can retry", () => {
  const observe = stubPaging();
  const onLoadMore = vi.fn();
  const view = (error: string | null, loadingMore = false, match = false) => (
    <History
      initialGroupMode="workspace"
      hasMore
      onLoadMore={onLoadMore}
      groupHints={[{ id: "late", cwd: "/old" }]}
      loadingMore={loadingMore}
      error={error}
      rows={match ? [...sessions, { id: "late", cwd: "/old" }] : sessions}
    />
  );
  const { rerender } = render(view(null));
  const heading = screen.getByTestId("session-group-toggle-cwd:/old");
  fireEvent.click(heading);
  rerender(view(null, true));
  observe.mockClear();
  rerender(view("offline"));
  expect(observe).not.toHaveBeenCalled();
  expect(heading).toHaveAttribute("aria-expanded", "false");
  expect(onLoadMore).toHaveBeenCalledTimes(1);
  fireEvent.click(heading);
  expect(onLoadMore).toHaveBeenCalledTimes(2);
  rerender(view("offline", true));
  rerender(view(null));
  expect(onLoadMore).toHaveBeenCalledTimes(3);
  rerender(view(null, true));
  rerender(view(null, false, true));
  expect(heading).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByTestId("session-row-late")).toBeInTheDocument();
});

test("opening pages to the first match, but does not follow a changed search", () => {
  stubPaging();
  const onLoadMore = vi.fn();
  const view = (loadingMore: boolean, searchDraft = "", match = false) => (
    <History
      initialGroupMode="workspace"
      hasMore
      onLoadMore={onLoadMore}
      groupHints={[{ id: "late", cwd: "/old" }]}
      searchDraft={searchDraft}
      loadingMore={loadingMore}
      rows={
        match
          ? [...sessions, { id: "old", title: "Old", cwd: "/old" }]
          : sessions
      }
    />
  );
  const { rerender } = render(view(false));
  const heading = screen.getByTestId("session-group-toggle-cwd:/old");
  fireEvent.click(heading);
  rerender(view(true));
  expect(onLoadMore).toHaveBeenCalledTimes(1);
  rerender(view(false));
  expect(onLoadMore).toHaveBeenCalledTimes(2);
  rerender(view(true));
  rerender(view(false, "changed"));
  expect(onLoadMore).toHaveBeenCalledTimes(2);
  expect(heading).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(heading);
  rerender(view(true, "changed"));
  rerender(view(false, "changed", true));
  expect(onLoadMore).toHaveBeenCalledTimes(3);
  expect(screen.getByTestId("session-row-old")).toBeInTheDocument();
});

function chats(path: string, count: number) {
  return Array.from({ length: count }, (_, i) => ({
    id: `${path}-${i}`,
    title: `Chat ${i}`,
    cwd: path,
    workspaceGroupId: id,
    updatedAt: new Date().toISOString(),
  }));
}

test("History reveals ten more chats in just the chosen group", () => {
  render(
    <History
      initialGroupMode="workspace"
      rows={[...chats("/one", 21), ...chats("/two", 11)]}
    />,
  );
  const one = within(screen.getByTestId("session-group-cwd:/one"));
  const two = within(screen.getByTestId("session-group-cwd:/two"));
  expect(one.getAllByTestId(/^session-row-/)).toHaveLength(10);
  const more = one.getByText("Load more");
  fireEvent.click(more);
  expect(one.getAllByTestId(/^session-row-/)).toHaveLength(20);
  expect(two.getAllByTestId(/^session-row-/)).toHaveLength(10);
  fireEvent.click(more);
  expect(one.getByTestId("session-row-/one-20")).toBeInTheDocument();
  expect(one.queryByText("Load more")).toBeNull();
});

test.each(["workspace", "project", "time", "tag"] as const)(
  "%s waits for hidden rows before resuming infinite scroll",
  (mode) => {
    const observe = stubPaging();
    const onLoadMore = vi.fn();
    const view = (count: number) => (
      <History
        initialGroupMode={mode}
        rows={chats("/one", count)}
        hasMore
        onLoadMore={onLoadMore}
      />
    );
    const { rerender } = render(view(10));
    expect(screen.queryByText("Load more")).toBeNull();
    observe.mockClear();
    rerender(view(11));
    expect(observe).not.toHaveBeenCalled();
    expect(screen.queryByTestId("session-row-/one-10")).toBeNull();
    expect(screen.getByText("Load next page")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Load more"));
    expect(screen.getByTestId("session-row-/one-10")).toBeInTheDocument();
    expect(onLoadMore).not.toHaveBeenCalled();
    expect(observe).toHaveBeenCalledOnce();
  },
);

test.each([
  ["project", `project:${other}`],
  ["project", "no-project"],
  ["time", "older"],
  ["tag", "tag:blue"],
  ["tag", "tag:green"],
  ["tag", "untagged"],
] as const)(
  "%s opens a later %s without rendering hints as chats",
  (mode, key) => {
    stubPaging();
    const onLoadMore = vi.fn();
    const groupHints = [
      {
        ...sessions[3]!,
        updatedAt: "2001-01-01T00:00:00Z",
        tags: ["blue", "green"],
      },
      sessions[0]!,
    ];
    const { rerender } = render(
      <History
        rows={[
          {
            ...sessions[2]!,
            updatedAt: new Date().toISOString(),
            tags: ["local"],
          },
        ]}
        groupHints={groupHints}
        initialGroupMode={mode}
        hasMore
        onLoadMore={onLoadMore}
      />,
    );
    const button = screen.getByTestId(`session-group-toggle-${key}`);
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.getAllByTestId(/^session-row-/)).toHaveLength(1);
    fireEvent.click(button);
    expect(onLoadMore).toHaveBeenCalledOnce();
    rerender(<History rows={groupHints} initialGroupMode={mode} />);
    expect(button).toHaveAttribute("aria-expanded", "true");
  },
);

test("flat history keeps all loaded rows and has no group controls", () => {
  render(<History rows={chats("/one", 30)} />);
  expect(screen.getAllByTestId(/^session-row-/)).toHaveLength(30);
  expect(screen.queryByText("Load more")).toBeNull();
});

test("an off-page project alone waits for the reader, even with a visible sentinel", () => {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      callback: IntersectionObserverCallback;
      constructor(callback: IntersectionObserverCallback) {
        this.callback = callback;
      }
      observe() {
        this.callback(
          [{ isIntersecting: true } as IntersectionObserverEntry],
          this as unknown as IntersectionObserver,
        );
      }
      disconnect() {}
    },
  );
  writeSessionPref(SESSION_PREF_COOKIES.project, `project:${other}`);
  const onLoadMore = vi.fn();
  render(
    <History
      initialGroupMode="project"
      rows={[sessions[2]!]}
      groupHints={[sessions[3]!]}
      hasMore
      onLoadMore={onLoadMore}
    />,
  );
  expect(onLoadMore).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("Billing"));
  expect(onLoadMore).toHaveBeenCalledOnce();
});

test("retry is available even when a failed first page has no cursor", () => {
  const onLoadMore = vi.fn();
  render(<History error="offline" onLoadMore={onLoadMore} />);
  fireEvent.click(screen.getByText("Retry"));
  expect(onLoadMore).toHaveBeenCalledOnce();
});

test("a stale heading stops after three pages and can be opened again", () => {
  stubPaging();
  const onLoadMore = vi.fn();
  const view = (count: number, loadingMore = false) => (
    <History
      rows={chats("/one", count)}
      initialGroupMode="workspace"
      hasMore
      groupHints={[{ id: "gone", cwd: "/old" }]}
      loadingMore={loadingMore}
      onLoadMore={onLoadMore}
    />
  );
  const { rerender } = render(view(30));
  const heading = screen.getByTestId("session-group-toggle-cwd:/old");
  fireEvent.click(heading);
  for (const n of [30, 60, 90]) {
    rerender(view(n, true));
    rerender(view(n + 30));
  }
  expect(onLoadMore).toHaveBeenCalledTimes(3);
  fireEvent.click(heading);
  expect(onLoadMore).toHaveBeenCalledTimes(4);
});

test("pins stay in one draggable list above a limited tag group", () => {
  const rows = chats("/repo", 24).map((r, i) => ({
    ...r,
    pinned: i < 12,
    tags: ["work"],
  }));
  render(<History initialGroupMode="tag" rows={rows} />);
  expect(
    within(screen.getByTestId("session-group-pinned")).getAllByTestId(
      /^session-row-/,
    ),
  ).toHaveLength(12);
  const more = screen.getByRole("button", { name: "Load more · work" });
  expect(more).not.toHaveClass("settings-btn");
  expect(more.querySelector(".coddy-chevron--down")).not.toBeNull();
});
