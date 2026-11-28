package localipc

import (
	"net/http"
	"net/http/httputil"
	"net/url"
)

// ConsoleCWDHeader carries a base64url launch path on authenticated console IPC.
const ConsoleCWDHeader = "X-Coddy-Local-Console-Cwd"

// ProxyHandler forwards every API route, including SSE and response bodies
// streamed in both directions, to the verified local runtime. A negative flush
// interval asks ReverseProxy to flush each write instead of holding SSE frames.
func (c *Client) ProxyHandler() http.Handler {
	target := &url.URL{Scheme: "http", Host: "local"}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.Out.Header.Del(ConsoleCWDHeader)
	}}
	proxy.Transport = c.HTTPClient().Transport
	proxy.FlushInterval = -1
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
		http.Error(w, "the Coddy service is unavailable: "+err.Error(), http.StatusBadGateway)
	}
	return proxy
}
