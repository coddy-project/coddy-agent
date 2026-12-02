import { expect, test } from "vitest";
import {
  CODDY_LLM_MODEL_COOKIE,
  readLlmModelCookie,
  writeLlmModelCookie,
} from "./llmModelCookie";

test("write then read llm model cookie", () => {
  document.cookie = `${CODDY_LLM_MODEL_COOKIE}=; Max-Age=0; Path=/`;
  Object.defineProperty(window, "location", {
    value: new URL("http://127.0.0.1:5173/"),
    configurable: true,
  });
  writeLlmModelCookie("openai/gpt-4o-mini");
  expect(readLlmModelCookie()).toBe("openai/gpt-4o-mini");
});

test("a malformed percent-escape is read as no remembered model", () => {
  document.cookie = `${CODDY_LLM_MODEL_COOKIE}=%E0%A4; Path=/`;
  expect(readLlmModelCookie()).toBeNull();
});
