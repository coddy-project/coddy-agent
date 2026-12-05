//go:build http

package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSubagentMessageRejectsEmptyText(t *testing.T) {
	mgr, srv, _ := testHTTPServerPersist(t)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	_, childID := subagentChildFixture(t, mgr, t.TempDir())
	for _, payload := range []string{`{}`, `{"text":" \n\t "}`} {
		status, body := httpJSON(t, ts, http.MethodPost, "/coddy/sessions/"+childID+"/subagent-message", payload, nil)
		if status != http.StatusBadRequest {
			t.Errorf("empty message %s: got HTTP %d (%v), want 400", payload, status, body)
		}
	}
}
