package session

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// ValidateSessionTransferPaths checks a batch of workspace paths and uploaded
// asset names before read policy hooks or filesystem access.
func ValidateSessionTransferPaths(paths []string) error {
	if len(paths) > MaxTransferFiles {
		return fmt.Errorf("at most %d files may be transferred", MaxTransferFiles)
	}
	for _, path := range paths {
		if name, asset := strings.CutPrefix(path, "asset:"); asset {
			if strings.ContainsRune(name, '/') || ValidateTransferPaths([]string{name}) != nil {
				return fmt.Errorf("invalid session asset name")
			}
		} else if err := ValidateTransferPaths([]string{path}); err != nil {
			return err
		}
	}
	return nil
}

// ReadSessionTransferFiles snapshots workspace files and asset:<basename>
// uploads from the authenticated sender's own State. The caller must authorize
// the requested reads first and must not select the State from tool arguments.
func ReadSessionTransferFiles(st *State, paths []string) ([]acp.ImagePartRef, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := ValidateSessionTransferPaths(paths); err != nil {
		return nil, err
	}
	if st == nil {
		return nil, fmt.Errorf("file transfer requires the sender session")
	}
	var workspacePaths []string
	for _, path := range paths {
		if !strings.HasPrefix(path, "asset:") {
			workspacePaths = append(workspacePaths, path)
		}
	}
	workspaceParts, err := ReadTransferFiles(st.GetCWD(), workspacePaths)
	if err != nil {
		return nil, err
	}
	if len(workspaceParts) == len(paths) {
		return workspaceParts, nil
	}
	remaining := int64(MaxTransferBytes)
	for _, part := range workspaceParts {
		// ReadTransferFiles emits padded standard base64 without whitespace.
		_, payload, _ := strings.Cut(part.DataURL, ",")
		remaining -= int64(len(payload)/4*3 - (len(payload) - len(strings.TrimRight(payload, "="))))
	}
	dir := st.GetPersistedSessionDir()
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("asset transfer requires a persisted sender session")
	}
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() {
		return nil, fmt.Errorf("sender session directory is unavailable")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	after, err := root.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		return nil, fmt.Errorf("sender session directory changed while opening")
	}
	messages := st.GetMessages()
	out := make([]acp.ImagePartRef, 0, len(paths))
	for _, path := range paths {
		name, asset := strings.CutPrefix(path, "asset:")
		if !asset {
			out = append(out, workspaceParts[0])
			workspaceParts = workspaceParts[1:]
			continue
		}
		rel := filepath.Join(filepath.Base(AssetsPath(dir)), name)
		upload, ok := findTransferUpload(messages, filepath.Join(dir, rel))
		if !ok {
			return nil, fmt.Errorf("%q is not a recorded upload in the sender session", path)
		}
		data, err := readTransferFile(root, rel, remaining)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", path, err)
		}
		typ, err := transferUploadType(upload, data)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", path, err)
		}
		remaining -= int64(len(data))
		out = append(out, acp.ImagePartRef{Name: name, DataURL: "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data)})
	}
	return out, nil
}

func findTransferUpload(messages []llm.Message, path string) (llm.ImagePart, bool) {
	for _, msg := range messages {
		if msg.Role != llm.RoleUser {
			continue
		}
		for _, part := range msg.ImageParts {
			if part.FilePath == path {
				return part, true
			}
		}
	}
	return llm.ImagePart{}, false
}

func transferUploadType(part llm.ImagePart, data []byte) (string, error) {
	typ := part.MIMEType
	if part.DataURL != "" {
		// Verify the snapshot against the original upload when the history has
		// both. Never fetch a URL or substitute a same-named file.
		inline, local := strings.CutPrefix(part.DataURL, "data:")
		header, payload, ok := strings.Cut(inline, ",")
		if !local || !ok {
			return "", fmt.Errorf("upload is not inline data")
		}
		if strings.Contains(header, ";base64") {
			// Bound work before decoding; standard uploads are padded base64.
			if len(payload) > base64.StdEncoding.EncodedLen(len(data)) {
				return "", fmt.Errorf("saved upload differs from its history")
			}
			decoded, err := base64.StdEncoding.DecodeString(payload)
			if err != nil || !bytes.Equal(data, decoded) {
				return "", fmt.Errorf("saved upload differs from its history")
			}
		} else if !bytes.Equal(data, []byte(payload)) {
			return "", fmt.Errorf("saved upload differs from its history")
		}
		typ, _, _ = strings.Cut(header, ";")
	}
	// Recognize real images even if the upload used application/octet-stream.
	if detected := http.DetectContentType(data); strings.HasPrefix(detected, "image/") || typ == "" {
		typ = detected
	}
	typ, _, err := mime.ParseMediaType(typ)
	if err != nil || !strings.Contains(typ, "/") {
		return "", fmt.Errorf("invalid upload media type")
	}
	return typ, nil
}
