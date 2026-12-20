package vm

// Tests of descrobject.go. The first ones run Python programs that use the
// descriptor types with orochi and with CPython 3.14, whose outputs must be
// the same; the last ones call the descriptors of a type defined here
// through the C API.

import (
	"fmt"
	"testing"
)

// descrPrelude defines show(label, f), which prints repr(f()), or the type
// and message of the exception f raises, with the addresses in reprs
// masked (" at 0x?").
const descrPrelude = `def mask(s):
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
`

// checkDescrProgram runs descrPrelude followed by src with orochi and with
// CPython and compares their outputs.
func checkDescrProgram(t *testing.T, src string) {
	t.Helper()
	checkSameAsCPython(t, descrPrelude+src)
}

// checkDescrProgram315 is checkDescrProgram against CPython 3.15.
func checkDescrProgram315(t *testing.T, src string) {
	t.Helper()
	checkSameAsCPython315(t, descrPrelude+src)
}

// TestDescrMethodDescriptor compares with CPython method descriptors
// (method_descriptor): calls through each calling convention, their
// errors, attributes, __get__ and __reduce__.
func TestDescrMethodDescriptor(t *testing.T) {
	checkDescrProgram(t, `show("str.upper", lambda: str.upper)
show("type(str.upper)", lambda: type(str.upper))
show("str.__dict__['upper'] is str.upper", lambda: str.__dict__['upper'] is str.upper)
show("'a'.upper", lambda: 'a'.upper)
show("type('a'.upper)", lambda: type('a'.upper))
show("'a'.upper()", lambda: 'a'.upper())
show("str.upper('a')", lambda: str.upper('a'))
show("str.upper()", lambda: str.upper())
show("str.upper(1)", lambda: str.upper(1))
show("str.upper('a', 'b')", lambda: str.upper('a', 'b'))
show("str.upper('a', x=1)", lambda: str.upper('a', x=1))
show("str.upper(x=1)", lambda: str.upper(x=1))
show("list.append(l, 1)", lambda: (lambda l: (list.append(l, 1), l))([]))
show("list.append([])", lambda: list.append([]))
show("list.append([], 1, 2)", lambda: list.append([], 1, 2))
show("list.append([], x=1)", lambda: list.append([], x=1))
show("list.append((), 1)", lambda: list.append((), 1))
show("dict.get({1: 2}, 1)", lambda: dict.get({1: 2}, 1))
show("dict.get({}, 1, 3)", lambda: dict.get({}, 1, 3))
show("dict.get({}, 1, x=3)", lambda: dict.get({}, 1, x=3))
show("dict.get({})", lambda: dict.get({}))
show("str.split('a,b', ',')", lambda: str.split('a,b', ','))
show("str.split('a,b', sep=',')", lambda: str.split('a,b', sep=','))
show("str.split('a b', foo=1)", lambda: str.split('a b', foo=1))
show("str.format('{a}{0}', 1, a=2)", lambda: str.format('{a}{0}', 1, a=2))
show("str.join('-', 'ab')", lambda: str.join('-', 'ab'))
show("str.upper.__name__", lambda: str.upper.__name__)
show("str.upper.__qualname__", lambda: str.upper.__qualname__)
show("str.upper.__objclass__", lambda: str.upper.__objclass__)
show("str.upper.__doc__", lambda: str.upper.__doc__)
show("str.upper.__text_signature__", lambda: str.upper.__text_signature__)
show("str.split.__text_signature__", lambda: str.split.__text_signature__)
show("list.append.__doc__", lambda: list.append.__doc__)
show("str.upper.__get__('a')", lambda: str.upper.__get__('a'))
show("str.upper.__get__('a')()", lambda: str.upper.__get__('a')())
show("str.upper.__get__(None, str)", lambda: str.upper.__get__(None, str))
show("str.upper.__get__(1)", lambda: str.upper.__get__(1))
show("str.upper.__get__('a', 1)", lambda: str.upper.__get__('a', 1))
show("str.upper.__reduce__()", lambda: str.upper.__reduce__())
show("list.append.__reduce__()", lambda: list.append.__reduce__())
show("str.upper.__call__", lambda: str.upper.__call__)
show("str.upper.__call__('b')", lambda: str.upper.__call__('b'))
show("setattr(str.upper, '__name__', 'x')", lambda: setattr(str.upper, '__name__', 'x'))
show("delattr(str.upper, '__objclass__')", lambda: delattr(str.upper, '__objclass__'))
show("setattr(str.upper, '__qualname__', 'x')", lambda: setattr(str.upper, '__qualname__', 'x'))
show("setattr(str.upper, 'x', 1)", lambda: setattr(str.upper, 'x', 1))
show("str.upper == str.upper", lambda: str.upper == str.upper)
show("hash(str.upper) == hash(str.upper)", lambda: hash(str.upper) == hash(str.upper))
show("isinstance(str.upper, type(list.append))", lambda: isinstance(str.upper, type(list.append)))
class S(str):
    pass
show("str.upper(S('x'))", lambda: str.upper(S('x')))
show("S.upper", lambda: S.upper)
show("S('y').upper()", lambda: S('y').upper())
show("str.__dict__['maketrans']", lambda: str.__dict__['maketrans'])
show("str.maketrans.__self__", lambda: str.maketrans.__self__)
show("bytes.maketrans.__self__", lambda: bytes.maketrans.__self__)
show("str.maketrans.__qualname__", lambda: str.maketrans.__qualname__)
show("str.__dict__['maketrans'].__func__.__self__", lambda: str.__dict__['maketrans'].__func__.__self__)
show("object.__dict__['__reduce_ex__']", lambda: object.__dict__['__reduce_ex__'])
show("object.__reduce_ex__.__objclass__", lambda: object.__reduce_ex__.__objclass__)
`)
}

// TestDescrClassMethodDescriptor compares with CPython class method
// descriptors (classmethod_descriptor): calls, __get__ and their errors,
// attributes.
func TestDescrClassMethodDescriptor(t *testing.T) {
	checkDescrProgram(t, `cm = dict.__dict__['fromkeys']
show("cm", lambda: cm)
show("type(cm)", lambda: type(cm))
show("cm(dict, 'ab')", lambda: cm(dict, 'ab'))
show("cm(dict, 'ab', 0)", lambda: cm(dict, 'ab', 0))
show("cm(dict, 'ab', value=0)", lambda: cm(dict, 'ab', value=0))
show("cm()", lambda: cm())
show("cm(1, 'ab')", lambda: cm(1, 'ab'))
show("cm(int, 'ab')", lambda: cm(int, 'ab'))
class D(dict):
    pass
show("cm(D, 'a')", lambda: cm(D, 'a'))
show("type(cm(D, 'a'))", lambda: type(cm(D, 'a')))
show("D.fromkeys('a')", lambda: D.fromkeys('a'))
show("type(D.fromkeys('a'))", lambda: type(D.fromkeys('a')))
show("dict.fromkeys", lambda: dict.fromkeys)
show("D.fromkeys", lambda: D.fromkeys)
show("{}.fromkeys", lambda: {}.fromkeys)
show("dict.fromkeys.__self__", lambda: dict.fromkeys.__self__)
show("D.fromkeys.__self__", lambda: D.fromkeys.__self__)
show("cm.__get__(None, dict)", lambda: cm.__get__(None, dict))
show("cm.__get__(None, D)('b')", lambda: cm.__get__(None, D)('b'))
show("cm.__get__({})", lambda: cm.__get__({}))
show("cm.__get__({}).__self__", lambda: cm.__get__({}).__self__)
show("cm.__get__(D()).__self__", lambda: cm.__get__(D()).__self__)
show("cm.__get__(1)", lambda: cm.__get__(1))
show("cm.__get__(None, 1)", lambda: cm.__get__(None, 1))
show("cm.__get__(None, int)", lambda: cm.__get__(None, int))
show("cm.__get__(1, dict)", lambda: cm.__get__(1, dict))
show("cm.__name__", lambda: cm.__name__)
show("cm.__qualname__", lambda: cm.__qualname__)
show("cm.__objclass__", lambda: cm.__objclass__)
show("cm.__doc__", lambda: cm.__doc__)
show("cm.__text_signature__", lambda: cm.__text_signature__)
show("setattr(cm, '__name__', 'x')", lambda: setattr(cm, '__name__', 'x'))
show("cm.__call__", lambda: cm.__call__)
show("cm.__call__(dict, 'c')", lambda: cm.__call__(dict, 'c'))
show("'__reduce__' in type(cm).__dict__", lambda: '__reduce__' in type(cm).__dict__)
show("int.__dict__['from_bytes'](int, b'\\x01\\x00', 'little')", lambda: int.__dict__['from_bytes'](int, b'\x01\x00', 'little'))
show("int.from_bytes(b'\\x00\\x01', 'big')", lambda: int.from_bytes(b'\x00\x01', 'big'))
show("bool.from_bytes(b'\\x01', 'big')", lambda: bool.from_bytes(b'\x01', 'big'))
show("float.fromhex('0x1p1')", lambda: float.fromhex('0x1p1'))
show("type(float.__dict__['fromhex'])", lambda: type(float.__dict__['fromhex']))
show("int.__dict__['from_bytes'](bool, b'\\x01', 'big')", lambda: int.__dict__['from_bytes'](bool, b'\x01', 'big'))
show("int.__dict__['from_bytes'](str, b'\\x01', 'big')", lambda: int.__dict__['from_bytes'](str, b'\x01', 'big'))
`)
}

// TestDescrWrapper compares with CPython slot wrappers
// (wrapper_descriptor) and method-wrapper: calls, errors, attributes,
// equality, hash and __reduce__.
func TestDescrWrapper(t *testing.T) {
	checkDescrProgram(t, `show("int.__add__", lambda: int.__add__)
show("type(int.__add__)", lambda: type(int.__add__))
show("int.__add__(1, 2)", lambda: int.__add__(1, 2))
show("int.__add__(True, 2)", lambda: int.__add__(True, 2))
show("int.__add__(1, 'a')", lambda: int.__add__(1, 'a'))
show("int.__add__(1)", lambda: int.__add__(1))
show("int.__add__()", lambda: int.__add__())
show("int.__add__('a', 1)", lambda: int.__add__('a', 1))
show("int.__add__(1, 2, x=3)", lambda: int.__add__(1, 2, x=3))
show("int.__add__(1, x=3)", lambda: int.__add__(1, x=3))
show("(1).__add__", lambda: (1).__add__)
show("type((1).__add__)", lambda: type((1).__add__))
show("(1).__add__(2)", lambda: (1).__add__(2))
show("(1).__add__(x=2)", lambda: (1).__add__(x=2))
show("(1).__add__()", lambda: (1).__add__())
show("(1).__add__.__self__", lambda: (1).__add__.__self__)
show("(1).__add__.__name__", lambda: (1).__add__.__name__)
show("(1).__add__.__qualname__", lambda: (1).__add__.__qualname__)
show("(1).__add__.__objclass__", lambda: (1).__add__.__objclass__)
show("(1).__add__.__doc__", lambda: (1).__add__.__doc__)
show("(1).__add__.__text_signature__", lambda: (1).__add__.__text_signature__)
show("int.__add__.__name__", lambda: int.__add__.__name__)
show("int.__add__.__qualname__", lambda: int.__add__.__qualname__)
show("int.__add__.__objclass__", lambda: int.__add__.__objclass__)
show("int.__add__.__doc__", lambda: int.__add__.__doc__)
show("int.__add__.__text_signature__", lambda: int.__add__.__text_signature__)
show("int.__init__", lambda: int.__init__)
show("int.__init__.__qualname__", lambda: int.__init__.__qualname__)
show("type.__call__", lambda: type.__call__)
show("object.__init__.__text_signature__", lambda: object.__init__.__text_signature__)
show("(1).__add__ == (1).__add__", lambda: (1).__add__ == (1).__add__)
show("(1).__add__ != (1).__add__", lambda: (1).__add__ != (1).__add__)
show("(1).__add__ == (2).__add__", lambda: (1).__add__ == (2).__add__)
show("(1).__add__ != (2).__add__", lambda: (1).__add__ != (2).__add__)
show("(1).__add__ == (1).__sub__", lambda: (1).__add__ == (1).__sub__)
show("(1).__add__ == 1", lambda: (1).__add__ == 1)
show("(1).__add__ < (1).__add__", lambda: (1).__add__ < (1).__add__)
show("hash((1).__add__) == hash((1).__add__)", lambda: hash((1).__add__) == hash((1).__add__))
o = object()
show("hash(o.__str__) == hash(o.__str__)", lambda: hash(o.__str__) == hash(o.__str__))
show("o.__str__ == o.__str__", lambda: o.__str__ == o.__str__)
show("o.__str__ == object().__str__", lambda: o.__str__ == object().__str__)
show("{(1).__add__: 1}[(1).__add__]", lambda: {(1).__add__: 1}[(1).__add__])
show("(1).__add__.__reduce__()", lambda: (1).__add__.__reduce__())
show("int.__add__.__reduce__()", lambda: int.__add__.__reduce__())
show("int.__add__.__get__(1)", lambda: int.__add__.__get__(1))
show("int.__add__.__get__(1)(5)", lambda: int.__add__.__get__(1)(5))
show("int.__add__.__get__(None, int)", lambda: int.__add__.__get__(None, int))
show("int.__add__.__get__('a')", lambda: int.__add__.__get__('a'))
show("setattr((1).__add__, '__self__', 2)", lambda: setattr((1).__add__, '__self__', 2))
show("setattr((1).__add__, '__name__', 'x')", lambda: setattr((1).__add__, '__name__', 'x'))
show("setattr(int.__add__, '__objclass__', str)", lambda: setattr(int.__add__, '__objclass__', str))
d = {}
show("dict.__init__(d, a=1)", lambda: (dict.__init__(d, a=1), d))
show("d.__init__(b=2)", lambda: (d.__init__(b=2), d))
show("str.__len__('abc')", lambda: str.__len__('abc'))
show("'abc'.__len__()", lambda: 'abc'.__len__())
show("'abc'.__len__(1)", lambda: 'abc'.__len__(1))
show("list.__getitem__([5], 0)", lambda: list.__getitem__([5], 0))
show("[5].__getitem__", lambda: [5].__getitem__)
show("int.__add__.__call__(1, 2)", lambda: int.__add__.__call__(1, 2))
show("(1).__add__.__call__", lambda: (1).__add__.__call__)
show("(1).__add__.__call__(4)", lambda: (1).__add__.__call__(4))
class I(int):
    pass
show("int.__add__(I(3), 4)", lambda: int.__add__(I(3), 4))
show("I(3).__add__", lambda: I(3).__add__)
show("I.__add__", lambda: I.__add__)
show("I.__add__ is int.__add__", lambda: I.__add__ is int.__add__)
show("object.__eq__(o, o)", lambda: object.__eq__(o, o))
show("object.__eq__(o, 1)", lambda: object.__eq__(o, 1))
show("object.__ne__", lambda: object.__ne__)
show("object.__lt__(o, o)", lambda: object.__lt__(o, o))
`)
}

// TestDescrMember compares with CPython member descriptors
// (member_descriptor): __slots__ members (Py_T_OBJECT_EX), _Py_T_OBJECT,
// numeric and read-only members, their errors and attributes.
func TestDescrMember(t *testing.T) {
	checkDescrProgram(t, `class A:
    __slots__ = ('x', 'y')
a = A()
show("A.x", lambda: A.x)
show("type(A.x)", lambda: type(A.x))
show("A.__dict__['x'] is A.x", lambda: A.__dict__['x'] is A.x)
show("a.x", lambda: a.x)
show("del a.x", lambda: delattr(a, 'x'))
show("a.x = 1", lambda: setattr(a, 'x', 1))
show("a.x", lambda: a.x)
show("del a.x", lambda: delattr(a, 'x'))
show("a.x", lambda: a.x)
show("del a.x", lambda: delattr(a, 'x'))
show("A.x.__set__(a, 5)", lambda: A.x.__set__(a, 5))
show("A.x.__get__(a)", lambda: A.x.__get__(a))
show("A.x.__get__(a, A)", lambda: A.x.__get__(a, A))
show("A.x.__get__(None, A)", lambda: A.x.__get__(None, A))
show("A.x.__delete__(a)", lambda: A.x.__delete__(a))
show("A.x.__delete__(a)", lambda: A.x.__delete__(a))
show("A.x.__get__(a)", lambda: A.x.__get__(a))
show("A.x.__get__(1)", lambda: A.x.__get__(1))
show("A.x.__set__(1, 2)", lambda: A.x.__set__(1, 2))
show("A.x.__delete__(1)", lambda: A.x.__delete__(1))
show("A.x.__name__", lambda: A.x.__name__)
show("A.x.__qualname__", lambda: A.x.__qualname__)
show("A.x.__objclass__", lambda: A.x.__objclass__)
show("A.x.__doc__", lambda: A.x.__doc__)
show("A.x.__reduce__()", lambda: A.x.__reduce__())
show("A.x.__text_signature__", lambda: A.x.__text_signature__)
class B(A):
    pass
b = B()
b.x = 3
show("A.x.__get__(b)", lambda: A.x.__get__(b))
show("b.y", lambda: b.y)
def make():
    class L:
        __slots__ = ('z',)
    return L
L = make()
show("L.z", lambda: L.z)
show("L.z.__qualname__", lambda: L.z.__qualname__)
show("L().z", lambda: L().z)
show("del L().z", lambda: delattr(L(), 'z'))
p = property()
show("property.fget", lambda: property.fget)
show("type(property.fget)", lambda: type(property.fget))
show("p.fget", lambda: p.fget)
show("setattr(p, 'fget', 1)", lambda: setattr(p, 'fget', 1))
show("delattr(p, 'fget')", lambda: delattr(p, 'fget'))
show("property.fget.__set__(p, 1)", lambda: property.fget.__set__(p, 1))
show("property.fget.__doc__", lambda: property.fget.__doc__)
e = UnicodeEncodeError('ascii', 'x', 0, 1, 'r')
show("e.start", lambda: e.start)
show("del e.start", lambda: delattr(e, 'start'))
show("e.start = 'a'", lambda: setattr(e, 'start', 'a'))
show("e.start = 1; e.start", lambda: (setattr(e, 'start', 1), e.start))
show("type(UnicodeEncodeError.start)", lambda: type(UnicodeEncodeError.start))
show("UnicodeEncodeError.start", lambda: UnicodeEncodeError.start)
show("UnicodeEncodeError.start.__doc__", lambda: UnicodeEncodeError.start.__doc__)
be = BaseException()
show("be.__suppress_context__", lambda: be.__suppress_context__)
show("del be.__suppress_context__", lambda: delattr(be, '__suppress_context__'))
show("be.__suppress_context__ = 1", lambda: setattr(be, '__suppress_context__', 1))
show("be.__suppress_context__ = True", lambda: (setattr(be, '__suppress_context__', True), be.__suppress_context__))
si = StopIteration(7)
show("si.value", lambda: si.value)
show("del si.value", lambda: delattr(si, 'value'))
show("si.value", lambda: si.value)
show("del si.value", lambda: delattr(si, 'value'))
show("si.value = 8", lambda: (setattr(si, 'value', 8), si.value))
show("StopIteration.value", lambda: StopIteration.value)
show("StopIteration.value.__doc__", lambda: StopIteration.value.__doc__)
s = slice(1, 2, 3)
show("s.start", lambda: s.start)
show("s.start = 5", lambda: setattr(s, 'start', 5))
show("del s.start", lambda: delattr(s, 'start'))
show("slice.start", lambda: slice.start)
c = complex(1, 2)
show("c.real", lambda: c.real)
show("c.real = 1", lambda: setattr(c, 'real', 1))
show("complex.real", lambda: complex.real)
show("complex.real.__doc__", lambda: complex.real.__doc__)
show("(1).__add__.__self__", lambda: (1).__add__.__self__)
show("type(type((1).__add__).__dict__['__self__'])", lambda: type(type((1).__add__).__dict__['__self__']))
show("type.__dict__['__basicsize__']", lambda: type.__dict__['__basicsize__'])
show("type.__dict__['__basicsize__'].__get__(int)", lambda: type.__dict__['__basicsize__'].__get__(int))
show("setattr(int, '__basicsize__', 1)", lambda: setattr(int, '__basicsize__', 1))
show("type.__dict__['__basicsize__'].__set__(A, 1)", lambda: type.__dict__['__basicsize__'].__set__(A, 1))
`)
}

// TestDescrGetSet compares with CPython getset descriptors
// (getset_descriptor): get, set, delete, their errors and attributes.
func TestDescrGetSet(t *testing.T) {
	checkDescrProgram(t, `show("int.real", lambda: int.real)
show("type(int.real)", lambda: type(int.real))
show("(5).real", lambda: (5).real)
show("int.real.__get__(5)", lambda: int.real.__get__(5))
show("int.real.__get__(None, int)", lambda: int.real.__get__(None, int))
show("int.real.__get__('a')", lambda: int.real.__get__('a'))
show("int.real.__set__(5, 1)", lambda: int.real.__set__(5, 1))
show("int.real.__set__('a', 1)", lambda: int.real.__set__('a', 1))
show("int.real.__delete__(5)", lambda: int.real.__delete__(5))
show("setattr(5, 'real', 1)", lambda: setattr(5, 'real', 1))
show("delattr(5, 'real')", lambda: delattr(5, 'real'))
show("int.real.__name__", lambda: int.real.__name__)
show("int.real.__qualname__", lambda: int.real.__qualname__)
show("int.real.__objclass__", lambda: int.real.__objclass__)
show("int.real.__doc__", lambda: int.real.__doc__)
show("int.real.__text_signature__", lambda: int.real.__text_signature__)
show("'__reduce__' in type(int.real).__dict__", lambda: '__reduce__' in type(int.real).__dict__)
show("setattr(int.real, '__name__', 'x')", lambda: setattr(int.real, '__name__', 'x'))
show("setattr(int.real, '__doc__', 'x')", lambda: setattr(int.real, '__doc__', 'x'))
show("type.__dict__['__dict__']", lambda: type.__dict__['__dict__'])
show("type.__dict__['__name__'].__get__(int)", lambda: type.__dict__['__name__'].__get__(int))
show("type.__dict__['__name__'].__get__(1)", lambda: type.__dict__['__name__'].__get__(1))
def f():
    "f doc"
show("type(f).__dict__['__name__']", lambda: type(f).__dict__['__name__'])
show("f.__name__ = 'g'", lambda: (setattr(f, '__name__', 'g'), f.__name__))
show("type(f).__dict__['__name__'].__set__(f, 'h')", lambda: (type(f).__dict__['__name__'].__set__(f, 'h'), f.__name__))
show("type(f).__dict__['__name__'].__set__(f, 1)", lambda: type(f).__dict__['__name__'].__set__(f, 1))
show("type(f).__dict__['__name__'].__set__(1, 'x')", lambda: type(f).__dict__['__name__'].__set__(1, 'x'))
show("type(f).__dict__['__doc__']", lambda: type(f).__dict__['__doc__'])
show("del f.__doc__; f.__doc__", lambda: (delattr(f, '__doc__'), f.__doc__))
class A:
    pass
a = A()
show("A.__dict__['__dict__']", lambda: A.__dict__['__dict__'])
show("A.__dict__['__dict__'].__get__(a)", lambda: A.__dict__['__dict__'].__get__(a))
show("A.__dict__['__dict__'].__objclass__", lambda: A.__dict__['__dict__'].__objclass__)
show("A.__dict__['__dict__'].__qualname__", lambda: A.__dict__['__dict__'].__qualname__)
show("A.__dict__['__dict__'].__doc__", lambda: A.__dict__['__dict__'].__doc__)
show("A.__dict__['__weakref__']", lambda: A.__dict__['__weakref__'])
show("A.__dict__['__weakref__'].__doc__", lambda: A.__dict__['__weakref__'].__doc__)
show("A.__dict__['__dict__'].__get__(1)", lambda: A.__dict__['__dict__'].__get__(1))
`)
}

// TestDescrProperty compares with CPython property: get, set and delete,
// their errors, getter, setter, deleter, __set_name__, __name__,
// __isabstractmethod__, __doc__ of subclasses and the arguments of
// property().
func TestDescrProperty(t *testing.T) {
	checkDescrProgram(t, `class C:
    def __init__(self):
        self._x = 1
    def getx(self):
        "getx doc"
        return self._x
    def setx(self, v):
        self._x = v
    def delx(self):
        del self._x
    x = property(getx, setx, delx)
    y = property(getx, doc="y doc")
    z = property()
    w = property(None, setx)
c = C()
show("C.x", lambda: C.x)
show("type(C.x)", lambda: type(C.x))
show("c.x", lambda: c.x)
show("c.x = 2", lambda: (setattr(c, 'x', 2), c.x))
show("del c.x", lambda: delattr(c, 'x'))
show("c._x", lambda: c._x)
show("c.x", lambda: c.x)
c._x = 1
show("C.x.__doc__", lambda: C.x.__doc__)
show("C.y.__doc__", lambda: C.y.__doc__)
show("C.z.__doc__", lambda: C.z.__doc__)
show("C.w.__doc__", lambda: C.w.__doc__)
show("c.z", lambda: c.z)
show("c.z = 1", lambda: setattr(c, 'z', 1))
show("del c.z", lambda: delattr(c, 'z'))
show("c.y = 1", lambda: setattr(c, 'y', 1))
show("del c.y", lambda: delattr(c, 'y'))
show("c.w", lambda: c.w)
show("c.w = 5", lambda: (setattr(c, 'w', 5), c._x))
show("C.x.fget", lambda: C.x.fget)
show("C.x.fset", lambda: C.x.fset)
show("C.x.fdel", lambda: C.x.fdel)
show("C.z.fget", lambda: C.z.fget)
show("C.x.__name__", lambda: C.x.__name__)
show("C.z.__name__", lambda: C.z.__name__)
show("C.x.__isabstractmethod__", lambda: C.x.__isabstractmethod__)
show("property(C.getx).__name__", lambda: property(C.getx).__name__)
show("property().__name__", lambda: property().__name__)
show("property(1).__name__", lambda: property(1).__name__)
p = property()
show("p.__get__(1)", lambda: p.__get__(1))
show("p.__set__(1, 2)", lambda: p.__set__(1, 2))
show("p.__delete__(1)", lambda: p.__delete__(1))
show("p.__get__(None, int)", lambda: p.__get__(None, int))
show("p.__set_name__(C, 'n')", lambda: p.__set_name__(C, 'n'))
show("p.__name__", lambda: p.__name__)
show("p.__get__(1)", lambda: p.__get__(1))
show("p.__set__(1, 2)", lambda: p.__set__(1, 2))
show("p.__delete__(1)", lambda: p.__delete__(1))
show("p.__set_name__(C)", lambda: p.__set_name__(C))
show("p.__set_name__(C, 'a', 'b')", lambda: p.__set_name__(C, 'a', 'b'))
show("p.__set_name__()", lambda: p.__set_name__())
show("p.__set_name__(C, name='a')", lambda: p.__set_name__(C, name='a'))
show("p.__name__ = 'q'", lambda: (setattr(p, '__name__', 'q'), p.__name__))
show("p.__name__ = 1", lambda: (setattr(p, '__name__', 1), p.__name__))
show("del p.__name__", lambda: delattr(p, '__name__'))
show("p.__name__", lambda: p.__name__)
show("property(1, 2, 3, 4, 5)", lambda: property(1, 2, 3, 4, 5))
show("property(fget=1, x=2)", lambda: property(fget=1, x=2))
show("property(1, fget=2)", lambda: property(1, fget=2))
show("property(doc='d').__doc__", lambda: property(doc='d').__doc__)
show("property(fdel=len).fdel", lambda: property(fdel=len).fdel)
show("property(None, None, None, None).fget", lambda: property(None, None, None, None).fget)
show("property(1).__get__(2)", lambda: property(1).__get__(2))
show("property(lambda s: 1 / 0).__get__(2)", lambda: property(lambda s: 1 / 0).__get__(2))
show("property(str.upper).__get__('a')", lambda: property(str.upper).__get__('a'))
show("property(str.upper).__doc__", lambda: property(str.upper).__doc__)
show("property(str.upper).__name__", lambda: property(str.upper).__name__)
show("property(None, list.append).__set__(l, 1)", lambda: (lambda l: (property(None, list.append).__set__(l, 1), l))([]))
show("property(None, None, list.clear).__delete__(l)", lambda: (lambda l: (property(None, None, list.clear).__delete__(l), l))([1]))
pp = property()
show("pp.__init__(C.getx)", lambda: (pp.__init__(C.getx), pp.fget, pp.__doc__))
show("pp.__init__()", lambda: (pp.__init__(), pp.fget, pp.__doc__))
p1 = property(C.getx)
p2 = p1.setter(C.setx)
show("p2", lambda: p2)
show("p2 is p1", lambda: p2 is p1)
show("p2.fget is C.getx", lambda: p2.fget is C.getx)
show("p2.fset is C.setx", lambda: p2.fset is C.setx)
show("p2.fdel", lambda: p2.fdel)
show("p2.__doc__", lambda: p2.__doc__)
p3 = p2.getter(lambda self: 5)
show("p3.__doc__", lambda: p3.__doc__)
show("p3.fset is C.setx", lambda: p3.fset is C.setx)
p4 = property(C.getx, doc='explicit')
show("p4.getter(C.setx).__doc__", lambda: p4.getter(C.setx).__doc__)
show("p1.deleter(C.delx).fdel", lambda: p1.deleter(C.delx).fdel)
show("p1.getter(None).fget", lambda: p1.getter(None).fget)
show("p1.getter()", lambda: p1.getter())
show("p1.getter(1, 2)", lambda: p1.getter(1, 2))
p5 = property(C.getx)
p5.__set_name__(None, 'n1')
show("p5.setter(C.setx).__name__", lambda: p5.setter(C.setx).__name__)
class D:
    q = property(C.getx)
    qq = q.setter(C.setx)
show("D.q.__name__", lambda: D.q.__name__)
show("D.qq.__name__", lambda: D.qq.__name__)
show("D().qq", lambda: D().qq)
class Abs:
    def f(self):
        pass
    f.__isabstractmethod__ = True
    def g(self):
        pass
show("property(Abs.f).__isabstractmethod__", lambda: property(Abs.f).__isabstractmethod__)
show("property(None, Abs.f).__isabstractmethod__", lambda: property(None, Abs.f).__isabstractmethod__)
show("property(None, None, Abs.f).__isabstractmethod__", lambda: property(None, None, Abs.f).__isabstractmethod__)
show("property(Abs.g, Abs.g, Abs.g).__isabstractmethod__", lambda: property(Abs.g, Abs.g, Abs.g).__isabstractmethod__)
class Bad:
    @property
    def __isabstractmethod__(self):
        raise ValueError("bad")
show("property(Bad()).__isabstractmethod__", lambda: property(Bad()).__isabstractmethod__)
class P(property):
    "P doc"
show("P(C.getx).__doc__", lambda: P(C.getx).__doc__)
show("P(C.getx, doc='d').__doc__", lambda: P(C.getx, doc='d').__doc__)
show("P().__doc__", lambda: P().__doc__)
show("vars(P(C.getx))", lambda: vars(P(C.getx)))
show("vars(P())", lambda: vars(P()))
show("P.__doc__", lambda: P.__doc__)
pp2 = P(C.getx)
show("pp2.setter(C.setx)", lambda: type(pp2.setter(C.setx)))
show("pp2.setter(C.setx).__doc__", lambda: pp2.setter(C.setx).__doc__)
pp3 = P(C.getx, doc='kept')
show("pp3.setter(C.setx).__doc__", lambda: pp3.setter(C.setx).__doc__)
pp4 = P(C.getx)
pp4.__set_name__(None, 'nm')
show("pp4.getter(C.setx).__name__", lambda: pp4.getter(C.setx).__name__)
class S(property):
    __slots__ = ()
show("S(C.getx)", lambda: S(C.getx))
show("S(None, None, None, 'z').__doc__", lambda: S(None, None, None, 'z').__doc__)
show("S().fget", lambda: S().fget)
show("S(str.upper)", lambda: S(str.upper))
class Q(property):
    def __new__(cls, *args):
        if args and args[0] == 'make':
            return property.__new__(cls)
        return 42
q = Q('make')
show("q.fget", lambda: q.fget)
show("q.getter(C.getx)", lambda: q.getter(C.getx))
class R(property):
    def __init__(self, *args):
        property.__init__(self, *args)
        self.extra = len(args)
r = R(C.getx)
show("r.extra", lambda: r.extra)
show("r.setter(C.setx).extra", lambda: r.setter(C.setx).extra)
show("r.setter(C.setx).__doc__", lambda: r.setter(C.setx).__doc__)
class W:
    @property
    def v(self):
        "v doc"
        return 'v'
    @v.setter
    def v(self, value):
        print('set', value)
    @v.deleter
    def v(self):
        print('deleted')
w = W()
show("w.v", lambda: w.v)
show("w.v = 3", lambda: setattr(w, 'v', 3))
show("del w.v", lambda: delattr(w, 'v'))
show("W.v.__doc__", lambda: W.v.__doc__)
show("W.v.__name__", lambda: W.v.__name__)
show("property.getter.__doc__", lambda: property.getter.__doc__)
show("property.setter.__doc__", lambda: property.setter.__doc__)
show("property.deleter.__doc__", lambda: property.deleter.__doc__)
show("property.__set_name__.__doc__", lambda: property.__set_name__.__doc__)
show("property.__set_name__.__text_signature__", lambda: property.__set_name__.__text_signature__)
show("property.__dict__['fget']", lambda: property.__dict__['fget'])
show("property.__dict__['__doc__']", lambda: property.__dict__['__doc__'])
show("property.__dict__['__name__']", lambda: property.__dict__['__name__'])
show("property.__dict__['__isabstractmethod__']", lambda: property.__dict__['__isabstractmethod__'])
show("property.__text_signature__", lambda: property.__text_signature__)
show("property.__doc__[:40]", lambda: property.__doc__[:40])
show("property.__init__", lambda: property.__init__)
show("property.__new__", lambda: property.__new__)
show("property.__get__", lambda: property.__get__)
show("property.__set__", lambda: property.__set__)
show("property.__delete__", lambda: property.__delete__)
show("property.__get__(property(len), [1, 2])", lambda: property.__get__(property(len), [1, 2]))
`)
}

// TestDescrMappingProxy compares with CPython mappingproxy: construction
// and its errors, the mapping, number and sequence operations, methods,
// comparisons, hash and str.
func TestDescrMappingProxy(t *testing.T) {
	checkDescrProgram(t, `MP = type(type.__dict__)
show("MP", lambda: MP)
d = {'a': 1, 'b': 2}
mp = MP(d)
show("mp", lambda: mp)
show("str(mp)", lambda: str(mp))
show("len(mp)", lambda: len(mp))
show("mp['a']", lambda: mp['a'])
show("mp['z']", lambda: mp['z'])
show("mp[[]]", lambda: mp[[]])
show("'a' in mp", lambda: 'a' in mp)
show("'z' in mp", lambda: 'z' in mp)
show("[] in mp", lambda: [] in mp)
show("list(mp)", lambda: list(mp))
show("iter(mp)", lambda: iter(mp))
show("mp.get('a')", lambda: mp.get('a'))
show("mp.get('z')", lambda: mp.get('z'))
show("mp.get('z', 0)", lambda: mp.get('z', 0))
show("mp.get()", lambda: mp.get())
show("mp.get(1, 2, 3)", lambda: mp.get(1, 2, 3))
show("mp.get(key='a')", lambda: mp.get(key='a'))
show("mp.keys()", lambda: mp.keys())
show("mp.values()", lambda: mp.values())
show("mp.items()", lambda: mp.items())
show("mp.copy()", lambda: mp.copy())
show("mp.copy() is d", lambda: mp.copy() is d)
show("mp.__reversed__()", lambda: mp.__reversed__())
show("list(reversed(mp))", lambda: list(reversed(mp)))
show("mp.keys(1)", lambda: mp.keys(1))
show("mp | {'c': 3}", lambda: mp | {'c': 3})
show("{'c': 3} | mp", lambda: {'c': 3} | mp)
show("mp | mp", lambda: mp | mp)
show("mp | 1", lambda: mp | 1)
show("1 | mp", lambda: 1 | mp)
show("type(mp | mp)", lambda: type(mp | mp))
def ior():
    m = mp
    m |= {}
    return m
show("mp |= {}", ior)
show("mp.__or__({'e': 5})", lambda: mp.__or__({'e': 5}))
show("mp.__ror__({'e': 5})", lambda: mp.__ror__({'e': 5}))
show("mp.__ior__({})", lambda: mp.__ior__({}))
show("mp == d", lambda: mp == d)
show("d == mp", lambda: d == mp)
show("mp == {'a': 1}", lambda: mp == {'a': 1})
show("mp != d", lambda: mp != d)
show("mp == mp", lambda: mp == mp)
show("mp == MP(dict(d))", lambda: mp == MP(dict(d)))
show("hash(mp)", lambda: hash(mp))
show("mp['a'] = 3", lambda: mp.__setitem__('a', 3))
def setitem():
    mp['a'] = 3
def delitem():
    del mp['a']
show("mp['a'] = 3 (statement)", setitem)
show("del mp['a']", delitem)
show("mp.x = 1", lambda: setattr(mp, 'x', 1))
show("d['c'] = 3; mp", lambda: (d.__setitem__('c', 3), mp))
show("MP()", lambda: MP())
show("MP(1)", lambda: MP(1))
show("MP([])", lambda: MP([]))
show("MP(())", lambda: MP(()))
show("MP('abc')", lambda: MP('abc'))
show("MP(mapping=d)", lambda: MP(mapping=d))
show("MP(d, d)", lambda: MP(d, d))
show("MP(x=1)", lambda: MP(x=1))
show("MP(d, mapping=d)", lambda: MP(d, mapping=d))
show("MP(mp)", lambda: MP(mp))
show("MP(type.__dict__) == type.__dict__", lambda: MP(type.__dict__) == type.__dict__)
show("MP[str, int]", lambda: MP[str, int])
show("MP.__class_getitem__", lambda: MP.__class_getitem__)
show("MP.__doc__", lambda: MP.__doc__)
show("MP.__text_signature__", lambda: MP.__text_signature__)
show("MP.get", lambda: MP.get)
show("MP.get.__doc__", lambda: MP.get.__doc__)
show("MP.get.__text_signature__", lambda: MP.get.__text_signature__)
show("MP.keys.__doc__", lambda: MP.keys.__doc__)
show("MP.values.__doc__", lambda: MP.values.__doc__)
show("MP.items.__doc__", lambda: MP.items.__doc__)
show("MP.copy.__doc__", lambda: MP.copy.__doc__)
show("MP.__reversed__.__doc__", lambda: MP.__reversed__.__doc__)
show("MP.__class_getitem__.__doc__", lambda: MP.__class_getitem__.__doc__)
show("MP.__or__", lambda: MP.__or__)
show("MP.__contains__", lambda: MP.__contains__)
show("MP.__len__", lambda: MP.__len__)
show("MP.__getitem__", lambda: MP.__getitem__)
show("MP.__iter__", lambda: MP.__iter__)
show("MP.__hash__", lambda: MP.__hash__)
show("MP.__str__", lambda: MP.__str__)
show("MP.__eq__", lambda: MP.__eq__)
show("MP.__new__", lambda: MP.__new__)
show("int.__dict__['real']", lambda: int.__dict__['real'])
show("type(int.__dict__)", lambda: type(int.__dict__))
show("int.__dict__ == int.__dict__", lambda: int.__dict__ == int.__dict__)
show("int.__dict__ is int.__dict__", lambda: int.__dict__ is int.__dict__)
show("int.__dict__.get('real')", lambda: int.__dict__.get('real'))
show("int.__dict__['nope']", lambda: int.__dict__['nope'])
show("'real' in int.__dict__", lambda: 'real' in int.__dict__)
class M:
    def __getitem__(self, k):
        return k * 2
    def __len__(self):
        return 3
    def __iter__(self):
        return iter('abc')
    def keys(self):
        return ['k']
    def get(self, k, d=None):
        return ('get', k, d)
    def copy(self):
        return 'copied'
    def items(self):
        return 'items'
    def values(self):
        return 'values'
    def __reversed__(self):
        return 'rev'
    def __contains__(self, k):
        return k == 'yes'
    def __hash__(self):
        return 42
    def __str__(self):
        return 'M!'
    def __repr__(self):
        return 'M()'
    def __eq__(self, other):
        return ('eq', other)
    def __or__(self, other):
        return ('or', other)
    def __ror__(self, other):
        return ('ror', other)
mm = MP(M())
show("mm", lambda: mm)
show("str(mm)", lambda: str(mm))
show("mm['x']", lambda: mm['x'])
show("len(mm)", lambda: len(mm))
show("mm.get(1)", lambda: mm.get(1))
show("mm.get(1, 2)", lambda: mm.get(1, 2))
show("mm.keys()", lambda: mm.keys())
show("mm.values()", lambda: mm.values())
show("mm.items()", lambda: mm.items())
show("mm.copy()", lambda: mm.copy())
show("mm.__reversed__()", lambda: mm.__reversed__())
show("'yes' in mm", lambda: 'yes' in mm)
show("'no' in mm", lambda: 'no' in mm)
show("list(mm)", lambda: list(mm))
show("hash(mm)", lambda: hash(mm))
show("mm == 5", lambda: mm == 5)
show("mm | 5", lambda: mm | 5)
show("5 | mm", lambda: 5 | mm)
class N:
    def __getitem__(self, k):
        if k == 3:
            raise IndexError(k)
        return k
nn = MP(N())
show("'q' in nn", lambda: 'q' in nn)
show("2 in nn", lambda: 2 in nn)
show("len(nn)", lambda: len(nn))
show("nn.keys()", lambda: nn.keys())
show("nn.get(1)", lambda: nn.get(1))
class LL(list):
    def keys(self):
        return []
show("MP(LL())", lambda: MP(LL()))
class DD(dict):
    pass
show("MP(DD(a=1))", lambda: MP(DD(a=1)))
show("'a' in MP(DD(a=1))", lambda: 'a' in MP(DD(a=1)))
show("class X(MP)", lambda: type('X', (MP,), {}))
show("MP.__new__(MP, d)", lambda: MP.__new__(MP, d))
show("MP.__new__(int, d)", lambda: MP.__new__(int, d))
`)
}

// TestDescrTypes compares with CPython the descriptor types themselves:
// names, sizes, flags, bases, docs, dicts and instantiation.
func TestDescrTypes(t *testing.T) {
	checkDescrProgram(t, `ts = [type(str.upper), type(dict.__dict__['fromkeys']), type(property.fget),
      type(int.real), type(int.__add__), type((1).__add__),
      type(int.__dict__), property]
for t in ts:
    print(t.__name__, t.__qualname__, t.__module__, t.__basicsize__,
          t.__itemsize__, hex(t.__flags__), t.__base__, t.__mro__)
    show("  __doc__", lambda: t.__doc__)
    show("  __text_signature__", lambda: t.__text_signature__)
    show("  __dict__", lambda: list(t.__dict__))
    show("  __dictoffset__", lambda: t.__dictoffset__)
    show("  __weakrefoffset__", lambda: t.__weakrefoffset__)
    show("  instance", lambda: t())
    show("  subclass", lambda: type('X', (t,), {}))
    show("  __init__", lambda: t.__init__)
    show("  __call__", lambda: t.__call__)
    show("  __get__", lambda: t.__get__)
    show("  __set__", lambda: t.__set__)
    show("  __hash__", lambda: t.__hash__)
    show("  __reduce__", lambda: t.__reduce__)
    show("  setattr", lambda: setattr(t, 'x', 1))
show("isinstance(str.upper, type(list.append))", lambda: isinstance(str.upper, type(list.append)))
show("type(str.upper).__call__(str.upper, 'a')", lambda: type(str.upper).__call__(str.upper, 'a'))
show("type(str.upper).__get__(str.upper, 'a')", lambda: type(str.upper).__get__(str.upper, 'a'))
show("type(str.upper).__get__(str.upper, None, str)", lambda: type(str.upper).__get__(str.upper, None, str))
show("type(property.fget).__set__(property.fget, property(), 1)", lambda: type(property.fget).__set__(property.fget, property(), 1))
show("type(int.real).__get__(int.real, 3)", lambda: type(int.real).__get__(int.real, 3))
show("type(int.real).__delete__(int.real, 3)", lambda: type(int.real).__delete__(int.real, 3))
show("type(int.__add__).__call__(int.__add__, 1, 2)", lambda: type(int.__add__).__call__(int.__add__, 1, 2))
show("type((1).__add__).__call__((1).__add__, 2)", lambda: type((1).__add__).__call__((1).__add__, 2))
show("type((1).__add__).__eq__((1).__add__, (1).__add__)", lambda: type((1).__add__).__eq__((1).__add__, (1).__add__))
show("type((1).__add__).__lt__((1).__add__, (1).__add__)", lambda: type((1).__add__).__lt__((1).__add__, (1).__add__))
show("type((1).__add__).__hash__((1).__add__) == hash((1).__add__)", lambda: type((1).__add__).__hash__((1).__add__) == hash((1).__add__))
show("property.__init__(property(), 1, 2, 3, 4, 5)", lambda: property.__init__(property(), 1, 2, 3, 4, 5))
show("property.__init__(1)", lambda: property.__init__(1))
`)
}

// The tests below call the descriptors of descrTestType, a type defined
// here with a method of each calling convention (and members and getsets
// that no builtin type has), through the C API. CPython has no such type
// that Python code can reach, so their expected results are written out:
// they follow from descrobject.c and structmember.c (the messages are
// those the programs above compare with CPython for the builtin types).

// descrTestObject is an instance of descrTestType (T) or of its subtype
// descrTestSubType (U).
type descrTestObject struct {
	Object
	v Value
}

func descrTestSelf(self Value) string { return Py_TYPE(self).TpName }

func descrTestNoargs(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "noargs %s", descrTestSelf(self))
}

func descrTestO(ts *ThreadState, self, arg Value) Value {
	return PyUnicode_FromFormat(ts, "o %s %R", descrTestSelf(self), arg)
}

func descrTestVarargs(ts *ThreadState, self Value, args *TupleObject) Value {
	return PyUnicode_FromFormat(ts, "varargs %s %R", descrTestSelf(self), args.value())
}

func descrTestVarargsKw(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kw := Py_None
	if kwargs != nil {
		kw = kwargs.value()
	}
	return PyUnicode_FromFormat(ts, "varargskw %s %R %R", descrTestSelf(self), args.value(), kw)
}

func descrTestFastcall(ts *ThreadState, self Value, args []Value) Value {
	return PyUnicode_FromFormat(ts, "fastcall %s %R", descrTestSelf(self), _PyTuple_FromArray(args).value())
}

func descrTestKwnames(kwnames *TupleObject) Value {
	if kwnames == nil {
		return Py_None
	}
	return kwnames.value()
}

func descrTestFastcallKw(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromFormat(ts, "fastcallkw %s %R %R", descrTestSelf(self),
		_PyTuple_FromArray(args).value(), descrTestKwnames(kwnames))
}

func descrTestMethod(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromFormat(ts, "method %s cls=%s %R %R", descrTestSelf(self), cls.TpName,
		_PyTuple_FromArray(args).value(), descrTestKwnames(kwnames))
}

func descrTestClassO(ts *ThreadState, self, arg Value) Value {
	return PyUnicode_FromFormat(ts, "classo %s %R", asType(self).TpName, arg)
}

func descrTestClassMethod(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromFormat(ts, "classmethod %s cls=%s %R %R", asType(self).TpName, cls.TpName,
		_PyTuple_FromArray(args).value(), descrTestKwnames(kwnames))
}

var (
	descrTestType    TypeObject
	descrTestSubType TypeObject
)

func init() {
	descrTestType = TypeObject{
		TpName:      "T",
		TpBasicsize: 24,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpMethods: []PyMethodDef{
			{MlName: "noargs", MlMeth: methNoargs(descrTestNoargs), MlFlags: METH_NOARGS},
			{MlName: "o", MlMeth: methO(descrTestO), MlFlags: METH_O},
			{MlName: "varargs", MlMeth: methVarargs(descrTestVarargs), MlFlags: METH_VARARGS},
			{MlName: "varargskw", MlMeth: methVarargsKw(descrTestVarargsKw), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "fastcall", MlMeth: methFastcall(descrTestFastcall), MlFlags: METH_FASTCALL},
			{MlName: "fastcallkw", MlMeth: methFastcallKw(descrTestFastcallKw), MlFlags: METH_FASTCALL | METH_KEYWORDS},
			{MlName: "method", MlMeth: methMethod(descrTestMethod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS},
			{MlName: "classo", MlMeth: methO(descrTestClassO), MlFlags: METH_O | METH_CLASS},
			{MlName: "classmethod", MlMeth: methMethod(descrTestClassMethod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS},
		},
		TpMembers: []PyMemberDef{
			objectMember[descrTestObject]("v", func(o *descrTestObject) *Value { return &o.v }, "v doc"),
			// A member read under Py_AUDIT_READ.
			{Name: "audited", Get: func(ts *ThreadState, obj Value) Value { return MakeInt(7) }, Flags: Py_READONLY | Py_AUDIT_READ, ReadOnly: true},
			// A member of a type PyMember_GetOne and PyMember_SetOne do
			// not know (C's default cases).
			{Name: "untyped"},
		},
		TpGetset: []PyGetSetDef{
			{Name: "writeonly", Set: func(ts *ThreadState, obj, value Value, closure any) int {
				cast[descrTestObject](obj.O).v = value
				return 0
			}, Doc: "writeonly doc"},
			{Name: "readonly", Get: func(ts *ThreadState, obj Value, closure any) Value {
				return PyUnicode_FromFormat(ts, "readonly %s", closure.(string))
			}, Closure: "closure"},
		},
		layout: layoutOf[descrTestObject](0),
	}
	descrTestSubType = TypeObject{
		TpName:      "U",
		TpBasicsize: 24,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpBase:      &descrTestType,
		layout:      layoutOf[descrTestObject](0),
	}
}

// descrTest holds a thread state with T and U ready.
type descrTest struct {
	t  *testing.T
	ts *ThreadState
}

func newDescrTest(t *testing.T) *descrTest {
	t.Helper()
	ts := newTestThreadState(t)
	for _, typ := range []*TypeObject{&descrTestType, &descrTestSubType} {
		if typ.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, typ) < 0 {
			t.Fatalf("PyType_Ready(%s): %s", typ.TpName, formatExceptionForPanic(ts))
		}
	}
	return &descrTest{t: t, ts: ts}
}

// outcome returns repr(v), or the type and message of the exception
// raised when v is NULL.
func (d *descrTest) outcome(v Value) string {
	d.t.Helper()
	ts := d.ts
	if !v.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			d.t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
		}
		r := PyObject_Repr(ts, v)
		if r.IsNULL() {
			d.t.Fatalf("repr: %s", formatExceptionForPanic(ts))
		}
		return asStr(r).goString()
	}
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		d.t.Fatal("NULL without an exception")
	}
	msg := PyObject_Str(ts, exc)
	if msg.IsNULL() {
		d.t.Fatalf("str() of the exception: %s", formatExceptionForPanic(ts))
	}
	return Py_TYPE(exc).TpName + ": " + asStr(msg).goString()
}

// status returns "ok" for 0, or the exception raised for -1.
func (d *descrTest) status(rc int) string {
	d.t.Helper()
	if rc == 0 {
		if PyErr_Occurred(d.ts) != nil {
			d.t.Fatalf("0 with an exception set: %s", formatExceptionForPanic(d.ts))
		}
		return "ok"
	}
	return d.outcome(NULL)
}

func (d *descrTest) attr(o Value, name string) Value {
	return PyObject_GetAttr(d.ts, o, PyUnicode_FromString(name))
}

// call calls f with the positional arguments args and the keyword
// arguments kw (name, value, name, value, ...).
func (d *descrTest) call(f Value, args []Value, kw ...any) Value {
	if f.IsNULL() {
		return NULL
	}
	all := append([]Value(nil), args...)
	var kwnames *TupleObject
	if len(kw) > 0 {
		var names []Value
		for i := 0; i < len(kw); i += 2 {
			names = append(names, PyUnicode_FromString(kw[i].(string)))
			all = append(all, kw[i+1].(Value))
		}
		kwnames = _PyTuple_FromArray(names)
	}
	return PyObject_Vectorcall(d.ts, f, all, kwnames)
}

func (d *descrTest) check(label, got, want string) {
	d.t.Helper()
	if got != want {
		d.t.Errorf("%s:\n got: %s\nwant: %s", label, got, want)
	}
}

// TestDescrCallingConventions calls method descriptors of each calling
// convention, unbound and bound, with the arguments each takes and with
// the ones each refuses; METH_METHOD gets the class that defines the
// method (T) also when self is an instance of U.
func TestDescrCallingConventions(t *testing.T) {
	d := newDescrTest(t)
	ts := d.ts
	T := typeValue(&descrTestType)
	obj := valueOf(&descrTestObject{Object: Object{ObType: &descrTestType}})
	sub := valueOf(&descrTestObject{Object: Object{ObType: &descrTestSubType}})
	one, two := MakeInt(1), MakeInt(2)
	x := PyUnicode_FromString("classo")
	for _, c := range []struct {
		label string
		got   func() Value
		want  string
	}{
		{"T.noargs", func() Value { return d.attr(T, "noargs") }, "<method 'noargs' of 'T' objects>"},
		{"T.noargs(t)", func() Value { return d.call(d.attr(T, "noargs"), []Value{obj}) }, "'noargs T'"},
		{"T.noargs(u)", func() Value { return d.call(d.attr(T, "noargs"), []Value{sub}) }, "'noargs U'"},
		{"T.noargs()", func() Value { return d.call(d.attr(T, "noargs"), nil) }, "TypeError: unbound method T.noargs() needs an argument"},
		{"T.noargs(1)", func() Value { return d.call(d.attr(T, "noargs"), []Value{one}) }, "TypeError: descriptor 'noargs' for 'T' objects doesn't apply to a 'int' object"},
		{"T.noargs(t, 1)", func() Value { return d.call(d.attr(T, "noargs"), []Value{obj, one}) }, "TypeError: T.noargs() takes no arguments (1 given)"},
		{"T.noargs(t, x=1)", func() Value { return d.call(d.attr(T, "noargs"), []Value{obj}, "x", one) }, "TypeError: T.noargs() takes no keyword arguments"},
		{"t.noargs()", func() Value { return d.call(d.attr(obj, "noargs"), nil) }, "'noargs T'"},
		{"T.o(t, 1)", func() Value { return d.call(d.attr(T, "o"), []Value{obj, one}) }, "'o T 1'"},
		{"T.o(t)", func() Value { return d.call(d.attr(T, "o"), []Value{obj}) }, "TypeError: T.o() takes exactly one argument (0 given)"},
		{"T.o(t, 1, 2)", func() Value { return d.call(d.attr(T, "o"), []Value{obj, one, two}) }, "TypeError: T.o() takes exactly one argument (2 given)"},
		{"T.o(t, x=1)", func() Value { return d.call(d.attr(T, "o"), []Value{obj}, "x", one) }, "TypeError: T.o() takes no keyword arguments"},
		{"T.o()", func() Value { return d.call(d.attr(T, "o"), nil) }, "TypeError: unbound method T.o() needs an argument"},
		{"T.varargs(t)", func() Value { return d.call(d.attr(T, "varargs"), []Value{obj}) }, "'varargs T ()'"},
		{"T.varargs(t, 1, 2)", func() Value { return d.call(d.attr(T, "varargs"), []Value{obj, one, two}) }, "'varargs T (1, 2)'"},
		{"T.varargs(t, x=1)", func() Value { return d.call(d.attr(T, "varargs"), []Value{obj}, "x", one) }, "TypeError: T.varargs() takes no keyword arguments"},
		{"T.varargs(1)", func() Value { return d.call(d.attr(T, "varargs"), []Value{one}) }, "TypeError: descriptor 'varargs' for 'T' objects doesn't apply to a 'int' object"},
		{"T.varargskw(t)", func() Value { return d.call(d.attr(T, "varargskw"), []Value{obj}) }, "'varargskw T () None'"},
		{"T.varargskw(t, 1, x=2)", func() Value { return d.call(d.attr(T, "varargskw"), []Value{obj, one}, "x", two) }, "\"varargskw T (1,) {'x': 2}\""},
		{"T.varargskw(x=2)", func() Value { return d.call(d.attr(T, "varargskw"), nil, "x", two) }, "TypeError: unbound method T.varargskw() needs an argument"},
		{"T.fastcall(t)", func() Value { return d.call(d.attr(T, "fastcall"), []Value{obj}) }, "'fastcall T ()'"},
		{"T.fastcall(t, 1, 2)", func() Value { return d.call(d.attr(T, "fastcall"), []Value{obj, one, two}) }, "'fastcall T (1, 2)'"},
		{"T.fastcall(t, x=1)", func() Value { return d.call(d.attr(T, "fastcall"), []Value{obj}, "x", one) }, "TypeError: T.fastcall() takes no keyword arguments"},
		{"T.fastcallkw(t)", func() Value { return d.call(d.attr(T, "fastcallkw"), []Value{obj}) }, "'fastcallkw T () None'"},
		{"T.fastcallkw(t, 1, x=2)", func() Value { return d.call(d.attr(T, "fastcallkw"), []Value{obj, one}, "x", two) }, "\"fastcallkw T (1, 2) ('x',)\""},
		{"T.fastcallkw(1)", func() Value { return d.call(d.attr(T, "fastcallkw"), []Value{one}) }, "TypeError: descriptor 'fastcallkw' for 'T' objects doesn't apply to a 'int' object"},
		{"T.method", func() Value { return d.attr(T, "method") }, "<method 'method' of 'T' objects>"},
		{"T.method(t, 1, x=2)", func() Value { return d.call(d.attr(T, "method"), []Value{obj, one}, "x", two) }, "\"method T cls=T (1, 2) ('x',)\""},
		{"T.method(u)", func() Value { return d.call(d.attr(T, "method"), []Value{sub}) }, "'method U cls=T () None'"},
		{"T.method()", func() Value { return d.call(d.attr(T, "method"), nil) }, "TypeError: unbound method T.method() needs an argument"},
		{"T.method(1)", func() Value { return d.call(d.attr(T, "method"), []Value{one}) }, "TypeError: descriptor 'method' for 'T' objects doesn't apply to a 'int' object"},
		{"type(t.method)", func() Value { return typeValue(Py_TYPE(d.attr(obj, "method"))) }, "<class 'builtin_method'>"},
		{"type(t.noargs)", func() Value { return typeValue(Py_TYPE(d.attr(obj, "noargs"))) }, "<class 'builtin_function_or_method'>"},
		{"u.method(1)", func() Value { return d.call(d.attr(sub, "method"), []Value{one}) }, "'method U cls=T (1,) None'"},
		{"u.method(x=1)", func() Value { return d.call(d.attr(sub, "method"), nil, "x", one) }, "\"method U cls=T (1,) ('x',)\""},
		{"T.method.__get__(u, U)", func() Value {
			return d.call(method_get(ts, d.attr(T, "method"), sub, typeValue(&descrTestSubType)), nil)
		}, "'method U cls=T () None'"},
		{"T.method.__get__(u, 1)", func() Value { return method_get(ts, d.attr(T, "method"), sub, one) }, "TypeError: descriptor 'method' needs a type, not 'int', as arg 2"},
		{"T.noargs.__get__(u, 1)", func() Value { return d.call(method_get(ts, d.attr(T, "noargs"), sub, one), nil) }, "'noargs U'"},
		{"T.__dict__['classo']", func() Value { return PyObject_GetItem(ts, d.attr(T, "__dict__"), x) }, "<method 'classo' of 'T' objects>"},
		{"type(T.__dict__['classo'])", func() Value { return typeValue(Py_TYPE(PyObject_GetItem(ts, d.attr(T, "__dict__"), x))) }, "<class 'classmethod_descriptor'>"},
		{"T.classo(1)", func() Value { return d.call(d.attr(T, "classo"), []Value{one}) }, "'classo T 1'"},
		{"U.classo(1)", func() Value { return d.call(d.attr(typeValue(&descrTestSubType), "classo"), []Value{one}) }, "'classo U 1'"},
		{"t.classo(1)", func() Value { return d.call(d.attr(obj, "classo"), []Value{one}) }, "'classo T 1'"},
		{"T.classmethod(1)", func() Value { return d.call(d.attr(T, "classmethod"), []Value{one}) }, "'classmethod T cls=T (1,) None'"},
		{"U.classmethod(x=1)", func() Value { return d.call(d.attr(typeValue(&descrTestSubType), "classmethod"), nil, "x", one) }, "\"classmethod U cls=T (1,) ('x',)\""},
		{"type(U.classmethod)", func() Value { return typeValue(Py_TYPE(d.attr(typeValue(&descrTestSubType), "classmethod"))) }, "<class 'builtin_method'>"},
	} {
		d.check(c.label, d.outcome(c.got()), c.want)
	}
}

// TestDescrMembersAndGetsets uses the members and getsets of T that no
// builtin type has: a write-only getset, a getset with a closure, a member
// read under Py_AUDIT_READ and a member without a type.
func TestDescrMembersAndGetsets(t *testing.T) {
	d := newDescrTest(t)
	ts := d.ts
	T := typeValue(&descrTestType)
	obj := valueOf(&descrTestObject{Object: Object{ObType: &descrTestType}})
	name := func(s string) Value { return PyUnicode_FromString(s) }
	d.check("t.v", d.outcome(d.attr(obj, "v")), "None")
	d.check("t.v = 1", d.status(PyObject_SetAttr(ts, obj, name("v"), MakeInt(1))), "ok")
	d.check("t.v", d.outcome(d.attr(obj, "v")), "1")
	d.check("T.v.__doc__", d.outcome(d.attr(d.attr(T, "v"), "__doc__")), "'v doc'")
	d.check("t.audited", d.outcome(d.attr(obj, "audited")), "7")
	d.check("t.audited = 1", d.status(PyObject_SetAttr(ts, obj, name("audited"), MakeInt(1))), "AttributeError: readonly attribute")
	d.check("t.untyped", d.outcome(d.attr(obj, "untyped")), "SystemError: bad memberdescr type")
	d.check("t.untyped = 1", d.status(PyObject_SetAttr(ts, obj, name("untyped"), MakeInt(1))), "SystemError: bad memberdescr type for untyped")
	d.check("t.writeonly", d.outcome(d.attr(obj, "writeonly")), "AttributeError: attribute 'writeonly' of 'T' objects is not readable")
	d.check("t.writeonly = 2", d.status(PyObject_SetAttr(ts, obj, name("writeonly"), MakeInt(2))), "ok")
	d.check("t.v", d.outcome(d.attr(obj, "v")), "2")
	d.check("T.writeonly.__doc__", d.outcome(d.attr(d.attr(T, "writeonly"), "__doc__")), "'writeonly doc'")
	d.check("t.readonly", d.outcome(d.attr(obj, "readonly")), "'readonly closure'")
	d.check("t.readonly = 1", d.status(PyObject_SetAttr(ts, obj, name("readonly"), MakeInt(1))), "AttributeError: attribute 'readonly' of 'T' objects is not writable")
	d.check("del t.readonly", d.status(PyObject_SetAttr(ts, obj, name("readonly"), NULL)), "AttributeError: attribute 'readonly' of 'T' objects is not writable")
	d.check("T.readonly.__doc__", d.outcome(d.attr(d.attr(T, "readonly"), "__doc__")), "None")
}

// TestDescrCAPIErrors checks the errors of the C API functions that no
// Python code reaches: bad call flags, Py_RELATIVE_OFFSET, and
// PyDictProxy_New of a non-mapping.
func TestDescrCAPIErrors(t *testing.T) {
	d := newDescrTest(t)
	ts := d.ts
	obj := valueOf(&descrTestObject{Object: Object{ObType: &descrTestType}})
	bad := &PyMethodDef{MlName: "bad", MlMeth: methO(descrTestO), MlFlags: METH_O | METH_NOARGS}
	d.check("PyDescr_NewMethod(bad flags)", d.outcome(PyDescr_NewMethod(ts, &descrTestType, bad)), "SystemError: bad() method: bad call flags")
	rel := &PyMemberDef{Name: "rel", Get: func(ts *ThreadState, obj Value) Value { return Py_None }, Flags: Py_RELATIVE_OFFSET}
	d.check("PyDescr_NewMember(Py_RELATIVE_OFFSET)", d.outcome(PyDescr_NewMember(ts, &descrTestType, rel)), "SystemError: PyDescr_NewMember used with Py_RELATIVE_OFFSET")
	d.check("PyMember_GetOne(Py_RELATIVE_OFFSET)", d.outcome(PyMember_GetOne(ts, obj, rel)), "SystemError: PyMember_GetOne used with Py_RELATIVE_OFFSET")
	d.check("PyMember_SetOne(Py_RELATIVE_OFFSET)", d.status(PyMember_SetOne(ts, obj, rel, Py_None)), "SystemError: PyMember_SetOne used with Py_RELATIVE_OFFSET")
	d.check("PyDictProxy_New([])", d.outcome(PyDictProxy_New(ts, valueOf(PyList_New(0)))), "TypeError: mappingproxy() argument must be a mapping, not list")
	d.check("PyDictProxy_New(1)", d.outcome(PyDictProxy_New(ts, MakeInt(1))), "TypeError: mappingproxy() argument must be a mapping, not int")
	dict := PyDict_New()
	d.check("PyDictProxy_New({})", d.outcome(PyDictProxy_New(ts, dict)), "mappingproxy({})")
	d.check("PyDescr_IsData(T.v)", fmt.Sprint(PyDescr_IsData(d.attr(typeValue(&descrTestType), "v"))), "true")
	d.check("PyDescr_IsData(T.noargs)", fmt.Sprint(PyDescr_IsData(d.attr(typeValue(&descrTestType), "noargs"))), "false")
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&descrTestType)
	registerStaticType(&descrTestSubType)
}

// TestDescrMappingProxyOrder315 is the ordering comparison of mappingproxy
// of 3.15: richcompare forwards only == and != to the mapping, so <, <=, >
// and >= are the type errors of mappingproxy itself.
func TestDescrMappingProxyOrder315(t *testing.T) {
	checkDescrProgram315(t, `MP = type(type.__dict__)
d = {'a': 1, 'b': 2}
mp = MP(d)
show("mp < mp", lambda: mp < mp)
show("mp < d", lambda: mp < d)
show("mp <= mp", lambda: mp <= mp)
show("mp > mp", lambda: mp > mp)
show("mp >= d", lambda: mp >= d)
show("d < mp", lambda: d < mp)
show("mp == d", lambda: mp == d)
show("mp != d", lambda: mp != d)
fd = frozendict(d)
mpf = MP(fd)
show("mpf == fd", lambda: mpf == fd)
show("mpf == d", lambda: mpf == d)
show("mp == fd", lambda: mp == fd)
show("mpf < mpf", lambda: mpf < mpf)
`)
}
