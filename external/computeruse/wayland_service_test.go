//go:build computeruse && linux && !android

package computeruse

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/cucumber/godog"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

func TestWaylandService(t *testing.T) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE"} {
		t.Setenv(key, "")
	}
	bus := startXorgTestChild(t, daemon, "--session", "--nofork", "--print-address=1")
	address := readXorgTestLine(t, bus)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close test bus: %v", err)
		}
	}()
	for _, name := range []string{"org.freedesktop.systemd1", desktopPortal} {
		if _, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
	}
	const manager = "org.freedesktop.systemd1.Manager"
	props, err := prop.Export(conn, "/org/freedesktop/systemd1", prop.Map{manager: {"Environment": {Value: []string{"LANG=C"}}}})
	if err != nil {
		t.Fatal(err)
	}
	const denial = "test portal denied consent"
	create := func(portalOptions) (dbus.ObjectPath, *dbus.Error) {
		return "", dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{denial})
	}
	if err := conn.ExportMethodTable(map[string]any{"CreateSession": create}, portalPath, strings.TrimSuffix(remoteDesktop, ".")); err != nil {
		t.Fatal(err)
	}
	suite := godog.TestSuite{Options: &godog.Options{Format: "progress", Paths: []string{"../../features/wayland_service.feature"}, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^Coddy started without a display on the user bus$`, func() error {
			_, _, err := RunNative(t.Context(), `{"action":"screenshot"}`)
			if err == nil || !strings.Contains(err.Error(), "graphical desktop session") {
				return fmt.Errorf("before login: %v", err)
			}
			return nil
		})
		s.Step(`^the user manager imports a Wayland session$`, func() { props.SetMust(manager, "Environment", []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-0"}) })
		s.Step(`^automatic and explicit Wayland capture request portal consent without a restart$`, func() error {
			for _, backend := range []string{"auto", "wayland"} {
				opts := DefaultOptions()
				opts.Backend = backend
				_, _, err := RunConfigured(t.Context(), `{"action":"screenshot"}`, opts)
				if err == nil || !strings.Contains(err.Error(), denial) {
					return fmt.Errorf("%s: expected portal denial, got %v", backend, err)
				}
			}
			if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "" {
				return fmt.Errorf("process environment changed")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("Wayland service scenario failed")
	}
}
