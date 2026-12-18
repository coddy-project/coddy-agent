package config

import (
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDashboardSettings(t *testing.T) {
	var d Dashboard
	d.ApplyDefaults()
	if d.ShowProviderLimits == nil || !*d.ShowProviderLimits || d.RefreshIntervalSeconds != 10 {
		t.Fatalf("defaults: %+v", d)
	}
	for _, tc := range []struct {
		value int
		valid bool
	}{{-1, false}, {0, true}, {4, false}, {5, true}, {3600, true}, {3601, false}} {
		d := Dashboard{RefreshIntervalSeconds: tc.value}
		d.ApplyDefaults()
		if (d.Validate() == nil) != tc.valid {
			t.Errorf("interval %d: validation = %v", tc.value, d.Validate())
		}
	}
	var original Dashboard
	if err := yaml.Unmarshal([]byte("show_provider_limits: false\nrefresh_interval_seconds: 30\n"), &original); err != nil {
		t.Fatal(err)
	}
	original.ApplyDefaults()
	if original.ShowProviderLimits == nil || *original.ShowProviderLimits || original.RefreshIntervalSeconds != 30 {
		t.Fatalf("explicit settings: %+v", original)
	}
	cfg := Config{Dashboard: original}
	data, err := json.Marshal(ConfigToJSONDTO(&cfg))
	if err != nil {
		t.Fatal(err)
	}
	var dto ConfigJSON
	if err := json.Unmarshal(data, &dto); err != nil {
		t.Fatal(err)
	}
	restored := JSONDTOToConfig(&dto, Paths{})
	if restored.Dashboard.ShowProviderLimits == nil || *restored.Dashboard.ShowProviderLimits || restored.Dashboard.RefreshIntervalSeconds != 30 {
		t.Fatalf("roundtrip: %+v", restored.Dashboard)
	}
}
