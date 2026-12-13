import { useState } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { SessionsSidebar } from "./SessionsSidebar";
import {
  DEFAULT_PROJECT_FILTER,
  isSessionProjectFilter,
  type SessionProjectFilter,
} from "./projectFilter";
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
  initialGroupMode = "none",
  hasMore = false,
  onLoadMore = () => {},
}: {
  rows?: typeof sessions;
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
      projectFilter={projectFilter}
      onProjectFilterChange={(filter) => {
        setFilter(filter);
        writeSessionPref(SESSION_PREF_COOKIES.project, filter);
      }}
      groupMode={groupMode}
      onGroupModeChange={setMode}
      onDelete={vi.fn()}
      onPick={vi.fn()}
      searchDraft=""
      onSearchDraftChange={vi.fn()}
      onSearchClear={vi.fn()}
      hasMore={hasMore}
      loadingMore={false}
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
