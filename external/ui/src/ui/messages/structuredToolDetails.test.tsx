import { afterEach, expect, test } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { StructuredToolCard } from "./StructuredToolCard";
import { setLocale } from "../i18n/i18n";
import { toolDisplayName } from "./toolDisplayName";

afterEach(() => {
  cleanup();
  setLocale("en");
});

function card(name: string, args: object, resultText = "") {
  render(
    <StructuredToolCard
      name={name}
      status="completed"
      argsText={JSON.stringify(args)}
      resultText={resultText}
    />,
  );
  return screen.getByTestId("structured-tool-card");
}

function headingText(el: HTMLElement): string {
  return (
    el.querySelector(".permission-preview-location")?.textContent?.trim() ?? ""
  );
}

function fieldLabels(el: HTMLElement): string[] {
  return Array.from(el.querySelectorAll(".scheduler-tool-field dt")).map(
    (dt) => dt.textContent?.trim() ?? "",
  );
}

// The pin of a read page keeps the file as the heading, but a grep pin and a
// command pin have no path at all: the heading has to say what was pinned.
test("keep_result names what it pins even without a path", () => {
  let el = card("keep_result", { command_id: "run_abc123" }, "pinned");
  expect(headingText(el)).not.toBe("");
  expect(headingText(el)).toContain("run_abc123");
  cleanup();

  el = card("keep_result", { pattern: "err timeout", path: "src" }, "pinned");
  expect(headingText(el)).toContain("err timeout");
  // The qualifier stays readable in the fields.
  expect(el.textContent).toContain("src");
  cleanup();

  el = card("keep_result", { path: "docs/a.md", offset: 10, limit: 5 });
  expect(headingText(el)).toContain("docs/a.md");
  expect(el.textContent).toContain("10");
  expect(el.textContent).toContain("5");
});

// Argument rows are labeled for a reader, not copied out of the JSON the model
// wrote: no raw snake_case key ends up in a label cell.
test("argument fields of built-in cards never show raw snake_case keys", () => {
  let el = card("keep_result", { command_id: "run_abc123" }, "pinned");
  for (const label of fieldLabels(el)) {
    expect(label).not.toBe("");
    expect(label).not.toContain("_");
    expect(label).not.toBe("command_id");
  }
  cleanup();

  el = card(
    "compact_context",
    { instructions: "keep the file list", model: "fast/model" },
    "compacting",
  );
  const labels = fieldLabels(el);
  expect(labels.length).toBe(2);
  for (const label of labels) {
    expect(label).not.toBe("");
    expect(label).not.toContain("_");
  }
  cleanup();

  // session_describe with an answer the filing view does not parse falls back
  // to the arguments, and those are labeled too.
  el = card(
    "session_describe",
    { add_tags: ["release"], remove_tags: ["wip"] },
    "",
  );
  for (const label of fieldLabels(el)) {
    expect(label).not.toBe("");
    expect(label).not.toContain("_");
    expect(label).not.toBe("add_tags");
    expect(label).not.toBe("remove_tags");
  }
});

// The labeling stops at the arguments: the keys of a result are the server's
// own data and stay exactly as sent.
test("result fields keep the server's own keys", () => {
  const el = card(
    "github__get_issue",
    { owner: "coddy-project", issue_number: 353 },
    '{"user_name":"hijera","number":353}',
  );
  expect(
    within(el).getByText("user_name", { selector: "dt" }),
  ).toBeInTheDocument();
});

test("MCP arguments keep the server's own names even when they match built-in fields", () => {
  const el = card("fs__write_file", { path: "a.txt", content: "x" }, "{}");
  expect(fieldLabels(el)).toEqual(["path", "content"]);
});

// config_revert and its kin are often called with no path at all, so the card
// cannot name one: the heading falls back to what the call does rather than a
// bare "Configuration".
test("a config call without a path names the action in its heading", () => {
  const el = card("config_revert", {}, "discarded 2 staged command(s)");
  expect(headingText(el)).not.toBe("");
  expect(headingText(el)).toBe(toolDisplayName("config_revert"));
});

// Listing the root of the memory notes passes no path, and the heading still
// says what the card is.
test("a memory listing of the root has a heading", () => {
  const el = card("coddy_memory_list", {}, "");
  expect(headingText(el)).not.toBe("");
  cleanup();
  const withPath = card("coddy_memory_list", { path: "global:notes" }, "");
  expect(headingText(withPath)).toContain("global:notes");
});

test("git tool keeps network destination and arguments out of its heading", () => {
  const args = {
    action: "push",
    branch: "topic",
    url: "https://example.test/repo",
    message: "private message",
    staged: false,
    limit: 3,
  };
  const el = card("git_tool", args, "done");
  expect(headingText(el)).toContain("push");
  expect(headingText(el)).toContain("topic");
  expect(headingText(el)).not.toContain(args.url);
  expect(headingText(el)).not.toContain(args.message);
  expect(el.textContent).toContain(args.url);
  expect(el.textContent).toContain(args.message);
  expect(el.textContent).toContain("false");
  expect(el.textContent).toContain("3");
});

test("git tool localizes actions and shows paths and revision", () => {
  setLocale("ru");
  const el = card("git_tool", {
    action: "add",
    paths: ["src/a.ts", "src/b.ts"],
    revision: "HEAD",
  });
  expect(headingText(el)).toContain("добавление");
  expect(el.textContent).toContain("src/a.ts");
  expect(el.textContent).toContain("src/b.ts");
  expect(el.textContent).toContain("HEAD");
});

test("git tool preserves patch lines and indentation", () => {
  const patch = "@@ -1 +1 @@\n-  old\n+  new";
  const el = card("git_tool", { action: "diff" }, patch);
  expect(el.querySelector("pre")?.textContent).toBe(patch);
});
