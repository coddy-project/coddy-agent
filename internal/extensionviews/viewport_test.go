package extensionviews

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestViewportOverridesOnlySelectedCLIPanel(t *testing.T) {
	home := t.TempDir()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{"api":5,"id":"viewport-test","version":"1","name":"Viewport Test",
		"permissions":["views.render"],"views":{"entry":"main.js","panels":[
		{"id":"first","title":"First","placement":"right","renderer":{"kind":"js","handler":"list"}},
		{"id":"second","title":"Second","placement":"right","renderer":{"kind":"js","handler":"list"}}]}}`,
		"main.js": `export function activate({views,ui}) {
			views.register("list",()=>({
				render(){return ui.VirtualList("list",100)},
				range({range:{start,end}, viewport:{width,height}}){
					return {rows:Array.from({length:end-start},(_,i)=>ui.Text(width+"x"+height,{key:String(start+i)}))}
				}
			}))
		}`,
	} {
		f, err := archive.Create(name)
		check(t, err)
		_, err = f.Write([]byte(src))
		check(t, err)
	}
	check(t, archive.Close())
	install(t, home, buf.Bytes())
	cli := New(home, "cli", home, "cli")
	defer cli.Close()
	web := New(home, "web", home, "web")
	defer web.Close()

	type size struct {
		cells string
		rows  int
	}
	assert := func(h *Host, viewport Viewport, first, second size) {
		t.Helper()
		ctx := t.Context()
		if viewport.Key != "" {
			ctx = WithViewport(ctx, viewport)
		}
		frames, err := h.Step(ctx, 120, 35, nil)
		check(t, err)
		if len(frames) != 2 {
			t.Fatalf("got %d frames, want 2", len(frames))
		}
		for i, want := range []size{first, second} {
			f := frames[i]
			if f.View == nil {
				t.Fatalf("%s: missing view, error %q", f.Key, f.Error)
			}
			if got := len(f.View.Children); got != want.rows {
				t.Fatalf("%s: got %d rows, want %d", f.Key, got, want.rows)
			}
			if got := f.View.Children[0].Text; got != want.cells {
				t.Fatalf("%s: got %q cells, want %q", f.Key, got, want.cells)
			}
		}
	}
	const key = "viewport-test/first"
	defaults := size{"40x35", SidebarLines}
	assert(cli, Viewport{}, defaults, defaults)
	viewport := Viewport{Key: key, Width: 80, Height: 30}
	assert(cli, viewport, size{"80x30", 30}, defaults)
	// Geometry can be unchanged while the page budget changes.
	assert(cli, Viewport{Key: key, Width: 40, Height: 35}, size{"40x35", 35}, defaults)
	assert(cli, Viewport{}, defaults, defaults)
	assert(cli, Viewport{Key: "viewport-test/missing", Width: 80, Height: 30}, defaults, defaults)
	assert(cli, Viewport{Key: key, Width: -20, Height: -4}, size{"1x1", 1}, defaults)
	assert(cli, Viewport{Key: key, Width: 10000, Height: 10000}, size{"300x48", 48}, defaults)
	assert(web, viewport, size{"120x35", 35}, size{"120x35", 35})
}
