package extensions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ViewsManifest struct {
	Entry           string           `json:"entry,omitempty"`
	Surfaces        []string         `json:"surfaces,omitempty"`
	Panels          []Panel          `json:"panels,omitempty"`
	Recommendations []Recommendation `json:"recommendations,omitempty"`
	Renderers       []ViewHandler    `json:"renderers,omitempty"`
}

type ViewTarget struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Surfaces []string `json:"surfaces,omitempty"`
	Defaults []string `json:"default_surfaces,omitempty"`
	Required []string `json:"required_features,omitempty"`
}

type Panel struct {
	ViewTarget
	Command   string      `json:"command,omitempty"`
	Placement string      `json:"placement"`
	Fallback  string      `json:"fallback,omitempty"`
	Events    []string    `json:"events,omitempty"`
	Renderer  ViewHandler `json:"renderer"`
}

type ViewHandler struct {
	Kind     string   `json:"kind"`
	Handler  string   `json:"handler"`
	Entry    string   `json:"entry,omitempty"`
	Uses     []string `json:"uses,omitempty"`
	Surfaces []string `json:"surfaces,omitempty"`
}

type Recommendation struct {
	ViewTarget
	Description string `json:"description"`
	When        struct {
		Event      string `json:"event"`
		HasChanges *bool  `json:"hasChanges,omitempty"`
		Outcome    string `json:"outcome,omitempty"`
	} `json:"when"`
	Predicate *ViewHandler `json:"predicate,omitempty"`
	Action    struct {
		Type    string `json:"type"`
		Target  string `json:"target"`
		Command string `json:"command"`
		Label   string `json:"label"`
	} `json:"action"`
	Cooldown int `json:"cooldown_seconds,omitempty"`
}

var viewScopes = []string{"views.render", "views.commands", "views.recommend", "views.draft", "changes.read", "usage.read", "agents.read", "activity.read"}

func init() {
	for _, s := range viewScopes {
		knownScopes[s] = true
	}
}

func validSubset(list, parent []string) bool {
	if list == nil {
		return true
	}
	if len(list) == 0 {
		return false
	}
	for i, s := range list {
		if !slices.Contains(parent, s) || slices.Contains(list[:i], s) {
			return false
		}
	}
	return true
}

func validateV5(b *bundle) error {
	m := &b.entry.Manifest
	v := m.Views
	bad := func(reason string) error { return fmt.Errorf("%w: views: %s", ErrInvalid, reason) }
	has := func(s string) bool { return slices.Contains(m.Permissions, s) }
	if m.API < 5 {
		if v != nil || slices.ContainsFunc(viewScopes, has) {
			return bad("requires api 5")
		}
		return nil
	}
	if v == nil {
		return nil
	}
	js := func(path string) bool {
		return validPath(path) && strings.HasSuffix(path, ".js") && len(b.files[path]) > 0 && len(b.files[path]) <= 256<<10
	}
	if v.Entry != "" && !js(v.Entry) {
		return bad("missing or oversized JavaScript entry")
	}
	if !validSubset(v.Surfaces, []string{"web", "cli"}) {
		return bad("invalid surfaces")
	}
	if v.Surfaces == nil {
		v.Surfaces = []string{"web", "cli"}
	}
	if len(v.Panels)+len(v.Recommendations) == 0 || len(v.Panels)+len(v.Recommendations) > 32 || len(v.Renderers) > 32 {
		return bad("expected 1-32 contributions and at most 32 renderers")
	}
	ids, commands, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	target := func(t *ViewTarget) bool {
		if !validID(t.ID) || ids[t.ID] || strings.TrimSpace(t.Title) == "" || utf8.RuneCountInString(t.Title) > 128 || strings.ContainsFunc(t.Title, controlChar) || !validSubset(t.Surfaces, v.Surfaces) {
			return false
		}
		ids[t.ID] = true
		if t.Surfaces == nil {
			t.Surfaces = v.Surfaces
		}
		if t.Defaults == nil {
			t.Defaults = t.Surfaces
		}
		return validSubset(t.Defaults, t.Surfaces)
	}
	handler := func(h ViewHandler, predicate bool) bool {
		if !handlerName.MatchString(h.Handler) || !validSubset(h.Surfaces, v.Surfaces) || predicate && len(h.Uses) > 0 {
			return false
		}
		for _, u := range h.Uses {
			if !has(u) {
				return false
			}
		}
		switch h.Kind {
		case "wasm":
			return m.Backend.Entry != "" && h.Entry == ""
		case "js":
			if predicate {
				return js(h.Entry)
			}
			return h.Entry == "" && v.Entry != ""
		}
		return false
	}
	for _, r := range v.Renderers {
		if r.Kind != "wasm" || !handler(r, false) || names[r.Handler] {
			return bad("invalid nested renderer")
		}
		names[r.Handler] = true
	}
	for i := range v.Panels {
		p := &v.Panels[i]
		if !target(&p.ViewTarget) || !has("views.render") || !handler(p.Renderer, false) || p.Renderer.Surfaces != nil && !validSubset(p.Surfaces, p.Renderer.Surfaces) {
			return bad("invalid panel, renderer or permissions")
		}
		if p.Command != "" {
			if !has("views.commands") || !validID(p.Command) || commands[p.Command] {
				return bad("invalid or duplicate command")
			}
			commands[p.Command] = true
		}
		switch p.Placement {
		case "left", "right", "abovePrompt", "belowPrompt", "spinner", "footer", "chat.after", "afterTurn", "overlay":
		default:
			return bad("invalid placement")
		}
		if p.Fallback != "" && p.Fallback != "overlay" && p.Fallback != "inline" {
			return bad("invalid fallback")
		}
		uses := func(scope string) bool { return slices.Contains(p.Renderer.Uses, scope) }
		for _, e := range p.Events {
			switch e {
			case "history.gap", "turn.started", "turn.completed", "turn.failed", "turn.cancelled", "session.start":
			case "file.editApplied":
				if !uses("changes.read") {
					return bad("need changes.read")
				}
			case "usage.changed":
				if !uses("usage.read") {
					return bad("need usage.read")
				}
			case "tool.started", "tool.completed", "tool.failed", "tool.cancelled", "permission.requested", "permission.resolved":
				if !uses("activity.read") {
					return bad("need activity.read")
				}
			case "agent.spawned", "agent.completed", "agent.failed":
				if !uses("agents.read") {
					return bad("need agents.read")
				}
			default:
				return bad("unknown event " + e)
			}
		}
	}
	for i := range v.Recommendations {
		r := &v.Recommendations[i]
		a := &r.Action
		if !target(&r.ViewTarget) || !has("views.recommend") || r.When.Event != "turn.completed" || r.When.Outcome != "" && r.When.Outcome != "completed" || r.Cooldown < 0 || r.Cooldown > 31536000 || utf8.RuneCountInString(r.Description) > 512 || strings.ContainsFunc(r.Description, controlChar) {
			return bad("invalid recommendation")
		}
		if a.Label == "" {
			a.Label = a.Command
		}
		if (a.Type != "run" && a.Type != "installAndRun") || !validID(a.Target) || !validID(a.Command) || a.Label == "" || utf8.RuneCountInString(a.Label) > 80 || strings.ContainsFunc(a.Label, controlChar) {
			return bad("invalid recommendation action")
		}
		if r.Predicate != nil && (!handler(*r.Predicate, true) || r.Predicate.Surfaces != nil) {
			return bad("invalid predicate")
		}
		if r.When.HasChanges != nil && !has("changes.read") {
			return bad("need changes.read")
		}
	}
	return nil
}

func controlChar(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }

// ValidateArchive checks the same archive as Install without creating a store.
func ValidateArchive(data []byte) (Entry, error) {
	b, err := parse(data)
	if err != nil {
		return Entry{}, err
	}
	return b.entry, nil
}

type ViewPreferences map[string]bool

func (p ViewPreferences) Visible(owner string, t ViewTarget, surface string) bool {
	if !slices.Contains(t.Surfaces, surface) {
		return false
	}
	if v, ok := p[owner+"/"+t.ID+"/"+surface]; ok {
		return v
	}
	return slices.Contains(t.Defaults, surface)
}

const viewFile = ".view-preferences"

func readPreferences(root *os.Root) (ViewPreferences, error) {
	p := ViewPreferences{}
	b, err := root.ReadFile(viewFile)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &p); err != nil || p == nil {
		return nil, ErrInvalid
	}
	return p, nil
}
func (s *Store) ViewPreferences() (ViewPreferences, error) {
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ViewPreferences{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return readPreferences(root)
}
func (s *Store) SetViewPreference(id, sha, contribution, surface string, value *bool) error {
	return s.withRoot(func(root *os.Root) error {
		e, err := s.readEnabled(root, id, sha)
		if err != nil {
			return err
		}
		if e.Views == nil {
			return ErrInvalid
		}
		valid := false
		for _, p := range e.Views.Panels {
			valid = valid || p.ID == contribution && slices.Contains(p.Surfaces, surface)
		}
		for _, r := range e.Views.Recommendations {
			valid = valid || r.ID == contribution && slices.Contains(r.Surfaces, surface)
		}
		if !valid {
			return ErrInvalid
		}
		prefs, err := readPreferences(root)
		if err != nil {
			return err
		}
		key := id + "/" + contribution + "/" + surface
		if value == nil {
			delete(prefs, key)
		} else {
			prefs[key] = *value
		}
		data, err := json.Marshal(prefs)
		if err != nil {
			return err
		}
		const tmp = viewFile + ".tmp"
		_ = root.Remove(tmp)
		f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer func() { _ = root.Remove(tmp) }()
		_, err = f.Write(data)
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		return root.Rename(tmp, viewFile)
	})
}
