//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type portableArchiveFeature struct {
	exportFeatureState
	status     int
	body       []byte
	archive    []byte
	ids        []string
	header     http.Header
	seen       []llm.Message
	artifactID string
	childIDs   []string
	sourceID   string
}

type archiveObservingProvider struct{ seen *[]llm.Message }

func (p archiveObservingProvider) Complete(_ context.Context, messages []llm.Message, _ []llm.ToolDefinition) (*llm.Response, error) {
	*p.seen = append([]llm.Message(nil), messages...)
	return &llm.Response{Content: "canned answer", StopReason: "end_turn"}, nil
}

func (p archiveObservingProvider) Stream(_ context.Context, messages []llm.Message, _ []llm.ToolDefinition, chunk func(llm.StreamChunk)) (*llm.Response, error) {
	*p.seen = append([]llm.Message(nil), messages...)
	chunk(llm.StreamChunk{TextDelta: "canned answer"})
	return &llm.Response{Content: "canned answer", StopReason: "end_turn"}, nil
}

func (s *portableArchiveFeature) request(method, path string, body []byte) error {
	req, err := http.NewRequest(method, s.ts.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/zip")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	s.status = res.StatusCode
	s.header = res.Header.Clone()
	s.body, err = io.ReadAll(res.Body)
	return err
}

func archiveFixtureFiles() map[string]string {
	return map[string]string{
		"assets/upload.png":            "\x89PNG\r\n\x1a\nuploaded bytes",
		"assets/upload-1.png":          "\x89PNG\r\n\x1a\nsecond file",
		"assets/peer-files/shared.bin": "shared bytes",
		"tool_calls/req_1/result.md":   strings.Repeat("long tool output ", 4096),
		"todos/archive/plan_1.md":      "- [x] Prepare report",
		"plans/report.plan.md":         "# Report",
	}
}

func (s *portableArchiveFeature) source() error {
	if err := s.reset(); err != nil {
		return err
	}
	if err := s.startServer(); err != nil {
		return err
	}
	if err := s.sessionWithExchanges(1); err != nil {
		return err
	}
	s.sourceID = s.sessionID
	dir := filepath.Join(s.root, "sessions", s.sessionID)
	st := s.mgr.SessionByID(s.sessionID)
	st.SetSelectedModelID("missing/model")
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Remember lunar notebook", ImageParts: []llm.ImagePart{
		{Name: "upload.png", MIMEType: "image/png", FilePath: filepath.Join(dir, "assets", "upload.png")},
		{Name: "upload.png", MIMEType: "image/png", FilePath: filepath.Join(dir, "assets", "upload-1.png")},
	}})
	st.AddMessage(session.NewCompactionSummaryMessage("Earlier fact: lunar notebook", "fake/model"))
	if err := s.mgr.FileStore().Save(st); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(s.workspace, "report.txt"), []byte("shared artifact"), 0600); err != nil {
		return err
	}
	artifact, err := session.CaptureArtifact(dir, s.workspace, "report.txt")
	if err != nil {
		return err
	}
	s.artifactID = artifact.ID
	for name, data := range archiveFixtureFiles() {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			return err
		}
	}
	for i := 0; i < 2; i++ {
		id := session.NewSessionID()
		s.childIDs = append(s.childIDs, id)
		fs := &session.FileStore{Root: filepath.Join(dir, "subagents")}
		var err error
		dir, err = fs.EnsureLayout(id)
		if err != nil {
			return err
		}
		child := &session.State{ID: id, CWD: s.workspace, Mode: session.ModeAgent, SessionDir: dir}
		child.AddMessage(llm.Message{Role: llm.RoleUser, Content: "nested child"})
		if err := fs.Save(child); err != nil {
			return err
		}
	}
	return nil
}

func (s *portableArchiveFeature) previewExport() error {
	if err := s.request("GET", "/coddy/sessions/"+s.sessionID+"/export?preview=1", nil); err != nil {
		return err
	}
	if s.status == http.StatusOK {
		var info struct {
			ID    string `json:"id"`
			Files int    `json:"files"`
		}
		if err := json.Unmarshal(s.body, &info); err != nil {
			return err
		}
		if info.ID != s.sessionID || info.Files < 1 {
			return fmt.Errorf("invalid preview: %s", s.body)
		}
	}
	return nil
}

func (s *portableArchiveFeature) download() error {
	if err := s.request("GET", "/coddy/sessions/"+s.sessionID+"/export", nil); err != nil {
		return err
	}
	s.archive = append([]byte(nil), s.body...)
	if s.status == http.StatusOK && (s.header.Get("Content-Type") != "application/zip" || !strings.Contains(s.header.Get("Content-Disposition"), "attachment") || !strings.Contains(s.header.Get("Cache-Control"), "no-store")) {
		return fmt.Errorf("invalid download headers: %v", s.header)
	}
	return nil
}

func (s *portableArchiveFeature) switchHome() error {
	source := s.root
	if err := s.reset(); err != nil {
		return err
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		return fmt.Errorf("source home still accessible: %v", err)
	}
	return s.startServer()
}

func (s *portableArchiveFeature) previewImport() error {
	before, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	if err != nil {
		return err
	}
	if err := s.request("POST", "/coddy/sessions/import?preview=1", s.archive); err != nil {
		return err
	}
	if s.status == 200 {
		var info struct {
			ModelAvailable bool   `json:"modelAvailable"`
			Model          string `json:"model"`
		}
		if err := json.Unmarshal(s.body, &info); err != nil {
			return err
		}
		if info.ModelAvailable || info.Model != "missing/model" {
			return fmt.Errorf("missing model preview: %s", s.body)
		}
		if err := s.request("POST", "/coddy/sessions/import?prevew=1&model=fake%2Fmodel", s.archive); err != nil {
			return err
		}
		if s.status != 400 {
			return fmt.Errorf("misspelled preview should be rejected: %d", s.status)
		}
		after, err := os.ReadDir(filepath.Join(s.root, "sessions"))
		if err != nil || len(before) != len(after) {
			return fmt.Errorf("preview changed session count: %v", err)
		}
		if err := s.request("POST", "/coddy/sessions/import", s.archive); err != nil {
			return err
		}
		if s.status != 422 {
			return fmt.Errorf("missing model commit: %d %s", s.status, s.body)
		}
		return s.request("POST", "/coddy/sessions/import?preview=1", s.archive)
	}
	return nil
}

func (s *portableArchiveFeature) statusIs(want int) error {
	if s.status != want {
		return fmt.Errorf("status %d, want %d: %s", s.status, want, s.body)
	}
	return nil
}

func (s *portableArchiveFeature) importTwice() error {
	destination := filepath.Join(s.root, "destination")
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}
	group, err := workspace.SaveGuarded(s.mgr.Cfg().Paths.Home, destination, workspace.Group{Name: "Destination"}, "", false)
	if err != nil {
		return err
	}
	if err := s.request("POST", "/coddy/sessions/import?cwd="+url.QueryEscape(s.workspace)+"&projectId="+url.QueryEscape(group.ID)+"&model=fake%2Fmodel", s.archive); err != nil {
		return err
	}
	if s.status != 400 {
		return fmt.Errorf("project accepted for unrelated cwd: %d %s", s.status, s.body)
	}
	for range 2 {
		if err := s.request("POST", "/coddy/sessions/import?cwd="+url.QueryEscape(destination)+"&projectId="+url.QueryEscape(group.ID)+"&model=fake%2Fmodel", s.archive); err != nil {
			return err
		}
		if err := s.statusIs(201); err != nil {
			return err
		}
		var v struct {
			ID  string `json:"id"`
			CWD string `json:"cwd"`
		}
		if err := json.Unmarshal(s.body, &v); err != nil {
			return err
		}
		if v.CWD != destination {
			return fmt.Errorf("destination cwd %q, want %q", v.CWD, destination)
		}
		s.ids = append(s.ids, v.ID)
		root := filepath.Join(s.root, "sessions", v.ID)
		snap, err := s.mgr.FileStore().ReadSnapshot(v.ID)
		if err != nil {
			return err
		}
		if snap.Meta.WorkspaceGroup == nil || snap.Meta.WorkspaceGroup.ID != group.ID {
			return fmt.Errorf("destination project not retained: %+v", snap.Meta.WorkspaceGroup)
		}
		found := false
		for _, msg := range snap.Messages {
			if msg.Content == "Remember lunar notebook" {
				parts := msg.ImageParts
				found = len(parts) == 2 && parts[0].Name == "upload.png" && parts[1].Name == parts[0].Name &&
					parts[0].FilePath == filepath.Join(root, "assets", "upload.png") && parts[1].FilePath == filepath.Join(root, "assets", "upload-1.png")
			}
		}
		if !found || !snap.Messages[len(snap.Messages)-1].CompactionSummary {
			return fmt.Errorf("missing originals, rebound uploads or compaction summary")
		}
		for name, want := range archiveFixtureFiles() {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
			if err != nil || string(data) != want {
				return fmt.Errorf("imported %s: %v", name, err)
			}
		}
		if err := s.request("GET", "/coddy/sessions/"+v.ID+"/assets/upload.png", nil); err != nil {
			return err
		}
		if s.status != 200 || string(s.body) != "\x89PNG\r\n\x1a\nuploaded bytes" {
			return fmt.Errorf("uploaded asset: %d %s", s.status, s.body)
		}
		children, err := os.ReadDir(filepath.Join(root, "subagents"))
		if err != nil || len(children) != 1 {
			return fmt.Errorf("imported children: %v %v", children, err)
		}
		if children[0].Name() == s.childIDs[0] {
			return fmt.Errorf("child id was not rebound")
		}
		grandchildren, err := os.ReadDir(filepath.Join(root, "subagents", children[0].Name(), "subagents"))
		if err != nil || len(grandchildren) != 1 {
			return fmt.Errorf("imported grandchildren: %v %v", grandchildren, err)
		}
		if grandchildren[0].Name() == s.childIDs[1] {
			return fmt.Errorf("grandchild id was not rebound")
		}
		if err := s.request("GET", "/coddy/sessions/"+v.ID+"/artifacts/"+s.artifactID, nil); err != nil {
			return err
		}
		if s.status != 200 || string(s.body) != "shared artifact" {
			return fmt.Errorf("artifact: %d %s", s.status, s.body)
		}
	}
	return nil
}

func (s *portableArchiveFeature) continueImported() error {
	s.ts.Close()
	s.srv.Drain()
	cfg := s.mgr.Cfg()
	factory := func(llm.ProviderInput) (llm.Provider, error) { return archiveObservingProvider{seen: &s.seen}, nil }
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		a := agent.NewAgent(cfg, st, snd, slog.Default())
		a.SetProviderFactory(factory)
		return a.Run(ctx, prompt)
	}
	s.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), s.workspace, &session.FileStore{Root: filepath.Join(s.root, "sessions")})
	s.srv = New(cfg, s.mgr, slog.Default(), s.workspace)
	s.srv.agentProviderFactory = factory
	s.ts = httptest.NewServer(s.srv.Handler())
	s.sessionID = s.ids[1]
	if err := s.request("GET", "/coddy/sessions?q=question%201", nil); err != nil {
		return err
	}
	if s.status != 200 || !bytes.Contains(s.body, []byte(s.sessionID)) {
		return fmt.Errorf("import missing from search: %d %s", s.status, s.body)
	}
	if err := s.sendPrompt("continue after import"); err != nil {
		return err
	}
	if !strings.Contains(s.respText, "canned answer") {
		return fmt.Errorf("unexpected provider response: %q", s.respText)
	}
	found := false
	for _, m := range s.seen {
		if strings.Contains(m.Content, "lunar notebook") {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("provider did not receive the earlier fact")
	}
	return nil
}

func (s *portableArchiveFeature) distinct() error {
	if len(s.ids) != 2 || s.ids[0] == "" || s.ids[0] == s.ids[1] || s.ids[0] == s.sourceID || s.ids[1] == s.sourceID {
		return fmt.Errorf("invalid imported IDs: %v", s.ids)
	}
	return nil
}

func TestPortableSessionArchiveFeature(t *testing.T) {
	s := &portableArchiveFeature{}
	suite := godog.TestSuite{Name: "portable_session_archive", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			s.close()
			return ctx, nil
		})
		sc.Step(`^a portable archive source conversation with a completed turn$`, s.source)
		sc.Step(`^I preview the portable archive export$`, s.previewExport)
		sc.Step(`^I download the portable archive$`, s.download)
		sc.Step(`^the source home is deleted and a fresh destination server starts$`, s.switchHome)
		sc.Step(`^I preview the portable archive import$`, s.previewImport)
		sc.Step(`^the portable archive response status is (\d+)$`, s.statusIs)
		sc.Step(`^I import the portable archive twice$`, s.importTwice)
		sc.Step(`^both imported conversations have new distinct IDs$`, s.distinct)
		sc.Step(`^an imported conversation continues with the scripted provider$`, s.continueImported)
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/portable_session_archive.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("portable_session_archive feature failed")
	}
}
