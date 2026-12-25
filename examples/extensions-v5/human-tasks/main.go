//go:build wasip1

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unsafe"
)

//go:wasmimport coddy host_call
func hostCall(ptr, size uint32) uint64

var pins = map[uint32][]byte{}

//go:wasmexport coddy_alloc
func alloc(n uint32) uint32 {
	b := make([]byte, max(n, 1))
	ptr := uint32(uintptr(unsafe.Pointer(&b[0])))
	pins[ptr] = b
	return ptr
}
func pack(v any) uint64 {
	b, _ := json.Marshal(v)
	p := alloc(uint32(len(b)))
	copy(pins[p], b)
	return uint64(p) | uint64(len(b))<<32
}

type obj = map[string]any

func tasks(op string, titles []string) ([]string, bool) {
	req := pack(obj{"operation": op, "data": obj{"key": "view", "scope": "session", "value": titles}})
	res := hostCall(uint32(req), uint32(req>>32))
	var envelope struct {
		Data  struct{ Value []string }
		Error any
	}
	ok := json.Unmarshal(pins[uint32(res)], &envelope) == nil && envelope.Error == nil
	return envelope.Data.Value, ok
}

//go:wasmexport coddy_invoke
func invoke(ptr, size uint32) uint64 {
	var r struct {
		Payload struct {
			Tool      string
			Arguments struct{ Title string }
		}
	}
	fail := obj{"content": "Cannot update tasks", "is_error": true}
	if json.Unmarshal(pins[ptr][:size], &r) != nil {
		return pack(fail)
	}
	title := strings.TrimSpace(r.Payload.Arguments.Title)
	list, ok := tasks("kv.get", nil)
	if !ok {
		return pack(fail)
	}
	if r.Payload.Tool != "human_tasks_list" {
		if title == "" || len(title) > 180 || strings.ContainsFunc(title, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) {
			return pack(fail)
		}
		index := slices.Index(list, title)
		if r.Payload.Tool == "human_tasks_assign" && index < 0 {
			if len(list) >= 5 {
				return pack(fail)
			}
			list = append(list, title)
		} else if r.Payload.Tool == "human_tasks_withdraw" && index >= 0 {
			list = slices.Delete(list, index, index+1)
		}
		if _, ok = tasks("kv.put", list); !ok {
			return pack(fail)
		}
	}
	return pack(obj{"content": "Open tasks: " + strings.Join(list, ", ")})
}
func main() {}
