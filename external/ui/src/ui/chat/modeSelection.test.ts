import { expect, test } from "vitest";
import {
  pickDefaultModeForNewChat,
  sessionScopedModeCommand,
} from "./modeSelection";

const modes = ["agent", "plan", "ask"] as const;

test("new chat prefers the remembered mode while it is offered", () => {
  expect(pickDefaultModeForNewChat(modes, "plan")).toBe("plan");
});

test("new chat without a remembered mode starts in agent", () => {
  expect(pickDefaultModeForNewChat(modes, null)).toBe("agent");
  expect(pickDefaultModeForNewChat(modes, "  ")).toBe("agent");
});

test("new chat ignores a remembered mode the server no longer offers", () => {
  expect(pickDefaultModeForNewChat(modes, "removed-mode")).toBe("agent");
  expect(pickDefaultModeForNewChat([], "plan")).toBe("agent");
});

test("new chat on a list with no agent takes the first mode it offers", () => {
  expect(pickDefaultModeForNewChat(["debug", "review"], "gone")).toBe("debug");
});

test("sessionScopedModeCommand reads a session-scoped pick", () => {
  expect(sessionScopedModeCommand("/plan")).toBe("plan");
  expect(sessionScopedModeCommand("/ask")).toBe("ask");
  expect(sessionScopedModeCommand("/agent review this")).toBe("agent");
  expect(sessionScopedModeCommand("  /plan draft the migration")).toBe("plan");
});

test("sessionScopedModeCommand skips non-picks and turn-scoped forms", () => {
  expect(sessionScopedModeCommand("")).toBeNull();
  expect(sessionScopedModeCommand("say /plan the migration")).toBeNull();
  expect(sessionScopedModeCommand("/model openai/gpt-4o")).toBeNull();
  expect(sessionScopedModeCommand("/plan --once draft")).toBeNull();
  expect(sessionScopedModeCommand("/plan --count=3 draft")).toBeNull();
  expect(sessionScopedModeCommand("/ask --count 3 draft")).toBeNull();
});
