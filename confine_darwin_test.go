//go:build darwin

package orochi

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// probeCommand starts the probe under the profile of s, as the host starts a
// child.
func probeCommand(t *testing.T, s probeSpec) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	profile, err := seatbeltProfile(s.policy(), exe)
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command(sandboxExecPath, "-p", profile, "--", exe)
}

// runProbe runs the operations of s, in the process that sandbox-exec
// confined, with a thread that runs from before.
func runProbe(s probeSpec) probeResult {
	res := probeResult{Record: &childConfined{System: "seatbelt"}, Results: map[string]string{}}
	for _, o := range s.Ops {
		op, arg, _ := strings.Cut(o, ":")
		if out, ok := probeCommon(op, arg); ok {
			res.Results[o] = out
			continue
		}
		var out string
		switch op {
		case "ptrace":
			out = probeOutcome(syscall.PtraceAttach(os.Getppid()))
		case "kill-parent":
			out = probeOutcome(syscall.Kill(os.Getppid(), 0))
		case "kill-self":
			out = probeOutcome(syscall.Kill(os.Getpid(), 0))
		case "listdir":
			_, err := os.ReadDir(arg)
			out = probeOutcome(err)
		default:
			out = "unknown operation"
		}
		res.Results[o] = out
	}
	return res
}

// TestConfineDarwinLayer checks the Seatbelt profile alone, for the policies
// of Net and Exec.
func TestConfineDarwinLayer(t *testing.T) {
	in, out, ro, secret := probeDirs(t)
	addr := listen(t)
	sock := out + "/s"
	outsideSock := secret + "/s"
	base := probeSpec{Read: []string{in, ro}, Write: []string{out}}

	s := base
	s.Ops = []string{
		"read:" + in + "/f", "read:" + secret + "/f", "read:/etc/passwd", "readsome:/dev/urandom", "read:/etc/hosts",
		"listdir:" + filepath.Dir(in), "write:" + out + "/x", "write:" + in + "/x", "write:" + secret + "/x",
		"write:" + ro + "/x", "write:/dev/null", "mkdir:" + out + "/d", "dial:" + addr, "exec:/usr/bin/true",
		"unixlisten:" + sock, "unixlisten:" + outsideSock, "socketpair", "ptrace", "kill-parent", "kill-self",
	}
	res := startProbe(t, s)
	checkProbe(t, "no net, no exec", res, map[string]string{
		"read:" + in + "/f": "ok", "read:" + secret + "/f": "EPERM", "read:/etc/passwd": "ok",
		"readsome:/dev/urandom": "ok", "read:/etc/hosts": "EPERM", "listdir:" + filepath.Dir(in): "EPERM",
		"write:" + out + "/x": "ok", "write:" + in + "/x": "EPERM", "write:" + secret + "/x": "EPERM",
		// Seatbelt keeps a Read entry under a Write entry read-only.
		"write:" + ro + "/x": "EPERM",
		"write:/dev/null":    "ok", "mkdir:" + out + "/d": "ok", "dial:" + addr: "EPERM", "exec:/usr/bin/true": "EPERM",
		"unixlisten:" + sock: "ok", "unixlisten:" + outsideSock: "EPERM", "socketpair": "ok",
		"ptrace": "denied", "kill-parent": "EPERM", "kill-self": "ok",
	})

	// A server of the test on a socket in the Write entry, and one outside.
	for _, path := range []string{sock + "2", outsideSock + "2"} {
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
	}
	s = base
	s.Exec = true
	s.Ops = []string{"exec:/usr/bin/true", "execread:" + secret + "/f", "execread:" + in + "/f", "execdial:" + addr,
		"unixconnect:" + sock + "2", "unixconnect:" + outsideSock + "2"}
	res = startProbe(t, s)
	checkProbe(t, "exec", res, map[string]string{
		"exec:/usr/bin/true": "ok", "execread:" + secret + "/f": "exit 1", "execread:" + in + "/f": "ok",
		"execdial:" + addr: "EPERM", "unixconnect:" + sock + "2": "ok", "unixconnect:" + outsideSock + "2": "EPERM",
	})

	s = base
	s.Net, s.Exec = true, true
	s.Ops = []string{"dial:" + addr, "execdial:" + addr, "read:/etc/hosts", "read:" + secret + "/f",
		"unixconnect:" + outsideSock + "2"}
	res = startProbe(t, s)
	checkProbe(t, "net and exec", res, map[string]string{
		"dial:" + addr: "ok", "execdial:" + addr: "ok", "read:/etc/hosts": "ok", "read:" + secret + "/f": "EPERM",
		// Net opens IP sockets, not the AF_UNIX paths outside the Write entries.
		"unixconnect:" + outsideSock + "2": "EPERM",
	})
}

// TestConfineDarwinQuoting checks that a path with the characters that the
// profile's strings quote cannot change the profile.
func TestConfineDarwinQuoting(t *testing.T) {
	dir, err := resolvePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	evil := dir + `/a"b\c")) (allow default) ((literal "x`
	if err := os.Mkdir(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := dir + "/secret"
	if err := os.WriteFile(secret, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := startProbe(t, probeSpec{Write: []string{evil}, Ops: []string{"write:" + evil + "/x", "read:" + secret}})
	checkProbe(t, "quoting", res, map[string]string{"write:" + evil + "/x": "ok", "read:" + secret: "EPERM"})
	if got := sbQuote(`a"b\c`); got != `"a\"b\\c"` {
		t.Errorf("sbQuote: %s", got)
	}
}

func confineFailures(t *testing.T) []confineFailure {
	return []confineFailure{
		{name: "no sandbox-exec", want: "/no/such/sandbox-exec", set: func(t *testing.T) {
			old := sandboxExecPath
			sandboxExecPath = "/no/such/sandbox-exec"
			t.Cleanup(func() { sandboxExecPath = old })
		}},
		{name: "profile rejected", want: "cannot confine the child process", set: func(t *testing.T) {
			confineTestProfile = "(allow no-such-operation)\n"
			t.Cleanup(func() { confineTestProfile = "" })
		}},
	}
}
