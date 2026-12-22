//go:build darwin || linux

package vm

import "testing"

// TestAllowThreads calls functions that release the GIL around a system call
// (Py_BEGIN_ALLOW_THREADS) while another thread waits for the GIL. The switch
// interval is long, so that the thread runs only when the function releases it.
func TestAllowThreads(t *testing.T) {
	checkSameAsCPython(t, `
import _thread, fcntl, grp, io, os, pwd, select, ssl, sys, tempfile, termios, time
sys.setswitchinterval(1000)

def releases(f):
    gate = _thread.allocate_lock()
    gate.acquire()
    done = []
    def run():
        gate.acquire()
        done.append(1)
    _thread.start_new_thread(run, ())
    time.sleep(0.001)
    gate.release()
    end = time.monotonic() + 30
    while not done and time.monotonic() < end:
        try:
            f()
        except (OSError, termios.error):
            pass
    return bool(done)

with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'f')
    with open(path, 'wb') as f:
        f.write(b'x' * 100000)
    f = io.FileIO(path, 'r+')
    fd = f.fileno()
    m, s = os.openpty()
    attrs = termios.tcgetattr(s)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    for name, g in [
        ('FileIO of a descriptor', lambda: io.FileIO(fd, closefd=False)),
        ('FileIO of no file', lambda: io.FileIO(path + 'x')),
        ('tell', f.tell),
        ('seek', lambda: f.seek(0)),
        ('truncate', lambda: f.truncate(100000)),
        ('isatty', f.isatty),
        ('os.fchown', lambda: os.fchown(fd, -1, -1)),
        ('fcntl', lambda: fcntl.fcntl(fd, fcntl.F_GETFL)),
        ('ioctl', lambda: fcntl.ioctl(s, termios.FIONREAD, b'1234')),
        ('flock', lambda: fcntl.flock(fd, fcntl.LOCK_UN)),
        ('lockf', lambda: fcntl.lockf(fd, fcntl.LOCK_UN)),
        ('getpwuid', lambda: pwd.getpwuid(0)),
        ('getpwnam', lambda: pwd.getpwnam('root')),
        ('getgrgid', lambda: grp.getgrgid(0)),
        ('getgrnam', lambda: grp.getgrnam('daemon')),
        ('tcgetattr', lambda: termios.tcgetattr(s)),
        ('tcsetattr', lambda: termios.tcsetattr(s, termios.TCSANOW, attrs)),
        ('tcsendbreak', lambda: termios.tcsendbreak(s, 0)),
        ('tcdrain', lambda: termios.tcdrain(s)),
        ('tcflush', lambda: termios.tcflush(s, termios.TCIFLUSH)),
        ('tcflow', lambda: termios.tcflow(s, termios.TCOON)),
        ('tcgetwinsize', lambda: termios.tcgetwinsize(s)),
        ('tcsetwinsize', lambda: termios.tcsetwinsize(s, (1, 2))),
        ('load_verify_locations', lambda: ctx.load_verify_locations(path)),
        ('load_cert_chain', lambda: ctx.load_cert_chain(path)),
        ('set_default_verify_paths', ctx.set_default_verify_paths),
    ]:
        print(name, releases(g))
`)
}

// TestAllowThreadsBlocked has another thread do what a call waits for: the
// close of a terminal whose output was not read (which darwin gives up after a
// time, and drops the output), and the open and the read of a FIFO.
func TestAllowThreadsBlocked(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, ssl, subprocess, tempfile, termios, threading, time

def later(f):
    def run():
        time.sleep(0.05)
        f()
    t = threading.Thread(target=run)
    t.start()
    return t

m, s = os.openpty()
attrs = termios.tcgetattr(s)
attrs[1] &= ~termios.OPOST
termios.tcsetattr(s, termios.TCSANOW, attrs)
f = io.FileIO(s, 'w')
f.write(b'x' * 100)
got = []
t = later(lambda: got.append(os.read(m, 1000)))
f.close()
t.join()
print(got)
os.close(m)

with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'f')
    subprocess.check_call(['mkfifo', path])
    def write():
        fd = os.open(path, os.O_WRONLY)
        os.write(fd, b'text\n')
        os.close(fd)
    t = later(write)
    with open(path, 'rb') as f:
        print(f.read())
    t.join()
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    for load in ctx.load_verify_locations, ctx.load_cert_chain:
        t = later(write)
        try:
            load(path)
        except ssl.SSLError as e:
            print(e.reason)
        t.join()
`)
}

// TestAllowThreadsFopen opens FIFOs whose other end another thread opens with
// the functions of ssl that use Py_fopen.
func TestAllowThreadsFopen(t *testing.T) {
	checkSameAsCPython(t, `
import os, ssl, subprocess, tempfile, threading, time

def later(f):
    def run():
        time.sleep(0.05)
        f()
    t = threading.Thread(target=run)
    t.start()
    return t

with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'f')
    subprocess.check_call(['mkfifo', path])
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    def write():
        fd = os.open(path, os.O_WRONLY)
        time.sleep(0.05)
        os.write(fd, b'text\n')
        os.close(fd)
    t = later(write)
    try:
        ctx.load_dh_params(path)
    except ssl.SSLError as e:
        print(e.reason)
    t.join()
    got = []
    def read():
        with open(path, 'rb') as f:
            got.append(f.read())
    t = later(read)
    ctx.keylog_filename = path
    print(ctx.keylog_filename == path)
    ctx.keylog_filename = None
    t.join()
    print(got)
`)
}
