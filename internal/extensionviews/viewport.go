package extensionviews

import "context"

// Viewport describes the inner cell dimensions of one CLI panel.
type Viewport struct {
	Key    string `json:"key"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type viewportKey struct{}

// WithViewport requests a viewport for one CLI panel for the duration of a step.
func WithViewport(ctx context.Context, viewport Viewport) context.Context {
	return context.WithValue(ctx, viewportKey{}, viewport)
}

// ViewportFromContext retrieves the optional viewport for forwarding over local IPC.
func ViewportFromContext(ctx context.Context) (Viewport, bool) {
	viewport, ok := ctx.Value(viewportKey{}).(Viewport)
	return viewport, ok && viewport.Key != ""
}
