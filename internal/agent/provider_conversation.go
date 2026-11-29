package agent

// What the loop tells a provider about the session it serves: the session's
// id, workspace and modes, and a way to ask the person. The acp provider uses
// it to keep one ACP session per Coddy session and to forward the agent's own
// permission requests to the surface that answers Coddy's.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// providerConversation describes the session to the provider of one Stream
// call. It goes on that call's context only: helpers that run under the
// turn's context (compaction, titles, the goal judge) are not part of the
// session's conversation with the provider.
func (a *Agent) providerConversation(mode string, env *tools.Env) llm.Conversation {
	permMode := effectivePermMode(a.state, a.cfg)
	if env != nil && env.PermissionMode != "" {
		permMode = env.PermissionMode
	}
	restricted := false
	if st := sessionStatePtr(a.state); st != nil {
		if r := st.GetTurnRestriction(); r != nil && r.AllowedTools != nil {
			restricted = true
		}
	}
	return llm.Conversation{
		SessionID:      a.state.GetID(),
		CWD:            a.state.GetCWD(),
		Mode:           mode,
		PermissionMode: permMode,
		Restricted:     restricted,
		AskPermission: func(ctx context.Context, req llm.PermissionRequest) (llm.PermissionAnswer, error) {
			return a.askProviderPermission(ctx, mode, permMode, req)
		},
		AskQuestion: func(ctx context.Context, req llm.QuestionRequest) (llm.QuestionAnswer, error) {
			return a.askProviderQuestion(ctx, req)
		},
		ApplyPlan: func(ctx context.Context, req llm.PlanApplyRequest) (llm.PlanApplyResult, error) {
			return a.applyProviderPlan(req)
		},
		UpdateTodos: func(ctx context.Context, req llm.TodoUpdateRequest) (llm.TodoUpdateResult, error) {
			return a.updateProviderTodos(req)
		},
	}
}

// providerToolPrefix opens the title of a provider's permission request, so
// the person tells the agent's tool from one of Coddy's own.
const providerToolPrefix = "Agent: "

// askProviderPermission puts a provider's permission request in front of the
// person, through the same prompt Coddy's own tools use. It asks about the
// tool row of the agent's call (agent_tools.go), which the provider showed
// before asking, so an editor that renders a prompt only for a call it has
// seen shows this one and the web UI puts the prompt under the row; it is
// stamped with the session's permission mode, so every surface relays it
// live and none stores it as a Coddy tool call to resume after a restart.
func (a *Agent) askProviderPermission(ctx context.Context, mode, permMode string, req llm.PermissionRequest) (llm.PermissionAnswer, error) {
	sessionID := a.state.GetID()
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "a tool"
	}
	if !strings.HasPrefix(title, providerToolPrefix) {
		// An agent that is another Coddy names its own agent's request so
		// already: the person reads the prefix once, however deep the chain.
		title = providerToolPrefix + title
	}
	kind := session.AgentToolKind(req.Kind)
	body := strings.TrimSpace(req.Body)
	if body == "" {
		body = title
	}
	options := make([]acp.PermissionOption, 0, len(req.Options))
	for _, o := range req.Options {
		options = append(options, acp.PermissionOption{OptionID: o.ID, Name: o.Name, Kind: o.Kind})
	}
	toolCallID := session.AgentToolID(req.ToolCallID)
	command := strings.TrimSpace(req.Command)
	if command != "" && a.providerCommandGranted(command) && providerOffers(req.Options, permission.OptionAllow) {
		return llm.PermissionAnswer{OptionID: permission.OptionAllow}, nil
	}
	// Notification hooks learn that a prompt waits for the person, as they
	// do for Coddy's own tools.
	a.runNotificationHooks(ctx, mode, hookNotificationPermissionPrompt, llm.ToolCall{ID: toolCallID, Name: "acp_agent_tool", InputJSON: "{}"}, body)
	answered := waitingFor(&pendingPermissions)
	res, err := a.server.RequestPermission(ctx, acp.PermissionRequestParams{
		SessionID: sessionID,
		ToolCall: acp.PermissionToolCall{
			ToolCallID: toolCallID,
			Title:      title,
			Kind:       kind,
			Status:     "pending",
			Content: []acp.ToolCallResultItem{
				{Type: "content", Content: acp.ContentBlock{Type: "text", Text: body}},
			},
		},
		Options:                 options,
		EffectivePermissionMode: permMode,
		SessionPermissionMode:   permMode,
	})
	answered()
	// The surfaces answer in the vocabulary of Coddy's own gate: a shortcut
	// approval may carry no option id at all (a plan run's sender), and a
	// refusal is the reject id or a cancelled outcome.
	answer := llm.PermissionAnswer{Cancelled: true}
	approved := err == nil && permission.Approved(res)
	if approved {
		id := res.OptionID
		if id == "" {
			id = "allow"
		}
		answer = llm.PermissionAnswer{OptionID: id}
		if id == permission.OptionAllowAlways && command != "" {
			if st := sessionStatePtr(a.state); st != nil {
				st.AddCommandGrantIfNew(command)
			}
		}
	} else if err == nil && res != nil && res.OptionID != "" && res.Outcome != "cancelled" {
		answer = llm.PermissionAnswer{OptionID: res.OptionID}
	}
	// The row is the agent's call: its status is what the agent reports of
	// it, not the person's answer.
	return answer, err
}

// providerCommandGranted reports whether the person already allowed command
// always in this session. "Allow always" on an agent's command is kept here
// as well as answered to the agent: what an agent does with its own "always"
// is its business (one offers the choice for a command it then asks about
// again), and the person said it to Coddy's prompt. The grants are the ones
// Coddy's own run_command is checked against, matched the same way: the exact
// command, or a plain call of a program granted as a whole. A turn that asks
// about everything asks here too.
func (a *Agent) providerCommandGranted(command string) bool {
	st := sessionStatePtr(a.state)
	if st == nil || askAlwaysTurn(a.state) {
		return false
	}
	return permission.CommandAllowedWithSession(nil, st.GetPermissionCommandGrants(), command)
}

// providerOffers reports whether a provider's prompt has the option id.
func providerOffers(options []llm.PermissionOption, id string) bool {
	for _, o := range options {
		if o.ID == id {
			return true
		}
	}
	return false
}

// askProviderQuestion puts a provider's multiple-choice prompt through Coddy's
// session/request_question surface. Field names and option shapes vary by
// agent; missing ids/labels are filled in, unmatched picks pass through as
// the raw answer so the agent still gets a usable reply instead of a cancel.
func (a *Agent) askProviderQuestion(ctx context.Context, req llm.QuestionRequest) (llm.QuestionAnswer, error) {
	if a.server == nil {
		return llm.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	questions := make([]acp.QuestionPrompt, 0, len(req.Questions))
	kept := make([]llm.QuestionItem, 0, len(req.Questions))
	for i, q := range req.Questions {
		qp := acp.QuestionPrompt{
			Header:   strings.TrimSpace(q.ID),
			Question: strings.TrimSpace(q.Prompt),
			Multiple: q.AllowMultiple,
			Custom:   true, // free-text answers from the UI still map back
		}
		if qp.Header == "" {
			qp.Header = fmt.Sprintf("q%d", i+1)
		}
		if qp.Question == "" {
			qp.Question = strings.TrimSpace(req.Title)
		}
		if qp.Question == "" {
			qp.Question = qp.Header
		}
		for _, o := range q.Options {
			label := firstNonEmpty(o.Label, o.ID)
			if label == "" {
				continue
			}
			qp.Options = append(qp.Options, acp.QuestionOption{Label: label})
		}
		// A question with no options still goes through when Custom is on:
		// the person can type an answer and we pass it back.
		keptQ := q
		if strings.TrimSpace(keptQ.ID) == "" {
			keptQ.ID = qp.Header
		}
		questions = append(questions, qp)
		kept = append(kept, keptQ)
	}
	if len(questions) == 0 {
		return llm.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	toolCallID := strings.TrimSpace(req.ToolCallID)
	if toolCallID == "" {
		toolCallID = fmt.Sprintf("provider_ask_%d", time.Now().UnixNano())
	}
	res, err := a.server.RequestQuestion(ctx, acp.QuestionRequestParams{
		SessionID:  a.state.GetID(),
		RequestID:  fmt.Sprintf("q_%d", time.Now().UnixNano()),
		ToolCallID: session.AgentToolID(toolCallID),
		Questions:  questions,
	})
	if err != nil {
		return llm.QuestionAnswer{Outcome: "cancelled"}, err
	}
	if res == nil || len(res.Answers) == 0 {
		return llm.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	out := llm.QuestionAnswer{Outcome: "answered"}
	for i, q := range kept {
		if i >= len(res.Answers) {
			break
		}
		picked := res.Answers[i]
		ids := make([]string, 0, len(picked))
		for _, raw := range picked {
			id := optionIDForAnswer(q.Options, raw)
			if id == "" {
				continue
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			continue
		}
		out.Answers = append(out.Answers, llm.QuestionAnswerItem{
			QuestionID:        firstNonEmpty(q.ID, fmt.Sprintf("q%d", i+1)),
			SelectedOptionIDs: ids,
		})
	}
	if len(out.Answers) == 0 {
		return llm.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	return out, nil
}

// optionIDForAnswer maps a UI answer (label, id, or free text) back to an
// option id the agent understands. Unknown text is returned as-is so a
// mismatched vocabulary does not cancel the whole prompt.
func optionIDForAnswer(options []llm.QuestionChoice, answer string) string {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return ""
	}
	for _, o := range options {
		label := strings.TrimSpace(o.Label)
		id := strings.TrimSpace(o.ID)
		if label != "" && strings.EqualFold(label, answer) {
			return firstNonEmpty(id, label)
		}
		if id != "" && strings.EqualFold(id, answer) {
			return id
		}
	}
	return answer
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// applyProviderPlan persists a provider's design-plan payload as a Coddy plan
// document and publishes a PlanUpdate. Coddy has no separate plan-approval
// prompt, so a successful write is an acceptance. Empty/odd fields are
// normalized instead of rejecting the whole request.
func (a *Agent) applyProviderPlan(req llm.PlanApplyRequest) (llm.PlanApplyResult, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Plan"
	}
	todos := req.Todos
	if len(todos) == 0 {
		for _, ph := range req.Phases {
			todos = append(todos, ph.Todos...)
		}
	}
	items := make([]plans.TodoItem, 0, len(todos))
	for _, t := range todos {
		content := strings.TrimSpace(t.Content)
		if content == "" {
			continue
		}
		items = append(items, plans.TodoItem{
			Content: content,
			Status:  normalizeTodoStatus(t.Status),
		})
	}
	slug := plans.SlugFromName(name, "plan")
	content := plans.FormatMarkdown(name, req.Overview, req.Plan, items)
	doc, err := plans.Parse(slug, content)
	if err != nil {
		return llm.PlanApplyResult{Outcome: "rejected", Reason: err.Error()}, nil
	}
	planURI := ""
	if sd := strings.TrimSpace(a.state.GetPersistedSessionDir()); sd != "" {
		written, werr := plans.Write(sd, slug, content)
		if werr != nil {
			return llm.PlanApplyResult{Outcome: "rejected", Reason: werr.Error()}, nil
		}
		doc = written
		if path, perr := plans.FilePath(sd, slug); perr == nil {
			planURI = "file://" + filepath.ToSlash(path)
		}
	}
	a.state.AppendPlanDocument(*doc)
	entries := plans.EntriesFromTodos(doc.Todos)
	if len(entries) > 0 {
		a.state.SetPlan(entries)
	}
	if a.server != nil {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.PlanUpdate{
			SessionUpdate: acp.UpdateTypePlan,
			Entries:       entries,
			Meta:          plans.DesignPlanMeta(slug),
		})
	}
	return llm.PlanApplyResult{Outcome: "accepted", PlanURI: planURI}, nil
}

// updateProviderTodos applies a provider todo update to the session plan and
// publishes PlanUpdate. Unknown statuses become pending; empty rows are
// skipped; merge matches by content (and keeps prior rows the agent omitted).
func (a *Agent) updateProviderTodos(req llm.TodoUpdateRequest) (llm.TodoUpdateResult, error) {
	incoming := make([]acp.PlanEntry, 0, len(req.Todos))
	outTodos := make([]llm.AgentTodo, 0, len(req.Todos))
	for i, t := range req.Todos {
		content := strings.TrimSpace(t.Content)
		if content == "" {
			continue
		}
		status := normalizeTodoStatus(t.Status)
		id := strings.TrimSpace(t.ID)
		if id == "" {
			id = fmt.Sprintf("%d", i+1)
		}
		incoming = append(incoming, acp.PlanEntry{Content: content, Status: status})
		outTodos = append(outTodos, llm.AgentTodo{ID: id, Content: content, Status: status})
	}
	var next []acp.PlanEntry
	if req.Merge {
		next = mergeAgentTodos(a.state.GetPlan(), incoming)
	} else {
		next = incoming
	}
	a.state.SetPlan(next)
	if a.server != nil {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.PlanUpdate{
			SessionUpdate: acp.UpdateTypePlan,
			Entries:       next,
		})
	}
	if len(outTodos) == 0 {
		for i, e := range next {
			outTodos = append(outTodos, llm.AgentTodo{
				ID:      fmt.Sprintf("%d", i+1),
				Content: e.Content,
				Status:  normalizeTodoStatus(e.Status),
			})
		}
	}
	return llm.TodoUpdateResult{Outcome: "accepted", Todos: outTodos}, nil
}

func normalizeTodoStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "in_progress", "completed", "cancelled", "pending":
		return strings.ToLower(strings.TrimSpace(s))
	case "in-progress", "doing", "active", "running":
		return "in_progress"
	case "done", "complete", "finished":
		return "completed"
	case "canceled", "abort", "aborted":
		return "cancelled"
	case "todo", "open", "new", "":
		return "pending"
	default:
		// Unknown vocabulary from another agent: keep the turn alive.
		return "pending"
	}
}

func mergeAgentTodos(existing, incoming []acp.PlanEntry) []acp.PlanEntry {
	if len(existing) == 0 {
		return incoming
	}
	out := append([]acp.PlanEntry(nil), existing...)
	index := make(map[string]int, len(out))
	for i, e := range out {
		index[strings.TrimSpace(e.Content)] = i
	}
	for _, e := range incoming {
		key := strings.TrimSpace(e.Content)
		if i, ok := index[key]; ok {
			out[i].Status = e.Status
			continue
		}
		index[key] = len(out)
		out = append(out, e)
	}
	return out
}
