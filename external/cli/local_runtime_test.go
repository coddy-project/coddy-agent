//go:build cli

package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"net/http"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/httpserver"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/remote"
)

func TestSelectLocalRuntime(t *testing.T) {
	unsafe := errors.New("unsafe runtime")
	for _, tc := range []struct {
		name                    string
		print                   bool
		remote                  *remote.Options
		connectErr              error
		called, attached, fails bool
	}{
		{name: "attach", called: true, attached: true},
		{name: "standalone", connectErr: localipc.ErrUnavailable, called: true},
		{name: "unsafe fails closed", connectErr: unsafe, called: true, fails: true},
		{name: "explicit remote", remote: &remote.Options{}, called: false},
		{name: "one shot", print: true, called: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			client := &localipc.Client{}
			got, err := selectLocalRuntime(context.Background(), "chosen-home", tc.print, tc.remote, flag.NewFlagSet("test", flag.ContinueOnError), func(_ context.Context, home string) (*localipc.Client, error) {
				called = true
				if home != "chosen-home" {
					t.Errorf("home = %q", home)
				}
				if tc.connectErr != nil {
					return nil, tc.connectErr
				}
				return client, nil
			})
			if called != tc.called || (got == client) != tc.attached || (err != nil) != tc.fails {
				t.Fatalf("called=%v client=%v err=%v", called, got, err)
			}
		})
	}
}

func TestAttachedFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		fail bool
	}{
		{nil, false}, {[]string{"--config=custom"}, true}, {[]string{"--sessions-dir=custom"}, true},
		{[]string{"--scheduler"}, true}, {[]string{"--scheduler=false"}, false},
		{[]string{"--workspace-group"}, true}, {[]string{"--workspace-group=false"}, false},
		{[]string{"--skills-auto-discovery=false"}, true}, {[]string{"--mcp-project-trust=ask"}, true},
	} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.String("config", "", "")
		fs.String("sessions-dir", "", "")
		fs.Bool("scheduler", false, "")
		fs.Bool("workspace-group", false, "")
		fs.Bool("skills-auto-discovery", true, "")
		fs.String("mcp-project-trust", "ask", "")
		if err := fs.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if err := checkAttachedFlags(fs); (err != nil) != tc.fail {
			t.Errorf("%v: %v", tc.args, err)
		}
	}
}

func TestLocalRuntimeRequest(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	owner, err := localipc.Claim(home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	headers := make(chan http.Header, 1)
	go func() {
		done <- owner.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers <- r.Header.Clone()
			w.WriteHeader(http.StatusNoContent)
		}))
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	}()
	client, err := localipc.Connect(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	opts := localRuntimeOptions(client, cwd, nil)
	resp, err := opts.HTTPClient.Get(opts.BaseURL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	got := <-headers
	if opts.LocalCWD != cwd || got.Get(localipc.ConsoleCWDHeader) != base64.RawURLEncoding.EncodeToString([]byte(cwd)) || got.Get(httpserver.DesktopNoAuthHeader) != "1" || got.Get(localipc.Header) != "" || got.Get("Authorization") != "" {
		t.Fatalf("cwd=%q headers=%v", opts.LocalCWD, got)
	}
}
