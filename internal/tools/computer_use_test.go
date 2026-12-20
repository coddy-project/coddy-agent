package tools

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/computeruse"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestComputerUseOptIn(t *testing.T) {
	t.Setenv("CODDY_COMPUTER_USE", "")
	for _, path := range []string{"", "python", "./python"} {
		t.Setenv("CODDY_COMPUTER_USE_PYTHON", path)
		if _, ok := NewRegistry().Get(ToolComputerUse); ok {
			t.Fatalf("enabled for %q", path)
		}
	}
	t.Setenv("CODDY_COMPUTER_USE_PYTHON", filepath.Join(t.TempDir(), "python"))
	tool, ok := NewRegistry().Get(ToolComputerUse)
	if !ok || !tool.RequiresPermission {
		t.Fatal("missing permission gate")
	}
	refusal := errors.New("text-only model")
	env := &Env{ImageRefusal: func() error { return refusal }, AttachImage: func(string, string, []byte) error { t.Fatal("unexpected capture"); return nil }}
	if _, err := tool.Execute(t.Context(), `{"action":"click","x":0,"y":0}`, env); !errors.Is(err, refusal) {
		t.Fatalf("expected refusal before driver start, got %v", err)
	}
	t.Setenv("CODDY_COMPUTER_USE", "off")
	if _, ok := NewRegistry().Get(ToolComputerUse); ok {
		t.Fatal("off must disable the Python driver too")
	}
	t.Setenv("CODDY_COMPUTER_USE", "native")
	t.Setenv("CODDY_COMPUTER_USE_PYTHON", "")
	if _, ok := NewRegistry().Get(ToolComputerUse); ok != computeruse.NativeAvailable {
		t.Fatal("unexpected native availability")
	}
}

func TestComputerUseImage(t *testing.T) {
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 2)), nil); err != nil {
		t.Fatal(err)
	}
	calls := 0
	env := &Env{AttachImage: func(name, mime string, p []byte) error {
		calls++
		if name != "screen.jpg" || mime != "image/jpeg" || !bytes.Equal(p, data.Bytes()) {
			t.Fatal("incorrect attachment")
		}
		return nil
	}}
	header := `{"width":4,"height":2,"x":1,"y":0}`
	out := append([]byte(header+"\n"), data.Bytes()...)
	if got, err := attachDesktopFrame(env, out); err != nil || got != header {
		t.Fatalf("metadata %q, %v", got, err)
	}
	for _, bad := range [][]byte{nil, out[:len(out)-3], append([]byte("{}\n"), data.Bytes()...)} {
		if _, err := attachDesktopFrame(env, bad); err == nil {
			t.Error("accepted invalid frame")
		}
	}
	if calls != 1 {
		t.Errorf("%d frames attached", calls)
	}
}

func computerUseTestPython(t *testing.T) string {
	t.Helper()
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("Python not installed")
	}
	return python
}

func testComputerUseDriver(t *testing.T, checks string) {
	t.Helper()
	python := computerUseTestPython(t)
	// Never import desktop libraries or touch the runner's display.
	cmd := exec.CommandContext(t.Context(), python, "-I", "-c", "__name__='test'\n"+desktopDriver+"\n"+checks)
	platform.AdaptCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestComputerUseDriver(t *testing.T) { testComputerUseDriver(t, driverChecks) }

func TestComputerUseDriverCursorRoundTrip(t *testing.T) {
	testComputerUseDriver(t, `
from unittest.mock import Mock
gui, grab = Mock(), Mock()
gui.moveTo.side_effect = lambda x, y, **kwargs: setattr(gui.position, 'return_value', (x, y))
gui.size.return_value = (1700, 1700)
time.sleep = Mock()
time.monotonic = Mock(side_effect=range(100))
for region in ({}, {'region': dict(x=1, y=1, width=1599, height=1599)}):
    for x, y in ((1, 2), (799, 800), (1599, 1599)):
        meta, _ = perform(gui, grab, dict(action='move', x=x, y=y, **region))
        assert (meta['x'], meta['y']) == (x, y), meta
`)
}

func TestComputerUseDriverCancelsInput(t *testing.T) {
	testComputerUseDriver(t, `
from unittest.mock import Mock, call
from threading import Event
gui = Mock(KEYBOARD_KEYS=['ctrl', 'a', 'b'], FAILSAFE=True)
gui.size.return_value = (640, 480)
grab = Mock()
cancelled = Event()
def run(args):
    try:
        perform(gui, grab, args, cancelled.is_set)
    except InterruptedError:
        return
    raise AssertionError('action did not cancel')

# Cancellation during the initial capture must not inject input.
grab.side_effect = lambda **kwargs: cancelled.set() or Mock()
run(dict(action='click', x=20, y=30))
assert gui.method_calls == [call.size()], gui.method_calls

grab.side_effect = None
def release(**kwargs):
    assert gui.FAILSAFE is False

cancelled.clear()
gui.reset_mock()
gui.dragTo.side_effect = lambda *args, **kwargs: cancelled.set()
gui.mouseUp.side_effect = release
run(dict(action='drag', x=20, y=30, to_x=40, to_y=50))
assert gui.method_calls == [call.size(), call.moveTo(20, 30),
    call.mouseDown(button='left', _pause=False),
    call.dragTo(40, 50, duration=0.25, button='left', mouseDownUp=False, _pause=False),
    call.mouseUp(button='left', _pause=False)], gui.method_calls
assert gui.FAILSAFE is True

cancelled.clear()
gui.reset_mock()
def press(key, **kwargs):
    if key == 'a':
        cancelled.set()
gui.keyDown.side_effect = press
gui.keyUp.side_effect = lambda key, **kwargs: release(**kwargs)
run(dict(action='key', key='ctrl+a+b'))
assert gui.method_calls == [call.size(), call.keyDown('ctrl', _pause=False),
    call.keyDown('a', _pause=False), call.keyUp('a', _pause=False),
    call.keyUp('ctrl', _pause=False)], gui.method_calls
assert gui.FAILSAFE is True
`)
}

func TestComputerUseDriverCancellationPipe(t *testing.T) {
	python := computerUseTestPython(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	marker := filepath.Join(t.TempDir(), "input-state")
	script := "__name__='test'\n" + desktopDriver + "\nmarker=" + strconv.Quote(marker) + `
from pathlib import Path
from unittest.mock import Mock
state = Path(marker)
args, cancelled = read_request(sys.stdin.buffer.raw)
gui = Mock(FAILSAFE=True)
gui.size.return_value = (640, 480)
def drag(*args, **kwargs):
    state.write_text('pressed')
    while not cancelled():
        time.sleep(0.01)
gui.dragTo.side_effect = drag
gui.mouseUp.side_effect = lambda **kwargs: state.write_text('released')
try:
    perform(gui, Mock(), args, cancelled)
except InterruptedError:
    pass
`
	done := make(chan error, 1)
	go func() {
		_, err := runDesktopDriver(ctx, python, script, "{\n\"action\":\"drag\",\"x\":20,\"y\":30,\"to_x\":40,\"to_y\":50\n}")
		done <- err
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("driver exited before cancellation: %v", err)
		case <-ctx.Done():
			t.Fatalf("fake input did not start: %v", <-done)
		case <-ticker.C:
			if data, err := os.ReadFile(marker); err == nil && string(data) == "pressed" {
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
				if data, err := os.ReadFile(marker); err != nil || string(data) != "released" {
					t.Fatalf("fake input not released: %q, %v", data, err)
				}
				return
			}
		}
	}
}

func TestComputerUseDriverPipeExit(t *testing.T) {
	python := computerUseTestPython(t)
	script := "__name__='test'\n" + desktopDriver + `
args, _ = read_request(sys.stdin.buffer.raw)
if args['block']:
    time.sleep(20)
print('finished')
`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if out, err := runDesktopDriver(ctx, python, script, `{"block":false}`); err != nil || string(bytes.TrimSpace(out)) != "finished" {
		t.Fatalf("expected successful exit with stdin open, got %q, %v", out, err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	start := time.Now()
	if _, err := runDesktopDriver(ctx, python, script, `{"block":true}`); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("uncooperative driver was not killed promptly: %s", elapsed)
	}
}

const driverChecks = `
from unittest.mock import Mock, call
gui = Mock(KEYBOARD_KEYS=['ctrl','a'], FAILSAFE=True)
gui.size.return_value = (3840, 2160)
gui.position.return_value = (1921, 1081)
grab = Mock()
def run(action, **kwargs):
    gui.reset_mock()
    return perform(gui, grab, dict(action=action, **kwargs))[0]
time.sleep = Mock()
time.monotonic = Mock(side_effect=range(100))
meta = run("screenshot")
assert meta == dict(action="screenshot", width=1600, height=900, x=800, y=450,changed=False)
grab.assert_called_once_with(bbox=(0, 0, 3840, 2160))
grab.return_value.convert.return_value.resize.assert_called_once_with((1600,900))
run("click", x=800, y=450)
gui.click.assert_called_once_with(1921,1081,button="left")
run("right_click", x=1, y=1)
gui.click.assert_called_once_with(3,3,button="right")
run("double_click", x=0, y=0)
gui.doubleClick.assert_called_once_with(1,1,interval=0.08)
run("move", x=1599, y=899)
gui.moveTo.assert_called_once_with(3838,2158)
run("drag", x=1,y=2,to_x=30,to_y=40,region=dict(x=800,y=450,width=200,height=100))
gui.moveTo.assert_called_once_with(1921,1082)
gui.mouseDown.assert_called_once_with(button="left", _pause=False)
gui.dragTo.assert_called_once_with(1950,1120,duration=0.25,button="left",mouseDownUp=False,_pause=False)
gui.mouseUp.assert_called_once_with(button="left", _pause=False)
assert run("wait",timeout_ms=5)["changed"] is False
run("scroll", x=0, y=0, steps=-4)
gui.scroll.assert_called_once_with(-4)
run("key", key="ctrl+a")
assert gui.method_calls[1:5] == [call.keyDown('ctrl', _pause=False), call.keyDown('a', _pause=False),
    call.keyUp('a', _pause=False), call.keyUp('ctrl', _pause=False)], gui.method_calls
run("type", text="example")
assert gui.write.call_args_list == [call(char, _pause=False) for char in 'example']
for args in [dict(action="click",x=x,y=0) for x in (-1, 1600, True, 1.2)] + [
    dict(action="click",x=5),dict(action="scroll",x=2,y=2,steps=0),
    dict(action="type",text="bad\n"),dict(action="key",key="invalid"),
    dict(action="screenshot",x=1),dict(action="unknown")]:
    try:
        run(**args)
    except ValueError:
        assert gui.method_calls == [call.size()]
    else:
        raise AssertionError(args)
`
