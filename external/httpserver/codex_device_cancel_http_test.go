//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const codexDeviceCancelPath = "/coddy/providers/codex/codex-auth/device/"

func TestCodexDeviceCancellationBDD(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODDY_HOME", home)
	t.Setenv("CODEX_HOME", t.TempDir())
	issuer := newCodexIssuerStandIn(t, false)
	srv := newCodexTestServer(t, home, issuer.srv.URL)
	t.Cleanup(srv.Drain)
	path := config.CodexAuthPath(home, "codex")
	original := []byte(`{"tokens":{"account_id":"existing-account","access_token":"mock-existing-token"}}`)
	var loginID string

	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^a pending Codex device login for a row with a managed credential$`, func() error {
				if err := llm.SaveCodexAuthFile(path, original); err != nil {
					return err
				}
				r := httptest.NewRequest(http.MethodPost, strings.TrimSuffix(codexDeviceCancelPath, "/"), strings.NewReader(`{"proxy":"none"}`))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				srv.Handler().ServeHTTP(w, r)
				var response codexAuthLoginResponse
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Status != "pending" || response.LoginID == "" {
					return fmt.Errorf("device start did not return a pending login (HTTP %d)", w.Code)
				}
				loginID = response.LoginID
				return nil
			})
			sc.Step(`^I cancel that Codex device login over REST$`, func() error {
				w := httptest.NewRecorder()
				srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodDelete, codexDeviceCancelPath+loginID, nil))
				if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
					return fmt.Errorf("cancel returned HTTP %d with %d body bytes; want empty 204", w.Code, w.Body.Len())
				}
				return nil
			})
			sc.Step(`^I approve it at the issuer afterwards$`, func() error {
				close(issuer.confirm)
				done := make(chan struct{})
				go func() {
					srv.bgWG.Wait()
					close(done)
				}()
				select {
				case <-done:
					return nil
				case <-time.After(5 * time.Second):
					return fmt.Errorf("device login wait did not finish")
				}
			})
			sc.Step(`^the existing managed Codex credential is unchanged$`, func() error {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if !bytes.Equal(data, original) {
					return fmt.Errorf("cancellation changed the existing managed credential")
				}
				return nil
			})
		},
		Options: &godog.Options{Paths: []string{"../../features/codex_device_cancel.feature"}, TestingT: t, Format: "progress"},
	}
	if suite.Run() != 0 {
		t.Fatal("Codex device cancellation scenario failed")
	}
}

func TestCodexDeviceCancelOnlyMatchingPendingAttempt(t *testing.T) {
	home := t.TempDir()
	srv := newCodexTestServer(t, home, "")
	t.Cleanup(srv.Drain)
	addPending := func(id, name string) (context.Context, *codexAuthLoginAttempt) {
		ctx, cancel := context.WithCancel(context.Background())
		attempt := &codexAuthLoginAttempt{ProviderName: name, Status: "pending", CreatedAt: time.Now(), cancel: cancel}
		srv.codexAuthLogins[id] = attempt
		return ctx, attempt
	}
	ctx, attempt := addPending("target", "codex")
	sameRow, _ := addPending("same-row", "codex")
	otherRow, _ := addPending("other-row", "work")
	kimi, kimiAttempt := addPending("kimi", "kimi:codex")
	kimiStopped := false
	kimiAttempt.cancelDurable = func() error { kimiStopped = true; return nil }
	srv.codexAuthLogins["failed"] = &codexAuthLoginAttempt{ProviderName: "codex", Status: "failed"}

	request := func(method, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want {
			t.Errorf("%s %s: got HTTP %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	// The catch-all UI handler owns unsupported methods; they must not reach
	// the cancellation handler regardless of the fallback's status code.
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, codexDeviceCancelPath+"target", nil))
	if ctx.Err() != nil {
		t.Fatal("POST cancelled the target")
	}
	srv.SetExtraAuthTokens([]string{"mock-server-auth-token"})
	request(http.MethodDelete, codexDeviceCancelPath+"target", http.StatusUnauthorized)
	srv.SetExtraAuthTokens(nil)
	request(http.MethodDelete, "/coddy/providers/work/codex-auth/device/target", http.StatusNotFound)
	for _, id := range []string{"unknown", "kimi", "failed"} {
		request(http.MethodDelete, codexDeviceCancelPath+id, http.StatusNotFound)
	}
	if ctx.Err() != nil {
		t.Fatal("a nonmatching request cancelled the target")
	}
	request(http.MethodDelete, codexDeviceCancelPath+"target", http.StatusNoContent)
	request(http.MethodGet, codexDeviceCancelPath+"target", http.StatusNotFound)
	request(http.MethodDelete, codexDeviceCancelPath+"target", http.StatusNotFound)
	if ctx.Err() != context.Canceled {
		t.Error("the target's issuer wait was not cancelled")
	}
	if sameRow.Err() != nil || otherRow.Err() != nil || kimi.Err() != nil || kimiStopped {
		t.Error("cancellation affected a different login attempt")
	}

	// Even a token exchange that already produced a credential must lose to
	// cancellation if it hasn't reached the save yet.
	authPath := config.CodexAuthPath(home, "codex")
	credential := []byte(`{"tokens":{"account_id":"mock-late-account"}}`)
	if err := srv.persistCodexLogin(ctx, attempt, authPath, credential); err == nil {
		t.Error("late completion persisted after cancellation")
	}
	if _, err := os.Stat(authPath); !os.IsNotExist(err) {
		t.Fatalf("cancellation did not leave the credential absent (stat error: %v)", err)
	}

	completedCtx, completedAttempt := addPending("completed", "codex")
	if err := srv.persistCodexLogin(completedCtx, completedAttempt, authPath, credential); err != nil {
		t.Fatal(err)
	}
	w = request(http.MethodDelete, codexDeviceCancelPath+"completed", http.StatusConflict)
	if completedCtx.Err() != nil || strings.Contains(w.Body.String(), "mock-late-account") {
		t.Error("conflict cancelled the completed attempt or revealed credential data")
	}
	w = request(http.MethodGet, codexDeviceCancelPath+"completed", http.StatusOK)
	var poll codexAuthLoginResponse
	if err := json.Unmarshal(w.Body.Bytes(), &poll); err != nil || poll.Status != "completed" || !poll.Connected {
		t.Errorf("completed attempt no longer reports connected (status %q, decode error %v)", poll.Status, err)
	}
	data, err := os.ReadFile(authPath)
	if err != nil || !bytes.Equal(data, credential) {
		t.Errorf("conflict changed the saved credential (read error %v)", err)
	}
}

func TestOpenAPICodexDeviceCancellation(t *testing.T) {
	op := openAPIAuthOperation(t, "/coddy/providers/{name}/codex-auth/device/{loginID}", "delete")
	params := make(map[string]bool)
	for _, param := range op["parameters"].([]interface{}) {
		p := param.(map[string]interface{})
		params[p["name"].(string)] = p["in"] == "path" && p["required"] == true
	}
	if !params["name"] || !params["loginID"] {
		t.Error("the cancellation operation must require both path parameters")
	}
	responses := op["responses"].(map[string]interface{})
	for _, status := range []string{"204", "400", "404", "409", "500"} {
		if _, ok := responses[status]; !ok {
			t.Errorf("cancellation has no documented %s response", status)
		}
	}
	if response, ok := responses["204"].(map[string]interface{}); !ok || response["content"] != nil {
		t.Error("cancellation must document a 204 with no body")
	}
}
