package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func sessionSearchTestContext(id string) context.Context {
	return session.WithSessionSearchCapability(context.Background(), id, &session.FileStore{}, func(string) bool { return false })
}

func TestSessionSearchRequiresTrustedTurn(t *testing.T) {
	_, err := SessionSearchTool().Execute(context.Background(), `{"query":"secret"}`, &tooling.Env{CWD: t.TempDir(), SessionID: "sess_current", SessionDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("untrusted turn: %v", err)
	}
}

func TestSessionSearchRequiresQueryUnlessActiveOnly(t *testing.T) {
	ctx := sessionSearchTestContext("sess_current")
	_, err := SessionSearchTool().Execute(ctx, `{}`, &tooling.Env{CWD: t.TempDir(), SessionID: "sess_current", SessionDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "query") {
		t.Fatalf("missing query: %v", err)
	}
}

func TestSessionSearchScopedMetadata(t *testing.T) {
	store := &session.FileStore{Root: t.TempDir()}
	cwd, other := t.TempDir(), t.TempDir()
	save := func(id, workspace, origin string, empty bool) {
		t.Helper()
		dir, err := store.EnsureLayout(id)
		if err != nil {
			t.Fatal(err)
		}
		st := &session.State{ID: id, CWD: workspace, SessionDir: dir, Mode: session.ModeAgent}
		st.SetTitlePinned("Neutral title")
		if origin != "" {
			st.SetOriginWithoutPersist(origin)
		}
		if !empty {
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "secret needle content"})
		}
		if err := store.Save(st); err != nil {
			t.Fatal(err)
		}
	}
	save("sess_current", cwd, "", false)
	save("sess_match", cwd, "", false)
	save("sess_other", other, "", false)
	save("sess_gateway", cwd, session.GatewayOrigin("telegram"), false)
	save("sess_empty", cwd, "", true)
	save("sess_active", cwd, "", true)
	ctx := session.WithSessionSearchCapability(context.Background(), "sess_current", store, func(id string) bool { return id == "sess_active" })
	env := &tooling.Env{CWD: cwd, SessionID: "sess_current"}
	result, err := SessionSearchTool().Execute(ctx, `{"query":"needle"}`, env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result, "secret") || strings.Contains(result, "sess_other") || strings.Contains(result, "sess_current") || strings.Contains(result, "sess_gateway") || !strings.Contains(result, "sess_match") {
		t.Fatalf("unexpected result %s", result)
	}
	result, err = SessionSearchTool().Execute(ctx, `{"active_only":true}`, env)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Sessions []sessionSearchRow `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(result), &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Sessions) != 1 || output.Sessions[0].ID != "sess_active" || !output.Sessions[0].Active {
		t.Fatalf("active result %s", result)
	}
	if _, err := SessionSearchTool().Execute(ctx, `{"active_only":true}`, &tooling.Env{CWD: cwd, SessionID: "sess_child"}); err == nil {
		t.Fatal("child inherited capability")
	}
}

func TestSessionSearchLimitKeepsCompleteIDs(t *testing.T) {
	store := &session.FileStore{Root: t.TempDir()}
	cwd := t.TempDir()
	for i := 0; i <= sessionSearchLimit; i++ {
		id := fmt.Sprintf("sess_%s%d", strings.Repeat("a", 130), i)
		dir, err := store.EnsureLayout(id)
		if err != nil {
			t.Fatal(err)
		}
		st := &session.State{ID: id, CWD: cwd, SessionDir: dir, Mode: session.ModeAgent}
		st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "deploy"})
		if err := store.Save(st); err != nil {
			t.Fatal(err)
		}
	}
	ctx := session.WithSessionSearchCapability(t.Context(), "sess_current", store, func(string) bool { return true })
	result, err := SessionSearchTool().Execute(ctx, `{"query":"deploy","active_only":true}`, &tooling.Env{SessionID: "sess_current", CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Sessions  []sessionSearchRow `json:"sessions"`
		Truncated bool               `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(result), &output); err != nil {
		t.Fatal(err)
	}
	if !output.Truncated || len(output.Sessions) != sessionSearchLimit {
		t.Fatalf("unexpected page: %s", result)
	}
	for _, row := range output.Sessions {
		if !store.HasPersistedSnapshot(row.ID) {
			t.Fatalf("unusable ID %q", row.ID)
		}
	}
}
