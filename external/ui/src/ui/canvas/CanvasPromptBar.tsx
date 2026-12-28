import {
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type SetStateAction,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { PaneHidden } from "../components/PanePortal";
import {
  useCanvasComposerHost,
  type CanvasComposerHost,
} from "../chat/CanvasComposer";
import type { QueueMode } from "../chat/Composer";
import type { CanvasBoard, CanvasItem } from "./api";
import type { CanvasChatProps } from "./CanvasBoard";
import { sketchPrompt } from "./askSketch";
import type { SketchData } from "./sketch";
import { composeCanvasPrompt, pickLabel, type CanvasPick } from "./pickPrompt";
import {
  makeCanvasToken,
  normalizeTokenEdit,
  type CanvasToken,
} from "./canvasTokens";

type Pick = CanvasPick & { token: CanvasToken };
type Draft = {
  text: string;
  picks: Pick[];
  files: File[];
  sketch?: { item: CanvasItem; data?: SketchData } | undefined;
  error?: string | undefined;
};
const empty: Draft = { text: "", picks: [], files: [] };

// Keep the board draft when the user switches tabs. A refusal may arrive
// after unmount, or while the user is already writing another message.
class BoardDraft {
  private current = empty;
  private seq = 0;
  private listeners = new Set<() => void>();
  read = () => this.current;
  subscribe = (fn: () => void) => {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  };
  change(patch: Partial<Draft>) {
    this.current = { ...this.current, ...patch };
    for (const fn of this.listeners) fn();
  }
  setFiles = (update: SetStateAction<File[]>) => {
    this.change({
      files: typeof update === "function" ? update(this.current.files) : update,
    });
  };
  add(p: Omit<CanvasPick, "id">) {
    const id = `pick-${++this.seq}`;
    const { text, picks } = this.current;
    const prefix = text + (text && !/\s$/.test(text) ? " " : "");
    const token = makeCanvasToken(
      id,
      pickLabel(p),
      [p.page, p.element.selector, p.note].filter(Boolean).join("\n"),
      prefix.length,
    );
    this.change({
      text: prefix + token.literal + " ",
      picks: [...picks, { ...p, id, token }],
    });
  }
  removeFrame(id: string) {
    const { text, picks } = this.current;
    const kept: Pick[] = [];
    let result = "",
      cursor = 0;
    for (const p of picks) {
      const pos = p.token.start;
      if (pos === undefined) continue;
      if (p.frameId === id) {
        result += text.slice(cursor, pos);
        cursor = pos + p.token.literal.length;
      } else kept.push(shiftPick(p, result.length - cursor));
    }
    this.change({ text: result + text.slice(cursor), picks: kept });
  }
  restore(sent: Draft, error?: string) {
    const cur = this.current;
    const append =
      cur.text.trim() &&
      (cur.picks.length || cur.text.trim() !== sent.text.trim());
    const prefix = sent.text + (append && sent.text ? "\n\n" : "");
    this.change({
      text: append ? prefix + cur.text : sent.text,
      picks: [
        ...sent.picks,
        ...cur.picks.map((p) => shiftPick(p, prefix.length)),
      ],
      files: [...sent.files, ...cur.files],
      sketch: cur.sketch ?? sent.sketch,
      error,
    });
  }
}
function shiftPick(p: Pick, offset: number): Pick {
  if (!offset || p.token.start === undefined) return p;
  return { ...p, token: { ...p.token, start: p.token.start + offset } };
}

const drafts = new Map<string, BoardDraft>();
export function canvasDraft(key: string) {
  let draft = drafts.get(key);
  if (!draft) {
    draft = new BoardDraft();
    drafts.set(key, draft);
  }
  return draft;
}
export function clearCanvasDrafts() {
  drafts.clear();
}

// Expand each live reference in place. Never parse new picks from pasted text.
function promptOf({ text, picks }: Draft) {
  const parts: string[] = [];
  let start = 0;
  for (const p of picks) {
    const pos = p.token.start;
    if (
      pos === undefined ||
      pos < start ||
      !text.startsWith(p.token.literal, pos)
    )
      continue;
    parts.push(text.slice(start, pos).trim(), composeCanvasPrompt([p], ""));
    start = pos + p.token.literal.length;
  }
  parts.push(text.slice(start).trim());
  return parts.filter(Boolean).join("\n\n");
}

type Props = {
  sessionId: string;
  draft: BoardDraft;
  board: CanvasBoard | null;
  open: boolean;
  setOpen: (open: boolean) => void;
  onHighlight: (p: CanvasPick | undefined) => void;
  onSend: CanvasChatProps["onSend"];
  onSent: () => void;
  multimodal: boolean;
  onChat: () => void;
  onHold: (() => void) | undefined;
  onStop: (() => void) | undefined;
};

/** A launcher and a portal target, never a second chat field. */
export function CanvasPromptBar({
  sessionId,
  draft,
  board,
  open,
  setOpen,
  onHighlight,
  onSend,
  onSent,
  multimodal,
  onChat,
  onHold,
  onStop,
}: Props) {
  const { t } = useT();
  const hidden = useContext(PaneHidden);
  const state = useSyncExternalStore(draft.subscribe, draft.read);
  const { text, picks, sketch, files, error } = state;
  const tokens = useMemo(() => picks.map((p) => p.token), [picks]);
  const [target, setTarget] = useState<HTMLDivElement | null>(null);
  const launcher = useRef<HTMLButtonElement>(null);
  const [sending, setSending] = useState(false);
  const [hover, setHover] = useState<string | null>(null);
  const active = open && !hidden;
  useLayoutEffect(() => {
    onHighlight(active ? picks.find((p) => p.id === hover) : undefined);
    if (!active) setHover(null);
  }, [active, picks, hover, onHighlight]);
  const close = useCallback(() => {
    setOpen(false);
    requestAnimationFrame(() =>
      launcher.current?.focus({ preventScroll: true }),
    );
  }, [setOpen]);
  const edit = useCallback(
    (value: string, caret?: number) => {
      if (!tokens.length) {
        draft.change({ text: value });
        return;
      }
      const field = target?.querySelector<HTMLTextAreaElement>("#composer");
      const next = normalizeTokenEdit(
        text,
        value,
        tokens,
        caret ?? (field?.value === value ? field.selectionStart : undefined),
      );
      let updated = picks;
      if (
        tokens.length !== next.tokens.length ||
        tokens.some((token, i) => token !== next.tokens[i])
      ) {
        const kept = new Map(next.tokens.map((token) => [token.id, token]));
        updated = picks.flatMap((p) => {
          const token = kept.get(p.id);
          return token ? [{ ...p, token }] : [];
        });
      }
      draft.change({ text: next.text, picks: updated });
      if (next.caret !== undefined) {
        const at = next.caret;
        requestAnimationFrame(() => {
          if (field?.value === next.text) field.setSelectionRange(at, at);
        });
      }
    },
    [text, picks, tokens, target, draft],
  );
  const submit = useCallback(
    async (mode?: QueueMode) => {
      if (
        sending ||
        draft.read() !== state ||
        (sketch && (!board || board.error))
      )
        return;
      let prompt = promptOf(state);
      let attachments = files;
      if (sketch && board) {
        setSending(true);
        try {
          const rendered = await sketchPrompt(
            sessionId,
            board,
            board.items.find(
              (n) =>
                n.sketch &&
                n.id === sketch.item.id &&
                n.file === sketch.item.file,
            ) ?? sketch.item,
            sketch.data,
            multimodal,
          );
          if (!target?.isConnected || draft.read() !== state) {
            draft.change({ error: t("canvas.compose.cancelled") });
            return;
          }
          prompt = [prompt, rendered.text].filter(Boolean).join("\n\n");
          attachments = [...files, ...rendered.files];
        } catch (err) {
          draft.change({ error: String(err) });
          return;
        } finally {
          setSending(false);
        }
      }
      if (!prompt && !attachments.length) return;
      draft.change({ ...empty, sketch: undefined, error: undefined });
      const restore = (reason?: string) => draft.restore(state, reason);
      if (mode) onSend(prompt, restore, attachments, mode);
      else if (attachments.length) onSend(prompt, restore, attachments);
      else onSend(prompt, restore);
      onSent();
    },
    [
      sending,
      draft,
      state,
      board,
      sketch,
      files,
      sessionId,
      multimodal,
      target,
      onSend,
      onSent,
      t,
    ],
  );
  const host = useMemo<CanvasComposerHost | null>(
    () =>
      active && target
        ? {
            sessionId,
            target,
            value: text,
            onChange: edit,
            files,
            setFiles: draft.setFiles,
            tokens,
            onHover: setHover,
            onClose: close,
            onSend: submit,
            sending: sending || !!(sketch && (!board || board.error)),
            hasSketch: !!sketch,
          }
        : null,
    [
      active,
      target,
      sessionId,
      text,
      edit,
      files,
      draft,
      tokens,
      close,
      submit,
      board,
      sending,
      sketch,
    ],
  );
  useCanvasComposerHost(host);
  const hasDraft = !!(text.trim() || sketch || files.length);
  return (
    <div
      className={"canvas-bar" + (open ? " is-open" : "")}
      data-testid="canvas-bar"
    >
      {error && (
        <div className="canvas-send-error" role="alert">
          {error}
        </div>
      )}
      <div className="canvas-compose-tools">
        {open && sketch && (
          <span className="canvas-pick canvas-pick--sketch">
            <span className="canvas-pick-name">
              {sketch.item.file ?? sketch.item.id}
            </span>
            <button
              type="button"
              className="canvas-pick-remove"
              aria-label={t("canvas.sketchRemove")}
              data-testid="canvas-sketch-remove"
              onClick={() => draft.change({ sketch: undefined })}
            >
              ×
            </button>
          </span>
        )}
        {onStop && !open && (
          <button
            type="button"
            data-testid="canvas-stop"
            className="composer-send-stop"
            aria-label={t("canvas.stop")}
            title={t("canvas.stop")}
            onClick={onStop}
          >
            <span className="composer-stop-square" aria-hidden="true" />
          </button>
        )}
        <button
          type="button"
          data-testid="canvas-chat"
          className="canvas-bar-chat"
          title={t("canvas.toChat")}
          onClick={onChat}
        >
          {t("canvas.chat")}
        </button>
        {onHold && (
          <button
            type="button"
            data-testid="canvas-hold"
            className="canvas-hold"
            aria-label={t("canvas.hold")}
            title={t("canvas.holdTitle")}
            onClick={onHold}
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <rect x="5" y="10" width="14" height="11" rx="2" />
              <path d="M8 10V7a4 4 0 0 1 8 0v3m-4 5v2" />
            </svg>
          </button>
        )}
        {!open && (
          <button
            type="button"
            ref={launcher}
            data-testid="canvas-compose-open"
            className="canvas-compose-open"
            onClick={() => setOpen(true)}
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M20 14v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h6" />
              <path d="m17 3 4 4-10 10-5 1 1-5z" />
            </svg>
            {t(
              hasDraft && !picks.length
                ? "canvas.compose.resume"
                : "canvas.compose.open",
            )}
            {picks.length > 0 && (
              <span
                className="canvas-compose-count"
                data-testid="canvas-compose-count"
                aria-live="polite"
              >
                {picks.length}
              </span>
            )}
          </button>
        )}
        {open && (
          <button
            type="button"
            data-testid="canvas-compose-close"
            title={t("canvas.compose.close")}
            aria-label={t("canvas.compose.close")}
            onClick={close}
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="m3 6 5 5 5-5" />
            </svg>
          </button>
        )}
      </div>
      {open && <div className="canvas-compose-target" ref={setTarget} />}
    </div>
  );
}
