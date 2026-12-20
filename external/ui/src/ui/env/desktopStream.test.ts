import { afterEach, expect, it, vi } from "vitest";
import { installRemoteFetchShim } from "./remoteEnv";

class Socket extends EventTarget {
  static current: Socket;
  binaryType = "";
  send = vi.fn();
  close = vi.fn();
  constructor(public url: string) {
    super();
    Socket.current = this;
  }
  message(data: unknown) {
    this.dispatchEvent(new MessageEvent("message", { data }));
  }
}
const original = vi.fn(async () => new Response("ordinary"));
function install(desktop = true) {
  vi.stubGlobal("WebSocket", Socket);
  vi.stubGlobal("fetch", original);
  const frame = document.createElement("iframe");
  document.body.id = "coddy-desktop-frames";
  document.body.append(frame);
  vi.stubGlobal("frameElement", desktop ? frame : null);
  installRemoteFetchShim();
}
afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  document.body.replaceChildren();
  document.body.removeAttribute("id");
  Reflect.deleteProperty(window, "__coddyFetchShimmed");
});
const post = {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: '{"stream":true,"input":"проверка"}',
};
it("leaves non-desktop and unrelated traffic on fetch", async () => {
  install(false);
  await fetch("/v1/responses", post);
  expect(original).toHaveBeenCalledOnce();
});
it("delivers admission before the last byte, preserving the session and UTF-8 byte length", async () => {
  install();
  await fetch("/coddy/sessions");
  expect(original).toHaveBeenCalledOnce();
  const pending = fetch("/v1/responses", post);
  const ws = Socket.current;
  expect(ws.url).toMatch(/\/desktop\/stream$/);
  ws.dispatchEvent(new Event("open"));
  expect(JSON.parse(ws.send.mock.calls[0]![0])).toMatchObject({
    kind: "turn",
    size: new TextEncoder().encode(post.body).length,
  });
  ws.message('{"status":200,"session":"sess_abc","type":"text/event-stream"}');
  const res = await pending;
  expect(res.headers.get("X-Coddy-Session-ID")).toBe("sess_abc");
  const reader = res.body!.getReader();
  ws.message(new TextEncoder().encode("first").buffer);
  expect(new TextDecoder().decode((await reader.read()).value)).toBe("first");
  ws.message("end");
  expect((await reader.read()).done).toBe(true);
});
it("resumes a relay with its cursor and stops on abort", async () => {
  install();
  const ctl = new AbortController();
  const pending = fetch(
    "/coddy/sessions/sess_chat/composer-stream?since_rev=14",
    { headers: { "Last-Event-ID": "7" }, signal: ctl.signal },
  );
  const ws = Socket.current;
  ws.dispatchEvent(new Event("open"));
  expect(JSON.parse(ws.send.mock.calls[0]![0])).toMatchObject({
    kind: "relay",
    session: "sess_chat",
    since: "14",
    last: "7",
  });
  ws.message('{"status":200}');
  const res = await pending;
  ctl.abort();
  await expect(res.text()).rejects.toMatchObject({ name: "AbortError" });
  expect(ws.close).toHaveBeenCalled();
});
it("never retries a turn after sending it, even when admission was lost", async () => {
  install();
  const pending = fetch("/v1/responses", post);
  const ws = Socket.current;
  ws.dispatchEvent(new Event("open"));
  ws.dispatchEvent(new Event("close"));
  await expect(pending).rejects.toThrow();
  expect(original).not.toHaveBeenCalled();
});
it("keeps blocking extension calls, invalid JSON and other content types on HTTP", async () => {
  install();
  for (const init of [
    { ...post, body: '{"input":"send"}' },
    { ...post, body: '{"stream":false}' },
    { ...post, body: "{" },
    { ...post, headers: { "Content-Type": "text/plain" } },
  ]) {
    const pending = fetch("/v1/responses", init);
    expect(original).toHaveBeenLastCalledWith("/v1/responses", init);
    expect(await (await pending).text()).toBe("ordinary");
  }
});
