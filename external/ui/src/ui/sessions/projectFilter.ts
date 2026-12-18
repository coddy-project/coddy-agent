import type { SessionRow } from "./types";

export type HistoryProject = { id: string; name: string };
export type SessionProjectFilter = "all" | `project:${string}`;
export const DEFAULT_PROJECT_FILTER = "all";

export function isSessionProjectFilter(
  value: string,
): value is SessionProjectFilter {
  return value === "all" || /^project:[a-f0-9]{64}$/.test(value);
}

// A saved group can predate its first conversation. A conversation also
// keeps its original project after that definition is renamed or forgotten.
export function historyProjects(
  rows: readonly SessionRow[],
  saved: readonly HistoryProject[] = [],
): HistoryProject[] {
  const names = new Map(saved.map(({ id, name }) => [id, name]));
  for (const { workspaceGroupId: id, workspaceGroupName: name } of rows) {
    if (id && name) names.set(id, name);
  }
  const seen = new Set<string>();
  const duplicates = new Set<string>();
  for (const name of names.values()) {
    if (seen.has(name)) duplicates.add(name);
    seen.add(name);
  }
  return Array.from(names, ([id, name]) => ({
    id,
    name: duplicates.has(name) ? `${name} (${id.slice(0, 6)})` : name,
  })).sort((a, b) => a.name.localeCompare(b.name));
}

export function applyProjectFilter(
  rows: SessionRow[],
  filter: SessionProjectFilter,
): SessionRow[] {
  if (filter === "all") return rows;
  const id = filter.slice("project:".length);
  return rows.filter((row) => row.workspaceGroupId === id);
}
