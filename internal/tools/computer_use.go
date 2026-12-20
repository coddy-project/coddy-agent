//go:build computeruse

package tools

import (
	"context"

	"github.com/EvilFreelancer/coddy-agent/external/computeruse"
	desktop "github.com/EvilFreelancer/coddy-agent/external/computeruse/tool"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const ComputerUseBuilt = computeruse.NativeAvailable

func registerComputerUse(r *Registry, cfg *config.Config) bool {
	if !ComputerUseBuilt || cfg == nil || !cfg.ComputerUse.Enable {
		return false
	}
	r.Register(desktop.New(cfg.ComputerUse))
	return true
}

func AcquireDesktop(ctx context.Context) (context.Context, func(), error) {
	return computeruse.Acquire(ctx)
}
