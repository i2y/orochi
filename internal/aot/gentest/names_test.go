package gentest_test

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
)

// namesPrelude calls the functions of names.py: run(label, action) has the
// function change of the module run action, at its first or its second call in
// each function, and prints what the function returns or raises, and what it
// returns after that, when all names are what they were.
const namesPrelude = `
import builtins, traceback, types
import geom, math, names

skip = {'change', 'target'}
funcs = [n for n, f in vars(names).items() if isinstance(f, types.FunctionType) and n not in skip]
real = {(m, n): getattr(m, n) for m, n in (
    (names, 'target'), (names, 'geom'), (names, 'math'), (names, 'Box'), (geom, 'area'), (math, 'sqrt'),
    (builtins, 'abs'), (builtins, 'max'), (names.Box, 'get'), (names.Box, '__init__'))}
codes = {f: f.__code__ for f in real.values() if isinstance(f, types.FunctionType)}

def restore():
    for (m, n), v in real.items():
        if getattr(m, n, None) is not v:
            setattr(m, n, v)
    for f, code in codes.items():
        if f.__code__ is not code:
            f.__code__ = code
    for n in 'abs', 'max':
        vars(names).pop(n, None)

class Item:
    def __init__(self, at, action):
        self.left, self.action = at, action
    def __add__(self, other):
        self.left -= 1
        if self.left == 0:
            self.action()
        return 5

def run(label, action):
    for name in funcs:
        f = getattr(names, name)
        for at in 1, 2:
            try:
                r = f([Item(at, action), 7])
            except Exception as e:
                r = e
            restore()
            if isinstance(r, Exception):
                r = ''.join(traceback.format_exception(r))
            print(label, name, at, r, f([4, 7]))

def other(*args):
    return 1000

def swap(m, n, v):
    old = getattr(m, n)
    setattr(m, n, v)
    setattr(m, n, old)
`

// TestNames checks the functions of names.py while names change: functions,
// classes, methods, modules, functions of math and builtins are replaced or
// deleted, and functions and methods get other code. What was loaded before
// the change is used, and what is loaded after it is new.
func TestNames(t *testing.T) {
	out, c := progCompare(t, namesPrelude+`
def code(f):
    f.__code__ = other.__code__

run('function', lambda: setattr(names, 'target', other))
run('function deleted', lambda: delattr(names, 'target'))
run('code', lambda: code(names.target))
run('attribute', lambda: setattr(geom, 'area', other))
run('attribute deleted', lambda: delattr(geom, 'area'))
run('code of the attribute', lambda: code(geom.area))
run('module', lambda: setattr(names, 'geom', types.SimpleNamespace(area=other)))
run('math', lambda: setattr(names, 'math', types.SimpleNamespace(sqrt=other)))
run('function of math', lambda: setattr(math, 'sqrt', other))
run('function of math deleted', lambda: delattr(math, 'sqrt'))
run('builtin', lambda: setattr(builtins, 'abs', other))
run('builtin deleted', lambda: delattr(builtins, 'abs'))
run('hidden builtin', lambda: setattr(names, 'max', other))
run('class', lambda: setattr(names, 'Box', lambda v: types.SimpleNamespace(get=other)))
run('method', lambda: setattr(names.Box, 'get', other))
run('constructor', lambda: setattr(names.Box, '__init__', lambda self, v: setattr(self, 'v', 9)))
run('code of the constructor', lambda: setattr(names.Box.__init__, '__code__', (lambda self, v: setattr(self, 'v', 9)).__code__))
`)
	aotCheckOutput(t, out, "function func 1 10 10\n", "function later 1 1038.2360679774997 48.236067977499786\n", "function deep 1 40 40\n", "code func 1 1000 10\n", "code deep 1 1000 40\n",
		"attribute attr 1 25 25\n", "code of the attribute attr 1 1000 25\n", "function of math of_math 1 2.23606797749979 2.23606797749979\n",
		"builtin builtin 1 5 5\n")
	for _, name := range []string{"func", "attr", "make", "func_loop", "attr_loop", "make_loop"} {
		if i := progFuncIndex(t, "names."+name); c.kinds[i][aot.StopCallee] == 0 {
			t.Errorf("names.%s did not stop at a call of what it had loaded before the change: %s", name, kindsOf(c, i))
		}
	}
	// A builtin and a function of math do what they did.
	for _, name := range []string{"builtin", "of_math"} {
		if i := progFuncIndex(t, "names."+name); c.stops[i] != 0 {
			t.Errorf("names.%s stopped after it had loaded its name: %s", name, kindsOf(c, i))
		}
	}
}

// TestNamesKept checks that compiled code goes on when Python code has run and
// the names say what they said before.
func TestNamesKept(t *testing.T) {
	_, c := progCompare(t, namesPrelude+`
def all():
    swap(names, 'target', other)
    swap(geom, 'area', other)
    swap(names, 'geom', None)
    swap(names, 'math', None)
    swap(math, 'sqrt', other)
    swap(builtins, 'abs', other)
    swap(names, 'Box', other)
    swap(names.target, '__code__', other.__code__)
    names.max = other
    del names.max

run('nothing', lambda: None)
run('all and back', all)
`)
	change := progFuncIndex(t, "names.change")
	for i, name := range c.names {
		// The interpreter makes the first object of a class.
		if strings.HasPrefix(name, "names.") && i != change && c.stops[i] > min(c.kinds[i][aot.StopNew], 1) {
			t.Errorf("%s stopped: %s", name, kindsOf(c, i))
		}
	}
	if c.stops[change] == 0 {
		t.Error("names.change did not stop")
	}
}
