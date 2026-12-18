import { expect, test, vi } from "vitest";
import {
  EXTENSION_FEATURES,
  fetchExtensionHostInfo,
  unsupportedAPIFromError,
  validateExtensionCompatibility,
  type ExtensionHostInfo,
} from "./hostCompatibility";

test("installation errors use the remote host's API range", () => {
  expect(
    unsupportedAPIFromError(
      "invalid extension: extension api 5 is not supported; this Coddy supports api 1 to 3",
    ),
  ).toEqual({ requested: "5", max: "3" });
  expect(
    unsupportedAPIFromError(
      "invalid extension: manifest.json is missing or invalid",
    ),
  ).toBeNull();
});

const info: ExtensionHostInfo = {
  sdk_version: 1,
  coddy_version: "1.4.23",
  features: EXTENSION_FEATURES,
};

test("required features and the Coddy engine range are checked together", () => {
  expect(() =>
    validateExtensionCompatibility(
      {
        required_features: ["composer.controls", "stream.text"],
        engines: { coddy: ">=1.4.0 <2.0.0" },
      },
      info,
    ),
  ).not.toThrow();
  expect(() =>
    validateExtensionCompatibility(
      { required_features: ["composer.controls", "future.feature"] },
      info,
    ),
  ).toThrow(/future\.feature/);
  expect(() =>
    validateExtensionCompatibility(
      { engines: { coddy: ">=1.5.0 <2.0.0" } },
      info,
    ),
  ).toThrow(/1\.4\.23/);
  expect(() =>
    validateExtensionCompatibility({ engines: { coddy: "not a range" } }, info),
  ).toThrow(/engines\.coddy/);
});

test("host info includes backend features advertised by the server", async () => {
  const read = await fetchExtensionHostInfo(async () =>
    Response.json({
      version: "1.4.23",
      extension_features: ["backend.wazero", "assets.bytes"],
    }),
  );
  expect(read.features).toContain("backend.wazero");
  expect(read.features).toContain("assets.bytes");
  expect(read.features).toContain("ui.pages");
});

test("host info exposes the SDK version, server version and stable feature list", async () => {
  const request = vi.fn(async () => Response.json({ version: "1.4.23" }));
  const read = await fetchExtensionHostInfo(request);
  expect(read).toEqual(info);
  expect(read.features).not.toBe(EXTENSION_FEATURES);
  expect(read.features).toEqual(EXTENSION_FEATURES);
});
