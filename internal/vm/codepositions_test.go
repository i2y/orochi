package vm

import (
	"archive/zip"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// codePositionsWalk calls f for co and for each code object among its
// constants, recursively.
func codePositionsWalk(co *PyCodeObject, f func(*PyCodeObject)) {
	f(co)
	for _, c := range co.coConsts.ObItem {
		if PyCode_Check(c) {
			codePositionsWalk(asCode(c), f)
		}
	}
}

// TestCodePositionsDecodedAtFirstNeed checks that a code object that
// marshal reads keeps the encoding of its positions, in a copy of the
// marshal data's bytes, and decodes them at their first need, to what the
// compiler made, from any goroutine; and that of the code objects of the
// compiler the module has them decoded from the start, and its functions
// and classes keep the encoding.
func TestCodePositionsDecodedAtFirstNeed(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := "import sys\nx = (1 +\n     2)\ndef f(a):\n    if a:\n        return [i for i in range(a)]\n    return g(a)\nclass C:\n    def m(self):\n        return self\n"
	compiled := Py_CompileStringExFlags(ts, []byte(src), "<positions>", Py_file_input, nil, -1)
	if compiled.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	co := asCode(compiled)
	codePositionsWalk(co, func(c *PyCodeObject) {
		if decoded := c.decodedPositions() != nil; decoded != (c == co) || decoded != (c.linetableData() == "") {
			t.Errorf("%s of the compiler: positions decoded %v, encoding of %d bytes", c.coQualname.goString(), decoded, len(c.linetableData()))
		}
	})
	data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)

	for _, trusted := range []bool{false, true} {
		var v Value
		if trusted {
			v = PyMarshal_ReadTrustedObjectFromString(ts, data, false)
			if v.IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		} else {
			var msg string
			v, msg = marshalTestLoad(ts, data)
			if v.IsNULL() {
				t.Fatal(msg)
			}
		}
		lo := uintptr(unsafe.Pointer(unsafe.StringData(data)))
		hi := lo + uintptr(len(data))
		var loaded []*PyCodeObject
		codePositionsWalk(asCode(v), func(c *PyCodeObject) {
			loaded = append(loaded, c)
			if c.decodedPositions() != nil {
				t.Errorf("trusted %v: %s: positions decoded when marshal read the code", trusted, c.coQualname.goString())
			}
			if p := uintptr(unsafe.Pointer(unsafe.StringData(c.linetableData()))); len(c.linetableData()) > 0 && p >= lo && p < hi {
				t.Errorf("trusted %v: %s: the encoding of the positions is part of the marshal data", trusted, c.coQualname.goString())
			}
		})
		var compiled []*PyCodeObject
		codePositionsWalk(co, func(c *PyCodeObject) { compiled = append(compiled, c) })
		if len(loaded) != len(compiled) {
			t.Fatalf("trusted %v: %d code objects, want %d", trusted, len(loaded), len(compiled))
		}
		for i, c := range loaded {
			// co_linetable is the same before and after the decoding.
			before := PyBytes_AS_STRING(marshal_linetable(c))
			if before != c.linetableData() {
				t.Errorf("trusted %v: %s: co_linetable differs from the encoding read", trusted, c.coQualname.goString())
			}
			want := compiled[i].positions()
			var wg sync.WaitGroup
			got := make([][]bytecode.Position, 8)
			for g := range got {
				wg.Go(func() { got[g] = c.positions() })
			}
			wg.Wait()
			for g := range got {
				if !slices.Equal(got[g], want) {
					t.Errorf("trusted %v: %s: goroutine %d decoded %v, want %v", trusted, c.coQualname.goString(), g, got[g], want)
				}
			}
			if p := c.decodedPositions(); p == nil || !slices.Equal(*p, want) {
				t.Errorf("trusted %v: %s: the decoded positions are not kept", trusted, c.coQualname.goString())
			}
			if after := PyBytes_AS_STRING(marshal_linetable(c)); after != before {
				t.Errorf("trusted %v: %s: co_linetable changed with the decoding", trusted, c.coQualname.goString())
			}
		}
	}

	// A code object of a traceback decodes its positions, the others not.
	d := PyDict_New()
	if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	v, msg := marshalTestLoad(ts, marshalTestDump(t, ts,
		marshalTestCompile(t, ts, "def f():\n    return 1 // 0\ndef g():\n    return 2\n", "<tb>").value(), Py_MARSHAL_VERSION))
	if v.IsNULL() {
		t.Fatal(msg)
	}
	if PyDict_SetItemString(ts, d, "code", v) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	run := "import traceback\nexec(code)\ntry:\n    f()\nexcept ZeroDivisionError as e:\n    s = traceback.format_exception(e)\n"
	if PyRun_StringFlags(ts, []byte(run), Py_file_input, d, d, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	codePositionsWalk(asCode(v), func(c *PyCodeObject) {
		decoded := c.decodedPositions() != nil
		if want := c.coName.goString() == "f"; decoded != want {
			t.Errorf("%s after a traceback through f: positions decoded %v, want %v", c.coQualname.goString(), decoded, want)
		}
	})
}

// TestMarshalDumpsStdlibLazyPositions checks, over the code objects of
// the embedded standard library (stdlib/bytecode/lib-pyc.zip), that
// marshal.dumps gives the same bytes before their positions are decoded
// and after, which are the bytes that it wrote when they were always
// decoded, and that their positions are not decoded when they are read.
func TestMarshalDumpsStdlibLazyPositions(t *testing.T) {
	zipPath := filepath.Join("..", "..", "stdlib", "bytecode", "lib-pyc.zip")
	zr, err := zip.OpenReader(zipPath)
	if os.IsNotExist(err) {
		t.Skip("no stdlib/bytecode/lib-pyc.zip: go generate ./stdlib makes it")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	ts := newInitializedThreadState(t)
	modules, codes := 0, 0
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".pyc") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		pyc, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(pyc) < 16 || binary.LittleEndian.Uint32(pyc[:4]) != uint32(PYC_MAGIC_NUMBER_TOKEN) {
			t.Fatalf("%s: not a pyc of this orochi: go generate ./stdlib makes them again", f.Name)
		}
		v := PyMarshal_ReadTrustedObjectFromString(ts, string(pyc[16:]), false)
		if v.IsNULL() || !PyCode_Check(v) {
			t.Fatalf("%s: %s", f.Name, formatExceptionForPanic(ts))
		}
		var all []*PyCodeObject
		codePositionsWalk(asCode(v), func(c *PyCodeObject) {
			if c.decodedPositions() != nil {
				t.Errorf("%s: %s: positions decoded when marshal read the code", f.Name, c.coQualname.goString())
			}
			all = append(all, c)
		})
		before := PyMarshal_WriteObjectToString(ts, v, Py_MARSHAL_VERSION)
		if before.IsNULL() {
			t.Fatalf("%s: %s", f.Name, formatExceptionForPanic(ts))
		}
		for _, c := range all {
			if c.positions() == nil && len(c.code) > 0 {
				t.Fatalf("%s: %s: no positions", f.Name, c.coQualname.goString())
			}
		}
		after := PyMarshal_WriteObjectToString(ts, v, Py_MARSHAL_VERSION)
		if after.IsNULL() {
			t.Fatalf("%s: %s", f.Name, formatExceptionForPanic(ts))
		}
		if PyBytes_AS_STRING(before) != PyBytes_AS_STRING(after) {
			t.Errorf("%s: marshal.dumps differs once the positions are decoded", f.Name)
		}
		modules++
		codes += len(all)
	}
	if modules < 500 {
		t.Errorf("%d modules in %s, want the whole library", modules, zipPath)
	}
	t.Logf("%d modules, %d code objects", modules, codes)
}

// lazyPositionsModule is a module that the differential tests import from
// its pyc file, whose code objects marshal reads with their positions
// encoded, and from its source.
const lazyPositionsModule = `import warnings, inspect, sys

def fails(n):
    total = (n +
             n * 2)
    return {'k': total}[
        'missing' if n else 'k']

def warns():
    warnings.warn('careful', UserWarning, stacklevel=2)

def caller():
    warns()

def here():
    f = sys._getframe()
    info = inspect.getframeinfo(f)
    return (f.f_lineno, info.lineno, info.function, info.positions,
            info.code_context, info.index)

def loop(n):
    t = 0
    for i in range(n):
        if i % 2:
            t += i
        else:
            t -= 1
    return t
`

// lazyPositionsPrelude writes lazyPositionsModule to a temporary
// directory, imports it there, which writes its pyc file, and imports it
// again from the pyc file, as mod; src is compiled from its source.
var lazyPositionsPrelude = "\nMODULE = '''" + lazyPositionsModule + "'''\n" + `
import sys, os, tempfile, importlib.util, marshal, traceback, warnings, inspect, json, linecache
tmp = tempfile.mkdtemp()
with open(os.path.join(tmp, 'lazymod.py'), 'w') as fp:
    fp.write(MODULE)
sys.path.insert(0, tmp)
sys.dont_write_bytecode = False
import lazymod
src = lazymod
del sys.modules['lazymod']
pyc = importlib.util.cache_from_source(os.path.join(tmp, 'lazymod.py'))
print('pyc written', os.path.exists(pyc))
mod = importlib.import_module('lazymod')
print('from the pyc', mod.__spec__.cached == pyc, mod is not src)
libdir = os.path.dirname(os.path.dirname(json.__file__))

def norm(s):
    return s.replace(tmp, '<tmp>').replace(libdir, '<lib>')

def show_tb(e):
    for fs in traceback.extract_tb(e.__traceback__):
        print(' ', norm(fs.filename), fs.lineno, fs.end_lineno, fs.colno, fs.end_colno, fs.name, repr(fs.line))
    print(norm(''.join(traceback.format_exception(e))), end='')
`

// TestLazyPositionsTracebacksMatchCPython runs code whose positions are
// decoded at their first need, a module imported from its pyc file and
// the standard library's json reimported from its pyc files, and compares
// with CPython what reads the positions: tracebacks, f_lineno, warnings
// with a stacklevel and inspect.getframeinfo. co_lines(), co_positions()
// and dis are orochi's own, and must be those of the code compiled from
// the source.
func TestLazyPositionsTracebacksMatchCPython(t *testing.T) {
	checkSameAsCPython(t, lazyPositionsPrelude+`
try:
    mod.fails(3)
except KeyError as e:
    show_tb(e)

def showwarning(message, category, filename, lineno, file=None, line=None):
    print('warning', norm(filename), lineno, message, category.__name__)
warnings.showwarning = showwarning
warnings.simplefilter('always')
mod.caller()
mod.warns()
print(mod.here())

for name, fn in [('fails', 'fails'), ('caller', 'caller'), ('here', 'here'), ('loop', 'loop')]:
    a, b = getattr(mod, fn).__code__, getattr(src, fn).__code__
    print(name, list(a.co_lines()) == list(b.co_lines()),
          list(a.co_positions()) == list(b.co_positions()),
          a.co_linetable == b.co_linetable)
import dis, io
def disasm(f):
    # orochi: dis reads co_code as CPython's bytecode, which it is not,
    # and fails on some code; the failure must be the same too.
    out = io.StringIO()
    try:
        dis.dis(f, file=out)
    except Exception as e:
        out.write(repr(e))
    return norm(out.getvalue())
print('dis', disasm(mod.fails) == disasm(src.fails), disasm(mod.loop) == disasm(src.loop))
print('linestarts', list(dis.findlinestarts(mod.loop.__code__)) == list(dis.findlinestarts(src.loop.__code__)))

# The standard library's json, imported again from its pyc files.
for name in [m for m in sys.modules if m == 'json' or m.startswith('json.')]:
    del sys.modules[name]
import json
print('json from a pyc', json.decoder.__spec__.cached is not None and os.path.exists(json.decoder.__spec__.cached))
for bad in ['{"a": 1,', '[1, 2', '{"a" 1}']:
    try:
        json.loads(bad)
    except json.JSONDecodeError as e:
        show_tb(e)
`)
}

// TestLazyPositionsTraceMatchCPython compares the line events of
// sys.settrace, and the f_lineno that they see, in code that marshal read,
// whose positions it decodes at the first event.
func TestLazyPositionsTraceMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
import marshal
code = marshal.loads(marshal.dumps(compile('''
def body(n):
    t = 0
    for i in range(n):
        if i % 2:
            t += i
        else:
            t -= (i +
                  1)
    try:
        t = t // (n - n)
    except ZeroDivisionError:
        t = -t
    return [x for x in range(t)
            if x]

def deep(n):
    if n:
        return deep(n - 1)
    raise ValueError(n)
''', '<test>', 'exec')))
exec(code)
run(body, 4)
run(deep, 3)
`)
}

// TestLazyPositionsMonitoringMatchCPython compares the LINE and BRANCH
// events of sys.monitoring in code that marshal read.
func TestLazyPositionsMonitoringMatchCPython(t *testing.T) {
	checkSameAsCPython(t, monitorProbe+`
import marshal
exec(marshal.loads(marshal.dumps(compile('''
def branches(n):
    t = 0
    for i in range(n):
        if i % 2 == 0 and i > 1:
            t += i
        elif i == 3:
            t -= 1
        else:
            t += 1
    while t > 3:
        t -= 2
    return t if t < 5 else 0
''', '<probe>', 'exec'))))
record(branches, 6, names=('LINE',))
record(branches, 6, names=('BRANCH_LEFT', 'BRANCH_RIGHT'))
record(branches, 6, names=('LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT'))`)
}
