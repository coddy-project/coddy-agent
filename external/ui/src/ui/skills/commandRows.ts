// A built-in command row (name + one-line description), shaped like a slash-menu
// SlashRow. Backs the composer's "Commands" group, sourced from GET /coddy/commands.
export type CommandRow = {
  name: string;
  description: string;
  /** Argument hint of a settings command ("<model id> [--once|--count=N]"). */
  hint?: string;
  /** "setting" for /model, /permissions ...; "action" for /compact, /export, /plugin. */
  kind?: string;
};

// Match the server's SearchSlashCommands ordering within the Commands group.
export function filterCommandRows(
  rows: CommandRow[],
  query: string,
): CommandRow[] {
  const q = query.trim().replace(/^\//, "").toLowerCase();
  if (!q) return rows;

  const exact: CommandRow[] = [];
  const prefixes: CommandRow[] = [];
  const others: CommandRow[] = [];
  for (const row of rows) {
    const name = row.name.toLowerCase();
    if (name === q) exact.push(row);
    else if (name.startsWith(q)) prefixes.push(row);
    else if (name.includes(q)) others.push(row);
  }
  return [...exact, ...prefixes, ...others];
}
