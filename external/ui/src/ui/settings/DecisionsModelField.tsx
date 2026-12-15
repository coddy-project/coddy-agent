import { useId } from "react";
import { useT } from "../i18n/I18nProvider";
import { Combobox } from "./Combobox";
import { FieldLabel, LegendWithHint } from "./FieldHint";
import { SwitchField } from "./SwitchField";
import { isDecisionOnly, type DecisionsCapability } from "./decisionsModels";
import type { OverrideTexts } from "./settingsSections";

export function DecisionsModelPicker(props: {
  value: string;
  onChange: (value: string) => void;
  models: string[];
  unresolved: boolean;
  label: string;
  description?: string | undefined;
}) {
  const { t } = useT();
  const messageId = useId();
  const options = [...new Set(props.models)];
  const invalid =
    props.value.includes("/") &&
    !props.unresolved &&
    !options.includes(props.value);
  const notice = invalid
    ? "settings.decisions.invalidModel"
    : props.unresolved
      ? "settings.decisions.unconfirmedModel"
      : null;
  return (
    <div className="settings-row">
      <FieldLabel label={props.label} description={props.description} />
      <Combobox
        value={props.value}
        onChange={props.onChange}
        options={options.map((value) => ({ value }))}
        selectOnly
        placeholder={t(
          options.length
            ? "settings.decisions.select"
            : "settings.decisions.empty",
        )}
        disabled={!options.length}
        ariaLabel={props.label}
        invalid={invalid}
        describedBy={notice ? messageId : undefined}
      />
      {notice ? (
        <p
          id={messageId}
          className={`settings-field-desc${invalid ? " settings-error" : ""}`}
        >
          {t(notice)}
        </p>
      ) : null}
    </div>
  );
}

export function DecisionsModelField(props: {
  value: DecisionsCapability | undefined;
  inferred: DecisionsCapability | undefined;
  onChange: (value: DecisionsCapability | undefined) => void;
  texts: OverrideTexts;
}) {
  const { value, inferred, onChange, texts } = props;
  const { t } = useT();
  const current = value
    ? { ...inferred, ...value, only: value.only || inferred?.only || false }
    : inferred;
  const checked = current?.enable === true;
  // Preserve a local classifier's role when replacing detected settings.
  const role = current?.only ? { only: true } : {};
  return (
    <fieldset className="settings-fieldset">
      <LegendWithHint
        label={t("settings.decisions.group")}
        description={texts.primaryDesc}
      />
      <div className="settings-nested">
        <SwitchField
          label={texts.primary}
          checked={checked}
          onChange={(enable) => onChange({ ...value, ...role, enable })}
        />
        <div className="settings-row">
          <FieldLabel label={texts.second} />
          <select
            className="settings-input"
            aria-label={texts.second}
            value={value?.api ?? ""}
            disabled={!checked}
            onChange={(event) => {
              const api = event.target.value;
              onChange({
                enable: true,
                ...role,
                ...(api === "decisions" || api === "systemone" ? { api } : {}),
              });
            }}
          >
            <option value="">{t("settings.decisions.protocol.auto")}</option>
            <option value="systemone">
              {t("settings.decisions.protocol.systemone")}
            </option>
            <option value="decisions">
              {t("settings.decisions.protocol.decisions")}
            </option>
          </select>
        </div>
        <SwitchField
          label={texts.third}
          checked={isDecisionOnly(current)}
          disabled={inferred?.only === true}
          onChange={(only) => onChange({ ...value, enable: checked, only })}
        />
      </div>
    </fieldset>
  );
}
