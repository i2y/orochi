package vm

import "testing"

// TestCallsAtTheEndOfTheRegisters makes calls whose window is at the end of the
// registers of the caller, in generators whose registers end where their
// allocation does. Under -race (checkptr) a pointer past that end, which a call
// without arguments needs for nothing, ends the program.
func TestCallsAtTheEndOfTheRegisters(t *testing.T) {
	checkSameAsCPython(t, `
def f():
    return 1
def one(a):
    return a
def other():
    return 2
class C:
    def m(self):
        return 3
    def __call__(self):
        return 4
o = C()
out = []
for n in range(40):
    params = ", ".join(f"a{i}=0" for i in range(n))
    for body in "yield f()", "yield one(5)", "for g in fs: yield g()", "yield o.m()", "yield o()", "yield C.m(o)", "yield f(*())", "yield one(a=6)":
        ns = {"f": f, "one": one, "fs": (f, other, o.m), "o": o, "C": C}
        exec(f"def gen({params}):\n    while 1:\n        {body}\ndef plain({params}):\n    return [x for _, x in zip(range(5), gen())]", ns)
        g = ns["gen"]()
        out.append(([next(g) for _ in range(5)], ns["plain"]()))
print(out)
`)
}
