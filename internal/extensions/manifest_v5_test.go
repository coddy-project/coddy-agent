package extensions

import (
	"strings"
	"testing"
)

func TestV5Manifest(t *testing.T) {
	base := `{"api":5,"id":"demo","version":"1","name":"Demo","permissions":["views.render","views.commands"],"views":{"entry":"widget.js","surfaces":["cli"],"panels":[{"id":"weather","title":"Weather","placement":"right","command":"weather","renderer":{"kind":"js","handler":"widget"}}]}}`
	parseView := func(m string) error {
		_, err := ValidateArchive(archive(t, map[string]string{"manifest.json": m, "widget.js": "export function activate(){}"}))
		return err
	}
	if err := parseView(base); err != nil {
		t.Fatal(err)
	}
	if err := parseView(strings.Replace(base, "Weather", strings.Repeat("я", 128), 1)); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"Weather", strings.Repeat("я", 129)},
		{`"api":5`, `"api":4`},
		{`"cli"`, `"desktop"`},
		{`"surfaces"`, `"surface"`},
		{`["cli"]`, `[]`},
		{`"placement"`, `"surfaces":["web"],"placement"`},
		{`"placement"`, `"default_surfaces":["web"],"placement"`},
		{`"placement"`, `"events":["usage.changed"],"placement"`},
		{`"handler"`, `"uses":["workspace.read"],"handler"`},
		{`"js"`, `"wasm"`},
		{"widget.js", "missing.js"},
		{"views.commands", "workspace.read"},
	} {
		if parseView(strings.Replace(base, pair[0], pair[1], 1)) == nil {
			t.Errorf("accepted %v", pair)
		}
	}
}
