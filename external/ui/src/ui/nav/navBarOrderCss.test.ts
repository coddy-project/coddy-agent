import { expect, test } from "vitest";
import { stylesPartial } from "../../stylesSource";

/** The stacked bar orders the environment before the swarm and More last. */

const stacked = stylesPartial("shell/stacked");

function ruleBody(selector: string): string {
  const idx = stacked.indexOf(`${selector} {`);
  expect(
    idx,
    `${selector} is missing from the stacked shell partial`,
  ).toBeGreaterThan(-1);
  const open = stacked.indexOf("{", idx);
  return stacked
    .slice(open + 1, stacked.indexOf("}", open))
    .replace(/\s+/g, " ");
}

test("the environment stands before the swarm in the phone bar", () => {
  expect(ruleBody(".rail-middle > .rail-env-host")).toContain("order: 3");
});

test("the swarm follows the environment", () => {
  expect(
    ruleBody('.rail-middle > .rail-tip-host:has([data-testid="nav-swarm"])'),
  ).toContain("order: 4");
});

test("More is the last control of the bar", () => {
  expect(ruleBody(".rail-middle > .rail-more-host")).toContain("order: 5");
});

test("the desktop environment has the same gap above it as below New Chat", () => {
  const rail = stylesPartial("shell/rail").replace(/\s+/g, " ");
  expect(rail).toContain(
    ".rail-new-chat-host { margin-block: var(--rail-action-gap);",
  );
  expect(rail).toContain(
    ".rail-env-host { margin-block-start: var(--rail-action-gap);",
  );
});
