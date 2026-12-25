package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// visitShapes makes values with far more items than objects: deep holds each
// value twice in the next, for 60 levels, and wide a thousand times, for five.
const visitShapes = `
def deep(make, leaf):
    v = leaf
    for _ in range(60):
        v = make([v, v])
    return v
def wide(make, leaf):
    v = leaf
    for _ in range(5):
        v = make([v] * 1000)
    return v
`

// visitPrograms visit the items of such a value, which shape makes, with
// builtins that run no Python code between two items.
var visitPrograms = []struct{ name, setup, src string }{
	{"tuple ==", "a, b = shape(tuple, 0), shape(tuple, 0)", "a == b"},
	{"tuple <", "a, b = shape(tuple, 0), shape(tuple, 0)", "a < b"},
	{"list ==", "a, b = shape(list, 0), shape(list, 0)", "a == b"},
	{"dict ==", "a, b = (shape(lambda v: dict(enumerate(v)), 0) for _ in range(2))", "a == b"},
	{"deque ==", "from collections import deque\na, b = shape(deque, 0), shape(deque, 0)", "a == b"},
	{"in", "a, b = shape(list, 0), shape(list, 0)", "a in [b]"},
	{"sorted", "a, b = shape(list, 0), shape(list, 0)", "sorted([a, b])"},
	{"dict key", "a, b = shape(tuple, 0), shape(tuple, 0)\nd = {a: 1}", "d[b]"},
	{"repr of tuples", "a = shape(tuple, 0)", "repr(a)"},
	{"repr of lists", "a = shape(list, 0)", "repr(a)"},
	{"format", "a = shape(tuple, 0)", "'%s' % (a,)"},
	{"hash of tuples", "a = shape(tuple, 0)", "hash(a)"},
	{"hash of slices", "a = deep(lambda v: slice(v[0], v[-1]), 0)", "hash(a)"},
	{"hash of aliases", "import types\na = shape(lambda v: types.GenericAlias(tuple, tuple(v)), int)", "hash(a)"},
	{"subscription of an alias", "import types, typing\nT = typing.TypeVar('T')\na = shape(lambda v: types.GenericAlias(tuple, tuple(v)), T)", "a[int]"},
	{"isinstance", "a = shape(tuple, str)", "isinstance(1, a)"},
	{"issubclass", "a = shape(tuple, str)", "issubclass(int, a)"},
	{"pickle", "import pickle\na = shape(list, 0)", "pickle.dumps(a)"},
	{"pickle without a memo", "import io, pickle\na = shape(tuple, 0)\np = pickle.Pickler(io.BytesIO())\np.fast = True", "p.dump(a)"},
	{"copy.deepcopy", "import copy\na = shape(list, 0)", "copy.deepcopy(a)"},
	{"json", "import json\na = shape(list, 0)", "json.dumps(a)"},
	{"json of dicts", "import json\na = shape(lambda v: dict(enumerate(v)), 0)", "json.dumps(a, indent=1)"},
	{"marshal", "import marshal\na = shape(list, 0)", "marshal.dumps(a)"},
	{"marshal without references", "import marshal\na = shape(tuple, 0)", "marshal.dumps(a, 2)"},
	{"marshal of sets", "import marshal\na = {frozenset({shape(tuple, 0)})}", "marshal.dumps(a, 2)"},
	{"join of generators", "a = shape(list, 0)\ndef g(v):\n    if v == 0:\n        yield 'x'\n    else:\n        for i in v:\n            yield from g(i)", "''.join(g(a))"},
	{"ExceptionGroup.split", "a = shape(lambda v: ExceptionGroup('e', v), ValueError(1))", "a.split(TypeError)"},
	{"ast", "import ast\nat = dict(lineno=1, col_offset=0, end_lineno=1, end_col_offset=0)\na = shape(lambda v: ast.Tuple(v, ast.Load(), **at), ast.Constant(1, **at))", "compile(ast.Expression(a), 's', 'eval')"},
	{"ast of a constant", "import ast\nat = dict(lineno=1, col_offset=0, end_lineno=1, end_col_offset=0)\na = ast.Constant(shape(tuple, 1), **at)", "compile(ast.Expression(a), 's', 'eval')"},
	{"constants of code", "a = shape(tuple, 1)\ncode = compile('1', 's', 'eval')", "code.replace(co_consts=(a,))"},
	{"Element.iter", "import xml.etree.ElementTree as E\ndef element(v):\n    e = E.Element('a')\n    e.extend(v)\n    return e\na = shape(element, E.Element('a'))", "list(a.iter('b'))"},
	{"Element.itertext", "import xml.etree.ElementTree as E\ndef element(v):\n    e = E.Element('a')\n    e.extend(v)\n    return e\na = shape(element, E.Element('a'))", "''.join(a.itertext())"},
}

// classDiamonds makes 3 * 40 classes with 2**40 ways from the first to the
// last.
const classDiamonds = `
class A: pass
top = A
for _ in range(40):
    class B(A): pass
    class C(A): pass
    class A(B, C): pass
class Base: pass
`

// visitedOnce are the programs that end by themselves, as they visit each
// object once: a tuple keeps its hash, and pickle, copy and marshal have a
// memo.
var visitedOnce = map[string]bool{
	"hash of tuples":  true,
	"hash of aliases": true,
	"pickle":          true,
	"copy.deepcopy":   true,
	"marshal":         true,
}

// runUntilDeadline runs src in it with a context that ends a moment after the Run
// has got the interpreter, however long it waited for that, and returns the error
// and the time from the end of the context to the end of the Run. It ends the
// process when the Run does not end: nothing else stops it, and some programs take
// more memory all the time. On a busy machine the context can end before the first
// line of src runs: then it tries again with more time.
func runUntilDeadline(it *testInterpreter, src string) (error, time.Duration) {
	for wait := 30 * time.Millisecond; ; wait *= 2 {
		err, late := runFor(it, src, wait)
		var exc *Exception
		early := errors.As(err, &exc) && strings.HasSuffix(strings.TrimSpace(exc.Traceback), "line 0, in <module>\nKeyboardInterrupt")
		if !early || wait > time.Second {
			return err, late
		}
	}
}

// runFor is runUntilDeadline with a context that ends after wait.
func runFor(it *testInterpreter, src string, wait time.Duration) (err error, late time.Duration) {
	watchdog := time.AfterFunc(hangTime, func() { panic("a Run did not end with its context: " + src) })
	defer watchdog.Stop()
	ctx := newEndableContext()
	defer ctx.end(context.Canceled)
	var start time.Time
	err = it.Run(ctx, func(th *Thread) error {
		start = time.Now()
		defer time.AfterFunc(wait, func() { ctx.end(context.DeadlineExceeded) }).Stop()
		return th.Exec(src)
	})
	return err, time.Since(start) - wait
}

// visitsMemory is the memory over that of the start at which runVisits ends the
// context, for a builtin that makes more and more of what it visits.
const visitsMemory = 512 << 20

// runVisits runs src, whose first line calls begun(), in it with a context that ends
// a moment later, or as soon as the process uses too much memory, and returns the
// error.
func runVisits(t *testing.T, it *testInterpreter, src string) error {
	t.Helper()
	in := newInterruption(10*time.Millisecond, context.DeadlineExceeded)
	guard := startPeakGuard(mappedMemory()+visitsMemory, in.end)
	defer guard.end()
	err, _ := in.run(t, it, src)
	return err
}

// TestCancelVisits checks that the end of the context stops the builtins that
// visit the items of a value with shared items, in which no Python code runs,
// and that the interpreter works afterwards.
func TestCancelVisits(t *testing.T) {
	it := startTestInterpreter(t, promptly)
	defer closeTestInterpreter(t, it)
	for _, shape := range []string{"deep", "wide"} {
		for _, test := range visitPrograms {
			t.Run(shape+"/"+test.name, func(t *testing.T) {
				if err := it.Exec(context.Background(), visitShapes+"shape = "+shape+"\n"+test.setup); err != nil {
					t.Fatal(err)
				}
				err := runVisits(t, it, "begun(); "+test.src+"\nwhile True: pass")
				checkInterrupted(t, err, context.DeadlineExceeded)
				var exc *Exception
				if errors.As(err, &exc) && !visitedOnce[test.name] && !strings.Contains(exc.Traceback, "line 1, in <module>") {
					t.Errorf("the interrupt came after the builtin:\n%s", exc.Traceback)
				}
			})
		}
	}
	if err := it.Exec(context.Background(), "assert [(1, 2)] == [(1, 2)] and repr([(1,)]) == '[(1,)]'"); err != nil {
		t.Errorf("after the Runs: %v", err)
	}
}

// TestCancelVisitsOfSubclasses checks that the changes of a class do not go on
// for ever where there are more ways to its subclasses than a computer walks:
// the end of the context stops the assignment of __bases__, and that of a
// special method ends by itself.
func TestCancelVisitsOfSubclasses(t *testing.T) {
	for _, src := range []string{"top.__len__ = lambda self: 0", "top.__bases__ = (Base,)"} {
		t.Run(src, func(t *testing.T) {
			it := startTestInterpreter(t, promptly)
			defer closeTestInterpreter(t, it)
			setup := classDiamonds
			if strings.Contains(src, "__bases__") {
				setup = strings.Replace(setup, "class A: pass", "class Old: pass\nclass A(Old): pass", 1)
			}
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(err)
			}
			err := runVisits(t, it, "begun(); "+src+"\nwhile True: pass")
			checkInterrupted(t, err, context.DeadlineExceeded)
		})
	}
}

// TestCancelVisitsOfBases does so for dir() of a class to which there are as many
// ways, and for the MRO of a class with many bases, whose merge takes about n*n*n/6
// steps for n of them.
func TestCancelVisitsOfBases(t *testing.T) {
	for _, src := range []string{"dir(A)", "dir(A())", "type('X', bases, {})"} {
		t.Run(src, func(t *testing.T) {
			it := startTestInterpreter(t, promptly)
			defer closeTestInterpreter(t, it)
			setup := classDiamonds
			if strings.Contains(src, "bases") {
				setup = "bases = tuple([type('B', (), {}) for i in range(20_000)])"
			}
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(err)
			}
			err := runVisits(t, it, "begun(); "+src+"\nwhile True: pass")
			checkInterrupted(t, err, context.DeadlineExceeded)
			var exc *Exception
			if errors.As(err, &exc) && !strings.Contains(exc.Traceback, "line 1, in <module>") {
				t.Errorf("the interrupt came after the builtin:\n%s", exc.Traceback)
			}
		})
	}
}

// TestCancelVisitsInHandlers checks that the handlers of the interrupt can
// compare and format values within the grace, and that its end stops the
// visits that they start, at each level of the try statements.
func TestCancelVisitsInHandlers(t *testing.T) {
	start := func(grace time.Duration) *testInterpreter {
		it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = grace })
		if err := it.Exec(context.Background(), visitShapes+"a, b = deep(list, 0), deep(list, 0)\nfound = []"); err != nil {
			t.Fatal(err)
		}
		return it
	}
	it := start(time.Hour)
	defer closeTestInterpreter(t, it)
	err := runVisits(t, it, `
try:
    begun(); a == b
except KeyboardInterrupt:
    found.append([(1, [2])] == [(1, [2])])
    found.append(repr([(1, [2])]))
    found.append(isinstance(1, (str, (int,))))
`)
	checkInterrupted(t, err, context.DeadlineExceeded)
	if err := it.Exec(context.Background(), "assert found == [True, '[(1, [2])]', True], found"); err != nil {
		t.Error(err)
	}
	it = start(100 * time.Millisecond)
	defer closeTestInterpreter(t, it)
	err = runVisits(t, it, `
try:
    try:
        try:
            begun(); a == b
        finally:
            a == b
    finally:
        a == b
except BaseException:
    repr(a)
a == b
`)
	checkInterrupted(t, err, context.DeadlineExceeded)
}

// TestCancelVisitsOfErrors checks that the end of the context stops the host's
// own look at an exception, whose text is made when the Python code is over.
func TestCancelVisitsOfErrors(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	it.epilogueTime = 50 * time.Millisecond // the text grows for as long
	const begins = `
class Begins:
    def __repr__(self): begun(); return "Begins"
`
	for _, shape := range []string{"deep", "wide"} {
		t.Run(shape, func(t *testing.T) {
			if err := it.Exec(context.Background(), visitShapes+begins+"a = "+shape+"(tuple, 0)"); err != nil {
				t.Fatal(err)
			}
			// Each visit of wide makes much text, so its memory limit can come
			// before the end of the visits that the host may make.
			limit := setTestMemoryLimit(t, 128<<20)
			// The context ends once the text has begun.
			memory := startPeakGuard(limit, nil)
			err := runVisits(t, it, "raise ValueError(Begins(), a)")
			if peak := memory.end(); shape == "deep" && peak >= limit {
				t.Error("the memory limit ended the text, and not the context")
			}
			var exc *Exception
			if !errors.As(err, &exc) || exc.Type != "ValueError" {
				t.Errorf("Run returned %.300v", err)
			}
		})
	}
}

// TestCancelLeavesErrorText checks that the host gets the text of an
// exception that the code raised as its context ended.
func TestCancelLeavesErrorText(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := it.Run(ctx, func(th *Thread) error {
		err := th.Exec("raise ValueError([1, (2,)], 'text')")
		cancel()
		var again error
		// The cancellation starts on another goroutine.
		for start := time.Now(); time.Since(start) < hangTime; {
			if _, again = th.Eval("1"); again != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		var exc *Exception
		if !errors.As(again, &exc) || exc.Type != "KeyboardInterrupt" || exc.Message != "" {
			t.Errorf("Eval after the end of the context returned %v", again)
		}
		return err
	})
	var exc *Exception
	if !errors.As(err, &exc) || !strings.Contains(exc.Message, "[1, (2,)]") {
		t.Errorf("Run returned %v", err)
	}
}

// TestMemoryLimitOfVisits checks that the memory limit stops the builtins that
// make small objects for each item of a value with shared items.
func TestMemoryLimitOfVisits(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, test := range visitPrograms {
		switch test.name {
		case "json", "marshal without references", "marshal of sets", "ExceptionGroup.split", "ast", "ast of a constant", "pickle without a memo":
		default:
			continue
		}
		t.Run(test.name, func(t *testing.T) {
			if err := it.Exec(context.Background(), visitShapes+"shape = wide\n"+test.setup); err != nil {
				t.Fatal(err)
			}
			limit := setTestMemoryLimit(t, 128<<20)
			// Where the memory limit does not work, the memory grows without end: the
			// context ends then.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := startPeakGuard(limit+1<<30, cancel)
			err := it.Exec(ctx, test.src)
			p.end()
			var exc *Exception
			if !errors.As(err, &exc) || exc.Type != "MemoryError" {
				t.Errorf("Exec returned %.300v, want a MemoryError", err)
			}
		})
	}
}

// TestCancelJSON checks that the end of the context stops json.loads within a long
// document: the hook sees the object at its end only when all of it is read. The
// document gets longer until the context ends while it is read.
func TestCancelJSON(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	run := func(src string) {
		if err := it.Exec(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []string{"[],", "{},"} {
		for n := 1 << 18; ; n *= 2 {
			run(fmt.Sprintf("import json\nread = []\nd = json.JSONDecoder(object_pairs_hook=read.append)\na = '[' + '%s' * %d + '{\"end\": 1}]'", item, n))
			err, _ := runFor(it, "d.decode(a)", 5*time.Millisecond)
			run("ended = bool(read) and read[-1] == [('end', 1)]\nread.clear()\nassert json.loads('[{\"a\": [1]}]') == [{'a': [1]}]")
			if it.Exec(context.Background(), "assert not ended") == nil {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("%s: the program ended with %v", item, err)
				}
				break
			}
			if n >= 1<<22 {
				t.Errorf("%s: the document was read to its end after the context had ended", item)
				break
			}
		}
	}
}
