//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const cursorAuthPath = "/coddy/providers/{name}/cursor-auth"

func (s *Server) registerCursorAuthRoutes() {
	s.mux.HandleFunc("GET "+cursorAuthPath, s.cursorAuthGet)
	s.mux.HandleFunc("POST "+cursorAuthPath+"/usage", s.cursorTeamUsagePost)
	s.mux.HandleFunc("DELETE "+cursorAuthPath, s.cursorAuthDelete)
	s.mux.HandleFunc("POST "+cursorAuthPath+"/device", s.cursorLoginPost)
	s.mux.HandleFunc("GET "+cursorAuthPath+"/device/{loginID}", s.cursorLoginPoll)
	s.mux.HandleFunc("DELETE "+cursorAuthPath+"/device/{loginID}", s.cursorLoginCancel)
}

type cursorLoginAttempt struct {
	*codexAuthLoginAttempt
	done chan struct{}
}

func (s *Server) resolveCursorAuth(w http.ResponseWriter, r *http.Request) (string, config.ProviderConfig, bool) {
	name, p, ok := s.resolveSignInProvider(w, r.PathValue("name"), config.CursorProviderType)
	if !ok {
		return name, p, false
	}
	if proxy := r.URL.Query()["proxy"]; len(proxy) > 0 {
		if err := applySignInProxy(&p, &proxy[0]); err != nil {
			writeCoddyConfigErr(w, 400, err.Error())
			return name, p, false
		}
	}
	return name, p, true
}

func writeCursorAuthStatus(w http.ResponseWriter, ctx context.Context, p config.ProviderConfig) {
	w.Header().Set("Cache-Control", "no-store")
	connected, email, err := cursorAccount(ctx, p)
	if err != nil {
		writeCoddyConfigErr(w, 502, err.Error())
		return
	}
	source := "none"
	if connected {
		source = "cli"
	}
	out := map[string]any{"ok": true, "connected": connected, "authenticated": connected, "source": source}
	if email != "" {
		out["email"] = email
	}
	writeCodexAuthJSON(w, 200, out)
}

func (s *Server) cursorAuthGet(w http.ResponseWriter, r *http.Request) {
	_, p, ok := s.resolveCursorAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cursorCommandTimeout)
	defer cancel()
	writeCursorAuthStatus(w, ctx, p)
}

// The default Cursor CLI profile belongs to the server's OS user, not a row.
// A newer login or a logout waits for the previous CLI process to actually
// finish, so it cannot later write credentials on top of the newer action.
// Caller holds cursorAuthOpMu; never wait with codexAuthMu held.
func (s *Server) stopCursorLogin() {
	if a := s.cursorAuthActive; a != nil {
		a.cancel()
		<-a.done
		s.cursorAuthActive = nil
	}
}

func (s *Server) drainCursorAuth() {
	s.cursorAuthOpMu.Lock()
	defer s.cursorAuthOpMu.Unlock()
	s.cursorAuthClosed = true
	s.stopCursorLogin()
}

func (s *Server) cursorAuthDelete(w http.ResponseWriter, r *http.Request) {
	_, p, ok := s.resolveCursorAuth(w, r)
	if !ok {
		return
	}
	s.cursorAuthOpMu.Lock()
	defer s.cursorAuthOpMu.Unlock()
	if s.cursorAuthClosed {
		writeCoddyConfigErr(w, 503, "server is shutting down")
		return
	}
	s.stopCursorLogin()
	ctx, cancel := context.WithTimeout(r.Context(), cursorCommandTimeout)
	defer cancel()
	if err := runCursorCommand(ctx, p, nil, "logout"); err != nil {
		writeCoddyConfigErr(w, 502, err.Error())
		return
	}
	s.cursorCredentialChanged(p.Name)
	writeCursorAuthStatus(w, ctx, p)
}

func (s *Server) cursorCredentialChanged(name string) {
	s.providerCredentialChanged(name, config.CursorProviderType)
	c := s.activeCfg()
	if c == nil {
		return
	}
	for _, p := range c.Providers {
		if p.Type == config.CursorProviderType && p.Name != name {
			s.providerCredentialChanged(p.Name, config.CursorProviderType)
		}
	}
}

func (s *Server) cursorLoginPost(w http.ResponseWriter, r *http.Request) {
	if !requireJSONRequest(w, r) {
		return
	}
	name, p, ok := s.resolveCursorAuth(w, r)
	if !ok {
		return
	}
	var body codexDeviceStartRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil && err != io.EOF {
		writeCoddyConfigErr(w, 400, "invalid JSON body")
		return
	}
	if err := applySignInProxy(&p, body.Proxy); err != nil {
		writeCoddyConfigErr(w, 400, err.Error())
		return
	}
	s.cursorAuthOpMu.Lock()
	if s.cursorAuthClosed {
		s.cursorAuthOpMu.Unlock()
		writeCoddyConfigErr(w, 503, "server is shutting down")
		return
	}
	s.stopCursorLogin()
	ctx, cancel := context.WithTimeout(context.Background(), authLoginMaxAge)
	id := newCodexAuthLoginID()
	a := &cursorLoginAttempt{codexAuthLoginAttempt: &codexAuthLoginAttempt{ProviderName: name, Status: "pending", CreatedAt: time.Now(), cancel: cancel}, done: make(chan struct{})}
	s.codexAuthMu.Lock()
	err := registerAuthLoginAttempt(s.cursorAuthLogins, id, name, a.codexAuthLoginAttempt)
	s.codexAuthMu.Unlock()
	if err != nil {
		s.cursorAuthOpMu.Unlock()
		cancel()
		writeCoddyConfigErr(w, 500, "could not register Cursor sign-in")
		return
	}
	s.cursorAuthActive = a
	link := make(chan string, 1)
	result := make(chan error, 1)
	go func() {
		defer close(a.done)
		defer cancel()
		sent := false
		out := &cursorOutput{onLine: func(line string) {
			if !sent {
				if u := cursorVerificationURL(line); u != "" {
					link <- u
					sent = true
				}
			}
		}}
		err := runCursorCommand(ctx, p, out, "login")
		var email string
		if err == nil {
			statusCtx, statusCancel := context.WithTimeout(ctx, cursorCommandTimeout)
			var connected bool
			connected, email, err = cursorAccount(statusCtx, p)
			statusCancel()
			if err == nil && !connected {
				err = errors.New("authentication did not complete in Cursor CLI")
			}
		}
		s.codexAuthMu.Lock()
		switch {
		case ctx.Err() != nil:
			err = errors.New("sign-in with Cursor was canceled or expired")
			a.Status, a.Error = "failed", err.Error()
		case err != nil:
			a.Status, a.Error = "failed", err.Error()
		default:
			a.Status, a.Connected, a.CursorEmail = "completed", true, email
		}
		s.codexAuthMu.Unlock()
		if err == nil {
			s.cursorCredentialChanged(name)
		}
		result <- err
	}()
	s.cursorAuthOpMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	writeLink := func(u string) {
		writeCodexAuthJSON(w, 200, cursorLoginResponse{OK: true, codexAuthLoginResponse: codexAuthLoginResponse{LoginID: id, VerificationURL: u, Status: "pending"}})
	}
	select {
	case u := <-link:
		writeLink(u)
	case err := <-result:
		select {
		case u := <-link:
			writeLink(u)
		default:
			if err == nil {
				err = errors.New("no sign-in link returned by Cursor CLI; check status")
			}
			writeCoddyConfigErr(w, 502, err.Error())
		}
	case <-r.Context().Done():
		cancel()
	case <-timer.C:
		cancel()
		writeCoddyConfigErr(w, 504, "Cursor CLI did not return a sign-in link in time")
	}
}

type cursorLoginResponse struct {
	OK    bool   `json:"ok"`
	Email string `json:"email,omitempty"`
	codexAuthLoginResponse
}

func (s *Server) cursorLoginPoll(w http.ResponseWriter, r *http.Request) {
	s.cursorLoginStatus(w, r, false)
}
func (s *Server) cursorLoginCancel(w http.ResponseWriter, r *http.Request) {
	s.cursorLoginStatus(w, r, true)
}

func (s *Server) cursorLoginStatus(w http.ResponseWriter, r *http.Request, cancel bool) {
	name, _, ok := s.resolveCursorAuth(w, r)
	if !ok {
		return
	}
	if cancel {
		s.cursorAuthOpMu.Lock()
		defer s.cursorAuthOpMu.Unlock()
	}
	s.codexAuthMu.Lock()
	a := s.cursorAuthLogins[r.PathValue("loginID")]
	if a == nil || a.ProviderName != name {
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, 404, "unknown Cursor sign-in")
		return
	}
	active := cancel && a.Status == "pending" && s.cursorAuthActive != nil && s.cursorAuthActive.codexAuthLoginAttempt == a
	s.codexAuthMu.Unlock()
	if active {
		s.stopCursorLogin()
	}
	s.codexAuthMu.Lock()
	reply := cursorLoginResponse{OK: true, Email: a.CursorEmail, codexAuthLoginResponse: codexAuthLoginResponse{Status: a.Status, Connected: a.Connected, Error: a.Error}}
	w.Header().Set("Cache-Control", "no-store")
	s.codexAuthMu.Unlock()
	writeCodexAuthJSON(w, 200, reply)
}
