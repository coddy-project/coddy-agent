import { expect, test } from "vitest";
import { stylesPartial } from "../../stylesSource";

// The board used to scroll as one page, so a long column carried the title,
// the provider strip and the other columns with it. Each column now scrolls
// its own cards. The five columns stay in one row and scroll sideways when
// they do not fit. Renaming lays the title's own line over itself, so one
// line and two lines keep the same height and the same wrap.

const css = () => stylesPartial("screens/dashboard").replace(/\s+/g, " ");

function rule(selector: string): string {
  const found = new RegExp(
    `${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\{([^}]*)\\}`,
  ).exec(css());
  expect(found, selector).not.toBeNull();
  return found?.[1] ?? "";
}

test("the board is a page of its own, and its close control follows the text colour", () => {
  const view = rule(".dashboard-view");
  expect(view).toMatch(/position: absolute;/);
  expect(view).toMatch(/inset: 0;/);
  expect(view).toMatch(/color: var\(--text\);/);
  // Not a window floating over the chat: no glass sheet and no chrome.
  expect(view).not.toMatch(/coddy-glass-panel/);
  expect(view).not.toMatch(/border-radius/);
  expect(view).not.toMatch(/box-shadow/);
  const close = rule(
    ".dashboard-view .sessions-close, .dashboard-dialog .sessions-close",
  );
  expect(close).toMatch(/color: var\(--text\);/);
  expect(close).not.toMatch(/rgba\(20, 20, 22/);
});

test("the board body does not scroll", () => {
  const body = rule(".dashboard-body");
  expect(body).toMatch(/overflow: hidden;/);
  expect(body).not.toMatch(/overflow: auto;/);
});

test("a tall provider strip scrolls inside its own bounded height", () => {
  const providers = rule(".dashboard-providers");
  expect(providers).toMatch(/max-height: clamp\(96px, 28vh, 240px\);/);
  expect(providers).toMatch(/overflow-y: auto;/);
  expect(providers).toMatch(/overscroll-behavior: contain;/);
});

test("a column scrolls its own cards inside the height the board has left", () => {
  const columns = rule(".dashboard-columns");
  expect(columns).toMatch(/grid-template-rows: minmax\(0, 1fr\);/);
  expect(columns).toMatch(/min-height: 0;/);
  expect(columns).toMatch(/min-width: 0;/);
  expect(columns).toMatch(/overflow-x: auto;/);
  expect(columns).toMatch(/overflow-y: hidden;/);
  expect(columns).toMatch(
    /grid-template-columns: repeat\(5, minmax\(240px, 1fr\)\);/,
  );
  const list = rule(".dashboard-column-list");
  expect(list).toMatch(/overflow: auto;/);
  expect(list).toMatch(/min-height: 0;/);
  expect(rule(".dashboard-column")).toMatch(/min-height: 0;/);
  const sheet = css();
  expect(sheet).not.toMatch(/grid-template-columns: repeat\(2,/);
  expect(sheet).not.toMatch(/grid-template-columns: minmax\(0, 1fr\)/);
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
  expect(line).toMatch(/display: -webkit-box;/);
  expect(line).toMatch(/-webkit-line-clamp: 2;/);
  expect(line).toMatch(/overflow-wrap: anywhere;/);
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
