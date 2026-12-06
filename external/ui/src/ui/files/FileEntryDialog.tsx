import React, { useState } from "react";
import { useT } from "../i18n/I18nProvider";
import { GitDialog } from "../chat/GitDialog";

/** A single-name form for creating or renaming a workspace entry. */
export function FileEntryDialog(props: {
  title: string;
  description: string;
  initialName?: string;
  submitLabel: string;
  busy?: boolean;
  error?: string;
  onSubmit: (name: string) => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useT();
  const [name, setName] = useState(props.initialName ?? "");
  const [error, setError] = useState("");
  const busy = !!props.busy;

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const value = name.trim();
    if (!value || busy) return;
    if (
      value === "." ||
      value === ".." ||
      value.includes("/") ||
      value.includes("\\")
    ) {
      setError(t("files.entry.invalidName"));
      return;
    }
    setError("");
    await props.onSubmit(value);
  }

  return (
    <GitDialog title={props.title} busy={busy} onClose={props.onClose}>
      <form
        className="git-create-form"
        onSubmit={(event) => void submit(event)}
      >
        <p className="git-dialog-description">{props.description}</p>
        <label htmlFor="files-entry-name">{t("files.entry.name")}</label>
        <input
          id="files-entry-name"
          data-testid="files-entry-name"
          value={name}
          disabled={busy}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={!!(error || props.error)}
          onChange={(event) => {
            setName(event.target.value);
            setError("");
          }}
        />
        {error || props.error ? (
          <p className="git-dialog-error" role="alert">
            {error || props.error}
          </p>
        ) : null}
        <footer className="git-dialog-actions">
          <button
            type="button"
            className="workspace-modal-btn"
            disabled={busy}
            onClick={props.onClose}
          >
            {t("common.cancel")}
          </button>
          <button
            type="submit"
            data-testid="files-entry-submit"
            className="workspace-modal-btn workspace-modal-btn--primary"
            disabled={busy || !name.trim()}
          >
            {props.submitLabel}
          </button>
        </footer>
      </form>
    </GitDialog>
  );
}
