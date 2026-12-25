package vm

import (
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
