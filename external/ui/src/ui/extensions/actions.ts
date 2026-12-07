export type ExtensionToolCallResult = Readonly<{
  content: string;
  isError: boolean;
}>;

export type ExtensionToolsAPI = {
  call: (req: {
    sessionId: string;
    name: string;
    arguments: unknown;
  }) => Promise<ExtensionToolCallResult>;
};

export type ExtensionQuestion = Readonly<{
  question: string;
  header?: string;
  options?: readonly { label: string; description?: string }[];
  multiple?: boolean;
  custom?: boolean;
}>;

export type ExtensionQuestionsAPI = {
  ask: (req: {
    sessionId: string;
    questions: readonly ExtensionQuestion[];
    timeoutMs?: number;
  }) => Promise<readonly (readonly string[])[]>;
  answer: (req: {
    sessionId: string;
    requestId: string;
    answers?: readonly (readonly string[])[];
    error?: string;
  }) => Promise<void>;
};

export function extensionActions(
  owner: string,
  sha256: string,
  signal: AbortSignal,
  request: (input: string, init?: RequestInit) => Promise<Response> = fetch,
): { tools: ExtensionToolsAPI; questions: ExtensionQuestionsAPI } {
  const post = async (path: string, body: Record<string, unknown>) => {
    signal.throwIfAborted();
    const response = await request(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ sha256, ...body }),
      signal,
    });
    if (!response.ok)
      throw new Error(`Extension action: HTTP ${response.status}`);
    return response;
  };
  return {
    tools: {
      async call(req) {
        const response = await post(
          `/coddy/extensions/${encodeURIComponent(owner)}/tools/call`,
          {
            session_id: req.sessionId,
            name: req.name,
            arguments: req.arguments,
          },
        );
        const body = (await response.json()) as {
          content?: unknown;
          is_error?: unknown;
        };
        return Object.freeze({
          content: String(body.content ?? ""),
          isError: body.is_error === true,
        });
      },
    },
    questions: {
      async ask(req) {
        const response = await post(
          `/coddy/extensions/${encodeURIComponent(owner)}/questions/ask`,
          {
            session_id: req.sessionId,
            payload: {
              questions: req.questions,
              ...(req.timeoutMs !== undefined
                ? { timeout_ms: req.timeoutMs }
                : {}),
            },
          },
        );
        const body = (await response.json()) as { answers?: unknown };
        return Array.isArray(body.answers)
          ? Object.freeze(
              body.answers.map((row) =>
                Object.freeze(Array.isArray(row) ? row.map(String) : []),
              ),
            )
          : [];
      },
      async answer(req) {
        await post(
          `/coddy/extensions/${encodeURIComponent(owner)}/questions/answer`,
          {
            session_id: req.sessionId,
            request_id: req.requestId,
            payload: {
              ...(req.answers !== undefined ? { answers: req.answers } : {}),
              ...(req.error !== undefined ? { error: req.error } : {}),
            },
          },
        );
      },
    },
  };
}
