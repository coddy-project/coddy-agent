//go:build http

package httpserver

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestLocalConsoleCWDIsPrivateAndOnlySetsNewSessions(t *testing.T) {
	mgr, public, _ := testHTTPServerPersist(t)
	public.defaultCWD = t.TempDir()
	launchCWD := t.TempDir()
	private, cleanup, err := LocalHandler(t.Context(), Options{
		Cfg: public.activeCfg(), Mgr: mgr, Log: slog.Default(), DefaultCWD: public.defaultCWD,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	for _, tc := range []struct {
		name, sid, requestedCWD, wantCWD string
		handler                          http.Handler
	}{
		{"private first turn", "sess_private_console", launchCWD, launchCWD, private},
		{"public ignores console header", "sess_public_console", launchCWD, public.defaultCWD, public.Handler()},
		{"private existing session stays in its folder", "sess_private_console", public.defaultCWD, launchCWD, private},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"agent","input":"hello","stream":true}`))
			req.Header.Set("X-Coddy-Session-ID", tc.sid)
			req.Header.Set(localipc.ConsoleCWDHeader, base64.RawURLEncoding.EncodeToString([]byte(tc.requestedCWD)))
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("response = %d: %s", w.Code, w.Body.String())
			}
			st := mgr.SessionByID(tc.sid)
			if st == nil || !session.SameWorkspacePath(st.GetCWD(), tc.wantCWD) {
				t.Fatalf("session missing or in the wrong workspace (want %s)", tc.wantCWD)
			}
		})
	}
}
