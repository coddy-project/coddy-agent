export function activate(coddy) {
  const registration = coddy.namespaces.register("foxxycode", {
    "workspace.current": { alias: "coddy.workspace.current" },
    "workspace.listRecent": { alias: "coddy.workspace.listRecent" },
    "workspace.pickFolder": { alias: "coddy.workspace.pickFolder" },
    "workspace.relativize": { alias: "coddy.workspace.relativize" },
    "workspace.lastSession": { alias: "coddy.workspace.lastSession" },
    "workspace.open": { alias: "coddy.workspace.open" },
    "crypto.sha256": { wasm: "sha256" },
  });
  return registration.remove;
}
