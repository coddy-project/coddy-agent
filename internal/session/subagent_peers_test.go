package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func peerFixture(t *testing.T) (*Manager, func(id, parent string) *State) {
	t.Helper()
	cfg := &config.Config{}
	m := &Manager{sessions: map[string]*State{}}
	cwd := t.TempDir()
	return m, func(id, parent string) *State {
		st := &State{ID: id, CWD: cwd, Mode: ModeAgent, PermissionMode: "ask", childRun: true}
		names := []string{"read", SubagentPeersToolName, SubagentMessageToolName}
		st.SetSubagentMeta(SubagentMeta{Name: "general", Role: "coordinate", ParentSessionID: parent, Tools: names})
		send := TurnSend{PeerPolicy: cfg, PeerTools: names, Input: llm.ProviderInput{Type: "openai"}}
		for _, name := range names {
			send.Tools = append(send.Tools, llm.ToolDefinition{Name: name})
		}
		st.SetTurnSend(send)
		m.sessions[id] = st
		return st
	}
}

func TestSubagentPeerMailboxScopeAndBounds(t *testing.T) {
	m, add := peerFixture(t)
	a, b, c := add("a", "root"), add("b", "root"), add("c", "other")
	b.SetTitlePinnedWithoutPersist("Check migration tests")
	for _, st := range []*State{a, b, c} {
		defer m.markTurnActive(st.ID)()
	}
	inbox, err := m.SubagentPeers(a)
	if err != nil || len(inbox.Peers) != 1 || inbox.Peers[0].SessionID != b.ID || inbox.Peers[0].Task != "Check migration tests" {
		t.Fatalf("peers=%+v err=%v", inbox, err)
	}
	for _, id := range []string{a.ID, c.ID, "missing"} {
		if err := m.SendSubagentPeerMessage(a, id, "request"); err == nil {
			t.Errorf("accepted %s", id)
		}
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	inbox, err = m.SubagentPeers(b)
	if err != nil || len(inbox.Messages) != 1 || !reflect.DeepEqual(inbox.Messages[0], PeerMessage{FromID: a.ID, FromName: "general", Text: "hello"}) {
		t.Fatalf("inbox=%+v err=%v", inbox, err)
	}
	inbox, _ = m.SubagentPeers(b)
	if len(inbox.Messages) != 0 {
		t.Fatal("mail was not drained")
	}
	for i := 0; i < maxPeerMailbox; i++ {
		if err := m.SendSubagentPeerMessage(a, b.ID, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, "x"); err == nil {
		t.Fatal("unbounded mailbox")
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, strings.Repeat("x", maxPeerMessageBytes+1)); err == nil {
		t.Fatal("unbounded message")
	}
}

func TestSubagentPeersRejectIncompatibleAuthority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*State, *TurnSend)
		hidden bool
	}{
		{"ACP", func(_ *State, o *TurnSend) { o.Input.Type = "acp" }, true},
		{"restricted turn", func(s *State, _ *TurnSend) { s.SetTurnRestriction(&TurnRestriction{AskAlways: true}) }, true},
		{"blind reviewer", func(s *State, _ *TurnSend) {
			s.SetSubagentMeta(SubagentMeta{Name: "explore", ParentSessionID: "root", Tools: []string{"read"}})
		}, true},
		{"effective toolset", func(_ *State, o *TurnSend) { o.PeerTools = append(o.PeerTools, "run_command") }, false},
		{"policy", func(_ *State, o *TurnSend) { o.PeerPolicy = &config.Config{} }, false},
		{"role", func(s *State, _ *TurnSend) { m := s.Subagent(); m.Role = "unrelated"; s.SetSubagentMeta(*m) }, false},
		{"permission mode", func(s *State, _ *TurnSend) { s.SetPermissionMode("bypass") }, false},
		{"cached grant", func(s *State, _ *TurnSend) { s.RestorePermissionGrantsWithoutPersist([]string{"go test"}, nil, nil) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, add := peerFixture(t)
			a, b := add("a", "root"), add("b", "root")
			defer m.markTurnActive(a.ID)()
			defer m.markTurnActive(b.ID)()
			offer, _ := b.TurnSend()
			tc.change(b, &offer)
			b.SetTurnSend(offer)
			if err := m.SendSubagentPeerMessage(a, b.ID, "request"); err == nil {
				t.Fatal("accepted incompatible peer")
			}
			inbox, err := m.SubagentPeers(a)
			if err != nil || (len(inbox.Peers) == 0) != tc.hidden {
				t.Fatalf("inbox=%+v err=%v", inbox, err)
			}
		})
	}
}

func TestSubagentPeersRejectInactiveAndStaleRuns(t *testing.T) {
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	root := &State{ID: "root"}
	m.sessions[root.ID] = root
	defer m.markTurnActive(root.ID)()
	if _, err := m.SubagentPeers(root); err == nil {
		t.Fatal("root accepted")
	}
	defer m.markTurnActive(a.ID)()
	end := m.markTurnActive(b.ID)
	if err := m.SendSubagentPeerMessage(a, b.ID, "for the old run"); err != nil {
		t.Fatal(err)
	}
	end()
	if err := m.SendSubagentPeerMessage(a, b.ID, "late"); err == nil {
		t.Fatal("inactive recipient accepted")
	}
	m.RetireSubagentSession(b.ID)
	resumed := add(b.ID, "root")
	defer m.markTurnActive(resumed.ID)()
	if _, err := m.SubagentPeers(b); err == nil {
		t.Fatal("stale run polled a resumed child")
	}
	if err := m.SendSubagentPeerMessage(b, a.ID, "stale sender"); err == nil {
		t.Fatal("stale run sent as a resumed child")
	}
	inbox, err := m.SubagentPeers(resumed)
	if err != nil || len(inbox.Messages) != 0 || len(m.peerMail) != 0 {
		t.Fatalf("old run mailbox left behind: %+v err=%v", inbox, err)
	}
}

func TestSubagentPeerFilesAdmission(t *testing.T) {
	for _, name := range []string{"foreign parent", "foreign workspace", "missing sender read", "missing recipient read", "denied path", "missing authorization", "authority changed"} {
		t.Run(name, func(t *testing.T) {
			m, add := peerFixture(t)
			parent := "root"
			if name == "foreign parent" {
				parent = "other"
			}
			a, b := add("a", "root"), add("b", parent)
			bundle := t.TempDir()
			b.setSessionDir(bundle)
			defer m.markTurnActive(a.ID)()
			defer m.markTurnActive(b.ID)()
			if err := os.WriteFile(filepath.Join(a.GetCWD(), "report.txt"), []byte("private fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "foreign workspace":
				b.SetCWD(t.TempDir())
			case "missing sender read", "missing recipient read":
				st := a
				if name == "missing recipient read" {
					st = b
				}
				offer, _ := st.TurnSend()
				offer.Tools = offer.Tools[1:]
				st.SetTurnSend(offer)
			}
			checked := false
			allow := func(_ context.Context, path string) error {
				checked = true
				if path != "report.txt" {
					t.Fatalf("checked unexpected path: %q", path)
				}
				if name == "denied path" {
					return errors.New("read denied")
				}
				if name == "authority changed" {
					b.SetPermissionMode("bypass")
				}
				return nil
			}
			if name == "missing authorization" {
				allow = nil
			}
			if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "report", []string{"report.txt"}, allow); err == nil {
				t.Fatal("attachment accepted")
			}
			if checked != (name == "denied path" || name == "authority changed") {
				t.Fatalf("unexpected authorization check: %v", checked)
			}
			if len(m.peerMail) != 0 {
				t.Fatal("failed transfer left mail behind")
			}
			if _, err := os.Stat(AssetsPath(bundle)); !os.IsNotExist(err) {
				t.Fatalf("failed transfer created assets: %v", err)
			}
		})
	}
}

func TestSubagentPeerFilesAcrossWorktrees(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	main, linked := a.GetCWD(), filepath.Join(t.TempDir(), "linked")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "test"}, {"worktree", "add", "-q", "--detach", linked, "HEAD"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = main
		platform.AdaptCommand(cmd)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, output, err)
		}
	}
	b.SetCWD(linked)
	b.setSessionDir(t.TempDir())
	endSender := m.markTurnActive(a.ID)
	defer endSender()
	defer m.markTurnActive(b.ID)()
	source := filepath.Join(main, "report.txt")
	if err := os.WriteFile(source, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "report", []string{"report.txt", "report.txt"}, allowPeerTestRead); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	endSender()
	inbox, err := m.SubagentPeers(b)
	if err != nil || len(inbox.Messages) != 2 || len(inbox.Messages[0].Files) != 1 || len(inbox.Messages[1].Files) != 1 {
		t.Fatalf("inbox=%+v err=%v", inbox, err)
	}
	f := inbox.Messages[0].Files[0]
	if f.Path != inbox.Messages[1].Files[0].Path || filepath.Dir(f.Path) != filepath.Join(AssetsPath(b.GetPersistedSessionDir()), "peer-files") {
		t.Fatalf("not a deduplicated recipient asset: %+v", inbox.Messages)
	}
	if got, err := os.ReadFile(f.Path); err != nil || string(got) != "original" {
		t.Fatalf("snapshot=%q err=%v", got, err)
	}
	if len(m.peerMail) != 0 {
		t.Fatal("poll did not release queued files")
	}
}

func allowPeerTestRead(context.Context, string) error { return nil }

func TestSubagentPeerFilesMailboxQuota(t *testing.T) {
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	b.setSessionDir(t.TempDir())
	defer m.markTurnActive(a.ID)()
	defer m.markTurnActive(b.ID)()
	file, err := os.Create(filepath.Join(a.GetCWD(), "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(MaxTransferBytes); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	for range maxPeerQueuedBytes / MaxTransferBytes {
		if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "large", []string{"large.bin"}, allowPeerTestRead); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "one too many", []string{"large.bin"}, func(context.Context, string) error { t.Fatal("full mailbox authorized another read"); return nil }); err == nil {
		t.Fatal("full attachment mailbox accepted a new send")
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, "text still allowed"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SubagentPeers(b); err != nil {
		t.Fatal(err)
	}
	if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "second round", []string{"large.bin"}, allowPeerTestRead); err != nil {
		t.Fatal(err)
	}
}

func TestSubagentPeerFilesRejectSymlinkAssetDir(t *testing.T) {
	bundle, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, AssetsPath(bundle)); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, _, err := savePeerFiles(bundle, []peerFileSnapshot{{name: "a.txt", data: []byte("test")}}); err == nil {
		t.Fatal("followed symlink in asset path")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("modified symlink target: %v, %v", entries, err)
	}
}

func TestSubagentPeerFilesDroppedBeforeMaterialization(t *testing.T) {
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	b.setSessionDir(t.TempDir())
	defer m.markTurnActive(a.ID)()
	defer m.markTurnActive(b.ID)()
	if err := os.WriteFile(filepath.Join(a.GetCWD(), "report.txt"), []byte("not for changed authority"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "report", []string{"report.txt"}, allowPeerTestRead); err != nil {
		t.Fatal(err)
	}
	b.SetPermissionMode("bypass")
	inbox, err := m.SubagentPeers(b)
	if err != nil || len(inbox.Messages) != 0 || len(m.peerMail) != 0 {
		t.Fatalf("inbox=%+v err=%v", inbox, err)
	}
	if _, err := os.Stat(AssetsPath(b.GetPersistedSessionDir())); !os.IsNotExist(err) {
		t.Fatalf("dropped attachments created assets: %v", err)
	}
}

func TestSubagentPeerDeliveryConcurrency(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(fmt.Sprintf("revoke=%t", revoke), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, add := peerFixture(t)
				a, b, c := add("a", "root"), add("b", "root"), add("c", "root")
				b.setSessionDir(t.TempDir())
				for _, st := range []*State{a, b, c} {
					defer m.markTurnActive(st.ID)()
				}
				if err := os.WriteFile(filepath.Join(a.GetCWD(), "report.txt"), []byte("snapshot"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "first", []string{"report.txt"}, allowPeerTestRead); err != nil {
					t.Fatal(err)
				}
				for range maxPeerMailbox - 2 {
					if err := m.SendSubagentPeerMessage(a, b.ID, "old"); err != nil {
						t.Fatal(err)
					}
				}
				entered, release := make(chan struct{}), make(chan struct{})
				defer func() {
					select {
					case <-release:
					default:
						close(release)
					}
				}()
				type result struct {
					inbox PeerInbox
					err   error
				}
				first, next, other := make(chan result, 1), make(chan result, 1), make(chan error, 1)
				go func() {
					v, err := m.pollSubagentPeers(b, func(dir string, files []peerFileSnapshot) ([]PeerFile, func(bool), error) {
						saved, finish, err := savePeerFiles(dir, files)
						close(entered)
						<-release
						return saved, finish, err
					})
					first <- result{v, err}
				}()
				synctest.Wait()
				select {
				case <-entered:
				default:
					t.Fatal("writer did not reach delivery barrier")
				}
				go func() {
					if _, err := m.SubagentPeers(c); err != nil {
						other <- err
						return
					}
					if err := m.SendSubagentPeerMessage(a, b.ID, "new"); err != nil {
						other <- err
						return
					}
					if err := m.SendSubagentPeerMessage(a, b.ID, "over quota"); err == nil {
						other <- errors.New("in-flight messages not charged to quota")
						return
					}
					other <- nil
				}()
				synctest.Wait()
				select {
				case err := <-other:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("other peer operations blocked on recipient disk I/O")
				}
				if revoke {
					b.SetPermissionMode("bypass")
				}
				go func() { v, err := m.SubagentPeers(b); next <- result{v, err} }()
				synctest.Wait()
				select {
				case <-next:
					t.Fatal("second poll overtook the first")
				default:
				}
				close(release)
				synctest.Wait()
				var r1, r2 result
				select {
				case r1 = <-first:
				default:
					t.Fatal("first poll blocked")
				}
				select {
				case r2 = <-next:
				default:
					t.Fatal("second poll blocked")
				}
				if r1.err != nil || r2.err != nil {
					t.Fatalf("poll errors: %v, %v", r1.err, r2.err)
				}
				if revoke {
					if len(r1.inbox.Messages)+len(r2.inbox.Messages) != 0 {
						t.Fatal("delivered after authority change")
					}
					entries, err := os.ReadDir(filepath.Join(AssetsPath(b.GetPersistedSessionDir()), "peer-files"))
					if err != nil || len(entries) != 0 {
						t.Fatalf("revoked attachments left assets: %v, %v", entries, err)
					}
				} else if len(r1.inbox.Messages) != maxPeerMailbox-1 || r1.inbox.Messages[0].Text != "first" || len(r1.inbox.Messages[0].Files) != 1 || len(r2.inbox.Messages) != 1 || r2.inbox.Messages[0].Text != "new" {
					t.Fatalf("wrong poll batches: %+v, %+v", r1.inbox, r2.inbox)
				}
			})
		})
	}
}

func TestSubagentPeerFilesRejectAliasesBeforeAuthorization(t *testing.T) {
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	b.setSessionDir(t.TempDir())
	defer m.markTurnActive(a.ID)()
	defer m.markTurnActive(b.ID)()
	for _, alias := range []string{"notes.txt.", "notes.txt ", "reports./notes.txt", "reports /notes.txt"} {
		err := m.SendSubagentPeerFiles(context.Background(), a, b.ID, "test", []string{"valid.txt", alias}, func(context.Context, string) error { t.Fatal("invalid batch reached authorization"); return nil })
		if err == nil {
			t.Errorf("accepted %q", alias)
		}
	}
}
