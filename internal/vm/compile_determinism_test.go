package vm

import (
	"os"
	"path/filepath"
	"testing"
)

// compileMarshal compiles src as a module with ts and returns its code
// object and the marshal bytes of it.
func compileMarshal(t *testing.T, ts *ThreadState, name string, src []byte) (*PyCodeObject, string) {
	t.Helper()
	cv := Py_CompileStringExFlags(ts, src, name, Py_file_input, nil, -1)
	if cv.IsNULL() {
		t.Fatalf("%s: does not compile: %s", name, marshalTestError(ts))
	}
	data := PyMarshal_WriteObjectToString(ts, cv, Py_MARSHAL_VERSION)
	if data.IsNULL() {
		t.Fatalf("%s: dumps: %s", name, marshalTestError(ts))
	}
	return asCode(cv), PyBytes_AS_STRING(data)
}

// codeFrozensets returns the frozenset constants of co and of the code
// objects nested in it, in the order of the walk.
func codeFrozensets(co *PyCodeObject, out []Value) []Value {
	for _, c := range co.coConsts.ObItem {
		if PyCode_Check(c) {
			out = codeFrozensets(asCode(c), out)
		} else if PyFrozenSet_CheckExact(c) {
			out = append(out, c)
		}
	}
	return out
}

// TestCompileTwiceSameMarshal checks that the same source gives the same
// marshal bytes each time it is compiled in one interpreter. It did not
// for a module in which two functions have the same frozenset constant
// (the set literal of a test of membership) and other constants that
// differ, as ftplib's abort methods: the first compilation shared the
// frozenset, and the later ones did not, because the strs of an
// earlier compilation were interned already and intern_constants replaced
// the frozenset of the constant cache in each code object.
func TestCompileTwiceSameMarshal(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, name := range []string{"ftplib", "argparse", "shlex", "textwrap", "tarfile", "http/client", "email/message"} {
		path := filepath.Join("..", "..", "stdlib", "lib", filepath.FromSlash(name)+".py")
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, first := compileMarshal(t, ts, name+".py", src)
		for i := 2; i <= 4; i++ {
			_, again := compileMarshal(t, ts, name+".py", src)
			if again != first {
				t.Errorf("%s: compilation %d gives %d bytes, the first %d", name, i, len(again), len(first))
			}
		}
	}
}

// TestCompileSharesFrozensetEachTime checks the smaller trigger: two
// functions that have an equal frozenset constant, and other constants
// that differ, hold the same frozenset object, however many times the
// source has been compiled before (the const cache of CPython's compiler
// merges them), and the frozenset is the same object in the two functions
// of the third compilation as of the first.
func TestCompileSharesFrozensetEachTime(t *testing.T) {
	ts := newInitializedThreadState(t)
	const src = "def f(r):\n    'doc1'\n    return r in {'zq426', 'zq225', 'zq226'}\n" +
		"def g(r):\n    'doc2'\n    return r in {'zq426', 'zq225', 'zq226'}\n" +
		"class C:\n    def m(self, r):\n        return r in {'zq426', 'zq225', 'zq226'}, 3\n"
	var first string
	for i := 1; i <= 3; i++ {
		co, data := compileMarshal(t, ts, "m.py", []byte(src))
		sets := codeFrozensets(co, nil)
		if len(sets) != 3 {
			t.Fatalf("compilation %d: %d frozenset constants, want 3", i, len(sets))
		}
		if !Is(sets[0], sets[1]) || !Is(sets[0], sets[2]) {
			t.Errorf("compilation %d: the frozensets of the three functions are not one object", i)
		}
		if i == 1 {
			first = data
		} else if data != first {
			t.Errorf("compilation %d: marshal bytes differ from the first's", i)
		}
	}
}

// TestCompileSharedConstantsSameAsCPython checks that constants which the
// compiler merges are the same objects in a module compiled again, as in
// CPython, where a compilation that nothing keeps leaves no interned str
// behind: two functions with an equal frozenset constant hold one object,
// and the marshal bytes of a module are those of its next compilation.
func TestCompileSharedConstantsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import marshal
src = """
def f(r):
    'doc1'
    return r in {'zq426', 'zq225', 'zq226'}
def g(r):
    'doc2'
    return r in {'zq426', 'zq225', 'zq226'}
class C:
    def m(self, r):
        return r in {'zq426', 'zq225', 'zq226'}, ('zq426', 'zq225')
    def n(self):
        return ('zq426', 'zq225'), 1.5
"""
def once():
    mod = compile(src, 'm.py', 'exec')
    f, g, c = [k for k in mod.co_consts if hasattr(k, 'co_code')]
    m, n = [k for k in c.co_consts if hasattr(k, 'co_code')]
    fs = [[k for k in x.co_consts if type(k) is frozenset][0] for x in (f, g, m)]
    tup = [[k for k in x.co_consts if type(k) is tuple][0] for x in (m, n)]
    return fs[0] is fs[1] is fs[2], tup[0] is tup[1], marshal.dumps(mod)
runs = [once() for i in range(4)]
print([r[:2] for r in runs])
print(all(r[2] == runs[0][2] for r in runs))
`)
}
