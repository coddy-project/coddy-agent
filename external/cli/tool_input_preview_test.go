//go:build cli

package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

// inputProgressMeta builds the wire shape the agent streams while a call's
// arguments are still being written: a pending tool_call_update whose
// coddy.toolInputProgress meta carries the cumulative human-readable snapshot.
func inputProgressMeta(preview string) map[string]interface{} {
	return map[string]interface{}{
		"coddy": map[string]interface{}{
			"toolInputProgress": map[string]interface{}{"input_preview": preview},
		},
	}
}

func sendToolUpdate(a *App, u interface{}) { a.applyLoopMessage(updateMsg{update: u}) }

func TestStreamingInputPreviewShowsInToolBoxBeforeExecution(t *testing.T) {
	for _, transport := range []string{"local", "remote"} {
		t.Run(transport, func(t *testing.T) {
			a := newTestApp(t)
			send := func(u acp.ToolCallStatusUpdate) {
				if transport == "remote" {
					// The remote console reads every update off the wire as
					// JSON; a field lost in that round trip never reaches it.
					b, err := json.Marshal(u)
					if err != nil {
						t.Fatal(err)
					}
					u = acp.ToolCallStatusUpdate{}
					if err := json.Unmarshal(b, &u); err != nil {
						t.Fatal(err)
					}
				}
				sendToolUpdate(a, u)
			}
			sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "run_command", Status: "pending"})
			send(acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "pending", Meta: inputProgressMeta("go build ./")})
			if got := transcriptText(a); !strings.Contains(got, "go build ./") {
				t.Fatalf("pending input preview missing from the tool box: %s", got)
			}
			send(acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "pending", Meta: inputProgressMeta("go build ./...")})
			if got := transcriptText(a); !strings.Contains(got, "go build ./...") {
				t.Fatalf("cumulative input preview did not replace the earlier one: %s", got)
			}
			send(acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "in_progress",
				Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Text: `{"command":"go build ./..."}`}}}})
			if got := transcriptText(a); strings.Count(got, "go build ./...") > 1 {
				t.Fatalf("executing call kept the streaming draft beside its title: %s", got)
			}
			send(acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "completed"})
			tb := a.toolBoxes["c1"]
			if tb.inputArgs != "" {
				t.Fatal("a completed call retained its streaming input preview")
			}
		})
	}
}

func TestStreamingInputPreviewIsSanitized(t *testing.T) {
	a := newTestApp(t)
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "run_command", Status: "pending"})
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "pending", Meta: inputProgressMeta("ls\x1b[2J -la\x1b]52;c;ZXZpbA==\x07")})
	tb := a.toolBoxes["c1"]
	if strings.Contains(tb.inputArgs, "\x1b") {
		t.Fatal("streaming input preview retains terminal control characters")
	}
	for _, width := range []int{30, 80, 140} {
		if len(tb.Render(width)) == 0 {
			t.Fatalf("no render at width %d", width)
		}
	}
}

func TestNonWritingToolWithoutInputPreviewShowsNoDraft(t *testing.T) {
	a := newTestApp(t)
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "run_command", Status: "pending"})
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "pending", Meta: inputProgressMeta("")})
	tb := a.toolBoxes["c1"]
	if tb.inputArgs != "" {
		t.Fatal("an empty preview still produced a draft row")
	}
}

func TestPreparingStatusPrecedesExecutingStatus(t *testing.T) {
	a := newTestApp(t)
	a.lang = "en"
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "run_command", Status: "pending"})
	if got := a.stepStatus.verb; got != "Preparing a command" {
		t.Fatalf("announced command reads %q, not the preparing phrase", got)
	}
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "in_progress",
		Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Text: `{"command":"ls"}`}}}})
	if got := a.stepStatus.verb; got != "Running a command" {
		t.Fatalf("executing command reads %q, not the executing phrase", got)
	}
}

func TestPreparingStatusNamesAToolCallForOtherTools(t *testing.T) {
	a := newTestApp(t)
	a.lang = "en"
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "websearch", Status: "pending"})
	if got := a.stepStatus.verb; got != "Preparing a tool call" {
		t.Fatalf("announced websearch reads %q, not the preparing phrase", got)
	}
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "in_progress",
		Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Text: `{"query":"q"}`}}}})
	if got := a.stepStatus.verb; got != "Searching the web" {
		t.Fatalf("executing websearch reads %q", got)
	}
}

func TestPreparingStatusKeepsTheWritingToolPhrase(t *testing.T) {
	a := newTestApp(t)
	a.lang = "en"
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "w1", Title: "write", Status: "pending"})
	if got := a.stepStatus.verb; got != "Generating file arguments" {
		t.Fatalf("announced write reads %q", got)
	}
}

func TestPreparingStatusIsLocalized(t *testing.T) {
	a := newTestApp(t)
	a.lang = "ru"
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "c1", Title: "run_command", Status: "pending"})
	if got := a.stepStatus.verb; got != "Подготавливаю команду" {
		t.Fatalf("ru command preparing reads %q", got)
	}
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "c1", Status: "in_progress",
		Content: []acp.ToolCallResultItem{{Content: acp.ContentBlock{Text: `{"command":"ls"}`}}}})
	a2 := newTestApp(t)
	a2.lang = "ru"
	sendToolUpdate(a2, acp.ToolCallUpdate{ToolCallID: "c2", Title: "grep", Status: "pending"})
	if got := a2.stepStatus.verb; got != "Готовлю вызов инструмента" {
		t.Fatalf("ru tool preparing reads %q", got)
	}
	a3 := newTestApp(t)
	a3.lang = "ru"
	sendToolUpdate(a3, acp.ToolCallUpdate{ToolCallID: "w1", Title: "write", Status: "pending"})
	if got := a3.stepStatus.verb; got != "Генерирую содержимое файла" {
		t.Fatalf("ru write preparing reads %q", got)
	}
}

func TestPreparingVerbForToolFallsBackForUnknownAndEmpty(t *testing.T) {
	for _, name := range []string{"", "some_mcp_tool", "  RUN_COMMAND  "} {
		got := preparingVerbForTool(name, "en")
		if got == "" {
			t.Fatalf("no preparing phrase for %q", name)
		}
	}
	if got := preparingVerbForTool("  RUN_COMMAND  ", "en"); got != "Preparing a command" {
		t.Fatalf("untrimmed upper-case command reads %q", got)
	}
	if got := preparingVerbForTool("run_command", "de"); got != "Preparing a command" {
		t.Fatalf("a locale without a translation must read English, got %q", got)
	}
}

// The input draft of a writing tool keeps its own byte counter and must not
// pick up the generic input preview row, which for those tools is the path.
func TestWritingToolIgnoresTheGenericInputPreview(t *testing.T) {
	a := newTestApp(t)
	sendToolUpdate(a, acp.ToolCallUpdate{ToolCallID: "w1", Title: "write", Status: "pending"})
	meta := inputProgressMeta("demo.html")
	pv := meta["coddy"].(map[string]interface{})["toolInputProgress"].(map[string]interface{})
	pv["path"] = "demo.html"
	pv["bytes"], pv["lines"], pv["argumentBytes"], pv["preview"] = 42, 3, 80, "<html>"
	sendToolUpdate(a, acp.ToolCallStatusUpdate{ToolCallID: "w1", Status: "pending", Meta: meta})
	tb := a.toolBoxes["w1"]
	if tb.inputArgs != "" {
		t.Fatal("a writing tool shows the generic input preview beside its draft")
	}
	if !strings.Contains(transcriptText(a), "42 bytes") {
		t.Fatal("writing tool lost its byte counter")
	}
}

var _ = tui.StripTerminalSequences
