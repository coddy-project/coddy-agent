/**
 * Contract: a Markdown table keeps its width and scrolls inside its own frame;
 * where the chat scrollport leaves free room beside the reading column, the
 * frame widens symmetrically into that room by the measured `--md-table-room`.
 *
 * The expansion is a measurement (MarkdownTable.tsx reads the column and the
 * chat scrollport), never a viewport width or a new width query; jsdom lays
 * nothing out, so the rules are pinned here and the live geometry is measured
 * by scripts/transcript-window-check.mjs.
 */
import { describe, expect, test } from "vitest";
import { stylesSource } from "../../stylesSource";

const css = stylesSource().replace(/\/\*[\s\S]*?\*\//g, "");

/** Declarations of every rule whose selector list names the selector. */
function blocks(selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const out: string[] = [];
  for (const m of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (new RegExp(`(?:^|[,\\s])${escaped}(?:$|[,\\s:])`).test(m[1]!)) {
      out.push(m[2]!);
    }
  }
  return out;
}

function decl(body: string, prop: string): string | undefined {
  const values = [
    ...body.matchAll(new RegExp(`(?:^|[;{\\s])${prop}\\s*:\\s*([^;]+)`, "g")),
  ].map((m) => (m[1] ?? "").trim());
  return values[values.length - 1];
}

describe("a Markdown table keeps its frame and scrolls inside it", () => {
  test("the collapsed frame holds the column and scrolls sideways", () => {
    // The collapsed rule alone, not the expanded one that overrides its caps.
    const frame = css.match(/(?:^|\})\s*\.md-table-scroll\s*\{([^}]*)\}/)![1]!;
    expect(decl(frame, "max-width")).toBe("100%");
    expect(decl(frame, "overflow-x")).toBe("auto");
    expect(decl(frame, "overflow-y")).toBe("hidden");
  });

  test("the table is as wide as its content and at least the frame", () => {
    // The collapsed rule alone, not the expanded one that overrides its width.
    const table = css.match(
      /(?:^|\})\s*\.md-table-scroll\s+table\s*\{([^}]*)\}/,
    )![1]!;
    expect(decl(table, "width")).toBe("max-content");
    expect(decl(table, "min-width")).toBe("100%");
  });

  test("an expanded table reads at the frame's width so its long cells wrap", () => {
    // max-content held a table with a long cell wider than the expanded frame,
    // and the text ran off the frame's right edge (a two-column table of
    // sentences stayed 1293px wide inside a 1168px frame at 1280px).
    const expanded = css.match(
      /\.md-table\.is-expanded\s+\.md-table-scroll\s+table\s*\{([^}]*)\}/,
    );
    expect(expanded).not.toBeNull();
    expect(decl(expanded![1]!, "width")).toBe("100%");
  });
});

describe("an expanded table widens into the measured room", () => {
  test("the frame takes the room on both sides symmetrically", () => {
    const expanded = css.match(
      /\.md-table\.is-expanded\s+\.md-table-scroll\s*\{([^}]*)\}/,
    );
    expect(expanded).not.toBeNull();
    const body = expanded![1]!;
    expect(decl(body, "width")).toBe(
      "calc(100% + 2 * var(--md-table-room, 0px))",
    );
    expect(decl(body, "max-width")).toBe("none");
    expect(decl(body, "margin-inline")).toBe(
      "calc(-1 * var(--md-table-room, 0px))",
    );
  });

  test("the room is measured, never the viewport and never a width query", () => {
    const tableRules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)]
      .filter((m) => m[1]!.includes(".md-table"))
      .map((m) => m[1]! + m[2]!)
      .join(";");
    expect(tableRules).toContain("var(--md-table-room");
    expect(tableRules).not.toMatch(/\d\s*vw\b/);
    for (const media of css.matchAll(
      /@media[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g,
    )) {
      expect(media[0]).not.toContain(".md-table");
    }
  });

  test("the wrapper stays inside the column and gives the frame its box", () => {
    const wrapper = blocks(".md-table").join(";");
    expect(decl(wrapper, "max-width")).toBe("100%");
    expect(decl(wrapper, "min-width")).toBe("0");
  });
});

describe("the table action uses the chat's floating controls", () => {
  test("the icon sits in the margin without adding a toolbar row", () => {
    const host = blocks(".md-table-action.rail-tip-host").join(";");
    expect(decl(host, "position")).toBe("absolute");
    expect(decl(host, "left")).toContain("--md-table-room");
    expect(css).not.toContain(".md-table-head");
  });

  test("the button uses theme colors and has a visible keyboard focus", () => {
    const button = blocks(".md-table-expand").join(";");
    expect(decl(button, "border-radius")).toBe("50%");
    expect(decl(button, "background")).toContain("var(--coddy-glass-panel-bg)");
    const focus = blocks(".md-table-expand:focus-visible").join(";");
    expect(decl(focus, "outline")).toContain("var(--accent)");
  });
});
