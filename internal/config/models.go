package config

import (
	"fmt"
	"strings"
)

// DefaultContextWindowTokens is the context window assumed for a model whose
// max_context_tokens is unset and whose provider does not report one in its
// model listing. The web UI falls back to the same number
// (external/ui/src/ui/App.tsx), so the context ring it draws and the automatic
// compaction trigger always measure against one window.
const DefaultContextWindowTokens = 128000

// ModelEntry is one logical model under YAML key models.
// Model must be "provider_name/api_model_id" where provider_name matches providers[].name
// and api_model_id is sent to the LLM API (may contain additional slashes).
type ModelEntry struct {
	Model        string             `yaml:"model"`
	KimiMetadata *KimiModelMetadata `yaml:"kimi_metadata,omitempty"`
	MaxTokens    int                `yaml:"max_tokens"`
	Temperature  float64            `yaml:"temperature"`
	// MaxContextTokens is the model's context window in tokens: what the
	// composer context ring, usage_update and the automatic compaction trigger
	// measure against. 0 reads the window from the provider's model listing
	// when the provider reports one, else DefaultContextWindowTokens
	// (session.Manager.ContextWindow).
	MaxContextTokens int `yaml:"max_context_tokens"`
	// Multimodal declares that this model accepts image/file inputs in addition to text.
	// When true the UI may offer file attachment for messages sent with this model,
	// and read hands it the picture in an image file instead of refusing it.
	Multimodal bool `yaml:"multimodal"`
	// ImageGeneration declares that this model may emit images natively through
	// the provider's image generation tool. When enabled, the tool is included
	// in every chat request for this model. Off by default.
	ImageGeneration bool `yaml:"image_generation"`
	// ReasoningLevels optionally overrides the reasoning levels offered for this model.
	// A nil pointer (key omitted) auto-detects the levels from the API model id (see
	// ResolvedReasoningLevels); a pointer to an empty list disables the reasoning
	// selector even for a reasoning-capable model. The pointer keeps those two apart
	// through a settings round trip: a plain slice with "omitempty" would erase the
	// explicit opt-out, and one without would write "reasoning_levels: []" for every
	// auto-detected model and silently turn detection off on the next load.
	ReasoningLevels *[]string `yaml:"reasoning_levels,omitempty"`
	// ReasoningDefault is the reasoning level pre-selected for new chats with this model.
	// Ignored when not one of the resolved levels.
	ReasoningDefault string `yaml:"reasoning_default"`
	// AllowReasoningOff exposes the off pseudo-level only when this deployment
	// supports the provider-specific request that disables reasoning.
	AllowReasoningOff bool `yaml:"allow_reasoning_off"`
	// Stream selects the transport used to talk to this model. A nil pointer (key
	// omitted) means streaming, which is the default for every backend. An explicit
	// false makes the runtime issue one blocking completion request and deliver the
	// finished answer in one piece, for servers and proxies that handle SSE badly.
	Stream *bool `yaml:"stream,omitempty"`
	// Toolset names the toolsets[] preset a session on this model is offered
	// its tools by unless the session picks another (/toolset): a
	// small-window local model that uses a dozen tools is not sent the
	// schemas of the other forty. Empty offers every tool the mode
	// would. See toolsets.go and internal/agent/toolsets.go.
	Toolset   string                 `yaml:"toolset,omitempty"`
	Responses *ResponsesModelOptions `yaml:"responses,omitempty"`
	Decisions *DecisionsModelOptions `yaml:"decisions,omitempty"`
}

// ResponsesModelOptions selects the Responses wire for an OpenAI row and
// optionally overrides each capability of the actual Responses backend.
type ResponsesModelOptions struct {
	UseAPI              bool  `yaml:"use_api,omitempty" json:"use_api,omitempty"`
	DynamicInstructions *bool `yaml:"dynamic_instructions,omitempty" json:"dynamic_instructions,omitempty"`
	LosslessReplay      *bool `yaml:"lossless_replay,omitempty" json:"lossless_replay,omitempty"`
}

func (r *ResponsesModelOptions) clone() *ResponsesModelOptions {
	if r == nil {
		return nil
	}
	return &ResponsesModelOptions{
		UseAPI:              r.UseAPI,
		DynamicInstructions: cloneBoolPtr(r.DynamicInstructions),
		LosslessReplay:      cloneBoolPtr(r.LosslessReplay),
	}
}

// KimiModelMetadata binds the catalog protocol to the selected model and provider settings.
type KimiModelMetadata struct {
	Model    string `yaml:"model" json:"model"`
	Protocol string `yaml:"protocol" json:"protocol"`
	Mode     string `yaml:"mode" json:"mode"`
	Region   string `yaml:"region" json:"region"`
}

// SplitModelRef parses model into provider name and API model id.
func SplitModelRef(model string) (providerName, apiModel string, err error) {
	s := strings.TrimSpace(model)
	if s == "" {
		return "", "", fmt.Errorf("models: model is required for each entry")
	}
	i := strings.Index(s, "/")
	if i <= 0 || i == len(s)-1 {
		return "", "", fmt.Errorf("models: model %q must use form \"provider_name/api_model_id\" (first path segment names providers[].name)", s)
	}
	return s[:i], s[i+1:], nil
}

// Normalize trims string fields in place.
func (m *ModelEntry) Normalize() {
	m.Model = strings.TrimSpace(m.Model)
	m.Toolset = strings.TrimSpace(m.Toolset)
}

// Validate checks a single model entry after Normalize (provider existence checked separately).
func (m *ModelEntry) Validate() error {
	if _, _, err := SplitModelRef(m.Model); err != nil {
		return err
	}
	if m.Decisions != nil {
		switch m.Decisions.API {
		case "", "systemone", "decisions":
		default:
			return fmt.Errorf("models[%s].decisions.api: must be systemone, decisions, or empty for automatic detection", m.Model)
		}
	}
	return nil
}

func (m *ModelEntry) validateResponsesProvider(providerType string) error {
	if m.Responses != nil && m.Responses.UseAPI && providerType != "openai" {
		return fmt.Errorf("models[%s]: responses.use_api is only supported by providers of type openai", m.Model)
	}
	return nil
}

// ProviderName returns the providers[].name segment from Model.
func (m *ModelEntry) ProviderName() string {
	p, _, _ := SplitModelRef(m.Model)
	return p
}

// APIModel returns the model string sent to the LLM API.
func (m *ModelEntry) APIModel() string {
	_, api, _ := SplitModelRef(m.Model)
	return api
}

// EffectiveStream reports whether this model is talked to over a stream.
// Only an explicit stream: false turns streaming off.
func (m *ModelEntry) EffectiveStream() bool {
	if m == nil || m.Stream == nil {
		return true
	}
	return *m.Stream
}
