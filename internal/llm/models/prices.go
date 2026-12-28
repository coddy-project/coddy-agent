package models

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
)

// Price is the catalog's USD list price per million tokens. A missing cache
// price means the ordinary input price applies, not a free cache read.
type Price struct {
	Input  float64  `json:"input"`
	Output float64  `json:"output"`
	Cached *float64 `json:"cached,omitempty"`
}

type contextPrice struct {
	Above int64 `json:"above"`
	Price
}

type catalogPrice struct {
	Price
	Tiers []contextPrice `json:"tiers,omitempty"`
}

func (p catalogPrice) forInput(input int64) Price {
	rate := p.Price
	for _, tier := range p.Tiers {
		if input <= tier.Above {
			break
		}
		rate = tier.Price
	}
	return rate
}

const PricesPath = "internal/llm/models/prices.json"

//go:embed prices.json
var priceSnapshot []byte
var priceOnce sync.Once
var priceTable map[string]catalogPrice

// LookupPrice reads the embedded catalog, without any network access. Vendor
// list prices are estimates; account-specific prices belong in overrides.
func LookupPrice(id string) (Price, bool) {
	return LookupPriceForInput(id, 0)
}

// LookupPriceForInput uses the whole prompt, including cached tokens.
func LookupPriceForInput(id string, input int64) (Price, bool) {
	priceOnce.Do(func() {
		if err := json.Unmarshal(priceSnapshot, &priceTable); err != nil {
			panic("models: embedded prices.json: " + err.Error())
		}
	})
	p, ok := priceTable[id]
	if !ok {
		for _, prefix := range []string{"openai/", "anthropic/"} {
			if strings.HasPrefix(id, prefix) {
				p, ok = priceTable[strings.TrimPrefix(id, prefix)]
				break
			}
		}
	}
	return p.forInput(input), ok
}

type sourceRates struct {
	Input  *float64 `json:"input"`
	Output *float64 `json:"output"`
	Cached *float64 `json:"cache_read"`
}

func (r sourceRates) price() (Price, bool) {
	valid := func(v *float64) bool { return v != nil && *v >= 0 && !math.IsInf(*v, 0) }
	if !valid(r.Input) || !valid(r.Output) || r.Cached != nil && !valid(r.Cached) {
		return Price{}, false
	}
	return Price{Input: *r.Input, Output: *r.Output, Cached: r.Cached}, true
}

// CompactPrices follows the limits catalog's supported providers and prefers
// the model vendor over gateways. Ties use provider name, never map order.
func CompactPrices(api []byte) ([]byte, error) {
	var catalog map[string]struct {
		Models map[string]struct {
			Cost *struct {
				sourceRates
				Tiers []struct {
					sourceRates
					Tier struct {
						Type string `json:"type"`
						Size int64  `json:"size"`
					} `json:"tier"`
				} `json:"tiers"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(api, &catalog); err != nil {
		return nil, err
	}
	prices := map[string]catalogPrice{}
	owners := map[string]string{}
	for _, provider := range slices.Sorted(maps.Keys(catalog)) {
		vendor, supported := providers[provider]
		if !supported {
			continue
		}
		for id, model := range catalog[provider].Models {
			c := model.Cost
			if strings.TrimSpace(id) == "" || c == nil {
				continue
			}
			if old, seen := owners[id]; seen && (!vendor || providers[old]) {
				continue
			}
			base, ok := c.price()
			if !ok {
				continue
			}
			p := catalogPrice{Price: base}
			for _, t := range c.Tiers {
				if rate, ok := t.price(); ok && t.Tier.Type == "context" && t.Tier.Size > 0 {
					p.Tiers = append(p.Tiers, contextPrice{Above: t.Tier.Size, Price: rate})
				}
			}
			slices.SortFunc(p.Tiers, func(a, b contextPrice) int { return cmp.Compare(a.Above, b.Above) })
			prices[id] = p
			owners[id] = provider
		}
	}
	if len(prices) == 0 {
		return nil, fmt.Errorf("models.dev lists no supported model prices")
	}
	b, err := json.MarshalIndent(prices, "", "  ")
	return append(b, '\n'), err
}
