import { expect, test } from "vitest";
import { managedWorktreeMainPath } from "./managedWorktreeMainPath";

test.each([
  ["/repo/.coddy/worktrees/feat-x/app", "/repo/app"],
  ["/repo/.coddy/worktrees/fix", "/repo"],
  [String.raw`C:\repo\.coddy\worktrees\fix\pkg`, String.raw`C:\repo\pkg`],
  ["/repo/worktrees/feat-x/app", undefined],
  ["/repo/.coddy/worktrees", undefined],
])("finds the main folder candidate for %s", (path, expected) => {
  expect(managedWorktreeMainPath(path)).toBe(expected);
});
