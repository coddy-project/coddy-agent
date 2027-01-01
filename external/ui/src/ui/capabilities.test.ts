import { describe, expect, test } from "vitest";
import {
  capabilityOf,
  capabilitiesOfInfo,
  capabilityBlocked,
  commandCapability,
  commandRestriction,
  worktreeRestriction,
} from "./capabilities";

describe("target capabilities", () => {
  test("distinguishes an older server from a capability-aware server", () => {
    expect(capabilitiesOfInfo({})).toEqual({ status: "legacy" });
    expect(capabilitiesOfInfo({ capabilities: {} })).toEqual({
      status: "ready",
    });
  });
  test("recognizes remote forwarding independently", () => {
    expect(
      capabilityOf(
        capabilitiesOfInfo({ capabilities: { remoteForward: "policy" } }),
        "remoteForward",
      ),
    ).toBe("policy");
  });
  test("rejects a pending worktree choice when the target cannot be checked or denies it", () => {
    expect(worktreeRestriction({ status: "loading" }, true)).toBe("loading");
    expect(worktreeRestriction({ status: "failed" }, true)).toBe("failed");
    expect(
      worktreeRestriction({ status: "ready", worktree: "missing" }, true),
    ).toBe("missing");
    expect(worktreeRestriction({ status: "legacy" }, true)).toBeNull();
    expect(
      worktreeRestriction({ status: "ready", worktree: "missing" }, false),
    ).toBeNull();
  });
  test("reads only recognized statuses and keeps omitted or future values unknown", () => {
    const caps = capabilitiesOfInfo({
      capabilities: {
        git: "missing",
        terminal: "available",
        acp: "future",
        shell: null,
      },
    });
    expect(capabilityOf(caps, "git")).toBe("missing");
    expect(capabilityOf(caps, "terminal")).toBe("available");
    expect(capabilityOf(caps, "acp")).toBe("unknown");
    expect(capabilityOf(caps, "shell")).toBe("unknown");
    expect(capabilityOf(capabilitiesOfInfo(null), "git")).toBe("unknown");
  });

  test("blocks explicit denials but preserves compatibility for unknown servers", () => {
    for (const status of [
      "missing",
      "policy",
      "forbidden",
      "unsupported",
    ] as const) {
      expect(capabilityBlocked(status)).toBe(true);
    }
    expect(capabilityBlocked("available")).toBe(false);
    expect(capabilityBlocked("unknown")).toBe(false);
  });
  test.each([
    ["cursor", "cursor-agent acp"],
    ["acp", "pi --mode acp"],
  ])(
    "detects a missing preset executable in %s command %s",
    (type, command) => {
      const caps = { cursor: "missing", pi: "missing" } as const;
      expect(commandRestriction(caps, type, command)).toBe("missing");
      expect(commandRestriction(caps, type, `/opt/${command}`)).toBeNull();
      expect(commandRestriction(caps, "acp", "pi-acp")).toBeNull();
    },
  );
  test("a missing default does not prevent a custom command, but policy does", () => {
    expect(
      commandCapability({ cursor: "missing" }, "cursor", "agent acp"),
    ).toBe("missing");
    expect(commandCapability({ cursor: "missing" }, "cursor", "my-agent")).toBe(
      "unknown",
    );
    expect(commandCapability({ acp: "policy" }, "cursor", "my-agent")).toBe(
      "policy",
    );
  });
});
