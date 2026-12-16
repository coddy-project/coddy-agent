package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/EvilFreelancer/coddy-agent/internal/decisioncatalog"
)

func compactDecisions(raw []byte) ([]byte, error) {
	var providers map[string]struct {
		Models map[string]decisioncatalog.Metadata `json:"models"`
	}
	if err := json.Unmarshal(raw, &providers); err != nil {
		return nil, fmt.Errorf("decode models.dev v2: %w", err)
	}
	out := make(map[string]map[string]decisioncatalog.Capability)
	for provider, p := range providers {
		for id, m := range p.Models {
			capability, _ := m.Capability()
			if capability.API == "" && !capability.Only {
				continue
			}
			if out[provider] == nil {
				out[provider] = make(map[string]decisioncatalog.Capability)
			}
			out[provider][id] = capability
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("models.dev v2 returned no decision models")
	}
	fresh, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(fresh, '\n'), nil
}

func refreshDecisions(source, out string, check bool) (bool, error) {
	api, err := read(source)
	if err != nil {
		return false, err
	}
	fresh, err := compactDecisions(api)
	if err != nil {
		return false, err
	}
	current, err := os.ReadFile(out)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	switch {
	case bytes.Equal(current, fresh):
		fmt.Printf("modelsgen: %s is up to date\n", out)
		return false, nil
	case check:
		fmt.Fprintf(os.Stderr, "modelsgen: %s is behind; run make models-catalog\n", out)
	default:
		if err := os.WriteFile(out, fresh, 0o644); err != nil {
			return false, err
		}
		fmt.Printf("modelsgen: wrote %s\n", out)
	}
	return true, nil
}
