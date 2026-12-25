/** Portable controller contract. No imports are needed by QuickJS at runtime. */
export type Surface = "web" | "cli";
export type Options = { key?: string; surfaces?: Surface[] };
export type Drawing = {
  type: "draw";
  label: string;
  height: number;
  commands: { op: "text"; text: string; x: number; y: number }[];
  regions?: {
    id: string;
    label: string;
    key?: string;
    rect: [number, number, number, number];
  }[];
};
export type View = Options &
  (
    | { type: "column" | "row" | "box"; children: View[] }
    | { type: "text" | "badge" | "diff" | "code"; text: string }
    | {
        type: "button" | "input";
        label: string;
        action: string;
        draft?: boolean;
      }
    | { type: "progress"; value: number }
    | { type: "sparkline"; values: number[] }
    | { type: "list"; id: string; count: number; renderer?: string }
    | { type: "wasm"; renderer: string }
    | Drawing
  );
export type Payload = {
  surface: Surface;
  viewport: { unit: "cell"; width: number; height: number };
  handler: string;
  revision: number;
  state: unknown;
  directory?: string;
  files?: string[];
  preview?: string;
  storage?: { value?: unknown };
};
export type ViewEvent = {
  type: string;
  sequence: number;
  timestamp: number;
  turnId: number;
  data: Record<string, unknown>;
};
export type Input = {
  id: string;
  key: string;
  revision: number;
  rowKey?: string;
  x?: number;
  y?: number;
  value?: string;
};
export type Controller = {
  init?(p: Payload): void;
  onEvent?(e: ViewEvent): void;
  onInput?(
    input: Input,
    p: Payload,
  ): void | { state?: unknown; directory?: string; preview?: boolean };
  render(p: Payload): View;
  range?(
    p: Payload & { listId: string; range: { start: number; end: number } },
  ): { rows: (View & { key: string })[] };
};
export type CoddyViews = {
  views: { register(name: string, create: (p: Payload) => Controller): void };
  ui: {
    Text(text: string, props?: Options): View;
    Row(children: View[], props?: Options): View;
    Column(children: View[], props?: Options): View;
    Box(children: View[], props?: Options): View;
    Button(label: string, action: string): View;
    Input(
      label: string,
      action: string,
      props?: Options & { draft?: boolean },
    ): View;
    Progress(value: number): View;
    Sparkline(values: number[]): View;
    VirtualList(id: string, count: number, renderer?: string): View;
    Wasm(renderer: string): View;
  };
};
export type Facts = {
  surface: Surface;
  outcome: "completed";
  event: "turn.completed";
  targetState: "enabled" | "absent";
  captureSources: string[];
  changes?: { files: number; uiFiles: number };
};
export type RegisterPredicate = (
  name: string,
  test: (facts: Facts) => { show: boolean; reason?: string },
) => void;
