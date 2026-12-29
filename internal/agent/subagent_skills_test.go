package agent

import (
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestSubagentSkillsResumeRequiresFreshApproval(t *testing.T) {
	rig := newSubagentRig(t, nil)
	writeSubagentTestSkill(t, rig.cwd, "lint", "")
	rig.approvedDefinition("worker", "skills: [lint]\n")
	req := spawnReq("worker")
	req.Skills = []string{"lint"}
	first := parseSubagentEnvelope(t, mustSpawn(t, rig.parentAgent(), req))
	rig.writeDefinition("worker", "skills: [lint]\ndisallowed_skills: [lint]\n")
	req.Resume = first.Session
	if _, err := rig.parentAgent().spawnSubagent(t.Context(), req); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("resume after a policy change: %v", err)
	}
	rig.approve("worker")
	req.Skills = nil
	mustSpawn(t, rig.parentAgent(), req)
	p := rig.childProviderOf(rig.childByDepth(1))
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 2 || !strings.Contains(p.requests[0][0].Content, "DESC_lint") || strings.Contains(p.requests[1][0].Content, "DESC_lint") {
		t.Fatal("resume did not apply the newly approved denylist to the saved selection")
	}
}

func TestSubagentSkillsInvocation(t *testing.T) {
	rig := newSubagentRig(t, func(cfg *config.Config) {
		cfg.Models = append(cfg.Models, config.ModelEntry{Model: "fake/other", MaxTokens: 100})
	})
	rig.approvedDefinition("worker", "skills: [visible, hidden]\ndisallowed_skills: [hidden]\n")
	writeSubagentTestSkill(t, rig.cwd, "visible", "")
	writeSubagentTestSkill(t, rig.cwd, "hidden", "model: fake/other\n")
	rig.setChildProvider(func(*session.State) llm.Provider {
		return scripted(toolStep(
			llm.ToolCall{ID: "deny", Name: loadSkillToolName, InputJSON: `{"name":"hidden"}`},
			llm.ToolCall{ID: "allow", Name: loadSkillToolName, InputJSON: `{"name":"/visible"}`},
		), answerStep("REPORT: done"))
	})
	req := spawnReq("worker")
	req.Prompt = "/hidden /visible Check the implementation."
	result := parseSubagentEnvelope(t, mustSpawn(t, rig.parentAgent(), req))
	if result.Status != string(bgtask.StatusSucceeded) {
		t.Fatalf("spawn = %+v", result)
	}
	child := rig.childByDepth(1)
	p := rig.childProviderOf(child)
	p.mu.Lock()
	first := subagentRequestText(p.requests[0])
	p.mu.Unlock()
	if !strings.Contains(first, "BODY_visible") || strings.Contains(first, "BODY_hidden") || strings.Contains(first, "DESC_hidden") {
		t.Fatal("the first request did not attach only the allowed slash skill")
	}
	if out, ok := p.toolResultFor("deny"); !ok || !strings.Contains(out, `unknown skill "hidden"; available: visible`) || strings.Contains(out, "BODY_hidden") {
		t.Fatalf("hidden load result = %q", out)
	}
	if out, ok := p.toolResultFor("allow"); !ok || !strings.Contains(out, "BODY_visible") {
		t.Fatalf("visible load result = %q", out)
	}
	p.mu.Lock()
	followup := subagentRequestText(p.requests[1])
	p.mu.Unlock()
	if strings.Contains(followup, "BODY_hidden") || strings.Count(followup, "BODY_visible") != 2 {
		t.Fatal("the request following load_skill does not carry exactly the two allowed body attachments")
	}
	t.Logf("first request message content: %d bytes; after load_skill: %d bytes", len(first), len(followup))
	if got := child.EffectiveModelID(rig.cfg); got != "fake/model" {
		t.Fatalf("hidden skill changed model to %q", got)
	}
	if queued := rig.agentFor(child, nil).resolveQueuedMessage("/hidden /visible"); !strings.Contains(queued, "BODY_visible") || strings.Contains(queued, "BODY_hidden") {
		t.Fatalf("queued message = %s", queued)
	}
}

func subagentRequestText(messages []llm.Message) string {
	var text strings.Builder
	for _, msg := range messages {
		text.WriteString(msg.Content)
	}
	return text.String()
}

func TestSubagentSkillsSelectedProjectCWD(t *testing.T) {
	rig := newSubagentRig(t, nil)
	project := t.TempDir()
	writeSubagentTestSkill(t, rig.cwd, "common", "")
	writeSubagentTestSkill(t, project, "common", "")
	mustWrite(t, filepath.Join(project, ".coddy", "skills", "common", "SKILL.md"),
		"---\ndescription: DESC_SELECTED_PROJECT\n---\nBODY_SELECTED_PROJECT\n")
	writeSubagentTestSkill(t, project, "hidden", "")
	group := workspace.Group{Folders: []workspace.Folder{{Name: "app", Path: project, Access: "workspace"}}}
	if err := rig.mgr.ApplyWorkspaceGroup(t.Context(), rig.parent, group); err != nil {
		t.Fatal(err)
	}
	rig.userDefinition("worker", "skills: [common]\n")
	rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("REPORT: done")) })
	req := spawnReq("worker")
	req.Project = "app"
	req.Prompt = "/common /hidden Check the project."
	mustSpawn(t, rig.parentAgent(), req)
	child := rig.childByDepth(1)
	if !session.SameWorkspacePath(child.GetCWD(), project) {
		t.Fatalf("child cwd = %q, want %q", child.GetCWD(), project)
	}
	p := rig.childProviderOf(child)
	p.mu.Lock()
	request := subagentRequestText(p.requests[0])
	p.mu.Unlock()
	if !strings.Contains(request, "DESC_SELECTED_PROJECT") || !strings.Contains(request, "BODY_SELECTED_PROJECT") ||
		strings.Contains(request, "BODY_common") || strings.Contains(request, "BODY_hidden") || strings.Contains(request, "DESC_hidden") {
		t.Fatal("child request did not use only the selected project's allowed skill")
	}
}

func TestSubagentSkillsAttachedProject(t *testing.T) {
	home, main, project := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: home}}
	writeSubagentTestSkill(t, project, "visible", "")
	writeSubagentTestSkill(t, project, "hidden", "")
	writeSubagentTestSkill(t, project, "disabled", "")
	// The definition trims skill names; a padded file stem must not evade a denial.
	mustWrite(t, filepath.Join(project, ".coddy", "skills", "hidden .md"), "---\ndescription: PADDED_DESCRIPTION\n---\npadded body\n")
	if err := skills.DisableSkill(cfg.Skills.ManagedDir(home), "disabled"); err != nil {
		t.Fatal(err)
	}
	child := &session.State{CWD: main}
	child.SetSubagentMeta(session.SubagentMeta{SkillPolicy: (skills.Policy{}).Narrow(nil, []string{"hidden"}), Tools: []string{loadSkillToolName}})
	ag := NewAgent(cfg, child, nil, nil)
	group := workspace.Group{Folders: []workspace.Folder{{Name: "app", Path: project, Access: "workspace"}}}
	ag.state = &groupRulesTestState{child, group}
	catalog := ag.renderWorkspaceGroup(main, group)
	if strings.Contains(catalog, "PADDED_DESCRIPTION") || !strings.Contains(catalog, "DESC_visible") || strings.Contains(catalog, "DESC_hidden") || strings.Contains(catalog, "DESC_disabled") {
		t.Fatalf("project catalog = %s", catalog)
	}
	if body, err := ag.loadProjectSkill("app", "visible"); err != nil || !strings.Contains(body, "BODY_visible") {
		t.Fatalf("allowed project skill = %q, %v", body, err)
	}
	for _, name := range []string{"hidden", "hidden ", "disabled", "alias-visible"} {
		if body, err := ag.loadProjectSkill("app", name); err == nil || body != "" {
			t.Fatalf("project skill %s = %q, %v", name, body, err)
		}
	}
	root := NewAgent(cfg, &session.State{CWD: main}, nil, nil)
	if got := root.renderWorkspaceGroup(main, group); !strings.Contains(got, "DESC_hidden") || strings.Contains(got, "DESC_disabled") {
		t.Fatalf("root project catalog changed: %s", got)
	}
}

func TestSubagentSkillsAttachedProjectToolset(t *testing.T) {
	cfg := &config.Config{
		Paths:    config.Paths{Home: t.TempDir()},
		Models:   []config.ModelEntry{{Model: "fake/model", Toolset: "read-only"}},
		Toolsets: []config.Toolset{{Name: "read-only", Tools: []string{"read"}}},
	}
	main, project := t.TempDir(), t.TempDir()
	writeSubagentTestSkill(t, project, "visible", "")
	group := workspace.Group{Folders: []workspace.Folder{{Name: "app", Path: project, Access: "workspace"}}}
	for _, tc := range []struct {
		name  string
		child bool
	}{
		{"child", true},
		{"root", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &session.State{CWD: main}
			if tc.child {
				st.SetSubagentMeta(session.SubagentMeta{Tools: []string{"read", loadSkillToolName}})
			}
			ag := NewAgent(cfg, st, nil, nil)
			ag.state = &groupRulesTestState{st, group}
			for _, model := range []string{"fake/full", "fake/model", "fake/full"} {
				ag.setToolOffer(llmTransport{model: model})
				want := !tc.child || model == "fake/full"
				docs := ag.standingParts().Docs
				if got := strings.Contains(docs, `skill="visible" (pass as name): "DESC_visible"`); got != want {
					t.Errorf("%s: attached skill advertised = %t, want %t", model, got, want)
				}
			}
		})
	}
}

func TestAttachedProjectCatalogWithholdsUnapprovedDescription(t *testing.T) {
	project := t.TempDir()
	if err := writeRuleDoc(filepath.Join(project, ".coddy/agents/helper.md"), []string{"description: PRIVATE_DESCRIPTION"}, "Role"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Paths: config.Paths{Home: t.TempDir()}}
	ag := NewAgent(cfg, &session.State{CWD: t.TempDir()}, nil, nil)
	var catalog strings.Builder
	ag.writeProjectCatalog(&catalog, workspace.Folder{Name: "app", Path: project, Access: "workspace"})
	if !strings.Contains(catalog.String(), `agent="helper"`) || strings.Contains(catalog.String(), "PRIVATE_DESCRIPTION") {
		t.Fatalf("expected the name but not the unapproved description: %q", catalog.String())
	}
}

func TestSubagentSkillsNestedAndScheduled(t *testing.T) {
	rig := newSubagentRig(t, func(cfg *config.Config) { cfg.Subagents.MaxDepth = new(2) })
	writeSubagentTestSkill(t, rig.cwd, "middle-only", "")
	writeSubagentTestSkill(t, rig.cwd, "leaf-only", "")
	rig.approvedDefinition("middle", "skills: [middle-only, shared, denied]\ndisallowed_skills: [denied]\n")
	writeSubagentTestSkill(t, rig.cwd, "shared", "")
	writeSubagentTestSkill(t, rig.cwd, "denied", "")
	rig.approvedDefinition("leaf", "skills: [leaf-only, shared, denied]\n")
	rig.setChildProvider(func(st *session.State) llm.Provider {
		if st.Subagent().Name == "middle" {
			return scripted(toolStep(spawnCall("nested", "leaf", false)), answerStep("REPORT: middle"))
		}
		return scripted(answerStep("REPORT: leaf"))
	})
	mustSpawn(t, rig.parentAgent(), spawnReq("middle"))
	for depth, want := range map[int][]string{1: {"middle-only", "shared"}, 2: {"shared"}} {
		if got := subagentSkillNames(rig.childByDepth(depth)); !slices.Equal(got, want) {
			t.Fatalf("depth %d skill catalog = %v, want %v", depth, got, want)
		}
	}
	def, err := subagents.Parse("worker.md", []byte("---\ndescription: Check the build\nskills: [leaf-only, shared]\ndisallowed_skills: [shared]\n---\nCheck it.\n"))
	if err != nil {
		t.Fatal(err)
	}
	run, err := RunScheduledJob(t.Context(), rig.cfg, rig.mgr, nil, slog.Default(), ScheduledRunSpec{
		JobID: "nightly", JobSessionID: rig.parent.ID, JobSessionDir: rig.parent.GetPersistedSessionDir(),
		RunSessionID: session.NewSessionID(), Trigger: "manual", CWD: rig.cwd, Mode: "agent", Instruction: "Check the build.", Definition: def,
	})
	if err != nil {
		t.Fatal(err)
	}
	if done := rig.waitTask(run.ID); done.Status != bgtask.StatusSucceeded {
		t.Fatalf("scheduled run status = %s", done.Status)
	}
	if got := subagentSkillNames(rig.childByDepth(0)); !slices.Equal(got, []string{"leaf-only"}) {
		t.Fatalf("scheduled skill catalog = %v", got)
	}
}

func TestSubagentSkillsProviderContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rig := newSubagentRig(t, nil)
	writeSubagentTestSkill(t, rig.cwd, "alpha", "")
	writeSubagentTestSkill(t, rig.cwd, "beta", "")
	writeSubagentTestSkill(t, rig.cwd, "gamma", "")
	mustWrite(t, filepath.Join(rig.cwd, "AGENTS.md"), "PRESERVED_PROJECT_INSTRUCTIONS")
	rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("REPORT: done")) })
	for _, tc := range []struct {
		name, header string
		override     []string
		want         []string
	}{
		{"all", "", nil, []string{"alpha", "beta", "gamma"}},
		{"only", "skills: [alpha]\n", nil, []string{"alpha"}},
		{"none", "skills: null\n", nil, nil},
		{"none cannot be widened", "skills: null\n", []string{"beta"}, nil},
		{"deny wins", "skills: [alpha, beta]\ndisallowed_skills: [beta]\n", []string{"alpha", "beta", "gamma"}, []string{"alpha"}},
		{"deny only", "disallowed_skills: [beta]\n", []string{"beta", "gamma"}, []string{"gamma"}},
		{"empty override", "skills: [alpha]\n", []string{}, nil},
		{"no match", "skills: [alias-alpha, missing]\n", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig.approvedDefinition("worker", tc.header)
			req := spawnReq("worker")
			req.Skills = tc.override
			mustSpawn(t, rig.parentAgent(), req)
			children := rig.childStates()
			child := children[len(children)-1]
			provider := rig.childProviderOf(child)
			prompt, ok := provider.firstSystemPrompt()
			if !ok || !strings.Contains(prompt, "PRESERVED_PROJECT_INSTRUCTIONS") || !strings.Contains(prompt, "You are the unit subagent worker.") {
				t.Fatal("first request lost the project instructions or subagent role")
			}
			for _, name := range []string{"alpha", "beta", "gamma"} {
				if strings.Contains(prompt, "DESC_"+name) != slices.Contains(tc.want, name) || strings.Contains(prompt, "BODY_"+name) {
					t.Fatalf("first request has incorrect exposure of %q", name)
				}
			}
			if !provider.everOffered(loadSkillToolName) || strings.Contains(prompt, loadSkillHint) != (len(tc.want) != 0) {
				t.Fatal("load_skill registration changed or the discovery hint disagrees with catalog visibility")
			}
			catalog := buildSkillsPromptMarkdown(child.GetSkills(), nil, true)
			if !strings.Contains(prompt, catalog) {
				t.Fatal("measured skill block is not present verbatim in the provider request")
			}
			t.Logf("first provider request: %d skill entries, %d skill block bytes, %d system bytes", len(child.GetSkills()), len(catalog), len(prompt))
		})
	}
}

func TestSubagentSkillsParallelChildren(t *testing.T) {
	rig := newSubagentRig(t, nil)
	for _, name := range []string{"alpha", "beta"} {
		writeSubagentTestSkill(t, rig.cwd, name, "")
	}
	rig.mgr.ReloadSessionWorkspace(t.Context(), rig.parent)
	rig.approvedDefinition("worker", "")
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	gate := release
	rig.setChildProvider(func(*session.State) llm.Provider {
		return scripted(func(msgs []llm.Message, defs []llm.ToolDefinition, onChunk func(llm.StreamChunk)) *llm.Response {
			entered <- struct{}{}
			return gateStep(t, gate, answerStep("REPORT: done"))(msgs, defs, onChunk)
		})
	})
	for _, name := range []string{"alpha", "beta"} {
		req := spawnReq("worker")
		req.Background, req.Skills = true, []string{name}
		mustSpawn(t, rig.parentAgent(), req)
		select {
		case <-entered:
		case <-time.After(testWait):
			t.Fatalf("child with skill %s did not reach the provider", name)
		}
	}
	children := rig.childStates()
	for i, want := range []string{"alpha", "beta"} {
		if got := subagentSkillNames(children[i]); !slices.Equal(got, []string{want}) {
			t.Fatalf("child %d skill catalog = %v, want %s", i, got, want)
		}
	}
	rootSkills := subagentSkillNames(rig.parent)
	if !slices.Contains(rootSkills, "alpha") || !slices.Contains(rootSkills, "beta") {
		t.Fatalf("parallel children changed the root catalog: %v", rootSkills)
	}
	close(release)
	release = nil
	for _, task := range rig.agentTasks() {
		if done := rig.waitTask(task.ID); done.Status != bgtask.StatusSucceeded {
			t.Fatalf("background child status = %s", done.Status)
		}
	}
}

func TestSubagentSkillsWithoutDiscoveryTool(t *testing.T) {
	for _, tc := range []struct {
		name      string
		tools     string
		discovery bool
	}{
		{"auto-discovery disabled", "", false},
		{"tool excluded by definition", "tools: [read]\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSubagentRig(t, func(cfg *config.Config) { cfg.Skills.AutoDiscovery = &tc.discovery })
			writeSubagentTestSkill(t, rig.cwd, "alpha", "")
			writeSubagentTestSkill(t, rig.cwd, "beta", "")
			rig.approvedDefinition("worker", tc.tools+"skills: [alpha]\n")
			mustSpawn(t, rig.parentAgent(), spawnReq("worker"))
			p := rig.childProviderOf(rig.childByDepth(1))
			prompt, ok := p.firstSystemPrompt()
			if !ok || !strings.Contains(prompt, "DESC_alpha") || strings.Contains(prompt, "DESC_beta") {
				t.Fatal("allowlist did not filter the catalog without load_skill")
			}
			if strings.Contains(prompt, loadSkillHint) || p.everOffered(loadSkillToolName) {
				t.Fatal("load_skill was offered or advertised despite the existing tool restriction")
			}
		})
	}
}
