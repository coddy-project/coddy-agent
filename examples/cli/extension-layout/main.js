export function activate({ ui, views }) {
  views.register("notes", () => {
    const notes = [];
    return {
      onInput({ id, value }) {
        if (id === "add" && value) {
          notes.push(value.replace(/\s+/g, " ").slice(0, 120));
          if (notes.length > 6) notes.shift();
        }
        if (id === "undo") notes.pop();
        if (id === "clear") notes.length = 0;
      },
      render() {
        return ui.Column([
          ui.Text("Scratchpad  /  Last six notes in memory"),
          ui.Input("Add note", "add"),
          ui.Row([ui.Button("Undo", "undo"), ui.Button("Clear", "clear")]),
          ...notes.map((text, i) => ui.Text(`${i + 1}. ${text}`)),
        ]);
      },
    };
  });
}
