import { expect } from "vitest";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { CanvasBoard, type CanvasBoardProps } from "./CanvasBoard";
import { CanvasComposerProvider } from "../chat/CanvasComposer";
import { Composer } from "../chat/Composer";

/** The props of the conversation's one real composer; a canvas test hands it
 *  the same minimal set the composer tests do, plus the turn state under
 *  test (generating, queueMode, onQueue, onStop). */
export type CanvasComposerProps = Partial<Parameters<typeof Composer>[0]>;

/** The canvas draft rides the chat's own composer now: the board and the one
 *  Composer of the conversation stand under one provider, and the bar docks
 *  that composer when the person opens it there. */
export function renderCanvasWithComposer(
  boardProps: CanvasBoardProps,
  composerProps: CanvasComposerProps = {},
): ReturnType<typeof render> {
  return render(
    <CanvasComposerProvider>
      <CanvasBoard {...boardProps} />
      <Composer
        sessionId={boardProps.sessionId}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        value=""
        onChange={() => {}}
        onSend={() => {}}
        {...composerProps}
      />
    </CanvasComposerProvider>,
  );
}

/** The field of the one real composer: labelled "Message", id #composer. */
export function canvasField(): HTMLTextAreaElement {
  return screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
}

/** The composer's one send control: Send, Queue or Stop, id #btn-send. */
export function canvasSend(): HTMLButtonElement {
  return document.querySelector<HTMLButtonElement>("#btn-send")!;
}

/** Docks the composer into the bar when it is not there yet (the compose
 *  control opens it; Ask Coddy and a restored draft may already have) and
 *  checks the authored set inside the bar: #composer, #btn-send,
 *  canvas-compose-close. */
export async function openCanvasComposer(): Promise<HTMLTextAreaElement> {
  const bar = screen.getByTestId("canvas-bar");
  if (!bar.contains(document.querySelector("#composer"))) {
    fireEvent.click(within(bar).getByTestId("canvas-compose-open"));
  }
  await waitFor(() => {
    expect(bar).toContainElement(canvasField());
    expect(bar).toContainElement(canvasSend());
    expect(within(bar).getByTestId("canvas-compose-close")).toBeTruthy();
  });
  return canvasField();
}

/** The draft already carries the literal text of every pick chip, so a note
 *  is appended to what the field holds - never a whole-value replacement. */
export function typeInCanvasComposer(text: string): void {
  const field = canvasField();
  fireEvent.change(field, { target: { value: field.value + text } });
}
