package decisioncatalog

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Capability is the portable subset of a model's decision metadata.
type Capability struct {
	API  string `json:"api,omitempty"`
	Only bool   `json:"only,omitempty"`
}

// Metadata reads the fields shared by models.dev v2 and live model listings.
// Malformed optional fields must not make the models themselves unlistable.
type Metadata struct {
	API            json.RawMessage `json:"api,omitempty"`
	RecommendedAPI json.RawMessage `json:"recommended_api,omitempty"`
	Type           json.RawMessage `json:"type,omitempty"`
	Modalities     json.RawMessage `json:"modalities,omitempty"`
	Architecture   json.RawMessage `json:"architecture,omitempty"`
}

// Capability reports the advertised protocol and decision-only status. The
// second result distinguishes a known classification, including hybrids,
// from rows that provide no evidence about the model's output.
func (m Metadata) Capability() (Capability, bool) {
	var routes map[string]json.RawMessage
	_ = json.Unmarshal(m.API, &routes)
	var api string
	for _, name := range []string{stringField(m.RecommendedAPI), "systemone", "decisions"} {
		if (name == "systemone" || name == "decisions") && advertised(routes[name]) {
			api = name
			break
		}
	}
	decision, text := outputKinds(m.outputs())
	kind := stringField(m.Type)
	switch {
	case kind == "chat" || advertised(routes["chat-completions"]) || advertised(routes["responses"]) || advertised(routes["messages"]), decision && text:
		return Capability{API: api}, true
	case isDecision(kind), decision:
		return Capability{API: api, Only: true}, true
	default:
		return Capability{API: api}, false
	}
}

// HasDecisionOutput reports explicit decision output even on a hybrid model.
func (m Metadata) HasDecisionOutput() bool {
	decision, _ := outputKinds(m.outputs())
	return decision
}

// HasSystemOneOutput recognizes the llama.cpp discovery contract: the
// architecture's decisions output is served by /v1/systemone. Unlike the
// generic modalities field, the architecture signal is also published by
// llama.cpp's router while models are unloaded.
func (m Metadata) HasSystemOneOutput() bool {
	decision, _ := outputKinds(architectureOutputs(m.Architecture))
	return decision
}

func (m Metadata) outputs() []string {
	var modalities struct {
		Output []string `json:"output"`
	}
	_ = json.Unmarshal(m.Modalities, &modalities)
	return append(modalities.Output, architectureOutputs(m.Architecture)...)
}

func architectureOutputs(raw json.RawMessage) []string {
	var architecture struct {
		Output []string `json:"output_modalities"`
	}
	_ = json.Unmarshal(raw, &architecture)
	return architecture.Output
}

func outputKinds(outputs []string) (decision, text bool) {
	for _, output := range outputs {
		decision = decision || isDecision(output)
		text = text || output == "text"
	}
	return decision, text
}

func stringField(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return strings.ToLower(strings.TrimSpace(s))
}

func isDecision(s string) bool { return s == "decision" || s == "decisions" }

func advertised(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) != 0 && (raw[0] == '{' || bytes.Equal(raw, []byte("true")))
}

// ModalitiesInfo returns image input, image output and text output when advertised.
func (m Metadata) ModalitiesInfo() (imageInput, imageOutput, textOutput *bool) {
	read := func(raw json.RawMessage, key string) []string {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			return nil
		}
		var values []string
		if json.Unmarshal(fields[key], &values) != nil {
			return nil
		}
		return values
	}
	contains := func(values []string, name string) *bool {
		if values == nil {
			return nil
		}
		found := false
		for _, value := range values {
			value = strings.ToLower(strings.TrimSpace(value))
			if value == name || name == "image" && strings.HasPrefix(value, "image/") && len(value) > len("image/") {
				found = true
			}
		}
		return &found
	}
	inputs := read(m.Modalities, "input")
	if inputs == nil {
		inputs = read(m.Architecture, "input_modalities")
	}
	outputs := read(m.Modalities, "output")
	if outputs == nil {
		outputs = read(m.Architecture, "output_modalities")
	}
	imageInput, imageOutput, textOutput = contains(inputs, "image"), contains(outputs, "image"), contains(outputs, "text")
	if textOutput == nil {
		kind := stringField(m.Type)
		if isDecision(kind) {
			v := false
			textOutput = &v
		} else if kind == "chat" {
			v := true
			textOutput = &v
		} else if capability, known := m.Capability(); known && !capability.Only {
			v := true
			textOutput = &v
		}
	}
	return
}
