package vm

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/i2y/orochi/internal/cpytest"
)

// inFreshProcess runs f in a process of its own, in which no interpreter has
// started yet.
func inFreshProcess(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	const env = "OROCHI_START_CODE_CHILD"
	if os.Getenv(env) != "" {
		f(t)
		return
	}
	cmd := cpytest.Child(t, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", fmt.Sprintf("-test.cpu=%d", runtime.GOMAXPROCS(0)))
	cmd.Env = append(os.Environ(), env+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Fatalf("the process ended with %v:\n%s", err, out)
	}
}

// startAndEnd starts n interpreters, one after the other, with the site module
// too.
func startAndEnd(t *testing.T, n int) {
	t.Helper()
	for range n {
		if err := runIsolatedProgram(""); err != nil {
			t.Fatal(err)
		}
	}
}

// sharedTemplates returns the templates that the process has.
func sharedTemplates() map[codeData]*codeTemplate {
	libraryCode.mu.Lock()
	defer libraryCode.mu.Unlock()
	return maps.Clone(libraryCode.templates)
}

// sharedCounts are the numbers of what the interpreters of the process share.
func sharedCounts() [3]int {
	libraryCode.making.Lock()
	defer libraryCode.making.Unlock()
	return [3]int{len(sharedTemplates()), int(sharedStrs.n.Load()), specializedCodes.n}
}

// sharedStrOf returns the shared str of the text key that interp sees, or nil.
func sharedStrOf(interp *Interpreter, key string) *StrObject {
	return sharedStrs.find(key, internHash(key), interp.nshared)
}

// eachSpecialized calls f for each place of specialized instructions.
func eachSpecialized(f func(c *specializedCode)) {
	if places := specializedCodes.places.Load(); places != nil {
		for i := range *places {
			if c := (*places)[i].Load(); c != nil {
				f(c)
			}
		}
	}
}

// rootOf returns the code object that the code objects of tmpl are made after.
func rootOf(tmpl *codeTemplate) *PyCodeObject { return tmpl.objects[tmpl.root].(*templateCode).co }

// eachObject calls f for each object that v refers to and v itself: the parts
// of code objects, tuples, frozensets and slices.
func eachObject(v Value, seen map[*Object]bool, f func(v Value)) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject || seen[v.O] {
		return
	}
	seen[v.O] = true
	f(v)
	switch {
	case PyCode_Check(v):
		co := asCode(v)
		for _, part := range []Value{co.coConsts.value(), co.coFilename.value(), co.coName.value(), co.coQualname.value()} {
			eachObject(part, seen, f)
		}
		for _, name := range co.allNames() {
			eachObject(name.value(), seen, f)
		}
	case PyTuple_Check(v):
		for _, item := range asTuple(v).ObItem {
			eachObject(item, seen, f)
		}
	case PyFrozenSet_Check(v):
		for _, e := range cast[PySetObject](v.O).table {
			eachObject(e.key.value(), seen, f)
		}
	case PySlice_Check(v):
		s := cast[PySliceObject](v.O)
		for _, part := range []Value{s.start, s.stop, s.step} {
			eachObject(part, seen, f)
		}
	}
}

// TestSharedCodeIsMadeForTheSecond checks that a process with one interpreter
// has no templates, and that the second one makes them of all that the first
// has read.
func TestSharedCodeIsMadeForTheSecond(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		if n := sharedCounts(); n != [3]int{0, int(nstatic), 0} {
			t.Errorf("the first interpreter made templates: %d", n)
		}
		wanted := slices.Clone(libraryCode.wanted)
		if len(wanted) < 10 {
			t.Errorf("the first interpreter has read %d code objects", len(wanted))
		}
		startAndEnd(t, 1)
		share, templates := sharedCounts(), sharedTemplates()
		if share[0] == 0 || share[1] <= int(nstatic) || share[2] == 0 {
			t.Fatalf("the second interpreter made no templates: %d", share)
		}
		for _, data := range wanted {
			if templates[codeDataOf(data)] == nil {
				t.Errorf("no template of the code object of %d bytes that begins with %q", len(data), data[:80])
			}
		}
		startAndEnd(t, 2)
		if n := sharedCounts(); n != share {
			t.Errorf("a later interpreter that reads nothing new made templates again: %d, before %d", n, share)
		}
		ran := 0
		eachSpecialized(func(c *specializedCode) {
			if c.load() != nil {
				ran++
			}
		})
		if ran < 100 {
			t.Errorf("the specialized instructions of %d code objects are kept", ran)
		}
	})
}

// TestSharedCodeOfAFailedStart checks that what an interpreter has read whose start
// does not come to its end serves the others.
func TestSharedCodeOfAFailedStart(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &strings.Builder{}, &strings.Builder{}
		config.InitMain = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			t.Fatal(status.ErrMsg)
		}
		endsOnFault(ts.interp)
		read := len(libraryCode.wanted)
		if read == 0 {
			t.Error("the interpreter has read no code")
		}
		PyRuntime_Abandon(ts)
		startAndEnd(t, 1)
		if len(sharedTemplates()) != read {
			t.Error("the next interpreter has no templates of what the first has read")
		}
		startAndEnd(t, 2)
	})
}

// TestSharedCodeEqualsWhatMarshalReads compares each code object that a template
// makes with the one that marshal reads from the same data in an interpreter
// that has no templates.
func TestSharedCodeEqualsWhatMarshalReads(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		plain := newInitializedThreadState(t)
		defer Py_FinalizeEx(plain)
		ts := newInitializedThreadState(t)
		defer Py_FinalizeEx(ts)
		if plain.interp.nshared != nstatic || ts.interp.nshared == nstatic {
			t.Fatal("the first interpreter has templates or the second has none")
		}
		kinds := make(map[string]int)
		for data, tmpl := range sharedTemplates() {
			var want, got []string
			describe := func(ts *ThreadState, co Value, to *[]string) {
				number := make(map[*Object]int)
				eachObject(co, map[*Object]bool{}, func(v Value) {
					number[v.O] = len(number)
					line := Py_TYPE(v).TpName
					switch {
					case PyUnicode_Check(v):
						line = fmt.Sprintf("str %q interned %v", PyUnicode_AsUTF8(asStr(v)), asStr(v).interned != SSTATE_NOT_INTERNED)
					case PyCode_Check(v):
						co := asCode(v)
						line = fmt.Sprintf("code %d %d %d %d %d %d %d %d %d %d %d %v %d %d %q %q %v %q", co.coArgcount, int(co.coPosonlyargcount),
							int(co.coKwonlyargcount), int(co.coFlags), co.stacksize(), int(co.coFirstlineno), co.nlocals(), int(co.coNcellvars), int(co.coNfreevars),
							co.coFramesize, co.coExactArgs, co.coSimpleCall, co.coEntry, co.coFirsttraceable, co.linetableData(), co.instrsData(),
							co.coExceptiontable, co.kinds())
					case PyBytes_Check(v), PyLong_Check(v), PyComplex_Check(v):
						line += " " + PyUnicode_AsUTF8(asStr(PyObject_Repr(ts, v)))
					}
					kinds[strings.Fields(line)[0]]++
					*to = append(*to, line)
				})
				bytes := _PyMarshal_WriteObjectToString(ts, co, Py_MARSHAL_VERSION, 1, nil)
				if bytes.IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				*to = append(*to, PyBytes_AS_STRING(bytes))
			}
			name := rootOf(tmpl).coFilename.goString()
			read := readTrusted(plain, unsafe.String(data.p, data.n), true, r_object)
			if read.IsNULL() {
				t.Fatal(formatExceptionForPanic(plain))
			}
			describe(plain, read, &want)
			describe(ts, tmpl.instantiate(ts), &got)
			if !slices.Equal(want, got) {
				for i := range min(len(want), len(got)) {
					if want[i] != got[i] {
						t.Errorf("%s: object %d is %.300s, want %.300s", name, i, got[i], want[i])
						break
					}
				}
				if len(want) != len(got) {
					t.Errorf("%s: %d objects, want %d", name, len(got), len(want))
				}
			}
			if v := PyObject_RichCompare(ts, tmpl.instantiate(ts), tmpl.instantiate(ts), Py_EQ); !Is(v, Py_True) {
				t.Errorf("%s: two code objects of the template are not equal", name)
			}
		}
		for _, kind := range []string{"code", "str", "tuple", "bytes", "slice", "frozenset"} {
			if kinds[kind] == 0 {
				t.Errorf("the code of the start has no %s", kind)
			}
		}
	})
}

// TestSharedCodeSharesNothingThatChanges walks the code objects of the start of
// two interpreters: what both reach is of a kind that no program can change,
// and has its hash already.
func TestSharedCodeSharesNothingThatChanges(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		a, b := newInitializedThreadState(t), newInitializedThreadState(t)
		defer Py_FinalizeEx(a)
		defer Py_FinalizeEx(b)
		templates := sharedTemplates()
		if len(templates) == 0 || a.interp.nshared == nstatic || b.interp.nshared != a.interp.nshared {
			t.Fatal("the two interpreters do not share their templates")
		}
		reached := func(ts *ThreadState) map[*Object]bool {
			seen := make(map[*Object]bool)
			for _, tmpl := range templates {
				eachObject(tmpl.instantiate(ts), seen, func(Value) {})
			}
			return seen
		}
		ofA, ofB, both := reached(a), reached(b), 0
		for _, tmpl := range templates {
			for _, o := range tmpl.objects {
				var own *Object
				switch o := o.(type) {
				case *StrObject:
					own = &o.Object
				case *templateTuple:
					own = &o.tuple.Object
				case *templateSet:
					own = &o.set.Object
				case *templateCode:
					own = &o.co.Object
				default:
					t.Fatalf("a template has a %T", o)
				}
				if ofA[own] || ofB[own] {
					t.Fatalf("an interpreter has the %s of the template itself", own.ObType.TpName)
				}
			}
		}
		for o := range ofA {
			if !ofB[o] {
				continue
			}
			both++
			v := Value{O: o}
			switch {
			case PyUnicode_CheckExact(v):
				if s := asStr(v); s.interned == SSTATE_NOT_INTERNED || s.hash == -1 || s.cat != catNone {
					t.Errorf("the interpreters share the str %q: interned %d, hash %d, cat %d", s.goString(), s.interned, s.hash, s.cat)
				} else if key := PyUnicode_AsUTF8(s); sharedStrOf(a.interp, key) != s || sharedStrOf(b.interp, key) != s {
					t.Errorf("the str %q that the interpreters share is not in their table", key)
				}
			case PyTuple_CheckExact(v):
				if asTuple(v).obHash == -1 && PyObject_Hash(a, v) != -1 {
					t.Error("the interpreters share a tuple without its hash")
				}
			case PyBytes_CheckExact(v):
				if cast[PyBytesObject](o).obShash == -1 {
					t.Error("the interpreters share a bytes object without its hash")
				}
			case PyLong_CheckExact(v), PyComplex_CheckExact(v), PySlice_Check(v), Is(v, Py_None), Is(v, Py_Ellipsis), PyBool_Check(v):
			default:
				t.Errorf("the interpreters share a %s", o.ObType.TpName)
			}
		}
		if both < 1000 {
			t.Errorf("the interpreters share %d objects", both)
		}
	})
}

// sharedCodeWorkload looks at the code of the start in all the ways that make
// something of a code object or of what it holds.
const sharedCodeWorkload = `
import sys, os, gc, marshal, weakref, faulthandler, importlib._bootstrap, importlib._bootstrap_external, codecs, encodings, _collections_abc
import types, _imp, tempfile
def codes(co):
    yield co
    for c in co.co_consts:
        if isinstance(c, types.CodeType):
            yield from codes(c)
def of(module):
    for o in list(vars(module).values()):
        for f in [o] + (list(vars(o).values()) if isinstance(o, type) else []):
            f = getattr(f, '__func__', f)
            if isinstance(f, types.FunctionType):
                yield from codes(f.__code__)
every = [co for m in (importlib._bootstrap, importlib._bootstrap_external, codecs, encodings, os, _collections_abc) for co in of(m)]
every += [co for name in ('zipimport', 'os', 'abc') for co in codes(_imp.get_frozen_object(name))]
assert len(every) > 500, len(every)
def strs(o):
    if type(o) is str:
        yield o
    elif isinstance(o, (tuple, frozenset)):
        for i in o:
            yield from strs(i)
for co in every:
    for s in (*co.co_names, *co.co_varnames, *co.co_freevars, *co.co_cellvars, co.co_name, co.co_qualname, co.co_filename, *strs(co.co_consts)):
        again = s[:1] + s[1:] if len(s) < 2 else ''.join([s[:1], s[1:]])
        if sys._is_interned(s):
            assert sys.intern(again) is s, s
        else:
            assert sys.intern(again) == s
            hash(s), s + 'x', s.encode()
    for o in (co, co.co_consts, co.co_names, co.co_code, co.co_linetable, co.co_exceptiontable, co.co_varnames):
        try:
            hash(o)
        except TypeError:
            pass
        gc.get_referents(o), gc.is_tracked(o), repr(o)
    weakref.finalize(co, int)
    for c in co.co_consts:
        if isinstance(c, frozenset):
            weakref.ref(c), hash(c), c | {1}
    new = co.replace(co_name='other', co_consts=co.co_consts + ('more',))
    assert new.co_consts[:-1] == co.co_consts and new.co_names == co.co_names
    assert co.replace() == co
    list(co.co_lines()), list(co.co_positions()), list(co.co_branches())
    assert marshal.loads(marshal.dumps(co)) == co
gc.get_objects(), gc.get_referrers(every[0].co_consts, every[0].co_names)
events = []
sys.settrace(lambda frame, event, arg: events.append(event) or sys.gettrace())
os.path.join('a', 'b'), codecs.lookup('utf-8'), os.fspath('a'), importlib._bootstrap._verbose_message('x')
sys.settrace(None)
assert 'line' in events
mon, E = sys.monitoring, sys.monitoring.events
mon.use_tool_id(3, 'test')
lines = []
mon.register_callback(3, E.LINE, lambda code, line: lines.append(line))
mon.register_callback(3, E.INSTRUCTION, lambda code, at: lines.append(at))
mon.set_events(3, E.LINE | E.INSTRUCTION)
os.path.join('a', 'b'), os.fspath('a')
mon.set_events(3, 0)
mon.free_tool_id(3)
assert lines
with tempfile.TemporaryFile() as f:
    faulthandler.dump_traceback(f)
for _ in range(200):
    os.path.join('a', 'b'), codecs.lookup('utf-8'), os.fspath('a'), os.path.normpath('a/../b')
os.path.join.__code__ = os.path.join.__code__.replace(co_name='joined')
assert os.path.join('a', 'b') == 'a/b'
`

// startShareSnapshot describes what the interpreters share: every field that a
// program could change by way of an interpreter.
func startShareSnapshot() map[string]string {
	snap := map[string]string{"counts": fmt.Sprint(sharedCounts())}
	seen := make(map[*Object]bool)
	note := func(v Value) {
		key := fmt.Sprintf("%s object %p", Py_TYPE(v).TpName, v.O)
		switch {
		case PyUnicode_Check(v):
			s := asStr(v)
			snap[key] = fmt.Sprintf("hash=%d interned=%d cat=%d data=%q", s.hash, s.interned, s.cat, s.data)
		case PyBytes_Check(v):
			b := cast[PyBytesObject](v.O)
			snap[key] = fmt.Sprintf("hash=%d data=%q", b.obShash, b.obSval)
		case PyTuple_Check(v):
			snap[key] = fmt.Sprintf("hash=%d items=%v", asTuple(v).obHash, asTuple(v).ObItem)
		case PyFrozenSet_Check(v):
			s := cast[PySetObject](v.O)
			snap[key] = fmt.Sprintf("hash=%d table=%v weakrefs=%p", s.hash, s.table, s.weakreflist)
		case PyCode_Check(v):
			co := asCode(v)
			snap[key] = fmt.Sprintf("code=%p inline=%p lazy=%p monitoring=%p weakrefs=%p handlers=%v kinds=%q names=%v", co.code, co.coInline,
				co.coLazy.Load(), co.coMonitoring, co.coWeakreflist, co.coExceptiontable, co.kinds(), co.allNames())
		}
	}
	for _, tmpl := range sharedTemplates() {
		eachObject(rootOf(tmpl).value(), seen, note)
	}
	for _, s := range sharedStrs.places.Load().strs[:sharedStrs.n.Load()] {
		note(s.value())
	}
	eachSpecialized(func(c *specializedCode) {
		if made := c.load(); made != nil {
			snap[fmt.Sprintf("specialized object %p", c.encoded)] = fmt.Sprintf("instrs=%v pool=%v", made.instrs, made.pool)
		}
	})
	return snap
}

// TestSharedCodeUnchanged checks that what the interpreters share of the code of
// the start stays as it was made, whatever a program does with its code
// objects.
func TestSharedCodeUnchanged(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 2)
		// The third one makes the templates of the modules that the first two
		// have read, and specializes all that the workload runs.
		for range 3 {
			if err := runIsolatedProgram(sharedCodeWorkload); err != nil {
				t.Fatal(err)
			}
		}
		before := startShareSnapshot()
		for i := 1; i <= 2; i++ {
			if err := runIsolatedProgram(sharedCodeWorkload); err != nil {
				t.Fatalf("interpreter %d: %v", i, err)
			}
		}
		after := startShareSnapshot()
		if !maps.Equal(before, after) {
			for _, d := range diffSharedState(before, after) {
				t.Errorf("changed: %s", d)
			}
		}
	})
}

// TestSharedCodeAtOnce runs the workload in interpreters that start at once and
// make their code of the same templates: the race detector sees what they
// share. So do subinterpreters with a GIL of their own.
func TestSharedCodeAtOnce(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		for range 2 {
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Go(func() {
					<-start
					src := sharedCodeWorkload
					if i%4 == 3 {
						src = "import _interpreters\nfor _ in range(2):\n    i = _interpreters.create('isolated')\n" +
							"    r = _interpreters.exec(i, '''" + strings.ReplaceAll(src, "'''", `"""`) + "''')\n    assert r is None, r\n    _interpreters.destroy(i)\n"
					}
					if err := runIsolatedProgram(src); err != nil {
						t.Errorf("interpreter %d: %v", i, err)
					}
				})
			}
			close(start)
			wg.Wait()
		}
	})
}

// startWith starts an interpreter, in whose start during runs.
func startWith(t *testing.T, during func(ts *ThreadState)) *ThreadState {
	t.Helper()
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &strings.Builder{}, &strings.Builder{}
	config.InitMain = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatal(status.ErrMsg)
	}
	during(ts)
	if status := Py_InitializeMain(ts); _PyStatus_EXCEPTION(status) {
		t.Fatal(status.ErrMsg)
	}
	return ts
}

// readOfLibrary is _embedded_code of a file of the library, for the marshal data of
// its code object.
func readOfLibrary(ts *ThreadState, data string) Value {
	return PyMarshal_ReadTrustedObjectFromString(ts, data, true)
}

// memoryLibrary is a library with the file name, whose contents are the string pyc,
// not a copy, as those of the embedded library are.
type memoryLibrary struct {
	fs.FS
	name, pyc string
}

func (l *memoryLibrary) ReadString(name string) (string, bool) { return l.pyc, name == l.name }

// TestSharedCodeOfTheLibrary: the code that the importer reads from a bytecode file of
// the library makes a template when the library is part of the executable, and that of
// a library of the host's or of other bytes does not.
func TestSharedCodeOfTheLibrary(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const name = "encodings/__pycache__/library.orochi-315.pyc"
		ts := startWith(t, func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, "x = '"+strings.Repeat("l", codeDataMin)+"'\n", "library.py")
			library := &memoryLibrary{name: name, pyc: strings.Repeat("h", 16) + PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))}
			config := &ts.interp.config
			defer func(files fs.FS, trusted bool) { config.EmbeddedStdlib, config.EmbeddedStdlibTrusted = files, trusted }(config.EmbeddedStdlib, config.EmbeddedStdlibTrusted)
			config.EmbeddedStdlib = library
			for _, test := range []struct {
				what    string
				trusted bool
				given   func(read Value) Value
				want    int
			}{
				{"the library", true, func(read Value) Value { return read }, 1},
				{"a copy of a file of the library", true, func(Value) Value { return PyBytes_FromString(strings.Clone(library.pyc)) }, 0},
				{"a library of the host's", false, func(read Value) Value { return read }, 0},
			} {
				config.EmbeddedStdlibTrusted = test.trusted
				before := len(libraryCode.wanted)
				delete(libraryCode.noted, codeDataOf(library.pyc[16:]))
				read := embeddedStdlibRead(ts, NULL, []Value{PyUnicode_FromString(name)})
				if read.IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				code := embeddedStdlibCode(ts, NULL, []Value{PyUnicode_FromString(name), test.given(read)})
				if PyCode_Check(code) != (test.want == 1) {
					t.Errorf("%s: _embedded_code returned %s", test.what, Py_TYPE(code).TpName)
				}
				if got := len(libraryCode.wanted) - before; got != test.want {
					t.Errorf("%s: %d code objects noted, want %d", test.what, got, test.want)
				}
			}
			before := len(libraryCode.wanted)
			delete(libraryCode.noted, codeDataOf(library.pyc[16:]))
			if marshal_loads_impl(ts, NULL, library.pyc[16:], false, 1).IsNULL() || len(libraryCode.wanted) != before {
				t.Error("marshal.loads notes a code object")
			}
		})
		defer Py_FinalizeEx(ts)
	})
}

// TestSharedCodeOfTheHost: code that a start reads from elsewhere than the
// executable makes no template, and its names are not among the strs that later
// interpreters begin with.
func TestSharedCodeOfTheHost(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		var data string
		first := startWith(t, func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, "def quaint_name_of_the_host(): pass\nx = '"+strings.Repeat("s", codeDataMin)+"'\n", "host.py")
			data = PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			for _, own := range []bool{true, false} {
				if marshal_loads_impl(ts, NULL, strings.Clone(data), own, 1).IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
			}
		})
		defer Py_FinalizeEx(first)
		second := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		if len(sharedTemplates()) < 5 || second.interp.nshared == nstatic {
			t.Error("the second interpreter has no templates of the frozen modules")
		}
		if codeTemplateOf(second, data) != nil {
			t.Error("the code of the host has a template")
		}
		for _, ts := range []*ThreadState{second, first} {
			s := asStr(PyUnicode_FromString("quaint_name_of_the_host"))
			if got := PyUnicode_InternMortal(ts, s); (got == s) != (ts == second) {
				t.Errorf("the second interpreter is %v: its own str of the name is interned: %v", ts == second, got == s)
			}
		}
	})
}

// TestSharedCodeOfManyNames has a start read code with more names than the
// table of the interned strings of an interpreter takes before it ages: each is
// still the one str of its text in the interpreters that use the template.
func TestSharedCodeOfManyNames(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const n = internedMin + 1000
		var src strings.Builder
		for i := range n {
			fmt.Fprintf(&src, "name_%d\n", i)
		}
		var data string
		first := startWith(t, func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, src.String(), "names.py")
			data = PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			if readOfLibrary(ts, data).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		})
		defer Py_FinalizeEx(first)
		second := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		tmpl := codeTemplateOf(second, data)
		if tmpl == nil {
			t.Fatal("no template")
		}
		names := asCode(tmpl.instantiate(second)).names()
		if len(names) != n {
			t.Fatalf("%d names, want %d", len(names), n)
		}
		others := 0
		for i, name := range names {
			if !Is(PyUnicode_InternFromString(second, fmt.Sprintf("name_%d", i)).value(), name.value()) ||
				!Is(PyUnicode_InternMortal(second, asStr(PyUnicode_FromString(fmt.Sprintf("name_%d", i)))).value(), name.value()) {
				others++
			}
		}
		if others != 0 {
			t.Errorf("%d of the %d names are not the interned str of their text", others, n)
		}
	})
}

// TestSharedCodeOfAFile checks the templates of the code of a bytecode file.
func TestSharedCodeOfAFile(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const src = `
def f(a, *, b=(1, 'two words', b'three')):
    'the docstring'
    return {x for x in a if x in {'some words', 'other words', 3}}, a[1:-1]
`
		start := func(during func(ts *ThreadState)) *ThreadState { return startWith(t, during) }
		var data string
		first := start(func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, src+"x = '"+strings.Repeat("s", codeDataMin)+"'\n", "file.py")
			data = PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			if readOfLibrary(ts, data).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		})
		defer Py_FinalizeEx(first)
		if !slices.Contains(libraryCode.wanted, data) {
			t.Fatalf("the code object of the file is not among the %d of the start", len(libraryCode.wanted))
		}
		before := len(libraryCode.wanted)
		if readOfLibrary(first, data); len(libraryCode.wanted) != before {
			t.Error("the code object is noted twice")
		}

		second := start(func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		tmpl := codeTemplateOf(second, data)
		if tmpl == nil {
			t.Fatal("no template")
		}
		var events []string
		PySys_SetInterpreterAuditHook(second.interp, func(ts *ThreadState, event string, args Value) int {
			if event == "marshal.loads" {
				events = append(events, PyBytes_AS_STRING(PyTuple_GET_ITEM(asTuple(args), 0)))
			}
			return 0
		})
		co := readOfLibrary(second, data)
		if co.IsNULL() || asCode(co).coNamesAt != rootOf(tmpl).coNamesAt {
			t.Error("the code object is not made of the template")
		}
		if !slices.Equal(events, []string{data}) {
			t.Errorf("%d audit events marshal.loads, want 1 with the data", len(events))
		}
		PySys_SetInterpreterAuditHook(second.interp, func(ts *ThreadState, event string, args Value) int {
			PyErr_SetString(ts, PyExc_RuntimeError, event)
			return -1
		})
		if !readOfLibrary(second, data).IsNULL() || formatExceptionForPanic(second) != "RuntimeError: marshal.loads" {
			t.Error("an audit hook does not stop the reading")
		}
		PyErr_Clear(second)
		PySys_SetInterpreterAuditHook(second.interp, nil)

		// Compiled functions are bound to the code objects of a template as to
		// others.
		f := &AOTFunc{Path: "file.py", Qualname: "f"}
		aotTestCode = func(co *PyCodeObject) *AOTFunc {
			if co.coQualname.goString() == "f" {
				return f
			}
			return nil
		}
		aotRegistry.n.Add(1)
		defer func() { aotTestCode = nil; aotRegistry.n.Add(-1) }()
		bound := 0
		eachObject(readOfLibrary(second, data), map[*Object]bool{}, func(v Value) {
			if PyCode_Check(v) && asCode(v).coAOT == f {
				bound++
			}
		})
		if bound != 1 {
			t.Errorf("%d code objects have the compiled function, want 1", bound)
		}
	})
}

// TestSharedCodeInSteps: the code that interpreters read after their start makes a
// template when it is read for the second time, which every interpreter made after that
// has, however small it is, and none made before.
func TestSharedCodeInSteps(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		start := func() *ThreadState {
			ts := startWith(t, func(ts *ThreadState) {})
			t.Cleanup(func() { Py_FinalizeEx(ts) })
			return ts
		}
		read := func(ts *ThreadState, name string, size int) string {
			co := marshalTestCompile(t, ts, "def "+name+"(): return '"+strings.Repeat("s", size)+"'\n", name+".py")
			data := PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			if readOfLibrary(ts, data).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
			return data
		}
		start()
		second := start()
		large := read(second, "a_large_module", 100_000)
		third := start()
		if third.interp.nshared != second.interp.nshared || internedLookup(third.interp, "a_large_module") != nil {
			t.Error("what one interpreter has read after its start is shared")
		}
		readOfLibrary(third, large)
		fourth := start()
		if codeTemplateOf(second, large) != nil || codeTemplateOf(third, large) != nil || codeTemplateOf(fourth, large) == nil {
			t.Fatal("the code that two interpreters have read is not that of the next one")
		}
		name := internedLookup(fourth.interp, "a_large_module")
		if name == nil || !Is(name.value(), asCode(readOfLibrary(fourth, large)).nameAt(0)) {
			t.Error("the name in the template is not the interned one")
		}
		for i, ts := range []*ThreadState{second, third} {
			own := internedLookup(ts.interp, "a_large_module")
			if own == nil || own == name || PyUnicode_InternFromString(ts, "a_large_module") != own ||
				!Is(own.value(), asCode(readOfLibrary(ts, large)).nameAt(0)) {
				t.Errorf("interpreter %d, which is older than the template, has not its own name", i+2)
			}
		}
		small := read(fourth, "a_small_module", 10)
		readOfLibrary(fourth, small)
		if codeTemplateOf(fourth, small) != nil {
			t.Error("an interpreter has a template of what it has read itself")
		}
		if fifth := start(); codeTemplateOf(fifth, small) == nil || codeTemplateOf(fifth, large) != codeTemplateOf(fourth, large) {
			t.Error("the interpreter after the second reading of a small module has not the templates of both")
		}
	})
}

// TestSharedCodeWhileOthersStart has interpreters read new modules, each of them twice,
// while others start and make templates of them.
func TestSharedCodeWhileOthersStart(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		var modules []string
		maker := startWith(t, func(ts *ThreadState) {})
		for i := range 40 {
			co := marshalTestCompile(t, maker, fmt.Sprintf("def name_%d(x): return (x, %d, 'text %d', b'%s')\nresult = name_%[1]d(None)\n", i, i, i, strings.Repeat("b", 4000)), "module.py")
			modules = append(modules, PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(maker, co.value(), Py_MARSHAL_VERSION, 1, nil)))
		}
		Py_FinalizeEx(maker)
		run := func(ts *ThreadState, m int) {
			d := PyDict_New()
			if PyEval_EvalCode(ts, readOfLibrary(ts, modules[m]), asDict(d), d).IsNULL() {
				t.Error(formatExceptionForPanic(ts))
				return
			}
			result := PyDict_GetItemString(ts, d, "result")
			if got := asStr(PyObject_Repr(ts, result)).goString(); !strings.HasPrefix(got, fmt.Sprintf("(None, %d, 'text %d', b'bbb", m, m)) {
				t.Errorf("module %d gives %.60s", m, got)
			}
		}
		var wg sync.WaitGroup
		for g := range 4 {
			wg.Go(func() {
				for i := range 10 {
					ts := startWith(t, func(ts *ThreadState) {})
					run(ts, 4*i+g)
					run(ts, 4*i+(g+1)%4)
					run(ts, i)
					Py_FinalizeEx(ts)
				}
			})
		}
		wg.Wait()
		last := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(last)
		for m, data := range modules {
			if codeTemplateOf(last, data) == nil {
				t.Errorf("no template of module %d", m)
			}
			run(last, m)
		}
	})
}

// TestSharedCodeOwnParts checks what each code object of a template has for
// itself: a version, which the caches tell the functions of an interpreter
// apart by, and the table of a frozenset whose strs are the interpreter's own.
func TestSharedCodeOwnParts(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const src = "def f(x): return x in {'a b', 'c d', 'e f', 'g h', 'i j', 'k l', 'm n', 'o p', 'q r', 's t'}\n" +
			"def g(x): return f(x)\nhas = f('c d') and g('s t') and not g('c  d')\n"
		read := func(ts *ThreadState, data string) Value {
			co := readOfLibrary(ts, data)
			if co.IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
			return co
		}
		var data string
		first := startWith(t, func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, src+"x = '"+strings.Repeat("s", codeDataMin)+"'\n", "file.py")
			data = PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			read(ts, data)
		})
		defer Py_FinalizeEx(first)
		ts := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(ts)
		if codeTemplateOf(ts, data) == nil {
			t.Fatal("no template")
		}

		versions, seen := make(map[uint32]bool), make(map[*Object]bool)
		codes := 0
		version := func(v Value) {
			if PyCode_Check(v) {
				codes++
				versions[asCode(v).coVersion] = true
			}
		}
		eachObject(marshalTestCompile(t, ts, src, "other.py").value(), seen, version)
		for range 2 {
			for _, tmpl := range sharedTemplates() {
				eachObject(tmpl.instantiate(ts), seen, version)
			}
		}
		if len(versions) != codes {
			t.Errorf("%d code objects have %d versions", codes, len(versions))
		}

		sets := func(co Value) (sets []*PySetObject) {
			eachObject(co, make(map[*Object]bool), func(v Value) {
				if PyFrozenSet_Check(v) {
					sets = append(sets, cast[PySetObject](v.O))
				}
			})
			return sets
		}
		one := read(ts, data)
		if n := len(sets(one)); n != 1 || len(sets(one)[0].table) <= PySet_MINSIZE {
			t.Fatalf("%d sets in the code, want one with a table of its own", n)
		}
		before := slices.Clone(sets(one)[0].table)
		two := read(ts, data)
		if &sets(one)[0].table[0] == &sets(two)[0].table[0] {
			t.Error("two frozensets have one table")
		}
		for i, e := range sets(one)[0].table {
			if !Is(e.key.value(), before[i].key.value()) {
				t.Errorf("entry %d of a frozenset has changed", i)
			}
		}
	})
}

// TestSharedCodeWithoutDebugRanges checks that an interpreter without the
// columns of the positions neither makes nor uses templates, which have them.
func TestSharedCodeWithoutDebugRanges(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		start := func(ranges int) *ThreadState {
			var config PyConfig
			PyConfig_InitIsolatedConfig(&config)
			config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &strings.Builder{}, &strings.Builder{}
			config.CodeDebugRanges = ranges
			ts, status := Py_InitializeFromConfig(&config)
			if _PyStatus_EXCEPTION(status) {
				t.Fatal(status.ErrMsg)
			}
			t.Cleanup(func() { Py_FinalizeEx(ts) })
			return ts
		}
		columns := func(ts *ThreadState) bool {
			src := "import _imp\ncolumns = any(p[2] is not None for p in _imp.get_frozen_object('zipimport').co_positions())\n" +
				"if columns: raise KeyError\n"
			return PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0
		}
		if columns(start(0)) {
			t.Error("the first interpreter has columns")
		}
		if len(libraryCode.wanted) != 0 {
			t.Error("an interpreter without columns has left code for templates")
		}
		for range 2 {
			if !columns(start(1)) {
				t.Error("an interpreter has no columns")
			}
		}
		if len(sharedTemplates()) == 0 {
			t.Error("no templates")
		}
		if columns(start(0)) {
			t.Error("a later interpreter without columns has them")
		}
	})
}

// TestSharedCodeLimits checks what has no template: more data than libraryCodeMax,
// a tuple that holds itself, and specialized instructions of an encoding that
// two code objects have in common.
func TestSharedCodeLimits(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		libraryCode.size = libraryCodeMax - 100_000
		startAndEnd(t, 1)
		startAndEnd(t, 1)
		if libraryCode.size > libraryCodeMax {
			t.Errorf("templates of %d bytes, want at most %d", libraryCode.size, libraryCodeMax)
		}
		if n := len(sharedTemplates()); n == 0 || n > 8 {
			t.Errorf("%d templates of the first 100,000 bytes", n)
		}

		ts := newInitializedThreadState(t)
		defer Py_FinalizeEx(ts)
		tup := tupleFromSlice([]Value{MakeInt(1), NULL})
		tup.ObItem[1] = tup.value()
		b := codeTemplateBuilder{ts: ts, refs: make(map[*Object]templateRef)}
		if _, ok := b.add(tup.value()); ok {
			t.Error("a tuple that holds itself has a template")
		}
		if _, ok := b.add(PyList_New(0).value()); ok {
			t.Error("a list has a template")
		}

		one, two, same := newCodeObject(), newCodeObject(), newCodeObject()
		one.setInstrsData("instructions")
		two.setInstrsData("others")
		same.setInstrsData(one.instrsData())
		specializedCodes.add([]templateObject{&templateCode{co: one}, &templateCode{co: two}, &templateCode{co: same}})
		for _, co := range []*PyCodeObject{one, two, same} {
			sharedSpecialized(co).leave(&specializedInstrs{})
		}
		if sharedSpecialized(one).load() != nil || sharedSpecialized(same).load() != nil {
			t.Error("two code objects with one encoding share the specialized instructions")
		}
		if sharedSpecialized(two).load() == nil {
			t.Error("a code object with its own encoding does not share the specialized instructions")
		}
	})
}

// TestStartNames: the names of the functions and constants of the built-in
// modules that every start makes are the same strs in the interpreters after the
// first, each start has interned them, and no other name that an interpreter has
// interned is shared.
func TestStartNames(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		tables := make(map[string]bool)
		for _, table := range startNameTables {
			table(func(name string) { tables[name] = true })
		}
		if !tables["getrefcount"] || !tables["__import__"] || len(tables) < 200 {
			t.Fatalf("the tables have %d names", len(tables))
		}
		const quaint = "quaint_name_of_a_module_of_the_host"
		first := startWith(t, func(ts *ThreadState) { PyUnicode_InternFromString(ts, quaint) })
		defer Py_FinalizeEx(first)
		for name := range tables {
			if internedLookup(first.interp, name) == nil {
				t.Errorf("the start of the first interpreter has not interned %s", name)
			}
		}
		second := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		third := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(third)
		for name := range tables {
			s := internedLookup(second.interp, name)
			if s == nil || s != internedLookup(third.interp, name) || s.hash == -1 {
				t.Errorf("%s is not one str of two interpreters, with its hash", name)
			}
		}
		code := make(map[string]bool)
		for _, tmpl := range sharedTemplates() {
			eachObject(rootOf(tmpl).value(), map[*Object]bool{}, func(v Value) {
				if PyUnicode_Check(v) {
					code[PyUnicode_AsUTF8(asStr(v))] = true
				}
			})
		}
		for _, s := range sharedStrs.places.Load().strs[nstatic:second.interp.nshared] {
			if name := PyUnicode_AsUTF8(s); !tables[name] && !code[name] {
				t.Errorf("%q is shared, and is no name of the tables or of the code of the start", name)
			}
		}
		if internedLookup(second.interp, quaint) != nil {
			t.Error("the second interpreter has a name that only the first has interned")
		}
	})
}
