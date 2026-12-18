import type { WorkspaceContext } from "./workspaceContext";

async function readContext(path: string): Promise<WorkspaceContext | null> {
  const res = await fetch(
    "/coddy/workspace/context" +
      (path ? "?path=" + encodeURIComponent(path) : "?home=true"),
  );
  if (res.status === 400 && path) return null;
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as WorkspaceContext;
}

// A fast first send shares the preview's entire lookup, including fallback.
// Only inherited folders move to the main checkout, never an explicit pick.
export async function resolveHomeWorkspace(path: string, explicit: boolean) {
  let ctx = await readContext(path);
  const missing = !ctx;
  if (!ctx) {
    path = "";
    ctx = await readContext(path);
  }
  if (!ctx) throw new Error("HTTP 400");
  if (!path) path = ctx.path;
  const source = ctx;
  if (
    (!explicit || missing) &&
    ctx.is_worktree &&
    ctx.repo_root &&
    ctx.repo_root !== ctx.path
  ) {
    path = ctx.repo_root;
    const main = await readContext(path);
    if (!main) throw new Error(`HTTP 400: ${path}`);
    ctx = main;
  }
  return { path, ctx, source, missing };
}
