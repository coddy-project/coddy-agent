package skills

import (
	"fmt"
	"testing"
)

func BenchmarkFilterAllowed(b *testing.B) {
	for _, n := range []int{32, 1024} {
		catalog := make([]*Skill, n)
		names := make([]string, n)
		for i := range catalog {
			names[i] = fmt.Sprintf("skill-%04d", i)
			catalog[i] = &Skill{FilePath: names[i] + ".md"}
		}
		for _, count := range []int{0, 1, n / 2} {
			b.Run(fmt.Sprintf("catalog=%d/selected=%d", n, count), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if got := (Policy{}).Narrow(names[:count], nil).Filter(catalog); len(got) != count {
						b.Fatalf("got %d skills, want %d", len(got), count)
					}
				}
			})
		}
	}
}
