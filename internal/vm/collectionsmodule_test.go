package vm

// Tests of collectionsmodule.go: Python programs that use the _collections
// module run with orochi and with CPython 3.14, whose outputs must be the
// same.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// collectionsStartupImports reports whether the start-up installs the
// import system, so that a program run by runOrochi imports what the
// programs of these tests import.
var collectionsStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _collections, _weakref, gc, copyreg\n")
	return status == 0
})

// checkCollectionsProgram runs src, which imports _collections, with
// orochi and with CPython 3.14 and fails the test when their standard
// output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the modules that the programs import in sys.modules
// itself (the built-in modules _collections, _weakref and gc, and copyreg,
// which object.__getstate__ imports, run from CPython's Lib/copyreg.py),
// and runs src as the -c command runs it; once the start-up imports them,
// the test is checkSameAsCPython's.
func checkCollectionsProgram(t *testing.T, src string) {
	t.Helper()
	if collectionsStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runCollectionsProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runCollectionsProgram runs src in the __main__ module of a new
// interpreter whose sys.modules has _collections, _weakref, gc and copyreg
// (see checkCollectionsProgram), and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runCollectionsProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	copyreg, err := os.ReadFile(filepath.Join("..", "..", "third_party", "cpython-src", "Lib", "copyreg.py"))
	if err != nil {
		t.Fatal(err)
	}
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_collections", PyInit__collections},
			{"_weakref", PyInit__weakref},
			{"gc", PyInit_gc},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		mod := PyImport_AddModuleRef(ts, "copyreg")
		if mod.IsNULL() {
			failure = "copyreg: " + formatExceptionForPanic(ts)
			return
		}
		d := PyModule_GetDict(ts, mod)
		if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 ||
			PyRun_StringFlags(ts, copyreg, Py_file_input, d, d, nil).IsNULL() {
			failure = "copyreg: " + formatExceptionForPanic(ts)
			return
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// collectionsPrelude imports the module and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises,
// with the addresses in reprs masked (" at 0x?").
const collectionsPrelude = `import _collections
from _collections import deque, defaultdict, _count_elements, _tuplegetter

def mask(s):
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

SIZES = (0, 1, 63, 64, 65, 200)
`

// TestCollectionsModule compares the module, its types and their
// attributes, docstrings and text signatures.
func TestCollectionsModule(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
print(_collections.__name__, repr(_collections.__doc__))
# orochi: OrderedDict (Objects/odictobject.c) is not translated yet.
print([n for n in dir(_collections) if n != 'OrderedDict'])
it_type = type(iter(deque()))
rit_type = type(reversed(deque()))
print(it_type is _collections._deque_iterator, rit_type is _collections._deque_reverse_iterator)
for tp in (deque, defaultdict, it_type, rit_type, _tuplegetter):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    # orochi: the types are static types (see collectionsmodule.go), whose
    # dicts lack the __module__ and the __getattribute__ (of the
    # Py_tp_getattro slot) of CPython's heap types.
    print(sorted(k for k in tp.__dict__ if k not in ('__doc__', '__module__', '__getattribute__')))
print(deque.__hash__, defaultdict.__hash__)
for name in sorted(k for k in deque.__dict__ if not k.startswith('__') or k in ('__copy__', '__reduce__', '__sizeof__', '__reversed__', '__class_getitem__')):
    m = getattr(deque, name)
    print(name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
for name in ('__missing__', 'copy', '__copy__', '__reduce__', '__class_getitem__', 'default_factory'):
    m = defaultdict.__dict__[name]
    print(name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
for name in ('__length_hint__', '__reduce__'):
    m = it_type.__dict__[name]
    print(name, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
    print(rit_type.__dict__[name].__doc__ == m.__doc__)
print(repr(_tuplegetter.__reduce__.__doc__), _tuplegetter.__dict__['__doc__'])
print(repr(_count_elements.__doc__), repr(_count_elements.__text_signature__))
print(deque[int], defaultdict[str, int], deque.__class_getitem__.__doc__)
print(deque.__init__.__doc__, deque.__new__.__doc__)
show('deque.maxlen = 3', lambda: setattr(deque, 'maxlen', 3))
show('deque.x = 3', lambda: setattr(deque, 'x', 3))
show('defaultdict.x = 3', lambda: setattr(defaultdict, 'x', 3))
show('it_type()', lambda: it_type())
show('subclass it_type', lambda: type('X', (it_type,), {}))
show('subclass _tuplegetter', lambda: type('X', (_tuplegetter,), {}))
class D(deque): pass
class DD(defaultdict): pass
print(D.__mro__, DD.__mro__, D.__weakrefoffset__)
`)
}

// TestCollectionsDequeBlocks compares deques of lengths across the
// boundaries of their blocks: indexing, appends and pops at both ends,
// item assignment and deletion, reverse, count and their sizes in memory.
func TestCollectionsDequeBlocks(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
def delitem(d, i):
    del d[i]

def setitem(d, i, v):
    d[i] = v

for n in SIZES:
    d = deque(range(n))
    print(n, len(d), d.__sizeof__(), list(d), bool(d))
    print([d[i] for i in range(n)] == list(range(n)), [d[-i] for i in range(1, n + 1)])
    show('d[n]', lambda: d[n])
    show('d[-n-1]', lambda: d[-n - 1])
    e = deque()
    sizes = []
    for i in range(n):
        e.appendleft(i)
        sizes.append(e.__sizeof__())
    print('appendleft', list(e), sizes[-3:], e.__sizeof__())
    e = deque()
    for i in range(n):
        e.append(i)
    print('append', list(e), e.__sizeof__())
    e = deque(range(n))
    out = []
    while e:
        out.append(e.pop())
        if e:
            out.append(e.popleft())
    print('pops', out, e.__sizeof__(), len(e))
    show('pop empty', e.pop)
    show('popleft empty', e.popleft)
    e.append('a')
    print('re-centered', e, e.__sizeof__())
    e = deque(range(n))
    while e:
        e.popleft()
    print('popleft all', e.__sizeof__())
    e = deque(range(n))
    for i in range(n):
        e[i] = -e[i]
    print('setitem', list(e))
    if n:
        e[-1] = 'last'
        e[-n] = 'first'
        print(e[0], e[-1], e[n // 2])
    show('d[n] = 1', lambda: setitem(e, n, 1))
    show('d[-n-1] = 1', lambda: setitem(e, -n - 1, 1))
    e = deque(range(n))
    for i in sorted({0, n // 2, n - 1, 63, 64, 65}, reverse=True):
        if 0 <= i < len(e):
            delitem(e, i)
    print('delitem', list(e), e.__sizeof__())
    show('del d[len]', lambda: delitem(e, len(e)))
    show('del d[-len-1]', lambda: delitem(e, -len(e) - 1))
    e = deque(range(n))
    e.reverse()
    print('reverse', list(e))
    e = deque(i % 7 for i in range(n))
    print('count', [e.count(v) for v in range(8)], [v in e for v in (0, 6, 7, 'a')])
    e.clear()
    print('clear', e, len(e), e.__sizeof__())
    e.extend(range(3))
    print('after clear', e, e.__sizeof__())

d = deque(range(10))
show('d["a"]', lambda: d['a'])
show('d[1:2]', lambda: d[1:2])
show('d[1.0]', lambda: d[1.0])
show('d[True]', lambda: d[True])
show('d[2**63]', lambda: d[2**63])
show('d[-2**63]', lambda: d[-2**63])
show('d["a"] = 1', lambda: setitem(d, 'a', 1))
show('del d["a"]', lambda: delitem(d, 'a'))
show('del d[1:2]', lambda: delitem(d, slice(1, 2)))
show('d.count()', lambda: d.count())
show('d.count(1, 2)', lambda: d.count(1, 2))
show('d.reverse(1)', lambda: d.reverse(1))
show('d.pop(1)', lambda: d.pop(1))
show('d.clear(1)', lambda: d.clear(1))
print(len(d), d.__len__(), 3 in d, d.__contains__(11), d.__getitem__(2))
`)
}

// TestCollectionsDequeRotate compares rotations of deques across their
// blocks, and long runs of random operations on a deque with the same
// operations on a list.
func TestCollectionsDequeRotate(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
for n in SIZES:
    for k in sorted({-2 * n - 3, -n - 1, -n, -n + 1, -n // 2, -65, -64, -63, -33, -32, -1, 0, 1, 31, 32, 63, 64, 65, n // 2, n - 1, n, n + 1, 2 * n + 3}):
        d = deque(range(n))
        d.rotate(k)
        l = list(range(n))
        if n:
            j = k % n
            if j:
                l = l[-j:] + l[:-j]
        ok = list(d) == l
        size = d.__sizeof__()
        d.append('r')
        d.appendleft('l')
        ends = (d[0], d[1] if len(d) > 2 else None, d[-2] if len(d) > 2 else None, d[-1])
        d.pop()
        d.popleft()
        print('rotate', n, k, ok, size, ends, list(reversed(d)) == l[::-1], d.__sizeof__())
    d = deque(range(n))
    d.rotate()
    print('rotate()', list(d)[:3], d.__sizeof__())
    for start in (1, 30, 63):
        d = deque(range(n + start))
        for _ in range(start):
            d.popleft()
        d.rotate(n // 3 + 1)
        d.rotate(-(n // 2) - 1)
        print('offset', start, list(d), d.__sizeof__())

d = deque(range(10))
show('rotate("a")', lambda: d.rotate('a'))
show('rotate(1.0)', lambda: d.rotate(1.0))
show('rotate(1, 2)', lambda: d.rotate(1, 2))
show('rotate(n=1)', lambda: d.rotate(n=1))
show('rotate(2**63)', lambda: d.rotate(2**63))
show('rotate(True)', lambda: d.rotate(True))
print(d)
d.rotate(-2**62)
print(d)

seed = 2024
def rnd(m):
    global seed
    seed = (seed * 1103515245 + 12345) % 2147483648
    return (seed >> 8) % m

def run(steps, limit):
    d = deque()
    model = []
    for step in range(steps):
        op = rnd(10)
        if limit and len(model) > limit:
            op = 2 + rnd(2)
        if op == 0:
            v = rnd(1000)
            d.append(v)
            model.append(v)
        elif op == 1:
            v = rnd(1000)
            d.appendleft(v)
            model.insert(0, v)
        elif op == 2:
            if model:
                assert d.pop() == model.pop()
        elif op == 3:
            if model:
                assert d.popleft() == model.pop(0)
        elif op == 4:
            k = rnd(300) - 150
            d.rotate(k)
            if model:
                j = k % len(model)
                if j:
                    model[:] = model[-j:] + model[:-j]
        elif op == 5:
            items = [rnd(1000) for _ in range(rnd(100))]
            d.extend(items)
            model.extend(items)
        elif op == 6:
            items = [rnd(1000) for _ in range(rnd(100))]
            d.extendleft(items)
            model[:0] = items[::-1]
        elif op == 7:
            i = rnd(len(model) + 1)
            v = rnd(1000)
            d.insert(i, v)
            model.insert(i, v)
        elif op == 8:
            if model:
                i = rnd(len(model))
                del d[i]
                del model[i]
        else:
            if model:
                i = rnd(len(model))
                assert d[i] == model[i]
                assert d[-1 - i] == model[-1 - i]
                d[i] = model[i] = rnd(1000)
        if step % 100 == 99:
            print(step, len(d), d.__sizeof__(), list(d) == model, sum(d) % 9973)

run(3000, 0)
run(3000, 200)
`)
}

// TestCollectionsDequeIndexInsertRemove compares index (with start and
// stop), insert and remove across the blocks, and their errors.
func TestCollectionsDequeIndexInsertRemove(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
for n in SIZES:
    d = deque(range(n))
    marks = sorted({0, n // 2, n - 1, 62, 63, 64, 65, 66, 127, 128, 129, 199})
    # (w, not v: orochi's compiler loses the global v of the lambdas below
    # after a comprehension over v at module level.)
    print('index', [d.index(w) if 0 <= w < n else None for w in marks])
    for start, stop in ((0, n), (1, n), (-5, n), (60, 70), (63, 64), (64, 66), (65, 200), (128, 199),
                        (-1000, 1000), (10, 5), (n, n + 1), (-n, -1), (0, -n), (2**62, 2**63 - 1),
                        (-2**63, 2**62)):
        res = []
        for v in marks:
            try:
                res.append(d.index(v, start, stop))
            except ValueError as e:
                res.append(str(e))
        print('index', n, start, stop, res)
    for start in (0, 63, 64, 65, -1, -64, 2**62):
        show('index(n - 1, %d)' % start, lambda: d.index(n - 1, start))
    for i in sorted({-n - 1, -n, -n + 1, -65, -64, -63, -1, 0, 1, 63, 64, 65, n - 1, n, n + 1}):
        e = deque(range(n))
        e.insert(i, 'x')
        l = list(range(n))
        l.insert(i, 'x')
        print('insert', n, i, list(e) == l, e.index('x'), e.__sizeof__())
    e = deque(range(n))
    for v in (0, n // 2, n - 1, 63, 64, 65, -1):
        show('remove(%d)' % v, lambda: e.remove(v))
    print('removed', list(e), e.__sizeof__())

d = deque([1, 2, 3, 1])
show('index()', lambda: d.index())
show('index(1, 2, 3, 4)', lambda: d.index(1, 2, 3, 4))
show('index(1, "a")', lambda: d.index(1, 'a'))
show('index(1, None)', lambda: d.index(1, None))
show('index(1, 0, None)', lambda: d.index(1, 0, None))
show('index(1, 1.0)', lambda: d.index(1, 1.0))
show('index(1, start=1)', lambda: d.index(1, start=1))
show('index(1, 1)', lambda: d.index(1, 1))
show('index(1, 2**100)', lambda: d.index(1, 2**100))
show('index(1, -2**100)', lambda: d.index(1, -2**100))
show('index(5)', lambda: d.index(5))
show('insert(1)', lambda: d.insert(1))
show('insert()', lambda: d.insert())
show('insert("a", 1)', lambda: d.insert('a', 1))
show('insert(2**63, 1)', lambda: d.insert(2**63, 1))
show('insert(1, 2, 3)', lambda: d.insert(1, 2, 3))
show('remove(5)', lambda: d.remove(5))
show('remove()', lambda: d.remove())
show('remove(1)', lambda: d.remove(1))
print(d)
d = deque([1, 2, 3], maxlen=3)
show('insert full', lambda: d.insert(1, 'x'))
d = deque(maxlen=0)
show('insert maxlen 0', lambda: d.insert(0, 'x'))
d = deque([1, 2], maxlen=3)
d.insert(5, 'end')
print(d)

class Eq:
    def __init__(self, v, log):
        self.v = v
        self.log = log
    def __eq__(self, other):
        self.log.append(other)
        return self.v == other
log = []
d = deque(range(70))
print(d.index(Eq(66, log)), log[-3:], len(log))
log.clear()
print(d.index(Eq(66, log), 64), log)
log.clear()
show('index Eq(3) from 64', lambda: d.index(Eq(3, log), 64, 68))
print(log)
log.clear()
print(d.count(Eq(65, log)), len(log))
d.remove(Eq(64, log))
print(len(d), 64 in d, 65 in d)
`)
}

// TestCollectionsDequeMaxlen compares bounded deques: trimming on both
// sides, maxlen 0, and the errors of maxlen.
func TestCollectionsDequeMaxlen(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
d = deque(range(10), maxlen=5)
print(d, d.maxlen, d.__sizeof__())
d.append(10)
print(d)
d.appendleft(-1)
print(d)
d.extend(range(3))
print(d)
d.extendleft('abc')
print(d)
d.extend(range(100, 200))
print(d, d.__sizeof__())
d.extendleft(range(100, 200))
print(d, d.__sizeof__())
for n in (63, 64, 65, 129):
    d = deque(range(200), maxlen=n)
    print(n, d[0], d[-1], len(d), d.__sizeof__())
    sizes = []
    for i in range(150):
        d.appendleft(-i)
        sizes.append(d.__sizeof__())
    print(d[0], d[-1], len(d), sizes[::10])
    for i in range(150):
        d.append(i)
        sizes.append(d.__sizeof__())
    print(d[0], d[-1], len(d), sizes[150::10])
    d.rotate(n // 2)
    print(d[0], d[-1], d.__sizeof__())
d = deque(maxlen=0)
d.append(1)
d.appendleft(2)
d.extend([1, 2])
d.extendleft(iter([1]))
d += [5]
print(d, d.maxlen, d.__sizeof__())
d = deque([1, 2, 3], 2)
print(d, d.maxlen)
d = deque([1, 2, 3], maxlen=None)
print(d, d.maxlen)
d = deque([1, 2, 3], True)
print(d, d.maxlen)
show('maxlen=-1', lambda: deque(maxlen=-1))
show('maxlen="a"', lambda: deque(maxlen='a'))
show('maxlen=1.5', lambda: deque(maxlen=1.5))
show('maxlen=2**63', lambda: deque(maxlen=2**63))
show('maxlen=-2**63-1', lambda: deque(maxlen=-2**63 - 1))
print(deque(maxlen=2**63 - 1).maxlen)
d = deque()
show('d.maxlen = 3', lambda: setattr(d, 'maxlen', 3))
show('del d.maxlen', lambda: delattr(d, 'maxlen'))
d = deque([1, 2, 3])
d.__init__('ab', 1)
print(d, d.maxlen)
d.__init__()
print(d, d.maxlen)
d.__init__(range(70), maxlen=66)
print(d, d.maxlen, d.__sizeof__())
d.__init__(maxlen=3)
print(d, d.maxlen)
show('init maxlen -1', lambda: d.__init__([1], -1))
print(d, d.maxlen)
`)
}

// TestCollectionsDequeExtend compares extend, extendleft and += with
// other iterables, with the deque itself, and with errors.
func TestCollectionsDequeExtend(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
for n in SIZES:
    d = deque(range(n))
    d.extend(d)
    print('extend self', n, list(d) == list(range(n)) * 2, d.__sizeof__())
    d = deque(range(n))
    d.extendleft(d)
    print('extendleft self', n, list(d) == list(range(n - 1, -1, -1)) + list(range(n)), d.__sizeof__())
    d = deque(range(n))
    d += d
    print('iadd self', n, len(d), d.__sizeof__())
    d = deque()
    d.extend(range(n))
    print('extend empty', n, d.__sizeof__())
    d = deque()
    d.extendleft(range(n))
    print('extendleft empty', n, list(d)[:3], d.__sizeof__())
d = deque(range(3), maxlen=4)
d.extend(d)
print(d)
d = deque(range(3), maxlen=4)
d.extendleft(d)
print(d)
d = deque([1])
d += 'ab'
print(d)
d += (x for x in range(3))
print(d)
e = d.__iadd__([9])
print(e is d, d)
d.extend({'k': 1})
d.extendleft(b'xy')
print(d)

def gen():
    yield 1
    yield 2
    raise ValueError('stop')

d = deque()
show('extend raising', lambda: d.extend(gen()))
print(d)
show('extendleft raising', lambda: d.extendleft(gen()))
print(d)
d = deque(maxlen=0)
show('extend raising maxlen 0', lambda: d.extend(gen()))
d = deque()
show('extend(5)', lambda: d.extend(5))
show('extendleft(5)', lambda: d.extendleft(5))
show('d += 5', lambda: d.__iadd__(5))
show('extend()', lambda: d.extend())
show('extend(1, 2)', lambda: d.extend([1], [2]))

class StopEarly:
    def __iter__(self):
        return self
    def __next__(self):
        raise StopIteration
d.extend(StopEarly())
print(d)

class Grow:
    def __init__(self, d):
        self.d = d
        self.n = 0
    def __iter__(self):
        return self
    def __next__(self):
        self.n += 1
        if self.n > 3:
            raise StopIteration
        self.d.appendleft('g')
        return self.n
d = deque([0])
d.extend(Grow(d))
print(d)
`)
}

// TestCollectionsDequeMutation compares the errors of deques mutated
// while they are iterated or searched.
func TestCollectionsDequeMutation(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
d = deque(range(5))
def loop():
    for x in d:
        d.append(x)
show('append in for', loop)
print(d)
d = deque(range(70))
def loop2():
    for x in reversed(d):
        d.pop()
show('pop in reversed', loop2)
print(len(d))
d = deque(range(70))
it = iter(d)
print(next(it), it.__length_hint__())
d.append(1)
show('next after append', lambda: next(it))
print(it.__length_hint__())
show('next again', lambda: next(it))
d = deque(range(70))
it = iter(d)
d[0] = 'set'
print(next(it), 'item assignment does not count')
d = deque([1])
it = iter(d)
next(it)
d.append(2)
show('forward exhausted, mutated', lambda: next(it))
d = deque([1])
it = reversed(d)
next(it)
d.append(2)
show('reverse exhausted, mutated', lambda: next(it))
d = deque(range(70))
it = reversed(d)
d.rotate(1)
show('reverse after rotate', lambda: next(it))
d = deque(range(5))
it = iter(d)
d.rotate(0)
show('after rotate(0)', lambda: next(it))
it = iter(d)
d.rotate(5)
show('after rotate(len)', lambda: next(it))
d = deque([1])
it = iter(d)
d.rotate(3)
print(next(it), 'rotate of a deque of one item')
d = deque(range(5))
it = iter(d)
d.reverse()
print(next(it), 'reverse does not count')
d = deque([1])
it = iter(d)
d.clear()
show('after clear', lambda: next(it))
d = deque()
it = iter(d)
d.clear()
show('clear of an empty deque', lambda: next(it))
d = deque([1, 2])
it = iter(d)
d *= 1
print(next(it), 'd *= 1')
d *= 2
show('after d *= 2', lambda: next(it))
d = deque([1, 2])
it = iter(d)
d.__init__()
show('after __init__', lambda: next(it))

class Mut:
    def __init__(self, d, action):
        self.d = d
        self.action = action
    def __eq__(self, other):
        self.action(self.d)
        return False

for name, action in (('append', lambda d: d.append(0)), ('pop', lambda d: d.pop()),
                     ('clear', lambda d: d.clear()), ('setitem', lambda d: d.__setitem__(0, 0)),
                     ('rotate', lambda d: d.rotate(1))):
    d = deque(range(3))
    show('count ' + name, lambda: d.count(Mut(d, action)))
    d = deque(range(3))
    show('index ' + name, lambda: d.index(Mut(d, action)))
    d = deque(range(3))
    show('remove ' + name, lambda: d.remove(Mut(d, action)))
    d = deque(range(3))
    show('contains ' + name, lambda: Mut(d, action) in d)
    d = deque(range(3))
    show('== ' + name, lambda: d == deque([Mut(d, action)] * 3))

class Bad:
    def __eq__(self, other):
        raise ValueError('bad eq')
d = deque([1, 2, 3])
show('count raising', lambda: d.count(Bad()))
show('index raising', lambda: d.index(Bad()))
show('remove raising', lambda: d.remove(Bad()))
show('contains raising', lambda: Bad() in d)
print(d)

class Clearing:
    def __eq__(self, other):
        d.clear()
        return True
d = deque([1, 2, 3])
show('remove clearing, true', lambda: d.remove(Clearing()))
print(d)
`)
}

// TestCollectionsDequeRepr compares the reprs of deques, of their
// subclasses and of recursive deques.
func TestCollectionsDequeRepr(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
print(repr(deque()), repr(deque([1, 'a', None, 2.5])), repr(deque(range(3), maxlen=5)), str(deque('ab', 0)))
d = deque()
d.append(d)
print(repr(d))
d = deque([1])
d.append([d, (d,)])
print(repr(d))
d = deque(maxlen=3)
d.append(d)
print(repr(d))
class Sub(deque):
    pass
print(repr(Sub([1, 2])), repr(Sub([1], 3)))
e = Sub()
e.append(e)
e.append(deque([e]))
print(repr(e))
class Named(deque):
    def __repr__(self):
        return 'Named!' + deque.__repr__(self)
n = Named([1])
n.append(n)
print(repr(n), repr(deque([n])))

class R:
    def __repr__(self):
        raise ValueError('repr fails')
d = deque([R()])
show('repr raising', lambda: repr(d))
d.pop()
d.append(d)
print(repr(d))
print(repr(deque(range(70))))
`)
}

// TestCollectionsDequeCompare compares the rich comparisons of deques and
// their hash.
func TestCollectionsDequeCompare(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
pairs = [([], []), ([1], []), ([], [1]), ([1, 2], [1, 3]), ([1, 3], [1, 2]), ([1, 2], [1, 2, 3]),
         (list(range(65)), list(range(65))), (list(range(64)) + [1], list(range(65))),
         (list(range(64)) + [100], list(range(65))), (['a'], ['b']), ([(1, 2)], [(1, 3)])]
for a, b in pairs:
    x, y = deque(a), deque(b)
    print([x < y, x <= y, x == y, x != y, x > y, x >= y], [a < b, a <= b, a == b, a != b, a > b, a >= b])
d = deque([1])
print(d == d, d != d, d <= d, d < d, d >= d, d > d)
nan = float('nan')
print(deque([nan]) == deque([nan]), deque([nan]) != deque([nan]))
print(deque() == [], deque() != [], deque([1]) == (1,), [] == deque())
show('deque < list', lambda: deque() < [])
show('list <= deque', lambda: [] <= deque())
show('deque > 1', lambda: deque() > 1)
show('deque(["a"]) < deque([1])', lambda: deque(['a']) < deque([1]))
print(deque(['a']) == deque([1]), deque([1]) == deque([1.0]), deque([1, 2]) < deque([1, 2.5]))

class Bad:
    def __eq__(self, other):
        raise ValueError('bad eq')
    def __lt__(self, other):
        raise TypeError('bad lt')
show('== raising', lambda: deque([Bad()]) == deque([1]))
show('< raising', lambda: deque([1, Bad()]) < deque([1, 2]))
b = Bad()
print(deque([b]) == deque([b]), deque([b]) <= deque([b]))
class Sub(deque):
    pass
print(Sub([1]) == deque([1]), deque([1]) == Sub([1]), Sub([1]) < deque([2]), Sub([1], 3) == deque([1]))
show('hash(deque())', lambda: hash(deque()))
show('hash(Sub())', lambda: hash(Sub()))
print(deque.__hash__ is None, deque().__eq__([]), deque().__lt__(()))
`)
}

// TestCollectionsDequeCopyReduce compares copy, __copy__, __reduce__,
// concatenation, repetition, __init__'s arguments and __new__.
func TestCollectionsDequeCopyReduce(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
for n in SIZES:
    d = deque(range(n))
    c = d.copy()
    print('copy', n, c == d, c is d, c.maxlen, c.__sizeof__(), d.__copy__() == d)
    d = deque(range(n), maxlen=n + 1)
    c = d.copy()
    c.append('x')
    print('copy maxlen', n, len(c), c.maxlen, c[0] if c else None, d.__sizeof__(), c.__sizeof__())
class Sub(deque):
    pass
s = Sub(range(5), 7)
c = s.copy()
print(type(c).__name__, c, c.maxlen)
s = Sub(range(5))
c = s.__copy__()
print(type(c).__name__, c, c.maxlen)
s = Sub([1, 2], 2**33 + 5)
c = s.copy()
print(type(c).__name__, c, c.maxlen)
s = Sub([1], 2**31)
show('copy maxlen 2**31', lambda: s.copy())
s = Sub([1], 2**32 - 1)
show('copy maxlen 2**32-1', lambda: s.copy())

class Odd(deque):
    ret = None
    def __new__(cls, *args, **kwargs):
        if cls.ret is not None:
            return cls.ret
        return deque.__new__(cls)
o = Odd([1, 2])
Odd.ret = 5
show('copy non-deque', o.copy)
show('Odd + deque', lambda: o + deque())
show('Odd * 2', lambda: o * 2)
Odd.ret = deque([7])
show('copy plain deque', o.copy)

class Init(deque):
    def __init__(self, a, b):
        deque.__init__(self, a)
i = Init([1], 2)
show('copy with other __init__', i.copy)

print(deque([1]) + deque([2, 3]), deque([1], maxlen=2) + deque([2, 3]), deque() + deque())
print(type(Sub([1]) + deque([2])).__name__, type(deque([1]) + Sub([2])).__name__)
show('deque + list', lambda: deque() + [])
show('list + deque', lambda: [] + deque())
show('deque + Sub', lambda: deque([1]) + Sub([2]))
for n in (0, 1, 2, 3, 65):
    for k in (-1, 0, 1, 2, 3):
        e = deque(range(n)) * k
        print('mul', n, k, list(e) == list(range(n)) * k, e.__sizeof__())
d = deque([1])
d *= 70
print(len(d), d.__sizeof__(), d[63], d[64])
d = deque([1], maxlen=5)
d *= 70
print(d)
d = deque([1, 2], maxlen=5)
d *= 3
print(d)
d = deque([1, 2, 3], maxlen=5)
print(d * 3, 3 * d, d * 0, d * -5)
d = deque('ab')
d *= 0
print(d)
d = deque('ab')
d *= 1
print(d)
show('mul memory', lambda: deque([1, 2]) * (2**62))
show('mul too big', lambda: deque([1]) * 2**63)
show('mul str', lambda: deque() * 'a')
show('imul str', lambda: deque().__imul__('a'))
show('imul float', lambda: deque().__imul__(1.0))

print(mask(repr(deque([1, 2]).__reduce__())))
print(mask(repr(deque([1, 2], 3).__reduce__())))
print(mask(repr(deque([], 0).__reduce__())))
s = Sub([1])
s.x = 5
print(mask(repr(s.__reduce__())))
f, args, state, it = deque(range(70), 100).__reduce__()
e = f(*args)
e.extend(it)
print(e == deque(range(70)), e.maxlen, state)
print(mask(repr(Sub([1], 2).__reduce_ex__(2))))
class Slots(deque):
    __slots__ = ('a', 'b')
sl = Slots([1])
sl.a = 1
print(mask(repr(sl.__reduce__())))

show('deque(1)', lambda: deque(1))
show('deque([], 1, 2)', lambda: deque([], 1, 2))
show('deque(foo=1)', lambda: deque(foo=1))
show('deque(iterable=[1], maxlen=3)', lambda: deque(iterable=[1], maxlen=3))
show('deque(maxlen=3, iterable="ab")', lambda: deque(maxlen=3, iterable='ab'))
show('deque([1], iterable=[2])', lambda: deque([1], iterable=[2]))
show('deque([1], 2, maxlen=3)', lambda: deque([1], 2, maxlen=3))
show('deque.__new__(deque, 1, 2, x=3)', lambda: deque.__new__(deque, 1, 2, x=3))
show('deque.__new__(int)', lambda: deque.__new__(int))
show('deque.__new__(Sub)', lambda: deque.__new__(Sub))
show('deque.__init__(5)', lambda: deque.__init__(5))
show('deque.append(5, 1)', lambda: deque.append(5, 1))
show('deque.copy(Sub([3]))', lambda: deque.copy(Sub([3])))
`)
}

// TestCollectionsDequeIterators compares the forward and reverse
// iterators of deques: __length_hint__, __reduce__ and their constructors.
func TestCollectionsDequeIterators(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
it_type = _collections._deque_iterator
rit_type = _collections._deque_reverse_iterator
for n in SIZES:
    d = deque(range(n))
    it = iter(d)
    rit = reversed(d)
    print(n, it.__length_hint__(), rit.__length_hint__(), iter(it) is it, iter(rit) is rit)
    head = [next(it) for _ in range(min(n, 64))]
    rhead = [next(rit) for _ in range(min(n, 64))]
    print(it.__length_hint__(), rit.__length_hint__(), head[-2:], rhead[-2:])
    print(mask(repr(it.__reduce__())), mask(repr(rit.__reduce__())))
    f, args = it.__reduce__()
    print(type(f).__name__, args[0] is d, args[1], list(f(*args)) == list(it))
    f, args = rit.__reduce__()
    print(args[1], list(f(*args)) == list(rit))
    print(list(it), list(rit), it.__length_hint__(), rit.__length_hint__())
    print(mask(repr(it.__reduce__())), mask(repr(rit.__reduce__())))
    for i in (-5, 0, 1, 63, 64, 65, n - 1, n, n + 1, 1000):
        a = it_type(d, i)
        b = rit_type(d, i)
        print('new', n, i, a.__length_hint__(), b.__length_hint__(), list(a)[:2], list(b)[:2])
    print(list(it_type(d)) == list(d), list(rit_type(d)) == list(reversed(d)))
d = deque(range(3))
print(list(reversed(d)), list(d.__reversed__()), list(deque.__reversed__(d)))
show('it_type()', lambda: it_type())
show('it_type(5)', lambda: it_type(5))
show('it_type([1])', lambda: it_type([1]))
show('it_type(d, "a")', lambda: it_type(d, 'a'))
show('it_type(d, 1.5)', lambda: it_type(d, 1.5))
show('it_type(d, 2**63)', lambda: it_type(d, 2**63))
show('it_type(d, 1, 2)', lambda: it_type(d, 1, 2))
show('it_type(d, index=1)', lambda: list(it_type(d, index=1)))
show('rit_type(5)', lambda: rit_type(5))
show('rit_type(d, 1, 2)', lambda: rit_type(d, 1, 2))
show('it.__reduce__(1)', lambda: iter(d).__reduce__(1))
class Sub(deque):
    pass
s = Sub(range(4))
print(type(iter(s)).__name__, list(it_type(s, 1)), list(rit_type(s, 1)))
it = iter(d)
d.append(9)
show('next mutated', lambda: next(it))
print(it.__length_hint__(), mask(repr(it.__reduce__())))
d = deque(range(5))
it = iter(d)
next(it)
d.append(5)
show('it_type of a mutated deque', lambda: list(it_type(d, 2)))
show('list(it)', lambda: list(it))
`)
}

// TestCollectionsDefaultdict compares defaultdict: __missing__ with and
// without a factory, default_factory, repr, |, copy, __reduce__ and the
// arguments of __init__.
func TestCollectionsDefaultdict(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
d = defaultdict(list)
d['a'].append(1)
d['b']
print(d, d.default_factory, len(d), 'c' in d, d.get('c'), d)
d = defaultdict()
print(d, d.default_factory)
show('missing without factory', lambda: d['x'])
show('missing tuple key', lambda: d[(1, 2)])
try:
    d[(1, 2)]
except KeyError as e:
    print(e.args, repr(e))
show('missing None factory', lambda: defaultdict(None)[1])
show('__missing__', lambda: defaultdict(int).__missing__('k'))
show('__missing__ no factory', lambda: defaultdict().__missing__('k'))
show('__missing__()', lambda: defaultdict().__missing__())
d = defaultdict(lambda: 1 / 0)
show('factory raising', lambda: d['x'])
print(mask(repr(d)))
d = defaultdict(int)
d.default_factory = str
d['s']
del d.default_factory
print(d.default_factory, d)
show('missing after del', lambda: d['t'])
d.default_factory = 5
show('missing with non-callable', lambda: d['u'])
d = defaultdict()
def f():
    d['k'] = 'inner'
    return 'outer'
d.default_factory = f
print(d['k'], mask(repr(d)))
print(defaultdict(int, {'a': 1}, b=2), defaultdict(int, [('a', 1)]), defaultdict(None, a=1))
print(defaultdict(default_factory=list), defaultdict(default_factory=list).default_factory)
show('defaultdict(5)', lambda: defaultdict(5))
show('defaultdict("a")', lambda: defaultdict('a'))
show('defaultdict(list, 1)', lambda: defaultdict(list, 1))
show('defaultdict(list, {}, {})', lambda: defaultdict(list, {}, {}))
show('defaultdict.__init__(5)', lambda: defaultdict.__init__(5))
d = defaultdict(list, a=1)
d.__init__(int, b=2)
print(d)
d.__init__()
print(d)
print(repr(defaultdict(list)), repr(defaultdict(None, {1: 2})), repr(defaultdict(lambda: 0)).split(' at ')[0])

class sub(defaultdict):
    def __init__(self):
        self.default_factory = self._factory
    def _factory(self):
        return []
d = sub()
print(repr(d))
d = defaultdict()
d.default_factory = d.copy
print(mask(repr(d)))
d = defaultdict(list)
d['self'] = d
print(repr(d))
class R:
    def __repr__(self):
        raise ValueError('factory repr')
    def __call__(self):
        return 0
d = defaultdict(R())
show('repr raising factory', lambda: repr(d))
d = defaultdict(list, a=R())
show('repr raising value', lambda: repr(d))
class Missing(defaultdict):
    def __missing__(self, key):
        return 'missing:' + key
m = Missing(list)
print(m['x'], m, Missing.__mro__)
class Sub(defaultdict):
    pass
s = Sub(list, a=1)
print(repr(s), repr(s.copy()), type(s.copy()).__name__, s.copy().default_factory)

a = defaultdict(list, a=1)
b = {'b': 2}
for x, y in ((a, b), (b, a), (a, a), (a, defaultdict(int, c=3)), (Sub(list, s=1), b), (b, Sub(int, s=1))):
    r = x | y
    print(type(r).__name__, r, r.default_factory, r is x, r is y)
show('dd | list', lambda: defaultdict() | [1])
show('list | dd', lambda: [1] | defaultdict())
show('dd | 5', lambda: defaultdict() | 5)
d = defaultdict(list, a=1)
e = d
d |= {'b': 2}
print(d is e, d)
d |= [('c', 3)]
print(d)
show('dd |= 5', lambda: d.__ior__(5))
print(d.__or__([]), d.__ror__([]))

d = defaultdict(list, a=[1])
c = d.copy()
c['a'].append(2)
c['b']
print(c, d, type(c).__name__, c.default_factory is d.default_factory)
print(d.__copy__(), defaultdict().copy(), defaultdict().copy().default_factory)
print(mask(repr(defaultdict(list, a=1).__reduce__())))
print(mask(repr(defaultdict(None, a=1).__reduce__())))
print(mask(repr(defaultdict().__reduce__())))
f, args, state, listitems, items = defaultdict(int, x=1).__reduce__()
print(f, args, state, listitems, list(items))
print(defaultdict.fromkeys('ab'), type(defaultdict.fromkeys('ab')).__name__)
print(defaultdict(int, a=1) == {'a': 1}, {'a': 1} == defaultdict(list, a=1))
print(defaultdict[str, int], defaultdict.__class_getitem__(int))
d = defaultdict(int)
for ch in 'abracadabra':
    d[ch] += 1
print(d, sorted(d.items()))
d = defaultdict(set)
d['x'].add(1)
print(d.setdefault('y', 2), d.pop('x'), d.popitem(), d)
`)
}

// TestCollectionsCountElements compares _count_elements with dicts, dict
// subclasses (whose get or __setitem__ may be overridden) and other
// mappings.
func TestCollectionsCountElements(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
d = {}
print(_count_elements(d, 'abracadabra'), d)
d = {'a': 5}
_count_elements(d, 'aab')
print(d)
d = {'a': 1.5, 'b': True}
_count_elements(d, 'aabb')
print(d)
class C(dict):
    pass
c = C()
_count_elements(c, [1, 2, 1, (1,), 1.0])
print(c, type(c).__name__)
class S(dict):
    def __setitem__(self, k, v):
        print('set', k, v)
        dict.__setitem__(self, k, v)
s = S()
_count_elements(s, 'aba')
print(s)
class G(dict):
    def get(self, k, default=None):
        print('get', k, default)
        return dict.get(self, k, default)
g = G()
_count_elements(g, 'aba')
print(g)
class M:
    def __init__(self):
        self.d = {}
    def get(self, k, default):
        return self.d.get(k, default)
    def __setitem__(self, k, v):
        self.d[k] = v
m = M()
_count_elements(m, 'xyx')
print(m.d)
class Zero:
    def get(self, k, default):
        print('zero', default, type(default).__name__)
        return default
    def __setitem__(self, k, v):
        print('store', k, v)
_count_elements(Zero(), 'ab')
class NotZero(Zero):
    def get(self, k, default):
        return 0.0
_count_elements(NotZero(), 'ab')
show('unhashable', lambda: _count_elements({}, [[1]]))
show('unhashable, subclass', lambda: _count_elements(S(), [[1]]))
show('not iterable', lambda: _count_elements({}, 5))
show('no get', lambda: _count_elements(5, 'a'))
show('no setitem', lambda: _count_elements((), 'a'))
show('one arg', lambda: _count_elements({}))
show('three args', lambda: _count_elements({}, 'a', 'b'))
show('keywords', lambda: _count_elements(mapping={}, iterable='a'))
d = {'a': 'x'}
show('add str', lambda: _count_elements(d, 'a'))
print(d)
d = {'a': [1]}
show('add list', lambda: _count_elements(d, 'aa'))
print(d)

def gen():
    yield 'a'
    yield 'a'
    raise ValueError('stop')
d = {}
show('iterable raising', lambda: _count_elements(d, gen()))
print(d)
d = S()
show('iterable raising, subclass', lambda: _count_elements(d, gen()))
print(d)
class H:
    def __hash__(self):
        raise ValueError('hash fails')
show('hash raising', lambda: _count_elements({}, [H()]))
class Add:
    def __add__(self, other):
        raise TypeError('add fails')
d = {'a': Add()}
show('add raising', lambda: _count_elements(d, 'a'))

class Clearing:
    def __init__(self, d):
        self.d = d
    def __add__(self, other):
        self.d.clear()
        return 100
d = {}
d['k'] = Clearing(d)
_count_elements(d, ['k', 'k', 'j'])
print(d)
`)
}

// TestCollectionsTuplegetter compares _tuplegetter, the descriptor of
// namedtuple's fields, in a tuple subclass written as namedtuple writes
// one.
func TestCollectionsTuplegetter(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
class Point(tuple):
    __slots__ = ()
    x = _tuplegetter(0, 'Alias for field number 0')
    y = _tuplegetter(1, 'Alias for field number 1')
    z = _tuplegetter(5, 'out of range')
    def __new__(cls, x, y):
        return tuple.__new__(cls, (x, y))
p = Point(1, 2)
print(p.x, p.y, p, repr(Point.x), Point.x.__doc__, Point.__dict__['y'].__doc__)
show('p.z', lambda: p.z)
show('p.x = 5', lambda: setattr(p, 'x', 5))
show('del p.x', lambda: delattr(p, 'x'))
g = Point.x
print(g.__get__(p), g.__get__(p, Point), g.__get__(None, Point) is g)
show('get(None)', lambda: g.__get__(None))
show('get list', lambda: g.__get__([1, 2]))
show('get int', lambda: Point.y.__get__(5))
show('get no args', lambda: g.__get__())
show('get tuple', lambda: g.__get__((7, 8)))
show('set tuple', lambda: g.__set__((7, 8), 1))
show('delete tuple', lambda: g.__delete__((7, 8)))
print(g.__reduce__(), _tuplegetter(-1, None).__reduce__())
f, args = g.__reduce__()
h = f(*args)
print(repr(h), h.__doc__)
g2 = _tuplegetter(-1, 'last')
print(repr(g2))
show('negative index', lambda: g2.__get__((1, 2)))
show('huge index', lambda: _tuplegetter(2**62, 'd').__get__((1,)))
g2.__doc__ = 'changed'
print(g2.__doc__, repr(g2))
del g2.__doc__
print(g2.__doc__)
show('repr without doc', lambda: repr(g2))
show('reduce without doc', g2.__reduce__)
print(repr(_tuplegetter(3, [1, 2])), repr(_tuplegetter(True, 1)))
show('_tuplegetter()', lambda: _tuplegetter())
show('_tuplegetter(1)', lambda: _tuplegetter(1))
show('_tuplegetter(1, 2, 3)', lambda: _tuplegetter(1, 2, 3))
show('_tuplegetter("a", 1)', lambda: _tuplegetter('a', 1))
show('_tuplegetter(1.5, 1)', lambda: _tuplegetter(1.5, 1))
show('_tuplegetter(2**63, 1)', lambda: _tuplegetter(2**63, 1))
show('_tuplegetter(1, doc=2)', lambda: _tuplegetter(1, doc=2))
show('_tuplegetter(index=1, doc=2)', lambda: _tuplegetter(index=1, doc=2))
show('_tuplegetter.__new__(int, 1, 2)', lambda: _tuplegetter.__new__(int, 1, 2))
class Q(tuple):
    a = _tuplegetter(0, 'a')
print(Q((9,)).a, Q.a)
`)
}

// TestCollectionsDequeReferences compares when the items that deques
// drop (by pops, rotations, deletions, assignments, clear and trimming) are
// freed, through weak references to them. CPython frees an item when the
// deque drops its reference, orochi when the collector finds it
// unreachable: the program drops the items in functions that return (a
// frame that still runs may hold the values it discarded) and looks after
// gc.collect(). This checks that the Go code clears the slots of the
// blocks where C stops owning an item (see collectionsmodule.go).
func TestCollectionsDequeReferences(t *testing.T) {
	checkCollectionsProgram(t, collectionsPrelude+`
import _weakref, gc

class Obj:
    def __init__(self, i):
        self.i = i
    def __repr__(self):
        return 'Obj(%d)' % self.i

def filled(n, maxlen=None):
    d = deque(maxlen=maxlen)
    refs = []
    for i in range(n):
        o = Obj(i)
        refs.append(_weakref.ref(o))
        d.append(o)
    return d, refs

def freed(refs):
    return [i for i, r in enumerate(refs) if r() is None]

def drop(f, k):
    for _ in range(k):
        f()

def check(name, op, n=130, maxlen=None):
    d, refs = filled(n, maxlen)
    op(d)
    gc.collect()
    print(name, len(d), freed(refs))
    return d, refs

check('pop', lambda d: drop(d.pop, 70))
check('popleft', lambda d: drop(d.popleft, 70))
check('pop all', lambda d: drop(d.pop, 130))
check('popleft all', lambda d: drop(d.popleft, 130))
check('pop 1 of 1', lambda d: drop(d.pop, 1), n=1)
check('popleft 1 of 1', lambda d: drop(d.popleft, 1), n=1)
check('rotate 1, popleft', lambda d: (d.rotate(1), d.popleft()) and None, n=3)
check('rotate -1, pop', lambda d: (d.rotate(-1), d.pop()) and None, n=3)
check('rotate 37, popleft 40', lambda d: (d.rotate(37), drop(d.popleft, 40)) and None)
check('rotate -37, pop 40', lambda d: (d.rotate(-37), drop(d.pop, 40)) and None)
check('rotate 100, pop 30', lambda d: (d.rotate(100), drop(d.pop, 30)) and None)
check('clear', lambda d: d.clear())
check('d *= 0', lambda d: d.__imul__(0) and None)
check('__init__', lambda d: d.__init__())
check('del d[i]', lambda d: [d.__delitem__(i) for i in (100, 64, 63, 5, 0)] and None)
check('d[i] = None', lambda d: [d.__setitem__(i, None) for i in (0, 63, 64, 129)] and None)
check('remove', lambda d: d.remove(d[70]))
check('insert', lambda d: (d.insert(65, 'x'), d.remove('x')) and None)
check('maxlen append', lambda d: None, maxlen=10)
check('maxlen appendleft', lambda d: d.extendleft(range(5)), maxlen=10)
check('maxlen extend', lambda d: d.extend(range(70)), maxlen=100)
check('reverse', lambda d: d.reverse())
check('copy and drop', lambda d: d.copy() and None)

def iterators(d):
    it = iter(d)
    rit = reversed(d)
    drop(lambda: next(it), 1)
    drop(lambda: next(rit), 1)
    return it, rit

def iterating():
    d, refs = filled(130)
    its = iterators(d)
    d.clear()
    gc.collect()
    print('clear while iterated', freed(refs) == list(range(130)))
    return its
iterating()

d = deque()
r = _weakref.ref(d)
print(r() is d, _weakref.getweakrefcount(d))
class Sub(deque):
    pass
s = Sub()
print(_weakref.ref(s)() is s)
show('ref(defaultdict())', lambda: _weakref.ref(defaultdict()))
show('ref(iter(deque()))', lambda: _weakref.ref(iter(deque())))
show('ref(_tuplegetter(0, None))', lambda: _weakref.ref(_tuplegetter(0, None)))
class DD(defaultdict):
    pass
print(type(_weakref.ref(DD())).__name__)
print(Sub().__sizeof__(), Sub(range(100)).__sizeof__(), Sub.__basicsize__, DD.__basicsize__)
`)
}

// TestCollectionsNamedtuple compares collections.namedtuple, whose fields
// are _tuplegetters. It needs the collections package (Lib), so it runs
// once a program run by runOrochi can import collections.
func TestCollectionsNamedtuple(t *testing.T) {
	cpython(t)
	if out, errout, status := runOrochi("import collections\n"); status != 0 {
		lines := strings.Split(strings.TrimSpace(errout), "\n")
		t.Skipf("import collections does not work yet (status %d): %s%s", status, out, lines[len(lines)-1])
	}
	checkSameAsCPython(t, `import collections
P = collections.namedtuple('P', 'x y')
p = P(1, y=2)
print(p, p.x, p.y, P.x, P.x.__doc__, type(P.__dict__['x']), p._asdict(), p._replace(x=3))
print(P._fields, P._field_defaults, P(*range(2)) == (0, 1), P.__match_args__)
try:
    p.x = 5
except AttributeError as e:
    print(e)
Q = collections.namedtuple('Q', ['a', 'b'], defaults=[0])
print(Q(1), Q._field_defaults, Q.__new__.__defaults__)
d = collections.deque([1, 2, 3], maxlen=2)
c = collections.Counter('abracadabra')
print(d, c.most_common(2), collections.defaultdict(list))
`)
}
