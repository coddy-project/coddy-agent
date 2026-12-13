#!/usr/bin/env node
/**
 * Mobile context popover geometry against a running Coddy UI with a disposable
 * nonempty conversation. From external/ui:
 *   CODDY_URL=http://127.0.0.1:18081 CODDY_SESSION=sess_example node scripts/context-popover-check.mjs
 * Set CODDY_ENGINE=webkit (default chromium), CODDY_BROWSER_PATH for a local
 * Chromium, and CODDY_SCREENSHOT_DIR=/tmp/context-popover to save evidence.
 * Install Playwright's browser with `npx playwright install chromium webkit`.
 */
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { chromium, webkit } from "playwright";

const base = (process.env.CODDY_URL || "http://127.0.0.1:18081").replace(
  /\/+$/,
  "",
);
const session = process.env.CODDY_SESSION;
const engine = process.env.CODDY_ENGINE || "chromium";
const launcher = { chromium, webkit }[engine];
if (
  !session ||
  !launcher ||
  (process.env.CODDY_BROWSER_PATH && engine !== "chromium")
) {
  console.error(
    "Set CODDY_SESSION to a disposable nonempty conversation; CODDY_ENGINE must be chromium or webkit (CODDY_BROWSER_PATH is Chromium-only).",
  );
  process.exit(2);
}
const screenshots = process.env.CODDY_SCREENSHOT_DIR;
if (screenshots) await mkdir(screenshots, { recursive: true });
const browser = await launcher.launch(
  process.env.CODDY_BROWSER_PATH
    ? { executablePath: process.env.CODDY_BROWSER_PATH }
    : {},
);
const failures = [];
function check(label, ok, details = "") {
  console.log(`${ok ? "ok  " : "FAIL"} ${label} ${details}`);
  if (!ok) failures.push(label);
}
try {
  for (const [width, height] of [
    [390, 844],
    [320, 568],
    [568, 320],
  ]) {
    for (const expanded of [false, true]) {
      const label = `${engine} ${width}x${height} ${expanded ? "expanded" : "normal"}`;
      const context = await browser.newContext({
        viewport: { width, height },
        hasTouch: true,
        isMobile: true,
      });
      try {
        const page = await context.newPage();
        const statsLoaded = page.waitForResponse((response) =>
          response.url().includes(`/coddy/sessions/${session}/stats`),
        );
        await page.goto(`${base}/?lang=en#/s/${encodeURIComponent(session)}`, {
          waitUntil: "domcontentloaded",
        });
        await statsLoaded;
        await page.waitForTimeout(1000);
        await page.locator("#composer").waitFor();
        await page.locator(".composer-context-tip-host").waitFor();
        if (expanded) {
          await page.locator("#composer").fill("A long draft\n".repeat(30));
          const expandButton = page.locator('[data-testid="composer-expand"]');
          try {
            await expandButton.tap({ timeout: 3000 });
          } catch {
            check(`${label} expand control accepts a tap`, false);
            await expandButton.evaluate((el) => el.click());
          }
          await page.waitForFunction(
            () =>
              document
                .querySelector('[data-testid="composer-expand"]')
                ?.getAttribute("aria-pressed") === "true",
          );
        }
        await page.locator(".composer-context-tip-host").tap();
        const panel = page.locator('[data-testid="context-breakdown-popover"]');
        await panel.waitFor();
        console.log(
          `${label} panel: ${JSON.stringify(await panel.innerText())}`,
        );
        await page
          .locator('[data-testid="context-breakdown-row-subagents"]')
          .waitFor({ timeout: 5000 });
        if (screenshots)
          await page.screenshot({
            path: join(
              screenshots,
              `${engine}-${width}x${height}-${expanded ? "expanded" : "normal"}.png`,
            ),
          });
        const g = await page.evaluate(() => {
          const box = (selector) => {
            const el = document.querySelector(selector);
            if (!el) throw new Error(`Missing ${selector}`);
            const r = el.getBoundingClientRect();
            return { top: r.top, bottom: r.bottom };
          };
          const scroller = document.querySelector(
            ".context-breakdown-menu-scroll",
          );
          return {
            panel: box('[data-testid="context-breakdown-popover"]'),
            bar: box(".composer-bar"),
            nav: box(".rail-pill"),
            scrollHeight: scroller.scrollHeight,
            clientHeight: scroller.clientHeight,
          };
        });
        check(
          `${label} bottom at controls separator`,
          Math.abs(g.panel.bottom - g.bar.top) <= 1,
          JSON.stringify(g),
        );
        check(
          `${label} top below navigation`,
          g.panel.top >= g.nav.bottom - 1,
          JSON.stringify(g),
        );
        if (height <= 320) {
          check(
            `${label} uses the available height`,
            g.scrollHeight <= g.clientHeight ||
              g.panel.top <= g.nav.bottom + 12,
            JSON.stringify(g),
          );
          const scroll = await page
            .locator(".context-breakdown-menu-scroll")
            .evaluate((el) => {
              el.scrollTop = el.scrollHeight;
              return {
                scrollTop: el.scrollTop,
                max: el.scrollHeight - el.clientHeight,
              };
            });
          check(
            `${label} short viewport scrolls to the end`,
            scroll.max > 0 && scroll.scrollTop >= scroll.max - 1,
            JSON.stringify(scroll),
          );
        }
      } catch (error) {
        check(`${label} setup and interaction`, false, String(error));
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}
if (failures.length) {
  console.error(`\n${failures.length} check(s) failed`);
  process.exitCode = 1;
} else console.log("\nall checks passed");
