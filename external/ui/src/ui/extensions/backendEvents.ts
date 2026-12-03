export type ExtensionBackendEvent = Readonly<{
  type: string;
  sessionId: string;
  data: unknown;
}>;

type EventSourceLike = {
  addEventListener: (
    type: string,
    listener: (event: MessageEvent) => void,
  ) => void;
  close: () => void;
};

export function onBackendEvent(
  owner: string,
  signal: AbortSignal,
  type: string,
  listener: (event: ExtensionBackendEvent) => unknown,
  source: () => EventSourceLike = () =>
    new EventSource("/coddy/extensions-events"),
  onError: (owner: string, message: string) => void = () => {},
): { remove: () => void } {
  if (signal.aborted) throw new Error("Extension disposed");
  if (!/^(?:[a-z][a-z0-9]*\.)+[a-z][a-z0-9_]*$/.test(type))
    throw new Error("Invalid backend event listener");
  if (typeof listener !== "function")
    throw new Error("Invalid backend event listener");
  const stream = source();
  const close = () => {
    stream.close();
    signal.removeEventListener("abort", close);
  };
  stream.addEventListener("extension_backend_event", (event) => {
    if (signal.aborted) return;
    try {
      const frame = JSON.parse(String(event.data)) as {
        type?: unknown;
        session_id?: unknown;
        data?: unknown;
      };
      if (frame.type !== type) return;
      const payload = Object.freeze({
        type,
        sessionId: String(frame.session_id ?? ""),
        data: frame.data,
      });
      Promise.resolve(listener(payload)).catch((error) => {
        close();
        onError(owner, String(error));
      });
    } catch (error) {
      close();
      onError(owner, String(error));
    }
  });
  signal.addEventListener("abort", close, { once: true });
  return { remove: close };
}
