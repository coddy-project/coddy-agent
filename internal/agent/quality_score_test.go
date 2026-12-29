package agent

import (
	"strings"
	"testing"
)

func TestCompactionQualityScoring(t *testing.T) {
	facts := []qualityFact{{"A", "alpha-10", "", 1}, {"B", "alpha-11", "", 1}, {"C", "new", "old", 2}, {"D", "unknown", "", 2}, {"E", "unknown", "", 2}, {"F", "z", "", 1}, {"G", "yes", "", 1}}
	got := scoreQuality(facts, "A=alpha-101\nB=alpha-11\nC=old\nD=unknown\nE=made-up\nG=yes\nG=no")
	if got.Correct != 1 || got.Known != 5 || got.Stale != 1 || got.Invented != 1 || got.UnknownCorrect != 1 || got.Invalid != 2 || got.ByRound[1] != 1 {
		t.Fatalf("score=%+v", got)
	}
}

type qualityFact struct {
	key, value, old string
	round           int
}

type qualityScore struct {
	Known, Correct, Stale, UnknownCorrect, Invented, Invalid int
	ByRound                                                  map[int]int
	Missed                                                   []string
}

func scoreQuality(facts []qualityFact, answer string) qualityScore {
	values := map[string]string{}
	for _, line := range strings.Split(answer, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, duplicate := values[key]; duplicate {
			values[key] = ""
			continue
		}
		values[key] = strings.TrimSpace(value)
	}
	s := qualityScore{ByRound: map[int]int{}}
	for _, f := range facts {
		got := values[f.key]
		if f.value != "unknown" {
			s.Known++
		}
		switch {
		case got == "":
			s.Invalid++
		case f.value == "unknown":
			if got == "unknown" {
				s.UnknownCorrect++
			} else {
				s.Invented++
			}
		case got == f.value:
			s.Correct++
			s.ByRound[f.round]++
		case got == f.old:
			s.Stale++
		}
		if got != f.value {
			s.Missed = append(s.Missed, f.key)
		}
	}
	return s
}
