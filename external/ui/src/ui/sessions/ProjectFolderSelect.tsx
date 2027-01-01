import { useT } from "../i18n/I18nProvider";
import type { HistoryProject } from "./projectFilter";

/** Selects a saved project group; the caller decides how to use its folder. */
export function ProjectFolderSelect({
  projects,
  value,
  onChange,
  label,
  emptyLabel,
  labelClassName,
  labelTextClassName,
  inputClassName,
}: {
  projects?: readonly HistoryProject[] | undefined;
  value: string;
  onChange: (id: string) => void;
  label?: string;
  emptyLabel?: string;
  labelClassName: string;
  labelTextClassName?: string;
  inputClassName: string;
}) {
  const { t } = useT();
  return (
    <label className={labelClassName}>
      <span className={labelTextClassName}>
        {label ?? t("sessions.archive.project")}
      </span>
      <select
        className={inputClassName}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      >
        <option value="">
          {emptyLabel ?? t("sessions.archive.noProject")}
        </option>
        {value && !projects?.some(({ id }) => id === value) && (
          <option value={value}>{value}</option>
        )}
        {projects?.map(({ id, name }) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </select>
    </label>
  );
}
