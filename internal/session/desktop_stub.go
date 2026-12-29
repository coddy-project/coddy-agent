//go:build !computeruse || !linux || android

package session

import "context"

type desktopLifecycle struct{}
type desktopState struct{}

func desktopFor(*Manager) desktopState   { return desktopState{} }
func (*State) closeDesktop()             {}
func (*desktopLifecycle) close(*Manager) {}

// DesktopContext leaves drivers without chat-scoped resources unchanged.
func (*State) DesktopContext(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}
