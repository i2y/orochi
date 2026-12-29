package command

import (
	"reflect"
	"strings"
	"testing"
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
