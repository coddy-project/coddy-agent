package swarm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPeerClientDoesNotFollowRedirects(t *testing.T) {
	const secret = "lease-secret-for-test"
	var redirected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/destination" {
			redirected.Store(true)
			return
		}
		if r.URL.Path != PeerListPath || r.Header.Get(PeerNodeHeader) != "alice" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("peer request did not use only the current lease credential")
		}
		http.Redirect(w, r, "/destination", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := NewClient(JoinOptions{RelayURL: srv.URL, Name: "alice", PairingToken: "not-the-lease", NodeToken: "also-not-the-lease"})
	if err != nil {
		t.Fatal(err)
	}
	c.online, c.leaseSecret = true, secret
	original := c.hc
	_, err = c.peerList(t.Context())
	if err == nil || !strings.Contains(err.Error(), "307") || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("expected a redacted redirect refusal, got %v", err)
	}
	if redirected.Load() || c.hc != original || c.hc.CheckRedirect != nil {
		t.Fatal("peer request followed a redirect or changed the join client")
	}
}

func TestPeerClientsRequireUnambiguousParent(t *testing.T) {
	ctx := t.Context()
	newJoin := func(t *testing.T, name string) (*JoinSet, *atomic.Int32) {
		t.Helper()
		var deliveries atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case PeerListPath:
				_, _ = fmt.Fprintf(w, `{"relay":%q,"peers":[{"name":"bob","kind":"agent"}],"url":"private"}`, name)
			case PeerMessagePath:
				deliveries.Add(1)
				_, _ = fmt.Fprint(w, `{"sent":true}`)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		c, err := NewClient(JoinOptions{RelayURL: srv.URL, Name: "alice"})
		if err != nil {
			t.Fatal(err)
		}
		c.online, c.leaseSecret = true, "lease-secret-for-test"
		set := &JoinSet{clients: []*Client{c}}
		registerJoinSet(set)
		t.Cleanup(set.Stop)
		return set, &deliveries
	}
	a, deliveriesA := newJoin(t, "same")
	_, deliveriesB := newJoin(t, "same")
	joins, err := ListPeerJoins(ctx)
	if err != nil || len(joins) != 2 || joins[0].Join == joins[1].Join {
		t.Fatalf("distinct selectors: %#v, %v", joins, err)
	}
	var aliasA string
	for _, entry := range activePeerClients() {
		if entry.client == a.clients[0] {
			aliasA = entry.id
		}
	}
	in := PeerSendRequest{To: "bob", Message: "hello"}
	for _, selector := range []string{"", "same", "https://missing.example"} {
		if err := SendPeerMessage(ctx, selector, in); err == nil {
			t.Fatalf("unexpected delivery with ambiguous or unknown selector %q", selector)
		}
	}
	if deliveriesA.Load() != 0 || deliveriesB.Load() != 0 {
		t.Fatal("unknown or ambiguous selector sent a message")
	}
	if err := SendPeerMessage(ctx, aliasA, in); err != nil || deliveriesA.Load() != 1 || deliveriesB.Load() != 0 {
		t.Fatalf("wrong relay selected: %v", err)
	}
	a.Stop()
	newJoin(t, "different")
	if _, err := selectPeerClient(ctx, aliasA); err == nil {
		t.Fatal("old selector silently pointed to a different parent")
	}
	if err := SendPeerMessage(ctx, "same", in); err != nil || deliveriesB.Load() != 1 {
		t.Fatalf("unique relay name failed: %v", err)
	}
}

func TestPeerRateLimitDependsOnOperation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	defer srv.Close()
	c, err := NewClient(JoinOptions{RelayURL: srv.URL, Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	c.online, c.leaseSecret = true, "lease-secret-for-test"
	for _, path := range []string{PeerEvalPath, PeerMessagePath} {
		err := c.peerRequest(t.Context(), http.MethodPost, path, nil, nil)
		if err == nil || strings.Contains(err.Error(), "inbox") != (path == PeerMessagePath) {
			t.Errorf("%s: %v", path, err)
		}
	}
}
