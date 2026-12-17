import {
  act,
  cleanup,
  fireEvent,
  render as renderRtl,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ConfirmProvider } from "../components/useConfirm";
import { initLocale } from "../i18n/i18n";
import { DASHBOARD_POLL_MS, parseDashboardConfig } from "./config";
import DashboardView from "./DashboardView";

function render(ui: ReactElement) {
  return renderRtl(<ConfirmProvider>{ui}</ConfirmProvider>);
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const answer = {
  object: "coddy.dashboard",
  generatedAt: "2026-12-11T05:00:00Z",
  activeCount: 2,
  idleWindowHours: 24,
  sessions: [
    {
      id: "sess_work",
      status: "working",
      title: "Fixing the parser",
      model: "grok-4.7",
      cwd: "/p/api",
      repoRoot: "/p",
      gitBranch: "fix/parser",
      updatedAt: "2026-12-11T04:59:00Z",
      turnActive: true,
      turnElapsedMs: 120_000,
      workMs: 3_720_000,
      todoDone: 1,
      todoTotal: 4,
      tasksRunning: 0,
      tasksTotal: 10,
    },
    {
      id: "sess_wait",
      status: "waiting",
      title: "Deploy?",
      unread: true,
      pinned: true,
      permissionPending: true,
    },
    {
      id: "sess_bg",
      status: "background",
      title: "Background only",
      updatedAt: "2026-12-11T04:58:00Z",
      turnActive: false,
      backgroundRunning: 2,
    },
    { id: "sess_err", status: "error", title: "Broken build" },
    { id: "sess_idle", status: "idle", title: "Done" },
  ],
};

const noop = () => {};

const fetchAnswering = (body: unknown = answer) =>
  vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    if (url.startsWith("/coddy/dashboard")) return json(body);
    return json({});
  });

const dashboardCalls = (mock: ReturnType<typeof vi.fn>) =>
  mock.mock.calls.filter(([url]) => String(url).startsWith("/coddy/dashboard"))
    .length;

const setHidden = (hidden: boolean) => {
  Object.defineProperty(document, "hidden", {
    configurable: true,
    value: hidden,
  });
};

beforeEach(() => {
  initLocale("en");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  delete (document as unknown as Record<string, unknown>).hidden;
});

describe("columns", () => {
  test("keeps the parent in Working during background work and resumption", async () => {
    vi.useFakeTimers();
    setHidden(false);
    const snapshots = [
      { status: "working", turnActive: true, backgroundRunning: 0 },
      { status: "background", turnActive: false, backgroundRunning: 1 },
      { status: "background", turnActive: false, backgroundRunning: 0 },
      { status: "working", turnActive: true, backgroundRunning: 0 },
      { status: "idle", turnActive: false, backgroundRunning: 0 },
    ];
    const fetchMock = vi.fn(async () =>
      json({
        sessions: [
          { id: "parent", title: "Parent chat", ...snapshots.shift() },
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    render(
      <DashboardView
        enabled
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
      />,
    );
    await act(async () => {});
    const working = screen.getByTestId("dashboard-column-working");
    const finished = screen.getByTestId("dashboard-column-idle");
    const assertWorking = (background: boolean) => {
      const card = within(working).getByRole("button", {
        name: "Open session Parent chat",
      });
      expect(within(card).queryByText("Background") !== null).toBe(background);
      expect(
        within(finished).queryByText("Parent chat"),
      ).not.toBeInTheDocument();
    };
    assertWorking(false);
    for (const background of [true, true, false]) {
      await act(() => vi.advanceTimersByTimeAsync(DASHBOARD_POLL_MS));
      assertWorking(background);
    }
    await act(() => vi.advanceTimersByTimeAsync(DASHBOARD_POLL_MS));
    expect(within(working).queryByText("Parent chat")).not.toBeInTheDocument();
    expect(within(finished).getByText("Parent chat")).toBeInTheDocument();
  });

  test.each([
    ["permissionPending", "Permission pending"],
    ["questionPending", "Question pending"],
  ])(
    "describes %s without repeating the waiting status on the card",
    async (flag, reason) => {
      vi.stubGlobal(
        "fetch",
        fetchAnswering({
          sessions: [
            {
              id: "wait",
              title: "Deploy?",
              status: "waiting",
              [flag]: true,
              todoDone: 1,
              todoTotal: 2,
            },
          ],
        }),
      );
      render(
        <DashboardView
          onClose={noop}
          onOpenSession={noop}
          onOpenSettings={noop}
          enabled
        />,
      );
      const card = await screen.findByTestId("dashboard-card");
      expect(card).not.toHaveTextContent(reason);
      expect(card).toHaveAttribute("title", reason);
      expect(card).toHaveAccessibleDescription(`${reason} · Todos 1/2`);
      expect(card).toHaveTextContent("1/2");
      expect(card).not.toHaveTextContent("Todos");
    },
  );

  test("draws four columns and marks background work in the Working column", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    await screen.findByText("Fixing the parser");
    expect(screen.getByTestId("dashboard-column-working")).toHaveTextContent(
      "Fixing the parser",
    );
    const working = screen.getByTestId("dashboard-column-working");
    const background = within(working).getByRole("button", {
      name: "Open session Background only",
    });
    expect(within(background).getByText("Background")).toHaveClass(
      "dashboard-badge",
    );
    expect(background).toHaveAccessibleDescription("Background");
    expect(
      [...screen.getByTestId("dashboard-columns").children].map((column) =>
        column.getAttribute("data-testid"),
      ),
    ).toEqual([
      "dashboard-column-working",
      "dashboard-column-waiting",
      "dashboard-column-error",
      "dashboard-column-idle",
    ]);
    expect(screen.getByTestId("dashboard-column-waiting")).toHaveTextContent(
      "Deploy?",
    );
    expect(screen.getByTestId("dashboard-column-error")).toHaveTextContent(
      "Broken build",
    );
    expect(screen.getByTestId("dashboard-column-idle")).toHaveTextContent(
      "Done",
    );
    expect(
      screen.getByTestId("dashboard-column-working-count"),
    ).toHaveTextContent("2");
    expect(screen.queryByTestId("dashboard-active")).not.toBeInTheDocument();
    expect(screen.queryByTestId("dashboard-new-chat")).not.toBeInTheDocument();
    expect(document.querySelector(".dashboard-subtitle")).toBeNull();
    expect(screen.getByRole("dialog", { name: "Dashboard" })).toHaveAttribute(
      "aria-modal",
      "true",
    );
    const active = within(working).getByRole("button", {
      name: "Open session Fixing the parser",
    });
    const workspace = active.querySelector(".dashboard-card-workspace");
    expect(workspace).toHaveTextContent(/^apifix\/parser$/);
    expect(workspace?.firstElementChild).toHaveAttribute("title", "/p/api");
    expect(workspace?.lastElementChild).toHaveAttribute("title", "fix/parser");
    expect(background.querySelector(".dashboard-card-branch")).toBeNull();
    expect(
      active.querySelectorAll(".dashboard-card-repo .dashboard-card-icon"),
    ).toHaveLength(1);
    expect(
      active.querySelectorAll(".dashboard-card-time .dashboard-card-icon"),
    ).toHaveLength(2);
    expect(
      active.querySelectorAll(
        ".dashboard-card-model > .dashboard-card-icon:first-child",
      ),
    ).toHaveLength(1);
    const progress = active.querySelector(
      ".dashboard-card-times > :last-child",
    );
    expect(progress).toHaveTextContent(/^1\/4$/);
    expect(progress).toHaveAttribute("title", "Todos 1/4");
    expect(progress?.querySelector("svg")).toBeInTheDocument();
    expect(progress?.previousElementSibling).toBe(
      within(active).getByTestId("dashboard-card-changed"),
    );
    expect(screen.getByTestId("dashboard-card-tasks")).toHaveTextContent(
      "0 / 10",
    );
    expect(screen.getByTestId("dashboard-card-tasks")).toHaveAttribute(
      "title",
      "Background tasks: 0 running, 10 in total",
    );
    expect(screen.getByTestId("dashboard-card-work")).toHaveAttribute(
      "title",
      expect.stringMatching(/^Time worked:/),
    );
    const changed = within(active).getByTestId("dashboard-card-changed");
    expect(changed).toHaveAttribute(
      "title",
      expect.stringMatching(/^Last change:/),
    );
    expect(screen.getByTestId("dashboard-card-work").textContent).not.toMatch(
      /ago/,
    );
    expect(changed.textContent).toMatch(/ago|yesterday/);
    expect(document.title).toBe("2/1/1/1");
    const idleHeader = screen
      .getByTestId("dashboard-column-idle")
      .querySelector("h3");
    expect(idleHeader?.querySelector(".dashboard-column-note")).toHaveAttribute(
      "title",
      "Last 24 h",
    );
  });

  test("sorts the merged Working column pinned first, then newest", async () => {
    vi.stubGlobal(
      "fetch",
      fetchAnswering({
        ...answer,
        sessions: [
          {
            id: "wp",
            status: "working",
            title: "Pinned turn",
            pinned: true,
            updatedAt: "2026-12-11T02:00:00Z",
          },
          {
            id: "w",
            status: "working",
            title: "Turn",
            updatedAt: "2026-12-11T03:00:00Z",
          },
          {
            id: "bp",
            status: "background",
            title: "Pinned background",
            pinned: true,
            updatedAt: "2026-12-11T01:00:00Z",
          },
          {
            id: "b",
            status: "background",
            title: "Background task",
            updatedAt: "2026-12-11T04:00:00Z",
          },
        ],
      }),
    );
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    const working = await screen.findByTestId("dashboard-column-working");
    expect(
      within(working)
        .getAllByTestId("dashboard-card")
        .map((card) => card.getAttribute("aria-label")),
    ).toEqual([
      "Open session Pinned turn",
      "Open session Pinned background",
      "Open session Background task",
      "Open session Turn",
    ]);
  });

  test("a card opens its session", async () => {
    const onOpen = vi.fn();
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={onOpen}
        onOpenSettings={noop}
        enabled
      />,
    );
    const card = await screen.findByRole("button", {
      name: "Open session Fixing the parser",
    });
    expect(within(card).getByText("Fixing the parser")).toHaveAttribute(
      "title",
      "Fixing the parser",
    );
    fireEvent.click(card);
    expect(onOpen).toHaveBeenCalledWith("sess_work");
  });

  test("an unread session says so in its name and draws no dot", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    await screen.findByText("Deploy?");
    expect(screen.queryByTestId("dashboard-unread")).not.toBeInTheDocument();
    expect(document.querySelector(".dashboard-card-unread")).toBeNull();
    // The left bar is colour; the card's own name says unread.
    expect(
      screen.getByRole("button", { name: "Open session Deploy?, unread" }),
    ).toBeInTheDocument();
  });

  test("a pinned card keeps its pin on the title's line, with no empty row above", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    const card = await screen.findByRole("button", {
      name: "Open session Deploy?, unread",
    });
    const pin = within(card).getByRole("img", { name: "Pinned" });
    const row = pin.parentElement;
    // The pin shares the title's row and comes first: a card with no pin has
    // no row of its own, so nothing is left empty above the title.
    expect(row).toHaveClass("dashboard-card-title-row");
    expect(row?.firstElementChild).toBe(pin);
    expect(row).toContainElement(within(card).getByText("Deploy?"));
    expect(card.querySelector(".dashboard-card-head")).toBeNull();
    const plain = screen.getByRole("button", { name: "Open session Done" });
    expect(within(plain).queryByRole("img", { name: "Pinned" })).toBeNull();
  });

  test("a card does not repeat the status its column already names", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    await screen.findByText("Broken build");
    const column = screen.getByTestId("dashboard-column-error");
    // The heading tells the status once; the card under it says nothing of it.
    expect(column.querySelector(".dashboard-column-head")).toHaveTextContent(
      "Failed",
    );
    const cards = within(column).getAllByTestId("dashboard-card");
    expect(cards).toHaveLength(1);
    expect(cards[0]).not.toHaveTextContent("Failed");
  });

  test("a failed read offers a retry", async () => {
    const fetchMock = vi.fn(async () => new Response("no", { status: 500 }));
    vi.stubGlobal("fetch", fetchMock);
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    expect(
      await screen.findByText("The dashboard could not be loaded"),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("dashboard-retry"));
    await act(async () => {});
    expect(dashboardCalls(fetchMock)).toBe(2);
  });
});

describe("polling", () => {
  test.each([
    [undefined, 10_000],
    [0, 10_000],
    [4, 10_000],
    [5, 5_000],
    [5.5, 10_000],
    ["10", 10_000],
    [3600, 3_600_000],
    [3601, 10_000],
  ])(
    "uses the effective interval for %s seconds from config",
    (seconds, ms) => {
      expect(
        parseDashboardConfig({
          dashboard: {
            refresh_interval_seconds: seconds,
            idle_window_hours: 0,
          },
        }),
      ).toEqual({
        enabled: true,
        showProviderLimits: true,
        idleWindowHours: 24,
        refreshIntervalMs: ms,
      });
    },
  );

  test("changing the refresh interval reschedules polling without another initial read", async () => {
    vi.useFakeTimers();
    setHidden(false);
    const fetchMock = fetchAnswering();
    vi.stubGlobal("fetch", fetchMock);
    const board = (refreshIntervalMs: number) => (
      <ConfirmProvider>
        <DashboardView
          enabled
          refreshIntervalMs={refreshIntervalMs}
          onClose={noop}
          onOpenSession={noop}
          onOpenSettings={noop}
        />
      </ConfirmProvider>
    );
    const view = renderRtl(board(5_000));
    await act(() => vi.advanceTimersByTimeAsync(5_000));
    expect(dashboardCalls(fetchMock)).toBe(2);
    view.rerender(board(30_000));
    await act(() => vi.advanceTimersByTimeAsync(29_999));
    expect(dashboardCalls(fetchMock)).toBe(2);
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(dashboardCalls(fetchMock)).toBe(3);
  });

  test("hiding provider limits removes the strip and cancels its request", async () => {
    const providerSignals: AbortSignal[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).startsWith("/coddy/providers/usage")) {
          providerSignals.push(init!.signal!);
          return new Promise<Response>(() => {});
        }
        return Promise.resolve(json(answer));
      }),
    );
    const board = (showProviderLimits: boolean) => (
      <ConfirmProvider>
        <DashboardView
          enabled
          showProviderLimits={showProviderLimits}
          onClose={noop}
          onOpenSession={noop}
          onOpenSettings={noop}
        />
      </ConfirmProvider>
    );
    const view = renderRtl(board(false));
    const toolbar = '[data-extension-anchor="dashboard.toolbar"]';
    expect(view.container.querySelector(toolbar)).toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "Provider limits" }),
    ).not.toBeInTheDocument();
    expect(providerSignals).toHaveLength(0);
    view.rerender(board(true));
    fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
    expect(providerSignals).toHaveLength(1);
    view.rerender(board(false));
    expect(providerSignals[0]?.aborted).toBe(true);
    expect(
      screen.queryByRole("region", { name: "Provider limits" }),
    ).not.toBeInTheDocument();
    await screen.findByText("Fixing the parser");
    expect(providerSignals).toHaveLength(1);
  });

  test("reads every ten seconds, and nothing while the tab is hidden", async () => {
    vi.useFakeTimers();
    const fetchMock = fetchAnswering();
    vi.stubGlobal("fetch", fetchMock);
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    await act(async () => {});
    const loaded = dashboardCalls(fetchMock);
    expect(loaded).toBe(1);

    setHidden(true);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DASHBOARD_POLL_MS * 3);
    });
    expect(dashboardCalls(fetchMock)).toBe(loaded);

    setHidden(false);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DASHBOARD_POLL_MS);
    });
    expect(dashboardCalls(fetchMock)).toBe(loaded + 1);
  });
});

describe("switched off", () => {
  test("shows how to enable it and reads nothing", () => {
    const fetchMock = fetchAnswering();
    vi.stubGlobal("fetch", fetchMock);
    const onSettings = vi.fn();
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={onSettings}
        enabled={false}
      />,
    );
    expect(screen.getByTestId("dashboard-disabled")).toBeInTheDocument();
    expect(
      document.querySelector('[data-extension-anchor="dashboard.toolbar"]'),
    ).toBeNull();
    expect(screen.queryByTestId("dashboard-columns")).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("dashboard-open-settings"));
    expect(onSettings).toHaveBeenCalledTimes(1);
  });
});

function typeRename(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

describe("the card menu", () => {
  async function openMenu() {
    vi.stubGlobal("fetch", fetchAnswering());
    const onRename = vi.fn();
    const onDelete = vi.fn();
    const onArchive = vi.fn();
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onRenameSession={onRename}
        onDeleteSession={onDelete}
        onArchiveSession={onArchive}
      />,
    );
    const card = await screen.findByRole("button", {
      name: "Open session Fixing the parser",
    });
    fireEvent.contextMenu(card, { clientX: 40, clientY: 50 });
    return { onRename, onDelete, onArchive };
  }

  test("a right click offers rename, archive and delete", async () => {
    await openMenu();
    expect(
      screen.getByTestId("dashboard-menu-rename-sess_work"),
    ).toHaveTextContent("Rename");
    expect(
      screen.getByTestId("dashboard-menu-archive-sess_work"),
    ).toHaveTextContent("Archive");
    expect(
      screen.getByTestId("dashboard-menu-delete-sess_work"),
    ).toHaveTextContent("Delete");
    expect(screen.queryByTestId("dashboard-menu-stop-sess_work")).toBeNull();
  });

  test("the menu pins a card or unpins it, and the board reads again", async () => {
    const fetchMock = fetchAnswering();
    vi.stubGlobal("fetch", fetchMock);
    const onPin = vi.fn(async () => {});
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onPinSession={onPin}
      />,
    );
    const pinned = await screen.findByRole("button", {
      name: "Open session Deploy?, unread",
    });
    const before = dashboardCalls(fetchMock);
    fireEvent.contextMenu(pinned, { clientX: 40, clientY: 50 });
    const unpin = screen.getByTestId("dashboard-menu-pin-sess_wait");
    expect(unpin).toHaveTextContent("Unpin");
    fireEvent.click(unpin);
    expect(onPin).toHaveBeenCalledWith("sess_wait", false);
    // The order of a column is the server's answer, so the board reads it
    // again instead of moving the card itself.
    await waitFor(() => expect(dashboardCalls(fetchMock)).toBe(before + 1));

    const plain = screen.getByRole("button", {
      name: "Open session Fixing the parser",
    });
    fireEvent.contextMenu(plain, { clientX: 40, clientY: 50 });
    const pin = screen.getByTestId("dashboard-menu-pin-sess_work");
    expect(pin).toHaveTextContent("Pin to the top");
    fireEvent.click(pin);
    expect(onPin).toHaveBeenLastCalledWith("sess_work", true);
  });

  test("a running card offers Stop, and that ends its turn", async () => {
    const fetchMock = fetchAnswering();
    vi.stubGlobal("fetch", fetchMock);
    const onStop = vi.fn(async () => {});
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onStopSession={onStop}
      />,
    );
    fireEvent.contextMenu(
      await screen.findByRole("button", {
        name: "Open session Fixing the parser",
      }),
      { clientX: 40, clientY: 50 },
    );
    const stop = screen.getByTestId("dashboard-menu-stop-sess_work");
    expect(stop).toHaveTextContent("Stop");
    expect(
      screen.getAllByRole("menuitem").map((item) => item.textContent),
    ).toEqual(["Stop", "Rename", "Archive", "Delete"]);
    fireEvent.click(stop);
    expect(onStop).toHaveBeenCalledWith("sess_work");
    await waitFor(() => expect(dashboardCalls(fetchMock)).toBeGreaterThan(1));

    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Done" }),
    );
    expect(screen.queryByTestId("dashboard-menu-stop-sess_idle")).toBeNull();
    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Background only" }),
    );
    expect(screen.queryByTestId("dashboard-menu-stop-sess_bg")).toBeNull();
    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Deploy?, unread" }),
    );
    expect(screen.queryByTestId("dashboard-menu-stop-sess_wait")).toBeNull();
  });

  test("a waiting card whose own turn is active offers Stop", async () => {
    const fetchMock = fetchAnswering({
      ...answer,
      sessions: [
        {
          id: "sess_wait_active",
          status: "waiting",
          title: "Waiting on permission",
          permissionPending: true,
          turnActive: true,
        },
      ],
    });
    vi.stubGlobal("fetch", fetchMock);
    const onStop = vi.fn(async () => {});
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onStopSession={onStop}
      />,
    );
    fireEvent.contextMenu(
      await screen.findByRole("button", {
        name: "Open session Waiting on permission",
      }),
      { clientX: 40, clientY: 50 },
    );
    const stop = screen.getByTestId("dashboard-menu-stop-sess_wait_active");
    expect(stop).toHaveTextContent("Stop");
    fireEvent.click(stop);
    expect(onStop).toHaveBeenCalledWith("sess_wait_active");
  });

  test("Escape discards a rename without writing it", async () => {
    const { onRename } = await openMenu();
    fireEvent.click(screen.getByTestId("dashboard-menu-rename-sess_work"));
    const field = screen.getByTestId("dashboard-card-rename-sess_work");
    expect(field.tagName).toBe("INPUT");
    expect(field).toHaveClass("dashboard-card-title");
    expect(field).toHaveAttribute("type", "text");
    expect(field).toHaveValue("Fixing the parser");
    expect(field.closest("button")).toBeNull();
    const title = document.querySelector(".dashboard-card-title");
    expect(title).toHaveTextContent("Fixing the parser");
    expect(title).toHaveClass("is-editing");

    typeRename(field, "Parser fixes");
    expect(fireEvent.keyDown(field, { key: "Escape" })).toBe(false);
    expect(onRename).not.toHaveBeenCalled();
    expect(screen.queryByTestId("dashboard-card-rename-sess_work")).toBeNull();
  });

  test("Enter writes the title only when it changed", async () => {
    const { onRename } = await openMenu();
    fireEvent.click(screen.getByTestId("dashboard-menu-rename-sess_work"));
    const field = screen.getByTestId("dashboard-card-rename-sess_work");
    fireEvent.keyDown(field, { key: "Enter" });
    expect(onRename).not.toHaveBeenCalled();

    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Fixing the parser" }),
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-rename-sess_work"));
    const again = screen.getByTestId("dashboard-card-rename-sess_work");
    typeRename(again, "   ");
    fireEvent.keyDown(again, { key: "Enter" });
    expect(onRename).not.toHaveBeenCalled();

    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Fixing the parser" }),
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-rename-sess_work"));
    const third = screen.getByTestId("dashboard-card-rename-sess_work");
    typeRename(third, "Parser fixes");
    fireEvent.keyDown(third, { key: "Enter" });
    expect(onRename).toHaveBeenCalledWith("sess_work", "Parser fixes");
    expect(screen.getByText("Parser fixes")).toBeInTheDocument();
  });

  test("leaving the field cancels the rename", async () => {
    const { onRename } = await openMenu();
    fireEvent.click(screen.getByTestId("dashboard-menu-rename-sess_work"));
    const field = screen.getByTestId("dashboard-card-rename-sess_work");
    typeRename(field, "Parser fixes");
    fireEvent.blur(field);
    expect(onRename).not.toHaveBeenCalled();
    expect(screen.queryByTestId("dashboard-card-rename-sess_work")).toBeNull();
    expect(screen.getByText("Fixing the parser")).toBeInTheDocument();
  });

  test("delete and archive each ask, and a cancel leaves the card", async () => {
    const { onDelete, onArchive } = await openMenu();
    fireEvent.click(screen.getByTestId("dashboard-menu-delete-sess_work"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(onDelete).not.toHaveBeenCalled();
    expect(screen.getByText("Fixing the parser")).toBeInTheDocument();

    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Fixing the parser" }),
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-delete-sess_work"));
    const again = await screen.findByTestId("app-confirm-dialog");
    await act(async () => {
      fireEvent.click(within(again).getByRole("button", { name: "Delete" }));
    });
    expect(onDelete).toHaveBeenCalledWith("sess_work");
    expect(screen.queryByText("Fixing the parser")).toBeNull();

    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Open session Deploy?, unread" }),
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-archive-sess_wait"));
    const archive = await screen.findByTestId("app-confirm-dialog");
    expect(archive).toHaveTextContent("Archive chat?");
    await act(async () => {
      fireEvent.click(within(archive).getByRole("button", { name: "Archive" }));
    });
    expect(onArchive).toHaveBeenCalledWith("sess_wait");
    expect(screen.queryByText("Deploy?")).toBeNull();
  });

  test("a failed delete keeps the card and reports the error", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    const onDelete = vi.fn(async () => {
      throw new Error("500");
    });
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onDeleteSession={onDelete}
      />,
    );
    fireEvent.contextMenu(
      await screen.findByRole("button", {
        name: "Open session Fixing the parser",
      }),
      { clientX: 40, clientY: 50 },
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-delete-sess_work"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    await act(async () => {
      fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    });
    expect(
      await screen.findByTestId("dashboard-delete-error"),
    ).toHaveTextContent("Could not delete the chat: 500");
    expect(screen.getByText("Fixing the parser")).toBeInTheDocument();
  });

  // App's archive does not throw when the PATCH is refused: it puts the History
  // row back itself and says so on it. Taking the card away regardless would
  // hide the failure and show a board the server does not have.
  test("an archive the server refuses keeps the card on the board", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    const onArchive = vi.fn(async () => false);
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        onArchiveSession={onArchive}
      />,
    );
    fireEvent.contextMenu(
      await screen.findByRole("button", {
        name: "Open session Fixing the parser",
      }),
      { clientX: 40, clientY: 50 },
    );
    fireEvent.click(screen.getByTestId("dashboard-menu-archive-sess_work"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    await act(async () => {
      fireEvent.click(within(dialog).getByRole("button", { name: "Archive" }));
    });
    expect(onArchive).toHaveBeenCalledWith("sess_work");
    expect(screen.getByText("Fixing the parser")).toBeInTheDocument();
    // The refusal is said on the board: App restores the History row itself and
    // does not throw, so nothing else would tell the operator what happened.
    expect(screen.getByTestId("dashboard-archive-error")).toHaveTextContent(
      "The chat stayed on the board",
    );
  });
});

describe("selection", () => {
  const renderBoard = async (
    props: Partial<React.ComponentProps<typeof DashboardView>> = {},
  ) => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
        {...props}
      />,
    );
    await screen.findByText("Fixing the parser");
  };
  // The board's order, column after column: working (including background),
  // waiting, error, idle.
  const cards = () => screen.getAllByTestId("dashboard-card");
  const picked = () =>
    cards().map((hit) =>
      hit.closest(".dashboard-card")!.classList.contains("is-selected"),
    );
  const selection = () => screen.queryByTestId("dashboard-selection");
  const pick = (
    index: number,
    keys: { ctrlKey?: boolean; shiftKey?: boolean } = { ctrlKey: true },
  ) => fireEvent.click(cards()[index]!, keys);

  test("ctrl-click picks a card instead of opening it", async () => {
    const onOpen = vi.fn();
    await renderBoard({ onOpenSession: onOpen });
    pick(0);
    expect(onOpen).not.toHaveBeenCalled();
    expect(picked()).toEqual([true, false, false, false, false]);
    expect(selection()).toHaveTextContent("1 chat selected");
    // Again takes it out.
    pick(0);
    expect(picked()).toEqual([false, false, false, false, false]);
    expect(selection()).toBeNull();
  });

  test("a plain click still opens the chat", async () => {
    const onOpen = vi.fn();
    await renderBoard({ onOpenSession: onOpen });
    pick(0, {});
    expect(onOpen).toHaveBeenCalledWith("sess_work");
    expect(selection()).toBeNull();
  });

  test("shift-click extends the range from the last picked card", async () => {
    await renderBoard();
    pick(0);
    pick(3, { shiftKey: true });
    expect(picked()).toEqual([true, true, true, true, false]);
    expect(selection()).toHaveTextContent("4 chats selected");
  });

  test("shift-click with nothing picked selects that card alone", async () => {
    await renderBoard();
    pick(2, { shiftKey: true });
    expect(picked()).toEqual([false, false, true, false, false]);
    expect(selection()).toHaveTextContent("1 chat selected");
  });

  test("deselecting the last picked card clears the range anchor", async () => {
    await renderBoard();
    pick(0);
    pick(0);
    expect(selection()).toBeNull();
    pick(3, { shiftKey: true });
    expect(picked()).toEqual([false, false, false, true, false]);
    expect(selection()).toHaveTextContent("1 chat selected");
  });

  test("archive acts on every selected card after asking once", async () => {
    const onArchive = vi.fn();
    await renderBoard({ onArchiveSession: onArchive });
    pick(0);
    pick(2);
    fireEvent.click(screen.getByTestId("dashboard-selection-archive"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    expect(dialog).toHaveTextContent("Archive the selected chats?");
    await act(async () => {
      fireEvent.click(within(dialog).getByRole("button", { name: "Archive" }));
    });
    expect(onArchive.mock.calls.map(([id]) => id).sort()).toEqual([
      "sess_wait",
      "sess_work",
    ]);
    expect(screen.queryByText("Fixing the parser")).toBeNull();
    expect(screen.queryByText("Deploy?")).toBeNull();
    expect(selection()).toBeNull();
  });

  // App's archive answers false for a card the server refused to put away; the
  // rest of the selection still moves, and the refused one stays on the board.
  test("a refused card out of a selection stays while the rest moves", async () => {
    const onArchive = vi.fn(async (id: string) => id !== "sess_work");
    await renderBoard({ onArchiveSession: onArchive });
    pick(0);
    pick(2);
    fireEvent.click(screen.getByTestId("dashboard-selection-archive"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    await act(async () => {
      fireEvent.click(within(dialog).getByRole("button", { name: "Archive" }));
    });
    // The refused conversation keeps its card; the one the server took leaves.
    expect(onArchive.mock.calls.map(([id]) => id).sort()).toEqual([
      "sess_wait",
      "sess_work",
    ]);
    expect(screen.getByText("Fixing the parser")).toBeInTheDocument();
    expect(screen.queryByText("Deploy?")).toBeNull();
    // The refused card stays selected, so the operator sees what did not move.
    expect(screen.getByTestId("dashboard-selection")).toHaveTextContent(
      "1 chat selected",
    );
    expect(screen.getByTestId("dashboard-archive-error")).toHaveTextContent(
      "The chat stayed on the board",
    );
  });

  test("delete asks with the count, and a cancel keeps the selection", async () => {
    const onDelete = vi.fn();
    await renderBoard({ onDeleteSession: onDelete });
    pick(0);
    pick(3);
    fireEvent.click(screen.getByTestId("dashboard-selection-delete"));
    const dialog = await screen.findByTestId("app-confirm-dialog");
    expect(dialog).toHaveTextContent("2 chats and their messages");
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(onDelete).not.toHaveBeenCalled();
    expect(selection()).toHaveTextContent("2 chats selected");
  });

  test("clearing the selection takes the focus off the card and the bar", async () => {
    await renderBoard();
    pick(0);
    screen.getByTestId("dashboard-selection-cancel").focus();
    fireEvent.click(screen.getByTestId("dashboard-selection-cancel"));
    expect(document.activeElement).toBe(screen.getByTestId("dashboard-view"));
  });

  test("cancel clears the selection", async () => {
    await renderBoard();
    pick(0);
    fireEvent.click(screen.getByTestId("dashboard-selection-cancel"));
    expect(selection()).toBeNull();
    expect(picked()).toEqual([false, false, false, false, false]);
  });
});

test("progress without timestamps shows only while something in the checklist is open", async () => {
  vi.stubGlobal(
    "fetch",
    fetchAnswering({
      ...answer,
      sessions: [
        {
          id: "sess_open",
          status: "working",
          title: "Half a plan",
          todoDone: 1,
          todoTotal: 4,
        },
        {
          id: "sess_done",
          status: "idle",
          title: "Finished plan",
          todoDone: 8,
          todoTotal: 8,
        },
      ],
    }),
  );
  render(
    <DashboardView
      onClose={noop}
      onOpenSession={noop}
      onOpenSettings={noop}
      enabled
    />,
  );
  await screen.findByText("Half a plan");
  expect(screen.getByText("1/4")).toHaveAttribute("title", "Todos 1/4");
  expect(screen.queryByText("8/8")).toBeNull();
});

describe("the guide", () => {
  test("the question mark links to the dashboard page of the documentation", async () => {
    vi.stubGlobal("fetch", fetchAnswering());
    render(
      <DashboardView
        onClose={noop}
        onOpenSession={noop}
        onOpenSettings={noop}
        enabled
      />,
    );
    await screen.findByText("Fixing the parser");
    expect(screen.getByTestId("dashboard-help")).toHaveAttribute(
      "href",
      "#/docs/surfaces/dashboard",
    );
  });
});
