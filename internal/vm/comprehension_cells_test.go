package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// capturedNames has the code whose comprehensions name their variable as an
// argument, or another variable, that a closure captures.
const capturedNames = `
import asyncio, sys
def function(x):
    g = lambda: x
    r = [x for x in 'ab']
    return x, g(), r
def condition(x):
    g = lambda: x
    return [x for x in range(5) if x % 2], {x: x for x in range(4) if x > 1}, {x for x in 'a'}, x, g()
def nested(x):
    g = lambda: x
    return [[x for x in range(x)] for x in range(3)], [(x, [x for x in 'a']) for x in 'bc'], x, g()
def two(x):
    g = lambda: x
    return [(x, y) for x in 'ab' for y in [x + x]], [x for y in 'ab' for x in y], x, g()
class C:
    def method(self):
        g = lambda: self
        r = [self for self in range(3)]
        return r, g() is self, type(self).__name__
    @classmethod
    def of_class(cls):
        g = lambda: cls
        return [cls for cls in 'ab'], g().__name__, __class__.__name__, super().__init_subclass__()
def default(x=[(lambda: x, x)[1] for x in (1, 2)]):
    h = lambda y, k=[(lambda: x, x)[1] for x in (3, 4)]: ([y for y in k], (lambda: y)(), x)
    return h(5), [x for x in 'a'], x
def own(x):
    r = [lambda: x for x in 'ab']
    return [f() for f in r], x
def both(x):
    g = lambda: x
    r = [lambda: x for x in 'ab']
    return [f() for f in r], x, g(), [x for x in 'c'], x
def raises(x):
    g = lambda: x
    try:
        [1 // x for x in (1, 0)]
    except ZeroDivisionError:
        y = x, g()
    x = 'new'
    return y, x, g()
def second(a, x, *, k=1, **more):
    g = lambda: (a, x, k)
    return [k for k in 'ab'], [x for x in 'cd'], [a for a in 'ef'], a, x, k, g()
def star(*x):
    g = lambda: x
    return [x for x in x], x, g()
def generator(x):
    g = lambda: x
    yield [x for x in 'ab']
    yield x, g()
    x = [x for x in [x]]
    yield x, g()
async def coroutine(x):
    g = lambda: x
    async def values():
        for y in 'ab':
            yield y
    r = [x async for x in values()], [x for x in 'c'], [await asyncio.sleep(0, x) for x in 'd']
    return r, x, g()
def shown(x):
    g = lambda: x
    r = [locals()['x'] for x in 'ab'], [sys._getframe().f_locals['x'] for x in 'cd'], locals()['x']
    return r, x, g()
def written(x):
    g = lambda: x
    r = [(sys._getframe().f_locals.update({'x': x + '!'}), x)[1] for x in 'ab'], x
    sys._getframe().f_locals['x'] = 'new'
    return r, x, g()
def deleted(x):
    g = lambda: x
    del x
    r = [x for x in 'ab']
    try: x
    except NameError as e: r.append(str(e))
    try: g()
    except NameError as e: r.append(str(e))
    return r
class Scope:
    x = 1
    def f(x):
        class Inner:
            r = [x for x in 'ab'], x
        return Inner.r, [x for x in 'cd'], x
    r = [x for x in 'ab'], x, f('arg')
def results():
    o = C()
    return (function('arg'), condition('arg'), nested('arg'), two('arg'), o.method(), C.of_class(), default(), own('arg'), both('arg'),
        raises('arg'), second('a', 'x'), star(1, 2), list(generator('arg')), asyncio.run(coroutine('arg')), shown('arg'), written('arg'),
        deleted('arg'), Scope.r)
`

// TestBytecodeOfComprehensionsWithCapturedNames checks that a module with such
// code can be imported from its bytecode file as well as from its source, and
// does the same.
func TestBytecodeOfComprehensionsWithCapturedNames(t *testing.T) {
	// program writes the module name and returns a program that imports it three
	// times, prints what show is each time, and imports its bytecode file alone.
	program := func(name, src, show string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name+".py"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`
import importlib.util, importlib.machinery, os, sys
sys.path.insert(0, %[1]q)
sys.dont_write_bytecode = False
for i in range(3):
    m = importlib.import_module(%[2]q)
    print(i, os.path.exists(m.__spec__.cached), %[3]s)
    del sys.modules[%[2]q]
loader = importlib.machinery.SourcelessFileLoader(%[2]q, m.__spec__.cached)
m = importlib.util.module_from_spec(importlib.util.spec_from_loader(%[2]q, loader))
loader.exec_module(m)
print(%[3]s)
`, dir, name, show)
	}
	src := program("captured", capturedNames, "m.results()")
	// The second run finds the file that the first one has written.
	for range 2 {
		checkSameAsCPython(t, src)
		if _, stderr, code := runOrochi(src); code != 0 {
			t.Fatalf("exit code %d: %s", code, stderr)
		}
	}

	// super() in them, which CPython is not asked for
	// (TestSuperInComprehensionOfCapturedArgument).
	want, stderr, code := runOrochi(program("supers", fmt.Sprintf(superInComprehension, "pass", "0"), "''"))
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr)
	}
	src = program("supers", fmt.Sprintf(superInComprehension, "h = lambda: self", "self"), "''")
	for range 2 {
		if got, stderr, code := runOrochi(src); code != 0 || got != want {
			t.Errorf("exit code %d, stderr %s, %s", code, stderr, lineDiff(got, want))
		}
	}
}
