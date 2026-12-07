package fs

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// ResolvePath returns an absolute path. A leading "~" names the current
// user's home as it does in an @ mention, and any other relative path resolves
// against cwd. The shell form "~user" is not expanded: user database lookup is
// not portable across the supported operating systems, and mentions treat it
// as an ordinary relative path too. When the process has no home directory the
// path keeps its literal leading tilde rather than failing every filesystem
// tool in that environment.
func ResolvePath(path, cwd string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			return filepath.Join(home, filepath.FromSlash(path[1:]))
		}
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cwd, path)
}

// sessionStoreRoot returns the Coddy session-store root (the parent of the active
// session bundle <root>/<id>). Filesystem search tools hide this directory so that
// other sessions' transcripts can never leak into the current session's context.
// Returns "" when disk persistence is off (no SessionDir).
func sessionStoreRoot(sessionDir string) string {
	sd := strings.TrimSpace(sessionDir)
	if sd == "" {
		return ""
	}
	return filepath.Dir(filepath.Clean(sd))
}

// isWithinDir reports whether path is dir itself or located inside dir.
func isWithinDir(path, dir string) bool {
	if dir == "" || strings.TrimSpace(path) == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// grepLineFilePath extracts the file path from a ripgrep/grep "path:line:content"
// record, including records whose Windows drive path contains a colon.
func grepLineFilePath(line string) string {
	for start := 0; start < len(line); {
		idx := strings.IndexByte(line[start:], ':')
		if idx < 0 {
			break
		}
		idx += start
		numberStart := idx + 1
		numberEnd := numberStart
		for numberEnd < len(line) && line[numberEnd] >= '0' && line[numberEnd] <= '9' {
			numberEnd++
		}
		if numberEnd > numberStart && numberEnd < len(line) && line[numberEnd] == ':' {
			return line[:idx]
		}
		start = idx + 1
	}
	return ""
}

// dropStoreLines removes grep result lines whose file path is inside storeRoot.
func dropStoreLines(output, storeRoot string) string {
	if storeRoot == "" {
		return output
	}
	lines := strings.Split(output, "\n")
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		if p := grepLineFilePath(ln); p != "" && isWithinDir(p, storeRoot) {
			continue
		}
		kept = append(kept, ln)
	}
	return strings.Join(kept, "\n")
}

// dropStorePaths removes file paths located inside storeRoot.
func dropStorePaths(paths []string, storeRoot string) []string {
	if storeRoot == "" {
		return paths
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if isWithinDir(p, storeRoot) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func recordFileMutation(env *tooling.Env, paths ...string) {
	if env.RecordFileMutation != nil {
		seen := make(map[string]bool, len(paths))
		var actual []string
		for _, path := range paths {
			if path != "" && !seen[path] {
				actual = append(actual, path)
				seen[path] = true
			}
		}
		env.RecordFileMutation(actual...)
	}
}

// entryMutationPath resolves the parent before a rename or removal, without
// following the final symlink: these operations change the entry, not its target.
func entryMutationPath(path string) string {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(real, base)
	}
	return ""
}

// observeFilePath snapshots the root actually used by read or grep. Search
// roots cover their results without interpreting stdout as filesystem paths.
// This collects only metadata, never opens another file, and omits the
// resolved identity if the path changed while the tool was running.
func observeFilePath(env *tooling.Env, path string, info os.FileInfo) func() {
	record := env.RecordFileObservation
	if record == nil || (env.ReadPathAllowed != nil && !env.ReadPathAllowed(path)) {
		return func() {}
	}
	lexical, err := filepath.Abs(path)
	if err != nil {
		return func() {}
	}
	entry := entryMutationPath(path)
	resolved, resolveErr := filepath.EvalSymlinks(path)
	return func() {
		if env.ReadPathAllowed != nil && !env.ReadPathAllowed(path) {
			return
		}
		if resolveErr != nil {
			record(lexical)
			return
		}
		if current, err := filepath.EvalSymlinks(path); err != nil || current != resolved {
			record(lexical)
			return
		}
		// Check permissions before looking at the resolved name. The allowed
		// paths are evidence only, not a way to authorize a tool call.
		paths := []string{lexical}
		if entry != "" && entry != lexical && entry != resolved &&
			(env.ReadPathAllowed == nil || env.ReadPathAllowed(entry)) {
			paths = append(paths, entry)
		}
		if resolved != lexical && (env.ReadPathAllowed == nil || env.ReadPathAllowed(resolved)) {
			if current, err := os.Stat(resolved); err == nil && os.SameFile(info, current) {
				paths = append(paths, resolved)
			}
		}
		record(paths...)
	}
}
