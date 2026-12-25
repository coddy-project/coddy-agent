import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, test } from "vitest";
import { messagesEn } from "./messages/en";
import { messagesRu } from "./messages/ru";
import * as canvasEdit from "./messages/canvasEdit";
import * as canvasDraw from "./messages/canvasDraw";
import * as canvasAsk from "./messages/canvasAsk";

const read = (path: string) =>
  readFileSync(fileURLToPath(new URL(path, import.meta.url)), "utf8");

describe("canvas localization and styles integration", () => {
  test("registers each canvas dictionary and the canvas edit tool name", () => {
    for (const module of [canvasEdit, canvasDraw, canvasAsk]) {
      for (const [locale, messages] of [
        [module.en, messagesEn],
        [module.ru, messagesRu],
      ] as const) {
        for (const [key, value] of Object.entries(locale)) {
          expect(messages[key]).toBe(value);
        }
      }
    }
    expect(messagesEn["tool.name.canvas_edit"]).toBeTruthy();
    expect(messagesRu["tool.name.canvas_edit"]).toBeTruthy();
  });

  test("loads canvas styles before simplified mode", () => {
    const source = read("../../styles.scss");
    const simple = source.indexOf('"styles/simple"');
    expect(simple).toBeGreaterThan(-1);
    for (const name of ["edit", "draw", "ask"]) {
      const index = source.indexOf(`"styles/canvas-${name}"`);
      expect(index).toBeGreaterThan(-1);
      expect(index).toBeLessThan(simple);
    }
  });
});
