package vm

import (
	"bytes"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestCodeRichcompareSameAsCPython compares code objects as code_richcompare
// does, and checks that equal code objects hash alike.
func TestCodeRichcompareSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
CodeType = type(compile('', '', 'exec'))

def fcode(src, filename='a.py'):
    # The first code object in the constants of src's module.
    for c in compile(src, filename, 'exec').co_consts:
        if type(c) is CodeType:
            return c

pairs = [
    ('def f(): return 1', 'def f(): return 1'),
    ('def f(): return 1', 'def g(): return 1'),
    ('def f(): return 1.5', 'def f(): return 1.5'),
    ('def f(): return 1.5', 'def f(): return 2.5'),
    ('def f(): return 1', 'def f(): return 1.0'),
    ('def f(): return 1', 'def f(): return True'),
    ('def f(): return 0.0', 'def f(): return -0.0'),
    ('def f(): return 0j', 'def f(): return -0j'),
    ('def f(): return 2.5j', 'def f(): return 2.5j'),
    ('def f(): return (1, 2)', 'def f(): return (1, 2)'),
    ('def f(): return (1, 2)', 'def f(): return (1, 2.0)'),
    ('def f(): return (0.0,)', 'def f(): return (-0.0,)'),
    ('def f(x): return x in {1, 2}', 'def f(x): return x in {1, 2.0}'),
    ("def f(): return b'a'", "def f(): return 'a'"),
    ("def f(): return 'a'", "def f(): return 'a'"),
    ('def f(): return 10**30', 'def f(): return 10**30 + 1'),
    ('def f(a): return a[1:2:3]', 'def f(a): return a[1:2:3]'),
    ('def f(a): return a[1:2:3]', 'def f(a): return a[1:2:4]'),
    ('def f(): return 1', '\ndef f(): return 1'),
    ('def f(): return 1', 'def f():  return 1'),
    ('def f(a): return 1', 'def f(b): return 1'),
    ('def f(a, /): return 1', 'def f(a): return 1'),
    ('def f(*, a): return 1', 'def f(a): return 1'),
    ('def f(): return x', 'def f(): return y'),
    ('def f(): yield 1', 'async def f(): return 1'),
    ('def f():\n "doc"\n return 1', 'def f():\n return 1'),
    ('def f():\n def g(): return 1\n return g', 'def f():\n def g(): return 1\n return g'),
    ('def f():\n def g(): return 1\n return g', 'def f():\n def g(): return 2\n return g'),
    ('def f():\n try:\n  g()\n except E:\n  pass', 'def f():\n try:\n  g()\n except E:\n  pass'),
    ('def f():\n try:\n  g()\n except:\n  pass', 'def f():\n g()'),
]
for a_src, b_src in pairs:
    a, b = fcode(a_src), fcode(b_src)
    eq = a == b
    print(repr(a_src), repr(b_src), eq, a != b, eq == (hash(a) == hash(b)) if eq else '-')

# The file name is not compared.
print(fcode('def f(): return 1', 'a.py') == fcode('def f(): return 1', 'b.py'))
# Code objects compare only with code objects, and do not order.
co = fcode('def f(): return 1')
print(co == co, co != co, co == 1, co != 1, 1 == co, co == None)
try:
    co < co
except TypeError as e:
    print('TypeError', e)
# Equal code objects are one key.
print(len({fcode('def f(): return 1') for _ in range(3)}))
print(len({fcode('def f(): return %d' % i) for i in range(3)}))
d = {co: 1}
print(d[fcode('def f(): return 1')])
`)
}

// TestCodeMarshalRoundTripSameAsCPython checks that the code objects that
// marshal reads back compare equal to those it wrote, and hash alike. The
// sources go into the program as strconv.Quote quotes them, which is a
// Python str literal of a valid UTF-8 string.
func TestCodeMarshalRoundTripSameAsCPython(t *testing.T) {
	var sources strings.Builder
	sources.WriteString("sources = [\n")
	sources.WriteString("    " + strconv.Quote(marshalCodeSource) + ",\n")
	for name, src := range marshalTestSources(t) {
		if name != "<marshal>" {
			sources.WriteString("    " + strconv.Quote(src) + ",\n")
		}
	}
	sources.WriteString("]\n")
	checkSameAsCPython(t, sources.String()+`
import marshal
CodeType = type(compile('', '', 'exec'))

def walk(co):
    yield co
    for c in co.co_consts:
        if type(c) is CodeType:
            yield from walk(c)

for version in range(marshal.version + 1):
    unequal = []
    for i, src in enumerate(sources):
        for co in walk(compile(src, 'm%d.py' % i, 'exec')):
            try:
                data = marshal.dumps(co, version)
            except ValueError:
                # slices need version 5
                continue
            back = marshal.loads(data)
            if not (back == co and not back != co and hash(back) == hash(co)):
                unequal.append(co.co_qualname)
    print(version, unequal)
`)
}

// codeMergeSource is a module whose functions the compilers of CPython and
// orochi make with the same constants, names and local variables, in
// pairs of equal ones.
const codeMergeSource = `
def f1(): return 1.5
def f2(): return 1.5
def f3(): return "hello world"
def f4(): return "hello world"
def f8(): return b'xy'
def f9(): return b'xy'
def fa(): return 'a b'
def fb(): return b'a b'
def fc(x): return x.attr
def fd(x): return x.attr
def fe(x, y): return x.attr
def ff(x, y): return y.attr
def fg(): return 1000000000000000000000000000000
def fh(): return 1000000000000000000000000000000
def fi(a, *, b): return a.b(b, c=a)
def fj(a, *, b): return a.c(b, c=a)
def fm(): return 2.5j
def fn(): return 2.5j
def fr(): return None
def fs(): pass
`

// marshalTokensSource defines tokens(data), which lists the objects of the
// marshal data data, as lines: an object's type code (with ! for
// FLAG_REF) and its value, a reference as r and the object it refers to.
// The fields co_code, co_linetable and co_exceptiontable, whose bytes are
// orochi's own, are left out.
const marshalTokensSource = `
import marshal

NULL = object()

def tokens(data):
    pos = 0
    refs = []
    out = []
    def take(n):
        nonlocal pos
        b = data[pos:pos + n]
        pos += n
        return b
    def long():
        return int.from_bytes(take(4), 'little', signed=True)
    def obj(own=False):
        code = take(1)[0]
        flag = '!' if code & 0x80 else ''
        t = chr(code & 0x7f)
        if flag:
            idx = len(refs)
            refs.append(None)
        if t == '0':
            return NULL
        if t == 'N': v = None
        elif t == 'F': v = False
        elif t == 'T': v = True
        elif t == 'S': v = StopIteration
        elif t == '.': v = ...
        elif t == 'i': v = long()
        elif t == 'l':
            n = long()
            raw = take(2 * abs(n))
            digits = [int.from_bytes(raw[i:i + 2], 'little') for i in range(0, len(raw), 2)]
            v = sum(d << (15 * i) for i, d in enumerate(digits)) * (1 if n >= 0 else -1)
        elif t == 'g': v = ('float', take(8).hex())
        elif t == 'y': v = ('complex', take(16).hex())
        elif t in 'zZ': v = take(take(1)[0]).decode('latin-1')
        elif t in 'aA': v = take(long()).decode('latin-1')
        elif t in 'ut': v = take(long()).decode('utf-8', 'surrogatepass')
        elif t == 's': v = take(long())
        elif t == ')': v = tuple(obj() for _ in range(take(1)[0]))
        elif t == '(': v = tuple(obj() for _ in range(long()))
        elif t == '[': v = [obj() for _ in range(long())]
        elif t in '<>':
            items = [obj() for _ in range(long())]
            v = frozenset(items) if t == '>' else set(items)
        elif t == '{':
            v = {}
            while (k := obj()) is not NULL:
                v[k] = obj()
        elif t == ':': v = slice(obj(), obj(), obj())
        elif t == 'r':
            v = refs[long()]
            if not own:
                out.append('r ' + repr(v))
            return v
        elif t == 'c':
            out.append('c' + flag)
            for _ in range(5):
                long()
            obj(True)
            v = ('code', obj(), obj(), obj(), obj(), obj(), obj(), obj())
            long()
            obj(True)
            obj(True)
            if flag:
                refs[idx] = v
            return v
        else:
            raise ValueError(t)
        if not own:
            out.append(t + flag + ' ' + repr(v))
        if flag:
            refs[idx] = v
        return v
    obj()
    return out
`

// TestCodeConstantsMergedSameAsCPython checks that the constants, names
// and localsplus names of the code objects of one compilation are merged
// as CPython's constant cache merges them, and that marshal writes them
// with CPython's FLAG_REF and TYPE_REF.
func TestCodeConstantsMergedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, marshalTokensSource+`
src = `+strconv.Quote(codeMergeSource)+`
CodeType = type(compile('', '', 'exec'))
mod = compile(src, '<m>', 'exec')
codes = {c.co_name: c for c in mod.co_consts if type(c) is CodeType}

def const(name, pred):
    for c in codes[name].co_consts:
        if pred(c):
            return c

for a, b, pred in [
    ('f1', 'f2', lambda c: c == 1.5),
    ('f3', 'f4', lambda c: c == 'hello world'),
    ('f8', 'f9', lambda c: c == b'xy'),
    ('fg', 'fh', lambda c: c == 10**30),
    ('fm', 'fn', lambda c: c == 2.5j),
    ('fi', 'fj', lambda c: c == ('c',)),
]:
    print(a, b, const(a, pred) is const(b, pred))
for a, b in [('f1', 'f2'), ('f3', 'f4'), ('fc', 'fd'), ('fc', 'fe'), ('fr', 'fs'), ('fa', 'fb')]:
    print(a, b, codes[a].co_consts is codes[b].co_consts, codes[a].co_names is codes[b].co_names)

# The code objects, which only the tuple written references, and the tuple,
# which only the call does, as orochi's marshal counts only the
# references in what it writes.
names = list(codes)
del mod
for line in tokens(marshal.dumps(tuple([codes.pop(n) for n in names]))):
    print(line)
`)
}

// codeQualnameConstant is the reason of codeInterningDifferences.
const codeQualnameConstant = "codegen_class_body loads the code unit's qualname object (QUALNAME) as " +
	"the __qualname__ constant of a class body, and init_code interns that object as co_qualname; " +
	"orochi's compiler gives the constant as a bytecode.Const, a str of its own, so the constant of " +
	"a qualname that intern_constants does not intern stays not interned"

// codeInterningDifferences holds the lines of CPython's output of
// TestCodeInterningSameAsCPython that orochi does not print: orochi's
// line and the reason.
var codeInterningDifferences = map[string]struct{ got, reason string }{
	"  consts [('C.D', 'Z')]":                  {"  consts [('C.D', 'z')]", codeQualnameConstant},
	"  consts [('outer.<locals>.Inner', 'Z')]": {"  consts [('outer.<locals>.Inner', 'z')]", codeQualnameConstant},
}

// TestCodeInterningSameAsCPython checks which strs of code objects are
// interned: the names, the localsplus names, co_filename, co_name and
// co_qualname, and the str constants that look like identifiers
// (intern_strings, intern_constants and init_code).
func TestCodeInterningSameAsCPython(t *testing.T) {
	checkSameAsCPythonExcept(t, codeInterningDifferences, `
import marshal
src = `+strconv.Quote(`"""Module doc."""
import os
X = 1000
def f(a, b=2, *args, c='key', **kw):
    """Docstring of f."""
    x = "hello world"
    y = 'x_1'
    z = 'éé'
    w = "日本"
    def g():
        return a + x + "hello world" + 'not an identifier!' + 'identifier'
    return g, os.path, X, f(a=1, b=2)
class C:
    def m(self, a):
        return [a.attr for a in a]
    class D:
        def n(self):
            return lambda q: q.r
lam = lambda zz: zz * 2
def outer():
    class Inner:
        pass
    return Inner
async def co(p):
    async with p as q:
        return [r async for r in q]
`)+`
CodeType = type(compile('', '', 'exec'))

def kind(s):
    # The type code of s: an upper-case code (or t) when s is interned.
    return chr(marshal.dumps(s)[0] & 0x7f)

def walk(co):
    yield co
    for c in co.co_consts:
        if type(c) is CodeType:
            yield from walk(c)

def strs(t):
    for c in t:
        if type(c) is str:
            yield c
        elif type(c) in (tuple, frozenset):
            yield from strs(c)

mod = compile(src, 'm.py', 'exec')
for co in sorted(walk(mod), key=lambda c: (c.co_firstlineno, c.co_qualname)):
    print(co.co_qualname, kind(co.co_filename), kind(co.co_name), kind(co.co_qualname))
    print('  names', sorted((n, kind(n)) for n in co.co_names))
    print('  locals', sorted((n, kind(n)) for n in co.co_varnames + co.co_cellvars + co.co_freevars))
    print('  consts', sorted(set((c, kind(c)) for c in strs(co.co_consts))))
`)
}

// checkSameAsCPythonExcept is checkSameAsCPython where orochi prints
// other lines than CPython: differences maps a line of CPython's standard
// output to orochi's line, with the reason. The test fails when CPython
// does not print such a line, or orochi prints CPython's.
func checkSameAsCPythonExcept(t *testing.T, differences map[string]struct{ got, reason string }, src string) {
	t.Helper()
	src = withoutImportCallbacks(src)
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	lines := strings.Split(wantOut, "\n")
	for want, d := range differences {
		found := false
		for i, line := range lines {
			if line == want {
				lines[i] = d.got
				found = true
			}
		}
		if !found {
			t.Errorf("CPython no longer prints %q: remove it from the differences (%s)", want, d.reason)
		}
		if strings.Contains("\n"+gotOut, "\n"+want+"\n") {
			t.Errorf("orochi now prints %q: remove it from the differences (%s)", want, d.reason)
		}
	}
	wantOut = strings.Join(lines, "\n")
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runWithArgs runs src as the -c command, with the command line options
// args before it, with orochi and with CPython 3.15, and fails the test
// when their output or exit status differ.
func runWithArgs(t *testing.T, args []string, src string) {
	t.Helper()
	cmd := cpytest.Child(t, cpython(t), append(append([]string{}, args...), "-c", src)...)
	cmd.Env = cpytest.Env()
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	wantStatus := 0
	if err := cmd.Run(); err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("python3: %v", err)
		}
		wantStatus = exitErr.ExitCode()
	}
	var gotOut, gotErr bytes.Buffer
	argv := append(append([]string{"orochi"}, args...), "-c", src)
	gotStatus := processExitStatus(Py_BytesMain(argv, strings.NewReader(""), &gotOut, &gotErr))
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut.String() != wantOut.String() {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut.String(), wantOut.String()))
	}
	if gotErr.String() != wantErr.String() {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr.String(), wantErr.String()))
	}
}

// TestCodeNoDebugRangesSameAsCPython checks that -X no_debug_ranges leaves
// the columns out of the positions of the code that the compiler makes
// (_PyCode_New's remove_column_info), and that marshal keeps that.
func TestCodeNoDebugRangesSameAsCPython(t *testing.T) {
	const src = `
import marshal
def f(a, b):
    return (a +
            b)
co = f.__code__
for c in (co, marshal.loads(marshal.dumps(co))):
    positions = list(c.co_positions())
    print(sorted({p[0] for p in positions if p[0] is not None}),
          sorted({p[1] for p in positions if p[1] is not None}),
          any(p[2] is not None or p[3] is not None for p in positions))
`
	for _, args := range [][]string{
		{"-P", "-s", "-B"},
		{"-P", "-s", "-B", "-X", "no_debug_ranges"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			runWithArgs(t, args, src)
		})
	}
}

// TestCodeReplaceSameAsCPython compares code.replace's metadata copying,
// keyword parsing and validation with CPython's. It avoids printing the
// bytecode and line-table bytes because those are orochi's encoding.
func TestCodeReplaceSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `def f(a, b=2, *args, c=3, **kw):
    return a

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, str(e))
    else:
        print(label, '->', r)

co = f.__code__
r = co.replace(co_name='renamed', co_qualname='outer.renamed', co_firstlineno=42)
print('copy', r is co, r.co_name, r.co_qualname, r.co_firstlineno,
      r.co_argcount == co.co_argcount, r.co_varnames == co.co_varnames,
      r.co_freevars == co.co_freevars, r.co_cellvars == co.co_cellvars,
      r.co_flags == co.co_flags)
r2 = co.__replace__(co_flags=co.co_flags | 0x100)
print('alias', r2.co_flags == co.co_flags | 0x100, r2.co_flags != co.co_flags)
r3 = co.replace(co_varnames=co.co_varnames + ('extra',), co_nlocals=co.co_nlocals + 1)
print('locals', r3.co_nlocals, r3.co_varnames == co.co_varnames + ('extra',), r3.co_freevars == co.co_freevars)
show('positional', lambda: co.replace(1))
show('unknown', lambda: co.replace(no_such_argument=1))
show('negative', lambda: co.replace(co_argcount=-1))
show('bad-type', lambda: co.replace(co_consts=[]))
show('nlocals', lambda: co.replace(co_nlocals=co.co_nlocals + 1))
print('done')
`)
}

// TestCodeTypeConstructorSameAsCPython checks types.CodeType's constructor,
// whose generic co_code view is the same one that marshal writes. The
// constructed object is therefore equal to the code whose members it copies,
// and replacing them with it executes alike.
func TestCodeTypeConstructorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import types

def show(label, thunk):
    try:
        print(label, thunk())
    except (TypeError, ValueError) as e:
        print(label, type(e).__name__, e)

def f(x):
    return x + 1

old = f.__code__
base = [old.co_argcount, old.co_posonlyargcount, old.co_kwonlyargcount,
        old.co_nlocals, old.co_stacksize, old.co_flags, old.co_code,
        old.co_consts, old.co_names, old.co_varnames, old.co_filename,
        old.co_name, old.co_qualname, old.co_firstlineno, old.co_linetable,
        old.co_exceptiontable, old.co_freevars, old.co_cellvars]
new = types.CodeType(*base)
print('valid', new == old, hash(new) == hash(old), types.FunctionType(new, {}) (3))
print('generic-replace', old.replace(co_code=old.co_code) == old)
show('nodefaults', lambda: types.CodeType(*base[:16]) == old)
show('zero', lambda: types.CodeType())
show('nineteen', lambda: types.CodeType(*(base + [()])))
show('negative', lambda: types.CodeType(-1, *base[1:]))
show('badcode', lambda: types.CodeType(*base[:6], '', *base[7:]))
show('badnames', lambda: types.CodeType(*base[:8], ('x', 1), *base[9:]))
show('badconsts', lambda: types.CodeType(*base[:7], [], *base[8:]))
show('nlocals', lambda: types.CodeType(*base[:3], base[3] + 1, *base[4:]))
show('keyword', lambda: types.CodeType(*base, x=1))
`)
}

// TestCodeNoLnotabSameAsCPython checks that 3.15 has no co_lnotab (it is
// removed from the getsets of code objects), and that the scripts that
// _interpreters accepts, those whose code returns only None, are the same:
// a "return", a "return None", a bare end, and the returns of a value.
func TestCodeNoLnotabSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
warnings.simplefilter("error")
def f(): pass
co = f.__code__
print(hasattr(co, "co_lnotab"), "co_lnotab" in dir(co), "co_lnotab" in type(co).__dict__)
try:
    co.co_lnotab
except AttributeError as e:
    print(e)
try:
    co.replace(co_lnotab=b"")
except TypeError as e:
    print(e)

from concurrent import interpreters
interp = interpreters.create()
def none0(): pass
def none1(): return
def none2(): return None
def none3():
    if len("a") > 5:
        return None
def val1(): return 1
def val2():
    if len("a") > 5:
        return
    return 2
def val3(): return ()
def raises(): raise ValueError
for fn in (none0, none1, none2, none3, val1, val2, val3, raises):
    try:
        interp.exec(fn)
    except BaseException as e:
        print(fn.__name__, type(e).__name__, str(e).split("\n")[0])
    else:
        print(fn.__name__, "ok")
`)
}

// TestCodeObjectSizeClass pins the size of PyCodeObject in a normal build to
// the 256-byte size class of Go's allocator: a program that imports large
// packages has tens of thousands of them. A field that few of them need, and
// calls and attribute reads do not use, belongs in codeRare or codeLazy.
func TestCodeObjectSizeClass(t *testing.T) {
	if framestressBuild {
		t.Skip("the framestress build has more fields")
	}
	if n := unsafe.Sizeof(PyCodeObject{}); n > 256 {
		t.Fatalf("PyCodeObject is %d bytes, want at most 256", n)
	} else {
		t.Logf("PyCodeObject is %d bytes", n)
	}
}

// TestCodeLiveInFirstUseRace reaches the first use of the register liveness
// of fresh code objects from many goroutines at once (under -race it fails
// on an unsynchronized publish) and checks that all of them get the same
// slice, so the computation ran once.
func TestCodeLiveInFirstUseRace(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, "def f(a):\n    b = a + 1\n    return [b for _ in range(a)]\nx = f(2)\n", "<livein>")
	var codes []*PyCodeObject
	codePositionsWalk(co, func(c *PyCodeObject) { codes = append(codes, c) })
	const workers = 16
	for _, c := range codes {
		if l := c.coLazy.Load(); l != nil && l.live.regs != nil {
			t.Fatalf("%s: liveness made before its first use", c.coQualname.goString())
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		got := make([][][]uint64, workers)
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i] = c.liveInRegisters()
			}()
		}
		close(start)
		wg.Wait()
		for i := 1; i < workers; i++ {
			if len(got[i]) != len(got[0]) || (len(got[0]) > 0 && &got[i][0] != &got[0][0]) {
				t.Fatalf("%s: goroutine %d got another slice", c.coQualname.goString(), i)
			}
		}
	}
}

// TestCodeTypeAttributes checks the kinds, the docstrings and the errors of the
// attributes of code.
func TestCodeTypeAttributes(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

import types
C = types.CodeType
print(C.__text_signature__)
print(repr(C.__doc__))
print(sorted(C.__dict__))

def f(a, b=1, *c):
    d = 1
    def g(): return a, d
    return g
c = f.__code__
meth = C._varname_from_oparg
print(meth.__text_signature__, repr(meth.__doc__))
for k in ((0,), (1,), (), (1, 2), ('x',), (-1,), (99,), (2**31,), (2**70,), (1.5,), (True,)):
    show(c._varname_from_oparg, *k)
show(c._varname_from_oparg, oparg=1)
show(c._varname_from_oparg, 1, oparg=1)
show(c._varname_from_oparg, x=1)
for n in ('co_code', 'co_varnames', 'co_cellvars', 'co_freevars', '_co_code_adaptive', 'co_consts', 'co_name'):
    d = C.__dict__[n]
    print(d, type(d).__name__, d.__doc__, d.__objclass__, d.__qualname__)
    show(setattr, c, n, 1)
    show(delattr, c, n)
    show(lambda: type(d.__get__(c)))
    show(d.__get__, 3)
show(lambda: type(c.__sizeof__()))
show(c.__sizeof__, 1)
for co in (c, show.__code__, (lambda: 0).__code__, (lambda a: a + 1).__code__, (lambda a, b: a[b:1]).__code__):
    print(co.__sizeof__() % 8, 0 <= co.__sizeof__() - object.__sizeof__(co) < 8)
print(c.co_varnames, c.co_cellvars, c.co_freevars)
`)
}

// TestCodeBranchesIterator checks the type of the iterator of
// code.co_branches(). The offsets are orochi's own, so only their kinds and
// number are compared.
func TestCodeBranchesIterator(t *testing.T) {
	checkSameAsCPython(t, `
def f(a, b):
    for x in a:
        if x is None:
            return b
    if b:
        return 1
def g(): pass

def show(f, *a):
    try:
        print('ok', f(*a))
    except BaseException as e:
        print(type(e).__name__, e)

it = f.__code__.co_branches()
T = type(it)
print(T, T.__name__, T.__module__, T.__doc__, T.__bases__, iter(it) is it)
print(sorted(T.__dict__), T.__basicsize__, hasattr(it, '__length_hint__'))
print([(type(x), [type(y) for y in x]) for x in it])
show(next, it)
show(next, it)
show(next, g.__code__.co_branches())
show(T)
show(T, f.__code__)
show(lambda: type('S', (T,), {}).__mro__[1] is T)
show(f.__code__.co_branches, 1)
`)
}

// TestModuleCodeWithoutLocals runs the code of a module as that of a function
// whose flags say that it has fast locals: its frame has no namespace.
func TestModuleCodeWithoutLocals(t *testing.T) {
	checkSameAsCPython(t, `
import types
for source in 'x = 1', 'x', 'del x', 'class A: x = 1', 'for x in (1,): pass', 'import sys', 'x: int = 1', 'x += 1', '[x for x in (1,)]':
    code = compile(source, 'm', 'exec')
    for flags in 1, 2, 3:
        f = types.FunctionType(code.replace(co_flags=code.co_flags | flags), {'__builtins__': __builtins__, 'x': 5})
        for _ in range(2):
            try:
                print(source, flags, f())
            except (NameError, SystemError) as e:
                print(source, flags, type(e).__name__, e)
`)
}
