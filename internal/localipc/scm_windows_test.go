package localipc

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The native SCM e2e invokes this from the installer's interactive account.
func TestInstalledSCMPipe(t *testing.T) {
	home := os.Getenv("CODDY_TEST_SCM_HOME")
	if home == "" {
		t.Skip("requires the native Windows service e2e")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rec, err := readRecord(home)
	if err != nil {
		t.Fatal(err)
	}
	if rec.ownerSID != serviceSID {
		t.Fatal("record is not owned by NT SERVICE\\Coddy")
	}
	if f, err := os.OpenFile(recordPath(home), os.O_WRONLY, 0); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("operator write access to service credential: %v", err)
	}
	forged := rec
	forged.PID = os.Getpid()
	if conn, err := dial(ctx, forged); !errors.Is(err, ErrUnsafe) {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("incorrect pipe PID: %v", err)
	}
	forged = rec
	forged.ownerSID, err = currentSID()
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := dial(ctx, forged); !errors.Is(err, ErrUnsafe) {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("incorrect pipe owner: %v", err)
	}
	c, err := Connect(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://local/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
}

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
