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

test.each([
  [
    "swarm_nodes",
    { relay: "office" },
    { nodes: [{ node: "worker", kind: "agent", online: true }] },
    "worker",
    "Nodes",
    "Узлы",
  ],
  [
    "swarm_dispatch",
    {
      relay: "office",
      tasks: [
        { node: "worker", session_id: "sess_1", prompt: "PRIVATE_PROMPT" },
      ],
      background: true,
    },
    { results: [{ node: "worker", task_id: "bg_1" }] },
    "bg_1",
    "Task",
    "Задача",
  ],
  [
    "swarm_peers",
    {},
    {
      joins: [
        {
          join: "join:1",
          relay: "office",
          peers: [{ name: "worker", kind: "agent" }],
        },
      ],
    },
    "join:1",
    "Parent relays",
    "Родительские релеи",
  ],
  [
    "swarm_message",
    { to: "worker", message: "Hello", relay: "office" },
    { sent: true },
    "worker",
    "Message sent",
    "Сообщение отправлено",
  ],
  [
    "swarm_inbox",
    { relay: "office" },
    { untrusted: true, messages: [{ from: "worker", message: "Hello" }] },
    "Hello",
    "Messages",
    "Сообщения",
  ],
] as const)(
  "%s shows localized swarm previews",
  (title, args, result, target, enLabel, ruLabel) => {
    for (const locale of UI_LOCALE_IDS) {
      setLocale(locale);
      expect(toolDisplayName(title)).not.toBe(title);
      const argsWithExtra = { ...args, token: "PRIVATE_TOKEN" };
      const transcript = call(title, argsWithExtra, JSON.stringify(result));
      const card = within(transcript).getByTestId("structured-tool-card");
      expect(card).toHaveTextContent(target);
      expect(card).toHaveTextContent(locale === "ru" ? ruLabel : enLabel);
      if (title === "swarm_dispatch") {
        expect(
          within(card).getByRole("list", {
            name: locale === "ru" ? "Результаты" : "Results",
            hidden: true,
          }),
        ).toHaveTextContent("bg_1");
      }
      expect(card.querySelector("pre")).toBeNull();
      expect(card).not.toHaveTextContent(/"(?:node|name|from|task_id)"\s*:/);
      expect(card).not.toHaveTextContent(/PRIVATE_(PROMPT|TOKEN)/);
      const argsText = JSON.stringify(argsWithExtra);
      for (const preview of [
        buildToolCallPreview({ title, argsText }),
        approval(title, `Arguments: ${argsText}`),
      ]) {
        expect(preview.header).toBe(toolDisplayName(title));
        expect(preview.kind).toBe(
          title === "swarm_peers" ? "action" : "fields",
        );
        expect(JSON.stringify(preview)).not.toContain("PRIVATE_TOKEN");
        if ("relay" in args)
          expect(JSON.stringify(preview)).toContain(args.relay);
      }
      cleanup();
    }
  },
);

test.each(["swarm_dispatch", "swarm_message"])(
  "%s approval shows the full outgoing text without expanding the transcript preview",
  (title) => {
    const text = "Long outgoing text ".repeat(80) + "END_OF_OUTGOING_TEXT";
    const args =
      title === "swarm_dispatch"
        ? { tasks: [{ node: "worker", prompt: text }] }
        : { to: "worker", message: text };
    const argsText = JSON.stringify(args);
    expect(
      JSON.stringify(buildToolCallPreview({ title, argsText })),
    ).not.toContain("END_OF_OUTGOING_TEXT");
    expect(approval(title, `Arguments: ${argsText}`).copyText).toContain(text);
    const gate = render(
      <I18nProvider>
        <PermissionPromptSection
          itemId="gate"
          payload={{
            sessionId: "s",
            toolCall: {
              title: `Run: ${title}`,
              toolCallId: "c",
              content: [{ content: { text: `Arguments: ${argsText}` } }],
            },
            options: [],
          }}
          onResolved={vi.fn()}
        />
      </I18nProvider>,
    );
    expect(
      gate.container.querySelector(".permission-preview"),
    ).toHaveTextContent(text);
  },
);

test("swarm mixed dispatch approval shows every target and full code without duplicating payloads in the transcript", () => {
  const code = "return '" + "x".repeat(500) + "END_CODE';";
  const prompt = "PRIVATE_PROMPT_".repeat(50) + "END_PROMPT";
  const args = {
    join: "join:2",
    tasks: [
      { node: "child/worker", code, timeout_seconds: 30 },
      { node: "other", prompt, session_id: "sess_1" },
    ],
    background: true,
    notify_on_finish: false,
  };
  for (const locale of UI_LOCALE_IDS) {
    setLocale(locale);
    const text = JSON.stringify(args);
    const preview = approval("swarm_dispatch", `Arguments: ${text}`);
    expect(preview.copyText).toContain(code);
    expect(preview.copyText).toContain(prompt);
    expect(preview.copyText).toContain("join:2");
    expect(preview.copyText).toContain("child/worker");
    expect(preview.copyText).toContain("timeout_seconds");
    const gate = render(
      <I18nProvider>
        <PermissionPromptSection
          itemId="gate"
          payload={{
            sessionId: "s",
            toolCall: {
              title: "Run: swarm_dispatch",
              toolCallId: "c",
              content: [{ content: { text: `Arguments: ${text}` } }],
            },
            options: [],
          }}
          onResolved={vi.fn()}
        />
      </I18nProvider>,
    );
    expect(
      gate.container.querySelector(".permission-preview"),
    ).toHaveTextContent(code);
    const transcript = call(
      "swarm_dispatch",
      args,
      JSON.stringify({
        results: [
          { node: "child/worker", text: '{"value":42}' },
          { node: "other", error: "failed", task_id: "bg_1" },
        ],
      }),
    );
    expect(transcript).toHaveTextContent("join:2");
    expect(transcript).toHaveTextContent("child/worker");
    expect(transcript).toHaveTextContent("42");
    expect(transcript).toHaveTextContent("bg_1");
    expect(transcript).not.toHaveTextContent("END_CODE");
    expect(transcript).not.toHaveTextContent("END_PROMPT");
    cleanup();
  }
});

test("swarm approval does not mask case-variant dispatch targets or code", () => {
  const args = {
    JOIN: "parent",
    TASKS: [{ NODE: "child/worker", CODE: "return 123" }],
  };
  const text = JSON.stringify(args);
  const preview = approval("swarm_dispatch", `Arguments: ${text}`);
  expect(preview.copyText).toContain("parent");
  expect(preview.copyText).toContain("child/worker");
  expect(preview.copyText).toContain("return 123");
});

test("dispatch uses one peer row per assignment and decodes script strings only", () => {
  const quoted = JSON.stringify("1: build passed\n2: ready\n");
  const root = call(
    "swarm_dispatch",
    {
      tasks: [
        { node: "worker2", code: "PRIVATE_CODE", timeout_seconds: 10 },
        { node: "worker2", prompt: "PRIVATE_PROMPT" },
        { node: "east", prompt: "PRIVATE_PROMPT" },
      ],
    },
    JSON.stringify({
      results: [
        { node: "worker2", text: quoted },
        { node: "worker2", text: quoted, session_id: "sess_test" },
        { node: "east", error: "Not available" },
      ],
    }),
  );
  const card = within(root).getByTestId("structured-tool-card");
  const rows = card.querySelectorAll(".peer-row");
  expect(rows).toHaveLength(3);
  expect(
    rows[0]!.querySelector(".peer-identity .bgtask-tag"),
  ).toHaveTextContent("worker2");
  expect(rows[0]!.querySelector(".structured-tool-text")?.textContent).toBe(
    "1: build passed\n2: ready\n",
  );
  expect(rows[0]).toHaveTextContent("10");
  expect(rows[1]!.querySelector(".structured-tool-text")?.textContent).toBe(
    quoted,
  );
  expect(rows[1]).toHaveTextContent("sess_test");
  expect(rows[2]!.querySelector(".structured-tool-warning")).toHaveTextContent(
    "Not available",
  );
  expect(card.textContent?.match(/worker2/g)).toHaveLength(2);
  expect(card).not.toHaveTextContent(/PRIVATE|timeout_seconds|session_id/);
});

test("swarm inbox uses the peer layout and keeps messages literal", () => {
  const message = "[see note](https://example.test/)\n<b>hello</b>";
  const root = call(
    "swarm_inbox",
    {},
    JSON.stringify({ untrusted: true, messages: [{ from: "east", message }] }),
  );
  const row = root.querySelector(".peer-row")!;
  expect(row.querySelector(".peer-identity")).toHaveTextContent("east");
  expect(row.querySelector(".structured-tool-text")?.textContent).toBe(message);
  expect(row.querySelector("a,b")).toBeNull();
});

test("swarm peers retain nested routes", () => {
  const root = call(
    "swarm_peers",
    {},
    JSON.stringify({
      joins: [
        { join: "join:1", peers: [{ name: "child/worker", kind: "agent" }] },
      ],
    }),
  );
  expect(root).toHaveTextContent("child/worker");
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
