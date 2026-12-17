import { useMemo, useState } from "react";

import { formatTurnTokens } from "../chat/turnProgress";
import { useT } from "../i18n/I18nProvider";
import { ProviderModelCapabilities } from "./ProviderModelCapabilities";
import { IconCheck, IconPlus, IconSync } from "./icons";
import { SETTINGS_TEXTS, landmarkAnchor } from "./settingsSections";
import { SpecialRows, useSpecialRowLabel } from "./SettingsSpecialRows";
import type { Owned, SettingsBlock } from "../extensions/contributions";
import {
  modelDisplayName,
  modelConfigFromListing,
  kimiSourceMatches,
  listingMatchesProvider,
  providerRowFetchable,
  useAutoProviderModels,
  type FetchedModel,
  type ProviderRow,
} from "./useProviderModels";

/**
 * The catalog's values for a model added with the catalog's window: the
 * provider reports none, or the same one, as Anthropic's listing does. Its
 * max_tokens was worked out for that window and fits no other.
 */
function catalogFor(model?: FetchedModel): FetchedModel["catalog"] {
  const catalog = model?.catalog;
  if (
    catalog &&
    (!model.context_window || model.context_window === catalog.context_window)
  ) {
    return catalog;
  }
  return undefined;
}

/** Lists longer than this get a filter field above the rows. */
export const PROVIDER_MODELS_FILTER_THRESHOLD = 8;

function str(v: unknown): string {
  return v === undefined || v === null ? "" : String(v);
}

/**
 * ProviderModelList closes a provider's edit form: the models the provider
 * advertises, fetched through POST /coddy/providers/models with the row as
 * the form holds it (unsaved edits included). Each row is the id, the context
 * window the listing reports, and a toggle right after them: a plus files
 * provider/id under Logical models, a check says it is there and takes it out
 * again. An id Logical models files under this provider that the provider no
 * longer advertises stays in the list, amber, checked, its explanation in the
 * row's tooltip, so it can be taken out the same way.
 *
 * The list fetches itself when the form opens and when the row becomes another
 * provider (useAutoProviderModels); after an edit to the endpoint, the key or
 * the proxy it waits for the refresh icon beside the legend, which fetches at
 * once and is the only fetch that runs the row's api_key_command. A line
 * under the legend speaks only when there is nothing to list: fetching, an
 * error, an empty answer, a row without a name or a type.
 */
export function ProviderModelList(props: {
  provider: ProviderRow;
  /** Every models[].model of the document, so listed ids are told apart. */
  existingModels: string[];
  /** Files provider/id under Logical models, with the context window the
   * provider reports, else the models catalog's window, max_tokens and image
   * support. */
  onAddModel: (
    id: string,
    contextWindow?: number | undefined,
    maxTokens?: number | undefined,
    multimodal?: boolean | undefined,
    kimiMetadata?: {
      model: string;
      protocol: string;
      mode: string;
      region: string;
    },
    listing?: FetchedModel,
  ) => void;
  /** Takes provider/id out of Logical models. */
  onRemoveModel: (id: string) => void;
  /** The whole document and open row name supply public SettingsBlock context. */
  doc?: Record<string, unknown>;
  rowName?: string;
  settingsBlocks?: readonly Owned<SettingsBlock>[];
}) {
  const { provider, existingModels, onAddModel, onRemoveModel } = props;
  const { t, tp, locale } = useT();
  const { loading, models, error, fetched, fetchModels, listedProvider } =
    useAutoProviderModels(provider);
  const [filter, setFilter] = useState("");

  const name = str(provider.name).trim();
  const fetchable = providerRowFetchable(provider);
  const prefix = `${name}/`;

  const listed = useMemo(() => new Set(existingModels), [existingModels]);
  const advertised = useMemo(
    () => new Set(models.map((m) => prefix + m.id)),
    [models, prefix],
  );
  // Ids the document files under this provider that the provider no longer
  // advertises. Only a successful answer can say so.
  const stale =
    fetched && !error && name
      ? existingModels.filter(
          (id) => id.startsWith(prefix) && !advertised.has(id),
        )
      : [];

  const showFilter =
    models.length + stale.length > PROVIDER_MODELS_FILTER_THRESHOLD;
  // A query applies only while its field is on screen: a shorter list after a
  // refresh must not stay filtered by text nobody can see or clear.
  const query = showFilter ? filter.trim().toLowerCase() : "";
  const matches = (id: string, label?: string) =>
    query === "" ||
    id.toLowerCase().includes(query) ||
    (label ?? "").toLowerCase().includes(query);
  const visible = models.filter((m) => matches(m.id, modelDisplayName(m)));
  const visibleStale = stale.filter((id) => matches(id.slice(prefix.length)));
  const hasRows = models.length > 0 || stale.length > 0;

  // Words only when the list cannot speak for itself.
  let status = "";
  let statusIsError = false;
  if (!fetchable) {
    status = t("settings.providerModels.needsNameAndType");
  } else if (error && !loading) {
    status = t("settings.providerModels.fetchError", { error });
    statusIsError = true;
  } else if (!hasRows && (loading || !fetched)) {
    status = t("settings.field.fetching");
  } else if (!hasRows) {
    status = t("settings.providerModels.none");
  }

  const toggle = (
    full: string,
    isListed: boolean,
    model?: FetchedModel,
    stale = false,
  ) => {
    const action = isListed
      ? t("settings.providerModels.removeModel", { id: full })
      : t("settings.providerModels.addModel", { id: full });
    // The amber colour and the row's tooltip say why a stale row is there;
    // the control's name says it too, for whoever does not see either.
    const name = stale
      ? `${action}. ${t("settings.providerModels.notAdvertised", { id: full })}`
      : action;
    const id = full.slice(prefix.length);
    return (
      <button
        type="button"
        className={`provider-models-toggle${isListed ? " is-listed" : ""}`}
        data-testid={`provider-model-toggle-${id}`}
        aria-pressed={isListed}
        title={action}
        aria-label={name}
        onClick={() => {
          if (isListed) {
            onRemoveModel(full);
            return;
          }
          const validModel =
            model && listingMatchesProvider(model, provider, listedProvider)
              ? model
              : undefined;
          const flags = modelConfigFromListing(validModel);
          const args = [
            full,
            validModel?.context_window || validModel?.catalog?.context_window,
            validModel?.max_tokens ?? catalogFor(validModel)?.max_tokens,
            flags.multimodal,
          ] as const;
          const source = validModel?.kimi_source;
          if (
            source &&
            validModel?.kimi_protocol &&
            kimiSourceMatches(validModel, provider)
          ) {
            const metadata = {
              model: full,
              protocol: validModel.kimi_protocol,
              mode: source.mode,
              region: source.region,
            };
            onAddModel(...args, metadata, validModel);
          } else if (source && validModel) {
            onAddModel(...args, undefined, validModel);
          } else {
            // A decisions detection belongs to the provider that answered.
            const { decisions, ...listing } = validModel ?? {};
            const currentDecisions =
              listedProvider === provider ? decisions : undefined;
            if (
              validModel &&
              (currentDecisions ||
                validModel.reasoning_levels !== undefined ||
                flags.image_generation !== undefined ||
                validModel.text_output !== undefined)
            ) {
              onAddModel(
                ...args,
                undefined,
                currentDecisions
                  ? validModel
                  : { ...listing, id: validModel.id },
              );
            } else {
              onAddModel(...args);
            }
          }
        }}
      >
        {isListed ? <IconCheck /> : <IconPlus />}
      </button>
    );
  };

  const heading = useSpecialRowLabel(
    "models",
    t(SETTINGS_TEXTS.providerModels.label),
  );

  const nodes = {
    models: (
      <fieldset
        className="settings-fieldset provider-models-box"
        data-testid="provider-models"
        data-settings-anchor={landmarkAnchor("providers", "models")}
      >
        <legend>
          <span className="settings-legend-line">
            {heading}
            <button
              type="button"
              className="provider-models-refresh"
              data-testid="provider-models-refresh"
              disabled={!fetchable || loading}
              title={t("settings.field.fetchModels")}
              aria-label={t("settings.field.fetchModels")}
              onClick={() => void fetchModels(provider, { runCommand: true })}
            >
              <IconSync
                className={loading ? "settings-icon-spin" : undefined}
              />
            </button>
          </span>
        </legend>
        {status ? (
          <p
            className={`provider-models-status${statusIsError ? " settings-error" : ""}`}
            data-testid="provider-models-status"
          >
            {status}
          </p>
        ) : null}
        {showFilter ? (
          <input
            className="settings-input provider-models-filter"
            type="text"
            value={filter}
            placeholder={t("settings.providerModels.filterPlaceholder")}
            aria-label={t("settings.providerModels.filterPlaceholder")}
            data-testid="provider-models-filter"
            onChange={(e) => setFilter(e.target.value)}
          />
        ) : null}
        {hasRows ? (
          <ul
            className="provider-models-list"
            data-testid="provider-models-list"
          >
            {visible.map((m) => {
              const full = prefix + m.id;
              const isListed = listed.has(full);
              const contextWindow =
                m.context_window ?? m.catalog?.context_window;
              return (
                <li
                  key={m.id}
                  className={`provider-models-item${isListed ? " is-listed" : ""}`}
                  data-testid={`provider-model-${m.id}`}
                  title={modelDisplayName(m)}
                >
                  <span className="provider-models-item-id">{m.id}</span>
                  <ProviderModelCapabilities
                    model={m}
                    showDecisions={listedProvider === provider}
                  />
                  {contextWindow ? (
                    <span
                      className="provider-models-item-ctx"
                      title={tp(
                        "settings.providerModels.contextWindow",
                        contextWindow,
                        {
                          tokens: new Intl.NumberFormat(locale).format(
                            contextWindow,
                          ),
                        },
                      )}
                    >
                      {formatTurnTokens(contextWindow)}
                    </span>
                  ) : null}
                  {toggle(full, isListed, m)}
                </li>
              );
            })}
            {visibleStale.map((full) => {
              const id = full.slice(prefix.length);
              return (
                <li
                  key={full}
                  className="provider-models-item is-listed is-stale"
                  data-testid={`provider-model-stale-${id}`}
                  title={t("settings.providerModels.notAdvertised", {
                    id: full,
                  })}
                >
                  <span className="provider-models-item-id">{id}</span>
                  {toggle(full, true, undefined, true)}
                </li>
              );
            })}
            {visible.length === 0 && visibleStale.length === 0 ? (
              <li className="provider-models-empty settings-muted">
                {t("settings.providerModels.noMatch")}
              </li>
            ) : null}
          </ul>
        ) : null}
      </fieldset>
    ),
  };
  return (
    <SpecialRows
      section="providers"
      doc={props.doc ?? { providers: [provider] }}
      rowName={props.rowName ?? name}
      nodes={nodes}
      {...(props.settingsBlocks === undefined
        ? {}
        : { blocks: props.settingsBlocks })}
    />
  );
}
