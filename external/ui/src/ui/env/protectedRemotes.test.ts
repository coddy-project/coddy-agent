import { afterEach, expect, it, vi } from "vitest";
import {
  connectConfiguredRemote,
  refreshConfiguredRemotes,
  resetConfiguredRemotesForTests,
  snapshotConfiguredRemotes,
} from "./configuredRemotes";
import {
  connectSwarmNode,
  getEnv,
  localFetch,
  remoteApiRequest,
  setEnv,
  setRemoteToken,
} from "./remoteEnv";

const url = "https://remote.example";
const route = "/coddy/remotes/" + "a".repeat(64);
afterEach(() => {
  vi.restoreAllMocks();
  resetConfiguredRemotesForTests();
  setEnv({ mode: "local" });
  localStorage.clear();
});
it("uses the protected host route without exposing or falling back to a saved token", async () => {
  setRemoteToken(url, "saved-secret");
  vi.spyOn(window, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({
        httpserver: {
          remotes: [
            { name: "r", url, token_configured: true, token_route: route },
          ],
        },
      }),
      { status: 200 },
    ),
  );
  await refreshConfiguredRemotes();
  connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
  expect(getEnv()).toMatchObject({ mode: "remote", baseUrl: url, token: "" });
  const req = remoteApiRequest("/v1/responses", { method: "POST" });
  expect(req?.url).toBe(route + "/v1/responses");
  const headers = new Headers(req?.init?.headers);
  expect(headers.get("X-Coddy-Remote")).toBe("1");
  expect(headers.has("Authorization")).toBe(false);
  const probe = remoteApiRequest("/swarm/info");
  expect(probe?.url).toBe(route + "/swarm/info");
  expect(new Headers(probe?.init?.headers).get("X-Coddy-Remote")).toBe("1");
  expect(new Headers(probe?.init?.headers).has("Authorization")).toBe(false);
});

it("routes probes through the host and rotates the active route on refresh", async () => {
  const { localFetch } = await import("./remoteEnv");
  let currentRoute = route;
  const fetcher = vi
    .spyOn(window, "fetch")
    .mockImplementation(async (input) => {
      if (input === "/coddy/config")
        return new Response(
          JSON.stringify({
            httpserver: {
              remotes: [
                {
                  name: "r",
                  url,
                  token_configured: true,
                  token_route: currentRoute,
                },
              ],
            },
          }),
        );
      return new Response("ok");
    });
  await refreshConfiguredRemotes();
  connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
  await localFetch(url + "/swarm/nodes", {
    headers: { Authorization: "Bearer should-not-leak" },
  });
  const [target, init] = fetcher.mock.calls.at(-1)!;
  expect(target).toBe(route + "/swarm/nodes");
  expect(new Headers(init?.headers).get("Authorization")).toBeNull();
  currentRoute = "/coddy/remotes/" + "b".repeat(64);
  await refreshConfiguredRemotes();
  expect(remoteApiRequest("/coddy/events")?.url).toBe(
    currentRoute + "/coddy/events",
  );
});

it("keeps the selected parent route for an active node with its own configured route", async () => {
  const mount = "/swarm/nodes/child";
  const childUrl = url + mount;
  const childRoute = "/coddy/remotes/" + "b".repeat(64);
  const child = {
    name: "child",
    url: childUrl,
    token_configured: true,
    token_route: childRoute,
  };
  const parent = {
    name: "parent",
    url,
    token_configured: true,
    token_route: route,
  };
  let remotes = [parent, child];
  const fetcher = vi
    .spyOn(window, "fetch")
    .mockImplementation(async (input) =>
      input === "/coddy/config"
        ? new Response(JSON.stringify({ httpserver: { remotes } }))
        : new Response("ok"),
    );
  await refreshConfiguredRemotes();
  connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
  connectSwarmNode(url, ["child"], "");
  expect(getEnv()).toMatchObject({ baseUrl: childUrl, protectedRoot: url });
  expect(remoteApiRequest("/v1/models")?.url).toBe(
    route + mount + "/v1/models",
  );

  await localFetch(childUrl + "/v1/models");
  expect(fetcher.mock.calls.at(-1)?.[0]).toBe(childRoute + "/v1/models");

  parent.token_route = "/coddy/remotes/" + "c".repeat(64);
  await refreshConfiguredRemotes();
  expect(remoteApiRequest("/v1/models")?.url).toBe(
    parent.token_route + mount + "/v1/models",
  );
  parent.token_route = "";
  await refreshConfiguredRemotes();
  expect(() => remoteApiRequest("/v1/models")).toThrow(
    "Protected remote route unavailable",
  );
  remotes = [child];
  await refreshConfiguredRemotes();
  expect(() => remoteApiRequest("/v1/models")).toThrow(
    "Protected remote route unavailable",
  );
});

it("fails closed for malformed or removed protected routes", async () => {
  let remotes: object[] = [
    { name: "r", url, token_configured: true, token_route: "//evil.example/x" },
  ];
  vi.spyOn(window, "fetch").mockImplementation(
    async () => new Response(JSON.stringify({ httpserver: { remotes } })),
  );
  await refreshConfiguredRemotes();
  connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
  expect(() => remoteApiRequest("/v1/models")).toThrow();
  remotes = [];
  await refreshConfiguredRemotes();
  expect(() => remoteApiRequest("/v1/models")).toThrow();
});

it.each([false, true])(
  "keeps host credentials protected when token_configured is %s",
  async (configured) => {
    setRemoteToken(url, "legacy-secret");
    setEnv({ mode: "remote", baseUrl: url, token: "legacy-secret" });
    const fetcher = vi.spyOn(window, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          host_credentials: true,
          httpserver: {
            remotes: [
              {
                name: "r",
                url,
                token_configured: configured,
                token_route: route,
              },
            ],
          },
        }),
      ),
    );
    await refreshConfiguredRemotes();
    expect(getEnv()).toMatchObject({ token: "", protectedRoot: url });
    connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
    const req = remoteApiRequest("/v1/models")!;
    expect(req.url).toBe(route + "/v1/models");
    expect(new Headers(req.init.headers).has("Authorization")).toBe(false);
    const { localFetch } = await import("./remoteEnv");
    await localFetch(url + "/v1/models", {
      headers: { Authorization: "Bearer legacy-secret" },
    });
    expect(fetcher.mock.calls.at(-1)?.[0]).toBe(route + "/v1/models");
    expect(
      new Headers(fetcher.mock.calls.at(-1)?.[1]?.headers).has("Authorization"),
    ).toBe(false);
  },
);

it("denies duplicate protected URLs regardless of row selection or order", async () => {
  const { localFetch } = await import("./remoteEnv");
  for (const reverse of [false, true]) {
    const remotes = [
      {
        name: "one",
        url,
        token_configured: true,
        token_route: route,
      },
      {
        name: "two",
        url: url + "/",
        token_configured: true,
        token_route: "/coddy/remotes/" + "b".repeat(64),
      },
    ];
    vi.spyOn(window, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          httpserver: { remotes: reverse ? remotes.reverse() : remotes },
        }),
      ),
    );
    await refreshConfiguredRemotes();
    for (const remote of snapshotConfiguredRemotes()) {
      connectConfiguredRemote(remote);
      expect(() => remoteApiRequest("/v1/models")).toThrow();
    }
    await expect(
      localFetch(url + "/v1/models", {
        headers: { Authorization: "Bearer secret" },
      }),
    ).rejects.toThrow();
    vi.restoreAllMocks();
  }
});

it("keeps credentials separate for two standalone labels at the same URL", async () => {
  const remotes = [
    { name: "one", url, token: "one-secret" },
    { name: "two", url, token: "two-secret" },
  ];
  vi.spyOn(window, "fetch").mockResolvedValue(
    new Response(JSON.stringify({ httpserver: { remotes } })),
  );
  await refreshConfiguredRemotes();
  expect(snapshotConfiguredRemotes()).toEqual(remotes);
});

it("retains standalone bearer behavior for a unique legacy remote", async () => {
  setRemoteToken(url, "saved-secret");
  vi.spyOn(window, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({ httpserver: { remotes: [{ name: "legacy", url }] } }),
    ),
  );
  await refreshConfiguredRemotes();
  setEnv({ mode: "remote", baseUrl: url, token: "" });
  connectConfiguredRemote(snapshotConfiguredRemotes()[0]!);
  const req = remoteApiRequest("/v1/models")!;
  expect(req.url).toBe(url + "/v1/models");
  expect(new Headers(req.init.headers).get("Authorization")).toBe(
    "Bearer saved-secret",
  );
});
