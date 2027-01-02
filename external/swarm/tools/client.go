//go:build swarm

package swarmtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

const replyLimit = 1 << 20

var errOversized = errors.New("oversized relay reply")

type relay struct {
	local       http.Handler
	peer        *swarm.Client
	base, token string
	agent       bool
}

func (c clients) connect(ctx context.Context, name string) (relay, error) {
	if name == "" {
		if h := swarm.Dispatcher(); c.local && h != nil {
			return relay{local: h}, nil
		}
		return relay{}, errors.New("no running local relay; specify a configured relay by name")
	}
	for _, remote := range c.remotes {
		if remote.Name != name {
			continue
		}
		base, err := remote.ManagedURL()
		if err != nil {
			return relay{}, errors.New("relay requires HTTPS or a literal loopback address")
		}
		token, err := remote.EffectiveToken()
		if err != nil || token == "" {
			return relay{}, errors.New("relay client credential unavailable")
		}
		r := relay{base: strings.TrimRight(base.String(), "/"), token: token}
		var info struct{ Swarm, Agent bool }
		if err := r.request(ctx, "/swarm/info", nil, "", &info); err != nil {
			return relay{}, fmt.Errorf("relay discovery: %w", err)
		}
		if !info.Swarm {
			return relay{}, errors.New("configured remote is not a swarm relay")
		}
		r.agent = info.Agent
		return r, nil
	}
	return relay{}, errors.New("unknown relay: use a name from httpserver.remotes with a client token")
}

// request has only two kinds of caller: discovery reads and agent turns. A
// redirect must not turn a trusted address into a different task destination.
func (r relay) request(ctx context.Context, path string, body []byte, sessionID string, out any) error {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid relay request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if !strings.HasSuffix(path, swarm.EvalPath) {
			req.Header.Set(swarm.DispatchDepthHeader, strconv.Itoa(swarm.DispatchDepth(ctx)+1))
		}
		if sessionID != "" {
			req.Header.Set("X-Coddy-Session-ID", sessionID)
		}
	}
	var reply boundedReply
	if r.local != nil {
		if err := reply.serve(r.local, req); err != nil {
			return err
		}
		if reply.status == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
	} else {
		req.Header.Set("Authorization", "Bearer "+r.token)
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("could not reach relay")
		}
		defer func() { _ = res.Body.Close() }()
		reply.status = res.StatusCode
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("relay returned HTTP %d", res.StatusCode)
		}
		if _, err := io.Copy(&reply, res.Body); err != nil {
			if errors.Is(err, errOversized) {
				return errOversized
			}
			return errors.New("could not read relay reply")
		}
	}
	if reply.status != http.StatusOK {
		return fmt.Errorf("relay returned HTTP %d", reply.status)
	}
	if json.Unmarshal(reply.buf.Bytes(), out) != nil {
		return errors.New("invalid relay reply")
	}
	return nil
}

// Cap in-process mount replies too: a worker controls the response size.
type boundedReply struct {
	header http.Header
	status int
	buf    bytes.Buffer
	cancel context.CancelFunc
	err    error
}

func (w *boundedReply) serve(handler http.Handler, req *http.Request) (err error) {
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	w.cancel = cancel
	w.header = make(http.Header)
	// We call ReverseProxy outside net/http's handler goroutine. A copy
	// failure aborts just this response, even if a partial body parses.
	defer func() {
		if v := recover(); v != nil {
			if v != http.ErrAbortHandler {
				panic(v)
			}
			err = w.err
			if err == nil {
				err = errors.New("relay response interrupted")
			}
		}
	}()
	handler.ServeHTTP(w, req.WithContext(ctx))
	return w.err
}

func (w *boundedReply) Header() http.Header  { return w.header }
func (w *boundedReply) WriteHeader(code int) { w.status = code }
func (w *boundedReply) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.buf.Write(p[:min(len(p), replyLimit-w.buf.Len())])
	if n < len(p) {
		w.err = errOversized
		if w.cancel != nil {
			w.cancel()
		}
		return n, w.err
	}
	return n, err
}
