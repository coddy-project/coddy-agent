package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testPathConfig(t *testing.T, body string) Paths {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Paths{Home: dir, CWD: dir, ConfigPath: path}
}

func mustParseUCI(t *testing.T, lines ...string) []UCICommand {
	t.Helper()
	cmds, err := ParseUCICommands(lines)
	if err != nil {
		t.Fatalf("ParseUCICommands(%v): %v", lines, err)
	}
	return cmds
}

func TestParseUCICommandGrammar(t *testing.T) {
	cases := []struct {
		line    string
		want    UCICommand
		wantErr string
	}{
		{line: "set agent.max_turns=20", want: UCICommand{Op: "set", Path: "agent.max_turns", Value: "20"}},
		{line: "set logger.level='debug'", want: UCICommand{Op: "set", Path: "logger.level", Value: "debug"}},
		{line: "add_list skills.dirs=/opt/skills", want: UCICommand{Op: "add_list", Path: "skills.dirs", Value: "/opt/skills"}},
		{line: "del_list skills.dirs=/opt/skills", want: UCICommand{Op: "del_list", Path: "skills.dirs", Value: "/opt/skills"}},
		{line: "delete providers[name=old]", want: UCICommand{Op: "delete", Path: "providers[name=old]"}},
		{line: "set providers[name=a.b].type=openai", want: UCICommand{Op: "set", Path: "providers[name=a.b].type", Value: "openai"}},
		{line: "rename agent.max_turns=x", wantErr: "not supported"},
		{line: "set agent.max_turns", wantErr: "expected"},
		{line: "set =7", wantErr: "path before"},
		{line: "delete providers[name=]", wantErr: "invalid selector"},
		{line: "set", wantErr: "must be"},
	}
	for _, tc := range cases {
		got, err := ParseUCICommand(tc.line)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ParseUCICommand(%q) err = %v, want containing %q", tc.line, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseUCICommand(%q): %v", tc.line, err)
		}
		if got != tc.want {
			t.Fatalf("ParseUCICommand(%q) = %+v, want %+v", tc.line, got, tc.want)
		}
	}
}

func TestCommitUCICommandsSelectorSetAppendAndDelete(t *testing.T) {
	paths := testPathConfig(t, "agent:\n  max_turns: 19\nproviders: []\n")
	cmds := mustParseUCI(t, `set providers[name=local]={"type":"openai","api_key":"test-key","api_base":"http://127.0.0.1:9/v1"}`)
	result, err := CommitUCICommands(paths, cmds)
	if err != nil {
		t.Fatalf("CommitUCICommands set: %v", err)
	}
	if !result.Changed || result.Config.Agent.MaxTurns != 19 {
		t.Fatalf("unrelated config was not preserved: %+v", result.Config.Agent)
	}
	if len(result.Config.Providers) != 1 || result.Config.Providers[0].Name != "local" {
		t.Fatalf("selector did not append the named provider: %+v", result.Config.Providers)
	}

	got, err := ReadConfigPath(paths, "providers[name=local].api_base")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Exists || got.Value != "http://127.0.0.1:9/v1" {
		t.Fatalf("ReadConfigPath = %#v", got)
	}

	snapshot, err := os.ReadFile(PrevConfigPath(paths.ConfigPath))
	if err != nil {
		t.Fatalf("pre-commit snapshot missing: %v", err)
	}
	if !strings.Contains(string(snapshot), "max_turns: 19") || strings.Contains(string(snapshot), "test-key") {
		t.Fatalf("snapshot does not hold the previous config: %q", snapshot)
	}

	if _, err := CommitUCICommands(paths, mustParseUCI(t, "delete providers[name=local]")); err != nil {
		t.Fatalf("CommitUCICommands delete: %v", err)
	}
	reloaded, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Providers) != 0 {
		t.Fatalf("provider selector was not deleted: %+v", reloaded.Providers)
	}
}

func TestCommitUCICommandsListOps(t *testing.T) {
	paths := testPathConfig(t, "skills:\n  dirs:\n    - /opt/a\n")
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "add_list skills.dirs=/opt/b")); err != nil {
		t.Fatal(err)
	}
	got, err := ReadConfigPath(paths, "skills.dirs.1")
	if err != nil || !got.Exists || got.Value != "/opt/b" {
		t.Fatalf("append failed: %#v, %v", got, err)
	}

	if _, err := CommitUCICommands(paths, mustParseUCI(t, "del_list skills.dirs=/opt/a")); err != nil {
		t.Fatal(err)
	}
	got, err = ReadConfigPath(paths, "skills.dirs.0")
	if err != nil || !got.Exists || got.Value != "/opt/b" {
		t.Fatalf("del_list did not remove the entry: %#v, %v", got, err)
	}

	_, err = CommitUCICommands(paths, mustParseUCI(t, "del_list skills.dirs=/missing"))
	if err == nil || !strings.Contains(err.Error(), "no list entry equals") {
		t.Fatalf("del_list of a missing value should fail, got %v", err)
	}
}

func TestCommitUCICommandsStringFieldKeepsLiteralText(t *testing.T) {
	paths := testPathConfig(t, "logger:\n  level: info\n")
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "set logger.level=debug")); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Logger.Level != "debug" {
		t.Fatalf("logger.level = %q", cfg.Logger.Level)
	}
}

func TestReadConfigPathRedactsTheBraveSearchKey(t *testing.T) {
	// config_get hands its answer to the model; a search API key is as much a
	// credential as a provider's api_key and must not reach it.
	paths := testPathConfig(t, "tools:\n  websearch:\n    engines: [brave]\n    brave_api_key: BSA-secret\n")
	for _, key := range []string{"tools.websearch", "tools.websearch.brave_api_key"} {
		got, err := ReadConfigPath(paths, key)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got.Value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "BSA-secret") || !got.Redacted {
			t.Fatalf("config_get %s leaked the Brave key: %s", key, encoded)
		}
	}
}

func TestReadConfigPathRedactsSecrets(t *testing.T) {
	paths := testPathConfig(t, `providers:
  - name: openai
    type: openai
    api_key: sk-secret
tools:
  websearch:
    brave_api_key: brave-secret
httpserver:
  auth_token: http-secret
`)
	for _, root := range []string{"/", "."} {
		got, err := ReadConfigPath(paths, root)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got.Value)
		if err != nil {
			t.Fatal(err)
		}
		text := string(encoded)
		for _, secret := range []string{"sk-secret", "brave-secret", "http-secret"} {
			if strings.Contains(text, secret) {
				t.Fatalf("config_get leaked %q in %s", secret, text)
			}
		}
		if !got.Redacted || strings.Count(text, "redacted") != 3 {
			t.Fatalf("redaction metadata/value missing: %+v %s", got, text)
		}
	}
}

// TestReadConfigPathShowsProxyKeywords checks that config_get hides a proxy
// URL, which may carry credentials, but shows the keywords a provider's route
// is set with, so the model can tell a row that connects directly.
func TestReadConfigPathShowsProxyKeywords(t *testing.T) {
	paths := testPathConfig(t, `providers:
  - name: local
    type: openai
    proxy: none
  - name: corp
    type: openai
    proxy: http://user:proxy-secret@10.0.0.2:3128
`)
	got, err := ReadConfigPath(paths, "providers")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got.Value)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if strings.Contains(text, "proxy-secret") || !got.Redacted {
		t.Fatalf("config_get leaked the proxy URL: %s", text)
	}
	if !strings.Contains(text, `"proxy":"none"`) {
		t.Fatalf("config_get hid the none keyword: %s", text)
	}
	one, err := ReadConfigPath(paths, "providers.0.proxy")
	if err != nil {
		t.Fatal(err)
	}
	if one.Value != "none" || one.Redacted {
		t.Fatalf("config_get providers.0.proxy = %+v, want none unredacted", one)
	}
}

func TestCommitRejectsUnknownSchemaPathWithoutWriting(t *testing.T) {
	const original = "agent:\n  max_turns: 13\n"
	paths := testPathConfig(t, original)
	_, err := CommitUCICommands(paths, mustParseUCI(t, "set providers[name=demo].unknown=true"))
	if err == nil || !strings.Contains(err.Error(), "unknown config path segment") {
		t.Fatalf("unexpected error: %v", err)
	}
	raw, readErr := os.ReadFile(paths.ConfigPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(raw) != original {
		t.Fatalf("invalid edit changed config: %q", raw)
	}
	if _, err := os.Stat(PrevConfigPath(paths.ConfigPath)); !os.IsNotExist(err) {
		t.Fatalf("failed commit left a snapshot, stat err = %v", err)
	}
}

func TestUCICommandRedactedString(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{line: "set providers.0.api_key=sk-secret", want: "set providers.0.api_key=<redacted>"},
		{line: "set providers.0.api_key_command=vault read key", want: "set providers.0.api_key_command=<redacted>"},
		{line: "set providers[name=x].api_key=tok-123", want: "set providers[name=x].api_key=<redacted>"},
		{line: "set httpserver.auth_token='t0p'", want: "set httpserver.auth_token=<redacted>"},
		{line: "set tools.websearch.brave_api_key=BSA-secret", want: "set tools.websearch.brave_api_key=<redacted>"},
		{line: "add_list skills.dirs=/opt/skills", want: "add_list skills.dirs=/opt/skills"},
		{line: "delete providers[name=x]", want: "delete providers[name=x]"},
		{line: "delete providers[api_key=tok-secret]", want: "delete providers[api_key=<redacted>]"},
		{line: "set providers[api_key=tok-secret].name=renamed", want: "set providers[api_key=<redacted>].name=renamed"},
		{line: "set providers[api_key=tok-secret].api_key=new-secret", want: "set providers[api_key=<redacted>].api_key=<redacted>"},
		{line: "set agent.max_turns=20", want: "set agent.max_turns=20"},
		// A proxy keyword is no secret: the prompt shows what is being set.
		{line: "set providers.0.proxy=none", want: "set providers.0.proxy=none"},
		{line: "set providers[name=corp].proxy=inherit", want: "set providers[name=corp].proxy=inherit"},
		{line: "set providers.0.proxy=http://user:pass@10.0.0.2:3128", want: "set providers.0.proxy=<redacted>"},
	}
	for _, tc := range cases {
		cmd, err := ParseUCICommand(tc.line)
		if err != nil {
			t.Fatalf("ParseUCICommand(%q): %v", tc.line, err)
		}
		if got := cmd.RedactedString(); got != tc.want {
			t.Fatalf("RedactedString(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}

	// Secrets embedded in a JSON object value are masked field by field.
	cmd, err := ParseUCICommand(`set providers[name=x]={"type":"openai","api_key":"tok-embedded"}`)
	if err != nil {
		t.Fatal(err)
	}
	got := cmd.RedactedString()
	if strings.Contains(got, "tok-embedded") || !strings.Contains(got, "<redacted>") || !strings.Contains(got, "openai") {
		t.Fatalf("embedded secret not masked: %q", got)
	}
}

func TestMissingSecretListValueIsNotReturnedInError(t *testing.T) {
	paths := testPathConfig(t, "swarm:\n  pairing_tokens: [present]\n")
	_, err := CommitUCICommands(paths, mustParseUCI(t, "del_list swarm.pairing_tokens=missing-secret"))
	if err == nil || strings.Contains(err.Error(), "missing-secret") || !strings.Contains(err.Error(), RedactedValue) {
		t.Fatalf("secret list deletion error = %v", err)
	}
}

func TestFirstCommitIntoMissingFileWritesSnapshotForRollback(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{Home: dir, CWD: dir, ConfigPath: filepath.Join(dir, "config.yaml")}
	commit, err := CommitUCICommands(paths, mustParseUCI(t, "set agent.max_turns=9"))
	if err != nil {
		t.Fatal(err)
	}
	if commit.Config.Agent.MaxTurns != 9 {
		t.Fatalf("first commit did not apply: %+v", commit.Config.Agent)
	}
	snapshot, err := os.ReadFile(PrevConfigPath(paths.ConfigPath))
	if err != nil {
		t.Fatalf("first commit must leave a snapshot: %v", err)
	}
	if len(snapshot) != 0 {
		t.Fatalf("snapshot of a missing file should be empty, got %q", snapshot)
	}

	rollback, err := RollbackConfigFromSnapshot(paths)
	if err != nil {
		t.Fatalf("rollback after first commit: %v", err)
	}
	if rollback.Config.Agent.MaxTurns == 9 {
		t.Fatal("rollback did not return to the pre-commit defaults")
	}
	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 0 {
		t.Fatalf("restored config should be the empty pre-commit document, got %q", raw)
	}
}

func TestCommitRollbackRestoresMissingFile(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{Home: dir, CWD: dir, ConfigPath: filepath.Join(dir, "config.yaml")}
	result, err := CommitUCICommands(paths, mustParseUCI(t, "set agent.max_turns=9"))
	if err != nil {
		t.Fatal(err)
	}
	if err := result.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.ConfigPath); !os.IsNotExist(err) {
		t.Fatalf("rollback should remove newly created config, stat err = %v", err)
	}
	if _, err := os.Stat(PrevConfigPath(paths.ConfigPath)); !os.IsNotExist(err) {
		t.Fatalf("rollback should not leave a snapshot, stat err = %v", err)
	}
}

func TestDeleteMissingSelectorErrorsWithoutWriting(t *testing.T) {
	const original = "agent:\n  max_turns: 13\n"
	paths := testPathConfig(t, original)
	_, err := CommitUCICommands(paths, mustParseUCI(t, "delete providers[name=missing]"))
	if err == nil || !strings.Contains(err.Error(), "path does not exist") {
		t.Fatalf("deleting a missing selector should error, got %v", err)
	}
	raw, readErr := os.ReadFile(paths.ConfigPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(raw) != original {
		t.Fatalf("failed delete changed config: %q", raw)
	}
}

func TestRollbackConfigFromSnapshotSwaps(t *testing.T) {
	const original = "agent:\n  max_turns: 13\n"
	paths := testPathConfig(t, original)
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "set agent.max_turns=20")); err != nil {
		t.Fatal(err)
	}

	rollback, err := RollbackConfigFromSnapshot(paths)
	if err != nil {
		t.Fatal(err)
	}
	if rollback.Config.Agent.MaxTurns != 13 {
		t.Fatalf("rollback restored max_turns = %d, want 13", rollback.Config.Agent.MaxTurns)
	}
	// The replaced config swaps into the snapshot slot, so a second rollback
	// brings the committed change back.
	again, err := RollbackConfigFromSnapshot(paths)
	if err != nil {
		t.Fatal(err)
	}
	if again.Config.Agent.MaxTurns != 20 {
		t.Fatalf("second rollback restored max_turns = %d, want 20", again.Config.Agent.MaxTurns)
	}
}

// The transaction functions roll their files back on internal failures while
// still holding configPathWriteMu, so the helper they use must never try to
// take that non-reentrant mutex again. Calling it under a held lock would
// deadlock (and time the test run out) if the helper regressed to locking.
func TestInternalRollbackHelpersRunUnderHeldWriteLock(t *testing.T) {
	paths := testPathConfig(t, "agent:\n  max_turns: 13\n")
	commit, err := CommitUCICommands(paths, mustParseUCI(t, "set agent.max_turns=20"))
	if err != nil {
		t.Fatal(err)
	}
	configPathWriteMu.Lock()
	err = commit.rollbackLocked()
	configPathWriteMu.Unlock()
	if err != nil {
		t.Fatalf("commit rollbackLocked: %v", err)
	}
	if got := maxTurnsOf(t, paths); got != 13 {
		t.Fatalf("commit rollback restored max_turns = %d, want 13", got)
	}

	if _, err := CommitUCICommands(paths, mustParseUCI(t, "set agent.max_turns=20")); err != nil {
		t.Fatal(err)
	}
	rollback, err := RollbackConfigFromSnapshot(paths)
	if err != nil {
		t.Fatal(err)
	}
	configPathWriteMu.Lock()
	err = rollback.rollbackLocked()
	configPathWriteMu.Unlock()
	if err != nil {
		t.Fatalf("snapshot rollbackLocked: %v", err)
	}
	if got := maxTurnsOf(t, paths); got != 20 {
		t.Fatalf("snapshot rollback undo restored max_turns = %d, want 20", got)
	}
}

func maxTurnsOf(t *testing.T, paths Paths) int {
	t.Helper()
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Agent.MaxTurns
}

// The whole transaction - disk mutation plus runtime application - must run
// under one lock. If a second writer could squeeze in between another
// transaction's file write and its runtime install, the process could end up
// running a config that no longer matches the file.
func TestConfigWritersSerializeFileAndRuntimeApplication(t *testing.T) {
	paths := testPathConfig(t, "agent:\n  max_turns: 1\n")

	installed := ""
	install := func() {
		raw, err := os.ReadFile(paths.ConfigPath)
		if err != nil {
			t.Errorf("read config during install: %v", err)
			return
		}
		installed = string(raw)
	}

	cmds := mustParseUCI(t, "set agent.max_turns=2")
	inReload := make(chan struct{})
	release := make(chan struct{})
	commitDone := make(chan error, 1)
	go func() {
		_, _, err := CommitUCICommandsAndReload(paths, cmds, func() ([]string, error) {
			close(inReload)
			<-release
			install()
			return nil, nil
		})
		commitDone <- err
	}()
	// The commit transaction wrote the file and is paused mid-reload, still
	// holding the config file lock.
	<-inReload

	putDone := make(chan error, 1)
	go func() {
		putDone <- WithConfigFileLock(func() error {
			if err := AtomicWriteConfigYAML(paths.ConfigPath, []byte("agent:\n  max_turns: 3\n")); err != nil {
				return err
			}
			install()
			return nil
		})
	}()
	select {
	case err := <-putDone:
		t.Fatalf("second writer entered while the commit transaction still held the lock (it returned %v)", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	if err := <-commitDone; err != nil {
		t.Fatal(err)
	}
	if err := <-putDone; err != nil {
		t.Fatal(err)
	}
	final, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if installed != string(final) {
		t.Fatalf("runtime installed %q but the file holds %q", installed, final)
	}
	if !strings.Contains(installed, "max_turns: 3") {
		t.Fatalf("final installed config should be the second writer's: %q", installed)
	}
}

func TestRollbackConfigWithoutSnapshotErrors(t *testing.T) {
	paths := testPathConfig(t, "agent:\n  max_turns: 13\n")
	_, err := RollbackConfigFromSnapshot(paths)
	if err == nil || !strings.Contains(err.Error(), "nothing to roll back to") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDryRunUCICommandsLeavesFileUntouched(t *testing.T) {
	const original = "agent:\n  max_turns: 13\n"
	paths := testPathConfig(t, original)
	if err := DryRunUCICommands(paths, mustParseUCI(t, "set agent.max_turns=20")); err != nil {
		t.Fatal(err)
	}
	if err := DryRunUCICommands(paths, mustParseUCI(t, "set agent.max_turns=not-a-number")); err == nil {
		t.Fatal("invalid value should fail the dry run")
	}
	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("dry run changed config: %q", raw)
	}
}

// A login that publishes a catalog into a config that does not exist yet
// must leave a file a person can read: block style, and integers written as
// integers however large (1048576, not 1.048576e+06, which the schema check
// then flags on every model).
func TestCommitUCICommandsFreshConfigIsBlockStyleWithIntegers(t *testing.T) {
	paths := testPathConfig(t, "")
	cmds := []UCICommand{
		{Op: UCIOpSet, Path: "providers[name=devin]", Value: `{"name":"devin","type":"devin"}`},
		{Op: UCIOpSet, Path: "models[model=devin/fam]", Value: `{"model":"devin/fam","max_context_tokens":1048576,"reasoning_levels":["low","high"]}`},
		{Op: UCIOpSet, Path: "agent.model", Value: "devin/fam"},
	}
	if _, err := CommitUCICommands(paths, cmds); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "max_context_tokens: 1048576\n") {
		t.Fatalf("large integer not written as an integer:\n%s", text)
	}
	if strings.Contains(text, "{providers:") || !strings.Contains(text, "\nproviders:\n") {
		t.Fatalf("fresh config is not in block style:\n%s", text)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if m := cfg.FindModelEntry("devin/fam"); m == nil || m.MaxContextTokens != 1048576 {
		t.Fatalf("model = %+v", m)
	}
}

// Every value of tools.http_request.default_headers goes to every destination
// the tool reaches, and one of them may be a credential: config_get shows the
// model which headers are configured, never what they carry, the way it treats
// the header values of an MCP server.
func TestReadConfigPathRedactsDefaultHeaderValues(t *testing.T) {
	paths := testPathConfig(t, "tools:\n  http_request:\n    default_headers:\n      Authorization: Bearer t0p-secret\n      User-Agent: probe/2\n")
	for _, key := range []string{".", "tools.http_request", "tools.http_request.default_headers", "tools.http_request.default_headers.Authorization"} {
		got, err := ReadConfigPath(paths, key)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got.Value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "t0p-secret") || strings.Contains(string(encoded), "probe/2") || !got.Redacted {
			t.Fatalf("config_get %s showed a header value: %s", key, encoded)
		}
		if key != "tools.http_request.default_headers.Authorization" && !strings.Contains(string(encoded), "Authorization") {
			t.Fatalf("config_get %s hid which headers are configured: %s", key, encoded)
		}
	}
}

// An empty default header is no secret: config_get shows the model that the
// header is left out rather than a placeholder a credential would get.
func TestReadConfigPathShowsAnEmptyDefaultHeader(t *testing.T) {
	paths := testPathConfig(t, "tools:\n  http_request:\n    default_headers:\n      User-Agent: \"\"\n      Authorization: Bearer t0p-secret\n")
	got, err := ReadConfigPath(paths, "tools.http_request.default_headers")
	if err != nil {
		t.Fatal(err)
	}
	headers, ok := got.Value.(map[string]interface{})
	if !ok {
		t.Fatalf("value = %#v", got.Value)
	}
	if headers["User-Agent"] != "" || headers["Authorization"] != RedactedValue {
		t.Fatalf("config_get showed %v, want the empty User-Agent as it is and Authorization hidden", headers)
	}
}

// A header is a key of a map, not a field of a struct: config_set addresses it
// by its name, sets it, and deletes it again, and the staged command names the
// header without its value.
func TestCommitUCICommandsSetsAndDeletesADefaultHeader(t *testing.T) {
	paths := testPathConfig(t, "logger:\n  level: info\n")
	cmds := mustParseUCI(t, "set tools.http_request.default_headers.User-Agent=Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0.0.0")
	if shown := cmds[0].RedactedString(); strings.Contains(shown, "Mozilla") || !strings.Contains(shown, "default_headers.User-Agent") {
		t.Errorf("the staged command reads %q", shown)
	}
	if _, err := CommitUCICommands(paths, cmds); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Tools.HTTPRequest.DefaultHeaders["User-Agent"]; got != "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0.0.0" {
		t.Fatalf("User-Agent = %q after the set", got)
	}
	if _, err := CommitUCICommands(paths, mustParseUCI(t, `set tools.http_request.default_headers={"Accept":"application/json","User-Agent":"probe/2"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "delete tools.http_request.default_headers.User-Agent")); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"Accept": "application/json"}; len(cfg.Tools.HTTPRequest.DefaultHeaders) != 1 || cfg.Tools.HTTPRequest.DefaultHeaders["Accept"] != want["Accept"] {
		t.Fatalf("default headers = %v, want %v", cfg.Tools.HTTPRequest.DefaultHeaders, want)
	}
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "set tools.http_request.default_headers.Host=api.internal")); err == nil {
		t.Fatal("a Host default header was committed")
	}
}

// A key of a map that reads as a number is still a key, not a list position:
// config_get and a staged command hide its value like any other default
// header's, and the positions of a list still drop out of the path.
func TestCommitUCICommandsCreatesNumericChatMapKeys(t *testing.T) {
	for _, chatID := range []string{"-82335173335206", "123"} {
		t.Run(chatID, func(t *testing.T) {
			paths := testPathConfig(t, "logger:\n  level: info\n")
			path := "extensions.channels.max-messenger/main.chats." + chatID + ".access"
			if _, err := CommitUCICommands(paths, mustParseUCI(t, "set "+path+"=allow")); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadWithPaths(paths)
			if err != nil {
				t.Fatal(err)
			}
			chat, ok := cfg.Extensions.Channels["max-messenger/main"].Chats[chatID]
			if !ok || chat.Access != "allow" {
				t.Fatalf("chat %q = %+v, found %v", chatID, chat, ok)
			}
			got, err := ReadConfigPath(paths, path)
			if err != nil || !got.Exists || got.Value != "allow" {
				t.Fatalf("config_get = %+v, err %v", got, err)
			}
		})
	}
}

func TestConfigPathKeysKeepANumericKeyOfAMap(t *testing.T) {
	paths := testPathConfig(t, "tools:\n  http_request:\n    default_headers:\n      \"123\": Bearer t0p-secret\n")
	got, err := ReadConfigPath(paths, "tools.http_request.default_headers.123")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(got.Value)
	if !got.Redacted || strings.Contains(string(encoded), "t0p-secret") {
		t.Fatalf("config_get showed the value of a numeric header: %s", encoded)
	}
	cmds := mustParseUCI(t, "set tools.http_request.default_headers.123=Bearer t0p-secret")
	if shown := cmds[0].RedactedString(); strings.Contains(shown, "t0p-secret") {
		t.Fatalf("the staged command reads %q", shown)
	}
	tokens, err := parseDottedConfigPath("httpserver.remotes.0.headers.1.value")
	if err != nil {
		t.Fatal(err)
	}
	if keys := configPathKeys(tokens); strings.Join(keys, ".") != "httpserver.remotes.headers.value" {
		t.Fatalf("keys of a path through lists = %v", keys)
	}
	// A name where a list wants a position stays in the path, so a secret it
	// names is still judged one.
	tokens, err = parseDottedConfigPath("providers.api_key")
	if err != nil {
		t.Fatal(err)
	}
	if keys := configPathKeys(tokens); !configSecretPath(keys) {
		t.Fatalf("providers.api_key lost its secret shape: %v", keys)
	}
}

// config_get shows <redacted> where a secret stands. Staging that word back is
// no value: a commit that would write it over a secret - a header of
// default_headers, a key - is refused and the secret stays.
func TestCommitRefusesTheRedactedPlaceholderForASecret(t *testing.T) {
	paths := testPathConfig(t, "tools:\n  http_request:\n    default_headers:\n      Authorization: Bearer t0p-secret\n")
	for _, line := range []string{
		"set tools.http_request.default_headers.Authorization=<redacted>",
		`set tools.http_request.default_headers={"Authorization":"<redacted>","Accept":"application/json"}`,
		"set tools.websearch.brave_api_key=<redacted>",
		`set providers[api_key=<redacted>]={"name":"demo","type":"openai"}`,
		"set tools.http_request.default_headers=<redacted>",
	} {
		_, err := CommitUCICommands(paths, mustParseUCI(t, line))
		if err == nil || !strings.Contains(err.Error(), "<redacted>") {
			t.Errorf("%s: error = %v, want a refusal naming the placeholder", line, err)
		}
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Tools.HTTPRequest.DefaultHeaders["Authorization"]; got != "Bearer t0p-secret" {
		t.Fatalf("Authorization = %q after the refused commits", got)
	}
	if _, err := CommitUCICommands(paths, mustParseUCI(t, "set tools.http_request.default_headers.Accept=application/json")); err != nil {
		t.Fatalf("an ordinary value was refused: %v", err)
	}
}

// The exporter's scrape token is a credential: config_get keeps it from the
// model, a staged change shows <redacted> in its place, and the schema check
// never quotes it back.
func TestMetricsTokenIsSecret(t *testing.T) {
	if !configSecretPath([]string{"metrics", "token"}) || configSecretPath([]string{"metrics", "port"}) {
		t.Fatal("metrics.token must be a secret path and metrics.port must not")
	}
	if !isSecretPath("metrics.token") || isSecretPath("metrics.port") {
		t.Fatal("the schema check must hide metrics.token and show metrics.port")
	}

	paths := testPathConfig(t, "metrics:\n  enable: true\n  port: 9100\n  token: scrape-secret\n")
	for _, key := range []string{"metrics", "metrics.token", "."} {
		got, err := ReadConfigPath(paths, key)
		if err != nil {
			t.Fatalf("ReadConfigPath(%q): %v", key, err)
		}
		encoded, err := json.Marshal(got.Value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), "scrape-secret") || !got.Redacted {
			t.Fatalf("config_get %s leaked the metrics token: %s", key, encoded)
		}
	}

	cmd := mustParseUCI(t, "set metrics.token=scrape-secret")[0]
	if got := cmd.RedactedString(); got != "set metrics.token=<redacted>" {
		t.Fatalf("RedactedString() = %q", got)
	}
	if _, err := CommitUCICommands(paths, []UCICommand{cmd}); err != nil {
		t.Fatalf("committing metrics.token: %v", err)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Metrics.Token != "scrape-secret" {
		t.Fatalf("the commit wrote %q", cfg.Metrics.Token)
	}
}

// The environment of an acp provider's agent can hold a credential under
// any name: config_get keeps every value from the model, names readable.
func TestACPEnvValuesAreSecret(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_AUTH_TOKEN", "GITHUB_TOKEN", "HOME"} {
		if !configSecretPath([]string{"providers", "claude", "acp", "env", name}) {
			t.Errorf("providers.claude.acp.env.%s must be a secret path", name)
		}
	}
	if configSecretPath([]string{"providers", "claude", "acp", "command"}) {
		t.Error("providers.claude.acp.command must stay readable")
	}
}
