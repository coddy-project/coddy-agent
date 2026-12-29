package remote

import (
	"context"
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

// PortableViews is only used on the authenticated local console transport.
// The service owns the event feed, the guest and the session workspace.
func (h *Handler) PortableViews(ctx context.Context, session, token string, w, height int, in *extensionviews.Input, closeLease bool) ([]extensionviews.Frame, string, error) {
	if h.opts.LocalCWD == "" {
		return nil, "", errors.New("console IPC required")
	}
	var result struct {
		Token    string
		Frames   []extensionviews.Frame
		Accepted bool
	}
	body := map[string]any{"session": session, "token": token, "width": w, "height": height, "input": in, "close": closeLease}
	if viewport, ok := extensionviews.ViewportFromContext(ctx); ok && !closeLease {
		body["viewport"] = viewport
	}
	err := h.postJSON(ctx, "/coddy/extensions/views", body, &result)
	if in != nil {
		in.Handled = result.Accepted
	}
	return result.Frames, result.Token, err
}
