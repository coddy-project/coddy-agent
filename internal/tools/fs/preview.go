package fs

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// EditPreview is the exact UTF-8 input and output of a native edit. Missing and
// empty files have distinct versions. Never send a special file to an editor.
type EditPreview struct {
	Path    string `json:"path"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Version string `json:"version"`
}

const editorLimit = 1 << 20

func PreviewEdit(cwd, tool, input string) (EditPreview, error) {
	var p EditPreview
	args, err := tooling.ParseArgs[writeArgs](input)
	if err != nil {
		return p, err
	}
	p.Path = ResolvePath(args.Path, cwd)
	rel, err := filepath.Rel(cwd, p.Path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || args.Path == "" {
		return p, errors.New("invalid editor path")
	}
	p.Path = filepath.Join(cwd, rel)
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return p, err
	}
	defer func() { _ = root.Close() }()
	// Reject symlink components, including dangling links on a new file.
	for name := rel; name != "."; name = filepath.Dir(name) {
		info, e := root.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || info.Mode()&os.ModeSymlink != 0 {
			return p, errors.New("unsafe editor path")
		}
		if name == rel && (!info.Mode().IsRegular() || info.Size() > editorLimit) {
			return p, errors.New("unsupported editor file")
		}
	}
	f, err := root.Open(rel)
	if errors.Is(err, os.ErrNotExist) && tool == "write" {
		p.Version = "missing"
		err = nil
	} else {
		if err != nil {
			return p, err
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(io.LimitReader(f, editorLimit+1))
		if err != nil || len(data) > editorLimit || !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
			return p, errors.New("unsupported editor content")
		}
		p.Before = string(data)
		p.Version = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	switch tool {
	case "read":
		p.After = p.Before
	case "write":
		p.After = args.Content
	case "edit":
		a, e := tooling.ParseArgs[editArgs](input)
		if e != nil {
			return p, e
		}
		p.After, err = editText(p.Before, a)
	case "apply_patch":
		a, e := tooling.ParseArgs[applyPatchArgs](input)
		if e != nil {
			return p, e
		}
		patch := a.Patch
		if strings.TrimSpace(patch) == "" {
			patch = a.Diff
		}
		if strings.TrimSpace(patch) == "" {
			return p, errors.New("empty patch")
		}
		p.After, err = applyPatch(p.Before, patch)
	default:
		return p, errors.New("unsupported editor tool")
	}
	if len(p.After) > editorLimit || strings.IndexByte(p.After, 0) >= 0 {
		return p, errors.New("unsupported editor result")
	}
	return p, err
}
