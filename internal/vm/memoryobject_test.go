package vm

// Tests of memoryobject.go: Python programs that use memoryview run with
// orochi and with CPython 3.15, whose outputs must be the same, and tests
// of the C API that no Python code reaches.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"unsafe"
)

// memoryviewtest_writable is _memoryviewtest.writable(n): a writable
// memoryview of n zero bytes (PyMemoryView_FromMemory). The programs run
// with CPython use memoryview(bytearray(n)), which orochi cannot make
// before it has bytearray.
func memoryviewtest_writable(ts *ThreadState, module Value, arg Value) Value {
	n := PyLong_AsSsize_t(ts, arg)
	if n == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if n < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "negative size")
		return NULL
	}
	return PyMemoryView_FromMemory(ts, make([]byte, n), PyBUF_WRITE)
}

// memoryviewtest_get_contiguous is _testbuffer.get_contiguous(obj,
// buffertype, order) of CPython's Modules/_testbuffer.c, with its checks
// and messages: PyMemoryView_GetContiguous(obj, buffertype, order).
func memoryviewtest_get_contiguous(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "get_contiguous", len(args), 3, 3) {
		return NULL
	}
	obj, buffertype, order := args[0], args[1], args[2]
	if !PyLong_Check(buffertype) {
		PyErr_SetString(ts, PyExc_TypeError,
			"buffertype must be PyBUF_READ or PyBUF_WRITE")
		return NULL
	}
	typ := PyLong_AsLong(ts, buffertype)
	if typ == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if typ != PyBUF_READ && typ != PyBUF_WRITE {
		PyErr_SetString(ts, PyExc_ValueError, "invalid buffer type")
		return NULL
	}
	if !PyUnicode_Check(order) {
		PyErr_SetString(ts, PyExc_TypeError, "order must be a string")
		return NULL
	}
	ascii := PyUnicode_AsASCIIString(ts, order)
	if ascii.IsNULL() {
		return NULL
	}
	ord := cstrAt(PyBytes_AS_STRING(ascii), 0)
	if ord != 'C' && ord != 'F' && ord != 'A' {
		PyErr_SetString(ts, PyExc_ValueError, "invalid order, must be C, F or A")
		return NULL
	}
	return PyMemoryView_GetContiguous(ts, obj, int(typ), ord)
}

// memoryviewtest_from_format is _memoryviewtest.from_format(data, fmt,
// itemsize[, writable]): a one-dimensional memoryview of a copy of the
// bytes data whose items have the struct format fmt, made by
// PyMemoryView_FromBuffer from a Py_buffer without shape and strides. The
// programs run with CPython make it with _testbuffer.ndarray.
func memoryviewtest_from_format(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "from_format", len(args), 3, 4) {
		return NULL
	}
	if !PyBytes_Check(args[0]) || !PyUnicode_Check(args[1]) {
		PyErr_SetString(ts, PyExc_TypeError, "from_format(bytes, str, int[, bool])")
		return NULL
	}
	format, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(args[1]))
	if !ok {
		return NULL
	}
	itemsize := PyLong_AsSsize_t(ts, args[2])
	if itemsize == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	readonly := 1
	if len(args) == 4 {
		w := PyObject_IsTrue(ts, args[3])
		if w < 0 {
			return NULL
		}
		readonly = 1 - w
	}
	data := append([]byte{}, PyBytes_AS_STRING(args[0])...)
	info := Py_buffer{Buf: data, Len: len(data), Itemsize: itemsize, Readonly: readonly,
		Ndim: 1, Format: format}
	return PyMemoryView_FromBuffer(ts, &info)
}

// memoryviewtestmodule is the module _memoryviewtest, which the orochi
// runs of the programs import in place of what CPython's runs use.
var memoryviewtestmodule = PyModuleDef{
	MName: "_memoryviewtest",
	MMethods: []PyMethodDef{
		{MlName: "writable", MlMeth: methO(memoryviewtest_writable), MlFlags: METH_O},
		{MlName: "get_contiguous", MlMeth: methFastcall(memoryviewtest_get_contiguous), MlFlags: METH_FASTCALL},
		{MlName: "from_format", MlMeth: methFastcall(memoryviewtest_from_format), MlFlags: METH_FASTCALL},
	},
	MExec: func(ts *ThreadState, module Value) int {
		if PyModule_AddIntConstant(ts, module, "PyBUF_READ", PyBUF_READ) < 0 ||
			PyModule_AddIntConstant(ts, module, "PyBUF_WRITE", PyBUF_WRITE) < 0 {
			return -1
		}
		return 0
	},
}

// runMemoryviewProgram runs src in the __main__ module of a new
// interpreter and returns what it wrote to the standard output and error.
// A panic of the interpreter fails the test.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. The interpreter is started as the start-up does, and the
// modules that the programs import are put in sys.modules: _weakref,
// copyreg (which object.__reduce_ex__ imports, run from CPython's
// Lib/copyreg.py) and _memoryviewtest, which only these tests have. The
// struct module, which memoryview's comparisons of different formats
// import, is left out: those comparisons are known differences until the
// start-up imports it.
func runMemoryviewProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	copyreg, err := os.ReadFile(filepath.Join(testLibDir(), "copyreg.py"))
	if err != nil {
		t.Fatal(err)
	}
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_weakref", PyInit__weakref},
			{"_memoryviewtest", func(ts *ThreadState) Value { return PyModule_FromDef(ts, &memoryviewtestmodule) }},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		mod := PyImport_AddModuleRef(ts, "copyreg")
		if mod.IsNULL() {
			failure = "copyreg: " + formatExceptionForPanic(ts)
			return
		}
		d := PyModule_GetDict(ts, mod)
		if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 ||
			PyRun_StringFlags(ts, copyreg, Py_file_input, d, d, nil).IsNULL() {
			failure = "copyreg: " + formatExceptionForPanic(ts)
			return
		}
		// As the -c command runs it: named <string>, with its source in
		// linecache for the tracebacks.
		if res := _PyRun_SimpleString(ts, []byte(src), PyUnicode_FromString("<string>"), nil); res.IsNULL() {
			PyErr_Print(ts)
		}
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// memoryviewPrelude defines what the programs use: writable(n),
// get_contiguous(obj, buffertype, order) and from_format(data, fmt,
// itemsize[, writable]) (see the functions of _memoryviewtest; CPython's
// runs make them with bytearray and _testbuffer), getbuffer(obj, flags),
// which is obj.__buffer__(flags), show(label, f), which prints repr(f()) or the type and
// message of the exception f raises with the addresses in reprs masked
// (" at 0x?"), info(label, m), which shows the attributes of the
// memoryview m, and Idx, whose __index__ returns 7.
const memoryviewPrelude = `try:
    from _memoryviewtest import writable, get_contiguous, from_format
    from _memoryviewtest import PyBUF_READ, PyBUF_WRITE
except ImportError:
    import struct
    from _testbuffer import get_contiguous, ndarray, ND_WRITABLE
    from _testbuffer import PyBUF_READ, PyBUF_WRITE
    def writable(n):
        return memoryview(bytearray(n))
    def from_format(data, fmt, itemsize, writable=False):
        items = [struct.unpack(fmt, data[i:i + itemsize])
                 for i in range(0, len(data), itemsize)]
        items = [x[0] if len(x) == 1 else x for x in items]
        return memoryview(ndarray(items, shape=[len(items)], format=fmt,
                                  flags=ND_WRITABLE if writable else 0))

def getbuffer(obj, flags):
    return obj.__buffer__(flags)

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(label, '->', mask(repr(r)))

def info(label, m):
    show(label, lambda: (m.format, m.itemsize, m.nbytes, m.ndim, m.shape,
                         m.strides, m.suboffsets, m.readonly, m.c_contiguous,
                         m.f_contiguous, m.contiguous))

class Idx:
    def __index__(self):
        return 7
    def __repr__(self):
        return 'Idx()'

`

// memoryviewTestCase is a Python program of a differential test, run after
// memoryviewPrelude.
type memoryviewTestCase struct {
	name string
	src  string
	// difference, when not "", is why orochi's output differs from
	// CPython's: the test then fails when the outputs come to match, so
	// that the difference is removed.
	difference string
}

// checkMemoryviewTests runs each case with orochi and with CPython and
// fails when their outputs differ (or match, for a known difference).
func checkMemoryviewTests(t *testing.T, cases []memoryviewTestCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := memoryviewPrelude + c.src
			wantOut, wantErr, _ := runCPythonFull(t, src)
			gotOut, gotErr := runMemoryviewProgram(t, src)
			if c.difference != "" {
				if gotOut == wantOut && gotErr == wantErr {
					t.Errorf("now the same as CPython; remove the known difference (%s)", c.difference)
				} else {
					t.Logf("known difference (%s):\n%s", c.difference,
						lineDiff(gotOut+gotErr, wantOut+wantErr))
				}
				return
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
			if gotErr != wantErr {
				t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
			}
		})
	}
}

func TestMemoryviewDifferential(t *testing.T) {
	checkMemoryviewTests(t, memoryviewTestCases)
}

var memoryviewTestCases = []memoryviewTestCase{
	// memoryview(object): views of bytes and of memoryviews, and the
	// errors of the constructor.
	{name: "construct", src: `
m = memoryview(b'abc')
info('bytes', m)
print(m.obj, m.tolist(), m.tobytes(), len(m), bool(m))
m2 = memoryview(m)
info('view of view', m2)
print(m2.obj is m.obj, m2 == m, m2 is m, m2.tolist())
m3 = memoryview(memoryview(b'abcdef').cast('h'))
info('view of cast', m3)
print(m3.tolist(), m3.obj)
info('empty', memoryview(b''))
show('empty list', lambda: memoryview(b'').tolist())
show('empty bool', lambda: bool(memoryview(b'')))
show('int', lambda: memoryview(1))
show('none', lambda: memoryview(None))
show('str', lambda: memoryview('abc'))
show('no args', lambda: memoryview())
show('two args', lambda: memoryview(b'', 1))
show('keyword', lambda: memoryview(object=b'xy').tobytes())
show('bad keyword', lambda: memoryview(obj=b''))
show('new', lambda: memoryview.__new__(memoryview, b'ab').tolist())
show('new int', lambda: memoryview.__new__(int, b'ab'))
show('subclass', lambda: type('M', (memoryview,), {}))
show('bytes subclass', lambda: memoryview(type('B', (bytes,), {})(b'xy')).tolist())
show('type', lambda: (type(m) is memoryview, isinstance(m, memoryview)))
`},
	// memoryview._from_flags(object, flags): the views of bytes for each
	// request, and the errors.
	{name: "from_flags", src: `
for flags in (0, 1, 4, 8, 0x18, 0x1c, 0x11c, 0x3c, 0x5c, 0x9c, 0x11d):
    def f():
        m = memoryview._from_flags(b'abcd', flags)
        return (m.format, m.itemsize, m.ndim, m.shape, m.strides, m.readonly, m.tolist())
    show('flags %#x' % flags, f)
m = memoryview(b'abcdef').cast('h')
for flags in (0, 1, 4, 0x1c):
    show('view flags %#x' % flags, lambda: (lambda v: (v.format, v.shape, v.tolist()))(memoryview._from_flags(m, flags)))
show('no args', lambda: memoryview._from_flags())
show('one arg', lambda: memoryview._from_flags(b''))
show('keywords', lambda: memoryview._from_flags(object=b'ab', flags=0).tolist())
show('str flags', lambda: memoryview._from_flags(b'', 'x'))
show('float flags', lambda: memoryview._from_flags(b'', 1.0))
show('big flags', lambda: memoryview._from_flags(b'', 2**40))
show('not a buffer', lambda: memoryview._from_flags(1, 0))
show('released', lambda: (lambda r: (r.release(), memoryview._from_flags(r, 0)))(memoryview(b'a')))
show('from instance', lambda: memoryview(b'q')._from_flags(b'xy', 0).tolist())
`},
	// release(): the views that share a managed buffer, and every
	// operation on a released view.
	{name: "release", src: `
m = memoryview(b'abc')
print(m.release(), m.release())
print(mask(repr(m)), mask(str(m)))
for name in ('obj', 'nbytes', 'readonly', 'itemsize', 'format', 'ndim', 'shape',
             'strides', 'suboffsets', 'c_contiguous', 'f_contiguous', 'contiguous'):
    show(name, lambda: getattr(m, name))
show('len', lambda: len(m))
show('bool', lambda: bool(m))
show('item', lambda: m[0])
show('slice', lambda: m[:1])
show('tuple', lambda: m[0,])
show('setitem', lambda: m.__setitem__(0, 1))
show('delitem', lambda: m.__delitem__(0))
show('tolist', m.tolist)
show('tobytes', m.tobytes)
show('hex', m.hex)
show('cast', lambda: m.cast('B'))
show('toreadonly', m.toreadonly)
show('count', lambda: m.count(1))
show('index', lambda: m.index(1))
show('in', lambda: 1 in m)
show('hash', lambda: hash(m))
show('iter', lambda: iter(m))
show('view', lambda: memoryview(m))
show('enter', lambda: m.__enter__())
show('exit', lambda: m.__exit__(None, None, None))
show('getbuffer', lambda: getbuffer(m, 0))
show('bytes', lambda: bytes(m))
show('eq self', lambda: m == m)
show('ne self', lambda: m != m)
show('eq other', lambda: m == memoryview(b'abc'))
show('other eq', lambda: memoryview(b'abc') == m)
show('eq bytes', lambda: m == b'abc')
show('lt', lambda: m < m)
a = memoryview(b'abcdef')
views = [memoryview(a), a[1:4], a.cast('c'), a.toreadonly(), a[::2]]
a.release()
show('a', a.tolist)
for v in views:
    show('shared', v.tolist)
for v in views[:-1]:
    v.release()
show('last', views[-1].tobytes)
views[-1].release()
show('all released', views[-1].tobytes)
`},
	// Exports: release() and the with statement while getbuffer views are
	// outstanding, and the chains of managed buffers.
	{name: "exports", src: `
m = memoryview(b'abc')
e1 = getbuffer(m, 0)
show('release 1', m.release)
e2 = getbuffer(m, 0x11c)
show('release 2', m.release)
show('exit 2', lambda: m.__exit__(None, None, None))
show('e1', lambda: (e1.obj is m, e1.tolist()))
show('m', m.tolist)
e1.release()
show('release 1 left', m.release)
e2.release()
show('release 0 left', m.release)
print(mask(repr(m)))
try:
    with memoryview(b'xyz') as m3:
        e3 = getbuffer(m3, 0)
        print('in with', m3.tobytes())
except BufferError as exc:
    print('BufferError', exc)
print(m3.tolist())
e3.release()
with m3 as again:
    print(again is m3, m3.tolist())
show('after with', m3.tolist)
show('enter released', m3.__enter__)
with memoryview(b'q') as a:
    with a as b:
        print(a is b)
    show('inner released', a.tolist)
print(mask(repr(a)))
try:
    with memoryview(b'q') as a:
        raise KeyError('k')
except KeyError as exc:
    print('KeyError', exc, mask(repr(a)))
m4 = memoryview(b'abcd')
es = [getbuffer(m4, 0) for i in range(3)]
show('3 exports', m4.release)
for e in es:
    e.release()
show('0 exports', m4.release)
m5 = memoryview(b'abcd')
e5 = getbuffer(m5, 0)
v5 = memoryview(e5)
e5.release()
show('m5 while v5', m5.release)
show('v5', v5.tolist)
v5.release()
show('m5 free', m5.release)
m6 = memoryview(b'abcd')
e6 = getbuffer(getbuffer(m6, 0), 0)
show('m6 chain', m6.release)
`},
	// memoryview's bf_getbuffer for each request of each kind of view,
	// through getbuffer (obj.__buffer__ in CPython).
	{name: "getbuffer", src: `
requests = [('SIMPLE', 0), ('WRITABLE', 1), ('FORMAT', 4), ('ND', 8),
            ('STRIDES', 0x18), ('C_CONTIGUOUS', 0x38), ('F_CONTIGUOUS', 0x58),
            ('ANY_CONTIGUOUS', 0x98), ('INDIRECT', 0x118), ('CONTIG', 0x9),
            ('CONTIG_RO', 0x8), ('STRIDED', 0x19), ('STRIDED_RO', 0x18),
            ('RECORDS', 0x1d), ('RECORDS_RO', 0x1c), ('FULL', 0x11d),
            ('FULL_RO', 0x11c), ('FORMAT|WRITABLE', 5)]
m = memoryview(bytes(range(6)))
views = [('bytes', m), ('cast h', m.cast('h')), ('step', m[::2]),
         ('reversed', m[::-1]), ('2d', m.cast('B', [2, 3])),
         ('2d reversed', m.cast('B', [2, 3])[::-1]), ('2d row', m.cast('B', [2, 3])[1:]),
         ('0d', m[:2].cast('h', [])), ('writable', writable(4)),
         ('writable i', writable(8).cast('i'))]
for name, v in views:
    for rname, flags in requests:
        def f():
            e = getbuffer(v, flags)
            r = (e.format, e.itemsize, e.ndim, e.shape, e.strides, e.readonly,
                 e.c_contiguous, e.f_contiguous, e.tolist(), e.tobytes().hex())
            e.release()
            return r
        show(name + ' ' + rname, f)
    show(name + ' release', v.release)
show('flags str', lambda: getbuffer(m, 'a'))
`},
	// cast() to every native format, with and without '@', and the values
	// of the items.
	{name: "cast_formats", src: `
data = bytes([0x01, 0xff, 0x80, 0x7f, 0x00, 0x10, 0xfe, 0x81,
              0x3c, 0x00, 0xc0, 0x7f, 0x00, 0x00, 0xf0, 0xbf])
for fmt in 'B b c h H i I l L q Q n N f d e ? P'.split():
    m = memoryview(data).cast(fmt)
    print(fmt, m.format, m.itemsize, m.nbytes, len(m), m.shape, m.strides, m.c_contiguous)
    print('  tolist', m.tolist())
    print('  items', [m[i] for i in range(len(m))], m[-1], list(m))
    print('  back', m.cast('B').tobytes() == data, m.hex() == data.hex(), m.tobytes() == data)
    a = memoryview(data).cast('@' + fmt)
    print('  @', a.format, a.itemsize, a.tolist() == m.tolist() or fmt in 'fde', a.cast('c').tolist()[:2])
    print('  2d', memoryview(data).cast(fmt, [2, len(m) // 2]).tolist())
    print('  rev', m[::-1].tolist())
`},
	// Assignments of items of every native format: the conversions, the
	// range checks and the errors.
	{name: "pack_formats", src: `
values = {
    'B': [0, 255, 256, -1, 1.5, 'a', True, None],
    'b': [-128, 127, 128, -129, 2**64],
    'c': [b'a', b'\xff', b'', b'ab', 'a', 97],
    'h': [-2**15, 2**15 - 1, 2**15, -2**15 - 1],
    'H': [0, 2**16 - 1, 2**16, -1],
    'i': [-2**31, 2**31 - 1, 2**31, -2**31 - 1],
    'I': [0, 2**32 - 1, 2**32, -1],
    'l': [-2**63, 2**63 - 1, 2**63, -2**63 - 1, 1.0],
    'L': [0, 2**64 - 1, 2**64, -1],
    'q': [-2**63, 2**63 - 1, 2**63, -2**63 - 1, '1'],
    'Q': [0, 2**64 - 1, 2**64, -1],
    'n': [-2**63, 2**63 - 1, 2**63, -2**63 - 1],
    'N': [0, 2**64 - 1, 2**64, -1],
    'f': [1.5, -0.0, 1e300, -1e300, float('inf'), float('nan'), 1, 2**2000, 'a', None],
    'd': [1.5, 1e300, -1e-300, 1, True, 2**2000, 'a'],
    'e': [1.5, 65504.0, 65519.0, 65520.0, 1e300, 1e-10, -0.0, float('inf'), 'a'],
    '?': [0, 1, 2, '', 'x', None, [], [0], 0.0],
    'P': [0, 1, 2**64 - 1, 2**64, -1, -2**63, -2**63 - 1, 1.5, 'a', True],
}
for fmt, vals in values.items():
    w = writable(16).cast(fmt)
    for v in vals + [Idx()]:
        def f():
            w[0] = v
            return w[0]
        show('%s %r' % (fmt, v), f)
    w[-1] = w[0]
    print(fmt, w.tolist(), w.tobytes().hex())
`},
	// The errors of cast().
	{name: "cast_errors", src: `
m = memoryview(bytes(range(16)))
show('x', lambda: m.cast('x'))
show('ii', lambda: m.cast('ii'))
show('<i', lambda: m.cast('<i'))
show('=i', lambda: m.cast('=i'))
show('empty', lambda: m.cast(''))
show('@', lambda: m.cast('@'))
show('@@B', lambda: m.cast('@@B'))
show('nul', lambda: m.cast('B\x00x').format)
show('nul only', lambda: m.cast('\x00'))
show('@ nul', lambda: m.cast('@B\x00').format)
show('non ascii', lambda: m.cast('\xe9'))
show('int', lambda: m.cast(1))
show('bytes', lambda: m.cast(b'B'))
show('no args', lambda: m.cast())
show('keywords', lambda: m.cast(format='i', shape=[4]).tolist())
show('bad keyword', lambda: m.cast('B', shap=[1]))
show('three args', lambda: m.cast('B', [16], 1))
show('non-byte', lambda: m.cast('i').cast('h'))
show('non-byte same', lambda: m.cast('i').cast('i'))
show('to byte', lambda: m.cast('i').cast('c').tolist())
show('length', lambda: memoryview(b'abc').cast('i'))
show('length h', lambda: memoryview(b'abc').cast('h'))
show('non-contiguous', lambda: m[::2].cast('B'))
show('reversed', lambda: m[::-1].cast('B'))
show('one reversed', lambda: m[:1][::-1].cast('B').tolist())
show('empty slice', lambda: m[5:5].cast('i').tolist())
show('zeros shape', lambda: memoryview(b'').cast('B', [0]))
show('zeros no shape', lambda: memoryview(b'').cast('i').tolist())
show('zeros 2d', lambda: memoryview(b'').cast('B', [1, 1]))
show('zeros nd to 1d', lambda: m.cast('B', [2, 8])[2:].cast('B'))
show('shape int', lambda: m.cast('B', 16))
show('shape str', lambda: m.cast('B', 'ab'))
show('shape set', lambda: m.cast('B', {16}))
show('shape none', lambda: m.cast('B', None))
show('ndim 64', lambda: memoryview(b'a').cast('B', [1] * 64).ndim)
show('ndim 65', lambda: m.cast('B', [1] * 65))
show('nd to nd', lambda: m.cast('B', [2, 8]).cast('B', [4, 4]))
show('nd to 1d shape', lambda: m.cast('B', [2, 8]).cast('B', [16]).shape)
show('nd to 1d', lambda: m.cast('B', [2, 8]).cast('i').shape)
show('nd non-byte', lambda: m.cast('h', [2, 4]).cast('i'))
show('shape float', lambda: m.cast('B', [16.0]))
show('shape index', lambda: m.cast('B', [Idx()]))
show('shape zero', lambda: m.cast('B', [0, 16]))
show('shape negative', lambda: m.cast('B', [-1]))
show('shape overflow', lambda: m.cast('B', [2**62, 2**62]))
show('shape overflow i', lambda: m.cast('i', [2**61, 2]))
show('shape too big', lambda: m.cast('B', [2**63]))
show('shape bool', lambda: m.cast('B', [True, 16]).shape)
show('product', lambda: m.cast('B', [3]))
show('product i', lambda: m.cast('i', [2, 3]))
show('0d', lambda: m[:4].cast('i', []).tolist())
show('0d wrong size', lambda: m.cast('i', []))
show('0d to 1d', lambda: m[:4].cast('i', []).cast('B').tolist())
show('0d to 1d shape', lambda: m[:4].cast('i', []).cast('c', [4]).tolist())
show('0d to nd', lambda: m[:4].cast('i', []).cast('B', [2, 2]))
show('0d to 0d', lambda: m[:1].cast('B', []).cast('c', []))
show('released', lambda: (lambda r: (r.release(), r.cast('B')))(memoryview(b'')))
`},
	// Multi-dimensional casts: the shapes, strides and contiguity of the
	// views and their data in C and Fortran order.
	{name: "cast_nd", src: `
m = memoryview(bytes(range(24)))
for fmt, shape in [('B', [2, 3, 4]), ('B', (4, 6)), ('i', [2, 3]), ('h', (3, 4)),
                   ('c', [24]), ('d', [3, 1]), ('B', [1, 24]), ('B', [24, 1]),
                   ('Q', [3]), ('b', [2, 2, 2, 3]), ('e', (12,)), ('?', [4, 6])]:
    v = m.cast(fmt, shape)
    print(fmt, shape, v.format, v.ndim, v.shape, v.strides, v.suboffsets,
          v.c_contiguous, v.f_contiguous, v.contiguous, len(v), v.nbytes)
    print('  ', v.tolist())
    print('  ', v.tobytes('F').hex(), v.tobytes('A') == v.tobytes(), v.hex())
    s = v[::-1]
    print('  rev', s.shape, s.strides, s.c_contiguous, s.f_contiguous, s.tolist())
    print('  ', s.tobytes().hex(), s.tobytes('F').hex(), s.tobytes('A').hex())
    s = v[::2]
    print('  step', s.shape, s.strides, s.c_contiguous, s.f_contiguous, s.tolist())
    print('  ', s.tobytes().hex(), s.tobytes('F').hex(), s.hex())
    print('  1d', v.cast('B').shape, v.cast('c').tolist()[:3])
`},
	// Indexing, slicing and assignment of multi-dimensional views, with
	// every error.
	{name: "nd_items", src: `
w = writable(24).cast('B', [2, 3, 4])
for a in range(2):
    for b in range(3):
        for c in range(4):
            w[a, b, c] = a * 12 + b * 4 + c
print(w.tolist())
for key in [(1, 2, 3), (-1, -1, -1), (2, 0, 0), (0, 3, 0), (0, 0, -5), (0, -4, 0),
            0, (0,), (0, 0), (0, 0, 0, 0), (), ..., (0, 0, 0.0), (0, Idx(), 0),
            (2**64, 0, 0), 'a', None, (slice(None), slice(None)), (slice(None), 0),
            (0, slice(None)), (True, False, 1), 1.5]:
    show('w[%r]' % (key,), lambda: w[key])
for key in [slice(None), slice(1, None), slice(None, None, -1), slice(None, None, 2),
            slice(5, None), slice(None, None, 0)]:
    def f():
        s = w[key]
        return s.shape, s.strides, s.c_contiguous, s.f_contiguous, s.tolist()
    show('w[%r]' % (key,), f)
show('len', lambda: len(w))
show('iter', lambda: iter(w))
show('list', lambda: list(w))
show('count', lambda: w.count(0))
show('index', lambda: w.index(0))
show('in', lambda: 0 in w)
show('reversed', lambda: list(reversed(w)))
for key, value in [((1, 2, 3), 99), (0, 1), ((0, 1), 1), ((0, 1, 2, 3), 1),
                   (slice(None), b'x' * 24), ((slice(None), slice(None)), 1),
                   ((slice(None), 0), 1), (..., 1), ((), 1), ((0, 0, 0), 256),
                   ((0, 5, 0), 1), ((0, 0, 0), 'a'), ('a', 1), (Idx(), 1)]:
    def f():
        w[key] = value
        return w[1, 2, 3]
    show('w[%r] = %r' % (key, value), f)
show('del', lambda: w.__delitem__((0, 0, 0)))
show('del slice', lambda: w.__delitem__(slice(None)))
print(w.tolist())
r = memoryview(bytes(24)).cast('B', [2, 3, 4])
show('readonly', lambda: r.__setitem__((0, 0, 0), 1))
show('readonly bad key', lambda: r.__setitem__('a', 1))
`},
	// Zero-dimensional views.
	{name: "zero_dim", src: `
z = memoryview(b'\x05\x00\x00\x00').cast('i', [])
info('0d', z)
show('z[()]', lambda: z[()])
show('z[...]', lambda: z[...] is z)
show('z[0]', lambda: z[0])
show('z[:]', lambda: z[:])
show('z[0,]', lambda: z[0,])
show('z[a]', lambda: z['a'])
show('len', lambda: len(z))
show('bool', lambda: bool(z))
show('tolist', z.tolist)
show('tobytes', lambda: z.tobytes().hex())
show('tobytes F', lambda: z.tobytes('F').hex())
show('hex', z.hex)
show('iter', lambda: iter(z))
show('list', lambda: list(z))
show('count', lambda: z.count(5))
show('index', lambda: z.index(5))
show('in', lambda: 5 in z)
show('eq', lambda: z == memoryview(b'\x05\x00\x00\x00').cast('i', []))
show('eq other', lambda: z == memoryview(b'\x06\x00\x00\x00').cast('i', []))
show('eq 1d', lambda: z == memoryview(b'\x05\x00\x00\x00').cast('i'))
show('eq bytes', lambda: z == b'\x05\x00\x00\x00')
show('hash i', lambda: hash(z))
zb = memoryview(b'a').cast('B', [])
show('hash B', lambda: hash(zb) == hash(b'a'))
show('B tolist', zb.tolist)
w0 = writable(4).cast('i', [])
show('set ()', lambda: w0.__setitem__((), 7) or w0.tolist())
show('set ...', lambda: w0.__setitem__(..., 8) or w0[()])
show('set 0', lambda: w0.__setitem__(0, 9))
show('set slice', lambda: w0.__setitem__(slice(None), b'abcd'))
show('set range', lambda: w0.__setitem__((), 2**31))
show('set type', lambda: w0.__setitem__((), 'a'))
show('del', lambda: w0.__delitem__(()))
show('cast back', lambda: z.cast('B').tolist())
show('cast c', lambda: z.cast('c', [4]).tolist())
show('cast 0d', lambda: z.cast('B', []))
show('repr', lambda: mask(repr(z)))
show('view', lambda: memoryview(z).shape)
show('toreadonly', lambda: z.toreadonly().shape)
`},
	// One-dimensional slices: the views, their data and their errors.
	{name: "slices", src: `
m = memoryview(b'abcdefgh')
for key in [slice(None), slice(1, 3), slice(None, None, 2), slice(None, None, -1),
            slice(5, 1), slice(100, None), slice(-100, None), slice(None, None, 3),
            slice(-2, None, -3), slice(1, -1, 2), slice(7, 2, -2), slice(2**64, None),
            slice(-2**64, 2**64), slice(Idx(), None), slice(None, None, -2**64),
            slice(8, None), slice(None, 0, -1), slice(3, 3)]:
    s = m[key]
    print(key, s.tobytes(), s.tolist(), s.shape, s.strides, s.nbytes, s.c_contiguous,
          s.contiguous, s.hex(), len(s), s == m[key], s.tobytes('F'), s.tobytes('A'))
print(m[::2][::-1].tobytes(), m[1:][1:][1:].tobytes(), m[::-1][::-1].tobytes(),
      m[::-1][2:5].tobytes(), m[::-1][::3].tobytes(), m[5:1][::-1].tobytes())
h = m.cast('h')
print(h[::-1].tolist(), h[1:3].tolist(), h[::2].strides, h[::-2].tolist())
for key in [0, -1, 8, -9, 2**64, -2**64, 'a', 1.0, True, ..., (), (0,), (-1,),
            (0, 0), (8,), None, (slice(1, 2), slice(3, 4)), (0, slice(None)),
            slice('a', None), slice(None, None, 0), Idx(), slice(0, 1.5)]:
    show('m[%r]' % (key,), lambda: m[key])
`},
	// One-dimensional assignments: items, slices and their errors.
	{name: "assign", src: `
w = writable(8)
w[0] = 65
w[1:3] = b'BC'
w[3:5] = memoryview(b'DE')
w[5:8] = memoryview(b'xFyGzH')[1::2]
print(w.tobytes())
show('w[::2] =', lambda: w.__setitem__(slice(None, None, 2), b'1234') or w.tobytes())
show('w[::-1] =', lambda: w.__setitem__(slice(None, None, -1), b'abcdefgh') or w.tobytes())
show('overlap', lambda: w.__setitem__(slice(None), w[::-1]) or w.tobytes())
show('shift right', lambda: w.__setitem__(slice(1, None), w[:-1]) or w.tobytes())
show('shift left', lambda: w.__setitem__(slice(None, -1), w[1:]) or w.tobytes())
show('step overlap', lambda: w.__setitem__(slice(None, None, 2), w[1::2]) or w.tobytes())
show('length', lambda: w.__setitem__(slice(0, 2), b'abc'))
show('format', lambda: w.__setitem__(slice(0, 1), memoryview(b'a').cast('c')))
show('@ format', lambda: w.__setitem__(slice(0, 1), memoryview(b'Z').cast('@B')) or w.tobytes())
show('itemsize', lambda: w.cast('h').__setitem__(slice(0, 1), b'ab'))
show('not a buffer', lambda: w.__setitem__(slice(0, 1), 1))
show('str', lambda: w.__setitem__(slice(0, 1), 'a'))
show('2d value', lambda: w.__setitem__(slice(0, 4), memoryview(b'abcd').cast('B', [2, 2])))
show('empty', lambda: w.__setitem__(slice(3, 3), b'') or w.tobytes())
show('empty from nonempty', lambda: w.__setitem__(slice(3, 3), b'x'))
show('step 0', lambda: w.__setitem__(slice(None, None, 0), b''))
show('bad slice', lambda: w.__setitem__(slice('a', None), b''))
h = w.cast('h')
show('cast h', lambda: h.__setitem__(slice(1, 3), memoryview(b'\x01\x00\x02\x00').cast('h')) or h.tolist())
show('del', lambda: w.__delitem__(0))
show('del slice', lambda: w.__delitem__(slice(0, 1)))
show('readonly', lambda: memoryview(b'a').__setitem__(0, 1))
show('readonly slice', lambda: memoryview(b'a').__setitem__(slice(None), b'b'))
show('readonly del', lambda: memoryview(b'a').__delitem__(0))
show('toreadonly', lambda: w.toreadonly().__setitem__(0, 1))
show('index 8', lambda: w.__setitem__(8, 1))
show('index -9', lambda: w.__setitem__(-9, 1))
show('index big', lambda: w.__setitem__(2**64, 1))
show('index str', lambda: w.__setitem__('a', 1))
show('index float', lambda: w.__setitem__(1.0, 1))
show('index Idx', lambda: w.__setitem__(Idx(), 33) or w[7])
show('tuple', lambda: w.__setitem__((0,), 66) or w[0])
show('tuple 2', lambda: w.__setitem__((0, 0), 1))
show('tuple 8', lambda: w.__setitem__((8,), 1))
show('ellipsis', lambda: w.__setitem__(..., 1))
show('empty tuple', lambda: w.__setitem__((), 1))
show('multislice', lambda: w.__setitem__((slice(None),), b'x'))
show('mixed', lambda: w.__setitem__((0, slice(None)), b'x'))
print(w.tobytes())
`},
	// tobytes(order).
	{name: "tobytes", src: `
m = memoryview(bytes(range(12)))
v2 = m.cast('B', [3, 4])
for name, v in [('1d', m), ('step', m[::3]), ('rev', m[::-1]), ('2d', v2),
                ('2d step', v2[::2]), ('2d rev', v2[::-1]), ('h 2d', m.cast('h', [2, 3])),
                ('h 2d rev', m.cast('h', [2, 3])[::-1]), ('0d', m[:2].cast('h', [])),
                ('empty', m[5:5]), ('empty 2d', v2[5:]), ('3d', m.cast('B', [2, 3, 2])[::-1])]:
    for order in (None, 'C', 'F', 'A'):
        show(name + ' ' + str(order),
             lambda: (v.tobytes() if order is None else v.tobytes(order)).hex())
    show(name + ' keyword', lambda: v.tobytes(order='F').hex())
    show(name + ' None keyword', lambda: v.tobytes(order=None).hex())
show('X', lambda: m.tobytes('X'))
show('CC', lambda: m.tobytes('CC'))
show('c', lambda: m.tobytes('c'))
show('empty', lambda: m.tobytes(''))
show('int', lambda: m.tobytes(1))
show('bytes', lambda: m.tobytes(b'C'))
show('nul', lambda: m.tobytes('C\x00'))
show('surrogate', lambda: m.tobytes('\udc80'))
show('two args', lambda: m.tobytes('C', 'F'))
show('bad keyword', lambda: m.tobytes(ordr='C'))
show('released', lambda: (lambda r: (r.release(), r.tobytes('F')))(memoryview(b'')))
`},
	// hex(sep, bytes_per_sep).
	{name: "hex", src: `
m = memoryview(b'\xb9\x01\xef\x00\xff')
show('plain', m.hex)
show(':', lambda: m.hex(':'))
show(': 2', lambda: m.hex(':', 2))
show(': -2', lambda: m.hex(':', -2))
show(': 10', lambda: m.hex(':', 10))
show(': 0', lambda: m.hex(':', 0))
show('bytes sep', lambda: m.hex(b':'))
show('keyword sep', lambda: m.hex(sep='-'))
show('keyword bytes_per_sep', lambda: m.hex(bytes_per_sep=2))
show('keywords', lambda: m.hex(sep=' ', bytes_per_sep=-1))
show('long sep', lambda: m.hex('::'))
show('empty sep', lambda: m.hex(''))
show('int sep', lambda: m.hex(1))
show('non-ascii sep', lambda: m.hex('\xe9'))
show('str bytes_per_sep', lambda: m.hex(':', 'a'))
show('big bytes_per_sep', lambda: m.hex(':', 2**40))
show('three args', lambda: m.hex(':', 1, 2))
show('step', lambda: m[::2].hex(':'))
show('rev', lambda: m[::-1].hex())
show('2d', lambda: memoryview(bytes(range(6))).cast('B', [2, 3])[::-1].hex('.'))
show('cast i', lambda: memoryview(bytes(range(8))).cast('i').hex(' ', 4))
show('empty', lambda: memoryview(b'').hex(':'))
show('empty slice', lambda: m[3:3].hex())
show('0d', lambda: memoryview(b'\x01\x02').cast('h', []).hex())
class S(bytes):
    def __len__(self):
        show('release in len', mv.release)
        return 1
mv = memoryview(b'\x01\x02\x03')
show('len releases', lambda: mv.hex(S(b':')))
show('after', mv.hex)
mv2 = memoryview(b'\x01\x02\x03\x04')
s2 = mv2[::2]
class S2(bytes):
    def __len__(self):
        show('release in len', s2.release)
        return 1
show('non-contiguous len releases', lambda: s2.hex(S2(b':')))
show('after', s2.tolist)
`},
	// toreadonly().
	{name: "toreadonly", src: `
w = writable(4)
r = w.toreadonly()
info('w', w)
info('r', r)
w[0] = 7
print(r.tolist(), r.readonly, w.readonly)
show('set r', lambda: r.__setitem__(0, 1))
show('set r slice', lambda: r.__setitem__(slice(None), b'abcd'))
rr = r.toreadonly()
print(rr.readonly, rr is r, rr == r)
m = memoryview(b'ab')
mr = m.toreadonly()
print(mr is m, mr.obj is m.obj, hash(mr) == hash(b'ab'), mr.tolist())
c = w.cast('h').toreadonly()
info('cast', c)
print(c.tolist())
w.release()
print(r.tolist())
r.release()
rr.release()
c.release()
show('released', lambda: w.toreadonly())
show('args', lambda: m.toreadonly(1))
`},
	// count() and index().
	{name: "count_index", src: `
m = memoryview(b'abcabca')
show('count a', lambda: m.count(97))
show('count c', lambda: m.cast('c').count(b'a'))
show('count float', lambda: m.count(97.0))
show('count str', lambda: m.count('a'))
show('count none', lambda: m.count(None))
show('count no args', lambda: m.count())
show('count two args', lambda: m.count(1, 2))
show('count keyword', lambda: m.count(value=1))
show('count step', lambda: m[::2].count(97))
show('count empty', lambda: m[3:3].count(97))
show('index', lambda: m.index(98))
show('index start', lambda: m.index(97, 1))
show('index start stop', lambda: m.index(97, 1, 4))
show('index negative', lambda: m.index(97, -3, -1))
show('index wide', lambda: m.index(97, -100, 100))
show('index missing', lambda: m.index(100))
show('index empty range', lambda: m.index(97, 4, 3))
show('index str start', lambda: m.index(97, 'a'))
show('index none start', lambda: m.index(97, None))
show('index none stop', lambda: m.index(97, 0, None))
show('index big', lambda: m.index(97, 2**100))
show('index -big', lambda: m.index(97, -2**100, 2**100))
show('index Idx', lambda: m.index(97, Idx()))
show('index bool', lambda: m.index(97, True))
show('index no args', lambda: m.index())
show('index four args', lambda: m.index(1, 2, 3, 4))
show('index keyword', lambda: m.index(value=1))
show('index c', lambda: m.cast('c').index(b'c'))
show('index rev', lambda: m[::-1].index(98))
# A NaN whose bits differ from those of float('nan'): see nan_identity.
nan = float('nan')
fm = memoryview(bytes.fromhex('010000000000f87f' * 2)).cast('d')
show('count nan', lambda: fm.count(nan))
show('index nan', lambda: fm.index(nan))
show('in nan', lambda: nan in fm)
show('count 0d', lambda: m[:1].cast('B', []).count(97))
show('index 0d', lambda: m[:1].cast('B', []).index(97))
show('index 2d', lambda: m[:6].cast('B', [2, 3]).index(97))
mm = memoryview(b'aaa')
class R:
    def __eq__(self, other):
        show('release in eq', mm.release)
        return False
show('index releases', lambda: mm.index(R()))
mm2 = memoryview(b'aaa')
class R2:
    def __eq__(self, other):
        show('release in eq', mm2.release)
        return False
show('count releases', lambda: mm2.count(R2()))
class E:
    def __eq__(self, other):
        raise KeyError('eq')
show('index raises', lambda: m.index(E()))
show('count raises', lambda: m.count(E()))
`},
	// Comparisons of views with the same native format, of views and
	// other exporters, and of released views.
	{name: "compare", src: `
a = memoryview(b'abc')
show('eq same', lambda: a == memoryview(b'abc'))
show('eq bytes', lambda: a == b'abc')
show('bytes eq', lambda: b'abc' == a)
show('ne bytes', lambda: a != b'abd')
show('eq str', lambda: a == 'abc')
show('eq int', lambda: a == 1)
show('eq none', lambda: a == None)
show('__eq__ int', lambda: a.__eq__(1))
show('__ne__ int', lambda: a.__ne__(1))
show('lt', lambda: a < a)
show('__lt__', lambda: a.__lt__(a))
show('le bytes', lambda: a <= b'abc')
show('shape', lambda: a == memoryview(b'ab'))
show('step', lambda: memoryview(b'aXbXc')[::2] == a)
show('rev', lambda: a[::-1] == memoryview(b'cba'))
show('rev2', lambda: a[::-1] == a)
show('h', lambda: memoryview(b'abcd').cast('h') == memoryview(b'abcd').cast('h'))
show('h ne', lambda: memoryview(b'abcd').cast('h') != memoryview(b'abce').cast('h'))
for fmt in 'B b c h H i I l L q Q n N f d e ? P'.split():
    x = memoryview(bytes(range(16))).cast(fmt)
    y = memoryview(bytes(range(16))).cast('@' + fmt)
    z = memoryview(bytes(range(1, 17))).cast(fmt)
    show(fmt, lambda: (x == y, x != y, x == z, x[::-1] == y[::-1], x[::2] == z[::2]))
show('@B', lambda: a.cast('@B') == a)
show('0d', lambda: memoryview(b'a').cast('B', []) == memoryview(b'a').cast('B', []))
show('0d ne', lambda: memoryview(b'a').cast('B', []) == memoryview(b'b').cast('B', []))
t = bytes(range(6))
show('2d', lambda: memoryview(t).cast('B', [2, 3]) == memoryview(t).cast('B', [2, 3]))
show('2d other', lambda: memoryview(t).cast('B', [2, 3]) == memoryview(bytes(range(1, 7))).cast('B', [2, 3]))
show('2d shape', lambda: memoryview(t).cast('B', [2, 3]) == memoryview(t).cast('B', [3, 2]))
show('2d vs 1d', lambda: memoryview(t).cast('B', [2, 3]) == memoryview(t))
u = bytes([1, 2, 3, 1, 2, 3])
show('2d rev', lambda: memoryview(u).cast('B', [2, 3])[::-1] == memoryview(u).cast('B', [2, 3]))
show('3d', lambda: memoryview(bytes(range(24))).cast('i', [2, 3])[::-1] == memoryview(bytes(range(12, 24)) + bytes(range(12))).cast('i', [2, 3]))
nan = memoryview(bytes.fromhex('000000000000f87f')).cast('d')
show('nan', lambda: (nan == nan, nan != nan))
show('nan f', lambda: memoryview(bytes.fromhex('0000c07f')).cast('f') == memoryview(bytes.fromhex('0000c07f')).cast('f'))
show('nan e', lambda: memoryview(bytes.fromhex('007e')).cast('e') == memoryview(bytes.fromhex('007e')).cast('e'))
show('zeros', lambda: memoryview(bytes(8)).cast('d') == memoryview(bytes.fromhex('0000000000000080')).cast('d'))
show('zeros e', lambda: memoryview(bytes(2)).cast('e') == memoryview(bytes.fromhex('0080')).cast('e'))
show('?', lambda: memoryview(b'\x01\x02').cast('?') == memoryview(b'\x03\x04').cast('?'))
show('? 0', lambda: memoryview(b'\x00').cast('?') == memoryview(b'\x01').cast('?'))
r = memoryview(b'abc')
r.release()
show('released self', lambda: r == r)
show('released ne', lambda: r != r)
show('released other', lambda: r == a)
show('other released', lambda: a == r)
show('released bytes', lambda: r == b'abc')
show('released lt', lambda: r < r)
show('writable', lambda: writable(3) == memoryview(bytes(3)))
show('getbuffer', lambda: a == getbuffer(a, 0))
`},
	// hash() of read-only and writable views.
	{name: "hash", src: `
b = b'abcdef'
m = memoryview(b)
print(hash(m) == hash(b), hash(m) == hash(m))
print(hash(m[::2]) == hash(b'ace'), hash(m[::-1]) == hash(b'fedcba'))
print(hash(m.cast('c')) == hash(b), hash(m.cast('b')) == hash(b), hash(m.cast('@B')) == hash(b))
print(hash(m.cast('B', [2, 3])) == hash(b), hash(m.cast('B', [2, 3])[::-1]) == hash(b'defabc'))
print(hash(memoryview(b'')) == hash(b''), hash(m[2:2]) == hash(b''))
show('h', lambda: hash(m.cast('h')))
show('? format', lambda: hash(m.cast('?')))
show('writable', lambda: hash(writable(2)))
show('writable empty', lambda: hash(writable(0)))
show('writable i', lambda: hash(writable(4).cast('i')))
mm = memoryview(b'xyz')
h = hash(mm)
mm.release()
show('cached after release', lambda: hash(mm) == h)
mm2 = memoryview(b'xyz')
mm2.release()
show('released', lambda: hash(mm2))
show('non-native', lambda: hash(from_format(b'abcd', '<i', 4)))
show('non-native byte', lambda: hash(from_format(b'abcd', '=B', 1)))
show('dict key', lambda: {m: 1}[b])
show('set', lambda: len({m, b, memoryview(b), m[:]}))
class B(bytes):
    def __hash__(self):
        show('release in hash', v.release)
        return 1
v = memoryview(B(b'abc'))
show('exporter hash releases', lambda: hash(v) == hash(b'abc'))
class U(bytes):
    __hash__ = None
show('unhashable exporter', lambda: hash(memoryview(U(b'abc'))))
show('unhashable cached', lambda: hash(memoryview(U(b'abc')).toreadonly()))
`},
	// repr() and iteration.
	{name: "repr_iter", src: `
m = memoryview(b'abc')
print(mask(repr(m)), mask(str(m)), repr(m) == str(m))
it = iter(m)
print(type(it).__name__, iter(it) is it)
print(next(it), list(it))
show('exhausted', lambda: next(it))
show('exhausted again', lambda: list(it))
show('list cast', lambda: list(memoryview(bytes(range(8))).cast('h')))
show('list c', lambda: list(memoryview(b'xy').cast('c')))
show('list rev', lambda: list(m[::-1]))
show('list step', lambda: list(m[::2]))
show('list empty', lambda: list(m[1:1]))
show('reversed', lambda: list(reversed(m)))
show('sorted', lambda: sorted(memoryview(b'cab')))
show('in', lambda: (98 in m, 100 in m, 98.0 in m))
show('enumerate', lambda: list(enumerate(m.cast('c'))))
show('zip', lambda: list(zip(m, m[::-1])))
show('sum', lambda: sum(m))
show('max', lambda: max(memoryview(bytes(range(8))).cast('h')))
m2 = memoryview(b'xyz')
it2 = iter(m2)
print(next(it2))
m2.release()
show('next released', lambda: next(it2))
show('iter released', lambda: iter(m2))
show('2d iter', lambda: iter(m.cast('B', [1, 3])))
show('0d iter', lambda: iter(m[:1].cast('B', [])))
show('non-native iter', lambda: iter(from_format(b'abcd', '<i', 4)))
show('length_hint', lambda: iter(m).__length_hint__())
show('iter type', lambda: (type(it2).__module__, type(it2).__qualname__, type(it2).__doc__))
show('iter new', lambda: type(it2)())
show('iter reduce', lambda: iter(m).__reduce__())
show('iter setstate', lambda: iter(m).__setstate__(1))
`},
	// Pickling: the errors of __reduce_ex__ and __reduce__.
	{name: "pickle", src: `
m = memoryview(b'abc')
for p in range(6):
    show('reduce_ex %d' % p, lambda: m.__reduce_ex__(p))
show('reduce', m.__reduce__)
show('getstate', m.__getstate__)
show('copy', lambda: __import__('copyreg')._reduce_ex(m, 0))
show('cast', lambda: m.cast('c').__reduce_ex__(4))
show('released', lambda: (lambda r: (r.release(), r.__reduce_ex__(2)))(memoryview(b'')))
`},
	// The type, its methods and getters, their docstrings and text
	// signatures.
	{name: "type", src: `
print(memoryview.__name__, memoryview.__qualname__, memoryview.__module__)
print(repr(memoryview.__doc__))
print(memoryview.__text_signature__)
for name in ('release', 'tobytes', 'hex', 'tolist', 'cast', 'toreadonly', '_from_flags',
             'count', 'index', '__enter__', '__exit__', '__class_getitem__'):
    f = getattr(memoryview, name)
    print(name, type(memoryview.__dict__[name]).__name__, repr(f.__doc__), f.__text_signature__)
for name in ('obj', 'nbytes', 'readonly', 'itemsize', 'format', 'ndim', 'shape', 'strides',
             'suboffsets', 'c_contiguous', 'f_contiguous', 'contiguous'):
    d = memoryview.__dict__[name]
    print(name, type(d).__name__, repr(d.__doc__))
print(memoryview[int], memoryview[int].__origin__ is memoryview, memoryview[int, str])
print(memoryview.__basicsize__, memoryview.__itemsize__, memoryview.__weakrefoffset__)
print(memoryview.__base__, memoryview.__mro__, memoryview.__flags__)
it = type(iter(memoryview(b'')))
print(it.__name__, it.__basicsize__, it.__itemsize__, it.__weakrefoffset__, it.__flags__)
print(sorted(it.__dict__))
import _weakref
m = memoryview(b'a')
r = _weakref.ref(m)
print(r() is m, _weakref.getweakrefcount(m))
show('setattr', lambda: setattr(m, 'x', 1))
show('setattr format', lambda: setattr(m, 'format', 'B'))
show('delattr shape', lambda: delattr(m, 'shape'))
show('dict', lambda: m.__dict__)
show('class_getitem instance', lambda: m.__class_getitem__(int))
show('exit args', lambda: memoryview(b'').__exit__(1, 2, 3, 4))
show('exit kwargs', lambda: memoryview(b'').__exit__(a=1))
show('enter args', lambda: memoryview(b'').__enter__(1))
show('release args', lambda: memoryview(b'').release(1))
show('tolist args', lambda: memoryview(b'').tolist(1))
`},
	// PyMemoryView_GetContiguous through get_contiguous: views based on
	// the exporter or on a contiguous copy, and the counts of exports of
	// the views it makes and drops.
	{name: "get_contiguous", src: `
m = memoryview(bytes(range(12)))
v2 = m.cast('B', [3, 4])
cases = [('1d', m), ('step', m[::2]), ('rev', m[::-1]), ('2d', v2), ('2d step', v2[::2]),
         ('2d rev', v2[::-1]), ('i step', m.cast('i')[::2]), ('h 2d rev', m.cast('h', [2, 3])[::-1]),
         ('0d', m[:4].cast('i', [])), ('bytes', b'abc'), ('writable', writable(4)),
         ('writable step', writable(4)[::2]), ('empty', m[3:3])]
for name, obj in cases:
    for bt in (PyBUF_READ, PyBUF_WRITE):
        for order in 'CFA':
            def f():
                c = get_contiguous(obj, bt, order)
                r = (c.format, c.itemsize, c.ndim, c.shape, c.strides, c.readonly,
                     c.c_contiguous, c.f_contiguous, c.tolist(), c.tobytes('A').hex(),
                     c.obj is getattr(obj, 'obj', obj), c is obj)
                c.release()
                return r
            show('%s %s %s' % (name, 'READ' if bt == PyBUF_READ else 'WRITE', order), f)
show('int', lambda: get_contiguous(1, PyBUF_READ, 'C'))
show('released', lambda: (lambda r: (r.release(), get_contiguous(r, PyBUF_READ, 'C')))(memoryview(b'a')))
base = memoryview(bytes(range(6)))
e = getbuffer(base, 0x11c)
c = get_contiguous(e, PyBUF_READ, 'C')
e.release()
show('base while c', base.release)
c.release()
show('base free', base.release)
base2 = memoryview(bytes(range(6)))
e2 = getbuffer(base2, 0x11c)
s = e2[::2]
c2 = get_contiguous(s, PyBUF_READ, 'C')
show('copy', lambda: (c2.tolist(), type(c2.obj).__name__))
show('write', lambda: get_contiguous(s, PyBUF_WRITE, 'C'))
show('write contiguous', lambda: get_contiguous(e2, PyBUF_WRITE, 'C'))
e2.release()
show('base2 while s', base2.release)
s.release()
show('base2 free', base2.release)
show('copy after', c2.tolist)
base3 = writable(6)
e3 = getbuffer(base3, 0x11d)
s3 = e3[::2]
show('writable non-contiguous', lambda: get_contiguous(s3, PyBUF_WRITE, 'C'))
w3 = get_contiguous(e3, PyBUF_WRITE, 'F')
w3[0] = 9
show('write through', lambda: (base3[0], w3.obj is e3))
for v in (w3, s3, e3):
    v.release()
show('base3 free', base3.release)
`},
	// Views of exporters whose formats memoryview does not unpack.
	{name: "unsupported_formats", src: `
for fmt, size in [('<i', 4), ('s', 1), ('3s', 3), ('2B', 2), ('=b', 1), ('>h', 2)]:
    v = from_format(bytes(range(12)), fmt, size)
    print(fmt, v.format, v.itemsize, v.shape, v.strides, v.readonly, v.tobytes().hex())
    show('tolist', v.tolist)
    show('item', lambda: v[0])
    show('multi', lambda: v[0,])
    show('iter', lambda: iter(v))
    show('list', lambda: list(v))
    show('count', lambda: v.count(0))
    show('index', lambda: v.index(0))
    show('in', lambda: 0 in v)
    show('hash', lambda: hash(v))
    show('cast B', lambda: v.cast('B').tolist())
    show('cast i', lambda: v.cast('i'))
    show('cast c 2d', lambda: v.cast('c', [2, 6]).shape)
    show('slice', lambda: (v[1:].shape, v[1:].format, v[::-1].tobytes().hex()))
    show('getbuffer', lambda: getbuffer(v, 0x11c).format)
    show('getbuffer simple', lambda: getbuffer(v, 0).format)
    show('hex', v.hex)
    show('tobytes F', lambda: v.tobytes('F').hex())
w = from_format(bytes(4), 's', 1, True)
show('set s', lambda: w.__setitem__(0, b'x'))
show('set slice s', lambda: w.__setitem__(slice(0, 1), from_format(b'x', 's', 1)) or w.tobytes())
show('set slice B', lambda: w.__setitem__(slice(0, 1), b'x'))
w2 = from_format(bytes(8), '<i', 4, True)
show('set <i', lambda: w2.__setitem__(0, 1))
show('set slice <i', lambda: w2.__setitem__(slice(0, 1), from_format(b'\x01\x00\x00\x00', '<i', 4)) or w2.tobytes())
show('set tuple <i', lambda: w2.__setitem__((0,), 1))
`},
	// Releases inside the conversions of an assignment (gh-92888).
	{name: "release_during", src: `
w = writable(4)
class I:
    def __index__(self):
        show('release in index', w.release)
        return 1
show('value', lambda: w.__setitem__(0, I()))
w = writable(4)
show('key', lambda: w.__setitem__(I(), 5))
w = writable(4)
show('tuple key', lambda: w.__setitem__((I(),), 5))
w = writable(4)
show('slice', lambda: w.__setitem__(slice(I(), 3), b'ab'))
for fmt in ('b', 'h', 'i', 'l', 'H', 'I', 'L', 'q', 'Q', 'n', 'N'):
    w = writable(8).cast(fmt)
    show(fmt, lambda: w.__setitem__(0, I()))
w = writable(8).cast('d')
class F:
    def __float__(self):
        show('release in float', w.release)
        return 1.0
show('d', lambda: w.__setitem__(0, F()))
w = writable(4).cast('f')
show('f', lambda: w.__setitem__(0, F()))
w = writable(2).cast('e')
show('e', lambda: w.__setitem__(0, F()))
w = writable(1).cast('?')
class T:
    def __bool__(self):
        show('release in bool', w.release)
        return True
show('?', lambda: w.__setitem__(0, T()))
w = writable(8).cast('P')
show('P', lambda: w.__setitem__(0, I()))
w = writable(1).cast('c')
show('c', lambda: w.__setitem__(0, I()))
`},
	// The PEP 688 methods of the buffer protocol (typeslots.go): the slot
	// wrappers of memoryview and bytes, in the order of slotdefs.
	{name: "buffer_methods", src: `
print(hasattr(memoryview, '__buffer__'), hasattr(memoryview, '__release_buffer__'),
      hasattr(bytes, '__buffer__'), hasattr(bytes, '__release_buffer__'),
      hasattr(object, '__buffer__'), hasattr(int, '__buffer__'))
print(list(memoryview.__dict__))
for f in (memoryview.__buffer__, memoryview.__release_buffer__, bytes.__buffer__):
    print(type(f).__name__, f.__name__, f.__qualname__, f.__objclass__, repr(f.__doc__),
          f.__text_signature__)
m = memoryview(b'ab')
show('bound', lambda: m.__buffer__)
show('bound release', lambda: m.__release_buffer__)
show('bytes bound', lambda: b'ab'.__buffer__)
show('call', lambda: m.__buffer__(0x11c).tolist())
show('unbound', lambda: memoryview.__buffer__(m, 0).tolist())
show('unbound bytes', lambda: bytes.__buffer__(b'xy', 0).tolist())
show('wrong self', lambda: memoryview.__buffer__(b'x', 0))
show('wrong self release', lambda: memoryview.__release_buffer__(b'x', m))
`},
	// A class with __buffer__ and __release_buffer__: the buffers it
	// exports (through slot_bf_getbuffer and a _buffer_wrapper) and their
	// release.
	{name: "pep688_class", src: `
class C:
    def __init__(self, data=b'abc'):
        self.data = data
        self.log = []
    def __buffer__(self, flags):
        self.log.append(('buffer', flags))
        return memoryview(self.data)
    def __release_buffer__(self, view):
        self.log.append(('release', type(view).__name__, view.tolist(), view.obj is self.data))
c = C()
m = memoryview(c)
info('m', m)
print(c.log)
w = m.obj
show('obj', lambda: w)
show('obj type', lambda: (type(w), type(w).__module__, type(w).__qualname__, type(w).__basicsize__,
                          type(w).__itemsize__, type(w).__flags__, type(w).__base__, type(w).__doc__))
show('obj dict', lambda: list(type(w).__dict__))
show('new', lambda: type(w)())
print(m.tolist(), m.tobytes(), m == b'abc', hash(m) == hash(b'abc'), m[1], m.hex())
m.release()
print(c.log)
m2 = memoryview(c)
m3 = memoryview(m2)
m2.release()
print(c.log[-1])
m3.release()
print(c.log[-1], len(c.log))
with memoryview(c) as m4:
    print(m4.tobytes(), c.log[-1])
print(c.log[-1])
c.log.clear()
show('compare', lambda: memoryview(b'abc') == c)
show('compare ne', lambda: memoryview(b'abd') != c)
print(c.log)
c.log.clear()
show('bytes', lambda: bytes(c))
show('join', lambda: b'-'.join([c, b'de', c]))
print(c.log)
show('empty', lambda: memoryview(C(b'')).tolist())
show('cast', lambda: memoryview(C(b'abcd')).cast('h').tolist())
class D:
    def __buffer__(self, flags):
        print('D.__buffer__', flags)
        return memoryview(b'def')
d = memoryview(D())
print(d.tolist(), type(d.obj).__name__)
d.release()
show('no release method', lambda: D().__release_buffer__)
class R:
    def __buffer__(self, flags):
        return b'abc'
show('not a memoryview', lambda: memoryview(R()))
class E:
    def __buffer__(self, flags):
        raise KeyError('k')
show('raises', lambda: memoryview(E()))
show('raises bytes', lambda: bytes(E()))
class F:
    def __buffer__(self, flags):
        return memoryview(b'abc').cast('c')
    def __release_buffer__(self, view):
        print('F release', view.format, view.tolist())
mf = memoryview(F())
print(mf.format, mf.tolist())
show('writable', lambda: memoryview._from_flags(F(), 1))
mf.release()
`},
	// A __release_buffer__ that raises: the unraisable hook reports the
	// error. 3.15's hook prints through traceback._print_exception_bltin,
	// and the C printer it falls back to shows no source lines of -c code.
	{name: "pep688_release_error", src: `
class W:
    def __buffer__(self, flags):
        return memoryview(b'w')
    def __release_buffer__(self, view):
        raise KeyError('release')
mw = memoryview(W())
print(mw.tolist())
mw.release()
print('after release error', mask(repr(mw)))
`},
	// The view that __release_buffer__ gets when the buffer comes from a C
	// bf_getbuffer (a bytes subclass): a restricted memoryview, released
	// after the call.
	{name: "pep688_restricted", src: `
class B(bytes):
    def __release_buffer__(self, view):
        global saved
        saved = view
        print('in release', view.tolist(), view.readonly, view.obj, view.format, view.shape,
              view.nbytes)
        for name, f in [('cast', lambda: view.cast('B')), ('view', lambda: memoryview(view)),
                        ('slice', lambda: view[:1]), ('toreadonly', view.toreadonly),
                        ('buffer', lambda: getbuffer(view, 0)), ('from_flags', lambda: memoryview._from_flags(view, 0)),
                        ('tobytes', view.tobytes), ('hex', view.hex), ('item', lambda: view[0]),
                        ('eq', lambda: view == b'xy'), ('list', lambda: list(view))]:
            show('  ' + name, f)
b = B(b'xy')
mb = memoryview(b)
print(mb.obj is b, mb.tolist())
mb.release()
show('saved after', saved.tolist)
show('saved repr', lambda: repr(saved))
memoryview(B(b'')).release()
print(B.__buffer__ is bytes.__buffer__, '__buffer__' in B.__dict__, '__release_buffer__' in B.__dict__)
with memoryview(B(b'q')) as mq:
    print('with', mq.tobytes())
show('compare', lambda: memoryview(b'xy') == b)
class P:
    def __release_buffer__(self, view):
        print('P release', view.tolist())
class Q(P, bytes):
    pass
memoryview(Q(b'q')).release()
class Z(bytes):
    def __release_buffer__(self, view):
        raise KeyError('z')
memoryview(Z(b'z')).release()
print('done')
`},
	// The errors of the slot wrappers __buffer__ and __release_buffer__.
	{name: "pep688_errors", src: `
show('no args', lambda: b'x'.__buffer__())
show('two args', lambda: b'x'.__buffer__(0, 1))
show('keyword', lambda: b'x'.__buffer__(flags=0))
show('str', lambda: b'x'.__buffer__('a'))
show('float', lambda: b'x'.__buffer__(1.0))
show('none', lambda: b'x'.__buffer__(None))
show('big', lambda: b'x'.__buffer__(2**31))
show('max', lambda: b'x'.__buffer__(2**31 - 1))
show('neg big', lambda: b'x'.__buffer__(-2**31 - 1))
show('min', lambda: b'x'.__buffer__(-2**31).tolist())
show('huge', lambda: b'x'.__buffer__(2**64))
show('neg huge', lambda: b'x'.__buffer__(-2**64))
show('index', lambda: b'x'.__buffer__(Idx()))
show('bool', lambda: b'x'.__buffer__(True))
show('writable', lambda: b'x'.__buffer__(1))
show('format', lambda: b'x'.__buffer__(4).format)
show('mv writable', lambda: memoryview(b'x').__buffer__(1))
show('mv released', lambda: (lambda r: (r.release(), r.__buffer__(0)))(memoryview(b'')))
show('rel no args', lambda: memoryview(b'').__release_buffer__())
show('rel two args', lambda: memoryview(b'').__release_buffer__(1, 2))
show('rel int', lambda: memoryview(b'').__release_buffer__(1))
show('rel bytes', lambda: memoryview(b'').__release_buffer__(b''))
show('rel other', lambda: memoryview(b'a').__release_buffer__(memoryview(b'b')))
mm = memoryview(b'ab')
e = mm.__buffer__(0)
show('rel own', lambda: mm.__release_buffer__(e))
show('rel again', lambda: mm.__release_buffer__(e))
show('e after', e.tolist)
show('mm release', mm.release)
mm2 = memoryview(b'ab')
e2 = getbuffer(mm2, 0)
e3 = memoryview(e2)
show('rel shared', lambda: mm2.__release_buffer__(e3))
show('mm2 release', mm2.release)
e3.release()
show('mm2 release after', mm2.release)
`},
	// Setting and deleting __buffer__ and __release_buffer__ on a class
	// (update_slot), and their inheritance.
	{name: "pep688_slots", src: `
class K:
    pass
show('K none', lambda: memoryview(K()))
show('K bytes', lambda: bytes(K()))
K.__buffer__ = lambda self, flags: memoryview(b'kk')
show('K set', lambda: memoryview(K()).tolist())
class L(K):
    pass
show('L inherits', lambda: memoryview(L()).tolist())
K.__release_buffer__ = lambda self, view: print('K release', view.tolist())
memoryview(L()).release()
del K.__release_buffer__
memoryview(L()).release()
del K.__buffer__
show('K del', lambda: memoryview(K()))
show('L del', lambda: memoryview(L()))
class N:
    __buffer__ = None
show('None', lambda: memoryview(N()))
class S(bytes):
    def __buffer__(self, flags):
        print('S.__buffer__', flags)
        return memoryview(b'override')
show('S', lambda: memoryview(S(b'orig')).tolist())
show('S unbound bytes', lambda: bytes.__buffer__(S(b'orig'), 0).tolist())
class T:
    def __buffer__(self, flags):
        return memoryview(b'abc')
    def __release_buffer__(self, view):
        print('T release', view.tolist())
class U(T):
    def __release_buffer__(self, view):
        print('U release')
        super().__release_buffer__(view)
memoryview(U()).release()
class V(T):
    __release_buffer__ = None
memoryview(V()).release()
print('done')
`},
	// The __release_buffer__ of a _buffer_wrapper, called directly.
	{name: "pep688_wrapper", src: `
class C2:
    def __buffer__(self, flags):
        return memoryview(b'abc')
    def __release_buffer__(self, view):
        print('C2 release', view.tolist())
m = memoryview(C2())
w = m.obj
show('other', lambda: w.__release_buffer__(memoryview(b'')))
show('own', lambda: w.__release_buffer__(m))
show('m after', m.tolist)
show('again', lambda: w.__release_buffer__(m))
show('getbuffer', lambda: getbuffer(w, 0))
show('view', lambda: memoryview(w))
`},
	// object.__sizeof__ counts Py_SIZE(mv) = 3 * ndim items.
	{name: "sizeof", src: `
print(memoryview(b'abcd').__sizeof__(), memoryview(b'').__sizeof__(),
      memoryview(bytes(12)).cast('B', [3, 4]).__sizeof__())
`},
	// Comparisons of views with different or non-native formats, which
	// unpack the items with the struct module.
	{name: "compare_struct", src: `
x = memoryview(b'\x01\x02')
show('B vs b', lambda: x == x.cast('b'))
show('B vs c', lambda: x.cast('c') == x)
show('h vs H', lambda: memoryview(b'\x01\x00').cast('h') == memoryview(b'\x01\x00').cast('H'))
show('non-native', lambda: from_format(b'abcd', '<i', 4) == from_format(b'abcd', '<i', 4))
show('non-native ne', lambda: from_format(b'abcd', '<i', 4) != from_format(b'abce', '<i', 4))
show('non-native vs native', lambda: from_format(b'abcd', '<i', 4) == memoryview(b'abcd').cast('i'))
show('3s', lambda: from_format(b'abcdef', '3s', 3) == from_format(b'abcdef', '3s', 3))
h = memoryview(b'abcd').cast('h')
show('getbuffer simple', lambda: h == getbuffer(h, 0))
show('getbuffer simple format', lambda: getbuffer(h, 0).format)
`},
	// A view that nothing references any more gives back its exports when
	// CPython deallocates it (memory_dealloc).
	{name: "exports_dealloc", src: `
m = memoryview(b'abcd')
e = getbuffer(getbuffer(m, 0), 0)
e.release()
show('chain released', m.release)
m2 = memoryview(b'abcd')
getbuffer(m2, 0)
show('dropped export', m2.release)
`, difference: "a dropped view is collected asynchronously, and these chained " +
		"buffer-wrapper views have no Go cleanup because their release can run " +
		"Python code, so the export of m and m2 is never given back"},
	// Two floats with the same bits are the same object in orochi.
	{name: "nan_identity", src: `
nan = float('nan')
fm = memoryview(bytes.fromhex('000000000000f87f' * 2)).cast('d')
show('count nan', lambda: fm.count(nan))
show('index nan', lambda: fm.index(nan))
show('in nan', lambda: nan in fm)
show('tolist', lambda: fm.tolist() == fm.tolist())
show('eq', lambda: fm == fm)
`, difference: "an int or float held in the value has no object of its own " +
		"(DESIGN.md, Identity): the identity shortcuts of count, index, in and " +
		"list's == find the NaNs with the bits of float('nan') identical"},
	// Views of bytearray.
	{name: "bytearray", src: `
b = bytearray(b'abc')
m = memoryview(b)
m[0] = 65
print(b, m.obj is b, m.readonly)
show('resize while exported', lambda: b.append(1))
show('hash of readonly', lambda: hash(m.toreadonly()))
m.release()
b.append(100)
print(b)
`},
}

// TestMemoryviewLong32 runs a program that uses the formats 'l' and 'L'
// with memory_SIZEOF_LONG set to 4, as on Windows, where C's long has 32
// bits, and compares its output with that of CPython running the program
// with 'i' and 'I' in their place. The format 'P' (a void * as a long
// long there) runs in both unchanged.
func TestMemoryviewLong32(t *testing.T) {
	const src = `
vals = [0, 1, -1, 2**31 - 1, -2**31, 2**31, -2**31 - 1, 2**32 - 1, 2**32,
        2**63, 2**64 - 1, 2**64, -2**63 - 1, 'a', 1.5, Idx()]
for fmt in FORMATS:
    w = writable(16).cast(fmt)
    print(len(w), w.itemsize, w.nbytes, w.shape, w.strides)
    for v in vals:
        def f():
            w[0] = v
            return w[0], w.tolist(), w.tobytes().hex()
        show(repr(v), f)
    print(memoryview(bytes(range(16))).cast(fmt).tolist())
    print(memoryview(bytes(range(240, 256))).cast(fmt).tolist())
    print(w == w, w.cast('B').cast(fmt) == w, w[::-1] == w[::-1], len(memoryview(bytes(8)).cast(fmt)))
    show('cast', lambda: memoryview(bytes(6)).cast(fmt))
`
	defer func(n int) { memory_SIZEOF_LONG = n }(memory_SIZEOF_LONG)
	memory_SIZEOF_LONG = 4
	want, wantErr, _ := runCPythonFull(t, memoryviewPrelude+"FORMATS = ('i', 'I', 'P')\n"+src)
	want = strings.NewReplacer("format 'i'", "format 'l'", "format 'I'", "format 'L'").Replace(want)
	got, gotErr := runMemoryviewProgram(t, memoryviewPrelude+"FORMATS = ('l', 'L', 'P')\n"+src)
	if got != want {
		t.Errorf("stdout differs:\n%s", lineDiff(got, want))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// TestMemoryviewFromBuffer checks PyMemoryView_FromBuffer and
// PyMemoryView_FromMemory, which no Python code reaches directly: the
// views they make and their errors.
func TestMemoryviewFromBuffer(t *testing.T) {
	ts := newInitializedThreadState(t)
	attrs := func(v Value) string {
		t.Helper()
		var parts []string
		for _, name := range []string{"format", "itemsize", "ndim", "shape", "strides",
			"suboffsets", "readonly", "obj", "c_contiguous", "nbytes"} {
			parts = append(parts, reprOf(t, ts, mustOK(t, ts, PyObject_GetAttrString(ts, v, name))))
		}
		tolist := mustOK(t, ts, PyObject_GetAttrString(ts, v, "tolist"))
		parts = append(parts, reprOf(t, ts, mustOK(t, ts, PyObject_CallNoArgs(ts, tolist))))
		return strings.Join(parts, " ")
	}
	wantError := func(v Value, exc *TypeObject, msg string) {
		t.Helper()
		if !v.IsNULL() {
			t.Errorf("got %s, want %s: %s", reprOf(t, ts, v), exc.TpName, msg)
			return
		}
		if got := formatExceptionForPanic(ts); got != exc.TpName+": "+msg {
			t.Errorf("got %s, want %s: %s", got, exc.TpName, msg)
		}
		PyErr_Clear(ts)
	}

	// A nil Buf is C's NULL buf when the buffer has bytes (and the memory
	// of an empty one, below).
	wantError(PyMemoryView_FromBuffer(ts, &Py_buffer{Len: 1, Itemsize: 1, Readonly: 1, Ndim: 1}),
		PyExc_ValueError, "PyMemoryView_FromBuffer(): info->buf must not be NULL")
	wantError(PyMemoryView_FromBuffer(ts, &Py_buffer{Buf: []byte{}, Itemsize: 1, Ndim: 65}),
		PyExc_ValueError, "memoryview: number of dimensions must not exceed 64")

	data := []byte{1, 2, 3, 4, 5, 6}
	for _, c := range []struct {
		info Py_buffer
		want string
	}{
		// No format, shape or strides: 'B' and the shape and strides of
		// the items of itemsize bytes.
		{Py_buffer{Buf: data, Len: 6, Itemsize: 2, Ndim: 1},
			"'B' 2 1 (3,) (2,) () False None True 6 [1, 3, 5]"},
		{Py_buffer{Buf: data, Len: 6, Itemsize: 1, Readonly: 1, Ndim: 2, Shape: []int{2, 3}, Format: "B"},
			"'B' 1 2 (2, 3) (3, 1) () True None True 6 [[1, 2, 3], [4, 5, 6]]"},
		{Py_buffer{Buf: data, Len: 6, Itemsize: 1, Readonly: 1, Ndim: 2, Shape: []int{3, 2},
			Strides: []int{1, 3}, Format: "@b"},
			"'@b' 1 2 (3, 2) (1, 3) () True None False 6 [[1, 4], [2, 5], [3, 6]]"},
		{Py_buffer{Buf: data[2:], Len: 2, Itemsize: 2, Readonly: 1, Ndim: 0, Format: "h"},
			"'h' 2 0 () () () True None True 2 1027"},
		{Py_buffer{Buf: data, Len: 0, Itemsize: 4, Readonly: 1, Ndim: 1, Shape: []int{0}, Format: "i"},
			"'i' 4 1 (0,) (4,) () True None True 0 []"},
		{Py_buffer{Len: 0, Itemsize: 1, Readonly: 1, Ndim: 1},
			"'B' 1 1 (0,) (1,) () True None True 0 []"},
	} {
		info := c.info
		// info.obj is a borrowed reference, which the view never releases.
		info.Obj = PyBytes_FromString("x")
		v := mustOK(t, ts, PyMemoryView_FromBuffer(ts, &info))
		if got := attrs(v); got != c.want {
			t.Errorf("PyMemoryView_FromBuffer(%+v):\n got %s\nwant %s", c.info, got, c.want)
		}
		if !_PyMemoryView_CAST(v).mbuf.master.Obj.IsNULL() {
			t.Errorf("the master buffer keeps info.obj")
		}
		mustOK(t, ts, memoryview_release_impl(ts, _PyMemoryView_CAST(v)))
	}

	ro := mustOK(t, ts, PyMemoryView_FromMemory(ts, data, PyBUF_READ))
	if got, want := attrs(ro), "'B' 1 1 (6,) (1,) () True None True 6 [1, 2, 3, 4, 5, 6]"; got != want {
		t.Errorf("PyMemoryView_FromMemory(PyBUF_READ):\n got %s\nwant %s", got, want)
	}
	if PyObject_SetItem(ts, ro, PyLong_FromLong(0), PyLong_FromLong(9)) >= 0 {
		t.Errorf("a PyBUF_READ view is writable")
	}
	PyErr_Clear(ts)
	w := mustOK(t, ts, PyMemoryView_FromMemory(ts, data, PyBUF_WRITE))
	if PyObject_SetItem(ts, w, PyLong_FromLong(-1), PyLong_FromLong(9)) < 0 {
		t.Fatalf("w[-1] = 9: %s", formatExceptionForPanic(ts))
	}
	if data[5] != 9 {
		t.Errorf("w[-1] = 9 wrote %v", data)
	}
	if got := reprOf(t, ts, mustOK(t, ts, PyObject_GetItem(ts, ro, PyLong_FromLong(5)))); got != "9" {
		t.Errorf("ro[5] = %s after w[-1] = 9", got)
	}
}

// TestMemoryviewSliceMemory checks that a slice of a view starts where C's
// does when it has items, and keeps the start of the view when it has none
// (see the top of memoryobject.go): the memory of a slice goes on to the
// end of the exporter's memory, and an empty slice never points past it.
func TestMemoryviewSliceMemory(t *testing.T) {
	ts := newInitializedThreadState(t)
	data := []byte("abcdefgh")
	m := mustOK(t, ts, PyMemoryView_FromMemory(ts, data, PyBUF_READ))
	start := uintptr(unsafe.Pointer(&data[0]))
	for _, c := range []struct {
		start, stop, step int
		offset, buflen    int
	}{
		{0, 8, 1, 0, 8},
		{2, 5, 1, 2, 6},
		{7, -9, -1, 7, 1},
		{1, 8, 3, 1, 7},
		{8, 8, 1, 0, 8},
		{3, 3, 1, 0, 8},
		{-1, 7, -1, 0, 8},
		{5, 1, 1, 0, 8},
	} {
		key := PySlice_New(PyLong_FromLong(int64(c.start)), PyLong_FromLong(int64(c.stop)), PyLong_FromLong(int64(c.step)))
		s := mustOK(t, ts, PyObject_GetItem(ts, m, key))
		view := &_PyMemoryView_CAST(s).view
		got := uintptr(bufStart(view)) - start
		if int(got) != c.offset || len(view.Buf) != c.buflen {
			t.Errorf("m[%d:%d:%d]: offset %d, len(buf) %d; want %d, %d",
				c.start, c.stop, c.step, got, len(view.Buf), c.offset, c.buflen)
		}
	}
}

// TestMemoryviewSliceEmptyArray slices an array that has a 0 in its shape,
// whose strides no exporter needs to check: the slice does not move its
// start out of the memory.
func TestMemoryviewSliceEmptyArray(t *testing.T) {
	ts := newInitializedThreadState(t)
	data := []byte("abcdefgh")
	m := mustOK(t, ts, PyMemoryView_FromBuffer(ts, &Py_buffer{
		Buf: data, Len: 0, Itemsize: 1, Readonly: 1, Ndim: 2, Format: "B",
		Shape: []int{5, 0}, Strides: []int{1 << 40, 1},
	}))
	key := PySlice_New(PyLong_FromLong(2), Py_None, Py_None)
	s := mustOK(t, ts, PyObject_GetItem(ts, m, key))
	view := &_PyMemoryView_CAST(s).view
	if bufStart(view) != unsafe.Pointer(&data[0]) || view.Shape[0] != 3 || view.Len != 0 {
		t.Errorf("m[2:] has shape %v, len %d and another start", view.Shape, view.Len)
	}
}

// TestMemoryviewCompareNaN compares views whose items are tuples: a NaN in
// a tuple is not equal to the same NaN in another view of the memory, as in
// C, where the struct module makes new floats.
func TestMemoryviewCompareNaN(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, c := range []struct {
		x, y float64
		want Value
	}{
		{1.5, 2.5, Py_True},
		{1.5, math.NaN(), Py_False},
		{math.NaN(), 2.5, Py_False},
	} {
		data := binary.NativeEndian.AppendUint64(nil, math.Float64bits(c.x))
		data = binary.NativeEndian.AppendUint64(data, math.Float64bits(c.y))
		view := func() Value {
			return mustOK(t, ts, PyMemoryView_FromBuffer(ts, &Py_buffer{
				Buf: data, Len: 16, Itemsize: 16, Readonly: 1, Ndim: 1, Format: "dd",
				Shape: []int{1}, Strides: []int{16},
			}))
		}
		if got := mustOK(t, ts, PyObject_RichCompare(ts, view(), view(), Py_EQ)); !Is(got, c.want) {
			t.Errorf("views of (%v, %v) compare equal: %v", c.x, c.y, Is(got, Py_True))
		}
	}
}
