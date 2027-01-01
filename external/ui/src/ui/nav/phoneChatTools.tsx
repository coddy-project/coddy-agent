import {
  createContext,
  useContext,
  useLayoutEffect,
  useState,
  type ReactNode,
} from "react";
import { Chevron } from "../components/Chevron";
import { useT } from "../i18n/I18nProvider";

const TITLE_HIDDEN_COOKIE = "coddy_phone_title_hidden";
const YEAR_SECONDS = 365 * 24 * 60 * 60;

export function readPhoneTitleHidden(): boolean {
  return (
    typeof document !== "undefined" &&
    document.cookie
      .split(";")
      .some((part) => part.trim() === `${TITLE_HIDDEN_COOKIE}=1`)
  );
}

export function writePhoneTitleHidden(hidden: boolean): void {
  const secure = window.location.protocol === "https:" ? "; Secure" : "";
  const value = hidden ? `1; Max-Age=${YEAR_SECONDS}` : "; Max-Age=0";
  document.cookie = `${TITLE_HIDDEN_COOKIE}=${value}; Path=/; SameSite=Lax${secure}`;
}

type PhoneTools = {
  restore: (() => void) | undefined;
  canvas: string | undefined;
  tasks: (() => void) | undefined;
  terminal?: (() => void) | undefined;
  terminalReason?: string | undefined;
  terminalRetry?: (() => void) | undefined;
};

// Only the rail subscribes. Typing in the chat doesn't republish its actions.
const Tools = createContext<PhoneTools | null>(null);
const Publish = createContext<(tools: PhoneTools | null) => void>(() => {});

export function PhoneChatToolsProvider({ children }: { children: ReactNode }) {
  const [tools, publish] = useState<PhoneTools | null>(null);
  return (
    <Publish.Provider value={publish}>
      <Tools.Provider value={tools}>{children}</Tools.Provider>
    </Publish.Provider>
  );
}

export function usePhoneChatTools() {
  return useContext(Tools);
}

export function usePublishPhoneChatTools(
  active: boolean,
  {
    restore,
    canvas,
    tasks,
    terminal,
    terminalReason,
    terminalRetry,
  }: PhoneTools,
) {
  const publish = useContext(Publish);
  useLayoutEffect(() => {
    if (!active) return;
    publish({
      restore,
      canvas,
      tasks,
      terminal,
      terminalReason,
      terminalRetry,
    });
    return () => publish(null);
  }, [
    active,
    restore,
    canvas,
    tasks,
    terminal,
    terminalReason,
    terminalRetry,
    publish,
  ]);
}

export function PhoneTitleToggle({
  expanded,
  toggle,
}: {
  expanded: boolean;
  toggle: () => void;
}) {
  const { t } = useT();
  return (
    <button
      type="button"
      className="phone-chat-tools-toggle"
      aria-label={t(expanded ? "chat.hideTitle" : "chat.showTitle")}
      aria-controls="phone-chat-tools"
      aria-expanded={expanded}
      data-testid="phone-chat-tools-toggle"
      onMouseDown={(e) => e.preventDefault()}
      onClick={(e) => {
        const keyboard = e.currentTarget === document.activeElement;
        toggle();
        if (keyboard)
          requestAnimationFrame(() =>
            document
              .querySelector<HTMLButtonElement>(".phone-chat-tools-toggle")
              ?.focus({ preventScroll: true }),
          );
      }}
    >
      <Chevron pointing={expanded ? "right" : "left"} />
    </button>
  );
}
