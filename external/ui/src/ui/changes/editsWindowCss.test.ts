import { expect, test } from "vitest";
import { stylesPartial, stylesSource } from "../../stylesSource";

const css = stylesSource();

function rule(selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const m = new RegExp(`^${escaped}\\s*\\{([^}]+)\\}`, "m").exec(css);
  expect(m, selector).not.toBeNull();
  return m![1]!;
}

// The mobile layout gives the subtitle 40% of the width: the folder's name takes the
// ellipsis and git's count under the title stays whole.
test("on a narrow head the folder gives way and git's count stays whole", () => {
  expect(rule(".edits-window .files-subtitle")).toMatch(/display:\s*flex/);
  const folder = rule(".edits-folder");
  expect(folder).toMatch(/min-width:\s*0/);
  expect(folder).toMatch(/text-overflow:\s*ellipsis/);
  expect(folder).toMatch(/overflow:\s*hidden/);
  expect(rule(".edits-totals")).toMatch(/flex:\s*none/);
});

test("rich previews and their controls collapse into one column on mobile", () => {
  const css = stylesPartial("screens/edits");
  expect(css).toContain(".dv-rich-version--before");
  expect(css).toContain(".dv-rich-version--after");
  expect(css).toMatch(
    /\.dv-rich\s*\{[^}]*grid-template-columns:\s*minmax\(0, 1fr\)/,
  );
  expect(css).toContain("grid-column: 1 / -1;");
  expect(css).toContain(".dv-file-actions");
});

test("Markdown rich preview has no colored frame", () => {
  expect(rule(".dv-rich--markdown .dv-rich-version")).toMatch(/border:\s*0/);
});

test("images scale down to a bounded height without distortion", () => {
  const body = rule(".dv-rich--image img");
  expect(body).toMatch(/width:\s*auto/);
  expect(body).toMatch(/height:\s*auto/);
  expect(body).toMatch(/max-width:\s*100%/);
  expect(body).toMatch(/max-height:\s*320px/);
});

test("image version labels use the colour of their image frame", () => {
  expect(rule(".dv-rich-version figcaption")).toMatch(/text-align:\s*center/);
  expect(rule(".dv-rich-version--before figcaption")).toMatch(
    /color:\s*var\(--coddy-danger\)/,
  );
  expect(rule(".dv-rich-version--after figcaption")).toMatch(
    /color:\s*var\(--coddy-todo-completed\)/,
  );
});

test("the image frame hugs the displayed image and stays centered", () => {
  const body = rule(".dv-image-frame");
  expect(body).toMatch(/width:\s*fit-content/);
  expect(body).toMatch(/max-width:\s*100%/);
  expect(body).toMatch(/margin:\s*0 auto/);
});

test("the file title does not push the copy button towards the centre", () => {
  expect(rule(".dv-file-title")).toMatch(/flex:\s*0 1 auto/);
  expect(rule(".dv-file-head-spacer")).toMatch(/flex:\s*1 1 auto/);
  expect(rule(".dv-file.is-active")).toMatch(/border-color:\s*var\(--accent\)/);
});

test("mobile layout hides the long Viewed word but keeps the counts", () => {
  const partial = stylesPartial("screens/edits");
  expect(partial).toMatch(
    /@media \(max-width: 1199px\)[\s\S]*\.edits-viewed-summary-label\s*\{[^}]*display:\s*none/,
  );
});

test("the Viewed progress ring turns green when every file is viewed", () => {
  expect(rule(".edits-viewed-summary.is-complete .edits-viewed-value")).toMatch(
    /stroke:\s*var\(--coddy-todo-completed\)/,
  );
});

// Copy and discard stay in sight on every file: nothing hides them until the
// pointer comes, on a desktop or a touch screen.
test("a file's actions are never hidden until hovered", () => {
  expect(css).not.toMatch(/\.dv-file-actions\s*\{[^}]*opacity:\s*0/);
  expect(css).not.toContain(".dv-file-head:hover .dv-file-actions");
});

/** The four sides of a `padding` shorthand, in pixels. */
function padding(block: string): number[] {
  const values = /padding:\s*([^;]+);/
    .exec(block)![1]!
    .trim()
    .split(/\s+/)
    .map((v) => parseFloat(v));
  const [top, right = top, bottom = top, left = right] = values as [
    number,
    number?,
    number?,
    number?,
  ];
  return [top, right, bottom, left];
}

// The diffs keep from the edges of their column what the tree's column keeps
// (the filter's 10px), and the files stand 10px apart.
test("the diffs keep the tree's distance from the edges of their column", () => {
  const filter = padding(rule(".files-filter"));
  const diffs = padding(rule(".dv-scroll"));
  expect(diffs[0]).toBe(filter[0]);
  expect(diffs[1]).toBe(filter[1]);
  expect(diffs[3]).toBe(filter[3]);
  expect(rule(".dv-file")).toMatch(/margin-bottom:\s*10px/);
});

// A file's head, with the card's border above it and its own line under it,
// is as tall as the filter beside it: the card starts where the filter does
// and the line under the head is level with the filter's bottom edge.
test("a file's head is as tall as the filter", () => {
  const input = /height:\s*([\d.]+)px/.exec(rule(".files-filter input"))![1]!;
  const head = rule(".dv-file-head");
  expect(head).toMatch(/gap:\s*4px/);
  expect(head).toMatch(/box-sizing:\s*border-box/);
  const height = parseFloat(
    /(?:^|[;\s])min-height:\s*([\d.]+)px/.exec(head)![1]!,
  );
  expect(rule(".dv-file")).toMatch(/border:\s*1px/);
  // The card's top border, then the head with its 1px line.
  expect(1 + height).toBe(parseFloat(input));
});

// A number cell is as wide as the widest number of its file, never as its own:
// sized by its content, the blank cell of a removal or an addition and a row
// of shorter numbers started their code left of the context around them.
test("a line number cell takes its width from the file, not from its number", () => {
  const num = rule(".dv-num");
  expect(num).toMatch(
    /(?:^|[;\s])width:\s*calc\(var\(--dv-num-digits\)\s*\*\s*1ch\)/,
  );
  // The width names the digits alone; the padding goes around them.
  expect(num).toMatch(/box-sizing:\s*content-box/);
  expect(num).not.toMatch(/min-width/);
  expect(num).toMatch(/flex:\s*0 0 auto/);
});
