package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aotprofile"
)

// writeFiles writes files, by their paths, to a new directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// recordRun runs dir/app.py with args with -record, and in the interpreter,
// and returns the profile. The two runs must print the same and end the same.
func recordRun(t *testing.T, dir string, args ...string) *aotprofile.Profile {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "types.json")
	want := runChild(t, dir, exe, "orochi", append([]string{"app.py"}, args...), asOrochi+"=1")
	got := runChild(t, dir, exe, "orochi", append([]string{"-record", file, "app.py"}, args...), asCompile+"=1")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("with -record the program ran as\n%+v\nin the interpreter as\n%+v", got, want)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	p, err := aotprofile.Decode(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return p
}

func profileFunc(t *testing.T, p *aotprofile.Profile, path, name string) *aotprofile.Function {
	t.Helper()
	for _, f := range p.Functions {
		if f.Path == path && f.Name == name {
			return f
		}
	}
	t.Fatalf("the profile has no %s of %s", name, path)
	return nil
}

// recordShapes is a module with classes for the tests.
const recordShapes = `from dataclasses import dataclass


class Shape:
    __slots__ = ("name", "unset")

    def __init__(self, name):
        self.name = name


class Circle(Shape):
    def __init__(self, r):
        super().__init__("circle")
        self.r = r
        self.next = None

    def area(self):
        return 3.0 * self.r * self.r


class Square(Shape):
    def __init__(self, a):
        super().__init__("square")
        self.a = a

    def area(self):
        return self.a * self.a


@dataclass
class P:
    x: float
    tags: list
`

func TestRecordTypes(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"pkg/__init__.py": "",
		"pkg/shapes.py":   recordShapes,
		"app.py": `import sys
from pkg.shapes import Circle, Square, P

RATE = 0.5


def one(a, b=2, /, c=3, *rest, k=None, **kw):
    return a


def same(v):
    return v


def total(shapes):
    t = 0
    for s in shapes:
        t += s.area()
    return t


def pairs(n):
    for i in range(n):
        yield i, i * RATE


def outer(n):
    acc = 0

    def inner(x):
        nonlocal acc
        acc += x
        return acc

    for i in range(n):
        inner(i)
    return acc


def many(v):
    return None


one(1)
one(1, 2.0, "x", 5, k=[], z=1)
for v in [1, 2 ** 80, -2 ** 63, 2 ** 63 - 1]:
    same(v)
for v in [True, None, "s", b"b", 1.5]:
    same(v)
for v in [[], [1, None], [[1.0], [2]]]:
    total([])
    many(v)
total([Circle(1), Square(2.0), Circle(3)])
d = {a: b for a, b in pairs(4)}
outer(3)
same(P(1.0, ["a"]))
print(sys.argv, d)
`,
	})
	p := recordRun(t, dir, "-report", "--", "x y")

	one := profileFunc(t, p, "app.py", "one")
	if want := []aotprofile.Call{
		{Count: 1, Args: map[string]string{"a": "int", "b": "int", "c": "int", "k": "None"}},
		{Count: 1, Args: map[string]string{"a": "int", "b": "float", "c": "str", "k": "list"}},
	}; !reflect.DeepEqual(one.Calls, want) {
		t.Errorf("the calls of one are %+v, want %+v", one.Calls, want)
	}
	same := profileFunc(t, p, "app.py", "same")
	if want := "bigint | bool | bytes | float | int | pkg/shapes.py:P | str | None"; same.Returns != want {
		t.Errorf("same returns %s, want %s", same.Returns, want)
	}
	if n := len(same.Calls); n != 8 || same.Calls[0].Count != 3 || same.Calls[0].Args["v"] != "int" {
		t.Errorf("the calls of same are %+v", same.Calls)
	}
	many := profileFunc(t, p, "app.py", "many")
	if got, want := many.Calls[0].Args["v"], "list[int | list[float | int] | None]"; got != want {
		t.Errorf("many was called with %s, want %s", got, want)
	}
	total := profileFunc(t, p, "app.py", "total")
	const circle, square = "pkg/shapes.py:Circle", "pkg/shapes.py:Square"
	if got, want := total.Calls[0].Args["shapes"], "list["+circle+" | "+square+"]"; got != want {
		t.Errorf("total was called with %s, want %s", got, want)
	}
	if len(total.Loops) != 1 || total.Loops[0].Count != 3 || total.Loops[0].Vars["t"] != "float" || total.Loops[0].Vars["s"] != circle+" | "+square {
		t.Errorf("the loops of total are %+v", total.Loops)
	}
	if want := []aotprofile.Site{{Line: 18, Index: total.Sites[0].Index, Self: circle + " | " + square,
		Callees: map[string]int64{circle + ".area": 2, square + ".area": 1}}}; !reflect.DeepEqual(total.Sites, want) {
		t.Errorf("the calls in total are %+v, want %+v", total.Sites, want)
	}
	if y := profileFunc(t, p, "app.py", "pairs").Yields; y != "tuple[int, float]" {
		t.Errorf("pairs yields %s", y)
	}
	outer := profileFunc(t, p, "app.py", "outer")
	if len(outer.Loops) != 1 || outer.Loops[0].Vars["acc"] != "int" {
		t.Errorf("the loops of outer are %+v", outer.Loops)
	}
	module := profileFunc(t, p, "app.py", "<module>")
	if want := map[string]string{"RATE": "float", "v": "list[list[float | int]]", "d": "dict[int, float]"}; !reflect.DeepEqual(module.Globals, want) {
		t.Errorf("the variables of the module are %v, want %v", module.Globals, want)
	}
	want := []*aotprofile.Class{
		{Path: "pkg/shapes.py", Name: "Circle", Attrs: map[string]string{"name": "str", "r": "int", "next": "None"}},
		{Path: "pkg/shapes.py", Name: "P", Attrs: map[string]string{"x": "float", "tags": "list[str]"}},
		{Path: "pkg/shapes.py", Name: "Square", Attrs: map[string]string{"name": "str", "a": "float"}},
	}
	if !reflect.DeepEqual(p.Classes, want) {
		for _, c := range p.Classes {
			t.Errorf("class %+v", *c)
		}
	}
	for _, f := range p.Functions {
		if !strings.HasPrefix(f.Path, "app.py") && !strings.HasPrefix(f.Path, "pkg/") {
			t.Errorf("the profile has %s of %s", f.Name, f.Path)
		}
	}

	// Another run gives the same file.
	if q := recordRun(t, dir, "-report", "--", "x y"); !reflect.DeepEqual(p, q) {
		t.Error("two runs of the program give different profiles")
	}
}

// TestRecordBounds checks what the recorder does with more types than it
// keeps, and with objects that contain themselves.
func TestRecordBounds(t *testing.T) {
	dir := writeFiles(t, map[string]string{"app.py": `
class Node:
    def __init__(self):
        self.me = self
        self.all = [self]


def f(v):
    return v


def g(a, b):
    return a


classes = [type(f"C{i}", (), {"__module__": __name__}) for i in range(20)]
for c in classes:
    f(c())
    f([c()])
n = Node()
f([n])
loop = []
loop.append(loop)
g(loop, {1: loop})
g((1, 2), (1,))
g((1, 2), (1, 2.0))
big = list(range(100000))
big[-1] = "last"
for i in range(1000):
    g(big, big)
`})
	p := recordRun(t, dir)
	f := profileFunc(t, p, "app.py", "f")
	if len(f.Calls) != 8 || f.Returns != "object" {
		t.Errorf("f: %+v returns %s", f.Calls, f.Returns)
	}
	g := profileFunc(t, p, "app.py", "g")
	if want := []aotprofile.Call{
		{Count: 1000, Args: map[string]string{"a": "list[int | str]", "b": "list[int | str]"}},
		{Count: 2, Args: map[string]string{"a": "tuple[int, int]", "b": "tuple[float | int, ...]"}},
		{Count: 1, Args: map[string]string{"a": "list[list[list[list[object]]]]", "b": "dict[int, list[list[list[object]]]]"}},
	}; !reflect.DeepEqual(g.Calls, want) {
		t.Errorf("g was called with %+v, want %+v", g.Calls, want)
	}
}

// TestRecordRuns runs programs whose behavior depends on what else watches
// them; recordRun compares them with the interpreter.
func TestRecordRuns(t *testing.T) {
	for name, src := range map[string]string{
		"exception": `
def f(n):
    if n == 0:
        raise ValueError("deep")
    f(n - 1)

try:
    f(3)
except ValueError as e:
    tb = e.__traceback__
    while tb:
        print(tb.tb_frame.f_code.co_name, tb.tb_lineno, tb.tb_lasti >= 0)
        tb = tb.tb_next
f(2)
`,
		"exit": `
import atexit, sys
def f(x):
    return x
atexit.register(lambda: print("bye", f(1)))
sys.exit(f(7))
`,
		"recursion": `
import sys
def f(n):
    return f(n + 1)
try:
    f(0)
except RecursionError as e:
    print(e)
def g(n):
    return 0 if n == 0 else 1 + g(n - 1)
print(g(500))
`,
		"threads": `
import threading
total = [0] * 8
def work(i, n):
    s = 0
    for k in range(n):
        s += k * i
    total[i] = s
    return s
ts = [threading.Thread(target=work, args=(i, 3000 + i)) for i in range(8)]
for t in ts: t.start()
for t in ts: t.join()
print(total)
`,
		"trace": `
import sys
events = []
def tracer(frame, event, arg):
    events.append((frame.f_code.co_name, event, frame.f_lineno))
    return tracer
def f(x):
    y = x
    for i in range(2):
        y += i
    return y
sys.settrace(tracer)
f(1)
sys.settrace(None)
sys.setprofile(lambda fr, ev, arg: events.append((ev, fr.f_code.co_name)))
f(2)
len("x")
sys.setprofile(None)
# Every tool that watches calls makes the c_return of sys.setprofile visible.
print([e for e in events if e != ("c_return", "<module>")])
`,
		"monitoring": `
import sys
M = sys.monitoring
E = M.events
seen = []
M.use_tool_id(M.DEBUGGER_ID, "mine")
def f(x):
    for i in range(3):
        x += abs(i)
    return x
M.register_callback(M.DEBUGGER_ID, E.PY_START, lambda c, o: seen.append(("start", c.co_name, o)))
M.register_callback(M.DEBUGGER_ID, E.LINE, lambda c, l: seen.append(("line", c.co_name, l)))
M.register_callback(M.DEBUGGER_ID, E.CALL, lambda c, o, f, a: seen.append(("call", c.co_name, o, f, a is M.MISSING)))
M.register_callback(M.DEBUGGER_ID, E.JUMP, lambda c, o, d: M.DISABLE)
M.set_local_events(M.DEBUGGER_ID, f.__code__, E.PY_START | E.LINE | E.CALL | E.JUMP)
f(1)
M.set_events(M.DEBUGGER_ID, E.PY_START)
f(2)
M.restart_events()
f(3)
M.set_events(M.DEBUGGER_ID, 0)
M.free_tool_id(M.DEBUGGER_ID)
f(4)
print(seen)
`,
		"async": `
import asyncio
async def child(n):
    await asyncio.sleep(0)
    return n * 2
async def main():
    async with asyncio.TaskGroup() as g:
        ts = [g.create_task(child(i)) for i in range(4)]
    return [t.result() for t in ts]
print(asyncio.run(main()))
async def agen():
    for i in range(3):
        yield i
async def use():
    return [x async for x in agen()]
print(asyncio.run(use()))
`,
		"attributes": `
log = []
class Loud:
    __slots__ = ("x", "__dict__")
    def __getattribute__(self, name):
        log.append(name)
        return object.__getattribute__(self, name)
    def __eq__(self, other):
        log.append("eq")
        return False
    def __hash__(self):
        log.append("hash")
        return 1
    def __len__(self):
        log.append("len")
        return 3
class Meta(type):
    def __getattribute__(cls, name):
        log.append("meta " + name)
        return type.__getattribute__(cls, name)
class M(metaclass=Meta):
    pass
class L(list):
    def __iter__(self):
        log.append("iter")
        return list.__iter__(self)
def f(v, w):
    return v
a = Loud()
a.x = 1
a.y = 2
f(a, {a: 1})
f({a}, [a])
f(M(), L([1, 2]))
print(log)
`,
		"exec": `
ns = {}
exec(compile("def f(x):\n    return x + 1\ny = f(2)\n", "made.py", "exec"), ns)
print(ns["y"], eval("[v * 2 for v in range(3)]"))
exec("def g(x): return x", {"__name__": 3})
def h(x):
    return x
h.__code__ = h.__code__.replace(co_name="other")
print(h(3))
globals()[3] = 4
h.__globals__.pop("ns")
print(h(4))
`,
		"collected": `
import gc, weakref
class C:
    pass
def f(x):
    return x
def run():
    c = C()
    r = weakref.ref(c)
    f(c)
    call = lambda c=c: c
    call()
    return r
r = run()
for _ in range(5):
    gc.collect()
print(r())
`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"app.py": src})
			p := recordRun(t, dir)
			if len(p.Functions) == 0 {
				t.Error("the profile is empty")
			}
		})
	}
}

// TestRecordErrors checks a file that cannot be written and a script that is
// not there.
func TestRecordErrors(t *testing.T) {
	dir := writeFiles(t, map[string]string{"app.py": "print('ran')\n"})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := runChild(t, dir, exe, "orochi-compile", []string{"-record", "no/types.json", "app.py"}, asCompile+"=1")
	if r.status != "exit status 1" || r.stdout != "" || !strings.Contains(r.stderr, "no") {
		t.Errorf("a file in no directory: %+v", r)
	}
	r = runChild(t, dir, exe, "orochi-compile", []string{"-record", "types.json", "other.py"}, asCompile+"=1")
	if r.status != "exit status 1" || r.stdout != "" || !strings.Contains(r.stderr, "other.py") {
		t.Errorf("a script that is not there: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "types.json")); err == nil {
		t.Error("a profile was written for no run")
	}
}
