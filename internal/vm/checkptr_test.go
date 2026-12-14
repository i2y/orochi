package vm

import "testing"

// TestCheckptrCacheOwnerAndStrKeyPaths runs the two paths whose unsafe
// conversions go test -race (checkptr) once rejected, so that they stay
// valid for it. One is a LOAD_ATTR site that sees a module, a class, an
// instance and a subclass in turn: the attribute cache's owner holds a
// module for one and a type for the others, and the guard compares it with
// a type. The other is a str-keyed store into a general dict whose table
// holds int and bytes keys: the probe may test an entry's key as a str only
// after it knows the entry is one. Without -race the test only checks the
// results against CPython's.
func TestCheckptrCacheOwnerAndStrKeyPaths(t *testing.T) {
	checkSameAsCPython(t, `
import types

class C:
    x = 1
    def m(self):
        return 10

class D(C):
    pass

mod = types.ModuleType("mod")
mod.x = 2
mod.m = 20

def get(o):
    return o.x

def meth(o):
    return type(o.m).__name__

objs = [mod, C, D(), mod, C(), D, mod, D(), C]
print([get(o) for o in objs * 30][:9])
print([meth(o) for o in objs * 30][:9])

# A general table (int and str keys) probed and filled by str keys.
d = {1: "a", "k": 2, 7: "b"}
for i in range(40):
    d["k"] = i
    d["key%d" % i] = i
    d[i] = str(i)
print(len(d), d["k"], d["key39"], d[39], d[1])
f = {n: n for n in range(64)}
f.update({b"b%d" % i: i for i in range(64)})
f.update({"s%d" % i: i for i in range(64)})
f.update(k0=1, k1=2, k2=3)
for i in range(64):
    f.setdefault("s%d" % i, -1)
    f.__setitem__("t%d" % i, i)
print(len(f), f["s5"], f["t7"], f[63], f["k2"], f[b"b9"])

# A table of str keys that an int key turns into a general table.
e = {"a": 1, "b": 2}
e["a"] = 3
e[1] = 4
e["b"] = 5
print(e)
`)
}
