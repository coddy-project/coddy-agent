package llm

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const acpJournalFile = "acp-session.json"
const acpJournalVersion = 1
const acpJournalMaxBytes = 16 << 10
const acpJournalOmissionLimit = 64

// acpJournal is written before dispatch. A terminal success replaces it with
// the digest of the expected assistant reply, but that result alone is not
// enough to resume: the reply must also be present in Coddy's history.
// Arguments, credentials, workspace paths and transcript contents stay out
// of the file. The ACP session ID is an opaque identifier used by lifecycle RPCs.
type acpJournal struct {
	Version    int      `json:"version"`
	Owner      string   `json:"owner"`
	CoddyID    string   `json:"coddy_id"`
	Binding    string   `json:"binding"`
	Transport  string   `json:"transport"`
	SessionID  string   `json:"session_id"`
	Generation string   `json:"generation,omitempty"`
	Pending    []string `json:"pending_requests,omitempty"`
	PendingAll bool     `json:"pending_all,omitempty"`
	Thought    string   `json:"thought,omitempty"`
	ThoughtSet bool     `json:"thought_set,omitempty"`
	Defaults   string   `json:"defaults"`
	HistoryLen int      `json:"history_len"`
	History    string   `json:"history"`
	UserCount  int      `json:"user_count"`
	LastUser   string   `json:"last_user"`
	Reply      string   `json:"reply,omitempty"`
	Omissions  []string `json:"omit_from_replay,omitempty"`
	OmitAll    bool     `json:"omit_all_history,omitempty"`
}

func acpPersistDigest(value any) string {
	h := sha256.New()
	// Callers pass only JSON-safe values.
	if err := json.NewEncoder(h).Encode(value); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func acpJournalOwner(conv *Conversation) string {
	return acpPersistDigest([]string{conv.SessionID, filepath.Clean(conv.SessionDir)})
}

func (p *acpProvider) acpJournalBinding(spec acpSpec, conv *Conversation, cwd, permissionPolicy string) string {
	// The pool key is not enough: it omits mode and permission settings,
	// inherited environment, and other selections that may change on reload.
	exe, err := exec.LookPath(spec.command)
	if err != nil {
		return ""
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	realCWD, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	env := make([]string, 0, len(spec.env))
	for _, entry := range spec.env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "_", "SHLVL", "PWD", "OLDPWD":
			// These describe the launcher, not the agent's identity.
		default:
			env = append(env, entry)
		}
	}
	sort.Strings(env)
	return acpPersistDigest([]any{
		spec.key, spec.command, exe, info.Size(), info.ModTime().UnixNano(), spec.dir, spec.args, env,
		cwd, realCWD, conv.CWD, conv.Mode, permissionPolicy,
		p.in.Type, p.in.ACP, p.in.Model, p.in.ReasoningEffort,
	})
}

func acpJournalDefaults(def acpSessionDefaults) string {
	return acpPersistDigest([]string{def.model, def.mode})
}

// acpHistoryIdentity hashes the exact provider view once, taking the old
// prefix snapshot along the way. It is stricter than the live record, whose
// answer slots can match a folded reply and whose input omits tool output.
type acpHistoryIdentity struct {
	full, prefix string
	userCount    int
	lastUser     string
}

func identifyACPHistory(history []Message, prefixLen int) (id acpHistoryIdentity, err error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	var last Message
	for i, m := range history {
		if i == prefixLen {
			id.prefix = hex.EncodeToString(h.Sum(nil))
		}
		if err := enc.Encode(m); err != nil {
			return acpHistoryIdentity{}, err
		}
		if m.Role == RoleUser {
			id.userCount++
			last = m
		}
	}
	id.full = hex.EncodeToString(h.Sum(nil))
	if prefixLen == len(history) {
		id.prefix = id.full
	}
	id.lastUser = acpRequestDigest(last)
	return id, nil
}

func acpJournalReply(content string) string {
	return acpPersistDigest(strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n")))
}

func (j *acpJournal) replyIn(history []Message, identity acpHistoryIdentity) bool {
	if j.Reply == "" || j.HistoryLen >= len(history) || identity.prefix != j.History {
		return false
	}
	m := history[j.HistoryLen]
	return m.Role == RoleAssistant && len(m.ToolCalls) == 0 && acpJournalReply(m.Content) == j.Reply
}

// A text-bearing request is guarded even if its attachments are no longer
// projected. For an attachment-only request, prefer its persisted identity.
func acpRequestDigest(m Message) string {
	if len(m.ImageParts) == 0 || strings.TrimSpace(m.Content) != "" {
		return acpJournalReply(m.Content)
	}
	ids := make([]string, 0, len(m.ImageParts))
	for _, part := range m.ImageParts {
		switch {
		case part.FilePath != "":
			ids = append(ids, part.FilePath)
		case part.Name != "":
			ids = append(ids, part.Name)
		default:
			ids = append(ids, part.DataURL)
		}
	}
	return acpPersistDigest(ids)
}

func (j *acpJournal) mayRepeat(history []Message, identity acpHistoryIdentity, uncertain bool) bool {
	if uncertain && (identity.full == j.History || identity.userCount == 0) {
		return true
	}
	omitted := j.OmitAll || slices.Contains(j.Omissions, identity.lastUser)
	pending := uncertain && (j.PendingAll || slices.Contains(j.Pending, identity.lastUser) ||
		j.Generation == "" && identity.lastUser == j.LastUser)
	if !omitted && !pending {
		return false
	}
	// Reusing the same wording is allowed only for a newly appended user row.
	return len(history) <= j.HistoryLen || identity.prefix != j.History || identity.userCount <= j.UserCount || history[len(history)-1].Role != RoleUser
}

func appendACPRequestDigest(ids []string, all bool, digest string) ([]string, bool) {
	if all || slices.Contains(ids, digest) {
		return ids, all
	}
	if len(ids) == acpJournalOmissionLimit {
		return nil, true
	}
	return append(ids, digest), false
}

func (j *acpJournal) rememberOmissions() {
	if j.PendingAll {
		j.Omissions, j.OmitAll = nil, true
		return
	}
	for _, digest := range j.Pending {
		j.Omissions, j.OmitAll = appendACPRequestDigest(j.Omissions, j.OmitAll, digest)
	}
	// Older journals did not record the dispatched batch.
	if j.Generation == "" && j.UserCount > 0 {
		j.Omissions, j.OmitAll = appendACPRequestDigest(j.Omissions, j.OmitAll, j.LastUser)
	}
}

func (j *acpJournal) beginPrompt(plan acpPromptPlan) {
	j.Generation = rand.Text()
	// Answered turns may appear in a fresh replay as context, not as work
	// to run again. A tool call or truncated answer does not end a batch.
	batch := plan.send
	for i := len(batch) - 1; i >= 0; i-- {
		m := batch[i]
		if m.Role == RoleAssistant && len(m.ToolCalls) == 0 && !m.Truncated {
			batch = batch[i+1:]
			break
		}
	}
	for _, m := range batch {
		if m.Role == RoleUser && m.Content != acpOmittedRequest {
			j.Pending, j.PendingAll = appendACPRequestDigest(j.Pending, j.PendingAll, acpRequestDigest(m))
		}
	}
}

const acpOmittedRequest = "[A previous ACP request may already have run. It is not replayed.]"

// A fresh session can see the rest of the transcript, but never sees an
// uncertain task's text or attachments again. The live record still tracks
// the unredacted sequence so subsequent calls match Coddy's own history.
func (j *acpJournal) omitUncertainHistory(plan acpPromptPlan) acpPromptPlan {
	if len(plan.send) == 0 || len(j.Omissions) == 0 && !j.OmitAll {
		return plan
	}
	history := plan.send
	if history[len(history)-1].Role == RoleUser {
		if j.OmitAll {
			plan.send = history[len(history)-1:]
			return plan
		}
		history = history[:len(history)-1]
	}
	copied := false
	for i, m := range history {
		if m.Role == RoleUser && (j.OmitAll || slices.Contains(j.Omissions, acpRequestDigest(m))) {
			if !copied {
				plan.send = append([]Message(nil), plan.send...)
				copied = true
			}
			plan.send[i] = Message{Role: RoleUser, Content: acpOmittedRequest}
		}
	}
	return plan
}

func openACPJournal(dir string) (path string, unlock func(), err error) {
	if dir == "" {
		return "", func() {}, nil
	}
	path = filepath.Join(dir, acpJournalFile)
	lockPath := path + ".lock"
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() {
		return "", nil, errors.New("non-regular ACP session lock")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	unlock, acquired, err := platform.TryLockFile(lockPath)
	if err != nil {
		return "", nil, err
	}
	if !acquired {
		return "", nil, errors.New("another process is using the ACP session journal")
	}
	return path, unlock, nil
}

func readACPJournal(path string) (*acpJournal, error) {
	if path == "" {
		return nil, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > acpJournalMaxBytes {
		return nil, errors.New("not a bounded regular ACP session journal")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, acpJournalMaxBytes+1))
	if err != nil {
		return nil, err
	}
	var j acpJournal
	if len(data) > acpJournalMaxBytes || json.Unmarshal(data, &j) != nil || j.Version != acpJournalVersion ||
		j.Owner == "" || j.CoddyID == "" || j.Transport == "" || j.History == "" || j.LastUser == "" || j.HistoryLen < 0 || j.UserCount < 0 || j.UserCount > j.HistoryLen ||
		len(j.Omissions) > acpJournalOmissionLimit || len(j.Pending) > acpJournalOmissionLimit {
		return nil, errors.New("invalid ACP session journal")
	}
	return &j, nil
}

func writeACPJournal(path string, j *acpJournal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(data) > acpJournalMaxBytes {
		return errors.New("ACP session journal exceeds its size limit")
	}
	report, err := platform.WritePrivateFileReplacing(path, data)
	if err != nil {
		return err
	}
	return report.DirSyncErr
}

func acpJournalError(spec acpSpec, err error) error {
	return &ACPError{Kind: ACPErrorConfig, Agent: spec.label(), Message: fmt.Sprintf("cannot safely persist ACP session: %v", err)}
}

func acpUncertainPrompt(spec acpSpec) error {
	return &ACPError{Kind: ACPErrorStalled, Agent: spec.label(), Message: "the agent's last prompt in this conversation ended without a clear outcome and may have run; it is not sent again. Send a new message to go on"}
}

type acpSystemPrompt struct {
	Mode    string                `json:"mode"`
	Content []acpsdk.ContentBlock `json:"content"`
}

// callSessionSetup sends the common v1 lifecycle fields. The SDK does not yet
// declare systemPrompt on its request types.
func (p *acpProcess) callSessionSetup(ctx context.Context, method, cwd, sessionID, prompt string, out any) error {
	req := struct {
		CWD          string             `json:"cwd"`
		SessionID    string             `json:"sessionId,omitempty"`
		McpServers   []acpsdk.McpServer `json:"mcpServers"`
		SystemPrompt *acpSystemPrompt   `json:"systemPrompt,omitempty"`
	}{CWD: cwd, SessionID: sessionID, McpServers: []acpsdk.McpServer{}}
	if prompt != "" {
		req.SystemPrompt = &acpSystemPrompt{Mode: "append", Content: []acpsdk.ContentBlock{acpsdk.TextBlock(prompt)}}
	}
	err := p.call(ctx, method, req, out)
	switch {
	case err == nil || prompt == "":
		return err
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	// Agent diagnostics may echo the request in its message, data or stderr.
	// Keep the classification and code, but do not return any of that text.
	safe := &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: method, Message: "could not set up the session with acp.system_prompt (systemPrompt)"}
	var agentErr *ACPError
	if errors.As(err, &agentErr) {
		safe.Kind, safe.Code = agentErr.Kind, agentErr.Code
	}
	return safe
}

// restoreSession uses an advertised lifecycle method only, with no MCP
// forwarding. Replay notifications go to no prompt sink; permission requests
// in replay are cancelled by the unbound handler.
func (p *acpProcess) restoreSession(ctx context.Context, cwd, prompt string, j *acpJournal) (bool, error) {
	caps := p.init.AgentCapabilities
	method := "session/load"
	switch {
	case caps.SessionCapabilities.Resume != nil:
		method = "session/resume"
	case caps.LoadSession:
	default:
		return false, nil
	}
	if j.SessionID == "" || j.ThoughtSet || p.hasSession(j.SessionID) {
		return false, nil
	}
	// Resume has no replay. For load, start accepting notifications only
	// when the router sees the reply that ends the history replay.
	resuming := ""
	if method == "session/resume" {
		resuming = j.SessionID
	}
	defer p.beginSetup(resuming)()
	ctx, cancel := context.WithTimeout(ctx, acpSessionNewTimeout)
	defer cancel()
	var st *acpSessionState
	if err := p.callSessionSetup(ctx, method, cwd, j.SessionID, prompt, &st); err != nil {
		return false, err
	}
	if st == nil || (st.SessionID != "" && st.SessionID != j.SessionID) {
		return false, &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: method, Message: "invalid restored session state"}
	}
	st.SessionID = j.SessionID
	// Restoring the current mode as if it were the original default could
	// silently keep a mode an earlier turn selected. If the defaults don't
	// agree, use a fresh session instead.
	if acpJournalDefaults(acpDefaults(*st)) != j.Defaults || acpThoughtDigest(st) != j.Thought {
		return false, nil
	}
	return p.rememberSession(*st), nil
}

func acpSessionReplacementAllowed(err error) bool {
	var acpErr *ACPError
	return errors.As(err, &acpErr) && (acpErr.Kind == ACPErrorSelect || acpErr.Kind == ACPErrorRPC)
}

func (p *acpProvider) acpLivePermissionPolicy(conv *Conversation) string {
	mode := conv.PermissionMode
	if mode == "" {
		mode = config.PermModeAsk
	}
	return acpPersistDigest([]any{p.in.ACP.EffectivePermissions(), mode, conv.AskEveryTime,
		conv.AskPermission != nil, conv.GuardPermission != nil})
}

func acpThoughtDigest(st *acpSessionState) string {
	if st != nil {
		if opt, ok := thoughtLevelOptionOf(st.ConfigOptions); ok {
			return acpPersistDigest([]string{opt.ID, opt.current()})
		}
	}
	return ""
}

func (p *acpProcess) checkpointACPThought(id string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, overridden := p.thoughtSet[id]
	return acpThoughtDigest(p.states[id]), overridden
}

func acpPromptRefusedBeforeAction(out acpPromptOutcome) bool {
	var err *ACPError
	return !out.updated && !out.abandoned && errors.As(out.err, &err) &&
		err.Kind == ACPErrorRPC && err.Method == "session/prompt" && err.Code == -32602
}

func rollbackACPJournal(path string, previous *acpJournal) error {
	if previous != nil {
		return writeACPJournal(path, previous)
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return platform.SyncDir(filepath.Dir(path))
}
