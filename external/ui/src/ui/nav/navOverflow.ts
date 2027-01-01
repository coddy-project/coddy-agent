/**
 * The top bar of a phone and a tablet is a fixed row: History, the environment
 * the page drives and, on a relay, the swarm, then the More button that holds everything else. Nothing is measured, so the row
 * reads the same however much room the window has; the desktop rail never
 * folds and shows every item it has.
 *
 * `NAV_BAR` is the row in bar order. `NAV_MENU_ORDER` is the menu under More:
 * dashboard, scheduler, documentation, statistics, extensions and settings,
 * then a separator and signing out last.
 */
export type NavItemId =
  | "statistics"
  | "dashboard"
  | "history"
  | "scheduler"
  | "swarm"
  | "docs"
  | "settings"
  | "extensions"
  | "environment"
  | "update"
  | "signOut";

export const NAV_BAR: readonly NavItemId[] = [
  "history",
  "environment",
  "swarm",
];

export const NAV_MENU_ORDER: readonly NavItemId[] = [
  "dashboard",
  "scheduler",
  "docs",
  "statistics",
  "extensions",
  "settings",
  "update",
  "signOut",
];

/**
 * Splits the items the rail has (`present`) into the bar and the menu under
 * More. An item outside both lists, such as the anchor slot, stays wherever
 * the caller renders it.
 *
 * The phone's start screen and chat both keep Scheduler beside History.
 */
export function splitNavItems(
  present: readonly NavItemId[],
  opts?: { directScheduler?: boolean },
): {
  bar: NavItemId[];
  menu: NavItemId[];
} {
  const barOrder: readonly NavItemId[] = opts?.directScheduler
    ? ["history", "scheduler", "environment", "swarm"]
    : NAV_BAR;
  const bar = barOrder.filter((id) => present.includes(id));
  const menu = NAV_MENU_ORDER.filter(
    (id) => present.includes(id) && !bar.includes(id),
  );
  return { bar, menu };
}
