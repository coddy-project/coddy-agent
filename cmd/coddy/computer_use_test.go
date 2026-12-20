package main

import (
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestUnbuiltSectionsFollowComputerUseSupport(t *testing.T) {
	unbuilt := unbuiltSections(subsystemDeps{metrics: newMetricsWiring(nil)})
	if got, want := slices.Contains(unbuilt, "computer_use"), !tools.ComputerUseBuilt; got != want {
		t.Fatalf("computer_use in unbuilt sections = %v, want %v (ComputerUseBuilt = %v; sections = %v)", got, want, tools.ComputerUseBuilt, unbuilt)
	}
}
