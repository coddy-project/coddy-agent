package serve

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPrepareAttachmentsReadsIncomingAndQuotedFiles(t *testing.T) {
	root := t.TempDir()
	store := extensions.BlobStoreForHome(root)
	image, err := store.Create("max", "shot.png", "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := image.WriteAt([]byte("\x89PNG\r\n\x1a\n"), 0); err != nil {
		t.Fatal(err)
	}
	document, err := store.Create("max", "report.pdf", "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := document.WriteAt([]byte("%PDF-1.4"), 0); err != nil {
		t.Fatal(err)
	}
	conversation := &extensionMessengerConversation{
		runtime: &Runtime{Paths: config.Paths{Home: root, CWD: root}},
		entry:   extensions.Entry{Manifest: extensions.Manifest{ID: "max"}},
		channel: extensions.ChannelManifest{ID: "prod"},
	}
	state := &session.State{ID: "sess_ext_test", CWD: root, SessionDir: filepath.Join(root, "bundle")}
	delivery := channel.Delivery{
		Channel: "max/prod", TurnID: "turn_test",
		Peer: channel.Peer{UserID: "u1"},
		Message: channel.IncomingMessage{
			Attachments: []channel.Attachment{{Kind: "image", Handle: image.Handle}},
			ReplyTo:     &channel.MessageRef{Attachments: []channel.Attachment{{Kind: "document", Handle: document.Handle}}},
		},
	}
	blocks, images, err := conversation.prepareAttachments(state, delivery)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].Name != "shot.png" || len(blocks) != 1 || !strings.Contains(blocks[0].Text, "replied-to message") {
		t.Fatalf("images %+v, blocks %+v", images, blocks)
	}
	files, err := filepath.Glob(filepath.Join(root, ".coddy", "messenger", channel.SessionID("max", "prod", delivery.Peer), "*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("saved files %v, %v", files, err)
	}
}

func TestWorkspacePromiseChecksExistingDirectory(t *testing.T) {
	root := t.TempDir()
	group := filepath.Join(root, "group")
	if err := os.Mkdir(group, 0o700); err != nil {
		t.Fatal(err)
	}
	conversation := &extensionMessengerConversation{
		runtime: &Runtime{Paths: config.Paths{CWD: root}},
		channel: extensions.ChannelManifest{Workspaces: map[string]string{"g1": group}},
	}
	workspace, promised, err := conversation.workspaceFor(channel.Peer{ChatID: "g1", IsGroup: true})
	if err != nil || !promised || workspace != group {
		t.Fatalf("workspace %q, promised %v, err %v", workspace, promised, err)
	}
	conversation.channel.Workspaces["g1"] = filepath.Join(root, "missing")
	if _, _, err := conversation.workspaceFor(channel.Peer{ChatID: "g1", IsGroup: true}); err == nil {
		t.Fatal("a missing promised workspace was accepted")
	}
	conversation.channel.Workspaces["g1"] = "relative-workspace"
	if _, _, err := conversation.workspaceFor(channel.Peer{ChatID: "g1", IsGroup: true}); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("a relative workspace error = %v", err)
	}
}

func TestHostPolicyWorkspaceOverridesManifestAndCanBeRequired(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	group := t.TempDir()
	policy := conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"]
	policy.RequireWorkspace = true
	policy.Chats["g1"] = config.ExtensionChannelChatPolicy{Access: "allow", Workspace: group}
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = policy
	workspace, promised, err := conversation.workspaceFor(channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true})
	if err != nil || !promised || workspace != group {
		t.Fatalf("workspace %q, promised %v, err %v", workspace, promised, err)
	}
	policy.Chats["g1"] = config.ExtensionChannelChatPolicy{Access: "allow"}
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = policy
	if _, _, err := conversation.workspaceFor(channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}); err == nil || !strings.Contains(err.Error(), "require_workspace") {
		t.Fatalf("required workspace error = %v", err)
	}
}

func TestPermissionPromptTextQuotesTheCall(t *testing.T) {
	if got := permissionPromptText(nil); got != "" {
		t.Fatalf("empty body %q", got)
	}
	const rationale = "Read the project settings."
	content := []acp.ToolCallResultItem{
		{Content: acp.ContentBlock{Type: acp.ContentTypeReasoning, Text: "private"}},
		{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: " \n"}},
		{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: " " + rationale + "\n"}},
		{Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "another block"}},
	}
	if got := permissionPromptText(content); got != rationale {
		t.Fatalf("prompt %q", got)
	}
	limit := strings.Repeat("я", permissionPromptRunes-1) + "📂"
	for _, tc := range []struct{ input, want string }{
		{limit, limit},
		{limit + "ещё", limit + "…"},
	} {
		got := permissionPromptText([]acp.ToolCallResultItem{{Content: acp.ContentBlock{Text: tc.input}}})
		if got != tc.want {
			t.Fatalf("got %d runes, want %d", len([]rune(got)), len([]rune(tc.want)))
		}
	}
}

func TestPermissionWithoutDeclaredSurfaceLogsTheRequiredManifestFields(t *testing.T) {
	var output bytes.Buffer
	conversation := &extensionMessengerConversation{
		runtime: &Runtime{Log: slog.New(slog.NewTextHandler(&output, nil))},
		channel: extensions.ChannelManifest{ID: "prod"},
	}
	sender := &extensionMessengerSender{conversation: conversation, delivery: channel.Delivery{Channel: "max/prod"}}
	result, err := sender.RequestPermission(context.Background(), acp.PermissionRequestParams{
		Options: []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}},
	})
	if err != nil || result.Outcome != "cancelled" {
		t.Fatalf("result %+v, err %v", result, err)
	}
	for _, want := range []string{"capability is not declared", "permissions", "features.cards and permissions_surface", "max/prod"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("log %q does not contain %q", output.String(), want)
		}
	}
}

func TestSaveMessengerBlobRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".coddy")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	blob, err := extensions.BlobStoreForHome(root).Create("max", "report.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blob.WriteAt([]byte("secret"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := saveMessengerBlob(root, "session", "turn", 0, blob); err == nil {
		t.Fatal("attachment was written through a workspace symlink")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside entries %v, %v", entries, err)
	}
}

func TestSaveMessengerBlobChecksExistingContent(t *testing.T) {
	root := t.TempDir()
	store := extensions.BlobStoreForHome(root)
	first, err := store.Create("max", "report.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.WriteAt([]byte("first"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := saveMessengerBlob(root, "session", "turn", 0, first); err != nil {
		t.Fatal(err)
	}
	second, err := store.Create("max", "report.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.WriteAt([]byte("other"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := saveMessengerBlob(root, "session", "turn", 0, second); err == nil {
		t.Fatal("same-size different attachment content was reused")
	}
}

func TestAppendMessengerFile_KeepsOneFileFromTwoRoads(t *testing.T) {
	dir := t.TempDir()
	makeFile := func(path, name, data string) channel.Attachment {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return channel.Attachment{Path: path, Name: name}
	}
	first := makeFile("winter-sha.png", "winter.png", "picture")
	files := []channel.Attachment{first}
	for _, tc := range []struct {
		file channel.Attachment
		want int
	}{
		{channel.Attachment{Path: first.Path, Name: "alias.png"}, 1},
		{makeFile("artifact", "winter.png", "picture"), 1},
		{makeFile("renamed", "summer.png", "picture"), 2},
		{makeFile("different", "winter.png", "another"), 3},
		{makeFile("smaller", "winter.png", "small"), 4},
		{channel.Attachment{Path: filepath.Join(dir, "missing"), Name: "winter.png"}, 5},
	} {
		files = uniqueMessengerFiles(append(files, tc.file))
		if len(files) != tc.want || files[0].Path != first.Path {
			t.Fatalf("after %s: %+v", tc.file.Path, files)
		}
	}
}
