//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type portableProjectArchiveFeature struct {
	portableArchiveFeature
	projectID   string
	extraRoot   string
	projectZip  []byte
	preview     map[string]interface{}
	reviewToken string
	restored    map[string]interface{}
	originalIDs []string
	childID     string
}

func (s *portableProjectArchiveFeature) fixture() error {
	if err := s.reset(); err != nil {
		return err
	}
	if err := s.startServer(); err != nil {
		return err
	}
	primary := s.workspace
	s.extraRoot = filepath.Join(s.root, "shared-library")
	for _, dir := range []string{primary, s.extraRoot, filepath.Join(primary, "assets"), filepath.Join(primary, "empty")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	files := map[string][]byte{
		filepath.Join(primary, "main.go"):               []byte("package main\n"),
		filepath.Join(primary, ".editorconfig"):         []byte("root = true\n"),
		filepath.Join(primary, ".env"):                  []byte("TOKEN=fixture\n"),
		filepath.Join(primary, "assets", "logo.bin"):    {0, 0xff, 1, 2, 3},
		filepath.Join(s.extraRoot, "lib.txt"):           []byte("shared root\n"),
		filepath.Join(s.extraRoot, ".ordinary-dotfile"): []byte("dotfile\n"),
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	group, err := workspace.SaveGuarded(s.mgr.Cfg().Paths.Home, primary, workspace.Group{
		Name: "Portable Transfer",
		Folders: []workspace.Folder{{
			Name:   "shared",
			Path:   s.extraRoot,
			Access: "read_only",
		}},
	}, "", false)
	if err != nil {
		return err
	}
	s.projectID = group.ID
	if s.projectID == "" {
		s.projectID = workspace.ProjectID(primary, group)
	}
	res, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: primary})
	if err != nil {
		return err
	}
	s.sessionID = res.SessionID
	active := s.mgr.SessionByID(s.sessionID)
	if active == nil {
		return fmt.Errorf("active session missing")
	}
	if err := s.mgr.ApplyWorkspaceGroup(context.Background(), active, group); err != nil {
		return err
	}
	if err := s.sendPrompt("project question"); err != nil {
		return err
	}
	bundle := filepath.Join(s.root, "sessions", s.sessionID)
	if err := os.MkdirAll(filepath.Join(bundle, "assets"), 0o700); err != nil {
		return err
	}
	binary := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3}
	if err := os.WriteFile(filepath.Join(bundle, "assets", "image.bin"), binary, 0o600); err != nil {
		return err
	}
	active.AddMessage(llm.Message{Role: llm.RoleUser, Content: "binary attachment", ImageParts: []llm.ImagePart{{Name: "image.bin", MIMEType: "application/octet-stream", FilePath: filepath.Join(bundle, "assets", "image.bin")}}})
	if err := s.mgr.FileStore().Save(active); err != nil {
		return err
	}

	archivedRes, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: primary})
	if err != nil {
		return err
	}
	archived := s.mgr.SessionByID(archivedRes.SessionID)
	if archived == nil {
		return fmt.Errorf("archived session missing")
	}
	if err := s.mgr.ApplyWorkspaceGroup(context.Background(), archived, group); err != nil {
		return err
	}
	archived.AddMessage(llm.Message{Role: llm.RoleUser, Content: "archived project chat"})
	archived.SetArchived(true)
	if err := s.mgr.FileStore().Save(archived); err != nil {
		return err
	}

	childID := session.NewSessionID()
	s.childID = childID
	childStore := &session.FileStore{Root: filepath.Join(bundle, "subagents")}
	childDir, err := childStore.EnsureLayout(childID)
	if err != nil {
		return err
	}
	child := &session.State{ID: childID, CWD: primary, Mode: session.ModeAgent, SessionDir: childDir}
	child.AddMessage(llm.Message{Role: llm.RoleUser, Content: "nested child chat"})
	return childStore.Save(child)
}

func (s *portableProjectArchiveFeature) parseInfo() error {
	if s.status != http.StatusOK && s.status != http.StatusCreated {
		return nil
	}
	var info map[string]interface{}
	if err := json.Unmarshal(s.body, &info); err != nil {
		return fmt.Errorf("archive info JSON: %w", err)
	}
	s.preview = info
	if review, _ := info["review"].(string); review != "" {
		s.reviewToken = review
	}
	return nil
}

func (s *portableProjectArchiveFeature) previewProjectExport() error {
	if err := s.request(http.MethodGet, "/coddy/projects/"+url.PathEscape(s.projectID)+"/export?preview=1", nil); err != nil {
		return err
	}
	return s.parseInfo()
}

func (s *portableProjectArchiveFeature) exportPreviewContents() error {
	if got, _ := s.preview["kind"].(string); got != "project" {
		return fmt.Errorf("kind = %q in %s", got, s.body)
	}
	if got, _ := s.preview["id"].(string); got != s.projectID {
		return fmt.Errorf("project id = %q, want %q", got, s.projectID)
	}
	for field, minimum := range map[string]float64{"files": 4, "bytes": 1, "chats": 2, "archived": 1, "requiredBytes": 1} {
		got, _ := s.preview[field].(float64)
		if got < minimum {
			return fmt.Errorf("%s = %v, want at least %v: %s", field, got, minimum, s.body)
		}
	}
	roots, _ := s.preview["roots"].([]interface{})
	if len(roots) != 2 {
		return fmt.Errorf("roots = %v, want primary and attached root", roots)
	}
	return nil
}

func (s *portableProjectArchiveFeature) downloadReviewedProjectArchive() error {
	if err := s.request(http.MethodGet, "/coddy/projects/"+url.PathEscape(s.projectID)+"/export", nil); err != nil {
		return err
	}
	if err := s.statusIs(409); err != nil {
		return fmt.Errorf("download without review: %w", err)
	}
	return s.downloadProjectArchive()
}

func (s *portableProjectArchiveFeature) downloadProjectArchive() error {
	query := ""
	if s.reviewToken != "" {
		query = "?review=" + url.QueryEscape(s.reviewToken)
	}
	if err := s.request(http.MethodGet, "/coddy/projects/"+url.PathEscape(s.projectID)+"/export"+query, nil); err != nil {
		return err
	}
	s.projectZip = append([]byte(nil), s.body...)
	return nil
}

func archiveZipEntry(z *zip.Reader, name string) ([]byte, error) {
	for _, f := range z.File {
		if f.Name == name {
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func() { _ = r.Close() }()
			return io.ReadAll(r)
		}
	}
	return nil, fmt.Errorf("ZIP entry %q not found", name)
}

func checkArchiveBlob(z *zip.Reader, path, digest string, size int64) error {
	if path == "" || digest == "" || size < 0 {
		return fmt.Errorf("invalid manifest file entry path=%q sha256=%q size=%d", path, digest, size)
	}
	blob, err := archiveZipEntry(z, "blobs/"+digest)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if int64(len(blob)) != size {
		return fmt.Errorf("%s: blob size %d, want %d", path, len(blob), size)
	}
	sum := sha256.Sum256(blob)
	if got := hex.EncodeToString(sum[:]); got != digest {
		return fmt.Errorf("%s: blob sha256 %s, want %s", path, got, digest)
	}
	return nil
}

func (s *portableProjectArchiveFeature) downloadProjectZip() error {
	if s.header.Get("Content-Length") != fmt.Sprint(len(s.projectZip)) {
		return fmt.Errorf("wrong ZIP length: %v", s.header)
	}
	if s.header.Get("Content-Type") != "application/zip" || !strings.Contains(s.header.Get("Content-Disposition"), ".project.zip") || !strings.Contains(s.header.Get("Cache-Control"), "no-store") {
		return fmt.Errorf("download headers: %v", s.header)
	}
	z, err := zip.NewReader(bytes.NewReader(s.projectZip), int64(len(s.projectZip)))
	if err != nil {
		return err
	}
	manifestBytes, err := archiveZipEntry(z, "manifest.json")
	if err != nil {
		return err
	}
	var manifest struct {
		Format  string          `json:"format"`
		Version int             `json:"version"`
		Group   json.RawMessage `json:"group"`
		Files   []struct {
			Path   string `json:"path"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
		Chats []struct {
			ID    string          `json:"id"`
			Group json.RawMessage `json:"group"`
			Files []struct {
				Path   string `json:"path"`
				Size   int64  `json:"size"`
				SHA256 string `json:"sha256"`
			} `json:"files"`
		} `json:"chats"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return fmt.Errorf("manifest.json: %w", err)
	}
	if manifest.Format != "coddy.project" || manifest.Version != 1 || len(manifest.Group) == 0 {
		return fmt.Errorf("unexpected project manifest header: %s", manifestBytes)
	}
	paths := map[string]struct {
		size   int64
		sha256 string
	}{}
	for _, f := range manifest.Files {
		paths[f.Path] = struct {
			size   int64
			sha256 string
		}{f.Size, f.SHA256}
	}
	for _, path := range []string{"main/main.go", "main/.editorconfig", "main/assets/logo.bin", "folder-1/lib.txt", "folder-1/.ordinary-dotfile"} {
		entry, ok := paths[path]
		if !ok {
			return fmt.Errorf("manifest files lack %q: %v", path, paths)
		}
		if err := checkArchiveBlob(z, path, entry.sha256, entry.size); err != nil {
			return err
		}
	}
	if len(manifest.Chats) < 2 {
		return fmt.Errorf("manifest chats = %d, want active and archived project chats", len(manifest.Chats))
	}
	chatFiles := 0
	for _, chat := range manifest.Chats {
		if chat.ID == "" || len(chat.Group) == 0 || len(chat.Files) == 0 {
			return fmt.Errorf("incomplete chat manifest entry: %+v", chat)
		}
		for _, f := range chat.Files {
			chatFiles++
			if err := checkArchiveBlob(z, chat.ID+"/"+f.Path, f.SHA256, f.Size); err != nil {
				return err
			}
		}
	}
	if chatFiles < len(manifest.Chats) {
		return fmt.Errorf("chat entries have no files")
	}
	return nil
}

func (s *portableProjectArchiveFeature) sourceGoneFreshDestination() error {
	if err := os.RemoveAll(s.workspace); err != nil {
		return err
	}
	if err := os.RemoveAll(s.extraRoot); err != nil {
		return err
	}
	return s.switchHome()
}

func (s *portableProjectArchiveFeature) previewProjectImport() error {
	if err := s.request(http.MethodPost, "/coddy/projects/import?preview=1", s.projectZip); err != nil {
		return err
	}
	return s.parseInfo()
}

func (s *portableProjectArchiveFeature) importPreviewContents() error {
	if got, _ := s.preview["kind"].(string); got != "project" {
		return fmt.Errorf("kind = %q in %s", got, s.body)
	}
	if got, _ := s.preview["name"].(string); got != "Portable Transfer" {
		return fmt.Errorf("project name = %q", got)
	}
	if got, _ := s.preview["chats"].(float64); got < 2 {
		return fmt.Errorf("chats = %v", got)
	}
	if got, _ := s.preview["archived"].(float64); got < 1 {
		return fmt.Errorf("archived = %v", got)
	}
	ids, _ := s.preview["sessionIds"].([]interface{})
	if len(ids) < 2 {
		return fmt.Errorf("sessionIds = %v", ids)
	}
	if _, present := s.preview["review"]; present {
		return fmt.Errorf("import preview unexpectedly carries an export review token: %s", s.body)
	}
	s.originalIDs = s.originalIDs[:0]
	for _, raw := range ids {
		id, _ := raw.(string)
		if id == "" {
			return fmt.Errorf("blank original session id in %v", ids)
		}
		s.originalIDs = append(s.originalIDs, id)
	}
	before, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	if err != nil {
		return err
	}
	if len(before) != 0 {
		return fmt.Errorf("import preview wrote sessions: %v", before)
	}
	return nil
}

func (s *portableProjectArchiveFeature) importProjectArchive() error {
	query := "?name=" + url.QueryEscape("Portable Transfer Restored")
	if err := s.request(http.MethodPost, "/coddy/projects/import"+query, s.projectZip); err != nil {
		return err
	}
	if s.status == http.StatusCreated {
		var info map[string]interface{}
		if err := json.Unmarshal(s.body, &info); err != nil {
			return err
		}
		s.restored = info
	}
	return nil
}

func archiveStringList(v interface{}) []string {
	items, _ := v.([]interface{})
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, _ := item.(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (s *portableProjectArchiveFeature) restoredProjectPreserves() error {
	if got, _ := s.restored["kind"].(string); got != "project" {
		return fmt.Errorf("kind = %q in %s", got, s.body)
	}
	if got, _ := s.restored["id"].(string); got == "" || got == s.projectID {
		return fmt.Errorf("restored project id was not rebound: %q", got)
	}
	base, _ := s.restored["cwd"].(string)
	if base == "" {
		return fmt.Errorf("restored cwd missing: %s", s.body)
	}
	rawRoots, _ := s.restored["roots"].([]interface{})
	if len(rawRoots) != 2 {
		return fmt.Errorf("restored roots = %v, want main and attachment", rawRoots)
	}
	type restoredRoot struct{ name, path, access string }
	roots := make([]restoredRoot, 0, len(rawRoots))
	for _, raw := range rawRoots {
		row, _ := raw.(map[string]interface{})
		root := restoredRoot{name: row["name"].(string), path: row["path"].(string), access: row["access"].(string)}
		if root.path == "" || !filepath.IsAbs(root.path) {
			return fmt.Errorf("invalid restored root: %+v", row)
		}
		roots = append(roots, root)
	}
	if roots[0].path != base || roots[0].access != "workspace" {
		return fmt.Errorf("main root = %+v, cwd %q", roots[0], base)
	}
	if filepath.Dir(roots[0].path) != filepath.Dir(roots[1].path) {
		return fmt.Errorf("restored roots are not siblings: %+v", roots)
	}
	for i, outer := range roots {
		for j, inner := range roots {
			if i == j {
				continue
			}
			if rel, err := filepath.Rel(outer.path, inner.path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("restored root %q is nested in %q", inner.path, outer.path)
			}
		}
	}
	if roots[1].access != "read_only" {
		return fmt.Errorf("attached root access = %q, want read_only", roots[1].access)
	}
	checks := []struct {
		root, name string
		want       []byte
	}{
		{roots[0].path, "main.go", []byte("package main\n")},
		{roots[0].path, ".editorconfig", []byte("root = true\n")},
		{filepath.Join(roots[0].path, "assets"), "logo.bin", []byte{0, 0xff, 1, 2, 3}},
		{roots[1].path, "lib.txt", []byte("shared root\n")},
		{roots[1].path, ".ordinary-dotfile", []byte("dotfile\n")},
	}
	for _, check := range checks {
		data, err := os.ReadFile(filepath.Join(check.root, check.name))
		if err != nil || !bytes.Equal(data, check.want) {
			return fmt.Errorf("restored %s/%s: %v bytes %x", check.root, check.name, err, data)
		}
	}
	if _, err := os.Lstat(filepath.Join(roots[0].path, ".env")); !os.IsNotExist(err) {
		return fmt.Errorf("sensitive .env was restored: %v", err)
	}
	ids := archiveStringList(s.restored["sessionIds"])
	if len(ids) < 2 || len(ids) != len(s.originalIDs) {
		return fmt.Errorf("restored session ids = %v, originals %v", ids, s.originalIDs)
	}
	seenID := map[string]bool{}
	for _, id := range append([]string(nil), s.originalIDs...) {
		seenID[id] = true
	}
	seenArchived := false
	seenActive := false
	childCount := 0
	seenImage := false
	for _, id := range ids {
		if id == "" || seenID[id] {
			return fmt.Errorf("restored session id was not rebound: %q in %v", id, ids)
		}
		seenID[id] = true
		snap, err := s.mgr.FileStore().ReadSnapshot(id)
		if err != nil {
			return fmt.Errorf("restored session %s: %w", id, err)
		}
		if len(snap.Messages) == 0 {
			return fmt.Errorf("restored session %s has no messages", id)
		}
		if image, err := os.ReadFile(filepath.Join(s.mgr.FileStore().Root, id, "assets", "image.bin")); err == nil {
			if !bytes.Equal(image, []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3}) {
				return fmt.Errorf("restored image.bin bytes = %x", image)
			}
			seenImage = true
		} else if !os.IsNotExist(err) {
			return err
		}
		childStore := &session.FileStore{Root: filepath.Join(s.mgr.FileStore().Root, id, "subagents")}
		children, err := os.ReadDir(childStore.Root)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, child := range children {
			if !child.IsDir() {
				continue
			}
			childCount++
			if snap.Meta.Archived || child.Name() == s.childID || seenID[child.Name()] || slices.Contains(ids, child.Name()) {
				return fmt.Errorf("child %q not rebound under the active parent %q", child.Name(), id)
			}
			childSnap, err := childStore.ReadSnapshot(child.Name())
			if err != nil {
				return err
			}
			if len(childSnap.Messages) != 1 || childSnap.Messages[0].Content != "nested child chat" {
				return fmt.Errorf("restored child %q lost its transcript", child.Name())
			}
		}

		if snap.Meta.Archived {
			seenArchived = true
		} else {
			seenActive = true
		}
	}
	if childCount != 1 {
		return fmt.Errorf("restored child count = %d, want 1", childCount)
	}
	if !seenImage {
		return fmt.Errorf("restored sessions have no image.bin attachment")
	}
	if !seenActive || !seenArchived {
		return fmt.Errorf("restored sessions active=%v archived=%v", seenActive, seenArchived)
	}
	return nil
}

func (s *portableProjectArchiveFeature) previewProjectSourceArchive() error {
	if err := s.request(http.MethodGet, "/coddy/projects/"+url.PathEscape(s.projectID)+"/export?source=1&preview=1", nil); err != nil {
		return err
	}
	return s.parseInfo()
}

func (s *portableProjectArchiveFeature) downloadProjectSourceArchive() error {
	if s.reviewToken == "" {
		return fmt.Errorf("source export preview did not return a review token")
	}
	return s.request(http.MethodGet, "/coddy/projects/"+url.PathEscape(s.projectID)+"/export?source=1&review="+url.QueryEscape(s.reviewToken), nil)
}

func (s *portableProjectArchiveFeature) sourceArchiveOnlyProjectFiles() error {
	if !strings.Contains(s.header.Get("Content-Disposition"), ".source.zip") {
		return fmt.Errorf("source content disposition: %v", s.header)
	}
	z, err := zip.NewReader(bytes.NewReader(s.body), int64(len(s.body)))
	if err != nil {
		return err
	}
	want := map[string]bool{
		"main/": true, "main/assets/": true, "main/assets/logo.bin": true,
		"main/empty/": true, "main/main.go": true, "folder-1/": true, "folder-1/lib.txt": true,
	}
	for _, f := range z.File {
		if !want[f.Name] {
			return fmt.Errorf("unexpected source entry %q", f.Name)
		}
		delete(want, f.Name)
	}
	if len(want) != 0 {
		return fmt.Errorf("missing source entries: %v", want)
	}

	return nil
}

func TestPortableProjectArchiveFeature(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &portableProjectArchiveFeature{}
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				s.close()
				return ctx, nil
			})
			sc.Step(`^a portable project fixture with files chats archived and binary content$`, s.fixture)
			sc.Step(`^I preview the portable project export$`, s.previewProjectExport)
			sc.Step(`^the portable project archive response status is (\d+)$`, s.statusIs)
			sc.Step(`^the portable project export preview reports the project contents$`, s.exportPreviewContents)
			sc.Step(`^I download the portable project archive$`, s.downloadReviewedProjectArchive)
			sc.Step(`^the portable project download is a project zip$`, s.downloadProjectZip)
			sc.Step(`^the portable project source is gone and a fresh destination server starts$`, s.sourceGoneFreshDestination)
			sc.Step(`^I preview the portable project import$`, s.previewProjectImport)
			sc.Step(`^the portable project import preview reports the project contents$`, s.importPreviewContents)
			sc.Step(`^I import the portable project archive$`, s.importProjectArchive)
			sc.Step(`^the restored project preserves files chats and binary content$`, s.restoredProjectPreserves)
			sc.Step(`^I preview the portable project source export$`, s.previewProjectSourceArchive)
			sc.Step(`^I download the portable project source archive$`, s.downloadProjectSourceArchive)
			sc.Step(`^the source archive contains only project files$`, s.sourceArchiveOnlyProjectFiles)
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/portable_project_archive.feature"},
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("portable project archive feature suite failed")
	}
}
