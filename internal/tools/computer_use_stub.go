//go:build !computeruse

package tools

import (
	"context"
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const ComputerUseBuilt = false

func registerComputerUse(*Registry, *config.Config) bool { return false }
func AcquireDesktop(ctx context.Context) (context.Context, func(), error) {
	return ctx, nil, errors.New("computer_use is not built in")
}
