import { useEffect, useRef, useState } from "react";
import { useT } from "../i18n/I18nProvider";
import type { SubagentTranscriptMeta } from "./subagentTranscript";
import { subagentModelLabel } from "./subagentTranscript";

/**
 * The composer slot of a delegated child's transcript: a plain text field and
 * a send button, nothing else. It is deliberately not the Composer - a child
 * takes text through POST /coddy/sessions/{id}/subagent-message only, so no
 * mode, model, permission or toolset controls exist here to suggest an
 * authority the child does not have. The text goes to the running child as a
 * steer, or resumes a finished one, as the server decides; a refusal is shown
 * under the field with the draft kept, the way a failed composer send is.
 *
 * The draft lives in the caller so a quote taken from the transcript can be
 * appended to it; `focusEpoch` bumps when one is taken and puts the caret at
 * the end.
 */
export function SubagentMessageBox(props: {
  meta: SubagentTranscriptMeta;
  draft: string;
  onDraftChange: (v: string) => void;
  /** Resolves once the server accepted the text; rejects with its message. */
  onSend: (text: string) => Promise<void>;
  /** The levels the child's model offers, where the model list is known. */
  reasoningLevels?: readonly string[] | undefined;
  /** Bumps to focus the field with the caret at the end (a quote was taken). */
  focusEpoch?: number;
  /** The docked box is expanded over the chat, by the screen's expand control. */
  expanded?: boolean;
  /** The height the expanded box takes, computed by the screen's own room. */
  expandedHeight?: number;
}) {
  const { t } = useT();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const taRef = useRef<HTMLTextAreaElement | null>(null);
  const name = props.meta.name.trim();
  const model = subagentModelLabel(
    props.meta,
    props.reasoningLevels,
    t("chat.subagentReadOnly.reasoningDefault"),
  );
  const placeholder = name
    ? t("chat.subagentMessage.placeholder", { name })
    : t("chat.subagentMessage.placeholderUnnamed");

  // The field follows its text up to a bound, the way the composer's does.
  useEffect(() => {
    const ta = taRef.current;
    if (!ta) return;
    ta.style.height = "auto";
    ta.style.height = `${Math.min(ta.scrollHeight, 160)}px`;
  }, [props.draft]);

  useEffect(() => {
    if (!props.focusEpoch) return;
    const ta = taRef.current;
    ta?.focus();
    ta?.setSelectionRange(ta.value.length, ta.value.length);
  }, [props.focusEpoch]);

  const send = async () => {
    const text = props.draft.trim();
    if (!text || pending) return;
    setPending(true);
    setError("");
    try {
      await props.onSend(text);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setPending(false);
    }
  };

  return (
    <div
      className={
        props.expanded
          ? "subagent-message-box is-expanded"
          : "subagent-message-box"
      }
      style={
        props.expanded && props.expandedHeight
          ? { height: props.expandedHeight }
          : undefined
      }
      data-testid="subagent-message-box"
      aria-busy={pending || undefined}
    >
      {model ? (
        <span className="subagent-message-model">
          {t("chat.subagentReadOnly.model", { model })}
        </span>
      ) : null}
      <div className="subagent-message-row">
        <textarea
          ref={taRef}
          className="subagent-message-input"
          data-testid="subagent-message-input"
          rows={1}
          value={props.draft}
          placeholder={placeholder}
          aria-label={placeholder}
          disabled={pending}
          onChange={(e) => props.onDraftChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void send();
            }
          }}
        />
        <button
          type="button"
          className="composer-icon composer-send-play subagent-message-send"
          data-testid="subagent-message-send"
          aria-label={t("chat.subagentMessage.send")}
          disabled={pending || !props.draft.trim()}
          onClick={() => void send()}
        >
          <span className="composer-send-glyph" aria-hidden="true">
            <svg viewBox="0 0 12 12" fill="currentColor" width="17" height="17">
              <path d="M2 0L11 6L2 12Z" />
            </svg>
          </span>
        </button>
      </div>
      {pending ? (
        <div className="subagent-message-status" role="status">
          {t("chat.subagentMessage.sending")}
        </div>
      ) : null}
      {error ? (
        <div className="subagent-message-error" role="alert">
          {error}
        </div>
      ) : null}
    </div>
  );
}
