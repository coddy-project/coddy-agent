/**
 * The mode a new chat starts in: the surface's remembered pick while the
 * server still offers it, otherwise Agent - or, on a list that carries no
 * Agent either, the first mode it does offer.
 */
export function pickDefaultModeForNewChat(
  modes: readonly string[],
  cookie: string | null,
): string {
  const remembered = (cookie || "").trim();
  if (remembered && modes.includes(remembered)) {
    return remembered;
  }
  return modes.includes("agent") ? "agent" : (modes[0] ?? "agent");
}

/**
 * The mode id a typed "/agent [prompt]", "/plan [prompt]" or "/ask [prompt]"
 * command selects session-wide, or null when the draft is not a
 * session-scoped mode change: a turn-scoped form (`--once` / `--count[=N]`),
 * which must not rewrite the surface's memory, or a text that starts with
 * something else. Mirrors the session-scoped half of
 * `session.ParseSettingsCommands`, whose mode commands take no value.
 */
export function sessionScopedModeCommand(text: string): string | null {
  const fields = text.trim().split(/\s+/);
  const head = fields[0] ?? "";
  if (!head.startsWith("/")) {
    return null;
  }
  const name = head.slice(1);
  if (name !== "agent" && name !== "plan" && name !== "ask") {
    return null;
  }
  for (const f of fields.slice(1)) {
    if (f === "--once" || f === "--count" || f.startsWith("--count=")) {
      return null;
    }
  }
  return name;
}
