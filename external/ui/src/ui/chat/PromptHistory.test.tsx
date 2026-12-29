import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import {
  formatUtcToLocalFullDetail,
  formatUtcToLocalHM,
} from "../messages/formatMessageTime";
import { PromptHistory } from "./PromptHistory";
import { PanelHelpContext } from "../PanelHelp";
import { ChatScreen } from "./ChatScreen";
import type { TranscriptItem } from "./types";

const common = {
  title: "Project",
  sessionId: "sess_test",
  heroAccentVerb: "know" as const,
  heroComposerFocusEpoch: 0,
  onTitleSave: vi.fn(),
  draft: "unsent",
  tokenUsage: null,
  mode: "agent",
  modes: ["agent"],
  onModeChange: vi.fn(),
  onDraftChange: vi.fn(),
  onSend: vi.fn(),
};
const user = (id: string, content: string): TranscriptItem => ({
  type: "user_message",
  id,
  content,
});
const items: TranscriptItem[] = [
  user("a", "same"),
  { type: "background_wake", id: "wake", tasks: [] },
  user("b", "second"),
  user("c", "same"),
];
function open() {
  fireEvent.click(screen.getByRole("button", { name: "Prompt history" }));
  return within(screen.getByRole("dialog", { name: "Prompt history" }));
}
const rows = () => within(screen.getByRole("dialog")).getAllByRole("listitem");
afterEach(() => {
  cleanup();
  sessionStorage.clear();
  localStorage.clear();
  vi.unstubAllGlobals();
});

test("only sent prompts, in chat order, follow send, rewind and restore", () => {
  const { rerender } = render(<ChatScreen {...common} items={items} />);
  open();
  expect(rows().map((r) => r.textContent)).toEqual([
    "1same",
    "3second",
    "4same",
  ]);
  rerender(<ChatScreen {...common} items={[...items, user("d", "sent")]} />);
  expect(rows().at(-1)).toHaveTextContent("sent");
  rerender(<ChatScreen {...common} items={[user("e", "edited")]} />);
  expect(rows().map((r) => r.textContent)).toEqual(["1edited"]);
  rerender(<ChatScreen {...common} items={items} />);
  expect(rows()).toHaveLength(3);
});

test("keyboard dismissal returns focus and duplicate prompts target the exact article", async () => {
  render(<ChatScreen {...common} items={items} />);
  open();
  expect(within(rows().at(-1)!).getByRole("button")).toHaveFocus();
  fireEvent.keyDown(document.activeElement!, { key: "Escape" });
  expect(screen.getByRole("button", { name: "Prompt history" })).toHaveFocus();
  open();
  fireEvent.click(within(rows()[0]!).getByRole("button"));
  await waitFor(() =>
    expect(
      document.activeElement
        ?.closest("[data-row-id]")
        ?.getAttribute("data-row-id"),
    ).toBe("a"),
  );
});

test("the rail requests the index after paint and a missing row waits for its page", async () => {
  const load = vi.fn();
  const fetch = vi.fn(async () =>
    Response.json({
      prompts: [
        { turn: 0, text: "earlier" },
        { turn: 1, text: "same" },
      ],
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const { rerender } = render(
    <ChatScreen
      {...common}
      items={items}
      userMsgIndexBase={1}
      transcriptHasOlder
      onLoadOlderTranscript={load}
    />,
  );
  expect(fetch).not.toHaveBeenCalledWith(
    expect.stringContaining("?prompts="),
    expect.anything(),
  );
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(
      expect.stringContaining("?prompts="),
      expect.anything(),
    ),
  );
  await screen.findByRole("button", { name: "Prompt history" });
  const dialog = open();
  fireEvent.click(await dialog.findByText("earlier"));
  await waitFor(() => expect(load).toHaveBeenCalledTimes(1));
  rerender(
    <ChatScreen {...common} items={[user("old", "earlier"), ...items]} />,
  );
  await waitFor(() =>
    expect(
      document.activeElement
        ?.closest("[data-row-id]")
        ?.getAttribute("data-row-id"),
    ).toBe("old"),
  );
});

test("internal stop hooks are skipped, retaining their turn number", () => {
  render(
    <ChatScreen
      {...common}
      items={[
        user("hook", "[Stop hook] check"),
        user("next", "real"),
        { id: "answer", type: "assistant_message", content: "assistant" },
      ]}
    />,
  );
  open();
  expect(rows().map((r) => r.textContent)).toEqual(["2real"]);
});

test("the separate rail shows one mark per human prompt in transcript order", () => {
  const { rerender } = render(<ChatScreen {...common} items={items} />);
  const button = screen.getByRole("button", { name: "Prompt history" });
  expect(button.closest(".chat-header")).toBeNull();
  const marks = () =>
    Array.from(button.querySelectorAll("[data-prompt-turn]"), (el) =>
      el.getAttribute("data-prompt-turn"),
    );
  expect(marks()).toEqual(["0", "2", "3"]);
  rerender(<ChatScreen {...common} items={[user("a", "changed")]} />);
  expect(marks()).toEqual(["0"]);
});

test("empty conversations do not expose an invisible trigger", () => {
  render(
    <ChatScreen
      {...common}
      items={[{ id: "a", type: "assistant_message", content: "reply" }]}
    />,
  );
  expect(screen.queryByRole("button", { name: "Prompt history" })).toBeNull();
});

test("a long rail shows five prompts including the current one without a scroll track", () => {
  render(
    <ChatScreen
      {...common}
      items={Array.from({ length: 120 }, (_, i) =>
        user(`p${i}`, `message ${i}`),
      )}
    />,
  );
  const button = screen.getByRole("button", { name: "Prompt history" });
  expect(button.querySelectorAll("[data-prompt-turn]")).toHaveLength(5);
  expect(button.querySelector(".is-current")).toHaveAttribute(
    "data-prompt-turn",
    "119",
  );
  expect(button.querySelector(".prompt-rail-track")).toBeNull();
});

test("retry after an index error and discard stale previews on rebase", async () => {
  let version = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url.includes("?prompts=")
        ? ++version === 1
          ? new Response("", { status: 503 })
          : Response.json({ prompts: [{ turn: 0, text: `index ${version}` }] })
        : Response.json({}),
    ),
  );
  const props = {
    ...common,
    items,
    userMsgIndexBase: 4,
    transcriptHasOlder: true,
  };
  const { rerender } = render(
    <ChatScreen {...props} transcriptGeneration={1} />,
  );
  await screen.findByRole("button", { name: "Prompt history" });
  const dialog = open();
  fireEvent.click(await dialog.findByRole("button", { name: "Retry" }));
  await dialog.findByText("index 2");
  rerender(<ChatScreen {...props} transcriptGeneration={2} />);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await screen.findByRole("button", { name: "Prompt history" });
  await open().findByText("index 3");
});

test("the rail waits for the index when only answers were loaded", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ prompts: [{ turn: 0, text: "start" }] })),
  );
  render(
    <ChatScreen
      {...common}
      items={[{ id: "one", type: "assistant_message", content: "answer" }]}
      userMsgIndexBase={1}
      transcriptHasOlder
    />,
  );
  expect(screen.queryByRole("button", { name: "Prompt history" })).toBeNull();
  expect(document.querySelector(".prompt-rail-skeleton")).not.toBeNull();
  await screen.findByRole("button", { name: "Prompt history" });
  const dialog = open();
  await dialog.findByText("start");
  expect(within(rows().at(-1)!).getByRole("button")).toHaveFocus();
});

test("the active mark follows an answer even if its prompt is outside the rendered slice", async () => {
  const { container } = render(
    <ChatScreen
      {...common}
      items={[
        user("a", "first"),
        { id: "answer", type: "assistant_message", content: "answer" },
        user("b", "second"),
      ]}
    />,
  );
  const answer = container.querySelector('[data-row-id="answer"]')!;
  vi.spyOn(answer, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, 320, 500),
  );
  fireEvent.scroll(container.querySelector("#messages")!);
  await waitFor(() =>
    expect(
      container.querySelector(".is-current[data-prompt-turn]"),
    ).toHaveAttribute("data-prompt-turn", "0"),
  );
});

test("opening history highlights and focuses the visible prompt nearest the center", async () => {
  const { container } = render(<ChatScreen {...common} items={items} />);
  for (const [id, y] of [
    ["a", 90],
    ["b", 230],
    ["c", 850],
  ] as const) {
    vi.spyOn(
      container.querySelector(`[data-row-id="${id}"]`)!,
      "getBoundingClientRect",
    ).mockReturnValue(new DOMRect(20, y, 180, 52));
  }
  vi.spyOn(
    container.querySelector(".chat-bottom")!,
    "getBoundingClientRect",
  ).mockReturnValue(new DOMRect(0, 600, 390, 150));
  vi.spyOn(
    container.querySelector("#messages")!,
    "getBoundingClientRect",
  ).mockReturnValue(new DOMRect(0, 0, 390, 750));
  fireEvent.scroll(container.querySelector("#messages")!);
  await waitFor(() =>
    expect(
      container.querySelector(".is-current[data-prompt-turn]"),
    ).toHaveAttribute("data-prompt-turn", "2"),
  );
  const dialog = open();
  const current = dialog.getByRole("button", { current: true });
  expect(current).toHaveTextContent("second");
  expect(current).toHaveFocus();
  fireEvent.keyDown(current, { key: "ArrowDown" });
  expect(current).toHaveAttribute("aria-current", "true");
  expect(current).not.toHaveFocus();
});

test("a thousand prompts keep a bounded list and keyboard navigation across its window", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        prompts: Array.from({ length: 999 }, (_, turn) => ({
          turn,
          text: `history ${turn}`,
        })),
      }),
    ),
  );
  render(
    <ChatScreen
      {...common}
      items={[user("now", "latest")]}
      userMsgIndexBase={999}
      transcriptHasOlder
    />,
  );
  await waitFor(() =>
    expect(document.querySelectorAll("[data-prompt-turn]")).toHaveLength(5),
  );
  open();
  expect(rows().length).toBeLessThan(50);
  expect(rows()[0]).toHaveAttribute("aria-setsize", "1000");
  fireEvent.keyDown(document.activeElement!, { key: "Home" });
  expect(document.activeElement).toHaveTextContent("history 0");
  expect(rows()[0]).toHaveAttribute("aria-posinset", "1");
  expect(screen.queryByRole("button", { name: /latest/ })).toBeNull();
  fireEvent.keyDown(document.activeElement!, { key: "End" });
  expect(document.activeElement).toHaveTextContent("latest");
  expect(rows().length).toBeLessThan(50);
});

test("desktop history stays open for repeated jumps", async () => {
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("min-width"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  render(<ChatScreen {...common} items={items} />);
  open();
  for (const [index, id] of [
    [0, "a"],
    [1, "b"],
  ] as const) {
    fireEvent.click(within(rows()[index]!).getByRole("button"));
    expect(
      screen.getByRole("dialog").querySelector("[role=status]"),
    ).toBeNull();
    await waitFor(() =>
      expect(document.activeElement?.closest("[data-row-id]")).toHaveAttribute(
        "data-row-id",
        id,
      ),
    );
    expect(screen.getByRole("dialog")).toBeVisible();
  }
});

test("loading includes a composer placeholder", () => {
  const { container } = render(
    <ChatScreen {...common} items={[]} sessionLoading />,
  );
  expect(
    container.querySelector(".chat-skeleton .chat-skeleton-composer"),
  ).not.toBeNull();
});
test("an open empty history has a message but no trigger", () => {
  const { rerender } = render(<ChatScreen {...common} items={items} />);
  open();
  rerender(
    <ChatScreen
      {...common}
      items={[{ type: "assistant_message", id: "r", content: "answer" }]}
    />,
  );
  expect(screen.queryByRole("button", { name: "Prompt history" })).toBeNull();
  expect(screen.getByRole("dialog")).toHaveTextContent("No prompts yet.");
});
test("scrolling a focused row out of the window keeps End usable", () => {
  render(
    <ChatScreen
      {...common}
      items={Array.from({ length: 100 }, (_, i) => user(`p${i}`, `line ${i}`))}
    />,
  );
  open();
  fireEvent.scroll(within(screen.getByRole("dialog")).getByRole("list"), {
    target: { scrollTop: 0 },
  });
  expect(screen.getByRole("dialog")).toContainElement(
    document.activeElement as HTMLElement,
  );
  fireEvent.keyDown(document.activeElement!, { key: "End" });
  expect(document.activeElement).toHaveTextContent("line 99");
});
test("failed jumps keep the prompt available to retry", async () => {
  const jump = vi.fn(() => false);
  render(
    <PromptHistory
      scroller={{ current: null }}
      sessionId="s"
      items={items}
      base={0}
      olderLoad="idle"
      loadOlder={vi.fn()}
      jump={jump}
    />,
  );
  open();
  fireEvent.click(within(rows()[0]!).getByRole("button"));
  await waitFor(() => expect(jump).toHaveBeenCalledOnce());
  expect(screen.getByRole("alert")).toBeVisible();
  fireEvent.click(within(rows()[0]!).getByRole("button"));
  await waitFor(() => expect(jump).toHaveBeenCalledTimes(2));
});

test("phone selection closes history without taking focus back from the article", async () => {
  vi.stubGlobal("scrollBy", vi.fn());
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("1199px"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  render(<ChatScreen {...common} items={items} />);
  open();
  fireEvent.click(within(rows()[0]!).getByRole("button"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(document.activeElement?.closest("[data-row-id]")).toHaveAttribute(
    "data-row-id",
    "a",
  );
});

test("history uses the shared panel header, help and close control", () => {
  render(<ChatScreen {...common} items={items} />);
  open();
  const header = screen.getByRole("dialog").querySelector(".sessions-head");
  expect(header?.querySelector(".panel-help")?.getAttribute("href")).toContain(
    "prompt-history",
  );
  expect(header?.querySelector(".sessions-close")).not.toBeNull();
});
test("the prompt nearest the visible center wins over a later visible prompt", async () => {
  const { container } = render(<ChatScreen {...common} items={items} />);
  for (const [id, y] of [
    ["a", 70],
    ["b", 298],
    ["c", 520],
  ] as const) {
    const row = container.querySelector(`[data-row-id="${id}"]`)!;
    for (const el of [row, row.querySelector(".msg-user")!])
      vi.spyOn(el, "getBoundingClientRect").mockReturnValue(
        new DOMRect(10, y, 150, 44),
      );
  }
  vi.spyOn(
    container.querySelector(".chat-header")!,
    "getBoundingClientRect",
  ).mockReturnValue(new DOMRect(0, 0, 390, 40));
  vi.spyOn(
    container.querySelector(".chat-bottom")!,
    "getBoundingClientRect",
  ).mockReturnValue(new DOMRect(0, 600, 390, 150));
  fireEvent.scroll(container.querySelector("#messages")!);
  await waitFor(() =>
    expect(
      container.querySelector(".is-current[data-prompt-turn]"),
    ).toHaveAttribute("data-prompt-turn", "2"),
  );
  expect(open().getByRole("button", { current: true })).toHaveTextContent(
    "second",
  );
});

test.each([false, true])(
  "a selected prompt stays current until manual scrolling (smooth=%s)",
  async (smooth) => {
    if (!smooth) localStorage.setItem("coddy.promptHistory.smooth", "0");
    vi.stubGlobal("matchMedia", (media: string) => ({
      media,
      matches: media.includes("min-width"),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    const { container } = render(<ChatScreen {...common} items={items} />);
    for (const [id, y] of [
      ["a", 90],
      ["b", 360],
      ["c", 490],
    ] as const)
      vi.spyOn(
        container.querySelector(`[data-row-id="${id}"]`)!,
        "getBoundingClientRect",
      ).mockReturnValue(new DOMRect(10, y, 150, 44));
    const root = container.querySelector("#messages")!;
    fireEvent.scroll(root);
    await waitFor(() =>
      expect(
        container.querySelector(".is-current[data-prompt-turn]"),
      ).toHaveAttribute("data-prompt-turn", "2"),
    );
    const dialog = open();
    fireEvent.click(within(rows()[2]!).getByRole("button"));
    await waitFor(() =>
      expect(document.activeElement?.closest("[data-row-id]")).toHaveAttribute(
        "data-row-id",
        "c",
      ),
    );
    expect(dialog.getByRole("button", { current: true })).toHaveTextContent(
      "4same",
    );
    if (smooth) {
      fireEvent.scroll(root, { target: { scrollTop: 10 } });
      await new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      );
      expect(dialog.getByRole("button", { current: true })).toHaveTextContent(
        "4same",
      );
      fireEvent.wheel(root, { deltaY: 10 });
    }
    fireEvent.scroll(root, { target: { scrollTop: 300 } });
    await waitFor(() =>
      expect(dialog.getByRole("button", { current: true })).toHaveTextContent(
        "second",
      ),
    );
  },
);

test("history help opens the built-in reader in this tab and dismisses the dialog", () => {
  const show = vi.fn();
  render(
    <PanelHelpContext.Provider value={show}>
      <ChatScreen {...common} items={items} />
    </PanelHelpContext.Provider>,
  );
  const link = open().getByRole("link");
  expect(link).not.toHaveAttribute("target");
  fireEvent.click(link);
  expect(show).toHaveBeenCalledWith("surfaces/web-ui", "prompt-history");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("manual scroll to the true ends selects the first and last prompts", async () => {
  const { container } = render(<ChatScreen {...common} items={items} />);
  const root = container.querySelector("#messages")!;
  Object.defineProperties(root, {
    clientHeight: { value: 700 },
    scrollHeight: { value: 3700 },
  });
  for (const [id, y] of [
    ["a", 70],
    ["b", 360],
    ["c", 570],
  ] as const)
    vi.spyOn(
      container.querySelector(`[data-row-id="${id}"]`)!,
      "getBoundingClientRect",
    ).mockReturnValue(new DOMRect(10, y, 150, 44));
  for (const [scrollTop, turn] of [
    [1500, "2"],
    [0, "0"],
    [3000, "3"],
  ] as const) {
    fireEvent.scroll(root, { target: { scrollTop } });
    await waitFor(() =>
      expect(
        container.querySelector(".is-current[data-prompt-turn]"),
      ).toHaveAttribute("data-prompt-turn", turn),
    );
  }
});

test("desktop history restores only valid coordinates", () => {
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("min-width"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  const key = "coddy.promptHistory.position";
  try {
    render(<ChatScreen {...common} items={items} />);
    localStorage.setItem(key, "{broken");
    open();
    expect(
      screen.getByRole("dialog").style.getPropertyValue("--history-x"),
    ).toBe("");
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    localStorage.setItem(key, JSON.stringify({ x: 148, y: 127 }));
    open();
    expect(
      screen.getByRole("dialog").style.getPropertyValue("--history-x"),
    ).toBe("148px");
    expect(
      screen.getByRole("dialog").style.getPropertyValue("--history-y"),
    ).toBe("127px");
  } finally {
    localStorage.removeItem(key);
  }
});

test("history follows the chat only past the top and bottom of the visible list", async () => {
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("min-width"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  const { container } = render(
    <ChatScreen
      {...common}
      items={Array.from({ length: 100 }, (_, i) => user(`p${i}`, `line ${i}`))}
    />,
  );
  const root = container.querySelector<HTMLElement>("#messages")!;
  let visible = 99;
  for (const row of root.querySelectorAll<HTMLElement>("[data-row-id]"))
    vi.spyOn(row, "getBoundingClientRect").mockImplementation(
      () =>
        new DOMRect(
          10,
          row.dataset.rowId === `p${visible}` ? 200 : -300,
          200,
          45,
        ),
    );
  open();
  const dialog = within(screen.getByRole("dialog")).getByRole("list");
  Object.defineProperty(dialog, "clientHeight", { value: 3 * 56 + 12 });
  dialog.scrollTop = 97 * 56;
  root.tabIndex = -1;
  root.focus();
  for (const [index, first] of [
    [4, 4],
    [5, 4],
    [6, 4],
    [7, 5],
    [99, 97],
    [0, 0],
  ] as const) {
    visible = index;
    fireEvent.scroll(root);
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { current: true }),
      ).toHaveTextContent(`line ${index}`),
    );
    expect(dialog.scrollTop).toBe(first * 56);
    expect(root).toHaveFocus();
  }
});

test("long histories filter safe previews, retain duplicate targets and accept turn numbers", async () => {
  const jump = vi.fn(() => true);
  render(
    <PromptHistory
      scroller={{ current: null }}
      sessionId="s"
      items={Array.from({ length: 100 }, (_, i) =>
        user(
          `p${i}`,
          i === 2 || i === 80
            ? "Обзор"
            : `text ${i} <coddy_attachment>hidden</coddy_attachment>`,
        ),
      )}
      base={0}
      olderLoad="idle"
      loadOlder={vi.fn()}
      jump={jump}
    />,
  );
  const dialog = open();
  const input = dialog.getByRole("searchbox");
  const query = (value: string) =>
    fireEvent.change(input, { target: { value } });
  query("hidden");
  expect(dialog.queryAllByRole("listitem")).toHaveLength(0);
  expect(dialog.getByText("No matches.")).toBeVisible();
  query(" ОБЗОР ");
  expect(rows().map((r) => r.textContent)).toEqual(["3Обзор", "81Обзор"]);
  expect(dialog.queryByText("2 / 100")).toBeNull();
  query("#81");
  expect(rows()).toHaveLength(1);
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => expect(jump).toHaveBeenCalledWith("p80", true));
});
test("history search works from the first prompt", () => {
  render(<ChatScreen {...common} items={[user("a", "first")]} />);
  const dialog = open();
  const input = dialog.getByRole("searchbox");
  expect(input).toBeVisible();
  fireEvent.keyDown(document.activeElement!, { key: "/" });
  expect(input).toHaveFocus();
  fireEvent.change(input, { target: { value: "missing" } });
  expect(dialog.getByText("No matches.")).toBeVisible();
  fireEvent.keyDown(input, { key: "Escape" });
  expect(dialog.getByRole("listitem")).toHaveTextContent("first");
});

test("Enter in search selects the first match even after the list window moved", async () => {
  const jump = vi.fn(() => true);
  render(
    <PromptHistory
      scroller={{ current: null }}
      sessionId="s"
      items={Array.from({ length: 100 }, (_, i) => user(`p${i}`, `line ${i}`))}
      base={0}
      olderLoad="idle"
      loadOlder={vi.fn()}
      jump={jump}
    />,
  );
  const dialog = open();
  const input = dialog.getByRole("searchbox");
  fireEvent.change(input, { target: { value: "line" } });
  fireEvent.scroll(dialog.getByRole("list"), { target: { scrollTop: 3000 } });
  fireEvent.keyDown(input, { key: "Enter" });
  await waitFor(() => expect(jump).toHaveBeenCalled());
  expect(jump).toHaveBeenCalledWith("p0", true);
});

test("slash focuses history search without stealing typed slashes; clear stays inside the field", () => {
  render(
    <ChatScreen
      {...common}
      items={Array.from({ length: 12 }, (_, i) => user(`p${i}`, `line ${i}`))}
    />,
  );
  const dialog = open();
  const input = dialog.getByRole("searchbox");
  expect(
    input.closest(".sessions-search-row > .history-search-field"),
  ).not.toBeNull();
  const clear = () => dialog.queryByRole("button", { name: "Clear search" });
  expect(clear()).toBeNull();
  expect(dialog.getByText("/")).toBeVisible();
  expect(fireEvent.keyDown(document.activeElement!, { key: "/" })).toBe(false);
  expect(input).toHaveFocus();
  expect(dialog.queryByText("/")).toBeNull();
  expect(fireEvent.keyDown(input, { key: "/" })).toBe(true);
  fireEvent.change(input, { target: { value: "line 1" } });
  expect(dialog.queryByText("/")).toBeNull();
  expect(clear()?.parentElement).toBe(input.parentElement);
  fireEvent.click(clear()!);
  expect(input).toHaveValue("");
  expect(input).toHaveFocus();
  expect(clear()).toBeNull();
  expect(rows()).toHaveLength(12);
  const other = document.createElement("textarea");
  document.body.append(other);
  other.focus();
  expect(fireEvent.keyDown(other, { key: "/" })).toBe(true);
  expect(other).toHaveFocus();
  other.remove();
});

test("closing history preserves a filter only in its chat until cleared", () => {
  const chat = (sessionId: string) => (
    <ChatScreen
      {...common}
      sessionId={sessionId}
      items={Array.from({ length: 10 }, (_, i) => user(`p${i}`, `line ${i}`))}
    />
  );
  const { rerender } = render(chat("first"));
  const dismiss = () =>
    fireEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Close" }),
    );
  fireEvent.change(open().getByRole("searchbox"), { target: { value: "#3" } });
  dismiss();
  expect(open().getByRole("searchbox")).toHaveValue("#3");
  dismiss();
  rerender(chat("second"));
  expect(open().getAllByRole("listitem")).toHaveLength(10);
  dismiss();
  rerender(chat("first"));
  const d = open();
  expect(rows().map((r) => r.textContent)).toEqual(["3line 2"]);
  fireEvent.click(d.getByRole("button", { name: "Clear search" }));
  dismiss();
  expect(open().getAllByRole("listitem")).toHaveLength(10);
});
test("settings persist and time is optional even for a long prompt", async () => {
  const jump = vi.fn(() => true);
  render(
    <PromptHistory
      scroller={{ current: null }}
      sessionId="time"
      items={[
        {
          type: "user_message",
          id: "long",
          content: "x".repeat(50000),
          createdAtUtc: "2026-03-01T10:01:00Z",
        },
        user("other", "other"),
      ]}
      base={0}
      olderLoad="idle"
      loadOlder={vi.fn()}
      jump={jump}
    />,
  );
  const d = open();
  expect(rows()[0]?.querySelector("bdi")?.textContent).toEqual(
    "x".repeat(159) + "…",
  );
  const stamp = "2026-03-01T10:01:00Z";
  const clock = rows()[0]?.querySelector("time");
  expect(clock).toHaveAttribute("title", formatUtcToLocalFullDetail(stamp));
  expect(clock?.textContent).toBe(formatUtcToLocalHM(stamp));
  expect(rows()[1]?.querySelector("time")).toBeNull();
  fireEvent.click(d.getByRole("button", { name: "Settings" }));
  for (const name of ["Show time", "Smooth scrolling"])
    fireEvent.click(d.getByRole("menuitemcheckbox", { name }));
  fireEvent.click(d.getByRole("button", { name: "Close" }));
  open();
  expect(document.querySelectorAll(".prompt-history time")).toHaveLength(0);
  fireEvent.click(within(rows()[0]!).getByRole("button"));
  await waitFor(() => expect(jump).toHaveBeenCalledWith("long", false));
});

test("history settings open below Close and Escape dismisses only the menu", () => {
  render(<ChatScreen {...common} items={items} />);
  const d = open();
  const trigger = d.getByRole("button", { name: "Settings" });
  expect(trigger.closest(".sessions-search-row")).not.toBeNull();
  fireEvent.click(trigger);
  const menu = d.getByRole("menu");
  expect(within(menu).getAllByRole("menuitemcheckbox")).toHaveLength(2);
  fireEvent.keyDown(menu, { key: "Escape" });
  expect(d.queryByRole("menu")).toBeNull();
  expect(trigger).toHaveFocus();
  fireEvent.click(trigger);
  fireEvent.pointerDown(rows()[0]!);
  expect(d.queryByRole("menu")).toBeNull();
});

test("desktop prompt jump superseded by up or down cancels pending load and RAF while keeping history usable", async () => {
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("min-width"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  const fetchMock = vi.fn(async (url: string) =>
    url.includes("?prompts=")
      ? Response.json({
          prompts: [
            { turn: 0, text: "earlier 0" },
            { turn: 1, text: "earlier 1" },
          ],
        })
      : Response.json({}),
  );
  const promptIndexCalls = () =>
    fetchMock.mock.calls.filter(([url]) => String(url).includes("?prompts="))
      .length;
  vi.stubGlobal("fetch", fetchMock);
  const load = vi.fn();
  const tail = [user("u2", "latest")];
  const mid = [user("old1", "earlier 1"), ...tail];
  const full = [user("old0", "earlier 0"), ...mid];
  const { container, rerender } = render(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  const viewport = container.querySelector("#messages") as HTMLElement;
  Object.defineProperties(viewport, {
    scrollHeight: { configurable: true, value: 1200 },
    clientHeight: { configurable: true, value: 400 },
  });
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);

  await screen.findByRole("button", { name: "Prompt history" });
  expect(promptIndexCalls()).toBe(1);
  const dialog = open();

  // Keep an older prompt outside the page so this fixture never reopens the index.
  fireEvent.click(await dialog.findByText("earlier 1"));
  await waitFor(() => expect(load).toHaveBeenCalledTimes(1));
  rerender(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="loading"
      onLoadOlderTranscript={load}
    />,
  );
  viewport.scrollTop = 200;
  fireEvent.scroll(viewport);
  fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
  rerender(
    <ChatScreen
      {...common}
      items={mid}
      userMsgIndexBase={1}
      transcriptOffset={1}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  await new Promise<void>((r) =>
    requestAnimationFrame(() => requestAnimationFrame(() => r())),
  );
  expect(
    document.activeElement
      ?.closest("[data-row-id]")
      ?.getAttribute("data-row-id"),
  ).not.toBe("old1");
  expect(load).toHaveBeenCalledTimes(1);
  expect(screen.getByRole("dialog")).toBeVisible();

  // Case B: delayed unloaded prompt superseded by ↑ continues to first message instead of stopping at old1.
  load.mockClear();
  rerender(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);
  fireEvent.click(await dialog.findByText("earlier 1"));
  await waitFor(() => expect(load).toHaveBeenCalledTimes(1));
  rerender(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="loading"
      onLoadOlderTranscript={load}
    />,
  );
  fireEvent.click(screen.getByTestId("chat-scroll-top"));
  rerender(
    <ChatScreen
      {...common}
      items={mid}
      userMsgIndexBase={1}
      transcriptOffset={1}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  // ↑ keeps paging past old1 rather than letting the superseded prompt cancel it.
  expect(load).toHaveBeenCalledTimes(2);
  rerender(
    <ChatScreen
      {...common}
      items={full}
      userMsgIndexBase={0}
      transcriptOffset={0}
      transcriptHasOlder={false}
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  await waitFor(() => expect(viewport.scrollTop).toBe(0));
  expect(
    document.activeElement
      ?.closest("[data-row-id]")
      ?.getAttribute("data-row-id"),
  ).not.toBe("old1");

  // Case C: enqueued RAF for an already-loaded prompt is cancelled when ↓ supersedes it before paint.
  let nextId = 0;
  const pending = new Map<number, FrameRequestCallback>();
  const raf = vi
    .spyOn(window, "requestAnimationFrame")
    .mockImplementation((cb) => {
      nextId += 1;
      pending.set(nextId, cb);
      return nextId;
    });
  const caf = vi
    .spyOn(window, "cancelAnimationFrame")
    .mockImplementation((id) => {
      pending.delete(id);
    });
  try {
    fireEvent.click(await dialog.findByText("earlier 1"));
    expect(pending.size).toBeGreaterThan(0);
    fireEvent.click(screen.getByTestId("chat-scroll-bottom"));
    act(() => {
      const due = [...pending.values()];
      pending.clear();
      for (const cb of due) cb(performance.now() + 500);
    });
    expect(
      document.activeElement
        ?.closest("[data-row-id]")
        ?.getAttribute("data-row-id"),
    ).not.toBe("old1");
  } finally {
    raf.mockRestore();
    caf.mockRestore();
  }

  // Case D: a subsequent valid prompt selection in the same open dialog still jumps normally,
  // and the prompt index was never refetched.
  fireEvent.click(await dialog.findByText("earlier 1"));
  await waitFor(() =>
    expect(
      document.activeElement
        ?.closest("[data-row-id]")
        ?.getAttribute("data-row-id"),
    ).toBe("old1"),
  );
  expect(promptIndexCalls()).toBe(1);
});

test("prompt selection supersedes an active jump to the first message immediately, including keyboard activation", async () => {
  vi.stubGlobal("matchMedia", (media: string) => ({
    media,
    matches: media.includes("min-width"),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        prompts: [
          { turn: 0, text: "earlier 0" },
          { turn: 1, text: "earlier 1" },
        ],
      }),
    ),
  );
  const load = vi.fn();
  const tail = [user("u2", "latest")];
  const mid = [user("old1", "earlier 1"), ...tail];
  const { container, rerender } = render(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  const viewport = container.querySelector("#messages") as HTMLElement;
  Object.defineProperties(viewport, {
    scrollHeight: { configurable: true, value: 1200 },
    clientHeight: { configurable: true, value: 400 },
  });
  viewport.scrollTop = 800;
  fireEvent.scroll(viewport);

  await screen.findByRole("button", { name: "Prompt history" });
  const dialog = open();

  // Start ↑ jump to first message; page load is now in flight.
  fireEvent.click(screen.getByTestId("chat-scroll-top"));
  expect(load).toHaveBeenCalledTimes(1);
  rerender(
    <ChatScreen
      {...common}
      items={tail}
      userMsgIndexBase={2}
      transcriptOffset={2}
      transcriptHasOlder
      olderTranscriptLoad="loading"
      onLoadOlderTranscript={load}
    />,
  );

  // Activate unloaded prompt #2 via keyboard Enter in search (no pointer/mouse events).
  const search = dialog.getByRole("searchbox");
  fireEvent.change(search, { target: { value: "#2" } });
  fireEvent.keyDown(search, { key: "Enter" });

  // Resolving the held page with old1 must land on old1 without ↑ requesting another page for turn 0.
  rerender(
    <ChatScreen
      {...common}
      items={mid}
      userMsgIndexBase={1}
      transcriptOffset={1}
      transcriptHasOlder
      olderTranscriptLoad="idle"
      onLoadOlderTranscript={load}
    />,
  );
  await waitFor(() =>
    expect(
      document.activeElement
        ?.closest("[data-row-id]")
        ?.getAttribute("data-row-id"),
    ).toBe("old1"),
  );
  expect(load).toHaveBeenCalledTimes(1);
});
