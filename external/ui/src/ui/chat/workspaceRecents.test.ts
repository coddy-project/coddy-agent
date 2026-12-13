import { beforeEach, describe, expect, it } from "vitest";
import {
  WORKSPACE_RECENTS_KEY,
  pushWorkspaceRecent,
  reconcileWorkspaceRecents,
  readWorkspaceRecents,
} from "./workspaceRecents";

describe("workspaceRecents", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it("returns empty list without stored data or on garbage", () => {
    expect(readWorkspaceRecents()).toEqual([]);
    localStorage.setItem(WORKSPACE_RECENTS_KEY + "::local", "{not json");
    expect(readWorkspaceRecents()).toEqual([]);
  });

  it("pushes most-recent first and dedupes by path", () => {
    pushWorkspaceRecent({ path: "/a", name: "a" });
    pushWorkspaceRecent({ path: "/b", name: "b" });
    pushWorkspaceRecent({ path: "/a", name: "a" });
    expect(readWorkspaceRecents().map((r) => r.path)).toEqual(["/a", "/b"]);
  });

  it("merges linked paths at their most recent position, not unrelated names", () => {
    pushWorkspaceRecent({ path: "/a/repo", name: "repo" });
    pushWorkspaceRecent({ path: "/b/repo", name: "repo" });
    pushWorkspaceRecent({ path: "/other/feature", name: "feature" });
    reconcileWorkspaceRecents({
      path: "/a/repo",
      name: "repo",
      is_git_repo: true,
      is_worktree: false,
      repo_root: "/a/repo",
      worktrees: [{ path: "/other/feature", branch: "feature", main: false }],
    });
    expect(readWorkspaceRecents().map((r) => r.path)).toEqual([
      "/a/repo",
      "/b/repo",
    ]);
  });

  it("caps the list at 20 entries", () => {
    for (let i = 0; i < 21; i++) {
      pushWorkspaceRecent({ path: `/p${i}`, name: `p${i}` });
    }
    const rows = readWorkspaceRecents();
    expect(rows.length).toBe(20);
    expect(rows[0]?.path).toBe("/p20");
  });
});
