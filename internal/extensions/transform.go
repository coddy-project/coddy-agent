package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

func HasMessageTransformers(home string) bool {
	entries, err := NewStore(home).List()
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Enabled && entry.API == 2 && entry.Contributes.MessageTransform {
			return true
		}
	}
	return false
}

func TransformMessage(ctx context.Context, home, sessionID, cwd, mode, content string) (string, error) {
	if len(content) > 1<<20 {
		return content, errors.New("message transform input exceeds 1 MiB")
	}
	entries, err := NewStore(home).List()
	if err != nil {
		return content, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	var firstErr error
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 || !entry.Contributes.MessageTransform {
			continue
		}
		runtime, err := RuntimeForHome(home)
		if err != nil {
			return content, err
		}
		callCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		response, err := runtime.InvokeSession(callCtx, entry, "message.transform", SessionContext{ID: sessionID, CWD: cwd, Mode: mode}, map[string]any{"text": content}, nil)
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		var result map[string]json.RawMessage
		if err := json.Unmarshal(response, &result); err != nil {
			if firstErr == nil {
				firstErr = errors.New("message transformer must return an object with text of at most 1 MiB")
			}
			continue
		}
		var text string
		rawText, present := result["text"]
		if err := json.Unmarshal(rawText, &text); !present || err != nil || len(text) > 1<<20 {
			if firstErr == nil {
				firstErr = errors.New("message transformer must return an object with text of at most 1 MiB")
			}
			continue
		}
		content = text
	}
	return content, firstErr
}
