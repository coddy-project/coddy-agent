import {
  DecisionsModelField,
  DecisionsModelPicker,
} from "./DecisionsModelField";
import {
  decisionsCapability,
  decisionProvider,
  isDecisionOnly,
  modelDecisions,
  supportsDecisions,
  useDecisionsListings,
} from "./decisionsModels";
import {
  AuthenticationSection,
  AUTHENTICATION_FIELD_TEXTS,
} from "./AuthenticationSection";
import {
  Component,
  lazy,
  Suspense,
  useReducer,
  useRef,
  type ReactNode,
} from "react";
import { AppearanceThemePicker } from "../theme/AppearanceModal";
import {
  applyModelsChange,
  applyProvidersChange,
  applyToolsetsChange,
  createModelCascadeState,
  type ModelCascadeState,
} from "./applyModelsChange";
import { BrowserSetupField } from "./BrowserSetupField";
import { Combobox } from "./Combobox";
import { computerUseFieldOverride } from "./ComputerUseField";
import { CodexAuthField } from "./CodexAuthField";
import {
  capabilityBlocked,
  capabilityOf,
  commandRestriction,
  useCapabilities,
} from "../capabilities";
import { CursorAuthField } from "./CursorAuthField";
import { DevinAuthField } from "./DevinAuthField";
import { FieldLabel } from "./FieldHint";
import { ContextWindowField } from "./ContextWindowField";
import { NeuralDeepAuthField } from "./NeuralDeepAuthField";
import {
  NeuralDeepCleanupNotice,
  NeuralDeepCleanupScope,
} from "./NeuralDeepAttemptCleanup";
import { NeuralDeepRegionField } from "./NeuralDeepRegionField";
import { KimiAuthField } from "./KimiAuthField";
import { OpenCodeAuthField } from "./OpenCodeAuthField";
import { MarkdownLineEditor } from "../markdown/MarkdownLineEditor";
import { UndoIcon } from "../markup/markupIcons";
import { ModelField } from "./ModelField";
import { ModelPicker } from "./ModelPicker";
import { ProviderModelList } from "./ProviderModelList";
import {
  modelConfigFromListing,
  type FetchedModel,
  type ProviderRow,
} from "./useProviderModels";
import { ProxySettingField } from "./ProxySettingField";
import { ReasoningLevelsField } from "./ReasoningLevelsField";
import {
  defaultForSchema,
  IconTrash,
  SchemaForm,
  type FieldOverride,
  type JsonSchema,
  type SchemaFormGroup,
} from "./SchemaForm";
import { MCPSection } from "./MCPSection";
import { ExtensionsSection } from "../extensions/ExtensionsSection";
import { ExtensionFields } from "../extensions/ExtensionFields";
import { ExtensionSectionBody } from "../extensions/ExtensionSections";
import { schemaFieldDesc, schemaFieldLabel } from "./schemaI18n";
import { SettingsArraySection } from "./SettingsArraySection";
import { SpecialRows } from "./SettingsSpecialRows";
import { SKILLS_HAND_DRAWN_FIELD, SkillsSection } from "./SkillsSection";
import { SubagentsSection } from "./SubagentsSection";
import {
  SESSIONS_CONFIG_KEY,
  SETTINGS_TEXTS,
  type OverrideTexts,
  type SectionDescriptor,
} from "./settingsSections";
import { useT } from "../i18n/I18nProvider";
import { translate } from "../i18n/i18n";

// Keep the table, charts and statistics out of the initial chat bundle.
const SessionsManager = lazy(async () => ({
  default: (await import("../sessions/SessionsManager")).SessionsManager,
}));
const SystemSection = lazy(() => import("./SystemSection"));
const StatisticsSettings = lazy(
  () => import("../statistics/StatisticsSettings"),
);

// The gateways an opencode provider may point at, mirroring opencodeEndpoints
// in internal/llm/opencode.go. The backend ignores anything else in api_base
// and falls back to the first entry (Go).
const OPENCODE_API_BASE_OPTIONS = [
  {
    value: "https://opencode.ai/inference/go/v1",
    labelKey: "openCodeApiBase.optionGo",
  },
  {
    value: "https://opencode.ai/inference/v1",
    labelKey: "openCodeApiBase.optionConsole",
  },
] as const;
const OPENCODE_DEFAULT_API_BASE = OPENCODE_API_BASE_OPTIONS[0].value;

/** Canonical spelling of a stored api_base, or "" when it names no OpenCode gateway. */
function matchOpenCodeAPIBase(value: unknown): string {
  let want = String(value ?? "").trim();
  while (want.endsWith("/")) {
    want = want.slice(0, -1);
  }
  want = want.toLowerCase();
  return (
    OPENCODE_API_BASE_OPTIONS.find((o) => o.value.toLowerCase() === want)
      ?.value ?? ""
  );
}

type FieldOverrideContext = Parameters<FieldOverride>[0];

// Provider types with an account-usage source server-side
// (internal/session/provider_usage_sources.go): the usage_limits_panel switch
// means something only for them, so the other types do not show it.
const USAGE_PANEL_PROVIDER_TYPES = new Set([
  "neuraldeep",
  "codex",
  "devin",
  "opencode",
  "openai",
]);

/**
 * seedLogicalModel builds a models[] row from the item schema's defaults,
 * carrying the given id and, when the provider's listing has them, its context
 * window, max_tokens and image support (the server fills in what the provider
 * leaves out from its models catalog). Only explicit reasoning levels override
 * detection. An empty list disables it. Both the Add button of Logical models and the provider form's model
 * list go through it, so a model added either way starts the same.
 */
function seedLogicalModel(
  itemSchema: JsonSchema | undefined,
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
): Record<string, unknown> {
  const seed = defaultForSchema(itemSchema ?? {});
  const row: Record<string, unknown> =
    seed !== null && typeof seed === "object" && !Array.isArray(seed)
      ? { ...(seed as Record<string, unknown>) }
      : {};
  delete row.reasoning_levels;
  delete row.kimi_metadata;
  delete row.decisions;
  const flags = modelConfigFromListing(listing);
  if (flags.decisions && itemSchema?.properties?.decisions)
    row.decisions = flags.decisions;
  if (
    flags.image_generation !== undefined &&
    itemSchema?.properties?.image_generation
  )
    row.image_generation = flags.image_generation;
  row.model = id;
  if (kimiMetadata && itemSchema?.properties?.kimi_metadata) {
    row.kimi_metadata = kimiMetadata;
  }
  if (contextWindow && itemSchema?.properties?.max_context_tokens) {
    row.max_context_tokens = contextWindow;
  }
  if (maxTokens && itemSchema?.properties?.max_tokens) {
    row.max_tokens = maxTokens;
  }
  if (multimodal !== undefined && itemSchema?.properties?.multimodal) {
    row.multimodal = multimodal;
  } else if (listing?.kimi_source) {
    delete row.multimodal;
  }
  const levels = listing?.reasoning_levels ?? listing?.kimi_reasoning_levels;
  const defaultLevel =
    listing?.reasoning_default ?? listing?.kimi_default_reasoning;
  if (levels !== undefined && itemSchema?.properties?.reasoning_levels)
    row.reasoning_levels = levels;
  if (defaultLevel && itemSchema?.properties?.reasoning_default)
    row.reasoning_default = defaultLevel;
  return row;
}

function asObject(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : {};
}

function asArray(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

function stringList(v: unknown, key: string): string[] {
  return asArray(v)
    .map((row) => {
      if (row && typeof row === "object" && !Array.isArray(row)) {
        const cell = (row as Record<string, unknown>)[key];
        return cell === undefined || cell === null ? "" : String(cell);
      }
      return "";
    })
    .filter((s) => s.trim() !== "");
}

// A row's text value as the override reads it: absent and null are empty.
function rowText(row: Record<string, unknown> | undefined, key: string) {
  const v = row?.[key];
  return v === undefined || v === null ? "" : String(v);
}

function modelProviderType(
  modelId: string,
  doc: Record<string, unknown> | undefined,
): string | undefined {
  const slash = modelId.indexOf("/");
  if (doc === undefined || slash <= 0) {
    return undefined;
  }
  const name = modelId.slice(0, slash);
  const provider = asArray(doc.providers)
    .map(asObject)
    .find((row) => rowText(row, "name").trim() === name);
  return rowText(provider, "type").trim() || undefined;
}

// The row's unsaved proxy, so a sign-in block dials the route the form shows.
function rowProxy(row: Record<string, unknown> | undefined) {
  return Object.prototype.hasOwnProperty.call(row ?? {}, "proxy")
    ? { proxy: String(row?.proxy ?? "") }
    : {};
}

function neuralDeepAPIBaseOverride(
  ctx: FieldOverrideContext,
  onSignedIn: () => void,
  texts: OverrideTexts,
  loginNotice: React.ReactNode,
) {
  const providerName = rowText(ctx.parentObj, "name");
  const hasExplicitKey =
    String(ctx.parentObj?.api_key ?? "").trim() !== "" ||
    String(ctx.parentObj?.api_key_command ?? "").trim() !== "";
  const apiBase = String(ctx.value ?? "");
  return (
    <div className="settings-form-group-body">
      <NeuralDeepRegionField
        texts={texts}
        value={apiBase}
        onChange={ctx.onChange}
        testid="neuraldeep-api-base"
      />
      {loginNotice ?? (
        <NeuralDeepAuthField
          onSignedIn={onSignedIn}
          providerName={providerName}
          hasExplicitKey={hasExplicitKey}
          apiBase={apiBase}
          texts={texts}
          {...rowProxy(ctx.parentObj)}
        />
      )}
    </div>
  );
}

function OpenCodeAPIBaseField(props: {
  ctx: FieldOverrideContext;
  texts: OverrideTexts;
}) {
  const { value, onChange } = props.ctx;
  const { texts } = props;
  const { t } = useT();
  const label = texts.primary;
  const stored = String(value ?? "").trim();
  const matched = matchOpenCodeAPIBase(value);
  // A stored value that names no gateway is not the same as an empty one: the
  // document still holds it, and only a pick can replace it. The select then
  // shows a placeholder of its own, so picking the gateway on display really
  // writes it - an option that is already selected fires no change event, and
  // the stale value would stay behind.
  const unresolved = stored !== "" && matched === "";

  // OpenCode serves the account or service account key through two gateways:
  // (.../inference/go/v1) and pay-as-you-go Console (.../inference/v1). Only
  // those are offered; the backend ignores anything else and falls back to Go.
  // Nothing is written until the user picks one, so a base entered for another
  // provider type survives switching to opencode and back. The key itself goes
  // in the api_key field above; account sign-in is offered below the picker.
  return (
    <div className="settings-row">
      <FieldLabel label={label} description={texts.primaryDesc} />
      <select
        className="settings-input"
        value={unresolved ? "" : matched || OPENCODE_DEFAULT_API_BASE}
        aria-label={label}
        data-testid="opencode-api-base"
        onChange={(e) => onChange(e.target.value)}
      >
        {unresolved ? (
          <option value="" disabled>
            {t("openCodeApiBase.unresolved")}
          </option>
        ) : null}
        {OPENCODE_API_BASE_OPTIONS.map((opt) => (
          <option key={opt.value} value={opt.value}>
            {t(opt.labelKey)}
          </option>
        ))}
      </select>
      {unresolved ? (
        <p className="settings-field-desc">
          {t("openCodeApiBase.unknown", {
            value: stored,
            fallback: OPENCODE_DEFAULT_API_BASE,
          })}
        </p>
      ) : null}
    </div>
  );
}

/**
 * What an override draws in a field's box: false (nothing), null (the
 * schema's own control) or its texts. The overrides draw from it and the
 * settings search indexes it, so what is searched is what is shown.
 */
export function overrideTexts(
  domain: string,
  path: string,
  parent: Record<string, unknown> | undefined,
  schema: JsonSchema,
  doc?: Record<string, unknown>,
): false | null | OverrideTexts {
  if (domain === "httpserver.login") {
    if (path === "logout_url") {
      return {
        primary: translate(SETTINGS_TEXTS.authLogoutUrl.label!),
        primaryDesc: translate(SETTINGS_TEXTS.authLogoutUrl.desc!),
      };
    }
    // The clear flags are controls of their field, not fields of their own,
    // and the oidc block is searched through its landmark: its fields are not
    // indexed separately.
    if (path === "clear_logout_url" || path === "oidc") {
      return false;
    }
    if (AUTHENTICATION_FIELD_TEXTS[path]) {
      return { primary: translate(AUTHENTICATION_FIELD_TEXTS[path]!) };
    }
  }
  const label = () =>
    schemaFieldLabel(
      domain,
      path,
      schema.title,
      path.slice(path.lastIndexOf(".") + 1),
    );
  const desc = () => schemaFieldDesc(domain, path, schema.description);
  // The URL row speaks the schema; the switch above it, whose requests go direct.
  const proxy = (ignore: { label: string; desc: string }) => ({
    primary: label(),
    primaryDesc: desc(),
    second: translate(ignore.label),
    secondDesc: translate(ignore.desc),
  });
  if (domain === "providers") {
    if (doc?.host_credentials === true && path === "api_key_command")
      return false;
    if (path === "proxy") {
      return proxy(SETTINGS_TEXTS.proxyIgnoreSystem);
    }
    const providerType = rowText(parent, "type");
    if (
      doc?.host_credentials === true &&
      path === "api_key" &&
      !["codex", "acp", "cursor"].includes(providerType)
    )
      return { primary: label() };
    if (path === "kimi_identity") return false;
    if (path === "mode" || path === "region") {
      return providerType === "kimi"
        ? { primary: label(), primaryDesc: desc() }
        : false;
    }
    if (providerType === "kimi" && path === "api_base") {
      return false;
    }
    if (path === "user_agent") {
      return providerType === "openai" || providerType === "anthropic"
        ? { primary: label(), primaryDesc: desc() }
        : false;
    }
    if (path === "cache_ttl") {
      return providerType === "anthropic"
        ? { primary: label(), primaryDesc: desc() }
        : false;
    }
    if (
      path === "usage_limits_panel" &&
      (!USAGE_PANEL_PROVIDER_TYPES.has(providerType) ||
        (providerType === "opencode" &&
          matchOpenCodeAPIBase(parent?.api_base) ===
            OPENCODE_API_BASE_OPTIONS[1].value))
    ) {
      return false;
    }
    // Cursor runs ACP internally but exposes its dedicated account settings,
    // not the generic ACP agent controls. Fields inside the block see the
    // block as their parent, so only the block itself is decided by row type.
    if (path.startsWith("acp.")) {
      return null;
    }
    if (path === "acp") {
      if (providerType !== "acp") {
        return false;
      }
    } else if (
      (providerType === "acp" && path === "api_base") ||
      ((providerType === "acp" || providerType === "cursor") &&
        (path === "api_key" || path === "api_key_command"))
    ) {
      return false;
    }
    if (providerType === "codex") {
      if (path === "api_key" || path === "api_key_command") {
        return false;
      }
      if (path === "api_base") {
        return {
          primary: translate(SETTINGS_TEXTS.codexAccount.label),
          primaryDesc: translate(SETTINGS_TEXTS.codexAccount.desc),
        };
      }
    }
    if (providerType === "cursor" && path === "api_base") {
      return {
        primary: translate("cursorAuth.fieldLabel"),
        primaryDesc: translate("cursorAuth.description"),
      };
    }
    if (providerType === "devin" && path === "api_base") {
      return {
        primary: translate("devinAuth.fieldLabel"),
        primaryDesc: translate("devinAuth.description"),
      };
    }
    if (providerType === "opencode" && path === "api_base") {
      return {
        primary: label(),
        primaryDesc: translate("openCodeApiBase.description"),
        second: translate("openCodeAuth.fieldLabel"),
        secondDesc: translate("openCodeAuth.description"),
      };
    }
    if (providerType === "neuraldeep" && path === "api_base") {
      return {
        primary: translate(SETTINGS_TEXTS.neuralDeepApiBase.label),
        primaryDesc: translate(SETTINGS_TEXTS.neuralDeepApiBase.desc),
        second: translate(SETTINGS_TEXTS.neuralDeepAccount.label),
        secondDesc: translate(SETTINGS_TEXTS.neuralDeepAccount.desc),
      };
    }
    return null;
  }
  if (domain === "models") {
    if (path === "decisions") {
      return supportsDecisions(decisionProvider(doc, parent?.model))
        ? {
            primary: translate(SETTINGS_TEXTS.decisionsCapability.label),
            primaryDesc: translate(SETTINGS_TEXTS.decisionsCapability.desc),
            second: translate(SETTINGS_TEXTS.decisionsProtocol.label),
            third: translate(SETTINGS_TEXTS.decisionsOnly.label),
          }
        : false;
    }
    if (path === "kimi_metadata") {
      return modelProviderType(rowText(parent, "model"), doc) === "kimi"
        ? null
        : false;
    }
    return path === "model"
      ? {
          primary: label(),
          second: translate(SETTINGS_TEXTS.modelProvider.label),
        }
      : null;
  }
  if (domain === "gateways") {
    return path === "telegram.proxy" || path === "pachca.proxy"
      ? proxy(SETTINGS_TEXTS.gatewayProxyIgnoreSystem)
      : null;
  }
  if (domain === "skills") {
    return path === SKILLS_HAND_DRAWN_FIELD ? false : null;
  }
  if (domain === "computer_use") {
    if (path === "wayland" && parent?.backend !== "wayland") return false;
    if (path === "backend" && schema.readOnly) {
      return {
        primary: label(),
        primaryDesc: translate("settings.computerUse.nativeBackendDesc"),
      };
    }
  }
  // The extension key is the whole of connecting a browser, so the field
  // carries the steps around it: the stores, the address and the key, and
  // what the endpoint says while a browser is on its way.
  if (domain === "browser") {
    return path === "token" ? { primary: label(), primaryDesc: desc() } : null;
  }
  return null;
}

// A field override's answer: false draws nothing, null leaves it to the schema.
function boxFor(
  domain: string,
  ctx: FieldOverrideContext,
  doc?: Record<string, unknown>,
) {
  return overrideTexts(domain, ctx.path, ctx.parentObj, ctx.schema, doc);
}

function desktopFieldOverride(ctx: FieldOverrideContext) {
  const box = boxFor("computer_use", ctx);
  if (box === false) return false;
  if (!box) return computerUseFieldOverride(ctx);
  const saved = String(ctx.value ?? "");
  if (saved && saved !== "auto" && saved !== "native") {
    return computerUseFieldOverride({
      ...ctx,
      schema: { ...ctx.schema, enum: ["auto"], default: "auto" },
    });
  }
  return (
    <div className="settings-row">
      <FieldLabel label={box.primary} description={box.primaryDesc} />
      <input
        className="settings-input"
        aria-label={box.primary}
        value={ctx.schema["x-coddy-native-backend"]}
        readOnly
      />
    </div>
  );
}

// A bot's proxy reads like a provider's, so it gets the same switch and URL
// field (Gateways tab, the Telegram and Pachca blocks).
function gatewaysFieldOverride(ctx: FieldOverrideContext) {
  const box = boxFor("gateways", ctx);
  return (
    box && (
      <ProxySettingField
        value={ctx.value}
        onChange={ctx.onChange}
        texts={box}
      />
    )
  );
}

// The Browser section draws its key as the card that connects a browser: the
// stores, the address, the key and what the endpoint says while the extension
// is on its way (BrowserSetupField).
function browserFieldOverride(row: Record<string, unknown>): FieldOverride {
  return (ctx: FieldOverrideContext) => {
    const box = boxFor("browser", ctx);
    if (box === false || box === null) {
      return box;
    }
    return (
      <BrowserSetupField
        value={
          ctx.value === undefined || ctx.value === null ? "" : String(ctx.value)
        }
        onChange={ctx.onChange}
        texts={box}
        enabled={row.enable !== false}
      />
    );
  };
}

function providerFieldOverride(
  ctx: FieldOverrideContext,
  onSignedIn: () => void,
  hostCredentials = false,
  loginNotice: React.ReactNode = null,
) {
  const box = boxFor("providers", ctx);
  if (box === false || box === null) {
    return box;
  }
  if (
    rowText(ctx.parentObj, "type") === "kimi" &&
    (ctx.path === "mode" || ctx.path === "region")
  ) {
    const mode = ctx.path === "mode";
    const hasCredential = !!(
      rowText(ctx.parentObj, "api_key").trim() ||
      rowText(ctx.parentObj, "api_key_command").trim() ||
      (hostCredentials && ctx.parentObj?.api_key_configured === true)
    );
    const value = String(ctx.value || (mode ? "subscription" : "global"));
    return (
      <div className="settings-form-group-body">
        <div className="settings-row">
          <FieldLabel label={box.primary} description={box.primaryDesc} />
          <Combobox
            selectOnly
            ariaLabel={box.primary}
            value={value}
            onChange={(next) => {
              if (next !== value && !hasCredential) ctx.onChange(next);
            }}
            options={
              mode
                ? [
                    { value: "subscription", label: "Kimi Code" },
                    { value: "platform", label: "Kimi Platform" },
                  ]
                : [
                    { value: "global", label: "kimi.ai" },
                    { value: "china", label: "kimi.com" },
                  ]
            }
          />
        </div>
        {mode && hasCredential ? (
          <p className="settings-field-desc">
            {translate("kimiAuth.credentialTargetConflict")}
          </p>
        ) : null}
        {mode && rowText(ctx.parentObj, "mode") !== "platform"
          ? (loginNotice ?? (
              <KimiAuthField
                providerName={rowText(ctx.parentObj, "name")}
                mode={rowText(ctx.parentObj, "mode")}
                region={rowText(ctx.parentObj, "region")}
                proxy={rowText(ctx.parentObj, "proxy")}
                identity={rowText(ctx.parentObj, "kimi_identity")}
                onIdentity={(identity, expected) =>
                  ctx.updateParent?.(
                    { ...ctx.parentObj, kimi_identity: expected },
                    { kimi_identity: identity },
                  ) ?? false
                }
              />
            ))
          : null}
      </div>
    );
  }
  if (ctx.path === "user_agent") {
    const providerType = rowText(ctx.parentObj, "type");
    return (
      <div className="settings-row">
        <FieldLabel label={box.primary} description={box.primaryDesc} />
        <select
          className="settings-input"
          aria-label={box.primary}
          value={ctx.value === "coddy" ? "coddy" : ""}
          onChange={(e) => ctx.onChange(e.target.value)}
        >
          <option value="">
            {translate(
              providerType === "anthropic"
                ? "settings.userAgent.anthropic"
                : "settings.userAgent.openai",
            )}
          </option>
          <option value="coddy">{translate("settings.userAgent.coddy")}</option>
        </select>
      </div>
    );
  }
  if (ctx.path === "cache_ttl") {
    return (
      <div className="settings-row">
        <FieldLabel label={box.primary} description={box.primaryDesc} />
        <select
          className="settings-input"
          aria-label={box.primary}
          value={ctx.value === "1h" ? "1h" : ""}
          onChange={(e) => ctx.onChange(e.target.value)}
        >
          <option value="">{translate("settings.cacheTtl.default")}</option>
          <option value="1h">{translate("settings.cacheTtl.oneHour")}</option>
        </select>
      </div>
    );
  }
  // Every provider type has the proxy switch and URL field, codex included: its
  // sign-in and its requests take the row's route like any other.
  if (ctx.path === "proxy") {
    return (
      <ProxySettingField
        value={ctx.value}
        onChange={ctx.onChange}
        texts={box}
      />
    );
  }
  if (rowText(ctx.parentObj, "type") === "codex") {
    return (
      loginNotice ?? (
        <CodexAuthField
          providerName={rowText(ctx.parentObj, "name")}
          texts={box}
          {...rowProxy(ctx.parentObj)}
        />
      )
    );
  }
  if (rowText(ctx.parentObj, "type") === "cursor") {
    return (
      loginNotice ?? (
        <CursorAuthField
          providerName={rowText(ctx.parentObj, "name")}
          texts={box}
          {...rowProxy(ctx.parentObj)}
        />
      )
    );
  }
  if (rowText(ctx.parentObj, "type") === "devin") {
    return (
      loginNotice ?? (
        <DevinAuthField
          providerName={rowText(ctx.parentObj, "name")}
          hasExplicitKey={
            rowText(ctx.parentObj, "api_key").trim() !== "" ||
            rowText(ctx.parentObj, "api_key_command").trim() !== ""
          }
          texts={box}
          {...rowProxy(ctx.parentObj)}
        />
      )
    );
  }
  if (rowText(ctx.parentObj, "type") === "opencode") {
    return (
      <>
        <OpenCodeAPIBaseField ctx={ctx} texts={box} />
        {loginNotice ?? (
          <OpenCodeAuthField
            providerName={rowText(ctx.parentObj, "name")}
            hasExplicitKey={
              rowText(ctx.parentObj, "api_key").trim() !== "" ||
              rowText(ctx.parentObj, "api_key_command").trim() !== ""
            }
            texts={box}
            {...rowProxy(ctx.parentObj)}
          />
        )}
      </>
    );
  }
  return neuralDeepAPIBaseOverride(ctx, onSignedIn, box, loginNotice);
}

/**
 * Catches a chunk that fails to load. A tab left open over an upgrade asks for
 * a file the server no longer has, and with nothing to catch the render error
 * React would unmount the whole page; the tab says so, and the rest of Settings
 * keeps working. A loaded chunk is kept, a failed one is not retried: it takes
 * a reload of the page.
 */
class ChunkBoundary extends Component<
  { children: ReactNode },
  { failed: boolean }
> {
  override state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  override render() {
    return this.state.failed ? (
      <p
        className="settings-error"
        role="alert"
        data-testid="system-load-failed"
      >
        {translate("system.loadFailed")}
      </p>
    ) : (
      this.props.children
    );
  }
}

/**
 * The grey frame the System tab shows while its chunk is on its way. Its mark
 * tells a reveal that the tab is loading, not missing the setting it looks for
 * (settingsReveal.ts), so the search waits for the chunk past its second.
 */
function SystemPending() {
  return (
    <div className="settings-skeleton" data-settings-pending aria-busy="true">
      <div className="settings-skeleton-frame" aria-hidden="true">
        <span className="settings-skeleton-bar settings-skeleton-legend" />
        {[0, 1, 2].map((i) => (
          <span key={i} className="settings-skeleton-field">
            <span className="settings-skeleton-bar settings-skeleton-label" />
            <span className="settings-skeleton-bar settings-skeleton-input" />
          </span>
        ))}
      </div>
    </div>
  );
}

/**
 * SettingsSection renders the active settings tab. Object sections render their
 * sub-schema fields directly (the tab already names the section); array sections
 * become master–detail lists; the Prompts tab (id "system") stacks its child
 * object sections; Skills and Appearance are special tabs. Model fields receive custom editors via
 * the SchemaForm fieldOverride hook.
 */
export function SettingsSection(
  props: Parameters<typeof BuiltinSettingsSection>[0],
) {
  const specialBody = new Set([
    "appearance",
    "sessions",
    "status",
    "skills",
    "mcp",
    "subagents",
    "providers",
  ]).has(props.section.kind);
  return (
    <>
      {props.section.id === "providers" ? (
        <NeuralDeepCleanupScope>
          <BuiltinSettingsSection {...props} />
          <NeuralDeepCleanupNotice />
        </NeuralDeepCleanupScope>
      ) : (
        <BuiltinSettingsSection {...props} />
      )}
      {specialBody ? null : (
        <SpecialRows
          section={props.section.id}
          doc={props.doc}
          rowName={props.routeItem ?? null}
          includeExtensions={
            props.section.kind !== "array" || props.routeItem == null
          }
          nodes={{}}
        />
      )}
      <ExtensionFields
        section={props.section.id}
        doc={props.doc}
        setDoc={props.setDoc}
      />
    </>
  );
}

function BuiltinSettingsSection(props: {
  section: SectionDescriptor;
  schema: JsonSchema;
  doc: Record<string, unknown>;
  setDoc: (next: Record<string, unknown>) => void;
  /** Shared by sections so row identities survive a tab switch. */
  modelCascade?: ModelCascadeState | undefined;
  /** The row a list section has open, from the `?id=` of the address. */
  routeItem?: string | null | undefined;
  /** Puts the open row (its name, or null for the list) into the address. */
  onRouteItemChange?: ((item: string | null) => void) | undefined;
  /** The drawer's head already leads back to the list. */
  hideBackLink?: boolean | undefined;
  /** Told whether a row form of a list section is open. */
  onEditingChange?: ((editing: boolean) => void) | undefined;
  /** Each change closes an open row form (the head's back arrow). */
  closeSignal?: number | undefined;
  /** Each change says a copy of the config replaced the document. */
  replacedSignal?: number | undefined;
  /** The conversation on screen, so the session table can spare it. */
  activeSessionId?: string;
  /** Session ids the table removed, so the shell can drop them from History. */
  onSessionsDeleted?: (ids: string[]) => void;
  /** Workspace of the viewed session; the Subagents tab asks about it. */
  workspacePath?: string | undefined;
  onSessionTagsChanged?: (id: string, tags: string[]) => void;
  onRestartOnboarding?: (() => void) | undefined;
}) {
  const {
    section,
    schema,
    doc,
    setDoc,
    activeSessionId,
    onSessionsDeleted,
    onSessionTagsChanged,
  } = props;
  const { t } = useT();
  const capabilities = useCapabilities();
  const providerRestriction = (row: ProviderRow) => {
    const type = rowText(row, "type");
    const command =
      rowText(asObject(row.acp), "command") ||
      (type === "cursor" ? "agent" : "");
    return commandRestriction(capabilities, type, command);
  };
  const [loginRevision, refreshSignedInModels] = useReducer(
    (revision: number) => revision + 1,
    0,
  );
  const fallbackModelCascade = useRef(createModelCascadeState()).current;
  const modelCascade = props.modelCascade ?? fallbackModelCascade;
  const props_ = schema.properties ?? {};

  useDecisionsListings();
  const providerRows = asArray(doc.providers).map(asObject) as ProviderRow[];
  // The provider row the model id points at, as it stands in the (unsaved)
  // form: its type decides the Codex reasoning remap server-side, so it must
  // come from the document being edited rather than from the config on disk.
  const providerTypeFor = (modelId: string) => modelProviderType(modelId, doc);
  const modelIds = stringList(doc.models, "model");
  const logicalModels = asArray(doc.models).map(asObject);
  const decisionRef = asObject(doc.decisions).model;
  const chatModelIds = stringList(
    logicalModels.filter((row) => {
      const capability = modelDecisions(doc, row);
      return capability
        ? !isDecisionOnly(capability)
        : row.model !== decisionRef;
    }),
    "model",
  );
  const toolsetNames = stringList(doc.toolsets, "name");

  const setKey = (key: string, value: unknown) =>
    setDoc({ ...doc, [key]: value });

  if (section.kind === "ext_section")
    return (
      <ExtensionSectionBody sectionKey={section.id} doc={doc} setDoc={setDoc} />
    );
  if (section.kind === "appearance") {
    return (
      <AppearanceThemePicker
        onRestartOnboarding={props.onRestartOnboarding}
        doc={doc}
      />
    );
  }
  if (section.kind === "extensions") {
    const sub = props_.extensions;
    return (
      <div className="settings-sessions-section">
        {sub ? (
          <SchemaForm
            schema={sub}
            value={asObject(doc.extensions)}
            onChange={(v) => setKey("extensions", v)}
            i18nDomain="extensions"
          />
        ) : null}
        <ExtensionsSection />
      </div>
    );
  }
  if (section.kind === "statistics") {
    return (
      <ChunkBoundary>
        <Suspense fallback={<SystemPending />}>
          <StatisticsSettings />
        </Suspense>
      </ChunkBoundary>
    );
  }

  // The session table is API-driven (/coddy/sessions): it reads and removes
  // stored bundles and never touches the settings document. Above it, once
  // the schema is in, the `sessions` config section (where the bundles are
  // stored) saves with Save all like any other.
  if (section.kind === "sessions") {
    const sub = props_[SESSIONS_CONFIG_KEY];
    return (
      <div className="settings-sessions-section">
        {sub ? (
          <SchemaForm
            schema={sub}
            value={asObject(doc[SESSIONS_CONFIG_KEY])}
            onChange={(v) => setKey(SESSIONS_CONFIG_KEY, v)}
            i18nDomain={SESSIONS_CONFIG_KEY}
            groups={sessionsFormGroups()}
          />
        ) : null}
        <SpecialRows
          section={section.id}
          doc={doc}
          nodes={{
            manage: (
              <ChunkBoundary>
                <Suspense fallback={<SystemPending />}>
                  <SessionsManager
                    {...(activeSessionId ? { activeSessionId } : {})}
                    {...(onSessionsDeleted ? { onSessionsDeleted } : {})}
                    {...(onSessionTagsChanged ? { onSessionTagsChanged } : {})}
                  />
                </Suspense>
              </ChunkBoundary>
            ),
          }}
        />
      </div>
    );
  }

  // The installation's own status, read from /coddy/status: it edits nothing.
  if (section.kind === "status") {
    return (
      <ChunkBoundary>
        <Suspense fallback={<SystemPending />}>
          <SystemSection />
        </Suspense>
      </ChunkBoundary>
    );
  }

  if (section.kind === "authentication") {
    return (
      <AuthenticationSection
        loginSchema={props_.httpserver?.properties?.login}
        value={asObject(doc.httpserver)}
        onChange={(v) => setKey("httpserver", v)}
      />
    );
  }

  if (section.kind === "skills") {
    const sub = props_.skills;
    if (!sub) {
      return (
        <p className="settings-muted">
          {t("settings.error.skillsSchemaUnavailable")}
        </p>
      );
    }
    return (
      <SkillsSection
        schema={sub}
        value={asObject(doc.skills)}
        onChange={(v) => setKey("skills", v)}
        workspacePath={props.workspacePath}
        {...(activeSessionId ? { activeSessionId } : {})}
      />
    );
  }

  // Only the idle timeout goes through Save all. Server and trust changes
  // take effect immediately through /coddy/mcp*.
  if (section.kind === "mcp") {
    const mcp = asObject(doc.mcp);
    return (
      <MCPSection
        {...(activeSessionId ? { activeSessionId } : {})}
        idleTimeout={mcp.idle_timeout_seconds}
        onIdleTimeoutChange={(seconds) =>
          setKey("mcp", { ...mcp, idle_timeout_seconds: seconds })
        }
      />
    );
  }

  // Subagents edits its config section like any object tab, and additionally
  // lists the definitions of the viewed session's workspace: under ask a
  // project-scope one carries the shield that approves it for that
  // workspace (POST /coddy/subagents/{name}/trust), as coddy agents trust
  // does in a terminal.
  if (section.kind === "subagents") {
    const sub = props_.subagents;
    if (!sub) {
      return (
        <p className="settings-muted">
          {t("settings.error.sectionSchemaUnavailable")}
        </p>
      );
    }
    return (
      <SubagentsSection
        schema={sub}
        value={asObject(doc.subagents)}
        onChange={(v) => setKey("subagents", v)}
        workspacePath={props.workspacePath}
      />
    );
  }

  const key = section.schemaKey ?? section.id;

  if (section.kind === "array") {
    const sub = props_[key];
    if (!sub) {
      return (
        <p className="settings-muted">
          {t("settings.error.sectionSchemaUnavailable")}
        </p>
      );
    }
    const override: FieldOverride | undefined =
      key === "models"
        ? (ctx) => {
            // A model names one of the presets of the Toolsets tab, or none.
            if (ctx.path === "toolset") {
              const current =
                ctx.value === undefined || ctx.value === null
                  ? ""
                  : String(ctx.value);
              const label =
                schemaFieldLabel(key, "toolset", ctx.schema.title, "toolset") ||
                "toolset";
              // A name the presets no longer have stays on offer, so the
              // form never changes it behind the operator's back.
              const names =
                current && !toolsetNames.includes(current)
                  ? [...toolsetNames, current]
                  : toolsetNames;
              return (
                <div className="settings-row">
                  <FieldLabel
                    label={label}
                    description={schemaFieldDesc(
                      key,
                      "toolset",
                      ctx.schema.description,
                    )}
                  />
                  <select
                    className="settings-input"
                    value={current}
                    aria-label={label}
                    data-testid="model-toolset"
                    onChange={(e) =>
                      ctx.onChange(
                        e.target.value === "" ? undefined : e.target.value,
                      )
                    }
                  >
                    <option value="">{t("settings.models.toolsetNone")}</option>
                    {names.map((name) => (
                      <option key={name} value={name}>
                        {name}
                      </option>
                    ))}
                  </select>
                </div>
              );
            }
            if (ctx.path === "decisions") {
              const box = boxFor(key, ctx, doc);
              if (!box) return box;
              const row = ctx.parentObj ?? {};
              const saved = decisionsCapability(ctx.value);
              return (
                <DecisionsModelField
                  value={saved?.detected ? undefined : saved}
                  inferred={modelDecisions(doc, {
                    ...row,
                    decisions: saved?.detected ? saved : undefined,
                  })}
                  onChange={ctx.onChange}
                  texts={box}
                />
              );
            }
            if (ctx.path === "kimi_metadata") {
              const box = boxFor(key, ctx, doc);
              return box === false ? false : null;
            }
            if (ctx.path === "model") {
              const box = boxFor(key, ctx);
              return (
                box && (
                  <ModelField
                    value={
                      ctx.value === undefined || ctx.value === null
                        ? ""
                        : String(ctx.value)
                    }
                    onChange={(v) => ctx.onChange(v)}
                    providers={providerRows}
                    texts={box}
                  />
                )
              );
            }
            // 0 means "whatever the provider's listing reports" at run time;
            // this field asks the provider, so the form shows that number.
            if (ctx.path === "max_context_tokens") {
              const modelId =
                ctx.parentObj?.["model"] === undefined ||
                ctx.parentObj?.["model"] === null
                  ? ""
                  : String(ctx.parentObj["model"]);
              const providerName = modelId.includes("/")
                ? modelId.slice(0, modelId.indexOf("/"))
                : "";
              return (
                <ContextWindowField
                  value={ctx.value}
                  onChange={(v) => ctx.onChange(v)}
                  model={modelId}
                  providerRow={providerRows.find(
                    (p) => String(p.name ?? "").trim() === providerName,
                  )}
                  label={schemaFieldLabel(
                    key,
                    "max_context_tokens",
                    ctx.schema.title,
                    "max_context_tokens",
                  )}
                  description={schemaFieldDesc(
                    key,
                    "max_context_tokens",
                    ctx.schema.description,
                  )}
                />
              );
            }
            // The generic array editor cannot express "key absent" (auto-detect)
            // and cannot tell it apart from an explicit [] that hides the
            // reasoning selector, so this field owns all three states.
            if (ctx.path === "reasoning_levels") {
              const modelId =
                ctx.parentObj?.["model"] === undefined ||
                ctx.parentObj?.["model"] === null
                  ? ""
                  : String(ctx.parentObj["model"]);
              return (
                <ReasoningLevelsField
                  value={ctx.value}
                  onChange={(v) => ctx.onChange(v)}
                  model={modelId}
                  providerType={providerTypeFor(modelId)}
                  label={
                    schemaFieldLabel(
                      key,
                      "reasoning_levels",
                      ctx.schema.title,
                      "reasoning_levels",
                    ) || t("settings.reasoning.levelsFallback")
                  }
                  description={schemaFieldDesc(
                    key,
                    "reasoning_levels",
                    ctx.schema.description,
                  )}
                />
              );
            }
            return null;
          }
        : key === "providers"
          ? (ctx) => {
              if (
                doc.host_credentials === true &&
                ctx.path === "api_key_command"
              )
                return false;
              if (
                doc.host_credentials === true &&
                ctx.path === "api_key" &&
                ctx.parentObj
              ) {
                if (
                  overrideTexts(
                    "providers",
                    ctx.path,
                    ctx.parentObj,
                    ctx.schema,
                    doc,
                  ) === false
                )
                  return false;
                const parent = ctx.parentObj;
                const clearing = parent.clear_api_key === true;
                const configured = parent.api_key_configured === true;
                const action = translate(
                  clearing ? "settings.auth.undoClear" : "settings.auth.clear",
                );
                const label = schemaFieldLabel(
                  "providers",
                  ctx.path,
                  ctx.schema.title,
                  ctx.path,
                );
                return (
                  <div className="settings-row">
                    <FieldLabel label={label} />
                    <div className="settings-secret-input">
                      <input
                        className="settings-input"
                        type="password"
                        autoComplete="new-password"
                        aria-label={label}
                        value={String(ctx.value ?? "")}
                        placeholder={translate(
                          clearing
                            ? "settings.auth.clearPending"
                            : configured
                              ? "settings.secret.keep"
                              : "settings.secret.unset",
                        )}
                        onChange={(e) =>
                          ctx.updateParent?.(parent, {
                            api_key: e.target.value,
                            clear_api_key: false,
                          })
                        }
                      />
                      {(configured || clearing) && (
                        <button
                          type="button"
                          className="settings-btn-icon"
                          title={action}
                          aria-label={action}
                          onClick={() =>
                            ctx.updateParent?.(parent, {
                              api_key: "",
                              clear_api_key: !clearing,
                            })
                          }
                        >
                          {clearing ? <UndoIcon /> : <IconTrash />}
                        </button>
                      )}
                    </div>
                  </div>
                );
              }
              if (
                ctx.path === "api_base" &&
                ctx.parentObj?.type === "cursor" &&
                providerRestriction(ctx.parentObj)
              )
                return false;
              const login = capabilityOf(capabilities, "providerLogin");
              return providerFieldOverride(
                ctx,
                refreshSignedInModels,
                doc.host_credentials === true,
                capabilityBlocked(login) ? (
                  <p role="status">{t(`capability.${login}`)}</p>
                ) : null,
              );
            }
          : undefined;
    // Renaming a logical model id must follow through to every model selector,
    // or the saved config becomes invalid ("not found in models list").
    // applyModelsChange reconciles them. Provider renames and removals cascade
    // through their models and the same references (applyProvidersChange).
    // A preset renamed on the Toolsets tab is renamed on the models that
    // name it too (applyToolsetsChange).
    const onArrayChange =
      key === "models"
        ? (v: unknown[]) => setDoc(applyModelsChange(doc, v, modelCascade))
        : key === "providers"
          ? (v: unknown[]) => setDoc(applyProvidersChange(doc, v, modelCascade))
          : key === "toolsets"
            ? (v: unknown[]) => setDoc(applyToolsetsChange(doc, v))
            : (v: unknown[]) => setKey(key, v);
    const newItem =
      key === "models" ? () => seedLogicalModel(sub.items, "") : undefined;
    // Keyed by section: the list and row form are one component for every
    // array tab, and without the key a row form opened under LLM providers
    // would still be showing when the operator switched to Logical models.
    return (
      <SettingsArraySection
        key={key}
        schema={sub}
        value={asArray(doc[key])}
        onChange={onArrayChange}
        labelField={section.labelField}
        fieldOverride={override}
        newItem={newItem}
        backLabel={section.label}
        routeItem={props.routeItem ?? null}
        onRouteItemChange={props.onRouteItemChange}
        hideBackLink={props.hideBackLink}
        onEditingChange={props.onEditingChange}
        closeSignal={props.closeSignal}
        replacedSignal={props.replacedSignal}
        i18nDomain={section.id}
        groups={
          key === "providers"
            ? providerFormGroups((item) => {
                const reason = providerRestriction(item);
                return reason ? (
                  <p className="settings-field-desc" role="status">
                    {t(`capability.${reason}`)}
                  </p>
                ) : null;
              })
            : key === "models"
              ? modelFormGroups()
              : undefined
        }
        itemFooter={
          key === "providers"
            ? (item) => {
                if (providerRestriction(item)) return null;
                return (
                  <ProviderModelList
                    key={loginRevision}
                    provider={item}
                    doc={doc}
                    rowName={String(item.name ?? "").trim()}
                    existingModels={modelIds}
                    onAddModel={(
                      id,
                      contextWindow,
                      maxTokens,
                      multimodal,
                      kimiMetadata,
                      listing,
                    ) => {
                      if (modelIds.includes(id)) {
                        return;
                      }
                      setDoc(
                        applyModelsChange(
                          doc,
                          [
                            ...asArray(doc.models),
                            seedLogicalModel(
                              props_["models"]?.items,
                              id,
                              contextWindow,
                              maxTokens,
                              multimodal,
                              kimiMetadata,
                              listing,
                            ),
                          ],
                          modelCascade,
                        ),
                      );
                    }}
                    onRemoveModel={(id) => {
                      setDoc(
                        applyModelsChange(
                          doc,
                          asArray(doc.models).filter(
                            (m) => asObject(m).model !== id,
                          ),
                          modelCascade,
                        ),
                      );
                    }}
                  />
                );
              }
            : (item) => (
                <SpecialRows
                  section={section.id}
                  doc={doc}
                  rowName={String(
                    item[section.labelField ?? "name"] ?? "",
                  ).trim()}
                  nodes={{}}
                />
              )
        }
      />
    );
  }

  if (section.kind === "group") {
    // Each folded-in section is a fieldset named after it; a list or a nested
    // object of it (the instruction files, the Telegram gateway) is a block
    // of its own, which names itself.
    const children = section.childKeys ?? [];
    return (
      <div className="settings-group">
        {children.map((ck) => {
          const sub = props_[ck];
          if (!sub) {
            return null;
          }
          return (
            <SchemaForm
              key={ck}
              schema={sub}
              value={asObject(doc[ck])}
              onChange={(v) => setKey(ck, v)}
              i18nDomain={`system.${ck}`}
              groups={systemPartGroups(ck, sub)}
            />
          );
        })}
      </div>
    );
  }

  // object section (agent, tools, memory, …)
  const sub = props_[key];
  if (!sub) {
    return (
      <p className="settings-muted">
        {t("settings.error.sectionSchemaUnavailable")}
      </p>
    );
  }
  const decisionsOverride: FieldOverride = (ctx) => {
    if (ctx.path !== "model") return null;
    const value = String(ctx.value ?? "").trim();
    const selected = logicalModels.find((row) => row.model === value);
    const unresolved =
      !!selected &&
      supportsDecisions(decisionProvider(doc, value)) &&
      !modelDecisions(doc, selected);
    return (
      <DecisionsModelPicker
        value={value}
        onChange={ctx.onChange}
        models={stringList(
          logicalModels.filter((row) => modelDecisions(doc, row)?.enable),
          "model",
        )}
        unresolved={unresolved}
        label={schemaFieldLabel(key, "model", ctx.schema.title, "model")}
        description={schemaFieldDesc(key, "model", ctx.schema.description)}
      />
    );
  };
  const override: FieldOverride | undefined =
    key === "gateways"
      ? gatewaysFieldOverride
      : key === "browser"
        ? browserFieldOverride(asObject(doc[key]))
        : key === "agent" ||
            key === "memory" ||
            key === "compaction" ||
            key === "supervisor"
          ? (ctx) =>
              (key === "compaction" && ctx.path === "instructions") ||
              (key === "memory" && ctx.path === "additional_prompt") ? (
                <div className="settings-row">
                  <FieldLabel
                    label={schemaFieldLabel(
                      key,
                      ctx.path,
                      ctx.schema.title,
                      ctx.path,
                    )}
                    description={schemaFieldDesc(
                      key,
                      ctx.path,
                      ctx.schema.description,
                    )}
                  />
                  <MarkdownLineEditor
                    minRows={4}
                    aria-label={schemaFieldLabel(
                      key,
                      ctx.path,
                      ctx.schema.title,
                      ctx.path,
                    )}
                    value={String(ctx.value ?? "")}
                    onChange={ctx.onChange}
                  />
                </div>
              ) : ctx.path === "model" ? (
                <ModelPicker
                  value={
                    ctx.value === undefined || ctx.value === null
                      ? ""
                      : String(ctx.value)
                  }
                  onChange={(v) => ctx.onChange(v)}
                  models={chatModelIds}
                  label={
                    schemaFieldLabel(key, "model", ctx.schema.title, "model") ||
                    t("settings.field.defaultModelFallback")
                  }
                  description={schemaFieldDesc(
                    key,
                    "model",
                    ctx.schema.description,
                  )}
                />
              ) : null
          : key === "computer_use"
            ? desktopFieldOverride
            : undefined;
  return (
    <SchemaForm
      schema={sub}
      value={asObject(doc[key])}
      onChange={(v) => setKey(key, v)}
      fieldOverride={key === "decisions" ? decisionsOverride : override}
      i18nDomain={section.id}
      groups={objectSectionGroups(key)}
    />
  );
}

export function providerFormGroups(
  footer?: SchemaFormGroup["footer"],
): SchemaFormGroup[] {
  return [
    {
      id: "provider",
      legend: translate("settings.providers.group.main"),
      footer,
    },
    {
      id: "advanced",
      legend: translate("settings.providers.group.advanced"),
      paths: [
        "user_agent",
        "cache_ttl",
        "api_key_command",
        "proxy",
        "timeout_ms",
      ],
      collapsible: true,
    },
  ];
}

/**
 * Which model it is and what it can take in, how it answers, how hard it
 * thinks, and which toolset it is offered its tools by.
 */
export function modelFormGroups(): SchemaFormGroup[] {
  return [
    {
      id: "model",
      legend: translate("settings.models.group.model"),
      paths: ["model", "max_context_tokens", "multimodal", "image_generation"],
    },
    {
      id: "generation",
      legend: translate("settings.models.group.generation"),
      paths: ["max_tokens", "temperature", "stream"],
    },
    {
      id: "reasoning",
      legend: translate("settings.models.group.reasoning"),
      paths: ["reasoning_levels", "reasoning_default", "allow_reasoning_off"],
    },
    {
      id: "tools",
      legend: translate("settings.models.group.tools"),
      description: translate("settings.models.group.toolsDesc"),
      paths: ["toolset"],
    },
  ];
}

export function sessionsFormGroups(): SchemaFormGroup[] {
  return [
    {
      id: "sessions-storage",
      legend: translate("settings.group.sessions.storage"),
      description: translate("settings.group.sessions.storageDesc"),
    },
  ];
}

export function systemPartGroups(
  key: string,
  sub: JsonSchema,
): SchemaFormGroup[] {
  return [
    {
      id: key,
      legend: schemaFieldLabel("system", key, sub.title, key),
      description: schemaFieldDesc("system", key, sub.description),
    },
  ];
}

/**
 * The fieldsets an object section's form is laid out in, fields that belong
 * together side by side. A section's `enable` opens the form outside them,
 * and its lists and nested objects are blocks of their own beside them.
 * Sections not listed stand as one list of fields.
 */
export function objectSectionGroups(
  key: string,
): SchemaFormGroup[] | undefined {
  if (key === "agent") {
    return [
      {
        id: "turn",
        legend: translate("settings.group.agent.turn"),
        paths: ["model", "max_turns", "queue_mode", "prompt_suggestions"],
      },
      {
        id: "retries",
        legend: translate("settings.group.agent.retries"),
        paths: ["llm_retry_max", "llm_retry_base_ms", "llm_min_interval_ms"],
      },
      {
        id: "timeouts",
        legend: translate("settings.group.agent.timeouts"),
        paths: ["llm_first_token_timeout_ms", "llm_stream_idle_timeout_ms"],
      },
      {
        id: "loop",
        legend: translate("settings.group.agent.loop"),
        paths: [
          "loop_guard",
          "loop_tool_repeat_limit",
          "loop_stream_repeat_cycles",
          "loop_nudge_max",
        ],
      },
      {
        id: "limits",
        legend: translate("settings.group.agent.limits"),
        paths: ["wait_for_limit_reset", "wait_for_limit_reset_max_ms"],
      },
    ];
  }
  if (key === "computer_use") {
    return [
      {
        id: "desktop",
        legend: translate("settings.group.computer_use.desktop"),
        description: translate("settings.group.computer_use.desktop.desc"),
      },
    ];
  }
  if (key === "compaction") {
    // The section's own switch turns compaction off altogether; the automatic
    // one only the trigger, so it stands in a group with the threshold it
    // fires at, under the master switch rather than beside it.
    return [
      {
        id: "auto",
        legend: translate("settings.group.compaction.auto"),
        paths: ["auto_enable", "threshold_percent"],
      },
      {
        id: "summary",
        legend: translate("settings.group.compaction.summary"),
        paths: ["keep_recent_turns", "model", "instructions"],
      },
    ];
  }
  if (key === "supervisor") {
    return [
      {
        id: "checks",
        legend: translate("settings.group.supervisor.checks"),
        paths: [
          "model",
          "verify",
          "max_continuations",
          "token_budget",
          "max_chain_sessions",
        ],
      },
      {
        id: "watchdog",
        legend: translate("settings.group.supervisor.watchdog"),
        paths: ["stall_seconds", "max_nudges", "loop_repeat"],
      },
    ];
  }
  if (key === "memory") {
    return [
      {
        id: "model",
        legend: translate("settings.group.memory.model"),
        paths: ["model", "dir"],
      },
      {
        id: "instructions",
        legend: translate("settings.group.memory.instructions"),
        paths: ["additional_prompt", "additional_prompt_max_chars"],
      },
      {
        id: "runs",
        legend: translate("settings.group.memory.runs"),
        paths: ["wait_seconds", "timeout_seconds", "keep_runs"],
      },
      {
        id: "limits",
        legend: translate("settings.group.memory.limits"),
        paths: [
          "recall_max_turns",
          "persist_max_turns",
          "copilot_max_tokens",
          "max_search_hits",
          "max_note_chars",
        ],
      },
    ];
  }
  if (key === "decisions") {
    // The switch opens the tab on its own; the two knobs of the verdict sit
    // together, what they mean behind the (i).
    return [
      {
        id: "verdict",
        legend: translate("settings.group.decisions.verdict"),
        description: translate("settings.group.decisions.verdictDesc"),
        paths: ["model", "threshold"],
      },
    ];
  }
  if (key === "scheduler") {
    return [{ id: "jobs", legend: translate("settings.group.scheduler.jobs") }];
  }
  if (key === "logger") {
    return [{ id: "logger", legend: translate("settings.group.logger.main") }];
  }
  if (key === "dashboard") {
    // Keep the board controls together in one fieldset.
    return [
      {
        id: "dashboard",
        legend: translate("settings.group.dashboard.main"),
        paths: [
          "enable",
          "show_provider_limits",
          "idle_window_hours",
          "refresh_interval_seconds",
        ],
      },
    ];
  }
  if (key === "hooks") {
    // The switch opens the tab and the files list stands as a block of its
    // own; what is left is how a hook runs.
    return [
      {
        id: "hooks",
        legend: translate("settings.group.hooks.main"),
        description: translate("settings.group.hooks.mainDesc"),
      },
    ];
  }
  if (key === "browser") {
    // Connecting a browser is the whole tab for almost everyone, so what one
    // Coddy process lends another folds away under the card, the way a
    // provider's advanced settings do. The switch that opens these browsers
    // to other processes and the list of other servers' browsers are two
    // halves of the same arrangement and stand together.
    return [
      {
        id: "browser-shared",
        legend: translate("settings.group.browser.shared"),
        description: translate("settings.group.browser.sharedDesc"),
        paths: ["serve_remote", "remotes"],
        collapsible: true,
      },
    ];
  }
  return undefined;
}
