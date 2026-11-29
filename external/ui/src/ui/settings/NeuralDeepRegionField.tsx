import { useT } from "../i18n/I18nProvider";
import { Combobox } from "./Combobox";
import { FieldLabel } from "./FieldHint";
import { matchNeuralDeepRegion, neuralDeepRegions } from "./neuralDeepRegions";
import type { OverrideTexts } from "./settingsSections";

export function NeuralDeepRegionField({
  texts,
  value,
  onChange,
  testid,
}: {
  texts: OverrideTexts;
  value: string;
  onChange: (value: string) => void;
  testid: string;
}) {
  const { t } = useT();
  const matched = matchNeuralDeepRegion(value);
  const fallback = neuralDeepRegions[0];
  return (
    <div className="settings-row neuraldeep-region-field">
      <FieldLabel label={texts.primary} description={texts.primaryDesc} />
      <Combobox
        selectOnly
        ariaLabel={texts.primary}
        testid={testid}
        value={(matched ?? fallback).value}
        onChange={onChange}
        options={neuralDeepRegions.map(({ value, labelKey }) => ({
          value,
          label: t(labelKey),
        }))}
      />
      {value.trim() && !matched ? (
        <p className="settings-field-desc">
          {t("neuralDeepApiBase.unknown", {
            value: value.trim(),
            fallback: fallback.value,
          })}
        </p>
      ) : null}
    </div>
  );
}
