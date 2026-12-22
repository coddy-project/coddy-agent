package config

import (
	"strings"
	"testing"
)

// Issue #496: a Coddy on an air-gapped host must not reach api.github.com on
// its own. update.check: false switches the background release check off; an
// absent key leaves it on.
func TestUpdateChecksEnabled(t *testing.T) {
	if !(&Config{}).UpdateChecksEnabled() {
		t.Fatal("a config built without the update section must count checks as on")
	}

	off := false
	cfg := &Config{Update: UpdateConfig{Check: &off}}
	if cfg.UpdateChecksEnabled() {
		t.Fatal("update.check: false must disable the background release check")
	}
}

func TestUpdateChecksEnabledFromYAML(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want bool
	}{
		{"absent section", "providers: []\n", true},
		{"empty section", "update: {}\n", true},
		{"check true", "update:\n  check: true\n", true},
		{"check false", "update:\n  check: false\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseConfigYAML([]byte(tc.yaml), Paths{})
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := cfg.UpdateChecksEnabled(); got != tc.want {
				t.Fatalf("UpdateChecksEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A save of a sparse file must not materialize the update section, while an
// explicit check: false survives a load-and-save round trip.
func TestUpdateCheckRoundTrip(t *testing.T) {
	cfg := loadForRewrite(t, sparseConfig)
	saved := rewrite(t, cfg, sparseConfig)
	if strings.Contains(saved, "update:") {
		t.Errorf("saved config materializes the update section the file never had:\n%s", saved)
	}

	withCheck := sparseConfig + "update:\n  check: false\n"
	cfg = loadForRewrite(t, withCheck)
	saved = rewrite(t, cfg, withCheck)
	if !strings.Contains(saved, "check: false") {
		t.Errorf("saved config lost update.check: false:\n%s", saved)
	}
	loaded, err := ParseConfigYAML([]byte(saved), Paths{})
	if err != nil {
		t.Fatalf("saved config does not parse: %v", err)
	}
	if loaded.UpdateChecksEnabled() {
		t.Error("the saved config re-enables the release check")
	}
}

// The hot reload compares the rendered documents (FileWatcher.differsFromLive),
// so a flip of update.check must show in the marshal output.
func TestUpdateCheckDiffersInMarshaledConfig(t *testing.T) {
	on, err := ParseConfigYAML([]byte("update:\n  check: true\n"), Paths{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	off, err := ParseConfigYAML([]byte("update:\n  check: false\n"), Paths{})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	a, err := MarshalConfigYAML(on)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	b, err := MarshalConfigYAML(off)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(a) == string(b) {
		t.Error("update.check does not reach the marshaled document; a file edit would not reload it")
	}
}
