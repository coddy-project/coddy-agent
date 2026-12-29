/*
 * The tab strip of the desktop window, which is also its title bar.
 *
 * Every tab is an iframe of the web UI of this same server, and a hidden tab
 * stays loaded, which is the whole reason tabs exist here: the chat behind one
 * keeps its transcript, its scroll position and its event stream while another
 * is in front. The streams do not multiply with the frames - the SPA holds one
 * GET /coddy/events for the whole origin through a SharedWorker, electing a
 * holder through Web Locks where there is none - but the memory does, so a
 * window with many tabs costs about as much as that many browser tabs.
 *
 * The frames are same-origin, which is what lets this page read a frame's hash
 * to learn which session it ended up on, and attach its key handler inside
 * each frame. Neither is cooperation from the SPA: the SPA is not changed.
 *
 * With no separate system title bar this strip moves the window. X11 uses
 * the strip's buttons; native macOS keeps the system buttons at the left.
 * None of it is a web API: a page cannot minimise,
 * maximise or move the window it is drawn in, so the bar asks the process that
 * started the browser (POST /desktop/window), which asks the window manager.
 */
(() => {
  "use strict";

  const STORE_KEY = "coddy.desktop.tabs.v1";
  let detached = location.hash === "#detached";
  const openedByScript = !!window.opener;
  let retiring = false;
  const transfers = new Map();
  let incoming = null;
  // How often the strip asks what its chats are doing. The dot on a tab is
  // only as live as this, so a window someone is looking at asks every couple
  // of seconds; one nobody is looking at asks rarely, since the answer is only
  // drawn when the window comes back.
  const SESSIONS_TICK_MS = 2000;
  const SESSIONS_HIDDEN_MS = 15000;
  // The colours are read off the chat on a slower beat: a theme changes when
  // somebody changes it in Settings, not between two turns.
  const THEME_REFRESH_MS = 10000;
  const TITLE_SETTLE_MS = 1500;
  // How often the strip reads the address of each frame. It is quick because
  // this is what names a tab the moment its chat gets an id, and it costs one
  // property read per tab on a same-origin frame.
  const FRAME_ROUTE_TICK_MS = 500;
  // How long to wait before asking for the next chord again after a poll that
  // could not be answered at all: a window with no launcher behind it must not
  // spin on a request that will keep failing.
  const CHORD_RETRY_MS = 2000;
  const DRAG_THRESHOLD_PX = 4;
  const TAB_DRAG_THRESHOLD_PX = 8;
  const DETACH_GAP_PX = 32;
  const FRAME_LOAD_TIMEOUT_MS = 10000;
  const FRAME_LOAD_RETRIES = 2;

  const strip = document.getElementById("strip");
  const frames = document.getElementById("coddy-desktop-frames");
  const root = document.documentElement;
  const newTabButton = document.getElementById("new-tab");
  const copyStatus = document.getElementById("copy-status");
  let copyStatusTimer;
  const titleBar = document.getElementById("coddy-desktop-tabs");
  const dragZone = document.getElementById("drag");
  const menuButton = document.getElementById("menu-btn");
  const menu = document.getElementById("menu");
  const windowButtons = document.getElementById("window-btns");
  const scrollButtons = document.getElementById("scroll-btns");
  const scrollLeft = document.getElementById("scroll-left");
  const scrollRight = document.getElementById("scroll-right");
  const resizeEdges = document.getElementById("resize-edges");

  /** @type {{uid: string, session: string|null, route: string, workspace: string, workspacePending?: boolean, workspaceSource?: string, workspaceSourceUid?: string}[]} */
  let tabs = [];
  let activeUid = null;
  /** @type {Map<string, HTMLIFrameElement>} */
  const frameOf = new Map();
  const frameLoadTimers = new Map();
  const frameLoadAttempts = new Map();
  let draggedTabUid = null;
  let revealPending = false;
  let revealedWidth = 0;
  /** The rows of GET /coddy/sessions, by tab: session ids are per environment. */
  const rows = new Map();
  /** One session-list read in flight per environment and credential scope. */
  const sessionReads = new Map();
  /** Turns a frame has just sent, before the session list catches up. */
  const locallyBusy = new Map();
  /** Whether this window can be asked to minimise, maximise, move or close. */
  let windowDriven = false;
  let systemFrame = false;
  /**
   * The switches of the menu, as the launcher has them. They are its own and
   * not this page's: an autostart entry, a tray icon and the system frame
   * belong to the machine, and the browser scopes its storage to the port,
   * which moves between launches.
   * @type {{framed: boolean, tray: boolean, autostart: boolean, start_minimised: boolean}}
   */
  let settings = {
    framed: false,
    tray: false,
    autostart: false,
    start_minimised: false,
  };
  /** Why a switch did not take, by its key, until it does. */
  const settingsError = Object.create(null);
  /**
   * The rows of the menu, as the launcher decides them. The same function
   * decides the tray icon's menu, so the two offer the same thing.
   * @type {{id: string, kind: string, label: string, checked?: boolean}[]}
   */
  let menuRows = [];

  const uid = () =>
    "t" + Date.now().toString(36) + Math.random().toString(36).slice(2, 7);

  // --- theme -------------------------------------------------------------

  // The colours the strip takes off the chat below it. Everything else it
  // draws is derived from them in shell.css, the way the SPA's mix-text() is,
  // so a theme this page has never heard of still reaches the bar, the tabs
  // and the state dots.
  //
  // The first four are the theme's own. The last four are the ground the chat
  // is actually drawn on, and leaving them out is what made the bar look wrong
  // in every theme but the light one: the SPA paints its page with two glows
  // over a vertical gradient (styles/_base.scss), and only in the light theme
  // does the top of that gradient happen to equal `--bg`. The bar sits exactly
  // where the top of that page would be, so it is painted with the same stack
  // and continues it rather than guessing at a flat colour.
  const THEME_VARS = [
    "--text",
    "--bg",
    "--accent",
    "--coddy-danger",
    "--coddy-canvas-gradient-top",
    "--coddy-canvas-gradient-bottom",
    "--coddy-canvas-glow-purple",
    "--coddy-canvas-glow-indigo",
  ];

  // Where each of them lands on this page.
  const THEME_TARGETS = [
    "--text",
    "--bg",
    "--accent",
    "--danger",
    "--canvas-top",
    "--canvas-bottom",
    "--canvas-glow-1",
    "--canvas-glow-2",
  ];

  // Before any chat has loaded there is no frame to read, and the SPA records
  // the reader's theme in a cookie scoped to the host rather than the port, so
  // it reaches this page whatever port the desktop ended up on. It says only
  // light or dark, which is the one distinction a first paint has to get right.
  function applyThemeFallback() {
    const match = document.cookie.match(/(?:^|;\s*)coddy_ui_theme=([^;]*)/);
    const theme = match ? decodeURIComponent(match[1]) : "";
    root.dataset.theme = /light/i.test(theme) ? "light" : "dark";
  }

  // A maximised X11 surface may be visible before the browser even emits
  // resize. Prime its background on theme changes, not on the click path.
  let canvasSupported = false;
  let canvasColor = "";
  let canvasPending = false;
  async function syncCanvasBackground() {
    if (!canvasSupported || canvasPending) return;
    canvasPending = true;
    try {
      // A theme switch can overtake the response. Read the latest palette
      // after each write and leave any failed request for the next sync.
      while (canvasSupported) {
        const color = root.style.getPropertyValue("--canvas-bottom") || root.style.getPropertyValue("--bg");
        if (color === canvasColor || !/^#[0-9a-f]{6}$/i.test(color)) return;
        if (!(await askWindow("canvas-background", { color }))) return;
        canvasColor = color;
      }
    } finally {
      canvasPending = false;
    }
  }

  // The real colours, taken off the chat in front: the frames are same-origin,
  // so their computed style is readable, and the SPA needs no change to be
  // read. A frame still loading answers empty strings and is left alone.
  function syncTheme() {
    const frame = frameOf.get(activeUid);
    if (!frame) return;
    try {
      const doc = frame.contentDocument;
      if (!doc || !doc.documentElement) return;
      const style = frame.contentWindow.getComputedStyle(doc.documentElement);
      const values = THEME_VARS.map((name) =>
        style.getPropertyValue(name).trim(),
      );
      if (!values[0] || !values[1]) return;
      values.forEach((value, i) => {
        if (value && root.style.getPropertyValue(THEME_TARGETS[i]) !== value) {
          root.style.setProperty(THEME_TARGETS[i], value);
        }
      });
      syncCanvasBackground();
    } catch {
      /* a frame that cannot be read keeps the fallback palette */
    }
  }

  // --- one look across every tab -------------------------------------------

  // A theme, the simplified mode and a wallpaper are chosen once and belong to
  // the window, not to the tab they were chosen in. Each tab is a document of
  // its own, though, and the SPA applies the choice to the document it is in:
  // the tab where Settings is open changes, and the others keep what they had
  // until they are loaded again. A tab opened after the change is already
  // right, since a fresh instance reads the cookie and the stored picture
  // itself - what needs carrying is the tabs that were already open.
  //
  // All of it lands on <html> and nothing else: three attributes and three
  // properties, with the rest done by CSS. So the strip watches the attributes
  // of each frame's root and copies them to the others, which is both the
  // whole of the change and no cooperation from the SPA, which is unchanged.
  const LOOK_ATTRS = ["data-theme", "data-simple", "data-wallpaper"];
  const LOOK_PROPS = ["--coddy-wallpaper", "--coddy-wallpaper-dim"];

  function lookOf(root) {
    const look = { attrs: {}, props: {}, scheme: root.style.colorScheme || "" };
    for (const name of LOOK_ATTRS) look.attrs[name] = root.getAttribute(name);
    for (const name of LOOK_PROPS)
      look.props[name] = root.style.getPropertyValue(name);
    return look;
  }

  // applyLook changes only what differs, and that is what stops the ring.
  //
  // Setting an attribute to the value it already holds still reports a change
  // to an observer, and an observer's callback arrives as a microtask - after
  // any flag the spreading side could have raised and lowered. So two frames
  // would hand the same look back and forth for ever. Touching nothing when
  // nothing differs makes the second round report nothing and the ring stop
  // after one.
  function applyLook(root, look) {
    for (const name of LOOK_ATTRS) {
      const value = look.attrs[name];
      if (value === null) {
        if (root.hasAttribute(name)) root.removeAttribute(name);
      } else if (root.getAttribute(name) !== value) {
        root.setAttribute(name, value);
      }
    }
    for (const name of LOOK_PROPS) {
      const value = look.props[name];
      if (root.style.getPropertyValue(name) === value) continue;
      if (value) root.style.setProperty(name, value);
      else root.style.removeProperty(name);
    }
    if (root.style.colorScheme !== look.scheme) {
      root.style.colorScheme = look.scheme;
    }
  }

  // spreadLook puts the look of one frame on every other.
  //
  // A wallpaper travels as the address of the picture, which the frame that
  // applied it made for the bytes it had read (URL.createObjectURL). That
  // address belongs to that document: it is readable from the others while
  // that tab is open, and goes dead when it is closed, which leaves those tabs
  // on the theme's own ground until anything applies a wallpaper again. The
  // alternative is reloading every tab, which is the one thing a tab exists
  // not to do.
  function spreadLook(from) {
    let look;
    try {
      look = lookOf(from.contentDocument.documentElement);
    } catch {
      return;
    }
    for (const frame of frameOf.values()) {
      if (frame === from) continue;
      try {
        applyLook(frame.contentDocument.documentElement, look);
      } catch {
        /* a frame still loading applies its own choice when it does */
      }
    }
    syncTheme();
  }

  // watchLook follows one frame's root. The observer belongs to the document
  // it watches and ends with it, so a frame that navigates is simply watched
  // again on its next load.
  function watchLook(frame) {
    try {
      const root = frame.contentDocument.documentElement;
      new frame.contentWindow.MutationObserver(() => spreadLook(frame)).observe(
        root,
        {
          attributes: true,
          attributeFilter: [...LOOK_ATTRS, "style"],
        },
      );
    } catch {
      /* a frame that cannot be watched still shows its chat */
    }
  }

  // --- what the window remembers -----------------------------------------

  function sessionTab(tab) {
    return Boolean(tab.session || /^#\/s\//.test(tab.route || ""));
  }

  function normalizeWorkspace(tab) {
    if (!sessionTab(tab)) return;
    tab.workspace = "";
    tab.workspacePending = false;
    tab.workspaceSource = "";
    tab.workspaceSourceUid = "";
  }

  function load() {
    try {
      // A popup starts with a copy of its opener's sessionStorage. Never
      // restore that copy, even when detaching from another popup.
      if (detached && window.opener) {
        incoming = window.opener.__coddyTakeTab(window);
        if (!incoming) throw new Error("Expired tab transfer");
        document.body.inert = true;
      }
      const raw = incoming ? incoming.snapshot :
        (detached ? sessionStorage : localStorage).getItem(STORE_KEY);
      const parsed = raw ? JSON.parse(raw) : null;
      if (Array.isArray(parsed) && parsed.length) {
        tabs = parsed
          .filter((t) => t && typeof t === "object")
          .map((t) => ({
            uid: typeof t.uid === "string" && t.uid ? t.uid : uid(),
            session: typeof t.session === "string" ? t.session : null,
            route:
              typeof t.route === "string" && t.route.startsWith("#/")
                ? t.route
                : "",
            workspace: typeof t.workspace === "string" ? t.workspace : "",
            workspacePending: t.workspacePending === true,
            workspaceSource:
              typeof t.workspaceSource === "string" ? t.workspaceSource : "",
            workspaceSourceUid:
              typeof t.workspaceSourceUid === "string"
                ? t.workspaceSourceUid
                : "",
          }));
        tabs.forEach(normalizeWorkspace);
      }
    } catch {
      if (detached && window.opener) window.close();
      tabs = [];
    }
    if (!tabs.length) {
      tabs = [{ uid: uid(), session: null, route: "#/", workspace: "" }];
    }
    activeUid = tabs[0].uid;
    if (incoming) incoming.tab = tabs[0];
  }

  function save(list = tabs, primary = !detached) {
    if (retiring) return false;
    list.forEach(normalizeWorkspace);
    try {
      (primary ? localStorage : sessionStorage).setItem(STORE_KEY, JSON.stringify(list));
      return true;
    } catch {
      return false; // Ordinary tabs still work, but a transfer must not commit.
    }
  }

  // --- moving a tab between windows --------------------------------------

  function showStatus(message, duration = 3000) {
    clearTimeout(copyStatusTimer);
    if (copyStatus.textContent !== message) copyStatus.textContent = message;
    if (duration) copyStatusTimer = setTimeout(() => { copyStatus.textContent = ""; }, duration);
  }

  // Moving an iframe to another document would unload it. Reopen its live
  // route instead, but keep the original until the new SPA has mounted.
  function canMove(tab, frame) {
    if (!frame || !spaReady(frame) || tab.workspacePending || !sessionScope(frame)) {
      showStatus("Wait for the tab to finish loading");
      return false;
    }
    const doc = frame.contentDocument;
    if (doc.getElementById("composer")?.value || doc.querySelector('[data-testid="composer-attachment-chip"]')) {
      showStatus("Send or clear the draft first");
      return false;
    }
    if (doc.querySelector(".files-edit-state.is-dirty") || doc.querySelector('[data-testid="settings-save"].is-dirty')) {
      showStatus("Save your changes first");
      return false;
    }
    return true;
  }

  // Keep WindowProxies, not callbacks into the document that opened us.
  // Siblings can then exchange tabs even after that document closes.
  const peers = new Set();
  function* liveStrips() {
    for (const peer of peers) {
      if (peer.closed) {
        peers.delete(peer);
        continue;
      }
      let other;
      try {
        other = peer.__coddyStrip;
      } catch {
        peers.delete(peer); // No longer the same origin.
      }
      if (other) yield { peer, strip: other };
    }
  }

  function linkWindows(child) {
    const neighbours = child.__coddyStrip.peers;
    for (const { peer, strip } of liveStrips()) {
      strip.peers.add(child);
      neighbours.add(peer);
    }
    peers.add(child);
    neighbours.add(window);
  }

  function openDetached(point) {
    const position = `,left=${point.screenX - 100},top=${point.screenY - 20}`;
    try {
      return window.open("/desktop/#detached", "_blank", `popup,width=1100,height=760${position}`);
    } catch {
      return null; // Some engines throw for a blocked popup.
    }
  }

  function detachTab(tab, point, target) {
    if (incoming || retiring || !tabs.includes(tab)) return;
    if (!target && tabs.length === 1 && !allStrips().next().done) {
      showStatus("Drop the tab on the other window's tab strip");
      return;
    }
    const pending = transfers.get(tab.uid);
    if (pending && !pending.child.closed) return;
    pending?.cancel();
    const frame = frameOf.get(tab.uid);
    if (!canMove(tab, frame)) return;
    syncFrameSessions();
    const snapshot = () => {
      const copy = { ...tab, workspace: workspaceInSourceFrame(tab) || tab.workspace };
      normalizeWorkspace(copy);
      return JSON.stringify([copy]);
    };
    const initial = snapshot();
    const scope = sessionScope(frame).scope;
    const child = target ? target.peer : openDetached(point);
    if (!child) {
      showStatus("Could not open a new window");
      return;
    }
    const valid = (route, destinationScope) => !child.closed && tabs.includes(tab) && canMove(tab, frame) &&
      scope === destinationScope && sessionScope(frame).scope === scope &&
      routeOfFrame(frame) === route && snapshot() === initial;
    const finish = (route, destinationScope, takeOver) => {
      if (transfers.get(tab.uid)?.finish !== finish) return false;
      clearTimeout(timer);
      transfers.delete(tab.uid);
      if (transfer.checked) {
        document.body.inert = false;
        if (transfer.promoting) {
          retiring = false;
          save();
        }
      }
      if (!valid(route, destinationScope)) {
        showStatus("Could not move tab");
        return false;
      }
      if (!target) linkWindows(child);
      if (target && tabs.length === 1) {
        // closeTab would create a new chat, navigate it and overwrite the
        // row the receiving window just saved for the next launch.
        const restore = () => {
          retiring = false;
          document.body.inert = false;
          save();
          showStatus("Could not transfer the window");
        };
        if (!detached && !takeOver?.(windowDriven && !systemFrame, restore)) {
          showStatus("Could not transfer the window");
          return false;
        }
        retiring = true;
        document.body.inert = true;
        if (detached || !windowDriven) closeSecondary();
        else if (systemFrame) askWindow("close-empty");
      } else {
        closeTab(tab.uid);
      }
      return true;
    };
    const cancel = () => {
      finish(null, null);
      if (child.closed) return;
      if (target) target.strip.cancel(finish, key);
      else child.close();
    };
    const timer = setTimeout(cancel, FRAME_LOAD_TIMEOUT_MS * (FRAME_LOAD_RETRIES + 1));
    const key = crypto.randomUUID();
    const offer = { snapshot: initial, scope, finish, key };
    const transfer = { child, key, finish, cancel, popup: target ? null : offer };
    if (target?.strip.send) {
      // A separate launch cannot call finish synchronously. Validate the
      // source first and hold it intact until the destination commits.
      transfer.check = (route, destinationScope) => {
        if (retiring || transfer.checked || !valid(route, destinationScope)) return null;
        transfer.checked = true;
        transfer.promoting = !detached && tabs.length === 1;
        if (transfer.promoting) retiring = true;
        document.body.inert = true;
        return { promote: transfer.promoting, native: windowDriven && !systemFrame };
      };
      transfer.complete = ok => {
        document.body.inert = false;
        if (!ok || !transfer.checked) return finish(null, null);
        clearTimeout(timer);
        transfers.delete(tab.uid);
        if (tabs.length > 1) closeTab(tab.uid);
        else if (detached || !windowDriven) closeSecondary();
        else if (systemFrame) askWindow("close-empty");
      };
      Object.assign(target.index, { screenX: point.screenX, screenY: point.screenY });
    }
    transfers.set(tab.uid, transfer);
    if (target && !target.strip.receive(offer, target.index)) {
      target.strip.clearPreview();
      cancel();
    }
  }

  window.addEventListener("pagehide", () => {
    for (const transfer of transfers.values()) {
      // KWin may deliver pagehide before the promote HTTP response reaches
      // the successor. Its prepared frame now owns the handoff.
      if (!transfer.promoting) transfer.cancel();
    }
    if (incoming && !incoming.popup) rejectTab();
  });

  window.__coddyTakeTab = (child) => {
    for (const transfer of transfers.values()) {
      if (transfer.child === child && transfer.popup) {
        return { ...transfer.popup, popup: true };
      }
    }
    return null;
  };

  // Stage a frame outside the saved list. Other tabs remain usable while it
  // loads, and cancellation must never close an existing destination window.
  function receiveTab(offer, index) {
    if (incoming || retiring || draggedTabUid) return false;
    const [tab] = JSON.parse(offer.snapshot);
    normalizeWorkspace(tab);
    if (frameOf.has(tab.uid)) return false;
    incoming = { ...offer, tab, before: tabs[index] };
    setFrameHidden(ensureFrame(tab), true);
    return true;
  }

  function rejectTab() {
    const transfer = incoming;
    incoming = null;
    if (transfer.remote) {
      clearTimeout(transfer.timer);
      document.body.inert = false;
      save();
    }
    transfer.finish(null, null);
    if (transfer.popup) window.close();
    else {
      clearPreview();
      renderFrames();
    }
  }

  // The new SPA may have read a different environment from localStorage.
  // Do not expose the session id or workspace to it before the scope check.
  function prepareTab(tab, frame) {
    if (incoming?.tab !== tab) return;
    normalizeWorkspace(tab);
    const scope = sessionScope(frame);
    if (scope?.scope !== incoming.scope) return rejectTab();
    scope.win.history.replaceState(null, "", addressOf(tab));
    incoming.prepared = true;
  }

  function acceptTab() {
    if (!incoming?.prepared) return;
    const { tab, before, popup, finish } = incoming;
    const frame = frameOf.get(tab.uid);
    const scope = sessionScope(frame);
    if (!scope || !spaReady(frame)) return;
    const next = tabs.slice();
    const index = tabs.indexOf(before);
    if (!popup) next.splice(index < 0 ? next.length : index, 0, tab);
    if (!save(next)) return rejectTab();
    if (incoming.remote) return acceptRemote(incoming, next, routeOfFrame(frame), scope.scope);
    let promotion;
    const takeOver = (nativeHandoff, restore) => {
      if (nativeHandoff && !windowDriven) return false;
      if (!save(next, true)) return false;
      if (nativeHandoff) {
        // Issue the close from the surviving window, not the one about to
        // unload. X11 moves the launcher's grabs and tray target with it.
        promotion = { result: askWindow("promote"), restore };
      } else {
        becomeMain();
      }
      return true;
    };
    if (!finish(routeOfFrame(frame), scope.scope, takeOver)) {
      if (!popup) save();
      return rejectTab();
    }
    if (promotion) {
      const transfer = incoming;
      transfer.prepared = false;
      document.body.inert = true;
      promotion.result.then(ok => {
        if (incoming !== transfer) return;
        document.body.inert = false;
        if (!ok) {
          promotion.restore();
          save();
          return rejectTab();
        }
        becomeMain();
        commitTab(next);
      });
      return;
    }
    commitTab(next);
  }

  function commitTab(next) {
    const { tab, popup } = incoming;
    clearTimeout(incoming.timer);
    incoming = null;
    if (popup) {
      window.opener = null;
      document.body.inert = false;
    } else {
      tabs = next;
      clearPreview();
      activate(tab.uid);
      window.focus();
    }
  }

  // --- the window --------------------------------------------------------

  // A popup must never send a window action to the launcher's main window.
  // history.state survives reload, unlike the script, and unlike sessionStorage
  // is not copied from the window that detached this tab.
  let windowURL = "/desktop/window";
  const shellTitle = document.title;
  let appliedFrame;
  let frameChange = Promise.resolve();

  function becomeMain() {
    detached = false;
    windowURL = "/desktop/window";
    window.history.replaceState(null, "", "/desktop/");
    watchChords();
  }

  function bindDetachedWindow() {
    const previous = window.history.state?.desktopWindow;
    const token = /^[a-f0-9]{32}$/.test(previous) ? previous : crypto.randomUUID().replaceAll("-", "");
    window.history.replaceState({ desktopWindow: token }, "");
    windowURL += "?window=" + token;
    // X11 sees the browser PID for every window. The temporary title lets
    // the launcher identify this one, then it pins the XID for later calls.
    document.title = "Coddy-" + token;
    readWindowSupport();
  }

  async function askWindow(action, extra) {
    return (await postWindow(action, extra))?.ok === true;
  }

  async function postWindow(action, extra) {
    if (detached && !windowDriven) return null;
    try {
      return await fetch(windowURL, {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action, ...(extra || {}) }),
      });
    } catch {
      return null;
    }
  }

  // The page is served the moment the surface is up and the browser maps its
  // window a second or two later, so one read at load time always answers
  // "no". It is asked again until there is a window, and then left alone.
  async function readWindowSupport(attempt = 0) {
    try {
      const res = await fetch(windowURL, {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (res.ok) {
        const body = await res.json();
        windowDriven = body && body.supported === true;
        canvasSupported = windowDriven && body.canvas_background === true;
        systemFrame = windowDriven && body.frame === "system";
        if (systemFrame) root.dataset.frame = "system";
        else delete root.dataset.frame;
        const inset =
          systemFrame && Number.isFinite(body.left_inset)
            ? Math.max(0, body.left_inset)
            : 0;
        if (systemFrame) root.style.setProperty("--window-left-inset", `${inset}px`);
        else root.style.removeProperty("--window-left-inset");
      }
    } catch {
      windowDriven = false;
    }
    if (detached && (windowDriven || attempt >= 5)) document.title = shellTitle;
    if (detached && windowDriven) await applyDetachedFrame();
    syncWindowButtons();
    if (windowDriven) {
      if (canvasSupported) syncTheme();
      if (!menu.hidden) renderMenu();
      syncWindowShape();
      return;
    }
    if (attempt < (detached ? 5 : 40)) {
      setTimeout(() => readWindowSupport(attempt + 1), detached ? 200 : 500);
    }
  }

  function applyDetachedFrame() {
    if (!detached || !windowDriven) return;
    frameChange = frameChange.then(async () => {
      const framed = settings.framed;
      if (appliedFrame === framed) return;
      if (await askWindow(framed ? "decorate" : "undecorate")) {
        appliedFrame = framed;
        delete settingsError.framed;
      } else {
        settingsError.framed = "Could not change the system frame";
        showStatus(settingsError.framed);
      }
    });
    return frameChange;
  }

  // Minimise, maximise and close belong to the bar only while the bar is the
  // title bar. A strip that drew a close nothing answers would be worse than a
  // system frame, and a strip that drew all three beside the manager's own
  // would be two sets of the same buttons.
  function syncWindowButtons() {
    const buttonsWereHidden = windowButtons.hidden;
    const wasFramed = root.dataset.framed;
    if (systemFrame) root.dataset.framed = String(settings.framed);
    else delete root.dataset.framed;
    windowButtons.hidden = !windowDriven || settings.framed || systemFrame;
    syncResizeEdges();
    if (buttonsWereHidden !== windowButtons.hidden || wasFramed !== root.dataset.framed) {
      layoutStrip();
      revealActiveTab();
    }
  }

  function syncResizeEdges() {
    resizeEdges.hidden =
      !windowDriven ||
      settings.framed ||
      systemFrame ||
      root.dataset.window === "maximised";
  }

  // The window's own corners are cut by the launcher while it floats and left
  // square while it fills the screen; this is the page keeping to the same
  // shape, so it never paints into a corner that was cut away.
  //
  // Whether the window is maximised is read off its size rather than asked for:
  // with no frame the window is exactly as big as the page, so a window that
  // covers the screen's working area is a maximised one, and the browser
  // reports a resize for every change of it.
  function syncWindowShape() {
    if (!windowDriven) return;
    const filled =
      Math.abs(window.outerWidth - screen.availWidth) <= 2 &&
      Math.abs(window.outerHeight - screen.availHeight) <= 2;
    const state = filled ? "maximised" : "floating";
    if (root.dataset.window !== state) root.dataset.window = state;
    syncResizeEdges();
  }

  // The launcher lets KWin drive the interactive move for edge tiling. Other
  // backends use the captured pointer deltas until the button comes up.
  function dragWindowFrom(e) {
    if (!windowDriven || e.button !== 0) return;
    const zone = e.currentTarget;
    const startX = e.screenX;
    const startY = e.screenY;
    let dragging = false;
    let began = false;
    // The start of the gesture, once asked for: everything that ends it waits
    // on this, so a release while it is still in flight cannot leave the
    // window thinking a drag is open.
    let begun = null;
    let pending = null;
    let frame = 0;

    const send = () => {
      frame = 0;
      // Nothing is sent until the window has answered that it knows where the
      // drag began. The two are separate requests and the browser may deliver
      // them in either order: a move that overtook the start used to be
      // measured from wherever the last drag left the window, which threw the
      // window sideways for a frame or two before the start landed and put it
      // right. The window refuses such a move; the page does not send one.
      if (!began || !pending) return;
      const [dx, dy] = pending;
      pending = null;
      return askWindow("move-by", { x: dx, y: dy });
    };

    const onMove = (m) => {
      const dx = m.screenX - startX;
      const dy = m.screenY - startY;
      if (!dragging) {
        if (
          Math.abs(dx) < DRAG_THRESHOLD_PX &&
          Math.abs(dy) < DRAG_THRESHOLD_PX
        ) {
          return;
        }
        dragging = true;
        // Where the pointer took hold, so a window the window manager has
        // pinned - maximised, or tiled against an edge - can be let loose and
        // put back under the pointer instead of jumping out from under it.
        begun = askWindow("move-begin", { x: startX, y: startY }).then((ok) => {
          began = ok;
          // The pointer has been moving while this was in flight, and the last
          // place it reached is where the window belongs.
          if (ok && pending && !frame) frame = requestAnimationFrame(send);
          return ok;
        });
      }
      // One move per frame: a pointer reports far more often than a window
      // needs to be put somewhere, and every report is a request.
      pending = [dx, dy];
      if (!frame) frame = requestAnimationFrame(send);
    };

    const stop = () => {
      if (frame) cancelAnimationFrame(frame);
      // The gesture is ended in the order it was made: after the start it was
      // waiting on, and after the last move it asked for. Three independent
      // requests would be delivered in any order the browser liked - the last
      // move answered 409 because the gesture was already closed, or a
      // move-begin landing after the end and leaving one open for good.
      if (begun) {
        begun
          .then(() => send())
          .then(() => askWindow("move-end"))
          .then(() => announce())
          .catch(() => {
            /* the window is gone, and so is the drag */
          });
      }
      zone.removeEventListener("pointermove", onMove);
      zone.removeEventListener("pointerup", stop);
      zone.removeEventListener("pointercancel", stop);
      try {
        zone.releasePointerCapture(e.pointerId);
      } catch {
        /* the capture may already be gone */
      }
    };

    try {
      // With the pointer captured every move and the release come here, even
      // when the window slides out from under the pointer.
      zone.setPointerCapture(e.pointerId);
    } catch {
      /* without capture the listeners below still see most of the gesture */
    }
    zone.addEventListener("pointermove", onMove);
    zone.addEventListener("pointerup", stop);
    zone.addEventListener("pointercancel", stop);
  }

  function resizeWindowFrom(e) {
    if (!windowDriven || e.button !== 0) return;
    e.preventDefault();
    const zone = e.currentTarget;
    const direction = zone.dataset.direction;
    const startX = e.screenX;
    const startY = e.screenY;
    let began = false;
    let pending = null;
    let draining = null;
    let frame = 0;

    const send = () => {
      frame = 0;
      if (!began || draining) return draining;
      if (!pending) return null;
      // One request at a time. Pointer moves only replace the delta waiting
      // in this drain, so the last one is sent after the request in flight,
      // and stop can await the whole queue before ending the gesture.
      draining = (async () => {
        while (pending) {
          const [dx, dy] = pending;
          pending = null;
          await askWindow("resize-by", { direction, x: dx, y: dy });
        }
      })().finally(() => {
        draining = null;
      });
      return draining;
    };
    const begun = postWindow("resize-begin", { direction }).then((res) => {
      // KWin follows the physical button all the way to release. Do not
      // race its synchronized resize with queued browser geometry requests.
      if (!res?.ok || res.headers?.get("X-Coddy-Resize") === "native") {
        cleanup();
        return false;
      }
      began = true;
      if (pending && !frame) frame = requestAnimationFrame(send);
      return true;
    });
    const onMove = (m) => {
      pending = [m.screenX - startX, m.screenY - startY];
      if (!frame) frame = requestAnimationFrame(send);
    };
    const stop = async () => {
      cleanup();
      if (await begun) {
        await send();
        await askWindow("move-end");
      }
    };
    const cleanup = () => {
      if (frame) cancelAnimationFrame(frame);
      zone.removeEventListener("pointermove", onMove);
      zone.removeEventListener("pointerup", stop);
      zone.removeEventListener("pointercancel", stop);
      try {
        zone.releasePointerCapture(e.pointerId);
      } catch {
        /* the capture may already be gone */
      }
    };
    try {
      zone.setPointerCapture(e.pointerId);
    } catch {
      /* without capture the listeners below still see most of the gesture */
    }
    zone.addEventListener("pointermove", onMove);
    zone.addEventListener("pointerup", stop);
    zone.addEventListener("pointercancel", stop);
  }

  // A link out of Coddy opens in this machine's own browser.
  //
  // Clicked inside a frame, a link to another site loads that site into the
  // frame: a page from the internet under a tab strip, with no address bar,
  // no back button and no way out but closing the tab. It is handed to the
  // desktop's own opener instead, which is where a person expects a link to
  // go. Coddy's own addresses are not links out and stay in the window.
  function linkAt(e) {
    // Not `e.target instanceof Element`: the target belongs to the frame's
    // document and this script runs in the strip's, and every document has
    // constructors of its own, so the check is false for every element of
    // every chat. What is asked instead is whether the node can answer the
    // question.
    const target = e.target;
    return target && typeof target.closest === "function"
      ? target.closest("a[href]")
      : null;
  }

  function watchLinks(doc) {
    doc.addEventListener(
      "click",
      (e) => {
        if (e.defaultPrevented || e.button !== 0) return;
        const anchor = linkAt(e);
        if (!anchor) return;
        let url;
        try {
          url = new URL(anchor.getAttribute("href") || "", doc.baseURI);
        } catch {
          return;
        }
        if (url.protocol !== "http:" && url.protocol !== "https:") return;
        if (url.origin === location.origin) {
          if (e.ctrlKey || e.metaKey) openRouteTab(e, anchor, url);
          return;
        }
        if (e.metaKey) return;
        e.preventDefault();
        openOutside(url.href);
      },
      true,
    );
    // In Chromium's application mode the default for a middle click is a new
    // browser window. Coddy has its own tab strip, so an in-app route belongs
    // there instead. Stopping the default also keeps that window from opening.
    doc.addEventListener(
      "auxclick",
      (e) => {
        if (e.defaultPrevented || e.button !== 1) return;
        const anchor = linkAt(e);
        if (!anchor) return;
        let url;
        try {
          url = new URL(anchor.getAttribute("href") || "", doc.baseURI);
        } catch {
          return;
        }
        if (url.origin === location.origin) openRouteTab(e, anchor, url);
      },
      true,
    );
  }

  function openRouteTab(e, anchor, url) {
    if (url.pathname !== "/" || !url.hash.startsWith("#/")) return;
    e.preventDefault();
    if (anchor.matches('[data-testid="nav-new-chat"]')) {
      void openNewChatTab(url.hash);
    } else {
      openTab("", url.hash);
    }
  }

  async function openOutside(url) {
    try {
      await fetch("/desktop/open", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ url }),
      });
    } catch {
      /* nothing opens, and the window is where it was */
    }
  }

  // --- frames -------------------------------------------------------------

  // The HTML shell firing load is not the SPA being ready: its module may
  // still have failed before React mounted anything into #root. Only a
  // mounted application proves that this frame no longer needs recovery.
  function spaReady(frame) {
    try {
      const root = frame.contentDocument.getElementById("root");
      return Boolean(root && root.childElementCount > 0);
    } catch {
      return false;
    }
  }

  const addressOf = (tab) => {
    // Neither a transferred route nor a workspace may supply the frame's origin.
    const url = new URL("/", location.origin);
    if (!sessionTab(tab) && tab.workspace) url.searchParams.set("desktop_workspace", tab.workspace);
    if (!sessionTab(tab) && tab.workspacePending) url.searchParams.set("desktop_workspace_pending", "1");
    url.hash = tab.session && (!tab.route || tab.route === "#/")
      ? "#/s/" + tab.session
      : typeof tab.route === "string" && tab.route.startsWith("#/")
        ? tab.route
        : tab.session ? "#/s/" + tab.session : "#/";
    return url.href;
  };

  function routeOfFrame(frame) {
    try {
      const location = frame.contentWindow.location;
      if (location.href === "about:blank") return null;
      const hash = location.hash || "";
      if (!hash || hash === "#") return "#/";
      return hash.startsWith("#/") ? hash : "#/";
    } catch {
      return null;
    }
  }

  function ensureFrame(tab) {
    let frame = frameOf.get(tab.uid);
    if (frame) return frame;
    frame = document.createElement("iframe");
    frame.title = "Chat";
    if (incoming?.tab === tab) {
      frame.addEventListener("coddy:session-scope-ready", () => prepareTab(tab, frame));
    }
    frame.addEventListener("load", () => {
      try {
        if (frame.contentWindow.location.href === "about:blank") return;
      } catch {
        /* a frame that cannot be read is still given its load handling */
      }
      // The document can load before React mounts. Its keyboard and link
      // handlers must already work even while the readiness watchdog waits.
      onFrameLoad(tab.uid, frame);
      if (!spaReady(frame)) return;
      clearFrameLoadTimer(tab.uid);
      frameLoadAttempts.set(tab.uid, 0);
    });
    frame.addEventListener("error", () => retryFrame(tab.uid, frame));
    frameOf.set(tab.uid, frame);
    frames.appendChild(frame);
    navigateFrame(tab, frame);
    return frame;
  }

  function clearFrameLoadTimer(tabUid) {
    clearTimeout(frameLoadTimers.get(tabUid));
    frameLoadTimers.delete(tabUid);
  }

  function navigateFrame(tab, frame) {
    clearFrameLoadTimer(tab.uid);
    const staging = incoming?.tab === tab;
    if (staging) incoming.prepared = false;
    frame.src = staging ? "/" : addressOf(tab);
    frameLoadTimers.set(
      tab.uid,
      setTimeout(() => retryFrame(tab.uid, frame), FRAME_LOAD_TIMEOUT_MS),
    );
  }

  function retryFrame(tabUid, frame) {
    clearFrameLoadTimer(tabUid);
    const tab = incoming?.tab.uid === tabUid ? incoming.tab : tabs.find((t) => t.uid === tabUid);
    if (!tab || frameOf.get(tabUid) !== frame) return;
    if (spaReady(frame)) {
      frameLoadAttempts.set(tabUid, 0);
      watchTurnStarts(tabUid, frame);
      return;
    }
    const attempts = frameLoadAttempts.get(tabUid) || 0;
    if (attempts >= FRAME_LOAD_RETRIES) return;
    frameLoadAttempts.set(tabUid, attempts + 1);
    navigateFrame(tab, frame);
  }

  // A frame tells this page which session it is on through its own address,
  // which is cheaper and more reliable than asking the chat: the SPA writes
  // the session into the hash as soon as a new conversation has one.
  //
  // Three answers, not two. An id is the chat behind the tab. The empty string
  // is the new-chat route, written as #/ or by removing the hash, where there
  // is no chat yet and the tab has to say so - a tab that kept the name of the
  // chat somebody has just navigated away from is the bug this distinction
  // exists for. And null is every address that says nothing about a chat at
  // all - Settings, the scheduler, the documentation - where the tab keeps the
  // name it had.
  function sessionOfFrame(frame) {
    try {
      const location = frame.contentWindow.location;
      if (location.href === "about:blank") return null;
      const hash = location.hash || "";
      if (!hash || hash === "#") return "";
      const m = hash.match(/^#\/s\/([A-Za-z0-9_-]+)/);
      if (m) return m[1];
      if (hash === "#/" || hash.startsWith("#/draft/")) {
        return "";
      }
      return null;
    } catch {
      return null;
    }
  }

  // Take the chat every frame has moved to, and answer whether any of them
  // moved at all.
  //
  // The hashchange event is not enough on its own, and the reason is in the
  // SPA: a brand-new conversation is given its id with history.replaceState,
  // which fires no event, so a tab would stay called "New chat" after the chat
  // in it had a name. The frames are same-origin, so their addresses are read
  // on a beat as well - one property read per tab, and it catches every way of
  // navigating, event or no event.
  const frameLabels = new WeakMap();
  function syncFrameSessions() {
    acceptTab();
    if (incoming?.popup) return false;
    let moved = false;
    let titleChanged = false;
    for (const tab of tabs) {
      const frame = frameOf.get(tab.uid);
      if (!frame) continue;
      const route = routeOfFrame(frame);
      if (route !== null && route !== (tab.route || "#/")) {
        tab.route = route;
        moved = true;
      }
      const session = sessionOfFrame(frame);
      if (session !== null && session !== (tab.session || "")) {
        tab.session = session;
        rows.delete(tab.uid);
        moved = true;
      }
      normalizeWorkspace(tab);
      const label = labelOf(tab);
      if (frameLabels.get(tab) !== label) {
        frameLabels.set(tab, label);
        titleChanged = true;
      }
    }
    if (!moved) {
      if (titleChanged) renderStrip();
      return titleChanged;
    }
    save();
    renderStrip();
    // A chat is named after its first message, and that message is being saved
    // as this page learns the session exists, so the first read can
    // legitimately come back without a title. One more read shortly after is
    // the difference between a tab called "Chat" for ten seconds and a tab
    // that is named as soon as there is a name.
    refreshSessions();
    setTimeout(refreshSessions, TITLE_SETTLE_MS);
    return true;
  }

  function watchTurnStarts(tabUid, frame) {
    const win = frame.contentWindow;
    if (win.__coddyDesktopActivityWrapped) return;
    const originalFetch = win.fetch;
    win.fetch = (...args) => {
      try {
        const input = args[0];
        const init = args[1];
        const raw = typeof input === "string" ? input : input?.url;
        const url = new URL(raw, win.location.href);
        const method = (
          init?.method || (typeof input === "object" && input?.method) || "GET"
        ).toUpperCase();
        if (
          method === "POST" &&
          url.origin === location.origin &&
          url.pathname === "/v1/responses"
        ) {
          locallyBusy.set(tabUid, Date.now());
          renderStrip();
          const response = originalFetch.apply(win, args);
          refreshSessions();
          return response;
        }
      } catch {
        /* an unusual request still goes through unchanged */
      }
      return originalFetch.apply(win, args);
    };
    win.__coddyDesktopActivityWrapped = true;
  }

  function onFrameLoad(tabUid, frame) {
    const sync = () => {
      if (incoming?.tab.uid === tabUid) acceptTab();
      if (!tabs.some((t) => t.uid === tabUid)) return;
      if (!syncFrameSessions()) renderStrip();
    };
    try {
      watchTurnStarts(tabUid, frame);
      frame.contentWindow.addEventListener("hashchange", sync);
      // A key pressed inside a frame is delivered to that frame's document and
      // never reaches this one, so the handler is attached there as well. It
      // is allowed because the frame is same-origin, and it has to happen on
      // every load because a navigation replaces the document.
      frame.contentDocument.addEventListener("keydown", onKeyDown);
      // A click in the chat closes the menu the way a click on the bar does.
      // It needs saying twice because a pointer event inside a frame is
      // delivered to that frame's document and stops there.
      frame.contentDocument.addEventListener("pointerdown", closeMenu);
      // A link to another site goes to this machine's own browser rather than
      // into the frame, and that is said per document for the same reason.
      watchLinks(frame.contentDocument);
      // A theme, the simplified mode or a wallpaper chosen in this chat belongs
      // to the window, so the choice is carried to every other tab (spreadLook)
      // rather than left in the document it was made in.
      watchLook(frame);
      // The chat that has just loaded is where the strip's own colours come
      // from, so the bar follows the theme of the window's first chat.
      syncTheme();
    } catch {
      /* a frame that will not be read from still shows its chat */
    }
    sync();
  }

  // --- the strip ----------------------------------------------------------

  function labelOf(tab) {
    if (!tab.session) return "New chat";
    try {
      const data = frameOf.get(tab.uid)?.contentDocument?.documentElement?.dataset;
      if (data?.coddyDesktopSession === tab.session && data.coddyDesktopTitle) {
        return data.coddyDesktopTitle;
      }
    } catch {
      // A frame that cannot be read falls back to the session list.
    }
    const row = rows.get(tab.uid);
    return (row && row.title) || "Chat";
  }

  // The state of the chat behind a tab, read off the session list exactly as
  // the History list reads it (sessions/sessionRowActivity.ts), including the
  // order the marks come in: work first, then a prompt waiting for a person,
  // then a failure, then an answer nobody has seen. The tab in front is the
  // one being read, so it carries neither an unread mark nor an unseen failure.
  const STATES = {
    busy: "Working",
    permission: "Permission required",
    question: "Question pending",
    error: "The last turn failed",
    "error-seen": "The last turn failed",
    unread: "Finished, not read yet",
    idle: "Finished",
  };

  function stateOf(tab) {
    const row = tab.session ? rows.get(tab.uid) : null;
    // A prompt that waits for the operator outranks the busy mark a send just
    // set: the mark lives for the whole turn, and a waited turn is exactly
    // when the question sign has to show.
    if (row && row.permissionPending) return "permission";
    if (row && row.questionPending) return "question";
    if (locallyBusy.has(tab.uid)) return "busy";
    if (!row) return "idle";
    if (row.turnActive || (row.backgroundRunning || 0) > 0) return "busy";
    const inFront = tab.uid === activeUid;
    const failed = row.lastErrorSeq || 0;
    if (failed > 0) {
      return !inFront && failed > (row.readActivitySeq || 0)
        ? "error"
        : "error-seen";
    }
    if (!inFront && row.unreadComplete) return "unread";
    return "idle";
  }

  function stateDot(tab, span) {
    const state = stateOf(tab);
    if (span.className === "dot is-" + state) return;
    span.className = "dot is-" + state;
    span.setAttribute("role", "img");
    span.setAttribute("aria-label", STATES[state]);
    span.title = STATES[state];
    if (state === "permission" || state === "question") {
      span.textContent = "?";
    } else {
      span.textContent = "";
    }
  }

  // Transform the buttons, not the DOM order. The captured button stays
  // attached and the untransformed slots remain stable throughout the drag.
  function slideTab(button, x, grab) {
    const buttons = [...strip.children];
    const from = buttons.indexOf(button);
    const width = button.getBoundingClientRect().width;
    const pitch = width + (parseFloat(getComputedStyle(strip).columnGap) || 0);
    const start = strip.getBoundingClientRect().left - strip.scrollLeft;
    const left = Math.max(0, Math.min(x - start - grab * width, (buttons.length - 1) * pitch));
    const to = Math.round(left / pitch);
    buttons.forEach((item, i) => {
      let shift = 0;
      if (i === from) shift = left - from * pitch;
      else if (i >= to && i < from) shift = pitch;
      else if (i <= to && i > from) shift = -pitch;
      const transform = shift ? `translateX(${shift}px)` : "";
      if (item.style.transform !== transform) item.style.transform = transform;
    });
    return to;
  }

  let preview = null;
  function clearPreview() {
    if (!preview) return;
    preview.remove();
    preview = null;
    renderStrip();
  }

  function previewTab(button, x, grab) {
    if (!preview) {
      preview = button.cloneNode(true);
      preview.style.visibility = "";
      preview.setAttribute("aria-hidden", "true");
      preview.inert = true;
      strip.appendChild(preview);
    }
    return slideTab(preview, x, grab);
  }

  // Browser screen coordinates use desktop pixels. Page zoom changes the
  // viewport, not outerWidth, so convert a hit back to the strip's CSS pixels.
  function stripBounds() {
    if (document.visibilityState === "hidden") return null;
    const bar = titleBar.getBoundingClientRect();
    const scale = windowDriven && !systemFrame && !settings.framed ? window.outerWidth / window.innerWidth : 1;
    const side = (window.outerWidth - window.innerWidth * scale) / 2;
    return { left: window.screenX + side + bar.left * scale,
      top: window.screenY + window.outerHeight - window.innerHeight * scale - side + bar.top * scale,
      width: bar.width * scale, height: bar.height * scale, scale };
  }

  function stripX(bounds, point) {
    if (!bounds) return null;
    const x = point.screenX - bounds.left;
    const y = point.screenY - bounds.top;
    return x >= 0 && x < bounds.width && y >= -3 && y <= bounds.height + 8 ? x / bounds.scale : null;
  }

  function hitStrip(point) {
    if (incoming || retiring || draggedTabUid) return null;
    return stripX(stripBounds(), point);
  }

  const desktopStrip = window.__coddyStrip = {
    id: crypto.randomUUID(), peers, hitStrip, previewTab, clearPreview, receive: receiveTab, readSettings, adoptWindow,
    cancel(finish) { if (incoming?.finish === finish) rejectTab(); },
    focused: Date.now(),
  };
  window.addEventListener("focus", () => { desktopStrip.focused = Date.now(); });
  // Separate --app launches have no opener and Chromium puts them in
  // different browsing context groups. Discovery carries only geometry.
  // Each document has a fresh inbox for directed drag and transfer messages.
  const neighbours = new Map();
  const pendingReplies = new Map();
  const bus = typeof BroadcastChannel === "function" ? new BroadcastChannel("coddy.desktop.strips") : null;
  const inbox = bus && new BroadcastChannel("coddy.desktop.strip." + desktopStrip.id);

  function* allStrips() {
    const direct = new Set();
    for (const entry of liveStrips()) {
      direct.add(entry.strip.id);
      yield entry;
    }
    for (const [id, entry] of neighbours) {
      if (!direct.has(id)) yield entry;
    }
  }

  let stripOnline = true;
  function announce(kind = "position") {
    if (!bus || !stripOnline) return;
    bus.postMessage({ kind, id: desktopStrip.id, focused: desktopStrip.focused, bounds: stripBounds() });
  }

  function askStrip(remote, kind, payload) {
    return new Promise(resolve => {
      const token = crypto.randomUUID();
      const timer = setTimeout(() => {
        pendingReplies.delete(token);
        resolve(null);
      }, 4000);
      pendingReplies.set(token, { remote, reply(value) {
        clearTimeout(timer);
        pendingReplies.delete(token);
        resolve(value);
      } });
      remote.send(kind, { ...payload, token });
    });
  }

  function remoteStrip(id) {
    const port = new BroadcastChannel("coddy.desktop.strip." + id);
    const peer = { closed: false };
    const remote = {
      id, peer, port,
      send(kind, data = {}) {
        if (!peer.closed) port.postMessage({ ...data, kind, from: desktopStrip.id });
      },
      hitStrip(point) { return stripX(remote.bounds, point); },
      previewTab(button, x, grab) {
        remote.send("preview", { label: button.children[1].textContent, x, grab });
        return { x, grab };
      },
      clearPreview() { remote.send("clear"); },
      readSettings() { remote.send("settings"); },
      adoptWindow(native) { return askStrip(remote, "adopt", { native }); },
      receive(offer, point) {
        remote.send("offer", { key: offer.key, scope: offer.scope, snapshot: offer.snapshot, point });
        return true;
      },
      cancel(_, key) { remote.send("cancel", { key }); },
    };
    return { peer, strip: remote };
  }

  function answerStrip({ data: msg }) {
    const remote = neighbours.get(msg.from)?.strip;
    if (!remote) return;
    const reply = value => remote.send("reply", { token: msg.token, value });
    switch (msg.kind) {
      case "reply": {
        const pending = pendingReplies.get(msg.token);
        if (pending?.remote === remote) pending.reply(msg.value);
        break;
      }
      case "settings": readSettings(); break;
      case "adopt": adoptWindow(msg.native).then(reply); break;
      case "preview": {
        if (incoming || draggedTabUid || retiring) return;
        if (!preview) {
          const view = createTabButton({});
          view.label.textContent = msg.label;
          view.button.classList.add("is-dragging");
          view.button.inert = true;
          view.button.setAttribute("aria-hidden", "true");
          preview = view.button;
          strip.appendChild(preview);
        }
        preview.dataset.sender = msg.from;
        slideTab(preview, msg.x, msg.grab);
        break;
      }
      case "clear":
        if (!incoming && preview?.dataset.sender === msg.from) clearPreview();
        break;
      case "offer": {
        const x = hitStrip(msg.point);
        const index = x != null && preview?.dataset.sender === msg.from ? slideTab(preview, x, msg.point.grab) : -1;
        const finish = ok => remote.send("done", { key: msg.key, ok: !!ok });
        if (index < 0 || !receiveTab({ ...msg, remote, finish }, index)) {
          if (!incoming) clearPreview();
          finish(false);
        } else {
          const transfer = incoming;
          transfer.timer = setTimeout(() => {
            if (incoming === transfer) rejectTab();
          }, FRAME_LOAD_TIMEOUT_MS * (FRAME_LOAD_RETRIES + 1));
        }
        break;
      }
      case "cancel":
        if (incoming?.remote === remote && incoming.key === msg.key) rejectTab();
        break;
      case "check":
      case "done": {
        const transfer = [...transfers.values()].find(t => t.key === msg.key && t.child === remote.peer);
        if (msg.kind === "check") reply(transfer?.check(msg.route, msg.scope));
        else transfer?.complete(msg.ok);
        break;
      }
    }
  }

  async function acceptRemote(transfer, next, route, scope) {
    transfer.prepared = false;
    document.body.inert = true;
    const result = await askStrip(transfer.remote, "check", { key: transfer.key, route, scope });
    if (transfer !== incoming) return;
    let ok = !!result;
    if (ok && result.promote) {
      ok = (!result.native || windowDriven) && save(next, true);
      if (ok && result.native) ok = await askWindow("promote");
      if (incoming !== transfer) return;
      if (ok) becomeMain();
    }
    document.body.inert = false;
    if (!ok) return rejectTab();
    commitTab(next);
    transfer.finish(true);
  }

  if (bus) {
    inbox.onmessage = answerStrip;
    bus.onmessage = event => {
      const msg = event?.data;
      // A reload replaces this script but preserves the WindowProxy.
      if (!msg || msg.kind === "hello") {
        for (const { strip } of liveStrips()) strip.peers.add(window);
      }
      if (!msg?.id || msg.id === desktopStrip.id) return;
      if (msg.kind === "bye") {
        const entry = neighbours.get(msg.id);
        if (entry) {
          entry.peer.closed = true;
          entry.strip.port.close();
          neighbours.delete(msg.id);
          if (preview?.dataset.sender === msg.id && !incoming) clearPreview();
        }
        return;
      }
      if (!neighbours.has(msg.id)) neighbours.set(msg.id, remoteStrip(msg.id));
      const remote = neighbours.get(msg.id).strip;
      remote.bounds = msg.bounds;
      remote.focused = msg.focused;
      if (msg.kind === "hello" || msg.kind === "locate") announce();
    };
    window.addEventListener("pagehide", () => {
      // Chromium can fire visibilitychange after pagehide. A late position
      // would register this closed window again as a possible successor.
      announce("bye");
      stripOnline = false;
    });
    window.addEventListener("pageshow", () => {
      if (stripOnline) return;
      stripOnline = true;
      announce("hello");
    });
    window.addEventListener("resize", () => announce());
    window.addEventListener("focus", () => announce());
    document.addEventListener("visibilitychange", () => announce());
    announce("hello");
  }

  function otherStrip(point) {
    if (point.clientX >= 0 && point.clientX < window.innerWidth &&
        point.clientY >= 0 && point.clientY < window.innerHeight) return null;
    let target = null;
    for (const { peer, strip } of allStrips()) {
      const x = strip.hitStrip(point);
      if (x != null && (!target || strip.focused > target.strip.focused)) {
        target = { peer, strip, x };
      }
    }
    return target;
  }

  function moveTab(tabUid, index) {
    const from = tabs.findIndex((t) => t.uid === tabUid);
    if (from < 0) return;
    const keepActiveInView = tabUid === activeUid || activeTabOffset() === 0;
    const tab = tabs[from];
    tabs.splice(from, 1);
    index = Math.max(0, Math.min(index, tabs.length));
    tabs.splice(index, 0, tab);
    save();
    renderStrip();
    if (keepActiveInView) revealActiveTab();
  }

  function dragTabFrom(e, tab, button) {
    if (e.button !== 0 || e.target.closest(".close") || draggedTabUid || preview) return;
    trailingClick = null;
    const startX = e.clientX;
    const bounds = button.getBoundingClientRect();
    const grab = (startX - bounds.left) / bounds.width;
    const outside = (m) => m.clientY < bounds.top - DETACH_GAP_PX ||
      m.clientY > bounds.bottom + DETACH_GAP_PX ||
      m.clientX < -DETACH_GAP_PX || m.clientX > window.innerWidth + DETACH_GAP_PX;
    let didDrag = false;
    let target = null;
    let index = -1;
    try {
      button.setPointerCapture(e.pointerId);
    } catch {
      return;
    }
    draggedTabUid = tab.uid;
    announce("locate");

    const onMove = (m) => {
      const next = otherStrip(m);
      if (!didDrag) {
        if (!next && !outside(m) && Math.abs(m.clientX - startX) < TAB_DRAG_THRESHOLD_PX) return;
        didDrag = true;
        // Drag the tab, not its iframe. A background chat should not flash
        // into view only to disappear again on cancellation or handoff.
        button.classList.add("is-dragging");
      }
      if (target && target.strip !== next?.strip) target.strip.clearPreview();
      target = next;
      if (target) target.index = target.strip.previewTab(button, target.x, grab);
      const away = target || outside(m);
      button.style.visibility = target ? "hidden" : "";
      index = slideTab(button, m.clientX, grab);
      showStatus(away && !target ? "Release to move tab to new window" : "", 0);
    };

    const stop = (m, drop) => {
      // A quick cross-window drop can arrive before the first pointermove.
      if (drop && (didDrag || otherStrip(m))) onMove(m);
      button.removeEventListener("pointermove", onMove);
      button.removeEventListener("pointerup", onUp);
      button.removeEventListener("pointercancel", onCancel);
      button.removeEventListener("lostpointercapture", onCancel);
      window.removeEventListener("pagehide", onCancel);
      document.removeEventListener("keydown", onEscape);
      try {
        button.releasePointerCapture(e.pointerId);
      } catch {
        /* the capture may already be gone */
      }
      draggedTabUid = null;
      if (!didDrag) {
        requestAnimationFrame(renderStrip);
        return;
      }
      button.classList.remove("is-dragging");
      button.style.visibility = "";
      if (drop) trailingClick = button;
      if (!drop) target?.strip.clearPreview();
      showStatus("", 0);
      if (drop && !target && !outside(m) && m.clientY >= bounds.top && m.clientY <= bounds.bottom) {
        activeUid = tab.uid;
        moveTab(tab.uid, index);
        renderFrames();
        return;
      }
      renderStrip();
      if (drop && (target || outside(m))) {
        detachTab(tab, m, target);
        if (!transfers.has(tab.uid)) target?.strip.clearPreview();
      }
    };
    const onUp = (m) => stop(m, true);
    const onCancel = (m) => stop(m, false);
    const onEscape = (key) => { if (key.key === "Escape") onCancel(key); };
    button.addEventListener("pointermove", onMove);
    button.addEventListener("pointerup", onUp);
    button.addEventListener("pointercancel", onCancel);
    button.addEventListener("lostpointercapture", onCancel);
    document.addEventListener("keydown", onEscape);
    window.addEventListener("pagehide", onCancel);
  }

  const tabButtons = new WeakMap();
  let trailingClick = null;

  function createTabButton(tab) {
    const button = document.createElement("button");
    button.type = "button";
    button.classList.add("tab");
    button.setAttribute("role", "tab");
    const dot = document.createElement("span");
    button.appendChild(dot);
    const label = document.createElement("span");
    label.className = "label";
    button.appendChild(label);
    const close = document.createElement("button");
    close.type = "button";
    close.className = "close";
    close.textContent = "×";
    close.title = "Close this chat (Ctrl+W)";
    close.setAttribute("aria-label", "Close tab");
    close.addEventListener("click", (e) => {
      e.stopPropagation();
      closeTab(tab.uid);
    });
    button.appendChild(close);

    button.addEventListener("pointerdown", (e) => dragTabFrom(e, tab, button));
    button.addEventListener("click", (event) => {
      // Some engines send a pointer click immediately after a drop.
      // A fresh press or keyboard activation must still work.
      if (trailingClick === button && event.detail) {
        trailingClick = null;
        return;
      }
      if (button.parentElement === strip) activate(tab.uid);
    });
    button.addEventListener("auxclick", (e) => {
      if (e.button !== 1) return;
      e.preventDefault();
      if (tabs.length > 1) closeTab(tab.uid);
      else if (tabs[0] === tab) closeLastWindow();
    });
    const view = { button, dot, label };
    tabButtons.set(tab, view);
    return view;
  }

  function renderStrip() {
    if (draggedTabUid || preview || retiring) return;
    // Polling for activity must not replace the row, restart animations,
    // lose focus or invalidate the button under a pressed pointer.
    tabs.forEach((tab, index) => {
      const { button, dot, label } = tabButtons.get(tab) || createTabButton(tab);
      const selected = String(tab.uid === activeUid);
      if (button.getAttribute("aria-selected") !== selected) button.setAttribute("aria-selected", selected);
      if (button.style.transform) button.style.transform = "";
      stateDot(tab, dot);
      const text = labelOf(tab);
      if (label.textContent !== text) label.textContent = text;
      const title = text + (index < 9 ? ` (Ctrl+${index + 1})` : "");
      if (button.title !== title) button.title = title;
      const current = strip.children[index];
      if (current !== button) strip.insertBefore(button, current || null);
    });
    while (strip.children.length > tabs.length) strip.children[tabs.length].remove();
    syncScrollButtons();
  }

  // Keep the live document and its scroll position, but don't reflow every
  // background chat on each step of a window resize. CSS sizes the active one.
  function setFrameHidden(frame, hidden) {
    if (frame.hidden === hidden) return;
    const width = hidden ? `${frames.clientWidth}px` : "";
    const height = hidden ? `${frames.clientHeight}px` : "";
    frame.style.width = width;
    frame.style.height = height;
    frame.hidden = hidden;
  }

  function renderFrames() {
    tabs.forEach((tab) => {
      const frame = ensureFrame(tab);
      if (!frame) return;
      setFrameHidden(frame, tab.uid !== activeUid);
    });
    for (const [tabUid, frame] of frameOf) {
      if (incoming?.tab.uid !== tabUid && !tabs.some((t) => t.uid === tabUid)) {
        clearFrameLoadTimer(tabUid);
        frameLoadAttempts.delete(tabUid);
        frame.remove();
        frameOf.delete(tabUid);
      }
    }
  }

  function render() {
    renderStrip();
    renderFrames();
  }

  // --- walking a row too long for the bar ----------------------------------

  // With more chats than fit, the strip scrolls, and two arrows beside the
  // window's own buttons walk it. They are there only while there is somewhere
  // to walk to, and each one goes dim at its end of the row rather than
  // disappearing, so the buttons next to it do not move under the pointer.
  function syncScrollButtons() {
    const over = strip.scrollWidth - strip.clientWidth;
    if (scrollButtons.hidden !== (over <= 1)) scrollButtons.hidden = over <= 1;
    if (scrollButtons.hidden) return;
    const at = strip.scrollLeft;
    scrollLeft.disabled = at <= 1;
    scrollRight.disabled = at >= over - 1;
  }

  function scrollStrip(by) {
    // Most of a screenful, not all of it: a tab stays in sight across the
    // step, which is what tells the reader where the row went.
    strip.scrollBy({
      left: by * Math.max(120, strip.clientWidth * 0.7),
      behavior: "smooth",
    });
  }

  // Measure without the arrows on a layout change. Otherwise the arrows can
  // hold the strip in overflow even after closing enough tabs to fit them all.
  function layoutStrip() {
    const left = strip.scrollLeft;
    scrollButtons.hidden = true;
    syncScrollButtons();
    if (!scrollButtons.hidden && strip.scrollLeft !== left) {
      strip.scrollLeft = left;
      syncScrollButtons();
    }
  }

  function activeTabOffset() {
    const tab = strip.querySelector('.tab[aria-selected="true"]');
    if (!tab) return 0;
    const viewport = strip.getBoundingClientRect();
    const bounds = tab.getBoundingClientRect();
    if (bounds.left < viewport.left || bounds.width > viewport.width)
      return bounds.left - viewport.left;
    return Math.max(0, bounds.right - viewport.right);
  }

  // Move just the strip and finish before a subsequent click or resize. A
  // status repaint or a scroll event must not pull the reader back here.
  function revealActiveTab() {
    const offset = activeTabOffset();
    if (offset) strip.scrollLeft += offset;
    syncScrollButtons();
    revealedWidth = strip.clientWidth;
    // A close can land between two resizes the browser coalesces into one.
    // Recheck the layout used for the reveal, not the last resize notification.
    if (revealPending) return;
    revealPending = true;
    requestAnimationFrame(() => {
      revealPending = false;
      if (strip.clientWidth === revealedWidth) return;
      layoutStrip();
      revealActiveTab();
    });
  }

  // --- actions ------------------------------------------------------------

  function activate(tabUid) {
    if (!tabs.some((t) => t.uid === tabUid)) return;
    activeUid = tabUid;
    render();
    revealActiveTab();
    syncTheme();
    const frame = frameOf.get(tabUid);
    if (frame) {
      try {
        frame.contentWindow.focus();
      } catch {
        /* focus is a courtesy */
      }
    }
  }

  // step walks the row by one, wrapping at both ends, which is what Ctrl+Tab
  // does in every tabbed application. One tab is not a cycle of one: it stays
  // where it is.
  function step(by) {
    if (tabs.length < 2) return;
    const at = tabs.findIndex((t) => t.uid === activeUid);
    if (at < 0) return;
    const next = (at + by + tabs.length) % tabs.length;
    activate(tabs[next].uid);
  }

  function openTab(
    cwd,
    route = "#/",
    workspacePending = false,
    workspaceSource = "",
    workspaceSourceUid = "",
  ) {
    // An inherited folder belongs to the new tab. It is not a new pick and
    // must not overwrite the shared last-picked cookie.
    if (cwd && !workspacePending) rememberWorkspace(cwd);
    const match = route.match(/^#\/s\/([A-Za-z0-9_-]+)/);
    const tab = {
      uid: uid(),
      session: match ? match[1] : null,
      route,
      workspace: cwd,
      workspacePending,
      workspaceSource,
      workspaceSourceUid,
    };
    tabs.push(tab);
    activeUid = tab.uid;
    save();
    render();
    revealActiveTab();
    return tab;
  }

  function openNewChatTab(route) {
    const source = tabs.find((t) => t.uid === activeUid);
    const sourceFrame = source && frameOf.get(source.uid);
    const liveRoute = sourceFrame ? routeOfFrame(sourceFrame) : null;
    const liveSession = sourceFrame ? sessionOfFrame(sourceFrame) : null;
    const sourceSession =
      liveSession ||
      (liveRoute !== "#/" && !liveRoute?.startsWith("#/draft/")
        ? source?.session || ""
        : "");
    const fallback =
      workspaceInSourceFrame(source) ||
      (source && !sourceSession && source.workspace) ||
      rememberedWorkspace();
    // Reserve the tab in gesture order. The folder request must not activate
    // it again after the operator has moved on, nor reorder two quick clicks.
    const tab = openTab(fallback, route, true, sourceSession, source?.uid || "");
    resolveWorkspace(tab);
  }

  function workspaceInSourceFrame(tab) {
    const frame = tab && frameOf.get(tab.uid);
    if (!frame) return "";
    try {
      // A draft updates the URL before its folder preview refreshes the chip.
      if (!sessionTab(tab) && !/^#\/s\//.test(routeOfFrame(frame) || "")) {
        const handed = new URL(frame.contentWindow.location.href).searchParams.get(
          "desktop_workspace",
        );
        if (handed) return handed;
      }
      const chip = frame.contentDocument.querySelector(
        '[data-testid="composer-workspace-chip"]',
      );
      return chip?.getAttribute("title") || "";
    } catch {
      return "";
    }
  }

  function postWorkspaceResolved(tab) {
    const win = frameOf.get(tab.uid)?.contentWindow;
    if (!win || tab.workspacePending || sessionTab(tab) ||
        /^#\/s\//.test(routeOfFrame(frameOf.get(tab.uid)) || "")) return;
    try {
      win.postMessage(
        { channel: "coddy.desktop", type: "workspace-resolved", path: tab.workspace },
        location.origin,
      );
    } catch {
      // A frame in navigation asks again when its SPA mounts.
    }
  }

  function resolveWorkspace(tab) {
    void workspaceOf(tab).then((cwd) => {
      // An explicit folder or branch pick in the new tab cancels this request.
      if (!tabs.includes(tab) || !tab.workspacePending || sessionTab(tab) ||
          /^#\/s\//.test(routeOfFrame(frameOf.get(tab.uid)) || "")) return;
      const previous = tab.workspace;
      tab.workspace = cwd || tab.workspace;
      tab.workspacePending = false;
      const frame = frameOf.get(tab.uid);
      // The answer can arrive after the operator has started typing. A ready
      // SPA owns live state that assigning src would destroy, so pass the
      // folder to it rather than reloading the document.
      if (frame && tab.workspace !== previous && !spaReady(frame)) {
        navigateFrame(tab, frame);
      }
      save();
      render();
      postWorkspaceResolved(tab);
    });
  }

  async function workspaceOf(tab) {
    const session = tab.workspaceSource || "";
    if (!session) return "";
    const source = tabs.find((t) => t.uid === tab.workspaceSourceUid);
    if (tab.workspaceSourceUid && !source) return "";
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 5000);
    try {
      const sourceFetch = await workspaceFetch(source, controller.signal);
      const res = await sourceFetch("/coddy/workspace/context", {
        credentials: "same-origin",
        signal: controller.signal,
        headers: {
          Accept: "application/json",
          "X-Coddy-Session-ID": session,
        },
      });
      if (res.ok) {
        const body = await res.json();
        if (body && typeof body.path === "string") return body.path;
      }
    } catch {
      /* the source tab's folder, or the last picked one, is the fallback */
    } finally {
      clearTimeout(timeout);
    }
    return "";
  }

  async function workspaceFetch(source, signal) {
    for (;;) {
      const win = source && frameOf.get(source.uid)?.contentWindow;
      if (win?.__coddyFetchShimmed) return win.fetch.bind(win);
      if (!source || signal.aborted) return fetch;
      await new Promise((resolve, reject) => {
        const timer = setTimeout(resolve, 50);
        signal.addEventListener(
          "abort",
          () => {
            clearTimeout(timer);
            reject(new DOMException("Aborted", "AbortError"));
          },
          { once: true },
        );
      });
    }
  }

  // Where the next new chat starts, for a tab asked for with a folder: a row
  // of the task bar's menu naming a recent workspace.
  //
  // It is written into the cookie the web interface itself keeps the last
  // picked folder in (chat/workspaceCookies.ts), because that is what the
  // start screen of a fresh chat reads, and the frames are this page's own
  // origin. The shape is the interface's: a JSON object of folder by
  // environment, and a window's chats are always the local one. The browser
  // check drives the real interface, so a change to that shape fails there
  // rather than quietly opening chats in the wrong folder.
  const WORKSPACE_COOKIE = "coddy_workspace_dir";

  function workspaceDirs() {
    const raw = readCookie(WORKSPACE_COOKIE);
    if (!raw) return {};
    try {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        return parsed;
      }
    } catch {
      /* an unreadable cookie is replaced by the next pick */
    }
    return {};
  }

  function rememberedWorkspace() {
    const cwd = workspaceDirs().local;
    return typeof cwd === "string" ? cwd : "";
  }

  function rememberWorkspace(cwd) {
    const dirs = workspaceDirs();
    dirs.local = cwd;
    const year = 365 * 24 * 60 * 60;
    document.cookie =
      WORKSPACE_COOKIE +
      "=" +
      encodeURIComponent(JSON.stringify(dirs)) +
      "; Path=/; Max-Age=" +
      year +
      "; SameSite=Lax";
  }

  function readCookie(name) {
    for (const part of document.cookie.split(";")) {
      const s = part.trim();
      if (s.startsWith(name + "=")) {
        try {
          return decodeURIComponent(s.slice(name.length + 1));
        } catch {
          return null;
        }
      }
    }
    return null;
  }

  // A middle click on the only tab closes the whole window. Unlike a move,
  // the receiving strip takes over the launcher but not the closed chat.
  async function adoptWindow(nativeHandoff) {
    if (!detached || retiring || incoming || draggedTabUid || (nativeHandoff && !windowDriven)) return false;
    if (!save(tabs, true)) return false;
    if (nativeHandoff && !(await askWindow("promote"))) return false;
    becomeMain();
    window.focus();
    return true;
  }

  function closeSecondary() {
    if (windowDriven && !openedByScript) {
      askWindow("close-empty").then(ok => { if (!ok) window.close(); });
    } else {
      window.close();
    }
  }

  async function closeLastWindow() {
    if (retiring || incoming || transfers.size) return;
    if (detached) {
      closeSecondary();
      return;
    }
    const [next] = [...allStrips()].sort((a, b) => b.strip.focused - a.strip.focused);
    if (!next && !save([])) {
      showStatus("Could not save tabs");
      return;
    }
    retiring = true;
    const nativeHandoff = windowDriven && !systemFrame;
    if (next && await next.strip.adoptWindow(nativeHandoff)) {
      if (nativeHandoff) return;
    } else if (next) {
      retiring = false;
      save();
      showStatus("Could not transfer the window");
      return;
    }
    if (!windowDriven) window.close();
    else if (!(await askWindow("close-empty"))) {
      retiring = false;
      save();
      showStatus("Could not close the window");
    }
  }

  function closeTab(tabUid) {
    const index = tabs.findIndex((t) => t.uid === tabUid);
    if (index < 0) return;
    const keepActiveInView = tabUid === activeUid || activeTabOffset() === 0;
    rows.delete(tabUid);
    locallyBusy.delete(tabUid);
    tabs.splice(index, 1);
    // The close button and Ctrl+W keep an empty chat in the open window.
    if (!tabs.length) {
      tabs.push({ uid: uid(), session: null, route: "#/", workspace: "" });
    }
    if (activeUid === tabUid) {
      activeUid = tabs[Math.min(index, tabs.length - 1)].uid;
    }
    save();
    render();
    layoutStrip();
    if (keepActiveInView) revealActiveTab();
  }

  // --- titles -------------------------------------------------------------

  // What a tab draws comes from its own environment's session list. The SPA's
  // live scope names the address and a fingerprint of its token, not the token
  // itself. Tabs sharing it also share one authenticated read per cycle.
  function sessionScope(frame) {
    try {
      const win = frame.contentWindow;
      // The SPA installs its shim and scope before it mounts. Until both are
      // there the environment is unknown, and local is not a safe fallback.
      if (
        !win.__coddyFetchShimmed ||
        typeof win.fetch !== "function" ||
        typeof win.__coddySessionScope !== "function"
      ) {
        return null;
      }
      const scope = win.__coddySessionScope();
      if (typeof scope !== "string" || !scope) return null;
      return { scope, win };
    } catch {
      return null;
    }
  }

  async function readScopeSessions(win) {
    try {
      // include_activity carries turnActive, pending prompts and unread marks.
      const res = await win.fetch(
        "/coddy/sessions?limit=200&include_activity=true",
        {
          credentials: "same-origin",
          headers: { Accept: "application/json" },
        },
      );
      if (!res.ok) return null;
      const body = await res.json();
      return Array.isArray(body && body.sessions) ? body.sessions : [];
    } catch {
      // An unreachable environment leaves every tab in its scope unchanged.
      return null;
    }
  }

  async function refreshSessions() {
    const groups = new Map();
    for (const tab of tabs) {
      if (!tab.session) continue;
      const frame = frameOf.get(tab.uid);
      if (!frame) continue;
      const access = sessionScope(frame);
      if (!access) continue;
      let group = groups.get(access.scope);
      if (!group) {
        group = { tabs: [], win: access.win };
        groups.set(access.scope, group);
      }
      group.tabs.push(tab);
    }
    const pending = [];
    for (const [scope, group] of groups) {
      let read = sessionReads.get(scope);
      if (!read) {
        read = readScopeSessions(group.win);
        sessionReads.set(scope, read);
        read.finally(() => {
          if (sessionReads.get(scope) === read) sessionReads.delete(scope);
        });
      }
      pending.push({ scope, tabs: group.tabs, read });
    }
    const answers = await Promise.all(pending.map(({ read }) => read));
    const answered = new Set();
    for (let i = 0; i < answers.length; i++) {
      const list = answers[i];
      if (!Array.isArray(list)) continue;
      const { scope, tabs: groupTabs } = pending[i];
      for (const tab of groupTabs) {
        if (!tabs.includes(tab) || !tab.session) continue;
        const frame = frameOf.get(tab.uid);
        if (!frame) continue;
        const current = sessionScope(frame);
        // A navigation, a new session or an environment switch makes this
        // answer stale for this tab alone, not for the rest of its old group.
        if (!current || current.scope !== scope) continue;
        const row = list.find((item) => item && item.id === tab.session) || null;
        if (row) rows.set(tab.uid, row);
        else rows.delete(tab.uid);
        answered.add(tab.uid);
      }
    }
    for (const tab of tabs) {
      if (!answered.has(tab.uid)) continue;
      // Only a successful answer can retire the frame's local busy marker.
      // A failed read changes nothing, so a temporary outage cannot make a
      // running turn look idle.
      if (!locallyBusy.has(tab.uid)) continue;
      const row = rows.get(tab.uid);
      const started = locallyBusy.get(tab.uid) || 0;
      if (
        (!row || (!row.turnActive && !(row.backgroundRunning > 0))) &&
        Date.now() - started >= SESSIONS_TICK_MS
      ) {
        locallyBusy.delete(tab.uid);
      }
    }
    renderStrip();
  }

  // --- the switches of the menu -------------------------------------------

  // They live with the launcher, not with the page: an entry in the session's
  // autostart folder, an icon in the tray and the window's frame outlive this
  // document, and only the process that started the browser can act on them.
  async function readSettings() {
    try {
      const res = await fetch("/desktop/settings", {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (!res.ok) return;
      const body = await res.json();
      if (body && typeof body === "object") settings = { ...settings, ...body };
    } catch {
      /* the menu then draws the defaults, and a switch will say why */
    }
    if (detached) await applyDetachedFrame();
    syncWindowButtons();
    // The rows carry the ticks, so they are read again with the settings: the
    // launcher says a switch moved when it was the tray icon's menu that
    // moved it, and this is what redraws the menu in the bar.
    await refreshMenu();
  }

  // A switch moves only when the launcher says it did: the tray needs a tray
  // to put an icon in, the autostart entry needs a folder it can write, and a
  // tick that moved on its own would be a lie about the machine. What went
  // wrong stays on the row until the switch takes.
  async function setSetting(key, value) {
    delete settingsError[key];
    try {
      const res = await fetch("/desktop/settings", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ [key]: value }),
      });
      if (res.ok) {
        const body = await res.json();
        if (body && typeof body === "object")
          settings = { ...settings, ...body };
      } else {
        settingsError[key] = (await res.text()).trim() || "this did not take";
      }
    } catch {
      settingsError[key] = "the window did not answer";
    }
    if (detached) await applyDetachedFrame();
    syncWindowButtons();
    await refreshMenu();
    refreshOtherWindows();
  }

  function refreshOtherWindows() {
    for (const { strip } of allStrips()) strip.readSettings();
  }

  // --- the chords the browser answers itself -------------------------------

  // Ctrl+T and Ctrl+W never arrive as key events here: a Chromium window
  // opened with --app answers both itself - a new browser window, and closing
  // the application - and a page cannot cancel either. The launcher takes them
  // at the X server and hands them over here, one long poll at a time. Every
  // other chord is read off the keyboard in onKeyDown.
  async function watchChords() {
    for (;;) {
      let chord = "";
      let cwd = "";
      try {
        const res = await fetch("/desktop/keys", {
          credentials: "same-origin",
          headers: { Accept: "application/json" },
        });
        if (!res.ok) {
          await sleep(CHORD_RETRY_MS);
          continue;
        }
        const body = await res.json();
        chord = body && typeof body.chord === "string" ? body.chord : "";
        cwd = body && typeof body.cwd === "string" ? body.cwd : "";
      } catch {
        await sleep(CHORD_RETRY_MS);
        continue;
      }
      if (chord === "new-tab") openTab(cwd);
      else if (chord === "close-tab") closeTab(activeUid);
      else if (chord === "next-tab") step(1);
      else if (chord === "prev-tab") step(-1);
      else if (chord === "reload-tab") reloadActiveFrame();
      else if (chord === "settings-moved") {
        readSettings();
        refreshOtherWindows();
      }
    }
  }

  // Reload the chat in front, and only it.
  //
  // The browser's own reload would reload this document, which is the strip:
  // every tab's frame would go back to its chat at once and the strip would be
  // rebuilt around them. A tab exists so that one chat can be worked on
  // without the others moving, so the key reloads the frame of the tab in
  // front and leaves the rest alone.
  function reloadActiveFrame() {
    const tab = tabs.find((t) => t.uid === activeUid);
    const frame = tab && frameOf.get(activeUid);
    if (!frame) return;
    try {
      frame.contentWindow.location.reload();
      clearFrameLoadTimer(tab.uid);
      // A manual reload starts the watchdog's budget over: the tries an
      // earlier failure used up must not leave the timer below with none.
      frameLoadAttempts.set(tab.uid, 0);
      frameLoadTimers.set(
        tab.uid,
        setTimeout(() => retryFrame(tab.uid, frame), FRAME_LOAD_TIMEOUT_MS),
      );
    } catch {
      // A frame that will not be reached from here is reloaded by being
      // pointed at its own address again.
      navigateFrame(tab, frame);
    }
  }

  async function copyActivePageLink() {
    let message = "Could not copy link";
    try {
      const url = new URL(frameOf.get(activeUid).contentWindow.location.href);
      if (url.origin === location.origin && /^https?:$/.test(url.protocol)) {
        // Workspace handoff parameters are private to the desktop launcher.
        for (const key of ["desktop_workspace", "desktop_workspace_pending"]) {
          if (url.searchParams.has(key)) url.searchParams.delete(key);
        }
        url.username = "";
        url.password = "";
        await navigator.clipboard.writeText(url.href);
        message = "Link copied";
      }
    } catch {
      // A frame in transit can be unreadable, and clipboard access can be denied.
    }
    showStatus(message, 2000);
  }

  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

  // --- the desktop menu ---------------------------------------------------

  // An action: it does something and the menu closes behind it.
  function menuAction(mark, text, onPick) {
    const row = document.createElement("button");
    row.type = "button";
    row.className = "row";
    row.setAttribute("role", "menuitem");
    const m = document.createElement("span");
    m.className = "mark";
    m.textContent = mark;
    row.appendChild(m);
    row.appendChild(document.createTextNode(text));
    row.addEventListener("click", () => {
      closeMenu();
      onPick();
    });
    return row;
  }

  // A switch: it stays where it is, so the menu stays open and the tick moves
  // once the launcher says the change actually happened.
  //
  // The tick is the launcher's answer (row.checked), not a value this page
  // remembers: the same switch is drawn in the tray icon's menu, which the
  // page cannot see, and a tick drawn from a copy taken when the window
  // opened went on saying what the machine was doing an hour ago.
  function menuSwitch(key, text, checked) {
    const row = document.createElement("button");
    row.type = "button";
    row.className = "row";
    row.setAttribute("role", "menuitemcheckbox");
    row.setAttribute("aria-checked", String(checked === true));
    const m = document.createElement("span");
    m.className = "mark";
    m.textContent = checked ? "✓" : "";
    row.appendChild(m);
    row.appendChild(document.createTextNode(text));
    if (settingsError[key]) {
      row.classList.add("failed");
      row.title = settingsError[key];
    }
    row.addEventListener("click", () => setSetting(key, !checked));
    return row;
  }

  function menuSeparator() {
    const line = document.createElement("div");
    line.className = "sep";
    line.setAttribute("role", "separator");
    return line;
  }

  function pickMenuAction(id) {
    if (id === "new-chat") openTab();
  }

  // The launcher shares these rows with the tray.
  async function readMenuRows() {
    try {
      const res = await fetch("/desktop/menu", {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (!res.ok) return;
      const body = await res.json();
      if (body && Array.isArray(body.items)) menuRows = body.items;
    } catch {
      /* the menu then draws the rows it last had, or nothing at all */
    }
  }

  function renderMenu() {
    menu.textContent = "";
    for (const row of menuRows) {
      if (!row || typeof row.id !== "string") continue;
      if (detached && !windowDriven && row.id === "framed") continue;
      if (row.kind === "separator") {
        menu.appendChild(menuSeparator());
      } else if (row.kind === "switch") {
        menu.appendChild(menuSwitch(row.id, row.label, row.checked === true));
      } else {
        const mark = row.id === "new-chat" ? "+" : "";
        menu.appendChild(
          menuAction(mark, row.label, () => pickMenuAction(row.id)),
        );
      }
    }
  }

  // refreshMenu takes the rows again and redraws an open menu from them.
  async function refreshMenu() {
    await readMenuRows();
    if (!menu.hidden) renderMenu();
  }

  function openMenu() {
    renderMenu();
    menu.hidden = false;
    menuButton.setAttribute("aria-expanded", "true");
    // Read again on every open: the rows depend on what the window can be
    // asked, and the window appears a moment after this page does; the ticks
    // may have moved in the tray icon's menu since this one was last drawn.
    refreshMenu();
    // The listener is added on the next tick so that the click which opened
    // the menu does not immediately close it again.
    setTimeout(() => document.addEventListener("pointerdown", onAway), 0);
  }

  function closeMenu() {
    if (menu.hidden) return;
    menu.hidden = true;
    menuClosedAt = Date.now();
    menuButton.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", onAway);
  }

  // A pointer going down anywhere but inside the menu closes it: the bar, a
  // tab, another application, the button that opened it, and the chat below,
  // whose events land in a frame and never reach this document - that one is
  // said again on each frame.
  //
  // The button is deliberately not an exception here. A click is a pointer
  // going down and then a click event, so the menu is already closed by the
  // time the button is told about the click; what keeps it closed is the
  // guard below, and not an attempt to recognise the button in this handler -
  // which is harder than it looks, since the target of a click on it is the
  // path of the icon drawn inside it.
  function onAway(e) {
    const inside = e.target instanceof Element && e.target.closest("#menu");
    if (!inside) closeMenu();
  }

  // When the menu was last closed, so the click that closed it does not open
  // it again on its way up.
  let menuClosedAt = 0;
  const MENU_REOPEN_GUARD_MS = 300;

  function toggleMenu() {
    if (!menu.hidden) {
      closeMenu();
      return;
    }
    if (Date.now() - menuClosedAt < MENU_REOPEN_GUARD_MS) return;
    openMenu();
  }

  // --- keys ---------------------------------------------------------------

  // Ctrl is what a person expects. Alt is bound beside it for the letter and
  // digit chords, and on a Mac the Command key stands with them. Tab cycling
  // is Ctrl alone: Alt+Tab and Cmd+Tab belong to the window manager.
  //
  // A Chromium window opened with --app has no tab strip of its own, so it
  // hands Ctrl+T, Ctrl+W and Ctrl+1..9 to the page instead of acting on them
  // (checked against Chrome 157: Ctrl+W there closes a tab of this strip and
  // leaves the application running, which it would not if the browser had kept
  // the key). Every one of them is cancelled, so the browser cannot act on it
  // afterwards, and Alt stands beside Ctrl for a browser that does keep it.
  // On Linux the launcher also takes Ctrl+T, Ctrl+W, Ctrl+R and Ctrl+Tab at
  // the X server (desktop/chords.go) and hands them back through /desktop/keys.
  //
  // The key is read off e.code, the physical key, and never off e.key: with a
  // Russian layout active Ctrl+T reports "т", and on a Mac Alt+T reports "†",
  // so a strip that matched the character answered neither.
  const chordModifier = (e) => e.ctrlKey || e.altKey || e.metaKey;

  function onKeyDown(e) {
    if (e.key === "Escape" && !menu.hidden) {
      closeMenu();
      return;
    }
    // Tab walks the row, and it is the one chord that takes Shift: forward
    // with Ctrl, back with Ctrl+Shift. It is handled before the guard below,
    // which turns Shift away. Alt and Cmd are deliberately not accepted.
    if (e.code === "Tab" && e.ctrlKey) {
      e.preventDefault();
      step(e.shiftKey ? -1 : 1);
      return;
    }
    if (!chordModifier(e) || e.shiftKey) return;
    if (e.code === "KeyT") {
      e.preventDefault();
      openTab();
      return;
    }
    if (e.code === "KeyW") {
      e.preventDefault();
      closeTab(activeUid);
      return;
    }
    if (e.code === "KeyR") {
      e.preventDefault();
      reloadActiveFrame();
      return;
    }
    const digit = /^Digit([1-9])$/.exec(e.code);
    if (digit) {
      const index = Number(digit[1]) - 1;
      if (index < tabs.length) {
        e.preventDefault();
        activate(tabs[index].uid);
      }
    }
  }

  // --- start --------------------------------------------------------------

  // The selected chat, not a saved scroll offset, places the restored strip.
  if (window.history) window.history.scrollRestoration = "manual";
  applyThemeFallback();
  load();
  render();
  revealActiveTab();
  for (const tab of tabs) {
    if (tab.workspacePending) resolveWorkspace(tab);
  }
  refreshSessions();
  // Only the original strip consumes the launcher's keyboard queue.
  if (detached) {
    readSettings().then(() => {
      if (detached && !/Mac|Win/.test(window.navigator?.platform)) bindDetachedWindow();
    });
  } else {
    readWindowSupport();
    watchChords();
    readSettings();
  }
  readMenuRows();
  let lastSessions = Date.now();
  setInterval(() => {
    // A hidden window draws nothing, so it asks about its chats at a trickle
    // rather than every tick.
    const due =
      document.visibilityState === "visible" ||
      Date.now() - lastSessions >= SESSIONS_HIDDEN_MS;
    if (!due) return;
    lastSessions = Date.now();
    refreshSessions();
  }, SESSIONS_TICK_MS);
  // The frames are followed on a beat of their own, and a quicker one: a chat
  // started inside a tab is given its id without an event anybody can listen
  // for, and this is what puts its name on the tab.
  setInterval(syncFrameSessions, FRAME_ROUTE_TICK_MS);
  // The strip takes the chat's own colours again on its own beat, so a theme
  // changed in Settings reaches the bar without a reload.
  setInterval(syncTheme, THEME_REFRESH_MS);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refreshSessions();
  });
  // A click that lands in another application, or in a chat that takes the
  // focus with it, closes the menu as well.
  window.addEventListener("blur", closeMenu);
  window.addEventListener("message", (e) => {
    if (incoming?.popup && !incoming.prepared) return;
    if (e.origin !== location.origin) return;
    const data = e.data;
    if (!data || data.channel !== "coddy.desktop") return;
    const tab = tabs.find(
      (t) => frameOf.get(t.uid)?.contentWindow === e.source,
    );
    if (!tab) return;
    if (data.type === "workspace-ready") {
      postWorkspaceResolved(tab);
      return;
    }
    if (data.type !== "workspace" || typeof data.path !== "string" || sessionTab(tab) ||
        /^#\/s\//.test(routeOfFrame(frameOf.get(tab.uid)) || "")) return;
    tab.workspace = data.path;
    const pickedDuringResolution = data.manual === true && tab.workspacePending;
    if (pickedDuringResolution) {
      tab.workspacePending = false;
      tab.workspaceSource = "";
      tab.workspaceSourceUid = "";
    }
    save();
    if (pickedDuringResolution) postWorkspaceResolved(tab);
  });

  document.getElementById("reload-tab").addEventListener("click", reloadActiveFrame);
  document.getElementById("copy-page-link").addEventListener("click", copyActivePageLink);
  newTabButton.addEventListener("click", () => openTab());
  scrollLeft.addEventListener("click", () => scrollStrip(-1));
  scrollRight.addEventListener("click", () => scrollStrip(1));
  strip.addEventListener("scroll", syncScrollButtons, { passive: true });
  let titleBarWidth = titleBar.getBoundingClientRect().width;
  const resizeStrip = () => {
    const width = titleBar.getBoundingClientRect().width;
    if (titleBarWidth === width) return;
    titleBarWidth = width;
    layoutStrip();
    revealActiveTab();
  };
  // Reveal against the new layout, not a window resize event that can arrive
  // before the strip and its scroll limits have settled.
  if (typeof ResizeObserver === "function") {
    new ResizeObserver(resizeStrip).observe(titleBar);
  } else {
    window.addEventListener("resize", resizeStrip);
  }
  window.addEventListener("resize", syncWindowShape);
  document.addEventListener("keydown", onKeyDown);

  for (const edge of resizeEdges.children) {
    edge.addEventListener("pointerdown", resizeWindowFrom);
  }

  menuButton.addEventListener("click", toggleMenu);
  document
    .getElementById("win-min")
    .addEventListener("click", () => askWindow("minimise"));
  document.getElementById("win-max").addEventListener("click", async () => {
    await askWindow("maximise");
    // The resize event follows, but the window manager takes a moment and the
    // page should not be a frame behind its own window.
    setTimeout(syncWindowShape, 120);
  });
  document
    .getElementById("win-close")
    .addEventListener("click", () => askWindow("close"));

  // The bar is the title bar: the empty part of it, and the strip's own empty
  // part when the tabs do not fill it. Dragging moves the window and a double
  // click maximises or restores it, which is what a title bar does everywhere;
  // a chat is opened by the plus or by the chord, never by a stray double
  // click on the bar.
  for (const zone of [titleBar, dragZone, strip]) {
    zone.addEventListener("pointerdown", (e) => {
      if (e.target === zone && (zone !== titleBar || systemFrame))
        dragWindowFrom(e);
    });
    zone.addEventListener("dblclick", (e) => {
      if (
        e.target !== zone ||
        !windowDriven ||
        (zone === titleBar && !systemFrame)
      ) return;
      askWindow("maximise").then(() => setTimeout(syncWindowShape, 120));
    });
  }
})();
