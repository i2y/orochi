//go:build darwin || linux

package orochi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExecutorSandbox checks that the code of an Executor without a
// Sandbox may reach nothing, and that each refusal comes back as the
// code's PermissionError, and that the entries of a Sandbox and NoSandbox
// open what they say.
func TestExecutorSandbox(t *testing.T) {
	dir := t.TempDir()
	allowed, other := filepath.Join(dir, "allowed"), filepath.Join(dir, "other")
	for _, d := range []string{allowed, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(other, "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, code string }{
		{"read a host file", "open(" + pyStr(secret) + ").read()"},
		{"read /etc/passwd", "open('/etc/passwd').read()"},
		{"write outside the entries", "open(" + pyStr(filepath.Join(other, "x")) + ", 'w').write('x')"},
		{"list a directory", "import os\nos.listdir(" + pyStr(other) + ")"},
		{"connect", "import socket\nsocket.create_connection(('127.0.0.1', 9), timeout=1)"},
		{"subprocess", "import subprocess\nsubprocess.run(['true'])"},
		{"os.system", "import os\nos.system('true')"},
		{"os.kill", "import os\nos.kill(os.getpid(), 0)"},
		{"os._exit", "import os\nos._exit(3)"},
	}
	for _, sandbox := range []*Sandbox{nil, {Write: []string{allowed}}} {
		e := newTestExecutor(t, ExecOptions{Sandbox: sandbox})
		for _, c := range cases {
			res := execute(t, e, c.code)
			if res.Stop != StopException || res.Exception == nil || res.Exception.Type != "PermissionError" {
				t.Errorf("%s (sandbox %v):\n%s", c.name, sandbox, resultJSON(res))
			}
		}
		res := execute(t, e, "open("+pyStr(filepath.Join(allowed, "out"))+", 'w').write('data')")
		if sandbox == nil {
			checkStop(t, res, StopException, "PermissionError")
		} else {
			checkStop(t, res, StopFinished, "")
			if res.Value != "4" {
				t.Errorf("%s", resultJSON(res))
			}
		}
	}
	e := newTestExecutor(t, ExecOptions{NoSandbox: true})
	res := execute(t, e, "open("+pyStr(secret)+").read()")
	checkStop(t, res, StopFinished, "")
	if res.Value != "'secret'" {
		t.Errorf("%s", resultJSON(res))
	}
	if !strings.Contains(execute(t, e, "import os\nos.getcwd()").Value, "/") {
		t.Error("no cwd")
	}
}
