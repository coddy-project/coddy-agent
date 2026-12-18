//go:build http

package httpserver

import (
	"context"
	"encoding/json"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (s *Server) sessionSearchTurn(ctx context.Context, st *session.State, metadata json.RawMessage) context.Context {
	if st == nil || session.IsPrintOrigin(st.GetOrigin()) || session.IsGatewayOrigin(st.GetOrigin()) || !httpWakeProfileFromMetadata(metadata).WebUI {
		return ctx
	}
	store := s.mgr.FileStore()
	if store == nil {
		return ctx
	}
	return session.WithSessionSearchCapability(ctx, st.GetID(), store, func(id string) bool {
		return s.mgr.SessionTurnActiveInProcess(id) || session.TurnLockHeld(store.SessionPath(id))
	})
}
