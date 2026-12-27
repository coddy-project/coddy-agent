package extensionviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
	"golang.org/x/mod/semver"
)

// Host belongs to one interactive client. Its owner serializes Step and Close.
type Host struct {
	key                      feedKey
	surface, cwd             string
	f                        *feed
	read                     bool
	mounts                   map[string]*mount
	sequence, revision, turn uint64
	incomplete               bool
	changes, uiFiles         int
	offer                    *Frame
	offerDigest              string
	tested                   map[string]time.Time
	sources                  []string
}
type mount struct {
	g                    guest
	panel                extensions.Panel
	nested               map[string]*guest
	frame                Frame
	actions              map[Action]*guest
	width, height, start int
	files                []string
	dir                  string
	kv, preview          string
}

func New(home, session, cwd, surface string) *Host {
	k := feedKey{home, session}
	h := &Host{key: k, incomplete: true, cwd: cwd, surface: surface, mounts: map[string]*mount{}, tested: map[string]time.Time{}, sources: []string{}}
	h.f = watch(k)
	h.f.mu.Lock()
	h.sequence = h.f.sequence
	h.f.mu.Unlock()
	return h
}
func (h *Host) CaptureSources(sources []string) { h.sources = sources }
func (h *Host) Close() {
	if h.f == nil {
		return
	}
	for _, m := range h.mounts {
		m.g.close()
	}
	h.setReader(false)
	unwatch(h.key)
	h.f = nil
}
func (h *Host) setReader(on bool) {
	if h.read == on {
		return
	}
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	if on {
		h.f.readers++
	} else {
		h.f.readers--
		if h.f.readers == 0 {
			for i := range h.f.history {
				h.f.history[i].patch = ""
			}
			h.f.bytes = 0
		}
	}
	h.read = on
}
func (h *Host) next() uint64 { h.revision++; return h.revision }
func (h *Host) Step(ctx context.Context, width, height int, in *Input) ([]Frame, error) {
	if h.f == nil {
		return nil, errors.New("view host closed")
	}
	width = min(max(10, width), 300)
	height = min(max(1, height), 48)
	store := extensions.NewStore(h.key.home)
	entries, err := store.ViewEntries()
	if err != nil {
		return nil, err
	}
	prefs, err := store.ViewPreferences()
	if err != nil {
		return nil, err
	}
	if in != nil {
		in.Handled = false
	}
	events := h.f.since(h.sequence)
	// Detect eviction before filtering by panel subscriptions. A client
	// joining a live session may also have missed the start of its first turn.
	gap := false
	if len(events) > 0 {
		first := events[0]
		gap = first.Sequence != h.sequence+1 || (h.sequence == 0 && first.Type != "turn.started")
	}
	for _, e := range events {
		if e.Turn != h.turn || e.Type == "turn.started" {
			h.turn = e.Turn
			h.changes, h.uiFiles = 0, 0
			h.offer = nil
			h.incomplete = e.Type != "turn.started"
		}
		if e.Sequence != h.sequence+1 && e.Type != "turn.started" {
			h.incomplete = true
		}
		h.sequence = e.Sequence
		if e.Type == "file.editApplied" {
			h.changes++
			switch strings.ToLower(filepath.Ext(e.path)) {
			case ".tsx", ".html", ".css", ".scss", ".vue", ".jsx", ".svelte":
				h.uiFiles++
			}
		}
	}
	if in != nil && h.offer != nil && in.Key == h.offer.Key && in.Revision == h.offer.Revision && in.ID == "dismiss" {
		h.offer = nil
		in.Handled = true
	}
	if gap {
		first := events[0]
		events = append([]Event{{Type: "history.gap", Sequence: first.Sequence - 1, Turn: first.Turn, Time: first.Time, Data: map[string]any{}}}, events...)
	}
	frames := []Frame{}
	visible := map[string]bool{}
	reader := false
	for _, entry := range entries {
		if !entry.Enabled || entry.Views == nil || !compatible(entry) {
			continue
		}
		for _, p := range entry.Views.Panels {
			if !prefs.Visible(entry.ID, p.ViewTarget, h.surface) || !supported(p.Required) || len(frames) >= 32 {
				continue
			}
			key := entry.ID + "/" + p.ID
			visible[key] = true
			m := h.mounts[key]
			retry := m != nil && m.frame.Error != "" && in != nil && in.Key == key && in.Revision == m.frame.Revision && in.ID == "$retry"
			if retry {
				in.Handled = true
			}
			if m != nil && (m.g.entry.SHA256 != entry.SHA256 || retry) {
				m.g.close()
				m = nil
			}
			if m == nil {
				m = &mount{g: guest{home: h.key.home, entry: entry, h: p.Renderer}, nested: map[string]*guest{}, panel: p, frame: Frame{Key: key, Title: p.Title, Command: p.Command, Placement: p.Placement}}
				h.mounts[key] = m
			}
			reader = reader || m.canReadEdits() && m.frame.Error == ""
			w := width
			if h.surface == "cli" && width >= 100 && (p.Placement == "left" || p.Placement == "right") {
				w = min(width/3, 48)
			}
			if m.frame.Error == "" {
				if err := m.update(ctx, h, w, height, w != width, events, in); err != nil {
					m.g.close()
					m.frame.View = nil
					m.actions = nil
					m.frame.Error = safeText(err.Error(), 180)
					m.frame.Revision = h.next()
				}
			}
			if store.CheckEnabled(entry.ID, entry.SHA256) != nil {
				return nil, extensions.ErrUnavailable
			}
			frames = append(frames, m.frame)
		}
	}
	// Validate commands against the final mounted frames, including panels
	// owned by packages that sort after the recommendation's owner.
	completed := slices.ContainsFunc(events, func(e Event) bool { return e.Type == "turn.completed" && e.Turn == h.turn })
	keep := false
	for _, entry := range entries {
		if !entry.Enabled || entry.Views == nil || !compatible(entry) {
			continue
		}
		for _, r := range entry.Views.Recommendations {
			if !prefs.Visible(entry.ID, r.ViewTarget, h.surface) || !supported(r.Required) {
				continue
			}
			key := entry.ID + "/" + r.ID
			if h.offer != nil {
				if h.offer.Key == key && h.offerDigest == entry.SHA256 && h.actionAvailable(r, frames, entries, prefs, true) {
					keep = true
				}
				continue
			}
			if !completed || h.incomplete || time.Since(h.tested[key]) < time.Duration(r.Cooldown)*time.Second {
				continue
			}
			if h.actionAvailable(r, frames, entries, prefs, false) && h.recommend(ctx, entry, r, entries) && store.CheckEnabled(entry.ID, entry.SHA256) == nil {
				h.offerDigest = entry.SHA256
				h.tested[key] = time.Now()
				h.offer = &Frame{Key: key, Title: r.Title, Placement: "afterTurn", Revision: h.next(), Offer: &r}
				keep = true
			}
		}
	}
	for k, m := range h.mounts {
		if !visible[k] {
			m.g.close()
			delete(h.mounts, k)
		}
	}
	h.setReader(reader)
	if h.offer != nil {
		if keep {
			frames = append(frames, *h.offer)
		} else {
			h.offer = nil
		}
	}
	return frames, nil
}
func compatible(e extensions.Entry) bool {
	if !supported(e.RequiredFeatures) {
		return false
	}
	for _, term := range strings.Fields(e.Engines.Coddy) {
		actual := "v" + strings.TrimPrefix(version.Get(), "v")
		want := strings.TrimLeft(term, "<>=")
		op := strings.TrimSuffix(term, want)
		want = "v" + strings.TrimPrefix(want, "v")
		if !semver.IsValid(actual) || !semver.IsValid(want) {
			return false
		}
		cmp := semver.Compare(actual, want)
		switch op {
		case "", "=":
			if cmp != 0 {
				return false
			}
		case "<":
			if cmp >= 0 {
				return false
			}
		case "<=":
			if cmp > 0 {
				return false
			}
		case ">":
			if cmp <= 0 {
				return false
			}
		case ">=":
			if cmp < 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func supported(features []string) bool {
	for _, s := range features {
		switch s {
		case "ui.slots.v1", "api.methods.v1", "api.namespaces.v1", "views.wasm.v1", "views.draw.v1", "views.virtuallist.v1", "views.virtualList.v1", "changes.steps.v1":
		default:
			return false
		}
	}
	return true
}
func safeText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return ' '
		}
		return r
	}, s)
	return string([]rune(s)[:min(limit, utf8.RuneCountInString(s))])
}
func (h *Host) actionAvailable(r extensions.Recommendation, frames []Frame, entries []extensions.Entry, prefs extensions.ViewPreferences, pending bool) bool {
	a := r.Action
	capture := a.Target == "capture" && a.Command == "record"
	if capture && (h.surface != "web" || !slices.Contains(h.sources, "browser")) {
		return false
	}
	for _, entry := range entries {
		if entry.ID != a.Target {
			continue
		}
		if !entry.Enabled {
			// An install card must survive the disabled, awaiting-approval phase.
			return pending && a.Type == "installAndRun"
		}
		if entry.Views == nil || !compatible(entry) {
			return false
		}
		if capture {
			return slices.ContainsFunc(entry.Views.Recommendations, func(t extensions.Recommendation) bool {
				return t.ID == "record-demo" && t.Action.Type == "run" && t.Action.Target == entry.ID && t.Action.Command == "record" && supported(t.Required) && prefs.Visible(entry.ID, t.ViewTarget, h.surface)
			})
		}
		return slices.ContainsFunc(frames, func(f Frame) bool {
			return strings.HasPrefix(f.Key, entry.ID+"/") && f.Command == a.Command && f.Error == "" && f.View != nil
		})
	}
	return a.Type == "installAndRun"
}

func (h *Host) recommend(ctx context.Context, e extensions.Entry, r extensions.Recommendation, entries []extensions.Entry) bool {
	if r.When.Outcome != "" && r.When.Outcome != "completed" {
		return false
	}
	state := "absent"
	for _, target := range entries {
		if target.ID == r.Action.Target {
			state = "blocked"
			if target.Enabled && compatible(target) {
				state = "enabled"
			}
		}
	}
	if state == "blocked" || state == "absent" && r.Action.Type == "run" {
		return false
	}
	facts := map[string]any{"surface": h.surface, "outcome": "completed", "event": "turn.completed", "targetState": state, "captureSources": h.sources}
	if slices.Contains(e.Permissions, "changes.read") {
		facts["changes"] = map[string]int{"files": h.changes, "uiFiles": h.uiFiles}
		if r.When.HasChanges != nil && *r.When.HasChanges != (h.changes > 0) {
			return false
		}
	}
	if r.Predicate == nil {
		return true
	}
	g := guest{home: h.key.home, entry: e, h: *r.Predicate}
	defer g.close()
	result, err := g.invoke(ctx, "recommendation.test", map[string]any{"facts": facts})
	return err == nil && result.Show != nil && *result.Show
}
func (m *mount) canReadEdits() bool {
	return slices.Contains(m.panel.Events, "file.editApplied") && slices.Contains(m.g.h.Uses, "workspace.read") && slices.Contains(m.g.h.Uses, "changes.read")
}
func (m *mount) update(ctx context.Context, h *Host, w, height int, sidebar bool, events []Event, in *Input) error {
	g := &m.g
	first := m.frame.View == nil
	dirty := first || w != m.width || height != m.height
	m.width, m.height = w, height
	b := builder{ctx: ctx, m: m, surface: h.surface, width: w, height: height, budget: 2048, actions: map[Action]*guest{}}
	if first {
		if h.cwd == "" && (slices.Contains(g.h.Uses, "kv") || slices.Contains(g.h.Uses, "workspace.read")) {
			return errors.New("local session required")
		}
		if _, err := g.invoke(ctx, "view.init", b.payload(g)); err != nil {
			return err
		}
		if slices.Contains(m.panel.Events, "session.start") {
			p := b.payload(g)
			p["event"] = Event{Type: "session.start", Data: map[string]any{}}
			if _, err := g.invoke(ctx, "view.event", p); err != nil {
				return err
			}
		}
		events = nil
		// Newly mounted panels have no state for events already consumed.
		if h.sequence > 0 && slices.Contains(m.panel.Events, "history.gap") {
			events = []Event{{Type: "history.gap", Sequence: h.sequence, Turn: h.turn, Time: time.Now().UnixMilli(), Data: map[string]any{}}}
		}
	}
	if h.cwd != "" && slices.Contains(g.h.Uses, "kv") {
		data, err := (&extensions.LocalHost{Home: h.key.home}).Call(ctx, extensions.HostRequest{Extension: g.entry.ID, SessionID: h.key.session, Operation: "kv.get", Data: json.RawMessage(`{"scope":"session","key":"view","versioned":true}`)})
		if err != nil {
			return err
		}
		if string(data) != m.kv {
			dirty = true
			m.kv = string(data)
			// The input refers to the rendered storage snapshot.
			in = nil
		}
	}
	if in != nil && in.Key == m.frame.Key && in.Revision == m.frame.Revision {
		dirty = true
		if in.ID == "$scroll" {
			if h.surface == "cli" && in.Start < m.start {
				b.pageEnd = m.start
			}
			m.start = min(max(0, in.Start), 10000000)
			in.Handled = true
		} else if target := m.actions[in.Action]; target != nil && len(in.Value) <= 4096 && clean(in.Value) {
			p := b.payload(target)
			p["input"] = in
			previous := target.state
			result, err := target.invoke(ctx, "view.input", p)
			if err != nil {
				return err
			}
			in.Handled = true
			m.frame.Warning = ""
			canBrowse := slices.Contains(target.h.Uses, "workspace.read") && slices.Contains(g.h.Uses, "workspace.read") && h.cwd != ""
			if result.Directory != nil && canBrowse {
				files, err := directory(h.cwd, *result.Directory)
				if err != nil {
					target.state = previous
					m.frame.Warning = safeText(err.Error(), 180)
				} else {
					m.dir = *result.Directory
					m.start = 0
					m.files = files
					m.preview = ""
				}
			} else if result.Preview && canBrowse && slices.Contains(m.files, in.RowKey) {
				m.preview = previewFile(h.cwd, m.dir, in.RowKey)
			}
		}
	}
	for _, e := range events {
		if !slices.Contains(m.panel.Events, e.Type) {
			continue
		}
		if e.Type == "file.editApplied" && m.canReadEdits() {
			e.Data = map[string]any{"path": e.path, "patch": e.patch}
		}
		p := b.payload(g)
		p["event"] = e
		if _, err := g.invoke(ctx, "view.event", p); err != nil {
			return err
		}
		dirty = true
	}
	if !dirty {
		return nil
	}
	if slices.Contains(g.h.Uses, "workspace.read") && h.cwd != "" && m.files == nil {
		files, err := directory(h.cwd, m.dir)
		if err != nil {
			return err
		}
		m.files = files
	}
	p := b.payload(g)
	result, err := g.invoke(ctx, "view.render", p)
	if err != nil {
		return err
	}
	if result.View == nil {
		return fmt.Errorf("%s returned no view", g.h.Handler)
	}
	b.root = result.View
	b.lineLimit = InlineLines
	if sidebar {
		b.lineLimit = SidebarLines
	}
	if m.panel.Command != "" && m.panel.Placement != "abovePrompt" {
		b.lineLimit--
	}
	if m.frame.Warning != "" {
		b.lineLimit--
	}
	if err = b.walk(result.View, 0, "", g); err != nil {
		return err
	}
	m.actions = b.actions
	m.frame.View = result.View
	m.frame.Revision = h.next()
	return nil
}

// A guest may request a preview only for a currently displayed file.
func previewFile(cwd, dir, row string) string {
	const missing = "Preview unavailable"
	if strings.HasSuffix(row, "/") || filepath.Base(row) != row {
		return missing
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return missing
	}
	defer func() { _ = root.Close() }()
	path := filepath.Join(dir, row)
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return missing
	}
	f, err := root.Open(path)
	if err != nil {
		return missing
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return missing
	}
	s := string(data)
	if strings.ContainsRune(s, 0) {
		return missing
	}
	if len(data) == 4096 {
		for len(s) > 4092 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	if !utf8.ValidString(s) {
		return missing
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return ' '
		}
		return r
	}, s)
}
func directory(cwd, dir string) ([]string, error) {
	if dir == "" {
		dir = "."
	}
	if !filepath.IsLocal(dir) {
		return nil, errors.New("invalid folder")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	st, err := root.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, errors.New("folder unavailable")
	}
	file, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	list, err := file.ReadDir(1000)
	if err != nil && len(list) == 0 && err != io.EOF {
		return nil, err
	}
	out := []string{}
	for _, e := range list {
		n := e.Name()
		if !name(n) || strings.HasPrefix(n, ".") || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}
