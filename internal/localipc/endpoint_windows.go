//go:build windows

package localipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// NT SERVICE\Coddy (sc.exe showsid Coddy). Comparing numeric token SIDs does
// not require loading a profile or resolving a virtual account through a DC.
const serviceSID = "S-1-5-80-3949790260-1928706124-605098940-3753226434-2583809554"

// GENERIC_WRITE includes FILE_CREATE_PIPE_INSTANCE. Never grant that right to
// a client: it could create a second server instance under the genuine name.
const pipeClientAccess = windows.FILE_GENERIC_READ | windows.FILE_WRITE_DATA

var serviceOperator string

// SetServiceOperator is called once, before starting the SCM runtime. The SID
// comes from the installer's token via the protected SCM registration, not a
// file in the home. An older registration stays private until reinstalled.
func SetServiceOperator(value string) error {
	user, err := currentSID()
	if err != nil {
		return err
	}
	if user != serviceSID {
		return errors.New("IPC operator registration requires the Coddy service identity")
	}
	sid, err := windows.StringToSid(value)
	if err != nil {
		return fmt.Errorf("invalid IPC operator SID: %w", err)
	}
	serviceOperator = sid.String()
	return nil
}

func currentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

func ipcDescriptor(operatorRights uint32) (string, error) {
	owner, err := currentSID()
	if err != nil {
		return "", err
	}
	s := "O:" + owner + "D:P(A;;GA;;;" + owner + ")"
	if owner == serviceSID && serviceOperator != "" {
		s += fmt.Sprintf("(A;;0x%x;;;%s)", operatorRights, serviceOperator)
	}
	return s, nil
}

func endpointAddress(home string) (string, string, error) {
	digest := sha256.Sum256([]byte(strings.ToLower(home)))
	return "pipe", `\\.\pipe\coddy-local-ipc-` + hex.EncodeToString(digest[:16]), nil
}

func listen(home string) (net.Listener, record, error) {
	network, address, err := endpointAddress(home)
	if err != nil {
		return nil, record{}, err
	}
	sd, err := ipcDescriptor(pipeClientAccess)
	if err != nil {
		return nil, record{}, err
	}
	listener, err := winio.ListenPipe(address, &winio.PipeConfig{SecurityDescriptor: sd})
	if err != nil {
		return nil, record{}, err
	}
	return listener, record{Network: network, Address: address}, nil
}

func handleOwner(h windows.Handle) (string, error) {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	sid, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	return sid.String(), nil
}

func dial(ctx context.Context, rec record) (net.Conn, error) {
	conn, err := winio.DialPipeAccess(ctx, rec.Address, pipeClientAccess)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	f, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		_ = conn.Close()
		return nil, ErrUnsafe
	}
	h := windows.Handle(f.Fd())
	var pid uint32
	owner, err := handleOwner(h)
	if err != nil || owner != rec.ownerSID || windows.GetNamedPipeServerProcessId(h, &pid) != nil || int(pid) != rec.PID {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: pipe server does not match endpoint record", ErrUnsafe)
	}
	return conn, nil
}

// The pipe kernel object enforces the protected DACL before Accept.
func sameUserPeer(net.Conn) error { return nil }

// An inaccessible process can be the SCM runtime. Only treat a confirmed
// exit/nonexistent PID as stale; dial checks identity on the pipe itself.
func recordPIDAlive(pid int) bool {
	if pid <= 0 || uint64(pid) > math.MaxUint32 {
		return false
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	result, err := windows.WaitForSingleObject(h, 0)
	return err != nil || result != windows.WAIT_OBJECT_0
}
