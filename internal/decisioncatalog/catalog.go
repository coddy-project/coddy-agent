// Package decisioncatalog identifies decision capabilities without choosing
// where to send requests. Its embedded snapshot contains no endpoint URLs.
package decisioncatalog

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
)

const (
	SourceURL = "https://models.dev/experimental/v2.0/api.json"
	Path      = "internal/decisioncatalog/decisions.json"
)

//go:embed decisions.json
var snapshot []byte

var catalog = sync.OnceValue(func() map[string]map[string]Capability {
	var rows map[string]map[string]Capability
	if err := json.Unmarshal(snapshot, &rows); err != nil {
		panic("decision catalog: " + err.Error())
	}
	return rows
})

// Lookup returns the supported decision API and whether the model is
// decision-only. An unknown or unsupported protocol is returned as "".
// A custom base never inherits capabilities from the provider's default base.
func Lookup(providerType, apiBase, modelID string) (api string, only bool) {
	provider := catalogProvider(providerType, apiBase)
	if provider == "neuraldeep" {
		switch modelID {
		case "frida-decisions", "clef-flash":
			return "systemone", true
		}
	}
	m := catalog()[provider][modelID]
	return m.API, m.Only
}

func catalogProvider(providerType, apiBase string) string {
	base := strings.TrimSpace(apiBase)
	if base == "" {
		if providerType == "opencode" {
			return "opencode-go"
		}
		return providerType
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(base, "#") {
		return ""
	}
	base = strings.ToLower(u.Host) + strings.TrimRight(u.EscapedPath(), "/")
	provider := knownBases[base]
	if providerType == "openai" || providerType == provider || providerType == "opencode" && provider == "opencode-go" {
		return provider
	}
	return ""
}

// API bases are reviewed here, never read from models.dev or a live listing.
// These identities authorize reading model metadata only, not routing traffic.
var knownBases = map[string]string{
	"api.openai.com/v1":                                       "openai",
	"api.neuraldeep.ru/v1":                                    "neuraldeep",
	"api.neuraldeep.tech/v1":                                  "neuraldeep",
	"opencode.ai/inference/go/v1":                             "opencode-go",
	"opencode.ai/inference/go/systemone/v1":                   "opencode-go",
	"opencode.ai/go/v1":                                       "opencode-go",
	"opencode.ai/inference/v1":                                "opencode",
	"opencode.ai/inference/systemone/v1":                      "opencode",
	"opencode.ai/zen/v1":                                      "opencode",
	"openrouter.ai/api/v1":                                    "openrouter",
	"ai-gateway.vercel.sh/v1":                                 "vercel",
	"api.typesafe.ai/v1":                                      "typesafe",
	"api.melious.ai/v1":                                       "melious",
	"api.decisionmodels.io/v1":                                "decisionmodels",
	"api.subq.ai/v1":                                          "subq",
	"api.inceptionlabs.ai/v1":                                 "inception",
	"api.morphllm.com/v1":                                     "morph",
	"api.deepinfra.com/v1":                                    "deepinfra",
	"api.deepinfra.com/v1/openai":                             "deepinfra",
	"api.butlercompute.com/v1":                                "butler",
	"meragpt.com/v1":                                          "meragpt",
	"api.concentrate.ai/v1":                                   "concentrate",
	"api.sarvam.ai/v2":                                        "sarvam",
	"api.greenpt.ai/v1":                                       "greenpt",
	"inference.baseten.co/v1":                                 "baseten",
	"api.perplexity.ai/v1":                                    "perplexity-agent",
	"cloud-api.near.ai/v1":                                    "nearai",
	"api.turion.ai/v1":                                        "turion",
	"api.vivgrid.com/v1":                                      "vivgrid",
	"ollama.com/v1":                                           "ollama-cloud",
	"inference.tinfoil.sh/v1":                                 "tinfoil",
	"api.fireworks.ai/inference/v1":                           "fireworks-ai",
	"inference.do-ai.run/v1":                                  "digitalocean",
	"inference.phala.com/v1":                                  "phala",
	"api.tokenrouter.com/v1":                                  "tokenrouter",
	"developer.amd.com.cn/radeon/api/v1":                      "amd",
	"ap-southeast-1.maas.qwencloudapi.com/compatible-mode/v1": "alibaba",
	"cn-beijing.maas.qwencloudapi.com/compatible-mode/v1":     "alibaba-cn",
	"token-plan.maas.qwencloudapi.com/compatible-mode/v1":     "alibaba-token-plan",
	"token-plan.maas.qianwenaiapi.com/compatible-mode/v1":     "alibaba-token-plan-cn",
}
