// A removed worktree no longer reports repoRoot. This is only a candidate:
// the server must confirm the saved project ID before we can use the path.
export function managedWorktreeMainPath(path: string): string | undefined {
  const main = path.replace(/[\\/]\.coddy[\\/]worktrees[\\/][^\\/]+/, "");
  return main !== path ? main : undefined;
}
