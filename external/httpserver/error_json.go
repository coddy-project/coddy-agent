//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// errorJSON is the body of an error answer, {"error":{"message":msg}}, with
// msg encoded as JSON. Go's %q is not JSON: it writes a control character
// such as the ESC of a colour code as \x1b and invalid UTF-8 as \xNN, which
// no JSON parser accepts. HTML characters are left as they are, as %q left
// them, so an ordinary message reads the same as before.
func errorJSON(msg string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}{Error: struct {
		Message string `json:"message"`
	}{Message: msg}})
	return string(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}

func writeUnknownModelError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":{"message":"unknown model","type":"invalid_request_error","code":"model_not_found","param":"model"}}` + "\n"))
}

// writeModelNotListedError answers a request that names a model the build does
// not list. A model configured under a provider row that is switched off
// (providers[].enable: false) is still configured, so it gets a 400 naming the
// row and the key that turns it back on; anything else stays the unknown-model
// 404.
func writeModelNotListedError(w http.ResponseWriter, cfg *config.Config, sel string) {
	prov := cfg.DisabledProviderOf(sel)
	if prov == "" {
		writeUnknownModelError(w)
		return
	}
	msg := "model " + strings.TrimSpace(sel) + " belongs to provider " + prov +
		", which is switched off in the configuration (providers[].enable: false); " +
		"set providers[].enable: true for " + prov + " to use it"
	b, _ := json.Marshal(struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
			Param   string `json:"param"`
		} `json:"error"`
	}{
		Error: struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
			Param   string `json:"param"`
		}{Message: msg, Type: "invalid_request_error", Code: "provider_disabled", Param: "model"},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write(append(b, '\n'))
}
