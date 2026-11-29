package providerpreset

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// The console's picker and the web UI's show the same providers in the same
// order, so a person who set Coddy up in one recognises the other. The two
// catalogs are written in two languages, and this is what keeps them in step:
// the TypeScript twin is read as text and its presets compared with this
// package's, field by field.
func TestPresetsMatchTheWebPicker(t *testing.T) {
	web := readWebPresets(t)
	if len(web) != len(Presets) {
		t.Fatalf("the web picker offers %d presets, this package %d: %v vs %v",
			len(web), len(Presets), ids(web), ids(Presets))
	}
	for i, want := range Presets {
		got := web[i]
		switch {
		case got.ID != want.ID:
			t.Fatalf("preset %d is %q in the web picker and %q here; the order is the picker's order", i, got.ID, want.ID)
		case got.ProviderName != want.ProviderName:
			t.Errorf("%s writes the provider row %q in the web picker and %q here", want.ID, got.ProviderName, want.ProviderName)
		case got.ProviderType != want.ProviderType:
			t.Errorf("%s is type %q in the web picker and %q here", want.ID, got.ProviderType, want.ProviderType)
		case got.DefaultModel != want.DefaultModel:
			t.Errorf("%s starts on %q in the web picker and %q here", want.ID, got.DefaultModel, want.DefaultModel)
		case got.Multimodal != want.Multimodal:
			t.Errorf("%s reads images %v in the web picker and %v here", want.ID, got.Multimodal, want.Multimodal)
		case got.APIBaseDefault != want.DefaultAPIBase():
			t.Errorf("%s starts on the endpoint %q in the web picker and %q here", want.ID, got.APIBaseDefault, want.DefaultAPIBase())
		case got.MaxContextTokens != want.MaxContextTokens:
			t.Errorf("%s has the window %d in the web picker and %d here", want.ID, got.MaxContextTokens, want.MaxContextTokens)
		}
	}
}

// Compare ordered endpoint choices, including their exact URLs and English
// labels. Field titles are surface-specific: the web calls NeuralDeep's field
// "Region", while the console asks which endpoint and shows the URL separately.
func TestTheEndpointLabelsMatchTheWebPicker(t *testing.T) {
	web := map[string][]APIBase{}
	for _, preset := range readWebPresets(t) {
		web[preset.ID] = preset.APIBases
	}
	english := readWebMessages(t)
	for _, preset := range Presets {
		list := web[preset.ID]
		if len(list) != len(preset.APIBases) {
			t.Errorf("%s offers %d endpoints in the web picker and %d here", preset.ID, len(list), len(preset.APIBases))
			continue
		}
		for i, want := range preset.APIBases {
			got := list[i]
			if got.Value != want.Value {
				t.Errorf("%s endpoint %d is %q in the web picker and %q here", preset.ID, i, got.Value, want.Value)
			}
			label, ok := english[got.Label]
			if !ok {
				t.Errorf("%s endpoint %d names the message %q, which the English dictionary does not carry", preset.ID, i, got.Label)
				continue
			}
			if label != want.Label {
				t.Errorf("%s endpoint %d reads %q in the web picker and %q here", preset.ID, i, label, want.Label)
			}
		}
	}
}

// NeuralDeep is first, because that is what both pickers open on.
func TestDefaultIsNeuralDeep(t *testing.T) {
	if got := Default().ID; got != "neuraldeep" {
		t.Fatalf("a picker opens on %q, want neuraldeep", got)
	}
	if _, ok := ByID("nothing"); ok {
		t.Fatal("ByID invented a preset")
	}
	p, ok := ByID("compatible")
	if !ok || p.ProviderName != "custom" {
		t.Fatalf("ByID(compatible) = %+v, %v", p, ok)
	}
}

func TestModelRefNamesTheProviderRow(t *testing.T) {
	acp, _ := ByID("acp")
	compatible, _ := ByID("compatible")
	for _, tc := range []struct {
		preset Preset
		in     string
		want   string
	}{
		{compatible, "llama3.2", "custom/llama3.2"},
		{compatible, "custom/llama3.2", "custom/llama3.2"},
		{compatible, "   ", "custom/gpt-4o"},
		{acp, "sonnet", "acp/sonnet"},
		// A slash inside the id a provider lists is part of that id: the
		// first segment of a reference is always the provider row.
		{compatible, "openai/gpt-4o", "custom/openai/gpt-4o"},
	} {
		if got := tc.preset.ModelRef(tc.in); got != tc.want {
			t.Errorf("%s.ModelRef(%q) = %q, want %q", tc.preset.ID, tc.in, got, tc.want)
		}
	}
}

func TestDefaultAPIBase(t *testing.T) {
	for id, want := range map[string]string{
		"neuraldeep": "https://api.neuraldeep.ru/v1",
		"opencode":   "https://opencode.ai/inference/go/v1",
		"compatible": "",
		"openai":     "",
		"acp":        "",
	} {
		p, ok := ByID(id)
		if !ok {
			t.Fatalf("no preset %q", id)
		}
		if got := p.DefaultAPIBase(); got != want {
			t.Errorf("%s starts on %q, want %q", id, got, want)
		}
	}
}

const (
	webPresetsFile           = "../../external/ui/src/ui/onboarding/providerConfig.ts"
	webNeuralDeepRegionsFile = "../../external/ui/src/ui/settings/neuralDeepRegions.ts"
)

var (
	webEntryRe = regexp.MustCompile(`(?s)\{\s*\n\s*id: "([a-z]+)",(.*?)\n  \}`)
	webFieldRe = regexp.MustCompile(`\b(providerName|providerType|defaultModel|apiBase): "([^"]*)"`)
	webBoolRe  = regexp.MustCompile(`\bmultimodal: (true|false)`)
	webNumRe   = regexp.MustCompile(`\bmaxContextTokens: (\d+)`)
	// An endpoint written as an entry of a named option list rather
	// than as a literal: NeuralDeep's hubs and OpenCode's gateways.
	webOptionRe = regexp.MustCompile(`(?m)^\s*apiBase: ([A-Za-z_][A-Za-z0-9_]*)\[(\d+)\]\.value,\s*$`)
	webArrayRe  = regexp.MustCompile(`(?s)export const PROVIDER_PRESETS[^=]*= \[(.*?)\n\];`)
	errNoWebArr = "external/ui/src/ui/onboarding/providerConfig.ts has no PROVIDER_PRESETS array; keep the two catalogs in step by hand"
)

func readWebPresets(t *testing.T) []Preset {
	t.Helper()
	raw := readWebSource(t, webPresetsFile)
	body := webArrayRe.FindSubmatch(raw)
	if body == nil {
		t.Fatal(errNoWebArr)
	}
	options := map[string][]APIBase{}
	readWebOptionLists(t, raw, options)
	readWebOptionLists(t, readWebSource(t, webNeuralDeepRegionsFile), options)
	var out []Preset
	for _, entry := range webEntryRe.FindAllSubmatch(body[1], -1) {
		p := Preset{ID: string(entry[1])}
		for _, field := range webFieldRe.FindAllSubmatch(entry[2], -1) {
			switch string(field[1]) {
			case "providerName":
				p.ProviderName = string(field[2])
			case "providerType":
				p.ProviderType = string(field[2])
			case "defaultModel":
				p.DefaultModel = string(field[2])
			case "apiBase":
				p.APIBaseDefault = string(field[2])
			}
		}
		if m := webOptionRe.FindSubmatch(entry[2]); m != nil {
			list, ok := options[string(m[1])]
			if !ok {
				t.Fatalf("%s: the web catalog names an unknown option list %s", p.ID, m[1])
			}
			index, err := strconv.Atoi(string(m[2]))
			if err != nil || index >= len(list) {
				t.Fatalf("%s: default %s[%s] is outside the %d endpoint choices", p.ID, m[1], m[2], len(list))
			}
			p.APIBases = list
			p.APIBaseDefault = list[index].Value
		}
		if m := webBoolRe.FindSubmatch(entry[2]); m != nil {
			p.Multimodal = string(m[1]) == "true"
		}
		if m := webNumRe.FindSubmatch(entry[2]); m != nil {
			n, err := strconv.Atoi(string(m[1]))
			if err != nil {
				t.Fatalf("%s: maxContextTokens %q: %v", p.ID, m[1], err)
			}
			p.MaxContextTokens = n
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		t.Fatal(errNoWebArr)
	}
	return out
}

func ids(list []Preset) []string {
	out := make([]string, 0, len(list))
	for _, p := range list {
		out = append(out, p.ID)
	}
	return out
}

// webMessagesFile is the English dictionary of the SPA, where the web
// picker's endpoint labels live.
const webMessagesFile = "../../external/ui/src/ui/i18n/messages/en.ts"

var (
	webOptionListRe  = regexp.MustCompile(`(?s)export const ([A-Za-z_][A-Za-z0-9_]*) = \[(.*?)\n\] as const;`)
	webOptionEntryRe = regexp.MustCompile(`\{([^{}]*)\}`)
	webOptionValueRe = regexp.MustCompile(`(?m)^\s*value: "([^"]+)",`)
	webOptionLabelRe = regexp.MustCompile(`(?m)^\s*labelKey: "([^"]+)",`)
	// A dictionary entry, whose value Prettier may have moved to the next
	// line. Only the single-line string form is read; a label long enough to
	// be split over several string literals would need more than this, and
	// an endpoint label is never that long.
	webMessageRe = regexp.MustCompile(`\n  "([^"]+)":\s*\n?\s*"((?:[^"\\]|\\.)*)",`)
)

// readWebOptionLists reads the exported endpoint tables. Extra fields (such
// as NeuralDeep's sign-in hub) do not change the endpoint value or label key.
func readWebOptionLists(t *testing.T, raw []byte, lists map[string][]APIBase) {
	t.Helper()
	for _, m := range webOptionListRe.FindAllSubmatch(raw, -1) {
		name := string(m[1])
		if _, exists := lists[name]; exists {
			t.Fatalf("duplicate web endpoint list %s", name)
		}
		var entries []APIBase
		for _, e := range webOptionEntryRe.FindAllSubmatch(m[2], -1) {
			value := webOptionValueRe.FindSubmatch(e[1])
			label := webOptionLabelRe.FindSubmatch(e[1])
			if value == nil || label == nil {
				t.Fatalf("web endpoint list %s choice %d must have a value and labelKey", name, len(entries))
			}
			entries = append(entries, APIBase{Value: string(value[1]), Label: string(label[1])})
		}
		lists[name] = entries
	}
}

func readWebSource(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
}

// readWebMessages reads the English dictionary into a map. A key whose value
// the regexp cannot read is left out, and the caller reports it as missing.
func readWebMessages(t *testing.T) map[string]string {
	t.Helper()
	raw := readWebSource(t, webMessagesFile)
	out := map[string]string{}
	for _, m := range webMessageRe.FindAllSubmatch(raw, -1) {
		out[string(m[1])] = string(m[2])
	}
	if len(out) == 0 {
		t.Fatal("the English dictionary read as empty; keep the two catalogs in step by hand")
	}
	return out
}

// Both pickers offer the same mode and region combinations in the same order.
func TestKimiServicesMatchTheWebPicker(t *testing.T) {
	raw, err := os.ReadFile(filepath.FromSlash("../../external/ui/src/ui/onboarding/ProviderPickerDialog.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`<option value="((?:subscription|platform):(?:global|china))">`).FindAllSubmatch(raw, -1)
	if len(matches) != len(KimiServices) {
		t.Fatalf("web offers %d Kimi services, console %d", len(matches), len(KimiServices))
	}
	for i, service := range KimiServices {
		if got, want := string(matches[i][1]), service.Mode+":"+service.Region; got != want {
			t.Errorf("service %d: web %q console %q", i, got, want)
		}
	}
}
