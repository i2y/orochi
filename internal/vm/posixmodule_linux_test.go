package vm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestPosixChmodNoFollow checks the two ways to change a mode without
// following a link, that of kernels without fchmodat2 and the sandbox's:
// the results were observed with the C library's fchmodat.
func TestPosixChmodNoFollow(t *testing.T) {
	if unix.Access("/proc/self/fd", unix.F_OK) != nil {
		t.Skip("/proc is not mounted")
	}
	ts := newTestThreadState(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o644)
	os.WriteFile(filepath.Join(dir, "closed"), nil, 0)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.Symlink("file", filepath.Join(dir, "link"))
	os.Symlink("nothing", filepath.Join(dir, "dangling"))
	os.Symlink("sub", filepath.Join(dir, "sublink"))
	unix.Mkfifo(filepath.Join(dir, "fifo"), 0o644)
	dirfd, err := unix.Open(dir, unix.O_PATH, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dirfd)

	for _, c := range []struct {
		name  string
		flag  int
		errno unix.Errno
	}{
		{"file", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"closed", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"sub", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"fifo", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"sublink/", unix.AT_SYMLINK_NOFOLLOW, 0},
		{"link", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"dangling", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"sublink", unix.AT_SYMLINK_NOFOLLOW, unix.EOPNOTSUPP},
		{"missing", unix.AT_SYMLINK_NOFOLLOW, unix.ENOENT},
		{"", unix.AT_SYMLINK_NOFOLLOW, unix.ENOENT},
		{"file/x", unix.AT_SYMLINK_NOFOLLOW, unix.ENOTDIR},
		{"file", unix.AT_SYMLINK_NOFOLLOW | unix.AT_EMPTY_PATH, unix.EINVAL},
		{"file", 1, unix.EINVAL},
	} {
		ts.errno = 0
		if r := fchmodat_fallback(ts, dirfd, c.name, 0o600, c.flag); (r == 0) != (c.errno == 0) || ts.errno != int(c.errno) {
			t.Errorf("fchmodat_fallback(%q, %#x) = %d, errno %d, want errno %d", c.name, c.flag, r, ts.errno, c.errno)
		}
		if c.flag == unix.AT_SYMLINK_NOFOLLOW {
			if err := sbChmodNoFollow(dirfd, c.name, 0o600); posix_errno(err) != int(c.errno) && !(err == nil && c.errno == 0) {
				t.Errorf("sbChmodNoFollow(%q): %v, want errno %d", c.name, err, c.errno)
			}
		}
		if st, err := os.Lstat(dir + "/" + c.name); c.errno == 0 && (err != nil || st.Mode().Perm() != 0o600) {
			t.Errorf("%q: mode %v, %v", c.name, st.Mode(), err)
		}
	}

	// A name that changes between a file and a link all the time: the file
	// that the link leads to keeps its mode.
	target := filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, nil, 0o644)
	a, b, name := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "name")
	os.WriteFile(a, nil, 0o644)
	os.Symlink(target, b)
	os.WriteFile(name, nil, 0o644)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			unix.Renameat2(unix.AT_FDCWD, name, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
		}
	}()
	changed := 0
	for range 20000 {
		if chmod_nofollow(dirfd, "name", 0o600) == nil {
			changed++
		}
		if sbChmodNoFollow(dirfd, "name", 0o600) == nil {
			changed++
		}
	}
	close(stop)
	<-done
	if st, err := os.Lstat(target); err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("the mode of the link's target changed: %v %v", st.Mode(), err)
	}
	t.Logf("%d of 40000 calls found the file", changed)
}

func init() {
	signalChildModes["fchmodat2"] = func() {
		if err := posixRefuseFchmodat2(); err != nil {
			fmt.Println("skip:", err)
			return
		}
		dir := os.Getenv("OROCHI_CHMOD_DIR")
		fmt.Println(unix.Fchmodat(unix.AT_FDCWD, dir+"/file", 0o640, unix.AT_SYMLINK_NOFOLLOW))
		for _, name := range []string{"file", "link", "missing"} {
			fmt.Println(sbChmodNoFollow(unix.AT_FDCWD, dir+"/"+name, 0o600))
		}
	}
}

// posixRefuseFchmodat2 installs a seccomp filter that fails fchmodat2 with
// EPERM, as filters do that were written before that system call.
func posixRefuseFchmodat2() error {
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS}, // the number of the system call
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_FCHMODAT2, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	runtime.LockOSThread() // PR_SET_NO_NEW_PRIVS is the thread's
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	if _, _, e := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&prog))); e != 0 {
		return e
	}
	return nil
}

// TestPosixChmodNoFollowFiltered checks the sandbox's chmod where a seccomp
// filter refuses fchmodat2 with EPERM.
func TestPosixChmodNoFollowFiltered(t *testing.T) {
	signalChildCheck()
	dir := t.TempDir()
	os.WriteFile(dir+"/file", nil, 0o644)
	os.Symlink("file", dir+"/link")
	t.Setenv("OROCHI_CHMOD_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), signalModeEnv+"=fchmodat2")
	out, err := cmd.CombinedOutput()
	if strings.HasPrefix(string(out), "skip:") {
		t.Skip(string(out))
	}
	want := fmt.Sprintf("%v\n<nil>\n%v\n%v\n", unix.EPERM, unix.EOPNOTSUPP, unix.ENOENT)
	if string(out) != want || err != nil {
		t.Errorf("got %q, %v; want %q", out, err, want)
	}
	if st, err := os.Lstat(dir + "/file"); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
}

func TestPosixLoginName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loginuid")
	if _, ok := loginuid(path); ok {
		t.Error("a login uid without the file")
	}
	for data, want := range map[string]int64{"0": 0, "1000": 1000, "4294967294": 1<<32 - 2,
		"4294967295": -1, "": -1, "x": -1, "-1": -1, "4294967296": -1} {
		os.WriteFile(path, []byte(data), 0o644)
		got, ok := loginuid(path)
		if ok != (want >= 0) || ok && int64(got) != want {
			t.Errorf("loginuid %q = %d %v, want %d", data, got, ok, want)
		}
	}

	size := 384
	if runtime.GOARCH == "arm64" || runtime.GOARCH == "riscv64" || runtime.GOARCH == "loong64" {
		size = 400
	}
	utmp := func(recs ...any) (b []byte) {
		for i := 0; i < len(recs); i += 3 {
			r := make([]byte, size)
			binary.NativeEndian.PutUint16(r, uint16(recs[i].(int)))
			copy(r[8:40], recs[i+1].(string))
			copy(r[44:76], recs[i+2].(string))
			b = append(b, r...)
		}
		return b
	}
	long := "abcdefghijklmnopqrstuvwxyz0123456789"
	for _, c := range []struct {
		data []byte
		want string // "-" for none
	}{
		{nil, "-"}, {[]byte("short"), "-"},
		{utmp(7, "pts/1", "mia"), "mia"},
		{utmp(6, "pts/1", "LOGIN"), "LOGIN"},
		{utmp(7, "pts/11", "ann", 7, "pts/1", "mia", 7, "pts/1", "zoe"), "mia"},
		{utmp(8, "pts/1", "dead", 5, "pts/1", "init", 0, "pts/1", "empty", 2, "pts/1", "reboot"), "-"},
		{utmp(7, "/dev/pts/1", "mia"), "-"},
		{utmp(7, "pts/1", ""), ""},
		{utmp(7, "pts/1", long), long[:32]},
		{append(utmp(7, "pts/2", "mia"), "short"...), "-"},
	} {
		got, ok := utmp_user(c.data, "pts/1")
		if !ok {
			got = "-"
		}
		if got != c.want {
			t.Errorf("utmp_user = %q, want %q", got, c.want)
		}
	}

	// The errors, which CPython's os.getlogin has with such a standard input.
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	closed, err := unix.FcntlInt(uintptr(p[0]), unix.F_DUPFD_CLOEXEC, 900)
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(closed)
	open := func(name string, flags int) int {
		fd, err := unix.Open(name, flags|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		return fd
	}
	utmpPath := filepath.Join(t.TempDir(), "utmp")
	for _, c := range []struct {
		name string
		fd   int
		want unix.Errno
	}{
		{"closed", closed, unix.EBADF}, {"pipe", p[0], unix.ENOTTY}, {"file", open(path, unix.O_RDONLY), unix.ENOTTY},
		{"/dev/null", open("/dev/null", unix.O_RDWR), unix.ENOTTY},
	} {
		if got, e := tty_login(c.fd, utmpPath); got != "" || e != int(c.want) {
			t.Errorf("tty_login of %s = %q %d, want errno %d", c.name, got, e, c.want)
		}
	}
	ptmx := open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY)
	n, err := unix.IoctlGetInt(ptmx, unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(ptmx, unix.TIOCSPTLCK, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("pts/%d", n)
	tty := open("/dev/"+line, unix.O_RDWR|unix.O_NOCTTY)
	if got, e := tty_login(tty, utmpPath); got != "" || e != ENOENT {
		t.Errorf("tty_login without a utmp file = %q %d, want ENOENT", got, e)
	}
	os.WriteFile(utmpPath, utmp(7, "pts/x", "zoe", 7, line, "mia"), 0o644)
	if got, e := tty_login(tty, utmpPath); got != "mia" || e != 0 {
		t.Errorf("tty_login = %q %d, want mia", got, e)
	}

	// The name with its NUL must fit.
	if uid, ok := loginuid(loginuid_path); ok {
		if pw, found := posix_getpwuid_r(nil, uid); found {
			n := len(pw.pwName)
			b := bytes.Repeat([]byte{'z'}, n+1)
			if r := getlogin_r(b); r != 0 || charbuf_str(b) != pw.pwName || b[n] != 0 {
				t.Errorf("getlogin_r = %d %q, want %q", r, b, pw.pwName)
			}
			if r := getlogin_r(b[:n]); r != int(unix.ERANGE) {
				t.Errorf("getlogin_r with %d bytes = %d, want ERANGE", n, r)
			}
		}
	}
}

func TestPosixLoadavgAndProcessors(t *testing.T) {
	var more [5]float64
	for n, want := range map[int]int{-1: 0, 0: 0, 1: 1, 3: 3, 5: 3} {
		if got := getloadavg(more[:], n); got != want || more[3] != 0 || more[4] != 0 {
			t.Errorf("getloadavg of %d = %d %v, want %d", n, got, more, want)
		}
	}
	// The samples are those of /proc/loadavg (proc(5)), which has them with
	// two decimals, unless they change between the two readings.
	if _, err := os.Stat("/proc/loadavg"); err == nil {
		var text [3]float64
		same := false
		for i := 0; i < 5 && !same; i++ {
			data, _ := os.ReadFile("/proc/loadavg")
			getloadavg(more[:], 3)
			fmt.Sscan(string(data), &text[0], &text[1], &text[2])
			same = true
			for k, v := range text {
				same = same && math.Abs(more[k]-v) < 0.0051
			}
		}
		if !same {
			t.Errorf("getloadavg = %v, /proc/loadavg has %v", more[:3], text)
		}
	}

	// Not less than what this process may run on.
	if got := sysconf_SC_NPROCESSORS_ONLN(); got < runtime.NumCPU() {
		t.Errorf("sysconf(_SC_NPROCESSORS_ONLN) = %d with %d processors to run on", got, runtime.NumCPU())
	}
}

// TestPosixCloseRuntimeDescriptors closes every descriptor but the standard
// streams, as programs do that become daemons: Go's runtime keeps those that
// it waits with.
func TestPosixCloseRuntimeDescriptors(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "main", `import gc
def still_runs(label):
    gc.collect()
    time.sleep(0.01)
    print(label, posix.system('exit 3'), flush=True)
r, w = posix.pipe()
posix.closerange(3, 1 << 20)
show('read', posix.read, r, 1)
still_runs('closerange to a big number')
r, w = posix.pipe()
posix.closerange(3, w + 1)
show('write', posix.write, w, b'x')
still_runs('closerange')
posix.pipe()
for fd in range(3, 100):
    try:
        posix.close(fd)
    except OSError as e:
        if e.errno != 9:
            print(fd, e)
still_runs('close')
`)
}

// TestWaitForThreadChildren waits with __WNOTHREAD for children that the main
// thread started, while another thread takes the GIL again and again: the
// kernel looks at the children of the calling thread only, and Go runs the
// wait on another one than the start.
func TestWaitForThreadChildren(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, subprocess, threading, time
WNOTHREAD = 0x20000000
waits = {
    'waitpid': lambda pid: os.waitpid(pid, WNOTHREAD)[1],
    'wait4': lambda pid: os.wait4(pid, WNOTHREAD)[1],
    'wait3': lambda pid: os.wait3(WNOTHREAD)[1],
    'waitid': lambda pid: os.waitid(os.P_PID, pid, os.WEXITED | WNOTHREAD).si_status,
    'waitid nohang': lambda pid: os.waitid(os.P_PID, pid, os.WEXITED | os.WNOHANG | WNOTHREAD).si_status,
}
stop = threading.Event()
def other():
    while not stop.is_set():
        time.sleep(0.0001)
threads = [threading.Thread(target=other) for _ in range(3)]
for thread in threads: thread.start()
for i in range(12):
    for name, wait in waits.items():
        child = subprocess.Popen(['/bin/sh', '-c', 'exit 3'])
        pid, child.returncode = child.pid, 3 # which the wait takes from it
        if 'nohang' in name:
            os.waitid(os.P_PID, pid, os.WEXITED | os.WNOWAIT)
        try: print(i, name, wait(pid), flush=True)
        except OSError as e: print(i, name, e, flush=True)
stop.set()
for thread in threads: thread.join()
`)
}
