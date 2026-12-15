// Convenience methods use the same dispatcher as tools.call. The host owns
// permissions and limits, including for scripts that replace these methods.
(() => {
  const call = tools.call;
  let busy = false;
  function target(scope) {
    let point;
    async function run(action, args = {}) {
      if (busy) throw Error("await each computer action before starting another");
      busy = true;
      try {
        return JSON.parse(await call("computer_use", {...scope, action, ...args}));
      } finally {
        busy = false;
      }
    }
    function click(action, x, y) {
      if (x === undefined && y === undefined && point) [x, y] = point;
      if (x && typeof x === "object") return run(action, {ref:x.ref});
      return run(action, {x,y});
    }
    return Object.freeze({
      screenshot: () => run("screenshot"),
      zoom: (x,y,width,height) => run("screenshot", {region:{x,y,width,height}}),
      region: (x,y,width,height) => target({...scope,region:{x,y,width,height}}),
      window: window => {
        if (typeof window !== "string" || !window.trim()) throw Error("specify a window ID or title");
        return target({window});
      },
      windows: () => run("windows"),
      controls: () => run("controls"),
      focus: () => run("focus"),
      move: async (x,y) => {
        const result = await run("move",{x,y});
        point = [x,y];
        return result;
      },
      click: (x,y) => click("click",x,y),
      rightClick: (x,y) => click("right_click",x,y),
      doubleClick: (x,y) => click("double_click",x,y),
      scroll: (x,y,steps) => run("scroll",{x,y,steps}),
      drag: (x,y,toX,toY) => run("drag",{x,y,to_x:toX,to_y:toY}),
      press: key => run("key",{key}),
      type: text => run("type",{text}),
      waitForChange: (timeout_ms = 1500) => run("wait",{timeout_ms})
    });
  }
  globalThis.computer = target({});
})();
