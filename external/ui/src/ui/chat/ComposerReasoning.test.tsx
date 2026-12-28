import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { Composer } from "./Composer";

afterEach(() => cleanup());

function renderComposerWithReasoning(opts: {
  isEmpty?: boolean;
  levels?: string[];
  reasoning?: string;
  onChange?: (level: string) => void;
}) {
  return render(
    <Composer
      value=""
      isEmpty={opts.isEmpty ?? false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModels={["openai/gpt-5"]}
      llmModel="openai/gpt-5"
      onLlmModelChange={() => {}}
      llmReasoningLevels={opts.levels ?? ["minimal", "low", "medium", "high"]}
      llmReasoning={opts.reasoning ?? "medium"}
      onLlmReasoningChange={opts.onChange ?? (() => {})}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
}

test("a tall reasoning menu opens above the new-chat chip and stays scrollable", () => {
  const height = vi
    .spyOn(Element.prototype, "scrollHeight", "get")
    .mockReturnValue(260);
  try {
    renderComposerWithReasoning({
      isEmpty: true,
      levels: ["low", "medium", "high", "xhigh", "max", "ultra", "custom"],
    });
    const button = screen.getByRole("button", { name: /Reasoning level$/ });
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue(
      new DOMRect(500, window.innerHeight - 280, 100, 32),
    );
    fireEvent.click(button);
    const menu = screen.getByRole("menu");
    expect(menu).toHaveClass("opens-up");
    expect(menu.style.maxHeight).toBe(`${window.innerHeight - 296}px`);
    expect(menu.style.overflowY).toBe("auto");
    fireEvent.keyDown(document.activeElement!, { key: "End" });
    expect(screen.getByRole("menuitemradio", { name: "Custom" })).toHaveFocus();
  } finally {
    height.mockRestore();
  }
});

test("reasoning selector shows the current level and opens its menu", () => {
  renderComposerWithReasoning({ reasoning: "high" });
  const btn = screen.getByRole("button", { name: "High, Reasoning level" });
  expect(btn).toHaveTextContent("High");
  fireEvent.click(btn);
  // All offered levels are listed.
  expect(screen.getByRole("menuitemradio", { name: "Minimal" })).toBeTruthy();
  expect(
    screen.getByRole("menuitemradio", { name: "High", checked: true }),
  ).toBeTruthy();
});

test("Persistent displays infinity and submits the provider value", () => {
  const onChange = vi.fn();
  renderComposerWithReasoning({
    levels: ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"],
    reasoning: "persistent",
    onChange,
  });
  const button = screen.getByRole("button", {
    name: /Persistent, Reasoning level/,
  });
  expect(button).toHaveTextContent("∞");
  fireEvent.click(button);
  const choice = screen.getByRole("menuitemradio", {
    name: "∞ Persistent",
    checked: true,
  });
  fireEvent.click(choice);
  expect(onChange).toHaveBeenCalledWith("persistent");
});

test("choosing a level calls onLlmReasoningChange", () => {
  const onChange = vi.fn();
  renderComposerWithReasoning({ reasoning: "medium", onChange });
  fireEvent.click(screen.getByRole("button", { name: /Reasoning level$/ }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Low" }));
  expect(onChange).toHaveBeenCalledWith("low");
});

test("reasoning selector is hidden when no levels offered", () => {
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModels={["openai/gpt-4o"]}
      llmModel="openai/gpt-4o"
      onLlmModelChange={() => {}}
      llmReasoningLevels={[]}
      onLlmReasoningChange={() => {}}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.queryByRole("button", { name: /Reasoning level$/ })).toBeNull();
});

test("the picker follows catalog order and sends Ultra as a selection", () => {
  const onChange = vi.fn();
  renderComposerWithReasoning({
    levels: ["low", "medium", "high", "xhigh", "max", "ultra"],
    reasoning: "xhigh",
    onChange,
  });
  fireEvent.click(screen.getByRole("button", { name: /Reasoning level$/ }));
  const items = screen.getAllByRole("menuitemradio");
  expect(items.map((item) => item.title)).toEqual([
    "low",
    "medium",
    "high",
    "xhigh",
    "max",
    "ultra",
  ]);
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Ultra" }));
  expect(onChange).toHaveBeenCalledWith("ultra");
});
