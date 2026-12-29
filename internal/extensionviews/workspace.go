package extensionviews

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func workspaceName(s string) bool {
	return name(s) && !strings.HasPrefix(s, ".") && filepath.IsLocal(s) && filepath.Base(s) == s && !strings.ContainsAny(s, `/\`)
}

// workspaceRoot opens one checked component at a time, retaining the directory
// handle rather than resolving the complete path again after validation.
func workspaceRoot(cwd, dir string) (*os.Root, error) {
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	if dir == "" || dir == "." {
		return root, nil
	}
	if !filepath.IsLocal(dir) {
		_ = root.Close()
		return nil, errors.New("invalid folder")
	}
	for _, part := range strings.Split(filepath.FromSlash(dir), string(filepath.Separator)) {
		if !workspaceName(part) {
			_ = root.Close()
			return nil, errors.New("invalid folder")
		}
		st, e := root.Lstat(part)
		if e != nil || !st.IsDir() {
			_ = root.Close()
			return nil, errors.New("folder unavailable")
		}
		next, e := root.OpenRoot(part)
		if e != nil {
			_ = root.Close()
			return nil, errors.New("folder unavailable")
		}
		opened, e := next.Stat(".")
		if e != nil || !opened.IsDir() || !os.SameFile(st, opened) {
			_ = next.Close()
			_ = root.Close()
			return nil, errors.New("folder unavailable")
		}
		_ = root.Close()
		root = next
	}
	return root, nil
}

func previewFile(cwd, dir, row string) string {
	const missing = "Preview unavailable"
	if !workspaceName(row) {
		return missing
	}
	root, err := workspaceRoot(cwd, dir)
	if err != nil {
		return missing
	}
	defer func() { _ = root.Close() }()
	st, err := root.Lstat(row)
	if err != nil || !st.Mode().IsRegular() {
		return missing
	}
	f, err := workspaceOpenRegular(root, row, st)
	if err != nil {
		return missing
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return missing
	}
	s := string(data)
	if strings.ContainsRune(s, 0) {
		return missing
	}
	if len(data) == 4096 {
		for len(s) > 4092 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	if !utf8.ValidString(s) {
		return missing
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return ' '
		}
		return r
	}, s)
}

func directory(cwd, dir string) ([]string, error) {
	root, err := workspaceRoot(cwd, dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errors.New("folder unavailable")
	}
	list, err := f.ReadDir(1000)
	if err != nil && len(list) == 0 && err != io.EOF {
		return nil, err
	}
	out := []string{}
	for _, e := range list {
		n := e.Name()
		if !workspaceName(n) || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}

// workspaceOpenRegular verifies the descriptor, not just the entry looked up earlier.
func workspaceOpenRegular(root *os.Root, row string, looked os.FileInfo) (*os.File, error) {
	f, err := root.OpenFile(row, workspaceReadFlags, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(looked, opened) {
		_ = f.Close()
		return nil, errors.New("file unavailable")
	}
	return f, nil
}
