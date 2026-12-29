//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
)

func TestPortableViewLeaseAndPreferences(t *testing.T) {
	mgr, s, _ := testHTTPServerPersist(t)
	res, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cwd := mgr.SessionByID(res.SessionID).GetCWD()
	consoleHeader := base64.RawURLEncoding.EncodeToString([]byte(cwd))
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{"api":5,"id":"test-view","name":"test","version":"1","permissions":["views.render","changes.read","workspace.read"],"views":{"entry":"test.js","panels":[{"id":"demo","title":"Demo","placement":"right","events":["file.editApplied"],"renderer":{"kind":"js","handler":"demo","uses":["changes.read","workspace.read"]}}]}}`,
		"test.js":       `export function activate({views,ui}){views.register("demo",()=>{let text="";return {onEvent(e){text=e.data.patch},render({viewport:{width,height}}){return ui.Text(text||width+"x"+height)}}})}`,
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
	request := func(method, path string, body map[string]any, status int) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/coddy/extensions/views"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(localipc.ConsoleCWDHeader, consoleHeader)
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
	viewport := extensionviews.Viewport{Key: "test-view/demo", Width: 56, Height: 27}
	body := map[string]any{"session": res.SessionID, "viewport": viewport}
	request("POST", "", body, 200)
	if result.Token == "" || len(result.Frames) != 1 || result.Frames[0].View == nil || result.Frames[0].View.Text != "10x1" || result.Frames[0].Digest != "" {
		t.Fatal(result)
	}
	body["token"] = result.Token
	body["viewport"] = "ignored on the public listener"
	request("POST", "", body, 200)
	request("PUT", "/preferences", map[string]any{"id": entry.ID, "sha256": entry.SHA256, "contribution": "demo", "surface": "web", "visible": false}, 204)
	request("POST", "", body, 200)
	if len(result.Frames) != 0 {
		t.Fatal(result)
	}
	body["close"] = true
	request("POST", "", body, 204)
	request("POST", "", body, 409)

	// The local service runs the console's views against its own event feed.
	ipc, cleanup, err := LocalHandler(t.Context(), Options{Cfg: s.activeCfg(), Mgr: mgr, Log: slog.Default(), DefaultCWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	ipcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(localipc.ConsoleCWDHeader, consoleHeader)
		ipc.ServeHTTP(w, r)
	}))
	defer ipcServer.Close()
	attached, err := remote.NewHandler(remote.Options{BaseURL: ipcServer.URL, LocalCWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()
	frames, token, err := attached.PortableViews(extensionviews.WithViewport(t.Context(), viewport), res.SessionID, "", 120, 35, nil, false)
	if err != nil || len(frames) != 1 || frames[0].View == nil {
		t.Fatalf("attached viewport: frames=%+v err=%v", frames, err)
	}
	if f := frames[0]; f.View.Text != "56x27" || f.Digest != entry.SHA256 {
		t.Fatalf("attached viewport: got %q, digest %q", f.View.Text, f.Digest)
	}
	frames, token, err = attached.PortableViews(t.Context(), res.SessionID, token, 120, 35, nil, false)
	if err != nil || len(frames) != 1 || frames[0].View == nil || frames[0].View.Text != "40x35" {
		t.Fatalf("restoring attached viewport: frames=%+v err=%v", frames, err)
	}
	if _, _, err := attached.PortableViews(t.Context(), res.SessionID, token, 0, 0, nil, true); err != nil {
		t.Fatal(err)
	}
	delete(body, "viewport")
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
		req.Header.Set(localipc.ConsoleCWDHeader, consoleHeader)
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

func TestViewLeaseIgnoresPreferenceCookiesButBindsCredentials(t *testing.T) {
	mgr, s, _ := testHTTPServerPersist(t)
	chat, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.SetExtraAuthTokens([]string{"test-bearer"})
	if err := s.SetExtraLogin("operator", "test-password"); err != nil {
		t.Fatal(err)
	}
	account := s.loginPolicyNow().account
	issue := func() string {
		t.Helper()
		value, _, err := s.sessions.Issue(account.user, account.fingerprint(), 0)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	first, second := issue(), issue()
	var lease struct{ Token string }
	post := func(token, session, preferences, bearer, fetchSite string, closeLease bool, want int) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"session": chat.SessionID, "token": token, "close": closeLease})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/coddy/extensions/views", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-Fetch-Site", fetchSite)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if preferences != "" {
			r.Header.Set("Cookie", preferences)
		}
		if session != "" {
			r.AddCookie(sessionCookie(r, session, 0))
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("wanted %d got %d: %s", want, w.Code, w.Body.String())
		}
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &lease); err != nil || lease.Token == "" {
				t.Fatalf("invalid lease: %s (%v)", w.Body.String(), err)
			}
			if token != "" && token != lease.Token {
				t.Fatal("refresh changed the lease token")
			}
		}
	}
	post("", first, "coddy_llm_model=old; coddy_ui_theme=dark", "", "same-origin", false, http.StatusOK)
	token := lease.Token
	defer post(token, first, "coddy_llm_model=old; coddy_ui_theme=dark", "", "same-origin", true, http.StatusNoContent)
	post(token, second, "", "", "same-origin", false, http.StatusConflict)
	post(token, "", "", "test-bearer", "same-origin", false, http.StatusConflict)
	post(token, "", "", "", "same-origin", false, http.StatusUnauthorized)
	post(token, first, "", "", "cross-site", false, http.StatusForbidden)
	post(token, first, "coddy_ui_lang=ru; coddy_ui_theme=light; coddy_llm_model=new", "", "same-origin", false, http.StatusOK)
}

func TestViewLeaseAuthIncludesEveryAuthenticationCookie(t *testing.T) {
	for family, cookieName := range map[string]func(*http.Request) string{
		"password": sessionCookieName,
		"telegram": tgSessionCookieName,
		"browser":  browserSessionCookieName,
		"oidc":     func(*http.Request) string { return oidcSessionCookie },
	} {
		t.Run(family, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/coddy/extensions/views", nil)
			r.Header.Add("Cookie", "coddy_llm_model=old")
			without := viewLeaseAuth(r)
			r.Header.Add("Cookie", cookieName(r)+"="+strings.Repeat("a", 43))
			first := viewLeaseAuth(r)
			if without == first {
				t.Fatal("authentication cookie did not affect the lease identity")
			}
			r.Header.Set("Cookie", cookieName(r)+"="+strings.Repeat("a", 43)+"; coddy_llm_model=new")
			if viewLeaseAuth(r) != first {
				t.Fatal("reordered or changed preference cookies affected the lease identity")
			}
			r.Header.Set("Cookie", cookieName(r)+"="+strings.Repeat("b", 43)+"; coddy_llm_model=new")
			if viewLeaseAuth(r) == first {
				t.Fatal("replacement authentication cookie did not affect the lease identity")
			}
		})
	}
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

func TestIdleConsoleDoesNotReserveViewLease(t *testing.T) {
	mgr, s, _ := testHTTPServerPersist(t)
	cwd := t.TempDir()
	chat, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), localConsoleCWDKey{}, cwd)
	payload, err := json.Marshal(map[string]string{"session": chat.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/coddy/extensions/views", bytes.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("idle console: %d %s", w.Code, w.Body.String())
	}
}
