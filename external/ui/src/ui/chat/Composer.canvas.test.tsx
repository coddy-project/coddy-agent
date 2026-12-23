import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { onOpenCanvas } from "../canvas/canvasBus";
import { Composer } from "./Composer";

const send = vi.fn();
const change = vi.fn();
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

function draft(
  sessionId = "sess_a",
  value = " /canvas ",
  onChange: (text: string) => void = change,
) {
  return (
    <Composer
      sessionId={sessionId}
      isEmpty={!sessionId}
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      value={value}
      onChange={onChange}
      onSend={send}
    />
  );
}
function submit() {
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
}

function mockBoard(board: () => Promise<Response>) {
  const request = vi.fn(async (url: string, _init?: RequestInit) =>
    url === "/coddy/commands" ? Response.json({ items: [] }) : board(),
  );
  vi.stubGlobal("fetch", request);
  return request;
}

test("the canvas command opens the current board without sending a message", async () => {
  const file = "design/shop & cart.canvas";
  const request = mockBoard(async () =>
    Response.json({ session_id: "sess_a", file }),
  );
  const opened = vi.fn();
  const off = onOpenCanvas(opened);
  try {
    render(draft());
    expect(
      request.mock.calls.some(([url]) => String(url).endsWith("/canvas")),
    ).toBe(false);
    submit();
    expect(send).not.toHaveBeenCalled();
    expect(change).toHaveBeenCalledWith("");
    await waitFor(() => expect(opened).toHaveBeenCalledWith(file, ""));
    const reads = request.mock.calls.filter(([url]) =>
      String(url).includes("/canvas"),
    );
    expect(reads).toHaveLength(1);
    const [url, init] = reads[0]!;
    expect(url).toBe("/coddy/sessions/sess_a/canvas");
    expect(init?.method ?? "GET").toBe("GET");
  } finally {
    off();
  }
});

test.each([
  [200, "sess_a", "", "No canvas in this chat yet"],
  [404, "sess_a", "", "Canvas unavailable"],
  [200, "sess_b", "other.canvas", "Canvas unavailable"],
  [200, "sess_a", "other.html", "Canvas unavailable"],
])(
  "the canvas shortcut handles %i for %s / %s",
  async (status, session_id, file, message) => {
    mockBoard(async () => Response.json({ session_id, file }, { status }));
    const opened = vi.fn();
    const off = onOpenCanvas(opened);
    try {
      render(draft());
      submit();
      expect(await screen.findByText(message)).toHaveAttribute(
        "role",
        "status",
      );
      expect(opened).not.toHaveBeenCalled();
    } finally {
      off();
    }
  },
);

test.each(["chat", "file", "round trip"])(
  "a late canvas lookup is ignored after navigation: %s",
  async (target) => {
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    mockBoard(() => pending);
    const opened = vi.fn();
    const off = onOpenCanvas(opened);
    try {
      const { rerender } = render(draft());
      submit();
      expect(fetch).toHaveBeenCalledWith(
        "/coddy/sessions/sess_a/canvas",
        expect.anything(),
      );
      if (target === "chat") rerender(draft("sess_b"));
      else {
        window.history.replaceState(null, "", "#/s/sess_a/files?path=note.md");
        if (target === "round trip") {
          window.dispatchEvent(new HashChangeEvent("hashchange"));
          window.history.replaceState(null, "", "/");
        }
      }
      await act(async () =>
        finish(Response.json({ session_id: "sess_a", file: "old.canvas" })),
      );
      expect(opened).not.toHaveBeenCalled();
    } finally {
      window.history.replaceState(null, "", "/");
      off();
    }
  },
);

test("the slash menu offers /canvas even without matching skills", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ items: [] })),
  );
  vi.stubGlobal("matchMedia", () => ({
    matches: true,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  function Harness() {
    const [text, setText] = useState("");
    return draft("sess_a", text, setText);
  }
  render(<Harness />);
  const field = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(field, {
    target: { value: "/canv", selectionStart: 5, selectionEnd: 5 },
  });
  const item = await screen.findByTestId("command-row-canvas");
  expect(item).toHaveTextContent("Open chat canvas");
  fireEvent.mouseDown(item);
  expect(field).toHaveValue("/canvas ");
  expect(send).not.toHaveBeenCalled();
});

test("a new chat handles /canvas without starting a turn", async () => {
  render(draft(""));
  fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
    key: "Enter",
  });
  expect(send).not.toHaveBeenCalled();
  expect(await screen.findByText("No canvas in this chat yet")).toBeVisible();
});

test.each(["/canvas draw a chart", "/canvas-tools"])(
  "%s stays a message",
  (text) => {
    render(draft("sess_a", text));
    submit();
    expect(send).toHaveBeenCalledWith(text);
  },
);

test.each(["attached", "editing"])(
  "/canvas with an %s file stays a message",
  (kind) => {
    const file = new File(["note"], "note.txt", { type: "text/plain" });
    const request = mockBoard(async () =>
      Response.json({ session_id: "sess_a", file: "a.canvas" }),
    );
    const props =
      kind === "attached"
        ? { attachedFiles: [file] }
        : { editingFiles: [{ name: file.name, mimeType: file.type }] };
    render(<Composer {...draft().props} llmModelMultimodal {...props} />);
    submit();
    if (kind === "attached")
      expect(send).toHaveBeenCalledWith("/canvas", [file]);
    else expect(send).toHaveBeenCalledWith("/canvas");
    expect(request.mock.calls.some(([url]) => url.endsWith("/canvas"))).toBe(
      false,
    );
  },
);

test("a previous attachment hint does not hide the canvas notice", async () => {
  render(draft(""));
  const field = screen.getByRole("textbox", { name: "Message" });
  fireEvent.drop(field, {
    dataTransfer: { files: [new File(["x"], "note.txt")] },
  });
  expect(screen.getByTestId("composer-attach-hint")).toBeVisible();
  submit();
  expect(await screen.findByText("No canvas in this chat yet")).toBeVisible();
});
