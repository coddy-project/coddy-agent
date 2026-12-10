import { visit } from "unist-util-visit";
import { MAX_LINE_LENGTH } from "../changes/highlightLine";

interface HastText {
  type: "text";
  value: string;
}

interface HastElement {
  type: "element";
  tagName: string;
  properties?: { className?: unknown };
  children?: HastNode[];
}

type HastNode =
  | HastText
  | HastElement
  | { type: string; children?: HastNode[] };

function textOf(node: HastNode): string {
  if (node.type === "text") {
    return (node as HastText).value;
  }
  const children = (node as HastElement).children;
  if (!Array.isArray(children)) {
    return "";
  }
  return children.map(textOf).join("");
}

/**
 * Leaves a fenced code block plain when one of its lines is longer than
 * MAX_LINE_LENGTH. rehype-highlight colours only blocks whose class carries a
 * language (`detect` is off), so dropping the language class is enough to keep
 * the text as it is. A minified JSON or a generated one-line file inside a
 * fence can otherwise hold the grammar - and with it the whole view - for
 * seconds; the edits window hits this through its rich Markdown preview, where
 * the line cap of the line-addressed diff does not apply.
 */
export function rehypePlainLongLines() {
  return (tree: HastNode) => {
    visit(
      tree as never,
      "element",
      (node: {
        tagName?: string;
        properties?: { className?: unknown };
        children?: HastNode[];
      }) => {
        if (node.tagName !== "code") {
          return;
        }
        const className = node.properties?.className;
        if (!Array.isArray(className) || className.length === 0) {
          return;
        }
        const hasLongLine = textOf(node as HastNode)
          .split("\n")
          .some((line) => line.length > MAX_LINE_LENGTH);
        if (!hasLongLine) {
          return;
        }
        node.properties!.className = className.filter(
          (name) => !String(name).startsWith("language-"),
        );
      },
    );
  };
}
