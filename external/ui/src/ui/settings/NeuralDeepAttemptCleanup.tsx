import {
  createContext,
  useContext,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { responseError } from "./apiError";

export function deviceAttempt(
  endpoint: string,
  started: Promise<{ login_id?: string }>,
) {
  let request: Promise<"ended" | "completed" | "unknown"> | undefined;
  return {
    cancel() {
      // Explicit cancellation and row cleanup join the same DELETE. Keep the
      // successful result, but allow retrying a transport or server error.
      return (request ??= (async () => {
        const id = await started.then(
          (result) => result.login_id,
          () => undefined,
        );
        if (!id) return "unknown";
        const response = await fetch(
          `${endpoint}/device/${encodeURIComponent(id)}`,
          {
            method: "DELETE",
            keepalive: true,
          },
        );
        if (response.status === 204 || response.status === 404) return "ended";
        if (response.status === 409) return "completed";
        throw new Error(await responseError(response));
      })().catch((error: unknown) => {
        request = undefined;
        throw error;
      }));
    },
  };
}

type DeviceAttempt = ReturnType<typeof deviceAttempt>;
type Snapshot = {
  revision: number;
  phase: "idle" | "cancelling" | "failed" | "unknown";
};

function createCleanup() {
  let snapshot: Snapshot = { revision: 0, phase: "idle" };
  let abandoned: DeviceAttempt | undefined;
  const listeners = new Set<() => void>();
  function update(phase: Snapshot["phase"], refresh = false) {
    snapshot = { phase, revision: snapshot.revision + Number(refresh) };
    for (const listen of listeners) listen();
  }
  function retry() {
    if (!abandoned || snapshot.phase === "cancelling") return;
    const attempt = abandoned;
    update("cancelling");
    void attempt.cancel().then(
      (result) => {
        abandoned = undefined;
        update(
          result === "unknown" ? "unknown" : "idle",
          result === "completed",
        );
      },
      () => update("failed"),
    );
  }
  return {
    abandon(attempt: DeviceAttempt) {
      abandoned = attempt;
      retry();
    },
    retry,
    dismissUnknown() {
      if (snapshot.phase === "unknown") update("idle", true);
    },
    getSnapshot: () => snapshot,
    subscribe(listen: () => void) {
      listeners.add(listen);
      return () => {
        listeners.delete(listen);
      };
    },
  };
}

const CleanupContext = createContext<ReturnType<typeof createCleanup> | null>(
  null,
);

export function NeuralDeepCleanupScope({ children }: { children: ReactNode }) {
  const [cleanup] = useState(createCleanup);
  return (
    <CleanupContext.Provider value={cleanup}>
      {children}
    </CleanupContext.Provider>
  );
}

export function useNeuralDeepCleanup() {
  return useContext(CleanupContext);
}

export function NeuralDeepCleanupNotice() {
  const cleanup = useNeuralDeepCleanup()!;
  const { phase } = useSyncExternalStore(
    cleanup.subscribe,
    cleanup.getSnapshot,
  );
  const { t } = useT();
  if (phase !== "failed" && phase !== "unknown") return null;
  return (
    <div>
      <p className="settings-error" role="alert">
        {t(
          phase === "failed"
            ? "neuralDeepAuth.error.cancelPrevious"
            : "neuralDeepAuth.error.unknownAttempt",
        )}
      </p>
      <button
        type="button"
        className="settings-btn"
        onClick={phase === "failed" ? cleanup.retry : cleanup.dismissUnknown}
      >
        {t(
          phase === "failed"
            ? "neuralDeepAuth.retryCancellation"
            : "neuralDeepAuth.checkStatus",
        )}
      </button>
    </div>
  );
}
