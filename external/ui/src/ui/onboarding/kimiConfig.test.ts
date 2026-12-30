import { describe, expect, it } from "vitest";
import { buildOnboardingConfig, PROVIDER_PRESETS } from "./providerConfig";

describe("Kimi onboarding", () => {
  it("writes the generated identity into the provider row", () => {
    const preset = PROVIDER_PRESETS.find((p) => p.id === "kimi")!;
    const doc = buildOnboardingConfig({
      preset,
      apiKey: "",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: true,
      kimiMode: "subscription",
      kimiRegion: "global",
      kimiIdentity: "0123456789abcdef0123456789abcdef",
    });
    expect(doc.providers).toEqual([
      expect.objectContaining({
        kimi_identity: "0123456789abcdef0123456789abcdef",
      }),
    ]);
  });
  it("saves a Kimi Code API key", () => {
    const preset = PROVIDER_PRESETS.find((p) => p.id === "kimi")!;
    const doc = buildOnboardingConfig({
      preset,
      apiKey: "test-key",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {},
      catalog: [],
      managedLogin: false,
      kimiMode: "subscription",
      kimiRegion: "global",
    });
    expect(doc.providers).toEqual([
      expect.objectContaining({ mode: "subscription", api_key: "test-key" }),
    ]);
  });

  it("does not retain an account identity when the target changes", () => {
    const preset = PROVIDER_PRESETS.find((p) => p.id === "kimi")!;
    const doc = buildOnboardingConfig({
      preset,
      apiKey: "china-key",
      apiBase: "",
      proxy: "",
      modelId: "",
      baseDoc: {
        providers: [
          {
            name: "kimi",
            type: "kimi",
            kimi_identity: "0123456789abcdef0123456789abcdef",
          },
        ],
      },
      catalog: [],
      managedLogin: false,
      kimiMode: "subscription",
      kimiRegion: "china",
      kimiIdentity: "",
    });
    expect((doc.providers as unknown[])[0]).not.toHaveProperty("kimi_identity");
  });

  it.each(["api_key", "api_key_command"])(
    "refuses to retarget an existing %s",
    (field) => {
      const preset = PROVIDER_PRESETS.find((p) => p.id === "kimi")!;
      expect(() =>
        buildOnboardingConfig({
          preset,
          apiKey: "",
          apiBase: "",
          proxy: "",
          modelId: "",
          baseDoc: {
            providers: [{ name: "kimi", type: "kimi", [field]: "saved" }],
          },
          catalog: [],
          managedLogin: false,
          kimiMode: "platform",
        }),
      ).toThrow();
    },
  );

  it("refuses to retarget a protected configured key", () => {
    const preset = PROVIDER_PRESETS.find((p) => p.id === "kimi")!;
    expect(() =>
      buildOnboardingConfig({
        preset,
        apiKey: "",
        apiBase: "",
        proxy: "",
        modelId: "",
        catalog: [],
        managedLogin: false,
        baseDoc: {
          host_credentials: true,
          providers: [{ name: "kimi", type: "kimi", api_key_configured: true }],
        },
        kimiMode: "platform",
      }),
    ).toThrow();
  });

  it("offers Kimi and saves each mode and region", () => {
    const preset = PROVIDER_PRESETS.find((item) => item.id === "kimi");
    expect(preset).toBeDefined();
    if (!preset) return;
    for (const mode of ["subscription", "platform"] as const) {
      for (const region of ["global", "china"] as const) {
        const result = buildOnboardingConfig({
          preset,
          apiKey: mode === "platform" ? "test-key" : "",
          apiBase: "",
          proxy: "",
          modelId: "",
          baseDoc: {},
          catalog: [],
          managedLogin: false,
          kimiMode: mode,
          kimiRegion: region,
        });
        expect(result.providers).toEqual([
          expect.objectContaining({ name: "kimi", type: "kimi", mode, region }),
        ]);
      }
    }
  });
});
