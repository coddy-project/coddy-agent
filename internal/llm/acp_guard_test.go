package llm

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

func TestACPGuardPrecedesAutomaticApproval(t *testing.T) {
	for _, decision := range []string{"deny", "ask"} {
		t.Run(decision, func(t *testing.T) {
			in, _ := acpRow(t, acptest.Script{Turns: []acptest.Turn{permissionTurn("edit")}})
			in.ACP.Permissions = config.ACPPermissionsAllow
			var guarded, forced atomic.Bool
			var asks atomic.Int32
			ctx := conversation(t, "s1", func(c *Conversation) {
				c.GuardPermission = func(_ context.Context, req PermissionRequest) (PermissionGuard, error) {
					guarded.Store(req.Kind == "edit")
					return PermissionGuard{Decision: decision, Reason: "local policy"}, nil
				}
				c.AskPermission = func(_ context.Context, req PermissionRequest) (PermissionAnswer, error) {
					asks.Add(1)
					forced.Store(req.Forced)
					return PermissionAnswer{OptionID: "reject"}, nil
				}
			})
			resp, err := newACPTestProvider(t, in).Stream(ctx, sys(u("edit")), nil, nil)
			var wantAsks int32
			if decision == "ask" {
				wantAsks = 1
			}
			if asks.Load() != wantAsks {
				t.Errorf("prompt calls = %d, want %d", asks.Load(), wantAsks)
			}
			if err != nil || !guarded.Load() || forced.Load() != (decision == "ask") || resp.Content != "permission: no" {
				t.Fatalf("guarded=%v forced=%v response=%+v err=%v", guarded.Load(), forced.Load(), resp, err)
			}
		})
	}
}

func TestACPCancelDuringGuardDoesNotApprove(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := newACPProvider(ProviderInput{ACP: &config.ACPProviderConfig{Permissions: config.ACPPermissionsAllow}})
	conv := &Conversation{GuardPermission: func(context.Context, PermissionRequest) (PermissionGuard, error) {
		cancel()
		return PermissionGuard{}, nil
	}}
	got := p.decidePermission(ctx, conv, acpPermissionRequest{Options: []acpPermissionOption{{OptionID: "yes", Kind: "allow_once"}}})
	if got.Outcome != "cancelled" {
		t.Fatalf("cancelled guard returned %+v", got)
	}
}

func TestACPGuardAllowUnderAskPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		every        bool
		asks         int32
		want         string
	}{
		{"allow", config.ACPPermissionsAsk, false, 0, "permission: yes"},
		{"ask every time", config.ACPPermissionsAsk, true, 1, "permission: no"},
		{"hard deny", config.ACPPermissionsDeny, false, 0, "permission: no"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, _ := acpRow(t, acptest.Script{Turns: []acptest.Turn{permissionTurn("execute")}})
			in.ACP.Permissions = tc.policy
			var asks atomic.Int32
			ctx := conversation(t, "s1", func(c *Conversation) {
				c.AskEveryTime = tc.every
				c.GuardPermission = func(context.Context, PermissionRequest) (PermissionGuard, error) {
					return PermissionGuard{Decision: "allow"}, nil
				}
				c.AskPermission = func(context.Context, PermissionRequest) (PermissionAnswer, error) {
					asks.Add(1)
					return PermissionAnswer{OptionID: "reject"}, nil
				}
			})
			resp, err := newACPTestProvider(t, in).Stream(ctx, sys(u("execute")), nil, nil)
			if err != nil || resp.Content != tc.want || asks.Load() != tc.asks {
				t.Fatalf("asks=%d response=%+v err=%v", asks.Load(), resp, err)
			}
		})
	}
}
