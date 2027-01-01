import { cleanup, render, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { PermissionPromptSection } from "../chat/PermissionPromptSection";
import {
  buildToolCallPreview,
  buildPermissionToolPreview,
  toolCallTargetText,
} from "../chat/permissionToolPreview";
import { I18nProvider } from "../i18n/I18nProvider";
import { setLocale } from "../i18n/i18n";
import { UI_LOCALES, UI_LOCALE_IDS } from "../i18n/locales";
import { ToolCallMessage } from "./ToolCallMessage";
import { toolDisplayName } from "./toolDisplayName";
import tools from "./builtinTools.json";

function call(
  title: string,
  args: object,
  resultText = "",
  status = "completed",
) {
  return render(
    <I18nProvider>
      <ToolCallMessage
        toolCallId="card"
        title={title}
        argsText={JSON.stringify(args)}
        status={status}
        resultText={resultText}
      />
    </I18nProvider>,
  ).container;
}

afterEach(() => {
  cleanup();
  setLocale("en");
});

test("every built-in tool has an action label in each language", () => {
  for (const locale of UI_LOCALE_IDS) {
    setLocale(locale);
    expect(
      tools.filter(
        (name) =>
          !UI_LOCALES[locale].messages[`tool.name.${name}`] ||
          toolDisplayName(name) === name,
      ),
      locale,
    ).toEqual([]);
  }
});

test("the browser call and permission show the same localized action and destination", () => {
  const args = {
    action: "navigate",
    tab_id: 0,
    params: { url: "https://example.org/help" },
  };
  for (const [locale, action, tab] of [
    ["ru", "Перейти по адресу", "Вкладка"],
    ["en", "Navigate", "Tab"],
  ] as const) {
    setLocale(locale);
    const transcript = call("browser", args);
    const gate = render(
      <I18nProvider>
        <PermissionPromptSection
          itemId="gate"
          payload={{
            sessionId: "s",
            toolCall: {
              title: "Run: browser",
              toolCallId: "c",
              content: [
                { content: { text: `Arguments: ${JSON.stringify(args)}` } },
              ],
            },
            options: [],
          }}
          onResolved={vi.fn()}
        />
      </I18nProvider>,
    ).container;
    for (const root of [transcript, gate]) {
      const card = root.querySelector<HTMLElement>(".permission-preview")!;
      expect(
        root === transcript ? root.querySelector("summary") : card,
      ).toHaveTextContent(action);
      if (root === transcript) expect(card).not.toHaveTextContent(action);
      expect(within(card).getByText(tab)).toBeInTheDocument();
      expect(card).toHaveTextContent("0");
      expect(card).toHaveTextContent(args.params.url);
      expect(card).not.toHaveTextContent(/tab_id|"params"|"action"/);
    }
    cleanup();
  }
});

test.each([
  [
    "session_search",
    { active_only: true, query: "release" },
    "Только активные",
  ],
  ["session_goal", { action: "set", objective: "test" }, "Цель"],
  ["computer_use", { action: "click", x: 0, y: 8 }, "Y8"],
  [
    "canvas_edit",
    { file: "demo.canvas", ops: [{ op: "add_node", text: "x" }] },
    "Добавить узел",
  ],
  ["canvas_inspect", { frame: "one", wait_seconds: 2 }, "Фрейм"],
  ["subagent_steer", { session_id: "sess_1", message: "test" }, "Сообщение"],
  ["subagent_message", { session_id: "sess_1", message: "test" }, "Сообщение"],
  ["share_file", { path: "doc.txt" }, "doc.txt"],
  ["wallpaper_set", { path: "image.png" }, "image.png"],
  ["git_branch_create", { branch: "fix/demo" }, "fix/demo"],
  ["worktree_open", { branch: "fix/demo", base: "head" }, "HEAD"],
  [
    "worktree_exit",
    { action: "remove", discard_changes: true },
    "Отбросить изменения",
  ],
  ["preview_publish", { path: "out", ttl_seconds: 0 }, "Срок"],
  ["preview_unpublish", { id: "art_42" }, "art_42"],
  ["clock.sleep", { duration_ms: 120 }, "Длительность"],
  ["send_message_to_user_async", { message: "On track" }, "On track"],
  [
    "request_user_input_async",
    { questions: [{ title: "Where?", options: ["Here"] }] },
    "Where?",
  ],
  ["run_evals_tool", { code: "return 2;", computer_use: true }, "return 2;"],
] as const)(
  "%s shows its inputs without a JSON wrapper",
  (name, args, expected) => {
    setLocale("ru");
    const body = call(name, args).querySelector(".coddy-tool-call-body");
    expect(body).toHaveTextContent(expected);
    expect(body).not.toHaveTextContent(/\{"|"\s*:/);
  },
);

test("a remote command shows the destination, not just the shell", () => {
  const args = { host: "build@example.org", port: 2222, command: "uptime" };
  expect(call("ssh_run_command", args)).toHaveTextContent(
    "build@example.org:2222",
  );
  expect(
    buildToolCallPreview({
      title: "ssh_run_command",
      argsText: JSON.stringify(args),
    }).copyText,
  ).toBe("uptime");
});

test("a destructive worktree action is explicit in the collapsed row", () => {
  setLocale("ru");
  expect(
    toolCallTargetText({
      title: "worktree_exit",
      argsText: '{"action":"remove","discard_changes":true}',
    }),
  ).toMatch(/удалить.*отбросить изменения/i);
});

test("a branch creation result does not repeat the raw argument object", () => {
  const root = call(
    "git_branch_create",
    { branch: "feat/demo" },
    '{"branch":"feat/demo"}',
  );
  expect(root).not.toHaveTextContent('{"branch"');
  expect(root.querySelector(".coddy-tool-call-body")).toHaveTextContent(
    "feat/demo",
  );
});

test("unknown tools, incomplete arguments and failures retain the original text", () => {
  for (const [title, raw] of [
    ["outside", '{"foo":1}'],
    ["browser", '{"action":"na'],
  ] as const) {
    expect(buildToolCallPreview({ title, argsText: raw }, raw)).toMatchObject({
      kind: "code",
      text: raw,
    });
  }
  expect(
    call(
      "browser",
      { action: "click", params: { ref: "e2" } },
      "missing tab",
      "failed",
    ),
  ).toHaveTextContent("missing tab");
});

test("HTTP approvals and failures mask credentials and explain the destination", () => {
  const args = {
    url: "https://user:pass42@example.org/items",
    headers: { Authorization: "Bearer token42" },
    verify_tls: false,
    permission_rationale: "Inspect the feed",
  };
  const gate = render(
    <I18nProvider>
      <PermissionPromptSection
        itemId="gate"
        payload={{
          sessionId: "s",
          toolCall: {
            title: "Run: http_request",
            toolCallId: "c",
            content: [
              { content: { text: `Arguments: ${JSON.stringify(args)}` } },
            ],
          },
          options: [],
        }}
        onResolved={vi.fn()}
      />
    </I18nProvider>,
  ).container;
  for (const root of [
    gate,
    call("http_request", args, "Network error", "failed"),
  ]) {
    expect(root).not.toHaveTextContent(/pass42|token42/);
    expect(root).toHaveTextContent("example.org/items");
    expect(root).toHaveTextContent("Inspect the feed");
    expect(root).toHaveTextContent("not verified");
  }
});

test("an approval preserves a prose warning even when the only argument is an action", () => {
  const root = render(
    <PermissionPromptSection
      itemId="gate"
      toolCall={{ title: "browser", argsText: '{"action":"release"}' }}
      payload={{
        sessionId: "s",
        toolCall: {
          toolCallId: "c",
          content: [
            { content: { text: "All attached tabs will leave this chat." } },
          ],
        },
        options: [],
      }}
      onResolved={vi.fn()}
    />,
  ).container;
  expect(root).toHaveTextContent("All attached tabs will leave this chat.");
});

test("a nested session list preserves large IDs, unknown fields and literal messages", () => {
  const card = call(
    "session_search",
    { query: "notes" },
    '{"sessions":[{"id":9007199254740993,"title":"click","x_extra":0}],"truncated":false}',
  );
  expect(card).toHaveTextContent("9007199254740993");
  expect(card).toHaveTextContent("click");
  expect(card).toHaveTextContent("x_extra");
  expect(card).not.toHaveTextContent('{"sessions"');
});

test("the summary owns the action, the card starts with the fields", () => {
  const root = call("git_branch_create", { branch: "demo" });
  expect(root.querySelector("summary")).toHaveTextContent(
    "creating a Git branch",
  );
  expect(root.querySelector(".coddy-tool-call-body")).not.toHaveTextContent(
    "creating a Git branch",
  );
  expect(root.querySelector(".permission-preview-bar")).toBeNull();
  expect(root.querySelector(".md-copy")).toBeInTheDocument();
});

test("a browser operation without parameters does not need a second title", () => {
  const root = call("browser", { action: "snapshot" }, "Page text");
  expect(root.querySelector("summary")).toHaveTextContent("Read page");
  expect(root.querySelector(".coddy-tool-call-body")).not.toHaveTextContent(
    "Read page",
  );
  expect(root.querySelector(".coddy-tool-call-body")).toHaveTextContent(
    "Page text",
  );
});

test("a structured card omits the address already visible on the row, not a shortened one", () => {
  for (const url of [
    "https://example.org/",
    "https://example.org/" + "a".repeat(200),
  ]) {
    const root = call(
      "http_request",
      { method: "GET", url },
      "HTTP/2 200\n\nOK",
    );
    const body = root.querySelector(".coddy-tool-call-body");
    if (url.length < 100) expect(body).not.toHaveTextContent(url);
    else expect(body).toHaveTextContent(url);
    expect(body).toHaveTextContent("200");
    cleanup();
  }
});

test("an HTTP approval with only the server description masks credentials", () => {
  const text =
    "GET https://user:pass42@example.org/items\nHeaders:\n  Authorization: Bearer token42\n  Accept: text/plain\nTLS check disabled";
  const gate = render(
    <PermissionPromptSection
      itemId="gate"
      payload={{
        sessionId: "s",
        toolCall: {
          title: "Run: http_request",
          toolCallId: "c",
          content: [{ content: { text } }],
        },
        options: [],
      }}
      onResolved={vi.fn()}
    />,
  ).container;
  expect(gate).not.toHaveTextContent(/pass42|token42/);
  expect(gate).toHaveTextContent("example.org/items");
  expect(gate).toHaveTextContent("Accept: text/plain");
  expect(gate).toHaveTextContent("TLS check disabled");
});

test("nested question options and task list arguments have translated fields", () => {
  setLocale("ru");
  const question = call("request_user_input_async", {
    questions: [{ title: "Choose", options: [{ label: "First" }] }],
  });
  expect(question.querySelector(".tool-preview-fields")).toHaveTextContent(
    "Подпись",
  );
  expect(question.querySelector(".tool-preview-fields")).not.toHaveTextContent(
    '{"label"',
  );
  const item = call("coddy_todo_item_add", {
    content: "Check",
    after_index: 0,
    status: "in_progress",
  });
  expect(item.querySelector(".tool-preview-fields")).not.toHaveTextContent(
    /after_index|status|in_progress/,
  );
});

function approval(title: string, text: string, argsText?: string) {
  return buildPermissionToolPreview(
    {
      sessionId: "s",
      toolCall: { title, toolCallId: "p", content: [{ content: { text } }] },
      options: [],
    },
    { title, argsText },
  );
}

test.each([
  {},
  { url: "" },
  { url: "https://example.org/items?api_key=secret1&limit=2" },
])(
  "an invalid HTTP request never falls back to copying headers or an argument dump %j",
  (target) => {
    const args = {
      ...target,
      headers: { Authorization: "Bearer secret2" },
      verify_tls: 0,
    };
    const text = JSON.stringify(args);
    for (const context of [text, undefined]) {
      const preview = approval(
        "http_request",
        `Arguments: ${text}\n\nThe tool will refuse these arguments: verify_tls must be boolean`,
        context,
      );
      expect(preview.kind).toBe("http");
      expect(preview.note).toContain("verify_tls must be boolean");
      expect(preview.note).not.toContain("secret");
      expect(preview.copyText).toBe("");
    }
    const root = call("http_request", args, "Refused", "failed");
    expect(root).not.toHaveTextContent("secret");
    expect(root).toHaveTextContent("Refused");
  },
);

test("HTTP query credentials are masked in the summary, card and server notice", () => {
  const url =
    "https://example.org/items?api_key=secret1&limit=2&access_token=secret2&%74oken=secret3";
  const args = { url, query: { token: "secret4", q: "notes" } };
  const root = call("http_request", args, "HTTP/2 200\n\nOK");
  expect(root.innerHTML).not.toContain("secret");
  expect(root).toHaveTextContent("limit=2");
  expect(root).toHaveTextContent("q=notes");
  expect(
    approval(
      "http_request",
      `GET ${url}\nHeaders:\n  X-Api-Key: secret5`,
      JSON.stringify(args),
    ).note,
  ).not.toContain("secret");
});

test("a command retains the safety note but not a second copy of the arguments", () => {
  const args = JSON.stringify({ command: "echo hi" });
  for (const body of [`Arguments: ${args}`, "Inspect the project"]) {
    for (const context of [
      args,
      ...(body.startsWith("Arguments:") ? [undefined] : []),
    ]) {
      const preview = approval(
        "run_command",
        body + "\n\nSafety check: review the command.",
        context,
      );
      expect(preview.copyText).toBe("echo hi");
      expect(preview.note).toContain("Safety check: review the command.");
      expect(preview.note).not.toContain("Arguments:");
    }
  }
});

test.each(["completed", "in_progress"])(
  "a browser action with no result shows no duplicate title (%s)",
  (status) => {
    const root = call("browser", { action: "snapshot" }, "", status);
    expect(root).toHaveTextContent("Read page");
    expect(root.querySelector(".permission-preview-location")).toBeNull();
    expect(root.querySelector(".coddy-tool-call-body")).toBeNull();
  },
);

test("a short query belongs to the summary, not a second field beside the result", () => {
  const root = call(
    "session_search",
    { query: "release", limit: 5 },
    '{"sessions":[]}',
  );
  expect(root.querySelector("summary")).toHaveTextContent("release");
  const fields = root.querySelector(".tool-preview-fields");
  expect(fields).not.toHaveTextContent("release");
  expect(fields).toHaveTextContent("5");
});

test("a long query remains readable under the disclosure", () => {
  const query = "release ".repeat(12) + "notes";
  const root = call("session_search", { query }, '{"sessions":[]}');
  expect(root.querySelector(".tool-preview-fields")).toHaveTextContent(query);
});

test("a query alone leaves no empty copy bar above the result", () => {
  const root = call("session_search", { query: "release" }, '{"sessions":[]}');
  expect(root.querySelector(".permission-preview")).toBeNull();
  expect(root.querySelector(".tool-record")).toBeInTheDocument();
});

test.each(["clone", "fetch", "pull", "push"])(
  "git %s approval shows the destination while its summary stays concise",
  (action) => {
    const args = {
      action,
      branch: "topic",
      url: "https://example.test/repo",
      message: "message body",
    };
    for (const locale of UI_LOCALE_IDS) {
      setLocale(locale);
      const transcript = call("git_tool", args);
      const summary = transcript.querySelector("summary")!;
      expect(summary).toHaveTextContent("topic");
      expect(summary).not.toHaveTextContent(args.url);
      expect(summary).not.toHaveTextContent(args.message);
      const gate = render(
        <I18nProvider>
          <PermissionPromptSection
            itemId="git-gate"
            payload={{
              sessionId: "s",
              toolCall: {
                title: "Run: git_tool",
                toolCallId: "c",
                content: [
                  { content: { text: `Arguments: ${JSON.stringify(args)}` } },
                ],
              },
              options: [],
            }}
            onResolved={vi.fn()}
          />
        </I18nProvider>,
      ).container;
      expect(gate.querySelector(".permission-preview")).toHaveTextContent(
        args.url,
      );
      cleanup();
    }
  },
);
