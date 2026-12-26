import {
  useMemo,
  useState,
  useSyncExternalStore,
  useRef,
  type CSSProperties,
  type ReactNode,
} from "react";
import { usePortableViews } from "./PortableViews";
import { SlotGlyph } from "./SlotIcon";
import { Chevron } from "../components/Chevron";
import { FilePreview } from "../files/FilePreview";
import { useExtensions } from "./ExtensionsProvider";
import {
  slotItems,
  type SlotContext,
  type SlotName,
  type SlotItem,
  type SlotAction,
} from "./slots";
import type { ExtensionRuntime } from "./runtime";

type Row = ExtensionRuntime["slots"]["rows"][number];
type Tab = { row: Row; items: readonly SlotItem[] };
type Commands = Partial<Record<Extract<SlotAction, string>, () => void>> & {
  session?: ((id: string) => void) | undefined;
};
type Inputs = {
  ctx: SlotContext;
  commands: Commands;
  activity: number;
  select: (key: string) => void;
};
const empty: Row[] = [];
const idle = () => () => {};

export function useExtensionSlots(
  context: SlotContext,
  commands: Commands,
  activity: number,
  draft: (s: string) => void = () => {},
) {
  const runtime = useExtensions()?.runtime;
  const rows = useSyncExternalStore(
    runtime?.subscribe ?? idle,
    () => runtime?.slots?.rows ?? empty,
    () => empty,
  );
  const [selected, setSelected] = useState<Partial<Record<SlotName, string>>>(
    {},
  );
  const {
    sessionId,
    title,
    workspace,
    branch,
    generating,
    runningTasks,
    changes,
  } = context;
  const tabs = useMemo(() => {
    if (!rows.length) return [];
    const common = {
      sessionId,
      title,
      workspace,
      branch,
      generating,
      runningTasks,
    };
    const files = Object.freeze(
      changes.map(({ path, status, additions, deletions }) =>
        Object.freeze({ path, status, additions, deletions }),
      ),
    );
    const list: Tab[] = [];
    for (const row of rows) {
      if (row.api.signal.aborted) continue;
      try {
        const items = slotItems(
          row,
          Object.freeze({
            ...common,
            changes: row.readFiles ? files : Object.freeze([]),
          }),
          row.readFiles,
        );
        if (items.length) list.push({ row, items });
      } catch (error) {
        console.warn("Extension slot unavailable", row.key, error);
      }
    }
    return list.sort(
      (a, b) =>
        (a.row.weight ?? 0) - (b.row.weight ?? 0) ||
        a.row.owner.localeCompare(b.row.owner),
    );
  }, [
    rows,
    sessionId,
    title,
    workspace,
    branch,
    generating,
    runningTasks,
    changes,
  ]);
  const portable = usePortableViews(sessionId, draft, (slot, key) =>
    setSelected((prev) => ({ ...prev, [slot]: key })),
  );
  const all = [...tabs, ...portable];
  const group = (slot: SlotName) => all.filter((tab) => tab.row.slot === slot);
  const inputs: Inputs = {
    ctx: context,
    commands,
    activity,
    select: (key) => {
      const slot = all.find((t) => t.row.key === key)?.row.slot;
      if (slot) setSelected((prev) => ({ ...prev, [slot]: key }));
    },
  };
  const current = (slot: SlotName) =>
    group(slot).find((t) => t.row.key === selected[slot]) ?? group(slot)[0];
  function region(slot: SlotName, fallback?: ReactNode) {
    const entries = group(slot);
    if (!entries.length) return fallback ?? null;
    if (slot === "workspace.left" || slot === "workspace.right") {
      return (
        <Side
          key={slot}
          side={slot === "workspace.left" ? "left" : "right"}
          entries={entries}
          active={current(slot)!}
          inputs={inputs}
        />
      );
    }
    return (
      <div className="ext-region" data-slot={slot}>
        {entries.map((tab) => (
          <section aria-label={tab.row.title} key={tab.row.key}>
            {"portable" in tab ? (
              tab.portable
            ) : (
              <Items tab={tab} inputs={inputs} />
            )}
          </section>
        ))}
      </div>
    );
  }
  return { region };
}

function Side({
  side,
  entries,
  active,
  inputs,
}: {
  side: "left" | "right";
  entries: (Tab | ReturnType<typeof usePortableViews>[number])[];
  active: Tab | ReturnType<typeof usePortableViews>[number];
  inputs: Inputs;
}) {
  const [width, resize] = useState<number>();
  const [mobile, open] = useState(false);
  const sideRef = useRef<HTMLElement>(null);
  const start = useRef({ x: 0, width: 0 });
  const px = width ?? active.row.width ?? (side === "left" ? 255 : 320);
  const adjust = (n: number) => resize(Math.min(900, Math.max(180, n)));
  const direction = side === "left" ? 1 : -1;
  return (
    <aside
      ref={sideRef}
      className={"ext-side ext-side-" + side}
      aria-label={active.row.title}
      data-open={mobile}
      style={{ "--slot-width": px + "px" } as CSSProperties}
    >
      <div className="ext-tabs">
        {entries.map(({ row }) => (
          <button
            type="button"
            aria-pressed={active.row.key === row.key}
            key={row.key}
            onClick={() => {
              inputs.select(row.key);
              open(true);
            }}
          >
            {row.title}
          </button>
        ))}
        <button
          className="ext-fold"
          type="button"
          aria-label={active.row.title}
          aria-expanded={mobile}
          onClick={() => open(!mobile)}
        >
          {mobile ? "−" : "+"}
        </button>
      </div>
      {"portable" in active ? (
        <div key={active.row.key} className="ext-side-content">
          {active.portable}
        </div>
      ) : (
        <SideItems key={active.row.key} tab={active} inputs={inputs} />
      )}
      <div
        role="separator"
        aria-label={active.row.title}
        aria-orientation="vertical"
        aria-valuemin={180}
        aria-valuemax={900}
        aria-valuenow={px}
        tabIndex={0}
        className="ext-grip"
        onKeyDown={(event) => {
          if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
            event.preventDefault();
            adjust(px + direction * (event.key === "ArrowLeft" ? -16 : 16));
          }
        }}
        onPointerDown={(event) => {
          event.currentTarget.setPointerCapture(event.pointerId);
          start.current = {
            x: event.clientX,
            width: sideRef.current?.clientWidth ?? px,
          };
        }}
        onPointerMove={(event) => {
          if (event.currentTarget.hasPointerCapture(event.pointerId))
            adjust(
              start.current.width +
                (event.clientX - start.current.x) * direction,
            );
        }}
      />
    </aside>
  );
}

function filtered(items: readonly SlotItem[], query: string): SlotItem[] {
  const matches = (s: string) => s.toLowerCase().includes(query);
  const visible: SlotItem[] = [];
  for (const item of items) {
    if (item.type === "group") {
      const children = matches(item.title)
        ? item.items
        : filtered(item.items, query);
      if (children.length || matches(item.title))
        visible.push({ ...item, items: children, collapsed: false });
    } else if (item.type === "button" && matches(item.label)) {
      visible.push(item);
    }
  }
  return visible;
}

function SideItems({ tab, inputs }: { tab: Tab; inputs: Inputs }) {
  const [value, setValue] = useState("");
  const search = tab.row.search;
  const query = search && value.trim().toLowerCase();
  const items = query ? filtered(tab.items, query) : tab.items;
  return (
    <>
      {search && (
        <input
          className="ext-filter"
          type="search"
          aria-label={search.placeholder}
          placeholder={search.placeholder}
          value={value}
          onChange={(event) => setValue(event.target.value)}
        />
      )}
      <div className="ext-side-content" key={query ? "matches" : "all"}>
        {!items.length && search ? (
          <span className="ext-muted">{search.empty}</span>
        ) : (
          <Items tab={{ ...tab, items }} inputs={inputs} />
        )}
      </div>
    </>
  );
}

function Items({ tab, inputs }: { tab: Tab; inputs: Inputs }) {
  const { row, items } = tab;
  const { sessionId } = inputs.ctx;
  const run = async (action: SlotAction) => {
    if (row.api.signal.aborted) return;
    try {
      if (typeof action === "function") await action();
      else if (typeof action === "string") inputs.commands[action]?.();
      else if ("session" in action) inputs.commands.session?.(action.session);
      else {
        action.prepare?.();
        if (!row.api.signal.aborted)
          inputs.select(row.owner + "/" + action.tab);
      }
    } catch (error) {
      console.warn("Extension slot action failed", row.key, error);
    }
  };
  return (
    <>
      {items.map((item, i) => {
        switch (item.type) {
          case "button":
            return (
              <button
                key={i}
                type="button"
                disabled={
                  !!item.disabled ||
                  (typeof item.action === "string" &&
                    !inputs.commands[item.action])
                }
                aria-pressed={
                  item.active === undefined ? undefined : !!item.active
                }
                onClick={() => void run(item.action)}
              >
                {item.icon && <SlotGlyph name={item.icon} />}
                <span title={item.label}>{item.label}</span>
                {item.detail && <small>{item.detail}</small>}
              </button>
            );
          case "text":
            return item.tone === "heading" ? (
              <strong key={i}>{item.text}</strong>
            ) : (
              <span
                key={i}
                className={item.tone === "muted" ? "ext-muted" : ""}
              >
                {item.text}
              </span>
            );
          case "group":
            return (
              <details key={item.title + i} open={!item.collapsed}>
                <summary>
                  <Chevron />
                  {item.icon && <SlotGlyph name={item.icon} />}
                  <span title={item.title}>{item.title}</span>
                  {item.create && (
                    <button
                      className="ext-create"
                      type="button"
                      title={item.create.label}
                      aria-label={item.create.label}
                      onClick={(event) => {
                        event.preventDefault();
                        void run(item.create!.run);
                      }}
                    >
                      <SlotGlyph name="plus" />
                    </button>
                  )}
                </summary>
                <Items tab={{ row, items: item.items }} inputs={inputs} />
              </details>
            );
          case "progress":
            return (
              <label key={i}>
                {item.label} <progress value={item.value} max={item.max} />
              </label>
            );
          case "code":
            return (
              <pre key={i}>
                <code>{item.text}</code>
              </pre>
            );
          case "file":
            return sessionId ? (
              <div className="ext-file" key={sessionId + "/" + item.path + i}>
                <FilePreview
                  sessionId={sessionId}
                  path={item.path}
                  line={item.line ?? 1}
                  wrap
                  previewOnly
                  preview={false}
                  epoch={0}
                  activity={inputs.activity}
                />
              </div>
            ) : null;
        }
      })}
    </>
  );
}
