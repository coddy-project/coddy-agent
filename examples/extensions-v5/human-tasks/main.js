export function activate({ ui, views }) {
  views.register("main", () => ({
    render({ storage }) {
      const tasks = storage?.value || [];
      return ui.Column(
        tasks.length
          ? tasks.flatMap((title, i) => [
              ui.Text("#" + (i + 1) + " " + title),
              ui.Input("Reply to #" + (i + 1), "reply-" + i, { draft: true }),
            ])
          : [ui.Text("No open tasks")],
      );
    },
  }));
}
