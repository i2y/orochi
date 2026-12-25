package vm

import (
	"bytes"
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The tests of this file check that interpreters share nothing that one of
// them changes once the static types are ready: the state of the static
// types and the objects that every interpreter reaches (DESIGN.md, "The Go
// embedding API"). TestStaticStateUnchanged needs no threads; the
// interpreters of TestInterpretersInParallel run at once, for `go test
// -race`.

// staticStateWorkload touches, from Python, what interpreters could change in
// objects that they share: it imports every built-in module, and for every
// static type it hashes, weakly references and asks the __qualname__ of the
// values of the type's dict, sets an attribute on those that take one, and
// hashes the type's __mro__; it also traces a call and uses the modules
// whose initialization fills in static types.
const staticStateWorkload = `
import sys, weakref
for name in sys.builtin_module_names:
    try:
        __import__(name)
    except Exception:
        pass
import decimal, ast, queue, hashlib, threading, codecs
seen = set()
todo = [object]
static = []
while todo:
    t = todo.pop()
    if t in seen:
        continue
    seen.add(t)
    try:
        todo.extend(type.__subclasses__(t))
    except TypeError:
        pass
    if t.__flags__ & (1 << 8): # Py_TPFLAGS_IMMUTABLETYPE: the static types
        static.append(t)
for t in static:
    hash(t.__mro__)
    hash(t.__bases__)
    for k, v in list(vars(t).items()):
        try:
            hash(v)
        except Exception:
            pass
        getattr(v, '__qualname__', None)
        try:
            weakref.ref(v)
        except TypeError:
            pass
        if hasattr(v, '__dict__') and not isinstance(v, type):
            try:
                v.orochi_test_attribute = 1
            except Exception:
                pass
for s in ('', b'', (), b'a', 'a'):
    hash(s)
lines = []
def tracer(frame, event, arg):
    lines.append(event)
    return tracer
def traced():
    return 1
sys.settrace(tracer)
traced()
sys.settrace(None)
assert 'call' in lines
decimal.Decimal(1) / decimal.Decimal(7)
ast.parse('x = 1')
queue.SimpleQueue().put(1)
hashlib.blake2b(b'x').hexdigest()
codecs.decode(codecs.encode('日本', 'shift_jis'), 'shift_jis')
codecs.getincrementalencoder('iso2022_jp')().encode('日')
`

// runIsolatedProgram starts an interpreter with the isolated configuration,
// runs src in its __main__ module, finalizes it and returns an error that
// holds the output when src raised.
func runIsolatedProgram(src string) (err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s\n%s", r, debug.Stack(), out.String())
		}
	}()
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		return fmt.Errorf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, out.String())
	}
	rc := PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if Py_FinalizeEx(ts) < 0 {
		return fmt.Errorf("finalization failed\n%s", out.String())
	}
	if rc != 0 {
		return fmt.Errorf("the program raised\n%s", out.String())
	}
	return nil
}

// sharedStateSnapshot describes the static types and the objects they reach:
// for each, a key and the fields that nothing may change after start-up.
func sharedStateSnapshot() map[string]string {
	snap := make(map[string]string)
	seen := make(map[*Object]bool)
	var visit func(v Value)
	visit = func(v Value) {
		if v.O == nil || seen[v.O] {
			return
		}
		seen[v.O] = true
		tp := Py_TYPE(v)
		key := fmt.Sprintf("%s object %p", tp.TpName, v.O)
		switch {
		case PyType_Check(v):
			t := asType(v)
			if t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN == 0 {
				return
			}
			key = "type " + t.TpName
			d := t.TpDict
			desc := fmt.Sprintf("flags=%#x tag=%d used=%d dict=%p", t.TpFlags, t.TpVersionTag, t.tpVersionsUsed, d)
			if d != nil {
				desc += fmt.Sprintf(" version=%d len=%d keys=%p", d.maVersion, d.maUsed, d.maKeys)
			}
			desc += fmt.Sprintf(" suites=%p slots=%x shared=%t", t.TypeSlots, *t.pointers(), t.TypeSlots.shared)
			snap[key] = desc
			if t.TpMro != nil {
				visit(t.TpMro.value())
			}
			if t.TpBases != nil {
				visit(t.TpBases.value())
			}
			if d != nil {
				var pos int
				var k, val Value
				for PyDict_Next(d.value(), &pos, &k, &val) {
					visit(k)
					visit(val)
				}
			}
		case PyUnicode_Check(v):
			s := asStr(v)
			snap[key] = fmt.Sprintf("hash=%d interned=%d cat=%d", s.hash, s.interned, s.cat)
		case PyBytes_Check(v):
			snap[key] = fmt.Sprintf("hash=%d", cast[PyBytesObject](v.O).obShash)
		case PyTuple_Check(v):
			tu := asTuple(v)
			snap[key] = fmt.Sprintf("hash=%d", tu.obHash)
			for _, item := range tu.ObItem {
				visit(item)
			}
		case tp == &PyMethodDescr_Type || tp == &PyClassMethodDescr_Type || tp == &PyMemberDescr_Type ||
			tp == &PyGetSetDescr_Type || tp == &PyWrapperDescr_Type:
			snap[key] = fmt.Sprintf("qualname=%p", asDescr(v).dQualname)
		case tp == &PyCFunction_Type || tp == &PyCMethod_Type:
			f := cast[PyCFunctionObject](v.O)
			snap[key] = fmt.Sprintf("weakrefs=%p", f.mWeakreflist)
		case tp == &PyStaticMethod_Type:
			sm := cast[staticmethod](v.O)
			desc := fmt.Sprintf("dict=%p", sm.smDict)
			if sm.smDict != nil {
				desc += fmt.Sprintf(" len=%d", sm.smDict.maUsed)
			}
			snap[key] = desc
			visit(sm.smCallable)
		}
	}
	for _, t := range staticTypes {
		visit(typeValue(t))
	}
	visit(unicode_empty.value())
	visit(Value{O: &emptyBytes.Object})
	visit(emptyTuple.value())
	for _, c := range characters {
		visit(Value{O: &c.Object})
	}
	for _, s := range latin1 {
		visit(s.value())
	}
	return snap
}

// diffSharedState returns what changed between before and after, as
// categories: a static type and the fields of it that changed, or the type
// of a shared object and the fields that changed, with how many objects.
func diffSharedState(before, after map[string]string) []string {
	counts := make(map[string]int)
	for k, a := range after {
		b, ok := before[k]
		if ok && a == b {
			continue
		}
		what := k
		if i := strings.Index(k, " object "); i >= 0 {
			what = k[:i]
		}
		if !ok {
			counts[what+": new"]++
			continue
		}
		bf, af := strings.Fields(b), strings.Fields(a)
		var changed []string
		for i := range af {
			if i >= len(bf) || bf[i] != af[i] {
				changed = append(changed, strings.SplitN(af[i], "=", 2)[0])
			}
		}
		counts[what+": "+strings.Join(changed, ",")]++
	}
	var diffs []string
	for c, n := range counts {
		diffs = append(diffs, fmt.Sprintf("%s (%d)", c, n))
	}
	sort.Strings(diffs)
	return diffs
}

// TestStaticStateUnchanged checks that what interpreters share stays as the
// static types' readying left it while two interpreters, one after the
// other, run staticStateWorkload. It runs in a child process of the test
// binary, so that the snapshot is taken before any module was imported.
func TestStaticStateUnchanged(t *testing.T) {
	if os.Getenv("OROCHI_STATIC_STATE_CHILD") != "" {
		staticStateChild(t)
		return
	}
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestStaticStateUnchanged$", "-test.v")
	cmd.Env = append(os.Environ(), "OROCHI_STATIC_STATE_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestStaticStateUnchanged") {
		t.Fatalf("child: %v\n%s", err, out)
	}
}

func staticStateChild(t *testing.T) {
	initStaticTypes()
	before := sharedStateSnapshot()
	for i := 1; i <= 2; i++ {
		if err := runIsolatedProgram(staticStateWorkload); err != nil {
			t.Fatalf("interpreter %d: %v", i, err)
		}
		diffs := diffSharedState(before, sharedStateSnapshot())
		for _, d := range diffs {
			t.Errorf("interpreter %d changed shared state: %s", i, d)
		}
		if len(diffs) != 0 {
			return
		}
	}
}

// TestStaticTypeDictsPerInterpreter checks that each interpreter has its
// own dicts of the static types, as in CPython: what one interpreter does
// to the objects of a static type's __dict__ another does not see.
func TestStaticTypeDictsPerInterpreter(t *testing.T) {
	first := `
import weakref, pickle
sm = str.__dict__['maketrans']
sm.orochi_attribute = 1
assert str.__dict__['maketrans'].orochi_attribute == 1
r = weakref.ref(int.__new__)
assert r() is int.__new__
assert vars(int)['__add__'] is int.__dict__['__add__']
class C:
    pass
c = C()
c.x = 1
assert pickle.loads(pickle.dumps(c)).x == 1
assert C().__reduce_ex__(2)[0].__name__ == '__newobj__'
`
	second := `
assert not hasattr(str.__dict__['maketrans'], 'orochi_attribute')
import weakref
assert weakref.getweakrefcount(int.__new__) == 0
`
	if err := runIsolatedProgram(first); err != nil {
		t.Fatal(err)
	}
	if err := runIsolatedProgram(second); err != nil {
		t.Fatal(err)
	}
}

// parallelWorkload is what the interpreters of TestInterpretersInParallel
// run, after staticStateWorkload: threads, a computation, the import
// system and the codecs.
const parallelWorkload = `
import threading, json, re, collections, dataclasses, enum, pickle, io, zlib
def work(n, res):
    acc = 0
    for i in range(n):
        acc += hash(str(i)) & 0xff
    res.append(acc)
res = []
ts = [threading.Thread(target=work, args=(2000, res)) for _ in range(3)]
for t in ts:
    t.start()
for t in ts:
    t.join()
assert len(res) == 3
@dataclasses.dataclass
class P:
    x: int
    y: int = 0
class E(enum.Enum):
    A = 1
ps = [P(i, i * 2) for i in range(100)]
assert pickle.loads(pickle.dumps(ps))[3] == P(3, 6)
assert json.loads(json.dumps({'a': [1, 2.5, None]}))['a'][1] == 2.5
assert re.sub(r'(a)(b)?', r'\1x', 'abac') == 'axaxc'
assert collections.Counter('abracadabra')['a'] == 5
assert zlib.decompress(zlib.compress(b'x' * 1000)) == b'x' * 1000
x = 0
for i in range(20000):
    x += i * i % 7
`

// TestInterpretersInParallel runs interpreters at once on goroutines, each
// with its own GIL, several rounds each. Under -race it finds the state
// that interpreters share and write.
func TestInterpretersInParallel(t *testing.T) {
	n, rounds := 4, 2
	if testing.Short() {
		n, rounds = 2, 1
	}
	var wg sync.WaitGroup
	errs := make(chan error, n*rounds)
	for g := 0; g < n; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				if err := runIsolatedProgram(staticStateWorkload + parallelWorkload); err != nil {
					errs <- fmt.Errorf("interpreter %d, round %d: %v", g, r, err)
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// rawTypeDictWorkload changes the dicts of a heap class and of a static
// type through gc.get_referents while it uses their caches.
const rawTypeDictWorkload = `
import gc
def raw(t):
    return [r for r in gc.get_referents(t.__dict__) if type(r) is dict][0]
class B:
    x = 'b'
class C(B):
    pass
def get(o):
    return o.x
def bl(i):
    return i.bit_length() + len(i.zz)
di, db = raw(int), raw(B)
for n in range(300):
    di['zz'] = 'z' * (n % 7)
    db['x'] = str(n)
    assert get(C()) == str(n)
    bl(n)
    if n % 50 == 0:
        del db['x']
        gc.collect()
        db['x'] = 'b'
`

// TestTypeDictRawWritesInParallel runs interpreters at once that change
// their dicts of a static type and of heap classes, while others read the
// static types: under -race it finds shared state that the changes write.
func TestTypeDictRawWritesInParallel(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			src := rawTypeDictWorkload
			if g%2 == 1 {
				src = parallelWorkload
			}
			if err := runIsolatedProgram(src); err != nil {
				errs <- fmt.Errorf("interpreter %d: %v", g, err)
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestTypeDictRawWritesShareNothing checks that an interpreter that
// changes its dicts of the static types changes no shared state.
func TestTypeDictRawWritesShareNothing(t *testing.T) {
	if os.Getenv("OROCHI_RAW_TYPE_DICT_CHILD") != "" {
		initStaticTypes()
		before := sharedStateSnapshot()
		if err := runIsolatedProgram(rawTypeDictWorkload); err != nil {
			t.Fatal(err)
		}
		for _, d := range diffSharedState(before, sharedStateSnapshot()) {
			t.Errorf("changed shared state: %s", d)
		}
		return
	}
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestTypeDictRawWritesShareNothing$", "-test.v")
	cmd.Env = append(os.Environ(), "OROCHI_RAW_TYPE_DICT_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestTypeDictRawWritesShareNothing") {
		t.Fatalf("child: %v\n%s", err, out)
	}
}
