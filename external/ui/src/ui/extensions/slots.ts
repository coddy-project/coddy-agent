// Public data only. No React nodes, CSS selectors, or references to host elements.
export const slotNames = Object.freeze([
  "workspace.left",
  "workspace.right",
  "workspace.header",
  "workspace.footer",
  "home.welcome",
  "chat.header",
  "chat.after",
  "composer.before",
] as const);
export type SlotName = (typeof slotNames)[number];
export type SlotContext = Readonly<{
  sessionId: string | null;
  title: string;
  workspace: string;
  branch: string;
  generating: boolean;
  runningTasks: number;
  changes: readonly Readonly<{
    path: string;
    status: string;
    additions: number;
    deletions: number;
  }>[];
}>;
export type SlotAction =
  | "newChat"
  | "history"
  | "settings"
  | "files"
  | "terminal"
  | "tasks"
  | "edits"
  | { session: string }
  | { tab: string; prepare?: () => void }
  | (() => void | Promise<void>);
// The extension picks a name. The host owns the glyph and its theme.
export const slotIcons = [
  "folder",
  "plus",
  "pin",
  "code",
  "chat",
  "panel",
  "tasks",
  "terminal",
  "changes",
  "file",
  "refresh",
  "close",
  "history",
  "settings",
] as const;
export type SlotIcon = (typeof slotIcons)[number];
export type SlotItem =
  | { type: "text"; text: string; tone?: "muted" | "heading" }
  | {
      type: "button";
      label: string;
      icon?: SlotIcon;
      detail?: string;
      active?: boolean;
      disabled?: boolean;
      action: SlotAction;
    }
  | {
      type: "group";
      title: string;
      items: readonly SlotItem[];
      collapsed?: boolean;
      icon?: SlotIcon;
      create?: { label: string; run: () => void | Promise<void> };
    }
  | { type: "progress"; label: string; value: number; max: number }
  | { type: "file"; path: string; line?: number }
  | { type: "code"; text: string };
export type SlotContribution = {
  id: string;
  slot: SlotName;
  title: string;
  weight?: number;
  /** A local filter over the loaded side panel items. */
  search?: { placeholder: string; empty: string };
  /** Preferred desktop width in pixels for a side tab. */
  width?: number;
  /** Return an empty list to hide the contribution in the current context. */
  view: (context: SlotContext) => readonly SlotItem[];
};
export function validateSlot(row: SlotContribution) {
  if (
    !slotNames.includes(row.slot) ||
    (row.search !== undefined &&
      (!(row.slot === "workspace.left" || row.slot === "workspace.right") ||
        typeof row.search?.placeholder !== "string" ||
        typeof row.search.empty !== "string")) ||
    !row.title?.trim() ||
    row.title.length > 120 ||
    typeof row.view !== "function" ||
    (row.weight !== undefined && !Number.isFinite(row.weight)) ||
    (row.width !== undefined &&
      (!Number.isFinite(row.width) || row.width < 180 || row.width > 900))
  )
    throw new Error("Invalid UI slot");
}

// Validate a whole tree before drawing it. One failed view must not replace
// the home heading or keep another extension from drawing its contribution.
export function slotItems(
  row: SlotContribution,
  ctx: SlotContext,
  readFiles: boolean,
) {
  let remaining = 500;
  const check = (items: readonly SlotItem[], depth: number) => {
    if (!Array.isArray(items) || depth > 5)
      throw new Error("Invalid UI slot items");
    for (const item of items as readonly SlotItem[]) {
      if (--remaining < 0) throw new Error("Too many slot items");
      if (
        (item.type === "button" || item.type === "group") &&
        item.icon !== undefined &&
        !slotIcons.includes(item.icon)
      )
        throw new Error("Invalid slot icon");
      switch (item.type) {
        case "button": {
          const a = item.action;
          if (
            typeof item.label !== "string" ||
            (item.detail !== undefined && typeof item.detail !== "string") ||
            !(
              typeof a === "function" ||
              (typeof a === "string" &&
                [
                  "newChat",
                  "history",
                  "settings",
                  "files",
                  "terminal",
                  "tasks",
                  "edits",
                ].includes(a)) ||
              (a &&
                typeof a === "object" &&
                (("session" in a &&
                  typeof a.session === "string" &&
                  /^[A-Za-z0-9_-]{1,256}$/.test(a.session)) ||
                  ("tab" in a &&
                    typeof a.tab === "string" &&
                    /^[a-z][a-z0-9-]{0,63}$/.test(a.tab) &&
                    (a.prepare === undefined ||
                      typeof a.prepare === "function"))))
            )
          )
            throw new Error("Invalid slot button");
          break;
        }
        case "group":
          if (
            typeof item.title !== "string" ||
            (item.create !== undefined &&
              (typeof item.create?.label !== "string" ||
                typeof item.create.run !== "function"))
          )
            throw new Error("Invalid group");
          check(item.items, depth + 1);
          break;
        case "text":
        case "code":
          if (typeof item.text !== "string") throw new Error("Invalid text");
          break;
        case "file":
          if (
            !readFiles ||
            !ctx.sessionId ||
            !item.path ||
            typeof item.path !== "string" ||
            /^(\/|[A-Za-z]:)|\\|(^|\/)\.\.(\/|$)/.test(item.path) ||
            (item.line !== undefined &&
              (!Number.isSafeInteger(item.line) || item.line < 1))
          )
            throw new Error(
              "Expected workspace.read and a relative file path in a session",
            );
          break;
        case "progress":
          if (
            typeof item.label !== "string" ||
            !Number.isFinite(item.max) ||
            !Number.isFinite(item.value) ||
            item.max <= 0
          )
            throw new Error("Invalid progress");
          break;
        default:
          throw new Error("Unknown UI slot item");
      }
    }
  };
  const items = row.view(ctx);
  check(items, 0);
  return items;
}
