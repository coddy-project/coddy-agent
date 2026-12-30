import { cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ChatHeader } from "./ChatHeader";
import * as breakpoints from "../shellBreakpoint";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function chat(phone = true) {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(phone);
  const { container } = render(
    <div className="chat-scroll">
      <div className="chat-scroll-sticky-head">
        <ChatHeader title="Checklist" editable onTitleSave={() => {}} />
      </div>
    </div>,
  );
  const port = container.firstElementChild!;
  const head = port.firstElementChild!;
  function swipe(x: number, y: number) {
    fireEvent.touchStart(port, { touches: [{ clientX: 100, clientY: 100 }] });
    fireEvent.touchMove(port, {
      touches: [{ clientX: 100 + x, clientY: 100 + y }],
    });
  }
  return { port, head, swipe };
}

test("a vertical swipe folds the chat title and the reverse swipe restores it", () => {
  const { head, swipe } = chat();
  swipe(0, -40);
  expect(head).toHaveClass("is-reading");
  swipe(0, 40);
  expect(head).not.toHaveClass("is-reading");
});

test("small or sideways movements and editing keep the title in reach", () => {
  const { head, swipe } = chat();
  swipe(0, -4);
  swipe(80, -30);
  expect(head).not.toHaveClass("is-reading");
  fireEvent.click(head.querySelector("button")!);
  swipe(0, -40);
  expect(head).not.toHaveClass("is-reading");
});

test("larger screens keep the pinned title", () => {
  const { head, swipe } = chat(false);
  swipe(0, -40);
  expect(head).not.toHaveClass("is-reading");
});
