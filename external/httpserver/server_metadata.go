//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// metadataResponse builds OpenAI-style extension metadata for the effective YAML model selector.
func metadataResponse(cfg *config.Config, yamlSel string) map[string]string {
	out := map[string]string{"model": strings.TrimSpace(yamlSel)}
	if cfg == nil {
		return out
	}
	if ent := cfg.FindChatModel(yamlSel); ent != nil {
		api := strings.TrimSpace(ent.APIModel())
		if api != "" {
			out["api_model"] = api
		}
	}
	return out
}

// profileModelForImageCheck resolves the model a profile request would use,
// without applying its metadata. The boolean is false when malformed metadata
// must be reported by applyProfileSettings instead of an image capability
// error taking precedence.
func profileModelForImageCheck(cfg *config.Config, st *session.State, raw json.RawMessage) (string, bool) {
	model := effectiveYAMLModel(cfg, st)
	if len(raw) == 0 {
		return model, true
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", false
	}
	if v, ok := m["settingsVersion"]; ok && len(v) > 0 && string(v) != "null" {
		var version uint64
		if err := json.Unmarshal(v, &version); err != nil {
			var text string
			if json.Unmarshal(v, &text) != nil {
				return "", false
			}
			parsed, err := strconv.ParseUint(strings.TrimSpace(text), 10, 64)
			if err != nil {
				return "", false
			}
			version = parsed
		}
		if version > 0 && version < st.PublishedSettingsVersion() {
			return model, true
		}
	}
	v, ok := m["model"]
	if !ok {
		return model, true
	}
	var id string
	if string(v) == "null" || json.Unmarshal(v, &id) != nil {
		return "", false
	}
	id = strings.TrimSpace(id)
	if id == "" || cfg == nil || cfg.FindChatModel(id) == nil {
		return "", false
	}
	return id, true
}

// applyProfileSettings applies what a profile request says about the
// session's settings - the mode its model field names, metadata.model,
// metadata.reasoning and metadata.toolset - through the manager's setter, so every surface
// watching the session mirrors it. Only what differs from the session is
// changed: a browser re-sends its selection with every message. Like every
// change the operator makes, it leaves no line in the transcript.
//
// metadata.settingsVersion is the version of the last settings snapshot the
// client applied. When a newer one has been published since - the model was
// switched from a console, an editor or a command - the client has not seen
// it yet, and its values would undo that change: they are ignored and the
// session's own settings stand. An empty mode leaves the mode alone.
func applyProfileSettings(ctx context.Context, mgr *session.Manager, st *session.State, sessionID, mode string, raw json.RawMessage) error {
	cfg := mgr.Cfg()
	var m map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
	}
	if v, ok := m["settingsVersion"]; ok && len(v) > 0 && string(v) != "null" {
		var version uint64
		if err := json.Unmarshal(v, &version); err != nil {
			var s string
			if json.Unmarshal(v, &s) != nil {
				return fmt.Errorf("invalid metadata.settingsVersion")
			}
			version, err = strconv.ParseUint(strings.TrimSpace(s), 10, 64)
			if err != nil {
				return fmt.Errorf("invalid metadata.settingsVersion")
			}
		}
		if version > 0 && version < st.PublishedSettingsVersion() {
			return checkProfileModel(cfg, st.SessionModelID(cfg))
		}
	}
	ch := session.SettingsChange{Source: "web"}
	if mode = strings.TrimSpace(mode); mode != "" && mode != st.GetMode() {
		ch.Mode = &mode
	}
	model := st.SessionModelID(cfg)
	if v, ok := m["model"]; ok {
		if string(v) == "null" {
			return ErrInvalidMetadataModel
		}
		var id string
		if err := json.Unmarshal(v, &id); err != nil {
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return ErrInvalidMetadataModel
		}
		if cfg == nil || cfg.FindChatModel(id) == nil {
			if name := cfg.DisabledProviderOf(id); name != "" {
				return &config.DisabledProviderError{Name: name}
			}
			return ErrUnknownMetadataModel
		}
		if id != strings.TrimSpace(st.GetSelectedModelID()) {
			ch.Model = &id
		}
		model = id
	}
	if err := checkProfileModel(cfg, model); err != nil {
		return err
	}
	// Reasoning is resolved after any model change so it validates against the new model.
	if v, ok := m["reasoning"]; ok {
		level := ""
		if string(v) != "null" {
			if err := json.Unmarshal(v, &level); err != nil {
				return err
			}
		}
		level = strings.TrimSpace(level)
		mgr.AwaitCodexReasoning(ctx, cfg, model)
		if level != "" && (cfg == nil || !reasoningLevelOffered(cfg, cfg.FindChatModel(model), level)) {
			return ErrUnknownReasoningLevel
		}
		if level != strings.TrimSpace(st.GetSelectedReasoning()) {
			ch.Reasoning = &level
		}
	}
	if v, ok := m["service_tier"]; ok {
		var tier string
		if string(v) != "null" {
			if err := json.Unmarshal(v, &tier); err != nil {
				return err
			}
		}
		if tier != st.GetSelectedServiceTier() || ch.Model != nil {
			ch.ServiceTier = &tier
		}
	}
	// A toolset picked before the chat had a session rides in with its first
	// message; the setter refuses a name the configuration does not have.
	if v, ok := m["toolset"]; ok && string(v) != "null" {
		var name string
		if err := json.Unmarshal(v, &name); err != nil {
			return err
		}
		if name = strings.TrimSpace(name); name != "" && name != st.GetSelectedToolset() {
			ch.Toolset = &name
		}
	}
	if ch.Empty() {
		return nil
	}
	_, err := mgr.ApplySessionSettings(ctx, sessionID, ch)
	return err
}

var errNoEnabledModel = errors.New("no chat model is available; set providers[].enable: true for a chat provider")

// A saved selection can fall back to another provider, unless the last one was paused.
func checkProfileModel(cfg *config.Config, model string) error {
	if model == "" && cfg.AllChatModelsDisabled() {
		return errNoEnabledModel
	}
	return nil
}

// applySessionReasoning checks a reasoning level for a PATCH before it goes
// to the setter: empty clears the session's selection, anything else must be
// a level the session's model offers ("off" included where it can).
func applySessionReasoning(cfg *config.Config, st *session.State, level string) error {
	level = strings.TrimSpace(level)
	if level == "" {
		return nil
	}
	if cfg == nil || !reasoningLevelOffered(cfg, cfg.FindChatModel(st.SessionModelID(cfg)), level) {
		return ErrUnknownReasoningLevel
	}
	return nil
}

// reasoningLevelOffered reports whether level is one of the reasoning levels
// the model entry offers, as GET /v1/models lists them for it. It is the one
// check behind metadata.reasoning on a profile turn and reasoning_effort on a
// direct completion.
func reasoningLevelOffered(cfg *config.Config, ent *config.ModelEntry, level string) bool {
	if cfg == nil || ent == nil {
		return false
	}
	for _, lv := range cfg.ReasoningChoicesFor(ent) {
		if lv == level {
			return true
		}
	}
	return false
}

// completionMetadataForbidden returns true when JSON metadata contains a model key (not allowed for direct completion).
// coerceMetadataJSON returns an error when metadata is non-empty invalid JSON.
func coerceMetadataJSON(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	if !json.Valid(raw) {
		return errors.New("metadata is not valid JSON")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		if v, ok := fields["image_generation"]; ok && string(v) != "true" && string(v) != "false" {
			return errors.New("metadata.image_generation must be a boolean")
		}
	}
	return nil
}

func imageGenerationFromHTTP(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	return string(fields["image_generation"]) == "true"
}

func nativeImageProviderError(cfg *config.Config, st *session.State, raw json.RawMessage) error {
	if !imageGenerationFromHTTP(raw) {
		return nil
	}
	return session.NativeImageGenerationError(cfg, effectiveYAMLModel(cfg, st))
}

func completionMetadataForbidden(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return false
	}
	_, ok := m["model"]
	return ok
}

// ErrInvalidMetadataModel is returned when metadata.model is present but empty or null.
var ErrInvalidMetadataModel = errors.New("invalid metadata.model")

// ErrUnknownMetadataModel is returned when metadata.model is not listed in configuration.
var ErrUnknownMetadataModel = errors.New("unknown metadata.model")

// ErrUnknownReasoningLevel is returned when metadata.reasoning is not a level supported by the model.
var ErrUnknownReasoningLevel = errors.New("unknown reasoning level for model")

func effectiveYAMLModel(cfg *config.Config, st *session.State) string {
	if cfg == nil {
		return ""
	}
	return st.EffectiveModelID(cfg)
}

// configuredModelMultimodal reports whether the selected YAML model explicitly
// opts in to image/file inputs. Missing and unknown entries fail closed.
func configuredModelMultimodal(cfg *config.Config, modelID string) bool {
	if cfg == nil {
		return false
	}
	entry := cfg.FindChatModel(modelID)
	return entry != nil && entry.Multimodal
}

// applySessionYAMLModel sets or clears the session YAML model override (persists when hooked).
func applySessionYAMLModel(cfg *config.Config, st *session.State, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		st.SetSelectedModelID("")
		return nil
	}
	if cfg == nil || cfg.FindChatModel(modelID) == nil {
		return ErrUnknownMetadataModel
	}
	st.SetSelectedModelID(modelID)
	return nil
}

// sessionPromptMetaFromHTTP maps HTTP metadata extensions to ACP session/prompt _meta.
// runPlanRefusedInAskMode reports whether the request pairs the read-only ask
// profile with a runPlanSlug. The session manager refuses that combination
// too, but only once the turn has started, when a streamed response has
// already committed 200; the handlers answer 409 up front instead.
func runPlanRefusedInAskMode(model string, raw json.RawMessage) bool {
	return model == string(session.ModeAsk) && session.RunPlanSlugFromPromptMeta(sessionPromptMetaFromHTTP(raw)) != ""
}

func sessionPromptMetaFromHTTP(raw json.RawMessage) map[string]interface{} {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil
	}
	out := make(map[string]interface{})
	if v, ok := m["runPlanSlug"]; ok {
		var slug string
		if err := json.Unmarshal(v, &slug); err == nil {
			slug = strings.TrimSpace(slug)
			if slug != "" {
				out[plans.MetaRunPlanSlug] = slug
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
