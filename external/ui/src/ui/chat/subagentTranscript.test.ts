import { describe, expect, test } from "vitest";
import { parseSubagentTranscriptMeta } from "./subagentTranscript";

describe("parseSubagentTranscriptMeta", () => {
  test("an ordinary session carries no marker", () => {
    expect(parseSubagentTranscriptMeta({})).toBeNull();
    expect(parseSubagentTranscriptMeta(undefined)).toBeNull();
    expect(parseSubagentTranscriptMeta(null)).toBeNull();
    expect(
      parseSubagentTranscriptMeta({ subagent: null, readOnly: false }),
    ).toBeNull();
  });

  test("direct messaging requires a positive server capability", () => {
    expect(
      parseSubagentTranscriptMeta({ subagent: { directMessage: true } })
        ?.directMessage,
    ).toBe(true);
    expect(
      parseSubagentTranscriptMeta({ subagent: { directMessage: "true" } })
        ?.directMessage,
    ).toBeUndefined();
  });

  test("reads and trims the child marker", () => {
    expect(
      parseSubagentTranscriptMeta({
        subagent: {
          parentSessionId: " s_parent ",
          name: "explore",
          taskId: "bg_3",
        },
        readOnly: true,
      }),
    ).toEqual({ parentSessionId: "s_parent", name: "explore", taskId: "bg_3" });
  });

  test("keeps the effective model from the messages response", () => {
    expect(
      parseSubagentTranscriptMeta({
        subagent: {
          parentSessionId: "s_parent",
          name: "explore",
          taskId: "bg_3",
        },
        readOnly: true,
        model: " neuraldeep/qwen3.8-27b ",
      }),
    ).toEqual({
      parentSessionId: "s_parent",
      name: "explore",
      taskId: "bg_3",
      model: "neuraldeep/qwen3.8-27b",
    });
  });

  test("a bare readOnly flag still locks the composer", () => {
    expect(parseSubagentTranscriptMeta({ readOnly: true })).toEqual({
      parentSessionId: "",
      name: "",
      taskId: "",
    });
  });

  test("non-string fields read as empty", () => {
    expect(
      parseSubagentTranscriptMeta({
        subagent: { parentSessionId: 12, name: null, taskId: undefined },
      }),
    ).toEqual({ parentSessionId: "", name: "", taskId: "" });
  });

  test("reads the scheduler origin of a run", () => {
    expect(
      parseSubagentTranscriptMeta({
        subagent: {
          parentSessionId: "sess_job",
          name: "nightly",
          taskId: "bg_2",
          scheduler: { jobId: " nightly ", trigger: "cron" },
        },
        readOnly: true,
      }),
    ).toEqual({
      parentSessionId: "sess_job",
      name: "nightly",
      taskId: "bg_2",
      scheduler: { jobId: "nightly", trigger: "cron" },
    });
  });

  test("the session of a scheduler job is read-only and names its job", () => {
    expect(
      parseSubagentTranscriptMeta({
        readOnly: true,
        schedulerJob: { jobId: "nightly" },
      }),
    ).toEqual({
      parentSessionId: "",
      name: "",
      taskId: "",
      scheduler: { jobId: "nightly", trigger: "" },
      jobSession: true,
    });
  });
});

test("reads the child's effective reasoning level next to its model", () => {
  expect(
    parseSubagentTranscriptMeta({
      readOnly: true,
      model: "codex/gpt-6.1-sol",
      selectedReasoning: " high ",
    }),
  ).toMatchObject({ model: "codex/gpt-6.1-sol", reasoning: "high" });
  expect(
    parseSubagentTranscriptMeta({
      readOnly: true,
      model: "local/qwen",
      selectedReasoning: "",
    }),
  ).not.toHaveProperty("reasoning");
});

test("reads the child's scoped settings rather than configured permission", () => {
  expect(
    parseSubagentTranscriptMeta({
      subagent: { directMessage: true },
      mode: "agent",
      settings: {
        mode: " plan ",
        permissionMode: " ask ",
        reasoningChoices: [" low ", null, "high", ""],
      },
    }),
  ).toMatchObject({
    mode: "plan",
    permissionMode: "ask",
    reasoningChoices: ["low", "high"],
  });
  const older = parseSubagentTranscriptMeta({ readOnly: true, mode: "ask" });
  expect(older?.mode).toBe("ask");
  expect(older).not.toHaveProperty("permissionMode");
});

test("retains conditional settings from the child's snapshot", () => {
  expect(
    parseSubagentTranscriptMeta({
      subagent: { directMessage: true },
      settings: {
        toolset: " child-tools ",
        toolsetChoices: ["child-tools", "default", null],
        serviceTier: " fast ",
        serviceTierChoices: ["default", "fast", ""],
      },
    }),
  ).toMatchObject({
    toolset: "child-tools",
    toolsetChoices: ["child-tools", "default"],
    serviceTier: "fast",
    serviceTierChoices: ["default", "fast"],
  });
});
