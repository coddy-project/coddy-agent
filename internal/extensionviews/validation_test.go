package extensionviews

import (
	"archive/zip"
	"bytes"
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
