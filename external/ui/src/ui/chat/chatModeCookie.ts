export const PROFILE_MODES = ["agent", "plan", "ask"] as const;

const COOKIE = "coddy_chat_mode";
const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;

export function readChatModeCookie(
  fallback = "agent",
): (typeof PROFILE_MODES)[number] {
  const saved =
    typeof document === "undefined"
      ? undefined
      : document.cookie
          .split(";")
          .map((part) => part.trim())
          .find((part) => part.startsWith(`${COOKIE}=`))
          ?.slice(COOKIE.length + 1);
  return (
    PROFILE_MODES.find((mode) => mode === saved) ??
    PROFILE_MODES.find((mode) => mode === fallback) ??
    "agent"
  );
}

export function writeChatModeCookie(mode: string): void {
  if (
    typeof document === "undefined" ||
    !(PROFILE_MODES as readonly string[]).includes(mode)
  ) {
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${COOKIE}=${mode}; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}
