import { useState } from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useT } from "../i18n/I18nProvider";

export function ResponseReport() {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const title = t("responseReport.title");
  const mobile = document.documentElement.dataset.coddyMobile === "true";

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
        opaque
        title={title}
        ariaLabel={title}
        message={t("responseReport.notice")}
        confirmLabel={t("responseReport.openGitHub")}
        confirmLink={
          mobile
            ? { href: "/coddy/mobile/open-report" }
            : {
                href: "https://github.com/coddy-project/coddy-agent/issues/new",
                target: "_blank",
                rel: "noopener noreferrer",
              }
        }
        onCancel={() => setOpen(false)}
      />
    </>
  );
}
