package session

// SchedulerReport identifies a completed run before the scheduler releases
// its session. Subscribers choose the allowed destinations before reading it.
type SchedulerReport struct {
	JobID, Workspace, RunID, CWD, Status string
}

func (m *Manager) SubscribeSchedulerReports(fn func(SchedulerReport)) func() {
	key := new(int)
	m.schedulerReports.Store(key, fn)
	return func() { m.schedulerReports.Delete(key) }
}

func (m *Manager) PublishSchedulerReport(report SchedulerReport) {
	m.schedulerReports.Range(func(_, value any) bool {
		value.(func(SchedulerReport))(report)
		return true
	})
}
