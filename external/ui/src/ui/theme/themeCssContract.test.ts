import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test } from "vitest";
import { ExtensionThemeRegistry } from "../extensions/themeRegistry";
import { readAppliedUiTheme } from "./uiTheme";
import { UI_THEME_IDS } from "./themeCookie";
import { stylesSource } from "../../stylesSource";

function cssText(): string {
  return stylesSource();
}

// The dark theme's accent written as a number painted the frames, rings and glows
// of every other theme purple: a focused field, the active item of the rail, Save.
test("no stylesheet but the dark palette names the dark theme's accent", () => {
  const stylesDir = join(
    dirname(fileURLToPath(import.meta.url)),
    "../../styles",
  );
  const named: string[] = [];
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) walk(path);
      else if (entry.name.endsWith(".scss") && entry.name !== "_dark.scss") {
        const text = readFileSync(path, "utf8");
        if (/rgba?\(\s*147,\s*51,\s*234|#9333ea/i.test(text))
          named.push(entry.name);
      }
    }
  };
  walk(stylesDir);
  expect(named).toEqual([]);
});

// A light accent (Nord, Rose Pine) cannot carry white text: what stands on a strong
// accent ground takes the colour each theme names for it.
test("text on a strong accent ground takes the theme's colour for it", () => {
  const css = cssText();
  for (const selector of [
    ".settings-btn-primary.is-dirty {",
    ".workspace-modal-btn--primary {",
    ".question-tool-offer-row--taken .question-prompt-bubble {",
  ]) {
    const at = css.indexOf(selector);
    expect(at, selector).toBeGreaterThanOrEqual(0);
    expect(css.slice(at, css.indexOf("}", at)), selector).toContain(
      "color: var(--coddy-on-accent-fg)",
    );
  }
});

test("canvas background uses theme variables", () => {
  const css = cssText();
  expect(css).toMatch(/--coddy-canvas-gradient-bottom:/);
  expect(css).toMatch(
    /background-color:\s*var\(--coddy-canvas-gradient-bottom\)/,
  );
});

test("desktop canvas follows the dynamic viewport in Firefox", () => {
  const css = cssText();
  expect(css).toMatch(/html,\s*body,\s*#root\s*\{[^}]*height:\s*100%/s);
  expect(css).toMatch(/\.shell\s*\{[^}]*height:\s*100dvh/s);
  expect(css).toMatch(/\.rail-column\s*\{[^}]*height:\s*100dvh/s);
});

test("light composer vignette blends into the canvas instead of darkening it", () => {
  const css = cssText();
  const rule = css.match(
    /\[data-theme="light"\]\s+\.chat-bottom:has\(\.composer-wrap-docked\)::before\s*\{[^}]*\}/s,
  );
  expect(rule?.[0]).toMatch(/var\(--coddy-canvas-gradient-bottom\)/);
  expect(rule?.[0]).not.toMatch(/rgba\(11,\s*11,\s*12/);
});

test("index.html bootstraps theme before paint", () => {
  const html = readFileSync(
    join(dirname(fileURLToPath(import.meta.url)), "../../index.html"),
    "utf8",
  );
  expect(html).toContain("coddy_ui_theme");
  expect(html).toContain("dataset.theme");
});

test("each theme block defines --accent", () => {
  const css = cssText();
  for (const t of UI_THEME_IDS) {
    const block = new RegExp(
      `\\[data-theme="${t}"\\][^{]*\\{[^}]*--accent:[^}]*\\}`,
      "s",
    );
    expect(css, `${t} should have --accent`).toMatch(block);
  }
});

test("language select fills narrow settings without overflow", () => {
  const rule = cssText().match(
    /\.appearance-language-select\s*\{[^}]*\}/s,
  )?.[0];
  expect(rule).toMatch(/width:\s*100%/);
  expect(rule).toMatch(/min-width:\s*0/);
  expect(rule).toMatch(/min-height:\s*40px/);
});

test("built-in syntax palettes cover every registered theme", () => {
  const css = cssText();
  for (const id of UI_THEME_IDS) {
    const palette = css.match(
      new RegExp(`\\[data-theme="${id}"\\]\\s*\\{[^}]+`),
    )?.[0];
    for (const role of [
      "comment",
      "keyword",
      "string",
      "number",
      "title",
      "attribute",
      "type",
      "meta",
      "deletion",
    ]) {
      expect(palette, id).toContain(`--syntax-${role}:`);
    }
  }
});

test("a manifest theme switches the accent and syntax palette together", async () => {
  const registry = new ExtensionThemeRegistry();
  const previous = readAppliedUiTheme();
  const root = document.documentElement;
  const theme = "ext:sample/dunes";
  try {
    await registry.prepare(
      [{ id: "sample", enabled: true, sha256: "test" }],
      async (_, path) =>
        path === "manifest.json"
          ? JSON.stringify({
              themes: [{ id: "dunes", name: "Dunes", styles: ["dunes.css"] }],
            })
          : `[data-theme="${theme}"] { --accent: #c4a7e7; --syntax-keyword: #ffc022; }`,
    );
    await registry.apply(theme);
    const style = getComputedStyle(root);
    expect(style.getPropertyValue("--accent").trim()).toBe("#c4a7e7");
    expect(style.getPropertyValue("--syntax-keyword").trim()).toBe("#ffc022");
  } finally {
    await registry.apply(previous);
    registry.clear();
  }
});

test("light panel buttons use a faint tint and darken slightly on interaction", () => {
  const css = cssText().replace(/\s+/g, " ");
  expect(css).toContain(
    '[data-theme="light"] .sessions-filter-trigger, [data-theme="light"] .sessions-close { background: var(--coddy-surface-muted);',
  );
  for (const state of [
    ".sessions-filter-trigger:hover",
    ".sessions-filter-trigger:focus-visible",
    ".sessions-filter-trigger.is-open",
    ".sessions-close:hover",
    ".sessions-close:focus-visible",
    '.statistics-view .statistics-filter-trigger[aria-expanded="true"]',
  ]) {
    const start = css.indexOf(`[data-theme="light"] ${state}`);
    expect(start, state).toBeGreaterThanOrEqual(0);
    expect(css.slice(start, css.indexOf("}", start))).toContain(
      "background: mix-text(10%);",
    );
  }
});
