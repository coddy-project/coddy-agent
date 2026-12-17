package serve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestMessengerSelectionRechecksWorkspace(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	c.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{Admins: []string{"u1"}, ResumeAll: []string{"u1"}}
	st, err := c.runtime.Mgr.EnsureHTTPSessionAs(t.Context(), "sess_web", c.runtime.Paths.CWD, "web")
	if err != nil {
		t.Fatal(err)
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "other workspace"})
	id := st.GetID()
	if err := c.resumeSession(t.Context(), peer, id); err != nil {
		t.Fatal(err)
	}
	c.bind(id, peer, st)
	c.channel.Workspace = t.TempDir()
	menu, err := c.commandResume(t.Context(), channel.CommandRequest{Peer: peer})
	if err != nil || len(menu.Options) != 0 {
		t.Fatalf("other workspace in menu: %+v %v", menu, err)
	}
	if _, ok := c.binding(id); ok {
		t.Error("still mirroring outside the new workspace")
	}
	for _, msg := range []channel.CommandMessage{{Name: "context"}, {Name: "model", Arguments: "test/model"}, {Name: "resume", Arguments: id}} {
		if result, err := c.Command(t.Context(), channel.CommandRequest{Peer: peer, Message: msg}); err == nil && result.SessionID == id {
			t.Errorf("%s still uses previous workspace", msg.Name)
		}
	}
	if _, err := c.commandState(peer); err == nil {
		t.Error("contributed command still uses previous workspace")
	}
	if _, err := c.clearSession(peer); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkMessengerAttachmentCollision(b *testing.B) {
	dir := b.TempDir()
	data := make([]byte, 256<<10)
	files := make([]channel.Attachment, 16)
	for i := range files {
		data[0] = byte(i)
		path := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(path, data, 0600); err != nil {
			b.Fatal(err)
		}
		files[i] = channel.Attachment{Name: "image.png", Path: path}
	}
	for b.Loop() {
		out := uniqueMessengerFiles(files)
		if len(out) != len(files) {
			b.Fatal(len(out))
		}
	}
}

func TestMessengerMissingSelectionIsNotRecreated(t *testing.T) {
	c, store, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	c.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{Admins: []string{"u1"}, ResumeAll: []string{"u1"}}
	if err := store.Select(peer.Conversation(), "sess_deleted"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.commandState(peer); err == nil || c.runtime.Mgr.SessionByID("sess_deleted") != nil {
		t.Fatal("recreated a deleted selection")
	}
}

func TestMessengerResumeMenuLimit(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	rows := make([]session.SessionListEntry, 101)
	for i := range rows {
		rows[i].SessionID = fmt.Sprintf("sess_%03d", i)
	}
	peer := channel.Peer{UserID: "u1"}
	menu := c.resumeMenu(peer, rows)
	if len(menu.Options) != 100 || !strings.Contains(menu.Text, "/resume") {
		t.Fatalf("%d options, %q", len(menu.Options), menu.Text)
	}
	hits := matchMessengerSessions(rows, "sess_100")
	if len(hits) != 1 || hits[0].SessionID != "sess_100" {
		t.Fatalf("lost match: %+v", hits)
	}
}
