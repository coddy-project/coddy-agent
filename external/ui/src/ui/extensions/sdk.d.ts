export type {
  NamespaceAPI,
  NamespaceBinding,
  NamespaceOf,
  APIMethod,
} from "./namespaces";
export type {
  WorkspaceTab,
  WorkspaceTabSpec,
  NavigationOptions,
  WorkspaceTabHandle,
} from "./workspaceTabs";
export type {
  CatalogOptions,
  ToolPresentation,
  PromptProfile,
} from "./contextPolicy";
export type { ExtensionAPI as Coddy } from "./runtime";
export type {
  SlotName,
  SlotContext,
  SlotAction,
  SlotItem,
  SlotContribution,
} from "./slots";
export type { EditorCall, EditorAdapter } from "./submission";
export type { ExtensionHostInfo } from "./hostCompatibility";
export type { ComposerControl } from "./composerControls";
export type {
  IncomingRegistration,
  IncomingTextRegistration,
} from "./incomingStream";
export type { ExtensionThemeAPI, ThemeHSL } from "./theme";
export type { ProviderUpsert } from "./providers";
export type { ExtensionSettingsAPI } from "./settings";

type ManifestUI = {
  entry: string;
  styles?: readonly string[];
  compat_styles?: readonly string[];
};

export type CoddyManifest = (
  | { api: 1; ui: ManifestUI }
  | { api: 2 | 3 | 4; ui?: ManifestUI }
) & {
  backend?: { type: "wazero"; entry: string; abi: 1 };
  contributes?: {
    api_methods?: readonly import("./namespaces").APIMethod[];
    hooks?: readonly {
      event: string;
      handler: string;
      matcher?: string;
      fail_closed?: boolean;
      timeout_seconds?: number;
    }[];
    tool_executors?: readonly {
      id: string;
      tools: readonly string[];
      handler: string;
      timeout_ms?: number;
    }[];
    [key: string]: unknown;
  };
  id: string;
  name: string;
  version: string;
  description?: string;
  permissions?: readonly string[];
  required_features?: readonly string[];
  engines?: { coddy?: string };
  themes?: readonly {
    id: string;
    name?: string;
    title?: string;
    mode?: "light" | "dark";
    styles: readonly string[];
    swatch?: Record<string, string>;
  }[];
};
