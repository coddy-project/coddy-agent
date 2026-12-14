package messenger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
