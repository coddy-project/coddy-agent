import React from "react";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { I18nProvider } from "../i18n/I18nProvider";
import { setLocale } from "../i18n/i18n";
import { AssistantMessage } from "./AssistantMessage";
import { UserMessage } from "./UserMessage";

afterEach(() => {
  cleanup();
  setLocale("en");
});

function expectMessageHeading(article: HTMLElement, name: string) {
  const heading = within(article).getByRole("heading", { level: 6, name });
  expect(heading.tagName).toBe("H6");
  expect(article.firstElementChild).toBe(heading);
  expect(heading).toHaveClass("sr-only");
  expect(heading).not.toHaveAttribute("tabindex");
  return heading;
}

test.each([
  ["en", "Your message", "Agent reply"],
  ["ru", "Ваше сообщение", "Ответ агента"],
])(
  "messages start with localized headings, keep named articles and preserve Markdown levels in %s",
  (locale, prompt, reply) => {
    setLocale(locale);
    render(
      <I18nProvider>
        <UserMessage content="Explain the result" />
        <AssistantMessage
          content={"Here is the result.\n\n# Result\n\n## Details"}
        />
      </I18nProvider>,
    );

    const user = screen.getByRole("article", { name: prompt });
    const assistant = screen.getByRole("article", { name: reply });
    expectMessageHeading(user, prompt);
    expectMessageHeading(assistant, reply);
    expect(user).toHaveTextContent("Explain the result");
    expect(assistant).toHaveTextContent("Here is the result.");
    expect(
      screen
        .getAllByRole("heading")
        .map((heading) => [heading.tagName, heading.textContent]),
    ).toEqual([
      ["H6", prompt],
      ["H6", reply],
      ["H1", "Result"],
      ["H2", "Details"],
    ]);
  },
);

test("each article references its own heading when message roles repeat", () => {
  render(
    <>
      <UserMessage content="First prompt" />
      <AssistantMessage content="First reply" />
      <UserMessage content="Second prompt" />
      <AssistantMessage content="Second reply" />
    </>,
  );

  const ids = ["Your message", "Agent reply"].flatMap((name) => {
    const articles = screen.getAllByRole("article", { name });
    expect(articles).toHaveLength(2);
    return articles.map((article) => {
      const heading = expectMessageHeading(article, name);
      expect(heading.id).not.toBe("");
      expect(article).toHaveAttribute("aria-labelledby", heading.id);
      expect(document.getElementById(heading.id)).toBe(heading);
      return heading.id;
    });
  });
  expect(new Set(ids).size).toBe(4);
});

test("attachment-only messages retain their headings and named articles", () => {
  render(
    <>
      <UserMessage
        content=""
        files={[{ name: "input.txt", mimeType: "text/plain" }]}
      />
      <AssistantMessage
        content=""
        files={[
          {
            name: "result.png",
            mimeType: "image/png",
            url: "/coddy/sessions/s/assets/result.png",
          },
        ]}
      />
    </>,
  );

  expect(screen.queryByTestId("user-message-body")).not.toBeInTheDocument();
  const user = screen.getByRole("article", { name: "Your message" });
  const assistant = screen.getByRole("article", { name: "Agent reply" });
  expectMessageHeading(user, "Your message");
  expectMessageHeading(assistant, "Agent reply");
  expect(user).toHaveTextContent("input.txt");
  expect(assistant).toContainElement(
    screen.getByRole("button", { name: "Open generated image result.png" }),
  );
  expect(screen.getAllByRole("heading")).toHaveLength(2);
});

test("reply article keeps its identity as Markdown streams and completes", () => {
  const { rerender } = render(
    <AssistantMessage content="A partial reply" streaming />,
  );
  const article = screen.getByRole("article", { name: "Agent reply" });
  const heading = expectMessageHeading(article, "Agent reply");
  expect(article).toHaveTextContent("A partial reply");
  const content =
    "A partial reply, now with headings.\n\n# Title\n\n## Section\n\n### Detail\n\n#### Item\n\n##### Note\n\n###### Example";

  for (const streaming of [true, false]) {
    rerender(<AssistantMessage content={content} streaming={streaming} />);
    expect(screen.getByRole("article", { name: "Agent reply" })).toBe(article);
    expect(expectMessageHeading(article, "Agent reply")).toBe(heading);
    expect(
      screen.getAllByRole("heading").map((el) => [el.tagName, el.textContent]),
    ).toEqual([
      ["H6", "Agent reply"],
      ["H1", "Title"],
      ["H2", "Section"],
      ["H3", "Detail"],
      ["H4", "Item"],
      ["H5", "Note"],
      ["H6", "Example"],
    ]);
  }
});
