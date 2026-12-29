// @vitest-environment jsdom
import { useRef } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { TranscriptList, type TranscriptListHandle } from "./TranscriptList";
import { INITIAL_ROWS, MAX_ROWS } from "./transcriptRenderWindow";
import type { TranscriptItem } from "./types";
import { jumpScrollDelta } from "./useTranscriptWindow";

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

const shortItems: TranscriptItem[] = Array.from({ length: 8 }, (_, i) => ({
  id: `near-${i}`,
  type: "user_message",
  content: `near-${i}`,
}));

function Harness({ pinTail = false, waiting = false, near = false } = {}) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const handle = useRef<TranscriptListHandle | null>(null);
  return (
    <>
      <button onClick={() => handle.current?.jumpToRow("row-10")}>jump</button>
      <button onClick={() => handle.current?.jumpToRow("row-10", true)}>
        jump-smooth
      </button>
      <button onClick={() => handle.current?.jumpToRow("near-3", true)}>
        near-jump-smooth
      </button>
      <button onClick={() => handle.current?.jumpToRow("near-3")}>
        near-jump
      </button>
      <button onClick={() => handle.current?.attachToTail()}>newest</button>
      <div ref={scrollerRef}>
        <TranscriptList
          items={near ? shortItems : waiting ? waitingItems : items}
          sessionId="s"
          scrollerRef={scrollerRef}
          docScroll={false}
          stickToBottomRef={stick}
          hasOlder={near}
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

test("the scroll delta centers a short bubble and tops a tall one", () => {
  const top = 60;
  const bottom = 800;
  // A bubble shorter than the visible band is centered in it.
  const short = jumpScrollDelta({ top: 400, bottom: 500 }, top, bottom);
  expect(400 - short).toBeCloseTo(top + (bottom - top - 100) / 2, 5);
  // A bubble taller than the band puts its top at the band's top, so the
  // reader starts at its first line instead of a cropped middle.
  const tall = jumpScrollDelta({ top: 400, bottom: 1400 }, top, bottom);
  expect(400 - tall).toBe(top);
  // Exactly filling the band is the tall case.
  expect(jumpScrollDelta({ top: 400, bottom: 1140 }, top, bottom)).toBe(340);
});

test("a smooth jump nearby, inside the mounted window, scrolls smoothly", () => {
  setup();
  render(<Harness near />);
  fireEvent.click(screen.getByText("near-jump-smooth"));
  const row = screen.getByText("near-3").closest("article");
  expect(document.activeElement).toBe(row);
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ behavior: "smooth" }),
  );
});

test("a jump is sharp by default, even nearby", () => {
  setup();
  render(<Harness near />);
  fireEvent.click(screen.getByText("near-jump"));
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ behavior: "auto" }),
  );
});

test("reduced motion keeps a smooth jump sharp", () => {
  setup(true);
  render(<Harness near />);
  fireEvent.click(screen.getByText("near-jump-smooth"));
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ behavior: "auto" }),
  );
});

test("a smooth jump that replaces the window stays sharp", () => {
  setup();
  render(<Harness />);
  fireEvent.click(screen.getByText("jump-smooth"));
  const row = screen.getByText("row-10").closest("article");
  expect(document.activeElement).toBe(row);
  expect(scroll).toHaveBeenCalledWith(
    expect.objectContaining({ behavior: "auto" }),
  );
});

test("attachToHead mounts a bounded first slice without prompt focus and preserves pinned waiting prompts", () => {
  setup(true);
  const events: Array<{ atHead: boolean; attached: boolean }> = [];
  let handleRef: TranscriptListHandle | null = null;
  function HeadHarness() {
    const scrollerRef = useRef<HTMLDivElement>(null);
    const handle = useRef<TranscriptListHandle | null>(null);
    handleRef = handle.current;
    return (
      <>
        <button
          onClick={() =>
            handle.current?.attachToHead(() => {
              events.push({
                atHead: handle.current?.atHead ?? false,
                attached: handle.current?.attached ?? true,
              });
            })
          }
        >
          head
        </button>
        <button onClick={() => handle.current?.attachToTail()}>tail</button>
        <div ref={scrollerRef}>
          <TranscriptList
            items={waitingItems}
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
            tailWaits={true}
            tail={<input defaultValue="tail-draft" />}
          />
        </div>
      </>
    );
  }
  render(<HeadHarness />);
  const questionInput = screen.getByTestId("question-other-0");
  const tailInput = screen.getByDisplayValue("tail-draft");
  fireEvent.change(questionInput, { target: { value: "kept-answer" } });
  fireEvent.change(tailInput, { target: { value: "kept-tail" } });
  expect(screen.queryByText("row-0")).toBeNull();

  // row-0 is an assistant_message: attachToHead mounts it without relying on
  // user_message structure or moving focus onto an article.
  fireEvent.click(screen.getByText("head"));
  expect(screen.getByText("row-0")).not.toBeNull();
  expect(events).toEqual([{ atHead: true, attached: false }]);
  expect(document.activeElement?.tagName).not.toBe("ARTICLE");
  expect(screen.getByDisplayValue("kept-answer")).toBe(questionInput);
  expect(screen.getByDisplayValue("kept-tail")).toBe(tailInput);
  expect(document.querySelectorAll("[data-row-id]").length).toBeLessThanOrEqual(
    MAX_ROWS + INITIAL_ROWS + 1,
  );
  expect(handleRef).not.toBeUndefined();

  fireEvent.click(screen.getByText("tail"));
  expect(screen.queryByText("row-0")).toBeNull();
  expect(screen.getByText("row-2999")).not.toBeNull();
  expect(screen.getByDisplayValue("kept-answer")).toBe(questionInput);
  expect(screen.getByDisplayValue("kept-tail")).toBe(tailInput);
});

test("a jump crossing the prepend threshold does not start a smooth scroll", () => {
  setup();
  const { container } = render(<Harness near />);
  const root = container.querySelector(".messages-inner")!.parentElement!;
  const header = document.createElement("div");
  header.className = "chat-header";
  root.prepend(header);
  const dock = document.createElement("div");
  dock.className = "chat-bottom";
  container.append(dock);
  const box = (el: Element, y: number, height: number) =>
    vi
      .spyOn(el, "getBoundingClientRect")
      .mockReturnValue(new DOMRect(0, y, 390, height));
  box(root, 0, 700);
  box(dock, 700, 60);
  box(container.querySelector(".transcript-earlier")!, -900, 40);
  box(
    screen.getByText("near-3").closest("article")!.querySelector(".msg-user")!,
    30,
    40,
  );
  root.scrollBy = vi.fn();
  fireEvent.click(screen.getByText("near-jump-smooth"));
  expect(root.scrollBy).toHaveBeenCalledWith({
    top: -300,
    behavior: "instant",
  });
});

test("changing transcriptGeneration invalidates pending attachToHead and attachToTail callbacks", () => {
  setup(true);
  const onHead = vi.fn();
  const onTail = vi.fn();
  const handle = { current: null as TranscriptListHandle | null };
  function GenHarness({ gen }: { gen: number }) {
    const scrollerRef = useRef<HTMLDivElement>(null);
    return (
      <div ref={scrollerRef}>
        <TranscriptList
          items={items}
          sessionId="s"
          transcriptGeneration={gen}
          scrollerRef={scrollerRef}
          docScroll={false}
          stickToBottomRef={stick}
          hasOlder={false}
          olderLoad="idle"
          onLoadOlder={() => {}}
          handleRef={handle}
          onAttachedChange={() => {}}
          messageList={{ onEdit: () => {} }}
        />
      </div>
    );
  }
  const { rerender } = render(<GenHarness gen={1} />);
  expect(handle.current?.atHead).toBe(false);

  // Queue attachToHead and bump generation in the same batch: stale head callback must not fire.
  act(() => {
    handle.current?.attachToHead(onHead);
    rerender(<GenHarness gen={2} />);
  });
  expect(onHead).not.toHaveBeenCalled();
  expect(handle.current?.attached).toBe(true);

  // Move cleanly to head on generation 2, then queue attachToTail and bump generation.
  act(() => {
    handle.current?.attachToHead();
  });
  expect(handle.current?.attached).toBe(false);
  act(() => {
    handle.current?.attachToTail(onTail);
    rerender(<GenHarness gen={3} />);
  });
  expect(onTail).not.toHaveBeenCalled();
  expect(handle.current?.attached).toBe(true);
});

test("prepending above a sparse tail slice shorter than INITIAL_ROWS anchors the old first row and grows through commitAbove", () => {
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "requestAnimationFrame",
    vi.fn((cb: FrameRequestCallback) => {
      frames.push(cb);
      return frames.length;
    }),
  );
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  vi.stubGlobal(
    "matchMedia",
    vi.fn(() => ({ matches: true })),
  );
  stick.current = false;

  const tailRows: TranscriptItem[] = [
    { id: "tail-0", type: "user_message", content: "tail prompt" },
    { id: "tail-1", type: "assistant_message", content: "tall tail answer" },
  ];
  const olderRows: TranscriptItem[] = Array.from({ length: 20 }, (_, i) => ({
    id: `old-${i}`,
    type: i % 2 === 0 ? "user_message" : "assistant_message",
    content: `old-${i}`,
  }));
  const handle = { current: null as TranscriptListHandle | null };
  let scrollerEl: HTMLDivElement | null = null;
  function SparseHarness({
    list,
    hasOlder,
    olderLoad,
  }: {
    list: TranscriptItem[];
    hasOlder: boolean;
    olderLoad: "idle" | "loading" | "error";
  }) {
    const scrollerRef = useRef<HTMLDivElement>(null);
    return (
      <div
        ref={(el) => {
          scrollerRef.current = el;
          scrollerEl = el;
        }}
      >
        <TranscriptList
          items={list}
          sessionId="sparse"
          scrollerRef={scrollerRef}
          docScroll={false}
          stickToBottomRef={stick}
          hasOlder={hasOlder}
          olderLoad={olderLoad}
          onLoadOlder={() => {}}
          handleRef={handle}
          onAttachedChange={() => {}}
          messageList={{ onEdit: () => {} }}
        />
      </div>
    );
  }

  const { container, rerender } = render(
    <SparseHarness list={tailRows} hasOlder={true} olderLoad="loading" />,
  );
  expect(
    Array.from(container.querySelectorAll("[data-row-id]")).map(
      (el) => (el as HTMLElement).dataset.rowId,
    ),
  ).toEqual(["tail-0", "tail-1"]);
  expect(handle.current?.atHead).toBe(true);

  // Prepend 20 older rows (e.g. before=197 resolves) while the next page fails (before=117 error).
  // Must NOT pull 6 extra prepended rows into the DOM without commitAbove/captureAnchor.
  rerender(
    <SparseHarness
      list={[...olderRows, ...tailRows]}
      hasOlder={true}
      olderLoad="error"
    />,
  );
  expect(
    Array.from(container.querySelectorAll("[data-row-id]")).map(
      (el) => (el as HTMLElement).dataset.rowId,
    ),
  ).toEqual(["tail-0", "tail-1"]);
  expect(handle.current?.atHead).toBe(false);

  // When the animation frame grows one chunk above tail-0, captureAnchor compensates scrollTop
  // so tail-0 stays at y=227 instead of jumping down to y=615.
  expect(scrollerEl).not.toBeNull();
  scrollerEl!.scrollTop = 0;
  vi.spyOn(scrollerEl!, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, 800, 800),
  );
  const sentinel = container.querySelector(".transcript-earlier")!;
  vi.spyOn(sentinel, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 180, 800, 40),
  );
  const tail0El = container.querySelector('[data-row-id="tail-0"]')!;
  let mountedAbove = false;
  vi.spyOn(tail0El, "getBoundingClientRect").mockImplementation(() => {
    const count = container.querySelectorAll("[data-row-id]").length;
    mountedAbove = count > 2;
    return new DOMRect(0, mountedAbove ? 615 : 227, 800, 120);
  });

  const nextFrame = frames.at(-1);
  expect(nextFrame).toBeTypeOf("function");
  act(() => {
    nextFrame!(16);
  });
  expect(mountedAbove).toBe(true);
  expect(scrollerEl!.scrollTop).toBe(615 - 227);
  expect(screen.getByText("old-19")).not.toBeNull();

  // Final attachToHead still jumps immediately to the head slice and runs its callback.
  const onHead = vi.fn();
  act(() => {
    handle.current?.attachToHead(onHead);
  });
  expect(onHead).toHaveBeenCalledTimes(1);
  expect(handle.current?.atHead).toBe(true);
  expect(screen.getByText("old-0")).not.toBeNull();
});
