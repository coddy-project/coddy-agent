package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/textenc"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func relPathHasHiddenSegment(rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// ReadTool returns the read built-in: file contents with optional line window, or directory listing when the path is a directory.
func ReadTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        "read",
			Description: "Read a file as text, or list a directory's entries. Text in another encoding (UTF-16, a legacy code page) is converted to UTF-8. A PNG, JPEG, GIF or WebP image (told by its content, not its name) is shown to you as a picture when your model accepts images: use it to look at a screenshot, a diagram or a rendered page instead of guessing from its name; local image files up to 32 MiB, a GIF as its first frame. Any other binary file (a PDF, an archive), and a picture your model cannot take, is refused with its type and size instead of its bytes. For files, optional offset and limit select a 1-based line range (offset defaults to 1). For directories, list immediate children or recurse with recursive. Output is capped by tools.output_limits.read; if it is truncated, page with offset/limit. Read results are ephemeral: once you move on, an unmarked page collapses to a placeholder and is dropped as stale after you write to that file. Set keep:true (or call keep_result) to pin a page whose contents you will need later.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Path to a file or directory (absolute or relative to working directory)",
					},
					"offset": map[string]interface{}{
						"type":        "integer",
						"description": "For files: 1-based start line (optional)",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "For files: maximum number of lines to read from offset (optional)",
					},
					"recursive": map[string]interface{}{
						"type":        "boolean",
						"description": "For directories: include subdirectories recursively (default: false)",
					},
					"show_hidden": map[string]interface{}{
						"type":        "boolean",
						"description": "For directories: include dotfiles and dot-directories (default: false)",
					},
					"keep": map[string]interface{}{
						"type":        "boolean",
						"description": "Pin this page in context: it survives eviction until you write to the file (default: false).",
					},
				},
				"required": []string{"path"},
			},
		},
		Execute: executeRead,
	}
}

type readArgs struct {
	Path       string `json:"path"`
	Offset     int    `json:"offset"`
	Limit      int    `json:"limit"`
	Recursive  bool   `json:"recursive"`
	ShowHidden bool   `json:"show_hidden"`
	// Keep pins this page against context eviction. It is consumed by the agent's
	// context-projection pass (internal/agent), not by executeRead.
	Keep bool `json:"keep"`
}

func executeRead(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[readArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", fmt.Errorf("read: path is required")
	}

	path := ResolvePath(args.Path, env.CWD)
	if env.EvalScript {
		if env.ReadPathAllowed != nil && !env.ReadPathAllowed(path) {
			return "", fmt.Errorf("read: path is outside the permitted workspace")
		}
		return readEvalFile(ctx, args, path, env)
	}

	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	record := observeFilePath(env, path, st)
	if st.IsDir() {
		content, err := listDirContent(path, args.Recursive, args.ShowHidden)
		if err == nil {
			record()
		}
		return content, err
	}

	// A picture over the limit is refused by its size on disk, before the
	// whole file is loaded to be refused anyway.
	if st.Size() > readImageMaxBytes {
		if kind := sniffFileHead(path); readImageFormats[kind] != "" {
			return "", oversizedImage(args.Path, kind, st.Size(), env)
		}
	}
	var data []byte
	if kind := sniffFileHead(path); readImageFormats[kind] != "" {
		f, openErr := os.Open(path)
		if openErr != nil {
			return "", fmt.Errorf("read: %w", openErr)
		}
		data, err = io.ReadAll(io.LimitReader(f, readImageMaxBytes+1))
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil && len(data) > readImageMaxBytes {
			return "", oversizedImage(args.Path, kind, int64(len(data)), env)
		}
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if kind := sniffKind(data); readImageFormats[kind] != "" {
		content, err := readImage(args.Path, path, data, kind, env)
		if err == nil {
			record()
		}
		return content, err
	}

	return renderReadText(args, data, record)
}

func readEvalFile(ctx context.Context, args readArgs, path string, env *tooling.Env) (result string, returnErr error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f, err := openNonblock(path)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("read: not a regular file")
	}
	const limit = 4 * 1024 * 1024
	if st.Size() > limit {
		return "", fmt.Errorf("read: file exceeds 4 MiB limit")
	}
	data, err := io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, reader: f}, limit+1))
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if len(data) > limit {
		return "", fmt.Errorf("read: file exceeds 4 MiB limit")
	}
	if strings.HasPrefix(http.DetectContentType(data), "image/") {
		return "", fmt.Errorf("read: images are not supported in eval")
	}
	return renderReadText(args, data, observeFilePath(env, path, st))
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func renderReadText(args readArgs, data []byte, record func()) (string, error) {
	content, err := decodeText(data)
	if err != nil {
		return "", fmt.Errorf("read: %s %w (%s, %d bytes); read shows text files only",
			args.Path, err, sniffKind(data), len(data))
	}
	startLine := args.Offset
	if startLine < 1 {
		startLine = 1
	}
	endLine := 0
	if args.Limit > 0 {
		endLine = startLine + args.Limit - 1
	}
	if startLine > 1 || endLine > 0 {
		content, err = sliceLines(content, startLine, endLine)
		if err != nil {
			return "", fmt.Errorf("read: %w", err)
		}
	}

	record()
	return content, nil
}

// binarySniffLen is how much of a file decodeText looks for a NUL byte in,
// the same window git uses to tell binary from text.
const binarySniffLen = 8000

var (
	errBinaryFile  = errors.New("is a binary file, not text")
	errUndecodable = errors.New("is binary, or text in an encoding that could not be detected")
)

// decodeText returns a file's content as text. A signature the content
// sniffer knows as something other than text (an image, a PDF, an archive) is
// refused; the rest is decoded to UTF-8 the way mentions are (a BOM, UTF-16,
// a legacy code page), so a PNG never reaches the model as pages of noise.
// Content no decoder identifies is refused when it carries a NUL byte and
// returned as it stands otherwise: the providers replace what is not UTF-8.
func decodeText(data []byte) (string, error) {
	if kind := sniffKind(data); !strings.HasPrefix(kind, "text/") && kind != "application/octet-stream" {
		return "", errBinaryFile
	}
	text, _, err := textenc.DecodeToUTF8(data)
	if err == nil {
		return text, nil
	}
	head := data
	if len(head) > binarySniffLen {
		head = head[:binarySniffLen]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", errUndecodable
	}
	return string(data), nil
}

// sniffKind names the sniffed content type of a file, without parameters.
func sniffKind(data []byte) string {
	kind := http.DetectContentType(data)
	if i := strings.IndexByte(kind, ';'); i >= 0 {
		kind = kind[:i]
	}
	return kind
}

func listDirContent(dirPath string, recursive, showHidden bool) (string, error) {
	var entries []string
	var err error
	if recursive {
		err = filepath.Walk(dirPath, func(p string, info os.FileInfo, errWalk error) error {
			if errWalk != nil {
				return nil
			}
			rel, relErr := filepath.Rel(dirPath, p)
			if relErr != nil || rel == "." {
				return nil
			}
			if !showHidden && relPathHasHiddenSegment(rel) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.IsDir() {
				entries = append(entries, rel+"/")
			} else {
				entries = append(entries, rel)
			}
			return nil
		})
	} else {
		var des []os.DirEntry
		des, err = os.ReadDir(dirPath)
		for _, de := range des {
			if !showHidden && strings.HasPrefix(de.Name(), ".") {
				continue
			}
			if de.IsDir() {
				entries = append(entries, de.Name()+"/")
			} else {
				entries = append(entries, de.Name())
			}
		}
	}

	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	return strings.Join(entries, "\n"), nil
}
