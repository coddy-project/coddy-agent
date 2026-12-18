package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
)

const searchWarmPause = 100 * time.Millisecond

// WarmSearchSidecars prepares root conversation sidecars until the scan finishes
// or ctx is cancelled. It does not populate the in-memory search cache.
func (f *FileStore) WarmSearchSidecars(ctx context.Context, log *slog.Logger) {
	var next time.Time
	f.warmSearchSidecars(ctx, func(ctx context.Context, path string) error {
		if _, err := readSearchSource(ctx, path, true); !errors.Is(err, errSearchCacheMiss) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if next.IsZero() {
			log.InfoContext(ctx, "indexing sessions in the background")
		} else if remaining := time.Until(next); remaining > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(remaining):
			}
		}
		// A foreground search or save may have repaired the file meanwhile.
		err := ensureSearchSidecar(ctx, path)
		next = time.Now().Add(searchWarmPause)
		return err
	})
}

func (f *FileStore) warmSearchSidecars(ctx context.Context, ensure func(context.Context, string) error) {
	if f == nil || f.Root == "" {
		return
	}
	for _, archived := range []bool{false, true} {
		dir, err := os.Open(f.Root)
		if err != nil {
			return
		}
		for ctx.Err() == nil {
			entries, readErr := dir.ReadDir(64)
			for _, ent := range entries {
				if ctx.Err() != nil {
					break
				}
				if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				bundle := filepath.Join(f.Root, ent.Name())
				meta, err := warmReadMeta(ctx, bundle)
				if err != nil || meta.Archived != archived || meta.IsSubagentRun() || meta.ExcludedFromComposerSessionList(ent.Name()) || IsPrintOrigin(meta.Origin) {
					continue
				}
				path := filepath.Join(bundle, messagesFile)
				if count, known := meta.messageCountMatches(path); known {
					if count == 0 {
						continue
					}
				} else if warmEmptyTranscript(ctx, bundle) {
					continue
				}
				if ctx.Err() != nil {
					break
				}
				_ = ensure(ctx, path) // A damaged or concurrently removed bundle is skipped.
			}
			if readErr != nil {
				break
			}
		}
		_ = dir.Close()
	}
}

func warmEmptyTranscript(ctx context.Context, dir string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, messagesFile)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.Size() > emptyTranscriptMaxBytes {
		return false
	}
	var data struct {
		Messages []json.RawMessage `json:"messages"`
	}
	return json.NewDecoder(searchContextReader{ctx, file}).Decode(&data) == nil && len(data.Messages) == 0
}

func warmReadMeta(ctx context.Context, dir string) (SessionMeta, error) {
	var meta SessionMeta
	root, err := os.OpenRoot(dir)
	if err != nil {
		return meta, err
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, sessionMetaFile)
	if err != nil {
		return meta, err
	}
	defer func() { _ = file.Close() }()
	err = json.NewDecoder(io.LimitReader(searchContextReader{ctx, file}, 1<<20)).Decode(&meta)
	return meta, err
}
