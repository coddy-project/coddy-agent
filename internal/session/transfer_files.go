package session

import (
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
)

const (
	MaxTransferFiles = 4
	MaxTransferBytes = 8 << 20
)

// ValidateTransferPaths rejects ambiguous workspace-relative spellings before
// callers authorize a batch and before the reader opens any file.
func ValidateTransferPaths(paths []string) error {
	if len(paths) > MaxTransferFiles {
		return fmt.Errorf("at most %d files may be transferred", MaxTransferFiles)
	}
	for _, path := range paths {
		if len(path) > 1024 || path == "." || !fs.ValidPath(path) || !filepath.IsLocal(filepath.FromSlash(path)) || strings.ContainsAny(path, `\:<>"|?*`) || strings.IndexFunc(path, unicode.IsControl) >= 0 || !canonicalTransferPathSegments(path) {
			return fmt.Errorf("invalid workspace-relative transfer path %q", path)
		}
	}
	return nil
}

// Windows can collapse trailing dots and spaces during path lookup; reject
// those spellings on all hosts so hooks see the same path the reader uses.
func canonicalTransferPathSegments(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	return true
}

// ReadTransferFiles snapshots a batch from the caller's workspace. The caller
// must authorize reading every requested path before invoking this function.
func ReadTransferFiles(cwd string, paths []string) ([]acp.ImagePartRef, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := ValidateTransferPaths(paths); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(cwd) {
		return nil, fmt.Errorf("transfer requires an absolute workspace directory")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var parts []acp.ImagePartRef
	remaining := int64(MaxTransferBytes)
	for _, path := range paths {
		data, err := readTransferFile(root, filepath.FromSlash(path), remaining)
		if err != nil {
			return nil, err
		}
		remaining -= int64(len(data))
		typ := mime.TypeByExtension(filepath.Ext(path))
		if typ == "" {
			typ = http.DetectContentType(data)
		}
		typ, _, err = mime.ParseMediaType(typ)
		if err != nil {
			return nil, err
		}
		parts = append(parts, acp.ImagePartRef{Name: filepath.Base(path), DataURL: "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data)})
	}
	return parts, nil
}

func readTransferFile(root *os.Root, name string, limit int64) ([]byte, error) {
	// Pin each real directory before descending. A component swapped for a link
	// cannot redirect later lookups to another file after authorization.
	dir := root
	defer func() {
		if dir != root {
			_ = dir.Close()
		}
	}()
	components := strings.Split(name, string(filepath.Separator))
	for _, c := range components[:len(components)-1] {
		before, err := dir.Lstat(c)
		if err != nil {
			return nil, err
		}
		if !before.IsDir() {
			return nil, fmt.Errorf("invalid directory in %q", name)
		}
		next, err := dir.OpenRoot(c)
		if err != nil {
			return nil, err
		}
		after, err := next.Stat(".")
		if err != nil || !os.SameFile(before, after) {
			_ = next.Close()
			return nil, fmt.Errorf("directory changed in %q", name)
		}
		if dir != root {
			_ = dir.Close()
		}
		dir = next
	}
	f, err := gitws.OpenRegularIn(dir, components[len(components)-1])
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("attachments exceed %d bytes", MaxTransferBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("attachments exceed %d bytes", MaxTransferBytes)
	}
	return data, nil
}
