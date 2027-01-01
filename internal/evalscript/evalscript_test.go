package evalscript

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestComputerAPI(t *testing.T) {
	if computerAPI == "" {
		t.Skip("built without computeruse")
	}
	const script = `
const app = computer.window("Notes");
await app.move(12, 14);
await app.click();
await app.type("Привет");
await app.press("ctrl+a");
await app.drag(1,2,3,4);
return await app.region(10,20,30,40).screenshot();`
	var actions []string
	result, err := RunWithLimits(t.Context(), script, func(_ context.Context, req Request) (json.RawMessage, error) {
		var args struct {
			Action, Window, Text string
			X, Y                 int
		}
		if req.Name != "computer_use" || json.Unmarshal(req.Args, &args) != nil || args.Window != "Notes" {
			return nil, errors.New("lost target")
		}
		if args.Action == "click" && (args.X != 12 || args.Y != 14) || args.Action == "type" && args.Text != "Привет" {
			return nil, errors.New("incorrect arguments")
		}
		actions = append(actions, args.Action)
		return json.Marshal(string(req.Args))
	}, Limits{ComputerUse: true})
	if err != nil || strings.Join(actions, ",") != "move,click,type,key,drag,screenshot" || !strings.Contains(string(result), `"width":30`) {
		t.Fatalf("%v %s: %v", actions, result, err)
	}
}

func TestComputerAPIHiddenUnlessEnabled(t *testing.T) {
	result, err := RunWithLimits(t.Context(), `return typeof computer`, func(context.Context, Request) (json.RawMessage, error) {
		t.Fatal("unexpected host call")
		return nil, nil
	}, Limits{})
	if err != nil || string(result) != `"undefined"` {
		t.Fatalf("computer API without opt-in: %s, %v", result, err)
	}
}

func TestRunCallsTool(t *testing.T) {
	got, err := Run(context.Background(), `const x = await tools.call('srv__tool', {n: 2}); return {value: x.n + 1};`, func(_ context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		if name != "srv__tool" || string(args) != `{"n":2}` {
			t.Errorf("unexpected call %s %s", name, args)
		}
		return args, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"value":3}` {
		t.Fatalf("got %s", got)
	}
}

func TestParallelAndErrors(t *testing.T) {
	var running, peak atomic.Int32
	got, err := Run(context.Background(), `
 const items = Array.from({length: 520}, (_, i) => i);
 const values = await parallelMap(items, 12, async item => {
   if (item === 7) { try { await tools.call('bad', {}); } catch (e) { return 7; } }
   const first = await tools.call('step', {n:item});
   return (await tools.call('step', first)).n;
 });
 return {length: values.length, last: values[519], caught: values[7]};`, func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if name == "bad" {
			return nil, errors.New("bad call")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
		return args, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"length":520,"last":519,"caught":7}` {
		t.Fatalf("got %s", got)
	}
	if peak.Load() < 2 || peak.Load() > 12 {
		t.Fatalf("peak %d", peak.Load())
	}
}

func TestCancellationDrainsCalls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var active atomic.Int32
	_, err := Run(ctx, `await parallelMap([1,2,3],3, async x => tools.call('wait',{x})); return 1`, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		active.Add(1)
		defer active.Add(-1)
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if active.Load() != 0 {
		t.Fatal("callbacks not drained")
	}
}

func TestSandboxAndLimits(t *testing.T) {
	cb := func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`null`), nil
	}
	t.Run("isolated", func(t *testing.T) {
		got, err := Run(context.Background(), `return {env: typeof process, require: typeof require, fetch: typeof fetch};`, cb)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != `{"env":"undefined","require":"undefined","fetch":"undefined"}` {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("infinite loop", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := Run(ctx, `while(true) {}`, cb)
		if err == nil {
			t.Fatal("expected interruption")
		}
	})
	t.Run("syntax", func(t *testing.T) {
		_, err := Run(context.Background(), `return (`, cb)
		if err == nil {
			t.Fatal("expected syntax error")
		}
	})
}

func TestIntermediateJSONAndLimits(t *testing.T) {
	payload := `{"__proto__":{"polluted":true},"data":"` + strings.Repeat("x", 256<<10) + `"}`
	got, err := RunWithLimits(context.Background(), `const x = await tools.call('large', {}); return {own: Object.prototype.hasOwnProperty.call(x, '__proto__'), polluted: x.__proto__.polluted, length: x.data.length};`, func(context.Context, Request) (json.RawMessage, error) {
		return json.RawMessage(payload), nil
	}, Limits{Timeout: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"own":true,"polluted":true,"length":262144}` {
		t.Fatalf("got %s", got)
	}
	_, err = RunWithLimits(context.Background(), `return 1`, func(context.Context, Request) (json.RawMessage, error) { return nil, nil }, Limits{Timeout: time.Hour + time.Second})
	if err == nil {
		t.Fatal("expected timeout limit error")
	}
}

func TestThrownEmptyString(t *testing.T) {
	_, err := Run(context.Background(), `throw ''`, func(context.Context, string, json.RawMessage) (json.RawMessage, error) { return nil, nil })
	if err == nil {
		t.Fatal("expected script error")
	}
}

func TestScriptBoundaries(t *testing.T) {
	cb := func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`null`), nil
	}
	before := time.Now().UnixMilli()
	got, err := Run(t.Context(), `return Date.now()`, cb)
	var stamp int64
	if err != nil || json.Unmarshal(got, &stamp) != nil || stamp < before || stamp > time.Now().UnixMilli() {
		t.Errorf("invalid wall clock: %s (%v)", got, err)
	}
	if _, err := Run(t.Context(), `tools.call('mutate',{}); return 'done';`, cb); err == nil {
		t.Error("reported success despite an unawaited call")
	}
	if _, err := Run(t.Context(), `throw 'x'.repeat(100000)`, cb); err == nil || len(err.Error()) > maxValue {
		t.Error("unbounded error returned")
	}
}

func TestExternalTimeoutUsesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deadlineSeen := make(chan bool, 1)
	workerDone := make(chan error, 1)
	result := make(chan error, 1)
	go func() {
		_, err := RunWithLimits(ctx, `return await tools.call("wait", {});`, func(ctx context.Context, _ Request) (json.RawMessage, error) {
			_, hasDeadline := ctx.Deadline()
			deadlineSeen <- hasDeadline
			<-ctx.Done()
			workerDone <- ctx.Err()
			return nil, ctx.Err()
		}, Limits{Timeout: 2 * time.Second, ExternalTimeout: true})
		result <- err
	}()
	select {
	case hasDeadline := <-deadlineSeen:
		if hasDeadline {
			t.Error("external timeout installed an internal deadline")
		}
	case err := <-result:
		t.Fatalf("script ended before starting its worker: %v", err)
	case <-time.After(45 * time.Second):
		t.Fatal("script did not start its worker")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("script error = %v; want context.Canceled", err)
		}
		select {
		case err := <-workerDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("worker error = %v; want context.Canceled", err)
			}
		default:
			t.Fatal("script returned before its worker stopped")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("script did not stop after cancellation")
	}
}

func TestRunWithLimitsDefaultTimeout(t *testing.T) {
	start := time.Now()
	_, err := RunWithLimits(t.Context(), `return await tools.call("deadline", {});`, func(ctx context.Context, _ Request) (json.RawMessage, error) {
		deadline, ok := ctx.Deadline()
		if !ok || deadline.Before(start.Add(defaultDuration)) || deadline.After(time.Now().Add(defaultDuration)) {
			return nil, errors.New("expected the default timeout deadline")
		}
		return json.RawMessage(`null`), nil
	}, Limits{})
	if err != nil {
		t.Fatal(err)
	}
}
