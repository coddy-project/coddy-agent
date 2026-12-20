package config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/decisioncatalog"
	"gopkg.in/yaml.v3"
)

// The models the NeuralDeep decisions endpoint serves (docs/features/decisions.md).
const (
	// DecisionsModelFRIDA is the encoder-only decisions model: a command text
	// of up to 512 tokens, roughly 20 ms per request.
	DecisionsModelFRIDA = "frida-decisions"
	// DecisionsModelClef is the generative decisions model: up to 8192 tokens
	// of command text together with the question schema, roughly 150 ms per
	// request.
	DecisionsModelClef = "clef-flash"
)

// DecisionsModels lists the accepted legacy bare model IDs.
var DecisionsModels = []string{DecisionsModelFRIDA, DecisionsModelClef}

// IsDecisionsModel reports whether model is an accepted legacy bare ID.
func IsDecisionsModel(model string) bool {
	for _, m := range DecisionsModels {
		if model == m {
			return true
		}
	}
	return false
}

// DecisionsDefaultThreshold is the probability of the unsafe option at or
// above which a command is rejected when decisions.threshold names none.
const DecisionsDefaultThreshold = 0.5

// DecisionsConfig controls the command safety check that asks a decisions
// endpoint about a shell command before it runs without a permission
// prompt (transport in internal/llm/decisions.go, the gate itself in
// internal/agent/decisions.go).
type DecisionsConfig struct {
	// Enabled turns the check on. The selected provider must be ready to serve
	// decisions before a command can pass the check.
	Enabled bool `yaml:"enable"`

	// Model is the explicit decisions model to ask. It is required when enabled.
	Model string `yaml:"model"`

	// Threshold is the probability of the unsafe option at or above which a
	// command is rejected. 0 uses the default (0.5); lower rejects more
	// aggressively, higher lets borderline commands through.
	Threshold float64 `yaml:"threshold"`
}

// Normalize trims string fields in place.
func (d *DecisionsConfig) Normalize() {
	d.Model = strings.TrimSpace(d.Model)
}

// Validate checks the selector's syntax and bounds the threshold to 0..1
// (0 uses the default). The Config validates qualified references separately.
func (d *DecisionsConfig) Validate() error {
	if d.Enabled && strings.TrimSpace(d.Model) == "" {
		return fmt.Errorf("model is required when enabled")
	}
	if strings.Contains(d.Model, "/") {
		if _, _, err := SplitModelRef(d.Model); err != nil {
			return fmt.Errorf("model %q: %w", d.Model, err)
		}
	} else if d.Model != "" && !IsDecisionsModel(d.Model) {
		return fmt.Errorf("model %q must be a configured provider/model reference", d.Model)
	}
	if d.Threshold < 0 || d.Threshold > 1 {
		return fmt.Errorf("threshold %v is outside 0..1 (0 uses the default %v)", d.Threshold, DecisionsDefaultThreshold)
	}
	return nil
}

// DecisionsModelOptions declares a manual override or cached discovery for a model.
// A nil block leaves detection automatic.
type DecisionsModelOptions struct {
	Enable   bool   `yaml:"enable" json:"enable"`
	API      string `yaml:"api,omitempty" json:"api,omitempty"`
	Only     bool   `yaml:"only,omitempty" json:"only,omitempty"`
	Detected bool   `yaml:"detected,omitempty" json:"detected,omitempty"`
}

type decisionsModelOptionsInput struct {
	Enable   *bool  `yaml:"enable" json:"enable"`
	API      string `yaml:"api" json:"api"`
	Only     bool   `yaml:"only" json:"only"`
	Detected bool   `yaml:"detected" json:"detected"`
}

func (d *DecisionsModelOptions) setDecoded(in decisionsModelOptionsInput) error {
	if in.Enable == nil {
		return fmt.Errorf("models[].decisions.enable is required when the decisions block is set")
	}
	*d = DecisionsModelOptions{Enable: *in.Enable, API: in.API, Only: in.Only, Detected: in.Detected}
	return nil
}

func (d *DecisionsModelOptions) UnmarshalYAML(node *yaml.Node) error {
	var in decisionsModelOptionsInput
	if err := node.Decode(&in); err != nil {
		return err
	}
	return d.setDecoded(in)
}

func (d *DecisionsModelOptions) UnmarshalJSON(data []byte) error {
	var in decisionsModelOptionsInput
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	return d.setDecoded(in)
}

func (d *DecisionsModelOptions) clone() *DecisionsModelOptions {
	if d == nil {
		return nil
	}
	opts := *d
	return &opts
}

// EffectiveDecisions returns stored options with catalog defaults applied, or
// nil when capability is unknown. The result never aliases the config.
func (c *Config) EffectiveDecisions(m *ModelEntry) *DecisionsModelOptions {
	if c == nil || m == nil {
		return nil
	}
	return effectiveDecisions(m, c.FindProvider(m.ProviderName()))
}

func effectiveDecisions(m *ModelEntry, p *ProviderConfig) *DecisionsModelOptions {
	api, only := catalogDecisions(m, p)
	if opts := m.Decisions.clone(); opts != nil {
		if opts.Detected {
			return opts
		}
		if opts.API == "" {
			opts.API = api
		}
		opts.Only = opts.Only || only
		return opts
	}
	if api == "" && !only {
		return nil
	}
	return &DecisionsModelOptions{Enable: api != "", API: api, Only: only}
}

func catalogDecisions(m *ModelEntry, p *ProviderConfig) (api string, only bool) {
	if p == nil || ValidateDecisionsProvider(p) != nil {
		return "", false
	}
	return decisioncatalog.Lookup(p.Type, p.APIBase, m.APIModel())
}

// DecisionsCatalogCapabilities reports the embedded catalog's capabilities for
// configured model references, without applying user overrides.
func (c *Config) DecisionsCatalogCapabilities() map[string]DecisionsModelOptions {
	var capabilities map[string]DecisionsModelOptions
	for i := range c.Models {
		m := &c.Models[i]
		api, only := catalogDecisions(m, c.FindProvider(m.ProviderName()))
		if api == "" && !only {
			continue
		}
		if capabilities == nil {
			capabilities = make(map[string]DecisionsModelOptions)
		}
		capabilities[m.Model] = DecisionsModelOptions{Enable: api != "", API: api, Only: only}
	}
	return capabilities
}

func (c *Config) decisionOnly(m *ModelEntry) bool {
	if m == nil {
		return false
	}
	return c.decisionOnlyFor(m, c.FindProvider(m.ProviderName()))
}

func (c *Config) decisionOnlyFor(m *ModelEntry, p *ProviderConfig) bool {
	opts := effectiveDecisions(m, p)
	if opts != nil {
		return opts.Only
	}
	// An unclassified qualified selection may be a classifier rather than a
	// chat model. Keep it out of chat until an explicit block marks it hybrid.
	return c.Decisions.Model != "" && m.Model == c.Decisions.Model
}

// ValidateDecisionsProvider checks whether a provider can serve decisions.
func ValidateDecisionsProvider(p *ProviderConfig) error {
	if p == nil {
		return fmt.Errorf("decisions provider is not configured")
	}
	switch p.Type {
	case "openai":
		if strings.TrimSpace(p.APIBase) == "" && p.Name != "openai" {
			return fmt.Errorf("provider %q needs an explicit api_base for decisions", p.Name)
		}
	case "opencode", "neuraldeep":
	default:
		return fmt.Errorf("unsupported provider type %q for decisions", p.Type)
	}
	return nil
}

func (c *Config) validateDecisionsModelReference() error {
	ref := c.Decisions.Model
	if !strings.Contains(ref, "/") {
		return nil
	}
	name, _, err := SplitModelRef(ref)
	if err != nil {
		return fmt.Errorf("decisions.model %q: %w", ref, err)
	}
	provider := c.FindProvider(name)
	if provider == nil {
		return fmt.Errorf("decisions.model %q: unknown provider %q", ref, name)
	}
	m := c.FindModelEntry(ref)
	if m == nil {
		return fmt.Errorf("decisions.model %q: not found in models list", ref)
	}
	if err := ValidateDecisionsProvider(provider); err != nil {
		return fmt.Errorf("decisions.model %q: %w", ref, err)
	}
	if opts := c.EffectiveDecisions(m); opts != nil && !opts.Enable {
		return fmt.Errorf("decisions.model %q: decisions are disabled on this model", ref)
	}
	return nil
}

// EffectiveThreshold returns threshold with the default applied.
func (d *DecisionsConfig) EffectiveThreshold() float64 {
	if d.Threshold <= 0 {
		return DecisionsDefaultThreshold
	}
	return d.Threshold
}
