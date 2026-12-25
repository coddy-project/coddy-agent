import React, { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { useT } from "../i18n/I18nProvider";

export type ConfirmDialogVariant = "danger" | "primary";

export type ConfirmDialogProps = {
  open: boolean;
  /** Short question shown as the dialog heading, e.g. "Delete chat?". */
  title: string;
  /** Longer explanatory body. Optional. */
  message?: string | undefined;
  /** Label on the affirmative action button. */
  confirmLabel: string;
  /** Label on the dismissal button. Defaults to "Cancel". */
  cancelLabel?: string | undefined;
  /** danger = red destructive action; primary = accent-coloured action. */
  variant?: ConfirmDialogVariant | undefined;
  /** No affirmative action is available in this state. */
  hideConfirm?: boolean;
  /** Used for aria-label on the dialog itself. */
  ariaLabel: string;
  onCancel: () => void;
  /**
   * Which button holds the focus when the dialog opens. Cancel by default, so
   * a stray Enter cannot confirm a delete; "confirm" is for a caller whose
   * control does nothing else - there the keyboard should be able to answer
   * the question it just asked.
   */
  initialFocus?: "cancel" | "confirm" | undefined;
  /** When true, action buttons are disabled (e.g. while a DELETE is in flight). */
  confirming?: boolean | undefined;
  confirmDisabled?: boolean | undefined;
  dataTestId?: string | undefined;
  /**
   * A second action between Cancel and the affirmative one, for a question
   * with two answers besides "not now" (keep a worktree, or remove it).
   */
  secondary?:
    | {
        label: string;
        variant: ConfirmDialogVariant;
        onClick: () => void;
        disabled?: boolean | undefined;
        dataTestId?: string | undefined;
      }
    | undefined;
  /** What the question is about, under the message. */
  children?: React.ReactNode;
  /** A wider card, for three actions with longer labels on one line. */
  wide?: boolean | undefined;
  /** Full-width scrollable form between a standard panel head and fixed actions. */
  panel?: boolean;
  /** Keep the panel opaque over the content behind it. */
  opaque?: boolean;
  /** Optional portal host, for dialogs inside a fullscreen element. */
  container?: Element | null;
} & (
  | { onConfirm: () => void; confirmLink?: never }
  | {
      onConfirm?: never;
      confirmLink: { href: string; target?: "_blank"; rel?: string };
    }
);

// ConfirmDialog is the shared presentational confirmation popup used by every
// destructive action (delete session, delete scheduler job, ...). It mirrors the
// WorkspaceFolderModal shell: a portal to document.body, role="dialog"
// aria-modal="true", backdrop + click-outside + Escape to cancel, and a
// Cancel / action pair. Visual styling lives in styles/components/_confirm-dialog.scss.
export function ConfirmDialog(props: ConfirmDialogProps) {
  const { t } = useT();
  const {
    open,
    title,
    message,
    confirmLabel,
    variant = "primary",
    ariaLabel,
    onConfirm,
    confirmLink,
    onCancel,
    initialFocus = "cancel",
    confirming = false,
    dataTestId,
  } = props;
  const cancelLabel = props.cancelLabel ?? t("common.cancel");

  // Focus Cancel first for destructive actions: an accidental Enter must not
  // confirm a delete. Kept as a ref so we can move focus without re-render loops.
  const cancelRef = useRef<HTMLButtonElement | null>(null);
  const confirmRef = useRef<HTMLButtonElement | null>(null);
  const confirmLinkRef = useRef<HTMLAnchorElement | null>(null);
  const dialogRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    // Whatever opened the dialog (the 🗑 row button, the sheet Delete button)
    // gets focus back on close, the way the native confirm() used to.
    const opener = document.activeElement as HTMLElement | null;
    // Move focus to the button the caller asked for (Cancel by default, where
    // Escape and Enter both dismiss).
    const id = window.setTimeout(() => {
      if (initialFocus === "confirm") {
        (confirmRef.current ?? confirmLinkRef.current)?.focus();
      } else {
        cancelRef.current?.focus();
      }
    }, 0);
    return () => {
      window.clearTimeout(id);
      if (opener && opener.isConnected) {
        opener.focus();
      }
    };
  }, [open, initialFocus]);

  // Escape cancels the dialog, Tab stays inside it. Listens on window in the
  // CAPTURE phase and stops the event: the dialog is the topmost layer, so the
  // drawer/sheet underneath (the sessions + scheduler Escape handler in App.tsx)
  // must not close alongside it — the native confirm() blocked those keys too.
  useEffect(() => {
    if (!open) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        onCancel();
        return;
      }
      if (e.key !== "Tab") {
        return;
      }
      // aria-modal="true" promises the rest of the page is inert; the portal
      // renders outside the shell DOM order, so wrap Tab by hand.
      const card = dialogRef.current;
      if (!card) {
        return;
      }
      const nodes = Array.from(
        card.querySelectorAll<HTMLElement>(
          "button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), a[href]",
        ),
      );
      const first = nodes[0];
      const last = nodes[nodes.length - 1];
      if (!first || !last) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      const active = document.activeElement as HTMLElement | null;
      const inside = card.contains(active);
      if (
        e.shiftKey ? active === first || !inside : active === last || !inside
      ) {
        e.preventDefault();
        e.stopPropagation();
        (e.shiftKey ? last : first).focus();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open, onCancel]);

  if (!open) {
    return null;
  }

  const confirmClass =
    variant === "danger"
      ? "confirm-dialog-btn confirm-dialog-btn--danger"
      : "confirm-dialog-btn confirm-dialog-btn--primary";

  return createPortal(
    <div
      className="confirm-dialog-backdrop"
      onMouseDown={(e) => {
        // Only treat a direct click on the scrim as cancel; clicks that start
        // inside the card must not dismiss the dialog.
        if (e.target === e.currentTarget) {
          onCancel();
        }
      }}
    >
      <div
        ref={dialogRef}
        className={[
          "confirm-dialog",
          props.panel
            ? "confirm-dialog--panel"
            : props.wide
              ? "confirm-dialog--wide"
              : "",
          props.opaque ? "confirm-dialog--opaque" : "",
        ]
          .filter(Boolean)
          .join(" ")}
        role="dialog"
        aria-modal="true"
        aria-label={ariaLabel}
        data-testid={dataTestId}
      >
        {props.panel ? (
          <>
            <header className="sessions-head">
              <span>{title}</span>
              <button
                type="button"
                className="sessions-close"
                aria-label={t("common.close")}
                disabled={confirming}
                onClick={onCancel}
              >
                ×
              </button>
            </header>
            <div className="confirm-dialog-content">{props.children}</div>
          </>
        ) : (
          <div className="confirm-dialog-body">
            <span
              className={
                variant === "danger"
                  ? "confirm-dialog-icon confirm-dialog-icon--danger"
                  : "confirm-dialog-icon confirm-dialog-icon--primary"
              }
              aria-hidden="true"
            >
              {variant === "danger" ? (
                <svg
                  viewBox="0 0 24 24"
                  width="22"
                  height="22"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M3 6h18" />
                  <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
                  <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                  <path d="M10 11v6" />
                  <path d="M14 11v6" />
                </svg>
              ) : (
                <svg
                  viewBox="0 0 24 24"
                  width="22"
                  height="22"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <circle cx="12" cy="12" r="10" />
                  <path d="M12 16v-4" />
                  <path d="M12 8h.01" />
                </svg>
              )}
            </span>
            <div className="confirm-dialog-text">
              <h2 className="confirm-dialog-title">{title}</h2>
              {message ? (
                <p className="confirm-dialog-message">{message}</p>
              ) : null}
              {props.children}
            </div>
          </div>
        )}
        <div className="confirm-dialog-actions">
          <button
            ref={cancelRef}
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--cancel"
            onClick={onCancel}
            disabled={confirming}
          >
            {cancelLabel}
          </button>
          {props.secondary ? (
            <button
              type="button"
              className={
                props.secondary.variant === "danger"
                  ? "confirm-dialog-btn confirm-dialog-btn--danger"
                  : "confirm-dialog-btn confirm-dialog-btn--primary"
              }
              onClick={props.secondary.onClick}
              disabled={confirming || props.secondary.disabled === true}
              data-testid={props.secondary.dataTestId}
            >
              {props.secondary.label}
            </button>
          ) : null}
          {props.hideConfirm ? null : confirmLink ? (
            confirming || props.confirmDisabled ? null : (
              <a
                ref={confirmLinkRef}
                className={confirmClass}
                {...confirmLink}
                // Keep the anchor mounted until the host receives the navigation.
                onClick={() => window.setTimeout(onCancel, 0)}
              >
                {confirmLabel}
              </a>
            )
          ) : (
            <button
              ref={confirmRef}
              type="button"
              className={confirmClass}
              onClick={onConfirm}
              disabled={confirming || props.confirmDisabled}
            >
              {confirmLabel}
            </button>
          )}
        </div>
      </div>
    </div>,
    props.container ?? document.body,
  );
}
