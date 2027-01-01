import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  type RefObject,
} from "react";

import {
  composerFieldHeightPx,
  type ComposerFieldMetrics,
} from "./composerHeight";

/** One line of the field's type when the stylesheet says nothing (15px at 1.5). */
const FALLBACK_LINE_HEIGHT_PX = 22.5;

/**
 * Sizes the composer's field to its text, or to the whole chat under its
 * header while the composer is expanded (issue #342, rules in
 * `composerHeight.ts`).
 *
 * The floor is read off the field itself: its inline height is dropped for a
 * moment, so its rows and its CSS minimum decide, and the text's height is
 * `scrollHeight` at that size. A field that is not laid out (hidden, or a test
 * without layout) measures nothing and keeps the height it had.
 */
export function useComposerFieldHeight(o: {
  taRef: RefObject<HTMLTextAreaElement | null>;
  value: string;
  /** Changes when the field's rows change (the start screen and the dock). */
  layoutKey: unknown;
  expanded: boolean;
  /**
   * With the field at its floor, the room between the top of the docked block
   * and the line it may reach; `Infinity` where there is none.
   */
  roomAbove: () => number;
}): void {
  const { taRef } = o;
  const latest = useRef(o);
  latest.current = o;

  const fit = useCallback(() => {
    const ta = taRef.current;
    if (!ta) return;
    const scrollTop = ta.scrollTop;
    const held = ta.style.height;
    ta.style.height = "";
    const floorPx = ta.getBoundingClientRect().height;
    if (!(floorPx > 0)) {
      // Not laid out: keep whatever height it had.
      ta.style.height = held;
      return;
    }
    const cs = getComputedStyle(ta);
    const px = (v: string) => {
      const n = parseFloat(v);
      return Number.isFinite(n) ? n : 0;
    };
    const borderY = px(cs.borderTopWidth) + px(cs.borderBottomWidth);
    const paddingY = px(cs.paddingTop) + px(cs.paddingBottom);
    const { expanded, roomAbove } = latest.current;
    const m: ComposerFieldMetrics = {
      autoLines:
        px(cs.getPropertyValue("--coddy-composer-auto-lines")) || undefined,
      floorPx,
      contentPx: ta.scrollHeight + borderY,
      lineHeightPx: px(cs.lineHeight) || FALLBACK_LINE_HEIGHT_PX,
      chromePx: paddingY + borderY,
      viewportPx: window.visualViewport?.height ?? window.innerHeight,
      roomAbovePx: roomAbove(),
    };
    const height = composerFieldHeightPx(m, expanded);
    const cssHeight =
      cs.boxSizing === "border-box" ? height : height - paddingY - borderY;
    ta.style.height = `${cssHeight}px`;
    ta.scrollTop = scrollTop;
  }, [taRef]);

  useLayoutEffect(() => {
    fit();
  }, [fit, o.value, o.layoutKey, o.expanded]);

  // A narrower field wraps the same text onto more lines, and a keyboard that
  // opens or closes changes what share of the screen the field may take and
  // how much room an expanded composer has.
  useEffect(() => {
    const ta = taRef.current;
    // A folded phone header changes the space above the editor without
    // resizing the window or the editor itself.
    const header = ta
      ?.closest(".chat-stack")
      ?.querySelector("#phone-chat-tools");
    let lastWidth = -1;
    const ro =
      typeof ResizeObserver !== "undefined" && ta?.parentElement
        ? new ResizeObserver((entries) => {
            // Changing the dock from a header notification would resize
            // another observed block in the same delivery cycle in WebKit.
            if (entries.some((entry) => entry.target === header)) fitSoon();
            const field = entries.find((entry) => entry.target !== header);
            if (!field || field.contentRect.width === lastWidth) return;
            lastWidth = field.contentRect.width;
            fit();
          })
        : null;
    if (ta?.parentElement) ro?.observe(ta.parentElement);
    if (header) ro?.observe(header);
    // The docked block's own height: a banner, an attachment or an error
    // rising into it takes room the field has to give back, or the block
    // rides over the chat header. Refitting is safe on any change of it: the
    // room is measured with the field at its floor, so a fit caused by the
    // field's own growth lands on the same height and stops there.
    let lastBlock = -1;
    const block =
      ta?.closest(".chat-bottom-inner") ?? ta?.closest(".composer-wrap");
    const blockRo =
      typeof ResizeObserver !== "undefined" && block
        ? new ResizeObserver((entries) => {
            const h = entries[0]?.contentRect.height ?? -1;
            if (h === lastBlock) return;
            const first = lastBlock < 0;
            lastBlock = h;
            if (!first) fit();
          })
        : null;
    if (block) blockRo?.observe(block);
    // A keyboard opening moves the docked block (the chat screen lifts it by
    // the keyboard's inset in its own handler of the same event): the room is
    // measured a frame later, once the block stands where it will stay.
    let frame: number | null = null;
    const fitSoon = () => {
      if (frame !== null) return;
      frame = requestAnimationFrame(() => {
        frame = null;
        fit();
      });
    };
    const vv = window.visualViewport;
    window.addEventListener("resize", fitSoon);
    vv?.addEventListener("resize", fitSoon);
    vv?.addEventListener("scroll", fitSoon);
    return () => {
      ro?.disconnect();
      blockRo?.disconnect();
      if (frame !== null) cancelAnimationFrame(frame);
      window.removeEventListener("resize", fitSoon);
      vv?.removeEventListener("resize", fitSoon);
      vv?.removeEventListener("scroll", fitSoon);
    };
  }, [fit, taRef, o.layoutKey]);
}
