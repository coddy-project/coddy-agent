import { afterEach, expect, test, vi } from "vitest";
import { postSubagentMessage } from "./subagentMessage";

afterEach(() => vi.unstubAllGlobals());

test("posts the text to the child's subagent-message route", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    status: 202,
    json: async () => ({
      status: "steered",
      session_id: "sess_child",
      task_id: "bg_7",
    }),
  }));
  vi.stubGlobal("fetch", fetchMock);
  const out = await postSubagentMessage(" sess_child ", "check the flag");
  expect(fetchMock).toHaveBeenCalledTimes(1);
  const [url, init] = fetchMock.mock.calls[0] as unknown as [
    string,
    RequestInit,
  ];
  expect(url).toBe("/coddy/sessions/sess_child/subagent-message");
  expect(init.method).toBe("POST");
  expect(init.headers).toMatchObject({
    "X-Coddy-Session-ID": "sess_child",
  });
  expect(JSON.parse(String(init.body))).toEqual({ text: "check the flag" });
  expect(out).toMatchObject({ status: "steered", task_id: "bg_7" });
});

test("a resumed child answers with its new task id", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      status: 202,
      json: async () => ({
        status: "resumed",
        session_id: "sess_child",
        task_id: "bg_9",
      }),
    })),
  );
  await expect(
    postSubagentMessage("sess_child", "go on"),
  ).resolves.toMatchObject({ status: "resumed", task_id: "bg_9" });
});

test("a refusal throws the server's own message", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: false,
      status: 409,
      json: async () => ({
        error: { message: "not a steerable subagent run" },
      }),
    })),
  );
  await expect(postSubagentMessage("sess_child", "hi")).rejects.toThrow(
    "not a steerable subagent run",
  );
});

test("a refusal without a readable body throws the status", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: false,
      status: 503,
      json: async () => {
        throw new SyntaxError("bad gateway page");
      },
    })),
  );
  await expect(postSubagentMessage("sess_child", "hi")).rejects.toThrow(
    "HTTP 503",
  );
});

test("a 2xx with an unreadable body still counts as sent", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      status: 204,
      json: async () => {
        throw new SyntaxError("empty body");
      },
    })),
  );
  await expect(postSubagentMessage("sess_child", "hi")).resolves.toBeTruthy();
});

test("posts attachment bytes as base64 without a data URL", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({ status: "steered" }),
  }));
  vi.stubGlobal("fetch", fetchMock);
  await postSubagentMessage("child", "", [
    new File(["hello"], "отчёт (final).txt", { type: "text/plain" }),
    new File(["<svg/>"], "diagram.svg"),
  ]);
  const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
  expect(JSON.parse(String(init.body))).toEqual({
    text: "",
    attachments: [
      { name: "отчёт (final).txt", mimeType: "text/plain", data: "aGVsbG8=" },
      { name: "diagram.svg", mimeType: "image/svg+xml", data: "PHN2Zy8+" },
    ],
  });
});
