package agent

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type timeoutWarning struct {
	Level, Session, Reason, Recovery string
	CallReason                       string `json:"call_reason"`
	Run                              uint64 `json:"run_id"`
	Call                             uint64 `json:"call_id"`
	Step                             int
	Max                              int  `json:"max_turns"`
	Remaining                        *int `json:"retries_remaining"`
	Timeout                          int64
}

func runTimeoutWarnings(t *testing.T, limit, retries int, level slog.Level) []timeoutWarning {
	t.Helper()
	p := &silentLaneProvider{}
	a, st, _ := cutCallAgent(t, p, llmRetryMax(retries))
	ms := 100
	a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
	a.cfg.Agent.MaxTurns = limit
	var buf bytes.Buffer
	a.log = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level}))
	stop, err := runOutputLimitTurn(a)
	if limit == 1 && retries > 0 {
		if stop != string(acp.StopReasonMaxTurns) || err != nil {
			t.Errorf("cap: %s %v", stop, err)
		}
	} else if stop != string(acp.StopReasonRefused) || err == nil || !strings.Contains(err.Error(), "did not respond") || !strings.Contains(err.Error(), "agent.llm_first_token_timeout_ms") {
		t.Errorf("timeout: %s %v", stop, err)
	}
	notices := 0
	for _, entry := range st.GetUILog() {
		if entry.Level == session.UILogLevelNotice && strings.Contains(entry.Message, "Retrying this step once") {
			notices++
		}
	}
	if notices != p.calls-1 {
		t.Errorf("%d timeout notices for %d attempts", notices, p.calls)
	}
	var warnings []timeoutWarning
	calls := map[uint64]bool{}
	dec := json.NewDecoder(&buf)
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			t.Fatal(err)
		}
		var w timeoutWarning
		if err := json.Unmarshal(raw, &w); err != nil {
			t.Fatal(err)
		}
		if w.Level == "DEBUG" && w.Call != 0 {
			calls[w.Call] = true
		}
		if w.Reason != "first_token_timeout" {
			continue
		}
		if w.Level != "WARN" || w.Session != st.GetID() || w.Max != limit || w.Call == 0 || w.Run == 0 || w.Timeout <= 0 || w.Remaining == nil || *w.Remaining != max(0, retries-1) || bytes.Contains(raw, []byte("write the module")) {
			t.Errorf("invalid warning: %s", raw)
		}
		if level == slog.LevelDebug && !calls[w.Call] {
			t.Errorf("missing debug correlation: %s", raw)
		}
		warnings = append(warnings, w)
	}
	if len(warnings) != p.calls {
		t.Errorf("%d calls, warnings: %+v", p.calls, warnings)
	}
	return warnings
}

func TestTimeoutWarningAtStepLimit(t *testing.T) {
	w := runTimeoutWarnings(t, 1, 3, slog.LevelDebug)
	if len(w) != 1 || w[0].Recovery != "max_turns" || w[0].Step != 1 {
		t.Errorf("lost cause at cap: %+v", w)
	}
}

func TestTimeoutWarningWithoutRetry(t *testing.T) {
	w := runTimeoutWarnings(t, 0, 0, slog.LevelWarn)
	if len(w) != 1 || w[0].Recovery != "refused" {
		t.Errorf("unexpected replay: %+v", w)
	}
}

func TestFirstTokenRetryNoticeUsesTurnLanguage(t *testing.T) {
	a, st, _ := cutCallAgent(t, &silentLaneProvider{}, llmRetryMax(1))
	st.SetTurnLang("ru")
	ms := 100
	a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
	if stop, err := runOutputLimitTurn(a); stop != string(acp.StopReasonRefused) || err == nil {
		t.Fatalf("stop=%s err=%v", stop, err)
	}
	for _, entry := range st.GetUILog() {
		if entry.Level == session.UILogLevelNotice && strings.Contains(entry.Message, "Повторяю шаг один раз") {
			return
		}
	}
	t.Error("missing Russian retry notice")
}
