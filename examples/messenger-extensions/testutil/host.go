package testutil

import (
	"context"
	"encoding/json"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type Host struct {
	Calls []messenger.HostRequest
	Fetch func(messenger.FetchRequest) messenger.FetchResponse
	KV    map[string]json.RawMessage
}

func (h *Host) Call(_ context.Context, request messenger.HostRequest) (json.RawMessage, error) {
	h.Calls = append(h.Calls, request)
	switch request.Operation {
	case "net.fetch":
		var fetch messenger.FetchRequest
		if err := json.Unmarshal(request.Data, &fetch); err != nil {
			return nil, err
		}
		if h.Fetch != nil {
			response := h.Fetch(fetch)
			return json.Marshal(response)
		}
		return json.RawMessage(`{"status":200,"base64":"e30="}`), nil
	case "crypto.hmac":
		return json.RawMessage(`{"digest":"signature"}`), nil
	case "blob.create":
		return json.RawMessage(`{"handle":"blob_test"}`), nil
	case "blob.publish":
		return json.RawMessage(`{"path":"/coddy/extensions/demo/blobs/token"}`), nil
	case "kv.get":
		var body struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"value": h.KV[body.Key]})
	case "kv.put":
		var body struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, err
		}
		if h.KV == nil {
			h.KV = map[string]json.RawMessage{}
		}
		h.KV[body.Key] = body.Value
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return json.RawMessage(`{"ok":true}`), nil
	}
}

func (h *Host) LastFetch(t TestingT) messenger.FetchRequest {
	t.Helper()
	if len(h.Calls) == 0 {
		t.Fatal("no host calls")
	}
	for index := len(h.Calls) - 1; index >= 0; index-- {
		if h.Calls[index].Operation == "net.fetch" {
			var request messenger.FetchRequest
			if err := json.Unmarshal(h.Calls[index].Data, &request); err != nil {
				t.Fatal(err)
			}
			return request
		}
	}
	t.Fatal("no fetch calls")
	return messenger.FetchRequest{}
}

type TestingT interface {
	Helper()
	Fatal(...any)
	Fatalf(string, ...any)
}

func Client(host *Host, settings map[string]string) *messenger.Client {
	return messenger.NewClient(host, messenger.Channel{Name: "demo/main", Settings: settings, Features: messenger.Features{Files: true}})
}
