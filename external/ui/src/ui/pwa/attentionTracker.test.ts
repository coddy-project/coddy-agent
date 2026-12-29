import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { AttentionTracker, TURN_END_SETTLE_MS } from "./attentionTracker";
import { adoptServiceWorker, type AttentionNotice } from "./notifications";
import {
  resetNotificationSoundsForTests,
  setNotificationSounds,
} from "./notificationSounds";
import { setTabBlink } from "./tabBlink";
import {
  installFakeAudio,
  restorePageAttention,
  setPageAttention,
} from "./notifications.fakes";
import { initLocale } from "../i18n/i18n";

let viewed = "";
let shown: AttentionNotice[] = [];
let timers: { fn: () => void; ms: number }[] = [];

function tracker(): AttentionTracker {
  return new AttentionTracker({
    viewedSessionId: () => viewed,
    sessionTitle: (sid) => (sid === "sess_a" ? "Fix the build" : ""),
    notify: (notice) => {
      shown.push(notice);
      return true;
    },
    setTimer: (fn, ms) => timers.push({ fn, ms }),
  });
}

function settle() {
  const due = timers;
  timers = [];
  for (const timer of due) {
    expect(timer.ms).toBe(TURN_END_SETTLE_MS);
    timer.fn();
  }
}

beforeEach(() => {
  initLocale("en");
  viewed = "";
  shown = [];
  timers = [];
});

afterEach(() => {
  adoptServiceWorker(null);
  setTabBlink(false);
  resetNotificationSoundsForTests();
  restorePageAttention();
  vi.unstubAllGlobals();
  initLocale("en");
});

describe("the end of a turn", () => {
  test("of the chat on screen is announced once it settled, tagged by its time", () => {
    viewed = "sess_a";
    const t = tracker();
    t.turnEnded("sess_a", "2026-10-10T10:00:00Z");
    expect(shown).toHaveLength(0);
    settle();
    expect(shown).toEqual([
      {
        kind: "turn_finished",
        sessionId: "sess_a",
        key: "2026-10-10T10:00:00Z",
        title: "Fix the build",
        body: "The agent finished its turn.",
      },
    ]);
  });

  test("of a chat this tab wrote to is announced while another one is on screen", () => {
    viewed = "sess_b";
    const t = tracker();
    t.noteSent("sess_a");
    t.turnEnded("sess_a", "t1");
    settle();
    expect(shown.map((n) => n.sessionId)).toEqual(["sess_a"]);
  });

  test("of a chat this tab has nothing to do with is not announced", () => {
    // A Telegram conversation, a scheduler run, a subagent's own session.
    viewed = "sess_a";
    const t = tracker();
    t.turnEnded("sess_telegram", "t1");
    t.turnEnded("sess_child", "t2");
    settle();
    expect(shown).toHaveLength(0);
  });

  test("says the turn failed when its stream said so, even a moment after the event", () => {
    viewed = "sess_a";
    const t = tracker();
    t.turnEnded("sess_a", "t1");
    t.noteStreamError("sess_a", "provider returned 429");
    settle();
    expect(shown[0]).toMatchObject({
      kind: "turn_failed",
      body: "The turn ended with an error: provider returned 429",
    });

    // The next turn starts clean.
    t.turnStarted("sess_a");
    t.turnEnded("sess_a", "t2");
    settle();
    expect(shown[1]).toMatchObject({ kind: "turn_finished", key: "t2" });
  });

  test("names a chat with no title yet by the product", () => {
    viewed = "sess_new";
    const t = tracker();
    t.turnEnded("sess_new", "t1");
    settle();
    expect(shown[0]!.title).toBe("Coddy");
  });
});

describe("what waits for an answer", () => {
  test("a permission request names the tool and is tagged by its call", () => {
    const t = tracker();
    t.permission({
      sessionId: "sess_a",
      toolCall: { toolCallId: "call_1", title: "run_command: make test" },
      options: [],
    });
    expect(shown).toEqual([
      {
        kind: "permission",
        sessionId: "sess_a",
        key: "call_1",
        title: "Fix the build",
        body: "Permission needed: run_command: make test",
      },
    ]);
  });

  test("a prompt the stream replays after a reconnect is announced once", () => {
    const t = tracker();
    const payload = {
      sessionId: "sess_a",
      toolCall: { toolCallId: "call_1", title: "run_command: make test" },
      options: [],
    };
    t.permission(payload);
    t.permission(payload);
    t.permission({ ...payload, toolCall: { toolCallId: "call_2" } });
    expect(shown.map((n) => n.key)).toEqual(["call_1", "call_2"]);
  });

  test("a question quotes its first line", () => {
    const t = tracker();
    t.question({
      sessionId: "sess_a",
      requestId: "q_1",
      questions: [{ question: "Which branch?", options: [] }],
    });
    expect(shown[0]).toMatchObject({
      kind: "question",
      key: "q_1",
      body: "The agent asks: Which branch?",
    });
  });

  test("a background subagent's prompt is announced live, once, and never from a replay", () => {
    viewed = "sess_a";
    const t = tracker();
    const prompt = {
      phase: "asked" as const,
      childSessionId: "sess_child",
      toolCallId: "call_9",
      agentName: "explore",
      toolTitle: "write README.md",
    };
    // The stream replays what was already waiting when it connects.
    t.subagentPermission("sess_a", prompt);
    expect(shown).toHaveLength(0);

    t.setLive(true);
    t.subagentPermission("sess_a", { ...prompt, toolCallId: "call_10" });
    t.subagentPermission("sess_a", { ...prompt, toolCallId: "call_10" });
    expect(shown).toEqual([
      {
        kind: "subagent_permission",
        sessionId: "sess_a",
        key: "sess_child:call_10",
        title: "Fix the build",
        body: "explore needs permission: write README.md",
      },
    ]);

    // A subagent of a chat this tab does not follow.
    t.subagentPermission("sess_other", { ...prompt, toolCallId: "call_11" });
    expect(shown).toHaveLength(1);
  });

  test("speaks the page's language", () => {
    initLocale("ru");
    viewed = "sess_a";
    const t = tracker();
    t.turnEnded("sess_a", "t1");
    settle();
    expect(shown[0]!.body).toBe("Агент закончил ход.");
  });

  test("delivers five distinct built-in audio cues through real tracker and notifyAttention boundary", async () => {
    const audio = installFakeAudio();
    setPageAttention(false);
    setNotificationSounds(true);
    viewed = "sess_a";
    const liveTracker = new AttentionTracker({
      viewedSessionId: () => viewed,
      sessionTitle: () => "Fix the build",
      setTimer: (fn, ms) => timers.push({ fn, ms }),
    });
    liveTracker.setLive(true);

    const signatures: string[] = [];
    const capture = async (fire: () => void) => {
      const start = audio.oscillators.length;
      fire();
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(start),
      );
      const played = audio.oscillators.slice(start);
      signatures.push(
        JSON.stringify(
          played.map((o) => ({ type: o.type, freqStarts: o.freqStarts })),
        ),
      );
    };

    await capture(() => {
      liveTracker.turnEnded("sess_a", "t1");
      settle();
    });
    await capture(() => {
      liveTracker.turnEnded("sess_a", "t2");
      liveTracker.noteStreamError("sess_a", "boom");
      settle();
    });
    await capture(() => {
      liveTracker.permission({
        sessionId: "sess_a",
        toolCall: { toolCallId: "p1", title: "run" },
        options: [],
      });
    });
    await capture(() => {
      liveTracker.question({
        sessionId: "sess_a",
        requestId: "q1",
        questions: [{ question: "Continue?", options: [] }],
      });
    });
    await capture(() => {
      liveTracker.subagentPermission("sess_a", {
        phase: "asked",
        childSessionId: "child_1",
        toolCallId: "sp1",
        agentName: "worker",
        toolTitle: "edit",
      });
    });

    expect(signatures).toHaveLength(5);
    expect(new Set(signatures).size).toBe(5);
  });

  test("a throwing worker sound handoff still lets tracker show tab status", () => {
    setPageAttention(false);
    setTabBlink(true);
    setNotificationSounds(true);
    const postMessage = vi.fn(() => {
      throw new DOMException("Worker unavailable", "InvalidStateError");
    });
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);
    viewed = "sess_a";
    const liveTracker = new AttentionTracker({
      viewedSessionId: () => viewed,
      sessionTitle: () => "Fix the build",
      setTimer: (fn, ms) => timers.push({ fn, ms }),
    });

    expect(() => {
      liveTracker.turnEnded("sess_a", "t-throw");
      settle();
    }).not.toThrow();
    expect(postMessage).toHaveBeenCalledTimes(1);
    expect(
      document.head.querySelector('link[rel="icon"][type="image/svg+xml"]'),
    ).not.toBeNull();
  });
});
