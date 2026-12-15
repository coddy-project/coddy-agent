package messenger

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

func TestABIHostReleasesPinsDuringConcurrentCalls(t *testing.T) {
	ConfigureHostCall(func(ptr, size uint32) uint64 {
		pinsMu.Lock()
		data := append([]byte(nil), pins[ptr][:size]...)
		pinsMu.Unlock()
		var request HostRequest
		if err := json.Unmarshal(data, &request); err != nil {
			t.Error(err)
		}
		return pack(mustJSON(HostResponse{Data: json.RawMessage(`{"ok":true}`)}))
	})
	t.Cleanup(func() { ConfigureHostCall(nil) })
	var group sync.WaitGroup
	for range 32 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := (abiHost{}).Call(context.Background(), HostRequest{Operation: "test"}); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	pinsMu.Lock()
	remaining := len(pins)
	pinsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("%d pins retained", remaining)
	}
}
