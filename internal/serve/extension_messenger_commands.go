package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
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
	case "help", "start":
		help := c.reply("help_text", "/help, /start, /context, /goal, /stop\nAdmin commands: /clear, /resume, /history, /model, /mcp")
		if request.Message.Name == "start" {
			help = c.reply("start_text", help)
		}
		return channel.CommandResult{Kind: "answer", Text: help}, nil
	case "clear":
		return c.commandClear(request)
	case "resume":
		return c.commandResume(ctx, request)
	case "history":
		return c.commandHistory(ctx, request)
	case "context":
		return c.commandContext(ctx, request)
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

func (c *extensionMessengerConversation) reply(key, fallback string, replacements ...string) string {
	text := strings.TrimSpace(c.channel.Settings[key])
	if text == "" {
		text = fallback
	}
	if len(replacements) == 0 {
		return text
	}
	return strings.NewReplacer(replacements...).Replace(text)
}

func (c *extensionMessengerConversation) Admitted(peer channel.Peer) bool {
	return c.checkPeerAccess(peer) == nil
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
			return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("chat_denied_text", "this chat is not allowed by the channel policy")}
		case "admins":
			if !admin && !listed {
				return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("group_user_denied_text", "this user is not allowed in the group by the channel policy")}
			}
		default:
			if len(chat.Users) > 0 && !admin && !listed {
				return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("group_user_denied_text", "this user is not allowed in the group by the channel policy")}
			}
		}
	} else if (policy.DefaultAccess == "deny" || policy.DefaultAccess == "admins") && !admin {
		return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("user_denied_text", "this user is not allowed by the channel policy")}
	}
	return nil
}

func (c *extensionMessengerConversation) checkCommandAccess(name string, peer channel.Peer) error {
	if err := c.checkPeerAccess(peer); err != nil {
		return err
	}
	if commandNeedsAdmin(name) && !c.channelAdmin(peer.UserID) {
		return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("admin_required_text", "this command requires an administrator named by extensions.channels")}
	}
	return nil
}

func commandNeedsAdmin(name string) bool {
	switch name {
	case "clear", "resume", "history", "model", "mcp":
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
	return channel.CommandResult{Kind: "answer", Text: c.reply("clear_text", "Started a new session. The previous session is kept on disk."), SessionID: id}, nil
}

const maxResumePageSize = 100

func (c *extensionMessengerConversation) commandResume(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	page, size := request.Message.Page, request.Message.PageSize
	if page < 0 || size < 0 || size > maxResumePageSize || (page != 0 && size == 0) {
		return channel.CommandResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "invalid resume page or page size"}
	}
	// Use the same snapshots as HandleSessionList, retaining the origin for labels.
	cwd, promised, err := c.workspaceFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	if !promised {
		cwd = ""
	}
	var rows []session.SessionListEntry
	if store := c.runtime.Mgr.FileStore(); store != nil && store.Root != "" {
		rows, err = store.ListSnapshots(cwd, false)
		if err != nil {
			return channel.CommandResult{}, err
		}
	}
	peer := request.Peer
	if !c.canBrowseSessions(peer) {
		visible := rows[:0]
		for _, row := range rows {
			if c.ownsSession(peer, row.SessionID) {
				visible = append(visible, row)
			}
		}
		rows = visible
	}
	if len(rows) == 0 {
		return channel.CommandResult{Kind: "answer", Text: c.reply("resume_empty_text", "No sessions to resume yet.")}, nil
	}
	// A title may be the first message. Hide it before matching, not just
	// when rendering the menu, so a group cannot probe it through search.
	if peer.IsGroup {
		for i := range rows {
			rows[i].Title = ""
		}
	}
	query := strings.TrimSpace(request.Message.Arguments)
	if query != "" {
		rows = matchMessengerSessions(rows, query)
		if len(rows) == 0 {
			return channel.CommandResult{Kind: "answer", Text: c.reply("resume_missing_template", "No session matches {query}", "{query}", query)}, nil
		}
		if len(rows) == 1 {
			row := rows[0]
			if err := c.resumeSession(ctx, peer, row.SessionID); err != nil {
				return channel.CommandResult{}, err
			}
			return channel.CommandResult{Kind: "answer", Text: c.reply("resumed_template", "Resumed {title}. Send a message to continue it.", "{title}", messengerSessionTitle(row)), SessionID: row.SessionID}, nil
		}
	}
	if size == 0 {
		return c.resumeMenu(peer, rows), nil
	}
	total := len(rows)
	pages := (total-1)/size + 1
	page = min(page, pages-1)
	start := page * size
	result := c.resumeMenu(peer, rows[start:min(start+size, total)])
	result.Page, result.Pages, result.Total = page, pages, total
	return result, nil
}

func (c *extensionMessengerConversation) resumeMenu(peer channel.Peer, rows []session.SessionListEntry) channel.CommandResult {
	text := c.reply("resume_choose_text", "Choose a session to resume")
	if len(rows) > maxResumePageSize {
		rows = rows[:maxResumePageSize]
		text += "\n" + c.reply("resume_limit_text", "Showing the first 100 matches. Use /resume with an id prefix to narrow the list.")
	}
	owners := c.sessions.Owners()
	baseID := channel.SessionID(c.entry.ID, c.channel.ID, peer)
	options := make([]channel.CommandOption, 0, len(rows))
	for _, row := range rows {
		source := row.Origin
		switch owner := owners[row.SessionID]; {
		case owner == peer.Conversation() || row.SessionID == baseID:
			source = c.reply("resume_here_text", "this chat")
		case owner != "":
			source = owner
		case source == "webui" || source == "web" || source == "" && row.WebUI:
			source = c.reply("resume_web_text", "web")
		case source == "":
			source = c.reply("resume_local_text", "local")
		}
		label := c.reply("resume_label_template", "[{source}] {title}", "{source}", source, "{title}", messengerSessionTitle(row))
		options = append(options, channel.CommandOption{ID: row.SessionID, Label: label})
	}
	return channel.CommandResult{Kind: "options", Name: "resume", Text: text, Options: options}
}

func messengerSessionTitle(row session.SessionListEntry) string {
	if title := strings.TrimSpace(row.Title); title != "" {
		return title
	}
	return row.SessionID
}

func matchMessengerSessions(rows []session.SessionListEntry, query string) []session.SessionListEntry {
	for _, row := range rows {
		if row.SessionID == query {
			return []session.SessionListEntry{row}
		}
	}
	query = strings.ToLower(query)
	var out []session.SessionListEntry
	for _, row := range rows {
		if strings.HasPrefix(strings.ToLower(row.SessionID), query) || strings.Contains(strings.ToLower(row.Title), query) {
			out = append(out, row)
		}
	}
	return out
}

func (c *extensionMessengerConversation) commandContext(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	id, err := c.sessionFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	state, err := c.messengerState(ctx, request.Peer, id, "")
	if err != nil {
		return channel.CommandResult{}, err
	}
	title := id
	if !request.Peer.IsGroup {
		if name := state.ConversationTitle(); name != "" {
			title = name
		}
	}
	var text strings.Builder
	text.WriteString(c.reply("context_header_template", "Context usage of {title}", "{title}", title))
	cfg := c.runtime.Mgr.Cfg()
	if model := state.EffectiveModelID(cfg); model != "" {
		text.WriteString("\n" + c.reply("context_model_template", "Model: {model}", "{model}", model))
		if window, _ := state.ContextWindowFor(cfg, model); window > 0 {
			text.WriteString("\n" + c.reply("context_window_template", "Context window: {tokens} tokens", "{tokens}", strconv.Itoa(window)))
		}
	}
	breakdown := state.GetLastContextBreakdown()
	if breakdown == nil {
		text.WriteString("\n" + c.reply("context_empty_text", "No context usage data yet. Send a message first."))
		return channel.CommandResult{Kind: "answer", Text: text.String(), SessionID: id}, nil
	}
	rows := []struct {
		key, name string
		value     int
	}{
		{"conversation", "Conversation", breakdown.Conversation}, {"system_prompt", "System prompt", breakdown.SystemPrompt},
		{"tools", "Tool definitions", breakdown.ToolDefinitions}, {"rules", "Rules", breakdown.Rules}, {"skills", "Skills", breakdown.Skills},
		{"mcp", "MCP", breakdown.MCP}, {"subagents", "Subagents", breakdown.Subagents},
	}
	for _, row := range rows {
		if row.value > 0 {
			label := c.reply("context_"+row.key+"_text", row.name)
			text.WriteString("\n" + c.reply("context_row_template", "- {label}: {tokens} tokens", "{label}", label, "{tokens}", strconv.Itoa(row.value)))
		}
	}
	text.WriteString("\n\n" + c.reply("context_total_template", "Total: approximately {tokens} tokens", "{tokens}", strconv.Itoa(breakdown.EstimatedTotal)))
	return channel.CommandResult{Kind: "answer", Text: text.String(), SessionID: id}, nil
}

func (c *extensionMessengerConversation) commandModel(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	models := c.runtime.Mgr.Cfg().ChatModels()
	if len(models) == 0 {
		return channel.CommandResult{}, &extensions.HostCallError{Code: "unavailable", Message: c.reply("model_empty_text", "No models are configured.")}
	}
	id, err := c.sessionFor(request.Peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	value := strings.TrimSpace(request.Message.Arguments)
	if value != "" {
		return c.applyModel(ctx, request.Peer, id, value)
	}
	options := make([]channel.CommandOption, 0, len(models))
	for _, model := range models {
		options = append(options, channel.CommandOption{ID: model.Model, Label: model.Model})
	}
	return channel.CommandResult{Kind: "options", Name: "model", Text: c.reply("model_choose_text", "Choose an LLM model"), Options: options, SessionID: id}, nil
}

func (c *extensionMessengerConversation) applyModel(ctx context.Context, peer channel.Peer, id, value string) (channel.CommandResult, error) {
	if _, err := c.messengerState(ctx, peer, id, ""); err != nil {
		return channel.CommandResult{}, err
	}
	if _, err := c.runtime.Mgr.HandleSessionSetConfigOption(ctx, acp.SessionSetConfigOptionParams{
		SessionID: id, ConfigID: "model", Value: value,
	}); err != nil {
		return channel.CommandResult{}, err
	}
	return channel.CommandResult{Kind: "answer", Text: c.reply("model_switched_template", "Model switched to {model}", "{model}", value), SessionID: id}, nil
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
		text.WriteString(c.reply("mcp_header_text", "MCP servers:"))
		for _, server := range servers {
			fmt.Fprintf(&text, "\n- %s: %s", server.Name, c.serverStatus(server.Enabled))
		}
		return channel.CommandResult{Kind: "answer", Text: text.String()}, nil
	}
	if len(arguments) != 2 || arguments[1] != "on" && arguments[1] != "off" {
		return channel.CommandResult{}, &extensions.HostCallError{Code: "invalid_request", Message: c.reply("mcp_usage_text", "usage: /mcp <name> on|off")}
	}
	if err := c.runtime.Mgr.SetMCPEnabled(ctx, cwd, arguments[0], "", arguments[1] == "on"); err != nil {
		return channel.CommandResult{}, err
	}
	return channel.CommandResult{Kind: "answer", Text: c.reply("mcp_switched_template", "MCP server {name} is now {status}", "{name}", arguments[0], "{status}", c.serverStatus(arguments[1] == "on"))}, nil
}

func (c *extensionMessengerConversation) serverStatus(connected bool) string {
	if connected {
		return c.reply("mcp_enabled_text", "enabled")
	}
	return c.reply("mcp_disabled_text", "disabled")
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
		return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("admin_required_text", "this command requires an administrator named by extensions.channels")}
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
	return c.messengerState(context.Background(), peer, id, "")
}

func (c *extensionMessengerConversation) finishContributedCommand(ctx context.Context, request channel.CommandRequest, result contributedCommandResult, err error) (channel.CommandResult, error) {
	if err != nil {
		return channel.CommandResult{}, err
	}
	if result.Mode != "" {
		if !c.channelAdmin(request.Peer.UserID) {
			return channel.CommandResult{}, &extensions.HostCallError{Code: "permission_denied", Message: c.reply("mode_admin_required_text", "changing the session mode requires an administrator named by extensions.channels")}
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
