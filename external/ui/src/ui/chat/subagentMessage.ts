import { childAttachmentMime } from "./childAttachments";

const HDR = "X-Coddy-Session-ID";

/** What the server did with the text: queued as steering for the running
 *  child, or admitted a resume turn for a finished one. */
export type SubagentMessageResult = {
  status: "steered" | "resumed" | string;
  session_id?: string;
  task_id?: string;
};

/**
 * POST operator text to /coddy/sessions/{id}/subagent-message, the only route
 * that accepts prompts for a delegated child session. Any 2xx is a success; a
 * refusal (400 malformed, 404 gone, 409 not steerable or not resumable) is
 * thrown as an Error carrying the server's own message so the caller shows it
 * as it stands.
 */
export async function postSubagentMessage(
  sessionId: string,
  text: string,
  files?: File[],
): Promise<SubagentMessageResult> {
  const sid = sessionId.trim();
  const attachments = await Promise.all(
    (files ?? []).map(
      (file) =>
        new Promise<{ name: string; mimeType: string; data: string }>(
          (resolve, reject) => {
            const reader = new FileReader();
            reader.onerror = () =>
              reject(reader.error ?? new Error(`Cannot read ${file.name}`));
            reader.onabort = () =>
              reject(new Error(`Cannot read ${file.name}`));
            reader.onload = () => {
              const result = reader.result;
              if (typeof result !== "string" || !result.includes(",")) {
                reject(new Error(`Cannot read ${file.name}`));
                return;
              }
              resolve({
                name: file.name,
                mimeType: childAttachmentMime(file),
                data: result.slice(result.indexOf(",") + 1),
              });
            };
            reader.readAsDataURL(file);
          },
        ),
    ),
  );
  const res = await fetch(
    `/coddy/sessions/${encodeURIComponent(sid)}/subagent-message`,
    {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        [HDR]: sid,
      },
      body: JSON.stringify({
        text,
        ...(attachments.length ? { attachments } : {}),
      }),
    },
  );
  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const body = (await res.json()) as {
        error?: { message?: unknown };
      } | null;
      const msg = body?.error?.message;
      if (typeof msg === "string" && msg.trim()) {
        message = msg.trim();
      }
    } catch {
      // A non-JSON error body leaves the status line as the message.
    }
    throw new Error(message);
  }
  try {
    return (await res.json()) as SubagentMessageResult;
  } catch {
    return { status: "" };
  }
}
