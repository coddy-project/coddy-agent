import { describe, expect, test } from "vitest";
import {
  compactionSettingsFromConfig,
  DEFAULT_COMPACT_THRESHOLD_PERCENT,
} from "./compactionSettings";

describe("compactionSettingsFromConfig", () => {
  test("a missing block defaults to enabled, automatic, 95 percent", () => {
    expect(compactionSettingsFromConfig(undefined)).toEqual({
      enabled: true,
      autoEnabled: true,
      threshold: DEFAULT_COMPACT_THRESHOLD_PERCENT,
    });
    expect(DEFAULT_COMPACT_THRESHOLD_PERCENT).toBe(95);
  });

  test("an empty block behaves as the default", () => {
    expect(compactionSettingsFromConfig({})).toEqual({
      enabled: true,
      autoEnabled: true,
      threshold: 95,
    });
  });

  test("the master switch off turns the automatic trigger off too", () => {
    const read = compactionSettingsFromConfig({ enable: false });
    expect(read.enabled).toBe(false);
    expect(read.autoEnabled).toBe(false);
  });

  test("the master switch off wins over an explicit auto_enable", () => {
    const read = compactionSettingsFromConfig({
      enable: false,
      auto_enable: true,
    });
    expect(read.enabled).toBe(false);
    expect(read.autoEnabled).toBe(false);
  });

  test("auto_enable off alone keeps manual compaction enabled", () => {
    const read = compactionSettingsFromConfig({ auto_enable: false });
    expect(read.enabled).toBe(true);
    expect(read.autoEnabled).toBe(false);
  });

  test("both switches on keep automatic compaction on", () => {
    const read = compactionSettingsFromConfig({
      enable: true,
      auto_enable: true,
    });
    expect(read.enabled).toBe(true);
    expect(read.autoEnabled).toBe(true);
  });

  test("an explicit threshold is respected, 80 included", () => {
    expect(
      compactionSettingsFromConfig({ threshold_percent: 80 }).threshold,
    ).toBe(80);
    expect(
      compactionSettingsFromConfig({ threshold_percent: 1 }).threshold,
    ).toBe(1);
    expect(
      compactionSettingsFromConfig({ threshold_percent: 100 }).threshold,
    ).toBe(100);
  });

  test("a missing or out-of-range threshold falls back to 95", () => {
    expect(compactionSettingsFromConfig({}).threshold).toBe(95);
    expect(
      compactionSettingsFromConfig({ threshold_percent: 0 }).threshold,
    ).toBe(95);
    expect(
      compactionSettingsFromConfig({ threshold_percent: 101 }).threshold,
    ).toBe(95);
    expect(
      compactionSettingsFromConfig({ threshold_percent: "abc" }).threshold,
    ).toBe(95);
  });
});
