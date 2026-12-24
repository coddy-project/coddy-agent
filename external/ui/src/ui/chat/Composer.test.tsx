import React, { useState } from "react";
import { afterEach, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { describe, expect, test } from "vitest";
import { Composer } from "./Composer";
import { setLocale } from "../i18n/i18n";
import { installMarkupFakes } from "../markup/markupFakes";
import {
  recordWorkspaceAtRecent,
  WORKSPACE_AT_RECENTS_NO_SESSION_KEY,
} from "../skills/workspaceAtRecents";

afterEach(() => cleanup());

function renderComposer(opts: { isEmpty: boolean }) {
  return render(
    <Composer
      value=""
      isEmpty={opts.isEmpty}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
}

function renderComposerWithLlm(opts: { isEmpty: boolean }) {
  return render(
    <Composer
      value=""
      isEmpty={opts.isEmpty}
      mode="agent"
      modes={["agent", "plan"]}
      llmModels={["openai/gpt-4o-mini", "openai/gpt-4o"]}
      llmModel="openai/gpt-4o-mini"
      onLlmModelChange={() => {}}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
}

test("the composer exposes its card, model and send extension anchors", () => {
  const { rerender } = renderComposerWithLlm({ isEmpty: false });
  for (const name of ["composer", "composer.model", "composer.send"])
    expect(
      document.querySelector(`[data-extension-anchor="${name}"]`),
    ).not.toBeNull();
  rerender(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(
    document.querySelector('[data-extension-anchor="composer.model"]'),
  ).toBeNull();
  expect(
    document.querySelector('[data-extension-anchor="composer.send"]'),
  ).not.toBeNull();
});

test("ask mode renders its own pill class and menu entry", () => {
  render(
    <Composer
      value=""
      isEmpty={true}
      mode="ask"
      modes={["agent", "plan", "ask"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );

  const pill = screen.getByRole("button", { name: "Ask, Mode" });
  expect(pill).toHaveClass("mode-ask");
  expect(pill).toHaveTextContent("Ask");

  fireEvent.click(pill);
  const menu = screen.getByRole("menu");
  expect(menu).toHaveTextContent("Ask");
});

test("mode menu opens down on start screen", () => {
  renderComposer({ isEmpty: true });

  fireEvent.click(screen.getByRole("button", { name: "Agent, Mode" }));

  const menu = screen.getByRole("menu");
  expect(menu).toHaveClass("opens-down");
});

test("mode menu opens up in active chat composer", () => {
  renderComposer({ isEmpty: false });

  fireEvent.click(screen.getByRole("button", { name: "Agent, Mode" }));

  const menu = screen.getByRole("menu");
  expect(menu).toHaveClass("opens-up");
});

test("switching session refocuses textarea in active chat", () => {
  const { rerender } = render(
    <Composer
      value=""
      isEmpty={false}
      sessionId="sess-a"
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  expect(ta).toHaveFocus();
  ta.blur();
  rerender(
    <Composer
      value=""
      isEmpty={false}
      sessionId="sess-b"
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(ta).toHaveFocus();
});

// On a phone or a tablet a focused field opens the on-screen keyboard over
// half of the screen: opening the start screen or a chat must not do that by
// itself. The keyboard comes when the reader taps the field.
test("a touch-only device keeps the keyboard closed on the start screen and in a chat", () => {
  stubViewport({ narrow: true, touchOnly: true });
  try {
    const hero = render(
      <Composer
        value=""
        isEmpty
        sessionId=""
        mode="agent"
        modes={["agent"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    expect(screen.getByRole("textbox", { name: "Message" })).not.toHaveFocus();
    hero.unmount();

    const { rerender } = render(
      <Composer
        value=""
        isEmpty={false}
        sessionId="sess-a"
        mode="agent"
        modes={["agent"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    const ta = screen.getByRole("textbox", { name: "Message" });
    expect(ta).not.toHaveFocus();
    rerender(
      <Composer
        value=""
        isEmpty={false}
        sessionId="sess-b"
        mode="agent"
        modes={["agent"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    expect(ta).not.toHaveFocus();
  } finally {
    vi.unstubAllGlobals();
  }
});

test("a narrow desktop window still focuses the field: it has a keyboard", () => {
  stubViewport({ narrow: true, touchOnly: false });
  try {
    render(
      <Composer
        value=""
        isEmpty
        sessionId=""
        mode="agent"
        modes={["agent"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus();
  } finally {
    vi.unstubAllGlobals();
  }
});

test("yaml model menu opens down on start screen when backends exist", () => {
  renderComposerWithLlm({ isEmpty: true });

  fireEvent.click(screen.getByRole("button", { name: "gpt-4o-mini, Model" }));

  const menu = screen.getByRole("menu");
  expect(menu).toHaveClass("opens-down");
});

test("yaml model menu opens up in active chat composer", () => {
  renderComposerWithLlm({ isEmpty: false });

  fireEvent.click(screen.getByRole("button", { name: "gpt-4o-mini, Model" }));

  const menu = screen.getByRole("menu");
  expect(menu).toHaveClass("opens-up");
});

test("one input event calls onChange once with the draft", () => {
  const onChange = vi.fn();
  render(
    <Composer
      value=""
      isEmpty
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={() => {}}
    />,
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
    target: { value: "hello" },
  });
  expect(onChange).toHaveBeenCalledOnce();
  expect(onChange).toHaveBeenCalledWith("hello");
});

test("send play disabled when input empty", () => {
  renderComposer({ isEmpty: true });
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
});

test("send play enabled when draft has text", () => {
  render(
    <Composer
      value="hi"
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.getByRole("button", { name: "Send" })).not.toBeDisabled();
});

test("click Send button calls onSend with trimmed text", () => {
  const onSend = vi.fn();
  render(
    <Composer
      value="  hello world  "
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  const btn = screen.getByRole("button", { name: "Send" });
  fireEvent.click(btn);
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith("hello world");
});

test("pressing Enter calls onSend with trimmed text", () => {
  const onSend = vi.fn();
  render(
    <Composer
      value="  test input  "
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  fireEvent.keyDown(ta, { key: "Enter", code: "Enter", charCode: 13 });
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith("test input");
});

test("the slash menu lists /docs where the reader can open", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve({
        ok: true,
        json: async () =>
          String(url).includes("/coddy/commands")
            ? {
                object: "coddy.commands",
                items: [{ name: "compact", description: "Summarize" }],
              }
            : { items: [], has_more: false, page: 1 },
      }),
    ),
  );
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={setValue}
        onSend={() => {}}
        onDocsCommand={() => {}}
      />
    );
  }
  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/do", selectionStart: 3, selectionEnd: 3 },
  });
  // No skill matches "do", yet the menu stays open on the command.
  await waitFor(() => {
    expect(screen.getByTestId("command-row-docs")).toBeTruthy();
  });
  expect(screen.getByTestId("command-row-docs").textContent).toContain(
    "documentation",
  );
  vi.unstubAllGlobals();
});

test("Tab inserts the first slash command found by substring", async () => {
  stubShell(true);
  const requests: URLSearchParams[] = [];
  const fetchMock = vi.fn(async (input: string) => {
    const url = new URL(input, "http://test");
    if (url.pathname !== "/coddy/slash-commands") {
      return { ok: true, json: async () => ({ items: [] }) };
    }
    requests.push(url.searchParams);
    const page = Number(url.searchParams.get("page"));
    const name = page === 1 ? "rpa-init" : "workspace-init";
    return {
      ok: true,
      json: async () => ({
        items: [{ name, description: "Initialize a project" }],
        has_more: page === 1,
        page,
      }),
    };
  });
  vi.stubGlobal("fetch", fetchMock);

  const onChange = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/ini", selectionStart: 4, selectionEnd: 4 },
  });

  // The listbox mounts as soon as the picker opens, while its rows are still
  // loading: wait for the row itself, or the key lands before the items.
  await screen.findByTestId("slash-command-row-rpa-init");
  fireEvent.click(screen.getByTestId("slash-command-more"));
  await screen.findByTestId("slash-command-row-workspace-init");
  expect(requests.map((params) => params.get("page"))).toEqual(["1", "2"]);
  for (const params of requests) {
    expect(params.get("q")).toBe("ini");
    expect(params.has("prefix")).toBe(false);
  }
  fireEvent.keyDown(ta, { key: "Tab", code: "Tab" });

  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("/rpa-init ");
  });
  expect(screen.queryByRole("listbox", { name: "Slash commands" })).toBeNull();
  vi.unstubAllGlobals();
});

// Regression: picking a skill while the caret sits in the middle of a draft
// used to leave two spaces between the chosen name and the text that followed
// the caret, because the inserted "/name " added a second separator.
test("Tab keeps one space between the chosen skill and the text after the caret", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({
      items: [{ name: "rpa-gen-rules", description: "Generate project rules" }],
      has_more: false,
      page: 1,
    }),
  });
  vi.stubGlobal("fetch", fetchMock);

  const onChange = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  fireEvent.change(ta, {
    target: { value: "/gen hello", selectionStart: 4, selectionEnd: 4 },
  });

  // The listbox mounts as soon as the picker opens, while its rows are still
  // loading: wait for the row itself, or the key lands before the items.
  await screen.findByTestId("slash-command-row-rpa-gen-rules");
  fireEvent.keyDown(ta, { key: "Tab", code: "Tab" });

  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("/rpa-gen-rules hello");
  });
  // The caret stands before the whitespace that already followed the draft.
  await waitFor(() => {
    expect(ta.selectionStart).toBe("/rpa-gen-rules".length);
  });
  vi.unstubAllGlobals();
});

test("clicking a skill row keeps one space between the chosen skill and the text after the caret", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({
      items: [{ name: "rpa-gen-rules", description: "Generate project rules" }],
      has_more: false,
      page: 1,
    }),
  });
  vi.stubGlobal("fetch", fetchMock);

  const onChange = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  fireEvent.change(ta, {
    target: { value: "/gen hello", selectionStart: 4, selectionEnd: 4 },
  });

  const row = await screen.findByTestId("slash-command-row-rpa-gen-rules");
  fireEvent.mouseDown(row);

  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("/rpa-gen-rules hello");
  });
  await waitFor(() => {
    expect(ta.selectionStart).toBe("/rpa-gen-rules".length);
  });
  vi.unstubAllGlobals();
});

// Regression: while a turn ran, the skills picker drew its rows and took a
// click, but every key of it was refused, so Tab fell through to the browser
// and moved the focus to the attach control instead of completing the name.
test("Tab completes a skill name while a turn runs", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({
      items: [{ name: "nd-search", description: "Search the web" }],
      has_more: false,
      page: 1,
    }),
  });
  vi.stubGlobal("fetch", fetchMock);

  const onChange = vi.fn();
  const onQueue = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={() => {}}
        generating
        onQueue={onQueue}
        onStop={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/nd-", selectionStart: 4, selectionEnd: 4 },
  });

  // The listbox mounts as soon as the picker opens, while its rows are still
  // loading: wait for the row itself, or the key lands before the items.
  await screen.findByTestId("slash-command-row-nd-search");
  fireEvent.keyDown(ta, { key: "Tab", code: "Tab" });

  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("/nd-search ");
  });
  // The key belonged to the picker, so it never reached the queue.
  expect(onQueue).not.toHaveBeenCalled();
  expect(screen.queryByRole("listbox", { name: "Slash commands" })).toBeNull();
  vi.unstubAllGlobals();
});

test("composer highlights only the active slash draft at caret", () => {
  const s = "asdfasf /find-skills asdfasdf";
  render(
    <Composer
      value={s}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  const caret = s.indexOf("/") + "/find-skil".length;
  ta.focus();
  ta.setSelectionRange(caret, caret);
  fireEvent.select(ta);

  const chip = screen.getByTestId("composer-skill-chip");
  expect(chip).toHaveTextContent("/find-skil");
});

test("no slash chip and no menu after API returns zero commands for prefix", async () => {
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({ items: [], has_more: false, page: 1 }),
  });
  vi.stubGlobal("fetch", fetchMock);

  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={setValue}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/as", selectionStart: 3, selectionEnd: 3 },
  });

  await waitFor(() => {
    expect(fetchMock).toHaveBeenCalled();
  });
  await waitFor(() => {
    expect(screen.queryByTestId("composer-skill-chip")).toBeNull();
  });
  expect(screen.queryByRole("listbox", { name: "Slash commands" })).toBeNull();

  vi.unstubAllGlobals();
});

test("extending a no-match prefix does not reopen slash menu or refetch", async () => {
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({ items: [], has_more: false, page: 1 }),
  });
  vi.stubGlobal("fetch", fetchMock);

  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={setValue}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/adf", selectionStart: 4, selectionEnd: 4 },
  });
  // The composer also fetches /coddy/commands once on mount, so count only the
  // skills endpoint to prove the no-match prefix is not refetched.
  const slashCalls = () =>
    fetchMock.mock.calls.filter((c: unknown[]) =>
      String(c[0]).includes("/coddy/slash-commands"),
    ).length;
  await waitFor(() => expect(slashCalls()).toBe(1));
  await waitFor(() => {
    expect(
      screen.queryByRole("listbox", { name: "Slash commands" }),
    ).toBeNull();
  });
  fireEvent.change(ta, {
    target: {
      value: "/adfadsfgaf",
      selectionStart: "/adfadsfgaf".length,
      selectionEnd: "/adfadsfgaf".length,
    },
  });
  await new Promise((r) => setTimeout(r, 250));
  expect(slashCalls()).toBe(1);
  expect(screen.queryByRole("listbox", { name: "Slash commands" })).toBeNull();
  expect(screen.queryByTestId("composer-skill-chip")).toBeNull();

  vi.unstubAllGlobals();
});

test("slash menu shows a Commands group from /coddy/commands", async () => {
  // Force the mobile bottom-sheet menu so the picker renders without needing
  // getBoundingClientRect (null under jsdom), matching the Tab-picker test.
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn((url: string) => {
    if (String(url).includes("/coddy/commands")) {
      return Promise.resolve({
        ok: true,
        json: async () => ({
          object: "coddy.commands",
          items: [
            { name: "compact", description: "Summarize history" },
            { name: "plugin", description: "Manage plugins" },
          ],
        }),
      });
    }
    return Promise.resolve({
      ok: true,
      json: async () => ({
        items: [{ name: "some-skill", description: "A skill" }],
        has_more: false,
        page: 1,
      }),
    });
  });
  vi.stubGlobal("fetch", fetchMock);

  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={setValue}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/", selectionStart: 1, selectionEnd: 1 },
  });

  // The built-in commands render as their own "Commands" group beside skills.
  await waitFor(() => {
    expect(screen.getByTestId("command-row-compact")).toBeTruthy();
  });
  expect(screen.getByTestId("command-row-plugin")).toBeTruthy();
  // /docs is the browser's own: listed only where it can open the reader.
  expect(screen.queryByTestId("command-row-docs")).toBeNull();
  expect(screen.getByText("Commands")).toBeTruthy();
  expect(screen.getByTestId("slash-command-row-some-skill")).toBeTruthy();

  vi.unstubAllGlobals();
});

// /docs is the console's help command; in the web UI it opens the reader
// instead of going to the agent as a prompt.
describe("/docs", () => {
  function renderWith(
    value: string,
    extra: Partial<Parameters<typeof Composer>[0]> = {},
  ) {
    const onSend = vi.fn();
    const onDocsCommand = vi.fn();
    const onQueue = vi.fn();
    render(
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={onSend}
        onQueue={onQueue}
        onDocsCommand={onDocsCommand}
        {...extra}
      />,
    );
    return { onSend, onDocsCommand, onQueue };
  }

  test("opens the reader with what follows it, and sends nothing", () => {
    const { onSend, onDocsCommand } = renderWith("  /docs telegram proxy ");
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
      key: "Enter",
    });
    expect(onDocsCommand).toHaveBeenCalledWith("telegram proxy");
    expect(onSend).not.toHaveBeenCalled();
  });

  test("the send button does the same", () => {
    const { onSend, onDocsCommand } = renderWith("/docs");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(onDocsCommand).toHaveBeenCalledWith("");
    expect(onSend).not.toHaveBeenCalled();
  });

  test("works while a turn runs instead of joining the queue", () => {
    const { onQueue, onDocsCommand } = renderWith(
      "/docs features/mentions#completion",
      {
        generating: true,
      },
    );
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
      key: "Enter",
    });
    expect(onDocsCommand).toHaveBeenCalledWith("features/mentions#completion");
    expect(onQueue).not.toHaveBeenCalled();
  });

  test("a word that only starts like it is an ordinary prompt", () => {
    const { onSend, onDocsCommand } = renderWith("/docsify the readme");
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
      key: "Enter",
    });
    expect(onDocsCommand).not.toHaveBeenCalled();
    expect(onSend).toHaveBeenCalledWith("/docsify the readme");
  });
});

test("/mcp opens MCP settings without sending a prompt", () => {
  const onSend = vi.fn();
  const onMCPCommand = vi.fn();
  render(
    <Composer
      value=" /mcp "
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
      onMCPCommand={onMCPCommand}
    />,
  );
  fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
    key: "Enter",
  });
  expect(onMCPCommand).toHaveBeenCalledOnce();
  expect(onSend).not.toHaveBeenCalled();
});

// The console opens its /mcp controls whatever follows the command; the web
// composer does the same rather than send "/mcp github" to the model. A word
// that only starts with the command is an ordinary prompt.
test.each([
  ["/mcp github", true],
  ["/mcp\tgithub tools", true],
  ["/mcpx", false],
  ["/mcp-servers", false],
])("%j runs the MCP command: %s", (value, opens) => {
  const onSend = vi.fn();
  const onMCPCommand = vi.fn();
  render(
    <Composer
      value={value}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
      onMCPCommand={onMCPCommand}
    />,
  );
  fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
    key: "Enter",
  });
  expect(onMCPCommand).toHaveBeenCalledTimes(opens ? 1 : 0);
  expect(onSend).toHaveBeenCalledTimes(opens ? 0 : 1);
});

test("generating shows stop and calls onStop", () => {
  let stopped = false;
  render(
    <Composer
      value=""
      isEmpty={true}
      generating={true}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
      onStop={() => {
        stopped = true;
      }}
    />,
  );
  const b = screen.getByRole("button", { name: "Stop generation" });
  expect(b).not.toBeDisabled();
  expect(b).toHaveClass("composer-send-stop");
  expect(
    b.querySelector(".composer-send-glyph .composer-stop-square"),
  ).toBeTruthy();
  expect(b.closest(".composer-bar-actions")).toBeTruthy();
  fireEvent.click(b);
  expect(stopped).toBe(true);
});

// The tip is one line: how much of the window is used, and the two numbers
// that say it. The five lines it used to be - input, output, total and the
// window - repeated the popover the ring opens, badly.
test("the context tip is the percent and the tokens, and follows the model's window", () => {
  const usage = {
    inputTokens: 800000,
    outputTokens: 200000,
    totalTokens: 1000000,
  };
  const { rerender } = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={usage}
      contextPct={1.0}
      maxContextTokens={100000}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const tip = () => screen.getByRole("tooltip").textContent ?? "";
  expect(tip()).toBe("1.0% \u00b7 1.0k / 100k");

  rerender(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={usage}
      contextPct={10.0}
      maxContextTokens={10000}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(tip()).toBe("10.0% \u00b7 1.0k / 10.0k");
});

test("context tooltip hidden until pointer leaves ring after closing breakdown", () => {
  const breakdown = {
    systemPrompt: 100,
    toolDefinitions: 200,
    rules: 0,
    skills: 0,
    mcp: 0,
    subagents: 0,
    conversation: 100,
    estimatedTotal: 400,
  };
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      contextPct={5}
      maxContextTokens={10000}
      contextBreakdown={breakdown}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const host = screen.getByTestId("composer-context-ring-host");
  fireEvent.mouseEnter(host);
  expect(screen.getByRole("tooltip")).toBeTruthy();
  fireEvent.click(host);
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.mouseDown(document.body);
  expect(screen.queryByTestId("context-breakdown-popover")).toBeNull();
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.mouseLeave(host);
  fireEvent.mouseEnter(host);
  expect(screen.getByRole("tooltip")).toBeTruthy();
});

test("click context ring opens breakdown popover; Escape closes", () => {
  const breakdown = {
    systemPrompt: 100,
    toolDefinitions: 200,
    rules: 300,
    skills: 150,
    mcp: 50,
    subagents: 0,
    conversation: 1200,
    estimatedTotal: 2000,
  };
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={{ inputTokens: 800, outputTokens: 200, totalTokens: 1000 }}
      contextPct={10.0}
      maxContextTokens={10000}
      contextBreakdown={breakdown}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.queryByTestId("context-breakdown-popover")).toBeNull();
  fireEvent.click(screen.getByTestId("composer-context-ring-host"));
  expect(screen.getByTestId("context-breakdown-popover")).toBeTruthy();
  expect(screen.getByTestId("context-breakdown-row-rules")).toBeTruthy();
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByTestId("context-breakdown-popover")).toBeNull();
});

test("context popover percent follows breakdown not cumulative tokenUsage pct", () => {
  const breakdown = {
    systemPrompt: 851,
    toolDefinitions: 1950,
    rules: 14867,
    skills: 45,
    mcp: 0,
    subagents: 0,
    conversation: 6074,
    estimatedTotal: 23787,
  };
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={{
        inputTokens: 800000,
        outputTokens: 20000,
        totalTokens: 820000,
      }}
      contextPct={100}
      maxContextTokens={128000}
      contextBreakdown={breakdown}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  fireEvent.click(screen.getByTestId("composer-context-ring-host"));
  expect(screen.getByText("19% used")).toBeTruthy();
  const fg = document.querySelector(
    ".context-ring-fg",
  ) as SVGCircleElement | null;
  expect(fg).toBeTruthy();
  const c = 2 * Math.PI * 12;
  const off = Number.parseFloat(fg!.getAttribute("stroke-dashoffset") || "0");
  expect(off).toBeCloseTo(c * (1 - 23787 / 128000), 1);
});

// The tip counts the same tokens the ring fills by: the context window, not
// the session's cumulative usage. With 820k lifetime tokens in a 128k window
// holding ~24k, the line used to read "19% · 820k / 128k" (issue #732).
test("the context tip counts the window's tokens, not cumulative usage", () => {
  const breakdown = {
    systemPrompt: 851,
    toolDefinitions: 1950,
    rules: 14867,
    skills: 45,
    mcp: 0,
    subagents: 0,
    conversation: 6074,
    estimatedTotal: 23787,
  };
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={{
        inputTokens: 800000,
        outputTokens: 20000,
        totalTokens: 820000,
      }}
      maxContextTokens={128000}
      contextBreakdown={breakdown}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.getByRole("tooltip").textContent ?? "").toBe(
    "18.6% · 23.7k / 128k",
  );
});

test("the context tip does not use lifetime tokens when the window is unknown", () => {
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={{
        inputTokens: 800000,
        outputTokens: 20000,
        totalTokens: 820000,
      }}
      maxContextTokens={128000}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.getByRole("tooltip").textContent ?? "").toBe(
    "Context usage unavailable · max 128k",
  );
});

test("context meter fill width reflects usage percent", () => {
  const breakdown = {
    systemPrompt: 500,
    toolDefinitions: 1000,
    rules: 0,
    skills: 100,
    mcp: 0,
    subagents: 0,
    conversation: 400,
    estimatedTotal: 2000,
  };
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      tokenUsage={{ inputTokens: 800, outputTokens: 200, totalTokens: 1000 }}
      contextPct={10.0}
      maxContextTokens={20000}
      contextBreakdown={breakdown}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  fireEvent.click(screen.getByTestId("composer-context-ring-host"));
  const fill = screen.getByTestId("context-meter-fill");
  expect(fill.style.width).toBe("10%");
});
function stubMatchMediaMobile(isMobile: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: isMobile,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
}

// The card holds the field and the bar, nothing above the field: the wand
// stands in the field's top right corner, so the placeholder starts at the top.
test("the improve-prompt button stands in the field's corner and the card has no chip row", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value="fix memory thing"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const button = screen.getByTestId("composer-enhance-btn");
  expect(button).toHaveAttribute("title", "Improve prompt");
  expect(button.parentElement).toHaveClass("composer-field-wrap");
  expect(button.closest(".composer-bar")).toBeNull();
  expect(document.querySelector(".composer-context-row")).toBeNull();
  // The environment is an item of the nav rail, not a chip of the composer.
  expect(screen.queryByTestId("nav-environment")).toBeNull();
  vi.unstubAllGlobals();
});

const pickCtx = {
  path: "/w/demo",
  name: "demo",
  is_git_repo: true,
  is_worktree: false,
  repo_root: "/w/demo",
  branch: "main",
  branches: ["main", "feat/x"],
};

// Before the chat starts, where it will work is still a choice: the plate over
// the card offers the folder and the branch as picks and the worktree as a
// checkbox. Git's count waits for a session.
test("before a chat starts the folder, branch and worktree are picks on the plate over the card", () => {
  stubMatchMediaMobile(false);
  const onWorkspacePickBranch = vi.fn();
  render(
    <Composer
      value=""
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
      workspaceCtx={pickCtx}
      onWorkspacePickFolder={() => {}}
      onWorkspacePickBranch={onWorkspacePickBranch}
      onWorktreeToggle={() => {}}
    />,
  );
  const plate = screen.getByTestId("workspace-bar");
  expect(plate).toHaveClass("workspace-bar--pick");
  const card = document.querySelector(".composer-card")!;
  expect(plate.nextElementSibling).toBe(card);
  expect(card).toHaveClass("composer-card--joined");
  const folder = within(plate).getByTestId("composer-workspace-chip");
  expect(folder.tagName).toBe("BUTTON");
  expect(folder.textContent).toBe("demo");
  const branch = within(plate).getByTestId("composer-branch-chip");
  expect(branch.textContent).toBe("main");
  expect(within(plate).getByTestId("composer-worktree-checkbox")).toBeTruthy();
  expect(within(plate).queryByTestId("workspace-bar-edits")).toBeNull();
  fireEvent.click(branch);
  fireEvent.click(screen.getByTestId("workspace-branch-row-feat/x"));
  expect(onWorkspacePickBranch).toHaveBeenCalledWith("feat/x", false);
  vi.unstubAllGlobals();
});

// The worktree choice is the browser's for every folder, but a folder with no
// git index has no branch to switch: the plate offers the folder alone, even
// with the worktree checkbox switched on.
test("a folder in no repository: the plate offers the folder alone", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      worktreePref={true}
      value=""
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
      workspaceCtx={{
        path: "/tmp/plain",
        name: "plain",
        is_git_repo: false,
        is_worktree: false,
      }}
      onWorkspacePickFolder={() => {}}
    />,
  );
  const plate = screen.getByTestId("workspace-bar");
  expect(within(plate).getByTestId("composer-workspace-chip").textContent).toBe(
    "plain",
  );
  expect(within(plate).queryByTestId("composer-branch-chip")).toBeNull();
  expect(within(plate).queryByTestId("composer-worktree-checkbox")).toBeNull();
  expect(within(plate).queryByTestId("workspace-bar-edits")).toBeNull();
  vi.unstubAllGlobals();
});

test("enhance button posts the draft and replaces it with the result", async () => {
  stubMatchMediaMobile(false);
  const onChange = vi.fn();
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({
      object: "coddy.enhance_prompt",
      text: "Refactor the memory endpoint and add tests.",
    }),
  });
  vi.stubGlobal("fetch", fetchMock);
  render(
    <Composer
      value="fix memory thing"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={() => {}}
    />,
  );

  fireEvent.click(screen.getByTestId("composer-enhance-btn"));
  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith(
      "Refactor the memory endpoint and add tests.",
    );
  });
  const call = fetchMock.mock.calls.find(
    ([url]) => url === "/coddy/enhance-prompt",
  );
  expect(call).toBeDefined();
  expect(call![0]).toBe("/coddy/enhance-prompt");
  expect(JSON.parse((call![1] as RequestInit).body as string)).toEqual({
    text: "fix memory thing",
  });
  vi.unstubAllGlobals();
});

test("enhance request carries the active session id", async () => {
  stubMatchMediaMobile(false);
  const fetchMock = vi.fn().mockResolvedValue({
    ok: true,
    json: async () => ({ text: "Better draft." }),
  });
  vi.stubGlobal("fetch", fetchMock);
  render(
    <Composer
      value="fix memory thing"
      isEmpty={false}
      sessionId="sess_abc123"
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );

  fireEvent.click(screen.getByTestId("composer-enhance-btn"));
  await waitFor(() => expect(fetchMock).toHaveBeenCalled());
  const call = fetchMock.mock.calls.find(
    ([url]) => url === "/coddy/enhance-prompt",
  );
  expect(call).toBeDefined();
  const init = call![1] as RequestInit;
  expect((init.headers as Record<string, string>)["X-Coddy-Session-ID"]).toBe(
    "sess_abc123",
  );
  vi.unstubAllGlobals();
});

test("Ctrl+Z restores the draft before prompt enhancement", async () => {
  stubMatchMediaMobile(false);
  const onChange = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ text: "Better draft." }),
    }),
  );
  render(
    <Composer
      value="fix memory thing"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={(_mode) => {}}
      onChange={onChange}
      onSend={() => {}}
    />,
  );

  fireEvent.click(screen.getByTestId("composer-enhance-btn"));
  await waitFor(() => expect(onChange).toHaveBeenCalledWith("Better draft."));
  const ta = screen.getByRole("textbox", { name: "Message" });
  // A Ctrl+Z the input method is composing with is its own undo.
  fireEvent.keyDown(ta, { key: "z", ctrlKey: true, isComposing: true });
  expect(onChange).toHaveBeenLastCalledWith("Better draft.");
  fireEvent.keyDown(ta, { key: "z", ctrlKey: true });
  expect(onChange).toHaveBeenLastCalledWith("fix memory thing");
  vi.unstubAllGlobals();
});

/**
 * Answers `matchMedia` per query: `narrow` for the width breakpoint of the
 * stacked shell, `touchOnly` for the no-hover coarse-pointer query. The Enter
 * rule follows the input device, the layout follows the width, and a narrow
 * desktop window is the case where the two differ.
 */
function stubViewport(opts: { narrow: boolean; touchOnly: boolean }) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("max-width")
      ? opts.narrow
      : query.includes("hover") || query.includes("pointer")
        ? opts.touchOnly
        : false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }));
}

function renderEnterComposer(value = "hello") {
  const onSend = vi.fn();
  const onChange = vi.fn();
  render(
    <Composer
      value={value}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={onSend}
    />,
  );
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  return { onSend, onChange, ta };
}

test("a narrow desktop window: Enter sends", () => {
  stubViewport({ narrow: true, touchOnly: false });
  const { onSend, ta } = renderEnterComposer();
  expect(fireEvent.keyDown(ta, { key: "Enter" })).toBe(false);
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith("hello");
  vi.unstubAllGlobals();
});

test("Ctrl+Enter inserts a newline at the caret and does not send", () => {
  stubViewport({ narrow: false, touchOnly: false });
  const { onSend, onChange, ta } = renderEnterComposer();
  ta.setSelectionRange(3, 3);
  expect(fireEvent.keyDown(ta, { key: "Enter", ctrlKey: true })).toBe(false);
  expect(onSend).not.toHaveBeenCalled();
  expect(onChange).toHaveBeenCalledWith("hel\nlo");
  vi.unstubAllGlobals();
});

test("Ctrl+Enter replaces a selection with the newline", () => {
  stubViewport({ narrow: true, touchOnly: false });
  const { onSend, onChange, ta } = renderEnterComposer();
  ta.setSelectionRange(1, 4);
  fireEvent.keyDown(ta, { key: "Enter", ctrlKey: true });
  expect(onSend).not.toHaveBeenCalled();
  expect(onChange).toHaveBeenCalledWith("h\no");
  vi.unstubAllGlobals();
});

test("Ctrl+Enter expands a fence marker into an editable monospace code block", () => {
  stubViewport({ narrow: false, touchOnly: false });
  const { onSend, onChange, ta } = renderEnterComposer("before\n```");
  ta.setSelectionRange("before\n```".length, "before\n```".length);
  fireEvent.keyDown(ta, { key: "Enter", ctrlKey: true });

  expect(onSend).not.toHaveBeenCalled();
  expect(onChange).toHaveBeenCalledWith("before\n```\n\n```");
  expect(ta.closest(".composer-stack")).toHaveClass("composer-code-editing");
  vi.unstubAllGlobals();
});

test("Shift+Enter leaves the newline to the browser and does not send", () => {
  stubViewport({ narrow: false, touchOnly: false });
  const { onSend, onChange, ta } = renderEnterComposer();
  expect(fireEvent.keyDown(ta, { key: "Enter", shiftKey: true })).toBe(true);
  expect(onSend).not.toHaveBeenCalled();
  expect(onChange).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

test("Enter that confirms an IME candidate does not send", () => {
  stubViewport({ narrow: false, touchOnly: false });
  const { onSend, ta } = renderEnterComposer();
  fireEvent.keyDown(ta, { key: "Enter", isComposing: true });
  fireEvent.keyDown(ta, { key: "Enter", keyCode: 229 });
  expect(onSend).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

test("a touch-only phone: Return inserts a newline and the Send button sends", () => {
  stubViewport({ narrow: true, touchOnly: true });
  const { onSend, ta } = renderEnterComposer();
  expect(fireEvent.keyDown(ta, { key: "Enter" })).toBe(true);
  expect(onSend).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(onSend).toHaveBeenCalledWith("hello");
  vi.unstubAllGlobals();
});

test("the keyboard's Enter key is labelled send, or enter on a touch-only phone", () => {
  stubViewport({ narrow: true, touchOnly: false });
  const first = renderEnterComposer();
  expect(first.ta).toHaveAttribute("enterkeyhint", "send");
  cleanup();
  stubViewport({ narrow: true, touchOnly: true });
  const second = renderEnterComposer();
  expect(second.ta).toHaveAttribute("enterkeyhint", "enter");
  vi.unstubAllGlobals();
});

test("attach button hidden when llmModelMultimodal is false", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value=""
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      llmModels={["openai/gpt-4o"]}
      llmModel="openai/gpt-4o"
      llmModelMultimodal={false}
      onLlmModelChange={() => {}}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.queryByTestId("composer-attach-btn")).toBeNull();
  vi.unstubAllGlobals();
});

test("attach button visible when llmModelMultimodal is true", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value=""
      isEmpty={true}
      mode="agent"
      modes={["agent", "plan"]}
      llmModels={["openai/gpt-4o"]}
      llmModel="openai/gpt-4o"
      llmModelMultimodal={true}
      onLlmModelChange={() => {}}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.getByTestId("composer-attach-btn")).toBeTruthy();
  vi.unstubAllGlobals();
});

test("selecting a file shows attachment chip", async () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value="hello"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const fileInput = screen.getByTestId(
    "composer-file-input",
  ) as HTMLInputElement;
  const file = new File(["content"], "photo.png", { type: "image/png" });
  fireEvent.change(fileInput, { target: { files: [file] } });
  await waitFor(() => {
    expect(
      screen.getByRole("button", { name: "Remove photo.png" }),
    ).toBeTruthy();
  });
  vi.unstubAllGlobals();
});

test("send with attached file passes files to onSend", async () => {
  stubMatchMediaMobile(false);
  const onSend = vi.fn();
  render(
    <Composer
      value="describe this"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  const fileInput = screen.getByTestId(
    "composer-file-input",
  ) as HTMLInputElement;
  const file = new File(["data"], "img.png", { type: "image/png" });
  fireEvent.change(fileInput, { target: { files: [file] } });
  await waitFor(() => screen.getByRole("button", { name: "Remove img.png" }));
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(onSend).toHaveBeenCalledWith("describe this", [file]);
  vi.unstubAllGlobals();
});

test("Tab queues the alternate mode and clears attached images", async () => {
  stubMatchMediaMobile(false);
  const onQueue = vi.fn();
  render(
    <Composer
      value="inspect this"
      isEmpty={false}
      generating={true}
      mode="agent"
      modes={["agent"]}
      llmModelMultimodal={true}
      queueMode="steer"
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
      onQueue={onQueue}
    />,
  );
  const file = new File(["image"], "img.png", { type: "image/png" });
  fireEvent.change(screen.getByTestId("composer-file-input"), {
    target: { files: [file] },
  });
  await waitFor(() => screen.getByRole("button", { name: "Remove img.png" }));
  fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
    key: "Tab",
  });
  expect(onQueue).toHaveBeenCalledWith("inspect this", "after_turn", [file]);
  expect(screen.queryByRole("button", { name: "Remove img.png" })).toBeNull();
  vi.unstubAllGlobals();
});

/** jsdom has no real clipboard: dispatch a native paste event carrying image items. */
function pasteWithImages(el: Element, files: File[]) {
  const ev = new Event("paste", { bubbles: true, cancelable: true });
  Object.defineProperty(ev, "clipboardData", {
    value: {
      items: files.map((f) => ({
        kind: "file",
        type: f.type,
        getAsFile: () => f,
      })),
    },
    configurable: true,
  });
  fireEvent(el, ev);
}

/** jsdom has no DataTransfer: dispatch a native drop event carrying files. */
function dropFiles(el: Element, files: File[]) {
  const ev = new Event("drop", { bubbles: true, cancelable: true });
  Object.defineProperty(ev, "dataTransfer", {
    value: { types: ["Files"], files },
    configurable: true,
  });
  fireEvent(el, ev);
}

// A browser that cannot draw (jsdom without the markup fakes) attaches a
// pasted picture at once, without the markup editor.
test("pasting an image attaches it under a deterministic pasted-N name", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", { name: "Message" });
  pasteWithImages(ta, [new File(["img"], "image.png", { type: "image/png" })]);
  expect(
    screen.getByRole("button", { name: "Remove pasted-1.png" }),
  ).toBeTruthy();
  pasteWithImages(ta, [
    new File(["img2"], "image.png", { type: "image/jpeg" }),
  ]);
  expect(
    screen.getByRole("button", { name: "Remove pasted-2.jpg" }),
  ).toBeTruthy();
  vi.unstubAllGlobals();
});

test("pasting an image when the model is not multimodal shows a hint and no chip", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={false}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", { name: "Message" });
  pasteWithImages(ta, [new File(["img"], "image.png", { type: "image/png" })]);
  expect(screen.getByTestId("composer-attach-hint").textContent).toBe(
    "Selected model cannot accept attachments",
  );
  expect(
    screen.queryByRole("button", { name: "Remove pasted-1.png" }),
  ).toBeNull();
  vi.unstubAllGlobals();
});

test("plain-text paste attaches nothing and shows no hint", () => {
  stubMatchMediaMobile(false);
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={false}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const ta = screen.getByRole("textbox", { name: "Message" });
  const ev = new Event("paste", { bubbles: true, cancelable: true });
  Object.defineProperty(ev, "clipboardData", { value: { items: [] } });
  fireEvent(ta, ev);
  expect(screen.queryByTestId("composer-attach-hint")).toBeNull();
  expect(
    screen.queryByRole("button", { name: "Remove pasted-1.png" }),
  ).toBeNull();
  vi.unstubAllGlobals();
});

test("dropping files on the composer card attaches them", () => {
  stubMatchMediaMobile(false);
  const { container } = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const card = container.querySelector(".composer-card") as HTMLElement;
  dropFiles(card, [new File(["data"], "img.png", { type: "image/png" })]);
  expect(screen.getByRole("button", { name: "Remove img.png" })).toBeTruthy();
  vi.unstubAllGlobals();
});

test("dropping files when the model is not multimodal shows a hint", () => {
  stubMatchMediaMobile(false);
  const { container } = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={false}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const card = container.querySelector(".composer-card") as HTMLElement;
  dropFiles(card, [new File(["data"], "img.png", { type: "image/png" })]);
  expect(screen.getByTestId("composer-attach-hint").textContent).toBe(
    "Selected model cannot accept attachments",
  );
  expect(screen.queryByRole("button", { name: "Remove img.png" })).toBeNull();
  vi.unstubAllGlobals();
});

test("dragging files over the composer card toggles the drop-target affordance", () => {
  stubMatchMediaMobile(false);
  const { container } = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const card = container.querySelector(".composer-card") as HTMLElement;
  const dragOver = new Event("dragover", { bubbles: true, cancelable: true });
  Object.defineProperty(dragOver, "dataTransfer", {
    value: { types: ["Files"] },
  });
  fireEvent(card, dragOver);
  expect(card).toHaveClass("composer-card--dragover");
  const dragLeave = new Event("dragleave", { bubbles: true, cancelable: true });
  fireEvent(card, dragLeave);
  expect(card).not.toHaveClass("composer-card--dragover");
  vi.unstubAllGlobals();
});

test("image attachments render a thumbnail; non-image ones keep the icon", () => {
  stubMatchMediaMobile(false);
  const createObjectURL = vi.fn(() => "blob:coddy-thumb-1");
  const revokeObjectURL = vi.fn();
  const urlCtor = URL as unknown as {
    createObjectURL?: ((f: File) => string) | undefined;
    revokeObjectURL?: ((u: string) => void) | undefined;
  };
  const origCreate = urlCtor.createObjectURL;
  const origRevoke = urlCtor.revokeObjectURL;
  urlCtor.createObjectURL = createObjectURL;
  urlCtor.revokeObjectURL = revokeObjectURL;
  try {
    render(
      <Composer
        value=""
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        llmModelMultimodal={true}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    const fileInput = screen.getByTestId(
      "composer-file-input",
    ) as HTMLInputElement;
    fireEvent.change(fileInput, {
      target: {
        files: [
          new File(["data"], "img.png", { type: "image/png" }),
          new File(["data"], "notes.txt", { type: "text/plain" }),
        ],
      },
    });
    const thumbs = screen.getAllByTestId("composer-attachment-thumb");
    expect(thumbs).toHaveLength(1);
    expect(thumbs[0]?.getAttribute("src")).toBe("blob:coddy-thumb-1");
    const imgChip = thumbs[0]?.closest(".composer-attachment-chip");
    expect(imgChip).toHaveClass("composer-attachment-chip--image");
    expect(screen.getByText("notes.txt")).toBeTruthy();
  } finally {
    urlCtor.createObjectURL = origCreate;
    urlCtor.revokeObjectURL = origRevoke;
    vi.unstubAllGlobals();
  }
});

/** Renders the composer with one image and one text attachment already picked. */
function renderComposerWithAttachments(onSend = () => {}) {
  stubMatchMediaMobile(false);
  const urlCtor = URL as unknown as {
    createObjectURL?: ((f: File) => string) | undefined;
    revokeObjectURL?: ((u: string) => void) | undefined;
  };
  const orig = {
    create: urlCtor.createObjectURL,
    revoke: urlCtor.revokeObjectURL,
  };
  urlCtor.createObjectURL = vi.fn(() => "blob:coddy-card-1");
  urlCtor.revokeObjectURL = vi.fn();
  const view = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  fireEvent.change(screen.getByTestId("composer-file-input"), {
    target: {
      files: [
        new File(["data"], "img.png", { type: "image/png" }),
        new File(["data"], "notes.txt", { type: "text/plain" }),
      ],
    },
  });
  return {
    ...view,
    restore: () => {
      urlCtor.createObjectURL = orig.create;
      urlCtor.revokeObjectURL = orig.revoke;
      vi.unstubAllGlobals();
    },
  };
}

// An image is big enough to recognise before it is sent, and a click enlarges
// it in the same viewer the documentation reader uses. A file that is not an
// image keeps the icon chip it always had.
test("an image attachment is a preview card that opens the picture enlarged", () => {
  const { restore } = renderComposerWithAttachments();
  try {
    const thumb = screen.getByTestId("composer-attachment-thumb");
    const card = thumb.closest(".composer-attachment-chip");
    expect(card).toHaveClass("composer-attachment-card");
    expect(
      screen.getByText("notes.txt").closest(".composer-attachment-chip"),
    ).not.toHaveClass("composer-attachment-card");

    expect(document.querySelector(".docs-lightbox")).toBeNull();
    fireEvent.click(screen.getByLabelText("Open img.png enlarged"));
    const shown = document.querySelector(
      ".docs-lightbox-stage img",
    ) as HTMLImageElement | null;
    expect(shown?.getAttribute("src")).toBe("blob:coddy-card-1");

    fireEvent.click(screen.getByTestId("docs-lightbox-close"));
    expect(document.querySelector(".docs-lightbox")).toBeNull();
  } finally {
    restore();
  }
});

// The remove control moved onto the card, over the picture: it must still take
// the attachment away rather than enlarge what it is removing.
test("removing a preview card drops the attachment and opens nothing", () => {
  const { restore } = renderComposerWithAttachments();
  try {
    fireEvent.click(screen.getByLabelText("Remove img.png"));
    expect(screen.queryByTestId("composer-attachment-thumb")).toBeNull();
    expect(document.querySelector(".docs-lightbox")).toBeNull();
    expect(screen.getByText("notes.txt")).toBeTruthy();
  } finally {
    restore();
  }
});

test("send is enabled by an image alone and sends empty text with the files", async () => {
  stubMatchMediaMobile(false);
  const onSend = vi.fn();
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  const sendBtn = screen.getByRole("button", {
    name: "Send",
  }) as HTMLButtonElement;
  expect(sendBtn.disabled).toBe(true);
  const ta = screen.getByRole("textbox", { name: "Message" });
  pasteWithImages(ta, [new File(["img"], "image.png", { type: "image/png" })]);
  await waitFor(() =>
    screen.getByRole("button", { name: "Remove pasted-1.png" }),
  );
  expect(sendBtn.disabled).toBe(false);
  fireEvent.click(sendBtn);
  expect(onSend).toHaveBeenCalledTimes(1);
  const [sentText, sentFiles] = onSend.mock.calls[0] as [string, File[]];
  expect(sentText).toBe("");
  expect(sentFiles).toHaveLength(1);
  expect(sentFiles[0]?.name).toBe("pasted-1.png");
  vi.unstubAllGlobals();
});

test("attached images stay visible but are not sent after switching to a non-multimodal model", async () => {
  stubMatchMediaMobile(false);
  const onSend = vi.fn();
  const common = {
    isEmpty: false,
    mode: "agent",
    modes: ["agent", "plan"],
    onModeChange: () => {},
    onChange: () => {},
    onSend,
  };
  const { rerender } = render(
    <Composer {...common} value="" llmModelMultimodal={true} />,
  );
  const fileInput = screen.getByTestId(
    "composer-file-input",
  ) as HTMLInputElement;
  fireEvent.change(fileInput, {
    target: {
      files: [new File(["img"], "photo.png", { type: "image/png" })],
    },
  });
  await waitFor(() => screen.getByRole("button", { name: "Remove photo.png" }));

  rerender(<Composer {...common} value="" llmModelMultimodal={false} />);
  const chip = screen
    .getByRole("button", { name: "Remove photo.png" })
    .closest(".composer-attachment-chip");
  expect(chip).toHaveClass("composer-attachment-chip--disabled");
  expect(chip).toHaveAttribute("aria-disabled", "true");
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

  rerender(
    <Composer
      {...common}
      value="send only this text"
      llmModelMultimodal={false}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(onSend).toHaveBeenCalledTimes(1);
  expect(onSend).toHaveBeenCalledWith("send only this text");
  expect(screen.getByRole("button", { name: "Remove photo.png" })).toBeTruthy();
  vi.unstubAllGlobals();
});

test("Enter sends an image-only message", async () => {
  stubMatchMediaMobile(false);
  const onSend = vi.fn();
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  const ta = screen.getByRole("textbox", { name: "Message" });
  pasteWithImages(ta, [new File(["img"], "image.png", { type: "image/png" })]);
  await waitFor(() =>
    screen.getByRole("button", { name: "Remove pasted-1.png" }),
  );
  fireEvent.keyDown(ta, { key: "Enter" });
  expect(onSend).toHaveBeenCalledTimes(1);
  const [sentText, sentFiles] = onSend.mock.calls[0] as [string, File[]];
  expect(sentText).toBe("");
  expect(sentFiles).toHaveLength(1);
  vi.unstubAllGlobals();
});

test("slash arrows reveal skills and commands inside the menu without moving focus", async () => {
  stubShell(true);
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve({
        ok: true,
        json: async () => ({
          items: String(url).includes("/coddy/commands")
            ? [{ name: "compact" }, { name: "plugin" }]
            : [{ name: "first" }, { name: "second" }],
          has_more: false,
          page: 1,
        }),
      }),
    ),
  );
  try {
    render(<RangeHarness initial="" onChange={() => {}} />);
    const ta = screen.getByRole("textbox", { name: "Message" });
    ta.focus();
    typeDraft(ta, "/");
    const first = await screen.findByTestId("slash-command-row-first");
    const second = await screen.findByTestId("slash-command-row-second");
    const compact = await screen.findByTestId("command-row-compact");
    const plugin = await screen.findByTestId("command-row-plugin");
    const scroll = first.closest(".slash-menu-scroll") as HTMLElement;
    vi.spyOn(scroll, "getBoundingClientRect").mockReturnValue({
      top: 0,
      bottom: 40,
    } as DOMRect);
    [first, second, compact, plugin].forEach((row, idx) => {
      vi.spyOn(row, "getBoundingClientRect").mockImplementation(
        () =>
          ({
            top: idx * 20 - scroll.scrollTop,
            bottom: (idx + 1) * 20 - scroll.scrollTop,
          }) as DOMRect,
      );
    });
    const pointer = { clientX: 35, clientY: 10 };
    fireEvent.mouseMove(first, pointer);
    document.documentElement.scrollTop = 90;
    expect(fireEvent.keyDown(ta, { key: "ArrowUp" })).toBe(false);
    expect(plugin).toHaveAttribute("aria-selected", "true");
    expect(scroll.scrollTop).toBe(40);
    fireEvent.mouseEnter(first);
    fireEvent.mouseMove(compact, pointer);
    expect(plugin).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(ta, { key: "ArrowDown" });
    expect(first).toHaveAttribute("aria-selected", "true");
    expect(scroll.scrollTop).toBe(0);
    fireEvent.keyDown(ta, { key: "ArrowDown" });
    fireEvent.keyDown(ta, { key: "ArrowDown" });
    expect(compact).toHaveAttribute("aria-selected", "true");
    expect(scroll.scrollTop).toBe(20);
    fireEvent.mouseMove(second, { ...pointer, clientY: 15 });
    expect(second).toHaveAttribute("aria-selected", "true");
    expect(ta).toHaveFocus();
    expect(document.documentElement.scrollTop).toBe(90);
  } finally {
    document.documentElement.scrollTop = 0;
    vi.unstubAllGlobals();
  }
});

test("arrow keys move the slash highlight and Enter picks the highlighted row", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn((url: string) => {
    if (String(url).includes("/coddy/commands")) {
      return Promise.resolve({
        ok: true,
        json: async () => ({
          object: "coddy.commands",
          items: [
            { name: "compact", description: "c" },
            { name: "plugin", description: "p" },
          ],
        }),
      });
    }
    return Promise.resolve({
      ok: true,
      json: async () => ({
        items: [{ name: "review", description: "r" }],
        has_more: false,
        page: 1,
      }),
    });
  });
  vi.stubGlobal("fetch", fetchMock);

  const onChange = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={() => {}}
      />
    );
  }

  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "/", selectionStart: 1, selectionEnd: 1 },
  });

  await waitFor(() => {
    expect(screen.getByTestId("command-row-compact")).toBeTruthy();
  });
  // The first row (a skill) is highlighted by default.
  expect(
    screen
      .getByTestId("slash-command-row-review")
      .getAttribute("aria-selected"),
  ).toBe("true");

  // ArrowDown moves the highlight to the next row (the first command).
  fireEvent.keyDown(ta, { key: "ArrowDown" });
  expect(
    screen.getByTestId("command-row-compact").getAttribute("aria-selected"),
  ).toBe("true");

  // Enter picks the highlighted row and appends it to the input.
  fireEvent.keyDown(ta, { key: "Enter" });
  await waitFor(() => expect(onChange).toHaveBeenCalledWith("/compact "));
});

// --- @path:N-M line-range picker ---

function stubShell(mobile: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: mobile,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
}

/** Serves the line-range panel's file read; anything else 404s. */
function stubWorkspaceFileFetch(lines: string[]) {
  const fetchMock = vi.fn((input: string) =>
    Promise.resolve(
      String(input).startsWith("/coddy/workspace/file?")
        ? {
            ok: true,
            json: async () => ({
              lines,
              total_lines: lines.length,
              truncated: false,
            }),
          }
        : { ok: false, status: 404, json: async () => ({}) },
    ),
  );
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function RangeHarness(props: {
  initial: string;
  onChange: (v: string) => void;
}) {
  const [value, setValue] = useState(props.initial);
  return (
    <Composer
      value={value}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={(v) => {
        setValue(v);
        props.onChange(v);
      }}
      onSend={() => {}}
    />
  );
}

test("a colon after a file mention opens the line-range picker", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["alpha", "beta", "gamma"]);
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });

  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });
  expect(screen.getByTestId("at-range-lines")).toHaveTextContent("alpha");
  // The file picker is gone: the colon handed the draft over.
  expect(screen.queryByTestId("workspace-files-menu")).toBeNull();
  vi.unstubAllGlobals();
});

test("typed digits highlight the selected lines", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["one", "two", "three", "four"]);
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });
  fireEvent.change(ta, {
    target: { value: "@f.txt:2-3", selectionStart: 10, selectionEnd: 10 },
  });

  await waitFor(() => {
    expect(screen.getByTestId("at-range-current")).toHaveTextContent("2-3");
  });
  const rows = screen
    .getByTestId("at-range-lines")
    .querySelectorAll(".at-range-line--sel");
  expect(Array.from(rows).map((r) => r.getAttribute("data-line"))).toEqual([
    "2",
    "3",
  ]);
  vi.unstubAllGlobals();
});

// A half-typed range still shows where it starts.
test("a start without an end highlights one line", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["one", "two", "three"]);
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:2", selectionStart: 8, selectionEnd: 8 },
  });

  await waitFor(() => {
    expect(screen.getByTestId("at-range-current")).toHaveTextContent("2-2");
  });
  vi.unstubAllGlobals();
});

test("mobile shells render display-only rows with no mouse selection", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["one", "two"]);
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });

  expect(screen.queryByTestId("at-range-line-1")).toBeNull();
  expect(
    screen.getByTestId("at-range-lines").querySelectorAll("button"),
  ).toHaveLength(0);
  vi.unstubAllGlobals();
});

test("the picker closes once the mention token ends", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["one", "two"]);
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:1-2", selectionStart: 10, selectionEnd: 10 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });

  fireEvent.change(ta, {
    target: { value: "@f.txt:1-2 ", selectionStart: 11, selectionEnd: 11 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeNull();
  });
  vi.unstubAllGlobals();
});

test("prose that never resolves to a file leaves the picker closed", async () => {
  stubShell(true);
  // Every read 404s, so nothing should open.
  stubWorkspaceFileFetch([]);
  vi.stubGlobal(
    "fetch",
    vi.fn(() =>
      Promise.resolve({ ok: false, status: 404, json: async () => ({}) }),
    ),
  );
  render(<RangeHarness initial="" onChange={() => {}} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@nope.txt:1-2", selectionStart: 13, selectionEnd: 13 },
  });

  await waitFor(() => {
    expect(
      (globalThis.fetch as ReturnType<typeof vi.fn>).mock.calls.length,
    ).toBeGreaterThan(0);
  });
  expect(screen.queryByTestId("at-range-picker")).toBeNull();
  vi.unstubAllGlobals();
});

/**
 * Desktop picker floats next to the field, so it needs a measurable wrapper and a
 * ResizeObserver; jsdom supplies neither. Returns a restore function.
 */
function stubDesktopLayout(): () => void {
  const realRect = Element.prototype.getBoundingClientRect;
  Element.prototype.getBoundingClientRect = function () {
    return {
      x: 0,
      y: 100,
      top: 100,
      left: 0,
      right: 400,
      bottom: 160,
      width: 400,
      height: 60,
      toJSON: () => ({}),
    } as DOMRect;
  };
  const realRO = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  return () => {
    Element.prototype.getBoundingClientRect = realRect;
    globalThis.ResizeObserver = realRO;
  };
}

test("clicking and dragging lines writes the range into the composer", async () => {
  stubShell(false);
  const restoreLayout = stubDesktopLayout();
  stubWorkspaceFileFetch(["one", "two", "three", "four", "five"]);
  const onChange = vi.fn();
  render(<RangeHarness initial="" onChange={onChange} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });

  // Pressing a row starts the selection at that line.
  fireEvent.mouseDown(screen.getByTestId("at-range-line-3"));
  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("@f.txt:3-3");
  });

  // Dragging over a later row extends it; the anchor stays put.
  fireEvent.mouseEnter(screen.getByTestId("at-range-line-5"));
  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("@f.txt:3-5");
  });

  // Once the button is released, hovering no longer changes the range.
  fireEvent.mouseUp(window);
  onChange.mockClear();
  fireEvent.mouseEnter(screen.getByTestId("at-range-line-1"));
  expect(onChange).not.toHaveBeenCalled();

  restoreLayout();
  vi.unstubAllGlobals();
});

// Dragging upwards still yields a forward range.
test("a backwards drag normalizes the range", async () => {
  stubShell(false);
  const restoreLayout = stubDesktopLayout();
  stubWorkspaceFileFetch(["one", "two", "three", "four"]);
  const onChange = vi.fn();
  render(<RangeHarness initial="" onChange={onChange} />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });

  fireEvent.mouseDown(screen.getByTestId("at-range-line-4"));
  fireEvent.mouseEnter(screen.getByTestId("at-range-line-2"));
  await waitFor(() => {
    expect(onChange).toHaveBeenCalledWith("@f.txt:2-4");
  });

  restoreLayout();
  vi.unstubAllGlobals();
});

// The loaded preview is keyed by path only, so a session switch must discard it.
test("switching sessions closes the range picker and refetches on the next digit", async () => {
  stubShell(true);
  const fetchMock = stubWorkspaceFileFetch(["one", "two"]);
  function SessionHarness(props: { sessionId: string }) {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={setValue}
        onSend={() => {}}
        sessionId={props.sessionId}
      />
    );
  }
  const { rerender } = render(<SessionHarness sessionId="sess_a" />);

  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:", selectionStart: 7, selectionEnd: 7 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });
  const before = fetchMock.mock.calls.length;

  rerender(<SessionHarness sessionId="sess_b" />);
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeNull();
  });

  fireEvent.change(ta, {
    target: { value: "@f.txt:1", selectionStart: 8, selectionEnd: 8 },
  });
  await waitFor(() => {
    expect(fetchMock.mock.calls.length).toBeGreaterThan(before);
  });
  const lastCall = fetchMock.mock.calls[fetchMock.mock.calls.length - 1];
  expect(String(lastCall?.[0]).startsWith("/coddy/workspace/file?")).toBe(true);
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });
  vi.unstubAllGlobals();
});

// --- "@" mention picker (GET /coddy/mentions) ---

type MentionStubRow = {
  kind: string;
  insert: string;
  label: string;
  detail?: string;
  continue?: boolean;
};

/** Answers GET /coddy/mentions from a map keyed by the query; records every URL. */
function stubMentionsFetch(
  answers: Record<string, { items: MentionStubRow[]; total?: number }>,
) {
  const urls: string[] = [];
  const fetchMock = vi.fn((input: string) => {
    urls.push(String(input));
    const u = new URL(String(input), "http://x");
    if (u.pathname === "/coddy/mentions") {
      const a = answers[u.searchParams.get("q") ?? ""] ?? { items: [] };
      return Promise.resolve({
        ok: true,
        json: async () => ({
          items: a.items,
          total: a.total ?? a.items.length,
        }),
      });
    }
    return Promise.resolve({ ok: false, status: 404, json: async () => ({}) });
  });
  vi.stubGlobal("fetch", fetchMock);
  return urls;
}

function MentionHarness(props: {
  onChange: (v: string) => void;
  generating?: boolean;
}) {
  const [value, setValue] = useState("");
  return (
    <Composer
      value={value}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      generating={props.generating ?? false}
      onModeChange={() => {}}
      onChange={(v) => {
        setValue(v);
        props.onChange(v);
      }}
      onSend={() => {}}
    />
  );
}

function typeDraft(ta: HTMLElement, value: string) {
  fireEvent.change(ta, {
    target: { value, selectionStart: value.length, selectionEnd: value.length },
  });
}

test("the @ picker asks the server's search and names each candidate's kind", async () => {
  stubShell(true);
  const urls = stubMentionsFetch({
    app: {
      items: [
        {
          kind: "file",
          insert: "@external/cli/app.go",
          label: "external/cli/app.go",
          detail: "external/cli/",
        },
        {
          kind: "session",
          insert: "@session:sess_1",
          label: "App refactor",
          detail: "sess_1",
        },
      ],
      total: 7,
    },
  });
  render(<MentionHarness onChange={() => {}} />);
  typeDraft(screen.getByRole("textbox", { name: "Message" }), "@app");

  await waitFor(() => {
    expect(
      screen.getByTestId("mention-row-file-external_cli_app_go"),
    ).toBeTruthy();
  });
  const first = urls.find((u) => u.startsWith("/coddy/mentions?"));
  expect(first).toContain("q=app");
  // The picker just opened: the server rebuilds its workspace index.
  expect(first).toContain("refresh=1");
  expect(
    screen.getByTestId("mention-row-session-App_refactor"),
  ).toHaveTextContent("session");
  expect(screen.getByTestId("mention-more")).toHaveTextContent(
    "2 of 7, type to narrow",
  );
  vi.unstubAllGlobals();
});

test("asks the @ picker in the language of the interface", async () => {
  stubShell(true);
  const urls = stubMentionsFetch({
    app: {
      items: [{ kind: "file", insert: "@app.go", label: "app.go" }],
    },
  });
  setLocale("ru");
  try {
    render(<MentionHarness onChange={() => {}} />);
    // The only textbox; under ru its accessible name is not "Message".
    typeDraft(screen.getByRole("textbox"), "@app");
    await waitFor(() => {
      expect(screen.getByTestId("mention-row-file-app_go")).toBeTruthy();
    });
    const first = urls.find((u) => u.startsWith("/coddy/mentions?"));
    expect(first).toContain("lang=ru");
  } finally {
    setLocale("en");
    vi.unstubAllGlobals();
  }
});

test("arrow keys pick the row that enter inserts, with a space after it", async () => {
  stubShell(true);
  stubMentionsFetch({
    rea: {
      items: [
        { kind: "file", insert: "@README.md", label: "README.md" },
        {
          kind: "file",
          insert: "@internal/agent/react.go",
          label: "internal/agent/react.go",
        },
      ],
    },
  });
  const onChange = vi.fn();
  render(<MentionHarness onChange={onChange} generating={true} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "see @rea");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-README_md")).toBeTruthy();
  });
  fireEvent.keyDown(ta, { key: "ArrowDown" });
  await waitFor(() => {
    expect(
      screen.getByTestId("mention-row-file-internal_agent_react_go"),
    ).toHaveAttribute("aria-selected", "true");
  });
  // The composer takes input while a turn runs, and so does the picker.
  fireEvent.keyDown(ta, { key: "Enter" });
  expect(onChange).toHaveBeenLastCalledWith("see @internal/agent/react.go ");
  vi.unstubAllGlobals();
});

test("the server's answer keeps the row the arrows moved to among the recent picks", async () => {
  stubShell(true);
  localStorage.clear();
  recordWorkspaceAtRecent(WORKSPACE_AT_RECENTS_NO_SESSION_KEY, {
    path_rel: "b.go",
    kind: "file",
  });
  recordWorkspaceAtRecent(WORKSPACE_AT_RECENTS_NO_SESSION_KEY, {
    path_rel: "a.go",
    kind: "file",
  });
  let answer: (v: unknown) => void = () => {};
  const pending = new Promise((resolve) => {
    answer = resolve;
  });
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string) =>
      String(input).startsWith("/coddy/mentions?")
        ? pending.then(() => ({
            ok: true,
            json: async () => ({
              items: [
                {
                  kind: "scheme",
                  insert: "@session:",
                  label: "session:",
                  continue: true,
                },
              ],
              total: 1,
            }),
          }))
        : Promise.resolve({ ok: false, status: 404, json: async () => ({}) }),
    ),
  );
  render(<MentionHarness onChange={() => {}} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "@");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-b_go")).toBeTruthy();
  });
  fireEvent.keyDown(ta, { key: "ArrowDown" });
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-b_go")).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
  answer(null);
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-scheme-session_")).toBeTruthy();
  });
  expect(screen.getByTestId("mention-row-file-b_go")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  localStorage.clear();
  vi.unstubAllGlobals();
});

test("the composer chips only the mentions the server says a send would attach", async () => {
  stubShell(true);
  const checks: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      if (String(input) === "/coddy/mentions/check") {
        checks.push(String(init?.body ?? ""));
        return Promise.resolve({
          ok: true,
          json: async () => ({
            object: "coddy.mention_check",
            mentions: [
              { token: "@google/genai" },
              { token: "@README.md", typed: "@README.md", kind: "file" },
            ],
          }),
        });
      }
      return Promise.resolve({
        ok: true,
        json: async () => ({ items: [], total: 0 }),
      });
    }),
  );
  render(<MentionHarness onChange={() => {}} />);
  typeDraft(
    screen.getByRole("textbox", { name: "Message" }),
    "npm install @google/genai and read @README.md please",
  );
  // A package name is not a file: only the mention that resolves is a chip.
  await waitFor(() => {
    expect(
      screen.getAllByTestId("composer-at-chip").map((el) => el.textContent),
    ).toEqual(["@README.md"]);
  });
  expect(JSON.parse(checks[checks.length - 1] ?? "{}")).toEqual({
    text: "npm install @google/genai and read @README.md please",
  });
  vi.unstubAllGlobals();
});

test("a folder row keeps the picker open on what it holds", async () => {
  stubShell(true);
  const urls = stubMentionsFetch({
    src: {
      items: [
        { kind: "directory", insert: "@src/", label: "src/", continue: true },
      ],
    },
    "src/": {
      items: [{ kind: "file", insert: "@src/app.go", label: "src/app.go" }],
    },
  });
  const onChange = vi.fn();
  render(<MentionHarness onChange={onChange} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "@src");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-directory-src_")).toBeTruthy();
  });
  fireEvent.keyDown(ta, { key: "Tab" });
  expect(onChange).toHaveBeenLastCalledWith("@src/");
  await waitFor(() => {
    expect(urls.some((u) => u.includes("q=src%2F"))).toBe(true);
  });
  vi.unstubAllGlobals();
});

test("the permission chip names the session's mode and switches it (#292)", () => {
  const picked: string[] = [];
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan", "ask"]}
      permissionMode="bypass"
      configuredPermissionMode="ask"
      onPermissionModeChange={(m) => picked.push(m)}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const chip = screen.getByTestId("composer-permission");
  expect(chip.textContent).toBe("Bypass");
  expect(chip.className).toContain("perm-bypass");
  expect(chip.getAttribute("title")).toContain("Ask first");
  fireEvent.click(chip);
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Ask first" }));
  expect(picked).toEqual(["ask"]);
});

test("the selector chips run attach, mode, model, reasoning, permission", () => {
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan", "ask"]}
      llmModelMultimodal
      llmModels={["openai/gpt-5"]}
      llmModel="openai/gpt-5"
      onLlmModelChange={() => {}}
      llmReasoningLevels={["low", "medium", "high"]}
      llmReasoning="medium"
      onLlmReasoningChange={() => {}}
      permissionMode="ask"
      configuredPermissionMode="ask"
      onPermissionModeChange={() => {}}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const tabs = document.querySelector(".composer-tabs")!;
  const order = Array.from(tabs.querySelectorAll("button.composer-tab")).map(
    (b) => b.getAttribute("aria-label"),
  );
  expect(order).toEqual([
    "Attach file",
    "Agent, Mode",
    "gpt-5, Model",
    "Medium, Reasoning level",
    "Ask first, Permissions",
  ]);
});

// The toolset chip stands right after the permission chip, names the
// session's toolset ("All tools" for none) and switches it; without a preset
// in the configuration there is no chip at all.
test("the toolset chip follows the permission chip and switches the toolset", () => {
  const picked: string[] = [];
  const { rerender } = render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan", "ask"]}
      permissionMode="ask"
      configuredPermissionMode="ask"
      onPermissionModeChange={() => {}}
      toolsetControl={{
        value: "coding",
        choices: ["coding", "no-net", "default"],
        onChange: (name) => picked.push(name),
      }}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const order = Array.from(
    document.querySelectorAll(".composer-tabs button.composer-tab"),
  ).map((b) => b.getAttribute("aria-label"));
  expect(order.slice(-2)).toEqual([
    "Ask first, Permissions",
    "coding, Toolset",
  ]);
  const chip = screen.getByTestId("composer-toolset");
  expect(chip.textContent).toBe("coding");
  fireEvent.click(chip);
  expect(
    screen.getAllByRole("menuitemradio").map((item) => item.textContent),
  ).toEqual(["coding", "no-net", "All tools"]);
  fireEvent.click(screen.getByRole("menuitemradio", { name: "All tools" }));
  expect(picked).toEqual(["default"]);

  rerender(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan", "ask"]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  expect(screen.queryByTestId("composer-toolset")).toBeNull();
});

// The composer reads the commands once, but whether /toolset is one of them
// follows the presets: the first preset a reload brings reads them again.
test("the commands are read again when the first toolset appears", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({ object: "coddy.commands", items: [] }),
  }));
  vi.stubGlobal("fetch", fetchMock);
  const base = {
    value: "",
    isEmpty: false,
    mode: "agent",
    modes: ["agent"],
    onModeChange: () => {},
    onChange: () => {},
    onSend: () => {},
  };
  const commandReads = () =>
    fetchMock.mock.calls.filter((c) =>
      String((c as unknown[])[0]).startsWith("/coddy/commands"),
    ).length;
  const { rerender } = render(<Composer {...base} />);
  await waitFor(() => expect(commandReads()).toBe(1));
  rerender(
    <Composer
      {...base}
      toolsetControl={{
        value: "default",
        choices: ["coding", "default"],
        onChange: () => {},
      }}
    />,
  );
  await waitFor(() => expect(commandReads()).toBe(2));
  vi.unstubAllGlobals();
});

test("the permission chip is not shown without a handler", () => {
  renderComposer({ isEmpty: false });
  expect(screen.queryByTestId("composer-permission")).toBeNull();
});

test("the settings armed for the next turns are shown next to the selectors", () => {
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      settingsOverrides={[
        {
          setting: "model",
          value: "nd/gpt-oss-120b",
          turnsLeft: 2,
          active: true,
        },
        { setting: "reasoning", value: "off", turnsLeft: 1 },
      ]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const chip = screen.getByTestId("composer-overrides");
  expect(chip.textContent).toBe("nd/gpt-oss-120b this turn and 2 more +1");
  expect(chip.getAttribute("title")).toContain("off, 1 turn left");
});

test("the turn override marks Persistent only for reasoning", () => {
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      settingsOverrides={[
        { setting: "reasoning", value: "persistent", turnsLeft: 1 },
        { setting: "toolset", value: "persistent", turnsLeft: 0, active: true },
      ]}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const chip = screen.getByTestId("composer-overrides");
  expect(chip.textContent).toContain("∞ Persistent, 1 turn left");
  expect(chip.getAttribute("title")).toContain("persistent this turn");
});

test("picking /plan in the / menu switches the mode instead of typing it", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  const fetchMock = vi.fn((url: string) => {
    if (String(url).includes("/coddy/commands")) {
      return Promise.resolve({
        ok: true,
        json: async () => ({
          object: "coddy.commands",
          items: [
            {
              name: "plan",
              description: "Plan mode",
              kind: "setting",
              hint: "[--once|--count=N]",
            },
          ],
        }),
      });
    }
    return Promise.resolve({
      ok: true,
      json: async () => ({ items: [], has_more: false, page: 1 }),
    });
  });
  vi.stubGlobal("fetch", fetchMock);
  const modes: string[] = [];
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan", "ask"]}
        onModeChange={(m) => modes.push(m)}
        onChange={setValue}
        onSend={() => {}}
      />
    );
  }
  render(<Harness />);
  const ta = screen.getByRole("textbox", {
    name: "Message",
  }) as HTMLTextAreaElement;
  fireEvent.change(ta, {
    target: { value: "/pl", selectionStart: 3, selectionEnd: 3 },
  });
  const row = await screen.findByTestId("command-row-plan");
  expect(row.textContent).toContain("[--once|--count=N]");
  fireEvent.mouseDown(row);
  expect(modes).toEqual(["plan"]);
  expect(ta.value).toBe("");
  vi.unstubAllGlobals();
});

// An input method confirming a candidate reports its keys too: isComposing,
// or in Safari a keyCode 229 keydown right after compositionend. They belong
// to it, so a picker takes no row, keeps its highlight and stays open, the way
// Enter then never sends.
function safariCommitKey(ta: HTMLElement, key: string) {
  fireEvent.compositionStart(ta);
  fireEvent.compositionEnd(ta);
  fireEvent.keyDown(ta, { key, keyCode: 229 });
}
test("keys an input method is composing with leave the slash picker alone", async () => {
  stubShell(true);
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        items: [
          { name: "rpa-gen-rules", description: "Generate project rules" },
          { name: "rpa-gen-docs", description: "Generate docs" },
        ],
        has_more: false,
        page: 1,
      }),
    }),
  );
  const onChange = vi.fn();
  const onSend = vi.fn();
  function Harness() {
    const [value, setValue] = useState("");
    return (
      <Composer
        value={value}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={(v) => {
          setValue(v);
          onChange(v);
        }}
        onSend={onSend}
      />
    );
  }
  render(<Harness />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "/gen");
  await waitFor(() => {
    expect(
      screen.getByTestId("slash-command-row-rpa-gen-rules"),
    ).toHaveAttribute("aria-selected", "true");
  });
  onChange.mockClear();
  fireEvent.keyDown(ta, { key: "ArrowDown", isComposing: true });
  fireEvent.keyDown(ta, { key: "Enter", isComposing: true });
  safariCommitKey(ta, "Enter");
  fireEvent.keyDown(ta, { key: "Tab", isComposing: true });
  fireEvent.keyDown(ta, { key: "Escape", isComposing: true });

  expect(onChange).not.toHaveBeenCalled();
  expect(onSend).not.toHaveBeenCalled();
  expect(screen.getByTestId("slash-command-row-rpa-gen-rules")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  vi.unstubAllGlobals();
});

test("keys an input method is composing with leave the @ picker alone", async () => {
  stubShell(true);
  stubMentionsFetch({
    rea: {
      items: [
        { kind: "file", insert: "@README.md", label: "README.md" },
        { kind: "file", insert: "@docs/README.md", label: "docs/README.md" },
      ],
    },
  });
  const onChange = vi.fn();
  render(<MentionHarness onChange={onChange} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "@rea");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-README_md")).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });
  onChange.mockClear();
  safariCommitKey(ta, "ArrowDown");
  fireEvent.keyDown(ta, { key: "Enter", isComposing: true });
  safariCommitKey(ta, "Tab");
  fireEvent.keyDown(ta, { key: "Escape", isComposing: true });

  expect(onChange).not.toHaveBeenCalled();
  expect(screen.getByTestId("mention-row-file-README_md")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.getByTestId("workspace-files-menu")).toBeTruthy();
  vi.unstubAllGlobals();
});

// Android keyboards report keyCode 229 for most keydowns with no composition
// behind them: without compositionend first, the key is the composer's.
test("a keyCode 229 with no composition behind it still takes the @ row", async () => {
  stubShell(true);
  stubMentionsFetch({
    rea: {
      items: [{ kind: "file", insert: "@README.md", label: "README.md" }],
    },
  });
  const onChange = vi.fn();
  render(<MentionHarness onChange={onChange} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "@rea");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-README_md")).toBeTruthy();
  });
  fireEvent.keyDown(ta, { key: "Enter", keyCode: 229 });
  expect(onChange).toHaveBeenLastCalledWith("@README.md ");
  vi.unstubAllGlobals();
});

test("an Escape the input method is composing with leaves the line-range picker open", async () => {
  stubShell(true);
  stubWorkspaceFileFetch(["one", "two"]);
  render(<RangeHarness initial="" onChange={() => {}} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  fireEvent.change(ta, {
    target: { value: "@f.txt:1-2", selectionStart: 10, selectionEnd: 10 },
  });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  });
  fireEvent.keyDown(ta, { key: "Escape", isComposing: true });
  safariCommitKey(ta, "Escape");
  expect(screen.queryByTestId("at-range-picker")).toBeTruthy();
  fireEvent.keyDown(ta, { key: "Escape" });
  await waitFor(() => {
    expect(screen.queryByTestId("at-range-picker")).toBeNull();
  });
  vi.unstubAllGlobals();
});

// A composition that ended with no keydown after it (a candidate tapped or
// clicked, a blur) leaves nothing behind: the next keyCode 229, which Android
// keyboards send for ordinary keys, is the composer's again.
test("a keyCode 229 long after a composition ended still takes the @ row", async () => {
  stubShell(true);
  stubMentionsFetch({
    rea: {
      items: [{ kind: "file", insert: "@README.md", label: "README.md" }],
    },
  });
  const onChange = vi.fn();
  render(<MentionHarness onChange={onChange} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  typeDraft(ta, "@rea");
  await waitFor(() => {
    expect(screen.getByTestId("mention-row-file-README_md")).toBeTruthy();
  });
  const now = vi.spyOn(performance, "now");
  onChange.mockClear();
  // 99 ms after the end the 229 is still the key that ended it...
  now.mockReturnValue(1000);
  fireEvent.compositionStart(ta);
  fireEvent.compositionEnd(ta);
  now.mockReturnValue(1099);
  fireEvent.keyDown(ta, { key: "Enter", keyCode: 229 });
  expect(onChange).not.toHaveBeenCalled();
  // ...100 ms after, it is an ordinary key again.
  now.mockReturnValue(2000);
  fireEvent.compositionStart(ta);
  fireEvent.compositionEnd(ta);
  now.mockReturnValue(2100);
  fireEvent.keyDown(ta, { key: "Enter", keyCode: 229 });
  expect(onChange).toHaveBeenLastCalledWith("@README.md ");
  now.mockRestore();
  vi.unstubAllGlobals();
});

// The picker's FileList is live: clearing the input empties it. React runs a
// state update later whenever the app has other updates queued - as it does
// all through a running turn - so the files must be copied before the input is
// cleared, or an image picked during a turn silently goes missing.
test("files picked from the dialog survive the input being cleared before the update runs", () => {
  stubMatchMediaMobile(false);
  let updater: unknown = null;
  render(
    <Composer
      value=""
      isEmpty={true}
      mode="agent"
      modes={["agent"]}
      llmModelMultimodal={true}
      attachedFiles={[]}
      onAttachedFilesChange={(u) => {
        updater = u;
      }}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={() => {}}
    />,
  );
  const input = screen.getByTestId("composer-file-input") as HTMLInputElement;
  const file = new File(["image"], "shot.png", { type: "image/png" });
  const live: File[] = [file];
  Object.defineProperty(input, "files", {
    configurable: true,
    get: () => live,
  });
  Object.defineProperty(input, "value", {
    configurable: true,
    get: () => (live.length ? "C:\\fakepath\\shot.png" : ""),
    set: (v: string) => {
      if (v === "") live.length = 0;
    },
  });
  fireEvent.change(input);
  // The update runs only now, after the handler cleared the input.
  const next =
    typeof updater === "function"
      ? (updater as (p: File[]) => File[])([])
      : updater;
  expect(next).toEqual([file]);
  vi.unstubAllGlobals();
});

// A draft emptied from outside - a send, a queued prompt - fires no change
// event on the textarea, so the menu opened on that draft has to close by
// itself instead of hanging over the empty composer.
function stubCommandCatalog() {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: true,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve({
        ok: true,
        json: async () =>
          String(url).includes("/coddy/commands")
            ? {
                object: "coddy.commands",
                items: [{ name: "compact", description: "Summarize history" }],
              }
            : { items: [], has_more: false, page: 1 },
      }),
    ),
  );
}

function SentDraftHarness(props: {
  generating?: boolean;
  onSend: (text: string) => void;
  onQueue?: (text: string) => void;
}) {
  const [value, setValue] = useState("");
  return (
    <Composer
      value={value}
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={setValue}
      generating={props.generating ?? false}
      onStop={() => {}}
      queueMode="after_turn"
      {...(props.onQueue
        ? {
            onQueue: (text: string) => {
              props.onQueue?.(text);
              setValue("");
            },
          }
        : {})}
      onSend={(text: string) => {
        props.onSend(text);
        setValue("");
      }}
    />
  );
}

async function openCommandMenu(ta: HTMLElement, draft: string) {
  fireEvent.change(ta, {
    target: {
      value: draft,
      selectionStart: draft.length,
      selectionEnd: draft.length,
    },
  });
  await waitFor(() => {
    expect(screen.getByTestId("command-row-compact")).toBeTruthy();
  });
}

test("Send clicked while the slash menu is open closes the menu", async () => {
  stubCommandCatalog();
  const onSend = vi.fn();
  render(<SentDraftHarness onSend={onSend} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  await openCommandMenu(ta, "/compact");

  fireEvent.click(screen.getByRole("button", { name: "Send" }));

  expect(onSend).toHaveBeenCalledWith("/compact");
  expect((ta as HTMLTextAreaElement).value).toBe("");
  await waitFor(() => {
    expect(screen.queryByTestId("command-row-compact")).toBeNull();
  });
  vi.unstubAllGlobals();
});

test("a draft queued while the slash menu is open closes the menu", async () => {
  stubCommandCatalog();
  const onQueue = vi.fn();
  render(<SentDraftHarness generating onSend={() => {}} onQueue={onQueue} />);
  const ta = screen.getByRole("textbox", { name: "Message" });
  await openCommandMenu(ta, "/compact");

  fireEvent.click(screen.getByRole("button", { name: /queue/i }));

  expect(onQueue).toHaveBeenCalledWith("/compact");
  await waitFor(() => {
    expect(screen.queryByTestId("command-row-compact")).toBeNull();
  });
  vi.unstubAllGlobals();
});

describe("cwd-scoped requests follow the chat workspace", () => {
  function slashHarness(props: { sessionId?: string; workspacePath?: string }) {
    function Harness() {
      const [value, setValue] = useState("");
      return (
        <Composer
          value={value}
          isEmpty={false}
          mode="agent"
          modes={["agent", "plan"]}
          onModeChange={() => {}}
          onChange={setValue}
          onSend={() => {}}
          {...props}
        />
      );
    }
    return Harness;
  }

  function stubFetch() {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ items: [], has_more: false, page: 1 }),
    });
    vi.stubGlobal("fetch", fetchMock);
    return fetchMock;
  }

  const slashCall = (fetchMock: ReturnType<typeof vi.fn>) =>
    fetchMock.mock.calls.find((c: unknown[]) =>
      String(c[0]).includes("/coddy/slash-commands"),
    );

  test("a new slash query drops previous rows and ignores late pages", async () => {
    stubShell(true);
    let releasePage!: () => void;
    let releaseNext!: () => void;
    vi.stubGlobal("fetch", async (input: string) => {
      const url = new URL(input, "http://test");
      const page = Number(url.searchParams.get("page"));
      const next = url.searchParams.get("q") === "db";
      if (page === 2)
        await new Promise<void>((done) => {
          releasePage = done;
        });
      if (next)
        await new Promise<void>((done) => {
          releaseNext = done;
        });
      const name = next ? "db-check" : page === 2 ? "rpa-init" : "app-init";
      return {
        ok: true,
        json: async () => ({
          items: page ? [{ name }] : [],
          has_more: page === 1 && !next,
          page,
        }),
      };
    });
    try {
      const Harness = slashHarness({});
      render(<Harness />);
      const ta = screen.getByRole("textbox", { name: "Message" });
      typeDraft(ta, "/ini");
      fireEvent.click(await screen.findByTestId("slash-command-more"));
      typeDraft(ta, "/db");
      expect
        .soft(screen.queryByTestId("slash-command-row-app-init"))
        .toBeNull();
      await waitFor(() => expect(releaseNext).toBeDefined());
      releaseNext();
      await screen.findByTestId("slash-command-row-db-check");
      await act(async () => releasePage());
      expect(screen.queryByTestId("slash-command-row-rpa-init")).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test("slash search retries an unavailable command catalog on reopening", async () => {
    stubShell(true);
    let attempts = 0;
    vi.stubGlobal("fetch", async (input: string) => {
      const commands = input === "/coddy/commands";
      if (commands && ++attempts === 1) return { ok: false, status: 503 };
      return {
        ok: true,
        json: async () => ({
          items: commands ? [{ name: "plugin", description: "Plugins" }] : [],
        }),
      };
    });
    try {
      const Harness = slashHarness({});
      render(<Harness />);
      const ta = screen.getByRole("textbox", { name: "Message" });
      typeDraft(ta, "/lu");
      await waitFor(() =>
        expect(screen.queryByTestId("slash-command-menu")).toBeNull(),
      );
      typeDraft(ta, "/lug");
      await screen.findByTestId("command-row-plugin");
      expect(attempts).toBe(2);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test("a late command catalog can match when no skills do", async () => {
    stubShell(true);
    let release!: () => void;
    vi.stubGlobal("fetch", async (input: string) => {
      const commands = input === "/coddy/commands";
      if (commands)
        await new Promise<void>((done) => {
          release = done;
        });
      return {
        ok: true,
        json: async () => ({
          items: commands ? [{ name: "plugin", description: "Plugins" }] : [],
        }),
      };
    });
    try {
      const Harness = slashHarness({});
      render(<Harness />);
      await act(async () =>
        typeDraft(screen.getByRole("textbox", { name: "Message" }), "/lug"),
      );
      await act(async () => release());
      expect(screen.queryByTestId("command-row-plugin")).not.toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  test("a new chat lists the skills of the folder picked before the session exists", async () => {
    const fetchMock = stubFetch();
    const Harness = slashHarness({ workspacePath: "/projects/данные" });
    render(<Harness />);
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
      target: { value: "/rgs", selectionStart: 4, selectionEnd: 4 },
    });
    await waitFor(() => expect(slashCall(fetchMock)).toBeTruthy());
    const [url, init] = slashCall(fetchMock) as [string, RequestInit];
    expect(new URL(url, "http://x").searchParams.get("cwd")).toBe(
      "/projects/данные",
    );
    expect(new Headers(init?.headers).get("X-Coddy-Session-ID")).toBeNull();
    vi.unstubAllGlobals();
  });

  test("a session names its workspace by id, with its folder as the fallback", async () => {
    const fetchMock = stubFetch();
    const Harness = slashHarness({
      sessionId: "sess_1",
      workspacePath: "/projects/other",
    });
    render(<Harness />);
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
      target: { value: "/rgs", selectionStart: 4, selectionEnd: 4 },
    });
    await waitFor(() => expect(slashCall(fetchMock)).toBeTruthy());
    const [url, init] = slashCall(fetchMock) as [string, RequestInit];
    expect(new URL(url, "http://x").searchParams.get("cwd")).toBe(
      "/projects/other",
    );
    expect(new Headers(init?.headers).get("X-Coddy-Session-ID")).toBe("sess_1");
    vi.unstubAllGlobals();
  });

  test("a prefix that matched nothing in one folder is asked again in the next", async () => {
    const fetchMock = stubFetch();
    function Harness() {
      const [value, setValue] = useState("");
      const [path, setPath] = useState("/projects/other");
      return (
        <>
          <button type="button" onClick={() => setPath("/projects/data")}>
            pick data
          </button>
          <Composer
            value={value}
            isEmpty={false}
            mode="agent"
            modes={["agent", "plan"]}
            onModeChange={() => {}}
            onChange={setValue}
            onSend={() => {}}
            workspacePath={path}
          />
        </>
      );
    }
    render(<Harness />);
    const ta = screen.getByRole("textbox", { name: "Message" });
    fireEvent.change(ta, {
      target: { value: "/rgs", selectionStart: 4, selectionEnd: 4 },
    });
    const slashCwds = () =>
      fetchMock.mock.calls
        .filter((c: unknown[]) =>
          String(c[0]).includes("/coddy/slash-commands"),
        )
        .map((c: unknown[]) =>
          new URL(String(c[0]), "http://x").searchParams.get("cwd"),
        );
    await waitFor(() => expect(slashCwds()).toEqual(["/projects/other"]));
    fireEvent.click(screen.getByRole("button", { name: "pick data" }));
    fireEvent.change(ta, {
      target: { value: "/dat-", selectionStart: 5, selectionEnd: 5 },
    });
    await waitFor(() =>
      expect(slashCwds()).toEqual(["/projects/other", "/projects/data"]),
    );
    vi.unstubAllGlobals();
  });

  test("a slash answer for the folder left behind is not shown", async () => {
    // The bottom-sheet picker renders under jsdom (no layout for the anchor).
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: true,
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
      onchange: null,
    }));
    let releaseOld: () => void = () => {};
    const fetchMock = vi.fn((input: string) => {
      const url = new URL(String(input), "http://x");
      if (url.pathname !== "/coddy/slash-commands") {
        return Promise.resolve({ ok: true, json: async () => ({ items: [] }) });
      }
      const body = {
        items:
          url.searchParams.get("cwd") === "/projects/data"
            ? [{ name: "dat-report", description: "data skill" }]
            : [],
        has_more: false,
        page: 1,
      };
      const answer = { ok: true, json: async () => body };
      // Both answers are held: the one for data is released while the menu
      // already waits for the folder picked after it.
      return new Promise((resolve) => {
        if (url.searchParams.get("cwd") === "/projects/data") {
          releaseOld = () => resolve(answer);
        }
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    function Harness() {
      const [value, setValue] = useState("");
      const [path, setPath] = useState("/projects/data");
      return (
        <>
          <button type="button" onClick={() => setPath("/projects/other")}>
            pick other
          </button>
          <Composer
            value={value}
            isEmpty={false}
            mode="agent"
            modes={["agent", "plan"]}
            onModeChange={() => {}}
            onChange={setValue}
            onSend={() => {}}
            workspacePath={path}
          />
        </>
      );
    }
    render(<Harness />);
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
      target: { value: "/rgs", selectionStart: 4, selectionEnd: 4 },
    });
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((c: unknown[]) =>
          String(c[0]).includes("cwd=%2Fprojects%2Fdata"),
        ),
      ).toBe(true),
    );
    fireEvent.click(screen.getByRole("button", { name: "pick other" }));
    releaseOld();
    await new Promise((resolve) => setTimeout(resolve, 30));
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
      target: { value: "/dat-", selectionStart: 5, selectionEnd: 5 },
    });
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((c: unknown[]) =>
          String(c[0]).includes("cwd=%2Fprojects%2Fother"),
        ),
      ).toBe(true),
    );
    // The answer for data came after data was left: the menu that opens next,
    // waiting for the other folder, never lists what data holds.
    expect(screen.queryByText("/dat-report")).toBeNull();
    vi.unstubAllGlobals();
  });

  test("an @ mention of a new chat searches the picked folder", async () => {
    const fetchMock = stubFetch();
    const Harness = slashHarness({ workspacePath: "/projects/data" });
    render(<Harness />);
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), {
      target: { value: "@READ", selectionStart: 5, selectionEnd: 5 },
    });
    const mentionCall = () =>
      fetchMock.mock.calls.find((c: unknown[]) =>
        String(c[0]).startsWith("/coddy/mentions?"),
      );
    await waitFor(() => expect(mentionCall()).toBeTruthy());
    const [url] = mentionCall() as [string];
    expect(new URL(url, "http://x").searchParams.get("cwd")).toBe(
      "/projects/data",
    );
    vi.unstubAllGlobals();
  });
});

// The mirror under the masked textarea draws the draft; the caret is the
// textarea's. jsdom has no layout, so these pin the wiring that keeps the two
// together, and npm run check:caret measures the pixels in a real engine.
describe("the mirror follows the textarea", () => {
  function renderDraft() {
    const view = render(
      <Composer
        value={"first line\nsecond line"}
        isEmpty={false}
        mode="agent"
        modes={["agent", "plan"]}
        onModeChange={() => {}}
        onChange={() => {}}
        onSend={() => {}}
      />,
    );
    const ta = view.container.querySelector("#composer") as HTMLTextAreaElement;
    const mirror = view.container.querySelector(
      ".composer-mirror",
    ) as HTMLDivElement;
    const inner = view.container.querySelector(
      ".composer-mirror-inner",
    ) as HTMLDivElement;
    return { ta, mirror, inner };
  }

  test("the mirror keeps the stylesheet's padding and takes the textarea's height", () => {
    const { ta, mirror, inner } = renderDraft();
    // The right padding is the stylesheet's, the same as the textarea's; a
    // width measured in script (the old 16px plus the scrollbar) left the
    // mirror 28px wider than the field it draws for.
    expect(inner.style.paddingRight).toBe("");
    expect(inner.style.transform).toBe("");
    // The stack under the inline textarea is a few pixels taller than it, so
    // the mirror is cut to the field's own height, fraction included.
    ta.style.height = "131.5px";
    fireEvent(window, new Event("resize"));
    expect(mirror.style.height).toBe("131.5px");
  });

  test("the mirror scrolls with the textarea", () => {
    const { ta, mirror } = renderDraft();
    ta.scrollTop = 42;
    fireEvent.scroll(ta);
    expect(mirror.scrollTop).toBe(42);
  });

  test("a page zoom or another screen density lines the mirror up again", () => {
    const listeners = new Map<string, () => void>();
    const matchMedia = vi.mocked(window.matchMedia);
    const setupImplementation = matchMedia.getMockImplementation();
    matchMedia.mockImplementation(
      (query: string) =>
        ({
          matches: true,
          media: query,
          onchange: null,
          addListener: vi.fn(),
          removeListener: vi.fn(),
          addEventListener: (_: string, fn: () => void) =>
            listeners.set(query, fn),
          removeEventListener: () => listeners.delete(query),
          dispatchEvent: vi.fn(),
        }) as unknown as MediaQueryList,
    );
    try {
      const { ta, mirror } = renderDraft();
      const density = [...listeners.keys()].find((q) =>
        q.startsWith("(resolution:"),
      );
      expect(density).toBe(`(resolution: ${window.devicePixelRatio}dppx)`);
      // The window moved to another screen: the field scrolled while
      // laying its text out again, and no scroll event says so.
      ta.scrollTop = 17;
      listeners.get(density!)!();
      expect(mirror.scrollTop).toBe(17);
      // It goes on listening on the new density.
      expect(listeners.has(density!)).toBe(true);
      // A page zoom resizes the window.
      ta.scrollTop = 23;
      fireEvent(window, new Event("resize"));
      expect(mirror.scrollTop).toBe(23);
    } finally {
      if (setupImplementation) {
        matchMedia.mockImplementation(setupImplementation);
      }
    }
  });
});

/**
 * Renders a multimodal composer in a browser that can draw (the markup
 * fakes) and reports what it sends.
 */
function renderMarkupComposer() {
  stubMatchMediaMobile(false);
  const fakes = installMarkupFakes({ width: 40, height: 30 });
  const urlCtor = URL as unknown as {
    createObjectURL?: ((f: File) => string) | undefined;
    revokeObjectURL?: ((u: string) => void) | undefined;
  };
  const orig = {
    create: urlCtor.createObjectURL,
    revoke: urlCtor.revokeObjectURL,
  };
  let n = 0;
  urlCtor.createObjectURL = vi.fn(() => `blob:coddy-markup-${++n}`);
  urlCtor.revokeObjectURL = vi.fn();
  const onSend = vi.fn();
  const view = render(
    <Composer
      value="look"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      llmModelMultimodal={true}
      onModeChange={() => {}}
      onChange={() => {}}
      onSend={onSend}
    />,
  );
  return {
    ...view,
    onSend,
    ta: screen.getByRole("textbox", { name: "Message" }),
    restore: () => {
      urlCtor.createObjectURL = orig.create;
      urlCtor.revokeObjectURL = orig.revoke;
      fakes.restore();
    },
  };
}

// A pasted picture opens in the markup editor first, as ctrl+v does in the
// console on a desktop: Done attaches it as marked up (a PNG), and nothing is
// attached while the editor is open.
test("a pasted picture opens in the markup editor and Done attaches it", async () => {
  const { ta, restore, onSend } = renderMarkupComposer();
  try {
    pasteWithImages(ta, [
      new File(["img"], "image.jpeg", { type: "image/jpeg" }),
    ]);
    await screen.findByTestId("markup-canvas");
    expect(screen.queryByTestId("composer-attachment-chip")).toBeNull();
    fireEvent.click(screen.getByTestId("markup-done"));
    await waitFor(() =>
      expect(screen.queryByTestId("markup-dialog")).toBeNull(),
    );
    expect(screen.getByTestId("composer-attachment-chip")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const files = onSend.mock.calls[0]![1] as File[];
    expect(files.map((f) => [f.name, f.type])).toEqual([
      ["pasted-1.png", "image/png"],
    ]);
  } finally {
    restore();
  }
});

// One picture is marked up at a time: a second one pasted while the editor
// is on its way goes in as it is.
test("a picture pasted while the editor loads is attached as it is", async () => {
  const { ta, restore } = renderMarkupComposer();
  try {
    pasteWithImages(ta, [new File(["a"], "image.png", { type: "image/png" })]);
    pasteWithImages(ta, [new File(["b"], "image.png", { type: "image/png" })]);
    await screen.findByTestId("markup-canvas");
    expect(screen.getAllByTestId("composer-attachment-chip")).toHaveLength(1);
    fireEvent.click(screen.getByTestId("markup-done"));
    await waitFor(() =>
      expect(screen.getAllByTestId("composer-attachment-chip")).toHaveLength(2),
    );
  } finally {
    restore();
  }
});

test("Cancel in the markup editor attaches nothing", async () => {
  const { ta, restore } = renderMarkupComposer();
  try {
    pasteWithImages(ta, [
      new File(["img"], "image.png", { type: "image/png" }),
    ]);
    await screen.findByTestId("markup-canvas");
    fireEvent.click(screen.getByTestId("markup-cancel"));
    expect(screen.queryByTestId("markup-dialog")).toBeNull();
    expect(screen.queryByTestId("composer-attachment-chip")).toBeNull();
  } finally {
    restore();
  }
});

// An attached picture's card has a pencil that opens it in the editor: Done
// replaces it with the marked-up one, Cancel leaves it as it was.
test("the pencil on an attached picture marks it up in place", async () => {
  const { restore, onSend } = renderMarkupComposer();
  try {
    fireEvent.change(screen.getByTestId("composer-file-input"), {
      target: {
        files: [new File(["data"], "shot.webp", { type: "image/webp" })],
      },
    });
    const pencil = screen.getByRole("button", { name: "Mark up shot.webp" });
    fireEvent.click(pencil);
    await screen.findByTestId("markup-canvas");
    fireEvent.click(screen.getByTestId("markup-cancel"));
    fireEvent.click(screen.getByRole("button", { name: "Mark up shot.webp" }));
    const canvas = await screen.findByTestId("markup-canvas");
    fireEvent.click(screen.getByTestId("markup-rotate"));
    expect(canvas).toHaveAttribute("width", "30");
    fireEvent.click(screen.getByTestId("markup-done"));
    await waitFor(() =>
      expect(screen.queryByTestId("markup-dialog")).toBeNull(),
    );
    expect(screen.getAllByTestId("composer-attachment-chip")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const files = onSend.mock.calls[0]![1] as File[];
    expect(files.map((f) => [f.name, f.type])).toEqual([
      ["shot.png", "image/png"],
    ]);
  } finally {
    restore();
  }
});

test("the prompt suggestion shows dim and Tab takes it into the draft", () => {
  const onChange = vi.fn();
  const onAccepted = vi.fn();
  render(
    <Composer
      value=""
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={() => {}}
      promptSuggestion="run the tests"
      onPromptSuggestionAccepted={onAccepted}
    />,
  );
  const ta = document.getElementById("composer") as HTMLTextAreaElement;
  expect(ta.placeholder).toBe("run the tests");
  fireEvent.keyDown(ta, { key: "Tab" });
  expect(onChange).toHaveBeenCalledWith("run the tests");
  expect(onAccepted).toHaveBeenCalledTimes(1);
});

function suggestionGestureComposer(
  options: {
    value?: string;
    generating?: boolean;
    suggestion?: string | null;
  } = {},
) {
  const onChange = vi.fn();
  const onAccepted = vi.fn();
  const onSend = vi.fn();
  const view = render(
    <Composer
      value={options.value ?? ""}
      isEmpty={false}
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={onSend}
      generating={options.generating ?? false}
      promptSuggestion={
        options.suggestion === undefined ? "run the tests" : options.suggestion
      }
      onPromptSuggestionAccepted={onAccepted}
    />,
  );
  return {
    ...view,
    ta: document.getElementById("composer") as HTMLTextAreaElement,
    onChange,
    onAccepted,
    onSend,
  };
}

function tapSuggestion(ta: HTMLTextAreaElement, x = 10, y = 10) {
  const touch = { identifier: 1, clientX: x, clientY: y };
  fireEvent.touchStart(ta, { touches: [touch], changedTouches: [touch] });
  fireEvent.touchEnd(ta, { touches: [], changedTouches: [touch] });
}

test("a double click accepts the prompt suggestion", () => {
  const { ta, onChange, onAccepted, onSend } = suggestionGestureComposer();
  fireEvent.doubleClick(ta, { button: 0 });
  expect(onChange).toHaveBeenCalledWith("run the tests");
  expect(onAccepted).toHaveBeenCalledTimes(1);
  expect(onSend).not.toHaveBeenCalled();
});

test("a double tap accepts the prompt suggestion", () => {
  const { ta, onChange, onAccepted, onSend } = suggestionGestureComposer();
  tapSuggestion(ta);
  tapSuggestion(ta);
  expect(onChange).toHaveBeenCalledTimes(1);
  expect(onChange).toHaveBeenCalledWith("run the tests");
  expect(onAccepted).toHaveBeenCalledTimes(1);
  fireEvent.doubleClick(ta, { button: 0 });
  expect(onChange).toHaveBeenCalledTimes(1);
  expect(onAccepted).toHaveBeenCalledTimes(1);
  expect(onSend).not.toHaveBeenCalled();
});

test("double tap follows the textarea when the keyboard moves it", () => {
  const { ta, onChange } = suggestionGestureComposer();
  const rect = vi.spyOn(ta, "getBoundingClientRect");
  rect.mockReturnValue({ left: 0, top: 100 } as DOMRect);
  tapSuggestion(ta, 10, 110);
  rect.mockReturnValue({ left: 0, top: 20 } as DOMRect);
  tapSuggestion(ta, 10, 30);
  expect(onChange).toHaveBeenCalledWith("run the tests");
});

test("taps at different positions in a moved textarea do not combine", () => {
  const { ta, onChange } = suggestionGestureComposer();
  const rect = vi.spyOn(ta, "getBoundingClientRect");
  rect.mockReturnValue({ left: 0, top: 100 } as DOMRect);
  tapSuggestion(ta, 10, 110);
  rect.mockReturnValue({ left: 0, top: 20 } as DOMRect);
  tapSuggestion(ta, 10, 110);
  expect(onChange).not.toHaveBeenCalled();
});

test("a touch outside the textarea breaks the tap sequence", () => {
  const { ta, onChange } = suggestionGestureComposer();
  tapSuggestion(ta);
  const touch = { identifier: 2, clientX: 10, clientY: 10 };
  fireEvent.touchStart(document.body, {
    touches: [touch],
    changedTouches: [touch],
  });
  fireEvent.touchEnd(document.body, { touches: [], changedTouches: [touch] });
  tapSuggestion(ta);
  expect(onChange).not.toHaveBeenCalled();
  tapSuggestion(ta);
  expect(onChange).toHaveBeenCalledWith("run the tests");
});

test("a double click after a single touch accepts the prompt suggestion", () => {
  const { ta, onChange, onAccepted } = suggestionGestureComposer();
  tapSuggestion(ta);
  expect(onChange).not.toHaveBeenCalled();
  expect(onAccepted).not.toHaveBeenCalled();
  fireEvent.doubleClick(ta, { button: 0 });
  expect(onChange).toHaveBeenCalledWith("run the tests");
  expect(onAccepted).toHaveBeenCalledTimes(1);
});

test.each([{ value: "draft" }, { generating: true }, { suggestion: null }])(
  "suggestion gestures do nothing when unavailable: %o",
  (options) => {
    const { ta, onChange, onAccepted } = suggestionGestureComposer(options);
    fireEvent.doubleClick(ta, { button: 0 });
    tapSuggestion(ta);
    tapSuggestion(ta);
    expect(onChange).not.toHaveBeenCalled();
    expect(onAccepted).not.toHaveBeenCalled();
  },
);

test("unrelated and focus-induced scrolls do not reset taps", () => {
  const { ta, onChange } = suggestionGestureComposer();
  const unrelated = document.createElement("div");
  document.body.appendChild(unrelated);
  try {
    tapSuggestion(ta);
    fireEvent.scroll(unrelated);
    const touch = { identifier: 1, clientX: 10, clientY: 10 };
    fireEvent.touchStart(ta, { touches: [touch], changedTouches: [touch] });
    fireEvent.scroll(ta);
    fireEvent.touchEnd(ta, { touches: [], changedTouches: [touch] });
    expect(onChange).toHaveBeenCalledWith("run the tests");
  } finally {
    unrelated.remove();
  }
});

test("one pixel of touch drift before focus scroll keeps the double tap", () => {
  const { ta, onChange, onAccepted } = suggestionGestureComposer();
  tapSuggestion(ta);
  const start = { identifier: 1, clientX: 10, clientY: 10 };
  const drift = { identifier: 1, clientX: 10, clientY: 11 };
  fireEvent.touchStart(ta, { touches: [start] });
  fireEvent.touchMove(ta, { touches: [drift] });
  fireEvent.scroll(ta);
  fireEvent.touchEnd(ta, { touches: [], changedTouches: [drift] });
  expect(onChange).toHaveBeenCalledWith("run the tests");
  expect(onAccepted).toHaveBeenCalledTimes(1);
});

test("scroll during a moving touch resets the suggestion gesture", () => {
  const { ta, onChange } = suggestionGestureComposer();
  tapSuggestion(ta);
  const start = { identifier: 1, clientX: 10, clientY: 10 };
  const moved = { identifier: 1, clientX: 10, clientY: 15 };
  fireEvent.touchStart(ta, { touches: [start] });
  fireEvent.touchMove(ta, { touches: [moved] });
  fireEvent.scroll(ta);
  fireEvent.touchEnd(ta, { touches: [], changedTouches: [moved] });
  expect(onChange).not.toHaveBeenCalled();
  tapSuggestion(ta);
  expect(onChange).not.toHaveBeenCalled();
});

test("a cancelled touch resets the suggestion gesture", () => {
  const { ta, onChange } = suggestionGestureComposer();
  tapSuggestion(ta);
  fireEvent.touchCancel(ta);
  tapSuggestion(ta);
  expect(onChange).not.toHaveBeenCalled();
});

test("a long press followed by a tap is not a double tap", () => {
  const { ta, onChange } = suggestionGestureComposer();
  const now = vi.spyOn(Date, "now");
  try {
    now.mockReturnValue(1000);
    const touch = { identifier: 1, clientX: 10, clientY: 10 };
    fireEvent.touchStart(ta, { touches: [touch] });
    now.mockReturnValue(1600);
    fireEvent.touchEnd(ta, { touches: [], changedTouches: [touch] });
    now.mockReturnValue(1650);
    tapSuggestion(ta);
    expect(onChange).not.toHaveBeenCalled();
  } finally {
    now.mockRestore();
  }
});

test("a moved touch cannot complete a double tap", () => {
  const { ta, onChange } = suggestionGestureComposer();
  tapSuggestion(ta);
  fireEvent.touchStart(ta, {
    touches: [{ identifier: 1, clientX: 10, clientY: 10 }],
  });
  fireEvent.touchMove(ta, {
    touches: [{ identifier: 1, clientX: 10, clientY: 50 }],
  });
  fireEvent.touchEnd(ta, {
    touches: [],
    changedTouches: [{ identifier: 1, clientX: 10, clientY: 50 }],
  });
  tapSuggestion(ta);
  expect(onChange).not.toHaveBeenCalled();
});

test("a draft hides the prompt suggestion from Tab", () => {
  const onChange = vi.fn();
  render(
    <Composer
      value="already typing"
      isEmpty={false}
      mode="agent"
      modes={["agent", "plan"]}
      onModeChange={() => {}}
      onChange={onChange}
      onSend={() => {}}
      promptSuggestion="run the tests"
    />,
  );
  const ta = document.getElementById("composer") as HTMLTextAreaElement;
  expect(ta.placeholder).toBe("run the tests");
  fireEvent.keyDown(ta, { key: "Tab" });
  expect(onChange).not.toHaveBeenCalledWith("run the tests");
});

test.each(["Tab", "ArrowRight"])(
  "the composer preserves its suggestion through editing and clearing - %s",
  (key) => {
    const onSend = vi.fn();
    const onAccepted = vi.fn();
    function EditableComposer() {
      const [value, onChange] = useState("");
      return (
        <Composer
          value={value}
          isEmpty={false}
          mode="agent"
          modes={["agent", "plan"]}
          onModeChange={() => {}}
          onChange={onChange}
          onSend={onSend}
          promptSuggestion="run the tests"
          onPromptSuggestionAccepted={onAccepted}
        />
      );
    }
    render(<EditableComposer />);
    const ta = document.getElementById("composer") as HTMLTextAreaElement;
    expect(ta.placeholder).toBe("run the tests");
    fireEvent.change(ta, { target: { value: "my own follow-up" } });
    expect(ta.value).toBe("my own follow-up");
    expect(ta.placeholder).toBe("run the tests");
    fireEvent.change(ta, { target: { value: "" } });
    expect(ta.placeholder).toBe("run the tests");
    fireEvent.keyDown(ta, { key });
    expect(ta.value).toBe("run the tests");
    expect(onAccepted).toHaveBeenCalledTimes(1);
    fireEvent.change(ta, { target: { value: "run the tests and explain" } });
    expect(ta.placeholder).toBe("run the tests");
    fireEvent.change(ta, { target: { value: "" } });
    expect(ta.value).toBe("");
    expect(ta.placeholder).toBe("run the tests");
    expect(onSend).not.toHaveBeenCalled();
  },
);

test("text-only composer keeps selectors visible and disables unsupported actions", () => {
  const onSend = vi.fn();
  const onModeChange = vi.fn();
  const onDocsCommand = vi.fn();
  render(
    <Composer
      value="/docs test"
      isEmpty={false}
      textOnly
      mode="plan"
      modes={["agent", "plan"]}
      onModeChange={onModeChange}
      llmModels={["vendor/child"]}
      llmModel="vendor/child"
      onLlmModelChange={vi.fn()}
      llmReasoningLevels={["high"]}
      llmReasoning="high"
      onLlmReasoningChange={vi.fn()}
      permissionMode="bypass"
      onPermissionModeChange={vi.fn()}
      toolsetControl={{
        value: "limited",
        choices: ["limited"],
        onChange: vi.fn(),
      }}
      llmModelMultimodal
      onDocsCommand={onDocsCommand}
      onChange={vi.fn()}
      onSend={onSend}
    />,
  );
  for (const selector of [
    ".mode-agent, .mode-plan",
    ".mode-llm",
    ".mode-reasoning",
    ".mode-permission",
    ".mode-toolset",
  ]) {
    expect(document.querySelector(selector)).toBeDisabled();
  }
  expect(screen.getByTestId("composer-attach-btn")).toBeDisabled();
  expect(screen.getByTestId("composer-enhance-btn")).toBeDisabled();
  expect(screen.getByTestId("composer-context-ring-host")).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter" });
  expect(onSend).toHaveBeenCalledWith("/docs test");
  expect(onDocsCommand).not.toHaveBeenCalled();
  expect(onModeChange).not.toHaveBeenCalled();
});

test("text-only input does not open pickers or accept dropped and pasted files", () => {
  const onSend = vi.fn();
  const onChange = vi.fn();
  const { container, rerender } = render(
    <Composer
      value=""
      isEmpty={false}
      textOnly
      mode="agent"
      modes={["agent"]}
      llmModelMultimodal
      onModeChange={vi.fn()}
      onChange={onChange}
      onSend={onSend}
    />,
  );
  const input = screen.getByRole("textbox");
  fireEvent.change(input, { target: { value: "/" } });
  rerender(
    <Composer
      value="/"
      isEmpty={false}
      textOnly
      mode="agent"
      modes={["agent"]}
      llmModelMultimodal
      onModeChange={vi.fn()}
      onChange={onChange}
      onSend={onSend}
    />,
  );
  expect(screen.queryByRole("listbox")).toBeNull();
  const file = new File(["image"], "image.png", { type: "image/png" });
  const card = container.querySelector(".composer-card")!;
  fireEvent.drop(card, { dataTransfer: { files: [file], types: ["Files"] } });
  fireEvent.paste(input, {
    clipboardData: {
      items: [{ kind: "file", type: "image/png", getAsFile: () => file }],
    },
  });
  expect(screen.queryByTestId("composer-attachment-chip")).toBeNull();
  expect(
    document.querySelector('[data-extension-anchor="composer"]'),
  ).toBeNull();
  fireEvent.click(screen.getByTestId("composer-context-ring-host"));
  expect(screen.queryByRole("dialog")).toBeNull();
});
