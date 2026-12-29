import { afterEach, describe, expect, test, vi } from "vitest";
import { createHash, webcrypto } from "node:crypto";
import { readFile } from "node:fs/promises";
import {
  ExtensionRuntime,
  type ExtensionAPI,
  type ExtensionEntry,
  type ExtensionPage,
  type MenuItem,
} from "./runtime";

vi.mock("../env/remoteEnv", () => ({
  requireEnvironmentReload: vi.fn(),
  onEnvironmentSwitch: vi.fn(),
}));
const source = "export function activate(coddy) {}";
const entry: ExtensionEntry = {
  api: 1,
  id: "demo",
  name: "Demo",
  version: "1",
  sha256: "package",
  entry_sha256: createHash("sha256").update(source).digest("hex"),
  enabled: true,
  ui: { entry: "main.js", styles: ["main.css"] },
};
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.querySelectorAll("style[data-ext]").forEach((el) => el.remove());
});
function setup() {
  vi.stubGlobal("crypto", webcrypto);
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async (url: string) =>
        new Response(url.includes("main.css") ? ".demo {}" : source),
    ),
  );
  URL.createObjectURL = vi.fn(() => "blob:demo");
  URL.revokeObjectURL = vi.fn();
}
test.each([6, 40])(
  "API %i is rejected before assets, imports and retries",
  async (api) => {
    setup();
    const load = vi.fn();
    const runtime = new ExtensionRuntime(vi.fn(), load);
    const future = { ...entry, api };
    await runtime.preflight([future]);
    expect(runtime.canActivate(future)).toBe(false);
    await runtime.reconcile([future]);
    await runtime.reconcile([future], true);
    expect(fetch).not.toHaveBeenCalled();
    expect(load).not.toHaveBeenCalled();
    expect(runtime.canActivate({ ...entry, api: 5, version: "5.0.0" })).toBe(
      true,
    );
  },
);

describe("API namespaces", () => {
  async function pair() {
    setup();
    const apis = new Map<string, ExtensionAPI>();
    const runtime = new ExtensionRuntime(
      vi.fn(),
      async () => ({
        activate(value) {
          apis.set(value.id, value);
        },
      }),
      vi.fn(),
    );
    const provider = {
      ...entry,
      api: 4,
      permissions: ["api.publish"],
      contributes: { api_methods: [{ name: "hash" }] },
      backend: { type: "wazero", entry: "main.wasm", abi: 1 },
    };
    const consumer = { ...entry, id: "client", api: 4, sha256: "caller" };
    await runtime.reconcile([consumer, provider]);
    return {
      runtime,
      provider,
      consumer,
      publish: apis.get("demo")!.namespaces,
      client: apis.get("client")!.namespaces,
    };
  }
  test("binds SDK aliases to the consumer and WASM calls to the pinned provider", async () => {
    const { runtime, consumer, publish, client } = await pair();
    const ready = client.waitFor<{
      project: { read(path: string): Promise<string> };
      crypto: { hash(text: string): Promise<unknown> };
    }>("foxxycode", { owner: "demo", sha256: "package" });
    const bindings = {
      "project.read": { alias: "coddy.assets.text" },
      "crypto.hash": { wasm: "hash" },
      status: { alias: "chat.status" },
    } as const;
    const { api } = publish.register("foxxycode", bindings);
    const foxxycode = await ready;
    expect(Object.isFrozen(foxxycode.project)).toBe(true);
    expect(api.status()).toBeNull();
    await api.project.read("a");
    expect(fetch).toHaveBeenLastCalledWith(
      "/coddy/extensions/demo/assets/a?sha256=package",
      expect.anything(),
    );
    await foxxycode.project.read("b");
    expect(fetch).toHaveBeenLastCalledWith(
      "/coddy/extensions/client/assets/b?sha256=caller",
      expect.anything(),
    );
    expect(client.list()).toEqual([
      {
        name: "foxxycode",
        owner: "demo",
        sha256: "package",
        methods: Object.keys(bindings),
      },
    ]);
    expect(() => client.get("foxxycode", { owner: "imposter" })).toThrow(
      /provider/,
    );
    await expect(
      client.waitFor("foxxycode", { sha256: "stale" }),
    ).rejects.toThrow(/provider/);
    const post = vi
      .fn()
      .mockResolvedValueOnce(Response.json({ result: "digest" }))
      .mockResolvedValueOnce(new Response("", { status: 409 }));
    vi.stubGlobal("fetch", post);
    expect(await foxxycode.crypto.hash("abc")).toBe("digest");
    expect(post).toHaveBeenCalledWith(
      "/coddy/extensions/demo/methods/call",
      expect.objectContaining({
        body: JSON.stringify({
          sha256: "package",
          method: "hash",
          args: ["abc"],
        }),
      }),
    );
    await expect(api.crypto.hash("abc")).rejects.toThrow(/409/);
    await runtime.reconcile([consumer]);
    expect(client.get("foxxycode")).toBeUndefined();
    expect(() => foxxycode.project.read("b")).toThrow(/disposed/);
    runtime.stop();
  });
  test("rejects unsafe and colliding paths atomically and invalidates stale handles", async () => {
    const { runtime, publish, client } = await pair();
    const row = { alias: "chat.status" };
    for (const name of [
      "coddy",
      "__proto__",
      "constructor",
      "then",
      "bad.name",
    ])
      expect(() => publish.register(name, { status: row })).toThrow();
    for (const path of [
      "assets.constructor",
      "signal.abort",
      "namespaces.register",
      "React.createElement",
      "workspace",
      "chat.status.call",
      "unknown.method",
    ])
      expect(() =>
        publish.register("demo", { read: { alias: path } }),
      ).toThrow();
    for (const methods of [
      { a: row, "a.b": row },
      { "a.b": row, a: row },
      { "__proto__.polluted": row },
      { then: row },
      { fn: { wasm: "host.request" } },
    ])
      expect(() => publish.register("demo", methods)).toThrow();
    expect(client.list()).toEqual([]);
    const first = publish.register("demo", { status: row });
    expect(() => client.register("demo", { status: row })).toThrow(/Duplicate/);
    first.remove();
    const second = client.register("demo", { status: row });
    first.remove();
    expect(() => first.api.status()).toThrow(/disposed/);
    expect(second.api.status()).toBeNull();
    await expect(publish.waitFor("missing", { timeoutMs: 1 })).rejects.toThrow(
      /Timed out/,
    );
    const waiting = publish.waitFor("pending");
    runtime.stop();
    await expect(waiting).rejects.toThrow(/disposed/);
  });
  test.each(["client", "demo"])(
    "aborts pending WASM calls when %s unloads",
    async (id) => {
      const { runtime, provider, consumer, publish, client } = await pair();
      const handle = publish.register("demo", { hash: { wasm: "hash" } });
      const api = client.get<typeof handle.api>("demo")!;
      vi.stubGlobal(
        "fetch",
        vi.fn(
          (_url: string, options: RequestInit) =>
            new Promise<Response>((_, reject) =>
              options.signal!.addEventListener("abort", () =>
                reject(new Error("cancelled")),
              ),
            ),
        ),
      );
      const pending = expect(api.hash("x")).rejects.toThrow(/cancelled/);
      await runtime.reconcile([id === "client" ? provider : consumer]);
      await pending;
      expect(() => api.hash("x")).toThrow(/disposed/);
      runtime.stop();
    },
  );
});

describe("extension lifetime", () => {
  test("slots are versioned, scoped and removed on disable", async () => {
    setup();
    let api!: ExtensionAPI;
    const runtime = new ExtensionRuntime(
      vi.fn(),
      async () => ({
        activate(value) {
          api = value;
        },
      }),
      vi.fn(),
    );
    const row = {
      id: "files",
      slot: "workspace.right" as const,
      title: "Files",
      view: () => [],
    };
    await runtime.reconcile([entry]);
    expect(() => api.namespaces.list()).toThrow(/API 4/);
    expect(() => api.ui.registerSlot(row)).toThrow(/API 4/);
    await runtime.reconcile([]);
    await runtime.reconcile([{ ...entry, api: 4, permissions: ["ui.page"] }]);
    expect(api.ui.slots).toContain("workspace.right");
    const handle = api.ui.registerSlot(row);
    expect(() => handle.update({ slot: "home.welcome" })).toThrow(/ui.alter/);
    expect(() => handle.update({ width: 10000 })).toThrow();
    handle.update({ title: "Review" });
    expect(runtime.slots.rows[0]?.title).toBe("Review");
    expect(() => api.ui.registerSlot(row)).toThrow(/Duplicate/);
    await runtime.reconcile([]);
    expect(runtime.slots.rows).toHaveLength(0);
    expect(() => handle.update({ title: "Stale" })).toThrow();
    runtime.stop();
  });
  test("disabled packages never fetch or execute code", async () => {
    setup();
    const load = vi.fn();
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([{ ...entry, enabled: false }]);
    expect(fetch).not.toHaveBeenCalled();
    expect(load).not.toHaveBeenCalled();
  });
  test("a backend-only v2 package has no browser activation", async () => {
    setup();
    const load = vi.fn();
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([{ ...entry, api: 2, ui: { entry: "" } }]);
    expect(load).not.toHaveBeenCalled();
    expect(fetch).not.toHaveBeenCalled();
  });
  test("an unsupported required feature fails before the package is read or imported", async () => {
    setup();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) =>
        String(url).includes("/coddy/info")
          ? Response.json({ version: "1.4.23" })
          : new Response(source),
      ),
    );
    const load = vi.fn();
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([
      { ...entry, required_features: ["future.feature"] },
    ]);
    expect(runtime.snapshot().errors.demo).toMatch(/future\.feature/);
    expect(load).not.toHaveBeenCalled();
    expect(fetch).toHaveBeenCalledOnce();
  });
  test("assets.bytes returns the exact binary resource", async () => {
    setup();
    const wasm = new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0]);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) =>
        String(url).includes("module.wasm")
          ? new Response(wasm)
          : new Response(url.includes("main.css") ? ".demo {}" : source),
      ),
    );
    let api!: ExtensionAPI;
    const runtime = new ExtensionRuntime(vi.fn(), async () => ({
      activate(value) {
        api = value;
      },
    }));
    await runtime.reconcile([entry]);
    const actual = new Uint8Array(await api.assets.bytes("module.wasm"));
    expect(actual).toEqual(wasm);
    expect(fetch).toHaveBeenCalledWith(
      "/coddy/extensions/demo/assets/module.wasm?sha256=package",
      { signal: api.signal },
    );
    runtime.stop();
  });
  test("the WASM UI example loads its archived module and computes the page", async () => {
    setup();
    const [main, wasm] = await Promise.all([
      readFile("src/ui/extensions/testdata/wasm-ui/main.js", "utf8"),
      readFile("src/ui/extensions/testdata/wasm-ui/module.wasm"),
    ]);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) =>
        String(url).includes("module.wasm")
          ? new Response(wasm)
          : new Response(main),
      ),
    );
    const wasmEntry: ExtensionEntry = {
      ...entry,
      api: 1,
      id: "wasm-ui",
      ui: { entry: "main.js" },
      entry_sha256: createHash("sha256").update(main).digest("hex"),
    };
    const runtime = new ExtensionRuntime(vi.fn(), async () => {
      const encoded = Buffer.from(main).toString("base64");
      return import(`data:text/javascript;base64,${encoded}`);
    });
    await runtime.reconcile([wasmEntry]);
    const page = runtime.snapshot().pages[0];
    expect(page?.title).toBe("WASM demo");
    const element = document.createElement("div");
    page?.mount(element, page.api);
    expect(element.textContent).toBe("2 + 3 = 5");
    expect(fetch).toHaveBeenCalledWith(
      expect.stringContaining("/wasm-ui/assets/module.wasm?sha256="),
      { signal: expect.any(AbortSignal) },
    );
    runtime.stop();
  });
  test("every extension gets the theme API of the active theme", async () => {
    setup();
    let api!: ExtensionAPI;
    const runtime = new ExtensionRuntime(vi.fn(), async () => ({
      activate(value) {
        api = value;
      },
    }));
    await runtime.reconcile([entry]);
    expect(api.theme.get().colors).toHaveProperty("accent");
    const seen: unknown[] = [];
    api.theme.onChange((theme) => {
      seen.push(theme);
    });
    runtime.themes.changed();
    expect(seen).toHaveLength(1);
    runtime.stop();
    expect(() => api.theme.get()).toThrow("Extension disposed");
    expect(() => api.theme.onChange(() => {})).toThrow("Extension disposed");
  });
  test("register, update, open and remove controls; disabling disposes and reloads", async () => {
    setup();
    const open = vi.fn();
    const reload = vi.fn();
    const dispose = vi.fn();
    let api!: ExtensionAPI;
    const runtime = new ExtensionRuntime(
      open,
      async () => ({
        activate(value) {
          api = value;
          const page = api.ui.registerPage({
            id: "page",
            title: "Before",
            mount() {},
          });
          page.update({ title: "After" });
          api.ui.registerMenuItem({
            id: "action",
            title: "Action",
            onSelect() {},
          });
          return dispose;
        },
      }),
      reload,
    );
    await runtime.reconcile([entry]);
    expect(runtime.snapshot().pages[0]?.title).toBe("After");
    api.ui.openPage("page");
    expect(open).toHaveBeenCalledOnce();
    expect(document.querySelector("style[data-ext=demo]")).not.toBeNull();
    await runtime.reconcile([{ ...entry, enabled: false }]);
    expect(dispose).toHaveBeenCalledOnce();
    expect(api.signal.aborted).toBe(true);
    expect(runtime.snapshot().pages).toEqual([]);
    expect(runtime.snapshot().menu).toEqual([]);
    expect(document.querySelector("style[data-ext=demo]")).toBeNull();
    expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:demo");
    expect(reload).toHaveBeenCalledOnce();
    await expect(api.assets.text("page.html")).rejects.toThrow();
  });
  test("a digest mismatch runs no code and is not retried on every list refresh", async () => {
    setup();
    const load = vi.fn();
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([{ ...entry, entry_sha256: "wrong" }]);
    await runtime.reconcile([entry]);
    expect(load).not.toHaveBeenCalled();
    expect(runtime.snapshot().errors.demo).toContain("digest mismatch");
  });
  test("a late module cannot register after the environment is disposed", async () => {
    setup();
    let resolve!: (mod: { activate: (api: ExtensionAPI) => void }) => void;
    const load = vi.fn(
      () =>
        new Promise<{ activate: (api: ExtensionAPI) => void }>((r) => {
          resolve = r;
        }),
    );
    const runtime = new ExtensionRuntime(vi.fn(), load);
    const work = runtime.reconcile([entry]);
    await vi.waitFor(() => expect(load).toHaveBeenCalledOnce());
    runtime.stop();
    const activate = vi.fn();
    resolve({ activate });
    await work;
    expect(activate).not.toHaveBeenCalled();
    expect(runtime.snapshot().pages).toEqual([]);
    expect(document.querySelector("style[data-ext=demo]")).toBeNull();
  });
  test("a broken extension leaves the other extension's controls intact", async () => {
    setup();
    const runtime = new ExtensionRuntime(vi.fn(), async () => ({
      activate(api) {
        api.ui.registerMenuItem({ id: "menu", title: api.id, onSelect() {} });
        if (api.id === "demo") throw new Error("broken");
      },
    }));
    await runtime.reconcile([entry, { ...entry, id: "other" }]);
    expect(runtime.snapshot().menu.map((row) => row.owner)).toEqual(["other"]);
    expect(runtime.snapshot().errors.demo).toContain("broken");
    runtime.stop();
  });
  test("a module that never settles releases reconcile when its lifetime ends", async () => {
    setup();
    const load = vi.fn(() => new Promise<never>(() => {}));
    const runtime = new ExtensionRuntime(vi.fn(), load);
    const work = runtime.reconcile([entry]);
    await vi.waitFor(() => expect(load).toHaveBeenCalledOnce());
    runtime.stop();
    await work;
    expect(load).toHaveBeenCalledOnce();
  });
  test("an activation timeout releases reconcile and is not retried", async () => {
    setup();
    // Only the activation timer is faked: the fetch and digest chain before
    // the module import still needs the real event loop.
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "Date"],
    });
    const load = vi.fn(() => new Promise<never>(() => {}));
    const runtime = new ExtensionRuntime(vi.fn(), load);
    const work = runtime.reconcile([entry]);
    // The chain before the module import runs on the real event loop, and a
    // loaded machine can spend more than a fixed number of turns on the digest:
    // wait for the import on the wall clock, which the faked activation timer
    // (setTimeout, Date) does not touch.
    const deadline = performance.now() + 10_000;
    while (load.mock.calls.length === 0 && performance.now() < deadline) {
      await new Promise((done) => setImmediate(done));
    }
    expect(load).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(10_000);
    await work;
    expect(runtime.snapshot().errors.demo).toBe("Activation timed out");
    await runtime.reconcile([entry]);
    expect(load).toHaveBeenCalledOnce();
    vi.useRealTimers();
  });
  test("an explicit refresh retries a failure that never ran code", async () => {
    setup();
    let attempts = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        attempts += 1;
        if (attempts === 1) return new Response("", { status: 500 });
        return new Response(url.includes("main.css") ? ".demo {}" : source);
      }),
    );
    const load = vi.fn(async () => ({ activate() {} }));
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([entry]);
    expect(load).not.toHaveBeenCalled();
    expect(runtime.snapshot().errors.demo).toContain("HTTP 500");
    // The list poll keeps leaving the failed digest alone.
    await runtime.reconcile([entry]);
    expect(load).not.toHaveBeenCalled();
    await runtime.reconcile([entry], true);
    expect(load).toHaveBeenCalledOnce();
    expect(runtime.snapshot().errors.demo).toBeUndefined();
    runtime.stop();
  });
  test("an explicit refresh never re-evaluates a module that already ran", async () => {
    setup();
    const load = vi.fn(async () => ({
      activate() {
        throw new Error("broken");
      },
    }));
    const runtime = new ExtensionRuntime(vi.fn(), load);
    await runtime.reconcile([entry]);
    expect(runtime.snapshot().errors.demo).toContain("broken");
    await runtime.reconcile([entry], true);
    expect(load).toHaveBeenCalledOnce();
    expect(runtime.snapshot().errors.demo).toContain("broken");
    runtime.stop();
  });
  test("control updates are validated like registrations", async () => {
    setup();
    let api!: ExtensionAPI;
    let page!: ReturnType<ExtensionAPI["ui"]["registerPage"]>;
    let menu!: ReturnType<ExtensionAPI["ui"]["registerMenuItem"]>;
    const runtime = new ExtensionRuntime(vi.fn(), async () => ({
      activate(value: ExtensionAPI) {
        api = value;
        page = api.ui.registerPage({
          id: "page",
          title: "Page",
          mount() {},
        });
        menu = api.ui.registerMenuItem({
          id: "action",
          title: "Action",
          onSelect() {},
        });
      },
    }));
    await runtime.reconcile([entry]);
    expect(() =>
      api.ui.registerPage({
        id: "bad",
        title: "Bad",
        mount: 1 as unknown as () => void,
      }),
    ).toThrow("mount");
    expect(() => page.update({ title: " " })).toThrow("title");
    expect(() =>
      page.update({ mount: 1 as unknown as ExtensionPage["mount"] }),
    ).toThrow("mount");
    expect(() =>
      menu.update({ onSelect: 1 as unknown as MenuItem["onSelect"] }),
    ).toThrow("onSelect");
    page.update({ title: "Renamed" });
    menu.update({ title: "Renamed" });
    expect(runtime.snapshot().pages[0]?.title).toBe("Renamed");
    expect(runtime.snapshot().menu[0]?.title).toBe("Renamed");
    runtime.stop();
  });
});
