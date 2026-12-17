import { createContext, useContext } from "react";
import { useT } from "./i18n/I18nProvider";
import { sameTabInAppNavClick } from "./nav/sameTabInAppNav";
import { appNavHrefDocs } from "./scheduler/hashRoute";

export const PanelHelpContext = createContext<
  ((slug: string, anchor: string | null) => void) | null | false
>(null);

export function PanelHelp({
  page,
  newTab = false,
  onNavigate,
  label,
  testId,
}: {
  page: string;
  newTab?: boolean;
  onNavigate?: () => void;
  label?: string;
  testId?: string;
}) {
  const { t } = useT();
  const open = useContext(PanelHelpContext);
  // A standalone relay does not serve the built-in reader.
  if (open === false) return null;
  const [slug = page, anchor] = page.split("#", 2);
  const title = label ?? t("docs.panelHelp");
  return (
    <a
      className="panel-help"
      href={appNavHrefDocs(slug, anchor)}
      aria-label={title}
      title={title}
      data-testid={testId}
      target={newTab ? "_blank" : undefined}
      rel={newTab ? "noopener" : undefined}
      onClick={(event) => {
        if (open && !newTab) {
          sameTabInAppNavClick(event, () => {
            onNavigate?.();
            open(slug, anchor ?? null);
          });
        }
      }}
    >
      <svg
        width="14"
        height="14"
        viewBox="0 0 14 14"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.2"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden
      >
        <circle cx="7" cy="7" r="5.4" />
        <path d="M5.5 5.55a1.5 1.5 0 1 1 2.25 1.3C7.2 7.16 7 7.45 7 8" />
        <circle cx="7" cy="9.8" r="0.65" fill="currentColor" stroke="none" />
      </svg>
    </a>
  );
}
