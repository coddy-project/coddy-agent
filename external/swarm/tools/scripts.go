//go:build swarm

package swarmtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

type dispatchArgs struct {
	Relay, Join string
	Tasks       []task
	Background  bool
	Notify      *bool
}

func (a *dispatchArgs) UnmarshalJSON(raw []byte) error {
	return swarm.DecodeDispatchObject(raw, map[string]any{"relay": &a.Relay, "join": &a.Join, "tasks": &a.Tasks, "background": &a.Background, "notify_on_finish": &a.Notify})
}

func (t *task) UnmarshalJSON(raw []byte) error {
	fields := map[string]any{"node": &t.Node, "prompt": &t.Prompt, "session_id": &t.SessionID, "code": &t.Code, "timeout_seconds": &t.TimeoutSeconds}
	if err := swarm.DecodeDispatchObject(raw, fields); err != nil {
		return err
	}
	hasCode, hasPrompt := fields["code"] == nil, fields["prompt"] == nil
	if hasCode == hasPrompt || (hasCode && (t.Code == "" || fields["session_id"] == nil)) {
		return errors.New("provide either a prompt with optional session_id or a script with code")
	}
	return nil
}

func (r relay) runScript(ctx context.Context, t task) result {
	answer := result{Node: t.Node}
	ctx, cancel := context.WithTimeout(ctx, (swarm.EvalMaxSeconds+10)*time.Second)
	defer cancel()
	var reply swarm.EvalResponse
	var err error
	if r.peer != nil {
		err = r.peer.EvalPeer(ctx, swarm.PeerEvalRequest{To: t.Node, EvalRequest: t.EvalRequest}, &reply)
	} else {
		var body []byte
		body, err = json.Marshal(t.EvalRequest)
		if err == nil {
			path := swarm.NodePathPrefix(strings.Split(t.Node, "/")) + swarm.EvalPath
			err = r.request(ctx, path, body, "", &reply)
		}
	}
	switch {
	case err != nil:
		answer.Error = err.Error()
	case reply.Error != "":
		// Task errors can become wake instructions. Keep remote text out of them.
		answer.Error = "remote script failed"
	case len(reply.Result) == 0:
		answer.Error = "invalid remote script response"
	default:
		answer.Text = string(reply.Result)
	}
	return answer
}
