import { expect, test } from "vitest";
import {
  SHELL_STACK_MAX_WIDTH_PX,
  shellStackMaxWidthMediaQuery,
  WIDE_RAIL_MIN_WIDTH_PX,
  wideRailMinWidthMediaQuery,
} from "./shellBreakpoint";

test("shell stack breakpoint matches CSS tier (1199 / 1200)", () => {
  expect(SHELL_STACK_MAX_WIDTH_PX).toBe(1199);
  expect(shellStackMaxWidthMediaQuery).toBe("(max-width: 1199px)");
});

test("the wide tier starts at 1920px", () => {
  expect(WIDE_RAIL_MIN_WIDTH_PX).toBe(1920);
  expect(wideRailMinWidthMediaQuery).toBe("(min-width: 1920px)");
});

test("the tiers come in order: mobile, desktop, wide", () => {
  expect(SHELL_STACK_MAX_WIDTH_PX).toBeLessThan(WIDE_RAIL_MIN_WIDTH_PX);
});
