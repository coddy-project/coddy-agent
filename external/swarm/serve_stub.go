//go:build !swarm

package swarm

import (
	"context"
	"errors"
)

// Available reports whether this binary can run the relay.
const Available = false

// ParentCredentials is a placeholder for builds without the relay.
type ParentCredentials struct{}

// Reserved is always false when no relay can run.
func (*ParentCredentials) Reserved(string) bool { return false }

// Serve reports that the relay was left out of this build.
func Serve(context.Context, Options) error {
	return errors.New("swarm: not built in (rebuild with -tags swarm)")
}
