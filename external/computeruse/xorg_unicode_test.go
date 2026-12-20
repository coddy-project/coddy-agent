//go:build computeruse && linux && !android

package computeruse

import (
	"bufio"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestXorgUnicodeGTK(t *testing.T) {
	bins := make(map[string]string)
	for _, name := range []string{"Xvfb", "dbus-daemon", "python3", "setxkbmap"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("%s is not installed", name)
		}
		bins[name] = path
	}
	probe := exec.CommandContext(t.Context(), bins["python3"], "-c", `import gi; gi.require_version('Gtk', '3.0'); from gi.repository import Gtk`)
	platform.AdaptCommand(probe)
	if err := probe.Run(); err != nil {
		t.Skip("Python GTK 3 bindings are not installed")
	}
	display := startXorgTestDisplay(t)
	t.Setenv("DISPLAY", display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "Xauthority"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	if err := os.Mkdir(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("GDK_BACKEND", "x11")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("AT_SPI_BUS_ADDRESS", "")
	t.Setenv("NO_AT_BRIDGE", "0")
	t.Setenv("GIO_USE_VFS", "local")
	bus := startXorgTestChild(t, bins["dbus-daemon"], "--session", "--nofork", "--print-address=1")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", readXorgTestLine(t, bus))
	setLayout := func(value string) {
		t.Helper()
		layout := exec.CommandContext(t.Context(), bins["setxkbmap"], "-display", display, "-layout", value)
		platform.AdaptCommand(layout)
		if out, err := layout.CombinedOutput(); err != nil {
			t.Fatalf("set Xvfb keymap %s: %v: %s", value, err, out)
		}
	}
	setLayout("us,ru")
	const entry = `
import gi, json
gi.require_version('Gtk', '3.0')
from gi.repository import GLib, Gtk
window = Gtk.Window()
field = Gtk.Entry()
field.set_text('pré Ω')
window.add(field)
window.show_all()
field.grab_focus()
print(window.get_window().get_xid(), flush=True)
def ready():
    if not window.is_active():
        return True
    field.set_position(4)
    print('focused', flush=True)
    field.connect('changed', lambda entry: print(json.dumps(entry.get_text(), ensure_ascii=False), flush=True))
    return False
GLib.timeout_add(10, ready)
Gtk.main()
`
	child := startXorgTestChild(t, bins["python3"], "-u", "-c", entry)
	windowID, err := strconv.ParseUint(readXorgTestLine(t, child), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	c, err := xgb.NewConnDisplay(display)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if err := xproto.SetInputFocusChecked(c, xproto.InputFocusParent, xproto.Window(windowID), xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatal(err)
	}
	if got := readXorgTestLine(t, child); got != "focused" {
		t.Fatalf("GTK did not focus the entry: %q", got)
	}
	clipboard, err := xproto.InternAtom(c, false, 9, "CLIPBOARD").Reply()
	if err != nil {
		t.Fatal(err)
	}
	owner := xproto.Setup(c).DefaultScreen(c).Root
	for _, atom := range []xproto.Atom{xproto.AtomPrimary, clipboard.Atom} {
		if err := xproto.SetSelectionOwnerChecked(c, owner, atom, xproto.TimeCurrentTime).Check(); err != nil {
			t.Fatal(err)
		}
	}
	d, closeDriver, err := openXorg(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDriver)
	x := d.(*xorgDesktop)
	before, err := x.keymap()
	if err != nil {
		t.Fatal(err)
	}
	setXorgTestGroup(t, x, 1)
	if group, err := x.keyboardState(before); err != nil || group != 1 {
		t.Fatalf("XKB group = %d, %v; want active Russian group 1", group, err)
	}
	target, err := d.resolve("", false)
	if err != nil {
		t.Fatal(err)
	}
	input := func(name, text, key string) error {
		_, err := d.input(t.Context(), target, action{Name: name, Text: text, Key: key}, image.Point{}, image.Point{})
		return err
	}
	const text = "Hello, Привет 世界 🙂! "
	const suffix = "ASCII again "
	const filled = "pré " + text + suffix + "Ω"
	for _, edit := range []struct{ text, want string }{
		{text, "pré " + text + "Ω"},
		{suffix, filled},
	} {
		if err := input("type", edit.text, ""); err != nil {
			t.Fatal(err)
		}
		if got := readXorgTestLine(t, child); got != `"`+edit.want+`"` {
			t.Fatalf("GTK entry = %s; want %q", got, edit.want)
		}
	}
	after, err := x.keymap()
	if err != nil || after.min != before.min || after.stride != before.stride || !slices.Equal(after.syms, before.syms) {
		t.Fatalf("X11 keyboard mapping changed or disappeared: %v", err)
	}
	for _, atom := range []xproto.Atom{xproto.AtomPrimary, clipboard.Atom} {
		r, err := xproto.GetSelectionOwner(c, atom).Reply()
		if err != nil || r == nil || r.Owner != owner {
			t.Fatalf("X selection %d owner changed: %v, %v", atom, r, err)
		}
	}
	// Copy the entire entry, delete the selected text,
	// and paste at the beginning. All three chords run with Russian active.
	for _, key := range []string{"Ctrl+a", "Ctrl+c"} {
		if err := input("key", "", key); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := xproto.GetSelectionOwner(c, clipboard.Atom).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if r != nil && r.Owner != 0 && r.Owner != owner {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("GTK did not take ownership of CLIPBOARD after Ctrl+c")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := input("type", "新", ""); err == nil || !strings.Contains(err.Error(), "clear the text selection") {
		t.Fatalf("typing over a selection = %v; want a safe refusal", err)
	}
	if err := input("key", "", "backspace"); err != nil {
		t.Fatal(err)
	}
	if got := readXorgTestLine(t, child); got != `""` {
		t.Fatalf("GTK entry after Backspace = %s", got)
	}
	if err := input("key", "", "Ctrl+v"); err != nil {
		t.Fatal(err)
	}
	if got := readXorgTestLine(t, child); got != `"`+filled+`"` {
		t.Fatalf("GTK entry after Ctrl+a/c/v = %s; want %q", got, filled)
	}
	if group, err := x.keyboardState(before); err != nil || group != 1 {
		t.Fatalf("XKB group changed after typing and shortcuts: %d, %v", group, err)
	}
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	for _, held := range []string{"shift", "f1"} {
		code, _ := before.lookup(xproto.Keysym(namedKeysyms[held]))
		if err := xtest.FakeInputChecked(c, xproto.KeyPress, code, 0, owner, 0, 0, 0).Check(); err != nil {
			t.Fatal(err)
		}
		typingErr := input("type", "新", "")
		shortcutErr := input("key", "", "Ctrl+a")
		if err := xtest.FakeInputChecked(c, xproto.KeyRelease, code, 0, owner, 0, 0, 0).Check(); err != nil {
			t.Fatal(err)
		}
		if typingErr == nil || shortcutErr == nil {
			t.Fatalf("accepted input with %s held: type %v, shortcut %v", held, typingErr, shortcutErr)
		}
	}
	setLayout("us,de")
	setXorgTestGroup(t, x, 1)
	if err := input("key", "", "Ctrl+a"); err != nil {
		t.Fatal(err)
	}
	if err := input("key", "", "Ctrl+z"); err == nil {
		t.Fatalf("shortcut under alternate Latin layout = %v; want a safe refusal", err)
	}
}

func setXorgTestGroup(t *testing.T, d *xorgDesktop, group byte) {
	t.Helper()
	opcode, err := d.xkbOpcode()
	if err != nil {
		t.Fatal(err)
	}
	// XKB LatchLockState: lockGroup=true, with other state left unchanged.
	buf := []byte{opcode, 5, 4, 0, 0, 1, 0, 0, 1, group, 0, 0, 0, 0, 0, 0}
	cookie := d.conn.NewCookie(true, false)
	d.conn.NewRequest(buf, cookie)
	if err := cookie.Check(); err != nil {
		t.Fatal(err)
	}
}

func startXorgTestChild(t *testing.T, name string, args ...string) *bufio.Reader {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	platform.AdaptCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return bufio.NewReader(out)
}

func readXorgTestLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	type line struct {
		value string
		err   error
	}
	ready := make(chan line, 1)
	go func() {
		value, err := r.ReadString('\n')
		ready <- line{value, err}
	}()
	select {
	case got := <-ready:
		if got.err != nil {
			t.Fatal(fmt.Errorf("read Xorg test child: %w", got.err))
		}
		return strings.TrimSpace(got.value)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Xorg test child")
		return ""
	}
}
