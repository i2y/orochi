//go:build darwin || linux

package orochi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The probe tests the system's confinement alone, without orochi's checks:
// the test binary, started again with confineProbeVar, confines itself to the
// policy of the variable (Linux), or is started under the profile of the
// policy (macOS), then makes raw calls in Go and prints what each gave.

const confineProbeVar = "OROCHI_CONFINE_PROBE"

// probeSpec is the policy of a probe and its operations, as "op" or
// "op:argument".
type probeSpec struct {
	Read, Write, ExtraRead []string
	Net, Exec              bool
	TestABI                int
	NoLandlock, NoSeccomp  bool
	Ops                    []string
	// Forge starts the probe as a second stage of the confinement that no
	// first stage made (Linux): "none", "nnp" (with no_new_privs) or
	// "filter" (and the first stage's filter, without Landlock).
	Forge string `json:",omitempty"`
}

func (s probeSpec) policy() confinePolicy {
	return confinePolicy{read: s.Read, write: s.Write, extraRead: s.ExtraRead, net: s.Net, exec: s.Exec,
		testABI: s.TestABI, noLandlock: s.NoLandlock, noSeccomp: s.NoSeccomp}
}

// probeResult is what the probe prints: the record of the confinement, and
// for each operation "ok", the name of the errno, "exit N" or another error.
type probeResult struct {
	Record  *childConfined
	Results map[string]string
	Error   string
}

func init() {
	spec := os.Getenv(confineProbeVar)
	if spec == "" {
		return
	}
	var s probeSpec
	var res probeResult
	if err := json.Unmarshal([]byte(spec), &s); err != nil {
		res.Error = err.Error()
	} else {
		res = runProbe(s)
	}
	out, _ := json.Marshal(res)
	os.Stdout.Write(append(out, '\n'))
	os.Exit(0)
}

// probeOutcome names the outcome of err.
func probeOutcome(err error) string {
	if err == nil {
		return "ok"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return probeErrnoName(errno)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Sprintf("exit %d", exit.ExitCode())
	}
	return "error: " + err.Error()
}

func probeErrnoName(e syscall.Errno) string {
	switch e {
	case syscall.EPERM:
		return "EPERM"
	case syscall.EACCES:
		return "EACCES"
	case syscall.ENOSYS:
		return "ENOSYS"
	case syscall.ENOENT:
		return "ENOENT"
	case syscall.EINVAL:
		return "EINVAL"
	case syscall.ECONNREFUSED:
		return "ECONNREFUSED"
	case syscall.EXDEV:
		return "EXDEV"
	}
	return fmt.Sprintf("errno %d", int(e))
}

// probeCommon runs the operations that both systems have; it reports false
// for an operation that it does not know.
func probeCommon(op, arg string) (string, bool) {
	switch op {
	case "read":
		_, err := os.ReadFile(arg)
		return probeOutcome(err), true
	case "readsome":
		// The first bytes of a device that does not end.
		f, err := os.Open(arg)
		if err == nil {
			_, err = f.Read(make([]byte, 16))
			f.Close()
		}
		return probeOutcome(err), true
	case "write":
		return probeOutcome(os.WriteFile(arg, []byte("probe"), 0o644)), true
	case "mkdir":
		return probeOutcome(os.Mkdir(arg, 0o755)), true
	case "dial":
		c, err := net.DialTimeout("tcp", arg, 5*time.Second)
		if err == nil {
			c.Close()
		}
		return probeOutcome(err), true
	case "exec":
		return probeOutcome(exec.Command(arg).Run()), true
	case "execread":
		// A program that the probe starts reads arg.
		return probeOutcome(exec.Command("/bin/cat", arg).Run()), true
	case "execdial":
		// The test binary, started by the probe, dials arg.
		cmd := exec.Command(os.Args[0])
		cmd.Env = []string{confineDialVar + "=" + arg}
		out, err := cmd.Output()
		if err != nil {
			return probeOutcome(err), true
		}
		return strings.TrimSpace(string(out)), true
	case "unixconnect":
		c, err := net.Dial("unix", arg)
		if err == nil {
			c.Close()
		}
		return probeOutcome(err), true
	case "unixlisten":
		l, err := net.Listen("unix", arg)
		if err == nil {
			l.Close()
		}
		return probeOutcome(err), true
	case "socketpair":
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err == nil {
			syscall.Close(fds[0])
			syscall.Close(fds[1])
		}
		return probeOutcome(err), true
	}
	return "", false
}

// confineDialVar makes the test binary dial the address of the variable, and
// print the outcome: the program that the probe or the code of a test starts.
const confineDialVar = "OROCHI_CONFINE_DIAL"

func init() {
	addr := os.Getenv(confineDialVar)
	if addr == "" {
		return
	}
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err == nil {
		c.Close()
	}
	fmt.Println(probeOutcome(err))
	os.Exit(0)
}

// startProbe runs the probe of s and returns its result.
func startProbe(t *testing.T, s probeSpec) probeResult {
	t.Helper()
	res := startProbeErr(t, s)
	if res.Error != "" {
		t.Fatalf("probe: %s", res.Error)
	}
	return res
}

// startProbeErr is startProbe for a probe that may fail to confine itself.
func startProbeErr(t *testing.T, s probeSpec) probeResult {
	t.Helper()
	spec, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	cmd := probeCommand(t, s)
	cmd.Env = []string{confineProbeVar + "=" + string(spec)}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("probe: %v\n%s", err, stderr.String())
	}
	var res probeResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("probe: %v: %q\n%s", err, out, stderr.String())
	}
	return res
}

// checkProbe compares the outcomes of a probe with want: an outcome of want
// that is "denied" is EACCES or EPERM (or, of a program, its exit status 1).
func checkProbe(t *testing.T, name string, got probeResult, want map[string]string) {
	t.Helper()
	for op, w := range want {
		g, ok := got.Results[op]
		switch {
		case !ok:
			t.Errorf("%s: %s: no outcome", name, op)
		case w == "denied":
			if g != "EACCES" && g != "EPERM" && g != "exit 1" && g != "exit 126" {
				t.Errorf("%s: %s: %s, want EACCES or EPERM", name, op, g)
			}
		case g != w:
			t.Errorf("%s: %s: %s, want %s", name, op, g, w)
		}
	}
}

// listen starts a TCP listener on 127.0.0.1 that accepts and closes
// connections, and returns its address.
func listen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l.Addr().String()
}

// probeDirs makes the directories of a probe: in, a Read entry with the
// file in/f, out, a Write entry with out/ro under it (a Read entry there),
// and secret, outside the entries, with the file secret/f.
func probeDirs(t *testing.T) (in, out, ro, secret string) {
	t.Helper()
	// A short path, for the AF_UNIX sockets in it.
	dir, err := os.MkdirTemp("/tmp", "confine")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if dir, err = resolvePath(dir); err != nil {
		t.Fatal(err)
	}
	in, out, secret = dir+"/in", dir+"/out", dir+"/secret"
	ro = out + "/ro"
	for _, d := range []string{in, out, ro, secret} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{in + "/f", secret + "/f", ro + "/f"} {
		if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return in, out, ro, secret
}
