//go:build darwin || linux

package orochi

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// The descriptors of a sandbox (sandbox_fds.go in internal/vm): the code
// may use only the descriptors that it opened, its standard streams when
// they are descriptors, and those of Sandbox.FDs.

// sandboxHostFile makes a file of the host outside the entries, holding
// "host data", and returns it open for reading and writing, at its end.
func sandboxHostFile(t *testing.T, dir, name string) *os.File {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err := f.WriteString("host data"); err != nil {
		t.Fatal(err)
	}
	return f
}

// checkHostFile checks that the descriptor fd of the host is still open,
// that the file named name holds "host data", and that fd is at its end.
func checkHostFile(t *testing.T, fd int, name string) {
	t.Helper()
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		t.Errorf("host descriptor %d: %v", fd, err)
		return
	}
	if pos, err := unix.Seek(fd, 0, io.SeekCurrent); err != nil || pos != int64(len("host data")) {
		t.Errorf("host descriptor %d at %d (%v), want %d", fd, pos, err, len("host data"))
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "host data" {
		t.Errorf("host file %s holds %q (%v)", name, data, err)
	}
}

// sandboxHostModule is a host module for the tests: reuse(fd) opens files
// of the host until one gets the number fd, which the code has just
// closed, and returns whether one did; isopen(fd) reports whether fd is
// open in the process. The files it opens hold "host data"; it returns
// them to check after the run.
func sandboxHostModule(t *testing.T, dir string) (*Module, func() map[int]string) {
	var mu sync.Mutex
	opened := map[int]string{}
	reuse := func(fd int) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		var extra []int
		defer func() {
			for _, e := range extra {
				syscall.Close(e)
			}
		}()
		for i := 0; i < 64; i++ {
			name := filepath.Join(dir, "reuse"+strconv.Itoa(len(opened))+"-"+strconv.Itoa(i))
			n, err := syscall.Open(name, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC, 0o600)
			if err != nil {
				return false, err
			}
			if _, err := syscall.Write(n, []byte("host data")); err != nil {
				return false, err
			}
			if n == fd {
				opened[n] = name
				return true, nil
			}
			extra = append(extra, n)
		}
		return false, nil
	}
	isopen := func(fd int) bool {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		return err == nil
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for fd := range opened {
			syscall.Close(fd)
		}
	})
	var waits atomic.Bool
	return NewModule("host", Members{
			// The next wait of the thread that calls it is what waits tells.
			"begun": Func("begun", func(th *Thread, _ Args) (Object, error) {
				ts := th.ts
				waits.Store(false)
				go func() { waitDetached(ts); waits.Store(true) }()
				return None, nil
			}),
			"waits":  FuncOf("waits", func() bool { return waits.Load() }),
			"reuse":  FuncOf("reuse", reuse),
			"isopen": FuncOf("isopen", isopen),
		}), func() map[int]string {
			mu.Lock()
			defer mu.Unlock()
			m := map[int]string{}
			for k, v := range opened {
				m[k] = v
			}
			return m
		}
}

// TestSandboxDescriptors checks that the code cannot use a descriptor of
// the host by its number, in any function that takes one, and that the
// descriptors it opens, receives and closes work as without a sandbox.
func TestSandboxDescriptors(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	host := sandboxHostFile(t, out, "host")
	hostfd := int(host.Fd())
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pair[0])
	defer syscall.Close(pair[1])
	vars := map[string]string{"RW": rw, "HOST_": strconv.Itoa(hostfd), "HOSTSOCK_": strconv.Itoa(pair[0])}
	queue := "kqueue"
	if runtime.GOOS == "linux" {
		queue = "epoll"
	}
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, vars, `
import _io, array, faulthandler, fcntl, mmap, select, socket, _socket, termios
HOST, HOSTSOCK = int(HOST_), int(HOSTSOCK_)
FD = os.open(RW + '/mine', os.O_RDWR | os.O_CREAT)
t('read', os.read, HOST, 100)
t('readinto', os.readinto, HOST, bytearray(4))
t('pread', os.pread, HOST, 1, 0)
t('write', os.write, HOST, b'x')
t('lseek', os.lseek, HOST, 0, 0)
t('fstat', os.fstat, HOST)
t('stat', os.stat, HOST)
t('fsync', os.fsync, HOST)
t('ftruncate', os.ftruncate, HOST, 0)
t('truncate', os.truncate, HOST, 0)
t('fchmod', os.fchmod, HOST, 0o600)
t('chmod', os.chmod, HOST, 0o600)
t('fchown', os.fchown, HOST, -1, -1)
t('utime', os.utime, HOST)
t('listdir', os.listdir, HOST)
t('scandir', os.scandir, HOST)
t('get_inheritable', os.get_inheritable, HOST)
t('set_inheritable', os.set_inheritable, HOST, True)
t('get_blocking', os.get_blocking, HOST)
t('set_blocking', os.set_blocking, HOST, False)
t('get_terminal_size', os.get_terminal_size, HOST)
t('isatty', os.isatty, HOST)
t('device_encoding', os.device_encoding, HOST)
t('dup', os.dup, HOST)
t('dup2 from', os.dup2, HOST, FD)
t('dup2 over', os.dup2, FD, HOST)
t('close', os.close, HOST)
t('FileIO', _io.FileIO, HOST, 'r', closefd=False)
t('open', open, HOST, 'rb', closefd=False)
t('opener', open, RW + '/o', 'rb', opener=lambda path, flags: HOST)
t('mmap', mmap.mmap, HOST, 1)
t('socket', _socket.socket, fileno=HOSTSOCK)
t('fromfd', socket.fromfd, HOSTSOCK, socket.AF_UNIX, socket.SOCK_STREAM)
t('socket.dup', _socket.dup, HOSTSOCK)
t('socket.close', _socket.close, HOSTSOCK)
t('select', select.select, [HOST], [], [], 0)
def poll():
    p = select.poll()
    p.register(HOST)
    return [e for fd, e in p.poll(10000)]
t('poll', poll)
if hasattr(select, 'kqueue'):
    t('queue fromfd', select.kqueue.fromfd, HOST)
    kq = select.kqueue()
    t('queue add', kq.control, [select.kevent(HOST, select.KQ_FILTER_READ, select.KQ_EV_ADD)], 0)
    t('queue proc', kq.control, [select.kevent(1, select.KQ_FILTER_PROC, select.KQ_EV_ADD, select.KQ_NOTE_EXIT)], 0)
    kq.close()
else:
    t('queue fromfd', select.epoll.fromfd, HOST)
    ep = select.epoll()
    t('queue add', ep.register, HOST)
    ep.close()
t('fcntl', fcntl.fcntl, HOST, fcntl.F_GETFD)
t('ioctl', fcntl.ioctl, HOST, termios.FIOCLEX)
t('flock', fcntl.flock, HOST, fcntl.LOCK_SH)
t('lockf', fcntl.lockf, HOST, fcntl.LOCK_SH)
t('dump_traceback', faulthandler.dump_traceback, HOST)
t('dump_c_stack', faulthandler.dump_c_stack, HOST)
a, b = socket.socketpair()
t('send host', a.sendmsg, [b'x'], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array('i', [HOST]).tobytes())])
def pass_fd():
    a.sendmsg([b'x'], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array('i', [FD]).tobytes())])
    msg, anc, flags, addr = b.recvmsg(1, socket.CMSG_LEN(4))
    n = array.array('i', anc[0][2])[0]
    os.fstat(n)
    os.close(n)
    return msg
t('pass own', pass_fd)
t('dup own', lambda: os.close(os.dup(FD)))
t('dup2 own', lambda: os.dup2(FD, os.dup(FD)) > 0)
t('fcntl dupfd', lambda: os.close(fcntl.fcntl(FD, fcntl.F_DUPFD, 0)))
t('closerange', os.closerange, 0, 65536)
t('after closerange', os.fstat, FD)
t('socket after closerange', a.send, b'x')
`)
	want := strings.ReplaceAll(`
		read: OSError 9
		readinto: OSError 9
		pread: OSError 9
		write: OSError 9
		lseek: OSError 9
		fstat: OSError 9
		stat: OSError 9
		fsync: OSError 9
		ftruncate: OSError 9
		truncate: OSError 9
		fchmod: OSError 9
		chmod: OSError 9
		fchown: OSError 9
		utime: OSError 9
		listdir: OSError 9
		scandir: OSError 9
		get_inheritable: OSError 9
		set_inheritable: OSError 9
		get_blocking: OSError 9
		set_blocking: OSError 9
		get_terminal_size: OSError 9
		isatty: ok False
		device_encoding: ok None
		dup: OSError 9
		dup2 from: OSError 9
		dup2 over: OSError 9
		close: OSError 9
		FileIO: OSError 9
		open: OSError 9
		opener: OSError 9
		mmap: OSError 9
		socket: OSError 9
		fromfd: OSError 9
		socket.dup: OSError 9
		socket.close: OSError 9
		select: OSError 9
		poll: ok [32]
		queue fromfd: OSError 9
		queue add: OSError 9
		QUEUEPROC
		fcntl: OSError 9
		ioctl: OSError 9
		flock: OSError 9
		lockf: OSError 9
		dump_traceback: ok None
		dump_c_stack: ok None
		send host: OSError 9
		pass own: ok b'x'
		dup own: ok None
		dup2 own: ok True
		fcntl dupfd: ok None
		closerange: ok None
		after closerange: OSError 9
		socket after closerange: OSError 9
	`, "QUEUEPROC\n", map[string]string{"kqueue": "queue proc: PermissionError 1\n", "epoll": ""}[queue])
	checkLines(t, got, want)
	checkHostFile(t, hostfd, filepath.Join(out, "host"))
	if _, err := unix.FcntlInt(uintptr(pair[0]), unix.F_GETFD, 0); err != nil {
		t.Errorf("host socket: %v", err)
	}
}

// TestSandboxRecycledDescriptor checks that a number that the code closed
// stays refused when the host gets it next, through the functions that
// take a number and through the objects that hold one, and that a close
// while another thread uses a descriptor leaves its number to the code no
// longer, and the descriptor open until that use ends.
func TestSandboxRecycledDescriptor(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	hostDir := t.TempDir()
	mod, opened := sandboxHostModule(t, hostDir)
	got := runSandboxed(t, Sandbox{Write: []string{rw}, Net: []string{"192.0.2.1:9"}}, func(o *Options) {
		o.Modules = append(o.Modules, mod)
	}, map[string]string{"RW": rw, "OUT": out}, `
import host, socket, threading, time
fd = os.open(RW + '/r', os.O_RDWR | os.O_CREAT)
os.close(fd)
t('reused', host.reuse, fd)
t('read', os.read, fd, 100)
t('write', os.write, fd, b'x')
t('close', os.close, fd)
f = open(RW + '/f', 'w+b', buffering=0)
k = f.fileno()
os.close(k)
t('reused by file', host.reuse, k)
t('file write', f.write, b'x')
t('file read', f.read)
t('file seek', f.seek, 0)
t('file close', f.close)
s = socket.socket()
j = s.fileno()
os.close(j)
t('reused by socket', host.reuse, j)
t('socket setsockopt', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
t('socket send', s.send, b'x')
t('socket close', s.close)
g = open(RW + '/g', 'wb')
n = g.fileno()
del g
import gc; gc.collect()
t('finalized', os.fstat, n)
r, w = os.pipe()
got = []
def wait(th):
    begins.clear()
    th.start()
    begins.wait()
    while not host.waits(): time.sleep(0.002)
begins = threading.Event()
def begun(): host.begun(); begins.set()
th = threading.Thread(target=lambda: (begun(), got.append(os.read(r, 1))))
wait(th)
t('close while read', os.close, r)
t('closed for the code', os.fstat, r)
t('open while read', host.isopen, r)
os.write(w, b'z')
th.join()
t('read result', lambda: got)
t('closed after read', host.isopen, r)
a, b = socket.socketpair()
a.settimeout(3600)
m = a.fileno()
got = []
def recv():
    begun()
    try:
        got.append(a.recv(1))
    except OSError as e:
        got.append(e.errno)
th = threading.Thread(target=recv)
wait(th)
t('close while waiting', os.close, m)
t('open while waiting', host.isopen, m)
b.send(b'y')
th.join()
t('wait result', lambda: got)
t('closed after wait', host.isopen, m)
`)
	checkLines(t, got, `
		reused: ok True
		read: OSError 9
		write: OSError 9
		close: OSError 9
		reused by file: ok True
		file write: OSError 9
		file read: OSError 9
		file seek: OSError 9
		file close: OSError 9
		reused by socket: ok True
		socket setsockopt: OSError 9
		socket send: OSError 9
		socket close: OSError 9
		finalized: OSError 9
		close while read: ok None
		closed for the code: OSError 9
		open while read: ok True
		read result: ok [b'z']
		closed after read: ok False
		close while waiting: ok None
		open while waiting: ok True
		wait result: ok [9]
		closed after wait: ok False
	`)
	for fd, name := range opened() {
		checkHostFile(t, fd, name)
	}
}

// TestSandboxDescriptorsExec checks the descriptors of subprocesses: pipes
// work, pass_fds takes only the code's, and without close_fds a child
// inherits the code's inheritable descriptors but not the host's.
func TestSandboxDescriptorsExec(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	host := sandboxHostFile(t, out, "host")
	// A high number, inheritable, that a child would otherwise inherit.
	hostfd, err := unix.FcntlInt(host.Fd(), unix.F_DUPFD, 300)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(hostfd)
	got := runSandboxed(t, Sandbox{Write: []string{rw}, Exec: true}, nil,
		map[string]string{"RW": rw, "HOST_": strconv.Itoa(hostfd)}, `
import subprocess
HOST = int(HOST_)
t('echo', lambda: subprocess.run(['/bin/echo', 'hi'], capture_output=True).stdout)
t('cat', lambda: subprocess.run(['/bin/cat'], input=b'abc', capture_output=True).stdout)
FD = os.open(RW + '/p', os.O_RDWR | os.O_CREAT)
t('stdout fd', lambda: subprocess.run(['/bin/echo', 'x'], stdout=FD).returncode)
t('pass_fds own', lambda: subprocess.run(['/usr/bin/true'], pass_fds=[FD]).returncode)
t('pass_fds host', lambda: subprocess.run(['/usr/bin/true'], pass_fds=[HOST]))
t('stdin host', lambda: subprocess.run(['/usr/bin/true'], stdin=HOST))
os.set_inheritable(FD, True)
def listing():
    out = subprocess.run(['/bin/ls', '/dev/fd'], close_fds=False, capture_output=True).stdout.split()
    return str(FD).encode() in out, str(HOST).encode() in out
t('close_fds False', listing)
os.lseek(FD, 0, 0)
t('written', os.read, FD, 10)
`)
	checkLines(t, got, `
		echo: ok b'hi\n'
		cat: ok b'abc'
		stdout fd: ok 0
		pass_fds own: ok 0
		pass_fds host: OSError 9
		stdin host: OSError 9
		close_fds False: ok (True, False)
		written: ok b'x\n'
	`)
	checkHostFile(t, hostfd, filepath.Join(out, "host"))
}

// TestSandboxDescriptorsSpawn checks os.posix_spawn, the os.spawn functions
// and the pseudo-terminals with Exec: the program has the descriptors of the
// code and none of the host's, and a file action duplicates only the code's.
func TestSandboxDescriptorsSpawn(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	host := sandboxHostFile(t, out, "host")
	hostfd, err := unix.FcntlInt(host.Fd(), unix.F_DUPFD, 300)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(hostfd)
	got := runSandboxed(t, Sandbox{Write: []string{rw}, Exec: true}, nil,
		map[string]string{"RW": rw, "HOST_": strconv.Itoa(hostfd)}, `
HOST = int(HOST_)
OPEN, CLOSE, DUP2 = os.POSIX_SPAWN_OPEN, os.POSIX_SPAWN_CLOSE, os.POSIX_SPAWN_DUP2
FD = os.open(RW + '/p', os.O_RDWR | os.O_CREAT)
KEPT = os.dup(FD)
os.set_inheritable(KEPT, True)
def spawn(args, actions=[], **kw):
    pid = os.posix_spawn(args[0], args, {}, file_actions=actions, **kw)
    return os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
t('own', spawn, ['/bin/echo', 'x'], [(DUP2, FD, 1)])
t('host', spawn, ['/bin/echo', 'x'], [(DUP2, HOST, 1)])
t('host through own', spawn, ['/bin/echo', 'x'], [(DUP2, FD, HOST), (DUP2, HOST, 1)])
t('open', spawn, ['/bin/echo', 'x'], [(OPEN, 77, RW + '/p', os.O_WRONLY | os.O_APPEND, 0), (DUP2, 77, 1)])
t('written', lambda: (os.lseek(FD, 0, 0), os.read(FD, 20))[1])
def listing(run):
    with open(RW + '/list', 'w') as f:
        pass
    run()
    with open(RW + '/list') as f:
        out = f.read().split()
    return str(FD) in out, str(KEPT) in out, str(HOST) in out
t('posix_spawn', listing, lambda: spawn(['/bin/ls', '/dev/fd'], [(OPEN, 1, RW + '/list', os.O_WRONLY, 0)]))
t('spawnv', listing, lambda: os.spawnv(os.P_WAIT, '/bin/sh', ['sh', '-c', 'ls /dev/fd > "$0"', RW + '/list']))
def pty():
    master = os.posix_openpt(os.O_RDWR | os.O_NOCTTY)
    os.grantpt(master)
    os.unlockpt(master)
    return os.ptsname(master).startswith('/dev/')
t('pty', pty)
t('setsid', spawn, ['/usr/bin/true'], setsid=True)
`)
	checkLines(t, got, `
		own: ok 0
		host: OSError 9
		host through own: ok 0
		open: ok 0
		written: ok b'x\nx\nx\n'
		posix_spawn: ok (False, True, False)
		spawnv: ok (False, True, False)
		pty: ok True
		setsid: ok 0
	`)
	checkHostFile(t, hostfd, filepath.Join(out, "host"))
}

// TestSandboxGrantedDescriptors checks the standard streams that are
// descriptors and Sandbox.FDs: the code uses them, its close only ends its
// use, and it cannot dup2 over them.
func TestSandboxGrantedDescriptors(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	stdout, err := os.Create(filepath.Join(out, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	wfd := int(w.Fd())
	lib := testLib(t)
	interp, err := New(Options{
		Stdin:  strings.NewReader(""),
		Stdout: stdout,
		Stderr: io.Discard,
		Path:   []string{lib},
		Sandbox: &Sandbox{
			Read:  []string{lib},
			Write: []string{rw},
			FDs:   []int{wfd},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	code := `
import os, sys
W = ` + strconv.Itoa(wfd) + `
SO = sys.stdout.fileno()
R = os.open(` + pyStr(rw+"/results") + `, os.O_WRONLY | os.O_CREAT | os.O_TRUNC)
FD = os.open(` + pyStr(rw+"/x") + `, os.O_RDWR | os.O_CREAT)
def t(label, f, *args):
    try:
        r = 'ok ' + repr(f(*args))
    except OSError as e:
        r = type(e).__name__ + ' ' + str(e.errno)
    os.write(R, (label + ': ' + r + '\n').encode())
print('printed')
sys.stdout.flush()
t('write stdout', os.write, SO, b'written\n')
t('write granted', os.write, W, b'granted\n')
t('dup2 over granted', os.dup2, FD, W)
t('dup2 over stdout', os.dup2, FD, SO)
t('dup granted', lambda: os.close(os.dup(W)))
t('close stdout', os.close, SO)
t('write closed stdout', os.write, SO, b'x')
t('close granted', os.close, W)
t('write closed granted', os.write, W, b'x')
`
	execErr := interp.Exec(t.Context(), code)
	if cerr := interp.Close(); cerr != nil && execErr == nil {
		execErr = cerr
	}
	if execErr != nil {
		t.Fatal(execErr)
	}
	// The code closed W: the host's descriptor is still open.
	if _, err := w.Write([]byte("host\n")); err != nil {
		t.Errorf("the host's pipe after the code closed it: %v", err)
	}
	w.Close()
	if data, _ := io.ReadAll(r); string(data) != "granted\nhost\n" {
		t.Errorf("the pipe holds %q", data)
	}
	results, err := os.ReadFile(filepath.Join(rw, "results"))
	if err != nil {
		t.Fatal(err)
	}
	checkLines(t, string(results), `
		write stdout: ok 8
		write granted: ok 8
		dup2 over granted: PermissionError 1
		dup2 over stdout: PermissionError 1
		dup granted: ok None
		close stdout: ok None
		write closed stdout: OSError 9
		close granted: ok None
		write closed granted: OSError 9
	`)
	if _, err := stdout.WriteString("host\n"); err != nil {
		t.Errorf("the host's stdout after the code closed it: %v", err)
	}
	if text, _ := os.ReadFile(stdout.Name()); string(text) != "printed\nwritten\nhost\n" {
		t.Errorf("stdout holds %q", text)
	}
	if _, err := New(Options{Sandbox: &Sandbox{FDs: []int{1 << 20}}}); err == nil {
		t.Error("New with a descriptor that is not open: no error")
	}
}
