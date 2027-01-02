import { expect, test } from "vitest";
import { stylesPartial } from "../../stylesSource";

const css = () => stylesPartial("screens/dashboard").replace(/\s+/g, " ");

function rule(selector: string): string {
  const found = new RegExp(
    `${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\{([^}]*)\\}`,
  ).exec(css());
  expect(found, selector).not.toBeNull();
  return found?.[1] ?? "";
}

test("the dashboard fills its shared dock instead of covering the chat itself", () => {
  const view = rule(".dashboard-view");
  expect(view).toMatch(/flex: 1 1 auto;/);
  expect(view).not.toMatch(/position: absolute;/);
  expect(rule(".dashboard-view .sessions-close")).toMatch(
    /color: var\(--text\);/,
  );
  expect(css()).not.toMatch(/dashboard-(?:new-chat|active|dialog)/);
});

test("the board body does not scroll", () => {
  const body = rule(".dashboard-body");
  expect(body).toMatch(/overflow: hidden;/);
  expect(body).not.toMatch(/overflow: auto;/);
});

test("a tall provider strip scrolls inside its own bounded height", () => {
  const providers = rule(".dashboard-providers");
  expect(providers).toMatch(/max-height: clamp\(96px, 32vh, 240px\);/);
  expect(providers).toMatch(/overflow-y: auto;/);
  expect(providers).toMatch(/overscroll-behavior: contain;/);
});

test("a column scrolls its own cards inside the height the board has left", () => {
  const columns = rule(".dashboard-columns");
  expect(columns).toMatch(/grid-template-rows: minmax\(0, 1fr\);/);
  expect(columns).toMatch(/min-height: 0;/);
  expect(columns).toMatch(/min-width: 0;/);
  expect(columns).toContain(
    "grid-template-columns: repeat(4, minmax(0, 1fr));",
  );
  expect(columns).not.toContain("overflow-x: auto;");
  const list = rule(".dashboard-column-list");
  expect(list).toMatch(/overflow: auto;/);
  expect(list).toMatch(/min-height: 0;/);
  expect(rule(".dashboard-column")).toMatch(/min-height: 0;/);
});

test("the stacked shell pans the board sideways; a tablet keeps no layout of its own", () => {
  // From the smallest phone to the edge of the stacked shell the board snaps
  // between statuses: nothing sits between it and the desktop's columns.
  expect(css()).not.toMatch(/@media \(min-width: 600px\)/);
  expect(css()).not.toMatch(/max-width: 959px/);
  expect(css()).not.toMatch(/max-width: 599px/);
});

test("long model and folder names do not push times or titles out of the card", () => {
  expect(rule(".dashboard-card-meta")).toContain("display: grid;");
  expect(rule(".dashboard-card-times")).toContain("grid-column: 1 / -1;");
  for (const selector of [
    ".dashboard-card-model-name",
    ".dashboard-card-repo-name, .dashboard-card-branch-name",
  ]) {
    expect(rule(selector)).toContain("text-overflow: ellipsis;");
  }
});

test("an unread card draws the quote's left bar in the theme accent", () => {
  expect(rule(".dashboard-card.is-unread")).toMatch(
    /border-left: 3px solid color-mix\(in srgb, var\(--accent\) 55%, transparent\);/,
  );
  expect(css()).not.toMatch(/\.dashboard-card-unread/);
});

test("renaming a card reuses the title's line box", () => {
  const line = rule(".dashboard-card-title, .dashboard-card-title-input");
  expect(line).toMatch(/font-size: 13px;/);
  expect(line).toMatch(/font-weight: 550;/);
  expect(line).toMatch(/line-height: 1.3;/);
  expect(line).toContain("white-space: nowrap;");
  expect(line).toContain("text-overflow: ellipsis;");
  expect(line).not.toContain("line-clamp");
  expect(rule(".dashboard-card-title.is-editing")).toMatch(
    /visibility: hidden;/,
  );
  const field = css().match(
    /\.dashboard-card-title-input \{([^}]*)\} \.dashboard-card-title-input:focus/,
  )?.[1];
  expect(field).toMatch(/position: absolute;/);
  expect(field).toMatch(/border: 0;/);
  expect(field).toMatch(/padding: 0;/);
  expect(field).toMatch(/margin: 0;/);
  expect(field).toMatch(/box-shadow: none;/);
  expect(field).not.toMatch(/appearance:/);
});

test("the dashboard title inherits the shared panel typography", () => {
  expect(rule(".dashboard-title")).toContain("font: inherit;");
  expect(rule(".dashboard-title")).not.toMatch(/font-size|letter-spacing/);
});

test("the directory and branch stay together at the start of one line", () => {
  const row = rule(".dashboard-card-workspace");
  expect(row).toContain("display: flex;");
  expect(row).toContain("gap: 8px;");
  expect(row).not.toMatch(/space-between|wrap/);
});

test("the stacked shell snaps to one status at a time and scrolls cards inside each list", () => {
  const narrow = css().split("@media (max-width: 1199px)")[1];
  expect(narrow).toMatch(
    /\.dashboard-columns \{[^}]*overflow-x: auto;[^}]*scroll-snap-type: x mandatory;/,
  );
  expect(narrow).toMatch(/\.dashboard-column \{[^}]*scroll-snap-align: start;/);
  expect(narrow).toMatch(/\.dashboard-column-list \{[^}]*overflow-y: auto;/);
});

test("limits stay in one scrollable row and card metadata has even spacing", () => {
  expect(rule(".dashboard-provider-list")).toContain("overflow-x: auto;");
  expect(rule(".dashboard-provider-list")).not.toContain("flex-wrap: wrap;");
  expect(rule(".dashboard-card-times")).not.toContain("margin-top");
  expect(rule(".dashboard-card-meta")).toContain("row-gap: 6px;");
});
