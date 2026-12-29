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
]);
const WORKER_INSTANCE_ID = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
let soundStateSeq = 0;
let soundMuted = false;
let soundMuteSeq = 0;
let soundMuteAt = 0;
let lastSoundEnableAt = 0;
let soundPeerInquiryDone = false;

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
      event.waitUntil(replyWindowFocus(port));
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
      event.waitUntil(handleSoundSync(source, event.source));
      return;
    }
    if (action === "attention") {
      event.waitUntil(relaySoundInterrupt("attention", source, 0, 0));
      return;
    }
    if (action === "mute") {
      const now = Date.now();
      const muteAt =
        typeof msg.at === "number" && Number.isFinite(msg.at) && msg.at > 0
          ? Math.min(msg.at, now)
          : now;
      if (msg.replyToSeq !== undefined) {
        if (
          typeof msg.replyToSeq !== "number" ||
          !Number.isSafeInteger(msg.replyToSeq) ||
          msg.replyToSeq < 0 ||
          msg.workerId !== WORKER_INSTANCE_ID ||
          soundStateSeq > msg.replyToSeq ||
          soundMuted ||
          muteAt < lastSoundEnableAt
        ) {
          return;
        }
      } else if (muteAt < lastSoundEnableAt) {
        return;
      }
      soundMuted = true;
      soundMuteAt = muteAt;
      soundPeerInquiryDone = true;
      const seq = ++soundStateSeq;
      soundMuteSeq = seq;
      event.waitUntil(relaySoundInterrupt("mute", source, seq, muteAt));
      return;
    }
    const now = Date.now();
    soundMuted = false;
    soundMuteSeq = 0;
    soundMuteAt = 0;
    soundPeerInquiryDone = true;
    lastSoundEnableAt = Math.max(lastSoundEnableAt, now);
    const seq = ++soundStateSeq;
    event.waitUntil(relaySoundInterrupt("enable", source, seq, now));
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

async function replyWindowFocus(port) {
  let focused = true;
  try {
    const windows = await self.clients.matchAll({
      type: "window",
      includeUncontrolled: true,
    });
    focused = windows.some((client) => client.focused);
  } catch {
    focused = true;
  }
  try {
    port.postMessage({ focused });
  } catch {
    /* client went away before the reply */
  }
}

async function handleSoundSync(sourceId, sourceObj) {
  let windows;
  try {
    windows = await self.clients.matchAll({
      type: "window",
      includeUncontrolled: true,
    });
  } catch {
    return;
  }
  if (soundMuted) {
    const target =
      windows.find((client) => client && client.id === sourceId) ||
      (sourceObj && typeof sourceObj.postMessage === "function"
        ? sourceObj
        : null);
    if (target) {
      try {
        target.postMessage({
          type: SOUND_INTERRUPT,
          action: "mute",
          seq: soundMuteSeq,
          at: soundMuteAt,
          workerId: WORKER_INSTANCE_ID,
        });
      } catch {
        /* client went away before the message landed */
      }
    }
    return;
  }
  if (soundPeerInquiryDone || lastSoundEnableAt > 0) {
    return;
  }
  const peers = windows.filter((client) => client && client.id !== sourceId);
  if (peers.length === 0) {
    return;
  }
  soundPeerInquiryDone = true;
  const payload = {
    type: SOUND_INTERRUPT,
    action: "query",
    seq: soundStateSeq,
    workerId: WORKER_INSTANCE_ID,
  };
  for (const client of peers) {
    try {
      client.postMessage(payload);
    } catch {
      /* client went away before the message landed */
    }
  }
}

async function relaySoundInterrupt(action, sourceId, seq, at) {
  let windows;
  try {
    windows = await self.clients.matchAll({
      type: "window",
      includeUncontrolled: true,
    });
  } catch {
    return;
  }
  const payload =
    seq > 0
      ? {
          type: SOUND_INTERRUPT,
          action,
          seq,
          at,
          workerId: WORKER_INSTANCE_ID,
        }
      : {
          type: SOUND_INTERRUPT,
          action,
        };
  for (const client of windows) {
    if (!client || client.id === sourceId) {
      continue;
    }
    try {
      client.postMessage(payload);
    } catch {
      /* client went away before the message landed */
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
  if (wantsSound && !soundMuted && !soundHandled && sourceId) {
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
