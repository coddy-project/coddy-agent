import { taskDescription } from "../tasks/transcriptTask";

export type SpawnAgentDetails = {
  agent: string;
  prompt: string;
  files?: string;
  description: string;
  resume: boolean;
  model?: string;
  reasoning?: string;
  timeoutSeconds?: number;
};

/** Return null for incomplete history previews so the caller can fetch full args. */
export function parseSpawnAgentArgs(raw?: string): SpawnAgentDetails | null {
  if (!raw) return null;
  try {
    const value = JSON.parse(raw);
    if (typeof value?.agent !== "string" || !value.agent.trim()) return null;
    const resume =
      typeof value.resume === "string" && value.resume.trim() !== "";
    if (!resume && typeof value.prompt !== "string") return null;
    const prompt = typeof value.prompt === "string" ? value.prompt : "";
    const noPrompt = resume && !prompt.trim();
    return {
      agent: value.agent.trim(),
      prompt: noPrompt ? "" : prompt,
      resume,
      ...(noPrompt && Array.isArray(value.files)
        ? {
            files: value.files
              .filter((file: unknown) => typeof file === "string")
              .join("\n"),
          }
        : {}),
      description: taskDescription(value.description),
      ...(typeof value.model === "string" && value.model.trim()
        ? { model: value.model.trim() }
        : {}),
      ...(typeof value.reasoning === "string" && value.reasoning.trim()
        ? { reasoning: value.reasoning.trim() }
        : {}),
      ...(typeof value.timeout_seconds === "number" &&
      Number.isFinite(value.timeout_seconds) &&
      value.timeout_seconds > 0
        ? { timeoutSeconds: value.timeout_seconds }
        : {}),
    };
  } catch {
    return null;
  }
}
