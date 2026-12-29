package extensionviews

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	quickjs "github.com/aperturerobotics/go-quickjs-wasi-reactor/wazero-quickjs"
	"github.com/tetratelabs/wazero"
)

//go:embed bridge.js
var bridge string
var cache = wazero.NewCompilationCache()

const maxResult = 256 << 10

type output struct{ bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if len(p)+o.Len() > maxResult {
		return 0, errors.New("view output too large")
	}
	return o.Buffer.Write(p)
}

type guest struct {
	home  string
	entry extensions.Entry
	h     extensions.ViewHandler
	rt    wazero.Runtime
	vm    *quickjs.QuickJS
	out   output
	state json.RawMessage
}

func (g *guest) close() {
	if g.rt != nil {
		_ = g.rt.Close(context.Background())
		g.rt = nil
		g.vm = nil
	}
}
func (g *guest) load(ctx context.Context, pred bool) error {
	file := g.entry.Views.Entry
	init := `globalThis.__dispatch("activate", activate)`
	if pred {
		file = g.h.Entry
		init = `globalThis.__dispatch("register", registerRecommendations)`
	}
	src, err := extensions.NewStore(g.home).EnabledAsset(g.entry.ID, g.entry.SHA256, file)
	if err != nil {
		return err
	}
	g.rt = wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCompilationCache(cache).WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	g.vm, err = quickjs.NewQuickJS(ctx, g.rt, wazero.NewModuleConfig().WithStdout(&g.out))
	if err != nil {
		return err
	}
	if err = g.vm.Init(ctx, nil); err != nil {
		return err
	}
	if err = g.vm.SetInterruptBudget(ctx, 100); err != nil {
		return err
	}
	// Keep the package's top-level JS on its original startup budget.
	setup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := g.vm.Eval(setup, bridge, false); err != nil {
		return err
	}
	return g.vm.Eval(setup, string(src)+"\n;"+init, true)
}

type reply struct {
	Preview   bool            `json:"preview,omitempty"`
	Directory *string         `json:"directory,omitempty"`
	State     json.RawMessage `json:"state,omitempty"`
	View      *Node           `json:"view,omitempty"`
	Rows      []Node          `json:"rows,omitempty"`
	Show      *bool           `json:"show,omitempty"`
	Reason    string          `json:"reason,omitempty"`
}

func (g *guest) invoke(ctx context.Context, op string, p map[string]any) (reply, error) {
	var r reply
	if err := ctx.Err(); err != nil {
		return r, err
	}
	pred := op == "recommendation.test"
	timeout := 100 * time.Millisecond
	if pred {
		timeout = 50 * time.Millisecond
	}
	p["handler"] = g.h.Handler
	p["state"] = g.state
	var data []byte
	var err error
	if g.h.Kind == "js" {
		if g.vm == nil {
			// Cold compilation of the QuickJS reactor can take several seconds
			// under instrumentation. Guest callbacks keep their own short deadline.
			loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err = g.load(loadCtx, pred)
			cancel()
			if err != nil {
				g.close()
				return r, fmt.Errorf("load %s: %w", g.h.Handler, err)
			}
		}
		run, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		g.out.Reset()
		body, e := json.Marshal(p)
		if e != nil {
			return r, e
		}
		if err = g.vm.SetInterruptBudget(run, 100); err == nil {
			err = g.vm.Eval(run, fmt.Sprintf("globalThis.__dispatch(%q,JSON.parse(%s))", op, quoted(body)), false)
		}
		data = g.out.Bytes()
	} else {
		runtime, e := extensions.RuntimeForHome(g.home)
		if e != nil {
			return r, e
		}
		// The host supplies data projections. Even a backend with tool grants
		// cannot use them while drawing or deciding whether to show a card.
		if op == "view.init" || pred {
			// Allow cold module compilation outside the execution budget.
			compile, done := context.WithTimeout(ctx, 10*time.Second)
			err = runtime.PrepareView(compile, g.entry)
			done()
			if err != nil {
				return r, err
			}
		}
		// Each WASM call starts a fresh reactor. Include its WASI startup
		// in the deadline even when the compiled module is already cached.
		timeout = 500 * time.Millisecond
		if pred {
			timeout = 250 * time.Millisecond
		}
		run, cancel := context.WithTimeout(extensions.WithHostUses(ctx, nil), timeout)
		defer cancel()
		data, err = runtime.Invoke(run, g.entry, op, p, nil)
	}
	if err != nil {
		return r, fmt.Errorf("%s %s: %w", g.h.Handler, op, err)
	}
	if len(data) > maxResult || pred && len(data) > 4096 {
		return r, errors.New("oversized view result")
	}
	if pred {
		var decision struct {
			Show   *bool  `json:"show"`
			Reason string `json:"reason"`
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if !json.Valid(data) || d.Decode(&decision) != nil || decision.Show == nil || len(decision.Reason) > 80 {
			return r, errors.New("invalid predicate result")
		}
		r.Show = decision.Show
		return r, nil
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("invalid %s response: %w", op, err)
	}
	if len(r.State) > 64<<10 {
		return r, errors.New("view state too large")
	}
	if len(r.State) > 0 && op != "view.render" && op != "view.range" {
		g.state = r.State
	}
	return r, nil
}
func quoted(b []byte) []byte { q, _ := json.Marshal(string(b)); return q }
