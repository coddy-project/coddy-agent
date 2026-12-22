package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACPRestartableAgentPeer(t *testing.T) {
	args := os.Args
	if len(args) < 3 || args[len(args)-2] != "acp-restore-peer" {
		return
	}
	log, err := os.OpenFile(args[len(args)-1], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		os.Exit(1)
	}
	defer func() { _ = log.Close() }()
	enc := json.NewEncoder(os.Stdout)
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		var req acpWire
		if json.Unmarshal(input.Bytes(), &req) != nil {
			os.Exit(1)
		}
		if _, err := log.Write(append(input.Bytes(), '\n')); err != nil {
			os.Exit(1)
		}
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`)
		case "session/new":
			result = map[string]any{"sessionId": "saved-agent-session"}
		case "session/resume":
		case "session/prompt":
			if strings.Contains(string(req.Params), "interrupt this task") {
				if enc.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"saved-agent-session","update":{"sessionUpdate":"tool_call","toolCallId":"one","title":"Changed a file","kind":"edit","status":"completed"}}}`)) != nil {
					os.Exit(1)
				}
				continue
			}
			if enc.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"saved-agent-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"finished"}}}}`)) != nil {
				os.Exit(1)
			}
			result = map[string]any{"stopReason": "end_turn"}
		default:
			os.Exit(1)
		}
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func TestACPProviderResumesAfterCoddyRestart(t *testing.T) {
	t.Run("completed prompt", func(t *testing.T) { exerciseACPProviderRestart(t, false) })
	t.Run("uncertain prompt", func(t *testing.T) { exerciseACPProviderRestart(t, true) })
}

func exerciseACPProviderRestart(t *testing.T, crash bool) {
	t.Helper()
	s := &acpE2EState{t: t}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	log := filepath.Join(s.root, "resumable-rpc.jsonl")
	row := acpRow{name: "alpha", command: os.Args[0], args: []string{
		"-test.run=^TestACPRestartableAgentPeer$", "--", "acp-restore-peer", log,
	}}
	if err := writeACPHome(s.home, []acpRow{row}, []string{"alpha/default"}); err != nil {
		t.Fatal(err)
	}
	if err := s.startEditor(); err != nil {
		t.Fatal(err)
	}
	newReply, err := s.editor.call("session/new", map[string]any{"cwd": s.ws, "mcpServers": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	var newSession struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(newReply, &newSession); err != nil || newSession.SessionID == "" {
		t.Fatalf("session/new: %s (%v)", newReply, err)
	}
	s.sid = newSession.SessionID
	first := "first distinctive request"
	wantResumes := 1
	if crash {
		first = "interrupt this task"
		wantResumes = 0
		editor := s.editor
		promptDone := make(chan error, 1)
		go func() {
			_, err := editor.prompt(s.sid, first)
			promptDone <- err
		}()
		if err := editor.waitFor(s.sid, "tool_call"); err != nil {
			t.Fatal(err)
		}
		if err := editor.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if err := <-promptDone; err == nil {
			t.Fatal("the interrupted prompt unexpectedly completed")
		}
	} else if reason, err := s.editor.prompt(s.sid, first); err != nil || reason != "end_turn" {
		t.Fatalf("first prompt: %s (%v)", reason, err)
	}
	// Shell-maintained values may change between processes without changing
	// the provider, workspace or conversation.
	t.Setenv("SHLVL", "112")
	if err := s.restartLoadAndAsk("second distinctive request"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var prompts []string
	var resumes int
	for line := range strings.Lines(string(data)) {
		var req acpWire
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		switch req.Method {
		case "session/prompt":
			prompts = append(prompts, string(req.Params))
		case "session/resume":
			resumes++
			if !strings.Contains(string(req.Params), `"sessionId":"saved-agent-session"`) {
				t.Fatalf("resume params: %s", req.Params)
			}
		}
	}
	if resumes != wantResumes || len(prompts) != 2 || strings.Contains(prompts[1], first) ||
		!strings.Contains(prompts[1], "second distinctive request") {
		t.Fatalf("resume count %d, prompts %v", resumes, prompts)
	}
}
