package web

import "net/http"

// ReadOnly reports whether the parsed request is a bodyless GET or HEAD that
// does not write a response to disk.
func (r *HTTPRequest) ReadOnly() bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.body.kind == "" && len(r.Files) == 0 && r.OutputFile == ""
}
