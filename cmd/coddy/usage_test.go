package main

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

// topLevelCommands is what `coddy <command>` dispatches. The packaging rule ties
// three files to this set - the usage text, the man page and the shell
// completions - and nothing else keeps them together, so the list is asserted
// against all of them here, in both directions: a command the usage text has
// and a completion lacks, and a name a completion still offers after the
// binary stopped answering it (`http` and `gateway` after `serve` took over,
// issue #188), both fail.
//
// Adding a command means adding it below, which then fails until the usage
// text, the man page and the completions carry it too.
var topLevelCommands = []string{
	"acp", "cli", "serve", "desktop", "sessions", "skills", "plugin",
	"mcp", "providers", "rules", "agents", "hooks", "docs", "update", "help",
}

// serveVerbs control a daemon that is already running. They are subcommands of
// `serve` rather than commands of their own, so the top-level assertions above
// say nothing about them - and the same three files still have to carry them.
var serveVerbs = []string{"install", "uninstall", "status", "stop", "restart", "set-password"}

func TestUsageListsEveryCommand(t *testing.T) {
	assertSameSet(t, "the usage text", usageCommands(t), "topLevelCommands", topLevelCommands)
}

func TestPackagingFilesTrackTheCommandSet(t *testing.T) {
	completions := readRepoFile(t, "../../packaging/completions/coddy.bash")
	zsh := readRepoFile(t, "../../packaging/completions/coddy.zsh")
	man := readRepoFile(t, "../../packaging/man/coddy.1")
	usage := usageCommands(t)

	// The bash completion enumerates the commands on one line, and the zsh one
	// in its commands=( ... ) array, so those are the things to assert against
	// - the word appearing anywhere else in the file (a per-command flag case,
	// a comment) proves nothing. Both are compared as sets with the usage
	// text, so a name lingering after its command went is caught as well.
	assertSameSet(t, "packaging/completions/coddy.bash", commandWords(t, completions), "the usage text", usage)
	assertSameSet(t, "packaging/completions/coddy.zsh", zshCommandWords(t, zsh), "the usage text", usage)
	for _, cmd := range usage {
		if !strings.Contains(man, "\n.B "+cmd+"\n") && !strings.Contains(man, "\n.B \""+cmd+" ") && !strings.Contains(man, "\n.BI \""+cmd+" ") {
			t.Errorf("packaging/man/coddy.1 does not document %q", cmd)
		}
	}
}

// usageCommands derives the command set from the usage text itself: the word
// after the program name on every usage line, minus the flag forms and the
// bare invocation. The test binary is the program name here.
func usageCommands(t *testing.T) []string {
	t.Helper()
	var buf bytes.Buffer
	printUsage(&buf)
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), os.Args[0]+" ")
		if !ok {
			continue
		}
		word := strings.Fields(rest)[0]
		if strings.HasPrefix(word, "-") || strings.HasPrefix(word, "(") || slices.Contains(out, word) {
			continue
		}
		out = append(out, word)
	}
	if len(out) == 0 {
		t.Fatal("no command lines found in the usage text")
	}
	return out
}

// assertSameSet reports every name one side has and the other lacks.
func assertSameSet(t *testing.T, gotName string, got []string, wantName string, want []string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s does not offer %q, which %s lists", gotName, w, wantName)
		}
	}
	for _, g := range got {
		if !slices.Contains(want, g) {
			t.Errorf("%s offers %q, which %s does not list", gotName, g, wantName)
		}
	}
}

func TestPackagingFilesTrackTheServeVerbs(t *testing.T) {
	usage := func() string {
		var buf bytes.Buffer
		printUsage(&buf)
		return buf.String()
	}()
	completions := readRepoFile(t, "../../packaging/completions/coddy.bash")
	zsh := readRepoFile(t, "../../packaging/completions/coddy.zsh")
	man := readRepoFile(t, "../../packaging/man/coddy.1")

	// The same both-directions rule the top-level commands hold to: a verb the
	// bash completion still offers after the binary stopped answering it is a
	// user-visible bug, so the serve case of the completion is compared as a
	// set with serveVerbs, not merely checked for containing each of them.
	assertSameSet(t, "the serve case of packaging/completions/coddy.bash",
		serveVerbWords(t, completions), "serveVerbs", serveVerbs)

	for _, verb := range serveVerbs {
		if !strings.Contains(usage, verb) {
			t.Errorf("usage does not mention `serve %s`", verb)
		}
		if !strings.Contains(completions, verb) {
			t.Errorf("packaging/completions/coddy.bash does not offer `serve %s`", verb)
		}
		if !strings.Contains(zsh, verb) {
			t.Errorf("packaging/completions/coddy.zsh does not offer `serve %s`", verb)
		}
		if !strings.Contains(man, "serve "+verb) {
			t.Errorf("packaging/man/coddy.1 does not document `serve %s`", verb)
		}
	}
	// The background form is what the verbs are about, so it is asserted with
	// them rather than left to a reader to notice it went missing.
	for name, body := range map[string]string{
		"the usage text":                   usage,
		"packaging/completions/coddy.bash": completions,
		"packaging/completions/coddy.zsh":  zsh,
		"packaging/man/coddy.1":            man,
	} {
		if !strings.Contains(body, "daemon") {
			t.Errorf("%s does not mention `serve --daemon`", name)
		}
	}
}

// serveVerbWords reads the words of the bash completion's serve) case, leaving
// out the flags: those words are the verbs it offers.
func serveVerbWords(t *testing.T, completions string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(completions, "\n        serve)\n")
	if !ok {
		t.Fatal("packaging/completions/coddy.bash has no serve) case")
	}
	line, _, ok := strings.Cut(rest, "\n")
	if !ok {
		t.Fatal("packaging/completions/coddy.bash: unterminated serve) case")
	}
	_, list, ok := strings.Cut(line, `compgen -W "`)
	if !ok {
		t.Fatalf("the serve) case has no compgen -W list: %s", line)
	}
	list, _, ok = strings.Cut(list, `"`)
	if !ok {
		t.Fatalf("the serve) case has an unterminated compgen -W list: %s", line)
	}
	var out []string
	for _, w := range strings.Fields(list) {
		if !strings.HasPrefix(w, "-") {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		t.Fatal("the serve) case offers no verbs")
	}
	return out
}

// commandWords reads the words of the bash completion's commands= line.
func commandWords(t *testing.T, completions string) []string {
	t.Helper()
	for _, line := range strings.Split(completions, "\n") {
		_, rest, ok := strings.Cut(line, `commands="`)
		if !ok {
			continue
		}
		list, _, ok := strings.Cut(rest, `"`)
		if !ok {
			t.Fatalf("unterminated commands= line: %s", line)
		}
		return strings.Fields(list)
	}
	t.Fatal("packaging/completions/coddy.bash has no commands= line")
	return nil
}

// zshCommandWords reads the 'name:description' entries of the zsh completion's
// commands=( ... ) array.
func zshCommandWords(t *testing.T, zsh string) []string {
	t.Helper()
	_, body, ok := strings.Cut(zsh, "commands=(")
	if !ok {
		t.Fatal("packaging/completions/coddy.zsh has no commands=( array")
	}
	body, _, ok = strings.Cut(body, ")")
	if !ok {
		t.Fatal("packaging/completions/coddy.zsh: unterminated commands=( array")
	}
	var out []string
	for _, line := range strings.Split(body, "\n") {
		entry := strings.Trim(strings.TrimSpace(line), "'")
		name, _, ok := strings.Cut(entry, ":")
		if !ok || name == "" {
			continue
		}
		out = append(out, name)
	}
	return out
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// TestPackagingFilesCarryTheConfigTestFlag ties -t / --test-config to the same
// three files: the flag is offered on the console, on acp and on serve, so the
// completions must list it for each of them and the man page must explain it.
func TestPackagingFilesCarryTheConfigTestFlag(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	if !strings.Contains(buf.String(), "--test-config") {
		t.Error("usage does not mention --test-config")
	}
	completions := readRepoFile(t, "../../packaging/completions/coddy.bash")
	if strings.Count(completions, "--test-config") < 2 {
		t.Error("packaging/completions/coddy.bash must offer --test-config for cli|acp and for serve")
	}
	zsh := readRepoFile(t, "../../packaging/completions/coddy.zsh")
	if strings.Count(zsh, "--test-config") < 2 {
		t.Error("packaging/completions/coddy.zsh must offer --test-config for cli|acp and for serve")
	}
	man := readRepoFile(t, "../../packaging/man/coddy.1")
	if !strings.Contains(man, `\-\-test\-config`) {
		t.Error("packaging/man/coddy.1 does not document --test-config")
	}
}

// TestPackagingFilesCarryTheDryRunFlag does for --dry-run what the test above
// does for --test-config.
func TestPackagingFilesCarryTheDryRunFlag(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	if !strings.Contains(buf.String(), "--dry-run") {
		t.Error("usage does not mention --dry-run")
	}
	if strings.Count(readRepoFile(t, "../../packaging/completions/coddy.bash"), "--dry-run") < 2 {
		t.Error("packaging/completions/coddy.bash must offer --dry-run for cli|acp and for serve")
	}
	if strings.Count(readRepoFile(t, "../../packaging/completions/coddy.zsh"), "--dry-run") < 2 {
		t.Error("packaging/completions/coddy.zsh must offer --dry-run for cli|acp and for serve")
	}
	if !strings.Contains(readRepoFile(t, "../../packaging/man/coddy.1"), `\-\-dry\-run`) {
		t.Error("packaging/man/coddy.1 does not document --dry-run")
	}
}

// TestPackagingFilesCarryTheAddExtensionFlag ties --add-extension to the same
// three files. The flag is how an embedding ships extension packages with the
// binary, and it is on serve alone, so each file carries it once.
func TestPackagingFilesCarryTheAddExtensionFlag(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	if !strings.Contains(buf.String(), "--add-extension") {
		t.Error("usage does not mention --add-extension")
	}
	if !strings.Contains(readRepoFile(t, "../../packaging/completions/coddy.bash"), "--add-extension") {
		t.Error("packaging/completions/coddy.bash does not offer --add-extension for serve")
	}
	if !strings.Contains(readRepoFile(t, "../../packaging/completions/coddy.zsh"), "--add-extension") {
		t.Error("packaging/completions/coddy.zsh does not offer --add-extension for serve")
	}
	if !strings.Contains(readRepoFile(t, "../../packaging/man/coddy.1"), `\-\-add\-extension`) {
		t.Error("packaging/man/coddy.1 does not document --add-extension")
	}
}

// TestServiceVerbUsageIsShared pins the usage screen of `serve install` and
// `serve uninstall`: the verb prints the one text that names every platform's
// service and arguments, not this platform's own shape. The CLI reference is
// generated from one binary, so a platform-specific screen here made
// `make docs` write a different page on Windows and on Linux.
func TestServiceVerbUsageIsShared(t *testing.T) {
	for _, verb := range []string{"install", "uninstall"} {
		withTempHome(t)
		var runErr error
		out, err := captureOutput(func() {
			runErr = runServe([]string{verb, "--help"})
		})
		if err != nil {
			t.Fatal(err)
		}
		if runErr != nil {
			t.Errorf("coddy serve %s --help: %v", verb, runErr)
		}
		if want := serveVerbUsage(verb); !strings.Contains(out, want) {
			t.Errorf("coddy serve %s --help printed %q, want the shared text %q", verb, out, want)
		}
		if !strings.Contains(out, "Windows") || !strings.Contains(out, "systemd") {
			t.Errorf("coddy serve %s --help names not every platform: %q", verb, out)
		}
	}
}

// TestServiceVerbsTakeNoArguments pins the argument handling of `serve install`
// and `serve uninstall`: --help answers without touching systemd, and a stray
// argument is refused rather than read as something it is not.
func TestServiceVerbsTakeNoArguments(t *testing.T) {
	for _, verb := range []string{"install", "uninstall"} {
		if err := runServe([]string{verb, "--help"}); err != nil {
			t.Errorf("coddy serve %s --help: %v", verb, err)
		}
		err := runServe([]string{verb, "--now"})
		if err == nil {
			t.Errorf("coddy serve %s --now: accepted a flag it does not have", verb)
		}
		err = runServe([]string{verb, "coddy.service"})
		if err == nil || !strings.Contains(err.Error(), "takes no arguments") {
			t.Errorf("coddy serve %s coddy.service: %v", verb, err)
		}
	}
}

// TestServeRefusesAnUnknownVerb keeps a mistyped or retired verb from starting
// a server in the foreground: `serve` takes no positional arguments, so a word
// that is not one of its verbs is an error that names the verbs it has.
func TestServeRefusesAnUnknownVerb(t *testing.T) {
	for _, args := range [][]string{{"setup"}, {"stauts"}, {"--http=false", "install"}} {
		err := runServe(args)
		if err == nil {
			t.Fatalf("coddy serve %v: accepted", args)
		}
		for _, verb := range serveVerbs {
			if !strings.Contains(err.Error(), verb) {
				t.Errorf("coddy serve %v: the error does not name the verb %q: %v", args, verb, err)
			}
		}
	}
}

// Scripts written when a Windows update started Coddy again pass --no-restart.
// The flag has nothing left to turn off, but it must not start failing them.
func TestUpdateStillAcceptsNoRestart(t *testing.T) {
	if err := runUpdate([]string{"--no-restart", "--help"}); err != nil {
		t.Fatalf("coddy update --no-restart: %v", err)
	}
}

func TestPackagingKimiLogin(t *testing.T) {
	zsh := readRepoFile(t, "../../packaging/completions/coddy.zsh")
	if !strings.Contains(zsh, "type:(neuraldeep opencode codex devin kimi)") {
		t.Error("zsh provider type completion omits kimi")
	}
	man := readRepoFile(t, "../../packaging/man/coddy.1")
	if !strings.Contains(man, "Kimi login") || !strings.Contains(man, `devin ", " kimi`) {
		t.Error("man page omits Kimi login or provider type")
	}
}
