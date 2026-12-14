import { expect, test } from "vitest";
import {
  applyProjectFilter,
  isSessionProjectFilter,
  DEFAULT_PROJECT_FILTER,
} from "./projectFilter";
import { groupSessions } from "./sessionGroups";

test("identically named projects never merge and the old path filter is retired", () => {
  const id = "a".repeat(64);
  const rows = [
    { id: "1", workspaceGroupId: id, workspaceGroupName: "Store" },
    { id: "2", workspaceGroupId: "b".repeat(64), workspaceGroupName: "Store" },
  ];
  expect(DEFAULT_PROJECT_FILTER).toBe("all");
  expect(isSessionProjectFilter("project")).toBe(false);
  expect(isSessionProjectFilter(`project:${id}`)).toBe(true);
  expect(isSessionProjectFilter("project:")).toBe(false);
  expect(applyProjectFilter(rows, `project:${id}`)).toEqual([rows[0]]);
  expect(groupSessions(rows, "project")).toHaveLength(2);
});
