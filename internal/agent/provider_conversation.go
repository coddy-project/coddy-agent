package agent

// What the loop tells a provider about the session it serves: the session's
// id, workspace and modes, and a way to ask the person. The acp provider uses
// it to keep one ACP session per Coddy session and to forward the agent's own
// permission requests to the surface that answers Coddy's.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"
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
	planContext := ""
	if mode == "agent" {
		planContext = a.state.PendingPlanContext()
	}
	restricted := false
	sessionDir := ""
	if st := sessionStatePtr(a.state); st != nil {
		sessionDir = st.GetPersistedSessionDir()
		if r := st.GetTurnRestriction(); r != nil && r.AllowedTools != nil {
			restricted = true
		}
	}
	percent := 0
	if a.cfg.Compaction.IsAutoEnabled() {
		percent = a.cfg.Compaction.EffectiveThresholdPercent()
	}
	return llm.Conversation{
		AutoCompactPercent: percent,
		BeforeCompact: func(ctx context.Context, manual bool) error {
			trigger := compactTriggerAuto
			if manual {
				trigger = compactTriggerManual
			}
			if reason, veto := a.runPreCompactHooks(ctx, mode, trigger, ""); veto {
				return fmt.Errorf("%w: %s", ErrCompactionBlocked, reason)
			}
			return nil
		},
		AfterCompact: func(ctx context.Context, manual bool, response string) {
			trigger := compactTriggerAuto
			if manual {
				trigger = compactTriggerManual
			}
			a.runPostCompactHooks(ctx, mode, trigger, response)
		},
		SessionID:      a.state.GetID(),
		PlanContext:    planContext,
		SessionDir:     sessionDir,
		CWD:            a.state.GetCWD(),
		Mode:           mode,
		PermissionMode: permMode,
		Restricted:     restricted,
		AskEveryTime:   askAlwaysTurn(a.state),
		ToolCompleted:  func(ctx context.Context, call llm.AgentToolCall) { a.observeProviderToolCall(ctx, call, mode) },
		GuardPermission: func(ctx context.Context, req llm.PermissionRequest) (llm.PermissionGuard, error) {
			return a.guardProviderPermission(ctx, req, mode)
		},
		AskPermission: func(ctx context.Context, req llm.PermissionRequest) (llm.PermissionAnswer, error) {
			return a.askProviderPermission(ctx, mode, permMode, req)
		},
		UpdatePlan: func(entries []acp.PlanEntry) {
			a.state.SetPlan(entries)
			if a.server != nil {
				_ = a.server.SendSessionUpdate(a.state.GetID(), acp.PlanUpdate{SessionUpdate: acp.UpdateTypePlan, Entries: entries})
			}
		},
		UsageUpdate: func(u llm.AgentUsageUpdate) {
			a.noteAgentContextUsage(u)
		},
		Cursor: acpcursor.Session{
			AskQuestion: func(ctx context.Context, req acpcursor.QuestionRequest) (acpcursor.QuestionAnswer, error) {
				return a.askProviderQuestion(ctx, req)
			},
			ApplyPlan: func(ctx context.Context, req acpcursor.PlanApplyRequest) (acpcursor.PlanApplyResult, error) {
				return a.applyProviderPlan(req)
			},
			UpdateTodos: func(ctx context.Context, req acpcursor.TodoUpdateRequest) (acpcursor.TodoUpdateResult, error) {
				return a.updateProviderTodos(req)
			},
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
	if a.server == nil {
		return llm.PermissionAnswer{Cancelled: true}, nil
	}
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
	st := sessionStatePtr(a.state)
	grantable := !req.Forced && req.GrantScope != "" && req.GrantDescription != "" && req.Command != "" && req.Kind == "execute"
	once, always := false, false
	for _, o := range req.Options {
		if o.ID == "allow" && o.Kind == "allow_once" {
			once = true
		}
		if o.ID == "allow_always" && o.Kind == "allow_always" {
			always = true
		}
	}
	grantable = grantable && once && always && st != nil
	if req.GrantDescription != "" {
		body = req.GrantDescription + "\n\n" + body
	}
	if grantable {
		if !askAlwaysTurn(a.state) && st.HasACPCommandGrant(req.GrantScope) {
			return llm.PermissionAnswer{OptionID: "allow"}, nil
		}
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
		Forced:                  req.Forced || askAlwaysTurn(a.state),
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
		if grantable && id == "allow_always" && ctx.Err() == nil && !askAlwaysTurn(a.state) {
			st.AddACPCommandGrant(req.GrantScope)
		}
	} else if err == nil && res != nil && res.OptionID != "" && res.Outcome != "cancelled" {
		answer = llm.PermissionAnswer{OptionID: res.OptionID}
	}
	// The row is the agent's call: its status is what the agent reports of
	// it, not the person's answer.
	return answer, err
}

// askProviderQuestion puts a provider's multiple-choice prompt through Coddy's
// session/request_question surface. Field names and option shapes vary by
// agent; missing ids/labels are filled in, unmatched picks pass through as
// the raw answer so the agent still gets a usable reply instead of a cancel.
func (a *Agent) askProviderQuestion(ctx context.Context, req acpcursor.QuestionRequest) (acpcursor.QuestionAnswer, error) {
	if a.server == nil {
		return acpcursor.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	questions := make([]acp.QuestionPrompt, 0, len(req.Questions))
	kept := make([]acpcursor.QuestionItem, 0, len(req.Questions))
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
		return acpcursor.QuestionAnswer{Outcome: "cancelled"}, nil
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
		return acpcursor.QuestionAnswer{Outcome: "cancelled"}, err
	}
	if res == nil || len(res.Answers) == 0 {
		return acpcursor.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	out := acpcursor.QuestionAnswer{Outcome: "answered"}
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
		out.Answers = append(out.Answers, acpcursor.QuestionAnswerItem{
			QuestionID:        firstNonEmpty(q.ID, fmt.Sprintf("q%d", i+1)),
			SelectedOptionIDs: ids,
		})
	}
	if len(out.Answers) == 0 {
		return acpcursor.QuestionAnswer{Outcome: "cancelled"}, nil
	}
	return out, nil
}

// optionIDForAnswer maps a UI answer (label, id, or free text) back to an
// option id the agent understands. Unknown text is returned as-is so a
// mismatched vocabulary does not cancel the whole prompt.
func optionIDForAnswer(options []acpcursor.QuestionChoice, answer string) string {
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
func (a *Agent) applyProviderPlan(req acpcursor.PlanApplyRequest) (acpcursor.PlanApplyResult, error) {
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
	entries := providerTodoEntries(todos)
	for _, e := range entries {
		items = append(items, plans.TodoItem{Content: e.Content, Status: e.Status})
	}
	slug := plans.SlugFromName(name, "plan")
	content := plans.FormatMarkdown(name, req.Overview, req.Plan, items)
	doc, err := plans.Parse(slug, content)
	if err != nil {
		return acpcursor.PlanApplyResult{Outcome: "rejected", Reason: err.Error()}, nil
	}
	planURI := ""
	if sd := strings.TrimSpace(a.state.GetPersistedSessionDir()); sd != "" {
		path, err := createProviderPlan(sd, doc)
		if err != nil {
			return acpcursor.PlanApplyResult{Outcome: "rejected", Reason: err.Error()}, nil
		}
		planURI = "file://" + filepath.ToSlash(path)
	}
	a.state.AppendPlanDocument(*doc)
	if len(entries) > 0 {
		a.state.SetPlan(entries)
	}
	if a.server != nil {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.PlanUpdate{
			SessionUpdate: acp.UpdateTypePlan,
			Entries:       entries,
			Meta:          plans.DesignPlanMeta(doc.Slug),
		})
	}
	return acpcursor.PlanApplyResult{Outcome: "accepted", PlanURI: planURI}, nil
}

// createProviderPlan claims a new filename without truncating an existing plan.
func createProviderPlan(sessionDir string, doc *plans.Document) (string, error) {
	if err := plans.EnsureDir(sessionDir); err != nil {
		return "", err
	}
	base, slug := doc.Slug, doc.Slug
	for n := 2; ; n++ {
		path, err := plans.FilePath(sessionDir, slug)
		if err != nil {
			return "", err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			const lastNumericProbe = 8
			var suffix string
			if n <= lastNumericProbe {
				suffix = "-" + strconv.Itoa(n)
			} else {
				suffix = "-p" + strings.ToLower(rand.Text())
			}
			const maxSlugLen = 64 // plans.ValidateSlug limit
			slug = strings.TrimRight(base[:min(len(base), maxSlugLen-len(suffix))], "-") + suffix
			continue
		}
		if err != nil {
			return "", err
		}
		_, writeErr := f.WriteString(doc.Content)
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return "", errors.Join(err, os.Remove(path))
		}
		doc.Slug = slug
		if fi, err := os.Stat(path); err == nil {
			doc.UpdatedAt = fi.ModTime().UTC()
		}
		return path, nil
	}
}

// updateProviderTodos publishes the same list that it acknowledges to the provider.
func (a *Agent) updateProviderTodos(req acpcursor.TodoUpdateRequest) (acpcursor.TodoUpdateResult, error) {
	next := providerTodoEntries(req.Todos)
	if req.Merge {
		next = mergeAgentTodos(a.state.GetPlan(), next)
	}
	out := make([]acpcursor.AgentTodo, 0, len(next))
	var usedIDs map[string]bool
	spareID := len(next) + 1
	for i := range next {
		e := &next[i]
		id := e.ProviderID
		if id == "" {
			if usedIDs == nil {
				usedIDs = make(map[string]bool, len(next))
				for _, entry := range next {
					if entry.ProviderID != "" {
						usedIDs[entry.ProviderID] = true
					}
				}
			}
			id = strconv.Itoa(i + 1)
			for usedIDs[id] {
				id = strconv.Itoa(spareID)
				spareID++
			}
			e.ProviderID = id
			e.ProviderIDGenerated = true
		}
		out = append(out, acpcursor.AgentTodo{ID: id, Content: e.Content, Status: normalizeTodoStatus(e.Status)})
	}
	a.state.SetPlan(next)
	if a.server != nil {
		_ = a.server.SendSessionUpdate(a.state.GetID(), acp.PlanUpdate{
			SessionUpdate: acp.UpdateTypePlan,
			Entries:       next,
		})
	}
	return acpcursor.TodoUpdateResult{Outcome: "accepted", Todos: out}, nil
}

func providerTodoEntries(todos []acpcursor.AgentTodo) []acp.PlanEntry {
	entries := make([]acp.PlanEntry, 0, len(todos))
	for _, t := range todos {
		if content := strings.TrimSpace(t.Content); content != "" {
			entries = append(entries, acp.PlanEntry{
				Content: content, Status: normalizeTodoStatus(t.Status), ProviderID: strings.TrimSpace(t.ID),
			})
		}
	}
	return entries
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

// existing is the caller-owned copy returned by GetPlan. Prefer matching IDs;
// content is a fallback when either row lacks a provider-supplied ID.
func mergeAgentTodos(existing, incoming []acp.PlanEntry) []acp.PlanEntry {
	if len(existing) == 0 {
		return incoming
	}
	if len(incoming) == 0 {
		return existing
	}
	byID := make(map[string]int, len(existing))
	byContent := make(map[string][]int, len(existing))
	anonymous := make(map[string]int)
	index := func(i int, e acp.PlanEntry) {
		key := strings.TrimSpace(e.Content)
		byContent[key] = append(byContent[key], i)
		if e.ProviderID != "" {
			byID[e.ProviderID] = i
		}
		if e.ProviderID == "" || e.ProviderIDGenerated {
			anonymous[key] = i
		}
	}
	for i, e := range existing {
		index(i, e)
	}
	for _, e := range incoming {
		key := e.Content
		i, found := byID[e.ProviderID]
		if e.ProviderID == "" {
			// A rename can leave a stale index under the old content. Drop
			// it lazily, so repeated updates need not rescan the plan.
			matches := byContent[key]
			for len(matches) > 0 {
				i = matches[len(matches)-1]
				if strings.TrimSpace(existing[i].Content) == key {
					found = true
					break
				}
				matches = matches[:len(matches)-1]
			}
			byContent[key] = matches
		} else if !found {
			i, found = anonymous[key]
		}
		if !found {
			index(len(existing), e)
			existing = append(existing, e)
			continue
		}
		prev := &existing[i]
		prev.Status = e.Status
		if e.ProviderID != "" {
			oldKey := strings.TrimSpace(prev.Content)
			if j, ok := anonymous[oldKey]; ok && j == i {
				delete(anonymous, oldKey)
			}
			if prev.ProviderID != e.ProviderID {
				delete(byID, prev.ProviderID)
				byID[e.ProviderID] = i
			}
			if oldKey != key {
				byContent[key] = append(byContent[key], i)
			}
			prev.Content, prev.ProviderID = e.Content, e.ProviderID
			prev.ProviderIDGenerated = false
		}
	}
	return existing
}
