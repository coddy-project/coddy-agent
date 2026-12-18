// Package main implements a local, outbound-only messenger. No network calls.
package main

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

//go:wasmimport coddy host_call
func hostCall(ptr, size uint32) uint64

//go:wasmexport coddy_alloc
func alloc(size uint32) uint32 { return messenger.Alloc(size) }

//go:wasmexport coddy_invoke
func invoke(ptr, size uint32) uint64 {
	messenger.ConfigureHostCall(hostCall)
	return messenger.Invoke(func() messenger.Adapter { return inbox{} }, ptr, size)
}

type inbox struct{}

func (inbox) Serve(ctx context.Context, c *messenger.Client) error {
	for {
		cancelled, err := c.Sleep(ctx, 5000)
		if err != nil || cancelled {
			return err
		}
	}
}

func (inbox) Send(ctx context.Context, c *messenger.Client, m messenger.SendRequest) (messenger.SendResponse, error) {
	return save(ctx, c, m, m)
}

func (inbox) Notice(ctx context.Context, c *messenger.Client, n messenger.NoticeRequest) (messenger.SendResponse, error) {
	return save(ctx, c, n.SendRequest, n)
}

// Retries replace the same record. Separate pieces of a report have distinct keys.
func save(ctx context.Context, c *messenger.Client, m messenger.SendRequest, value any) (messenger.SendResponse, error) {
	key := fmt.Sprintf("piece-%x", sha256.Sum256([]byte(m.Conversation+"\x00"+m.Key)))
	if err := c.KVPut(ctx, key, value); err != nil {
		return messenger.SendResponse{}, err
	}
	return messenger.SendResponse{MessageKey: key}, nil
}
func main() {}
