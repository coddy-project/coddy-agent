import React from "react";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { fakeChannels, fakeWorkers } from "./chat/sharedServerEvents.fakes";
import { ConfirmProvider } from "./components/useConfirm";
import { initLocale } from "./i18n/i18n";
import { usePublishPhoneChatTools } from "./nav/phoneChatTools";
import * as breakpoints from "./shellBreakpoint";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

type ChatScreenProps = {
  sessionId: string | undefined;
  sessionLoading: boolean | undefined;
  tokenUsage?: unknown;
};
const chatScreenRenders: ChatScreenProps[] = [];
const restoreTitle = vi.fn();
let statsUsage: Record<string, unknown> | undefined;

vi.mock("./chat/ChatScreen", () => ({
  ChatScreen: (props: {
    sessionId?: string;
    sessionLoading?: boolean;
    tokenUsage?: unknown;
  }) => {
    usePublishPhoneChatTools(breakpoints.snapshotPhone(), {
      restore: restoreTitle,
      terminal: undefined,
      tasks: undefined,
    });
    chatScreenRenders.push({
      sessionId: props.sessionId,
      sessionLoading: props.sessionLoading,
      tokenUsage: props.tokenUsage,
    });
    return <div data-testid="chat-screen-stub" />;
  },
}));

const fetchStub = vi.fn(async (input: RequestInfo | URL) => {
  const url =
    typeof input === "string"
      ? input
      : input instanceof URL
        ? input.href
        : input.url;
  if (url.includes("/coddy/sessions/") && url.endsWith("/messages")) {
    return json({
      messages: [],
      session_id: "sess_x",
      title: "",
    });
  }
  if (url.includes("/coddy/sessions/") && url.endsWith("/stats")) {
    return json({ stats: { tokenUsageTotal: statsUsage } });
  }
  return json({});
});

beforeEach(() => {
  initLocale("en");
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  fetchStub.mockClear();
  chatScreenRenders.length = 0;
  statsUsage = undefined;
  fakeChannels();
  fakeWorkers(fetchStub);
  vi.stubGlobal("fetch", fetchStub);
  window.location.hash = "#/s/sess_x";
});

test("App connects the phone chat to the rail without an entry-point wrapper", () => {
  vi.spyOn(breakpoints, "snapshotPhone").mockReturnValue(true);
  vi.spyOn(breakpoints, "snapshotShellStack").mockReturnValue(true);
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  fireEvent.click(screen.getByTestId("phone-chat-tools-toggle"));
  expect(restoreTitle).toHaveBeenCalledOnce();
});

test.each([
  [false, null],
  [true, { inputTokens: 0, outputTokens: 0, totalTokens: 0 }],
  [undefined, { inputTokens: 0, outputTokens: 0, totalTokens: 0 }],
])("restores token usage presence %s", async (known, expected) => {
  statsUsage = {
    inputTokens: 0,
    outputTokens: 0,
    totalTokens: 0,
    usageKnown: known,
  };
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  await waitFor(() =>
    expect(
      fetchStub.mock.calls.some(([url]) => String(url).endsWith("/stats")),
    ).toBe(true),
  );
  await waitFor(() =>
    expect(chatScreenRenders.at(-1)?.tokenUsage).toEqual(expected),
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.location.hash = "";
});

test("boot on #/s/<id> never paints the hero: first render already loads the session", async () => {
  render(
    <ConfirmProvider>
      <App />
    </ConfirmProvider>,
  );
  expect(chatScreenRenders.length).toBeGreaterThan(0);
  const first = chatScreenRenders[0];
  expect(first).toBeDefined();
  expect(first?.sessionId).toBe("sess_x");
  expect(first?.sessionLoading).toBe(true);
});
