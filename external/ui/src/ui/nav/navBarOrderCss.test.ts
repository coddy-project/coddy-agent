import { expect, test } from "vitest";
import { stylesPartial } from "../../stylesSource";

/**
 * The top bar of a phone and a tablet reads Dashboard, History, the Scheduler,
 * the environment, the swarm and then More. Dashboard is marked up after
 * History, and the rail keeps the environment at its foot, below the swarm, so
 * the row is ordered rather than mirrored in the markup. jsdom paints nothing,
 * so a vitest that renders NavRail cannot see the order these rules give.
 */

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

test("the dashboard stands before history in the phone bar", () => {
  expect(
    ruleBody(
      '.rail-middle > .rail-tip-host:has([data-testid="nav-dashboard"])',
    ),
  ).toContain("order: -1");
});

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
