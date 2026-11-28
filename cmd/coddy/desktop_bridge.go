//go:build desktop && http && ui

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/desktop"
	"github.com/EvilFreelancer/coddy-agent/external/httpserver"
	"github.com/EvilFreelancer/coddy-agent/internal/httpx"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
)

// serveAttachedDesktop serves only the local browser bridge. It has no
// Runtime, Supervisor or config watcher, so closing the window cannot stop the
// service or any of its background subsystems.
func serveAttachedDesktop(client *localipc.Client, noAuth bool, window *desktop.WindowHandle) func(context.Context, string) error {
	return func(ctx context.Context, addr string) error {
		upstream := client.ProxyHandler()
		withMode := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/coddy-local-ipc/") {
				http.NotFound(w, r)
				return
			}
			// A browser cannot select the private mode itself, least of all when
			// the operator explicitly asked for --auth.
			r.Header.Del(httpserver.DesktopNoAuthHeader)
			if noAuth {
				r.Header.Set(httpserver.DesktopNoAuthHeader, "1")
			}
			upstream.ServeHTTP(w, r)
		})
		srv := httpx.NewServer(addr, httpserver.DesktopBridgeHandler(withMode, window))
		errs := make(chan error, 1)
		go func() { errs <- srv.ListenAndServe() }()
		select {
		case err := <-errs:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := srv.Shutdown(shutdownCtx)
			if errors.Is(err, context.DeadlineExceeded) {
				// A streaming response belongs to the window, not the service.
				// Once the window is gone the bridge closes it explicitly.
				_ = srv.Close()
				return nil
			}
			return err
		}
	}
}
