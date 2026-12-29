package orochi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// Confinement is how the operating system confines the child process of the
// ChildProcess backend (ExecOptions.Confine).
//
// Under ConfineSandbox, the Read entries of the Sandbox are read-only trees
// for the kernel too, and the Write entries read-write trees. The child, and
// the programs that it starts with Exec, may also use what orochi itself
// needs, read-only unless said:
//   - its executable, which it may execute: with Exec, and on Linux, where
//     the child executes itself again (below); a dynamically linked
//     executable (built with cgo) then also has its program interpreter
//     (read and execute), the system's library directories /lib, /lib64,
//     /usr/lib, /usr/lib64, /lib32 and /usr/lib32 (read; executable only
//     with Exec) and /etc/ld.so.cache;
//   - /dev/null (read and write), /dev/zero, /dev/random and /dev/urandom;
//   - the time zone files: /etc/localtime and the directories of TZPATH;
//   - the files of the information about the system that the Sandbox allows
//     (pwd, grp, the resolver's /etc/services and /etc/protocols): /etc/passwd
//     and /etc/group, and on Linux /proc/loadavg, /proc/stat,
//     /sys/devices/system/cpu/online and the child's own /proc/self/fd,
//     fdinfo, comm and loginuid;
//   - with Net: the resolver's files (/etc/hosts, /etc/resolv.conf,
//     /etc/nsswitch.conf, /etc/host.conf, /etc/gai.conf) and the system's CA
//     certificates (/etc/ssl, /etc/pki and the directories they link into);
//   - with Exec: the system's programs and libraries, read and execute
//     (/bin, /sbin, /usr/bin, /usr/sbin, /usr/lib, /usr/libexec, /lib and
//     /lib64 on Linux, with /etc/ld.so.cache; /bin, /sbin, /usr/bin,
//     /usr/sbin and /usr/libexec on macOS, and the listing of /dev/fd), and
//     the Read and Write entries may be executed;
//   - on macOS, what any program needs there: /usr/lib, /System/Library and
//     dyld's shared cache (and the listing of /, where dyld looks for it),
//     the metadata of the directories above the entries, the listing of the
//     working directory (the getcwd of macOS's C library reads it),
//     sysctl-read, and the Mach services of the directory service (pwd and
//     grp), of the system's configuration (_scproxy), of the notifications,
//     and with Net of DNS (mDNSResponder) and of the trust of certificates
//     (trustd).
//
// The child writes no cache on disk: the Executor's interpreter compiles the
// embedded standard library in memory.
//
// The sockets: with Net, IP sockets (and on Linux netlink). On Linux without
// Net, an IP socket can be made only without Exec, and only of TCP or UDP,
// as in process, but the filter refuses its connect, bind, listen, sendmsg,
// sendmmsg, sendto to an address and the joins of multicast groups; with
// Exec, the programs that the code starts can make none.
//
// On Linux, Landlock restricts the calling thread (orochi does not use the
// TSYNC of ABI 8, which restricts all of them, until it can be tested), and a
// Go process has several threads before main. With every ABI, the child
// confines itself in two stages: it confines one thread (no_new_privs,
// Landlock, and a seccomp filter that marks it) and executes its own
// executable again from it, with the state of the first stage in a sealed
// memfd; the new image, whose threads all descend from that one, reads and
// closes the memfd, checks that no_new_privs, the filter and the Landlock
// domain are in effect (the last by a device node that only Landlock
// refuses, in /tmp, /dev/shm, /var/tmp or a Write entry), and installs the
// final filter on every thread before any code runs. A build with cgo and
// one without take the same path. The environment of the exec, which
// /proc/self/environ shows where a Read entry covers /proc, holds the number
// of the memfd (closed by then), not the state.
//
// What the kernel does not check, and orochi's own checks still do:
//   - A Read entry under a Write entry (Write /data, Read /data/ro): Landlock
//     cannot make a subtree of a Write entry read-only, so the kernel lets the
//     code write there, and orochi's check refuses it. (Seatbelt can, and the
//     profile denies the writes.)
//   - The hosts of Net: with Net empty the child reaches no IP address, and
//     with any Net entry it may reach every host and port, and bind, as far
//     as the kernel is concerned; which hosts is orochi's check.
//   - On Linux with Exec, the attributes of the files outside the entries:
//     Landlock has no right for chmod, chown, utime and the extended
//     attributes, nor for stat. A program that the code starts cannot read,
//     write or remove such a file, but it can see that the file is there, and
//     change its mode and its times where the user may.
//   - On Linux, the parts that the kernel's Landlock lacks: Executor.Unconfined
//     names them. Before Landlock ABI 9, the kernel cannot check the path of
//     an AF_UNIX socket that is connected to, so socket(AF_UNIX) is refused
//     (socketpair is allowed), which is narrower than orochi's rule (a path
//     in a Write entry); without Net and Exec it is refused with any ABI.
//     Before ABI 6, abstract Unix socket names are refused by orochi's check
//     alone (and socket(AF_UNIX) is refused anyway), and signals to other
//     processes are refused by the seccomp filter without Exec, and by
//     nothing with Exec.
//
// Where the system cannot confine the child, NewExecutor fails: on Linux a
// kernel without Landlock, a seccomp filter that it refuses, or a second
// stage that cannot run or finds its confinement missing (no
// directory for the check of Landlock, among them); on macOS a missing
// /usr/bin/sandbox-exec or a profile that it rejects. A child whose program
// does not confine itself (an older build of orochi) is refused too.
type Confinement int

const (
	// ConfineSandbox confines the child process to what the Sandbox allows,
	// with the operating system: Landlock and seccomp on Linux, Seatbelt on
	// macOS. NewExecutor fails where the system cannot.
	ConfineSandbox Confinement = iota
	// ConfineNone leaves the child process with orochi's own checks: for a
	// Command that confines it otherwise (a container, bubblewrap), or a
	// system without the means.
	ConfineNone
)

func (c Confinement) String() string {
	switch c {
	case ConfineSandbox:
		return "ConfineSandbox"
	case ConfineNone:
		return "ConfineNone"
	}
	return fmt.Sprintf("Confinement(%d)", int(c))
}

// childConfine is, in the init message, the order to confine the child to its
// Sandbox before it makes its Executor (Linux: the child confines itself).
type childConfine struct {
	// TestABI, when it is not zero, makes the child act as if the kernel's
	// Landlock ABI were the lower of it and the kernel's, or absent when it is
	// negative: for the tests of the fallbacks and of the failure.
	TestABI int `json:"test_abi,omitempty"`
}

// childConfined is, in the ready message, the child's record of its
// confinement.
type childConfined struct {
	// System is what confines the child, such as "landlock 7, seccomp".
	System string `json:"system"`
	// Unconfined names the parts that the kernel could not apply.
	Unconfined []string `json:"unconfined,omitempty"`
}

// confineTestABI is childConfine.TestABI of the children that the host
// starts; set by tests only.
var confineTestABI int

// checkConfine checks ExecOptions.Confine.
func checkConfine(opts ExecOptions) error {
	switch opts.Confine {
	case ConfineSandbox, ConfineNone:
	default:
		return fmt.Errorf("orochi: unknown ExecOptions.Confine %d", int(opts.Confine))
	}
	if opts.Backend == InProcess && opts.Confine != ConfineSandbox {
		return fmt.Errorf("orochi: ExecOptions.Confine is for the ChildProcess backend")
	}
	return nil
}

// confines reports whether the child of opts is confined by the system.
func confines(opts ExecOptions) bool {
	return opts.Backend == ChildProcess && !opts.NoSandbox && opts.Confine == ConfineSandbox
}

// Unconfined returns the parts of the confinement of ConfineSandbox that the
// operating system could not apply to the latest child process of the
// session, each as "part: what is missing", where part is "file rights",
// "tcp" or "scoping" (see Confinement). It is empty when the child is
// confined in full, when it is not confined (ConfineNone, NoSandbox), and
// with InProcess.
func (e *Executor) Unconfined() []string {
	if e.cfg == nil {
		return nil
	}
	if p := e.cfg.unconfined.Load(); p != nil {
		return append([]string(nil), (*p)...)
	}
	return nil
}

// checkConfined checks the record of a child's ready message: a child that
// had to confine itself must say that it did.
func (c *childConfig) checkConfined(m *childMsg) error {
	if !c.selfConfined {
		return nil
	}
	if m.Confined == nil {
		return fmt.Errorf("orochi: the child process %q did not confine itself to the Sandbox (Confine is ConfineSandbox): is its program an older build of orochi?", c.command[0])
	}
	u := append([]string(nil), m.Confined.Unconfined...)
	c.unconfined.Store(&u)
	system := m.Confined.System
	c.confinedSystem.Store(&system)
	return nil
}

// wrapFailure is the error of a child that ended before it was ready, when
// what ended was the program that confines it (sandbox-exec), which says so
// on its standard error, tail.
func (c *childConfig) wrapFailure(tail string) error {
	if c.wrap == nil || !strings.HasPrefix(tail, filepath.Base(c.wrap[0])+":") {
		return nil
	}
	return fmt.Errorf("orochi: cannot confine the child process (ExecOptions.Confine): %s", tail)
}

// childConfineSelf confines the child, from its init message, before it makes
// its Executor: it returns the record of the ready message, or the error that
// the ready message reports.
func childConfineSelf(in *childInit, opts ExecOptions, carry *confineCarry) (*childConfined, error) {
	if in.Confine == nil {
		return nil, nil
	}
	if opts.Sandbox == nil {
		return nil, fmt.Errorf("orochi: the child process is to be confined without a Sandbox")
	}
	// The Sandbox's own errors (an entry that does not exist) first, with the
	// text that NewExecutor would give.
	sb, err := newSandbox(opts.Sandbox)
	if err != nil {
		return nil, err
	}
	sb.Release()
	rec, err := confineSelf(confinePolicy{
		read: opts.Sandbox.Read, write: opts.Sandbox.Write,
		net: len(opts.Sandbox.Net) != 0, exec: opts.Sandbox.Exec,
		testABI: in.Confine.TestABI,
	}, carry)
	if err != nil {
		return nil, fmt.Errorf("orochi: cannot confine the child process to the Sandbox (ExecOptions.Confine): %w", err)
	}
	return rec, nil
}

// confinePolicy is what the system confines a process to: the Sandbox, with
// the knobs of the tests.
type confinePolicy struct {
	read, write []string
	net, exec   bool
	// testABI is childConfine.TestABI.
	testABI int
	// The tests of each layer alone leave out the other (Linux).
	noLandlock, noSeccomp bool
	// extraRead are more Read entries, for the probes of the tests.
	extraRead []string
	// command says that the process is the orochi command's own
	// (confine_command.go), code are its directories of code, and own the
	// directories that the interpreter reads for itself.
	command   bool
	code, own []string
	// temp is hostapi.CommandConfinement.Temp.
	temp string
}

// confineCarry is what the caller of confineSelf keeps through the
// re-execution of the second stage: its own payload, the descriptors that
// the new image needs (their close-on-exec flag is cleared for the exec; the
// caller sets it again), and variables of the environment.
type confineCarry struct {
	Payload json.RawMessage `json:"payload,omitempty"`
	Secret  []byte          `json:"secret,omitempty"`
	FDs     []int           `json:"fds,omitempty"`
	Env     []string        `json:"-"`
	// Environ is the environment of the new image instead of the process's,
	// when it is not nil.
	Environ []string `json:"-"`
}

// key returns p as a string, which the two stages of the confinement compare.
func (p confinePolicy) key() string {
	b, _ := json.Marshal([]any{p.read, p.write, p.net, p.exec, p.testABI, p.noLandlock, p.noSeccomp, p.extraRead, p.command, p.code, p.own, p.temp})
	return string(b)
}

// resolvePath makes p absolute and evaluates its symbolic links, as the
// Sandbox resolves its entries.
func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// pathAncestors returns the directories above p, from "/" down, without p.
func pathAncestors(p string) []string {
	var out []string
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		out = append(out, d)
		if d == "/" || d == "." || !strings.HasPrefix(d, "/") {
			break
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
