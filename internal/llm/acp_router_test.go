package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
)

type routerTestExtension struct {
	interactive bool
	run         func(context.Context, *ACPExtHost) any
}

func (routerTestExtension) Handles(method string) bool { return method == "test/echo" }
func (e routerTestExtension) Interactive(string) bool  { return e.interactive }
func (e routerTestExtension) Handle(ctx context.Context, _ string, _ json.RawMessage, host *ACPExtHost) (any, error) {
	if e.run != nil {
		return e.run(ctx, host), nil
	}
	if host == nil {
		return "unbound", nil
	}
	return host.SessionID, nil
}

func TestACPRouterRefusesAmbiguousToolOwner(t *testing.T) {
	p, first := routerProcess()
	p.extensions = []ACPClientExtension{routerTestExtension{}}
	second := newACPSink()
	p.attach("other", second)
	const tool = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"tool"}}}`
	const request = `{"jsonrpc":"2.0","id":"echo","method":"test/echo","params":{"toolCallId":"tool"}}`
	readAll(t, &acpRouter{r: strings.NewReader(tool + "\n" + strings.Replace(tool, `"s"`, `"other"`, 1) + "\n" + request + "\n"), p: p})
	for _, sink := range []*acpSink{first, second} {
		events := sink.drain()
		if len(events) != 1 || events[0].update == nil {
			t.Errorf("ambiguous request reached a prompt: %+v", events)
		}
	}
}

func TestACPRouterKeepsReplyIdentity(t *testing.T) {
	for _, tc := range []struct{ method, params string }{
		{"test/echo", `{"sessionId":"s"}`},
		{"session/request_permission", `{"sessionId":"s","toolCall":{"toolCallId":"tool"}}`},
	} {
		t.Run(tc.method, func(t *testing.T) {
			p, sink := routerProcess()
			p.extensions = []ACPClientExtension{routerTestExtension{}}
			suffix := `,"method":"` + tc.method + `","params":` + tc.params + "}\n"
			input := `{"jsonrpc":"2.0","id":7` + suffix + `{"jsonrpc":"2.0","id":"7"` + suffix
			wire := bufio.NewScanner(&acpRouter{r: strings.NewReader(input), p: p})
			var requests []string
			for wire.Scan() {
				requests = append(requests, wire.Text())
			}
			if err := wire.Err(); err != nil {
				t.Fatal(err)
			}
			if len(requests) != 2 {
				t.Fatalf("got %d requests", len(requests))
			}
			events := sink.drain()
			if len(events) != 2 {
				t.Fatalf("got %d events", len(events))
			}
			// Give both routes distinct replies even though the requests' params match.
			for i, ev := range events {
				label := []string{"first", "second"}[i]
				if ev.ext != nil {
					ev.ext.reply <- acpExtReply{result: label}
				} else {
					answer(ev.reply, acpPermissionOutcome{Outcome: "selected", OptionID: label})
				}
			}
			output := make(chan []byte, 2)
			secondDone := make(chan struct{})
			r, w := io.Pipe()
			t.Cleanup(func() { _ = w.Close() })
			conn := acpsdk.NewConnection(p.handle, acpRouterTestWriter(func(b []byte) {
				output <- append([]byte(nil), b...)
				select {
				case <-secondDone:
				default:
					close(secondDone)
				}
			}), r)
			if _, err := io.WriteString(w, requests[1]+"\n"); err != nil {
				t.Fatal(err)
			}
			waitRouterTest(t, secondDone)
			if _, err := io.WriteString(w, requests[0]+"\n"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []struct{ id, label string }{{`"7"`, "second"}, {`7`, "first"}} {
				select {
				case line := <-output:
					var m struct{ ID, Result json.RawMessage }
					if err := json.Unmarshal(line, &m); err != nil {
						t.Fatal(err)
					}
					if string(m.ID) != want.id || !strings.Contains(string(m.Result), `"`+want.label+`"`) {
						t.Errorf("reply %s, want id %s with %q", line, want.id, want.label)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("SDK did not reply")
				}
			}
			_ = w.Close()
			waitRouterTest(t, conn.Done())
		})
	}
}

type acpRouterTestWriter func([]byte)

func (w acpRouterTestWriter) Write(b []byte) (int, error) { w(b); return len(b), nil }

func waitRouterTest(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for router")
	}
}

func TestACPExtPausesStallDetectionOnlyForInteractiveWork(t *testing.T) {
	for _, tc := range []struct {
		name        string
		interactive bool
	}{{"background", false}, {"interactive", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			a := newACPExtCalls(ctx, &ACPExtHost{})
			a.handle(&acpExtCall{ext: routerTestExtension{interactive: tc.interactive, run: func(ctx context.Context, _ *ACPExtHost) any {
				close(started)
				<-ctx.Done()
				return nil
			}}, method: "test/echo", reply: make(chan acpExtReply, 1)})
			waitRouterTest(t, started)
			if got := a.waitingOnPerson(); got != tc.interactive {
				t.Errorf("waiting on person = %v, want %v", got, tc.interactive)
			}
		})
	}
}
