import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useT } from "../i18n/I18nProvider";
import {
  mountedUpdateRequest,
  readUpdate,
  updateNeedsManualRestart,
  type UpdateRequest,
  type UpdateStatus,
} from "../update/api";
import { UpdateProvider } from "../update/UpdateProvider";
import type { RelayTarget } from "./api";
import type { SwarmTopology } from "./types";

type Target = { uuid: string; name: string; version: string; path: string[] };
type Snapshot = { target: Target; status: UpdateStatus };
const CHECK_INTERVAL_MS = 5 * 60_000;

export function useSwarmUpdates(
  topology: SwarmTopology | null,
  rootThroughRelay: boolean,
  relay: RelayTarget,
  refreshMap: () => void,
) {
  const [updates, setUpdates] = useState<Record<string, Snapshot>>({});
  const [selected, setSelected] = useState<Target | null>(null);
  const [restarting, setRestarting] = useState(false);
  // Topology has its own refresh cadence. Only a change to an actual update
  // target or its reported version restarts this lower-frequency reader.
  const key = JSON.stringify(
    topology
      ? (rootThroughRelay
          ? [topology.root, ...topology.nodes]
          : topology.nodes
        ).flatMap((node) => {
          const path =
            node.uuid === topology.root.uuid
              ? []
              : topology.routes[node.uuid]?.path;
          if (
            !node.online ||
            !path ||
            !path.every(
              (part) =>
                typeof part === "string" && /^[A-Za-z0-9_-]+$/.test(part),
            )
          )
            return [];
          return [
            {
              uuid: node.uuid,
              name: node.name,
              version: node.version ?? "",
              path,
            } satisfies Target,
          ];
        })
      : [],
  );
  const targets = useMemo(() => JSON.parse(key) as Target[], [key]);
  const latestTargets = useRef(targets);
  latestTargets.current = targets;
  useEffect(() => {
    const ac = new AbortController();
    const { signal } = ac;
    let inFlight = false;
    const load = async () => {
      if (inFlight || signal.aborted || document.visibilityState === "hidden")
        return;
      inFlight = true;
      let position = 0;
      const entries: [string, Snapshot][] = [];
      await Promise.all(
        Array.from({ length: Math.min(4, targets.length) }, async () => {
          while (!signal.aborted && position < targets.length) {
            const target = targets[position++]!;
            try {
              const status = await readUpdate(
                mountedUpdateRequest(relay, target.path),
                signal,
              );
              if (status) entries.push([target.uuid, { target, status }]);
            } catch {
              // Topology stays useful when an older node or a flapping mount cannot answer.
            }
          }
        }),
      );
      inFlight = false;
      if (!signal.aborted) setUpdates(Object.fromEntries(entries));
    };
    void load();
    const timer = window.setInterval(() => void load(), CHECK_INTERVAL_MS);
    return () => {
      ac.abort();
      window.clearInterval(timer);
    };
  }, [relay, targets]);

  const selectedRequest = useMemo<UpdateRequest | undefined>(() => {
    if (!selected) return undefined;
    const request = mountedUpdateRequest(relay, selected.path);
    return (path, init) => {
      if (
        init?.method === "POST" &&
        !latestTargets.current.some(
          (target) =>
            target.uuid === selected.uuid &&
            target.path.join("/") === selected.path.join("/"),
        )
      ) {
        return Promise.reject(new Error("Swarm node route changed"));
      }
      return request(path, init);
    };
  }, [relay, selected]);
  const noteStatus = useCallback(
    (status: UpdateStatus) => {
      if (selected)
        setUpdates((previous) => ({
          ...previous,
          [selected.uuid]: { target: selected, status },
        }));
    },
    [selected],
  );
  const noteRestart = useCallback(
    (value: boolean) => {
      setRestarting(value);
      refreshMap();
    },
    [refreshMap],
  );
  const advertised = targets.flatMap((target) => {
    const snapshot = updates[target.uuid];
    if (
      !snapshot ||
      snapshot.target.version !== target.version ||
      snapshot.target.path.join("/") !== target.path.join("/")
    )
      return [];
    const { status } = snapshot;
    return status.available ||
      status.phase === "installed" ||
      status.phase === "installing"
      ? [{ target, status }]
      : [];
  });

  return {
    marks: Object.fromEntries(
      advertised.map(({ target }) => [target.uuid, true]),
    ),
    reconnecting: restarting && selected ? selected.uuid : "",
    controls: (
      <SwarmUpdateControls
        advertised={advertised}
        selected={selected}
        restarting={restarting}
        onSelect={setSelected}
      />
    ),
    dialog:
      selected && selectedRequest ? (
        <UpdateProvider
          key={selected.uuid}
          target={selected.name}
          request={selectedRequest}
          openOnMount
          onClose={() => setSelected(null)}
          onStatus={noteStatus}
          onRestarting={noteRestart}
        />
      ) : null,
  };
}

function SwarmUpdateControls(props: {
  advertised: Snapshot[];
  selected: Target | null;
  restarting: boolean;
  onSelect: (target: Target) => void;
}) {
  const { t } = useT();
  if (!props.advertised.length && !props.restarting) return null;
  return (
    <ul className="swarm-update-list" aria-label={t("update.title")}>
      {props.restarting && props.selected ? (
        <li role="status">
          {props.selected.name} · {t("update.reconnecting")}
        </li>
      ) : null}
      {props.advertised
        .filter(
          ({ target }) =>
            !props.restarting || target.uuid !== props.selected?.uuid,
        )
        .map(({ target, status }) => (
          <li key={target.uuid}>
            <button
              type="button"
              className="settings-btn"
              onClick={() => props.onSelect(target)}
              disabled={props.selected !== null}
            >
              {target.name} ·{" "}
              {status.phase === "installed"
                ? t(
                    updateNeedsManualRestart(status)
                      ? "update.staged"
                      : "update.restart",
                  )
                : status.phase === "installing"
                  ? t("update.installing")
                  : t("update.availableVersion", { version: status.latest })}
            </button>
          </li>
        ))}
    </ul>
  );
}
