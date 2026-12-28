package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// Cancel with a write in flight, then let the peer drain the request.
// Even a peer that starts reading after the caller has left must get both lines.
func TestStdioCancelWhileWriting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() { _ = reader.Close() }()
		defer func() { _ = writer.Close() }()
		c := NewStaticClient("peer", nil).conn
		c.tr = &stdioTransport{stdin: writer, writeSlot: make(chan struct{}, 1)}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := c.call(ctx, "tools/call", nil); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("call returned %v, want cancellation", err)
		}
		// Use the bubble's virtual clock to bound a missing notification.
		defer time.AfterFunc(time.Second, func() { _ = writer.Close() }).Stop()
		dec := json.NewDecoder(reader)
		var req, notification modernWireRequest
		if err := dec.Decode(&req); err != nil {
			t.Fatal(err)
		}
		if err := dec.Decode(&notification); err != nil {
			t.Fatalf("missing cancellation after write: %v", err)
		}
		if notification.Method != "notifications/cancelled" || string(notification.Params.RequestID) != string(req.ID) {
			t.Fatalf("unexpected cancellation for %s: %+v", req.ID, notification)
		}
	})
}
