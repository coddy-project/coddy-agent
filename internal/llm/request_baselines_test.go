package llm

import "testing"

func TestPromptCacheBaselineCapacityAndParallelLease(t *testing.T) {
	s := requestBaselines[int]{limit: 2}
	a, _ := s.begin(1)
	b, _ := s.begin(2)
	if slot, got := s.begin(3); slot != nil || got.reason != "baseline_capacity" {
		t.Fatalf("full with active turns: slot %v, result %+v", slot, got)
	}
	if slot, got := s.begin(1); slot != nil || got.reason != "parallel_turn" || got.snapshot != 0 {
		t.Fatalf("overlapping turn touched the active lease: slot %v, result %+v", slot, got)
	}
	s.finish(a, baselineResult[int]{snapshot: 11})
	s.finish(b, baselineResult[int]{snapshot: 22})
	b, prior := s.begin(2)
	if prior.snapshot != 22 {
		t.Fatalf("session 2 snapshot = %+v", prior)
	}
	c, prior := s.begin(3)
	if c == nil || prior.reason != "no_retained_baseline" || len(s.byID) != 2 {
		t.Fatalf("idle eviction did not make room: slot %v, result %+v", c, prior)
	}
	s.discard(2) // a disabled overlapping observer must not disturb a live lease
	s.finish(b, baselineResult[int]{snapshot: 23})
	s.finish(c, baselineResult[int]{snapshot: 33})
	b, prior = s.begin(2)
	if prior.snapshot != 23 {
		t.Fatalf("parallel discard lost the real turn's baseline: %+v", prior)
	}
	s.finish(b, prior)
	s.discard(2)
	a, prior = s.begin(1)
	if a == nil || prior.reason != "no_retained_baseline" || prior.snapshot != 0 {
		t.Fatalf("evicted session inherited a snapshot: slot %v, result %+v", a, prior)
	}
}
