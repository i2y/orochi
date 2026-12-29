package command

import (
	"bytes"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

func TestParseSandboxFlags(t *testing.T) {
	for _, tc := range []struct {
		args string
		want *sandboxFlags
		rest string // the arguments of python3
		err  string
	}{
		// Without a flag of the sandbox, the command line is python3's.
		{"", nil, "", ""},
		{"app.py --sandbox --allow-read x", nil, "app.py --sandbox --allow-read x", ""},
		{"-c pass --allow-read x", nil, "-c pass --allow-read x", ""},
		{"-m mod --allow-exec", nil, "-m mod --allow-exec", ""},
		{"-Bcpass --sandbox", nil, "-Bcpass --sandbox", ""},
		{"-W --sandbox app.py", nil, "-W --sandbox app.py", ""},
		{"-X --sandbox", nil, "-X --sandbox", ""},
		{"-Werror -Xdev --version", nil, "-Werror -Xdev --version", ""},
		{"-- --sandbox", nil, "-- --sandbox", ""},
		{"- --sandbox", nil, "- --sandbox", ""},
		{"--check-hash-based-pycs --sandbox app.py", nil, "--check-hash-based-pycs --sandbox app.py", ""},
		{"--unknown app.py", nil, "--unknown app.py", ""},

		{"--sandbox app.py --sandbox", &sandboxFlags{}, "app.py --sandbox", ""},
		{"--sandbox", &sandboxFlags{}, "", ""},
		{"-I --allow-read a -W error --allow-read=b -BE -m mod --allow-read c",
			&sandboxFlags{read: []string{"a", "b"}}, "-I -W error -BE -m mod --allow-read c", ""},
		{"--allow-write w --allow-net db:5432 --allow-net=*.example.com:443 --allow-env A --allow-env=B_* --allow-exec -",
			&sandboxFlags{write: []string{"w"}, net: []string{"db:5432", "*.example.com:443"}, env: []string{"A", "B_*"}, exec: true}, "-", ""},
		{"--sandbox-log --confine none app.py", &sandboxFlags{log: true, noConfine: true}, "app.py", ""},
		{"--allow-read=-odd app.py", &sandboxFlags{read: []string{"-odd"}}, "app.py", ""},

		{"--allow-read", nil, "", "needs a value"},
		{"--allow-read=", nil, "", "needs a value"},
		{"--allow-env --allow-exec app.py", nil, "", "needs a value"},
		{"--allow-exec=ls app.py", nil, "", "takes no value"},
		{"--sandbox=yes app.py", nil, "", "takes no value"},
		{"--confine landlock app.py", nil, "", "the only value is none"},
		{"--confine app.py", nil, "", "the only value is none"},
		{"--allow-env A=b app.py", nil, "", "no name of a variable"},
		{"--allow-env A*B app.py", nil, "", "no name of a variable"},
		// This file is in the directory of the test.
		{"--allow-net sandbox_test.go", nil, "", "this is a file, not a host"},
		{"--allow-net=sandbox_test.go app.py", &sandboxFlags{net: []string{"sandbox_test.go"}}, "app.py", ""},
	} {
		args := append([]string{"orochi"}, strings.Fields(tc.args)...)
		before := append([]string(nil), args...)
		flags, rest, err := parseSandboxFlags(args)
		if !reflect.DeepEqual(args, before) {
			t.Errorf("%q: the arguments have become %q", tc.args, args)
		}
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: error %v, want %q", tc.args, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		if !reflect.DeepEqual(flags, tc.want) {
			t.Errorf("%q: %+v, want %+v", tc.args, flags, tc.want)
		}
		if want := append([]string{"orochi"}, strings.Fields(tc.rest)...); !reflect.DeepEqual(rest, want) {
			t.Errorf("%q: the rest is %q, want %q", tc.args, rest, want)
		}
	}
}

func TestSandboxEnviron(t *testing.T) {
	visible, withheld := sandboxEnviron([]string{
		"PATH=/bin", "LC_ALL=C", "PYTHONPATH=x", "OROCHI_X=1", "AWS_SECRET_ACCESS_KEY=s", "DB_URL=d", "DB_USER=u",
		"HTTPS_PROXY=http://user:password@proxy", "PATHS=p", "EMPTY=", "odd\x1b[2J=1",
	}, []string{"DB_*", "EMPTY"})
	if want := []string{"PATH=/bin", "LC_ALL=C", "PYTHONPATH=x", "OROCHI_X=1", "DB_URL=d", "DB_USER=u", "EMPTY="}; !reflect.DeepEqual(visible, want) {
		t.Errorf("visible: %q, want %q", visible, want)
	}
	if want := []string{"AWS_SECRET_ACCESS_KEY", "HTTPS_PROXY", "PATHS", "odd\uFFFD[2J"}; !reflect.DeepEqual(withheld, want) {
		t.Errorf("withheld: %q, want %q", withheld, want)
	}
	if visible, _ := sandboxEnviron([]string{"A=1"}, nil); visible == nil {
		t.Error("an empty environment is nil, which would stand for that of the process")
	}
}

func TestSandboxSystemSite(t *testing.T) {
	for cfg, want := range map[string]bool{
		"home = /usr/bin\ninclude-system-site-packages = false\nversion = 3.15\n": false,
		"Include-System-Site-Packages=TRUE\n":                                     true,
		"home = /usr/bin\n":                                                       true,
	} {
		if got := sandboxSystemSite(cfg); got != want {
			t.Errorf("%q: %v", cfg, got)
		}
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
	writeSandboxUsage(io.Discard, fmt.Errorf("x"))
}
