package session

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const (
	archiveFormat        = "coddy.session"
	archiveVersion       = 1
	archiveFiles         = 10000
	archiveBytes         = 1 << 30
	archiveWireBytes     = archiveBytes + 32<<20
	archiveManifestBytes = 4 << 20
)

var (
	ErrArchiveInvalid = errors.New("invalid session archive")
	ErrArchiveLimit   = errors.New("session archive exceeds limits")
	ErrArchiveModel   = errors.New("select an available destination model")
)

type archiveManifest struct {
	Format       string         `json:"format"`
	Version      int            `json:"version"`
	Files        []archiveEntry `json:"files"`
	Excluded     []string       `json:"excluded,omitempty"`
	Dependencies []string       `json:"dependencies,omitempty"`
}

type archiveEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Only the paths consumed as saved session data travel. In particular a
// newly added state file is not automatically an importable capability.
func portablePath(name string) bool {
	for depth := 0; strings.HasPrefix(name, "subagents/"); depth++ {
		id, tail, ok := strings.Cut(name[len("subagents/"):], "/")
		if !ok || depth >= maxChildNesting || ValidateFolderSessionID(id) != nil {
			return false
		}
		name = tail
	}
	switch name {
	case sessionMetaFile, messagesFile, uiLogFile, "stats.json", "todos/active.md", "rewind_undo/snapshot.json", "rewind_undo/tail.json":
		return true
	}
	if strings.HasPrefix(name, "rewind_undo/tool_calls/") {
		name = strings.TrimPrefix(name, "rewind_undo/")
	}
	parts := strings.Split(name, "/")
	if len(parts) == 2 {
		switch parts[0] {
		case "assets":
			return true
		case "plans":
			return strings.HasSuffix(parts[1], ".plan.md")
		case "artifacts":
			if parts[1] == "manifest.json" {
				return true
			}
			digest, err := hex.DecodeString(parts[1])
			return err == nil && len(digest) == sha256.Size
		}
	}
	if len(parts) != 3 {
		return false
	}
	switch parts[0] {
	case "assets":
		return parts[1] == "thumbnails" || parts[1] == "peer-files"
	case "todos":
		return parts[1] == "archive" && strings.HasSuffix(parts[2], ".md")
	case "background":
		return strings.HasPrefix(parts[1], "bg_") && (parts[2] == "meta.json" || parts[2] == "output.log")
	case toolCallsDirName:
		return ValidateToolCallID(parts[1]) == nil && (parts[2] == "args.json" || parts[2] == "result.md" || parts[2] == "meta.json")
	}
	return false
}

func archiveName(name string) bool {
	if len(name) > 2048 || !utf8.ValidString(name) || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:<>"|?*`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for _, s := range strings.Split(name, "/") {
		if len(s) > 255 || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
			return false
		}
		base, _, _ := strings.Cut(s, ".")
		base = strings.ToUpper(strings.TrimSpace(base))
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
			return false
		}
	}
	return true
}

type archiveBudget struct {
	names map[string]bool
	bytes int64
}

func (b *archiveBudget) add(name string, size int64) error {
	if !archiveName("session/"+name) || !portablePath(name) || size < 0 {
		return ErrArchiveInvalid
	}
	key := cases.Fold().String(norm.NFC.String(name))
	if b.names[key] {
		return ErrArchiveInvalid
	}
	if b.names == nil {
		b.names = make(map[string]bool)
	}
	b.names[key] = true
	if len(b.names) > archiveFiles || size > archiveFileLimit(name) || size > archiveBytes-b.bytes {
		return ErrArchiveLimit
	}
	b.bytes += size
	return nil
}

func archiveFileLimit(name string) int64 {
	_, leaf := splitBundlePath(name)
	switch leaf {
	case messagesFile, "rewind_undo/tail.json", uiLogFile:
		return 64 << 20
	}
	if !strings.HasPrefix(leaf, "assets/") && strings.HasSuffix(leaf, ".json") && !strings.HasSuffix(leaf, "/args.json") {
		return 4 << 20
	}
	return 512 << 20
}

func writeArchive(ctx context.Context, out io.Writer, dir string, manifest archiveManifest) (int64, error) {
	var budget archiveBudget
	var z *zip.Writer
	if out != nil {
		z = zip.NewWriter(out)
	}
	for i := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		e := &manifest.Files[i]
		name := strings.TrimPrefix(e.Path, "session/")
		file := filepath.Join(dir, filepath.FromSlash(name))
		fi, err := os.Stat(file)
		if err != nil {
			return 0, err
		}
		if _, leaf := splitBundlePath(name); z != nil || !strings.HasPrefix(leaf, "assets/") {
			e.Size = fi.Size()
		}
		if err := budget.add(name, e.Size); err != nil {
			return 0, err
		}
		if z == nil {
			e.SHA256 = strings.Repeat("0", 64)
			continue
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: e.Path, Method: zip.Store})
		if err != nil {
			return 0, err
		}
		f, err := os.Open(file)
		if err != nil {
			return 0, err
		}
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, hash), searchContextReader{ctx, f})
		_ = f.Close()
		if err != nil {
			return 0, err
		}
		if n != e.Size {
			return 0, ErrArchiveInvalid
		}
		e.SHA256 = hex.EncodeToString(hash.Sum(nil))
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return 0, err
	}
	if len(data) > archiveManifestBytes {
		return 0, ErrArchiveLimit
	}
	if err := checkArchiveJSON(ctx, data); err != nil {
		return 0, err
	}
	if z != nil {
		w, err := z.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
		if err != nil {
			return 0, err
		}
		if _, err = w.Write(data); err != nil {
			return 0, err
		}
		if err := z.Close(); err != nil {
			return 0, err
		}
	}
	return budget.bytes, nil
}

// v1 uses a single ordinary ZIP directory without ZIP64 or a comment. Bound
// it before archive/zip allocates a File for every directory record.
func archiveDirectory(f *os.File, n int64) (*zip.Reader, error) {
	return boundedZipDirectory(f, n, 2, false)
}

func boundedZipDirectory(f *os.File, n int64, minimum int, allowComment bool) (*zip.Reader, error) {
	var end [22]byte
	if n < int64(len(end)) {
		return nil, ErrArchiveInvalid
	}
	offset := n - int64(len(end))
	if _, err := f.ReadAt(end[:], offset); err != nil {
		return nil, err
	}
	const signature = "PK\x05\x06"
	le := binary.LittleEndian
	// git archive appends a commit ID as a ZIP comment. Search at most
	// the 16-bit comment length and validate the same record as archive/zip.
	if allowComment && string(end[:4]) != signature {
		tail := make([]byte, min(n, 65535+int64(len(end))))
		if _, err := f.ReadAt(tail, n-int64(len(tail))); err != nil {
			return nil, err
		}
		i := bytes.LastIndex(tail[:len(tail)-len(end)+len(signature)], []byte(signature))
		if i < 0 {
			return nil, ErrArchiveInvalid
		}
		copy(end[:], tail[i:])
		offset = n - int64(len(tail)-i)
	}
	if string(end[:4]) != signature || le.Uint32(end[4:]) != 0 || int64(le.Uint16(end[20:])) != n-offset-int64(len(end)) {
		return nil, ErrArchiveInvalid
	}
	size := int64(le.Uint32(end[12:]))
	count := int(le.Uint16(end[10:]))
	if size > 8<<20 || count > archiveFiles+1 {
		return nil, ErrArchiveLimit
	}
	if size+int64(le.Uint32(end[16:])) != offset || count < minimum {
		return nil, ErrArchiveInvalid
	}
	z, err := zip.NewReader(f, n)
	if err != nil || len(z.File) != count {
		return nil, ErrArchiveInvalid
	}
	return z, nil
}

func readArchive(ctx context.Context, src io.Reader, stage string) (archiveManifest, int64, error) {
	var manifest archiveManifest
	f, err := os.CreateTemp(stage, "upload-*")
	if err != nil {
		return manifest, 0, err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	n, err := io.Copy(f, io.LimitReader(searchContextReader{ctx, src}, archiveWireBytes+1))
	if err != nil {
		return manifest, 0, err
	}
	files := make(map[string]*zip.File)
	manifest, size, err := readArchiveIndex(ctx, f, n, files)
	if err != nil {
		return manifest, 0, err
	}
	if free, _, err := platform.DiskFree(stage); err == nil && size > 0 && free < uint64(size) {
		return manifest, 0, syscall.ENOSPC
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return manifest, 0, err
	}
	defer func() { _ = root.Close() }()
	for _, e := range manifest.Files {
		if err := extractArchiveEntry(ctx, root, files[e.Path], e); err != nil {
			return manifest, 0, err
		}
	}
	return manifest, size, nil
}

// ReceiveSessionArchive checks a remote export before its caller publishes
// the file. The console already owns a private temporary file, so validation
// needs neither an in-memory copy nor a second pass over attachment data.
func ReceiveSessionArchive(ctx context.Context, dst io.Writer, src io.Reader) error {
	f, direct := dst.(*os.File)
	if !direct {
		var err error
		f, err = os.CreateTemp("", "coddy-receive-*.zip")
		if err != nil {
			return err
		}
		defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	}
	n, err := io.Copy(f, io.LimitReader(searchContextReader{ctx, src}, archiveWireBytes+1))
	if err != nil {
		return err
	}
	if _, _, err = readArchiveIndex(ctx, f, n, make(map[string]*zip.File)); err != nil {
		return err
	}
	if !direct {
		_, err = io.Copy(dst, searchContextReader{ctx, io.NewSectionReader(f, 0, n)})
	}
	return err
}

func readArchiveIndex(ctx context.Context, f *os.File, n int64, files map[string]*zip.File) (archiveManifest, int64, error) {
	var manifest archiveManifest
	if n > archiveWireBytes {
		return manifest, 0, ErrArchiveLimit
	}
	z, err := archiveDirectory(f, n)
	if err != nil {
		return manifest, 0, err
	}
	for _, entry := range z.File {
		if !entry.Mode().IsRegular() || entry.Flags&1 != 0 || entry.NonUTF8 || files[entry.Name] != nil || !archiveName(entry.Name) {
			return manifest, 0, ErrArchiveInvalid
		}
		files[entry.Name] = entry
	}
	index := files["manifest.json"]
	if index == nil {
		return manifest, 0, ErrArchiveInvalid
	}
	if index.UncompressedSize64 > archiveManifestBytes {
		return manifest, 0, ErrArchiveLimit
	}
	r, err := index.Open()
	if err != nil {
		return manifest, 0, ErrArchiveInvalid
	}
	data, err := io.ReadAll(io.LimitReader(r, archiveManifestBytes+1))
	_ = r.Close()
	if err != nil || len(data) > archiveManifestBytes {
		return manifest, 0, ErrArchiveInvalid
	}
	if err := checkArchiveJSON(ctx, data); err != nil {
		return manifest, 0, err
	}
	if json.Unmarshal(data, &manifest) != nil || manifest.Format != archiveFormat || manifest.Version != archiveVersion || len(manifest.Files) != len(files)-1 {
		return manifest, 0, ErrArchiveInvalid
	}
	var budget archiveBudget
	for _, e := range manifest.Files {
		name, ok := strings.CutPrefix(e.Path, "session/")
		if !ok {
			return manifest, 0, ErrArchiveInvalid
		}
		if err := budget.add(name, e.Size); err != nil {
			return manifest, 0, err
		}
		entry := files[e.Path]
		if entry == nil || e.Size < 0 || entry.UncompressedSize64 != uint64(e.Size) || len(e.SHA256) != 64 {
			return manifest, 0, ErrArchiveInvalid
		}
	}
	if files["session/session.json"] == nil || files["session/messages.json"] == nil {
		return manifest, 0, ErrArchiveInvalid
	}
	return manifest, budget.bytes, nil
}

func extractArchiveEntry(ctx context.Context, root *os.Root, entry *zip.File, e archiveEntry) error {
	mode := os.FileMode(0600)
	_, leaf := splitBundlePath(strings.TrimPrefix(e.Path, "session/"))
	if strings.HasPrefix(leaf, "assets/") || (strings.HasPrefix(leaf, "artifacts/") && leaf != "artifacts/manifest.json") {
		mode = 0400
	}
	return extractZipFile(ctx, root, entry, e, mode)
}

func extractZipFile(ctx context.Context, root *os.Root, entry *zip.File, e archiveEntry, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := entry.Open()
	if err != nil {
		return ErrArchiveInvalid
	}
	defer func() { _ = r.Close() }()
	path := filepath.FromSlash(e.Path)
	if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(searchContextReader{ctx, r}, e.Size+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) || ctx.Err() != nil {
			return err
		}
		return fmt.Errorf("%w: %w", ErrArchiveInvalid, err)
	}
	if n != e.Size || e.SHA256 != "" && hex.EncodeToString(hash.Sum(nil)) != e.SHA256 {
		return ErrArchiveInvalid
	}
	return nil
}
