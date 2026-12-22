//go:build !unix

package updates

import "context"

// TakeReadiness is unused on platforms where online replacement is unavailable.
func TakeReadiness() (func() error, bool) { return nil, false }

// ReplacementSupported reports whether online process replacement is available.
func ReplacementSupported() bool { return false }

// Restart refuses to race the Windows update helper, which waits for this process.
func (h *Handoff) Restart() error { return errUpdateRestartUnavailable }

// StartupGuard is unused on platforms without archive restart.
type StartupGuard struct{}

func (*Handoff) GuardStartup(context.Context) (*StartupGuard, error) { return nil, nil }
func (*StartupGuard) Context() context.Context                       { return context.Background() }
func (*StartupGuard) Ready()                                         {}
func (*StartupGuard) SettleOnReturn(error)                           {}
func (*StartupGuard) Finish(err error) error                         { return err }
