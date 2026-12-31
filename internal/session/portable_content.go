package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type portableBinding struct {
	merge, parentMerge                 *mergeNames
	Export                             bool
	ID, ParentID, FinalDir, CWD, Model string
	Group                              *workspace.Group
	IDs, Children                      map[string]string
	Depth                              int
	remaining                          *int64
	entries                            *int
}

// portableContent operates on one private, size-checked staging directory. Never
// open the source paths from the transcript or the not-yet-published FinalDir.
func portableContent(ctx context.Context, dir string, b portableBinding) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var meta SessionMeta
	if err := readPortableJSON(ctx, root, sessionMetaFile, &meta); err != nil {
		return err
	}
	if meta.Version != sessionFileLayout || b.ID == "" || b.IDs[meta.ID] != b.ID {
		return errors.New("session.json: invalid version or session id")
	}
	if meta.ParentSessionID != "" && (b.ParentID == "" || b.IDs[meta.ParentSessionID] != b.ParentID) {
		return errors.New("session.json: inconsistent parent session id")
	}
	if !b.Export && !filepath.IsAbs(b.FinalDir) {
		return errors.New("missing absolute destination directory")
	}
	if err := b.writeJSON(root, sessionMetaFile, b.metadata(meta)); err != nil {
		return err
	}
	artifacts, err := b.artifacts(ctx, root)
	if err != nil {
		return err
	}
	var transcript messagesFileData
	if err := readPortableJSON(ctx, root, messagesFile, &transcript); err != nil {
		return err
	}
	if transcript.Version != messagesLayout {
		return errors.New("messages.json: unsupported version")
	}
	if b.entries != nil {
		*b.entries = len(transcript.Messages)
	}
	if err := b.messages(ctx, root, transcript.Messages, artifacts); err != nil {
		return fmt.Errorf("messages.json: %w", err)
	}
	if err := b.undo(ctx, root, transcript.Messages, artifacts); err != nil {
		return err
	}
	if b.merge != nil {
		b.merge.rebind(transcript.Messages)
	}
	// Replay fields are deliberately absent. Avoid the bundle marshaler's
	// second copy of the complete transcript and its HTML escaping.
	type portableMessages messagesFileData
	if err := b.writeJSON(root, messagesFile, portableMessages(transcript)); err != nil {
		return err
	}
	var stats SessionStats
	if err := readPortableJSON(ctx, root, "stats.json", &stats); err == nil {
		if stats.Version != statsFileVersion {
			return errors.New("stats.json: unsupported version")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var log uiLogFileData
	if err := readPortableJSON(ctx, root, uiLogFile, &log); err == nil {
		if log.Version != uiLogLayout {
			return errors.New("ui_log.json: unsupported version")
		}
		if err := b.writeJSON(root, uiLogFile, log); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return b.records(ctx, root, artifacts)
}

// Explicitly opt fields into the portable format. In particular a future
// permission, wake mechanism or provider setting must default to excluded.
func (b portableBinding) metadata(m SessionMeta) SessionMeta {
	out := SessionMeta{
		Version: sessionFileLayout, ID: b.ID, CWD: b.CWD, Mode: m.Mode,
		SelectedReasoning: m.SelectedReasoning, SelectedServiceTier: m.SelectedServiceTier,
		Title: m.Title, TitlePinned: m.TitlePinned, TitlePinnedGenerated: m.TitlePinnedGenerated, Tags: NormalizeTags(m.Tags),
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, Archived: m.Archived, ArchivedAt: m.ArchivedAt,
		Pinned: m.Pinned, PinnedAt: m.PinnedAt, PinnedRank: m.PinnedRank,
		ActivitySeq: m.ActivitySeq, ReadActivitySeq: m.ReadActivitySeq, LastErrorSeq: m.LastErrorSeq,
	}
	if !IsValidMode(out.Mode) {
		out.Mode = string(ModeAgent)
	}
	if b.Export {
		out.SelectedModelID = m.SelectedModelID
	} else {
		out.SelectedModelID = b.Model
		out.WorkspaceGroup = b.Group
	}
	if b.ParentID != "" {
		out.SubagentRun = true
		out.ParentSessionID = b.ParentID
		out.SubagentName = m.SubagentName
		out.SubagentTaskID = m.SubagentTaskID
		if b.parentMerge != nil {
			out.SubagentTaskID = b.parentMerge.tasks[m.SubagentTaskID]
		}
		out.SubagentDepth = b.Depth
	}
	return out
}

// Count array slots before encoding/json can allocate slices of large Go
// structs for tiny values such as null. This is a resource bound only;
// json.Unmarshal still validates the grammar and the destination schema.
func checkArchiveJSON(ctx context.Context, data []byte) error {
	stack := make([]byte, 0, 128)
	slots, fields := 0, 0
	quoted, escaped := false, false
	for i, c := range data {
		if i%65536 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{', '[':
			if len(stack) == cap(stack) {
				return ErrArchiveLimit
			}
			stack = append(stack, c)
			if c == '[' {
				slots++
			}
		case '}', ']':
			if len(stack) == 0 {
				return ErrArchiveInvalid
			}
			stack = stack[:len(stack)-1]
		case ',':
			if len(stack) > 0 && stack[len(stack)-1] == '[' {
				slots++
			}
		case ':':
			fields++
		}
		if slots > 32768 || fields > 500000 {
			return ErrArchiveLimit
		}
	}
	return ctx.Err()
}

func readPortableJSON(ctx context.Context, root *os.Root, name string, dst any) error {
	data, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return fmt.Errorf("%s: expected JSON object", name)
	}
	if err := checkArchiveJSON(ctx, data); err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (b portableBinding) writeJSON(root *os.Root, name string, value any) error {
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	data.Truncate(data.Len() - 1) // Drop the encoder's trailing newline.
	size := int64(data.Len())
	if size > archiveFileLimit(filepath.ToSlash(name)) {
		return ErrArchiveLimit
	}
	// Rebinding can grow every attachment path, not only the session CWD.
	if b.remaining != nil {
		fi, err := root.Stat(name)
		if err != nil {
			return err
		}
		*b.remaining += fi.Size() - size
		if *b.remaining < 0 {
			return ErrArchiveLimit
		}
	}
	return root.WriteFile(name, data.Bytes(), 0600)
}

func (b portableBinding) messages(ctx context.Context, root *os.Root, rows []llm.Message, artifacts map[string]Artifact) error {
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := &rows[i]
		switch m.Role {
		case llm.RoleUser, llm.RoleAssistant, llm.RoleTool:
		default:
			return fmt.Errorf("row %d: invalid message role", i)
		}
		if m.CompactionParents < 0 || m.CompactionDepth < 0 {
			return fmt.Errorf("row %d: invalid compaction metadata", i)
		}
		m.ResponsesReplay = nil
		m.ReasoningSignature = ""
		// Host rule attachments and tool output handles are not conversation text.
		m.Rules, m.CommandPreviewID, m.RestoredCommandID = "", "", ""
		m.RiskAcknowledged = false
		m.FileMutationPaths, m.FileObservationPaths = nil, nil
		if p := m.PlanDocument; p != nil {
			if err := plans.ValidateSlug(p.Slug); err != nil || p.Slug != strings.TrimSpace(p.Slug) {
				return fmt.Errorf("row %d: invalid plan slug", i)
			}
			// A historical (possibly discarded) snapshot keeps its own content.
			p.Path = ""
			if !p.Discarded {
				rel := "plans/" + p.Slug + plans.FileSuffix
				if info, err := root.Lstat(rel); err == nil && info.Mode().IsRegular() {
					p.Path = b.path(rel)
				} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
		for n := range m.ImageParts {
			if err := b.attachment(root, &m.ImageParts[n]); err != nil {
				return fmt.Errorf("row %d attachment %d: %w", i, n, err)
			}
		}
		for n := range m.Artifacts {
			a := &m.Artifacts[n]
			stored, ok := artifacts[a.ID]
			if !ok || a.SHA256 != stored.SHA256 || a.Size != stored.Size {
				return fmt.Errorf("row %d: missing or inconsistent artifact %q", i, a.ID)
			}
			a.SourcePath, a.SourceRelativePath = "", ""
		}
	}
	return nil
}

func (b portableBinding) path(rel string) string {
	if b.Export {
		return rel
	}
	if b.merge != nil {
		rel = b.merge.path(rel)
	}
	return filepath.Join(b.FinalDir, filepath.FromSlash(rel))
}

func (b portableBinding) attachment(root *os.Root, p *llm.ImagePart) error {
	if p.DataURL != "" && (!strings.HasPrefix(p.DataURL, "data:") || !strings.Contains(p.DataURL, ",")) {
		return errors.New("invalid inline attachment")
	}
	if p.FilePath == "" {
		if p.DataURL == "" || p.ThumbnailPath != "" {
			return errors.New("missing attachment path")
		}
		return nil
	}
	// Local snapshots use native absolute paths. Archives use slash-separated
	// relative names; a display name need not match the stored unique name.
	rel := p.FilePath
	if b.Export {
		rel = filepath.ToSlash(rel)
		if i := strings.LastIndex(rel, "/assets/"); i >= 0 {
			rel = rel[i+1:]
		}
	}
	name, ok := strings.CutPrefix(rel, "assets/")
	if !ok || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\\:\x00") {
		return errors.New("invalid asset path")
	}
	if err := portableRegular(root, rel); err != nil {
		return err
	}
	p.FilePath = b.path(rel)
	if p.ThumbnailPath != "" {
		thumb := "assets/thumbnails/" + name + ".png"
		if p.ThumbnailPath != thumb && (!b.Export || !strings.HasSuffix(filepath.ToSlash(p.ThumbnailPath), "/"+thumb)) {
			return errors.New("invalid thumbnail path")
		}
		if err := portableRegular(root, thumb); err != nil {
			return err
		}
		p.ThumbnailPath = b.path(thumb)
	}
	return nil
}

func portableRegular(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	return nil
}

func (b portableBinding) artifacts(ctx context.Context, root *os.Root) (map[string]Artifact, error) {
	const name = "artifacts/manifest.json"
	var manifest artifactManifest
	if err := readPortableJSON(ctx, root, name, &manifest); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	index := make(map[string]Artifact, len(manifest.Artifacts))
	for i := range manifest.Artifacts {
		a := &manifest.Artifacts[i]
		digest, err := hex.DecodeString(a.SHA256)
		if err != nil || len(digest) != sha256.Size || a.ID != a.SHA256[:24] || index[a.ID].ID != "" {
			return nil, errors.New("invalid or duplicate artifact id")
		}
		if err := verifyArchiveArtifact(ctx, root, *a); err != nil {
			return nil, err
		}
		a.SourcePath, a.SourceRelativePath = "", ""
		index[a.ID] = *a
	}
	return index, b.writeJSON(root, name, manifest)
}

func verifyArchiveArtifact(ctx context.Context, root *os.Root, a Artifact) error {
	file := "artifacts/" + a.SHA256
	if err := portableRegular(root, file); err != nil {
		return err
	}
	f, err := root.Open(file)
	if err != nil {
		return err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, searchContextReader{ctx, f})
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if size != a.Size || a.SHA256 != hex.EncodeToString(hash.Sum(nil)) {
		return fmt.Errorf("invalid artifact content for %s", a.ID)
	}
	return nil
}
