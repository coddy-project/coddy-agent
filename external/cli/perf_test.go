//go:build cli

package cli

import (
	"strconv"
	"testing"

	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func BenchmarkConsolePanelLayout(b *testing.B) {
	root := &views.Node{Type: "column"}
	for i := range 20 {
		row := views.Node{Type: "row"}
		for j := range 4 {
			row.Children = append(row.Children, views.Node{Type: "button", Label: "Select", Action: strconv.Itoa(4*i + j)})
		}
		root.Children = append(root.Children, row)
	}
	for _, mouse := range []bool{false, true} {
		b.Run("mouse="+strconv.FormatBool(mouse), func(b *testing.B) {
			p := consolePanels{mouse: mouse, frames: []views.Frame{{Key: "desk/main", Revision: 1, Placement: "abovePrompt", View: root}}}
			area := panelArea{p: &p, position: "above"}
			b.ReportAllocs()
			for b.Loop() {
				area.Render(100)
			}
		})
	}
}
