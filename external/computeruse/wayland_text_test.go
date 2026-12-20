//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/godbus/dbus/v5"
)

type grantedFakeWayland struct{ *fakeWayland }

func (grantedFakeWayland) keyboardSessionActive(context.Context, dbus.ObjectPath) error { return nil }

func TestWaylandUnicodeFailsClosedWithoutAccessibility(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	f := &fakeWayland{result: waylandGrant(t, 0, 1)}
	d, err := startWayland(t.Context(), grantedFakeWayland{f})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.input(t.Context(), target{}, action{Name: "type", Text: "Привет é 中文 مرحبا"}, image.Point{}, image.Point{}); err == nil || len(f.events) != 0 {
		t.Fatalf("unsafe Unicode fallback: %v, %v", f.events, err)
	}
}

func TestWaylandKeyboardPermissionRejectsWrongOrRevokedSession(t *testing.T) {
	b := &portalBus{owner: ":1.2", session: "/test/session", signals: make(chan *dbus.Signal, 1)}
	if err := b.keyboardSessionActive(t.Context(), b.session); err == nil {
		t.Fatal("accepted an ungranted session")
	}
	b.keyboardGranted = true
	if err := b.keyboardSessionActive(t.Context(), "/test/other"); err == nil {
		t.Fatal("accepted a different session")
	}
	b.signals <- &dbus.Signal{Sender: b.owner, Path: b.session, Name: portalClosed}
	if err := b.keyboardSessionActive(t.Context(), b.session); !errors.Is(err, errPortalClosed) {
		t.Fatalf("ignored revocation: %v", err)
	}
}

func TestWaylandTextInsertionCancellationAfterPermissionCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	err := guardedWaylandText(ctx, func(context.Context) error {
		checks++
		if checks == 2 {
			cancel()
		}
		return nil
	}, func(context.Context) (waylandTextTarget, error) {
		return waylandTextTarget{}, nil
	}, func(context.Context, waylandTextTarget) error {
		t.Fatal("cancelled text insertion was dispatched")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestWaylandTextInsertionRechecksTargetAndGrant(t *testing.T) {
	uncertain := errors.New("reply lost")
	for _, tc := range []struct {
		name                                                          string
		focusChanged, permissionRevoked, selectionChanged, writeFails bool
		wantWrites                                                    int
	}{
		{name: "stable", wantWrites: 1},
		{name: "focus moved", focusChanged: true},
		{name: "selection appeared", selectionChanged: true},
		{name: "revoked before write", permissionRevoked: true},
		{name: "uncertain, never retry", writeFails: true, wantWrites: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, checks, writes := 0, 0, 0
			err := guardedWaylandText(t.Context(), func(context.Context) error {
				checks++
				if tc.permissionRevoked && checks == 2 {
					return errPortalClosed
				}
				return nil
			}, func(context.Context) (waylandTextTarget, error) {
				reads++
				v := waylandTextTarget{window: xorgAccessibleRef{":1.2", "/window"}, field: xorgAccessibleRef{":1.2", "/entry"}, caret: 2}
				if reads == 2 && tc.focusChanged {
					v.window.Path = "/different-window"
				}
				if reads == 2 && tc.selectionChanged {
					return v, errors.New("selection")
				}
				return v, nil
			}, func(_ context.Context, target waylandTextTarget) error {
				writes++
				if reads != 2 || checks != 2 || target.caret != 2 {
					t.Fatalf("unexpected write: %+v, reads=%d checks=%d", target, reads, checks)
				}
				if tc.writeFails {
					return uncertain
				}
				return nil
			})
			if writes != tc.wantWrites || (err == nil) != (tc.name == "stable") || tc.writeFails && !errors.Is(err, uncertain) {
				t.Fatalf("writes=%d err=%v", writes, err)
			}
		})
	}
}
