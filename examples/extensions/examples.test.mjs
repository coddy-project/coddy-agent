import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

async function load(id) {
  const file = new URL("./" + id + "/main.js", import.meta.url);
  return import(
    "data:text/javascript;base64," + (await readFile(file)).toString("base64")
  );
}

test("Review scopes a checklist to a marked send, even with no provider", async () => {
  const { activate } = await load("review-desk");
  let capture,
    api,
    draft = "check",
    opened,
    slot;
  const coddy = {
    i18n: { locale: () => "en" },
    namespaces: {
      get(name, { owner }) {
        assert.equal(name, "foxxycode");
        assert.equal(owner, "foxxycode-api");
        return api;
      },
    },
    workspace: { current: async () => ({ path: "/repo" }) },
    tabs: {
      register(spec) {
        assert.equal(spec.workspace, "/repo");
        assert.deepEqual(spec.tools, ["read", "glob", "grep", "print_tree"]);
        return {
          key: "review-desk/review",
          listSessions: async () => [{ id: "latest" }],
          openSession: async (id) => {
            opened = id;
          },
        };
      },
      current: () => ({ key: "review-desk/review" }),
      onDidChange() {},
    },
    composer: {
      getText: () => draft,
      setText: (text) => {
        draft = text;
      },
      beforeSubmit: (fn) => {
        capture = fn;
      },
    },
    ui: {
      registerSlot: (spec) => {
        slot = spec;
      },
    },
  };
  await activate(coddy);
  const [, latest, mark] = slot.view();
  await latest.action();
  assert.equal(opened, "latest");
  mark.action();
  mark.action();
  assert.equal(draft, "#review check");
  const contexts = [];
  const send = (text, workspace, signal = new AbortController().signal) =>
    capture({
      text,
      workspace,
      signal,
      attachContext: (s) => contexts.push(s),
    });
  await send(draft, "/other");
  await send("#reviewer", "/repo");
  assert.equal(contexts.length, 0);
  await send(draft, "/repo");
  assert.match(contexts[0], /missing tests/);
  api = { crypto: { sha256: async (text) => text + " digest" } };
  await send(draft, "/repo");
  assert.match(contexts[1], /#review check digest/);
  await assert.rejects(send(draft, "/repo", AbortSignal.abort()));
  assert.equal(contexts.length, 2);
});

test("Editor Review forwards native decisions and only offers undo for saved edits", async (t) => {
  const { activate } = await load("editor-review");
  await activate({}); // No editor installed.
  let adapter,
    undo,
    version = 1,
    text = "before";
  const host = {
    workspace: "/repo",
    snapshot: async () => ({ text, version, dirty: false, exists: true }),
    review: async () => "reject",
    async compareAndSave(edit) {
      assert.equal(edit.path, "/repo/file");
      assert.equal(edit.undoGroup, "s/t");
      if (edit.expectedVersion !== version) throw new Error("conflict");
      text = edit.text;
      version++;
    },
    async undo(workspace, group) {
      assert.equal(workspace, "/repo");
      assert.equal(group, "s/t");
      text = "before";
      version++;
    },
  };
  globalThis.coddyExampleEditor = host;
  t.after(() => {
    delete globalThis.coddyExampleEditor;
  });
  await activate({
    workspace: { bind: async (path) => assert.equal(path, "/repo") },
    ide: {
      registerEditor(id, impl) {
        assert.equal(id, "native");
        adapter = impl;
        return { undo: impl.undo };
      },
    },
    i18n: { locale: () => "en" },
    ui: {
      registerMenuItem: (item) => {
        undo = item.onSelect;
      },
    },
  });
  const edit = {
    workspace: "/repo",
    preview: { path: "/repo/file", after: "after" },
    expectedVersion: 1,
    undoGroup: "s/t",
    deadline: Date.now() + 60000,
    signal: new AbortController().signal,
  };
  assert.equal(await adapter.showDiff(edit), "reject");
  await assert.rejects(adapter.applyEdit({ ...edit, deadline: 0 }));
  await assert.rejects(
    adapter.applyEdit({ ...edit, expectedVersion: 0 }),
    /conflict/,
  );
  await undo();
  assert.equal(version, 1);
  host.review = async () => "accept";
  assert.equal(await adapter.showDiff(edit), "accept");
  await adapter.applyEdit(edit);
  assert.equal((await adapter.readDocument("/repo/file")).text, "after");
  await undo();
  await undo();
  assert.equal(text, "before");
  assert.equal(version, 3);
});
