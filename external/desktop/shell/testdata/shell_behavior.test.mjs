import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import { webcrypto } from "node:crypto";

const shellSource = readFileSync(new URL("../shell.js", import.meta.url), "utf8");

class FakeClassList {
  constructor(owner) {
    this.owner = owner;
    this.values = new Set();
  }
  add(...names) {
    for (const name of names) this.values.add(name);
    this.owner.className = [...this.values].join(" ");
  }
  remove(...names) {
    for (const name of names) this.values.delete(name);
    this.owner.className = [...this.values].join(" ");
  }
  contains(name) {
    return this.values.has(name);
  }
}

class FakeStyle {
  constructor() {
    this.values = new Map();
    this.colorScheme = "";
  }
  setProperty(name, value) {
    this.values.set(name, String(value));
  }
  getPropertyValue(name) {
    return this.values.get(name) || "";
  }
  removeProperty(name) {
    this.values.delete(name);
  }
}

class FakeElement {
  constructor(tagName, ownerDocument) {
    this.tagName = tagName.toUpperCase();
    this.ownerDocument = ownerDocument;
    this.children = [];
    this.parentElement = null;
    this.dataset = {};
    this.attributes = new Map();
    this.listeners = new Map();
    this.style = new FakeStyle();
    this.classList = new FakeClassList(this);
    this.className = "";
    this.hidden = false;
    this.disabled = false;
    this.scrollLeft = 0;
    this.scrollWidth = 0;
    this.clientWidth = 1000;
    this.title = "";
    this.value = "";
    this._textContent = "";
  }
  set textContent(value) {
    this._textContent = String(value);
    this.children = [];
  }
  get textContent() {
    return this._textContent;
  }
  get childElementCount() {
    return this.children.length;
  }
  get firstElementChild() {
    return this.children[0] || null;
  }
  appendChild(child) {
    child.parentElement = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, reference) {
    child.remove();
    if (!reference) return this.appendChild(child);
    child.parentElement = this;
    this.children.splice(this.children.indexOf(reference), 0, child);
    return child;
  }
  remove() {
    if (!this.parentElement) return;
    this.parentElement.children = this.parentElement.children.filter((child) => child !== this);
    this.parentElement = null;
  }
  setAttribute(name, value) {
    this.attributes.set(name, String(value));
    if (name === "class") this.className = String(value);
  }
  getAttribute(name) {
    if (name === "class") return this.className || null;
    return this.attributes.has(name) ? this.attributes.get(name) : null;
  }
  hasAttribute(name) {
    return this.attributes.has(name);
  }
  removeAttribute(name) {
    this.attributes.delete(name);
  }
  addEventListener(type, listener) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(listener);
  }
  removeEventListener(type, listener) {
    this.listeners.get(type)?.delete(listener);
  }
  dispatch(type, event = {}) {
    event.type = type;
    event.currentTarget = this;
    if (!event.target) event.target = this;
    if (!event.preventDefault) event.preventDefault = () => { event.defaultPrevented = true; };
    for (const listener of [...(this.listeners.get(type) || [])]) listener.call(this, event);
  }
  matches(selector) {
    if (selector === ".files-edit-state.is-dirty") return this.classList.contains("files-edit-state") && this.classList.contains("is-dirty");
    if (selector === "[data-testid]") return this.hasAttribute("data-testid");
    if (selector === '[data-testid="nav-new-chat"]') {
      return this.getAttribute("data-testid") === "nav-new-chat";
    }
    if (selector === ".tab[aria-selected=\"true\"]") {
      return this.classList.contains("tab") && this.getAttribute("aria-selected") === "true";
    }
    if (selector.startsWith(".")) return this.classList.contains(selector.slice(1));
    if (selector.startsWith("#")) return this.getAttribute("id") === selector.slice(1);
    if (selector === "a[href]") return this.tagName === "A" && this.getAttribute("href") !== null;
    return this.tagName === selector.toUpperCase();
  }
  closest(selector) {
    for (let node = this; node; node = node.parentElement) {
      if (node.matches(selector)) return node;
    }
    return null;
  }
  querySelectorAll(selector) {
    const found = [];
    const visit = (node) => {
      for (const child of node.children) {
        if (child.matches(selector)) found.push(child);
        visit(child);
      }
    };
    visit(this);
    return found;
  }
  querySelector(selector) {
    if (selector === '[data-testid="composer-workspace-chip"]') selector = "[data-testid]";
    return this.querySelectorAll(selector)[0] || null;
  }
  getBoundingClientRect() {
    return { left: 0, right: 100, top: 0, bottom: 30, width: 100, height: 30 };
  }
  cloneNode() {
    const clone = this.ownerDocument.createElement(this.tagName);
    clone.className = this.className;
    clone.style.visibility = this.style.visibility;
    return clone;
  }
  scrollIntoView() {}
  scrollBy() {}
  setPointerCapture() {}
  releasePointerCapture() {}
  focus() {}
}

class FakeDocument extends FakeElement {
  constructor() {
    super("#document", null);
    this.ownerDocument = this;
    this.baseURI = "http://desktop.test/";
    this.documentElement = new FakeElement("html", this);
    this.body = new FakeElement("body", this);
    this.documentElement.appendChild(this.body);
    this.appendChild(this.documentElement);
    this.cookie = "";
    this.visibilityState = "visible";
    this.ids = new Map();
    const root = this.createElement("div");
    root.setAttribute("id", "root");
    this.body.appendChild(root);
  }
  createElement(tagName) {
    if (tagName === "iframe") return new FakeFrame(tagName, this);
    return new FakeElement(tagName, this);
  }
  createTextNode(text) {
    const node = new FakeElement("#text", this);
    node.textContent = text;
    return node;
  }
  getElementById(id) {
    return this.ids.get(id) || this.documentElement.querySelector("#" + id);
  }
}

class FakeFrame extends FakeElement {
  constructor(tagName, ownerDocument) {
    super(tagName, ownerDocument);
    this.srcHistory = [];
    this.postedMessages = [];
    this._src = "";
    this.resetDocument();
  }
  resetDocument() {
    this.contentDocument = new FakeDocument();
    const location = new URL(this._src || "about:blank", "http://desktop.test/");
    this.contentWindow = {
      location,
      addEventListener: (type, listener) => {
        if (!this.windowListeners) this.windowListeners = new Map();
        if (!this.windowListeners.has(type)) this.windowListeners.set(type, new Set());
        this.windowListeners.get(type).add(listener);
      },
      getComputedStyle: () => ({ getPropertyValue: () => "" }),
      MutationObserver: class {
        constructor(callback) { this.callback = callback; }
        observe() {}
      },
      focus() {},
      postMessage: (message, origin) => this.postedMessages.push({ message, origin }),
      fetch: (...args) => this.ownerDocument.defaultFetch(...args),
    };
  }
  set src(value) {
    this._src = value;
    this.srcHistory.push(value);
    this.resetDocument();
  }
  get src() {
    return this._src;
  }
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

function response(body = {}) {
  return { ok: true, json: async () => body, text: async () => "" };
}

function makeShell({ storedTabs, windowFetch, popup, channels, local = new Map(), session = new Map() } = {}) {
  const document = new FakeDocument();
  const ids = [
    "coddy-desktop-tabs", "menu-btn", "strip", "coddy-desktop-frames", "new-tab", "drag", "menu",
    "window-btns", "scroll-btns", "scroll-left", "scroll-right", "resize-edges",
    "win-min", "win-max", "win-close", "reload-tab", "copy-page-link", "page-actions", "copy-status",
  ];
  for (const id of ids) {
    const element = document.createElement(id === "coddy-desktop-frames" ? "main" : "div");
    element.setAttribute("id", id);
    document.ids.set(id, element);
    document.body.appendChild(element);
  }
  document.ids.get("menu").hidden = true;
  document.ids.get("window-btns").hidden = true;
  document.ids.get("scroll-btns").hidden = true;
  document.ids.get("resize-edges").hidden = true;
  for (const direction of ["n", "s", "w", "e", "nw", "ne", "sw", "se"]) {
    const edge = document.createElement("div");
    edge.dataset.direction = direction;
    document.ids.get("resize-edges").appendChild(edge);
  }

  const raf = new Map();
  const timers = new Map();
  let nextId = 1;
  if (storedTabs) local.set("coddy.desktop.tabs.v1", JSON.stringify(storedTabs));
  const storage = (map) => ({
    getItem: (key) => map.get(key) || null,
    setItem: (key, value) => map.set(key, value),
    removeItem: (key) => map.delete(key),
  });
  const defaultFetch = async (input, init = {}) => {
    const url = new URL(typeof input === "string" ? input : input.url, "http://desktop.test/");
    if (url.pathname === "/desktop/keys") return new Promise(() => {});
    if (url.pathname === "/desktop/window" && (!init.method || init.method === "GET")) {
      return response({ supported: true });
    }
    if (url.pathname === "/coddy/sessions") return response({ sessions: [] });
    if (url.pathname === "/desktop/menu") return response({ items: [
      { kind: "action", id: "new-chat", label: "New chat" },
      { kind: "switch", id: "framed", label: "Show the system frame" },
    ] });
    return response({});
  };
  const fetch = windowFetch || defaultFetch;
  document.defaultFetch = fetch;
  const window = popup || new FakeElement("window", document);
  window.document = document;
  document.title = "Coddy";
  window.history ||= { state: null, replaceState(value) { this.state = value; } };
  window.location ||= new URL("http://desktop.test/desktop/");
  window.close = () => { window.closed = true; };
  window.screenX = popup ? 1200 : 0;
  window.screenY = 0;
  window.innerWidth = 1000;
  window.innerHeight = 800;
  window.outerWidth = 1000;
  window.outerHeight = 800;
  const context = vm.createContext({
    console,
    crypto: webcrypto,
    BroadcastChannel: channels || class {
      constructor(name) { if (name === "coddy.desktop.strips") window.stripChannel = this; }
      postMessage() {}
    },
    getComputedStyle: () => ({ columnGap: "2px" }),
    document,
    window,
    location: window.location,
    screen: { availWidth: 1920, availHeight: 1080 },
    localStorage: storage(local),
    sessionStorage: storage(session),
    fetch,
    Element: FakeElement,
    URL,
    AbortController,
    DOMException,
    encodeURIComponent,
    decodeURIComponent,
    requestAnimationFrame: (callback) => {
      const id = nextId++;
      raf.set(id, callback);
      return id;
    },
    cancelAnimationFrame: (id) => raf.delete(id),
    setTimeout: (callback) => {
      const id = nextId++;
      timers.set(id, callback);
      return id;
    },
    clearTimeout: (id) => timers.delete(id),
    setInterval: () => nextId++,
  });
  context.globalThis = context;
  const expose = `
    globalThis.__shellTest = {
      openNewChatTab,
      setSetting,
      resizeWindowFrom,
      syncFrameSessions,
      syncTheme,
      refreshSessions,
      labelOf,
      stateOf,
      locallyBusy,
      frameOf,
      tabs: () => tabs,
      frameLoadAttempts,
      frameLoadTimers,
    };
  `;
  const at = shellSource.lastIndexOf("\n})();");
  const instrumented = shellSource.slice(0, at) + expose + shellSource.slice(at);
  vm.runInContext(instrumented, context, { filename: "shell.js" });
  return {
    context,
    local, session, timers,
    document,
    api: context.__shellTest,
    flushFrame: () => {
      const callbacks = [...raf.values()];
      raf.clear();
      for (const callback of callbacks) callback();
    },
    fireTimer: (id) => {
      const callback = timers.get(id);
      timers.delete(id);
      if (callback) callback();
    },
    settle: async () => {
      for (let i = 0; i < 12; i++) await Promise.resolve();
    },
  };
}

function pointer(edge, x, y) {
  return { button: 0, screenX: x, screenY: y, currentTarget: edge, pointerId: 1, preventDefault() {} };
}

test("resize requests stay ordered and move-end waits for the last resize", async () => {
  const actions = [];
  const resizes = [];
  const shell = makeShell({
    windowFetch: async (input, init = {}) => {
      const url = new URL(typeof input === "string" ? input : input.url, "http://desktop.test/");
      if (url.pathname === "/desktop/keys") return new Promise(() => {});
      if (url.pathname === "/desktop/window" && init.method === "POST") {
        const body = JSON.parse(init.body);
        actions.push(body.action + (body.action === "resize-by" ? ":" + body.x : ""));
        if (body.action === "resize-by") {
          const gate = deferred();
          resizes.push(gate);
          await gate.promise;
        }
        return response();
      }
      if (url.pathname === "/desktop/window") return response({ supported: true });
      if (url.pathname === "/coddy/sessions") return response({ sessions: [] });
      if (url.pathname === "/desktop/menu") return response({ items: [] });
      return response({});
    },
  });
  await shell.settle();
  const edge = shell.document.ids.get("resize-edges").children[7];
  shell.api.resizeWindowFrom(pointer(edge, 100, 100));
  await shell.settle();
  edge.dispatch("pointermove", pointer(edge, 110, 100));
  shell.flushFrame();
  assert.deepEqual(actions, ["resize-begin", "resize-by:10"]);
  edge.dispatch("pointermove", pointer(edge, 120, 100));
  shell.flushFrame();
  assert.deepEqual(actions, ["resize-begin", "resize-by:10"], "a second resize overtook the first");
  edge.dispatch("pointerup", pointer(edge, 120, 100));
  await shell.settle();
  assert.equal(actions.includes("move-end"), false, "the gesture ended before its resize answered");
  resizes[0].resolve();
  await shell.settle();
  shell.flushFrame();
  assert.deepEqual(actions, ["resize-begin", "resize-by:10", "resize-by:20"]);
  resizes[1].resolve();
  await shell.settle();
  assert.deepEqual(actions, ["resize-begin", "resize-by:10", "resize-by:20", "move-end"]);
});

test("an iframe load without a mounted SPA keeps the recovery watchdog armed", async () => {
  const shell = makeShell();
  const uid = shell.api.tabs()[0].uid;
  const frame = shell.api.frameOf.get(uid);
  assert.equal(frame.contentDocument.getElementById("root").childElementCount, 0);
  frame.dispatch("load");
  const timer = shell.api.frameLoadTimers.get(uid);
  assert.equal(typeof timer, "number", "the empty SPA shell cancelled its recovery timer");
  const before = frame.srcHistory.length;
  shell.fireTimer(timer);
  assert.equal(frame.srcHistory.length, before + 1, "the watchdog did not retry the empty SPA");
  assert.equal(shell.api.frameLoadAttempts.get(uid), 1);
  frame.contentDocument.getElementById("root").appendChild(frame.contentDocument.createElement("div"));
  frame.dispatch("load");
  assert.equal(shell.api.frameLoadAttempts.get(uid), 0);
  assert.equal(shell.api.frameLoadTimers.has(uid), false, "a mounted SPA left its retry timer running");
});

test("a frame loaded before React mounts still installs link handlers and keeps the mounted draft", () => {
  const shell = makeShell();
  const uid = shell.api.tabs()[0].uid;
  const frame = shell.api.frameOf.get(uid);
  frame.dispatch("load");
  assert.equal(frame.contentDocument.listeners.get("auxclick")?.size, 1, "middle-click handling was not installed");
  const timer = shell.api.frameLoadTimers.get(uid);
  const composer = frame.contentDocument.createElement("textarea");
  composer.value = "keep my draft";
  frame.contentDocument.getElementById("root").appendChild(composer);
  const before = frame.srcHistory.length;
  shell.fireTimer(timer);
  assert.equal(frame.srcHistory.length, before, "the watchdog reloaded a mounted SPA");
  assert.equal(composer.value, "keep my draft");
});

test("a late workspace answer does not replace a ready tab or its draft", async () => {
  const workspace = deferred();
  const shell = makeShell({
    storedTabs: [{ uid: "source", session: "sess_source", route: "#/s/sess_source", workspace: "/fallback" }],
    windowFetch: async (input, init = {}) => {
      const url = new URL(typeof input === "string" ? input : input.url, "http://desktop.test/");
      if (url.pathname === "/desktop/keys") return new Promise(() => {});
      if (url.pathname === "/coddy/workspace/context") {
        await workspace.promise;
        return response({ path: "/resolved" });
      }
      if (url.pathname === "/desktop/window") return response({ supported: true });
      if (url.pathname === "/coddy/sessions") return response({ sessions: [] });
      if (url.pathname === "/desktop/menu") return response({ items: [] });
      return response({});
    },
  });
  const source = shell.api.frameOf.get("source");
  source.contentWindow.location.hash = "#/s/sess_source";
  source.contentWindow.__coddyFetchShimmed = true;
  source.contentDocument.getElementById("root").appendChild(source.contentDocument.createElement("div"));
  shell.api.openNewChatTab("#/");
  const tab = shell.api.tabs().at(-1);
  const frame = shell.api.frameOf.get(tab.uid);
  const readyDocument = frame.contentDocument;
  const composer = readyDocument.createElement("textarea");
  composer.value = "a draft that must survive";
  readyDocument.getElementById("root").appendChild(composer);
  const srcBefore = frame.src;
  workspace.resolve();
  await shell.settle();
  assert.equal(frame.src, srcBefore, "the late answer reloaded the tab");
  assert.equal(frame.contentDocument, readyDocument, "the ready document was replaced");
  assert.equal(frame.contentDocument.querySelector("textarea").value, "a draft that must survive");
});

function workspaceHandoffScenario() {
  const workspace = deferred();
  const shell = makeShell({
    storedTabs: [{ uid: "source", session: "sess_source", route: "#/s/sess_source", workspace: "/fallback" }],
    windowFetch: async (input, init = {}) => {
      const url = new URL(typeof input === "string" ? input : input.url, "http://desktop.test/");
      if (url.pathname === "/desktop/keys") return new Promise(() => {});
      if (url.pathname === "/coddy/workspace/context") {
        await workspace.promise;
        return response({ path: "/resolved" });
      }
      if (url.pathname === "/desktop/window") return response({ supported: true });
      if (url.pathname === "/coddy/sessions") return response({ sessions: [] });
      if (url.pathname === "/desktop/menu") return response({ items: [] });
      return response({});
    },
  });
  const source = shell.api.frameOf.get("source");
  source.contentWindow.location.hash = "#/s/sess_source";
  source.contentDocument.querySelector = (selector) => selector === '[data-testid="composer-workspace-chip"]'
    ? { getAttribute: () => "/fallback" } : null;
  source.contentWindow.__coddyFetchShimmed = true;
  source.contentDocument.getElementById("root").appendChild(source.contentDocument.createElement("div"));
  shell.api.openNewChatTab("#/");
  const tab = shell.api.tabs().at(-1);
  const frame = shell.api.frameOf.get(tab.uid);
  frame.contentDocument.getElementById("root").appendChild(frame.contentDocument.createElement("div"));
  return { shell, workspace, tab, frame };
}

function postFromFrame(shell, frame, data, origin = "http://desktop.test") {
  shell.context.window.dispatch("message", {
    origin,
    source: frame.contentWindow,
    data: { channel: "coddy.desktop", ...data },
  });
}

test("workspace handoff delivers the resolved folder to a ready frame without reloading it", async () => {
  const { shell, workspace, tab, frame } = workspaceHandoffScenario();
  const url = new URL(frame.src, "http://desktop.test/");
  assert.equal(url.searchParams.get("desktop_workspace_pending"), "1");
  assert.equal(url.searchParams.get("desktop_workspace"), "/fallback");
  const before = frame.src;
  postFromFrame(shell, frame, { type: "workspace-ready" });
  assert.equal(frame.postedMessages.length, 0, "the fallback was reported before resolution");
  workspace.resolve();
  await shell.settle();
  assert.equal(frame.src, before, "the resolved folder reloaded the mounted SPA");
  assert.equal(tab.workspace, "/resolved");
  assert.equal(frame.postedMessages[0].message.type, "workspace-resolved");
  assert.equal(frame.postedMessages[0].message.path, "/resolved");
  assert.equal(frame.postedMessages[0].origin, "http://desktop.test");
  postFromFrame(shell, frame, { type: "workspace-ready" });
  assert.equal(frame.postedMessages.length, 2, "a late ready request was not answered");
  postFromFrame(shell, frame, { type: "workspace-ready" }, "http://untrusted.test");
  assert.equal(frame.postedMessages.length, 2, "an unrelated origin reached the handoff");
});

test("workspace handoff keeps an explicit choice even when it equals the fallback", async () => {
  const { shell, workspace, tab, frame } = workspaceHandoffScenario();
  postFromFrame(shell, frame, { type: "workspace", path: "/fallback", manual: true });
  workspace.resolve();
  await shell.settle();
  assert.equal(tab.workspace, "/fallback", "the delayed source replaced the manual choice");
  assert.equal(frame.postedMessages[0].message.path, "/fallback");
});

function desktopFetchWithSessions(sessions) {
  return async (input, init = {}) => {
    const url = new URL(typeof input === "string" ? input : input.url, "http://desktop.test/");
    if (url.pathname === "/desktop/keys") return new Promise(() => {});
    if (url.pathname === "/desktop/window") return response({ supported: true });
    if (url.pathname === "/coddy/sessions") return response({ sessions });
    if (url.pathname === "/desktop/menu") return response({ items: [] });
    return response({});
  };
}

let nextFrameScope = 1;
function mountSessionFetch(frame, fetch, scope) {
  frame.contentWindow.__coddyFetchShimmed = true;
  frame.contentWindow.fetch = fetch;
  const initial = scope || `frame-scope-${nextFrameScope++}`;
  frame.contentWindow.__coddySessionScope = typeof initial === "function" ? initial : () => initial;
}

test("an unlisted subagent tab follows its frame's conversation title", async () => {
  const shell = makeShell({
    storedTabs: [{ uid: "child", session: "sess_child", route: "#/s/sess_child", workspace: "" }],
    windowFetch: desktopFetchWithSessions([]),
  });
  await shell.settle();
  const tab = shell.api.tabs()[0];
  const frame = shell.api.frameOf.get(tab.uid);
  mountSessionFetch(frame, async () => response({ sessions: [] }));
  frame.contentDocument.documentElement.dataset.coddyDesktopSession = "sess_child";
  frame.contentDocument.documentElement.dataset.coddyDesktopTitle = "Final cross-review feature diff";
  shell.api.syncFrameSessions();
  assert.equal(shell.api.labelOf(tab), "Final cross-review feature diff");
  frame.contentDocument.documentElement.dataset.coddyDesktopTitle = "Updated review";
  shell.api.syncFrameSessions();
  assert.equal(shell.api.labelOf(tab), "Updated review");
  assert.equal(shell.document.ids.get("strip").children[0].title, "Updated review (Ctrl+1)");
  mountSessionFetch(frame, async () => response({ sessions: [{ id: "sess_child", title: "Stale history title" }] }));
  await shell.api.refreshSessions();
  assert.equal(shell.api.labelOf(tab), "Updated review", "the loaded header must win over History");
  frame.contentDocument.documentElement.dataset.coddyDesktopTitle = "";
  assert.equal(shell.api.labelOf(tab), "Stale history title", "an unnamed loading frame must use History");
  frame.contentDocument.documentElement.dataset.coddyDesktopTitle = "Updated review";
  frame.contentWindow.location.hash = "#/s/sess_other";
  shell.api.syncFrameSessions();
  assert.equal(shell.api.labelOf(tab), "Chat", "the previous session title leaked");
});

test("leaving a chat for a route without a hash clears its old title", async () => {
  const shell = makeShell({
    storedTabs: [{ uid: "tab", session: "sess_old", route: "#/s/sess_old", workspace: "" }],
    windowFetch: desktopFetchWithSessions([]),
  });
  await shell.settle();
  const tab = shell.api.tabs()[0];
  const frame = shell.api.frameOf.get(tab.uid);
  mountSessionFetch(frame, async () => response({ sessions: [{ id: "sess_old", title: "Old chat" }] }));
  await shell.api.refreshSessions();
  assert.equal(shell.api.labelOf(tab), "Old chat");

  // The SPA's new-chat action removes the hash with history.replaceState.
  frame.contentWindow.location.hash = "";
  assert.equal(shell.api.syncFrameSessions(), true);
  assert.equal(tab.session, "");
  assert.equal(tab.route, "#/");
  assert.equal(shell.api.labelOf(tab), "New chat");
});

test("tabs with the same session id read their own iframe environment", async () => {
  const localRow = { id: "sess_same", title: "Local chat", turnActive: true };
  const remoteRow = { id: "sess_same", title: "Remote chat", questionPending: true };
  const remoteErrorRow = { id: "sess_same", title: "Remote error", lastErrorSeq: 7, lastReadSeq: 3 };
  const localCalls = [];
  const remoteCalls = [];
  const remoteErrorCalls = [];
  const shell = makeShell({
    storedTabs: [
      { uid: "local", session: "sess_same", route: "#/s/sess_same", workspace: "" },
      { uid: "remote", session: "sess_same", route: "#/s/sess_same", workspace: "" },
      { uid: "remote-error", session: "sess_same", route: "#/s/sess_same", workspace: "" },
    ],
    windowFetch: desktopFetchWithSessions([localRow]),
  });
  await shell.settle();
  // A shared storage value belongs to whichever frame wrote it last. It must
  // not decide where another frame's cached environment sends its requests.
  shell.context.localStorage.setItem("coddy_env", JSON.stringify({ mode: "remote", baseUrl: "https://wrong.example" }));
  mountSessionFetch(shell.api.frameOf.get("local"), async (input) => {
    localCalls.push(String(input));
    return response({ sessions: [localRow] });
  });
  mountSessionFetch(shell.api.frameOf.get("remote"), async (input, init = {}) => {
    remoteCalls.push({ input: String(input), authorization: init.headers?.Authorization || "" });
    return response({ sessions: [remoteRow] });
  });
  mountSessionFetch(shell.api.frameOf.get("remote-error"), async () => {
    remoteErrorCalls.push(1);
    return response({ sessions: [remoteErrorRow] });
  });
  await shell.api.refreshSessions();
  const [local, remote, remoteError] = shell.api.tabs();
  assert.equal(shell.api.labelOf(local), "Local chat");
  assert.equal(shell.api.labelOf(remote), "Remote chat");
  assert.equal(shell.api.stateOf(local), "busy");
  assert.equal(shell.api.stateOf(remote), "question");
  assert.equal(shell.api.labelOf(remoteError), "Remote error");
  assert.equal(shell.api.stateOf(remoteError), "error");
  assert.equal(remoteCalls.length, 1, "the remote iframe's authenticated fetch was not used");
  assert.match(remoteCalls[0].input, /^\/coddy\/sessions\?/);
  assert.equal(remoteCalls[0].authorization, "", "the shell supplied a credential instead of using the iframe shim");
  assert.equal(localCalls.length, 1);
  assert.equal(remoteErrorCalls.length, 1);
});

test("an unknown iframe environment and a failed read preserve state and local busy", async () => {
  const localRow = { id: "sess_same", title: "Wrong local chat", turnActive: false };
  const shell = makeShell({
    storedTabs: [
      { uid: "unknown", session: "sess_same", route: "#/s/sess_same", workspace: "" },
      { uid: "remote", session: "sess_same", route: "#/s/sess_same", workspace: "" },
    ],
    windowFetch: desktopFetchWithSessions([localRow]),
  });
  await shell.settle();
  const unknown = shell.api.tabs()[0];
  const remote = shell.api.tabs()[1];
  shell.api.locallyBusy.set("unknown", Date.now() - 5000);
  shell.api.locallyBusy.set("remote", Date.now() - 5000);
  let fail = false;
  let calls = 0;
  mountSessionFetch(shell.api.frameOf.get("remote"), async () => {
    calls++;
    if (fail) throw new Error("remote temporarily unavailable");
    return response({ sessions: [{ id: "sess_same", title: "Remote chat", turnActive: true }] });
  });
  await shell.api.refreshSessions();
  assert.equal(shell.api.labelOf(unknown), "Chat", "an unshimmed frame borrowed the local session");
  assert.equal(shell.api.stateOf(unknown), "busy", "an unknown environment expired local busy");
  assert.equal(shell.api.labelOf(remote), "Remote chat");
  fail = true;
  await shell.api.refreshSessions();
  assert.equal(shell.api.labelOf(remote), "Remote chat", "a failed read discarded the last good title");
  assert.equal(shell.api.stateOf(remote), "busy", "a failed read discarded the last good activity");
  assert.equal(shell.api.locallyBusy.has("remote"), true, "a failed read expired local busy");
  assert.equal(calls, 2);
});

test("overlapping refreshes share the request already in flight for a scope", async () => {
  const shell = makeShell({
    storedTabs: [{ uid: "remote", session: "sess_same", route: "#/s/sess_same", workspace: "" }],
    windowFetch: desktopFetchWithSessions([]),
  });
  await shell.settle();
  const gate = deferred();
  let calls = 0;
  mountSessionFetch(shell.api.frameOf.get("remote"), async () => {
    calls++;
    await gate.promise;
    return response({ sessions: [{ id: "sess_same", title: "Remote chat", turnActive: true }] });
  });
  const first = shell.api.refreshSessions();
  const second = shell.api.refreshSessions();
  gate.resolve();
  await Promise.all([first, second]);
  assert.equal(calls, 1, "overlapping polls started duplicate requests");
});

test("many tabs of one environment and credential scope share one poll", async () => {
  const storedTabs = Array.from({ length: 10 }, (_, index) => ({
    uid: `tab-${index}`,
    session: `sess_${index}`,
    route: `#/s/sess_${index}`,
    workspace: "",
  }));
  const sessions = Array.from({ length: 300 }, (_, index) => ({
    id: `sess_${index}`,
    title: `Chat ${index}`,
    turnActive: index % 2 === 0,
  }));
  const shell = makeShell({ storedTabs, windowFetch: desktopFetchWithSessions([]) });
  await shell.settle();
  let calls = 0;
  for (const tab of shell.api.tabs()) {
    mountSessionFetch(shell.api.frameOf.get(tab.uid), async () => {
      calls++;
      return response({ sessions });
    }, "shared-address-and-token-fingerprint");
  }
  await shell.api.refreshSessions();
  assert.equal(calls, 1, "one scope issued one request per tab");
  for (const tab of shell.api.tabs()) {
    assert.equal(shell.api.labelOf(tab), `Chat ${tab.session.slice(5)}`);
  }
  await shell.api.refreshSessions();
  assert.equal(calls, 2, "the next cycle did not reuse the whole response instead of polling once");
});

test("a scope change during a request rejects the old environment's answer", async () => {
  const shell = makeShell({
    storedTabs: [{ uid: "tab", session: "sess_same", route: "#/s/sess_same", workspace: "" }],
    windowFetch: desktopFetchWithSessions([]),
  });
  await shell.settle();
  const frame = shell.api.frameOf.get("tab");
  const oldAnswer = deferred();
  let scope = "scope-a";
  let oldCalls = 0;
  mountSessionFetch(frame, async () => {
    oldCalls++;
    if (oldCalls === 1) return response({ sessions: [{ id: "sess_same", title: "Old A" }] });
    await oldAnswer.promise;
    return response({ sessions: [{ id: "sess_same", title: "Stale A" }] });
  }, () => scope);
  await shell.api.refreshSessions();
  assert.equal(shell.api.labelOf(shell.api.tabs()[0]), "Old A");
  const oldPoll = shell.api.refreshSessions();
  scope = "scope-b";
  mountSessionFetch(frame, async () => response({ sessions: [{ id: "sess_same", title: "New B" }] }), () => scope);
  const newPoll = shell.api.refreshSessions();
  oldAnswer.resolve();
  await Promise.all([oldPoll, newPoll]);
  assert.equal(shell.api.labelOf(shell.api.tabs()[0]), "New B", "the old scope overwrote the new environment");
});

test("a failed old scope does not undo a successful poll of the new scope", async () => {
  const shell = makeShell({
    storedTabs: [{ uid: "tab", session: "sess_same", route: "#/s/sess_same", workspace: "" }],
    windowFetch: desktopFetchWithSessions([]),
  });
  await shell.settle();
  const frame = shell.api.frameOf.get("tab");
  const oldAnswer = deferred();
  let scope = "scope-a";
  mountSessionFetch(frame, async () => {
    await oldAnswer.promise;
    throw new Error("old scope unavailable");
  }, () => scope);
  shell.api.locallyBusy.set("tab", Date.now() - 5000);
  const oldPoll = shell.api.refreshSessions();
  scope = "scope-b";
  mountSessionFetch(frame, async () => response({ sessions: [{ id: "sess_same", title: "New B", turnActive: true }] }), () => scope);
  const newPoll = shell.api.refreshSessions();
  oldAnswer.resolve();
  await Promise.all([oldPoll, newPoll]);
  assert.equal(shell.api.labelOf(shell.api.tabs()[0]), "New B");
  assert.equal(shell.api.stateOf(shell.api.tabs()[0]), "busy");
  assert.equal(shell.api.locallyBusy.has("tab"), true);
});


test("bar padding and empty strip drag, interactive controls do not", async () => {
  for (const system of [false, true]) for (const targetName of ["coddy-desktop-tabs", "strip", "drag", "tab", "new-tab", "menu-btn", "reload-tab", "copy-page-link"]) {
    const actions = [];
    const shell = makeShell({windowFetch:async (url, init={}) => {
      if (url === "/desktop/keys") return new Promise(()=>{});
      if (url === "/desktop/window" && init.method === "POST") actions.push(JSON.parse(init.body).action);
      return response(url === "/desktop/window" ? {supported:true,...(system ? {frame:"system",left_inset:83} : {})} : {});
    }});
    await shell.settle();
    const header=shell.document.ids.get("coddy-desktop-tabs");
    const target=targetName === "tab" ? shell.document.ids.get("strip").children[0] : shell.document.ids.get(targetName);
    const zone=["strip","drag"].includes(targetName) ? target : header;
    const down=pointer(zone,100,100); down.target=target;
    zone.dispatch("pointerdown",down);
    zone.dispatch("pointermove",pointer(zone,120,110));
    await shell.settle(); shell.flushFrame(); await shell.settle();
    zone.dispatch("pointerup",pointer(zone,120,110));
    await shell.settle();
    const expected=["strip","drag"].includes(targetName) || (system && targetName === "coddy-desktop-tabs");
    assert.equal(actions.includes("move-begin"),expected,`drag start for ${targetName}`);
    assert.equal(actions.includes("move-by"),expected,`drag movement for ${targetName}`);
  }
});

test("system chrome uses its measured inset and no custom controls", async () => {
  const shell=makeShell({windowFetch:async (url) => {
    if(url === "/desktop/keys") return new Promise(()=>{});
    return response(url === "/desktop/window" ? {supported:true,frame:"system",left_inset:83} : {});
  }});
  await shell.settle();
  assert.equal(shell.document.documentElement.dataset.frame,"system");
  assert.equal(shell.document.documentElement.style.getPropertyValue("--window-left-inset"),"83px");
  assert.equal(shell.document.ids.get("window-btns").hidden,true);
  assert.equal(shell.document.ids.get("resize-edges").hidden,true);
});


test("system frame started framed retains measured room when unified again", async () => {
 let framed=true;
 const shell=makeShell({windowFetch:async (url,init={})=>{
  if(url === "/desktop/keys") return new Promise(()=>{});
  if(url === "/desktop/window") return response({supported:true,frame:"system",left_inset:83});
  if(url === "/desktop/settings") {if(init.method === "POST") framed=JSON.parse(init.body).framed; return response({framed})}
  return response({});
 }});
 await shell.settle();
 assert.equal(shell.document.documentElement.dataset.framed,"true");
 await shell.api.setSetting("framed",false);
 assert.equal(shell.document.documentElement.dataset.framed,"false");
 assert.equal(shell.document.documentElement.style.getPropertyValue("--window-left-inset"),"83px");
});


test("controls without system chrome leave the original root DOM unchanged", async () => {
 for (const supported of [false,true]) {
  const shell=makeShell({windowFetch:async (url)=>{
   if(url === "/desktop/keys") return new Promise(()=>{});
   return response(url === "/desktop/window" ? {supported} : {});
  }});
  await shell.settle();
  const root=shell.document.documentElement;
  assert.equal(Object.hasOwn(root.dataset,"frame"),false);
  assert.equal(Object.hasOwn(root.dataset,"framed"),false);
  assert.equal(root.style.getPropertyValue("--window-left-inset"),"");
 }
});


test("a short movement on a tab still selects it during a session refresh", async () => {
  const shell = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }] });
  await shell.settle();
  const strip = shell.document.ids.get("strip");
  const tab = strip.children[1];
  const press = { ...pointer(tab, 50, 15), clientX: 50, clientY: 15 };
  tab.dispatch("pointerdown", press);
  await shell.api.refreshSessions();
  const release = { ...press, clientX: 55, clientY: 17 };
  tab.dispatch("pointermove", release);
  tab.dispatch("pointerup", release);
  if (strip.children.includes(tab)) tab.dispatch("click");
  assert.equal(shell.api.frameOf.get("b").hidden, false);
});

for (const end of ["pointerup", "pointercancel", "lostpointercapture"]) {
  test(`${end} after dragging without a click leaves the next press usable`, async () => {
    const shell = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }] });
    await shell.settle();
    const strip = shell.document.ids.get("strip");
    const tab = strip.children[1];
    const press = { ...pointer(tab, 50, 15), clientX: 50, clientY: 15 };
    tab.dispatch("pointerdown", press);
    const outside = { ...press, clientX: 180, clientY: 60 };
    tab.dispatch("pointermove", outside);
    tab.dispatch(end, outside);
    assert.equal(shell.api.frameOf.get("b").hidden, true);
    strip.children[1].dispatch("click");
    assert.equal(shell.api.frameOf.get("b").hidden, false);
  });
}

test("page actions follow the selected tab and its live route, not its initial src", async () => {
  const shell = makeShell({ storedTabs: [
    { uid: "a", route: "#/s/first" }, { uid: "b", route: "#/s/second" },
  ] });
  const writes = [], reloads = [];
  shell.context.navigator = { clipboard: { writeText: async (url) => writes.push(url) } };
  const strip = shell.document.ids.get("strip");
  for (const [i, uid] of ["a", "b"].entries()) {
    const frame = shell.api.frameOf.get(uid);
    const live = `http://desktop.test/?lang=en#/s/${uid}?view=files`;
    frame.contentWindow.location.href = live.replace("?lang", "?desktop_workspace=%2Fprivate&desktop_workspace_pending=1&lang");
    frame.contentWindow.location.reload = () => reloads.push(uid);
    strip.children[i].dispatch("click");
    shell.document.ids.get("reload-tab").dispatch("click");
    shell.document.ids.get("copy-page-link").dispatch("click");
    await shell.settle();
    assert.equal(writes[i], live);
    assert.equal(shell.document.ids.get("copy-status").textContent, "Link copied");
  }
  assert.deepEqual(reloads, ["a", "b"]);
});

test("copy reports failure without substituting the shell URL or overwriting the clipboard", async () => {
  const shell = makeShell();
  const frame = [...shell.api.frameOf.values()][0];
  const writes = [];
  shell.context.navigator = { clipboard: { writeText(url) { writes.push(url); return Promise.reject(new Error("denied")); } } };
  for (const href of ["about:blank", "https://elsewhere.test/", "http://desktop.test/#/settings"]) {
    frame.contentWindow.location.href = href;
    shell.document.ids.get("copy-page-link").dispatch("click");
    await shell.settle();
    assert.equal(shell.document.ids.get("copy-status").textContent, "Could not copy link");
  }
  assert.deepEqual(writes, ["http://desktop.test/#/settings"]);
});

function mountChat(shell, id, scope = "local") {
  const frame = shell.api.frameOf.get(id);
  frame.contentWindow.__coddyFetchShimmed = true;
  frame.contentWindow.__coddySessionScope = () => scope;
  frame.contentWindow.history = {
    replaceState: (_state, _title, url) => { frame.contentWindow.location.href = url; },
  };
  frame.dispatch("coddy:session-scope-ready");
  const doc = frame.contentDocument;
  doc.getElementById("root").appendChild(doc.createElement("main"));
  frame.dispatch("load");
  return frame;
}

function dragAway(shell, index = 0, end = "pointerup", y = 110) {
  const tab = shell.document.ids.get("strip").children[index];
  const down = { ...pointer(tab, 40, 15), target: tab, clientX: 40, clientY: 15 };
  const outside = { ...down, clientY: y, screenY: y };
  tab.dispatch("pointerdown", down);
  tab.dispatch("pointermove", outside);
  tab.dispatch(end, outside);
}

function capturePopup(shell) {
  const children = [];
  shell.context.window.open = (url, target, features) => {
    assert.equal(url, "/desktop/#detached");
    assert.equal(target, "_blank");
    assert.match(features, /popup/);
    const popup = new FakeElement("window", null);
    popup.location = new URL(url, shell.context.location);
    popup.opener = shell.context.window;
    children.push(popup);
    return popup;
  };
  return children;
}

test("dragging a tab keeps its chosen workspace without a menu command", async () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }, { uid: "b", route: "#/" }] });
  const frame = mountChat(shell, "b");
  const chip = frame.contentDocument.createElement("button");
  chip.setAttribute("data-testid", "composer-workspace-chip");
  chip.setAttribute("title", "/chosen");
  frame.contentDocument.body.appendChild(chip);
  const children = capturePopup(shell);
  await shell.settle();
  shell.document.ids.get("strip").children[1].dispatch("click");
  shell.document.ids.get("menu-btn").dispatch("click");
  assert.deepEqual(shell.document.ids.get("menu").children.map(row => row.children[1].textContent),
    ["New chat", "Show the system frame"]);
  dragAway(shell, 1);
  const child = makeShell({ popup: children[0], local: shell.local });
  assert.equal(child.api.frameOf.get("b").src, "/");
  assert.equal(child.document.body.inert, true);
  assert.equal(mountChat(child, "b").contentWindow.location.search, "?desktop_workspace=%2Fchosen");
  assert.equal(child.document.body.inert, false);
  assert.deepEqual([...shell.api.frameOf.keys()], ["a"]);
});

test("dragging a draft uses the latest folder pick while the chip is stale", async () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }, { uid: "b", route: "#/" }] });
  const frame = mountChat(shell, "b");
  const chip = frame.contentDocument.createElement("button");
  chip.setAttribute("data-testid", "composer-workspace-chip");
  chip.setAttribute("title", "/old");
  frame.contentDocument.body.appendChild(chip);
  frame.contentWindow.location.href = "http://desktop.test/?desktop_workspace=%2Fchosen#/";
  postFromFrame(shell, frame, { type: "workspace", path: "/chosen", manual: true });
  const children = capturePopup(shell);
  await shell.settle();
  dragAway(shell, 1);
  const child = makeShell({ popup: children[0], local: shell.local });
  assert.equal(mountChat(child, "b").contentWindow.location.search, "?desktop_workspace=%2Fchosen");
});

test("drag a chat away and each window keeps its own tabs", async () => {
  const source = makeShell({ storedTabs: [
    { uid: "a", route: "#/" }, { uid: "b", route: "#/s/old", workspace: "/project" },
  ] });
  const chat = mountChat(source, "b");
  chat.contentWindow.location.hash = "#/s/live?view=files";
  const children = capturePopup(source);
  dragAway(source, 1);
  assert.equal(children.length, 1, "vertical drop opens a window");
  assert.equal(source.api.frameOf.get("b"), chat, "not removed before the destination is ready");
  const requests = [];
  const child = makeShell({ popup: children[0], local: source.local, windowFetch: async (url) => {
    requests.push(url);
    return response({ supported: false });
  } });
  assert.equal(child.api.tabs().length, 1);
  assert.equal(child.api.frameOf.get("b").src, "/");
  child.api.syncFrameSessions();
  assert.equal(source.api.tabs().length, 2);
  const moved = mountChat(child, "b");
  assert.equal(moved.contentWindow.location.href, "http://desktop.test/#/s/live?view=files");
  await child.settle();
  assert.equal(source.api.tabs().length, 1);
  assert.equal(source.api.frameOf.has("b"), false);
  assert.equal(source.api.frameOf.get("a").hidden, false);
  child.document.ids.get("new-tab").dispatch("click");
  assert.equal(child.api.tabs().length, 2);
  assert.equal(source.api.tabs().length, 1);
  assert.equal(requests.includes("/desktop/keys"), false);
  assert.equal(requests.includes("/desktop/window"), false, "popup must not probe the main window");
  assert.equal(child.document.ids.get("window-btns").hidden, true);
  const restored = makeShell({ local: source.local });
  assert.deepEqual([...restored.api.frameOf.keys()], ["a"]);
  const reload = new FakeElement("window", null);
  reload.location = children[0].location;
  const reopened = makeShell({ popup: reload, local: source.local, session: child.session });
  assert.deepEqual([...reopened.api.frameOf.keys()], [...child.api.frameOf.keys()]);
  const nested = capturePopup(child);
  dragAway(child);
  const third = makeShell({ popup: nested[0], local: source.local, session: new Map(child.session) });
  assert.deepEqual([...third.api.frameOf.keys()], ["b"]);
  mountChat(third, "b");
  assert.equal(child.api.tabs().length, 1);
  assert.equal(child.api.frameOf.has("b"), false);
});

test("closing a popup before it loads allows immediate retry, and a timeout keeps the tab", () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }] });
  const frame = mountChat(shell, "a");
  const children = capturePopup(shell);
  dragAway(shell);
  const first = makeShell({ popup: children[0], local: shell.local });
  first.context.window.close();
  dragAway(shell);
  assert.equal(children.length, 2);
  const second = makeShell({ popup: children[1], local: shell.local });
  mountChat(first, "a");
  assert.equal(shell.api.frameOf.get("a"), frame);
  for (const id of [...shell.timers.keys()]) shell.fireTimer(id);
  assert.ok(second.context.window.closed);
  assert.equal(shell.api.frameOf.get("a"), frame);
});

test("editing a file during a move keeps the original tab", () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }] });
  const frame = mountChat(shell, "a");
  const children = capturePopup(shell);
  dragAway(shell);
  const child = makeShell({ popup: children[0], local: shell.local });
  const notice = frame.contentDocument.createElement("span");
  notice.classList.add("files-edit-state", "is-dirty");
  frame.contentDocument.body.appendChild(notice);
  mountChat(child, "a");
  assert.ok(children[0].closed);
  assert.equal(shell.api.frameOf.get("a"), frame);
});

test("an unsent composer draft stays in the source tab", () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }] });
  const frame = mountChat(shell, "a");
  const composer = frame.contentDocument.createElement("textarea");
  composer.setAttribute("id", "composer");
  composer.value = "unfinished";
  frame.contentDocument.body.appendChild(composer);
  const children = capturePopup(shell);
  dragAway(shell);
  assert.equal(children.length, 0);
  assert.equal(shell.api.frameOf.get("a"), frame);
});

test("cancel, small vertical drift, and a blocked popup never remove a tab", () => {
  const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/" }] });
  mountChat(shell, "a");
  let attempts = 0;
  shell.context.window.open = () => { attempts++; return null; };
  dragAway(shell, 0, "pointercancel");
  dragAway(shell, 0, "lostpointercapture");
  dragAway(shell, 0, "pointerup", 35);
  assert.equal(attempts, 0);
  dragAway(shell);
  assert.equal(attempts, 1);
  assert.ok(shell.document.ids.get("copy-status").textContent);
  assert.ok(shell.api.frameOf.has("a"));
});

test("the wrong environment never receives a session route or workspace", () => {
  const source = makeShell({ storedTabs: [{ uid: "a", route: "#/s/private", workspace: "/secret" }] });
  mountChat(source, "a");
  const children = capturePopup(source);
  dragAway(source);
  const child = makeShell({ popup: children[0], local: source.local });
  const dest = mountChat(child, "a", "remote");
  assert.deepEqual(dest.srcHistory, ["/"]);
  assert.equal(dest.contentWindow.location.href, "http://desktop.test/");
  assert.ok(children[0].closed);
  assert.ok(source.api.frameOf.has("a"));
});

test("a failed sessionStorage write cancels the transfer", () => {
  const source = makeShell({ storedTabs: [{ uid: "a", route: "#/s/chat" }] });
  mountChat(source, "a");
  const children = capturePopup(source);
  dragAway(source);
  const session = new Map();
  session.set = () => { throw new Error("quota exceeded"); };
  const child = makeShell({ popup: children[0], local: source.local, session });
  mountChat(child, "a");
  assert.ok(children[0].closed);
  assert.ok(source.api.frameOf.has("a"));
});

for (const reason of ["environment", "navigation", "last tab"]) {
  test(`detach handles ${reason} at handoff`, () => {
    const shell = makeShell({ storedTabs: [{ uid: "a", route: "#/s/chat" }] });
    const frame = mountChat(shell, "a");
    const children = capturePopup(shell);
    dragAway(shell);
    dragAway(shell);
    assert.equal(children.length, 1);
    const child = makeShell({ popup: children[0], local: shell.local });
    if (reason === "navigation") frame.contentWindow.location.hash = "#/settings";
    mountChat(child, "a", reason === "environment" ? "remote" : "local");
    assert.equal(shell.api.tabs().length, 1);
    if (reason === "last tab") {
      assert.equal(shell.api.tabs()[0].route, "#/");
      assert.equal(shell.api.frameOf.has("a"), false);
    } else {
      assert.ok(children[0].closed);
      assert.equal(shell.api.frameOf.get("a"), frame);
    }
  });
}

function startDrag(shell, index) {
  const strip = shell.document.ids.get("strip");
  for (const [i, tab] of strip.children.entries()) {
    tab.getBoundingClientRect = () => ({ left: i * 102, right: i * 102 + 100, top: 0, bottom: 30, width: 100 });
  }
  const tab = strip.children[index];
  const send = (type, x, y = 15) => tab.dispatch(type, {
    ...pointer(tab, shell.context.window.screenX + x, y), clientX: x, clientY: y, target: tab,
  });
  send("pointerdown", index * 102 + 20);
  return send;
}

test("the tab follows the grab point and neighbours slide before release", () => {
  const shell = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }, { uid: "c" }] });
  const [a, b] = shell.document.ids.get("strip").children;
  const send = startDrag(shell, 0);
  send("pointermove", 50);
  assert.equal(a.style.transform, "translateX(30px)");
  send("pointermove", 90);
  assert.equal(b.style.transform, "translateX(-102px)");
  assert.equal(shell.api.tabs()[0].uid, "a");
  send("pointerup", 90);
  assert.deepEqual(Array.from(shell.api.tabs(), t => t.uid), ["b", "a", "c"]);
  const cancel = startDrag(shell, 2);
  cancel("pointermove", 5);
  cancel("pointercancel", 5);
  assert.deepEqual(Array.from(shell.api.tabs(), t => t.uid), ["b", "a", "c"]);
});

function splitWindows() {
  const main = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b", route: "#/s/chat", workspace: "/work" }, { uid: "c" }] });
  for (const id of ["a", "b", "c"]) mountChat(main, id);
  const children = capturePopup(main);
  dragAway(main, 1);
  const other = makeShell({ popup: children[0], local: main.local });
  mountChat(other, "b");
  return { main, other, children };
}

test("resizing a detached window only resizes the visible chat", () => {
  const { other } = splitWindows();
  const container = other.document.ids.get("coddy-desktop-frames");
  // Model the shell's 100% iframe dimensions unless the frame has a fixed size.
  const size = (frame) => [
    frame.style.width || `${container.clientWidth}px`,
    frame.style.height || `${container.clientHeight}px`,
  ];
  container.clientWidth = 905;
  container.clientHeight = 722;
  const first = other.api.frameOf.get("b");
  const original = first.contentDocument;
  other.document.ids.get("new-tab").dispatch("click");
  const second = other.api.frameOf.get(other.api.tabs()[1].uid);
  const secondDoc = second.contentDocument;
  for (const [width, height] of [[1064, 800], [730, 540]]) {
    container.clientWidth = width;
    container.clientHeight = height;
    other.context.window.dispatch("resize");
    assert.deepEqual(size(first), ["905px", "722px"]);
    assert.deepEqual(size(second), [`${width}px`, `${height}px`]);
  }
  other.document.ids.get("strip").children[0].dispatch("click");
  container.clientWidth = 1280;
  container.clientHeight = 762;
  assert.deepEqual(size(first), ["1280px", "762px"]);
  assert.deepEqual(size(second), ["730px", "540px"]);
  assert.equal(other.api.frameOf.get("b").contentDocument, original);
  assert.equal(container.children[1].contentDocument, secondDoc);
});

test("a chat hidden at zero height stays fixed until selected", () => {
  const { other } = splitWindows();
  const container = other.document.ids.get("coddy-desktop-frames");
  const first = other.api.frameOf.get("b");
  container.clientHeight = 0;
  other.document.ids.get("new-tab").dispatch("click");
  container.clientHeight = 700;
  other.context.window.dispatch("resize");
  assert.equal(first.style.height, "0px");
  other.document.ids.get("strip").children[0].dispatch("click");
  assert.equal(first.style.height, "");
});

test("move between open strips back to the original window", () => {
  const { main, other } = splitWindows();
  const children = capturePopup(other);
  const before = main.api.frameOf.get("a");
  const drag = startDrag(other, 0);
  drag("pointermove", 95 - 1200);
  assert.equal(main.document.ids.get("strip").children.length, 3, "preview opens a slot");
  drag("pointerup", 95 - 1200);
  assert.equal(children.length, 0);
  assert.ok(other.api.frameOf.has("b"));
  const moved = mountChat(main, "b");
  assert.equal(moved.contentWindow.location.href, "http://desktop.test/#/s/chat");
  assert.equal(moved.hidden, false);
  assert.equal(main.api.frameOf.get("a"), before);
  assert.deepEqual(Array.from(main.api.tabs(), t => t.uid), ["a", "b", "c"]);
  assert.equal(other.context.window.closed, true);
});

test("drag between sibling windows after their opener closes", () => {
  const { main, other, children } = splitWindows();
  dragAway(main, 1);
  const third = makeShell({ popup: children[1], local: main.local });
  third.context.window.screenX = 2300;
  mountChat(third, "c");
  const hover = startDrag(other, 0);
  hover("pointermove", -1190);
  hover("pointermove", 1110);
  assert.equal(main.document.ids.get("strip").children.length, 1);
  const preview = third.document.ids.get("strip").children.at(-1);
  assert.notEqual(preview.style.visibility, "hidden");
  other.document.dispatch("keydown", { key: "Escape" });
  assert.equal(third.document.ids.get("strip").children.length, 1);
  main.context.window.close();
  other.document.ids.get("new-tab").dispatch("click");
  const drag = startDrag(other, 0);
  drag("pointermove", 1110);
  drag("pointerup", 1110);
  mountChat(third, "b");
  assert.deepEqual(Array.from(third.api.tabs(), t => t.uid), ["b", "c"]);
  assert.equal(other.api.tabs().length, 1);
  assert.equal(other.api.frameOf.has("b"), false);
});

for (const reason of ["cancel", "environment", "storage", "timeout", "navigation"]) {
  test(`dropping onto an existing strip preserves both windows on ${reason}`, () => {
    const { main, other } = splitWindows();
    const original = other.api.frameOf.get("b");
    const drag = startDrag(other, 0);
    drag("pointermove", -1190);
    drag(reason === "cancel" ? "pointercancel" : "pointerup", -1190);
    if (reason === "storage") main.local.set = () => { throw new Error("quota exceeded"); };
    if (reason === "navigation") original.contentWindow.location.hash = "#/settings";
    if (reason === "timeout") {
      for (const id of [...other.timers.keys()]) other.fireTimer(id);
    } else if (reason !== "cancel") {
      mountChat(main, "b", reason === "environment" ? "other" : "local");
    }
    assert.equal(main.document.ids.get("strip").children.length, 2);
    assert.deepEqual([...main.api.frameOf.keys()], ["a", "c"]);
    assert.equal(main.api.frameOf.get("a").hidden, false);
    assert.equal(other.api.frameOf.get("b"), original);
    assert.ok(!main.context.window.closed && !other.context.window.closed);
    assert.deepEqual(JSON.parse(main.local.get("coddy.desktop.tabs.v1")).map(t => t.uid), ["a", "c"]);
  });
}

test("reloading a sibling after the main window closes reconnects both live strips", () => {
  const { main, other, children } = splitWindows();
  dragAway(main, 1);
  const sibling = makeShell({ popup: children[1], local: main.local });
  mountChat(sibling, "c");
  main.context.window.close();
  delete main.context.window.__coddyStrip;
  const reloaded = makeShell({ popup: children[1], local: main.local, session: sibling.session });
  other.context.window.stripChannel.onmessage();
  assert.ok(reloaded.context.window.__coddyStrip.peers.has(other.context.window));
  assert.ok(other.context.window.__coddyStrip.peers.has(reloaded.context.window));
  assert.ok(!other.context.window.__coddyStrip.peers.has(main.context.window));
});

test("detached X11 windows follow the frame setting and address only their own controls", async () => {
  const shell = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }] });
  mountChat(shell, "a");
  const children = capturePopup(shell);
  dragAway(shell);
  const [popup] = children;
  const targets = new Set();
  const actions = [];
  let framed = false;
  const windowFetch = async (input, init = {}) => {
    const url = new URL(input, popup.location);
    if (url.pathname === "/desktop/settings") {
      if (init.body) framed = JSON.parse(init.body).framed;
      return response({ framed });
    }
    if (url.pathname === "/desktop/menu") return response({ items: [
      { kind: "switch", id: "framed", label: "Show the system frame", checked: framed },
    ] });
    if (url.pathname === "/desktop/window") {
      const token = url.searchParams.get("window");
      targets.add(token);
      if (init.body) actions.push(JSON.parse(init.body).action);
      else actions.push(popup.document.title === `Coddy-${token}` ? "bind" : "wrong title");
      return response({ supported: true });
    }
    return response({});
  };
  const child = makeShell({ popup, windowFetch });
  mountChat(child, "a");
  await new Promise(setImmediate);
  assert.deepEqual(actions, ["bind", "undecorate"]);
  assert.equal(child.document.title, "Coddy");
  assert.equal(child.document.ids.get("window-btns").hidden, false);
  child.document.ids.get("menu-btn").dispatch("click");
  assert.equal(child.document.ids.get("menu").children[0].children[1].textContent, "Show the system frame");
  await child.api.setSetting("framed", true);
  assert.equal(child.document.ids.get("window-btns").hidden, true);
  await child.api.setSetting("framed", false);
  child.document.ids.get("win-max").dispatch("click");
  assert.deepEqual(actions.slice(-3), ["decorate", "undecorate", "maximise"]);
  const reloaded = makeShell({ popup, windowFetch, session: child.session });
  await new Promise(setImmediate);
  assert.equal(reloaded.document.ids.get("window-btns").hidden, false);
  assert.equal(targets.size, 1);
  assert.match([...targets][0], /^[a-f0-9]{32}$/);
});

test("a detached strip can bind before the launcher has populated the menu", async () => {
  const source = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }] });
  mountChat(source, "a");
  const children = capturePopup(source);
  dragAway(source);
  let probes = 0;
  const child = makeShell({ popup: children[0], windowFetch: async (url, init = {}) => {
    if (url.startsWith("/desktop/window?window=") && !init.method) {
      return response({ supported: ++probes > 1 });
    }
    if (url === "/desktop/menu") return response({ items: [] });
    return response({});
  } });
  mountChat(child, "a");
  await new Promise(setImmediate);
  assert.equal(probes, 1);
  for (const id of [...child.timers.keys()]) child.fireTimer(id);
  await new Promise(setImmediate);
  assert.equal(probes, 2);
  assert.equal(child.document.ids.get("window-btns").hidden, false);
});

function finalMainTab() {
  const { main, other, children } = splitWindows();
  main.document.ids.get("strip").children[1].children[2].dispatch("click", { stopPropagation() {} });
  assert.equal(main.api.tabs().length, 1);
  return { main, other, children };
}

test("moving the last main tab closes its window and preserves the destination on restart", () => {
  const { main, other } = finalMainTab();
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  assert.ok(!main.context.window.closed, "source must wait for the other SPA");
  const moved = mountChat(other, "a");
  assert.equal(moved.hidden, false);
  assert.equal(main.context.window.closed, true);
  assert.ok(![...main.api.frameOf.keys()].some(uid => uid !== "a"), "no replacement chat");
  assert.equal(other.api.tabs().length, 2);
  other.document.ids.get("new-tab").dispatch("click");
  const restart = makeShell({ local: main.local });
  assert.deepEqual(Array.from(restart.api.tabs(), t => t.uid), Array.from(other.api.tabs(), t => t.uid));
});

test("a failed main window handoff does not abandon the source", () => {
  const { main, other } = finalMainTab();
  const before = main.api.frameOf.get("a");
  main.local.set = () => { throw new Error("quota exceeded"); };
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  mountChat(other, "a");
  assert.ok(!main.context.window.closed);
  assert.equal(main.api.frameOf.get("a"), before);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
});

test("missing the destination strip with the only tab does not spawn a third window", () => {
  const { main, children } = finalMainTab();
  const drag = startDrag(main, 0);
  drag("pointermove", 1250, 100);
  drag("pointerup", 1250, 100);
  assert.equal(children.length, 1);
  assert.ok(main.api.frameOf.has("a"));
});

test("preserve existing buttons on polling and do not flash another chat during a transfer", async () => {
  const { main, other } = splitWindows();
  const strip = main.document.ids.get("strip");
  const first = strip.children[0];
  await main.api.refreshSessions();
  assert.ok(strip.children[0] === first, "poll rebuilt the strip");
  const drag = startDrag(main, 1);
  drag("pointermove", 1250);
  assert.equal(main.api.frameOf.get("a").hidden, false, "the dragged background page flashed");
  drag("pointerup", 1250);
  assert.equal(other.document.ids.get("strip").children.length, 2, "keep the preview until commit");
  mountChat(other, "c");
  assert.equal(other.document.ids.get("strip").children.length, 2);
  assert.ok(strip.children[0] === first);
});

test("a refused launcher promotion rolls the move back without retiring the source", async () => {
  const main = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }] });
  mountChat(main, "a");
  mountChat(main, "b");
  const children = capturePopup(main);
  dragAway(main, 1);
  const other = makeShell({ popup: children[0], local: main.local, windowFetch: async (url, init = {}) => {
    if (url.startsWith("/desktop/window?window=")) {
      if (init.body && JSON.parse(init.body).action === "promote") return { ok: false };
      return response({ supported: true });
    }
    return response({});
  } });
  mountChat(other, "b");
  await new Promise(setImmediate);
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  mountChat(other, "a");
  await new Promise(setImmediate);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
  assert.deepEqual([...makeShell({ local: main.local }).api.frameOf.keys()], ["a"]);
  main.document.ids.get("new-tab").dispatch("click");
  assert.equal(main.document.ids.get("strip").children.length, 2);
});

test("one quick drop over another strip is sufficient even with coalesced motion", () => {
  const { main, other } = splitWindows();
  const drag = startDrag(other, 0);
  drag("pointerup", 95 - 1200);
  assert.ok(main.api.frameOf.has("b"));
});

function middleClickTab(shell, index = 0) {
  shell.document.ids.get("strip").children[index].dispatch("auxclick", { button: 1, preventDefault() {} });
}

test("middle-clicking the only secondary tab closes only its window without a replacement chat", () => {
  const { main, other } = splitWindows();
  middleClickTab(other);
  assert.ok(other.context.window.closed);
  assert.ok(!main.context.window.closed);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
  assert.deepEqual([...main.api.frameOf.keys()], ["a", "c"]);
});

test("middle-clicking tabs closes a single tab first and then the main window, even with a tray", async () => {
  const actions = [];
  const shell = makeShell({ storedTabs: [{ uid: "a" }, { uid: "b" }], windowFetch: async (url, init) => {
    if (url === "/desktop/keys") return new Promise(() => {});
    if (init?.body && url === "/desktop/window") actions.push(JSON.parse(init.body).action);
    return response({ supported: true, tray: true });
  } });
  await shell.settle();
  middleClickTab(shell, 1);
  assert.deepEqual([...shell.api.frameOf.keys()], ["a"]);
  assert.deepEqual(actions, []);
  middleClickTab(shell);
  await shell.settle();
  assert.deepEqual(actions, ["close-empty"]);
  assert.deepEqual([...shell.api.frameOf.keys()], ["a"]);
  assert.deepEqual(JSON.parse(shell.local.get("coddy.desktop.tabs.v1")), []);
});

test("middle-clicking the only main tab promotes the other window without moving the closed chat", async () => {
  const { main, other } = finalMainTab();
  await new Promise(setImmediate);
  middleClickTab(main);
  await new Promise(setImmediate);
  assert.deepEqual([...main.api.frameOf.keys()], ["a"]);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
  assert.deepEqual([...makeShell({ local: main.local }).api.frameOf.keys()], ["b"]);
});


// Two --app launches share an origin, not WindowProxy references.
function separateWindows(onPromote) {
  const ports = new Set();
  class Channel {
    constructor(name) { this.name = name; ports.add(this); }
    postMessage(data) {
      for (const port of ports) {
        if (port !== this && port.name === this.name) {
          const copy = structuredClone(data);
          queueMicrotask(() => port.onmessage?.({ data: copy }));
        }
      }
    }
    close() { ports.delete(this); }
  }
  const main = makeShell({ channels: Channel, storedTabs: [{ uid: "a", route: "#/s/chat" }] });
  const popup = new FakeElement("window", null);
  popup.location = new URL("http://desktop.test/desktop/#detached");
  const session = new Map([["coddy.desktop.tabs.v1", JSON.stringify([{ uid: "b", route: "#/s/other" }])]]);
  const windowFetch = onPromote && (async (url, init) => {
    if (url === "/desktop/keys") return new Promise(() => {});
    if (init?.body && JSON.parse(init.body).action === "promote" && (await onPromote(main)) === false) return { ok: false };
    return response({ supported: true });
  });
  const other = makeShell({ popup, channels: Channel, local: main.local, session, windowFetch });
  mountChat(main, "a");
  mountChat(other, "b");
  return { main, other };
}

for (const primary of [true, false]) {
  test(`move between separately launched strips from the ${primary ? "main" : "secondary"} window`, async () => {
    const { main, other } = separateWindows();
    const [src, dst] = primary ? [main, other] : [other, main];
    const id = primary ? "a" : "b";
    await new Promise(setImmediate);
    const drag = startDrag(src, 0);
    const x = primary ? 1250 : -1150;
    drag("pointermove", x);
    await new Promise(setImmediate);
    assert.equal(dst.document.ids.get("strip").children.length, 2);
    drag("pointerup", x);
    await new Promise(setImmediate);
    assert.ok(dst.api.frameOf.has(id));
    assert.ok(!src.context.window.closed);
    mountChat(dst, id);
    await new Promise(setImmediate);
    assert.equal(dst.api.tabs().length, 2);
    assert.equal(dst.api.frameOf.get(id).hidden, false);
    assert.deepEqual(JSON.parse(main.local.get("coddy.desktop.tabs.v1")).map(t => t.uid).sort(), ["a", "b"]);
  });
}

test("refuse a cross-environment drop from a separate launch", async () => {
  const { main, other } = separateWindows();
  await new Promise(setImmediate);
  const drag = startDrag(other, 0);
  drag("pointermove", -1150);
  drag("pointerup", -1150);
  await new Promise(setImmediate);
  assert.ok(main.api.frameOf.has("b"));
  mountChat(main, "b", "remote");
  await new Promise(setImmediate);
  assert.deepEqual([...main.api.frameOf.keys()], ["a"]);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
  assert.ok(!other.context.window.closed);
});


test("the launcher closing the main window before replying does not cancel the accepted tab", async () => {
  const { main, other } = separateWindows(async source => {
    source.context.window.dispatch("pagehide");
    source.context.window.close();
    await new Promise(setImmediate);
  });
  await new Promise(setImmediate);
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  await new Promise(setImmediate);
  mountChat(other, "a");
  await new Promise(setImmediate);
  await new Promise(setImmediate);
  assert.ok(main.context.window.closed);
  assert.deepEqual(Array.from(other.api.tabs(), t => t.uid).sort(), ["a", "b"]);
  assert.equal(other.api.frameOf.get("a").hidden, false);
});

test("frameless strips convert desktop coordinates to zoomed CSS pixels", async () => {
  const shell = makeShell();
  await shell.settle();
  const win = shell.context.window;
  win.innerWidth = 800;
  win.innerHeight = 640;
  assert.equal(win.__coddyStrip.hitStrip({ screenX: 100, screenY: 28 }), 80);
});


test("a separate window closing mid-load frees its source for another drag", async () => {
  const { main, other } = separateWindows();
  await new Promise(setImmediate);
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  await new Promise(setImmediate);
  assert.ok(other.api.frameOf.has("a"));
  other.context.window.dispatch("pagehide");
  other.context.window.close();
  await new Promise(setImmediate);
  assert.ok(!main.document.body.inert);
  assert.deepEqual([...main.api.frameOf.keys()], ["a"]);
  middleClickTab(main);
  await new Promise(setImmediate);
  assert.deepEqual(JSON.parse(main.local.get("coddy.desktop.tabs.v1")), []);
});

test("a failed promotion between independent windows rolls both strips back", async () => {
  const { main, other } = separateWindows(() => false);
  await new Promise(setImmediate);
  const drag = startDrag(main, 0);
  drag("pointermove", 1250);
  drag("pointerup", 1250);
  await new Promise(setImmediate);
  mountChat(other, "a");
  await new Promise(setImmediate);
  assert.ok(!main.document.body.inert && !other.document.body.inert);
  assert.deepEqual([...other.api.frameOf.keys()], ["b"]);
  assert.deepEqual([...main.api.frameOf.keys()], ["a"]);
  assert.deepEqual([...makeShell({ local: main.local }).api.frameOf.keys()], ["a"]);
});

test("a visibility change after pagehide must not resurrect a closed neighbour", async () => {
  const { main, other } = separateWindows();
  await new Promise(setImmediate);
  other.context.window.dispatch("pagehide");
  other.document.visibilityState = "hidden";
  other.document.dispatch("visibilitychange");
  other.context.window.close();
  await new Promise(setImmediate);
  middleClickTab(main);
  await new Promise(setImmediate);
  assert.deepEqual(JSON.parse(main.local.get("coddy.desktop.tabs.v1")), []);
});

test("a native edge resize takes over even when the pointer moved before the reply", async () => {
  const actions = [];
  const gate = deferred();
  const shell = makeShell({ windowFetch: async (url, init) => {
    if (url === "/desktop/keys") return new Promise(() => {});
    if (url === "/desktop/window" && init?.body) {
      actions.push(JSON.parse(init.body));
      await gate.promise;
      return { ok: true, headers: new Headers({ "X-Coddy-Resize": "native" }) };
    }
    return response({ supported: true });
  } });
  await shell.settle();
  const edge = shell.document.ids.get("resize-edges").children[7];
  shell.api.resizeWindowFrom(pointer(edge, 100, 100));
  edge.dispatch("pointermove", pointer(edge, 110, 108));
  shell.flushFrame();
  gate.resolve();
  await shell.settle();
  edge.dispatch("pointermove", pointer(edge, 120, 115));
  shell.flushFrame();
  edge.dispatch("pointerup", pointer(edge, 120, 115));
  await shell.settle();
  assert.deepEqual(actions, [{ action: "resize-begin", direction: edge.dataset.direction }]);
});

test("X11 pre-fills expansion with the active canvas once per theme", async () => {
  for (const enabled of [true, false]) {
    const colors = [];
    const first = deferred();
    const shell = makeShell({
      windowFetch: async (url, init) => {
        if (url === "/desktop/keys") return new Promise(() => {});
        if (url === "/desktop/window" && init?.body) {
          const body = JSON.parse(init.body);
          if (body.action === "canvas-background") {
            colors.push(body.color);
            if (colors.length === 1) await first.promise;
          }
        }
        return response({ supported: true, canvas_background: enabled });
      },
    });
    await shell.settle();
    const frame = shell.api.frameOf.values().next().value;
    const palette = { "--text": "#ffffff", "--bg": "#121212", "--coddy-canvas-gradient-bottom": "#0b0b0c" };
    frame.contentWindow.getComputedStyle = () => ({ getPropertyValue: (key) => palette[key] || "" });
    shell.api.syncTheme();
    shell.api.syncTheme();
    palette["--coddy-canvas-gradient-bottom"] = "#f4f4f5";
    shell.api.syncTheme();
    first.resolve();
    await shell.settle();
    assert.deepEqual(colors, enabled ? ["#0b0b0c", "#f4f4f5"] : []);
    shell.api.syncTheme();
    await shell.settle();
    assert.deepEqual(colors, enabled ? ["#0b0b0c", "#f4f4f5"] : []);
  }
});

test("frame retries keep the shell origin even if a transferred route is not a hash", () => {
  const shell = makeShell();
  const tab = shell.api.tabs()[0];
  const frame = shell.api.frameOf.get(tab.uid);
  tab.route = "/other.invalid/";
  shell.fireTimer(shell.api.frameLoadTimers.get(tab.uid));
  assert.equal(frame.contentWindow.location.href, "http://desktop.test/#/");
});

test("frame navigation keeps workspace text and route parameters in separate URL components", () => {
  const workspace = "/work/A & B#one?two";
  const route = "#/docs/desktop?section=one%20two&mode=read";
  const shell = makeShell({ storedTabs: [{ uid: "docs", workspace, route }] });
  const url = shell.api.frameOf.get("docs").contentWindow.location;
  assert.equal(url.origin, "http://desktop.test");
  assert.equal(url.pathname, "/");
  assert.deepEqual([...url.searchParams], [["desktop_workspace", workspace]]);
  assert.equal(url.hash, route);
});

test("session tabs discard draft workspace state", async () => {
  const shell = makeShell({ storedTabs: [
    { uid: "old", session: "old", route: "#/s/old", workspace: "/stale", workspacePending: true },
    { uid: "route", session: null, route: "#/s/route", workspace: "/stale", workspacePending: true },
    { uid: "session", session: "saved", route: "#/", workspace: "/stale", workspacePending: true },
    { uid: "draft", session: null, route: "#/", workspace: "/draft", workspacePending: true },
  ] });
  await shell.settle();
  for (const tab of shell.api.tabs().slice(0, 3)) {
    assert.equal(tab.workspace || "", "");
    assert.equal(Boolean(tab.workspacePending), false);
    assert.equal(new URL(shell.api.frameOf.get(tab.uid).src).searchParams.has("desktop_workspace"), false);
  }
  assert.equal(new URL(shell.api.frameOf.get("session").src).hash, "#/s/saved");
  const draft = shell.api.tabs()[3];
  const frame = shell.api.frameOf.get(draft.uid);
  frame.contentWindow.location.hash = "#/s/new";
  shell.api.syncFrameSessions();
  assert.equal(draft.workspace || "", "");
  assert.equal(Boolean(draft.workspacePending), false);
  const persisted = JSON.parse(shell.local.get("coddy.desktop.tabs.v1"));
  assert.equal(persisted[3].workspace || "", "");
  assert.equal(Boolean(persisted[3].workspacePending), false);
});

test("a delayed workspace resolution cannot update a session", async () => {
  const { shell, workspace, tab, frame } = workspaceHandoffScenario();
  frame.contentWindow.location.hash = "#/s/new";
  workspace.resolve();
  await shell.settle();
  assert.equal(frame.postedMessages.length, 0);
  tab.workspacePending = false;
  postFromFrame(shell, frame, { type: "workspace-ready" });
  postFromFrame(shell, frame, { type: "workspace", path: "/wrong", manual: true });
  assert.equal(frame.postedMessages.length, 0);
  assert.notEqual(tab.workspace, "/wrong");
  shell.api.syncFrameSessions();
  assert.equal(tab.workspace || "", "");
  assert.equal(Boolean(tab.workspacePending), false);
  postFromFrame(shell, frame, { type: "workspace-ready" });
  assert.equal(frame.postedMessages.length, 0);
});
