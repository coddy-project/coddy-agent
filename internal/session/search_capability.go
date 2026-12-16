package session

import "context"

type searchCapabilityKey struct{}
type searchCapability struct {
	id         string
	store      *FileStore
	turnActive func(string) bool
}

// WithSessionSearchCapability grants this turn access to the session listing.
// Only trusted interactive surfaces should call it; the grant is bound to the
// session ID so a child turn inheriting the context cannot use it.
func WithSessionSearchCapability(ctx context.Context, id string, store *FileStore, turnActive func(string) bool) context.Context {
	return context.WithValue(ctx, searchCapabilityKey{}, searchCapability{id, store, turnActive})
}

// SessionSearchCapability returns the grant only for its intended session.
func SessionSearchCapability(ctx context.Context, id string) (*FileStore, func(string) bool, bool) {
	c, ok := ctx.Value(searchCapabilityKey{}).(searchCapability)
	return c.store, c.turnActive, ok && id != "" && c.id == id && c.store != nil && c.turnActive != nil
}
