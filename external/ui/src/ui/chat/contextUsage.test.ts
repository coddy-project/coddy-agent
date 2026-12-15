import { describe, expect, it } from "vitest";
import {
  contextLimitForSessionModel,
  contextUsagePercent,
  contextUsedTokens,
  withContextUsedTokens,
} from "./contextUsage";

describe("contextUsagePercent", () => {
  it("uses estimatedTotal over max context", () => {
    expect(
      contextUsagePercent(128000, {
        systemPrompt: 851,
        toolDefinitions: 1950,
        rules: 14867,
        skills: 45,
        conversation: 6074,
        estimatedTotal: 23787,
      }),
    ).toBeCloseTo(18.58359375, 4);
  });

  it("uses projected window usage without changing raw category shares", () => {
    const breakdown = {
      systemPrompt: 100,
      conversation: 400,
      estimatedTotal: 500,
      windowUsage: 800,
    };
    expect(contextUsedTokens(breakdown)).toBe(800);
    expect(contextUsagePercent(1000, breakdown)).toBe(80);
    expect(contextUsedTokens({ ...breakdown, windowUsage: 0 })).toBe(0);
    expect(withContextUsedTokens(breakdown, 900)).toMatchObject({
      conversation: 400,
      estimatedTotal: 500,
      windowUsage: 900,
    });
  });

  it("returns 0 without breakdown", () => {
    expect(contextUsagePercent(128000, null)).toBe(0);
  });

  it("sums parts when estimatedTotal missing", () => {
    expect(
      contextUsedTokens({
        systemPrompt: 100,
        toolDefinitions: 200,
        conversation: 300,
      }),
    ).toBe(600);
  });

  it("replaces stale pre-compaction usage while preserving category totals", () => {
    expect(
      withContextUsedTokens(
        {
          systemPrompt: 1000,
          toolDefinitions: 2000,
          conversation: 147000,
          estimatedTotal: 150000,
        },
        42000,
      ),
    ).toMatchObject({
      systemPrompt: 1000,
      toolDefinitions: 2000,
      conversation: 147000,
      estimatedTotal: 150000,
      windowUsage: 42000,
    });
  });
});

describe("contextLimitForSessionModel", () => {
  const models = [
    { id: "agent", ownedBy: "coddy", maxContextTokens: 128000 },
    { id: "alpha/first", maxContextTokens: 111000 },
    { id: "zeta/child", maxContextTokens: 128000 },
  ];

  it("uses the stats window when it names this model", () => {
    expect(
      contextLimitForSessionModel({
        model: "zeta/child",
        models,
        sessionWindow: { model: "zeta/child", tokens: 200000 },
      }),
    ).toBe(200000);
  });

  it("uses the model's own row when the stats window names another model", () => {
    expect(
      contextLimitForSessionModel({
        model: "zeta/child",
        models,
        sessionWindow: { model: "alpha/first", tokens: 111000 },
      }),
    ).toBe(128000);
  });

  it("returns null when the model is not a configured backend", () => {
    expect(
      contextLimitForSessionModel({
        model: "missing/model",
        models,
        sessionWindow: { model: "missing/model", tokens: 200000 },
      }),
    ).toBeNull();
    expect(
      contextLimitForSessionModel({
        model: "agent",
        models,
        sessionWindow: { model: "agent", tokens: 128000 },
      }),
    ).toBeNull();
  });

  it("falls back to 128000 only for a listed model with no window of its own", () => {
    expect(
      contextLimitForSessionModel({
        model: "zeta/child",
        models: [{ id: "zeta/child" }],
      }),
    ).toBe(128000);
  });
});
