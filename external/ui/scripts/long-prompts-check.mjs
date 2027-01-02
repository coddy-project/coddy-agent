#!/usr/bin/env node
/**
 * Long prompts and reading check (issue #342): the composer's height, its
 * expanded state and its control, the Quote button and where a conversation
 * opens, measured in a real engine against a running `coddy serve`.
 *
 * jsdom has no layout, so the vitest suite pins the wiring (ComposerHeight,
 * ChatScreen, UserMessage tests) and this harness checks what it adds up to on
 * screen, with a mouse on desktop and a finger on phones and tablets:
 *
 * - the field grows to two lines on mobile and eight on desktop, capped
 *   at 40% of the visible viewport, never under its floor;
 * - the expand control stands right over the composer's right edge and the
 *   jump to the newest message, when it shows, one slot above it; on phones
 *   and tablets the top bar and title keep the resting or pinned spacing;
 * - expanded, title, control and card stand one step apart, the field keeps
 *   the focus through the press, and the skills picker opens at the field's
 *   foot and dims nothing; folded, the field is back to the height of its
 *   text; with a keyboard that shrinks the page and one that overlays it, the
 *   expanded composer ends above it;
 * - a selection in the last answer offers Quote inside the band between the
 *   header and the docked block - above the selection with a mouse, below it
 *   with a finger when it fits - and a press appends the quote to the draft;
 * - in Chromium, selecting across messages leaves their visually hidden
 *   labels out of the text read by Quote;
 * - another conversation opens on its newest message after the reader scrolled
 *   up in the first;
 * - the page never scrolls sideways.
 *
 * It needs a server with two sessions of a few turns each (the first two of
 * `GET /coddy/sessions`, or CODDY_SESSIONS=sess_a,sess_b). Usage, from
 * external/ui:
 *   npm i --no-save playwright && npx playwright install chromium   # once
 *   CODDY_URL=http://127.0.0.1:18081 npm run check:long-prompts
 *
 * CODDY_ENGINE=webkit runs it in WebKit; CODDY_BROWSER_PATH points Chromium at
 * an installed browser instead of the one Playwright downloads.
 */

const URL_BASE = (process.env.CODDY_URL || "http://127.0.0.1:18081").replace(
  /\/+$/,
  "",
);
const ENGINE = process.env.CODDY_ENGINE || "chromium";
const BROWSER_PATH = process.env.CODDY_BROWSER_PATH || "";

// [width, height, touch]: a desktop with a mouse, phones and a tablet.
const VIEWPORTS = [
  [1280, 860, false],
  [390, 844, true],
  [320, 568, true],
  [844, 390, true],
  [834, 1112, true],
];

let playwright;
try {
  playwright = await import("playwright");
} catch {
  console.error(
    "playwright is not installed. Run: npm i --no-save playwright && npx playwright install chromium",
  );
  process.exit(2);
}
const launcher = playwright[ENGINE];
if (!launcher) {
  console.error(`unknown CODDY_ENGINE ${ENGINE} (use chromium or webkit)`);
  process.exit(2);
}

async function sessions() {
  const fromEnv = (process.env.CODDY_SESSIONS || "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  if (fromEnv.length >= 2) return fromEnv;
  const res = await fetch(`${URL_BASE}/coddy/sessions?limit=20`);
  if (!res.ok) throw new Error(`GET /coddy/sessions: ${res.status}`);
  const body = await res.json();
  const rows = Array.isArray(body) ? body : body.sessions || body.items || [];
  const ids = rows
    .map((r) => r.id || r.sessionId || r.session_id)
    .filter((id) => typeof id === "string" && id.startsWith("sess_"));
  if (ids.length < 2) {
    throw new Error(
      "the server needs two sessions with a few turns each (or CODDY_SESSIONS)",
    );
  }
  return ids.slice(0, 2);
}

const failures = [];
function check(label, ok, detail) {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail ? ` ${detail}` : ""}`);
  if (!ok) failures.push(label);
}

const near = (a, b, tol = 1) => Math.abs(a - b) <= tol;

/** A stand that cannot show what a check measures fails, never passes idle. */
function require(ok, what) {
  if (!ok) {
    console.error(`the stand cannot run this check: ${what}`);
    process.exit(2);
  }
}

/** The text a range reads, with its whitespace as the draft holds it. */
const squash = (text) => text.replace(/\s+/g, " ").trim();

/** The geometry every check reads, in one evaluate. */
async function geometry(page) {
  return page.evaluate(() => {
    const box = (sel) => document.querySelector(sel)?.getBoundingClientRect();
    const ta = document.querySelector("#composer");
    const messages = document.querySelector("#messages");
    const cs = getComputedStyle(ta);
    return {
      field: box("#composer"),
      fieldScroll: ta.scrollHeight - ta.clientHeight,
      card: box(".composer-card"),
      dock: box(".chat-bottom-inner"),
      head: box(".chat-title-column"),
      wand: box('[data-testid="composer-enhance-btn"]'),
      expand: box('[data-testid="composer-expand"]'),
      pill: box(".rail-pill"),
      phoneChatScroll: document.documentElement.dataset.phoneChatScroll,
      outerScrollTop: Math.max(
        Math.abs(window.scrollY),
        Math.abs(document.body.scrollTop),
      ),
      stickyHead: box(".chat-scroll-sticky-head"),
      stickyTop: parseFloat(
        getComputedStyle(document.querySelector(".chat-scroll-sticky-head"))
          .top,
      ),
      stackGap: parseFloat(
        getComputedStyle(document.querySelector(".shell")).getPropertyValue(
          "--coddy-mobile-chat-stack-gap",
        ),
      ),
      mobileInset: parseFloat(
        getComputedStyle(document.querySelector(".shell-main")).paddingTop,
      ),
      // The top of the composer's first block: the wrap's padding is not it.
      blockTop: (() => {
        const w = document.querySelector(".composer-wrap-docked");
        return w
          ? w.getBoundingClientRect().top +
              parseFloat(getComputedStyle(w).paddingTop)
          : NaN;
      })(),
      bar: box(".composer-bar"),
      stacked: window.matchMedia("(max-width: 1199px)").matches,
      rhythm:
        parseFloat(
          getComputedStyle(document.documentElement).getPropertyValue(
            "--coddy-top-rhythm",
          ),
        ) || 0,
      lineHeight: parseFloat(cs.lineHeight),
      chrome:
        parseFloat(cs.paddingTop) +
        parseFloat(cs.paddingBottom) +
        parseFloat(cs.borderTopWidth) +
        parseFloat(cs.borderBottomWidth),
      viewport: window.visualViewport?.height ?? window.innerHeight,
      sideways:
        document.documentElement.scrollWidth >
          document.documentElement.clientWidth ||
        messages.scrollWidth > messages.clientWidth,
      draft: ta.value,
    };
  });
}

async function press(page, touch, selector) {
  if (touch) await page.tap(selector);
  else await page.click(selector);
}

async function phoneBar(page) {
  return page
    .locator(".rail-pill, .rail-pill [data-testid^='nav-']:is(button,a)")
    .evaluateAll((items) =>
      items.map((item) => {
        const { x, y, width, height } = item.getBoundingClientRect();
        return [item.dataset.testid, x, y, width, height];
      }),
    );
}

async function scrollState(page) {
  return page.evaluate(() => {
    const el = document.querySelector(".chat-scroll");
    const doc = el && el.scrollHeight > el.clientHeight + 1 ? null : true;
    if (doc) {
      const vv = window.visualViewport?.height ?? window.innerHeight;
      return {
        top: window.scrollY,
        end: document.documentElement.scrollHeight - vv,
      };
    }
    return { top: el.scrollTop, end: el.scrollHeight - el.clientHeight };
  });
}

const [first, second] = await sessions();
const browser = await launcher.launch(
  BROWSER_PATH ? { executablePath: BROWSER_PATH } : {},
);
try {
  for (const [width, height, touch] of VIEWPORTS) {
    const at = `${width}x${height}${touch ? " touch" : ""}`;
    const context = await browser.newContext({
      viewport: { width, height },
      hasTouch: touch,
      isMobile: touch,
      locale: "en-US",
    });
    const page = await context.newPage();
    await page.goto(`${URL_BASE}/?lang=en#/s/${first}`, {
      waitUntil: "domcontentloaded",
    });
    await page.waitForSelector('[data-testid="user-message-body"]');
    await page.waitForTimeout(800);
    const scrolls = await scrollState(page);
    require(scrolls.end >
      height, `${first} is shorter than two screens at ${at}; give it more turns`);
    require(await page.evaluate(
      () =>
        document.querySelectorAll(".messages-inner .msg-assistant p").length >
        0,
    ), `${first} has no answer with a paragraph to select`);

    // The field follows its text up to its ceiling.
    await page.fill("#composer", "");
    const empty = await geometry(page);
    const floor = empty.field.height;
    // The title rests one stack gap below the inset, but once pinned it is
    // one top-rhythm step below the bar (specs/ui/layout.md, Top rhythm).
    if (empty.stacked) {
      const pinned =
        empty.phoneChatScroll === "inner" ||
        near(empty.stickyHead.top, empty.stickyTop);
      const expectedGap = pinned
        ? empty.rhythm
        : empty.mobileInset + empty.stackGap - empty.pill.bottom;
      check(
        `${at}: the top bar and the ${pinned ? "pinned" : "resting"} header keep their spacing`,
        near(empty.pill.top, empty.rhythm) &&
          near(empty.head.top - empty.pill.bottom, expectedGap),
        `edge->bar ${empty.pill.top.toFixed(1)}, bar->header ${(empty.head.top - empty.pill.bottom).toFixed(1)}, expected ${expectedGap.toFixed(1)}`,
      );
    }
    // The expand control stands 10px over the composer, apart from the
    // field, centred on the improve-prompt wand's vertical line.
    const centre = (b) => (b.left + b.right) / 2;
    check(
      `${at}: the expand control stands 10px over the composer, on the wand's line`,
      near(centre(empty.expand), centre(empty.wand)) &&
        near(empty.blockTop - empty.expand.bottom, 10),
      `control ${empty.expand.top.toFixed(0)}-${empty.expand.bottom.toFixed(0)} centre ${centre(empty.expand).toFixed(1)}, composer top ${empty.blockTop.toFixed(0)}, wand centre ${centre(empty.wand).toFixed(1)}`,
    );
    if (empty.phoneChatScroll === "inner") {
      const bar = await phoneBar(page);
      await page.tap('[data-testid="nav-new-chat"]');
      await page.waitForSelector(".hero #composer");
      check(
        `${at}: the start screen and chat have the same top bar`,
        JSON.stringify(await phoneBar(page)) === JSON.stringify(bar),
      );
      await page.fill("#composer", "one\ntwo\nthree");
      check(
        `${at}: a third line scrolls in the start screen field`,
        await page
          .locator("#composer")
          .evaluate((ta) => ta.scrollHeight > ta.clientHeight),
      );
      await page.fill("#composer", "");
      await page.evaluate((id) => {
        location.hash = `#/s/${id}`;
      }, first);
      await page.waitForSelector('[data-testid="user-message-body"]');
      await page.fill("#composer", "one\ntwo");
      const two = await geometry(page);
      await page.fill("#composer", "one\ntwo\nthree");
      const three = await geometry(page);
      check(
        `${at}: only the second line grows the field, then it scrolls`,
        two.field.height > floor &&
          two.fieldScroll === 0 &&
          near(three.field.height, two.field.height) &&
          three.fieldScroll > 0,
      );
      await page.fill(
        "#composer",
        "A draft that wraps without Return. ".repeat(12),
      );
      const wrapped = await geometry(page);
      check(
        `${at}: wrapping grows the editor without covering the chat tools`,
        near(wrapped.field.height, two.field.height) &&
          wrapped.fieldScroll > 0 &&
          wrapped.expand.top > wrapped.head.bottom &&
          (await page
            .locator('[data-testid="phone-chat-tools-toggle"]')
            .isVisible()),
      );
    }
    await page.fill("#composer", "one\ntwo\nthree\nfour");
    const four = await geometry(page);
    check(
      `${at}: four lines grow the field`,
      four.field.height > floor + 1,
      `${floor.toFixed(1)} -> ${four.field.height.toFixed(1)}px`,
    );
    await page.fill("#composer", "a long prompt\n".repeat(60));
    const long = await geometry(page);
    // The block never rides over the header: the room it has at the floor,
    // less the strip the expand control stands in.
    const room = empty.dock.top - empty.head.bottom - 2 * empty.rhythm - 34;
    const ceiling = Math.max(
      floor,
      Math.min(
        (empty.phoneChatScroll === "inner" ? 2 : 8) * long.lineHeight +
          long.chrome,
        0.4 * long.viewport,
        floor + room,
      ),
    );
    check(
      `${at}: a long draft stops at its ceiling`,
      near(long.field.height, ceiling),
      `${long.field.height.toFixed(1)}px, ceiling ${ceiling.toFixed(1)}px`,
    );

    // Expanded, the control stands one step under the header and the card one
    // step under it; folded, the field is back. The caret stays in the field
    // through the press, so a phone's keyboard stays open.
    await page.focus("#composer");
    await press(page, touch, '[data-testid="composer-expand"]');
    await page.waitForTimeout(150);
    check(
      `${at}: the field keeps the focus through the press`,
      await page.evaluate(() => document.activeElement?.id === "composer"),
      await page.evaluate(() => document.activeElement?.tagName ?? "none"),
    );
    const open = await geometry(page);
    check(
      `${at}: expanded, header, control and card stand one step apart`,
      near(open.expand.top - open.head.bottom, open.rhythm) &&
        near(open.blockTop - open.expand.bottom, open.rhythm),
      `header->control ${(open.expand.top - open.head.bottom).toFixed(1)}, control->card ${(open.blockTop - open.expand.bottom).toFixed(1)}, step ${open.rhythm}`,
    );
    if (open.phoneChatScroll === "inner") {
      const toggle = '[data-testid="phone-chat-tools-toggle"]';
      // The title and the editor resize in separate frames. Wait for both
      // rather than sampling the editor partway through the change.
      const toggleTitle = async (folded) => {
        await page.tap(toggle);
        await page.waitForFunction(
          ({ folded, height }) => {
            const head = document.querySelector(".chat-scroll-sticky-head");
            const field = document.querySelector("#composer");
            if (!head || head.inert !== folded || !field) return false;
            const delta = field.getBoundingClientRect().height - height;
            return folded ? delta > 0 : Math.abs(delta) <= 1;
          },
          { folded, height: open.field.height },
          { timeout: 5000 },
        );
      };
      await toggleTitle(true);
      const hidden = await geometry(page);
      check(
        `${at}: the folded title cannot scroll the transcript sideways`,
        !hidden.sideways,
      );
      check(
        `${at}: folding the tools gives the expanded editor their space`,
        hidden.field.height > open.field.height &&
          hidden.expand.top >= hidden.pill.bottom &&
          hidden.draft === open.draft,
      );
      await toggleTitle(false);
      const restored = await geometry(page);
      check(
        `${at}: the tools reopen above the expanded editor`,
        near(restored.head.bottom + restored.rhythm, restored.expand.top) &&
          near(restored.field.height, open.field.height),
      );
    }
    // The skills picker opens inside the expanded field, at its foot, and
    // dims nothing.
    await page.fill("#composer", "/");
    await page.waitForTimeout(800);
    const picker = await page.evaluate(() => {
      const m = document.querySelector(
        ".slash-menu--sheet, .slash-menu--portal",
      );
      const bd = document.querySelector(".slash-sheet-backdrop");
      if (!m) return null;
      const r = m.getBoundingClientRect();
      return {
        top: r.top,
        bottom: r.bottom,
        dim: bd ? getComputedStyle(bd).backgroundColor : "rgba(0, 0, 0, 0)",
      };
    });
    if (picker) {
      check(
        `${at}: expanded, the skills picker opens at the field's foot`,
        picker.top >= open.card.top - 1 && picker.bottom <= open.bar.top + 1,
        `picker ${picker.top.toFixed(0)}-${picker.bottom.toFixed(0)}, card top ${open.card.top.toFixed(0)}, bar ${open.bar.top.toFixed(0)}`,
      );
      check(
        `${at}: the skills picker dims nothing`,
        picker.dim === "rgba(0, 0, 0, 0)" || picker.dim === "transparent",
        picker.dim,
      );
    } else {
      console.log(`skip ${at}: the server lists no skills, no picker to place`);
    }
    await page.keyboard.press("Escape");
    await page.fill("#composer", "a long prompt\n".repeat(60));
    await press(page, touch, '[data-testid="composer-expand"]');
    await page.waitForTimeout(150);
    const folded = await geometry(page);
    check(
      `${at}: folded, the field is back to its text`,
      near(folded.field.height, long.field.height),
      `${folded.field.height.toFixed(1)}px`,
    );
    await page.fill("#composer", "");

    if (!touch && ENGINE === "chromium") {
      // Quote reads Selection.toString(), not Range.toString().
      const selection = await page.evaluate(() => {
        const transcript = document.querySelector(".messages-inner");
        const start = transcript.querySelector(
          '[data-testid="user-message-body"]',
        );
        const end = [...transcript.querySelectorAll(".msg-assistant p")].at(-1);
        const range = document.createRange();
        range.setStart(start, 0);
        range.setEnd(end, end.childNodes.length);
        const selectedHeadings = (role) =>
          [...transcript.querySelectorAll(`.msg-${role}-stack > h6`)].filter(
            (heading) => range.intersectsNode(heading),
          );
        const prompts = selectedHeadings("user");
        const replies = selectedHeadings("assistant");
        const sel = getSelection();
        sel.removeAllRanges();
        sel.addRange(range);
        const text = sel.toString();
        sel.removeAllRanges();
        return {
          crossesBothRoles: prompts.length > 0 && replies.length > 0,
          hasHiddenLabel: [...prompts, ...replies].some((heading) =>
            text.includes(heading.textContent.trim()),
          ),
          text,
        };
      });
      require(selection.crossesBothRoles, `${first} needs at least two prompt/reply pairs with message headings to select across`);
      check(
        `${at}: selecting across messages skips their visually hidden headings`,
        selection.text.trim() !== "" && !selection.hasHiddenLabel,
      );
    }

    // A selection in the last answer offers Quote inside the band.
    const placed = await page.evaluate(() => {
      const paras = [
        ...document.querySelectorAll(".messages-inner .msg-assistant p"),
      ];
      const para = paras[paras.length - 1];
      para.scrollIntoView({ block: "center" });
      const range = document.createRange();
      range.selectNodeContents(para);
      const sel = getSelection();
      sel.removeAllRanges();
      sel.addRange(range);
      return para.textContent.trim();
    });
    await page.waitForSelector('[data-testid="transcript-quote"]', {
      timeout: 3000,
    });
    // The page may still be scrolling the selection into view (WebKit lets
    // it settle over a few frames); the button follows it, so read it at rest.
    let lastTop = null;
    for (let i = 0; i < 20; i++) {
      await page.waitForTimeout(100);
      const top = await page.evaluate(
        () =>
          document
            .querySelector('[data-testid="transcript-quote"]')
            ?.getBoundingClientRect().top ?? null,
      );
      if (top !== null && top === lastTop) break;
      lastTop = top;
    }
    const quote = await page.evaluate(() => {
      const b = document
        .querySelector('[data-testid="transcript-quote"]')
        .getBoundingClientRect();
      const s = getSelection().getRangeAt(0).getBoundingClientRect();
      return {
        b: { top: b.top, bottom: b.bottom, left: b.left, right: b.right },
        s: { top: s.top, bottom: s.bottom },
      };
    });
    const g = await geometry(page);
    check(
      `${at}: Quote keeps between the header and the docked block`,
      quote.b.top >= g.head.bottom - 1 &&
        quote.b.bottom <= g.dock.top + 1 &&
        quote.b.left >= 0 &&
        quote.b.right <= width,
      JSON.stringify(quote.b),
    );
    const below = quote.b.top >= quote.s.bottom - 1;
    // The page decides by the input device it sees, which an engine's
    // emulation may not report as the viewport flag says (WebKit's does not).
    const finger = await page.evaluate(
      () =>
        window.matchMedia("(any-hover: none) and (any-pointer: coarse)")
          .matches,
    );
    const roomBelow = quote.s.bottom + 10 + 32 <= g.dock.top;
    const roomAbove = quote.s.top - 10 - 32 >= g.head.bottom;
    check(
      `${at}: Quote stands ${finger ? "below" : "above"} the selection when it fits`,
      finger
        ? below || !roomBelow
        : quote.b.bottom <= quote.s.top + 1 || !roomAbove,
      `selection ${quote.s.top.toFixed(0)}-${quote.s.bottom.toFixed(0)}, button ${quote.b.top.toFixed(0)}-${quote.b.bottom.toFixed(0)}`,
    );
    await press(page, touch, '[data-testid="transcript-quote"]');
    await page.waitForTimeout(150);
    const quoted = (await geometry(page)).draft;
    check(
      `${at}: a press puts the quote in the draft`,
      quoted.startsWith("> ") &&
        quoted.endsWith("\n\n") &&
        squash(quoted).includes(
          squash(placed).split(" ").slice(0, 3).join(" "),
        ),
      JSON.stringify(quoted.slice(0, 60)),
    );
    await page.fill("#composer", "");

    // Another conversation opens on its newest message.
    const phone = empty.phoneChatScroll === "inner";
    const titleToggle = page.getByTestId("phone-chat-tools-toggle");
    if (phone) await titleToggle.tap();
    await page.evaluate(() => {
      const el = document.querySelector(".chat-scroll");
      if (el && el.scrollHeight > el.clientHeight + 1) el.scrollTop = 0;
      else window.scrollTo(0, 0);
    });
    await page.waitForTimeout(300);
    await page.evaluate((id) => {
      location.hash = `#/s/${id}`;
    }, second);
    await page.waitForTimeout(1500);
    const opened = await scrollState(page);
    require(opened.end >
      height, `${second} is shorter than two screens at ${at}; give it more turns`);
    check(
      `${at}: another conversation opens on its newest message`,
      opened.end - opened.top < 80,
      `${opened.top.toFixed(0)} of ${opened.end.toFixed(0)}`,
    );
    if (phone) {
      check(
        `${at}: another chat keeps the title folded`,
        (await titleToggle.getAttribute("aria-expanded")) === "false",
      );
      await page.reload();
      await page.waitForSelector('[data-testid="user-message-body"]');
      check(
        `${at}: a reload keeps the title folded without widening the chat`,
        (await titleToggle.getAttribute("aria-expanded")) === "false" &&
          !(await geometry(page)).sideways,
      );
      await titleToggle.tap();
      await page.waitForTimeout(250);
    }

    // Read up: the jump to the newest message shows one slot over the expand
    // control, which stays where it was.
    await page.evaluate(() => {
      const el = document.querySelector(".chat-scroll");
      if (el && el.scrollHeight > el.clientHeight + 1) el.scrollTop = 0;
      else window.scrollTo(0, 0);
    });
    await page.waitForFunction(() => {
      const down = document.querySelector('[data-testid="chat-scroll-bottom"]');
      return (
        down?.dataset.visible === "true" &&
        getComputedStyle(down).transform === "none"
      );
    });
    const stack = await page.evaluate(() => {
      const box = (sel) => document.querySelector(sel).getBoundingClientRect();
      const down = document.querySelector('[data-testid="chat-scroll-bottom"]');
      return {
        shown: down.dataset.visible,
        down: box('[data-testid="chat-scroll-bottom"]'),
        expand: box('[data-testid="composer-expand"]'),
        blockTop: (() => {
          const w = document.querySelector(".composer-wrap-docked");
          return (
            w.getBoundingClientRect().top +
            parseFloat(getComputedStyle(w).paddingTop)
          );
        })(),
        up: document.querySelector('[data-testid="chat-scroll-top"]') !== null,
      };
    });
    check(
      `${at}: the jump to the newest message stands one slot over the expand control`,
      stack.shown === "true" &&
        near(stack.down.bottom, stack.expand.top - 10) &&
        near(stack.down.right, stack.expand.right) &&
        near(stack.blockTop - stack.expand.bottom, 10) &&
        !stack.up,
      `jump ${stack.down.top.toFixed(0)}-${stack.down.bottom.toFixed(0)}, control ${stack.expand.top.toFixed(0)}-${stack.expand.bottom.toFixed(0)}`,
    );

    // An on-screen keyboard that resizes the page (Android's
    // interactive-widget=resizes-content, emulated by a shorter window): the
    // expanded composer keeps its steps and ends above the keyboard.
    if (touch) {
      await page.fill("#composer", "");
      await page.focus("#composer");
      await press(page, touch, '[data-testid="composer-expand"]');
      await page.setViewportSize({ width, height: Math.round(height * 0.6) });
      await page.waitForTimeout(400);
      const kb = await geometry(page);
      check(
        `${at}: a keyboard that resizes the page keeps the expanded composer above it`,
        kb.card.bottom <= Math.round(height * 0.6) + 1 &&
          // Keeps its step under the header, unless the room left is less
          // than the field's floor and there is nothing more it can give.
          (near(kb.expand.top - kb.head.bottom, kb.rhythm) ||
            near(kb.field.height, floor)),
        `card ${kb.card.top.toFixed(0)}-${kb.card.bottom.toFixed(0)} in ${Math.round(height * 0.6)}`,
      );
      if (kb.phoneChatScroll === "inner") {
        check(
          `${at}: resizing with the composer focused leaves the outer page at the top`,
          kb.outerScrollTop <= 1,
          `outer scroll ${kb.outerScrollTop}px`,
        );
      }
      await page.setViewportSize({ width, height });
      await page.waitForTimeout(300);
    }

    check(`${at}: no sideways scroll`, !(await geometry(page)).sideways);
    await context.close();
  }

  // A keyboard that overlays the page (iOS Safari): the layout keeps its
  // height and only the visual viewport shrinks, which a stand-in emulates.
  {
    const context = await browser.newContext({
      viewport: { width: 390, height: 844 },
      hasTouch: true,
      isMobile: true,
      locale: "en-US",
    });
    await context.addInitScript(() => {
      const target = new EventTarget();
      const state = { height: window.innerHeight, offsetTop: 0 };
      const vv = {
        get height() {
          return state.height;
        },
        get width() {
          return window.innerWidth;
        },
        get offsetTop() {
          return state.offsetTop;
        },
        get offsetLeft() {
          return 0;
        },
        get pageTop() {
          return window.scrollY + state.offsetTop;
        },
        get pageLeft() {
          return 0;
        },
        get scale() {
          return 1;
        },
        addEventListener: (...a) => target.addEventListener(...a),
        removeEventListener: (...a) => target.removeEventListener(...a),
        dispatchEvent: (e) => target.dispatchEvent(e),
      };
      Object.defineProperty(window, "visualViewport", {
        configurable: true,
        get: () => vv,
      });
      window.__keyboard = (keyboardPx, offsetTop = 0) => {
        state.height = window.innerHeight - keyboardPx;
        state.offsetTop = offsetTop;
        target.dispatchEvent(new Event("resize"));
        target.dispatchEvent(new Event("scroll"));
      };
    });
    const page = await context.newPage();
    await page.goto(`${URL_BASE}/?lang=en#/s/${first}`, {
      waitUntil: "domcontentloaded",
    });
    await page.waitForSelector('[data-testid="user-message-body"]');
    await page.waitForTimeout(800);
    await page.focus("#composer");
    await page.tap('[data-testid="composer-expand"]');
    for (const [keyboardPx, offsetTop] of [
      [336, 0],
      [336, 120],
    ]) {
      await page.evaluate(
        ([k, o]) => window.__keyboard(k, o),
        [keyboardPx, offsetTop],
      );
      await page.waitForTimeout(400);
      const kb = await geometry(page);
      const visibleBottom = offsetTop + 844 - keyboardPx;
      check(
        `390x844 overlaying keyboard (page pushed ${offsetTop}px): the expanded composer stays in the visible area`,
        kb.card.bottom <= visibleBottom + 1 &&
          kb.expand.top >= Math.max(kb.head.bottom, offsetTop) - 1,
        `card ${kb.card.top.toFixed(0)}-${kb.card.bottom.toFixed(0)}, visible ${offsetTop}-${visibleBottom}`,
      );
    }
    // Scroll through the conversation with the keyboard still open. A
    // fixed composer over a scrolling document flickered on Firefox for iOS.
    await page.tap('[data-testid="composer-expand"]');
    await page.focus("#composer");
    const docked = await page.evaluate(async () => {
      const messages = document.querySelector("#messages");
      const dock = document.querySelector(".chat-bottom");
      const settle = () =>
        new Promise((done) =>
          requestAnimationFrame(() => requestAnimationFrame(done)),
        );
      const y = window.scrollY;
      const bottom = dock.getBoundingClientRect().bottom;
      messages.scrollTop = messages.scrollHeight - messages.clientHeight - 220;
      await settle();
      const away =
        messages.scrollHeight - messages.clientHeight - messages.scrollTop;
      messages.scrollTop = messages.scrollHeight;
      await settle();
      return (
        away > 100 &&
        messages.scrollHeight - messages.clientHeight - messages.scrollTop <
          5 &&
        window.scrollY === y &&
        Math.abs(dock.getBoundingClientRect().bottom - bottom) <= 1 &&
        Math.abs(bottom - visualViewport.offsetTop - visualViewport.height) <=
          1 &&
        document.activeElement?.id === "composer"
      );
    });
    check(
      "390x844: scrolling back to the answer with the keyboard open leaves the composer in place",
      docked,
    );
    await context.close();
  }
} finally {
  await browser.close();
}

if (failures.length > 0) {
  console.error(`\n${failures.length} check(s) failed`);
  process.exit(1);
}
console.log("\nall checks passed");
