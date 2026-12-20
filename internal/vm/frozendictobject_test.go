package vm

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The differential tests of frozendictobject.go run whole programs in
// orochi and in CPython 3.15 (cpytest.Path315) and compare their standard
// output, standard error and exit status, as programs_test.go does against
// CPython 3.14.

// runCPython315Full is runCPythonFull with the CPython 3.15 interpreter.
func runCPython315Full(t testing.TB, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpytest.Path315(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3.15: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkSameAsCPython315 is checkSameAsCPython against CPython 3.15.
func checkSameAsCPython315(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPython315Full(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d\nsource:\n%s", gotStatus, wantStatus, src)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(gotOut, wantOut), src)
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s\nsource:\n%s", lineDiff(gotErr, wantErr), src)
	}
}

// frozendictDiff315 runs each program of programs in both interpreters,
// each in a separate run numbered by its name.
func frozendictDiff315(t *testing.T, programs map[string]string) {
	t.Helper()
	for name, src := range programs {
		t.Run(name, func(t *testing.T) {
			checkSameAsCPython315(t, src)
		})
	}
}

func TestFrozenDictConstruct(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"empty": `
fd = frozendict()
print(repr(fd), len(fd), list(fd))
`,
		"from_mapping": `
fd = frozendict({'a': 1, 'b': 2})
print(repr(fd))
fd = frozendict(dict())
print(repr(fd))
class M:
    def keys(self):
        return ['x', 'y']
    def __getitem__(self, k):
        return k.upper()
print(repr(frozendict(M())))
`,
		"from_pairs": `
print(repr(frozendict([('a', 1), ('b', 2)])))
print(repr(frozendict((('a', 1),))))
print(repr(frozendict([['a', 1]])))
print(repr(frozendict(iter([('a', 1)]))))
print(repr(frozendict([])))
`,
		"from_kwargs": `
print(repr(frozendict(a=1, b=2)))
print(repr(frozendict({'a': 1}, b=2)))
print(repr(frozendict()))
`,
		"identity": `
fd = frozendict(a=1)
print(frozendict(fd) is fd)
class F(frozendict): pass
f = F(a=1)
print(frozendict(f) is f, repr(frozendict(f)), type(frozendict(f)).__name__)
`,
		"errors": `
for expr, args in [
    ("two positional", lambda: frozendict({}, {})),
    ("int", lambda: frozendict(1)),
    ("none", lambda: frozendict(None)),
    ("bad pair len 1", lambda: frozendict([('a',)])),
    ("bad pair len 3", lambda: frozendict([('a', 1, 2)])),
    ("non-seq pair", lambda: frozendict([1])),
    ("str pair", lambda: frozendict(['ab'])),
    ("unhashable key", lambda: frozendict([[(1,)]])),
    ("unhashable key2", lambda: frozendict({}.fromkeys([[1]]))),
]:
    try:
        args()
        print(expr, "no error")
    except Exception as e:
        print(expr, type(e).__name__, str(e))
`,
		"update_seq_notes": `
try:
    frozendict([1])
except TypeError as e:
    print(str(e))
    for n in getattr(e, '__notes__', ()):
        print("note:", n)
`,
	})
}

func TestFrozenDictRepr(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"basic": `
print(repr(frozendict()))
print(repr(frozendict(a=1)))
print(repr(frozendict({'x': [1, 2], 'y': {'z': 3}})))
print(str(frozendict(a=1)))
`,
		"subclass": `
class F(frozendict): pass
print(repr(F()))
print(repr(F(a=1)))
print(str(F(a=1)))
class G(F): pass
print(repr(G(a=1)))
`,
		"nested": `
inner = frozendict(b=2)
outer = frozendict(a=inner)
print(repr(outer))
`,
		"keys_values": `
fd = frozendict({1: 'one', 'two': 2, (3, 4): frozendict()})
print(repr(fd))
`,
	})
}

func TestFrozenDictHash(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"order_independent": `
a = frozendict(x=1, y=2, z=3)
b = frozendict(z=3, y=2, x=1)
print(hash(a) == hash(b))
print(hash(frozendict()))
print(hash(frozendict()) == hash(frozendict()))
print(type(hash(a)).__name__)
`,
		"stable": `
fd = frozendict(a=1, b=(2, 3), c='str')
print(hash(fd) == hash(fd))
h = hash(fd)
print(hash(fd) == h)
`,
		"nested": `
inner = frozendict(b=2)
outer = frozendict(a=inner)
print(hash(outer) == hash(frozendict(a=frozendict(b=2))))
d = {outer: 1}
print(d[frozendict(a=frozendict(b=2))])
`,
		"unhashable_value": `
try:
    hash(frozendict(a=[]))
except TypeError as e:
    print(type(e).__name__, e)
try:
    hash(frozendict(a={}))
except TypeError as e:
    print(type(e).__name__, e)
try:
    hash(frozendict(a=set()))
except TypeError as e:
    print(type(e).__name__, e)
print("done")
`,
		"as_key": `
fd = frozendict(a=1)
d = {fd: 'v'}
print(d[fd], d[frozendict(a=1)])
print(len({fd: 1, frozendict(a=1): 2}))
`,
	})
}

func TestFrozenDictEqual(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"basic": `
fd = frozendict(a=1, b=2)
print(fd == {'a': 1, 'b': 2})
print(fd == frozendict(a=1, b=2))
print(fd != {'a': 1, 'b': 2})
print(fd == {'a': 1})
print(fd == {'a': 1, 'b': 3})
print(fd == {'b': 2, 'a': 1})
print(fd != {'a': 1})
print(frozendict() == {})
print(frozendict() == frozendict())
`,
		"nonmapping": `
fd = frozendict(a=1)
print(fd == 1, fd != 1)
print(fd == 'a', fd == [('a', 1)])
print(fd == None)
`,
		"subclass": `
class F(frozendict): pass
f = F(a=1)
print(f == frozendict(a=1), frozendict(a=1) == f)
print(f == {'a': 1}, {'a': 1} == f)
class D(dict): pass
print(f == D(a=1), D(a=1) == f)
`,
		"ordering": `
fd = frozendict(a=1)
for op in ['<', '<=', '>', '>=']:
    try:
        eval(f"fd {op} fd")
        print(op, "no error")
    except TypeError as e:
        print(op, type(e).__name__, e)
`,
		"values_compared": `
fd = frozendict(a=[1])
print(fd == {'a': [1]}, fd == {'a': [2]})
nan = float('nan')
print(frozendict(a=nan) == frozendict(a=nan))
print(frozendict(a=1) == {'a': 1.0})
`,
	})
}

func TestFrozenDictOr(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"types": `
fd = frozendict(a=1)
d = {'b': 2}
print(repr(fd | d), type(fd | d).__name__)
print(repr(d | fd), type(d | fd).__name__)
print(repr(fd | fd), type(fd | fd).__name__)
print(repr(fd | frozendict(b=2)))
print(repr(frozendict() | frozendict()))
`,
		"identity": `
fd = frozendict(a=1)
fe = frozendict()
print((fd | fe) is fd)
print((fe | fd) is fd)
print((fe | fe) is fe)
print((fd | {}) is fd, repr(fd | {}))
print(({} | fd) is fd, repr({} | fd))
`,
		"subclass": `
class F(frozendict): pass
f = F(a=1)
print(type(f | f).__name__)
print(type(f | {'b': 2}).__name__)
print(repr(f | {'a': 9}))
print((F() | frozendict()) is not None, type(F() | frozendict()).__name__)
fd = frozendict()
print((frozendict() | F()).__class__.__name__)
`,
		"overwrite": `
print(repr(frozendict(a=1) | {'a': 2}))
print(repr({'a': 2} | frozendict(a=1)))
`,
		"inplace": `
fd = frozendict(a=1)
fd2 = fd
fd |= {'b': 2}
print(repr(fd), fd is fd2)
x = {'a': 1}
x |= frozendict(b=2)
print(repr(x), type(x).__name__)
`,
		"errors": `
fd = frozendict(a=1)
for expr in ["fd | 1", "1 | fd", "fd | [('b', 2)]", "fd | 'ab'"]:
    try:
        eval(expr)
        print(expr, "no error")
    except TypeError as e:
        print(expr, type(e).__name__, e)
`,
	})
}

func TestFrozenDictCopyFromkeys(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"copy": `
fd = frozendict(a=1)
print(fd.copy() is fd)
class F(frozendict): pass
f = F(a=1)
c = f.copy()
print(c is f, type(c).__name__, repr(c))
`,
		"fromkeys": `
print(repr(frozendict.fromkeys(['a', 'b'])))
print(repr(frozendict.fromkeys(['a'], 0)))
print(repr(frozendict.fromkeys('ab')))
print(repr(frozendict.fromkeys({'x': 1})))
print(repr(frozendict.fromkeys(frozendict(x=1))))
print(repr(frozendict.fromkeys({'a', 'b'})))
print(repr(frozendict.fromkeys(frozenset(['a']))))
print(repr(frozendict.fromkeys(iter(['a']))))
print(type(frozendict.fromkeys(['a'])).__name__)
`,
		"fromkeys_subclass": `
class F(frozendict): pass
g = F.fromkeys(['a'], 1)
print(type(g).__name__, repr(g))
`,
		"fromkeys_errors": `
try:
    frozendict.fromkeys(1)
except TypeError as e:
    print(type(e).__name__, e)
try:
    frozendict.fromkeys([[1]])
except TypeError as e:
    print(type(e).__name__, e)
`,
	})
}

func TestFrozenDictViews(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"basic": `
fd = frozendict(a=1, b=2)
print(repr(fd.keys()), repr(fd.items()), repr(fd.values()))
print(type(fd.keys()).__name__, type(fd.items()).__name__, type(fd.values()).__name__)
print(len(fd.keys()), len(fd.items()), len(fd.values()))
print(list(fd.keys()), list(fd.items()), list(fd.values()))
print(list(reversed(fd.keys())), list(reversed(fd.items())), list(reversed(fd.values())))
print('a' in fd.keys(), ('a', 1) in fd.items(), 1 in fd.values())
`,
		"setops": `
fd = frozendict(a=1, b=2)
d = {'a': 1, 'c': 3}
print(sorted(fd.keys() & d.keys()))
print(sorted(fd.keys() | d.keys()))
print(sorted(fd.keys() - d.keys()))
print(sorted(fd.keys() ^ d.keys()))
print(fd.items() & frozendict(a=1).items())
print(fd.keys() == {'a', 'b'}, fd.keys() == {'a'})
print(fd.keys() < {'a', 'b', 'c'}, fd.keys() <= {'a', 'b'})
`,
		"mapping_attr": `
fd = frozendict(a=1)
m = fd.keys().mapping
print(type(m).__name__, repr(m))
print(m['a'], len(m))
try:
    m['b'] = 2
except TypeError as e:
    print(type(e).__name__, e)
`,
		"iterators": `
fd = frozendict(a=1, b=2)
it = iter(fd)
print(type(it).__name__)
print(next(it), next(it))
try:
    next(it)
except StopIteration:
    print("stopped")
print(type(iter(fd.keys())).__name__, type(iter(fd.items())).__name__, type(iter(fd.values())).__name__)
import operator
print(operator.length_hint(iter(fd)))
print(operator.length_hint(iter(fd.keys())))
`,
	})
}

func TestFrozenDictMutationRefused(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"item_access": `
fd = frozendict(a=1)
try:
    fd['a'] = 2
except TypeError as e:
    print("set:", e)
try:
    del fd['a']
except TypeError as e:
    print("del:", e)
`,
		"methods_absent": `
fd = frozendict(a=1)
for name in ['pop', 'popitem', 'clear', 'setdefault', 'update']:
    try:
        getattr(fd, name)
        print(name, "present")
    except AttributeError as e:
        print(name, e)
`,
		"dict_descriptors": `
fd = frozendict(a=1)
for expr in [
    "dict.update(fd, b=2)",
    "dict.__setitem__(fd, 'b', 2)",
    "dict.setdefault(fd, 'b', 2)",
    "dict.pop(fd, 'a')",
    "dict.clear(fd)",
    "dict.popitem(fd)",
    "dict.__delitem__(fd, 'a')",
]:
    try:
        eval(expr)
        print(expr, "no error")
    except TypeError as e:
        print(expr, e)
print(fd)
`,
	})
}

func TestFrozenDictSubclass(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"basic": `
class F(frozendict): pass
f = F(a=1)
print(isinstance(f, frozendict), isinstance(f, dict))
print(issubclass(F, frozendict), issubclass(F, dict))
print(type(f).__mro__[1].__name__)
f.attr = 1
print(f.attr)
`,
		"init_new": `
class G(frozendict):
    def __new__(cls, *args, **kwargs):
        print("new", cls.__name__)
        return super().__new__(cls, *args, **kwargs)
    def __init__(self, *args, **kwargs):
        print("init")
        super().__init__()
g = G({'a': 1})
print(repr(g))
`,
		"override_methods": `
class H(frozendict):
    def keys(self):
        return ['custom']
h = H(a=1)
print(h.keys(), list(h))
print(repr(h), len(h), h['a'], h.get('a'))
`,
		"eq_hash_override": `
class E(frozendict):
    def __eq__(self, other):
        return False
    def __hash__(self):
        return 42
e = E(a=1)
print(e == e, hash(e))
class U(frozendict):
    def __eq__(self, other):
        return True
u = U(a=1)
try:
    hash(u)
    print("hash ok")
except TypeError as ex:
    print("hash:", ex)
`,
	})
}

func TestFrozenDictPickle(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"roundtrip": `
import pickle
fd = frozendict(a=1, b=(2, 3))
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    try:
        s = pickle.dumps(fd, protocol=proto)
        back = pickle.loads(s)
        print(proto, type(back).__name__, back == fd, repr(back))
    except Exception as e:
        print(proto, type(e).__name__, e)
`,
		"subclass": `
import pickle
class F(frozendict): pass
f = F(a=1)
try:
    s = pickle.dumps(f)
    back = pickle.loads(s)
    print(type(back).__name__, repr(back), back == f)
except Exception as e:
    print(type(e).__name__, e)
`,
		"getnewargs": `
fd = frozendict(a=1)
print(fd.__getnewargs__())
print(type(fd.__getnewargs__()).__name__)
`,
		"copy_module": `
import copy
fd = frozendict(a=1)
c = copy.deepcopy(fd)
print(type(c).__name__, c == fd)
class F(frozendict): pass
f = F(a=1)
print(type(copy.deepcopy(f)).__name__)
`,
	})
}

func TestFrozenDictMisc(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"builtin_registration": `
import builtins
print('frozendict' in dir(builtins))
print(builtins.frozendict is frozendict)
print(frozendict.__module__, frozendict.__qualname__)
print(type(frozendict).__name__)
`,
		"sizeof": `
print(frozendict().__sizeof__() > 0)
print({}.__sizeof__() == frozendict().__sizeof__() - 8 or "sizes differ")
d1 = {'a': 1}
f1 = frozendict(a=1)
print(f1.__sizeof__() - d1.__sizeof__())
`,
		"class_getitem": `
a = frozendict[int, str]
print(a)
print(type(a).__name__)
`,
		"get": `
fd = frozendict(a=1)
print(fd.get('a'), fd.get('z'), fd.get('z', 9))
try:
    fd.get()
except TypeError as e:
    print(type(e).__name__, e)
try:
    fd.get('a', 1, 2)
except TypeError as e:
    print(type(e).__name__, e)
`,
		"unhashable_lookup": `
fd = frozendict(a=1)
for expr in ["fd.get([])", "fd[[]]", "[] in fd", "fd.get({})"]:
    try:
        eval(expr)
        print(expr, "no error")
    except TypeError as e:
        print(expr, e)
`,
		"contains": `
fd = frozendict(a=1)
print('a' in fd, 'z' in fd, 1 in fd)
print('a' not in fd)
`,
		"iter_order": `
fd = frozendict()
for i in range(20):
    fd = fd | {str(i): i}
print(list(fd) == [str(i) for i in range(20)])
print(list(reversed(fd)) == [str(i) for i in range(19, -1, -1)])
`,
		"match": `
fd = frozendict(a=1)
match fd:
    case frozendict():
        print("matched")
    case _:
        print("no")
match {'a': 1}:
    case frozendict():
        print("dict matched?")
    case _:
        print("dict no")
`,
		"isinstance_drill": `
print(type(frozendict).__name__)
print(frozendict.__bases__)
print(frozendict.__name__, frozendict.__qualname__)
fd = frozendict()
print(type(fd).__module__)
`,
	})
}

// TestFrozenDictStdlibCases runs the frozendict cases of CPython 3.15.3's
// Lib/test/test_dict.py and mapping_tests.py, as a plain script.
func TestFrozenDictStdlibCases(t *testing.T) {
	src, err := os.ReadFile("testdata/frozendict_cases.py")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython315(t, string(src))
}

func TestFrozenDictEdgeCases(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"view_equality": `
fd = frozendict(a=1)
d = {'a': 1}
print(fd.keys() == d.keys(), fd.keys() == fd.keys())
print(fd.items() == d.items())
print(fd.values() == d.values())
print(type(fd.keys()).__name__, type(fd.values()).__name__, type(fd.items()).__name__)
print(d.keys() == fd.keys(), d.items() == fd.items())
`,
		"view_setops": `
fd = frozendict(a=1)
print(fd.keys() - set(), fd.keys() | {'b'}, fd.keys() & {'a'})
print(fd.keys() ^ {'z'})
print(fd.items() < fd.items(), fd.keys() <= fd.keys())
print(({'a': 1}.keys() | fd.keys()) == {'a'})
`,
		"view_repr_iter": `
fd = frozendict(a=1)
print(str(fd.keys()), str(fd.items()), str(fd.values()))
print(list(reversed(fd)), list(iter(fd)))
print(list(reversed(fd.keys())), list(reversed(fd.values())), list(reversed(fd.items())))
`,
		"nested_repr": `
n = frozendict(x=frozendict(y=2))
print(repr(n))
`,
		"sizeof_attrs": `
import sys
fd = frozendict(a=1)
d = dict(a=1)
print(fd.__sizeof__() == d.__sizeof__() + 8, fd.__sizeof__() > 0)
e = frozendict()
print(e.__sizeof__() > 0)
print(sorted(n for n in dir(fd) if not n.startswith('_')))
print(hasattr(fd, '__dict__'))
try:
    fd.x = 1
    print("attr set?!")
except AttributeError as ex:
    print("attr err:", ex)
try:
    del fd.x
except AttributeError as ex:
    print("del err:", ex)
`,
		"hash_edges": `
fd = frozendict(a=[1, 2])
print(repr(fd))
try:
    hash(fd)
    print("hashed?!")
except TypeError as e:
    print("hash err:", e)
try:
    frozendict({[1]: 2})
    print("constructed?!")
except TypeError as e:
    print("ctor err:", e)
h1 = hash(frozendict(a=1, b=2))
h2 = hash(frozendict(b=2, a=1))
print("order-independent:", h1 == h2)
print("hash eq:", hash(frozendict(x=1)) == hash(frozendict(x=1)))
fd2 = frozendict(x=frozendict(y=[1]))
try:
    hash(fd2)
except TypeError as e:
    print("nested err:", e)
try:
    frozendict([[[1], 2]])
    print("constructed?!")
except TypeError as e:
    print("pairs err:", e)
try:
    frozendict.fromkeys([[1]])
    print("fromkeys?!")
except TypeError as e:
    print("fromkeys err:", e)
`,
		"copy_independence": `
fd = frozendict(a=1, b=2)
d = dict(fd)
d["c"] = 3
print(repr(fd), sorted(d))
fd2 = frozendict(d)
print(type(fd2).__name__, sorted(fd2))
d["d"] = 4
print(sorted(fd2))
c = fd.copy()
print(c is fd, type(c).__name__)
class sub(frozendict): pass
s = sub(a=1)
sc = s.copy()
print(type(sc).__name__, sc is s)
print(type(frozendict.fromkeys([1,2])).__name__, type(sub.fromkeys([1,2])).__name__, type(dict.fromkeys([1])).__name__)
`,
		"subclass_ops": `
class fdsub(frozendict): pass
fd = frozendict(a=1)
d = {'a': 1}
s = fdsub(a=1)
print(s == fd, fd == s, type(s).__name__)
print(hash(s) == hash(fd))
print(type(s | d).__name__, type(d | s).__name__, type(s | fd).__name__, type(fd | s).__name__)
print(repr(s | d), repr(d | s))
`,
	})
}

// TestFrozenDictFastPaths runs frozendicts through the hot loops that
// specialize subscript, contains and len, whose read fast paths admit an
// exact frozendict, and checks the results against CPython 3.15.
func TestFrozenDictFastPaths(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"hot_subscr": `
fd = frozendict({i: i * 2 for i in range(40)})
s = 0
for rep in range(300):
    for i in range(40):
        s += fd[i]
print(s)
`,
		"hot_subscr_str": `
fd = frozendict(aa=1, bb=2, cc=3)
keys = ["aa", "bb", "cc", "missing"]
s = 0
for rep in range(300):
    for k in keys:
        try:
            s += fd[k]
        except KeyError:
            s -= 1
print(s)
`,
		"hot_contains": `
fd = frozendict({i: i for i in range(40)})
c = 0
for rep in range(300):
    for i in range(50):
        if i in fd:
            c += 1
        if i not in fd:
            c -= 1
print(c)
`,
		"hot_len_truth": `
fd = frozendict(a=1)
empty = frozendict()
t = 0
for rep in range(2000):
    t += len(fd)
    if fd:
        t += 1
    if not empty:
        t -= 1
    if len(empty) == 0:
        t += 2
print(t)
`,
		"pickle_protocols": `
import pickle
fd = frozendict(x=5)
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    try:
        r = pickle.loads(pickle.dumps(fd, protocol=proto))
        print("plain", proto, type(r).__name__, repr(r), r == fd, r is fd)
    except Exception as e:
        print("plain", proto, type(e).__name__, str(e).splitlines()[0])
class fdsub(frozendict):
    pass
s = fdsub(a=1)
try:
    pickle.dumps(s, protocol=4)
    print("sub", "no-error")
except Exception as e:
    print("sub", type(e).__name__, str(e).splitlines()[0])
print(fd.__getnewargs__())
`,
		"eval_globals_hot": `
env = frozendict(x=10, y=20, z=30)
src = "x + y * z"
total = 0
for rep in range(500):
    total += eval(src, env)
print(total)
print(eval("len([x for x in (1,2)])", env))
`,
		"exec_readonly_globals": `
env = frozendict(a=1)
out = []
for rep in range(300):
    try:
        exec("b = 2", env)
        out.append("no-error")
    except TypeError as e:
        out.append(str(e))
print(len(out), len(set(out)), sorted(set(out)))
print("b" in env, len(env))
g = {}
exec("c = 5", g)
print(g["c"])
`,
		"missing_subclass": `
class fdmissing(frozendict):
    def __missing__(self, key):
        return "M" + str(key)
fm = fdmissing(a=1)
out = []
for rep in range(300):
    out.append(fm["a"])
    out.append(fm["zz"])
print(out[0], out[-1], len(set(out)))
print(fm.get("zz", "g"), fm.get("a", "g"))
`,
	})
}

// TestFrozenDictNeverMutated warms the write fast paths on real dicts and
// then turns them on frozendicts of the same shape: every attempt must
// raise the TypeError of the generic path, and the frozendict must be
// unchanged.
func TestFrozenDictNeverMutated(t *testing.T) {
	frozendictDiff315(t, map[string]string{
		"store_subscr_hot": `
d = {"aa": 1}
for rep in range(300):
    d["aa"] = rep
fd = frozendict(aa=1)
errs = []
for rep in range(300):
    try:
        fd["aa"] = rep
    except TypeError as e:
        errs.append(str(e))
print(len(errs), errs[0] if errs else "NO ERROR", fd["aa"])
print(len(set(errs)))
`,
		"store_new_key_hot": `
d = {"aa": 1}
for rep in range(300):
    d["k" + str(rep % 3)] = rep
fd = frozendict(aa=1)
errs = []
for rep in range(300):
    try:
        fd["k0"] = rep
    except TypeError as e:
                errs.append(str(e))
print(len(errs), fd.get("k0", "absent"), len(fd))
`,
		"del_subscr_hot": `
d = {"aa": 1, "bb": 2}
for rep in range(200):
    d["tmp"] = rep
    del d["tmp"]
fd = frozendict(aa=1)
errs = []
for rep in range(300):
    try:
        del fd["aa"]
    except TypeError as e:
        errs.append(str(e))
print(len(errs), errs[0] if errs else "NO ERROR", len(fd))
`,
		"method_mutations": `
fd = frozendict(a=1, b=2)
for name in ["pop", "popitem", "clear", "update", "setdefault"]:
    try:
        getattr(fd, name)
    except AttributeError as e:
        print(name, "AttributeError")
        continue
    try:
        if name in ("pop",):
            getattr(fd, name)("a")
        elif name == "popitem" or name == "clear":
            getattr(fd, name)()
        else:
            getattr(fd, name)({"x": 1})
        print(name, "NO ERROR")
    except TypeError as e:
        print(name, "TypeError:", e)
print(len(fd), sorted(fd))
`,
		"ior_hot": `
d = {"a": 1}
for rep in range(300):
    d |= {"b": rep}
fd = frozendict(a=1)
try:
    fd |= {"b": 2}
    print("NO ERROR", repr(fd))
except TypeError as e:
    print("TypeError:", e)
`,
	})
}
