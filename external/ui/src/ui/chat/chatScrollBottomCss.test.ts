import { expect, test } from "vitest";
import { stylesSource } from "../../stylesSource";

const css = stylesSource();

function ruleBody(selector: string): string {
  const idx = css.indexOf(selector);
  expect(idx, `${selector} is missing from styles.scss`).toBeGreaterThan(-1);
  const open = css.indexOf("{", idx);
  const close = css.indexOf("}", open);
  return css.slice(open + 1, close);
}

// The button hangs off the top edge of the docked block, so it rides with the
// composer at every breakpoint instead of being placed against the viewport.
test("the scroll-to-bottom button sits above the composer, against its right edge", () => {
  const body = ruleBody(".chat-scroll-bottom {");
  expect(body).toMatch(/position:\s*absolute/);
  expect(body).toMatch(/bottom:\s*100%/);
  expect(body).toMatch(/right:\s*0/);
});

test("the button is a circle on the shared glass tokens, so every theme carries it", () => {
  const body = ruleBody(".chat-scroll-bottom {");
  expect(body).toMatch(/border-radius:\s*50%/);
  expect(body).toContain("var(--coddy-glass-panel-bg)");
  expect(body).toContain("var(--coddy-glass-panel-border)");
});

// A 34px circle wants a shadow of its own size, not the diffuse cast the full
// panel token (0 14px 44px) draws under a composer-sized card.
test("the circle lifts off the transcript on a small shadow, tuned per theme", () => {
  const body = ruleBody(".chat-scroll-bottom {");
  // The lift is one value named at the top of the stylesheet, one per canvas.
  expect(body).toMatch(/box-shadow:\s*\$float-lift;/);
  expect(css).toMatch(/\$float-lift:\s*0 3px 10px/);
  expect(body).not.toContain("var(--coddy-glass-panel-shadow)");
  expect(ruleBody('[data-theme="light"] .chat-scroll-bottom {')).toMatch(
    /box-shadow:\s*\$float-lift-light;/,
  );
});

// The node stays mounted for the whole chat: an unmounted button cannot
// animate its way out, and the reader should see it leave as well as arrive.
test("both states are a transition on one mounted node, not a mount and unmount", () => {
  const hidden = ruleBody(".chat-scroll-bottom {");
  expect(hidden).toMatch(/opacity:\s*0/);
  expect(hidden).toMatch(/pointer-events:\s*none/);
  expect(hidden).toMatch(/transition:/);

  const shown = ruleBody(".chat-scroll-bottom.is-visible {");
  expect(shown).toMatch(/opacity:\s*1/);
  expect(shown).toMatch(/pointer-events:\s*auto/);
  expect(shown).toMatch(/transition:/);
});

test("both transitions are dropped for readers who asked for less motion", () => {
  const block =
    /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.chat-scroll-bottom,\s*\.chat-scroll-bottom\.is-visible\s*\{[^}]*\}/m.exec(
      css,
    );
  expect(
    block,
    "no reduced-motion rule for .chat-scroll-bottom",
  ).not.toBeNull();
  expect(block![0]).toMatch(/transition:\s*none/);
});

// The docked composer block is fixed to the layout viewport's bottom on the
// stacked shell; an overlaying on-screen keyboard covers that bottom, so the
// block is lifted by the inset ChatScreen measures from the visual viewport.
test("the stacked shell's composer block sits on the keyboard inset", () => {
  const stacked = css.indexOf(
    "@media (max-width: 1199px)",
    css.indexOf(".chat-scroll-sticky-head"),
  );
  const at = css.indexOf(".chat-bottom:has(.composer-wrap-docked) {", stacked);
  expect(at, "the stacked composer block rule").toBeGreaterThan(-1);
  const body = css.slice(css.indexOf("{", at) + 1, css.indexOf("}", at));
  expect(body).toMatch(/position:\s*fixed/);
  expect(body).toMatch(/bottom:\s*var\(--coddy-keyboard-inset,\s*0px\)/);
});

// On a short landscape screen a grown composer reaches into the pinned
// title's band, and the controls standing over the card (the expand circle
// among them) must still take the tap: the block stacks above the sticky
// head, under the portalled sheets that open out of it.
test("the stacked docked composer stacks over the pinned title, under the sheets", () => {
  const zOf = (selector: string, from: number): number => {
    const at = css.indexOf(selector, from);
    expect(at, `${selector} is missing`).toBeGreaterThan(-1);
    const body = css.slice(css.indexOf("{", at) + 1, css.indexOf("}", at));
    const z = /z-index:\s*(\d+)/.exec(body);
    expect(z, `${selector} has no z-index`).not.toBeNull();
    return Number(z![1]);
  };
  const stacked = css.indexOf("/* Sticks below the fixed top rail");
  expect(stacked).toBeGreaterThan(-1);
  const head = zOf(".chat-scroll-sticky-head {", stacked);
  const block = zOf(".chat-bottom:has(.composer-wrap-docked) {", stacked);
  const sheet = zOf(".context-breakdown-menu--sheet {", 0);
  const portal = zOf(".slash-menu--portal {", stacked);
  expect(block).toBeGreaterThan(head);
  expect(block).toBeLessThan(sheet);
  expect(block).toBeLessThan(portal);
});
