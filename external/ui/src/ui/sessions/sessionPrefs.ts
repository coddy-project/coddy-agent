import { envStorageSuffix } from "../env/remoteEnv";

// Keep existing cookies for Local. A remote's full base URL includes the
// relay mount path, so sibling nodes never share a project or filter.
function remoteKey(cookie: SessionPrefCookie): string | null {
  const scope = envStorageSuffix();
  return scope === "local" ? null : `${cookie}::${scope}`;
}

const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;

export const SESSION_PREF_COOKIES = {
  group: "coddy_sessions_group",
  status: "coddy_sessions_status",
  origin: "coddy_sessions_origin",
  sort: "coddy_sessions_sort",
  project: "coddy_sessions_project",
} as const;

export type SessionPrefCookie =
  (typeof SESSION_PREF_COOKIES)[keyof typeof SESSION_PREF_COOKIES];

/** Reads one preference, or null when it is absent or not a value we know. */
export function readSessionPref<T extends string>(
  cookie: SessionPrefCookie,
  isValid: (value: string) => value is T,
): T | null {
  if (typeof document === "undefined") {
    return null;
  }
  const key = remoteKey(cookie);
  if (key) {
    let raw: string | null;
    try {
      raw = localStorage.getItem(key);
    } catch {
      return null;
    }
    return raw !== null && isValid(raw) ? raw : null;
  }
  for (const part of document.cookie.split(";")) {
    const s = part.trim();
    if (!s.startsWith(`${cookie}=`)) {
      continue;
    }
    const raw = decodeURIComponent(s.slice(cookie.length + 1).trim());
    return isValid(raw) ? raw : null;
  }
  return null;
}

export function writeSessionPref(
  cookie: SessionPrefCookie,
  value: string,
): void {
  if (typeof document === "undefined") {
    return;
  }
  const key = remoteKey(cookie);
  if (key) {
    try {
      localStorage.setItem(key, value);
    } catch {
      // The active drawer keeps its choice in memory if persistence is blocked.
    }
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${cookie}=${encodeURIComponent(value)}; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}
