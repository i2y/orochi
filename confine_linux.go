//go:build linux && (amd64 || arm64)

package orochi

import (
	"crypto/rand"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/hostapi"
)

// On Linux the child confines itself (childConfineSelf), before it makes its
// Executor, with what an unprivileged process can apply to itself:
// no_new_privs, a Landlock domain for the files (and TCP, and the scoping of
// abstract Unix sockets and signals), and a seccomp filter for the rest. Both
// are inherited by the programs that it starts. Landlock and seccomp act per
// thread, and a Go process has several threads before main, so each part must
// reach all of them. With every ABI of Landlock the child does it in two
// stages: it confines one thread (no_new_privs, Landlock, and a first filter
// that marks it), and executes its own executable again from that thread.
// The new image starts with that one thread, whose confinement every later
// thread inherits; it finds the state of the first stage in a sealed memfd,
// checks that the confinement is in effect, and installs the final filter
// with SECCOMP_FILTER_FLAG_TSYNC before any code runs.
//
// Landlock ABI 8's LANDLOCK_RESTRICT_SELF_TSYNC could confine every thread at
// once, without the re-execution; that path is left out until a kernel with
// ABI 8 is available to test it on, and such a kernel takes the two stages.
// Nothing here depends on cgo: a binary with cgo takes the same path.

// confineHost prepares the host's side: the child confines itself, and the
// host requires its record in the ready message.
func confineHost(c *childConfig, sandbox *Sandbox, init *childInit) error {
	init.Confine = &childConfine{TestABI: confineTestABI}
	c.selfConfined = true
	return nil
}

// The rights of Landlock, by the ABI that brought them.
const (
	llFS1 = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM
	// llFileRights are the rights that a rule on a file that is not a
	// directory may have.
	llFileRights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
		unix.LANDLOCK_ACCESS_FS_IOCTL_DEV | unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	// llRead is a Read entry's.
	llRead = unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
	// llWrite is a Write entry's: all but making devices, and executing.
	llWrite = llRead | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER |
		unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV |
		unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	llExec = unix.LANDLOCK_ACCESS_FS_EXECUTE
	llTCP  = unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
)

// landlockHandledFS returns the file rights that Landlock ABI abi handles.
func landlockHandledFS(abi int) uint64 {
	h := uint64(llFS1)
	if abi >= 2 {
		h |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		h |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 5 {
		h |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	if abi >= 9 {
		h |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	return h
}

// landlockRulesetAttr is struct landlock_ruleset_attr of ABI 6; the kernels
// of the earlier ABIs take it as long as the fields they do not know are 0.
type landlockRulesetAttr struct {
	handledAccessFS  uint64
	handledAccessNet uint64
	scoped           uint64
}

// landlockABI returns the kernel's Landlock ABI, 0 without Landlock.
func landlockABI() int {
	r, _, e := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if e != 0 {
		return 0
	}
	return int(r)
}

// llRule is a path of the ruleset and its rights.
type llRule struct {
	path   string
	access uint64
	entry  bool // a Sandbox entry, which must exist; the needs may not
	pin    bool // keep its descriptor open (/proc, /sys)
}

// llPinned are the descriptors of the paths of /proc and /sys that the rules
// name: a rule is on an inode, and those of /proc are made again at each
// lookup unless something holds them.
var llPinned []int

// childNeeds returns the paths that the child, and the programs that it
// starts, need besides the Sandbox's entries (see Confinement).
//
// For the second stage of the confinement the child may also execute its own
// executable, and, when that is linked dynamically (cgo), execute its program
// interpreter (the dynamic loader) and read the system's libraries. Only the
// file of an execve and its interpreter need Landlock's EXECUTE (the kernel
// opens them with __FMODE_EXEC); the loader opens and maps the libraries with
// READ_FILE, so the library directories are not executable without Exec.
func childNeeds(p confinePolicy) []llRule {
	const rf, rd = unix.LANDLOCK_ACCESS_FS_READ_FILE, unix.LANDLOCK_ACCESS_FS_READ_DIR
	var needs []llRule
	add := func(access uint64, pin bool, paths ...string) {
		for _, path := range paths {
			needs = append(needs, llRule{path: path, access: access, pin: pin})
		}
	}
	if path, err := os.Executable(); err == nil {
		add(rf|llExec, false, path)
		if interp := elfInterpreter(path); interp != "" {
			add(rf|llExec, false, interp)
			add(rf|rd, false, "/lib", "/lib64", "/usr/lib", "/usr/lib64", "/lib32", "/usr/lib32")
			add(rf, false, "/etc/ld.so.cache")
		}
	}
	add(rf|unix.LANDLOCK_ACCESS_FS_WRITE_FILE|unix.LANDLOCK_ACCESS_FS_TRUNCATE, false, "/dev/null")
	add(rf, false, "/dev/zero", "/dev/random", "/dev/urandom")
	// The time zone (time, zoneinfo: sysconfig's TZPATH).
	add(rf, false, "/etc/localtime")
	add(rf|rd, false, "/usr/share/zoneinfo", "/usr/lib/zoneinfo", "/usr/share/lib/zoneinfo", "/etc/zoneinfo")
	// The information about the system that the Sandbox allows.
	add(rf, false, "/etc/passwd", "/etc/group", "/etc/services", "/etc/protocols")
	add(rf, true, "/proc/loadavg", "/proc/stat", "/sys/devices/system/cpu/online",
		"/proc/self/comm", "/proc/self/loginuid")
	add(rf|rd, true, "/proc/self/fd", "/proc/self/fdinfo")
	if p.net {
		add(rf, false, "/etc/hosts", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/host.conf", "/etc/gai.conf")
		add(rf|rd, false, "/etc/ssl", "/etc/pki", "/etc/ca-certificates", "/usr/share/ca-certificates",
			"/usr/local/share/ca-certificates", "/usr/local/ssl")
	}
	if p.net && p.command {
		// The length of the queue of connections, which Go's net.Listen reads
		// (orochi.serve).
		add(rf, true, "/proc/sys/net/core/somaxconn")
	}
	if p.exec {
		add(rf|rd|llExec, false, "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/libexec",
			"/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libx32", "/lib", "/lib32", "/lib64", "/libx32")
		add(rf, false, "/etc/ld.so.cache")
	}
	return needs
}

// confineStage is the state that the first stage hands the second, in a
// sealed memfd whose descriptor confineStageVar names.
type confineStage struct {
	Policy string       `json:"policy"` // confinePolicy.key
	ABI    int          `json:"abi"`
	Canary string       `json:"canary"` // where mknod(2) of a device is refused by Landlock alone
	Pinned []int        `json:"pinned,omitempty"`
	Carry  confineCarry `json:"carry"`
}

// confineStageVar is the variable of the environment by which the first
// stage gives the second the descriptor of its state.
const confineStageVar = "OROCHI_CONFINE_STAGE"

// confineMarkerFD is the descriptor whose close(2) the first stage's filter
// answers with EHWPOISON, which no kernel gives for it: the second stage
// sees by it that the filter is in effect.
const confineMarkerFD = 0x7ffffffe

var (
	confineResumeOnce sync.Once
	confineResumed    *confineStage
	confineResumeErr  error
)

// confineResume returns the state of the first stage when the process is the
// second, and nil otherwise. It takes the state once: it unsets the variable
// and closes the memfd, so that no code that the process runs later can read
// them.
func confineResume() (*confineStage, error) {
	confineResumeOnce.Do(func() {
		v, ok := os.LookupEnv(confineStageVar)
		if !ok {
			return
		}
		os.Unsetenv(confineStageVar)
		// Until it is read, for a panic: this is no first stage.
		confineResumeErr = errors.New("the second stage of the confinement is not read")
		st, err := readConfineStage(v)
		if err != nil {
			confineResumeErr = fmt.Errorf("the second stage of the confinement: %w", err)
			return
		}
		confineResumed, confineResumeErr = st, nil
	})
	return confineResumed, confineResumeErr
}

func readConfineStage(v string) (*confineStage, error) {
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("%s=%q is not a descriptor", confineStageVar, v)
	}
	defer unix.Close(fd)
	const sealed = unix.F_SEAL_SEAL | unix.F_SEAL_SHRINK | unix.F_SEAL_GROW | unix.F_SEAL_WRITE
	seals, err := unix.FcntlInt(uintptr(fd), unix.F_GET_SEALS, 0)
	if err != nil || seals&sealed != sealed {
		return nil, fmt.Errorf("descriptor %d is not the sealed memfd of the first stage", fd)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	buf := make([]byte, st.Size)
	if n, err := unix.Pread(fd, buf, 0); err != nil || n != len(buf) {
		return nil, fmt.Errorf("read the state of the first stage: %v", err)
	}
	var s confineStage
	if err := json.Unmarshal(buf, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// elfInterpreter returns the program interpreter of the executable path, or
// "" for a static one.
func elfInterpreter(path string) string {
	f, err := elf.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP {
			b := make([]byte, prog.Filesz)
			if _, err := prog.ReadAt(b, 0); err == nil {
				return strings.TrimRight(string(b), "\x00")
			}
		}
	}
	return ""
}

// confineResumeCarry returns what the caller of the first stage carried
// through the re-execution, when the process is the second stage.
func confineResumeCarry() (*confineCarry, error) {
	st, err := confineResume()
	if st == nil {
		return nil, err
	}
	return &st.Carry, err
}

// confineSelf confines the process, all its threads, to p, and returns the
// record of what it applied. It executes the process again (see the top of
// the file), with carry, and does not return unless it fails: the new image
// calls it again, with the same p, to finish.
func confineSelf(p confinePolicy, carry *confineCarry) (*childConfined, error) {
	runtime.LockOSThread()
	st, err := confineResume()
	if err != nil {
		return nil, err
	}
	if st != nil {
		defer runtime.UnlockOSThread()
		return confineStage2(p, st)
	}
	abi := landlockABI()
	if p.testABI < 0 {
		abi = 0
	} else if p.testABI > 0 && p.testABI < abi {
		abi = p.testABI
	}
	if abi < 1 && !p.noLandlock {
		runtime.UnlockOSThread()
		return nil, errors.New("the kernel has no Landlock (it is not built in, or not enabled at boot: see the lsm= parameter); set ExecOptions.Confine to ConfineNone to rely on orochi's own checks")
	}
	if p.noLandlock {
		defer runtime.UnlockOSThread()
		return confineSeccompOnly(p, abi)
	}
	// The first stage leaves this thread confined and the others not: it
	// keeps the thread locked, so that it ends with its goroutine, and the
	// caller fails closed on an error. Landlock's domains of threads that
	// restricted themselves one by one would be siblings, which the scoping
	// of signals keeps apart; the second stage's threads all descend from
	// one, and share its domain.
	return nil, confineStage1(p, abi, carry)
}

// confineSeccompOnly installs the final filter alone, on every thread, with
// the no_new_privs that its TSYNC gives them: the probe of the tests that
// checks the filter without Landlock (confinePolicy.noLandlock, which only
// the tests set).
func confineSeccompOnly(p confinePolicy, abi int) (*childConfined, error) {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return nil, fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if err := seccompInstall(p, abi); err != nil {
		return nil, err
	}
	return &childConfined{System: "seccomp"}, nil
}

// seccompInstall installs the final filter of p on every thread.
func seccompInstall(p confinePolicy, abi int) error {
	prog, err := seccompFilter(p, abi)
	if err != nil {
		return err
	}
	return seccompLoad(prog, unix.SECCOMP_FILTER_FLAG_TSYNC)
}

func seccompLoad(prog []unix.SockFilter, flags uintptr) error {
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	r, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, flags, uintptr(unsafe.Pointer(&fprog)))
	runtime.KeepAlive(prog)
	if e != 0 {
		return fmt.Errorf("seccomp: %w", e)
	}
	if r != 0 {
		return fmt.Errorf("seccomp: thread %d cannot take the filter", r)
	}
	return nil
}

// confineStage1 confines the calling thread and executes the process again
// from it. It returns only an error.
func confineStage1(p confinePolicy, abi int, carry *confineCarry) error {
	canary, err := confineCanaryDir(p)
	if err != nil {
		return err
	}
	rulesetFD, err := landlockRuleset(p, abi)
	if err != nil {
		return err
	}
	defer unix.Close(rulesetFD)
	st := confineStage{Policy: p.key(), ABI: abi, Canary: canary, Pinned: llPinned}
	if carry != nil {
		st.Carry = *carry
	}
	for _, fd := range append(append([]int(nil), st.Pinned...), st.Carry.FDs...) {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
			return fmt.Errorf("keep descriptor %d for the second stage: %w", fd, err)
		}
	}
	memfd, err := confineStageFile(&st)
	if err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if _, _, e := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(rulesetFD), 0, 0); e != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", e)
	}
	prog, err := seccompStage1Filter()
	if err != nil {
		return err
	}
	if err := seccompLoad(prog, 0); err != nil {
		return err
	}
	env := []string{confineStageVar + "=" + strconv.Itoa(memfd)}
	environ := os.Environ()
	if carry != nil && carry.Environ != nil {
		environ = carry.Environ
	}
	env = append(env, environWithout(environ, confineStageVar)...)
	if carry != nil {
		env = append(env, carry.Env...)
	}
	err = syscall.Exec("/proc/self/exe", os.Args, env)
	return fmt.Errorf("execute the child's own executable for the second stage of the confinement: %w", err)
}

// confineStageFile writes st to a sealed memfd, which the exec keeps.
func confineStageFile(st *confineStage) (int, error) {
	data, err := json.Marshal(st)
	if err != nil {
		return -1, err
	}
	fd, err := unix.MemfdCreate("orochi-confine", unix.MFD_ALLOW_SEALING)
	if err != nil {
		return -1, fmt.Errorf("memfd_create: %w", err)
	}
	if n, err := unix.Write(fd, data); err != nil || n != len(data) {
		unix.Close(fd)
		return -1, fmt.Errorf("write the state of the first stage: %v", err)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_ADD_SEALS,
		unix.F_SEAL_SEAL|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_WRITE); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("seal the state of the first stage: %w", err)
	}
	return fd, nil
}

// confineCanary tries to make a character device in dir, which Landlock
// refuses (no rule has MAKE_CHAR) before the permissions of the directory
// and the capability that the kernel checks after it.
func confineCanary(dir string) error {
	var b [8]byte
	rand.Read(b[:])
	name := filepath.Join(dir, fmt.Sprintf(".orochi-confine-%d-%x", os.Getpid(), b))
	err := unix.Mknod(name, unix.S_IFCHR|0o600, int(unix.Mkdev(1, 3)))
	if err == nil {
		unix.Unlink(name)
	}
	return err
}

// confineCanaryDir returns a directory where the canary, before the
// confinement, is not refused with EACCES (so that EACCES after it is
// Landlock's).
func confineCanaryDir(p confinePolicy) (string, error) {
	dirs := []string{"/tmp", "/dev/shm", "/var/tmp", os.TempDir()}
	dirs = append(dirs, p.write...)
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	for _, dir := range dirs {
		if err := confineCanary(dir); err == nil || errors.Is(err, unix.EPERM) {
			return dir, nil
		}
	}
	return "", fmt.Errorf("no directory where the second stage can check Landlock (it makes a device node in /tmp, /dev/shm, /var/tmp or a Write entry, which Landlock refuses)")
}

// confineStage2 checks the confinement of the first stage, and installs the
// final filter on every thread.
func confineStage2(p confinePolicy, st *confineStage) (*childConfined, error) {
	if st.Policy != p.key() {
		return nil, errors.New("the first stage confined the process to another policy")
	}
	llPinned = st.Pinned
	for _, fd := range append(append([]int(nil), st.Pinned...), st.Carry.FDs...) {
		unix.CloseOnExec(fd)
	}
	if nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || nnp != 1 {
		return nil, errors.New("the second stage has no no_new_privs")
	}
	if err := unix.Close(confineMarkerFD); err != unix.EHWPOISON {
		return nil, errors.New("the second stage has not the first stage's seccomp filter")
	}
	if err := confineCanary(st.Canary); !errors.Is(err, unix.EACCES) {
		return nil, fmt.Errorf("the second stage is not in the first stage's Landlock domain (a device node in %s: %v)", st.Canary, err)
	}
	parts := []string{fmt.Sprintf("landlock ABI %d", st.ABI)}
	if !p.noSeccomp {
		if err := seccompInstall(p, st.ABI); err != nil {
			return nil, err
		}
		parts = append(parts, "seccomp")
	}
	parts = append(parts, "re-executed")
	return &childConfined{System: strings.Join(parts, ", "), Unconfined: landlockGaps(p, st.ABI)}, nil
}

// landlockGaps names what Landlock ABI abi leaves to orochi's checks or to
// the seccomp filter.
func landlockGaps(p confinePolicy, abi int) []string {
	var gaps []string
	if abi < 2 {
		gaps = append(gaps, fmt.Sprintf("file rights: Landlock ABI %d has no REFER right, so a file cannot be renamed or linked into another directory (EXDEV)", abi))
	}
	if abi < 3 {
		gaps = append(gaps, fmt.Sprintf("file rights: Landlock ABI %d does not check truncate(2), which only orochi's check refuses outside the Write entries", abi))
	}
	if abi < 5 {
		gaps = append(gaps, fmt.Sprintf("file rights: Landlock ABI %d does not check the ioctls of devices", abi))
	}
	if abi < 9 {
		gaps = append(gaps, fmt.Sprintf("file rights: Landlock ABI %d cannot check the path of an AF_UNIX socket, so socket(AF_UNIX) is refused (socketpair is allowed)", abi))
	}
	if abi < 4 && !p.net {
		gaps = append(gaps, fmt.Sprintf("tcp: Landlock ABI %d does not check TCP bind and connect; the seccomp filter refuses IP sockets, or their addresses", abi))
	}
	if abi < 6 {
		gaps = append(gaps, fmt.Sprintf("scoping: Landlock ABI %d does not scope abstract Unix sockets and signals; orochi's check refuses abstract names, and %s", abi, signalCover(p)))
	}
	return gaps
}

func signalCover(p confinePolicy) string {
	if p.exec {
		return "with Exec nothing but orochi's check refuses signals to other processes"
	}
	return "the seccomp filter refuses signals to other processes"
}

// landlockRuleset makes the ruleset of p, for ABI abi, and returns its
// descriptor. Its scoping of signals is the second stage's: the threads of
// that image all descend from the thread that executed it, and share its
// domain, so the scoping does not keep them apart.
func landlockRuleset(p confinePolicy, abi int) (int, error) {
	attr := landlockRulesetAttr{handledAccessFS: landlockHandledFS(abi)}
	if abi >= 4 && !p.net {
		attr.handledAccessNet = llTCP
	}
	if abi >= 6 {
		attr.scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}
	r, _, e := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if e != 0 {
		return -1, fmt.Errorf("landlock_create_ruleset: %w", e)
	}
	fd := int(r)
	var rules []llRule
	read, write := uint64(llRead), uint64(llWrite)
	if p.exec {
		read |= llExec
		write |= llExec
	}
	for _, path := range append(append([]string(nil), p.read...), p.extraRead...) {
		rules = append(rules, llRule{path: path, access: read, entry: true})
	}
	for _, path := range p.write {
		rules = append(rules, llRule{path: path, access: write, entry: true})
	}
	for _, path := range p.code {
		rules = append(rules, llRule{path: path, access: llRead, entry: true})
	}
	for _, path := range p.own {
		rules = append(rules, llRule{path: path, access: llRead})
	}
	rules = append(rules, childNeeds(p)...)
	for _, rule := range rules {
		if err := landlockAdd(fd, rule, attr.handledAccessFS); err != nil {
			unix.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

// landlockAdd adds rule to the ruleset fd.
func landlockAdd(fd int, rule llRule, handled uint64) error {
	pfd, err := unix.Open(rule.path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if rule.entry {
			return fmt.Errorf("open %s: %w", rule.path, err)
		}
		return nil
	}
	keep := false
	defer func() {
		if !keep {
			unix.Close(pfd)
		}
	}()
	var st unix.Stat_t
	if err := unix.Fstat(pfd, &st); err != nil {
		return fmt.Errorf("stat %s: %w", rule.path, err)
	}
	access := rule.access & handled
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= llFileRights
	}
	if access == 0 {
		return nil
	}
	attr := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(pfd)}
	_, _, e := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(fd), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&attr)), 0, 0, 0)
	if e == unix.EINVAL && access&unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX != 0 && st.Mode&unix.S_IFMT != unix.S_IFDIR {
		// A kernel that takes RESOLVE_UNIX on directories only: the file
		// is then not a socket that the code may connect to.
		attr.Allowed_access &^= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
		_, _, e = unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(fd), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&attr)), 0, 0, 0)
	}
	if e != 0 {
		return fmt.Errorf("landlock_add_rule %s: %w", rule.path, e)
	}
	if rule.pin {
		keep = true
		llPinned = append(llPinned, pfd)
	}
	return nil
}

// The seccomp filter. Its program checks the architecture (another is
// killed: the i386 ABI, and x32 on amd64), then refuses with EPERM the
// ioctls that type into a terminal, the
// system calls that no code of the child needs and that reach outside it
// (seccompDenied), and those that the Sandbox does not allow: socket(2) of a
// family that it does not allow, clone(2) with the flags of namespaces,
// personality(2) beyond the default, and without Exec, execve and execveat,
// and the signals to other processes. clone3(2), whose flags are out of its
// reach, gets ENOSYS, so that the C libraries of the programs fall back to
// clone(2).
//
// The sockets, by the Sandbox:
//   - Net: AF_INET, AF_INET6 and AF_NETLINK.
//   - Neither Net nor Exec: TCP and UDP sockets of AF_INET and AF_INET6 may
//     be made but never addressed: connect, bind, listen (which binds a port
//     of its own), sendmsg, sendmmsg and sendto with an address (TCP Fast
//     Open, a datagram) are refused, and so are the joins of multicast and
//     anycast groups of setsockopt, which make the kernel send reports. So
//     the code's socket.socket() works as in process, and the refusal of
//     its connect or sendto is orochi's own, with the address, as in
//     process; only orochi's code runs in the child, which makes no other
//     use of them. The other types (raw, SCTP, MPTCP, UDP-Lite, ICMP) and
//     families are refused.
//   - Net empty with Exec: no IP socket at all, for the programs that the
//     code starts.
//   - AF_UNIX with Landlock ABI 9, which checks its paths, unless TCP
//     sockets are inert (above), whose connect and bind would not reach it.

// seccompDenied are the system calls that the filter refuses with EPERM:
// those of other processes' memory and of debugging; of mounts and
// namespaces; bpf, perf and userfaultfd; io_uring, whose operations do not
// pass through seccomp; the keyrings; kexec and modules;
// open_by_handle_at, which opens a file by its handle past the paths; the
// clock; swap, reboot and acct; and a few more of the administrator.
var seccompDenied = append([]uintptr{
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_PIDFD_GETFD, unix.SYS_KCMP, unix.SYS_PROCESS_MADVISE,
	unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT, unix.SYS_UNSHARE, unix.SYS_SETNS,
	unix.SYS_CHROOT, unix.SYS_FSOPEN, unix.SYS_FSCONFIG, unix.SYS_FSMOUNT, unix.SYS_FSPICK,
	unix.SYS_MOVE_MOUNT, unix.SYS_OPEN_TREE, unix.SYS_OPEN_TREE_ATTR, unix.SYS_MOUNT_SETATTR,
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY,
	unix.SYS_KEXEC_LOAD, unix.SYS_KEXEC_FILE_LOAD,
	unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE, unix.SYS_DELETE_MODULE,
	unix.SYS_OPEN_BY_HANDLE_AT,
	unix.SYS_SETTIMEOFDAY, unix.SYS_CLOCK_SETTIME, unix.SYS_CLOCK_ADJTIME, unix.SYS_ADJTIMEX,
	unix.SYS_SWAPON, unix.SYS_SWAPOFF, unix.SYS_REBOOT, unix.SYS_ACCT,
	unix.SYS_QUOTACTL, unix.SYS_QUOTACTL_FD, unix.SYS_SYSLOG, unix.SYS_SETHOSTNAME,
	unix.SYS_SETDOMAINNAME, unix.SYS_VHANGUP, unix.SYS_NFSSERVCTL, unix.SYS_LOOKUP_DCOOKIE,
}, seccompArchDenied...)

// seccompNamespaces are the flags of clone(2) that make namespaces.
// CLONE_NEWTIME is left out: its bit is in clone's exit signal, and only
// clone3 and unshare take it.
const seccompNamespaces = unix.CLONE_NEWNS | unix.CLONE_NEWCGROUP | unix.CLONE_NEWUTS |
	unix.CLONE_NEWIPC | unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET

// The offsets in struct seccomp_data, and of the low half of the first
// argument (little-endian, as amd64 and arm64 are).
const (
	seccompOffNr   = 0
	seccompOffArch = 4
	seccompOffArg0 = 16
	seccompOffArg1 = 24
	seccompOffArg2 = 32
	seccompOffArg4 = 48
)

// seccompFilter returns the program of the filter of p.
func seccompFilter(p confinePolicy, abi int) ([]unix.SockFilter, error) {
	var b bpfBuilder
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArch)
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, seccompAuditArch, "", "kill")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffNr)
	if seccompX32 {
		b.jump(unix.BPF_JMP|unix.BPF_JGE|unix.BPF_K, 0x40000000, "kill", "")
	}
	for _, nr := range seccompDenied {
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(nr), "eperm", "")
	}
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_CLONE3, "enosys", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_CLONE, "clone", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_SOCKET, "socket", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_PERSONALITY, "personality", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_IOCTL, "ioctl", "")
	inert := !p.net && !p.exec
	if inert {
		for _, nr := range []uintptr{unix.SYS_CONNECT, unix.SYS_BIND, unix.SYS_LISTEN, unix.SYS_SENDMSG, unix.SYS_SENDMMSG} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(nr), "eperm", "")
		}
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_SENDTO, "sendto", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_SETSOCKOPT, "sockopt", "")
	}
	if !p.exec {
		for _, nr := range []uintptr{unix.SYS_EXECVE, unix.SYS_EXECVEAT, unix.SYS_TKILL, unix.SYS_PIDFD_SEND_SIGNAL} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(nr), "eperm", "")
		}
		for _, nr := range []uintptr{unix.SYS_KILL, unix.SYS_TGKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(nr), "self", "")
		}
	}
	b.jump(unix.BPF_JMP|unix.BPF_JA, 0, "allow", "")

	b.label("clone")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg0)
	b.jump(unix.BPF_JMP|unix.BPF_JSET|unix.BPF_K, seccompNamespaces, "eperm", "allow")

	b.label("socket")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg0)
	if abi >= 9 && !inert {
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.AF_UNIX, "allow", "")
	}
	if p.net {
		for _, family := range []uint32{unix.AF_INET, unix.AF_INET6, unix.AF_NETLINK} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, family, "allow", "")
		}
	}
	if inert {
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.AF_INET, "tcp", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.AF_INET6, "tcp", "")
	}
	b.jump(unix.BPF_JMP|unix.BPF_JA, 0, "eperm", "")

	if inert {
		// A TCP socket: SOCK_STREAM (without the flags of the type), of the
		// protocol 0 or IPPROTO_TCP (not SCTP or MPTCP); or a UDP socket:
		// SOCK_DGRAM, of the protocol 0 or IPPROTO_UDP (not UDP-Lite or
		// ICMP).
		b.label("tcp")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg1)
		b.stmt(unix.BPF_ALU|unix.BPF_AND|unix.BPF_K, 0xf)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SOCK_DGRAM, "udp", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SOCK_STREAM, "", "eperm")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg2)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, "allow", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.IPPROTO_TCP, "allow", "eperm")
		b.label("udp")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg2)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, "allow", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.IPPROTO_UDP, "allow", "eperm")

		// setsockopt(2) of the joins of multicast and anycast groups, which
		// make the kernel send reports (IGMP, MLD) for a socket that is
		// otherwise never addressed.
		b.label("sockopt")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg1)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.IPPROTO_IP, "ipopt", "")
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.IPPROTO_IPV6, "ip6opt", "allow")
		b.label("ipopt")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg2)
		for _, opt := range []uint32{unix.IP_ADD_MEMBERSHIP, unix.IP_ADD_SOURCE_MEMBERSHIP, unix.MCAST_JOIN_GROUP, unix.MCAST_JOIN_SOURCE_GROUP} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, opt, "eperm", "")
		}
		b.jump(unix.BPF_JMP|unix.BPF_JA, 0, "allow", "")
		b.label("ip6opt")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg2)
		for _, opt := range []uint32{unix.IPV6_ADD_MEMBERSHIP, unix.IPV6_JOIN_ANYCAST, unix.MCAST_JOIN_GROUP, unix.MCAST_JOIN_SOURCE_GROUP} {
			b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, opt, "eperm", "")
		}
		b.jump(unix.BPF_JMP|unix.BPF_JA, 0, "allow", "")

		// sendto without an address, both halves of the pointer.
		b.label("sendto")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg4)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, "", "eperm")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg4+4)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, "allow", "eperm")
	}

	b.label("personality")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg0)
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, "allow", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0xffffffff, "allow", "eperm")

	// The two ioctls that put characters in the input of a terminal, which
	// the shell that started the process would read as a command: TIOCSTI, and
	// TIOCLINUX of the consoles (the paste of the selection). The kernel takes
	// the low half of the argument.
	b.label("ioctl")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg1)
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.TIOCSTI, "eperm", "")
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.TIOCLINUX, "eperm", "allow")

	if !p.exec {
		// kill, tgkill and the queues of signals to the child itself, as the
		// Go runtime sends them; the pid is the first argument.
		b.label("self")
		b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg0)
		b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(os.Getpid()), "allow", "eperm")
	}

	b.label("allow")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	b.label("eperm")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EPERM))
	b.label("enosys")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.ENOSYS))
	b.label("kill")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_KILL_PROCESS)
	return b.assemble()
}

// seccompStage1Filter returns the filter of the first stage: the check of the
// architecture, and the marker (confineMarkerFD). It allows the rest, execve
// included, for the re-execution; the second stage adds the final filter.
func seccompStage1Filter() ([]unix.SockFilter, error) {
	var b bpfBuilder
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArch)
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, seccompAuditArch, "", "kill")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffNr)
	if seccompX32 {
		b.jump(unix.BPF_JMP|unix.BPF_JGE|unix.BPF_K, 0x40000000, "kill", "")
	}
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_CLOSE, "", "allow")
	b.stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompOffArg0)
	b.jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, confineMarkerFD, "", "allow")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EHWPOISON))
	b.label("allow")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW)
	b.label("kill")
	b.stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_KILL_PROCESS)
	return b.assemble()
}

// bpfBuilder assembles a classic BPF program whose jumps go to labels ("" is
// the next instruction).
type bpfBuilder struct {
	ins    []unix.SockFilter
	jumps  []bpfJump
	labels map[string]int
}

type bpfJump struct {
	at     int
	jt, jf string
}

func (b *bpfBuilder) stmt(code uint16, k uint32) {
	b.ins = append(b.ins, unix.SockFilter{Code: code, K: k})
}

func (b *bpfBuilder) jump(code uint16, k uint32, jt, jf string) {
	b.jumps = append(b.jumps, bpfJump{len(b.ins), jt, jf})
	b.ins = append(b.ins, unix.SockFilter{Code: code, K: k})
}

func (b *bpfBuilder) label(name string) {
	if b.labels == nil {
		b.labels = map[string]int{}
	}
	b.labels[name] = len(b.ins)
}

func (b *bpfBuilder) assemble() ([]unix.SockFilter, error) {
	offset := func(at int, label string) (int, error) {
		if label == "" {
			return 0, nil
		}
		to, ok := b.labels[label]
		if !ok || to <= at {
			return 0, fmt.Errorf("seccomp filter: no label %q after instruction %d", label, at)
		}
		return to - at - 1, nil
	}
	for _, j := range b.jumps {
		ins := &b.ins[j.at]
		t, err := offset(j.at, j.jt)
		if err != nil {
			return nil, err
		}
		if ins.Code == unix.BPF_JMP|unix.BPF_JA {
			ins.K = uint32(t)
			continue
		}
		f, err := offset(j.at, j.jf)
		if err != nil {
			return nil, err
		}
		if t > 255 || f > 255 {
			return nil, fmt.Errorf("seccomp filter: a jump of instruction %d is too long", j.at)
		}
		ins.Jt, ins.Jf = uint8(t), uint8(f)
	}
	if len(b.ins) > 4096 {
		return nil, errors.New("seccomp filter: too many instructions")
	}
	return b.ins, nil
}

// confineCommand is hostapi.ConfineCommand.
func confineCommand(c hostapi.CommandConfinement) error {
	policy := commandPolicy(c)
	if inheritsConfinement(&c, policy) {
		return execCommandStage("/proc/self/exe", os.Args, c, true)
	}
	_, err := confineSelf(policy, &confineCarry{Payload: c.Payload, Secret: c.Secret, Environ: c.Environ})
	return err
}

// checkCommandConfined checks that the confinement of the process that started
// this one is in effect here (inheritsConfinement).
func checkCommandConfined() error {
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	mode, err2 := unix.PrctlRetInt(unix.PR_GET_SECCOMP, 0, 0, 0, 0)
	if err != nil || err2 != nil || nnp != 1 || mode != unix.SECCOMP_MODE_FILTER {
		return errors.New("the process is not confined")
	}
	if dir, err := confineCanaryDir(confinePolicy{}); err == nil {
		return fmt.Errorf("the process is in no Landlock domain (a device node in %s)", dir)
	}
	return nil
}
