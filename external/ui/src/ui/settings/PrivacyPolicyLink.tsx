import { useT } from "../i18n/I18nProvider";

export function PrivacyPolicyLink() {
  const { t } = useT();
  const label = t("settings.privacyPolicy");
  if (document.documentElement.dataset.coddyMobile === "true") {
    return (
      <button
        type="button"
        className="settings-privacy-policy"
        onClick={() => window.dispatchEvent(new Event("coddy:mobile-privacy"))}
      >
        {label}
      </button>
    );
  }
  return (
    <a
      className="settings-privacy-policy"
      href="https://coddy.dev/privacy/agent/"
      target="_blank"
      rel="noopener noreferrer"
    >
      {label}
    </a>
  );
}
