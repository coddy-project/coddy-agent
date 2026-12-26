import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type Dispatch,
  type PropsWithChildren,
  type SetStateAction,
} from "react";
import type { CanvasToken } from "../canvas/canvasTokens";
import type { QueueMode } from "./Composer";

export type CanvasComposerHost = {
  sessionId: string;
  target: HTMLElement;
  value: string;
  onChange: (value: string, caret?: number) => void;
  files: File[];
  setFiles: Dispatch<SetStateAction<File[]>>;
  tokens: readonly CanvasToken[];
  onHover: (id: string | null) => void;
  onClose: () => void;
  onSend: (mode?: QueueMode) => void;
  sending: boolean;
  hasSketch: boolean;
};

type Registration = { owner: object; host: CanvasComposerHost };
const ActiveHost = createContext<CanvasComposerHost | null>(null);
// Publishers do not subscribe to the host snapshot they are publishing.
const RegisterHost = createContext<
  ((owner: object, host: CanvasComposerHost | null) => void) | null
>(null);

export function CanvasComposerProvider({ children }: PropsWithChildren) {
  const [active, setActive] = useState<Registration | null>(null);
  const register = useCallback(
    (owner: object, host: CanvasComposerHost | null) => {
      setActive((current) => {
        if (!host) return current?.owner === owner ? null : current;
        if (current?.owner === owner && current.host === host) return current;
        return { owner, host };
      });
    },
    [],
  );
  return (
    <RegisterHost.Provider value={register}>
      <ActiveHost.Provider value={active?.host ?? null}>
        {children}
      </ActiveHost.Provider>
    </RegisterHost.Provider>
  );
}

/** Publish the active board's memoized host, or null when its tab is hidden. */
export function useCanvasComposerHost(host: CanvasComposerHost | null): void {
  const register = useContext(RegisterHost);
  const { current: owner } = useRef({});
  useLayoutEffect(() => {
    register?.(owner, host);
  }, [register, owner, host]);
  useLayoutEffect(() => () => register?.(owner, null), [register, owner]);
}

export function useActiveCanvasComposerHost(sessionId?: string) {
  const host = useContext(ActiveHost);
  return sessionId && host?.sessionId === sessionId ? host : null;
}
