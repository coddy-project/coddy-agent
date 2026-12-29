import React, { useMemo, useState } from "react";
import { cleanup, fireEvent, render, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import {
  CanvasComposerProvider,
  useCanvasComposerHost,
  type CanvasComposerHost,
} from "./CanvasComposer";
import { stripCoddyAttachmentsForPromptRecall as recallText } from "../skills/stripCoddyAttachments";
import { usePromptRecall } from "./usePromptRecall";
import { ChatScreen } from "./ChatScreen";
import type { TranscriptItem } from "./types";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function user(
  id: string,
  content: string,
  files?: { name: string; mimeType: string }[],
): TranscriptItem {
  return {
    type: "user_message",
    id,
    content,
    ...(files ? { files } : {}),
  };
}

type ChatProps = Partial<React.ComponentProps<typeof ChatScreen>>;

function ControlledChat(props: ChatProps) {
  const [draft, setDraft] = useState("");
  return (
    <ChatScreen
      title="Release"
      sessionId="sess_release"
      heroAccentVerb="know"
      heroComposerFocusEpoch={0}
      onTitleSave={() => {}}
      items={[user("1", "first"), user("2", "repeat"), user("3", "repeat")]}
      draft={draft}
      tokenUsage={null}
      mode="agent"
      modes={["agent"]}
      onModeChange={() => {}}
      onDraftChange={setDraft}
      {...props}
      onSend={(text) => {
        props.onSend?.(text);
        setDraft("");
      }}
      onQueue={(...args) => {
        props.onQueue?.(...args);
        setDraft("");
      }}
    />
  );
}

function mount(props: ChatProps = {}) {
  const view = render(<ControlledChat {...props} />);
  const field = view.container.querySelector<HTMLTextAreaElement>("#composer")!;
  return {
    container: view.container,
    field,
    press: (key: string, init: KeyboardEventInit = {}) =>
      fireEvent.keyDown(field, { key, ...init }),
    change: (value: string) => fireEvent.change(field, { target: { value } }),
    update: (changes: ChatProps) =>
      view.rerender(<ControlledChat {...props} {...changes} />),
  };
}

function CanvasHostMount({
  sessionId,
  value,
  onChange,
}: {
  sessionId: string;
  value: string;
  onChange: (v: string) => void;
}) {
  const [target, setTarget] = useState<HTMLDivElement | null>(null);
  const host = useMemo<CanvasComposerHost | null>(
    () =>
      target
        ? {
            sessionId,
            target,
            value,
            onChange,
            files: [],
            setFiles: () => {},
            tokens: [],
            onHover: () => {},
            onClose: () => {},
            onSend: () => {},
            sending: false,
            hasSketch: false,
          }
        : null,
    [sessionId, target, value, onChange],
  );
  useCanvasComposerHost(host);
  return <div ref={setTarget} data-testid="canvas-host" />;
}

test("arrows recall sent messages in order without sending", () => {
  const onSend = vi.fn();
  const onEdit = vi.fn();
  const onUndoEdit = vi.fn();
  const onAttachedFilesChange = vi.fn();
  const attached = [new File(["data"], "notes.txt", { type: "text/plain" })];
  const { field, press } = mount({
    onSend,
    onEdit,
    onUndoEdit,
    attachedFiles: attached,
    onAttachedFilesChange,
  });
  for (const [key, expected] of [
    ["ArrowUp", "repeat"],
    ["ArrowUp", "repeat"],
    ["ArrowUp", "first"],
    ["ArrowUp", "first"],
    ["ArrowDown", "repeat"],
    ["ArrowDown", "repeat"],
    ["ArrowDown", ""],
    ["ArrowDown", ""],
  ] as const) {
    press(key);
    expect(field.value).toBe(expected);
    expect(field.selectionStart).toBe(expected.length);
    expect(field.selectionEnd).toBe(expected.length);
  }
  expect(onSend).not.toHaveBeenCalled();
  expect(onEdit).not.toHaveBeenCalled();
  expect(onUndoEdit).not.toHaveBeenCalled();
  expect(onAttachedFilesChange).not.toHaveBeenCalled();
});

function attachmentXml(
  path: string,
  body: string,
  extra = "",
  name = path.split("/").pop() || path,
): string {
  return `<coddy_attachment path="${path}" name="${name}"${extra ? ` ${extra}` : ""}>\n<![CDATA[${body}]]>\n</coddy_attachment>`;
}

function sessionAssetsXml(...paths: string[]): string {
  return (
    "<coddy_session_assets>Uploaded files saved to session assets (read-only). You can read or copy them:\n" +
    paths.map((p) => `- ${p}`).join("\n") +
    "\n</coddy_session_assets>"
  );
}

test("recall uses the full visible user text only", () => {
  const longUnicode = "日本語テスト 🚀 ".repeat(24) + "\nSecond line";
  const attachedMsgRaw =
    `Check @src/app.go\n\n` +
    `${attachmentXml("src/app.go", "package main\n<coddy_session_assets>")}\n\n` +
    `${attachmentXml("rules/style.md", "rule body", 'kind="rule"')}\n\n` +
    sessionAssetsXml("/tmp/sess/assets/spec.pdf (spec.pdf)");
  const literalAttachmentPrompt =
    "Line one\n\n\nExplain <coddy_attachment> in @example.txt";
  const literalAttachmentRaw =
    `${literalAttachmentPrompt}\n\n` +
    attachmentXml("example.txt", "left </coddy_attachment> right");
  const literalAssetPrompt = "Explain <coddy_session_assets> in this request";
  const literalAssetRaw =
    `${literalAssetPrompt}\n\n` + sessionAssetsXml("/tmp/sess/assets/note.txt");
  const openerFileAsset = sessionAssetsXml(
    "/tmp/assets/release\nreport<coddy_session_assets>.txt",
  );
  const inlineExamplePrompt =
    'Explain\n<coddy_attachment data-path="x"><![CDATA[example]]></coddy_attachment>';
  const wrongAttrsPrompt =
    'Compare\n\n<coddy_attachment path="x">\n<![CDATA[missing name]]>\n</coddy_attachment>\n\n' +
    '<coddy_attachment name="x" path="x">\n<![CDATA[wrong order]]>\n</coddy_attachment>';
  const assetQuestionPrompt =
    "<coddy_session_assets>Which format is supported?\n- JSON\n- XML\n</coddy_session_assets>";
  const sandwichedRaw =
    `${attachmentXml("lead1.md", "1")}\n\n${attachmentXml("lead2.md", "2")}\n\n` +
    `  Before \n\n\n` +
    `${attachmentXml("mid1.md", "x ]]]]><![CDATA[> </coddy_attachment> y", 'lines="1-2" mention="~/mid1.md"')}\n\n` +
    `${attachmentXml("mid2.md", "rule", 'kind="rule"')}\n\n` +
    `  After  `;
  const sandwichedExpected = "  Before \n\n\n  After  ";
  const legacyPrompt =
    "Quote\n\n[Uploaded files saved to session assets (read-only):\nnot a note";
  const legacyRaw =
    `${legacyPrompt}\n\n` +
    "[Uploaded files saved to session assets (read-only):\n- /tmp/sess/assets/old.txt\nYou can read these files directly or copy them to the workspace as needed.]";

  const items: TranscriptItem[] = [
    user("u1", longUnicode),
    { type: "assistant_message", id: "a1", content: "assistant reply" },
    {
      type: "system_notice",
      id: "n1",
      level: "notice",
      message: "interrupted turn",
    },
    { type: "compaction", id: "c1", summary: "compacted context" },
    {
      type: "background_wake",
      id: "w1",
      tasks: [{ id: "t1", label: "build", status: "completed" }],
    },
    {
      type: "goal_turn",
      id: "g1",
      turn: {
        kind: "continue",
        index: 1,
        limit: 3,
        objective: "ship release",
        reason: "keep going",
        remaining: [],
      },
    },
    user("u2", "[Stop hook] keep working"),
    user("u3", "", [{ name: "only.png", mimeType: "image/png" }]),
    user("u4", sessionAssetsXml("/tmp/sess/assets/pic.png (pic.png)"), [
      { name: "pic.png", mimeType: "image/png" },
    ]),
    user("u5", "   \n  "),
    user("u6", attachedMsgRaw, [
      { name: "spec.pdf", mimeType: "application/pdf" },
    ]),
    user("u7", attachmentXml("notes.md", "body")),
    user("u_stdin", attachmentXml("stdin", "piped diff", 'kind="stdin"')),
    user("u_att", literalAttachmentRaw),
    {
      id: "mid_pending",
      type: "user_message",
      content: "in flight",
      optimistic: true,
    },
    user("u_asset", literalAssetRaw),
    user("u_with_opener_file", `Question\n\n${openerFileAsset}`),
    user("u_example", inlineExamplePrompt),
    user("u_wrong_attrs", wrongAttrsPrompt),
    user("u_question", assetQuestionPrompt),
    user("u_leading", `${attachmentXml("a.md", "body")}\n\nExplain`),
    user("u_middle", sandwichedRaw),
    user("u_legacy", legacyRaw),
    user(
      "edited",
      `Edited @x\n${sessionAssetsXml("/tmp/file.png")}\n\n${attachmentXml("x", "body")}`,
    ),
    user("u8", "@notes.md"),
    user("onlyUpload", openerFileAsset),
    {
      id: "pending",
      type: "user_message",
      content: "not yet sent",
      optimistic: true,
    },
  ];
  const expectedHistory = [
    longUnicode,
    "Check @src/app.go",
    literalAttachmentPrompt,
    literalAssetPrompt,
    "Question",
    inlineExamplePrompt,
    wrongAttrsPrompt,
    assetQuestionPrompt,
    "Explain",
    sandwichedExpected,
    legacyPrompt,
    "Edited @x",
    "@notes.md",
  ];
  const { container, field, press, update } = mount({ items });
  for (const expected of [...expectedHistory].reverse()) {
    press("ArrowUp");
    expect(field.value).toBe(expected);
  }
  for (const expected of [...expectedHistory.slice(1), ""]) {
    press("ArrowDown");
    expect(field.value).toBe(expected);
  }
  update({
    items: [...items.slice(0, -1), user("pending", "not yet sent")],
  });
  press("ArrowUp");
  expect(field.value).toBe("not yet sent");
  const chips = Array.from(
    container.querySelectorAll(".msg-user-file-chip-name"),
    (el) => el.textContent,
  );
  expect(chips).toEqual(["only.png", "pic.png", "spec.pdf"]);
  const bodies = Array.from(
    container.querySelectorAll('[data-testid="user-message-body"]'),
    (el) => el.textContent,
  );
  expect(bodies.filter((text) => text === "@notes.md")).toHaveLength(2);
  expect(bodies.some((text) => text?.includes("Check @src/app.go"))).toBe(true);
});

test("draft editing and composer controls keep their keys", () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ commands: [], items: [] })),
  );
  const onSend = vi.fn();
  const onQueue = vi.fn();
  const latest = "line one\nline two";
  const { field, press, change, update } = mount({
    items: [user("1", "older"), user("2", latest)],
    onSend,
    onQueue,
  });
  for (const init of [
    { shiftKey: true },
    { ctrlKey: true },
    { metaKey: true },
    { isComposing: true },
  ]) {
    expect(press("ArrowUp", init)).toBe(true);
    expect(field.value).toBe("");
  }
  // Alt navigates the transcript from an empty field without recalling text.
  field.focus();
  expect(press("ArrowUp", { altKey: true })).toBe(false);
  expect(field.value).toBe("");
  expect(document.activeElement?.closest("[data-row-id]")).toHaveAttribute(
    "data-row-id",
    "1",
  );
  field.focus();
  const cancelled = new KeyboardEvent("keydown", {
    key: "ArrowUp",
    bubbles: true,
    cancelable: true,
  });
  cancelled.preventDefault();
  fireEvent(field, cancelled);
  expect(field.value).toBe("");
  fireEvent.compositionStart(field);
  fireEvent.compositionEnd(field);
  fireEvent.keyDown(field, { key: "ArrowUp", keyCode: 229 });
  expect(field.value).toBe("");

  for (const start of [4, 0]) {
    change("");
    press("ArrowUp");
    expect(field.value).toBe(latest);
    field.setSelectionRange(start, 4);
    fireEvent.select(field);
    expect(press("ArrowUp")).toBe(true);
    field.setSelectionRange(latest.length, latest.length);
    expect(press("ArrowDown")).toBe(true);
    expect(field.value).toBe(latest);
  }
  change("");
  press("ArrowUp");
  change(latest + "!");
  change(latest);
  expect(press("ArrowUp")).toBe(true);
  expect(field.value).toBe(latest);
  for (const value of ["draft a\ndraft b", "/", "/zzzz_no_match"]) {
    change(value);
    press("ArrowUp");
    expect(field.value).toBe(value);
  }
  change("");
  press("ArrowUp");
  update({ draft: "" });
  update({ draft: latest });
  expect(press("ArrowUp")).toBe(true);
  update({});
  for (const generating of [false, true]) {
    change("");
    update({ generating, queueMode: "steer", onStop: () => {} });
    press("ArrowUp");
    press("ArrowUp");
    expect(field.value).toBe("older");
    press("Enter");
    expect(field.value).toBe("");
    press("ArrowUp");
    expect(field.value).toBe(latest);
  }
  expect(onSend).toHaveBeenCalledWith("older");
  expect(onQueue).toHaveBeenCalledWith("older", "steer", []);
  change("");
  update({
    editingUserMsgIdx: 0,
    editingSnippet: "older",
    onCancelEdit: () => {},
  });
  press("ArrowUp");
  expect(field.value).toBe("");

  const syntaxItems = [
    user("s1", "older"),
    user("s2", "/compact --model"),
    user("s3", "ask @alice"),
    user("s4", "/review"),
  ];
  change("");
  update({
    items: syntaxItems,
    llmModels: ["gpt-5"],
    onLlmModelChange: () => {},
  });
  field.focus();
  const recall = (key: "ArrowUp" | "ArrowDown") => {
    press(key);
    fireEvent.select(field);
    fireEvent.keyUp(field, { key });
  };
  for (const [key, expected] of [
    ["ArrowUp", "/review"],
    ["ArrowUp", "ask @alice"],
    ["ArrowUp", "/compact --model"],
    ["ArrowUp", "older"],
    ["ArrowDown", "/compact --model"],
    ["ArrowDown", "ask @alice"],
    ["ArrowDown", "/review"],
    ["ArrowDown", ""],
  ] as const) {
    recall(key);
    expect(field.value).toBe(expected);
  }
  recall("ArrowUp");
  expect(field.value).toBe("/review");
  fireEvent.click(field);
  press("ArrowUp");
  expect(field.value).toBe("/review");
  change("");
  recall("ArrowUp");
  recall("ArrowUp");
  expect(field.value).toBe("ask @alice");
  fireEvent.keyUp(field, { key: "End" });
  press("ArrowUp");
  expect(field.value).toBe("ask @alice");
});

test("recall stays in the active chat", () => {
  const sessionAItems = [user("1", "alpha"), user("2", "shared")];
  const second = {
    sessionId: "sess_b",
    items: [user("1", "beta"), user("2", "shared")],
  };
  const { field, press, change, update } = mount({ items: sessionAItems });
  // A hash navigation changes the chat id before its transcript arrives.
  update({ sessionId: "sess_b", sessionLoading: true });
  expect(press("ArrowUp")).toBe(true);
  expect(field.value).toBe("");
  update(second);
  press("ArrowUp");
  press("ArrowUp");
  expect(field.value).toBe("beta");
  change("");
  update({});
  press("ArrowUp");
  expect(field.value).toBe("shared");
  update(second);
  expect(press("ArrowUp")).toBe(true);
  expect(field.value).toBe("shared");
  change("");
  press("ArrowUp");
  press("ArrowUp");
  expect(field.value).toBe("beta");
  update({ ...second, transcriptGeneration: 1 });
  expect(press("ArrowDown")).toBe(true);
  expect(field.value).toBe("beta");
  change("");
  update({ sessionFadingOut: true });
  press("ArrowUp");
  expect(field.value).toBe("");
  cleanup();
  for (const options of [
    { items: [] },
    {
      subagentTranscript: {
        parentSessionId: "sess_parent",
        name: "worker",
        taskId: "task_1",
        directMessage: true,
      },
      onSubagentMessage: async () => {},
    },
  ]) {
    const child = mount(options);
    child.press("ArrowUp");
    expect(child.field.value).toBe("");
    cleanup();
  }

  // Canvas composer host does not recall parent chat items.
  function CanvasWrappedChat() {
    const [canvasDraft, setCanvasDraft] = useState("");
    return (
      <CanvasComposerProvider>
        <CanvasHostMount
          sessionId="sess_canvas"
          value={canvasDraft}
          onChange={setCanvasDraft}
        />
        <ControlledChat sessionId="sess_canvas" items={sessionAItems} />
      </CanvasComposerProvider>
    );
  }
  const canvasView = render(<CanvasWrappedChat />);
  const canvasField = canvasView.container.querySelector<HTMLTextAreaElement>(
    '[data-testid="canvas-host"] #composer',
  )!;
  fireEvent.keyDown(canvasField, { key: "ArrowUp" });
  expect(canvasField.value).toBe("");
});

test("recall can continue into an older page", () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ prompts: [] })),
  );
  const onLoadOlderTranscript = vi.fn();
  const items = [user("u2", "second"), user("u3", "third")];
  const expanded = {
    items: [user("u0", "zero"), user("u1", "first"), ...items],
    userMsgIndexBase: 0,
  };
  const { field, press, update, change } = mount({
    items,
    userMsgIndexBase: 2,
    onLoadOlderTranscript,
  });
  press("ArrowUp");
  expect(field.value).toBe("third");
  press("ArrowUp");
  expect(field.value).toBe("second");
  expect(onLoadOlderTranscript).not.toHaveBeenCalled();
  press("ArrowUp");
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(1);
  update({ olderTranscriptLoad: "loading" });
  press("ArrowUp");
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(1);
  update({ olderTranscriptLoad: "error" });
  press("ArrowUp", { repeat: true });
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(1);
  press("ArrowUp");
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(2);
  update(expanded);
  expect(field.value).toBe("second");
  for (const expected of ["first", "zero", "zero"]) {
    press("ArrowUp");
    expect(field.value).toBe(expected);
  }
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(2);
  change("");
  update({});
  press("ArrowUp");
  press("ArrowUp");
  press("ArrowUp");
  expect(onLoadOlderTranscript).toHaveBeenCalledTimes(3);
  change("second edited");
  update(expanded);
  press("ArrowUp");
  expect(field.value).toBe("second edited");
});

test("upload headers in a filename never put saved paths in the draft", () => {
  const header = sessionAssetsXml("b").split("\n")[0];
  const note = sessionAssetsXml(`/tmp/assets/a\n${header}\n- b`);
  expect(recallText(note)).toBe("");
  expect(recallText(`x\n\n${note}`)).toBe("x");
  expect(recallText(`x\n${note}`)).toBe("x");
});

test("recall preserves unterminated attachment examples", () => {
  for (const prefix of [
    "\n\n<coddy_attachment ",
    '\n\n<coddy_attachment path="a" name="a">\n<![CDATA[',
  ]) {
    const example = prefix.repeat(1024);
    expect(recallText(example)).toBe(example);
  }
});

test("walking an unchanged transcript takes linear row reads", () => {
  let reads = 0;
  const items = Array.from({ length: 100 }, (_, i) => ({
    ...user(String(i), `prompt ${i}`),
    get id() {
      reads++;
      return String(i);
    },
  }));
  const { result } = renderHook(() =>
    usePromptRecall({ sessionId: "sess_test", draft: "", items }),
  );
  for (let i = items.length - 1; i >= 0; i--) {
    expect(result.current.step(-1)).toBe(`prompt ${i}`);
  }
  expect(reads).toBeLessThanOrEqual(3 * items.length);
});
