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

test("Project Desk switches folders, pages chats and scopes file previews", async () => {
  const { activate } = await load("project-desk");
  const slots = new Map(),
    events = new Map(),
    tabs = new Map();
  let selected, opened;
  const sessions = Array.from({ length: 82 }, (_, i) => ({
    title: "Conversation " + i,
    id: "s" + i,
    cwd: "/repo/" + i,
    workspaceTab: "project-desk/chat",
    pinned: i === 1,
    tags: [],
    updatedAt: "2026-01-02T03:04:05Z",
  }));
  await activate({
    signal: new AbortController().signal,
    i18n: { locale: () => "en", onChange() {} },
    ui: {
      registerSlot(spec) {
        slots.set(spec.id, spec);
        return { update: (changes) => Object.assign(spec, changes) };
      },
    },
    workspace: {
      current: async () => ({ path: "/repo/0" }),
      listRecent: async () => [{ path: "/empty" }],
      pickFolder: async () => null,
    },
    sessions: {
      list: async ({ offset, limit }) => sessions.slice(offset, offset + limit),
    },
    tabs: {
      current: () => selected,
      register(spec) {
        assert.ok(!tabs.has(spec.id));
        const key = "project-desk/" + spec.id;
        const handle = {
          ...spec,
          key,
          remove() {
            tabs.delete(spec.id);
          },
          async newSession() {
            selected = handle;
            opened = null;
          },
          async openSession(id) {
            selected = handle;
            opened = id;
          },
        };
        tabs.set(spec.id, handle);
        return handle;
      },
    },
    events: { on: (name, fn) => events.set(name, fn) },
  });
  assert.deepEqual(tabs.get("chat").tools, []);
  assert.equal(tabs.get("code").tools, undefined);
  const ctx = {
    workspace: "/repo/0",
    sessionId: "s0",
    changes: [{ path: "a.js", additions: 3, deletions: 1, status: "modified" }],
  };
  const left = () => slots.get("projects").view(ctx);
  const right = () => slots.get("details").view(ctx);
  const pick = (items, label) => items.find((item) => item.label === label);
  const group = (name) => left().find((item) => item.title === name);
  assert.equal(group("Pinned").items[0].label, "Conversation 1");
  await group("2").items[0].action();
  assert.equal(opened, "s2");
  assert.equal(selected.workspace, "/repo/2");
  assert.equal(tabs.get("code").workspace, "/repo/2");
  selected = tabs.get("code");
  await group("3").create.run();
  assert.equal(opened, null);
  assert.equal(selected.id, "code");
  assert.equal(selected.workspace, "/repo/3");
  await pick(left(), "Older conversations").action();
  assert.equal(group("81").items.length, 1);
  assert.equal(pick(left(), "Older conversations"), undefined);
  await pick(left(), "Newer conversations").action();
  assert.ok(group("1"));
  pick(left(), "Hide details").action();
  assert.deepEqual(right(), []);
  pick(left(), "Show details").action();
  pick(right(), "a.js").action();
  assert.equal(right().at(-1).type, "file");
  await events.get("tabChanged")({ sessionId: "s0" });
  assert.ok(!right().some((item) => item.type === "file"));
});
