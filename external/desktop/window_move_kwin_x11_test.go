//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

func TestKWinMoveRequestNamesPhysicalButton(t *testing.T) {
	p := xproto.QueryPointerReply{RootX: -23, RootY: 62, Mask: xproto.KeyButMaskButton1, SameScreen: true}
	if got := kwinMoveRequest(&p, kwinMoveWindow); got != [5]uint32{0xffffffe9, 62, 8, 1, 1} {
		t.Fatalf("move request = %#v", got)
	}
}

func TestKWinMoveRelayAddressesFrameAndFinishesWithRelease(t *testing.T) {
	const root, frame = 1, 2
	p := xproto.QueryPointerReply{RootX: 2199, RootY: 500, Mask: xproto.KeyButMaskShift | xproto.KeyButMaskButton1, SameScreen: true}
	mask, data := kwinMoveEvent(root, frame, &p, &xproto.QueryPointerReply{})
	motion := xproto.MotionNotifyEventNew([]byte(data)).(xproto.MotionNotifyEvent)
	if mask != xproto.EventMaskPointerMotion || motion.Root != root || motion.Event != frame || motion.RootX != p.RootX || motion.RootY != p.RootY || motion.State != p.Mask || !motion.SameScreen {
		t.Fatalf("bad move event: mask=%#x, %+v", mask, motion)
	}
	p.Mask = xproto.KeyButMaskShift | xproto.KeyButMaskButton3
	mask, data = kwinMoveEvent(root, frame, &p, &p)
	release := xproto.ButtonReleaseEventNew([]byte(data)).(xproto.ButtonReleaseEvent)
	if mask != xproto.EventMaskButtonRelease || release.Root != root || release.Event != frame || release.Detail != 1 || release.RootX != p.RootX || release.RootY != p.RootY || release.State != xproto.KeyButMaskShift|xproto.KeyButMaskButton1 || !release.SameScreen {
		t.Fatalf("bad release event: mask=%#x, %+v", mask, release)
	}
}

func TestKWinMoveRelaySkipsStationaryAndOtherScreenMotion(t *testing.T) {
	last := xproto.QueryPointerReply{RootX: 100, RootY: 200, Mask: xproto.KeyButMaskButton1, SameScreen: true}
	if mask, _ := kwinMoveEvent(1, 2, &last, &last); mask != 0 {
		t.Fatalf("stationary pointer sent event mask %#x", mask)
	}
	p := last
	p.RootX, p.SameScreen = 20, false
	if mask, _ := kwinMoveEvent(1, 2, &p, &last); mask != 0 {
		t.Fatalf("other screen sent motion event mask %#x", mask)
	}
	p.Mask = 0
	if mask, _ := kwinMoveEvent(1, 2, &p, &last); mask != xproto.EventMaskButtonRelease {
		t.Fatalf("release on another screen sent event mask %#x", mask)
	}
}

func TestKWinResizeDirections(t *testing.T) {
	for code, edge := range []string{"nw", "n", "ne", "e", "se", "s", "sw", "w"} {
		if got, ok := kwinResizeDirection(edge); !ok || int(got) != code {
			t.Errorf("edge %q: got %d, %t", edge, got, ok)
		}
	}
	for _, invalid := range []string{"", "move", "wn", "nwe"} {
		if _, ok := kwinResizeDirection(invalid); ok {
			t.Errorf("accepted edge %q", invalid)
		}
	}
}

func TestKWinResizeStopsAtTheWindowMinimum(t *testing.T) {
	for _, tc := range []struct {
		edge               string
		x, y, wantX, wantY int16
	}{
		{"se", -570, -440, -480, -400},
		{"nw", 670, 500, 480, 400},
		{"w", 670, 0, 480, 0},
		{"s", 0, 300, 0, 300},
	} {
		r := kwinResize{edge: tc.edge, start: windowRect{W: 800, H: 600}, grabX: -115, grabY: 210}
		p := xproto.QueryPointerReply{RootX: -115 + tc.x, RootY: 210 + tc.y}
		r.limit(&p)
		if p.RootX != -115+tc.wantX || p.RootY != 210+tc.wantY {
			t.Errorf("%s: constrained point %d,%d, want %d,%d", tc.edge, p.RootX, p.RootY, -115+tc.wantX, 210+tc.wantY)
		}
	}
}

func TestKWinResizeFreezesTheReleaseWhileWaitingForTheFrame(t *testing.T) {
	r := kwinResize{edge: "e", start: windowRect{W: 800, H: 600}, grabX: 775, grabY: 210}
	start := xproto.QueryPointerReply{RootX: 775, RootY: 210, Mask: xproto.KeyButMaskButton1, SameScreen: true}
	up := xproto.QueryPointerReply{RootX: 890, RootY: 210, SameScreen: true}
	motion := r.sample(nil, &up, &start)
	if motion == nil || motion.Mask&xproto.KeyButMaskButton1 == 0 || motion.RootX != 890 {
		t.Fatalf("the last motion before release was lost: %+v", motion)
	}
	// No more retries once the bounded wait has expired. Later motion is
	// outside the drag, as is the next button press.
	r.deadline = time.Time{}
	for _, mask := range []uint16{0, xproto.KeyButMaskButton1} {
		later := xproto.QueryPointerReply{RootX: 1200, RootY: 540, SameScreen: true, Mask: mask}
		if got := r.sample(nil, &later, motion); got == nil || got.RootX != 890 || got.RootY != 210 || got.Mask != 0 {
			t.Fatalf("release followed the pointer: %+v", got)
		}
	}
}
