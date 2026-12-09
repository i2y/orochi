package vm

// Tests of structmodule.go: Python programs that use the _struct module
// (and Lib/struct.py over it) run with orochi and with CPython 3.14, whose
// outputs must be the same. binasciimodule_test.go runs its programs with
// the helpers of this file.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// structStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports what the programs of
// these tests import.
var structStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _struct, struct, binascii, _weakref\n")
	return status == 0
})

// checkStructProgram runs src, which imports _struct or struct, with
// orochi and with CPython 3.14 and fails the test when their standard
// output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the modules that the programs import in sys.modules
// itself (the built-in modules _struct, binascii and _weakref, and struct,
// run from CPython's Lib/struct.py), and runs src as the -c command runs
// it; once the start-up imports them, the test is checkSameAsCPython's.
// (A copy of collectionsmodule_test.go's checkCollectionsProgram.)
func checkStructProgram(t *testing.T, src string) {
	t.Helper()
	if structStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runStructProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// structProgramModules are the built-in modules that runStructProgram puts
// in sys.modules.
var structProgramModules = []struct {
	name string
	init func(*ThreadState) Value
}{
	{"_struct", PyInit__struct},
	{"binascii", PyInit_binascii},
	{"_weakref", PyInit__weakref},
}

// runStructProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has the modules of structProgramModules and struct
// (see checkStructProgram), and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runStructProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	structpy, err := os.ReadFile(filepath.Join("..", "..", "third_party", "cpython-src", "Lib", "struct.py"))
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
		for _, m := range structProgramModules {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		mod := PyImport_AddModuleRef(ts, "struct")
		if mod.IsNULL() {
			failure = "struct: " + formatExceptionForPanic(ts)
			return
		}
		d := PyModule_GetDict(ts, mod)
		if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 ||
			PyRun_StringFlags(ts, structpy, Py_file_input, d, d, nil).IsNULL() {
			failure = "struct: " + formatExceptionForPanic(ts)
			return
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// structPrelude imports the modules and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises,
// with the addresses in reprs masked (" at 0x?"), Index, whose
// instances have an __index__ method that returns (or raises) v, and hx
// and unhx, which convert bytes to and from hexadecimal (written out in
// Python so that these tests do not depend on bytes.hex and
// bytes.fromhex).
const structPrelude = `import _struct
import struct
from struct import Struct, calcsize, pack, unpack, unpack_from, iter_unpack, pack_into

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

class Index:
    def __init__(self, v):
        self.v = v
    def __index__(self):
        if isinstance(self.v, BaseException):
            raise self.v
        return self.v
    def __repr__(self):
        return 'Index(%r)' % (self.v,)

def hx(b):
    return ''.join(['%02x' % c for c in b])

def unhx(s):
    return bytes([int(s[i:i + 2], 16) for i in range(0, len(s), 2)])
`

// structHasBytearray reports whether orochi's builtins have bytearray,
// which the tests of pack_into, of bytearray arguments and of writable
// buffers need (Objects/bytearrayobject.c is not in the tree yet).
var structHasBytearray = sync.OnceValue(func() bool {
	var stdout bytes.Buffer
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &bytes.Buffer{}
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		return false
	}
	PyRun_SimpleStringFlags(ts, []byte("import builtins\nprint(hasattr(builtins, 'bytearray'))\n"), nil)
	Py_FinalizeEx(ts)
	return stdout.String() == "True\n"
})

// TestStructModule compares the module, its functions, the Struct and
// unpack_iterator types and struct.error: names, docstrings, text
// signatures, sizes and flags.
func TestStructModule(t *testing.T) {
	checkStructProgram(t, structPrelude+`print(sorted(n for n in dir(_struct) if not n.startswith('__')))
print(_struct.__name__, repr(_struct.__doc__))
print(struct.__doc__ == _struct.__doc__, struct.error is _struct.error, struct.Struct is _struct.Struct)
for name in ('_clearcache', 'calcsize', 'iter_unpack', 'pack', 'pack_into', 'unpack', 'unpack_from'):
    f = getattr(_struct, name)
    print(name, type(f).__name__, f.__module__, repr(f.__self__.__name__))
    print(' ', repr(f.__doc__))
    print(' ', repr(f.__text_signature__))
print(Struct.__name__, Struct.__qualname__, Struct.__module__, repr(Struct.__doc__), Struct.__text_signature__)
print(Struct.__basicsize__, Struct.__itemsize__, Struct.__weakrefoffset__, Struct.__dictoffset__)
F = Struct.__flags__
print('BASETYPE', bool(F & (1 << 10)), 'IMMUTABLETYPE', bool(F & (1 << 8)), 'HAVE_GC', bool(F & (1 << 14)), 'DISALLOW_INSTANTIATION', bool(F & (1 << 7)))
print(sorted(n for n in vars(Struct) if n not in ('__module__', '__getattribute__', '__setattr__', '__delattr__')))
for name in ('pack', 'pack_into', 'unpack', 'unpack_from', 'iter_unpack', '__sizeof__'):
    m = getattr(Struct, name)
    print(name, type(m).__name__, m.__qualname__, m.__objclass__ is Struct)
    print(' ', repr(m.__doc__))
    print(' ', repr(m.__text_signature__))
for name in ('format', 'size'):
    d = Struct.__dict__[name]
    print(name, type(d).__name__, repr(d.__doc__), d.__objclass__ is Struct)
print(type(Struct.__dict__['__init__']).__name__, repr(Struct.__init__.__doc__))
print(type(Struct.__dict__['__new__']).__name__, repr(Struct.__new__.__doc__))
print(type(Struct.__dict__['__repr__']).__name__)
E = struct.error
print(E, E.__name__, E.__qualname__, E.__module__, E.__mro__, repr(E.__doc__))
print(sorted(vars(E)))
show('raise error', lambda: pack('b', 999))
try:
    pack('z')
except struct.error as e:
    print('caught', type(e), e.args)
it = iter_unpack('i', b'1234')
T = type(it)
print(T, T.__name__, T.__qualname__, T.__module__, T.__doc__, T.__basicsize__, T.__itemsize__)
G = T.__flags__
print('BASETYPE', bool(G & (1 << 10)), 'IMMUTABLETYPE', bool(G & (1 << 8)), 'HAVE_GC', bool(G & (1 << 14)), 'DISALLOW_INSTANTIATION', bool(G & (1 << 7)))
print(sorted(n for n in vars(T) if n not in ('__module__', '__getattribute__')))
print(repr(T.__length_hint__.__doc__), T.__length_hint__.__text_signature__)
show('T()', lambda: T())
show('T.__new__', lambda: T.__new__(T))
show('subclass T', lambda: type('X', (T,), {}))
print(iter(it) is it, it.__sizeof__())
show('Struct type attr', lambda: setattr(Struct, 'x', 1))
show('Struct type del', lambda: delattr(Struct, 'pack'))
show('T type attr', lambda: setattr(T, 'x', 1))
`)
}

// TestStructIntegers packs and unpacks every integer code with every byte
// order character: edge values, values out of range, non-integers and
// __index__ objects, and unpacks edge byte patterns.
func TestStructIntegers(t *testing.T) {
	checkStructProgram(t, structPrelude+`VALUES = [0, 1, -1, 127, 128, -128, -129, 255, 256, 32767, 32768, -32768, -32769,
          65535, 65536, 2**31-1, 2**31, -2**31, -2**31-1, 2**32-1, 2**32,
          2**63-1, 2**63, -2**63, -2**63-1, 2**64-1, 2**64, -2**64, 2**100, -2**100,
          True, False, Index(7), Index(-7), Index(2**64), Index(-2**63-1),
          Index('x'), Index(ValueError('boom')), 1.0, 1.5, '1', None, b'1']
for prefix in ('', '@', '=', '<', '>', '!'):
    for code in 'bBhHiIlLqQnNP':
        fmt = prefix + code
        try:
            size = calcsize(fmt)
        except struct.error as e:
            print(fmt, 'calcsize ->', e)
            continue
        print(fmt, 'size', size)
        for v in VALUES:
            try:
                data = pack(fmt, v)
            except Exception as e:
                print(' ', fmt, repr(v), '->', type(e).__name__ + ':', e)
            else:
                print(' ', fmt, repr(v), '->', hx(data), unpack(fmt, data))
        pats = [b'\x00' * size, b'\xff' * size, b'\x80' + b'\x00' * (size - 1),
                b'\x00' * (size - 1) + b'\x80', b'\x7f' + b'\xff' * (size - 1),
                b'\xff' * (size - 1) + b'\x7f', bytes(range(1, size + 1))]
        for data in pats:
            print(' ', fmt, hx(data), unpack(fmt, data), unpack_from(fmt, b'?' + data, 1))
        print(' ', fmt, 'x3', hx(pack('3' + code if not prefix else prefix + '3' + code, 1, 2, 3)))
`)
}

// TestStructFloats packs and unpacks e, f, d, F and D with every byte order
// character: values that round to infinity, NaNs and their payloads
// (signaling NaNs through every table), objects with __float__, __complex__
// and __index__.
func TestStructFloats(t *testing.T) {
	checkStructProgram(t, structPrelude+`class Flt:
    def __init__(self, v):
        self.v = v
    def __float__(self):
        return self.v
    def __repr__(self):
        return 'Flt(%r)' % (self.v,)

class Cpx:
    def __init__(self, v):
        self.v = v
    def __complex__(self):
        return self.v
    def __repr__(self):
        return 'Cpx(%r)' % (self.v,)

FLOATS = [0.0, -0.0, 1.0, -1.5, 0.1, 1/3, 65504.0, 65519.99, 65520.0, -65520.0,
          1e-8, 5.96e-8, 3e-8, 2.9e-8, 6.1e-5, 6.103515625e-05, 0.00006097555160522461,
          3.4028234663852886e38, 3.4028235677973362e38, 3.4028235677973366e38, 3.5e38,
          1e300, -1e300, 1e-46, 1.4e-45, 7e-46, 7.1e-46, 2.0**-149, 2.0**-150, 1e-320,
          float('inf'), float('-inf'), float('nan'), -float('nan'), 2**128, 2**1024, 7, True,
          Index(3), Flt(2.5), Flt(1e300), Flt('x'), '1.0', None, b'1', 1j]
for prefix in ('', '@', '=', '<', '>', '!'):
    for code in 'efd':
        fmt = prefix + code
        print(fmt, 'size', calcsize(fmt))
        for v in FLOATS:
            try:
                data = pack(fmt, v)
            except Exception as e:
                print(' ', fmt, repr(v), '->', type(e).__name__ + ':', e)
            else:
                (x,) = unpack(fmt, data)
                print(' ', fmt, repr(v), '->', hx(data), repr(x), hx(pack('<d', x)))

COMPLEXES = [0j, 1+2j, -1.5-0.25j, complex(1e300, 0), complex(0, -1e300), complex(1e39, 1),
             complex(float('inf'), float('nan')), complex(3.4028235677973366e38, 0),
             3, 2.5, True, Index(2), Flt(4.0), Cpx(1j), Cpx(5), Cpx(1e300+1e300j),
             'x', None, b'1', [1]]
for prefix in ('', '@', '=', '<', '>', '!'):
    for code in 'FD':
        fmt = prefix + code
        print(fmt, 'size', calcsize(fmt))
        for v in COMPLEXES:
            try:
                data = pack(fmt, v)
            except Exception as e:
                print(' ', fmt, repr(v), '->', type(e).__name__ + ':', e)
            else:
                (x,) = unpack(fmt, data)
                print(' ', fmt, repr(v), '->', hx(data), repr(x))
        print(' ', fmt, 'x2', hx(pack(prefix + '2' + code, 1j, 2)))

# NaN payloads and signaling NaNs through every table.
NANS = [('e', ['017c', '007e', '01fc', 'ff7f', '0080']),
        ('f', ['0100807f', '0000c07f', '0100c0ff', '01004080', 'ffff7f7f']),
        ('d', ['010000000000f07f', '000000000000f87f', '0100000000a0f8ff'])]
for prefix in ('', '@', '=', '<', '>'):
    for code, pats in NANS:
        fmt = prefix + code
        for h in pats:
            data = unhx(h)
            if prefix == '>':
                data = data[::-1]
            (x,) = unpack(fmt, data)
            print(fmt, h, repr(x), hx(pack('<d', x)), hx(pack(fmt, x)))
for prefix in ('', '<', '>'):
    for code in 'FD':
        n = calcsize('<' + code) // 2
        data = (unhx('0100807f') if n == 4 else unhx('010000000000f07f')) * 2
        (x,) = unpack(prefix + code, data)
        print(prefix + code, hx(pack('<dd', x.real, x.imag)), hx(pack(prefix + code, x)))
`)
}

// TestStructMisc covers ?, c, s, p (strings longer than 255, sizes 0 and 1)
// and x, and whitespace in formats.
func TestStructMisc(t *testing.T) {
	checkStructProgram(t, structPrelude+`class Bool:
    def __init__(self, v):
        self.v = v
    def __bool__(self):
        if isinstance(self.v, BaseException):
            raise self.v
        return self.v
    def __repr__(self):
        return 'Bool(%r)' % (self.v,)

class Len:
    def __init__(self, n):
        self.n = n
    def __len__(self):
        return self.n
    def __repr__(self):
        return 'Len(%r)' % (self.n,)

BOOLS = [0, 1, 2, -1, 0.0, 0.5, [], [0], '', 'a', b'', None, object, Bool(True), Bool(False),
         Bool(ValueError('no')), Bool(2), Len(0), Len(3), Len(-1)]
for prefix in ('', '@', '=', '<', '>', '!'):
    fmt = prefix + '?'
    for v in BOOLS:
        show((fmt, mask(repr(v))), lambda: pack(fmt, v))
    for b in (0, 1, 2, 3, 0x80, 0xfe, 0xff):
        show((fmt, b), lambda: unpack(fmt, bytes([b])))
    show((fmt, '3'), lambda: pack(prefix + '3?', 1, 0, 'x'))

for prefix in ('', '<', '>'):
    for v in (b'a', b'\x00', b'\xff', b'', b'ab', 'a', 97, None, [b'a']):
        show(('c', prefix, v), lambda: pack(prefix + 'c', v))
    show(('3c', prefix), lambda: pack(prefix + '3c', b'a', b'b', b'c'))
    show(('unpack 3c', prefix), lambda: unpack(prefix + '3c', b'\x00a\xff'))

for fmt, v in [('5s', b'abc'), ('5s', b'abcdefgh'), ('5s', b''), ('0s', b'abc'), ('s', b'xyz'),
               ('1s', b''), ('5s', 'abc'), ('5s', 1), ('5s', None), ('2s', b'\x00\xff'),
               ('300s', b'x' * 10), ('3s3s', b'ab'), ('s', b'')]:
    if fmt == '3s3s':
        show(('pack', fmt), lambda: pack(fmt, v, b'cdefg'))
    else:
        show(('pack', fmt, v[:20] if isinstance(v, bytes) else v), lambda: pack(fmt, v))
for fmt, data in [('5s', b'ab\x00cd'), ('0s', b''), ('s', b'\xff'), ('2s2s', b'abcd'), ('3s', b'abc')]:
    show(('unpack', fmt, data), lambda: unpack(fmt, data))

for fmt, v in [('5p', b'abc'), ('5p', b'abcdefgh'), ('5p', b''), ('1p', b'abc'), ('p', b'abc'),
               ('0p', b'abc'), ('2p', b'abc'), ('300p', b'y' * 300), ('256p', b'z' * 300),
               ('257p', b'w' * 256), ('255p', b'v' * 300), ('5p', 'abc'), ('5p', 3), ('5p', None)]:
    try:
        data = pack(fmt, v)
    except Exception as e:
        print('pack', fmt, '->', type(e).__name__ + ':', e)
    else:
        print('pack', fmt, len(data), hx(data[:8]), hx(data[-4:]), unpack(fmt, data)[0][:10], len(unpack(fmt, data)[0]))
for fmt, data in [('5p', b'\x03abcd'), ('5p', b'\x0aabcd'), ('5p', b'\xffabcd'), ('5p', b'\x00abcd'),
                  ('1p', b'\x05'), ('0p', b''), ('p', b'\x00'), ('3p2p', b'\x01ab\x05c')]:
    show(('unpack', fmt, data), lambda: unpack(fmt, data))
show('B0p', lambda: pack('B0p', 1, b'abc'))
show('0pB', lambda: pack('0pB', b'abc', 7))
show('B0pB', lambda: pack('B0pB', 1, b'abc', 2))
show('0p0p', lambda: pack('0p0p', b'a', b'b'))
show('unpack B0p', lambda: unpack('B0p', b'\x09'))
show('unpack 0pB', lambda: unpack('0pB', b'\x09'))
show('iter B0p', lambda: list(iter_unpack('B0p', b'\x01\x02')))

for fmt, args in [('x', ()), ('3x', ()), ('xbx', (1,)), ('x', (1,)), ('0x', ()), ('bxxxi', (1, 2)),
                  ('=bxxxi', (1, 2)), ('>bx3xh', (1, 2))]:
    show(('pack', fmt, args), lambda: pack(fmt, *args))
show('unpack 3x', lambda: unpack('3x', b'abc'))
show('unpack bxb', lambda: unpack('bxb', b'\x01\x02\x03'))

for fmt in (' i', 'i ', ' \t\n\r\x0b\x0ci', ' 2 i', '2 i', ' < i', '< i', ' <i', 'i i', '\ti\th'):
    show(('spaces', fmt), lambda: calcsize(fmt))
show('pack spaces', lambda: pack(' < i \n h ', 1, 2))
`)
}

// TestStructSizes compares calcsize of formats with every byte order
// character: native and standard sizes and alignments.
func TestStructSizes(t *testing.T) {
	checkStructProgram(t, structPrelude+`FORMATS = ['', 'x', 'c', 'b', 'B', '?', 'h', 'H', 'i', 'I', 'l', 'L', 'q', 'Q', 'n', 'N', 'e', 'f',
           'd', 'F', 'D', 'P', 's', 'p', '0s', '0p', '0i', 'ci', 'ic', 'cq', 'cd', 'c?', 'ce', 'cF',
           'cD', 'cP', 'cn', 'cN', 'hc', 'bh', 'lq', '3sl', '0q', 'c0q', 'c0i', 'i0c', 'ihq',
           'cbhilqnNP', '5s3p2x', '2c2h2i2l2q2e2f2d', 'x0d', 'b0e', 'bF', 'b0F', 'hD', 'c2q', '7s1d',
           'c?h', '?l', 'e?', '0l', '1000000x', '100i', 'c' * 30 + 'q']
for fmt in FORMATS:
    row = []
    for prefix in ('', '@', '=', '<', '>', '!'):
        try:
            row.append(calcsize(prefix + fmt))
        except struct.error as e:
            row.append(str(e))
    print(repr(fmt), row)
print(hx(pack('ci', b'a', 1)), hx(pack('@cq', b'a', 1)), hx(pack('=cq', b'a', 1)))
print(hx(pack('c?hd', b'x', True, -2, 1.5)), hx(pack('<c?hd', b'x', True, -2, 1.5)))
print(hx(pack('bF', 1, 1j)), hx(pack('bD', 1, 1j)), hx(pack('be', 1, 1.0)), hx(pack('bP', 1, 2)))
print(unpack('ci', pack('ci', b'a', 1)), unpack('@cq', pack('@cq', b'a', -5)))
print(hx(pack('i', 0x01020304)), hx(pack('=i', 0x01020304)), hx(pack('<i', 0x01020304)),
      hx(pack('>i', 0x01020304)), hx(pack('!i', 0x01020304)))
`)
}

// TestStructErrors compares the errors of bad formats, of the argument
// parsing of every function and method, and of values of the wrong type.
func TestStructErrors(t *testing.T) {
	checkStructProgram(t, structPrelude+`BAD = ['z', 'iz', '<n', '<N', '<P', '>P', '!n', '=n', '=P', '@@i', '<>i', 'i<', 'i@', '3', '12', ' 3', '3 ',
       '2 i', '<3', 'i3', '0', '\x80', 'i\x7f', '99999999999999999999i', '9223372036854775807x',
       '9223372036854775806x', '9223372036854775808x', '9223372036854775807s', '9223372036854775807p',
       '4611686018427387904i', '4611686018427387903h', '2305843009213693952q', '9223372036854775807x1x',
       '1x9223372036854775807x', '9223372036854775807c9223372036854775807c', '9223372036854775807sc',
       '9223372036854775806xi', 'c9223372036854775800q', '9223372036854775807e',
       '9223372036854775807?0q', '<9223372036854775807x', 'b' * 1000]
for fmt in BAD:
    show(('calcsize', fmt[:40]), lambda: calcsize(fmt))
for fmt in ('i\x00', b'i\x00', 'é', b'\xff', b'\x80i', 'i\ud800', '\x00'):
    show(('format', fmt), lambda: calcsize(fmt))
    show(('Struct', fmt), lambda: Struct(fmt))
for arg in (123, None, 1.5, [], ('i',), b'i', 'i'):
    show(('calcsize', arg), lambda: calcsize(arg))
    show(('Struct', arg), lambda: Struct(arg))
show('Struct()', lambda: Struct())
show('Struct(i, x)', lambda: Struct('i', 'x'))
show('Struct(format=h)', lambda: Struct(format='h'))
show('Struct(fmt=h)', lambda: Struct(fmt='h'))
show('Struct(h, format=h)', lambda: Struct('h', format='h'))
show('Struct(**{})', lambda: Struct(*['q'], **{}))

show('pack()', lambda: pack())
show('pack(i)', lambda: pack('i'))
show('pack(i,1,2)', lambda: pack('i', 1, 2))
show('pack(ii,1)', lambda: pack('ii', 1))
show('pack(3s,1)', lambda: pack('3s'))
show('pack(5x,1)', lambda: pack('5x', 1))
show('pack(z)', lambda: pack('z', 1))
show('pack(1, 1)', lambda: pack(1, 1))
show('pack([], 1)', lambda: pack([], 1))
show('pack(kw)', lambda: pack('i', v=1))
show('Struct.pack kw', lambda: Struct('i').pack(1, v=1))
show('Struct.pack()', lambda: Struct('i').pack())
show('Struct.pack(1,2)', lambda: Struct('i').pack(1, 2))
show('Struct.pack 0', lambda: Struct('').pack())
show('Struct.pack 0 arg', lambda: Struct('').pack(1))

show('unpack()', lambda: unpack())
show('unpack(i)', lambda: unpack('i'))
show('unpack(i, 123)', lambda: unpack('i', b'123'))
show('unpack(i, 12345)', lambda: unpack('i', b'12345'))
show('unpack(i, str)', lambda: unpack('i', 'abcd'))
show('unpack(i, None)', lambda: unpack('i', None))
show('unpack(i, b, b)', lambda: unpack('i', b'1234', b''))
show('unpack(b, b)', lambda: unpack(b'<i', b'1234'))
show('unpack(z, b)', lambda: unpack('z', b'1234'))
show('unpack kw', lambda: unpack('i', buffer=b'1234'))
show('Struct.unpack()', lambda: Struct('i').unpack())
show('Struct.unpack(a, b)', lambda: Struct('i').unpack(b'1234', b''))
show('Struct.unpack(kw)', lambda: Struct('i').unpack(buffer=b'1234'))
show('Struct.unpack(str)', lambda: Struct('i').unpack('1234'))
show('Struct.unpack(short)', lambda: Struct('<2h').unpack(b'123'))
show('Struct.unpack()', lambda: Struct('').unpack(b''))

show('calcsize()', lambda: calcsize())
show('calcsize(a, b)', lambda: calcsize('i', 'i'))
show('calcsize(kw)', lambda: calcsize(format='i'))
show('_clearcache(1)', lambda: struct._clearcache(1))
show('_clearcache()', lambda: struct._clearcache())

show('pack_into()', lambda: pack_into())
show('pack_into(i)', lambda: pack_into('i'))
show('pack_into(i, b)', lambda: pack_into('i', b''))
show('pack_into(i, b, 0)', lambda: pack_into('i', b'', 0))
show('pack_into(i, b, 0, 1, 2)', lambda: pack_into('i', b'', 0, 1, 2))
show('pack_into(i, bytes, 0, 1)', lambda: pack_into('i', b'1234', 0, 1))
show('pack_into(i, str, 0, 1)', lambda: pack_into('i', 'abcd', 0, 1))
show('pack_into(i, None, 0, 1)', lambda: pack_into('i', None, 0, 1))
show('pack_into(i, 5, x, 1)', lambda: pack_into('i', 5, 'x', 1))
show('pack_into(z, b, 0)', lambda: pack_into('z', b'', 0))
show('pack_into(kw)', lambda: pack_into('i', b'', 0, x=1))
s = Struct('<h')
show('S.pack_into()', lambda: s.pack_into())
show('S.pack_into(b)', lambda: s.pack_into(b'12'))
show('S.pack_into(b, 0)', lambda: s.pack_into(b'12', 0))
show('S.pack_into(b, 0, 1)', lambda: s.pack_into(b'12', 0, 1))
show('S.pack_into(b, 0, 1, 2)', lambda: s.pack_into(b'12', 0, 1, 2))
show('S.pack_into(str, 0, 1)', lambda: s.pack_into('12', 0, 1))
show('S.pack_into(b, x, 1)', lambda: s.pack_into(b'12', 'x', 1))
show('S.pack_into kw', lambda: s.pack_into(b'12', 0, 1, x=2))

for fmt in ('i', 'h', 'q', '?', 'e', 'f', 'd', 'F', 'c', 's', 'p', 'P', 'n', 'N'):
    for v in (None, 'x', [], 1.5, object):
        try:
            pack(fmt, v)
        except Exception as e:
            print('pack', fmt, mask(repr(v)), '->', type(e).__name__ + ':', e)
        else:
            print('pack', fmt, mask(repr(v)), '-> ok')
`)
}

// TestStructUnpackFrom covers the offsets of unpack_from (negative, past
// the end, huge, __index__ objects) and its keyword arguments.
func TestStructUnpackFrom(t *testing.T) {
	checkStructProgram(t, structPrelude+`s = Struct('<i')
buf = bytes(range(8))
for off in (0, 1, 4, 5, 8, 9, 100, -1, -3, -4, -5, -8, -9, -100, 2**62, -2**62, 2**63, -2**63-1,
            2**63 - 1, -2**63, Index(2), Index(-4), Index(2**64), Index('x'), True, 1.0, '1', None):
    show(('Struct.unpack_from', off), lambda: s.unpack_from(buf, off))
    show(('unpack_from', off), lambda: unpack_from('<i', buf, off))
    show(('unpack_from kw', off), lambda: unpack_from('<i', buffer=buf, offset=off))
show('kw buffer', lambda: s.unpack_from(buffer=buf))
show('kw offset', lambda: s.unpack_from(buf, offset=2))
show('kw both', lambda: s.unpack_from(offset=2, buffer=buf))
show('kw dup', lambda: s.unpack_from(buf, buffer=buf))
show('kw bad', lambda: s.unpack_from(buf, off=1))
show('no args', lambda: s.unpack_from())
show('too many', lambda: s.unpack_from(buf, 1, 2))
show('only offset', lambda: s.unpack_from(offset=1))
show('str buffer', lambda: s.unpack_from('abcdefgh'))
show('module kw format', lambda: unpack_from(format='<i', buffer=buf))
show('module no buffer', lambda: unpack_from('<i'))
show('module none', lambda: unpack_from())
show('module too many', lambda: unpack_from('<i', buf, 0, 1))
show('module kw dup', lambda: unpack_from('<i', buf, buffer=buf))
show('module bad format', lambda: unpack_from('z', buf))
show('module bad buffer', lambda: unpack_from('<i', 'x'))
z = Struct('')
for off in (0, 3, 4, -3, -4, -1):
    show(('empty', off), lambda: z.unpack_from(b'abc', off))
z = Struct('0s')
for off in (0, 3, 4, -3, -4):
    show(('0s', off), lambda: z.unpack_from(b'abc', off))
q = Struct('>2h')
for off in (0, 1, 2, 3, -4, -5, -6, -7):
    show(('2h', off), lambda: q.unpack_from(b'\x00\x01\x00\x02\x00\x03', off))
show('unpack_from 5p', lambda: unpack_from('5p', b'..\x03abcdef', 2))
`)
}

// TestStructIterUnpack covers iter_unpack and its iterator
// (__length_hint__, exhaustion, errors).
func TestStructIterUnpack(t *testing.T) {
	checkStructProgram(t, structPrelude+`it = iter_unpack('<hb', bytes(range(9)))
print(type(it).__name__, it.__length_hint__())
print(next(it), it.__length_hint__())
print(list(it), it.__length_hint__())
show('next exhausted', lambda: next(it))
print(it.__length_hint__())
show('next again', lambda: next(it))
s = Struct('<i')
it = s.iter_unpack(b'12345678')
print([x for x in it])
for fmt, data in [('0s', b''), ('', b''), ('x', b''), ('x', b'ab'), ('i', b'123'), ('i', b'12345'),
                  ('i', 'abcd'), ('i', 5), ('z', b''), ('2s', b'abcdef'), ('B0p', b'\x01\x02'),
                  ('>H', b''), ('c', b'xyz'), ('<q', bytes(16))]:
    show(('iter_unpack', fmt, data), lambda: list(iter_unpack(fmt, data)))
    show(('Struct.iter_unpack', fmt, data), lambda: list(Struct(fmt).iter_unpack(data)))
show('iter_unpack()', lambda: iter_unpack())
show('iter_unpack(i)', lambda: iter_unpack('i'))
show('iter_unpack(i, b, b)', lambda: iter_unpack('i', b'', b''))
show('iter_unpack kw', lambda: iter_unpack('i', buffer=b''))
show('Struct.iter_unpack()', lambda: s.iter_unpack())
show('Struct.iter_unpack(a, b)', lambda: s.iter_unpack(b'', b''))
show('Struct.iter_unpack kw', lambda: s.iter_unpack(buffer=b''))
it = iter_unpack('>2h', bytes(range(12)))
print(it.__length_hint__(), next(it), it.__length_hint__(), next(it), next(it), it.__length_hint__())
show('length_hint arg', lambda: it.__length_hint__(1))
it = iter_unpack('B', b'abc')
s2 = None
print(list(zip(it, 'xy')), list(it))
data = b'\x01\x00\x02\x00'
it = Struct('<h').iter_unpack(data)
del data
print(list(it))
`)
}

// TestStructObject covers Struct objects: format, size, repr, __sizeof__,
// subclasses, uninitialized and reinitialized Structs, weak references and
// the cache.
func TestStructObject(t *testing.T) {
	checkStructProgram(t, structPrelude+`for f in ('i', b'i', '<hq', ' 3s', '', 'x', '0s', '2i', 'ii', 'ii ', '@bB', '!H', '3s 2x 5p', 'i' * 10):
    s = Struct(f)
    print(repr(s), repr(s.format), type(s.format).__name__, s.size, s.__sizeof__())
class S(Struct):
    pass
s = S('>h')
print(repr(s), s.pack(1), S.__mro__, isinstance(s, Struct), s.__sizeof__(), s.size)
s.attr = 5
print(s.attr, vars(s))
class T(Struct):
    def __init__(self, n):
        super().__init__('%di' % n)
        self.n = n
t = T(3)
print(t.size, t.n, t.format, repr(t), t.pack(1, 2, 3), t.unpack(t.pack(4, 5, 6)))
class U(Struct):
    __slots__ = ('a',)
u = U('h')
u.a = 5
print(u.a, repr(u))
show('U set b', lambda: setattr(u, 'b', 1))
class V(Struct):
    def __repr__(self):
        return 'V!' + super().__repr__()
print(repr(V('q')))
class W(Struct):
    def __new__(cls, *args):
        self = super().__new__(cls)
        self.made = True
        return self
w = W('h')
print(w.made, w.size, repr(w))
s = Struct('i')
show('set attr', lambda: setattr(s, 'x', 1))
show('set format', lambda: setattr(s, 'format', 'h'))
show('del size', lambda: delattr(s, 'size'))
show('get missing', lambda: s.missing)
show('vars', lambda: vars(s))

u = Struct.__new__(Struct)
print(u.size)
show('format', lambda: u.format)
show('repr', lambda: repr(u))
show('pack', lambda: u.pack())
show('pack_into', lambda: u.pack_into(b'', 0))
show('unpack', lambda: u.unpack(b''))
show('unpack_from', lambda: u.unpack_from(b''))
show('iter_unpack', lambda: u.iter_unpack(b''))
show('sizeof', lambda: u.__sizeof__())
show('new with args', lambda: Struct.__new__(Struct, 'i', x=1).size)
u.__init__('2h')
print(repr(u), u.size, u.pack(1, 2))
show('S.__new__', lambda: S.__new__(S).size)
show('new(int)', lambda: Struct.__new__(int))

s = Struct('i')
s.__init__('hh')
print(repr(s), s.size, s.format, s.pack(1, 2))
show('reinit bad', lambda: s.__init__('z'))
print(repr(s), s.size)
show('reinit int', lambda: s.__init__(5))
show('reinit none', lambda: s.__init__())
show('reinit kw', lambda: s.__init__(format='q'))
print(repr(s), s.size)
show('init on int', lambda: Struct.__init__(5, 'i'))

import _weakref
s = Struct('i')
r = _weakref.ref(s)
print(r() is s, _weakref.getweakrefcount(s))

print(Struct('i') == Struct('i'), Struct('i') != Struct('i'))
show('hash', lambda: type(hash(Struct('i'))).__name__)
show('lt', lambda: Struct('i') < Struct('i'))

struct._clearcache()
ok = True
for i in range(250):
    if calcsize('%dx' % i) != i or calcsize(('%dx' % i).encode()) != i:
        ok = False
for i in range(250):
    if pack('%ds' % i, b'a' * 300) != b'a' * i:
        ok = False
print('cache', ok)
struct._clearcache()
print(calcsize('i'), calcsize(b'i'), pack('i', 1) == pack(b'i', 1))
class Fmt(str):
    pass
f = Fmt('h')
print(calcsize(f), calcsize('h'), pack(f, 1))
`)
}

// TestStructBytearray covers pack_into (offsets, the count byte of 0p past
// the struct) and bytearray and memoryview arguments. It skips while
// orochi has no bytearray.
func TestStructBytearray(t *testing.T) {
	if !structHasBytearray() {
		t.Skip("orochi has no bytearray yet (Objects/bytearrayobject.c is not in the tree)")
	}
	checkStructProgram(t, structPrelude+`ba = bytearray(8)
s = Struct('<hi')
for off in (0, 1, 2, 3, -6, -7, -8, -9, -5, 8, 100, Index(1), 2**63, -2**63-1, 1.0, '1', None):
    b = bytearray(b'\xaa' * 8)
    show(('Struct.pack_into', off), lambda: (s.pack_into(b, off, 1, -2), hx(b))[1])
    b = bytearray(b'\xaa' * 8)
    show(('pack_into', off), lambda: (pack_into('<hi', b, off, 1, -2), hx(b))[1])
b = bytearray(b'\xff\xff\xff')
pack_into('B0p', b, 0, 1, b'abc')
print(hx(b))
b = bytearray(b'\xff\xff')
pack_into('B0p', b, 1, 1, b'abc')
print(hx(b))
b = bytearray(b'\xff' * 4)
pack_into('0p', b, 4, b'')
print(hx(b))
b = bytearray(b'\xff' * 6)
pack_into('5p', b, 0, b'ab')
print(hx(b))
b = bytearray(b'\xff' * 6)
show('pack_into error keeps prefix', lambda: pack_into('<bb', b, 0, 1, 1000))
print(hx(b))
show('pack s bytearray', lambda: pack('5s', bytearray(b'abc')))
show('pack p bytearray', lambda: pack('5p', bytearray(b'abc')))
show('pack c bytearray', lambda: pack('c', bytearray(b'a')))
show('unpack bytearray', lambda: unpack('<h', bytearray(b'\x01\x02')))
show('unpack_from bytearray', lambda: unpack_from('<h', bytearray(b'\x00\x01\x02'), 1))
show('iter_unpack bytearray', lambda: list(iter_unpack('<h', bytearray(b'\x01\x02\x03\x04'))))
show('Struct bytearray', lambda: Struct(bytearray(b'i')))
show('calcsize bytearray', lambda: calcsize(bytearray(b'i')))
b = bytearray(b'\x01\x02\x03\x04')
it = iter_unpack('<h', b)
show('resize while iterating', lambda: b.append(5))
print(list(it))
b.append(5)
print(hx(b))
m = memoryview(bytearray(4))
pack_into('<i', m, 0, 7)
print(m.tobytes())
show('pack_into readonly memoryview', lambda: pack_into('<i', memoryview(b'1234'), 0, 7))
`)
}
