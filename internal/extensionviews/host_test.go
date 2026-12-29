package extensionviews

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, home string, b []byte) extensions.Entry {
	t.Helper()
	s := extensions.NewStore(home)
	row, err := s.Install(b)
	check(t, err)
	e, err := s.SetEnabled(row.ID, row.SHA256, true)
	check(t, err)
	return e
}

// Keep the host contract tests independent of published packages.
func probe(t *testing.T, home, action, target string) extensions.Entry {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{
    "api":5,"id":"probe","name":"Probe","version":"1",
    "permissions":["views.render","views.recommend","views.commands","usage.read","workspace.read","changes.read"],
    "views":{"entry":"probe.js","panels":[{
      "id":"main","title":"Probe","command":"show","placement":"right",
      "events":["usage.changed","file.editApplied"],
      "renderer":{"kind":"js","handler":"main","uses":["usage.read","workspace.read","changes.read"]}
    }],"recommendations":[{
      "id":"offer","title":"Offer","when":{"event":"turn.completed","hasChanges":true},
      "action":{"type":"` + action + `","target":"` + target + `","command":"show"},
      "predicate":{"kind":"js","handler":"offer","entry":"predicate.js"}
    }]}}`,
		"probe.js": `export function activate({views,ui}) {
    views.register("main",()=>{
      let used=0, index=0, patches=[]
      return {
        onEvent({type,data}) {
          if(type==="usage.changed") used=data.used
          else if(data.path==="chat.tsx") patches.push(data.patch)
        },
        onInput(){index++},
        render(){return ui.Column([ui.Text(used),ui.Text(patches[index]||""),ui.Button("Next","next")])}
      }
    })
  }`,
		"predicate.js": `export function registerRecommendations(on){
    on("offer",facts=>({show:facts.changes.uiFiles>0&&facts.captureSources.includes("browser")}))
  }`,
	} {
		w, err := z.Create(name)
		check(t, err)
		_, err = io.WriteString(w, src)
		check(t, err)
	}
	check(t, z.Close())
	return install(t, home, buf.Bytes())
}

func frames(t *testing.T, h *Host, in *Input) []Frame {
	t.Helper()
	f, err := h.Step(t.Context(), 42, 10, in)
	check(t, err)
	for _, item := range f {
		if item.Error != "" {
			t.Fatalf("%s: %s", item.Key, item.Error)
		}
	}
	return f
}

func TestSurfacesAndRevocation(t *testing.T) {
	home := t.TempDir()
	s := extensions.NewStore(home)
	e := probe(t, home, "run", "probe")
	a, b := New(home, "a", home, "cli"), New(home, "a", home, "web")
	defer a.Close()
	defer b.Close()
	off := false
	check(t, s.SetViewPreference(e.ID, e.SHA256, "main", "web", &off))
	if len(frames(t, b, nil)) != 0 || len(b.mounts) != 0 {
		t.Fatal("hidden web panel loaded")
	}
	frames(t, a, nil)
	Publish(home, "a", "usage.changed", map[string]any{"used": 42, "size": 100})
	Publish(home, "b", "usage.changed", map[string]any{"used": 90, "size": 100})
	if v := frames(t, a, nil)[0].View.Children[0].Text; v != "42" {
		t.Fatal(v)
	}
	check(t, s.SetViewPreference(e.ID, e.SHA256, "main", "web", nil))
	if len(frames(t, b, nil)) != 1 {
		t.Fatal("reset")
	}
	_, err := s.SetEnabled(e.ID, e.SHA256, false)
	check(t, err)
	if len(frames(t, a, nil))+len(frames(t, b, nil)) != 0 {
		t.Fatal("revoked")
	}
}

func TestFrameDigestOnlyOnCLI(t *testing.T) {
	home := t.TempDir()
	e := probe(t, home, "run", "probe")
	cli := New(home, "cli", home, "cli")
	web := New(home, "web", home, "web")
	defer cli.Close()
	defer web.Close()
	cliFrame := frames(t, cli, nil)[0]
	webFrame := frames(t, web, nil)[0]
	if cliFrame.Digest != e.SHA256 {
		t.Errorf("CLI digest = %q, want %q", cliFrame.Digest, e.SHA256)
	}
	if webFrame.Digest != "" {
		t.Errorf("Web frame unexpectedly has digest %q", webFrame.Digest)
	}
}

func TestPortableInstallSuggestion(t *testing.T) {
	home := t.TempDir()
	probe(t, home, "installAndRun", "absent")
	h := New(home, "session", home, "web")
	defer h.Close()
	h.CaptureSources([]string{"browser"})
	frames(t, h, nil)
	Publish(home, "session", "turn.started", nil)
	Edit(home, "session", home, "app.tsx", "a", "b")
	Publish(home, "session", "turn.ended", nil)
	got := frames(t, h, nil)
	if len(got) != 2 || got[1].Offer == nil || got[1].Offer.Action.Type != "installAndRun" {
		t.Fatal(got)
	}
}

func TestReplayAndPredicate(t *testing.T) {
	home := t.TempDir()
	probe(t, home, "run", "probe")
	h := New(home, "a", home, "web")
	defer h.Close()
	h.CaptureSources([]string{"browser"})
	frames(t, h, nil)
	turn := func(path string) []Frame {
		Publish(home, "a", "turn.started", nil)
		Edit(home, "a", home, filepath.Join(home, path), "old", "new")
		Edit(home, "a", home, filepath.Join(home, path), "new", "fix")
		Publish(home, "a", "turn.ended", nil)
		return frames(t, h, nil)
	}
	if len(turn("README.md")) != 1 {
		t.Fatal("documentation triggered offer")
	}
	f := turn("chat.tsx")
	if len(f) != 2 || f[1].Offer == nil {
		t.Fatal(f)
	}
	if v := f[0].View.Children[1].Text; v != "- old\n+ new\n" {
		t.Fatal(v)
	}
	next := &Input{Key: f[0].Key, Revision: f[0].Revision, Action: Action{ID: "next"}}
	for range 2 {
		if v := frames(t, h, next)[0].View.Children[1].Text; v != "- new\n+ fix\n" {
			t.Fatal(v)
		}
	}
}

// Set CODDY_TEST_V5_ZIPS to the external catalog build directory for integration tests.
func catalogZIP(t *testing.T, id string) string {
	t.Helper()
	dir := os.Getenv("CODDY_TEST_V5_ZIPS")
	if dir == "" {
		t.Skip("set CODDY_TEST_V5_ZIPS to the directory of built API 5 packages")
	}
	return filepath.Join(dir, id+".zip")
}

func TestCompiledExamples(t *testing.T) {
	home := t.TempDir()
	for _, id := range []string{"filetree", "human-tasks", "capture", "demo-suggestion", "context-monitor", "replay-theater", "flightdeck"} {
		b, err := os.ReadFile(catalogZIP(t, id))
		check(t, err)
		install(t, home, b)
	}
	h := New(home, "session", home, "cli")
	defer h.Close()
	check(t, os.Mkdir(filepath.Join(home, "folder"), 0700))
	check(t, os.WriteFile(filepath.Join(home, "folder", "notes.txt"), []byte("hello"), 0600))
	f := frames(t, h, nil)
	if len(f) != 5 {
		t.Fatal(len(f))
	}
	tree := f[1]
	if tree.Key != "filetree/main" {
		t.Fatal(tree.Key)
	}
	child := frames(t, h, &Input{Key: tree.Key, Revision: tree.Revision, Action: Action{ID: "select", RowKey: "folder/"}})
	if child[1].View.Children[0].Text != "/folder" {
		t.Fatal("WASM input did not navigate")
	}
	file := frames(t, h, &Input{Key: tree.Key, Revision: child[1].Revision, Action: Action{ID: "select", RowKey: "notes.txt"}})
	if file[1].View.Children[2].Text != "hello" {
		t.Fatal("WASM preview missing")
	}
	rt, err := extensions.RuntimeForHome(home)
	check(t, err)
	rows, err := extensions.NewStore(home).List()
	check(t, err)
	for _, e := range rows {
		if e.ID == "human-tasks" {
			data, err := rt.InvokeSession(context.Background(), e, "tool.call", extensions.SessionContext{ID: "session"}, map[string]any{"tool": "human_tasks_assign", "arguments": map[string]string{"title": "Choose name"}}, &extensions.LocalHost{Home: home})
			check(t, err)
			if frames(t, h, nil)[3].View.Children[0].Text != "#1 Choose name" {
				t.Fatal(string(data))
			}
		}
	}
}

// Reuse the same reactor under a JS parent. The nested region owns its
// range and input callbacks. A separate instance evaluates the card.
func TestCompiledExamplesEmbedded(t *testing.T) {
	z, err := zip.OpenReader(catalogZIP(t, "filetree"))
	check(t, err)
	defer func() { _ = z.Close() }()
	wasm, err := z.Open("main.wasm")
	check(t, err)
	defer func() { _ = wasm.Close() }()
	home := t.TempDir()
	var b bytes.Buffer
	out := zip.NewWriter(&b)
	for name, src := range map[string]string{
		"manifest.json": `{
   "api":5,"id":"mixed","name":"Mixed","version":"1",
   "permissions":["views.render","views.recommend","views.commands","workspace.read","changes.read"],
   "backend":{"type":"wazero","entry":"main.wasm","abi":1},
   "views":{"entry":"main.js",
    "renderers":[{"kind":"wasm","handler":"files","uses":["workspace.read"]}],
    "panels":[{"id":"main","title":"Files","placement":"left","command":"files","renderer":{"kind":"js","handler":"main","uses":["workspace.read"]}}],
    "recommendations":[{"id":"offer","title":"See files","when":{"event":"turn.completed"},
      "action":{"type":"run","target":"mixed","command":"files","label":"Open"},
      "predicate":{"kind":"wasm","handler":"offer"}}]
   }}`,
		"main.js": `export function activate({views,ui}){views.register("main",()=>({
    render(){return ui.Box([ui.Wasm("files")])}
  }))}`,
	} {
		f, e := out.Create(name)
		check(t, e)
		_, e = f.Write([]byte(src))
		check(t, e)
	}
	f, err := out.Create("main.wasm")
	check(t, err)
	_, err = io.Copy(f, wasm)
	check(t, err)
	check(t, out.Close())
	install(t, home, b.Bytes())
	check(t, os.Mkdir(filepath.Join(home, "folder"), 0700))
	h := New(home, "session", home, "web")
	defer h.Close()
	tree := frames(t, h, nil)[0]
	Publish(home, "session", "turn.started", nil)
	Edit(home, "session", home, "notes.txt", "before", "after")
	Publish(home, "session", "turn.ended", nil)
	got := frames(t, h, &Input{Key: tree.Key, Revision: tree.Revision, Action: Action{ID: "select", RowKey: "folder/"}})
	if got[0].View.Children[0].Children[0].Text != "/folder" || len(got) != 2 || got[1].Offer == nil {
		t.Fatal(got)
	}
}

func TestRecommendationRequiresCompleteTurnAndVisibleTarget(t *testing.T) {
	home := t.TempDir()
	e := probe(t, home, "run", "probe")
	h := New(home, "s", home, "web")
	defer h.Close()
	h.CaptureSources([]string{"browser"})
	frames(t, h, nil)
	start := func() { Publish(home, "s", "turn.started", nil); Edit(home, "s", home, "chat.tsx", "a", "b") }
	finish := func() []Frame { Publish(home, "s", "turn.ended", nil); return frames(t, h, nil) }
	start()
	frames(t, h, nil)
	Publish(home, "s", "turn.started", nil)
	for range 512 {
		Publish(home, "s", "tool.started", nil)
	}
	if len(finish()) != 1 {
		t.Fatal("old UI change triggered an offer")
	}
	start()
	if len(finish()) != 2 {
		t.Fatal("missing offer")
	}
	off := false
	check(t, extensions.NewStore(home).SetViewPreference(e.ID, e.SHA256, "main", "web", &off))
	if len(frames(t, h, nil)) != 0 {
		t.Fatal("offer survived hiding its command")
	}
	start()
	if len(finish()) != 0 {
		t.Fatal("recommended a hidden command")
	}
}

func TestCompiledExamplesNavigationAndOffers(t *testing.T) {
	home, wd := t.TempDir(), t.TempDir()
	for _, id := range []string{"filetree", "capture"} {
		b, err := os.ReadFile(catalogZIP(t, id))
		check(t, err)
		install(t, home, b)
	}
	probe(t, home, "run", "filetree") // FileTree does not declare the command "show".
	check(t, os.WriteFile(filepath.Join(wd, "empty.md"), nil, 0600))
	check(t, os.Mkdir(filepath.Join(wd, "folder"), 0700))
	h := New(home, "s", wd, "web")
	defer h.Close()
	h.CaptureSources([]string{"browser"})
	tree := frames(t, h, nil)[0]
	act := func(id, row string) {
		t.Helper()
		tree = frames(t, h, &Input{Key: tree.Key, Revision: tree.Revision, Action: Action{ID: id, RowKey: row}})[0]
	}
	act("select", "empty.md")
	if tree.View.Children[2].Type != "code" {
		t.Fatal("empty file did not open")
	}
	act("close", "")
	check(t, os.Rename(filepath.Join(wd, "folder"), filepath.Join(wd, "other")))
	act("select", "folder/")
	if tree.Warning == "" || tree.View == nil {
		t.Fatal("stale directory did not retain the current screen")
	}
	act("refresh", "")
	if tree.Warning != "" || tree.View.Children[2].Children[1].Key != "other/" {
		t.Fatal("refresh failed")
	}
	Publish(home, "s", "turn.started", nil)
	Edit(home, "s", wd, "chat.tsx", "a", "b")
	Publish(home, "s", "turn.ended", nil)
	if f := frames(t, h, nil); len(f) != 3 || f[2].Key != "capture/record-demo" {
		t.Fatal(f)
	}
	h.CaptureSources(nil)
	if len(frames(t, h, nil)) != 2 {
		t.Fatal("capture without a source")
	}
	h.CaptureSources([]string{"browser"})
	Publish(home, "s", "turn.started", nil)
	Edit(home, "s", wd, "chat.tsx", "a", "b")
	Publish(home, "s", "turn.ended", nil)
	if len(frames(t, h, nil)) != 2 {
		t.Fatal("run targeted a missing command")
	}
}

func TestCompiledExamplesTasks(t *testing.T) {
	home := t.TempDir()
	b, err := os.ReadFile(catalogZIP(t, "human-tasks"))
	check(t, err)
	entry := install(t, home, b)
	rt, err := extensions.RuntimeForHome(home)
	check(t, err)
	local := &extensions.LocalHost{Home: home}
	// Both guests read the same initial value before either can write.
	var reads atomic.Int32
	both := make(chan struct{})
	// Compile outside the deadline that protects the two-reader barrier.
	check(t, rt.PrepareView(t.Context(), entry))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	host := extensions.HostFunc(func(ctx context.Context, r extensions.HostRequest) (json.RawMessage, error) {
		value, err := local.Call(ctx, r)
		if r.Operation == "kv.get" {
			if reads.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return value, err
	})
	call := func(tool, title string) string {
		data, err := rt.InvokeSession(ctx, entry, "tool.call", extensions.SessionContext{ID: "s"}, map[string]any{"tool": "human_tasks_" + tool, "arguments": map[string]string{"title": title}}, host)
		if err != nil {
			return err.Error()
		}
		return string(data)
	}
	results := make(chan string, 2)
	for _, title := range []string{"one", "two"} {
		go func() { results <- call("assign", title) }()
	}
	for range 2 {
		if result := <-results; !strings.Contains(result, "Open tasks:") {
			t.Error(result)
		}
	}
	list := call("list", "")
	if !strings.Contains(list, "one") || !strings.Contains(list, "two") {
		t.Fatal(list)
	}
	for _, title := range []string{"two", "three", "four", "five"} {
		if got := call("assign", title); !strings.Contains(got, title) {
			t.Fatal(got)
		}
	}
	if got := call("assign", "six"); !strings.Contains(got, `"is_error":true`) {
		t.Fatal(got)
	}
	if got := call("withdraw", "two"); strings.Contains(got, "two") || !strings.Contains(got, "five") {
		t.Fatal(got)
	}
	if got := call("assign", "six"); !strings.Contains(got, "six") {
		t.Fatal(got)
	}
}

func TestCompiledExamplesReplayGap(t *testing.T) {
	home := t.TempDir()
	data, err := os.ReadFile(catalogZIP(t, "replay-theater"))
	check(t, err)
	install(t, home, data)
	h := New(home, "session", home, "cli")
	defer h.Close()
	frames(t, h, nil)
	turn := func(name string, n int) *Node {
		Publish(home, "session", "turn.started", nil)
		for range n {
			Publish(home, "session", "tool.started", nil)
		}
		Edit(home, "session", home, name, "before", "after")
		Publish(home, "session", "turn.ended", nil)
		return frames(t, h, nil)[0].View
	}
	if v := turn("first.go", 0); len(v.Children) == 0 || !strings.Contains(v.Children[0].Text, "first.go") {
		t.Fatal(v)
	}
	// Evict the second turn start while keeping the edit and completion.
	if v := turn("second.go", 512); v.Type != "text" || !strings.Contains(v.Text, "incomplete") {
		t.Fatal(v)
	}
	if v := turn("third.go", 0); len(v.Children) == 0 || v.Children[0].Text != "1 / 1  third.go" {
		t.Fatal(v)
	}
}

func TestCompiledExamplesRejectWithdrawnTask(t *testing.T) {
	home := t.TempDir()
	data, err := os.ReadFile(catalogZIP(t, "human-tasks"))
	check(t, err)
	entry := install(t, home, data)
	rt, err := extensions.RuntimeForHome(home)
	check(t, err)
	call := func(tool, title string) {
		b, err := rt.InvokeSession(t.Context(), entry, "tool.call", extensions.SessionContext{ID: "s"}, map[string]any{"tool": "human_tasks_" + tool, "arguments": map[string]string{"title": title}}, &extensions.LocalHost{Home: home})
		check(t, err)
		if !strings.Contains(string(b), "Open tasks:") {
			t.Fatal(string(b))
		}

	}
	call("assign", "Approve")
	call("assign", "Reject")
	h := New(home, "s", home, "web")
	defer h.Close()
	f := frames(t, h, nil)[0]

	in := Input{Key: f.Key, Revision: f.Revision, Action: Action{ID: f.View.Children[1].Action}, Value: "Yes"}
	call("withdraw", "Approve")
	f = frames(t, h, &in)[0]
	if f.View.Children[1].Action == in.ID || !strings.Contains(f.View.Children[1].Label, "Reject") {
		t.Fatal("ambiguous action after withdrawal")
	}
	if in.Handled {
		t.Error("accepted a reply to the withdrawn task")
	}
}

func TestCompiledExamplesReplayEvictedEdit(t *testing.T) {
	home := t.TempDir()
	data, err := os.ReadFile(catalogZIP(t, "replay-theater"))
	check(t, err)
	install(t, home, data)
	h := New(home, "s", home, "web")
	defer h.Close()
	frames(t, h, nil)
	Publish(home, "s", "turn.started", nil)
	frames(t, h, nil)
	Edit(home, "s", home, "one.go", "a", "b")
	for range 512 {
		Publish(home, "s", "tool.started", nil)
	}
	Edit(home, "s", home, "two.go", "a", "b")
	Publish(home, "s", "turn.ended", nil)
	v := frames(t, h, nil)[0].View
	if v.Type != "text" || !strings.Contains(v.Text, "incomplete") {
		t.Errorf("a gap inside one turn showed %q instead of an incomplete history", v.Text)
	}
}

func TestRecommendationWaitsForObservedTurnStart(t *testing.T) {
	home := t.TempDir()
	probe(t, home, "run", "probe")
	for _, existing := range []bool{false, true} {
		if existing {
			watcher := New(home, "s", home, "cli")
			defer watcher.Close()
		}
		Publish(home, "s", "turn.started", nil)
		h := New(home, "s", home, "web")
		defer h.Close()
		h.CaptureSources([]string{"browser"})
		frames(t, h, nil)
		Edit(home, "s", home, "chat.tsx", "a", "b")
		Publish(home, "s", "turn.ended", nil)
		for _, f := range frames(t, h, nil) {
			if f.Offer != nil {
				t.Errorf("offer %s on turn=%d incomplete=%v without seen turn.started", f.Key, h.turn, h.incomplete)
			}
		}

		Publish(home, "s", "turn.started", nil)
		Edit(home, "s", home, "chat.tsx", "b", "c")
		Publish(home, "s", "turn.ended", nil)
		if len(frames(t, h, nil)) != 2 {
			t.Fatal("complete turn did not trigger an offer")
		}
	}
}

func TestCompiledExamplesFlightdeckGap(t *testing.T) {
	home := t.TempDir()
	data, err := os.ReadFile(catalogZIP(t, "flightdeck"))
	check(t, err)
	install(t, home, data)
	h := New(home, "s", home, "web")
	defer h.Close()
	snapshot := func() string {
		parts := []string{}
		for _, row := range frames(t, h, nil)[0].View.Children {
			parts = append(parts, row.Text)
		}
		return strings.Join(parts, " | ")
	}
	snapshot()
	emit := func(kind string) {
		Publish(home, "s", kind, map[string]any{"name": "worker", "agentId": "id", "call_id": "c"})
	}
	emit("turn.started")
	emit("agent.spawned")
	emit("permission.requested")
	if v := snapshot(); !strings.Contains(v, "worker") {
		t.Fatal(v)
	}
	emit("permission.answered")
	emit("agent.completed")
	emit("turn.ended")
	// A sleeping browser tab can skip several turns made in another client.
	for range 3 {
		emit("turn.started")
		emit("turn.ended")
	}
	current := snapshot()
	if !strings.Contains(current, "incomplete") {
		t.Fatal(current)
	}
	emit("turn.started")
	emit("turn.ended")
	current = snapshot()

	if strings.Contains(current, "Agents: worker") || strings.Contains(current, "1 pending") {
		t.Error("resolved activity persisted after feed eviction")
	}
}
