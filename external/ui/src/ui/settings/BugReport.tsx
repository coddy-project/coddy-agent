import { useState } from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useT } from "../i18n/I18nProvider";

export function BugReport() {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const title = t("bugReport.title");
  const mobile = document.documentElement.dataset.coddyMobile === "true";

  return (
    <>
      <button
        type="button"
        className="settings-support-action"
        aria-label={title}
        title={title}
        aria-haspopup="dialog"
        onClick={(event) => {
          event.currentTarget.focus();
          setOpen(true);
        }}
      >
        <svg
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M9 8V6a3 3 0 0 1 6 0v2M10 4 8 2m6 2 2-2" />
          <rect x="6" y="8" width="12" height="13" rx="6" />
          <path d="M12 14v7M7 10 3 7m3 7H2m5 4-4 3m14-11 4-3m-3 7h4m-5 4 4 3" />
        </svg>
      </button>
      <ConfirmDialog
        open={open}
        opaque
        title={title}
        ariaLabel={title}
        message={t("bugReport.notice")}
        confirmLabel={t("bugReport.openGitHub")}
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
