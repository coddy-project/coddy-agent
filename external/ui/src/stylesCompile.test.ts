import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import * as sass from "sass";
import { stylesEntryPath } from "./stylesSource";

// The stylesheet is SCSS: the source-reading *Css.test.ts suites grep the text,
// so nothing else in this suite would catch a stylesheet Sass no longer parses.
// This is the one place that compiles it the way `vite build` does: from the
// entry, which loads its partials with @use.
const abstracts = readFileSync(
  join(stylesEntryPath, "..", "styles", "_abstracts.scss"),
  "utf8",
);

describe("styles.scss compiles through Sass", () => {
  const compiled = sass.compile(stylesEntryPath);

  const extensions = readFileSync(
    join(stylesEntryPath, "..", "ui/extensions/extensions.css"),
    "utf8",
  );

  it.each([
    "workspace-modal",
    "provider-picker-panel",
    "tour-bubble",
    "statistics-sheet",
    "extension-window",
    "extension-panel--full .extension-panel-box",
    "markup-dialog",
    "docs-lightbox",
    "git-dialog",
    "confirm-dialog",
  ])("uses the theme panel surface for .%s", (name) => {
    const css = name.startsWith("extension-") ? extensions : compiled.css;
    const selector = name.replaceAll(".", "\\.");
    const rule = new RegExp(`^\\.${selector} \\{([^}]*)\\}`, "m").exec(css);
    expect(rule?.[1]).toContain("background: var(--coddy-glass-panel-bg)");
    expect(rule?.[1]).toMatch(
      /^\s*backdrop-filter:\s*var\(--coddy-glass-panel-backdrop\);/m,
    );
  });

  it("keeps the Canvas permission panel opaque in the theme panel colour", () => {
    const rules = compiled.css.match(/\.canvas-trust \{[^}]*\}/g)?.join("\n");
    expect(rules).toContain("background: var(--bg)");
    expect(rules).toMatch(
      /background: rgb\(from var\(--coddy-glass-panel-bg\) r g b\s*\/\s*1\)/,
    );
  });

  it("produces the stylesheet the browser receives", () => {
    expect(compiled.css).toContain(":root");
    expect(compiled.css).toMatch(/--radius:\s*14px/);
  });

  it("keeps the quoted monospace stack when the SCSS variable expands", () => {
    expect(compiled.css).toMatch(
      /--coddy-md-inline-code-font:[^;]*"Liberation Mono"/,
    );
    expect(compiled.css).toMatch(
      /font-family:[^;]*"Liberation Mono", "Courier New", monospace/,
    );
  });

  // Sass evaluates nothing inside a custom property without an interpolation,
  // so a helper written there bare reaches the browser as a broken value.
  it("leaves no Sass helper in the CSS", () => {
    expect(compiled.css).not.toMatch(/mix-text\(|\$[a-z]/);
  });

  it("expands mix-text() back into the color-mix() ladder", () => {
    expect(abstracts).toContain("@function mix-text(");
    expect(compiled.css).toMatch(
      /color-mix\(in srgb, var\(--text\) \d+%, var\(--coddy-blend-base\)\)/,
    );
  });
});
