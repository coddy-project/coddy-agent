package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (c *extensionMessengerConversation) Command(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	return c.commandDispatch(ctx, request)
}

func (c *extensionMessengerConversation) commandDispatch(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	if err := c.checkCommandAccess(request.Message.Name, request.Peer); err != nil {
		return channel.CommandResult{}, err
	}
	switch request.Message.Name {
	case "clear":
		return c.commandClear(request)
	case "resume":
		return c.commandResume(ctx, request)
	case "context":
		return c.commandContext(request)
	case "model":
		return c.commandModel(ctx, request)
	case "mcp":
		return c.commandMCP(ctx, request)
	case "goal":
		return channel.CommandResult{Kind: "prompt", Text: "/goal " + strings.TrimSpace(request.Message.Arguments)}, nil
	default:
		if result, found, err := c.runContributedCommand(ctx, request); found {
			return c.finishContributedCommand(ctx, request, result, err)
		}
		text := "/" + request.Message.Name
		if request.Message.Arguments != "" {
			text += " " + request.Message.Arguments
		}
		return channel.CommandResult{Kind: "prompt", Text: text}, nil
	}
}

func (c *extensionMessengerConversation) channelPolicy() config.ExtensionChannelPolicy {
	if c.runtime == nil || c.runtime.Mgr == nil || c.runtime.Mgr.Cfg() == nil {
		return config.ExtensionChannelPolicy{}
	}
	return c.runtime.Mgr.Cfg().Extensions.Channels[c.entry.ID+"/"+c.channel.ID]
}

func (c *extensionMessengerConversation) channelAdmins() []string {
	return append([]string(nil), c.channelPolicy().Admins...)
}

func (c *extensionMessengerConversation) channelAdmin(userID string) bool {
	for _, id := range c.channelPolicy().Admins {
		if id == userID {
			return true
		}
	}
	return false
}

func (c *extensionMessengerConversation) restrictionFor(peer channel.Peer) *session.TurnRestriction {
	if !c.channelAdmin(peer.UserID) {
		return session.NonAdminTurn()
	}
	return nil
}

func (c *extensionMessengerConversation) checkPeerAccess(peer channel.Peer) error {
	if c.runtime == nil || c.runtime.Mgr == nil || c.runtime.Mgr.Cfg() == nil {
		return nil
	}
	policy := c.channelPolicy()
	admin := c.channelAdmin(peer.UserID)
	if peer.IsGroup {
		chat, named := policy.Chats[peer.ChatID]
		access := policy.DefaultAccess
		if named && chat.Access != "" {
			access = chat.Access
		}
		listed := false
		for _, id := range chat.Users {
			if id == peer.UserID {
				listed = true
				break
			}
		}
		switch access {
		case "deny":
			return &extensions.HostCallError{Code: "permission_denied", Message: "this chat is not allowed by the channel policy"}
		case "admins":
			if !admin && !listed {
				return &extensions.HostCallError{Code: "permission_denied", Message: "this user is not allowed in the group by the channel policy"}
			}
		default:
			if len(chat.Users) > 0 && !admin && !listed {
				return &extensions.HostCallError{Code: "permission_denied", Message: "this user is not allowed in the group by the channel policy"}
			}
		}
	} else if (policy.DefaultAccess == "deny" || policy.DefaultAccess == "admins") && !admin {
		return &extensions.HostCallError{Code: "permission_denied", Message: "this user is not allowed by the channel policy"}
	}
	return nil
}

func (c *extensionMessengerConversation) checkCommandAccess(name string, peer channel.Peer) error {
	if err := c.checkPeerAccess(peer); err != nil {
		return err
	}
	cfg := c.runtime.Mgr.Cfg()
	if cfg == nil {
		return nil
	}
	admin := false
	for _, id := range cfg.Extensions.Channels[c.entry.ID+"/"+c.channel.ID].Admins {
		if id == peer.UserID {
			admin = true
			break
		}
	}
	if commandNeedsAdmin(name) && !admin {
		return &extensions.HostCallError{Code: "permission_denied", Message: "this command requires an administrator named by extensions.channels"}
	}
	return nil
}

func commandNeedsAdmin(name string) bool {
	switch name {
	case "clear", "resume", "model", "mcp":
		return true
	default:
		return false
	}
}

func (c *extensionMessengerConversation) commandClear(request channel.CommandRequest) (channel.CommandResult, error) {
	id, err := c.clearSession(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	return channel.CommandResult{Kind: "answer", Text: "Started a new session; the previous session is kept on disk.", SessionID: id}, nil
}

func (c *extensionMessengerConversation) commandResume(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	result, err := c.runtime.Mgr.HandleSessionList(ctx, acp.SessionListParams{})
	if err != nil {
		return channel.CommandResult{}, err
	}
	if result == nil || len(result.Sessions) == 0 {
		return channel.CommandResult{Kind: "answer", Text: "No sessions to resume yet."}, nil
	}
	query := strings.TrimSpace(request.Message.Arguments)
	rows := make([]acp.SessionListInfo, 0, len(result.Sessions))
	for _, row := range result.Sessions {
		if c.ownsSession(request.Peer, row.SessionID) {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return channel.CommandResult{Kind: "answer", Text: "No sessions to resume yet."}, nil
	}
	if query != "" {
		rows = matchMessengerSessions(rows, query)
	}
	if len(rows) == 0 {
		return channel.CommandResult{Kind: "answer", Text: "No session matches " + query}, nil
	}
	if query != "" && len(rows) == 1 {
		return c.resumeOne(ctx, request, rows[0])
	}
	options := make([]channel.CommandOption, 0, min(len(rows), 32))
	for _, row := range rows[:min(len(rows), 32)] {
		label := row.SessionID
		if row.Title != nil && strings.TrimSpace(*row.Title) != "" {
			label = strings.TrimSpace(*row.Title)
		}
		options = append(options, channel.CommandOption{ID: row.SessionID, Label: label})
	}
	return channel.CommandResult{Kind: "options", Name: "resume", Text: "Choose a session to resume", Options: options}, nil
}

func matchMessengerSessions(rows []acp.SessionListInfo, query string) []acp.SessionListInfo {
	for _, row := range rows {
		if row.SessionID == query {
			return []acp.SessionListInfo{row}
		}
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var out []acp.SessionListInfo
	for _, row := range rows {
		title := ""
		if row.Title != nil {
			title = *row.Title
		}
		if strings.HasPrefix(strings.ToLower(row.SessionID), query) || strings.Contains(strings.ToLower(title), query) {
			out = append(out, row)
		}
	}
	return out
}

func (c *extensionMessengerConversation) resumeOne(ctx context.Context, request channel.CommandRequest, row acp.SessionListInfo) (channel.CommandResult, error) {
	if err := c.resumeSession(request.Peer, row.SessionID); err != nil {
		return channel.CommandResult{}, err
	}
	label := row.SessionID
	if row.Title != nil && strings.TrimSpace(*row.Title) != "" {
		label = strings.TrimSpace(*row.Title)
	}
	return channel.CommandResult{Kind: "answer", Text: "Resumed " + label + ". Send a message to continue it.", SessionID: row.SessionID}, nil
}

func (c *extensionMessengerConversation) commandContext(request channel.CommandRequest) (channel.CommandResult, error) {
	id, err := c.sessionFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	cwd, _, err := c.workspaceFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	state, err := c.runtime.Mgr.EnsureHTTPSessionAs(context.Background(), id, cwd, "")
	if err != nil {
		return channel.CommandResult{}, err
	}
	breakdown := state.GetLastContextBreakdown()
	if breakdown == nil {
		return channel.CommandResult{Kind: "answer", Text: "No context usage data yet; send a message first.", SessionID: id}, nil
	}
	rows := []struct {
		name  string
		value int
	}{
		{"Conversation", breakdown.Conversation}, {"System prompt", breakdown.SystemPrompt},
		{"Tool definitions", breakdown.ToolDefinitions}, {"Rules", breakdown.Rules}, {"Skills", breakdown.Skills},
		{"MCP", breakdown.MCP}, {"Subagents", breakdown.Subagents},
	}
	var text strings.Builder
	text.WriteString("Context usage of " + id)
	for _, row := range rows {
		if row.value > 0 {
			fmt.Fprintf(&text, "\n- %s: %d tokens", row.name, row.value)
		}
	}
	fmt.Fprintf(&text, "\n\nTotal: approximately %d tokens (runes / 4)", breakdown.EstimatedTotal)
	return channel.CommandResult{Kind: "answer", Text: text.String(), SessionID: id}, nil
}

func (c *extensionMessengerConversation) commandModel(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	cfg := c.runtime.Mgr.Cfg()
	if cfg == nil || len(cfg.ChatModels()) == 0 {
		return channel.CommandResult{}, errors.New("no models are configured")
	}
	id, err := c.sessionFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	value := strings.TrimSpace(request.Message.Arguments)
	if value != "" {
		cwd, _, err := c.workspaceFor(request.Peer)
		if err != nil {
			return channel.CommandResult{}, err
		}
		return c.applyModel(ctx, id, cwd, value)
	}
	options := make([]channel.CommandOption, 0, len(cfg.ChatModels()))
	for _, model := range cfg.ChatModels() {
		options = append(options, channel.CommandOption{ID: model.Model, Label: model.Model})
	}
	return channel.CommandResult{Kind: "options", Name: "model", Text: "Choose an LLM model", Options: options, SessionID: id}, nil
}

func (c *extensionMessengerConversation) applyModel(ctx context.Context, id, cwd, value string) (channel.CommandResult, error) {
	if _, err := c.runtime.Mgr.EnsureHTTPSessionAs(ctx, id, cwd, ""); err != nil {
		return channel.CommandResult{}, err
	}
	if _, err := c.runtime.Mgr.HandleSessionSetConfigOption(ctx, acp.SessionSetConfigOptionParams{
		SessionID: id, ConfigID: "model", Value: value,
	}); err != nil {
		return channel.CommandResult{}, err
	}
	return channel.CommandResult{Kind: "answer", Text: "Model switched to " + value, SessionID: id}, nil
}

func (c *extensionMessengerConversation) commandMCP(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	cwd, _, err := c.workspaceFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	servers, err := c.runtime.Mgr.MCPServers(ctx, cwd)
	if err != nil {
		return channel.CommandResult{}, err
	}
	arguments := strings.Fields(strings.TrimSpace(request.Message.Arguments))
	if len(arguments) == 0 {
		var text strings.Builder
		text.WriteString("MCP servers:")
		for _, server := range servers {
			fmt.Fprintf(&text, "\n- %s: %s", server.Name, serverStatus(server.Enabled))
		}
		return channel.CommandResult{Kind: "answer", Text: text.String()}, nil
	}
	if len(arguments) != 2 || arguments[1] != "on" && arguments[1] != "off" {
		return channel.CommandResult{}, errors.New("usage: /mcp <name> on|off")
	}
	if err := c.runtime.Mgr.SetMCPEnabled(ctx, cwd, arguments[0], "", arguments[1] == "on"); err != nil {
		return channel.CommandResult{}, err
	}
	return channel.CommandResult{Kind: "answer", Text: "MCP server " + arguments[0] + " is now " + arguments[1]}, nil
}

func serverStatus(connected bool) string {
	if connected {
		return "enabled"
	}
	return "disabled"
}

type contributedCommandResult struct {
	Message string `json:"message,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

func (c *extensionMessengerConversation) runContributedCommand(ctx context.Context, request channel.CommandRequest) (contributedCommandResult, bool, error) {
	entry, found := extensions.FindCommand(c.runtime.Paths.Home, request.Message.Name)
	if !found {
		return contributedCommandResult{}, false, nil
	}
	if err := c.checkContributedCommandAccess(request.Peer); err != nil {
		return contributedCommandResult{}, true, err
	}
	state, err := c.commandState(request.Peer)
	if err != nil {
		return contributedCommandResult{}, true, err
	}
	runtime, err := extensions.RuntimeForHome(c.runtime.Paths.Home)
	if err != nil {
		return contributedCommandResult{}, true, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	response, err := runtime.InvokeSession(callCtx, entry, "command.run", extensions.SessionContext{
		ID: state.GetID(), CWD: state.GetCWD(), Mode: state.GetMode(), Model: state.EffectiveModelID(c.runtime.Mgr.Cfg()),
	}, map[string]any{"command": request.Message.Name, "args": request.Message.Arguments}, c.commandHost(state.GetCWD()))
	if err != nil {
		return contributedCommandResult{}, true, err
	}
	var result contributedCommandResult
	if err := json.Unmarshal(response, &result); err != nil {
		return contributedCommandResult{}, true, err
	}
	return result, true, nil
}

func (c *extensionMessengerConversation) checkContributedCommandAccess(peer channel.Peer) error {
	if err := c.checkPeerAccess(peer); err != nil {
		return err
	}
	if !c.channelAdmin(peer.UserID) {
		return &extensions.HostCallError{Code: "permission_denied", Message: "this command requires an administrator named by extensions.channels"}
	}
	return nil
}

func (c *extensionMessengerConversation) commandHost(cwd string) extensions.Host {
	if host, ok := c.host.(*extensions.LocalHost); ok {
		copy := *host
		copy.CWD = cwd
		return &copy
	}
	return c.host
}

func (c *extensionMessengerConversation) commandState(peer channel.Peer) (*session.State, error) {
	id, err := c.sessionFor(peer)
	if err != nil {
		return nil, err
	}
	cwd, _, err := c.workspaceFor(peer)
	if err != nil {
		return nil, err
	}
	return c.runtime.Mgr.EnsureHTTPSessionAs(context.Background(), id, cwd, "")
}

func (c *extensionMessengerConversation) finishContributedCommand(ctx context.Context, request channel.CommandRequest, result contributedCommandResult, err error) (channel.CommandResult, error) {
	if err != nil {
		return channel.CommandResult{}, err
	}
	if result.Mode != "" {
		admin := false
		if cfg := c.runtime.Mgr.Cfg(); cfg != nil {
			for _, id := range cfg.Extensions.Channels[c.entry.ID+"/"+c.channel.ID].Admins {
				if id == request.Peer.UserID {
					admin = true
					break
				}
			}
		}
		if !admin {
			return channel.CommandResult{}, &extensions.HostCallError{Code: "permission_denied", Message: "changing the session mode requires an administrator named by extensions.channels"}
		}
		state, err := c.commandState(request.Peer)
		if err != nil {
			return channel.CommandResult{}, err
		}
		switch result.Mode {
		case "agent", "plan", "ask":
			state.SetMode(result.Mode)
		default:
			if _, found := extensions.FindMode(c.runtime.Paths.Home, result.Mode); !found {
				return channel.CommandResult{}, fmt.Errorf("extension command selected unknown or disabled mode %q", result.Mode)
			}
			state.SetMode(result.Mode)
		}
	}
	if result.Prompt != "" {
		return channel.CommandResult{Kind: "prompt", Text: result.Prompt}, nil
	}
	return channel.CommandResult{Kind: "answer", Text: result.Message}, nil
}
