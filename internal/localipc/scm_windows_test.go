package localipc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsRecordRejectsReparsePoint(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := writeRecordFile(target, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	path := recordPath(dir)
	if err := os.Symlink(target, path); err != nil {
		if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	if _, _, err := readRecordFile(path); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("linked record: %v", err)
	}
}

func TestWindowsRecordRejectsUnrelatedReader(t *testing.T) {
	path := recordPath(t.TempDir())
	if err := writeRecordFile(path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	user, err := currentSID()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user + ")(A;;FR;;;LS)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRecordFile(path); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("record readable by LocalService: %v", err)
	}
}
