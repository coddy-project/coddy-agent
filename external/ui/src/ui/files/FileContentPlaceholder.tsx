import { useT } from "../i18n/I18nProvider";

export function FileContentPlaceholder() {
  const { t } = useT();
  return (
    <div
      className="files-content-placeholder"
      data-testid="files-content-placeholder"
      role="status"
      aria-label={t("files.loading")}
    >
      {[62, 43, 74, 54, 35, 67, 47, 28].map((width) => (
        <div key={width} aria-hidden="true">
          <span />
          <span style={{ width: `${width}%` }} />
        </div>
      ))}
    </div>
  );
}
