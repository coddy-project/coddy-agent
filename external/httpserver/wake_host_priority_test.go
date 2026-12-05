//go:build http

package httpserver

import (
	"context"
	"log/slog"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type wakeRankRecorder struct{ ranks []agent.WakeRank }

func (r *wakeRankRecorder) AddWakeSurface(_ agent.WakeSurface, rank agent.WakeRank) func() {
	r.ranks = append(r.ranks, rank)
	return func() {}
}

func TestPublicWakeHostOutranksLocalIPC(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: root, CWD: root}}
	mgr := session.NewManager(cfg, noopSender{}, nil, slog.Default(), root, nil)
	ranks := &wakeRankRecorder{}
	opts := Options{Cfg: cfg, Mgr: mgr, Log: slog.Default(), Wakes: ranks}
	_, closeIPC, err := LocalHandler(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIPC()
	_, closePublic, err := configuredServer(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer closePublic()
	if len(ranks.ranks) != 2 || ranks.ranks[1] >= ranks.ranks[0] {
		t.Fatalf("IPC and public wake ranks = %v; public must outrank IPC", ranks.ranks)
	}
}
