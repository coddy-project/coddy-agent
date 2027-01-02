import { useEffect, useRef, useState } from "react";
import { savedProjectsChanged } from "../chat/workspaceGroup";
import type { HistoryProject } from "./projectFilter";

export function useSavedProjects(
  enabled: boolean,
  source: string | undefined,
  request?: (path: string, init?: RequestInit) => Promise<Response>,
) {
  const requestRef = useRef(request);
  requestRef.current = request;
  const [catalog, setCatalog] = useState<{
    source: string | undefined;
    projects: HistoryProject[] | undefined;
    failed: boolean;
  }>();
  useEffect(() => {
    if (!enabled) return;
    let pending: AbortController | undefined;
    async function readProjects() {
      pending?.abort();
      const controller = new AbortController();
      pending = controller;
      try {
        const response = await (requestRef.current ?? fetch)(
          "/coddy/workspace/groups",
          {
            signal: controller.signal,
          },
        );
        if (!response.ok) throw new Error(String(response.status));
        const { groups } = await response.json();
        if (!Array.isArray(groups)) throw new Error("Invalid project list");
        if (!controller.signal.aborted) {
          setCatalog({ source, projects: groups, failed: false });
        }
      } catch {
        if (!controller.signal.aborted) {
          setCatalog((previous) => ({
            source,
            projects:
              previous?.source === source ? previous?.projects : undefined,
            failed: true,
          }));
        }
      }
    }
    void readProjects();
    window.addEventListener(savedProjectsChanged, readProjects);
    return () => {
      pending?.abort();
      window.removeEventListener(savedProjectsChanged, readProjects);
    };
  }, [enabled, source]);

  return catalog && catalog.source === source
    ? catalog
    : { projects: undefined, failed: false };
}
