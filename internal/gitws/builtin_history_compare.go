package gitws

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func builtinChangedFromCommit(ctx context.Context, dir, rev string, folders []string) (string, map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	repo, err := openRepo(dir)
	if err != nil {
		return "", nil, err
	}
	hash, err := repo.ResolveRevision(plumbing.Revision(rev))
	if err != nil {
		return "", nil, fmt.Errorf("git: %s names no commit in %s: %w", rev, dir, err)
	}
	commit, err := repo.CommitObject(*hash)
	if err != nil {
		return "", nil, fmt.Errorf("git: %s names no commit in %s: %w", rev, dir, err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return "", nil, err
	}
	root, err := filepath.EvalSymlinks(wt.Filesystem.Root())
	if err != nil {
		return "", nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, err
	}
	prefix, err := filepath.Rel(root, abs)
	if err != nil || prefix == ".." || strings.HasPrefix(prefix, ".."+string(filepath.Separator)) {
		return "", nil, fmt.Errorf("%s is outside the worktree", dir)
	}
	if prefix == "." {
		prefix = ""
	} else {
		prefix = filepath.ToSlash(prefix) + "/"
	}
	tree, err := commit.Tree()
	if err != nil {
		return "", nil, err
	}
	changed := map[string]string{}
	iter := tree.Files()
	defer iter.Close()
	err = iter.ForEach(func(file *object.File) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, ok := strings.CutPrefix(file.Name, prefix)
		if !ok || !underFolders(file.Name, folders) {
			return nil
		}
		if file.Size > maxCompareBytes {
			same, err := historyLargeFileUnchanged(ctx, dir, rel, file)
			if err != nil {
				return err
			}
			if same {
				return nil
			}
			return tooLarge(rel)
		}
		now, err := fileHash(dir, rel)
		if err != nil {
			return err
		}
		reader, err := file.Reader()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(reader, maxCompareBytes+1))
		closeErr := reader.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if len(data) > maxCompareBytes {
			return tooLarge(rel)
		}
		if now != contentHash(data) {
			changed[rel] = now
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return hash.String(), changed, nil
}

// Compare a large unchanged blob without buffering it. A hard scan cap prevents
// a hostile checkout from forcing an unbounded read on each baseline.
func historyLargeFileUnchanged(ctx context.Context, dir, rel string, file *object.File) (bool, error) {
	const maxLargeScan = 64 << 20
	if file.Size > maxLargeScan {
		return false, tooLarge(rel)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }()
	name := filepath.FromSlash(rel)
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != file.Size {
		return false, nil
	}
	f, err := openRegularIn(root, lookedFile{name: name, info: info})
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	h := plumbing.NewHasher(plumbing.BlobObject, file.Size)
	buf := make([]byte, 32<<10)
	bounded := io.LimitReader(f, file.Size+1)
	var read int64
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, e := bounded.Read(buf)
		read += int64(n)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return false, e
		}
	}
	return read == file.Size && h.Sum() == file.Hash, nil
}
