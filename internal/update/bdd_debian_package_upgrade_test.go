//go:build linux

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

const debianReloadCall = "--user daemon-reload\n"
const reloadHint = "systemctl --user daemon-reload"

type debianPostinstStand struct {
	args                []string
	systemd, alternate  bool
	helper, query, dpkg bool
	version, result     string
}

func runDebianPostinst(t *testing.T, stand debianPostinstStand) (string, string) {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "systemd")
	if stand.systemd {
		if err := os.Mkdir(marker, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile("../../packaging/scripts/postinstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("postinst", strings.ReplaceAll(string(body), "/run/systemd/system", marker))
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cat, filepath.Join(dir, "cat")); err != nil {
		t.Fatal(err)
	}
	if stand.query {
		write("dpkg-query", "#!/bin/sh\n[ \"$*\" = '-W -f=${Version} init-system-helpers' ] || exit 2\n[ -n \"$VERSION\" ] || exit 1\nprintf '%s' \"$VERSION\"\n")
	}
	if stand.dpkg {
		write("dpkg", "#!/bin/sh\n[ \"$*\" = \"--compare-versions $VERSION ge 1.66\" ] || exit 2\ncase $VERSION in 1.66|1.69~deb13u1) exit 0;; *) exit 1;; esac\n")
	}
	if stand.helper {
		write("deb-systemd-invoke", "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CALLS\"\nexit \"$RESULT\"\n")
	}
	write("systemctl", "#!/bin/sh\nprintf 'systemctl %s\\n' \"$*\" >> \"$CALLS\"\nexit 1\n")
	callsFile := filepath.Join(dir, "calls")
	root := ""
	if stand.alternate {
		root = filepath.Join(dir, "target")
	}
	cmd := exec.Command("/bin/sh", append([]string{filepath.Join(dir, "postinst")}, stand.args...)...)
	cmd.Env = []string{"PATH=" + dir, "DPKG_ROOT=" + root, "CALLS=" + callsFile, "VERSION=" + stand.version, "RESULT=" + stand.result}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("postinst: %v\n%s", err, output)
	}
	calls, err := os.ReadFile(callsFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(calls), string(output)
}

func supportedDebianPostinst() debianPostinstStand {
	return debianPostinstStand{
		args: []string{"configure", "1.5.68-1"}, systemd: true,
		helper: true, query: true, dpkg: true, version: "1.66", result: "0",
	}
}

func TestDebianPackageUpgradeFeature(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			var stand debianPostinstStand
			var calls, output string
			ctx.Step(`^systemd is running and init-system-helpers supports user daemon-reload$`, func() {
				stand = supportedDebianPostinst()
			})
			ctx.Step(`^the Debian postinst configures Coddy with a previous version$`, func() {
				calls, output = runDebianPostinst(t, stand)
			})
			ctx.Step(`^the only service command is deb-systemd-invoke --user daemon-reload$`, func() error {
				if calls != debianReloadCall || strings.Contains(output, reloadHint) {
					return fmt.Errorf("unexpected calls %q or output %q", calls, output)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/debian_package_upgrade.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("Debian package upgrade feature failed")
	}
}

func TestDebianPostinstReloadEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*debianPostinstStand)
		calls  string
		hint   bool
	}{
		{name: "fresh deb", change: func(s *debianPostinstStand) { s.args = []string{"configure", ""} }},
		{name: "fresh rpm", change: func(s *debianPostinstStand) { s.args = []string{"1"} }},
		{name: "rpm upgrade", change: func(s *debianPostinstStand) { s.args = []string{"2"} }},
		{name: "abort upgrade", change: func(s *debianPostinstStand) { s.args = []string{"abort-upgrade", "1.5.68-1"} }},
		{name: "no running systemd", change: func(s *debianPostinstStand) { s.systemd = false }},
		{name: "alternate root", change: func(s *debianPostinstStand) { s.alternate = true }},
		{name: "helper missing", change: func(s *debianPostinstStand) { s.helper = false }, hint: true},
		{name: "dpkg-query missing", change: func(s *debianPostinstStand) { s.query = false }, hint: true},
		{name: "dpkg missing", change: func(s *debianPostinstStand) { s.dpkg = false }, hint: true},
		{name: "query failed", change: func(s *debianPostinstStand) { s.version = "" }, hint: true},
		{name: "unsupported helper", change: func(s *debianPostinstStand) { s.version = "1.65" }, hint: true},
		{name: "modern helper", change: func(s *debianPostinstStand) { s.version = "1.69~deb13u1" }, calls: debianReloadCall},
		{name: "reload failed", change: func(s *debianPostinstStand) { s.result = "1" }, calls: debianReloadCall, hint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stand := supportedDebianPostinst()
			tc.change(&stand)
			calls, output := runDebianPostinst(t, stand)
			if calls != tc.calls || strings.Contains(output, reloadHint) != tc.hint {
				t.Errorf("got calls %q and output %q; want calls %q and hint %t", calls, output, tc.calls, tc.hint)
			}
		})
	}
}
