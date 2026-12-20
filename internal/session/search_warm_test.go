package session

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestWarmSearchSidecarsRootOrder(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		id   string
		meta SessionMeta
	}{
		{"sess_a", SessionMeta{}}, {"sess_b", SessionMeta{Archived: true}},
		{"sched_hidden", SessionMeta{SchedulerRun: true}}, {"sess_print", SessionMeta{Origin: PrintOrigin}},
		{"sess_child", SessionMeta{SubagentRun: true}},
		{"sess_empty", SessionMeta{}},
	} {
		dir := filepath.Join(root, tc.id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(tc.meta)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, sessionMetaFile), b, 0600); err != nil {
			t.Fatal(err)
		}
		transcript := `{"messages":[{"role":"user","content":"hello"}]}`
		if tc.id == "sess_empty" {
			transcript = `{"messages":[]}`
		}
		if err = os.WriteFile(filepath.Join(dir, messagesFile), []byte(transcript), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	fs := &FileStore{Root: root}
	fs.warmSearchSidecars(context.Background(), func(_ context.Context, path string) error {
		got = append(got, filepath.Base(filepath.Dir(path)))
		return nil
	})
	if want := []string{"sess_a", "sess_b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestWarmSearchSidecarsCancellation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sess_a")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionMetaFile), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, messagesFile), []byte(`{"messages":[{}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&FileStore{Root: root}).warmSearchSidecars(ctx, func(ctx context.Context, _ string) error { close(started); <-ctx.Done(); return ctx.Err() })
	}()
	<-started
	cancel()
	<-done
}

func TestWarmSearchSidecarsPacing(t *testing.T) {
	fs := &FileStore{Root: t.TempDir()}
	for _, id := range []string{"sess_a", "sess_b", "sess_c"} {
		dir, err := fs.EnsureLayout(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, messagesFile), []byte(`{"messages":[{"role":"user","content":"example"}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		scan := func(label string, want time.Duration, wantLogs int) {
			t.Helper()
			start := time.Now()
			var logs bytes.Buffer
			fs.WarmSearchSidecars(t.Context(), slog.New(slog.NewTextHandler(&logs, nil)))
			if got := bytes.Count(logs.Bytes(), []byte(`level=INFO msg="indexing sessions in the background"`)); got != wantLogs {
				t.Errorf("%s: %d announcements, want %d", label, got, wantLogs)
			}
			if elapsed := time.Since(start); elapsed != want {
				t.Errorf("%s: paused %v, want %v", label, elapsed, want)
			}
		}
		scan("cold", 2*searchWarmPause, 1)
		scan("ready", 0, 0)
		if err := os.WriteFile(filepath.Join(fs.Root, "sess_b", searchSidecar), []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		scan("one repair", 0, 1)
		scan("repaired", 0, 0)

		for _, id := range []string{"sess_a", "sess_b"} {
			if err := os.Remove(filepath.Join(fs.Root, id, searchSidecar)); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), searchWarmPause/2)
		defer cancel()
		fs.WarmSearchSidecars(ctx, slog.New(slog.DiscardHandler))
		if elapsed := time.Since(start); elapsed != searchWarmPause/2 {
			t.Fatalf("cancelled after %v, want half the pause", elapsed)
		}
		scan("resume one remaining rebuild", 0, 1)
		scan("resumed", 0, 0)
	})
}
