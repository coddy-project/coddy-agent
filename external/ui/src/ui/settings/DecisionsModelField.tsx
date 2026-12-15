import { useId, useState, useSyncExternalStore } from "react";
import { useT } from "../i18n/I18nProvider";
import { Combobox } from "./Combobox";
import { FieldLabel, LegendWithHint } from "./FieldHint";
import { SwitchField } from "./SwitchField";
import { responseError } from "./apiError";
import {
  isDecisionOnly,
  LEGACY_DECISIONS_MODELS,
  supportsDecisions,
  type DecisionsCapability,
} from "./decisionsModels";
import {
  snapshotSettingsConfig,
  subscribeSettingsConfig,
} from "./settingsConfigStore";
import type { OverrideTexts } from "./settingsSections";

const protocolKey = {
  systemone: "settings.decisions.protocol.systemone",
  decisions: "settings.decisions.protocol.decisions",
} as const;

export function DecisionsBadge({
  capability,
}: {
  capability: DecisionsCapability;
}) {
  const { t } = useT();
  const role = t(
    isDecisionOnly(capability)
      ? "settings.decisions.only"
      : "settings.decisions.supported",
  );
  return (
    <span className="settings-decisions-badge">
      {role}
      {capability.api ? ` · ${t(protocolKey[capability.api])}` : ""}
    </span>
  );
}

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
  const options = [...new Set([...LEGACY_DECISIONS_MODELS, ...props.models])];
  const invalid = !props.unresolved && !options.includes(props.value);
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
  model: [provider: string, apiModel: string] | undefined;
  texts: OverrideTexts;
}) {
  const { value, inferred, onChange, model, texts } = props;
  const { t } = useT();
  const saved = useSyncExternalStore(
    subscribeSettingsConfig,
    snapshotSettingsConfig,
    snapshotSettingsConfig,
  );
  const savedProvider = Array.isArray(saved.config?.providers)
    ? saved.config.providers.find((row) => row?.name === model?.[0])
    : undefined;
  const current = value
    ? { ...inferred, ...value, only: value.only || inferred?.only || false }
    : inferred;
  const checked = current?.enable === true;
  // Preserve a local classifier's role when replacing detected settings.
  const role = current?.only ? { only: true } : {};
  const status =
    value === undefined
      ? inferred?.enable
        ? "settings.decisions.detected"
        : "settings.decisions.automatic"
      : "settings.decisions.configured";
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
            <option value="systemone">{t(protocolKey.systemone)}</option>
            <option value="decisions">{t(protocolKey.decisions)}</option>
          </select>
        </div>
        <SwitchField
          label={texts.third}
          checked={isDecisionOnly(current)}
          disabled={inferred?.only === true}
          onChange={(only) => onChange({ ...value, enable: checked, only })}
        />
        <div className="settings-decisions-actions">
          <span className="settings-muted">
            {t(status)}
            {!value?.api && inferred?.api
              ? ` · ${t(protocolKey[inferred.api])}`
              : ""}
          </span>
          {value ? (
            <button
              type="button"
              className="settings-btn"
              onClick={() => onChange(undefined)}
            >
              {t("settings.decisions.reset")}
            </button>
          ) : null}
        </div>
        {checked && model && (
          <DecisionsProbe
            key={JSON.stringify([
              model,
              current?.api,
              saved.config?.revision,
              savedProvider?.api_base,
              savedProvider?.type,
            ])}
            providerSaved={supportsDecisions(savedProvider)}
            provider={model[0]}
            model={model[1]}
            api={current?.api}
          />
        )}
      </div>
    </fieldset>
  );
}

function DecisionsProbe(props: {
  providerSaved: boolean;
  provider: string;
  model: string;
  api: DecisionsCapability["api"];
}) {
  const { t } = useT();
  const { provider, model, api, providerSaved } = props;
  const [status, setStatus] = useState<"idle" | "pending" | "ok" | "error">(
    "idle",
  );
  const [error, setError] = useState("");
  const canProbe = providerSaved && !!api;
  return (
    <div className="settings-row">
      <div className="settings-decisions-actions">
        <button
          type="button"
          className="settings-btn"
          disabled={!canProbe || status === "pending"}
          onClick={async () => {
            if (!canProbe || status === "pending") return;
            setStatus("pending");
            try {
              const response = await fetch("/coddy/providers/decisions/probe", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ provider, model, api }),
              });
              if (!response.ok) throw new Error(await responseError(response));
              const result = (await response.json()) as { ok?: boolean };
              if (result.ok !== true)
                throw new Error(t("settings.decisions.probe.invalidReply"));
              setStatus("ok");
            } catch (failure) {
              setError(
                failure instanceof Error ? failure.message : String(failure),
              );
              setStatus("error");
            }
          }}
        >
          {t("settings.decisions.probe.button")}
        </button>
        <span className="settings-muted">
          {t(
            !providerSaved
              ? "settings.decisions.probe.unsaved"
              : !api
                ? "settings.decisions.probe.noProtocol"
                : "settings.decisions.probe.saved",
          )}
        </span>
      </div>
      <div
        role="status"
        className={status === "error" ? "settings-error" : "settings-muted"}
      >
        {status === "pending"
          ? t("settings.decisions.probe.pending")
          : status === "ok"
            ? t("settings.decisions.probe.ok")
            : status === "error"
              ? error
              : null}
      </div>
    </div>
  );
}
