import { useEffect, useRef, useState } from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useT } from "../i18n/I18nProvider";

const reasons = [
  "unsafe",
  "sexual",
  "hate",
  "privacy",
  "misleading",
  "other",
] as const;
type Reason = (typeof reasons)[number];
const excerptLimit = 2000;
const reportTimeoutMs = 10_000;

function limitExcerpt(value: string) {
  return Array.from(value).slice(0, excerptLimit).join("");
}

async function sendReport(reason: Reason, excerpt: string) {
  const mobile = document.documentElement.dataset.coddyMobile === "true";
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), reportTimeoutMs);
  try {
    const response = await fetch(
      mobile
        ? "/coddy/mobile/response-reports"
        : "https://coddy.dev/api/response-reports",
      {
        method: "POST",
        mode: mobile ? "same-origin" : "cors",
        credentials: mobile ? "same-origin" : "omit",
        redirect: "error",
        referrerPolicy: "no-referrer",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          reason,
          ...(excerpt.trim() ? { excerpt } : {}),
        }),
        signal: controller.signal,
      },
    );
    if (response.status !== 201) throw new Error("Unexpected report status");
    const body: { id?: unknown } | null = await response.json();
    const id = body?.id;
    if (typeof id !== "string" || id.length !== 32 || !/^[0-9a-f]+$/.test(id)) {
      throw new Error("Invalid report receipt");
    }
    return id;
  } finally {
    window.clearTimeout(timeout);
  }
}

export function ResponseReport({ content }: { content: string }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState<Reason | "">("");
  const [excerpt, setExcerpt] = useState("");
  const [receipt, setReceipt] = useState("");
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const inFlight = useRef(false);
  const statusRef = useRef<HTMLParagraphElement>(null);
  const title = t("responseReport.title");

  useEffect(() => {
    if (open && (sending || receipt || failed)) statusRef.current?.focus();
  }, [open, sending, receipt, failed]);

  function close() {
    if (inFlight.current) return;
    setOpen(false);
    setReason("");
    setExcerpt("");
    setFailed(false);
  }

  async function submit() {
    if (!reason || inFlight.current || receipt) return;
    inFlight.current = true;
    setSending(true);
    setFailed(false);
    try {
      setReceipt(await sendReport(reason, excerpt));
      setExcerpt("");
    } catch {
      setFailed(true);
    } finally {
      inFlight.current = false;
      setSending(false);
    }
  }

  return (
    <>
      <button
        type="button"
        className="msg-report-btn"
        aria-label={title}
        title={title}
        aria-haspopup="dialog"
        onClick={(event) => {
          event.currentTarget.focus();
          setOpen(true);
        }}
      >
        <svg
          width="16"
          height="16"
          viewBox="0 0 16 16"
          fill="none"
          aria-hidden="true"
        >
          <path
            d="M3.5 14V2.5m0 .5c3-2.6 6 2.6 9 0v7c-3 2.6-6-2.6-9 0"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </button>
      <ConfirmDialog
        open={open}
        panel
        title={title}
        message=""
        ariaLabel={title}
        cancelLabel={receipt ? t("responseReport.done") : t("common.cancel")}
        confirmLabel={t("responseReport.send")}
        confirmDisabled={!reason}
        confirming={sending}
        hideConfirm={Boolean(receipt)}
        onCancel={close}
        onConfirm={() => void submit()}
      >
        {receipt ? (
          <p ref={statusRef} tabIndex={-1} role="status">
            {t("responseReport.receipt")} <code>{receipt}</code>
          </p>
        ) : (
          <>
            <p>{t("responseReport.recipient")}</p>
            <p>{t("responseReport.connection")}</p>
            <label className="response-report-field">
              {t("responseReport.category")}
              <select
                value={reason}
                disabled={sending}
                onChange={(event) => {
                  const value = reasons.find(
                    (item) => item === event.target.value,
                  );
                  setReason(value ?? "");
                }}
              >
                <option value="">{t("responseReport.chooseCategory")}</option>
                {reasons.map((item) => (
                  <option value={item} key={item}>
                    {t(`responseReport.reason.${item}`)}
                  </option>
                ))}
              </select>
            </label>
            <label className="response-report-field">
              {t("responseReport.excerpt")}
              <textarea
                rows={4}
                autoComplete="off"
                value={excerpt}
                disabled={sending}
                onChange={(event) =>
                  setExcerpt(limitExcerpt(event.target.value))
                }
              />
            </label>
            <p>{t("responseReport.secrets")}</p>
            {content.trim() ? (
              <button
                className="confirm-dialog-btn response-report-insert"
                type="button"
                disabled={sending || Boolean(excerpt)}
                onClick={() => setExcerpt(limitExcerpt(content))}
              >
                {t("responseReport.insert")}
              </button>
            ) : null}
            {sending ? (
              <p ref={statusRef} tabIndex={-1} role="status">
                {t("responseReport.sending")}
              </p>
            ) : failed ? (
              <p ref={statusRef} tabIndex={-1} role="alert">
                {t("responseReport.failed")}
              </p>
            ) : null}
          </>
        )}
      </ConfirmDialog>
    </>
  );
}
