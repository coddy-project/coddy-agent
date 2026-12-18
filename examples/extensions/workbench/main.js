// No framework, HTML, stylesheet or host selectors. Zip this file and manifest.json.
export function activate(coddy) {
  const labels = {
    Projects: "Проекты",
    Workspace: "Рабочая папка",
    Changes: "Изменения",
    Preview: "Просмотр",
    Activity: "Активность",
    Welcome: "Начало работы",
    "Working copy": "Рабочая копия",
    "New session": "Новый чат",
    "Search history": "Поиск по истории",
    "Choose project": "Выбрать проект",
    Refresh: "Обновить",
    Settings: "Настройки",
    Files: "Файлы",
    Terminal: "Терминал",
    "Background tasks": "Фоновые задачи",
    "Running tasks": "Запущенные задачи",
    "Review edits": "Проверить правки",
    "Review working copy": "Проверить изменения",
    Pinned: "Закреплённые",
    Running: "В работе",
    Other: "Другие",
    "History unavailable": "История недоступна",
    "No changed files": "Нет изменённых файлов",
    "Choose a folder": "Выбрать папку",
    "What are we working on?": "Над чем поработаем?",
  };
  const t = (name) =>
    coddy.i18n.locale() === "ru" && Object.hasOwn(labels, name)
      ? labels[name]
      : name;
  const titles = new Map();
  const add = (id, slot, title, view, width) => {
    const handle = coddy.ui.registerSlot({
      id,
      slot,
      title: t(title),
      view,
      width,
    });
    titles.set(handle, title);
    return handle;
  };
  coddy.i18n.onChange(() => {
    for (const [handle, title] of titles) handle.update({ title: t(title) });
  });
  const button = (label, action, detail) => ({
    type: "button",
    label: t(label),
    action,
    detail,
  });
  const basename = (path) => path.split(/[\\/]/).filter(Boolean).pop() || path;
  const caption = (text) => ({ type: "text", text, tone: "muted" });
  let recent = [];
  let failed = false;
  let generation = 0;
  async function refresh() {
    const current = ++generation;
    try {
      const next = await coddy.sessions.list({
        limit: 100,
        archive: "exclude",
      });
      if (current !== generation) return;
      recent = next;
      failed = false;
    } catch {
      if (current !== generation) return;
      failed = true;
    }
    if (!coddy.signal.aborted) projects.update({ view: projectList });
  }
  function projectList(ctx) {
    const groups = new Map();
    for (const row of recent) {
      const label = row.pinned ? t("Pinned") : row.cwd;
      if (!groups.has(label)) groups.set(label, []);
      groups.get(label).push({
        ...button(
          row.title || row.id,
          { session: row.id },
          row.turnActive ? t("Running") : "",
        ),
        active: ctx.sessionId === row.id,
      });
    }
    return [
      button("New session", "newChat", "+"),
      button("Search history", "history"),
      button("Choose project", async () => {
        const path = await coddy.workspace.pickFolder();
        if (path) await coddy.workspace.open(path);
      }),
      button("Refresh", refresh),
      ...(failed ? [caption(t("History unavailable"))] : []),
      ...Array.from(groups, ([path, items]) => ({
        type: "group",
        title: basename(path) || t("Other"),
        items,
      })),
      button("Settings", "settings"),
    ];
  }
  const projects = add(
    "projects",
    "workspace.left",
    "Projects",
    projectList,
    256,
  );
  void refresh();
  add("welcome", "home.welcome", "Welcome", () => [
    { type: "text", tone: "heading", text: t("What are we working on?") },
  ]);
  add("workspace", "workspace.right", "Workspace", (ctx) => [
    {
      type: "text",
      tone: "heading",
      text: basename(ctx.workspace) || t("Choose a folder"),
    },
    caption(ctx.branch || ctx.workspace),
    button("Files", "files"),
    button("Terminal", "terminal"),
    button("Background tasks", "tasks", String(ctx.runningTasks)),
    button("Changes", { tab: "review" }, String(ctx.changes.length)),
  ]);
  add("review", "workspace.right", "Changes", (ctx) => [
    button("Review edits", "edits"),
    ...ctx.changes.map((f) => ({
      ...button(
        f.path,
        {
          tab: "preview",
          prepare: () =>
            preview.update({ view: fileView(ctx.sessionId, f.path) }),
        },
        "+" + f.additions + " / -" + f.deletions,
      ),
      disabled: f.status === "deleted",
    })),
    ...(ctx.changes.length ? [] : [caption(t("No changed files"))]),
  ]);
  const fileView = (id, path) => (ctx) =>
    ctx.sessionId === id && ctx.sessionId
      ? [caption(path), { type: "file", path }]
      : [];
  const preview = add("preview", "workspace.right", "Preview", () => [], 490);
  add("activity", "composer.before", "Activity", (ctx) =>
    ctx.runningTasks
      ? [button("Running tasks", "tasks", String(ctx.runningTasks))]
      : [],
  );
  add("summary", "chat.after", "Working copy", (ctx) =>
    ctx.changes.length
      ? [button("Review working copy", "edits", String(ctx.changes.length))]
      : [],
  );
}
