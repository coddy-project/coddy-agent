export function activate({ ui, views }) {
  views.register("main", () => {
    const activity = [],
      agents = new Map();
    let percent,
      tools = 0,
      pending = 0;
    return {
      onEvent({ type, data, turnId }) {
        if (type === "usage.changed") {
          percent = Math.round((100 * data.used) / data.size);
          return;
        }
        if (type.startsWith("agent.")) {
          if (type === "agent.spawned") agents.set(data.agentId, data.name);
          else agents.delete(data.agentId);
        }
        if (type === "tool.started") tools++;
        if (type === "permission.requested") pending++;
        if (type === "permission.resolved") pending = Math.max(0, pending - 1);
        activity.unshift("#" + turnId + " " + type + " " + (data.name || ""));
        activity.length = Math.min(7, activity.length);
      },
      render() {
        return ui.Column([
          ui.Text(tools + " calls · " + pending + " pending checks"),
          ...(percent == null ? [] : [ui.Progress(percent)]),
          ui.Text("Agents: " + ([...agents.values()].join(", ") || "idle")),
          ...activity.map((line) => ui.Text(line)),
        ]);
      },
    };
  });
}
