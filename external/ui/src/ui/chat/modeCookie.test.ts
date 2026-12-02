import { expect, test } from "vitest";
import {
  CODDY_MODE_COOKIE,
  readModeCookie,
  writeModeCookie,
} from "./modeCookie";

test("write then read mode cookie", () => {
  document.cookie = `${CODDY_MODE_COOKIE}=; Max-Age=0; Path=/`;
  Object.defineProperty(window, "location", {
    value: new URL("http://127.0.0.1:5173/"),
    configurable: true,
  });
  writeModeCookie("ask");
  expect(readModeCookie()).toBe("ask");
});
