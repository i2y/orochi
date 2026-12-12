//go:build darwin || linux

package vm

import (
	"fmt"
	"testing"
)

// Regression tests of the performance work (inline caches, shapes,
// quiet exact-type paths, fused instructions). Each program is differential:
// it runs in CPython 3.14 and in orochi and the outputs must match. The
// expected output is also written out, so the test checks the same thing
// where CPython is not installed.

// checkProgram runs src with orochi and compares its standard output with
// want; the same program must also print want in CPython.
func checkProgram(t *testing.T, src, want string) {
	t.Helper()
	got, gotErr, status := runOrochi(src)
	if status != 0 || gotErr != "" {
		t.Errorf("exit status %d, stderr:\n%s", status, gotErr)
	}
	if got != want {
		t.Errorf("stdout differs from the expected output:\n%s", lineDiff(got, want))
	}
	checkSameAsCPython(t, src)
}

// A slice that is not constant and has no step is subscripted with
// BINARY_SLICE and STORE_SLICE (codegen_subscript, codegen_augassign), and
// an augmented assignment reads the container, the start and the stop twice.
// An earlier fusion of BUILD_SLICE into the next GET_ITEM or STORE_ITEM
// never wrote the slice register that the augmented assignment's store
// reads again, so x[1:3] += [9] stored into the element x[<slice>].
func TestSliceAugmentedAssignmentAndTwoElementSlices(t *testing.T) {
	checkProgram(t, `x = [1, 2, 3, 4, 5]
x[1:3] += [9]
print(x)
u = list(range(6)); i, j = 1, 3
u[i:j] *= 2
print(u)
v = [1, 2, 3, 4, 5]
v[:2] += [7, 7]
v[-2:] *= 2
print(v)
w = list(range(6))
w[::2] += []
w[::2] = [9, 9, 9]
print(w)

# The container, the start and the stop are evaluated once, in this order.
log = []
def f(n):
    log.append(n)
    return n
class Box:
    def __init__(self):
        self.v = [0, 1, 2, 3, 4, 5]
    def get(self):
        log.append('box')
        return self
b = Box()
b.get().v[f(1):f(3)] += [7]
print(b.v, log)

# A container that is not a list: the slice object it receives.
class S:
    def __getitem__(self, k):
        print('get', k)
        return [k]
    def __setitem__(self, k, v):
        print('set', k, v)
s = S()
s[1:2] += [5]
s[:3] += [1]
s[i:j] += [2]
s[1:2] = 8
print(s[:], s[i:j])

# Loads and stores.
y = [1, 2, 3, 4]
y[1:3] = (8,)
y[:0] = [0]
print(y, y[1:], y[:2], y[-2:], y[:-1], y[10:], y[:100], y[3:1])
z = [1, 2, 3]
z[1:2] = z
print(z)
class I:
    def __index__(self):
        return 1
print(y[I():], y[True:], y[:I()], "hello"[i:j], (1, 2, 3, 4)[i:j])
q = list(range(5))
q[i:j] = range(3)
print(q)
try:
    y[0:2] = 5
except TypeError as e:
    print(e)
try:
    print(y[object():])
except TypeError as e:
    print(e)
big = 1 << 70
print(y[:big], y[-big:])
class L(list):
    def __getitem__(self, k):
        return ('L', k)
    def __setitem__(self, k, v):
        print('L set', k, v)
l = L([1, 2, 3])
print(l[i:j])
l[i:j] = [0]
d = {}
d[i:j] = 1
print(d)
del y[1:3]
print(y)
`, `[1, 2, 3, 9, 4, 5]
[0, 1, 2, 1, 2, 3, 4, 5]
[1, 2, 7, 7, 3, 4, 5, 4, 5]
[9, 1, 9, 3, 9, 5]
[0, 1, 2, 7, 3, 4, 5] ['box', 1, 3]
get slice(1, 2, None)
set slice(1, 2, None) [slice(1, 2, None), 5]
get slice(None, 3, None)
set slice(None, 3, None) [slice(None, 3, None), 1]
get slice(1, 3, None)
set slice(1, 3, None) [slice(1, 3, None), 2]
set slice(1, 2, None) 8
get slice(None, None, None)
get slice(1, 3, None)
[slice(None, None, None)] [slice(1, 3, None)]
[0, 1, 8, 4] [1, 8, 4] [0, 1] [8, 4] [0, 1, 8] [] [0, 1, 8, 4] []
[1, 1, 2, 3, 3]
[1, 8, 4] [1, 8, 4] [0] el (2, 3)
[0, 0, 1, 2, 3, 4]
must assign iterable to extended slice
slice indices must be integers or None or have an __index__ method
[0, 1, 8, 4] [0, 1, 8, 4]
('L', slice(1, 3, None))
L set slice(1, 3, None) [0]
{slice(1, 3, None): 1}
[0, 4]
`)
}

// A constructor returning something other than None is an error of the
// caller (EXIT_INIT_CHECK of the shim frame _Py_InitCleanup runs after
// __init__'s frame is gone): __init__'s own handlers do not see it and its
// frame is not in the traceback.
func TestInitReturnCheckRaisesInCaller(t *testing.T) {
	checkProgram(t, `def tbnames(e):
    names = []
    tb = e.__traceback__
    while tb:
        names.append((tb.tb_frame.f_code.co_name, tb.tb_lineno))
        tb = tb.tb_next
    return names
class A:
    def __init__(self):
        try:
            return 1
        except TypeError:
            print("caught inside __init__")
class F:
    def __init__(self):
        try:
            return 'x'
        finally:
            print("finally of __init__")
class Ctx:
    def __enter__(self):
        return self
    def __exit__(self, *exc):
        print("exit of __init__'s with", exc[0])
class W:
    def __init__(self):
        with Ctx():
            return [1]
class B:
    def __init__(self, x):
        self.x = x
        return x
def make(cls, *args):
    return cls(*args)
def s1():
    for cls in (A, F, W):
        try:
            cls()
            print("no error")
        except TypeError as e:
            print(e, tbnames(e))
    try:
        make(A)
    except TypeError as e:
        print(e, [n for n, _ in tbnames(e)])
    for v in (None, 0, 1.5):
        try:
            b = B(v)
            print("ok", b.x)
        except TypeError as e:
            print(e, [n for n, _ in tbnames(e)])
    try:
        try:
            B(0)
        except TypeError:
            print("caught in the caller")
            raise
    except TypeError as e:
        print("again", e)
for _ in range(3):
    s1()
`, `__init__() should return None, not 'int' [('s1', 38)]
finally of __init__
__init__() should return None, not 'str' [('s1', 38)]
exit of __init__'s with None
__init__() should return None, not 'list' [('s1', 38)]
__init__() should return None, not 'int' ['s1', 'make']
ok None
__init__() should return None, not 'int' ['s1']
__init__() should return None, not 'float' ['s1']
caught in the caller
again __init__() should return None, not 'int'
__init__() should return None, not 'int' [('s1', 38)]
finally of __init__
__init__() should return None, not 'str' [('s1', 38)]
exit of __init__'s with None
__init__() should return None, not 'list' [('s1', 38)]
__init__() should return None, not 'int' ['s1', 'make']
ok None
__init__() should return None, not 'int' ['s1']
__init__() should return None, not 'float' ['s1']
caught in the caller
again __init__() should return None, not 'int'
__init__() should return None, not 'int' [('s1', 38)]
finally of __init__
__init__() should return None, not 'str' [('s1', 38)]
exit of __init__'s with None
__init__() should return None, not 'list' [('s1', 38)]
__init__() should return None, not 'int' ['s1', 'make']
ok None
__init__() should return None, not 'int' ['s1']
__init__() should return None, not 'float' ['s1']
caught in the caller
again __init__() should return None, not 'int'
`)
}

// binary_op1 calls the slot of the right operand first when its type is a
// proper subtype of the left operand's type and has another slot, so
// "%s" % S("x") calls S.__rmod__ when S is a str subclass defining it.
func TestStrRemainderWithStrSubclassOperand(t *testing.T) {
	checkProgram(t, `class S(str):
    def __rmod__(self, other):
        return "rmod"
class T(str):
    def __mod__(self, other):
        return "mod"
class U(str):
    pass
class W:
    def __rmod__(self, other):
        return "wrmod"
    def __str__(self):
        return "w-str"
class N(str):
    def __rmod__(self, other):
        return NotImplemented
for _ in range(3):
    print("%s" % S("x"), "%s" % U("u"), T("%s") % 1, "%s-%d" % (U("a"), 1), "%s" % W(), "%s" % N("n"))
s = "%s"
s %= S("x")
print(s)
t = "%s|%s"
t %= (S("a"), 1)
print(t)
print("%d%%" % 5, "%s" % "plain", "%r" % [1], "%(a)s" % {"a": 1})
`, `rmod u mod a-1 w-str n
rmod u mod a-1 w-str n
rmod u mod a-1 w-str n
rmod
a|1
5% plain [1] 1
`)
}

// LOAD_NAME reads the locals through PyMapping_GetOptionalItem (which calls
// __getitem__ of a dict subclass) and then the globals through
// PyDict_GetItemRef (which does not), so a dict subclass as globals, which
// exec makes the locals as well, is not "one lookup".
func TestLoadNameDictSubclassGlobals(t *testing.T) {
	checkProgram(t, `class D(dict):
    def __getitem__(self, k):
        raise KeyError(k)
d = D()
d['x'] = 42
exec("print('x:', x)", d)
exec("print('len:', len)", d)
try:
    exec("print(nosuchname)", d)
except NameError as e:
    print("NameError", e)
exec("print('again:', x)", d)
class M(dict):
    def __missing__(self, k):
        return k.upper()
m = M(print=print)
exec("print('missing:', foo)", m)
class Count(dict):
    n = 0
    def __getitem__(self, k):
        Count.n += 1
        return dict.__getitem__(self, k)
c = Count(a=1)
exec("a; a", c)
print(Count.n)
g = {}
exec("y = 1\nprint(y)\nprint(len([1]))\nfor _ in range(3):\n    print(y, len)\ndel y\ntry:\n    y\nexcept NameError as e:\n    print(e)", g)
exec("print(x)", {'x': 'g'}, {'x': 'l'})
exec("print(x)", {'x': 'g'}, {})
`, `x: 42
len: <built-in function len>
NameError name 'nosuchname' is not defined
again: 42
missing: FOO
2
1
1
1 <built-in function len>
1 <built-in function len>
1 <built-in function len>
name 'y' is not defined
l
g
`)
}

// Nothing may replace the keys object of a dict without a version bump: the
// caches of a builtin name hold a pointer into the entries of the keys
// object of builtins and validate only the key-set versions.
func TestDictResizeNotesMutation(t *testing.T) {
	ts := newTestThreadState(t)
	mp := newDict()
	for i := 0; i < 5; i++ {
		if PyDict_SetItem(ts, mp.value(), PyUnicode_FromString(fmt.Sprintf("k%d", i)), MakeInt(int64(i))) != 0 {
			t.Fatal("PyDict_SetItem failed")
		}
	}
	keys, version := mp.maKeys, mp.maVersion
	if dictresize(ts, mp, 6, true) != 0 {
		t.Fatal("dictresize failed")
	}
	if mp.maKeys == keys {
		t.Fatal("dictresize kept the keys object")
	}
	if mp.maVersion == version {
		t.Errorf("dictresize replaced the keys object but left maVersion at %d", version)
	}
	// The other replacements of the keys object of a dict that has one.
	keys, version = mp.maKeys, mp.maVersion
	PyDict_Clear(mp.value())
	if mp.maKeys == keys || mp.maVersion == version {
		t.Errorf("clear: keys replaced %v, version %d -> %d", mp.maKeys != keys, version, mp.maVersion)
	}
	other := newDict()
	PyDict_SetItem(ts, other.value(), PyUnicode_FromString("a"), MakeInt(1))
	keys, version = mp.maKeys, mp.maVersion
	if PyDict_Update(ts, mp.value(), other.value()) != 0 {
		t.Fatal("PyDict_Update failed")
	}
	if mp.maKeys == keys || mp.maVersion == version {
		t.Errorf("update of an empty dict: keys replaced %v, version %d -> %d", mp.maKeys != keys, version, mp.maVersion)
	}
}

// The else clause of a loop is outside the loop: break and continue there
// belong to the enclosing loop, as codegen_while and codegen_for pop the
// loop's block before compiling the clause. They were bound to the loop
// whose clause it is, so functools._c3_merge, which breaks out of its outer
// loop from an inner for's else clause, made singledispatch fail with
// "Inconsistent hierarchy".
func TestBreakAndContinueInLoopElse(t *testing.T) {
	checkProgram(t, `
def f(sequences):
    for s1 in sequences:
        candidate = s1[0]
        for s2 in sequences:
            if candidate in s2[1:]:
                candidate = None
                break
        else:
            break
    return candidate
print(f([[3, 1], [1, 2]]), f([[1, 2], [2]]), f([[2], [1, 2]]))
out = []
for i in range(3):
    j = 0
    while j < 2:
        j += 1
    else:
        out.append(i)
        break
    out.append("after")
print(out)
res = []
for i in range(3):
    for j in range(2):
        pass
    else:
        res.append(i)
        if len(res) > 5:
            break
        continue
    res.append("x")
print(res)
import functools
@functools.singledispatch
def g(x): return "obj"
@g.register
def _(x: int): return "int"
print(g(1), g("s"), g(True))
`, "3 1 1\n[0]\n[0, 1, 2]\nint obj int\n")
}
