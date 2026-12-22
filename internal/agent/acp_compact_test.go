package agent

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

func compactOffer(name string) map[string]any {
	return map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []map[string]string{{"name": name, "description": "Summarize"}}}
}

func compactUsageReport(used int) map[string]any {
	return map[string]any{"sessionUpdate": "usage_update", "used": used, "size": 1000}
}

func TestACPNativeCompactThreshold(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable bool
		updates []map[string]any
		want    int
	}{
		{"enabled", false, []map[string]any{compactOffer("compact"), compactUsageReport(800)}, 1},
		{"disabled", true, []map[string]any{compactOffer("compact"), compactUsageReport(980)}, 0},
		{"below", false, []map[string]any{compactOffer("compact"), compactUsageReport(799)}, 0},
		{"other", false, []map[string]any{compactOffer("compact now"), compactUsageReport(999)}, 0},
		{"revoked", false, []map[string]any{compactOffer("compact"), compactUsageReport(999), {"sessionUpdate": "available_commands_update", "availableCommands": []any{}}}, 0},
		{"invalid", false, []map[string]any{compactOffer("compact"), compactUsageReport(999), compactUsageReport(-1)}, 0},
		{"no measurement", false, []map[string]any{compactOffer("compact")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, log := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Echo: true, Updates: tc.updates}}})
			cfg.Compaction.ThresholdPercent = 80
			if tc.disable {
				cfg.Compaction.AutoEnabled = new(bool)
			}
			st := storedACPSession(t, "sess_acp_threshold")
			for _, q := range []string{"one", "two", "three"} {
				if err := runACPTurn(t, cfg, st, &acpSender{}, q); err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(acpLastAnswer(st), "echo: "+q) {
					t.Fatalf("unexpected answer %q", acpLastAnswer(st))
				}
			}
			got := acpPrompts(t, log)
			if len(got) != 3+tc.want || (tc.want == 1 && got[1] != "/compact") {
				t.Fatalf("want %d standalone compactions, got %q", tc.want, got)
			}
		})
	}
}

func TestACPNativeCompactRearmsAfterLowUsage(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{
		{Echo: true, Updates: []map[string]any{compactOffer("compact"), compactUsageReport(970)}},
		{Text: []string{"hidden summary"}, Updates: []map[string]any{compactUsageReport(100)}},
		{Echo: true, Updates: []map[string]any{compactUsageReport(960)}},
		{Text: []string{"second hidden summary"}}, {Echo: true},
	}})
	st := storedACPSession(t, "sess_acp_rearm")
	for _, q := range []string{"one", "two", "three"} {
		if err := runACPTurn(t, cfg, st, &acpSender{}, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := acpPrompts(t, log); len(got) != 5 || got[1] != "/compact" || got[3] != "/compact" {
		t.Fatalf("wrong compactions: %q", got)
	}
	for _, m := range st.GetMessages() {
		if strings.Contains(m.Content, "hidden summary") {
			t.Fatal("automatic compaction leaked into the chat")
		}
	}
}

func TestACPNativeCompactDoesNotGrantPermissions(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{
		{Echo: true, Updates: []map[string]any{compactOffer("compact"), compactUsageReport(970)}},
		{Permission: commandPermission("echo ignored")}, {Echo: true},
	}})
	cfg.Providers[0].ACP.Permissions = "allow"
	st := storedACPSession(t, "sess_acp_denied")
	for _, q := range []string{"one", "two"} {
		if err := runACPTurn(t, cfg, st, &acpSender{}, q); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range acptest.ReadLog(t, log) {
		if strings.Contains(string(e.Result), `"cancelled"`) && strings.HasPrefix(acpLastAnswer(st), "echo: two") {
			return
		}
	}
	t.Fatalf("no cancelled permission followed by user reply: %q", acpLastAnswer(st))
}

func TestACPNativeCompactRequiresAdvertisement(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{})
	st := storedACPSession(t, "sess_acp_no_command")
	if err := runACPTurn(t, cfg, st, &acpSender{}, "ordinary"); err != nil {
		t.Fatal(err)
	}
	err := runACPTurn(t, cfg, st, &acpSender{}, "/compact --agent")
	if err == nil || !strings.Contains(err.Error(), "advertise") || len(acpPrompts(t, log)) != 1 {
		t.Fatalf("want explicit unavailable command and no outgoing prompt, got %v, %q", err, acpLastAnswer(st))
	}
}

func TestACPNativeCompactKeepsSession(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{ThoughtLevels: []string{"low", "high"}, Turns: []acptest.Turn{
		{Echo: true, Updates: []map[string]any{compactOffer("compact")}},
		{Text: []string{"agent compacted"}}, {Echo: true},
	}})
	cfg.Models[0].ReasoningDefault = "high"
	cfg.Models[0].ReasoningLevels = &[]string{"low", "high"}
	cfg.Compaction.AutoEnabled = new(bool)
	st := storedACPSession(t, "sess_acp_manual")
	for _, q := range []string{"one", "/compact --agent", "three"} {
		if err := runACPTurn(t, cfg, st, &acpSender{}, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := acpPrompts(t, log); len(got) != 3 || got[1] != "/compact" || !strings.HasPrefix(got[2], "three") || len(acptest.Methods(acptest.ReadLog(t, log), "session/new")) != 1 {
		t.Fatalf("unexpected native compact: %q", got)
	}
	if calls := acptest.Methods(acptest.ReadLog(t, log), "session/set_config_option"); len(calls) != 1 {
		t.Fatalf("want one initial reasoning selection, got %d", len(calls))
	}
}
