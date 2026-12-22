package vm

import (
	"reflect"
	"testing"
)

// gcWalkPrelude defines walk, which returns the objects that
// gc.get_referents reaches from its arguments, and parts, objects of the
// types whose Go structs have pointers to more than Python objects, with one
// referent that get_referents must give.
const gcWalkPrelude = `
import gc
def walk(*roots):
    todo, seen = list(roots), {}
    while todo:
        x = todo.pop()
        if id(x) not in seen:
            seen[id(x)] = x
            todo += gc.get_referents(x)
    return seen.values()
def f(*args): pass
def parts():
    import _pickle, _random, _sqlite3, _sre, _ssl, _struct, _thread, io, itertools, pyexpat, re
    import xml.etree.ElementTree as E
    p = pyexpat.ParserCreate(); p.StartElementHandler = f
    yield p, f
    yield p.ExternalEntityParserCreate(None), f
    t = E.TreeBuilder(element_factory=f)
    yield t, f
    yield E.XMLParser(target=t), t
    e = E.Element('a', {'b': 'c'}); s = E.SubElement(e, 'd')
    yield e, s
    yield iter(e), None
    c = _sqlite3.connect(':memory:'); c.row_factory = f
    yield c, f
    c = _sqlite3.connect(':memory:'); c.set_trace_callback(f)
    yield c, f
    yield c.execute('select 1'), c
    x = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER); x.sni_callback = f
    yield x, f
    yield x._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), True), x
    b = io.BytesIO()
    k = _pickle.Pickler(b); k.dump([]); yield k, None
    k = _pickle.Unpickler(b); k.persistent_load = f; yield k, None
    yield _struct.iter_unpack('b', b'ab'), None
    l = _thread.RLock(); l.acquire(); yield l, None
    l = _thread._local(); l.x = 1; yield l, None
    yield itertools.tee([1])[0], None
    yield itertools.groupby([1], f), f
    yield itertools.accumulate([1], f), f
    yield re.compile('a').scanner('a'), None
    yield io.TextIOWrapper(b), b
    yield io.StringIO('a'), None
    yield memoryview(b'a'), None
`

// TestGetReferentsOfParts checks that gc.get_referents of an object whose Go
// struct refers to the state of its module, or to its interpreter, gives the
// referents of the object and no more.
func TestGetReferentsOfParts(t *testing.T) {
	stdout, stderr, _ := runOrochi(gcWalkPrelude + `
n = 0
for o, want in parts():
    n += 1
    refs = gc.get_referents(o)
    if want is not None and not any(r is want for r in refs): print(type(o), 'lacks', want)
    if len(refs) > 30: print(type(o), len(refs))
print(n)
`)
	if want := "23\n"; stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestGetReferentsSubinterpreter checks that the objects of a subinterpreter
// are not among those that gc.get_referents reaches in the main interpreter,
// nor the other way around.
func TestGetReferentsSubinterpreter(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import _interpreters
src = r'''` + gcWalkPrelude + `
def other(name):
    import builtins, sys
    objs = walk(*[o for o, _ in parts()], gc, sys, builtins, sys.modules)
    return len(objs) > 5000, [type(x) for x in objs if type(x).__name__ == name]
'''
exec(src)
class OfMain: pass
keep_main = [OfMain()]
i = _interpreters.create()
def run(code):
    e = _interpreters.exec(i, code)
    if e is not None: print(e.formatted, e.errdisplay)
run(src + "class OfSub: pass\nkeep_sub = [OfSub()]\n")
print(other('OfSub'), len(other('OfMain')[1]))
run("print(other('OfMain'), len(other('OfSub')[1]), flush=True)")
print(other('OfSub'))
_interpreters.destroy(i)
`)
	if want := "(True, []) 1\n(True, []) 1\n(True, [])\n"; stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestGetReferentsLongDeque asks for the referents of a deque of many blocks
// with a small limit of the stack: the scan took a call for each block.
func TestGetReferentsLongDeque(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 16<<20, `
import collections, gc
for args in ((), (range(3),), (range(64),), (range(65),), (range(200), 130)):
    d = collections.deque(*args)
    d.extendleft('ab'); d.pop()
    r = gc.get_referents(d)
    print(r[0], r[1:] == list(d))
print(len(gc.get_referents(collections.deque(range(2000000)))))
class D(collections.deque): pass
print(gc.get_referents(D('ab'))[-2:], gc.get_referents(iter(D('ab')))[-1])
`)
	want := "<class 'collections.deque'> True\n<class 'collections.deque'> True\n<class 'collections.deque'> True\n" +
		"<class 'collections.deque'> True\n<class 'collections.deque'> True\n2000001\n['a', 'b'] D(['a', 'b'])\n"
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestGetReferentsRunningGenerator asks for the referents of a generator
// while it runs, from the calls of its frame.
func TestGetReferentsRunningGenerator(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import gc
class C:
    def __enter__(self): return self
    def __exit__(self, *args): look()
    def __iter__(self): look(); return iter([1, 2])
    def __index__(self): look(); return 1
    def __add__(self, other): look(); return self
def look(*args, **kwargs):
    for r in gc.get_referents(g): kinds.add(type(r).__name__); repr(type(r)); id(r)
    return args
kinds = set()
def gen(a, *b, k=5):
    x = [1, 2, 3]
    for i in range(3):
        for j, y in enumerate(x):
            for z in zip(x, C()):
                with C() as c:
                    try:
                        yield [look(i, j), f'{look(k=1)}', {look(): c + x}, x[C()], (*look(1), *C()), {**{'a': look()}}]
                        1 / look
                    except TypeError:
                        look()
                        yield from look(1, 2)
                    finally: look()
g = gen(1, 2, 3)
for _ in g: look()
print(sorted(kinds - {'C', 'NoneType', 'TypeError', 'cell', 'code', 'dict', 'enumerate', 'frame', 'function', 'generator', 'int',
    'list', 'list_iterator', 'range_iterator', 'str', 'tuple', 'tuple_iterator', 'type', 'zip'}), 'zip' in kinds)
`)
	if want := "[] True\n"; stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestReflectFollow checks the structs that the scan of gc.get_referents
// enters: they have no pointers to other structs than Python objects and
// each other, except the listed ones, which the scan does not follow.
func TestReflectFollow(t *testing.T) {
	left := map[string]bool{"vm.sqliteCallbackContext.state": true}
	for typ := range gcReflectFollow {
		for i := range typ.NumField() {
			f := typ.Field(i)
			ft := f.Type
			for ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array {
				ft = ft.Elem()
			}
			switch ft.Kind() {
			case reflect.Interface, reflect.Map, reflect.UnsafePointer:
			case reflect.Pointer:
				if isPythonObjectStruct(ft.Elem()) || gcReflectFollow[ft.Elem()] {
					continue
				}
			default:
				continue
			}
			if name := typ.String() + "." + f.Name; !left[name] {
				t.Errorf("%s is a %v", name, f.Type)
			}
		}
	}
}
