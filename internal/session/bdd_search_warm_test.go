package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cucumber/godog"
)

func TestSearchWarmFeature(t *testing.T) {
	var store *FileStore
	var prepared []string
	var warmErr error
	suite := godog.TestSuite{
		Name:    "search-warm",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/session_search_warm.feature"}, TestingT: t},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^a working conversation and an archived conversation$`, func() error {
				root := t.TempDir()
				store = &FileStore{Root: root}
				for id, meta := range map[string]string{"sess_working": `{}`, "sess_archived": `{"archived":true}`} {
					dir := filepath.Join(root, id)
					if err := os.Mkdir(dir, 0700); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(dir, sessionMetaFile), []byte(meta), 0600); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(dir, messagesFile), []byte(`{"messages":[{"role":"user","content":"hello"}]}`), 0600); err != nil {
						return err
					}
				}
				return nil
			})
			sc.Step(`^search sidecars are prepared$`, func() {
				prepared = nil
				store.warmSearchSidecars(context.Background(), 0, func(ctx context.Context, path string) error {
					if err := ensureSearchSidecar(ctx, path); err != nil {
						warmErr = err
						return err
					}
					if _, err := os.Stat(filepath.Join(filepath.Dir(path), searchSidecar)); err != nil {
						warmErr = err
						return err
					}
					prepared = append(prepared, filepath.Base(filepath.Dir(path)))
					return nil
				})
			})
			sc.Step(`^the working conversation is prepared before the archived conversation$`, func() error {
				if warmErr != nil {
					return warmErr
				}
				if len(store.searchCache.entries) > 0 {
					return fmt.Errorf("startup filled the RAM cache")
				}
				if want := []string{"sess_working", "sess_archived"}; !reflect.DeepEqual(prepared, want) {
					return fmt.Errorf("prepared %v, want %v", prepared, want)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("feature failed")
	}
}
