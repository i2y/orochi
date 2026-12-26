package orochi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

type testInterpreter struct {
	*Interpreter
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func startTestInterpreter(t testing.TB, configure func(*Options)) *testInterpreter {
	t.Helper()
	it, err := tryStartTestInterpreter(configure)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// tryStartTestInterpreter is startTestInterpreter for goroutines other than
// the test's: it returns the error.
func tryStartTestInterpreter(configure func(*Options)) (*testInterpreter, error) {
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		return nil, err
	}
	it := new(testInterpreter)
	opts := Options{
		Stdin:  strings.NewReader(""),
		Stdout: &it.stdout,
		Stderr: &it.stderr,
		Path:   []string{lib},
	}
	if configure != nil {
		configure(&opts)
	}
	interp, err := New(opts)
	if err != nil {
		return nil, fmt.Errorf("New: %w", err)
	}
	it.Interpreter = interp
	return it, nil
}

// execMain runs src in the main thread of it, as asgi and wsgi run an
// application.
func execMain(it *testInterpreter, src string) error {
	return hostapi.RunMain(it.Interpreter, context.Background(), 0, func(ts *vm.ThreadState) error {
		globals := vm.PyModule_GetDict(ts, vm.PyImport_AddModule(ts, "__main__"))
		if vm.PyRun_StringFlags(ts, []byte(src), vm.Py_file_input, globals, globals, nil).IsNULL() {
			vm.PyErr_Print(ts)
			return errors.New(it.stderr.String())
		}
		return nil
	})
}

func closeTestInterpreter(t testing.TB, it *testInterpreter) {
	t.Helper()
	if err := it.Close(); err != nil {
		t.Fatalf("Close: %v\nstderr:\n%s", err, it.stderr.String())
	}
}

func TestNewSequential(t *testing.T) {
	if failed, err := New(Options{}); err == nil {
		failed.Close()
		t.Fatal("New without any standard-library path unexpectedly succeeded")
	}

	first := startTestInterpreter(t, nil)
	closeTestInterpreter(t, first)
	if err := first.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := first.Run(context.Background(), func(*Thread) error { return nil }); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("Run after Close is %v", err)
	}

	again := startTestInterpreter(t, nil)
	closeTestInterpreter(t, again)
}

// TestInterpretersInParallel opens interpreters at once, each with a host
// module of its own, and runs Python in all of them on goroutines: each
// sees its own host module only, and its own static types' dicts. Other
// interpreters open and close meanwhile.
func TestInterpretersInParallel(t *testing.T) {
	const n = 4
	churnDone := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		var err error
		for k := 0; err == nil; k++ {
			select {
			case <-stop:
				churnDone <- nil
				return
			default:
			}
			mod := NewModule("churnhost", Members{"k": k})
			var it *testInterpreter
			it, err = tryStartTestInterpreter(func(o *Options) { o.Modules = []*Module{mod} })
			if err != nil {
				break
			}
			if err = it.Exec(context.Background(), fmt.Sprintf("import churnhost\nassert churnhost.k == %d", k)); err == nil {
				err = it.Close()
			} else {
				it.Close()
			}
		}
		churnDone <- err
	}()
	defer func() {
		close(stop)
		if err := <-churnDone; err != nil {
			t.Errorf("an interpreter opened and closed meanwhile: %v", err)
		}
	}()
	its := make([]*testInterpreter, n)
	for i := range its {
		i := i
		mod := NewModule(fmt.Sprintf("host%d", i), Members{
			"ident": FuncOf("ident", func() int { return i }),
		})
		its[i] = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i, it := range its {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := fmt.Sprintf(`
import importlib, json, threading
host = importlib.import_module('host%d')
assert host.ident() == %d
for j in range(4):
    if j != %d:
        try:
            importlib.import_module('host%%d' %% j)
        except ImportError:
            pass
        else:
            raise AssertionError('host%%d is importable' %% j)
str.__dict__['maketrans'].owner = %d
def work():
    total = 0
    for k in range(20000):
        total += len(json.dumps({'k': k}))
    return total
ts = [threading.Thread(target=work) for _ in range(2)]
for th in ts:
    th.start()
for th in ts:
    th.join()
assert work() > 0
assert str.__dict__['maketrans'].owner == %d
`, i, i, i, i, i)
			errs[i] = it.Exec(context.Background(), src)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("interpreter %d: %v\nstderr:\n%s", i, err, its[i].stderr.String())
		}
	}
	for _, it := range its {
		closeTestInterpreter(t, it)
	}
}

// TestElementTreeInterpretersInParallel starts four interpreters at once,
// each importing xml.etree.ElementTree (the built-in module _elementtree)
// and parsing, searching, copying, pickling and serializing documents of its
// own on two threads, with comment factories of its own: the module state of
// each interpreter is its own, and the static types of _elementtree and
// pyexpat's dispatch table are shared. Run it with -race.
func TestElementTreeInterpretersInParallel(t *testing.T) {
	const n = 4
	its := make([]*testInterpreter, n)
	for i := range its {
		its[i] = startTestInterpreter(t, nil)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i, it := range its {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := fmt.Sprintf(`
import copy, io, pickle, threading
import _elementtree
import xml.etree.ElementTree as ET
assert ET.Element is _elementtree.Element and ET.XMLParser is _elementtree.XMLParser
I = %d
old = _elementtree._set_factories(lambda text=None: ET.Element('comment%%d' %% I, text=text), None)
assert old[0] is ET.Comment
errors = []
def work(k):
    try:
        for r in range(150):
            rows = ''.join('<row n="%%d" i="%%d"><c>%%d</c><!--x--></row>' %% (j, I, j * I) for j in range(20))
            doc = '<?xml version="1.0"?><t xmlns:p="urn:p%%d"><p:h>head%%d</p:h>%%s</t>' %% (I, k, rows)
            root = ET.fromstring(doc)
            assert len(root) == 21
            assert root.find('{urn:p%%d}h' %% I).text == 'head%%d' %% k
            assert sum(int(c.text) for c in root.iterfind('.//c')) == I * 190
            assert [e.get('i') for e in root.iter('row')] == [str(I)] * 20
            copy.deepcopy(root)
            back = pickle.loads(pickle.dumps(root))
            assert ET.tostring(back) == ET.tostring(root)
            builder = ET.TreeBuilder(insert_comments=True)
            parser = ET.XMLParser(target=builder)
            parser.feed(doc)
            tree = parser.close()
            assert tree.find('row').find('comment%%d' %% I) is not None, ET.tostring(tree)
            events = [(ev, el.tag) for ev, el in ET.iterparse(io.BytesIO(doc.encode()), events=('start', 'end'))]
            assert len(events) == 2 * (2 + 40), len(events)
        try:
            ET.fromstring('<a><b></a>')
        except ET.ParseError as e:
            assert e.position[0] == 1
        else:
            raise AssertionError('no ParseError')
    except BaseException as e:
        errors.append(repr(e))
ts = [threading.Thread(target=work, args=(k,)) for k in range(2)]
for th in ts:
    th.start()
for th in ts:
    th.join()
assert not errors, errors
`, i)
			errs[i] = it.Exec(context.Background(), src)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("interpreter %d: %v\nstderr:\n%s", i, err, its[i].stderr.String())
		}
	}
	for _, it := range its {
		closeTestInterpreter(t, it)
	}
}

// withoutBytecodeFS hides the __pycache__ directories of an fs.FS, so that
// the embedded standard library looks as it does in a development checkout,
// where its bytecode is not generated.
type withoutBytecodeFS struct{ fs.FS }

func (f withoutBytecodeFS) Open(name string) (fs.File, error) {
	if strings.Contains(name, "__pycache__") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return f.FS.Open(name)
}

const importJSONProgram = `import json, sysconfig
assert type(json.__spec__.loader).__name__ == '_EmbeddedImporter'
assert json.__file__.startswith(sysconfig.get_path('stdlib'))
assert json.loads('{"ok": 1}') == {'ok': 1}
`

// TestOptionsStdlibWithoutBytecode imports from an embedded library that
// has no pyc files, as a development checkout's stdlib.FS has none: the
// modules compile from the embedded sources and the cache directory keeps
// the result, which a second interpreter reads instead of compiling again.
func TestOptionsStdlibWithoutBytecode(t *testing.T) {
	cacheDir := t.TempDir()
	imports := func() {
		it := startTestInterpreter(t, func(o *Options) {
			o.Path = nil
			o.Stdlib = withoutBytecodeFS{stdlib.FS}
			o.StdlibCacheDir = cacheDir
		})
		defer closeTestInterpreter(t, it)
		if err := it.Exec(context.Background(), importJSONProgram); err != nil {
			t.Fatal(err)
		}
	}
	imports()
	cached, err := filepath.Glob(filepath.Join(cacheDir, "*", "opt-0", "json", "__init__.pyc"))
	if err != nil || len(cached) != 1 {
		t.Fatalf("the compiled json package is not in the cache directory: %v, %v", cached, err)
	}
	before, err := os.Stat(cached[0])
	if err != nil {
		t.Fatal(err)
	}
	imports()
	after, err := os.Stat(cached[0])
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the second interpreter rewrote the cache entry instead of reading it")
	}
}

// TestOptionsStdlib imports from stdlib.FS itself. When it carries its
// generated bytecode (release commits), the cache directory stays unused;
// when it does not, the modules compile and are cached.
func TestOptionsStdlib(t *testing.T) {
	_, err := fs.Stat(stdlib.FS, "json/__pycache__/__init__.orochi-315.pyc")
	haveBytecode := err == nil
	cacheDir := t.TempDir()
	it := startTestInterpreter(t, func(o *Options) {
		o.Path = nil
		o.Stdlib = stdlib.FS
		o.StdlibCacheDir = cacheDir
	})
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), importJSONProgram); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if haveBytecode && len(entries) != 0 {
		t.Fatalf("the embedded opt-0 pyc files were not used; cache entries: %v", entries)
	}
	if !haveBytecode && len(entries) == 0 {
		t.Fatal("without embedded bytecode the compiled modules were not cached")
	}
}

func TestOptionsArgsEnvAndPath(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) {
		o.Args = []string{"prog", "x"}
		o.Env = []string{"OROCHI_TEST_ENV=ok"}
		o.Stdin = strings.NewReader("typed input\n")
	})
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.Exec(ctx, `import os, sys
argv = repr(sys.argv)
env = repr(os.environ.get('OROCHI_TEST_ENV'))
missing = repr(os.environ.get('PATH'))
typed = input()
`); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ expr, want string }{
		{"argv", "['prog', 'x']"},
		{"env", "'ok'"},
		{"missing", "None"},
		{"typed", "typed input"},
	} {
		got, err := it.Eval(ctx, test.expr)
		if err != nil {
			t.Fatal(err)
		}
		err = it.Run(ctx, func(th *Thread) error {
			s, err := th.String(got)
			if err != nil {
				return err
			}
			if s != test.want {
				return fmt.Errorf("%s is %q, want %q", test.expr, s, test.want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	path0, err := it.Eval(ctx, "sys.path[0]")
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		s, err := th.String(path0)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(s, filepath.Join("third_party", "cpython-src", "Lib")) {
			return fmt.Errorf("sys.path[0] is %q", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEvalExecAndObjectOperations(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.Exec(ctx, `
data = {'a': [1, 2], 'b': 'text'}
class Thing:
    kind = 'thing'
    def __init__(self): self.x = 7
thing = Thing()
`); err != nil {
		t.Fatal(err)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		main := th.Main()
		thing, err := th.Attr(main, "thing")
		if err != nil {
			return err
		}
		x, err := th.Attr(thing, "x")
		if err != nil {
			return err
		}
		n, err := th.Int(x)
		if err != nil || n != 7 {
			return fmt.Errorf("thing.x = %d, %v", n, err)
		}
		ok, err := th.HasAttr(thing, "kind")
		if err != nil || !ok {
			return fmt.Errorf("HasAttr kind = %v, %v", ok, err)
		}
		ok, err = th.HasAttr(thing, "missing")
		if err != nil || ok {
			return fmt.Errorf("HasAttr missing = %v, %v", ok, err)
		}
		if err := th.SetAttr(thing, "x", th.NewInt(8)); err != nil {
			return err
		}
		x, err = th.Attr(thing, "x")
		if err != nil {
			return err
		}
		n, err = th.Int(x)
		if err != nil || n != 8 {
			return fmt.Errorf("set thing.x = %d, %v", n, err)
		}
		if err := th.DelAttr(thing, "x"); err != nil {
			return err
		}
		ok, err = th.HasAttr(thing, "x")
		if err != nil || ok {
			return fmt.Errorf("deleted attr = %v, %v", ok, err)
		}

		data, err := th.Attr(main, "data")
		if err != nil {
			return err
		}
		key := th.NewStr("a")
		list, err := th.Item(data, key)
		if err != nil {
			return err
		}
		if n, err := th.Len(list); err != nil || n != 2 {
			return fmt.Errorf("len = %d, %v", n, err)
		}
		ok, err = th.Contains(data, key)
		if err != nil || !ok {
			return fmt.Errorf("contains = %v, %v", ok, err)
		}
		var seen []string
		if err := th.Iter(list, func(item Object) error {
			s, err := th.Repr(item)
			seen = append(seen, s)
			return err
		}); err != nil {
			return err
		}
		if strings.Join(seen, ",") != "1,2" {
			return fmt.Errorf("iteration got %v", seen)
		}
		if err := th.SetItem(list, th.NewInt(0), th.NewInt(9)); err != nil {
			return err
		}
		first, err := th.Item(list, th.NewInt(0))
		if err != nil {
			return err
		}
		if n, err := th.Int(first); err != nil || n != 9 {
			return fmt.Errorf("set item = %d, %v", n, err)
		}
		th.DelItem(list, th.NewInt(0))
		if n, err := th.Len(list); err != nil || n != 1 {
			return fmt.Errorf("len after del = %d, %v", n, err)
		}

		cmp, err := th.Compare(th.NewInt(1), LT, th.NewInt(2))
		if err != nil {
			return err
		}
		truth, err := th.Truth(cmp)
		if err != nil || !truth {
			return fmt.Errorf("1 < 2 truth = %v, %v", truth, err)
		}
		typ, err := th.Type(first)
		if err != nil {
			return err
		}
		name, err := th.Attr(typ, "__name__")
		if err != nil {
			return err
		}
		if s, err := th.String(name); err != nil || s != "int" {
			return fmt.Errorf("type name = %q, %v", s, err)
		}
		isint, err := th.IsInstance(first, typ)
		if err != nil || !isint {
			return fmt.Errorf("isinstance = %v, %v", isint, err)
		}
		fn, err := th.Eval("lambda a, b=0: (a, b)")
		if err != nil {
			return err
		}
		called, err := th.CallKw(fn, []Object{th.NewInt(1)}, map[string]Object{"b": th.NewInt(2)})
		if err != nil {
			return err
		}
		if s, err := th.Repr(called); err != nil || s != "(1, 2)" {
			return fmt.Errorf("CallKw result = %q, %v", s, err)
		}
		_, err = th.CallKw(fn, []Object{th.NewInt(1)}, map[string]Object{"a": th.NewInt(2)})
		var callErr *Exception
		if !errors.As(err, &callErr) || callErr.Type != "TypeError" || !strings.Contains(callErr.Message, "multiple values") {
			return fmt.Errorf("duplicate keyword error is %v", err)
		}
		keysFn, err := th.Eval("lambda **kw: list(kw)")
		if err != nil {
			return err
		}
		keysObj, err := th.CallKw(keysFn, nil, map[string]Object{"z": th.NewInt(1), "a": th.NewInt(2)})
		if err != nil {
			return err
		}
		if s, err := th.Repr(keysObj); err != nil || s != "['a', 'z']" {
			return fmt.Errorf("CallKw keyword order = %q, %v", s, err)
		}

		code, err := th.Compile("1 + 1", "probe.py", "eval")
		if err != nil {
			return err
		}
		codetype, err := th.Type(code)
		if err != nil {
			return err
		}
		codename, err := th.Attr(codetype, "__name__")
		if err != nil {
			return err
		}
		if s, err := th.String(codename); err != nil || s != "code" {
			return fmt.Errorf("compile type = %q, %v", s, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestExceptionDetails(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), "def f():\n    raise ValueError('bad')\nf()\n")
	if err == nil {
		t.Fatal("Exec did not return the Python exception")
	}
	var pyerr *Exception
	if !errors.As(err, &pyerr) {
		t.Fatalf("error is %T, not *Exception", err)
	}
	if pyerr.Type != "ValueError" || pyerr.Message != "bad" {
		t.Fatalf("exception is %s: %q", pyerr.Type, pyerr.Message)
	}
	if !strings.Contains(pyerr.Traceback, "Traceback (most recent call last):") ||
		!strings.Contains(pyerr.Traceback, `File "<string>", line 3, in <module>`) ||
		!strings.Contains(pyerr.Traceback, "ValueError: bad") {
		t.Fatalf("traceback:\n%s", pyerr.Traceback)
	}
	if pyerr.Object.IsNone() || !pyerr.Object.valid() {
		t.Fatal("exception object is invalid")
	}
	if got, want := pyerr.Error(), "ValueError: bad"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}

	err = it.Exec(context.Background(), "def outer():\n    class Weird(Exception): pass\n    raise Weird('odd')\nouter()\n")
	pyerr = nil
	if !errors.As(err, &pyerr) {
		t.Fatalf("custom error is %T, not *Exception", err)
	}
	if pyerr.Type != "outer.<locals>.Weird" {
		t.Fatalf("custom exception qualified name is %q", pyerr.Type)
	}
}

func TestHandledExceptionDoesNotImportTraceback(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Run(context.Background(), func(th *Thread) error {
		modules, err := th.Eval("__import__('sys').modules")
		if err != nil {
			return err
		}
		tracebackName := th.NewStr("traceback")
		present, err := th.Contains(modules, tracebackName)
		if err != nil {
			return err
		}
		if present {
			return fmt.Errorf("traceback imported before the probe")
		}

		dict := th.NewDict()
		_, err = th.Item(dict, th.NewStr("missing"))
		var pyerr *Exception
		if !errors.As(err, &pyerr) || pyerr.Type != "KeyError" {
			return fmt.Errorf("missing item error is %T: %v", err, err)
		}
		if pyerr.Traceback != "" {
			return fmt.Errorf("handled exception traceback was formatted: %q", pyerr.Traceback)
		}
		present, err = th.Contains(modules, tracebackName)
		if err != nil {
			return err
		}
		if present {
			return fmt.Errorf("handling KeyError imported traceback")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestThreadTracebackInsideRun(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Run(context.Background(), func(th *Thread) error {
		_, err := th.Eval("1 / 0")
		var pyerr *Exception
		if !errors.As(err, &pyerr) {
			return fmt.Errorf("error is %T, not *Exception: %v", err, err)
		}
		text := th.Traceback(pyerr)
		if !strings.Contains(text, "Traceback (most recent call last):") ||
			!strings.Contains(text, "ZeroDivisionError: division by zero") {
			return fmt.Errorf("formatted traceback:\n%s", text)
		}
		if pyerr.Traceback != text {
			return fmt.Errorf("Traceback field %q is not the returned %q", pyerr.Traceback, text)
		}
		if again := th.Traceback(pyerr); again != text {
			return fmt.Errorf("cached traceback %q is not %q", again, text)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWrappedRunErrorHasTraceback(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Run(context.Background(), func(th *Thread) error {
		_, err := th.Eval("1 / 0")
		return fmt.Errorf("probe: %w", err)
	})
	var pyerr *Exception
	if !errors.As(err, &pyerr) {
		t.Fatalf("error is %T, not *Exception: %v", err, err)
	}
	if !strings.Contains(pyerr.Traceback, "ZeroDivisionError: division by zero") {
		t.Fatalf("wrapped error traceback:\n%s", pyerr.Traceback)
	}
}

// TestDottedHostModule checks that a module of the host with a dotted name is a
// built-in module, and that an interpreter of a program without the packages
// that are part of the executable has only importlib's finders.
func TestDottedHostModule(t *testing.T) {
	mod := NewModule("app.tools", Members{"answer": 42})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
import sys, types
sys.modules['app'] = types.ModuleType('app')
sys.modules['app'].__path__ = []
import app.tools
assert app.tools.answer == 42 and 'app.tools' in sys.builtin_module_names, sys.builtin_module_names
assert app.tools.__spec__.origin == 'built-in', app.tools.__spec__
assert [f.__name__ for f in sys.meta_path] == ['BuiltinImporter', 'FrozenImporter', 'PathFinder'], sys.meta_path
`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestHostModuleAndFunctions(t *testing.T) {
	add := Func("add", func(th *Thread, args Args) (Object, error) {
		var a, b int64
		if err := args.Unpack("add", &a, &b); err != nil {
			return Object{}, err
		}
		return th.NewInt(a + b), nil
	})
	kw := Func("kw", func(th *Thread, args Args) (Object, error) {
		if args.Len() != 0 {
			return Object{}, args.typeError("kw", "kw() takes keyword arguments only")
		}
		x, ok := args.Keyword("x")
		if !ok {
			return Object{}, args.typeError("kw", "kw() missing x")
		}
		return x, nil
	})
	fail := Func("fail", func(th *Thread, args Args) (Object, error) {
		return Object{}, errors.New("go broke")
	})
	raise := Func("raise_value", func(th *Thread, args Args) (Object, error) {
		valueError, err := th.Eval("ValueError")
		if err != nil {
			return Object{}, err
		}
		return Object{}, th.Raise(valueError, "host value")
	})
	badzero := Func("badzero", func(th *Thread, args Args) (Object, error) {
		return Object{}, nil
	})
	mod := NewModule("host", Members{
		"add":         add,
		"kw":          kw,
		"fail":        fail,
		"raise_value": raise,
		"badzero":     badzero,
		"VERSION":     "1.0",
		"answer":      42,
	})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	isBuiltin, builtinErr := it.Eval(ctx, "'host' in __import__('sys').builtin_module_names")
	if builtinErr != nil {
		t.Fatal(builtinErr)
	}
	if !isBuiltin.Is(True) {
		t.Fatal("host module is not in sys.builtin_module_names")
	}
	for _, test := range []struct{ expr, want string }{
		{"host.add(2, 40)", "42"},
		{"host.kw(x='yes')", "'yes'"},
		{"host.VERSION", "'1.0'"},
		{"host.answer", "42"},
		{"type(host.add).__name__", "'builtin_function_or_method'"},
	} {
		if err := it.Exec(ctx, "import host\nresult = "+test.expr+"\n"); err != nil {
			t.Fatalf("%s: %v", test.expr, err)
		}
		result, err := it.Eval(ctx, "result")
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Run(ctx, func(th *Thread) error {
			s, err := th.Repr(result)
			if err != nil {
				return err
			}
			if s != test.want {
				return fmt.Errorf("%s gave %s, want %s", test.expr, s, test.want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := it.Eval(ctx, "host.fail()")
	var pyerr *Exception
	if !errors.As(err, &pyerr) || pyerr.Type != "RuntimeError" || pyerr.Message != "go broke" {
		t.Fatalf("Go error became %v", err)
	}
	_, err = it.Eval(ctx, "host.raise_value()")
	pyerr = nil
	if !errors.As(err, &pyerr) || pyerr.Type != "ValueError" || pyerr.Message != "host value" {
		t.Fatalf("Raise became %v", err)
	}
	_, err = it.Eval(ctx, "host.add(1)")
	pyerr = nil
	if !errors.As(err, &pyerr) || pyerr.Type != "TypeError" || !strings.Contains(pyerr.Message, "takes exactly 2 arguments") {
		t.Fatalf("Unpack arity became %v", err)
	}
	_, err = it.Eval(ctx, "host.badzero()")
	pyerr = nil
	if !errors.As(err, &pyerr) || pyerr.Type != "RuntimeError" || !strings.Contains(pyerr.Message, "invalid object") {
		t.Fatalf("invalid host result became %v", err)
	}
}

func TestFuncOf(t *testing.T) {
	mod := NewModule("reflecthost", Members{
		"add":    FuncOf("add", func(a, b int64) int64 { return a + b }),
		"fail":   FuncOf("fail", func() error { return errors.New("reflected") }),
		"pair":   FuncOf("pair", func() (int64, string, error) { return 3, "x", nil }),
		"prefix": FuncOf("prefix", func(prefix string, rest ...int64) string { return fmt.Sprintf("%s:%d", prefix, len(rest)) }),
	})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	for _, test := range []struct{ expr, want string }{
		{"reflecthost.add(20, 22)", "42"},
		{"reflecthost.pair()", "(3, 'x')"},
		{"reflecthost.prefix('n', 1, 2, 3)", "'n:3'"},
	} {
		if err := it.Exec(ctx, "import reflecthost\nresult = "+test.expr+"\n"); err != nil {
			t.Fatalf("%s: %v", test.expr, err)
		}
		result, err := it.Eval(ctx, "repr(result)")
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Run(ctx, func(th *Thread) error {
			s, err := th.String(result)
			if err != nil {
				return err
			}
			if s != test.want {
				return fmt.Errorf("%s gave %s, want %s", test.expr, s, test.want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := it.Eval(ctx, "reflecthost.fail()")
	var pyerr *Exception
	if !errors.As(err, &pyerr) || pyerr.Type != "RuntimeError" || pyerr.Message != "reflected" {
		t.Fatalf("reflected error became %v", err)
	}
}

func TestConversions(t *testing.T) {
	type record struct {
		Name   string `python:"name"`
		Count  int64  `python:"count"`
		Labels []int64
	}
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.Run(ctx, func(th *Thread) error {
		obj, err := th.FromGo(map[string]any{
			"name":   "answer",
			"count":  42,
			"labels": []int{1, 2},
			"big":    bigIntString("123456789012345678901234567890"),
		})
		if err != nil {
			return err
		}
		if err := th.SetAttr(th.Main(), "converted", obj); err != nil {
			return err
		}
		var rec record
		if err := th.ToGo(obj, &rec); err != nil {
			return err
		}
		if rec.Name != "answer" || rec.Count != 42 || len(rec.Labels) != 2 || rec.Labels[0] != 1 || rec.Labels[1] != 2 {
			return fmt.Errorf("struct round trip: %+v", rec)
		}
		var anymap map[string]any
		if err := th.ToGo(obj, &anymap); err != nil {
			return err
		}
		if anymap["name"] != "answer" || anymap["count"] != int64(42) {
			return fmt.Errorf("map round trip: %#v", anymap)
		}
		bigObj, err := th.Item(obj, th.NewStr("big"))
		if err != nil {
			return err
		}
		bigValue, err := th.BigInt(bigObj)
		if err != nil {
			return err
		}
		if bigValue.String() != "123456789012345678901234567890" {
			return fmt.Errorf("big int is %s", bigValue)
		}

		scalars := map[string]any{"s": "text", "b": true, "f": 1.5, "bytes": []byte("xy"), "none": nil}
		pyScalars, err := th.FromGo(scalars)
		if err != nil {
			return err
		}
		var round map[string]any
		if err := th.ToGo(pyScalars, &round); err != nil {
			return err
		}
		if round["s"] != "text" || round["b"] != true || round["f"] != 1.5 || !bytes.Equal(round["bytes"].([]byte), []byte("xy")) || round["none"] != nil {
			return fmt.Errorf("scalar round trip: %#v", round)
		}
		list, err := th.NewList(th.NewInt(1), th.NewStr("x"), True)
		if err != nil {
			return err
		}
		var slice []any
		if err := th.ToGo(list, &slice); err != nil {
			return err
		}
		if len(slice) != 3 || slice[0] != int64(1) || slice[1] != "x" || slice[2] != true {
			return fmt.Errorf("slice conversion: %#v", slice)
		}
		tuple, err := th.NewTuple(th.NewInt(2), th.NewStr("y"))
		if err != nil {
			return err
		}
		var pair []string
		_ = pair
		var tupleItems []any
		if err := th.ToGo(tuple, &tupleItems); err != nil {
			return err
		}
		if len(tupleItems) != 2 || tupleItems[0] != int64(2) || tupleItems[1] != "y" {
			return fmt.Errorf("tuple conversion: %#v", tupleItems)
		}
		var nilSlice []int
		pyNilSlice, err := th.FromGo(nilSlice)
		if err != nil {
			return err
		}
		if !pyNilSlice.IsNone() {
			return fmt.Errorf("nil slice did not convert to None")
		}
		var nilMap map[string]int
		pyNilMap, err := th.FromGo(nilMap)
		if err != nil {
			return err
		}
		if !pyNilMap.IsNone() {
			return fmt.Errorf("nil map did not convert to None")
		}
		if err := th.ToGo(pyNilSlice, &nilSlice); err != nil || nilSlice != nil {
			return fmt.Errorf("None to slice = %#v, %v", nilSlice, err)
		}
		large, err := th.Eval(strconv.FormatUint(math.MaxUint64, 10))
		if err != nil {
			return err
		}
		var u uint64
		if err := th.ToGo(large, &u); err != nil || u != math.MaxUint64 {
			return fmt.Errorf("uint64 conversion = %d, %v", u, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		if err := th.Exec(`
class Index:
    def __index__(self): return 5
class Truthy:
    def __bool__(self): return True
index_obj = Index()
truthy = Truthy()
`); err != nil {
			return err
		}
		main := th.Main()
		indexObj, err := th.Attr(main, "index_obj")
		if err != nil {
			return err
		}
		if n, err := th.Int(indexObj); err != nil || n != 5 {
			return fmt.Errorf("__index__ conversion = %d, %v", n, err)
		}
		truthy, err := th.Attr(main, "truthy")
		if err != nil {
			return err
		}
		if ok, err := th.Bool(truthy); err != nil || !ok {
			return fmt.Errorf("__bool__ conversion = %v, %v", ok, err)
		}
		if _, err := th.Int(th.NewStr("1")); err == nil {
			return fmt.Errorf("Int accepted a str")
		} else {
			var pyerr *Exception
			if !errors.As(err, &pyerr) || pyerr.Type != "TypeError" || pyerr.Message != "'str' object cannot be interpreted as an integer" {
				return fmt.Errorf("Int(str) error is %v", err)
			}
		}
		if _, err := th.String(th.NewInt(1)); err == nil {
			return fmt.Errorf("String accepted an int")
		}
		if _, err := th.Bytes(th.NewStr("x")); err == nil {
			return fmt.Errorf("Bytes accepted a str")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestRecursiveValueConversions checks that values that contain themselves
// convert to an error in either direction, where unbounded recursion would
// overflow Go's stack, which is fatal and cannot be recovered.
func TestRecursiveValueConversions(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `cycle_list = []
cycle_list.append(cycle_list)
cycle_dict = {}
cycle_dict['self'] = cycle_dict
`); err != nil {
		t.Fatal(err)
	}
	type node struct {
		Next *node
	}
	loop := &node{}
	loop.Next = loop
	selfMap := map[string]any{}
	selfMap["self"] = selfMap
	if err := it.Run(context.Background(), func(th *Thread) error {
		for _, x := range []any{loop, selfMap} {
			if _, err := th.FromGo(x); err == nil || !strings.Contains(err.Error(), "recursive") {
				return fmt.Errorf("FromGo(%T) of a cyclic value is %v", x, err)
			}
		}
		var anyValue any
		var anySlice []any
		var anyMap map[string]any
		for _, test := range []struct {
			name string
			dsts []any
		}{
			{"cycle_list", []any{&anyValue, &anySlice}},
			{"cycle_dict", []any{&anyValue, &anyMap}},
		} {
			obj, err := th.Eval(test.name)
			if err != nil {
				return err
			}
			for _, dst := range test.dsts {
				if err := th.ToGo(obj, dst); err == nil || !strings.Contains(err.Error(), "recursive") {
					return fmt.Errorf("ToGo(%s, %T) is %v", test.name, dst, err)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func bigIntString(s string) *big.Int {
	x, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad test integer")
	}
	return x
}

func TestObjectsValidationAndThreadMisuse(t *testing.T) {
	it := startTestInterpreter(t, nil)
	ctx := context.Background()
	var old Object
	if err := it.Run(ctx, func(th *Thread) error {
		var err error
		old, err = th.Eval("40 + 2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Objects may be kept between Runs.
	if err := it.Run(ctx, func(th *Thread) error {
		n, err := th.Int(old)
		if err != nil || n != 42 {
			return fmt.Errorf("kept object = %d, %v", n, err)
		}
		if !None.IsNone() || !True.Is(True) || True.Is(False) {
			return fmt.Errorf("singleton objects are wrong")
		}
		if _, err := th.Int(Object{}); err == nil {
			return fmt.Errorf("zero Object accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var saved *Thread
	if err := it.Run(ctx, func(th *Thread) error {
		saved = th
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertPanics(t, "thread after Run", func() { saved.check() })
	closeTestInterpreter(t, it)
	assertPanics(t, "thread after Close", func() { saved.check() })

	second := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, second)
	if err := second.Run(ctx, func(th *Thread) error {
		if _, err := th.Int(old); err == nil {
			return fmt.Errorf("object of another interpreter accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func assertPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s did not panic", name)
		}
	}()
	fn()
}

func TestNestedRunDetected(t *testing.T) {
	it := startTestInterpreter(t, nil)
	err := it.Run(context.Background(), func(th *Thread) error {
		return it.Run(context.Background(), func(*Thread) error { return nil })
	})
	if err == nil || !strings.Contains(err.Error(), "nested Run") {
		t.Fatalf("nested Run error is %v", err)
	}
	closeTestInterpreter(t, it)

	var hostInterp *testInterpreter
	nested := Func("nested", func(th *Thread, args Args) (Object, error) {
		err := hostInterp.Run(context.Background(), func(*Thread) error { return nil })
		if err == nil {
			return Object{}, errors.New("nested Run was accepted")
		}
		return th.NewStr(err.Error()), nil
	})
	mod := NewModule("hostnested", Members{"nested": nested})
	hostInterp = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, hostInterp)
	result, err := hostInterp.Eval(context.Background(), "__import__('hostnested').nested()")
	if err != nil {
		t.Fatal(err)
	}
	if err := hostInterp.Run(context.Background(), func(th *Thread) error {
		s, err := th.String(result)
		if err != nil {
			return err
		}
		if !strings.Contains(s, "nested Run") {
			return fmt.Errorf("host nested Run error is %q", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentRuns(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		worker := worker
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := it.Run(ctx, func(th *Thread) error {
				if err := th.Exec("import time\n"); err != nil {
					return err
				}
				for j := 0; j < 5; j++ {
					if err := th.Exec("time.sleep(0.001)"); err != nil {
						return err
					}
				}
				return th.Exec(fmt.Sprintf("worker_%d = %d", worker, worker*10))
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for worker := 0; worker < workers; worker++ {
		got, err := it.Eval(ctx, fmt.Sprintf("worker_%d", worker))
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Run(ctx, func(th *Thread) error {
			n, err := th.Int(got)
			if err != nil || n != int64(worker*10) {
				return fmt.Errorf("worker_%d = %d, %v", worker, n, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPythonThreadsOutliveRunAndCloseWaits(t *testing.T) {
	it := startTestInterpreter(t, nil)
	ctx := context.Background()
	if err := it.Exec(ctx, `import threading, time
result = []
def worker():
    time.sleep(0.04)
    result.append('done')
thread = threading.Thread(target=worker)
thread.start()
`); err != nil {
		t.Fatal(err)
	}
	// The first Run has ended. The Python thread still runs because no host
	// Run holds the GIL; a later Run observes its result. Poll for it rather
	// than sleeping a fixed time, which a loaded machine could outlast.
	var got Object
	deadline := time.Now().Add(30 * time.Second)
	for {
		var err error
		got, err = it.Eval(ctx, "result")
		if err != nil {
			t.Fatal(err)
		}
		done := false
		if err := it.Run(ctx, func(th *Thread) error {
			n, err := th.Len(got)
			done = n != 0
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the Python thread did not finish between Runs")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		s, err := th.Repr(got)
		if err != nil {
			return err
		}
		if s != "['done']" {
			return fmt.Errorf("result is %s", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Start another non-daemon thread and check that Close waits for it. The
	// time is taken before the thread starts, so Close cannot return in less
	// than the thread's sleep however long the start takes.
	started := time.Now()
	if err := it.Exec(ctx, `import threading, time
def slow():
    time.sleep(0.2)
threading.Thread(target=slow, daemon=False).start()
`); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
	if elapsed := time.Since(started); elapsed < 190*time.Millisecond {
		t.Fatalf("Close returned after %s without waiting for the non-daemon thread", elapsed)
	}
}

func TestRunFileAndRunModule(t *testing.T) {
	root := filepath.Join(".cache", "tmp", "orochi-api-test")
	if err := os.MkdirAll(filepath.Join(root, "pylib"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "script.py")
	if err := os.WriteFile(script, []byte(`import sys
print('file argv', repr(sys.argv))
print('file path0', repr(sys.path[0]))
print('file file', repr(__file__))
print('file loader', type(__loader__).__name__)
ran_file = True
`), 0o644); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "pylib", "apimodule.py")
	if err := os.WriteFile(module, []byte(`import sys
print('module argv tail', repr(sys.argv[1:]), flush=True)
print('module argv0 suffix', sys.argv[0].endswith('apimodule.py'), flush=True)
print('module main value', repr(globals().get('preexisting')), flush=True)
print('module name', repr(__name__), flush=True)
module_ran = True
`), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	it := startTestInterpreter(t, func(o *Options) {
		o.Args = []string{"original", "keep"}
		o.Path = []string{lib, filepath.Join(root, "pylib")}
	})
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.RunFile(ctx, script); err != nil {
		t.Fatal(err)
	}
	if err := it.Exec(ctx, "preexisting = 'visible'"); err != nil {
		t.Fatal(err)
	}
	if err := it.RunModule(ctx, "apimodule", "a", "b"); err != nil {
		t.Fatal(err)
	}
	out := it.stdout.String()
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	absScript, err := filepath.Abs(script)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"file argv ['" + script + "', 'keep']",
		"file path0 '" + absRoot + "'",
		"file file '" + absScript + "'",
		"file loader SourceFileLoader",
		"module argv tail ['a', 'b']",
		"module argv0 suffix True",
		"module main value 'visible'",
		"module name '__main__'",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout does not contain %q:\n%s", want, out)
		}
	}
	moduleRan, err := it.Eval(ctx, "module_ran")
	if err != nil {
		t.Fatal(err)
	}
	if !moduleRan.Is(True) {
		t.Fatal("module executed by RunModule did not share __main__")
	}

	// RunFile restores the embedding sys.argv and sys.path after the run.
	if err := it.Run(ctx, func(th *Thread) error {
		argv, err := th.Eval("sys.argv")
		if err != nil {
			return err
		}
		if s, err := th.Repr(argv); err != nil || s != "['original', 'keep']" {
			return fmt.Errorf("restored sys.argv = %q, %v", s, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSystemExitFormatting(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	err := it.Exec(ctx, "raise SystemExit(2)")
	var pyerr *Exception
	if !errors.As(err, &pyerr) {
		t.Fatalf("SystemExit did not become an Exception: %v", err)
	}
	if pyerr.Type != "SystemExit" || pyerr.Message != "2" || pyerr.Traceback != "" {
		t.Fatalf("integer SystemExit is %#v with traceback %q", pyerr, pyerr.Traceback)
	}
	err = it.Exec(ctx, "raise SystemExit('bye')")
	pyerr = nil
	if !errors.As(err, &pyerr) {
		t.Fatalf("string SystemExit did not become an Exception: %v", err)
	}
	if pyerr.Traceback != "bye\n" {
		t.Fatalf("string SystemExit output is %q", pyerr.Traceback)
	}
}

func TestHostModulesArePerInterpreter(t *testing.T) {
	firstMod := NewModule("versioned", Members{"value": 1})
	first := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{firstMod} })
	got, err := first.Eval(context.Background(), "__import__('versioned').value")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Run(context.Background(), func(th *Thread) error {
		n, err := th.Int(got)
		if err != nil || n != 1 {
			return fmt.Errorf("first module value = %d, %v", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, first)

	secondMod := NewModule("versioned", Members{"value": 2})
	second := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{secondMod} })
	defer closeTestInterpreter(t, second)
	got, err = second.Eval(context.Background(), "__import__('versioned').value")
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Run(context.Background(), func(th *Thread) error {
		n, err := th.Int(got)
		if err != nil || n != 2 {
			return fmt.Errorf("second module value = %d, %v", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// regexProgram runs the same compiled patterns (str, bytes, bytearray and
// the LOCALE flag, which read the C library locale) from four Python threads
// and then from the main one.
const regexProgram = `import re, threading
text = ' '.join('user%d@host%d.com' % (i, i) for i in range(60))
btext = text.encode()
p = re.compile(r'(\w+)@(\w+)\.com')
bp = re.compile(rb'(\w+)@(\w+)\.com')
lp = re.compile(rb'\w+@', re.LOCALE)

def check():
    assert len(p.findall(text)) == 60
    assert p.sub(r'\2', text).split()[5] == 'host5'
    assert p.sub(lambda m: m.group(1).upper(), text).split()[7] == 'USER7'
    assert len(list(p.finditer(text))) == 60
    assert bp.search(bytearray(btext), 20).span(2) == (22, 27)
    assert len(lp.findall(btext)) == 60

errors = []
def work():
    try:
        for _ in range(8):
            check()
    except BaseException as e:
        errors.append(repr(e))

threads = [threading.Thread(target=work) for _ in range(4)]
for t in threads:
    t.start()
for t in threads:
    t.join()
assert not errors, errors
check()
`

// TestRegexSequentialInterpretersAndThreads runs the _sre module in two
// interpreters one after the other, each with Python threads and with
// concurrent Runs: the module state and the C locale that the engine reads
// belong to the interpreter, and no match state is shared between calls.
func TestRegexSequentialInterpretersAndThreads(t *testing.T) {
	for round := 0; round < 2; round++ {
		it := startTestInterpreter(t, nil)
		ctx := context.Background()
		if err := it.Exec(ctx, regexProgram); err != nil {
			t.Fatalf("round %d: %v\nstderr:\n%s", round, err, it.stderr.String())
		}
		var wg sync.WaitGroup
		errs := make(chan error, 3)
		for worker := 0; worker < cap(errs); worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- it.Exec(ctx, "for _ in range(5):\n    check()\n")
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v\nstderr:\n%s", round, err, it.stderr.String())
			}
		}
		closeTestInterpreter(t, it)
	}
}

func TestInvalidHostModules(t *testing.T) {
	if _, err := New(Options{Modules: []*Module{NewModule("sys", nil)}}); err == nil {
		t.Fatal("a host module named sys was accepted")
	}
	if _, err := New(Options{Modules: []*Module{nil}}); err == nil {
		t.Fatal("a nil host module was accepted")
	}
	dup := NewModule("dup", nil)
	if _, err := New(Options{Modules: []*Module{dup, dup}}); err == nil {
		t.Fatal("duplicate host modules were accepted")
	}
}

func TestHostFunctionRunsDuringCloseAtexit(t *testing.T) {
	called := false
	exitfn := Func("exitfn", func(th *Thread, args Args) (Object, error) {
		called = true
		return None, nil
	})
	mod := NewModule("atexit_host", Members{"exitfn": exitfn})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	if err := it.Exec(context.Background(), "import atexit, atexit_host\natexit.register(atexit_host.exitfn)\n"); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
	if !called {
		t.Fatal("host function registered with atexit did not run during Close")
	}
}

func pyBoolObject(x bool) Object {
	if x {
		return True
	}
	return False
}

func TestObjectOperationsSameAsCPython(t *testing.T) {
	prelude := `
class P:
    @property
    def x(self): raise ValueError('prop broke')
    @property
    def ro(self): return 1
class LenNeg:
    def __len__(self): return -1
class LenStr:
    def __len__(self): return 'x'
class ContainsErr:
    def __contains__(self, x): raise ValueError('contains broke')
class TruthErr:
    def __bool__(self): raise ValueError('truth broke')
class ReprErr:
    def __repr__(self): raise ValueError('repr broke')
class StrErr:
    def __str__(self): raise ValueError('str broke')
obj = object()
p = P()
`
	cpythonSource := prelude + `
def show(label, fn):
    try:
        print(label, 'ok', repr(fn()))
    except Exception as e:
        print(label, 'err', type(e).__name__, str(e))
show('getattr-missing', lambda: getattr(obj, 'missing'))
show('getattr-error', lambda: p.x)
show('setattr-readonly', lambda: setattr(p, 'ro', 2))
show('delattr-missing', lambda: (lambda o: o.__delattr__('missing'))(obj))
show('call-noncallable', lambda: obj())
show('item-missing', lambda: {}['x'])
show('item-type', lambda: [1]['x'])
show('setitem-type', lambda: (1,).__setitem__(0, 2))
show('len-negative', lambda: len(LenNeg()))
show('len-string', lambda: len(LenStr()))
show('contains-error', lambda: 1 in ContainsErr())
show('iter-object', lambda: iter(obj).__next__())
show('compare-unsupported', lambda: object() < object())
show('truth-error', lambda: bool(TruthErr()))
show('repr-error', lambda: repr(ReprErr()))
show('str-error', lambda: str(StrErr()))
show('isinstance-error', lambda: isinstance(obj, 1))
show('type-object', lambda: type(obj))
`
	cmd := cpytest.Command(t, "-c", cpythonSource)
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("CPython probe: %v\nstderr:\n%s", err, wantErr.String())
	}

	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.Exec(ctx, prelude); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	if err := it.Run(ctx, func(th *Thread) error {
		main := th.Main()
		get := func(name string) (Object, error) { return th.Attr(main, name) }
		obj, err := get("obj")
		if err != nil {
			return err
		}
		p, err := get("p")
		if err != nil {
			return err
		}
		show := func(label string, result Object, err error) error {
			if err != nil {
				var pyerr *Exception
				if !errors.As(err, &pyerr) {
					return fmt.Errorf("%s: non-Python error %w", label, err)
				}
				fmt.Fprintf(&got, "%s err %s %s\n", label, pyerr.Type, pyerr.Message)
				return nil
			}
			repr, err := th.Repr(result)
			if err != nil {
				return fmt.Errorf("%s: repr of result: %w", label, err)
			}
			fmt.Fprintf(&got, "%s ok %s\n", label, repr)
			return nil
		}
		eval := func(expr string) (Object, error) { return th.Eval(expr) }
		lenneg, err := eval("LenNeg()")
		if err != nil {
			return err
		}
		lenstr, err := eval("LenStr()")
		if err != nil {
			return err
		}
		containserr, err := eval("ContainsErr()")
		if err != nil {
			return err
		}
		trutherr, err := eval("TruthErr()")
		if err != nil {
			return err
		}
		reprerr, err := eval("ReprErr()")
		if err != nil {
			return err
		}
		strerr, err := eval("StrErr()")
		if err != nil {
			return err
		}
		emptydict, err := eval("{}")
		if err != nil {
			return err
		}
		list, err := eval("[1]")
		if err != nil {
			return err
		}
		tupleobj, err := eval("(1,)")
		if err != nil {
			return err
		}

		steps := []func() error{
			func() error { r, e := th.Attr(obj, "missing"); return show("getattr-missing", r, e) },
			func() error { r, e := th.Attr(p, "x"); return show("getattr-error", r, e) },
			func() error { return show("setattr-readonly", Object{}, th.SetAttr(p, "ro", th.NewInt(2))) },
			func() error { return show("delattr-missing", Object{}, th.DelAttr(obj, "missing")) },
			func() error { r, e := th.Call(obj); return show("call-noncallable", r, e) },
			func() error { r, e := th.Item(emptydict, th.NewStr("x")); return show("item-missing", r, e) },
			func() error { r, e := th.Item(list, th.NewStr("x")); return show("item-type", r, e) },
			func() error {
				r, e := th.CallMethod(tupleobj, "__setitem__", th.NewInt(0), th.NewInt(2))
				return show("setitem-type", r, e)
			},
			func() error { n, e := th.Len(lenneg); return show("len-negative", th.NewInt(int64(n)), e) },
			func() error { n, e := th.Len(lenstr); return show("len-string", th.NewInt(int64(n)), e) },
			func() error {
				x, e := th.Contains(containserr, th.NewInt(1))
				return show("contains-error", pyBoolObject(x), e)
			},
			func() error {
				itobj, e := th.Eval("iter(obj)")
				if e != nil {
					return show("iter-object", Object{}, e)
				}
				r, e := th.CallMethod(itobj, "__next__")
				return show("iter-object", r, e)
			},
			func() error { r, e := th.Compare(obj, LT, obj); return show("compare-unsupported", r, e) },
			func() error {
				x, e := th.Truth(trutherr)
				return show("truth-error", pyBoolObject(x), e)
			},
			func() error { s, e := th.Repr(reprerr); return show("repr-error", th.NewStr(s), e) },
			func() error { s, e := th.Str(strerr); return show("str-error", th.NewStr(s), e) },
			func() error {
				x, e := th.IsInstance(obj, th.NewInt(1))
				return show("isinstance-error", pyBoolObject(x), e)
			},
			func() error { r, e := th.Type(obj); return show("type-object", r, e) },
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got.String() != wantOut.String() {
		t.Fatalf("object operations differ from CPython:\n--- got ---\n%s\n--- want ---\n%s", got.String(), wantOut.String())
	}
}

func TestScalarConversionsSameAsCPython(t *testing.T) {
	prelude := `
import operator
class Index:
    def __index__(self): return 5
class BadIndex:
    def __index__(self): return 'x'
class Floaty:
    def __float__(self): return 2.5
class Truthy:
    def __bool__(self): return True
class TruthErr:
    def __bool__(self): raise ValueError('truth broke')
`
	cpythonSource := "import math\n" + prelude + `
def show(label, fn):
    try:
        print(label, 'ok', repr(fn()))
    except Exception as e:
        print(label, 'err', type(e).__name__, str(e))
show('int-index', lambda: operator.index(Index()))
show('int-badindex', lambda: operator.index(BadIndex()))
show('int-str', lambda: operator.index('1'))
show('float-floaty', lambda: float(Floaty()))
show('float-string', lambda: math.ceil('2.5'))
show('float-object', lambda: math.ceil(object()))
show('bool-truthy', lambda: bool(Truthy()))
show('bool-error', lambda: bool(TruthErr()))
`
	cmd := cpytest.Command(t, "-c", cpythonSource)
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("CPython conversion probe: %v\nstderr:\n%s", err, wantErr.String())
	}

	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	if err := it.Exec(ctx, prelude); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	if err := it.Run(ctx, func(th *Thread) error {
		show := func(label string, result Object, err error) error {
			if err != nil {
				var pyerr *Exception
				if !errors.As(err, &pyerr) {
					return fmt.Errorf("%s: non-Python error %w", label, err)
				}
				fmt.Fprintf(&got, "%s err %s %s\n", label, pyerr.Type, pyerr.Message)
				return nil
			}
			repr, err := th.Repr(result)
			if err != nil {
				return fmt.Errorf("%s: repr of result: %w", label, err)
			}
			fmt.Fprintf(&got, "%s ok %s\n", label, repr)
			return nil
		}
		eval := func(expr string) Object {
			obj, err := th.Eval(expr)
			if err != nil {
				t.Fatal(err)
			}
			return obj
		}
		indexObj := eval("Index()")
		badIndex := eval("BadIndex()")
		floaty := eval("Floaty()")
		truthy := eval("Truthy()")
		truthErr := eval("TruthErr()")
		objectObj := eval("object()")
		steps := []func() error{
			func() error { n, e := th.Int(indexObj); return show("int-index", th.NewInt(n), e) },
			func() error { n, e := th.Int(badIndex); return show("int-badindex", th.NewInt(n), e) },
			func() error { n, e := th.Int(th.NewStr("1")); return show("int-str", th.NewInt(n), e) },
			func() error { x, e := th.Float(floaty); return show("float-floaty", mustFromGo(th, x), e) },
			func() error { x, e := th.Float(th.NewStr("2.5")); return show("float-string", mustFromGo(th, x), e) },
			func() error { x, e := th.Float(objectObj); return show("float-object", mustFromGo(th, x), e) },
			func() error { x, e := th.Bool(truthy); return show("bool-truthy", pyBoolObject(x), e) },
			func() error { x, e := th.Bool(truthErr); return show("bool-error", pyBoolObject(x), e) },
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got.String() != wantOut.String() {
		t.Fatalf("scalar conversions differ from CPython:\n--- got ---\n%s\n--- want ---\n%s", got.String(), wantOut.String())
	}
}

func mustFromGo(t *Thread, x any) Object {
	obj, err := t.FromGo(x)
	if err != nil {
		panic(err)
	}
	return obj
}

func TestOptionsStdio(t *testing.T) {
	it := startTestInterpreter(t, nil)
	if err := it.Exec(context.Background(), `import sys
print('to stdout')
print('to stderr', file=sys.stderr)
sys.stdout.flush()
sys.stderr.flush()
`); err != nil {
		t.Fatal(err)
	}
	if got := it.stdout.String(); got != "to stdout\n" {
		t.Fatalf("stdout is %q", got)
	}
	if got := it.stderr.String(); got != "to stderr\n" {
		t.Fatalf("stderr is %q", got)
	}
	closeTestInterpreter(t, it)
}

func TestExceptionTracebackSameAsCPython(t *testing.T) {
	root := filepath.Join(".cache", "tmp", "orochi-api-test")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "traceback_probe.py")
	src := "def f():\n    raise ValueError('bad')\n\ndef g():\n    f()\n\ng()\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Command(t, file)
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err == nil {
		t.Fatal("CPython probe unexpectedly succeeded")
	}

	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.RunFile(context.Background(), file)
	var pyerr *Exception
	if !errors.As(err, &pyerr) {
		t.Fatalf("error is %T, not *Exception: %v", err, err)
	}
	if pyerr.Traceback != wantErr.String() {
		t.Fatalf("traceback differs from CPython:\n--- got ---\n%s\n--- want ---\n%s", pyerr.Traceback, wantErr.String())
	}
}

func TestCloseWhileRunActive(t *testing.T) {
	it := startTestInterpreter(t, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- it.Run(context.Background(), func(*Thread) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	if err := it.Close(); err == nil || !strings.Contains(err.Error(), "Run is active") {
		t.Fatalf("Close during Run is %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
}

func TestImportCompileAndConstructors(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()
	jsonModule, err := it.Import(ctx, "json")
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		name, err := th.Attr(jsonModule, "__name__")
		if err != nil {
			return err
		}
		if s, err := th.String(name); err != nil || s != "json" {
			return fmt.Errorf("Interpreter.Import name = %q, %v", s, err)
		}
		again, err := th.Import("json")
		if err != nil {
			return err
		}
		if !again.Is(jsonModule) {
			return fmt.Errorf("Thread.Import did not return the cached module")
		}

		if b, err := th.Bytes(th.NewBytes([]byte{'a', 0, 'z'})); err != nil || !bytes.Equal(b, []byte{'a', 0, 'z'}) {
			return fmt.Errorf("NewBytes/Bytes = %v, %v", b, err)
		}
		dict := th.NewDict()
		if err := th.SetItem(dict, th.NewStr("x"), th.NewInt(3)); err != nil {
			return err
		}
		if s, err := th.Repr(dict); err != nil || s != "{'x': 3}" {
			return fmt.Errorf("NewDict = %q, %v", s, err)
		}
		if _, err := th.Compile("if", "bad.py", "eval"); err != nil {
			var pyerr *Exception
			if !errors.As(err, &pyerr) || pyerr.Type != "SyntaxError" {
				return fmt.Errorf("Compile syntax error is %v", err)
			}
		} else {
			return fmt.Errorf("Compile accepted invalid syntax")
		}
		if _, err := th.Compile("1", "x.py", "badmode"); err == nil {
			return fmt.Errorf("Compile accepted an invalid mode")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSiteOption(t *testing.T) {
	withoutSite := startTestInterpreter(t, nil)
	obj, err := withoutSite.Eval(context.Background(), "'site' in __import__('sys').modules")
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Is(False) {
		t.Fatal("site imported when Site is false")
	}
	closeTestInterpreter(t, withoutSite)

	withSite := startTestInterpreter(t, func(o *Options) { o.Site = true })
	defer closeTestInterpreter(t, withSite)
	obj, err = withSite.Eval(context.Background(), "'site' in __import__('sys').modules")
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Is(True) {
		t.Fatal("site not imported when Site is true")
	}
}

var benchIntSink int64
var benchObjectSink Object

// BenchmarkHostFunctionPythonLoop measures one Python-to-Go host call with
// two int arguments. The Python loop executes b.N calls in one Run; the
// custom ns/call metric is the meaningful number (ns/op is the whole loop).
func BenchmarkHostFunctionPythonLoop(b *testing.B) {
	add := Func("add", func(th *Thread, args Args) (Object, error) {
		x, err := th.Int(args.Arg(0))
		if err != nil {
			return Object{}, err
		}
		y, err := th.Int(args.Arg(1))
		if err != nil {
			return Object{}, err
		}
		return th.NewInt(x + y), nil
	})
	mod := NewModule("hostbench", Members{"add": add})
	it := startTestInterpreter(b, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(b, it)
	ctx := context.Background()
	if err := it.Exec(ctx, "add = __import__('hostbench').add"); err != nil {
		b.Fatal(err)
	}
	code := fmt.Sprintf("for _ in range(%d): add(1, 2)", b.N)
	b.ResetTimer()
	if err := it.Exec(ctx, code); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
	if b.N != 0 {
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N), "ns/call")
	}
}

// BenchmarkThreadCallPythonFunction measures one Go-to-Python Thread.Call
// of a Python function with two int arguments.
func BenchmarkThreadCallPythonFunction(b *testing.B) {
	it := startTestInterpreter(b, nil)
	defer closeTestInterpreter(b, it)
	ctx := context.Background()
	if err := it.Exec(ctx, "def pyadd(a, b): return a + b"); err != nil {
		b.Fatal(err)
	}
	if err := it.Run(ctx, func(th *Thread) error {
		fn, err := th.Eval("pyadd")
		if err != nil {
			return err
		}
		one := th.NewInt(1)
		two := th.NewInt(2)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			result, err := th.Call(fn, one, two)
			if err != nil {
				return err
			}
			benchObjectSink = result
		}
		b.StopTimer()
		return nil
	}); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkThreadIntSmall measures one Thread.Int conversion of a small int.
func BenchmarkThreadIntSmall(b *testing.B) {
	it := startTestInterpreter(b, nil)
	defer closeTestInterpreter(b, it)
	if err := it.Run(context.Background(), func(th *Thread) error {
		small := th.NewInt(42)
		var x int64
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var err error
			x, err = th.Int(small)
			if err != nil {
				return err
			}
		}
		b.StopTimer()
		benchIntSink = x
		return nil
	}); err != nil {
		b.Fatal(err)
	}
}

// TestCloseFinalizesLiveObjects: Close finalizes what the program still
// holds, as Py_FinalizeEx does: the `__del__` of an instance runs and a file
// that was written and never closed is flushed.
func TestCloseFinalizesLiveObjects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the io module is not built on windows")
	}
	path := filepath.Join(t.TempDir(), "unclosed.txt")
	it := startTestInterpreter(t, nil)
	err := it.Exec(context.Background(), `
class A:
    def __del__(self):
        print("del A")
a = A()
f = open(`+strconv.Quote(path)+`, "w")
f.write("flushed by Close")
print("before Close")
`)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); len(data) != 0 {
		t.Fatalf("the file has %q before Close, want nothing (buffered)", data)
	}
	if err := it.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := it.stdout.String(), "before Close\ndel A\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "flushed by Close" {
		t.Errorf("the file has %q after Close, want %q", data, "flushed by Close")
	}
}

// TestCloseTakesBackLocks checks that Close ends when threads that can no
// longer run hold the import lock or the warnings lock, or wait for one,
// and the finalizers take them: a thread that ended holding a lock, and a
// daemon thread that holds one when the finalization stops it, with three
// that wait for it. The threads that waited end too.
func TestCloseTakesBackLocks(t *testing.T) {
	const finalizer = `
class Finalizer:
    def __del__(self):
        _imp.acquire_lock()
        _imp.release_lock()
        try:
            import colorsys
        except ImportError as e:
            print(e)
        warnings.warn("at Close")
        print("finalized")
finalizer = Finalizer()
`
	cases := []struct{ name, code string }{
		{"import lock of an ended thread", `
t = threading.Thread(target=_imp.acquire_lock)
t.start()
t.join()
`},
		{"warnings lock of an ended thread", `
t = threading.Thread(target=_warnings._acquire_lock)
t.start()
t.join()
`},
		{"import lock of a daemon thread", `
held = threading.Event()
def hold():
    _imp.acquire_lock()
    held.set()
    while True:
        pass
threading.Thread(target=hold, daemon=True).start()
held.wait()
waiting = threading.Semaphore(0)
def wait():
    waiting.release()
    _imp.acquire_lock()
for _ in range(3):
    threading.Thread(target=wait, daemon=True).start()
for _ in range(3):
    waiting.acquire()
time.sleep(0.1)
`},
		{"warnings lock of a daemon thread", `
held = threading.Event()
def hold():
    _warnings._acquire_lock()
    held.set()
    while True:
        pass
threading.Thread(target=hold, daemon=True).start()
held.wait()
waiting = threading.Semaphore(0)
def wait():
    waiting.release()
    _warnings._acquire_lock()
for _ in range(3):
    threading.Thread(target=wait, daemon=True).start()
for _ in range(3):
    waiting.acquire()
time.sleep(0.1)
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runtime.GC()
			before := runtime.NumGoroutine()
			it := startTestInterpreter(t, nil)
			// The callbacks of importlib for the locks of the modules take the
			// import lock: none may be left for the threads.
			code := "import _imp, _warnings, gc, threading, time, warnings\ngc.collect()\n" + finalizer + c.code
			if err := it.Exec(context.Background(), code); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- it.Close() }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(hangTime):
				t.Fatal("Close did not end")
			}
			// The import takes the lock, and fails as in CPython.
			const want = "sys.meta_path is None, Python is likely shutting down\nfinalized\n"
			if got := it.stdout.String(); got != want {
				t.Errorf("stdout %q, want %q", got, want)
			}
			if got := it.stderr.String(); !strings.Contains(got, "UserWarning: at Close") {
				t.Errorf("stderr %q, want the warning of the finalizer", got)
			}
			deadline := time.Now().Add(hangTime)
			after := runtime.NumGoroutine()
			for ; after > before+2 && time.Now().Before(deadline); after = runtime.NumGoroutine() {
				time.Sleep(10 * time.Millisecond)
			}
			if after > before+2 {
				t.Errorf("goroutines: %d before the interpreter, %d after Close", before, after)
			}
		})
	}
}

// TestCloseRaisesForLocks checks that Close ends when code that runs during the
// finalization waits for a lock that a daemon thread held when the finalization
// stopped it, also for that of a module which the thread was importing. The wait
// raises PythonFinalizationError.
func TestCloseRaisesForLocks(t *testing.T) {
	const held = `
import threading
class Finalizer:
    def __init__(self, lock):
        self.lock = lock; ready = threading.Event()
        def hold(): lock.acquire(); ready.set(); threading.Event().wait()
        threading.Thread(target=hold, daemon=True).start(); ready.wait()
    def __del__(self):
        print(self.lock.acquire(False))
        for limit in -1, 3600:
            try: self.lock.acquire(timeout=limit)
            except RuntimeError as e: print(type(e).__name__, e)
`
	const raised = "PythonFinalizationError cannot acquire lock at interpreter finalization\n"
	cases := []struct{ name, code, want string }{
		{"Lock", held + "finalizer = Finalizer(threading.Lock())", "False\n" + raised + raised},
		{"RLock", held + "finalizer = Finalizer(threading.RLock())", "False\n" + raised + raised},
		{"import", `
import importlib.machinery, sys, threading
class Slow:
    importing = threading.Event()
    def find_spec(self, name, path, target=None):
        if name == "slow": return importlib.machinery.ModuleSpec(name, self)
    def create_module(self, spec): return None
    def exec_module(self, module): self.importing.set(); threading.Event().wait()
sys.meta_path.insert(0, Slow())
threading.Thread(target=__import__, args=("slow",), daemon=True).start()
Slow.importing.wait()
class Out:
    out = sys.stdout
    def write(self, s): return self.out.write(s)
    def flush(self): # the finalization calls it before it clears the modules
        if sys.is_finalizing():
            try: import slow
            except RuntimeError as e: self.out.write(f"{type(e).__name__} {e}\n")
        self.out.flush()
sys.stdout = Out()
`, raised},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			if err := it.Exec(context.Background(), c.code); err != nil {
				t.Fatal(err)
			}
			mustReturn(t, "Close", func() {
				if err := it.Close(); err != nil {
					t.Error(err)
				}
			})
			if got := it.stdout.String(); got != c.want {
				t.Errorf("stdout %q, want %q", got, c.want)
			}
		})
	}
}

// TestEndInterpreterTakesBackLocks is TestCloseTakesBackLocks for the end
// of a subinterpreter (Py_EndInterpreter): a thread of the subinterpreter
// ended holding its import lock, which a finalizer takes.
func TestEndInterpreterTakesBackLocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "finalized.txt")
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	code := `
from concurrent import interpreters
sub = interpreters.create()
sub.exec("""
import _imp, threading, warnings
class Finalizer:
    def __del__(self):
        _imp.acquire_lock()
        _imp.release_lock()
        with open(` + strconv.Quote(path) + `, "w", encoding="utf-8") as f:
            try:
                import colorsys
            except ImportError as e:
                f.write(str(e))
            warnings.warn("at the end")
            f.write("\\nfinalized")
finalizer = Finalizer()
t = threading.Thread(target=_imp.acquire_lock)
t.start()
t.join()
""")
sub.close()
`
	done := make(chan error, 1)
	go func() { done <- it.Exec(context.Background(), code) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(hangTime):
		t.Fatal("the end of the subinterpreter did not end")
	}
	// The import takes the lock, and fails as in CPython.
	const want = "sys.meta_path is None, Python is likely shutting down\nfinalized"
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Errorf("the finalizer wrote %q (%v), want %q\nstderr: %s", data, err, want, it.stderr.String())
	}
}

// asyncTraceback returns the traceback of err, or "" when it is not an exception.
func asyncTraceback(err error) string {
	var exc *Exception
	if errors.As(err, &exc) {
		return exc.Traceback
	}
	return ""
}
