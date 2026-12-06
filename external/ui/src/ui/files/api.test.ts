import { afterEach, expect, test, vi } from "vitest";
import { getEnv, setEnv } from "../env/remoteEnv";
import { mediaUrl, relativeFilePath, rereadTree } from "./api";
const original = getEnv();
afterEach(() => {
  setEnv(original);
  vi.unstubAllGlobals();
});

test("native media URLs keep a remote path prefix and use a path-bound token", async () => {
  setEnv({
    mode: "remote",
    baseUrl: "https://remote.example/node/alpha",
    token: "bearer-secret",
  });
  const fetcher = vi.fn(
    async () =>
      new Response(JSON.stringify({ token: "signed-capability" }), {
        status: 200,
      }),
  );
  vi.stubGlobal("fetch", fetcher);
  const url = await mediaUrl("sess_1", "clips/a.mp4", true);
  expect(url).toContain(
    "https://remote.example/node/alpha/coddy/sessions/sess_1/workspace/raw",
  );
  expect(url).toContain("access_token=signed-capability");
  expect(url).not.toContain("bearer-secret");
  const request = fetcher.mock.calls[0] as unknown as [string, RequestInit];
  expect(new Headers(request[1].headers).get("Authorization")).toBe(
    "Bearer bearer-secret",
  );
});
test("Markdown links normalize parents without escaping the workspace", () => {
  expect(relativeFilePath("../images/plot.png", "docs/readme.md")).toBe(
    "images/plot.png",
  );
  expect(relativeFilePath("../../outside", "docs/readme.md")).toBeNull();
  expect(relativeFilePath("C:\\project\\src\\a.go", "", "C:\\project")).toBe(
    "src/a.go",
  );
});

// A server that says there is more and gives nothing more must not hold the
// refresh of a folder forever.
test("reading a folder again stops when a page brings nothing new", async () => {
  let calls = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => {
      calls += 1;
      return new Response(
        JSON.stringify({
          entries:
            calls === 1
              ? [
                  {
                    name: "a",
                    path_rel: "a",
                    kind: "file",
                    size_bytes: 1,
                    mod_time: "",
                  },
                ]
              : [],
          has_more: true,
          next_cursor: "f/a",
        }),
      );
    }),
  );
  const page = await rereadTree("sess_1", "", 500, false);
  expect(page.entries.map((e) => e.name)).toEqual(["a"]);
  expect(calls).toBeLessThanOrEqual(3);
});

test("readWholeTextExact asks for one pinned whole snapshot", async () => {
  const { readWholeTextExact } = await import("./api");
  const fetcher = vi.fn(
    async () =>
      new Response(
        JSON.stringify({
          content: "a\nb",
          charset: "utf-8",
          newline: "lf",
          bom: false,
          final_newline: false,
          line_count: 2,
          size_bytes: 3,
          mod_time: "2026-10-05T12:00:00Z",
          etag: '"w"',
          edit_etag: '"s"',
        }),
      ),
  );
  vi.stubGlobal("fetch", fetcher);
  const snap = await readWholeTextExact("sess_1", "notes/a.txt");
  expect(snap.edit_etag).toBe('"s"');
  expect(snap.content).toBe("a\nb");
  const url = String((fetcher.mock.calls[0] as unknown as [string])[0]);
  expect(url).toContain("whole=1");
  expect(url).toContain("path_rel=notes%2Fa.txt");
});

test("writeTextFile sends the precondition body to the same route with PUT", async () => {
  const { writeTextFile, writeTextFileBody } = await import("./api");
  const fetcher = vi.fn(
    async () =>
      new Response(
        JSON.stringify({
          object: "coddy.workspace_text",
          path_rel: "a.txt",
          edit_etag: '"next"',
          etag: '"w"',
          mod_time: "2026-10-05T12:00:00Z",
          size_bytes: 4,
          charset: "utf-8",
          newline: "crlf",
          bom: true,
          final_newline: true,
          unchanged: false,
        }),
      ),
  );
  vi.stubGlobal("fetch", fetcher);
  const body = writeTextFileBody("a.txt", "x\ny", {
    edit_etag: '"prev"',
    newline: "crlf",
    bom: true,
    final_newline: true,
  });
  const res = await writeTextFile("sess_1", body);
  expect(res.edit_etag).toBe('"next"');
  expect(res.object).toBe("coddy.workspace_text");
  const [url, init] = fetcher.mock.calls[0] as unknown as [string, RequestInit];
  expect(String(url)).toContain("/coddy/sessions/sess_1/workspace/text");
  expect(init.method).toBe("PUT");
  expect(JSON.parse(String(init.body))).toEqual({
    path_rel: "a.txt",
    content: "x\ny",
    edit_etag: '"prev"',
    newline: "crlf",
    bom: true,
    final_newline: true,
  });
});

test("a write surfaces the server's conflict status", async () => {
  const { writeTextFile, writeTextFileBody, HttpError } = await import("./api");
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(JSON.stringify({ error: { message: "conflict" } }), {
          status: 409,
        }),
    ),
  );
  const body = writeTextFileBody("a.txt", "x", {
    edit_etag: '"prev"',
    newline: "lf",
    bom: false,
    final_newline: false,
  });
  const err = await writeTextFile("sess_1", body).catch((e) => e);
  expect(err).toBeInstanceOf(HttpError);
  expect((err as InstanceType<typeof HttpError>).status).toBe(409);
});

test("keepalive preserves remote authorization and checks UTF-8 bytes", async () => {
  const { writeTextFileKeepalive } = await import("./api");
  setEnv({
    mode: "remote",
    baseUrl: "https://remote.example/node",
    token: "secret",
  });
  const fetcher = vi.fn(async () => new Response("{}"));
  vi.stubGlobal("fetch", fetcher);
  const body = {
    path_rel: "a",
    content: "hello",
    edit_etag: "tag",
    newline: "lf" as const,
    bom: false,
    final_newline: false,
  };
  expect(writeTextFileKeepalive("s", body)).toBe(true);
  const [url, init] = fetcher.mock.calls[0] as unknown as [string, RequestInit];
  expect(url).toContain("https://remote.example/node/");
  expect(new Headers(init.headers).get("Authorization")).toBe("Bearer secret");
  expect(init.keepalive).toBe(true);
  expect(
    writeTextFileKeepalive("s", { ...body, content: "世".repeat(21000) }),
  ).toBe(false);
  expect(fetcher).toHaveBeenCalledTimes(1);
});
