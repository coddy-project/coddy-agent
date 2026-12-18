// No activation-order dependency. Resolve the optional provider again on each send.
export async function activate(coddy) {
  const ru = coddy.i18n.locale() === "ru";
  const provider = () =>
    coddy.namespaces.get("foxxycode", { owner: "foxxycode-api" });
  const workspace = provider()?.workspace ?? coddy.workspace;
  const { path } = await workspace.current();
  const tab = coddy.tabs.register({
    id: "review",
    title: "Review",
    workspace: path,
    tools: ["read", "glob", "grep", "print_tree"],
  });

  function view() {
    if (coddy.tabs.current()?.key !== tab.key) return [];
    return [
      {
        type: "button",
        label: ru ? "Новая проверка" : "New review",
        action: () => tab.newSession(),
      },
      {
        type: "button",
        label: ru ? "Последняя проверка" : "Latest review",
        async action() {
          const [latest] = await tab.listSessions({
            limit: 1,
            archive: "exclude",
          });
          if (latest) await tab.openSession(latest.id);
        },
      },
      {
        type: "button",
        label: ru ? "Добавить #review" : "Add #review",
        action() {
          const draft = coddy.composer.getText();
          if (!/^#review(?:\s|$)/.test(draft))
            coddy.composer.setText("#review " + draft);
        },
      },
    ];
  }
  const bar = coddy.ui.registerSlot({
    id: "actions",
    slot: "composer.before",
    title: "Review",
    view,
  });
  coddy.tabs.onDidChange(() => bar.update({ view }));

  // A background send may belong to a different session than the visible tab.
  coddy.composer.beforeSubmit(
    async ({ text, workspace, signal, attachContext }) => {
      if (workspace !== path || !/^#review(?:\s|$)/.test(text)) return;
      const api = provider();
      const digest = api && (await api.crypto.sha256(text));
      signal.throwIfAborted();
      const checklist =
        "Review for regressions and missing tests. Cite file paths and lines. Do not edit files.";
      attachContext(
        digest ? checklist + "\nReview request SHA-256: " + digest : checklist,
      );
    },
  );
}
