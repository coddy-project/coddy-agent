package agent

import (
	"encoding/json"
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const maxToolDisplayBytes = 256 << 10

func (a *Agent) toolKind(name string) string {
	if a != nil && a.registry != nil {
		if tool, ok := a.registry.Get(name); ok && tool.Kind != "" {
			return tool.Kind
		}
	}
	return session.ToolKind(name)
}

func (a *Agent) attachToolDisplay(display, data json.RawMessage) error {
	if len(display)+len(data) > maxToolDisplayBytes {
		return fmt.Errorf("structured tool result exceeds 256 KiB")
	}
	for _, value := range []json.RawMessage{display, data} {
		if len(value) > 0 && !json.Valid(value) {
			return fmt.Errorf("structured tool result must be JSON")
		}
	}
	a.callDisplay = append(json.RawMessage(nil), display...)
	a.callData = append(json.RawMessage(nil), data...)
	return nil
}

func toolDisplayMeta(meta map[string]interface{}, display, data json.RawMessage) map[string]interface{} {
	if len(display) == 0 && len(data) == 0 {
		return meta
	}
	if meta == nil {
		meta = map[string]interface{}{}
	}
	coddy, _ := meta["coddy"].(map[string]interface{})
	if coddy == nil {
		coddy = map[string]interface{}{}
		meta["coddy"] = coddy
	}
	if len(display) > 0 {
		coddy["display"] = display
	}
	if len(data) > 0 {
		coddy["data"] = data
	}
	return meta
}
