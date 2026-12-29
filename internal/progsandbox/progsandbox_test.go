package progsandbox

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

func TestEnvironment(t *testing.T) {
	visible, withheld := environment([]string{
		"PATH=/bin", "LC_ALL=C", "PYTHONPATH=x", "OROCHI_X=1", "AWS_SECRET_ACCESS_KEY=s", "DB_URL=d", "DB_USER=u",
		"HTTPS_PROXY=http://user:password@proxy", "PATHS=p", "EMPTY=", "odd\x1b[2J=1",
	}, []string{"DB_*", "EMPTY"})
	if want := []string{"PATH=/bin", "LC_ALL=C", "PYTHONPATH=x", "OROCHI_X=1", "DB_URL=d", "DB_USER=u", "EMPTY="}; !reflect.DeepEqual(visible, want) {
		t.Errorf("visible: %q, want %q", visible, want)
	}
	if want := []string{"AWS_SECRET_ACCESS_KEY", "HTTPS_PROXY", "PATHS", "odd\uFFFD[2J"}; !reflect.DeepEqual(withheld, want) {
		t.Errorf("withheld: %q, want %q", withheld, want)
	}
	if visible, _ := environment([]string{"A=1"}, nil); visible == nil {
		t.Error("an empty environment is nil, which would stand for that of the process")
	}
}

func TestRefusalLog(t *testing.T) {
	var out bytes.Buffer
	l := newRefusalLog(&out, []string{"/usr/lib/python3.15"})
	for _, r := range []vm.SandboxRefusal{
		{Kind: vm.SandboxRefusedRead, What: "/srv/app/.env"},
		{Kind: vm.SandboxRefusedRead, What: "/srv/app/.env"}, // once
		{Kind: vm.SandboxRefusedRead, What: "/srv/it's here"},
		{Kind: vm.SandboxRefusedRead, What: "/x\n\x1b]0;title\a$(reboot)"},
		{Kind: vm.SandboxRefusedRead, What: "/usr"}, // on the way to the library
		{Kind: vm.SandboxRefusedWrite, What: "/srv/out"},
		{Kind: vm.SandboxRefusedWrite, What: "/srv/app/__pycache__/a.cpython-315.pyc.123"},
		{Kind: vm.SandboxRefusedNet, What: "example.com:443"},
		{Kind: vm.SandboxRefusedNet, What: "[2001:db8::1]:80"},
		{Kind: vm.SandboxRefusedNet},
		{Kind: vm.SandboxRefusedExec, What: "/bin/sh"},
		{Kind: vm.SandboxRefusedNever},
	} {
		l.refused(r)
	}
	want := `orochi: sandbox: refused to read /srv/app/.env; allow it with --allow-read /srv/app/.env
orochi: sandbox: refused to read /srv/it's here; allow it with --allow-read '/srv/it'\''s here'
orochi: sandbox: refused to read /x` + "\uFFFD\uFFFD" + `]0;title` + "\uFFFD" + `$(reboot); allow it with --allow-read '/x` + "\uFFFD\uFFFD" + `]0;title` + "\uFFFD" + `$(reboot)'
orochi: sandbox: refused to write /srv/out; allow it with --allow-write and this path, or a directory that holds it
orochi: sandbox: refused to reach example.com:443; allow it with --allow-net example.com:443
orochi: sandbox: refused to reach [2001:db8::1]:80; allow it with --allow-net '[2001:db8::1]:80'
orochi: sandbox: refused a socket; allow the hosts that the program needs with --allow-net HOST:PORT
orochi: sandbox: refused to start /bin/sh; allow it with --allow-exec
orochi: sandbox: refused an operation on other processes or on the whole system, which a sandbox never allows
`
	if out.String() != want {
		t.Errorf("the log is\n%s\nwant\n%s", out.String(), want)
	}
	// The program chooses the paths: their number is limited, and their length.
	out.Reset()
	l = newRefusalLog(&out, nil)
	for i := 0; i < 5*refusalLogLines; i++ {
		l.refused(vm.SandboxRefusal{Kind: vm.SandboxRefusedRead, What: fmt.Sprintf("/%d/%s", i, strings.Repeat("x", 100000))})
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != refusalLogLines+1 || !strings.HasSuffix(lines[len(lines)-1], "which is not listed") {
		t.Errorf("%d lines, the last %q", len(lines), lines[len(lines)-1])
	}
	if out.Len() > 3*1200*refusalLogLines {
		t.Errorf("the log has %d bytes", out.Len())
	}
}
