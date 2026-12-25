#!/usr/bin/env node
/**
 * WebKit layout check for the surfaces Safari reports land on.
 *
 * Safari bugs are hard to act on without a Mac, but Playwright ships the same
 * WebKit build Safari is cut from (`playwright install webkit` pulls WebKit
 * 26.x for Safari 26.x), so a Linux box can reproduce them. This harness drives
 * a running `coddy serve` server and asserts the invariants a scrollable dialog
 * has to keep on a short window.
 *
 * The same is asked of Settings -> System (`#/settings/status`): with every
 * block the server's status document asks for drawn, the settings panel scrolls
 * to its end with the last block and the footer line in sight above the
 * drawer's buttons and the page behind it still, the copy button is reachable,
 * and every item of the summary can be focused and takes the focus, scrolled
 * to, to its block's heading. It runs twice per window: on the server's own
 * document, and on that document with a restart pending, a listen address
 * that moves, a relay that cannot be reached, prompts waiting and one item of
 * every kind in the summary (the status read answered by the script), since a
 * stand rarely has anything to say.
 *
 * Last it opens a phone's descriptor and asks where a chosen wallpaper is
 * painted: mobile WebKit ignores `background-attachment: fixed`, and on the
 * stacked shell the root's box is the whole document, so a picture painted as
 * the root's background was sized to a page several screens tall. That one
 * needs a phone and shows on no desktop window of any engine.
 *
 * Usage, from external/ui:
 *   npm i --no-save playwright && npx playwright install webkit   # once, ~95 MB
 *   CODDY_URL=http://127.0.0.1:12345 \
 *   CODDY_FOLDER=/path/with/many/subdirs \
 *     npm run check:webkit
 *
 * CODDY_ENGINE=chromium runs the same checks in Chromium, which is how you tell
 * a WebKit-only regression from a layout bug that hits every engine.
 */

import zlib from "node:zlib";

const URL_BASE = process.env.CODDY_URL || "http://127.0.0.1:12345";
const FOLDER = process.env.CODDY_FOLDER || "";
const ENGINE = process.env.CODDY_ENGINE || "webkit";

// Short windows first: that is where a capped dialog runs out of room.
const VIEWPORTS = [
  [786, 420],
  [786, 380],
  [1024, 300],
  [390, 720],
  [1280, 800],
];

let playwright;
try {
  playwright = await import("playwright");
} catch {
  console.error(
    "playwright is not installed. Run: npm i --no-save playwright && npx playwright install webkit",
  );
  process.exit(2);
}

const launcher = playwright[ENGINE];
if (!launcher) {
  console.error(`unknown CODDY_ENGINE ${ENGINE} (use webkit or chromium)`);
  process.exit(2);
}

const failures = [];

function check(label, ok, detail) {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail ? " " + detail : ""}`);
  if (!ok) {
    failures.push(label);
  }
}

// The same geometry read is taken twice per viewport: once on the dialog as it
// opens, once with the New folder modal open over it. The modal is a fixed
// overlay, so the browser's geometry should be unchanged behind it; what a
// short window can break is the modal card itself, which must stay whole
// inside the viewport at every height.
async function probe(page) {
  return page.evaluate(() => {
    const modal = document.querySelector(".workspace-modal");
    const list = document.querySelector(".workspace-modal-list");
    const open = document.querySelector('[data-testid="workspace-modal-open"]');
    const modalRect = modal.getBoundingClientRect();
    const openRect = open.getBoundingClientRect();
    return {
      clipped: modal.scrollHeight - modal.clientHeight,
      openInside:
        openRect.bottom <= modalRect.bottom + 0.5 &&
        openRect.top >= modalRect.top - 0.5,
      modalInViewport:
        modalRect.top >= -0.5 && modalRect.bottom <= innerHeight + 0.5,
      listOverflows: list.scrollHeight > list.clientHeight,
    };
  });
}

// A selected group used to push the primary action onto a third row.
async function projectScenario(browser) {
  for (const lang of ["ru", "en"]) {
    const page = await browser.newPage({
      viewport: { width: 428, height: 740 },
      // Keep the project's mock response in Playwright's route handler.
      serviceWorkers: "block",
    });
    await page.addInitScript(() =>
      localStorage.setItem("coddy_onboarding_tour_done", "1"),
    );
    await page.route("**/coddy/workspace/group?*", (route) =>
      route.fulfill({
        json: {
          id: "a".repeat(64),
          revision: "v1",
          name: "Storefront",
          folders: [
            {
              name: "api",
              path: "/projects/api",
              access: "workspace",
              instructions: "off",
            },
          ],
        },
      }),
    );
    await page.goto(`${URL_BASE}/?lang=${lang}`);
    const open = page.getByTestId("workspace-group-control");
    const footer = page.locator(".workspace-group-actions");
    await open.click();
    await footer.locator(".workspace-group-storage button").first().click();
    await footer
      .getByRole("button", {
        name: lang === "ru" ? "Применить" : "Apply",
      })
      .click();
    await open.click();
    for (const width of [428, 390, 320, 600, 820, 1280]) {
      await page.setViewportSize({ width, height: 740 });
      const fits = await footer.evaluate((bar) => {
        const buttons = [...bar.querySelectorAll("button")];
        if (buttons.length !== 4) return false;
        const bounds = bar.getBoundingClientRect();
        const style = getComputedStyle(bar);
        const left = bounds.left + parseFloat(style.paddingLeft);
        const right = bounds.right - parseFloat(style.paddingRight);
        const rects = buttons.map((b) => b.getBoundingClientRect());
        const label = document.createRange();
        label.selectNodeContents(buttons.at(-1));
        return (
          Math.abs(rects[0].left - left) <= 1 &&
          Math.abs(rects.at(-1).right - right) <= 1 &&
          rects.every((r) => Math.abs(r.top - rects[0].top) <= 1) &&
          bar.scrollWidth <= bar.clientWidth &&
          label.getClientRects().length === 1 &&
          buttons.every(
            (b) => b.scrollWidth <= b.clientWidth && b.offsetHeight >= 36,
          )
        );
      });
      check(
        `${ENGINE} ${lang} ${width}px project actions fit in one row`,
        fits,
      );
    }
    await page.close();
  }
}

// ------------------------------------------------------------------ System

const PANE = '.settings-scroll[data-settings-tab="status"]';
/** The always-drawn blocks of the tab, and the two a build with metrics adds. */
const SYSTEM_BLOCKS = {
  installation: '[data-testid="system-installation"]',
  subsystems: '[data-testid="system-subsystems"]',
  disk: '[data-testid="system-disk"]',
  activity: '[data-testid="system-activity"]',
  charts: ".system-charts",
  providers: ".system-table",
};
/** The heading a summary item takes the focus to, by the block it names. */
const HEADINGS = {
  installation: `${SYSTEM_BLOCKS.installation} .system-block-title`,
  subsystems: `${SYSTEM_BLOCKS.subsystems} .system-block-title`,
  disk: `${SYSTEM_BLOCKS.disk} .system-block-title`,
  providers: ".system-block > h3[id$='-providers']",
};
/** The block an attention code points at (systemStatus.ts, attentionItem). */
const ATTENTION_BLOCK = {
  restart_required: "subsystems",
  disk_low: "disk",
  subsystem_down: "subsystems",
  provider_failing: "providers",
  swarm_join_down: "subsystems",
};

/** The relay the crowded document cannot reach, and for how long. */
const CROWDED_RELAY = "relay.example:12346";
const CROWDED_RELAY_DOWN_MIN = 12;
/** The address the crowded document's HTTP server moves to after a restart. */
const CROWDED_PENDING = "0.0.0.0:12399";

/**
 * The server's document with something to say in every line of the summary:
 * a restart pending (and refused, with a long reason) with a listen address
 * that moves, a relay it has not been registered with for 12 minutes, a
 * permission and two questions waiting, and one attention item of each kind
 * the build can raise, in the order the server lists them. Only what the build
 * can have: a provider is failing only where there is a metrics view to name
 * one.
 */
function crowded(doc) {
  const attention = [
    { code: "restart_required" },
    { code: "disk_low" },
    { code: "subsystem_down", subsystem: "httpserver" },
  ];
  const out = {
    ...doc,
    restartRequired: true,
    restartRefused:
      "listen tcp 127.0.0.1:12345: bind: address already in use (another coddy serve holds the port)",
    prompts: { permission: 1, question: 2 },
    subsystems: doc.subsystems.map((sub) =>
      sub.kind === "httpserver" && !sub.pendingAddress
        ? { ...sub, pendingAddress: CROWDED_PENDING }
        : sub,
    ),
  };
  if (doc.metrics) {
    attention.push({
      code: "provider_failing",
      provider: "a-provider-with-a-rather-long-name",
    });
    out.metrics = {
      ...doc.metrics,
      providers: [
        {
          name: "a-provider-with-a-rather-long-name",
          attempts: 1204,
          failures: 40,
          meanSeconds: 6.1,
          lastFailureAt: new Date(Date.now() - 600000).toISOString(),
        },
        { name: "local", attempts: 3, failures: 0, meanSeconds: 0.4 },
      ],
    };
  }
  attention.push({
    code: "swarm_join_down",
    relay: CROWDED_RELAY,
    offlineSince: new Date(
      Date.parse(doc.generatedAt) - CROWDED_RELAY_DOWN_MIN * 60000,
    ).toISOString(),
  });
  out.attention = attention;
  return out;
}

/** Where the panel and the lines under test are, in the window's coordinates. */
function paneGeometry(sel) {
  const pane = document.querySelector(sel);
  if (!pane) return null;
  const box = (el) => {
    if (!el) return null;
    const r = el.getBoundingClientRect();
    return { top: r.top, bottom: r.bottom, left: r.left, right: r.right };
  };
  const blocks = [...pane.querySelectorAll(".system-blocks > .system-block")];
  return {
    pane: box(pane),
    footer: box(document.querySelector(".settings-footer-actions")),
    last: box(blocks[blocks.length - 1]),
    foot: box(pane.querySelector(".system-foot")),
    copy: box(pane.querySelector(".system-copy")),
    scrollTop: pane.scrollTop,
    travel: pane.scrollHeight - pane.clientHeight,
    sideways: pane.scrollWidth - pane.clientWidth,
    pageSideways:
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
    pageY: window.scrollY,
    viewport: { w: innerWidth, h: innerHeight },
  };
}

const round = (n) => Math.round(n * 10) / 10;
const where = (g, b) =>
  b
    ? `top ${round(b.top)} bottom ${round(b.bottom)} against the panel's ${round(g.pane.top)} to ${round(g.pane.bottom)}`
    : "not drawn";
/** Whole inside the panel's visible part and the window's width. */
const inside = (g, b) =>
  !!b &&
  b.top >= g.pane.top - 1 &&
  b.bottom <= g.pane.bottom + 1 &&
  b.left >= -0.5 &&
  b.right <= g.viewport.w + 0.5;

async function systemScenario(browser) {
  const res = await fetch(`${URL_BASE}/coddy/status`).catch(() => null);
  const live = res?.ok ? await res.json().catch(() => null) : null;
  if (live?.object !== "coddy.status") {
    check(
      `${ENGINE} System: the server answers GET /coddy/status`,
      false,
      `status ${res ? res.status : "no answer"} from ${URL_BASE}`,
    );
    return;
  }
  for (const [width, height] of VIEWPORTS) {
    for (const [variant, doc, answer] of [
      ["live document", live, null],
      ["crowded summary", crowded(live), crowded(live)],
    ]) {
      const at = `${ENGINE} ${width}x${height} System (${variant})`;
      const page = await browser.newPage({
        viewport: { width, height },
        // The script finds its controls and reads its lines in English; without
        // this the browser takes the machine's language and every string check
        // fails on a reader whose locale is not English.
        locale: "en-US",
      });
      page.on("pageerror", (err) =>
        check(`${at} no page error`, false, err.message),
      );
      if (answer) {
        // The status route answered from inside the page: a request that
        // WebKit issues while the page loads can slip past page.route().
        await page.addInitScript((body) => {
          const real = window.fetch;
          window.fetch = function (input, init) {
            const url = typeof input === "string" ? input : input.url;
            return /\/coddy\/status(\?|$)/.test(url)
              ? Promise.resolve(
                  new Response(body, {
                    status: 200,
                    headers: { "Content-Type": "application/json" },
                  }),
                )
              : real.call(this, input, init);
          };
        }, JSON.stringify(answer));
      }
      await page.goto(`${URL_BASE}/#/settings/status`, {
        waitUntil: "domcontentloaded",
      });
      await page.waitForSelector('[data-testid="system-section"]', {
        timeout: 15000,
      });
      await page.waitForFunction(
        () =>
          document
            .querySelector("[data-testid=system-summary]")
            ?.getAttribute("data-state") !== "pending",
        null,
        { timeout: 15000 },
      );
      await page.waitForTimeout(400);
      const read = () => page.evaluate(paneGeometry, PANE);

      // Every block the document asks for is drawn.
      const wanted = ["installation", "subsystems", "disk", "activity"].concat(
        doc.metrics ? ["charts", "providers"] : [],
      );
      const missing = [];
      for (const name of wanted) {
        if ((await page.locator(SYSTEM_BLOCKS[name]).count()) === 0)
          missing.push(name);
      }
      check(
        `${at} every block of the document is drawn (${wanted.join(", ")})`,
        missing.length === 0,
        `missing: ${missing.join(", ")}`,
      );

      // The panel scrolls to its end by the wheel, and only the panel does.
      let g = await read();
      if (!g) {
        check(`${at} the status panel is drawn`, false, PANE);
        await page.close();
        continue;
      }
      const pageBefore = g.pageY;
      if (g.travel > 1) {
        await page.mouse.move(
          (g.pane.left + g.pane.right) / 2,
          (g.pane.top + g.pane.bottom) / 2,
        );
        for (let i = 0; i < 60 && g.travel - g.scrollTop > 1; i++) {
          await page.mouse.wheel(0, 400);
          await page.waitForTimeout(40);
          g = await read();
        }
        await page.waitForTimeout(300);
        g = await read();
        check(
          `${at} the panel scrolls to its end by the wheel`,
          g.travel - g.scrollTop <= 1,
          `scrollTop ${round(g.scrollTop)} of ${round(g.travel)}`,
        );
        check(
          `${at} the page behind the panel stays still`,
          g.pageY === pageBefore,
          `page ${pageBefore} -> ${g.pageY}`,
        );
      } else {
        console.log(`skip ${at} the panel fits, nothing to scroll`);
      }
      check(
        `${at} the last block ends inside the panel`,
        g.last !== null &&
          g.last.bottom <= g.pane.bottom + 1 &&
          g.last.bottom > g.pane.top,
        where(g, g.last),
      );
      check(
        `${at} the line under the blocks is in sight at the end`,
        inside(g, g.foot),
        where(g, g.foot),
      );
      check(
        `${at} the panel ends above the drawer's buttons`,
        g.footer === null || g.pane.bottom <= g.footer.top + 1,
        g.footer
          ? `panel bottom ${round(g.pane.bottom)}, buttons top ${round(g.footer.top)}`
          : "",
      );
      check(
        `${at} nothing scrolls sideways`,
        g.sideways <= 0 && g.pageSideways <= 0,
        `panel ${g.sideways}px, page ${g.pageSideways}px`,
      );

      // The copy button, scrolled to wherever it is, is whole in the panel and
      // takes a pointer (Playwright's trial click does the hit test).
      const copy = page.locator(".system-copy");
      if ((await copy.count()) === 0) {
        console.log(
          `skip ${at} the status names no config file, no copy button`,
        );
      } else {
        await copy.scrollIntoViewIfNeeded();
        await page.waitForTimeout(300);
        g = await read();
        check(
          `${at} the copy button is in the panel's view`,
          inside(g, g.copy),
          where(g, g.copy),
        );
        const hit = await copy.click({ trial: true, timeout: 3000 }).then(
          () => "",
          (err) => String(err.message).split("\n")[0],
        );
        check(`${at} the copy button takes a pointer`, hit === "", hit);
      }

      // What the crowded document adds to the page: the moving listen address
      // and the relay line under Subsystems, the two prompt counts in
      // Activity. Each is drawn once, with its value, and can be scrolled to.
      if (answer) {
        const reach = async (label, locator, text) => {
          const n = await locator.count();
          if (n !== 1) {
            check(`${at} ${label} is drawn once`, false, `${n} found`);
            return;
          }
          const shown = (await locator.textContent())
            .replace(/\s+/g, " ")
            .trim();
          check(
            `${at} ${label} reads as the document says`,
            text.test(shown),
            shown,
          );
          await locator.scrollIntoViewIfNeeded();
          await page.waitForTimeout(250);
          const g = await read();
          const bb = await locator.boundingBox();
          const b = bb && {
            top: bb.y,
            bottom: bb.y + bb.height,
            left: bb.x,
            right: bb.x + bb.width,
          };
          check(
            `${at} ${label} is in the panel's view`,
            inside(g, b),
            where(g, b),
          );
        };
        const dd = (block, label) =>
          page
            .locator(`${SYSTEM_BLOCKS[block]} dt`, { hasText: label })
            .locator("xpath=following-sibling::dd[1]");
        await reach(
          "the HTTP server's pending address",
          page
            .locator(`${SYSTEM_BLOCKS.subsystems} dt`, {
              hasText: "HTTP server",
            })
            .locator("xpath=following-sibling::dd[1]"),
          new RegExp(
            `after restart.*${CROWDED_PENDING.replace(/\./g, "\\.")}|${CROWDED_PENDING.replace(/\./g, "\\.")}.*after restart`,
          ),
        );
        await reach(
          "the relay line under Subsystems",
          page.locator(`${SYSTEM_BLOCKS.subsystems} .system-relay`),
          new RegExp(
            `Not registered with the relay ${CROWDED_RELAY.replace(/\./g, "\\.")} for ${CROWDED_RELAY_DOWN_MIN}\\s?m`,
          ),
        );
        await reach(
          "the Awaiting permission row",
          dd("activity", "Awaiting permission"),
          /^1$/,
        );
        await reach(
          "the Awaiting an answer row",
          dd("activity", "Awaiting an answer"),
          /^2$/,
        );
        check(
          `${at} the summary names the relay among its items`,
          (await page
            .locator(".system-summary .system-link", {
              hasText: "Relay unreachable",
            })
            .count()) === 1,
        );
      }

      // Every item of the summary can be focused, and takes the focus to the
      // heading of its block, scrolled to, from either end of the panel.
      const items = [
        ...(doc.attention ?? []).map((a) => ATTENTION_BLOCK[a.code]),
        ...(doc.unavailable ?? []).map((n) =>
          n === "disk" ? "disk" : "installation",
        ),
      ];
      const links = page.locator(".system-summary .system-link");
      const shown = await links.count();
      check(
        `${at} the summary offers a button for each of its ${items.length} items`,
        shown === items.length,
        `${shown} buttons; the summary reads ${JSON.stringify(
          await page.evaluate(() => {
            const el = document.querySelector("[data-testid=system-summary]");
            return {
              state: el?.getAttribute("data-state"),
              text: el?.textContent.trim().slice(0, 160),
            };
          }),
        )}`,
      );
      for (let i = 0; i < Math.min(shown, items.length); i++) {
        const link = links.nth(i);
        const name = (await link.textContent()).trim();
        await page.evaluate(
          ({ pane, end }) => {
            const el = document.querySelector(pane);
            el.scrollTop = end ? el.scrollHeight : 0;
          },
          { pane: PANE, end: i % 2 === 0 },
        );
        await page.waitForTimeout(150);
        await link.focus();
        const focused = await page.evaluate(
          (text) =>
            document.activeElement?.classList.contains("system-link") &&
            document.activeElement.textContent.trim() === text,
          name,
        );
        check(`${at} "${name}" can be focused`, focused === true);
        await link.click();
        const heading = HEADINGS[items[i]];
        const landed = await page
          .waitForFunction(
            ({ sel, pane }) => {
              const h = document.querySelector(sel);
              if (!h || document.activeElement !== h) return false;
              const r = h.getBoundingClientRect();
              const p = document.querySelector(pane).getBoundingClientRect();
              return r.top >= p.top - 1 && r.bottom <= p.bottom + 1;
            },
            { sel: heading, pane: PANE },
            { timeout: 2500 },
          )
          .then(
            () => true,
            () => false,
          );
        let seen = "";
        if (!landed) {
          seen = await page.evaluate(
            ({ sel, pane }) => {
              const h = document.querySelector(sel);
              const a = document.activeElement;
              const p = document.querySelector(pane).getBoundingClientRect();
              const r = h?.getBoundingClientRect();
              return `the cursor is in ${a?.tagName.toLowerCase()}${a?.className ? "." + String(a.className).trim().split(/\s+/).join(".") : ""}; the heading is ${r ? `at ${Math.round(r.top)} to ${Math.round(r.bottom)}` : "not drawn"} in a panel from ${Math.round(p.top)} to ${Math.round(p.bottom)}`;
            },
            { sel: heading, pane: PANE },
          );
        }
        check(
          `${at} "${name}" takes the focus to the ${items[i]} heading, in sight`,
          landed,
          seen,
        );
      }
      await page.close();
    }
  }
}

// --------------------------------------------------------------- Wallpaper

// A chosen wallpaper has to be the viewport, fixed, with the conversation
// scrolling over it. Mobile WebKit ignores `background-attachment: fixed`, and
// on the stacked shell the root's box is the whole document, so a picture
// painted as the root's background was sized by `cover` to a page several
// screens tall: one magnified fragment of it stood on screen and stretched
// further as the conversation grew (reported on iOS Safari). A desktop context
// does not show it - this scenario needs a phone's descriptor, which is why it
// is here and not in the width loop above.

/** A 400x400 picture whose centre is the only white in it. */
const PROBE_WALLPAPER = `data:image/svg+xml;base64,${Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="400">' +
    '<rect width="400" height="400" fill="#102030"/>' +
    '<rect x="0" y="0" width="200" height="200" fill="#e11d48"/>' +
    '<rect x="200" y="0" width="200" height="200" fill="#f59e0b"/>' +
    '<rect x="0" y="200" width="200" height="200" fill="#22c55e"/>' +
    '<rect x="200" y="200" width="200" height="200" fill="#3b82f6"/>' +
    '<circle cx="200" cy="200" r="40" fill="#ffffff"/></svg>',
).toString("base64")}`;

/** The one pixel of a screenshot, as `r,g,b`. PNG, 8 bits, not interlaced. */
function pixelOf(png) {
  let at = 8;
  let colour = 6;
  const parts = [];
  while (at < png.length) {
    const size = png.readUInt32BE(at);
    const kind = png.toString("ascii", at + 4, at + 8);
    const body = png.subarray(at + 8, at + 8 + size);
    if (kind === "IHDR") colour = body[9];
    if (kind === "IDAT") parts.push(body);
    at += size + 12;
  }
  // One pixel is one scanline, and every filter resolves to the raw bytes when
  // there is neither a pixel to the left nor a row above.
  const raw = zlib.inflateSync(Buffer.concat(parts));
  const channels = colour === 2 ? 3 : 4;
  const px = raw.subarray(1, 1 + channels);
  return { r: px[0], g: px[1], b: px[2] };
}

const near = (px, r, g, b) =>
  Math.abs(px.r - r) < 24 && Math.abs(px.g - g) < 24 && Math.abs(px.b - b) < 24;

async function pixelAt(page, x, y) {
  return pixelOf(
    await page.screenshot({
      clip: { x, y, width: 1, height: 1 },
      scale: "css",
    }),
  );
}

async function wallpaperScenario(browser) {
  const phone = playwright.devices["iPhone 13"];
  if (!phone) {
    check("a phone descriptor is available", false);
    return;
  }
  const context = await browser.newContext({ ...phone, locale: "en-US" });
  const page = await context.newPage();
  await page.goto(URL_BASE, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(1500);
  await page.evaluate((picture) => {
    const html = document.documentElement;
    html.dataset.wallpaper = "true";
    html.style.setProperty("--coddy-wallpaper", `url("${picture}")`);
    // The dimming is the reader's; this scenario is about where the picture is.
    html.style.setProperty("--coddy-wallpaper-dim", "0%");
    // A page several screens tall, which is what a conversation becomes and
    // what the defect needed: the root's box, and with it a `cover` picture
    // painted as its background, grows with the document.
    const tall = document.createElement("div");
    tall.style.height = "4000px";
    tall.setAttribute("data-wallpaper-probe-spacer", "");
    document.body.append(tall);
    // The app itself is taken out of the way: this scenario reads where the
    // picture is painted, and the composer and the hero stand over the middle
    // of the viewport. The spacer keeps the page as tall as it was.
    document.getElementById("root").style.display = "none";
  }, PROBE_WALLPAPER);
  await page.waitForTimeout(400);

  const at = `${ENGINE} ${phone.viewport.width}x${phone.viewport.height} phone`;
  const layer = await page.evaluate(() => {
    const style = getComputedStyle(document.documentElement, "::before");
    return {
      position: style.position,
      width: parseFloat(style.width),
      height: parseFloat(style.height),
      viewport: { width: innerWidth, height: innerHeight },
      document: document.documentElement.scrollHeight,
    };
  });
  check(
    `${at} the page is several screens tall, as a conversation is`,
    layer.document > layer.viewport.height * 3,
    `${layer.document}px over a ${layer.viewport.height}px viewport`,
  );
  check(
    `${at} the wallpaper is painted on a fixed layer`,
    layer.position === "fixed",
    `position=${layer.position}`,
  );
  check(
    `${at} that layer is the viewport and not the document`,
    Math.abs(layer.width - layer.viewport.width) <= 0.5 &&
      Math.abs(layer.height - layer.viewport.height) <= 0.5,
    `${layer.width}x${layer.height}, viewport ${layer.viewport.width}x${layer.viewport.height}, document ${layer.document}px tall`,
  );

  // What the person sees: the picture's centre at the viewport's centre, its
  // quadrants around it. Sized to the document instead, the centre of the
  // viewport lands somewhere inside one magnified quadrant.
  const { width: w, height: h } = layer.viewport;
  const centre = await pixelAt(page, Math.round(w / 2), Math.round(h / 2));
  check(
    `${at} the picture's centre is the viewport's centre`,
    near(centre, 255, 255, 255),
    `rgb(${centre.r}, ${centre.g}, ${centre.b})`,
  );
  const quadrants = [
    ["top left", 4, 4, [225, 29, 72]],
    ["top right", w - 5, 4, [245, 158, 11]],
    ["bottom left", 4, h - 5, [34, 197, 94]],
    ["bottom right", w - 5, h - 5, [59, 130, 246]],
  ];
  for (const [name, x, y, rgb] of quadrants) {
    const px = await pixelAt(page, x, y);
    check(
      `${at} the ${name} corner shows the picture's ${name} quarter`,
      near(px, ...rgb),
      `rgb(${px.r}, ${px.g}, ${px.b})`,
    );
  }

  // And it stays where it is while the conversation scrolls over it.
  const before = await page.evaluate(() => scrollY);
  await page.evaluate(() => scrollBy(0, 400));
  await page.waitForTimeout(400);
  const moved = (await page.evaluate(() => scrollY)) !== before;
  const after = await pixelAt(page, Math.round(w / 2), Math.round(h / 2));
  check(
    `${at} the picture does not move with the page`,
    moved && near(after, 255, 255, 255),
    moved
      ? `rgb(${after.r}, ${after.g}, ${after.b})`
      : "the page did not scroll",
  );

  await context.close();
}

const browser = await launcher.launch();
try {
  for (const [width, height] of VIEWPORTS) {
    const page = await browser.newPage({
      viewport: { width, height },
      // The script finds its controls and reads its lines in English; without
      // this the browser takes the machine's language and every string check
      // fails on a reader whose locale is not English.
      locale: "en-US",
    });
    await page.goto(URL_BASE, { waitUntil: "domcontentloaded" });
    await page.waitForTimeout(1200);
    await page.click('[data-testid="composer-workspace-chip"]');
    await page.waitForTimeout(300);
    await page.click('[data-testid="workspace-open-folder"]');
    await page.waitForSelector('[data-testid="workspace-folder-modal"]');
    await page.waitForTimeout(400);
    if (FOLDER) {
      await page.fill('[data-testid="workspace-modal-path"]', FOLDER);
      await page.press('[data-testid="workspace-modal-path"]', "Enter");
      await page.waitForTimeout(700);
    }

    const geometry = await probe(page);

    const at = `${ENGINE} ${width}x${height}`;
    // The dialog clips at its rounded corners, so anything laid out past its
    // height cap is unreachable: there is no scrollport around the chrome.
    check(
      `${at} dialog does not clip its own chrome`,
      geometry.clipped <= 0,
      `clipped=${geometry.clipped}px`,
    );
    check(`${at} Open button stays inside the dialog`, geometry.openInside);
    check(
      `${at} dialog stays inside the visible viewport`,
      geometry.modalInViewport,
    );

    if (geometry.listOverflows) {
      // A wheel gesture that runs past the last folder must stay in the list
      // instead of scrolling the page behind the modal.
      const box = await page.locator(".workspace-modal-list").boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      const pageBefore = await page.evaluate(() => window.scrollY);
      await page.mouse.wheel(0, 300);
      // Playwright returns from wheel before the browser applies the scroll.
      const scrolled = await page
        .waitForFunction(
          () => document.querySelector(".workspace-modal-list").scrollTop > 0,
          null,
          { timeout: 5000 },
        )
        .catch((error) => {
          if (error instanceof playwright.errors.TimeoutError) return null;
          throw error;
        });
      check(`${at} folder list scrolls on wheel`, Boolean(scrolled));

      for (let i = 0; i < 24; i++) {
        await page.mouse.wheel(0, 400);
        await page.waitForTimeout(40);
      }
      await page.waitForTimeout(300);
      const after = await page.evaluate(() => window.scrollY);
      check(
        `${at} overscroll stays in the dialog`,
        after === pageBefore,
        `page ${pageBefore} -> ${after}`,
      );
    } else {
      console.log(
        `skip ${at} list fits, no scroll assertions (set CODDY_FOLDER)`,
      );
    }

    // A slash cannot occur in a folder name. The parent row and the status
    // must fit both before and with the new-folder modal open.
    const toggle = page.getByTestId("workspace-modal-filter-toggle");
    const pathBox = await page
      .getByTestId("workspace-modal-path")
      .boundingBox();
    const toggleBox = await toggle.boundingBox();
    check(
      `${at} filter button lines up with the path`,
      pathBox &&
        toggleBox &&
        pathBox.y === toggleBox.y &&
        pathBox.height === toggleBox.height,
    );
    await toggle.click();
    await page.getByTestId("workspace-modal-filter").fill("/");
    const status = page.getByTestId("workspace-modal-no-match");
    await status.filter({ hasText: "No folders match" }).waitFor();
    const checkStatus = async (label) => {
      const fits = await status.evaluate((el) => {
        const list = el.parentElement;
        return list.scrollHeight <= list.clientHeight;
      });
      check(`${at} ${label}: no-match status fits without scrolling`, fits);
    };
    await checkStatus("filter");
    await page.click('[data-testid="workspace-modal-new-folder"]');
    await page.waitForSelector(
      '[data-testid="workspace-modal-new-folder-name"]',
    );
    await page.waitForTimeout(200);
    const withModal = await probe(page);
    check(
      `${at} new folder modal open: dialog does not clip its own chrome`,
      withModal.clipped <= 0,
      `clipped=${withModal.clipped}px`,
    );
    check(
      `${at} new folder modal open: Open button stays inside the dialog`,
      withModal.openInside,
    );
    check(
      `${at} new folder modal open: dialog stays inside the visible viewport`,
      withModal.modalInViewport,
    );
    const cardInside = await page.evaluate(() => {
      const form = document.querySelector(
        '[data-testid="workspace-modal-create-form"]',
      );
      const card = form?.closest(".git-dialog");
      const name = document.querySelector(
        '[data-testid="workspace-modal-new-folder-name"]',
      );
      const create = document.querySelector(
        '[data-testid="workspace-modal-new-folder-create"]',
      );
      if (!card || !name || !create) {
        return {
          found: false,
          inViewport: false,
          createInside: false,
          nameVisible: false,
        };
      }
      const cardRect = card.getBoundingClientRect();
      const nameRect = name.getBoundingClientRect();
      const createRect = create.getBoundingClientRect();
      return {
        found: true,
        // The card is a fixed overlay, so it must be whole inside the
        // visible viewport at every height, shortest included.
        inViewport:
          cardRect.top >= -0.5 &&
          cardRect.bottom <= innerHeight + 0.5 &&
          cardRect.left >= -0.5 &&
          cardRect.right <= innerWidth + 0.5,
        createInside:
          createRect.right <= cardRect.right + 0.5 &&
          createRect.bottom <= cardRect.bottom + 0.5,
        nameVisible:
          nameRect.width > 0 &&
          nameRect.height > 0 &&
          nameRect.top >= cardRect.top - 0.5 &&
          nameRect.bottom <= cardRect.bottom + 0.5,
      };
    });
    check(
      `${at} new folder modal open: create form card is found`,
      cardInside.found,
    );
    check(
      `${at} new folder modal open: card stays inside the visible viewport`,
      cardInside.inViewport,
    );
    check(
      `${at} new folder modal open: name field is visible inside the card`,
      cardInside.nameVisible,
    );
    check(
      `${at} new folder modal open: Create folder stays inside the card`,
      cardInside.createInside,
    );

    await checkStatus("new folder modal open");
    await page.close();
  }
  await projectScenario(browser);
  await systemScenario(browser);
  await wallpaperScenario(browser);
} finally {
  await browser.close();
}

if (failures.length > 0) {
  console.error(`\n${failures.length} check(s) failed`);
  process.exit(1);
}
console.log("\nall checks passed");
