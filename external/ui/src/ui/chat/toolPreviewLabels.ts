import { createContext } from "react";
import { hasTranslation, t } from "../i18n/i18n";

/** Only the transcript has a summary above the card. Approval prompts stand alone. */
export const ToolSummary = createContext<readonly string[]>([]);

/** Never guess at a field or operation introduced by a newer server. */
export function toolFieldLabel(key: string): string {
  const label = `toolField.${key}`;
  return hasTranslation(label) ? t(label) : key;
}

export function toolOperationLabel(name: string, value: string): string {
  const label = `toolOperation.${name}.${value}`;
  return hasTranslation(label) ? t(label) : value;
}
