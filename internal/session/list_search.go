package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// FilterSnapshotListForSearch keeps the order and scope of the supplied listing.
func (f *FileStore) FilterSnapshotListForSearch(entries []SessionListEntry, q string) ([]SessionListEntry, error) {
	return f.FilterSnapshotListForSearchContext(context.Background(), entries, q)
}

// FilterSnapshotListForSearchContext matches every term in the same conversation,
// not necessarily in the same message. A metadata hit needs no transcript read.
func (f *FileStore) FilterSnapshotListForSearchContext(ctx context.Context, entries []SessionListEntry, q string) ([]SessionListEntry, error) {
	terms := strings.Fields(strings.ToLower(q))
	if len(terms) == 0 {
		return entries, nil
	}
	var out []SessionListEntry
	for _, row := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.matchesSearch(ctx, row, terms) {
			out = append(out, row)
		}
	}
	return out, ctx.Err()
}

func (f *FileStore) matchesSearch(ctx context.Context, row SessionListEntry, terms []string) bool {
	fields := strings.ToLower(strings.Join([]string{row.SessionID, row.Title, row.CWD, strings.Join(row.Tags, "\n")}, "\n"))
	var text string
	for _, term := range terms {
		if strings.Contains(fields, term) {
			continue
		}
		if text == "" {
			dir := row.bundleDir
			if dir == "" {
				if f.Root == "" || ValidateFolderSessionID(row.SessionID) != nil {
					return false
				}
				dir = filepath.Join(f.Root, row.SessionID)
			}
			var err error
			text, err = f.searchCache.read(ctx, filepath.Join(dir, messagesFile))
			if err != nil {
				// A missing or damaged history must not hide matches in other bundles.
				return false
			}
		}
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

// Keep only the searchable projection between keystrokes, never tool results,
// attachment bodies, or another copy on disk. A full cache still searches misses.
const maxSearchCacheBytes = 32 << 20

type transcriptSearchCache struct {
	mu      sync.Mutex
	entries map[string]searchText
	bytes   int
}

type searchText struct {
	info os.FileInfo
	text string
}

func (c *transcriptSearchCache) read(ctx context.Context, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	c.mu.Lock()
	cached, ok := c.entries[path]
	c.mu.Unlock()
	if ok && cached.info.Size() == info.Size() && cached.info.ModTime().Equal(info.ModTime()) && os.SameFile(cached.info, info) {
		return cached.text, nil
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, filepath.Base(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	// Use the stamp of the open file: a save can replace it between Lstat and Open.
	info, err = file.Stat()
	if err != nil {
		return "", err
	}
	text, err := readSearchText(ctx, file)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bytes -= len(c.entries[path].text)
	delete(c.entries, path)
	if len(text) <= maxSearchCacheBytes {
		// Evict in map order, not scan order: a repeated full scan of a
		// history larger than the cache would defeat FIFO and LRU alike.
		for key, entry := range c.entries {
			if c.bytes+len(text) <= maxSearchCacheBytes && len(c.entries) < maxCachedListMetaEntries {
				break
			}
			c.bytes -= len(entry.text)
			delete(c.entries, key)
		}
		if c.entries == nil {
			c.entries = make(map[string]searchText)
		}
		c.entries[path] = searchText{info: info, text: text}
		c.bytes += len(text)
	}
	return text, nil
}

// Decode a row at a time: tool-heavy bundles can be much larger than the text
// a person saw. The wrapper also carries a version and an optional rewrite id.
func readSearchText(ctx context.Context, r io.Reader) (string, error) {
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", errors.New("invalid transcript object")
	}
	var text strings.Builder
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return "", err
		}
		if key != "messages" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return "", err
			}
			continue
		}
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			return "", errors.New("invalid messages array")
		}
		for dec.More() {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var m struct {
				Role              llm.Role  `json:"role"`
				Content           string    `json:"content"`
				CompactionSummary bool      `json:"compaction_summary"`
				BackgroundWake    *struct{} `json:"background_wake"`
				GoalTurn          *struct{} `json:"goal_turn"`
				InterruptedTurn   bool      `json:"interrupted_turn"`
			}
			if err := dec.Decode(&m); err != nil {
				return "", err
			}
			if m.CompactionSummary || m.BackgroundWake != nil || m.GoalTurn != nil || m.InterruptedTurn {
				continue
			}
			switch m.Role {
			case llm.RoleUser:
				m.Content = UserMessageDisplayText(m.Content)
			case llm.RoleAssistant:
			default:
				continue
			}
			if m.Content != "" {
				text.WriteString(strings.ToLower(m.Content))
				text.WriteByte('\n')
			}
		}
		if _, err := dec.Token(); err != nil {
			return "", err
		}
	}
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	return text.String(), nil
}
