import React from "react";
import { expect, test, afterEach } from "vitest";
import { cleanup, render } from "@testing-library/react";
import { Markdown } from "./Markdown";

afterEach(cleanup);

test("a fenced block with an overlong line stays plain when asked", () => {
  const longLine = `{"key":"${"x".repeat(5000)}"}`;
  const text = "```json\n" + longLine + "\n```\n";
  const { container } = render(<Markdown text={text} plainLongCodeLines />);
  const code = container.querySelector("pre code");
  expect(code).toBeTruthy();
  expect(code!.textContent).toContain('{"key":"');
  expect(container.querySelector("[class*='hljs-']")).toBeNull();
});

test("a fenced block with an overlong line is still coloured by default", () => {
  const longLine = `{"key":"${"x".repeat(5000)}"}`;
  const text = "```json\n" + longLine + "\n```\n";
  const { container } = render(<Markdown text={text} />);
  // The chat keeps its existing behaviour: the grammar colours the block.
  expect(container.querySelector("[class*='hljs-']")).toBeTruthy();
});

test("ordinary fenced code is still coloured with the plain-long-lines cap", () => {
  const text = "```json\n" + JSON.stringify({ key: "value" }) + "\n```\n";
  const { container } = render(<Markdown text={text} plainLongCodeLines />);
  expect(container.querySelector("[class*='hljs-']")).toBeTruthy();
});

test("a multi-line block with only short lines is coloured with the cap", () => {
  const text = '```json\n{\n  "key": "value"\n}\n```\n';
  const { container } = render(<Markdown text={text} plainLongCodeLines />);
  expect(container.querySelector("[class*='hljs-']")).toBeTruthy();
});
