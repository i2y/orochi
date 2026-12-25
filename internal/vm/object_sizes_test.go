package vm

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// TestObjectSizes checks that the objects that programs have many of stay in
// their size class of Go's allocator: one more field can make each of them 16 to 64
// bytes larger.
func TestObjectSizes(t *testing.T) {
	for _, x := range []struct {
		name       string
		size, most uintptr
	}{
		{"PyFunctionObject", unsafe.Sizeof(PyFunctionObject{}), 112},
		{"functionRare", unsafe.Sizeof(functionRare{}), 32},
		{"StrObject", unsafe.Sizeof(StrObject{}), 48},
		{"str of 9 to 24 bytes", unsafe.Sizeof(strWith[[2]uint64]{}), 64},
		{"PyGenObject", unsafe.Sizeof(PyGenObject{}), 64},
	} {
		if x.size > x.most {
			t.Errorf("%s has %d bytes, more than the %d of its size class", x.name, x.size, x.most)
		}
	}
	// What an ordinary call reads of a function is in the first 64 bytes.
	if at := unsafe.Offsetof(PyFunctionObject{}.funcRare); at > 56 {
		t.Errorf("funcRare is at %d", at)
	}
}

// TestValueRef checks that a valueRef gives back the value, also an int and a
// float, which a Value holds itself.
func TestValueRef(t *testing.T) {
	if r := (valueRef{}); !r.isNULL() || !r.value().IsNULL() {
		t.Error("the zero valueRef is not NULL")
	}
	for _, v := range []Value{NULL, Py_None, MakeInt(0), MakeInt(-1), MakeInt(1 << 62), MakeFloat(0), MakeFloat(-1.5), PyUnicode_FromString("x")} {
		if r := valueRefOf(v); !Is(r.value(), v) || r.isNULL() != v.IsNULL() {
			t.Errorf("%v comes back as %v", v, r.value())
		}
	}
}

// TestFunctionFields compares the attributes of functions with CPython, also with
// values that are not objects of their own (ints and floats) and after a
// deletion.
func TestFunctionFields(t *testing.T) {
	checkSameAsCPython(t, `
import gc
def plain(): "the doc"
def ann(a: int, b: 'x' = 1) -> float: pass
def params[T](a: T) -> T: return a
def kw(*, k=1): return k
def show(f):
    print(f.__name__, f.__qualname__, repr(f.__doc__), repr(f.__module__), f.__annotations__, f.__annotate__ is None,
          f.__type_params__, f.__defaults__, f.__kwdefaults__, f.__dict__)
for f in plain, ann, params, kw, lambda: 0: show(f)
for value in 5, 1.5, -0.0, None, 'text', (1,), 1 << 80:
    for name in '__doc__', '__module__':
        setattr(plain, name, value)
        print(name, type(getattr(plain, name)).__name__, getattr(plain, name), getattr(plain, name) is getattr(plain, name))
        print(sorted(type(x).__name__ for x in gc.get_referents(plain) if not isinstance(x, dict)))
del plain.__doc__
print(plain.__doc__)
del plain.__module__
print(plain.__module__)
class S(str): pass
plain.__name__ = S('name'); plain.__qualname__ = S('qual')
print(type(plain.__name__).__name__, plain.__name__, type(plain.__qualname__).__name__, plain.__qualname__)
def attempt(f, name, value):
    try: setattr(f, name, value)
    except TypeError as e: print(name, e)
    else: print(name, getattr(f, name))
for name in '__name__', '__qualname__', '__annotations__', '__annotate__', '__type_params__':
    for value in 1, 1.5, None, (), {}:
        attempt(plain, name, value)
        attempt(ann, name, value)
def annotate(format): return {'n': format}
plain.__annotate__ = annotate
print(plain.__annotations__, plain.__annotate__ is annotate, annotate in gc.get_referents(plain))
plain.__annotations__ = {'z': 1}
print(plain.__annotations__, plain.__annotate__)
del plain.__annotations__
print(plain.__annotations__)
plain.__type_params__ = (1, 2)
print(plain.__type_params__)
def gen(): yield 1
gen.__name__ = S('g'); gen.__qualname__ = S('q')
g = gen()
print(g.__name__, g.__qualname__, type(g.__name__).__name__)
`)
}

// TestShortStrs checks that a short str is one object of the size that its
// characters need, with room for all of them, whatever makes it.
func TestShortStrs(t *testing.T) {
	ts := newTestThreadState(t)
	text := strings.Repeat("abcdefgh", 8)
	whole := newStrPiece(text, true)
	makers := map[string]func(n int) *StrObject{
		"newStrPiece": func(n int) *StrObject { return newStrPiece(text[:n], true) },
		"asciiPiece":  func(n int) *StrObject { return asciiPiece(whole, 0, n) },
		"newStrAlloc": func(n int) *StrObject {
			s := newStrAlloc(n, PyUnicode_1BYTE_KIND, true)
			copy(PyUnicode_DATA(s), text)
			return s
		},
		"PyUnicode_New": func(n int) *StrObject {
			s := PyUnicode_New(ts, n, 127)
			copy(PyUnicode_DATA(s), text)
			return s
		},
	}
	const count = 1000
	kept := make([]*StrObject, count)
	for name, f := range makers {
		for n := 2; n <= strInlineSize; n++ {
			want := uint64(48)
			if n > 8 {
				want = 64
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := range kept {
				kept[i] = f(n)
			}
			runtime.ReadMemStats(&after)
			// Another goroutine of the runtime can allocate a little.
			if got := (after.TotalAlloc - before.TotalAlloc) / count; got < want || got > want+8 {
				t.Errorf("%s of %d characters: %d bytes, want %d", name, n, got, want)
			}
			for _, s := range kept {
				if s.data != text[:n] || !s.dataInside() || !s.ascii {
					t.Fatalf("%s of %d characters: %q", name, n, s.data)
				}
			}
		}
	}
}

// TestShortStrOperations compares strs around the lengths at which the objects
// grow (8 and 24 bytes) with CPython, for characters of 1, 2 and 4 bytes.
func TestShortStrOperations(t *testing.T) {
	checkSameAsCPython(t, `
import json, marshal, pickle, sys
class S(str): pass
for c in 'aZ', '\xe9A', '\u0416b', '\U0001f600x':
    for n in 1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 12, 13, 15, 16, 17, 23, 24, 25, 26, 31, 33:
        s = (c * n)[:n]
        size = sys.getsizeof(s)
        parts = [s + 'x', 'x' + s, s[1:], s[:-1], s.upper(), s.lower(), s.swapcase(), s.title(), s.center(n + 3, '*'), s.replace(c[0], 'yy'), '%s|' % s, f'{s}|{n}',
                 ''.join([s, s]), '-'.join(s), s.zfill(n + 2), str(S(s)), S(s)[1:], s.encode().decode(), pickle.loads(pickle.dumps(s)), marshal.loads(marshal.dumps(s)),
                 json.loads(json.dumps(s)), json.loads(json.dumps(s, ensure_ascii=False)), s.split(c[1])[0], s.strip(c[0]), s * 2, ascii(s), repr(s)]
        t = ''
        for x in s:
            t += x
        parts.append(t)
        print(n, [ascii(p) for p in parts], [hash(p) == hash(p[:1] + p[1:]) for p in parts], size, t == s)
`)
}
