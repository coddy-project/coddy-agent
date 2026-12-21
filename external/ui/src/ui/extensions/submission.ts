import type { ExtensionEntry } from "./runtime";
import { snapshotPolicies } from "./contextPolicy";
import { boundWorkspace } from "./workspace";

type DocumentState = {
  text: string;
  version: string | number;
  dirty: boolean;
  exists: boolean;
};
type Preview = { path: string; before: string; after: string; version: string };
export type EditorCall = {
  workspace: string;
  session_id: string;
  tool_call_id: string;
  tool: "read" | "write" | "edit" | "apply_patch";
  arguments: Record<string, unknown>;
  preview: Preview;
  deadline: number;
};
type Edit = EditorCall & {
  expectedVersion: string | number;
  undoGroup: string;
  signal: AbortSignal;
};
export type EditorAdapter = {
  workspace: string;
  readDocument(path: string): Promise<DocumentState>;
  read?(call: EditorCall, signal: AbortSignal): Promise<string>;
  showDiff(edit: Edit): Promise<"accept" | "reject">;
  // The IDE must atomically compare expectedVersion, apply and save in one undo group.
  applyEdit(edit: Edit): Promise<void>;
  undo(group: string): Promise<void>;
};
type Capture = ReturnType<ReturnType<typeof snapshotPolicies>["bind"]> & {
  workspaceTab?: string;
  sessionId: string;
  workspace: string;
  text: string;
  signal: AbortSignal;
  attachContext(text: string): void;
};
type BeforeSubmit = (request: Capture) => void | Promise<void>;
type Owner = Pick<ExtensionEntry, "id" | "sha256" | "permissions" | "api">;
type Editor = {
  owner: Owner;
  executor: string;
  adapter: EditorAdapter;
  signal: AbortSignal;
};
const captures = new Set<{
  owner: Owner;
  fn: BeforeSubmit;
  signal: AbortSignal;
}>();
let editor: Editor | undefined;
const maxEditorOutputBytes = 1 << 20;
const maxEditorRequestBytes = 2 << 20;
const editorEnvelopeReserveBytes = 512;

export function submissionAPI(owner: Owner, signal: AbortSignal) {
  function requireScope(scope: string) {
    signal.throwIfAborted();
    if (owner.api < 4 || !owner.permissions?.includes(scope))
      throw new Error("Requires API 4 and " + scope);
  }
  return {
    beforeSubmit(fn: BeforeSubmit) {
      requireScope("context.submit");
      const row = { owner, fn, signal };
      captures.add(row);
      const remove = () => {
        captures.delete(row);
      };
      signal.addEventListener("abort", remove, { once: true });
      return { remove };
    },
    registerEditor(executor: string, adapter: EditorAdapter) {
      requireScope("tools.execute");
      if (editor || !adapter.workspace || !executor)
        throw new Error("Invalid or duplicate editor");
      const lifetime = new AbortController();
      const row = { owner, executor, adapter, signal: lifetime.signal };
      editor = row;
      const remove = () => {
        lifetime.abort();
        if (editor === row) editor = undefined;
      };
      signal.addEventListener("abort", remove, { once: true });
      return {
        remove,
        undo: (undoGroup: string) => {
          if (editor !== row) throw new Error("Editor detached");
          return adapter.undo(undoGroup);
        },
      };
    },
  };
}

export async function executeEdit(
  adapter: EditorAdapter,
  call: EditorCall,
  signal: AbortSignal,
) {
  const p = call.preview;
  const check = () => {
    signal.throwIfAborted();
    if (call.workspace !== adapter.workspace || Date.now() >= call.deadline)
      throw new Error("Expired or foreign editor operation");
  };
  let applying = false;
  try {
    check();
    if (call.tool === "read") {
      if (!adapter.read) return { status: "declined" };
      const output = await adapter.read(call, signal);
      if (new TextEncoder().encode(output).length > maxEditorOutputBytes)
        throw new Error("Editor output exceeds 1 MiB");
      const result = { status: "handled", version: p.version, output };
      if (
        new TextEncoder().encode(JSON.stringify(result)).length >
        maxEditorRequestBytes - editorEnvelopeReserveBytes
      )
        return {
          status: "error",
          error: "Editor response exceeds 2 MiB JSON limit",
        };
      return result;
    }
    const initial = await adapter.readDocument(p.path);
    const normalize = (text: string) =>
      text.replace(/^\uFEFF/, "").replace(/\r\n/g, "\n");
    const matches = (doc: DocumentState) =>
      !doc.dirty &&
      doc.exists === (p.version !== "missing") &&
      normalize(doc.text) === normalize(p.before);
    if (!matches(initial)) throw new Error("Unsaved or diverged document");
    const edit = {
      ...call,
      expectedVersion: initial.version,
      undoGroup: call.session_id + "/" + call.tool_call_id,
      signal,
    };
    check();
    if ((await adapter.showDiff(edit)) !== "accept")
      return { status: "rejected", error: "Edit rejected" };
    check();
    const current = await adapter.readDocument(p.path);
    if (!matches(current) || current.version !== initial.version)
      throw new Error("Document changed during review");
    check();
    applying = true;
    await adapter.applyEdit(edit);
    return {
      status: "handled",
      version: p.version,
      output: "Applied " + p.path,
    };
  } catch (error) {
    return {
      status: applying ? "unknown_outcome" : "error",
      error: String(error),
    };
  }
}

async function serveEditor(row: Editor, key: string, signal: AbortSignal) {
  const post = (body: object) =>
    fetch("/coddy/extensions/" + encodeURIComponent(row.owner.id) + "/editor", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      signal,
      body: JSON.stringify({ key, ...body }),
    });
  let connected = false;
  while (!signal.aborted && editor === row) {
    const response = await post({});
    if (response.status === 404 && !connected) {
      await new Promise((resolve) => setTimeout(resolve, 150));
      continue;
    }
    if (!response.ok) return;
    connected = true;
    if (response.status === 204) continue;
    const { call, nonce } = (await response.json()) as {
      call: EditorCall;
      nonce: string;
    };
    const timer = new AbortController();
    const timeout = setTimeout(
      () => timer.abort(),
      Math.max(0, call.deadline - Date.now()),
    );
    const result = await executeEdit(
      row.adapter,
      call,
      combineSignals(signal, timer.signal),
    ).finally(() => {
      clearTimeout(timeout);
      timer.abort();
    });
    if (!(await post({ nonce, result })).ok) return;
  }
}

// Each send owns its snapshot and private reply channel. Nothing is cached by session.
export async function prepareSubmission(
  sessionId: string,
  text: string,
  signal: AbortSignal,
) {
  const bound = boundWorkspace();
  const row = editor;
  const pending = [...captures];
  const policies = snapshotPolicies();
  if (!pending.length && !row && !bound && !policies.hasPolicies)
    return undefined;
  const res = await fetch("/coddy/workspace/context", {
    headers: { "X-Coddy-Session-ID": sessionId },
    signal,
  });
  if (!res.ok) throw new Error("Session workspace unavailable");
  const { path: workspace, workspaceTab } = (await res.json()) as {
    path: string;
    workspaceTab?: string;
  };
  if (!workspace || (bound && workspace !== bound))
    throw new Error("Workspace mismatch");
  const contexts: { id: string; sha256: string; text: string }[] = [];
  for (const item of pending) {
    if (!captures.has(item)) throw new Error("Submission handler revoked");
    const chunks: string[] = [];
    const combined = combineSignals(signal, item.signal);
    await item.fn({
      ...policies.bind(item.owner, combined),
      ...(workspaceTab ? { workspaceTab } : {}),
      sessionId,
      text,
      workspace,
      signal: combined,
      attachContext: (s) => chunks.push(s),
    });
    combined.throwIfAborted();
    if (chunks.length)
      contexts.push({
        id: item.owner.id,
        sha256: item.owner.sha256,
        text: chunks.join("\n"),
      });
  }
  for (const item of pending)
    if (!captures.has(item)) throw new Error("Submission handler revoked");
  const selected = policies.finish();
  const turn = {
    session_id: sessionId,
    workspace,
    contexts,
    ...(selected.length ? { policies: selected } : {}),
  };
  if (!row || row.adapter.workspace !== workspace) return turn;
  row.signal.throwIfAborted();
  signal.throwIfAborted();
  const key = Array.from(crypto.getRandomValues(new Uint8Array(32)), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
  const channel = combineSignals(signal, row.signal);
  void serveEditor(row, key, channel).catch((error) => {
    if (!channel.aborted) console.warn("Editor transport stopped", error);
  });
  return {
    ...turn,
    editor: {
      id: row.owner.id,
      sha256: row.owner.sha256,
      executor: row.executor,
      key,
    },
  };
}

// JCEF versions without AbortSignal.any still need immediate revocation.
function combineSignals(turn: AbortSignal, owner: AbortSignal) {
  const scope = new AbortController();
  const cancel = () => {
    scope.abort();
    turn.removeEventListener("abort", cancel);
    owner.removeEventListener("abort", cancel);
  };
  if (turn.aborted || owner.aborted) cancel();
  else {
    turn.addEventListener("abort", cancel);
    owner.addEventListener("abort", cancel);
  }
  return scope.signal;
}
