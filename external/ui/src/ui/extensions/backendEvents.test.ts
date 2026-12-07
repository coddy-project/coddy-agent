import { expect, test, vi } from "vitest";
import { onBackendEvent } from "./backendEvents";

test("onBackend filters server frames and closes with the listener", async () => {
  let frameListener: ((event: MessageEvent) => void) | undefined;
  const close = vi.fn();
  const listener = vi.fn();
  const handle = onBackendEvent(
    "demo",
    new AbortController().signal,
    "question.asked",
    listener,
    () => ({
      addEventListener: (_type, callback) => {
        frameListener = callback;
      },
      close,
    }),
  );
  frameListener?.(
    new MessageEvent("extension_backend_event", {
      data: JSON.stringify({ type: "turn.ended", session_id: "s1", data: {} }),
    }),
  );
  frameListener?.(
    new MessageEvent("extension_backend_event", {
      data: JSON.stringify({
        type: "question.asked",
        session_id: "s1",
        data: { request_id: "qext_1" },
      }),
    }),
  );
  await vi.waitFor(() => expect(listener).toHaveBeenCalledOnce());
  expect(listener.mock.calls[0]?.[0]).toMatchObject({
    type: "question.asked",
    sessionId: "s1",
    data: { request_id: "qext_1" },
  });
  handle.remove();
  expect(close).toHaveBeenCalledOnce();
});

test("onBackend rejects invalid listeners before opening a stream", () => {
  expect(() =>
    onBackendEvent(
      "demo",
      new AbortController().signal,
      "invalid",
      () => {},
      () => {
        throw new Error("stream opened");
      },
    ),
  ).toThrow(/Invalid backend event/);
});
