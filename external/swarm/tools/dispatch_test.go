//go:build swarm

package swarmtools

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestLocalDispatchStopsOversizedResponse(t *testing.T) {
	r := relay{local: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n, err := w.Write(make([]byte, replyLimit+1))
		if n != replyLimit || err == nil || req.Context().Err() == nil {
			t.Errorf("oversized write: %d bytes, err %v, request %v", n, err, req.Context().Err())
		}
	})}
	if err := r.request(t.Context(), "/swarm/topology", nil, "", new(any)); err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatalf("expected size error, got %v", err)
	}
}

func TestLocalDispatchHandlesProxyAbort(t *testing.T) {
	r := relay{local: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(`{"partial":true}`))
		panic(http.ErrAbortHandler)
	})}
	if err := r.request(t.Context(), "/swarm/topology", nil, "", new(any)); err == nil {
		t.Fatal("accepted an aborted response")
	}
}

func TestDispatchRetainsCompletedWork(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	withdraw := swarm.PublishDispatcher(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/slow/") {
			<-r.Context().Done()
			return
		}
		_, _ = fmt.Fprint(w, `{"id":"sess_ok","status":"completed","output":[{"type":"text","text":"already done"}]}`)
		cancel()
	}))
	defer withdraw()
	out, err := (clients{local: true}).dispatch(ctx, `{"tasks":[{"node":"done","prompt":"first"},{"node":"slow","prompt":"second"}]}`, &tooling.Env{})
	if err != nil || !strings.Contains(out, "already done") || !strings.Contains(out, `"error"`) {
		t.Fatalf("batch: %s, %v", out, err)
	}
}

func TestDispatchRejectsAnotherSession(t *testing.T) {
	r := relay{local: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"id":"sess_unrelated","status":"completed","output":[{"type":"text","text":"someone else's work"}]}`)
	})}
	out := r.run(t.Context(), task{Node: "east", Prompt: "continue", SessionID: "sess_expected"})
	if out.Error == "" || out.Text != "" || out.SessionID != "sess_expected" {
		t.Fatalf("mismatched reply: %+v", out)
	}
}
