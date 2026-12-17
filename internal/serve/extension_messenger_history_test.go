package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func historyRequest(peer channel.Peer, args string) channel.CommandRequest {
	return channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Name: "history", Key: "read", Arguments: args}}
}

func TestMessengerHistoryAccess(t *testing.T) {
	c, bindings, _ := commandConversationForTest(t)
	direct := channel.Peer{UserID: "u1"}
	group := channel.Peer{UserID: "u1", IsGroup: true, ChatID: "g1"}
	member := channel.Peer{UserID: "u2", IsAdmin: true, IsGroup: true, ChatID: "g1"}
	web, err := c.runtime.Mgr.EnsureHTTPSessionAs(t.Context(), "sess_web", c.runtime.Paths.CWD, "web")
	if err != nil {
		t.Fatal(err)
	}
	web.AddMessage(llm.Message{Role: llm.RoleUser, Content: "private"})
	reject := func(peer channel.Peer, args string) {
		t.Helper()
		if result, err := c.Command(t.Context(), historyRequest(peer, args)); err == nil || result.Text != "" {
			t.Fatalf("allowed %+v %q: %+v %v", peer, args, result, err)
		}
	}
	reject(direct, "sess_web")
	policies := c.runtime.Mgr.Cfg().Extensions.Channels
	p := policies["max/prod"]
	p.ResumeAll = []string{"u1"}
	policies["max/prod"] = p
	reject(member, "sess_web")
	reject(group, "sess_web 0")
	for _, args := range []string{"", "../sess_web", "sess_missing", "sess_web -1", "sess_web 1", "sess_web 0 x", "sess_web x"} {
		reject(direct, args)
	}
	if c.runtime.Mgr.SessionByID("sess_missing") != nil {
		t.Fatal("created a session")
	}
	c.channel.Workspace = t.TempDir()
	reject(direct, "sess_web 0")
	c.channel.Workspace = ""
	result, err := c.Command(t.Context(), historyRequest(direct, "sess_web 0"))
	if err != nil || result.Kind != "answer" || !strings.Contains(result.Text, "private") {
		t.Fatalf("history %+v %v", result, err)
	}
	if id, err := bindings.Current(direct.Conversation()); err != nil || id != "" || bindings.Selected(direct.Conversation()) != "" {
		t.Fatal("read changed binding")
	}
	chat := p.Chats["g1"]
	chat.ResumeAll = []string{"u1"}
	p.Chats["g1"] = chat
	if preview, err := c.Command(t.Context(), historyRequest(group, "sess_web")); err != nil || preview.History == nil || preview.History.Total != 1 {
		t.Fatalf("group preview %+v, %v", preview, err)
	}
	chat.ResumeAll = nil
	p.Chats["g1"] = chat
	reject(group, "sess_web 0")
	web.SetSubagentMeta(session.SubagentMeta{ParentSessionID: "parent", Name: "worker"})
	reject(direct, "sess_web")
}

func TestMessengerHistoryFromDisk(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	id := state.GetID()
	state.SetTitlePinned("Winter")
	for i := range 16 {
		state.AddMessage(llm.Message{Role: llm.RoleUser, Content: fmt.Sprintf("question %d", i)})
	}
	state.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: `last <coddy_file id="x"/>`, Reasoning: "secret", CreatedAt: "2026-12-10T12:34:56Z"})
	for _, m := range []llm.Message{
		{Role: llm.RoleTool, Content: "secret"},
		{Role: llm.RoleSystem, Content: "secret"},
		{Role: llm.RoleUser, InterruptedTurn: true, Content: "secret"},
		{Role: llm.RoleAssistant, Content: "  "},
	} {
		state.AddMessage(m)
	}
	c.runtime.Mgr.ForgetLiveSession(id)
	result, err := c.Command(t.Context(), historyRequest(peer, id))
	h := result.History
	if err != nil || h == nil || h.Total != 17 || h.Title != "Winter" || !h.HasMore || len(h.Lines) != 15 || h.Lines[0].Role != "assistant" || h.Lines[0].At != "2026-12-10T12:34:56Z" || h.Lines[0].Text != "last" || h.Lines[14].Text != "question 2" {
		t.Fatalf("tail %+v, %v", h, err)
	}
	result, err = c.Command(t.Context(), historyRequest(peer, id+" 0"))
	h = result.History
	if err != nil || h == nil || h.HasMore || h.Pages != 1 || len(h.Lines) != 0 || !strings.HasPrefix(h.Text, "Assistant: last\n\nUser: question 15") || !strings.HasSuffix(h.Text, "User: question 0") || strings.Contains(h.Text, "secret") {
		t.Fatalf("page %+v, %v", h, err)
	}
}

func TestMessengerHistoryPageBounds(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	a := strings.Repeat("😀", 900)
	b := strings.Repeat("x", 1780)
	long := strings.Repeat("🧑", 4000)
	lines := []channel.HistoryLine{{Role: "user", Text: a}, {Role: "assistant", Text: b}, {Role: "user", Text: long}}
	var joined strings.Builder
	for i := range 5 {
		text, pages := c.historyPage(lines, i)
		if pages != 5 || len(utf16.Encode([]rune(text))) > 3500 || !utf8.ValidString(text) || text == "" {
			t.Fatalf("page %d/%d: %d bytes", i, pages, len(text))
		}
		joined.WriteString(text)
	}
	if joined.String() != "User: "+a+"Assistant: "+b+"User: "+long {
		t.Fatal("split lost or reordered text")
	}
}

func TestMessengerHistoryPreviewBoundsAndPageJSON(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	state.AddMessage(llm.Message{Role: llm.RoleUser, Content: strings.Repeat("😀", 2000)})
	result, err := c.Command(t.Context(), historyRequest(peer, state.GetID()))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.History.Lines) != 1 || len(utf16.Encode([]rune(result.History.Lines[0].Text))) > 3500 || !result.History.HasMore {
		t.Fatalf("unbounded preview: %+v", result.History)
	}
	result, err = c.Command(t.Context(), historyRequest(peer, state.GetID()+" 0"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result.History)
	if err != nil || !strings.Contains(string(data), `"page":0`) {
		t.Fatalf("page JSON %s: %v", data, err)
	}
}

func TestMessengerHistoryPreviewTextHasMore(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		state.AddMessage(llm.Message{Role: llm.RoleUser, Content: strings.Repeat("x", 1400)})
	}
	result, err := c.Command(t.Context(), historyRequest(peer, state.GetID()))
	if err != nil || !result.History.HasMore {
		t.Fatalf("incomplete text: %+v, %v", result.History, err)
	}
}
