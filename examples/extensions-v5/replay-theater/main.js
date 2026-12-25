export function activate({ ui, views }) {
  views.register("main", () => {
    let pending = [],
      edits = [],
      index = 0;
    return {
      onEvent({ type, data }) {
        if (type === "turn.started") pending = [];
        if (type === "file.editApplied") {
          pending.push(data);
          if (pending.length > 128) pending.shift();
        }
        if (type === "turn.completed") {
          edits = pending;
          index = 0;
        }
      },
      onInput({ id }) {
        index = Math.max(
          0,
          Math.min(edits.length - 1, index + (id === "prev" ? -1 : 1)),
        );
      },
      render() {
        const edit = edits[index];
        if (!edit) return ui.Text("Waiting for a completed turn with edits");
        return ui.Column([
          ui.Text(index + 1 + " / " + edits.length + "  " + edit.path),
          {
            type: "diff",
            text: (edit.patch || "Preview unavailable").replace(
              /[\x00-\x09\x0b-\x1f\x7f-\x9f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g,
              " ",
            ),
          },
          ui.Row([ui.Button("Previous", "prev"), ui.Button("Next", "next")]),
        ]);
      },
    };
  });
}
