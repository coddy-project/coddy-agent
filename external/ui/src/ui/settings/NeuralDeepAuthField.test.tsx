import { StrictMode } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { initLocale } from "../i18n/i18n";
import { I18nProvider } from "../i18n/I18nProvider";
import { NeuralDeepAuthField } from "./NeuralDeepAuthField";

const endpoint = "/coddy/providers/nd/neuraldeep-auth";
const device = `${endpoint}/device`;
const ruBase = "https://api.neuraldeep.ru/v1";
const intlBase = "https://api.neuraldeep.tech/v1";
const pending = {
  login_id: "attempt",
  verification_url: "https://hub.neuraldeep.ru/device?code=TEST-CODE",
  user_code: "TEST-CODE",
  status: "pending",
};
function field(apiBase = ruBase, providerName = "nd", strict = false) {
  const node = (
    <I18nProvider>
      <NeuralDeepAuthField
        providerName={providerName}
        apiBase={apiBase}
        proxy="none"
        hasExplicitKey={false}
        texts={{ primary: "", second: "Account" }}
      />
    </I18nProvider>
  );
  return strict ? <StrictMode>{node}</StrictMode> : node;
}
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test.each([
  [
    "en",
    "Sign In with NeuralDeep",
    "Waiting for confirmation from NeuralDeep…",
    "Open sign-in page",
    "Cancel sign-in",
    "Copy code",
    "Code copied",
    "Sign out",
  ],
  [
    "ru",
    "Войти через NeuralDeep",
    "Ждём подтверждения от NeuralDeep…",
    "Открыть страницу входа",
    "Отменить вход",
    "Скопировать код",
    "Код скопирован",
    "Выйти",
  ],
] as const)(
  "a pending attempt has one caption and accessible controls (%s)",
  async (locale, signIn, waiting, open, cancel, copy, copied, signOut) => {
    initLocale(locale);
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal(
      "navigator",
      Object.assign(Object.create(navigator), { clipboard: { writeText } }),
    );
    vi.spyOn(window, "open").mockReturnValue(null);
    let connected = false;
    const fetchMock = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === "POST") return Response.json(pending);
        if (init?.method === "DELETE") {
          connected = true;
          return new Response(null, { status: 409 });
        }
        return Response.json({
          connected,
          masked: "sk-…1234",
          source: "oauth",
        });
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    render(field());
    fireEvent.click(screen.getByRole("button", { name: signIn }));
    expect(await screen.findByDisplayValue("TEST-CODE")).toHaveAttribute(
      "readonly",
    );
    expect(screen.getByRole("link", { name: open })).toHaveAttribute(
      "href",
      pending.verification_url,
    );
    expect(screen.getAllByText(waiting)).toHaveLength(1);
    expect(screen.getByRole("link", { name: open })).toHaveAttribute(
      "title",
      open,
    );
    fireEvent.click(screen.getByRole("button", { name: copy }));
    expect(await screen.findByText(copied)).toHaveAttribute("role", "status");
    expect(writeText).toHaveBeenCalledWith("TEST-CODE");
    fireEvent.click(screen.getByRole("button", { name: cancel }));
    expect(await screen.findByRole("button", { name: signOut })).toBeEnabled();
    expect(screen.queryByDisplayValue("TEST-CODE")).toBeNull();
    expect(
      fetchMock.mock.calls
        .filter(([, init]) => init?.method === "DELETE")
        .map(([url]) => url),
    ).toEqual([`${device}/attempt`]);
    expect(
      fetchMock.mock.calls.filter(([url]) =>
        String(url).startsWith(`${endpoint}?api_base=`),
      ),
    ).toHaveLength(2);
  },
);

test.each([204, 404])(
  "cancellation %s dismisses the attempt without revocation",
  async (status) => {
    initLocale("en");
    vi.spyOn(window, "open").mockReturnValue(null);
    const fetchMock = vi.fn(
      async (_url: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === "POST") return Response.json(pending);
        if (init?.method === "DELETE") return new Response(null, { status });
        return Response.json({ connected: false });
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    render(field());
    fireEvent.click(
      screen.getByRole("button", { name: "Sign In with NeuralDeep" }),
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Cancel sign-in" }),
    );
    expect(
      await screen.findByRole("button", { name: "Sign In with NeuralDeep" }),
    ).toBeEnabled();
    expect(screen.queryByDisplayValue("TEST-CODE")).toBeNull();
    expect(
      fetchMock.mock.calls
        .filter(([, init]) => init?.method === "DELETE")
        .map(([url]) => url),
    ).toEqual([`${device}/attempt`]);
  },
);

test.each([
  "https://hub.neuraldeep.tech/device?code=TEST-CODE",
  "https://hub.neuraldeep.ru.example/app/device",
  "https://hub.neuraldeep.ru/device/",
  "http://hub.neuraldeep.ru/device",
  "https://test@hub.neuraldeep.ru/app/device",
])(
  "rejects a verification URL outside the selected official hub (%s)",
  async (verification_url) => {
    initLocale("en");
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url, init) => {
        if (init?.method === "DELETE")
          return new Response(null, { status: 204 });
        return Response.json(
          init?.method === "POST"
            ? { ...pending, verification_url }
            : { connected: false },
        );
      }),
    );
    render(field());
    fireEvent.click(
      screen.getByRole("button", { name: "Sign In with NeuralDeep" }),
    );
    expect(await screen.findByRole("alert")).toBeVisible();
    expect(open).not.toHaveBeenCalled();
    expect(screen.queryByRole("link")).toBeNull();
  },
);

function deferredResponse() {
  let resolve!: (value: Response) => void;
  const promise = new Promise<Response>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

const deletes = (calls: [RequestInfo | URL, (RequestInit | undefined)?][]) =>
  calls.filter(([, init]) => init?.method === "DELETE").map(([url]) => url);
const start = () =>
  fireEvent.click(
    screen.getByRole("button", { name: "Sign In with NeuralDeep" }),
  );
const intlStatus = `${endpoint}?api_base=${encodeURIComponent(intlBase)}`;

test.each([
  [intlBase, "nd"],
  [ruBase, "another"],
])(
  "cancels a delayed start at its original scope after switching to %s / %s",
  async (base, name) => {
    initLocale("en");
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const delayed = deferredResponse();
    const fetchMock = vi.fn(
      async (_url: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === "POST") return delayed.promise;
        if (init?.method === "DELETE")
          return new Response(null, { status: 204 });
        return Response.json({ connected: false });
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    const view = render(field(ruBase, "nd", true));
    start();
    view.rerender(field(base, name, true));
    expect(deletes(fetchMock.mock.calls)).toEqual([]);
    await act(async () => delayed.resolve(Response.json(pending)));
    expect(deletes(fetchMock.mock.calls)).toEqual([`${device}/attempt`]);
    expect(
      fetchMock.mock.calls.find(([, init]) => init?.method === "POST")?.[1]
        ?.signal?.aborted,
    ).not.toBe(true);
    expect(
      screen.getByRole("button", { name: "Sign In with NeuralDeep" }),
    ).toBeEnabled();
    expect(open).not.toHaveBeenCalled();
    expect(screen.queryByDisplayValue("TEST-CODE")).toBeNull();
  },
);

test.each([
  [intlBase, "nd"],
  [ruBase, "another"],
])(
  "switching to %s / %s cancels the known attempt exactly once and ignores a late poll",
  async (base, name) => {
    initLocale("en");
    vi.spyOn(window, "open").mockReturnValue(null);
    const poll = deferredResponse();
    const fetchMock = vi.fn(
      async (url: RequestInfo | URL, init?: RequestInit) => {
        if (init?.method === "POST") return Response.json(pending);
        if (init?.method === "DELETE")
          return new Response(null, { status: 204 });
        if (url === `${device}/attempt`) return poll.promise;
        return Response.json({ connected: false });
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    const view = render(field(ruBase, "nd", true));
    start();
    await screen.findByDisplayValue("TEST-CODE");
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(([url]) => url === `${device}/attempt`),
      ).toBe(true),
    );
    view.rerender(field(base, name, true));
    await act(async () => poll.resolve(Response.json({ status: "completed" })));
    expect(deletes(fetchMock.mock.calls)).toEqual([`${device}/attempt`]);
    expect(screen.queryByDisplayValue("TEST-CODE")).toBeNull();
    expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull();
  },
);

test("a switch cancellation conflict refreshes the selected region and supersedes its initial GET", async () => {
  initLocale("en");
  vi.spyOn(window, "open").mockReturnValue(null);
  const initial = deferredResponse();
  const cancel = deferredResponse();
  let deleteDone = false;
  const fetchMock = vi.fn(
    async (url: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") return Response.json(pending);
      if (init?.method === "DELETE") return cancel.promise;
      if (url === intlStatus)
        return deleteDone
          ? Response.json({
              connected: true,
              masked: "fresh",
              hub: "https://hub.neuraldeep.ru",
              endpoint_hub: "https://hub.neuraldeep.tech",
              source: "oauth",
            })
          : initial.promise;
      return Response.json({ connected: false });
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const view = render(field());
  start();
  await screen.findByDisplayValue("TEST-CODE");
  view.rerender(field(intlBase));
  await waitFor(() =>
    expect(fetchMock.mock.calls.some(([url]) => url === intlStatus)).toBe(true),
  );
  deleteDone = true;
  await act(async () => cancel.resolve(new Response(null, { status: 409 })));
  expect(
    await screen.findByTestId("neuraldeep-auth-hub-mismatch"),
  ).toBeVisible();
  expect(screen.getByText(/fresh/)).toBeVisible();
  await act(async () =>
    initial.resolve(Response.json({ connected: true, masked: "stale" })),
  );
  expect(screen.queryByText(/stale/)).toBeNull();
  expect(screen.getByTestId("neuraldeep-auth-hub-mismatch")).toBeVisible();
  expect(deletes(fetchMock.mock.calls)).toEqual([`${device}/attempt`]);
});

test("failed switch cancellation can be retried against the original attempt", async () => {
  initLocale("en");
  vi.spyOn(window, "open").mockReturnValue(null);
  let failures = 0;
  const fetchMock = vi.fn(
    async (_url: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") return Response.json(pending);
      if (init?.method === "DELETE") {
        if (failures++ === 0) throw new Error("offline");
        return new Response(null, { status: 204 });
      }
      return Response.json({ connected: false });
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const view = render(field());
  start();
  await screen.findByDisplayValue("TEST-CODE");
  view.rerender(field(intlBase));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    /previous NeuralDeep sign-in/i,
  );
  fireEvent.click(screen.getByRole("button", { name: "Retry cancellation" }));
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  expect(deletes(fetchMock.mock.calls)).toEqual([
    `${device}/attempt`,
    `${device}/attempt`,
  ]);
});

test("a status retry GET does not announce waiting for device approval", async () => {
  initLocale("en");
  vi.spyOn(window, "open").mockReturnValue(null);
  const retry = deferredResponse();
  let afterCancel = false;
  let refreshes = 0;
  const fetchMock = vi.fn(
    async (_url: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") return Response.json(pending);
      if (init?.method === "DELETE") {
        afterCancel = true;
        return new Response(null, { status: 409 });
      }
      if (afterCancel)
        return ++refreshes === 1
          ? new Response("offline", { status: 500 })
          : retry.promise;
      return Response.json({ connected: false });
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  render(field());
  start();
  fireEvent.click(
    await screen.findByRole("button", { name: "Cancel sign-in" }),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Retry status check" }),
  );
  expect(
    screen.queryByText("Waiting for confirmation from NeuralDeep…"),
  ).toBeNull();
  expect(
    screen.getByRole("button", { name: "Retry status check" }),
  ).toBeDisabled();
  await act(async () => retry.resolve(Response.json({ connected: false })));
  expect(
    screen.getByRole("button", { name: "Sign In with NeuralDeep" }),
  ).toBeEnabled();
});
