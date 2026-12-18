// The embedding IDE owns the documents, native diff UI and undo stack.
export async function activate(coddy) {
  const host = globalThis.coddyExampleEditor;
  if (!host) return;
  const workspace = host.workspace;
  await coddy.workspace.bind(workspace);
  const groups = [];
  const registration = coddy.ide.registerEditor("native", {
    workspace,
    readDocument: (path) => host.snapshot(workspace, path),
    showDiff: (edit) => host.review(edit),
    async applyEdit(edit) {
      edit.signal.throwIfAborted();
      if (
        workspace !== host.workspace ||
        workspace !== edit.workspace ||
        Date.now() >= edit.deadline
      )
        throw new Error("Workspace changed or review expired");
      // The IDE must repeat these checks and compare the version inside its write transaction.
      await host.compareAndSave({
        workspace,
        path: edit.preview.path,
        text: edit.preview.after,
        expectedVersion: edit.expectedVersion,
        undoGroup: edit.undoGroup,
        signal: edit.signal,
        deadline: edit.deadline,
      });
      groups.push(edit.undoGroup);
    },
    undo: (group) => host.undo(workspace, group),
  });

  let undoing = false;
  coddy.ui.registerMenuItem({
    id: "undo",
    title:
      coddy.i18n.locale() === "ru"
        ? "Отменить правку Coddy"
        : "Undo Coddy edit",
    async onSelect() {
      const group = groups.at(-1);
      if (!group || undoing || host.workspace !== workspace) return;
      undoing = true;
      try {
        await registration.undo(group);
        groups.splice(groups.lastIndexOf(group), 1);
      } finally {
        undoing = false;
      }
    },
  });
  return registration.remove;
}
