import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { CanvasPromptBar } from "./CanvasPromptBar";

afterEach(cleanup);

test("a sketch chip can be removed and makes an empty prompt sendable", () => {
  const onSend = vi.fn();
  const onRemoveSketch = vi.fn();
  render(
    <CanvasPromptBar
      {...{ sketchName: "flow-1.svg", onRemoveSketch }}
      text=""
      picks={[]}
      busy={false}
      onText={() => {}}
      onRemovePick={() => {}}
      onSend={onSend}
      onStop={() => {}}
      onChat={() => {}}
      touchOnly={false}
    />,
  );
  expect(screen.getByText("flow-1.svg")).toBeTruthy();
  fireEvent.keyDown(screen.getByTestId("canvas-bar-field"), { key: "Enter" });
  expect(onSend).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByTestId("canvas-sketch-remove"));
  expect(onRemoveSketch).toHaveBeenCalledOnce();
});
