//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	desktopPortal  = "org.freedesktop.portal.Desktop"
	portalPath     = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	remoteDesktop  = "org.freedesktop.portal.RemoteDesktop."
	screenCast     = "org.freedesktop.portal.ScreenCast."
	portalResponse = "org.freedesktop.portal.Request.Response"
	portalClosed   = "org.freedesktop.portal.Session.Closed"
)

type portalOptions = map[string]dbus.Variant

type waylandPortal interface {
	waylandStreamPortal
	close()
	request(context.Context, string, portalOptions, ...any) (portalOptions, error)
	notify(context.Context, dbus.ObjectPath, string, ...any) error
}

type portalBus struct {
	conn            *dbus.Conn
	signals         chan *dbus.Signal
	owner           string
	session         dbus.ObjectPath
	mu              sync.Mutex
	closed          bool
	streamDone      <-chan struct{}
	checks          chan chan error
	watchStop       <-chan struct{}
	keyboardGranted bool
}

func localSessionBusAddress() (string, error) {
	// ConnectSessionBus can run dbus-launch. Require an existing local bus.
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if !strings.HasPrefix(address, "unix:") || strings.Contains(address, ";") {
		return "", errors.New("using Wayland requires a local D-Bus session address")
	}
	return address, nil
}

func connectPortal(ctx context.Context) (*portalBus, error) {
	address, err := localSessionBusAddress()
	if err != nil {
		return nil, err
	}
	conn, err := dbus.Connect(address)
	if err != nil {
		return nil, fmt.Errorf("connecting to the Wayland session bus: %w", err)
	}
	b := &portalBus{conn: conn, signals: make(chan *dbus.Signal, 16)}
	conn.Signal(b.signals)
	// Subscribe before dispatch: the reply signal can precede the method return.
	for _, name := range []string{"org.freedesktop.portal.Request", "org.freedesktop.portal.Session"} {
		if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(desktopPortal), dbus.WithMatchInterface(name)); err != nil {
			b.close()
			return nil, err
		}
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, desktopPortal)); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

func (b *portalBus) close() {
	b.mu.Lock()
	closed := b.closed
	b.closed = true
	b.mu.Unlock()
	if b.session != "" && !closed {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		b.conn.Object(b.owner, b.session).CallWithContext(ctx, "org.freedesktop.portal.Session.Close", dbus.FlagNoReplyExpected)
	}
	// This connection belongs to just one portal session. Disconnect also drops any
	// requests still pending when the script was cancelled.
	_ = b.conn.Close()
}

var errPortalClosed = errors.New("the Wayland portal session closed")

func (b *portalBus) revoked(sig *dbus.Signal) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.revokedLocked(sig)
}

func (b *portalBus) revokedLocked(sig *dbus.Signal) bool {
	if b.closed {
		return true
	}
	if sig == nil || (sig.Sender == b.owner && sig.Name == portalClosed && sig.Path == b.session) || b.ownerLost(sig) {
		b.closed = true
	}
	return b.closed
}

func (b *portalBus) ownerLost(sig *dbus.Signal) bool {
	return sig.Sender == "org.freedesktop.DBus" && sig.Name == "org.freedesktop.DBus.NameOwnerChanged" &&
		len(sig.Body) == 3 && sig.Body[0] == desktopPortal && b.owner != "" && sig.Body[1] == b.owner
}

// Once the watcher starts it alone receives signals. A check must wait for
// any signal the watcher has received but not yet processed.
func (b *portalBus) checkSession() error {
	if b.checks == nil {
		return b.drainSignals()
	}
	reply := make(chan error)
	select {
	case <-b.watchStop:
		return errPortalClosed
	case b.checks <- reply:
		return <-reply
	}
}

func (b *portalBus) drainSignals() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for !b.closed {
		select {
		case sig := <-b.signals:
			b.revokedLocked(sig)
		case <-b.streamDone:
			return errPortalClosed
		default:
			return nil
		}
	}
	return errPortalClosed
}

func (b *portalBus) request(ctx context.Context, method string, opts portalOptions, args ...any) (portalOptions, error) {
	if err := b.checkSession(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	token := "coddy_" + rand.Text()
	opts["handle_token"] = dbus.MakeVariant(token)
	destination := b.owner
	if destination == "" {
		destination = desktopPortal
	}
	var path dbus.ObjectPath
	if err := b.conn.Object(destination, portalPath).CallWithContext(ctx, method, 0, append(args, opts)...).Store(&path); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if !path.IsValid() || !strings.HasSuffix(string(path), "/"+token) {
		return nil, errors.New("unexpected Wayland portal request handle")
	}
	if b.owner == "" {
		// Let the first method activate the service, then pin its unique sender.
		if err := b.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, desktopPortal).Store(&b.owner); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case <-ctx.Done():
			b.conn.Object(b.owner, path).Call("org.freedesktop.portal.Request.Close", dbus.FlagNoReplyExpected)
			return nil, ctx.Err()
		case sig := <-b.signals:
			if b.revoked(sig) {
				return nil, errPortalClosed
			}
			if sig.Sender != b.owner || sig.Path != path || sig.Name != portalResponse {
				continue
			}
			result, err := portalResult(sig.Body)
			if (method == remoteDesktop+"CreateSession" || method == screenCast+"CreateSession") && err == nil {
				handle, _ := result["session_handle"].Value().(string)
				if path := dbus.ObjectPath(handle); path.IsValid() && path != "/" {
					b.session = path
				}
			}
			if method == remoteDesktop+"Start" {
				devices, _ := result["devices"].Value().(uint32)
				b.keyboardGranted = err == nil && devices&1 != 0
			}
			return result, err
		}
	}
}

func portalResult(body []any) (portalOptions, error) {
	if len(body) != 2 {
		return nil, errors.New("invalid Wayland portal response")
	}
	code, ok := body[0].(uint32)
	result, valid := body[1].(portalOptions)
	if !ok || !valid || code != 0 {
		return nil, errors.New("the Wayland portal request failed or permission denied")
	}
	return result, nil
}

func (b *portalBus) notify(ctx context.Context, session dbus.ObjectPath, method string, args ...any) error {
	if err := b.checkSession(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	params := append([]any{session, portalOptions{}}, args...)
	return b.conn.Object(b.owner, portalPath).CallWithContext(ctx, remoteDesktop+method, 0, params...).Err
}

// Probe the lease's session object at the pinned portal owner. A successful
// Start alone does not establish that the object is still live.
func (b *portalBus) keyboardSessionActive(ctx context.Context, session dbus.ObjectPath) error {
	if err := b.checkSession(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !b.keyboardGranted || session == "" || session != b.session || b.owner == "" {
		return errors.New("keyboard permission is not active for this Wayland session")
	}
	var reply dbus.Variant
	if err := b.conn.Object(b.owner, session).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.portal.Session", "version").Store(&reply); err != nil {
		return fmt.Errorf("cannot confirm live Wayland keyboard session: %w", err)
	}
	// Some portal versions leave the property at its default of zero. It
	// is the reply from the still-exported session object that matters.
	if _, ok := reply.Value().(uint32); !ok {
		return errors.New("invalid Wayland session property")
	}
	return b.checkSession()
}
