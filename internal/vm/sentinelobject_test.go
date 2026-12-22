package vm

import (
	"os"
	"testing"
)

// The differential tests of sentinelobject.go, against CPython 3.15.

func TestSentinelBasics(t *testing.T) {
	frozendictDiff(t, map[string]string{
		"repr_name": `
s = sentinel("X")
print(repr(s), str(s), s.__name__, s.__module__)
s2 = sentinel("Y", repr="<custom>")
print(repr(s2), str(s2), s2.__name__)
s3 = sentinel("Z", repr=None)
print(repr(s3))
`,
		"identity": `
a = sentinel("A")
b = sentinel("A")
print(a is b, a == b, a != b)
print(a == a, a is a)
print(hash(a) == hash(a), hash(a) == hash(b))
print(bool(a))
try:
    print(a < b)
except TypeError as e:
    print("lt:", e)
try:
    print(a <= a)
except TypeError as e:
    print("le:", e)
try:
    print(a >= a)
except TypeError as e:
    print("ge:", e)
`,
		"type": `
s = sentinel("X")
print(type(s).__name__, type(s).__module__)
print(type(s) is sentinel)
print(sentinel.__doc__)
print(sentinel.__text_signature__)
print(sorted(vars(type(s))))
`,
		"or_union": `
s = sentinel("X")
print(s | int)
print(int | s)
u = s | int
print(type(u).__name__)
print(s | "str" if False else (s | type(None)))
`,
		"members": `
s = sentinel("X")
s.__module__ = "mymod"
print(s.__module__)
s2 = sentinel("Y")
print(s2.__module__)
try:
    s.__name__ = "z"
except AttributeError as e:
    print("name ro:", type(e).__name__, e)
try:
    del s.__module__
except AttributeError as e:
    print("delmod:", type(e).__name__, e)
try:
    s.foo = 1
except AttributeError as e:
    print("foo:", type(e).__name__, e)
try:
    del s.__name__
except AttributeError as e:
    print("delname:", type(e).__name__, e)
`,
		"no_dict": `
s = sentinel("X")
print(hasattr(s, "__dict__"))
print([n for n in dir(s) if not n.startswith("_")])
`,
		"delete_module": `
s = sentinel("X")
del s.__module__
try:
    s.__module__
except AttributeError as e:
    print("read deleted:", repr(str(e)))
try:
    del s.__module__
except AttributeError as e:
    print("del deleted:", repr(str(e)))
s.__module__ = "m2"
print(s.__module__)
del s.__module__
s.__module__ = "m3"
print(s.__module__)
`,
		"immutable_type": `
try:
    sentinel.attribute = "value"
except TypeError as e:
    print("type setattr:", repr(str(e)))
try:
    sentinel.__name__ = "q"
except TypeError as e:
    print("type setattr2:", repr(str(e)))
try:
    del sentinel.__new__
except TypeError as e:
    print("type del:", repr(str(e)))
print(sentinel("X") is sentinel("X"))
`,
		"union_upstream": `
import typing
missing = sentinel("MISSING")
print(isinstance(missing | int, typing.Union))
print((missing | int).__args__ == (missing, int))
print(isinstance(int | missing, typing.Union))
print((int | missing).__args__ == (int, missing))
print((missing | missing) is missing)
print(repr(int | missing))
print((missing | None).__args__ == (missing, type(None)))
print((None | missing).__args__ == (type(None), missing))
m1 = sentinel("M")
m2 = sentinel("M")
print(repr(m1 | m2 | m1))
`,
		"pickle_class_sentinel": `
import pickle
class SentinelContainer:
    CLASS_SENTINEL = sentinel("SentinelContainer.CLASS_SENTINEL")
for proto in range(6):
    print(proto, pickle.loads(pickle.dumps(SentinelContainer.CLASS_SENTINEL, proto)) is SentinelContainer.CLASS_SENTINEL)
`,
		"module_inference": `
def make():
    return sentinel("inner")
print(make().__module__)
class C:
    s = sentinel("inclass")
print(C.s.__module__)
`,
		"module_inference_exec": `
g = {"__name__": "fake_mod", "__builtins__": __builtins__}
exec("def make():\n    return sentinel(\"S\")\nm = make()", g)
print(g["m"].__module__)
g2 = {"__builtins__": __builtins__}
exec("def make():\n    return sentinel(\"S\")\nm = make()", g2)
print(repr(g2["m"].__module__))
s = sentinel.__new__(sentinel, "NN")
print(s.__module__, repr(s))
`,
		"names_edge": `
s = sentinel("")
print(repr(s), s.__name__ == "")
s2 = sentinel("a b-c.d")
print(repr(s2))
s3 = sentinel("caf\xe9")
print(repr(s3), len(s3.__name__))
`,
	})
}

func TestSentinelErrors(t *testing.T) {
	frozendictDiff(t, map[string]string{
		"constructor_errors": `
for f in [lambda: sentinel(), lambda: sentinel(1), lambda: sentinel("a", "b"),
          lambda: sentinel("a", repr=5), lambda: sentinel("a", x=1),
          lambda: sentinel(name="a"), lambda: sentinel("a", "b", repr="c")]:
    try:
        f()
    except TypeError as e:
        print(type(e).__name__ + ":", e)
`,
		"bad_repr_types": `
for r in [5, 5.5, b"x", (), [], {}]:
    try:
        sentinel("a", repr=r)
    except TypeError as e:
        print(type(r).__name__, e)
print(repr(sentinel("ok", repr="")))
`,
		"subclass_refused": `
try:
    class S(sentinel):
        pass
    print("subclass ok")
except TypeError as e:
    print("subclass err:", e)
`,
		"name_subclass_str": `
class mystr(str):
    pass
s = sentinel(mystr("NM"))
print(repr(s), type(s.__name__).__name__)
`,
	})
}

func TestSentinelCopyPickle(t *testing.T) {
	frozendictDiff(t, map[string]string{
		"copy": `
import copy
s = sentinel("X")
print(copy.copy(s) is s, copy.deepcopy(s) is s)
print(copy.deepcopy(s, {}) is s)
`,
		"pickle_global": `
import pickle
X = sentinel("XG")
globals()["XG"] = X
for proto in range(6):
    print(proto, pickle.loads(pickle.dumps(X, proto)) is X)
print(len(pickle.dumps(X)) > 0)
`,
		"pickle_nonglobal": `
import pickle
s = sentinel("noglobal")
try:
    pickle.dumps(s)
except pickle.PicklingError as e:
    print("PicklingError:", e)
`,
		"pickle_wrong_global": `
import pickle
XG2 = sentinel("XG2")
globals()["XG2"] = sentinel("other")
try:
    pickle.dumps(XG2)
except pickle.PicklingError as e:
    print("PicklingError:", e)
`,
		"reduce": `
s = sentinel("NM")
print(repr(s.__reduce__()))
s2 = sentinel("NM2", repr="<r>")
print(repr(s2.__reduce__()))
`,
	})
}

// TestSentinelStdlibCases runs the sentinel cases of CPython 3.15.3's
// Lib/test/test_builtin.py, as a plain script.
func TestSentinelStdlibCases(t *testing.T) {
	src, err := os.ReadFile("testdata/sentinel_cases.py")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, string(src))
}
