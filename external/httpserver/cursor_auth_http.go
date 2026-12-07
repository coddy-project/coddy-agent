//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type cursorLoginOutcome struct {
	status       string
	connected    bool
	email        string
	errorMessage string
	responseErr  error
}

func cursorLoginOutcomeReady(result <-chan cursorLoginOutcome) (cursorLoginOutcome, bool) {
	select {
	case outcome := <-result:
		return outcome, true
	default:
		return cursorLoginOutcome{}, false
	}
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
	result := make(chan cursorLoginOutcome, 1)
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
		loginErr := runCursorCommand(ctx, p, out, "login")
		outcome := cursorLoginOutcome{}
		if ctx.Err() != nil {
			outcome = cursorLoginOutcome{status: "failed", errorMessage: "sign-in with Cursor was canceled or expired", responseErr: errors.New("sign-in with Cursor was canceled or expired")}
		} else if loginErr != nil {
			outcome = cursorLoginOutcome{status: "failed", errorMessage: loginErr.Error(), responseErr: loginErr}
		} else {
			s.cursorCredentialChanged(name)
			statusCtx, statusCancel := context.WithTimeout(ctx, cursorCommandTimeout)
			var connected bool
			var email string
			connected, email, loginErr = cursorAccount(statusCtx, p)
			statusCancel()
			switch {
			case ctx.Err() != nil:
				outcome = cursorLoginOutcome{status: "failed", errorMessage: "sign-in with Cursor was canceled or expired", responseErr: errors.New("sign-in with Cursor was canceled or expired")}
			case loginErr != nil:
				outcome = cursorLoginOutcome{status: "completed", errorMessage: fmt.Sprintf("Cursor CLI login succeeded, but account status could not be verified: %v", loginErr)}
			case !connected:
				err := errors.New("authentication did not complete in Cursor CLI")
				outcome = cursorLoginOutcome{status: "failed", errorMessage: err.Error(), responseErr: err}
			default:
				outcome = cursorLoginOutcome{status: "completed", connected: true, email: email}
			}
		}
		s.codexAuthMu.Lock()
		a.Status, a.Connected, a.CursorEmail, a.Error = outcome.status, outcome.connected, outcome.email, outcome.errorMessage
		s.codexAuthMu.Unlock()
		result <- outcome
	}()
	s.cursorAuthOpMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	writeLink := func(u string) {
		writeCodexAuthJSON(w, 200, cursorLoginResponse{OK: true, codexAuthLoginResponse: codexAuthLoginResponse{LoginID: id, VerificationURL: u, Status: "pending"}})
	}
	writeOutcome := func(outcome cursorLoginOutcome) {
		if outcome.responseErr != nil {
			writeCoddyConfigErr(w, 502, outcome.responseErr.Error())
			return
		}
		reply := cursorLoginResponse{
			OK:    true,
			Email: outcome.email,
			codexAuthLoginResponse: codexAuthLoginResponse{
				LoginID: id, Status: outcome.status, Connected: outcome.connected, Error: outcome.errorMessage,
			},
		}
		writeCodexAuthJSON(w, http.StatusOK, reply)
	}
	select {
	case u := <-link:
		if outcome, ready := cursorLoginOutcomeReady(result); ready {
			writeOutcome(outcome)
		} else {
			writeLink(u)
		}
	case outcome := <-result:
		writeOutcome(outcome)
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
