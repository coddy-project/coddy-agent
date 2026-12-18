//go:build gateway || gateway.telegram || gateway.pachca

package access

import (
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// AdminOnlyNote is what a bot says, and what the agent is told, when somebody
// who is not its admin asks for what only an admin may do.
const AdminOnlyNote = session.ToolResultTurnNoteAdminOnly

// NonAdminTurn keeps the gateway restriction identical to extension channels.
func NonAdminTurn() *session.TurnRestriction {
	return session.NonAdminTurn()
}

// KeyIsAdmin reports whether the conversation a session key names belongs to
// an admin: a direct chat or an individual group session by its person, a
// group whose isolation is admin by definition, a shared group never (it is
// everybody's).
func KeyIsAdmin(key string, p Policy) bool {
	parts := strings.Split(key, ":")
	switch {
	case len(parts) == 3 && parts[1] == "user":
		return idIsAdmin(parts[2], p)
	case len(parts) == 5 && parts[1] == "chat" && parts[3] == "user":
		return idIsAdmin(parts[4], p)
	case len(parts) == 4 && parts[1] == "chat" && parts[3] == "admin":
		return true
	}
	return false
}

func idIsAdmin(s string, p Policy) bool {
	id, err := strconv.ParseInt(s, 10, 64)
	return err == nil && p.IsAdmin(id)
}

var _ Policy = (*config.TelegramGatewayConfig)(nil)
