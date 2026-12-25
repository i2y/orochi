package vm

// Tests of marshal.go and marshal_code.go. Values are written and read as
// CPython 3.14 writes and reads them (differential tests against CPython),
// with the same errors. Code objects hold orochi's bytecode, which only
// orochi reads: the tests write and read the code of the test programs
// and of constructs that they lack, compare what they read with what was
// written, run it, and check that data that the validation rejects fails
// cleanly, with "bad marshal data (...)".

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// marshalInterpreter starts an interpreter as the start-up does, with the
// configuration of -I and PYTHONHASHSEED=0, calls run with its thread
// state, finalizes it, and returns what it wrote to its standard output
// and error. A panic of the interpreter fails the test.
func marshalInterpreter(t *testing.T, run func(ts *ThreadState)) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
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
		config.UseHashSeed = 1 // PYTHONHASHSEED=0, as runCPython runs CPython
		config.HashSeed = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s", status.Func, status.ErrMsg)
			return
		}
		run(ts)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// runMarshalProgram runs src as runOrochi does (the orochi command with
// -P -s -B -c src) and returns what it wrote to the standard output and
// error.
func runMarshalProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	out, errOut, _ := runOrochi(src)
	return out, errOut
}

// checkMarshalProgram runs src with orochi and with CPython 3.14 and fails
// the test when their standard output or error differ.
func checkMarshalProgram(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runMarshalProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// marshalPrelude imports marshal and defines values, the values that the
// differential tests write and read: one of each type that marshal writes,
// the limits of each encoding and shared objects; show(v), a text of v and
// of the types in it; and F, a file that marshal.dump writes to and
// marshal.load reads from (read for orochi, readinto for CPython). The
// strs of values are made at run time, or interned with sys.intern, so
// that they are interned alike in both interpreters.
//
// orochi: there are no bytearray and memoryview yet, the other bytes-like
// objects that marshal writes.
const marshalPrelude = `import marshal, sys

def s(*parts):
    return ''.join(parts)

def show(v, depth=0):
    t = type(v).__name__
    if depth > 120:
        return t + ' ...'
    if isinstance(v, (set, frozenset)):
        return t + '{' + ', '.join(sorted(show(x, depth + 1) for x in v)) + '}'
    if isinstance(v, (tuple, list)):
        return t + '(' + ', '.join(show(x, depth + 1) for x in v) + ')'
    if isinstance(v, dict):
        return t + '{' + ', '.join(show(k, depth + 1) + ': ' + show(x, depth + 1) for k, x in v.items()) + '}'
    if isinstance(v, float):
        return t + ' ' + (v.hex() if v == v else 'nan')
    if isinstance(v, complex):
        return t + ' ' + show(v.real) + ' ' + show(v.imag)
    if isinstance(v, slice):
        return t + '(' + show(v.start) + ', ' + show(v.stop) + ', ' + show(v.step) + ')'
    return t + ' ' + repr(v)

class F:
    def __init__(self, data=b''):
        self.data = data
        self.pos = 0
        self.written = []
    def read(self, n=-1):
        if n < 0:
            n = len(self.data) - self.pos
        b = self.data[self.pos:self.pos + n]
        self.pos += len(b)
        return b
    def readinto(self, m):
        b = self.read(len(m))
        m[:len(b)] = b
        return len(b)
    def write(self, b):
        self.written.append(bytes(b))
        return len(b)

shared_str = s('sha', 'red')
shared_tuple = (1, s('x', 'y'))
deep = []
for _ in range(100):
    deep = [deep]
values = [
    None, True, False, ..., StopIteration,
    0, 1, -1, 255, 256, -5, -6, 2**15, -2**15, 2**30, -2**30, 2**31 - 1, -2**31, 2**31,
    -2**31 - 1, 2**45 - 1, 2**62, 2**63, -2**64, 2**100, -(3**200), int(s('1') * 60),
    0.0, -0.0, 1.5, 1e300, -1e-300, float('inf'), float('-inf'), float('nan'), 1 / 3, 5e-324,
    1j, complex(1.5, -2.5), complex(float('nan'), float('-inf')),
    b'', b'a', bytes(range(256)), b'abc' * 100,
    s(), s('a'), s('ab', 'c'), s('\xe9'), s('\xfcn\xefc\xf6d\xe9'), s('\u4e2d\u6587'),
    s('\U0001f600'), s('\ud800'), s('x') * 300, s('y') * 255, s('y') * 256,
    sys.intern(s('interned', '_name')), sys.intern(s('i')), s('\x00'),
    sys.intern(s('long') * 100), sys.intern(s('\xe9t\xe9')),
    (), (1,), (1, 2, 3), tuple(range(255)), tuple(range(256)), ((1, 2), (3, (4,))), (1, 2) * 100,
    [], [1, [2, [3]]], [shared_tuple, shared_tuple], [shared_str, shared_str, (shared_str,)],
    {}, {s('a'): 1, s('b'): [2]}, {1: 2, (1, 2): 3, None: shared_str}, {s('k'): {s('k2'): ()}},
    set(), {1, 2, 3}, frozenset({s('a'), s('b')}), frozenset({frozenset({1}), 2}),
    {1.5, -0.0, s('z')}, frozenset(), {(1, 2), (3,)}, {1.5, 1.5 + 0}, frozenset(range(50)),
    slice(1, 2, 3), slice(None), slice(s('a'), (1,), None),
    [1.5, 1.5, 7**30, 7**30], deep,
]
`

// TestMarshalDumpsSameAsCPython compares marshal.dumps of values in every
// version: the same bytes in versions 0 to 2, and in versions 3 to 5 the
// same bytes but for FLAG_REF, whose objects differ (see
// w_uniquely_referenced), so the bytes are compared with their references
// resolved (marshalCanon).
func TestMarshalDumpsSameAsCPython(t *testing.T) {
	src := marshalPrelude + `
for i, v in enumerate(values):
    for version in range(6):
        try:
            print(i, version, marshal.dumps(v, version).hex())
        except Exception as e:
            print(i, version, type(e).__name__ + ':', e)
`
	want := strings.Split(runCPython(t, src), "\n")
	gotOut, gotErr := runMarshalProgram(t, src)
	if gotErr != "" {
		t.Fatalf("stderr:\n%s", gotErr)
	}
	got := strings.Split(gotOut, "\n")
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	exact := 0
	for i := range got {
		g, w := strings.Fields(got[i]), strings.Fields(want[i])
		if got[i] == want[i] {
			exact++
			if len(w) == 3 {
				if d, ok := marshalDumpsDifferences[w[2]]; ok {
					t.Errorf("value %s, version %s: marshal.dumps now writes CPython's bytes: "+
						"remove them from marshalDumpsDifferences (%s)", w[0], w[1], d.reason)
				}
			}
			continue
		}
		if len(g) != 3 || len(w) != 3 || g[0] != w[0] || g[1] != w[1] {
			t.Errorf("got  %s\nwant %s", got[i], want[i])
			continue
		}
		if d, ok := marshalDumpsDifferences[w[2]]; ok && d.got == g[2] {
			continue
		}
		version, _ := strconv.Atoi(g[1])
		gb, err1 := hex.DecodeString(g[2])
		wb, err2 := hex.DecodeString(w[2])
		if version < 3 || err1 != nil || err2 != nil {
			t.Errorf("value %s, version %d:\ngot  %s\nwant %s", g[0], version, g[2], w[2])
			continue
		}
		gc, err1 := marshalCanon(gb)
		wc, err2 := marshalCanon(wb)
		if err1 != nil || err2 != nil || gc != wc {
			t.Errorf("value %s, version %d (%v, %v):\ngot  %s\nwant %s", g[0], version, err1, err2, g[2], w[2])
		}
	}
	t.Logf("%d of %d dumps are CPython's bytes", exact, len(got)-1)
}

// marshalDumpsDifferences holds bytes of TestMarshalDumpsSameAsCPython
// that orochi does not write as CPython does, by CPython's bytes in hex:
// orochi's bytes and the reason. The test fails when CPython's bytes are
// written.
var marshalDumpsDifferences = map[string]struct{ got, reason string }{}

// marshalCanon returns a text of data, marshal data without code objects,
// in which each object's type code has no FLAG_REF and each TYPE_REF is
// the text of the object it refers to: the texts of two dumps of a value
// whose parts are shared differently are the same.
func marshalCanon(data []byte) (string, error) {
	var refs []string
	pos := 0
	take := func(n int) ([]byte, error) {
		if n < 0 || n > len(data)-pos {
			return nil, fmt.Errorf("short data at %d", pos)
		}
		b := data[pos : pos+n]
		pos += n
		return b, nil
	}
	long := func() (int, error) {
		b, err := take(4)
		if err != nil {
			return 0, err
		}
		return int(int32(binary.LittleEndian.Uint32(b))), nil
	}
	var object func() (string, error)
	items := func(n int) (string, error) {
		parts := make([]string, 0, n)
		for range n {
			s, err := object()
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		return "(" + strings.Join(parts, ",") + ")", nil
	}
	object = func() (string, error) {
		b, err := take(1)
		if err != nil {
			return "", err
		}
		code := b[0] &^ FLAG_REF
		idx := -1
		if b[0]&FLAG_REF != 0 {
			idx = len(refs)
			refs = append(refs, "<in progress>")
		}
		var s string
		var p []byte
		var n int
		switch code {
		case TYPE_NULL, TYPE_NONE, TYPE_FALSE, TYPE_TRUE, TYPE_STOPITER, TYPE_ELLIPSIS:
			s = string(code)
		case TYPE_REF:
			if n, err = long(); err != nil {
				return "", err
			}
			if n < 0 || n >= len(refs) {
				return "", fmt.Errorf("bad reference %d", n)
			}
			return refs[n], nil
		case TYPE_INT, TYPE_BINARY_FLOAT, TYPE_BINARY_COMPLEX:
			size := map[byte]int{TYPE_INT: 4, TYPE_BINARY_FLOAT: 8, TYPE_BINARY_COMPLEX: 16}[code]
			if p, err = take(size); err != nil {
				return "", err
			}
			s = string(code) + hex.EncodeToString(p)
		case TYPE_LONG:
			if n, err = long(); err != nil {
				return "", err
			}
			m := n
			if m < 0 {
				m = -m
			}
			if p, err = take(2 * m); err != nil {
				return "", err
			}
			s = fmt.Sprintf("l%d:%x", n, p)
		case TYPE_FLOAT, TYPE_COMPLEX, TYPE_SHORT_ASCII, TYPE_SHORT_ASCII_INTERNED:
			count := 1
			if code == TYPE_COMPLEX {
				count = 2
			}
			s = string(code)
			for range count {
				if p, err = take(1); err != nil {
					return "", err
				}
				if p, err = take(int(p[0])); err != nil {
					return "", err
				}
				s += ":" + hex.EncodeToString(p)
			}
		case TYPE_STRING, TYPE_UNICODE, TYPE_INTERNED, TYPE_ASCII, TYPE_ASCII_INTERNED:
			if n, err = long(); err != nil {
				return "", err
			}
			if p, err = take(n); err != nil {
				return "", err
			}
			s = string(code) + hex.EncodeToString(p)
		case TYPE_TUPLE, TYPE_LIST, TYPE_SET, TYPE_FROZENSET, TYPE_SMALL_TUPLE, TYPE_SLICE:
			switch code {
			case TYPE_SMALL_TUPLE:
				if p, err = take(1); err != nil {
					return "", err
				}
				n = int(p[0])
			case TYPE_SLICE:
				n = 3
			default:
				if n, err = long(); err != nil {
					return "", err
				}
			}
			if s, err = items(n); err != nil {
				return "", err
			}
			s = string(code) + s
		case TYPE_DICT:
			s = "{"
			for {
				k, err := object()
				if err != nil {
					return "", err
				}
				if k == string(TYPE_NULL) {
					break
				}
				v, err := object()
				if err != nil {
					return "", err
				}
				s += k + ":" + v + ","
			}
			s += "}"
		default:
			return "", fmt.Errorf("type code %q at %d", code, pos-1)
		}
		if idx >= 0 {
			refs[idx] = s
		}
		return s, nil
	}
	s, err := object()
	if err == nil && pos != len(data) {
		err = fmt.Errorf("%d bytes after the object", len(data)-pos)
	}
	return s, err
}

// TestMarshalLoadsSameAsCPython reads what CPython writes of values in
// every version and what orochi writes, with marshal.loads and
// marshal.load, and compares the values read.
func TestMarshalLoadsSameAsCPython(t *testing.T) {
	dumps := runCPython(t, marshalPrelude+`
for v in values:
    d = {}
    for version in range(6):
        try:
            d[version] = marshal.dumps(v, version).hex()
        except ValueError:
            pass
    print(repr(d) + ',')
`)
	checkMarshalProgram(t, marshalPrelude+`
dumps = [
`+dumps+`]
for i, (v, data) in enumerate(zip(values, dumps)):
    for version, h in data.items():
        x = marshal.loads(bytes.fromhex(h))
        print(i, version, show(x), show(x) == show(v))
        y = marshal.loads(marshal.dumps(v, version))
        if show(y) != show(v):
            print(i, version, 'round trip', show(y))
for version in range(6):
    for v in ([shared_tuple, shared_tuple], [shared_str, shared_str, (shared_str,)]):
        x = marshal.loads(marshal.dumps(v, version))
        print(version, x[0] is x[1], x[0] == v[0], show(x))
    vs = values if version == 5 else [v for v in values if type(v) is not slice]
    x = marshal.loads(marshal.dumps(vs, version))
    print(version, len(x), show(x) == show(vs))
f = F()
for v in (1, s('two'), [3.0], None, values):
    marshal.dump(v, f)
marshal.dump(shared_tuple, f, 2)
g = F(b''.join(f.written))
for _ in range(7):
    try:
        print(show(marshal.load(g)))
    except Exception as e:
        print(type(e).__name__ + ':', e)
print(len(f.written), g.pos == len(g.data))
# Bytes objects of zero or one byte are the singletons of
# PyBytes_FromStringAndSize; a str of one Latin-1 character is a singleton.
data = [bytes.fromhex(h) for h in ('7301000000ff', '7302000000abcd', '7300000000',
                                   '7a0161', 'da0162', '7502000000c3a9', '7a00')]
print([marshal.loads(d) is marshal.loads(d) for d in data])
`)
}

// marshalBadData is marshal data that marshal.loads rejects, or that is
// unusual and read.
var marshalBadData = []string{
	"",                                  // nothing
	"?",                                 // unknown type code
	"\x01",                              // unknown type code
	"i\x01\x02",                         // short int
	"l",                                 // short long
	"l\x01\x00\x00\x00\x00\x80",         // digit out of range
	"l\x01\x00\x00\x00\x00\x00",         // unnormalized long
	"l\x02\x00\x00\x00\x01\x00\x00\x00", // unnormalized long
	"l\x00\x00\x00\x80",                 // long size out of range
	"l\xff\xff\xff\x7f",                 // short long
	"l\x00\x00\x00\x00",                 // zero
	"l\xfe\xff\xff\xff\x01\x00\x02\x00", // negative
	"l\x03\x00\x00\x00\xff\x7f\xff\x7f\xff\x7f", // 2**45 - 1
	"g\x00\x00\x00",                         // short binary float
	"y\x00\x00\x00\x00\x00\x00\x00\x00",     // short binary complex
	"f\x03abc",                              // bad float text
	"f\x031.5",                              // float text
	"f\x03inf",                              // float text
	"f\x05",                                 // short float text
	"x\x031.5\x01x",                         // bad complex text
	"x\x031.5\x04-2.5",                      // complex text
	"s\xff\xff\xff\xff",                     // bytes size out of range
	"s\x05\x00\x00\x00ab",                   // short bytes
	"u\x02\x00\x00\x00\xff\xfe",             // bad UTF-8
	"u\x03\x00\x00\x00\xed\xa0\x80",         // surrogate
	"u\xff\xff\xff\x7f",                     // short str
	"u\xff\xff\xff\xff",                     // str size out of range
	"a\x01\x00\x00\x00\xff",                 // ASCII that is not
	"z\x01\xe9",                             // short ASCII that is not
	"Z\x02ab",                               // interned short ASCII
	"t\x02\x00\x00\x00ab",                   // interned
	"t\x02\x00\x00\x00\xc3\xa9",             // interned, not ASCII
	"A\x00\x00\x00\x00",                     // empty interned ASCII
	"(\x02\x00\x00\x00N",                    // short tuple
	"(\x00\x00\x00\x80",                     // tuple size out of range
	")\x01",                                 // short small tuple
	")\x020N",                               // NULL in a tuple
	"[\xff\xff\xff\xff",                     // list size out of range
	"[\x01\x00\x00\x000",                    // NULL in a list
	"[\x02\x00\x00\x00N",                    // short list
	"{N",                                    // dict without its end
	"{0",                                    // empty dict
	"{N0",                                   // NULL value
	"{[\x00\x00\x00\x00N0",                  // unhashable key
	"<\x01\x00\x00\x000",                    // NULL in a set
	"<\xff\xff\xff\xff",                     // set size out of range
	"<\x01\x00\x00\x00[\x00\x00\x00\x00",    // unhashable element
	">\x00\x00\x00\x00",                     // empty frozenset
	">\x02\x00\x00\x00NN",                   // the same element twice
	">\x01\x00\x00\x000",                    // NULL in a frozenset
	":NN",                                   // short slice
	":NNN",                                  // slice
	":N0N",                                  // NULL in a slice
	"r\x00\x00\x00\x00",                     // invalid reference
	"r\xff\xff\xff\xff",                     // negative reference
	"\xdb\x01\x00\x00\x00r\x00\x00\x00\x00", // list containing itself
	"\xa8\x01\x00\x00\x00r\x00\x00\x00\x00", // tuple containing itself
	"\xa9\x01r\x00\x00\x00\x00",             // small tuple containing itself
	"\xbe\x01\x00\x00\x00r\x00\x00\x00\x00", // frozenset containing itself
	"\xbc\x01\x00\x00\x00r\x00\x00\x00\x00", // set containing itself
	"\xfb\xe9\x01\x00\x00\x00r\x00\x00\x00\x00r\x01\x00\x00\x000", // dict containing itself
	"\xba\xe9\x01\x00\x00\x00r\x01\x00\x00\x00r\x00\x00\x00\x00",  // slice containing itself
	"0",                                     // NULL
	"S",                                     // StopIteration
	".",                                     // Ellipsis
	"\xce",                                  // None with FLAG_REF
	"\xe9\x01\x00\x00\x00",                  // int with FLAG_REF
	"\xe9\x01\x00\x00\x00r\x00\x00\x00\x00", // a reference after the object
	"N\x00",                                 // more data after the object
	"c",                                     // short code
	"c\x00\x00\x00\x00",                     // short code
	strings.Repeat("[\x01\x00\x00\x00", 3000) + "N", // nested too deeply
	strings.Repeat(")\x01", 1999) + "N",             // nested deeply
	strings.Repeat(")\x01", 2000) + "N",             // nested too deeply
}

// TestMarshalErrorsSameAsCPython compares what marshal.loads makes of
// marshalBadData, the errors of marshal.dumps, the versions and arguments
// that marshal takes, and the module's names and docstrings.
func TestMarshalErrorsSameAsCPython(t *testing.T) {
	var data strings.Builder
	for _, d := range marshalBadData {
		fmt.Fprintf(&data, "    %q,\n", hex.EncodeToString([]byte(d)))
	}
	checkMarshalProgram(t, marshalPrelude+`
def brief(r):
    t = type(r).__name__
    if isinstance(r, (tuple, list, set, frozenset, dict)):
        items = list(r.values()) if isinstance(r, dict) else list(r)
        return t + ' of ' + str(len(r)) + (' containing itself' if any(x is r for x in items) else '')
    return t + ' ' + repr(r)[:300]

def call(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '->', r.hex() if isinstance(r, bytes) else brief(r))

bad = [
`+data.String()+`]
for i, h in enumerate(bad):
    call(i, lambda: marshal.loads(bytes.fromhex(h)))
call('shared int', lambda: (lambda x: x[0] is x[1])(marshal.loads(b'[\x02\x00\x00\x00\xe9\x07\x00\x00\x00r\x00\x00\x00\x00')))

code = compile('x = 1', 'f', 'exec')
call('dumps code', lambda: marshal.dumps(code, allow_code=False))
call('dumps code in a list', lambda: marshal.dumps([1, code], allow_code=False))
call('dumps code in a set', lambda: marshal.dumps({1, code}, allow_code=False))
call('loads code', lambda: marshal.loads(b'c' + bytes(40), allow_code=False))
call('loads code in a tuple', lambda: marshal.loads(b'(\x01\x00\x00\x00c', allow_code=False))
call('load code', lambda: marshal.load(F(b'c'), allow_code=False))
call('dump code', lambda: marshal.dump(code, F(), allow_code=False))
call('object', lambda: marshal.dumps(object()))
call('object in a tuple', lambda: marshal.dumps([1, (2, object())]))
call('object in a set', lambda: marshal.dumps({1, (2, object)}))
call('object in a frozenset', lambda: marshal.dumps(frozenset({1, (2, object)})))
call('object in a dict', lambda: marshal.dumps({1: [object()]}))
call('object in a slice', lambda: marshal.dumps(slice(1, object())))
class S(str): pass
class I(int): pass
class T(tuple): pass
call('str subclass', lambda: marshal.dumps(S('a')))
call('int subclass', lambda: marshal.dumps(I(1)))
call('tuple subclass', lambda: marshal.dumps(T()))
call('bool', lambda: marshal.dumps(True))
call('type', lambda: marshal.dumps(int))
nested = []
for _ in range(3000):
    nested = [nested]
call('nested', lambda: marshal.dumps(nested))
nested = ()
for _ in range(1999):
    nested = (nested,)
call('nested 1999', lambda: len(marshal.dumps(nested)))
call('nested 2000', lambda: len(marshal.dumps((nested,))))
for version in (-1, 0, 4, 5, 6, 100, 2**31 - 1, -2**31):
    call('version %d' % version, lambda: marshal.dumps((1, s('a'), s('1.', '5'), shared_str, shared_str), version))
call('version 2**31', lambda: marshal.dumps(1, 2**31))
call('version 2**64', lambda: marshal.dumps(1, 2**64))
call('version float', lambda: marshal.dumps(1, 1.5))
call('version str', lambda: marshal.dumps(1, '1'))
call('version None', lambda: marshal.dumps(1, None))
call('version bool', lambda: marshal.dumps(1.5, True))
call('no arguments', lambda: marshal.dumps())
call('version keyword', lambda: marshal.dumps(1, version=2))
call('value keyword', lambda: marshal.dumps(value=1))
call('allow_code positional', lambda: marshal.dumps(1, 2, 0))
call('allow_code keyword', lambda: marshal.dumps(1, 2, allow_code=0))
call('allow_code list', lambda: marshal.dumps(1, 2, allow_code=[]))
call('unknown keyword', lambda: marshal.dumps(1, x=1))
call('loads str', lambda: marshal.loads('N'))
call('loads int', lambda: marshal.loads(1))
call('loads allow_code', lambda: marshal.loads(b'N', allow_code=True))
call('loads two', lambda: marshal.loads(b'N', b'N'))
call('loads none', lambda: marshal.loads())
call('dump to object', lambda: marshal.dump(1, object()))
call('dump of object', lambda: marshal.dump(object(), F()))
call('dump one', lambda: marshal.dump(1))
call('dump version', lambda: marshal.dump(1, F(), 1.5))
call('load from object', lambda: marshal.load(object()))
class R:
    def read(self, n):
        return 'N'
    def readinto(self, m):
        return 1
call('load str', lambda: marshal.load(R()))
call('load empty', lambda: marshal.load(F()))
call('load short', lambda: marshal.load(F(b'i\x01')))
call('load bad', lambda: marshal.load(F(b'?')))
call('load allow_code', lambda: marshal.load(F(b'N'), allow_code=0))
print(marshal.version)
print(sorted(k for k in dir(marshal) if not k.startswith('__')))
print(repr(marshal.__doc__))
for name in ('dump', 'load', 'dumps', 'loads'):
    f = getattr(marshal, name)
    print(name, repr(f.__doc__), f.__text_signature__)
`)
}

// TestMarshalCodeFieldErrorsSameAsCPython compares the errors of reading
// code objects whose fields have the wrong types or sizes, which orochi
// checks as CPython's _PyCode_Validate and intern_strings do, before it
// reads their bytecode.
func TestMarshalCodeFieldErrorsSameAsCPython(t *testing.T) {
	checkMarshalProgram(t, `import marshal

def i32(n):
    return n.to_bytes(4, 'little', signed=True)

def code(argcount=0, posonly=0, kwonly=0, stacksize=0, flags=0, co_code=b'', consts=(),
         names=(), lnames=(), lkinds=b'', filename='f', name='n', qualname='n',
         firstlineno=1, linetable=b'', exctable=b'', raw_consts=None):
    out = b'c' + i32(argcount) + i32(posonly) + i32(kwonly) + i32(stacksize) + i32(flags)
    out += marshal.dumps(co_code, 2)
    out += marshal.dumps(consts, 2) if raw_consts is None else raw_consts
    for v in (names, lnames, lkinds, filename, name, qualname):
        out += marshal.dumps(v, 2)
    return out + i32(firstlineno) + marshal.dumps(linetable, 2) + marshal.dumps(exctable, 2)

cases = [
    ('code None', code(co_code=None)),
    ('code str', code(co_code='')),
    ('consts list', code(consts=[])),
    ('names None', code(names=None)),
    ('lnames list', code(lnames=[])),
    ('lkinds str', code(lkinds='')),
    ('kinds length', code(lnames=('a',), lkinds=b'')),
    ('kinds length 2', code(lnames=(), lkinds=b' ')),
    ('filename bytes', code(filename=b'f')),
    ('name None', code(name=None)),
    ('qualname int', code(qualname=1)),
    ('linetable str', code(linetable='')),
    ('exctable None', code(exctable=None)),
    ('argcount < posonly', code(posonly=1)),
    ('posonly < 0', code(argcount=1, posonly=-1)),
    ('kwonly < 0', code(kwonly=-1)),
    ('stacksize < 0', code(stacksize=-1)),
    ('flags < 0', code(flags=-1)),
    ('varnames too small', code(argcount=1)),
    ('varargs too small', code(flags=0x04)),
    ('varkeywords too small', code(flags=0x08)),
    ('kwonly too small', code(kwonly=1)),
    ('names int', code(names=(1,))),
    ('names bytes', code(names=(b'a',))),
    ('lnames int', code(lnames=(1,), lkinds=b' ')),
    ('names and lnames', code(names=('a', 2), lnames=(None,), lkinds=b' ')),
    ('short', code()[:-3]),
    ('short header', code()[:9]),
    ('code in a code', code(raw_consts=b')\x01' + code(co_code=None))),
    ('code in a code 2', code(raw_consts=b')\x01' + code(names=(1,)))),
]
for label, data in cases:
    try:
        r = marshal.loads(data)
    except Exception as e:
        m = str(e)
        if '.c:' in m:
            # CPython's PyErr_BadInternalCall names its file and line.
            m = m[m.index(': ') + 2:]
        print(label, type(e).__name__ + ':', m)
    else:
        print(label, 'loaded', type(r).__name__)
`)
}

// marshalCodeSource is a program with the constructs whose instructions
// the test programs lack, which marshal's code objects must hold too.
const marshalCodeSource = `import sys

class C:
    attr = 1
    def m(self, x=2, *args, y=3, **kw):
        return super().__init_subclass__, x, args, y, kw
    @staticmethod
    def st(*, k):
        return k

class D(C):
    def m(self, *a, **k):
        def inner():
            return __class__, self
        return super().m(*a, **k), inner()

class Meta(type):
    def __new__(mcls, name, bases, ns, **kw):
        ns['kw'] = kw
        return super().__new__(mcls, name, bases, ns)

class K(metaclass=Meta, flag=True):
    __slots__ = ('a',)
    x: int = 1

def f[T: int = str, *Ts = (), **P = ()](x: T = 1, *, y: int = 2) -> T:
    return x

def g[T](x, y=1):
    return [x for x in range(y)]

type Alias[K] = dict[K, int]

def gen(x):
    v = yield from x
    w = yield v
    try:
        yield w
    finally:
        print('finally', w)
    return w

async def agen(xs):
    for x in xs:
        yield x

class Aw:
    def __await__(self):
        return (yield 'suspended')

class ACM:
    async def __aenter__(self):
        return await Aw()
    async def __aexit__(self, *exc):
        return False

async def coro(xs):
    out = []
    async for x in agen(xs):
        out.append(x)
    try:
        raise ExceptionGroup('eg', [ValueError(1), TypeError(2), KeyError(3)])
    except* ValueError as e:
        out.append(repr(e.exceptions))
    except* (TypeError, KeyError) as e:
        out.append(len(e.exceptions))
    async with ACM() as v:
        out.append(v)
    return out

def m(p):
    match p:
        case {'a': 1, **rest}:
            return rest
        case [1, *xs, 2]:
            return xs
        case C(attr=1) as c if c:
            return 'C'
        case str() | bytes():
            return 'text'
        case (1 | 2) as n:
            return n
        case _:
            return None

def outer():
    a = 1
    def inner():
        nonlocal a
        a += 1
        b = a
        del a
        return b
    return inner

class W:
    def __enter__(self):
        return self
    def __exit__(self, *exc):
        print('exit', exc[0])
        return True

def with_(n):
    with W() as w, W():
        if n:
            raise KeyError(n)
    return n, [y := 2 * x for x in range(n) if x], y if n > 1 else 0

def comp(n):
    return ({k: v for k, v in zip('ab', range(n))}, {x % 3 for x in range(n)},
            list(x * y for x in range(n) for y in range(x)), [*range(n), *'xy'], {**{'a': 1}, 'b': 2})

def loops(n):
    out = []
    for i in range(n):
        if i == 1:
            continue
        try:
            if i == 3:
                break
            out.append(i)
        finally:
            out.append(-i)
    else:
        out.append('else')
    while n:
        n -= 1
    else:
        out.append('while else')
    return out

def raising(x):
    try:
        try:
            1 / x
        except ZeroDivisionError as e:
            raise ValueError('zero') from e
        else:
            return 'else'
        finally:
            print('finally')
    except ValueError as e:
        return repr(e), repr(e.__cause__)

def items(xs):
    a, *b, c = xs
    xs[1:2] = [9]
    del xs[0]
    xs[0] += 1
    return a, b, c, xs, xs[::-1], xs[1:], 1 < len(xs) <= 4, not xs, -a, ~a, +a

g1 = 0
def glob():
    global g1
    g1 += 1
    del g1
    return 'g1' in globals()

gr = gen(iter([1, 2]))
print(next(gr), next(gr), next(gr), gr.send(6), next(gr, 'done'))
c = coro([1, 2])
print(c.send(None), end=' ')
try:
    c.send('resumed')
except StopIteration as e:
    print(e.value)
print(D().m(5, 6, y=7, z=8)[0][1:], C.st(k=1), f(), f.__type_params__, g(1, 3), Alias.__value__)
print(K.kw, K.__slots__, K.__annotations__)
print(m({'a': 1, 'b': 2}), m([1, 3, 4, 2]), m(C()), m(b'x'), m(2), m(1.5))
print(outer()(), with_(0), with_(3), comp(4), loops(5), raising(0), raising(1))
print(items([1, 2, 3, 4]), glob())
print(f'{1!r:>{3}}|{"x"!a}|{2.5:.3f}|{sys.maxsize > 0}|{"s"!s:3}|{3:{"<"}{2}}')
lam = lambda a, /, b=2, *c, d, **e: (a, b, c, d, e)
print(lam(1, d=4, z=5), list((lambda: (yield 1))()), [*map(lambda x: x * 2, (1, 2))])
assert lam, 'message'
try:
    assert not lam, 'message'
except AssertionError as e:
    print('assert', e)
`

// marshalTestSources returns the sources whose code objects the tests
// write and read: marshalCodeSource and the test programs.
func marshalTestSources(t *testing.T) map[string]string {
	t.Helper()
	sources := map[string]string{"<marshal>": marshalCodeSource}
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no programs in testdata/programs: %v", err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sources[file] = string(src)
	}
	return sources
}

// marshalTestCompile compiles src as a module, failing the test when it
// does not compile.
func marshalTestCompile(t *testing.T, ts *ThreadState, src, filename string) *PyCodeObject {
	t.Helper()
	co := Py_CompileStringExFlags(ts, []byte(src), filename, Py_file_input, nil, -1)
	if co.IsNULL() {
		t.Fatalf("%s: %s", filename, formatExceptionForPanic(ts))
	}
	decodeTestCode(asCode(co))
	return asCode(co)
}

// decodeTestCode decodes the instructions of the code objects of co, which the
// compiler has made, for tests that read them, or change them, before the code
// runs.
func decodeTestCode(co *PyCodeObject) {
	walkTestCodeObjects(co, func(co *PyCodeObject) {
		if co.code == nil {
			co.positions()
			co.code = co.instructions()
			co.setInstrsData("")
			co.setLinetableData("")
		}
	})
}

// marshalTestError returns the type and message of the exception being
// raised, which it clears.
func marshalTestError(ts *ThreadState) string {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return "no exception"
	}
	text := Py_TYPE(exc).TpName + ": "
	if msg := PyObject_Str(ts, exc); msg.IsNULL() {
		PyErr_Clear(ts)
		text += "<str() failed>"
	} else {
		text += PyUnicode_AsUTF8(asStr(msg))
	}
	return text
}

// marshalTestLoad reads data with PyMarshal_ReadObjectFromString and
// returns what it read, or NULL and the type and message of the exception
// that it raised.
func marshalTestLoad(ts *ThreadState, data string) (Value, string) {
	v := PyMarshal_ReadObjectFromString(ts, data)
	if !v.IsNULL() {
		return v, ""
	}
	return NULL, marshalTestError(ts)
}

// marshalTestDump writes v with PyMarshal_WriteObjectToString, failing the
// test when it cannot.
func marshalTestDump(t *testing.T, ts *ThreadState, v Value, version int) string {
	t.Helper()
	data := PyMarshal_WriteObjectToString(ts, v, version)
	if data.IsNULL() {
		t.Fatalf("dumps: %s", marshalTestError(ts))
	}
	return PyBytes_AS_STRING(data)
}

// marshalTestCodeDiff returns how the code objects a and b differ, or "".
func marshalTestCodeDiff(ts *ThreadState, a, b *PyCodeObject) string {
	strs := func(names []*StrObject) []string {
		out := []string{}
		for _, s := range names {
			out = append(out, s.goString())
		}
		return out
	}
	fields := []struct {
		name string
		x, y any
	}{
		{"co_flags", int(a.coFlags), int(b.coFlags)},
		{"co_argcount", a.coArgcount, b.coArgcount},
		{"co_posonlyargcount", int(a.coPosonlyargcount), int(b.coPosonlyargcount)},
		{"co_kwonlyargcount", int(a.coKwonlyargcount), int(b.coKwonlyargcount)},
		{"co_stacksize", a.stacksize(), b.stacksize()},
		{"co_firstlineno", int(a.coFirstlineno), int(b.coFirstlineno)},
		{"co_nlocalsplus", a.coNlocalsplus, b.coNlocalsplus},
		{"co_framesize", a.coFramesize, b.coFramesize},
		{"co_nlocals", a.nlocals(), b.nlocals()},
		{"co_ncellvars", int(a.coNcellvars), int(b.coNcellvars)},
		{"co_nfreevars", int(a.coNfreevars), int(b.coNfreevars)},
		{"co_filename", a.coFilename.goString(), b.coFilename.goString()},
		{"co_name", a.coName.goString(), b.coName.goString()},
		{"co_qualname", a.coQualname.goString(), b.coQualname.goString()},
		{"co_names", strs(a.names()), strs(b.names())},
		{"co_localsplusnames", strs(a.localsplusnames()), strs(b.localsplusnames())},
		{"co_localspluskinds", a.kinds(), b.kinds()},
		{"the instructions", a.code, b.code},
		{"the positions", a.positions(), b.positions()},
		{"the exception table", a.coExceptiontable, b.coExceptiontable},
		{"the number of constants", len(a.coConsts.ObItem), len(b.coConsts.ObItem)},
	}
	for _, f := range fields {
		if !reflect.DeepEqual(f.x, f.y) {
			return fmt.Sprintf("%s: %v, %v", f.name, f.x, f.y)
		}
	}
	for i, x := range a.coConsts.ObItem {
		if d := marshalTestConstDiff(ts, x, b.coConsts.ObItem[i]); d != "" {
			return fmt.Sprintf("constant %d: %s", i, d)
		}
	}
	return ""
}

// marshalTestConstDiff returns how the constants x and y differ, or "":
// what version 2 of marshal writes of them, which has no references and
// does not say which strs are interned, and their code objects and slices
// item by item.
func marshalTestConstDiff(ts *ThreadState, x, y Value) string {
	switch {
	case Py_TYPE(x) != Py_TYPE(y):
		return Py_TYPE(x).TpName + ", " + Py_TYPE(y).TpName
	case PyCode_Check(x):
		if d := marshalTestCodeDiff(ts, asCode(x), asCode(y)); d != "" {
			return asCode(x).coQualname.goString() + ": " + d
		}
		return ""
	case PySlice_Check(x):
		sx, sy := asSlice(x), asSlice(y)
		for i, p := range [][2]Value{{sx.start, sy.start}, {sx.stop, sy.stop}, {sx.step, sy.step}} {
			if d := marshalTestConstDiff(ts, p[0], p[1]); d != "" {
				return fmt.Sprintf("slice item %d: %s", i, d)
			}
		}
		return ""
	case PyTuple_CheckExact(x):
		// A folded tuple may have slices, which version 2 does not write.
		ix, iy := asTuple(x).ObItem, asTuple(y).ObItem
		if len(ix) != len(iy) {
			return fmt.Sprintf("%d items, %d items", len(ix), len(iy))
		}
		for i := range ix {
			if d := marshalTestConstDiff(ts, ix[i], iy[i]); d != "" {
				return fmt.Sprintf("tuple item %d: %s", i, d)
			}
		}
		return ""
	}
	dx := PyMarshal_WriteObjectToString(ts, x, 2)
	dy := PyMarshal_WriteObjectToString(ts, y, 2)
	if dx.IsNULL() || dy.IsNULL() {
		return "not marshallable: " + marshalTestError(ts)
	}
	if PyBytes_AS_STRING(dx) != PyBytes_AS_STRING(dy) {
		return fmt.Sprintf("%x, %x", PyBytes_AS_STRING(dx), PyBytes_AS_STRING(dy))
	}
	return ""
}

// TestMarshalCodeRoundTrip writes the code objects of marshalTestSources
// in every version and reads them back: what is read must be what was
// written, and writing it again must give the same bytes.
//
// The compiler's constants of one byte are the singletons of
// PyBytes_FromStringAndSize, which marshal writes with FLAG_REF (they are
// immortal in CPython) and reads as new objects, as CPython's does, so the
// bytes compared are those of a second round.
func TestMarshalCodeRoundTrip(t *testing.T) {
	ts := newInitializedThreadState(t)
	for name, src := range marshalTestSources(t) {
		co := marshalTestCompile(t, ts, src, name)
		for version := 0; version <= Py_MARSHAL_VERSION; version++ {
			data := PyMarshal_WriteObjectToString(ts, co.value(), version)
			if data.IsNULL() {
				// Slices are written from version 5 on, and code objects hold
				// constant slices, as CPython 3.14's do.
				if msg := marshalTestError(ts); version >= 5 || msg != "ValueError: unmarshallable object" {
					t.Fatalf("%s, version %d: dumps: %s", name, version, msg)
				}
				continue
			}
			back, msg := marshalTestLoad(ts, PyBytes_AS_STRING(data))
			if back.IsNULL() {
				t.Errorf("%s, version %d: loads: %s", name, version, msg)
				continue
			}
			if d := marshalTestCodeDiff(ts, co, asCode(back)); d != "" {
				t.Errorf("%s, version %d: %s", name, version, d)
			}
			again := marshalTestDump(t, ts, back, version)
			back2, msg := marshalTestLoad(ts, again)
			if back2.IsNULL() {
				t.Errorf("%s, version %d: loads of the second round: %s", name, version, msg)
				continue
			}
			if third := marshalTestDump(t, ts, back2, version); third != again {
				t.Errorf("%s, version %d: writing what was read gives other bytes", name, version)
			}
		}
	}
}

// TestMarshalVerifierNewVerifierNoStateRegisters loads code whose blocks
// keep no register (module code, which uses names) and loops, with a
// verifier that the pool makes new: two collections empty marshalVerifiers.
// Its blocks must count as reached once a path reached them; a block that
// counted as reached for the first time on every path made the loop run
// until the work budget ("too complex to verify").
func TestMarshalVerifierNewVerifierNoStateRegisters(t *testing.T) {
	ts := newInitializedThreadState(t)
	src := "import os\nif __name__ == '__main__':\n    while True:\n        buf = os.read(0, 1024)\n        if not buf:\n            break\n        os.write(1, buf)\n"
	co := marshalTestCompile(t, ts, src, "echo.py")
	data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
	for i := 0; i < 5; i++ {
		runtime.GC()
		runtime.GC()
		if back, msg := marshalTestLoad(ts, data); back.IsNULL() {
			t.Fatalf("load %d: %s", i, msg)
		}
	}
}

// TestMarshalLargeCode loads functions and modules that are far larger than what people
// write, as programs that write programs make them: the limits of the verification leave
// them alone, and a module that was imported once is imported from its pyc file too.
func TestMarshalLargeCode(t *testing.T) {
	ts := newInitializedThreadState(t)
	each := func(n int, f func(i int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(f(i))
		}
		return b.String()
	}
	same := func(s string) func(int) string { return func(int) string { return s } }
	numbered := func(format string) func(int) string {
		return func(i int) string { return strings.ReplaceAll(format, "#", strconv.Itoa(i)) }
	}
	for _, c := range []struct{ name, src, want string }{
		{"a template of 12000 values", "x = 1\nr = len(t'" + strings.Repeat("{x}", 12000) + "'.interpolations)", "12000"},
		{"a call with 40000 arguments", "def f(*a): return len(a)\nx = 1\nr = f(" + strings.Repeat("x, ", 40000) + ")", "40000"},
		{"a dict of 60000 lists", "x = 1\nr = len({" + each(60000, numbered("#: [x], ")) + "})", "60000"},
		{"6000 try statements", "def f(x):\n    k = 0\n" + each(6000, numbered("    try: k += x\n    except ValueError: k -= #\n")) + "    return k\nr = f(1)", "6000"},
		{"4000 with statements", "import threading\nc = threading.Lock()\ndef f(x):\n    k = 0\n" + each(4000, same("    with c: k += x\n")) + "    return k\nr = f(1)", "4000"},
		{"1500 loops over 1500 variables", "def f(x):\n" + each(1500, numbered("    v# = 0\n")) + each(1500, numbered("    for i in x: v# += i\n")) + "    return v0 + v1499\nr = f([1, 2])", "6"},
		{"2500 branches over 2500 variables", "def f(x):\n    k = 0\n" + each(2500, numbered("    v# = x + #\n")) + each(2500, numbered("    if v# > 3: k += 1\n")) + "    return k\nr = f(1)", "2497"},
		{"5000 awaits", "async def g(): return 1\nasync def f():\n    k = 0\n" + each(5000, same("    k += await g()\n")) + "    return k\ntry: f().send(None)\nexcept StopIteration as e: r = e.value", "5000"},
		{"3000 comprehensions", "def f(x):\n    k = 0\n" + each(3000, same("    k += len([i for i in x if i])\n")) + "    return k\nr = f([1, 0, 2])", "6000"},
		{"20000 yields", "def f(x):\n    try:\n" + each(20000, same("        yield x\n")) + "    finally: pass\nr = sum(f(1))", "20000"},
	} {
		co := marshalTestCompile(t, ts, c.src+"\n", "large.py")
		back, msg := marshalTestLoad(ts, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
		if back.IsNULL() {
			t.Errorf("%s: %s", c.name, msg)
			continue
		}
		d := PyDict_New()
		PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts))
		if PyEval_EvalCode(ts, back, asDict(d), d).IsNULL() {
			t.Errorf("%s: %s", c.name, marshalTestError(ts))
			continue
		}
		if got := asStr(PyObject_Str(ts, PyDict_GetItemString(ts, d, "r"))).data; got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestMarshalCodeRuns runs the code of the test programs and of
// marshalCodeSource after a round trip through marshal, with
// PyEval_EvalCode in the __main__ module of a new interpreter: their
// output must be that of the code that the compiler made.
func TestMarshalCodeRuns(t *testing.T) {
	for name, src := range marshalTestSources(t) {
		t.Run(filepath.Base(name), func(t *testing.T) {
			run := func(roundTrip bool) (string, string) {
				return marshalInterpreter(t, func(ts *ThreadState) {
					co := Py_CompileStringExFlags(ts, []byte(src), name, Py_file_input, nil, -1)
					if !co.IsNULL() && roundTrip {
						data := PyMarshal_WriteObjectToString(ts, co, Py_MARSHAL_VERSION)
						co = NULL
						if !data.IsNULL() {
							co = PyMarshal_ReadObjectFromString(ts, PyBytes_AS_STRING(data))
						}
					}
					if co.IsNULL() {
						PyErr_Print(ts)
						return
					}
					globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
					if PyDict_SetItemString(ts, globals, "__file__", PyUnicode_FromString(name)) < 0 ||
						PyEval_EvalCode(ts, co, asDict(globals), globals).IsNULL() {
						PyErr_Print(ts)
					}
				})
			}
			wantOut, wantErr := run(false)
			gotOut, gotErr := run(true)
			if wantOut == "" {
				t.Errorf("the program wrote nothing; stderr:\n%s", wantErr)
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

// marshalMutationSource holds the functions whose code
// TestMarshalCodeRejected changes.
const marshalMutationSource = `def f1(a):
    return a
def f2():
    x = 1000
    return x
def f3():
    x = 1
    def g():
        return x
    return g
def f4(g):
    try:
        g()
    except ValueError:
        pass
def f5(g):
    return g(a=1)
def f6():
    yield 1
class C:
    def m(self):
        return lambda: self
def f7(x):
    if x:
        x = 2
    return x
def f8(x):
    assert x
def f9(a, g):
    return a + g()
def f10(g):
    try:
        g()
    except* ValueError as e:
        g(1)
    except* TypeError as e:
        g(2)
def f11():
    type A = 1
    return A
def f12(a):
    g = lambda: a
    [a for a in g]
    return a
`

// marshalTestFindOp returns the index of the first instruction of co with
// the operation op, or -1.
func marshalTestFindOp(co *PyCodeObject, op bytecode.Op) int {
	for i, in := range co.code {
		if in.Op == op {
			return i
		}
	}
	return -1
}

// TestMarshalCodeRejected changes code objects that the compiler made in
// ways that the interpreter loop could misexecute, writes them, and checks
// that reading them fails with the error that names the change.
func TestMarshalCodeRejected(t *testing.T) {
	// at returns the first instruction of co with the operation op, or nil.
	at := func(co *PyCodeObject, op bytecode.Op) *bytecode.Instr {
		if i := marshalTestFindOp(co, op); i >= 0 {
			return &co.code[i]
		}
		return nil
	}
	// last returns the last instruction of co with the operation op, or
	// nil.
	last := func(co *PyCodeObject, op bytecode.Op) *bytecode.Instr {
		for i := len(co.code) - 1; i >= 0; i-- {
			if co.code[i].Op == op {
				return &co.code[i]
			}
		}
		return nil
	}
	cases := []struct {
		name, qualname string
		mutate         func(co *PyCodeObject) bool
		want           string
	}{
		{"unknown operation", "f1", func(co *PyCodeObject) bool {
			co.code[len(co.code)-1].Op = bytecode.Op(bytecode.OpCount)
			return true
		}, fmt.Sprintf("unknown operation %d", bytecode.OpCount)},
		{"register out of range", "f1", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpReturn)
			if in != nil {
				in.A = int32(co.coNlocalsplus + co.stacksize())
			}
			return in != nil
		}, "(Return): operand A"},
		{"constant out of range", "f2", func(co *PyCodeObject) bool {
			// The constants of the quickened code are co_consts and then
			// those that marshal writes as LOAD_SMALL_INT and
			// LOAD_COMMON_CONSTANT: the index past them is past co_consts in
			// the marshal data.
			in := at(co, bytecode.OpLoadConst)
			if in != nil {
				in.B = int32(max(len(co.coConsts.ObItem), len(co.consts)))
			}
			return in != nil
		}, "(LoadConst): operand B"},
		{"name out of range", "f4", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpLoadGlobal)
			if in != nil {
				in.B = co.coNnames
			}
			return in != nil
		}, "(LoadGlobal): operand B"},
		{"jump out of range", "f7", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpJumpIfFalse)
			if in != nil {
				in.B = int32(len(co.code))
			}
			return in != nil
		}, "(JumpIfFalse): operand B"},
		// Only OpJumpBackward checks the eval breaker, so a loop without
		// one (or an OpYield) would never handle a signal or let another
		// thread take the GIL.
		{"loop without JumpBackward", "f7", func(co *PyCodeObject) bool {
			i := marshalTestFindOp(co, bytecode.OpJumpIfFalse)
			if i >= 0 {
				co.code[i].B = int32(i)
			}
			return i >= 0
		}, "(JumpIfFalse): goes back to"},
		{"loop through the exception table", "f4", func(co *PyCodeObject) bool {
			co.coExceptiontable[0].Target = co.coExceptiontable[0].Start
			return true
		}, "goes back to"},
		{"flags", "f9", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpMove)
			if in != nil {
				in.Flags = 4
			}
			return in != nil
		}, "(Move): flags 0x04"},
		// Flag 2 certifies a chain of moves: setting it on a move that
		// no move follows is a lie about the code's shape, which the
		// fusion validation of the load must reject.
		{"fusion flags", "f9", func(co *PyCodeObject) bool {
			for i, in := range co.code {
				if in.Op == bytecode.OpMove && (i+1 == len(co.code) || co.code[i+1].Op != bytecode.OpMove) {
					in.Flags |= 2
					co.code[i] = in
					return true
				}
			}
			return false
		}, "(Move): flags 0x02"},
		{"immediate out of range", "f6", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpIntrinsic1)
			if in != nil {
				in.C = 200
			}
			return in != nil
		}, "(Intrinsic1): bad operands"},
		{"common constant out of range", "f8", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpLoadCommonConstant)
			if in != nil {
				in.B = 99
			}
			return in != nil
		}, "(LoadCommonConstant): bad operands"},
		{"end of the code", "f1", func(co *PyCodeObject) bool {
			n := len(co.code) - 1
			positions := co.positions()[:n]
			co.code = co.code[:n]
			co.lazy().positions.Store(&positions)
			return true
		}, "runs off the end of the code"},
		{"NULL read", "f9", func(co *PyCodeObject) bool {
			i := marshalTestFindOp(co, bytecode.OpMove)
			if i >= 0 {
				co.code[i] = bytecode.Instr{Op: bytecode.OpNop}
				return true
			}
			return false
		}, "(Add): register r4 may be NULL"},
		{"not a cell", "f3", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpStoreDeref)
			if in != nil {
				in.B = in.A
			}
			return in != nil
		}, "(StoreDeref): register r2 may hold another object than the instruction reads"},
		{"not an exception", "f4", func(co *PyCodeObject) bool {
			in := last(co, bytecode.OpReraise)
			if in != nil {
				in.A = 0
			}
			return in != nil
		}, "(Reraise): register r0 may hold another object than the instruction reads"},
		{"not the index of an instruction", "f4", func(co *PyCodeObject) bool {
			in := last(co, bytecode.OpReraise)
			if in != nil && in.B >= 0 {
				in.B = 0
				return true
			}
			return false
		}, "(Reraise): register r0 may hold another object than the instruction reads"},
		{"keyword names", "f5", func(co *PyCodeObject) bool {
			for i, c := range co.coConsts.ObItem {
				if PyTuple_CheckExact(c) {
					co.coConsts.ObItem[i] = PyTuple_Pack(MakeInt(1))
					return true
				}
			}
			return false
		}, "(CallKw): register r4 may hold another tuple than the instruction reads"},
		{"keyword names past the arguments", "f5", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpCallKw)
			if in != nil && in.C == 1 {
				in.C = 0
				return true
			}
			return false
		}, "(CallKw): register r3 may hold another object than the instruction reads"},
		{"not a code object", "f3", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpMakeFunction)
			if in != nil && PyLong_CheckExact(co.coConsts.ObItem[0]) {
				in.B = 0
				return true
			}
			return false
		}, "(MakeFunction): constant 0 is not a code object"},
		{"value of a type alias", "f11", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpMakeFunction)
			if in != nil {
				*in = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.A, B: 0}
			}
			return in != nil
		}, "may hold another tuple than the instruction reads"},
		{"closure", "f3", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpMakeFunction)
			if in != nil {
				in.Flags, in.C = 0, -1
			}
			return in != nil
		}, "(MakeFunction): the closure does not match the 1 free variables of the code"},
		{"yield outside a generator", "f6", func(co *PyCodeObject) bool {
			co.coFlags &^= CO_GENERATOR
			return true
		}, "(Yield): bad operands"},
		{"free variable written", "f3.<locals>.g", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpLoadDeref)
			if in != nil {
				in.A = in.B
			}
			return in != nil
		}, "(LoadDeref): may write another object than a cell to the free variable r0"},
		{"cell argument written and read", "f12", func(co *PyCodeObject) bool {
			in := at(co, bytecode.OpMakeFunction)
			if in != nil {
				in.A = 0
			}
			return in != nil
		}, "(LoadDeref): register r0 may hold another object than the instruction reads"},
		{"cell argument written in a comprehension and read", "f12", func(co *PyCodeObject) bool {
			// The move that puts the cell back after the comprehension.
			i := marshalTestFindOp(co, bytecode.OpLoadDeref)
			for i--; i >= 0; i-- {
				if in := &co.code[i]; in.Op == bytecode.OpMove && in.A == 0 {
					*in = bytecode.Instr{Op: bytecode.OpNop}
					return true
				}
			}
			return false
		}, "(LoadDeref): register r0 may be NULL"},
		{"exception table", "f4", func(co *PyCodeObject) bool {
			co.coExceptiontable[0].Target = int32(len(co.code))
			return true
		}, "exception table entry 0 is invalid"},
		{"localsplus kind", "f1", func(co *PyCodeObject) bool {
			co.kinds()[0] = 0xff
			return true
		}, "code: localsplus 0 has the kind 0xff"},
		{"argument not a local", "f3", func(co *PyCodeObject) bool {
			if !bytes.Equal(co.kinds(), []byte{CO_FAST_LOCAL, CO_FAST_CELL}) {
				return false
			}
			co.kinds()[0], co.kinds()[1] = CO_FAST_CELL, CO_FAST_LOCAL
			co.coArgcount = 1
			return true
		}, "code: argument 0 is not a local"},
		{"temporary registers", "f1", func(co *PyCodeObject) bool {
			co.coFramesize = co.coNlocalsplus + 1<<23
			return true
		}, "code: 8388608 temporary registers"},
		{"positions", "f1", func(co *PyCodeObject) bool {
			positions := co.positions()
			positions = positions[:len(positions)-1]
			co.lazy().positions.Store(&positions)
			return true
		}, "linetable: 1 positions for 2 instructions"},
		{"docstring", "f1", func(co *PyCodeObject) bool {
			if marshalTestFindOp(co, bytecode.OpLoadConst) >= 0 {
				return false
			}
			co.coConsts = PyTuple_New(0)
			co.coFlags |= CO_HAS_DOCSTRING
			return true
		}, "code: CO_HAS_DOCSTRING without constants"},
		// The list of the exceptions that except* clauses raise must hold
		// only exceptions, and nothing else may get it, also now that the
		// verifier joins only the registers live at a block's start.
		{"except* list item", "f10", func(co *PyCodeObject) bool {
			in := last(co, bytecode.OpListAppend)
			if in != nil {
				in.B = 0 // the argument g
			}
			return in != nil
		}, "(Intrinsic2): register"},
		{"except* list escapes", "f10", func(co *PyCodeObject) bool {
			e := -1
			for i, name := range co.localsplusnames() {
				if PyUnicode_AsUTF8(name) == "e" {
					e = i
				}
			}
			in := at(co, bytecode.OpListAppend)
			if in == nil || e < 0 {
				return false
			}
			*in = bytecode.Instr{Op: bytecode.OpMove, A: int32(e), B: in.A}
			return true
		}, "(Intrinsic2): register"},
		{"too few variables", "f1", func(co *PyCodeObject) bool {
			co.coArgcount = 2
			return true
		}, "ValueError: code: co_varnames is too small"},
		{"name not a str", "f4", func(co *PyCodeObject) bool {
			return co.coNnames != 0 // the data is changed below
		}, "SystemError: non-string found in code slot"},
		{"variable not a str", "f4", func(co *PyCodeObject) bool {
			return co.coNlocalsplus != 0
		}, "SystemError: non-string found in code slot"},
	}
	ts := newInitializedThreadState(t)
	for _, c := range cases {
		module := marshalTestCompile(t, ts, marshalMutationSource, "<marshal>")
		var co *PyCodeObject
		var find func(x *PyCodeObject)
		find = func(x *PyCodeObject) {
			if x.coQualname.goString() == c.qualname {
				co = x
			}
			for _, y := range x.coConsts.ObItem {
				if PyCode_Check(y) {
					find(asCode(y))
				}
			}
		}
		find(module)
		if co == nil {
			t.Fatalf("%s: no code object %s", c.name, c.qualname)
		}
		if before, msg := marshalTestLoad(ts, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)); before.IsNULL() {
			t.Fatalf("%s: the code before the change does not load: %s", c.name, msg)
		}
		// The changes below are of the generic instructions that marshal writes, not of the code object's load-time specialized forms.
		co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
		if !c.mutate(co) {
			t.Errorf("%s: the compiler's code of %s changed, so the change does not apply", c.name, c.qualname)
			continue
		}
		data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
		if strings.HasSuffix(c.name, " not a str") {
			// The int 1 in the place of the str, with the same FLAG_REF.
			name := asStr(co.nameAt(0)).goString()
			if c.name == "variable not a str" {
				name = asStr(co.varNameAt(0)).goString()
			}
			item := string([]byte{TYPE_SHORT_ASCII_INTERNED | FLAG_REF, byte(len(name))}) + name
			if n := strings.Count(data, item); n != 1 {
				t.Fatalf("%s: %d times %q in the data", c.name, n, item)
			}
			data = strings.Replace(data, item, string([]byte{TYPE_INT | FLAG_REF, 1, 0, 0, 0}), 1)
		}
		if c.name == "fusion flags" {
			// marshal correctly generalizes the instructions of the object,
			// so the invalid fusion certificate must be put into the encoded
			// bytes themselves. They are orochi's encoding: operation, flags,
			// then the three operands as LEB128 numbers.
			codeBytes := PyBytes_AS_STRING(marshal_code_bytes(co))
			payload := bytes.Index([]byte(data), []byte(codeBytes))
			if payload < 0 {
				t.Fatalf("%s: the marshaled code bytes do not occur in the data", c.name)
			}
			pos := 0
			flagsAt := -1
			for pc := 0; pos < len(codeBytes) && pc < len(co.code); pc++ {
				start := pos
				pos += 2
				for j := 0; j < 3; j++ {
					for {
						if pos >= len(codeBytes) {
							t.Fatalf("%s: truncated instruction in the marshaled code bytes", c.name)
						}
						b := codeBytes[pos]
						pos++
						if b < 0x80 {
							break
						}
					}
				}
				if co.code[pc].Op == bytecode.OpMove && (pc+1 == len(co.code) || co.code[pc+1].Op != bytecode.OpMove) {
					flagsAt = start + 1
					break
				}
			}
			if flagsAt < 0 {
				t.Fatalf("%s: no unchained move in the marshaled code bytes", c.name)
			}
			raw := []byte(data)
			raw[payload+flagsAt] |= 2
			data = string(raw)
		}
		v, msg := marshalTestLoad(ts, data)
		switch {
		case !v.IsNULL():
			t.Errorf("%s: loaded", c.name)
		case !strings.Contains(msg, c.want):
			t.Errorf("%s: %s, want %q", c.name, msg, c.want)
		case strings.Contains(c.want, "Error: "):
		case !strings.HasPrefix(msg, "ValueError: bad marshal data ("):
			t.Errorf("%s: %s", c.name, msg)
		}
	}
}

// TestMarshalRejectsRuntimeForms puts every number that is no operation of
// generic code into the marshaled bytes themselves: the forms that the loop
// gives to an instruction whose cache is filled must not come from outside,
// where no cache stands behind them.
func TestMarshalRejectsRuntimeForms(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, marshalMutationSource, "<marshal>")
	codeBytes := PyBytes_AS_STRING(marshal_code_bytes(co))
	data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
	at := strings.Index(data, codeBytes)
	if at < 0 {
		t.Fatal("the marshaled code bytes do not occur in the data")
	}
	if v, msg := marshalTestLoad(ts, data); v.IsNULL() {
		t.Fatalf("the code does not load unchanged: %s", msg)
	}
	forms := 0
	for op := bytecode.OpCount; op <= 255; op++ {
		raw := []byte(data)
		raw[at] = byte(op)
		want := fmt.Sprintf("unknown operation %d", op)
		if bytecode.Op(op).IsRuntimeForm() {
			forms++
			want = "specific operation in generic marshal data"
		}
		v, msg := marshalTestLoad(ts, string(raw))
		if !v.IsNULL() {
			t.Errorf("operation %d: loaded", op)
		} else if !strings.Contains(msg, want) {
			t.Errorf("operation %d: %s, want %q", op, msg, want)
		}
	}
	if forms == 0 {
		t.Error("no run-time form was tried")
	}
}

// TestMarshalLoadsCPythonCode reads code objects that CPython writes,
// whose bytecode is CPython's: orochi must reject them cleanly.
func TestMarshalLoadsCPythonCode(t *testing.T) {
	out := runCPython(t, `import marshal
sources = [
    'x = 1',
    'def f(a, *b, c=1, **d):\n    return a + c',
    'class C:\n    def m(self):\n        return super().m()\n',
    'try:\n    pass\nexcept* ValueError:\n    pass\n',
    'async def f(x):\n    async with x as y:\n        yield y\n',
    'def g():\n    x = 1\n    def h():\n        return x\n    return h\n',
]
for src in sources:
    print(marshal.dumps(compile(src, 'f', 'exec')).hex())
`)
	ts := newInitializedThreadState(t)
	lines := strings.Fields(out)
	if len(lines) != 6 {
		t.Fatalf("CPython wrote %d code objects", len(lines))
	}
	for i, line := range lines {
		data, err := hex.DecodeString(line)
		if err != nil {
			t.Fatal(err)
		}
		v, msg := marshalTestLoad(ts, string(data))
		if !v.IsNULL() || !strings.HasPrefix(msg, "ValueError: bad marshal data (") {
			t.Errorf("code object %d: %s", i, msg)
		}
	}
}

// TestMarshalCorruptCode reads code objects whose bytes are changed at
// random: reading must not panic, and must either fail with one of
// marshal's errors or read what, written again, reads again.
func TestMarshalCorruptCode(t *testing.T) {
	ts := newInitializedThreadState(t)
	var samples []string
	for _, src := range []string{marshalCodeSource, marshalMutationSource} {
		co := marshalTestCompile(t, ts, src, "<marshal>")
		samples = append(samples, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
		for _, c := range co.coConsts.ObItem {
			if PyCode_Check(c) {
				// Version 2 cannot represent the slice constants the
				// compiler folds (CPython's marshal gains them at version
				// 5); code objects holding one have no version-2 sample.
				if v2 := PyMarshal_WriteObjectToString(ts, c, 2); !v2.IsNULL() {
					samples = append(samples, PyBytes_AS_STRING(v2))
				} else {
					PyErr_Clear(ts)
				}
				samples = append(samples, marshalTestDump(t, ts, c, Py_MARSHAL_VERSION))
			}
		}
	}
	rng := rand.New(rand.NewSource(1))
	small := []byte{0x00, 0x01, 0x02, 0x7f, 0x80, 0xff, 'N', '0', 'r', ')', 'c'}
	loaded, failed := 0, map[string]int{}
	n := 4000
	if testing.Short() {
		n = 400
	}
	for i := range n {
		data := []byte(samples[i%len(samples)])
		for range 1 + rng.Intn(3) {
			if len(data) == 0 {
				break
			}
			pos := rng.Intn(len(data))
			switch rng.Intn(6) {
			case 0:
				data[pos] = byte(rng.Intn(256))
			case 1:
				data[pos] ^= 1 << rng.Intn(8)
			case 2:
				data = data[:pos]
			case 3:
				data = append(data[:pos], data[pos+1:]...)
			case 4:
				data = append(data[:pos], append([]byte{byte(rng.Intn(256))}, data[pos:]...)...)
			case 5:
				data[pos] = small[rng.Intn(len(small))]
			}
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("sample %d: panic: %v\n%s\ndata: %x", i, r, debug.Stack(), data)
				}
			}()
			v, msg := marshalTestLoad(ts, string(data))
			if v.IsNULL() {
				kind, _, _ := strings.Cut(msg, ":")
				switch kind {
				case "ValueError", "UnicodeDecodeError", "EOFError", "TypeError", "SystemError":
					failed[kind]++
				default:
					t.Errorf("sample %d: %s\ndata: %x", i, msg, data)
				}
				return
			}
			loaded++
			again := PyMarshal_WriteObjectToString(ts, v, Py_MARSHAL_VERSION)
			if again.IsNULL() {
				// A value that holds itself is too deeply nested to write.
				PyErr_Clear(ts)
				return
			}
			if w, msg := marshalTestLoad(ts, PyBytes_AS_STRING(again)); w.IsNULL() {
				t.Errorf("sample %d: what was read does not read again: %s\ndata: %x", i, msg, data)
			}
		}()
	}
	t.Logf("%d samples loaded, errors: %v", loaded, failed)
}

// TestMarshalVerifierKnowsEveryOperation checks that marshalVerifier.step
// has a case for each operation of the bytecode (the binary operations
// and comparisons share one), so that no operation that the compiler may
// emit makes marshal reject code as "unknown to marshal".
func TestMarshalVerifierKnowsEveryOperation(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "marshal_code.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "step" || fn.Recv == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CaseClause); ok {
				for _, e := range c.List {
					if sel, ok := e.(*ast.SelectorExpr); ok {
						known[sel.Sel.Name] = true
					}
				}
			}
			return true
		})
	}
	if len(known) == 0 {
		t.Fatal("no cases in marshalVerifier.step")
	}
	for op := range bytecode.Op(len(bytecode.OperandKinds)) {
		if !known["Op"+op.String()] && (op < bytecode.OpAdd || op > bytecode.OpGe) {
			t.Errorf("marshalVerifier.step has no case for %s", op)
		}
	}
}

// TestMarshalCodeDebugRanges reads a code object without debug ranges (-X
// no_debug_ranges): its positions keep their lines only, as _PyCode_New
// removes the columns of CPython's.
func TestMarshalCodeDebugRanges(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, "x = 1\ny = (x +\n     2)\ndef f():\n    return y\n", "<marshal>")
	data := marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)
	config := _Py_GetConfig(ts)
	config.CodeDebugRanges = 0
	back, msg := marshalTestLoad(ts, data)
	config.CodeDebugRanges = 1
	if back.IsNULL() {
		t.Fatal(msg)
	}
	var check func(a, b *PyCodeObject)
	check = func(a, b *PyCodeObject) {
		for i, p := range a.positions() {
			want := p
			if p.Line >= 0 {
				want = bytecode.Position{Line: p.Line, EndLine: p.Line, Col: -1, EndCol: -1}
			}
			if b.positions()[i] != want {
				t.Errorf("%s, instruction %d: %+v, want %+v", a.coQualname.goString(), i, b.positions()[i], want)
			}
		}
		for i, c := range a.coConsts.ObItem {
			if PyCode_Check(c) {
				check(asCode(c), asCode(b.coConsts.ObItem[i]))
			}
		}
	}
	check(co, asCode(back))
}

// TestMarshalFileFunctions checks the PyMarshal_* functions that write to
// and read from files.
func TestMarshalFileFunctions(t *testing.T) {
	ts := newInitializedThreadState(t)
	var buf bytes.Buffer
	PyMarshal_WriteLongToFile(-2, &buf, Py_MARSHAL_VERSION)
	PyMarshal_WriteLongToFile(0x12345678, &buf, Py_MARSHAL_VERSION)
	if got := buf.String(); got != "\xfe\xff\xff\xff\x78\x56\x34\x12" {
		t.Errorf("PyMarshal_WriteLongToFile: %x", got)
	}
	r := bytes.NewReader(buf.Bytes())
	if x := PyMarshal_ReadLongFromFile(ts, r); x != -2 {
		t.Errorf("PyMarshal_ReadLongFromFile: %d", x)
	}
	if x := PyMarshal_ReadShortFromFile(ts, r); x != 0x5678 {
		t.Errorf("PyMarshal_ReadShortFromFile: %#x", x)
	}
	if x := PyMarshal_ReadShortFromFile(ts, r); x != 0x1234 {
		t.Errorf("PyMarshal_ReadShortFromFile: %#x", x)
	}
	if x := PyMarshal_ReadShortFromFile(ts, r); x != -1 || !PyErr_ExceptionMatches(ts, PyExc_EOFError) {
		t.Errorf("PyMarshal_ReadShortFromFile at the end: %d, %s", x, formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)

	// The objects of a file are read one after the other. The code object
	// is one that marshal read, whose strs are interned as marshal reads
	// them (see TestMarshalCodeRoundTrip).
	co := marshalTestCompile(t, ts, marshalCodeSource, "<marshal>")
	code, msg := marshalTestLoad(ts, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
	if code.IsNULL() {
		t.Fatal(msg)
	}
	values := []Value{code, PyTuple_Pack(MakeInt(1), PyUnicode_FromString("x")), Py_None}
	buf.Reset()
	for _, v := range values {
		PyMarshal_WriteObjectToFile(ts, v, &buf, Py_MARSHAL_VERSION)
		if PyErr_Occurred(ts) != nil {
			t.Fatal(marshalTestError(ts))
		}
	}
	all := buf.String()
	r = bytes.NewReader(buf.Bytes())
	var read []string
	for range values {
		v := PyMarshal_ReadObjectFromFile(ts, r)
		if v.IsNULL() {
			t.Fatalf("PyMarshal_ReadObjectFromFile: %s", marshalTestError(ts))
		}
		read = append(read, marshalTestDump(t, ts, v, Py_MARSHAL_VERSION))
	}
	if strings.Join(read, "") != all || r.Len() != 0 {
		t.Errorf("PyMarshal_ReadObjectFromFile read other objects (%d bytes left)", r.Len())
	}
	if v := PyMarshal_ReadObjectFromFile(ts, r); !v.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_EOFError) {
		t.Errorf("PyMarshal_ReadObjectFromFile at the end: %s", formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)

	// A file whose size is known is read whole.
	path := filepath.Join(t.TempDir(), "code")
	if err := os.WriteFile(path, []byte(read[0]), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v := PyMarshal_ReadLastObjectFromFile(ts, f)
	if v.IsNULL() {
		t.Fatalf("PyMarshal_ReadLastObjectFromFile: %s", marshalTestError(ts))
	}
	if d := marshalTestCodeDiff(ts, co, asCode(v)); d != "" {
		t.Errorf("PyMarshal_ReadLastObjectFromFile: %s", d)
	}
}
