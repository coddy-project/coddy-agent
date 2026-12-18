package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const searchSidecar = "search.txt"

// A reader can be inside one large tool result when the next keystroke
// cancels the request. Don't wait for the next message boundary.
type searchContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r searchContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// The first line is never searched. Bump the format when the projection changes.
func searchHeader(info os.FileInfo, identity string, text []byte) string {
	return fmt.Sprintf("coddy-search-v1 %s %d %d %d %x", identity, info.Size(), info.ModTime().UnixNano(), searchChangeTime(info), sha256.Sum256(text))
}

func readSearchSidecar(ctx context.Context, root *os.Root, info os.FileInfo, identity string) ([]byte, bool) {
	if identity == "" {
		return nil, false
	}
	file, err := gitws.OpenRegularIn(root, searchSidecar)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	st, err := file.Stat()
	if err != nil || st.Size() > maxSearchCacheBytes+256 {
		return nil, false
	}
	data := make([]byte, st.Size())
	if _, err := io.ReadFull(searchContextReader{ctx, file}, data); err != nil {
		return nil, false
	}
	header, body, ok := bytes.Cut(data, []byte{'\n'})
	if !ok || string(header) != searchHeader(info, identity, body) {
		return nil, false
	}
	return body, true
}

func writeSearchSidecar(root *os.Root, info os.FileInfo, identity, text string) error {
	current, err := root.Lstat(messagesFile)
	if err != nil {
		return err
	}
	if !sameSearchSource(current, info) {
		return os.ErrInvalid
	}
	if identity == "" || len(text) > maxSearchCacheBytes {
		// A rewind must not leave the old text behind if the replacement
		// cannot be cached. Never remove a link or directory at this name.
		old, err := root.Lstat(searchSidecar)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !old.Mode().IsRegular() {
			return os.ErrInvalid
		}
		return root.Remove(searchSidecar)
	}
	body := []byte(text)
	header := searchHeader(info, identity, body) + "\n"
	_, err = platform.WritePrivateFileInRoot(root, searchSidecar, append([]byte(header), body...))
	return err
}

func sameSearchSource(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b) && searchChangeTime(a) == searchChangeTime(b)
}

var errSearchCacheMiss = errors.New("search text needs rebuilding")

// Both lazy search and the startup worker can repair a legacy bundle. Never
// create the directory here: a conversation may have been deleted mid-scan.
func loadSearchText(ctx context.Context, path string) (searchText, error) {
	return readSearchSource(ctx, path, false)
}

// A probe validates the same checksum as a search without copying the body
// to a string or keeping the transcript open while the worker waits.
func readSearchSource(ctx context.Context, path string, probe bool) (searchText, error) {
	if err := ctx.Err(); err != nil {
		return searchText{}, err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return searchText{}, err
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, messagesFile)
	if err != nil {
		return searchText{}, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return searchText{}, err
	}
	identity := searchFileIdentity(file, info)
	if text, ok := readSearchSidecar(ctx, root, info, identity); ok {
		if probe {
			return searchText{}, nil
		}
		return searchText{info, string(text)}, nil
	}
	if probe {
		return searchText{}, errSearchCacheMiss
	}
	text, err := readSearchText(ctx, searchContextReader{ctx, file})
	if err != nil {
		return searchText{}, err
	}
	if err := ctx.Err(); err != nil {
		return searchText{}, err
	}
	if err := repairSearchSidecar(root, info, identity, text); err != nil {
		slog.Debug("could not cache session search text", "error", err)
	}
	return searchText{info, text}, nil
}

// Only serialize publication, not decoding. Save already holds this lock;
// when a writer owns it, leave the repair to that writer or the next scan.
func repairSearchSidecar(root *os.Root, info os.FileInfo, identity, text string) error {
	if st, err := root.Lstat(sessionWriteLockFile); err == nil {
		if !st.Mode().IsRegular() {
			return os.ErrInvalid
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	unlock, locked, err := platform.TryLockFile(filepath.Join(root.Name(), sessionWriteLockFile))
	if err != nil || !locked {
		return err
	}
	defer unlock()
	return writeSearchSidecar(root, info, identity, text)
}

func ensureSearchSidecar(ctx context.Context, path string) error {
	_, err := loadSearchText(ctx, path)
	return err
}

// Append to an already projected prefix only when the transcript encoder
// itself reused that prefix. An edit, rewind or cache miss projects all rows.
func projectSearchMessages(msgs []llm.Message, prefix string) string {
	var b strings.Builder
	for i := range msgs {
		m := &msgs[i]
		if m.CompactionSummary || m.BackgroundWake != nil || m.GoalTurn != nil || m.InterruptedTurn {
			continue
		}
		appendSearchMessage(&b, m.Role, m.Content)
	}
	return prefix + b.String()
}

func appendSearchMessage(b *strings.Builder, role llm.Role, content string) {
	switch role {
	case llm.RoleUser:
		content = UserMessageDisplayText(content)
	case llm.RoleAssistant:
	default:
		return
	}
	if content != "" {
		b.WriteString(strings.ToLower(content))
		b.WriteByte('\n')
	}
}

func (c *transcriptSearchCache) saved(path string, info os.FileInfo, text string) {
	c.store(path, searchText{info, text})
	if err := saveSearchText(path, info, text); err != nil {
		slog.Debug("could not persist session search text", "error", err)
	}
}

func saveSearchText(path string, info os.FileInfo, text string) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, messagesFile)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	actual, err := file.Stat()
	if err != nil {
		return err
	}
	if !sameSearchSource(info, actual) {
		return os.ErrInvalid
	}
	return writeSearchSidecar(root, info, searchFileIdentity(file, actual), text)
}
