//go:build cli

package cli

import (
	"encoding/base64"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/httpserver"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
)

func checkAttachedFlags(fs *flag.FlagSet) error {
	var overrides []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config", "sessions-dir":
			if strings.TrimSpace(f.Value.String()) == "" {
				return
			}
		case "scheduler":
			if f.Value.String() == "false" {
				return
			}
		case config.SkillsAutoDiscoveryFlagName, config.ProjectTrustFlagName:
		default:
			return
		}
		overrides = append(overrides, "--"+f.Name)
	})
	if len(overrides) == 0 {
		return nil
	}
	return fmt.Errorf("the local runtime owns configuration and the session store; %s requires a standalone console (stop the runtime or select another --home)", strings.Join(overrides, ", "))
}

func localRuntimeOptions(client *localipc.Client, cwd string, log *slog.Logger) *remote.Options {
	hc := client.HTTPClient()
	hc.Transport = localRuntimeTransport{next: hc.Transport, cwd: base64.RawURLEncoding.EncodeToString([]byte(cwd))}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &remote.Options{BaseURL: "http://local", HTTPClient: hc, LocalCWD: cwd, Log: log}
}

type localRuntimeTransport struct {
	next http.RoundTripper
	cwd  string
}

func (t localRuntimeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set(httpserver.DesktopNoAuthHeader, "1")
	r.Header.Set(localipc.ConsoleCWDHeader, t.cwd)
	return t.next.RoundTrip(r)
}
