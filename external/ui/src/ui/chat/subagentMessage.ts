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
): Promise<SubagentMessageResult> {
  const sid = sessionId.trim();
  const res = await fetch(
    `/coddy/sessions/${encodeURIComponent(sid)}/subagent-message`,
    {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        [HDR]: sid,
      },
      body: JSON.stringify({ text }),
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
