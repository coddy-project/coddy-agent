//go:build http && unix

package main

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

func TestServeUpdateProbeDoesNotStartRuntime(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("httpserver:\n  enable: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	_, port, err := net.SplitHostPort(occupied.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(serve.EnvRole, serve.RoleDispatcher)
	args := []string{"--daemon", "--home", home, "--cwd", home, "--config", path, "-H", "127.0.0.1"}
	if err := validateServeUpdate(append(append([]string{}, args...), "-P", port)); err == nil {
		t.Fatal("occupied port passed validation")
	}
	if err := validateServeUpdate(append(args, "-P", "0")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.yaml" {
		t.Fatalf("validation wrote to home: %v", entries)
	}
}

func TestServeUpdateProbeSubprocess(t *testing.T) {
	runUpdateProbeSubprocess(t, "TEST_SERVE_UPDATE_PROBE", "httpserver:\n  enable: true\n", func(home string) error {
		return runServeContext(context.Background(), []string{"--daemon", "--home", home, "--cwd", home, "-H", "127.0.0.1", "-P", "0"}, nil)
	})
}

func runUpdateProbeSubprocess(t *testing.T, child, configYAML string, validate func(string) error) {
	t.Helper()
	if home := os.Getenv(child); home != "" {
		if err := validate(home); err != nil {
			t.Fatal(err)
		}
		return
	}

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(configYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	report, reportWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = report.Close() }()
	defer func() { _ = reportWrite.Close() }()
	owner, ownerWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	defer func() { _ = ownerWrite.Close() }()
	executable, err := platform.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), child+"="+home, serve.EnvRole+"="+serve.RoleDispatcher, "CODDY_UPDATE_READY_VERSION="+strings.TrimPrefix(version.Get(), "v"))
	cmd.ExtraFiles = []*os.File{reportWrite, owner}
	platform.AdaptCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("validation subprocess: %v\n%s", err, out)
	}
	if err := reportWrite.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(report)
	if err != nil || string(got) != "ready" {
		t.Fatalf("readiness=%q err=%v", got, err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.yaml" {
		t.Fatalf("validation wrote to home: %v", entries)
	}
}
