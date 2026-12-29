package extensionviews

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestVirtualWindowAndBadGuest(t *testing.T) {
	home := t.TempDir()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{
    "api":5,"id":"samples","version":"1","name":"Samples",
    "permissions":["views.render","views.recommend","views.commands"],
    "views":{"entry":"main.js","panels":[
      {"id":"table","title":"Table","command":"show","placement":"abovePrompt","renderer":{"handler":"table","kind":"js"}},
      {"id":"invalid","title":"Bad","placement":"left","renderer":{"handler":"bad","kind":"js"}},
      {"id":"loop","title":"Loop","placement":"left","renderer":{"handler":"loop","kind":"js"}},
      {"id":"draft","title":"Draft","placement":"left","renderer":{"handler":"draft","kind":"js"}}
     ],"recommendations":[{
       "id":"suggest","title":"Suggest","when":{"event":"turn.completed"},
       "action":{"type":"run","command":"show","target":"samples","label":"Open"},
       "predicate":{"kind":"js","entry":"test.js","handler":"should"}
     }]}}`,
		"main.js": `export function activate({views,ui}) {
    views.register("table",()=>({
      render(){return ui.VirtualList("table",100000)},
      range({range:{start,end}}) {
        return {rows:Array.from({length:end-start},(_,i)=>ui.Text(start+i,{key:String(start+i)}))}
      }
    }))
    views.register("loop",()=>({render(){while(true){}}}))
    views.register("draft",()=>({render(){return ui.Input("Test","test",{draft:true})}}))
    views.register("bad",()=>({render(){return ui.Text("\x1b[2J")}}))
  }`,
		"test.js": `export function registerRecommendations(on){
    on("should",()=>({show:true,action:"not allowed"}))
  }`,
	} {
		f, err := archive.Create(name)
		check(t, err)
		_, err = f.Write([]byte(src))
		check(t, err)
	}
	check(t, archive.Close())
	install(t, home, buf.Bytes())
	h := New(home, "session", home, "cli")
	defer h.Close()
	first, err := h.Step(t.Context(), 40, 8, nil)
	check(t, err)
	if len(first) != 4 || first[2].Error == "" || first[3].Error == "" || first[1].Error == "" || first[1].View != nil || first[0].View == nil || len(first[0].View.Children) != 8 {
		t.Fatal(first)
	}
	wide, err := h.Step(t.Context(), 120, 16, nil)
	check(t, err)
	if len(wide[0].View.Children) != InlineLines {
		t.Fatal("hidden rows in inline list")
	}
	first = wide
	Publish(home, "session", "turn.ended", nil)
	next, err := h.Step(t.Context(), 40, 8, &Input{Key: first[0].Key, Revision: first[0].Revision, Action: Action{ID: "$scroll"}, Start: 99999})
	check(t, err)
	if len(next) != 4 || next[0].View == nil || next[0].View.Start != 99992 || next[0].View.Children[7].Key != "99999" {
		t.Fatal(next)
	}
}

func TestControllerModuleIsolationAndWorkspace(t *testing.T) {
	home := t.TempDir()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{"api":5,"id":"combined","version":"1","name":"Combined",
   "permissions":["views.render","workspace.read","changes.read"],
   "views":{"entry":"main.js","panels":[{"id":"main","title":"Combined","placement":"right",
    "events":["file.editApplied"],"renderer":{"kind":"js","handler":"main","uses":["workspace.read","changes.read"]}}]}}`,
		"main.js": `let controller = null;
    const handlers = {}, setup = true, ui = null;
    export function activate({views,ui}) {
      views.register("main",()=>({
        onEvent({data}) { controller = data.patch },
        render({files}) {
          console.log("diagnostic");
          return ui.Text(controller || files.join(","))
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
	wd := t.TempDir()
	check(t, os.WriteFile(filepath.Join(wd, "example.txt"), nil, 0600))
	h := New(home, "session", wd, "cli")
	defer h.Close()
	if got := frames(t, h, nil)[0].View.Text; got != "example.txt" {
		t.Fatal(got)
	}
	Edit(home, "session", wd, "example.txt", "old", "new")
	if got := frames(t, h, nil)[0].View.Text; got != "- old\n+ new\n" {
		t.Fatal(got)
	}
}

func TestRegionShortcut(t *testing.T) {
	for _, tc := range []struct {
		key string
		ok  bool
	}{{"", true}, {"я", true}, {"яа", false}, {"up", false}, {"\n", false}} {
		b := builder{budget: 8, width: 40, actions: map[Action]control{}}
		n := Node{Type: "draw", Label: "test", Height: 1, Regions: []Region{{ID: "open", Label: "Open", Key: tc.key, Rect: [4]int{0, 0, 1, 1}}}}
		if err := b.walk(&n, 0, "", &guest{}); (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.key, err)
		}
	}
}

func TestCLIRegionCoordinatesAndShortcut(t *testing.T) {
	c := control{target: &guest{}, rect: [4]int{4, 2, 3, 2}}
	for _, tc := range []struct {
		name string
		in   Input
		want bool
	}{
		{name: "inside", in: Input{X: 5, Y: 3}, want: true},
		{name: "outside", in: Input{X: 7, Y: 3}},
		{name: "zero shortcut", in: Input{}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.accepts(&tc.in, "cli"); got != tc.want {
				t.Errorf("accepts = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestConsoleListPhysicalHeight(t *testing.T) {
	m := &mount{}
	for _, tc := range []struct{ requested, prev, first, count int }{
		{0, 0, 0, 6}, {6, 0, 6, 6}, {12, 0, 12, 4}, {8, 12, 6, 6}, {0, 6, 0, 6},
	} {
		m.start = tc.requested
		b := builder{m: m, pageEnd: tc.prev, actions: map[Action]control{}}
		n := Node{Type: "list", Count: 16, Start: min(tc.requested, 4)}
		end := n.Start + 12
		if tc.prev > 0 {
			end = tc.prev
			n.Start = 0
		}
		for i := n.Start; i < end; i++ {
			key := strconv.Itoa(i)
			row := Node{Type: "draw", Height: 2, Key: key}
			if i%2 == 1 {
				row = Node{Type: "column", Key: key, Children: []Node{{Type: "text", Text: "line1\nline2"}}}
			}
			n.Children = append(n.Children, row)
			b.actions[Action{ID: "open", RowKey: key}] = control{target: &guest{}}
		}
		b.fitRows(&n, 12)
		if n.Start != tc.first || len(n.Children) != tc.count || len(b.actions) != tc.count {
			t.Fatalf("%+v: %d+%d, %d actions", tc, n.Start, len(n.Children), len(b.actions))
		}
		for _, row := range n.Children {
			if b.actions[Action{ID: "open", RowKey: row.Key}].target == nil {
				t.Fatal(row.Key)
			}
		}
	}
}
