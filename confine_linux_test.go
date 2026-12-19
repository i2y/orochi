//go:build linux && (amd64 || arm64)

package orochi

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func probeCommand(t *testing.T, s probeSpec) *exec.Cmd {
	return exec.Command(os.Args[0])
}

// runProbe confines the probe, with a thread that runs before the
// confinement and is asked after it, and runs the operations.
func runProbe(s probeSpec) probeResult {
	type ask struct {
		op, path string
		reply    chan string
	}
	asks := make(chan ask)
	tids := make(chan int)
	go func() {
		runtime.LockOSThread()
		tids <- unix.Gettid()
		for a := range asks {
			if a.op == "thread-vm" {
				// process_vm_readv, which Docker's filter allows and
				// only the confinement's refuses.
				_, _, e := unix.Syscall6(unix.SYS_PROCESS_VM_READV, uintptr(os.Getpid()), 0, 0, 0, 0, 0)
				a.reply <- probeErrno(e)
				continue
			}
			_, err := os.ReadFile(a.path)
			a.reply <- probeOutcome(err)
		}
	}()
	threadTID := <-tids
	if s.Forge != "" && os.Getenv(confineStageVar) == "" {
		return probeForge(s)
	}
	// The filters before the confinement: a container's runtime may have
	// installed its own (Docker's is one). The first stage of a confinement
	// that executes the probe again counts them, for the second.
	if v := os.Getenv(probeFiltersVar); v != "" {
		probeFiltersBefore, _ = strconv.Atoi(v)
	} else if status, err := os.ReadFile("/proc/self/status"); err == nil {
		probeFiltersBefore = seccompFilters(status)
		os.Setenv(probeFiltersVar, strconv.Itoa(probeFiltersBefore))
	}
	rec, err := confineSelf(s.policy(), nil)
	os.Unsetenv(probeFiltersVar)
	if err != nil {
		return probeResult{Error: "confine: " + err.Error()}
	}
	res := probeResult{Record: rec, Results: map[string]string{}}
	for _, o := range s.Ops {
		op, arg, _ := strings.Cut(o, ":")
		if out, ok := probeCommon(op, arg); ok {
			res.Results[o] = out
			continue
		}
		var out string
		switch op {
		case "thread-read", "thread-vm":
			// The thread that was locked before the confinement, which is
			// not the one that applied it.
			runtime.LockOSThread()
			self := unix.Gettid()
			runtime.UnlockOSThread()
			if self == threadTID {
				out = "same thread"
				break
			}
			reply := make(chan string)
			asks <- ask{op, arg, reply}
			out = <-reply
		case "threads":
			out = probeThreads()
		case "truncate":
			out = probeOutcome(os.Truncate(arg, 0))
		case "append":
			// A write to a file that exists (no MAKE_REG).
			f, err := os.OpenFile(arg, os.O_WRONLY|os.O_APPEND, 0)
			if err == nil {
				f.Close()
			}
			out = probeOutcome(err)
		case "rename":
			from, to, _ := strings.Cut(arg, ">")
			out = probeOutcome(os.Rename(from, to))
		case "ptrace":
			out = probeOutcome(syscall.PtraceAttach(os.Getppid()))
		case "ptrace-child":
			// A program of the probe, in its domain, which only the
			// filter keeps it from tracing.
			cmd := exec.Command("/bin/sleep", "10")
			if err := cmd.Start(); err != nil {
				out = "start: " + probeOutcome(err)
				break
			}
			out = probeOutcome(syscall.PtraceAttach(cmd.Process.Pid))
			cmd.Process.Kill()
			cmd.Wait()
		case "vm-read-self":
			// process_vm_readv of no bytes of the probe itself.
			_, _, e := unix.Syscall6(unix.SYS_PROCESS_VM_READV, uintptr(os.Getpid()), 0, 0, 0, 0, 0)
			out = probeErrno(e)
		case "io_uring":
			var params [120]byte
			r, _, e := unix.Syscall(unix.SYS_IO_URING_SETUP, 1, uintptr(unsafe.Pointer(&params[0])), 0)
			if e == 0 {
				unix.Close(int(r))
			}
			out = probeErrno(e)
		case "socket":
			family := map[string]int{"unix": unix.AF_UNIX, "inet": unix.AF_INET, "inet6": unix.AF_INET6,
				"netlink": unix.AF_NETLINK, "packet": unix.AF_PACKET, "vsock": unix.AF_VSOCK}[arg]
			typ := unix.SOCK_STREAM
			if family == unix.AF_NETLINK || family == unix.AF_PACKET {
				typ = unix.SOCK_RAW
			}
			fd, err := unix.Socket(family, typ|unix.SOCK_CLOEXEC, 0)
			if err == nil {
				unix.Close(fd)
			}
			out = probeOutcome(err)
		case "udp", "udp-sendto", "udp-join":
			// A UDP socket; a datagram to arg; a join of a multicast group.
			fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
			if err == nil {
				switch op {
				case "udp-sendto":
					host, port, _ := strings.Cut(arg, ":")
					var sa unix.SockaddrInet4
					copy(sa.Addr[:], net.ParseIP(host).To4())
					sa.Port, _ = strconv.Atoi(port)
					err = unix.Sendto(fd, []byte("x"), 0, &sa)
				case "udp-join":
					mreq := &unix.IPMreq{Multiaddr: [4]byte{239, 255, 0, 1}}
					err = unix.SetsockoptIPMreq(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreq)
				}
				unix.Close(fd)
			}
			out = probeOutcome(err)
		case "tcp-listen", "tcp-fastopen":
			// A TCP socket that listens on a port of its own, or that
			// connects to arg by sendto (TCP Fast Open).
			fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
			if err == nil {
				if op == "tcp-listen" {
					err = unix.Listen(fd, 1)
				} else {
					host, port, _ := strings.Cut(arg, ":")
					var sa unix.SockaddrInet4
					copy(sa.Addr[:], net.ParseIP(host).To4())
					sa.Port, _ = strconv.Atoi(port)
					err = unix.Sendto(fd, []byte("x"), unix.MSG_FASTOPEN, &sa)
				}
				unix.Close(fd)
			}
			out = probeOutcome(err)
		case "mount":
			out = probeOutcome(unix.Mount("none", "/tmp", "tmpfs", 0, ""))
		case "unshare":
			out = probeOutcome(unix.Unshare(unix.CLONE_NEWUSER))
		case "clone-ns":
			// CLONE_THREAD without CLONE_SIGHAND is EINVAL, should the
			// filter let it through: no process is made either way.
			_, _, e := unix.RawSyscall(unix.SYS_CLONE, unix.CLONE_NEWNS|unix.CLONE_THREAD, 0, 0)
			out = probeErrno(e)
		case "clone3":
			_, _, e := unix.RawSyscall(unix.SYS_CLONE3, 0, 0, 0)
			out = probeErrno(e)
		case "personality":
			_, _, e := unix.Syscall(unix.SYS_PERSONALITY, 0x0040000, 0, 0) // ADDR_NO_RANDOMIZE
			out = probeErrno(e)
		case "personality-query":
			_, _, e := unix.Syscall(unix.SYS_PERSONALITY, 0xffffffff, 0, 0)
			out = probeErrno(e)
		case "kill-parent":
			out = probeOutcome(syscall.Kill(os.Getppid(), 0))
		case "kill-self":
			out = probeOutcome(syscall.Kill(os.Getpid(), 0))
		case "keyctl":
			keyring := unix.KEY_SPEC_SESSION_KEYRING
			_, _, e := unix.Syscall(unix.SYS_KEYCTL, unix.KEYCTL_GET_KEYRING_ID, uintptr(keyring), 0)
			out = probeErrno(e)
		case "bpf":
			_, _, e := unix.Syscall(unix.SYS_BPF, 0, 0, 0)
			out = probeErrno(e)
		case "perf":
			_, _, e := unix.Syscall6(unix.SYS_PERF_EVENT_OPEN, 0, 0, ^uintptr(0), ^uintptr(0), 0, 0)
			out = probeErrno(e)
		case "userfaultfd":
			r, _, e := unix.Syscall(unix.SYS_USERFAULTFD, unix.O_CLOEXEC, 0, 0)
			if e == 0 {
				unix.Close(int(r))
			}
			out = probeErrno(e)
		case "settime":
			var tv unix.Timeval
			unix.Gettimeofday(&tv)
			out = probeOutcome(unix.Settimeofday(&tv))
		case "open_by_handle_at":
			cwd := unix.AT_FDCWD
			_, _, e := unix.Syscall(unix.SYS_OPEN_BY_HANDLE_AT, uintptr(cwd), 0, 0)
			out = probeErrno(e)
		case "foreign-arch":
			probeForeignArch()
			out = "not killed"
		default:
			out = "unknown operation"
		}
		res.Results[o] = out
	}
	return res
}

// probeForge executes the probe again as a second stage of the confinement
// that no first stage confined: with a state in a sealed memfd, and only
// what s.Forge names. It returns only an error.
func probeForge(s probeSpec) probeResult {
	p := s.policy()
	abi := landlockABI()
	canary, err := confineCanaryDir(p)
	if err != nil {
		return probeResult{Error: "forge: " + err.Error()}
	}
	fd, err := confineStageFile(&confineStage{Policy: p.key(), ABI: abi, Canary: canary})
	if err != nil {
		return probeResult{Error: "forge: " + err.Error()}
	}
	runtime.LockOSThread()
	if s.Forge != "none" {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return probeResult{Error: "forge: " + err.Error()}
		}
	}
	if s.Forge == "filter" {
		prog, err := seccompStage1Filter()
		if err == nil {
			err = seccompLoad(prog, 0)
		}
		if err != nil {
			return probeResult{Error: "forge: " + err.Error()}
		}
	}
	err = syscall.Exec("/proc/self/exe", os.Args, append(os.Environ(), confineStageVar+"="+strconv.Itoa(fd)))
	return probeResult{Error: "forge: exec: " + err.Error()}
}

func probeErrno(e syscall.Errno) string {
	if e == 0 {
		return "ok"
	}
	return probeErrnoName(e)
}

// probeThreads checks that every thread of the process has no_new_privs and
// the seccomp filter.
func probeThreads() string {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return probeOutcome(err)
	}
	if len(tasks) < 2 {
		return "one thread"
	}
	before, count := probeFiltersBefore, -1
	if before < 0 {
		return "no Seccomp_filters before the confinement"
	}
	for _, task := range tasks {
		status, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "status"))
		if err != nil {
			return probeOutcome(err)
		}
		if !bytes.Contains(status, []byte("\nNoNewPrivs:\t1\n")) || !bytes.Contains(status, []byte("\nSeccomp:\t2\n")) {
			return "thread " + task.Name() + " is not confined"
		}
		// One more filter than before, or two after a re-execution (the
		// first stage's and the final), the same on every thread.
		n := seccompFilters(status)
		if count < 0 {
			count = n
		}
		if n != count || n <= before {
			return fmt.Sprintf("thread %s has %d seccomp filters, another thread %d, the process before %d", task.Name(), n, count, before)
		}
	}
	return "ok"
}

// probeFiltersBefore is the probe's count of seccomp filters before the
// confinement.
var probeFiltersBefore = -1

const probeFiltersVar = "OROCHI_CONFINE_PROBE_FILTERS"

// seccompFilters returns the Seccomp_filters of a status file of /proc.
func seccompFilters(status []byte) int {
	_, rest, ok := bytes.Cut(status, []byte("\nSeccomp_filters:\t"))
	if !ok {
		return -1
	}
	line, _, _ := bytes.Cut(rest, []byte("\n"))
	n, err := strconv.Atoi(string(line))
	if err != nil {
		return -1
	}
	return n
}

// TestConfineLinuxLayers checks the confinement of Linux alone: each layer,
// and both, for the policies of Net and Exec.
func TestConfineLinuxLayers(t *testing.T) {
	abi := landlockABI()
	t.Logf("Landlock ABI %d; kernel %s", abi, kernelRelease())
	if abi < 1 {
		t.Skip("the kernel has no Landlock")
	}
	in, out, ro, secret := probeDirs(t)
	addr := listen(t)
	base := probeSpec{Read: []string{in, ro}, Write: []string{out}, ExtraRead: []string{"/proc/self/task"}}

	// Both layers, Net and Exec false.
	s := base
	s.Ops = []string{
		"read:" + in + "/f", "read:" + secret + "/f", "read:/etc/passwd", "readsome:/dev/urandom", "read:/etc/hostname",
		"write:" + out + "/x", "write:" + in + "/x", "write:" + secret + "/x", "write:" + ro + "/x",
		"write:/dev/null", "mkdir:" + out + "/d", "truncate:" + secret + "/f",
		"thread-read:" + secret + "/f", "thread-read:" + in + "/f", "thread-vm", "threads",
		"append:" + in + "/f", "append:" + out + "/x", "execdial:none", "dial:" + addr, "udp", "udp-sendto:" + addr, "udp-join", "tcp-listen", "tcp-fastopen:" + addr, "exec:/bin/true", "ptrace", "io_uring",
		"socket:unix", "socket:inet", "socket:inet6", "socket:netlink", "socket:packet", "socket:vsock", "socketpair",
		"mount", "unshare", "clone-ns", "clone3", "personality", "personality-query",
		"kill-parent", "kill-self", "keyctl", "bpf", "perf", "userfaultfd", "settime", "open_by_handle_at",
	}
	res := startProbe(t, s)
	t.Logf("both layers: %s; unconfined: %q", res.Record.System, res.Record.Unconfined)
	want := map[string]string{
		"read:" + in + "/f": "ok", "read:" + secret + "/f": "denied", "read:/etc/passwd": "ok",
		"readsome:/dev/urandom": "ok", "read:/etc/hostname": "denied",
		"write:" + out + "/x": "ok", "write:" + in + "/x": "denied", "write:" + secret + "/x": "denied",
		// Landlock cannot make a Read entry under a Write entry read-only.
		"write:" + ro + "/x": "ok",
		"write:/dev/null":    "ok", "mkdir:" + out + "/d": "ok",
		"thread-read:" + secret + "/f": "denied", "thread-read:" + in + "/f": "ok", "threads": "ok",
		"thread-vm": "EPERM", "append:" + in + "/f": "denied", "append:" + out + "/x": "ok",
		// Without Net and Exec, TCP and UDP sockets are made, and never addressed.
		// The child may execute its own executable, for the second stage,
		// but the final filter refuses execve without Exec.
		"execdial:none": "EPERM",
		"dial:" + addr:  "EPERM", "udp": "ok", "udp-sendto:" + addr: "EPERM", "udp-join": "EPERM", "tcp-listen": "EPERM", "tcp-fastopen:" + addr: "EPERM",
		"exec:/bin/true": "EPERM", "ptrace": "EPERM", "io_uring": "EPERM",
		"socket:unix": "EPERM", "socket:inet": "ok", "socket:inet6": "ok", "socket:netlink": "EPERM",
		"socket:packet": "EPERM", "socket:vsock": "EPERM", "socketpair": "ok",
		"mount": "EPERM", "unshare": "EPERM", "clone-ns": "EPERM", "clone3": "ENOSYS",
		"personality": "EPERM", "personality-query": "ok",
		"kill-parent": "EPERM", "kill-self": "ok", "keyctl": "EPERM", "bpf": "EPERM", "perf": "EPERM",
		"userfaultfd": "EPERM", "settime": "EPERM", "open_by_handle_at": "EPERM",
	}
	if abi >= 3 {
		want["truncate:"+secret+"/f"] = "denied"
	}
	checkProbe(t, "both layers", res, want)

	// Exec, without Net: the programs that the probe starts are confined.
	s = base
	s.Exec = true
	s.Ops = []string{"exec:/bin/true", "execread:" + secret + "/f", "execread:" + in + "/f",
		"execdial:" + addr, "kill-parent", "kill-self", "write:" + out + "/y", "threads",
		"socket:inet", "socket:inet6", "socket:unix", "socketpair", "ptrace", "ptrace-child", "vm-read-self"}
	res = startProbe(t, s)
	want = map[string]string{"exec:/bin/true": "ok", "execread:" + secret + "/f": "exit 1",
		"execread:" + in + "/f": "ok", "execdial:" + addr: "EPERM", "kill-self": "ok",
		"write:" + out + "/y": "ok", "threads": "ok", "socket:inet": "EPERM", "socket:inet6": "EPERM",
		"socket:unix": "EPERM", "socketpair": "ok", "ptrace": "EPERM", "ptrace-child": "EPERM", "vm-read-self": "EPERM"}
	if abi >= 9 {
		want["socket:unix"] = "ok"
	}
	if abi >= 6 {
		want["kill-parent"] = "EPERM" // Landlock's scoping of signals
	}
	checkProbe(t, "exec", res, want)

	// Net and Exec: IP sockets, for the probe and its programs.
	s = base
	s.Net, s.Exec = true, true
	s.Ops = []string{"dial:" + addr, "execdial:" + addr, "socket:inet6", "socket:netlink", "socket:unix",
		"socket:packet", "read:/etc/hosts", "read:" + secret + "/f"}
	res = startProbe(t, s)
	want = map[string]string{"dial:" + addr: "ok", "execdial:" + addr: "ok", "socket:inet6": "ok",
		"socket:netlink": "ok", "socket:unix": "EPERM", "socket:packet": "EPERM", "read:/etc/hosts": "ok",
		"read:" + secret + "/f": "denied"}
	if abi >= 9 {
		want["socket:unix"] = "ok"
	}
	checkProbe(t, "net and exec", res, want)

	// Landlock alone: the files, TCP and the scoping without the filter.
	// A dynamically linked child (cgo) reads the system's libraries, for the
	// loader of its second stage, and executes none of the programs there.
	s = base
	s.NoSeccomp = true
	s.Ops = []string{"read:" + secret + "/f", "write:" + secret + "/x", "dial:" + addr, "exec:/bin/true",
		"thread-read:" + secret + "/f", "kill-parent", "read:" + in + "/f", "append:" + in + "/f", "tcp-fastopen:" + addr,
		"io_uring", "unshare", "userfaultfd", "bpf", "keyctl", "vm-read-self", "clone3", "personality"}
	libProgram := probeLibProgram()
	if libProgram != "" {
		s.Ops = append(s.Ops, "exec:"+libProgram)
	}
	exe, _ := os.Executable()
	t.Logf("a program among the libraries: %q; the interpreter of the test binary: %q", libProgram, elfInterpreter(exe))
	res = startProbe(t, s)
	// What the system of the test refuses without the filter (Docker's own
	// seccomp profile, the kernel's settings), for the record.
	t.Logf("landlock alone: %v", res.Results)
	want = map[string]string{"read:" + secret + "/f": "EACCES", "write:" + secret + "/x": "EACCES",
		"exec:/bin/true": "EACCES", "thread-read:" + secret + "/f": "EACCES", "read:" + in + "/f": "ok",
		"append:" + in + "/f": "EACCES"}
	if libProgram != "" {
		want["exec:"+libProgram] = "EACCES"
	}
	if abi >= 4 {
		want["dial:"+addr] = "EACCES"
	}
	if abi >= 6 {
		want["kill-parent"] = "EPERM"
	}
	checkProbe(t, "landlock alone", res, want)

	// The filter alone: the files are open, the rest is refused.
	s = base
	s.NoLandlock = true
	s.Ops = []string{"read:" + secret + "/f", "dial:" + addr, "exec:/bin/true", "ptrace", "io_uring", "socket:unix",
		"threads", "thread-vm"}
	res = startProbe(t, s)
	checkProbe(t, "seccomp alone", res, map[string]string{"read:" + secret + "/f": "ok", "dial:" + addr: "EPERM",
		"exec:/bin/true": "EPERM", "ptrace": "EPERM", "io_uring": "EPERM", "socket:unix": "EPERM", "threads": "ok",
		"thread-vm": "EPERM"})
}

// TestConfineLinuxABIs forces the lower ABIs of Landlock, with the test
// hook, and checks what each one applies and names as missing.
func TestConfineLinuxABIs(t *testing.T) {
	abi := landlockABI()
	t.Logf("Landlock ABI %d; kernel %s", abi, kernelRelease())
	if abi < 1 {
		t.Skip("the kernel has no Landlock")
	}
	in, out, _, secret := probeDirs(t)
	if err := os.Mkdir(out+"/a", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(out+"/b", 0o755); err != nil {
		t.Fatal(err)
	}
	for k, test := range []int{1, 2, 3, 4, 5, 6, 7} {
		if test > abi {
			continue
		}
		file := out + "/a/" + string(rune('0'+k))
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := probeSpec{Read: []string{in}, Write: []string{out}, TestABI: test, Exec: true, ExtraRead: []string{"/proc/self/task"},
			Ops: []string{"read:" + secret + "/f", "rename:" + file + ">" + out + "/b/" + filepath.Base(file),
				"truncate:" + secret + "/f", "kill-parent", "threads", "thread-read:" + secret + "/f"}}
		res := startProbe(t, s)
		t.Logf("ABI %d: %s; unconfined: %q", test, res.Record.System, res.Record.Unconfined)
		want := map[string]string{"read:" + secret + "/f": "EACCES", "threads": "ok", "thread-read:" + secret + "/f": "EACCES",
			"rename:" + file + ">" + out + "/b/" + filepath.Base(file): "ok", "truncate:" + secret + "/f": "EACCES",
			"kill-parent": "ok"}
		if test < 2 {
			want["rename:"+file+">"+out+"/b/"+filepath.Base(file)] = "EXDEV"
		}
		if test < 3 {
			want["truncate:"+secret+"/f"] = "ok" // the gap that the record names
		}
		if test >= 6 {
			want["kill-parent"] = "EPERM"
		}
		checkProbe(t, "ABI "+string(rune('0'+test)), res, want)
		// Every ABI takes the two stages.
		if !strings.Contains(res.Record.System, "re-executed") {
			t.Errorf("ABI %d: %q, want re-executed", test, res.Record.System)
		}
		gaps := strings.Join(res.Record.Unconfined, "\n")
		for _, c := range []struct {
			missing bool
			part    string
		}{
			{test < 2, "has no REFER"}, {test < 3, "truncate(2)"}, {test < 5, "ioctls"},
			{test < 9, "AF_UNIX"}, {test < 6, "scoping:"},
		} {
			if strings.Contains(gaps, c.part) != c.missing {
				t.Errorf("ABI %d: the record %q names %q: %v", test, res.Record.Unconfined, c.part, !c.missing)
			}
		}
	}
	if err := os.WriteFile(secret+"/f", []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without Exec, the filter refuses the signals to other processes that
	// Landlock before ABI 6 does not scope.
	res := startProbe(t, probeSpec{Read: []string{in}, TestABI: 5, Ops: []string{"kill-parent", "kill-self"}})
	checkProbe(t, "ABI 5 without Exec", res, map[string]string{"kill-parent": "EPERM", "kill-self": "ok"})
}

// probeLibProgram returns a program in a directory of the system's libraries
// (/usr/lib, which /lib is on a merged system), or "".
func probeLibProgram() string {
	for _, path := range []string{"/usr/lib/apt/apt-helper", "/usr/lib/git-core/git", "/lib/apt/apt-helper"} {
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

func kernelRelease() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return "?"
	}
	return unix.ByteSliceToString(u.Release[:])
}

// probeForeignArch makes a system call of another ABI, which the filter
// kills the process for.
func probeForeignArch() {
	if runtime.GOARCH == "amd64" {
		unix.RawSyscall(0x40000000|unix.SYS_GETPID, 0, 0, 0) // x32
	}
}

// TestConfineLinuxForeignArch checks that the filter kills a process that
// makes a system call of x32 (amd64).
func TestConfineLinuxForeignArch(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("x32 is an ABI of amd64")
	}
	spec := `{"Ops":["foreign-arch"]}`
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{confineProbeVar + "=" + spec}
	out, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGSYS {
		t.Fatalf("the probe was not killed by SIGSYS: %v %s", err, out)
	}
}

func confineFailures(t *testing.T) []confineFailure {
	return []confineFailure{
		{name: "no landlock", want: "the kernel has no Landlock", set: func(t *testing.T) {
			confineTestABI = -1
			t.Cleanup(func() { confineTestABI = 0 })
		}},
		// A child that does not confine itself, as an older build of
		// orochi would not: its ready message has no record.
		{name: "no record", want: "did not confine itself", set: func(t *testing.T) {},
			opts: func(o ExecOptions) ExecOptions {
				o.Command = []string{"/bin/sh", "-c", `read init; echo '{"type":"ready","version":1}'; read x`}
				return o
			}},
	}
}

// TestConfineLinuxForgedStage starts the probe as a second stage that no
// first stage made: it must refuse to run, for each part of the confinement
// that is missing.
func TestConfineLinuxForgedStage(t *testing.T) {
	if abi := landlockABI(); abi < 1 {
		t.Skip("the kernel has no Landlock")
	}
	in, _, _, secret := probeDirs(t)
	// A test that runs with no_new_privs already (a container's option)
	// cannot forge a stage without it.
	none := "no_new_privs"
	if nnp, _ := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); nnp == 1 {
		none = "seccomp filter"
	}
	for _, c := range []struct{ forge, want string }{
		{"none", none},
		{"nnp", "seccomp filter"},
		{"filter", "Landlock domain"},
	} {
		res := startProbeErr(t, probeSpec{Read: []string{in}, Forge: c.forge, Ops: []string{"read:" + secret + "/f"}})
		t.Logf("forged with %s: %s", c.forge, res.Error)
		if !strings.Contains(res.Error, c.want) || res.Results != nil {
			t.Errorf("forged with %s: error %q, results %v; want an error with %q and no results", c.forge, res.Error, res.Results, c.want)
		}
	}
}
