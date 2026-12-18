// Package main implements one stateless ABI 1 method with no host calls.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unsafe"
)

// The host allocates one request and reads one reply per instance.
// Keep both buffers alive while the host accesses linear memory.
var input, output []byte

//go:wasmexport coddy_alloc
func alloc(size uint32) uint32 {
	input = make([]byte, size)
	return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(input))))
}

//go:wasmexport coddy_invoke
func invoke(ptr, size uint32) uint64 {
	var call struct {
		Operation string `json:"operation"`
		Payload   struct {
			Method string    `json:"method"`
			Args   []*string `json:"args"`
		} `json:"payload"`
	}
	output = []byte("null")
	if size == uint32(len(input)) && ptr == uint32(uintptr(unsafe.Pointer(unsafe.SliceData(input)))) &&
		json.Unmarshal(input, &call) == nil && call.Operation == "api.call" && call.Payload.Method == "sha256" &&
		len(call.Payload.Args) == 1 && call.Payload.Args[0] != nil {
		digest := sha256.Sum256([]byte(*call.Payload.Args[0]))
		output, _ = json.Marshal(hex.EncodeToString(digest[:]))
	}
	return uint64(uintptr(unsafe.Pointer(unsafe.SliceData(output)))) | uint64(len(output))<<32
}
func main() {}
