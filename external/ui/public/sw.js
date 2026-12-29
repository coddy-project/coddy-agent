/*
 * Coddy's service worker, registered by src/ui/pwa/serviceWorker.ts at the
 * root of the page, so its scope is the whole web UI.
 *
 * It caches nothing and has no fetch handler: every request goes to the
 * server as it would without it, so a new build is never hidden behind an old
 * copy. It exists for two things a page cannot do on its own:
 *
 * - show a notification where the page cannot construct one (Chrome on
 *   Android) and decide, across every tab of the app, whether one is needed at
 *   all: a tab asks with a "coddy-notify" message, and nothing is shown while
 *   any window of the app has the focus, or twice for the same tag when
 *   several tabs heard the same event;
 * - open the chat a notification is about when it is clicked: the tab that
 *   asked (or any tab of the app) is focused and told which session to open
 *   with a "coddy-open" message, and with no tab left a new window opens on
 *   the chat's address.
 *
 * Contract: DESIGN.md, "Installable app and notifications".
 */

const NOTIFY = "coddy-notify";
const NOTIFY_SOUND = "coddy-notify-sound";
const OPEN = "coddy-open";
const PLAY_SOUND = "coddy-play-sound";
const CHECK_FOCUS = "coddy-check-focus";
const SOUND_INTERRUPT = "coddy-sound-interrupt";

const VALID_KINDS = new Set([
  "turn_finished",
  "turn_failed",
  "permission",
  "question",
  "subagent_permission",
]);

const VALID_SOUND_INTERRUPT_ACTIONS = new Set([
  "attention",
  "mute",
  "enable",
  "sync",
  "ack",
]);
const STARTUP_INQUIRY_TIMEOUT_MS = 1000;
const WORKER_INSTANCE_ID = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
let soundStateSeq = 0;
let soundMuteAt = 0;
let lastSoundEnableAt = 0;
let enabledSinceAt = 0;
let lastMuteInterruptAt = 0;
let lastPersistedMuteAt = 0;
let soundConsentCutoffAt = 0;
let lastFocusInterruptAt = 0;
let focusInterruptEpoch = 0;
let soundInquiryState = "idle";
let inquiryEnumerated = false;
let pendingInquiry = null;
let syncWaiterSeq = 0;
const queriedPeers = new Set();
const unansweredPeers = new Set();
const ackedPeers = new Set();
const waitingSyncClients = new Map();

/** How long a tag counts as shown: the tabs of one browser hear an event at once. */
const SHOWN_TAG_MS = 30 * 1000;

/** Channel-prefixed tags handled lately, by the time they were handled. */
const shownTags = new Map();

function pruneShownTags(now) {
  for (const [seen, at] of shownTags) {
    if (now - at > SHOWN_TAG_MS) shownTags.delete(seen);
  }
}

function isValidEventGeneration(value) {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isValidActionTime(value) {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

function recordMuteCutoff(at, persisted = false) {
  let advanced = false;
  if (at > lastMuteInterruptAt) {
    lastMuteInterruptAt = at;
  }
  if (persisted && at > lastPersistedMuteAt) {
    lastPersistedMuteAt = at;
    advanced = true;
  }
  if (at > soundConsentCutoffAt) {
    if (!soundMuteAt && lastSoundEnableAt >= at) {
      if (enabledSinceAt >= at) {
        soundConsentCutoffAt = enabledSinceAt;
      } else {
        enabledSinceAt = lastSoundEnableAt;
        soundConsentCutoffAt = lastSoundEnableAt;
      }
    } else {
      soundConsentCutoffAt = at;
    }
    advanced = true;
  }
  return advanced;
}

/**
 * Derives the audio deduplication key for an attention message. Uses the
 * sender-supplied soundKey directly when present; for raw or legacy wire
 * messages, maps terminal turn outcomes (turn_finished / turn_failed) for the
 * same environment, session and timestamp onto one shared claim key.
 */
function deriveSoundKey(msg, tag, env) {
  if (typeof msg.soundKey === "string" && msg.soundKey) {
    return msg.soundKey;
  }
  if (!tag) {
    return "";
  }
  const sessionId = typeof msg.sessionId === "string" ? msg.sessionId : "";
  if (sessionId) {
    const prefix = `coddy:${env}:${sessionId}:`;
    if (tag.startsWith(prefix)) {
      const rest = tag.slice(prefix.length);
      if (rest.startsWith("turn_finished:")) {
        return `${prefix}turn_ended:${rest.slice("turn_finished:".length)}`;
      }
      if (rest.startsWith("turn_failed:")) {
        return `${prefix}turn_ended:${rest.slice("turn_failed:".length)}`;
      }
      return tag;
    }
  }
  const envPrefix = `coddy:${env}:`;
  if (tag.startsWith(envPrefix)) {
    const candidates =
      msg.kind === "turn_finished" || msg.kind === "turn_failed"
        ? [msg.kind]
        : ["turn_finished", "turn_failed"];
    for (const candidate of candidates) {
      const marker = `:${candidate}:`;
      const idx = tag.lastIndexOf(marker);
      if (idx >= envPrefix.length) {
        return `${tag.slice(0, idx)}:turn_ended:${tag.slice(idx + marker.length)}`;
      }
    }
  }
  return tag;
}

function claimRecentTag(channel, tag) {
  if (!tag) return true;
  const now = Date.now();
  pruneShownTags(now);
  const key = `${channel}:${tag}`;
  if (shownTags.has(key)) {
    return false;
  }
  shownTags.set(key, now);
  return true;
}

self.addEventListener("install", () => {
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener("message", (event) => {
  const msg = event.data;
  if (!msg) {
    return;
  }
  if (msg.type === CHECK_FOCUS) {
    const port = event.ports && event.ports[0];
    if (port) {
      event.waitUntil(replyWindowFocus(port, msg));
    }
    return;
  }
  if (msg.type === SOUND_INTERRUPT) {
    const action =
      typeof msg.action === "string" &&
      VALID_SOUND_INTERRUPT_ACTIONS.has(msg.action)
        ? msg.action
        : "";
    const source = event.source && event.source.id ? event.source.id : "";
    if (!action || !source) {
      return;
    }
    if (action === "sync") {
      if (msg.muteAt !== undefined && !isValidActionTime(msg.muteAt)) {
        return;
      }
      const cutoffAdvanced =
        msg.muteAt !== undefined
          ? recordMuteCutoff(msg.muteAt, msg.persisted === true)
          : false;
      event.waitUntil(handleSoundSync(source, event.source, cutoffAdvanced));
      return;
    }
    if (action === "attention") {
      const payload = { type: SOUND_INTERRUPT, action };
      if (msg.at !== undefined) {
        if (!isValidActionTime(msg.at)) {
          return;
        }
        if (msg.at > lastFocusInterruptAt) {
          lastFocusInterruptAt = msg.at;
        }
        payload.at = msg.at;
      } else {
        focusInterruptEpoch++;
      }
      event.waitUntil(relaySoundInterrupt(source, payload));
      return;
    }
    const isReply = action === "ack" || msg.replyToSeq !== undefined;
    if (isReply) {
      if (msg.replyToSeq !== 0 || action === "enable") {
        return;
      }
      if (msg.workerId !== WORKER_INSTANCE_ID) {
        if (
          typeof msg.workerId === "string" &&
          msg.workerId.length > 0 &&
          soundInquiryState === "idle"
        ) {
          event.waitUntil(handleSoundSync("", null));
        }
        return;
      }
    }
    if (action === "ack") {
      if (soundInquiryState !== "unresolved") {
        return;
      }
      ackedPeers.add(source);
      unansweredPeers.delete(source);
      if (inquiryEnumerated && unansweredPeers.size === 0) {
        event.waitUntil(settleSoundInquiryNeutral());
      }
      return;
    }
    if (!isValidActionTime(msg.at)) {
      return;
    }
    const at = msg.at;
    let replySenderWithState = false;
    if (action === "mute") {
      const cutoffAdvanced = recordMuteCutoff(at, msg.persisted === true);
      if (at < lastSoundEnableAt || (isReply && at === lastSoundEnableAt)) {
        if (!soundMuteAt) {
          const state = soundStateMessage();
          event.waitUntil(
            cutoffAdvanced
              ? Promise.all([
                  replySoundState(source, event.source, state),
                  relaySoundInterrupt(source, state),
                ])
              : replySoundState(source, event.source, state),
          );
        }
        return;
      }
      if (at <= soundMuteAt) {
        return;
      }
      soundMuteAt = at;
      enabledSinceAt = 0;
    } else {
      if (
        msg.muteAt !== undefined &&
        (!isValidActionTime(msg.muteAt) || msg.muteAt > at)
      ) {
        return;
      }
      const incomingMuteAt = msg.muteAt ?? 0;
      const coveredMute =
        Boolean(soundMuteAt) ||
        lastMuteInterruptAt > soundConsentCutoffAt ||
        (incomingMuteAt > 0 && incomingMuteAt > soundConsentCutoffAt) ||
        (lastMuteInterruptAt > 0 && lastSoundEnableAt < lastMuteInterruptAt);
      const cutoffAdvanced =
        msg.muteAt !== undefined
          ? recordMuteCutoff(msg.muteAt, msg.persisted === true)
          : false;
      if (
        at < Math.max(soundMuteAt, lastSoundEnableAt) ||
        (!soundMuteAt && at === lastSoundEnableAt)
      ) {
        const state = soundStateMessage();
        const tasks = [];
        if (soundMuteAt || lastMuteInterruptAt > incomingMuteAt) {
          tasks.push(replySoundState(source, event.source, state));
        }
        if (cutoffAdvanced) {
          tasks.push(relaySoundInterrupt(source, state));
        }
        if (tasks.length) {
          event.waitUntil(Promise.all(tasks));
        }
        return;
      }
      replySenderWithState =
        coveredMute && lastMuteInterruptAt > incomingMuteAt;
      soundMuteAt = 0;
      lastSoundEnableAt = at;
      if (coveredMute) {
        enabledSinceAt = at;
        if (at > soundConsentCutoffAt) {
          soundConsentCutoffAt = at;
        }
      } else if (!enabledSinceAt) {
        enabledSinceAt = at;
      }
    }
    ++soundStateSeq;
    soundInquiryState = "resolved";
    const waitingClients = snapshotWaitingSyncClients();
    clearSoundInquiryState();
    const state = soundStateMessage();
    event.waitUntil(
      replySenderWithState
        ? Promise.all([
            replySoundState(source, event.source, state),
            relaySoundInterrupt(source, state, waitingClients),
          ])
        : relaySoundInterrupt(source, state, waitingClients),
    );
    return;
  }
  if (msg.type !== NOTIFY && msg.type !== NOTIFY_SOUND) {
    return;
  }
  const wantsVisual = msg.type === NOTIFY && typeof msg.title === "string";
  const wantsSound =
    (msg.type === NOTIFY_SOUND || msg.sound === true) &&
    typeof msg.kind === "string" &&
    VALID_KINDS.has(msg.kind);
  if (!wantsVisual && !wantsSound) {
    return;
  }
  const source = event.source && event.source.id ? event.source.id : "";
  event.waitUntil(handleAttention(msg, source, wantsVisual, wantsSound));
});

function isSoundPlaybackBlocked(msg) {
  if (soundMuteAt || soundInquiryState === "unresolved") {
    return true;
  }
  if (msg && msg.issuedAt !== undefined) {
    if (
      !isValidActionTime(msg.issuedAt) ||
      msg.issuedAt <= Math.max(lastFocusInterruptAt, soundConsentCutoffAt)
    ) {
      return true;
    }
  }
  if (msg && msg.interruptEpoch !== undefined) {
    if (
      !isValidEventGeneration(msg.interruptEpoch) ||
      msg.interruptEpoch !== focusInterruptEpoch
    ) {
      return true;
    }
  }
  return false;
}

async function replyWindowFocus(port, msg) {
  let focused = true;
  try {
    if (!isSoundPlaybackBlocked(msg)) {
      const windows = await self.clients.matchAll({
        type: "window",
        includeUncontrolled: true,
      });
      focused =
        isSoundPlaybackBlocked(msg) || windows.some((client) => client.focused);
    }
  } catch {
    focused = true;
  }
  try {
    port.postMessage({ focused });
  } catch {
    /* client went away before the reply */
  }
}

function soundStateMessage() {
  const payload = {
    type: SOUND_INTERRUPT,
    action: soundMuteAt ? "mute" : lastSoundEnableAt ? "enable" : "settled",
    seq: soundStateSeq,
    workerId: WORKER_INSTANCE_ID,
    ...(soundStateSeq ? { at: soundMuteAt || lastSoundEnableAt } : {}),
    ...(lastMuteInterruptAt > soundMuteAt
      ? { muteAt: lastMuteInterruptAt }
      : {}),
  };
  if (
    soundMuteAt
      ? lastPersistedMuteAt >= soundMuteAt
      : lastMuteInterruptAt > 0 && lastPersistedMuteAt >= lastMuteInterruptAt
  ) {
    payload.persisted = true;
  }
  return payload;
}

function postSoundInterrupt(client, payload) {
  try {
    client?.postMessage(payload);
    return true;
  } catch {
    return false;
  }
}

function isPossibleAppWindow(client) {
  if (!client || typeof client.url !== "string" || !client.url) {
    return true;
  }
  try {
    const url = new URL(client.url);
    if (url.protocol !== "http:" && url.protocol !== "https:") {
      return true;
    }
    return url.pathname === "/" || url.pathname === "/index.html";
  } catch {
    return true;
  }
}

function soundWindows() {
  return self.clients.matchAll({ type: "window", includeUncontrolled: true });
}

async function replySoundState(
  sourceId,
  source,
  payload = soundStateMessage(),
) {
  try {
    const client =
      typeof source?.postMessage === "function"
        ? source
        : (await soundWindows()).find((client) => client.id === sourceId);
    postSoundInterrupt(client, payload);
  } catch {
    /* clients are unavailable */
  }
}

function releasePendingInquiry() {
  if (!pendingInquiry) return;
  const inquiry = pendingInquiry;
  pendingInquiry = null;
  if (inquiry.timer !== null) {
    clearTimeout(inquiry.timer);
    inquiry.timer = null;
  }
  inquiry.resolve();
}

function recordWaitingSyncClient(sourceId, source) {
  const existing = waitingSyncClients.get(sourceId);
  const client =
    typeof source?.postMessage === "function"
      ? source
      : (existing?.client ?? null);
  waitingSyncClients.set(sourceId, { client, seq: ++syncWaiterSeq });
}

function snapshotWaitingSyncClients() {
  const snapshot = new Map();
  for (const [id, entry] of waitingSyncClients) {
    if (entry.client) snapshot.set(id, entry.client);
  }
  return snapshot;
}

function clearSoundInquiryState() {
  inquiryEnumerated = false;
  queriedPeers.clear();
  unansweredPeers.clear();
  ackedPeers.clear();
  waitingSyncClients.clear();
  releasePendingInquiry();
}

async function settleSoundInquiryNeutral(knownWindows) {
  if (soundInquiryState === "resolved") return;
  let windows = knownWindows;
  if (!windows) {
    try {
      windows = await soundWindows();
    } catch {
      releasePendingInquiry();
      return;
    }
  }
  if (soundInquiryState === "resolved" || soundStateSeq > 0) return;
  const recipients = new Map();
  for (const client of windows) {
    if (client && client.id && isPossibleAppWindow(client)) {
      recipients.set(client.id, client);
    }
  }
  for (const [id, entry] of waitingSyncClients) {
    if (!recipients.has(id) && entry.client) {
      recipients.set(id, entry.client);
    }
  }
  soundInquiryState = "resolved";
  clearSoundInquiryState();
  const settled = soundStateMessage();
  for (const client of recipients.values()) {
    postSoundInterrupt(client, settled);
  }
}

async function querySoundPeers(sourceId, inquiry) {
  try {
    const seenBeforeMatchAll = syncWaiterSeq;
    const windows = await soundWindows();
    if (soundInquiryState === "resolved" || pendingInquiry !== inquiry) {
      return;
    }
    inquiryEnumerated = false;
    const liveIds = new Set(windows.map((client) => client.id));
    for (const id of [...unansweredPeers]) {
      if (!liveIds.has(id)) unansweredPeers.delete(id);
    }
    for (const id of [...queriedPeers]) {
      if (!liveIds.has(id)) queriedPeers.delete(id);
    }
    for (const id of [...ackedPeers]) {
      if (!liveIds.has(id)) ackedPeers.delete(id);
    }
    for (const client of windows) {
      const waiter = waitingSyncClients.get(client.id);
      if (
        waiter &&
        !waiter.client &&
        typeof client.postMessage === "function"
      ) {
        waiter.client = client;
      }
    }
    for (const [id, entry] of [...waitingSyncClients]) {
      if (
        !liveIds.has(id) &&
        entry.seq <= seenBeforeMatchAll &&
        id !== sourceId
      ) {
        waitingSyncClients.delete(id);
      }
    }
    const peers = windows.filter(
      (client) =>
        client.id !== sourceId &&
        isPossibleAppWindow(client) &&
        !ackedPeers.has(client.id) &&
        !waitingSyncClients.has(client.id),
    );
    for (const client of peers) {
      unansweredPeers.add(client.id);
    }
    const query = { ...soundStateMessage(), action: "query" };
    let sentNewQuery = false;
    for (const client of peers) {
      if (soundInquiryState === "resolved" || pendingInquiry !== inquiry) {
        return;
      }
      if (!queriedPeers.has(client.id)) {
        if (postSoundInterrupt(client, query)) {
          queriedPeers.add(client.id);
          sentNewQuery = true;
        }
      }
    }
    if (soundInquiryState === "resolved" || pendingInquiry !== inquiry) {
      return;
    }
    inquiryEnumerated = true;
    if (unansweredPeers.size === 0) {
      await settleSoundInquiryNeutral(windows);
      return;
    }
    if (!sentNewQuery && pendingInquiry === inquiry) {
      releasePendingInquiry();
      return;
    }
    if (pendingInquiry === inquiry) {
      inquiry.timer = setTimeout(() => {
        if (pendingInquiry === inquiry) {
          releasePendingInquiry();
        }
      }, STARTUP_INQUIRY_TIMEOUT_MS);
    }
  } catch {
    if (pendingInquiry === inquiry) releasePendingInquiry();
  }
}

async function handleSoundSync(sourceId, source, cutoffAdvanced = false) {
  if (soundInquiryState === "resolved") {
    const state = soundStateMessage();
    const tasks = [];
    if (sourceId) tasks.push(replySoundState(sourceId, source, state));
    if (cutoffAdvanced) tasks.push(relaySoundInterrupt(sourceId, state));
    if (tasks.length) await Promise.all(tasks);
    return;
  }
  if (sourceId) {
    recordWaitingSyncClient(sourceId, source);
    unansweredPeers.delete(sourceId);
    if (inquiryEnumerated && unansweredPeers.size === 0) {
      await settleSoundInquiryNeutral();
      return;
    }
  }
  if (pendingInquiry) {
    await pendingInquiry.promise;
    return;
  }
  soundInquiryState = "unresolved";
  let resolve;
  const promise = new Promise((done) => {
    resolve = done;
  });
  const inquiry = {
    promise,
    resolve,
    timer: null,
  };
  pendingInquiry = inquiry;
  await querySoundPeers(sourceId, inquiry);
  if (pendingInquiry === inquiry) {
    await inquiry.promise;
  }
}

async function relaySoundInterrupt(sourceId, payload, extraClients) {
  try {
    const recipients = new Map();
    for (const client of await soundWindows()) {
      if (client && client.id && client.id !== sourceId) {
        recipients.set(client.id, client);
      }
    }
    if (extraClients) {
      for (const [id, client] of extraClients) {
        if (id !== sourceId && !recipients.has(id) && client) {
          recipients.set(id, client);
        }
      }
    }
    for (const client of recipients.values()) {
      postSoundInterrupt(client, payload);
    }
  } catch {
    if (extraClients) {
      for (const [id, client] of extraClients) {
        if (id !== sourceId && client) postSoundInterrupt(client, payload);
      }
    }
  }
}

async function handleAttention(msg, sourceId, wantsVisual, wantsSound) {
  const windows = await self.clients.matchAll({
    type: "window",
    includeUncontrolled: true,
  });
  if (windows.some((client) => client.focused)) {
    return;
  }
  const tag = typeof msg.tag === "string" ? msg.tag : "";
  const env = typeof msg.env === "string" ? msg.env : "";
  const soundKey = deriveSoundKey(msg, tag, env);

  pruneShownTags(Date.now());
  let soundHandled = Boolean(soundKey && shownTags.has(`sound:${soundKey}`));
  const hasIssuedAt = msg.issuedAt !== undefined;
  const issuedAt = isValidActionTime(msg.issuedAt) ? msg.issuedAt : 0;
  const staleByInterrupt =
    hasIssuedAt &&
    (!issuedAt ||
      issuedAt <= Math.max(lastFocusInterruptAt, soundConsentCutoffAt));
  if (
    wantsSound &&
    !soundMuteAt &&
    soundInquiryState !== "unresolved" &&
    !staleByInterrupt &&
    !soundHandled &&
    sourceId
  ) {
    const sourceClient = windows.find((client) => client.id === sourceId);
    if (sourceClient && claimRecentTag("sound", soundKey)) {
      const payload = {
        type: PLAY_SOUND,
        kind: msg.kind,
        env,
        checkFocus: true,
      };
      if (isValidEventGeneration(msg.eventGeneration)) {
        payload.eventGeneration = msg.eventGeneration;
      }
      if (issuedAt > 0) {
        payload.issuedAt = issuedAt;
        payload.interruptEpoch = focusInterruptEpoch;
      }
      try {
        sourceClient.postMessage(payload);
        soundHandled = true;
      } catch {
        if (soundKey) shownTags.delete(`sound:${soundKey}`);
      }
    }
  }

  if (!wantsVisual || !claimRecentTag("visual", tag)) {
    return;
  }

  const options = {
    body: typeof msg.body === "string" ? msg.body : "",
    icon: "/icon-192.png",
    data: {
      url: typeof msg.url === "string" ? msg.url : "/",
      sessionId: typeof msg.sessionId === "string" ? msg.sessionId : "",
      env,
      client: sourceId,
    },
  };
  if (tag) options.tag = tag;
  if (typeof msg.lang === "string" && msg.lang) options.lang = msg.lang;
  if (soundHandled) options.silent = true;
  try {
    await self.registration.showNotification(msg.title, options);
  } catch (error) {
    if (options.silent && error instanceof TypeError) {
      delete options.silent;
      await self.registration.showNotification(msg.title, options);
      return;
    }
    throw error;
  }
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(openFromNotification(event.notification.data || {}));
});

async function openFromNotification(data) {
  const windows = await self.clients.matchAll({
    type: "window",
    includeUncontrolled: true,
  });
  const target =
    windows.find((client) => client.id === data.client) || windows[0];
  if (target) {
    try {
      await target.focus();
    } catch {
      /* a browser may refuse; the message still opens the chat */
    }
    target.postMessage({
      type: OPEN,
      sessionId: data.sessionId || "",
      env: data.env || "",
    });
    return;
  }
  await self.clients.openWindow(data.url || "/");
}
