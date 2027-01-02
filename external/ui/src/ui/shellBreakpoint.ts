/** Phones, tablets and narrow windows share the mobile shell (specs/ui/layout.md). */
export const SHELL_STACK_MAX_WIDTH_PX = 1199;

/** Shared by the top bar, chat scrollport and compact controls. */
export const shellStackMaxWidthMediaQuery = `(max-width: ${SHELL_STACK_MAX_WIDTH_PX}px)`;

/** From this width the rail may widen to icons plus labels (the wide tier). */
export const WIDE_RAIL_MIN_WIDTH_PX = 1920;

/** Pass to matchMedia for the wide tier. */
export const wideRailMinWidthMediaQuery = `(min-width: ${WIDE_RAIL_MIN_WIDTH_PX}px)`;

/** useSyncExternalStore subscribe for the mobile/narrow shell breakpoint. */
export function subscribeShellStack(cb: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  const mq = window.matchMedia(shellStackMaxWidthMediaQuery);
  mq.addEventListener("change", cb);
  return () => mq.removeEventListener("change", cb);
}

/** useSyncExternalStore snapshot (client) for the mobile/narrow shell breakpoint. */
export function snapshotShellStack(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia(shellStackMaxWidthMediaQuery).matches
  );
}

/** useSyncExternalStore snapshot (server) for the mobile/narrow shell breakpoint. */
export function serverSnapshotShellStack(): boolean {
  return false;
}

/**
 * No input can hover and at least one pointer is coarse: a phone or a tablet
 * without a trackpad. Decides what Enter does in the composer; the layout
 * follows the width breakpoint above instead.
 */
export const touchOnlyMediaQuery =
  "(any-hover: none) and (any-pointer: coarse)";

/** useSyncExternalStore subscribe for the touch-only query. */
export function subscribeTouchOnly(cb: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  const mq = window.matchMedia(touchOnlyMediaQuery);
  mq.addEventListener("change", cb);
  return () => mq.removeEventListener("change", cb);
}

/** useSyncExternalStore snapshot (client) for the touch-only query. */
export function snapshotTouchOnly(): boolean {
  return (
    typeof window !== "undefined" &&
    window.matchMedia(touchOnlyMediaQuery).matches
  );
}

/** useSyncExternalStore snapshot (server) for the touch-only query. */
export function serverSnapshotTouchOnly(): boolean {
  return false;
}
