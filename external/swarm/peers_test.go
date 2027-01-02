//go:build swarm

package swarm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

const (
	peersTestPair   = "pair-only"
	peersTestClient = "client-only"
)

func peerFixture(t testing.TB, relay string) *Server {
	t.Helper()
	cfg := &config.Config{}
	cfg.Swarm.Name = relay
	cfg.Swarm.Host = "127.0.0.1"
	cfg.Swarm.AuthToken = peersTestClient
	cfg.Swarm.PairingTokens = []string{peersTestPair}
	s, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func peerRegisterFixture(t testing.TB, s *Server, node, kind, secret string) string {
	t.Helper()
	// The address needs no listener; peer operations must never dial it.
	out, err := s.registry.Register(swarmdto.RegisterRequest{
		Name: node, Kind: kind, LeaseSecret: secret, InstanceUUID: node,
		Transport: swarmdto.TransportDirect, AdvertiseURL: "http://127.0.0.1:1",
		Token: "node-only", Labels: map[string]string{"private": "label"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.LeaseSecret
}

func peerRequestFixture(s *Server, method, path, node, bearer, body, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Coddy-Swarm-Node", node)
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestSwarmPeersFeature(t *testing.T) {
	type list struct {
		Relay string
		Peers []map[string]string
	}
	var relay *Server
	var joins map[string]string
	var last list
	opts := &godog.Options{Format: "progress", Paths: []string{"../../features/swarm_peers.feature"}, TestingT: t, Strict: true}
	suite := godog.TestSuite{Name: "swarm_peers", Options: opts, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			joins = make(map[string]string)
			return ctx, nil
		})
		sc.Step(`^a peer relay named "([^"]+)" with separate pairing and client credentials$`, func(name string) {
			relay = peerFixture(t, name)
		})
		sc.Step(`^"([^"]+)" and "([^"]+)" are live registrations on that relay$`, func(a, b string) {
			for _, name := range []string{a, b} {
				joins[name] = peerRegisterFixture(t, relay, name, swarmdto.KindAgent, "")
			}
		})
		sc.Step(`^"([^"]+)" lists her peers$`, func(name string) error {
			w := peerRequestFixture(relay, http.MethodGet, "/swarm/peers", name, joins[name], "", "")
			if w.Code != http.StatusOK {
				return fmt.Errorf("list: HTTP %d: %s", w.Code, w.Body)
			}
			return json.Unmarshal(w.Body.Bytes(), &last)
		})
		sc.Step(`^the relay names itself "([^"]+)" and lists only "([^"]+)" as a peer agent$`, func(name, peer string) error {
			want := list{Relay: name, Peers: []map[string]string{{"name": peer, "kind": "agent"}}}
			if !reflect.DeepEqual(last, want) {
				return fmt.Errorf("peer list = %#v, want %#v", last, want)
			}
			return nil
		})
		sc.Step(`^"([^"]+)" sends "([^"]+)" to "([^"]+)" through the relay$`, func(from, text, to string) error {
			w := peerRequestFixture(relay, http.MethodPost, "/swarm/peers/message", from, joins[from], fmt.Sprintf(`{"to":%q,"message":%q}`, to, text), "")
			if w.Code != http.StatusOK {
				return fmt.Errorf("send: HTTP %d: %s", w.Code, w.Body)
			}
			return nil
		})
		inbox := func(name string, want []map[string]string) error {
			w := peerRequestFixture(relay, http.MethodPost, "/swarm/peers/inbox", name, joins[name], "", "")
			if w.Code != http.StatusOK {
				return fmt.Errorf("inbox: HTTP %d: %s", w.Code, w.Body)
			}
			var out struct{ Messages []map[string]string }
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				return err
			}
			if !reflect.DeepEqual(out.Messages, want) {
				return fmt.Errorf("inbox = %#v, want %#v", out.Messages, want)
			}
			return nil
		}
		sc.Step(`^"([^"]+)" receives "([^"]+)" from "([^"]+)"$`, func(to, text, from string) error {
			return inbox(to, []map[string]string{{"from": from, "message": text}})
		})
		sc.Step(`^"([^"]+)" sees an empty inbox on the next read$`, func(name string) error {
			return inbox(name, []map[string]string{})
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("swarm peer feature failed")
	}
}

func TestPeerCredentialAndOriginIsolation(t *testing.T) {
	s := peerFixture(t, "team")
	alice := peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	bob := peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, "")
	for _, tc := range []struct {
		name, node, secret, origin string
		want                       int
	}{
		{"pairing", "alice", peersTestPair, "", http.StatusUnauthorized},
		{"client", "alice", peersTestClient, "", http.StatusUnauthorized},
		{"node token", "alice", "node-only", "", http.StatusUnauthorized},
		{"other lease", "alice", bob, "", http.StatusUnauthorized},
		{"missing", "alice", "", "", http.StatusUnauthorized},
		{"opaque origin", "alice", alice, "null", http.StatusForbidden},
		{"browser origin", "alice", alice, "https://unrelated.example", http.StatusForbidden},
		{"owner", "alice", alice, "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, route := range [][2]string{{"GET", "/swarm/peers"}, {"POST", "/swarm/peers/inbox"}, {"POST", "/swarm/peers/message"}} {
				body := ""
				if route[1] == "/swarm/peers/message" {
					body = `{"to":"bob","message":"hello"}`
				}
				w := peerRequestFixture(s, route[0], route[1], tc.node, tc.secret, body, tc.origin)
				if w.Code != tc.want {
					t.Fatalf("%s: HTTP %d: %s", route[1], w.Code, w.Body)
				}
			}
		})
	}
	w := peerRequestFixture(s, "GET", "/swarm/nodes/bob/swarm/peers", "alice", peersTestClient, "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("mounted peers: HTTP %d: %s", w.Code, w.Body)
	}
	w = peerRequestFixture(s, "GET", "/swarm/peers?access_token="+alice, "alice", "", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("query credential: HTTP %d: %s", w.Code, w.Body)
	}
}

func TestPeerInboxUnknownLength(t *testing.T) {
	s := peerFixture(t, "team")
	alice := peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	bob := peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, "")
	if w := peerRequestFixture(s, "POST", swarmdto.PeerMessagePath, "alice", alice, `{"to":"bob","message":"hello"}`, ""); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	for _, body := range []string{"x", ""} {
		r := httptest.NewRequest(http.MethodPost, swarmdto.PeerInboxPath, strings.NewReader(body))
		r.ContentLength = -1
		r.TransferEncoding = []string{"chunked"}
		r.Header.Set(swarmdto.PeerNodeHeader, "bob")
		r.Header.Set("Authorization", "Bearer "+bob)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if body != "" && w.Code != http.StatusBadRequest {
			t.Fatalf("accepted unexpected input: HTTP %d", w.Code)
		}
		if body == "" && (w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "hello")) {
			t.Fatalf("empty request failed or lost the message: HTTP %d: %s", w.Code, w.Body)
		}
	}
}

func TestPeerInboxLeaseLifetimeAndFIFO(t *testing.T) {
	s := peerFixture(t, "team")
	now := time.Now()
	s.registry.now = func() time.Time { return now }
	alice := peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	bob := peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, "")
	send := func(to, body string, want int) {
		t.Helper()
		req := fmt.Sprintf(`{"to":%q,"message":%q}`, to, body)
		w := peerRequestFixture(s, "POST", "/swarm/peers/message", "alice", alice, req, "")
		if w.Code != want {
			t.Fatalf("send to %s: HTTP %d, want %d: %s", to, w.Code, want, w.Body)
		}
	}
	inbox := func(node, secret string, code int, want ...string) {
		t.Helper()
		w := peerRequestFixture(s, "POST", "/swarm/peers/inbox", node, secret, "", "")
		if w.Code != code {
			t.Fatalf("inbox for %s: HTTP %d, want %d: %s", node, w.Code, code, w.Body)
		}
		if code != http.StatusOK {
			return
		}
		var out struct {
			Messages []struct{ From, Message string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Messages) != len(want) {
			t.Fatalf("inbox for %s: %#v", node, out.Messages)
		}
		for i, m := range out.Messages {
			if m.From != "alice" || m.Message != want[i] {
				t.Fatalf("message %d = %#v", i, m)
			}
		}
	}
	w := peerRequestFixture(s, "POST", "/swarm/peers/message", "alice", alice, `{"to":"bob","message":"forged","from":"carol"}`, "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("forged sender: HTTP %d: %s", w.Code, w.Body)
	}
	send("alice", "self", http.StatusBadRequest)
	send("relay/bob", "path", http.StatusBadRequest)
	send("unknown", "missing", http.StatusNotFound)
	send("bob", " ", http.StatusBadRequest)
	send("bob", strings.Repeat("a", 2049), http.StatusBadRequest)
	var messages []string
	for i := 0; i < 16; i++ {
		msg := fmt.Sprint(i)
		messages = append(messages, msg)
		send("bob", msg, http.StatusOK)
	}
	send("bob", "overflow", http.StatusTooManyRequests)
	inbox("alice", alice, http.StatusOK)
	inbox("bob", bob, http.StatusOK, messages...)
	send("bob", "survives a normal heartbeat", http.StatusOK)
	peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, bob)
	inbox("bob", bob, http.StatusOK, "survives a normal heartbeat")
	send("bob", "expires", http.StatusOK)
	now = now.Add(s.registry.ttl)
	inbox("bob", bob, http.StatusUnauthorized)
	// An expired direct lease is not online even during its registry grace period.
	peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, bob)
	inbox("bob", bob, http.StatusOK)
	peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, alice)
	send("bob", "old sender", http.StatusOK)
	if _, err := s.registry.Delete("alice"); err != nil {
		t.Fatal(err)
	}
	alice = peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	inbox("bob", bob, http.StatusOK)
	send("bob", "old destination", http.StatusOK)
	if _, err := s.registry.Delete("bob"); err != nil {
		t.Fatal(err)
	}
	newBob := peerRegisterFixture(t, s, "bob", swarmdto.KindAgent, "")
	inbox("bob", bob, http.StatusUnauthorized)
	inbox("bob", newBob, http.StatusOK)

	other := peerFixture(t, "other")
	peerRegisterFixture(t, other, "bob", swarmdto.KindAgent, "")
	w = peerRequestFixture(other, "POST", "/swarm/peers/inbox", "bob", newBob, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("cross-relay lease: HTTP %d: %s", w.Code, w.Body)
	}
}

func TestPeerTunnelMustBeConnected(t *testing.T) {
	s := peerFixture(t, "team")
	alice := peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	joined, err := s.registry.Register(tunnelRequest("bob"))
	if err != nil {
		t.Fatal(err)
	}
	assertState := func(connected bool) {
		t.Helper()
		w := peerRequestFixture(s, "GET", "/swarm/peers", "alice", alice, "", "")
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"name":"bob"`) != connected {
			t.Fatalf("connected=%v: list HTTP %d: %s", connected, w.Code, w.Body)
		}
		w = peerRequestFixture(s, "POST", "/swarm/peers/inbox", "bob", joined.LeaseSecret, "", "")
		want := http.StatusUnauthorized
		if connected {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Fatalf("connected=%v: inbox HTTP %d: %s", connected, w.Code, w.Body)
		}
	}
	assertState(false)
	tun := &fakeTunnel{alive: true}
	if err := s.registry.AttachTransport("bob", joined.LeaseSecret, tun); err != nil {
		t.Fatal(err)
	}
	assertState(true)
	if err := tun.Close(); err != nil {
		t.Fatal(err)
	}
	assertState(false)
}
