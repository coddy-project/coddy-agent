//go:build http

package httpserver

// Godog harness for features/workspace_switching.feature: drives the live
// HTTP surface (workspace context, folder browsing, branch/worktree switch).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type wsFeatureState struct {
	root      string
	sessRoot  string
	ts        *httptest.Server
	mgr       *session.Manager
	srv       *Server
	cfg       *config.Config
	folders   map[string]string
	sessionID string
	status    int
	body      map[string]interface{}
	// localState is a repository's uncommitted state recorded before a
	// refresh of its remote branches.
	localState string

	// turnGate parks the fake runner while a prompt turn is in flight, so the
	// scenario can poke at the session while it reports a live turn.
	turnGate    chan struct{}
	turnEntered chan struct{}
	turnDone    chan error
}

func (s *wsFeatureState) reset() error {
	s.close()
	root, err := os.MkdirTemp("", "coddy-bdd-ws-*")
	if err != nil {
		return err
	}
	s.root = root
	s.sessRoot = filepath.Join(root, "sessions")
	s.folders = map[string]string{}
	s.sessionID = ""
	s.status = 0
	s.body = nil
	s.localState = ""
	return nil
}

func (s *wsFeatureState) close() {
	if s.turnGate != nil {
		// A scenario that failed mid-turn must not leak the parked runner.
		select {
		case s.turnGate <- struct{}{}:
		default:
		}
		select {
		case err := <-s.turnDone:
			// Stopped on purpose: how it returned is not what the scenario checks.
			_ = err
		case <-time.After(5 * time.Second):
		}
		s.turnGate, s.turnEntered, s.turnDone = nil, nil, nil
	}
	if s.mgr != nil && s.sessionID != "" {
		// Sessions now hold MCP client subprocesses; dropping the live session
		// closes them instead of letting the stubs outlive the scenario.
		s.mgr.ForgetLiveSession(s.sessionID)
	}
	if s.ts != nil {
		s.ts.Close()
		s.ts = nil
	}
	if s.srv != nil {
		s.srv.Drain()
		s.srv = nil
	}
	if s.root != "" {
		_ = os.RemoveAll(s.root)
		s.root = ""
	}
}

// bddGitCmd builds a git invocation that ignores the machine's own git
// configuration, so a scenario behaves the same on every developer's box.
func bddGitCmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)
	return cmd
}

func bddGit(dir string, args ...string) error {
	out, err := bddGitCmd(dir, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

func bddNormPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func bddSplitList(list string) []string {
	parts := strings.Split(list, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *wsFeatureState) startServer() error {
	home := filepath.Join(s.root, "home")
	if err := os.MkdirAll(filepath.Join(home, "memory"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(s.sessRoot, 0o755); err != nil {
		return err
	}
	runner := func(ctx context.Context, _ *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		// promptTurnInFlight parks the runner on a gate so the session keeps a
		// live turn (and its lock) while the scenario pokes at it.
		if gate := s.turnGate; gate != nil {
			if s.turnEntered != nil {
				close(s.turnEntered)
			}
			select {
			case <-gate:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return string(acp.StopReasonEndTurn), nil
	}
	cfg := &config.Config{
		Paths:  config.Paths{Home: home, CWD: s.root},
		Models: []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Temperature: 0.2}},
		Agent:  config.Agent{Model: "openai/gpt-4o"},
	}
	store := &session.FileStore{Root: s.sessRoot}
	s.cfg = cfg
	s.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), s.root, store)
	s.srv = New(cfg, s.mgr, slog.Default(), s.root)
	s.ts = httptest.NewServer(s.srv.Handler())
	return nil
}

func (s *wsFeatureState) plainFolder(name string) error {
	dir := filepath.Join(s.root, "ws", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s.folders[name] = dir
	return nil
}

func (s *wsFeatureState) folderWithSubfolders(name, list string) error {
	if err := s.plainFolder(name); err != nil {
		return err
	}
	for _, sub := range bddSplitList(list) {
		if err := os.MkdirAll(filepath.Join(s.folders[name], sub), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (s *wsFeatureState) gitRepo(name, branchList string) error {
	if !gitws.GitAvailable() {
		return fmt.Errorf("git binary not available for BDD git scenarios")
	}
	if err := s.plainFolder(name); err != nil {
		return err
	}
	dir := s.folders[name]
	branches := bddSplitList(branchList)
	if len(branches) == 0 {
		branches = []string{"main"}
	}
	if err := bddGit(dir, "init", "-b", branches[0]); err != nil {
		return err
	}
	if err := bddGit(dir, "-c", "user.email=coddy@test", "-c", "user.name=coddy",
		"commit", "--allow-empty", "-m", "init"); err != nil {
		return err
	}
	for _, b := range branches[1:] {
		if err := bddGit(dir, "branch", b); err != nil {
			return err
		}
	}
	origin := filepath.Join(s.root, name+"-origin.git")
	if err := bddGit(dir, "clone", "--bare", dir, origin); err != nil {
		return err
	}
	if err := bddGit(dir, "remote", "add", "origin", origin); err != nil {
		return err
	}
	if err := bddGit(dir, "fetch", "origin"); err != nil {
		return err
	}
	if err := bddGit(dir, "remote", "set-head", "origin", "-a"); err != nil {
		return err
	}
	return nil
}

func (s *wsFeatureState) sessionRootedAt(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	res, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: dir})
	if err != nil {
		return err
	}
	s.sessionID = res.SessionID
	return nil
}

func (s *wsFeatureState) sessionHasUserMessage() error {
	st := s.mgr.SessionByID(s.sessionID)
	if st == nil {
		return fmt.Errorf("session %q not registered", s.sessionID)
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "hi"})
	return nil
}

// promptTurnInFlight starts a prompt turn on the session and leaves the fake
// runner parked on the turn gate, so the session reports a live in-process
// turn while the scenario tries to switch its workspace.
func (s *wsFeatureState) promptTurnInFlight() error {
	if s.sessionID == "" {
		return fmt.Errorf("no session created")
	}
	s.turnGate = make(chan struct{}, 1)
	s.turnEntered = make(chan struct{})
	s.turnDone = make(chan error, 1)
	go func() {
		_, err := s.mgr.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
			SessionID: s.sessionID,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
		})
		s.turnDone <- err
	}()
	select {
	case <-s.turnEntered:
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("the prompt turn did not reach the runner")
	}
}

// theTurnCompletes releases the parked runner and waits for the prompt to end.
func (s *wsFeatureState) theTurnCompletes() error {
	if s.turnGate == nil {
		return fmt.Errorf("no prompt turn is in flight")
	}
	s.turnGate <- struct{}{}
	select {
	case err := <-s.turnDone:
		s.turnGate, s.turnEntered, s.turnDone = nil, nil, nil
		return err
	case <-time.After(10 * time.Second):
		return fmt.Errorf("the prompt turn did not finish")
	}
}

func (s *wsFeatureState) do(req *http.Request) error {
	if s.sessionID != "" {
		req.Header.Set("X-Coddy-Session-ID", s.sessionID)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	s.status = res.StatusCode
	s.body = nil
	var parsed map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err == nil {
		s.body = parsed
	}
	return nil
}

func (s *wsFeatureState) requestContext() error {
	req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/workspace/context", nil)
	if err != nil {
		return err
	}
	return s.do(req)
}

func (s *wsFeatureState) postWorkspace(payload map[string]interface{}) error {
	if s.sessionID == "" {
		return fmt.Errorf("no session created")
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost,
		s.ts.URL+"/coddy/sessions/"+s.sessionID+"/workspace", bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.do(req)
}

func (s *wsFeatureState) switchToFolder(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	return s.postWorkspace(map[string]interface{}{"path": dir})
}

func (s *wsFeatureState) switchToMissingFolder() error {
	return s.postWorkspace(map[string]interface{}{
		"path": filepath.Join(s.root, "definitely", "missing"),
	})
}

// freshSessionSwitchesToMissingFolder points the workspace POST at a session id
// that was never created: the path check must run before session creation, so
// the refusal must not leave a session behind.
func (s *wsFeatureState) freshSessionSwitchesToMissingFolder() error {
	s.sessionID = session.NewSessionID()
	return s.postWorkspace(map[string]interface{}{
		"path": filepath.Join(s.root, "definitely", "missing"),
	})
}

func (s *wsFeatureState) noSessionWasCreated() error {
	if s.mgr.SessionByID(s.sessionID) != nil {
		return fmt.Errorf("a session was created for %q", s.sessionID)
	}
	return nil
}

func (s *wsFeatureState) switchToBranch(branch string) error {
	return s.postWorkspace(map[string]interface{}{"branch": branch})
}

func (s *wsFeatureState) switchToBranchInWorktree(branch string) error {
	return s.postWorkspace(map[string]interface{}{"branch": branch, "worktree": true})
}

func (s *wsFeatureState) alreadySwitchedToWorktree(branch string) error {
	if err := s.switchToBranchInWorktree(branch); err != nil {
		return err
	}
	if s.status != http.StatusOK {
		return fmt.Errorf("worktree switch failed with status %d: %v", s.status, s.body)
	}
	return nil
}

func (s *wsFeatureState) browseFolders(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	req, err := http.NewRequest(http.MethodGet,
		s.ts.URL+"/coddy/workspace/folders?path="+dir, nil)
	if err != nil {
		return err
	}
	return s.do(req)
}

func (s *wsFeatureState) createFolder(name, parent string) error {
	dir, ok := s.folders[parent]
	if !ok {
		return fmt.Errorf("unknown folder %q", parent)
	}
	payload, err := json.Marshal(map[string]string{"path": dir, "name": name})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost,
		s.ts.URL+"/coddy/workspace/folders", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.do(req)
}

// folderListingPointsAtNewFolder checks the create answer: it is the listing of
// the folder that was just made, so the picker can step straight into it.
func (s *wsFeatureState) folderListingPointsAtNewFolder(name, parent string) error {
	dir, ok := s.folders[parent]
	if !ok {
		return fmt.Errorf("unknown folder %q", parent)
	}
	if s.status != http.StatusOK {
		return fmt.Errorf("create folder returned %d: %v", s.status, s.body)
	}
	want := filepath.Join(dir, name)
	got, _ := s.body["path"].(string)
	if bddNormPath(got) != bddNormPath(want) {
		return fmt.Errorf("listing path = %q, want the new folder %q", got, want)
	}
	if gotParent, _ := s.body["parent"].(string); bddNormPath(gotParent) != bddNormPath(dir) {
		return fmt.Errorf("listing parent = %q, want %q", gotParent, dir)
	}
	fi, err := os.Stat(want)
	if err != nil || !fi.IsDir() {
		return fmt.Errorf("folder %q was not created on disk: %v", want, err)
	}
	return nil
}

// hostReportsDrives stubs the machine's drive roots so the volume level of the
// picker is exercised on every OS, not only on a Windows runner.
func (s *wsFeatureState) hostReportsDrives(list string) error {
	if s.srv == nil {
		return fmt.Errorf("server not started")
	}
	drives := bddSplitList(list)
	s.srv.drives = func() []string { return drives }
	return nil
}

func (s *wsFeatureState) browseDrives() error {
	req, err := http.NewRequest(http.MethodGet,
		s.ts.URL+"/coddy/workspace/folders?path="+url.QueryEscape(workspaceDrivesPath), nil)
	if err != nil {
		return err
	}
	return s.do(req)
}

// browseFilesystemRoot browses "/", which filepath.Abs resolves to the root of
// the current volume - the folder a Windows user gets stuck in today.
func (s *wsFeatureState) browseFilesystemRoot() error {
	req, err := http.NewRequest(http.MethodGet,
		s.ts.URL+"/coddy/workspace/folders?path="+url.QueryEscape("/"), nil)
	if err != nil {
		return err
	}
	return s.do(req)
}

func (s *wsFeatureState) folderListingParent() (path, parent string, err error) {
	if s.status != http.StatusOK {
		return "", "", fmt.Errorf("folder listing returned %d: %v", s.status, s.body)
	}
	path, _ = s.body["path"].(string)
	parent, _ = s.body["parent"].(string)
	return path, parent, nil
}

func (s *wsFeatureState) folderListingHasNoParent() error {
	path, parent, err := s.folderListingParent()
	if err != nil {
		return err
	}
	if path != parent {
		return fmt.Errorf("listing of %q reports a parent %q above it", path, parent)
	}
	return nil
}

func (s *wsFeatureState) folderListingParentIsDriveList() error {
	path, parent, err := s.folderListingParent()
	if err != nil {
		return err
	}
	if parent != workspaceDrivesPath {
		return fmt.Errorf("parent of %q is %q, want the drive list %q", path, parent, workspaceDrivesPath)
	}
	return nil
}

// freshContext re-fetches the workspace context so Then-steps always assert
// against the live session state, not a stale switch response.
func (s *wsFeatureState) freshContext() (map[string]interface{}, error) {
	if err := s.requestContext(); err != nil {
		return nil, err
	}
	if s.status != http.StatusOK {
		return nil, fmt.Errorf("workspace context returned %d: %v", s.status, s.body)
	}
	if s.body == nil {
		return nil, fmt.Errorf("workspace context returned no JSON body")
	}
	return s.body, nil
}

func (s *wsFeatureState) contextPathPointsTo(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	got, _ := ctxBody["path"].(string)
	if bddNormPath(got) != bddNormPath(dir) {
		return fmt.Errorf("context path = %q, want %q", got, dir)
	}
	return nil
}

func (s *wsFeatureState) contextNotGitRepo() error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	if isRepo, _ := ctxBody["is_git_repo"].(bool); isRepo {
		return fmt.Errorf("context reports a git repo: %v", ctxBody)
	}
	return nil
}

func (s *wsFeatureState) contextOnBranch(branch string) error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	if isRepo, _ := ctxBody["is_git_repo"].(bool); !isRepo {
		return fmt.Errorf("context does not report a git repo: %v", ctxBody)
	}
	if got, _ := ctxBody["branch"].(string); got != branch {
		return fmt.Errorf("context branch = %q, want %q", ctxBody["branch"], branch)
	}
	return nil
}

func (s *wsFeatureState) contextListsBranches(list string) error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	raw, _ := ctxBody["branches"].([]interface{})
	have := map[string]bool{}
	for _, b := range raw {
		if v, ok := b.(string); ok {
			have[v] = true
		}
	}
	for _, want := range bddSplitList(list) {
		if !have[want] {
			return fmt.Errorf("branch %q missing in %v", want, raw)
		}
	}
	return nil
}

func (s *wsFeatureState) contextWorktreeFlag(not string) error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	isWT, _ := ctxBody["is_worktree"].(bool)
	wantWT := not == ""
	if isWT != wantWT {
		return fmt.Errorf("is_worktree = %v, want %v", isWT, wantWT)
	}
	return nil
}

func (s *wsFeatureState) worktreePathDiffersFromRoot() error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	path, _ := ctxBody["path"].(string)
	root, _ := ctxBody["repo_root"].(string)
	if path == "" || root == "" {
		return fmt.Errorf("context misses path/repo_root: %v", ctxBody)
	}
	if bddNormPath(path) == bddNormPath(root) {
		return fmt.Errorf("worktree path %q equals repository root", path)
	}
	return nil
}

func (s *wsFeatureState) contextDefaultBranch(branch string) error {
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	if got := ctxBody["base_branch"]; got != branch {
		return fmt.Errorf("base_branch = %v, want %s", got, branch)
	}
	return nil
}

func (s *wsFeatureState) sessionListMainCheckout(name string) error {
	res, err := http.Get(s.ts.URL + "/coddy/sessions")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var body struct {
		Sessions []struct {
			ID       string `json:"id"`
			RepoRoot string `json:"repoRoot"`
		} `json:"sessions"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return err
	}
	for _, row := range body.Sessions {
		if row.ID == s.sessionID {
			want := s.folders[name]
			if bddNormPath(row.RepoRoot) != bddNormPath(want) {
				return fmt.Errorf("repoRoot = %q, want %q", row.RepoRoot, want)
			}
			return nil
		}
	}
	return fmt.Errorf("session %s missing from list", s.sessionID)
}

// worktreePathInsideRepo asserts the session landed on rel (a slash-separated
// path) below the repository folder, which is where Coddy keeps its worktrees.
func (s *wsFeatureState) worktreePathInsideRepo(rel, name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	ctxBody, err := s.freshContext()
	if err != nil {
		return err
	}
	path, _ := ctxBody["path"].(string)
	if path == "" {
		return fmt.Errorf("context misses path: %v", ctxBody)
	}
	want := filepath.Join(append([]string{dir}, strings.Split(rel, "/")...)...)
	if bddNormPath(path) != bddNormPath(want) {
		return fmt.Errorf("worktree path = %q, want %q", path, want)
	}
	return nil
}

// repoHasNoUntrackedFiles is the reason the worktrees live where they do: the
// operator should not have to add an ignore rule of their own.
func (s *wsFeatureState) repoHasNoUntrackedFiles(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	out, err := bddGitCmd(dir, "status", "--porcelain").CombinedOutput()
	if err != nil {
		return fmt.Errorf("git status: %w\n%s", err, out)
	}
	if dirty := strings.TrimSpace(string(out)); dirty != "" {
		return fmt.Errorf("repository %q is not clean:\n%s", name, dirty)
	}
	return nil
}

func (s *wsFeatureState) sessionCwdPersistedAs(name string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	raw, err := os.ReadFile(filepath.Join(s.sessRoot, s.sessionID, "session.json"))
	if err != nil {
		return err
	}
	var meta struct {
		CWD string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	if bddNormPath(meta.CWD) != bddNormPath(dir) {
		return fmt.Errorf("persisted cwd = %q, want %q", meta.CWD, dir)
	}
	return nil
}

// mcpProjectTrustIs switches the live config's trust policy for project-local
// .coddy/mcp.json declarations; the manager reads the same *config.Config at
// dial time, so the change applies to the next dial.
func (s *wsFeatureState) mcpProjectTrustIs(policy string) error {
	if s.cfg == nil {
		return fmt.Errorf("server not started")
	}
	s.cfg.MCP.ProjectTrust = policy
	return nil
}

func (s *wsFeatureState) folderDeclaresMCPServer(name, serverName string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	return config.UpsertMCPJSONServer(config.MCPJSONPath(dir), serverName, fakeMCPEntry())
}

// branchDeclaresMCPServer commits a project .coddy/mcp.json on the named
// branch of the repository and returns to the previous branch, so an in-place
// checkout lands on different declarations.
func (s *wsFeatureState) branchDeclaresMCPServer(name, branch, serverName string) error {
	dir, ok := s.folders[name]
	if !ok {
		return fmt.Errorf("unknown folder %q", name)
	}
	if err := bddGit(dir, "checkout", branch); err != nil {
		return err
	}
	if err := config.UpsertMCPJSONServer(config.MCPJSONPath(dir), serverName, fakeMCPEntry()); err != nil {
		return err
	}
	if err := bddGit(dir, "add", "-A"); err != nil {
		return err
	}
	if err := bddGit(dir, "-c", "user.email=coddy@test", "-c", "user.name=coddy",
		"commit", "-m", "declare "+serverName); err != nil {
		return err
	}
	return bddGit(dir, "checkout", "-")
}

// sessionMCPClientsAre asserts the configured MCP clients the session holds,
// by name: a workspace switch must have swapped them for the new workspace's.
func (s *wsFeatureState) sessionMCPClientsAre(list string) error {
	st := s.mgr.SessionByID(s.sessionID)
	if st == nil {
		return fmt.Errorf("session %q not registered", s.sessionID)
	}
	clients := st.GetMCPClients()
	names := make([]string, 0, len(clients))
	for _, c := range clients {
		names = append(names, c.Name())
	}
	want := bddSplitList(list)
	if !reflect.DeepEqual(names, want) {
		return fmt.Errorf("session MCP clients = %v, want %v", names, want)
	}
	return nil
}

func (s *wsFeatureState) removeSessionWorktree() error {
	st := s.mgr.SessionByID(s.sessionID)
	if st == nil {
		return fmt.Errorf("session %q not registered", s.sessionID)
	}
	path := st.GetCWD()
	repo := gitws.MainCheckoutRoot(path)
	if repo == "" {
		return fmt.Errorf("session workspace %q has no main checkout", path)
	}
	if err := bddGit(repo, "worktree", "remove", "--force", path); err != nil {
		return err
	}
	s.mgr.ForgetLiveSession(s.sessionID)
	return nil
}

func (s *wsFeatureState) reopenSessionTranscript() error {
	req, err := http.NewRequest(http.MethodGet,
		s.ts.URL+"/coddy/sessions/"+url.PathEscape(s.sessionID)+"/messages", nil)
	if err != nil {
		return err
	}
	return s.do(req)
}

func (s *wsFeatureState) persistedCwdRemainsRemovedWorktree() error {
	raw, err := os.ReadFile(filepath.Join(s.sessRoot, s.sessionID, "session.json"))
	if err != nil {
		return err
	}
	var meta struct {
		CWD string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	if meta.CWD == "" {
		return fmt.Errorf("persisted cwd is empty")
	}
	if _, err := os.Stat(meta.CWD); !os.IsNotExist(err) {
		return fmt.Errorf("persisted cwd %q was rewritten or still exists: %v", meta.CWD, err)
	}
	return nil
}

func (s *wsFeatureState) requestFailsWithStatus(code int) error {
	if s.status != code {
		return fmt.Errorf("status = %d, want %d (body: %v)", s.status, code, s.body)
	}
	return nil
}

func (s *wsFeatureState) folderListingContains(list string) error {
	if s.status != http.StatusOK {
		return fmt.Errorf("folder listing returned %d: %v", s.status, s.body)
	}
	raw, _ := s.body["folders"].([]interface{})
	have := map[string]bool{}
	for _, f := range raw {
		if m, ok := f.(map[string]interface{}); ok {
			if n, ok := m["name"].(string); ok {
				have[n] = true
			}
		}
	}
	for _, want := range bddSplitList(list) {
		if !have[want] {
			return fmt.Errorf("folder %q missing in %v", want, raw)
		}
	}
	return nil
}

func initializeWorkspaceScenario(sc *godog.ScenarioContext) {
	s := &wsFeatureState{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		return ctx, s.reset()
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		s.close()
		return ctx, nil
	})

	sc.Step(`^a running coddy HTTP server$`, s.startServer)
	sc.Step(`^a workspace folder "([^"]+)" without git$`, s.plainFolder)
	sc.Step(`^a workspace folder "([^"]+)" containing subfolders "([^"]+)"$`, s.folderWithSubfolders)
	sc.Step(`^a workspace git repository "([^"]+)" with branches "([^"]+)"$`, s.gitRepo)
	sc.Step(`^a session rooted at folder "([^"]+)"$`, s.sessionRootedAt)
	sc.Step(`^the session switched to branch "([^"]+)" in a worktree$`, s.alreadySwitchedToWorktree)
	sc.Step(`^the session already has a user message$`, s.sessionHasUserMessage)
	sc.Step(`^a prompt turn is in flight for the session$`, s.promptTurnInFlight)
	sc.Step(`^the host reports drives "([^"]+)"$`, s.hostReportsDrives)

	sc.Step(`^I request the workspace context$`, s.requestContext)
	sc.Step(`^I switch the session workspace to folder "([^"]+)"$`, s.switchToFolder)
	sc.Step(`^I switch the session workspace to a folder that does not exist$`, s.switchToMissingFolder)
	sc.Step(`^a fresh session id switches its workspace to a folder that does not exist$`, s.freshSessionSwitchesToMissingFolder)
	sc.Step(`^the turn completes$`, s.theTurnCompletes)
	sc.Step(`^I switch the session to branch "([^"]+)" in a worktree$`, s.switchToBranchInWorktree)
	sc.Step(`^I switch the session to branch "([^"]+)"$`, s.switchToBranch)
	sc.Step(`^I browse workspace folders under "([^"]+)"$`, s.browseFolders)
	sc.Step(`^I browse the workspace drive list$`, s.browseDrives)
	sc.Step(`^I browse workspace folders under the filesystem root$`, s.browseFilesystemRoot)
	sc.Step(`^I create the folder "([^"]+)" under "([^"]+)"$`, s.createFolder)

	sc.Step(`^the context path points to folder "([^"]+)"$`, s.contextPathPointsTo)
	sc.Step(`^the context reports it is not a git repository$`, s.contextNotGitRepo)
	sc.Step(`^the context reports a git repository on branch "([^"]+)"$`, s.contextOnBranch)
	sc.Step(`^the context lists branches "([^"]+)"$`, s.contextListsBranches)
	sc.Step(`^the context reports the session is (not )?in a worktree$`, s.contextWorktreeFlag)
	sc.Step(`^the worktree path differs from the repository root$`, s.worktreePathDiffersFromRoot)
	sc.Step(`^the context names "([^"]+)" as the default branch$`, s.contextDefaultBranch)
	sc.Step(`^the session list names "([^"]+)" as its main checkout$`, s.sessionListMainCheckout)
	sc.Step(`^the worktree path is "([^"]+)" inside repository "([^"]+)"$`, s.worktreePathInsideRepo)
	sc.Step(`^repository "([^"]+)" reports no untracked files$`, s.repoHasNoUntrackedFiles)
	sc.Step(`^the session cwd is persisted as folder "([^"]+)"$`, s.sessionCwdPersistedAs)
	sc.Step(`^MCP project trust is "([^"]+)"$`, s.mcpProjectTrustIs)
	sc.Step(`^folder "([^"]+)" declares the project MCP server "([^"]+)"$`, s.folderDeclaresMCPServer)
	sc.Step(`^repository "([^"]+)" branch "([^"]+)" declares the project MCP server "([^"]+)"$`, s.branchDeclaresMCPServer)
	sc.Step(`^the session's configured MCP clients are "([^"]*)"$`, s.sessionMCPClientsAre)
	sc.Step(`^Git removes the session worktree$`, s.removeSessionWorktree)
	sc.Step(`^I reopen the session transcript$`, s.reopenSessionTranscript)
	sc.Step(`^the persisted session cwd remains the removed worktree$`, s.persistedCwdRemainsRemovedWorktree)
	sc.Step(`^the workspace request fails with status (\d+)$`, s.requestFailsWithStatus)
	sc.Step(`^no session was created$`, s.noSessionWasCreated)
	sc.Step(`^the folder listing contains "([^"]+)"$`, s.folderListingContains)
	sc.Step(`^the folder listing points at "([^"]+)" inside "([^"]+)"$`, s.folderListingPointsAtNewFolder)
	sc.Step(`^the folder listing has no folder above it$`, s.folderListingHasNoParent)
	sc.Step(`^the folder listing offers the drive list above it$`, s.folderListingParentIsDriveList)
	registerWorkspaceFetchSteps(sc, s)
	registerWorkspaceGroupSteps(sc, s)
	sc.Step(`^I create and switch to branch "([^"]+)"$`, s.createBranch)
	sc.Step(`^I request the git graph$`, s.requestGitGraph)
	sc.Step(`^the git graph shows HEAD on branch "([^"]+)"$`, s.graphShowsHEAD)
}

func TestWorkspaceSwitchingFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "workspace-switching",
		ScenarioInitializer: initializeWorkspaceScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/workspace_switching.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("workspace switching feature suite failed")
	}
}
