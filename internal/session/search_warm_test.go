package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
	fs.warmSearchSidecars(context.Background(), 0, func(_ context.Context, path string) error {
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
		(&FileStore{Root: root}).warmSearchSidecars(ctx, 0, func(ctx context.Context, _ string) error { close(started); <-ctx.Done(); return ctx.Err() })
	}()
	<-started
	cancel()
	<-done
}
