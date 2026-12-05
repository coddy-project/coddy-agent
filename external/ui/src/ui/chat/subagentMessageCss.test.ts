import { expect, test } from "vitest";
import { stylesSource } from "../../stylesSource";

const css = stylesSource();

function ruleBody(selector: string): string {
  // Anchored on a line start so a descendant rule carrying the same class
  // (.subagent-message-box.is-expanded .subagent-message-input) is not found
  // first.
  const idx = css.indexOf(`\n${selector}`);
  expect(idx, `${selector} is missing from styles.scss`).toBeGreaterThan(-1);
  const open = css.indexOf("{", idx);
  const close = css.indexOf("}", open);
  return css.slice(open + 1, close);
}

test("the message box reuses the composer's glass card tokens", () => {
  const body = ruleBody(".subagent-message-box {");
  expect(body).toContain("var(--coddy-glass-panel-radius)");
  expect(body).toContain("var(--coddy-glass-panel-border)");
  expect(body).toContain("var(--coddy-glass-panel-bg)");
});

test("the field cannot be resized out of the card", () => {
  const body = ruleBody(".subagent-message-input {");
  expect(body).toContain("resize: none");
  expect(body).toContain("min-width: 0");
});

test("the refusal line uses the danger token", () => {
  expect(ruleBody(".subagent-message-error {")).toContain("var(--coddy-danger");
});
