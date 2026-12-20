// A long response must not occupy one of the browser's six loopback HTTP
// connections. Keep the existing Response/SSE readers and Stop semantics.
export function desktopStream(
  path: string,
  init?: RequestInit,
): Promise<Response> | null {
  if (
    !window.frameElement?.closest("#coddy-desktop-frames") ||
    typeof WebSocket !== "function"
  )
    return null;
  const relay =
    /^\/coddy\/sessions\/([a-zA-Z0-9_-]+)\/composer-stream(?:\?since_rev=(\d+))?$/.exec(
      path,
    );
  const turn =
    path === "/v1/responses" &&
    init?.method === "POST" &&
    typeof init.body === "string"
      ? init.body
      : null;
  if (!turn && !(relay && (init?.method ?? "GET") === "GET")) return null;
  const headers = new Headers(init?.headers);
  const session = headers.get("X-Coddy-Session-ID") ?? "";
  if (
    (relay && session && session !== relay[1]) ||
    init?.credentials === "omit" ||
    [...headers.keys()].some(
      (k) =>
        !["x-coddy-session-id", "content-type", "last-event-id"].includes(k),
    )
  )
    return null;
  if (turn) {
    if (
      headers.get("content-type")?.split(";", 1)[0]?.trim().toLowerCase() !==
      "application/json"
    )
      return null;
    try {
      if (JSON.parse(turn)?.stream !== true) return null;
    } catch {
      // Let the API return its normal validation error for malformed JSON.
      return null;
    }
  }
  const body = turn ? new TextEncoder().encode(turn) : null;
  const start = relay
    ? {
        kind: "relay",
        session: relay[1],
        since: relay[2],
        last: headers.get("Last-Event-ID") ?? "",
      }
    : { kind: "turn", session, size: body?.length };
  const signal = init?.signal;
  return new Promise<Response>((resolve, reject) => {
    signal?.throwIfAborted();
    const socket = new WebSocket(`ws://${window.location.host}/desktop/stream`);
    socket.binaryType = "arraybuffer";
    let stream: ReadableStreamDefaultController<Uint8Array> | undefined;
    let done = false;
    let admitted = false;
    function finish(error?: unknown) {
      if (done) return;
      done = true;
      signal?.removeEventListener("abort", abort);
      socket.close();
      if (error !== undefined) {
        if (admitted) stream?.error(error);
        else reject(error);
      } else stream?.close();
    }
    function abort() {
      finish(signal?.reason ?? new DOMException("Aborted", "AbortError"));
    }
    signal?.addEventListener("abort", abort, { once: true });
    socket.addEventListener("open", () => {
      if (done) return;
      try {
        socket.send(JSON.stringify(start));
        if (body) socket.send(body);
      } catch (error) {
        finish(error);
      }
    });
    // Never replay a POST on failure: it may already have started a turn.
    const failed = () => finish(new TypeError("Desktop stream interrupted"));
    socket.addEventListener("error", failed);
    socket.addEventListener("close", failed);
    socket.addEventListener("message", ({ data }) => {
      if (done) return;
      try {
        if (!stream) {
          const meta = JSON.parse(data);
          if (
            !Number.isInteger(meta.status) ||
            meta.status < 200 ||
            meta.status > 599
          )
            return failed();
          const headers = new Headers();
          if (meta.session) headers.set("X-Coddy-Session-ID", meta.session);
          if (meta.type) headers.set("Content-Type", meta.type);
          const reader = new ReadableStream<Uint8Array>({
            start(controller) {
              stream = controller;
            },
            cancel() {
              abort();
            },
          });
          const response = new Response(reader, {
            status: meta.status,
            headers,
          });
          admitted = true;
          resolve(response);
        } else if (data === "end") finish();
        else if (typeof data !== "string") stream.enqueue(new Uint8Array(data));
        else failed();
      } catch (error) {
        finish(error);
      }
    });
  });
}
