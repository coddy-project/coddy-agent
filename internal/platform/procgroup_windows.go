//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DetachProcessGroup puts the command in its own console process group so that
// TerminateProcessGroup can reach the whole tree a shell spawns, not just the
// shell itself.
func DetachProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// KillTreeOnClose puts the process cmd started into a job object that ends
// every process in it once the job is closed, and returns the function that
// closes it. What the process starts from then on joins the job too, so the
// job reaches a child that outlived its parent - the node an npx started,
// once npx has exited - where TerminateProcessGroup's taskkill /T, which
// walks the tree down from a live parent, finds nothing. The job also ends
// the tree when this process exits without closing it. A child the process
// started in the moment between its start and this call is not in the job.
// On failure the returned function does nothing and the error says why.
func KillTreeOnClose(cmd *exec.Cmd) (func(), error) {
	noop := func() {}
	if cmd == nil || cmd.Process == nil {
		return noop, nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return noop, fmt.Errorf("create job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil { //nolint:gosec // G103: SetInformationJobObject takes the address and size of the limits struct
		_ = windows.CloseHandle(job)
		return noop, fmt.Errorf("set job limits: %w", err)
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, windowsPID(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return noop, fmt.Errorf("open process: %w", err)
	}
	defer func() { _ = windows.CloseHandle(proc) }()
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return noop, fmt.Errorf("assign process to job: %w", err)
	}
	var once sync.Once
	return func() { once.Do(func() { _ = windows.CloseHandle(job) }) }, nil
}

// TerminateProcessGroup kills the process tree started by cmd. Windows has no
// graceful group signal comparable to SIGTERM for a non-console child, so the
// grace period only bounds how long taskkill is given before the process handle
// is closed directly. A process that already exited is not an error.
func TerminateProcessGroup(cmd *exec.Cmd, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := strconv.Itoa(cmd.Process.Pid)

	kill := exec.Command("taskkill", "/T", "/F", "/PID", pid)
	hideCommandWindow(kill)
	AdaptCommand(kill)
	if err := kill.Start(); err == nil {
		done := make(chan error, 1)
		go func() { done <- kill.Wait() }()
		if grace <= 0 {
			grace = 5 * time.Second
		}
		select {
		case waitErr := <-done:
			if waitErr == nil {
				return nil
			}
			// taskkill refused the tree: enumeration failed, the pid vanished
			// while it walked, or access was denied. Its exit status is the
			// only report of that, so a non-zero one falls through to killing
			// the leader rather than being read as success.
		case <-time.After(grace):
			// taskkill is deliberately left running: it walks the tree on its
			// own and finishes that work even if this process exits first,
			// which is the only thing that reaches grandchildren. Killing it
			// here would abandon the tree to save a short-lived helper.
		}
	}

	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// ProcessGroupAlive reports whether the process the record describes is still
// running. startedAt is the exact creation time captured from Windows when the
// task process was launched, and is what tells the process apart from a stranger
// that inherited its pid.
//
// Windows has no process group to probe the way a unix signal 0 does, and the
// obvious substitute - opening the process by pid - answers a different
// question in two damaging ways. A process object outlives its own process for
// as long as anybody holds a handle to it, and os.FindProcess opens one per call
// and leaves it to the runtime to close, so probing a pid is itself what keeps a
// corpse resolvable; and opening by number matches any process at all, where the
// unix probe only ever matches a group leader and so filters out most pid reuse
// for free. Both mistakes end at background_reap running taskkill /T /F on the
// wrong tree.
//
// So this asks two questions instead. WaitForSingleObject with a zero timeout
// reports whether the process object is signalled, which is the difference
// between a running process and a retained corpse - it is not os.Process.Wait,
// which would block until a live process exits and hang the probe.
// GetProcessTimes then confirms the process has the exact creation time captured
// when the task launched. Children are handled by taskkill /T when terminating.
func ProcessGroupAlive(pid int, startedAt time.Time) bool {
	if pid <= 0 {
		return false
	}

	// PROCESS_QUERY_LIMITED_INFORMATION is the narrowest right that answers the
	// question, so a child this run may not open with the wider rights
	// os.FindProcess asks for does not read as gone. It is not a guarantee:
	// access is still the target's to refuse. Failing to open means the pid
	// cannot be shown to be this task, and an unproven pid is not one to offer
	// for killing.
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, windowsPID(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	// WAIT_OBJECT_0 means the process is signalled, which for a process object
	// means it has exited. WAIT_TIMEOUT means it is still running.
	event, err := windows.WaitForSingleObject(handle, 0)
	if err != nil || event != uint32(windows.WAIT_TIMEOUT) {
		return false
	}

	return processStartedAround(handle, startedAt)
}

// ProcessStartedAt returns the exact Windows creation time of pid. A zero value
// means the process identity could not be proven and must not later be used to
// authorize terminating a persisted pid.
func ProcessStartedAt(pid int) time.Time {
	if pid <= 0 {
		return time.Time{}
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, windowsPID(pid))
	if err != nil {
		return time.Time{}
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	startedAt, err := processStartedAt(handle)
	if err != nil {
		return time.Time{}
	}
	return startedAt
}

// processStartedAround reports whether the open process has the exact identity
// recorded when the task was launched. Any missing or unreadable identity fails
// closed because a false positive is handed to taskkill /T /F.
func processStartedAround(handle windows.Handle, startedAt time.Time) bool {
	if startedAt.IsZero() {
		return false
	}
	actual, err := processStartedAt(handle)
	return err == nil && actual.Equal(startedAt)
}

func processStartedAt(handle windows.Handle) (time.Time, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, creation.Nanoseconds()), nil
}

// TerminateProcessGroupByPID kills a tree this process did not start, which is
// what reaping survivors of a previous run needs. startedAt is the identity the
// record persisted, and it is checked here rather than trusted from the caller's
// earlier probe.
//
// The verified handle is deliberately held open for the whole of taskkill.
// Windows keeps a pid allocated for as long as any handle to its process object
// is open, so holding one is what stops the number from being handed to a
// stranger between the check and the kill - and it also keeps taskkill /T
// resolving the tree by the parent pid that the children actually have. Without
// it the identity check would only narrow the window rather than close it.
//
// Liveness is deliberately not required: a leader that has already exited can
// still have running children, and those are exactly what reaping is for.
func TerminateProcessGroupByPID(pid int, startedAt time.Time, grace time.Duration) error {
	return terminateTree(pid, startedAt, grace, false)
}

// StopProcess waits for the dispatcher itself. A successful taskkill can
// precede process exit, so restart must wait on the verified handle too.
func StopProcess(pid int, startedAt time.Time, grace time.Duration) error {
	return terminateTree(pid, startedAt, grace, true)
}

func terminateTree(pid int, startedAt time.Time, grace time.Duration, waitForExit bool) error {
	if pid <= 0 {
		return nil
	}
	rights := uint32(windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if waitForExit {
		rights |= windows.SYNCHRONIZE
	}
	handle, err := windows.OpenProcess(rights, false, windowsPID(pid))
	if err != nil {
		if waitForExit && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return fmt.Errorf("open dispatcher %d: %w", pid, err)
		}
		// Nothing answers to this pid any more, so there is nothing to kill and
		// nothing was left running. Same outcome as ESRCH on unix.
		return nil
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	if !processStartedAround(handle, startedAt) {
		return fmt.Errorf("pid %d is not the process the task recorded", pid)
	}

	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	hideCommandWindow(kill)
	AdaptCommand(kill)
	if err := kill.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		_ = kill.Wait()
		close(done)
	}()
	if grace <= 0 {
		grace = 5 * time.Second
	}
	deadline := time.Now().Add(grace)
	select {
	case <-done:
	case <-time.After(grace):
		_ = kill.Process.Kill()
	}
	if !waitForExit {
		return nil
	}
	ms := min(max(time.Until(deadline).Milliseconds(), 0), windows.INFINITE-1)
	event, err := windows.WaitForSingleObject(handle, uint32(ms))
	if err != nil {
		return fmt.Errorf("wait for dispatcher %d: %w", pid, err)
	}
	if event != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("pid %d is still running after %s", pid, grace)
	}
	return nil
}

// ProcessAlive reports whether one process is still running. A caller that only
// needs liveness may not have a creation time; read the current one and let the
// strict probe confirm that the same process is still there. ProcessGroupAlive
// keeps refusing a missing identity because its answer authorizes taskkill.
func ProcessAlive(pid int, startedAt time.Time) bool {
	if startedAt.IsZero() {
		startedAt = ProcessStartedAt(pid)
		if startedAt.IsZero() {
			return false
		}
	}
	return ProcessGroupAlive(pid, startedAt)
}

// DetachFromTerminal prepares a command that must outlive the console that
// starts it: no console of its own, and its own process group, so a Ctrl-C in
// the operator's window is not delivered to it.
func DetachFromTerminal(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS
	cmd.SysProcAttr.HideWindow = true
}

var windowlessCommands atomic.Bool

// UseWindowlessCommands applies to this process only, not its environment.
func UseWindowlessCommands() { windowlessCommands.Store(true) }

func adaptConsoleWindow(cmd *exec.Cmd) {
	if windowlessCommands.Load() {
		hideCommandWindow(cmd)
	}
}

// hideCommandWindow prevents a console program started by a detached parent
// from opening a new window. Keep the process group used for tree shutdown.
func hideCommandWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// HideOwnConsole hides a private launcher window. A shell sharing the console
// must stay visible, even when the script redirects all three standard streams.
func HideOwnConsole() {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	var pid uint32
	count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pid)), 1) //nolint:gosec // G103: the API writes at most one DWORD into pid
	if count != 1 || pid != windows.GetCurrentProcessId() {
		return
	}
	hwnd, _, _ := kernel.NewProc("GetConsoleWindow").Call()
	if hwnd != 0 {
		_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, windows.SW_HIDE)
	}
}

// windowsPID is a process id as the Windows API takes it, a DWORD:
// os.Process.Pid and the ids Coddy records hold one.
func windowsPID(pid int) uint32 {
	return uint32(pid) //nolint:gosec // G115: a Windows process id is a DWORD, and these ints come from one
}
