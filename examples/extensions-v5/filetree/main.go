//go:build wasip1

package main

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"unsafe"
)

var request, answer []byte

//go:wasmexport coddy_alloc
func alloc(n uint32) uint32 {
	request = make([]byte, n)
	return uint32(uintptr(unsafe.Pointer(&request[0])))
}

type obj = map[string]any

//go:wasmexport coddy_invoke
func invoke(_ uint32, _ uint32) uint64 {
	var r struct {
		Operation string
		Payload   struct {
			Directory, Preview string
			Facts              struct{ Changes struct{ Files int } }
			Files              []string
			Viewport           struct{ Width int }
			Range              struct{ Start, End int }
			Input              struct{ ID, RowKey string }
			State              string
		}
	}
	if json.Unmarshal(request, &r) != nil {
		return 0
	}
	p := r.Payload
	result := obj{}
	switch r.Operation {
	case "recommendation.test":
		result["show"] = p.Facts.Changes.Files > 0
	case "view.input":
		switch p.Input.ID {
		case "close":
			result["directory"] = p.Directory
		case "up":
			result["directory"] = path.Dir("/" + p.Directory)[1:]
		case "refresh":
			result["directory"] = p.Directory
		case "select":
			if strings.HasSuffix(p.Input.RowKey, "/") {
				result["directory"] = path.Join(p.Directory, p.Input.RowKey)
			} else {
				result["preview"] = true
			}
			result["state"] = p.Input.RowKey
		}
	case "view.render":
		if p.Preview != "" {
			result["view"] = obj{"type": "column", "children": []obj{
				{"type": "button", "label": "Back", "action": "close"},
				{"type": "text", "text": p.State},
				{"type": "code", "text": p.Preview},
			}}
			break
		}
		result["view"] = obj{"type": "column", "children": []obj{
			{"type": "text", "text": "/" + p.Directory},
			{"type": "row", "children": []obj{{"type": "button", "label": "Up", "action": "up"}, {"type": "button", "label": "Refresh", "action": "refresh"}}},
			{"type": "list", "id": "tree", "count": len(p.Files)},
			{"type": "text", "text": strconv.Itoa(len(p.Files)) + " entries"},
		}}
	case "view.range":
		rows := []obj{}
		for _, n := range p.Files[p.Range.Start:p.Range.End] {
			marker := "  "
			if strings.HasSuffix(n, "/") {
				marker = "+ "
			}
			if n == p.State {
				marker = "> "
			}
			rows = append(rows, obj{"type": "draw", "key": n, "label": n, "height": 1,
				"commands": []obj{{"op": "text", "x": 0, "y": 0, "text": marker + n}},
				"regions":  []obj{{"id": "select", "label": n, "rect": []int{0, 0, p.Viewport.Width, 1}}},
			})
		}
		result["rows"] = rows
	}
	answer, _ = json.Marshal(result)
	return uint64(uintptr(unsafe.Pointer(&answer[0]))) | uint64(len(answer))<<32
}
func main() {}
