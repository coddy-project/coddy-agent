//go:build http

package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/cucumber/godog"
)

const neuralCancelPath = "/coddy/providers/neuraldeep/neuraldeep-auth/device/"

func TestNeuralDeepDeviceCancellationBDD(t *testing.T) {
	home := t.TempDir()
	srv := newNeuralDeepTestServer(t, home)
	t.Cleanup(srv.Drain)
	path := config.NeuralDeepAuthPath(home, "neuraldeep")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	attempt := &codexAuthLoginAttempt{ProviderName: "neuraldeep", Status: "pending", CreatedAt: time.Now(), cancel: cancel}
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a pending NeuralDeep device login for a row with a managed key$`, func() error {
			if err := llm.SaveNeuralDeepAuth(path, "sk-existing", "https://mock.invalid", "coddy", "test"); err != nil {
				return err
			}
			srv.neuralDeepAuthLogins["target"] = attempt
			return nil
		})
		sc.Step(`^I cancel that NeuralDeep device login over REST$`, func() error {
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodDelete, neuralCancelPath+"target", nil))
			if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
				return fmt.Errorf("cancel returned %d: %s", w.Code, w.Body.String())
			}
			return nil
		})
		sc.Step(`^the NeuralDeep confirmation arrives afterwards$`, func() error {
			if err := srv.persistNeuralDeepLogin(ctx, attempt, path, "sk-late", "https://mock.invalid", "test"); err == nil {
				return fmt.Errorf("late confirmation stored a key")
			}
			return nil
		})
		sc.Step(`^the existing managed NeuralDeep key is unchanged$`, func() error {
			key, err := llm.LoadNeuralDeepKey(path)
			if err != nil {
				return err
			}
			if key != "sk-existing" {
				return fmt.Errorf("existing key changed")
			}
			return nil
		})
	}, Options: &godog.Options{Paths: []string{"../../features/neuraldeep_device_cancel.feature"}, TestingT: t, Format: "progress"}}
	if suite.Run() != 0 {
		t.Fatal("NeuralDeep cancellation scenario failed")
	}
}

func TestNeuralDeepDeviceCancelEdges(t *testing.T) {
	home := t.TempDir()
	srv := newNeuralDeepTestServer(t, home)
	t.Cleanup(srv.Drain)
	add := func(id, name, status string) (context.Context, *codexAuthLoginAttempt) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		a := &codexAuthLoginAttempt{ProviderName: name, Status: status, cancel: cancel}
		srv.neuralDeepAuthLogins[id] = a
		return ctx, a
	}
	ctx, a := add("target", "neuraldeep", "pending")
	same, _ := add("same", "neuraldeep", "pending")
	other, _ := add("other", "work", "pending")
	_, _ = add("failed", "neuraldeep", "failed")
	request := func(method, path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want {
			t.Errorf("%s %s got %d want %d", method, path, w.Code, want)
		}
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, neuralCancelPath+"target", nil))
	if ctx.Err() != nil {
		t.Fatal("POST cancelled attempt")
	}
	srv.SetExtraAuthTokens([]string{"mock-token"})
	request(http.MethodDelete, neuralCancelPath+"target", http.StatusUnauthorized)
	srv.SetExtraAuthTokens(nil)
	request(http.MethodDelete, "/coddy/providers/work/neuraldeep-auth/device/target", http.StatusNotFound)
	request(http.MethodDelete, neuralCancelPath+"unknown", http.StatusNotFound)
	request(http.MethodDelete, neuralCancelPath+"failed", http.StatusNotFound)
	request(http.MethodDelete, neuralCancelPath+"target", http.StatusNoContent)
	request(http.MethodGet, neuralCancelPath+"target", http.StatusNotFound)
	request(http.MethodDelete, neuralCancelPath+"target", http.StatusNotFound)
	if ctx.Err() != context.Canceled || same.Err() != nil || other.Err() != nil {
		t.Error("wrong attempts cancelled")
	}
	path := config.NeuralDeepAuthPath(home, "neuraldeep")
	if err := srv.persistNeuralDeepLogin(ctx, a, path, "sk-late", "https://mock.invalid", "test"); err == nil {
		t.Error("late save succeeded")
	}
	done, completed := add("completed", "neuraldeep", "pending")
	if err := srv.persistNeuralDeepLogin(done, completed, path, "sk-completed", "https://mock.invalid", "test"); err != nil {
		t.Fatal(err)
	}
	request(http.MethodDelete, neuralCancelPath+"completed", http.StatusConflict)
	if done.Err() != nil {
		t.Error("completed login cancelled")
	}
	key, err := llm.LoadNeuralDeepKey(path)
	if err != nil || key != "sk-completed" {
		t.Errorf("completed key changed: %v", err)
	}
}

func TestOpenAPINeuralDeepDeviceCancellation(t *testing.T) {
	op := openAPIAuthOperation(t, "/coddy/providers/{name}/neuraldeep-auth/device/{loginID}", "delete")
	params := map[string]bool{}
	for _, v := range op["parameters"].([]interface{}) {
		p := v.(map[string]interface{})
		params[p["name"].(string)] = p["in"] == "path" && p["required"] == true
	}
	if !params["name"] || !params["loginID"] {
		t.Error("missing path parameters")
	}
	responses := op["responses"].(map[string]interface{})
	for _, status := range []string{"204", "400", "404", "409", "500"} {
		if _, ok := responses[status]; !ok {
			t.Errorf("missing %s", status)
		}
	}
	if r, ok := responses["204"].(map[string]interface{}); !ok || r["content"] != nil {
		t.Error("204 must have no body")
	}
}

func TestNeuralDeepDeviceCancelConcurrentSave(t *testing.T) {
	home := t.TempDir()
	srv := newNeuralDeepTestServer(t, home)
	t.Cleanup(srv.Drain)
	path := config.NeuralDeepAuthPath(home, "neuraldeep")
	for i := 0; i < 30; i++ {
		if err := llm.SaveNeuralDeepAuth(path, "sk-existing", "https://mock.invalid", "coddy", "test"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		attempt := &codexAuthLoginAttempt{ProviderName: "neuraldeep", Status: "pending", cancel: cancel}
		srv.codexAuthMu.Lock()
		srv.neuralDeepAuthLogins["race"] = attempt
		srv.codexAuthMu.Unlock()
		start := make(chan struct{})
		saved := make(chan error, 1)
		status := make(chan int, 1)
		go func() {
			<-start
			saved <- srv.persistNeuralDeepLogin(ctx, attempt, path, "sk-new", "https://mock.invalid", "test")
		}()
		go func() {
			<-start
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodDelete, neuralCancelPath+"race", nil))
			status <- w.Code
		}()
		close(start)
		err, code := <-saved, <-status
		key, readErr := llm.LoadNeuralDeepKey(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		cancelWon := code == http.StatusNoContent && err != nil && key == "sk-existing"
		saveWon := code == http.StatusConflict && err == nil && key == "sk-new"
		if !cancelWon && !saveWon {
			t.Fatalf("inconsistent outcome: status %d save error %v key %q", code, err, key)
		}
		cancel()
	}
}
