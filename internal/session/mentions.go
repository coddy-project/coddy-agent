package session

// Prompt mentions: every "@" reference a user writes is resolved here, once,
// when the message enters the conversation, into an attachment that rides in
// that same user message - a file's text, a folder's listing, another
// session's digest, a rule's body, a subagent the user wants involved. The
// message is persisted with them and never resolved again, so nothing a
// mention produces moves the system prompt or rewrites a message the
// provider has already cached.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/docs"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/textenc"
)

// Limits of what one mention may put into a message.
const (
	// mentionRangeScanBytes bounds how much of a file a ranged mention reads
	// to find its lines: a range narrows a log far larger than the inline cap.
	mentionRangeScanBytes = 64 << 20
	// mentionListingEntries caps a folder listing.
	mentionListingEntries = 400
	// mentionListingWalkDepth bounds the walk of a folder git does not list:
	// one outside any checkout, or one git ignores as a whole.
	mentionListingWalkDepth = 4
	// sessionDigestBytes caps the digest of another session.
	sessionDigestBytes = 24 << 10
	// sessionDigestMessageBytes caps one message inside a digest.
	sessionDigestMessageBytes = 3 << 10
	// mentionDocChars caps a page of the built-in documentation, in
	// characters: every guide fits, and a long reference page arrives as its
	// beginning with the way to read the rest.
	mentionDocChars = 64 << 10
)

// MentionAgent is a subagent a prompt may mention as "@agent:<name>".
type MentionAgent struct {
	Name        string
	Description string
	// Blocked says why this one cannot be spawned (a project definition
	// awaiting approval); its description is then withheld.
	Blocked string
}

// MentionScope is what one prompt may resolve beyond files and folders.
// Files and folders are read for every prompt; the meta references need a
// person on the other end or a surface that can keep them private.
type MentionScope struct {
	// Sessions resolves "@session:<id>" into a digest of that session. Off for
	// a child's task, written by a model, and for a messenger chat, where the
	// people talking are not the owner of every other session on the host.
	Sessions bool
	// Plans inlines "@plans/<slug>.plan.md" from the session bundle.
	Plans bool
	// URLs reads the page an "@https://..." mention names, through the web
	// tools' fetcher and its address guard (mention.FetchURL).
	URLs bool
	// Agents lists the subagents "@agent:<name>" may name, read only when a
	// prompt holds such a mention. The note, when set, is why none can be
	// spawned in this turn; the mention still says which one the user meant.
	Agents func() (agents []MentionAgent, note string)
	// ConfineHome, when set, keeps file and folder mentions inside the
	// session's workspace and out of this directory (the agent's home): a
	// restricted turn (TurnRestriction.ConfineToWorkspace) attaches nothing
	// else, and the mention stays plain text.
	ConfineHome string
	// Confined turns ConfineHome on; ConfineHome may be empty when the agent
	// has no home to keep out.
	Confined bool
	// WorkspaceRoots are the extra workspace roots a confined prompt may
	// reach beside cwd (ACP additionalDirectories): a mention of a file under
	// one of them attaches the file. Empty for a session that carries none,
	// and never read while Confined is off.
	WorkspaceRoots []string
}

// mentionScope is what a prompt of this session may resolve. A child's task
// was written by the parent model and reads files and folders only; a
// messenger chat does not reach into other sessions.
func (m *Manager) mentionScope(st *State, subagentTurn, askMode bool) MentionScope {
	if subagentTurn || st == nil {
		return MentionScope{}
	}
	// A restricted turn reads inside its workspace - the working directory
	// and the extra roots the session carries - and fetches no page for
	// anybody.
	if r := st.GetTurnRestriction(); r != nil && r.ConfineToWorkspace {
		home := ""
		if cfg := m.Cfg(); cfg != nil {
			home = cfg.Paths.Home
		}
		return MentionScope{Confined: true, ConfineHome: home, WorkspaceRoots: st.GetAdditionalDirectories()}
	}
	return MentionScope{
		Sessions: m.store != nil && !IsGatewayOrigin(st.GetOrigin()),
		Plans:    true,
		URLs:     true,
		Agents: func() ([]MentionAgent, string) {
			return m.mentionAgents(st.GetCWD(), askMode)
		},
	}
}

// mentionAgents lists the subagents the parent model is offered, with the
// same trust decisions: a project definition awaiting approval is named with
// its description withheld.
func (m *Manager) mentionAgents(cwd string, askMode bool) ([]MentionAgent, string) {
	cfg := m.Cfg()
	if cfg == nil || !cfg.Subagents.ResolvedEnabled() {
		return nil, ""
	}
	loader := subagents.NewLoader(cfg.Subagents.SearchDirs(), cfg.Subagents.ResolvedProjectTrust())
	loader.Log = m.log
	entries := subagents.BuildCatalog(loader.Load(cwd, cfg.Paths.Home), cfg.Subagents.ResolvedProjectTrust(),
		subagents.CanonicalWorkspace(cwd), subagents.NewTrustStore(cfg.Paths.Home))
	var out []MentionAgent
	for _, e := range entries {
		if e.Hidden {
			continue
		}
		a := MentionAgent{Name: e.Name, Description: e.Description}
		if e.NeedsApproval {
			a.Description = ""
			a.Blocked = fmt.Sprintf("its project definition awaits approval (coddy agents trust %s)", e.Name)
		}
		out = append(out, a)
	}
	note := ""
	if askMode {
		note = "ask mode is read-only and delegates nothing"
	}
	return out, note
}

// mentionResolver resolves the mentions of one prompt.
type mentionResolver struct {
	ctx        context.Context
	cwd        string
	home       string
	sessionID  string
	sessionDir string
	store      *FileStore
	live       func(id string) *State
	rules      []*rules.Rule
	// cfg holds the rules settings that "@rule:<folder>/<name>" reads a
	// subfolder's rule folder under; nil reads none.
	cfg   *config.Config
	scope MentionScope
	// agents are read from scope.Agents the first time a prompt names one.
	agents       []MentionAgent
	agentsNote   string
	agentsLoaded bool
	// seen holds the key of every attachment already in the prompt, so a
	// reference repeated in one message is read once.
	seen map[string]bool
	// dry resolves without reading: a file is looked at, never opened; a
	// folder is not listed; a session is found, not summarised; a page is
	// not fetched. CheckMentions runs it, so what the composer marks is what
	// sending would attach.
	dry bool
	// lang is the language of the surface running the turn; empty, a
	// documentation page is read in the language the prompt is written in.
	lang string
}

// ResolvePromptMentions returns blocks with an attachment resource after each
// text block for every reference that text makes. A reference that names
// nothing - "@username", a path that does not exist - stays prose; one that
// names something that cannot be inlined (a binary file, a file too large
// without a range) is still attached, with a note saying why its body is
// missing, so the model does not guess. It never fails the prompt.
func (m *Manager) ResolvePromptMentions(ctx context.Context, st *State, blocks []acp.ContentBlock, scope MentionScope) []acp.ContentBlock {
	if st == nil {
		return blocks
	}
	r := &mentionResolver{
		ctx:        ctx,
		cwd:        st.GetCWD(),
		home:       mention.HomeDir(),
		sessionID:  st.GetID(),
		sessionDir: strings.TrimSpace(st.GetPersistedSessionDir()),
		rules:      st.GetRulesCatalog(),
		scope:      scope,
		lang:       st.GetTurnLang(),
	}
	if m != nil {
		r.store = m.store
		r.live = m.getSession
		r.cfg = m.Cfg()
	}
	return r.resolve(blocks)
}

// ResolveMentionsInDir is ResolvePromptMentions for a caller without a
// session: files and folders only.
func ResolveMentionsInDir(cwd string, blocks []acp.ContentBlock) []acp.ContentBlock {
	r := &mentionResolver{ctx: context.Background(), cwd: cwd, home: mention.HomeDir()}
	return r.resolve(blocks)
}

func (r *mentionResolver) resolve(blocks []acp.ContentBlock) []acp.ContentBlock {
	r.seen = map[string]bool{}
	for _, b := range blocks {
		if b.Type == acp.ContentTypeResource && b.Resource != nil && strings.TrimSpace(b.Resource.Text) != "" {
			r.seen[r.resourceKey(b.Resource)] = true
		}
	}
	out := make([]acp.ContentBlock, 0, len(blocks)+2)
	for _, b := range blocks {
		out = append(out, b)
		if b.Type != acp.ContentTypeText {
			continue
		}
		for _, tok := range mention.Parse(b.Text) {
			if res, _, ok := r.resolveToken(b.Text, tok); ok {
				out = append(out, acp.ContentBlock{Type: acp.ContentTypeResource, Resource: res})
			}
		}
	}
	return out
}

// resourceKey is the identity of an attachment: its kind and what it names.
func (r *mentionResolver) resourceKey(res *acp.Resource) string {
	kind := mention.KindFile
	if res.Mention != nil && res.Mention.Kind != "" {
		kind = res.Mention.Kind
	}
	base, start, end := SplitLineRangeURI(res.URI)
	if kind == mention.KindFile || kind == mention.KindDirectory {
		if loc, ok := mention.Resolve(r.cwd, r.home, base); ok {
			base = loc.Display
		}
	}
	return kind + "|" + lineRangeURI(base, start, end)
}

func (r *mentionResolver) claim(key string) bool {
	if r.dry {
		// A check marks every mention, the repeated one too.
		return true
	}
	if r.seen[key] {
		return false
	}
	r.seen[key] = true
	return true
}

// resolveToken reads one token. reading is the index of the path reading
// that won, -1 for a meta reference or a web page.
func (r *mentionResolver) resolveToken(text string, tok mention.Token) (res *acp.Resource, reading int, ok bool) {
	typed := text[tok.Start+1 : tok.End]
	if tok.URL != "" {
		res, ok = r.resolveURL(tok.URL)
		return res, -1, ok
	}
	switch tok.Scheme {
	case mention.SchemeSession:
		res, ok = r.resolveSession(tok.Ref, typed)
		return res, -1, ok
	case mention.SchemeRule:
		res, ok = r.resolveRule(tok.Ref, typed)
		return res, -1, ok
	case mention.SchemeAgent:
		res, ok = r.resolveAgent(tok.Ref, typed)
		return res, -1, ok
	case mention.SchemeCoddy:
		res, ok = r.resolveDoc(tok.Ref, typed, r.docLang(text))
		return res, -1, ok
	}
	if tok.Scheme != "" {
		// An extension scheme is only real while a provider declares it: one
		// that does not exist leaves the token its path readings ("@src:10-20"
		// is a range of a file named "src").
		if res, ok := r.resolveExtensionMention(tok, typed); ok {
			return res, -1, true
		}
	}
	for i, rd := range tok.Readings {
		// The label is the path as typed, without its quotes or the range
		// the lines attribute carries: what ForDisplay matches the text by.
		if res, ok, stop := r.resolvePath(rd, rd.Path); stop {
			return res, i, ok
		}
	}
	// A bare word that names no path may still name a mention-only rule:
	// "@deploy" the way Cursor spells it.
	if last := len(tok.Readings) - 1; !tok.Quoted && last >= 0 {
		if name := tok.Readings[last].Path; isBareName(name) {
			if rule := findMentionRule(r.rules, name); rule != nil {
				res, ok = r.ruleResource(rule, name)
				return res, last, ok
			}
		}
	}
	return nil, -1, false
}

// isBareName reports whether a token is a plain name rather than a path.
func isBareName(s string) bool {
	if s == "" || strings.ContainsAny(s, `/\.~:`) {
		return false
	}
	return true
}

// resolvePath reads one path reading. stop is true once the reading named
// something - resolved or not - so no shorter reading of the token is tried.
func (r *mentionResolver) resolvePath(reading mention.PathReading, typed string) (res *acp.Resource, ok bool, stop bool) {
	if r.scope.Plans && r.sessionDir != "" && plans.IsPlanMention(reading.Path) {
		if doc, err := plans.ReadByMention(r.sessionDir, reading.Path); err == nil {
			key := mention.KindPlan + "|" + reading.Path
			if !r.claim(key) {
				return nil, false, true
			}
			return &acp.Resource{
				URI:      filepath.ToSlash(strings.TrimPrefix(reading.Path, "./")),
				MimeType: "text/markdown; charset=utf-8",
				Text:     doc.Content,
				Mention:  &acp.ResourceMention{Kind: mention.KindPlan},
			}, true, true
		}
	}
	loc, okLoc := mention.Resolve(r.cwd, r.home, reading.Path)
	if !okLoc {
		return nil, false, false
	}
	if r.scope.Confined && !PathInWorkspace(loc.Abs, r.cwd, r.scope.ConfineHome, r.scope.WorkspaceRoots) {
		return nil, false, false
	}
	info, err := os.Stat(loc.Abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) || errors.Is(err, syscall.ENOTDIR) {
			return nil, false, false
		}
		// It is there, but it cannot be looked at: say so.
		res := r.fileResource(loc, reading, typed)
		if res == nil {
			return nil, false, true
		}
		res.Text = fmt.Sprintf("Not inlined: %s could not be read (%v).", loc.Display, unwrapPathError(err))
		return res, true, true
	}
	if info.IsDir() {
		display := strings.TrimSuffix(loc.Display, "/") + "/"
		if loc.Display == "./" {
			display = "./"
		}
		key := mention.KindDirectory + "|" + display
		if !r.claim(key) {
			return nil, false, true
		}
		listing := ""
		if !r.dry {
			listing = r.listFolder(loc, display)
		}
		return &acp.Resource{
			URI:      display,
			MimeType: "text/plain; charset=utf-8",
			Text:     listing,
			Mention:  &acp.ResourceMention{Kind: mention.KindDirectory, Typed: typed, Path: loc.Abs},
		}, true, true
	}
	if strings.HasSuffix(reading.Path, "/") || strings.HasSuffix(reading.Path, `\`) {
		// "@name/" asked for a folder and found a file: not what was meant.
		return nil, false, false
	}
	res = r.fileResource(loc, reading, typed)
	if res == nil {
		return nil, false, true
	}
	if !r.dry {
		res.Text = readMentionFile(loc, info, reading.Range)
	}
	return res, true, true
}

// fileResource is the attachment shell of a file mention, or nil when the
// same file (and range) is already attached.
func (r *mentionResolver) fileResource(loc mention.Location, reading mention.PathReading, typed string) *acp.Resource {
	uri := lineRangeURI(loc.Display, reading.Range.Start, reading.Range.End)
	if !r.claim(mention.KindFile + "|" + uri) {
		return nil
	}
	return &acp.Resource{
		URI:      uri,
		MimeType: "text/plain; charset=utf-8",
		Mention:  &acp.ResourceMention{Kind: mention.KindFile, Typed: typed, Path: loc.Abs},
	}
}

func unwrapPathError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// readMentionFile returns the text a file mention inlines: the file, or the
// lines of its range, or a note saying why there is nothing to inline.
func readMentionFile(loc mention.Location, info os.FileInfo, rng mention.Range) string {
	size := info.Size()
	if rng.IsZero() && size > MaxPromptAttachmentBytes {
		return fmt.Sprintf("Not inlined: %s is %s, over the %s a mention inlines. Read the part you need with the read tool (offset and limit), or mention a line range such as @%s:1-200.",
			loc.Display, humanBytes(size), humanBytes(MaxPromptAttachmentBytes), loc.Display)
	}
	limit := int64(MaxPromptAttachmentBytes)
	if !rng.IsZero() {
		limit = mentionRangeScanBytes
	}
	f, err := os.Open(loc.Abs)
	if err != nil {
		return fmt.Sprintf("Not inlined: %s could not be read (%v).", loc.Display, unwrapPathError(err))
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return fmt.Sprintf("Not inlined: %s could not be read (%v).", loc.Display, unwrapPathError(err))
	}
	text, _, err := textenc.DecodeToUTF8(data)
	if err != nil {
		return fmt.Sprintf("Not inlined: %s is binary, or text in an encoding that could not be detected (%s).", loc.Display, humanBytes(size))
	}
	if rng.IsZero() {
		if text == "" {
			return "(empty file)"
		}
		return text
	}
	sliced, err := sliceLines(text, rng.Start, rng.End)
	if err != nil {
		lines := strings.Count(text, "\n")
		if text != "" && !strings.HasSuffix(text, "\n") {
			lines++
		}
		return fmt.Sprintf("Not inlined: lines %d-%d are past the end of %s, which has %d lines.", rng.Start, rng.End, loc.Display, lines)
	}
	if len(sliced) > MaxPromptAttachmentBytes {
		cut := sliced[:MaxPromptAttachmentBytes]
		for !utf8.ValidString(cut) && len(cut) > 0 {
			cut = cut[:len(cut)-1]
		}
		return cut + fmt.Sprintf("\n\n[cut at %s: the range is longer than a mention inlines]", humanBytes(MaxPromptAttachmentBytes))
	}
	return sliced
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// listFolder renders a folder mention: its entries, breadth first so a large
// tree shows its top levels whole rather than one branch deep, with the
// folders whose contents were cut marked. Inside the workspace the index
// answers, so what .gitignore leaves out stays out; elsewhere the folder is
// walked with the index's skip list.
func (r *mentionResolver) listFolder(loc mention.Location, display string) string {
	// The folder as it is on disk now, not as the completion index last saw
	// it: a folder written a moment before the prompt is listed whole. Inside
	// a git checkout git decides what is left out; a folder git offers nothing
	// of (ignored as a whole, or not a checkout) is walked.
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	rel, _, gitOK := mention.ListGitFolder(ctx, loc.Abs, mention.MaxIndexEntries)
	source := mention.SourceGit
	if !gitOK || len(rel) == 0 {
		rel = walkFolder(loc.Abs, mentionListingWalkDepth, mentionListingEntries*4)
		source = ""
	}
	sort.SliceStable(rel, func(i, j int) bool {
		di, dj := entryDepth(rel[i].Path), entryDepth(rel[j].Path)
		if di != dj {
			return di < dj
		}
		return rel[i].Path < rel[j].Path
	})
	total := len(rel)
	shown := rel
	if len(shown) > mentionListingEntries {
		shown = shown[:mentionListingEntries]
	}
	kept := make(map[string]bool, len(shown))
	for _, e := range shown {
		kept[e.Path] = true
	}
	cutDirs := map[string]bool{}
	for _, e := range rel[len(shown):] {
		parent := parentDir(e.Path)
		for parent != "" && !kept[parent] {
			parent = parentDir(strings.TrimSuffix(parent, "/"))
		}
		if parent != "" {
			cutDirs[parent] = true
		}
	}
	sort.Slice(shown, func(i, j int) bool { return shown[i].Path < shown[j].Path })
	var b strings.Builder
	switch {
	case total == 0:
		fmt.Fprintf(&b, "Folder %s is empty", display)
	case total == len(shown):
		fmt.Fprintf(&b, "Folder %s holds %d entries", display, total)
	default:
		fmt.Fprintf(&b, "Folder %s holds %d entries; the first %d by depth are listed", display, total, len(shown))
	}
	if source == mention.SourceGit {
		b.WriteString(" (files ignored by git left out)")
	}
	b.WriteString(":\n")
	for _, e := range shown {
		b.WriteString(e.Path)
		if cutDirs[e.Path] {
			b.WriteString("  (more inside, not listed)")
		}
		b.WriteByte('\n')
	}
	if total > len(shown) {
		fmt.Fprintf(&b, "%d more entries are not listed; read a subfolder with the read tool.\n", total-len(shown))
	}
	return strings.TrimRight(b.String(), "\n")
}

func entryDepth(p string) int { return strings.Count(strings.TrimSuffix(p, "/"), "/") }

func parentDir(p string) string {
	p = strings.TrimSuffix(p, "/")
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i+1]
}

// walkFolder lists dir relative to itself, depth-bounded and capped, with the
// folders the workspace index never enters skipped.
func walkFolder(dir string, maxDepth, limit int) []mention.Entry {
	var out []mention.Entry
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/")
		if d.IsDir() {
			if mention.SkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			out = append(out, mention.Entry{Path: rel + "/", Dir: true})
			if depth+1 >= maxDepth {
				return filepath.SkipDir
			}
		} else {
			out = append(out, mention.Entry{Path: rel})
		}
		if len(out) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	return out
}

// mentionURLTimeout bounds how long a prompt waits for a mentioned page.
const mentionURLTimeout = 25 * time.Second

// resolveURL attaches the page an "@https://..." mention names, read now. A
// page that cannot be read is still attached, with the reason, so the model
// knows the user pointed at it.
func (r *mentionResolver) resolveURL(u string) (*acp.Resource, bool) {
	if !r.scope.URLs {
		return nil, false
	}
	if !r.claim(mention.KindURL + "|" + u) {
		return nil, false
	}
	if r.dry {
		if !mention.CanFetchURL() {
			return nil, false
		}
		return &acp.Resource{URI: u, Mention: &acp.ResourceMention{Kind: mention.KindURL, Name: u}}, true
	}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, mentionURLTimeout)
	defer cancel()
	text, ok, err := mention.FetchURL(ctx, u)
	if !ok {
		return nil, false
	}
	if err != nil {
		text = fmt.Sprintf("Not inlined: %s could not be read (%v). The webfetch tool can try again.", u, err)
	}
	return &acp.Resource{
		URI:      u,
		MimeType: "text/markdown; charset=utf-8",
		Text:     text,
		Mention:  &acp.ResourceMention{Kind: mention.KindURL, Name: u},
	}, true
}

// resolveSession attaches a digest of another session.
func (r *mentionResolver) resolveSession(ref, typed string) (*acp.Resource, bool) {
	if !r.scope.Sessions || r.store == nil {
		return nil, false
	}
	id, err := r.store.ResolveSessionID(ref)
	if err != nil || id == r.sessionID {
		return nil, false
	}
	key := mention.KindSession + "|" + id
	if !r.claim(key) {
		return nil, false
	}
	if r.dry {
		return &acp.Resource{URI: "session:" + id, Mention: &acp.ResourceMention{Kind: mention.KindSession, Typed: typed}}, true
	}
	digest, title, err := r.sessionDigest(id)
	if err != nil {
		return nil, false
	}
	return &acp.Resource{
		URI:      "session:" + id,
		MimeType: "text/plain; charset=utf-8",
		Text:     digest,
		Mention:  &acp.ResourceMention{Kind: mention.KindSession, Name: title, Typed: typed},
	}, true
}

// sessionDigest renders what the model gets for "@session:<id>": where the
// session ran, its summary when it was compacted, and its latest messages
// within a budget, with the path of the full transcript for anything cut.
func (r *mentionResolver) sessionDigest(id string) (string, string, error) {
	var msgs []llm.Message
	var meta SessionMeta
	dir := r.store.SessionPath(id)
	if st := r.liveSession(id); st != nil {
		msgs = st.GetMessages()
		meta = SessionMeta{ID: id, CWD: st.GetCWD(), Title: persistedConversationTitle(st)}
	}
	if snap, err := r.store.ReadSnapshot(id); err == nil {
		if msgs == nil {
			msgs = snap.Messages
		}
		title := meta.Title
		meta = snap.Meta
		if title != "" {
			meta.Title = title
		}
		if snap.Dir != "" {
			dir = snap.Dir
		}
	} else if msgs == nil {
		return "", "", err
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = titleFromMessages(msgs)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Session %s", id)
	if title != "" {
		fmt.Fprintf(&b, " - %q", title)
	}
	b.WriteString("\n")
	if meta.CWD != "" {
		fmt.Fprintf(&b, "Workspace: %s\n", meta.CWD)
	}
	if meta.CreatedAt != "" || meta.UpdatedAt != "" {
		fmt.Fprintf(&b, "Started: %s, last active: %s\n", orDash(meta.CreatedAt), orDash(meta.UpdatedAt))
	}
	fmt.Fprintf(&b, "Full transcript (JSON): %s\n", filepath.Join(dir, MessagesFileName))

	// The window opens with the chain of summary rows (LLMWindow): together they
	// are the earlier conversation, oldest first, and a chain too long for its
	// share loses its oldest rows, not the newest. The request an in-turn row
	// carries in front of its summary is kept apart and clipped on its own: it
	// is the oldest text of the chain, and no later summary repeats it.
	window := MessagesForLLM(msgs)
	var summaries []string
	request := ""
	for len(window) > 0 && window[0].CompactionSummary {
		text := strings.TrimSpace(window[0].Content)
		if prompt, summary, ok := SplitInTurnSummary(window[0].Content); ok && request == "" {
			request = clipText(strings.TrimSpace(prompt), sessionDigestMessageBytes) + "\n\n" + strings.TrimSpace(inTurnSummaryPreamble)
			text = strings.TrimSpace(summary)
		}
		summaries = append(summaries, text)
		window = window[1:]
	}
	if len(summaries) > 0 {
		b.WriteString("\nSummary of its earlier conversation:\n")
		if request != "" {
			b.WriteString(request + "\n")
		}
		b.WriteString(clipTextFront(strings.Join(summaries, "\n\n"), sessionDigestBytes/3))
		b.WriteString("\n")
	}
	lines := digestLines(window)
	budget := sessionDigestBytes - b.Len()
	start := len(lines)
	used := 0
	for start > 0 && used+len(lines[start-1])+1 <= budget {
		start--
		used += len(lines[start]) + 1
	}
	if start > 0 {
		fmt.Fprintf(&b, "\nLatest messages (%d earlier ones left out):\n", countMessages(lines[:start]))
	} else {
		b.WriteString("\nConversation:\n")
	}
	for _, l := range lines[start:] {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n"), title, nil
}

func (r *mentionResolver) liveSession(id string) *State {
	if r.live == nil {
		return nil
	}
	return r.live(id)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// digestLines renders messages as "User: ..." / "Assistant: ..." entries.
// Tool results are left out: the assistant's own words say what they found,
// and a line names the tools it called.
func digestLines(msgs []llm.Message) []string {
	var out []string
	for _, m := range msgs {
		switch m.Role {
		case llm.RoleUser:
			if m.BackgroundWake != nil || m.GoalTurn != nil || m.CompactionSummary {
				continue
			}
			text := UserMessageDisplayText(m.Content)
			if text == "" {
				continue
			}
			out = append(out, "User: "+clipText(text, sessionDigestMessageBytes))
		case llm.RoleAssistant:
			if text := strings.TrimSpace(m.Content); text != "" {
				out = append(out, "Assistant: "+clipText(text, sessionDigestMessageBytes))
			}
			if len(m.ToolCalls) > 0 {
				var names []string
				seen := map[string]bool{}
				for _, tc := range m.ToolCalls {
					if !seen[tc.Name] {
						seen[tc.Name] = true
						names = append(names, tc.Name)
					}
				}
				out = append(out, "(assistant called: "+strings.Join(names, ", ")+")")
			}
		}
	}
	return out
}

func countMessages(lines []string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "User: ") || strings.HasPrefix(l, "Assistant: ") {
			n++
		}
	}
	return n
}

func clipText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	return cut + " […]"
}

// clipTextFront is clipText from the other end: it keeps the last limit bytes
// of s, the newest part of a text written oldest first.
func clipTextFront(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := s[len(s)-limit:]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[1:]
	}
	return "[…] " + cut
}

// resolveRule attaches a rule's body: "@rule:<address>" names any rule by its
// address (ruleByAddress) - a rule of the catalog by its path inside the rule
// folder, a rule of a subproject's .coddy/rules with the subproject in front -
// the way a bare "@name" names a mention-only one.
func (r *mentionResolver) resolveRule(name, typed string) (*acp.Resource, bool) {
	rule := ruleByAddress(r.cfg, r.cwd, r.rules, name)
	if rule == nil {
		return nil, false
	}
	return r.ruleResource(rule, typed)
}

// findMentionRule is the mention-only rule of catalog a bare "@name" names: by
// its name, or by the last segment of its name when one rule of the whole
// catalog has it and that rule is mention-only ("@deploy" for ops/deploy).
func findMentionRule(catalog []*rules.Rule, name string) *rules.Rule {
	mentionOnly := func(r *rules.Rule) bool { return r.ApplyMode == rules.ApplyMention }
	if r := ruleNamed(catalog, name, mentionOnly); r != nil {
		return r
	}
	if r := ruleByLastSegment(catalog, name, nil); r != nil && mentionOnly(r) {
		return r
	}
	return nil
}

func (r *mentionResolver) ruleResource(rule *rules.Rule, typed string) (*acp.Resource, bool) {
	// A restricted turn attaches the rules of its workspace only.
	if r.scope.Confined && !PathInWorkspace(rule.FilePath, r.cwd, r.scope.ConfineHome, r.scope.WorkspaceRoots) {
		return nil, false
	}
	res := RuleAttachment(r.cwd, r.home, rule)
	if !r.claim(mention.KindRule + "|" + res.URI) {
		return nil, false
	}
	res.Mention.Typed = typed
	return res, true
}

// RuleAttachment is the attachment that carries a rule's body in a user
// message: an explicitly mentioned rule, or one a mentioned path activated.
func RuleAttachment(cwd, home string, rule *rules.Rule) *acp.Resource {
	path := RuleAttachmentPath(cwd, home, rule)
	return &acp.Resource{
		URI:      path,
		MimeType: "text/markdown; charset=utf-8",
		Text:     strings.TrimSpace(rule.Content),
		Mention:  &acp.ResourceMention{Kind: mention.KindRule, Name: rule.CanonicalName()},
	}
}

// RuleAttachmentPath is how a rule is named in its attachment: its file,
// relative to the workspace when it lives there.
func RuleAttachmentPath(cwd, home string, rule *rules.Rule) string {
	if rule == nil {
		return ""
	}
	if loc, ok := mention.Resolve(cwd, home, rule.FilePath); ok && strings.TrimSpace(rule.FilePath) != "" {
		return loc.Display
	}
	return "rule:" + rule.CanonicalName()
}

// docLang is the language a documentation page mentioned in text is read in:
// the surface's, else the language of the prompt's own words, the mentions
// left out (a Cyrillic letter in them means Russian).
func (r *mentionResolver) docLang(text string) string {
	if r.lang != "" {
		return docs.Lang(r.lang)
	}
	return docs.LangOfText(withoutMentions(text))
}

// withoutMentions is a text with its @ mentions left out: the words the person
// wrote, whose script tells the language they write in.
func withoutMentions(text string) string {
	var words strings.Builder
	at := 0
	for _, tok := range mention.Parse(text) {
		if tok.Start >= at {
			words.WriteString(text[at:tok.Start])
		}
		at = max(at, tok.End)
	}
	if at < len(text) {
		words.WriteString(text[at:])
	}
	return words.String()
}

// promptLang is the documentation language of a prompt nobody named one for:
// the language of the words of its text blocks, mentions aside.
func promptLang(blocks []acp.ContentBlock) string {
	var b strings.Builder
	for _, block := range blocks {
		if block.Type == acp.ContentTypeText {
			b.WriteString(withoutMentions(block.Text))
			b.WriteByte(' ')
		}
	}
	return docs.LangOfText(b.String())
}

// resolveDoc attaches a page of Coddy's own documentation, or one section of
// it: "@coddy:features/mentions#completion", in lang. The documentation is
// the one built into this binary, so it is mentionable from every surface and
// every session, a subagent's task included; the address is the same in
// every language.
func (r *mentionResolver) resolveDoc(ref, typed, lang string) (*acp.Resource, bool) {
	lib, err := docs.For(lang)
	if err != nil {
		return nil, false
	}
	page, anchor, err := lib.Resolve(ref)
	if err != nil {
		return nil, false
	}
	uri := docs.LinkScheme + docs.Ref(page.Slug, anchor)
	if !r.claim(mention.KindDoc + "|" + uri) {
		return nil, false
	}
	if r.dry {
		return &acp.Resource{URI: uri, Mention: &acp.ResourceMention{Kind: mention.KindDoc, Typed: typed}}, true
	}
	rd, err := page.Read(docs.ReadOptions{Anchor: anchor, MaxChars: mentionDocChars})
	if err != nil {
		return nil, false
	}
	text, name := rd.Text, page.Title
	if rd.Heading != nil {
		name = page.Title + " > " + rd.Heading.Text
	}
	if rd.Next != 0 {
		// A reference page is longer than a question needs: the attachment
		// is its beginning, and says how the model reads the rest.
		text += fmt.Sprintf("\n\n[The page continues at line %d of %d: read the rest with the coddy_docs_read tool (page %q, offset %d) or one section of it (page \"%s#<anchor>\").", rd.Next, rd.Total, docs.Ref(page.Slug, anchor), rd.Next, page.Slug)
		if anchor == "" {
			text += " Its sections:\n" + page.Outline()
		}
		text += "]"
	}
	return &acp.Resource{
		URI:      uri,
		MimeType: "text/markdown; charset=utf-8",
		Text:     text,
		Mention:  &acp.ResourceMention{Kind: mention.KindDoc, Name: name, Typed: typed},
	}, true
}

// resolveAgent attaches the user's request to involve a subagent.
func (r *mentionResolver) resolveAgent(name, typed string) (*acp.Resource, bool) {
	if r.scope.Agents == nil {
		return nil, false
	}
	if !r.agentsLoaded {
		r.agents, r.agentsNote = r.scope.Agents()
		r.agentsLoaded = true
	}
	var agent *MentionAgent
	for i := range r.agents {
		if strings.EqualFold(r.agents[i].Name, name) {
			agent = &r.agents[i]
			break
		}
	}
	if agent == nil {
		return nil, false
	}
	if !r.claim(mention.KindAgent + "|" + agent.Name) {
		return nil, false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The user points at the subagent %q", agent.Name)
	if d := strings.TrimSpace(agent.Description); d != "" {
		fmt.Fprintf(&b, " (%s)", d)
	}
	b.WriteString(".\n")
	note := strings.TrimSpace(r.agentsNote)
	if agent.Blocked != "" {
		note = agent.Blocked
	}
	if note != "" {
		fmt.Fprintf(&b, "It cannot be spawned in this turn: %s. Do the work yourself.", note)
	} else {
		fmt.Fprintf(&b, "Hand the part of the request it is meant for to it with the spawn_agent tool (agent %q) instead of doing that part yourself.", agent.Name)
	}
	return &acp.Resource{
		URI:      "agent:" + agent.Name,
		MimeType: "text/plain; charset=utf-8",
		Text:     b.String(),
		Mention:  &acp.ResourceMention{Kind: mention.KindAgent, Name: agent.Name, Typed: typed},
	}, true
}

// PathInWorkspace reports whether p - absolute, or relative to cwd, or under
// "~" - lies inside the session's workspace and outside home (home empty keeps
// nothing out). The workspace is cwd plus every entry of additionalDirs (ACP
// additionalDirectories). Symbolic links are followed as far as they exist, so
// a link inside the workspace that points out of it does not count as inside;
// home wins over any root, so a root named under the agent's home confines
// nothing.
func PathInWorkspace(p, cwd, home string, additionalDirs []string) bool {
	p = strings.TrimSpace(p)
	if p == "" || strings.TrimSpace(cwd) == "" {
		return false
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h := mention.HomeDir(); h != "" {
			p = filepath.Join(h, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	abs := realPath(p)
	if h := strings.TrimSpace(home); h != "" && pathWithin(realPath(h), abs) {
		return false
	}
	if pathWithin(realPath(cwd), abs) {
		return true
	}
	for _, d := range additionalDirs {
		if t := strings.TrimSpace(d); t != "" && pathWithin(realPath(t), abs) {
			return true
		}
	}
	return false
}

// PathInGitDir reports whether p lies in a folder named .git, as written or
// with its links resolved: its hooks and config run commands at the next git
// command, whatever the file looks like.
func PathInGitDir(p string) bool {
	for _, form := range []string{filepath.Clean(p), realPath(p)} {
		for _, segment := range strings.Split(filepath.ToSlash(form), "/") {
			if strings.EqualFold(segment, ".git") {
				return true
			}
		}
	}
	return false
}

// TreeHoldsGitDirOrHome reports whether removing or moving the folder p would
// take a .git entry or the agent's home with it. A file, or a path that does
// not exist, holds neither.
func TreeHoldsGitDirOrHome(p, home string) bool {
	abs := realPath(p)
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return false
	}
	if h := strings.TrimSpace(home); h != "" && pathWithin(abs, realPath(h)) {
		return true
	}
	found := false
	_ = filepath.WalkDir(abs, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable folder: the removal meets it too
		}
		if strings.EqualFold(filepath.Base(path), ".git") {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// maxLinkHops bounds how many dangling links realPath follows, so a cycle ends.
const maxLinkHops = 40

// realPath resolves the symbolic links of the longest existing prefix of p. A
// link whose target does not exist yet is followed by hand: a write through it
// creates that target, so the target is where the path leads.
func realPath(p string) string {
	return realPathHops(p, 0)
}

func realPathHops(p string, hops int) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		if target, err := os.Readlink(cur); err == nil && hops < maxLinkHops {
			if !filepath.IsAbs(target) {
				target = filepath.Join(realPathHops(filepath.Dir(cur), hops+1), target)
			}
			return realPathHops(filepath.Join(target, rest), hops+1)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}
