package channel

import (
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestSessionSwitchWhileSchedulingSend(t *testing.T) {
	c := &switchingConversation{current: "first"}
	platform := &fakePlatform{}
	r := runnerForTest(t, platform, c, func(extensions.Host) LongService { return nil })
	r.sender.clock.now = func() time.Time { c.current = "second"; return time.Now() }
	result, err := r.Publish(t.Context(), stepDelivery().Peer, Answer{SessionID: "first", Text: "old"})
	if err != nil || result.Failed || platform.count(OpSend) != 0 {
		t.Fatalf("stale dispatch: %+v, %v, %+v", result, err, platform.calls)
	}
}
