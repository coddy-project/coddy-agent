import { useEffect, useRef, useState, type ReactNode } from "react";
import { extensionRequest, useExtensions } from "./ExtensionsProvider";
import type { ExtensionEntry } from "./runtime";
import type { SlotName } from "./slots";
import { useT } from "../i18n/I18nProvider";

type Target = {
  id: string;
  title: string;
  surfaces: string[];
  default_surfaces: string[];
};
export type PortableManifest = {
  panels?: Target[];
  recommendations?: Target[];
};
type VNode = {
  draft?: boolean;
  type: string;
  key?: string;
  text?: string;
  label?: string;
  action?: string;
  value?: number;
  values?: number[];
  start?: number;
  count?: number;
  children?: VNode[];
  height?: number;
  commands?: { x: number; y: number; text: string }[];
  regions?: {
    id: string;
    key?: string;
    rect: [number, number, number, number];
    label: string;
  }[];
};
type Offer = {
  description: string;
  action: { type: string; label: string; target: string; command: string };
};
type Frame = {
  key: string;
  title: string;
  placement: string;
  revision: number;
  view?: VNode;
  error?: string;
  warning?: string;
  offer?: Offer;
  command?: string;
};
type Input = {
  id: string;
  rowKey?: string;
  start?: number;
  x?: number;
  y?: number;
  value?: string;
};
type Send = (action: Input, done?: (ok: boolean) => void) => void;
type Field = {
  scope: string;
  session: string;
  label: string;
  text: string;
  pending?: boolean;
  failed?: boolean;
};
type Fields = {
  scope: string;
  session: string;
  values: Record<string, Field>;
  save: (id: string, value?: Field) => void;
};
const json = { "Content-Type": "application/json" };

export function ViewPreferences({ entry }: { entry: ExtensionEntry }) {
  return (
    <PreferenceControls key={entry.id + "/" + entry.sha256} entry={entry} />
  );
}

function PreferenceControls({ entry }: { entry: ExtensionEntry }) {
  const [ready, setReady] = useState(false);
  const [saving, setSaving] = useState(false);
  const [prefs, setPrefs] = useState<Record<string, boolean>>({});
  const [err, error] = useState("");
  const { t } = useT();
  useEffect(() => {
    let stopped = false;
    extensionRequest("/views/preferences")
      .then((r) => r.json())
      .then((p) => {
        if (!stopped) {
          setPrefs(p);
          setReady(true);
        }
      })
      .catch((e) => {
        if (!stopped) error(String(e));
      });
    return () => {
      stopped = true;
    };
  }, [entry.sha256]);
  const update = async (
    contribution: string,
    surface: string,
    visible: boolean | null,
  ) => {
    if (!ready || saving) return;
    try {
      setSaving(true);
      await extensionRequest("/views/preferences", {
        method: "PUT",
        headers: json,
        body: JSON.stringify({
          id: entry.id,
          sha256: entry.sha256,
          contribution,
          surface,
          visible,
        }),
      });
      setPrefs((old) => {
        const key = [entry.id, contribution, surface].join("/");
        const next = { ...old };
        if (visible === null) delete next[key];
        else next[key] = visible;
        return next;
      });
      error("");
    } catch (e) {
      error(String(e));
    } finally {
      setSaving(false);
    }
  };
  return (
    <>
      {err && <p role="alert">{err}</p>}
      {[
        ...(entry.views?.panels ?? []),
        ...(entry.views?.recommendations ?? []),
      ].map((p) => (
        <div className="pv-settings" key={p.id}>
          <strong>{p.title}</strong>
          {["web", "cli"].map((surface) => {
            const key = [entry.id, p.id, surface].join("/");
            const checked = prefs[key] ?? p.default_surfaces.includes(surface);
            return (
              <span key={surface}>
                <label>
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={!ready || saving || !p.surfaces.includes(surface)}
                    onChange={() => void update(p.id, surface, !checked)}
                  />
                  {surface === "web" ? "Web UI" : "CLI"}
                </label>
                {key in prefs && (
                  <button
                    type="button"
                    className="settings-btn"
                    disabled={saving}
                    onClick={() => void update(p.id, surface, null)}
                  >
                    {t("extensions.viewReset")}
                  </button>
                )}
              </span>
            );
          })}
        </div>
      ))}
    </>
  );
}

function SuggestedInstall({ target }: { target: string }) {
  const context = useExtensions();
  const { t } = useT();
  const picker = useRef<HTMLInputElement>(null);
  const [entry, review] = useState<ExtensionEntry | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  async function perform(task: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await task();
    } catch (e) {
      setProblem(String(e));
    } finally {
      setBusy(false);
    }
  }
  async function install(file: File) {
    if (file.size > 32 * 1024 * 1024) throw Error(t("extensions.tooLarge"));
    const response = await extensionRequest(
      "?expected_id=" + encodeURIComponent(target),
      {
        method: "POST",
        headers: { "Content-Type": "application/zip" },
        body: file,
      },
    );
    const selected: ExtensionEntry = await response.json();
    if (
      selected.id !== target ||
      selected.api !== 5 ||
      !selected.views ||
      selected.enabled
    )
      throw Error(t("extensions.viewInstall", { name: target }));
    review(selected);
    await context?.refresh();
  }
  async function enable(selected: ExtensionEntry) {
    if (selected.id !== target) return;
    await extensionRequest("/" + target, {
      method: "PUT",
      headers: json,
      body: JSON.stringify({
        sha256: selected.sha256,
        enabled: true,
        accept_risk: true,
      }),
    });
    await context?.refresh();
  }
  return (
    <div>
      {problem && <p role="alert">{problem}</p>}
      {entry ? (
        <div>
          <strong>
            {entry.id} v{entry.version}
          </strong>
          <div>SHA256 {entry.sha256}</div>
          <div>
            {t("extensions.permissions", {
              list: entry.permissions?.join(", ") || "-",
            })}
          </div>
          <p>{t("extensions.risk")}</p>
          <button
            type="button"
            className="settings-btn"
            disabled={busy}
            onClick={() => void perform(() => enable(entry))}
          >
            {t("extensions.accept")}
          </button>
        </div>
      ) : (
        <>
          <button
            type="button"
            className="pv-primary"
            disabled={busy}
            onClick={() => picker.current?.click()}
          >
            {t("extensions.install")}
          </button>
          <input
            ref={picker}
            type="file"
            hidden
            accept=".zip,application/zip"
            aria-label={t("extensions.viewInstall", { name: target })}
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file) void perform(() => install(file));
            }}
          />
        </>
      )}
    </div>
  );
}

function canRecord() {
  return (
    typeof MediaRecorder !== "undefined" &&
    typeof navigator.mediaDevices?.getDisplayMedia === "function"
  );
}
function Capture({ label }: { label: string }) {
  const { t } = useT();
  const [phase, set] = useState<"idle" | "choosing" | "live" | "preview">(
    "idle",
  );
  const [err, error] = useState("");
  const [url, preview] = useState("");
  const active = useRef<MediaRecorder | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const generation = useRef(0);
  useEffect(
    () => () => {
      generation.current++;
      window.clearTimeout(timer.current);
      const rec = active.current;
      active.current = null;
      rec?.stream.getTracks().forEach((track) => track.stop());
    },
    [],
  );
  useEffect(
    () => () => {
      if (url) URL.revokeObjectURL(url);
    },
    [url],
  );
  async function start() {
    const g = ++generation.current;
    const parts: Blob[] = [];
    let stream: MediaStream | undefined;
    set("choosing");
    error("");
    try {
      stream = await navigator.mediaDevices.getDisplayMedia({
        video: true,
        audio: false,
      });
      if (g !== generation.current) {
        stream.getTracks().forEach((t) => t.stop());
        return;
      }
      const recorder = new MediaRecorder(stream);
      active.current = recorder;
      let size = 0;
      recorder.ondataavailable = ({ data }) => {
        if (g !== generation.current) return;
        parts.push(data);
        size += data.size;
        if (size >= 100 * 1024 * 1024 && recorder.state !== "inactive")
          recorder.stop();
      };
      const stop = () => {
        if (recorder.state !== "inactive") recorder.stop();
      };
      stream.getVideoTracks()[0]?.addEventListener("ended", stop);
      recorder.onstop = () => {
        recorder.stream.getTracks().forEach((t) => t.stop());
        if (g !== generation.current) return;
        window.clearTimeout(timer.current);
        active.current = null;
        if (!size) {
          set("idle");
          return;
        }
        preview(
          URL.createObjectURL(new Blob(parts, { type: recorder.mimeType })),
        );
        set("preview");
      };
      recorder.start(1000);
      set("live");
      timer.current = window.setTimeout(stop, 120000);
    } catch (e) {
      stream?.getTracks().forEach((t) => t.stop());
      if (g === generation.current) {
        error(String(e));
        set("idle");
      }
    }
  }
  return (
    <div>
      {err && <span role="alert">{err}</span>}
      {phase === "preview" ? (
        <>
          <video controls src={url} />
          <a href={url} download="demo">
            {t("extensions.viewSave")}
          </a>
          <button
            type="button"
            onClick={() => {
              preview("");
              set("idle");
            }}
          >
            {t("extensions.viewDiscard")}
          </button>
        </>
      ) : phase === "live" ? (
        <button type="button" onClick={() => active.current?.stop()}>
          ● {t("extensions.viewStop")}
        </button>
      ) : (
        <button
          className="pv-primary"
          type="button"
          disabled={phase !== "idle"}
          onClick={() => void start()}
        >
          {label}
        </button>
      )}
    </div>
  );
}

function ViewNode({
  node: n,
  send,
  rowKey = "",
  draft,
  fields,
}: {
  fields: Fields;
  node: VNode;
  send: Send;
  rowKey?: string;
  draft: (value: string) => void;
}) {
  const children = n.children?.map((node, i) => (
    <ViewNode
      key={node.key ?? i}
      node={node}
      send={send}
      rowKey={node.key ?? rowKey}
      draft={draft}
      fields={fields}
    />
  ));
  switch (n.type) {
    case "button":
      return (
        <button type="button" onClick={() => send({ id: n.action!, rowKey })}>
          {n.label}
        </button>
      );
    case "input": {
      const id = JSON.stringify([fields.scope, rowKey, n.action]);
      const field = fields.values[id];
      return (
        <form
          key={id}
          onSubmit={(e) => {
            e.preventDefault();
            if (!field?.text.trim() || field.pending) return;
            fields.save(id, { ...field, pending: true });
            send({ id: n.action!, rowKey, value: field.text }, (ok) => {
              if (ok && n.draft)
                draft("Reply (" + n.label + "): " + field.text);
              fields.save(
                id,
                ok ? undefined : { ...field, pending: false, failed: true },
              );
            });
          }}
        >
          <input
            aria-label={n.label}
            name="answer"
            maxLength={1024}
            placeholder={n.label}
            value={field?.text ?? ""}
            disabled={field?.pending ?? false}
            onChange={(e) =>
              fields.save(
                id,
                e.target.value
                  ? {
                      scope: fields.scope,
                      session: fields.session,
                      label: n.label!,
                      text: e.target.value,
                    }
                  : undefined,
              )
            }
          />
          <button type="submit" disabled={field?.pending ?? false}>
            ↵
          </button>
        </form>
      );
    }
    case "sparkline":
      return (
        <span>
          {n.values?.map(
            (x) =>
              "▁▂▃▄▅▆▇█"[Math.min(7, Math.max(0, Math.floor((x * 7) / 100)))],
          )}
        </span>
      );
    case "progress":
      return <progress value={n.value} max="100" />;
    case "list": {
      const start = n.start ?? 0,
        size = n.children?.length ?? 0,
        count = n.count ?? 0;
      const page = (d: number) =>
        send({ id: "$scroll", start: Math.max(0, start + d * size) });
      return (
        <div
          tabIndex={0}
          onKeyDown={(e) => {
            if (e.target !== e.currentTarget || e.defaultPrevented) return;
            if (e.key === "PageDown" || e.key === "PageUp") {
              e.preventDefault();
              page(e.key === "PageDown" ? 1 : -1);
            }
          }}
        >
          {children}
          {count > size && (
            <div className="pv-row">
              <button type="button" disabled={!start} onClick={() => page(-1)}>
                ↑
              </button>
              {start + 1}–{start + size} / {count}
              <button
                type="button"
                disabled={start + size >= count}
                onClick={() => page(1)}
              >
                ↓
              </button>
            </div>
          )}
        </div>
      );
    }
    case "draw":
      return (
        <div
          className="pv-draw"
          aria-label={n.label}
          style={{ height: n.height! * 1.6 + "em" }}
        >
          {n.commands?.map((c, i) => (
            <span key={i} style={{ left: c.x + "ch", top: c.y * 1.6 + "em" }}>
              {c.text}
            </span>
          ))}
          {n.regions?.map(({ rect: [x, y, w, h], id, label, key }) => (
            <button
              type="button"
              key={id}
              aria-label={label}
              aria-keyshortcuts={key}
              onKeyDown={(e) => {
                if (key && key === e.key) {
                  e.preventDefault();
                  send({ id, rowKey, x, y });
                }
              }}
              style={{
                left: x + "ch",
                top: y * 1.6 + "em",
                width: w + "ch",
                height: h * 1.6 + "em",
              }}
              onClick={(e) => {
                const rect = e.currentTarget.getBoundingClientRect();
                send({
                  id,
                  rowKey,
                  x:
                    x +
                    (e.detail
                      ? Math.min(
                          w - 1,
                          Math.max(
                            0,
                            Math.floor(
                              ((e.clientX - rect.left) * w) / rect.width,
                            ),
                          ),
                        )
                      : 0),
                  y:
                    y +
                    (e.detail
                      ? Math.min(
                          h - 1,
                          Math.max(
                            0,
                            Math.floor(
                              ((e.clientY - rect.top) * h) / rect.height,
                            ),
                          ),
                        )
                      : 0),
                });
              }}
            />
          ))}
        </div>
      );
    case "diff":
    case "code":
      return <pre>{n.text}</pre>;
    case "row":
      return <div className="pv-row">{children}</div>;
    case "box":
    case "column":
      return <div className="pv-column">{children}</div>;
    default:
      return <span>{n.text}</span>;
  }
}

type PortableTab = {
  row: { key: string; title: string; slot: SlotName; width?: number };
  portable: ReactNode;
};
function slot(placement: string): SlotName {
  switch (placement) {
    case "left":
      return "workspace.left";
    case "right":
      return "workspace.right";
    case "afterTurn":
    case "chat.after":
      return "chat.after";
    case "belowPrompt":
    case "footer":
      return "workspace.footer";
    default:
      return "composer.before";
  }
}

export function usePortableViews(
  session: string | null,
  draft: (s: string) => void,
  select: (slot: SlotName, key: string) => void,
): PortableTab[] {
  const context = useExtensions();
  const enabled = context?.entries?.some(
    (e) => e.api === 5 && e.enabled && e.views,
  );
  const [state, set] = useState<{
    session: string;
    token: string;
    frames: Frame[];
  } | null>(null);
  const [values, setValues] = useState<Record<string, Field>>({});
  const save: Fields["save"] = (id, value) =>
    setValues((old) => {
      const next = { ...old };
      if (value) next[id] = value;
      else delete next[id];
      return next;
    });
  const latestDraft = useRef(draft);
  useEffect(() => {
    latestDraft.current = draft;
  }, [draft]);
  const dispatch = useRef<
    (
      token: string,
      frame: Frame,
      input: Input,
      done?: (ok: boolean) => void,
    ) => void
  >(() => {});
  const { t } = useT();
  useEffect(() => {
    set(null);
    if (!session || !enabled) return;
    let token = "",
      dead = false,
      running = false;
    let currentFrames: Frame[] = [];
    const queue: {
      token: string;
      frame: Frame;
      input: Input;
      done?: (ok: boolean) => void;
    }[] = [];
    let retryAfter = 0;
    const controller = new AbortController();
    const release = () => {
      if (token)
        void extensionRequest("/views", {
          method: "POST",
          headers: json,
          body: JSON.stringify({ session, token, close: true }),
        }).catch(() => {});
      token = "";
      currentFrames = [];
    };
    const poll = async () => {
      if (running || dead || Date.now() < retryAfter) return;
      running = true;
      const job = queue.shift();
      try {
        if (
          job &&
          (job.token !== token ||
            !currentFrames.some(
              (f) =>
                f.key === job.frame.key && f.revision === job.frame.revision,
            ))
        ) {
          job.done?.(false);
          return;
        }
        const response = await extensionRequest("/views", {
          method: "POST",
          headers: json,
          signal: controller.signal,
          body: JSON.stringify({
            session,
            token,
            width: 40,
            height: 18,
            browser: canRecord(),
            input: job
              ? {
                  ...job.input,
                  key: job.frame.key,
                  revision: job.frame.revision,
                }
              : undefined,
          }),
        });
        const data = await response.json();
        job?.done?.(!dead && data.accepted === true);
        token = data.token;
        if (dead) {
          release();
        } else {
          const lease = token;
          const frames: Frame[] = data.frames;
          currentFrames = frames;
          set((old) =>
            old?.session === session &&
            old.token === lease &&
            old.frames.length === frames.length &&
            frames.every(
              (frame, i) =>
                frame.key === old.frames[i]?.key &&
                frame.revision === old.frames[i]?.revision,
            )
              ? old
              : { session, token: lease, frames },
          );
        }
      } catch (err) {
        if (err instanceof Error && "status" in err && err.status === 503)
          retryAfter = Date.now() + 5000;
        release();
        job?.done?.(false);
        for (const item of queue.splice(0)) item.done?.(false);
        if (!dead) set(null);
      } finally {
        running = false;
        if (queue.length) void poll();
      }
    };
    dispatch.current = (lease, frame, input, done) => {
      if (!dead && queue.length < 8) {
        queue.push({ token: lease, frame, input, ...(done ? { done } : {}) });
        void poll();
      } else done?.(false);
    };
    void poll();
    const timer = window.setInterval(() => void poll(), 1000);
    return () => {
      dead = true;
      for (const item of queue.splice(0)) item.done?.(false);
      controller.abort();
      window.clearInterval(timer);
      release();
    };
  }, [session, enabled]);
  if (!session) return [];
  const view = enabled && state?.session === session ? state : null;
  const frames = view?.frames ?? [];
  const lease = view?.token ?? "";
  const scope = (frame: Frame) =>
    JSON.stringify([session, lease, frame.key, frame.revision]);
  const tabs: PortableTab[] = frames.map((frame) => {
    const send: Send = (input, done) =>
      dispatch.current(lease, frame, input, done);
    const offer = frame.offer;
    const destination =
      offer &&
      frames.find(
        (f) =>
          f.key.split("/")[0] === offer.action.target &&
          f.command === offer.action.command &&
          !f.error,
      );
    const row = {
      key: "views:" + frame.key,
      title: frame.title,
      slot: slot(frame.placement),
    };
    return {
      row,
      portable: (
        <div className="pv-body">
          {frame.warning && <span role="alert">{frame.warning}</span>}
          {frame.error && (
            <div role="alert">
              {frame.error}{" "}
              <button type="button" onClick={() => send({ id: "$retry" })}>
                {t("extensions.viewRetry")}
              </button>
            </div>
          )}
          {frame.view && (
            <ViewNode
              node={frame.view}
              send={send}
              draft={(message) => latestDraft.current(message)}
              fields={{ session, scope: scope(frame), values, save }}
            />
          )}
          {offer && (
            <div className="pv-card">
              <div>
                <strong>{frame.title}</strong>
                <div>{offer.description}</div>
                <small>
                  {frame.key.split("/")[0]} → {offer.action.target}
                </small>
              </div>
              {offer.action.target === "capture" &&
              context?.entries.some(
                (e) =>
                  e.id === "capture" &&
                  e.enabled &&
                  e.views?.recommendations?.some((r) => r.id === "record-demo"),
              ) &&
              offer.action.command === "record" &&
              canRecord() ? (
                <Capture label={offer.action.label} />
              ) : destination ? (
                <button
                  type="button"
                  className="pv-primary"
                  onClick={() => {
                    select(
                      slot(destination.placement),
                      "views:" + destination.key,
                    );
                    send({ id: "dismiss" });
                  }}
                >
                  {offer.action.label}
                </button>
              ) : offer.action.type === "installAndRun" &&
                !context?.entries.some(
                  (e) => e.id === offer.action.target && e.enabled,
                ) ? (
                <SuggestedInstall
                  target={offer.action.target}
                  key={offer.action.target}
                />
              ) : (
                <span>
                  {t("extensions.viewInstall", { name: offer.action.target })}
                </span>
              )}
              <button
                type="button"
                aria-label={t("extensions.viewDismiss")}
                onClick={() => send({ id: "dismiss" })}
              >
                ×
              </button>
            </div>
          )}
        </div>
      ),
    };
  });
  // Never bind a reply to a different task that reused the same action ID.
  for (const [id, value] of Object.entries(values)) {
    if (
      value.session !== session ||
      value.pending ||
      (!value.failed && frames.some((f) => scope(f) === value.scope))
    )
      continue;
    tabs.push({
      row: { key: "unsent:" + id, title: value.label, slot: "composer.before" },
      portable: (
        <div className="pv-body" role="alert">
          {t("extensions.viewUnsent")} {value.label}
          <input readOnly aria-label={value.label} value={value.text} />
          <button type="button" onClick={() => save(id)}>
            {t("extensions.viewDismiss")}
          </button>
        </div>
      ),
    });
  }
  return tabs;
}
