package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestEvalReadLimitsAndCancellation(t *testing.T) {
	dir := t.TempDir()
	env := &tooling.Env{CWD: dir, EvalScript: true}
	if err := os.WriteFile(filepath.Join(dir, "big"), []byte(strings.Repeat("x", 4*1024*1024+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := executeRead(context.Background(), `{"path":"big"}`, env); err == nil {
		t.Fatal("oversized read succeeded")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := executeRead(ctx, `{"path":"big"}`, env); err == nil {
		t.Fatal("cancelled read succeeded")
	}
	if _, err := executePrintTree(ctx, `{}`, env); err == nil {
		t.Fatal("cancelled tree succeeded")
	}
}

func TestEvalGrepOutputBound(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big"), []byte(strings.Repeat(strings.Repeat("x", 1024)+"\n", 3000)), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := executeGrepWithRunner(context.Background(), `{"pattern":"x","max_results":100000}`, &tooling.Env{CWD: dir, EvalScript: true}, nativeOnlyGrepRunner())
	if err == nil || !strings.Contains(err.Error(), "2 MiB") || out != "" {
		t.Fatalf("expected an explicit size error, got %d bytes and %v", len(out), err)
	}
}
