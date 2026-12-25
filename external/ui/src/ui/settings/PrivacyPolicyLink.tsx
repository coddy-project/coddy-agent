import { useT } from "../i18n/I18nProvider";
import { IconShield } from "./icons";

export function PrivacyPolicyLink() {
  const { t } = useT();
  const label = t("settings.privacyPolicy");
  const props = {
    className: "settings-support-action",
    "aria-label": label,
    title: label,
  };
  if (document.documentElement.dataset.coddyMobile === "true") {
    return (
      <button
        type="button"
        {...props}
        onClick={() => window.dispatchEvent(new Event("coddy:mobile-privacy"))}
      >
        <IconShield />
      </button>
    );
  }
  return (
    <a
      {...props}
      href="https://coddy.dev/privacy/agent/"
      target="_blank"
      rel="noopener noreferrer"
    >
      <IconShield />
    </a>
  );
}
