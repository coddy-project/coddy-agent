import { setEnv } from "../env/remoteEnv";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  readSessionPref,
  SESSION_PREF_COOKIES,
  writeSessionPref,
} from "./sessionPrefs";

const isColour = (v: string): v is "red" | "blue" =>
  v === "red" || v === "blue";

describe("session preferences", () => {
  it("reads back what was written", () => {
    writeSessionPref(SESSION_PREF_COOKIES.status, "red");
    expect(readSessionPref(SESSION_PREF_COOKIES.status, isColour)).toBe("red");
  });

  it("answers null when nothing was stored", () => {
    document.cookie = `${SESSION_PREF_COOKIES.sort}=; Path=/; Max-Age=0`;
    expect(readSessionPref(SESSION_PREF_COOKIES.sort, isColour)).toBeNull();
  });

  it("refuses a value the code no longer knows", () => {
    // A cookie from an older build, or one edited by hand, must fall back to
    // the default rather than put the drawer in a state that does not exist.
    writeSessionPref(SESSION_PREF_COOKIES.origin, "chartreuse");
    expect(readSessionPref(SESSION_PREF_COOKIES.origin, isColour)).toBeNull();
  });

  it("keeps the settings apart from one another", () => {
    writeSessionPref(SESSION_PREF_COOKIES.status, "red");
    writeSessionPref(SESSION_PREF_COOKIES.sort, "blue");
    expect(readSessionPref(SESSION_PREF_COOKIES.status, isColour)).toBe("red");
    expect(readSessionPref(SESSION_PREF_COOKIES.sort, isColour)).toBe("blue");
  });
});

describe("History settings by environment", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    setEnv({ mode: "local" });
    localStorage.clear();
    for (const key of Object.values(SESSION_PREF_COOKIES))
      document.cookie = `${key}=; Path=/; Max-Age=0`;
  });

  it.each(Object.values(SESSION_PREF_COOKIES))(
    "isolates %s by the full mount, not the name or token",
    (key) => {
      const node = "https://relay.test/swarm/nodes/office/swarm/nodes/a";
      const remote = (baseUrl: string, token = "first", name = "same") =>
        setEnv({ mode: "remote", baseUrl, name, token });
      const read = () => readSessionPref(key, isColour);
      document.cookie = `${key}=red; Path=/`;
      remote(node);
      expect(read()).toBeNull();
      writeSessionPref(key, "blue");
      remote("https://relay.test/swarm/nodes/a");
      expect(read()).toBeNull();
      writeSessionPref(key, "red");
      remote(node + "/", "rotated", "renamed");
      expect(read()).toBe("blue");
      setEnv({ mode: "local" });
      expect(read()).toBe("red");
    },
  );

  it("does not fall back to local cookies when remote storage is blocked", () => {
    const key = SESSION_PREF_COOKIES.project;
    writeSessionPref(key, "red");
    setEnv({ mode: "remote", baseUrl: "https://other.test", token: "" });
    const blocked = () => {
      throw new DOMException("denied", "SecurityError");
    };
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
    writeSessionPref(key, "blue");
    expect(readSessionPref(key, isColour)).toBeNull();
    expect(document.cookie).toContain(`${key}=red`);
  });
});
