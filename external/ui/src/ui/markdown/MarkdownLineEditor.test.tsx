import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import {
  MARKDOWN_LINE_EDITOR_MIN_ROWS,
  MarkdownLineEditor,
} from "./MarkdownLineEditor";

afterEach(() => cleanup());

test("default minimum row count is 10", () => {
  expect(MARKDOWN_LINE_EDITOR_MIN_ROWS).toBe(10);
});

test("renders editor chrome", () => {
  render(<MarkdownLineEditor value="a\nb" onChange={() => {}} />);
  expect(document.querySelector(".md-line-editor")).not.toBeNull();
  expect(document.querySelector(".md-line-editor-textarea")).not.toBeNull();
});

test("gutter pads line numbers to minimum rows when text has fewer lines", () => {
  render(<MarkdownLineEditor value="only one line" onChange={() => {}} />);
  const gutter = document.querySelector(".md-line-editor-gutter");
  const nums = Array.from(
    gutter?.querySelectorAll(".md-line-editor-gutter-line") ?? [],
  )
    .map((el) => el.textContent?.trim() ?? "")
    .filter((t) => t.length > 0);
  expect(nums.length).toBe(MARKDOWN_LINE_EDITOR_MIN_ROWS);
  expect(nums[nums.length - 1]).toBe(String(MARKDOWN_LINE_EDITOR_MIN_ROWS));
});

test("gutter grows past minimum when content has more lines", () => {
  const body = Array.from({ length: 14 }, (_, i) => `L${i + 1}`).join("\n");
  render(<MarkdownLineEditor value={body} onChange={() => {}} />);
  const nums = Array.from(
    document.querySelectorAll(".md-line-editor-gutter-line"),
  )
    .map((el) => el.textContent?.trim() ?? "")
    .filter((t) => t.length > 0);
  expect(nums.length).toBe(14);
  expect(nums[13]).toBe("14");
});

test("highlights active line after caret moves", () => {
  render(
    <MarkdownLineEditor
      value={"first\nsecond\nthird"}
      aria-label="Plan body"
      onChange={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", {
    name: /plan body/i,
  }) as HTMLTextAreaElement;
  ta.focus();
  ta.setSelectionRange(8, 8);
  fireEvent.select(ta);
  const currents = document.querySelectorAll(
    ".md-line-editor-hl-band.is-current",
  );
  expect(currents.length).toBeGreaterThanOrEqual(1);
});

test("calls onChange when typing", () => {
  const onChange = vi.fn();
  render(
    <MarkdownLineEditor
      value="hi"
      aria-label="Plan body"
      onChange={onChange}
    />,
  );
  const ta = screen.getByRole("textbox", { name: /plan body/i });
  fireEvent.change(ta, { target: { value: "hello" } });
  expect(onChange).toHaveBeenCalledWith("hello");
});

test("lineDecoration marks the gutter line and the band of the lines it names", () => {
  render(
    <MarkdownLineEditor
      value={"first\nsecond\nthird"}
      onChange={() => {}}
      lineDecoration={(line) => (line === 1 ? "is-changed" : undefined)}
    />,
  );
  const gutterLines = Array.from(
    document.querySelectorAll(".md-line-editor-gutter-line"),
  );
  const numbered = gutterLines.filter((el) => el.textContent?.trim());
  expect(numbered[1]?.classList.contains("is-changed")).toBe(true);
  expect(numbered[0]?.classList.contains("is-changed")).toBe(false);
  expect(numbered[2]?.classList.contains("is-changed")).toBe(false);
  const bands = Array.from(
    document.querySelectorAll(".md-line-editor-hl-band"),
  );
  expect(bands[1]?.classList.contains("is-changed")).toBe(true);
  expect(bands[0]?.classList.contains("is-changed")).toBe(false);
});

test("without lineDecoration no line carries a decoration class", () => {
  render(<MarkdownLineEditor value={"first\nsecond"} onChange={() => {}} />);
  expect(
    document.querySelectorAll(".md-line-editor-gutter-line.is-changed").length,
  ).toBe(0);
  expect(
    document.querySelectorAll(".md-line-editor-hl-band.is-changed").length,
  ).toBe(0);
});

test("resize notifications coalesce into one measured frame and cancel on unmount", () => {
  const callbacks: ResizeObserverCallback[] = [];
  const observe = vi.fn();
  const disconnect = vi.fn();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: ResizeObserverCallback) {
        callbacks.push(callback);
      }
      observe = observe;
      disconnect = disconnect;
    },
  );
  const raf = vi.fn((_callback: FrameRequestCallback) => 7);
  const cancel = vi.fn();
  vi.stubGlobal("requestAnimationFrame", raf);
  vi.stubGlobal("cancelAnimationFrame", cancel);
  const height = vi.spyOn(HTMLTextAreaElement.prototype, "scrollHeight", "get");
  try {
    const { container, unmount } = render(
      <MarkdownLineEditor value="text" onChange={() => {}} />,
    );
    expect(observe).toHaveBeenCalledWith(container);
    expect(observe).toHaveBeenCalledWith(screen.getByRole("textbox"));
    const notify = () => {
      for (const callback of callbacks) callback([], {} as ResizeObserver);
    };
    height.mockClear();
    notify();
    notify();
    fireEvent.resize(window);
    expect(raf).toHaveBeenCalledTimes(1);
    expect(height).not.toHaveBeenCalled();
    act(() => raf.mock.calls[0]![0](0));
    expect(height).toHaveBeenCalledTimes(1);
    notify();
    unmount();
    expect(cancel).toHaveBeenCalledWith(7);
    expect(disconnect).toHaveBeenCalled();
  } finally {
    cleanup();
    height.mockRestore();
    vi.unstubAllGlobals();
  }
});
