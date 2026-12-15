package vm

import (
	"strings"
	"testing"
)

// The finalizers of the generators, coroutines, files and sockets (PEP 442's
// tp_finalize of the built-in types), compared with CPython's. Programs
// drop an object in a function, as the frame of a module keeps the values of
// its temporaries a little longer than CPython's reference counts would.

// TestFinalizeGeneratorSameAsCPython: a generator dropped while it is
// suspended in a try or a with is closed: its finally and __exit__ run.
func TestFinalizeGeneratorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
def g():
    try:
        yield 1
        yield 2
    finally:
        print("gen finally")
def drop():
    x = g()
    next(x)
drop()
gc.collect()
print("after drop")
# not started, finished and exhausted generators do not run their finally
def drop_unstarted():
    x = g()
def drop_done():
    x = g()
    list(x)
drop_unstarted()
gc.collect()
print("unstarted done")
drop_done()
gc.collect()
print("exhausted done")
# a with
class CM:
    def __enter__(self): print("enter"); return self
    def __exit__(self, *a): print("exit", a[0].__name__ if a[0] else None)
def w():
    with CM():
        yield 1
def drop_w():
    x = w()
    next(x)
drop_w()
gc.collect()
print("with done")
# an except clause, an else and a nested try
def e():
    try:
        try:
            yield 1
        except GeneratorExit:
            print("caught GeneratorExit")
            raise
    finally:
        print("outer finally")
def drop_e():
    x = e()
    next(x)
drop_e()
gc.collect()
print("end")
`)
}

// TestFinalizeGeneratorOnceSameAsCPython: the finalizer of a generator runs
// once, and an exception in it goes to sys.unraisablehook.
func TestFinalizeGeneratorOnceSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
seen = []
sys.unraisablehook = lambda u: seen.append((u.exc_type.__name__, str(u.exc_value), u.err_msg.split(" <")[0]))
def bad():
    try:
        yield 1
    finally:
        raise ValueError("in finally")
def ignore():
    try:
        yield 1
    except GeneratorExit:
        yield 2
def drop(f):
    x = f()
    next(x)
drop(bad)
gc.collect()
print(seen)
drop(ignore)
gc.collect()
print(seen[1:])
# closed explicitly, then dropped: the finally ran once
count = []
def counted():
    try:
        yield 1
    finally:
        count.append(1)
def explicit():
    x = counted()
    next(x)
    x.close()
explicit()
gc.collect()
print(count)
# resurrected by its finally: the generator is not finalized twice
keep = []
def resurrect():
    me = yield
    try:
        yield 1
    finally:
        keep.append(me)
def drop_resurrect():
    x = resurrect()
    next(x)
    x.send(x)
    next(x)
drop_resurrect()
gc.collect()
print(len(keep), keep[0].gi_frame is None)
`)
}

// TestFinalizeGeneratorDelegationSameAsCPython: closing a generator closes
// the generator it delegates to by yield from.
func TestFinalizeGeneratorDelegationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
def inner():
    try:
        yield 1
    finally:
        print("inner finally")
def outer():
    try:
        yield from inner()
    finally:
        print("outer finally")
def drop():
    x = outer()
    next(x)
drop()
gc.collect()
print("end")
`)
}

// TestFinalizeCoroutineSameAsCPython: a coroutine dropped while it awaits in
// a try or a with is closed.
func TestFinalizeCoroutineSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, types
@types.coroutine
def suspend():
    yield
async def coro():
    try:
        await suspend()
    finally:
        print("coroutine finally")
async def acm():
    class CM:
        async def __aenter__(self): print("aenter")
        async def __aexit__(self, *a): print("aexit", a[0].__name__ if a[0] else None)
    async with CM():
        await suspend()
def drop(f):
    c = f()
    c.send(None)
drop(coro)
gc.collect()
print("after coro")
drop(acm)
gc.collect()
print("end")
`)
	// A coroutine that was never awaited warns, when its code awaits in a
	// try.
	checkSameAsCPython(t, `
import gc, warnings
warnings.simplefilter("always")
warnings.showwarning = lambda m, c, f, l, file=None, line=None: print(c.__name__, m)
async def coro():
    try:
        await coro2()
    finally:
        pass
async def coro2(): pass
def drop():
    coro()
drop()
gc.collect()
print("end")
`)
}

// TestFinalizeAsyncGeneratorSameAsCPython: the finalizer hook of
// sys.set_asyncgen_hooks is called for an async generator that is dropped
// suspended, and without one the generator is closed.
func TestFinalizeAsyncGeneratorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
log = []
def firstiter(agen): log.append(("firstiter", agen.__name__))
def finalizer(agen):
    log.append(("finalizer", agen.__name__))
sys.set_asyncgen_hooks(firstiter, finalizer)
async def agen():
    try:
        yield 1
        yield 2
    finally:
        log.append("agen finally")
def drop():
    a = agen()
    try:
        a.asend(None).send(None)
    except StopIteration as e:
        log.append(("yielded", e.value))
drop()
gc.collect()
print(log)
# the hooks are per generator: one made before the hook was set has none
sys.set_asyncgen_hooks(None, None)
log.clear()
def drop2():
    a = agen()
    try:
        a.asend(None).send(None)
    except StopIteration as e:
        log.append(("yielded", e.value))
drop2()
gc.collect()
print(log)
`)
}

// TestFinalizeGeneratorAtExitSameAsCPython: a suspended generator that the
// program still holds is closed when the interpreter exits.
func TestFinalizeGeneratorAtExitSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def g():
    try:
        yield 1
    finally:
        print("gen finally")
x = g()
next(x)
print("end of main")
`)
	checkSameAsCPython(t, `
import types
@types.coroutine
def suspend():
    yield
async def coro():
    try:
        await suspend()
    finally:
        print("coroutine finally")
c = coro()
c.send(None)
print("end of main")
`)
}

// finalizerWarnings is the prologue of the programs that print the warnings
// they get.
const finalizerWarnings = `
import gc, warnings, sys
warnings.simplefilter("always")
warnings.showwarning = lambda m, c, f, l, file=None, line=None: print(c.__name__, str(m)[:40])
def read(path, mode="r"):
    with open(path, mode) as f:
        print(f.read())
`

// TestFinalizeFileResourceWarningSameAsCPython: a file dropped unclosed is
// closed and warned about, and its data is written.
func TestFinalizeFileResourceWarningSameAsCPython(t *testing.T) {
	for name, src := range map[string]string{
		"text": `
def drop(path):
    f = open(path, "w")
    f.write("data")
drop(PATH)
gc.collect()
read(PATH)
`,
		"binary": `
def drop(path):
    f = open(path, "wb")
    f.write(b"data")
drop(PATH)
gc.collect()
read(PATH, "rb")
`,
		"raw": `
import io
def drop(path):
    f = io.FileIO(path, "w")
    f.write(b"raw")
drop(PATH)
gc.collect()
read(PATH, "rb")
`,
		"buffered": `
import io
def drop(path):
    f = io.BufferedWriter(io.FileIO(path, "w"))
    f.write(b"buffered")
drop(PATH)
gc.collect()
read(PATH, "rb")
`,
		"closed": `
def drop(path):
    f = open(path, "w")
    f.write("data")
    f.close()
drop(PATH)
gc.collect()
read(PATH)
`,
		"with": `
def drop(path):
    with open(path, "w") as f:
        f.write("data")
drop(PATH)
gc.collect()
read(PATH)
`,
		"read": `
def drop(path):
    open(path, "w").close()
    f = open(path)
    f.read()
drop(PATH)
gc.collect()
print("done")
`,
		"subclass": `
import io
class F(io.TextIOWrapper):
    def close(self):
        print("F.close")
        super().close()
def drop(path):
    f = F(io.FileIO(path, "w"))
    f.write("data")
drop(PATH)
gc.collect()
read(PATH)
`,
		"bytesio": `
import io
def drop():
    f = io.BytesIO(b"x")
    s = io.StringIO("y")
drop()
gc.collect()
print("done")
`,
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/f.txt"
			src := finalizerWarnings + strings.ReplaceAll(src, "PATH", "'"+path+"'")
			checkSameAsCPython(t, strings.ReplaceAll(src, path, "/tmp/orochi-finalize-test-file"))
		})
	}
}

// TestFinalizeFileErrorAsWarningSameAsCPython: under -W error::ResourceWarning
// the warning of an unclosed file becomes an exception that nobody can
// catch, which goes to sys.unraisablehook.
func TestFinalizeFileErrorAsWarningSameAsCPython(t *testing.T) {
	checkFlagsSameAsCPython(t, []string{"-W", "error::ResourceWarning"}, `
import gc, sys
sys.unraisablehook = lambda u: print("unraisable", u.exc_type.__name__, str(u.exc_value)[:40])
def drop():
    f = open("/dev/null")
drop()
gc.collect()
print("end")
`)
	checkFlagsSameAsCPython(t, []string{"-X", "dev"}, `
import gc, warnings
warnings.showwarning = lambda m, c, f, l, file=None, line=None: print(c.__name__, m)
def drop():
    f = open("/dev/null")
drop()
gc.collect()
print("end")
`)
}

// TestFinalizeSocketResourceWarningSameAsCPython: a socket dropped unclosed
// is closed and warned about.
func TestFinalizeSocketResourceWarningSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, finalizerWarnings+`
import socket
warnings.showwarning = lambda m, c, f, l, file=None, line=None: print(c.__name__, str(m)[:18])
def drop():
    s = socket.socket()
    return s.fileno() >= 0
r = drop()
gc.collect()
print(r)
def drop_closed():
    s = socket.socket()
    s.close()
drop_closed()
gc.collect()
print("end")
`)
}
