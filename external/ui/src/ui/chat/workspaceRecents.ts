// Recently used workspace folders for the composer folder picker (MRU).

import { envStorageSuffix } from "../env/remoteEnv";
import { pathBasename, type WorkspaceContext } from "./workspaceContext";

export type WorkspaceRecent = { path: string; name: string };

export const WORKSPACE_RECENTS_KEY = "coddy_workspace_recents_v1";

export const WORKSPACE_RECENTS_CAP = 20;

// Recents are namespaced per environment: local and each remote server keep their own last paths
// (remote filesystems differ from the local one), so switching back restores the right folders.
function recentsKey(): string {
  return WORKSPACE_RECENTS_KEY + "::" + envStorageSuffix();
}

export function readWorkspaceRecents(): WorkspaceRecent[] {
  try {
    const raw = localStorage.getItem(recentsKey());
    if (!raw) {
      return [];
    }
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed.filter(
      (r): r is WorkspaceRecent =>
        !!r &&
        typeof (r as WorkspaceRecent).path === "string" &&
        typeof (r as WorkspaceRecent).name === "string",
    );
  } catch {
    return [];
  }
}

export function pushWorkspaceRecent(entry: WorkspaceRecent): WorkspaceRecent[] {
  const next = [
    entry,
    ...readWorkspaceRecents().filter((r) => r.path !== entry.path),
  ].slice(0, WORKSPACE_RECENTS_CAP);
  return saveRecents(next);
}

// A linked checkout and its main checkout name one project. Keep the first
// occurrence in MRU order; unrelated folders can share the same basename.
export function projectRecents(
  ctx: WorkspaceContext,
  rows: WorkspaceRecent[],
): WorkspaceRecent[] {
  const root = ctx.repo_root;
  const linked = (ctx.worktrees ?? []).filter((wt) => !wt.main);
  const seen = new Set<string>();
  const next: WorkspaceRecent[] = [];
  for (const row of rows) {
    const inLinked =
      (ctx.is_worktree && row.path === ctx.path) ||
      linked.some(
        ({ path }) =>
          row.path === path ||
          row.path.startsWith(path + "/") ||
          row.path.startsWith(path + "\\"),
      );
    const path = root && inLinked ? root : row.path;
    if (seen.has(path)) continue;
    seen.add(path);
    next.push(
      path === row.path ? row : { path, name: pathBasename(path) || path },
    );
    if (next.length === WORKSPACE_RECENTS_CAP) break;
  }
  return next;
}

export function reconcileWorkspaceRecents(ctx: WorkspaceContext): void {
  const rows = readWorkspaceRecents();
  const next = projectRecents(ctx, rows);
  if (next.length !== rows.length || next.some((row, i) => row !== rows[i]))
    saveRecents(next);
}

function saveRecents(next: WorkspaceRecent[]): WorkspaceRecent[] {
  try {
    localStorage.setItem(recentsKey(), JSON.stringify(next));
  } catch {
    // ignore quota errors: recents are a convenience
  }
  return next;
}
