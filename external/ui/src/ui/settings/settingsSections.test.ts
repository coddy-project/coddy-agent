import { afterEach, expect, test } from "vitest";
import { deriveSettingsSections, knownSectionLabel } from "./settingsSections";
import type { JsonSchema } from "./SchemaForm";
import { initLocale } from "../i18n/i18n";

afterEach(() => {
  initLocale("en");
});

test("the browser section is named in the active locale", () => {
  initLocale("ru");
  expect(knownSectionLabel("browser")).toBe("Браузер");
  const sections = deriveSettingsSections({
    type: "object",
    properties: {
      browser: { type: "object", title: "Browser", properties: {} },
    },
  });
  expect(sections.find((s) => s.id === "browser")?.description).toBe(
    "Coddy for Browser, ключ и кто им пользуется",
  );
});

// Mirrors the top-level shape + order produced by Go UISchemaMap().
const rootSchema: JsonSchema = {
  type: "object",
  "x-coddy-property-order": [
    "providers",
    "models",
    "agent",
    "compaction",
    "memory",
    "decisions",
    "tools",
    "skills",
    "subagents",
    "hooks",
    "extensions",
    "scheduler",
    "gateways",
    "logger",
    "sessions",
    "prompts",
    "instructions",
  ],
  properties: {
    providers: {
      type: "array",
      title: "LLM providers",
      items: { type: "object" },
    },
    models: {
      type: "array",
      title: "Logical models",
      items: { type: "object" },
    },
    agent: { type: "object", title: "ReAct loop", properties: {} },
    tools: { type: "object", title: "Tools and permissions", properties: {} },
    skills: { type: "object", title: "Skills", properties: {} },
    memory: { type: "object", title: "Memory", properties: {} },
    decisions: {
      type: "object",
      title: "Command safety (decisions)",
      properties: {},
    },
    scheduler: { type: "object", title: "Scheduler", properties: {} },
    prompts: { type: "object", title: "Prompts", properties: {} },
    instructions: { type: "object", title: "Instructions", properties: {} },
    logger: { type: "object", title: "Logger", properties: {} },
    sessions: { type: "object", title: "Sessions", properties: {} },
    compaction: {
      type: "object",
      title: "Context compaction",
      properties: {},
    },
    subagents: { type: "object", title: "Subagents", properties: {} },
    hooks: { type: "object", title: "Hooks", properties: {} },
    extensions: {
      type: "object",
      title: "Extension packages",
      properties: {},
    },
    gateways: { type: "object", title: "Messenger gateways", properties: {} },
  },
} as unknown as JsonSchema;

test("derives tabs in schema order with Appearance first and System last", () => {
  const sections = deriveSettingsSections(rootSchema);
  const ids = sections.map((s) => s.id);
  expect(ids).toEqual([
    "appearance",
    "extensions",
    "sessions_manager",
    "status",
    "statistics",
    "providers",
    "models",
    "agent",
    "compaction",
    "memory",
    "decisions",
    "tools",
    "mcp_servers",
    "skills",
    "subagents",
    "hooks",
    "scheduler",
    "gateways",
    "logger",
    "system",
  ]);
});

// System closes the list wherever its keys stand in the schema: it is the
// catch-all, not a feature.
test("System is the last tab even when its keys come first", () => {
  const ids = deriveSettingsSections({
    ...rootSchema,
    "x-coddy-property-order": ["prompts", "providers", "logger"],
  } as JsonSchema).map((s) => s.id);
  expect(ids.slice(0, 7)).toEqual([
    "appearance",
    "extensions",
    "sessions_manager",
    "status",
    "statistics",
    "providers",
    "logger",
  ]);
  expect(ids.filter((id) => id === "system")).toHaveLength(1);
  expect(ids[ids.length - 1]).toBe("system");
});

// The logger and the messenger gateways are features with tabs of their own.
test("the logger and the gateways are tabs of their own, out of System", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.logger?.kind).toBe("object");
  expect(byId.logger?.label).toBe("Logger");
  expect(byId.gateways?.kind).toBe("object");
  expect(byId.gateways?.label).toBe("Gateways");
  expect(byId.gateways?.description).toBe("Telegram and Pachca bots");
});

// The scheduler is a feature of its own, not a system knob: it has a tab.
test("the scheduler is its own tab, out of System", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.scheduler?.kind).toBe("object");
  expect(byId.scheduler?.label).toBe("Scheduler");
  expect(byId.scheduler?.description).toBe("Scheduled jobs");
});

test("array sections carry their label field", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.providers?.kind).toBe("array");
  expect(byId.providers?.labelField).toBe("name");
  expect(byId.models?.kind).toBe("array");
  expect(byId.models?.labelField).toBe("model");
});

// The servers live in mcp.json files, not in the settings document, so no
// schema property names the tab: it follows Tools.
test("the MCP servers tab follows Tools though no schema property names it", () => {
  const sections = deriveSettingsSections(rootSchema);
  const ids = sections.map((s) => s.id);
  expect(ids.indexOf("mcp_servers")).toBe(ids.indexOf("tools") + 1);
  expect(sections.find((s) => s.id === "mcp_servers")?.kind).toBe("mcp");
});

test("System group folds the rarely edited tail keys", () => {
  const system = deriveSettingsSections(rootSchema).find(
    (s) => s.id === "system",
  );
  expect(system?.kind).toBe("group");
  expect(system?.childKeys).toEqual(["prompts", "instructions"]);
});

test("skills is its own combined tab; english labels match schema titles", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.skills?.kind).toBe("skills");
  expect(byId.agent?.kind).toBe("object");
  expect(byId.agent?.label).toBe("ReAct loop");
  expect(byId.memory?.label).toBe("Memory");
  expect(byId.decisions?.label).toBe("Command safety (decisions)");
  expect(byId.decisions?.description).toBe("Unsafe command screening");
});

test("known section labels and descriptions follow the active locale", () => {
  initLocale("ru");
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.appearance?.label).toBe("Оформление");
  expect(byId.providers?.label).toBe("Провайдеры LLM");
  expect(byId.tools?.label).toBe("Инструменты и разрешения");
  expect(byId.memory?.label).toBe("Память");
  expect(byId.decisions?.label).toBe("Безопасность команд (decisions)");
  expect(byId.decisions?.description).toBe("Проверка небезопасных команд");
  expect(byId.scheduler?.label).toBe("Планировщик");
  expect(byId.compaction?.label).toBe("Сжатие контекста");
  expect(byId.compaction?.description).toBe("Сжатие истории диалога");
  expect(byId.subagents?.label).toBe("Субагенты");
  expect(byId.subagents?.description).toBe("Пул делегирования и доверие");
});

// Hybrid tab: the generated form still edits the config section, so the tab
// keeps its schema key, while the kind routes it to the panel that also lists
// the definitions and records approvals.
test("subagents is a hybrid tab that keeps its schema key, label and blurb", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.subagents?.kind).toBe("subagents");
  expect(byId.subagents?.schemaKey).toBe("subagents");
  expect(byId.subagents?.label).toBe("Subagents");
  expect(byId.subagents?.description).toBe("Delegation pool & trust");
});

test("extensions is one hybrid tab with package paths and the installed catalog", () => {
  const sections = deriveSettingsSections(rootSchema);
  const extensions = sections.filter((s) => s.id === "extensions");
  expect(extensions).toHaveLength(1);
  expect(extensions[0]?.kind).toBe("extensions");
  expect(extensions[0]?.schemaKey).toBe("extensions");
});

test("the schema-driven hooks tab gets its own label and blurb", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.hooks?.kind).toBe("object");
  expect(byId.hooks?.label).toBe("Hooks");
  expect(byId.hooks?.description).toBe("Lifecycle hooks & trust");
});

test("Appearance, Sessions and System are present even without a schema", () => {
  // All three are client-side tabs: the theme picker edits no config key, the
  // session table talks to /coddy/sessions and the System tab reads
  // /coddy/status, so none waits for the schema.
  const sections = deriveSettingsSections(null);
  expect(sections.map((s) => s.id)).toEqual([
    "appearance",
    "extensions",
    "sessions_manager",
    "status",
    "statistics",
  ]);
});

test("the session management tab also owns the sessions config section", () => {
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  // `sessions` in the schema is the storage directory: it is edited on the
  // Sessions tab, above the table, and makes no tab of its own.
  expect(byId.sessions).toBeUndefined();
  expect(byId.sessions_manager?.kind).toBe("sessions");
  expect(byId.sessions_manager?.schemaKey).toBe("sessions");
  expect(byId.system?.childKeys).not.toContain("sessions");
  expect(byId.sessions_manager?.label).toBe("Sessions");
  expect(byId.sessions_manager?.description).toBe("Stored chats & cleanup");
});

test("the session management tab follows the active locale", () => {
  initLocale("ru");
  const byId = Object.fromEntries(
    deriveSettingsSections(rootSchema).map((s) => [s.id, s]),
  );
  expect(byId.sessions_manager?.label).toBe("Сессии");
  expect(byId.sessions_manager?.description).toBe("Сохранённые чаты и очистка");
});

// A relay holds no sessions: its settings form is its deployment and its log
// (config.RelayUISchemaMap), and the Sessions tab, which reads /coddy/sessions,
// would only fail there (issue #401).
test("a relay's settings leave out the Sessions tab and name the swarm section", () => {
  const relaySchema = {
    type: "object",
    "x-coddy-relay": true,
    "x-coddy-property-order": ["swarm", "logger"],
    properties: {
      swarm: { type: "object", title: "Swarm relay", properties: {} },
      logger: { type: "object", title: "Logger", properties: {} },
    },
  };
  const tabs = deriveSettingsSections(relaySchema);
  expect(tabs.map((s) => s.id)).toEqual(["appearance", "swarm", "logger"]);
  expect(tabs.find((s) => s.id === "swarm")?.label).toBe("Swarm relay");
});

// On a relay that predates its settings page the schema is not there at all;
// the app knows it is on a relay and still leaves the Sessions tab out.
// The System tab is the installation's own status, read from /coddy/status:
// a display page in the head group, right after Sessions, drawn before the
// schema arrives. Its id is `status`, since `system` is the Prompts tab.
test("the System tab follows Sessions in the head, before every tab the schema brings", () => {
  const sections = deriveSettingsSections(rootSchema);
  const ids = sections.map((s) => s.id);
  expect(ids.slice(0, 5)).toEqual([
    "appearance",
    "extensions",
    "sessions_manager",
    "status",
    "statistics",
  ]);
  expect(ids[0]).toBe("appearance");
  expect(ids.indexOf("providers")).toBe(5);
  const status = sections.find((s) => s.id === "status")!;
  expect(status.kind).toBe("status");
  expect(status.label).toBe("System");
  expect(status.description).toBe("Version, disk, activity");
  expect(status.schemaKey).toBeUndefined();
  // the Prompts tab keeps its id and its name
  const prompts = sections.find((s) => s.id === "system")!;
  expect(prompts.label).toBe("Prompts");
});

test("the System tab is named in the active locale", () => {
  initLocale("ru");
  const status = deriveSettingsSections(rootSchema).find(
    (s) => s.id === "status",
  )!;
  expect(status.label).toBe("Система");
  expect(status.description).toBe("Версия, диск, нагрузка");
  expect(knownSectionLabel("status")).toBe("Система");
});

test("a relay's home has no System tab, with its schema or without one", () => {
  const relaySchema = {
    type: "object",
    "x-coddy-relay": true,
    "x-coddy-property-order": ["swarm", "logger"],
    properties: {
      swarm: { type: "object", title: "Swarm relay", properties: {} },
      logger: { type: "object", title: "Logger", properties: {} },
    },
  };
  expect(deriveSettingsSections(relaySchema).map((s) => s.id)).not.toContain(
    "status",
  );
  expect(
    deriveSettingsSections(null, { relay: true }).map((s) => s.id),
  ).toEqual(["appearance"]);
  // the page knows it is on a relay before a schema says so
  expect(
    deriveSettingsSections(rootSchema, { relay: true }).map((s) => s.id),
  ).not.toContain("status");
});

test("a relay without a settings page keeps only Appearance", () => {
  expect(
    deriveSettingsSections(null, { relay: true }).map((s) => s.id),
  ).toEqual(["appearance"]);
});

test("the session goal tab is named in the active locale", () => {
  initLocale("ru");
  expect(knownSectionLabel("supervisor")).toBe("Цель сессии");
  initLocale("en");
  expect(knownSectionLabel("supervisor")).toBe("Session goal");
});
