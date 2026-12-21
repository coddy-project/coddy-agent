package workspace

import (
	"errors"
	"path/filepath"
)

// RelativePaths resolves existing files and folders inside one checkout.
// A single invalid path rejects the batch so indices keep their meaning.
func RelativePaths(cwd string, paths []string) ([]string, error) {
	invalid := errors.New("expected up to 256 existing workspace paths")
	if len(paths) > 256 || !filepath.IsAbs(cwd) {
		return nil, invalid
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, invalid
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			if !filepath.IsLocal(p) {
				return nil, invalid
			}
			p = filepath.Join(cwd, p)
		}
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, invalid
		}
		rel, err := filepath.Rel(root, target)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, invalid
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}
