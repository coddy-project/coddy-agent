package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
)

const (
	maxPeerQueuedFiles = 16
	maxPeerQueuedBytes = 16 << 20
	maxPeerSavedFiles  = 128
	maxPeerSavedBytes  = 64 << 20
)

// PeerFile describes a read-only snapshot in the receiving session, not a
// path in the sending workspace. Its name and content are untrusted.
type PeerFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int    `json:"size"`
}

type peerFileSnapshot struct {
	name string
	data []byte
}

func peerFilesSize(files []peerFileSnapshot) (size int) {
	for _, f := range files {
		size += len(f.data)
	}
	return size
}

func peerFileUsage(mail []queuedPeerMessage) (count, size int) {
	for _, message := range mail {
		count += len(message.files)
		size += peerFilesSize(message.files)
	}
	return count, size
}

func (m *Manager) capturePeerFiles(ctx context.Context, cwd string, paths []string, authorize func(context.Context, string) error) ([]peerFileSnapshot, error) {
	if err := ValidateTransferPaths(paths); err != nil {
		return nil, err
	}
	var store string
	if m.store != nil && m.store.Root != "" {
		var err error
		store, err = canonicalDir(m.store.Root)
		if err != nil {
			return nil, fmt.Errorf("peer attachment session store unavailable: %w", err)
		}
		cwd, err = canonicalDir(cwd)
		if err != nil {
			return nil, fmt.Errorf("peer attachment workspace unavailable: %w", err)
		}
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if store != "" && within(filepath.Join(cwd, filepath.FromSlash(path)), store) {
			return nil, fmt.Errorf("peer attachments may not read from the session store")
		}
		if err := authorize(ctx, path); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parts, err := ReadTransferFiles(cwd, paths)
	if err != nil {
		return nil, err
	}
	files := make([]peerFileSnapshot, 0, len(parts))
	remaining := MaxTransferBytes
	seen := make(map[[sha256.Size]byte]bool)
	for _, part := range parts {
		header, payload, ok := strings.Cut(part.DataURL, ",")
		if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") || len(payload) > base64.StdEncoding.EncodedLen(remaining) {
			return nil, fmt.Errorf("invalid or oversized peer snapshot")
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil || len(data) > remaining {
			return nil, fmt.Errorf("invalid or oversized peer snapshot")
		}
		remaining -= len(data)
		digest := sha256.Sum256(data)
		if seen[digest] {
			continue
		}
		seen[digest] = true
		files = append(files, peerFileSnapshot{name: part.Name, data: data})
	}
	return files, nil
}

// openPeerAssetDir pins both directory components and rejects links, including
// a link replacement between inspection and open. The session bundle itself
// comes from the live receiver, not from either tool's arguments.
func openPeerAssetDir(sessionDir string) (*os.Root, error) {
	if !filepath.IsAbs(sessionDir) {
		return nil, fmt.Errorf("peer assets require a persisted session")
	}
	info, err := os.Lstat(sessionDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid peer session directory")
	}
	sessionRoot, err := os.OpenRoot(sessionDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sessionRoot.Close() }()
	actual, err := sessionRoot.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		return nil, fmt.Errorf("peer session directory changed")
	}
	assets, err := openPeerAssetSubdir(sessionRoot, filepath.Base(AssetsPath(sessionDir)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = assets.Close() }()
	return openPeerAssetSubdir(assets, "peer-files")
}

func openPeerAssetSubdir(root *os.Root, name string) (*os.Root, error) {
	if err := root.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid peer asset directory")
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		_ = dir.Close()
		return nil, fmt.Errorf("peer asset directory changed")
	}
	return dir, nil
}

// The recipient delivery gate serializes storage quota checks and publication.
// The returned finalizer closes the directory and rolls back only new files
// when the recipient no longer has authority to receive this batch.
func savePeerFiles(sessionDir string, files []peerFileSnapshot) (out []PeerFile, finish func(bool), err error) {
	dir, err := openPeerAssetDir(sessionDir)
	if err != nil {
		return nil, nil, err
	}
	var created []string
	settle := func(commit bool) {
		if !commit {
			for _, name := range created {
				_ = dir.Remove(name)
			}
		}
		_ = dir.Close()
	}
	defer func() {
		if err != nil {
			settle(false)
		}
	}()
	listing, err := dir.Open(".")
	if err != nil {
		return nil, nil, err
	}
	entries, err := listing.ReadDir(maxPeerSavedFiles + 1)
	_ = listing.Close()
	if err != nil && err != io.EOF {
		return nil, nil, err
	}
	if len(entries) > maxPeerSavedFiles {
		return nil, nil, fmt.Errorf("peer asset file quota exceeded")
	}
	var used int64
	for _, entry := range entries {
		info, err := dir.Lstat(entry.Name())
		if err != nil {
			return nil, nil, err
		}
		used += info.Size()
		if used > maxPeerSavedBytes {
			return nil, nil, fmt.Errorf("peer asset byte quota exceeded")
		}
	}
	for _, file := range files {
		name := fmt.Sprintf("peer-%x%s", sha256.Sum256(file.data), plainExt(filepath.Ext(file.name)))
		prev, e := gitws.OpenRegularIn(dir, name)
		switch {
		case e == nil:
			data, e := io.ReadAll(io.LimitReader(prev, int64(len(file.data))+1))
			_ = prev.Close()
			if e != nil || !bytes.Equal(data, file.data) {
				return nil, nil, fmt.Errorf("peer asset contents changed")
			}
		case os.IsNotExist(e):
			used += int64(len(file.data))
			if len(entries)+len(created) >= maxPeerSavedFiles || used > maxPeerSavedBytes {
				return nil, nil, fmt.Errorf("peer asset storage quota exceeded")
			}
			if err := writePeerAsset(dir, name, file.data); err != nil {
				return nil, nil, err
			}
			created = append(created, name)
		default:
			return nil, nil, e
		}
		out = append(out, PeerFile{Name: file.name, Path: filepath.Join(dir.Name(), name), Size: len(file.data)})
	}
	return out, settle, nil
}

func writePeerAsset(dir *os.Root, name string, data []byte) error {
	tmp := ".peer-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(tmp) }()
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Rename publishes the complete snapshot without following or writing to
	// a destination link. No workspace name is ever used as a path component.
	return dir.Rename(tmp, name)
}
