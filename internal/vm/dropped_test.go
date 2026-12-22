//go:build darwin || linux

package vm

import "testing"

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
    kept = []
    show("kept", lambda: kept.append(open(p)))
    kept.clear()
    show("again", lambda: open(p).read())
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
