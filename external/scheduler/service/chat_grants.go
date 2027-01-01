//go:build scheduler

package schedservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/internal/chatjson"
	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	chatGrantsFile     = "scheduler-handoffs.json"
	maxChatGrantsBytes = 1 << 20
)

var (
	chatGrantsMu      sync.Mutex
	pendingChatGrants = make(map[*chatGrantConfirmation]bool)
)

type chatGrantConfirmation struct {
	path     string
	identity ChatGrant
}

// A same-process change also invalidates a pending prompt when the rows
// remain identical, such as revoking before a grant is first installed.
func invalidateChatGrantConfirmations(path string, ref storage.JobRef) {
	for pending := range pendingChatGrants {
		if pending.path == path && pending.identity.matchesJob(ref) {
			pendingChatGrants[pending] = true
		}
	}
}

// ChatGrant binds a job revision to one physical chat workspace. It is stored
// outside job CRUD and does not confer permission to run a project job.
type ChatGrant struct {
	Job       string `json:"job"`
	Workspace string `json:"workspace"`
	CWD       string `json:"cwd"`
	SHA256    string `json:"sha256"`
	Create    bool   `json:"create"`
	SessionID string `json:"session_id,omitempty"`
	NewOnly   bool   `json:"new_only,omitempty"`
}

// A stored physical path must not be resolved anew into a different folder.
func grantedChatFolder(grant, cwd string) bool {
	return filepath.IsAbs(grant) && filepath.Clean(grant) == session.CanonicalWorkspacePath(grant) && session.SameWorkspacePath(grant, cwd)
}

// Revocation and lookup must agree even if a manually entered project path
// has a trailing separator or differs only in case on a case-insensitive host.
func (g ChatGrant) matchesJob(ref storage.JobRef) bool {
	if g.Job != ref.ID {
		return false
	}
	if ref.IsProject() {
		return grantedChatFolder(g.Workspace, ref.Workspace)
	}
	return g.Workspace == ""
}

// ReadChatGrant returns only a grant matching the job revision and physical cwd.
func ReadChatGrant(home string, snap storage.JobSnapshot, cwd string) (*ChatGrant, error) {
	if home == "" || snap.Digest == "" {
		return nil, nil
	}
	grants, err := readChatGrants(filepath.Join(home, chatGrantsFile))
	if err != nil {
		return nil, err
	}
	var match *ChatGrant
	for _, g := range grants {
		if g.SHA256 != snap.Digest || !g.matchesJob(snap.Ref) || !grantedChatFolder(g.CWD, cwd) {
			continue
		}
		if match != nil {
			return nil, errors.New("multiple matching scheduler chat grants")
		}
		match = &g
	}
	return match, nil
}

func readChatGrants(path string) ([]ChatGrant, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxChatGrantsBytes {
		return nil, errors.New("expected a regular scheduler-handoffs.json file up to 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("scheduler chat grants changed while opening")
	}
	reader := &io.LimitedReader{R: f, N: maxChatGrantsBytes + 1}
	dec := json.NewDecoder(reader)
	var rows []json.RawMessage
	if err := dec.Decode(&rows); err != nil {
		return nil, err
	}
	if rows == nil || dec.Decode(new(any)) != io.EOF || reader.N == 0 {
		return nil, errors.New("expected a single array of scheduler chat grants up to 1 MiB")
	}
	grants := make([]ChatGrant, 0, len(rows))
	for _, row := range rows {
		g, err := decodeChatGrant(row)
		if err != nil {
			return nil, err
		}
		if err := ValidateJobID(g.Job); err != nil || strings.TrimSpace(g.Job) != g.Job || g.SHA256 == "" || !filepath.IsAbs(g.CWD) || (g.Workspace != "" && !filepath.IsAbs(g.Workspace)) {
			return nil, errors.New("invalid scheduler chat grant identifiers")
		}
		if (g.NewOnly && !g.Create) || (g.SessionID != "" && (g.Create || session.ValidateFolderSessionID(g.SessionID) != nil)) {
			return nil, errors.New("invalid scheduler chat grant restrictions")
		}
		grants = append(grants, g)
	}
	return grants, nil
}

func decodeChatGrant(row json.RawMessage) (ChatGrant, error) {
	var g ChatGrant
	fields := map[string]any{
		"job": &g.Job, "workspace": &g.Workspace, "cwd": &g.CWD, "sha256": &g.SHA256,
		"create": &g.Create, "session_id": &g.SessionID, "new_only": &g.NewOnly,
	}
	if err := chatjson.Decode(row, fields); err != nil {
		return g, err
	}
	if _, omitted := fields["session_id"]; !omitted && g.SessionID == "" {
		return g, errors.New("empty scheduler chat grant session id")
	}
	return g, nil
}

// JobCWD resolves the cwd a scheduler job uses, enforcing project containment.
func JobCWD(processCWD string, snap storage.JobSnapshot) (string, error) {
	raw := ""
	if snap.FM != nil {
		raw = strings.TrimSpace(snap.FM.CWD)
	}
	if snap.Ref.IsProject() {
		return storage.ProjectCWD(snap.Ref.Workspace, raw)
	}
	base := strings.TrimSpace(processCWD)
	if base == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		base = wd
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw), nil
	}
	return filepath.Join(base, raw), nil
}

// SetChatHandoff asks the operator before changing the grant store. sessionID
// is supplied by the calling chat environment, never by the model.
func (o *Service) SetChatHandoff(addr JobAddr, mode, sessionID string, confirm func(storage.JobSnapshot, ChatGrant) error) error {
	if err := o.requireEnabled(); err != nil {
		return err
	}
	if o.Cfg.Paths.Home == "" || confirm == nil {
		return errors.New("scheduler chat grants need a coddy home and operator confirmation")
	}
	scope, err := NormalizeScope(addr.Scope)
	if err != nil {
		return err
	}
	addr.Scope = scope
	if scope == storage.ScopeProject && addr.Workspace != "" {
		// Retain the supplied path for the post-confirmation resolution as well.
		addr.Workspace, err = filepath.Abs(addr.Workspace)
		if err != nil {
			return err
		}
	}
	revoke := mode == "off"
	var restrictions ChatGrant
	switch mode {
	case "off", "existing":
	case "this_chat":
		if err := session.ValidateFolderSessionID(sessionID); err != nil {
			return err
		}
		restrictions.SessionID = sessionID
	case "new":
		restrictions.Create, restrictions.NewOnly = true, true
	case "existing_and_new":
		restrictions.Create = true
	default:
		return fmt.Errorf("%w: unknown chat handoff mode %q", ErrInvalidJob, mode)
	}
	resolve := func() (storage.JobSnapshot, ChatGrant, error) {
		if revoke {
			ref, err := o.chatHandoffIdentity(addr)
			return storage.JobSnapshot{Ref: ref}, ChatGrant{Job: ref.ID, Workspace: ref.Workspace}, err
		}
		snap, grant, err := o.chatHandoffProposal(addr, restrictions)
		if err == nil && mode == "this_chat" && !session.SameWorkspacePath(o.SessionWorkspace, grant.CWD) {
			err = errors.New("job cwd must match the operator chat workspace for this_chat")
		}
		return snap, grant, err
	}
	path := filepath.Join(session.CanonicalWorkspacePath(o.Cfg.Paths.Home), chatGrantsFile)
	var snap storage.JobSnapshot
	var grant ChatGrant
	var before []ChatGrant
	var pending *chatGrantConfirmation
	err = withChatGrants(path, false, func(grants []ChatGrant) error {
		var err error
		snap, grant, err = resolve()
		if err != nil {
			return err
		}
		before = chatGrantsForJob(grants, snap.Ref)
		pending = &chatGrantConfirmation{path: path, identity: grant}
		pendingChatGrants[pending] = false
		return nil
	})
	if err != nil {
		return err
	}
	defer func() {
		chatGrantsMu.Lock()
		defer chatGrantsMu.Unlock()
		delete(pendingChatGrants, pending)
	}()
	if err := confirm(snap, grant); err != nil {
		return err
	}

	return withChatGrants(path, false, func(grants []ChatGrant) error {
		if pendingChatGrants[pending] || !slices.Equal(before, chatGrantsForJob(grants, snap.Ref)) {
			return errors.New("scheduler chat grants changed during confirmation; request the change again")
		}
		fresh, checked, err := resolve()
		if err != nil {
			return err
		}
		if checked != grant || fresh.Ref != snap.Ref {
			return errors.New("scheduler job changed during chat handoff confirmation")
		}
		next := withoutChatGrants(grants, snap.Ref)
		if !revoke {
			next = append(next, grant)
		}
		if !revoke || len(next) != len(grants) {
			if err := writeChatGrants(path, next); err != nil {
				return err
			}
		}
		invalidateChatGrantConfirmations(path, snap.Ref)
		return nil
	})
}

func (o *Service) chatHandoffIdentity(addr JobAddr) (storage.JobRef, error) {
	if err := ValidateJobID(addr.ID); err != nil {
		return storage.JobRef{}, err
	}
	id := strings.TrimSpace(addr.ID)
	if addr.Scope != storage.ScopeProject {
		return o.roots().UserRef(id), nil
	}
	if addr.Workspace == "" {
		return storage.JobRef{}, ErrWorkspaceUnknown
	}
	return o.roots().ProjectRef(session.CanonicalWorkspacePath(addr.Workspace), id), nil
}

func chatGrantsForJob(grants []ChatGrant, ref storage.JobRef) []ChatGrant {
	var matched []ChatGrant
	for _, grant := range grants {
		if grant.matchesJob(ref) {
			matched = append(matched, grant)
		}
	}
	return matched
}

func withoutChatGrants(grants []ChatGrant, refs ...storage.JobRef) []ChatGrant {
	next := make([]ChatGrant, 0, len(grants))
	for _, grant := range grants {
		if !slices.ContainsFunc(refs, grant.matchesJob) {
			next = append(next, grant)
		}
	}
	return next
}

func withChatGrants(path string, skipAbsent bool, fn func([]ChatGrant) error) error {
	chatGrantsMu.Lock()
	defer chatGrantsMu.Unlock()
	lock := path + ".lock"
	if info, err := os.Lstat(lock); err == nil && !info.Mode().IsRegular() {
		return errors.New("expected a regular scheduler chat grants lock file")
	} else if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if skipAbsent {
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				return fn(nil)
			} else if err != nil {
				return err
			}
		}
	}
	unlock, err := platform.LockFile(lock)
	if err != nil {
		return err
	}
	defer unlock()
	grants, err := readChatGrants(path)
	if err != nil {
		return err
	}
	return fn(grants)
}

func writeChatGrants(path string, grants []ChatGrant) error {
	data, err := json.MarshalIndent(grants, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > maxChatGrantsBytes {
		return errors.New("scheduler chat grants exceed 1 MiB")
	}
	return config.AtomicWriteFile(path, append(data, '\n'), 0o600)
}

// changeChatGrantIdentities removes stale grants before a job identity can be
// reused. Keep the lock through the file operation so approval cannot race it.
func (o *Service) changeChatGrantIdentities(vacant *storage.JobRef, change func() error, refs ...storage.JobRef) error {
	if o.Cfg.Paths.Home == "" {
		return change()
	}
	path := filepath.Join(session.CanonicalWorkspacePath(o.Cfg.Paths.Home), chatGrantsFile)
	return withChatGrants(path, true, func(grants []ChatGrant) error {
		if vacant != nil {
			if _, err := os.Lstat(vacant.Path); err == nil {
				return ErrJobExists
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		next := withoutChatGrants(grants, refs...)
		if len(next) != len(grants) {
			if err := writeChatGrants(path, next); err != nil {
				return fmt.Errorf("invalidate scheduler chat grants: %w", err)
			}
		}
		for _, ref := range refs {
			invalidateChatGrantConfirmations(path, ref)
		}
		return change()
	})
}

func (o *Service) chatHandoffProposal(addr JobAddr, grant ChatGrant) (storage.JobSnapshot, ChatGrant, error) {
	if addr.Workspace != "" {
		addr.Workspace = session.CanonicalWorkspacePath(addr.Workspace)
	}
	ref, err := o.ref(addr)
	if err != nil {
		return storage.JobSnapshot{}, grant, err
	}
	snap, err := storage.ReadSnapshot(ref)
	if err != nil {
		return snap, grant, err
	}
	if trust, reason := Decide(o.Cfg, snap); trust != TrustTrusted {
		return snap, grant, fmt.Errorf("%w: %s", ErrJobUntrusted, reason)
	}
	if snap.FM == nil || (snap.FM.Mode != "" && snap.FM.Mode != "agent") {
		return snap, grant, fmt.Errorf("%w: chat handoff requires agent mode", ErrRunRefused)
	}
	cwd, err := JobCWD(o.ProcessCWD, snap)
	if err != nil {
		return snap, grant, err
	}
	cwd = session.CanonicalWorkspacePath(cwd)
	if ref.IsProject() {
		if _, err := storage.ProjectCWD(ref.Workspace, cwd); err != nil {
			return snap, grant, err
		}
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return snap, grant, fmt.Errorf("%w: job cwd is not an available folder: %s", ErrRunRefused, cwd)
	}
	grant.Job, grant.Workspace, grant.CWD, grant.SHA256 = ref.ID, ref.Workspace, cwd, snap.Digest
	return snap, grant, nil
}
