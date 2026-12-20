package bgtask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// stubRunner keeps the pool tests off the host shell: a task finishes when the
// test releases it, so timing is decided by the test rather than by a sleep.
type stubRunner struct {
	mu       sync.Mutex
	handles  []*stubHandle
	startErr error
}

func (r *stubRunner) Start(spec Spec, out io.Writer) (Handle, error) {
	if r.startErr != nil {
		return nil, r.startErr
	}
	h := &stubHandle{release: make(chan struct{}), out: out}
	r.mu.Lock()
	r.handles = append(r.handles, h)
	r.mu.Unlock()
	if spec.Label == "writes" {
		_, _ = io.WriteString(out, "hello from stub\n")
	}
	return h, nil
}

func (r *stubRunner) last() *stubHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.handles) == 0 {
		return nil
	}
	return r.handles[len(r.handles)-1]
}

type stubHandle struct {
	release  chan struct{}
	out      io.Writer
	once     sync.Once
	exitCode int
	stopped  bool
	mu       sync.Mutex
}

func (h *stubHandle) Wait() (int, error) {
	<-h.release
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.exitCode, nil
}

// PID is 0 for the stub: it runs no OS process, which is also the shape a
// future non-command runner will have.
func (h *stubHandle) PID() int { return 0 }

func (h *stubHandle) ProcessStartedAt() time.Time { return time.Time{} }

func (h *stubHandle) Stop(time.Duration) error {
	h.mu.Lock()
	h.stopped = true
	h.exitCode = 143
	h.mu.Unlock()
	h.finish(143)
	return nil
}

func (h *stubHandle) finish(code int) {
	h.once.Do(func() {
		h.mu.Lock()
		h.exitCode = code
		h.mu.Unlock()
		close(h.release)
	})
}

func newTestPool(t *testing.T, runner Runner, cfg Config) *Pool {
	t.Helper()
	p := NewWithRunner(cfg, runner)
	t.Cleanup(func() { p.StopSession("s1") })
	return p
}

// waitForStatus polls the in-memory snapshot until it reads want. That flip is
// the first thing the supervisor publishes: the record on disk is written and
// the final notification is sent afterwards. A test that goes on to read the
// session bundle or a subscriber's log must synchronise on those instead
// (waitUntilFinished for the bundle, the subscriber itself for its log).
func waitForStatus(t *testing.T, p *Pool, sessionID, taskID string, want Status) Snapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last Snapshot
	for time.Now().Before(deadline) {
		snap, err := p.Get(sessionID, taskID)
		if err != nil {
			t.Fatalf("Get(%q): %v", taskID, err)
		}
		last = snap
		if snap.Status == want {
			return snap
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task %s stayed %q, want %q", taskID, last.Status, want)
	return last
}

// waitUntilFinished blocks on Pool.Wait, which the supervisor releases only
// after the task record is persisted, and checks the settled status. It is the
// synchronisation a test needs before reading the session bundle: the in-memory
// status flips before the persist, so waitForStatus is not enough there.
func waitUntilFinished(t *testing.T, p *Pool, sessionID, taskID string, want Status) Snapshot {
	t.Helper()
	snap, err := p.Wait(context.Background(), sessionID, taskID, 3*time.Second)
	if err != nil {
		t.Fatalf("Wait(%q): %v", taskID, err)
	}
	if snap.Status != want {
		t.Fatalf("task %s is %q after Wait, want %q", taskID, snap.Status, want)
	}
	return snap
}

func TestResolveTimeoutSeconds(t *testing.T) {
	cfg := Config{DefaultTimeoutSeconds: 900, MaxTimeoutSeconds: 3600}.normalised()

	cases := []struct {
		name string
		spec Spec
		want int
	}{
		{name: "explicit timeout wins over estimate", spec: Spec{TimeoutSeconds: 5, ExpectedSeconds: 600}, want: 5},
		{name: "no estimate falls back to default", spec: Spec{}, want: 900},
		{name: "small estimate is floored", spec: Spec{ExpectedSeconds: 4}, want: minEstimatedTimeoutSeconds},
		{name: "estimate buys a multiple of itself", spec: Spec{ExpectedSeconds: 120}, want: 360},
		{name: "estimate is capped by the ceiling", spec: Spec{ExpectedSeconds: 100000}, want: 3600},
		{name: "explicit timeout is capped by the ceiling", spec: Spec{TimeoutSeconds: 100000}, want: 3600},
		{name: "work without a timeout gets none", spec: Spec{NoTimeout: true}, want: 0},
		{name: "work without a timeout ignores the estimate", spec: Spec{NoTimeout: true, ExpectedSeconds: 30}, want: 0},
		{name: "work without a timeout keeps the limit it named, past the ceiling", spec: Spec{NoTimeout: true, TimeoutSeconds: 100000}, want: 100000},
		{name: "a named limit too big for the clock is clamped, not wrapped", spec: Spec{NoTimeout: true, TimeoutSeconds: math.MaxInt64}, want: maxClockTimeoutSeconds},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTimeoutSeconds(tc.spec, cfg); got != tc.want {
				t.Fatalf("resolveTimeoutSeconds() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSnapshotElapsedAndOverdue(t *testing.T) {
	start := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	finish := start.Add(30 * time.Second)

	running := Snapshot{Status: StatusRunning, StartedAt: start, ExpectedSeconds: 10}
	if got := running.Elapsed(start.Add(25 * time.Second)); got != 25*time.Second {
		t.Fatalf("Elapsed() = %v, want 25s", got)
	}
	if !running.Overdue(start.Add(25 * time.Second)) {
		t.Fatal("a running task past its estimate should be overdue")
	}
	if running.Overdue(start.Add(5 * time.Second)) {
		t.Fatal("a running task inside its estimate should not be overdue")
	}

	noEstimate := Snapshot{Status: StatusRunning, StartedAt: start}
	if noEstimate.Overdue(start.Add(time.Hour)) {
		t.Fatal("a task without an estimate can never be overdue")
	}

	done := Snapshot{Status: StatusSucceeded, StartedAt: start, FinishedAt: &finish, ExpectedSeconds: 1}
	if got := done.Elapsed(start.Add(time.Hour)); got != 30*time.Second {
		t.Fatalf("Elapsed() after finish = %v, want 30s", got)
	}
	if done.Overdue(start.Add(time.Hour)) {
		t.Fatal("a finished task is never overdue")
	}
}

func TestPoolRunsTaskToSuccess(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make build", Label: "writes", ExpectedSeconds: 30})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if snap.Status != StatusRunning {
		t.Fatalf("status = %q, want running", snap.Status)
	}
	if snap.ID == "" {
		t.Fatal("Start() returned an empty task id")
	}

	runner.last().finish(0)
	final := waitForStatus(t, p, "s1", snap.ID, StatusSucceeded)

	if final.ExitCode == nil || *final.ExitCode != 0 {
		t.Fatalf("exit code = %v, want 0", final.ExitCode)
	}
	if final.FinishedAt == nil {
		t.Fatal("a finished task must record FinishedAt")
	}
	out, _, err := p.Output("s1", snap.ID, 0)
	if err != nil {
		t.Fatalf("Output(): %v", err)
	}
	if !strings.Contains(out, "hello from stub") {
		t.Fatalf("output %q does not contain the command output", out)
	}
}

func TestPoolReportsNonZeroExitAsFailed(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "false"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(2)

	final := waitForStatus(t, p, "s1", snap.ID, StatusFailed)
	if final.ExitCode == nil || *final.ExitCode != 2 {
		t.Fatalf("exit code = %v, want 2", final.ExitCode)
	}
}

func TestPoolStopMarksTaskStopped(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	stopped, err := p.Stop("s1", snap.ID)
	if err != nil {
		t.Fatalf("Stop(): %v", err)
	}
	if stopped.Status != StatusStopped {
		t.Fatalf("status = %q, want stopped", stopped.Status)
	}
	if !runner.last().stopped {
		t.Fatal("Stop() did not reach the handle")
	}
}

func TestPoolTimeoutTerminatesTask(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600", TimeoutSeconds: 1})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if snap.TimeoutSeconds != 1 {
		t.Fatalf("TimeoutSeconds = %d, want 1", snap.TimeoutSeconds)
	}

	final := waitForStatus(t, p, "s1", snap.ID, StatusTimedOut)
	if final.FinishedAt == nil {
		t.Fatal("a timed-out task must record FinishedAt")
	}
}

func TestPoolDefaultConcurrency(t *testing.T) {
	if got := (Config{}).normalised().MaxConcurrent; got != 20 {
		t.Fatalf("default background tasks per session = %d, want 20", got)
	}
}

func TestPoolRejectsWorkOverTheConcurrencyLimit(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{MaxConcurrent: 2})

	for i := range 2 {
		if _, err := p.Start(Spec{SessionID: "s1", Command: fmt.Sprintf("sleep %d", i)}); err != nil {
			t.Fatalf("Start(%d): %v", i, err)
		}
	}
	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 3"}); err == nil {
		t.Fatal("Start() past the limit should fail")
	}

	// Another session has its own budget.
	if _, err := p.Start(Spec{SessionID: "s2", Command: "sleep 4"}); err != nil {
		t.Fatalf("Start() for a second session: %v", err)
	}
	p.StopSession("s2")
}

func TestPoolIsolatesSessions(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	a, err := p.Start(Spec{SessionID: "s1", Command: "one"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if _, err := p.Start(Spec{SessionID: "s2", Command: "two"}); err != nil {
		t.Fatalf("Start(): %v", err)
	}
	t.Cleanup(func() { p.StopSession("s2") })

	if got := len(p.List("s1")); got != 1 {
		t.Fatalf("List(s1) returned %d tasks, want 1", got)
	}
	if _, err := p.Get("s2", a.ID); err == nil {
		t.Fatal("a task id from one session must not resolve in another")
	}
}

func TestPoolWaitReturnsRunningSnapshotOnTimeout(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	waited, err := p.Wait(context.Background(), "s1", snap.ID, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("Wait(): %v", err)
	}
	if waited.Status != StatusRunning {
		t.Fatalf("status = %q, want running after a short wait", waited.Status)
	}
}

func TestPoolStartFailureIsRecordedAsFailedTask(t *testing.T) {
	runner := &stubRunner{startErr: fmt.Errorf("no such shell")}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "whatever"})
	if err == nil {
		t.Fatal("Start() should surface the runner error")
	}
	if snap.Status != StatusFailed {
		t.Fatalf("status = %q, want failed", snap.Status)
	}
	if !strings.Contains(snap.Error, "no such shell") {
		t.Fatalf("error %q does not mention the runner failure", snap.Error)
	}
}

func TestPoolNotifiesSubscribers(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	var mu sync.Mutex
	var seen []Status
	finished := make(chan struct{}, 1)
	p.Subscribe(func(s Snapshot) {
		mu.Lock()
		seen = append(seen, s.Status)
		mu.Unlock()
		if s.Status.Finished() {
			select {
			case finished <- struct{}{}:
			default:
			}
		}
	})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	// The final notification is sent after the status flips in memory and
	// after Wait is released, so neither orders it: the subscriber's own
	// signal is what to wait on.
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatalf("subscriber never saw task %s finish", snap.ID)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 || seen[0] != StatusRunning || seen[len(seen)-1] != StatusSucceeded {
		t.Fatalf("subscriber saw %v, want running then succeeded", seen)
	}
}

func TestOutputSinkKeepsBoundedWindow(t *testing.T) {
	sink := NewOutputSink(16)
	for i := range 10 {
		if _, err := fmt.Fprintf(sink, "line%d\n", i); err != nil {
			t.Fatalf("Write(): %v", err)
		}
	}

	total, truncated := sink.Stats()
	if total != 60 {
		t.Fatalf("total = %d, want 60", total)
	}
	if !truncated {
		t.Fatal("a window smaller than the output must report truncation")
	}
	if got := len(sink.Text()); got > 16 {
		t.Fatalf("retained %d bytes, want at most 16", got)
	}
	if !strings.Contains(sink.Text(), "line9") {
		t.Fatalf("the window %q should keep the newest output", sink.Text())
	}
}

func TestOutputSinkTailTrimsToLastLines(t *testing.T) {
	sink := NewOutputSink(0)
	for i := range 5 {
		if _, err := fmt.Fprintf(sink, "line%d\n", i); err != nil {
			t.Fatalf("Write(): %v", err)
		}
	}

	if got := sink.Tail(2); got != "line3\nline4" {
		t.Fatalf("Tail(2) = %q, want the last two lines", got)
	}
	if got := sink.Tail(0); !strings.Contains(got, "line0") {
		t.Fatalf("Tail(0) = %q, want the whole window", got)
	}
	if got := sink.Tail(50); !strings.Contains(got, "line0") {
		t.Fatalf("Tail() past the line count = %q, want the whole window", got)
	}
}

func TestTaskOutputAndMetadataPersistUnderTheSessionDir(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	sessionDir := t.TempDir()
	p.SetSessionDir("s1", sessionDir)

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make build", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	// The bundle is written after the in-memory status flips, so polling Get
	// could read it while meta.json still says running (CI saw that as an
	// orphaned row). Wait returns only once the record is on disk.
	waitUntilFinished(t, p, "s1", snap.ID, StatusSucceeded)

	text, truncated, ok := PersistedOutput(sessionDir, snap.ID)
	if !ok {
		t.Fatal("PersistedOutput() found no log")
	}
	if truncated {
		t.Fatal("a small log must not report truncation")
	}
	if !strings.Contains(text, "hello from stub") {
		t.Fatalf("persisted log %q missing the command output", text)
	}

	loaded := LoadPersisted(sessionDir)
	if len(loaded) != 1 {
		t.Fatalf("LoadPersisted() returned %d rows, want 1", len(loaded))
	}
	if loaded[0].Status != StatusSucceeded || loaded[0].Command != "make build" {
		t.Fatalf("persisted snapshot = %+v", loaded[0])
	}
}

func TestProcessIdentityPersistsButStaysOutOfPublicSnapshotJSON(t *testing.T) {
	started := time.Date(2026, 8, 1, 12, 34, 56, 700, time.UTC)
	snap := Snapshot{
		ID:               "bg_1",
		Status:           StatusRunning,
		StartedAt:        started.Add(-time.Second),
		PID:              4242,
		ProcessStartedAt: started,
	}

	persisted, err := marshalPersistedSnapshot(snap)
	if err != nil {
		t.Fatalf("marshalPersistedSnapshot(): %v", err)
	}
	if !strings.Contains(string(persisted), `"process_started_at"`) {
		t.Fatalf("persisted snapshot has no process identity: %s", persisted)
	}
	loaded, err := unmarshalPersistedSnapshot(persisted)
	if err != nil {
		t.Fatalf("unmarshalPersistedSnapshot(): %v", err)
	}
	if !loaded.ProcessStartedAt.Equal(started) {
		t.Fatalf("ProcessStartedAt = %v, want %v", loaded.ProcessStartedAt, started)
	}

	public, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("Marshal(): %v", err)
	}
	if strings.Contains(string(public), "process_started_at") {
		t.Fatalf("public snapshot exposed the private process identity: %s", public)
	}
}

// Unix has no process identity to record, so a bundle written there must look
// exactly the way it did before the field existed - same bytes, not merely the
// same fields. A coddy of either version has to be able to read the other's
// session directory, and an extra key would also start showing up in the HTTP
// task row through the shared type.
func TestASnapshotWithoutAProcessIdentityPersistsAsItAlwaysDid(t *testing.T) {
	snap := Snapshot{
		ID:        "bg_1",
		SessionID: "s1",
		Kind:      KindCommand,
		Command:   "npm run watch",
		Status:    StatusRunning,
		StartedAt: time.Date(2026, 8, 1, 12, 34, 56, 0, time.UTC),
		PID:       4242,
	}

	persisted, err := marshalPersistedSnapshot(snap)
	if err != nil {
		t.Fatalf("marshalPersistedSnapshot(): %v", err)
	}
	before, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent(): %v", err)
	}
	if string(persisted) != string(before) {
		t.Fatalf("persisted record changed shape without an identity to add:\ngot  %s\nwant %s", persisted, before)
	}
}

// A bundle written by a coddy that predates the process identity has a pid and
// no process_started_at. Loading it must leave the identity empty rather than
// invent one, because on Windows an empty identity is what makes the record fail
// closed: the pid is never proven, so it is never offered for reaping and never
// handed to taskkill /T /F. Reading such a record is the one path where "no
// identity" arrives from outside this process, so it is worth pinning.
func TestLoadPersistedLeavesALegacyRecordWithoutAProcessIdentity(t *testing.T) {
	sessionDir := t.TempDir()
	taskDir := filepath.Join(sessionDir, backgroundDirName, "bg_legacy")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	legacy := `{
  "id": "bg_legacy",
  "session_id": "s1",
  "kind": "command",
  "command": "npm run watch",
  "status": "running",
  "started_at": "2026-08-01T12:00:00Z",
  "pid": 4242
}`
	if err := os.WriteFile(filepath.Join(taskDir, metaFileName), []byte(legacy), 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	loaded := LoadPersisted(sessionDir)
	if len(loaded) != 1 {
		t.Fatalf("LoadPersisted() = %+v, want one row", loaded)
	}
	if loaded[0].PID != 4242 {
		t.Fatalf("PID = %d, want the pid the legacy record carries", loaded[0].PID)
	}
	if !loaded[0].ProcessStartedAt.IsZero() {
		t.Fatalf("ProcessStartedAt = %v, want the zero identity a legacy record has", loaded[0].ProcessStartedAt)
	}
}

func TestLoadPersistedMarksInterruptedTasksOrphaned(t *testing.T) {
	sessionDir := t.TempDir()
	taskDir := filepath.Join(sessionDir, backgroundDirName, "bg_7")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	record := Snapshot{
		ID:        "bg_7",
		SessionID: "s1",
		Kind:      KindCommand,
		Command:   "npm run watch",
		Status:    StatusRunning,
		StartedAt: time.Now().Add(-time.Minute),
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("Marshal(): %v", err)
	}
	metaPath := filepath.Join(taskDir, metaFileName)
	if err := os.WriteFile(metaPath, data, 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	loaded := LoadPersisted(sessionDir)
	if len(loaded) != 1 || loaded[0].Status != StatusOrphaned {
		t.Fatalf("LoadPersisted() = %+v, want one orphaned row", loaded)
	}

	// The correction is derived on every read and deliberately NOT written
	// back: the HTTP list polls this, and rewriting would clobber the metadata
	// of tasks still running in this process and race the supervisor's write.
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("ReadFile(): %v", err)
	}
	if strings.Contains(string(raw), string(StatusOrphaned)) {
		t.Fatalf("LoadPersisted() rewrote meta.json: %s", raw)
	}

	again := LoadPersisted(sessionDir)
	if len(again) != 1 || again[0].Status != StatusOrphaned {
		t.Fatalf("second LoadPersisted() = %+v, want one orphaned row", again)
	}
}

func TestDeriveLabel(t *testing.T) {
	cases := []struct {
		name string
		spec Spec
		want string
	}{
		{name: "explicit label wins", spec: Spec{Label: "watcher", Command: "npm run dev"}, want: "watcher"},
		{name: "command becomes the label", spec: Spec{Command: "make build"}, want: "make build"},
		{name: "only the first line is used", spec: Spec{Command: "make build\nmake test"}, want: "make build"},
		{name: "empty command falls back to the kind", spec: Spec{Kind: KindAgent}, want: "agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveLabel(tc.spec); got != tc.want {
				t.Fatalf("deriveLabel() = %q, want %q", got, tc.want)
			}
		})
	}

	long := deriveLabel(Spec{Command: strings.Repeat("x", 200)})
	if len([]rune(long)) != 60 || !strings.HasSuffix(long, "…") {
		t.Fatalf("deriveLabel() for a long command = %q, want a 60-rune elided label", long)
	}
}

func TestStatusFinished(t *testing.T) {
	for _, s := range []Status{StatusQueued, StatusRunning} {
		if s.Finished() {
			t.Fatalf("%q must not be terminal", s)
		}
	}
	for _, s := range []Status{StatusSucceeded, StatusFailed, StatusTimedOut, StatusStopped, StatusOrphaned} {
		if !s.Finished() {
			t.Fatalf("%q must be terminal", s)
		}
	}
}

func TestSetSessionDirKeepsIdsUniqueAcrossRestarts(t *testing.T) {
	sessionDir := t.TempDir()

	first := NewWithRunner(Config{}, &stubRunner{})
	first.SetSessionDir("s1", sessionDir)
	a, err := first.Start(Spec{SessionID: "s1", Command: "one"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	b, err := first.Start(Spec{SessionID: "s1", Command: "two"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	first.StopSession("s1")

	// A fresh process reads the same bundle and must not reuse those ids: the
	// on-disk log and metadata of the earlier run would be overwritten.
	second := NewWithRunner(Config{}, &stubRunner{})
	second.SetSessionDir("s1", sessionDir)
	t.Cleanup(func() { second.StopSession("s1") })
	c, err := second.Start(Spec{SessionID: "s1", Command: "three"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	if c.ID == a.ID || c.ID == b.ID {
		t.Fatalf("restarted pool reused id %q (previous run used %q and %q)", c.ID, a.ID, b.ID)
	}
	if got := highestPersistedTaskNumber(sessionDir); got < 3 {
		t.Fatalf("highestPersistedTaskNumber() = %d, want at least 3", got)
	}
}

func TestHighestPersistedTaskNumberIgnoresForeignDirectories(t *testing.T) {
	sessionDir := t.TempDir()
	root := filepath.Join(sessionDir, backgroundDirName)
	for _, name := range []string{"bg_2", "bg_11", "bg_notanumber", "scratch"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
	}
	if got := highestPersistedTaskNumber(sessionDir); got != 11 {
		t.Fatalf("highestPersistedTaskNumber() = %d, want 11", got)
	}
	if got := highestPersistedTaskNumber(t.TempDir()); got != 0 {
		t.Fatalf("highestPersistedTaskNumber() on an empty bundle = %d, want 0", got)
	}
}

// slowStartRunner delays Start so the admission and drain races have a window
// wide enough for a test to hit deterministically.
type slowStartRunner struct {
	stub  stubRunner
	delay time.Duration
	begun chan struct{}
	once  sync.Once
}

func (r *slowStartRunner) Start(spec Spec, out io.Writer) (Handle, error) {
	r.once.Do(func() { close(r.begun) })
	time.Sleep(r.delay)
	return r.stub.Start(spec, out)
}

func TestPoolAdmissionCountsTasksThatAreStillStarting(t *testing.T) {
	// Regression: admission released the pool lock before the task was
	// registered, so two concurrent Start calls both saw room under a limit of
	// one and the session ended up running two tasks.
	runner := &slowStartRunner{delay: 150 * time.Millisecond, begun: make(chan struct{})}
	p := newTestPool(t, runner, Config{MaxConcurrent: 1})

	errs := make(chan error, 2)
	for i := range 2 {
		go func(i int) {
			_, err := p.Start(Spec{SessionID: "s1", Command: fmt.Sprintf("cmd %d", i)})
			errs <- err
		}(i)
	}

	var accepted, rejected int
	for range 2 {
		if err := <-errs; err == nil {
			accepted++
		} else if errors.Is(err, ErrPoolFull) {
			rejected++
		} else {
			t.Fatalf("Start(): unexpected error %v", err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("accepted=%d rejected=%d, want exactly one of each under a limit of 1", accepted, rejected)
	}
}

func TestStopAllRefusesLaterStartsSoDrainCannotLeakAProcess(t *testing.T) {
	runner := &stubRunner{}
	p := NewWithRunner(Config{}, runner)

	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"}); err != nil {
		t.Fatalf("Start(): %v", err)
	}
	p.SetDraining(true)
	p.StopAll()

	// Drain waits for in-flight turns after stopping tasks, so a turn that
	// reaches Start afterwards must be refused rather than leaving a process
	// nothing will clean up.
	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"}); !errors.Is(err, ErrDraining) {
		t.Fatalf("Start() after StopAll = %v, want ErrDraining", err)
	}
	if got := p.RunningCount("s1"); got != 0 {
		t.Fatalf("RunningCount() after drain = %d, want 0", got)
	}

	// A process that starts serving again reopens the pool.
	p.SetDraining(false)
	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"}); err != nil {
		t.Fatalf("Start() after the pool reopened: %v", err)
	}
	p.StopSession("s1")
}

func TestStopDuringStartStillTerminatesTheProcess(t *testing.T) {
	// A stop that lands while the runner is still starting has no handle to act
	// on; Start must honour the claim once the handle exists.
	runner := &slowStartRunner{delay: 200 * time.Millisecond, begun: make(chan struct{})}
	p := newTestPool(t, runner, Config{})

	started := make(chan Snapshot, 1)
	go func() {
		snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
		if err != nil {
			t.Errorf("Start(): %v", err)
		}
		started <- snap
	}()

	<-runner.begun
	// The task is registered before the runner returns, so it is already
	// addressable by id.
	deadline := time.Now().Add(2 * time.Second)
	var taskID string
	for time.Now().Before(deadline) {
		if rows := p.List("s1"); len(rows) == 1 {
			taskID = rows[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if taskID == "" {
		t.Fatal("task was not registered while its runner was starting")
	}

	stopped, err := p.Stop("s1", taskID)
	if err != nil {
		t.Fatalf("Stop(): %v", err)
	}
	if stopped.Status != StatusStopped {
		t.Fatalf("status = %q, want stopped", stopped.Status)
	}
	<-started
	if h := runner.stub.last(); h == nil || !h.stopped {
		t.Fatal("the started handle was never stopped")
	}
}

func TestNaturalExitIsNotRelabelledByALateStop(t *testing.T) {
	// Regression: Stop checked only "not finished yet", so a process that had
	// already exited successfully could be recorded as stopped.
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "true"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	waitForStatus(t, p, "s1", snap.ID, StatusSucceeded)

	after, err := p.Stop("s1", snap.ID)
	if err != nil {
		t.Fatalf("Stop(): %v", err)
	}
	if after.Status != StatusSucceeded {
		t.Fatalf("status = %q after stopping a finished task, want succeeded", after.Status)
	}
}

func TestConcurrentStopSettlesOnOneOutcome(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	results := make(chan Snapshot, 4)
	for range 4 {
		go func() {
			got, stopErr := p.Stop("s1", snap.ID)
			if stopErr != nil {
				t.Errorf("Stop(): %v", stopErr)
			}
			results <- got
		}()
	}
	for range 4 {
		got := <-results
		if got.Status != StatusStopped {
			t.Fatalf("status = %q, want stopped from every concurrent caller", got.Status)
		}
	}
}

func TestWaitReturnsWhenTheCallerIsCancelled(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, waitErr := p.Wait(ctx, "s1", snap.ID, time.Hour)
		done <- waitErr
	}()

	cancel()
	select {
	case waitErr := <-done:
		if !errors.Is(waitErr, context.Canceled) {
			t.Fatalf("Wait() = %v, want context.Canceled", waitErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait() stayed parked after its caller was cancelled")
	}
}

func TestPersistedOutputReturnsABoundedTail(t *testing.T) {
	sessionDir := t.TempDir()
	taskDir := filepath.Join(sessionDir, backgroundDirName, "bg_1")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	// Larger than the cap, so the reader must not pull the whole file in.
	body := strings.Repeat("a", maxPersistedTailBytes) + "TAIL-MARKER"
	if err := os.WriteFile(filepath.Join(taskDir, outputFileName), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	text, truncated, ok := PersistedOutput(sessionDir, "bg_1")
	if !ok {
		t.Fatal("PersistedOutput() found no log")
	}
	if !truncated {
		t.Fatal("a log past the cap must report truncation")
	}
	if len(text) > maxPersistedTailBytes {
		t.Fatalf("returned %d bytes, want at most %d", len(text), maxPersistedTailBytes)
	}
	if !strings.HasSuffix(text, "TAIL-MARKER") {
		t.Fatal("the returned slice is not the tail of the log")
	}

	if _, _, ok := PersistedOutput(sessionDir, "bg_missing"); ok {
		t.Fatal("PersistedOutput() invented a log for an unknown task")
	}
}

// startDetachedHelper launches a process that leads its own group, standing in
// for what an earlier coddy run left behind, and kills it when the test ends. It
// returns the leader pid and its OS creation time: the survivor probe compares
// that exact identity against the persisted record to tell the process apart
// from a stranger that inherited its pid.
//
// It goes through CommandRunner rather than exec.Command directly so the helper
// is started exactly the way a real task is - host shell, own process group -
// and so these tests run on Windows instead of skipping for want of `sleep`.
func startDetachedHelper(t *testing.T) (int, time.Time) {
	t.Helper()

	handle, err := NewCommandRunner().Start(Spec{Command: helperSleepCommand(t)}, io.Discard)
	if err != nil {
		t.Skipf("cannot start a helper process: %v", err)
	}
	pid := handle.PID()
	// identity is what the platform can prove about this pid, and it is what
	// termination has to be given. Killing the helper is not allowed to lean on
	// the substitute below.
	identity := handle.ProcessStartedAt()

	started := identity
	if started.IsZero() {
		// Unix identifies the process group rather than its creation time and
		// deliberately leaves this value empty. Its probe ignores the fallback.
		started = time.Now()
	}
	go func() { _, _ = handle.Wait() }()
	t.Cleanup(func() { _ = platform.TerminateProcessGroupByPID(pid, identity, time.Second) })
	return pid, started
}

// helperSleepCommand keeps the helper shell-neutral, the same way the background
// task feature steps do.
func helperSleepCommand(t *testing.T) string {
	t.Helper()
	switch kind := platform.CurrentShell().Kind; kind {
	case platform.ShellPwsh, platform.ShellPowerShell:
		return "Start-Sleep -Seconds 600"
	case platform.ShellBash, platform.ShellSh:
		return "sleep 600"
	default:
		t.Skipf("no portable sleep for shell %q", kind)
		return ""
	}
}

func TestSnapshotSilentFor(t *testing.T) {
	start := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)
	wrote := start.Add(10 * time.Second)

	running := Snapshot{Status: StatusRunning, StartedAt: start, LastOutputAt: &wrote}
	if got := running.SilentFor(wrote.Add(90 * time.Second)); got != 90*time.Second {
		t.Fatalf("SilentFor() = %v, want 90s", got)
	}

	// A task that never wrote has no silence to measure against.
	never := Snapshot{Status: StatusRunning, StartedAt: start}
	if got := never.SilentFor(start.Add(time.Hour)); got != 0 {
		t.Fatalf("SilentFor() without output = %v, want 0", got)
	}

	// Neither does a finished one: silence only matters while work is alleged
	// to be happening.
	done := Snapshot{Status: StatusSucceeded, StartedAt: start, LastOutputAt: &wrote}
	if got := done.SilentFor(wrote.Add(time.Hour)); got != 0 {
		t.Fatalf("SilentFor() after finish = %v, want 0", got)
	}
}

func TestRunningTaskRecordsWhenItLastWrote(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	got, err := p.Get("s1", snap.ID)
	if err != nil {
		t.Fatalf("Get(): %v", err)
	}
	if got.LastOutputAt == nil {
		t.Fatal("a task that wrote output must record when it last did")
	}
}

func TestSurvivorsAreOnlyRecordsWithALiveProcess(t *testing.T) {
	sessionDir := t.TempDir()
	p := NewWithRunner(Config{}, &stubRunner{})
	p.SetSessionDir("s1", sessionDir)

	// The probe asks about a process GROUP, and tasks are started with Setpgid
	// so the child leads its own group. The test therefore needs a real group
	// leader, not this process, which usually is not one. Its start time has to
	// be truthful too: the Windows probe rejects a pid whose process was created
	// at a different time from the one the record claims.
	leader, startedAt := startDetachedHelper(t)

	write := func(id string, pid int, status Status) {
		dir := filepath.Join(sessionDir, backgroundDirName, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(): %v", err)
		}
		data, err := marshalPersistedSnapshot(Snapshot{
			ID: id, SessionID: "s1", Kind: KindCommand, Label: id,
			Status: status, StartedAt: startedAt, PID: pid, ProcessStartedAt: startedAt,
		})
		if err != nil {
			t.Fatalf("Marshal(): %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, metaFileName), data, 0o644); err != nil {
			t.Fatalf("WriteFile(): %v", err)
		}
	}

	write("bg_alive", leader, StatusRunning)
	write("bg_nopid", 0, StatusRunning)
	write("bg_finished", leader, StatusSucceeded)

	got := p.Survivors("s1")
	if len(got) != 1 || got[0].ID != "bg_alive" {
		ids := make([]string, 0, len(got))
		for _, s := range got {
			ids = append(ids, s.ID)
		}
		t.Fatalf("Survivors() = %v, want only bg_alive", ids)
	}
}

func TestSurvivorsIgnoreTasksThisPoolAlreadyOwns(t *testing.T) {
	sessionDir := t.TempDir()
	runner := &stubRunner{}
	p := NewWithRunner(Config{}, runner)
	p.SetSessionDir("s1", sessionDir)
	t.Cleanup(func() { p.StopSession("s1") })

	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"}); err != nil {
		t.Fatalf("Start(): %v", err)
	}

	// A task the pool is supervising is not a survivor, even though its record
	// is on disk: background_stop already reaches it.
	if got := p.Survivors("s1"); len(got) != 0 {
		t.Fatalf("Survivors() = %d, want none while the pool owns the task", len(got))
	}
}

func TestStopReachesASurvivorByItsRecordedGroup(t *testing.T) {
	sessionDir := t.TempDir()
	p := NewWithRunner(Config{}, &stubRunner{})
	p.SetSessionDir("s1", sessionDir)

	// A real process this pool never started, in its own group, standing in for
	// what an earlier coddy left behind.
	pid, startedAt := startDetachedHelper(t)

	dir := filepath.Join(sessionDir, backgroundDirName, "bg_left")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	data, _ := marshalPersistedSnapshot(Snapshot{
		ID: "bg_left", SessionID: "s1", Kind: KindCommand, Label: "sleep 600",
		Status: StatusRunning, StartedAt: startedAt, PID: pid, ProcessStartedAt: startedAt,
	})
	if err := os.WriteFile(filepath.Join(dir, metaFileName), data, 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	got, err := p.Stop("s1", "bg_left")
	if err != nil {
		t.Fatalf("Stop(): %v", err)
	}
	if got.Status != StatusStopped {
		t.Fatalf("status = %q, want stopped", got.Status)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !platform.ProcessGroupAlive(pid, startedAt) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the survivor process group is still alive after Stop")
}

func TestReapSurvivorsKillsAndRecordsThem(t *testing.T) {
	sessionDir := t.TempDir()
	p := NewWithRunner(Config{}, &stubRunner{})
	p.SetSessionDir("s1", sessionDir)

	pid, startedAt := startDetachedHelper(t)

	dir := filepath.Join(sessionDir, backgroundDirName, "bg_left")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	data, _ := marshalPersistedSnapshot(Snapshot{
		ID: "bg_left", SessionID: "s1", Kind: KindCommand, Label: "sleep 600",
		Status: StatusRunning, StartedAt: startedAt, PID: pid, ProcessStartedAt: startedAt,
	})
	if err := os.WriteFile(filepath.Join(dir, metaFileName), data, 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	reaped := p.ReapSurvivors("s1")
	if len(reaped) != 1 || reaped[0].ID != "bg_left" {
		t.Fatalf("ReapSurvivors() = %+v, want one row", reaped)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && platform.ProcessGroupAlive(pid, startedAt) {
		time.Sleep(20 * time.Millisecond)
	}
	if platform.ProcessGroupAlive(pid, startedAt) {
		t.Fatal("the reaped process group is still alive")
	}

	// The record is rewritten, so a second call does not offer the same kill.
	if got := p.Survivors("s1"); len(got) != 0 {
		t.Fatalf("Survivors() after reaping = %+v, want none", got)
	}
	if got := p.ReapSurvivors("s1"); len(got) != 0 {
		t.Fatalf("ReapSurvivors() twice = %+v, want none the second time", got)
	}
}

func TestSurvivorsRefuseFinishedRecordsBecausePidsGetReused(t *testing.T) {
	sessionDir := t.TempDir()
	p := NewWithRunner(Config{}, &stubRunner{})
	p.SetSessionDir("s1", sessionDir)

	// A task that finished normally leaves a stale pid behind. The OS reuses
	// pids, so that number may now belong to something else entirely; offering
	// it for killing would hand the agent a stranger's process.
	leader, startedAt := startDetachedHelper(t)
	dir := filepath.Join(sessionDir, backgroundDirName, "bg_done")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	data, _ := marshalPersistedSnapshot(Snapshot{
		ID: "bg_done", SessionID: "s1", Kind: KindCommand, Label: "echo hi",
		Status: StatusSucceeded, StartedAt: startedAt, PID: leader, ProcessStartedAt: startedAt,
	})
	if err := os.WriteFile(filepath.Join(dir, metaFileName), data, 0o644); err != nil {
		t.Fatalf("WriteFile(): %v", err)
	}

	if got := p.Survivors("s1"); len(got) != 0 {
		t.Fatalf("Survivors() = %+v, want none for a finished record", got)
	}
	if got := p.ReapSurvivors("s1"); len(got) != 0 {
		t.Fatalf("ReapSurvivors() = %+v, want none for a finished record", got)
	}
	if !platform.ProcessGroupAlive(leader, startedAt) {
		t.Fatal("a finished record must not get an unrelated process killed")
	}
}

// TestLaunchHandsTheAssignedIDToTheCallback pins the ordering a nested-agent
// runner depends on: the pool admits the spec, assigns the task id, and only
// then calls back, so the callback can record that id in whatever it creates
// before the work starts.
func TestLaunchHandsTheAssignedIDToTheCallback(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })

	var seenID string
	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID: "s",
		Kind:      KindAgent,
		Label:     "agent reviewer: check the diff",
		Agent:     &AgentInfo{Name: "reviewer"},
	}, func(taskID string, out io.Writer) (Handle, error) {
		seenID = taskID
		h.out = out
		_, _ = io.WriteString(out, "child started\n")
		return h, nil
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if seenID == "" || seenID != snap.ID {
		t.Fatalf("callback saw id %q, snapshot has %q", seenID, snap.ID)
	}
	if snap.Kind != KindAgent || snap.Agent == nil || snap.Agent.Name != "reviewer" {
		t.Fatalf("agent identity lost on the snapshot: %+v", snap)
	}
	if snap.PID != 0 {
		t.Fatalf("an agent task must not carry a pid, got %d", snap.PID)
	}

	h.finish(0)
	final, err := pool.Wait(context.Background(), "s", snap.ID, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if final.Status != StatusSucceeded {
		t.Fatalf("status = %q, want succeeded", final.Status)
	}
	text, _, _ := pool.Output("s", snap.ID, 0)
	if !strings.Contains(text, "child started") {
		t.Fatalf("callback output missing from the sink: %q", text)
	}
}

// An agent run reports what its model calls spent while it runs; the row carries the
// latest figures, a snapshot taken earlier keeps its own, and the record the bundle
// keeps after the run ends has the final ones.
func TestAgentUsageFollowsTheRunIntoTheRecord(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	dir := t.TempDir()
	pool.SetSessionDir("s", dir)
	t.Cleanup(func() { pool.StopSession("s") })

	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID: "s",
		Kind:      KindAgent,
		Agent:     &AgentInfo{Name: "reviewer", Model: "rpa/qwen3.6-35b-a3b"},
	}, func(_ string, out io.Writer) (Handle, error) {
		h.out = out
		return h, nil
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if snap.Agent.Model != "rpa/qwen3.6-35b-a3b" {
		t.Fatalf("model lost on the snapshot: %+v", snap.Agent)
	}

	if !pool.SetAgentUsage("s", snap.ID, 1200, 80) {
		t.Fatal("SetAgentUsage did not find the running task")
	}
	mid, _ := pool.Get("s", snap.ID)
	if mid.Agent.InputTokens != 1200 || mid.Agent.OutputTokens != 80 {
		t.Fatalf("usage = %+v", mid.Agent)
	}
	pool.SetAgentUsage("s", snap.ID, 2600, 190)
	if mid.Agent.InputTokens != 1200 {
		t.Fatalf("an earlier snapshot changed under its reader: %+v", mid.Agent)
	}

	h.finish(0)
	if _, err := pool.Wait(context.Background(), "s", snap.ID, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	var recorded *Snapshot
	for _, row := range LoadPersisted(dir) {
		if row.ID == snap.ID {
			recorded = &row
		}
	}
	if recorded == nil || recorded.Agent == nil {
		t.Fatalf("no record for %s", snap.ID)
	}
	if recorded.Agent.Model != "rpa/qwen3.6-35b-a3b" || recorded.Agent.InputTokens != 2600 || recorded.Agent.OutputTokens != 190 {
		t.Fatalf("record = %+v", recorded.Agent)
	}

	if pool.SetAgentUsage("s", "bg_missing", 1, 1) {
		t.Fatal("SetAgentUsage reported a task that does not exist")
	}
}

// A running child reports its usage while the model starts more work in the
// same session, and admission counts that session's tasks, reading every row
// as it goes. The row's agent info is what SetAgentUsage replaces, so the
// count has to read it under the row's lock. The race detector is what fails
// here (make test-race); without it the test only checks the count.
func TestAgentUsageUpdatesDoNotRaceAdmission(t *testing.T) {
	pool := NewWithRunner(Config{MaxConcurrent: 64}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })

	child, err := pool.Launch(Spec{SessionID: "s", Kind: KindAgent, Agent: &AgentInfo{Name: "reviewer"}},
		func(string, io.Writer) (Handle, error) { return &stubHandle{release: make(chan struct{})}, nil })
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	stop := make(chan struct{})
	var reporter sync.WaitGroup
	reporter.Add(1)
	go func() {
		defer reporter.Done()
		for tokens := 0; ; tokens++ {
			select {
			case <-stop:
				return
			default:
			}
			pool.SetAgentUsage("s", child.ID, tokens, tokens)
		}
	}()

	const more = 20
	for i := range more {
		if _, err := pool.Launch(Spec{SessionID: "s", Kind: KindAgent, Label: fmt.Sprintf("task %d", i)},
			func(string, io.Writer) (Handle, error) { return &stubHandle{release: make(chan struct{})}, nil }); err != nil {
			t.Fatalf("Launch %d: %v", i, err)
		}
	}
	close(stop)
	reporter.Wait()

	if got := pool.RunningCount("s"); got != more+1 {
		t.Fatalf("RunningCount = %d, want %d", got, more+1)
	}
}

func TestLaunchRefusalNeverInvokesTheCallback(t *testing.T) {
	pool := NewWithRunner(Config{MaxConcurrent: 1}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })

	first := &stubHandle{release: make(chan struct{})}
	if _, err := pool.Launch(Spec{SessionID: "s", Kind: KindAgent, Label: "one"}, func(string, io.Writer) (Handle, error) {
		return first, nil
	}); err != nil {
		t.Fatalf("first launch: %v", err)
	}

	called := false
	_, err := pool.Launch(Spec{SessionID: "s", Kind: KindAgent, Label: "two"}, func(string, io.Writer) (Handle, error) {
		called = true
		return &stubHandle{release: make(chan struct{})}, nil
	})
	if !errors.Is(err, ErrPoolFull) {
		t.Fatalf("second launch error = %v, want ErrPoolFull", err)
	}
	if called {
		t.Fatal("a refused launch must not run the callback: the caller still owns nothing")
	}
	first.finish(0)
}

func TestLaunchCallbackFailureIsRecordedAsAFailedTask(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	snap, err := pool.Launch(Spec{SessionID: "s", Kind: KindAgent, Label: "broken"}, func(string, io.Writer) (Handle, error) {
		return nil, errors.New("child session could not be created")
	})
	if err == nil {
		t.Fatal("expected the callback error to surface")
	}
	if snap.Status != StatusFailed || !strings.Contains(snap.Error, "could not be created") {
		t.Fatalf("snapshot = %+v, want a failed task carrying the error", snap)
	}
}

func TestLaunchKeepsNotifyAndTimeoutFromTheSpec(t *testing.T) {
	// Launch starts fresh work: the caller's timeout and notify choice are
	// honoured verbatim, and the estimate rule applies when unset.
	pool := NewWithRunner(Config{}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })
	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID:       "s",
		Kind:            KindAgent,
		Label:           "notify",
		NotifyOnFinish:  true,
		ExpectedSeconds: 10,
	}, func(string, io.Writer) (Handle, error) { return h, nil })
	if err != nil {
		t.Fatal(err)
	}
	if !snap.NotifyOnFinish {
		t.Fatal("Launch must keep notify_on_finish")
	}
	if snap.TimeoutSeconds != minEstimatedTimeoutSeconds {
		t.Fatalf("timeout = %d, want the estimate floor %d", snap.TimeoutSeconds, minEstimatedTimeoutSeconds)
	}
	h.finish(0)
}

func TestAdoptKeepsNotifyOnFinish(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Adopt(Spec{SessionID: "s", Command: "build", NotifyOnFinish: true}, func(io.Writer) (Handle, error) {
		return h, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !snap.NotifyOnFinish {
		t.Fatal("adopted work lost its requested wake")
	}
	h.finish(0)
	if _, err := pool.Wait(context.Background(), "s", snap.ID, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestAcknowledgedResultIsNotPendingForWake(t *testing.T) {
	runner := &stubRunner{}
	pool := NewWithRunner(Config{}, runner)
	snap, err := pool.Start(Spec{SessionID: "s", Command: "build", NotifyOnFinish: true})
	if err != nil {
		t.Fatal(err)
	}
	runner.last().finish(0)
	if _, err := pool.Wait(context.Background(), "s", snap.ID, time.Second); err != nil {
		t.Fatal(err)
	}
	if !pool.WakePending("s", snap.ID) {
		t.Fatal("unread completed result should still wake")
	}
	if err := pool.AcknowledgeResult("s", snap.ID); err != nil {
		t.Fatal(err)
	}
	if pool.WakePending("s", snap.ID) {
		t.Fatal("a result already collected should not wake")
	}
}

func TestAgentIdentityPersistsWithTheTaskRecord(t *testing.T) {
	dir := t.TempDir()
	pool := NewWithRunner(Config{}, &stubRunner{})
	pool.SetSessionDir("s", dir)
	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID: "s",
		Kind:      KindAgent,
		Label:     "agent explore: map the tree",
		Agent:     &AgentInfo{Name: "explore", SessionID: "sess_abc"},
	}, func(string, io.Writer) (Handle, error) { return h, nil })
	if err != nil {
		t.Fatal(err)
	}
	h.finish(0)
	if _, err := pool.Wait(context.Background(), "s", snap.ID, 2*time.Second); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, backgroundDirName, snap.ID, metaFileName))
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]interface{}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	agent, _ := record["agent"].(map[string]interface{})
	if agent["name"] != "explore" || agent["session_id"] != "sess_abc" {
		t.Fatalf("persisted agent identity = %v", record["agent"])
	}
	if record["kind"] != "agent" {
		t.Fatalf("kind = %v, want agent", record["kind"])
	}

	// A command record carries no agent object at all.
	loaded := LoadPersisted(dir)
	if len(loaded) != 1 || loaded[0].Agent == nil || loaded[0].Agent.SessionID != "sess_abc" {
		t.Fatalf("LoadPersisted lost the agent identity: %+v", loaded)
	}
}

func TestDeriveLabelForAnAgentTask(t *testing.T) {
	got := deriveLabel(Spec{Kind: KindAgent, Agent: &AgentInfo{Name: "reviewer"}})
	if got != "agent reviewer" {
		t.Fatalf("label = %q, want %q", got, "agent reviewer")
	}
	if got := deriveLabel(Spec{Kind: KindAgent}); got != "agent" {
		t.Fatalf("label without a name = %q, want %q", got, "agent")
	}
}

// --- system tasks: admitted past the per-session cap, never counted, removable one by one ---

func systemAgentSpec(sessionID string) Spec {
	return Spec{
		SessionID: sessionID,
		Kind:      KindAgent,
		Label:     "memory: what did we decide",
		Agent:     &AgentInfo{Name: "memory", SessionID: "sess_mem", System: true},
	}
}

func TestSystemTasksAreAdmittedPastThePerSessionCapAndNotCounted(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{MaxConcurrent: 1})

	first, err := p.Start(Spec{SessionID: "s1", Command: "sleep 1"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	// The model's slot is taken; a system task is admitted anyway.
	sysHandle := &stubHandle{release: make(chan struct{})}
	sys, err := p.Launch(systemAgentSpec("s1"), func(string, io.Writer) (Handle, error) { return sysHandle, nil })
	if err != nil {
		t.Fatalf("a system task must be admitted past the per-session cap, got %v", err)
	}
	if !sys.SystemTask() {
		t.Fatal("the snapshot of a system task must say so")
	}
	// A second model task is still refused: the system task did not free the slot.
	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 2"}); !errors.Is(err, ErrPoolFull) {
		t.Fatalf("second model task: err = %v, want ErrPoolFull", err)
	}
	if got := p.RunningCount("s1"); got != 1 {
		t.Fatalf("RunningCount = %d, want 1 (the system task is not the model's)", got)
	}
	// With the model's task done, a new one is admitted while the system task still runs.
	runner.last().finish(0)
	waitForStatus(t, p, "s1", first.ID, StatusSucceeded)
	if _, err := p.Start(Spec{SessionID: "s1", Command: "sleep 3"}); err != nil {
		t.Fatalf("a model task must be admitted while only a system task runs, got %v", err)
	}
	sysHandle.finish(0)
	waitForStatus(t, p, "s1", sys.ID, StatusSucceeded)
}

// A scrape counts the work in flight in every session, by kind and status. The
// runtime's own tasks are not the model's and a finished task is no work in
// flight, so neither is counted.
func TestCountUnfinishedSkipsSystemTasks(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{MaxConcurrent: 4})
	t.Cleanup(func() { p.StopSession("s2") })
	if got := p.CountUnfinished(); len(got) != 0 {
		t.Fatalf("CountUnfinished() on an empty pool = %v, want nothing", got)
	}

	done, err := p.Start(Spec{SessionID: "s1", Command: "finishes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	for _, spec := range []Spec{{SessionID: "s1", Command: "runs"}, {SessionID: "s2", Command: "runs too"}} {
		if _, err := p.Start(spec); err != nil {
			t.Fatalf("Start(): %v", err)
		}
	}
	held := func(string, io.Writer) (Handle, error) { return &stubHandle{release: make(chan struct{})}, nil }
	if _, err := p.Launch(Spec{SessionID: "s2", Kind: KindAgent, Label: "explore", Agent: &AgentInfo{Name: "explore"}}, held); err != nil {
		t.Fatalf("Launch(): %v", err)
	}
	if _, err := p.Launch(systemAgentSpec("s1"), held); err != nil {
		t.Fatalf("Launch(): %v", err)
	}
	runner.handles[0].finish(0)
	waitForStatus(t, p, "s1", done.ID, StatusSucceeded)

	want := map[Kind]map[Status]int{KindCommand: {StatusRunning: 2}, KindAgent: {StatusRunning: 1}}
	if got := p.CountUnfinished(); !reflect.DeepEqual(got, want) {
		t.Fatalf("CountUnfinished() = %v, want %v", got, want)
	}
}

func TestSystemFlagPersistsWithTheTaskRecord(t *testing.T) {
	dir := t.TempDir()
	pool := NewWithRunner(Config{}, &stubRunner{})
	pool.SetSessionDir("s", dir)
	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(systemAgentSpec("s"), func(string, io.Writer) (Handle, error) { return h, nil })
	if err != nil {
		t.Fatal(err)
	}
	h.finish(0)
	if _, err := pool.Wait(context.Background(), "s", snap.ID, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, backgroundDirName, snap.ID, metaFileName))
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]interface{}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	agent, _ := record["agent"].(map[string]interface{})
	if agent["system"] != true || agent["name"] != "memory" {
		t.Fatalf("persisted agent identity = %v, want the system flag and the name", record["agent"])
	}
	loaded := LoadPersisted(dir)
	if len(loaded) != 1 || !loaded[0].SystemTask() {
		t.Fatalf("LoadPersisted lost the system flag: %+v", loaded)
	}
}

// A note written after the task settled still reaches the record on disk:
// the sink reopens its mirror for that write.
func TestOutputSinkWritesAfterCloseReachTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), outputFileName)
	sink := NewOutputSink(0)
	if err := sink.AttachFile(path); err != nil {
		t.Fatal(err)
	}
	_, _ = sink.Write([]byte("while running\n"))
	sink.Close()
	_, _ = sink.Write([]byte("report delivered to the turn (first request)\n"))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "while running\nreport delivered to the turn (first request)\n" {
		t.Fatalf("file = %q", string(data))
	}
	if !strings.Contains(sink.Text(), "report delivered") {
		t.Fatal("the in-memory window must carry the late line too")
	}
}

// Retention of scheduled runs removes one finished task at a time, in memory
// and on disk, while the rest of the session's history stays.
func TestForgetDropsAFinishedTaskFromMemoryAndDisk(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	sessionDir := t.TempDir()
	p.SetSessionDir("s1", sessionDir)

	first, err := p.Start(Spec{SessionID: "s1", Command: "make build", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	waitUntilFinished(t, p, "s1", first.ID, StatusSucceeded)
	second, err := p.Start(Spec{SessionID: "s1", Command: "make test", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	waitUntilFinished(t, p, "s1", second.ID, StatusSucceeded)

	if err := p.Forget("s1", first.ID); err != nil {
		t.Fatalf("Forget(): %v", err)
	}
	if _, err := p.Get("s1", first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("forgotten task still answers: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sessionDir, backgroundDirName, first.ID)); !os.IsNotExist(err) {
		t.Fatalf("task dir must be gone, stat err = %v", err)
	}
	if got := p.List("s1"); len(got) != 1 || got[0].ID != second.ID {
		t.Fatalf("the other task must stay listed, got %+v", got)
	}
	if loaded := LoadPersisted(sessionDir); len(loaded) != 1 || loaded[0].ID != second.ID {
		t.Fatalf("persisted records = %+v, want only %s", loaded, second.ID)
	}
	if err := p.Forget("s1", first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Forget must report not found, got %v", err)
	}
}

func TestForgetRefusesARunningTask(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if err := p.Forget("s1", snap.ID); !errors.Is(err, ErrTaskRunning) {
		t.Fatalf("Forget on a running task = %v, want ErrTaskRunning", err)
	}
	if _, err := p.Get("s1", snap.ID); err != nil {
		t.Fatalf("the running task must still be there: %v", err)
	}
}

// A record left by an earlier process is part of the same history, so the
// sweep reaches it through the bundle even though this pool never ran it.
func TestForgetReachesARecordOfAnEarlierProcess(t *testing.T) {
	p := newTestPool(t, &stubRunner{}, Config{})
	sessionDir := t.TempDir()
	p.SetSessionDir("s1", sessionDir)
	dir := filepath.Join(sessionDir, backgroundDirName, "bg_9")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	finished := time.Now().Add(-time.Hour)
	data, _ := json.Marshal(Snapshot{ID: "bg_9", SessionID: "s1", Kind: KindAgent, Status: StatusSucceeded, StartedAt: finished.Add(-time.Minute), FinishedAt: &finished})
	if err := os.WriteFile(filepath.Join(dir, metaFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := p.Forget("s1", "bg_9"); err != nil {
		t.Fatalf("Forget(): %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("persisted task dir must be gone, stat err = %v", err)
	}
}

// A retired session takes its finished tasks out of the pool's memory; the
// records stay in the bundle, where a later read finds them as it finds the
// records of an earlier process.
func TestReleaseSessionDropsFinishedTasksFromMemoryAndKeepsTheRecords(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	sessionDir := t.TempDir()
	p.SetSessionDir("s1", sessionDir)

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make build", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(0)
	waitUntilFinished(t, p, "s1", snap.ID, StatusSucceeded)

	p.ReleaseSession("s1")
	if got := p.List("s1"); len(got) != 0 {
		t.Fatalf("released session still lists %d tasks", len(got))
	}
	if _, err := p.Get("s1", snap.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("released task must be gone from memory, got %v", err)
	}
	loaded := LoadPersisted(sessionDir)
	if len(loaded) != 1 || loaded[0].ID != snap.ID || loaded[0].Status != StatusSucceeded {
		t.Fatalf("the record must stay on disk as finished, got %+v", loaded)
	}
	// The next task of the session numbers past what the bundle holds, so the
	// released record is never overwritten.
	p.SetSessionDir("s1", sessionDir)
	next, err := p.Start(Spec{SessionID: "s1", Command: "make test", Label: "writes"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	if next.ID == snap.ID {
		t.Fatalf("a new task reused the released id %s", snap.ID)
	}
	runner.last().finish(0)
	waitUntilFinished(t, p, "s1", next.ID, StatusSucceeded)
	if loaded := LoadPersisted(sessionDir); len(loaded) != 2 {
		t.Fatalf("both records must be on disk, got %d", len(loaded))
	}
}

func TestReleaseSessionLeavesARunningTaskAlone(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	snap, err := p.Start(Spec{SessionID: "s1", Command: "sleep 600"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	p.ReleaseSession("s1")
	if _, err := p.Get("s1", snap.ID); err != nil {
		t.Fatalf("a running task must survive a release: %v", err)
	}
}

// writePersistedTask puts one task record, and optionally its log, into a session
// bundle the way an earlier process left it.
func writePersistedTask(t *testing.T, sessionDir string, record Snapshot, output string) {
	t.Helper()
	taskDir := filepath.Join(sessionDir, backgroundDirName, record.ID)
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("Marshal(): %v", err)
	}
	if err := os.WriteFile(filepath.Join(taskDir, metaFileName), data, 0o644); err != nil {
		t.Fatalf("WriteFile(meta): %v", err)
	}
	if output != "" {
		if err := os.WriteFile(filepath.Join(taskDir, outputFileName), []byte(output), 0o644); err != nil {
			t.Fatalf("WriteFile(output): %v", err)
		}
	}
}

func TestSessionTasksMergesTheBundleOfAnEarlierProcessUnderTheLivePool(t *testing.T) {
	sessionDir := t.TempDir()
	// What an earlier coddy left behind: a finished task and one it died under. They
	// are in the bundle before the pool learns the directory, which is how it knows
	// to number its own tasks past them.
	ended := time.Now().Add(-59 * time.Minute)
	writePersistedTask(t, sessionDir, Snapshot{ID: "bg_1", SessionID: "old", Kind: KindCommand, Command: "go build ./...",
		Status: StatusSucceeded, StartedAt: time.Now().Add(-time.Hour), FinishedAt: &ended}, "built\n")
	writePersistedTask(t, sessionDir, Snapshot{ID: "bg_2", SessionID: "old", Kind: KindCommand, Command: "npm run watch",
		Status: StatusRunning, StartedAt: time.Now().Add(-time.Hour)}, "")
	p := newTestPool(t, &stubRunner{}, Config{MaxConcurrent: 4})
	p.SetSessionDir("s1", sessionDir)

	live, err := p.Start(Spec{SessionID: "s1", Command: "make test"})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}

	rows := p.SessionTasks("s1", sessionDir)
	byID := map[string]Snapshot{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if len(rows) != 3 {
		t.Fatalf("SessionTasks() = %d rows, want the live task and the two recorded ones: %+v", len(rows), rows)
	}
	if byID[live.ID].Status.Finished() {
		t.Fatalf("the live task reads %q", byID[live.ID].Status)
	}
	if byID["bg_1"].Status != StatusSucceeded || byID["bg_2"].Status != StatusOrphaned {
		t.Fatalf("recorded rows = %q / %q, want succeeded / orphaned", byID["bg_1"].Status, byID["bg_2"].Status)
	}
	// A recorded row belongs to the session it is read for, whatever id the
	// bundle was written under.
	if byID["bg_1"].SessionID != "s1" {
		t.Fatalf("recorded row session = %q, want s1", byID["bg_1"].SessionID)
	}
	// The live pool wins: its own record on disk is not listed a second time.
	seen := 0
	for _, row := range rows {
		if row.ID == live.ID {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("the live task is listed %d times", seen)
	}
}

func TestSessionTaskOutputFallsBackToTheRecordedLog(t *testing.T) {
	sessionDir := t.TempDir()
	p := newTestPool(t, &stubRunner{}, Config{MaxConcurrent: 4})
	p.SetSessionDir("s1", sessionDir)
	ended := time.Now().Add(-59 * time.Minute)
	writePersistedTask(t, sessionDir, Snapshot{ID: "bg_9", SessionID: "old", Kind: KindCommand, Command: "go vet ./...",
		Status: StatusFailed, StartedAt: time.Now().Add(-time.Hour), FinishedAt: &ended},
		"line 1\nline 2\nline 3\n")

	output, snap, err := p.SessionTaskOutput("s1", sessionDir, "bg_9", 2)
	if err != nil {
		t.Fatalf("SessionTaskOutput(): %v", err)
	}
	if output != "line 2\nline 3" {
		t.Fatalf("output = %q, want the last two lines", output)
	}
	if snap.Status != StatusFailed || snap.SessionID != "s1" {
		t.Fatalf("snapshot = %+v", snap)
	}

	if _, _, err := p.SessionTaskOutput("s1", sessionDir, "bg_missing", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a task neither the pool nor the bundle knows = %v, want ErrNotFound", err)
	}
}

func TestCanWakeReportsWhetherAWakeWatcherIsSubscribed(t *testing.T) {
	pool := newTestPool(t, &stubRunner{}, Config{})
	if pool.CanWake() {
		t.Fatal("a fresh pool has nothing that could wake an agent")
	}

	pool.SubscribeKeyed(WakeWatcherKey, func(Snapshot) {})
	if !pool.CanWake() {
		t.Fatal("a subscribed wake watcher must be visible to CanWake")
	}

	// The tasks panel and the persistence hook subscribe too, and neither of
	// them can start a turn: only the wake key counts.
	pool.SubscribeKeyed(WakeWatcherKey, nil)
	pool.Subscribe(func(Snapshot) {})
	pool.SubscribeKeyed("some.other.watcher", func(Snapshot) {})
	if pool.CanWake() {
		t.Fatal("an ordinary watcher must not read as a wake watcher")
	}
}

// A task whose outcome started a turn is marked as having woken the agent. The
// mark is on the snapshot and in the record, so the Tasks panel and /tasks keep
// the bell on it after a restart, and it is set without a notification: the
// wake watcher would read a finished task arriving again as a second outcome.
func TestMarkWokeAgentRecordsTheWakeWithoutNotifying(t *testing.T) {
	runner := &stubRunner{}
	p := newTestPool(t, runner, Config{})
	sessionDir := t.TempDir()
	p.SetSessionDir("s1", sessionDir)

	// The watcher is there before the task ends: the supervisor releases Wait
	// before it notifies, so a watcher subscribed after Wait could still catch
	// the finish, carrying whatever the task says by then.
	var mu sync.Mutex
	var notified []Snapshot
	finishSeen := make(chan struct{})
	var finishOnce sync.Once
	p.Subscribe(func(s Snapshot) {
		mu.Lock()
		notified = append(notified, s)
		mu.Unlock()
		if s.Status == StatusFailed {
			finishOnce.Do(func() { close(finishSeen) })
		}
	})

	snap, err := p.Start(Spec{SessionID: "s1", Command: "make test", NotifyOnFinish: true})
	if err != nil {
		t.Fatalf("Start(): %v", err)
	}
	runner.last().finish(2)
	if done := waitUntilFinished(t, p, "s1", snap.ID, StatusFailed); done.WokeAgent {
		t.Fatal("a task that has woken nobody yet reads as having woken the agent")
	}
	select {
	case <-finishSeen:
	case <-time.After(3 * time.Second):
		t.Fatal("the finish never reached the watcher")
	}
	mu.Lock()
	notified = nil
	mu.Unlock()

	// Another session's ids and ids nobody knows are no business of this one.
	p.MarkWokeAgent("s2", snap.ID)
	if got, _ := p.Get("s1", snap.ID); got.WokeAgent {
		t.Fatal("a mark for another session landed on this session's task")
	}
	p.MarkWokeAgent("s1", "bg_missing", snap.ID)

	got, err := p.Get("s1", snap.ID)
	if err != nil || !got.WokeAgent {
		t.Fatalf("Get() after the mark = %+v, %v, want WokeAgent", got, err)
	}
	loaded := LoadPersisted(sessionDir)
	if len(loaded) != 1 || !loaded[0].WokeAgent {
		t.Fatalf("LoadPersisted() = %+v, want the record to keep the mark", loaded)
	}
	raw, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"woke_agent":true`) {
		t.Fatalf("snapshot JSON = %s, %v, want woke_agent", raw, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notified) != 0 {
		t.Fatalf("the mark notified the watchers: %+v", notified)
	}
}

func TestServerTaskRunsUntilStoppedAndCarriesItsURL(t *testing.T) {
	pool := NewWithRunner(Config{DefaultTimeoutSeconds: 1, MaxTimeoutSeconds: 1}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })

	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID: "s",
		Kind:      KindServer,
		URL:       "http://127.0.0.1:4321/",
		NoTimeout: true,
	}, func(string, io.Writer) (Handle, error) { return h, nil })
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if snap.Kind != KindServer || snap.URL != "http://127.0.0.1:4321/" {
		t.Fatalf("server identity lost on the snapshot: %+v", snap)
	}
	if snap.Label != snap.URL {
		t.Fatalf("label = %q, want the url", snap.Label)
	}
	if snap.TimeoutSeconds != 0 {
		t.Fatalf("timeout = %d, want 0 (until stopped)", snap.TimeoutSeconds)
	}

	// The configured ceiling is one second; a server must outlive it.
	still, err := pool.Wait(context.Background(), "s", snap.ID, 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != StatusRunning {
		t.Fatalf("status after the ceiling = %q, want running", still.Status)
	}

	stopped, err := pool.Stop("s", snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != StatusStopped {
		t.Fatalf("status = %q, want stopped", stopped.Status)
	}
}

func TestServerTaskWithATimeoutEndsAsTimedOut(t *testing.T) {
	pool := NewWithRunner(Config{}, &stubRunner{})
	t.Cleanup(func() { pool.StopSession("s") })

	h := &stubHandle{release: make(chan struct{})}
	snap, err := pool.Launch(Spec{
		SessionID:      "s",
		Kind:           KindServer,
		URL:            "http://127.0.0.1:4321/",
		NoTimeout:      true,
		TimeoutSeconds: 1,
	}, func(string, io.Writer) (Handle, error) { return h, nil })
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	final, err := pool.Wait(context.Background(), "s", snap.ID, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if final.Status != StatusTimedOut {
		t.Fatalf("status = %q, want timed_out", final.Status)
	}
}
