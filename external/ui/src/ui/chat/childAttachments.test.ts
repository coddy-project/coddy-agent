import { expect, test } from "vitest";
import { childAttachmentIssue, childAttachmentMime } from "./childAttachments";

const MiB = 1024 * 1024;
const file = (name: string, size = 1, type = "") =>
  new File([new Uint8Array(size)], name, { type });

test.each(["отчёт.pdf", "report (final).pdf", "cafe\u0301 ２０２６.txt"])(
  "accepts %s unchanged",
  (name) => {
    expect(childAttachmentIssue([file(name)], false)).toBeUndefined();
  },
);

test.each([
  "",
  "..",
  "../report.pdf",
  "dir\\report.pdf",
  "C:report.pdf",
  "note.txt:stream",
  "report\n.pdf",
  "report\u202e.pdf",
  "CON.txt",
  "nul .pdf",
  "LPT².log",
  " report.pdf",
  "report.pdf.",
  "я".repeat(65),
])("rejects unsafe name %j", (name) => {
  expect(childAttachmentIssue([file(name)], false)?.key).toBe(
    "composer.childAttachmentName",
  );
});

test("enforces nonempty files, four files, 4 MiB each and 8 MiB total", () => {
  const full = file("note.txt", 4 * MiB);
  const tiny = file("tiny.txt");
  expect(childAttachmentIssue([file("empty.txt", 0)], false)?.key).toBe(
    "composer.childAttachmentEmpty",
  );
  expect(childAttachmentIssue([full, full], false)).toBeUndefined();
  for (const files of [
    [file("big.txt", 4 * MiB + 1)],
    [full, full, tiny],
    Array(5).fill(tiny),
  ]) {
    expect(childAttachmentIssue(files, false)?.key).toBe(
      "composer.childAttachmentLimit",
    );
  }
});

test("infers SVG and PNG when the browser omits the media type", () => {
  const svg = file("diagram.SVG");
  expect(childAttachmentMime(svg)).toBe("image/svg+xml");
  expect(childAttachmentIssue([svg], false)).toBeUndefined();
  const png = file("pixel.PNG");
  expect(childAttachmentIssue([png], false)?.key).toBe(
    "composer.childAttachmentVision",
  );
  expect(childAttachmentIssue([png], true)).toBeUndefined();
});
