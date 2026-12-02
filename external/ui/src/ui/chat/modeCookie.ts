export const CODDY_MODE_COOKIE = "coddy_mode";

const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;

/** Reads the last operating mode picked in the embedded UI. */
export function readModeCookie(): string | null {
  if (typeof document === "undefined") {
    return null;
  }
  const parts = document.cookie.split(";");
  for (const p of parts) {
    const s = p.trim();
    if (!s.startsWith(`${CODDY_MODE_COOKIE}=`)) {
      continue;
    }
    // A malformed percent-escape is not a remembered mode: the cookie is read
    // from the first render, so a throw here would take the whole UI down.
    let t: string;
    try {
      t = decodeURIComponent(s.slice(CODDY_MODE_COOKIE.length + 1).trim());
    } catch {
      return null;
    }
    t = t.trim();
    return t.length > 0 ? t : null;
  }
  return null;
}

export function writeModeCookie(mode: string): void {
  if (typeof document === "undefined") {
    return;
  }
  const v = mode.trim();
  if (!v) {
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${CODDY_MODE_COOKIE}=${encodeURIComponent(v)}; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}
