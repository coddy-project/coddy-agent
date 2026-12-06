import { useT } from "../i18n/I18nProvider";
import { sameTabInAppNavClick } from "../nav/sameTabInAppNav";
import { appNavHrefSession } from "../scheduler/hashRoute";

export function SubagentParentButton(props: {
  parentId: string;
  expanded?: boolean;
  onOpenSession?: ((sessionId: string) => void) | undefined;
}) {
  const { t } = useT();
  const label = t("chat.subagentReadOnly.openParent");
  return (
    <a
      className={
        props.expanded ? "chat-parent-button is-expanded" : "chat-parent-button"
      }
      data-testid="subagent-readonly-parent-link"
      href={appNavHrefSession(props.parentId)}
      aria-label={label}
      title={label}
      onClick={(event) => {
        const open = props.onOpenSession;
        if (open) sameTabInAppNavClick(event, () => open(props.parentId));
      }}
    >
      <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden>
        <path
          d="M7 3 2 8l5 5M3 8h11"
          stroke="currentColor"
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    </a>
  );
}
