// Package sessioncmd provides shared command parsing and archive file operations.
package sessioncmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
)

// ParseImport parses already tokenized import arguments.
func ParseImport(args []string) (path, project string, err error) {
	path, project, _, err = parseImport(args, false)
	return
}

// ParseImportWithSessionsDir also accepts the CLI's sessions root option.
func ParseImportWithSessionsDir(args []string) (path, project, sessionsDir string, err error) {
	return parseImport(args, true)
}

func parseImport(args []string, allowRoot bool) (path, project, root string, err error) {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			name, val, hasValue := strings.Cut(arg, "=")
			key := name
			if name == "-p" {
				key = "--project"
			}
			if key != "--project" && (!allowRoot || key != "--sessions-dir") {
				return "", "", "", fmt.Errorf("unknown option %q", name)
			}
			if seen[key] {
				return "", "", "", fmt.Errorf("duplicate option %s", key)
			}
			seen[key] = true
			if !hasValue {
				i++
				if i >= len(args) || strings.HasPrefix(args[i], "-") {
					return "", "", "", fmt.Errorf("missing value for %s", name)
				}
				val = args[i]
			}
			if strings.TrimSpace(val) == "" {
				return "", "", "", fmt.Errorf("empty value for %s", name)
			}
			if key == "--project" {
				project = val
			} else {
				root = val
			}
		} else {
			if path != "" {
				return "", "", "", fmt.Errorf("unexpected argument %q", arg)
			}
			if strings.TrimSpace(arg) == "" {
				return "", "", "", errors.New("empty archive path")
			}
			path = arg
		}
	}
	if path == "" {
		return "", "", "", errors.New("archive path is required")
	}
	return
}

// OpenArchive opens only regular files, rejecting symlinks and special files.
func OpenArchive(path string) (*os.File, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return gitws.OpenRegularIn(root, filepath.Base(path))
}

// WriteArchive publishes a complete private file without replacing an existing path.
func WriteArchive(path string, write func(io.Writer) error) (err error) {
	if strings.TrimSpace(path) == "" {
		return errors.New("archive path is empty")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".coddy-archive-*")
	if err != nil {
		return err
	}
	defer func() {
		if removeErr := os.Remove(f.Name()); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary archive: %w", removeErr))
		}
	}()
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close temporary archive: %w", closeErr))
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
