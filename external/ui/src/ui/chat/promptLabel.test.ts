import { describe, expect, it } from "vitest";
import { promptLabel } from "./promptLabel";

describe("promptLabel", () => {
  it.each([
    [
      "extension context",
      "hello <coddy_ext_context>secret</coddy_ext_context> world",
      "hello   world",
    ],
    [
      "attachment",
      'hello <coddy_attachment path="/secret"><![CDATA[</coddy_attachment> secret]]></coddy_attachment> world',
      "hello   world",
    ],
    ["malformed", 'hello <coddy_attachment path="/secret">secret', "hello"],
    [
      "nested",
      "hello <coddy_attachment>outer <coddy_attachment>inner</coddy_attachment> secret</coddy_attachment> world",
      "hello   world",
    ],
    [
      "legacy",
      "hello [Uploaded files saved to session assets (read-only): /secret You can read these files directly or copy them to the workspace as needed.] world",
      "hello   world",
    ],
    ["typed markup", "  <b>hello</b> [world]\nsecond", "<b>hello</b> [world]"],
    ["blank lines", "\n  \n hello  \nsecond", "hello"],
    ["unicode boundary", "😀".repeat(160), "😀".repeat(160)],
    ["unicode truncation", "😀".repeat(161), "😀".repeat(159) + "…"],
  ])("%s", (_name, input, expected) => {
    expect(promptLabel(input)).toBe(expected);
  });
});
