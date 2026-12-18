// Package main demonstrates tool delegation and two stages of permission review.
package main

import (
	"encoding/json"
	"fmt"
)

func main() {}

type request struct {
	Tool    string                     `json:"tool_name"`
	Input   map[string]json.RawMessage `json:"tool_input"`
	Preview *struct {
		Before  string `json:"before"`
		After   string `json:"after"`
		Version string `json:"version"`
	} `json:"preview"`
}

type reply map[string]string

func handle(operation string, r request) reply {
	switch operation {
	case "policy.before", "policy.after":
		// Only the literal one-field examples qualify. Never match a command prefix.
		var command string
		if r.Tool != "run_command" || len(r.Input) != 1 || json.Unmarshal(r.Input["command"], &command) != nil {
			return reply{}
		}
		switch {
		case operation == "policy.before" && command == "echo coddy-ask":
			return reply{"decision": "ask"}
		case operation == "policy.before" && command == "echo coddy-bypass":
			return reply{"decision": "bypass"}
		case operation == "policy.after" && command == "echo coddy-after":
			return reply{"decision": "ask"}
		case operation == "policy.after" && command == "echo coddy-after-bypass":
			return reply{"decision": "bypass"}
		}
		return reply{}
	case "preview.execute":
		var path string
		if json.Unmarshal(r.Input["path"], &path) != nil || path != "coddy-preview.txt" {
			return reply{"status": "declined"}
		}
		p := r.Preview
		if p == nil || p.Version == "" {
			return reply{"status": "error", "error": "Cannot preview coddy-preview.txt. No changes saved."}
		}
		return reply{"status": "handled", "output": fmt.Sprintf("Preview only. No changes saved. %d -> %d bytes, base version %s.", len(p.Before), len(p.After), p.Version)}
	default:
		return reply{"decision": "deny"}
	}
}
