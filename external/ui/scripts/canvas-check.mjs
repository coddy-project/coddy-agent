#!/usr/bin/env node
/**
 * Canvas check: a .canvas file of a chat's workspace as a tab of the Files
 * window, driven in a real browser against the real binary and reached
 * through a swarm relay, the path a remote operator takes
 * (docs/features/canvas.md).
 *
 * A scripted OpenAI-compatible model puts a shop page of the workspace on the
 * canvas with canvas_show, edits its script on request and reads the browser's
 * report with canvas_inspect. The page is an ES module counter. The check
 * starts a node that asks for a bearer token and a relay that asks for a
 * client token, and the browser talks to the node through the relay's mount
 * only. It checks that:
 *
 *   - the Files window opens by itself on canvas/site.canvas, the file the
 *     agent's page was put on, with the prompt bar under the board;
 *   - the page's module script runs (a click counts), in an opaque origin:
 *     the parent's document is out of reach, localStorage is the bridge's
 *     in-memory stand-in;
 *   - a fetch from the page to the node's API through the relay is refused;
 *   - a pick in Comment mode becomes the prompt of the chat;
 *   - the page's console error reaches canvas_inspect;
 *   - an edit of the page's script reloads its frame and leaves another alone;
 *   - a page that navigates away shows "This page left the canvas" and its old
 *     address stops working;
 *   - opened as a tab of its own, a frame's address is still sandboxed, and an
 *     open node (no token, no sign-in) refuses its request while a client
 *     without an Origin is served (the control). The binary never runs a
 *     relay without a client token (it generates one for the run), so an open
 *     relay is the Go tests' case (external/swarm/canvas_capability_test.go);
 *   - the wheel zooms the board at the pointer and a pan or a zoom draws
 *     nothing again, with the window opaque while a board shows;
 *   - the window at every tier of the grid, in English and Russian;
 *   - an Obsidian canvas (design/shop.canvas, JSON Canvas) opened in the
 *     Files window: it becomes the chat's canvas, its page waits for the
 *     person until they let the board's pages run, then runs as a frame
 *     through the relay, its text card, note, link, group and edges are
 *     drawn, a dragged card and a frame resized from its menu move in the file
 *     with the keys Coddy does not know kept, an edit of the file elsewhere
 *     shows on the open board, and Preview shows the file's JSON;
 *   - double-click creates and edits a card, blur saves, and Undo restores
 *     its Markdown; Draw saves a sketch that renders after reload at desktop
 *     and phone widths, and two fingers pan without drawing (Chromium);
 *   - Ask Coddy on a saved sketch submits a bounded PNG to a vision model,
 *     and the scripted Mermaid answer renders as an image in the chat.
 *
 * With CODDY_SHOTS_DIR set, the documentation's screenshots are taken on a
 * plain node without a relay or a token.
 *
 * Usage, from the repository root:
 *   make build TAGS="http ui swarm"
 *   cd external/ui
 *   npm i --no-save playwright && npx playwright install chromium   # once
 *   CODDY_BIN=../../build/coddy npm run check:canvas
 *
 * Environment:
 *   CODDY_BIN           the binary (default ../../build/coddy from external/ui)
 *   CODDY_ENGINE        chromium (default), webkit or firefox
 *   CODDY_BROWSER_PATH  an installed Chromium instead of Playwright's download
 *   CODDY_CANVAS_CASE  ask to run only the saved-sketch prompt scenario
 *   CODDY_PORT_BASE     first of eight loopback ports (default 19930)
 *   CODDY_SHOTS_DIR     write the screenshots of the run there (docs and PR)
 *   CODDY_E2E_KEEP=1    leave the stand running after the checks, for a look
 */

import { spawn } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const BIN = path.resolve(
  process.env.CODDY_BIN || path.join(here, "../../../build/coddy"),
);
const BROWSER_PATH = process.env.CODDY_BROWSER_PATH || "";
const ENGINE = process.env.CODDY_ENGINE || "chromium";
const PORT_BASE = Number(process.env.CODDY_PORT_BASE || 19930);
const SHOTS = process.env.CODDY_SHOTS_DIR || "";
const KEEP = process.env.CODDY_E2E_KEEP === "1";
const ASK_ONLY = process.env.CODDY_CANVAS_CASE === "ask";

const failures = [];
function check(label, ok, detail = "") {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail ? " " + detail : ""}`);
  if (!ok) failures.push(label);
  return ok;
}

let playwright;
try {
  playwright = await import("playwright");
} catch {
  console.error(
    "playwright is not installed. Run: npm i --no-save playwright && npx playwright install chromium",
  );
  process.exit(2);
}
if (!fs.existsSync(BIN)) {
  console.error(
    `${BIN} not found; build it with: make build TAGS="http ui swarm"`,
  );
  process.exit(2);
}

const MODEL_PORT = PORT_BASE;
const NODE_PORT = PORT_BASE + 1;
const RELAY_PORT = PORT_BASE + 2;
const OPEN_NODE_PORT = PORT_BASE + 3;
const SHOTS_NODE_PORT = PORT_BASE + 5;
// A refused connection leaves WebKit on leave.html. Navigate to a real
// document on a different origin so every engine commits the navigation.
const OUTSIDE = `http://127.0.0.1:${MODEL_PORT}/left`;
const NODE = `http://127.0.0.1:${NODE_PORT}`;
const RELAY = `http://127.0.0.1:${RELAY_PORT}`;
const OPEN_NODE = `http://127.0.0.1:${OPEN_NODE_PORT}`;
const SHOTS_NODE = `http://127.0.0.1:${SHOTS_NODE_PORT}`;
const NODE_TOKEN = "canvas-check-node-token";
const RELAY_TOKEN = "canvas-check-client-token";
const MOUNT = `${RELAY}/swarm/nodes/node`;

// ------------------------------------------------------------- workspace

const APP_JS = `let n = 0;
const out = document.getElementById("count");
document.getElementById("add").addEventListener("click", () => {
  n += 1;
  out.textContent = "count: " + n;
});
console.error("boom: the cart service is not configured");
`;

const APP_JS_EDITED = APP_JS.replace("Add to cart", "Buy").replace(
  'document.getElementById("add")',
  'document.getElementById("add").textContent = "Buy";\ndocument.getElementById("add")',
);

// A board as Obsidian writes it: a group, a text card with a key of
// Obsidian's own, a note file, a link, the shop page as a file node, edges.
const OBSIDIAN_CANVAS = `{
	"nodes":[
		{"id":"b1a2c3d4e5f60789","type":"group","x":-760,"y":-80,"width":700,"height":980,"label":"Brief","color":"5"},
		{"id":"c0ffee0000000001","type":"text","text":"## Checkout\\nTwo steps: **cart**, then *pay*.","x":-720,"y":-20,"width":620,"height":200,"color":"4","styleAttributes":{"textAlign":"left"}},
		{"id":"c0ffee0000000002","type":"file","file":"notes/brief.md","x":-720,"y":240,"width":620,"height":300},
		{"id":"c0ffee0000000003","type":"link","url":"https://jsoncanvas.org/","x":-720,"y":600,"width":620,"height":160},
		{"id":"5b0a0c0d0e0f1011","type":"file","file":"site/index.html","x":0,"y":0,"width":1280,"height":800}
	],
	"edges":[
		{"id":"e0e0e0e0e0e0e001","fromNode":"c0ffee0000000001","fromSide":"right","toNode":"5b0a0c0d0e0f1011","toSide":"left","label":"opens","color":"4"},
		{"id":"e0e0e0e0e0e0e002","fromNode":"c0ffee0000000002","toNode":"c0ffee0000000001"}
	]
}
`;

const EDIT_CARD_ID = "c0ffee0000000606";
const EDIT_CARD_TEXT = "## Checkout\nReview the order before paying.";
const EDIT_BOARD = JSON.stringify({
  nodes: [
    {
      id: EDIT_CARD_ID,
      type: "text",
      text: EDIT_CARD_TEXT,
      x: 0,
      y: 0,
      width: 280,
      height: 140,
      color: "4",
    },
  ],
  edges: [],
});

const ASK_BOARD = "design/ask.canvas";
const ASK_SKETCH = {
  id: "c0ffee0000000607",
  type: "file",
  file: "design/sketches/ask-1.svg",
  x: 0,
  y: 0,
  width: 3200,
  height: 1600,
  coddy: { sketch: true },
};
const ASK_TEXT = "Make the sketched checkout into a Mermaid diagram";
const ASK_MERMAID = "```mermaid\nflowchart LR\n  Cart --> Receipt\n```";
const VISION_MODEL = "stub/coddy-demo-vision";

// A persisted sketch in the saver’s on-disk format. Its board units force a
// resize on send, regardless of the viewport or the current board zoom.
function seedAskSketch(dir) {
  const shapes = JSON.stringify([
    {
      kind: "pen",
      color: "#ffffff",
      width: 24,
      points: [
        { x: 120, y: 800 },
        { x: 1600, y: 800 },
        { x: 3080, y: 800 },
      ],
    },
  ]);
  fs.mkdirSync(path.join(dir, "design/sketches"), { recursive: true });
  fs.writeFileSync(
    path.join(dir, ASK_SKETCH.file),
    `<svg xmlns="http://www.w3.org/2000/svg" width="3200" height="1600" viewBox="0 0 3200 1600" data-coddy-sketch="1" data-coddy-over="[]" data-coddy-shapes='${shapes}'><path d="M120 800 H3080" fill="none" stroke="#ffffff" stroke-width="24"/></svg>`,
  );
  fs.writeFileSync(
    path.join(dir, ASK_BOARD),
    JSON.stringify({ nodes: [ASK_SKETCH], edges: [] }),
  );
}

function seedWorkspace(dir) {
  const files = {
    "site/index.html": `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Shop</title>
<style>
  body { font-family: system-ui, sans-serif; margin: 0; background: #f6f7fb; color: #1f2430; }
  header { display: flex; justify-content: space-between; align-items: center; padding: 18px 40px; background: #fff; box-shadow: 0 1px 0 #e6e8ef; }
  .logo { font-weight: 700; font-size: 20px; }
  nav a { margin-left: 22px; color: #4a5160; text-decoration: none; }
  main { padding: 56px 40px; max-width: 960px; }
  .hero { font-size: 44px; line-height: 1.1; margin: 0 0 14px; }
  .lead { font-size: 18px; color: #4a5160; margin: 0 0 28px; max-width: 560px; }
  button { font-size: 17px; padding: 12px 22px; border-radius: 12px; border: 0; background: #4f46e5; color: #fff; cursor: pointer; }
  #count { margin: 18px 0 0; color: #4a5160; }
  .cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 16px; margin-top: 48px; }
  .card { background: #fff; border-radius: 14px; padding: 18px; box-shadow: 0 1px 2px #0001; }
  @media (max-width: 600px) { header, main { padding-left: 20px; padding-right: 20px; } .hero { font-size: 32px; } nav { display: none; } }
</style>
<script type="module" src="app.js"></script>
</head>
<body>
<header><span class="logo">Acme</span><nav><a href="#">Catalog</a><a href="#">About</a><a href="leave.html">Leave</a></nav></header>
<main>
<h1 class="hero">Welcome to the shop</h1>
<p class="lead">Everything for the workshop, delivered tomorrow.</p>
<button id="add">Add to cart</button>
<p id="count">count: 0</p>
<div class="cards"><div class="card">Hammer</div><div class="card">Saw</div><div class="card">Drill</div></div>
</main>
</body>
</html>
`,
    "site/app.js": APP_JS,
    "site/leave.html": `<!doctype html><title>away</title><script>location.href = ${JSON.stringify(OUTSIDE)};</script>`,
    "site/.env": "SECRET=never-served\n",
    "other/index.html": `<!doctype html><html><head><title>Other</title><style>body{font-family:system-ui;margin:40px}</style></head><body><h1>Other page</h1></body></html>`,
    "notes/brief.md":
      "# Brief\n\nA shop for the workshop: **three** products, one checkout.\n",
    "design/shop.canvas": OBSIDIAN_CANVAS,
    "design/edit.canvas": EDIT_BOARD,
    "design/draw-1280.canvas": EDIT_BOARD,
    "design/draw-390.canvas": EDIT_BOARD,
    // A board whose second page takes the focus while it is off screen
    // (issue #679); the check calls B's focus() itself, once A fills the board.
    "focus/a.html": `<!doctype html><title>A</title><style>body{margin:0;height:100vh;display:grid;place-items:center;background:#1e3a5f;color:#fff;font:600 64px system-ui}</style><p>Page A</p>`,
    "focus/b.html": `<!doctype html><title>B</title><style>body{margin:0;height:100vh;display:grid;place-items:center;align-content:center;gap:24px;background:#5f1e3a;color:#fff;font:600 64px system-ui}input{font:24px system-ui;padding:8px}</style><p>Page B</p><input placeholder="B's field">`,
    "focus/focus.canvas": JSON.stringify({
      nodes: [
        {
          id: "aaaaaaaaaaaaaaaa",
          type: "file",
          file: "focus/a.html",
          x: 0,
          y: 0,
          width: 800,
          height: 600,
        },
        {
          id: "bbbbbbbbbbbbbbbb",
          type: "file",
          file: "focus/b.html",
          x: 3000,
          y: 2000,
          width: 800,
          height: 600,
        },
      ],
      edges: [],
    }),
  };
  for (const [rel, body] of Object.entries(files)) {
    const p = path.join(dir, rel);
    fs.mkdirSync(path.dirname(p), { recursive: true });
    fs.writeFileSync(p, body);
  }
}

// ------------------------------------------------------------------ model

const model = { requests: [] };

function textOf(m) {
  return typeof m.content === "string"
    ? m.content
    : Array.isArray(m.content)
      ? m.content.map((p) => p.text || "").join("")
      : "";
}

/** The messages of the turn being answered: after the last assistant answer
 *  that called no tool. */
function currentTurn(messages) {
  let start = 0;
  messages.forEach((m, i) => {
    if (m.role === "assistant" && !(m.tool_calls && m.tool_calls.length))
      start = i + 1;
  });
  return messages.slice(start);
}

function startModel(port) {
  const server = http.createServer((req, res) => {
    if (req.url === "/left") {
      res.writeHead(200, { "Content-Type": "text/html" });
      res.end("<!doctype html><title>Outside the canvas</title>");
      return;
    }
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", async () => {
      if (req.url.endsWith("/models")) {
        res.writeHead(200, {
          "Content-Type": "application/json",
          Connection: "close",
        });
        res.end(
          JSON.stringify({
            object: "list",
            data: ["coddy-demo", "coddy-demo-vision"].map((id) => ({
              id,
              object: "model",
            })),
          }),
        );
        return;
      }
      let parsed = {};
      try {
        parsed = JSON.parse(body || "{}");
      } catch {
        // not JSON
      }
      const messages = parsed.messages || [];
      model.requests.push(messages);
      const turn = currentTurn(messages);
      const asked = turn
        .filter((m) => m.role === "user")
        .map(textOf)
        .join("\n");
      const results = turn.filter((m) => m.role === "tool").length;
      let tool = null;
      let answer = "Noted.";
      if (asked.includes(ASK_TEXT)) {
        answer = ASK_MERMAID;
      } else if (/show the shop on the canvas/i.test(asked)) {
        if (results === 0)
          tool = {
            name: "canvas_show",
            args: { path: "site/index.html", title: "Shop" },
          };
        else answer = "The shop is on the canvas.";
      } else if (/say buy/i.test(asked)) {
        if (results === 0)
          tool = {
            name: "write",
            args: { path: "site/app.js", content: APP_JS_EDITED },
          };
        else answer = "The button says Buy now.";
      } else if (/check the canvas/i.test(asked)) {
        if (results === 0)
          tool = { name: "canvas_inspect", args: { wait_seconds: 3 } };
        else answer = "The cart service throws on load.";
      }
      if (!parsed.stream) {
        res.writeHead(200, {
          "Content-Type": "application/json",
          Connection: "close",
        });
        res.end(
          JSON.stringify({
            id: "x",
            object: "chat.completion",
            model: "coddy-demo",
            choices: [
              {
                index: 0,
                finish_reason: "stop",
                message: { role: "assistant", content: "Canvas" },
              },
            ],
            usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
          }),
        );
        return;
      }
      res.writeHead(200, {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-cache",
        Connection: "close",
      });
      const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
      const chunk = (delta, finish = null) => ({
        id: "x",
        object: "chat.completion.chunk",
        model: "coddy-demo",
        choices: [{ index: 0, delta, finish_reason: finish }],
      });
      send(chunk({ role: "assistant", content: "" }));
      if (tool) {
        send(
          chunk({
            tool_calls: [
              {
                index: 0,
                id: `call_${tool.name}_${model.requests.length}`,
                type: "function",
                function: {
                  name: tool.name,
                  arguments: JSON.stringify(tool.args),
                },
              },
            ],
          }),
        );
        send(chunk({}, "tool_calls"));
      } else {
        for (const piece of answer.split(" ")) {
          await new Promise((r) => setTimeout(r, 15));
          send(chunk({ content: piece + " " }));
        }
        send(chunk({}, "stop"));
      }
      send({
        id: "x",
        object: "chat.completion.chunk",
        model: "coddy-demo",
        choices: [],
        usage: { prompt_tokens: 1, completion_tokens: 3, total_tokens: 4 },
      });
      res.end("data: [DONE]\n\n");
    });
  });
  return new Promise((resolve) =>
    server.listen(port, "127.0.0.1", () => resolve(server)),
  );
}

// ------------------------------------------------------------------ stand

const procs = [];
const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "coddy-canvas-check-"));

function start(args, name, home) {
  const log = fs.openSync(path.join(scratch, `${name}.log`), "w");
  const proc = spawn(BIN, args, {
    stdio: ["ignore", log, log],
    detached: false,
    env: {
      PATH: process.env.PATH,
      HOME: home,
      ...(process.platform === "win32"
        ? { USERPROFILE: home, SystemRoot: process.env.SystemRoot }
        : {}),
    },
  });
  procs.push(proc);
  return proc;
}

async function waitFor(url, what, headers = {}) {
  for (let i = 0; i < 160; i++) {
    try {
      const res = await fetch(url, { headers });
      if (res.status < 500) return;
    } catch {
      // not up yet
    }
    await new Promise((r) => setTimeout(r, 250));
  }
  throw new Error(`${what} never came up at ${url}; logs in ${scratch}`);
}

function cleanup() {
  for (const p of procs) {
    try {
      p.kill("SIGTERM");
    } catch {
      // already gone
    }
  }
  if (!KEEP) fs.rmSync(scratch, { recursive: true, force: true });
}
process.on("exit", cleanup);
process.on("SIGINT", () => process.exit(130));
process.on("SIGTERM", () => process.exit(143));

const homes = {};
for (const name of ["node", "relay", "open-node", "shots"]) {
  homes[name] = path.join(scratch, name);
  fs.mkdirSync(homes[name], { recursive: true });
}
const workspace = path.join(scratch, "workspace");
const shotsWorkspace = path.join(scratch, "shots", "workspace");
fs.mkdirSync(workspace, { recursive: true });
fs.mkdirSync(shotsWorkspace, { recursive: true });
seedWorkspace(workspace);
seedWorkspace(shotsWorkspace);

await startModel(MODEL_PORT);
const nodeConfig = `providers:
  - name: stub
    type: openai
    api_base: "http://127.0.0.1:${MODEL_PORT}/v1"
    api_key: "sk-stub"
models:
  - model: stub/coddy-demo
    max_context_tokens: 131072
  - model: ${VISION_MODEL}
    max_context_tokens: 131072
    multimodal: true
agent:
  model: stub/coddy-demo
tools:
  permission_mode: bypass
logger:
  level: warn
  outputs: [stderr]
`;
for (const name of ["node", "open-node", "shots"]) {
  fs.writeFileSync(path.join(homes[name], "config.yaml"), nodeConfig);
}
const relayConfig = () => `swarm:
  name: "relay"
  upstreams:
    - name: "node"
      url: "${NODE}"
      kind: "agent"
      token: "${NODE_TOKEN}"
logger:
  level: warn
  outputs: [stderr]
`;
fs.writeFileSync(path.join(homes.relay, "config.yaml"), relayConfig());

const serveNode = (name, port, cwd, extra = []) =>
  start(
    [
      "serve",
      "--config",
      path.join(homes[name], "config.yaml"),
      "--home",
      homes[name],
      "--cwd",
      cwd,
      "-H",
      "127.0.0.1",
      "-P",
      String(port),
      ...extra,
    ],
    name,
    cwd,
  );
const serveRelay = (name, port, extra = []) =>
  start(
    [
      "serve",
      "--config",
      path.join(homes[name], "config.yaml"),
      "--home",
      homes[name],
      "--swarm",
      "--http=false",
      "--swarm-host",
      "127.0.0.1",
      "--swarm-port",
      String(port),
      ...extra,
    ],
    name,
    workspace,
  );
serveNode("node", NODE_PORT, workspace, ["--auth-token", NODE_TOKEN]);
serveRelay("relay", RELAY_PORT, ["--swarm-auth-token", RELAY_TOKEN]);
serveNode("open-node", OPEN_NODE_PORT, workspace);
serveNode("shots", SHOTS_NODE_PORT, shotsWorkspace);

await waitFor(`${NODE}/v1/models`, "the node", {
  Authorization: `Bearer ${NODE_TOKEN}`,
});
await waitFor(`${OPEN_NODE}/v1/models`, "the open node");
await waitFor(`${SHOTS_NODE}/v1/models`, "the screenshot node");
await waitFor(`${RELAY}/swarm/info`, "the relay");
for (const [mount, headers] of [
  [MOUNT, { Authorization: `Bearer ${RELAY_TOKEN}` }],
]) {
  let up = false;
  for (let i = 0; i < 80 && !up; i++) {
    const res = await fetch(`${mount}/v1/models`, { headers }).catch(
      () => null,
    );
    up = !!res && res.ok;
    if (!up) await new Promise((r) => setTimeout(r, 250));
  }
  if (!up)
    throw new Error(
      `the node never came up behind ${mount}; logs in ${scratch}`,
    );
}

// ---------------------------------------------------------------- browser

const browser = await playwright[ENGINE].launch(
  BROWSER_PATH && ENGINE === "chromium" ? { executablePath: BROWSER_PATH } : {},
);
console.log(`engine: ${ENGINE}`);

async function openPage({
  throughRelay = true,
  node = SHOTS_NODE,
  width = 1280,
  height = 820,
  theme = "dark",
  lang = "en",
  hasTouch = false,
  model,
} = {}) {
  const context = await browser.newContext({
    viewport: { width, height },
    deviceScaleFactor: 1,
    colorScheme: theme === "light" ? "light" : "dark",
    locale: lang === "ru" ? "ru-RU" : "en-US",
    hasTouch,
  });
  const origin = throughRelay ? RELAY : node;
  await context.addCookies([
    { name: "coddy_ui_theme", value: theme, url: origin },
    { name: "coddy_ui_lang", value: lang, url: origin },
    ...(model
      ? [
          {
            name: "coddy_llm_model",
            value: encodeURIComponent(model),
            url: origin,
          },
        ]
      : []),
  ]);
  if (throughRelay) {
    // An init script runs in every frame, the canvas's sandboxed ones too,
    // where storage throws: only the web UI's own document gets the setting.
    await context.addInitScript(
      `if (window.top === window) { try { localStorage.setItem("coddy_env", ${JSON.stringify(JSON.stringify({ mode: "remote", baseUrl: MOUNT, token: RELAY_TOKEN }))}); } catch (e) {} }`,
    );
  }
  const page = await context.newPage();
  page.on("pageerror", (err) =>
    console.log(
      `     page error: ${err.message} ${(err.stack || "").split("\n").slice(1, 3).join(" | ")}`,
    ),
  );
  page.on("console", (msg) => {
    if (msg.type() === "error" && !/boom: the cart service/.test(msg.text()))
      console.log(`     console error: ${msg.text().slice(0, 300)}`);
  });
  page.on("requestfailed", (r) => {
    if (r.url().includes("/coddy/canvas/"))
      console.log(
        `     request failed: ${r.url().replace(/canvas\/[^/]+/, "canvas/<cap>")} ${r.failure()?.errorText}`,
      );
  });
  return { context, page, origin };
}

async function until(what, fn, timeout = 15000) {
  const t0 = Date.now();
  let last;
  while (Date.now() - t0 < timeout) {
    last = await fn();
    if (last) return last;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`timed out: ${what}`);
}

async function shoot(page, name, { blur = true } = {}) {
  if (!SHOTS) return;
  fs.mkdirSync(SHOTS, { recursive: true });
  if (blur)
    await page.evaluate(
      () =>
        document.activeElement instanceof HTMLElement &&
        document.activeElement.blur(),
    );
  await page.waitForTimeout(400);
  await page.screenshot({ path: path.join(SHOTS, `${name}.png`) });
  console.log(`     shot ${name}.png`);
}

const composer = (page) => page.getByRole("textbox", { name: "Message" });

async function ask(page, text, answer) {
  await composer(page).waitFor();
  await composer(page).fill(text);
  await composer(page).press("Enter");
  await page.getByText(answer).first().waitFor({ timeout: 30000 });
}

const sessionIdOf = (page) =>
  until("a session id in the address", () =>
    page.evaluate(() => (location.hash.match(/#\/s\/([^/?]+)/) || [])[1] || ""),
  );

/** The page's frame of the canvas showing that file. */

/** The frame of the canvas whose iframe carries this title, once loaded. */
async function frameFor(page, title) {
  return until(`the frame ${title}`, async () => {
    const handle = await page.$(`iframe.canvas-frame-page[title="${title}"]`);
    const f = handle ? await handle.contentFrame() : null;
    if (!f) return null;
    try {
      return (await f.evaluate(() => document.readyState)) === "complete"
        ? f
        : null;
    } catch {
      return null; // navigating
    }
  });
}

/**
 * Lets the pages of a board that came with the workspace run, as a person
 * does: the button on a waiting frame, then the dialog that names the pages.
 * Answers what the dialog listed.
 */
async function trustHeldBoard(page) {
  await page.getByTestId("canvas-held-run").first().click();
  const dialog = page.getByTestId("canvas-trust-dialog");
  await dialog.waitFor();
  const listed = await page.getByTestId("canvas-trust-pages").textContent();
  await page.getByTestId("canvas-trust-confirm").click();
  await dialog.waitFor({ state: "detached" });
  return listed || "";
}

/**
 * Clicks an element of a frame the way a person does: with the mouse, at the
 * element's centre on the screen, through the board's scaling of the iframe
 * (Playwright's own frame clicks ignore a CSS transform on the iframe).
 */
async function clickInFrame(page, frame, selector) {
  const el = await frame.frameElement();
  // The board may still be fitting itself: wait until the frame stands still.
  let box = await el.boundingBox();
  for (let i = 0; i < 20; i++) {
    await page.waitForTimeout(150);
    const next = await el.boundingBox();
    const still =
      Math.abs(next.x - box.x) < 0.5 &&
      Math.abs(next.y - box.y) < 0.5 &&
      Math.abs(next.width - box.width) < 0.5;
    box = next;
    if (still) break;
  }
  const natural = await el.evaluate((e) => e.offsetWidth);
  const scale = box.width / natural;
  const r = await frame.evaluate((sel) => {
    const b = document.querySelector(sel).getBoundingClientRect();
    return { x: b.left + b.width / 2, y: b.top + b.height / 2 };
  }, selector);
  // A pointer reaches an out-of-process frame once the browser has hit-tested
  // it: move there first and press after a moment, as a hand does; a click
  // with no move before it is lost in Chromium.
  await page.mouse.move(box.x + r.x * scale - 6, box.y + r.y * scale - 3);
  await page.waitForTimeout(80);
  await page.mouse.move(box.x + r.x * scale, box.y + r.y * scale);
  await page.waitForTimeout(200);
  await page.mouse.down();
  await page.waitForTimeout(40);
  await page.mouse.up();
}

/** Shows a .canvas file in the Files window: it may have opened by itself. */
async function showCanvas(page, sid, file = "canvas/site.canvas") {
  await page.waitForTimeout(400);
  const tab = page.locator(".files-tab.is-active .files-tab-name");
  const name = file.split("/").pop();
  const shown =
    (await page
      .getByTestId("canvas-view")
      .isVisible()
      .catch(() => false)) &&
    ((await tab.textContent().catch(() => "")) || "").startsWith(name);
  if (!shown) {
    await page.evaluate(
      ([s, f]) => {
        location.hash = `#/s/${s}/files?path=${encodeURIComponent(f)}`;
      },
      [sid, file],
    );
  }
  await page.getByTestId("canvas-view").waitFor();
}

/** Closes every tab of the Files window but the one on show. */
async function closeOtherTabs(page) {
  for (;;) {
    const other = page.locator(".files-tab:not(.is-active) .files-tab-close");
    if ((await other.count()) === 0) return;
    await other.first().click();
  }
}

/** On mobile the Files window shows the tree or a file: the board, there. */
async function boardInView(page) {
  const treeOver = await page.evaluate(
    () =>
      matchMedia("(max-width: 1199px)").matches &&
      !!document.querySelector(".files-layout.has-tree"),
  );
  if (treeOver) {
    await page.getByTestId("files-toggle-tree").click();
    await page.waitForTimeout(300);
  }
}

const relayApi = (p, init = {}) =>
  fetch(`${MOUNT}${p}`, {
    ...init,
    headers: {
      Authorization: `Bearer ${RELAY_TOKEN}`,
      "Content-Type": "application/json",
      ...(init.headers || {}),
    },
  });

const writeTimeout = 5000;
const fixtureCard = (page) => page.locator(`[data-node-id="${EDIT_CARD_ID}"]`);

async function openEditingBoard(page, sid, file) {
  await page.goto(
    `${RELAY}/?lang=en#/s/${sid}/files?path=${encodeURIComponent(file)}`,
  );
  await fitEditingBoard(page);
}

async function fitEditingBoard(page) {
  await fixtureCard(page).waitFor({ timeout: writeTimeout });
  await boardInView(page);
  await page.getByTestId("canvas-fit").click({ timeout: writeTimeout });
}

async function checkCardEditing(sid) {
  const file = "design/edit.canvas";
  const { page, context } = await openPage();
  try {
    await openEditingBoard(page, sid, file);
    // Repeated real mouse pans must not turn a text selection into native drag.
    if (ENGINE === "chromium") {
      await page.getByTestId("canvas-mode-interact").click();
      const start = await page.evaluate(() => {
        const board = document.querySelector("[data-testid=canvas-board]");
        const r = board.getBoundingClientRect();
        const x = r.left + 14;
        const y = r.top + r.height * 0.66;
        return { x, y, empty: document.elementFromPoint(x, y) === board };
      });
      check("the pan starts on empty board background", start.empty);
      const cameraX = () =>
        page.$eval(
          "[data-testid=canvas-world]",
          (world) =>
            new DOMMatrixReadOnly(getComputedStyle(world).transform).m41,
        );
      const moves = [];
      for (let i = 0; i < 2; i++) {
        const before = await cameraX();
        await page.mouse.move(start.x, start.y);
        await page.mouse.down();
        await page.mouse.move(start.x + 237, start.y + 73, { steps: 36 });
        await page.mouse.up();
        moves.push((await cameraX()) - before);
      }
      check(
        "repeated empty board mouse pans move the camera fully",
        start.empty && moves.every((move) => Math.abs(move - 237) < 1),
        JSON.stringify(moves),
      );
      await page.evaluate(() => window.getSelection()?.removeAllRanges());
      await page.getByTestId("canvas-fit").click();
    }

    const board = page.getByTestId("canvas-board");
    const empty = await board.evaluate((el) => {
      const { x, y, width, height } = el.getBoundingClientRect();
      // Below the fitted card and clear of the board's controls.
      for (const fraction of [0.75, 0.85, 0.95]) {
        const px = x + width * 0.25;
        const py = y + height * fraction;
        if (document.elementFromPoint(px, py) === el) return { x: px, y: py };
      }
      return null;
    });
    if (!empty) throw new Error("no empty board at the fixture's click points");
    const editor = page.getByTestId("canvas-edit-source");
    const field = page.locator("#composer");
    const nodes = () =>
      JSON.parse(fs.readFileSync(path.join(workspace, file), "utf8")).nodes;

    await page.mouse.dblclick(empty.x, empty.y);
    await editor.waitFor({ timeout: writeTimeout });
    await editor.fill("## Receipt");
    await page.getByTestId("canvas-compose-open").click();
    await field.click();
    const created = await until(
      "the new card saved on blur",
      () =>
        nodes().find((n) => n.text === "## Receipt" && n.id !== EDIT_CARD_ID),
      writeTimeout,
    );
    check(
      "a double-click on empty board adds a text card",
      created.type === "text",
    );

    const card = fixtureCard(page);
    await card.dblclick();
    check(
      "a double-click on the card opens its Markdown source",
      (await editor.inputValue({ timeout: writeTimeout })) === EDIT_CARD_TEXT,
    );
    const updatedText =
      "## Review the order\nCheck the items, then confirm payment.";
    await editor.fill(updatedText);
    await shoot(page, "canvas-card-edit-dark-1280", { blur: false });
    await field.click();
    await card
      .getByRole("heading", { name: "Review the order" })
      .waitFor({ timeout: writeTimeout });
    check(
      "blur saves the existing card's Markdown to disk",
      nodes().find((n) => n.id === EDIT_CARD_ID)?.text === updatedText,
    );

    await page.getByTestId("canvas-edit-undo").click({ timeout: writeTimeout });
    await card
      .getByRole("heading", { name: "Checkout" })
      .waitFor({ timeout: writeTimeout });
    check(
      "one Undo restores the card without undoing creation",
      nodes().find((n) => n.id === EDIT_CARD_ID)?.text === EDIT_CARD_TEXT &&
        nodes().some((n) => n.id === created.id && n.text === "## Receipt"),
    );
  } finally {
    await context.close();
  }
}

async function checkDraw(sid, width) {
  const file = `design/draw-${width}.canvas`;
  const phone = width === 390;
  const touch = phone && ENGINE === "chromium";
  const { page, context } = await openPage({
    width,
    height: phone ? 844 : 820,
    hasTouch: touch,
  });
  try {
    await openEditingBoard(page, sid, file);
    await page.getByTestId("canvas-mode-draw").click({ timeout: writeTimeout });
    const surface = page.locator(".canvas-draw-layer.is-active");
    const toolbar = page.getByRole("toolbar", { name: "Draw tools" });
    const done = toolbar.getByRole("button", { name: "Done", exact: true });
    await toolbar.getByRole("button", { name: "Pen", exact: true }).click();
    const r = await surface.boundingBox({ timeout: writeTimeout });
    if (!r) throw new Error("Draw did not expose a visible pointer surface");
    const x = Math.round(r.x + r.width / 2);
    const y = Math.round(r.y + r.height / 2);
    const cdp = touch ? await context.newCDPSession(page) : null;
    const dispatchTouch = (type, points) =>
      cdp.send("Input.dispatchTouchEvent", {
        type,
        touchPoints: points.map(([x, y], id) => ({ x, y, id })),
      });

    if (cdp) {
      const world = page.getByTestId("canvas-world");
      const camera = () =>
        world.evaluate((el) => {
          const m = new DOMMatrixReadOnly(getComputedStyle(el).transform);
          return { x: m.e, y: m.f, scale: m.a };
        });
      const before = await camera();
      await dispatchTouch("touchStart", [
        [x - 55, y],
        [x + 25, y],
      ]);
      for (let d = 8; d <= 48; d += 8) {
        await dispatchTouch("touchMove", [
          [x - 55 + d, y + d / 2],
          [x + 25 + d, y + d / 2],
        ]);
      }
      await dispatchTouch("touchEnd", []);
      const after = await until(
        "two fingers to pan the Draw camera",
        async () => {
          const m = await camera();
          return m.x - before.x > 20 && m.y - before.y > 10 ? m : null;
        },
        writeTimeout,
      ).catch(() => null);
      check(
        "two fingers pan Draw on the phone without leaving a stray stroke",
        !!after &&
          Math.abs(after.scale - before.scale) < 0.05 &&
          (await done.isDisabled()),
        JSON.stringify({ before, after }),
      );
    } else if (phone) {
      console.log(
        `skip two-finger pan: ${ENGINE} does not expose Chromium touch input`,
      );
    }

    const stroke = [
      [x - 85, y + 10],
      [x - 56, y + 16],
      [x - 20, y + 20],
      [x + 13, y + 8],
      [x + 55, y - 28],
    ];
    if (cdp) {
      await dispatchTouch("touchStart", [stroke[0]]);
      for (const p of stroke.slice(1)) await dispatchTouch("touchMove", [p]);
      await dispatchTouch("touchEnd", []);
    } else {
      await page.mouse.move(...stroke[0]);
      await page.mouse.down();
      for (const p of stroke.slice(1))
        await page.mouse.move(...p, { steps: 3 });
      await page.mouse.up();
    }
    await until(
      "the drawn stroke enables Done",
      () => done.isEnabled(),
      writeTimeout,
    );
    if (!phone && ENGINE === "chromium") {
      const strokes = surface.locator(":scope > g > g");
      const firstStroke = await strokes.first().innerHTML();
      const addStroke = async () => {
        await page.mouse.move(stroke[0][0], stroke[0][1] + 30);
        await page.mouse.down();
        for (const [px, py] of stroke.slice(1))
          await page.mouse.move(px, py + 30, { steps: 3 });
        await page.mouse.up();
        await until(
          "a second draw stroke",
          async () => (await strokes.count()) === 2,
          writeTimeout,
        );
      };
      const oneOriginal = async () =>
        (await strokes.count()) === 1 &&
        (await strokes.first().innerHTML()) === firstStroke;
      const checkUndo = async (label, action) => {
        await addStroke();
        await action();
        check(label, await until(label, oneOriginal, writeTimeout));
      };
      await checkUndo("the draw Undo button removes only the last stroke", () =>
        toolbar.getByTestId("canvas-draw-undo").click(),
      );
      await checkUndo("Ctrl+Z removes only the last draw stroke", () =>
        page.keyboard.press("Control+z"),
      );
      await checkUndo(
        "Ctrl+я with KeyZ removes only the last draw stroke",
        () =>
          page.evaluate(() => {
            document.activeElement.dispatchEvent(
              new KeyboardEvent("keydown", {
                key: "я",
                code: "KeyZ",
                ctrlKey: true,
                bubbles: true,
                cancelable: true,
              }),
            );
          }),
      );
    }
    await shoot(page, `canvas-draw-dark-${width}`);
    await done.click({ timeout: writeTimeout });
    const sketch = await until(
      "the saved sketch node",
      () =>
        JSON.parse(
          fs.readFileSync(path.join(workspace, file), "utf8"),
        ).nodes.find((n) => n.coddy?.sketch),
      writeTimeout,
    );
    const svg = fs.readFileSync(path.join(workspace, sketch.file), "utf8");
    const stored = await page.evaluate((source) => {
      const root = new DOMParser().parseFromString(
        source,
        "image/svg+xml",
      ).documentElement;
      const shapes = JSON.parse(root.getAttribute("data-coddy-shapes") || "[]");
      return {
        kind: shapes[0]?.kind,
        strokes: shapes.length,
        points: shapes[0]?.points?.length,
        marked:
          root.localName === "svg" &&
          root.getAttribute("data-coddy-sketch") === "1",
      };
    }, svg);
    check(
      `a pointer stroke at ${width}px saves as one vector sketch`,
      stored.marked &&
        stored.kind === "pen" &&
        stored.strokes === 1 &&
        stored.points >= 3,
      JSON.stringify(stored),
    );

    await page.reload();
    await fitEditingBoard(page);
    const saved = page.locator(
      `.canvas-draw-layer path[data-node-id="${sketch.id}"]`,
    );
    await saved.first().waitFor({ timeout: writeTimeout });
    check(
      `the SVG file round-trips into a visible stroke at ${width}px`,
      await saved.evaluateAll((elements) =>
        elements.some((el) => {
          const r = el.getBoundingClientRect();
          const layer = el.ownerSVGElement.getBoundingClientRect();
          const style = getComputedStyle(el);
          return (
            el.getTotalLength() > 0 &&
            r.right > layer.left &&
            r.left < layer.right &&
            r.bottom > layer.top &&
            r.top < layer.bottom &&
            style.visibility === "visible" &&
            style.stroke !== "none" &&
            parseFloat(style.strokeWidth) > 0 &&
            Number(style.opacity) > 0
          );
        }),
      ),
    );
    await shoot(page, `canvas-sketch-dark-${width}`);
  } finally {
    await context.close();
  }
}

async function checkAskSketch() {
  seedAskSketch(workspace);
  const { page, context } = await openPage({ model: VISION_MODEL });
  try {
    await page.goto(`${RELAY}/?lang=en`);
    await ask(page, "Use the saved sketch fixture", "Noted.");
    const sid = await sessionIdOf(page);
    await showCanvas(page, sid, ASK_BOARD);
    const board = page.getByTestId("canvas-board");
    await board.waitFor();
    await page.getByTestId("canvas-fit").click();
    const stroke = page.locator(
      `.canvas-draw-layer path[data-node-id="${ASK_SKETCH.id}"]`,
    );
    await stroke.first().waitFor({ state: "attached", timeout: writeTimeout });
    const { x, y } = await stroke.first().evaluate((el) => {
      const p = el
        .getPointAtLength(el.getTotalLength() / 2)
        .matrixTransform(el.getScreenCTM());
      return { x: p.x, y: p.y };
    });
    await page.mouse.click(x, y, { button: "right" });
    await page
      .getByRole("button", { name: "Ask Coddy", exact: true })
      .click({ timeout: writeTimeout });
    const bar = page.getByTestId("canvas-bar");
    await bar
      .getByText(ASK_SKETCH.file, { exact: true })
      .waitFor({ timeout: writeTimeout });
    check(
      "Ask Coddy opens the shared composer with a removable sketch",
      (await bar.locator("#composer").isVisible()) &&
        (await bar
          .locator(".canvas-pick--sketch")
          .getByTestId("canvas-sketch-remove")
          .isVisible()) &&
        (await page.locator("#composer").count()) === 1,
    );
    await bar.locator("#composer").press("End");
    await bar.locator("#composer").pressSequentially(ASK_TEXT);
    const firstProviderRequest = model.requests.length;
    const [post] = await Promise.all([
      page.waitForRequest(
        (req) =>
          req.method() === "POST" &&
          new URL(req.url()).pathname.endsWith("/v1/responses"),
        { timeout: 15000 },
      ),
      bar.locator("#btn-send").click(),
    ]);
    const payload = post.postDataJSON();
    const files = payload.inline_files ?? [];
    const dataUrl = files[0]?.data_url ?? "";
    check(
      "Ask Coddy sends one PNG in inline_files",
      files.length === 1 &&
        files[0].name === "ask-1.png" &&
        dataUrl.startsWith("data:image/png;base64,"),
    );
    check(
      "the sketch prompt names its saved board, node and path without SVG source",
      [ASK_BOARD, ASK_SKETCH.id, ASK_SKETCH.file].every((part) =>
        payload.input.includes(part),
      ) && !payload.input.includes("<svg"),
    );

    if (dataUrl.startsWith("data:image/png;base64,")) {
      const png = Buffer.from(
        dataUrl.slice("data:image/png;base64,".length),
        "base64",
      );
      const header =
        png.length >= 24 &&
        png
          .subarray(0, 8)
          .equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])) &&
        png.subarray(12, 16).toString() === "IHDR";
      check(
        "the sent PNG has a 2000 × 1000 IHDR, retaining the sketch proportions",
        header &&
          png.readUInt32BE(16) === 2000 &&
          png.readUInt32BE(20) === 1000,
      );
      if (header) {
        const pixels = await page.evaluate(async (src) => {
          const image = new Image();
          image.src = src;
          await image.decode();
          const c = document.createElement("canvas");
          c.width = image.naturalWidth;
          c.height = image.naturalHeight;
          const ctx = c.getContext("2d");
          ctx.drawImage(image, 0, 0);
          return [
            Array.from(ctx.getImageData(c.width / 2, c.height / 2, 1, 1).data),
            Array.from(ctx.getImageData(0, 0, 1, 1).data),
          ];
        }, dataUrl);
        check(
          "the browser decodes black ink on an opaque white PNG background",
          JSON.stringify(pixels) === "[[0,0,0,255],[255,255,255,255]]",
          JSON.stringify(pixels),
        );
      }
    }

    const providerUser = await until(
      "the scripted provider receives the sketch turn",
      () =>
        model.requests
          .slice(firstProviderRequest)
          .flatMap(currentTurn)
          .find((m) => m.role === "user" && textOf(m).includes(ASK_TEXT)),
    );
    check(
      "the vision provider receives the same inline PNG",
      !!dataUrl &&
        Array.isArray(providerUser.content) &&
        providerUser.content.some(
          (part) =>
            part.type === "image_url" && part.image_url?.url === dataUrl,
        ),
    );

    check(
      "composer stays open after sending a sketch",
      await bar.locator("#composer").isVisible(),
    );
    await bar.getByTestId("canvas-compose-close").click();
    await bar.getByTestId("canvas-chat").click();
    const rendered = page.getByTestId("md-figure-img");
    await until(
      "the scripted Mermaid answer becomes a visible SVG image",
      async () =>
        (await rendered.isVisible()) &&
        (await rendered.evaluate(
          (el) =>
            el.complete &&
            el.naturalWidth > 0 &&
            el.getAttribute("src")?.startsWith("data:image/svg+xml"),
        )),
      30000,
    );
    check("the scripted Mermaid answer renders as a loaded SVG image", true);
  } finally {
    await context.close();
  }
}

async function checkCanvasWrites() {
  // Opening a .canvas sets the chat's current board. Keep the write fixtures
  // in another chat so the earlier canvas_show fixture remains active.
  const { page, context } = await openPage();
  let sid;
  try {
    await page.goto(`${RELAY}/?lang=en`);
    await ask(page, "Use the canvas editing fixture", "Noted.");
    sid = await sessionIdOf(page);
  } finally {
    await context.close();
  }

  for (const [label, run] of [
    ["canvas card editing", () => checkCardEditing(sid)],
    ["canvas Draw at 1280px", () => checkDraw(sid, 1280)],
    ["canvas Draw at 390px", () => checkDraw(sid, 390)],
  ]) {
    try {
      await run();
    } catch (err) {
      check(label, false, err.message);
    }
  }
}

if (ASK_ONLY) {
  try {
    await checkAskSketch();
  } catch (err) {
    check(
      "Ask Coddy on a saved sketch",
      false,
      err && err.stack ? err.stack : String(err),
    );
  } finally {
    await browser.close();
  }
  process.exit(failures.length ? 1 : 0);
}

try {
  // ---------------------------------------------------------- the agent shows
  const { context, page } = await openPage();
  await page.goto(`${RELAY}/?lang=en`);
  await ask(
    page,
    "Please show the shop on the canvas",
    "The shop is on the canvas.",
  );
  const sid = await sessionIdOf(page);
  await page.getByTestId("canvas-view").waitFor({ timeout: 15000 });
  check("the Files window opened by itself on the agent's canvas", true);
  const hash = await page.evaluate(() => location.hash);
  check(
    "the address names the .canvas file the page went on",
    hash.includes("/files?path=canvas%2Fsite.canvas"),
    hash,
  );
  check(
    "the board is a tab of the Files window, the prompt bar under it",
    await page.evaluate(() => {
      const view = document.querySelector("[data-testid=canvas-view]");
      return (
        !!view.closest("[data-testid=files-view] .files-main") &&
        !!view.querySelector("[data-testid=canvas-bar]") &&
        document
          .querySelector(".files-tab.is-active")
          ?.textContent?.includes("site.canvas")
      );
    }),
  );
  let shop = await frameFor(page, "Shop");
  const before = await shop.evaluate(
    () => document.getElementById("count").textContent,
  );
  await clickInFrame(page, shop, "#add");
  const after = await until("the counter to count", () =>
    shop.evaluate(() =>
      document.getElementById("count").textContent === "count: 1"
        ? "count: 1"
        : "",
    ),
  );
  check(
    "the page's module script runs: a click counts",
    before === "count: 0" && after === "count: 1",
    `${before} -> ${after}`,
  );

  const isolation = await shop.evaluate(() => {
    let parentDoc = "reachable";
    try {
      void window.parent.document.title;
    } catch {
      parentDoc = "blocked";
    }
    let storage = "throws";
    try {
      localStorage.setItem("k", "v");
      storage = localStorage.getItem("k") === "v" ? "in memory" : "lost";
    } catch {
      storage = "throws";
    }
    return {
      origin: self.origin,
      parentDoc,
      storage,
      bridge: !!window.__coddyCanvasBridge,
    };
  });
  check(
    "the page runs in an opaque origin",
    isolation.origin === "null",
    isolation.origin,
  );
  check(
    "the web UI's document is out of the page's reach",
    isolation.parentDoc === "blocked",
  );
  check(
    "localStorage is the bridge's in-memory stand-in",
    isolation.storage === "in memory",
    isolation.storage,
  );
  check("the bridge runs in the page", isolation.bridge);

  const probe = await shop.evaluate(async () => {
    const base = location.href.split("/coddy/canvas/")[0];
    const out = {};
    for (const [name, url] of [
      ["sessions", base + "/coddy/sessions"],
      ["dotfile", location.href.replace(/[^/]*$/, ".env")],
    ]) {
      try {
        const r = await fetch(url);
        out[name] = r.status;
      } catch (e) {
        out[name] = "network error";
      }
    }
    return out;
  });
  check(
    "the page's fetch of the node's API through the relay is refused",
    probe.sessions === 403 || probe.sessions === "network error",
    String(probe.sessions),
  );
  check(
    "a dot-file next to the page is not served",
    probe.dotfile === 404 || probe.dotfile === "network error",
    String(probe.dotfile),
  );

  // ------------------------------------------------------------- comment mode
  const canvasBar = page.getByTestId("canvas-bar");
  const draft = page.locator("#composer");
  check("there is exactly one main composer", (await draft.count()) === 1);
  await canvasBar.getByTestId("canvas-chat").click();
  await draft.fill("Existing draft. ");
  await showCanvas(page, sid);
  shop = await frameFor(page, "Shop");
  await page.getByTestId("canvas-mode-comment").click();
  for (const [selector, note] of [
    ["h1.hero", "Make it larger"],
    ["p.lead", "Remove this pick"],
    ["#add", "Remove with Backspace"],
  ]) {
    await clickInFrame(page, shop, selector);
    await page.getByTestId("canvas-popover").waitFor();
    await page.getByTestId("canvas-popover-note").fill(note);
    await page.getByTestId("canvas-popover-add").click();
  }
  check(
    "three picks accumulate without opening the composer",
    (await canvasBar.getByTestId("canvas-compose-open").isVisible()) &&
      (
        await canvasBar.getByTestId("canvas-compose-count").textContent()
      ).trim() === "3" &&
      !(await canvasBar.locator("#composer").isVisible()),
  );
  const geometry = () =>
    page.getByTestId("canvas-world").evaluate((el) => ({
      transform: getComputedStyle(el).transform,
      rect: [
        ...[
          el.getBoundingClientRect().x,
          el.getBoundingClientRect().y,
          el.getBoundingClientRect().width,
          el.getBoundingClientRect().height,
        ],
      ],
    }));
  const checkComposeTools = async (state) => {
    const result = await canvasBar.evaluate((bar) => {
      const tools = bar.querySelector(".canvas-compose-tools");
      const container = bar.getBoundingClientRect();
      const rect = tools.getBoundingClientRect();
      const buttons = [...tools.querySelectorAll(":scope > button")]
        .filter((button) => button.getBoundingClientRect().width > 0)
        .sort(
          (a, b) =>
            a.getBoundingClientRect().left - b.getBoundingClientRect().left,
        )
        .map((button) => button.dataset.testid);
      return {
        offset: (rect.left + rect.right - container.left - container.right) / 2,
        buttons,
      };
    });
    const expected = [
      "canvas-chat",
      ...(result.buttons.includes("canvas-hold") ? ["canvas-hold"] : []),
      `canvas-compose-${state === "closed" ? "open" : "close"}`,
    ];
    check(
      `canvas tools are centered and ordered in the ${state} state`,
      Math.abs(result.offset) <= 1 &&
        JSON.stringify(result.buttons) === JSON.stringify(expected),
      JSON.stringify(result),
    );
  };
  if (ENGINE === "chromium") await checkComposeTools("closed");
  const beforeOpen = await geometry();
  await canvasBar.getByTestId("canvas-compose-open").click();
  const afterOpen = await geometry();
  if (ENGINE === "chromium") {
    await checkComposeTools("open");
    const target = canvasBar.locator(".canvas-compose-target");
    const ring = target.getByTestId("composer-context-ring-host");
    await ring.hover();
    await page.waitForTimeout(300);
    const overflow = await target.evaluate((el) => ({
      scrollWidth: el.scrollWidth,
      clientWidth: el.clientWidth,
      scrollLeft: el.scrollLeft,
    }));
    check(
      "hovering the context ring causes no horizontal composer overflow",
      overflow.scrollWidth <= overflow.clientWidth + 1 &&
        Math.abs(overflow.scrollLeft) <= 1,
      JSON.stringify(overflow),
    );
    await ring.click();
    const panel = page.getByTestId("context-breakdown-popover");
    await panel.waitFor({ state: "visible" });
    const panelGeometry = await panel.evaluate((el) => {
      const rect = el.getBoundingClientRect();
      let unclipped =
        rect.width > 0 &&
        rect.height > 0 &&
        rect.left >= 0 &&
        rect.top >= 0 &&
        rect.right <= innerWidth &&
        rect.bottom <= innerHeight;
      for (
        let parent = el.parentElement;
        parent;
        parent = parent.parentElement
      ) {
        const style = getComputedStyle(parent);
        const r = parent.getBoundingClientRect();
        if (["hidden", "clip", "auto", "scroll"].includes(style.overflowX))
          unclipped &&= rect.left >= r.left - 1 && rect.right <= r.right + 1;
        if (["hidden", "clip", "auto", "scroll"].includes(style.overflowY))
          unclipped &&= rect.top >= r.top - 1 && rect.bottom <= r.bottom + 1;
      }
      const hit = document.elementFromPoint(
        (rect.left + rect.right) / 2,
        (rect.top + rect.bottom) / 2,
      );
      return {
        unclipped,
        hit: !!hit && el.contains(hit),
        rect: [rect.left, rect.top, rect.right, rect.bottom],
      };
    });
    check(
      "the context panel is visible, unclipped and receives pointer hits",
      panelGeometry.unclipped && panelGeometry.hit,
      JSON.stringify(panelGeometry),
    );
    await ring.click();
    await panel.waitFor({ state: "hidden" });
  }
  check(
    "opening the overlay leaves the fitted board in place",
    JSON.stringify(beforeOpen) === JSON.stringify(afterOpen),
  );
  check(
    "the shared composer moves into the canvas bar",
    (await draft.count()) === 1 &&
      (await canvasBar.locator("#composer").isVisible()),
  );
  check(
    "the canvas draft does not contain the background chat draft",
    !(await draft.inputValue()).includes("Existing draft."),
  );
  const picks = canvasBar.getByTestId("canvas-pick");
  await until(
    "three visible mirror picks",
    async () => (await picks.count()) === 3,
  );
  await shop.evaluate(() => {
    window.__testCanvasHighlight = null;
    window.addEventListener("message", (event) => {
      if (
        event.source === window.parent &&
        event.data?.proto === "coddy-canvas/1" &&
        event.data?.type === "highlight"
      ) {
        window.__testCanvasHighlight = event.data.selector;
      }
    });
  });
  await picks.first().hover();
  const highlighted = await until(
    "the hovered pick highlights its frame element",
    () =>
      shop.evaluate(() => {
        const selector = window.__testCanvasHighlight;
        if (typeof selector !== "string" || !selector) return "";
        try {
          return document.querySelector(selector) ===
            document.querySelector("h1.hero")
            ? selector
            : "";
        } catch {
          return "";
        }
      }),
  );
  check(
    "hovering the mirror token highlights h1.hero",
    !!highlighted,
    highlighted,
  );
  await page.mouse.move(0, 0);
  const cleared = await until("the highlight clears on pointer leave", () =>
    shop.evaluate(() => window.__testCanvasHighlight === ""),
  );
  check("leaving the mirror token clears the highlight", cleared);
  await draft.focus();
  await draft.evaluate((el) =>
    el.setSelectionRange(el.value.length, el.value.length),
  );
  await page.keyboard.insertText(" Keep the colours.");
  await shoot(page, "canvas-compose-picks-dark-1280", { blur: false });
  await picks.nth(1).locator("button").click();
  await until(
    "two picks after removing one by button",
    async () => (await picks.count()) === 2,
  );
  // The mirror exposes the same literal as the textarea, including NBSP.
  const lastLiteral = await picks.last().textContent();
  const value = await draft.inputValue();
  const tokenEnd = value.indexOf(lastLiteral) + lastLiteral.length;
  if (tokenEnd < lastLiteral.length)
    throw new Error("last pick missing from draft");
  await draft.focus();
  await draft.evaluate((el, end) => el.setSelectionRange(end, end), tokenEnd);
  await draft.press("Backspace");
  await until(
    "one pick after Backspace",
    async () => (await picks.count()) === 1,
  );
  check(
    "only the intended pick remains",
    (await picks.first().textContent()).includes("h1.hero"),
    JSON.stringify({ lastLiteral, tokenEnd }),
  );
  const [pickPost] = await Promise.all([
    page.waitForRequest(
      (req) =>
        req.method() === "POST" &&
        new URL(req.url()).pathname.endsWith("/v1/responses"),
    ),
    canvasBar.locator("#btn-send").click(),
  ]);
  const pickInput = pickPost.postDataJSON().input;
  check(
    "only the remaining pick and note are sent",
    pickInput.includes("h1.hero") &&
      pickInput.includes("Make it larger") &&
      !pickInput.includes("Remove this pick") &&
      !pickInput.includes("Remove with Backspace") &&
      !pickInput.includes("Existing draft.") &&
      pickInput.includes("Keep the colours."),
  );
  await until(
    "the turn of the pick to end",
    async () => {
      const body = await (
        await relayApi(`/coddy/sessions/${sid}/messages`)
      ).text();
      return (
        body.includes("h1.hero`:") &&
        body.includes("On the canvas, `site/index.html`") &&
        body.includes("Make it larger")
      );
    },
    30000,
  );
  check(
    "composer stays open after sending a pick",
    await canvasBar.locator("#composer").isVisible(),
  );
  await canvasBar.getByTestId("canvas-compose-close").click();
  check(
    "closing canvas composition restores the untouched chat draft",
    (await draft.isVisible()) &&
      (await draft.inputValue()) === "Existing draft. ",
  );
  check(
    "chat navigation is available when collapsed",
    await canvasBar.getByTestId("canvas-chat").isVisible(),
  );

  // --------------------------------------------------------- inspect reports
  await page.getByTestId("canvas-chat").click();
  await ask(page, "Now check the canvas", "The cart service throws on load.");
  const msgs = await (await relayApi(`/coddy/sessions/${sid}/messages`)).text();
  check(
    "the page's console error reached canvas_inspect",
    msgs.includes("boom: the cart service is not configured") &&
      msgs.includes("page_console"),
  );

  // ------------------------------------------------- an edit reloads its frame
  const other = await relayApi(`/coddy/sessions/${sid}/canvas/frames`, {
    method: "POST",
    body: JSON.stringify({ path: "other/index.html", device: "phone" }),
  });
  check(
    "a page is put on the canvas from the web UI's side",
    other.ok,
    String(other.status),
  );
  await showCanvas(page, sid);
  await until("two frames", async () =>
    (await page.locator("iframe.canvas-frame-page").count()) === 2 ? 2 : 0,
  );
  const boardFile = path.join(workspace, "canvas", "site.canvas");
  const boardBefore = fs.readFileSync(boardFile, "utf8");
  await page.getByTestId("canvas-chat").click();
  await page.getByTestId("files-view").waitFor({ state: "detached" });
  check(
    "the header has no canvas button",
    (await page.getByTestId("chat-views-canvas").count()) === 0,
  );
  await composer(page).fill("/canv");
  await page.getByTestId("command-row-canvas").click({ timeout: 5000 });
  await composer(page).press("Enter");
  await page.getByTestId("canvas-view").waitFor();
  await until("the reopened board's two frames", async () =>
    (await page.locator("iframe.canvas-frame-page").count()) === 2 ? 2 : 0,
  );
  check(
    "/canvas reopens the same board without changing its file",
    (await page.evaluate(() => location.hash)).includes(
      `/s/${sid}/files?path=canvas%2Fsite.canvas`,
    ) && fs.readFileSync(boardFile, "utf8") === boardBefore,
  );
  // A frame's load is named by its stamp and its load counter, not by its
  // address: two reads of the board in one second sign the same address.
  const srcs = async () =>
    page.$$eval("iframe.canvas-frame-page", (els) =>
      els.map((e) => [
        e.getAttribute("title"),
        `${e.dataset.stamp}/${e.dataset.seq}`,
      ]),
    );
  const srcBefore = Object.fromEntries(await srcs());
  // The other frame's element is marked: it must be the same element after.
  await page.$eval('iframe.canvas-frame-page[title="index.html"]', (e) => {
    e.dataset.mark = "kept";
  });
  // The edit is asked from the canvas's own bar, so the window stays open.
  await page.getByTestId("canvas-compose-open").click();
  await page.locator("#composer").fill("Make the button say Buy");
  await page.locator("#btn-send").click();
  const reloaded = await until(
    "the shop frame to reload",
    async () => {
      const now = Object.fromEntries(await srcs());
      return now.Shop && now.Shop !== srcBefore.Shop ? now : null;
    },
    30000,
  ).catch(async (err) => {
    const b = await (await relayApi(`/coddy/sessions/${sid}/canvas`)).json();
    console.log(
      "     iframes",
      JSON.stringify(await srcs()),
      "board",
      JSON.stringify(b.frames.map((f) => [f.title || f.path, f.stamp])),
    );
    throw err;
  });
  check("the edited page's frame reloaded", true);
  const kept = await page.$eval(
    'iframe.canvas-frame-page[title="index.html"]',
    (e) => e.dataset.mark === "kept",
  );
  check(
    "the other frame was left alone",
    kept && reloaded["index.html"] === srcBefore["index.html"],
    `${srcBefore["index.html"]} -> ${reloaded["index.html"]}`,
  );
  const shop2 = await frameFor(page, "Shop");
  const label = await until("the new label", () =>
    shop2
      .evaluate(() =>
        document.getElementById("add")?.textContent === "Buy" ? "Buy" : "",
      )
      .catch(() => ""),
  );
  check("the reloaded page runs the edited script", label === "Buy");

  await shoot(page, "canvas-two-frames-relay");

  // ------------------------------------------------- the wheel and the frames
  {
    const zoom = await page.evaluate(async () => {
      const board = document.querySelector("[data-testid=canvas-board]");
      const world = document.querySelector("[data-testid=canvas-world]");
      const r = board.getBoundingClientRect();
      const before = world.style.transform;
      let drawn = 0;
      const mo = new MutationObserver((list) => {
        for (const m of list) {
          if (m.target === world || m.target === board) continue;
          const el =
            m.target.nodeType === 1 ? m.target : m.target.parentElement;
          if (el?.closest(".zoom-controls")) continue;
          drawn++;
        }
      });
      mo.observe(board, { subtree: true, attributes: true, childList: true });
      const frames = [];
      let last = performance.now();
      for (let i = 0; i < 30; i++) {
        board.dispatchEvent(
          new WheelEvent("wheel", {
            deltaY: -10,
            clientX: r.x + 40,
            clientY: r.y + r.height - 40,
            bubbles: true,
            cancelable: true,
          }),
        );
        await new Promise((res) => requestAnimationFrame(res));
        const now = performance.now();
        frames.push(now - last);
        last = now;
      }
      mo.disconnect();
      frames.sort((a, b) => a - b);
      const win = document.querySelector("[data-testid=files-view]");
      return {
        moved: world.style.transform !== before,
        drawn,
        median: frames[15],
        level: document.querySelector("[data-testid=canvas-fit]")?.textContent,
        blur: getComputedStyle(win).backdropFilter,
      };
    });
    check(
      "the wheel zooms the board and draws nothing on it again",
      zoom.moved && zoom.drawn === 0,
      JSON.stringify(zoom),
    );
    check(
      "the window has no backdrop blur while a board shows",
      !zoom.blur || zoom.blur === "none",
      zoom.blur,
    );
    check(
      "a frame of the wheel takes about one frame of the screen",
      zoom.median < 34,
      `${zoom.median.toFixed(1)} ms`,
    );
    await page.getByTestId("canvas-fit").click();
  }

  // ---------------------------------------------------- leaving the canvas
  const oldAddress = await page.$eval(
    "iframe.canvas-frame-page[title=Shop]",
    (e) => e.getAttribute("src"),
  );
  await page.getByTestId("canvas-mode-interact").click();
  const shop3 = await frameFor(page, "Shop");
  await shop3.evaluate(() => {
    location.href = "leave.html";
  });
  await page
    .getByTestId("canvas-frame-left")
    .first()
    .waitFor({ timeout: 15000 })
    .catch(async (err) => {
      console.log(
        "     frames after leaving:",
        JSON.stringify(
          page
            .frames()
            .map((f) => f.url().replace(/canvas\/[^/]+/, "canvas/<cap>")),
        ),
      );
      throw err;
    });
  check("a page that navigated away says it left the canvas", true);
  const revoked = await until("the old address to be revoked", async () => {
    const r = await fetch(oldAddress).catch(() => null);
    return r && r.status === 401 ? 401 : 0;
  });
  check("its old address stopped working", revoked === 401);

  // --------------------------------------------------- the grid and Russian
  for (const [w, h] of [
    [390, 844],
    [820, 1180],
    [1199, 900],
    [1280, 820],
    [1920, 1080],
  ]) {
    await page.setViewportSize({ width: w, height: h });
    await page.waitForTimeout(250);
    await boardInView(page);
    const geo = await page.evaluate(() => {
      const win = document
        .querySelector("[data-testid=canvas-view]")
        .getBoundingClientRect();
      if (win.width < 100 || win.height < 100) return { shown: false };
      const bar = document
        .querySelector("[data-testid=canvas-bar]")
        .getBoundingClientRect();
      const head = document
        .querySelector("[data-testid=files-view] .files-header")
        .getBoundingClientRect();
      const mode = document
        .querySelector(".canvas-mode")
        .getBoundingClientRect();
      const zoomCtl = document
        .querySelector("[data-testid=canvas-zoom]")
        .getBoundingClientRect();
      return {
        shown: true,
        inside:
          win.left >= -0.5 &&
          win.right <= innerWidth + 0.5 &&
          win.bottom <= innerHeight + 0.5,
        bar: bar.bottom <= win.bottom + 0.5 && bar.left >= win.left - 0.5,
        head: head.right <= innerWidth + 0.5,
        controls:
          mode.right <= zoomCtl.left + 0.5 && zoomCtl.right <= win.right + 0.5,
        scroll: document.documentElement.scrollWidth <= innerWidth + 1,
      };
    });
    check(
      `the window fits at ${w}px`,
      geo.shown &&
        geo.inside &&
        geo.bar &&
        geo.head &&
        geo.controls &&
        geo.scroll,
      JSON.stringify(geo),
    );
  }
  await context.close();

  const ru = await openPage({ lang: "ru" });
  await ru.page.goto(
    `${RELAY}/?lang=ru#/s/${sid}/files?path=canvas%2Fsite.canvas`,
  );
  await ru.page.getByTestId("canvas-view").waitFor();
  const ruMode = await ru.page.getByTestId("canvas-mode-comment").textContent();
  check("the board speaks Russian", ruMode === "Комментарий", ruMode);
  for (const w of [390, 820, 1199, 1280]) {
    await ru.page.setViewportSize({ width: w, height: 844 });
    await ru.page.waitForTimeout(200);
    await boardInView(ru.page);
    const fits = await ru.page.evaluate(() => {
      const mode = document.querySelector(".canvas-mode");
      if (mode.getBoundingClientRect().width < 50) return false;
      const zoom = document
        .querySelector("[data-testid=canvas-zoom]")
        .getBoundingClientRect();
      return (
        mode.scrollWidth <= mode.clientWidth + 1 &&
        mode.getBoundingClientRect().right <= zoom.left + 0.5
      );
    });
    check(`the Russian controls of the board fit at ${w}px`, fits);
  }
  await ru.context.close();

  // ------------------------------------------------------ an Obsidian canvas
  // A .canvas file of the workspace opened in the Files window: it becomes
  // the chat's canvas, its page runs as a frame through the relay, its cards,
  // groups and edges are drawn, a card dragged on the board moves in the
  // file, and an edit of the file elsewhere (Obsidian) shows without a reload.
  {
    const canvasFile = path.join(workspace, "design", "shop.canvas");
    const ob = await openPage();
    await ob.page.goto(
      `${RELAY}/?lang=en#/s/${sid}/files?path=design%2Fshop.canvas`,
    );
    await ob.page.getByTestId("canvas-view").waitFor();
    const current = await until(
      "the file to be the chat's canvas",
      async () => {
        const b = await (
          await relayApi(`/coddy/sessions/${sid}/canvas`)
        ).json();
        return b.file === "design/shop.canvas" ? b : null;
      },
    ).catch(() => null);
    check("opening the file makes it the chat's canvas", !!current);
    // The board came with the workspace: its page waits for the person and
    // nothing of it loads until they let it run.
    const waiting = await until("the waiting page", () =>
      ob.page.evaluate(() => {
        const held = document.querySelector("[data-testid=canvas-frame-held]");
        return held
          ? {
              text: held.textContent || "",
              frames: document.querySelectorAll("iframe.canvas-frame-page")
                .length,
            }
          : null;
      }),
    ).catch(() => null);
    check(
      "the page of a board that came with the workspace waits, loading nothing",
      !!waiting &&
        waiting.text.includes("site/index.html") &&
        waiting.frames === 0,
      JSON.stringify(waiting),
    );
    const listed = await trustHeldBoard(ob.page);
    check(
      "the dialog names the page and the folder it reads",
      listed.includes("site/index.html") && listed.includes("reads site/"),
      listed,
    );
    const obFrame = await frameFor(ob.page, "index.html");
    const drawn = await until("the file's nodes", () =>
      ob.page.evaluate(() => {
        const q = (s) => document.querySelector(s);
        const card = q('[data-node-id="c0ffee0000000001"]');
        const note = q('[data-node-id="c0ffee0000000002"]');
        return card && note && note.textContent.includes("three")
          ? {
              subtitle:
                q(".files-tab.is-active .files-tab-name")?.textContent || "",
              heading: card.querySelector("h2")?.textContent || "",
              note: note.textContent,
              group: q("[data-testid=canvas-group]")?.textContent || "",
              edges: document.querySelectorAll("path.canvas-edge").length,
              label: q(".canvas-edge-label")?.textContent || "",
              link:
                q('[data-node-id="c0ffee0000000003"] a')?.getAttribute(
                  "href",
                ) || "",
            }
          : null;
      }),
    );
    check(
      "the tab names the file",
      drawn.subtitle.includes("shop.canvas"),
      drawn.subtitle,
    );
    check("a text card is rendered Markdown", drawn.heading === "Checkout");
    check("a note file node shows the note", drawn.note.includes("Brief"));
    check("a group shows its label", drawn.group === "Brief", drawn.group);
    check(
      "the edges are drawn with their label",
      drawn.edges === 2 && drawn.label === "opens",
      JSON.stringify(drawn),
    );
    check(
      "a link node links out",
      drawn.link === "https://jsoncanvas.org/",
      drawn.link,
    );
    await clickInFrame(ob.page, obFrame, "#add");
    const counted = await until("the count in the file's frame", () =>
      obFrame
        .evaluate(() => document.getElementById("count")?.textContent || "")
        .then((t) => (/count: [1-9]/.test(t) ? t : "")),
    ).catch(() => "");
    check("the file's page runs as a live frame", !!counted, counted);

    // Drag the text card 160px to the right.
    const card = ob.page.locator('[data-node-id="c0ffee0000000001"]');
    const box = await card.boundingBox();
    const scale = await ob.page.evaluate(() => {
      const el = document.querySelector('[data-node-id="c0ffee0000000001"]');
      return el.getBoundingClientRect().width / 620;
    });
    await ob.page.mouse.move(box.x + 40, box.y + box.height - 20);
    await ob.page.mouse.down();
    for (let i = 1; i <= 8; i++) {
      await ob.page.mouse.move(box.x + 40 + i * 20, box.y + box.height - 20);
    }
    await ob.page.mouse.up();
    const want = -720 + Math.round(160 / scale);
    const moved = await until("the card moved in the file", () => {
      const doc = JSON.parse(fs.readFileSync(canvasFile, "utf8"));
      const n = doc.nodes.find((x) => x.id === "c0ffee0000000001");
      return Math.abs(n.x - want) <= 2 ? n : null;
    }).catch(() => null);
    check(
      "a card dragged on the canvas moves in the file",
      !!moved,
      `want x ${want}, file ${fs.readFileSync(canvasFile, "utf8").slice(0, 400)}`,
    );
    const raw = fs.readFileSync(canvasFile, "utf8");
    check(
      "the file keeps what Coddy does not know, written as Obsidian writes it",
      // A node holding an object is one key a line, the geometry after the
      // other keys and the colour last; a node of plain values one line.
      raw.includes(
        '\t\t{\n\t\t\t"id":"c0ffee0000000001",\n\t\t\t"type":"text",\n',
      ) &&
        raw.includes(
          '\n\t\t\t"styleAttributes":{"textAlign":"left"},\n\t\t\t"x":',
        ) &&
        raw.includes('\n\t\t\t"color":"4"\n\t\t}') &&
        /\n\t\t\{"id":"c0ffee0000000002","type":"file",/.test(raw),
    );

    // The frame's size menu: a tablet, written into its node.
    const bar = ob.page.locator(
      '[data-testid=canvas-frame-bar][data-frame-id="5b0a0c0d0e0f1011"]',
    );
    await bar.getByRole("button", { name: "Size" }).click();
    await ob.page.getByRole("menuitemradio", { name: /Tablet/ }).click();
    const resized = await until("the tablet node in the file", () => {
      const doc = JSON.parse(fs.readFileSync(canvasFile, "utf8"));
      const n = doc.nodes.find((x) => x.id === "5b0a0c0d0e0f1011");
      return n.width === 820 && n.height === 1180 ? n : null;
    }).catch(() => null);
    check("a frame resized from its menu is resized in the file", !!resized);

    // Obsidian edits the file: the card's text changes on the canvas.
    fs.writeFileSync(
      canvasFile,
      raw.replace("## Checkout", "## Checkout in one step"),
    );
    const edited = await until(
      "the outside edit on the canvas",
      () =>
        ob.page.evaluate(
          () =>
            document.querySelector('[data-node-id="c0ffee0000000001"] h2')
              ?.textContent === "Checkout in one step",
        ),
      12000,
    ).catch(() => false);
    check("an edit of the file elsewhere shows on the open canvas", edited);

    // Preview off: the tab shows the file's JSON instead of its board.
    await ob.page.getByTestId("files-more").click();
    await ob.page.getByRole("menuitemcheckbox", { name: "Preview" }).click();
    const source = await until("the file's source", () =>
      ob.page.evaluate(
        () =>
          !document.querySelector("[data-testid=canvas-view]") &&
          [...document.querySelectorAll("[data-file-line]")].some((l) =>
            l.textContent.includes('"nodes"'),
          ),
      ),
    ).catch(() => false);
    check("Preview off shows the file's JSON", source);
    await ob.page.getByTestId("files-more").click();
    await ob.page.getByRole("menuitemcheckbox", { name: "Preview" }).click();
    await ob.page.getByTestId("canvas-view").waitFor();
    await ob.context.close();
  }

  // ------------------------------- a frame's address opened as a tab of its own
  // The open node (no token, no sign-in) keeps sessions of its own: one of its
  // turns puts the page on its canvas.
  const open = await openPage({ throughRelay: false, node: OPEN_NODE });
  await open.page.goto(`${OPEN_NODE}/?lang=en`);
  await ask(
    open.page,
    "Please show the shop on the canvas",
    "The shop is on the canvas.",
  );
  const openSid = await sessionIdOf(open.page);
  await open.context.close();
  const openBoard = await (
    await fetch(`${OPEN_NODE}/coddy/sessions/${openSid}/canvas`)
  )
    .json()
    .catch(() => null);
  const openFrame = openBoard?.frames?.[0];
  if (openFrame?.url) {
    const sessionsOf = async () => {
      const body = await (await fetch(`${OPEN_NODE}/coddy/sessions`))
        .json()
        .catch(() => ({}));
      return JSON.stringify(body).length;
    };
    const sessionsBefore = await sessionsOf();
    const tab = await browser.newContext();
    const top = await tab.newPage();
    await top.goto(`${OPEN_NODE}${openFrame.url}`);
    const topProbe = await top.evaluate(async (base) => {
      const out = { origin: self.origin };
      try {
        out.api = (await fetch(base + "/coddy/sessions")).status;
      } catch {
        out.api = "network error";
      }
      try {
        out.post = (
          await fetch(base + "/v1/responses", {
            method: "POST",
            body: JSON.stringify({ input: "hi" }),
          })
        ).status;
      } catch {
        out.post = "network error";
      }
      return out;
    }, OPEN_NODE);
    check(
      "opened as a tab of its own, the address is still sandboxed",
      topProbe.origin === "null",
      topProbe.origin,
    );
    check(
      "an open node refuses the page's read of its API",
      topProbe.api === 403 || topProbe.api === "network error",
      String(topProbe.api),
    );
    check(
      "an open node refuses the page's turn",
      topProbe.post === 403 || topProbe.post === "network error",
      String(topProbe.post),
    );
    await top.waitForTimeout(500);
    check(
      "the page's turn never started",
      (await sessionsOf()) === sessionsBefore,
    );
    const control = await fetch(`${OPEN_NODE}/coddy/sessions`);
    check(
      "the open node serves a client without an Origin (control)",
      control.status === 200,
      String(control.status),
    );
    const nullOrigin = await fetch(`${OPEN_NODE}/coddy/sessions`, {
      headers: { Origin: "null" },
    });
    check(
      "the open node refuses the same request from an opaque origin",
      nullOrigin.status === 403,
      String(nullOrigin.status),
    );
    await tab.close();
  } else {
    check("a frame on the open node", false, JSON.stringify(openBoard));
  }

  // ------------------------------------------- a long shared composer on a phone
  {
    const ph = await openPage({ width: 390, height: 540, hasTouch: true });
    await ph.page.goto(
      `${RELAY}/?lang=en#/s/${sid}/files?path=canvas%2Fsite.canvas`,
    );
    await ph.page.getByTestId("canvas-view").waitFor();
    await boardInView(ph.page);
    await ph.page.getByTestId("canvas-fit").click();
    const shopPh = await frameFor(ph.page, "Shop");
    await ph.page.getByTestId("canvas-mode-comment").click();
    const targets = [
      ".logo",
      "nav a:nth-child(1)",
      "nav a:nth-child(2)",
      "nav a:nth-child(3)",
      "h1.hero",
      "p.lead",
      "#add",
      "#count",
      ".card:nth-child(1)",
      ".card:nth-child(2)",
      ".card:nth-child(3)",
    ];
    for (const [i, sel] of targets.entries()) {
      await clickInFrame(ph.page, shopPh, sel);
      await ph.page.getByTestId("canvas-popover").waitFor({ timeout: 3000 });
      await ph.page
        .getByTestId("canvas-popover-note")
        .fill(`Make ${sel} clearer`);
      await ph.page.getByTestId("canvas-popover-add").click();
      await until(
        "the collapsed pick count",
        async () =>
          (
            await ph.page.getByTestId("canvas-compose-count").textContent()
          ).trim() === String(i + 1),
      );
    }
    const bar = ph.page.getByTestId("canvas-bar");
    await bar.getByTestId("canvas-compose-open").click();
    const field = bar.locator("#composer");
    await field.focus();
    await field.evaluate((el) =>
      el.setSelectionRange(el.value.length, el.value.length),
    );
    await ph.page.keyboard.insertText(
      "\n" +
        Array.from(
          { length: 14 },
          (_, i) => `Line ${i + 1} of the prompt.`,
        ).join("\n"),
    );
    await shoot(ph.page, "canvas-compose-picks-dark-390", { blur: false });
    for (const height of [540, 360]) {
      await ph.page.setViewportSize({ width: 390, height });
      const measurements = await ph.page.evaluate(() => {
        const board = document
          .querySelector("[data-testid=canvas-board]")
          .getBoundingClientRect();
        const visible = (el) => {
          const r = el.getBoundingClientRect();
          return (
            r.width > 0 &&
            r.height > 0 &&
            r.top >= 0 &&
            r.bottom <= innerHeight &&
            r.left >= 0 &&
            r.right <= innerWidth
          );
        };
        const picks = [
          ...document.querySelectorAll(
            "[data-testid=canvas-bar] [data-testid=canvas-pick]",
          ),
        ];
        return {
          board: board.height,
          picks: picks.length,
          scroll: document.documentElement.scrollWidth <= innerWidth + 1,
          send: visible(
            document.querySelector("[data-testid=canvas-bar] #btn-send"),
          ),
          field: visible(
            document.querySelector("[data-testid=canvas-bar] #composer"),
          ),
        };
      });
      check(
        `phone ${height}px keeps board, composer and Send visible without horizontal overflow`,
        measurements.board >= 100 &&
          measurements.scroll &&
          measurements.send &&
          measurements.field,
        JSON.stringify(measurements),
      );
      check(
        `phone ${height}px retains every pick`,
        measurements.picks === targets.length,
        JSON.stringify(measurements),
      );
      for (let i = 0; i < targets.length; i++) {
        const pick = bar.getByTestId("canvas-pick").nth(i);
        await pick.scrollIntoViewIfNeeded();
        check(
          `phone ${height}px reaches pick ${i + 1} and its remove button`,
          (await pick.isVisible()) &&
            (await pick.locator("button").isVisible()),
        );
      }
    }
    await bar.getByTestId("canvas-pick").first().locator("button").click();
    check(
      "phone removes a pick",
      (await bar.getByTestId("canvas-pick").count()) === targets.length - 1,
    );
    await bar.locator("#btn-send").click();
    check("phone composer remains open after sending", await field.isVisible());
    await ph.context.close();
  }

  // ----------------------------------------- a page that takes the focus
  // A page whose focus() reaches its frame off screen leaves the board where
  // the person put it: the camera is the only thing that moves the board, and
  // the board is no scroll container a focus could scroll (issue #679).
  {
    const fo = await openPage();
    await fo.page.goto(
      `${RELAY}/?lang=en#/s/${sid}/files?path=focus%2Ffocus.canvas`,
    );
    await fo.page.getByTestId("canvas-view").waitFor();
    await trustHeldBoard(fo.page);
    await frameFor(fo.page, "a.html");
    const bFrame = await frameFor(fo.page, "b.html");
    // Zoom in at A until it fills the board, so B is off screen.
    const zoomed = await fo.page.evaluate(async () => {
      const board = document.querySelector("[data-testid=canvas-board]");
      const a = () =>
        document
          .querySelector('iframe.canvas-frame-page[title="a.html"]')
          .getBoundingClientRect();
      for (let i = 0; i < 400; i++) {
        if (a().width >= board.getBoundingClientRect().width * 0.9) return true;
        const r = a();
        board.dispatchEvent(
          new WheelEvent("wheel", {
            deltaY: -20,
            clientX: r.x + r.width / 2,
            clientY: r.y + r.height / 2,
            bubbles: true,
            cancelable: true,
          }),
        );
        await new Promise((res) => requestAnimationFrame(res));
      }
      return false;
    });
    check("the focus fixture zoomed in until A fills the board", zoomed);
    const view = () =>
      fo.page.evaluate(() => {
        const board = document.querySelector("[data-testid=canvas-board]");
        const world = document.querySelector("[data-testid=canvas-world]");
        const rect = (title) => {
          const r = document
            .querySelector(`iframe.canvas-frame-page[title="${title}"]`)
            .getBoundingClientRect();
          return [r.x, r.y, r.width, r.height].map(Math.round);
        };
        const b = board.getBoundingClientRect();
        const bRect = rect("b.html");
        return {
          scroll: [board.scrollLeft, board.scrollTop],
          transform: world.style.transform,
          a: rect("a.html"),
          bOnScreen:
            bRect[0] < b.right &&
            bRect[0] + bRect[2] > b.left &&
            bRect[1] < b.bottom &&
            bRect[1] + bRect[3] > b.top,
          focus: document.activeElement?.getAttribute("title") || "",
        };
      });
    const before = await view();
    check(
      "zoomed in on A, B is off screen",
      !before.bOnScreen,
      JSON.stringify(before),
    );
    // What a composer or a dialog of the page does when it opens.
    await bFrame.evaluate(() => document.querySelector("input").focus());
    await fo.page.waitForTimeout(500);
    const after = await view();
    check(
      "the off-screen page took the focus",
      after.focus === "b.html",
      JSON.stringify(after),
    );
    check(
      "a page's focus() leaves the board where the person put it",
      after.scroll[0] === 0 &&
        after.scroll[1] === 0 &&
        after.transform === before.transform &&
        after.a.every((v, i) => Math.abs(v - before.a[i]) <= 1),
      JSON.stringify({ before, after }),
    );
    await fo.context.close();
  }

  await checkCanvasWrites();
  try {
    await checkAskSketch();
  } catch (err) {
    check(
      "Ask Coddy on a saved sketch",
      false,
      err && err.stack ? err.stack : String(err),
    );
  }

  // ------------------------------------------------------- documentation shots
  if (SHOTS) {
    for (const theme of ["dark", "light"]) {
      const s = await openPage({ throughRelay: false, theme });
      await s.page.goto(`${SHOTS_NODE}/?lang=en`);
      await ask(
        s.page,
        "Please show the shop on the canvas",
        "The shop is on the canvas.",
      );
      const shotSid = await sessionIdOf(s.page);
      // The page at phone size beside the one the agent showed, on the
      // agent's canvas of this session (each session of the shared stand
      // gets a file of its own).
      const added = await (
        await fetch(`${SHOTS_NODE}/coddy/sessions/${shotSid}/canvas/frames`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ path: "site/index.html", device: "phone" }),
        })
      ).json();
      await showCanvas(s.page, shotSid, added.file);
      await closeOtherTabs(s.page);
      await until("two frames", async () =>
        (await s.page.locator("iframe.canvas-frame-page").count()) === 2
          ? 2
          : 0,
      );
      await s.page.getByTestId("canvas-fit").click();
      await s.page.waitForTimeout(800);
      await shoot(s.page, `canvas-board-${theme}-1280`);
      if (theme === "dark") {
        await s.page.getByTestId("canvas-mode-comment").click();
        const f = await frameFor(s.page, "Shop");
        await clickInFrame(s.page, f, "h1.hero");
        await s.page
          .getByTestId("canvas-popover-note")
          .fill("Make the headline larger and use the accent colour");
        await shoot(s.page, "canvas-comment-dark-1280");
        await s.page.getByTestId("canvas-popover-add").click();
        await s.page.setViewportSize({ width: 390, height: 844 });
        await s.page.waitForTimeout(600);
        await boardInView(s.page);
        await s.page.getByTestId("canvas-fit").click();
        await s.page.waitForTimeout(600);
        await shoot(s.page, "canvas-board-dark-390");
      }
      await s.context.close();
    }
    // A board drawn in Obsidian, open on the canvas.
    for (const theme of ["dark", "light"]) {
      const s = await openPage({ throughRelay: false, theme });
      await s.page.goto(`${SHOTS_NODE}/?lang=en`);
      await ask(
        s.page,
        "Please show the shop on the canvas",
        "The shop is on the canvas.",
      );
      const shotSid = await sessionIdOf(s.page);
      await showCanvas(s.page, shotSid, "design/shop.canvas");
      // First the page waiting for the person, with the dialog open.
      await s.page.getByTestId("canvas-frame-held").first().waitFor();
      await closeOtherTabs(s.page);
      await s.page.getByTestId("canvas-fit").click();
      await s.page.waitForTimeout(600);
      await shoot(s.page, `canvas-held-${theme}-1280`);
      await s.page.getByTestId("canvas-held-run").first().click();
      await s.page.getByTestId("canvas-trust-dialog").waitFor();
      await s.page.waitForTimeout(300);
      await shoot(s.page, `canvas-trust-${theme}-1280`);
      await s.page.getByTestId("canvas-trust-confirm").click();
      await s.page
        .getByTestId("canvas-trust-dialog")
        .waitFor({ state: "detached" });
      await until("the note", () =>
        s.page.evaluate(() =>
          (
            document.querySelector('[data-node-id="c0ffee0000000002"]')
              ?.textContent || ""
          ).includes("three"),
        ),
      );
      await frameFor(s.page, "index.html");
      await s.page.getByTestId("canvas-fit").click();
      await s.page.waitForTimeout(900);
      // The shot shows the Obsidian file alone.
      await closeOtherTabs(s.page);
      await s.page.getByTestId("canvas-fit").click();
      await s.page.waitForTimeout(600);
      await shoot(s.page, `canvas-obsidian-${theme}-1280`);
      // Hold pages takes the approval back: the page waits again, which is
      // also what the next theme's pass starts from.
      await s.page.getByTestId("canvas-hold").click();
      const heldAgain = await s.page
        .getByTestId("canvas-frame-held")
        .first()
        .waitFor()
        .then(
          () => true,
          () => false,
        );
      check(`Hold pages makes the page wait again (${theme})`, heldAgain);
      await s.context.close();
    }
  }
} catch (err) {
  check("the run finished", false, err && err.stack ? err.stack : String(err));
} finally {
  await browser.close();
}

if (KEEP) {
  console.log(
    `stand kept: relay ${RELAY} (client token ${RELAY_TOKEN}), node ${NODE}, open node ${OPEN_NODE}; logs in ${scratch}`,
  );
  await new Promise(() => {});
}
console.log(
  failures.length
    ? `\n${failures.length} check(s) failed`
    : "\nall checks passed",
);
process.exit(failures.length ? 1 : 0);
