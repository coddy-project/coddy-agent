import { expect, it, vi } from "vitest";
import { archiveRequest } from "./sessionArchive";

it("uses the owning client and never takes the destination from the archive", async () => {
  const file = new File(["zip"], "session.zip");
  const signal = new AbortController().signal;
  const request = vi.fn(
    async (_path: string, _init?: RequestInit) => new Response(),
  );
  await archiveRequest(
    request,
    { kind: "export", id: "source/id" },
    true,
    signal,
  );
  expect(request).toHaveBeenLastCalledWith(
    "/coddy/sessions/source%2Fid/export?preview=1",
    { signal },
  );
  await archiveRequest(request, { kind: "import", file }, true, signal);
  expect(request).toHaveBeenLastCalledWith("/coddy/sessions/import?preview=1", {
    method: "POST",
    headers: { "Content-Type": "application/zip" },
    body: file,
    signal,
  });
  await archiveRequest(
    request,
    { kind: "import", file, projectId: "saved", model: "dest/model" },
    false,
    signal,
  );
  expect(request.mock.lastCall?.[0]).toBe(
    "/coddy/sessions/import?projectId=saved&model=dest%2Fmodel",
  );
});

it("retains import preview on browsers without URLSearchParams.size", async () => {
  const prototype = URLSearchParams.prototype;
  const descriptor = Object.getOwnPropertyDescriptor(prototype, "size");
  Reflect.deleteProperty(prototype, "size");
  try {
    const request = vi.fn(async () => new Response());
    const file = new File(["zip"], "session.zip");
    await archiveRequest(
      request,
      { kind: "import", file },
      true,
      new AbortController().signal,
    );
    expect(request).toHaveBeenCalledWith(
      "/coddy/sessions/import?preview=1",
      expect.objectContaining({ method: "POST", body: file }),
    );
  } finally {
    if (descriptor) Object.defineProperty(prototype, "size", descriptor);
  }
});
