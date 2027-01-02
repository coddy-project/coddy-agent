package shell

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestBackgroundCommandCapturesDispatchDepth(t *testing.T) {
	pool := bgtask.New(bgtask.Config{})
	env := &tooling.Env{SessionID: "s", CWD: t.TempDir(), BackgroundEnabled: true, Background: pool, WakeableSession: true}
	pool.SubscribeKeyed(bgtask.WakeWatcherKey, func(bgtask.Snapshot) {})
	t.Cleanup(func() { pool.StopSession("s") })
	for _, depth := range []int{2, 0} {
		_, err := startBackgroundCommand(swarm.WithDispatchDepth(context.Background(), depth), runCommandArgs{Command: "echo ok"}, env)
		if err != nil {
			t.Fatal(err)
		}
		tasks := pool.List("s")
		found := false
		for _, task := range tasks {
			if task.DispatchDepth == depth {
				found = true
				if !task.NotifyOnFinish {
					t.Fatal("wake not requested")
				}
				break
			}
		}
		if !found {
			t.Fatalf("depth %d missing from tasks: %+v", depth, tasks)
		}
	}
}
