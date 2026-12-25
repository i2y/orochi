//go:build darwin || linux

package vm

import (
	"fmt"
	"math/bits"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// droppedPrelude starts the programs of this file: P(name) is a path in a
// directory of their own, and show prints what a function returns or raises.
const droppedPrelude = `
import os, sys, tempfile, shutil, atexit
D = tempfile.mkdtemp()
atexit.register(shutil.rmtree, D, True)
def P(name): return os.path.join(D, name)
def read(name):
    with open(P(name), "rb") as f: return f.read()
def show(name, f):
    try: r = f()
    except Exception as e: r = type(e).__name__
    print(name, r)
`

// TestDroppedWriterReadBack checks that a program sees in a file what it has
// written through a file object that it dropped without closing it. CPython
// closes it with its last reference.
func TestDroppedWriterReadBack(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
open(P("a"), "w").write("hello"); show("read", lambda: read("a"))
open(P("a"), "ab").write(b" more"); show("append", lambda: read("a"))
open(P("a"), "w").write("new"); show("rewrite", lambda: read("a"))
def save(name, text):
    f = open(P(name), "w")
    f.write(text)
save("b", "x" * 100); show("local", lambda: len(read("b")))
f = open(P("c"), "w"); f.write("one"); f = open(P("c")); show("rebound", f.read)
f = open(P("d"), "w"); f.write("one"); del f; show("deleted", lambda: read("d"))
class Log:
    def __init__(self): self.f = open(P("e"), "w")
    def add(self, x): self.f.write(x)
Log().add("line"); show("attribute", lambda: read("e"))
def fails():
    f = open(P("f"), "w"); f.write("partial"); raise ValueError
show("raises", fails); show("after", lambda: read("f"))
for i in range(5): open(P("g"), "a").write(str(i))
show("appends", lambda: read("g"))
r = open(P("h"), "w+"); open(P("h"), "w").write("late"); show("open before", r.read)
fd = os.open(P("i"), os.O_RDWR | os.O_CREAT)
os.fdopen(fd, "w", closefd=False).write("shared"); os.lseek(fd, 0, 0)
show("descriptor", lambda: os.read(fd, 10)); os.close(fd)
open(P("j"), "w").write("hello"); fd = os.open(P("j"), os.O_RDONLY)
show("os.open", lambda: os.read(fd, 10)); show("pread", lambda: os.pread(fd, 3, 1)); os.close(fd)
live = open(P("k"), "w"); live.write("kept back"); show("live", lambda: read("k"))
live.flush(); show("flushed", lambda: read("k")); live.close()
`)
}

// TestDroppedWriterFileCalls is TestDroppedWriterReadBack for the calls that
// do not open the file: they see or change its size, its time or its name.
func TestDroppedWriterFileCalls(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import mmap, filecmp, zipfile
def w(name): open(P(name), "w").write("hello world")
w("a"); show("getsize", lambda: os.path.getsize(P("a")))
w("b"); show("stat", lambda: os.stat(P("b")).st_size)
w("c"); show("lstat", lambda: os.lstat(P("c")).st_size)
w("c2"); show("statx", lambda: os.statx(P("c2"), 0xfff).stx_size if hasattr(os, "statx") else None)
w("d"); show("scandir", lambda: [e.stat().st_size for e in os.scandir(D) if e.name == "d"])
w("e"); shutil.copy(P("e"), P("e2")); show("copy", lambda: read("e2"))
w("f"); os.rename(P("f"), P("f2")); show("rename", lambda: read("f2"))
w("g"); os.replace(P("g"), P("g2")); show("replace", lambda: os.stat(P("g2")).st_size)
w("h"); os.link(P("h"), P("h2")); show("link", lambda: read("h2"))
w("i"); w("i2"); show("compare", lambda: filecmp.cmp(P("i"), P("i2"), shallow=False))
w("j"); os.truncate(P("j"), 5); show("truncate", lambda: read("j"))
w("k"); os.utime(P("k"), (1000, 2000)); show("utime", lambda: (read("k"), os.stat(P("k")).st_mtime))
w("l")
with open(P("l"), "r+b") as f, mmap.mmap(f.fileno(), 0) as m: show("mmap", lambda: m[:])
w("m")
with zipfile.ZipFile(P("m.zip"), "w") as z: z.write(P("m"), "m")
show("zip", lambda: zipfile.ZipFile(P("m.zip")).read("m"))
fd = os.open(P("n"), os.O_RDWR | os.O_CREAT); os.fdopen(fd, "w", closefd=False).write("hello")
show("fstat", lambda: os.fstat(fd).st_size); os.ftruncate(fd, 2); show("ftruncate", lambda: read("n")); os.close(fd)
`)
}

// TestDroppedWriterLibraryFiles is TestDroppedWriterReadBack for the file
// objects of the library, which hold data of their own or write a header or
// an index when they are closed.
func TestDroppedWriterLibraryFiles(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gzip, bz2, lzma, zipfile, tarfile, wave, json, pickle, csv, io, dbm.dumb, shelve, configparser
gzip.open(P("a"), "wb").write(b"hello"); show("gzip", lambda: gzip.open(P("a")).read())
gzip.open(P("a"), "wt").write("hello"); show("gzip text", lambda: gzip.open(P("a"), "rt").read())
bz2.open(P("b"), "wb").write(b"hello"); show("bz2", lambda: bz2.open(P("b")).read())
lzma.open(P("c"), "wb").write(b"hello"); show("lzma", lambda: lzma.open(P("c")).read())
zipfile.ZipFile(P("d"), "w").writestr("n", "hello"); show("zip", lambda: zipfile.ZipFile(P("d")).read("n"))
def tar(mode):
    t = tarfile.open(P("e"), mode); i = tarfile.TarInfo("n"); i.size = 5; t.addfile(i, io.BytesIO(b"hello"))
tar("w"); show("tar", lambda: tarfile.open(P("e")).getnames())
tar("w:gz"); show("tar.gz", lambda: tarfile.open(P("e")).getnames())
def sound():
    w = wave.open(P("f"), "wb"); w.setparams((1, 2, 8000, 0, "NONE", "x")); w.writeframesraw(b"ab" * 100)
sound(); show("wave", lambda: wave.open(P("f")).getnframes())
json.dump([1, 2], open(P("g"), "w")); show("json", lambda: json.load(open(P("g"))))
pickle.dump([1, 2], open(P("h"), "wb")); show("pickle", lambda: pickle.load(open(P("h"), "rb")))
csv.writer(open(P("i"), "w", newline="")).writerows([[1, 2], [3, 4]]); show("csv", lambda: list(csv.reader(open(P("i")))))
def database():
    d = dbm.dumb.open(P("j"), "c"); d[b"k"] = b"v"
database(); show("dbm.dumb", lambda: dict(dbm.dumb.open(P("j"), "r").items()))
def shelf():
    s = shelve.Shelf(dbm.dumb.open(P("k"), "c"), writeback=True); s["k"] = []; s["k"].append(1)
shelf(); show("shelf", lambda: dict(shelve.Shelf(dbm.dumb.open(P("k"), "r"))))
`)
}

// TestDroppedWrapper checks that a GzipFile, a ZipFile or another object that
// the program dropped has written its last data to a BytesIO before the
// program reads it, and to a file before the program closes it.
func TestDroppedWrapper(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gzip, bz2, lzma, zipfile, io
def compressed(write, read):
    b = io.BytesIO(); write(b).write(b"x" * 1000); return len(read(b))
gz = lambda b: gzip.GzipFile(fileobj=b, mode="wb", mtime=0)
def rewound(b):
    b.seek(0); return b
show("getvalue", lambda: compressed(gz, lambda b: gzip.decompress(b.getvalue())))
show("getbuffer", lambda: compressed(gz, lambda b: gzip.decompress(b.getbuffer())))
show("seek", lambda: compressed(gz, lambda b: gzip.GzipFile(fileobj=rewound(b)).read()))
show("bz2", lambda: compressed(lambda b: bz2.BZ2File(b, "wb"), lambda b: bz2.decompress(b.getvalue())))
show("lzma", lambda: compressed(lambda b: lzma.LZMAFile(b, "wb"), lambda b: lzma.decompress(b.getvalue())))
def archive():
    b = io.BytesIO(); zipfile.ZipFile(b, "w").writestr("a", b"data"); return b
show("zip", lambda: zipfile.ZipFile(archive()).read("a"))
show("zip value", lambda: zipfile.ZipFile(io.BytesIO(archive().getvalue())).read("a"))
def over():
    with open(P("a"), "wb") as f: gz(f).write(b"x" * 1000)
    return len(gzip.open(P("a")).read())
show("file", over)
def closes():
    f = open(P("b"), "wb"); gz(f).write(b"x" * 1000); f.close()
    return len(gzip.open(P("b")).read())
show("close", closes)
def text():
    f = open(P("c"), "wb"); io.TextIOWrapper(f).write("text"); f.close()
    return read("c")
show("text", text)
class Upper:
    "Holds its data until it is finalized."
    def __init__(self, f): self.f, self.parts = f, []
    def write(self, x): self.parts.append(x)
    def __del__(self): self.f.write(b"".join(self.parts).upper())
def own():
    b = io.BytesIO(); Upper(b).write(b"abc"); return b.getvalue()
show("own", own)
def live():
    b = io.BytesIO(); u = Upper(b); u.write(b"abc"); return b.getvalue()
show("live", live)
`)
}

// TestDroppedWriterChild checks that another process finds in a file what the
// program wrote through a file object that it dropped, and that a program
// that ends with os._exit leaves it there.
func TestDroppedWriterChild(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import subprocess
def cat(name): return subprocess.run(["/bin/cat", P(name)], capture_output=True).stdout
open(P("a"), "w").write("hello"); show("run", lambda: cat("a"))
open(P("b"), "w").write("#!/bin/sh\necho script\n"); show("script", lambda: subprocess.check_output(["/bin/sh", P("b")]))
open(P("c"), "w").write("hello"); show("system", lambda: os.system("test -s '%s'" % P("c")))
def has_text(name): return ["sh", "-c", "test -s '%s'" % P(name)]
open(P("d"), "w").write("hello"); show("posix_spawn", lambda: os.waitpid(os.posix_spawn("/bin/sh", has_text("d"), {}), 0)[1])
open(P("e"), "w").write("hello"); show("spawnv", lambda: os.spawnv(os.P_WAIT, "/bin/sh", has_text("e")))
p = subprocess.Popen(["/bin/cat"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
r, w = os.pipe(); os.fdopen(w, "w").write("through a pipe"); show("pipe", lambda: os.read(r, 100))
show("end of pipe", lambda: os.read(r, 100)); os.close(r)
p.communicate(b"")
`)
	if testing.Short() {
		t.Skip("the rest builds the orochi binary")
	}
	checkProgramSameAsCPython(t, newOrochiExecutable(t), `
import os
open("/dev/stdout", "w").write("last words\n")
os._exit(3)
`, 1)
}

// TestDroppedDescriptors checks that a program that drops files, sockets,
// pipes and directories without closing them does not run out of file
// descriptors, and that one that keeps them does.
func TestDroppedDescriptors(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the orochi binary")
	}
	checkProgramSameAsCPython(t, newOrochiExecutable(t), `
import os, resource, socket, subprocess, tempfile
resource.setrlimit(resource.RLIMIT_NOFILE, (64, resource.getrlimit(resource.RLIMIT_NOFILE)[1]))
def show(name, f, times=200):
    try:
        for i in range(times): f()
    except Exception as e: print(name, type(e).__name__, e.errno)
    else: print(name, "done")
def pipe():
    r, w = os.pipe(); os.fdopen(r); os.fdopen(w, "w")
with tempfile.TemporaryDirectory() as d:
    p = os.path.join(d, "a")
    show("open", lambda: open(p, "w").write("x"))
    show("read", lambda: open(p).read())
    show("socket", socket.socket)
    show("socketpair", socket.socketpair)
    show("pipe", pipe)
    show("scandir", lambda: next(os.scandir(d)))
    show("temporary", tempfile.TemporaryFile)
    show("dup", lambda: os.fdopen(os.dup(0), closefd=True))
    show("process", lambda: subprocess.Popen(["/usr/bin/true"], stdout=subprocess.PIPE).wait(), 60)
    def spawn():
        for name in "abc": open(os.path.join(d, name), "w")
        os.waitpid(os.posix_spawn("/usr/bin/true", ["true"], {}), 0)
    show("posix_spawn", spawn, 60)
    kept = []
    show("kept", lambda: kept.append(open(p)))
    kept.clear()
    show("again", lambda: open(p).read())
    server = socket.create_server(("127.0.0.1", 0)); address = server.getsockname()
    def accept():
        with socket.create_connection(address): server.accept()
    show("accept", accept)
`, 1)
}

// TestDroppedFileLock checks that a lock that the program took with flock is
// free after it dropped the file object, so that the same function can take it
// again, and that a live file object keeps it.
func TestDroppedFileLock(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import fcntl
def locked(flags=0):
    f = open(P("lock"), "w"); fcntl.flock(f, fcntl.LOCK_EX | flags); return "locked"
for i in range(3): show("wait", locked)
for i in range(3): show("try", lambda: locked(fcntl.LOCK_NB))
def shared():
    f = open(P("lock")); fcntl.flock(f, fcntl.LOCK_SH); return "shared"
show("shared", shared); show("then", locked)
live = open(P("lock"), "w"); fcntl.flock(live, fcntl.LOCK_EX)
show("live", lambda: locked(fcntl.LOCK_NB)); fcntl.flock(live, fcntl.LOCK_UN); show("unlocked", locked)
`)
}

// TestDroppedWrapperOrder checks that a GzipFile or a ZipFile that the program
// dropped has written its last data to the file below it before the program
// uses that file in any other way.
func TestDroppedWrapperOrder(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gzip, io, zipfile
def gz(f, x=b"abc"): gzip.GzipFile(fileobj=f, mode="wb", mtime=0).write(x)
def files(use):
    out = []
    for f in io.BytesIO(), open(P("a"), "w+b"), open(P("b"), "w+b", 0):
        gz(f); r = use(f)
        if type(f) is io.BytesIO: data = f.getvalue()
        else:
            f.close()
            with open(f.name, "rb") as f: data = f.read()
        out.append((r, len(data), data[-4:]))
    return out
def then(*calls): return lambda f: [getattr(f, name)(*args) for name, *args in calls][-1]
show("write", lambda: files(then(("write", b"tail"))))
show("writelines", lambda: files(then(("writelines", [b"tail"]))))
show("tell", lambda: files(then(("tell",))))
show("truncate", lambda: files(then(("truncate", 5))))
show("next", lambda: files(lambda f: (f.seek(0), len(next(f)))))
show("end", lambda: files(then(("seek", 0, 2))))
def flushed():
    f = open(P("c"), "wb"); gz(f); f.flush(); r = os.path.getsize(P("c")); f.close(); return r
show("flush", flushed)
def twice(f):
    gz(f, b"def"); f.seek(0); return gzip.decompress(f.read())
show("twice", lambda: [r[0] for r in files(twice)])
def archive(f):
    zipfile.ZipFile(f, "w").writestr("a", "b"); return f.write(b"tail")
show("zip", lambda: files(archive))
`)
}

// TestDroppedWritersOrder: writers of one file that are open at the same time and that
// the program drops write one after the other, the oldest first, whether their
// finalizers do it or a look that does without a collection.
func TestDroppedWritersOrder(t *testing.T) {
	const drop = `
import gc, io
def drop(name, open, n=8):
    files = [open(name) for i in range(n)]
    for i, f in enumerate(files): f.write("%d " % i if isinstance(f, io.TextIOBase) else b"%d " % i)
    f = None
    while files: files.pop(0)
def bytes_of(name): return open(P(name), "ab")
def text_of(name): return open(P(name), "a")
def shared(name): return io.BufferedWriter(io.FileIO(fd, "wb", closefd=False), 16)
def check(how):
    global fd
    fd = os.open(P("fd"), os.O_CREAT | os.O_TRUNC | os.O_RDWR)
    for kind, name in (bytes_of, "a" + how), (text_of, "b" + how), (shared, "fd"):
        drop(name, kind)
        if how == "collected": gc.collect()
        show(kind.__name__ + " " + how, lambda: read(name))
        drop(name, kind); open(P(name), "ab").write(b"end")
        show("written", lambda: read(name))
        a, b = kind(name), kind(name)
        for f, x in (a, "1"), (b, "2"): f.write(x if isinstance(f, io.TextIOBase) else x.encode())
        f = b = None; a.close() # which waits for the younger one
        show("closed", lambda: read(name)[-2:])
    os.close(fd)
`
	checkSameAsCPython(t, droppedPrelude+drop+`check("read"); check("collected")`)
	// A live heap of more than 64 MB: a collection would take too long.
	checkSameAsCPython(t, droppedPrelude+drop+`big = [bytes(1000) for i in range(100000)]; check("big")`)
}

// TestDroppedWritersNotNested: the write of one of many dropped writers does not
// begin in the write of the one before it, which would take from the stack.
func TestDroppedWritersNotNested(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 2<<20, droppedPrelude+`
import io
fd = os.open(P("a"), os.O_CREAT | os.O_RDWR)
big = [bytes(1000) for i in range(100000)]
def drop():
    files = [io.BufferedWriter(io.FileIO(fd, "wb", closefd=False), 16) for i in range(3000)]
    for i, f in enumerate(files): f.write(b"%d " % i)
drop()
print(read("a") == b"".join(b"%d " % i for i in range(3000)))
`)
	if stdout != "True\n" || stderr != "" {
		t.Errorf("got %q and %.2000s", stdout, stderr)
	}
}

// TestDroppedWriterThreads is TestDroppedWriterReadBack in several threads: a
// file that one drops may be the one that another closes.
func TestDroppedWriterThreads(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import threading
bad = []
def work(n):
    for i in range(20):
        p = P(str(n)); open(p, "w").write("x" * (100 + i))
        if os.path.getsize(p) != 100 + i: bad.append((n, i, "size"))
        open(p, "w").write("y" * 50)
        with open(p) as f:
            if f.read() != "y" * 50: bad.append((n, i, "read"))
done = False
def allocate():
    while not done: [[] for _ in range(10000)]
other = threading.Thread(target=allocate); other.start()
threads = [threading.Thread(target=work, args=(n,)) for n in range(8)]
for t in threads: t.start()
for t in threads: t.join()
done = True; other.join(); print(bad)
`)
}

// TestDroppedFinalizerLock checks that a finalizer that a read runs does not
// run with the lock of the file that is read: another thread may wait for that
// lock and have what the finalizer waits for.
func TestDroppedFinalizerLock(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import threading
lock, ready = threading.Lock(), threading.Event()
class Writer:
    def __init__(self): self.f = open(P("a"), "a"); self.f.write("data")
    def __del__(self):
        print("finalizer has the lock", lock.acquire(timeout=60)); self.f.write(" end"); self.f.close(); lock.release()
open(P("a"), "w").close(); f = open(P("a"), "rb")
def other():
    with lock:
        ready.set(); threading.Event().wait(0.3); f.peek(1)
t = threading.Thread(target=other); t.start(); ready.wait()
def write(): Writer()
write(); show("read", f.read); t.join()
`)
}

// TestDroppedFinalizerClosesFile checks that a read raises the error for a
// closed file when the finalizer of a dropped object has closed it.
func TestDroppedFinalizerClosesFile(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
class Closes:
    def __init__(self, f): self.f, self.w = f, open(P("a"), "a"); self.w.write("x")
    def __del__(self): self.w.close(); self.f.close()
def read(call, **k):
    open(P("a"), "w").close(); f = open(P("a"), "rb", **k); Closes(f)
    try: return call(f)
    except ValueError as e: return str(e)
for k in {}, {"buffering": 0}:
    show("read", lambda: read(lambda f: f.read(), **k)); show("read some", lambda: read(lambda f: f.read(3), **k))
    show("readinto", lambda: read(lambda f: f.readinto(bytearray(3)), **k))
class Detaches(Closes):
    def __del__(self): self.w.close(); self.f.detach()
def detached(call, *a):
    open(P("a"), "w").close(); f = open(P("a"), "rb"); Detaches(f)
    try: return call(f, *a)
    except ValueError as e: return str(e)
for call in "readline", "read", "read1", "peek", "__next__", "readlines":
    show(call, lambda: detached(lambda f: getattr(f, call)()))
show("readinto", lambda: detached(lambda f: f.readinto(bytearray(3))))
`)
}

// TestDroppedInFinalizer checks that a finalizer, too, sees in a file what it
// has written through a file object that it dropped.
func TestDroppedInFinalizer(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gc
class Saves:
    def __del__(self):
        open(P("a"), "w").write("saved"); show("size", lambda: os.path.getsize(P("a"))); show("read", lambda: read("a"))
def drop(): Saves()
drop(); gc.collect()
`)
}

// TestDroppedWriterWithoutCollection checks that a program sees what it has
// written through a file object that it dropped also when no collection may
// start, as they would take too much time.
func TestDroppedWriterWithoutCollection(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	fs.flushes = collectBudget{left: -time.Hour, at: time.Now()}
	before := fs.collections
	if err := g.run(g.ts, droppedPrelude+`
out = []
def check(x): out.append(x)
open(P("a"), "w").write("hello"); check(os.path.getsize(P("a")))
with open(P("a"), "ab") as f: f.write(b" more")
check(read("a"))
open(P("b"), "w").write("x" * 9000); check(len(read("b")))
f = open(P("c"), "w+b"); f.write(b"random"); del f; check(read("c"))
class Log:
    def __init__(self): self.f = open(P("d"), "w"); self.f.write("one ")
log = Log(); check(len(read("d")) in (0, 4)); log.f.write("two"); log.f.close(); check(read("d"))
import gc; gc.collect(); check([read(n) for n in "ac"])
shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
	want := "[5, b'hello more', 9000, b'random', True, b'one two', [b'hello more', b'random']]"
	if got := reprOf(t, g.ts, g.get("out")); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if fs.collections != before {
		t.Errorf("%d collections, want none", fs.collections-before)
	}
}

// TestDroppedWriterPartlyRead checks that a read which has a part of its data in
// the buffer sees what a dropped file object holds for the rest, and that a
// finalizer which runs then may close or detach the file.
func TestDroppedWriterPartlyRead(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
def rest(call):
    with open(P("a"), "wb") as f: f.write(b"one\ntw")
    with open(P("a"), "rb") as f:
        assert f.readline() == b"one\n"
        open(P("a"), "ab").write(b"o\nthree")
        return call(f), f.read()
def into(f): b = bytearray(6); return f.readinto(b), b
for name, call in {"readline": lambda f: f.readline(), "limit": lambda f: f.readline(3), "read": lambda f: f.read(4), "all": lambda f: f.read(),
                   "read1": lambda f: (f.read1(2), f.read1()), "peek": lambda f: f.peek(), "readinto": into, "lines": list}.items():
    show(name, lambda: rest(call))
class Ends:
    def __init__(self, f, how): self.f, self.how, self.out = f, how, open(P("a"), "ab")
    def __del__(self): self.out.write(b"o\n"); getattr(self.f, self.how)()
def ended(call, how):
    with open(P("a"), "wb") as f: f.write(b"one\ntw")
    f = open(P("a"), "rb"); f.readline(); Ends(f, how)
    return call(f)
for name, call in {"readline": lambda f: f.readline(), "read": lambda f: f.read(4), "all": lambda f: f.read(), "readinto": into}.items():
    for how in "close", "detach": show(name + " " + how, lambda: ended(call, how))
`)
}

// TestDroppedBudget checks with given times what a collection costs, when the
// budget allows the next one, and when a wait ends.
func TestDroppedBudget(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct{ passed, collector, process, pause, cpu time.Duration }{
		{10 * ms, 40 * ms, 60 * ms, 10 * ms, 40 * ms},   // a big heap: many processors
		{10 * ms, 3 * ms, 60 * ms, 10 * ms, 10 * ms},    // the caller works too
		{500 * ms, 900 * ms, 12 * ms, 12 * ms, 12 * ms}, // it waited for a processor
		{10 * ms, 40 * ms, 0, 10 * ms, 40 * ms},         // the CPU time is not known
	} {
		if pause, cpu := collectionCost(c.passed, c.collector, c.process); pause != c.pause || cpu != c.cpu {
			t.Errorf("a collection of %v, %v of all processors, with %v of the process: %v and %v, want %v and %v", c.passed, c.collector, c.process, pause, cpu, c.pause, c.cpu)
		}
	}

	var b collectBudget
	start := time.Now()
	for _, c := range []struct {
		at    time.Duration
		want  bool
		spend time.Duration
	}{
		{0, true, 5 * ms}, {0, true, 5 * ms}, {0, true, 110 * ms}, // the burst, 100 ms too much
		{time.Second, false, 0}, {9 * time.Second, false, 0}, {11 * time.Second, true, 0}, // a hundredth
		{time.Hour, true, 20 * ms}, {time.Hour, false, 0}, // no more than the burst
	} {
		if got := b.allows(start.Add(c.at), 20*ms, 100); got != c.want {
			t.Errorf("after %v: %v with %v left", c.at, got, b.left)
		}
		b.left -= c.spend
	}

	few, many := patience{limit: 100 * ms, turns: 5}, patience{limit: 100 * ms, turns: patienceTurns}
	none := patience{turns: 1}
	if few.overAfter(99*ms) || few.overAfter(time.Second) || !few.overAfter(patienceEnd) || many.overAfter(99*ms) || !many.overAfter(100*ms) || !none.overAfter(0) {
		t.Error("a wait ends too early or too late")
	}

	last, sum := time.Duration(0), time.Duration(0)
	for range 7 {
		last = idle_pause(last, 10*ms)
		sum += last
	}
	if sum != 12700*ms || idle_pause(last, 10*ms) != 10*time.Second || idle_pause(10*time.Second, 130*ms) != 20*time.Second || idle_pause(time.Minute, 130*ms) != 26*time.Second {
		t.Errorf("the pauses of an idle program: %v, the last one %v", sum, last)
	}
}

// TestDroppedAmongKept checks that a program sees what it wrote through files
// that it dropped, while another one that it keeps has data at each look.
func TestDroppedAmongKept(t *testing.T) {
	cpu := goCollectorTime()
	runtime.GC()
	if goCollectorTime() <= cpu {
		t.Error("a collection takes no CPU time")
	}
	g := newGILTest(t)
	if err := g.run(g.ts, droppedPrelude+`
live = [[str(i)] for i in range(50000)]
class App:
    def __init__(self): self.log = open(P("log"), "w")
app = App()
for i in range(100):
    app.log.write("line\n"); os.stat(P("log"))
    open(P("a"), "w").write("x" * i)
    assert os.path.getsize(P("a")) == i
app.log.close()
assert os.path.getsize(P("log")) == 500
shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
}

// TestDroppedHolderWithoutCollection checks that a program sees what it has
// written through an object of a Python class that it dropped also when the
// budget of the collections is used up, and that an object which it keeps costs
// one collection then.
func TestDroppedHolderWithoutCollection(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	fs.lookups = collectBudget{left: -time.Hour, at: time.Now()}
	before := fs.collections
	if err := g.run(g.ts, droppedPrelude+`
import gzip, dbm.dumb
out = []
for i in range(3):
    gzip.open(P("a"), "wb").write(b"a" * i)
    with gzip.open(P("a")) as f: out.append(len(f.read()))
dbm.dumb.open(P("db"), "c")["k"] = "v"
with open(P("db.dir")) as f: out.append("k" in f.read())
class App:
    def __init__(self): self.log = gzip.open(P("log"), "wb")
app = App()
for i in range(50):
    app.log.write(b"line"); os.stat(P("log"))
app.log.close(); shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
	if got, want := reprOf(t, g.ts, g.get("out")), "[0, 1, 2, True]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if n := fs.collections - before; n > 40 {
		t.Errorf("%d collections, want one for each of the five objects or a few more", n)
	}
}

// TestDroppedAtLoad checks the same with one processor that another goroutine
// keeps busy: a collection, and the finalizers after it, then take many times
// as long. A wait that gets few turns goes on after its time.
func TestDroppedAtLoad(t *testing.T) {
	started, end := make(chan struct{}), make(chan struct{})
	runtime.SetFinalizer(&struct{ p *int }{}, func(any) { close(started); <-end })
	runtime.GC()
	<-started
	start := time.Now()
	if waitGoFinalizers(time.Microsecond) {
		t.Error("a finalizer that has not ended counts as run")
	}
	// All its looks but the last one are followed by a sleep.
	if waited := time.Since(start); waited < (patienceTurns-1)*50*time.Microsecond {
		t.Errorf("the wait for a finalizer that runs ended after %v", waited)
	}
	close(end)
	returns(t, func() {
		if !waitGoFinalizers(time.Hour) {
			t.Error("did not wait for a finalizer that ends")
		}
	})

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			for start := time.Now(); time.Since(start) < time.Millisecond; {
			}
			runtime.Gosched()
		}
	}()
	collection := startCollection()
	runtime.GC()
	if pause, cpu := collection.took(); pause <= 0 || pause > cpu {
		t.Errorf("a collection took %v, %v of all processors", pause, cpu)
	}
	g := newGILTest(t)
	if err := g.run(g.ts, droppedPrelude+`
import gzip
out = []
for i in range(4):
    gzip.open(P("a"), "wb").write(b"a" * i)
    with gzip.open(P("a")) as f: out.append(len(f.read()))
shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
	if got, want := reprOf(t, g.ts, g.get("out")), "[0, 1, 2, 3]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestDroppedWhileWaiting checks that what waits for the end of a socket or a
// pipe goes on after the program dropped the other end, also when all threads
// of the program wait. It runs in a process of its own: the collections of
// idleCollector may take a hundredth of the CPU time, so with the heap that the
// tests before this one leave, each of the waits would last many seconds.
func TestDroppedWhileWaiting(t *testing.T) {
	checkChildSameAsCPython(t, droppedPrelude+`
import socket, subprocess, threading, time
def server(use):
    s = socket.create_server(("127.0.0.1", 0))
    def serve(): c, _ = s.accept(); c.sendall(b"hello"); use(c)
    threading.Thread(target=serve).start(); return s
def everything(use):
    with server(use) as s, socket.create_connection(s.getsockname(), timeout=30) as c:
        data = b""
        while x := c.recv(100): data += x
        return data
show("socket", lambda: everything(lambda c: None))
show("socket late", lambda: everything(lambda c: time.sleep(0.1)))
def pipe():
    r, w = os.pipe(); f = [os.fdopen(w, "w")]
    def write(): time.sleep(0.2); f.pop().write("through a pipe")
    t = threading.Thread(target=write); t.start()
    with os.fdopen(r) as r: return r.read(), t.join()
show("pipe", pipe)
def child():
    p = subprocess.Popen(["/bin/cat"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    def write(): time.sleep(0.2); f, p.stdin = p.stdin, None; f.write(b"to a child")
    t = threading.Thread(target=write); t.start()
    with p.stdout: return p.stdout.read(), p.wait(), t.join()
show("child", child)
def other():
    p = subprocess.Popen(["/bin/sh", "-c", 'while ! test -s "$0"; do sleep 0.1; done; cat "$0"', P("late")], stdout=subprocess.PIPE)
    def write(): time.sleep(0.2); open(P("late"), "w").write("for another process")
    t = threading.Thread(target=write); t.start()
    with p.stdout: return p.stdout.read(), p.wait(), t.join()
show("other process", other)
`)
}

// TestDroppedIdleServer counts the collections for a program with an open socket
// that waits, all the time or with a wake every 20 ms, and checks that a new
// socket is looked for at once.
func TestDroppedIdleServer(t *testing.T) {
	g := newGILTest(t)
	gil := g.ts.interp.ceval.gil
	idle := gil.idle
	run := func(src string) uint64 {
		t.Helper()
		// What the collections of the tests before this one, and of the last
		// run, took: with a big heap it holds up the next one for longer than
		// the timeout of the dropped socket below.
		idleBudget.mu.Lock()
		idleBudget.collectBudget = collectBudget{}
		idleBudget.mu.Unlock()
		before, start := idle.collections.Load(), time.Now()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
		n := idle.collections.Load() - before
		// Each one that finds nothing doubles the time to the next.
		if most := 3 + bits.Len64(uint64(time.Since(start)/(100*time.Millisecond))); n > uint64(most) {
			t.Errorf("%d collections in %v, want %d at most", n, time.Since(start), most)
		}
		return n
	}
	run(`
import socket, threading, time
s = socket.create_server(("127.0.0.1", 0))
threading.Thread(target=s.accept, daemon=True).start()
time.sleep(1)
`)
	run("for i in range(150): time.sleep(0.02)")
	MUTEX_LOCK(&gil.mutex)
	idle.next, idle.backoff = time.Now().Add(time.Hour), time.Hour
	MUTEX_UNLOCK(&gil.mutex)
	if n := run(`
def dropped():
    a, b = socket.socketpair(); b.settimeout(30); return b
assert dropped().recv(1) == b""
socket.create_connection(s.getsockname()).close(); s.close()
`); n == 0 {
		t.Error("the dropped socket was closed without a collection")
	}
}

// droppedWait returns a program that waits for the end of a socket whose other end,
// a, it has dropped, but which is still in the memory of the frame that the function
// dropped has left. hold is a statement that can put another object there, which has
// that one.
func droppedWait(hold string) string {
	return `
import socket
class Holder(socket.socket): pass
def dropped():
    a, b = socket.socketpair(); b.settimeout(60)
    ` + hold + `
    c = d = e = f = g = h = i = j = k = l = m = n = o = p = a
    return b
def wait():
    b = dropped()
    return b.recv(1)
assert wait() == b""
`
}

// setIdleBudget sets the budget of the collections of the runs without signals, and
// returns a function that puts the old one back.
func setIdleBudget(b collectBudget) (restore func()) {
	idleBudget.mu.Lock()
	defer idleBudget.mu.Unlock()
	old := idleBudget.collectBudget
	idleBudget.collectBudget = b
	return func() { setIdleBudget(old) }
}

// meanwhile calls f again and again until stop is called.
func meanwhile(f func()) (stop func()) {
	stopping, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stopping:
				return
			case <-time.After(10 * time.Millisecond):
				f()
			}
		}
	}()
	return func() {
		close(stopping)
		<-stopped
	}
}

// TestDroppedIdleAfterOther checks that a run without signals, all of whose threads
// wait, still looks for what it dropped when a collection of another cause has found
// something else that it dropped, also when that has to wait for a thread.
func TestDroppedIdleAfterOther(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, "import socket\nkept = socket.socket(); kept.close()"); err != "" {
		t.Fatal(err)
	}
	interp, kept := g.ts.interp, g.get("kept")
	defer setIdleBudget(collectBudget{left: -1000 * time.Hour, at: time.Now()})()
	go func() {
		// The collector runs it once the program waits; before, a thread of the
		// program does.
		for byCollector := false; !byCollector; {
			ran := make(chan bool)
			finalizerEnqueueAction(interpreterWeakPointer(interp), 0, actionNative, func(ts *ThreadState) { ran <- ts.idleCollector })
			byCollector = <-ran
		}
		interp.fin.enqueue(interp, finQueued{o: kept.O, late: true}) // stays in the queue
		setIdleBudget(collectBudget{})
	}()
	if err := g.run(g.ts, droppedWait("pass")); err != "" {
		t.Error(err)
	}
}

// TestDroppedIdleChain checks that a run without signals looks again when it has
// closed something: Go finds what a socket holds only after the finalizer of that one.
func TestDroppedIdleChain(t *testing.T) {
	g := newGILTest(t)
	defer setIdleBudget(collectBudget{})()
	defer meanwhile(func() { setIdleBudget(collectBudget{}) })()
	if err := g.run(g.ts, droppedWait("for _ in range(3): a, a.held = Holder(), a")); err != "" {
		t.Error(err)
	}
}

// TestDroppedIdleQueued checks that the collector of a run without signals runs what
// comes to the queue of the finalizers while all threads wait, whenever that is.
func TestDroppedIdleQueued(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, "import gc, socket\na, b = socket.socketpair(); a.close(); gc.collect()"); err != "" {
		t.Fatal(err)
	}
	interp := g.ts.interp
	fs, gil := &interp.fin, interp.ceval.gil
	idle, closed := gil.idle, g.get("a").O
	defer setIdleBudget(collectBudget{})()
	defer meanwhile(func() { setIdleBudget(collectBudget{}) })()

	ran := make(chan bool, 1)
	queued := finQueued{action: func(ts *ThreadState) { ran <- ts.idleCollector }, runs: actionNative}
	check := func(when string) {
		t.Helper()
		select {
		case byCollector := <-ran:
			if !byCollector {
				t.Errorf("queued %s: a thread of the program ran it", when)
			}
		case <-time.After(time.Minute):
			t.Fatalf("queued %s: nobody ran it", when)
		}
	}

	stops := func() {
		t.Helper()
		if !comesTrue(func() bool {
			MUTEX_LOCK(&gil.mutex)
			defer MUTEX_UNLOCK(&gil.mutex)
			return !idle.armed
		}) {
			t.Fatal("the collector does not stop")
		}
	}

	stops()
	idle.watch.Store(false) // as if the program had nothing open
	fs.enqueue(interp, queued)
	save := PyEval_SaveThread(g.ts)
	defer PyEval_RestoreThread(save)
	check("while a thread ran, which waits then without a look at the queue")

	waits, closes := waitsIn("sync.Mutex.Lock", "(*idleCollector).tick"), waitsIn("sync.Mutex.Lock", "(*idleCollector).closeNative")
	for looked := false; !looked; {
		MUTEX_LOCK(&gil.mutex)
		idle.watch.Store(true)
		idle.opened.Store(true)
		if !idle.armed {
			idle.arm()
		}
		n := idle.collections.Load()
		comes := comesTrue(waits)
		if looked = idle.collections.Load() > n && !closes(); looked {
			fs.mu.Lock() // as enqueue, whose idle_queue comes first
			fs.queue = append(fs.queue, queued)
			fs.nqueued.Add(1)
			fs.added.Add(1)
			fs.mu.Unlock()
		}
		MUTEX_UNLOCK(&gil.mutex)
		if !comes {
			t.Fatal("the collector does not come")
		}
	}
	check("when the collector has looked at the queue and is about to stop")

	fs.enqueue(interp, finQueued{o: closed, late: true})
	stops()
	fs.enqueue(interp, queued)
	check("after another one that has to wait for a thread")
}

// TestDroppedIdleShared checks that a run without signals, all of whose threads wait,
// looks no more after a collection of another cause that found nothing of its own, and
// that none from before the program ran again, or before something was closed, counts
// for that.
func TestDroppedIdleShared(t *testing.T) {
	defer setIdleBudget(collectBudget{left: -1000 * time.Hour, at: time.Now()})()
	g := newGILTest(t)
	if err := g.run(g.ts, "import socket\na, b = socket.socketpair()"); err != "" {
		t.Fatal(err)
	}
	stop := meanwhile(collectGoGarbage)
	for _, hold := range []string{"pass", "for _ in range(3): a, a.held = Holder(), a"} {
		if err := g.run(g.ts, droppedWait(hold)); err != "" {
			t.Errorf("%s: %s", hold, err)
		}
	}
	stop()

	// A collector whose timer does nothing: the test calls tick.
	interp := g.ts.interp
	gil, fs := interp.ceval.gil, &interp.fin
	c := &idleCollector{tstate: g.ts, timer: time.AfterFunc(time.Hour, func() {})}
	idle_stop(g.ts)
	MUTEX_LOCK(&gil.mutex)
	gil.idle = c
	MUTEX_UNLOCK(&gil.mutex)
	tick := func() (armed, swept bool) {
		MUTEX_LOCK(&gil.mutex)
		c.armed, c.next = true, time.Time{}
		MUTEX_UNLOCK(&gil.mutex)
		c.tick(gil)
		MUTEX_LOCK(&gil.mutex)
		defer MUTEX_UNLOCK(&gil.mutex)
		return c.armed, c.swept.drops == c.drops && c.swept.added == fs.added.Load()
	}
	goesOn := func(when string) {
		t.Helper()
		if !comesTrue(func() bool { armed, swept := tick(); return !armed || swept }) {
			t.Fatalf("%s: the registers are not dropped", when)
		}
		if armed, _ := tick(); !armed {
			t.Errorf("%s: the collector stops without a collection", when)
		}
	}
	stops := func(when string) {
		t.Helper()
		if !comesTrue(func() bool { // the first ones can find something
			collectGoGarbage()
			armed, _ := tick()
			return !armed
		}) {
			t.Fatalf("%s: the collector goes on after a collection", when)
		}
	}
	collectGoGarbage()
	save := PyEval_SaveThread(g.ts)
	goesOn("after a collection from before the wait")
	stops("in the wait")
	PyEval_RestoreThread(save)
	save = PyEval_SaveThread(g.ts)
	goesOn("in the next wait")
	stops("in the next wait")
	fs.enqueue(interp, finQueued{action: func(ts *ThreadState) {}, runs: actionNative})
	goesOn("after something was closed")
	stops("after something was closed")
	PyEval_RestoreThread(save)
	if n := c.collections.Load(); n != 0 {
		t.Errorf("%d collections of its own", n)
	}
}

// TestDroppedIdleBudget checks that a collection of another cause finds what a run
// without signals waits for while the budget allows it none of its own.
func TestDroppedIdleBudget(t *testing.T) {
	g := newGILTest(t)
	idle := g.ts.interp.ceval.gil.idle
	before := idle.collections.Load()
	defer setIdleBudget(collectBudget{left: -1000 * time.Hour, at: time.Now()})()
	stop := meanwhile(runtime.GC)
	err := g.run(g.ts, droppedWait("pass"))
	stop()
	if err != "" {
		t.Error(err)
	}
	if n := idle.collections.Load() - before; n != 0 {
		t.Errorf("%d collections of its own", n)
	}
}

// TestDroppedHolderKeptBefore checks that a program sees what it has written
// through an object of a Python class that was a variable, or that another one
// hid, when the last collection ran, also when the budget is used up.
func TestDroppedHolderKeptBefore(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	fs.lookups = collectBudget{left: -time.Hour, at: time.Now()}
	before := fs.collections
	if err := g.run(g.ts, droppedPrelude+`
import gzip, io
out = []
def size(name):
    with gzip.open(P(name)) as f:
        try: return len(f.read())
        except EOFError: return -1
for i in range(1, 4):
    a = gzip.open(P("a"), "wb"); b = gzip.open(P("b"), "wb")
    a.write(b"a" * i); b.write(b"b" * i)
    del a; out.append(size("a"))
    del b; out.append(size("b"))
class App: pass
app = App(); buf = io.BytesIO()
old = gzip.GzipFile(fileobj=buf, mode="wb"); old.write(b"old")
app.new = gzip.GzipFile(fileobj=buf, mode="wb")
n = len(buf.getvalue()); del old; out.append(len(buf.getvalue()) > n)
app.all = [gzip.GzipFile(fileobj=io.BytesIO(), mode="wb") for _ in range(100)]
`); err != "" {
		t.Fatal(err)
	}
	if got, want := reprOf(t, g.ts, g.get("out")), "[1, 1, 2, 2, 3, 3, True]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if n := fs.collections - before; n > 20 {
		t.Errorf("%d collections, want one or two for each object", n)
	}
	// Those that the program keeps cost one collection each, and no more.
	const look = "for _ in range(3):\n    for f in app.all: f.fileobj.getvalue()\n"
	before = fs.collections
	if err := g.run(g.ts, look); err != "" {
		t.Fatal(err)
	}
	if n := fs.collections - before; n > 110 {
		t.Errorf("%d collections for 100 objects", n)
	}
	if n := len(fs.kept); n > 256 {
		t.Errorf("%d numbers are kept", n)
	}
	if err := g.run(g.ts, "app.new.close()\nfor f in app.all: f.close()\nshutil.rmtree(D)\n"); err != "" {
		t.Error(err)
	}
}

// TestDroppedFinalizerBlocks checks that a finalizer of the host that never ends
// holds up the first look only, also when cleanups go on.
func TestDroppedFinalizerBlocks(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	started, end := make(chan struct{}), make(chan struct{})
	runtime.SetFinalizer(&struct{ p *int }{}, func(any) { close(started); <-end })
	runtime.GC()
	<-started
	defer waitGoFinalizers(time.Minute)
	defer close(end)
	// One that waits in the queue counts as not run.
	runtime.SetFinalizer(&struct{ p *int }{}, func(any) {})
	runtime.GC()
	fs.finalizersWait()
	fs.goMax = time.Hour // for one that waits from now on
	for range 3 {
		ran := make(chan struct{})
		runtime.AddCleanup(&struct{ p *int }{}, func(c chan struct{}) { close(c) }, ran)
		runtime.GC()
		<-ran
		returns(t, func() { fs.finalizersWait() })
	}
}

// TestDroppedFinalizerWaitsForReader checks that a thread that reads files while
// a finalizer in another thread waits for a lock that it has does not wait for
// that finalizer again and again: each wait in vain makes the next one shorter.
func TestDroppedFinalizerWaitsForReader(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	fs.othersMax = 160 * time.Millisecond
	var next []patience
	g.def("look", func(ts *ThreadState) Value {
		call, _ := neededElsewhere(ts, func(*Object) bool { return true })
		next = append(next, fs.waitForOthers(ts, call.n))
		return Py_None
	})
	if err := g.run(g.ts, droppedPrelude+`
import gc, gzip, threading
lock = threading.Lock(); inside = threading.Event()
class G(gzip.GzipFile):
    def __del__(self):
        inside.set()
        with lock: pass
        super().__del__()
def drop():
    g = G(P("a"), "wb"); g.write(b"text"); del g
    gc.collect()
with lock:
    thread = threading.Thread(target=drop); thread.start()
    inside.wait(); look()
    for i in range(3): read("a"); look()
thread.join()
with gzip.open(P("a")) as f: assert f.read() == b"text"
shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
	if first := next[0]; first.limit != 160*time.Millisecond || first.turns != 0 {
		t.Errorf("the first wait: %v, after %d looks", first.limit, first.turns)
	}
	if last := next[3]; last.limit != 10*time.Millisecond || last.turns != patienceTurns-patienceTurns>>4 {
		t.Errorf("a wait after three reads: %v, after %d looks", last.limit, last.turns)
	}
}

// TestDroppedFinalizersNeedEachOther: two threads each run the finalizer of an
// object with a file, and each reads the file that the object of the other one
// still writes. Neither waits for the other to end, for which it would have an hour.
// Either finalizer can be the first, as Go reports the objects in any order.
func TestDroppedFinalizersNeedEachOther(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	src := droppedPrelude + `
import gc, threading
class Holds:
    def __init__(self, name, other): self.f = open(P(name), "w"); self.f.write("data"); self.other = other
    def __del__(self):
        if not threads:
            # The thread runs the finalizer of the other one, as it reads its file.
            thread = threading.Thread(target=read, args=(self.other,)); threads.append(thread); thread.start()
        both.wait(); read(self.other); looked.append(self.other)
def drop(): a = Holds("a", "b"); b = Holds("b", "a")
both, looked, threads = threading.Barrier(2), [], []
drop(); gc.collect(); threads[0].join()
assert sorted(looked) == ["a", "b"], looked
shutil.rmtree(D)
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// goCollects gives the test's program the function collected: Go has collected when it
// returns, and what it found is queued.
func (g *gilTest) goCollects() {
	g.def("collected", func(ts *ThreadState) Value {
		python_sweep_all_frames(ts)
		collectGoGarbage()
		return PyBool_FromLong(waitGoFinalizers(time.Minute))
	})
}

// finalizesElsewhere gives the test's program the functions main_waits and
// finalizer_runs. The first returns once the main thread is in the second, which
// returns when another thread runs the finalizer of an object of the type with the given
// name. The main thread runs no Python code in between, and so none of the finalizers.
func (g *gilTest) finalizesElsewhere(name string) {
	waits := make(chan struct{})
	detached := func(ts *ThreadState, f func()) {
		save := PyEval_SaveThread(ts)
		f()
		PyEval_RestoreThread(save)
	}
	g.def("main_waits", func(ts *ThreadState) Value {
		detached(ts, func() { <-waits })
		return Py_None
	})
	g.def("finalizer_runs", func(ts *ThreadState) Value {
		detached(ts, func() { waits <- struct{}{} })
		if !comesTrue(func() bool {
			runs := finalizing(ts, func(o *Object) bool { return o.ObType.TpName == name })
			detached(ts, func() { time.Sleep(time.Millisecond) })
			return runs
		}) {
			g.t.Errorf("no thread runs the finalizer of a %s", name)
		}
		return Py_None
	})
}

// TestDroppedTakenByWalk: a thread takes the finalizers that run no Python code off
// the queue, and the first waits for the reader of a pipe. Another thread that reads the
// file of the next one runs that itself, and does not wait for it, for which it would
// have an hour.
func TestDroppedTakenByWalk(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	g.goCollects()
	g.finalizesElsewhere("_io.BufferedWriter") // not here, where its reader is
	src := droppedPrelude + `
import gc, select, threading, weakref
r, w = os.pipe(); refs = []
def drop():
    full = open(w, "wb", 1 << 20); full.write(b"p" * 200000); f = open(P("a"), "w"); f.write("data")
    refs.extend([weakref.ref(full), weakref.ref(f)])
class Outer:
    def __del__(self):
        # What it drops stays in the queue until it looks for a file.
        drop()
        while any(ref() is not None for ref in refs): collected()
        os.path.getsize(P("a"))
def run(): main_waits(); Outer(); gc.collect()
thread = threading.Thread(target=run); thread.start(); finalizer_runs()
select.select([r], [], []) # the finalizer of full has begun, and waits
got = read("a"); n = 0
while n < 200000: n += len(os.read(r, 100000))
thread.join(); os.close(r); shutil.rmtree(D)
assert got == b"data", got
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedStreamInUse: a thread finalizes one of two dropped file objects over one
// stream, and its write waits for the reader of a pipe. No other thread finalizes the
// other one meanwhile, which would close the stream.
func TestDroppedStreamInUse(t *testing.T) {
	g := newGILTest(t)
	g.finalizesElsewhere("_io.BufferedWriter")
	src := droppedPrelude + `
import gc, io, select, threading
r, w = os.pipe()
def drop():
    raw = io.FileIO(w, "w"); full = io.BufferedWriter(raw, 1 << 20); full.write(b"p" * 200000)
    io.BufferedWriter(raw)
def run(): main_waits(); drop(); gc.collect()
keep = open(P("a"), "w"); keep.write("text")
thread = threading.Thread(target=run); thread.start(); finalizer_runs()
select.select([r], [], []) # the finalizer has begun, and waits
os.path.getsize(P("a")); n = 0
while data := os.read(r, 100000): n += len(data)
thread.join(); os.close(r); keep.close(); shutil.rmtree(D)
assert n == 200000, n
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedLookLeavesOthers: a thread that reads a file runs the finalizers in Python
// code that have to write to it, and not the slow one before them, also while another
// thread runs a third, which ends after the reads.
func TestDroppedLookLeavesOthers(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	g.finalizesElsewhere("Slow")
	src := droppedPrelude + `
import gc, threading
begun, end = threading.Event(), threading.Event(); where = []
class Slow:
    def __del__(self):
        where.append(threading.get_ident()); begun.set()
        if where[-1] == thread.ident: end.wait()
class Holds:
    def __init__(self, f): self.f = f
    def __del__(self): self.f.close()
class Outer:
    def __init__(self, inner): self.inner = inner
    def __del__(self): pass
def drop():
    a, b = Slow(), Slow(); f = open(P("a"), "w"); f.write("data"); g = open(P("b"), "w"); g.write("more")
    c, d = Holds(f), Outer([Holds(g)])
def run(): main_waits(); drop(); gc.collect()
thread = threading.Thread(target=run); thread.start(); finalizer_runs(); begun.wait()
got = read("a"), read("b"); before = list(where)
end.set(); thread.join(); shutil.rmtree(D)
assert got == (b"data", b"more"), got
assert before == [thread.ident], (before, thread.ident)
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedLookWaitsForNeeded: a thread that reads a file does not wait for a
// finalizer in another thread that has nothing to do with it, for which it would have an
// hour, and which ends after the read. The file had a TextIOWrapper that was detached
// and dropped.
func TestDroppedLookWaitsForNeeded(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	g.finalizesElsewhere("Slow")
	src := droppedPrelude + `
import gc, io, threading
end = threading.Event()
class Slow:
    def __del__(self): end.wait()
def drop(): Slow()
def run(): main_waits(); drop(); gc.collect()
def detach(f): io.TextIOWrapper(f).detach()
f = open(P("a"), "wb"); detach(f); f.write(b"data"); f.flush(); gc.collect()
thread = threading.Thread(target=run); thread.start(); finalizer_runs()
got = read("a"); end.set(); thread.join(); f.close(); shutil.rmtree(D)
assert got == b"data", got
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedBehindSlowFinalizer: while a thread runs a finalizer that does not end, a
// file object that another thread drops is closed at a safe point.
func TestDroppedBehindSlowFinalizer(t *testing.T) {
	g := newGILTest(t)
	g.finalizesElsewhere("Slow")
	src := `
import gc, os, select, threading
end = threading.Event()
class Slow:
    def __del__(self): end.wait()
def drop(): Slow()
def run(): main_waits(); drop(); gc.collect()
thread = threading.Thread(target=run); thread.start(); finalizer_runs()
r, w = os.pipe()
def write(): open(w, "wb").write(b"data")
write()
while not select.select([r], [], [], 0)[0]: [[] for _ in range(10000)]
end.set(); thread.join(); os.close(r)
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedSlowFinalizersShared: a thread that ran a slow finalizer for a thread
// that is gone leaves the next one to another thread. If one thread ran all of them, it
// would take two and a half minutes.
func TestDroppedSlowFinalizersShared(t *testing.T) {
	g := newGILTest(t)
	src := `
import threading, time
ran, objs = [], []
class Slow:
    def __del__(self):
        if len(set(ran)) < 2: ran.append(threading.get_ident()); time.sleep(0.03)
def make(): objs.extend([Slow() for _ in range(5000)])
def work():
    while len(set(ran)) < 2: [[] for _ in range(1000)]
maker = threading.Thread(target=make); maker.start(); maker.join()
threads = [threading.Thread(target=work) for _ in range(2)]
for t in threads: t.start()
objs.clear()
for t in threads: t.join()
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedPipeReadDoesNotWait reads what another thread writes to a pipe while
// the finalizer of a dropped file object waits for the reader of another pipe. The
// data comes before the read, or once the read waits for the finalizer to end, for
// which it would have an hour.
func TestDroppedPipeReadDoesNotWait(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	g.def("waits", func(*ThreadState) Value { return PyBool_FromLong(g.ts.waitsFor != nil) })
	src := droppedPrelude + `
import gc, select, threading, time
def late(before):
    r, w = os.pipe(); r2, w2 = os.pipe()
    def drop():
        full = open(w, "wb", 1 << 20); full.write(b"p" * 200000); del full
        gc.collect()
    def write():
        while not (before or waits()): time.sleep(0.001)
        os.write(w2, b"data")
    thread = threading.Thread(target=drop); thread.start()
    select.select([r], [], []); got = 0 # the finalizer has begun, and waits
    other = threading.Thread(target=write); other.start()
    if before: other.join()
    data = os.read(r2, 10)
    while got < 200000: got += len(os.read(r, 100000))
    thread.join(); other.join()
    for fd in r, r2, w2: os.close(fd)
    assert (data, got) == (b"data", 200000), (data, got)
for before in True, False, False: late(before)
shutil.rmtree(D)
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedBurst drops many file objects at once: the finalizer of each looks
// for others, and must not go through the whole queue for that.
func TestDroppedBurst(t *testing.T) {
	g := newGILTest(t)
	before := g.ts.interp.fin.walks
	if err := g.run(g.ts, `
import gc, io
files = [io.BufferedWriter(io.BytesIO()) for _ in range(2000)]
del files; gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	if n := g.ts.interp.fin.walks - before; n > 200 {
		t.Errorf("%d walks through the queue for 2000 objects", n)
	}
}

// TestDroppedBurstWrites drops many objects whose __del__ writes a line to one file:
// a write must not go through the whole queue of the others, neither from __del__ nor
// from what the message about its exception writes.
func TestDroppedBurstWrites(t *testing.T) {
	for _, body := range []string{`f.write("x\n")`, `raise ValueError`} {
		g := newGILTest(t)
		if err := g.run(g.ts, `
import gc, os, sys
f = sys.stderr = open(os.devnull, "w", 1)
class A:
    def __del__(self): `+body+`
objects = [A() for _ in range(2000)]
`); err != "" {
			t.Fatal(err)
		}
		before := g.ts.interp.fin.walks
		if err := g.run(g.ts, "del objects; gc.collect()"); err != "" {
			t.Fatal(err)
		}
		if n := g.ts.interp.fin.walks - before; n > 200 {
			t.Errorf("%s: %d walks through the queue for 2000 objects", body, n)
		}
	}
}

// TestDroppedBurstNotNested: the finalizers of many dropped files run one after the
// other, and not each in the one before it.
func TestDroppedBurstNotNested(t *testing.T) {
	g := newGILTest(t)
	// No collection by itself finds a part of the files, which the program would
	// finalize where it is.
	percent := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(percent)
	if err := g.run(g.ts, droppedPrelude+`
import gc
gc.collect()
def drop():
    for i in range(50): open(P(str(i)), "w").write("x")
drop()
`); err != "" {
		t.Fatal(err)
	}
	fs := &g.ts.interp.fin
	if !comesTrue(func() bool {
		python_sweep_all_frames(g.ts)
		collectGoGarbage()
		return fs.finalizerQueueLen() >= 50
	}) {
		t.Fatal("the collector has not found the file objects")
	}
	depth := 0
	fs.enqueue(g.ts.interp, finQueued{seq: 1 << 62, runs: actionNative, action: func(ts *ThreadState) { depth = ts.finalizers }})
	runPendingFinalizers(g.ts)
	if depth == 0 || depth > 2 {
		t.Errorf("the last of 51 finalizers runs in %d others", depth-1)
	}
	if err := g.run(g.ts, "assert all(read(str(i)) == b'x' for i in range(50)); shutil.rmtree(D)"); err != "" {
		t.Error(err)
	}
}

// TestDroppedFileOverUsedBuffer: a dropped file object over a buffered file that
// another thread is using is closed at the next look of a call of a file after the
// thread is done, though nothing else has come to the queue.
func TestDroppedFileOverUsedBuffer(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, droppedPrelude+`
import gc, io
raw = open(P("a"), "wb"); gc.collect()
def drop(): io.TextIOWrapper(raw).write("text")
drop()
`); err != "" {
		t.Fatal(err)
	}
	fs := &g.ts.interp.fin
	raw := cast[buffered](g.get("raw").O)
	raw.owner = 99 // as in a write of another thread
	for deadline := time.Now().Add(60 * time.Second); fs.finalizerQueueLen() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the collector has not found the file object")
		}
		python_sweep_all_frames(g.ts)
		collectGoGarbage()
	}
	for range 2 {
		if n := fs.runQueueNative(g.ts); n != 0 {
			t.Fatalf("%d finalizers while the buffer is in use", n)
		}
	}
	raw.owner = 0
	if n := fs.runQueueNative(g.ts); n != 1 {
		t.Errorf("%d finalizers after that", n)
	}
	if err := g.run(g.ts, "assert read('a') == b'text'; shutil.rmtree(D)"); err != "" {
		t.Error(err)
	}
}

// TestDroppedLongText: a text that a dropped file object holds is read at once, also
// when it is longer than the buffer of the file.
func TestDroppedLongText(t *testing.T) {
	g := newGILTest(t)
	g.must(fmt.Sprintf("path = %q", filepath.Join(t.TempDir(), "file")))
	g.must(`
for i in range(200):
    text = "x" * (60 + i)
    open(path, "w", buffering=64).write(text)
    with open(path, "rb") as f: got = len(f.read())
    assert got == len(text), (i, got, len(text))
`)
}

// TestFlushKeepsLongText: such a text stays in the file object when it cannot be
// written, for the next flush.
func TestFlushKeepsLongText(t *testing.T) {
	g := newGILTest(t)
	g.must(fmt.Sprintf("path = %q", filepath.Join(t.TempDir(), "file")))
	g.must(`
import io, os
open(path, "w").close()
fd = os.open(path, os.O_RDONLY)
raw = io.FileIO(fd, "w"); file = io.TextIOWrapper(io.BufferedWriter(raw, 64))
text = "x" * 100; file.write(text)
`)
	w := writerOf(g.get("raw"))
	if w == nil || !w.flushable(g.ts) {
		t.Fatal("no file object that flush can write")
	}
	if w.flush(g.ts) {
		t.Error("flush has written to a descriptor that is open for reading only")
	}
	g.must(`
other = os.open(path, os.O_WRONLY); os.dup2(other, fd); os.close(other)
file.close()
assert open(path).read() == text
`)
}
