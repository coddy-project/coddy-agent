package remote

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestCommandCatalogFollowsSkillPages(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/coddy/commands" {
			_, _ = fmt.Fprint(w, `{"items":[{"name":"plugin"}]}`)
			return
		}
		if r.URL.Path != "/coddy/slash-commands" || r.Header.Get("X-Coddy-Session-ID") != "sess_1" {
			t.Errorf("unexpected catalog request: %s session=%q", r.URL, r.Header.Get("X-Coddy-Session-ID"))
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = fmt.Fprint(w, `{"items":[{"name":"app-init"}],"has_more":true}`)
		case "2":
			_, _ = fmt.Fprint(w, `{"items":[{"name":"plugin"},{"name":"rpa-init"}],"has_more":false}`)
		default:
			t.Errorf("unexpected page: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	h, err := NewHandler(Options{BaseURL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var names []string
	for _, c := range h.commandCatalog(t.Context(), "sess_1") {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"app-init", "plugin", "rpa-init"}) {
		t.Fatalf("catalog: %v", names)
	}
}
