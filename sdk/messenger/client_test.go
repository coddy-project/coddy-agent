package messenger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

type adminHost struct{}

func (adminHost) Call(_ context.Context, req HostRequest) (json.RawMessage, error) {
	var target Channel
	if req.Operation != "channel.admins" || json.Unmarshal(req.Data, &target) != nil || target.Name != "chat/team" {
		return nil, fmt.Errorf("missing channel for broker: %+v", req)
	}
	return json.RawMessage(`{"admins":["alice"]}`), nil
}

func TestAdminsRoutesToCurrentChannel(t *testing.T) {
	admins, err := NewClient(adminHost{}, Channel{Name: "chat/team"}).Admins(t.Context())
	if err != nil || len(admins) != 1 || admins[0] != "alice" {
		t.Fatalf("admins=%v err=%v", admins, err)
	}
}

func TestOnlyTransientFailuresRetry(t *testing.T) {
	for _, tc := range []struct {
		err   error
		retry bool
	}{
		{errors.New("method not implemented"), false},
		{fmt.Errorf("send: %w", &Failure{Code: "busy", Transient: true}), true},
		{&Failure{Code: "rejected"}, false},
	} {
		var reply struct {
			Error Failure `json:"error"`
		}
		if err := json.Unmarshal(fail(tc.err), &reply); err != nil || reply.Error.Transient != tc.retry {
			t.Errorf("%v: %+v, %v", tc.err, reply, err)
		}
	}
}

func TestHostTransportFailureRetries(t *testing.T) {
	ConfigureHostCall(func(_, _ uint32) uint64 {
		return pack(mustJSON(HostResponse{Error: &HostError{Code: "network_error", Message: "timeout"}}))
	})
	t.Cleanup(func() { ConfigureHostCall(nil) })
	_, err := (abiHost{}).Call(t.Context(), HostRequest{Operation: "net.fetch"})
	var failure *Failure
	if !errors.As(err, &failure) || !failure.Transient {
		t.Fatalf("got %v", err)
	}
}

type admissionHost string

func (h admissionHost) Call(_ context.Context, req HostRequest) (json.RawMessage, error) {
	var target CommandRequest
	if req.Operation != "channel.admitted" || json.Unmarshal(req.Data, &target) != nil || target.Channel != "chat/team" || target.Peer.UserID != "alice" {
		return nil, fmt.Errorf("unexpected request %+v", req)
	}
	return json.RawMessage(h), nil
}

func TestAdmittedRequiresExplicitDecision(t *testing.T) {
	for _, tc := range []struct {
		body            string
		allowed, failed bool
	}{
		{`{"admitted":true}`, true, false}, {`{"admitted":false}`, false, false}, {`{}`, false, true},
	} {
		allowed, err := NewClient(admissionHost(tc.body), Channel{Name: "chat/team"}).Admitted(t.Context(), Peer{UserID: "alice"})
		if allowed != tc.allowed || (err != nil) != tc.failed {
			t.Fatalf("%s: %v %v", tc.body, allowed, err)
		}
	}
}

type historyHost struct{}

func (historyHost) Call(_ context.Context, req HostRequest) (json.RawMessage, error) {
	var r CommandRequest
	if req.Operation != "channel.command" || json.Unmarshal(req.Data, &r) != nil || r.Message.Name != "history" || r.Message.Arguments != "sess_a 0" {
		return nil, fmt.Errorf("bad history request: %+v", req)
	}
	return json.RawMessage(`{"ok":true,"kind":"answer","session_id":"sess_a","history":{"title":"Trip","total":22,"pages":3,"text":"User: hello","has_more":true}}`), nil
}

func TestHistoryCommand(t *testing.T) {
	client := NewClient(historyHost{}, Channel{Name: "chat/team"})
	result, err := client.Command(t.Context(), CommandRequest{Message: CommandMessage{Name: "history", Key: "read", Arguments: "sess_a 0"}})
	h := result.History
	if err != nil || h == nil || h.Page != 0 || h.Pages != 3 || !h.HasMore || h.Title != "Trip" || h.Total != 22 || h.Text != "User: hello" {
		t.Fatalf("history %+v %v", h, err)
	}
}

func TestCommandPaginationJSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  any
		input  string
		output string
	}{
		{"paged message", &CommandMessage{}, `{"key":"next","name":"resume","page":2,"page_size":10}`, ""},
		{"first page message", &CommandMessage{}, `{"key":"first","name":"resume","page":0,"page_size":10}`, `{"key":"first","name":"resume","page_size":10}`},
		{"legacy message", &CommandMessage{}, `{"key":"legacy","name":"resume","arguments":"sess_a"}`, ""},
		{"paged result", &CommandResult{}, `{"ok":true,"kind":"options","page":2,"pages":3,"total":24}`, ""},
		{"first page result", &CommandResult{}, `{"ok":true,"kind":"options","page":0,"pages":3,"total":24}`, `{"ok":true,"kind":"options","pages":3,"total":24}`},
		{"legacy result", &CommandResult{}, `{"ok":true,"kind":"answer"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(tc.input), tc.value); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.output
			if want == "" {
				want = tc.input
			}
			var gotFields, wantFields map[string]any
			if err := json.Unmarshal(encoded, &gotFields); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(want), &wantFields); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotFields, wantFields) {
				t.Errorf("got %s, want %s", encoded, want)
			}
		})
	}
}
