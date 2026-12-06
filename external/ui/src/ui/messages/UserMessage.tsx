import { memo, useId, useState } from "react";

import { copyText } from "../clipboard";
import { useT } from "../i18n/I18nProvider";
import { ApiImage, ApiImageLightbox } from "../components/ApiImage";
import { stripCoddyAttachmentsForUserDisplay } from "../skills/stripCoddyAttachments";
import { segmentSlashKnownSpans } from "../skills/segmentComposerSlashSpans";
import {
  formatUtcToLocalFullDetail,
  formatUtcToLocalHM,
} from "./formatMessageTime";
import { MessageCopyIconButton } from "./MessageCopyIconButton";
import { fileTypeIcon } from "./fileTypeIcon";
import { splitDocMentions } from "../docs/docMentions";
import { appNavHrefDocs } from "../scheduler/hashRoute";
import { openWorkspaceFile } from "../files/fileBus";
import { splitQuoteBlocks } from "../chat/quoteDraft";

const USER_MENTION =
  /(^|[\s([])(@(?:"[^"\n]+"|'[^'\n]+'|(?:[~./]|[a-zA-Z0-9_-])[\w./~:@#'"-]*)(?:(?::|#L)\d+(?:-L?\d*)?)?)/g;

function copyableMentions(text: string, keyPrefix: string) {
  const out: React.ReactNode[] = [];
  let last = 0;
  let match: RegExpExecArray | null;
  const re = new RegExp(USER_MENTION.source, "g");
  while ((match = re.exec(text)) !== null) {
    const lead = match[1] ?? "";
    const token = match[2] ?? "";
    const prefix = text.slice(last, match.index) + lead;
    if (prefix)
      out.push(<span key={`${keyPrefix}-text-${last}`}>{prefix}</span>);
    out.push(
      <button
        key={`${keyPrefix}-mention-${match.index}`}
        type="button"
        className="msg-user-token msg-user-token--mention"
        data-testid={`user-token-mention-${token.slice(1).replace(/[^a-zA-Z0-9_-]+/g, "_")}`}
        title={token}
        onClick={() => {
          const path = token.slice(1);
          if (
            (path.includes("/") ||
              path.includes(".") ||
              /^(README|LICENSE|CHANGELOG)(?:$|[:#])/i.test(path)) &&
            !/^(session|rule|agent|coddy):/.test(path)
          )
            openWorkspaceFile(path);
          else void copyText(token);
        }}
      >
        {token}
      </button>,
    );
    last = match.index + match[0].length;
  }
  if (last < text.length)
    out.push(<span key={`${keyPrefix}-tail`}>{text.slice(last)}</span>);
  return out.length > 0 ? out : text;
}

/** Prose of a sent message with reader links and copyable workspace mentions. */
function withDocMentions(text: string, keyPrefix: string) {
  return splitDocMentions(text).map((part, i) => {
    if (part.type === "text") {
      return (
        <span key={`${keyPrefix}-${i}`}>
          {copyableMentions(part.value, `${keyPrefix}-${i}`)}
        </span>
      );
    }
    const cut = part.ref.indexOf("#");
    const href =
      cut < 0
        ? appNavHrefDocs(part.ref)
        : appNavHrefDocs(part.ref.slice(0, cut), part.ref.slice(cut + 1));
    return (
      <a key={`${keyPrefix}-${i}`} className="coddy-doc-mention" href={href}>
        {part.literal}
      </a>
    );
  });
}

function fmtBytes(
  n: number,
  t: (key: string, params?: Record<string, string | number>) => string,
): string {
  if (n < 1024) return t("composer.bytesB", { n });
  if (n < 1024 * 1024)
    return t("composer.bytesKB", { n: (n / 1024).toFixed(1) });
  return t("composer.bytesMB", { n: (n / (1024 * 1024)).toFixed(1) });
}

export const UserMessage = memo(function UserMessage(props: {
  content: string;
  /** The transcript row id, stamped on the row so the transcript window can
   *  find it on screen. */
  rowId?: string;
  createdAtUtc?: string;
  /** Known skill names — renders `/name` tokens as chip spans when the name is in the set. */
  knownSkillNames?: Set<string>;
  /** Called when the user clicks the Edit button. */
  onEdit?: (content: string, userMsgIndex: number) => void;
  /** Index of this message among user messages; passed back to onEdit. */
  userMsgIndex?: number;
  /** This message is loaded into the composer for an edit: the bubble is
   *  marked, and the rows after it read as the ones sending will remove. */
  editing?: boolean;
  /** Set on the prompt of the last edit while the server can still take it
   *  back (rewindUndo): the foot offers Undo. */
  onUndoEdit?: () => void;
  /** An undo is on its way: the control waits for it. */
  undoEditBusy?: boolean;
  /**
   * Files attached to this message. `previewUrl` is the bounded thumbnail (a
   * client-only blob URL until the server snapshot arrives); `url` is the
   * full-size asset a preview card opens enlarged, absent on a message sent
   * before that route existed and on an asset no longer in the bundle.
   */
  files?: {
    name: string;
    mimeType: string;
    sizeBytes?: number;
    previewUrl?: string;
    url?: string;
  }[];
}) {
  const { t } = useT();
  const headingId = useId();
  // The attachment opened over the page, if any: one viewer per message.
  const [lightbox, setLightbox] = useState<{ src: string; alt: string } | null>(
    null,
  );
  const display = stripCoddyAttachmentsForUserDisplay(props.content);
  const timeHM = props.createdAtUtc
    ? formatUtcToLocalHM(props.createdAtUtc)
    : "";
  const timeFull =
    props.createdAtUtc && timeHM
      ? formatUtcToLocalFullDetail(props.createdAtUtc)
      : "";
  // Quotes the prompt carries (Markdown "> " lines, issue #342) read as quotes;
  // the text around them keeps its chips and mentions.
  const blocks = splitQuoteBlocks(display);
  const hasQuotes = blocks.some((b) => b.quote);
  const renderText = (text: string, key: string) => {
    const segments =
      props.knownSkillNames && props.knownSkillNames.size > 0
        ? segmentSlashKnownSpans(text, props.knownSkillNames)
        : null;
    if (!segments) return withDocMentions(text, key);
    return segments.map((seg, i) =>
      seg.type === "slash" ? (
        <span
          key={`${key}-${i}`}
          className="coddy-skill-chip"
          data-testid="coddy-skill-span"
          data-skill-name={seg.name}
        >
          <button
            type="button"
            className="msg-user-token"
            data-testid={`user-token-skill-${seg.name}`}
            title={seg.literal}
            onClick={() => void copyText(seg.literal)}
          >
            {seg.literal}
          </button>
        </span>
      ) : (
        <span key={`${key}-${i}`}>
          {withDocMentions(seg.value, `${key}-${i}`)}
        </span>
      ),
    );
  };

  return (
    <article
      className={`msg-user-stack${(props.userMsgIndex ?? 0) > 0 ? " msg-user-stack--followup" : ""}${props.editing ? " msg-user-stack--editing" : ""}`}
      data-row-id={props.rowId}
      aria-labelledby={headingId}
    >
      <h6 id={headingId} className="sr-only msg-heading">
        {t("messages.userHeading")}
      </h6>
      {props.files && props.files.length > 0 ? (
        <div
          className="msg-user-files"
          aria-label={t("messages.attachedFiles")}
        >
          {props.files.map((f, idx) => {
            const { svg, label } = fileTypeIcon(f.mimeType, f.name);
            const tip =
              f.sizeBytes != null
                ? `${f.name}\n${label} · ${fmtBytes(f.sizeBytes, t)}`
                : `${f.name}\n${label}`;
            // The card shows the bounded thumbnail and opens the original;
            // a message that predates the full-size route opens its preview
            // rather than losing the click.
            const thumbSrc = f.previewUrl || f.url;
            const fullSrc = f.url || f.previewUrl;
            if (thumbSrc && fullSrc) {
              return (
                <span
                  key={idx}
                  className="msg-user-file-chip msg-user-file-chip--image msg-user-file-card"
                  title={tip}
                >
                  <button
                    type="button"
                    className="msg-user-file-card-open"
                    aria-label={t("messages.openAttachmentImage", {
                      fileName: f.name,
                    })}
                    data-testid="msg-user-file-open"
                    onClick={() => setLightbox({ src: fullSrc, alt: f.name })}
                  >
                    <ApiImage
                      className="msg-user-file-thumb"
                      src={thumbSrc}
                      alt=""
                      data-testid="msg-user-file-thumb"
                    />
                  </button>
                </span>
              );
            }
            return (
              <span key={idx} className="msg-user-file-chip" title={tip}>
                <span className="msg-user-file-chip-icon" aria-hidden="true">
                  {svg}
                </span>
                <span className="msg-user-file-chip-name">{f.name}</span>
              </span>
            );
          })}
        </div>
      ) : null}
      {display.trim() !== "" ? (
        <div className="msg msg-user">
          <div className="msg-user-body" data-testid="user-message-body">
            {hasQuotes
              ? blocks.map((b, i) =>
                  b.quote ? (
                    <blockquote
                      key={i}
                      className="msg-user-quote"
                      data-testid="user-message-quote"
                    >
                      {renderText(b.text, `q${i}`)}
                    </blockquote>
                  ) : (
                    <div key={i} className="msg-user-text">
                      {renderText(b.text, `t${i}`)}
                    </div>
                  ),
                )
              : renderText(display, "b")}
          </div>
        </div>
      ) : null}
      <div className="msg-user-foot">
        {props.onUndoEdit ? (
          <button
            type="button"
            className="msg-copy-icon-btn msg-user-undo-edit"
            aria-label={t("messages.undoEdit")}
            title={t("messages.undoEditTitle")}
            data-testid="user-message-undo-edit"
            disabled={props.undoEditBusy === true}
            onClick={() => props.onUndoEdit!()}
          >
            <svg
              className="msg-copy-icon-btn__glyph"
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden
            >
              <path d="M9 14 4 9l5-5" />
              <path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11" />
            </svg>
          </button>
        ) : null}
        <MessageCopyIconButton
          textToCopy={display}
          tooltip={t("messages.copyMessage")}
          ariaLabel={t("messages.copyMessage")}
          dataTestId="user-message-copy"
        />
        {props.onEdit ? (
          <button
            type="button"
            className="msg-copy-icon-btn msg-user-edit"
            aria-label={t("messages.editMessage")}
            title={t("messages.editMessage")}
            data-testid="user-message-edit"
            onClick={() => {
              if (props.userMsgIndex == null) return;
              props.onEdit!(props.content, props.userMsgIndex);
            }}
          >
            <svg
              className="msg-copy-icon-btn__glyph"
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden
            >
              <path d="M3 12a9 9 0 1 0 9-9c-2.5 0-4.9 1-6.7 2.8L3 8" />
              <path d="M3 3v5h5" />
            </svg>
          </button>
        ) : null}
        {timeHM ? (
          <time
            className="msg-user-time"
            dateTime={props.createdAtUtc}
            title={timeFull || undefined}
          >
            {timeHM}
          </time>
        ) : null}
      </div>
      {lightbox ? (
        <ApiImageLightbox
          src={lightbox.src}
          alt={lightbox.alt}
          onClose={() => setLightbox(null)}
        />
      ) : null}
    </article>
  );
});
