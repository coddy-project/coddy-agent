//go:build swarm

package swarmtools

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/shell"
)

func (r relay) start(ctx context.Context, env *tooling.Env, tasks []task, notify bool) (string, error) {
	pool, err := shell.RequirePool(env)
	if err != nil {
		return "", err
	}
	type launch struct {
		Node   string `json:"node"`
		TaskID string `json:"task_id,omitempty"`
		Notify bool   `json:"notify_on_finish"`
		Error  string `json:"error,omitempty"`
	}
	depth := swarm.DispatchDepth(ctx)
	results := make([]launch, len(tasks))
	for i, t := range tasks {
		results[i].Node = t.Node
		if err := ctx.Err(); err != nil {
			results[i].Error = err.Error()
			continue
		}
		label := "Swarm: " + t.Node
		if t.Node == "" {
			label = "Swarm: remote relay"
		}
		snap, err := pool.Launch(bgtask.Spec{
			DispatchDepth: depth,
			SessionID:     env.SessionID, Kind: bgtask.KindAutomation, Label: label, ToolCallID: env.ToolCallID,
			CWD: env.CWD, TimeoutSeconds: 600, NotifyOnFinish: notify && shell.WakeAvailable(pool, env),
		}, func(_ string, out io.Writer) (bgtask.Handle, error) {
			return bgtask.RunFunc(func(work context.Context) error {
				answer := r.run(swarm.WithDispatchDepth(work, depth), t)
				if err := json.NewEncoder(out).Encode(answer); err != nil {
					return err
				}
				if answer.Error != "" {
					return errors.New(answer.Error)
				}
				return nil
			}), nil
		})
		if err != nil {
			results[i].Error = err.Error()
			continue
		}
		results[i].TaskID = snap.ID
		results[i].Notify = snap.NotifyOnFinish
	}
	raw, err := json.Marshal(map[string]any{"results": results})
	return string(raw), err
}
