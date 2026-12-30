package llm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestUsageCredentialMatching(t *testing.T) {
	rejected := ProviderUsageRefresh{tokenHash: UsageCredentialFingerprint("old")}
	if !rejected.matches("old") || rejected.matches("new") {
		t.Fatal("rejection did not match the process-keyed credential fingerprint")
	}
	login := opencodeAuthFile{RefreshToken: "old", LoginID: "existing-login"}
	login.RefreshToken = "rotated"
	if login.loginID() != "existing-login" {
		t.Fatal("rotation changed a persisted login ID")
	}
}

func TestNeuralDeepProtectedKeyFailureDoesNotUseLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"api_key":"saved-login"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := config.ProviderConfig{Name: "test", Type: "neuraldeep", APIKeyRef: "missing", APIBase: "http://127.0.0.1:1"}
	_, err := NeuralDeepUsageForProvider(context.Background(), p, path)
	var usageErr *NeuralDeepUsageError
	if !errors.As(err, &usageErr) || usageErr.Kind != NeuralDeepUsageUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}

func TestDevinProtectedKeyFailureDoesNotUseLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"session_token":"saved-login"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := config.ProviderConfig{Name: "test", Type: "devin", APIKeyRef: "missing"}
	_, err := DevinUsageForProvider(context.Background(), p, path, false)
	var usageErr *ProviderUsageError
	if !errors.As(err, &usageErr) || usageErr.Kind != ProviderUsageUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}
