//go:build scheduler

package daemon

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestNoticeSchedulerCompletion(t *testing.T) {
	var s schedulerRunsState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.jobWithInstruction("daily", "Report the result."); err != nil {
		t.Fatal(err)
	}
	reports := make(chan session.SchedulerReport, 2)
	stop := s.mgr.SubscribeSchedulerReports(func(r session.SchedulerReport) { reports <- r })
	defer stop()
	if err := s.runByHand("daily", "report ready"); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatal("expected one report")
	}
	report := <-reports
	if report.JobID != "daily" || report.Workspace != "" || report.RunID != s.refs[0].RunSessionID || report.CWD != s.cwd {
		t.Fatal(report)
	}
	data, err := s.store.ReadSnapshot(report.RunID)
	if err != nil || len(data.Messages) == 0 || data.Messages[len(data.Messages)-1].Content != "report ready" {
		t.Fatal(err, data)
	}
}
