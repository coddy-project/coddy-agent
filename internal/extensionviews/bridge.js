globalThis.__dispatch = (() => {
  // Pure constructors. The Go host validates every return value and action.
  const element =
    (type) =>
    (children, props = {}) => ({ ...props, type, children });
  const ui = Object.freeze({
    Text: (text, props = {}) => ({ ...props, type: "text", text: String(text) }),
    Row: element("row"),
    Column: element("column"),
    Box: element("box"),
    Button: (label, action) => ({ type: "button", label, action }),
    Input: (label, action, props = {}) => ({
      ...props,
      type: "input",
      label,
      action,
    }),
    Progress: (value) => ({ type: "progress", value }),
    Sparkline: (values) => ({ type: "sparkline", values }),
    VirtualList: (id, count, renderer) => ({ type: "list", id, count, renderer }),
    Wasm: (renderer) => ({ type: "wasm", renderer }),
  });
  const handlers = new Map();
  const printResult = console.log.bind(console);
  // Stdout carries only the framed JSON result. Guest diagnostics stay private.
  const discard = () => {};
  for (const name of ["log", "info", "warn", "error", "debug"]) console[name] = discard;
  const register = (name, fn) => handlers.set(name, fn);
  let controller;
  const setup = (activate) =>
    activate(
      Object.freeze({
        ui,
        views: Object.freeze({
          register,
          invalidate() {
            /* render follows an update */
          },
        }),
      }),
    );
  return (op, payload) => {
    if (op === "activate") return setup(payload);
    if (op === "register") return payload(register);
    const { handler } = payload;
    const get = () => {
      if (!handlers.has(handler)) throw Error("missing handler");
      return handlers.get(handler);
    };
    let result;
    switch (op) {
      case "recommendation.test":
        result = get()(payload.facts);
        break;
      case "view.init":
        controller = get()(payload);
        result = controller.init?.(payload);
        break;
      case "view.event":
        result = controller.onEvent?.(payload.event);
        break;
      case "view.events":
        for (const event of payload.events) {
          if (controller.onEvent?.(event)?.then)
            throw Error("asynchronous view callbacks are unsupported");
        }
        break;
      case "view.input":
        result = controller.onInput?.(payload.input, payload);
        break;
      case "view.render":
        result = { view: controller.render(payload) };
        break;
      case "view.range":
        result = controller.range(payload);
        break;
      case "view.dispose":
        controller.dispose?.();
        break;
    }
    if (result?.then) throw Error("asynchronous view callbacks are unsupported");
    printResult(JSON.stringify(result ?? {}));
  };
})();
