#!/usr/bin/env node
/**
 * Transcript overflow check: nothing in the transcript is wider than the
 * transcript, at every width of the layout grid (DESIGN.md, "Layout grid").
 *
 * On the stacked shell the transcript's column is the page, so one row that
 * cannot wrap makes a phone scroll sideways: a tool row named after an MCP tool
 * did it by 400px at 360px, and so did a long link or identifier in an answer.
 * jsdom does no layout, so the vitest suite pins the rules
 * (transcriptWrapCss.test.ts) and this harness measures what they add up to in
 * a real engine.
 *
 * It drives `src/phone-overflow-check.html`, a stand that mounts those rows from
 * the real components against the real stylesheet, every tool row open, so it
 * needs a vite dev server and no backend at all.
 *
 * The same stand answers one more question a phone raises: do the copy controls
 * work where the page has no navigator.clipboard, as on a phone that opens
 * http://192.168.1.100:12345 (issue #566)? On an emulated iPhone, with the API
 * taken away, it taps the code block's and the message's copy control and
 * reads the clipboard back by pasting into a field.
 *
 * Usage, from external/ui:
 *   npm i --no-save playwright && npx playwright install chromium   # once
 *   npx vite --port 5241 &
 *   CODDY_UI_URL=http://127.0.0.1:5241 npm run check:overflow
 *
 * CODDY_ENGINE=webkit (or firefox) runs the same measurements in another engine;
 * CODDY_BROWSER_PATH points it at an installed browser (for example
 * /usr/bin/chromium) instead of the one Playwright downloads.
 */

const URL_BASE = (process.env.CODDY_UI_URL || "http://127.0.0.1:5241").replace(
  /\/+$/,
  "",
);
const ENGINE = process.env.CODDY_ENGINE || "chromium";
const BROWSER_PATH = process.env.CODDY_BROWSER_PATH || "";
if (BROWSER_PATH && ENGINE !== "chromium") {
  console.error(
    "CODDY_BROWSER_PATH points at a Chromium; WebKit and Firefox run Playwright's own builds",
  );
  process.exit(2);
}

// The verification widths of the grid: the phones the issue names (Galaxy S21,
// iPhone 13 mini, Honor X9d, a large phone), a phone's upper edge, the tablet
// tier's edges and an iPad, and a desktop window.
const WIDTHS = [360, 375, 390, 393, 430, 599, 600, 834, 1199, 1280];
const LANGS = ["ru", "en"];
// Built-in tools with a short label: their rows keep one line at every width.
const SHORT_LABEL_ROWS = [
  "tool-details-tc-command",
  "tool-details-tc-glob",
  "tool-details-tc-short-target",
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
  console.error(
    `unknown CODDY_ENGINE ${ENGINE} (use chromium, webkit or firefox)`,
  );
  process.exit(2);
}

const failures = [];

function check(label, ok, detail) {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail ? " " + detail : ""}`);
  if (!ok) {
    failures.push(label);
  }
}

// What sticks out of the transcript's column. An element inside a box the
// reader can scroll sideways - a table, a code block - is that box's business;
// a box that merely clips would hide the overflow instead of fixing it, so it
// excuses nothing. Only the outermost offender of each branch is reported.
async function probe(page) {
  return page.evaluate((shortLabelRows) => {
    const column = document.querySelector(".messages-inner");
    if (!column) return { error: "the stand has no .messages-inner" };
    const edge = column.getBoundingClientRect();
    const scrollsInside = (el) => {
      for (let a = el.parentElement; a && a !== column; a = a.parentElement) {
        if (/(auto|scroll)/.test(getComputedStyle(a).overflowX)) {
          return true;
        }
      }
      return false;
    };
    const fullyClipped = (el) => {
      const style = getComputedStyle(el);
      return (
        style.position === "absolute" &&
        style.overflow === "hidden" &&
        style.clip === "rect(0px, 0px, 0px, 0px)"
      );
    };
    const out = [];
    for (const el of column.querySelectorAll("*")) {
      // Screen-reader-only headings have a clipped 1px box that can sit just
      // outside the column; it is not visible overflow and cannot scroll it.
      if (fullyClipped(el)) continue;
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      if (r.right <= edge.right + 0.5 && r.left >= edge.left - 0.5) continue;
      if (scrollsInside(el)) continue;
      if (out.some((o) => o.el.contains(el))) continue;
      out.push({
        el,
        what: `${el.tagName.toLowerCase()}.${(el.getAttribute("class") || "").split(" ")[0]} by ${Math.round(Math.max(r.right - edge.right, edge.left - r.left))}px`,
      });
    }
    const rows = [...column.querySelectorAll(".coddy-tool-call-row")].map(
      (row) => {
        const id =
          row.querySelector("details")?.dataset.testid ||
          "(a row without a test id)";
        const headEl = row.querySelector(".thinking-head");
        if (!headEl) return { id, error: "no .thinking-head" };
        const head = headEl.getBoundingClientRect();
        const label = row
          .querySelector(".thinking-label")
          .getBoundingClientRect();
        const trail = row.querySelector(".thinking-trail");
        const parts = trail
          ? [...trail.children].map((el) => el.getBoundingClientRect())
          : [];
        const dur = row.querySelector(".thinking-dur")?.getBoundingClientRect();
        const target = row.querySelector(".tool-summary-target");
        const tb = target?.getBoundingClientRect();
        // A read of part of a file: the path takes the ellipsis, the range is whole.
        const range = row.querySelector(".tool-summary-target-range");
        const rb = range?.getBoundingClientRect();
        const labelNode = row.querySelector(".thinking-label")?.firstChild;
        let lastWord = null;
        if (labelNode?.nodeType === Node.TEXT_NODE && labelNode.textContent) {
          const text = labelNode.textContent;
          const word = document.createRange();
          word.setStart(labelNode, text.lastIndexOf(" ") + 1);
          word.setEnd(labelNode, text.length);
          lastWord = word.getBoundingClientRect();
        }
        return {
          id,
          durationFollowsLastWord:
            !!lastWord &&
            !!dur &&
            Math.abs(dur.bottom - lastWord.bottom) < 4 &&
            dur.left >= lastWord.right &&
            dur.left - lastWord.right < 12,
          durInside:
            !dur ||
            (dur.right <= head.right + 0.5 && dur.left >= head.left - 0.5),
          // The target, the marker and the duration move together or not at all.
          trailTogether: parts.every((b) => Math.abs(b.top - parts[0].top) < 4),
          // A target is readable or on the next line, never a sliver.
          targetWidth: tb ? Math.round(tb.width) : null,
          targetNeeds: target ? Math.min(target.scrollWidth, 24) : 0,
          hasRange: !!range,
          rangeWhole:
            !!range &&
            rb.right <= tb.right + 0.5 &&
            rb.width >= range.scrollWidth - 0.5 &&
            rb.width > 0,
          // The rows whose label is short keep one line at every width.
          oneLine:
            !trail ||
            Math.abs(trail.getBoundingClientRect().top - label.top) < 4,
          shortLabel: shortLabelRows.includes(id),
        };
      },
    );
    const tasks = column.querySelector(
      '[data-testid="typing-dots-turn-tasks"]',
    );
    const time = column.querySelector(
      '[data-testid="typing-dots-turn-elapsed"]',
    );
    return {
      pageOverflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
      offenders: out.map((o) => o.what),
      rows,
      taskCount: tasks?.textContent,
      countSharesNumbersLine:
        !!tasks &&
        !!time &&
        Math.abs(
          tasks.getBoundingClientRect().top - time.getBoundingClientRect().top,
        ) < 1,
    };
  }, SHORT_LABEL_ROWS);
}

// A Markdown table wider than the reading column scrolls in its own frame; on
// a screen that leaves free room beside the column, the frame's control
// widens it symmetrically into that room (MarkdownTable.tsx), never past the
// chat scrollport and never past the viewport. The thresholds are the
// component's own: the same constant the check measures against.
const TABLE_MIN_GAIN_PX = 48;
const TABLE_INSET_PX = 16;

/** The wide table in the stand: whether it overflows the column and what the
 *  chat scrollport beside the column grants. */
async function wideTableState(page) {
  return page.evaluate(
    ({ minGain, inset }) => {
      const wrap = [...document.querySelectorAll(".md-table")].find(
        (w) => w.querySelectorAll("thead th").length === 7,
      );
      if (!wrap) return { error: "the wide table is not mounted" };
      const frame = wrap.querySelector(".md-table-scroll");
      const port = document.querySelector(".chat-scroll");
      const column = document.querySelector(".messages-inner");
      const portRect = port.getBoundingClientRect();
      const left = portRect.left + port.clientLeft;
      const right = left + port.clientWidth;
      const col = column.getBoundingClientRect();
      const f = frame.getBoundingClientRect();
      const room = Math.floor(
        Math.min(col.left - left, right - col.right) - inset,
      );
      const overflows = frame.scrollWidth > frame.clientWidth + 1;
      return {
        overflows,
        room,
        offered: !!wrap.querySelector(".md-table-expand"),
        wantOffered: overflows && room >= minGain,
        outOfColumn: f.left < col.left - 0.5 || f.right > col.right + 0.5,
        expanded: wrap.classList.contains("is-expanded"),
        pageOverflow:
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      };
    },
    { minGain: TABLE_MIN_GAIN_PX, inset: TABLE_INSET_PX },
  );
}

/** The expanded frame's edges against the chat scrollport and the column. */
async function expandedTableState(page) {
  return page.evaluate((inset) => {
    const wrap = [...document.querySelectorAll(".md-table")].find(
      (w) => w.querySelectorAll("thead th").length === 7,
    );
    const frame = wrap.querySelector(".md-table-scroll");
    const port = document.querySelector(".chat-scroll");
    const column = document.querySelector(".messages-inner");
    const button = wrap.querySelector(".md-table-expand");
    const f = frame.getBoundingClientRect();
    const c = column.getBoundingClientRect();
    const portRect = port.getBoundingClientRect();
    const left = portRect.left + port.clientLeft;
    const right = left + port.clientWidth;
    return {
      expanded: wrap.classList.contains("is-expanded"),
      leftGap: f.left - left,
      rightGap: right - f.right,
      centreShift: Math.abs((f.left + f.right) / 2 - (c.left + c.right) / 2),
      width: f.width,
      columnWidth: c.width,
      inset,
      pressed: button?.getAttribute("aria-pressed"),
      label: button?.textContent?.trim() || "",
      pageOverflow:
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    };
  }, TABLE_INSET_PX);
}

// The copy controls on a page without navigator.clipboard. Both engines serve
// 127.0.0.1 as a secure context, so the API is taken away the way an insecure
// origin lacks it: the attribute is gone from Navigator. A control is tapped,
// as a finger does, and what it copied is read back by pasting into a field of
// the page. Proven: the page copies by itself, the text arrives whole, the
// control says Copied, and nothing is left behind (no text area, the focus, the
// zoom and the scroll of a scrolled page where the tap found them, read
// straight after the tap, before the paste field takes the focus). Not proven:
// that the copy runs inside the tap, since both engines run the copy command
// without one (clipboard.test.ts holds that), and iOS Safari itself, whose text
// selection and zoom are UIKit's, not WebKit's alone.
async function copyOnAPhone(browser) {
  const { defaultBrowserType: _engine, ...phone } =
    playwright.devices["iPhone 13"];
  const context = await browser.newContext(phone);
  await context.addInitScript(() => {
    delete Navigator.prototype.clipboard;
    // What the page had selected when the browser ran the copy command: iOS
    // zooms into a field set below 16px and selects nothing in a field that
    // was not selected by range.
    window.__copied = [];
    // Where the page stood when the tap's click reached it, before any handler
    // of the app ran: what a copy has to leave as it found it.
    window.__label = (el) =>
      !el
        ? "(nothing)"
        : el.tagName.toLowerCase() +
          (el.id ? `#${el.id}` : "") +
          (typeof el.className === "string" && el.className
            ? `.${el.className.split(" ")[0]}`
            : "");
    document.addEventListener(
      "click",
      () => {
        window.__atClick = {
          active: document.activeElement,
          label: window.__label(document.activeElement),
          scrollY: window.scrollY,
          zoom: window.visualViewport.scale,
        };
      },
      true,
    );
    document.addEventListener(
      "copy",
      () => {
        const el = document.activeElement;
        window.__copied.push(
          el instanceof HTMLTextAreaElement
            ? {
                readOnly: el.readOnly,
                fontPx: parseFloat(getComputedStyle(el).fontSize),
                selected: el.value.slice(el.selectionStart, el.selectionEnd),
                value: el.value,
              }
            : { other: el && el.tagName },
        );
      },
      true,
    );
  });
  const page = await context.newPage();
  const at = `${ENGINE} copy on a page without navigator.clipboard:`;
  try {
    await page.goto(`${URL_BASE}/phone-overflow-check.html?lang=en`, {
      waitUntil: "domcontentloaded",
    });
    await page.waitForSelector(".md-code .md-copy");
    await page.evaluate(() => {
      const field = document.createElement("textarea");
      field.id = "paste-probe";
      field.style.cssText =
        "position:fixed;left:0;bottom:0;width:120px;font-size:16px";
      document.body.append(field);
    });
    check(
      `${at} the API is gone`,
      await page.evaluate(() => typeof navigator.clipboard === "undefined"),
      `isSecureContext=${await page.evaluate(() => window.isSecureContext)}`,
    );
    const controls = [
      {
        name: "code block",
        button: page.locator(".md-code .md-copy").first(),
        text: () =>
          document
            .querySelector(".md-code pre code")
            .textContent.replace(/\n$/, ""),
        says: true,
      },
      {
        name: "message",
        button: page.getByTestId("user-message-copy"),
        text: () =>
          document.querySelector('[data-testid="user-message-body"]')
            .textContent,
        says: false,
      },
    ];
    const probe = page.locator("#paste-probe");
    for (const control of controls) {
      const want = await page.evaluate(control.text);
      await control.button.scrollIntoViewIfNeeded();
      // A page that is scrolled, so a copy that moves it shows; and a control
      // that has the focus, so a copy that loses it shows.
      await page.evaluate(() => {
        if (window.scrollY < 8) window.scrollTo(0, 8);
        document.getElementById("paste-probe").value = "";
        window.__atClick = undefined;
      });
      // What a tap at the control's centre reaches: the control. On an iPhone a
      // scrolling pre took the taps of the code block's button (issue #566, seen
      // on a device) because the button had no z-index; Playwright's WebKit does
      // not composite like iOS and reaches the button either way, so this holds
      // the stacking order (a negative z-index or a block laid over the button
      // fails it), not the iOS bug itself.
      const hit = await control.button.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const top = document.elementFromPoint(
          r.left + r.width / 2,
          r.top + r.height / 2,
        );
        return {
          ok: !!top && (top === el || el.contains(top)),
          reaches: top && window.__label(top),
        };
      });
      check(
        `${at} a tap at the ${control.name}'s centre reaches the ${control.name}`,
        hit.ok,
        `reaches ${hit.reaches}`,
      );
      await control.button.focus();
      await control.button.tap();
      // Straight after the tap, before the paste field takes the focus.
      const left = await page.evaluate(() => {
        const at = window.__atClick;
        return {
          clicked: !!at,
          focusKept: !!at && document.activeElement === at.active,
          wasOn: at && at.label,
          nowOn: window.__label(document.activeElement),
          scrollBefore: at && at.scrollY,
          scrollAfter: window.scrollY,
          zoomBefore: at && at.zoom,
          zoomAfter: window.visualViewport.scale,
          areas: document.querySelectorAll("textarea:not(#paste-probe)").length,
        };
      });
      check(
        `${at} the ${control.name} is tapped on a scrolled page`,
        left.clicked && left.scrollBefore > 0,
        `scrollY=${left.scrollBefore}`,
      );
      check(
        `${at} the ${control.name} leaves the focus where the tap put it`,
        left.focusKept && left.areas === 0,
        `was ${left.wasOn}, now ${left.nowOn}, ${left.areas} text areas`,
      );
      check(
        `${at} the ${control.name} leaves the scroll and the zoom as they were`,
        Math.abs(left.scrollAfter - left.scrollBefore) < 1 &&
          left.zoomAfter === left.zoomBefore,
        `scrollY ${left.scrollBefore} -> ${left.scrollAfter}, zoom ${left.zoomBefore} -> ${left.zoomAfter}`,
      );
      if (control.says) {
        const said = await control.button
          .evaluate(
            (el) =>
              new Promise((resolve) => {
                const look = (tries) =>
                  el.getAttribute("title") === "Copied"
                    ? resolve(true)
                    : tries > 0
                      ? setTimeout(() => look(tries - 1), 50)
                      : resolve(false);
                look(12);
              }),
          )
          .catch(() => false);
        check(`${at} the ${control.name} says Copied`, said);
      }
      await probe.focus();
      await page.keyboard.press("ControlOrMeta+V");
      const got = await probe.inputValue();
      check(
        `${at} the ${control.name} copied its text`,
        got === want && want.length > 0,
        got === want ? `${want.length} characters` : JSON.stringify(got),
      );
      const ran = await page.evaluate(() => window.__copied.pop());
      check(
        `${at} the ${control.name} copied from a read-only 16px selection of the whole text`,
        !!ran &&
          ran.readOnly === true &&
          ran.fontPx >= 16 &&
          ran.selected === ran.value &&
          ran.value === want,
        ran &&
          JSON.stringify({ ...ran, selected: undefined, value: undefined }),
      );
    }
  } finally {
    await context.close();
  }
}

const browser = await launcher.launch(
  BROWSER_PATH ? { executablePath: BROWSER_PATH } : {},
);
try {
  for (const lang of LANGS) {
    for (const width of WIDTHS) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      await page.goto(`${URL_BASE}/phone-overflow-check.html?lang=${lang}`, {
        waitUntil: "domcontentloaded",
      });
      await page.waitForSelector(".coddy-tool-call-row details[open]");
      // Measure the text in the font it is set in, and the rows at rest: an
      // opening row turns its chevron, and a square halfway through a quarter
      // turn is wider than itself.
      await page.evaluate(async () => {
        await document.fonts.ready;
        await Promise.all(
          document
            .getAnimations()
            .filter(
              (a) => a.effect?.getComputedTiming().iterations !== Infinity,
            )
            .map((a) => a.finished.catch(() => {})),
        );
      });

      const got = await probe(page);
      const at = `${ENGINE} ${lang} ${width}px`;
      if (got.error) {
        check(`${at} the stand is measurable`, false, got.error);
        await page.close();
        continue;
      }
      const taskLabel =
        width <= 599
          ? lang === "ru"
            ? "1 задача"
            : "1 task"
          : lang === "ru"
            ? "Выполняется 1 задача"
            : "1 running task";
      check(
        `${at} the task label follows the phone tier`,
        got.taskCount === taskLabel,
        got.taskCount,
      );
      check(
        `${at} the task count stays beside the turn's numbers`,
        got.countSharesNumbersLine,
      );
      check(
        `${at} the page does not scroll sideways`,
        got.pageOverflow <= 0,
        `${got.pageOverflow}px`,
      );
      check(
        `${at} nothing sticks out of the transcript`,
        got.offenders.length === 0,
        got.offenders.join(", "),
      );
      check(
        `${at} the stand mounts every tool row`,
        got.rows.length >= 3,
        `${got.rows.length} rows`,
      );
      for (const row of got.rows) {
        if (row.error) {
          check(`${at} ${row.id} is measurable`, false, row.error);
          continue;
        }
        check(
          `${at} ${row.id} keeps its duration inside the row`,
          row.durInside,
        );
        check(
          `${at} ${row.id} keeps its target, marker and duration together`,
          row.trailTogether,
        );
        if (row.targetWidth !== null) {
          check(
            `${at} ${row.id} shows a readable target`,
            row.targetWidth >= row.targetNeeds,
            `${row.targetWidth}px`,
          );
        }
        if (row.shortLabel) {
          check(`${at} ${row.id} stays on one line`, row.oneLine);
        }
        if (width === 393 && row.id === "tool-details-tc-targetless") {
          check(
            `${at} duration follows the last word`,
            row.durationFollowsLastWord,
          );
        }
        if (row.hasRange) {
          check(`${at} ${row.id} shows its whole line range`, row.rangeWhole);
        }
      }
      const table = await wideTableState(page);
      if (table.error) {
        check(`${at} the wide table is mounted`, false, table.error);
      } else {
        check(`${at} the wide table overflows its column`, table.overflows);
        check(
          `${at} the table stays in the column until the reader expands it`,
          !table.outOfColumn,
        );
        check(
          `${at} the expand control follows the measured room`,
          table.offered === table.wantOffered,
          `offered=${table.offered}, room=${table.room}px, overflows=${table.overflows}`,
        );
        if (table.offered) {
          const toggle = page.locator(".md-table-expand").first();
          await toggle.click();
          const exp = await expandedTableState(page);
          check(`${at} the control expands the table frame`, exp.expanded);
          check(
            `${at} the expanded frame keeps clear of the chat scrollport`,
            exp.leftGap >= exp.inset - 0.5 && exp.rightGap >= exp.inset - 0.5,
            `left ${exp.leftGap.toFixed(1)}px, right ${exp.rightGap.toFixed(1)}px`,
          );
          check(
            `${at} the expanded frame is symmetric around the column`,
            Math.abs(exp.leftGap - exp.rightGap) <= 1 && exp.centreShift <= 1,
            `left ${exp.leftGap.toFixed(1)}px, right ${exp.rightGap.toFixed(1)}px, centre off by ${exp.centreShift.toFixed(2)}px`,
          );
          check(
            `${at} the expanded frame shows more of the table`,
            exp.width > exp.columnWidth + 0.5,
            `${Math.round(exp.width)}px against the column's ${Math.round(exp.columnWidth)}px`,
          );
          check(
            `${at} the expanded control says Collapse table and stays pressed`,
            exp.pressed === "true" &&
              exp.label ===
                (lang === "ru" ? "Свернуть таблицу" : "Collapse table"),
            `pressed=${exp.pressed}, "${exp.label}"`,
          );
          check(
            `${at} the page does not scroll sideways while expanded`,
            exp.pageOverflow <= 0,
            `${exp.pageOverflow}px`,
          );
          await toggle.click();
          const back = await wideTableState(page);
          check(
            `${at} the collapse control returns the table to the column`,
            !back.expanded && !back.outOfColumn,
          );
          if (width === 1280 && lang === "en") {
            // Keyboard: Enter expands, Space collapses, focus stays on the
            // button and its name follows the state.
            const readTable = () => {
              const wrap = [...document.querySelectorAll(".md-table")].find(
                (w) => w.querySelectorAll("thead th").length === 7,
              );
              const button = wrap?.querySelector(".md-table-expand");
              return {
                expanded: !!wrap?.classList.contains("is-expanded"),
                focused: document.activeElement === button,
                pressed: button?.getAttribute("aria-pressed"),
              };
            };
            await page.locator(".md-table-expand").first().focus();
            await page.keyboard.press("Enter");
            const opened = await page.evaluate(readTable);
            await page.keyboard.press("Space");
            const closed = await page.evaluate(readTable);
            check(
              `${at} Enter expands the table from the keyboard and keeps the focus`,
              opened.expanded && opened.focused && opened.pressed === "true",
            );
            check(
              `${at} Space collapses it again and keeps the focus`,
              !closed.expanded && closed.focused && closed.pressed === "false",
            );
          }
        }
      }
      await page.close();
    }
  }
  await copyOnAPhone(browser);
} finally {
  await browser.close();
}

if (failures.length > 0) {
  console.error(`\n${failures.length} check(s) failed`);
  process.exit(1);
}
