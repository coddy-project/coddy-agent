package bgtask

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// Defaults used when the configuration leaves a knob unset.
const (
	defaultMaxConcurrent      = 20
	defaultTimeoutSeconds     = 900
	defaultMaxTimeoutSeconds  = 3600
	defaultOutputBufferBytes  = 256 * 1024
	defaultStopGrace          = 3 * time.Second
	timeoutEstimateMultiplier = 3
	// minEstimatedTimeoutSeconds keeps an estimate-derived timeout from being so
	// tight that a slightly slow command is killed for no good reason.
	minEstimatedTimeoutSeconds = 60
	// maxClockTimeoutSeconds is the largest timeout a time.Duration can still
	// hold: a limit the caller named past it would wrap the timer into no
	// limit at all, so it is clamped rather than honoured verbatim.
	maxClockTimeoutSeconds = int(math.MaxInt64 / int64(time.Second))
)

// ErrPoolFull is returned when a session already runs its maximum number of
// concurrent tasks.
var ErrPoolFull = errors.New("background task pool is full for this session")

// ErrNotFound is returned when a task id is unknown to the pool.
var ErrNotFound = errors.New("background task not found")

// ErrDraining is returned once the process is shutting down, so a turn racing
// drain cannot start work nothing will clean up.
var ErrDraining = errors.New("background task pool is shutting down")

// ErrTaskRunning is returned by Forget for a task that has not finished.
var ErrTaskRunning = errors.New("background task is still running")

// Config bounds what the pool will accept.
type Config struct {
	// MaxConcurrent is how many tasks one session may run at once.
	MaxConcurrent int
	// DefaultTimeoutSeconds applies when neither the caller nor the estimate
	// implies a limit.
	DefaultTimeoutSeconds int
	// MaxTimeoutSeconds caps whatever the caller or the estimate asked for.
	MaxTimeoutSeconds int
	// OutputBufferBytes is the in-memory output window per task.
	OutputBufferBytes int
}

func (c Config) normalised() Config {
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConcurrent
	}
	if c.DefaultTimeoutSeconds <= 0 {
		c.DefaultTimeoutSeconds = defaultTimeoutSeconds
	}
	if c.MaxTimeoutSeconds <= 0 {
		c.MaxTimeoutSeconds = defaultMaxTimeoutSeconds
	}
	if c.DefaultTimeoutSeconds > c.MaxTimeoutSeconds {
		c.DefaultTimeoutSeconds = c.MaxTimeoutSeconds
	}
	if c.OutputBufferBytes <= 0 {
		c.OutputBufferBytes = defaultOutputBufferBytes
	}
	return c
}

// Pool owns every background task of every live session in this process.
type Pool struct {
	mu       sync.RWMutex
	cfg      Config
	runner   Runner
	tasks    map[string]*task
	order    []string
	seq      int
	draining bool
	now      func() time.Time
	watchers []func(Snapshot)

	// keyedWatchers are subscriptions that replace rather than accumulate. A
	// process that builds more than one server (tests do, every scenario) would
	// otherwise stack a watcher per server and wake the agent once per stacked
	// copy.
	keyedWatchers map[string]func(Snapshot)

	// sessionDirs maps a session id to its persisted bundle, so a task started
	// from a tool call knows where to mirror its output without the caller
	// threading the path through every call.
	sessionDirs map[string]string
}

// New returns a pool that runs shell commands on the host interpreter.
func New(cfg Config) *Pool {
	return NewWithRunner(cfg, NewCommandRunner())
}

// NewWithRunner returns a pool driven by a custom runner. Tests use this to stay
// off the host shell; a future nested-agent runner plugs in the same way.
func NewWithRunner(cfg Config, runner Runner) *Pool {
	if runner == nil {
		runner = NewCommandRunner()
	}
	return &Pool{
		cfg:           cfg.normalised(),
		runner:        runner,
		tasks:         map[string]*task{},
		now:           time.Now,
		sessionDirs:   map[string]string{},
		keyedWatchers: map[string]func(Snapshot){},
	}
}

// SetSessionDir records where a session persists its bundle. Tasks started for
// that session mirror output and metadata under <dir>/background/<taskID>/.
//
// It also advances the id counter past anything the bundle already records. A
// restart otherwise starts numbering at bg_1 again and the new task overwrites
// the log and metadata of the identically named task from the previous process.
func (p *Pool) SetSessionDir(sessionID, dir string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	dir = strings.TrimSpace(dir)

	highest := 0
	if dir != "" {
		highest = highestPersistedTaskNumber(dir)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if dir == "" {
		delete(p.sessionDirs, sessionID)
		return
	}
	p.sessionDirs[sessionID] = dir
	p.seq = max(p.seq, highest)
}

// Subscribe registers a callback invoked with every snapshot change. Callbacks
// run on the pool's own goroutines, so they must not block.
func (p *Pool) Subscribe(fn func(Snapshot)) {
	if fn == nil {
		return
	}
	p.mu.Lock()
	p.watchers = append(p.watchers, fn)
	p.mu.Unlock()
}

// SubscribeKeyed registers a watcher under a key, replacing any previous
// watcher with that key. Use it for a subscription owned by a component that
// can be rebuilt within one process; a nil fn removes the subscription.
func (p *Pool) SubscribeKeyed(key string, fn func(Snapshot)) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if fn == nil {
		delete(p.keyedWatchers, key)
		return
	}
	p.keyedWatchers[key] = fn
}

// WakeWatcherKey is the keyed subscription of the component that turns a
// finished notify_on_finish task into a new agent turn: the console, `coddy
// acp` and `coddy serve` each install one. The pool owns the name so anything
// holding a pool - the shell tools, spawn_agent - can ask whether the promise
// notify_on_finish makes is one this process keeps, without importing the
// agent package that keeps it.
const WakeWatcherKey = "agent.background_waker"

// CanWake reports whether a wake watcher is subscribed. A pool without one
// still runs the task, but nothing will start a turn when it ends, and the
// caller must say so rather than promise one.
func (p *Pool) CanWake() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.keyedWatchers[WakeWatcherKey] != nil
}

// Draining reports whether the pool is closed to new work.
func (p *Pool) Draining() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.draining
}

type terminationAttempt struct {
	reason Status
	done   chan struct{}
	err    error // published by closing done; writes also hold task.mu
}

// task is the pool's private bookkeeping for one unit of work.
type task struct {
	mu   sync.Mutex
	snap Snapshot
	sink *OutputSink
	dir  string

	// owner is the root conversation the task's session descends from,
	// decided once at admission while the relation is still known: history
	// counting folds a child's work into the root row, and the record that
	// named the child may be forgotten while the child still runs.
	owner string

	handle Handle
	done   chan struct{}

	termination *terminationAttempt

	// exitObserved is set the moment the process is reaped, which makes a
	// termination claim that arrives afterwards lose: work that already
	// succeeded must not be relabelled as stopped.
	exitObserved bool
	// resultAcknowledged means the model already received the terminal result
	// or stopped the task; its completion must not start a redundant turn.
	resultAcknowledged bool
	// wakeHandoff bridges settlement and the waker's decision. It never counts
	// against concurrency limits and is not restored from persisted history.
	wakeHandoff bool
}

// requestTermination joins a pending or successful attempt. Only a completed
// failure can be replaced, and existing callers keep its result.
func (t *task) requestTermination(reason Status) *terminationAttempt {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.snap.Status.Finished() {
		return nil
	}
	if t.exitObserved || (t.termination != nil && t.termination.err == nil) {
		return t.termination
	}
	a := &terminationAttempt{reason: reason, done: make(chan struct{})}
	t.termination = a
	if t.handle != nil {
		go t.runTermination(a, t.handle)
	}
	return a
}

func (t *task) runTermination(a *terminationAttempt, h Handle) {
	err := h.Stop(defaultStopGrace)
	t.mu.Lock()
	a.err = err
	close(a.done)
	t.mu.Unlock()
}

// attachHandle starts any attempt that was requested while the runner was starting.
func (t *task) attachHandle(h Handle) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.handle = h
	if h != nil {
		t.snap.PID = h.PID()
		t.snap.ProcessStartedAt = h.ProcessStartedAt()
		if t.termination != nil {
			go t.runTermination(t.termination, h)
		}
	}
}

// markExitObserved is called as soon as the process is reaped.
func (t *task) markExitObserved() *terminationAttempt {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.exitObserved = true
	return t.termination
}

// AdoptFunc hands the pool's output sink to work that is already running and
// returns the handle controlling it. It is the same shape as Runner.Start minus
// the Spec, which adopted work cannot act on: the process exists already.
type AdoptFunc func(out io.Writer) (Handle, error)

// Start accepts a spec and launches it. It returns as soon as the work is
// running: the caller gets a task id, not a result.
func (p *Pool) Start(spec Spec) (Snapshot, error) {
	return p.start(spec, func(_ string, out io.Writer) (Handle, error) { return p.runner.Start(spec, out) })
}

// LaunchFunc starts work the pool cannot describe as a shell command - a
// nested agent run, for instance. It receives the task id the pool assigned
// and the task's output sink, and returns the handle the pool supervises.
//
// The id arrives before anything starts on purpose: whatever the callback
// creates (a child session, a log) can record the task it belongs to before
// the work runs, and a fast child cannot outrun its own bookkeeping.
type LaunchFunc func(taskID string, out io.Writer) (Handle, error)

// Launch admits a spec and starts it through the callback instead of the
// runner. Admission (the per-session limit, drain) happens first, so an
// ErrPoolFull or ErrDraining guarantees the callback never ran and the caller
// created nothing. Unlike Adopt, the spec's timeout and notify choice are
// honoured verbatim: this is fresh work, not a takeover.
func (p *Pool) Launch(spec Spec, launch LaunchFunc) (Snapshot, error) {
	if launch == nil {
		return Snapshot{}, fmt.Errorf("launch callback is nil")
	}
	return p.start(spec, launch)
}

// Adopt registers work that is already running - a foreground command that
// outlived its timeout and must not be killed for it. The callback receives the
// task's output sink, so everything the work has written so far can be flushed
// into it and the log reads as one stream.
//
// Admission happens before the callback runs, so ErrPoolFull and ErrDraining
// guarantee it was never called and the caller still owns the process.
//
// A zero TimeoutSeconds becomes the configured maximum rather than the ordinary
// default: adopted work has no estimate behind it, and the foreground limit it
// just outlived is the one value that must never be reused - resolveTimeoutSeconds
// honours an explicit timeout verbatim, so passing the expired one would kill the
// task immediately. The caller's NotifyOnFinish choice is retained: the tool
// result reports the handover, while the eventual outcome may arrive later.
func (p *Pool) Adopt(spec Spec, adopt AdoptFunc) (Snapshot, error) {
	if adopt == nil {
		return Snapshot{}, fmt.Errorf("adopt callback is nil")
	}
	if spec.TimeoutSeconds <= 0 {
		p.mu.RLock()
		spec.TimeoutSeconds = p.cfg.MaxTimeoutSeconds
		p.mu.RUnlock()
	}
	return p.start(spec, func(_ string, out io.Writer) (Handle, error) { return adopt(out) })
}

// start is the one scheduling path: Start launches through the runner, Adopt
// hands over work that is already running, and everything after the launch -
// admission, persistence, supervision - is identical.
func (p *Pool) start(spec Spec, launch LaunchFunc) (Snapshot, error) {
	spec.SessionID = strings.TrimSpace(spec.SessionID)
	if spec.Kind == "" {
		spec.Kind = KindCommand
	}
	if spec.Kind == KindCommand && strings.TrimSpace(spec.Command) == "" {
		return Snapshot{}, fmt.Errorf("background command is empty")
	}

	p.mu.Lock()
	if p.draining {
		p.mu.Unlock()
		return Snapshot{}, ErrDraining
	}
	// The per-session cap bounds the work the model starts. A system task
	// (the memory subagent) is the runtime's own errand: it is admitted past
	// the cap and, in runningForSession, never counted toward it, so a run
	// per user turn cannot refuse the model's next command.
	system := spec.Agent != nil && spec.Agent.System
	if !system && p.runningForSession(spec.SessionID) >= p.cfg.MaxConcurrent {
		p.mu.Unlock()
		return Snapshot{}, fmt.Errorf("%w (limit %d)", ErrPoolFull, p.cfg.MaxConcurrent)
	}
	p.seq++
	id := fmt.Sprintf("%s%d", taskIDPrefix, p.seq)
	sessionDir := p.sessionDirs[spec.SessionID]
	cfg := p.cfg
	now := p.now()

	timeoutSeconds := resolveTimeoutSeconds(spec, cfg)

	startedAt := now
	if !spec.StartedAt.IsZero() {
		startedAt = spec.StartedAt
	}

	t := &task{
		sink: NewOutputSink(cfg.OutputBufferBytes),
		done: make(chan struct{}),
		snap: Snapshot{
			DispatchDepth:   spec.DispatchDepth,
			ID:              id,
			SessionID:       spec.SessionID,
			Kind:            spec.Kind,
			Label:           deriveLabel(spec),
			Command:         spec.Command,
			CWD:             spec.CWD,
			ToolCallID:      spec.ToolCallID,
			Status:          StatusRunning,
			StartedAt:       startedAt,
			ExpectedSeconds: spec.ExpectedSeconds,
			TimeoutSeconds:  timeoutSeconds,
			URL:             strings.TrimSpace(spec.URL),
			NotifyOnFinish:  spec.NotifyOnFinish,
			Agent:           cloneAgentInfo(spec.Agent),
		},
	}

	// Register before releasing the lock. Starting the runner can be slow, and
	// admission must count this task meanwhile: otherwise two concurrent Start
	// calls both see room under the limit, and a drain that snapshots the task
	// map in between never learns the process exists.
	t.owner = p.historyOwnerLocked(spec.SessionID)
	p.registerLocked(t)
	p.mu.Unlock()

	if sessionDir != "" {
		t.dir = filepath.Join(sessionDir, backgroundDirName, id)
		if err := prepareTaskDir(t.dir); err == nil {
			_ = t.sink.AttachFile(filepath.Join(t.dir, outputFileName))
		}
	}

	handle, err := launch(id, t.sink)
	if err != nil {
		t.sink.Close()
		finished := p.now()
		canWake := p.CanWake()
		t.mu.Lock()
		t.snap.Status = StatusFailed
		t.snap.Error = err.Error()
		t.snap.FinishedAt = &finished
		t.wakeHandoff = canWake && t.snap.NotifyOnFinish
		if a := t.termination; a != nil {
			a.err = err
			close(a.done)
		}
		t.mu.Unlock()
		p.persist(t)
		close(t.done)
		p.notify(t.Snapshot(p.now()))
		return t.Snapshot(p.now()), err
	}

	t.attachHandle(handle)
	p.persist(t)

	snap := t.Snapshot(now)
	p.notify(snap)

	go p.supervise(t, time.Duration(timeoutSeconds)*time.Second)

	return snap, nil
}

// resolveTimeoutSeconds turns the caller's request and the model's estimate into
// a hard limit.
//
// An explicit timeout always wins, including a deliberately tight one. Otherwise
// a stated estimate buys a multiple of itself, floored so that a wildly
// optimistic guess does not kill work that was only a little slow, and the
// result is capped by the configured ceiling. With no estimate at all the
// configured default applies.
//
// Work that asked for no timeout (a server) is outside all of that: it gets the
// limit it named, uncapped by the configured ceiling, or none at all. Zero then
// means "until stopped". A named limit is still clamped to what a clock can
// hold - past it the timer would wrap into no limit.
func resolveTimeoutSeconds(spec Spec, cfg Config) int {
	if spec.NoTimeout {
		return min(max(spec.TimeoutSeconds, 0), maxClockTimeoutSeconds)
	}
	seconds := spec.TimeoutSeconds
	switch {
	case seconds > 0:
	case spec.ExpectedSeconds > 0:
		seconds = max(spec.ExpectedSeconds*timeoutEstimateMultiplier, minEstimatedTimeoutSeconds)
	default:
		seconds = cfg.DefaultTimeoutSeconds
	}
	return min(seconds, cfg.MaxTimeoutSeconds, maxClockTimeoutSeconds)
}

// registerLocked must be called with the pool lock held.
func (p *Pool) registerLocked(t *task) {
	key := taskKey(t.snap.SessionID, t.snap.ID)
	p.tasks[key] = t
	p.order = append(p.order, key)
}

// supervise waits for the task to exit, terminating it when the hard timeout
// elapses first.
func (p *Pool) supervise(t *task, timeout time.Duration) {
	type exitResult struct {
		code    int
		err     error
		attempt *terminationAttempt
	}
	exited := make(chan exitResult, 1)
	go func() {
		code, err := t.handle.Wait()
		// Reaped: from here on a termination claim must lose, so work that
		// already finished is never relabelled as stopped or timed out.
		exited <- exitResult{code: code, err: err, attempt: t.markExitObserved()}
	}()

	// A task without a limit never arms the timer: a nil channel blocks
	// forever, so only the exit ends the wait.
	var expired <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		expired = timer.C
	}

	var result exitResult
	select {
	case result = <-exited:
	case <-expired:
		t.requestTermination(StatusTimedOut)
		result = <-exited
	}

	t.sink.Close()
	finished := p.now()
	// Wait already returned, so a Stop that needs the handle to be reaped
	// can finish. Do not classify or publish settlement until its result is known.
	if result.attempt != nil {
		<-result.attempt.done
	}

	canWake := p.CanWake()
	t.mu.Lock()
	switch {
	case result.attempt != nil && result.attempt.err == nil:
		// The process was killed on purpose; its exit error is expected and
		// says nothing useful.
		t.snap.Status = result.attempt.reason
	case result.err != nil:
		t.snap.Status = StatusFailed
		t.snap.Error = result.err.Error()
	case result.code == 0:
		t.snap.Status = StatusSucceeded
	default:
		t.snap.Status = StatusFailed
	}
	// An automation returns JSON or a script error, not a process exit code.
	if t.snap.Kind != KindAutomation {
		code := result.code
		t.snap.ExitCode = &code
	}
	t.snap.FinishedAt = &finished
	t.wakeHandoff = canWake && t.snap.NotifyOnFinish && t.snap.Status != StatusStopped
	t.mu.Unlock()

	// Persist before releasing waiters: Stop and Wait return the moment done
	// closes, and a caller that then reads the bundle must not find a record
	// that still says the task is running.
	p.persist(t)
	close(t.done)
	p.notify(t.Snapshot(finished))
}

// Snapshot returns the current view of the task, refreshed with output counters.
func (t *task) Snapshot(_ time.Time) Snapshot {
	total, truncated := t.sink.Stats()
	last := t.sink.LastWrite()
	t.mu.Lock()
	defer t.mu.Unlock()
	snap := t.snap
	snap.OutputBytes = total
	snap.OutputTruncated = truncated
	if !last.IsZero() {
		when := last
		snap.LastOutputAt = &when
	}
	return snap
}

// List returns every task of a session, oldest first.
func (p *Pool) List(sessionID string) []Snapshot {
	sessionID = strings.TrimSpace(sessionID)
	now := p.now()

	p.mu.RLock()
	keys := append([]string(nil), p.order...)
	tasks := make([]*task, 0, len(keys))
	for _, key := range keys {
		if t, ok := p.tasks[key]; ok && t.snap.SessionID == sessionID {
			tasks = append(tasks, t)
		}
	}
	p.mu.RUnlock()

	out := make([]Snapshot, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.Snapshot(now))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// Get returns one task snapshot.
func (p *Pool) Get(sessionID, taskID string) (Snapshot, error) {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return Snapshot{}, err
	}
	return t.Snapshot(p.now()), nil
}

// SetAgentUsage records what an agent task's model calls have spent so far. The
// row gets a new AgentInfo rather than an edited one, so a snapshot already handed
// out never changes under its reader. It reports whether the task was found.
func (p *Pool) SetAgentUsage(sessionID, taskID string, inputTokens, outputTokens int) bool {
	return p.SetAgentUsageStatus(sessionID, taskID, inputTokens, outputTokens, false)
}

// SetAgentUsageStatus keeps an incomplete usage marker once any call lacked counters.
func (p *Pool) SetAgentUsageStatus(sessionID, taskID string, inputTokens, outputTokens int, incomplete bool) bool {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.snap.Agent == nil {
		return false
	}
	next := *t.snap.Agent
	next.InputTokens, next.OutputTokens = max(0, inputTokens), max(0, outputTokens)
	next.UsageIncomplete = next.UsageIncomplete || incomplete
	t.snap.Agent = &next
	return true
}

// MarkWokeAgent records that these tasks of a session woke the agent: the turn
// that reports their outcome has begun. The mark is written to each task's
// record, so it outlives the process, and ids the pool does not hold are
// skipped. Nobody is notified: the wake watcher would read a finished task
// arriving again as a second outcome and wake the agent twice.
func (p *Pool) MarkWokeAgent(sessionID string, taskIDs ...string) {
	for _, id := range taskIDs {
		t, err := p.lookup(sessionID, id)
		if err != nil {
			continue
		}
		t.mu.Lock()
		marked := t.snap.WokeAgent
		t.snap.WokeAgent = true
		t.mu.Unlock()
		if !marked {
			p.persist(t)
		}
	}
}

// AcknowledgeResult prevents a task's pending completion from waking the
// session after the model collected its result or stopped it. Reading output
// while the task still runs does not call this method.
func (p *Pool) AcknowledgeResult(sessionID, taskID string) error {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.resultAcknowledged = true
	t.mu.Unlock()
	return nil
}

// WakePending reports whether a completed task still has an unclaimed wake.
func (p *Pool) WakePending(sessionID, taskID string) bool {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snap.NotifyOnFinish && t.snap.Status.Finished() && t.snap.Status != StatusStopped && !t.resultAcknowledged && !t.snap.WokeAgent
}

// Output returns the retained output window for a task. A positive tailLines
// trims the result to that many trailing lines.
func (p *Pool) Output(sessionID, taskID string, tailLines int) (string, Snapshot, error) {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return "", Snapshot{}, err
	}
	return t.sink.Tail(tailLines), t.Snapshot(p.now()), nil
}

// Stop terminates a running task and waits for it to settle. Concurrent callers
// share the termination attempt and receive its error if it fails.
//
// A task this process never started - a survivor of an earlier coddy, recorded
// in the session bundle - is reached by its recorded process group instead.
func (p *Pool) Stop(sessionID, taskID string) (Snapshot, error) {
	return p.stop(sessionID, taskID, 0)
}

// StopWithTimeout bounds the wait for a managed task's stop attempt and
// subsequent settlement. A timeout does not cancel the shared attempt.
func (p *Pool) StopWithTimeout(sessionID, taskID string, timeout time.Duration) (Snapshot, error) {
	return p.stop(sessionID, taskID, timeout)
}

// ErrStopNotSettled reports that a task did not finish within the stop wait.
var ErrStopNotSettled = errors.New("task did not settle after stop")

func (p *Pool) stop(sessionID, taskID string, timeout time.Duration) (Snapshot, error) {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		if survivor, ok := p.stopSurvivor(sessionID, taskID); ok {
			return survivor, nil
		}
		return Snapshot{}, err
	}

	var expired <-chan struct{}
	if timeout > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		expired = ctx.Done()
	}
	if a := t.requestTermination(StatusStopped); a != nil {
		// Do not race task completion against the result of the joined attempt.
		select {
		case <-a.done:
		case <-expired:
			select {
			case <-a.done:
			default:
				return t.Snapshot(p.now()), ErrStopNotSettled
			}
		}
		if a.err != nil {
			return t.Snapshot(p.now()), a.err
		}
	}
	select {
	case <-t.done:
		return t.Snapshot(p.now()), nil
	case <-expired:
		return t.Snapshot(p.now()), ErrStopNotSettled
	}
}

// Wait blocks until the task finishes, the timeout elapses, or ctx is done. A
// timeout is not an error: the caller gets the still-running snapshot back and
// can poll again. Taking a context keeps a cancelled caller from leaving this
// call parked for the rest of its timeout.
func (p *Pool) Wait(ctx context.Context, sessionID, taskID string, timeout time.Duration) (Snapshot, error) {
	t, err := p.lookup(sessionID, taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		select {
		case <-t.done:
		case <-ctx.Done():
			return t.Snapshot(p.now()), ctx.Err()
		}
		return t.Snapshot(p.now()), nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-t.done:
	case <-timer.C:
	case <-ctx.Done():
		return t.Snapshot(p.now()), ctx.Err()
	}
	return t.Snapshot(p.now()), nil
}

// stopSurvivor terminates a task left behind by an earlier coddy process, using
// the process group id the bundle recorded. Reports false when the bundle has no
// such task.
func (p *Pool) stopSurvivor(sessionID, taskID string) (Snapshot, bool) {
	p.mu.RLock()
	dir := p.sessionDirs[strings.TrimSpace(sessionID)]
	p.mu.RUnlock()
	if dir == "" {
		return Snapshot{}, false
	}

	for _, snap := range LoadPersisted(dir) {
		if snap.ID != strings.TrimSpace(taskID) {
			continue
		}
		// Same reasoning as Survivors: a finished record's pid is stale, and
		// pids get reused.
		if snap.Status == StatusOrphaned && snap.PID > 0 && platform.ProcessGroupAlive(snap.PID, snap.ProcessStartedAt) {
			_ = platform.TerminateProcessGroupByPID(snap.PID, snap.ProcessStartedAt, defaultStopGrace)
			snap.Status = StatusStopped
			finished := p.now()
			snap.FinishedAt = &finished
			writePersistedSnapshot(dir, snap)
		}
		return snap, true
	}
	return Snapshot{}, false
}

// Survivors returns the tasks of a session whose processes outlived the coddy
// run that started them and are still on this machine. They are what an agent
// reaps after a crash, and the only tasks the pool itself cannot stop.
func (p *Pool) Survivors(sessionID string) []Snapshot {
	p.mu.RLock()
	dir := p.sessionDirs[strings.TrimSpace(sessionID)]
	p.mu.RUnlock()
	if dir == "" {
		return nil
	}

	live := map[string]bool{}
	for _, snap := range p.List(sessionID) {
		live[snap.ID] = true
	}

	var out []Snapshot
	for _, snap := range LoadPersisted(dir) {
		if live[snap.ID] || snap.PID <= 0 {
			continue
		}
		// Only a record that still claimed to be running when its process died
		// is a survivor. A task that finished normally has a stale pid, and
		// pids get reused: acting on one would kill an unrelated process. The
		// recorded process creation time is what lets the probe reject a pid that
		// has since been handed to something else.
		if snap.Status != StatusOrphaned {
			continue
		}
		if platform.ProcessGroupAlive(snap.PID, snap.ProcessStartedAt) {
			out = append(out, snap)
		}
	}
	return out
}

// ReapSurvivors terminates every survivor of a session and returns what it
// killed.
func (p *Pool) ReapSurvivors(sessionID string) []Snapshot {
	p.mu.RLock()
	dir := p.sessionDirs[strings.TrimSpace(sessionID)]
	p.mu.RUnlock()

	reaped := p.Survivors(sessionID)
	for i := range reaped {
		_ = platform.TerminateProcessGroupByPID(reaped[i].PID, reaped[i].ProcessStartedAt, defaultStopGrace)
		reaped[i].Status = StatusStopped
		finished := p.now()
		reaped[i].FinishedAt = &finished
		if dir != "" {
			writePersistedSnapshot(dir, reaped[i])
		}
	}
	return reaped
}

// StopSession terminates every running task of a session. It is what session
// deletion and server drain call.
func (p *Pool) StopSession(sessionID string) {
	for _, snap := range p.List(sessionID) {
		if snap.Status.Finished() {
			continue
		}
		_, _ = p.Stop(sessionID, snap.ID)
	}
}

// SetDraining opens or closes the pool to new work. Server shutdown closes it
// before stopping tasks, so a turn that is still winding down cannot start work
// nothing will clean up; constructing a server opens it again, because a
// process that is serving again is a process that will look after its children.
func (p *Pool) SetDraining(draining bool) {
	p.mu.Lock()
	p.draining = draining
	p.mu.Unlock()
}

// StopAll terminates every running task in the process. Pair it with
// SetDraining(true) beforehand when the process is going away, so nothing new
// starts behind it.
func (p *Pool) StopAll() {
	p.mu.Lock()
	sessions := make(map[string]bool, len(p.tasks))
	for _, t := range p.tasks {
		sessions[t.snap.SessionID] = true
	}
	p.mu.Unlock()

	for sessionID := range sessions {
		p.StopSession(sessionID)
	}
}

// ClearFinished drops every terminal task of a session, in memory and on disk,
// and reports how many went. Running tasks are left alone. History accumulates
// on its own, so this is the operator's explicit way to throw it away rather
// than an automatic retention sweep.
func (p *Pool) ClearFinished(sessionID string) int {
	sessionID = strings.TrimSpace(sessionID)

	p.mu.Lock()
	sessionDir := p.sessionDirs[sessionID]
	kept := make([]string, 0, len(p.order))
	removed := make([]*task, 0)
	for _, key := range p.order {
		t, ok := p.tasks[key]
		if !ok {
			continue
		}
		t.mu.Lock()
		finished := t.snap.Status.Finished()
		t.mu.Unlock()
		if t.snap.SessionID == sessionID && finished {
			delete(p.tasks, key)
			removed = append(removed, t)
			continue
		}
		kept = append(kept, key)
	}
	p.order = kept
	p.mu.Unlock()

	for _, t := range removed {
		if t.dir != "" {
			_ = os.RemoveAll(t.dir)
		}
	}

	// Records left behind by an earlier process are part of the same history,
	// so clearing has to reach them too or they reappear on the next poll.
	cleared := len(removed)
	if sessionDir != "" {
		live := map[string]bool{}
		for _, snap := range p.List(sessionID) {
			live[snap.ID] = true
		}
		for _, snap := range LoadPersisted(sessionDir) {
			if live[snap.ID] || !snap.Status.Finished() {
				continue
			}
			if err := os.RemoveAll(filepath.Join(sessionDir, backgroundDirName, snap.ID)); err == nil {
				cleared++
			}
		}
	}
	return cleared
}

// Forget drops one finished task of a session, in memory and on disk. It is the
// retention primitive: a sweep that keeps the newest runs of a scheduled job
// calls it for every older one, where ClearFinished is the operator's "throw
// it all away". A task still in flight is refused with ErrTaskRunning; a task
// neither this process nor the bundle knows is ErrNotFound. A record left by an
// earlier process is reached through the bundle, exactly as ClearFinished
// reaches it: it is part of the same history.
func (p *Pool) Forget(sessionID, taskID string) error {
	sessionID = strings.TrimSpace(sessionID)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" || taskID != filepath.Base(taskID) || strings.HasPrefix(taskID, ".") {
		return fmt.Errorf("%w: %s", ErrNotFound, taskID)
	}
	key := taskKey(sessionID, taskID)

	p.mu.Lock()
	sessionDir := p.sessionDirs[sessionID]
	t, live := p.tasks[key]
	if live {
		t.mu.Lock()
		finished := t.snap.Status.Finished()
		t.mu.Unlock()
		if !finished {
			p.mu.Unlock()
			return fmt.Errorf("%w: %s", ErrTaskRunning, taskID)
		}
		delete(p.tasks, key)
		kept := make([]string, 0, len(p.order))
		for _, k := range p.order {
			if k != key {
				kept = append(kept, k)
			}
		}
		p.order = kept
	}
	p.mu.Unlock()

	if live {
		if t.dir != "" {
			_ = os.RemoveAll(t.dir)
		}
		return nil
	}
	if sessionDir == "" {
		return fmt.Errorf("%w: %s", ErrNotFound, taskID)
	}
	dir := filepath.Join(sessionDir, backgroundDirName, taskID)
	if _, err := os.Stat(filepath.Join(dir, metaFileName)); err != nil {
		return fmt.Errorf("%w: %s", ErrNotFound, taskID)
	}
	// A record that still says running belongs to a process that is gone (this
	// one would hold it in memory), so it is as finished as the reader sees it.
	return os.RemoveAll(dir)
}

// ReleaseSession lets go of a session that is being retired: its finished
// tasks leave the pool's memory and its bundle directory is forgotten, while
// the records on disk stay exactly as they are and a later read finds them
// there like the records of an earlier process. Running tasks are left alone;
// a caller retiring a session stops them first (StopSession).
//
// It exists because the pool is process-wide and a session is not: a child
// session or a scheduled run is created, does its work and is retired, and
// without this its finished tasks, output windows included, would stay in the
// pool for the life of the process.
func (p *Pool) ReleaseSession(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := make([]string, 0, len(p.order))
	for _, key := range p.order {
		t, ok := p.tasks[key]
		if !ok {
			continue
		}
		if t.snap.SessionID != sessionID {
			kept = append(kept, key)
			continue
		}
		t.mu.Lock()
		finished := t.snap.Status.Finished()
		t.mu.Unlock()
		if !finished {
			kept = append(kept, key)
			continue
		}
		delete(p.tasks, key)
	}
	p.order = kept
	delete(p.sessionDirs, sessionID)
}

// RunningCount reports how many tasks the model started in a session are
// still in flight. System tasks are not the model's and are not counted.
func (p *Pool) RunningCount(sessionID string) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.runningForSession(strings.TrimSpace(sessionID))
}

// runningForSession must be called with the pool lock held. It counts the
// tasks the per-session cap applies to, so a system task is skipped. The
// session id never changes once a task is registered; the agent info does
// (SetAgentUsage replaces it), so it is read under the task's lock.
func (p *Pool) runningForSession(sessionID string) int {
	count := 0
	for _, t := range p.tasks {
		if t.snap.SessionID != sessionID {
			continue
		}
		t.mu.Lock()
		counted := !t.snap.SystemTask() && !t.snap.Status.Finished()
		t.mu.Unlock()
		if counted {
			count++
		}
	}
	return count
}

// RunningCountsBySession is RunningCount for every session at once, for a caller
// that answers about many of them in one pass - the sessions listing asks for one
// count per row. Asking per row would take the lock and walk the whole pool once
// per session; this walks it once. Sessions with nothing in flight are left out.
func (p *Pool) RunningCountsBySession() map[string]int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	counts := make(map[string]int)
	for _, t := range p.tasks {
		t.mu.Lock()
		counted := !t.snap.SystemTask() && !t.snap.Status.Finished()
		t.mu.Unlock()
		if counted {
			counts[t.snap.SessionID]++
		}
	}
	return counts
}

// RunningHistoryCountsBySession is RunningCountsBySession folded onto the
// conversation a sessions listing shows: each task counts under the root
// conversation its session descends from, captured once at admission while
// the relation was known, so a child's work - a nested subagent or a
// background command a run left behind - keeps the root conversation's row
// busy even after the record that named the child is forgotten.
func (p *Pool) RunningHistoryCountsBySession() map[string]int {
	running, _ := p.HistoryActivityBySession()
	return running
}

// HistoryActivityBySession snapshots running tasks and pending continuations
// together. A task may finish between polls; its parent is still busy while
// the waker coalesces results or waits for the turn lock.
func (p *Pool) HistoryActivityBySession() (running map[string]int, waking map[string]bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	running = make(map[string]int, len(p.tasks))
	waking = make(map[string]bool)
	for _, t := range p.tasks {
		t.mu.Lock()
		if !t.snap.SystemTask() {
			if !t.snap.Status.Finished() {
				running[t.owner]++
			} else if t.wakeHandoff && !p.draining && !t.resultAcknowledged && !t.snap.WokeAgent {
				waking[t.owner] = true
			}
		}
		t.mu.Unlock()
	}
	return running, waking
}

// FinishWake releases the dashboard handoff even if admission failed or the
// wake budget ran out. This is not an acknowledgement or a successful wake.
func (p *Pool) FinishWake(batch []Snapshot) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, snap := range batch {
		if t := p.tasks[taskKey(snap.SessionID, snap.ID)]; t != nil {
			t.mu.Lock()
			t.wakeHandoff = false
			t.mu.Unlock()
		}
	}
}

// historyOwnerLocked answers the session a history row stands for: the root
// of the chain of child sessions that ends in sessionID. The parent a
// KindAgent record names is the first source; where the chain stops short -
// the finished run's record was already forgotten - the session bundle's
// registered place on disk climbs the rest, since a child's bundle nests
// under its parent's. sessionID answers when neither knows a parent. The
// pool lock must be held.
func (p *Pool) historyOwnerLocked(sessionID string) string {
	parents := make(map[string]string, len(p.tasks))
	for _, t := range p.tasks {
		t.mu.Lock()
		if agent := t.snap.Agent; agent != nil {
			if child := strings.TrimSpace(agent.SessionID); child != "" && child != t.snap.SessionID {
				parents[child] = t.snap.SessionID
			}
		}
		t.mu.Unlock()
	}
	if root := rootSession(parents, sessionID); root != sessionID {
		sessionID = root
	}
	return rootViaSessionDirs(p.sessionDirs, sessionID)
}

// childBundlesDirName mirrors session.ChildSessionsDirName: a child session's
// bundle nests under <parent bundle>/subagents/<child>. The bgtask package
// sits below the session package and cannot import it, so the layout the
// store writes is restated here.
const childBundlesDirName = "subagents"

// rootViaSessionDirs answers the session whose registered bundle is the
// outermost ancestor of sessionID's bundle through the subagents nesting -
// the conversation at the top of the chain. Only the registered map is read;
// no directory is touched. sessionID answers when the map knows no ancestor.
func rootViaSessionDirs(dirs map[string]string, sessionID string) string {
	self := dirs[sessionID]
	if self == "" {
		return sessionID
	}
	root := ""
	for id, dir := range dirs {
		if id == sessionID || dir == "" {
			continue
		}
		rel, err := filepath.Rel(dir, self)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if head, _, _ := strings.Cut(rel, string(filepath.Separator)); head != childBundlesDirName {
			continue
		}
		if root == "" || len(dir) < len(dirs[root]) {
			root = id
		}
	}
	if root == "" {
		return sessionID
	}
	return root
}

// rootSession walks the chain of subagent parents until a session that is
// nobody's child answers; a cycle, which the pool's data does not produce,
// stops at the session the walk would revisit.
func rootSession(parents map[string]string, sessionID string) string {
	seen := map[string]bool{sessionID: true}
	for {
		next, ok := parents[sessionID]
		if !ok || seen[next] {
			return sessionID
		}
		seen[next] = true
		sessionID = next
	}
}

// CountUnfinished counts the tasks still queued or running in every session,
// by kind and then status, for a caller that reports on the whole process.
// System tasks are the runtime's own and are not counted. The pool lock is held
// only to copy the task pointers; each task is then read under its own lock, as
// List does, and no output is touched.
func (p *Pool) CountUnfinished() map[Kind]map[Status]int {
	p.mu.RLock()
	tasks := make([]*task, 0, len(p.tasks))
	for _, t := range p.tasks {
		tasks = append(tasks, t)
	}
	p.mu.RUnlock()

	counts := make(map[Kind]map[Status]int)
	for _, t := range tasks {
		t.mu.Lock()
		kind, status, system := t.snap.Kind, t.snap.Status, t.snap.SystemTask()
		t.mu.Unlock()
		if system || status.Finished() {
			continue
		}
		if counts[kind] == nil {
			counts[kind] = make(map[Status]int)
		}
		counts[kind][status]++
	}
	return counts
}

func (p *Pool) lookup(sessionID, taskID string) (*task, error) {
	key := taskKey(strings.TrimSpace(sessionID), strings.TrimSpace(taskID))
	p.mu.RLock()
	t, ok := p.tasks[key]
	p.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, taskID)
	}
	return t, nil
}

func (p *Pool) notify(snap Snapshot) {
	p.mu.RLock()
	watchers := make([]func(Snapshot), 0, len(p.watchers)+len(p.keyedWatchers))
	watchers = append(watchers, p.watchers...)
	for _, fn := range p.keyedWatchers {
		watchers = append(watchers, fn)
	}
	p.mu.RUnlock()
	for _, fn := range watchers {
		fn(snap)
	}
}

// cloneAgentInfo copies the agent identity so a snapshot never shares a
// pointer with the caller's spec.
func cloneAgentInfo(in *AgentInfo) *AgentInfo {
	if in == nil {
		return nil
	}
	out := *in
	out.Name = strings.TrimSpace(out.Name)
	out.SessionID = strings.TrimSpace(out.SessionID)
	out.Model = strings.TrimSpace(out.Model)
	out.Reasoning = strings.TrimSpace(out.Reasoning)
	return &out
}

func taskKey(sessionID, taskID string) string {
	return sessionID + "\x00" + taskID
}

// decodeOutput reuses the platform decoder so Windows console output arrives as
// UTF-8 exactly like it does for a foreground run_command.
func decodeOutput(b []byte) string {
	return platform.SanitizeOutput(platform.DecodeOutput(b))
}
