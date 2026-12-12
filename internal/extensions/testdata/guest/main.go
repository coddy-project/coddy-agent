// guest is the backend the tests of the runtime install: a program in
// standard Go, built as a wasip1 reactor on the ABI the host speaks. Until
// the SDK exists it is also the smallest account of what a Go backend is.
//
//	GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -buildmode=c-shared -ldflags=-s -w -o guest.wasm .
//
// The Go heap is the linear memory, so a buffer the host reads or writes is
// an ordinary Go slice whose address is handed out and which is kept alive
// until the other side is done with it. Nothing is carved out of low
// addresses: the linker puts the program's own data there.
package main

import (
	"encoding/json"
	"runtime"
	"time"
	"unsafe"
)

//go:wasmimport coddy host_call
func hostCall(ptr, size uint32) uint64

//go:wasmexport coddy_alloc
func coddyAlloc(size uint32) uint32 {
	// A zero-length slice has no address of its own, so the smallest buffer
	// is one byte long.
	buffer := make([]byte, max(int(size), 1))
	pointer := uint32(uintptr(unsafe.Pointer(unsafe.SliceData(buffer))))
	pins[pointer] = buffer
	return pointer
}

//go:wasmexport coddy_invoke
func coddyInvoke(ptr, size uint32) uint64 {
	buffer, pinned := pins[ptr]
	if !pinned || len(buffer) < int(size) {
		return pack(fail("request buffer is not pinned"))
	}
	request := buffer[:size]
	delete(pins, ptr)
	return pack(handle(request))
}

// pins keeps alive every buffer whose address left the guest, keyed by that
// address. The entry goes as soon as the reader is done, so a service that
// runs for days does not grow the table.
var pins = map[uint32][]byte{}

// reply is the answer of the last invocation: the host reads it after
// coddy_invoke returned, so it must outlive the function.
var reply []byte

func pack(answer []byte) uint64 {
	reply = answer
	pointer := coddyAlloc(uint32(len(answer)))
	copy(pins[pointer], answer)
	return uint64(pointer) | uint64(len(answer))<<32
}

// write copies bytes into a fresh buffer the host may read.
func write(data []byte) uint32 {
	pointer := coddyAlloc(uint32(len(data)))
	copy(pins[pointer], data)
	return pointer
}

// call makes one host call and returns the raw envelope the host answered.
func call(operation string, data []byte) json.RawMessage {
	if len(data) == 0 {
		data = []byte("{}")
	}
	request, err := json.Marshal(map[string]any{"operation": operation, "data": json.RawMessage(data)})
	if err != nil {
		return fail(err)
	}
	packed := hostCall(write(request), uint32(len(request)))
	pointer, size := uint32(packed), uint32(packed>>32)
	if size == 0 {
		return fail("the host handed nothing back")
	}
	answer := append([]byte(nil), unsafe.Slice(unsafe.SliceData(pins[pointer]), int(size))...)
	delete(pins, pointer)
	return answer
}

// fail answers with an error in the envelope the tests read.
func fail(err any) []byte {
	answer, _ := json.Marshal(map[string]any{"ok": false, "error": toString(err)})
	return answer
}

func toString(value any) string {
	if err, ok := value.(error); ok {
		return err.Error()
	}
	if text, ok := value.(string); ok {
		return text
	}
	return "guest failure"
}

// invocation is the envelope every call arrives in.
type invocation struct {
	Operation string          `json:"operation"`
	Payload   json.RawMessage `json:"payload"`
}

// served counts the calls this instance has handled: a stateless call starts
// at one every time, and a service counts on.
var served int

func handle(raw []byte) []byte {
	var in invocation
	if err := json.Unmarshal(raw, &in); err != nil {
		return fail(err)
	}
	served++
	var payload struct {
		Calls     []hostCallSpec `json:"calls"`
		MS        int64          `json:"ms"`
		EveryMS   int64          `json:"every_ms"`
		Ticks     int            `json:"ticks"`
		Operation string         `json:"operation"`
		Channel   string         `json:"channel"`
	}
	if len(in.Payload) > 0 {
		if err := json.Unmarshal(in.Payload, &payload); err != nil {
			return fail(err)
		}
	}
	switch in.Operation {
	case "test.echo":
		return answer(map[string]any{
			"ok": true, "instance": served, "payload": in.Payload, "goroutines": runtime.NumGoroutine(),
		})
	case "test.host":
		var results []json.RawMessage
		for _, spec := range payload.Calls {
			results = append(results, call(spec.Operation, spec.Data))
		}
		return answer(map[string]any{"ok": true, "instance": served, "results": results})
	case "test.sleep":
		// The guest's own clock and sleep: they prove the instance was given
		// the system clocks.
		started := time.Now()
		time.Sleep(time.Duration(payload.MS) * time.Millisecond)
		return answer(map[string]any{
			"ok": true, "guest_ms": time.Since(started).Milliseconds(), "started_ms": started.UnixMilli(),
			"now_ms": time.Now().UnixMilli(), "host": call("time.sleep", mustJSON(map[string]any{"ms": payload.MS})),
		})
	case "test.serve":
		// A service: it sleeps by the host between calls to the host, for
		// ticks rounds, and ends early if the host says its sleep was
		// cancelled.
		started := time.Now()
		println("guest: serving")
		for ticks := 1; payload.Ticks == 0 || ticks <= payload.Ticks; ticks++ {
			var state struct {
				Cancelled bool `json:"cancelled"`
			}
			_ = json.Unmarshal(call("time.sleep", mustJSON(map[string]any{"ms": payload.EveryMS})), &state)
			if state.Cancelled {
				return answer(map[string]any{
					"ok": true, "instance": served, "ticks": ticks, "cancelled": true, "ran_ms": time.Since(started).Milliseconds(),
				})
			}
			if payload.Operation != "" {
				call(payload.Operation, mustJSON(map[string]any{"tick": ticks, "instance": served}))
			}
		}
		return answer(map[string]any{
			"ok": true, "instance": served, "ticks": payload.Ticks, "cancelled": false, "ran_ms": time.Since(started).Milliseconds(),
		})
	case "test.panic":
		panic("guest boom")
	case "channel.health":
		return answer(map[string]any{"ok": true})
	case "channel.send":
		// The serve integration reads this value back from the host's KV to
		// prove that the agent's answer crossed the WASM boundary again.
		call("kv.put", mustJSON(map[string]any{"key": "last_send", "value": in.Payload}))
		return answer(map[string]any{"ok": true, "message_key": "mid.sent"})
	case "channel.serve":
		return call("channel.deliver", mustJSON(map[string]any{
			"channel": payload.Channel,
			"peer":    map[string]any{"user_id": "19527334", "display": "Vladimir", "is_admin": true},
			"message": map[string]any{"key": "mid.1", "text": "hello from the messenger"},
		}))
	case "message.transform_begin", "message.transform_delta", "message.transform_end":
		// A transformer that changes nothing: the stream contract wants a
		// list of patches.
		return []byte(`{"patches":[]}`)
	default:
		return fail("unknown operation " + in.Operation)
	}
}

type hostCallSpec struct {
	Operation string          `json:"operation"`
	Data      json.RawMessage `json:"data"`
}

func answer(fields map[string]any) []byte {
	encoded, err := json.Marshal(fields)
	if err != nil {
		return fail(err)
	}
	return encoded
}

func mustJSON(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}

// main is never called: the host starts the module with _initialize. The
// linker still wants a main function in the package.
func main() {}
