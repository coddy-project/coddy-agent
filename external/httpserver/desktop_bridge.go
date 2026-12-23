//go:build http && ui && desktop

package httpserver

import (
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/desktop/shell"
	"github.com/EvilFreelancer/coddy-agent/external/ui"
)

// DesktopBridgeHandler keeps the shell and its UI bundle together. The
// service still owns the entry page (including ui.enable) and every API.
// The browser never talks to the service's public origin: its same-origin and opaque-origin
// checks still run against this loopback bridge, and canvas capabilities keep
// their ordinary signed paths.
func DesktopBridgeHandler(upstream http.Handler, window any) http.Handler {
	ctl, _ := window.(shell.WindowControl)
	desktop := shell.Handler(ctl)
	assets := ui.Handler()
	return DesktopOriginGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == strings.TrimSuffix(shell.Prefix, "/") {
			http.Redirect(w, r, shell.Prefix, http.StatusMovedPermanently)
			return
		}
		if strings.HasPrefix(r.URL.Path, shell.Prefix) {
			desktop.ServeHTTP(w, r)
			return
		}
		// A service started before a desktop update may have an older SPA
		// that never signals the shell before mounting a transferred chat.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			path := r.URL.Path
			if path == "/app.js" || path == "/styles.css" || path == "/events-worker.js" || strings.HasPrefix(path, "/chunks/") {
				assets.ServeHTTP(w, r)
				return
			}
		}
		upstream.ServeHTTP(w, r)
	}))
}
