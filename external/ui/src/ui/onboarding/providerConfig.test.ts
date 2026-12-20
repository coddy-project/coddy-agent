import { describe, expect, it } from "vitest";
import {
  buildOnboardingConfig,
  PROVIDER_PRESETS,
  providerModelRef,
  startingModelId,
} from "./providerConfig";

const preset = (id: string) => {
  const found = PROVIDER_PRESETS.find((item) => item.id === id);
  if (!found) throw new Error(`missing preset ${id}`);
  return found;
};

describe("PROVIDER_PRESETS", () => {
  it("offers the providers in the order the picker opens on", () => {
    expect(PROVIDER_PRESETS.map((item) => item.id)).toEqual([
      "neuraldeep",
      "opencode",
      "openai",
      "anthropic",
      "codex",
      "devin",
      "kimi",
      "compatible",
      "cursor",
      "acp",
    ]);
  });

  it("preserves custom Cursor ACP execution options", () => {
    const doc = buildOnboardingConfig({
      preset: preset("cursor"),
      apiKey: "",
      apiBase: "",
      command: "custom --stdio",
      proxy: "",
      modelId: "",
      catalog: [],
      managedLogin: false,
      baseDoc: {
        providers: [
          {
            name: "cursor",
            type: "cursor",
            acp: {
              command: "old",
              auth_method: "custom",
              modes: { plan: "readonly" },
              env: { KEY: "value" },
              process: "per_session",
            },
          },
        ],
      },
    });
    expect((doc.providers as Record<string, unknown>[])[0]?.acp).toEqual({
      command: "custom",
      args: ["--stdio"],
      auth_method: "custom",
      modes: { plan: "readonly" },
      env: { KEY: "value" },
      process: "per_session",
    });
  });

  it("writes a Cursor provider without duplicating defaults", () => {
    const doc = buildOnboardingConfig({
      preset: preset("cursor"),
      apiKey: "",
      apiBase: "",
      command: "",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
    });
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    expect(provider).toEqual(
      expect.objectContaining({
        name: "cursor",
        type: "cursor",
        acp: {
          command: "agent",
          args: ["acp"],
        },
      }),
    );
    expect(doc.agent).toEqual(
      expect.objectContaining({ model: "cursor/default" }),
    );
  });
});

describe("buildOnboardingConfig", () => {
  it("merges the selected provider and model without dropping existing rows", () => {
    const doc = buildOnboardingConfig({
      preset: preset("openai"),
      apiKey: "sk-new",
      apiBase: "",
      proxy: "",
      modelId: "gpt-5.6-terra",
      baseDoc: {
        providers: [
          {
            name: "local",
            type: "openai",
            api_base: "http://localhost:1234/v1",
          },
        ],
        models: [{ model: "local/qwen", max_tokens: 0 }],
        agent: { max_turns: 0 },
      },
      catalog: [],
      managedLogin: false,
    });
    expect(doc.providers).toHaveLength(2);
    expect(doc.models).toHaveLength(2);
    expect(doc.agent).toEqual({ model: "openai/gpt-5.6-terra", max_turns: 0 });
    expect(doc.providers).toContainEqual(
      expect.objectContaining({
        name: "local",
        api_base: "http://localhost:1234/v1",
      }),
    );
    expect(doc.models).toContainEqual({ model: "local/qwen", max_tokens: 0 });
  });

  it.each(["opencode", "devin"])(
    "saves %s with a managed login and no key",
    (id) => {
      const doc = buildOnboardingConfig({
        preset: preset(id),
        apiKey: "",
        apiBase: "https://opencode.ai/inference/go/v1",
        proxy: "socks5h://127.0.0.1:1080",
        modelId: "",
        baseDoc: {
          providers: [
            {
              name: id,
              type: "openai",
              api_key: "old-key",
              api_key_command: "old-command",
            },
          ],
        },
        catalog: [],
        managedLogin: true,
      });
      const provider = (doc.providers as Record<string, unknown>[])[0]!;
      expect(provider.type).toBe(id);
      expect(provider.api_key).toBeUndefined();
      expect(provider.api_key_command).toBeUndefined();
      expect(provider.proxy).toBe("socks5h://127.0.0.1:1080");
      expect(doc.agent).toEqual({
        model: `${id}/${id === "devin" ? "claude-sonnet-5" : "gpt-5.5"}`,
        max_turns: 165,
      });
    },
  );

  it("lets a key typed after a managed login win", () => {
    const doc = buildOnboardingConfig({
      preset: preset("devin"),
      apiKey: "devin-session-token$typed",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: true,
    });
    expect((doc.providers as Record<string, unknown>[])[0]!.api_key).toBe(
      "devin-session-token$typed",
    );
  });

  it("saves a local endpoint keyless, which is how Ollama is set up", () => {
    const doc = buildOnboardingConfig({
      preset: preset("compatible"),
      apiKey: "",
      apiBase: "http://127.0.0.1:11434/v1",
      proxy: "",
      modelId: "llama3.2",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
    });
    // A local api_base needs no key, and no fake credential is written.
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    expect(provider.api_key).toBeUndefined();
    expect(provider.api_key_command).toBeUndefined();
    expect(provider.api_base).toBe("http://127.0.0.1:11434/v1");
    expect(doc.models).toEqual([
      expect.objectContaining({
        model: "custom/llama3.2",
        temperature: 0.2,
      }),
    ]);
    expect(
      (doc.models as Record<string, unknown>[])[0]!.reasoning_default,
    ).toBeUndefined();
  });

  it("saves an ACP agent as its command and nothing else", () => {
    const doc = buildOnboardingConfig({
      preset: preset("acp"),
      apiKey: "",
      apiBase: "",
      command: "  claude-code-acp --stdio  ",
      proxy: "",
      modelId: "sonnet",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
    });
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    expect(provider).toEqual({
      name: "acp",
      type: "acp",
      acp: { command: "claude-code-acp", args: ["--stdio"] },
    });
    expect(doc.agent).toEqual(expect.objectContaining({ model: "acp/sonnet" }));
  });

  it("keeps the command of a configured ACP row when none is typed", () => {
    const doc = buildOnboardingConfig({
      preset: preset("acp"),
      apiKey: "",
      apiBase: "",
      command: "   ",
      proxy: "",
      modelId: "sonnet",
      baseDoc: {
        providers: [
          {
            name: "acp",
            type: "acp",
            acp: { command: "gemini", args: ["--acp"] },
          },
        ],
      },
      catalog: [],
      managedLogin: false,
    });
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    expect(provider.acp).toEqual({ command: "gemini", args: ["--acp"] });
  });

  it("imports OpenCode budgets and an explicit lack of effort tiers without resetting existing models", () => {
    const input = {
      preset: preset("opencode"),
      apiKey: "key",
      apiBase: "https://opencode.ai/inference/go/v1",
      proxy: "",
      modelId: "vision",
      catalog: [
        {
          id: "vision",
          max_tokens: 1234,
          context_window: 90000,
          reasoning_levels: [],
          multimodal: true,
        },
      ],
      managedLogin: false,
    };
    expect(buildOnboardingConfig({ ...input, baseDoc: {} }).models).toEqual([
      expect.objectContaining({
        model: "opencode/vision",
        max_tokens: 1234,
        max_context_tokens: 90000,
        reasoning_levels: [],
        multimodal: true,
      }),
    ]);
    const existing = {
      model: "opencode/vision",
      max_tokens: 777,
      reasoning_levels: ["high"],
    };
    expect(
      buildOnboardingConfig({ ...input, baseDoc: { models: [existing] } })
        .models,
    ).toEqual([existing]);
  });

  it("uses catalog limits and image support for the picked model", () => {
    const doc = buildOnboardingConfig({
      preset: preset("opencode"),
      apiKey: "oc-key",
      apiBase: "https://opencode.ai/inference/v1",
      proxy: "",
      modelId: "gpt-5.5",
      baseDoc: {},
      catalog: [
        {
          id: "gpt-5.5",
          catalog: {
            context_window: 200000,
            max_tokens: 32000,
            multimodal: true,
          },
        },
      ],
      managedLogin: false,
    });
    expect(doc.models).toEqual([
      expect.objectContaining({
        model: "opencode/gpt-5.5",
        max_context_tokens: 200000,
        max_tokens: 32000,
        multimodal: true,
      }),
    ]);
  });

  it("saves no key when nothing is typed and none is stored", () => {
    const doc = buildOnboardingConfig({
      preset: preset("openai"),
      apiKey: "",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
    });
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    // The envKey placeholder must never be saved as a literal key - the
    // conventional OPENAI_API_KEY variable stands in for it server-side.
    expect(provider.api_key).toBeUndefined();
    expect(provider.api_key_command).toBeUndefined();
  });

  it("imports eligible decisions models under the provider name and keeps manual rows", () => {
    const manual = {
      model: "neuraldeep/manual",
      decisions: { enable: false },
      max_tokens: 123,
    };
    const unrelated = { model: "other/judge", max_tokens: 456 };
    const decisions = { enable: true, api: "decisions", only: true } as const;
    const doc = buildOnboardingConfig({
      preset: preset("neuraldeep"),
      apiKey: "",
      apiBase: "",
      proxy: "",
      modelId: "chat",
      baseDoc: { models: [manual, unrelated] },
      managedLogin: true,
      catalog: [
        { id: "chat" },
        { id: "vendor/frida", decisions },
        {
          id: "vendor/clef",
          decisions: { enable: true, api: "systemone", only: false },
          image_output: false,
        },
        { id: "manual", decisions },
        { id: "disabled", decisions: { enable: false } },
      ],
    });
    expect(doc.agent).toMatchObject({ model: "neuraldeep/chat" });
    expect(doc.models).toEqual([
      manual,
      unrelated,
      expect.objectContaining({ model: "neuraldeep/chat" }),
      expect.objectContaining({
        model: "neuraldeep/vendor/frida",
        decisions: { ...decisions, detected: true },
      }),
      expect.objectContaining({
        model: "neuraldeep/vendor/clef",
        image_generation: false,
        decisions: {
          enable: true,
          api: "systemone",
          only: false,
          detected: true,
        },
      }),
    ]);
  });

  it.each([true, false])(
    "saves explicit image flags over catalog flags (%s)",
    (output) => {
      const doc = buildOnboardingConfig({
        preset: preset("openai"),
        apiKey: "",
        apiBase: "",
        proxy: "",
        modelId: "listed",
        baseDoc: {},
        catalog: [
          {
            id: "listed",
            context_window: 160000,
            multimodal: false,
            image_output: output,
            text_output: true,
            catalog: {
              context_window: 128000,
              max_tokens: 32000,
              multimodal: true,
              image_output: !output,
            },
          },
        ],
        managedLogin: false,
      });
      expect(doc.models).toEqual([
        expect.objectContaining({
          model: "openai/listed",
          multimodal: false,
          image_generation: output,
          max_context_tokens: 160000,
          max_tokens: 8192,
        }),
      ]);
      expect((doc.models as Record<string, unknown>[])[0]).not.toHaveProperty(
        "text_output",
      );
    },
  );

  it("keeps a stored credential helper when nothing is typed", () => {
    const doc = buildOnboardingConfig({
      preset: preset("openai"),
      apiKey: "",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {
        providers: [
          { name: "openai", type: "openai", api_key_command: "op read foo" },
        ],
      },
      catalog: [],
      managedLogin: false,
    });
    const provider = (doc.providers as Record<string, unknown>[])[0]!;
    expect(provider.api_key_command).toBe("op read foo");
    expect(provider.api_key).toBeUndefined();
  });

  it("carries a listed model's window over the preset's default window", () => {
    const doc = buildOnboardingConfig({
      preset: preset("neuraldeep"),
      apiKey: "nd-key",
      apiBase: "https://api.neuraldeep.ru/v1",
      proxy: "",
      modelId: "qwen3.6-235b",
      baseDoc: {},
      catalog: [{ id: "qwen3.6-235b", context_window: 131072 }],
      managedLogin: false,
    });
    expect(doc.models).toEqual([
      expect.objectContaining({
        model: "neuraldeep/qwen3.6-235b",
        max_context_tokens: 131072,
      }),
    ]);
  });

  it("keeps the preset window for the default model nothing listed", () => {
    const doc = buildOnboardingConfig({
      preset: preset("neuraldeep"),
      apiKey: "nd-key",
      apiBase: "https://api.neuraldeep.ru/v1",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
    });
    expect(doc.models).toEqual([
      expect.objectContaining({
        model: "neuraldeep/qwen3.6-35b-a3b",
        max_context_tokens: 46112,
      }),
    ]);
  });
});

describe("providerModelRef", () => {
  it("prefixes a bare id and preserves an already qualified ref", () => {
    expect(providerModelRef(preset("devin"), "claude-sonnet-5")).toBe(
      "devin/claude-sonnet-5",
    );
    expect(providerModelRef(preset("devin"), "devin/custom")).toBe(
      "devin/custom",
    );
  });

  it("prefixes a bare id that contains a slash of its own", () => {
    // SplitModelRef reads the first segment as the provider, so an id the
    // compatible preset's listing reports ("openai/gpt-4o" on Together or
    // OpenRouter) still needs the picked provider's prefix.
    expect(providerModelRef(preset("compatible"), "openai/gpt-4o")).toBe(
      "custom/openai/gpt-4o",
    );
  });
});

// No field of the picker asks for a model any more, so the row starts on the
// preset's default where the provider serves it and on the provider's own
// first model where it does not.
describe("startingModelId", () => {
  it("skips models that explicitly do not return text", () => {
    expect(
      startingModelId(preset("openai"), [
        { id: "gpt-5.6-terra", image_output: true, text_output: false },
        { id: "chat" },
      ]),
    ).toBe("chat");
  });
  const nd = PROVIDER_PRESETS.find((p) => p.id === "neuraldeep")!;
  const compatible = PROVIDER_PRESETS.find((p) => p.id === "compatible")!;
  const model = (id: string) => ({ id }) as never;

  it("keeps the preset's default when the provider lists it", () => {
    expect(
      startingModelId(nd, [model("gpt-oss-120b"), model("qwen3.6-35b-a3b")]),
    ).toBe("qwen3.6-35b-a3b");
    // The qualified spelling of the same model counts too.
    expect(startingModelId(nd, [model("neuraldeep/qwen3.6-35b-a3b")])).toBe(
      "neuraldeep/qwen3.6-35b-a3b",
    );
  });

  it("takes the first listed model when the default is not served", () => {
    // An endpoint the operator brought does not serve "gpt-4o"; writing it
    // would give a row that fails at the first turn.
    expect(
      startingModelId(compatible, [model("llama3.2"), model("phi4")]),
    ).toBe("llama3.2");
  });

  it("names nothing when the provider listed nothing", () => {
    // providerModelRef reads "" as the preset's default.
    expect(startingModelId(compatible, [])).toBe("");
    expect(providerModelRef(compatible, "")).toBe("custom/gpt-4o");
  });
});
