package messenger

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type blockingAdapter struct{ started chan struct{} }

func (a *blockingAdapter) Serve(ctx context.Context, _ *Client) error {
	close(a.started)
	<-ctx.Done()
	return ctx.Err()
}

func (a *blockingAdapter) Send(context.Context, *Client, SendRequest) (SendResponse, error) {
	return SendResponse{}, nil
}

func TestCancelInterruptsDispatch(t *testing.T) {
	adapter := &blockingAdapter{started: make(chan struct{})}
	raw := []byte(`{"operation":"channel.serve"}`)
	ptr := Alloc(uint32(len(raw)))
	copy(pins[ptr], raw)
	done := make(chan uint64, 1)
	go func() { done <- Invoke(func() Adapter { return adapter }, ptr, uint32(len(raw))) }()
	<-adapter.started
	Cancel()
	packed := <-done
	data, ok := pins[uint32(packed)]
	if !ok {
		t.Fatal("missing response")
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(response.Error.Message, context.Canceled.Error()) {
		t.Fatalf("response %s", data)
	}
	Free(uint32(packed))
}
