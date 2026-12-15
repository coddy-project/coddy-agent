package extensions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunningServiceStopsOnDisable(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("testdata", "host.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(home)
	manifest := `{"api":3,"id":"service","name":"Service","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"permissions":["kv"]}`
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	entry, err = store.SetEnabled(entry.ID, entry.SHA256, true)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	started := make(chan struct{})
	service, err := runtime.NewService(entry, ServiceOptions{Operation: "test.serve", Host: HostFunc(func(ctx context.Context, _ HostRequest) (json.RawMessage, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := service.Run(ctx)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("service exited before its host call: %v", err)
	case <-ctx.Done():
		t.Fatal("service never reached its host call")
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("disabled service exited without cancellation")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("disabled service kept running")
	}
}
