// Package evalscript runs bounded JavaScript programs that call host tools.
package evalscript

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	quickjs "github.com/aperturerobotics/go-quickjs-wasi-reactor/wazero-quickjs"
	"github.com/tetratelabs/wazero"
)

const (
	maxCode             = 64 << 10
	maxValue            = 64 << 10
	maxIntermediate     = 2 << 20
	maxOutstandingBytes = 8 << 20
	maxQueue            = 128
	maxWorkers          = 32
	maxCalls            = 10000
	maxOutput           = 20 << 20
	defaultDuration     = time.Minute
	maxDuration         = time.Hour
)

var compilationCache = wazero.NewCompilationCache()

// Limits controls the maximum script duration. Timeout defaults to one minute
// and cannot exceed one hour unless ExternalTimeout delegates it to the caller.
type Limits struct {
	Timeout     time.Duration
	ComputerUse bool
	// ExternalTimeout ignores Timeout and uses the caller's context to end the
	// script, for example when a background task pool owns the timer.
	ExternalTimeout bool
}

// Request identifies the operation independently of the server's tool names.
type Request struct {
	Resource  bool            `json:"resource"`
	WithLinks bool            `json:"withLinks"`
	ID        int             `json:"id"`
	Name      string          `json:"name"`
	Args      json.RawMessage `json:"args"`
}

type completion struct {
	ID    int             `json:"id"`
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

type snapshot struct {
	Requests []Request       `json:"requests"`
	Done     bool            `json:"done"`
	Result   json.RawMessage `json:"result"`
	Error    string          `json:"error"`
	Failed   bool            `json:"failed"`
}

type cappedBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		b.overflow = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// Run executes code as an async function body. call must return promptly when its
// context is canceled. At most 32 callbacks run at once; outstanding calls are
// canceled and drained before Run returns.
func Run(ctx context.Context, code string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if call == nil {
		return nil, errors.New("tool callback is nil")
	}
	return RunWithLimits(ctx, code, func(ctx context.Context, req Request) (json.RawMessage, error) {
		if req.Resource || req.WithLinks {
			return nil, errors.New("MCP resources require an agent turn")
		}
		return call(ctx, req.Name, req.Args)
	}, Limits{})
}

// ValidateSource also guards callers that retain the source before execution.
func ValidateSource(code string) error {
	if len(code) > maxCode {
		return errors.New("script exceeds size limit")
	}
	return nil
}

// RunWithLimits runs a script with the specified time limit.
func RunWithLimits(ctx context.Context, code string, call func(context.Context, Request) (json.RawMessage, error), limits Limits) (result json.RawMessage, err error) {
	if err := ValidateSource(code); err != nil {
		return nil, err
	}
	if call == nil {
		return nil, errors.New("tool callback is nil")
	}
	var cancel context.CancelFunc
	if limits.ExternalTimeout {
		ctx, cancel = context.WithCancel(ctx)
	} else {
		timeout := limits.Timeout
		if timeout == 0 {
			timeout = defaultDuration
		}
		if timeout < 0 || timeout > maxDuration {
			return nil, errors.New("timeout must be between zero and one hour")
		}
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCompilationCache(compilationCache).WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	defer func() { err = errors.Join(err, r.Close(context.Background())) }()
	var out cappedBuffer
	q, err := quickjs.NewQuickJS(ctx, r, wazero.NewModuleConfig().WithSysWalltime().WithStdout(&out).WithStderr(io.Discard))
	if err != nil {
		return nil, fmt.Errorf("create JavaScript runtime: %w", err)
	}
	defer func() { err = errors.Join(err, q.Close(context.Background())) }()
	if err = q.Init(ctx, nil); err != nil {
		return nil, fmt.Errorf("initialize JavaScript: %w", err)
	}
	if err = q.SetInterruptBudget(ctx, 10000); err != nil {
		return nil, err
	}
	jobs := make(chan Request, maxQueue)
	results := make(chan completion)
	var wg sync.WaitGroup
	for range maxWorkers {
		wg.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				value, e := call(ctx, job)
				res := completion{ID: job.ID}
				if e != nil {
					res.Error = e.Error()
					if res.Error == "" {
						res.Error = "tool call failed"
					}
					if len(res.Error) > maxValue {
						res.Error = res.Error[:maxValue]
					}
				} else if len(value) > maxIntermediate || !json.Valid(value) {
					res.Error = "tool returned invalid or oversized JSON"
				} else {
					res.Value = value
				}
				select {
				case results <- res:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	defer func() { cancel(); close(jobs); wg.Wait() }()

	setup := bootstrap
	if limits.ComputerUse {
		setup += "\n" + computerAPI
	}
	if err = q.Eval(ctx, setup+"\n"+"__start(async function(){\n"+code+"\n});", false); err != nil {
		return nil, scriptError(ctx, err)
	}
	active, total := 0, 0
	outstanding := 0
	sizes := make(map[int]int)
	for {
		for {
			state, e := q.LoopOnce(ctx)
			if e != nil {
				return nil, scriptError(ctx, e)
			}
			if state < 0 {
				if state == quickjs.LoopError {
					return nil, errors.New("JavaScript job failed")
				}
				break
			}
		}
		out.Reset()
		out.overflow = false
		if err = q.Eval(ctx, "__snapshot()", false); err != nil {
			return nil, scriptError(ctx, err)
		}
		if out.overflow {
			return nil, errors.New("script output exceeds limit")
		}
		var snap snapshot
		if err = json.Unmarshal(bytes.TrimSpace(out.Bytes()), &snap); err != nil {
			return nil, fmt.Errorf("decode script state: %w", err)
		}
		if snap.Done {
			if snap.Failed {
				if len(snap.Error) > maxValue-len("script: ") {
					return nil, errors.New("script error exceeds output limit")
				}
				return nil, fmt.Errorf("script: %s", snap.Error)
			}
			if active != 0 || len(snap.Requests) != 0 {
				return nil, errors.New("script returned with pending tool calls; await every call")
			}
			if len(snap.Result) > maxValue || !json.Valid(snap.Result) {
				return nil, errors.New("script returned invalid or oversized JSON")
			}
			return snap.Result, nil
		}
		if len(snap.Requests) > maxQueue || active+len(snap.Requests) > maxQueue {
			return nil, errors.New("too many pending tool calls")
		}
		for _, req := range snap.Requests {
			total++
			if total > maxCalls {
				return nil, errors.New("tool call limit exceeded")
			}
			if req.ID < 1 || len(req.Name) == 0 || len(req.Name) > 1024 || len(req.Args) > maxIntermediate || !json.Valid(req.Args) {
				return nil, errors.New("invalid tool call")
			}
			if _, exists := sizes[req.ID]; exists {
				return nil, errors.New("duplicate tool call ID")
			}
			outstanding += len(req.Name) + len(req.Args)
			if outstanding > maxOutstandingBytes {
				return nil, errors.New("outstanding tool arguments exceed limit")
			}
			sizes[req.ID] = len(req.Name) + len(req.Args)
			jobs <- req
			active++
		}
		if active == 0 {
			return nil, errors.New("script is waiting without pending tool calls")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case res := <-results:
			active--
			outstanding -= sizes[res.ID]
			delete(sizes, res.ID)
			encoded, e := json.Marshal(res)
			if e != nil {
				return nil, e
			}
			quoted, e := json.Marshal(string(encoded))
			if e != nil {
				return nil, e
			}
			if err = q.Eval(ctx, "__complete(JSON.parse("+string(quoted)+"))", false); err != nil {
				return nil, scriptError(ctx, err)
			}
		}
	}
}

func scriptError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("JavaScript: %w", err)
}

const bootstrap = `
(() => {
  const print = console.log.bind(console);
  delete globalThis.console;
  let requests = [];
  const pending = new Map();
  let next = 1;
  let done = false;
  let result = null;
  let failure = "";
  let failed = false;

  function enqueue(name, args, resource, withLinks) {
    if (pending.size >= 128) {
      return Promise.reject(new Error("too many pending tool calls"));
    }
    if (typeof name !== "string") {
      return Promise.reject(new Error("tool name must be a string"));
    }
    const encoded = JSON.stringify(args);
    if (encoded === undefined || encoded.length > 2097152) {
      return Promise.reject(new Error("invalid or oversized arguments"));
    }
    const id = next++;
    return new Promise((resolve, reject) => {
      pending.set(id, {resolve, reject});
      requests.push({id, name, resource, withLinks, args: JSON.parse(encoded)});
    });
  }

  function resource(server, method, args) {
    if (typeof server !== "string" || !server || server.includes("__")) {
      return Promise.reject(new Error("invalid MCP server name"));
    }
    return enqueue(server + "__" + method, args, true, false);
  }

  globalThis.tools = Object.freeze({
    call: (name, args) => enqueue(name, args, false, false),
    callWithLinks: (name, args) => enqueue(name, args, false, true),
    readResource: (server, uri) => resource(server, "resources/read", {uri}),
    listResources: (server, cursor) => resource(server, "resources/list", {cursor})
  });

  globalThis.parallelMap = async (items, concurrency, fn) => {
    if (!Array.isArray(items) || !Number.isInteger(concurrency) ||
        concurrency < 1 || concurrency > 128 || typeof fn !== "function") {
      throw new Error("invalid parallelMap arguments");
    }
    const values = new Array(items.length);
    let i = 0;
    await Promise.all(Array.from({length: Math.min(concurrency, items.length)}, async () => {
      for (;;) {
        const n = i++;
        if (n >= items.length) return;
        values[n] = await fn(items[n], n);
      }
    }));
    return values;
  };

  globalThis.__start = fn => {
    Promise.resolve().then(fn).then(value => {
      try {
        const encoded = JSON.stringify(value);
        if (encoded === undefined || encoded.length > 65536) {
          throw new Error("invalid or oversized return value");
        }
        result = JSON.parse(encoded);
      } catch (error) {
        failure = String(error);
        failed = true;
      }
      done = true;
    }, error => {
      failure = String(error);
      failed = true;
      done = true;
    });
  };

  globalThis.__snapshot = () => {
    const ready = requests;
    requests = [];
    print(JSON.stringify({requests: ready, done, result, error: failure, failed}));
  };

  globalThis.__complete = completion => {
    const promise = pending.get(completion.id);
    if (!promise) throw new Error("unknown tool call");
    pending.delete(completion.id);
    if (completion.error) promise.reject(new Error(completion.error));
    else promise.resolve(completion.value);
  };
})();
`
