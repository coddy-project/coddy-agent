import type { SessionSummary } from "./sessions";

export function normalizeSummaries(rows: unknown[]): readonly SessionSummary[] {
  return rows.map((value) => {
    const row = (value ?? {}) as Record<string, unknown>;
    return Object.freeze({
      id: String(row.id ?? ""),
      title: String(row.title ?? ""),
      cwd: String(row.cwd ?? ""),
      ...(typeof row.workspaceTab === "string"
        ? { workspaceTab: row.workspaceTab }
        : {}),
      repoRoot: String(row.repoRoot ?? ""),
      archived: row.archived === true,
      pinned: row.pinned === true,
      origin: String(row.origin ?? ""),
      tags: Object.freeze(Array.isArray(row.tags) ? row.tags.map(String) : []),
      updatedAt: String(row.updatedAt ?? ""),
      turnActive: row.turnActive === true,
      permissionPending: row.permissionPending === true,
      questionPending: row.questionPending === true,
      backgroundRunning:
        typeof row.backgroundRunning === "number" ? row.backgroundRunning : 0,
    });
  });
}
