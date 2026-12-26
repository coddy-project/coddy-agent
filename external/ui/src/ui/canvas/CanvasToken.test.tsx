// @vitest-environment jsdom
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { CanvasTokenChip } from "./CanvasToken";
import { makeCanvasToken } from "./canvasTokens";

it("exposes the literal, hover, focus and a keyboard-operable removal control", () => {
  const token = makeCanvasToken("pick-1", "h1.hero", "Heading");
  const onHover = vi.fn(),
    onRemove = vi.fn();
  render(
    <CanvasTokenChip
      token={token}
      onHover={onHover}
      onRemove={onRemove}
      removeLabel="Remove heading"
    />,
  );
  const chip = screen.getByTestId("canvas-pick");
  expect(chip.getAttribute("data-token-id")).toBe(token.id);
  expect(chip.textContent).toBe(token.literal);
  fireEvent.mouseEnter(chip);
  expect(onHover).toHaveBeenLastCalledWith(token.id);
  const button = screen.getByRole("button", {
    name: "Remove heading: #1 h1.hero",
  });
  fireEvent.focus(button);
  expect(onHover).toHaveBeenLastCalledWith(token.id);
  fireEvent.click(button);
  expect(onRemove).toHaveBeenCalledWith(token);
  fireEvent.blur(button);
  expect(onHover).toHaveBeenLastCalledWith(null);
});
