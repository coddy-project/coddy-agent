import { useEffect, type CSSProperties } from "react";
import { createPortal } from "react-dom";

/** One line of a row menu. */
export type SessionRowMenuItem = {
  key: string;
  label: string;
  testId: string;
  /** Drawn in the destructive colour. */
  danger?: boolean;
  /** A rule is drawn above this item: it starts a group of its own. */
  startsGroup?: boolean;
  onPick: () => void;
};

/**
 * What can be done to one conversation, behind the row's ⋮. The items that take
 * it out of the list stand together, apart from the one that only moves it.
 *
 * The row used to carry an icon per action, which cost the title a button's
 * width for each one and made a mis-click a delete. One control opens the list
 * instead, and the list has room for the words.
 *
 * It is rendered into the document rather than into the drawer: the drawer is
 * `overflow: hidden` and would cut the menu off at its edge.
 */
/** Where a context menu opens: the pointer, in viewport coordinates. */
export type SessionRowMenuPoint = { x: number; y: number };

/** Keeps a menu of about this size inside the window. */
function styleAtPoint(
  point: SessionRowMenuPoint,
  menuH: number,
): CSSProperties {
  const menuW = 200;
  const margin = 8;
  let left = point.x;
  let top = point.y;
  if (typeof window !== "undefined") {
    if (left + menuW > window.innerWidth - margin) {
      left = Math.max(margin, window.innerWidth - menuW - margin);
    }
    if (top + menuH > window.innerHeight - margin) {
      top = Math.max(margin, point.y - menuH);
    }
  }
  return { left, top };
}

function styleAtAnchor(anchor: DOMRect, menuH: number): CSSProperties {
  const gap = 6;
  const margin = 8;
  const below = window.innerHeight - anchor.bottom - gap - margin;
  const above = anchor.top - gap - margin;
  const opensUp = below < menuH && above > below;
  return {
    right: Math.max(margin, window.innerWidth - anchor.right),
    ...(opensUp
      ? { bottom: window.innerHeight - anchor.top + gap }
      : { top: anchor.bottom + gap }),
    maxHeight: Math.max(0, opensUp ? above : below),
    overflowY: "auto",
  };
}

export function SessionRowMenu(props: {
  open: boolean;
  onClose: () => void;
  /** The ⋮ button's rectangle; the menu hangs under it. */
  anchor: DOMRect | null;
  /** A pointer position. When set, the menu opens there instead of under `anchor`. */
  point?: SessionRowMenuPoint | null;
  focusFirst?: boolean;
  items: SessionRowMenuItem[];
  ariaLabel: string;
}) {
  const { open, onClose } = props;

  useEffect(() => {
    if (!open) {
      return;
    }
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        ev.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open, onClose]);

  if (!open) {
    return null;
  }

  const anchor = props.anchor;
  const point = props.point;
  const menuH = 20 + Math.max(props.items.length, 1) * 36;

  const menu = (
    <>
      <button
        type="button"
        className="sessions-filter-backdrop"
        aria-hidden="true"
        tabIndex={-1}
        onMouseDown={(ev) => {
          ev.preventDefault();
          onClose();
        }}
      />
      <div
        className="session-row-menu"
        role="menu"
        aria-label={props.ariaLabel}
        style={
          point
            ? styleAtPoint(point, menuH)
            : anchor
              ? styleAtAnchor(anchor, menuH)
              : undefined
        }
      >
        {props.items.map((item, index) => (
          <button
            key={item.key}
            autoFocus={props.focusFirst && index === 0}
            type="button"
            className={`session-row-menu-item${item.startsGroup ? " starts-group" : ""}${item.danger ? " is-danger" : ""}`}
            role="menuitem"
            data-testid={item.testId}
            onClick={(ev) => {
              ev.preventDefault();
              ev.stopPropagation();
              item.onPick();
              onClose();
            }}
          >
            {item.label}
          </button>
        ))}
      </div>
    </>
  );

  return typeof document === "undefined"
    ? menu
    : createPortal(menu, document.body);
}
