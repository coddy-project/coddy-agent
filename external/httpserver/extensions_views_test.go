//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestPortableViewLeaseAndPreferences(t *testing.T) {
	mgr, s, _ := testHTTPServerPersist(t)
	res, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{"api":5,"id":"test-view","name":"test","version":"1","permissions":["views.render"],"views":{"entry":"test.js","panels":[{"id":"demo","title":"Demo","placement":"right","renderer":{"kind":"js","handler":"demo"}}]}}`,
		"test.js":       `export function activate({views,ui}){views.register("demo",()=>({render(){return ui.Text("OK")}}))}`,
	} {
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(src)); e != nil {
			t.Fatal(e)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	store := extensions.NewStore(s.activeCfg().Paths.Home)
	wrong := httptest.NewRequest("POST", "/coddy/extensions?expected_id=other", bytes.NewReader(buf.Bytes()))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, wrong)
	if w.Code != 400 {
		t.Fatalf("installed wrong target: %d", w.Code)
	}
	entry, err := store.Install(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Token  string
		Frames []extensionviews.Frame
	}
	request := func(method, path, cookie string, body map[string]any, status int) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/coddy/extensions/views"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
	}
	body := map[string]any{"session": res.SessionID}
	request("POST", "", "", body, 200)
	if result.Token == "" || len(result.Frames) != 1 || result.Frames[0].View == nil || result.Frames[0].View.Text != "OK" {
		t.Fatal(result)
	}
	body["token"] = result.Token
	request("POST", "", "different", body, 409)
	request("PUT", "/preferences", "", map[string]any{"id": entry.ID, "sha256": entry.SHA256, "contribution": "demo", "surface": "web", "visible": false}, 204)
	request("POST", "", "", body, 200)
	if len(result.Frames) != 0 {
		t.Fatal(result)
	}
	body["close"] = true
	request("POST", "", "", body, 204)
	request("POST", "", "", body, 409)
}
