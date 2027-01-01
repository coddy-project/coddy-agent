import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import React from "react";
import { WorkspaceChips } from "./WorkspaceChips";
import {
  CapabilitiesContext,
  CapabilitiesRetryContext,
  capabilitiesOfInfo,
} from "../capabilities";
import type {
  WorkspaceBranchFetch,
  WorkspaceContext,
} from "./workspaceContext";
import { pushWorkspaceRecent } from "./workspaceRecents";
import { setLocale } from "../i18n/i18n";

const plainCtx: WorkspaceContext = {
  path: "/repos/plain",
  name: "plain",
  is_git_repo: false,
  is_worktree: false,
};

const gitCtx: WorkspaceContext = {
  path: "/repos/coddy-agent",
  name: "coddy-agent",
  is_git_repo: true,
  is_worktree: false,
  repo_root: "/repos/coddy-agent",
  branch: "main",
  branches: ["main", "feature/login"],
  worktrees: [{ path: "/repos/coddy-agent", branch: "main", main: true }],
};

function renderChips(
  overrides: Partial<React.ComponentProps<typeof WorkspaceChips>> = {},
) {
  const props: React.ComponentProps<typeof WorkspaceChips> = {
    context: gitCtx,
    worktreePref: false,
    onPickFolder: vi.fn(),
    onPickBranch: vi.fn(),
    onWorktreeToggle: vi.fn(),
    ...overrides,
  };
  const utils = render(<WorkspaceChips {...props} />);
  return { ...utils, props };
}

beforeEach(() => {
  setLocale("en");
  localStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLocale("en");
});

describe("WorkspaceChips", () => {
  it("disables denied git and worktree actions without changing the saved preference", () => {
    const toggle = vi.fn();
    render(
      <CapabilitiesContext.Provider
        value={{ git: "policy", worktree: "missing" }}
      >
        <WorkspaceChips
          context={gitCtx}
          worktreePref
          onPickFolder={vi.fn()}
          onPickBranch={vi.fn()}
          onWorktreeToggle={toggle}
        />
      </CapabilitiesContext.Provider>,
    );
    expect(screen.getByTestId("composer-branch-chip")).toBeDisabled();
    expect(screen.getByTestId("composer-worktree-checkbox")).not.toBeDisabled();
    expect(screen.getByTestId("composer-worktree-checkbox")).toBeChecked();
    expect(toggle).not.toHaveBeenCalled();
  });
  it("offers history and worktrees through built-in Git without a CLI", () => {
    const pick = vi.fn();
    render(
      <CapabilitiesContext.Provider
        value={capabilitiesOfInfo({
          capabilities: {
            git: "available",
            gitCli: "missing",
            gitHistory: "available",
            worktree: "available",
          },
        })}
      >
        <WorkspaceChips
          context={gitCtx}
          worktreePref
          onPickFolder={vi.fn()}
          onPickBranch={pick}
          onWorktreeToggle={vi.fn()}
        />
      </CapabilitiesContext.Provider>,
    );
    expect(screen.getByTestId("composer-worktree-checkbox")).toBeEnabled();
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen.getByRole("button", { name: "Commit history" }),
    ).toBeEnabled();
    expect(screen.queryByText(/needs Git for commit history/)).toBeNull();
    fireEvent.click(screen.getByTestId("workspace-branch-row-feature/login"));
    expect(pick).toHaveBeenCalledWith("feature/login", true);
  });
  it("keeps basic Git on older nodes that need the CLI for history and worktrees", () => {
    render(
      <CapabilitiesContext.Provider
        value={{ git: "available", gitCli: "missing", worktree: "missing" }}
      >
        <WorkspaceChips
          context={gitCtx}
          worktreePref={false}
          onPickFolder={vi.fn()}
          onPickBranch={vi.fn()}
          onWorktreeToggle={vi.fn()}
        />
      </CapabilitiesContext.Provider>,
    );
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen.getByRole("button", { name: "Commit history" }),
    ).toBeDisabled();
    expect(
      screen.getByText(
        "This server needs Git for commit history and worktrees.",
      ),
    ).toBeVisible();
    expect(
      screen.getByTestId("workspace-branch-row-feature/login"),
    ).not.toBeDisabled();
    const checkbox = screen.getByTestId("composer-worktree-checkbox");
    expect(checkbox).toBeDisabled();
    expect(checkbox).toHaveAccessibleDescription(
      "This server could not find the required executable.",
    );
  });
  it("keeps the worktree preference editable but refuses a denied worktree branch pick", () => {
    const pick = vi.fn();
    const toggle = vi.fn();
    render(
      <CapabilitiesContext.Provider
        value={{ status: "ready", git: "available", worktree: "missing" }}
      >
        <WorkspaceChips
          context={gitCtx}
          worktreePref
          onPickFolder={vi.fn()}
          onPickBranch={pick}
          onWorktreeToggle={toggle}
        />
      </CapabilitiesContext.Provider>,
    );
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    const branch = screen.getByTestId("workspace-branch-row-feature/login");
    expect(branch).toBeDisabled();
    expect(branch).toHaveAttribute(
      "title",
      "This server could not find the required executable.",
    );
    expect(pick).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("composer-worktree-checkbox"));
    expect(toggle).toHaveBeenCalledOnce();
  });
  it.each(["loading", "failed"] as const)(
    "does not expose stale Git actions while the info read is %s",
    (status) => {
      render(
        <CapabilitiesContext.Provider value={{ status }}>
          <WorkspaceChips
            context={gitCtx}
            worktreePref={false}
            onPickFolder={vi.fn()}
            onPickBranch={vi.fn()}
            onWorktreeToggle={vi.fn()}
          />
        </CapabilitiesContext.Provider>,
      );
      expect(screen.getByTestId("composer-branch-chip")).toBeDisabled();
      expect(screen.getByTestId("composer-worktree-checkbox")).toBeDisabled();
    },
  );
  it("retries a failed target capability read without changing the preference", () => {
    const retry = vi.fn();
    const toggle = vi.fn();
    render(
      <CapabilitiesRetryContext.Provider value={retry}>
        <CapabilitiesContext.Provider value={{ status: "failed" }}>
          <WorkspaceChips
            context={gitCtx}
            worktreePref
            onPickFolder={vi.fn()}
            onPickBranch={vi.fn()}
            onWorktreeToggle={toggle}
          />
        </CapabilitiesContext.Provider>
      </CapabilitiesRetryContext.Provider>,
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Retry capability check" }),
    );
    expect(retry).toHaveBeenCalledOnce();
    expect(toggle).not.toHaveBeenCalled();
  });
  it("offers branch creation and Commit history below the branch list", async () => {
    const create = vi.fn().mockResolvedValue(undefined);
    renderChips({ onCreateBranch: create });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen.getByRole("button", { name: "Commit history" }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Create branch/ }));
    expect(screen.queryByRole("dialog", { name: "Choose branch" })).toBeNull();
    const input = screen.getByRole("textbox", { name: "Branch name" });
    fireEvent.change(input, { target: { value: "feature/new" } });
    fireEvent.submit(input.closest("form")!);
    await waitFor(() => expect(create).toHaveBeenCalledWith("feature/new"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
  it("shows the parent project and the worktree branch", () => {
    renderChips({
      context: {
        ...gitCtx,
        path: "/repos/coddy-agent/.coddy/worktrees/feature-login",
        name: "feature-login",
        branch: "feature/login",
        is_worktree: true,
      },
    });
    expect(screen.getByTestId("composer-workspace-chip").textContent).toContain(
      "coddy-agent",
    );
    expect(screen.getByTestId("composer-branch-chip").textContent).toContain(
      "feature/login",
    );
  });
  it("names the branch picker purpose and current branch", () => {
    renderChips();
    expect(
      screen.getByRole("button", { name: "Choose branch: main" }),
    ).toBeInTheDocument();
  });

  it("renders nothing without a context", () => {
    const { container } = renderChips({ context: null });
    expect(container.querySelector(".workspace-bar-picks")).toBeNull();
  });

  it("closes open workspace dialogs when context disappears", async () => {
    const fetchMock = vi.fn().mockImplementation((url: string) =>
      Promise.resolve({
        ok: true,
        json: async () =>
          url.includes("/graph?")
            ? { commits: [], has_more: false }
            : { path: "/repos", parent: "/repos", folders: [] },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const { rerender, props } = renderChips();
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen.getByRole("dialog", { name: "Choose branch" }),
    ).toBeInTheDocument();

    rerender(<WorkspaceChips {...props} context={null} />);
    expect(screen.queryByRole("dialog", { name: "Choose branch" })).toBeNull();
    const escape = new KeyboardEvent("keydown", {
      key: "Escape",
      bubbles: true,
      cancelable: true,
    });
    document.dispatchEvent(escape);
    expect(escape.defaultPrevented).toBe(false);

    rerender(<WorkspaceChips {...props} />);
    expect(screen.queryByRole("dialog", { name: "Choose branch" })).toBeNull();

    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() =>
      expect(screen.getByTestId("workspace-folder-modal")).toBeInTheDocument(),
    );
    rerender(<WorkspaceChips {...props} context={null} />);
    expect(screen.queryByTestId("workspace-folder-modal")).toBeNull();
    rerender(<WorkspaceChips {...props} />);
    expect(screen.queryByTestId("workspace-folder-modal")).toBeNull();

    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.click(screen.getByRole("button", { name: "Commit history" }));
    expect(
      screen.getByRole("dialog", { name: "Commit history" }),
    ).toBeInTheDocument();
    rerender(<WorkspaceChips {...props} context={null} />);
    expect(screen.queryByRole("dialog", { name: "Commit history" })).toBeNull();
    rerender(<WorkspaceChips {...props} />);
    expect(screen.queryByRole("dialog", { name: "Commit history" })).toBeNull();
  });

  it("shows only the folder chip for a non-git workspace", () => {
    renderChips({ context: plainCtx });
    expect(screen.getByTestId("composer-workspace-chip").textContent).toContain(
      "plain",
    );
    expect(screen.queryByTestId("composer-branch-chip")).toBeNull();
    expect(screen.queryByTestId("composer-worktree-chip")).toBeNull();
  });

  it("renders the worktree control as a real checkbox", () => {
    renderChips();
    const box = screen.getByTestId(
      "composer-worktree-checkbox",
    ) as HTMLInputElement;
    expect(box.type).toBe("checkbox");
    expect(box.checked).toBe(false);
  });

  it("checks and disables the worktree checkbox when the session lives in a worktree", () => {
    renderChips({ context: { ...gitCtx, is_worktree: true } });
    const box = screen.getByTestId(
      "composer-worktree-checkbox",
    ) as HTMLInputElement;
    expect(box.checked).toBe(true);
    expect(box.disabled).toBe(true);
  });

  it("toggles the worktree preference through the checkbox", () => {
    const { props } = renderChips();
    fireEvent.click(screen.getByTestId("composer-worktree-checkbox"));
    expect(props.onWorktreeToggle).toHaveBeenCalledTimes(1);
  });

  it("opens the branch menu and picks a branch with the worktree preference", () => {
    const { props } = renderChips({ worktreePref: true });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    const menu = screen.getByTestId("workspace-branch-menu");
    const rows = menu.querySelectorAll(
      "[data-testid^='workspace-branch-row-']",
    );
    expect(rows.length).toBe(2);
    fireEvent.click(screen.getByTestId("workspace-branch-row-feature/login"));
    expect(props.onPickBranch).toHaveBeenCalledWith("feature/login", true);
  });

  it("moves from the branch filter through options without choosing until Enter", () => {
    const { props } = renderChips();
    const chip = screen.getByTestId("composer-branch-chip");
    fireEvent.click(chip);
    const filter = screen.getByTestId("workspace-branch-filter");
    expect(filter).toHaveFocus();
    fireEvent.keyDown(filter, { key: "ArrowDown" });
    const first = screen.getByRole("option", { name: "main", selected: true });
    expect(first).toHaveFocus();
    fireEvent.keyDown(first, { key: "End" });
    const next = screen.getByRole("option", {
      name: "feature/login",
      selected: false,
    });
    expect(next).toHaveFocus();
    expect(props.onPickBranch).not.toHaveBeenCalled();
    fireEvent.keyDown(next, { key: "Enter" });
    expect(props.onPickBranch).toHaveBeenCalledWith("feature/login", false);
    expect(chip).toHaveFocus();
  });

  it("opens the branch picker at its last option on ArrowUp", () => {
    const { props } = renderChips();
    const chip = screen.getByTestId("composer-branch-chip");
    fireEvent.keyDown(chip, { key: "ArrowUp" });

    const last = screen.getByRole("option", {
      name: "feature/login",
      selected: false,
    });
    expect(last).toHaveFocus();
    expect(props.onPickBranch).not.toHaveBeenCalled();
  });

  it("filters branches locally and explains an empty result", () => {
    renderChips({
      context: {
        ...gitCtx,
        branches: ["main", "feature/login", "fix/typo"],
      },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "login" },
    });

    expect(
      screen.getByTestId("workspace-branch-row-feature/login"),
    ).toBeTruthy();
    expect(screen.queryByTestId("workspace-branch-row-main")).toBeNull();

    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "missing" },
    });
    expect(screen.getByTestId("workspace-branch-empty")).toHaveTextContent(
      "No branches match",
    );
  });

  it("resets a branch filter when the menu closes", () => {
    renderChips();
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "login" },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.click(screen.getByTestId("composer-branch-chip"));

    expect(screen.getByTestId("workspace-branch-filter")).toHaveValue("");
    expect(screen.getByTestId("workspace-branch-row-main")).toBeTruthy();
  });

  it("lists the branches it already has while the remotes refresh", async () => {
    let finish: (value: WorkspaceBranchFetch) => void = () => {};
    const onRefreshBranches = vi.fn(
      () =>
        new Promise<WorkspaceBranchFetch>((resolve) => {
          finish = resolve;
        }),
    );
    const { rerender, props } = renderChips({
      onRefreshBranches,
      context: { ...gitCtx, remote_branches: ["feature/cached"] },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));

    expect(onRefreshBranches).toHaveBeenCalledTimes(1);
    // The list stays on screen during the fetch: the local branches and the
    // remote-only ones the last fetch cached, with a spinner inside the filter
    // field, which takes no row of the list.
    expect(
      screen
        .getByTestId("workspace-branch-refreshing")
        .closest(".workspace-branch-filter"),
    ).toBeTruthy();
    expect(
      screen.queryByTestId("workspace-branch-refreshing-empty"),
    ).toBeNull();
    expect(
      screen.getByTestId("workspace-branch-row-feature/login"),
    ).toBeTruthy();
    expect(
      screen.getByTestId("workspace-branch-row-feature/cached"),
    ).toBeTruthy();

    // The refresh answers with the context read after the fetch.
    rerender(
      <WorkspaceChips
        {...props}
        context={{
          ...gitCtx,
          remote_branches: ["feature/cached", "feature/fresh"],
        }}
      />,
    );
    await act(async () => {
      finish({ status: "ok", remotes: ["origin"] });
    });

    expect(screen.queryByTestId("workspace-branch-refreshing")).toBeNull();
    expect(screen.queryByTestId("workspace-branch-refresh-warning")).toBeNull();
    expect(
      screen.getByTestId("workspace-branch-row-feature/login"),
    ).toBeTruthy();
    expect(
      screen.getByTestId("workspace-branch-row-feature/fresh"),
    ).toBeTruthy();
  });

  it("picks a branch while the remotes refresh", async () => {
    let finish: (value: WorkspaceBranchFetch) => void = () => {};
    const { props } = renderChips({
      worktreePref: true,
      context: { ...gitCtx, remote_branches: ["feature/cached"] },
      onRefreshBranches: () =>
        new Promise<WorkspaceBranchFetch>((resolve) => {
          finish = resolve;
        }),
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(screen.getByTestId("workspace-branch-refreshing")).toBeTruthy();

    fireEvent.click(screen.getByTestId("workspace-branch-row-feature/cached"));
    expect(props.onPickBranch).toHaveBeenCalledWith("feature/cached", true);
    expect(screen.queryByTestId("workspace-branch-menu")).toBeNull();
    await act(async () => {
      finish({ status: "ok", remotes: ["origin"] });
    });
    expect(screen.queryByTestId("workspace-branch-menu")).toBeNull();
  });

  it("says the list is being fetched only while there is nothing to show yet", async () => {
    let finish: (value: WorkspaceBranchFetch) => void = () => {};
    renderChips({
      context: { ...gitCtx, branch: "", branches: [], remote_branches: [] },
      onRefreshBranches: () =>
        new Promise<WorkspaceBranchFetch>((resolve) => {
          finish = resolve;
        }),
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen.getByTestId("workspace-branch-refreshing-empty"),
    ).toHaveTextContent("Fetching branches from the remotes…");
    await act(async () => {
      finish({ status: "ok", remotes: ["origin"] });
    });
    expect(
      screen.queryByTestId("workspace-branch-refreshing-empty"),
    ).toBeNull();
  });

  it("lists remote-only branches among the local ones, marked with a cloud", () => {
    renderChips({
      context: {
        ...gitCtx,
        branches: ["main", "feature/login", "zeta"],
        remote_branches: ["feature/fresh", "alpha"],
      },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    const rows = [
      ...screen
        .getByTestId("workspace-branch-menu")
        .querySelectorAll("[data-testid^='workspace-branch-row-']"),
    ];
    // The current branch first, then one alphabetical list of both kinds.
    expect(rows.map((row) => row.textContent)).toEqual([
      "main",
      "alpha",
      "feature/fresh",
      "feature/login",
      "zeta",
    ]);
    const remote = screen.getByTestId("workspace-branch-row-feature/fresh");
    expect(
      remote.querySelector("[data-testid='workspace-branch-remote-icon']"),
    ).toBeTruthy();
    expect(remote.getAttribute("title")).toContain("Not checked out here yet");
    // The cloud opens its row, and the local rows keep its slot empty so
    // every name starts in the same column.
    expect(remote.firstElementChild?.className).toBe("workspace-branch-mark");
    expect(remote.firstElementChild?.firstElementChild).toBe(
      remote.querySelector("[data-testid='workspace-branch-remote-icon']"),
    );
    const local = screen.getByTestId("workspace-branch-row-feature/login");
    expect(
      local.querySelector("[data-testid='workspace-branch-remote-icon']"),
    ).toBeNull();
    expect(local.firstElementChild?.className).toBe("workspace-branch-mark");
    expect(screen.getByTestId("workspace-branch-menu")).not.toHaveTextContent(
      "Remote",
    );
  });

  it("keeps the cached branches and warns when the refresh fails", async () => {
    const onRefreshBranches = vi.fn(async () => ({
      status: "failed" as const,
      remotes: ["origin"],
      error: "remote origin: could not read Username\nsecond line",
    }));
    renderChips({
      onRefreshBranches,
      context: { ...gitCtx, remote_branches: ["feature/cached"] },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));

    const warning = await screen.findByTestId(
      "workspace-branch-refresh-warning",
    );
    expect(warning).toHaveTextContent(
      "Could not refresh the remote branches. The list may be out of date.",
    );
    expect(warning).toHaveTextContent("remote origin: could not read Username");
    expect(warning).not.toHaveTextContent("second line");
    expect(
      screen.getByTestId("workspace-branch-row-feature/login"),
    ).toBeTruthy();
    expect(
      screen.getByTestId("workspace-branch-row-feature/cached"),
    ).toBeTruthy();
  });

  it("treats a refresh that throws as a failed one", async () => {
    renderChips({
      onRefreshBranches: vi.fn(async () => {
        throw new Error("offline");
      }),
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      await screen.findByTestId("workspace-branch-refresh-warning"),
    ).toBeTruthy();
    expect(screen.getByTestId("workspace-branch-row-main")).toBeTruthy();
  });

  it("does not let a refresh from an earlier opening decide a later one", async () => {
    const pending: Array<(value: WorkspaceBranchFetch) => void> = [];
    const onRefreshBranches = vi.fn(
      () =>
        new Promise<WorkspaceBranchFetch>((resolve) => {
          pending.push(resolve);
        }),
    );
    renderChips({ onRefreshBranches });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(onRefreshBranches).toHaveBeenCalledTimes(2);

    await act(async () => {
      pending[0]?.({ status: "failed", error: "stale" });
    });
    expect(screen.getByTestId("workspace-branch-refreshing")).toBeTruthy();
    expect(screen.queryByTestId("workspace-branch-refresh-warning")).toBeNull();

    await act(async () => {
      pending[1]?.({ status: "ok", remotes: ["origin"] });
    });
    expect(screen.queryByTestId("workspace-branch-refreshing")).toBeNull();
    expect(screen.getByTestId("workspace-branch-row-main")).toBeTruthy();
  });

  it("keeps the rows as they were when no branch is only on a remote", () => {
    renderChips();
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(
      screen
        .getByTestId("workspace-branch-menu")
        .querySelector(".workspace-branch-mark"),
    ).toBeNull();
  });

  it("picks a remote-only branch by its name and filters it with the rest", () => {
    const { props } = renderChips({
      context: {
        ...gitCtx,
        remote_branches: ["feature/fresh", "fix/typo"],
      },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "typo" },
    });
    expect(
      screen.queryByTestId("workspace-branch-row-feature/fresh"),
    ).toBeNull();
    fireEvent.click(screen.getByTestId("workspace-branch-row-fix/typo"));
    expect(props.onPickBranch).toHaveBeenCalledWith("fix/typo", false);
    expect(screen.queryByTestId("workspace-branch-menu")).toBeNull();
  });

  it("explains an empty result only when no branch of either kind matches", () => {
    renderChips({
      context: { ...gitCtx, remote_branches: ["fix/typo"] },
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "typo" },
    });
    expect(screen.queryByTestId("workspace-branch-empty")).toBeNull();
    fireEvent.change(screen.getByTestId("workspace-branch-filter"), {
      target: { value: "missing" },
    });
    expect(screen.getByTestId("workspace-branch-empty")).toBeTruthy();
  });

  it("shows one checked project for a linked subfolder and its main checkout", () => {
    pushWorkspaceRecent({ path: gitCtx.path, name: gitCtx.name });
    pushWorkspaceRecent({ path: "/linked/src", name: "src" });
    pushWorkspaceRecent({ path: "/linked-other", name: "other" });
    renderChips({
      context: {
        ...gitCtx,
        path: "/linked/src",
        is_worktree: true,
        worktrees: [{ path: "/linked", branch: "feature", main: false }],
      },
    });
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    expect(
      screen.getByTestId("workspace-recent-row-coddy-agent").className,
    ).toContain("is-selected");
    expect(screen.queryByTestId("workspace-recent-row-src")).toBeNull();
    expect(screen.getByTestId("workspace-recent-row-other")).toBeTruthy();
  });

  it("lists recent folders with the current workspace checked", () => {
    pushWorkspaceRecent({ path: "/repos/other", name: "other" });
    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    const menu = screen.getByTestId("workspace-folder-menu");
    expect(menu.textContent).toContain("Recent");
    const current = screen.getByTestId("workspace-recent-row-coddy-agent");
    expect(current.className).toContain("is-selected");
    expect(screen.getByTestId("workspace-recent-row-other")).toBeTruthy();
  });

  it("filters recent folders locally and explains an empty result", () => {
    pushWorkspaceRecent({ path: "/repos/other", name: "other" });
    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.change(screen.getByTestId("workspace-recent-filter"), {
      target: { value: "other" },
    });

    expect(screen.getByTestId("workspace-recent-row-other")).toBeTruthy();
    expect(screen.queryByTestId("workspace-recent-row-coddy-agent")).toBeNull();

    fireEvent.change(screen.getByTestId("workspace-recent-filter"), {
      target: { value: "missing" },
    });
    expect(screen.getByTestId("workspace-recent-empty")).toHaveTextContent(
      "No recent folders match",
    );
  });

  it("localizes workspace controls in Russian", () => {
    setLocale("ru");
    renderChips({ context: { ...gitCtx, branch: "" } });

    expect(
      screen.getByRole("button", {
        name: "Выбор ветки: отсоединённая",
      }),
    ).toBeInTheDocument();
    expect(screen.getByTestId("composer-branch-chip")).toHaveTextContent(
      "отсоединённая",
    );
    expect(screen.getByTestId("composer-worktree-chip")).toHaveTextContent(
      "worktree",
    );
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    expect(screen.getByTestId("workspace-folder-menu")).toHaveTextContent(
      "Недавние",
    );
    expect(screen.getByTestId("workspace-open-folder")).toHaveTextContent(
      "Открыть папку…",
    );
  });

  it("localizes the refresh of the branch list in Russian", async () => {
    setLocale("ru");
    let finish: (value: WorkspaceBranchFetch) => void = () => {};
    renderChips({
      context: { ...gitCtx, remote_branches: ["feature/fresh"] },
      onRefreshBranches: () =>
        new Promise<WorkspaceBranchFetch>((resolve) => {
          finish = resolve;
        }),
    });
    fireEvent.click(screen.getByTestId("composer-branch-chip"));
    expect(screen.getByTestId("workspace-branch-refreshing")).toHaveTextContent(
      "Получаю ветки с удалённых репозиториев…",
    );
    await act(async () => {
      finish({ status: "failed", error: "timeout" });
    });
    expect(
      screen.getByTestId("workspace-branch-refresh-warning"),
    ).toHaveTextContent(
      "Не удалось обновить ветки с удалённых репозиториев. Список может быть устаревшим.",
    );
    expect(
      screen
        .getByTestId("workspace-branch-row-feature/fresh")
        .getAttribute("title"),
    ).toContain("Локально этой ветки ещё нет");
  });

  it("picks a recent folder and remembers it", () => {
    pushWorkspaceRecent({ path: "/repos/other", name: "other" });
    const { props } = renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-recent-row-other"));
    expect(props.onPickFolder).toHaveBeenCalledWith("/repos/other");
  });

  it("opens the folder browser modal from 'Open folder…' and picks a browsed folder", async () => {
    const listings: Record<string, unknown> = {
      "/repos": {
        path: "/repos",
        parent: "/",
        folders: [{ name: "other", path: "/repos/other" }],
      },
      "/repos/other": {
        path: "/repos/other",
        parent: "/repos",
        folders: [],
      },
      "/": {
        path: "/",
        parent: "/",
        folders: [{ name: "repos", path: "/repos" }],
      },
    };
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      const u = new URL(String(url), "http://localhost");
      const p = u.searchParams.get("path") || "";
      return Promise.resolve({ ok: true, json: async () => listings[p] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const { props } = renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));

    // The browser starts at the parent of the current workspace.
    await waitFor(() => screen.getByTestId("workspace-folder-modal"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-other"));

    // Navigate up and back down, then open the browsed folder.
    fireEvent.click(screen.getByTestId("workspace-modal-up"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-repos"));
    fireEvent.click(screen.getByTestId("workspace-modal-row-repos"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-other"));
    const other = screen.getByTestId("workspace-modal-row-other");
    other.focus();
    fireEvent.click(other);
    await waitFor(() => expect(other).not.toBeInTheDocument());
    expect(screen.getByTestId("workspace-folder-modal")).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-open").textContent).toContain(
        "Open",
      ),
    );

    fireEvent.click(screen.getByTestId("workspace-modal-open"));
    expect(props.onPickFolder).toHaveBeenCalledWith("/repos/other");
    expect(screen.queryByTestId("workspace-folder-modal")).toBeNull();
  });

  it("reaches other drives through the drive level and a typed path", async () => {
    // Windows-shaped server: a drive root has no parent directory, so the
    // listing points at the ":drives:" volume level instead.
    const winCtx: WorkspaceContext = {
      path: "H:\\repos\\app",
      name: "app",
      is_git_repo: false,
      is_worktree: false,
    };
    const listings: Record<string, unknown> = {
      "H:\\repos": {
        path: "H:\\repos",
        parent: "H:\\",
        folders: [{ name: "app", path: "H:\\repos\\app" }],
      },
      "H:\\": {
        path: "H:\\",
        parent: ":drives:",
        folders: [{ name: "repos", path: "H:\\repos" }],
      },
      ":drives:": {
        path: ":drives:",
        parent: ":drives:",
        drives: true,
        folders: [
          { name: "C:", path: "C:\\" },
          { name: "H:", path: "H:\\" },
        ],
      },
      "C:\\": {
        path: "C:\\",
        parent: ":drives:",
        folders: [{ name: "Users", path: "C:\\Users" }],
      },
      "D:\\work": {
        path: "D:\\work",
        parent: "D:\\",
        folders: [],
      },
    };
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      const u = new URL(String(url), "http://localhost");
      const p = u.searchParams.get("path") || "";
      const hit = listings[p];
      return Promise.resolve({ ok: Boolean(hit), json: async () => hit });
    });
    vi.stubGlobal("fetch", fetchMock);

    const { props } = renderChips({ context: winCtx });
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));

    // Starts at the parent of the workspace on the same drive, not at "/".
    await waitFor(() => screen.getByTestId("workspace-modal-row-app"));
    expect(screen.getByTestId("workspace-modal-path")).toHaveProperty(
      "value",
      "H:\\repos",
    );

    // Up to the drive root, then up again into the drive list.
    fireEvent.click(screen.getByTestId("workspace-modal-up"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-repos"));
    fireEvent.click(screen.getByTestId("workspace-modal-up"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-C:"));

    // The drive level is a place to navigate, not a workspace to open.
    expect(screen.getByTestId("workspace-modal-open")).toHaveProperty(
      "disabled",
      true,
    );
    expect(screen.queryByTestId("workspace-modal-up")).toBeNull();

    fireEvent.click(screen.getByTestId("workspace-modal-row-C:"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-Users"));
    expect(props.onPickFolder).not.toHaveBeenCalled();

    // A pasted path jumps to a third drive; the button says what it will do.
    const field = screen.getByTestId("workspace-modal-path");
    fireEvent.change(field, { target: { value: '"D:\\work"' } });
    expect(screen.getByTestId("workspace-modal-open").textContent).toBe("Go");
    fireEvent.keyDown(field, { key: "Enter" });
    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-open").textContent).toBe(
        "Open",
      ),
    );

    fireEvent.click(screen.getByTestId("workspace-modal-open"));
    expect(props.onPickFolder).toHaveBeenCalledWith("D:\\work");
  });

  it("keeps the most recently requested folder when an older listing arrives late", async () => {
    let resolveRoot: (response: unknown) => void = () => {};
    const rootResponse = new Promise((resolve) => {
      resolveRoot = resolve;
    });
    const listings: Record<string, unknown> = {
      "/repos": {
        path: "/repos",
        parent: "/",
        folders: [{ name: "other", path: "/repos/other" }],
      },
      "/repos/other": {
        path: "/repos/other",
        parent: "/repos",
        folders: [],
      },
    };
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      const u = new URL(String(url), "http://localhost");
      const p = u.searchParams.get("path") || "";
      if (p === "/") {
        return rootResponse;
      }
      return Promise.resolve({ ok: true, json: async () => listings[p] });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-other"));

    // The slow parent request starts first. The old listing is still visible,
    // so a user can navigate into a child before that response comes back.
    fireEvent.click(screen.getByTestId("workspace-modal-up"));
    fireEvent.click(screen.getByTestId("workspace-modal-row-other"));
    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-path")).toHaveProperty(
        "value",
        "/repos/other",
      ),
    );

    resolveRoot({
      ok: true,
      json: async () => ({
        path: "/",
        parent: "/",
        folders: [{ name: "repos", path: "/repos" }],
      }),
    });

    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(screen.getByTestId("workspace-modal-path")).toHaveProperty(
      "value",
      "/repos/other",
    );
  });

  it("creates a folder from the browser and steps into it", async () => {
    const listings: Record<string, unknown> = {
      "/repos": {
        path: "/repos",
        parent: "/",
        folders: [{ name: "other", path: "/repos/other" }],
      },
    };
    const created = {
      path: "/repos/fresh",
      parent: "/repos",
      folders: [],
    };
    const fetchMock = vi
      .fn()
      .mockImplementation((url: string, init?: RequestInit) => {
        if (init?.method === "POST") {
          return Promise.resolve({ ok: true, json: async () => created });
        }
        const u = new URL(String(url), "http://localhost");
        const p = u.searchParams.get("path") || "";
        return Promise.resolve({ ok: true, json: async () => listings[p] });
      });
    vi.stubGlobal("fetch", fetchMock);

    const { props } = renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-other"));

    // The new folder modal only appears on demand, and an empty name
    // cannot be sent.
    expect(screen.queryByTestId("workspace-modal-new-folder-name")).toBeNull();
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));
    const field = screen.getByTestId("workspace-modal-new-folder-name");
    expect(
      screen.getByTestId("workspace-modal-new-folder-create"),
    ).toBeDisabled();

    fireEvent.change(field, { target: { value: "fresh" } });
    // jsdom does not dispatch the implicit form submission on Enter.
    fireEvent.submit(screen.getByTestId("workspace-modal-create-form"));

    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-path")).toHaveProperty(
        "value",
        "/repos/fresh",
      ),
    );
    const post = fetchMock.mock.calls.find(
      (c) => (c[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(post?.[0]).toBe("/coddy/workspace/folders");
    expect(JSON.parse(String((post?.[1] as RequestInit).body))).toEqual({
      path: "/repos",
      name: "fresh",
    });

    expect(fetchMock).toHaveBeenCalledTimes(2); // Initial listing and one POST.
    expect(screen.queryByTestId("workspace-modal-create-form")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-new-folder-name")).toBeNull();
    fireEvent.click(screen.getByTestId("workspace-modal-open"));
    expect(props.onPickFolder).toHaveBeenCalledWith("/repos/fresh");
  });

  it("opens new folder creation in a modal over the browser", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        path: "/repos",
        parent: "/",
        folders: Array.from({ length: 30 }, (_, i) => ({
          name: `project-${i}`,
          path: `/repos/project-${i}`,
        })),
      }),
    });
    vi.stubGlobal("fetch", fetchMock);

    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-project-0"));
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));

    const browser = screen.getByTestId("workspace-folder-modal");
    const form = screen.getByTestId("workspace-modal-create-form");
    expect(form.closest('[role="dialog"]')).toHaveAccessibleName("New folder");
    expect(browser).not.toContainElement(form);
    expect(browser).toHaveAttribute("inert");
    expect(screen.getByTestId("workspace-modal-row-project-0")).toBeTruthy();
  });

  it("keeps the creation modal open and explains a folder that already exists", async () => {
    const fetchMock = vi
      .fn()
      .mockImplementation((url: string, init?: RequestInit) => {
        if (init?.method === "POST") {
          return Promise.resolve({
            ok: false,
            status: 409,
            json: async () => ({}),
          });
        }
        return Promise.resolve({
          ok: true,
          json: async () => ({
            path: "/repos",
            parent: "/",
            folders: [{ name: "other", path: "/repos/other" }],
          }),
        });
      });
    vi.stubGlobal("fetch", fetchMock);

    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() => screen.getByTestId("workspace-modal-row-other"));

    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));
    fireEvent.change(screen.getByTestId("workspace-modal-new-folder-name"), {
      target: { value: "other" },
    });
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder-create"));

    await waitFor(() =>
      expect(
        screen.getByTestId("workspace-modal-create-error").textContent,
      ).toContain("already exists"),
    );
    expect(screen.getByTestId("workspace-modal-create-form")).toBeTruthy();
    // The typed name survives so it can be corrected rather than retyped.
    expect(
      screen.getByTestId("workspace-modal-new-folder-name"),
    ).toHaveProperty("value", "other");
    expect(screen.getByTestId("workspace-modal-path")).toHaveProperty(
      "value",
      "/repos",
    );
  });

  it("closes the folder menu on Escape", () => {
    renderChips();
    fireEvent.click(screen.getByTestId("composer-workspace-chip"));
    expect(screen.getByTestId("workspace-open-folder")).toBeTruthy();
    expect(fireEvent.keyDown(document.body, { key: "Escape" })).toBe(false);
    expect(screen.queryByTestId("workspace-open-folder")).toBeNull();
  });

  // Escape undoes one step: the new folder modal first, the browser next.
  it("closes the new folder modal on Escape first, then closes the browser", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ path: "/repos", parent: "/", folders: [] }),
    });
    vi.stubGlobal("fetch", fetchMock);

    const { props } = renderChips();
    const chip = screen.getByTestId("composer-workspace-chip");
    fireEvent.click(chip);
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() => screen.getByTestId("workspace-folder-modal"));
    const plus = screen.getByTestId("workspace-modal-new-folder");
    fireEvent.click(plus);
    expect(screen.getByTestId("workspace-modal-new-folder-name")).toHaveFocus();

    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByTestId("workspace-modal-create-form")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-new-folder-name")).toBeNull();
    expect(screen.getByTestId("workspace-folder-modal")).toBeTruthy();
    expect(props.onPickFolder).not.toHaveBeenCalled();
    expect(plus).toHaveFocus();

    expect(fireEvent.keyDown(document.body, { key: "Escape" })).toBe(false);
    expect(screen.queryByTestId("workspace-folder-modal")).toBeNull();
    expect(chip).toHaveFocus();
    expect(props.onPickFolder).not.toHaveBeenCalled();
  });

  it("cancels the folder browser modal without picking", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ path: "/repos", parent: "/", folders: [] }),
    });
    vi.stubGlobal("fetch", fetchMock);

    const { props } = renderChips();
    const chip = screen.getByTestId("composer-workspace-chip");
    fireEvent.click(chip);
    fireEvent.click(screen.getByTestId("workspace-open-folder"));
    await waitFor(() =>
      expect(screen.getByTestId("workspace-folder-modal")).toHaveFocus(),
    );
    const dialog = screen.getByRole("dialog", { name: "Open folder" });
    expect(dialog).toBe(screen.getByTestId("workspace-folder-modal"));
    const help = dialog.querySelector<HTMLAnchorElement>(
      ".workspace-modal-head a",
    )!;
    expect(help).toHaveAttribute(
      "href",
      "#/docs/surfaces/web-ui#per-session-workspace-folder--branch--worktree",
    );
    expect(help).toHaveAttribute("target", "_blank");
    const open = screen.getByTestId("workspace-modal-open");
    await waitFor(() => expect(open).toBeEnabled());
    fireEvent.keyDown(dialog, { key: "Tab", shiftKey: true });
    expect(open).toHaveFocus();
    fireEvent.keyDown(open, { key: "Tab" });
    expect(help).toHaveFocus();
    fireEvent.keyDown(help, { key: "Tab", shiftKey: true });
    expect(open).toHaveFocus();
    fireEvent.click(screen.getByTestId("workspace-modal-cancel"));
    expect(screen.queryByTestId("workspace-folder-modal")).toBeNull();
    expect(chip).toHaveFocus();
    expect(props.onPickFolder).not.toHaveBeenCalled();
  });
});
