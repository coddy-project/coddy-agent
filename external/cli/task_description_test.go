//go:build cli

package cli

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
)

func TestDescribedToolCalls(t *testing.T) {
	for _, tc := range []struct{ tool, args, detail string }{
		{"run_command", `{"description":"  Check the build  ","command":"go test ./..."}`, "go test ./..."},
		{"ssh_run_command", `{"description":"Check the build","host":"box","command":"uptime"}`, "box"},
		{"preview_server", `{"description":"Check the build","path":"site"}`, "site"},
		{"run_evals_tool", `{"description":"Check the build","code":"return 42;"}`, "return 42;"},
		{"spawn_agent", `{"description":"Check the build","agent":"general","resume":"sess_1","prompt":"inspect changes"}`, "inspect changes"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			box := newToolBox(newTheme("dark"), "id", tc.tool, "", nil)
			box.SetArgs(tc.args)
			text := plainLines(box.Render(140))
			if !strings.Contains(text, "Check the build") || !strings.Contains(text, tc.detail) {
				t.Fatalf("description or raw detail missing: %s", text)
			}
			if strings.Count(text, "Check the build") != 1 {
				t.Fatalf("duplicate description: %s", text)
			}
		})
	}
}

func TestDescriptionTargetFallback(t *testing.T) {
	for _, tc := range []struct{ tool, args, want string }{
		{"run_command", `{"description":"  ","command":"pwd"}`, "pwd"},
		{"ssh_run_command", `{"description":"  ","command":"uptime"}`, "uptime"},
		{"preview_server", `{"description":"  ","path":"site"}`, "site"},
		{"spawn_agent", `{"description":"  ","agent":"general"}`, "general"},
		{"run_evals_tool", `{"description":"  "}`, ""},
		{"run_command", `{"description":"  Check build output  ","command":"pwd"}`, "Check build output"},
		{"run_command", `{"description":"\u202e\n\u0007","command":"pwd"}`, "pwd"},
		{"run_command", `{"description":"Check\u202e\n build","command":"pwd"}`, "Check build"},
	} {
		if got := statusTargetFromArgs(tc.tool, tc.args); got != tc.want {
			t.Errorf("%s target = %q, want %q", tc.tool, got, tc.want)
		}
	}
}

func TestServerTaskDescriptionAndURLFallback(t *testing.T) {
	row := bgtask.Snapshot{ID: "bg_1", Kind: bgtask.KindServer, Label: "Check the site", URL: "http://localhost:1234/", CWD: "/work/site"}
	if got := taskTitle(row); got != "Check the site" {
		t.Errorf("title = %q", got)
	}
	modal := newTasksModal(newTheme("dark"), func() {})
	modal.SetRows([]bgtask.Snapshot{row})
	modal.HandleInput([]byte("\r"))
	text := plainLines(modal.Render(120))
	if !strings.Contains(text, row.URL) || !strings.Contains(text, row.CWD) {
		t.Errorf("server details missing: %s", text)
	}
	row.Label = "preview site"
	if got := taskTitle(row); got != "preview site" {
		t.Errorf("saved title = %q", got)
	}
	modal.SetRows([]bgtask.Snapshot{row})
	text = plainLines(modal.Render(120))
	if !strings.Contains(text, "preview site") || !strings.Contains(text, row.URL) {
		t.Errorf("saved label or server URL missing: %s", text)
	}
	for _, tc := range []struct{ label, cwd, want string }{
		{"preview the new site", "/work/site", "preview the new site"},
		{"preview site", "/work/mysite", "preview site"},
		{"preview docs/site", `/work/docs/site`, "preview docs/site"},
		{"preview docs/site", `C:\work\docs\site`, "preview docs/site"},
		{"preview site", "", "preview site"},
		{"", "/work/site", row.URL},
	} {
		row.Label, row.CWD = tc.label, tc.cwd
		if got := taskTitle(row); got != tc.want {
			t.Errorf("label %q cwd %q = %q, want %q", tc.label, tc.cwd, got, tc.want)
		}
	}
}

func TestDescribedToolTitleBoundAndDetailsScoped(t *testing.T) {
	long := strings.Repeat("title", 100)
	for _, tc := range []struct{ tool, allowed string }{
		{"run_command", "command"}, {"ssh_run_command", "host"},
		{"preview_server", "path"}, {"run_evals_tool", "code"}, {"spawn_agent", "prompt"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			args := mustJSONObject(t, map[string]string{"description": long, "agent": "general", "command": "command-marker", "host": "host-marker", "path": "path-marker", "code": "code-marker", "prompt": "prompt-marker"})
			box := newToolBox(newTheme("dark"), "id", tc.tool, "", nil)
			box.SetArgs(args)
			title := tui.StripTerminalSequences(box.title())
			if strings.Contains(title, long) || !strings.Contains(title, "…") || !strings.Contains(box.args, long) {
				t.Fatalf("title not bounded or original arguments lost: %q", title)
			}
			text := plainLines(box.Render(140))
			for _, key := range []string{"command", "host", "path", "code", "prompt"} {
				allowed := key == tc.allowed || (tc.tool == "ssh_run_command" && key == "command")
				if strings.Contains(text, key+"-marker") != allowed {
					t.Errorf("unexpected %s detail in %s: %s", key, tc.tool, text)
				}
			}
		})
	}
}

func TestLongTaskDetailHeaderIsBounded(t *testing.T) {
	row := bgtask.Snapshot{ID: "bg_1", Kind: bgtask.KindServer, Label: strings.Repeat("title", 100), URL: "http://localhost:1234/"}
	m := newTasksModal(newTheme("dark"), func() {})
	m.SetRows([]bgtask.Snapshot{row})
	m.HandleInput([]byte("\r"))
	text := plainLines(m.Render(120))
	if strings.Contains(text, row.Label) || !strings.Contains(text, "…") || !strings.Contains(text, row.URL) {
		t.Fatalf("unbounded header or missing URL: %s", text)
	}
}

func TestDescriptionReplacesPendingInput(t *testing.T) {
	box := newToolBox(newTheme("dark"), "id", "run_command", "", nil)
	box.SetInputProgress("stale path", "draft", 1, 1, 1)
	box.SetInputArgsPreview("stale preview")
	box.SetArgs(`{"description":"Check\u202e\n build","command":"pwd"}`)
	text := plainLines(box.Render(120))
	if !strings.Contains(text, "Check build") || !strings.Contains(text, "pwd") || strings.Contains(text, "stale") || strings.Contains(text, "\u202e") {
		t.Fatalf("completed arguments did not replace pending input: %s", text)
	}
}

func TestDescribedLongInputCollapsesAndExpands(t *testing.T) {
	for _, tc := range []struct{ tool, key string }{
		{"run_command", "command"}, {"ssh_run_command", "command"}, {"run_evals_tool", "code"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			value := strings.Repeat("input line\n", collapsedPreviewLines+2) + "last input marker"
			box := newToolBox(newTheme("dark"), "id", tc.tool, "", nil)
			box.SetArgs(mustJSONObject(t, map[string]string{"description": "Check input", tc.key: value}))
			collapsed := plainLines(box.Render(120))
			if strings.Contains(collapsed, "last input marker") || !strings.Contains(collapsed, "ctrl+o") {
				t.Fatalf("long input was not collapsed: %s", collapsed)
			}
			box.SetExpanded(true)
			expanded := plainLines(box.Render(120))
			if !strings.Contains(expanded, "last input marker") {
				t.Fatalf("expanded input missing its end: %s", expanded)
			}
		})
	}
}
