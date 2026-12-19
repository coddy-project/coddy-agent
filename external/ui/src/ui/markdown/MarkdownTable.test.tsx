import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Markdown } from "./Markdown";

/**
 * Contract: a Markdown table wider than the transcript column opens its frame
 * into the free room beside the column, on the screen where that room exists.
 *
 * jsdom lays nothing out, so the column, the chat scrollport and the table
 * frame are stubbed here; the real geometry is measured in a browser by
 * scripts/transcript-window-check.mjs. The room is counted from the chat
 * scrollport and the column (not the viewport), so an expanded frame stays
 * inside the area the page actually gives the transcript.
 */

type Geometry = {
  /** Content width of the chat scrollport (.chat-scroll). */
  port: number;
  /** Width of the reading column (.messages-inner). */
  column: number;
  /** Width of the table frame while it sits in the column. */
  frame: number;
  /** The table's own width. */
  table: number;
};

const WIDE_TABLE = [
  "| A | B | C | D | E | F | G |",
  "| --- | --- | --- | --- | --- | --- | --- |",
  "| 1 | 2 | 3 | 4 | 5 | 6 | 7 |",
].join("\n");

const DEFAULT_GEOMETRY: Geometry = {
  port: 1600,
  column: 920,
  frame: 892,
  table: 1500,
};

class ResizeObserverStandIn {
  static instances: ResizeObserverStandIn[] = [];
  readonly callback: ResizeObserverCallback;
  constructor(callback: ResizeObserverCallback) {
    this.callback = callback;
    ResizeObserverStandIn.instances.push(this);
  }
  observe() {}
  unobserve() {}
  disconnect() {}
  fire() {
    this.callback([], this as unknown as ResizeObserver);
  }
}

const realResizeObserver = globalThis.ResizeObserver;

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  ResizeObserverStandIn.instances = [];
  globalThis.ResizeObserver = realResizeObserver;
});

type StubBox = { left: () => number; width: () => number };

function place(el: HTMLElement, box: StubBox) {
  el.getBoundingClientRect = () =>
    ({
      x: box.left(),
      y: 0,
      top: 0,
      left: box.left(),
      right: box.left() + box.width(),
      bottom: 0,
      width: box.width(),
      height: 0,
      toJSON: () => ({}),
    }) as DOMRect;
  Object.defineProperty(el, "clientLeft", { configurable: true, value: 0 });
  Object.defineProperty(el, "clientWidth", {
    configurable: true,
    get: () => box.width(),
  });
}

/** The frame's client width follows the class the control puts on the wrapper:
 *  the way the browser's does once `is-expanded` applies the room. */
function placeFrame(frame: HTMLElement, geometry: Geometry) {
  Object.defineProperty(frame, "clientWidth", {
    configurable: true,
    get: () => {
      const room = frameRoom(frame);
      return geometry.frame + (isExpanded(frame) ? 2 * room : 0);
    },
  });
  Object.defineProperty(frame, "scrollWidth", {
    configurable: true,
    get: () => Math.max(geometry.table, frame.clientWidth),
  });
}

function tableWrapper(frame: HTMLElement): HTMLElement {
  return frame.closest(".md-table") as HTMLElement;
}

function isExpanded(frame: HTMLElement): boolean {
  return tableWrapper(frame).classList.contains("is-expanded");
}

function frameRoom(frame: HTMLElement): number {
  const value = tableWrapper(frame).style.getPropertyValue("--md-table-room");
  return parseFloat(value) || 0;
}

function mountTable(over: Partial<Geometry> = {}) {
  const geometry: Geometry = { ...DEFAULT_GEOMETRY, ...over };
  ResizeObserverStandIn.instances = [];
  globalThis.ResizeObserver =
    ResizeObserverStandIn as unknown as typeof ResizeObserver;
  const transcript = (text: string) => (
    <div className="chat-scroll">
      <div className="messages-inner">
        <Markdown text={text} />
      </div>
    </div>
  );
  const view = render(transcript(WIDE_TABLE));
  const port = view.container.querySelector(".chat-scroll") as HTMLElement;
  const column = view.container.querySelector(".messages-inner") as HTMLElement;
  const frame = view.container.querySelector(".md-table-scroll") as HTMLElement;
  place(port, { left: () => 0, width: () => geometry.port });
  place(column, {
    left: () => (geometry.port - geometry.column) / 2,
    width: () => geometry.column,
  });
  place(tableWrapper(frame), {
    left: () => (geometry.port - geometry.frame) / 2,
    width: () => geometry.frame,
  });
  placeFrame(frame, geometry);
  const remeasure = (next: Partial<Geometry> = {}) => {
    Object.assign(geometry, next);
    act(() => {
      for (const observer of ResizeObserverStandIn.instances) observer.fire();
    });
  };
  remeasure();
  return {
    frame,
    remeasure,
    update: (text: string) => view.rerender(transcript(text)),
  };
}

describe("a wide Markdown table", () => {
  test("a table wider than the column with free room beside it offers the expand control", () => {
    const { frame } = mountTable();
    const button = screen.getByRole("button", { name: "Expand table" });
    expect(button).toHaveAttribute("aria-pressed", "false");
    expect(button.closest(".md-table-action")).not.toBeNull();
    expect(isExpanded(frame)).toBe(false);
    expect(frame.querySelector("table")).not.toBeNull();
  });

  test("the icon stays outside the scroller and its tooltip names the next action", () => {
    const { frame } = mountTable();
    const button = screen.getByRole("button", { name: "Expand table" });
    const tip = screen.getByRole("tooltip", { hidden: true });
    expect(button.querySelector("svg")).not.toBeNull();
    expect(button).toHaveTextContent(/^$/);
    expect(frame).not.toContainElement(button);
    expect(button.closest(".rail-tip-host")).toContainElement(tip);
    expect(tip).toHaveTextContent("Expand table");
    fireEvent.click(button);
    expect(button).toHaveAccessibleName("Collapse table");
    expect(tip).toHaveTextContent("Collapse table");
  });

  test("a table that fits the column offers no expand control", () => {
    const { frame } = mountTable({ table: 600 });
    expect(screen.queryByRole("button")).toBeNull();
    expect(document.querySelector(".md-table-action")).toBeNull();
    expect(isExpanded(frame)).toBe(false);
  });

  test("a wide table on a screen with no room beside the column offers no expand control", () => {
    const { frame } = mountTable({ port: 920 });
    expect(screen.queryByRole("button")).toBeNull();
    expect(document.querySelector(".md-table-action")).toBeNull();
    expect(isExpanded(frame)).toBe(false);
  });

  test("a narrow gap that reveals nothing offers no expand control", () => {
    // 1000px chat area beside a 920px column: 40px per side, minus the
    // 16px inset leaves 24px, under the gain the control requires.
    mountTable({ port: 1000 });
    expect(screen.queryByRole("button")).toBeNull();
  });

  test("pressing the expand control widens the table frame symmetrically into the room", () => {
    const { frame } = mountTable();
    fireEvent.click(screen.getByRole("button", { name: "Expand table" }));
    expect(isExpanded(frame)).toBe(true);
    // (1600 - 920) / 2 - 16 = 324px per side, less 16px for the icon.
    expect(frameRoom(frame)).toBe(308);
  });

  test("the expanded control names the collapse action and stays pressed", () => {
    const { frame } = mountTable();
    fireEvent.click(screen.getByRole("button", { name: "Expand table" }));
    const button = screen.getByRole("button", { name: "Collapse table" });
    expect(button).toHaveAttribute("aria-pressed", "true");
    expect(isExpanded(frame)).toBe(true);
  });

  test("pressing the collapse control returns the table to the column", () => {
    const { frame } = mountTable();
    fireEvent.click(screen.getByRole("button", { name: "Expand table" }));
    fireEvent.click(screen.getByRole("button", { name: "Collapse table" }));
    const button = screen.getByRole("button", { name: "Expand table" });
    expect(button).toHaveAttribute("aria-pressed", "false");
    expect(isExpanded(frame)).toBe(false);
    expect(frameRoom(frame)).toBe(0);
  });

  test("the control hides and the frame clamps back when the room goes away while expanded", () => {
    const { frame, remeasure } = mountTable();
    fireEvent.click(screen.getByRole("button", { name: "Expand table" }));
    expect(isExpanded(frame)).toBe(true);
    remeasure({ port: 920 });
    expect(screen.queryByRole("button")).toBeNull();
    expect(isExpanded(frame)).toBe(false);
  });

  test("the expanded frame follows the room when the screen grows", () => {
    const { frame, remeasure } = mountTable();
    fireEvent.click(screen.getByRole("button", { name: "Expand table" }));
    remeasure({ port: 1920 });
    // (1920 - 920) / 2 - 16 = 484px, less 16px for the icon.
    expect(frameRoom(frame)).toBe(468);
    expect(
      screen.getByRole("button", { name: "Collapse table" }),
    ).toHaveAttribute("aria-pressed", "true");
  });

  test("an expanded table closes when updated content fits the original column", () => {
    const { frame, remeasure, update } = mountTable({ table: 1050 });
    fireEvent.click(screen.getByRole("button"));
    remeasure();
    expect(isExpanded(frame)).toBe(true);
    remeasure({ table: 600 });
    update("| A | B |\n|---|---|\n| 1 | 2 |");
    remeasure();
    expect(isExpanded(frame)).toBe(false);
    expect(screen.queryByRole("button")).toBeNull();
  });

  test("an indented frame expands around the reading column", () => {
    const { frame, remeasure } = mountTable({ frame: 874 });
    place(tableWrapper(frame), { left: () => 372, width: () => 874 });
    remeasure();
    fireEvent.click(screen.getByRole("button"));
    expect(tableWrapper(frame).style.getPropertyValue("--md-table-shift")).toBe(
      "-9px",
    );
  });

  test("a table outside the transcript column expands nowhere", () => {
    cleanup();
    globalThis.ResizeObserver =
      ResizeObserverStandIn as unknown as typeof ResizeObserver;
    render(<Markdown text={WIDE_TABLE} />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  test("without ResizeObserver the table renders without a control and without errors", () => {
    globalThis.ResizeObserver = undefined as unknown as typeof ResizeObserver;
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
      function (this: Element) {
        return this.matches(".chat-scroll")
          ? new DOMRect(0, 0, 1600, 900)
          : new DOMRect(340, 0, 920, 100);
      },
    );
    vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(
      function (this: Element) {
        return this.matches(".chat-scroll") ? 1600 : 920;
      },
    );
    vi.spyOn(Element.prototype, "scrollWidth", "get").mockReturnValue(1500);
    render(
      <div className="chat-scroll">
        <div className="messages-inner">
          <Markdown text={WIDE_TABLE} />
        </div>
      </div>,
    );
    expect(screen.queryByRole("button")).toBeNull();
    expect(document.querySelector(".md-table-scroll table")).not.toBeNull();
  });
});
