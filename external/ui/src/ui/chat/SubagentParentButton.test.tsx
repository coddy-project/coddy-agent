import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { SubagentParentButton } from "./SubagentParentButton";

afterEach(cleanup);

test("returns to the immediate parent and preserves modified link clicks", () => {
  const open = vi.fn();
  render(<SubagentParentButton parentId="sess_middle" onOpenSession={open} />);
  const link = screen.getByRole("link", { name: /parent chat/i });
  expect(link).toHaveAttribute("href", "#/s/sess_middle");
  fireEvent.click(link, { ctrlKey: true });
  expect(open).not.toHaveBeenCalled();
  fireEvent.click(link);
  expect(open).toHaveBeenCalledWith("sess_middle");
});

test("tracks the expanded composer state", () => {
  const { rerender } = render(
    <SubagentParentButton parentId="sess_middle" expanded={false} />,
  );
  const link = screen.getByRole("link", { name: /parent chat/i });
  expect(link).not.toHaveClass("is-expanded");
  rerender(<SubagentParentButton parentId="sess_middle" expanded />);
  expect(link).toHaveClass("is-expanded");
});
