import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Markdown } from "./Markdown";

const svg = '<svg viewBox="0 0 40 20"><circle cx="10" cy="10" r="5"/></svg>';

afterEach(cleanup);

test("renders the picture and the formula after a missing SVG fence closer", async () => {
  const text =
    "```svg\n" + svg + "\n\nResult:\n\n$$\n\\boxed{\\frac{31}{50}=0.62}\n$$";
  const { container } = render(<Markdown text={text} />);
  expect(container.querySelector("p")?.textContent).toBe("Result:");
  await waitFor(() => {
    expect(container.querySelector(".md-figure-picture img")).toBeTruthy();
    expect(container.querySelector(".katex-display .mfrac")).toBeTruthy();
  });
});

test("recovers prose without math after a longer tilde fence", () => {
  const { container } = render(
    <Markdown text={`~~~~SVG\r\n${svg}\r\n\r\n**Result**`} />,
  );
  expect(container.querySelector("strong")?.textContent).toBe("Result");
});

test.each([
  "```svg\n" + svg + "\n\n**Result**\n```",
  "```xml\n" + svg + "\n\n**Result**",
  "```svg\n<svg>\n" + svg + "\n\n**Result**",
  "````md\n```svg\n" + svg + "\n\n**Result**\n````",
])("leaves literal or incomplete examples alone: %s", (text) => {
  const { container } = render(<Markdown text={text} />);
  expect(container.querySelector("strong")).toBeNull();
});

test.each([
  "```svg\n<svg><!-- </svg>\nexample\n--></svg>\n\n**Result**",
  '  ```svg\n  <?xml version="1.0"?>\n  ' + svg + "\n\n**Result**",
  "```svg\n" + svg + "\n\n**Result**\n```python",
])("recovers the paragraph after a complete document: %s", (text) => {
  const { container } = render(<Markdown text={text} />);
  expect(container.querySelector("strong")?.textContent).toBe("Result");
});
