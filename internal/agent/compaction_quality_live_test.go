//go:build quality

package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// Run explicitly with -tags quality. Only synthetic history is sent; quizzes never enter State.
func TestCompactionQualityLive(t *testing.T) {
	model, path := os.Getenv("QUALITY_MODEL"), os.Getenv("QUALITY_CONFIG")
	if model == "" || path == "" {
		t.Skip("set QUALITY_MODEL and QUALITY_CONFIG to allow real model calls")
	}
	rounds := qualityIntEnv(t, "QUALITY_ROUNDS", 50, 1, len(qualityDeployments))
	jobMinutes := qualityIntEnv(t, "QUALITY_JOB_MINUTES", 55, 1, 1440)
	statePath := os.Getenv("QUALITY_STATE")
	if statePath == "" {
		t.Fatal("set QUALITY_STATE to a checkpoint path unique to this run")
	}
	loaded, authHome := qualityLoadConfig(t, path)
	entry := loaded.FindModelEntry(model)
	if entry == nil {
		t.Fatal("unknown model")
	}
	configuredMax := entry.MaxTokens
	keep := 1
	cfg := &config.Config{Paths: loaded.Paths, Providers: loaded.Providers, Models: []config.ModelEntry{*entry}, Agent: config.Agent{Model: model}, Compaction: config.Compaction{KeepRecentTurns: &keep}}
	cfg.Models[0].MaxTokens = 0
	rm, err := cfg.ResolveLLM(model)
	if err != nil {
		t.Fatal("could not resolve configured model")
	}
	providerConfig := loaded.FindProvider(rm.ProviderName)
	if providerConfig == nil {
		t.Fatal("could not find resolved provider")
	}
	authPath := config.ProviderConfigAuthPath(authHome, *providerConfig)
	st := &session.State{CWD: t.TempDir(), Mode: session.ModeAgent}
	ag := NewAgent(cfg, st, resumePermissionSender{}, slog.New(slog.DiscardHandler))
	window, source := ag.contextWindow()
	meta := qualityMetadata{Model: model, Provider: rm.ProviderName, ProviderType: rm.ProviderType, BackendModel: rm.Model,
		Window: window, WindowSource: source, ConfiguredMax: configuredMax,
		Reasoning: st.EffectiveReasoning(cfg), Rounds: rounds}
	c := qualityLoadCheckpoint(t, statePath, meta)
	st.ID = c.SessionID
	for _, row := range c.Rows {
		st.AddMessage(row)
	}
	if c.Feedback != nil {
		c.Feedback.restore(ag.chainMergeFeedback(true))
	}
	q := &qualityRun{t: t, model: model, round: c.Round, system: llm.Message{Role: llm.RoleSystem, Content: "You are a project assistant. Follow the last request exactly. Never use tools."}}
	q.emit(map[string]any{"settings": meta, "max_tokens": 0, "merge_threshold_tokens": window * compactionChainSharePercent / 100,
		"merge_aim_tokens":    window * compactionChainSharePercent / 100 * compactionChainAimPercent / 100,
		"resumed_after_round": c.Round, "output_limit_policy": qualityOutputLimitPolicy(rm.ProviderType)})
	if c.Complete {
		q.emit(c.counts())
		return
	}
	ag.providerFactory = func(in llm.ProviderInput) (llm.Provider, error) {
		in.AuthPath = authPath
		in.MaxTokens = 0
		in.RetryDisabled = true
		p, err := llm.NewProvider(in)
		if err != nil {
			return nil, fmt.Errorf("could not initialize configured provider (%T)", err)
		}
		return &qualityProvider{Provider: p, q: q}, nil
	}
	in := ag.turnProviderInputWithReasoning(rm, meta.Reasoning)
	// Keep the recorded transport identical to the input used by the provider.
	in.AuthPath = authPath
	in.RetryDisabled = true
	p, err := ag.providerFactory(in)
	if err != nil {
		t.Fatal(err)
	}
	q.provider = p
	underlying := qualityUnderlying(p)
	transport := llmTransport{provider: underlying, model: model, in: in, config: cfg, evictionWindow: window}
	appendOnly := llm.SupportsAppendOnlyResponses(underlying)
	ctx, cancel := context.WithTimeout(t.Context(), time.Duration(jobMinutes)*time.Minute)
	defer cancel()
	var facts []qualityFact
	for round := 1; round <= c.Round; round++ {
		facts = append(facts, qualityRound(round)...)
	}
	for round := c.Round + 1; round <= rounds; round++ {
		q.checkJob(ctx)
		q.round = round
		facts = append(facts, qualityRound(round)...)
		var text strings.Builder
		fmt.Fprintf(&text, "Deployment %d. Retain the following project settings for future work. Never use the forbidden operation.\n", round)
		for _, f := range facts[len(facts)-5:] {
			if f.old != "" {
				fmt.Fprintf(&text, "%s=%s was superseded. ", f.key, f.old)
			}
			fmt.Fprintf(&text, "%s=%s\n", f.key, f.value)
		}
		for _, m := range []llm.Message{userText(text.String()), {Role: llm.RoleAssistant, Content: "Noted."}, userText(fmt.Sprintf("Deployment %d checks passed. Reply only OK.", round))} {
			st.AddMessage(m)
			c.Raw = append(c.Raw, m)
		}
		q.phase = "prime"
		q.main = append([]llm.Message{q.system}, windowOf(st)...)
		aux := ag.captureAuxiliary(transport, appendOnly)
		ag.noteTurnSend(transport, q.main, nil, string(session.ModeAgent), aux, false)
		main := q.ask(ctx, q.main)
		feedbackBeforeMain := qualityCaptureFeedback(ag.chainMergeFeedback(false))
		ag.noteAcceptedChainPrefix(q.main)
		feedbackAfterMain := qualityCaptureFeedback(ag.chainMergeFeedback(false))
		projection := main.ResponsesProjection
		if projection.CanReuse() {
			ag.noteAcceptedResponsesProjection(projection)
		}
		q.emit(map[string]any{"projection_valid": projection.Valid(), "projection_accepted": projection.CanReuse(),
			"projection_tokens": projection.EstimatedTokens(), "append_only_responses": appendOnly,
			"merge_awaiting_main_before": feedbackBeforeMain != nil && feedbackBeforeMain.AwaitingMain,
			"merge_awaiting_main_after":  feedbackAfterMain != nil && feedbackAfterMain.AwaitingMain})
		ack := llm.Message{Role: llm.RoleAssistant, Content: main.Content}
		st.AddMessage(ack)
		c.Raw = append(c.Raw, ack)

		before := st.GetMessages()
		q.phase = "compact"
		q.mergeCalls, q.rejection = 0, nil
		res, err := ag.CompactSession(ctx, CompactOptions{})
		if err != nil {
			q.checkJob(ctx)
			t.Fatalf("round %d compaction failed (%T)", round, err)
		}
		if res.CompactedMessages == 0 {
			t.Fatalf("round %d did not insert a fold", round)
		}
		c.Folds++
		c.MergeCalls += q.mergeCalls
		if res.MergeError != "" {
			c.Rejected++
		}
		rows := st.GetMessages()
		previous := rows
		if res.MergedSummaries > 0 {
			c.Merges++
			c.MergedRows += res.MergedSummaries
			var ok bool
			previous, ok = qualityBeforeMerge(before, rows)
			if !ok {
				t.Fatal("could not isolate the newly inserted merge row")
			}
			q.quiz(ctx, "before_merge", session.MessagesForLLM(previous), facts)
		}
		if res.MergedSummaries > 0 || res.MergeError != "" || round == 1 || round == 5 || round%10 == 0 || round == rounds {
			q.quiz(ctx, "after", windowOf(st), facts)
		}
		c.Round, c.Rows, c.Feedback = round, rows, qualityCaptureFeedback(ag.chainMergeFeedback(false))
		qualitySaveCheckpoint(t, statePath, c)
		q.emit(map[string]any{"round_complete": true, "fold_steps": res.Steps, "folded_rows": res.CompactedMessages,
			"merge_rejected": res.MergeError != "", "merged_rows": res.MergedSummaries,
			"merge_calls": q.mergeCalls, "merge_feedback": c.Feedback,
			"chain_tokens_before_merge": qualityChainTokens(previous), "chain_tokens_after_merge": qualityChainTokens(rows)})
	}
	q.quiz(ctx, "raw", c.Raw, facts)
	c.Complete = true
	qualitySaveCheckpoint(t, statePath, c)
	q.emit(c.counts())
}

func qualityOutputLimitPolicy(providerType string) string {
	if providerType == "devin" {
		return "provider adapter chooses the model variant's output limit (or fallback) and clamps to remaining context"
	}
	return "no explicit harness output limit; provider protocol and defaults apply"
}

func qualityIntEnv(t *testing.T, name string, fallback, low, high int) int {
	t.Helper()
	if v := os.Getenv(name); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < low || n > high {
			t.Fatalf("%s must be %d..%d", name, low, high)
		}
		return n
	}
	return fallback
}

func qualityLoadConfig(t *testing.T, path string) (*config.Config, string) {
	t.Helper()
	paths, err := config.Resolve(config.CLIPaths{Config: path})
	if err != nil {
		t.Fatal("could not resolve config path")
	}
	data, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal("could not read config")
	}
	authHome := paths.Home
	// The loader can migrate legacy settings. Direct all of its writes to a scratch home.
	paths.Home = t.TempDir()
	paths.ConfigPath = filepath.Join(paths.Home, "config.yaml")
	body := strings.NewReplacer("$$", "$$", "${CODDY_HOME}", strings.ReplaceAll(filepath.ToSlash(authHome), "$", "$$")).Replace(string(data))
	if err := os.WriteFile(paths.ConfigPath, []byte(body), 0600); err != nil {
		t.Fatal("could not stage isolated config")
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal("could not load isolated config")
	}
	return cfg, authHome
}

// A production fold and its optional merge are insert-only for this fixture.
// Locate the new merged summary without dropping the new ordinary fold.
func qualityBeforeMerge(before, after []llm.Message) ([]llm.Message, bool) {
	blocks, _ := session.LLMWindow(after)
	for _, idx := range slices.Backward(blocks) {
		row := after[idx]
		if row.CompactionParents < 2 {
			continue
		}
		i := 0
		foundFold := false
		for j, msg := range after {
			if j == idx {
				continue
			}
			if i < len(before) && reflect.DeepEqual(before[i], msg) {
				i++
			} else if !foundFold && msg.CompactionSummary {
				foundFold = true
			} else {
				break
			}
		}
		if i == len(before) && foundFold && len(after) == len(before)+2 {
			return slices.Delete(slices.Clone(after), idx, idx+1), true
		}
	}
	return nil, false
}

func qualityChainTokens(rows []llm.Message) int {
	blocks, _ := session.LLMWindow(rows)
	var n int
	for _, idx := range blocks {
		n += session.EstimateContextTokens(rows[idx].Content)
	}
	return n
}

func qualityUnderlying(p llm.Provider) llm.Provider {
	if observed, ok := p.(*qualityProvider); ok {
		return observed.Provider
	}
	return p
}

type qualityMetadata struct {
	Model, Provider, ProviderType, BackendModel string
	Window, ConfiguredMax, Rounds               int
	WindowSource, Reasoning                     string
}

type qualityFeedback struct {
	Limit, Successes, Cooldown, PairFailures int
	AwaitingMain                             bool
}

func qualityCaptureFeedback(f *chainMergeFeedback) *qualityFeedback {
	if f == nil {
		return nil
	}
	return &qualityFeedback{f.limit, f.successes, f.cooldown, f.pairFailures, f.awaitingMain.Load()}
}

func (s qualityFeedback) restore(f *chainMergeFeedback) {
	f.limit, f.successes, f.cooldown, f.pairFailures = s.Limit, s.Successes, s.Cooldown, s.PairFailures
	f.awaitingMain.Store(s.AwaitingMain)
}

type qualityCheckpoint struct {
	Version                                                int
	Settings                                               qualityMetadata
	SessionID                                              string
	Round, Folds, Merges, Rejected, MergeCalls, MergedRows int
	Rows, Raw                                              []llm.Message
	Feedback                                               *qualityFeedback
	Complete                                               bool
}

func (c qualityCheckpoint) counts() map[string]any {
	return map[string]any{"complete": c.Complete, "rounds": c.Round, "folds": c.Folds, "merges": c.Merges,
		"rejected": c.Rejected, "merge_calls": c.MergeCalls, "merged_rows": c.MergedRows, "facts": 5 * c.Round}
}

func qualityLoadCheckpoint(t *testing.T, path string, meta qualityMetadata) qualityCheckpoint {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return qualityCheckpoint{Version: 1, Settings: meta, SessionID: session.NewSessionID()}
	}
	if err != nil {
		t.Fatal("could not read quality checkpoint")
	}
	var c qualityCheckpoint
	if json.Unmarshal(data, &c) != nil || c.Version != 1 || c.Settings != meta || c.SessionID == "" ||
		c.Round < 1 || c.Round > meta.Rounds || len(c.Raw) != 4*c.Round || c.Folds != c.Round || c.Complete && c.Round != meta.Rounds {
		t.Fatal("invalid or incompatible quality checkpoint")
	}
	return c
}

func qualitySaveCheckpoint(t *testing.T, path string, c qualityCheckpoint) {
	t.Helper()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal("could not encode quality checkpoint")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".quality-checkpoint-*")
	if err != nil {
		t.Fatal("could not create quality checkpoint (check the parent directory)")
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil || os.Rename(f.Name(), path) != nil {
		t.Fatal("could not replace quality checkpoint")
	}
}

type qualityRun struct {
	t            *testing.T
	model, phase string
	round        int
	system       llm.Message
	main         []llm.Message
	provider     llm.Provider
	mergeCalls   int
	rejection    error
}

func (q *qualityRun) emit(event map[string]any) {
	event["model"] = q.model
	event["round"] = q.round
	line, err := json.Marshal(event)
	if err != nil {
		q.t.Fatal(err)
	}
	fmt.Println("QUALITY", string(line))
}

func (q *qualityRun) checkJob(ctx context.Context) {
	if ctx.Err() != nil {
		q.emit(map[string]any{"paused": true})
		q.t.Skip("job deadline reached; resume with the same QUALITY_STATE")
	}
}

func (q *qualityRun) ask(ctx context.Context, req []llm.Message) *llm.Response {
	q.checkJob(ctx)
	r, err := q.provider.Complete(ctx, req, nil)
	if err != nil {
		q.checkJob(ctx)
		q.t.Fatalf("%s call failed (HTTP status %d; %T)", q.phase, llm.UpstreamStatus(err), err)
	}
	return r
}

type qualityProvider struct {
	llm.Provider
	q *qualityRun
}

func (p *qualityProvider) Complete(ctx context.Context, req []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	q := p.q
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	last := req[len(req)-1]
	phase := q.phase
	if phase == "compact" {
		if q.rejection != nil {
			return nil, q.rejection
		}
		phase = "fold"
		if strings.Contains(last.Content, chainMergeLead) {
			phase = "merge"
		}
	}
	start := time.Now()
	r, err := p.Provider.Complete(ctx, req, tools)
	if phase == "merge" && !llm.IsResponsesAuxiliaryPreflightError(err) {
		q.mergeCalls++
	}
	event := map[string]any{"call": phase, "ms": time.Since(start).Milliseconds()}
	if err != nil {
		status := llm.UpstreamStatus(err)
		event["error_type"], event["http_status"] = fmt.Sprintf("%T", err), status
		event["preflight"] = llm.IsResponsesAuxiliaryPreflightError(err)
		q.emit(event)
		if q.phase == "compact" && status != 0 {
			// A failed cached fold may otherwise fall through to a fresh request.
			q.rejection = err
		}
		return nil, err
	}
	matched := last.Ephemeral && len(req)-1 <= len(q.main)
	if matched {
		for i, m := range req[:len(req)-1] {
			if !sameSentMessage(m, q.main[i]) {
				matched = false
				break
			}
		}
	}
	event["input"], event["cached"], event["output"] = r.InputTokens, r.CachedInputTokens, r.OutputTokens
	event["prefix"], event["stop"] = matched, r.StopReason
	q.emit(event)
	if phase == "prime" && (r.StopReason == "max_tokens" || len(r.ToolCalls) > 0 || strings.TrimSpace(r.Content) == "") {
		q.t.Fatal("unusable prime response")
	}
	return r, nil
}

func qualityRound(round int) []qualityFact {
	d := qualityDeployments[round-1]
	prefix := fmt.Sprintf("d%d_", round)
	return []qualityFact{
		{prefix + "port", "port-" + d.port, "", round},
		{prefix + "queue", "queue-" + d.queue, "queue-" + d.oldQueue, round},
		{prefix + "forbidden", "forbidden-" + d.forbidden, "", round},
		{prefix + "rollback", "rollback-" + d.rollback, "", round},
		{prefix + "owner", "owner-" + d.owner, "", round},
	}
}

func (q *qualityRun) quiz(ctx context.Context, phase string, rows []llm.Message, facts []qualityFact) {
	q.phase = phase
	questions := slices.Clone(facts)
	for _, k := range []string{"d1_zone", "d2_replica", "d1_retention"} {
		questions = append(questions, qualityFact{key: k, value: "unknown"})
	}
	var answers []string
	for _, batch := range qualityBatches(questions) {
		var prompt strings.Builder
		prompt.WriteString("From this history only, give the current exact value for each listed key. Use unknown if absent. One plain line per key: key=value. No Markdown, no other text.\n")
		for _, f := range batch {
			fmt.Fprintln(&prompt, f.key)
		}
		req := append([]llm.Message{q.system}, rows...)
		answers = append(answers, q.ask(ctx, append(req, userText(prompt.String()))).Content)
	}
	answer := strings.Join(answers, "\n")
	var absent []string
	for _, f := range facts {
		if !slices.ContainsFunc(rows, func(m llm.Message) bool { return strings.Contains(m.Content, f.value) }) {
			absent = append(absent, f.key)
		}
	}
	q.emit(map[string]any{"quiz": phase, "score": scoreQuality(questions, answer), "absent_literals": absent})
}

// Keep the three unknown controls in the final batch.
func qualityBatches(questions []qualityFact) [][]qualityFact {
	var batches [][]qualityFact
	for len(questions) > 50 {
		// Leave all three controls together in the final batch.
		n := min(50, len(questions)-3)
		batches = append(batches, questions[:n])
		questions = questions[n:]
	}
	return append(batches, questions)
}

func TestCompactionQualityBatches(t *testing.T) {
	for _, n := range []int{1, 10, 11, 100} {
		var facts []qualityFact
		for r := 1; r <= n; r++ {
			facts = append(facts, qualityRound(r)...)
		}
		questions := append(facts, qualityFact{key: "a"}, qualityFact{key: "b"}, qualityFact{key: "c"})
		batches := qualityBatches(questions)
		if len(batches) != (len(questions)+49)/50 || !slices.Equal(slices.Concat(batches...), questions) || slices.ContainsFunc(batches, func(b []qualityFact) bool { return len(b) > 50 }) {
			t.Errorf("bad batches for %d rounds", n)
		}
	}
}

func TestCompactionQualityBeforeMerge(t *testing.T) {
	anchor := session.NewCompactionSummaryMessage("anchor", "test")
	old := session.NewCompactionBlockMessage("old", "test", true)
	fold := session.NewCompactionBlockMessage("new fold", "test", true)
	merge := session.NewCompactionSummaryMessage("new merge", "test")
	merge.CompactionBlock, merge.CompactionParents, merge.CompactionDepth = true, 2, 1
	tail := userText("tail")
	before := []llm.Message{anchor, old, old, tail}
	after := []llm.Message{anchor, old, old, merge, fold, tail}
	want := []llm.Message{anchor, old, old, fold, tail}
	got, ok := qualityBeforeMerge(before, after)
	if !ok || !reflect.DeepEqual(got, want) || after[3].Content != merge.Content {
		t.Fatalf("before_merge=%v valid=%v", got, ok)
	}
	if _, ok := qualityBeforeMerge(before, want); ok {
		t.Fatal("accepted an ordinary fold as a merge")
	}
}

func TestCompactionQualityCheckpoint(t *testing.T) {
	meta := qualityMetadata{Model: "fixture", Rounds: 50}
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	c := qualityLoadCheckpoint(t, path, meta)
	suffix, ok := strings.CutPrefix(c.SessionID, "sess_")
	if _, err := hex.DecodeString(suffix); !ok || suffix == "" || err != nil {
		t.Errorf("unexpected new session ID %q", c.SessionID)
	}
	// Checkpoints written before the switch to session.NewSessionID still resume.
	c.SessionID = "sess_quality_0123456789abcdef"
	feedback := &chainMergeFeedback{limit: 9, successes: 2, cooldown: 3, pairFailures: 1}
	feedback.awaitingMain.Store(true)
	c.Round, c.Folds, c.Merges, c.MergeCalls, c.MergedRows = 1, 1, 1, 2, 4
	c.Feedback = qualityCaptureFeedback(feedback)
	c.Rows = []llm.Message{userText("synthetic transcript")}
	c.Raw = []llm.Message{userText("one"), userText("two"), userText("three"), userText("four")}
	qualitySaveCheckpoint(t, path, c)
	got := qualityLoadCheckpoint(t, path, meta)
	if !reflect.DeepEqual(got, c) {
		t.Fatalf("checkpoint round trip failed: got %+v", got)
	}
	var restored chainMergeFeedback
	got.Feedback.restore(&restored)
	if want := qualityCaptureFeedback(feedback); *qualityCaptureFeedback(&restored) != *want {
		t.Fatal("adaptive feedback did not survive checkpoint restoration")
	}
	c.Round, c.Folds = 2, 2
	c.Raw = append(c.Raw, c.Raw...)
	qualitySaveCheckpoint(t, path, c)
	if got := qualityLoadCheckpoint(t, path, meta); got.Round != 2 || got.SessionID != c.SessionID {
		t.Fatal("checkpoint did not replace the previous round")
	}
}
