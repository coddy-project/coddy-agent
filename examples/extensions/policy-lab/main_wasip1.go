package main

import (
	"encoding/json"
	"unsafe"
)

// The host creates a new instance for each operation. Keep its buffers alive.
var input, output []byte

//go:wasmexport coddy_alloc
func alloc(size uint32) uint32 {
	input = make([]byte, size)
	return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(input))))
}

//go:wasmexport coddy_invoke
func invoke(ptr, size uint32) uint64 {
	var call struct {
		Operation string  `json:"operation"`
		Payload   request `json:"payload"`
	}
	if size != uint32(len(input)) || ptr != uint32(uintptr(unsafe.Pointer(unsafe.SliceData(input)))) || json.Unmarshal(input, &call) != nil {
		return 0
	}
	output, _ = json.Marshal(handle(call.Operation, call.Payload))
	return uint64(uintptr(unsafe.Pointer(unsafe.SliceData(output)))) | uint64(len(output))<<32
}
