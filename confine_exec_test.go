//go:build darwin || linux

package orochi

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// TestConfineExecutor runs Python code with ChildProcess under a Sandbox,
// and checks what the system's confinement adds to orochi's checks: the
// programs that the code starts are confined too.
func TestConfineExecutor(t *testing.T) {
	in, out, _, secret := probeDirs(t)
	addr := listen(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sandbox := &Sandbox{Read: []string{in}, Write: []string{out}}
	e := newChildExecutor(t, ExecOptions{Sandbox: sandbox})
	t.Logf("confined: %s; unconfined: %q", confinedSystem(e), e.Unconfined())
	// Each cell closes the files that it opens: a file left open is
	// finalized at a safe point of a later cell, and its ResourceWarning
	// puts __warningregistry__ into the globals of the frame that it
	// interrupts (socket's, while IntEnum._convert_ iterates them).
	for _, c := range []struct{ code, stop, value string }{
		{"with open(" + pyStr(in+"/f") + ") as g:\n    s = g.read()\ns", "finished", "'data'"},
		{"open(" + pyStr(secret+"/f") + ").read()", "exception", ""},
		{"with open(" + pyStr(out+"/x") + ", 'w') as f:\n    n = f.write('data')\nn", "finished", "4"},
		{"with open(" + pyStr(out+"/x") + ") as g:\n    s = g.read()\ns", "finished", "'data'"},
		{"import os\nos.makedirs(" + pyStr(out) + ", exist_ok=True)", "finished", ""},
		{"os.makedirs(" + pyStr(secret) + ", exist_ok=True)", "exception", ""},
		{"open(" + pyStr(in+"/x") + ", 'w')", "exception", ""},
		{"open(" + pyStr(secret+"/x") + ", 'w')", "exception", ""},
		{"import socket\nsocket.create_connection(" + pyAddr(addr) + ", timeout=60)", "exception", ""},
		{"import subprocess\nsubprocess.run(['/bin/cat', " + pyStr(in+"/f") + "])", "exception", ""},
	} {
		res := execute(t, e, c.code)
		if string(res.Stop) != c.stop || (c.value != "" && res.Value != c.value) ||
			(c.stop == "exception" && res.Exception.Type != "PermissionError") {
			t.Errorf("%s:\n%s", c.code, resultJSON(res))
		}
	}

	// With Exec, the programs that the code starts reach only the entries,
	// and no IP address without Net.
	run := "import subprocess\np = subprocess.run(%s, capture_output=True, env=%s)\n(p.returncode, p.stdout)"
	cat := func(path string) string {
		return strings.Replace(strings.Replace(run, "%s", "['/bin/cat', "+pyStr(path)+"]", 1), "%s", "{}", 1)
	}
	dial := strings.Replace(strings.Replace(run, "%s", "["+pyStr(exe)+"]", 1), "%s", "{'"+confineDialVar+"': "+pyStr(addr)+"}", 1)
	execOpts := ExecOptions{Sandbox: &Sandbox{Read: []string{in}, Write: []string{out}, Exec: true}, Env: []string{"PATH=/usr/bin:/bin"}}
	e = newChildExecutor(t, execOpts)
	shell := "import subprocess\np = subprocess.run('cat ' + %s, shell=True, capture_output=True)\n(p.returncode, p.stdout)"
	for _, c := range []struct{ code, value string }{
		{cat(in + "/f"), "(0, b'data')"},
		{cat(secret + "/f"), "(1, b'')"},
		{strings.Replace(shell, "%s", pyStr(in+"/f"), 1), "(0, b'data')"},
		{strings.Replace(shell, "%s", pyStr(secret+"/f"), 1), "(1, b'')"},
		{dial, "(0, b'EPERM\\n')"},
	} {
		if res := execute(t, e, c.code); res.Stop != StopFinished || res.Value != c.value {
			t.Errorf("%s:\n%s", c.code, resultJSON(res))
		}
	}

	// Net opens IP sockets to the listener, for the code (which orochi checks)
	// and for its programs (which only the system confines: any address).
	_, port, _ := net.SplitHostPort(addr)
	netOpts := execOpts
	netOpts.Sandbox = &Sandbox{Read: []string{in}, Write: []string{out}, Exec: true, Net: []string{"127.0.0.1:" + port}}
	e = newChildExecutor(t, netOpts)
	for _, c := range []struct{ code, value string }{
		{"import socket\nsocket.create_connection(" + pyAddr(addr) + ", timeout=60).close()", ""},
		{dial, "(0, b'ok\\n')"},
		{cat(secret + "/f"), "(1, b'')"},
	} {
		if res := execute(t, e, c.code); res.Stop != StopFinished || res.Value != c.value {
			t.Errorf("net: %s:\n%s", c.code, resultJSON(res))
		}
	}

	// ConfineNone leaves orochi's checks alone: a program of the code reads
	// outside the entries.
	noneOpts := execOpts
	noneOpts.Confine = ConfineNone
	e = newChildExecutor(t, noneOpts)
	if got := e.Unconfined(); len(got) != 0 {
		t.Errorf("Unconfined of ConfineNone: %q", got)
	}
	if res := execute(t, e, cat(secret+"/f")); res.Stop != StopFinished || res.Value != "(0, b'data')" {
		t.Errorf("ConfineNone:\n%s", resultJSON(res))
	}
	if res := execute(t, e, dial); res.Stop != StopFinished || res.Value != "(0, b'ok\\n')" {
		t.Errorf("ConfineNone:\n%s", resultJSON(res))
	}
}

// TestConfineNeeds checks that what the Sandbox allows of the system's
// information gives the same values in the confined child as in process:
// the needs of the child that the confinement grants.
func TestConfineNeeds(t *testing.T) {
	// Each value, or the type of its exception: the system of the test may
	// lack a file (/etc/services in a container), in both backends.
	code := `import os, pwd, grp, time, socket, datetime
def value(f):
    try:
        return f()
    except Exception as e:
        return type(e).__name__
def write_null():
    with open(os.devnull, 'w') as g:
        return g.write('x')
[value(f) for f in (
    lambda: pwd.getpwuid(os.getuid()).pw_name, lambda: grp.getgrgid(os.getgid()).gr_name,
    lambda: time.tzname, lambda: time.localtime(0).tm_hour,
    lambda: str(datetime.datetime.fromtimestamp(0).astimezone().tzinfo),
    lambda: socket.getservbyname('http', 'tcp'), lambda: socket.getprotobyname('tcp'),
    lambda: os.cpu_count(), lambda: len(os.getloadavg()), lambda: len(os.urandom(8)),
    write_null, os.getcwd, lambda: os.path.abspath('x'),
    lambda: __import__('_scproxy')._get_proxy_settings(), lambda: __import__('_scproxy')._get_proxies(),
    lambda: socket.gethostname() != '', lambda: len(os.uname()))]`
	for _, sandbox := range []*Sandbox{{}, {Net: []string{"127.0.0.1"}, Exec: true}} {
		want := execute(t, newTestExecutor(t, ExecOptions{Sandbox: sandbox}), code)
		got := execute(t, newChildExecutor(t, ExecOptions{Sandbox: sandbox}), code)
		t.Logf("sandbox %+v: %s", sandbox, got.Value)
		if want.Stop != StopFinished || got.Stop != StopFinished || got.Value != want.Value {
			t.Errorf("sandbox %+v: in process\n%s\nin the confined child\n%s", sandbox, resultJSON(want), resultJSON(got))
		}
	}
}

// TestConfineOptions checks the errors of ExecOptions.Confine.
func TestConfineOptions(t *testing.T) {
	for _, c := range []struct {
		name string
		opts ExecOptions
		want string
	}{
		{"in process", ExecOptions{Confine: ConfineNone}, "ChildProcess"},
		{"unknown", childOpts(ExecOptions{Confine: 7}), "unknown ExecOptions.Confine 7"},
	} {
		e, err := NewExecutor(c.opts)
		if err == nil {
			e.Close()
			t.Errorf("%s: no error", c.name)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// Without a Sandbox, Confine has no effect: the child is not confined.
	e := newChildExecutor(t, ExecOptions{NoSandbox: true, Env: []string{"PATH=/usr/bin:/bin"}})
	if res := execute(t, e, "import subprocess\nsubprocess.run(['/bin/cat', '/etc/hosts'], capture_output=True).returncode"); res.Value != "0" {
		t.Errorf("NoSandbox:\n%s", resultJSON(res))
	}
}

// confineFailure is a way that a test hook makes the confinement of the
// child fail (confineFailures, by platform).
type confineFailure struct {
	name string
	set  func(t *testing.T)
	opts func(ExecOptions) ExecOptions // or nil
	want string
}

// TestConfineFailure checks that NewExecutor fails, and that the child runs
// no code, when the system cannot confine it: each way that the hooks of the
// platform simulate. The code is a module of Path that the set-up of the
// child's Executor imports (traceback), which writes a marker.
func TestConfineFailure(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/ran"
	if err := os.WriteFile(dir+"/traceback.py", []byte("with open("+pyStr(marker)+", 'w') as f:\n    f.write('ran')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := childOpts(ExecOptions{Sandbox: &Sandbox{Write: []string{dir}}, Path: []string{dir}})
	for _, c := range confineFailures(t) {
		t.Run(c.name, func(t *testing.T) {
			c.set(t)
			o := opts
			if c.opts != nil {
				o = c.opts(o)
			}
			e, err := NewExecutor(o)
			if err == nil {
				e.Close()
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v, want %q", err, c.want)
			}
			t.Logf("%v", err)
			if _, err := os.Stat(marker); err == nil {
				t.Error("the child ran code")
			}
		})
	}
	// Without the hooks, the module runs, in the confined child.
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if data, err := os.ReadFile(marker); err != nil || string(data) != "ran" {
		t.Errorf("the set-up did not run the module of Path: %q %v", data, err)
	}
}

// pyAddr is the Python tuple of the address host:port.
func pyAddr(addr string) string {
	host, port, _ := net.SplitHostPort(addr)
	return "(" + pyStr(host) + ", " + port + ")"
}

// confinedSystem returns the System of the record of e's child.
func confinedSystem(e *Executor) string {
	if p := e.cfg.confinedSystem.Load(); p != nil {
		return *p
	}
	if e.cfg.wrap != nil {
		return "seatbelt, by " + e.cfg.wrap[0]
	}
	return "none"
}

// TestConfineSockets checks that the sockets of the code behave in the
// confined child as in process, under a Sandbox without Net: the socket is
// made, and its use refused by orochi's check, with its message.
func TestConfineSockets(t *testing.T) {
	addr := listen(t)
	code := `import socket
def value(f):
    try:
        return repr(f())
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
def udp():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        return s.sendto(b'x', ` + pyAddr(addr) + `)
    finally:
        s.close()
def udp_connect():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        return s.connect(` + pyAddr(addr) + `)
def tcp():
    with socket.socket() as s:
        return s.connect(` + pyAddr(addr) + `)
[value(f) for f in (
    lambda: socket.socket(socket.AF_INET, socket.SOCK_DGRAM).close(),
    lambda: socket.socket(socket.AF_INET6, socket.SOCK_DGRAM).close(),
    lambda: socket.socket().close(), udp, udp_connect, tcp,
    lambda: socket.create_connection(` + pyAddr(addr) + `, timeout=60))]`
	sandbox := &Sandbox{}
	want := execute(t, newTestExecutor(t, ExecOptions{Sandbox: sandbox}), code)
	got := execute(t, newChildExecutor(t, ExecOptions{Sandbox: sandbox}), code)
	t.Logf("in the confined child: %s", got.Value)
	if want.Stop != StopFinished || got.Stop != StopFinished || got.Value != want.Value {
		t.Errorf("in process\n%s\nin the confined child\n%s", resultJSON(want), resultJSON(got))
	}
}

// TestConfineStartTime measures the time from NewExecutor to the first
// result of a child under an empty Sandbox, confined and not, best of 5
// each (with the re-execution of the confinement on Linux, and sandbox-exec
// on macOS). It only logs.
func TestConfineStartTime(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	for _, confine := range []Confinement{ConfineSandbox, ConfineNone} {
		var best time.Duration
		system := ""
		for range 5 {
			start := time.Now()
			e, err := NewExecutor(childOpts(ExecOptions{Sandbox: &Sandbox{}, Confine: confine}))
			if err != nil {
				t.Fatal(err)
			}
			res, err := e.Execute(context.Background(), "1 + 1")
			took := time.Since(start)
			system = confinedSystem(e)
			e.Close()
			if err != nil || res.Value != "2" {
				t.Fatalf("%v: %+v", err, res)
			}
			if best == 0 || took < best {
				best = took
			}
		}
		t.Logf("%v (%s): best of 5 from NewExecutor to the first result: %v", confine, system, best)
	}
}
