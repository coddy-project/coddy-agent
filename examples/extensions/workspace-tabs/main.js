// The operator can preconfigure code and cowork under extension_values.workspace-tabs.
export async function activate(coddy) {
  const { path } = await coddy.workspace.current();
  const recent = await coddy.workspace.listRecent();
  const read = ["read", "glob", "grep", "print_tree", "question"];
  for (const [id, title, fallback, tools] of [
    ["code", "Code", path, [...read, "edit", "write", "apply_patch", "run_command"]],
    ["cowork", "Cowork", recent.find((row) => row.path !== path)?.path || path,
      [...read, "websearch", "coddy_docs_search", "coddy_docs_read"]],
  ]) {
    const register = (workspace) => coddy.tabs.register({ id, title, workspace, tools });
    let tab = register((await coddy.settings.get(id)) || fallback);
    coddy.ui.registerMenuItem({
      id: "folder-" + id,
      title: title + (coddy.i18n.locale() === "ru" ? " · Выбрать папку" : " · Choose folder"),
      async onSelect() {
        const folder = await coddy.workspace.pickFolder();
        if (!folder) return;
        await coddy.settings.set(id, folder);
        tab.remove();
        tab = register(folder);
        await tab.activate();
      },
    });
  }
}
