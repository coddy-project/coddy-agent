import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, test } from "vitest";

import {
  PHONE_MAX_WIDTH_PX,
  SHELL_STACK_MAX_WIDTH_PX,
} from "./shellBreakpoint";
import { stylesSource } from "../stylesSource";

// jsdom does no layout, so the phone layout is pinned here by its rules; the
// live check at 360-430px (docs/surfaces/web-ui.md, Phone layout) measures it.

const dir = dirname(fileURLToPath(import.meta.url));
const css = stylesSource();
const indexHtml = readFileSync(join(dir, "../index.html"), "utf8");

type Block = { prelude: string; body: string; children: Block[] };

/** Splits a stylesheet into rules and at-rules by brace matching (comments dropped). */
function parse(src: string): Block[] {
  const text = src.replace(/\/\*[\s\S]*?\*\//g, "");
  const out: Block[] = [];
  let i = 0;
  let start = 0;
  while (i < text.length) {
    const ch = text[i];
    if (ch === ";") {
      start = i + 1;
    } else if (ch === "{") {
      let depth = 1;
      let j = i + 1;
      while (j < text.length && depth > 0) {
        if (text[j] === "{") depth++;
        else if (text[j] === "}") depth--;
        j++;
      }
      const prelude = text.slice(start, i).trim();
      const body = text.slice(i + 1, j - 1);
      out.push({
        prelude,
        body,
        children: prelude.startsWith("@") ? parse(body) : [],
      });
      i = j;
      start = j;
      continue;
    } else if (ch === "}") {
      start = i + 1;
    }
    i++;
  }
  return out;
}

const sheet = parse(css);

function selectorsOf(prelude: string): string[] {
  return prelude.split(",").map((s) => s.replace(/\s+/g, " ").trim());
}

/** Declarations of every rule whose selector list names `selector`, in source order. */
function declarations(blocks: Block[], selector: string): string {
  return blocks
    .filter(
      (b) =>
        !b.prelude.startsWith("@") && selectorsOf(b.prelude).includes(selector),
    )
    .map((b) => b.body)
    .join(";");
}

function mediaBlocks(query: RegExp): Block[] {
  return sheet
    .filter((b) => b.prelude.startsWith("@media") && query.test(b.prelude))
    .flatMap((b) => b.children);
}

const topLevel = sheet.filter((b) => !b.prelude.startsWith("@"));
const phone = mediaBlocks(
  new RegExp(`^@media\\s*\\(max-width:\\s*${PHONE_MAX_WIDTH_PX}px\\)\\s*$`),
);

function expectDecl(body: string, prop: string, value: RegExp) {
  const re = new RegExp(`(?:^|[;{\\s])${prop}\\s*:\\s*([^;]+)`, "g");
  const values = [...body.matchAll(re)].map((m) => (m[1] ?? "").trim());
  expect(values.length, `${prop} is declared`).toBeGreaterThan(0);
  expect(values[values.length - 1]).toMatch(value);
}

describe("the start screen never widens the page", () => {
  test("the hero column is a track that cannot grow past its container", () => {
    expectDecl(
      declarations(topLevel, ".hero"),
      "grid-template-columns",
      /^minmax\(0,\s*1fr\)$/,
    );
  });

  test("the hero composer may shrink below its content's min-content width", () => {
    expectDecl(declarations(topLevel, ".hero-composer"), "min-width", /^0$/);
  });
});

describe("the drawers of the stacked shell", () => {
  test("compact phone drawers line up with the chat title and clear the safe area", () => {
    for (const selector of [
      ".workspace-modal",
      ".files-dock-cluster:not(.is-expanded)",
      ".bgtasks-panel",
      ".docs-dock-cluster",
      ".swarm-dock-cluster",
      ".prompt-history",
      ".sessions.drawer",
      ".scheduler-jobs.drawer",
      ".shell-main > .scheduler-dock-cluster",
      ".settings.drawer",
    ]) {
      const drawer = declarations(
        phone,
        `html:has(.main[data-phone-workspace]) ${selector}`,
      );
      expectDecl(drawer, "top", /^var\(--coddy-mobile-top-inset\)$/);
      for (const side of ["left", "right", "bottom"]) {
        expect(drawer).toContain(
          `${side}: max(var(--coddy-top-rhythm), env(safe-area-inset-${side}, 0px))`,
        );
      }
    }
  });

  // History used to stop 30% of the screen above the foot, to leave backdrop
  // for a tap back to the conversation; beside the Scheduler's dock, which
  // keeps the same four insets as every other drawer, it read as one that did
  // not open all the way. The head's close control and Escape are the ways
  // back from all of them alike.
  test("History, Prompt history, the Scheduler and Settings share one band", () => {
    const css = stylesSource().replace(/\s+/g, " ");
    expect(css).toContain(
      ".sessions.drawer, .scheduler-jobs.drawer, .settings.drawer, .prompt-history { left: max(10px, env(safe-area-inset-left, 0px)); right: max(10px, env(safe-area-inset-right, 0px)); width: auto; top: calc(var(--coddy-mobile-top-inset) + 6px); bottom: max(14px, env(safe-area-inset-bottom, 0px)); }",
    );
    expect(css).not.toContain("bottom: 30dvh");
    // The Scheduler's dock, which the band is measured against.
    expect(css).toContain(
      "bottom: max(14px, env(safe-area-inset-bottom, 0px)); flex-direction: column;",
    );
  });
});

describe("the heading of a group in History", () => {
  test("is a fold target across its whole row, and the plus has a larger box", () => {
    const css = stylesSource().replace(/\s+/g, " ");
    const rule = (selector: string) => {
      const at = css.indexOf(` ${selector} {`);
      expect(at, selector).toBeGreaterThanOrEqual(0);
      return css.slice(at, css.indexOf("}", at));
    };
    const head = rule(".session-group-head");
    expect(head).toContain("flex: 1 1 auto");
    expect(head).not.toContain("margin-right: auto");
    for (const selector of [".session-group-new", ".session-group-new-space"]) {
      const slot = declarations(topLevel, selector);
      expectDecl(slot, "flex", /^0 0 auto$/);
      expectDecl(slot, "width", /^34px$/);
      expectDecl(slot, "height", /^32px$/);
    }
  });

  test("a session's title reads a little stronger than the text around it", () => {
    const css = stylesSource().replace(/\s+/g, " ");
    expect(css).toMatch(/ \.session-title \{[^}]*color: mix-text\(98%\)/);
  });
});

describe("phone top bar", () => {
  test("the phone workspace keeps an 8px outer rhythm with safe-area insets", () => {
    const workspace = declarations(
      phone,
      "html:has(.main[data-phone-workspace])",
    );
    expectDecl(workspace, "--coddy-top-rhythm", /^8px$/);
    expectDecl(
      declarations(
        phone,
        'html[data-phone-chat-scroll="inner"] .chat-scroll-sticky-head',
      ),
      "padding-bottom",
      /^var\(--coddy-top-rhythm\)$/,
    );
    expectDecl(
      workspace,
      "--coddy-mobile-bar-h",
      /^calc\(64px \+ env\(safe-area-inset-top, 0px\)\)$/,
    );
  });

  test("the brand is what gives way: it may shrink and clips, the icons never slide over it", () => {
    // The narrow rail wraps the brand in a tip host, and that host is the
    // flex item of the bar: both have to be allowed to shrink.
    for (const selector of [".rail-brand-tip-host", ".rail-brand"]) {
      const brand = declarations(phone, selector);
      expectDecl(brand, "flex", /^0 1 auto$/);
      expectDecl(brand, "min-width", /^0$/);
      expectDecl(brand, "overflow", /^hidden$/);
    }
    // It grows, so the icons keep to the right edge, and never shrinks.
    expectDecl(declarations(phone, ".rail-middle"), "flex", /^1 0 auto$/);
  });

  test("the brand takes two lines as in the narrow rail, and the icons pack tighter", () => {
    const text = declarations(phone, ".rail-brand-text");
    expectDecl(text, "display", /^grid$/);
    expectDecl(text, "justify-items", /^center$/);
    expectDecl(text, "gap", /^2px$/);
    expectDecl(declarations(phone, ".rail-brand-title"), "font-size", /^13px$/);
    expectDecl(declarations(phone, ".rail-brand-sub"), "font-size", /^12px$/);
    expectDecl(declarations(phone, ".rail-middle"), "gap", /^4px$/);
    expectDecl(declarations(phone, ".rail-hit-icon"), "width", /^40px$/);
    expectDecl(declarations(phone, ".rail-hit-icon"), "height", /^40px$/);
    expectDecl(declarations(phone, ".rail-hit-link"), "width", /^40px$/);
  });
});

describe("phone composer", () => {
  test("the selector chips are one sideways-scrolling strip beside the send button", () => {
    const tabs = declarations(phone, ".composer-tabs");
    expectDecl(tabs, "flex", /^1 1 auto$/);
    expectDecl(tabs, "min-width", /^0$/);
    expectDecl(tabs, "overflow-x", /^auto$/);
    expectDecl(tabs, "overflow-y", /^hidden$/);
    expectDecl(tabs, "scrollbar-width", /^none$/);
    expectDecl(tabs, "mask-image", /linear-gradient\(to right/);
    expectDecl(
      declarations(phone, ".composer-tabs::-webkit-scrollbar"),
      "display",
      /^none$/,
    );
  });

  test("the send button and the context ring never shrink", () => {
    expectDecl(
      declarations(topLevel, ".composer-bar-actions"),
      "flex-shrink",
      /^0$/,
    );
  });

  test("a long model name ends in an ellipsis instead of widening the strip", () => {
    const llm = declarations(phone, ".composer-tab.mode-llm");
    expectDecl(llm, "overflow", /^hidden$/);
    expectDecl(llm, "text-overflow", /^ellipsis$/);
    expectDecl(llm, "max-width", /\S/);
  });

  // The composer card holds no row of chips: the folder, the branch and the
  // worktree are on the plate over it, so the field starts at the card's top.
  test("the composer has no chip row left to scroll", () => {
    expect(css).not.toContain(".composer-context-row");
    expect(css).not.toContain(".composer-context-scroll");
  });

  // A finger needs a target of its own: on a phone and on any touch screen the
  // picks of the plate are tall (they have no ground at rest, so the plate only
  // grows), and git's count keeps its slim framed look with an invisible hit
  // area 40px tall laid over it.
  test("the plate's picks and git's count are finger-sized on a touch screen or a phone", () => {
    const touch = mediaBlocks(
      new RegExp(
        `^@media\\s*\\(max-width:\\s*${PHONE_MAX_WIDTH_PX}px\\),\\s*\\(any-hover:\\s*none\\)\\s*and\\s*\\(any-pointer:\\s*coarse\\)\\s*$`,
      ),
    );
    for (const sel of [".workspace-bar-pick", ".workspace-bar-check"]) {
      expectDecl(declarations(touch, sel), "min-height", /^(3[4-9]|4\d)px$/);
    }
    const count = declarations(touch, ".workspace-bar-edits");
    expect(count).not.toMatch(/min-height/);
    expectDecl(count, "position", /^relative$/);
    const hit = declarations(touch, ".workspace-bar-edits::after");
    expectDecl(hit, "position", /^absolute$/);
    expectDecl(hit, "height", /^(3[6-9]|4\d)px$/);
  });
});

describe("phone inner chat scroll", () => {
  const scope = 'html[data-phone-chat-scroll="inner"]';

  test("locks the document and bounds the real shell without hiding the rail", () => {
    for (const selector of [scope, `${scope} body`]) {
      const rule = declarations(phone, selector);
      expectDecl(rule, "overflow", /^hidden$/);
      expectDecl(rule, "height", /^100% !important$/);
      expectDecl(rule, "min-height", /^0$/);
    }
    const shell = declarations(phone, `${scope} .shell`);
    expectDecl(
      shell,
      "height",
      /^var\(--coddy-phone-chat-height, 100dvh\) !important$/,
    );
    expectDecl(shell, "min-height", /^0$/);
    expect(shell).not.toMatch(/overflow\s*:\s*hidden/);
    expect(declarations(phone, `${scope} .rail-column`)).toBe("");
  });

  test("gives the actual app flex chain a shrinkable transcript", () => {
    for (const selector of [
      ".shell-main",
      ".shell-main > .main:not(.is-empty)",
      ".chat-stack",
    ]) {
      expectDecl(
        declarations(phone, `${scope} ${selector}`),
        "min-height",
        /^0$/,
      );
    }
    const messages = declarations(phone, `${scope} #messages.chat-scroll`);
    expectDecl(messages, "flex", /^1 1 0$/);
    expectDecl(messages, "overflow-x", /^hidden !important$/);
    expectDecl(messages, "overflow-y", /^auto !important$/);
    expectDecl(messages, "overscroll-behavior-y", /^contain$/);
    expectDecl(messages, "padding-bottom", /^0$/);
    expectDecl(
      declarations(phone, `${scope} .chat-scroll-sticky-head`),
      "top",
      /^0$/,
    );
    expectDecl(
      declarations(phone, `${scope} .chat-scroll-tail`),
      "height",
      /^0$/,
    );
  });

  test("keeps the dock in flow without clipping its controls or doubling padding", () => {
    const main = declarations(
      phone,
      `${scope} .shell-main > .main:not(.is-empty)`,
    );
    expectDecl(main, "padding-bottom", /^0$/);
    const bottom = declarations(phone, `${scope} .chat-bottom`);
    expectDecl(bottom, "position", /^static$/);
    expectDecl(bottom, "flex", /^none$/);
    expectDecl(bottom, "padding-inline", /^0$/);
    expectDecl(
      bottom,
      "padding-bottom",
      /^max\(8px, env\(safe-area-inset-bottom, 0px\)\)$/,
    );
    expect(bottom).not.toMatch(/overflow\s*:\s*hidden/);
  });

  // In flow the dock leans on the card wrapper's top room for its gap to the
  // transcript's last row. A usage banner zeroes that room, so without a rule
  // of its own the row - the task plan card in the report - sat flush on the
  // notice while the notice kept the stack's one gap to the composer under it.
  // The notice gets the same one gap over itself, so the row stands off it
  // exactly as far as the composer does.
  test("keeps the stack's one gap over a usage banner", () => {
    const bottom = declarations(
      phone,
      `${scope} .chat-bottom:has(> .chat-bottom-inner > .usage-banner)`,
    );
    expectDecl(bottom, "padding-top", /^var\(--coddy-composer-stack-gap\)$/);
  });
});

describe("phone settings", () => {
  test("a section tile spells its whole name: the title wraps to two lines instead of an ellipsis", () => {
    // A phone has no hover, so the title tooltip behind a cut name is out of
    // reach; Logical models, Context compaction and Tools and permissions were
    // cut at 360px.
    const title = declarations(phone, ".settings-tile-title");
    expectDecl(title, "white-space", /^normal$/);
    expectDecl(title, "-webkit-line-clamp", /^2$/);
    expectDecl(title, "display", /^-webkit-box$/);
    expectDecl(title, "overflow-wrap", /^anywhere$/);
    // A clamp paints past its last line without it; the phone rule does not
    // lean on the ellipsis rule it overrides to keep it.
    expectDecl(title, "overflow", /^hidden$/);
  });

  test("an MCP server row puts its controls under the name instead of squeezing it", () => {
    // Four 40px controls beside the name left it 35px at 390px and broke
    // project-search in two. On a phone the name and its command line take
    // the first line of the row, and the controls wrap to the row's end below.
    const head = declarations(phone, ".mcp-list-item-head");
    expectDecl(head, "flex-wrap", /^wrap$/);
    expectDecl(head, "justify-content", /^flex-end$/);
    expectDecl(
      declarations(phone, ".mcp-list-item-text"),
      "flex-basis",
      /^calc\(100% - var\(--mcp-row-inset\)\)$/,
    );
  });

  test("a map row puts the value under the name instead of squeezing both", () => {
    // Side by side the name of a default header was 82px at 390px and
    // User-Agent read "User-Ag". On a phone the pair stacks, and the pairs
    // stand further apart than the two fields of one pair.
    expectDecl(
      declarations(topLevel, ".settings-map-entry"),
      "grid-template-columns",
      /^minmax\(0,\s*2fr\) minmax\(0,\s*3fr\)$/,
    );
    expectDecl(
      declarations(phone, ".settings-map-entry"),
      "grid-template-columns",
      /^minmax\(0,\s*1fr\)$/,
    );
    expectDecl(declarations(phone, ".settings-map"), "gap", /^16px$/);
  });
});

describe("text fields do not make iOS Safari zoom", () => {
  const touchOrPhone = mediaBlocks(
    new RegExp(
      `^@media\\s*\\(max-width:\\s*${PHONE_MAX_WIDTH_PX}px\\),\\s*\\(any-hover:\\s*none\\)\\s*and\\s*\\(any-pointer:\\s*coarse\\)\\s*$`,
    ),
  );

  test("the composer and its highlight mirror are 16px together", () => {
    expectDecl(
      declarations(touchOrPhone, "textarea#composer"),
      "font-size",
      /^16px$/,
    );
    expectDecl(
      declarations(touchOrPhone, ".composer-mirror-inner"),
      "font-size",
      /^16px$/,
    );
  });

  test("every other text field is at least 16px", () => {
    const fields = touchOrPhone.filter(
      (b) => /(^|,)\s*input:not\(/.test(b.prelude) && /select/.test(b.prelude),
    );
    expect(fields.length).toBeGreaterThan(0);
    expectDecl(
      fields.map((b) => b.body).join(";"),
      "font-size",
      /^max\(16px,\s*1em\)$/,
    );
  });
});

test("Android resizes the layout for the on-screen keyboard, so the docked composer stays above it", () => {
  const meta = indexHtml.match(/<meta\s+name="viewport"\s+content="([^"]+)"/);
  expect(meta).not.toBeNull();
  expect(meta![1]).toMatch(/width=device-width/);
  expect(meta![1]).toMatch(/interactive-widget=resizes-content/);
});

// The alert about an environment that does not answer is fixed at the top of
// the page. On the stacked shell the rail is a top bar fixed there too, above
// it, so the alert sat behind the bar and only its button showed (issue #401).
describe("the environment banner on the stacked shell", () => {
  const stacked = mediaBlocks(
    new RegExp(
      `^@media\\s*\\(max-width:\\s*${SHELL_STACK_MAX_WIDTH_PX}px\\)\\s*$`,
    ),
  );

  test("hangs under the top bar rather than behind it", () => {
    expectDecl(
      declarations(stacked, ".env-health-banner"),
      "top",
      /^var\(--coddy-mobile-bar-h\)$/,
    );
  });

  test("moves everything the top inset places down by its own height", () => {
    // On :root, so a dialog portalled into <body> (the folder browser) is
    // placed by the same inset as the drawers inside .shell.
    expectDecl(
      declarations(stacked, ":root"),
      "--coddy-mobile-top-inset",
      /var\(--coddy-mobile-bar-h\)\s*\+\s*var\(--coddy-env-banner-h,\s*0px\)/,
    );
    expectDecl(
      declarations(stacked, ":root"),
      "--coddy-mobile-bar-h",
      /^calc\(78px \+ env\(safe-area-inset-top, 0px\)\)$/,
    );
  });
});

// iOS Safari enlarges the text of what it takes for a wide block by itself: a diff
// written at 11.5px read at about 16px on an iPhone, its line numbers left at 11px.
test("the browser does not resize the text the stylesheet sets", () => {
  const html = /(?:^|\n)html \{([^}]*)\}/.exec(stylesSource())?.[1] ?? "";
  expect(html).toContain("-webkit-text-size-adjust: 100%;");
  expect(html).toContain("text-size-adjust: 100%;");
});
