package localipc

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Resolve the home itself. filepath.EvalSymlinks enumerates every ancestor on
// Windows, which a virtual service account cannot do under the user's profile.
func canonicalHome(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	const pathLimit = 32768
	var buf [pathLimit]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], pathLimit, 0)
	if err != nil {
		return "", err
	}
	if n >= pathLimit {
		return "", windows.ERROR_FILENAME_EXCED_RANGE
	}
	path = windows.UTF16ToString(buf[:n])
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(path, `\\?\`), nil
}

// Open the reparse point itself and inspect the same handle we use for I/O.
func ipcFile(path string, access, share, disposition uint32, sa *windows.SecurityAttributes) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, access, share, sa, disposition, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		_ = f.Close()
		return nil, fmt.Errorf("%w: expected a single-link regular IPC file", ErrUnsafe)
	}
	return f, nil
}

func openOwnerLock(path string) (*os.File, error) {
	return ipcFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.OPEN_ALWAYS, nil)
}

func readRecordFile(path string) ([]byte, string, error) {
	f, err := ipcFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, windows.OPEN_EXISTING, nil)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, "", fmt.Errorf("%w: cannot read the IPC record; for an older Windows service registration rerun `coddy serve install` with the same home and config, elevated as the intended operator", ErrUnsafe)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrUnavailable
	}
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	owner, err := recordFileOwner(windows.Handle(f.Fd()))
	if err != nil {
		return nil, "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, 16385))
	if len(b) > 16384 {
		return nil, "", ErrUnsafe
	}
	return b, owner, err
}

// Check the effective descriptor rather than trusting a path's location or
// assuming the filesystem honored the descriptor supplied to CreateFile.
func recordFileOwner(h windows.Handle) (string, error) {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	sid, _, err := sd.Owner()
	if err != nil {
		return "", err
	}
	owner := sid.String()
	user, err := currentSID()
	if err != nil {
		return "", err
	}
	if owner != user && owner != serviceSID {
		return "", fmt.Errorf("%w: unexpected IPC record owner", ErrUnsafe)
	}
	control, _, err := sd.Control()
	if err != nil {
		return "", err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return "", err
	}
	if control&windows.SE_DACL_PROTECTED == 0 || acl == nil || acl.AceCount == 0 {
		return "", fmt.Errorf("%w: unprotected IPC record", ErrUnsafe)
	}
	reader := user
	if user == serviceSID {
		reader = serviceOperator
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return "", err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return "", ErrUnsafe
		}
		principal := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String() //nolint:gosec // GetAce returned an ACCESS_ALLOWED_ACE; its inline SID starts at SidStart.
		if principal == owner {
			continue
		}
		if owner != serviceSID || principal != reader || ace.Mask != windows.FILE_GENERIC_READ {
			return "", fmt.Errorf("%w: unexpected access to IPC record", ErrUnsafe)
		}
	}
	return owner, nil
}

func writeRecordFile(path string, data []byte) error {
	sddl, err := ipcDescriptor(windows.FILE_GENERIC_READ)
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	tmp := path + "." + rand.Text()
	f, err := ipcFile(tmp, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, windows.CREATE_NEW, &sa)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if _, err = recordFileOwner(windows.Handle(f.Fd())); err == nil {
		_, err = f.Write(data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
