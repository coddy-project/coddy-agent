#!/usr/bin/env node
/**
 * Views of a session check: the chat header's view buttons (terminal, background
 * tasks), the dock beside the chat without a tab strip, the plate over the
 * composer with git's count that opens the edits window, discarding an edit,
 * and the Files window over the chat -
 * driven in a real browser against the real binary and reached through a
 * swarm relay, the path a remote operator takes.
 *
 * The script is self-contained. The workspace is a git repository on a
 * feature branch, and a scripted OpenAI-compatible model's first answer writes
 * a file through the `write` tool, so git has real edits to report. It starts
 * the binary twice: a `coddy serve` node that asks
 * for a bearer token, and a `coddy serve --swarm` relay that mounts it with its
 * own client token. The browser talks to the node through the relay's mount
 * only. A media file of the workspace plays from its signed address through
 * the relay, which carries that address to the node without vouching for it
 * (docs/operate/swarm.md). Every step prints what it checked; a failed check
 * fails the run. With CODDY_SHOTS_DIR set, a third process - a node without a
 * relay or a token - is where the documentation's screenshots are taken, so
 * they show the plain local setup.
 *
 * The System tab (Settings -> System, GET /coddy/status) is held to each
 * server's own document: on the local server, on the node through the relay,
 * on a remote environment chosen in the environment switcher (a fourth
 * server, the page's own, offering the node under httpserver.remotes), and
 * with the node stopped. Every stand runs with a HOME and a TMPDIR of its own
 * and nothing of the caller's environment, and its status names a config file
 * under that home.
 *
 * Usage, from the repository root:
 *   make build TAGS="http ui swarm"
 *   cd external/ui
 *   npm i --no-save playwright && npx playwright install chromium   # once
 *   CODDY_BIN=../../build/coddy npm run check:files
 *
 * Environment:
 *   CODDY_BIN           the binary (default ../../build/coddy from external/ui)
 *   CODDY_ENGINE        chromium (default), webkit or firefox
 *   CODDY_BROWSER_PATH  an installed Chromium instead of Playwright's download
 *   CODDY_PORT_BASE     first of five loopback ports (default 19890)
 *   CODDY_SHOTS_DIR     write the screenshots of the run there (docs and PR)
 *   CODDY_E2E_KEEP=1    leave the stand running after the checks, for a look
 */

import { spawn, spawnSync } from "node:child_process";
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
const PORT_BASE = Number(process.env.CODDY_PORT_BASE || 19890);
const SHOTS = process.env.CODDY_SHOTS_DIR || "";
const KEEP = process.env.CODDY_E2E_KEEP === "1";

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

// A 32x32 PNG: the picture a README in the workspace shows.
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAACAAAAAgCAIAAAD8GO2jAAAHe0lEQVR4nBXWweY6DRQG4O9y/ps2bdq0adOmTZs2Q4oSQ4oSQ4oyDClKDClKDClKPKRNm27s63du4Fkc7znvf/8CuUA+UAgUA6VAOVAJVAO1QBBoBNqBMNALDANRYBKYB5LAMrAJpIF94BTIAtfAIyDwDnwC38B//+pydfm6Ql2xrlRXrqvUVetqdUFdo65dF9b16oZ1Ud2kbl6X1C3rNnVp3b7uVJfVXesederedZ+6b/0HNOWa8k2FpmJTqancVGmqNtWagqZGU7spbOo1DZuipknTvClpWjZtmtKmfdOpKWu6Nj2aNL2bPk3f5g9oybXkWwotxZZSS7ml0lJtqbUELY2WdkvY0msZtkQtk5Z5S9KybNm0pC37llNL1nJtebRoebd8Wr6tH9CR68h3FDqKHaWOckelo9pR6wg6Gh3tjrCj1zHsiDomHfOOpGPZselIO/Ydp46s49rx6NDx7vh0fDs/IJQL5UOFUDFUCpVDlVA1VAsFoUaoHQpDvdAwFIUmoXkoCS1Dm1Aa2odOoSx0DT1CQu/QJ/QNf0BXrivfVegqdpW6yl2VrmpXrSvoanS1u8KuXtewK+qadM27kq5l16Yr7dp3nbqyrmvXo0vXu+vT9e3+gL5cX76v0FfsK/WV+yp91b5aX9DX6Gv3hX29vmFf1Dfpm/clfcu+TV/at+879WV9175Hn75336fv2/8BA7mB/EBhoDhQGigPVAaqA7WBYKAx0B4IB3oDw4FoYDIwH0gGlgObgXRgP3AayAauA48BA++Bz8B38ANGciP5kcJIcaQ0Uh6pjFRHaiPBSGOkPRKO9EaGI9HIZGQ+kowsRzYj6ch+5DSSjVxHHiNG3iOfke/oB0RykXykEClGSpFypBKpRmqRINKItCNhpBcZRqLIJDKPJJFlZBNJI/vIKZJFrpFHROQd+US+0Q8Yy43lxwpjxbHSWHmsMlYdq40FY42x9lg41hsbjkVjk7H5WDK2HNuMpWP7sdNYNnYde4wZe499xr7jHzCVm8pPFaaKU6Wp8lRlqjpVmwqmGlPtqXCqNzWciqYmU/OpZGo5tZlKp/ZTp6ls6jr1mDL1nvpMfac/YCY3k58pzBRnSjPlmcpMdaY2E8w0Ztoz4UxvZjgTzUxm5jPJzHJmM5PO7GdOM9nMdeYxY+Y985n5zn5ALBfLxwqxYqwUK8cqsWqsFgtijVg7FsZ6sWEsik1i81gSW8Y2sTS2j51iWewae8TE3rFP7Bv/gEQukU8UEsVEKVFOVBLVRC0RJBqJdiJM9BLDRJSYJOaJJLFMbBJpYp84JbLENfFISLwTn8Q3+QELuYX8QmGhuFBaKC9UFqoLtYVgobHQXggXegvDhWhhsjBfSBaWC5uFdGG/cFrIFq4LjwUL74XPwnfxA1ZyK/mVwkpxpbRSXqmsVFdqK8FKY6W9Eq70VoYr0cpkZb6SrCxXNivpyn7ltJKtXFceK1beK5+V7+oHrOXW8muFteJaaa28VlmrrtXWgrXGWnstXOutDdeitcnafC1ZW65t1tK1/dppLVu7rj3WrL3XPmvf9Q/Yym3ltwpbxa3SVnmrslXdqm0FW42t9la41dsabkVbk635VrK13NpspVv7rdNWtnXdemzZem99tr7bH5DKpfKpQqqYKqXKqUqqmqqlglQj1U6FqV5qmIpSk9Q8laSWqU0qTe1Tp1SWuqYeKal36pP6pj9gJ7eT3ynsFHdKO+Wdyk51p7YT7DR22jvhTm9nuBPtTHbmO8nOcmezk+7sd0472c5157Fj573z2fnufsBB7iB/UDgoHpQOygeVg+pB7SA4aBy0D8KD3sHwIDqYHMwPkoPlweYgPdgfnA6yg+vB48DB++Bz8D38gKPcUf6ocFQ8Kh2VjypH1aPaUXDUOGofhUe9o+FRdDQ5mh8lR8ujzVF6tD86HWVH16PHkaP30efoe/wBZ7mz/FnhrHhWOiufVc6qZ7Wz4Kxx1j4Lz3pnw7PobHI2P0vOlmebs/Rsf3Y6y86uZ48zZ++zz9n3/AMyuUw+U8gUM6VMOVPJVDO1TJBpZNqZMNPLDDNRZpKZZ5LMMrPJpJl95pTJMtfMIyPzznwy3+wHXOQu8heFi+JF6aJ8UbmoXtQugovGRfsivOhdDC+ii8nF/CK5WF5sLtKL/cXpIru4XjwuXLwvPhffyw+4yd3kbwo3xZvSTfmmclO9qd0EN42b9k1407sZ3kQ3k5v5TXKzvNncpDf7m9NNdnO9edy4ed98br63H3CXu8vfFe6Kd6W78l3lrnpXuwvuGnftu/Cudze8i+4md/O75G55t7lL7/Z3p7vs7nr3uHP3vvvcfe8/4Cn3lH8qPBWfSk/lp8pT9an2FDw1ntpP4VPvafgUPU2e5k/J0/Jp85Q+7Z9OT9nT9enx5On99Hn6Pn8AOfIUKFKiTIUqtb+arEH7r0rpMfx7tybM/06yJZu/2Npz+lutKw9/8+bD1w94yb3kXwovxZfSS/ml8lJ9qb0EL42X9kv40nsZvkQvk5f5S/KyfNm8pC/7l9NL9nJ9ebx4eb98Xr4v/wNI+shbtfx5wgAAAABJRU5ErkJggg==",
  "base64",
);

/** Half a second of a 440 Hz tone: a WAV the browser can play and measure. */
function toneWav() {
  const rate = 8000;
  const samples = rate / 2;
  const data = Buffer.alloc(samples * 2);
  for (let i = 0; i < samples; i++) {
    data.writeInt16LE(
      Math.round(Math.sin((2 * Math.PI * 440 * i) / rate) * 8000),
      i * 2,
    );
  }
  const head = Buffer.alloc(44);
  head.write("RIFF", 0);
  head.writeUInt32LE(36 + data.length, 4);
  head.write("WAVE", 8);
  head.write("fmt ", 12);
  head.writeUInt32LE(16, 16);
  head.writeUInt16LE(1, 20);
  head.writeUInt16LE(1, 22);
  head.writeUInt32LE(rate, 24);
  head.writeUInt32LE(rate * 2, 28);
  head.writeUInt16LE(2, 32);
  head.writeUInt16LE(16, 34);
  head.write("data", 36);
  head.writeUInt32LE(data.length, 40);
  return Buffer.concat([head, data]);
}

/**
 * A one-page PDF a viewer can draw: its objects, then a cross-reference table
 * of their byte offsets (ASCII, so a character is a byte).
 */
function tinyPdf(text) {
  const stream = `BT /F1 28 Tf 40 110 Td (${text}) Tj ET`;
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 200] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
    `<< /Length ${stream.length} >>\nstream\n${stream}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  let out = "%PDF-1.4\n";
  const offsets = objects.map((body, i) => {
    const at = out.length;
    out += `${i + 1} 0 obj\n${body}\nendobj\n`;
    return at;
  });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const at of offsets) out += `${String(at).padStart(10, "0")} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return out;
}

/** A neutral workspace: a README, notes, sources a few folders down, a picture, a sound, a PDF, an SVG and a page. */
function seedWorkspace(dir) {
  const write = (rel, body) => {
    const file = path.join(dir, rel);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, body);
  };
  write(
    "README.md",
    "# Demo workspace\n\nA small project the agent works in. The plan is in [the notes](notes/plan.md).\n\n![Logo](assets/logo.png)\n\n```mermaid\nflowchart LR\n  Plan --> Build --> Ship\n```\n",
  );
  write(
    "notes/plan.md",
    "# Plan\n\n1. Read the code\n2. Write the release notes\n3. Ship\n",
  );
  write(
    "src/main.go",
    [
      "package main",
      "",
      'import "fmt"',
      "",
      "// main prints a greeting and the answer.",
      "func main() {",
      '\tfmt.Println("hello from the demo")',
      "\tfmt.Println(answer())",
      "}",
      "",
      "func answer() int {",
      "\treturn 42",
      "}",
      "",
    ].join("\n"),
  );
  write(
    "src/deep/nested/util.ts",
    "export function clamp(n: number, lo: number, hi: number) {\n  return Math.min(hi, Math.max(lo, n));\n}\n",
  );
  write("assets/logo.png", PNG);
  write("media/tone.wav", toneWav());
  write(
    "docs/changelog.txt",
    Array.from(
      { length: 700 },
      (_, i) => `entry ${i + 1}: a change worth a line`,
    ).join("\n") + "\n",
  );
  write("docs/brief.pdf", tinyPdf("Release brief"));
  // A picture and a page that try to run a script and fetch a beacon: the
  // window shows them and neither happens.
  write(
    "art/diagram.svg",
    [
      '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="240" height="120" viewBox="0 0 240 120">',
      '  <rect x="8" y="8" width="224" height="104" rx="14" fill="#2f6feb"/>',
      '  <circle cx="60" cy="60" r="28" fill="#ffd33d"/>',
      '  <text x="104" y="68" font-family="sans-serif" font-size="22" fill="#fff">Coddy</text>',
      `  <image href="${BEACON}/svg.png" width="1" height="1" opacity="0"/>`,
      "  <script>document.title = 'svg script ran'</script>",
      "</svg>",
      "",
    ].join("\n"),
  );
  write(
    "site/report.html",
    [
      "<!DOCTYPE html>",
      "<html><head><title>Release report</title>",
      "<style>body { font-family: sans-serif; margin: 24px; } h1 { color: #b04a00; } td, th { border: 1px solid #ccc; padding: 4px 10px; }</style>",
      `<link rel="stylesheet" href="${BEACON}/page.css">`,
      "</head><body>",
      "<h1>Release report</h1>",
      "<p>Three changes are ready to ship.</p>",
      "<table><tr><th>Change</th><th>State</th></tr><tr><td>Files window</td><td>ready</td></tr><tr><td>Edits window</td><td>ready</td></tr></table>",
      `<img src="${BEACON}/page.png" alt="">`,
      `<p><a href="${BEACON}/out">Read more</a></p>`,
      "<script>document.body.dataset.ran = 'yes'</script>",
      "</body></html>",
      "",
    ].join("\n"),
  );
  write(
    "src/doc.go",
    "/*\nPackage demo greets and answers;\nthis comment spans three lines.\n*/\npackage main\n",
  );
  write(".hidden/secret.txt", "not listed until hidden files are shown\n");
  // A repository on a feature branch: the Edits view is what git reports.
  const git = (...args) => {
    const res = spawnSync("git", args, {
      cwd: dir,
      env: {
        ...process.env,
        GIT_CONFIG_GLOBAL: os.devNull,
        GIT_CONFIG_SYSTEM: os.devNull,
        GIT_AUTHOR_NAME: "Demo",
        GIT_AUTHOR_EMAIL: "demo@example.com",
        GIT_COMMITTER_NAME: "Demo",
        GIT_COMMITTER_EMAIL: "demo@example.com",
      },
    });
    if (res.status !== 0)
      throw new Error(`git ${args.join(" ")}: ${res.stderr}`);
  };
  git("init", "-q", "-b", "main");
  git("add", "-A");
  git("commit", "-q", "-m", "Demo workspace");
  git("checkout", "-q", "-b", "feat/release-notes");
}

// ------------------------------------------------------------ scripted model

/** Every request is recorded; a prompt asking for release notes writes them. */
const model = { requests: [] };

function textOf(m) {
  return typeof m.content === "string"
    ? m.content
    : Array.isArray(m.content)
      ? m.content.map((p) => p.text || "").join("")
      : "";
}

function startModel(port) {
  const server = http.createServer((req, res) => {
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
            data: [{ id: "coddy-demo", object: "model" }],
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
      // Coddy follows the typed prompt with a turn context of its own, so the
      // prompt is looked for among every user message, and a tool result in the
      // conversation means the file is already written.
      const asked = messages
        .filter((m) => m.role === "user")
        .map(textOf)
        .join("\n");
      const wrote = messages.some((m) => m.role === "tool");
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
                message: { role: "assistant", content: "Release notes" },
              },
            ],
            usage: { prompt_tokens: 1, completion_tokens: 2, total_tokens: 3 },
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
      if (!wrote && /release notes/i.test(asked)) {
        const args = JSON.stringify({
          path: "notes/release.md",
          content:
            "# Release notes\n\n- Files open in a window of their own.\n- Edits and background tasks share the dock.\n",
        });
        send(
          chunk({
            tool_calls: [
              {
                index: 0,
                id: "call_write_1",
                type: "function",
                function: { name: "write", arguments: args },
              },
            ],
          }),
        );
        send(chunk({}, "tool_calls"));
      } else {
        for (const piece of [
          "Done:",
          "the",
          "notes",
          "are",
          "in",
          "notes/release.md.",
        ]) {
          await new Promise((r) => setTimeout(r, 20));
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

// ------------------------------------------------------------------- stand

const procs = [];
// The real path: a stand's HOME and the config path it is given must spell the
// same folder, or its status cannot write the config file as `~/config.yaml`.
const scratch = fs.realpathSync(
  fs.mkdtempSync(path.join(os.tmpdir(), "coddy-files-check-")),
);

/**
 * Starts a stand with an environment of its own: its HOME is its home folder
 * (so `~/.agents/agents` and the rest of what a person's home holds are its
 * own, and the config file is `~/config.yaml`) and its TMPDIR a folder under
 * it. Nothing of the caller's environment reaches it, no CODDY_* variable
 * included: an inherited CODDY_CONFIG would outrank the home it is given.
 */
function start(args, name, home) {
  const log = fs.openSync(path.join(scratch, `${name}.log`), "w");
  const tmp = path.join(home, "tmp");
  fs.mkdirSync(tmp, { recursive: true });
  const proc = spawn(BIN, args, {
    stdio: ["ignore", log, log],
    detached: false,
    env: { PATH: process.env.PATH, HOME: home, TMPDIR: tmp },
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

const MODEL_PORT = PORT_BASE;
const NODE_PORT = PORT_BASE + 1;
const RELAY_PORT = PORT_BASE + 2;
const SHOTS_NODE_PORT = PORT_BASE + 3;
const REMOTE_PAGE_PORT = PORT_BASE + 4;
// Nothing listens here: a workspace page or picture that fetched from it would
// show up in the browser's requests, which the formats scenario counts.
const BEACON = `http://127.0.0.1:${PORT_BASE + 9}/beacon`;
const NODE = `http://127.0.0.1:${NODE_PORT}`;
const RELAY = `http://127.0.0.1:${RELAY_PORT}`;
const SHOTS_NODE = `http://127.0.0.1:${SHOTS_NODE_PORT}`;
// The page's own server of the remote-environment scenario: it serves the web
// UI and offers the node as a remote; the node answers the page's origin.
const REMOTE_PAGE = `http://127.0.0.1:${REMOTE_PAGE_PORT}`;
const NODE_TOKEN = "files-check-node-token";
const RELAY_TOKEN = "files-check-client-token";
const REMOTE_NAME = "system-remote";
const MOUNT = `${RELAY}/swarm/nodes/node`;

const nodeHome = path.join(scratch, "node");
const relayHome = path.join(scratch, "relay");
const shotsHome = path.join(scratch, "shots");
const remoteHome = path.join(scratch, "remote");
const workspace = path.join(scratch, "demo-workspace");
const shotsWorkspace = path.join(scratch, "shots", "demo-workspace");
const relayWorkspace = path.join(relayHome, "workspace");
const remoteWorkspace = path.join(remoteHome, "workspace");
for (const d of [
  nodeHome,
  relayHome,
  shotsHome,
  remoteHome,
  workspace,
  shotsWorkspace,
  relayWorkspace,
  remoteWorkspace,
])
  fs.mkdirSync(d, { recursive: true });
seedWorkspace(workspace);
seedWorkspace(shotsWorkspace);

const modelServer = await startModel(MODEL_PORT);
const nodeConfig = `providers:
  - name: stub
    type: openai
    api_base: "http://127.0.0.1:${MODEL_PORT}/v1"
    api_key: "sk-stub"
models:
  - model: stub/coddy-demo
    max_context_tokens: 131072
agent:
  model: stub/coddy-demo
tools:
  permission_mode: bypass
logger:
  level: warn
  outputs: [stderr]
`;
// The node answers the origin of the remote-environment page: the browser reads
// the node from there, so the node's own CORS answer is all it has. Its address
// and token are in its configuration and not on its command line, so a listen
// address moved in the configuration is a restart pending (a flag would win).
fs.writeFileSync(
  path.join(nodeHome, "config.yaml"),
  `${nodeConfig}httpserver:
  host: 127.0.0.1
  port: ${NODE_PORT}
  auth_token: "${NODE_TOKEN}"
  cors:
    enable: true
    allowed_origins: ["${REMOTE_PAGE}"]
`,
);
fs.writeFileSync(path.join(shotsHome, "config.yaml"), nodeConfig);
// The page's own server offers the node, with its token, as a remote
// environment of the switcher.
fs.writeFileSync(
  path.join(remoteHome, "config.yaml"),
  `${nodeConfig}httpserver:
  remotes:
    - name: ${REMOTE_NAME}
      url: "${NODE}"
      token: "${NODE_TOKEN}"
`,
);
// The relay lets the node's own web UI read through it from the node's origin:
// the cross-origin case, where the relay's CORS answer is all the browser has.
fs.writeFileSync(
  path.join(relayHome, "config.yaml"),
  `swarm:
  name: "relay"
  cors:
    enable: true
    allowed_origins: ["${NODE}"]
  upstreams:
    - name: "node"
      url: "${NODE}"
      kind: "agent"
      token: "${NODE_TOKEN}"
logger:
  level: warn
  outputs: [stderr]
`,
);
const nodeProc = start(
  [
    "serve",
    "--config",
    path.join(nodeHome, "config.yaml"),
    "--home",
    nodeHome,
    "--cwd",
    workspace,
  ],
  "node",
  nodeHome,
);
start(
  [
    "serve",
    "--config",
    path.join(relayHome, "config.yaml"),
    "--home",
    relayHome,
    "--cwd",
    relayWorkspace,
    "--swarm",
    "--http=false",
    "--swarm-host",
    "127.0.0.1",
    "--swarm-port",
    String(RELAY_PORT),
    "--swarm-auth-token",
    RELAY_TOKEN,
  ],
  "relay",
  relayHome,
);
// A plain node without a token: the screenshots are taken on it, and the
// documentation reader is read from it on every run.
start(
  [
    "serve",
    "--config",
    path.join(shotsHome, "config.yaml"),
    "--home",
    shotsHome,
    "--cwd",
    shotsWorkspace,
    "-H",
    "127.0.0.1",
    "-P",
    String(SHOTS_NODE_PORT),
  ],
  "shots-node",
  shotsHome,
);
// The page's own server of the remote-environment scenario, a plain node.
start(
  [
    "serve",
    "--config",
    path.join(remoteHome, "config.yaml"),
    "--home",
    remoteHome,
    "--cwd",
    remoteWorkspace,
    "-H",
    "127.0.0.1",
    "-P",
    String(REMOTE_PAGE_PORT),
  ],
  "remote-page",
  remoteHome,
);
await waitFor(`${SHOTS_NODE}/v1/models`, "the screenshot node");
await waitFor(
  `${REMOTE_PAGE}/v1/models`,
  "the remote-environment page's server",
);
await waitFor(`${NODE}/v1/models`, "the node", {
  Authorization: `Bearer ${NODE_TOKEN}`,
});
await waitFor(`${RELAY}/swarm/info`, "the relay");
let mounted = false;
for (let i = 0; i < 80 && !mounted; i++) {
  const res = await fetch(`${MOUNT}/v1/models`, {
    headers: { Authorization: `Bearer ${RELAY_TOKEN}` },
  }).catch(() => null);
  mounted = !!res && res.ok;
  if (!mounted) await new Promise((r) => setTimeout(r, 250));
}
if (!mounted)
  throw new Error(
    `the node never came up behind the relay's mount; logs in ${scratch}`,
  );

// ----------------------------------------------------------------- browser

const browser = await playwright[ENGINE].launch(
  BROWSER_PATH && ENGINE === "chromium" ? { executablePath: BROWSER_PATH } : {},
);
console.log(`engine: ${ENGINE}`);

/**
 * A page pointed at the node through the relay, or at the screenshot node.
 * `from` is the origin the page is served from: the relay's own (same origin as
 * the mount) unless a test asks for another.
 */
async function openPage({
  throughRelay = true,
  pickedFolder = "",
  width = 1280,
  height = 820,
  theme = "dark",
  from = "",
  using = browser,
  touch = false,
} = {}) {
  const context = await using.newContext({
    viewport: { width, height },
    ...(touch ? { hasTouch: true, isMobile: ENGINE === "chromium" } : {}),
    deviceScaleFactor: 1,
    colorScheme: theme === "light" ? "light" : "dark",
    locale: "en-US",
    acceptDownloads: true,
  });
  const origin = from || (throughRelay ? RELAY : SHOTS_NODE);
  await context.addCookies([
    { name: "coddy_ui_theme", value: theme, url: origin },
    { name: "coddy_ui_lang", value: "en", url: origin },
  ]);
  // A fresh browser starts in the server user's home, not the stand's --cwd.
  if (pickedFolder) {
    const key = throughRelay ? `remote:${MOUNT}` : "local";
    await context.addCookies([
      {
        name: "coddy_workspace_dir",
        value: encodeURIComponent(JSON.stringify({ [key]: pickedFolder })),
        url: origin,
      },
    ]);
  }
  if (throughRelay) {
    await context.addInitScript(
      `localStorage.setItem("coddy_env", ${JSON.stringify(JSON.stringify({ mode: "remote", baseUrl: MOUNT, token: RELAY_TOKEN }))});`,
    );
  }
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (err) => {
    errors.push(err.message);
    console.log(`     page error: ${err.message}`);
  });
  page.on("console", (msg) => {
    if (msg.type() === "error")
      console.log(`     console error: ${msg.text().slice(0, 300)}`);
  });
  const mountRequests = [];
  page.on("request", (r) => {
    if (r.url().startsWith(MOUNT))
      mountRequests.push(`${r.method()} ${r.url().slice(MOUNT.length)}`);
  });
  return { context, page, origin, mountRequests, errors };
}

async function shoot(page, name) {
  if (!SHOTS) return;
  fs.mkdirSync(SHOTS, { recursive: true });
  await page.evaluate(
    () =>
      document.activeElement instanceof HTMLElement &&
      document.activeElement.blur(),
  );
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(SHOTS, `${name}.png`) });
  console.log(`     shot ${name}.png`);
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

async function setReadOnly(win, enabled) {
  await win.getByTestId("files-more").click();
  const item = win.getByRole("menuitemcheckbox", {
    name: /^(Read only|Только чтение)$/,
  });
  await item.waitFor();
  if ((await item.getAttribute("aria-checked")) !== String(enabled)) {
    await item.click();
  } else {
    await win.page().keyboard.press("Escape");
  }
}

async function readPreview(win) {
  await setReadOnly(win, true);
}

const composer = (page) => page.getByRole("textbox", { name: "Message" });

async function sessionIdOf(page) {
  return until("a session id in the address", () =>
    page.evaluate(() => (location.hash.match(/#\/s\/([^/?]+)/) || [])[1] || ""),
  );
}

/** Runs the turn that writes the release notes, and waits for its answer. */
async function writeReleaseNotes(page) {
  await composer(page).waitFor();
  await composer(page).fill("Write the release notes, see @notes/plan.md:3");
  await composer(page).press("Enter");
  await page
    .getByText("Done: the notes are in")
    .first()
    .waitFor({ timeout: 30000 });
  return sessionIdOf(page);
}

/**
 * The view buttons of the chat header as the reader sees them: which, what
 * tooltip, pressed or not, where, how big the icon is, and whether what stands
 * in a button with no text is centred in it.
 */
const viewButtons = (page) =>
  page.$$eval("[data-testid=chat-views] button", (buttons) => {
    const header = document
      .querySelector(".chat-header")
      .getBoundingClientRect();
    const title = document.querySelector(".chat-title").getBoundingClientRect();
    return buttons.map((b) => {
      const r = b.getBoundingClientRect();
      const glyph = b.querySelector("svg.chat-view-icon, .bgtask-dot");
      const icon = glyph.getBoundingClientRect();
      const count = b.querySelector(".chat-view-count");
      return {
        id: b.getAttribute("data-testid"),
        text: b.textContent,
        centred:
          Math.abs(icon.left + icon.width / 2 - (r.left + r.width / 2)) <=
            0.5 &&
          Math.abs(icon.top + icon.height / 2 - (r.top + r.height / 2)) <= 0.5,
        tip: b.parentElement.querySelector(".chat-view-tip")?.textContent || "",
        dot: glyph.classList.contains("bgtask-dot"),
        count: count ? count.textContent : "",
        pressed: b.getAttribute("aria-pressed"),
        icon: Math.round(icon.width),
        box: {
          left: r.left,
          right: r.right,
          top: r.top,
          bottom: r.bottom,
          width: r.width,
          height: r.height,
        },
        inHeader:
          r.left >= header.left - 0.5 &&
          r.right <= header.right + 0.5 &&
          r.top >= header.top - 0.5 &&
          r.bottom <= header.bottom + 0.5,
        besideTitle: r.left >= title.right - 0.5 && title.width > 40,
      };
    });
  });

/**
 * How far each icon beside a word sits from the middle of that word's
 * lowercase letters (the x-height band above the baseline): the view buttons
 * of the header with their names, and the repository and branch of the bar
 * over the composer. Centred on the line box instead, an icon reads a pixel
 * high next to lowercase text. Items whose word is hidden (a phone's icon-only
 * buttons) are left out.
 */
function iconOffsets(page) {
  return page.evaluate(() => {
    const out = [];
    for (const item of document.querySelectorAll(
      ".chat-view-btn, .workspace-bar-item",
    )) {
      const label = item.querySelector(".chat-view-count, .workspace-bar-text");
      const icon = item.querySelector("svg, .bgtask-dot");
      if (!label || !icon || label.getBoundingClientRect().width === 0)
        continue;
      const probe = document.createElement("span");
      probe.style.cssText =
        "display:inline-block;width:0;height:0;vertical-align:baseline";
      label.appendChild(probe);
      const baseline = probe.getBoundingClientRect().bottom;
      probe.remove();
      const cs = getComputedStyle(label);
      const ctx = document.createElement("canvas").getContext("2d");
      ctx.font = `${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
      const xMid = baseline - ctx.measureText("x").actualBoundingBoxAscent / 2;
      const r = icon.getBoundingClientRect();
      out.push({
        id: item.getAttribute("data-testid"),
        off: Math.round(((r.top + r.bottom) / 2 - xMid) * 100) / 100,
      });
    }
    return out;
  });
}

/**
 * The plate over the composer and how it sits: joined to the top edge of the
 * composer card with the same left and right edges, the card's top corners
 * squared under it, git's count the last thing on it at its right edge, and
 * the count's look at rest.
 */
function plate(page) {
  return page.evaluate(() => {
    const el = document.querySelector("[data-testid=workspace-bar]");
    const card = document.querySelector(".composer-card");
    if (!el || !card) return null;
    const b = el.getBoundingClientRect();
    const c = card.getBoundingClientRect();
    const count = el.querySelector("[data-testid=workspace-bar-edits]");
    const k = count?.getBoundingClientRect();
    const padRight = parseFloat(getComputedStyle(el).paddingRight) || 0;
    const cardCs = getComputedStyle(card);
    const countCs = count ? getComputedStyle(count) : null;
    return {
      repo: el.querySelector("[data-testid=workspace-bar-repo]")?.textContent,
      branch: el.querySelector("[data-testid=workspace-bar-branch]")
        ?.textContent,
      edits: count?.textContent,
      joined: Math.abs(c.top - b.bottom) <= 1,
      sameEdges:
        Math.abs(b.left - c.left) <= 1 && Math.abs(b.right - c.right) <= 1,
      cardSquareTop:
        parseFloat(cardCs.borderTopLeftRadius) === 0 &&
        parseFloat(cardCs.borderTopRightRadius) === 0,
      countAtRight:
        !!k &&
        el.lastElementChild === count &&
        Math.abs(b.right - padRight - 1 - k.right) <= 1.5,
      // How tall the count looks, and whether a finger 8px above it still
      // lands on it (the hit area a touch screen lays over it).
      countHeight: k ? Math.round(k.height) : 0,
      // The repository's icon stands on the placeholder's left edge.
      repoOnPlaceholder: (() => {
        const icon = el
          .querySelector("[data-testid=workspace-bar-repo] .workspace-bar-icon")
          ?.getBoundingClientRect();
        const ta = document.querySelector("textarea#composer");
        if (!icon || !ta) return false;
        return (
          Math.abs(
            icon.left -
              (ta.getBoundingClientRect().left +
                parseFloat(getComputedStyle(ta).paddingLeft)),
          ) <= 1
        );
      })(),
      hitAbove:
        !!k &&
        !!document
          .elementFromPoint((k.left + k.right) / 2, k.top - 8)
          ?.closest("[data-testid=workspace-bar-edits]"),
      // Git's count and the improve-prompt wand under it end on one line.
      countOverWand: (() => {
        const wand = card
          .querySelector("[data-testid=composer-enhance-btn]")
          ?.getBoundingClientRect();
        return !!k && !!wand && Math.abs(k.right - wand.right) <= 1;
      })(),
      rest: countCs
        ? {
            outline: countCs.outlineStyle,
            transparent: /^rgba\(0, 0, 0, 0\)$|^transparent$/.test(
              countCs.backgroundColor,
            ),
            border:
              countCs.borderTopStyle === "solid" ? countCs.borderTopColor : "",
          }
        : null,
      folderChip: !!card.querySelector("[data-testid=composer-workspace-chip]"),
      box: { left: b.left, right: b.right, top: b.top, bottom: b.bottom },
      card: { left: c.left, right: c.right, top: c.top },
      count: k ? { left: k.left, right: k.right } : null,
    };
  });
}

/**
 * How a view button looks: its text, border and ground colours now and at
 * rest (a fresh button of the same class beside it), and the page's text and
 * accent colours to tell a brightened button from one in the accent.
 */
async function pressedLook(page, testId) {
  // The colours move over 140 ms; read them once every transition of the
  // button has ended (a loaded machine stretches a fixed wait past it).
  await page.waitForFunction(
    (id) => {
      const btn = document.querySelector(`[data-testid=${id}]`);
      return (
        !!btn && btn.getAnimations().every((a) => a.playState !== "running")
      );
    },
    testId,
    { timeout: 5000 },
  );
  return page.evaluate((id) => {
    const btn = document.querySelector(`[data-testid=${id}]`);
    const resolve = (value) => {
      const probe = document.createElement("span");
      probe.style.color = value;
      document.body.appendChild(probe);
      const out = getComputedStyle(probe).color;
      probe.remove();
      return out;
    };
    const twin = document.createElement("button");
    twin.className = "chat-view-btn";
    btn.parentElement.appendChild(twin);
    const rest = getComputedStyle(twin);
    const restLook = {
      border: rest.borderTopColor,
      background: rest.backgroundColor,
    };
    twin.remove();
    const cs = getComputedStyle(btn);
    return {
      pressed: btn.getAttribute("aria-pressed"),
      color: cs.color,
      border: cs.borderTopColor,
      background: cs.backgroundColor,
      rest: restLook,
      text: resolve("var(--text)"),
      accent: resolve("var(--accent)"),
    };
  }, testId);
}

/**
 * Where an icon should sit against its word: the header's on the middle of
 * the lowercase letters, the plate's a pixel above it (their glyphs carry
 * their ink low and read as sunk on the middle).
 */
function iconSitsRight(o) {
  return o.id.startsWith("workspace-bar-")
    ? o.off >= -1.75 && o.off <= -0.25
    : Math.abs(o.off) <= 0.75;
}

/** Where a window over the chat stands in the viewport. */
function frameOf(page, selector) {
  return page.evaluate((sel) => {
    const r = document.querySelector(sel).getBoundingClientRect();
    const round = (n) => Math.round(n * 10) / 10;
    return {
      top: round(r.top),
      bottom: round(r.bottom),
      left: round(r.left),
      right: round(r.right),
      vw: window.innerWidth,
      vh: window.innerHeight,
    };
  }, selector);
}

/** The edits window's frame at 1280px, which the Files window's must match. */
let editsFrame = null;

/** No element sticks out of the viewport sideways, and the page does not scroll sideways. */
function sideways(page) {
  return page.evaluate(() => ({
    pageScroll: document.documentElement.scrollWidth - window.innerWidth,
    window: (() => {
      const r = document
        .querySelector("[data-testid=files-view]")
        ?.getBoundingClientRect();
      return r
        ? {
            left: Math.round(r.left),
            right: Math.round(r.right),
            top: Math.round(r.top),
            bottom: Math.round(r.bottom),
          }
        : null;
    })(),
    inner: { w: window.innerWidth, h: window.innerHeight },
  }));
}

// ---------------------------------------------------------------- scenarios

/**
 * The start screen: the plate over the composer offers the folder, the branch
 * and the worktree as a choice, with no count before a session; the card has
 * no row of chips, so the field starts at its top, the wand in its corner.
 */
async function startScreen(page) {
  await composer(page).waitFor();
  // The folder is available before the repository details arrive.
  await page.getByTestId("composer-branch-chip").waitFor({ timeout: 15000 });
  return page.evaluate(() => {
    const plate = document.querySelector("[data-testid=workspace-bar]");
    const card = document
      .querySelector(".composer-card")
      .getBoundingClientRect();
    const field = document
      .querySelector("textarea#composer")
      .getBoundingClientRect();
    const wand = document
      .querySelector("[data-testid=composer-enhance-btn]")
      .getBoundingClientRect();
    const pick = (id) => plate.querySelector(`[data-testid=${id}]`);
    return {
      pick: plate.classList.contains("workspace-bar--pick"),
      folder: pick("composer-workspace-chip")?.tagName,
      branch: pick("composer-branch-chip")?.tagName,
      worktree: !!pick("composer-worktree-checkbox"),
      count: !!pick("workspace-bar-edits"),
      chipRow: !!document.querySelector(".composer-context-row"),
      fieldAtTop: Math.abs(field.top - (card.top + 1)) <= 1,
      wandInCorner:
        wand.top >= field.top &&
        wand.top - field.top <= 14 &&
        Math.abs(card.right - 1 - 12 - wand.right) <= 1,
      // The folder's icon stands on the placeholder's left edge.
      folderOnPlaceholder: (() => {
        const icon = plate
          .querySelector(
            "[data-testid=composer-workspace-chip] .workspace-bar-icon",
          )
          .getBoundingClientRect();
        const cs = getComputedStyle(
          document.querySelector("textarea#composer"),
        );
        return (
          Math.abs(icon.left - (field.left + parseFloat(cs.paddingLeft))) <= 1
        );
      })(),
      // The middle of the field's first line is the middle of the wand.
      firstLineLevel: (() => {
        const cs = getComputedStyle(
          document.querySelector("textarea#composer"),
        );
        const lineMiddle =
          field.top + parseFloat(cs.paddingTop) + parseFloat(cs.lineHeight) / 2;
        return Math.abs(lineMiddle - (wand.top + wand.bottom) / 2) <= 1;
      })(),
    };
  });
}

async function scenarioViews() {
  const a = await openPage({ pickedFolder: workspace });
  await a.page.goto(`${RELAY}/`);
  const start = await startScreen(a.page);
  check(
    "on the start screen the plate offers the folder, the branch and the worktree, and no count",
    start.pick &&
      start.folder === "BUTTON" &&
      start.branch === "BUTTON" &&
      start.worktree &&
      !start.count,
    JSON.stringify(start),
  );
  check(
    "the card has no chip row: the field starts at its top, the wand in its corner, the first line level with it",
    !start.chipRow &&
      start.fieldAtTop &&
      start.wandInCorner &&
      start.firstLineLevel &&
      start.folderOnPlaceholder,
    JSON.stringify(start),
  );
  const sid = await writeReleaseNotes(a.page);
  check(
    "the turn runs through the relay's mount",
    a.mountRequests.some((r) => r.startsWith("POST /v1/responses")),
  );
  check(
    "the turn wrote its file on the node",
    fs.existsSync(path.join(workspace, "notes/release.md")),
  );

  // Wait for the workspace folder to take over from the fallback Files button.
  await a.page.locator("button[data-testid=workspace-bar-repo]").waitFor();
  const buttons = await viewButtons(a.page);
  check(
    "the header shows Terminal and Tasks without a duplicate Files button",
    JSON.stringify(buttons.map((b) => b.id)) ===
      JSON.stringify(["chat-views-terminal", "chat-views-tasks"]),
    JSON.stringify(buttons.map((b) => b.id)),
  );
  check(
    "on a desktop Terminal is an 18px icon and Tasks the dot, each alone and centred in a 36px square",
    buttons.every(
      (b) => b.text === "" && b.centred && Math.round(b.box.width) === 36,
    ) &&
      buttons[0].icon === 18 &&
      !buttons[0].dot &&
      buttons[1].dot,
    JSON.stringify(
      buttons.map((b) => [b.text, b.centred, b.icon, b.dot, b.box.width]),
    ),
  );
  check(
    "on a desktop the buttons sit in one row inside the header, beside the title",
    buttons.every(
      (b) => b.inHeader && b.besideTitle && Math.round(b.box.height) === 36,
    ) && new Set(buttons.map((b) => Math.round(b.box.top))).size === 1,
    JSON.stringify(buttons.map((b) => b.box)),
  );
  // Hovering a button shows its tooltip, inside the window. The tip fades in
  // over 140ms; a fixed pause read it mid-fade on a loaded machine, so the
  // check waits for the fade to end, pointing at the button again if the
  // header was drawn anew under the pointer meanwhile.
  await until(
    "the Terminal tooltip shown",
    async () => {
      await a.page.getByTestId("chat-views-terminal").hover();
      return a.page.evaluate(
        () =>
          getComputedStyle(
            document
              .querySelector("[data-testid=chat-views-terminal]")
              .parentElement.querySelector(".chat-view-tip"),
          ).opacity === "1",
      );
    },
    3000,
  ).catch(() => false);
  const tip = await a.page.evaluate(() => {
    const el = document
      .querySelector("[data-testid=chat-views-terminal]")
      .parentElement.querySelector(".chat-view-tip");
    const r = el.getBoundingClientRect();
    return {
      opacity: getComputedStyle(el).opacity,
      text: el.textContent,
      left: r.left,
      right: r.right,
      vw: window.innerWidth,
    };
  });
  check(
    "hovering a button shows its tooltip inside the window",
    tip.opacity === "1" &&
      tip.text === "Open the terminal" &&
      tip.left >= 0 &&
      tip.right <= tip.vw,
    JSON.stringify(tip),
  );
  await a.page.mouse.move(5, 400);
  await shoot(a.page, "views-toolbar-relay-dark-1280");

  // The plate over the composer: the repository, the branch, git's count.
  const bar = await plate(a.page);
  check(
    "the plate over the composer names the repository, the branch and git's count",
    !!bar &&
      bar.repo === "demo-workspace" &&
      bar.branch === "feat/release-notes" &&
      /^\+\d+−\d+$/.test(bar.edits || "") &&
      !bar.folderChip,
    JSON.stringify(bar),
  );
  check(
    "the plate is joined to the top of the composer card, edge to edge, its first word over the placeholder's",
    !!bar &&
      bar.joined &&
      bar.sameEdges &&
      bar.cardSquareTop &&
      bar.repoOnPlaceholder,
    JSON.stringify(bar),
  );
  check(
    "git's count sits at the right edge of the plate",
    !!bar && bar.countAtRight,
    JSON.stringify(bar),
  );
  check(
    "git's count ends on the line the improve-prompt wand under it ends on",
    !!bar && bar.countOverWand,
    JSON.stringify(bar),
  );
  check(
    "at rest the count is framed in a light border, with no ground and no outline",
    !!bar &&
      bar.rest.outline === "none" &&
      bar.rest.transparent &&
      !!bar.rest.border &&
      !/^rgba\(0, 0, 0, 0\)$/.test(bar.rest.border),
    JSON.stringify(bar?.rest),
  );
  await a.page.getByTestId("workspace-bar-edits").hover();
  await a.page.waitForTimeout(250);
  const hovered = await a.page.evaluate(() => {
    const cs = getComputedStyle(
      document.querySelector("[data-testid=workspace-bar-edits]"),
    );
    return {
      outline: cs.outlineStyle,
      background: cs.backgroundColor,
      border: cs.borderTopColor,
    };
  });
  check(
    "hovering the count brightens its frame and ground, no outline",
    hovered.outline === "none" &&
      !/^rgba\(0, 0, 0, 0\)$|^transparent$/.test(hovered.background) &&
      hovered.border !== bar?.rest.border,
    JSON.stringify(hovered),
  );
  await a.page.mouse.move(5, 400);

  // The repository and the branch on the plate; the Files icon and the Tasks
  // dot stand alone until there are counts, with no word to sit on.
  const offsets = await iconOffsets(a.page);
  check(
    "every icon beside a word sits on the middle of its lowercase letters, the plate's a pixel above it",
    offsets.length >= 2 && offsets.every(iconSitsRight),
    JSON.stringify(offsets),
  );

  // The tooltip of the context ring opens upward from inside the composer card,
  // and the card's blur makes it a layer of its own: the plate joined to its top
  // used to paint over the tip. The card comes over the plate while a tip is up,
  // which is what keeps it readable however far up it reaches - the tip is one
  // line now and usually stops inside the card. A tip takes no pointer, so it
  // takes one to be read.
  await a.page.locator(".composer-context-tip-host").first().hover();
  await a.page.waitForTimeout(250);
  const overPlate = await a.page.evaluate(() => {
    const tip = document.querySelector(".composer-context-tip");
    const card = document.querySelector(".composer-card");
    const plate = document.querySelector(".workspace-bar");
    tip.style.pointerEvents = "auto";
    const r = tip.getBoundingClientRect();
    const at = document.elementFromPoint(r.left + r.width / 2, r.top + 4);
    tip.style.pointerEvents = "";
    return {
      top: !!at && tip.contains(at),
      at: at ? String(at.className) : "",
      card: getComputedStyle(card).zIndex,
      plate: getComputedStyle(plate).zIndex,
    };
  });
  check(
    "the context ring's tooltip is read over the plate joined to the card",
    overPlate.top && Number(overPlate.card) > Number(overPlate.plate),
    JSON.stringify(overPlate),
  );
  await a.page.mouse.move(5, 400);

  // Edits: their one view is a window over the chat, opened by git's count.
  await a.page.getByTestId("workspace-bar-edits").click();
  const edits = a.page.getByTestId("edits-view");
  await edits.waitFor();
  await edits
    .getByTestId("dv-file-notes/release.md")
    .waitFor({ timeout: 15000 });
  check("the count opens the edits window, with the file the turn wrote", true);
  // The diff's tokens take the theme's colours: the notes' heading is drawn
  // in the title colour, not the text's.
  const diffTint = await until(
    "a coloured token in the diff",
    () =>
      edits.evaluate((el) => {
        const token = el.querySelector(".dv-code .hljs-section");
        if (!token) return null;
        return {
          token: getComputedStyle(token).color,
          text: getComputedStyle(token.closest(".dv-code")).color,
        };
      }),
    15000,
  ).catch(() => null);
  check(
    "a diff draws its tokens in the theme's colours",
    !!diffTint && diffTint.token !== diffTint.text,
    JSON.stringify(diffTint),
  );
  check(
    "no dock face for the edits, and no tab strip anywhere",
    (await a.page
      .locator('[data-testid=changes-panel], [role="tablist"], .dock-tabs')
      .count()) === 0,
  );
  check(
    "the address names the edits",
    (await a.page.evaluate(() => location.hash)) === `#/s/${sid}/changes`,
  );
  // Headed like the Files window: the tree switch and the title on the left,
  // the menu, the expand button and the close button on the right.
  const editsHead = await edits.evaluate((el) =>
    [...el.querySelectorAll(".files-header button[data-testid]")].map((b) =>
      b.getAttribute("data-testid"),
    ),
  );
  check(
    "the edits window is headed like the Files window",
    editsHead.join(",") ===
      "edits-toggle-tree,edits-more,edits-expand,edits-close",
    editsHead.join(","),
  );
  // The tree beside the diffs holds the changed files and nothing else.
  const listed = await edits.evaluate((el) => ({
    tree: [...el.querySelectorAll("[data-testid^=edits-tree-file-]")]
      .map((b) => b.dataset.testid.slice("edits-tree-file-".length))
      .sort(),
    diffs: [...el.querySelectorAll(".dv-file[data-testid^=dv-file-]")]
      .map((d) => d.dataset.testid.slice("dv-file-".length))
      .sort(),
  }));
  check(
    "a file's head has no status dot before its name",
    (await edits.locator(".dv-file-head .dv-file-badge").count()) === 0,
  );
  // The diffs keep the tree's distances: the first card starts where the
  // filter does, its head's line is level with the filter's bottom edge, and
  // the cards stand 10px from their column's sides, as the filter does.
  const editsRhythm = await edits.evaluate((el) => {
    const box = (sel) => el.querySelector(sel).getBoundingClientRect();
    const filter = box(".files-filter input");
    const side = box(".files-sidebar");
    const card = box(".dv-file");
    const head = box(".dv-file-head");
    const main = box(".dv-scroll");
    return {
      top: Math.round(card.top - filter.top),
      line: Math.round(head.bottom - filter.bottom),
      cardLeft: Math.round(card.left - main.left),
      cardRight: Math.round(main.right - card.right),
      filterLeft: Math.round(filter.left - side.left),
    };
  });
  check(
    "the diffs keep the tree's distances: the head as tall as the filter, 10px from the column's sides",
    editsRhythm.top === 0 &&
      editsRhythm.line === 0 &&
      editsRhythm.cardLeft === editsRhythm.filterLeft &&
      editsRhythm.cardRight >= editsRhythm.filterLeft,
    JSON.stringify(editsRhythm),
  );
  check(
    "the tree lists the changed files and only them",
    listed.tree.length > 0 && listed.tree.join(",") === listed.diffs.join(","),
    JSON.stringify(listed),
  );
  await edits.getByTestId("edits-tree-file-notes/release.md").click();
  check(
    "a file picked in the tree is marked in it",
    (await edits
      .getByTestId("edits-tree-file-notes/release.md")
      .getAttribute("aria-selected")) === "true",
  );
  await edits.getByTestId("edits-more").click();
  const editsMenu = await edits
    .locator("[role=menu] [data-testid]")
    .evaluateAll((items) => items.map((i) => i.getAttribute("data-testid")));
  check(
    "the menu holds side by side, collapse all and discard all",
    editsMenu.join(",") === "edits-split,edits-toggle-all,edits-discard-all",
    editsMenu.join(","),
  );
  await a.page.keyboard.press("Escape");
  check(
    "Escape puts the menu away first",
    (await edits.locator("[role=menu]").count()) === 0 &&
      (await edits.count()) === 1,
  );
  // The same frame as the Files window: as far from the top and the bottom of
  // the window as the documentation and the files are.
  editsFrame = await frameOf(a.page, "[data-testid=edits-view]");
  check(
    "the edits window keeps the 14px the other windows keep from the top and the bottom",
    Math.abs(editsFrame.top - 14) <= 1 &&
      Math.abs(editsFrame.vh - editsFrame.bottom - 14) <= 1,
    JSON.stringify(editsFrame),
  );
  await edits.getByTestId("edits-expand").click();
  const expanded = await frameOf(a.page, "[data-testid=edits-view]");
  check(
    "expanded, the edits window takes the whole width",
    Math.abs(expanded.left - 14) <= 1 &&
      Math.abs(expanded.vw - expanded.right - 14) <= 1,
    JSON.stringify(expanded),
  );
  await edits.getByTestId("edits-expand").click();
  await a.page.keyboard.press("Escape");
  await until("the edits put away", async () => (await edits.count()) === 0);
  check(
    "Escape puts the edits away and gives the address back to the chat",
    (await a.page.evaluate(() => location.hash)) === `#/s/${sid}`,
  );

  // Background tasks: in the dock, its own title, no tab strip.
  await a.page.getByTestId("chat-views-tasks").click();
  const tasks = a.page.getByTestId("bgtasks-panel");
  await tasks.waitFor();
  check(
    "Background tasks open in the dock with their title",
    /Background tasks/i.test(await tasks.locator(".sessions-head").innerText()),
  );
  check(
    "still no tab strip",
    (await a.page.locator('[role="tablist"], .dock-tabs').count()) === 0,
  );
  // The button of the view on show brightens - its text, border and ground -
  // and keeps off the accent, which says that work runs.
  const pressed = await pressedLook(a.page, "chat-views-tasks");
  check(
    "the pressed Tasks button is brighter, not in the accent",
    pressed.pressed === "true" &&
      pressed.color === pressed.text &&
      pressed.color !== pressed.accent &&
      pressed.border !== pressed.rest.border &&
      pressed.background !== pressed.rest.background,
    JSON.stringify(pressed),
  );
  await a.page.getByTestId("bgtasks-panel-close").click();
  await until("the tasks put away", async () => (await tasks.count()) === 0);

  // Files: a window over the chat.
  await a.page.getByTestId("workspace-bar-repo").click();
  const win = a.page.getByTestId("files-view");
  await win.waitFor();
  check(
    "Files open in a window over the chat, not in the dock",
    (await win.getAttribute("role")) === "dialog" &&
      (await a.page.getByTestId("bgtasks-panel").count()) === 0,
  );
  check(
    "the address names the window",
    (await a.page.evaluate(() => location.hash)) === `#/s/${sid}/files`,
  );
  const filter = win.getByRole("searchbox", { name: "Filter files" });
  check(
    "the filter has the focus",
    await filter.evaluate((el) => el === document.activeElement),
  );
  const tree = win.getByTestId("files-tree");
  await tree.getByText("README.md", { exact: true }).waitFor();
  const top = await tree
    .locator(":scope > ul > li > button .files-tree-name")
    .allInnerTexts();
  check(
    "the tree lists the top of the workspace, folders first",
    top.join(",").startsWith("art,assets,docs,media,notes,site,src") &&
      top.includes("README.md"),
    top.join(","),
  );
  check("hidden folders stay out of the tree", !top.includes(".hidden"));
  check(
    "an empty preview says where open files go",
    /Open files appear here/.test(
      await win.getByTestId("files-empty").innerText(),
    ),
  );
  const geo = await sideways(a.page);
  const railRight = await a.page.evaluate(() =>
    Math.round(
      document.querySelector(".rail-pill")?.getBoundingClientRect().right || 0,
    ),
  );
  check(
    "the window sits right of the rail and inside the viewport",
    geo.window &&
      geo.window.left > railRight &&
      geo.window.right <= geo.inner.w &&
      geo.window.bottom <= geo.inner.h,
    JSON.stringify({ ...geo, railRight }),
  );
  const filesFrame = await frameOf(a.page, "[data-testid=files-view]");
  check(
    "the edits window and the Files window stand in one frame",
    !!editsFrame &&
      ["top", "bottom", "left", "right"].every(
        (k) => Math.abs(filesFrame[k] - editsFrame[k]) <= 1,
      ),
    JSON.stringify({ files: filesFrame, edits: editsFrame }),
  );
  await shoot(a.page, "files-window-empty-relay-dark-1280");

  // The filter searches the whole workspace: a file three folders down.
  await filter.fill("clamp util");
  await filter.fill("util");
  const hit = tree.getByText("src/deep/nested/util.ts");
  await hit.waitFor({ timeout: 10000 });
  check("the filter finds a file in a folder nobody opened", true);
  await hit.click();
  await readPreview(win);
  await win.locator('[data-file-line="2"] code').waitFor();
  check(
    "the file opens in a tab with its lines",
    (await win.getByRole("tab", { selected: true }).innerText()).trim() ===
      "util.ts",
  );
  // A line's number and its text stand in one line box, in one monospaced
  // font, and no line is painted as the one asked for.
  const lineBoxes = await win.evaluate((el) =>
    [...el.querySelectorAll(".files-code > [data-file-line]")]
      .slice(0, 3)
      .map((row) => {
        const no = row.querySelector(".files-line-no");
        const code = row.querySelector("code");
        const a = getComputedStyle(no);
        const b = getComputedStyle(code);
        const r1 = no.getBoundingClientRect();
        const r2 = code.getBoundingClientRect();
        return {
          sameFont:
            a.fontFamily === b.fontFamily &&
            a.fontSize === b.fontSize &&
            a.lineHeight === b.lineHeight,
          mono: /monospace/.test(a.fontFamily),
          topDiff: Math.abs(r1.top - r2.top),
          heightDiff: Math.abs(r1.height - r2.height),
          painted: getComputedStyle(row).backgroundColor,
        };
      }),
  );
  check(
    "a line's number and its text share one monospaced font and one line box",
    lineBoxes.length === 3 &&
      lineBoxes.every(
        (l) => l.sameFont && l.mono && l.topDiff <= 0.5 && l.heightDiff <= 0.5,
      ),
    JSON.stringify(lineBoxes),
  );
  check(
    "no line of the file is painted as the one asked for",
    lineBoxes.every((l) =>
      /^rgba\(0, 0, 0, 0\)$|^transparent$/.test(l.painted),
    ),
    JSON.stringify(lineBoxes.map((l) => l.painted)),
  );
  const fileView = await win.evaluate((el) => ({
    head: el.querySelectorAll(".files-file-head").length,
    buttons: el.querySelectorAll("[data-testid=files-file] button").length,
    size: /\bbytes\b/.test(
      el.querySelector("[data-testid=files-file]")?.textContent || "",
    ),
    time: el.querySelectorAll("[data-testid=files-file] time").length,
  }));
  check(
    "the read-only file has no empty header, buttons, size or time",
    fileView.head === 0 &&
      fileView.buttons === 0 &&
      !fileView.size &&
      fileView.time === 0,
    JSON.stringify(fileView),
  );
  await filter.press("Escape");
  check(
    "Escape in the filter clears it and keeps the window",
    (await filter.inputValue()) === "" && (await win.count()) === 1,
  );

  // README: Markdown is its source, line by line, nothing rendered or loaded.
  await tree.getByText("README.md", { exact: true }).click();
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "# Demo workspace" })
    .waitFor();
  const markdown = await win.evaluate((el) => ({
    heading: el.querySelectorAll(".files-file-body h1").length,
    images: el.querySelectorAll(".files-file-body img").length,
  }));
  check(
    "Markdown opens as its source: no heading drawn, no picture loaded",
    markdown.heading === 0 && markdown.images === 0,
    JSON.stringify(markdown),
  );
  const tabs = await win.getByRole("tab").allInnerTexts();
  check(
    "two files are open side by side in tabs",
    JSON.stringify(tabs.map((t) => t.trim())) ===
      JSON.stringify(["util.ts", "README.md"]),
    JSON.stringify(tabs),
  );
  // The tabs stand as far under the head as the filter, and the marked row of
  // the tree is as wide as the filter over it.
  const rhythm = await win.evaluate((el) => {
    const box = (sel) => el.querySelector(sel).getBoundingClientRect();
    const head = box(".files-header");
    const filter = box(".files-filter input");
    const tab = box(".files-tab");
    const bar = box(".files-tabs-bar");
    const row = box(".files-tree-row.is-active");
    return {
      filterGap: Math.round(filter.top - head.bottom),
      tabGap: Math.round(tab.top - head.bottom),
      tabLine: Math.round(bar.bottom - filter.bottom),
      rowLeft: Math.round(row.left - filter.left),
      rowRight: Math.round(row.right - filter.right),
    };
  });
  check(
    "the tabs start as far under the head as the filter, and the marked row is as wide as the filter",
    Math.abs(rhythm.filterGap - rhythm.tabGap) <= 1 &&
      rhythm.tabLine === 0 &&
      Math.abs(rhythm.rowLeft) <= 1 &&
      Math.abs(rhythm.rowRight) <= 1,
    JSON.stringify(rhythm),
  );
  await shoot(a.page, "files-window-markdown-relay-dark-1280");

  // A picture comes as authenticated bytes through the relay.
  await tree.getByText("assets", { exact: true }).click();
  await tree.getByText("logo.png", { exact: true }).click();
  const imgWidth = await until(
    "the picture",
    () =>
      win.evaluate((el) => {
        const img = el.querySelector(".files-file-body img");
        return img && img.complete && img.naturalWidth > 0
          ? img.naturalWidth
          : 0;
      }),
    15000,
  ).catch(() => 0);
  check(
    "a picture of the workspace loads through the relay",
    imgWidth === 32,
    String(imgWidth),
  );

  // A sound plays from its signed address, through the relay, with no header.
  await tree.getByText("media", { exact: true }).click();
  await tree.getByText("tone.wav", { exact: true }).click();
  const audio = win.locator("audio");
  await audio.waitFor();
  const src = await audio.getAttribute("src");
  check(
    "the audio address goes through the relay's mount and carries a capability",
    !!src && src.startsWith(MOUNT) && src.includes("access_token="),
    (src || "").slice(0, 120),
  );
  const duration = await until(
    "the audio metadata",
    () =>
      audio.evaluate((el) =>
        el.readyState >= 1 && el.duration > 0 ? el.duration : 0,
      ),
    15000,
  ).catch(() => 0);
  check(
    "the audio plays from its address alone through the relay",
    Math.abs(duration - 0.5) < 0.05,
    String(duration),
  );
  // Coming back to the page checks the file; unchanged, the sound keeps its address.
  await a.page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await a.page.waitForTimeout(600);
  check(
    "coming back to the page leaves a playing sound alone",
    (await audio.getAttribute("src")) === src,
  );
  const bare = await fetch(src, { headers: { Range: "bytes=0-3" } });
  check(
    "the signed address answers without any header",
    bare.status === 206 && (await bare.text()) === "RIFF",
    String(bare.status),
  );
  const forged = await fetch(
    src.replace(/access_token=[^&]+/, "access_token=eyJ2IjoxfQ.Zm9yZ2Vk"),
  );
  check(
    "a forged address is refused by the node through the relay",
    forged.status === 401,
    String(forged.status),
  );

  // Download from the window's menu, through the same kind of address.
  await win.getByTestId("files-more").click();
  const [download] = await Promise.all([
    a.page.waitForEvent("download", { timeout: 15000 }),
    win.getByTestId("files-download").click(),
  ]);
  check(
    "Download saves the file under its name",
    download.suggestedFilename() === "tone.wav",
    download.suggestedFilename(),
  );

  // Expanded, the window takes the whole viewport, the rail included.
  await win.getByTestId("files-expand").click();
  const big = await sideways(a.page);
  check(
    "expanded, the window covers the rail",
    big.window && big.window.left <= 16 && big.window.right >= big.inner.w - 16,
    JSON.stringify(big.window),
  );
  await win.getByTestId("files-expand").click();

  // Escape puts the window away and the address goes back to the chat.
  await a.page.keyboard.press("Escape");
  await until("the window put away", async () => (await win.count()) === 0);
  check(
    "Escape closes the window, and the address is the chat's again",
    (await a.page.evaluate(() => location.hash)) === `#/s/${sid}`,
  );

  // The key opens and closes it, and the window comes back with its tabs.
  await composer(a.page).click();
  await a.page.keyboard.press("Control+Shift+F");
  await win.waitFor();
  const kept = await win.getByRole("tab").allInnerTexts();
  check(
    "Ctrl+Shift+F opens the window with the files it had open",
    JSON.stringify(kept.map((t) => t.trim())) ===
      JSON.stringify(["util.ts", "README.md", "logo.png", "tone.wav"]),
    JSON.stringify(kept),
  );
  await a.page.keyboard.press("Control+Shift+F");
  await until(
    "the window put away by the key",
    async () => (await win.count()) === 0,
  );
  check("Ctrl+Shift+F closes it again", true);

  // A mention in the conversation opens its file at its line.
  await a.page
    .locator(".msg-user-body")
    .getByText("@notes/plan.md:3")
    .first()
    .click();
  await win.waitFor();
  await readPreview(win);
  await until("the mentioned file at its line", () =>
    win.evaluate((el) => el.querySelector('[data-file-line="3"]') !== null),
  );
  check(
    "a mention opens its file in the window",
    (await win.getByRole("tab", { selected: true }).innerText()).trim() ===
      "plan.md",
  );
  check(
    "the address keeps the file and the line",
    /files\?path=notes%2Fplan\.md&line=3$/.test(
      await a.page.evaluate(() => location.hash),
    ),
    await a.page.evaluate(() => location.hash),
  );
  check(
    "no page errors on the way",
    a.errors.length === 0,
    a.errors.join(" | "),
  );
  await a.context.close();
  return sid;
}

/**
 * Discarding through the relay: the count on the plate opens the edits, a file
 * is put back after a question, and with nothing left the count goes.
 */
async function scenarioDiscard(sid) {
  const d = await openPage();
  await d.page.goto(`${RELAY}/#/s/${sid}`);
  await d.page.getByTestId("workspace-bar-edits").click();
  const edits = d.page.getByTestId("edits-view");
  await edits
    .getByTestId("dv-file-notes/release.md")
    .waitFor({ timeout: 15000 });
  check(
    "the count on the plate opens the edits",
    (await d.page.evaluate(() => location.hash)) === `#/s/${sid}/changes`,
  );
  await edits.getByTestId("dv-file-notes/release.md").hover();
  await edits.getByTestId("dv-file-actions-notes/release.md").click();
  await d.page.getByTestId("dv-discard-notes/release.md").click();
  const dialog = d.page.locator(".confirm-dialog");
  await dialog.waitFor();
  check("discarding asks first", /release\.md/.test(await dialog.innerText()));
  await dialog.getByRole("button", { name: "Discard" }).click();
  await until(
    "the file is gone on the node",
    async () => !fs.existsSync(path.join(workspace, "notes/release.md")),
  );
  check(
    "the discard went through the relay's mount",
    d.mountRequests.some((r) =>
      r.startsWith(`POST /coddy/sessions/${sid}/changes/revert`),
    ),
  );
  await edits.getByTestId("dv-empty").waitFor({ timeout: 15000 });
  check("the window says the working copy is clean", true);
  await d.page.keyboard.press("Escape");
  await until("the edits put away", async () => (await edits.count()) === 0);
  await until(
    "the count goes",
    async () => (await d.page.getByTestId("workspace-bar-edits").count()) === 0,
  );
  check(
    "with nothing left the count leaves the plate, which stays",
    (await d.page.getByTestId("workspace-bar").count()) === 1,
  );
  check(
    "no page errors on the way",
    d.errors.length === 0,
    d.errors.join(" | "),
  );
  await d.context.close();
}

/** A chat in a clean working copy: the plate without a count, Terminal and Tasks in the header. */
async function scenarioNoEdits() {
  const c = await openPage({ pickedFolder: workspace });
  await c.page.goto(`${RELAY}/`);
  await composer(c.page).waitFor();
  await composer(c.page).fill("Say hello");
  await composer(c.page).press("Enter");
  await c.page
    .getByText("Done: the notes are in")
    .first()
    .waitFor({ timeout: 30000 });
  await c.page.waitForTimeout(800);
  const row = await viewButtons(c.page);
  check(
    "a chat without edits keeps Files on the plate and Terminal and Tasks in the header",
    JSON.stringify(row.map((b) => b.id)) ===
      JSON.stringify(["chat-views-terminal", "chat-views-tasks"]),
    JSON.stringify(row.map((b) => b.id)),
  );
  await c.page.getByTestId("workspace-bar").waitFor();
  check(
    "and the plate over the composer has no count",
    (await c.page.getByTestId("workspace-bar-edits").count()) === 0,
  );
  await checkPromptRail(c.page);
  await c.context.close();
}

async function checkPromptRail(page) {
  for (let count = 1; count <= 6; count++) {
    if (count > 1) {
      await composer(page).fill(`Follow-up ${count}`);
      await page.locator("#btn-send.composer-send-play").click();
      await page
        .getByText("Done: the notes are in")
        .nth(count - 1)
        .waitFor();
    }
    const marks = await page
      .locator(".prompt-rail-button")
      .evaluate((button) => {
        const bottom = document
          .querySelector(".chat-header")
          .getBoundingClientRect().bottom;
        return [...button.querySelectorAll("[data-prompt-turn]")].map(
          (mark) => {
            const r = mark.getBoundingClientRect();
            return (r.top + r.bottom) / 2 - bottom;
          },
        );
      });
    check(
      `desktop prompt history grows down from the first mark (${count} prompts)`,
      marks.length === Math.min(count, 5) &&
        marks.every((y, i) => Math.abs(y - (18 + i * 6)) <= 0.5),
      JSON.stringify(marks),
    );
  }
}

/**
 * Real touches: :hover stays where a touch landed, and on a phone the close
 * control of the Tasks panel lies right over the Tasks button of the header. A
 * tooltip opened by :hover used to stay up after the tap and come back once the
 * panel had gone.
 */
async function scenarioTouch(sid) {
  const t = await openPage({ width: 390, height: 844, touch: true });
  const { page, context } = t;
  await page.goto(`${RELAY}/#/s/${sid}`);
  await page.getByTestId("phone-chat-tools-toggle").waitFor({ timeout: 15000 });
  await page.getByTestId("nav-more").tap();
  await page.getByTestId("nav-chat-tasks").tap();
  await page.getByTestId("bgtasks-list-empty").waitFor();
  const taskPanel = await frameOf(page, ".bgtasks-panel");
  const pill = await frameOf(page, ".rail-pill");
  check(
    "on a phone Tasks clears the navigation bar and screen edges by 8px",
    [
      taskPanel.top - pill.bottom,
      taskPanel.left,
      taskPanel.vw - taskPanel.right,
      taskPanel.vh - taskPanel.bottom,
    ].every((gap) => Math.abs(gap - 8) <= 0.5),
    JSON.stringify({ taskPanel, pill }),
  );
  await page.getByTestId("bgtasks-panel-close").tap();
  await page.getByTestId("bgtasks-panel").waitFor({ state: "detached" });
  check(
    "the phone opens empty Tasks from More and closes them with one tap",
    !(await page.getByTestId("nav-chat-tasks").isVisible()),
  );
  const fileSelector = '[data-testid="files-view"]';
  const phoneHeader = await frameOf(page, ".chat-header");
  const nav = await frameOf(page, ".rail-pill");
  await page.getByTestId("workspace-bar-repo").tap();
  const files = page.getByTestId("files-view");
  await files.waitFor();
  const normal = await frameOf(page, fileSelector);
  check(
    "on a phone Files aligns with the top and sides of the chat header",
    ["top", "left", "right"].every(
      (edge) => Math.abs(normal[edge] - phoneHeader[edge]) <= 1,
    ),
    JSON.stringify({ normal, phoneHeader }),
  );
  const expand = files.getByTestId("files-expand");
  await expand.tap();
  const expanded = await frameOf(page, fileSelector);
  const coversNav = await files.evaluate(
    (el, { left, right, top, bottom }) =>
      el.contains(
        document.elementFromPoint((left + right) / 2, (top + bottom) / 2),
      ),
    nav,
  );
  // The emulated viewport has no safe-area inset.
  check(
    "expanded phone Files reaches 8px from the top and covers the navigation bar",
    Math.abs(expanded.top - 8) <= 1 && coversNav,
    JSON.stringify({ expanded, nav, coversNav }),
  );
  await expand.tap();
  const restored = await frameOf(page, fileSelector);
  check(
    "restoring phone Files returns it to its original inset",
    ["top", "bottom", "left", "right"].every(
      (edge) => Math.abs(restored[edge] - normal[edge]) <= 1,
    ),
    JSON.stringify({ restored, normal }),
  );
  await files.getByTestId("files-close").tap();
  await files.waitFor({ state: "detached" });
  // The desktop keeps the empty Tasks button and its tooltip in the header.
  await page.setViewportSize({ width: 1200, height: 844 });
  const tasks = page.getByTestId("chat-views-tasks");
  await tasks.waitFor({ timeout: 15000 });
  const tip = () =>
    tasks.evaluate(
      (b) =>
        getComputedStyle(b.parentElement.querySelector(".chat-view-tip"))
          .opacity,
    );
  await tasks.tap();
  await page.getByTestId("bgtasks-panel").waitFor();
  await page.waitForTimeout(300);
  check("a tap on a view button leaves no tooltip up", (await tip()) === "0");
  await page.getByTestId("bgtasks-panel-close").tap();
  await until(
    "the Tasks panel gone",
    async () => (await page.getByTestId("bgtasks-panel").count()) === 0,
    3000,
  );
  check("the first tap on the panel's close control closes it", true);
  await page.waitForTimeout(300);
  check(
    "no tooltip comes back when the panel has gone from over the button",
    (await tip()) === "0",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  // On the compact phone, drawers leave 8px below the nav pill and at the
  // sides and foot. History used to stop well above the foot, unlike the
  // Scheduler's dock. A folder's whole row folds it up to the folder actions,
  // and its head's close control is the way back.
  await page.getByTestId("nav-history").tap();
  const navBox = await page.locator(".rail-pill").boundingBox();
  const drawer = page.locator(".sessions.drawer");
  await drawer.waitFor();
  await page.waitForTimeout(300);
  const box = await drawer.boundingBox();
  check(
    "on a phone History leaves an 8px gap below the nav and at the viewport edges",
    !!navBox &&
      !!box &&
      Math.abs(box.y - (navBox.y + navBox.height) - 8) <= 1 &&
      Math.abs(844 - (box.y + box.height) - 8) <= 1 &&
      Math.abs(box.x - 8) <= 1 &&
      Math.abs(390 - (box.x + box.width) - 8) <= 1,
    JSON.stringify({ box, navBox }),
  );
  const folderMenuId = /^session-group-menu-cwd:/;
  const bar = drawer
    .locator(".session-group-bar")
    .filter({ has: page.getByTestId(folderMenuId) })
    .first();
  const toggle = bar.locator(".session-group-head");
  const menu = bar.getByTestId(folderMenuId);
  const plus = bar.getByTestId(/^session-group-new-cwd:/);
  const row = await bar.boundingBox();
  const head = await toggle.boundingBox();
  const menuBox = await menu.boundingBox();
  const plusBox = await plus.boundingBox();
  const geometry = JSON.stringify({ row, head, menuBox, plusBox });
  check(
    "the folder heading is a fold target across the space left by both actions",
    head.width >= row.width - menuBox.width - plusBox.width - 8,
    geometry,
  );
  check(
    "the folder menu sits between the heading and plus without overlap",
    head.x + head.width < menuBox.x &&
      menuBox.x + menuBox.width < plusBox.x &&
      plusBox.x + plusBox.width <= row.x + row.width,
    geometry,
  );
  const sessionMenu = bar
    .locator("..")
    .getByTestId(/^session-menu-/)
    .first();
  const sessionMenuBox = await sessionMenu.boundingBox();
  const menuStyle = (trigger) =>
    trigger.evaluate((el) => {
      const { opacity, color } = getComputedStyle(el);
      return { opacity, color };
    });
  const folderStyle = await menuStyle(menu);
  const sessionStyle = await menuStyle(sessionMenu);
  check(
    "the folder and session menu triggers share their default size and appearance",
    menuBox.width === sessionMenuBox.width &&
      menuBox.height === sessionMenuBox.height &&
      folderStyle.opacity === sessionStyle.opacity &&
      folderStyle.color === sessionStyle.color,
    JSON.stringify({ menuBox, sessionMenuBox, folderStyle, sessionStyle }),
  );
  check(
    "the plus of a group is a box a finger can hit",
    plusBox.width >= 34 && plusBox.height >= 32,
    JSON.stringify(plusBox),
  );
  const before = await toggle.getAttribute("aria-expanded");
  await page.touchscreen.tap(head.x + head.width - 6, head.y + head.height / 2);
  await page.waitForTimeout(200);
  check(
    "a tap at the far end of the heading folds the group",
    (await toggle.getAttribute("aria-expanded")) !== before,
  );
  await page.touchscreen.tap(head.x + head.width - 6, head.y + head.height / 2);
  await page.getByTestId("sessions-close").tap();
  await until(
    "History put away by the close control in its head",
    async () => (await drawer.count()) === 0,
    3000,
  );
  check("the close control in the head goes back to the conversation", true);
  const header = await page.locator(".chat-header").boundingBox();
  await page.getByRole("button", { name: "Prompt history", exact: true }).tap();
  const prompts = page.locator(".prompt-history[open]");
  await prompts.waitFor();
  const promptsBox = await prompts.boundingBox();
  check(
    "on a phone Prompt history covers the chat header without leaving a stripe",
    !!header &&
      !!promptsBox &&
      Math.abs(promptsBox.y - header.y) <= 1 &&
      Math.abs(promptsBox.x - header.x) <= 1 &&
      Math.abs(promptsBox.x + promptsBox.width - (header.x + header.width)) <=
        1,
    JSON.stringify({ header, promptsBox }),
  );
  await context.close();
}

async function scenarioMobile(sid, width) {
  const p = await openPage({ width, height: 844 });
  await p.page.goto(`${RELAY}/#/s/${sid}/files?path=src%2Fmain.go&line=7`);
  const win = p.page.getByTestId("files-view");
  await win.waitFor();
  await readPreview(win);
  await win.locator('[data-file-line="7"]').waitFor({ timeout: 15000 });
  const geo = await sideways(p.page);
  check(
    `${width}px: the window fits the screen and nothing scrolls sideways`,
    geo.pageScroll <= 0 &&
      geo.window &&
      geo.window.left >= 0 &&
      geo.window.right <= geo.inner.w,
    JSON.stringify(geo),
  );
  check(
    `${width}px: a file opened by its address shows without the tree`,
    (await win.getByTestId("files-tree").count()) === 0 ||
      !(await win.getByTestId("files-tree").isVisible()),
  );
  await win.getByTestId("files-toggle-tree").click();
  await win
    .getByTestId("files-tree")
    .getByText("README.md", { exact: true })
    .waitFor();
  check(
    "the tree switch brings the tree back over the file",
    await win.getByTestId("files-tree").isVisible(),
  );
  await win
    .getByTestId("files-tree")
    .getByText("README.md", { exact: true })
    .click();
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "# Demo workspace" })
    .waitFor();
  check(
    "picking a file puts the tree away again",
    !(await win
      .getByTestId("files-tree")
      .isVisible()
      .catch(() => false)),
  );
  await p.page.keyboard.press("Escape");
  await until("the window put away", async () => (await win.count()) === 0);
  const toggle = p.page.getByTestId("phone-chat-tools-toggle");
  const folder = p.page.getByTestId("workspace-bar-repo");
  const box = await toggle.boundingBox();
  check(
    `${width}px: keeps the title toggle but no empty view buttons`,
    (await viewButtons(p.page)).length === 0 &&
      box?.width >= 40 &&
      box.height >= 40 &&
      box.x + box.width <= width,
  );
  async function openMore(gap) {
    await p.page.getByTestId("nav-more").click();
    const pill = await frameOf(p.page, ".rail-pill");
    const more = await frameOf(p.page, ".rail-more-menu");
    check(
      `More sits ${gap}px below the bar and shares its right edge`,
      Math.abs(more.top - pill.bottom - gap) <= 0.5 &&
        Math.abs(more.right - pill.right) <= 0.5,
      JSON.stringify({ pill, more }),
    );
  }
  async function checkShortMenu(gap) {
    const size = p.page.viewportSize();
    await p.page.setViewportSize({ ...size, height: 220 });
    const menu = p.page.locator(".rail-more-menu");
    const last = menu.getByRole("menuitem").last();
    await last.scrollIntoViewIfNeeded();
    const visible = await last.evaluate((item) => {
      const list = item.closest('[role="menu"]');
      const bounds = list.getBoundingClientRect();
      const row = item.getBoundingClientRect();
      return {
        bottom: window.innerHeight - bounds.bottom,
        scrolled: list.scrollTop > 0,
        fits: row.top >= bounds.top && row.bottom <= bounds.bottom,
      };
    });
    check(
      `More scrolls to the last item and leaves ${gap}px below it at ${size.width}px`,
      visible.scrolled && visible.fits && Math.abs(visible.bottom - gap) <= 0.5,
      JSON.stringify(visible),
    );
    await last.click({ trial: true });
    await p.page.setViewportSize(size);
  }
  await openMore(8);
  const tasks = p.page.getByTestId("nav-chat-tasks");
  check(
    "More offers empty Tasks without a chat canvas shortcut",
    (await tasks.isVisible()) &&
      (await p.page.getByTestId("nav-chat-canvas").count()) === 0,
  );
  const columns = (item) =>
    item.evaluate((row) => {
      const icon = row
        .querySelector(".bgtask-dot, svg")
        .getBoundingClientRect();
      const label = document.createRange();
      label.selectNodeContents(row.lastChild);
      return {
        icon: icon.left + icon.width / 2,
        width: icon.width,
        height: icon.height,
        text: label.getBoundingClientRect().left,
      };
    });
  const taskRow = await columns(tasks);
  const settingsRow = await columns(p.page.getByTestId("nav-more-settings"));
  check(
    "the 9px Tasks dot and label align with the other More items",
    taskRow.width === 9 &&
      taskRow.height === 9 &&
      Math.abs(taskRow.icon - settingsRow.icon) <= 0.5 &&
      Math.abs(taskRow.text - settingsRow.text) <= 0.5,
    JSON.stringify({ taskRow, settingsRow }),
  );
  await checkShortMenu(8);
  await p.page.getByTestId("nav-chat-terminal").click();
  const terminal = p.page.getByTestId("terminal-panel");
  await terminal.waitFor();
  check("More closes when Terminal opens", !(await tasks.count()));
  await terminal.locator(".terminal-close").click();
  await folder.click();
  await win.getByTestId("files-tree").waitFor();
  check(`${width}px: folder opens the tree even with a remembered file`, true);
  await p.page.keyboard.press("Escape");
  await until("the window put away", async () => (await win.count()) === 0);
  // The Files window opens over Tasks and leaves it there.
  await openMore(8);
  await tasks.click();
  await p.page.getByTestId("bgtasks-list-empty").waitFor();
  await p.page.keyboard.press("Control+Shift+F");
  await win.waitFor();
  const onTop = await p.page.evaluate(() => {
    const r = document
      .querySelector("[data-testid=files-view]")
      .getBoundingClientRect();
    const hit = document.elementFromPoint(
      r.left + r.width / 2,
      r.top + r.height / 2,
    );
    return !!hit?.closest("[data-testid=files-view]");
  });
  check(
    `${width}px: the files window is drawn over the background tasks`,
    onTop,
  );
  await p.page.keyboard.press("Escape");
  await until("the window put away", async () => (await win.count()) === 0);
  check(
    `${width}px: Escape takes the window and leaves the tasks open`,
    await p.page.getByTestId("bgtasks-panel").isVisible(),
  );
  check(
    "and the address is the tasks' again",
    (await p.page.evaluate(() => location.hash)).endsWith("/tasks"),
  );
  await p.page.keyboard.press("Escape");
  await until(
    "the tasks put away",
    async () => (await p.page.getByTestId("bgtasks-panel").count()) === 0,
  );
  // The mobile plate keeps its shape, and Edits fits the screen.
  const mobilePlate = await plate(p.page);
  check(
    `${width}px: the plate is joined to the composer card, git's count at its right edge, nothing sideways`,
    !!mobilePlate &&
      mobilePlate.joined &&
      mobilePlate.sameEdges &&
      mobilePlate.countAtRight &&
      mobilePlate.box.left >= 0 &&
      mobilePlate.box.right <= width &&
      (await p.page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      )) <= 0,
    JSON.stringify(mobilePlate),
  );
  check(
    `${width}px: git's count keeps its slim look and a finger above it still lands on it`,
    !!mobilePlate && mobilePlate.countHeight <= 22 && mobilePlate.hitAbove,
    JSON.stringify({
      height: mobilePlate?.countHeight,
      hitAbove: mobilePlate?.hitAbove,
    }),
  );
  await p.page.getByTestId("workspace-bar-edits").click();
  const edits = p.page.getByTestId("edits-view");
  await edits
    .getByTestId("dv-file-notes/release.md")
    .waitFor({ timeout: 15000 });
  check(
    `${width}px: the edits window opens on the diffs, the tree put away`,
    (await edits.getByTestId("edits-tree").count()) === 0,
  );
  const totals = await edits.evaluate((el) => {
    const count = el
      .querySelector("[data-testid=edits-totals]")
      .getBoundingClientRect();
    const line = el.querySelector(".files-subtitle").getBoundingClientRect();
    return {
      width: Math.round(count.width),
      countRight: Math.round(count.right),
      lineRight: Math.round(line.right),
    };
  });
  check(
    `${width}px: git's count under the title stays whole`,
    totals.width > 0 && totals.countRight <= totals.lineRight,
    JSON.stringify(totals),
  );
  await edits.getByTestId("edits-toggle-tree").click();
  await edits.getByTestId("edits-tree-file-notes/release.md").click();
  check(
    `${width}px: a file picked in the tree gives the screen back to the diffs`,
    (await edits.getByTestId("edits-tree").count()) === 0 &&
      (await edits.getByTestId("dv-file-notes/release.md").isVisible()),
  );
  const fits = await p.page.evaluate(() => {
    const r = document
      .querySelector("[data-testid=edits-view]")
      .getBoundingClientRect();
    return {
      scroll: document.documentElement.scrollWidth - window.innerWidth,
      left: r.left,
      right: r.right,
      vw: window.innerWidth,
    };
  });
  check(
    `${width}px: the edits window fits the screen`,
    fits.scroll <= 0 && fits.left >= 0 && fits.right <= fits.vw,
    JSON.stringify(fits),
  );
  await p.page.keyboard.press("Escape");
  await until("the edits put away", async () => (await edits.count()) === 0);
  await p.context.close();
}

/**
 * The node's own web UI reading through the relay: every request crosses
 * origins, so the relay's CORS answer has to allow what the Files window sends
 * (Range, If-None-Match on a HEAD) and expose what it reads back (the ETag).
 */
async function scenarioCrossOrigin(sid) {
  const x = await openPage({ from: NODE });
  const etags = [];
  // Counted as each answer arrives (no await in the listener, or an answer
  // lands in the count after the moment it is read); the script's own probe
  // with a stale ETag is not the window's.
  const textReads = [];
  // Reads of the text still on their way: the window shows the file before
  // the last of them lands, and one landing after the count below starts
  // would read as a read the focus caused.
  let textInFlight = 0;
  const textSettled = (r) => {
    if (r.url().includes("/workspace/text")) textInFlight--;
  };
  x.page.on("request", (r) => {
    if (r.url().includes("/workspace/text")) textInFlight++;
  });
  x.page.on("requestfinished", textSettled);
  x.page.on("requestfailed", textSettled);
  x.page.on("response", (r) => {
    if (r.url().includes("/workspace/text")) textReads.push(r.status());
    if (r.request().method() !== "HEAD" || !r.url().includes("/workspace/raw"))
      return;
    const inm = r.request().headers()["if-none-match"];
    if (inm === '"stale"') return;
    etags.push({ status: r.status(), conditional: !!inm });
  });
  await x.page.goto(`${NODE}/#/s/${sid}/files?path=notes%2Fplan.md&line=2`);
  const win = x.page.getByTestId("files-view");
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "# Plan" })
    .waitFor({ timeout: 20000 });
  check("from another origin the Files window reads through the relay", true);
  const exposed = await x.page.evaluate(
    async ({ mount, token, sid }) => {
      const res = await fetch(
        `${mount}/coddy/sessions/${sid}/workspace/raw?path_rel=notes%2Fplan.md`,
        {
          method: "HEAD",
          headers: {
            Authorization: `Bearer ${token}`,
            "If-None-Match": '"stale"',
          },
        },
      );
      return { status: res.status, etag: res.headers.get("ETag") };
    },
    { mount: MOUNT, token: RELAY_TOKEN, sid },
  );
  check(
    "a cross-origin HEAD with If-None-Match passes the relay's preflight and reads the ETag",
    exposed.status === 200 && !!exposed.etag,
    JSON.stringify(exposed),
  );
  // Coming back to the page revalidates the open file with its ETag: a new,
  // conditional HEAD, counted from the focus on, and the text not read again.
  // Chromium hands the page the node's 304; WebKit answers the same request
  // from its own cache with a 200 and the same ETag, which the window takes
  // for "unchanged" just as well.
  await until(
    "the window's reads of the text have landed",
    async () => textInFlight === 0,
    10000,
  );
  const beforeFocus = etags.length;
  const textBefore = textReads.length;
  await x.page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await until(
    "a revalidation",
    async () => etags.slice(beforeFocus).some((e) => e.conditional),
    10000,
  ).catch(() => false);
  await x.page.waitForTimeout(500);
  const after = etags.slice(beforeFocus);
  check(
    "the open file is revalidated across origins and not read again",
    after.some(
      (e) => e.conditional && (e.status === 304 || e.status === 200),
    ) && textReads.length === textBefore,
    JSON.stringify({ after, textReads: textReads.slice(textBefore) }),
  );
  check(
    "no page errors from another origin",
    x.errors.length === 0,
    x.errors.join(" | "),
  );
  await x.context.close();
}

/**
 * The window at every tier of the layout grid, in English and in Russian (its
 * words are longer): inside the viewport, nothing sideways, the tree beside the
 * file wherever both fit, the head's controls inside the window, and the view
 * buttons beside the chat's title.
 */
async function scenarioWidths(sid) {
  for (const lang of ["en", "ru"]) {
    for (const width of [390, 600, 768, 1024, 1199, 1200, 1440, 1920]) {
      const w = await openPage({ width, height: 900 });
      await w.context.addCookies([
        { name: "coddy_ui_lang", value: lang, url: RELAY },
      ]);
      await w.page.goto(`${RELAY}/#/s/${sid}/files?path=src%2Fmain.go&line=7`);
      const win = w.page.getByTestId("files-view");
      await readPreview(win);
      await win.locator('[data-file-line="7"]').waitFor({ timeout: 15000 });
      const mobile = width < 1200;
      if (mobile) {
        check(
          `${lang} ${width}px: a direct file opens without the tree`,
          !(await win.getByTestId("files-tree").isVisible()),
        );
        await win.getByTestId("files-toggle-tree").click();
        await win.getByTestId("files-tree").waitFor();
      }
      const geo = await w.page.evaluate(() => {
        const box = (sel) => {
          const r = document.querySelector(sel)?.getBoundingClientRect();
          return r
            ? {
                left: r.left,
                right: r.right,
                top: r.top,
                bottom: r.bottom,
                width: r.width,
              }
            : null;
        };
        return {
          scroll: document.documentElement.scrollWidth - window.innerWidth,
          vw: window.innerWidth,
          vh: window.innerHeight,
          win: box("[data-testid=files-view]"),
          sidebar: box(".files-sidebar"),
          main: box(".files-main"),
          filter: box(".files-filter input"),
          close: box("[data-testid=files-close]"),
        };
      });
      const inside =
        geo.win &&
        geo.win.left >= 0 &&
        geo.win.right <= geo.vw &&
        geo.win.bottom <= geo.vh;
      const treeLayout = mobile
        ? geo.main?.width === 0
        : geo.sidebar &&
          geo.main &&
          geo.sidebar.right <= geo.main.left + 1 &&
          geo.main.width >= 320;
      const filterFits =
        geo.filter && geo.sidebar && geo.filter.right <= geo.sidebar.right;
      const closeInside =
        geo.close &&
        geo.win &&
        geo.close.right <= geo.win.right &&
        geo.close.left >= geo.win.left;
      check(
        `${lang} ${width}px: the window fits, the tree uses its expected column, the head's controls are inside`,
        geo.scroll <= 0 && inside && treeLayout && filterFits && closeInside,
        inside && treeLayout && filterFits && closeInside
          ? ""
          : JSON.stringify(geo),
      );
      await w.page.keyboard.press("Escape");
      await until("the window put away", async () => (await win.count()) === 0);
      // The chat under the window may still be loading its session.
      await w.page.getByTestId("workspace-bar-repo").waitFor();
      if (mobile) {
        check(
          `${lang} ${width}px: no empty view buttons in the header`,
          (await viewButtons(w.page)).length === 0,
        );
        await w.page.getByTestId("nav-more").click();
        await w.page.getByTestId("nav-chat-tasks").click();
        await w.page.getByTestId("bgtasks-list-empty").waitFor();
      } else {
        await w.page
          .locator(".chat-header [data-testid=chat-views]")
          .waitFor({ timeout: 15000 });
        const row = await viewButtons(w.page);
        const height = 36;
        check(
          `${lang} ${width}px: the view buttons sit beside the title in one row, two squares`,
          row.length === 2 &&
            row.every(
              (b) =>
                b.inHeader &&
                b.besideTitle &&
                b.text === "" &&
                b.centred &&
                Math.round(b.box.width) === height &&
                Math.round(b.box.height) === height,
            ) &&
            row[0].icon === 18 &&
            row[1].dot &&
            new Set(row.map((b) => Math.round(b.box.top))).size === 1,
          JSON.stringify(
            row.map((b) => [
              b.text,
              b.centred,
              b.icon,
              Math.round(b.box.height),
              b.inHeader,
              b.besideTitle,
            ]),
          ),
        );
        await w.page.getByTestId("chat-views-tasks").click();
      }
      const taskHead = await w.page
        .locator(".bgtasks-panel .sessions-head")
        .boundingBox();
      await w.page.getByTestId("bgtasks-panel-close").click();
      await w.page.keyboard.press("Control+Shift+F");
      await win.waitFor();
      const fileHead = await win.locator(".files-header").boundingBox();
      await w.page.keyboard.press("Escape");
      await until("the window put away", async () => (await win.count()) === 0);
      check(
        `${lang} ${width}px: the heads of the Tasks panel and the Files window are one height`,
        Math.round(taskHead.height) === 58 &&
          Math.round(fileHead.height) === 58,
        JSON.stringify([taskHead.height, fileHead.height]),
      );
      const iconRow = await iconOffsets(w.page);
      check(
        `${lang} ${width}px: the icons sit on the middle of their words' lowercase letters`,
        iconRow.length >= 1 && iconRow.every(iconSitsRight),
        JSON.stringify(iconRow),
      );
      await w.context.close();
    }
  }
}

/** Russian menu copy must fit with room on both sides at desktop and phone widths. */
async function scenarioRussianMenu(sid) {
  for (const width of [1280, 390]) {
    const r = await openPage({ width, height: 844 });
    await r.context.addCookies([
      { name: "coddy_ui_lang", value: "ru", url: RELAY },
    ]);
    await r.page.goto(`${RELAY}/#/s/${sid}/files?path=src%2Fmain.go`);
    const win = r.page.getByTestId("files-view");
    await win.getByTestId("files-more").click();
    const hidden = win.getByRole("menuitemcheckbox", { name: /скрыт/i });
    await hidden.waitFor();
    const geometry = await hidden.evaluate((item) => {
      const menu = item.closest('[role="menu"]');
      const text = [...item.childNodes].find(
        (node) => node.nodeType === Node.TEXT_NODE && node.textContent.trim(),
      );
      if (!menu || !text) return null;
      const range = document.createRange();
      range.selectNodeContents(text);
      const t = range.getBoundingClientRect(),
        i = item.getBoundingClientRect(),
        m = menu.getBoundingClientRect();
      return {
        label: text.textContent.trim(),
        left: t.left - i.left,
        right: i.right - t.right,
        menuLeft: m.left,
        menuRight: m.right,
        viewport: innerWidth,
        height: t.height,
        itemHeight: i.height,
      };
    });
    check(
      `Russian hidden-files label and padding at ${width}px`,
      !!geometry &&
        geometry.label === "Показывать скрытые" &&
        geometry.left >= 8 &&
        geometry.right >= 8 &&
        geometry.menuLeft >= 0 &&
        geometry.menuRight <= geometry.viewport &&
        geometry.height <= geometry.itemHeight,
      JSON.stringify(geometry),
    );
    await win.getByTestId("files-more").click();
    await win.getByRole("menu").waitFor({ state: "hidden" });
    await r.context.close();
  }
}

/**
 * The screenshots of the documentation and the pull request: the plain local
 * setup, no relay, at 1280 and 390 px.
 */
async function scenarioShots() {
  if (!SHOTS) return;
  const d = await openPage({
    throughRelay: false,
    pickedFolder: shotsWorkspace,
  });
  await d.page.goto(`${SHOTS_NODE}/`);
  const sid = await writeReleaseNotes(d.page);
  const both = async (name, show) => {
    for (const [width, height] of [
      [1280, 820],
      [390, 844],
    ]) {
      await d.page.setViewportSize({ width, height });
      // A hash alone does not reload: the page starts over with nothing open.
      await d.page.goto(`${SHOTS_NODE}/?lang=en#/s/${sid}`);
      await d.page.reload();
      await composer(d.page).waitFor();
      await show();
      await shoot(d.page, `${name}-dark-${width}`);
    }
  };
  await both("views-toolbar", async () => {
    await d.page.getByTestId("workspace-bar-edits").waitFor();
  });
  await d.page.getByTestId("nav-more").click();
  await d.page.getByTestId("nav-chat-terminal").waitFor();
  await shoot(d.page, "phone-more-tasks-dark-390");
  await d.page.keyboard.press("Escape");
  await both("session-changes-review-window", async () => {
    await d.page.getByTestId("workspace-bar-edits").click();
    await d.page
      .getByTestId("edits-view")
      .locator(".dv-file-body")
      .first()
      .waitFor({ timeout: 15000 });
    await d.page.mouse.move(5, 5);
  });
  await both("background-tasks-dock", async () => {
    if (d.page.viewportSize().width < 1200) {
      await d.page.getByTestId("nav-more").click();
      await d.page.getByTestId("nav-chat-tasks").click();
    } else {
      await d.page.getByTestId("chat-views-tasks").click();
    }
    await d.page.getByTestId("bgtasks-panel").waitFor();
  });
  await both("workspace-files-window-empty", async () => {
    await d.page.keyboard.press("Control+Shift+F");
    await d.page
      .getByTestId("files-view")
      .getByText("README.md", { exact: true })
      .waitFor();
  });
  await both("workspace-files-more", async () => {
    await d.page.goto(
      `${SHOTS_NODE}/?lang=en#/s/${sid}/files?path=src%2Fmain.go`,
    );
    const files = d.page.getByTestId("files-view");
    await files.locator('[data-testid="files-line-editor"] textarea').waitFor();
    await files.getByTestId("files-more").click();
    await files.getByRole("menu").waitFor();
  });
  for (const [action, ready] of [
    ["new-file", "files-entry-name"],
    ["new-folder", "files-entry-name"],
    ["rename", "files-entry-name"],
    ["delete", "files-delete-confirm"],
  ]) {
    await both(`workspace-files-${action}`, async () => {
      await d.page.goto(
        `${SHOTS_NODE}/?lang=en#/s/${sid}/files?path=src%2Fmain.go`,
      );
      const files = d.page.getByTestId("files-view");
      await files
        .locator('[data-testid="files-line-editor"] textarea')
        .waitFor();
      await files.getByTestId("files-more").click();
      await files.getByTestId(`files-${action}`).click();
      await d.page.getByTestId(ready).waitFor();
    });
  }
  await d.page.setViewportSize({ width: 1280, height: 820 });
  await d.page.goto(`${SHOTS_NODE}/#/s/${sid}/files?path=README.md`);
  await d.page.reload();
  const win = d.page.getByTestId("files-view");
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "# Demo workspace" })
    .waitFor();
  await win.getByTestId("files-tree").getByText("src", { exact: true }).click();
  await win
    .getByTestId("files-tree")
    .getByText("main.go", { exact: true })
    .click();
  await win.getByRole("tab", { name: "README.md" }).click();
  await d.page.waitForTimeout(800);
  await shoot(d.page, "workspace-files-window-dark-1280");
  const editable = path.join(shotsWorkspace, "notes", "editable.txt");
  fs.writeFileSync(editable, "alpha\nbeta\ngamma\n");
  const loadingText = (url) =>
    url.pathname.endsWith("/workspace/text") &&
    url.searchParams.get("path_rel") === "notes/editable.txt" &&
    url.searchParams.get("whole") === "1";
  await d.page.route(loadingText, async () => {
    // Keep the content pending while the static loading state is captured.
  });
  try {
    await both("files-text-loading", async () => {
      await d.page.goto(
        `${SHOTS_NODE}/?lang=en#/s/${sid}/files?path=notes%2Feditable.txt`,
      );
      await d.page.getByTestId("files-content-placeholder").waitFor();
    });
  } finally {
    await d.page.unroute(loadingText);
  }
  await both("files-text-editing", async () => {
    fs.writeFileSync(editable, "alpha\nbeta\ngamma\n");
    await d.page.goto(
      `${SHOTS_NODE}/#/s/${sid}/files?path=notes%2Feditable.txt`,
    );
    const editorWindow = d.page.getByTestId("files-view");
    const textarea = editorWindow.locator(
      '[data-testid="files-line-editor"] textarea',
    );
    await textarea.waitFor();
    await textarea.fill("alpha\nBETA\ngamma\n");
    await until(
      "the changed line is marked in the editor",
      async () =>
        (await editorWindow
          .locator(".md-line-editor-hl-band.is-changed")
          .count()) > 0,
    );
    await textarea.evaluate((element) => element.blur());
    await until(
      "the edit is saved for the screenshot",
      () => fs.readFileSync(editable, "utf8") === "alpha\nBETA\ngamma\n",
    );
    await d.page.mouse.move(5, 5);
  });
  fs.rmSync(editable, { force: true });
  // One capture per renderer of the window: a picture, a sound. The PDF, the
  // SVG and the HTML page are captured by the formats scenario.
  for (const [file, name, ready] of [
    ["assets/logo.png", "image", ".files-file-body img"],
    ["media/tone.wav", "audio", ".files-file-body audio"],
  ]) {
    await d.page.goto(
      `${SHOTS_NODE}/#/s/${sid}/files?path=${encodeURIComponent(file)}`,
    );
    await d.page.reload();
    await win.locator(ready).first().waitFor({ timeout: 15000 });
    if (name === "audio") {
      await until(
        "the sound's length",
        () =>
          win.evaluate((el) => (el.querySelector("audio")?.duration || 0) > 0),
        15000,
      );
    }
    await d.page.waitForTimeout(500);
    await shoot(d.page, `workspace-files-window-${name}-dark-1280`);
  }
  await scenarioFormats(sid, { relay: false });
  await d.page.setViewportSize({ width: 390, height: 844 });
  await d.page.goto(`${SHOTS_NODE}/#/s/${sid}/files?path=src%2Fmain.go&line=7`);
  await readPreview(win);
  await win.locator('[data-file-line="7"]').waitFor();
  await shoot(d.page, "workspace-files-window-dark-390");
  // A chat that runs in a linked worktree: the plate names it in the branch's tooltip.
  const worktree = path.join(
    shotsWorkspace,
    ".coddy",
    "worktrees",
    "feat-docs-refresh",
  );
  const res = spawnSync(
    "git",
    ["worktree", "add", "-q", "-b", "feat/docs-refresh", worktree],
    {
      cwd: shotsWorkspace,
      env: {
        ...process.env,
        GIT_CONFIG_GLOBAL: os.devNull,
        GIT_CONFIG_SYSTEM: os.devNull,
      },
    },
  );
  if (res.status !== 0) throw new Error(`git worktree add: ${res.stderr}`);
  fs.writeFileSync(
    path.join(shotsWorkspace, ".coddy", "worktrees", ".gitignore"),
    "*\n",
  );
  fs.appendFileSync(
    path.join(worktree, "README.md"),
    "\nThe docs are being refreshed.\n",
  );
  const wtSid =
    "sess_" +
    Array.from({ length: 36 }, () =>
      Math.floor(Math.random() * 16).toString(16),
    ).join("");
  const post = (route, body, headers = {}) =>
    fetch(`${SHOTS_NODE}${route}`, {
      method: "POST",
      headers: { "Content-Type": "application/json", ...headers },
      body: JSON.stringify(body),
    });
  const moved = await post(`/coddy/sessions/${wtSid}/workspace`, {
    path: worktree,
  });
  if (!moved.ok)
    throw new Error(
      `move the session into the worktree: ${moved.status} ${await moved.text()}`,
    );
  const turn = await post(
    "/v1/responses",
    { model: "agent", input: "Refresh the docs", stream: false },
    { "X-Coddy-Session-ID": wtSid },
  );
  if (!turn.ok) throw new Error(`the worktree turn: ${turn.status}`);
  await d.page.setViewportSize({ width: 1280, height: 820 });
  await d.page.goto(`${SHOTS_NODE}/#/s/${wtSid}`);
  await d.page.reload();
  await d.page
    .getByTestId("workspace-bar-worktree")
    .waitFor({ timeout: 15000 });
  await d.page.getByTestId("workspace-bar-edits").waitFor({ timeout: 15000 });
  check(
    "a chat in a linked worktree is named in the tooltip of the branch on the plate",
    true,
  );
  await shoot(d.page, "workspace-bar-worktree-dark-1280");
  await d.context.close();
  const l = await openPage({ throughRelay: false, theme: "light" });
  await l.page.goto(`${SHOTS_NODE}/#/s/${sid}/files?path=README.md`);
  await readPreview(l.page.getByTestId("files-view"));
  await l.page
    .getByTestId("files-view")
    .locator('[data-file-line="1"] code', { hasText: "# Demo workspace" })
    .waitFor();
  await l.page.waitForTimeout(800);
  await shoot(l.page, "workspace-files-window-light-1280");
  await l.context.close();
}

/**
 * The documentation reader's close button stays where it first stood, as far
 * from the right edge as the title is from the left: when the header made room
 * for the body's scrollbar on its right, the button stood 10px farther in, and
 * a page that grew tall enough to scroll after it loaded moved it left as the
 * reader opened. Read every frame, from a cold load and from the rail.
 */
/**
 * The kinds of file the window draws rather than lists, through the relay:
 * source coloured over its whole text, an SVG as a picture and its source a
 * menu choice away, an HTML page in a frame that runs and fetches nothing, and
 * a PDF in the browser's own viewer. Headless Chromium's shell has no PDF
 * viewer, so the run takes the full Chromium for this scenario when it can.
 */
async function scenarioFormats(sid, { relay = true } = {}) {
  const base = relay ? RELAY : SHOTS_NODE;
  // The checks run through the relay; the documentation's captures are taken
  // on the plain local node, after the same checks there.
  const label = (text) => (relay ? text : `${text} (local node)`);
  const capture = (name) => (relay ? null : shoot(f.page, name));
  const own =
    ENGINE === "chromium" && !BROWSER_PATH
      ? await playwright.chromium
          .launch({ channel: "chromium" })
          .catch(() => null)
      : null;
  const f = await openPage({ throughRelay: relay, using: own || browser });
  const beacons = [];
  f.context.on("response", (r) => {
    if (r.url().startsWith(BEACON)) beacons.push(r.url());
  });
  const win = f.page.getByTestId("files-view");
  const open = async (file) => {
    await f.page.goto(
      `${base}/#/s/${sid}/files?path=${encodeURIComponent(file)}`,
    );
    await f.page.reload();
    await win.waitFor();
  };
  const previewItem = async () => {
    await win.getByTestId("files-more").click();
    return f.page.getByRole("menuitemcheckbox", { name: "Preview" });
  };

  // Source: a comment over three lines is a comment on each.
  await open("src/doc.go");
  const syntaxEditor = win.locator(
    '[data-testid="files-line-editor"] textarea',
  );
  await syntaxEditor.waitFor({ timeout: 15000 });
  const originalSource = await syntaxEditor.inputValue();
  await syntaxEditor.fill(
    originalSource.replace("this comment", "this changed comment"),
  );
  await until("the editor highlights the changed multiline comment", async () =>
    win
      .locator(".files-editor-syntax .hljs-comment", {
        hasText: "this changed comment",
      })
      .count(),
  );
  const editorSyntax = await win.evaluate((el) => {
    const syntax = el.querySelector(".files-editor-syntax");
    const comment = [...syntax.querySelectorAll(".hljs-comment")].find((node) =>
      node.textContent.includes("this changed comment"),
    );
    return {
      color: getComputedStyle(comment).color,
      text: getComputedStyle(syntax).color,
    };
  });
  check(
    label("typing updates the syntax-coloured multiline comment in the editor"),
    editorSyntax.color !== editorSyntax.text,
    JSON.stringify(editorSyntax),
  );
  await syntaxEditor.fill(originalSource);
  await readPreview(win);
  await win.locator('[data-file-line="3"] code').waitFor();
  const comment = await win.evaluate((el) =>
    [2, 3].map(
      (n) => !!el.querySelector(`[data-file-line="${n}"] code .hljs-comment`),
    ),
  );
  check(
    label("a comment that spans lines is coloured as one on every line"),
    comment.every(Boolean),
    JSON.stringify(comment),
  );
  const tint = await win.evaluate((el) => {
    const code = el.querySelector('[data-file-line="2"] code');
    const token = code.querySelector(".hljs-comment");
    return {
      token: getComputedStyle(token).color,
      text: getComputedStyle(code).color,
    };
  });
  check(
    label("an open file draws a comment in the theme's comment colour"),
    tint.token !== tint.text,
    JSON.stringify(tint),
  );

  // SVG: a picture first, its source from the menu.
  await open("art/diagram.svg");
  const svgWidth = await until(
    "the SVG picture",
    () =>
      win.evaluate((el) => {
        const img = el.querySelector(".files-image img");
        return img && img.complete && img.naturalWidth > 0
          ? {
              width: img.naturalWidth,
              data: img.src.startsWith("data:image/svg+xml"),
              draggable: img.draggable,
            }
          : null;
      }),
    15000,
  ).catch(() => null);
  check(
    label("an SVG opens as a picture from bytes read through the relay"),
    !!svgWidth &&
      svgWidth.width === 240 &&
      svgWidth.data &&
      !svgWidth.draggable,
    JSON.stringify(svgWidth),
  );
  // Opened in a tab of its own, the picture's document has no origin of
  // its own: its script cannot reach the web UI's storage. A context of its
  // own, so what that document fetches is not counted against the window.
  const pictureSrc = await win.evaluate(
    (el) => el.querySelector(".files-image img").src,
  );
  const probe = await (own || browser).newContext();
  const tab = await probe.newPage();
  await tab.goto(pictureSrc);
  const reach = await tab.evaluate(() => {
    try {
      return `storage of ${location.origin}: ${localStorage.length} keys`;
    } catch {
      return `no storage (${location.origin})`;
    }
  });
  await probe.close();
  check(
    label(
      "the SVG opened in a tab of its own reaches no storage of the web UI",
    ),
    reach.startsWith("no storage"),
    reach,
  );
  check(
    label("nothing in the SVG runs and nothing it names is fetched"),
    (await f.page.title()) !== "svg script ran" &&
      !(await win.evaluate((el) => !!el.querySelector("svg rect"))) &&
      beacons.length === 0,
    JSON.stringify(beacons),
  );
  await capture("workspace-files-window-svg-dark-1280");

  // The column of the tree reads as one edge from the filter down.
  const align = await win.evaluate((el) => {
    const input = el.querySelector(".files-filter input");
    const style = getComputedStyle(input);
    const text =
      input.getBoundingClientRect().left +
      parseFloat(style.borderLeftWidth) +
      parseFloat(style.paddingLeft);
    const icon = el.querySelector(".files-filter-icon").getBoundingClientRect();
    const row = el.querySelector("[data-testid=files-tree] > ul > li > button");
    const glyph = row
      .querySelector(".files-tree-glyph")
      .getBoundingClientRect();
    const name = row.querySelector(".files-tree-name").getBoundingClientRect();
    return {
      text: Math.round((name.left - text) * 10) / 10,
      glyph: Math.round((glyph.left - icon.left) * 10) / 10,
    };
  });
  check(
    label(
      "the tree's names start where the filter's text does, its glyphs where the magnifier is",
    ),
    Math.abs(align.text) <= 0.5 && Math.abs(align.glyph) <= 0.5,
    JSON.stringify(align),
  );

  // The picture's menu: Copy puts a PNG of it on the clipboard, Save
  // downloads it under its file's name.
  await f.context.grantPermissions(["clipboard-read", "clipboard-write"], {
    origin: new URL(base).origin,
  });
  const picture = win.locator(".files-image img");
  await picture.click({ button: "right" });
  const pictureMenu = f.page.getByRole("menu", { name: "Picture" });
  await pictureMenu.waitFor({ timeout: 10000 });
  const offered = await pictureMenu.getByRole("menuitem").allInnerTexts();
  check(
    label("a right click on a picture offers Copy image and Save image"),
    JSON.stringify(offered) === JSON.stringify(["Copy image", "Save image"]),
    JSON.stringify(offered),
  );
  await capture("workspace-files-window-image-menu-dark-1280");
  await pictureMenu.getByRole("menuitem", { name: "Copy image" }).click();
  await f.page
    .getByRole("status")
    .filter({ hasText: "Image copied" })
    .waitFor({ timeout: 10000 })
    .catch(() => {});
  const clip = await f.page.evaluate(async () => {
    try {
      for (const item of await navigator.clipboard.read()) {
        if (!item.types.includes("image/png")) continue;
        const bitmap = await createImageBitmap(await item.getType("image/png"));
        return { png: true, width: bitmap.width, height: bitmap.height };
      }
      return { png: false };
    } catch (err) {
      return { error: String(err) };
    }
  });
  check(
    label("Copy image puts the SVG on the clipboard as a PNG of its size"),
    clip.png === true && clip.width === 240 && clip.height === 120,
    JSON.stringify(clip),
  );
  await picture.click({ button: "right" });
  const [saved] = await Promise.all([
    f.page.waitForEvent("download", { timeout: 10000 }),
    pictureMenu.getByRole("menuitem", { name: "Save image" }).click(),
  ]);
  check(
    label("Save image downloads the picture under its file's name"),
    saved.suggestedFilename() === "diagram.svg",
    saved.suggestedFilename(),
  );
  let item = await previewItem();
  check(
    label("the menu offers Preview for an SVG, on"),
    (await item.getAttribute("aria-checked")) === "true",
  );
  await item.click();
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "<svg" })
    .waitFor({ timeout: 15000 });
  check(
    label("Preview off shows the SVG's source"),
    (await win.locator(".files-image").count()) === 0,
  );
  // Back on, so the choice the cookie keeps is the default again.
  await (await previewItem()).click();
  await win.locator(".files-image img").waitFor();

  // HTML: source first, the page from the menu, in a sandbox.
  await open("site/report.html");
  await readPreview(win);
  await win
    .locator('[data-file-line="1"] code', { hasText: "<!DOCTYPE html>" })
    .waitFor({ timeout: 15000 });
  item = await previewItem();
  check(
    label("the menu offers Preview for an HTML file, off"),
    (await item.getAttribute("aria-checked")) === "false",
  );
  await item.click();
  const frameEl = win.locator("iframe.files-html");
  await frameEl.waitFor({ timeout: 15000 });
  const page = f.page.frameLocator("iframe.files-html");
  await page.locator("h1", { hasText: "Release report" }).waitFor();
  const look = await frameEl.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const body = el.parentElement.getBoundingClientRect();
    return {
      sandbox: el.getAttribute("sandbox"),
      fills:
        Math.abs(r.width - body.width) <= 1 &&
        Math.abs(r.height - body.height) <= 1,
    };
  });
  const frame = f.page
    .frames()
    .find(
      (fr) =>
        fr.parentFrame() === f.page.mainFrame() && fr.url() === "about:srcdoc",
    );
  const ran = frame
    ? await frame
        .evaluate(() => document.body.dataset.ran || "")
        .catch(() => "unreadable")
    : "no frame";
  const h1Color = frame
    ? await frame
        .evaluate(() => getComputedStyle(document.querySelector("h1")).color)
        .catch(() => "")
    : "";
  check(
    label(
      "Preview shows the page in a frame that fills the file's place, sandboxed with no permission",
    ),
    look.sandbox === "" && look.fills,
    JSON.stringify(look),
  );
  check(
    label(
      "the page's own style applies, its script never runs, nothing it names is fetched",
    ),
    h1Color === "rgb(176, 74, 0)" && ran === "" && beacons.length === 0,
    JSON.stringify({ h1Color, ran, beacons }),
  );
  await capture("workspace-files-window-html-preview-dark-1280");
  // Read only selected the source reader above; changing renderers keeps that choice.
  await (await previewItem()).click();
  await win.locator('[data-file-line="1"]').waitFor();

  // PDF: the browser's own viewer where it has one, else the download notice.
  const viewer = await f.page.evaluate(() => navigator.pdfViewerEnabled);
  await open("docs/brief.pdf");
  if (viewer) {
    const pdf = await until(
      "the PDF frame",
      () =>
        win.evaluate((el) => {
          const fr = el.querySelector("iframe.files-pdf");
          return fr
            ? {
                blob: fr.getAttribute("src").startsWith("blob:"),
                sandboxed: fr.hasAttribute("sandbox"),
              }
            : null;
        }),
      15000,
    ).catch(() => null);
    check(
      label(
        "a PDF opens in the browser's own viewer from bytes read through the relay",
      ),
      !!pdf && pdf.blob && !pdf.sandboxed,
      JSON.stringify(pdf),
    );
    await f.page.waitForTimeout(1500);
    await capture("workspace-files-window-pdf-dark-1280");
  } else {
    await win.getByText("Download this PDF").waitFor({ timeout: 15000 });
    check(label("a browser without a PDF viewer offers the download"), true);
  }
  await f.context.close();
  await own?.close();
}

async function scenarioDocsClose() {
  // Headless Chromium hides scrollbars (Playwright passes --hide-scrollbars),
  // and a hidden scrollbar takes no room: the reader runs in one that shows
  // them, as a desktop browser does.
  const own =
    ENGINE === "chromium"
      ? await playwright.chromium.launch({
          ...(BROWSER_PATH ? { executablePath: BROWSER_PATH } : {}),
          ignoreDefaultArgs: ["--hide-scrollbars"],
        })
      : null;
  const r = await openPage({ throughRelay: false, using: own || browser });
  await r.context.addInitScript(() => {
    window.__closeAt = [];
    const tick = () => {
      const el = document.querySelector("[data-testid=docs-close]");
      if (el)
        window.__closeAt.push(
          Math.round(el.getBoundingClientRect().right * 10) / 10,
        );
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
  const settle = async () => {
    await r.page
      .getByTestId("docs-article")
      .locator("h1")
      .first()
      .waitFor({ timeout: 15000 });
    await r.page.waitForTimeout(800);
    return r.page.evaluate(() => [...new Set(window.__closeAt)]);
  };
  await r.page.goto(`${SHOTS_NODE}/#/docs/getting-started/quickstart`);
  const cold = await settle();
  const gutter = await r.page.evaluate(() =>
    document
      .querySelector("[data-testid=docs-view]")
      .style.getPropertyValue("--docs-scrollbar"),
  );
  if (own)
    check(
      "the reader's body shows a scrollbar that takes room",
      parseFloat(gutter) > 0,
      gutter,
    );
  check(
    "the reader's close button does not move as a page loads",
    cold.length === 1,
    JSON.stringify(cold),
  );
  const insets = await r.page.evaluate(() => {
    const box = (sel) => document.querySelector(sel).getBoundingClientRect();
    const view = box("[data-testid=docs-view]");
    const title = box(".docs-title");
    const close = box("[data-testid=docs-close]");
    return {
      title: Math.round((title.left - view.left) * 10) / 10,
      close: Math.round((view.right - close.right) * 10) / 10,
    };
  });
  check(
    "the reader's close button is as far from the right edge as the title from the left",
    Math.abs(insets.title - insets.close) <= 1,
    JSON.stringify(insets),
  );
  await r.page.goto(`${SHOTS_NODE}/?again=1`);
  await composer(r.page).waitFor();
  await r.page.evaluate(() => (window.__closeAt = []));
  await r.page.getByTestId("nav-docs").click();
  const warm = await settle();
  check(
    "nor as the reader opens from the rail",
    warm.length === 1,
    JSON.stringify(warm),
  );
  await r.context.close();
  await own?.close();
}

/**
 * A long file scrolls through: the next lines are read as the reader nears the
 * end of those on screen, with no pages to click.
 */
async function scenarioLongFile(sid) {
  const l = await openPage();
  await l.page.goto(`${RELAY}/#/s/${sid}/files?path=docs%2Fchangelog.txt`);
  const win = l.page.getByTestId("files-view");
  await readPreview(win);
  await win.locator('[data-file-line="1"]').waitFor({ timeout: 15000 });
  check(
    "a long file shows its first lines and no page buttons",
    (await win.locator(".files-pages").count()) === 0 &&
      (await win.locator('[data-file-line="301"]').count()) === 0,
  );
  for (
    let i = 0;
    i < 20 && (await win.locator('[data-file-line="700"]').count()) === 0;
    i++
  ) {
    await win
      .locator(".files-file-body")
      .evaluate((el) => (el.scrollTop = el.scrollHeight));
    await l.page.waitForTimeout(250);
  }
  const read = await win.evaluate((el) => ({
    lines: el.querySelectorAll("[data-file-line]").length,
    first: el.querySelector("[data-file-line]")?.getAttribute("data-file-line"),
  }));
  check(
    "scrolled to its end, the file has read every line on",
    read.lines >= 700 && read.first === "1",
    JSON.stringify(read),
  );
  check(
    "no page errors on the way",
    l.errors.length === 0,
    l.errors.join(" | "),
  );
  await l.context.close();
}

/**
 * Editing a text file of the workspace: the seeded file opens in the Files
 * window through the relay and opens whole in the line editor, a typed
 * change saves itself after the pause, the bytes on disk carry it, and the
 * line it changed is marked against the baseline.
 */
async function scenarioFileEditing(sid) {
  const file = path.join(workspace, "notes", "editable.go");
  fs.writeFileSync(file, "alpha\nbeta\ngamma\n");
  const e = await openPage();
  const win = e.page.getByTestId("files-view");
  const editor = win.locator('[data-testid="files-line-editor"] textarea');
  for (const width of [390, 1280]) {
    let release;
    const pending = new Promise((resolve) => (release = resolve));
    const match = (url) =>
      url.pathname.endsWith("/workspace/text") &&
      url.searchParams.get("whole") === "1" &&
      url.searchParams.get("path_rel") === "notes/editable.go";
    await e.page.route(match, async (route) => {
      await pending;
      await route.continue();
    });
    await e.page.setViewportSize({ width, height: 844 });
    await e.page.goto(
      `${RELAY}/?lang=en#/s/${sid}/files?path=notes%2Feditable.go`,
    );
    if (width === 1280) await e.page.reload();
    const placeholder = win.getByTestId("files-content-placeholder");
    const geometry = () => win.locator(".files-file").boundingBox();
    let before;
    try {
      await placeholder.waitFor({ timeout: 15000 });
      before = await geometry();
      check(
        `file loading is static at ${width}px`,
        (await placeholder.evaluate(
          (el) => el.getAnimations({ subtree: true }).length,
        )) === 0 && (await win.getByText(/^Loading…$/).count()) === 0,
      );
    } finally {
      release();
    }
    await editor.waitFor({ timeout: 15000 });
    await placeholder.waitFor({ state: "hidden" });
    const after = await geometry();
    check(
      `file area stays put when loading finishes at ${width}px`,
      before &&
        after &&
        ["x", "y", "width", "height"].every(
          (key) => Math.abs(before[key] - after[key]) <= 1,
        ),
    );
    await e.page.unroute(match);
  }
  check(
    "the editor holds the file whole",
    (await editor.inputValue()) === "alpha\nbeta\ngamma\n",
  );
  check(
    "the read-only preview is out of the way",
    (await win.locator(".files-file-body").evaluate((el) => el.hidden)) ===
      true,
  );
  check(
    "no editor header buttons or empty header bar",
    (await win.locator(".files-file-head").count()) === 0 &&
      (await win
        .getByRole("button", { name: /^(Save|Done|Edit)$/ })
        .count()) === 0,
  );
  await editor.focus();
  await editor.evaluate((el) => el.setSelectionRange(6, 10));
  await e.page.keyboard.insertText("BETA");
  // The line the edit touched is marked against the baseline, in the gutter
  // and in the band: a shape, not only a color.
  await until("the changed line is marked", async () => {
    const marks = await win.evaluate((el) => ({
      gutter: el.querySelectorAll(".md-line-editor-gutter-line.is-changed")
        .length,
      bands: el.querySelectorAll(".md-line-editor-hl-band.is-changed").length,
    }));
    return marks.gutter >= 1 && marks.bands >= 1;
  });
  check("a changed line is marked in the gutter and the band", true);
  // The autosave needs no key: the bytes on disk carry the edit.
  let disk = "";
  try {
    await until(
      "the autosave writes the file",
      () => fs.readFileSync(file, "utf8") === "alpha\nBETA\ngamma\n",
      8000,
    );
    disk = fs.readFileSync(file, "utf8");
  } catch {
    disk = fs.readFileSync(file, "utf8");
  }
  check(
    "after the pause the file on disk carries the edit",
    disk === "alpha\nBETA\ngamma\n",
    JSON.stringify(disk),
  );
  check(
    "the head says the draft was saved",
    (await win.locator(".files-edit-state").innerText()).length > 0,
  );
  // Native undo must survive the completed autosave and write the original bytes.
  await editor.press("Control+z");
  await until(
    "native undo restores the editor",
    async () => (await editor.inputValue()) === "alpha\nbeta\ngamma\n",
  );
  await until(
    "native undo restores the file bytes",
    () => fs.readFileSync(file, "utf8") === "alpha\nbeta\ngamma\n",
  );
  await until(
    "native undo clears both kinds of marks",
    async () =>
      (await win
        .locator(
          ".md-line-editor-hl-band.is-changed, .md-line-editor-gutter-line.is-changed",
        )
        .count()) === 0,
  );
  check("native undo after autosave restores bytes and marks", true);

  // Include a wrapped line so continuation rows are measured too.
  await editor.fill(`alpha\nbeta\ngamma\n${"wrapped words ".repeat(35)}\n`);
  // Compare the editable field with its syntax mirror and gutter at page zoom.
  for (const width of [1280, 390]) {
    await e.page.setViewportSize({ width, height: 844 });
    // The open file stays visible. A click between the CSS change and the
    // media query subscription catching up would reopen the mobile tree.
    await editor.waitFor({ state: "visible" });
    for (const zoom of [1, 1.25, 1.5, 2]) {
      await e.page.evaluate((z) => {
        document.documentElement.style.zoom = String(z);
      }, zoom);
      await e.page.waitForTimeout(300);
      const layout = await win
        .locator('[data-testid="files-line-editor"]')
        .evaluate((root) => {
          const ta = root.querySelector("textarea");
          const mirror = root.querySelector(".files-editor-syntax");
          const gutters = [
            ...root.querySelectorAll(".md-line-editor-gutter-line"),
          ];
          const bands = [...root.querySelectorAll(".md-line-editor-hl-band")];
          if (
            !ta ||
            !mirror ||
            !gutters.length ||
            gutters.length !== bands.length
          )
            return null;
          const t = ta.getBoundingClientRect(),
            m = mirror.getBoundingClientRect();
          const rows = gutters.map((gutter, i) => {
            const g = gutter.getBoundingClientRect(),
              b = bands[i].getBoundingClientRect();
            return Math.max(
              Math.abs(g.top - b.top),
              Math.abs(g.height - b.height),
            );
          });
          const ts = getComputedStyle(ta),
            ms = getComputedStyle(mirror);
          return {
            left: Math.abs(t.left - m.left),
            top: Math.abs(t.top - m.top),
            width: Math.abs(t.width - m.width),
            row: Math.max(...rows),
            continuation: root.querySelectorAll(".is-continuation").length,
            typography: [
              "fontFamily",
              "fontSize",
              "lineHeight",
              "letterSpacing",
              "paddingTop",
              "paddingLeft",
            ].every((key) => ts[key] === ms[key]),
          };
        });
      check(
        `editor layers align at ${width}px zoom ${zoom * 100}%`,
        !!layout &&
          layout.left <= 1 &&
          layout.top <= 1 &&
          layout.width <= 1 &&
          layout.row <= 1 &&
          layout.continuation > 0 &&
          layout.typography,
        JSON.stringify(layout),
      );
    }
  }
  await e.page.evaluate(() => {
    document.documentElement.style.zoom = "";
  });
  await e.page.setViewportSize({ width: 1280, height: 820 });
  await setReadOnly(win, true);
  await win.locator('[data-file-line="1"]').waitFor({ timeout: 15000 });
  check("Read only closes the editor", (await editor.count()) === 0);
  await win.getByTestId("files-more").click();
  check(
    "Read only is checked for the active file",
    (await win
      .getByRole("menuitemcheckbox", { name: "Read only" })
      .getAttribute("aria-checked")) === "true",
  );
  await e.page.keyboard.press("Escape");
  await e.page.goto(`${RELAY}/#/s/${sid}/files?path=notes%2Fplan.md`);
  await win.locator('[data-testid="files-line-editor"] textarea').waitFor();
  await win.getByTestId("files-more").click();
  check(
    "a fresh file defaults to editable",
    (await win
      .getByRole("menuitemcheckbox", { name: "Read only" })
      .getAttribute("aria-checked")) === "false",
  );
  await e.page.keyboard.press("Escape");
  // A binary file never offers the action.
  await e.page.goto(`${RELAY}/#/s/${sid}/files?path=assets%2Flogo.png`);
  await win.locator(".files-image img").waitFor({ timeout: 15000 });
  check(
    "an image has no Edit action",
    (await win.getByTestId("files-edit-start").count()) === 0,
  );
  check(
    "no page errors while editing",
    e.errors.length === 0,
    e.errors.join(" | "),
  );
  fs.rmSync(file, { force: true });
  // The deletion is an edit of the workspace; bring the git tree back.
  spawnSync("git", ["checkout", "--", "notes/editable.go"], {
    cwd: workspace,
  });
  await e.context.close();
}

/** Create, edit, rename and remove workspace entries through the Files menu. */
async function scenarioFileCrud(sid) {
  const c = await openPage();
  const win = c.page.getByTestId("files-view");
  const tree = win.getByTestId("files-tree");
  const folder = path.join(workspace, "crud-browser");
  const renamedFolder = path.join(workspace, "crud-browser-renamed");
  const file = path.join(folder, "draft.txt");
  const renamedFile = path.join(folder, "finished.txt");
  const movedFile = path.join(renamedFolder, "finished.txt");
  const content = "Created in Files\nSaved through the relay\n";
  const menuAction = async (id) => {
    await win.getByTestId("files-more").click();
    await win.getByTestId(id).click();
  };
  const namedAction = async (id, name) => {
    await menuAction(id);
    await c.page.getByTestId("files-entry-name").fill(name);
    await c.page.getByTestId("files-entry-submit").click();
  };
  const treeItem = (name) => tree.getByRole("treeitem", { name, exact: true });
  const confirmDelete = async (accept) => {
    await menuAction("files-delete");
    const dialog = c.page.getByTestId("files-delete-confirm");
    await dialog.waitFor();
    await dialog
      .getByRole("button", { name: accept ? /^Delete$/ : /^Cancel$/ })
      .click();
    await dialog.waitFor({ state: "hidden" });
  };
  try {
    await c.page.goto(`${RELAY}/#/s/${sid}/files`);
    await tree.waitFor();
    await namedAction("files-new-folder", "crud-browser");
    await until(
      "the new folder is on disk",
      () => fs.existsSync(folder) && fs.statSync(folder).isDirectory(),
    );
    await treeItem("crud-browser").waitFor();
    check("a new folder appears in the tree and on disk", true);

    await treeItem("crud-browser").click();
    await namedAction("files-new-file", "draft.txt");
    await until("the new file is on disk", () => fs.existsSync(file));
    await treeItem("draft.txt").waitFor();
    check(
      "a new file appears in its folder and starts empty",
      fs.readFileSync(file).length === 0,
    );
    await treeItem("draft.txt").click();
    const editor = win.locator('[data-testid="files-line-editor"] textarea');
    await editor.waitFor();
    await editor.fill(content);
    await until(
      "the new file autosaves",
      () => fs.readFileSync(file, "utf8") === content,
    );
    check("editing the new file autosaves its bytes", true);

    await namedAction("files-rename", "finished.txt");
    await until(
      "the renamed file is on disk",
      () => !fs.existsSync(file) && fs.existsSync(renamedFile),
    );
    await treeItem("finished.txt").waitFor();
    check(
      "renaming the file updates the tree and keeps its bytes",
      (await treeItem("draft.txt").count()) === 0 &&
        fs.readFileSync(renamedFile, "utf8") === content,
    );

    await treeItem("crud-browser").click();
    await namedAction("files-rename", "crud-browser-renamed");
    await until(
      "the renamed folder is on disk",
      () => !fs.existsSync(folder) && fs.existsSync(movedFile),
    );
    await treeItem("crud-browser-renamed").waitFor();
    check(
      "renaming the folder updates the tree and preserves its file",
      (await treeItem("crud-browser").count()) === 0 &&
        fs.readFileSync(movedFile, "utf8") === content,
    );
    await treeItem("crud-browser-renamed").click();
    await treeItem("finished.txt").waitFor();
    await treeItem("finished.txt").click();
    await confirmDelete(false);
    check(
      "cancelling delete keeps the file on disk and in the tree",
      fs.existsSync(movedFile) &&
        (await treeItem("finished.txt").count()) === 1,
    );
    await confirmDelete(true);
    await until(
      "the confirmed file deletion reaches disk and tree",
      async () =>
        !fs.existsSync(movedFile) &&
        (await treeItem("finished.txt").count()) === 0,
    );
    check("confirming delete removes the file from disk and tree", true);
    await treeItem("crud-browser-renamed").click();
    await confirmDelete(true);
    await until(
      "the empty folder is deleted from disk and tree",
      async () =>
        !fs.existsSync(renamedFolder) &&
        (await treeItem("crud-browser-renamed").count()) === 0,
    );
    check("the empty folder is removed through the UI", true);
    check(
      "no page errors during Files CRUD",
      c.errors.length === 0,
      c.errors.join(" | "),
    );
  } finally {
    await c.context.close();
  }
}

// Hold the real response until the dialog has shown its pending state. Remote
// switches saved projects; the Swarm case keeps a standalone destination.
async function scenarioSessionArchive(throughRelay) {
  const name = throughRelay ? "Swarm" : "Remote";
  const origin = throughRelay ? RELAY : REMOTE_PAGE;
  const endpoint = throughRelay ? MOUNT : NODE;
  const token = throughRelay ? RELAY_TOKEN : NODE_TOKEN;
  const source = path.join(scratch, `archive-${name}-source`);
  const destination = path.join(scratch, `archive-${name}-destination`);
  const id = `sess_archive_${name.toLowerCase()}`;
  const sessions = path.join(nodeHome, "sessions");
  const fixture = path.join(sessions, id);
  const model = "stub/coddy-demo";
  const project = "Archive destination project";
  const attachment = `Archive attachment from ${name}\n`;
  fs.mkdirSync(source);
  fs.mkdirSync(destination);
  fs.mkdirSync(path.join(fixture, "assets"), { recursive: true });
  fs.writeFileSync(path.join(fixture, "assets", "sample.bin"), attachment);
  const sourceMeta = {
    version: 1,
    id,
    cwd: source,
    mode: "agent",
    title: `Archive source for ${name}`,
    selectedModelId: model,
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
  };
  fs.writeFileSync(
    path.join(fixture, "session.json"),
    JSON.stringify(sourceMeta),
  );
  fs.writeFileSync(
    path.join(fixture, "messages.json"),
    JSON.stringify({
      version: 1,
      messages: [{ role: "user", content: `Archive transcript for ${name}` }],
    }),
  );
  if (!throughRelay) {
    const support = `${destination}-support`;
    fs.mkdirSync(support);
    const workspaceGroup = {
      name: project,
      folders: [{ name: "support", path: support, access: "workspace" }],
    };
    const file = path.join(scratch, "archive-project.json");
    fs.writeFileSync(file, JSON.stringify(workspaceGroup));
    const result = spawnSync(
      BIN,
      [
        "workspace",
        "set",
        "--home",
        nodeHome,
        "--cwd",
        destination,
        "--file",
        file,
      ],
      {
        cwd: destination,
        env: {
          PATH: process.env.PATH,
          HOME: nodeHome,
          TMPDIR: path.join(nodeHome, "tmp"),
        },
        encoding: "utf8",
      },
    );
    if (result.status !== 0)
      throw new Error(
        `archive project setup failed: ${result.error || result.stderr}`,
      );
    const projectSession = "sess_archive_project";
    const dir = path.join(sessions, projectSession);
    fs.mkdirSync(dir);
    fs.writeFileSync(
      path.join(dir, "session.json"),
      JSON.stringify({
        ...sourceMeta,
        id: projectSession,
        cwd: destination,
        title: "Archive destination chat",
        workspaceGroup,
      }),
    );
    fs.copyFileSync(
      path.join(fixture, "messages.json"),
      path.join(dir, "messages.json"),
    );
  }
  const { context, page } = await openPage({ throughRelay, from: origin });
  const hostSessions = path.join(
    throughRelay ? relayHome : remoteHome,
    "sessions",
  );
  const sessionIDs = (dir) =>
    fs.existsSync(dir) ? fs.readdirSync(dir).sort() : [];
  const existingHost = sessionIDs(hostSessions);
  const existingNode = sessionIDs(sessions);
  const requests = [];
  const downloads = [];
  const releases = [];
  const zip = path.join(scratch, `archive-${name}.zip`);
  const dialog = page.locator("dialog.session-archive-dialog");
  const preview = dialog.getByTestId("session-archive-preview");
  const group = `cwd:${source}`;
  const transferURL = (kind) =>
    `${endpoint}/coddy/sessions/${kind === "export" ? `${id}/export` : "import"}`;
  const assert = (ok, message) => {
    if (!ok) throw new Error(`${name}: ${message}`);
  };
  try {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await context.addCookies([
      { name: "coddy_sessions_group", value: "folder", url: origin },
    ]);
    // Exercise the browser download, not the optional native file picker.
    await page.addInitScript(() => {
      Object.defineProperty(window, "showSaveFilePicker", {
        value: undefined,
        configurable: true,
      });
    });
    page.on("download", (download) => downloads.push(download));
    await page.route(
      /\/coddy\/sessions\/(?:[^/?]+\/export|import)(?:\?|$)/,
      async (route) => {
        const request = route.request();
        if (request.method() === "OPTIONS") return route.continue();
        const url = new URL(request.url());
        const kind = url.pathname.endsWith("/export") ? "export" : "import";
        const entry = {
          kind,
          preview: url.searchParams.has("preview"),
          expectedURL: url.origin + url.pathname === transferURL(kind),
          authenticated:
            (await request.headerValue("authorization")) === `Bearer ${token}`,
          method: request.method(),
          cwd: url.searchParams.get("cwd"),
        };
        requests.push(entry);
        if (entry.preview || !entry.expectedURL) return route.continue();
        const gate = new Promise((resolve) => releases.push(resolve));
        const response = await route.fetch();
        if (kind === "import" && response.ok())
          entry.importedID = (await response.json()).id;
        entry.status = response.status();
        await gate;
        await route.fulfill({ response });
      },
    );
    await page.goto(`${origin}/#/s/${id}${throughRelay ? "/tasks" : ""}`);
    const tasks = page.getByTestId("bgtasks-panel");
    if (throughRelay) await tasks.waitFor();
    if (!throughRelay) {
      await page.getByTestId("nav-environment").click();
      await page
        .getByTestId("env-remote")
        .filter({ hasText: REMOTE_NAME })
        .getByRole("menuitem")
        .first()
        .click();
      await page
        .locator('[data-testid="nav-environment"][data-env="remote"]')
        .waitFor();
    }
    await page.getByTestId("nav-history").click();
    await page.getByTestId(`session-menu-${id}`).click();
    await page.getByTestId(`session-menu-export-${id}`).click();
    await preview.waitFor();
    const pending = async (kind) => {
      const button = dialog.getByRole("button", {
        name: kind === "export" ? "Export" : "Import",
        exact: true,
      });
      await button.click();
      const entry = await until(`${name} ${kind} response held`, () =>
        requests.find(
          (entry) =>
            entry.kind === kind && !entry.preview && entry.status !== undefined,
        ),
      );
      assert(
        entry.status === (kind === "export" ? 200 : 201),
        `${kind} returned ${entry.status}`,
      );
      assert(await dialog.isVisible(), `${kind} dialog closed while pending`);
      assert(
        (await button.getAttribute("aria-busy")) === "true",
        `${kind} button was not busy`,
      );
      assert(
        (await button.evaluate(
          (element) => getComputedStyle(element, "::before").animationName,
        )) === "session-spin",
        `${kind} busy button did not animate its spinner`,
      );
      assert(
        await button.isDisabled(),
        `${kind} button accepted a second submit`,
      );
      assert(
        await dialog
          .getByRole("button", { name: "Close", exact: true })
          .isDisabled(),
        `${kind} dialog could close while pending`,
      );
      assert(
        downloads.length === (kind === "export" ? 0 : 1),
        `${kind} produced an unexpected download while pending`,
      );
      return entry;
    };
    await pending("export");
    const downloading = page.waitForEvent("download");
    releases.shift()();
    await (await downloading).saveAs(zip);
    await dialog.waitFor({ state: "hidden" });
    assert(
      fs
        .readFileSync(zip)
        .subarray(0, 4)
        .equals(Buffer.from([0x50, 0x4b, 3, 4])),
      "download was not a ZIP",
    );
    check(
      `${name} archive starts one download from one History Export click`,
      downloads.length === 1,
    );

    const groupMenu = page.getByTestId(`session-group-menu-${group}`);
    if (!(await groupMenu.isVisible()))
      await page.getByTestId("nav-history").click();
    const historyPanel = page.getByTestId("sessions");
    await historyPanel.waitFor();
    await groupMenu.click();
    await page.getByTestId(`session-group-import-${group}`).click();
    await dialog.locator('input[type="file"]').setInputFiles(zip);
    await preview.waitFor();
    const folder = dialog.locator("fieldset input");
    assert(
      (await folder.inputValue()) === source,
      "import did not start in the source folder",
    );
    if (throughRelay) {
      await folder.fill(destination);
    } else {
      await dialog
        .locator("fieldset select")
        .first()
        .selectOption({ label: project });
      await until(
        "selected project populates the destination folder without typing",
        async () =>
          (await folder.inputValue()) === destination &&
          !(await folder.isEditable()),
      );
      check(
        "Remote archive selects a different saved project's folder automatically",
        true,
      );
    }
    assert(
      (await dialog.locator("fieldset select").last().inputValue()) === model,
      "archive model was not selected",
    );
    if (throughRelay)
      assert(
        await tasks.isVisible(),
        "the Tasks panel must be open before import",
      );
    const imported = await pending("import");
    assert(imported.cwd === destination, "import targeted the wrong folder");
    releases.shift()();
    await dialog.waitFor({ state: "hidden" });
    assert(
      !(await historyPanel.isVisible()),
      "import left History visible over the new chat",
    );
    assert(
      imported.importedID && imported.importedID !== id,
      "import did not return a new session ID",
    );
    await until("the imported session ID is in the browser route", () =>
      page.evaluate(
        (importedID) =>
          (location.hash.match(/#\/s\/([^/?]+)/) || [])[1] === importedID,
        imported.importedID,
      ),
    );
    await page
      .getByText(`Archive transcript for ${name}`, { exact: true })
      .first()
      .waitFor();
    assert(!(await historyPanel.isVisible()), "History reopened after import");
    if (throughRelay)
      assert(
        (await tasks.isVisible()) &&
          new URL(page.url()).hash === `#/s/${imported.importedID}/tasks`,
        "Tasks did not follow the imported chat",
      );
    const copies = sessionIDs(sessions).filter(
      (entry) => !existingNode.includes(entry),
    );
    assert(
      copies.length === 1 && copies[0] === imported.importedID,
      "expected exactly one new session on the intended node",
    );
    const copy = path.join(sessions, copies[0]);
    const metadata = JSON.parse(
      fs.readFileSync(path.join(copy, "session.json"), "utf8"),
    );
    assert(
      metadata.cwd === destination,
      "node did not persist the destination folder",
    );
    assert(
      metadata.selectedModelId === model,
      "node did not persist the archive model",
    );
    assert(
      metadata.workspaceGroup?.name === (throughRelay ? undefined : project),
      "node did not persist the expected project association",
    );
    assert(
      fs.readFileSync(path.join(copy, "assets", "sample.bin"), "utf8") ===
        attachment,
      "node did not restore the attachment",
    );
    assert(
      JSON.stringify(sessionIDs(hostSessions)) === JSON.stringify(existingHost),
      "import wrote to the page host",
    );
    assert(
      requests.map(({ kind, preview }) => `${kind}:${preview}`).join() ===
        "export:true,export:false,import:true,import:false",
      "expected one authenticated preview and transfer per action, with no fallback",
    );
    assert(
      requests.every(
        ({ kind, expectedURL, authenticated, method }) =>
          expectedURL &&
          authenticated &&
          method === (kind === "export" ? "GET" : "POST"),
      ),
      "archive request used the wrong endpoint, authentication or method",
    );
    check(
      `${name} archive Import stays busy then closes and restores the session and attachment on the node`,
      true,
    );
  } finally {
    for (const release of releases) release();
    await context.close();
  }
}

/**
 * Tabs that do not fit a phone's strip scroll sideways with no arrows, an end
 * with more fades out, and the tab on show is in view.
 */
async function scenarioTabStrip(sid) {
  const t = await openPage({ width: 390, height: 844 });
  const files = [
    "README.md",
    "notes/plan.md",
    "src/main.go",
    "docs/changelog.txt",
    "src/deep/nested/util.ts",
    "notes/release.md",
  ];
  await t.page.goto(
    `${RELAY}/#/s/${sid}/files?path=${encodeURIComponent(files[0])}`,
  );
  const win = t.page.getByTestId("files-view");
  await readPreview(win);
  await win.locator('[data-file-line="1"]').waitFor({ timeout: 15000 });
  for (const file of files.slice(1)) {
    await t.page.evaluate(
      (hash) => (location.hash = hash),
      `#/s/${sid}/files?path=${encodeURIComponent(file)}`,
    );
    await until(
      `the tab of ${file}`,
      async () =>
        (await win.getByRole("tab", { selected: true }).innerText()).trim() ===
        file.split("/").pop(),
    );
  }
  const strip = await win.evaluate((el) => {
    const s = el.querySelector(".files-tabs");
    const tab = el
      .querySelector(".files-tab.is-active")
      .getBoundingClientRect();
    const r = s.getBoundingClientRect();
    return {
      overflow: s.scrollWidth > s.clientWidth,
      fadeLeft: s.classList.contains("has-more-left"),
      arrows: el.querySelectorAll(".files-tabs-bar > button").length,
      activeInView: tab.left >= r.left - 1 && tab.right <= r.right + 1,
      pageScroll: document.documentElement.scrollWidth - window.innerWidth,
    };
  });
  check(
    "on a phone tabs that do not fit scroll sideways, no arrows, the tab on show in view",
    strip.overflow &&
      strip.fadeLeft &&
      strip.arrows === 0 &&
      strip.activeInView &&
      strip.pageScroll <= 0,
    JSON.stringify(strip),
  );
  await t.context.close();
}

/**
 * Many changed files: the diffs scroll, a file picked in the tree is scrolled
 * to without moving the window, and the row the scroll marks stays in the
 * tree's view. The files are written on the node for this scenario and taken
 * away after it.
 */
async function scenarioManyEdits(sid) {
  const made = [];
  for (const dir of ["api", "web", "store"]) {
    fs.mkdirSync(path.join(workspace, "pkg", dir), { recursive: true });
    for (let n = 1; n <= 8; n++) {
      const rel = `pkg/${dir}/helper${n}.go`;
      const body = Array.from(
        { length: 12 },
        (_, k) => `func helper${n}_${k}() int { return ${n * k} }`,
      ).join("\n");
      fs.writeFileSync(
        path.join(workspace, rel),
        `package ${dir}\n\n${body}\n`,
      );
      made.push(rel);
    }
  }
  const m = await openPage();
  // Every patch arrives late, so the pick below is made while the diffs above
  // and below the file are still loading: the file has to stay where the pick
  // put it as they land (a slow CI runner caught it short of its place).
  await m.page.route("**/changes/file**", async (route) => {
    await new Promise((r) => setTimeout(r, 400));
    await route.continue();
  });
  await m.page.goto(`${RELAY}/#/s/${sid}/changes`);
  const edits = m.page.getByTestId("edits-view");
  const target = "pkg/web/helper4.go";
  await edits
    .getByTestId(`edits-tree-file-${target}`)
    .waitFor({ timeout: 15000 });
  const loadingAtPick = await edits
    .locator(".dv-file-body .dv-note", { hasText: "Loading the diff" })
    .count();
  await edits.getByTestId(`edits-tree-file-${target}`).click();
  const place = () =>
    edits.evaluate((el, target) => {
      const scroller = el.querySelector(".dv-scroll").getBoundingClientRect();
      const section = el
        .querySelector(`[data-testid="dv-file-${target}"]`)
        .getBoundingClientRect();
      return {
        gap: Math.round(section.top - scroller.top),
        head: Math.round(
          el.querySelector(".files-header").getBoundingClientRect().top,
        ),
        overflow:
          el.querySelector(".dv-scroll").scrollHeight >
          el.querySelector(".dv-scroll").clientHeight,
        loading: [...el.querySelectorAll(".dv-file-body .dv-note")].filter(
          (n) => n.textContent.startsWith("Loading the diff"),
        ).length,
      };
    }, target);
  // Settled: every patch in, and the file where the pick put it.
  let jumped = await place();
  for (
    let i = 0;
    i < 60 && (jumped.loading > 0 || Math.abs(jumped.gap - 10) > 1);
    i++
  ) {
    await m.page.waitForTimeout(250);
    jumped = await place();
  }
  check(
    "with many files a pick made while the diffs load scrolls to the file and keeps it 10px under their top, the window still",
    // WebKit scrolls by whole pixels, so a card on a fractional offset lands a pixel off.
    loadingAtPick > 0 &&
      jumped.loading === 0 &&
      jumped.overflow &&
      Math.abs(jumped.gap - 10) <= 1 &&
      jumped.head === 15,
    JSON.stringify({ loadingAtPick, ...jumped }),
  );
  await edits
    .locator(".dv-scroll")
    .evaluate((el) => (el.scrollTop = el.scrollHeight));
  await m.page.waitForTimeout(400);
  const kept = await edits.evaluate((el) => {
    const tree = el
      .querySelector("[data-testid=edits-tree]")
      .getBoundingClientRect();
    const row = el
      .querySelector("[data-testid=edits-tree] .files-tree-row.is-active")
      ?.getBoundingClientRect();
    return row
      ? { inView: row.top >= tree.top - 1 && row.bottom <= tree.bottom + 1 }
      : { inView: false };
  });
  check(
    "the row the scroll marks stays in the tree's view",
    kept.inView,
    JSON.stringify(kept),
  );
  await m.context.close();
  for (const rel of made) fs.rmSync(path.join(workspace, rel));
  fs.rmSync(path.join(workspace, "pkg"), { recursive: true, force: true });
}

// -------------------------------------------------------------- System tab

/** A server's own status document, read with the token it asks for. */
async function statusOf(base, token = "") {
  const res = await fetch(`${base}/coddy/status`, {
    headers: token ? { Authorization: `Bearer ${token}` } : {},
  });
  const body = await res.json().catch(() => null);
  if (res.status !== 200 || body?.object !== "coddy.status") {
    throw new Error(
      `GET ${base}/coddy/status answered ${res.status}: ${JSON.stringify(body)}`,
    );
  }
  return body;
}

/** The words the tab uses for how the process was started. */
const STARTED_BY = {
  systemd: "systemd service",
  daemon: "background daemon",
  foreground: "foreground",
};

/**
 * The System tab as a reader sees it, once its first read has left a document
 * or a reason: the state of the summary and its text, the rows of the blocks by
 * their labels (each with its text, its code, its state word and its link), the
 * charts and the provider table, and the number on the rail's tab.
 */
async function readSystemTab(page) {
  await page.getByTestId("system-section").waitFor({ timeout: 20000 });
  await page.waitForFunction(
    () =>
      document
        .querySelector("[data-testid=system-summary]")
        ?.getAttribute("data-state") !== "pending",
    null,
    { timeout: 20000 },
  );
  return page.evaluate(() => {
    const text = (el) =>
      el ? el.textContent.replace(/[\s ]+/g, " ").trim() : "";
    const rows = (block) => {
      const out = {};
      for (const dt of document.querySelectorAll(
        `[data-testid=system-${block}] dt`,
      )) {
        const dd = dt.nextElementSibling;
        out[text(dt)] = {
          text: text(dd),
          code: text(dd?.querySelector(".system-code")),
          pill: text(dd?.querySelector(".system-pill")),
        };
      }
      return out;
    };
    const summary = document.querySelector("[data-testid=system-summary]");
    const blocks = ["installation", "subsystems", "disk", "activity"];
    return {
      state: summary.getAttribute("data-state"),
      summary: text(summary),
      stale: document
        .querySelector("[data-testid=system-section]")
        .classList.contains("is-stale"),
      headings: [...document.querySelectorAll(".system-block-title")].map(text),
      blocks: Object.fromEntries(
        blocks.map((id) => [
          id,
          text(document.querySelector(`[data-testid=system-${id}]`)),
        ]),
      ),
      installation: rows("installation"),
      subsystems: rows("subsystems"),
      activity: rows("activity"),
      charts: document.querySelector(".system-charts") !== null,
      providers: document.querySelector(".system-table") !== null,
      rail: text(document.querySelector("[data-testid=settings-tab-status]")),
      badge: text(
        document.querySelector(
          "[data-testid=settings-tab-status] .settings-nav-badge",
        ),
      ),
    };
  });
}

/**
 * What the tab shows that is not what the server's own document says, one
 * sentence each (none when the two agree): the version, the build, how the
 * process was started, its config file, the HTTP server's row with the address
 * it listens on (the value that tells one server from another), whether the
 * charts and the providers are there as the document's `metrics` says, the
 * number on the rail and the summary's count.
 */
function systemMismatches(tab, doc, port) {
  const bad = [];
  const want = (what, shown, expected) => {
    if (shown !== expected)
      bad.push(
        `${what}: the tab shows ${JSON.stringify(shown)}, the document says ${JSON.stringify(expected)}`,
      );
  };
  const inst = tab.installation;
  want("version", inst["Version"]?.code, doc.build.version);
  want(
    "build tags",
    inst["Built with"]?.text,
    (doc.build.tags ?? []).join(" · "),
  );
  want(
    "platform",
    inst["Platform"]?.text,
    `${doc.build.os}/${doc.build.arch} · ${doc.build.goVersion}`,
  );
  want(
    "started by",
    inst["Started by"]?.text,
    STARTED_BY[doc.process.startedBy] ?? doc.process.startedBy,
  );
  want("config file", inst["Config file"]?.code, doc.process.configFile);
  const http = doc.subsystems.find((x) => x.kind === "httpserver");
  const row = tab.subsystems["HTTP server"];
  want("HTTP server state", row?.pill, http?.state);
  want("HTTP server address", row?.code, http?.address);
  want("HTTP server port", row?.code?.split(":").pop(), String(port));
  want("charts", tab.charts, "metrics" in doc);
  want("provider table", tab.providers, "metrics" in doc);
  const n = doc.attention?.length ?? 0;
  want("rail badge", tab.badge, n > 0 ? String(n) : "");
  want(
    "summary",
    n === 0 ? tab.summary : tab.summary.slice(0, `${n} need`.length),
    // A clear page draws no summary.
    n === 0 ? "" : `${n} need`,
  );
  return bad;
}

/**
 * Every stand's status names its config file under that stand's own home: the
 * stand ran with HOME set to the folder that holds its config.yaml, so the
 * document says `~/config.yaml`, and no path of the scratch folder (the real
 * home of the person running the check would be one) is in it anywhere.
 */
async function scenarioStandHomes() {
  for (const [name, base, token] of [
    ["the node", NODE, NODE_TOKEN],
    ["the screenshot node", SHOTS_NODE, ""],
    ["the remote-environment page's server", REMOTE_PAGE, ""],
  ]) {
    const doc = await statusOf(base, token);
    check(
      `${name} names its config file under its own home`,
      doc.process.configFile === "~/config.yaml",
      JSON.stringify(doc.process),
    );
    check(
      `${name} puts no path of the scratch folder in its status`,
      !JSON.stringify(doc).includes(scratch),
      scratch,
    );
  }
}

/**
 * Settings -> System on the local server and on the node through the relay: the
 * same values the server's own /coddy/status holds, on screen.
 */
async function scenarioSystem() {
  const local = await openPage({ throughRelay: false });
  await local.page.goto(`${SHOTS_NODE}/#/settings/status`);
  const tab = await readSystemTab(local.page);
  const doc = await statusOf(SHOTS_NODE);
  check(
    "the System tab of the local server is the tab named System, with its four blocks",
    tab.rail.startsWith("System") &&
      JSON.stringify(tab.headings) ===
        JSON.stringify(["This installation", "Subsystems", "Disk", "Activity"]),
    JSON.stringify({ rail: tab.rail, headings: tab.headings }),
  );
  const bad = systemMismatches(tab, doc, SHOTS_NODE_PORT);
  check(
    "the System tab of the local server matches its /coddy/status",
    bad.length === 0,
    bad.join("; "),
  );
  check(
    "no page errors on the local System tab",
    local.errors.length === 0,
    local.errors.join(" | "),
  );
  await local.context.close();

  const relayed = await openPage();
  await relayed.page.goto(`${RELAY}/#/settings/status`);
  const through = await readSystemTab(relayed.page);
  const nodeDoc = await statusOf(NODE, NODE_TOKEN);
  const badNode = systemMismatches(through, nodeDoc, NODE_PORT);
  check(
    "the System tab of a node through the relay matches that node's /coddy/status",
    badNode.length === 0,
    badNode.join("; "),
  );
  check(
    "and it is the node's, not the screenshot node's: the address on screen is the node's own",
    through.subsystems["HTTP server"]?.code === `127.0.0.1:${NODE_PORT}` &&
      through.subsystems["HTTP server"]?.code !==
        tab.subsystems["HTTP server"]?.code,
    `${through.subsystems["HTTP server"]?.code} against ${tab.subsystems["HTTP server"]?.code}`,
  );
  check(
    "the status was read through the relay's mount",
    relayed.mountRequests.some((r) => r.startsWith("GET /coddy/status")),
    `${relayed.mountRequests.length} requests through the mount`,
  );
  check(
    "no page errors on the System tab through the relay",
    relayed.errors.length === 0,
    relayed.errors.join(" | "),
  );
  await relayed.context.close();
}

/**
 * A remote environment chosen in the switcher (an `httpserver.remotes` entry of
 * the page's own server, the node allowing that origin under `httpserver.cors`)
 * shows the remote's System tab: the address and the version on screen are the
 * node's and not the page server's. The node is given a restart pending (the
 * listen address in its config.yaml edited on disk, which the node reloads, and
 * put back afterwards) that the page server's own document does not have, so
 * the rail's number and the summary on screen can only be the node's.
 */
async function scenarioSystemRemote() {
  const file = path.join(nodeHome, "config.yaml");
  const before = fs.readFileSync(file, "utf8");
  const moved = before.replace(
    `\n  port: ${NODE_PORT}\n`,
    `\n  port: ${PORT_BASE + 40}\n`,
  );
  if (moved === before)
    throw new Error(`no listen port to move in ${file}:\n${before}`);
  fs.writeFileSync(file, moved);
  try {
    const nodeDoc = await until("the node's restart pending", async () => {
      const doc = await statusOf(NODE, NODE_TOKEN);
      return doc.restartRequired === true ? doc : null;
    });
    const pageDoc = await statusOf(REMOTE_PAGE);
    check(
      "the node has a restart pending that the page server has not",
      (nodeDoc.attention ?? []).length === 1 &&
        (pageDoc.attention ?? []).length === 0,
      JSON.stringify({ node: nodeDoc.attention, page: pageDoc.attention }),
    );
    const r = await openPage({ throughRelay: false, from: REMOTE_PAGE });
    await r.page.goto(`${REMOTE_PAGE}/`);
    await r.page.getByTestId("nav-environment").click();
    await r.page
      .getByTestId("env-remote")
      .filter({ hasText: REMOTE_NAME })
      .getByRole("menuitem")
      .first()
      .click();
    // Local to a remote reloads the page; waiting on the rail's own mark rides
    // over that.
    await r.page
      .locator("[data-testid=nav-environment][data-env=remote]")
      .waitFor({ timeout: 20000 });
    const env = await until("the remote stored as the environment", () =>
      r.page
        .evaluate(() => JSON.parse(localStorage.getItem("coddy_env") || "{}"))
        .catch(() => null),
    );
    check(
      "choosing the remote in the switcher stores it as the environment",
      env.mode === "remote" && env.baseUrl === NODE,
      JSON.stringify({ mode: env.mode, baseUrl: env.baseUrl }),
    );
    await r.page.evaluate(() => {
      location.hash = "#/settings/status";
    });
    const tab = await readSystemTab(r.page);
    const bad = systemMismatches(tab, nodeDoc, NODE_PORT);
    check(
      "the System tab of the remote environment matches the remote's /coddy/status",
      bad.length === 0,
      bad.join("; "),
    );
    const shown = tab.subsystems["HTTP server"]?.code;
    const own = pageDoc.subsystems.find(
      (x) => x.kind === "httpserver",
    )?.address;
    check(
      "and the HTTP server's address on screen is the remote's, not the page server's",
      !!shown && shown !== own && shown === `127.0.0.1:${NODE_PORT}`,
      `${shown} against the page server's ${own}`,
    );
    check(
      "the version on screen is the remote's version",
      tab.installation["Version"]?.code === nodeDoc.build.version,
      `${tab.installation["Version"]?.code} against ${nodeDoc.build.version}`,
    );
    check(
      "the rail's number and the summary are the remote's restart pending, not the page server's nothing",
      tab.badge === "1" &&
        tab.state === "problems" &&
        tab.summary.startsWith("1 needs attention") &&
        (tab.subsystems["HTTP server"]?.text ?? "").includes(
          `127.0.0.1:${PORT_BASE + 40}`,
        ),
      JSON.stringify({
        badge: tab.badge,
        summary: tab.summary,
        http: tab.subsystems["HTTP server"]?.text,
      }),
    );
    check(
      "no page errors on the remote environment's System tab",
      r.errors.length === 0,
      r.errors.join(" | "),
    );
    await r.context.close();
  } finally {
    // The node as it was: the restart pending goes with the address.
    fs.writeFileSync(file, before);
  }
  const back = await until("the restart pending to clear", async () => {
    const doc = await statusOf(NODE, NODE_TOKEN);
    return doc.restartRequired === undefined ? doc : null;
  });
  check(
    "putting the address back clears the restart pending",
    (back.attention ?? []).length === 0,
    JSON.stringify(back.attention),
  );
}

/**
 * The node stopped: a tab opened afterwards says the node is offline and when
 * it was last seen and draws no value; the tab that was open before keeps its
 * last values, greyed, and says it cannot refresh. The last scenario: the node
 * stays down.
 */
async function scenarioSystemOffline() {
  const open = await openPage();
  await open.page.goto(`${RELAY}/#/settings/status`);
  const before = await readSystemTab(open.page);
  check(
    "before the node stops, the tab through the relay holds its document",
    before.state !== "offline" &&
      !before.stale &&
      !!before.installation["Version"],
    JSON.stringify({ state: before.state, summary: before.summary }),
  );
  const exited = new Promise((resolve) => nodeProc.once("exit", resolve));
  nodeProc.kill("SIGTERM");
  await Promise.race([
    exited,
    new Promise((resolve) => setTimeout(resolve, 20000)),
  ]);
  const hop = await until(
    "the relay to answer for the stopped node",
    async () => {
      const res = await fetch(`${MOUNT}/coddy/status`, {
        headers: { Authorization: `Bearer ${RELAY_TOKEN}` },
      }).catch(() => null);
      if (!res || res.status === 200) return null;
      const body = await res.json().catch(() => null);
      return { status: res.status, error: body?.error };
    },
    30000,
  );
  check(
    "the relay names the stopped node and when it was last seen",
    hop.error?.node === "node" && typeof hop.error?.last_seen === "string",
    JSON.stringify(hop),
  );
  const down = await openPage();
  await down.page.goto(`${RELAY}/#/settings/status`);
  const off = await readSystemTab(down.page);
  check(
    "a tab opened with the node stopped says the node is offline and when it was last seen",
    off.state === "offline" &&
      off.summary.includes("node is offline.") &&
      /Last seen .+\./.test(off.summary),
    JSON.stringify({ state: off.state, summary: off.summary }),
  );
  check(
    "and draws no value of its own: every block says it is not available",
    Object.keys(off.installation).length === 0 &&
      Object.keys(off.subsystems).length === 0 &&
      Object.values(off.blocks).every((t) => t.includes("Not available")),
    JSON.stringify(off.blocks),
  );
  await down.context.close();
  // The tab that was open reads again every 15 s, and keeps what it had.
  const staleText = await until(
    "the open tab to say it cannot refresh",
    () =>
      open.page.evaluate(() => {
        const s = document.querySelector("[data-testid=system-summary]");
        return s?.getAttribute("data-state") === "stale" ? s.textContent : "";
      }),
    40000,
  );
  const kept = await readSystemTab(open.page);
  check(
    "the tab that was open keeps its last values, greyed, and says it is offline and cannot refresh",
    kept.stale &&
      staleText.includes("node is offline.") &&
      staleText.includes("Can't refresh. Showing the last values read.") &&
      kept.installation["Version"]?.text ===
        before.installation["Version"]?.text &&
      kept.subsystems["HTTP server"]?.code ===
        before.subsystems["HTTP server"]?.code,
    JSON.stringify({ stale: kept.stale, summary: staleText }),
  );
  check(
    "no page errors with the node stopped",
    open.errors.length === 0,
    open.errors.join(" | "),
  );
  await open.context.close();
}

/**
 * Runs a scenario that needs no chat, reporting it by name when it throws so
 * that the scenarios after it still run: the System tab's checks do not hide
 * behind a failure of the chat's.
 */
async function guarded(name, scenario) {
  try {
    await scenario();
  } catch (err) {
    check(
      `${name} finished`,
      false,
      err instanceof Error ? err.message : String(err),
    );
  }
}

try {
  await guarded("the stands' homes", scenarioStandHomes);
  await guarded("the System tab", scenarioSystem);
  await guarded("the System tab of a remote environment", scenarioSystemRemote);
  await scenarioDocsClose();
  const sid = await scenarioViews();
  for (const width of [390, 900]) await scenarioMobile(sid, width);
  await scenarioTouch(sid);
  await scenarioLongFile(sid);
  await scenarioFileEditing(sid);
  await scenarioFileCrud(sid);
  await scenarioTabStrip(sid);
  await scenarioManyEdits(sid);
  await scenarioCrossOrigin(sid);
  await scenarioWidths(sid);
  await scenarioRussianMenu(sid);
  await scenarioFormats(sid);
  // The edits are the folder's, not the chat's: once they are discarded, a
  // chat that writes nothing has none to show.
  await scenarioDiscard(sid);
  await scenarioNoEdits();
  await scenarioShots();
  await guarded("direct Remote session archives", () =>
    scenarioSessionArchive(false),
  );
  await guarded("mounted Swarm session archives", () =>
    scenarioSessionArchive(true),
  );
} catch (err) {
  check(
    "the run finished",
    false,
    err instanceof Error ? err.message : String(err),
  );
} finally {
  // The node stays down for it: nothing that needs the node can follow.
  await guarded("the System tab with the node stopped", scenarioSystemOffline);
  await browser.close();
  // A stand left for a look keeps its model, so a turn there still answers.
  if (!KEEP) {
    modelServer.closeAllConnections?.();
    modelServer.close();
  }
  if (KEEP) {
    console.log(
      `stand left running: node ${NODE} (token ${NODE_TOKEN}), relay ${RELAY} (token ${RELAY_TOKEN}), home ${scratch}`,
    );
    await new Promise(() => {});
  }
}

cleanup();
if (failures.length > 0) {
  console.error(
    `\n${failures.length} check(s) failed:\n- ${failures.join("\n- ")}`,
  );
  process.exit(1);
}
console.log("\nviews of a session: all checks passed");
process.exit(0);
