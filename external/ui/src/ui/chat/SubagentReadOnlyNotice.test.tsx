import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { SubagentReadOnlyNotice } from "./SubagentReadOnlyNotice";
import { initLocale } from "../i18n/i18n";

afterEach(() => {
  cleanup();
  initLocale("en");
});

const meta = { parentSessionId: "s_parent", name: "explore", taskId: "bg_3" };

test("names the subagent and links back to the parent chat", () => {
  const onOpenSession = vi.fn();
  render(<SubagentReadOnlyNotice meta={meta} onOpenSession={onOpenSession} />);

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Read-only transcript of subagent explore.",
  );
  const link = screen.getByTestId("subagent-readonly-parent-link");
  expect(link).toHaveAttribute("href", "#/s/s_parent");

  // A plain click opens in place; the href is what new-tab gestures use.
  const notPrevented = fireEvent.click(link);
  expect(notPrevented).toBe(false);
  expect(onOpenSession).toHaveBeenCalledWith("s_parent");
});

test("states the child session's effective model", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "neuraldeep/qwen3.8-27b" }}
    />,
  );

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: neuraldeep/qwen3.8-27b",
  );
});

test("the effective reasoning level follows the model in parentheses", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "codex/gpt-6.1-sol", reasoning: "high" }}
    />,
  );

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: codex/gpt-6.1-sol (High)",
  );
});

test("a model without reasoning levels gets no parentheses", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "neuraldeep/qwen3.8-27b", reasoning: "" }}
    />,
  );

  const notice = screen.getByTestId("subagent-readonly-notice");
  expect(notice).toHaveTextContent("Effective model: neuraldeep/qwen3.8-27b");
  expect(notice.textContent).not.toContain("(");
});

test("a model with levels and none chosen says the provider's default applies", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "codex/gpt-6.1-sol" }}
      reasoningLevels={["low", "high"]}
    />,
  );

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: codex/gpt-6.1-sol (Default)",
  );
});

test("a scheduled run's notice names the reasoning level too", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{
        ...meta,
        model: "codex/gpt-6.1-sol",
        reasoning: "medium",
        scheduler: { jobId: "nightly", trigger: "cron" },
      }}
    />,
  );

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: codex/gpt-6.1-sol (Medium)",
  );
});

test("a modifier click falls through to the href", () => {
  const onOpenSession = vi.fn();
  render(<SubagentReadOnlyNotice meta={meta} onOpenSession={onOpenSession} />);

  fireEvent.click(screen.getByTestId("subagent-readonly-parent-link"), {
    ctrlKey: true,
  });
  expect(onOpenSession).not.toHaveBeenCalled();
});

test("falls back to generic copy without a name and hides the link without a parent", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ parentSessionId: "", name: "", taskId: "" }}
    />,
  );

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Read-only subagent transcript.",
  );
  expect(screen.queryByTestId("subagent-readonly-parent-link")).toBeNull();
});

test("uses the shortened Russian read-only notice and keeps the parent link", () => {
  initLocale("ru");
  render(<SubagentReadOnlyNotice meta={meta} />);

  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Только для чтения: транскрипт субагента explore.",
  );
  expect(screen.getByTestId("subagent-readonly-parent-link")).toHaveTextContent(
    "Открыть родительский чат",
  );
});

test("a scheduled run names its job and links to the job's runs", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{
        parentSessionId: "sess_job",
        name: "nightly",
        taskId: "bg_2",
        scheduler: { jobId: "nightly", trigger: "cron" },
      }}
    />,
  );
  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Read-only transcript of a run of scheduler job nightly.",
  );
  expect(screen.queryByTestId("subagent-readonly-parent-link")).toBeNull();
  expect(screen.getByTestId("subagent-readonly-runs-link")).toHaveAttribute(
    "href",
    "#/scheduler/jobs/nightly/runs/bg_2",
  );
});

const breakdown = {
  systemPrompt: 1000,
  toolDefinitions: 0,
  rules: 0,
  skills: 0,
  mcp: 0,
  subagents: 0,
  conversation: 19000,
  estimatedTotal: 20000,
};

const childModel = {
  id: "zeta/child",
  ownedBy: "zeta",
  maxContextTokens: 128000,
};

test("a listed model with a breakdown shows the ring, its window, and the popover", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "zeta/child" }}
      contextModels={[
        { id: "alpha/first", maxContextTokens: 111000 },
        childModel,
      ]}
      sessionContextWindow={{ model: "zeta/child", tokens: 200000 }}
      contextBreakdown={breakdown}
      onOpenSession={() => {}}
    />,
  );

  expect(screen.getByRole("tooltip").textContent ?? "").toBe(
    "10.0% \u00b7 20.0k / 200k",
  );
  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: zeta/child",
  );
  expect(screen.getByTestId("subagent-readonly-parent-link")).toHaveAttribute(
    "href",
    "#/s/s_parent",
  );

  const host = screen.getByTestId("composer-context-ring-host");
  expect(host).toHaveAttribute("role", "button");
  expect(host).toHaveAccessibleName(/context usage/i);
  fireEvent.click(host);
  expect(screen.getByTestId("context-breakdown-popover")).toBeTruthy();
  expect(screen.getByTestId("context-breakdown-compact")).toBeDisabled();

  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByTestId("context-breakdown-popover")).toBeNull();
  fireEvent.keyDown(host, { key: "Enter" });
  expect(screen.getByTestId("context-breakdown-popover")).toBeTruthy();
  fireEvent.keyDown(document, { key: "Escape" });
  fireEvent.keyDown(host, { key: " " });
  expect(screen.getByTestId("context-breakdown-popover")).toBeTruthy();
});

test("a model missing from the list draws no ring and keeps the model line and the link", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "missing/model" }}
      contextModels={[
        { id: "agent", ownedBy: "coddy", maxContextTokens: 128000 },
        { id: "alpha/first", maxContextTokens: 111000 },
      ]}
      sessionContextWindow={{ model: "missing/model", tokens: 200000 }}
      contextBreakdown={breakdown}
    />,
  );

  expect(screen.queryByTestId("composer-context-ring-host")).toBeNull();
  expect(screen.queryByTestId("context-breakdown-popover")).toBeNull();
  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "Effective model: missing/model",
  );
  expect(screen.getByTestId("subagent-readonly-parent-link")).toHaveAttribute(
    "href",
    "#/s/s_parent",
  );
});

test("a listed model without a breakdown uses the composer's unknown tip and that model's window", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{ ...meta, model: "zeta/child" }}
      contextModels={[{ id: "zeta/child", maxContextTokens: 1_000_000 }]}
      sessionContextWindow={{ model: "alpha/first", tokens: 50000 }}
    />,
  );

  expect(screen.getByTestId("composer-context-ring-host")).toBeTruthy();
  expect(screen.getByRole("tooltip").textContent ?? "").toBe(
    "Context usage unavailable · max 1.0M",
  );
});

test("a scheduler job session shows the ring beside the runs link", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{
        parentSessionId: "",
        name: "",
        taskId: "",
        model: "zeta/child",
        scheduler: { jobId: "nightly", trigger: "" },
        jobSession: true,
      }}
      contextModels={[childModel]}
      sessionContextWindow={{ model: "zeta/child", tokens: 200000 }}
      contextBreakdown={breakdown}
    />,
  );

  expect(screen.getByRole("tooltip").textContent ?? "").toContain("200k");
  expect(screen.getByTestId("subagent-readonly-runs-link")).toHaveAttribute(
    "href",
    "#/scheduler/jobs/nightly/runs",
  );
});

test("the session of a scheduler job says so and links to the runs list", () => {
  render(
    <SubagentReadOnlyNotice
      meta={{
        parentSessionId: "",
        name: "",
        taskId: "",
        scheduler: { jobId: "nightly", trigger: "" },
        jobSession: true,
      }}
    />,
  );
  expect(screen.getByTestId("subagent-readonly-notice")).toHaveTextContent(
    "This session belongs to scheduler job nightly and holds its runs",
  );
  expect(screen.getByTestId("subagent-readonly-runs-link")).toHaveAttribute(
    "href",
    "#/scheduler/jobs/nightly/runs",
  );
});
