// @vitest-environment jsdom
import { useRef } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { TranscriptList, type TranscriptListHandle } from "./TranscriptList";
import { INITIAL_ROWS, MAX_ROWS } from "./transcriptRenderWindow";
import type { TranscriptItem } from "./types";

const items: TranscriptItem[] = Array.from({ length: 3000 }, (_, i) => ({
  id: `row-${i}`,
  type: i === 10 ? "user_message" : "assistant_message",
  content: `row-${i}`,
}));
const distantPrompt = 1500;
const waitingItems = items.map(
  (item, index): TranscriptItem =>
    index === distantPrompt
      ? {
          id: item.id,
          type: "question_prompt",
          payload: {
            sessionId: "s",
            requestId: "question",
            questions: [{ question: "Anything else?", options: [] }],
          },
        }
      : item,
);
const scroll = vi.fn();
const animate = vi.fn();
const stick = { current: true };

function Harness({ pinTail = false, waiting = false } = {}) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const handle = useRef<TranscriptListHandle | null>(null);
  return (
    <>
      <button onClick={() => handle.current?.jumpToRow("row-10")}>jump</button>
      <button onClick={() => handle.current?.attachToTail()}>newest</button>
      <div ref={scrollerRef}>
        <TranscriptList
          items={waiting ? waitingItems : items}
          sessionId="s"
          scrollerRef={scrollerRef}
          docScroll={false}
          stickToBottomRef={stick}
          hasOlder={false}
          olderLoad="idle"
          onLoadOlder={() => {}}
          handleRef={handle}
          onAttachedChange={() => {}}
          messageList={{ onEdit: () => {} }}
          tailWaits={pinTail}
          tail={pinTail ? <input defaultValue="draft" /> : null}
        />
      </div>
    </>
  );
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
function setup(reduced = false) {
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "requestAnimationFrame",
    vi.fn(() => 1),
  );
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  vi.stubGlobal(
    "matchMedia",
    vi.fn(() => ({ matches: reduced })),
  );
  Element.prototype.scrollIntoView = scroll;
  Element.prototype.animate = animate;
  scroll.mockClear();
  animate.mockClear();
  stick.current = true;
}

test("jump mounts and focuses the exact row synchronously within a bounded window", () => {
  setup();
  render(<Harness />);
  expect(screen.queryByText("row-10")).toBeNull();
  fireEvent.click(screen.getByText("jump"));
  const row = screen.getByText("row-10").closest("article");
  expect(document.activeElement).toBe(row);
  expect(stick.current).toBe(false);
  expect(screen.queryByText(`row-${10 - INITIAL_ROWS}`)).not.toBeNull();
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ block: "center" }),
  );
  expect(animate.mock.contexts).toEqual([row?.querySelector(".msg-user")]);
  expect(document.querySelectorAll("[data-row-id]").length).toBeLessThanOrEqual(
    MAX_ROWS,
  );
});

test("reduced-motion jumps highlight the text bubble, not its article or footer", () => {
  setup(true);
  render(<Harness />);
  fireEvent.click(screen.getByText("jump"));
  const row = screen.getByText("row-10").closest("article");
  const bubble = row?.querySelector(".msg-user");
  expect(document.activeElement).toBe(row);
  expect(Array.from(document.querySelectorAll(".prompt-target"))).toEqual([
    bubble,
  ]);
  expect(animate).not.toHaveBeenCalled();
});

test("a distant jump stays bounded without remounting pending input", () => {
  setup(true);
  render(<Harness pinTail />);
  const input = screen.getByDisplayValue("draft");
  const newest = screen.getByText("row-2999").closest("article");
  fireEvent.change(input, { target: { value: "typed answer" } });
  fireEvent.click(screen.getByText("jump"));
  expect(screen.getByDisplayValue("typed answer")).toBe(input);
  expect(screen.getByText("row-2999").closest("article")).toBe(newest);
  expect(document.activeElement).toBe(
    screen.getByText("row-10").closest("article"),
  );
  expect(document.querySelectorAll("[data-row-id]").length).toBeLessThanOrEqual(
    MAX_ROWS + INITIAL_ROWS,
  );
  expect(animate).not.toHaveBeenCalled();
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ behavior: "auto" }),
  );
});

test("a distant question and its answer survive a jump and a return to the tail", () => {
  setup();
  render(<Harness waiting />);
  const input = screen.getByTestId("question-other-0");
  fireEvent.change(input, { target: { value: "typed answer" } });
  fireEvent.click(screen.getByText("jump"));
  expect(screen.getByDisplayValue("typed answer")).toBe(input);
  expect(screen.getByText("row-2999")).not.toBeNull();
  expect(document.querySelectorAll("[data-row-id]").length).toBeLessThanOrEqual(
    MAX_ROWS + INITIAL_ROWS + 1,
  );
  fireEvent.click(screen.getByText("newest"));
  expect(screen.getByDisplayValue("typed answer")).toBe(input);
  expect(screen.queryByText("row-10")).toBeNull();
});
