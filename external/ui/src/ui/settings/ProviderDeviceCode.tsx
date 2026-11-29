import { useLayoutEffect, useRef, useState } from "react";
import { copyText } from "../clipboard";
import { IconCheck, IconCopy } from "./icons";
import { useT } from "../i18n/I18nProvider";

export function ProviderDeviceCode({
  code,
  url,
  cancelling,
  onCancel,
  openLabel,
}: {
  code: string;
  url: string;
  cancelling: boolean;
  onCancel: () => void;
  openLabel: string;
}) {
  const { t } = useT();
  const [copyState, setCopyState] = useState<"" | "copied" | "failed">("");
  const version = useRef(0);
  useLayoutEffect(
    () => () => {
      version.current++;
    },
    [],
  );
  const copy = async () => {
    const current = ++version.current;
    setCopyState("");
    const ok = await copyText(code);
    // Reinsert the announcement in a separate task so repeating a successful
    // copy changes the live region even when the clipboard resolves immediately.
    window.setTimeout(() => {
      if (version.current === current) setCopyState(ok ? "copied" : "failed");
    }, 0);
  };
  return (
    <>
      <div className="provider-auth__device-row">
        <div className="browser-setup-field">
          <input
            className="settings-input browser-setup-value"
            aria-label={t("providerAuth.deviceCode")}
            value={code}
            size={code.length}
            readOnly
            spellCheck={false}
          />
          <span className="browser-setup-actions">
            <button
              type="button"
              className="browser-setup-icon"
              aria-label={t("providerAuth.copyCode")}
              title={t("providerAuth.copyCode")}
              onClick={() => void copy()}
            >
              {copyState === "copied" ? <IconCheck /> : <IconCopy />}
            </button>
          </span>
        </div>
        <a
          className="settings-btn settings-btn-icon"
          href={url}
          target="_blank"
          rel="noopener noreferrer"
          title={openLabel}
          aria-label={openLabel}
        >
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.9"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M14 3h7v7m0-7L10 14m0-9H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5" />
          </svg>
        </a>
        <button
          type="button"
          className="settings-btn settings-btn-icon"
          title={t("providerAuth.cancel")}
          aria-label={t("providerAuth.cancel")}
          disabled={cancelling}
          onClick={onCancel}
        >
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.9"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <path d="M5 5l14 14M19 5L5 19" />
          </svg>
        </button>
      </div>
      <span className="sr-only" role="status">
        {copyState === "copied" ? t("providerAuth.codeCopied") : ""}
      </span>
      {copyState === "failed" ? (
        <p className="settings-error" role="alert">
          {t("providerAuth.copyFailed")}
        </p>
      ) : null}
    </>
  );
}
