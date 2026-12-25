export function activate({ ui, views }) {
  views.register("main", () => {
    const history = [];
    return {
      onEvent({ data }) {
        if (data.size <= 0) return;
        history.push(Math.round((100 * data.used) / data.size));
        if (history.length > 12) history.shift();
      },
      render() {
        return ui.Row([
          ui.Text("Context " + (history.length ? history.at(-1) + "%" : "—")),
          ui.Sparkline(history),
        ]);
      },
    };
  });
}
