package tools

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"os/exec"
	"path/filepath"
	"testing"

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

func TestComputerUseDriver(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("Python not installed")
	}
	// Never import desktop libraries or touch the runner's display.
	cmd := exec.CommandContext(t.Context(), python, "-I", "-c", "__name__='test'\n"+desktopDriver+"\n"+driverChecks)
	platform.AdaptCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

const driverChecks = `
from unittest.mock import Mock, call
gui = Mock(KEYBOARD_KEYS=['ctrl','a'])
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
gui.dragTo.assert_called_once_with(1950,1120,duration=0.25,button="left")
assert run("wait",timeout_ms=5)["changed"] is False
run("scroll", x=0, y=0, steps=-4)
gui.scroll.assert_called_once_with(-4)
run("key", key="ctrl+a")
gui.hotkey.assert_called_once_with("ctrl","a")
run("type", text="example")
gui.write.assert_called_once_with("example",interval=0.01)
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
