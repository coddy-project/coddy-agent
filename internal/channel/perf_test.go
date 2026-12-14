package channel

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestLocalMeasureDoesNotAllocate(t *testing.T) {
	s := NewSender(nil, extensions.ChannelManifest{})
	text := strings.Repeat("a界\U00010400", 100)
	ctx := t.Context()
	if n := testing.AllocsPerRun(10, func() {
		units, err := s.Measure(ctx, text, "")
		if err != nil || units != 400 {
			t.Fatalf("got %d, %v", units, err)
		}
	}); n != 0 {
		t.Fatalf("allocated %v times per measurement", n)
	}
}

func BenchmarkSplitLocal(b *testing.B) {
	s := NewSender(nil, extensions.ChannelManifest{Limits: &extensions.ChannelLimits{TextUnits: 4000}})
	text := strings.Repeat("a界\U00010400", 32000)
	b.ReportAllocs()
	for b.Loop() {
		if pieces, err := s.Split(b.Context(), text, ""); err != nil || len(pieces) != 32 {
			b.Fatalf("got %d pieces, %v", len(pieces), err)
		}
	}
}
