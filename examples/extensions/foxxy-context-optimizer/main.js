// All selection rules live here. Unloading the package restores the host defaults.
export function activate(coddy) {
  const readers = ["read", "grep", "glob"];
  coddy.tools.configureCatalog({
    strategy: "lazy",
    alwaysInclude: readers,
    discoveryTool: "tool_search",
  });
  for (const [name, description] of Object.entries({
    read: "Read a file by path. Optional offset and limit.",
    glob: "Find files by glob pattern.",
    grep: "Search file contents by pattern.",
  }))
    coddy.tools.describe(name, { description, compactSchema: true });

  coddy.prompts.registerProfile({
    id: "light-chat",
    inherit: false,
    includeSkills: false,
    includeToolInstructions: false,
    system:
      "Answer in the user's language. This is a conversation without tools. If you need a file, ask the user to paste it.",
  });
  coddy.prompts.registerProfile({
    id: "focused-code",
    inherit: true,
    includeSkills: true,
    includeToolInstructions: false,
    system:
      "Use tool_search to discover missing tools before calling them. Respect the user's scope. Verify edits and report what you tested.",
  });
  coddy.prompts.registerProfile({
    id: "lookup",
    inherit: false,
    includeSkills: false,
    includeToolInstructions: false,
    system:
      "Answer using the available read-only tools. Cite file paths and line numbers for findings. Do not edit files.",
  });
  coddy.composer.beforeSubmit((ctx) => {
    if (
      ctx.workspaceTab === "project-desk/chat" ||
      /^#chat(?:\s|$)/i.test(ctx.text)
    ) {
      ctx.tools.disableAll();
      ctx.setPromptProfile("light-chat");
    } else if (/^#lookup(?:\s|$)/i.test(ctx.text)) {
      ctx.tools.allowOnly(readers);
      ctx.setPromptProfile("lookup");
    } else {
      ctx.setPromptProfile("focused-code");
    }
  });

  const text = (en, ru) => (coddy.i18n.locale() === "ru" ? ru : en);
  let latest,
    generation = 0;
  async function refresh(id) {
    const seq = ++generation;
    if (!id) {
      latest = undefined;
      return;
    }
    try {
      const [context, usage] = await Promise.all([
        coddy.context.breakdown(id),
        coddy.context.cacheStats(id),
      ]);
      if (seq !== generation || coddy.signal.aborted) return;
      latest = { id, context, usage };
    } catch {
      if (seq !== generation || coddy.signal.aborted) return;
      latest = { id };
    }
    panel.update({ view });
  }
  function view({ sessionId }) {
    if (!sessionId) return [];
    const { context: b, usage } = latest?.id === sessionId ? latest : {};
    const line = (label, value) => ({
      type: "text",
      text: label + " · " + (value ?? "—"),
    });
    const rows = [
      {
        type: "text",
        tone: "heading",
        text: text("Current context", "Текущий контекст"),
      },
      line(text("Window", "Окно"), b?.windowUsage),
      line(
        text("Tool estimate", "Оценка для инструментов"),
        b ? b.toolDefinitions + b.mcp : null,
      ),
      line(text("System estimate", "Оценка для промпта"), b?.systemPrompt),
      line(text("Skills estimate", "Оценка для навыков"), b?.skills),
      {
        type: "text",
        tone: "heading",
        text: text("Session totals", "Всего за сеанс"),
      },
      line(text("Input", "Вход"), usage?.inputTokens),
      line(text("Cached input", "Вход из кеша"), usage?.cachedInputTokens),
      line(text("Output", "Выход"), usage?.outputTokens),
      {
        type: "button",
        label: text("Refresh", "Обновить"),
        icon: "refresh",
        action: () => refresh(sessionId),
      },
    ];
    return rows;
  }
  const title = () => text("Context", "Контекст");
  const panel = coddy.ui.registerSlot({
    id: "context",
    slot: "workspace.right",
    weight: 90,
    title: title(),
    view,
  });
  coddy.i18n.onChange(() => panel.update({ title: title(), view }));
  for (const event of ["tabChanged", "turnEnded"])
    coddy.events.on(event, ({ sessionId }) => refresh(sessionId));
  return refresh(coddy.sessions.current());
}
