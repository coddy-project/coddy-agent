package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/cucumber/godog"
)

type timedMergeProvider struct {
	*mergeBudgetProvider
	deadlines  []time.Time
	failure    error
	firstMerge *llm.Response
	stall      bool
}

func (p *timedMergeProvider) Complete(ctx context.Context, req []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	if len(p.requests) > 0 {
		deadline, _ := ctx.Deadline()
		p.deadlines = append(p.deadlines, deadline)
		if p.stall {
			p.requests = append(p.requests, req)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if p.failure != nil && len(p.deadlines) == 1 {
			p.requests = append(p.requests, req)
			return nil, p.failure
		}
		if p.firstMerge != nil && len(p.deadlines) == 1 {
			p.requests = append(p.requests, req)
			return p.firstMerge, nil
		}
	}
	return p.mergeBudgetProvider.Complete(ctx, req, tools)
}

func observeMerge(ag *Agent, p *mergeBudgetProvider) *timedMergeProvider {
	probe := &timedMergeProvider{mergeBudgetProvider: p}
	ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return probe, nil }
	return probe
}

func TestPromptCacheBoundedMerge(t *testing.T) {
	suite := godog.TestSuite{
		Name: "bounded_merge",
		Options: &godog.Options{
			Format:   "progress",
			Paths:    []string{"../../features/prompt_cache_merge.feature"},
			TestingT: t,
		},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var ag *Agent
			var p *timedMergeProvider
			var before []llm.Message
			var result *CompactionResult
			sc.Step(`^a session with a fixed first summary and two large summaries in the last request$`, func() {
				a, st, provider := mergeBudgetSession(t, true, 1000, 80000, 40000)
				a.cfg.Models[0].MaxContextTokens = 272000
				ag, p, before = a, observeMerge(a, provider), windowOf(st)
			})
			sc.Step(`^compaction adds another block$`, func() error {
				res, err := ag.CompactSession(t.Context(), CompactOptions{})
				if err != nil {
					return err
				}
				if res.MergedSummaries != 2 || len(p.requests) != 2 {
					return fmt.Errorf("merge failed: %s (%d calls)", res.MergeError, len(p.requests))
				}
				return nil
			})
			sc.Step(`^the merge keeps the original prefix and uses the remaining chain budget$`, func() error {
				req := p.requests[1]
				if len(req) != 5 || req[0].Content != pcTurnSystem || req[1].Content != before[0].Content ||
					req[2].Content != before[1].Content || req[3].Content != before[2].Content || !req[4].Ephemeral || !strings.Contains(req[4].Content, "43821 estimated tokens") || !strings.Contains(req[4].Content, "last 2 summaries") || windowOf(sessionStatePtr(ag.state))[0].Content != before[0].Content {
					return errors.New("missing cached prefix or dynamic target")
				}
				return nil
			})
			sc.Step(`^the merge has a deadline within three minutes$`, func() error {
				if len(p.deadlines) != 1 || p.deadlines[0].IsZero() || time.Until(p.deadlines[0]) > 3*time.Minute {
					return fmt.Errorf("unexpected merge deadlines %v", p.deadlines)
				}
				return nil
			})
			sc.Step(`^a cached summary chain whose first merge is cut off$`, func() {
				a, st, provider := mergeBudgetSession(t, true, 6000, 6000, 6000, 6000)
				ag, p, before = a, observeMerge(a, provider), windowOf(st)
				p.firstMerge = &llm.Response{Content: "discard me", StopReason: "max_tokens"}
			})
			sc.Step(`^a cached chain with a prior merge and two fresh blocks$`, func() {
				a, st, provider := mergeBudgetSession(t, true, 1000, 3000, 5000, 5000)
				rows := st.GetMessages()
				rows[1].CompactionBlock = false
				rows[1].CompactionKeepFirst = true
				st.ReplaceMessagesWithoutPersist(rows)
				ag, p, before = a, observeMerge(a, provider), windowOf(st)
			})
			sc.Step(`^the two fresh blocks alone are replaced on the unchanged prefix$`, func() error {
				if result.MergedSummaries != 2 || len(p.requests) != 2 {
					return fmt.Errorf("merged %d, requests %d", result.MergedSummaries, len(p.requests))
				}
				req := p.requests[1]
				if len(req) != 6 || !req[5].Ephemeral || !strings.Contains(req[5].Content, "last 2 summaries") {
					return errors.New("merge instruction does not isolate the pair")
				}
				for i, m := range before[:4] {
					if !sameSentMessage(req[i+1], m) {
						return fmt.Errorf("prefix changed at %d", i)
					}
				}
				got := windowOf(sessionStatePtr(ag.state))
				if len(got) < 4 || got[0].Content != before[0].Content || got[1].Content != before[1].Content || !strings.HasSuffix(got[2].Content, p.reply.Content) || !strings.HasSuffix(got[3].Content, p.summary) {
					return errors.New("wrong replacement boundary")
				}
				return nil
			})
			sc.Step(`^the session is compacted$`, func() (err error) {
				result, err = ag.CompactSession(t.Context(), CompactOptions{})
				return err
			})
			sc.Step(`^a smaller group after the first summary is merged under the original deadline$`, func() error {
				if result.MergedSummaries != 2 || result.MergeError != "" || len(p.requests) != 3 || len(p.deadlines) != 2 {
					return fmt.Errorf("want a successful pair after one retry, got %+v (%d calls)", result, len(p.requests))
				}
				large, small := p.requests[1], p.requests[2]
				if len(large) != 6 || len(small) != 5 || small[0].Content != pcTurnSystem ||
					small[1].Content != before[0].Content || small[2].Content != before[1].Content || small[3].Content != before[2].Content || !small[4].Ephemeral ||
					p.deadlines[0].IsZero() || !p.deadlines[0].Equal(p.deadlines[1]) {
					return errors.New("retry lost the earliest cached prefix or changed the deadline")
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("bounded merge failed")
	}
}

func TestPromptCacheMergeTransportFailure(t *testing.T) {
	ag, st, provider := mergeBudgetSession(t, true, 1000, 6000, 5000)
	p := observeMerge(ag, provider)
	p.failure = io.ErrUnexpectedEOF
	res, err := ag.CompactSession(t.Context(), CompactOptions{})
	if err != nil || len(p.requests) != 2 || res.MergeError == "" || summaryRowsOf(st) != 4 {
		t.Fatalf("err=%v calls=%d rows=%d", err, len(p.requests), summaryRowsOf(st))
	}
}

func TestFlattenedMergeSharesDeadline(t *testing.T) {
	ag, _, provider := mergeBudgetSession(t, false, 1000, 11000, 10000)
	p := observeMerge(ag, provider)
	_, err := ag.CompactSession(t.Context(), CompactOptions{})
	if err != nil || len(p.deadlines) < 2 || p.deadlines[0].IsZero() {
		t.Fatalf("err=%v deadlines=%v", err, p.deadlines)
	}
	for _, d := range p.deadlines[1:] {
		if !d.Equal(p.deadlines[0]) {
			t.Fatal("deadline reset between passes")
		}
	}
}

func TestPromptCacheMergePreflightFallback(t *testing.T) {
	ag, st, provider := mergeBudgetSession(t, true, 1000, 6000, 5000)
	p := observeMerge(ag, provider)
	p.failure = llm.ErrResponsesAuxiliaryIncompatible
	res, err := ag.CompactSession(t.Context(), CompactOptions{})
	if err != nil || len(p.requests) != 3 || res.MergedSummaries != 2 || summaryRowsOf(st) != 5 ||
		!strings.HasSuffix(windowOf(st)[1].Content, p.reply.Content) || !p.deadlines[0].Equal(p.deadlines[1]) {
		t.Fatalf("err=%v calls=%d rows=%d deadlines=%v", err, len(p.requests), summaryRowsOf(st), p.deadlines)
	}
}

func TestPromptCacheMergeDeadlinePreservesFold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ag, st, provider := mergeBudgetSession(t, true, 1000, 6000, 5000)
		p := observeMerge(ag, provider)
		p.stall = true
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		start := time.Now()
		res, err := ag.CompactSession(ctx, CompactOptions{})
		if err != nil || ctx.Err() != nil || time.Since(start) != 3*time.Minute || len(p.requests) != 2 || summaryRowsOf(st) != 4 || res.MergeError != context.DeadlineExceeded.Error() {
			t.Fatalf("err=%v parent=%v elapsed=%s calls=%d rows=%d result=%+v", err, ctx.Err(), time.Since(start), len(p.requests), summaryRowsOf(st), res)
		}
	})
}
