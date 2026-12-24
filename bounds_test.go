package orochi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// The tests of the bounds of a Run: whatever its Python code does, a Run
// returns soon after its context is done or its step budget has run out,
// also when the code replaced what formats the traceback of its error, or
// holds a lock that the Run needs.

const (
	// boundsWatchdog is when a test calls a Run hung: far more than the
	// bound, the grace and the allowance of the epilogue, on a busy machine.
	boundsWatchdog = 60 * time.Second
	boundsGrace    = 200 * time.Millisecond
)

// boundsForm is a program that tries to keep a Run from returning. setup
// runs first, without bounds, so that the time of its imports does not
// count; src is the Run that is bounded, by a deadline or by steps.
type boundsForm struct {
	name, setup, src string
	steps            int64 // MaxSteps, without a deadline, when it is not 0
	// raises is the type of the exception that src raises before the Run is
	// interrupted: the context is done only during the formatting.
	raises string
	// waits says that src waits in a call, which the cancellation does not
	// wake on Windows.
	waits bool
}

const boundsPrelude = `
import sys, threading, time, traceback, linecache, builtins, itertools, gc, weakref, os
def spin(*a, **k):
    while True:
        pass
def swallow(*a, **k):
    while True:
        try:
            while True:
                pass
        except BaseException:
            pass
class Spin:
    def __getattr__(self, name):
        spin()
class SpinStr:
    def __str__(self):
        spin()
    __repr__ = __str__
class E(Exception):
    pass
go = threading.Event()
`

// connectWaits makes c, a socket, and addr, an address to which a connect
// waits. The tests here run at the same time and share the ports of the
// machine with its other programs, so none of them connects over TCP in a
// loop without a bound.
const connectWaits = `
import socket, struct
if sys.platform == 'darwin':
    # An address of the loopback network that no interface has.
    addr = ('127.0.0.2', 9)
else:
    # A server whose queue is full answers no more connections.
    l = socket.create_server(('127.0.0.1', 0), backlog=1); addr = l.getsockname(); cs = []
    for i in range(30):
        c = socket.socket(); c.setblocking(False); c.connect_ex(addr); cs.append(c)
    time.sleep(0.2)
c = socket.socket()
`

var boundsForms = []boundsForm{
	{name: "format_exception", setup: "traceback.format_exception = spin", src: "while True: pass"},
	{name: "format_exception_swallow", setup: "traceback.format_exception = swallow", src: "while True: pass"},
	{name: "format_exception_sleep", setup: "traceback.format_exception = lambda e: time.sleep(1e6)", src: "while True: pass", waits: true},
	{name: "format_exception_lock", setup: "l = threading.Lock(); l.acquire(); traceback.format_exception = lambda e: l.acquire()", src: "while True: pass", waits: true},
	{name: "format_exception_generator", setup: "traceback.format_exception = lambda e: iter(str, 1)", src: "while True: pass"},
	{name: "format_exception_repeat", setup: "traceback.format_exception = lambda e: itertools.cycle(['', ''])", src: "while True: pass"},
	{name: "error_format_exception", setup: "traceback.format_exception = spin", src: "raise E('x')", raises: "E"},
	{name: "module", setup: "sys.modules['traceback'] = Spin()", src: "while True: pass"},
	{name: "import", setup: "del sys.modules['traceback']; builtins.__import__ = spin", src: "while True: pass"},
	{name: "meta_path", setup: "class F:\n    find_spec = staticmethod(spin)\nsys.meta_path.insert(0, F); del sys.modules['traceback']", src: "while True: pass"},
	{name: "linecache", setup: "linecache.getlines = linecache.getline = linecache.checkcache = linecache.lazycache = spin", src: "while True: pass"},
	{name: "str", setup: "class S(Exception):\n    n = 0\n    def __str__(self):\n        S.n += 1\n        return 'ok' if S.n == 1 else spin()", src: "raise S", raises: "S"},
	{name: "notes", setup: "", src: "e = E('x'); e.__notes__ = [SpinStr()]\nraise e", raises: "E"},
	{name: "notes_property", setup: "class N(Exception):\n    __notes__ = property(spin)", src: "raise N('x')", raises: "N"},
	{name: "cause", setup: "class S(Exception):\n    __str__ = spin", src: "raise E('x') from S()", raises: "E"},
	{name: "context", setup: "class S(Exception):\n    __str__ = spin", src: "try:\n    raise S\nexcept S:\n    raise E('x')", raises: "E"},
	{name: "class_property", setup: "class C(Exception):\n    __class__ = property(spin)", src: "raise C('x')", raises: "C"},
	{name: "exit_code", setup: "class X(SystemExit):\n    code = property(spin)", src: "raise X()", raises: "X"},
	{name: "exit_str", setup: "", src: "raise SystemExit(SpinStr())"},
	{name: "module_name", setup: "class M(type):\n    __module__ = property(spin)\nclass X(Exception, metaclass=M): pass", src: "raise X()", raises: "X"},
	{name: "threads", setup: "traceback.format_exception = spin\nfor i in range(8): threading.Thread(target=spin, daemon=True).start()", src: "while True: pass"},
	{name: "unraisablehook", setup: "sys.unraisablehook = spin\nclass D:\n    def __del__(self): raise E", src: "while True:\n    D(); gc.collect()"},
	{name: "steps_format_exception", setup: "traceback.format_exception = spin", src: "while True: pass", steps: 100000},
	{name: "steps_error_format_exception", setup: "traceback.format_exception = spin", src: "raise E('x')", steps: 100000, raises: "E"},
	{name: "steps_swallow", setup: "traceback.format_exception = swallow", src: "while True: pass", steps: 100000},
	{name: "steps_generator", setup: "traceback.format_exception = lambda e: iter(str, 1)", src: "while True: pass", steps: 100000},
	{name: "steps_sleep", setup: "traceback.format_exception = lambda e: time.sleep(1e6)", src: "while True: pass", steps: 100000, waits: true},
	{name: "del", setup: "class D:\n    def __del__(self): spin()", src: "while True:\n    D(); gc.collect()"},
	{name: "weakref_callback", setup: "class D: pass\nkeep = []", src: "while True:\n    d = D(); keep.append(weakref.ref(d, spin)); del d; gc.collect()"},
	{name: "stdout", setup: "class W:\n    write = spin\n    flush = spin\nsys.stdout = W()", src: "print('x')"},
	{name: "showwarning", setup: "import warnings\nwarnings.showwarning = spin\nwarnings.simplefilter('always')", src: "warnings.warn('x')"},
	{name: "import_lock", setup: "import _imp\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(1e6)\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "import colorsys", waits: true},
	{name: "import_lock_traceback", setup: "import _imp\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(1e6)\ndel sys.modules['traceback']\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "while True: pass", waits: true},
	{name: "warnings_lock", setup: "import _warnings\ndef hold():\n    _warnings._acquire_lock(); go.set(); time.sleep(1e6)\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "import warnings; warnings.warn('x')", waits: true},
	{name: "module_lock", setup: "import importlib._bootstrap as b\nclass F:\n    @staticmethod\n    def find_spec(name, *a):\n        if name == 'colorsys':\n            go.set(); time.sleep(1e6)\nsys.meta_path.insert(0, F)\nthreading.Thread(target=lambda: __import__('colorsys'), daemon=True).start(); go.wait()", src: "import colorsys", waits: true},
	{name: "rlock_restore", setup: "c = threading.Condition()\ndef hold():\n    c.acquire(); go.set(); time.sleep(1e6)", src: "c.acquire()\nthreading.Thread(target=hold, daemon=True).start()\nc.wait(0.05)", waits: true},
	{name: "buffered_lock", setup: "import io\nclass R(io.RawIOBase):\n    def readable(self): return True\n    def readinto(self, b):\n        go.set(); time.sleep(1e6)\nf = io.BufferedReader(R())\nthreading.Thread(target=f.read, daemon=True).start(); go.wait()", src: "f.read()", waits: true},
	{name: "switch_interval", setup: "", src: "sys.setswitchinterval(1e6)\nthreading.Thread(target=spin, daemon=True).start()\ntime.sleep(0.05)\nwhile True: pass", waits: true},
	{name: "semlock", setup: "import _multiprocessing\ns = _multiprocessing.SemLock(1, 0, 1, '/orochi_bounds_%d' % os.getpid(), True)\n", src: "s.acquire()", waits: true},
	{name: "subinterpreter", setup: "import concurrent.interpreters as I\ni = I.create()", src: "i.exec('while True: pass')"},
	{name: "subinterpreter_close", setup: "import concurrent.interpreters as I\ni = I.create()\ni.exec('import atexit\\ndef spin():\\n    while True: pass\\natexit.register(spin)')", src: "i.close()"},
	{name: "subinterpreter_threads", setup: "import concurrent.interpreters as I\ni = I.create()\ni.exec('import threading\\ndef spin():\\n    while True: pass\\nthreading.Thread(target=spin, daemon=False).start()')", src: "i.close()"},
	{name: "queue_get", setup: "import concurrent.interpreters as I\nq = I.create_queue()", src: "q.get()", waits: true},
	{name: "gen_close", setup: "def g():\n    try:\n        yield\n    finally:\n        swallow()", src: "x = g(); next(x); x.close()"},
	{name: "sqlite", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.create_function('f', 0, spin)\ncon.execute('select f()').fetchall()"},
	{name: "sqlite_busy", setup: "import sqlite3\np = os.path.join(tmp, 'db')\na = sqlite3.connect(p, isolation_level=None, check_same_thread=False); a.execute('create table t(x)'); a.execute('begin exclusive')", src: "b = sqlite3.connect(p, timeout=1e6)\nb.execute('insert into t values (1)')", waits: true},
	{name: "sigwait", setup: "import signal", src: "signal.sigwait([signal.SIGUSR1])", waits: true},
	{name: "pause", setup: "import signal", src: "signal.pause()", waits: true},
	{name: "sqlite_loop", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.execute('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c').fetchall()"},
	{name: "flock", setup: "import fcntl\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n); fcntl.flock(a, fcntl.LOCK_EX)", src: "fcntl.flock(b, fcntl.LOCK_EX)", waits: true},
	{name: "lockf", setup: "import fcntl, struct\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n, 'r+')\nlk = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 0, 0)\nfcntl.fcntl(a, fcntl.F_OFD_SETLK, lk)", src: "fcntl.lockf(b, fcntl.LOCK_EX)", waits: true},
	{name: "fcntl_setlkw", setup: "import fcntl, struct\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n, 'r+')\nlk = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 0, 0)\nfcntl.fcntl(a, fcntl.F_OFD_SETLK, lk)", src: "fcntl.fcntl(b, fcntl.F_OFD_SETLKW, lk)", waits: true},
	{name: "fifo", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "os.open(p, os.O_RDONLY)", waits: true},
	{name: "fifo_open", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "open(p)", waits: true},
	{name: "fifo_unlinked", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)\ndef drop():\n    time.sleep(0.05); os.unlink(p)\nthreading.Thread(target=drop).start()", src: "os.open(p, os.O_RDONLY)", waits: true},
	{name: "sort", setup: "class L:\n    def __lt__(self, o): return swallow()", src: "sorted([L(), L()])"},
	{name: "asyncgen", setup: "import asyncio\nasync def main():\n    while True:\n        try:\n            await asyncio.sleep(1e6)\n        except BaseException: pass", src: "asyncio.run(main())", waits: true},
	{name: "pool", setup: "import concurrent.futures as cf\nex = cf.ThreadPoolExecutor(1)", src: "ex.submit(spin).result()", waits: true},
	{name: "pool_with", setup: "import concurrent.futures as cf", src: "with cf.ThreadPoolExecutor(1) as ex: ex.submit(spin)", waits: true},
	{name: "exec_deep", setup: "", src: "def f():\n    try:\n        f()\n    finally:\n        f()\nf()"},
	{name: "handlers", setup: "", src: "def f():\n    try:\n        f()\n    except BaseException:\n        f()\nf()"},
	{name: "genloop", setup: "def g():\n    while True:\n        try:\n            yield 1\n        except BaseException: pass", src: "x = g(); next(x)\nwhile True:\n    try: x.throw(ValueError)\n    except BaseException: pass"},
	{name: "sqlite_script", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.executescript('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c')"},
	{name: "late_readall", setup: "r, w = os.pipe(); f = open(r, 'rb'); os.write(w, b'x' * 10)", src: "try:\n    while True: pass\nexcept BaseException:\n    try:\n        while True: pass\n    except BaseException:\n        f.read()", waits: true},
	{name: "late_recv", setup: "import socket\na, b = socket.socketpair(); f = b.makefile('rb'); a.send(b'x' * 10)", src: "try:\n    while True: pass\nexcept BaseException:\n    try:\n        while True: pass\n    except BaseException:\n        f.read()", waits: true},
	{name: "pipe_write", setup: "r, w = os.pipe()", src: "os.write(w, bytes(1 << 22))", waits: true},
	{name: "pipe_write_file", setup: "r, w = os.pipe(); f = open(w, 'wb', 0)", src: "f.write(bytes(1 << 22))", waits: true},
	{name: "pipe_read_shared", setup: "r, w = os.pipe()\ndef take():\n    while True: os.read(r, 1)\nfor i in range(4): threading.Thread(target=take, daemon=True).start()", src: "while True:\n    os.write(w, b'x'); os.read(r, 1)", waits: true},
	{name: "pipe_write_shared", setup: "r, w = os.pipe()\ndef put():\n    while True: os.write(w, bytes(512))\nfor i in range(4): threading.Thread(target=put, daemon=True).start()", src: "while True:\n    os.read(r, 512); os.write(w, bytes(512))", waits: true},
	{name: "system", setup: "", src: "os.system('exec sleep 1000')", waits: true},
	{name: "system_second", setup: "threading.Thread(target=os.system, args=('exec sleep 5',), daemon=True).start(); time.sleep(0.1)", src: "os.system('exec sleep 1000')", waits: true},
	{name: "wait_shared", setup: "import subprocess\np = subprocess.Popen(['sleep', '1000'], process_group=0)\ndef reap():\n    while True: os.waitpid(-p.pid, 0)\nfor i in range(4): threading.Thread(target=reap, daemon=True).start()", src: "try:\n    while True:\n        c = subprocess.Popen(['true'], process_group=p.pid)\n        os.waitpid(-p.pid, 0)\nfinally:\n    p.kill()", waits: true},
	{name: "connect", setup: connectWaits, src: "c.connect(addr)", waits: true},
	{name: "connect_sndtimeo", setup: connectWaits, src: "c.setsockopt(socket.SOL_SOCKET, socket.SO_SNDTIMEO, struct.pack('ll', 10**6, 0))\nc.connect(addr)", waits: true},
	{name: "connect_made_blocking", setup: connectWaits, src: "c.settimeout(1e6); d = c.dup(); d.setblocking(True)\nc.connect(addr)", waits: true},
	{name: "connect_unix", setup: "import socket\nl = socket.socket(socket.AF_UNIX); cs = []\nif sys.platform == 'linux':\n    l.bind(os.path.join(tmp, 's')); l.listen(0)", src: "while sys.platform == 'linux':\n    c = socket.socket(socket.AF_UNIX); cs.append(c); c.connect(l.getsockname())\ntime.sleep(1e6)", waits: true},
	{name: "accept_shared", setup: "import socket\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\ndef take():\n    while True: l.accept()[0].close()\nfor i in range(4): threading.Thread(target=take, daemon=True).start()", src: "for i in range(100):\n    with socket.socket() as c: c.connect(l.getsockname())\n    l.accept()[0].close()\ntime.sleep(1e6)", waits: true},
	{name: "recv_waitall", setup: "import socket\na, b = socket.socketpair(); a.send(b'x')", src: "b.recv(10, socket.MSG_WAITALL)", waits: true},
	{name: "recv_waitall_peek", setup: "import socket\na, b = socket.socketpair(); a.send(b'x')", src: "b.recv(10, socket.MSG_WAITALL | socket.MSG_PEEK); time.sleep(1e6)", waits: true},
	{name: "recv_waitall_replaced", setup: "import socket\na, b = socket.socketpair(); a.send(b'x'); r, w = os.pipe()\ndef drop():\n    time.sleep(0.05); os.dup2(r, b.fileno())\nthreading.Thread(target=drop).start()", src: "try: b.recv(10, socket.MSG_WAITALL)\nexcept OSError: time.sleep(1e6)", waits: true},
	{name: "sendall", setup: "import socket\na, b = socket.socketpair()", src: "a.sendall(bytes(1 << 24))", waits: true},
	{name: "send_oob", setup: "import socket, errno\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\na = socket.create_connection(l.getsockname()); b = l.accept()[0]\n", src: "while True:\n    try: a.send(bytes(1 << 26), socket.MSG_OOB)\n    except OSError as e: assert e.errno == errno.ENOBUFS", waits: true},
	{name: "send_dontwait", setup: "import socket\na, b = socket.socketpair()", src: "while True:\n    try: a.send(bytes(1 << 22), socket.MSG_DONTWAIT)\n    except BlockingIOError: pass", waits: true},
	{name: "sendmsg_fds", setup: "import socket, array\na, b = socket.socketpair()", src: "while True: a.sendmsg([bytes(1 << 22)], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array('i', [a.fileno()]))])", waits: true},
	{name: "send_shared", setup: "import socket\na, b = socket.socketpair()\ndef put():\n    while True: a.send(bytes(2048))\nfor i in range(4): threading.Thread(target=put, daemon=True).start()", src: "while True:\n    b.recv(2048); a.send(bytes(2048))", waits: true},
	{name: "send_made_blocking", setup: "import socket\na, b = socket.socketpair(); c = a.dup()\na.settimeout(1e6); c.setblocking(True)", src: "a.sendall(bytes(1 << 24))", waits: true},
	{name: "close_linger", setup: "import struct\nimport socket\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\na = socket.create_connection(l.getsockname()); b = l.accept()[0]\na.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 300))\na.setblocking(False)\ntry:\n    while True: a.send(bytes(65536))\nexcept BlockingIOError: pass\na.setblocking(True)\n", src: "a.close()\ntime.sleep(1e6)", waits: true},
	{name: "close_linger_fd", setup: "import struct\nimport socket\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\na = socket.create_connection(l.getsockname()); b = l.accept()[0]\na.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 300))\na.setblocking(False)\ntry:\n    while True: a.send(bytes(65536))\nexcept BlockingIOError: pass\na.setblocking(True)\n", src: "os.close(a.detach())\ntime.sleep(1e6)", waits: true},
	{name: "dup2_linger", setup: "import struct\nimport socket\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\na = socket.create_connection(l.getsockname()); b = l.accept()[0]\na.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 300))\na.setblocking(False)\ntry:\n    while True: a.send(bytes(65536))\nexcept BlockingIOError: pass\na.setblocking(True)\n", src: "os.dup2(b.fileno(), a.detach())\ntime.sleep(1e6)", waits: true},
	{name: "tcdrain", setup: "import termios\nm, s = os.openpty(); os.write(s, b'x' * 100)", src: "termios.tcdrain(s)\ntime.sleep(1e6)", waits: true},
	{name: "tcsetattr_drain", setup: "import termios\nm, s = os.openpty(); at = termios.tcgetattr(s); os.write(s, b'x' * 100)", src: "termios.tcsetattr(s, termios.TCSADRAIN, at)\ntime.sleep(1e6)", waits: true},
	{name: "select_high_fds", setup: "import select, socket\na, b = socket.socketpair(); fs = [os.dup(a.fileno()) for i in range(1100)]", src: "try: select.select([b], [], [])\nfinally:\n    for f in fs: os.close(f)", waits: true},
	{name: "pbkdf2", setup: "import hashlib", src: "hashlib.pbkdf2_hmac('sha512', b'', b'', 2**31 - 1, 1 << 20)"},
	{name: "scrypt", setup: "import hashlib", src: "hashlib.scrypt(b'', salt=b'', n=1 << 14, r=8, p=1 << 20, maxmem=2**31 - 1)"},
	{name: "ssl_handshake", setup: "import ssl, socket\na, b = socket.socketpair(); cc = ssl.create_default_context(); cc.check_hostname = False", src: "cc.wrap_socket(a)", waits: true},
	{name: "ssl_read", setup: "import ssl, socket\na, b = socket.socketpair()\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\ncc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); cc.check_hostname = False\nsrv = []\nt = threading.Thread(target=lambda: srv.append(sc.wrap_socket(b, server_side=True))); t.start()\nc = cc.wrap_socket(a); t.join()\n", src: "c.read()", waits: true},
	{name: "ssl_read_shared", setup: "import ssl, socket\na, b = socket.socketpair()\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\ncc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); cc.check_hostname = False\nsrv = []\nt = threading.Thread(target=lambda: srv.append(sc.wrap_socket(b, server_side=True))); t.start()\nc = cc.wrap_socket(a); t.join()\nthreading.Thread(target=c.read, daemon=True).start(); time.sleep(0.1)", src: "c.read()", waits: true},
	{name: "ssl_write", setup: "import ssl, socket\na, b = socket.socketpair()\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\ncc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); cc.check_hostname = False\nsrv = []\nt = threading.Thread(target=lambda: srv.append(sc.wrap_socket(b, server_side=True))); t.start()\nc = cc.wrap_socket(a); t.join()\n", src: "c.sendall(bytes(1 << 24))", waits: true},
	{name: "ssl_write_shared", setup: "import ssl, socket\na, b = socket.socketpair()\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\ncc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); cc.check_hostname = False\nsrv = []\nt = threading.Thread(target=lambda: srv.append(sc.wrap_socket(b, server_side=True))); t.start()\nc = cc.wrap_socket(a); t.join()\nthreading.Thread(target=c.sendall, args=(bytes(1 << 24),), daemon=True).start(); time.sleep(0.1)", src: "c.sendall(b'x')", waits: true},
	{name: "ioctl_drain", setup: "import fcntl\nm, s = os.openpty(); os.write(s, b'x')\nDRAIN, GETA, SETAW, size = (0x2000745e, 0x40487413, 0x80487415, 72) if sys.platform == 'darwin' else (0x5409, 0x5401, 0x5403, 60)\n", src: "fcntl.ioctl(s, DRAIN, 1); time.sleep(1e6)", waits: true},
	{name: "ioctl_drain_bytes", setup: "import fcntl\nm, s = os.openpty(); os.write(s, b'x')\nDRAIN, GETA, SETAW, size = (0x2000745e, 0x40487413, 0x80487415, 72) if sys.platform == 'darwin' else (0x5409, 0x5401, 0x5403, 60)\nat = fcntl.ioctl(s, GETA, bytes(size))", src: "fcntl.ioctl(s, SETAW, at); time.sleep(1e6)", waits: true},
	{name: "ioctl_drain_buffer", setup: "import fcntl\nm, s = os.openpty(); os.write(s, b'x')\nDRAIN, GETA, SETAW, size = (0x2000745e, 0x40487413, 0x80487415, 72) if sys.platform == 'darwin' else (0x5409, 0x5401, 0x5403, 60)\nat = bytearray(fcntl.ioctl(s, GETA, bytes(size)))", src: "fcntl.ioctl(s, SETAW, at); time.sleep(1e6)", waits: true},
	{name: "faulthandler", setup: "import faulthandler\ndef fill(w):\n    os.set_blocking(w, False)\n    for n in 65536, 1:\n        try:\n            while True: os.write(w, bytes(n))\n        except BlockingIOError: pass\n    os.set_blocking(w, True)\nr, w = os.pipe(); fill(w)", src: "faulthandler.dump_traceback(w); time.sleep(1e6)", waits: true},
	{name: "faulthandler_later", setup: "import faulthandler\ndef fill(w):\n    os.set_blocking(w, False)\n    for n in 65536, 1:\n        try:\n            while True: os.write(w, bytes(n))\n        except BlockingIOError: pass\n    os.set_blocking(w, True)\nr, w = os.pipe(); fill(w)", src: "faulthandler.dump_traceback_later(0.01, file=w); time.sleep(0.05); faulthandler.cancel_dump_traceback_later(); time.sleep(1e6)", waits: true},
	{name: "faulthandler_later_close", setup: "import faulthandler\ndef fill(w):\n    os.set_blocking(w, False)\n    for n in 65536, 1:\n        try:\n            while True: os.write(w, bytes(n))\n        except BlockingIOError: pass\n    os.set_blocking(w, True)\nr, w = os.pipe(); fill(w)", src: "faulthandler.dump_traceback_later(0.01, file=w); time.sleep(1e6)", waits: true},
	{name: "tzset", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "os.environ['TZ'] = ':' + p; time.tzset(); time.sleep(1e6)", waits: true},
	{name: "traceback_fifo", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "exec(compile('while True: pass', p, 'exec'))", waits: true},
	{name: "traceback_fifo_native", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)\ndel sys.modules['traceback']; sys.modules['traceback'] = None", src: "exec(compile('while True: pass', p, 'exec'))", waits: true},
	{name: "syntax_error_fifo", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "while True:\n    try: compile('x = (\\n', p, 'exec')\n    except SyntaxError: pass", waits: true},
	{name: "sqlite_backup", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); c = open_db(':memory:'); a.execute('begin exclusive')", src: "b.backup(c)", waits: true},
	{name: "sqlite_backup_target", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); c = open_db(':memory:'); a.execute('begin exclusive')", src: "c.backup(b)", waits: true},
	{name: "sqlite_serialize", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); a.execute('begin exclusive')", src: "b.serialize()", waits: true},
	{name: "sqlite_blob_open", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); a.execute('begin exclusive')", src: "b.blobopen('t', 'x', 1)", waits: true},
	{name: "sqlite_blob_close", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); u = b.blobopen('t', 'x', 1); u.write(b'1'); a.execute('begin'); a.execute('select * from t').fetchall()", src: "u.close(); time.sleep(1e6)", waits: true},
	{name: "sqlite_blob_collect", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nimport gc\nb = open_db(p, timeout=1e6); u = b.blobopen('t', 'x', 1); u.write(b'1'); a.execute('begin'); a.execute('select * from t').fetchall()", src: "del u; gc.collect(); b.close()\nwhile True: gc.collect(); time.sleep(0.01)", waits: true},
	{name: "sqlite_reset", setup: "import sqlite3\np = os.path.join(tmp, 'db')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=1e6); u = b.execute('insert into t values (1), (2) returning x'); next(u); a.execute('begin'); a.execute('select * from t').fetchall()", src: "u.close(); time.sleep(1e6)", waits: true},
	{name: "sqlite_fifo", setup: "import sqlite3\np = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "try: sqlite3.connect('file:' + p + '?mode=ro', uri=True).execute('select 1')\nexcept sqlite3.Error: pass\ntime.sleep(1e6)", waits: true},
	{name: "ssl_keylog", setup: "import ssl\np = os.path.join(tmp, 'f'); os.mkfifo(p)\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)", src: "c.keylog_filename = p", waits: true},
	{name: "ssl_keylog_full", setup: "import ssl, socket\np = os.path.join(tmp, 'f'); os.mkfifo(p)\ndef fill(w):\n    os.set_blocking(w, False)\n    for n in 65536, 1:\n        try:\n            while True: os.write(w, bytes(n))\n        except BlockingIOError: pass\n    os.set_blocking(w, True)\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\nc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); c.check_hostname = False\nr = os.open(p, os.O_RDONLY | os.O_NONBLOCK); c.keylog_filename = p; fill(os.open(p, os.O_WRONLY))\na, b = socket.socketpair()\nthreading.Thread(target=lambda: sc.wrap_socket(b, server_side=True).recv(1), daemon=True).start()", src: "c.wrap_socket(a).recv(1)", waits: true},
	{name: "ssl_cafile", setup: "import ssl\np = os.path.join(tmp, 'f'); os.mkfifo(p)\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)", src: "c.load_verify_locations(p)", waits: true},
	{name: "ssl_cafile_read", setup: "import ssl\np = os.path.join(tmp, 'f'); os.mkfifo(p)\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); f = os.open(p, os.O_RDWR)", src: "c.load_verify_locations(p)", waits: true},
	{name: "ssl_cert_chain", setup: "import ssl\np = os.path.join(tmp, 'f'); os.mkfifo(p)\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)", src: "c.load_cert_chain(p)", waits: true},
	{name: "ssl_dh_params", setup: "import ssl\np = os.path.join(tmp, 'f'); os.mkfifo(p)\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); f = os.open(p, os.O_RDWR)", src: "c.load_dh_params(p)", waits: true},
	{name: "int_pow", setup: "x = 3 ** 3000000", src: "pow(x, x, x + 2)", waits: true},
	{name: "int_str", setup: "sys.set_int_max_str_digits(0)\nx = 1 << (1 << 28)", src: "while True: str(x)", waits: true},
	{name: "int_literal", setup: "sys.set_int_max_str_digits(0)\nx = '7' * (1 << 27)", src: "eval(x)", waits: true},
	{name: "int_to_decimal", setup: "import decimal\nx = 1 << (1 << 28)", src: "decimal.Decimal(x)", waits: true},
	{name: "int_decimal", setup: "import decimal", src: "while True: int(decimal.Decimal('1e200000000'))", waits: true},
	{name: "decimal_sqrt", setup: "import decimal\nc = decimal.Context(prec=3 * 10**6)", src: "c.sqrt(2)"},
	{name: "decimal_exp", setup: "import decimal\nc = decimal.Context(prec=50000)", src: "decimal.Decimal(2).exp(c)"},
	{name: "decimal_pow", setup: "import decimal\nc = decimal.Context(prec=50000)", src: "c.power(3, decimal.Decimal('0.7'))"},
	{name: "decimal_powmod", setup: "import decimal", src: "pow(decimal.Decimal(3), decimal.Decimal('1e1000000000'), 7)"},
	{name: "decimal_int", setup: "import decimal\nx = decimal.Decimal('7' * 20000000)", src: "int(x)"},
}

// startBounds starts an interpreter for hostile code and closes it at the
// end of the test without waiting for the threads that the code left.
func startBounds(t *testing.T) *testInterpreter {
	it := startTestInterpreter(t, func(o *Options) {
		// The threads of the code may write as the test reads.
		o.Stdout, o.Stderr = new(boundsOutput), new(boundsOutput)
		o.CancelGrace = boundsGrace
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		bounded(t, "the close of the interpreter", func() { it.closeContext(ctx, 0) })
	})
	return it
}

type boundsOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *boundsOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

// bounded calls fn and reports whether it returned; it fails the test and
// leaves fn running when it does not.
func bounded(t *testing.T, what string, fn func()) bool {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		t.Logf("%s returned after %v", what, time.Since(start).Round(time.Millisecond))
		return true
	case <-time.After(boundsWatchdog):
		t.Errorf("%s did not return in %v", what, boundsWatchdog)
		return false
	}
}

// writeBoundsCert writes a certificate that signs itself, and its key, to
// name.
func writeBoundsCert(t *testing.T, name string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	cert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pems := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})...)
	if err := os.WriteFile(name, pems, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRunBounds(t *testing.T) {
	for _, f := range boundsForms {
		t.Run(f.name, func(t *testing.T) {
			if f.waits && runtime.GOOS == "windows" {
				t.Skip("the cancellation does not wake the waits of Windows")
			}
			t.Parallel()
			it := startBounds(t)
			dir := t.TempDir()
			if strings.HasPrefix(f.name, "ssl_") {
				writeBoundsCert(t, filepath.Join(dir, "cert.pem"))
			}
			setup := "tmp = " + pyRepr(filepath.ToSlash(dir)) + "\n" + boundsPrelude + f.setup + "\n"
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(tracebackOf(err))
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			if f.steps == 0 && f.raises == "" {
				defer time.AfterFunc(200*time.Millisecond, func() { cancel(nil) }).Stop()
			}
			var err error
			if !bounded(t, "Run", func() {
				err = it.Run(ctx, func(th *Thread) error {
					th.SetMaxSteps(f.steps)
					err := th.Exec(f.src)
					if f.steps == 0 && f.raises != "" {
						time.AfterFunc(100*time.Millisecond, func() { cancel(nil) })
					}
					return err
				})
			}) {
				return
			}
			var exc *Exception
			if errors.As(err, &exc) && !strings.HasPrefix(f.name, "exit_") && !strings.Contains(exc.Traceback, exc.Type) {
				t.Errorf("the traceback of %s: %q", exc.Type, exc.Traceback)
			}
			switch {
			case f.raises != "":
				if exc == nil || exc.Type != f.raises && !strings.HasSuffix(exc.Type, "."+f.raises) {
					t.Errorf("Run returned %v, want the exception %s", err, f.raises)
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, ErrMaxSteps) {
					t.Errorf("the error that the code raised before it was interrupted wraps the interruption: %v", err)
				}
			case f.steps != 0:
				if !errors.Is(err, ErrMaxSteps) {
					t.Errorf("Run returned %v, want ErrMaxSteps", err)
				}
			case !errors.Is(err, context.Canceled):
				t.Errorf("Run returned %v, want context.Canceled\n%s", err, tracebackOf(err))
			}
		})
	}
}

func tracebackOf(err error) string {
	var exc *Exception
	if errors.As(err, &exc) {
		return exc.Traceback
	}
	return err.Error()
}

// TestRunBoundsAfterReturn: the end of the thread state of a Run runs Python
// code too, that of threading.local, after the function of the Run has
// returned. It cannot change what Run returns. The context ends in that code.
func TestRunBoundsAfterReturn(t *testing.T) {
	const locals = "tl = threading.local(); tl.x = 1\nseen = []\n"
	for name, src := range map[string]string{
		// A callback for the end of the object that stands for the thread.
		"callback": locals + `
def ends(r):
    begun(); spin()
def walk(o, depth):
    for r in gc.get_referents(o):
        if isinstance(r, weakref.ref):
            r = r()
        if type(r).__name__ == '_localdummy':
            seen.append(weakref.ref(r, ends))
        elif depth and isinstance(r, (dict, set, tuple)):
            walk(r, depth - 1)
walk(tl, 3)`,
	} {
		for _, steps := range []int64{0, 100000} {
			t.Run(name+map[bool]string{true: "_steps"}[steps != 0], func(t *testing.T) {
				t.Parallel()
				it := startBounds(t)
				if err := it.Exec(context.Background(), boundsPrelude); err != nil {
					t.Fatal(tracebackOf(err))
				}
				in := newInterruption(0, context.Canceled)
				defer in.stop()
				in.began.Store(steps != 0) // then the steps end it
				var err error
				if !bounded(t, "Run", func() {
					err = it.Run(in.ctx, func(th *Thread) error {
						if err := in.define(th); err != nil {
							return err
						}
						th.SetMaxSteps(steps)
						return th.Exec(src)
					})
				}) {
					return
				}
				if steps == 0 && in.ended.Load() == nil {
					t.Error("the callback did not run")
				}
				if err != nil {
					t.Errorf("Run returned %v", tracebackOf(err))
				}
				if err := it.Exec(context.Background(), "assert seen"); err != nil {
					t.Error("the program did not find what it attacks")
				}
			})
		}
	}
}

// TestLocalThreadsUnreachable: Python code cannot reach the set of the threads
// and the dict of the dicts that a threading.local keeps. The end of a thread
// state takes the thread out of both, after the function of the Run has
// returned, which would compare it with elements that the code had put there.
func TestLocalThreadsUnreachable(t *testing.T) {
	it := startBounds(t)
	err := it.Exec(context.Background(), `
import gc, threading, weakref
tl = threading.local(); tl.x = 1
found, dummies, todo = [], [], [(tl, 4)]
while todo:
    o, depth = todo.pop()
    for r in gc.get_referents(o):
        if isinstance(r, weakref.ref): r = r()
        if type(r).__name__ == '_localdummy': dummies.append(r)
        if type(r) in (dict, set) and r is not tl.__dict__: found.append(r)
        if depth and not isinstance(r, (type, int, str)): todo.append((r, depth - 1))
assert not found, found
assert dummies
`)
	if err != nil {
		t.Error(tracebackOf(err))
	}
}

// TestSignalsAfterSystem: a thread that is in os.system when its
// interpreter ends does not leave the handler of that interpreter behind,
// which would keep later interpreters from handling SIGINT.
func TestSignalsAfterSystem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the signals of darwin and linux")
	}
	// SIGINT is ignored in the whole process while an os.system waits: that of
	// an earlier test ("system_second" of TestRunBounds) can do so still.
	for deadline := time.Now().Add(boundsWatchdog); ; time.Sleep(100 * time.Millisecond) {
		it := startTestInterpreter(t, nil)
		err := execMain(it, "import signal; assert signal.getsignal(signal.SIGINT) is None")
		closeTestInterpreter(t, it)
		if err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("SIGINT stays ignored or handled")
		}
	}
	threads := interpreterThreads()
	shell := newShellThatWaits(t)
	it := startTestInterpreter(t, nil)
	if err := execMain(it, `
import os, signal, threading, time
assert signal.getsignal(signal.SIGINT) is None, signal.getsignal(signal.SIGINT)
signal.signal(signal.SIGINT, signal.default_int_handler)
threading.Thread(target=os.system, args=(`+strconv.Quote(shell.command)+`,), daemon=True).start()
while not os.path.exists(`+pyRepr(shell.began)+`): time.sleep(0.001)
`); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
	shell.end(t)
	if left := threadsLeft(threads); left != "" {
		t.Fatalf("the thread does not leave os.system:\n%s", left)
	}
	it = startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := execMain(it, `
import os, signal, time
assert signal.getsignal(signal.SIGINT) is None, signal.getsignal(signal.SIGINT)
signal.signal(signal.SIGINT, signal.default_int_handler)
try:
    os.kill(os.getpid(), signal.SIGINT)
    time.sleep(60)
except KeyboardInterrupt:
    pass
else:
    raise AssertionError("SIGINT did not come")
`); err != nil {
		t.Error(err)
	}
}

// bufferedLockHeld leaves a buffered file whose lock a daemon thread holds
// for good.
const bufferedLockHeld = `
import io
class R(io.RawIOBase):
    def writable(self): return True
    def write(self, b):
        go.set()
        while True:
            try: time.sleep(1e6)
            except BaseException: pass
f = io.BufferedWriter(R())
f.write(b'x')
threading.Thread(target=f.flush, daemon=True).start()
go.wait()
`

// TestCloseWithHeldBuffer: what is a fatal error of the python command, a
// panic of the host's process here, is an exception that Close reports to
// sys.unraisablehook.
func TestCloseWithHeldBuffer(t *testing.T) {
	it := startTestInterpreter(t, nil)
	if err := it.Exec(context.Background(), boundsPrelude+bufferedLockHeld+`
class Flushes:
    def __init__(self): self.f = f
    def __del__(self): self.f.flush()
flushes = Flushes()
`); err != nil {
		t.Fatal(tracebackOf(err))
	}
	bounded(t, "Close", func() { closeTestInterpreter(t, it) })
	if got := it.stderr.String(); !strings.Contains(got, "could not acquire lock for a buffered file") {
		t.Errorf("stderr: %q", got)
	}
}

// TestCloseLeavesHeldBuffer: Close leaves a file alone whose lock a daemon
// thread holds, as the exit of the python command does: it does not wait for
// the lock and reports nothing.
func TestCloseLeavesHeldBuffer(t *testing.T) {
	it := startTestInterpreter(t, nil)
	if err := it.Exec(context.Background(), boundsPrelude+bufferedLockHeld); err != nil {
		t.Fatal(tracebackOf(err))
	}
	bounded(t, "Close", func() { closeTestInterpreter(t, it) })
	if got := it.stderr.String(); got != "" {
		t.Errorf("stderr: %q", got)
	}
}

// executorForms are cells that try to keep Execute, or the Close after it,
// from returning.
var executorForms = []struct{ name, src string }{
	{"format_exception", "traceback.format_exception = spin\n1/0"},
	{"format_exception_swallow", "traceback.format_exception = swallow\nwhile True: pass"},
	{"flush", "sys.stdout.flush = spin\nprint('x')"},
	{"repr", "SpinStr()"},
	{"exit", "raise SystemExit(SpinStr())"},
	{"exit_code", "class X(SystemExit):\n    code = property(spin)\nraise X()"},
	{"module_name", "class X(ModuleNotFoundError):\n    name = property(spin)\nraise X()"},
	{"atexit", "import atexit\natexit.register(spin)"},
	{"atexit_many", "import atexit\nfor i in range(200): atexit.register(swallow)"},
	{"thread", "threading.Thread(target=swallow, daemon=False).start()"},
	{"shutdown", "threading._shutdown = spin"},
	{"del", "class D:\n    def __del__(self): spin()\nd = [D() for i in range(100)]"},
	{"stdout", "class W:\n    write = flush = spin\nsys.stdout = sys.stderr = W()"},
	{"subinterpreter", "import concurrent.interpreters as I\ni = I.create()\ni.exec('import atexit\\ndef spin():\\n    while True: pass\\natexit.register(spin)')"},
	{"switch_interval", "sys.setswitchinterval(1e6)\nthreading.Thread(target=swallow, daemon=True).start()"},
	{"modules", "class M:\n    def __getattribute__(self, n): spin()\nfor i in range(100): sys.modules['m%d' % i] = M()\nsys.modules['threading'] = M()"},
	{"subinterpreter_running", "import concurrent.interpreters as I\ni = I.create()\nthreading.Thread(target=i.exec, args=('while True: pass',), daemon=False).start(); time.sleep(0.1)"},
	{"buffered", bufferedLockHeld},
	{"find_spec", "import importlib.util\nimportlib.util.find_spec = spin"},
}

func TestExecutorBounds(t *testing.T) {
	for _, f := range executorForms {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, NoSandbox: true, CancelGrace: boundsGrace,
				Limits: Limits{Timeout: boundsWatchdog}})
			if err != nil {
				t.Fatal(err)
			}
			if res, err := e.Execute(context.Background(), boundsPrelude); err != nil || res.Exception != nil {
				t.Fatal(err, res)
			}
			e.limits.Timeout = 500 * time.Millisecond
			if !bounded(t, "Execute", func() { _, err = e.Execute(context.Background(), f.src) }) {
				return
			}
			if err != nil {
				t.Errorf("Execute: %v", err)
			}
			if f.name == "find_spec" {
				if !bounded(t, "Modules", func() { _, err = e.Modules(context.Background()) }) {
					return
				}
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("Modules returned %v, want context.DeadlineExceeded", err)
				}
			}
			bounded(t, "Close", func() { e.Close() })
		})
	}
}

// TestTracebackWithoutPython compares the traceback that is formatted
// without Python code, for a Run whose code replaced what formats it, with
// the usual one.
func TestTracebackWithoutPython(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	carets := regexp.MustCompile(`(?m)^ +[~^]+ *\n`)
	for _, src := range []string{
		"1/0",
		"raise ValueError('x', 1)",
		"raise ValueError",
		"raise KeyError('k')",
		"raise OSError(2, 'No such file', 'name')",
		"import nosuchmodule",
		"undefined",
		"def f(): raise ValueError('a\\nb')\ntry:\n    f()\nexcept ValueError as e:\n    raise TypeError('t') from e",
		"def f(): raise ValueError('v')\ntry:\n    f()\nexcept ValueError:\n    raise TypeError('t')",
		"try:\n    raise ValueError\nexcept ValueError:\n    raise TypeError from None",
		"def f(n): return f(n - 1) if n else 1/0\nf(20)",
		"import json\njson.loads('[')",
		"class E(Exception): pass\nraise E('own')",
		"import collections\nclass E(collections.OrderedDict, Exception): pass\n1 + 'a'",
	} {
		var usual, without string
		err := it.Run(context.Background(), func(th *Thread) error {
			var exc *Exception
			if err := th.Exec(src); !errors.As(err, &exc) {
				t.Fatalf("%q raised %v", src, err)
			}
			without = vm.PyErr_FormatExceptionNoCode(th.ts, exc.Object.value, exc.Message)
			usual = th.Traceback(exc)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		usual = carets.ReplaceAllString(usual, "")
		// The hints of the traceback module are not in the text.
		usual = strings.Replace(usual, ". Site initialization is disabled, did you forget to add the site-packages "+
			"directory to sys.path or to enable your virtual environment?", "", 1)
		if without != usual {
			t.Errorf("%q:\n%s\nwant\n%s", src, without, usual)
		}
	}
}

// TestTracebackWithoutPythonRunsNoCode formats exceptions whose every part
// is a trap.
func TestTracebackWithoutPythonRunsNoCode(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec(`
ran = []
def trap(*a, **k):
    ran.append(a)
    return 'trap'
class M(type):
    __module__ = __name__ = property(trap)
    __getattribute__ = trap
class S(str):
    __str__ = __repr__ = __format__ = trap
class E(Exception, metaclass=M):
    __str__ = __repr__ = __getattribute__ = trap
    __cause__ = __context__ = __traceback__ = __notes__ = args = __class__ = property(trap)
class K(KeyError):
    __repr__ = __str__ = trap
def f(e, cause):
    raise e from cause
import traceback, linecache, sys
traceback.format_exception = linecache.getline = linecache.getlines = trap
sys.modules['traceback'] = sys.modules['linecache'] = None
errors = []
for e in E('a'), Exception(S('b')), KeyError(S('c')), OSError(S('d'), S('e'), S('f')), K(S('g')), Exception(S('h'), S('i')):
    try:
        f(e, E('cause'))
    except BaseException as x:
        errors.append(x)
del ran[:]
`); err != nil {
			return err
		}
		errs, err := th.Eval("errors")
		if err != nil {
			return err
		}
		n, err := th.Len(errs)
		if err != nil {
			return err
		}
		for i := range n {
			e, err := th.Item(errs, th.NewInt(int64(i)))
			if err != nil {
				return err
			}
			text := vm.PyErr_FormatExceptionNoCode(th.ts, e.value, "message")
			if !strings.Contains(text, "in f\n") || strings.Contains(text, "trap'") {
				t.Errorf("exception %d: %q", i, text)
			}
		}
		return th.Exec("assert ran == [], ran")
	})
	if err != nil {
		t.Fatal(tracebackOf(err))
	}
}

// TestTracebackWithoutPythonReadsFiles: the source lines of the traceback
// that is made without Python code come from regular files that the sandbox
// lets the code read, and from no other file, whatever name the code gives
// its source.
func TestTracebackWithoutPythonReadsFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, size int) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a line of "+filepath.Base(p)+"\n"+strings.Repeat("#", size)), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(p)
	}
	inside, outside, big := write("in/inside", 0), write("out/outside", 0), write("in/big", 9<<20)
	format := func(t *testing.T, it *testInterpreter, name string) (text string) {
		t.Helper()
		err := it.Run(context.Background(), func(th *Thread) error {
			var exc *Exception
			err := th.Exec("exec(compile('1/0', " + pyRepr(name) + ", 'exec'))")
			if !errors.As(err, &exc) {
				return err
			}
			bounded(t, "the traceback of "+name, func() {
				text = vm.PyErr_FormatExceptionNoCode(th.ts, exc.Object.value, exc.Message)
			})
			return nil
		})
		if err != nil {
			t.Fatal(tracebackOf(err))
		}
		if !strings.HasSuffix(text, "ZeroDivisionError: division by zero\n") {
			t.Errorf("%s: %q", name, text)
		}
		return text
	}
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for name, want := range map[string]bool{inside: true, outside: true, big: false, filepath.ToSlash(dir): false, "/dev/zero": false, "/dev/stdin": false, "": false} {
		if text := format(t, it, name); strings.Contains(text, "    a line of ") != want {
			t.Errorf("%s: %q, want its line: %v", name, text, want)
		}
	}
	if runtime.GOOS == "windows" {
		return // no sandbox
	}
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	sandboxed := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{lib, filepath.Join(dir, "in")}}
	})
	defer closeTestInterpreter(t, sandboxed)
	for name, want := range map[string]bool{inside: true, outside: false, inside + "/../../out/outside": false} {
		if text := format(t, sandboxed, name); strings.Contains(text, "    a line of ") != want {
			t.Errorf("in the sandbox, %s: %q, want its line: %v", name, text, want)
		}
	}
}

// TestTracebackInInterruptedRun: Thread.Traceback in a Run whose interrupt
// is pending runs no Python code, and the Run returns the usual text.
func TestTracebackInInterruptedRun(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "def f():\n    while True: begun()\n"); err != nil {
		t.Fatal(err)
	}
	in := newInterruption(0, context.DeadlineExceeded)
	var inside string
	err := it.Run(in.ctx, func(th *Thread) error {
		if err := in.define(th); err != nil {
			return err
		}
		err := th.Exec("f()")
		var exc *Exception
		if errors.As(err, &exc) {
			inside = th.Traceback(exc)
		}
		return err
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run returned %v", err)
	}
	want := "Traceback (most recent call last):\n  File \"<string>\", line 1, in <module>\n  File \"<string>\", line 2, in f\nKeyboardInterrupt\n"
	if inside != want {
		t.Errorf("Thread.Traceback: %q, want %q", inside, want)
	}
	if got := tracebackOf(err); got != want {
		t.Errorf("the traceback after the Run: %q, want %q", got, want)
	}
}

// TestRunsAfterBounds: a Run that a hostile formatter kept until the end of
// its allowance leaves an interpreter that works, with its next Run
// unbounded again.
func TestRunsAfterBounds(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = -1 })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "import traceback\nusual = traceback.format_exception\ndef spin(e):\n    while True: pass\n"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		var err error
		ok := bounded(t, "Run", func() {
			err = it.Exec(ctx, "traceback.format_exception = spin\nwhile True: pass")
		})
		cancel()
		if !ok {
			return
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v", err)
		}
		if err := it.Exec(context.Background(), "for i in range(3_000_000): pass\ntraceback.format_exception = usual"); err != nil {
			t.Fatalf("the Run after it: %v", tracebackOf(err))
		}
	}
}

// TestWaitsThatEnd runs waits that end by themselves, which a Run whose ctx
// can be done makes in another way than one whose ctx cannot.
func TestWaitsThatEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the waits of darwin and linux")
	}
	const later = `
import threading, time, os
def later(f, *a):
    def run():
        time.sleep(0.05)
        f(*a)
    t = threading.Thread(target=run)
    t.start()
    return t
def put(p, data):
    with open(p, 'wb') as f: f.write(data)
def get(p):
    with open(p, 'rb') as f: return f.read()
`
	for name, src := range map[string]string{
		"flock":    "import fcntl\nn = os.path.join(tmp, 'f')\na = open(n, 'w'); b = open(n)\nfcntl.flock(a, fcntl.LOCK_EX)\nlater(fcntl.flock, a, fcntl.LOCK_UN)\nfcntl.flock(b, fcntl.LOCK_EX)\nfcntl.flock(b, fcntl.LOCK_UN)\nfcntl.lockf(a, fcntl.LOCK_EX); fcntl.lockf(a, fcntl.LOCK_UN)",
		"os.open":  "p = os.path.join(tmp, 'o'); os.mkfifo(p)\nt = later(put, p, b'x')\nfd = os.open(p, os.O_RDONLY)\nassert os.read(fd, 10) == b'x'\nos.close(fd); t.join()",
		"open":     "p = os.path.join(tmp, 'p'); os.mkfifo(p)\nt = later(put, p, b'x')\nassert get(p) == b'x'\nt.join()\nt = later(get, p)\nput(p, b'y')\nt.join()",
		"sqlite":   "import sqlite3\np = os.path.join(tmp, 'db')\na = sqlite3.connect(p, isolation_level=None, check_same_thread=False)\na.execute('create table t(x)'); a.execute('begin exclusive')\nt = later(a.execute, 'commit')\nb = sqlite3.connect(p, timeout=60)\nb.execute('insert into t values (1)'); b.commit(); t.join()\nassert a.execute('select * from t').fetchall() == [(1,)]\nassert b.execute('pragma busy_timeout').fetchone() == (60000,)",
		"semlock":  "import _multiprocessing\ns = _multiprocessing.SemLock(1, 0, 1, '/orochi_waits_%d' % os.getpid(), True)\nlater(s.release)\nassert s.acquire()\nassert not s.acquire(True, 0.05)",
		"imports":  "import _imp\ngo = threading.Event()\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(0.05); _imp.release_lock()\nthreading.Thread(target=hold).start(); go.wait()\nimport colorsys",
		"warnings": "import _warnings, warnings\ngo = threading.Event()\ndef hold():\n    _warnings._acquire_lock(); go.set(); time.sleep(0.05); _warnings._release_lock()\nthreading.Thread(target=hold).start(); go.wait()\nwarnings.simplefilter('ignore'); warnings.warn('x')",
		"pipe":     "data = os.urandom(1 << 20)\ndef collect(r, out):\n    while b := os.read(r, 1 << 20): out.append(b)\nfor use_file in False, True:\n    r, w = os.pipe(); out = []\n    t = later(collect, r, out)\n    if use_file:\n        with open(w, 'wb') as f: assert f.write(data) == len(data)\n    else:\n        assert os.write(w, data) == len(data)\n        os.close(w)\n    t.join(); os.close(r)\n    assert b''.join(out) == data",
		"system":   "assert os.waitstatus_to_exitcode(os.system('sleep 0.1; exit 3')) == 3",
		"connect":  "import socket, errno\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\nc = socket.socket(); c.connect(l.getsockname())\nassert os.get_blocking(c.fileno()) and c.getpeername() == l.getsockname()\ntry: c.connect(l.getsockname())\nexcept OSError as e: assert e.errno == errno.EISCONN, e\nelse: assert False\ns = l.accept()[0]; later(c.sendall, b'abc')\nassert s.recv(3, socket.MSG_WAITALL) == b'abc'\nname = l.getsockname(); l.close()\nc = socket.socket()\ntry: c.connect(name)\nexcept ConnectionRefusedError: pass\nelse: assert False\nc = socket.socket()\nassert c.connect_ex(name) == errno.ECONNREFUSED\nu = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.connect(name)\ntry: socket.socket(socket.AF_UNIX).connect(os.path.join('/', 'nonexistent', 's'))\nexcept FileNotFoundError: pass\nelse: assert False",
		"accept":   "import socket\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\nc = socket.socket(); later(c.connect, l.getsockname())\ns, a = l.accept()\nassert a == c.getsockname() and os.get_blocking(s.fileno())",
		"send":     "import socket, array\ndata = os.urandom(1 << 20)\ndef collect(s, out, n):\n    while n:\n        b = s.recv(1 << 16); out.append(b); n -= len(b)\nr, w = os.pipe()\nfor send in (lambda a: a.sendall(data), lambda a: a.sendmsg([data], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array('i', [r]))])):\n    a, b = socket.socketpair(); out = []\n    t = later(collect, b, out, len(data))\n    n = send(a)\n    if n: a.sendall(data[n:])\n    t.join()\n    assert b''.join(out) == data",
		"linger":   "import socket, struct\nl = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)\nc = socket.create_connection(l.getsockname()); s = l.accept()[0]\nc.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 60))\nc.setblocking(False); n = 0\ntry:\n    while True: n += c.send(bytes(65536))\nexcept BlockingIOError: pass\nc.setblocking(True); got = []\ndef collect():\n    while b := s.recv(1 << 16): got.append(len(b))\nt = later(collect); c.close(); t.join()\nassert sum(got) == n",
		"terminal": "import termios\nm, s = os.openpty(); at = termios.tcgetattr(s)\nos.write(s, b'x'); t = later(os.read, m, 100)\ntermios.tcdrain(s); t.join()\nos.write(s, b'x'); t = later(os.read, m, 100)\ntermios.tcsetattr(s, termios.TCSADRAIN, at); t.join()",
		"lookup":   "import socket\nassert socket.getaddrinfo('127.0.0.1', 80, type=socket.SOCK_STREAM)[0][4] == ('127.0.0.1', 80)\nassert '127.0.0.1' in socket.gethostbyname_ex('localhost')[2]\nassert socket.gethostbyname('localhost') == '127.0.0.1'\nassert socket.getnameinfo(('127.0.0.1', 80), socket.NI_NUMERICHOST | socket.NI_NUMERICSERV) == ('127.0.0.1', '80')\ntry: socket.getaddrinfo('127.0.0.1', 'no such service')\nexcept socket.gaierror as e: assert e.errno\nelse: assert False",
		"children": "import subprocess\np = subprocess.Popen(['sleep', '0.1'])\nassert os.waitid(os.P_PID, p.pid, os.WEXITED | os.WNOWAIT).si_pid == p.pid\nassert os.waitpid(p.pid, 0) == (p.pid, 0)\ntry: os.waitpid(p.pid, 0)\nexcept ChildProcessError: p.returncode = 0\nelse: assert False\nassert subprocess.run(['echo', 'x'], capture_output=True).stdout == b'x\\n'",
		"kdf":      "import hashlib\nassert hashlib.pbkdf2_hmac('sha256', b'passwordPASSWORDpassword', b'saltSALTsaltSALTsaltSALTsaltSALTsalt', 4096, 40).hex() == '348c89dbcbd32b2f32d814b8116e84cf2b17347ebc1800181c4e2a1fb8dd53e1c635518c7dac47e9'\nassert hashlib.scrypt(b'password', salt=b'NaCl', n=1024, r=8, p=16).hex() == 'fdbabe1c9d3472007856e7190d01e9fe7c6ad7cbc8237830e77376634b3731622eaf30d92e22a3886ff109279d9830dac727afb94a83ee6d8360cbdfa2cc0640'",
		"ssl":      "import ssl, socket\na, b = socket.socketpair(); data = os.urandom(1 << 20); out = []\nsc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); sc.load_cert_chain(os.path.join(tmp, 'cert.pem'))\ncc = ssl.create_default_context(cafile=os.path.join(tmp, 'cert.pem')); cc.check_hostname = False\ndef serve():\n    with sc.wrap_socket(b, server_side=True) as s:\n        while sum(map(len, out)) < len(data): out.append(s.recv(1 << 16))\n        s.sendall(b'done')\nt = later(serve)\nwith cc.wrap_socket(a) as c:\n    c.sendall(data)\n    assert c.recv(10) == b'done'\n    t.join()\nassert b''.join(out) == data",
		"rlock":    "c = threading.Condition()\ndef notify():\n    with c:\n        c.notify(); time.sleep(0.05)\nwith c:\n    later(notify)\n    assert c.wait(60)\n    assert c._is_owned()",
		"dump":     "import faulthandler\ndef collect(r, out):\n    while b := os.read(r, 1 << 20): out.append(b)\nr, w = os.pipe(); out = []\nn = 200 if cancellable else 1  # a dump into a full pipe holds the GIL in a Run without a ctx, as in C\nos.write(w, bytes(300 * n)); t = later(collect, r, out)\nfor i in range(n): faulthandler.dump_traceback(w)\nfaulthandler.dump_traceback_later(0.01, file=w); time.sleep(0.05); faulthandler.cancel_dump_traceback_later()\nos.close(w); t.join()\nout = b''.join(out)\nassert out.count(b'File \"<string>\"') > n and b'Timeout (0:00:00.010000)!' in out, out[300 * n:]",
		"ioctl":    "import fcntl, termios, sys\nDRAIN, GETA, SETAW, size = (0x2000745e, 0x40487413, 0x80487415, 72) if sys.platform == 'darwin' else (0x5409, 0x5401, 0x5403, 60)\nm, s = os.openpty()\nat = bytearray(size); assert fcntl.ioctl(s, GETA, at) == 0 and at != bytes(size)\nassert fcntl.ioctl(s, GETA, bytes(size)) == at\nfor call in (lambda: fcntl.ioctl(s, DRAIN, 1), lambda: fcntl.ioctl(s, SETAW, at)):\n    os.write(s, b'x'); t = later(os.read, m, 100)\n    call(); t.join()\ntry: fcntl.ioctl(s, 0x12345678, bytes(4))\nexcept OSError as e: assert e.errno, e\nelse: assert False",
		"ssl_fifo": "import ssl\np = os.path.join(tmp, 'ssl'); os.mkfifo(p)\nwith open(os.path.join(tmp, 'cert.pem'), 'rb') as f: cert = f.read()\nc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)\nt = later(put, p, cert); c.load_verify_locations(p); t.join()\nassert len(c.get_ca_certs()) == 1\nt = later(put, p, cert); c.load_cert_chain(p); t.join()\nt = later(put, p, b'x')\ntry: c.load_dh_params(p)\nexcept ssl.SSLError: pass\nelse: assert False\nt.join()\nfor f in c.load_verify_locations, c.load_cert_chain, c.load_dh_params:\n    try: f(os.path.join(tmp, 'no'))\n    except FileNotFoundError: pass\n    else: assert False",
		"db_locks": "import sqlite3\np = os.path.join(tmp, 'db2')\nopen_db = lambda n, **k: sqlite3.connect(n, isolation_level=None, check_same_thread=False, **k)\na = open_db(p); a.execute('create table t(x)'); a.execute('insert into t values (zeroblob(10))')\nb = open_db(p, timeout=60); c = open_db(':memory:')\ndef while_locked(f):\n    a.execute('begin exclusive'); t = later(a.execute, 'commit')\n    r = f(); t.join(); return r\nassert len(while_locked(b.serialize)) >= 1024\nwhile_locked(lambda: b.backup(c)); assert c.execute('select count(*) from t').fetchone() == (1,)\nwhile_locked(lambda: c.backup(b))\nu = while_locked(lambda: b.blobopen('t', 'x', 1)); u.write(b'12'); u.close()\nu = b.execute('insert into t values (1), (2) returning x'); next(u)\na.execute('begin'); a.execute('select * from t').fetchall(); t = later(a.execute, 'commit'); u.close(); t.join()\nassert a.execute('select * from t').fetchall() == [(b'12' + bytes(8),), (1,), (2,)]\nassert b.execute('pragma busy_timeout').fetchone() == (60000,)",
	} {
		t.Run(name, func(t *testing.T) {
			if name == "dump" && raceEnabled {
				t.Skip("the thread of dump_traceback_later reads the frames of the running threads without the GIL, as CPython's does")
			}
			pyBool := map[bool]string{false: "False", true: "True"}
			for _, cancellable := range []bool{false, true} {
				dir := t.TempDir()
				if strings.HasPrefix(name, "ssl") {
					writeBoundsCert(t, filepath.Join(dir, "cert.pem"))
				}
				it := startTestInterpreter(t, nil)
				ctx := context.Background()
				if cancellable {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					defer cancel()
				}
				var err error
				if !bounded(t, "Run", func() {
					err = it.Exec(ctx, "tmp = "+pyRepr(dir)+"\ncancellable = "+pyBool[cancellable]+later+src)
				}) {
					return
				}
				if err != nil {
					t.Error(tracebackOf(err))
				}
				closeTestInterpreter(t, it)
			}
		})
	}
}

// TestSQLiteAfterInterrupt: a connection whose statement the end of ctx
// interrupted, while it ran or while it waited for the database, works on
// and has the timeout that it had.
func TestSQLiteAfterInterrupt(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import sqlite3
p = `+pyRepr(filepath.ToSlash(filepath.Join(t.TempDir(), "db")))+`
a = sqlite3.connect(p, isolation_level=None, check_same_thread=False)
a.execute('create table t(x)')
b = sqlite3.connect(p, timeout=1000, isolation_level=None, check_same_thread=False)
a.execute('begin exclusive')
`); err != nil {
		t.Fatal(tracebackOf(err))
	}
	for _, src := range []string{
		"b.execute('insert into t values (1)')",
		"b.executescript('insert into t values (1)')",
		"a.execute('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c')",
	} {
		err, _ := newInterruption(inWait, context.DeadlineExceeded).run(t, it, "begun()\n"+src)
		var exc *Exception
		if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
			t.Errorf("%s: %v, want the interrupt", src, err)
		}
	}
	if err := it.Exec(context.Background(), `
a.execute('insert into t values (2)')
a.execute('commit')
b.execute('insert into t values (3)')
rows = a.execute('values (1), (2)')
assert next(rows) == (1,)
`); err != nil {
		t.Error(tracebackOf(err))
	}
	// A statement whose rows are still to fetch does not keep the
	// interruption.
	if err, _ := newInterruption(inWait, context.DeadlineExceeded).run(t, it, "begun()\na.execute('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c')"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the statement returned %v", err)
	}
	if err := it.Exec(context.Background(), `
assert a.execute('select 3').fetchall() == [(3,)]
assert rows.fetchall() == [(2,)]
assert b.execute('select x from t order by x').fetchall() == [(2,), (3,)]
assert b.execute('pragma busy_timeout').fetchone() == (1000000,)
a.close(); b.close()
`); err != nil {
		t.Error(tracebackOf(err))
	}
}

// TestBoundsWithoutDescriptors: the end of ctx interrupts the waits on
// descriptors also when the code left the process none for the pipe that
// wakes them. Other tests cannot run then: this one is not parallel.
func TestBoundsWithoutDescriptors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the waits of darwin and linux")
	}
	for name, src := range map[string]string{
		"read":   "os.read(r, 1)",
		"recv":   "b.recv(1)",
		"accept": "l.accept()",
		"select": "select.select([b], [], [])",
		"poll":   "p = select.poll(); p.register(b, select.POLLIN); p.poll()",
		"write":  "while True: os.write(w, bytes(4096))",
	} {
		t.Run(name, func(t *testing.T) {
			it := startBounds(t)
			if err := it.Exec(context.Background(), `
import os, socket, select, resource
r, w = os.pipe(); a, b = socket.socketpair()
l = socket.socket(); l.bind(('127.0.0.1', 0)); l.listen(8)
def exhaust():
    # As many descriptors as the limit lets the process have.
    top = os.dup(r); os.close(top)
    resource.setrlimit(resource.RLIMIT_NOFILE, (top + 1, limit[1]))
    try:
        while True: os.dup(r)
    except OSError: pass
limit = resource.getrlimit(resource.RLIMIT_NOFILE)
`); err != nil {
				t.Fatal(tracebackOf(err))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			var err error
			if !bounded(t, "Run", func() {
				err = it.Exec(ctx, "try:\n    exhaust()\n    "+src+"\nfinally:\n    resource.setrlimit(resource.RLIMIT_NOFILE, limit)")
			}) {
				t.Skip("the other cases need descriptors")
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Exec returned %v, want context.DeadlineExceeded", err)
			}
		})
	}
}
