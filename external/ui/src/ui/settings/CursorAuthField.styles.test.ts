import { expect, test } from "vitest";
import { stylesSource } from "../../stylesSource";

test("Cursor account actions stay compact inside a settings row", () => {
  const css = stylesSource();
  const action = css.match(/\.provider-auth__action\s*\{([^}]*)\}/)?.[1] ?? "";

  expect(action).toMatch(/\bwidth:\s*fit-content\s*;/);
  expect(action).toMatch(/\bmax-width:\s*100%\s*;/);
});
