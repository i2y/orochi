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
		for _, part := range []Value{co.coConsts.value(), co.coNames.value(), co.coLocalsplusnames.value(),
			co.coFilename.value(), co.coName.value(), co.coQualname.value()} {
			eachObject(part, seen, f)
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

// TestStartCodeIsMadeForTheSecond checks that a process with one interpreter
// has no templates, and that the second one makes them of all that the first
// has read.
func TestStartCodeIsMadeForTheSecond(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		if startCode.share.Load() != nil {
			t.Error("the first interpreter made templates")
		}
		wanted := slices.Clone(startCode.wanted)
		if len(wanted) < 10 {
			t.Errorf("the first interpreter has read %d code objects", len(wanted))
		}
		startAndEnd(t, 1)
		share := startCode.share.Load()
		if share == nil {
			t.Fatal("the second interpreter made no templates")
		}
		for _, data := range wanted {
			if share.templates[codeDataOf(data)] == nil {
				t.Errorf("no template of the code object of %d bytes that begins with %q", len(data), data[:80])
			}
		}
		if len(startCode.refused) != 0 {
			t.Errorf("%d code objects have no template", len(startCode.refused))
		}
		startAndEnd(t, 2)
		if startCode.share.Load() != share {
			t.Error("a later interpreter that reads nothing new made templates again")
		}
		ran := 0
		for _, s := range share.specialized {
			if s.load() != nil {
				ran++
			}
		}
		if ran < 100 {
			t.Errorf("the specialized instructions of %d code objects are kept", ran)
		}
	})
}

// TestStartCodeOfAFailedStart checks that an interpreter whose start does not
// come to its end leaves nothing for the others.
func TestStartCodeOfAFailedStart(t *testing.T) {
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
		if len(ts.interp.startReads) == 0 {
			t.Error("the interpreter has read no code")
		}
		PyRuntime_Abandon(ts)
		if len(startCode.wanted) != 0 || startCode.pending.Load() || startCode.share.Load() != nil {
			t.Error("the start that failed has left code")
		}
		startAndEnd(t, 2)
		if startCode.share.Load() == nil {
			t.Error("no templates after two starts")
		}
	})
}

// TestStartCodeEqualsWhatMarshalReads compares each code object that a template
// makes with the one that marshal reads from the same data in an interpreter
// that has no templates.
func TestStartCodeEqualsWhatMarshalReads(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		plain := newInitializedThreadState(t)
		defer Py_FinalizeEx(plain)
		ts := newInitializedThreadState(t)
		defer Py_FinalizeEx(ts)
		if plain.interp.startShare != nil || ts.interp.startShare == nil {
			t.Fatal("the first interpreter has templates or the second has none")
		}
		kinds := make(map[string]int)
		for data, tmpl := range ts.interp.startShare.templates {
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
			root := asCode(Value{O: &tmpl.objects[tmpl.root].code.co.Object})
			name := root.coFilename.goString()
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

// TestStartCodeSharesNothingThatChanges walks the code objects of the start of
// two interpreters: what both reach is of a kind that no program can change,
// and has its hash already.
func TestStartCodeSharesNothingThatChanges(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		a, b := newInitializedThreadState(t), newInitializedThreadState(t)
		defer Py_FinalizeEx(a)
		defer Py_FinalizeEx(b)
		share := a.interp.startShare
		if share == nil || b.interp.startShare != share {
			t.Fatal("the two interpreters do not share their templates")
		}
		reached := func(ts *ThreadState) map[*Object]bool {
			seen := make(map[*Object]bool)
			for _, tmpl := range share.templates {
				eachObject(tmpl.instantiate(ts), seen, func(Value) {})
			}
			return seen
		}
		ofA, ofB, both := reached(a), reached(b), 0
		for _, tmpl := range share.templates {
			for i := range tmpl.objects {
				o := &tmpl.objects[i]
				var own *Object
				switch {
				case o.str != nil:
					own = &o.str.Object
				case o.set != nil:
					own = &o.set.set.Object
				case o.code != nil:
					own = &o.code.co.Object
				}
				if own != nil && (ofA[own] || ofB[own]) {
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
				} else if key := PyUnicode_AsUTF8(s); a.interp.sharedInterned[key] != s {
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

// startCodeWorkload looks at the code of the start in all the ways that make
// something of a code object or of what it holds.
const startCodeWorkload = `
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

// startShareSnapshot describes what a startShare holds: every field that a
// program could change by way of an interpreter.
func startShareSnapshot(share *startShare) map[string]string {
	snap := map[string]string{"interned": fmt.Sprint(len(share.interned)), "templates": fmt.Sprint(len(share.templates))}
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
			snap[key] = fmt.Sprintf("code=%p inline=%p lazy=%p monitoring=%p weakrefs=%p handlers=%v kinds=%q", co.code, co.coInline,
				co.coLazy.Load(), co.coMonitoring, co.coWeakreflist, co.coExceptiontable, co.kinds())
		}
	}
	for _, tmpl := range share.templates {
		eachObject(Value{O: &tmpl.objects[tmpl.root].code.co.Object}, seen, note)
	}
	for p, s := range share.specialized {
		if made := s.load(); made != nil {
			snap[fmt.Sprintf("specialized object %p", p)] = fmt.Sprintf("instrs=%v pool=%v", made.instrs, made.pool)
		}
	}
	return snap
}

// TestStartCodeUnchanged checks that what the interpreters share of the code of
// the start stays as it was made, whatever a program does with its code
// objects.
func TestStartCodeUnchanged(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 2)
		if err := runIsolatedProgram(startCodeWorkload); err != nil {
			t.Fatal(err)
		}
		// That has specialized all that the workload runs.
		share := startCode.share.Load()
		before := startShareSnapshot(share)
		for i := 1; i <= 2; i++ {
			if err := runIsolatedProgram(startCodeWorkload); err != nil {
				t.Fatalf("interpreter %d: %v", i, err)
			}
		}
		if startCode.share.Load() != share {
			t.Error("there are new templates")
		}
		after := startShareSnapshot(share)
		if !maps.Equal(before, after) {
			for _, d := range diffSharedState(before, after) {
				t.Errorf("changed: %s", d)
			}
		}
	})
}

// TestStartCodeAtOnce runs the workload in interpreters that start at once and
// make their code of the same templates: the race detector sees what they
// share. So do subinterpreters with a GIL of their own.
func TestStartCodeAtOnce(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startAndEnd(t, 1)
		for range 2 {
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Go(func() {
					<-start
					src := startCodeWorkload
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

// loadsOfLibrary is marshal.loads of a code object of the embedded library.
func loadsOfLibrary(ts *ThreadState, data string, allow int) Value {
	if ts.interp.startReading {
		ts.interp.startLibraryCode = data
	}
	return marshal_loads_impl(ts, NULL, strings.Clone(data), true, allow)
}

// ownsPyc is a library whose memory is the string pyc.
type ownsPyc struct {
	fs.FS
	pyc string
}

func (l *ownsPyc) OwnsString(data string) bool {
	return unsafe.StringData(data) == unsafe.StringData(l.pyc) && len(data) == len(l.pyc)
}

// TestStartCodeOfTheLibrary: the code of a bytecode file that _embedded_code gets
// in the memory of the embedded library makes a template when marshal.loads reads
// a copy of it next, and no other does.
func TestStartCodeOfTheLibrary(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const name = "encodings/__pycache__/library.orochi-315.pyc"
		noted := func(ts *ThreadState) int { return len(ts.interp.startReads) }
		ts := startWith(t, func(ts *ThreadState) {
			pyc := func(text string) string {
				co := marshalTestCompile(t, ts, "x = '"+strings.Repeat(text, codeDataMin)+"'\n", "library.py")
				return strings.Repeat("h", 16) + PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			}
			library := &ownsPyc{pyc: pyc("l")}
			config := &ts.interp.config
			defer func(old fs.FS) { config.EmbeddedStdlib = old }(config.EmbeddedStdlib)
			config.EmbeddedStdlib = library
			// read is _code_from_pyc_data of the importer: a call of _embedded_code
			// with the contents given, and marshal.loads of the rest of data.
			read := func(what, given, data string, want int) {
				t.Helper()
				before := noted(ts)
				if !Is(embeddedStdlibCode(ts, NULL, []Value{PyUnicode_FromString(name), PyBytes_FromString(given)}), Py_None) {
					t.Fatalf("%s: _embedded_code returned no None", what)
				}
				if marshal_loads_impl(ts, NULL, strings.Clone(data[16:]), false, 1).IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				if got := noted(ts) - before; got != want {
					t.Errorf("%s: %d code objects noted, want %d", what, got, want)
				}
			}
			host := pyc("h")
			read("the library", library.pyc, library.pyc, 1)
			read("a copy of the library", strings.Clone(library.pyc), library.pyc, 0)
			read("a file of the host", host, host, 0)
			read("the library, then other data", library.pyc, host, 0)
			before := noted(ts)
			if marshal_loads_impl(ts, NULL, library.pyc[16:], false, 1).IsNULL() || noted(ts) != before {
				t.Error("marshal.loads on its own notes a code object")
			}
		})
		defer Py_FinalizeEx(ts)
	})
}

// TestStartCodeOfTheHost: code that a start reads from elsewhere than the
// executable makes no template, and its names are not among the strs that later
// interpreters begin with.
func TestStartCodeOfTheHost(t *testing.T) {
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
		if share := second.interp.startShare; share == nil || len(share.templates) < 5 {
			t.Error("the second interpreter has no templates of the frozen modules")
		}
		if codeTemplateOf(second, shareCodeData(data, false)) != nil {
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

// TestStartCodeOfManyNames has a start read code with more names than the
// table of the interned strings of an interpreter takes before it ages: each is
// still the one str of its text in the interpreters that use the template.
func TestStartCodeOfManyNames(t *testing.T) {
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
			if loadsOfLibrary(ts, data, 1).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		})
		defer Py_FinalizeEx(first)
		second := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		tmpl := codeTemplateOf(second, shareCodeData(data, false))
		if tmpl == nil {
			t.Fatal("no template")
		}
		names := asCode(tmpl.instantiate(second)).coNames.ObItem
		if len(names) != n {
			t.Fatalf("%d names, want %d", len(names), n)
		}
		others := 0
		for i, name := range names {
			if !Is(PyUnicode_InternFromString(second, fmt.Sprintf("name_%d", i)).value(), name) ||
				!Is(PyUnicode_InternMortal(second, asStr(PyUnicode_FromString(fmt.Sprintf("name_%d", i)))).value(), name) {
				others++
			}
		}
		if others != 0 {
			t.Errorf("%d of the %d names are not the interned str of their text", others, n)
		}
	})
}

// TestStartCodeOfAFile checks the templates of code that the start reads with
// marshal.loads, as the importers do for files of bytecode.
func TestStartCodeOfAFile(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const src = `
def f(a, *, b=(1, 'two words', b'three')):
    'the docstring'
    return {x for x in a if x in {'some words', 'other words', 3}}, a[1:-1]
`
		start := func(during func(ts *ThreadState)) *ThreadState { return startWith(t, during) }
		loads := func(ts *ThreadState, data string, allow int) Value {
			return loadsOfLibrary(ts, data, allow)
		}
		var data string
		first := start(func(ts *ThreadState) {
			co := marshalTestCompile(t, ts, src+"x = '"+strings.Repeat("s", codeDataMin)+"'\n", "file.py")
			data = PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(ts, co.value(), Py_MARSHAL_VERSION, 1, nil))
			if loads(ts, data, 1).IsNULL() {
				t.Fatal(formatExceptionForPanic(ts))
			}
		})
		defer Py_FinalizeEx(first)
		if !slices.Contains(startCode.wanted, data) {
			t.Fatalf("the code object of the file is not among the %d of the start", len(startCode.wanted))
		}
		before := len(startCode.wanted)
		if loads(first, data[:len(data)-1]+"N", 1); len(startCode.wanted) != before || first.interp.startReads != nil {
			t.Error("the interpreter still notes what it reads after its start")
		}
		PyErr_Clear(first)

		second := start(func(ts *ThreadState) {})
		defer Py_FinalizeEx(second)
		tmpl := codeTemplateOf(second, shareCodeData(data, false))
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
		co := loads(second, data, 1)
		if co.IsNULL() || asCode(co).coNames != tmpl.objects[tmpl.root].code.co.coNames {
			t.Error("the code object is not made of the template")
		}
		if !slices.Equal(events, []string{data}) {
			t.Errorf("%d audit events marshal.loads, want 1 with the data", len(events))
		}
		for _, ts := range []*ThreadState{first, second} {
			if !loads(ts, data, 0).IsNULL() || PyErr_Occurred(ts) == nil {
				t.Fatal("loads with allow_code=False gave a code object")
			}
			if got := formatExceptionForPanic(ts); got != "ValueError: unmarshalling code objects is disallowed" {
				t.Errorf("loads with allow_code=False: %s", got)
			}
			PyErr_Clear(ts)
		}
		PySys_SetInterpreterAuditHook(second.interp, func(ts *ThreadState, event string, args Value) int {
			PyErr_SetString(ts, PyExc_RuntimeError, event)
			return -1
		})
		if !loads(second, data, 1).IsNULL() || formatExceptionForPanic(second) != "RuntimeError: marshal.loads" {
			t.Error("an audit hook does not stop loads")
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
		eachObject(loads(second, data, 1), map[*Object]bool{}, func(v Value) {
			if PyCode_Check(v) && asCode(v).coAOT == f {
				bound++
			}
		})
		if bound != 1 {
			t.Errorf("%d code objects have the compiled function, want 1", bound)
		}
	})
}

// TestStartCodeOwnParts checks what each code object of a template has for
// itself: a version, which the caches tell the functions of an interpreter
// apart by, and the table of a frozenset whose strs are the interpreter's own.
func TestStartCodeOwnParts(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const src = "def f(x): return x in {'a b', 'c d', 'e f', 'g h', 'i j', 'k l', 'm n', 'o p', 'q r', 's t'}\n" +
			"def g(x): return f(x)\nhas = f('c d') and g('s t') and not g('c  d')\n"
		read := func(ts *ThreadState, data string) Value {
			co := loadsOfLibrary(ts, data, 1)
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
		if codeTemplateOf(ts, shareCodeData(data, false)) == nil {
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
			for _, tmpl := range ts.interp.startShare.templates {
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

// TestStartCodeWithoutDebugRanges checks that an interpreter without the
// columns of the positions neither makes nor uses templates, which have them.
func TestStartCodeWithoutDebugRanges(t *testing.T) {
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
		if len(startCode.wanted) != 0 {
			t.Error("an interpreter without columns has left code for templates")
		}
		for range 2 {
			if !columns(start(1)) {
				t.Error("an interpreter has no columns")
			}
		}
		if startCode.share.Load() == nil {
			t.Error("no templates")
		}
		if columns(start(0)) {
			t.Error("a later interpreter without columns has them")
		}
	})
}

// TestStartCodeLimits checks what has no template: more data than startCodeMax,
// a tuple that holds itself, and specialized instructions of an encoding that
// two code objects have in common.
func TestStartCodeLimits(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		startCode.size = startCodeMax - 100_000
		startAndEnd(t, 2)
		if startCode.size > startCodeMax {
			t.Errorf("templates of %d bytes, want at most %d", startCode.size, startCodeMax)
		}
		if n := len(startCode.share.Load().templates); n == 0 || n > 8 {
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

		share := &startShare{specialized: make(map[*byte]*specializedCode)}
		one, two, same := newCodeObject(), newCodeObject(), newCodeObject()
		one.setInstrsData("instructions")
		two.setInstrsData("others")
		same.setInstrsData(one.instrsData())
		share.addSpecialized([]templateObject{{code: &templateCode{co: one}}, {code: &templateCode{co: two}}, {code: &templateCode{co: same}}})
		ts.interp.startShare = share
		if sharedSpecialized(ts, one) != nil || sharedSpecialized(ts, same) != nil {
			t.Error("two code objects with one encoding share the specialized instructions")
		}
		if sharedSpecialized(ts, two) == nil {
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
		for _, tmpl := range second.interp.startShare.templates {
			for i := range tmpl.objects {
				if c := tmpl.objects[i].code; c != nil {
					eachObject(c.co.value(), map[*Object]bool{}, func(v Value) {
						if PyUnicode_Check(v) {
							code[PyUnicode_AsUTF8(asStr(v))] = true
						}
					})
				}
			}
		}
		for name := range second.interp.sharedInterned {
			if staticInterned[name] == nil && !tables[name] && !code[name] {
				t.Errorf("%q is shared, and is no name of the tables or of the code of the start", name)
			}
		}
		if internedLookup(second.interp, quaint) != nil {
			t.Error("the second interpreter has a name that only the first has interned")
		}
	})
}
