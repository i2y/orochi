package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

const sharedCodeSource = `
import dis, marshal, re
source = """
def f(a, b=2, *c):
    "a docstring that is longer than what is kept inline"
    try:
        return a + b, [x * 2 for x in c if x]
    except TypeError:
        return None
def g(n):
    for i in range(n):
        yield i
def h(it):
    return (x + 1 for x in it)
class C:
    attribute = "a constant that is longer than what is kept inline"
    def method(self, x): return self.attribute, x
""" + "# %s" % ("x" * 10) + "\n" + "\n".join("def k%d(p): return p.a + p.b(%d)" % (i, i) for i in range(30))
compiled = compile(source, "file", "exec")
data = marshal.dumps(compiled)
mod = marshal.loads(memoryview(data))
copied, = marshal.loads(marshal.dumps((compiled,)))  # which is not code: nothing refers to the data
def codes(co):
    yield co
    for c in co.co_consts:
        if hasattr(c, "co_code"):
            yield from codes(c)
def view(co):
    return (co.co_code, list(co.co_positions()), co.co_exceptiontable, co.co_linetable, co.co_consts, co.co_names,
            co.co_varnames, co.co_flags, hash(co), re.sub(" at 0x[0-9a-f]+", "", dis.Bytecode(co).dis()), co.__sizeof__())
def compare():
    pairs = list(zip(codes(compiled), codes(mod), strict=True))
    for a, b in pairs:
        assert a == b and a.replace(co_name="n") == b.replace(co_name="n") and view(a) == view(b), a
    for a, b in zip(codes(copied), codes(mod), strict=True):
        assert view(a) == view(b) and marshal.dumps(a) == marshal.dumps(b), a
    return len(pairs)
`

// TestCodeDecodedAtFirstRun: a code object that marshal read from a file of
// bytecode has no instructions until it runs, and is before and after that
// what the compiler made.
func TestCodeDecodedAtFirstRun(t *testing.T) {
	g := newGILTest(t)
	check := func(src string) {
		t.Helper()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
	}
	check(sharedCodeSource + "assert compare() > 35")
	n := 0
	walkTestCodeObjects(asCode(g.get("mod")), func(co *PyCodeObject) {
		n++
		if co.code != nil || co.coInstrs == "" {
			t.Errorf("%s has its instructions before it runs", co.coQualname.goString())
		}
	})
	if n <= 35 {
		t.Fatalf("%d code objects", n)
	}
	check(`
ns = {}
exec(mod, ns)
assert ns["f"](1, 2, 3, 0) == (3, [6]) and ns["f"]("", 2) is None
assert list(ns["g"](3)) == [0, 1, 2] and list(ns["h"]([1, 2])) == [2, 3]
assert ns["C"]().method(1) == (ns["C"].attribute, 1)
compare()
`)
	co := asCode(g.get("mod"))
	if co.code == nil {
		t.Error("the module's code has no instructions after it ran")
	}
	if co.coInline != nil || co.coCacheDrops != bodyRun {
		t.Error("the module's code has kept the caches that it borrowed")
	}
}

// TestCodeDataOfTheExecutable: marshal.loads takes a bytes object whose bytes
// are part of the executable.
func TestCodeDataOfTheExecutable(t *testing.T) {
	ts := newInitializedThreadState(t)
	const zeros = "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
	const z = zeros + zeros + zeros + zeros + zeros + zeros + zeros + zeros
	const data = "\xe3" + z + z + z + z + z + z + z + z
	if len(data) < codeDataMin {
		t.Fatal("the data is too small to be referred to")
	}
	if v := marshal_loads_impl(ts, NULL, data, false, 1); !v.IsNULL() {
		t.Error("code of zeros was read")
	}
	PyErr_SetRaisedException(ts, NULL)
}

// TestMarshalCountCode: the instructions are counted as they are decoded.
func TestMarshalCountCode(t *testing.T) {
	instrs := []bytecode.Instr{{Op: bytecode.OpNop}, {Op: bytecode.OpMove, A: 63, B: 64, C: -65},
		{Op: bytecode.OpMove, Flags: 0xff, A: 1<<31 - 1, B: -1 << 31, C: 8192}, {Op: bytecode.OpNop}}
	for n := range len(instrs) + 1 {
		data := PyBytes_AS_STRING(marshal_code_bytes(&PyCodeObject{code: instrs[:n], coConsts: PyTuple_New(0)}))
		if got := marshal_count_code(data); got != n || len(marshal_decode_code(data)) != n {
			t.Errorf("%d instructions of %d in %q", got, n, strings.ToValidUTF8(data, "?"))
		}
	}
}
