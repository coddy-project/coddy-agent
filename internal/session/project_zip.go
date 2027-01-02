package session

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type projectImport struct {
	info     ProjectArchiveInfo
	manifest projectManifest
	entries  map[string]*zip.File
	sources  int64
}

// Read a bounded central directory before allocating per-entry state. Detect
// Coddy payloads before considering the permissive source-only path.
func (p *projectImport) index(ctx context.Context, f *os.File, n int64) error {
	z, err := boundedZipDirectory(f, n, 1, true)
	if err != nil {
		return err
	}
	p.entries = make(map[string]*zip.File, len(z.File))
	names := projectNames{}
	reserved := false
	for _, file := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := strings.HasSuffix(file.Name, "/")
		path := strings.TrimSuffix(file.Name, "/")
		if err := names.add(path, dir); err != nil {
			return err
		}
		if file.Flags&1 != 0 || file.Method != zip.Store && file.Method != zip.Deflate || file.Mode().Type()&^os.ModeDir != 0 || file.Mode().IsDir() != dir || dir && file.UncompressedSize64 != 0 {
			return ErrArchiveInvalid
		}
		if file.UncompressedSize64 > 512<<20 {
			return ErrArchiveLimit
		}
		lower := strings.ToLower(path)
		if strings.HasPrefix(lower, "session/") && (lower == "session/session.json" || lower == "session/messages.json") || strings.HasPrefix(lower, "blobs/") && len(lower) == len("blobs/")+64 {
			reserved = true
		}
		p.entries[file.Name] = file
	}
	if entry := p.entries["manifest.json"]; entry != nil {
		format, err := p.readManifest(ctx, entry)
		if err != nil {
			return err
		}
		switch format {
		case archiveFormat:
			p.info.Kind = "session"
			return nil
		case projectFormat:
			p.info.Kind = "project"
			return p.checkManifest(ctx)
		case "":
		default:
			if strings.HasPrefix(strings.ToLower(format), "coddy.") {
				return ErrArchiveInvalid
			}
		}
	}
	if reserved {
		return ErrArchiveInvalid
	}
	p.info.Kind = "source"
	p.manifest.Group = workspace.Group{Name: "Imported project"}
	for _, f := range z.File {
		path := strings.TrimSuffix(f.Name, "/")
		if skip, sensitive := projectExcluded(path, true); skip {
			p.info.Excluded = append(p.info.Excluded, path)
			if sensitive {
				p.info.Sensitive = append(p.info.Sensitive, path)
			}
			continue
		}
		info := f.FileInfo()
		e := projectFile{archiveEntry: archiveEntry{Path: "main/" + path, Size: info.Size()}, Directory: info.IsDir(), Executable: info.Mode()&0100 != 0}
		if !e.Directory {
			if err := p.info.count(e.Size); err != nil {
				return err
			}
		}
		p.manifest.Files = append(p.manifest.Files, e)
	}
	if len(p.manifest.Files) == 0 {
		return ErrArchiveInvalid
	}
	p.sources = p.info.Bytes
	return nil
}

func (p *projectImport) readManifest(ctx context.Context, file *zip.File) (string, error) {
	if file.UncompressedSize64 > archiveManifestBytes {
		return "", ErrArchiveLimit
	}
	r, err := file.Open()
	if err != nil {
		return "", ErrArchiveInvalid
	}
	defer func() { _ = r.Close() }()
	raw, err := io.ReadAll(io.LimitReader(searchContextReader{ctx, r}, archiveManifestBytes+1))
	if err != nil || uint64(len(raw)) != file.UncompressedSize64 || !utf8.Valid(raw) {
		return "", ErrArchiveInvalid
	}
	if err := checkArchiveJSON(ctx, raw); err != nil {
		return "", err
	}
	var header struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		if bytes.Contains(bytes.ToLower(raw), []byte("coddy.")) {
			return "", ErrArchiveInvalid
		}
		return "", nil
	}
	if header.Format == projectFormat {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p.manifest); err != nil || p.manifest.Version != projectVersion {
			return "", ErrArchiveInvalid
		}
	}
	return header.Format, nil
}

func (p *projectImport) checkManifest(ctx context.Context) error {
	g := p.manifest.Group
	if !projectNameOK(g.Name) || len(g.Folders) > 64 || len(p.manifest.Files) > archiveFiles || g.ID != "" || g.Revision != "" {
		return ErrArchiveInvalid
	}
	access := map[string]string{"main": "workspace"}
	for i, f := range g.Folders {
		if f.Path != projectRootName(i+1) || f.Branch != "" || len(f.MCPTools) != 0 || f.Access == "" {
			return ErrArchiveInvalid
		}
		access[f.Path] = f.Access
	}
	used := map[string]bool{"manifest.json": true}
	check := func(e archiveEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.info.count(e.Size); err != nil {
			return err
		}
		key := "blobs/" + e.SHA256
		blob := p.entries[key]
		if len(e.SHA256) != 64 || blob == nil || blob.FileInfo().Size() != e.Size {
			return ErrArchiveInvalid
		}
		if _, err := hex.DecodeString(e.SHA256); err != nil {
			return ErrArchiveInvalid
		}
		used[key] = true
		return nil
	}
	names := projectNames{}
	for _, f := range p.manifest.Files {
		if err := names.add(f.Path, f.Directory); err != nil {
			return err
		}
		prefix, path, ok := strings.Cut(f.Path, "/")
		skip, _ := projectExcluded(path, true)
		if !ok || access[prefix] == "" || skip || access[prefix] == "instructions" && (!projectInstructions(path) || f.Directory) {
			return ErrArchiveInvalid
		}
		if f.Directory {
			if f.Size != 0 || f.SHA256 != "" || f.Executable {
				return ErrArchiveInvalid
			}
			continue
		}
		if err := check(f.archiveEntry); err != nil {
			return err
		}
	}
	p.sources = p.info.Bytes
	for _, chat := range p.manifest.Chats {
		if ValidateFolderSessionID(chat.ID) != nil || len(chat.Files) < 2 {
			return ErrArchiveInvalid
		}
		var budget archiveBudget
		paths := projectNames{}
		for _, e := range chat.Files {
			name, ok := strings.CutPrefix(e.Path, "session/")
			if !ok {
				return ErrArchiveInvalid
			}
			if err := paths.add(name, false); err != nil {
				return err
			}
			if err := budget.add(name, e.Size); err != nil {
				return err
			}
			if err := check(e); err != nil {
				return err
			}
		}
	}
	if len(used) != len(p.entries) {
		return ErrArchiveInvalid
	}
	p.info.Excluded, p.info.Warnings = p.manifest.Excluded, p.manifest.Warnings
	return nil
}

func (p *projectImport) extractSources(ctx context.Context, stage string) (workspace.Group, error) {
	g := p.manifest.Group
	root, err := os.OpenRoot(stage)
	if err != nil {
		return g, err
	}
	defer func() { _ = root.Close() }()
	for i := 0; i <= len(g.Folders); i++ {
		if err := root.Mkdir(projectRootName(i), 0700); err != nil {
			return g, err
		}
	}
	for _, f := range p.manifest.Files {
		if err := ctx.Err(); err != nil {
			return g, err
		}
		if f.Directory {
			if err := root.MkdirAll(filepath.FromSlash(f.Path), 0700); err != nil {
				return g, err
			}
			continue
		}
		key := "blobs/" + f.SHA256
		if p.info.Kind == "source" {
			key = strings.TrimPrefix(f.Path, "main/")
		}
		mode := os.FileMode(0600)
		if f.Executable {
			mode = 0700
		}
		if err := extractZipFile(ctx, root, p.entries[key], f.archiveEntry, mode); err != nil {
			return g, err
		}
	}
	for i := range g.Folders {
		g.Folders[i].Path = filepath.Join(stage, projectRootName(i+1))
	}
	g, err = workspace.Validate(filepath.Join(stage, "main"), g)
	if err != nil {
		return g, ErrArchiveInvalid
	}
	return g, nil
}

func (p *projectImport) extractChat(ctx context.Context, stage string, b projectBundle) (projectTree, error) {
	var t projectTree
	dir, err := os.MkdirTemp(stage, "bundle-")
	if err != nil {
		return t, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return t, err
	}
	defer func() { _ = root.Close() }()
	for _, e := range b.Files {
		if err := extractArchiveEntry(ctx, root, p.entries["blobs/"+e.SHA256], e); err != nil {
			return t, err
		}
	}
	t.tree, err = inspectArchive(ctx, filepath.Join(dir, "session"), b.ID, false)
	if err != nil {
		return t, err
	}
	t.files = b.Files
	p.info.addChat(t.tree[0].meta)
	return t, nil
}
