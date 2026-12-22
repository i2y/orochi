package vm

import (
	"testing"
)

// TestBytesArgumentsWithoutView checks the functions that read a str or an exact
// bytes object directly and take a view (Py_buffer) of any other object: the
// results, the identities and the errors are the same on both ways.
func TestBytesArgumentsWithoutView(t *testing.T) {
	checkSameAsCPython(t, `
import array, io, re
class BS(bytes): pass
class SS(str): pass
def show(f, *a):
    try:
        r = f(*a)
        print(type(r).__name__, repr(r))
    except Exception as e:
        print(type(e).__name__, e)
def kinds(b):
    return b, BS(b), bytearray(b), memoryview(b), array.array('B', b), memoryview(b * 2)[::2]

rx = re.compile(rb'(?P<n>a+)(?P<v>[bc]*)(?P<o>x)?')
for s in kinds(b'zaabcz') + kinds(b'a') + kinds(b'aab'):
    try:
        m = rx.search(s)
    except Exception as e:
        print(type(e).__name__, e)
        continue
    print(m.group(), m.group(1, 2, 3), m['v'], m.groups(b'-'), m.groupdict(), m.group(0) is s, m.span('v'))
for s in ('zaabcz', SS('zaabcz'), 'a', SS('a'), '\u3042aab', '\U0001f600ab', 'aab'):
    m = re.compile('(?P<n>a+)(?P<v>[bc]*)(?P<o>x)?').search(s)
    print(ascii(m.group()), m.groups('-'), m.groupdict(), m.group(0) is s, type(m.group(0)))
    show(m.group, 4)
    show(m.group, 'q')
ba = bytearray(b'zaabcz')
m = rx.search(ba)
del ba[2:]
print(m.group(), m.group(2), m.groupdict())
ba.clear()
print(m.group(), m.groups())

for r in kinds(b'Q') + kinds(b'<\\1>') + (b'', bytearray(), 'Q', 5, None):
    show(re.compile(b'(a)').sub, r, b'xaya')
for r in ('Q', SS('Q'), '<\\1>', SS('<\\1>'), '', '\u3042', '\u3042\\1', '\U0001f600\\g<1>', b'Q', 5, None, '\\'):
    show(re.compile('(a)').sub, r, 'xaya')

for s in kinds(b',') + kinds(b'') + kinds(b',,') + (',', 5, None):
    show(b'a,b,,c'.split, s)
    show(b'a,b,,c'.rsplit, s, 1)
    show(b'a,b,,c'.split, s, 0)
for s in kinds(b'xyz') + kinds(b'') + kinds(b'q') + ('x', None):
    show(bytes, s)
    show(b'-'.join, [b'a', s, b'b'])
    show(b''.join, [s])
    show(b''.join, [s] * 12)
    for make in (io.BytesIO, lambda: io.BufferedWriter(io.BytesIO(), 4), lambda: io.BufferedRandom(io.BytesIO(), 4)):
        f = make()
        show(f.write, b'01')
        show(f.write, s)
        show(f.write, s)
        f.flush()
        show(getattr(f, 'getvalue', None) or f.raw.getvalue)
        f.close()
        show(f.write, s)
f = io.BytesIO(b'abcdef')
f.seek(4)
v = f.getvalue()
print(f.write(v), f.getvalue(), v)
f.seek(20)
print(f.write(b''), len(f.getvalue()), f.write(b'e'), f.getvalue())
g = f.getbuffer()
show(f.write, b'')
show(f.write, b'x')
g.release()
`)
}

// TestBytesArgumentsAllocations checks that these functions do not allocate a
// view for a bytes object.
func TestBytesArgumentsAllocations(t *testing.T) {
	ts := newTestThreadState(t)
	sep, item, comma := PyBytes_FromString(""), PyBytes_FromString("abc"), PyBytes_FromString(",")
	list := PyList_New(0)
	for range 3 {
		PyList_Append(ts, list.value(), item)
	}
	array := PyByteArray_FromStringAndSize(ts, []byte("abcdef"), 6)
	for _, c := range []struct {
		name string
		max  float64
		f    func() Value
	}{
		// the result: an object and its bytes
		{"join", 2, func() Value { return bytes_join(ts, sep, list.value()) }},
		{"bytes(bytearray)", 2, func() Value { return _PyBytes_FromBuffer(ts, array) }},
		// the list and its items besides
		{"split", 2, func() Value { return bytes_split_impl(ts, item, comma, -1) }},
	} {
		var res Value
		n := testing.AllocsPerRun(200, func() { res = c.f() })
		if res.IsNULL() {
			t.Fatalf("%s: %s", c.name, bufferException(t, ts))
		}
		if n > c.max {
			t.Errorf("%s: %v allocations, want at most %v", c.name, n, c.max)
		}
	}
}
