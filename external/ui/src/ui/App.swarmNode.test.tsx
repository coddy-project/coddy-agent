import React from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { EnvScope } from "./env/EnvScope";
import {
  SESSION_PREF_COOKIES,
  writeSessionPref,
  readSessionPref,
} from "./sessions/sessionPrefs";
import { isSessionOriginFilter } from "./sessions/sessionQuery";
import { App } from "./App";
import { ConfirmProvider } from "./components/useConfirm";
import { initLocale } from "./i18n/i18n";
import { resetSettingsConfigForTests } from "./settings/settingsConfigStore";
import { resetConfiguredRemotesForTests } from "./env/configuredRemotes";
import { rememberSchedulerLinked } from "./env/pageMemory";
import { installRemoteFetchShim, setEnv } from "./env/remoteEnv";

/**
 * The swarm map over a node (issue #401). Inside a node the environment is the
 * node's mount; the Swarm entry used to switch the whole app back to the relay,
 * which reloaded the page (the map blinked in) and took the node's History and
 * Scheduler away before anything had been left. The map now reads the relay
 * directly and opens over the node, which stays where it is.
 */

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: () => <div data-testid="chat-screen-stub" />,
}));

const RELAY = "http://relay.test";
const PROJECT_ID = "a".repeat(64);
const NODE_MOUNT = RELAY + "/swarm/nodes/worker-a";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function heldStream() {
  return new Response(new ReadableStream<Uint8Array>({ start: () => {} }), {
    headers: { "Content-Type": "text/event-stream" },
  });
}

// What the relay is asked directly (localFetch bypasses the environment shim).
const relayAsked: { url: string; auth: string }[] = [];
// Every way the app switches the environment reloads the page; none may run.
const switched = vi.fn();

vi.mock("./env/remoteEnv", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./env/remoteEnv")>();
  return {
    ...actual,
    connectLocal: () => switched("local"),
    connectRemote: (...args: unknown[]) => switched("remote", ...args),
    connectSwarmNode: (...args: unknown[]) => switched("node", ...args),
    connectSwarmRelay: (...args: unknown[]) => switched("relay", ...args),
    localFetch: async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (!url.startsWith(RELAY)) {
        // The page's own server.
        return nodeFetch(input);
      }
      relayAsked.push({
        url,
        auth:
          new Headers(init?.headers ?? undefined).get("Authorization") ?? "",
      });
      const path = url.slice(RELAY.length);
      if (path === "/swarm/info") {
        return json({
          swarm: true,
          name: "office",
          uuid: "r-1",
          version: "1.2.3",
          node_count: 1,
          started_at: "2026-09-27T00:00:00Z",
          registry_warming: false,
        });
      }
      if (path === "/swarm/nodes") {
        return json({ nodes: [] });
      }
      if (path.startsWith("/swarm/sessions")) {
        return json({ sessions: [], warnings: [] });
      }
      if (path === "/swarm/topology") {
        return json({
          root: { uuid: "r-1", name: "office", kind: "relay", online: true },
          nodes: [
            { uuid: "a", name: "worker-a", kind: "agent", online: true },
            { uuid: "b", name: "worker-b", kind: "agent", online: true },
          ],
          edges: [
            { from_uuid: "r-1", to_uuid: "a", name: "worker-a" },
            { from_uuid: "r-1", to_uuid: "b", name: "worker-b" },
          ],
          routes: { a: { path: ["worker-a"] }, b: { path: ["worker-b"] } },
          warnings: [],
        });
      }
      return json({}, 404);
    },
  };
});

// The remotes the page's own server lists (httpserver.remotes).
let pageRemotes: Array<Record<string, string>> = [];
// Set by a test that answers the scheduler routes itself.
let schedulerAnswer: (() => Promise<Response>) | null = null;

// The node, reached the way the environment shim would reach it.
const nodeFetch = vi.fn(
  async (input: RequestInfo | URL, _init?: RequestInit) => {
    const requested = String(input);
    const path = requested.startsWith(NODE_MOUNT)
      ? requested.slice(NODE_MOUNT.length)
      : requested;
    if (
      path.endsWith("/coddy/sessions/import?preview=1") ||
      path.endsWith("/coddy/projects/import?preview=1") ||
      path.startsWith("/swarm/nodes/nested/coddy/workspace/group?")
    )
      return new Promise<Response>((_resolve, reject) => {
        _init?.signal?.addEventListener(
          "abort",
          () => reject(_init.signal?.reason),
          { once: true },
        );
      });
    if (path.endsWith("/coddy/workspace/groups"))
      return json({ groups: [{ id: PROJECT_ID, name: "Storefront" }] });
    if (path === "/coddy/events") return heldStream();
    if (path === "/coddy/config") {
      return json({ httpserver: { remotes: pageRemotes } });
    }
    if (path === "/coddy/scheduler/jobs") {
      if (schedulerAnswer) {
        return schedulerAnswer();
      }
      return json({
        scheduler: {
          enabled: true,
          dir: "/tmp",
          timeout: "30m",
          max_queue: 1,
          runs_active: 0,
          retain_sessions: 1,
        },
        jobs: [],
      });
    }
    if (path.startsWith("/swarm/nodes/nested/coddy/sessions?"))
      return json({
        sessions: [
          {
            id: "sess_node",
            title: "Node session",
            cwd: "/node/repo",
            workspaceGroupId: PROJECT_ID,
          },
        ],
      });
    if (path.startsWith("/coddy/sessions?")) return json({ sessions: [] });
    // The page's own server (localFetch falls back to this fetch in a test).
    if (path === "/coddy/info") {
      return json({
        object: "coddy.info",
        version: "1.2.3",
        hostname: "pasha-lt",
      });
    }
    // A node is not a relay.
    return json({}, 404);
  },
);

beforeEach(() => {
  resetSettingsConfigForTests();
  resetConfiguredRemotesForTests();
  initLocale("en");
  localStorage.clear();
  setEnv({
    mode: "remote",
    baseUrl: NODE_MOUNT,
    token: "client",
    name: "worker-a",
    swarmRelay: RELAY,
    swarmNode: "worker-a",
  });
  relayAsked.length = 0;
  pageRemotes = [];
  schedulerAnswer = null;
  nodeFetch.mockClear();
  switched.mockClear();
  vi.stubGlobal("fetch", nodeFetch);
  installRemoteFetchShim();
  history.replaceState(null, "", "/");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
  localStorage.clear();
  document.cookie = "coddy_sessions_project=; Path=/; Max-Age=0";
  document.cookie = "coddy_sessions_origin=; Path=/; Max-Age=0; SameSite=Lax";
  delete (window as Window & { __coddyFetchShimmed?: boolean })
    .__coddyFetchShimmed;
});

function sessionRequests(): Array<{ url: URL; authorization: string }> {
  return nodeFetch.mock.calls
    .map(([input, init]) => ({
      url: new URL(String(input), "http://node.test"),
      authorization:
        new Headers(init?.headers ?? undefined).get("Authorization") ?? "",
    }))
    .filter(({ url }) => url.pathname.endsWith("/coddy/sessions"));
}

async function openHistoryEnvironmentFilter(): Promise<void> {
  fireEvent.click(await screen.findByTestId("nav-history"));
  fireEvent.click(await screen.findByTestId("sessions-filter-trigger"));
  fireEvent.click(screen.getByTestId("sessions-filter-section-environment"));
}

test("History origin filters the active swarm node without switching environments", async () => {
  writeSessionPref(SESSION_PREF_COOKIES.origin, "local");
  pageRemotes = [{ name: "input-relay", url: RELAY }];
  const activeRemote = localStorage.getItem("coddy_env");

  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );

  await waitFor(() =>
    expect(
      sessionRequests().some(
        ({ url, authorization }) =>
          url.origin === RELAY &&
          url.pathname === "/swarm/nodes/worker-a/coddy/sessions" &&
          url.searchParams.get("origin") === "local" &&
          authorization === "Bearer client",
      ),
    ).toBe(true),
  );
  await openHistoryEnvironmentFilter();
  await waitFor(() =>
    expect(
      screen.getByTestId("sessions-filter-section-environment"),
    ).toHaveTextContent("input-relay · Local"),
  );
  expect(screen.getByTestId("sessions-filter-env-local")).toHaveAttribute(
    "aria-checked",
    "true",
  );
  expect(screen.getByTestId(`sessions-filter-env-${RELAY}`)).toHaveAttribute(
    "aria-current",
    "true",
  );

  nodeFetch.mockClear();
  switched.mockClear();
  fireEvent.click(screen.getByTestId("sessions-filter-env-gateway"));

  expect(switched).not.toHaveBeenCalled();
  await waitFor(() =>
    expect(
      sessionRequests().some(
        ({ url, authorization }) =>
          url.origin === RELAY &&
          url.pathname === "/swarm/nodes/worker-a/coddy/sessions" &&
          url.searchParams.get("origin") === "gateway" &&
          authorization === "Bearer client",
      ),
    ).toBe(true),
  );
  expect(
    readSessionPref(SESSION_PREF_COOKIES.origin, isSessionOriginFilter),
  ).toBe("gateway");
  expect(localStorage.getItem("coddy_env")).toBe(activeRemote);

  nodeFetch.mockClear();
  switched.mockClear();
  fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
  expect(
    screen.getByTestId("sessions-filter-section-environment"),
  ).toHaveTextContent("input-relay · Gateway");
  fireEvent.click(screen.getByTestId("sessions-filter-section-environment"));
  expect(screen.getByTestId(`sessions-filter-env-${RELAY}`)).toHaveAttribute(
    "aria-current",
    "true",
  );
  fireEvent.click(screen.getByTestId("sessions-filter-env-all"));

  expect(switched).not.toHaveBeenCalled();
  await waitFor(() =>
    expect(
      sessionRequests().some(
        ({ url, authorization }) =>
          url.origin === RELAY &&
          url.pathname === "/swarm/nodes/worker-a/coddy/sessions" &&
          !url.searchParams.has("origin") &&
          authorization === "Bearer client",
      ),
    ).toBe(true),
  );
  expect(
    readSessionPref(SESSION_PREF_COOKIES.origin, isSessionOriginFilter),
  ).toBe("");
  expect(switched).not.toHaveBeenCalled();
  expect(localStorage.getItem("coddy_env")).toBe(activeRemote);
});

test("History environment selects the exact mounted remote over its parent", async () => {
  writeSessionPref(SESSION_PREF_COOKIES.origin, "gateway");
  pageRemotes = [
    { name: "office", url: RELAY },
    { name: "worker-a", url: NODE_MOUNT },
  ];

  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await openHistoryEnvironmentFilter();
  await waitFor(() =>
    expect(
      screen.getByTestId("sessions-filter-section-environment"),
    ).toHaveTextContent("worker-a · Gateway"),
  );

  const exact = screen.getByTestId(`sessions-filter-env-${NODE_MOUNT}`);
  const parent = screen.getByTestId(`sessions-filter-env-${RELAY}`);
  expect(exact).toHaveAttribute("aria-current", "true");
  expect(parent).not.toHaveAttribute("aria-current");
  expect(
    exact
      .closest(".sessions-filter-submenu")
      ?.querySelectorAll('[aria-current="true"]'),
  ).toHaveLength(1);
});

test("History environment selects the deepest nested remote regardless of order", async () => {
  setEnv({
    mode: "remote",
    baseUrl: NODE_MOUNT + "/swarm/nodes/nested",
    token: "client",
    name: "nested",
    swarmRelay: RELAY,
    swarmNode: "worker-a/nested",
  });
  pageRemotes = [
    { name: "worker-a", url: NODE_MOUNT },
    { name: "office", url: RELAY },
  ];

  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await openHistoryEnvironmentFilter();
  await waitFor(() =>
    expect(
      screen.getByTestId("sessions-filter-section-environment"),
    ).toHaveTextContent("worker-a"),
  );

  const deepest = screen.getByTestId(`sessions-filter-env-${NODE_MOUNT}`);
  const parent = screen.getByTestId(`sessions-filter-env-${RELAY}`);
  expect(deepest).toHaveAttribute("aria-current", "true");
  expect(parent).not.toHaveAttribute("aria-current");
  expect(
    deepest
      .closest(".sessions-filter-submenu")
      ?.querySelectorAll('[aria-current="true"]'),
  ).toHaveLength(1);
});

test("the swarm map opens over a node without leaving it", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  await waitFor(() =>
    expect(relayAsked.some((r) => r.url === RELAY + "/swarm/topology")).toBe(
      true,
    ),
  );
  // Straight to the relay, with the client token the mount takes.
  expect(
    relayAsked.every(
      (r) => r.auth === "Bearer client" || r.url.endsWith("/swarm/info"),
    ),
  ).toBe(true);
  // Nothing was switched: no reload, and the node's screens are still there.
  expect(switched).not.toHaveBeenCalled();
  expect(screen.getByTestId("nav-history")).toBeTruthy();
  expect(screen.getByTestId("nav-swarm")).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(JSON.parse(localStorage.getItem("coddy_env") || "{}").swarmNode).toBe(
    "worker-a",
  );
});

// History lies under the map in the stack of the rail's screens, so opening it
// from the rail with the map open over the node closes the map: a drawer opened
// under it would be out of sight.
test("History opened from the rail over the map takes its place", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  fireEvent.click(screen.getByTestId("nav-history"));
  await waitFor(() => expect(screen.queryByTestId("swarm-view")).toBeNull());
  expect(screen.getByTestId("nav-history")).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(switched).not.toHaveBeenCalled();
});

test("Scheduler opened from the rail over the map takes its place", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  fireEvent.click(await screen.findByTestId("nav-scheduler"));
  await waitFor(() => expect(screen.queryByTestId("swarm-view")).toBeNull());
  expect(switched).not.toHaveBeenCalled();
});

// A click on the node the app is on would go where the app already is: it does
// nothing, and the map stays.
test("the node the app is on does nothing", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  fireEvent.click(await mapNode("worker-a"));
  expect(screen.getByTestId("swarm-view")).toBeTruthy();
  expect(switched).not.toHaveBeenCalled();
});

// Another node is switched to with the map still open over it: what to do on
// the node is the person's next click.
test("another node is switched to with the map kept open", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  fireEvent.click(await mapNode("worker-b"));
  expect(switched).toHaveBeenCalledWith(
    "node",
    RELAY,
    ["worker-b"],
    "client",
    "#/swarm",
  );
});

async function mapNode(name: string): Promise<Element> {
  return waitFor(() => {
    const found = [...document.querySelectorAll(".swarm-node")].find((n) =>
      (n.textContent || "").includes(name),
    );
    expect(found).toBeTruthy();
    return found as Element;
  });
}

// A click on the relay itself does switch: the app leaves the node for the
// relay, which is what the click asks for. The chip then names the relay the
// way the environment menu does: by its entry in httpserver.remotes, else by
// the name the relay goes by on the map - never by its address.
test("the relay on the map connects to the relay", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  fireEvent.click(await mapRelay());
  expect(switched).toHaveBeenCalledWith("relay", RELAY, [], "client", "office");
});

test("the relay the map connects to keeps the name the configuration gives it", async () => {
  pageRemotes = [{ name: "hq", url: RELAY }];
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  await waitFor(() =>
    expect(
      nodeFetch.mock.calls.some(([u]) => String(u) === "/coddy/config"),
    ).toBe(true),
  );
  await waitFor(() => {
    fireEvent.click(document.querySelector(".swarm-node-relay") as Element);
    expect(switched).toHaveBeenLastCalledWith(
      "relay",
      RELAY,
      [],
      "client",
      "hq",
    );
  });
});

async function mapRelay(): Promise<Element> {
  return waitFor(() => {
    const found = document.querySelector(".swarm-node-relay");
    expect(found).toBeTruthy();
    return found as Element;
  });
}

// The machine the page runs on is drawn above the relay, where the connection
// starts, and a click on it opens it (issue #401).
test("the local machine is on the map above the relay and opens local", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByTestId("nav-swarm"));
  await screen.findByTestId("swarm-view");
  const local = await waitFor(() => {
    const found = document.querySelector(".swarm-node-client");
    expect(found).toBeTruthy();
    return found as Element;
  });
  expect(local.getAttribute("role")).toBe("button");
  // Named by the machine's host name, not by the address the page came from.
  await waitFor(() => expect(local.textContent).toContain("pasha-lt"));
  expect(local.textContent).not.toContain(window.location.host);
  fireEvent.click(local);
  expect(switched).toHaveBeenCalledWith("local");
});

// A node's scheduler that answers "not here" (404) after the reader has moved on
// - to a session, another environment - must not rewrite the address the
// reader is at now: the answer is about a screen that is no longer on it.
test("a late 404 from the scheduler leaves the address the reader moved to", async () => {
  // Another server of the page has a scheduler, so this node starts from "yes".
  rememberSchedulerLinked("remote:http://elsewhere", true);
  const pending: Array<() => void> = [];
  schedulerAnswer = () =>
    new Promise<Response>((resolve) => {
      pending.push(() => resolve(json({}, 404)));
    });
  history.replaceState(null, "", "/#/scheduler");
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() => expect(pending.length).toBeGreaterThan(1));
  window.location.hash = "#/s/sess_elsewhere";
  await new Promise((r) => setTimeout(r, 20));
  for (const answer of pending) answer();
  await new Promise((r) => setTimeout(r, 50));
  expect(window.location.hash).toBe("#/s/sess_elsewhere");
});

test("History remembers separate grouping choices for remotes and swarm nodes", async () => {
  document.cookie = `coddy_sessions_project=project:${"b".repeat(64)}; Path=/`;
  history.replaceState(null, "", "/#/?history=1");
  render(
    <EnvScope>
      <ConfirmProvider>
        <App />
      </ConfirmProvider>
    </EnvScope>,
  );
  async function checkHistory(mode: string, pick?: string) {
    const custom = mode === "time";
    const choices = [
      ["project", "project", "all", `project:${PROJECT_ID}`],
      ["status", "status", "exclude", "only"],
      ["environment", "env", "all", "gateway"],
      ["sort", "sort", "updated", "title"],
    ] as const;
    fireEvent.click(await screen.findByTestId("sessions-filter-trigger"));
    for (const [section, prefix, initial, chosen] of choices) {
      fireEvent.click(screen.getByTestId(`sessions-filter-section-${section}`));
      const option = (value: string) =>
        screen.findByTestId(`sessions-filter-${prefix}-${value}`);
      expect(await option(custom ? chosen : initial)).toHaveAttribute(
        "aria-checked",
        "true",
      );
      if (pick === "time") {
        fireEvent.click(await option(chosen));
        fireEvent.click(screen.getByTestId("sessions-filter-trigger"));
      }
    }
    fireEvent.click(screen.getByTestId("sessions-filter-section-group"));
    expect(screen.getByTestId(`sessions-filter-group-${mode}`)).toHaveAttribute(
      "aria-checked",
      "true",
    );
    if (pick)
      fireEvent.click(screen.getByTestId(`sessions-filter-group-${pick}`));
  }
  function visit(baseUrl: string) {
    act(() => setEnv({ mode: "remote", baseUrl, token: "client" }));
  }
  const second = RELAY + "/swarm/nodes/worker-b";
  await checkHistory("workspace", "time");
  visit(second);
  await checkHistory("workspace", "project");
  visit("https://other.test");
  await checkHistory("workspace");
  visit(NODE_MOUNT);
  await checkHistory("time");
  visit(second);
  await checkHistory("project");
});

test("archive import uses the authenticated two-hop mount and aborts on a node switch", async () => {
  const nested = NODE_MOUNT + "/swarm/nodes/nested";
  setEnv({
    mode: "remote",
    baseUrl: nested,
    token: "archive-token",
    swarmRelay: RELAY,
    swarmNode: "worker-a/nested",
  });
  history.replaceState(null, "", "/#/?history=1");
  const proto = HTMLDialogElement.prototype;
  Object.defineProperties(proto, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  try {
    render(
      <EnvScope>
        <ConfirmProvider>
          <App />
        </ConfirmProvider>
      </EnvScope>,
    );
    fireEvent.click(
      await screen.findByTestId("session-group-menu-cwd:/node/repo"),
    );
    fireEvent.click(
      await screen.findByTestId("session-group-import-cwd:/node/repo"),
    );
    expect(await screen.findByLabelText("Destination folder")).toHaveValue(
      "/node/repo",
    );
    await screen.findByRole("option", { name: "Storefront" });
    fireEvent.change(screen.getByLabelText("Project"), {
      target: { value: PROJECT_ID },
    });
    const lookup = nodeFetch.mock.calls.find(([url]) =>
      String(url).startsWith(nested + "/coddy/workspace/group?"),
    )?.[1];
    expect(lookup?.signal?.aborted).toBe(false);
    expect(new Headers(lookup?.headers).get("Authorization")).toBe(
      "Bearer archive-token",
    );
    const file = new File(["zip"], "story.zip");
    fireEvent.change(await screen.findByLabelText("ZIP archive"), {
      target: { files: [file] },
    });
    const calls = () =>
      nodeFetch.mock.calls.filter(([url]) =>
        String(url).includes("/coddy/sessions/import"),
      );
    await waitFor(() => expect(calls()).toHaveLength(1));
    const [url, init] = calls()[0]!;
    expect(url).toBe(nested + "/coddy/sessions/import?preview=1");
    expect(new Headers(init?.headers).get("Authorization")).toBe(
      "Bearer archive-token",
    );
    expect(init?.body).toBe(file);
    const dialog = { name: /^import session$/i };
    expect(screen.getByRole("dialog", dialog)).toBeVisible();
    act(() =>
      setEnv({ mode: "remote", baseUrl: NODE_MOUNT, token: "other-token" }),
    );
    await waitFor(() => expect(init?.signal?.aborted).toBe(true));
    expect(lookup?.signal?.aborted).toBe(true);
    expect(screen.queryByRole("dialog", dialog)).not.toBeInTheDocument();
    expect(calls()).toHaveLength(1);
  } finally {
    cleanup();
    Reflect.deleteProperty(proto, "showModal");
    Reflect.deleteProperty(proto, "close");
  }
});

test("native ZIP preview stays on the authenticated full relay mount and cancels", async () => {
  const nested = NODE_MOUNT + "/swarm/nodes/nested";
  setEnv({
    mode: "remote",
    baseUrl: nested,
    token: "archive-token",
    swarmRelay: RELAY,
    swarmNode: "worker-a/nested",
  });
  const proto = HTMLDialogElement.prototype;
  Object.defineProperties(proto, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  try {
    render(
      <EnvScope>
        <ConfirmProvider>
          <App />
        </ConfirmProvider>
      </EnvScope>,
    );
    await screen.findByTestId("nav-history");
    const file = new File(["zip"], "project.zip");
    const received = new CustomEvent("coddy:import-zip", {
      detail: file,
      cancelable: true,
    });
    act(() => {
      window.dispatchEvent(received);
    });
    const competing = vi.spyOn(window, "alert").mockImplementation(() => {});
    act(() =>
      window.dispatchEvent(
        new CustomEvent("coddy:import-zip", { detail: file, cancelable: true }),
      ),
    );
    expect(competing).toHaveBeenCalledOnce();
    competing.mockRestore();
    expect(received.defaultPrevented).toBe(true);
    expect(await screen.findByText("worker-a/nested")).toBeVisible();
    const alert = vi.spyOn(window, "alert").mockImplementation(() => {});
    act(() => {
      window.dispatchEvent(
        new CustomEvent("coddy:import-zip", {
          detail: new File(["zip"], "another.zip"),
          cancelable: true,
        }),
      );
    });
    expect(alert).toHaveBeenCalledOnce();
    alert.mockRestore();
    expect(screen.queryByText(/another\.zip/)).toBeNull();
    expect(
      nodeFetch.mock.calls.filter(([url]) =>
        String(url).includes("/coddy/projects/import"),
      ),
    ).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Preview archive" }));
    await waitFor(() =>
      expect(
        nodeFetch.mock.calls.some(([url]) =>
          String(url).includes("/coddy/projects/import?preview=1"),
        ),
      ).toBe(true),
    );
    const [url, init] = nodeFetch.mock.calls.find(([url]) =>
      String(url).includes("/coddy/projects/import?preview=1"),
    )!;
    expect(url).toBe(nested + "/coddy/projects/import?preview=1");
    expect(new Headers(init?.headers).get("Authorization")).toBe(
      "Bearer archive-token",
    );
    expect(init?.body).toBe(file);
    fireEvent.click(screen.getByRole("button", { name: "Cancel transfer" }));
    expect(init?.signal?.aborted).toBe(true);
  } finally {
    cleanup();
    Reflect.deleteProperty(proto, "showModal");
    Reflect.deleteProperty(proto, "close");
  }
});
