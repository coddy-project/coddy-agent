import { expect, test, vi } from "vitest";
import { extensionActions } from "./actions";

test("tools.call sends JSON arguments and decodes the result", async () => {
  const request = vi.fn(async () =>
    Response.json({ content: "file contents", is_error: false }),
  );
  const api = extensionActions(
    "demo",
    "package",
    new AbortController().signal,
    request,
  );
  const result = await api.tools.call({
    sessionId: "s1",
    name: "read",
    arguments: { path: "go.mod" },
  });
  expect(result).toEqual({ content: "file contents", isError: false });
  const [path, init] = request.mock.calls[0] as unknown as [
    string,
    RequestInit,
  ];
  expect(path).toBe("/coddy/extensions/demo/tools/call");
  expect(JSON.parse(String(init.body))).toMatchObject({
    sha256: "package",
    session_id: "s1",
    name: "read",
    arguments: { path: "go.mod" },
  });
});

test("questions.ask and answer use the extension-owned request id", async () => {
  const request = vi.fn(async (_path: string, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body)) as {
      payload?: { answers?: unknown };
    };
    return Response.json({ answers: body.payload?.answers ?? [["yes"]] });
  });
  const api = extensionActions(
    "demo",
    "package",
    new AbortController().signal,
    request,
  );
  const answers = await api.questions.ask({
    sessionId: "s1",
    questions: [{ question: "Continue?", options: [{ label: "Yes" }] }],
    timeoutMs: 1000,
  });
  expect(answers).toEqual([["yes"]]);
  await api.questions.answer({
    sessionId: "s1",
    requestId: "qext_1",
    answers: [["yes"]],
  });
  const [path, init] = request.mock.calls[1] as unknown as [
    string,
    RequestInit,
  ];
  expect(path).toBe("/coddy/extensions/demo/questions/answer");
  expect(JSON.parse(String(init.body))).toMatchObject({
    session_id: "s1",
    request_id: "qext_1",
    payload: { answers: [["yes"]] },
  });
});
