import { afterEach, expect, test, vi } from "vitest";
import {
  executeEdit,
  prepareSubmission,
  submissionAPI,
  type EditorAdapter,
  type EditorCall,
} from "./submission";

const owner = {
  id: "submission-test",
  api: 4,
  sha256: "sha",
  permissions: ["context.submit"],
};
const lives: AbortController[] = [];
const scope = () => {
  const life = new AbortController();
  lives.push(life);
  return life;
};

afterEach(() => {
  for (const life of lives.splice(0)) life.abort();
  vi.unstubAllGlobals();
});

test("beforeSubmit uses only handlers live in the pre-I/O snapshot", async () => {
  const first = scope();
  let resolveWorkspace!: (response: Response) => void;
  vi.stubGlobal(
    "fetch",
    vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          resolveWorkspace = resolve;
        }),
    ),
  );
  const revoked = vi.fn();
  const registration = submissionAPI(owner, first.signal).beforeSubmit(revoked);
  const pending = prepareSubmission("session", "first prompt", first.signal);

  registration.remove();
  const added = vi.fn();
  submissionAPI(
    { ...owner, id: "submission-test-added" },
    scope().signal,
  ).beforeSubmit(added);
  resolveWorkspace(Response.json({ path: "/repo" }));

  await expect(pending).rejects.toThrow(/revoked/i);
  expect(revoked).not.toHaveBeenCalled();
  expect(added).not.toHaveBeenCalled();
});

test("beforeSubmit rejects a handler revoked after it already ran", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ path: "/repo" }));
  const first = submissionAPI(owner, scope().signal);
  const second = submissionAPI(
    { ...owner, id: "submission-test-second" },
    scope().signal,
  );
  const removeFirst = first.beforeSubmit(() => {}).remove;
  second.beforeSubmit(() => removeFirst());

  await expect(
    prepareSubmission("session", "prompt", scope().signal),
  ).rejects.toThrow(/revoked/i);
});

test("editor reads reject oversized decoded and JSON-escaped output", async () => {
  const call: EditorCall = {
    session_id: "s",
    workspace: "/repo",
    tool_call_id: "t",
    tool: "read",
    arguments: {},
    deadline: Date.now() + 60000,
    preview: { path: "/repo/a", version: "hash", before: "", after: "" },
  };
  for (const output of ["a".repeat((1 << 20) + 1), "\n".repeat(1 << 20)]) {
    const adapter: EditorAdapter = {
      workspace: "/repo",
      readDocument: async () => ({
        text: "",
        version: "hash",
        dirty: false,
        exists: true,
      }),
      read: async () => output,
      showDiff: async () => "reject",
      applyEdit: async () => {},
      undo: async () => {},
    };
    const result = await executeEdit(adapter, call, scope().signal);
    expect(result).toMatchObject({
      status: "error",
      error: expect.stringMatching(/exceeds|too large|limit/i),
    });
  }
});
