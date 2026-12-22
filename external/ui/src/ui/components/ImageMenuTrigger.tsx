import { useT } from "../i18n/I18nProvider";

/** The trigger's three dots, centred in their viewBox so the box alone places them. */
export function IconActions() {
  return (
    <svg
      width="15"
      height="15"
      viewBox="0 0 24 24"
      fill="currentColor"
      aria-hidden="true"
    >
      <circle cx="12" cy="5" r="1.7" />
      <circle cx="12" cy="12" r="1.7" />
      <circle cx="12" cy="19" r="1.7" />
    </svg>
  );
}

/** iOS may reserve a long press for its own image callout. */
export function ImageMenuTrigger({ name }: { name: string }) {
  const { t } = useT();
  return (
    <button
      type="button"
      className="image-menu-trigger"
      aria-haspopup="menu"
      aria-label={t("messages.artifactActions", { fileName: name })}
      onClick={({ currentTarget: trigger }) => {
        const img = trigger
          .closest(".msg-generated-picture, .docs-lightbox")
          ?.querySelector("img");
        const { left, bottom } = trigger.getBoundingClientRect();
        img?.dispatchEvent(
          new MouseEvent("contextmenu", {
            bubbles: true,
            cancelable: true,
            clientX: left,
            clientY: bottom,
            relatedTarget: trigger,
          }),
        );
      }}
    >
      <IconActions />
    </button>
  );
}
