import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { useDesktopFrameVisible } from "./useDesktopFrameVisible";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

test("only a desktop shell frame follows its hidden attribute", async () => {
  const container = document.createElement("div");
  container.id = "coddy-desktop-frames";
  const frame = document.createElement("iframe");
  frame.hidden = true;
  container.appendChild(frame);
  document.body.appendChild(container);
  vi.spyOn(window, "frameElement", "get").mockReturnValue(frame);
  const { result } = renderHook(() => useDesktopFrameVisible());
  expect(result.current).toBe(false);
  act(() => {
    frame.hidden = false;
  });
  await waitFor(() => expect(result.current).toBe(true));
  act(() => {
    frame.hidden = true;
  });
  await waitFor(() => expect(result.current).toBe(false));
});

test("a hidden frame outside the desktop shell remains active", () => {
  const frame = document.createElement("iframe");
  frame.hidden = true;
  document.body.appendChild(frame);
  vi.spyOn(window, "frameElement", "get").mockReturnValue(frame);
  const { result } = renderHook(() => useDesktopFrameVisible());
  expect(result.current).toBe(true);
});
