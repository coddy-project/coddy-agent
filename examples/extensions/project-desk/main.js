// Coddy renders the transcript, composer and both panels. No host markup is assumed.
export async function activate(coddy) {
  const t = (en, ru) => (coddy.i18n.locale() === "ru" ? ru : en);
  const name = (path) => path.split(/[\\/]/).filter(Boolean).pop() || path;
  const button = (label, icon, action, detail, active) => ({
    type: "button",
    label,
    icon,
    action,
    detail,
    active,
  });
  const heading = (text) => ({ type: "text", text, tone: "heading" });
  const muted = (text) => ({ type: "text", text, tone: "muted" });
  const pageSize = 80;
  let rows = [],
    recent = [],
    offset = 0,
    hasMore = false,
    pending = false,
    failed = false;
  let showDetails = true,
    preview,
    project,
    tabs;
  let navigation;
  function hideNavigation() {
    return coddy.ui.configureNavigation({
      hideRail: true,
      hideDefaultTab: true,
    });
  }
  const closed = () => coddy.signal.aborted;
  const mode = () =>
    coddy.tabs.current()?.key === tabs.code.key ? "code" : "chat";

  function bind(path) {
    if (path === project) return;
    if (!/^(?:\/|[a-z]:[\\/]|\\\\)/i.test(path))
      throw new Error("Expected an absolute workspace");
    tabs?.code.remove();
    tabs?.chat.remove();
    project = path;
    // Code inherits the server's allowed tools. Chat advertises none.
    tabs = {
      code: coddy.tabs.register({ id: "code", title: "Code", workspace: path }),
      chat: coddy.tabs.register({
        id: "chat",
        title: "Chat",
        workspace: path,
        tools: [],
      }),
    };
  }
  bind((await coddy.workspace.current()).path);

  function redraw() {
    if (closed()) return;
    left.update({
      view: projects,
      title: t("Projects", "Проекты"),
      search: search(),
    });
    right.update({ view: details, title: t("Details", "Сведения") });
  }
  let loadId = 0;
  async function load(start = 0) {
    const id = ++loadId;
    pending = true;
    try {
      const [sessions, folders] = await Promise.all([
        coddy.sessions.list({
          archive: "exclude",
          offset: start,
          limit: pageSize + 1,
        }),
        coddy.workspace.listRecent(),
      ]);
      if (id !== loadId || closed()) return;
      hasMore = sessions.length > pageSize;
      rows = sessions.slice(0, pageSize);
      recent = folders;
      offset = start;
      failed = false;
    } catch {
      if (id === loadId) failed = true;
    } finally {
      if (id === loadId) {
        pending = false;
        redraw();
      }
    }
  }

  let unavailable = false;
  async function navigate(path, target = mode(), sessionId) {
    const previous = project;
    const old = coddy.tabs.current();
    unavailable = false;
    let handle;
    try {
      bind(path);
      handle = tabs[target];
      if (sessionId) await handle.openSession(sessionId);
      else await handle.newSession();
    } catch {
      if (closed() || (handle && handle !== tabs[target])) return;
      bind(previous);
      unavailable = true;
      if (old && old.key === tabs[old.id]?.key) await tabs[old.id].activate();
    } finally {
      redraw();
    }
  }
  async function choose() {
    const folder = await coddy.workspace.pickFolder();
    if (folder) await navigate(folder);
  }

  function thread(row, current) {
    const own =
      row.workspaceTab === tabs.code.key
        ? "code"
        : row.workspaceTab === tabs.chat.key
          ? "chat"
          : null;
    const date = new Date(row.updatedAt);
    const stamp = Number.isFinite(date.getTime())
      ? date.toLocaleDateString(t("en-US", "ru-RU"), {
          month: "short",
          day: "numeric",
        })
      : "";
    const status =
      row.permissionPending || row.questionPending
        ? t("Waiting", "Ждёт")
        : row.turnActive
          ? t("Running", "В работе")
          : stamp;
    return button(
      row.title || row.id,
      own ?? "chat",
      own && row.cwd
        ? () => navigate(row.cwd, own, row.id)
        : { session: row.id },
      status,
      row.id === current,
    );
  }
  function search() {
    return {
      placeholder: t("Search projects and chats", "Поиск проектов и чатов"),
      empty: t("No matches on this page", "На этой странице ничего не найдено"),
    };
  }
  function projects(ctx) {
    const current = ctx.workspace || project;
    const groups = new Map([[current, []]]);
    for (const row of rows) {
      if (!groups.has(row.cwd)) groups.set(row.cwd, []);
      groups.get(row.cwd).push(row);
    }
    for (const { path } of recent.slice(0, 20)) {
      if (path && !groups.has(path)) groups.set(path, []);
    }
    const names = new Set(),
      duplicates = new Set();
    for (const path of groups.keys()) {
      if (names.has(name(path))) duplicates.add(name(path));
      names.add(name(path));
    }
    const pins = rows.filter((s) => s.pinned);
    const items = [
      button(t("New conversation", "Новый диалог"), "plus", () =>
        navigate(current),
      ),
      button(t("Open folder", "Открыть папку"), "folder", choose),
      button(
        showDetails
          ? t("Hide details", "Скрыть сведения")
          : t("Show details", "Показать сведения"),
        "panel",
        () => {
          showDetails = !showDetails;
          redraw();
        },
      ),
    ];
    if (unavailable)
      items.push(
        muted(
          t(
            "Cannot open this folder or chat",
            "Не удалось открыть папку или чат",
          ),
        ),
      );
    if (failed)
      items.push(
        muted(t("Could not load history", "Не удалось загрузить историю")),
      );
    if (pins.length)
      items.push({
        type: "group",
        title: t("Pinned", "Закреплённые"),
        icon: "pin",
        items: pins.map((row) => thread(row, ctx.sessionId)),
      });
    items.push(heading(t("Projects", "Проекты")));
    for (const [path, sessions] of groups) {
      const title = duplicates.has(name(path)) ? path : name(path);
      const children = sessions.map((s) => thread(s, ctx.sessionId));
      if (!path) {
        items.push({
          type: "group",
          title: t("Other chats", "Другие чаты"),
          items: children,
        });
      } else if (!children.length) {
        items.push(
          button(title, "folder", () => navigate(path), "+", path === current),
        );
      } else {
        items.push({
          type: "group",
          title,
          icon: "folder",
          items: children,
          create: {
            label: t("New conversation in ", "Новый диалог в ") + path,
            run: () => navigate(path),
          },
        });
      }
    }
    if (offset > 0)
      items.push(
        button(t("Newer conversations", "Новые диалоги"), "history", () =>
          load(offset - pageSize),
        ),
      );
    if (hasMore)
      items.push(
        button(t("Older conversations", "Старые диалоги"), "history", () =>
          load(offset + pageSize),
        ),
      );
    items.push(button(t("All history", "История"), "history", "history"), {
      ...button(t("Refresh", "Обновить"), "refresh", () => load(offset)),
      disabled: pending,
    });
    items.push(
      button(t("Settings", "Настройки"), "settings", "settings"),
      button(
        navigation
          ? t("Show Coddy navigation", "Показать навигацию Coddy")
          : t("Hide Coddy navigation", "Скрыть навигацию Coddy"),
        "panel",
        () => {
          if (navigation) {
            navigation.remove();
            navigation = undefined;
          } else navigation = hideNavigation();
          redraw();
        },
      ),
    );
    return items;
  }
  function details(ctx) {
    if (!showDetails) return [];
    const path = ctx.workspace || project;
    const items = [heading(name(path)), muted(ctx.branch || path)];
    if (!ctx.sessionId)
      return [
        ...items,
        muted(
          t(
            "Start a conversation to see files and tasks.",
            "Начните диалог, чтобы увидеть файлы и задачи.",
          ),
        ),
      ];
    if (
      preview?.session === ctx.sessionId &&
      ctx.changes.some((f) => f.path === preview.path && f.status !== "deleted")
    ) {
      return [
        button(t("Back to details", "К сведениям"), "close", () => {
          preview = undefined;
          redraw();
        }),
        heading(preview.path),
        { type: "file", path: preview.path },
      ];
    }
    items.push(
      button(t("Files", "Файлы"), "folder", "files"),
      button(t("Terminal", "Терминал"), "terminal", "terminal"),
      button(
        t("Background tasks", "Фоновые задачи"),
        "tasks",
        "tasks",
        String(ctx.runningTasks),
      ),
      button(
        t("Review changes", "Посмотреть изменения"),
        "changes",
        "edits",
        String(ctx.changes.length),
      ),
    );
    const session = rows.find((row) => row.id === ctx.sessionId);
    const fields = [];
    if (ctx.branch) fields.push(muted(path));
    const updated = Date.parse(session?.updatedAt);
    if (Number.isFinite(updated))
      fields.push(
        muted(
          t("Updated ", "Обновлено ") +
            new Date(updated).toLocaleString(t("en-US", "ru-RU"), {
              dateStyle: "medium",
              timeStyle: "short",
            }),
        ),
      );
    if (session?.tags.length) fields.push(muted(session.tags.join(" · ")));
    fields.push(muted("ID · " + ctx.sessionId));
    items.push({
      type: "group",
      title: t("Session info", "О сеансе"),
      collapsed: true,
      items: fields,
    });
    if (ctx.changes.length)
      items.push(heading(t("Changed files", "Изменённые файлы")));
    for (const file of ctx.changes.slice(0, 100)) {
      items.push({
        ...button(
          file.path,
          "file",
          () => {
            preview = { session: ctx.sessionId, path: file.path };
            redraw();
          },
          "+" + file.additions + " −" + file.deletions,
        ),
        disabled:
          file.status === "deleted" ||
          /^(?:\/|[a-z]:)|\\|(^|\/)\.\.(\/|$)/i.test(file.path),
      });
    }
    return items;
  }

  const left = coddy.ui.registerSlot({
    id: "projects",
    slot: "workspace.left",
    width: 290,
    title: t("Projects", "Проекты"),
    search: search(),
    view: projects,
  });
  const right = coddy.ui.registerSlot({
    id: "details",
    slot: "workspace.right",
    width: 272,
    title: t("Details", "Сведения"),
    view: details,
  });
  navigation = hideNavigation();
  coddy.i18n.onChange(redraw);
  coddy.events.on("turnEnded", () => load());
  coddy.events.on("focusChanged", ({ focused }) => {
    if (focused) void load(offset);
  });
  coddy.events.on("tabChanged", async ({ sessionId }) => {
    preview = undefined;
    if (!sessionId) return;
    const known = rows.find((r) => r.id === sessionId);
    if (known?.cwd) bind(known.cwd);
    else {
      await load();
      if (closed() || coddy.sessions.current() !== sessionId) return;
      const session = rows.find((row) => row.id === sessionId);
      if (session?.cwd) bind(session.cwd);
    }
  });
  await load();
}
