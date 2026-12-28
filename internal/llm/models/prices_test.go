package models

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPriceSnapshotIsCanonicalAndDistinguishesUnknownModels(t *testing.T) {
	var prices map[string]catalogPrice
	if err := json.Unmarshal(priceSnapshot, &prices); err != nil {
		t.Fatal(err)
	}
	if len(prices) < 100 {
		t.Fatalf("only %d embedded prices", len(prices))
	}
	want, err := json.MarshalIndent(prices, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(want, '\n'), priceSnapshot) {
		t.Fatal("price snapshot is not canonical")
	}
	if _, ok := LookupPrice("unknown-model"); ok {
		t.Fatal("unknown model has a price")
	}
}

func TestCompactPricesKeepsVendorRatesAndMissingCache(t *testing.T) {
	data := []byte(`{"openai":{"models":{"gpt-test":{"cost":{"input":2,"output":8,"cache_read":0.5}},"free":{"cost":{"input":0,"output":0}},"unknown":{}}},"opencode":{"models":{"gpt-test":{"cost":{"input":9,"output":20}},"gateway":{"cost":{"input":1,"output":3}}}}}`)
	got, err := CompactPrices(data)
	if err != nil {
		t.Fatal(err)
	}
	var prices map[string]catalogPrice
	if err := json.Unmarshal(got, &prices); err != nil {
		t.Fatal(err)
	}
	if p := prices["gpt-test"]; p.Input != 2 || p.Output != 8 || p.Cached == nil || *p.Cached != 0.5 {
		t.Fatalf("vendor price: %+v", p)
	}
	if p, ok := prices["free"]; !ok || p.Input != 0 || p.Output != 0 {
		t.Fatalf("explicit free price: %+v, %v", p, ok)
	}
	if _, ok := prices["unknown"]; ok {
		t.Fatal("missing prices became free")
	}
	if p := prices["gateway"]; p.Cached != nil {
		t.Fatal("invented a cache discount")
	}
}

func TestCompactContextPrices(t *testing.T) {
	data, err := CompactPrices([]byte(`{"openai":{"models":{"test":{"cost":{"input":1,"output":2,"cache_read":0.2,"tiers":[
 {"tier":{"type":"context","size":200},"input":4,"output":8},
 {"tier":{"type":"context","size":100},"input":2,"output":4,"cache_read":0},
 {"tier":{"type":"other","size":101},"input":10,"output":10},
 {"tier":{"type":"context","size":102},"input":3},
 {"tier":{"type":"context","size":103},"input":3,"output":6,"cache_read":-1}
 ]}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]catalogPrice
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	p := got["test"]
	first, second := p.forInput(200), p.forInput(201)
	if len(p.Tiers) != 2 || p.forInput(100).Input != 1 ||
		first.Output != 4 || first.Cached == nil || *first.Cached != 0 ||
		second.Input != 4 || second.Cached != nil {
		t.Fatalf("unexpected context prices: %s", data)
	}
}
