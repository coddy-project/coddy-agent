package statistics

import (
	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
	"math"
	"testing"
	"time"
)

func TestCatalogEstimateAndCustomTariffs(t *testing.T) {
	p, ok := models.LookupPrice("gpt-5")
	if !ok {
		t.Fatal("embedded catalog has no gpt-5 price")
	}
	event := Event{ID: "price", At: time.Now(), Kind: "call", Provider: "custom-account", Model: "gpt-5", Input: Int(1000000), Output: Int(100000), Cached: Int(500000)}
	store := New(t.TempDir())
	if err := store.Append(event); err != nil {
		t.Fatal(err)
	}
	events, err := store.Events()
	if err != nil {
		t.Fatal(err)
	}
	if events[0].CostUSD != nil {
		t.Fatal("catalog price was frozen into the journal")
	}
	ApplyPrice(&event, nil)
	cached := p.Input
	if p.Cached != nil {
		cached = *p.Cached
	}
	want := p.Input*0.5 + cached*0.5 + p.Output*0.1
	if event.CostUSD == nil || math.Abs(*event.CostUSD-want) > 1e-9 {
		t.Fatalf("catalog estimate = %v, want %v", event.CostUSD, want)
	}
	event.CostUSD = nil
	ApplyPrice(&event, map[string]Price{"gpt-5": {Input: 99}, "custom-account/gpt-5": {}})
	if event.CostUSD == nil || *event.CostUSD != 0 {
		t.Fatal("explicit free account tariff did not win")
	}
	unknown := Event{Model: "unknown-model", Input: Int(1), Output: Int(1)}
	ApplyPrice(&unknown, nil)
	if unknown.CostUSD != nil {
		t.Fatal("unknown tariff became free")
	}
}

func TestRUBCustomTariffIsConvertedToUSDCost(t *testing.T) {
	event := Event{
		Provider: "neuraldeep",
		Model:    "kimi-k2.6",
		Input:    Int(1000000),
		Output:   Int(0),
	}
	prices := map[string]Price{
		"neuraldeep/kimi-k2.6": {Currency: CurrencyRUB, Input: 180, Output: 0},
	}
	ApplyPriceWithRate(&event, prices, 90)
	if event.CostUSD == nil || *event.CostUSD != 2 {
		t.Fatalf("RUB tariff cost = %v USD, want 2", event.CostUSD)
	}
}

func TestLifetimeReportReusesEquivalentCatalogPrices(t *testing.T) {
	s := New(t.TempDir())
	e := Event{ID: "cached", At: time.Now(), Kind: "call", Provider: "oc", Model: "vision", Input: Int(1000000), Cached: Int(1000000), Output: Int(0)}
	if err := s.Append(e); err != nil {
		t.Fatal(err)
	}
	page := func(cached *float64) *float64 {
		t.Helper()
		s.CatalogPrices = func() map[string]Price { return map[string]Price{"oc/vision": {Input: 2, Cached: cached}} }
		_, lifetime, err := s.Page(Filter{})
		if err != nil || lifetime.Totals.CostUSD == nil {
			t.Fatalf("lifetime totals: %+v, %v", lifetime.Totals, err)
		}
		return lifetime.Totals.CostUSD
	}
	first := page(new(float64))
	if *first != 0 || page(new(float64)) != first {
		t.Error("an unchanged free cache rate rebuilt the lifetime report")
	}
	if got := *page(nil); got != 2 {
		t.Errorf("missing cache rate: got %v, want the input rate 2", got)
	}
}

func TestLivePriceOnlyAppliesToItsProvider(t *testing.T) {
	store := New(t.TempDir())
	store.CatalogPrices = func() map[string]Price { return map[string]Price{"oc/vision": {Input: 2, Output: 4}} }
	for _, e := range []Event{
		{ID: "first", Provider: "oc", Model: "vision"},
		{ID: "other", Provider: "other", Model: "oc/vision"},
	} {
		e.Kind, e.At, e.Input, e.Output = "call", time.Now(), Int(1000000), Int(500000)
		if err := store.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	report, err := store.Query(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals.UnpricedCalls != 1 || report.Totals.CostUSD == nil || *report.Totals.CostUSD != 4 {
		t.Errorf("a namespaced model picked up another provider's price: %+v", report.Totals)
	}
	for _, p := range []string{"oc/vision", "vision"} {
		if err := store.UpdateSettings(func(st *Settings) error {
			st.Prices = map[string]Price{p: {Input: 3, Output: 2, Currency: CurrencyRUB}}
			st.USDToRub = 100
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got, err := store.Query(Filter{Provider: "oc"})
		if err != nil || got.Totals.CostUSD == nil || *got.Totals.CostUSD != 0.04 {
			t.Errorf("custom tariff %q: %+v, %v", p, got.Totals, err)
		}
	}
}

func TestCatalogContextThreshold(t *testing.T) {
	for _, tc := range []struct {
		model         string
		input, writes int64
		want          float64
	}{
		{"openai/gpt-5.4", 272000, 0, 0.695},
		{"openai/gpt-5.4", 272001, 0, 1.382505},
		{"anthropic/claude-haiku-5-5", 110000, 10000, 0.0625},
	} {
		e := Event{Model: tc.model, Input: Int(tc.input), Output: Int(1000), CacheWrites: CacheWrites{OneHour: tc.writes}}
		ApplyPrice(&e, nil)
		if e.CostUSD == nil {
			t.Fatalf("no price for %s", tc.model)
		}
		if math.Abs(*e.CostUSD-tc.want) > 1e-9 {
			t.Errorf("%s with %d input: got %g, want %g", tc.model, tc.input, *e.CostUSD, tc.want)
		}
	}
}
