package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// documentedConfig is the shape of a hand-maintained config: a leading block with the
// schema modeline, a note above a section, a note above one sequence entry, an inline
// note, a commented-out key kept for later, and a key order of the operator's choosing
// (agent before models).
const documentedConfig = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
# Workstation setup - the vault fills the keys in.

# every provider this box can reach
providers:
  # the llama.cpp box in the basement
  - name: valera
    type: openai
    # api_key_command: "vault read -field=key coddy/valera"
    api_key: "k" # rotated every friday
  - name: nikolay
    type: openai
    api_key: "n" # the spare box
agent:
  model: valera/qwen3.8-27b
models:
  - model: valera/qwen3.8-27b # the workhorse
    max_tokens: 4096
`

func loadForRewrite(t *testing.T, yml string) *Config {
	t.Helper()
	cfg, err := parseValidateYAMLBytes(yml, Paths{Home: t.TempDir()})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	return cfg
}

func rewrite(t *testing.T, cfg *Config, existing string) string {
	t.Helper()
	out, err := MarshalConfigYAMLPreservingComments(cfg, []byte(existing))
	if err != nil {
		t.Fatalf("marshal over existing config: %v", err)
	}
	return string(out)
}

// A save is a rewrite of a file someone maintains by hand, so everything that is not a
// value has to survive it: the notes, the order of the keys, and the schema modeline.
func TestMarshalConfigYAMLKeepsCommentsAndKeyOrder(t *testing.T) {
	cfg := loadForRewrite(t, documentedConfig)
	cfg.Agent.MaxTurns = 42
	saved := rewrite(t, cfg, documentedConfig)

	for _, want := range []string{
		"# Workstation setup - the vault fills the keys in.",
		"# every provider this box can reach",
		"# the llama.cpp box in the basement",
		`# api_key_command: "vault read -field=key coddy/valera"`,
		"# rotated every friday",
		"# the spare box",
		"# the workhorse",
	} {
		if !strings.Contains(saved, want) {
			t.Errorf("saved config lost the comment %q:\n%s", want, saved)
		}
	}
	if !strings.Contains(saved, "max_turns: 42") {
		t.Errorf("saved config lost the value that changed:\n%s", saved)
	}
	// The operator put agent before models; a save must not reshuffle the file.
	providers, agent, models := strings.Index(saved, "\nproviders:"), strings.Index(saved, "\nagent:"), strings.Index(saved, "\nmodels:")
	if providers < 0 || agent < 0 || models < 0 || providers >= agent || agent >= models {
		t.Errorf("saved config reordered the top-level keys (providers=%d agent=%d models=%d):\n%s",
			providers, agent, models, saved)
	}
	// Keys the file never carried land after the ones it did.
	if idx := strings.Index(saved, "\ntools:"); idx >= 0 && idx < models {
		t.Errorf("a key the previous file did not carry jumped ahead of the ones it did:\n%s", saved)
	}
}

// A save is applied to the file the previous save produced, so a second pass over an
// unchanged config must be a no-op - otherwise every save shows up as a diff.
func TestMarshalConfigYAMLRewriteIsStable(t *testing.T) {
	cfg := loadForRewrite(t, documentedConfig)
	first := rewrite(t, cfg, documentedConfig)
	second := rewrite(t, cfg, first)
	if first != second {
		t.Errorf("rewriting an unchanged config changed the file again:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	if _, err := parseValidateYAMLBytes(second, Paths{Home: t.TempDir()}); err != nil {
		t.Fatalf("the rewritten config no longer loads: %v\n%s", err, second)
	}
}

// Comments belong to the entry they describe, not to its position: reordering the
// providers must carry each note along, and a renamed entry must not adopt one.
func TestMarshalConfigYAMLMatchesSequenceEntriesByIdentity(t *testing.T) {
	cfg := loadForRewrite(t, documentedConfig)
	cfg.Providers[0], cfg.Providers[1] = cfg.Providers[1], cfg.Providers[0]
	saved := rewrite(t, cfg, documentedConfig)

	valera := strings.Index(saved, "name: valera")
	nikolay := strings.Index(saved, "name: nikolay")
	basement := strings.Index(saved, "# the llama.cpp box in the basement")
	if valera < 0 || nikolay < 0 || basement < 0 {
		t.Fatalf("saved config lost an entry or its comment:\n%s", saved)
	}
	if nikolay >= basement || basement >= valera {
		t.Errorf("the note did not follow its provider (nikolay=%d note=%d valera=%d):\n%s",
			nikolay, basement, valera, saved)
	}

	renamed := loadForRewrite(t, documentedConfig)
	renamed.Providers[0].Name = "vasily"
	savedRenamed := rewrite(t, renamed, documentedConfig)
	if strings.Contains(savedRenamed, "# the llama.cpp box in the basement") {
		t.Errorf("a renamed provider inherited the previous entry's note:\n%s", savedRenamed)
	}
}

// The modeline is what connects the file to the schema, so a config Coddy writes always
// carries one - and an operator who pointed the file somewhere else keeps their choice.
func TestMarshalConfigYAMLSchemaModeline(t *testing.T) {
	cfg := loadForRewrite(t, documentedConfig)

	fresh, err := MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("marshal fresh config: %v", err)
	}
	if first, _, _ := strings.Cut(string(fresh), "\n"); first != SchemaModeline() {
		t.Errorf("a freshly rendered config starts with %q, wanted the schema modeline %q", first, SchemaModeline())
	}

	const localSchema = "# yaml-language-server: $schema=./config.schema.json\n"
	saved := rewrite(t, cfg, localSchema+documentedConfig[strings.Index(documentedConfig, "providers:"):])
	if !strings.Contains(saved, "$schema=./config.schema.json") {
		t.Errorf("the operator's own schema reference was replaced:\n%s", saved)
	}
	if got := strings.Count(saved, schemaModelineMarker); got != 1 {
		t.Errorf("saved config carries %d schema modelines, want 1:\n%s", got, saved)
	}
}

// A previous file that cannot be parsed carries nothing worth keeping, and a save must
// still go through: refusing to write would leave the operator stuck with the broken file.
func TestMarshalConfigYAMLIgnoresAnUnreadablePreviousFile(t *testing.T) {
	cfg := loadForRewrite(t, documentedConfig)
	for name, existing := range map[string]string{
		"broken":   "providers: [\n  - name: valera\n",
		"empty":    "",
		"a scalar": "just a string\n",
	} {
		saved := rewrite(t, cfg, existing)
		if !strings.HasPrefix(saved, SchemaModeline()) {
			t.Errorf("%s previous file: saved config lost the schema modeline:\n%s", name, saved)
		}
		if !strings.Contains(saved, "name: valera") {
			t.Errorf("%s previous file: saved config lost its values:\n%s", name, saved)
		}
	}
}

// The file-shaped entry point is what the save paths call; a config file that does not
// exist yet is the first-run case and must produce a documented file, not an error.
func TestMarshalConfigYAMLForFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := loadForRewrite(t, documentedConfig)

	missing, err := MarshalConfigYAMLForFile(cfg, path)
	if err != nil {
		t.Fatalf("marshal for a missing file: %v", err)
	}
	if !strings.HasPrefix(string(missing), SchemaModeline()) {
		t.Errorf("a config written where none existed lacks the schema modeline:\n%s", missing)
	}

	if err := os.WriteFile(path, []byte(documentedConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	over, err := MarshalConfigYAMLForFile(cfg, path)
	if err != nil {
		t.Fatalf("marshal over the existing file: %v", err)
	}
	if !strings.Contains(string(over), "# the llama.cpp box in the basement") {
		t.Errorf("marshalling over the file on disk dropped its comments:\n%s", over)
	}
}

// --- a settings save keeps what the file says (issue #359) ---

// spelledConfig spells its values the way an operator writes them: paths under
// ${CODDY_HOME}, ~ and ${CWD}, a key and a directory from the environment, quotes, a
// flow list, an explicit false, and list entries that name only the fields their
// author cared about.
const spelledConfig = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
providers:
  - name: local
    type: openai
    api_base: "http://127.0.0.1:8080/v1"
    api_key: ${CODDY_TEST_LOCAL_KEY}
  - name: spare
    type: openai
    api_key: "sk-spare" # rotated monthly
models:
  - model: local/qwen
    max_tokens: 4096
  - model: spare/tiny
    max_tokens: 1024
    multimodal: false
agent:
  model: local/qwen
  max_turns: 40
memory:
  dir: ${CODDY_HOME}/memory
skills:
  dirs:
    - ~/.agents/skills
    - ${CODDY_HOME}/skills
    - ${CWD}/.coddy/skills
    - ${CODDY_TEST_TEAM}/skills
subagents:
  dirs:
    - ${CODDY_HOME}/agents
hooks:
  files:
    - ${CODDY_HOME}/hooks.json
instructions:
  files:
    - ${CODDY_HOME}/NOTES.md
sessions:
  dir: ${CODDY_HOME}/sessions
logger:
  outputs: [stderr, file]
  file: ${CODDY_HOME}/coddy.log
`

// settingsSaveFixture writes raw as the config file of a fresh home and loads it the
// way coddy serve does. CODDY_HOME is kept out of the environment, as for a server
// started without it, so only Paths knows what ${CODDY_HOME} stands for; {{home}} in
// raw is that home, spelled the way the loader substitutes it.
func settingsSaveFixture(t *testing.T, raw string) (*Config, string) {
	t.Helper()
	t.Setenv(EnvCODDYHome, "")
	t.Setenv("CODDY_TEST_LOCAL_KEY", "sk-local")
	t.Setenv("CODDY_TEST_TEAM", "/opt/team")
	dir := t.TempDir()
	paths := Paths{
		Home:       filepath.Join(dir, "home"),
		CWD:        filepath.Join(dir, "work"),
		ConfigPath: filepath.Join(dir, "home", "config.yaml"),
	}
	if err := os.MkdirAll(paths.Home, 0o755); err != nil {
		t.Fatal(err)
	}
	raw = strings.ReplaceAll(raw, "{{home}}", yamlSafePath(paths.Home))
	if err := os.WriteFile(paths.ConfigPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return live, raw
}

// saveFromSettings is one save from the settings screen against live, the running
// configuration: GET /coddy/config renders it as JSON, edit changes that document the
// way the form would (nil sends it back as served), and PUT parses it and renders it
// over the config file.
func saveFromSettings(t *testing.T, live *Config, edit func(doc map[string]any)) string {
	t.Helper()
	body, err := json.Marshal(ConfigToJSONDTO(live))
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		edit(doc)
		if body, err = json.Marshal(doc); err != nil {
			t.Fatal(err)
		}
	}
	next, err := ParseConfigJSONPreservingSecrets(body, live.Paths, live)
	if err != nil {
		t.Fatalf("parse the saved document: %v", err)
	}
	out, err := MarshalConfigYAMLForEdit(next, live, live, live.Paths.ConfigPath)
	if err != nil {
		t.Fatalf("render the save: %v", err)
	}
	return string(out)
}

// object returns doc[key] as a JSON object, for an edit of the served document.
func object(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	obj, ok := doc[key].(map[string]any)
	if !ok {
		t.Fatalf("the served document has no %q object: %#v", key, doc[key])
	}
	return obj
}

// The acceptance check of issue #359: GET and PUT with no edit in between leave the
// file byte for byte as it was. Every ${CODDY_HOME}, ~ and ${VAR} used to come back as
// the absolute path or the value it loads as, each list entry gained a zero for every
// field it never named, and the quotes and the flow list were rewritten.
func TestSettingsSaveWithoutEditsLeavesTheFileAsItWas(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	if got := saveFromSettings(t, live, nil); got != raw {
		t.Errorf("a save without edits rewrote the file:\n%s\nwant it as it was:\n%s", got, raw)
	}
}

func TestSettingsSavePreservesIndentAndBlankLines(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40

# Logging section

logger:
    level: info
`
	live, raw := settingsSaveFixture(t, source)
	want := strings.Replace(raw, "max_turns: 40", "max_turns: 42", 1)
	got := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 42
	})
	if got != want {
		t.Errorf("saving a setting changed the YAML layout:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestSettingsSaveKeepsTrailingBlockScalarValue(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: |+
        Keep this instruction.

logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	want := live.Compaction.Instructions
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 42
	})
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving another field changed compaction.instructions: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestSettingsSavePreservesSeparatorAfterClippedBlockScalar(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: |
        Keep this instruction.

logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	want := live.Compaction.Instructions
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 42
	})
	if !strings.Contains(rendered, "Keep this instruction.\n\nlogger:") {
		t.Errorf("saving a setting removed the separator after a clipped block scalar:\n%s", rendered)
	}
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving another field changed compaction.instructions: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestSettingsSaveKeepsBlockScalarBeforeComment(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: |+
        Keep this instruction.

# Logging section
logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	want := live.Compaction.Instructions
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 42
	})
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving another field changed compaction.instructions: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestSettingsSaveKeepsTopLevelCommentAfterScalarCommentContent(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: |+
        Keep this instruction.
        # This is scalar content.
# Logging section

logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	want := live.Compaction.Instructions
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 42
	})
	if !strings.Contains(rendered, "# Logging section\n\nlogger:") {
		t.Errorf("saving a setting moved the separator after the top-level comment:\n%s", rendered)
	}
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving another field changed compaction.instructions: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestSettingsSaveDoesNotAddSeparatorBlanksToNewBlockScalar(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: Keep this instruction.

# Logging section

logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	const want = "New instruction.\n"
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "compaction")["instructions"] = want
	})
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving a multiline instruction changed its value: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestSettingsSaveDoesNotAddSeparatorBlankToNewKeepScalar(t *testing.T) {
	const source = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
agent:
    model: local/qwen
    max_turns: 40
compaction:
    instructions: Keep this instruction.

logger:
    level: info
`
	live, _ := settingsSaveFixture(t, source)
	const want = "New instruction.\n\n"
	rendered := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "compaction")["instructions"] = want
	})
	if !strings.Contains(rendered, "instructions: |+") {
		t.Fatalf("expected the new value to use keep-chomping style:\n%s", rendered)
	}
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(rendered), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadWithPaths(live.Paths)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if reloaded.Compaction.Instructions != want {
		t.Errorf("saving a multiline instruction changed its value: got %q, want %q", reloaded.Compaction.Instructions, want)
	}
}

func TestConfigYAMLIndentUsesSequenceIndicatorAndNestedWidths(t *testing.T) {
	for _, source := range []string{
		"providers:\n  - name: local\nmodels:\n  - model: local/qwen\n",
		"agent:\n    compaction:\n      instructions: Keep this instruction.\n",
		"inline: {x: y}\n",
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
			t.Fatalf("parse config fixture: %v", err)
		}
		if got := configYAMLIndent(doc.Content[0]); got != 2 {
			t.Errorf("configYAMLIndent() = %d, want the smallest structural width of 2 for %q", got, source)
		}
	}
}

func TestEndsWithYAMLKeepBlockScalarUsesIndicatorColumn(t *testing.T) {
	for _, source := range []string{
		`"a|b": |+
  text
`,
		`'a>b': >+
  text
`,
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
			t.Fatalf("parse config fixture: %v", err)
		}
		if !endsWithYAMLKeepBlockScalar(doc.Content[0], strings.Split(source, "\n")) {
			t.Errorf("endsWithYAMLKeepBlockScalar() did not recognize the keep marker in %q", source)
		}
	}
}

func TestRestoreTopLevelSpacingAfterRemovedSection(t *testing.T) {
	const source = "agent:\n  model: local/qwen\n\ncompaction:\n  instructions: Keep this instruction.\n\nlogger:\n  level: info\n"
	var oldDoc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &oldDoc); err != nil {
		t.Fatalf("parse original config: %v", err)
	}
	spacing := configTopLevelSpacing([]byte(source), oldDoc.Content[0])
	const rendered = "agent:\n  model: local/qwen\nlogger:\n  level: info\n"
	got := string(restoreConfigTopLevelSpacing([]byte(rendered), spacing))
	want := "agent:\n  model: local/qwen\n\nlogger:\n  level: info\n"
	if got != want {
		t.Errorf("separator before the next surviving section was lost:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRestoreTopLevelSpacingBeforeAddedSection(t *testing.T) {
	const source = "agent:\n  model: local/qwen\n\nlogger:\n  level: info\n"
	var oldDoc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &oldDoc); err != nil {
		t.Fatalf("parse original config: %v", err)
	}
	spacing := configTopLevelSpacing([]byte(source), oldDoc.Content[0])
	const rendered = "agent:\n  model: local/qwen\nadded:\n  enabled: true\nlogger:\n  level: info\n"
	got := string(restoreConfigTopLevelSpacing([]byte(rendered), spacing))
	want := "agent:\n  model: local/qwen\nadded:\n  enabled: true\n\nlogger:\n  level: info\n"
	if got != want {
		t.Errorf("separator was not retained before the next existing section:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRestoreTopLevelSpacingWithQuotedKeys(t *testing.T) {
	const source = `"agent":
  model: local/qwen

'logger':
  level: info
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	spacing := configTopLevelSpacing([]byte(source), doc.Content[0])
	got := string(restoreConfigTopLevelSpacing([]byte(source), spacing))
	if got != source {
		t.Errorf("quoted top-level keys lost their separator spacing:\n got:\n%s\nwant:\n%s", got, source)
	}
}

func TestRestoreTopLevelSpacingKeepsSeparatedCommentGroups(t *testing.T) {
	const source = "agent:\n  model: local/qwen\n\n# first group\n\n# second group\nlogger:\n  level: info\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	got := string(restoreConfigTopLevelSpacing([]byte(source), configTopLevelSpacing([]byte(source), doc.Content[0])))
	if got != source {
		t.Errorf("restoring spacing moved comment groups:\n got:\n%s\nwant:\n%s", got, source)
	}
}

func TestConfigTopLevelSpacingTracksIndentedCommentGaps(t *testing.T) {
	const source = "agent:\n  model: local/qwen\n  max_turns: 40\n  # keep this comment with the section\n\nlogger:\n  level: info\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	spacing := configTopLevelSpacing([]byte(source), doc.Content[0])
	if spacing["logger"].commentCount != 1 || len(spacing["logger"].blankRuns) != 2 || spacing["logger"].blankRuns[1] != 1 {
		t.Fatalf("indented comment gap was not captured: %#v", spacing["logger"])
	}
}

// A remote's token written as an environment reference stays one: the page reads the
// expanded token to talk to the remote and sends it back with the next save, and that
// save must not write the secret into the file in its place (issue #401).
func TestSettingsSaveKeepsARemoteTokenSpelledAsAnEnvironmentReference(t *testing.T) {
	t.Setenv("CODDY_TEST_RELAY_TOKEN", "relay-client")
	live, raw := settingsSaveFixture(t, spelledConfig+`httpserver:
  remotes:
    - name: office-relay
      url: http://relay.lan:12346
      token: ${CODDY_TEST_RELAY_TOKEN}
`)
	if got := live.HTTPServer.Remotes[0].Token; got != "relay-client" {
		t.Fatalf("remote token = %q, want the environment's value", got)
	}
	got := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 41
	})
	if !strings.Contains(got, "token: ${CODDY_TEST_RELAY_TOKEN}") || strings.Contains(got, "relay-client") {
		t.Errorf("the save wrote the remote's token instead of its reference:\n%s", got)
	}
	if strings.Contains(raw, "max_turns: 41") || !strings.Contains(got, "max_turns: 41") {
		t.Errorf("the edit next to the remote did not land:\n%s", got)
	}
}

// A value the operator changed is written the way they typed it, in a single value and
// in a list alike; the values around it keep their spelling.
func TestSettingsSaveWritesAChangedPathAsTyped(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	got := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "memory")["dir"] = "/srv/memory"
		dirs := object(t, doc, "skills")["dirs"].([]any)
		dirs[1] = "/srv/skills"
	})
	want := strings.NewReplacer(
		"dir: ${CODDY_HOME}/memory", "dir: "+filepath.Clean("/srv/memory"),
		"- ${CODDY_HOME}/skills", "- /srv/skills",
	).Replace(raw)
	if got != want {
		t.Errorf("saved config:\n%s\nwant:\n%s", got, want)
	}
}

// Entries of a list of values are matched by what their spelling loads as, not by
// their position or their text, so removing one and adding another leaves the
// spelling of the rest alone.
func TestSettingsSaveKeepsSpellingsAroundAnAddedAndARemovedListEntry(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	got := saveFromSettings(t, live, func(doc map[string]any) {
		skills := object(t, doc, "skills")
		dirs := skills["dirs"].([]any)
		skills["dirs"] = append(append([]any{}, dirs[1:]...), "/srv/extra")
	})
	want := strings.NewReplacer(
		"    - ~/.agents/skills\n", "",
		"    - ${CODDY_TEST_TEAM}/skills\n", "    - ${CODDY_TEST_TEAM}/skills\n    - /srv/extra\n",
	).Replace(raw)
	if got != want {
		t.Errorf("saved config:\n%s\nwant:\n%s", got, want)
	}
}

// A list entry is written with the fields its previous version named and the ones the
// operator set, not with a zero for every field of the struct; a field the operator
// wrote stays even at its zero, and an entry the file did not have yet is written whole.
func TestSettingsSaveLeavesOutFieldsAListEntryNeverNamed(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	got := saveFromSettings(t, live, func(doc map[string]any) {
		models := doc["models"].([]any)
		models[1].(map[string]any)["max_tokens"] = 2048
		doc["providers"] = append(doc["providers"].([]any), map[string]any{
			"name": "third", "type": "openai", "api_key": "k3",
		})
	})
	for _, want := range []string{
		"  - model: local/qwen\n    max_tokens: 4096\n  - model: spare/tiny\n",
		"  - model: spare/tiny\n    max_tokens: 2048\n    multimodal: false\nagent:\n",
		"  - name: spare\n    type: openai\n    api_key: \"sk-spare\" # rotated monthly\n  - name: third\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("saved config lacks %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, raw[strings.Index(raw, "agent:\n"):]) {
		t.Errorf("the save rewrote sections it did not touch:\n%s", got)
	}
}

// coddy serve adjusts the configuration it runs: it spells out the relay's listen
// address and applies its flags over the file. The settings screen is served that live
// configuration, and a value it sends back unchanged is not an edit, so the file keeps
// its own - and when the operator does change one, that change is written.
func TestSettingsSaveKeepsTheFileValueOfWhatTheProcessChanged(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	live.Swarm.Host = live.Swarm.EffectiveHost()
	live.Logger.Level = LogLevelDebug
	if got := saveFromSettings(t, live, nil); got != raw {
		t.Errorf("a save wrote what the process changed into the file:\n%s\nwant it as it was:\n%s", got, raw)
	}

	got := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "swarm")["host"] = "127.0.0.1"
	})
	if !strings.HasSuffix(got, "swarm:\n  host: 127.0.0.1\n") {
		t.Errorf("the relay address the operator set was not written:\n%s", got)
	}
}

// A secret the process took from its environment or its flags - a relay pairing token
// here - reaches the live configuration, and GET /coddy/config does not return it; the
// save restores it from the live configuration so that it is not lost. It must not be
// written into a file that never had it.
func TestSettingsSaveDoesNotWriteAPairingTokenTheFileNeverHad(t *testing.T) {
	live, _ := settingsSaveFixture(t, spelledConfig)
	live.Swarm.PairingTokens = append(live.Swarm.PairingTokens, "tok-from-the-environment")
	if got := saveFromSettings(t, live, nil); strings.Contains(got, "tok-from-the-environment") {
		t.Errorf("a save wrote the pairing token of the environment into the file:\n%s", got)
	}
}

// The file changed on disk after the settings screen read the configuration. The save
// writes the operator's edit and leaves the value they did not touch as the file now
// has it, instead of putting back what the form was served.
func TestSettingsSaveKeepsAnOutsideEditOfAValueTheFormDidNotTouch(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	onDisk := strings.Replace(raw, "max_turns: 40", "max_turns: 60", 1)
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(onDisk), 0o600); err != nil {
		t.Fatal(err)
	}
	got := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "memory")["dir"] = "/srv/memory"
	})
	want := strings.Replace(onDisk, "dir: ${CODDY_HOME}/memory", "dir: "+filepath.Clean("/srv/memory"), 1)
	if got != want {
		t.Errorf("saved config:\n%s\nwant:\n%s", got, want)
	}
}

// Two entries that load as one directory keep their own spelling in their own place.
func TestSettingsSaveKeepsTwoSpellingsOfOneDirectoryInPlace(t *testing.T) {
	live, raw := settingsSaveFixture(t, "skills:\n  dirs:\n    - ${CODDY_HOME}/skills\n    - {{home}}/skills\n")
	if got := saveFromSettings(t, live, nil); got != "# yaml-language-server: $schema=https://coddy.dev/config.schema.json\n"+raw {
		t.Errorf("saved config:\n%s\nwant the entries as they were:\n%s", got, raw)
	}
}

// When the file on disk no longer loads (a hand edit broke another section), the save
// cannot ask the loader what a spelling stands for. A ${CODDY_HOME} path still keeps
// its spelling: the home is the one of Paths, whether or not CODDY_HOME is in the
// environment.
func TestSettingsSaveKeepsCODDYHomeWhenThePreviousFileDoesNotLoad(t *testing.T) {
	t.Setenv(EnvCODDYHome, "")
	paths := Paths{Home: t.TempDir()}
	cfg, err := parseValidateYAMLBytes(expandConfigBody("memory:\n  dir: ${CODDY_HOME}/memory\n", paths), paths)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	existing := "memory:\n  dir: ${CODDY_HOME}/memory\nlogger:\n  level: shout\n"
	if _, err := parseValidateYAMLBytes(expandConfigBody(existing, paths), paths); err == nil {
		t.Fatal("the previous file must fail to load for this case")
	}
	saved := rewrite(t, cfg, existing)
	if !strings.Contains(saved, "dir: ${CODDY_HOME}/memory") {
		t.Errorf("saved config expanded ${CODDY_HOME}:\n%s", saved)
	}
}

// A file that no longer loads - a hand edit broke a section after the process read it -
// or is gone altogether says nothing a save could keep. The save writes the configuration
// the server runs, whole, as it always did: restoring "what the file says" would write
// the defaults of an empty document over everything the server still holds. What the
// broken file still spells with ${CODDY_HOME} or ~ keeps that spelling.
func TestSettingsSaveOverAFileThatDoesNotLoadWritesTheRunningConfig(t *testing.T) {
	for name, onDisk := range map[string]func(raw string) string{
		"broken": func(raw string) string {
			return strings.Replace(raw, "logger:\n", "logger:\n  level: shout\n", 1)
		},
		"missing": func(string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			live, raw := settingsSaveFixture(t, spelledConfig)
			live.Swarm.Host = live.Swarm.EffectiveHost()
			disk := onDisk(raw)
			if disk == "" {
				if err := os.Remove(live.Paths.ConfigPath); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := parseValidateYAMLBytes(expandConfigBody(disk, live.Paths), live.Paths); err == nil {
					t.Fatal("the edited file must fail to load for this case")
				}
				if err := os.WriteFile(live.Paths.ConfigPath, []byte(disk), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := saveFromSettings(t, live, nil)
			for _, want := range []string{"name: local", "name: spare", "model: local/qwen", "model: spare/tiny", "max_turns: 40"} {
				if !strings.Contains(got, want) {
					t.Errorf("the save lost %q of the running config:\n%s", want, got)
				}
			}
			if disk != "" {
				for _, want := range []string{"dir: ${CODDY_HOME}/memory", "- ~/.agents/skills", "- ${CODDY_HOME}/skills"} {
					if !strings.Contains(got, want) {
						t.Errorf("the save over a broken file lost the spelling %q:\n%s", want, got)
					}
				}
			}
		})
	}
}

// A reference in a field that is not a string - an integer, a boolean - is a string in
// the file that loads as a number or a flag. It keeps that spelling too, not an explicit
// !!int or !!bool tag in front of it. (Quoted, such a reference would load as a string
// and the field would refuse it, so only the bare form exists.)
func TestSettingsSaveKeepsReferencesInNumberAndBooleanFields(t *testing.T) {
	t.Setenv("CODDY_TEST_TURNS", "40")
	t.Setenv("CODDY_TEST_WAIT", "true")
	withTyped := strings.Replace(spelledConfig, "  max_turns: 40\n",
		"  max_turns: ${CODDY_TEST_TURNS}\n  wait_for_limit_reset: ${CODDY_TEST_WAIT}\n", 1)
	live, raw := settingsSaveFixture(t, withTyped)
	if live.Agent.MaxTurns != 40 || !live.Agent.WaitForLimitReset {
		t.Fatalf("the references did not load: max_turns=%d wait=%v", live.Agent.MaxTurns, live.Agent.WaitForLimitReset)
	}
	if got := saveFromSettings(t, live, nil); got != raw {
		t.Errorf("a save without edits rewrote the typed references:\n%s\nwant it as it was:\n%s", got, raw)
	}
}

// An empty list the loader fills with its defaults (hooks.files: [] reads as the
// operator's hooks.json) is still an empty list in the file after a save that did not
// touch it.
func TestSettingsSaveKeepsAListTheLoaderFillsIn(t *testing.T) {
	// hooks.files: an empty list the loader fills with its defaults
	// (skills.dirs, subagents.dirs and instructions.files no longer are such
	// lists: what they used to default to is read beside them).
	withEmpty := strings.Replace(spelledConfig,
		"hooks:\n  files:\n    - ${CODDY_HOME}/hooks.json\n",
		"hooks:\n  files: []\n", 1)
	live, raw := settingsSaveFixture(t, withEmpty)
	if len(live.Hooks.Files) == 0 {
		t.Fatal("the loader no longer fills an empty hooks.files; this case needs another list")
	}
	if got := saveFromSettings(t, live, nil); got != raw {
		t.Errorf("a save without edits filled in the empty list:\n%s\nwant it as it was:\n%s", got, raw)
	}
}

// A provider renamed on the screen matches no entry of the file by name, and the note
// written about the old one does not follow it. Its place in the list still says which
// entry it was: the key it takes from the environment stays a reference instead of being
// written out resolved, its quotes stay, and the fields it never named stay out. The
// models renamed with it keep theirs the same way.
func TestSettingsSaveKeepsTheSpellingOfARenamedListEntry(t *testing.T) {
	live, raw := settingsSaveFixture(t, spelledConfig)
	got := saveFromSettings(t, live, func(doc map[string]any) {
		providers := doc["providers"].([]any)
		providers[0].(map[string]any)["name"] = "primary"
		providers[1].(map[string]any)["name"] = "backup"
		models := doc["models"].([]any)
		models[0].(map[string]any)["model"] = "primary/qwen"
		models[1].(map[string]any)["model"] = "backup/tiny"
		object(t, doc, "agent")["model"] = "primary/qwen"
	})
	want := strings.NewReplacer(
		"  - name: local\n", "  - name: primary\n",
		"  - name: spare\n", "  - name: backup\n",
		`    api_key: "sk-spare" # rotated monthly`+"\n", `    api_key: "sk-spare"`+"\n",
		"  - model: local/qwen\n", "  - model: primary/qwen\n",
		"  - model: spare/tiny\n", "  - model: backup/tiny\n",
		"agent:\n  model: local/qwen\n", "agent:\n  model: primary/qwen\n",
	).Replace(raw)
	if got != want {
		t.Errorf("saved config:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "sk-local") {
		t.Errorf("a rename wrote the key of the environment into the file:\n%s", got)
	}
}

// Another save landed between this client's read and its save. The fields the client
// did not touch are measured against what it read, not against the configuration now
// live, so they keep what the file says now instead of putting back what the client
// was shown; the field it changed is written.
func TestSettingsSaveKeepsWhatAnotherSaveWroteAfterTheRead(t *testing.T) {
	read, raw := settingsSaveFixture(t, spelledConfig)
	stale, err := json.Marshal(ConfigToJSONDTO(read))
	if err != nil {
		t.Fatal(err)
	}

	// Someone else raises max_turns and the server reloads.
	onDisk := strings.Replace(raw, "max_turns: 40", "max_turns: 60", 1)
	if err := os.WriteFile(read.Paths.ConfigPath, []byte(onDisk), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := LoadWithPaths(read.Paths)
	if err != nil {
		t.Fatal(err)
	}

	var doc map[string]any
	if err := json.Unmarshal(stale, &doc); err != nil {
		t.Fatal(err)
	}
	object(t, doc, "memory")["dir"] = "/srv/memory"
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseConfigJSONPreservingSecrets(body, live.Paths, live)
	if err != nil {
		t.Fatal(err)
	}
	out, err := MarshalConfigYAMLForEdit(next, read, live, live.Paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(onDisk, "dir: ${CODDY_HOME}/memory", "dir: "+filepath.Clean("/srv/memory"), 1)
	if string(out) != want {
		t.Errorf("saved config:\n%s\nwant:\n%s", out, want)
	}
}

// tools.http_request.default_headers is a map the form edits row by row. A save
// without edits leaves it as written - the order, the quotes and a header left
// empty on purpose - and a save that changes, removes and adds headers writes
// exactly that, the untouched headers staying where they were.
func TestSettingsSaveEditsTheDefaultHeaders(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
tools:
  http_request:
    default_headers:
      X-Client: coddy-lab
      User-Agent: ""
      Accept: application/json
`
	live, raw := settingsSaveFixture(t, raw)
	if got := saveFromSettings(t, live, nil); got != raw {
		t.Errorf("a save without edits rewrote the headers:\n%s\nwant:\n%s", got, raw)
	}
	got := saveFromSettings(t, live, func(doc map[string]any) {
		headers, ok := object(t, object(t, doc, "tools"), "http_request")["default_headers"].(map[string]any)
		if !ok {
			t.Fatalf("the served document has no default_headers map: %#v", doc["tools"])
		}
		headers["Accept"] = "application/manifest+json"
		delete(headers, "X-Client")
		headers["X-Trace"] = "abc-123"
	})
	var saved struct {
		Tools struct {
			HTTPRequest struct {
				DefaultHeaders map[string]string `yaml:"default_headers"`
			} `yaml:"http_request"`
		} `yaml:"tools"`
	}
	if err := yaml.Unmarshal([]byte(got), &saved); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"User-Agent": "", "Accept": "application/manifest+json", "X-Trace": "abc-123"}
	if !reflect.DeepEqual(saved.Tools.HTTPRequest.DefaultHeaders, want) {
		t.Fatalf("saved headers %v, want %v:\n%s", saved.Tools.HTTPRequest.DefaultHeaders, want, got)
	}
	if strings.Index(got, "User-Agent") > strings.Index(got, "Accept") {
		t.Errorf("the save reordered the headers the form left in place:\n%s", got)
	}
}

// The headers of a map the form was served can change on disk before the save:
// another save or config_set adds one, or removes one. A save that did not touch
// them leaves them as the file has them - the added one stays, the removed one
// stays removed - and an edit the form did make still wins.
func TestSettingsSaveKeepsHeadersSomebodyElseAddedOrRemoved(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
tools:
  http_request:
    default_headers:
      Accept: application/json
      X-Old: gone-soon
`
	live, raw := settingsSaveFixture(t, raw)
	onDisk := strings.Replace(raw, "      X-Old: gone-soon\n", "      X-Trace: abc-123\n", 1)
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(onDisk), 0o600); err != nil {
		t.Fatal(err)
	}
	headersOf := func(saved string) map[string]string {
		t.Helper()
		var doc struct {
			Tools struct {
				HTTPRequest struct {
					DefaultHeaders map[string]string `yaml:"default_headers"`
				} `yaml:"http_request"`
			} `yaml:"tools"`
		}
		if err := yaml.Unmarshal([]byte(saved), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Tools.HTTPRequest.DefaultHeaders
	}

	untouched := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, doc, "agent")["max_turns"] = 7
	})
	if got, want := headersOf(untouched), map[string]string{"Accept": "application/json", "X-Trace": "abc-123"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a save that did not touch the headers wrote %v, want the file's %v:\n%s", got, want, untouched)
	}

	edited := saveFromSettings(t, live, func(doc map[string]any) {
		headers := object(t, object(t, doc, "tools"), "http_request")["default_headers"].(map[string]any)
		headers["X-Old"] = "edited"
	})
	if got, want := headersOf(edited), map[string]string{"Accept": "application/json", "X-Trace": "abc-123", "X-Old": "edited"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a save that edited a header removed since wrote %v, want %v:\n%s", got, want, edited)
	}
}

// The same merge holds when a map empties or appears on one side: a form that
// removed the last header it was served keeps a header written on disk since,
// and a form that adds the first header of a map keeps one written on disk since.
func TestSettingsSaveMergesHeadersAcrossAnEmptyMap(t *testing.T) {
	headersOf := func(saved string) map[string]string {
		t.Helper()
		var doc struct {
			Tools struct {
				HTTPRequest struct {
					DefaultHeaders map[string]string `yaml:"default_headers"`
				} `yaml:"http_request"`
			} `yaml:"tools"`
		}
		if err := yaml.Unmarshal([]byte(saved), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Tools.HTTPRequest.DefaultHeaders
	}
	const modeline = "# yaml-language-server: $schema=https://coddy.dev/config.schema.json\n"

	live, raw := settingsSaveFixture(t, modeline+"tools:\n  http_request:\n    default_headers:\n      X-Old: gone-soon\n")
	onDisk := strings.Replace(raw, "      X-Old: gone-soon\n", "      X-Old: gone-soon\n      X-New: added\n", 1)
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(onDisk), 0o600); err != nil {
		t.Fatal(err)
	}
	emptied := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, object(t, doc, "tools"), "http_request")["default_headers"] = map[string]any{}
	})
	if got, want := headersOf(emptied), map[string]string{"X-New": "added"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a form that removed its last header wrote %v, want %v:\n%s", got, want, emptied)
	}

	live, raw = settingsSaveFixture(t, modeline+"agent:\n  max_turns: 40\n")
	onDisk = raw + "tools:\n  http_request:\n    default_headers:\n      X-Disk: added\n"
	if err := os.WriteFile(live.Paths.ConfigPath, []byte(onDisk), 0o600); err != nil {
		t.Fatal(err)
	}
	first := saveFromSettings(t, live, func(doc map[string]any) {
		object(t, object(t, doc, "tools"), "http_request")["default_headers"] = map[string]any{"X-Form": "added"}
	})
	if got, want := headersOf(first), map[string]string{"X-Disk": "added", "X-Form": "added"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a form that added the first header wrote %v, want %v:\n%s", got, want, first)
	}
}
