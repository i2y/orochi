package gentest_test

// The tests of the program corpus (../testdata/prog, package
// progcompiled): the program is copied to a directory prog, whose code
// objects bind to the generated Go (the registrations have the paths
// prog/<path in the program>), and to a directory progi, whose code
// objects do not. Each test runs the entry, main.py, as a script in both,
// in process, with a driver that main.py runs in its own globals, and
// compares what the two print.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
	"github.com/i2y/orochi/internal/aot/gentest/looped"
	"github.com/i2y/orochi/internal/aot/gentest/mixed"
	"github.com/i2y/orochi/internal/aot/gentest/progcompiled"
	"github.com/i2y/orochi/internal/aot/gentest/proglooped"
	"github.com/i2y/orochi/internal/aot/gentest/progmixed"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/vm"
)

// theProgram returns the picker's program of the corpus and the input of
// Generate.
func theProgram(t testing.TB) (*aot.Program, []aot.GenModule) {
	t.Helper()
	prog, gen, err := gentest.TheProgram(gentest.RootDir, gentest.LibDir, false)
	if err != nil {
		t.Fatal(err)
	}
	return prog, gen
}

// progFuncIndex returns the index of the compiled function module.qualname
// of the program in the counts of progcompiled.
func progFuncIndex(t testing.TB, name string) int {
	t.Helper()
	for i, n := range progcompiled.Names() {
		if n == name {
			return i
		}
	}
	t.Fatalf("no compiled function %s in the program", name)
	return -1
}

func progSnapshot() counts {
	s := progcompiled.Snapshot()
	c := newCounts(len(s), progcompiled.Names())
	for i, x := range s {
		c.entries[i], c.stops[i], c.unwinds[i] = x.Entries, x.Stops, x.Unwinds
		c.stopsAt[i], c.aftersAt[i], c.kinds[i], c.pendingAt[i] = x.StopsAt, x.AftersAt, x.Kinds, x.PendingAt
	}
	return c
}

// progDirs copies the program corpus to the directories prog, whose code
// objects bind, and progi, whose code objects do not.
func progDirs(t testing.TB) (compiledDir, interpretedDir string) {
	t.Helper()
	root := programDirs(t, gentest.ProgramDir, "progi")
	return filepath.Join(root, gentest.ProgramDir), filepath.Join(root, "progi")
}

// programDirs copies the program corpus to the directories dirs of a new
// directory, which it returns.
func programDirs(t testing.TB, dirs ...string) string {
	t.Helper()
	src := filepath.Join(gentest.RootDir, gentest.ProgramDir)
	// The real path, which the import system gives the modules' files
	// (/private/var on macOS for /var).
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		dst := filepath.Join(root, d)
		err := filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			if e.IsDir() {
				if e.Name() == "__pycache__" {
					return filepath.SkipDir
				}
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			if !strings.HasSuffix(e.Name(), ".py") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runProgram runs the entry of the program in dir in-process, as
// `orochi -s -B dir/main.py driver` runs it (the script's directory first
// on sys.path), where driver is a file with the code of driver, and
// returns its standard output, its standard error and its exit status,
// with dir written <dir>.
func runProgram(t testing.TB, dir, driver string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "driver.py")
	if err := os.WriteFile(file, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := vm.Py_BytesMain([]string{"orochi", "-s", "-B", filepath.Join(dir, gentest.ProgramEntry), file}, strings.NewReader(""), &stdout, &stderr)
	if runtime.GOOS != "windows" {
		status &= 0xff
	}
	out := stdout.String() + "-- stderr\n" + stderr.String() + "-- exit status " + strconv.Itoa(status) + "\n"
	return strings.ReplaceAll(out, dir, "<dir>")
}

// progCompare runs driver with the interpreted program and with the
// compiled one, fails the test when the two print anything different,
// when compiled code ran for the interpreted program or when the program
// failed, and returns the output and the counts of the compiled run. It also
// runs the program of package progmixed, which must print the same.
func progCompare(t *testing.T, driver string) (string, counts) {
	t.Helper()
	compiledDir, interpretedDir := progDirs(t)
	compiled.Reset()
	progcompiled.Reset()
	want := runProgram(t, interpretedDir, driver)
	if c := progSnapshot(); !c.zero() {
		t.Errorf("compiled code ran for the interpreted program: %v", c)
	}
	if c := snapshot(); !c.zero() {
		t.Errorf("compiled code of the other corpus ran: %v", c)
	}
	progcompiled.Reset()
	got := runProgram(t, compiledDir, driver)
	c := progSnapshot()
	noteFired(c)
	if got != want {
		t.Errorf("the compiled program's run differs from the interpreted one's:\n%s", outputDiff(got, want))
	}
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Errorf("the program failed:\n%s", want)
	}
	noteFired(compareProgMixed(t, driver, want, 0))
	compareProgMixed(t, driver, want, 4)
	return got, c
}

// compareProgMixed is to package progmixed what compareMixed is to mixed.
func compareProgMixed(t *testing.T, driver, want string, n int64) counts {
	t.Helper()
	dir := filepath.Join(programDirs(t, gentest.ProgramMixedDir), gentest.ProgramMixedDir)
	progmixed.Counters.Reset()
	progmixed.Counters.StopEvery.Store(n)
	got := runProgram(t, dir, driver)
	progmixed.Counters.StopEvery.Store(0)
	c := mixedCounts(progmixed.Counters)
	if got != want {
		t.Errorf("the run with frameless code (forced stops: %d) differs from the interpreted one's:\n%s", n, outputDiff(got, want))
	}
	noteFired(compareProgLooped(t, driver, want, n))
	return c
}

// compareProgLooped is to package proglooped what compareLooped is to looped.
func compareProgLooped(t *testing.T, driver, want string, n int64) counts {
	t.Helper()
	dir := filepath.Join(programDirs(t, gentest.ProgramLoopedDir), gentest.ProgramLoopedDir)
	proglooped.Counters.Reset()
	proglooped.Counters.StopEvery.Store(n)
	got := runProgram(t, dir, driver)
	proglooped.Counters.StopEvery.Store(0)
	if got != want {
		t.Errorf("the run with compiled loops (forced stops: %d) differs from the interpreted one's:\n%s", n, outputDiff(got, want))
	}
	return mixedCounts(proglooped.Counters)
}

// kindCase is a stop kind that the compiled code of a function of the
// program must have counted (n > 0), or must not have (n == 0).
type kindCase struct {
	name  string
	kind  aot.StopKind
	fires bool
}

// checkKinds fails the test unless each case holds.
func checkKinds(t *testing.T, c counts, cases []kindCase) {
	t.Helper()
	for _, kc := range cases {
		i := progFuncIndex(t, kc.name)
		n := c.kinds[i][kc.kind]
		if c.entries[i] == 0 {
			t.Errorf("the compiled code of %s did not run: %v", kc.name, c)
		}
		if kc.fires && n == 0 {
			t.Errorf("%s did not stop with %s: %v", kc.name, kc.kind, c)
		}
		if !kc.fires && n != 0 {
			t.Errorf("%s stopped %d times with %s: %v", kc.name, n, kc.kind, c)
		}
	}
}

// showPrelude is the start of the drivers of the stop tests.
const showPrelude = `
import sys, traceback, types

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
        print(''.join(traceback.format_exception(e)), end='')
    else:
        print(label, type(r).__name__, repr(r))
`

// TestProgramPicked checks the picker's program of the corpus: its modules
// and their names (the entry also under its own name, one module and one
// GenModule), the rejections (a callee rejected in another module rejects
// its caller), and that every other def is accepted.
func TestProgramPicked(t *testing.T) {
	prog, gen := theProgram(t)
	var names []string
	for _, m := range prog.Modules {
		names = append(names, strings.Join(m.Names, "|")+"="+m.Path)
	}
	want := []string{"__main__|main=main.py", "back=back.py", "cyc_a=cyc_a.py", "geom=geom.py", "geom2=geom2.py", "kern=kern.py", "names=names.py",
		"rejects=rejects.py", "twin_a=twin_a.py", "twin_b=twin_b.py", "pkg=pkg/__init__.py", "pkg.sub=pkg/sub/__init__.py",
		"pkg.sub.deep=pkg/sub/deep.py", "arith=arith.py", "settings=settings.py", "limits=limits.py", "lzy=lzy.py", "cyc_b=cyc_b.py", "pkg.impl=pkg/impl.py",
		"lzy_mod=lzy_mod.py", "lzy_bad=lzy_bad.py"}
	if !slices.Equal(names, want) {
		t.Errorf("modules %v, want %v", names, want)
	}
	if len(gen) != len(prog.Modules) {
		t.Fatalf("%d GenModules for %d modules", len(gen), len(prog.Modules))
	}
	for i, g := range gen {
		m := prog.Modules[i]
		if g.Name != m.Names[0] || g.Path != gentest.ProgramDir+"/"+m.Path || g.Report != m.Report {
			t.Errorf("GenModule %d is %s %s, for the module %v %s", i, g.Name, g.Path, m.Names, m.Path)
		}
	}
	rejected := map[string]aot.Reason{
		"main.py:via_rejected": aot.ReasonCalleeRejected,
		"rejects.py:bad":       aot.ReasonGlobal,
		"rejects.py:worse":     aot.ReasonCalleeRejected,
		"rejects.py:fail":      aot.ReasonUnsupportedOp,
	}
	for _, m := range prog.Modules {
		for _, v := range m.Report.Verdicts {
			key := m.Path + ":" + v.QualName
			if reason, ok := rejected[key]; ok {
				if v.Accepted || v.Reason != reason {
					t.Errorf("%s: accepted %v, reason %s; want rejected with %s", key, v.Accepted, v.Reason, reason)
				}
				if v.QualName == "via_rejected" && !strings.Contains(v.Message, "rejects:bad") {
					t.Errorf("%s: %s, want the callee rejects:bad", key, v.Message)
				}
				continue
			}
			if !v.Accepted {
				t.Errorf("%s (line %d) is rejected: %s: %s (line %d)", key, v.Line, v.Reason, v.Message, v.At)
			}
		}
	}
}

// TestProgramDifferential runs every accepted function of the program, from
// the module object of each of its module's names (the entry's functions
// from __main__ and from main), on arguments of its parameters' types,
// interpreted and compiled, and compares the results, the exceptions and
// the tracebacks, as TestDifferential does for the corpus of modules. The
// compiled code of every function must have run.
func TestProgramDifferential(t *testing.T) {
	prog, _ := theProgram(t)
	var driver strings.Builder
	driver.WriteString(diffPrelude)
	for _, m := range prog.Modules {
		if m.Path == "lzy_bad.py" {
			continue // its import raises
		}
		for _, name := range m.Names {
			fmt.Fprintf(&driver, "mod = sys.modules[%q]\nprint('module', %q)\n", name, name)
			for _, fn := range m.Report.Accepted() {
				if fn.QualName == fn.Name { // the functions call the methods
					fmt.Fprintf(&driver, "run(%q, %s)\n", fn.Name, diffKinds(fn))
				}
			}
		}
	}
	out, c := progCompare(t, driver.String())
	for _, m := range prog.Modules {
		if m.Path == "lzy_bad.py" {
			continue
		}
		for _, fn := range m.Report.Accepted() {
			if i := progFuncIndex(t, m.Names[0]+"."+fn.QualName); c.entries[i] == 0 {
				t.Errorf("the compiled code of %s.%s did not run", m.Names[0], fn.QualName)
			}
		}
	}
	// Nothing rebinds a name, but for the lazy imports of lzy: no identity
	// test of a global, an attribute or a callee stops. Nor does the work that
	// a collection of Go's leaves to the eval breaker, such as the sweep of
	// stale references in frames: compiled code does it at its checks and goes
	// on.
	for i, name := range c.names {
		if strings.HasPrefix(name, "lzy.") {
			continue
		}
		for _, k := range []aot.StopKind{aot.StopGlobal, aot.StopCallee} {
			if n := c.kinds[i][k]; n != 0 {
				t.Errorf("%s stopped %d times with %s", name, n, k)
			}
		}
	}
	// Results of calls across modules, by each way.
	aotCheckOutput(t, out, "by_from int 3 int 5 int 16 int 16\n", "by_alias int 3 int 5 int 24 int 24\n",
		"by_reexport float 0000000000000040 float 0000000000001440 float 0000000000001440\n",
		"via_back int 3 int 8 int 8\n", "by_dotted int 3 int 124 int 124\n",
		"raises_across int 1 int 0 raises ZeroDivisionError division by zero (traceback ",
		"  File \"<dir>/main.py\", line 58, in raises_across\n    return idiv(a, b) + 1\n",
		"  File \"<dir>/arith.py\", line 13, in idiv\n    return a // b\n")
	t.Logf("%d lines; %v", strings.Count(out, "\n"), c.total())
}

// TestProgramLazyImports checks compiled functions that read lazily
// imported modules and names: the module runs at the first read of its
// name, not before, in the call that reads it, which goes on in the
// interpreter (StopGlobal); the next calls stay in compiled code; and an
// import that fails raises at each call, with the interpreter's traceback.
func TestProgramLazyImports(t *testing.T) {
	out, c := progCompare(t, showPrelude+`
import lzy

def state(name):
    print(name, type(vars(lzy)[name]).__name__, 'lzy_mod' in sys.modules, 'lzy_bad' in sys.modules)

state('lzy_mod')
state('lazy_twice')
show('from', lambda: lzy.by_from(1))
state('lazy_twice')
state('lzy_mod')
show('outer', lambda: lzy.outer(3))
state('lzy_mod')
show('attr', lambda: [lzy.by_attr(i) for i in range(20)][-1])
show('from', lambda: [lzy.by_from(i) for i in range(20)][-1])
show('loop', lambda: lzy.loop(100))
state('math')
show('math', lambda: lzy.by_math(4.0))
state('math')
show('math error', lambda: lzy.by_math(-1.0))
show('fails', lambda: lzy.fails(1))
state('lzy_bad')
show('fails again', lambda: lzy.fails(1))
`)
	aotCheckOutput(t, out,
		"lzy_mod lazy_import False False\nlazy_twice lazy_import False False\nlzy_mod runs\nfrom int 3\nlazy_twice function True False\n",
		"lzy_mod lazy_import True False\nouter int 15\nlzy_mod module True False\nattr int 40\nfrom int 39\nloop int 5050\n",
		"math lazy_import True False\nmath float 3.0\nmath module True False\n",
		"lzy_bad runs\nfails raises ZeroDivisionError division by zero\n", "line 34, in fails\n    return lzy_bad.f(x) + 1\n           ^^^^^^^\n",
		"lzy_bad lazy_import True False\nlzy_bad runs\nfails again raises ZeroDivisionError")
	for _, tc := range []struct {
		name          string
		entries, stop int64
	}{
		{"lzy.by_from", 22, 1}, {"lzy.outer", 1, 0}, {"lzy.by_attr", 21, 1},
		{"lzy.loop", 1, 0}, {"lzy.by_math", 2, 1}, {"lzy.fails", 2, 2},
	} {
		i := progFuncIndex(t, tc.name)
		if c.entries[i] != tc.entries || c.kinds[i][aot.StopGlobal] != tc.stop {
			t.Errorf("%s: %d entries, %d stops for a global, want %d and %d", tc.name, c.entries[i], c.kinds[i][aot.StopGlobal], tc.entries, tc.stop)
		}
	}
}

// TestProgramStops checks the stops of the attributes of modules: another
// module rebinds and deletes geom.area while loop_attr runs (StopGlobal
// after the callee poke, which went on in the interpreter, ran the other
// module's code); geom.norm2 is another compiled function, or a function
// whose code was replaced; the entry's global geom names another module of
// the program, a module not of the program, an instance of a subclass of
// module, a class, or nothing; and the entry imported under its own name
// has its own twice rebound.
func TestProgramStops(t *testing.T) {
	out, c := progCompare(t, showPrelude+`
mutate = __import__('mutate')

show('loop', lambda: loop_attr(10))
real_hook, real_area = geom.hook, geom.area
geom.hook = mutate.rebind_area
show('area rebound during the loop', lambda: loop_attr(10))
geom.hook, geom.area = real_hook, real_area
show('loop restored', lambda: loop_attr(10))
geom.hook = mutate.delete_area
show('area deleted during the loop', lambda: loop_attr(10))
geom.hook, geom.area = real_hook, real_area
show('loop restored again', lambda: loop_attr(10))

show('attr', lambda: by_attr(3.0, 4.0))
real_norm2 = geom.norm2
geom.norm2 = geom2.norm2
show('norm2 is geom2.norm2', lambda: by_attr(3.0, 4.0))
geom.norm2 = real_norm2
saved_code = real_norm2.__code__
real_norm2.__code__ = geom2.norm2.__code__
show('norm2 code replaced', lambda: by_attr(3.0, 4.0))
real_norm2.__code__ = saved_code
show('norm2 restored', lambda: by_attr(3.0, 4.0))

real_geom = geom
geom = geom2
show('geom is geom2', lambda: by_attr(3.0, 4.0))
fake_geom = types.ModuleType('geom')
fake_geom.norm2 = lambda x, y: x * y
geom = fake_geom
show('geom is a module not of the program', lambda: by_attr(3.0, 4.0))
class SubModule(types.ModuleType):
    pass
geom = SubModule('geom')
geom.norm2 = real_norm2
show('geom is of a subclass of module', lambda: by_attr(3.0, 4.0))
class G:
    norm2 = staticmethod(lambda x, y: -1.0)
geom = G
show('geom is a class', lambda: by_attr(3.0, 4.0))
del geom
show('geom deleted', lambda: by_attr(3.0, 4.0))
geom = real_geom
show('geom restored', lambda: by_attr(3.0, 4.0))

main_module = sys.modules['main']
show('via_back', lambda: via_back(3))
real_twice = main_module.twice
main_module.twice = lambda x: x * 100
show('main.twice rebound', lambda: via_back(3))
show('__main__.twice', lambda: twice(3))
main_module.twice = real_twice
show('via_back restored', lambda: via_back(3))
`)
	aotCheckOutput(t, out, "loop int 340\n", "area rebound during the loop int -44945\n", "loop restored int 340\n",
		"area deleted during the loop raises AttributeError module 'geom' has no attribute 'area'\n",
		"loop restored again int 340\n", "attr float 6.0\n", "norm2 is geom2.norm2 float 8.0\n",
		"norm2 code replaced float 8.0\n", "norm2 restored float 6.0\n", "geom is geom2 float 8.0\n",
		"geom is a module not of the program float 13.0\n", "geom is of a subclass of module float 6.0\n",
		"geom is a class float 0.0\n", "geom deleted raises NameError name 'geom' is not defined\n",
		"geom restored float 6.0\n", "via_back int 8\n", "main.twice rebound int 302\n", "__main__.twice int 6\n",
		"via_back restored int 8\n")
	checkKinds(t, c, []kindCase{
		{"__main__.loop_attr", aot.StopGlobal, true},
		{"geom.poke", aot.StopGlobal, true},
		{"__main__.by_attr", aot.StopGlobal, true},
		{"back.via_main", aot.StopGlobal, true},
	})
	// The stops of loop_attr are where it loads geom for the call of area,
	// as the code checks geom and its attributes together: the first call of
	// poke (whose hook rebinds or deletes area) returns to the compiled loop.
	i := progFuncIndex(t, "__main__.loop_attr")
	prog, _ := theProgram(t)
	fn := prog.Modules[0].Report.Verdict("loop_attr").Func
	var at int64
	for pc, in := range fn.Instrs {
		if in.Attr == "area" && fn.Instrs[pc-1].Global != nil {
			at += c.stopsAt[i][pc-1]
		}
	}
	if at != 2 {
		t.Errorf("loop_attr stopped %d times at the load of geom for area, want 2: %v", at, c)
	}
}

// TestProgramVariables compares the reads of the variables of other modules,
// as m.x and by from m import x, while the driver gives them other values,
// deletes them and replaces the module.
func TestProgramVariables(t *testing.T) {
	out, c := progCompare(t, showPrelude+`
def everything(when):
    print('--', when)
    show('by_variable', lambda: by_variable(2.0))
    show('by_constant', lambda: by_constant(1))
    show('bumps', lambda: bumps(5))
    show('any_variable', any_variable)

everything('as they are')
saved = dict(vars(settings))
saved_names = {n: globals()[n] for n in ('R', 'DEPTH', 'TOP')}
for value in (3, 2**80, 0.25, True, None, 'text', [1], 2j):
    for n in ('RATE', 'TOP', 'WHAT', 'count'):
        setattr(settings, n, value)
    everything(f'the attributes are {value!r}')
    vars(settings).update(saved)
    globals().update(dict.fromkeys(saved_names, value))
    everything(f'the names are {value!r}')
    globals().update(saved_names)
for n in ('RATE', 'TOP', 'WHAT', 'count'):
    delattr(settings, n)
everything('no attributes')
settings.__getattr__ = lambda name: 11
everything('a module with __getattr__')
del settings.__getattr__
vars(settings).update(saved)
real = settings
settings = types.SimpleNamespace(RATE=0.5, TOP=1, WHAT='w', count=9, bump=lambda n: None)
everything('no module')
settings = real
del R, DEPTH
everything('no names')
globals().update(saved_names)
everything('restored')
`)
	aotCheckOutput(t, out, "by_variable float 4.5\n", "by_constant int 205\n", "bumps int 5\n", "any_variable NoneType None\n",
		"by_variable raises AttributeError module 'settings' has no attribute 'RATE'\n", "by_variable float 14.0\n",
		"by_constant raises NameError name 'DEPTH' is not defined\n")
	checkKinds(t, c, []kindCase{
		{"__main__.by_variable", aot.StopGlobal, true},
		{"__main__.by_variable", aot.StopGlobalType, true},
		{"__main__.by_constant", aot.StopGlobal, true},
		{"__main__.any_variable", aot.StopGlobal, true},
		{"settings.bump", aot.StopGlobalType, true},
	})
}

// TestProgramSysModules checks that compiled code does not read
// sys.modules, as the interpreter does not: with the entry of geom in
// sys.modules replaced, and with sys.modules replaced by a copy, the calls
// of geom.norm2 and of main.twice go to the module objects of the globals,
// without a stop.
func TestProgramSysModules(t *testing.T) {
	out, c := progCompare(t, showPrelude+`
saved_modules = sys.modules
real_geom = geom
show('before', lambda: by_attr(3.0, 4.0))
sys.modules['geom'] = geom2
sys.modules['main'] = geom2
show('sys.modules geom is geom2', lambda: by_attr(3.0, 4.0))
show('loop', lambda: loop_attr(5))
show('via_back', lambda: via_back(3))
sys.modules = dict(saved_modules)
show('sys.modules replaced', lambda: by_attr(3.0, 4.0))
show('via_back, sys.modules replaced', lambda: via_back(3))
sys.modules = saved_modules
sys.modules['geom'] = real_geom
show('after', lambda: by_attr(3.0, 4.0))
`)
	aotCheckOutput(t, out, "before float 6.0\n", "sys.modules geom is geom2 float 6.0\n", "loop int 45\n",
		"via_back int 8\n", "sys.modules replaced float 6.0\n", "via_back, sys.modules replaced int 8\n", "after float 6.0\n")
	var cases []kindCase
	for _, name := range []string{"__main__.by_attr", "__main__.loop_attr", "__main__.via_back", "back.via_main"} {
		for _, k := range []aot.StopKind{aot.StopGlobal, aot.StopCallee} {
			cases = append(cases, kindCase{name, k, false})
		}
	}
	checkKinds(t, c, cases)
}

// TestProgramRecursionLimits checks the operations of StopCRecursion in
// functions of another module, as TestRecursionLimits does for the corpus of
// modules: at the depth of calls from Go where the interpreter raises
// RecursionError, the compiled code stops with StopCRecursion, so that the
// limits and the exceptions are the interpreter's.
func TestProgramRecursionLimits(t *testing.T) {
	out, c := progCompare(t, `
import sys
sys.setrecursionlimit(10**6)

def limit(call):
    def g(n):
        if n > 0:
            return next(map(g, [n - 1]))
        return call()
    lo, hi = 0, 1
    while True:
        try:
            g(hi)
        except RecursionError:
            break
        lo, hi = hi, hi * 2
    while hi - lo > 1:
        mid = (lo + hi) // 2
        try:
            g(mid)
            lo = mid
        except RecursionError:
            hi = mid
    try:
        g(hi)
    except RecursionError as e:
        return lo, g(lo), type(e).__name__, str(e)

for label, call in [
        ('eq_none', lambda: kern.eq_none(3)),
        ('lt_bool', lambda: kern.lt_bool(True, 5)),
        ('lt_mixed same exponent', lambda: kern.lt_mixed(2**62 + 1, 2.0**62)),
        ('lo', lambda: kern.lo(3, 4)),
        ('hi', lambda: kern.hi(3.0, 4.0)),
        ('ab', lambda: kern.ab(-5)),
        ('fl', lambda: kern.fl(7)),
        ('sq', lambda: kern.sq(2.0)),
        ('at2', lambda: kern.at2(1.0, 2.0)),
        ('kern_here', lambda: kern_here(3, 1.0, True)),
        ('kern_calls', lambda: kern_calls(3, 1.0, True)),
        ('norm2', lambda: geom.norm2(3.0, 4.0)),
        ]:
    print(label, limit(call))
`)
	aotCheckOutput(t, out, "eq_none (9995, False, 'RecursionError', 'maximum recursion depth exceeded in comparison')",
		"lt_mixed same exponent (9996, False, 'RecursionError', 'maximum recursion depth exceeded')",
		"fl (9995, 7, 'RecursionError', 'maximum recursion depth exceeded while calling a Python object')",
		"lo (9996, 3, 'RecursionError', 'maximum recursion depth exceeded')",
		"hi (9995, 4.0, 'RecursionError', 'maximum recursion depth exceeded in comparison')",
		"kern_here (9995, True, 'RecursionError', 'maximum recursion depth exceeded in comparison')")
	var cases []kindCase
	for _, name := range []string{"kern.eq_none", "kern.lt_bool", "kern.hi", "kern.fl", "__main__.kern_here"} {
		cases = append(cases, kindCase{name, aot.StopCRecursion, true})
	}
	checkKinds(t, c, cases)
}

// TestProgramSites checks the stops that the generated code of both corpora
// tests, in code with frames and in code with few of them, against the picker's
// typed forms: each kind of a stop at an instruction is one of the
// instruction's Stops; every stop has a kind (none counts under 0). The other
// way, a StopNaN in the Stops of a reachable instruction, a StopPendingBreaker
// in those of the entry or of a Call, and the stops of a call and of a back edge
// in frameless code, are stops of the generated code there: the picker and the
// generator decide them alike. (Not so for every kind: the generator leaves out
// what it knows cannot happen, as the after-call stops of a callee that never
// returns, the code under a test of a None constant, or StopWideDivide for two
// bools.) Every kind has a stop in the generated code.
func TestProgramSites(t *testing.T) {
	byName := map[string]*aot.Function{}
	// Several functions can have one name, as the lambdas of a function have:
	// the lists of the functions have them in one order.
	key := func(seen map[string]int, name string) string {
		seen[name]++
		return fmt.Sprintf("%s #%d", name, seen[name])
	}
	added := map[string]int{}
	add := func(pkg, name string, fn *aot.Function) { byName[key(added, pkg+" "+name)] = fn }
	loops := func(pkg, name string, r *aot.Report) {
		for _, l := range r.Loops {
			loop := fmt.Sprintf("%s.%s loop %d", name, l.Func.QualName, l.Header)
			add(pkg, loop, l.Func)
			if l.Wide != nil {
				add(pkg, loop+" wide", l.Wide.Func)
			}
		}
	}
	// chosen adds the functions of r to those of the package framed, where each
	// has a frame but for those of inPlace, and with the loops to those of looped,
	// in the form that the compiler chooses.
	chosen := func(framed, looped, name string, r *aot.Report, inPlace map[*aot.Function]bool) {
		for _, fn := range r.Accepted() {
			f := *fn
			f.Frameless = inPlace[fn]
			add(framed, name+"."+fn.QualName, &f)
			add(looped, name+"."+fn.QualName, fn)
		}
		loops(looped, name, r)
	}
	// mixed has every function that can have compiled code, and FramelessLoops.
	mixedIn := func(pkg string, corpus map[string]*aot.Report) {
		gentest.FramelessLoops(corpus)
		for name, r := range corpus {
			for _, fn := range r.Accepted() {
				add(pkg, name+"."+fn.QualName, fn)
			}
			loops(pkg, name, r)
		}
	}
	mods, reports := pickCorpus(t)
	_, every := pickCorpusWith(t, aot.PickEvery)
	corpus := map[string]*aot.Report{}
	for i, r := range reports {
		chosen("compiled", "looped", mods[i].Name, r, aot.CalledInPlace(r))
		corpus[mods[i].Name] = every[i]
	}
	mixedIn("mixed", corpus)
	prog, _ := theProgram(t)
	var program []*aot.Report
	for _, m := range prog.Modules {
		program = append(program, m.Report)
	}
	inPlace := aot.CalledInPlace(program...)
	for _, m := range prog.Modules {
		chosen("progcompiled", "proglooped", m.Names[0], m.Report, inPlace)
	}
	prog, _, err := gentest.TheProgram(gentest.RootDir, gentest.LibDir, true)
	if err != nil {
		t.Fatal(err)
	}
	corpus = map[string]*aot.Report{}
	for _, m := range prog.Modules {
		corpus[m.Names[0]] = m.Report
	}
	mixedIn("progmixed", corpus)
	emitted := map[aot.StopKind]bool{}
	check := func(pkg string, names []string, sites func(int) [][2]int) {
		framed := pkg == "compiled" || pkg == "progcompiled"
		seen := map[string]int{}
		for i, name := range names {
			fn := byName[key(seen, pkg+" "+name)]
			if fn == nil {
				t.Fatalf("%s: no typed form of %s", pkg, name)
			}
			at := map[[2]int]bool{}
			for _, site := range sites(i) {
				at[site] = true
				pc, kind := site[0], aot.StopKind(site[1])
				emitted[kind] = true
				stops := fn.Stops(pc)
				op := fn.Code.Instrs[pc].Op.String()
				switch {
				case kind < aot.StopUnbound || int(kind) >= aot.NumStopKinds:
					t.Errorf("%s: %s stops with kind %d at %d (%s)", pkg, name, kind, pc, op)
				case slices.Contains(stops, kind):
				case strings.Contains(name, " loop ") && kind == aot.StopGlobal: // the dict of the globals
				default:
					t.Errorf("%s: %s stops with %s at %d (%s), whose stops are %v", pkg, name, kind, pc, op, stops)
				}
			}
			for pc, in := range fn.Instrs {
				if !in.Reachable {
					continue
				}
				op := fn.Code.Instrs[pc].Op
				for _, kind := range fn.Stops(pc) {
					switch kind {
					case aot.StopNaN, aot.StopCallRoom, aot.StopCallLeft, aot.StopLoopPending:
					case aot.StopPendingBreaker:
						if pc != 0 && op != bytecode.OpCall {
							continue
						}
					default:
						continue
					}
					if c := in.Call; !framed && c != nil && (c.Kind == aot.CallFunc || c.Kind == aot.CallMethod || c.Kind == aot.CallNew) {
						// The code can have a small function in place of its call. One
						// that never stops leaves no call.
						continue
					}
					if !at[[2]int{pc, int(kind)}] {
						t.Errorf("%s: %s has no stop %s at %d (%s)", pkg, name, kind, pc, op)
					}
				}
			}
		}
	}
	check("compiled", compiled.Names(), compiled.Sites)
	check("progcompiled", progcompiled.Names(), progcompiled.Sites)
	check("mixed", mixed.Counters.Names, mixed.Sites)
	check("progmixed", progmixed.Counters.Names, progmixed.Sites)
	check("looped", looped.Counters.Names, looped.Sites)
	check("proglooped", proglooped.Counters.Names, proglooped.Sites)
	for k := aot.StopUnbound; int(k) < aot.NumStopKinds; k++ {
		if !emitted[k] {
			t.Errorf("the generated code has no stop %s", k)
		}
	}
}
