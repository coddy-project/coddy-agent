import { describe, expect, it } from "vitest";
import { parseAppHash } from "../scheduler/hashRoute";
import { canvasNodeLink } from "./nodeLink";

describe("canvas node address", () => {
  it("round trips the session, board and node", () => {
    const url = canvasNodeLink("chat one", "boards/a & b.canvas", "n#1");
    window.location.hash = new URL(url).hash;
    expect(parseAppHash()).toMatchObject({
      branch: "session",
      sessionId: "chat one",
      filesOpen: true,
      filePath: "boards/a & b.canvas",
      fileNode: "n#1",
    });
  });
  it("omits an empty node", () => {
    expect(new URL(canvasNodeLink("s", "a.canvas", "")).hash).toBe(
      "#/s/s/files?path=a.canvas",
    );
  });
  it("retains the deployment path and drops the query", () => {
    history.replaceState(null, "", "/deployment/ui?access_token=secret");
    const url = new URL(canvasNodeLink("s", "a.canvas", "n"));
    expect(url.pathname).toBe("/deployment/ui");
    expect(url.search).toBe("");
    expect(url.username).toBe("");
    expect(url.password).toBe("");
    history.replaceState(null, "", "/");
  });
});
