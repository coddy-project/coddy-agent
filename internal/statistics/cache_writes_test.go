package statistics

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestCacheWritePricing(t *testing.T) {
	cases := []struct {
		name, raw  string
		price      Price
		rate, want float64
	}{
		{"five minute", `{"inputTokens":100000,"outputTokens":0,"cacheWrites":{"fiveMinutes":100000}}`, Price{Input: 2}, 90, .25},
		{"one hour", `{"inputTokens":100000,"outputTokens":0,"cacheWrites":{"oneHour":100000}}`, Price{Input: 2}, 90, .4},
		{"mixed", `{"inputTokens":100000,"outputTokens":0,"cachedTokens":20000,"cacheWrites":{"fiveMinutes":30000,"oneHour":10000}}`, Price{Input: 2, Cached: new(0.2)}, 90, .199},
		{"clamped", `{"inputTokens":100000,"outputTokens":0,"cachedTokens":50000,"cacheWrites":{"fiveMinutes":40000,"oneHour":40000}}`, Price{Input: 2, Cached: new(0.0)}, 90, .14},
		{"legacy", `{"inputTokens":100000,"outputTokens":0}`, Price{Input: 2}, 90, .2},
		{"rub", `{"inputTokens":100000,"outputTokens":0,"cacheWrites":{"fiveMinutes":100000}}`, Price{Input: 180, Currency: CurrencyRUB}, 90, .25},
		{"free", `{"inputTokens":100000,"outputTokens":0,"cacheWrites":{"oneHour":100000}}`, Price{}, 90, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var e Event
			if err := json.Unmarshal([]byte(tc.raw), &e); err != nil {
				t.Fatal(err)
			}
			e.Model = "unknown"
			ApplyPriceWithRate(&e, map[string]Price{"unknown": tc.price}, tc.rate)
			if e.CostUSD == nil {
				t.Fatal("missing estimate")
			}
			if math.Abs(*e.CostUSD-tc.want) > 1e-9 {
				t.Fatalf("cost = %v, want %v", *e.CostUSD, tc.want)
			}
		})
	}
}

func TestCacheWriteCustomPriceAtRecording(t *testing.T) {
	s := New(t.TempDir())
	if err := s.UpdateSettings(func(st *Settings) error {
		st.Prices = map[string]Price{"model": {Input: 2}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, recorder := Begin(t.Context(), s, Event{Session: "session"}, func(err error) { t.Error(err) })
	RecordCall(ctx, "provider", "model", "", Int(100000), Int(0), nil, CacheWrites{FiveMinutes: 100000})
	recorder.Finish()
	events, err := s.Events()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Kind != "call" {
			continue
		}
		ApplyPrice(&e, map[string]Price{"model": {Input: 200}})
		if e.CacheWrites.FiveMinutes != 100000 || e.CostUSD == nil || *e.CostUSD != .25 {
			t.Fatalf("expected the original $0.25 estimate for 100000 writes: %+v", e)
		}
		return
	}
	t.Fatal("missing call")
}

func TestOmitEmptyCacheWrites(t *testing.T) {
	b, err := json.Marshal(Event{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "cacheWrites") {
		t.Fatalf("zero writes serialized: %s", b)
	}
}
