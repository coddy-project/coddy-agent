//go:build http

package httpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestCursorCLIConsent(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	var kinds []providerconsent.Recipient
	if err := providerconsent.Install(func(r providerconsent.Recipient) bool {
		kinds = append(kinds, r)
		return false
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name, body := "agent", "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		name, body = "agent.cmd", "@echo off\r\nexit /b 0\r\n"
	}
	bin := filepath.Join(dir, name)
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	p := config.ProviderConfig{ACP: &config.ACPProviderConfig{Command: bin}}
	for _, args := range [][]string{{"status", "--format", "json"}, {"models"}, {"login"}, {"logout"}} {
		if err := runCursorCommand(context.Background(), p, nil, args...); !errors.Is(err, providerconsent.ErrDenied) {
			t.Errorf("%v: got %v; want denial", args, err)
		}
	}
	if len(kinds) != 4 {
		t.Errorf("consent recipients = %+v", kinds)
	}
	for _, r := range kinds {
		if r.Kind != providerconsent.CursorCLI {
			t.Errorf("unexpected recipient: %+v", r)
		}
	}
}
