//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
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
		"manifest.json": `{"api":5,"id":"test-view","name":"test","version":"1","permissions":["views.render","changes.read","workspace.read"],"views":{"entry":"test.js","panels":[{"id":"demo","title":"Demo","placement":"right","events":["file.editApplied"],"renderer":{"kind":"js","handler":"demo","uses":["changes.read","workspace.read"]}}]}}`,
		"test.js":       `export function activate({views,ui}){views.register("demo",()=>{let text="OK";return {onEvent(e){text=e.data.patch},render(){return ui.Text(text)}}})}`,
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

	// The local service runs the console's views against its own event feed.
	cwd := mgr.SessionByID(res.SessionID).GetCWD()
	ipc, cleanup, err := LocalHandler(t.Context(), Options{Cfg: s.activeCfg(), Mgr: mgr, Log: slog.Default(), DefaultCWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	delete(body, "token")
	delete(body, "close")
	poll := func() {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/coddy/extensions/views", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(localipc.ConsoleCWDHeader, base64.RawURLEncoding.EncodeToString([]byte(cwd)))
		w := httptest.NewRecorder()
		ipc.ServeHTTP(w, req)
		if w.Code == 204 && body["close"] == true {
			return
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Frames) != 1 || result.Frames[0].View == nil {
			t.Fatal(w.Code, w.Body.String())
		}
		body["token"] = result.Token
	}
	poll()
	extensionviews.Edit(s.activeCfg().Paths.Home, res.SessionID, cwd, "a.tsx", "a", "b")
	poll()
	if got := result.Frames[0].View.Text; got != "- a\n+ b\n" {
		t.Fatal(got)
	}
	body["close"] = true
	poll()
}

type interruptedViewWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w interruptedViewWriter) Write([]byte) (int, error) {
	w.cancel()
	return 0, context.Canceled
}

func TestViewLeaseCapacity(t *testing.T) {
	mgr, s, _ := testHTTPServerPersist(t)
	res, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	post := func(token string, interrupt bool) *httptest.ResponseRecorder {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"session": res.SessionID, "token": token, "close": token != ""})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, "POST", "/coddy/extensions/views", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if interrupt {
			s.mux.ServeHTTP(interruptedViewWriter{w, cancel}, req)
		} else {
			s.mux.ServeHTTP(w, req)
		}
		return w
	}
	for range 33 {
		post("", true)
	}
	var leases []string
	for range 32 {
		w := post("", false)
		var lease struct{ Token string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &lease) != nil || lease.Token == "" {
			t.Fatal(w.Code, w.Body.String())
		}
		leases = append(leases, lease.Token)
	}
	if w := post("", false); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatal(w.Code)
	}
	for _, token := range leases {
		if w := post(token, false); w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
}

func TestViewLeaseReleasedOnRefreshFailure(t *testing.T) {
	for _, mode := range []string{"close", "cwd", "step"} {
		t.Run(mode, func(t *testing.T) {
			mgr, s, _ := testHTTPServerPersist(t)
			res, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			post := func(token string, cl bool, want int) string {
				t.Helper()
				data, _ := json.Marshal(map[string]any{"session": res.SessionID, "token": token, "close": cl})
				r := httptest.NewRequest("POST", "/coddy/extensions/views", bytes.NewReader(data))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.mux.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("wanted %d got %d: %s", want, w.Code, w.Body.String())
				}
				if want != 200 {
					return ""
				}
				var b struct{ Token string }
				if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || b.Token == "" {
					t.Fatal(w.Body.String())
				}
				return b.Token
			}
			dir := filepath.Join(s.activeCfg().Paths.Home, "extensions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			pref := func(data string) {
				if err := os.WriteFile(filepath.Join(dir, ".view-preferences"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for range 32 {
				token := post("", false, 200)
				if mode != "step" {
					mgr.SessionByID(res.SessionID).SetCWD(t.TempDir())
					if mode == "close" {
						post(token, true, 204)
					} else {
						post(token, false, 409)
					}
				} else {
					pref("{")
					post(token, false, 409)
					pref("{}")
				}
			}
			post(post("", false, 200), true, 204)
		})
	}
}
