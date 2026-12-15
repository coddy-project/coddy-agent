import { useLayoutEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { useT } from "../i18n/I18nProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { HeroComposer } from "../chat/HeroComposer";
import type { NewChatComposer } from "./types";

/**
 * The start screen's composer, in a dialog over the board: the very component
 * the home hero renders, with the same props and handlers, so the two never
 * hold two different sets of controls. The text and the attachments it shows
 * are the board's own draft (App keeps them apart from the composer of any
 * conversation), and a send hands the turn to App and closes the dialog.
 */
export function NewChatDialog({
  composer,
  onClose,
}: {
  composer: NewChatComposer;
  onClose: () => void;
}) {
  const { t } = useT();
  const dialogRef = useRef<HTMLDivElement | null>(null);
  useEscapeCloses(true, onClose);
  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    if (dialog && !dialog.contains(document.activeElement)) {
      dialog.focus({ preventScroll: true });
    }
  }, []);

  return createPortal(
    <div
      className="dashboard-dialog-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div
        className="dashboard-dialog"
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={t("dashboard.newChat.title")}
        data-testid="dashboard-new-chat-dialog"
        onKeyDown={(event) => {
          if (event.key !== "Tab" || event.defaultPrevented) return;
          const dialog = event.currentTarget;
          const stops = dialog.querySelectorAll<HTMLElement>(
            'button:not(:disabled), input:not(:disabled):not([tabindex="-1"]), textarea:not(:disabled), select:not(:disabled), [tabindex]:not([tabindex="-1"])',
          );
          const first = stops[0];
          const last = stops[stops.length - 1];
          if (
            (event.shiftKey &&
              (event.target === first || event.target === dialog)) ||
            (!event.shiftKey && event.target === last)
          ) {
            event.preventDefault();
            (event.shiftKey ? last : first)?.focus();
          }
        }}
      >
        <div className="dashboard-dialog-head">
          <h2 className="dashboard-dialog-title">
            {t("dashboard.newChat.title")}
          </h2>
          <button
            type="button"
            className="sessions-close"
            aria-label={t("dashboard.newChat.close")}
            onClick={onClose}
          >
            ×
          </button>
        </div>
        <HeroComposer
          {...composer}
          pickerLayerClassName="slash-picker--over-dashboard"
          pickerOpensDown
          onSend={(text, files) => {
            composer.onSend(text, files);
            onClose();
          }}
        />
      </div>
    </div>,
    document.body,
  );
}
