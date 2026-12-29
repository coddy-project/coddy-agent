package extensionviews

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func activityHost(t testing.TB) *Host {
	t.Helper()
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for name, src := range map[string]string{
		"manifest.json": `{"api":5,"id":"activity","name":"Activity","version":"1","permissions":["views.render","usage.read"],"views":{"entry":"view.js","panels":[{"id":"main","title":"Usage","placement":"right","events":["usage.changed","history.gap"],"renderer":{"kind":"js","handler":"usage","uses":["usage.read"]}}]}}`,
		"view.js": `export function activate({views,ui}) {
            let last = 0, count = 0;
            views.register("usage", () => ({
                onEvent(e) { if (e.type === "usage.changed") { last = e.data.used; count++ } },
                render() { return ui.Column([ui.Text(last), ui.Text(count),ui.Button("Go","go"),
                    {type:"draw",height:3,label:"Map",regions:[{id:"hit",label:"Hit",rect:[2,1,3,2]}]}]) }
            }))
        }`,
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	s := extensions.NewStore(home)
	e, err := s.Install(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetEnabled(e.ID, e.SHA256, true); err != nil {
		t.Fatal(err)
	}
	h := New(home, "s", home, "web")
	t.Cleanup(h.Close)
	return h
}

func BenchmarkPanelRefresh(b *testing.B) {
	for _, n := range []int{0, 512} {
		name := "idle"
		if n != 0 {
			name = "burst512"
		}
		b.Run(name, func(b *testing.B) {
			h := activityHost(b)
			step := func() *Node {
				f, err := h.Step(b.Context(), 42, 10, nil)
				if err != nil || len(f) != 1 || f[0].View == nil {
					b.Fatalf("%v: %+v", err, f)
				}
				return f[0].View
			}
			step()
			b.ReportAllocs()
			for b.Loop() {
				for i := range n {
					Publish(h.key.home, "s", "usage.changed", map[string]any{"used": i, "size": 1000})
				}
				if v := step(); n > 0 && v.Children[0].Text != "511" {
					b.Fatal(v)
				}
			}
		})
	}
}
