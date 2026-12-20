package vm

// Tests of python_ast.go and zpython_ast.go (the _ast module), of
// ast_validate.go and of compile()'s AST objects: Python programs that use
// _ast run with orochi and with CPython 3.14, whose outputs must be the
// same.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// astStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports _ast.
var astStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _ast\n")
	return status == 0
})

// astStartupOpen reports whether a program run by runOrochi also has
// open() (which needs _io), with which the corpus programs read their
// files.
var astStartupOpen = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _ast\nopen\n")
	return status == 0
})

// checkASTProgram runs src, which imports _ast, with orochi and with
// CPython 3.14 and fails the test when their standard output or error
// differ.
//
// orochi: the test is checkSameAsCPython's when the start-up installs the
// import system, so that src imports _ast. When it does not (as before the
// start-up installed the import system's core), the orochi run starts an
// interpreter as the start-up does, puts _ast in sys.modules itself and
// runs src as the -c command runs it.
func checkASTProgram(t *testing.T, src string) {
	t.Helper()
	if astStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	gotOut, gotErr := runASTProgram(t, src)
	if gotOut == wantOut && gotErr == wantErr {
		return
	}
	if matches315Reference(t, src, gotOut, gotErr, wantStatus) {
		return
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runASTProgram runs src in the __main__ module of a new interpreter whose
// sys.modules has _ast (see checkASTProgram), and returns what it wrote to
// the standard output and error. A panic of the interpreter fails the
// test.
func runASTProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	if astStartupImports() {
		out, err, _ := runOrochi(src)
		return out, err
	}
	return runASTProgramSetup(t, src, nil)
}

// runASTProgramSetup is runASTProgram, with setup run on the dict of
// __main__ before src: it gives the program what it cannot get itself in
// orochi yet (the files that open() would read). setup returns "", or
// why it failed.
func runASTProgramSetup(t *testing.T, src string, setup func(ts *ThreadState, main Value) string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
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
		mod := PyInit__ast(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "_ast", mod) < 0 {
			failure = "module _ast: " + formatExceptionForPanic(ts)
			return
		}
		if setup != nil {
			main := PyImport_AddModuleRef(ts, "__main__")
			if main.IsNULL() {
				failure = "__main__: " + formatExceptionForPanic(ts)
				return
			}
			if failure = setup(ts, PyModule_GetDict(ts, main)); failure != "" {
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// astPrelude imports _ast and defines:
//   - dump(tree), the lines of a pre-order walk of tree: for each node its
//     class and its attributes, then ".field" and the field's value for
//     each field; "[n" and the items for a list; repr for anything else;
//   - code_key(co), a tuple of what compiling decides about the code
//     object co and its constants (all but the instructions, which
//     orochi's code objects do not show), and first_diff(a, b), where two
//     such tuples differ;
//   - show(label, f), which prints label and repr(f()), or the type and
//     message of the exception f raises;
//   - warnings(f), which runs f with sys.stderr captured and prints what
//     was written to it (the warnings).
const astPrelude = `import _ast, sys
from _ast import *

MARK = object()
MISSING = '<missing>'

def dump(tree):
    out = []
    stack = [tree]
    while stack:
        x = stack.pop()
        if type(x) is tuple and len(x) == 2 and x[0] is MARK:
            out.append(x[1])
        elif isinstance(x, AST):
            cls = type(x)
            out.append(cls.__name__ + ''.join(' %s=%r' % (a, getattr(x, a, MISSING)) for a in cls._attributes))
            for f in reversed(cls._fields):
                stack.append(getattr(x, f, MISSING))
                stack.append((MARK, '.' + f))
        elif type(x) is list:
            out.append('[%d' % len(x))
            stack.extend(reversed(x))
        else:
            out.append(repr(x))
    return '\n'.join(out)

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '=', repr(r))

CodeType = type(compile('', '', 'exec'))

def const_key(c):
    if type(c) is CodeType:
        return code_key(c)
    if type(c) is tuple:
        return ('tuple', tuple([const_key(x) for x in c]))
    if type(c) is frozenset:
        # The iteration order of a frozenset constant is not part of what
        # compiling decides: it depends on which of its elements interning
        # replaced, which depends on what the process interned before.
        # CPython drops interned strings when the last reference to them
        # dies; orochi's interned strings do not die, as Go has no
        # reference counting, so its order can differ from CPython's here.
        return ('frozenset', tuple(sorted([const_key(x) for x in c], key=repr)))
    return (type(c).__name__, repr(c))

def code_key(co):
    return ('code', co.co_name, co.co_qualname, co.co_firstlineno, co.co_flags,
            co.co_argcount, co.co_posonlyargcount, co.co_kwonlyargcount,
            co.co_nlocals, co.co_stacksize, co.co_names, co.co_varnames,
            co.co_cellvars, co.co_freevars, tuple(co.co_positions()),
            tuple([const_key(c) for c in co.co_consts]))

def first_diff(a, b, path='code'):
    if type(a) is tuple and type(b) is tuple:
        for i in range(min(len(a), len(b))):
            if a[i] != b[i]:
                return first_diff(a[i], b[i], path + '[%d]' % i)
        if len(a) != len(b):
            return '%s: lengths %d and %d' % (path, len(a), len(b))
    return '%s: %r != %r' % (path, a, b)

class Capture:
    def __init__(self):
        self.parts = []
    def write(self, s):
        self.parts.append(s)
        return len(s)
    def flush(self):
        pass

def warnings(label, f):
    saved = sys.stderr
    sys.stderr = cap = Capture()
    try:
        r = f()
    except Exception as e:
        r = type(e).__name__ + ': ' + str(e)
    finally:
        sys.stderr = saved
    print(label, '=', r if isinstance(r, str) else repr(r))
    for line in ''.join(cap.parts).splitlines():
        print('   ', line)
`

// TestASTModuleSmoke checks that _ast exists and parses a small module.
func TestASTModuleSmoke(t *testing.T) {
	checkASTProgram(t, astPrelude+`
t = compile('x = 1 + 2\nprint(x)\n', '<s>', 'exec', PyCF_ONLY_AST)
print(dump(t))
print(type(t).__module__, type(t).__name__, type(t).__mro__)
print(repr(t))
`)
}

// astCorpusFiles returns the .py files of CPython's Lib as the compiler's
// corpus test walks them (internal/compiler/libcorpus_test.go): every file
// whose name does not start with "bad"; the first 100 with -short.
func astCorpusFiles(t *testing.T) []string {
	t.Helper()
	root := testLibDir()

	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython source not present")
	}
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".py") && !strings.HasPrefix(filepath.Base(path), "bad") {
			files = append(files, path)
		}
		return nil
	})
	if testing.Short() {
		files = files[:min(len(files), 100)]
	}
	return files
}

// astCorpusSetup gives a corpus program the files of PATHS as SOURCES, a
// list of (path, bytes), which the program reads itself with open() where
// orochi has open() (see astStartupOpen).
func astCorpusSetup(files []string) func(ts *ThreadState, main Value) string {
	return func(ts *ThreadState, main Value) string {
		list := PyList_New(len(files))
		for i, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				return err.Error()
			}
			PyList_SET_ITEM(list, i, tupleFromSlice([]Value{PyUnicode_FromString(f), PyBytes_FromStringAndSize(string(b))}).value())
		}
		if PyDict_SetItemString(ts, main, "SOURCES", list.value()) < 0 {
			return "SOURCES: " + formatExceptionForPanic(ts)
		}
		return ""
	}
}

// astCorpusProgram returns a program that runs body for each file of
// files, with p, its path, and src, its bytes, after printing "=== p".
// The warnings that body causes are dropped.
func astCorpusProgram(files []string, body string) string {
	var b strings.Builder
	b.WriteString(astPrelude)
	b.WriteString("PATHS = [\n")
	for _, f := range files {
		b.WriteString("    " + strconv.Quote(f) + ",\n")
	}
	b.WriteString(`]
try:
    SOURCES
except NameError:
    SOURCES = []
    for p in PATHS:
        with open(p, 'rb') as f:
            SOURCES.append((p, f.read()))

def each(p, src):
`)
	for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		b.WriteString("    " + line + "\n")
	}
	b.WriteString(`
for p, src in SOURCES:
    print('=== ' + p)
    saved = sys.stderr
    sys.stderr = Capture()
    try:
        each(p, src)
    finally:
        sys.stderr = saved
`)
	return b.String()
}

// astCorpusBlocks splits the output of a corpus program into the output
// of each file.
func astCorpusBlocks(out string) map[string]string {
	blocks := map[string]string{}
	var name string
	var cur strings.Builder
	flush := func() {
		if name != "" {
			blocks[name] = cur.String()
		}
		cur.Reset()
	}
	for _, line := range strings.SplitAfter(out, "\n") {
		if strings.HasPrefix(line, "=== ") {
			flush()
			name = strings.TrimSuffix(line[4:], "\n")
			continue
		}
		cur.WriteString(line)
	}
	flush()
	return blocks
}

// runASTCorpus runs body (see astCorpusProgram) on the corpus in batches,
// one interpreter per batch, and calls check with each file's output from
// orochi and from CPython. It returns the number of files.
func runASTCorpus(t *testing.T, body string, check func(file, got, want string)) int {
	t.Helper()
	files := astCorpusFiles(t)
	const batch = 40
	for i := 0; i < len(files); i += batch {
		chunk := files[i:min(i+batch, len(files))]
		src := astCorpusProgram(chunk, body)
		wantOut, wantErr, _ := runCPythonFull(t, src)
		if wantErr != "" {
			t.Fatalf("CPython: %s", wantErr)
		}
		var gotOut, gotErr string
		if astStartupImports() && astStartupOpen() {
			gotOut, gotErr, _ = runOrochi(src)
		} else {
			gotOut, gotErr = runASTProgramSetup(t, src, astCorpusSetup(chunk))
		}
		if gotErr != "" {
			t.Errorf("orochi, files %d to %d: %s", i, i+len(chunk), gotErr)
		}
		got, want := astCorpusBlocks(gotOut), astCorpusBlocks(wantOut)
		// Behavior that changed intentionally in 3.15 matches the reference
		// instead of the oracle while the tree is ported.
		var ref map[string]string
		if refOut, refErr, _, ok := tryCPython315Full(t, src); ok && refErr == "" {
			ref = astCorpusBlocks(refOut)
		}
		for _, f := range chunk {
			w := want[f]
			if got[f] != w && ref != nil && got[f] == ref[f] {
				w = got[f]
			}
			check(f, got[f], w)
		}
	}
	return len(files)
}

// TestASTLibCorpusDump checks that compile(src, path, 'exec',
// PyCF_ONLY_AST) makes CPython's tree (every node with its fields and
// attributes) for each file of CPython's Lib.
func TestASTLibCorpusDump(t *testing.T) {
	same, differ := 0, 0
	var undecoded []string
	n := runASTCorpus(t, `
try:
    t = compile(src, p, 'exec', PyCF_ONLY_AST)
except Exception as e:
    print('raised', type(e).__name__, e)
else:
    print(dump(t))
`, func(file, got, want string) {
		if got == want {
			same++
			return
		}
		if astUndecoded(got, want) {
			undecoded = append(undecoded, file+": "+strings.TrimSpace(got))
			return
		}
		differ++
		if differ <= 10 {
			t.Errorf("%s: the dump differs:\n%s", file, lineDiff(got, want))
		}
	})
	t.Logf("Lib corpus: %d files, %d trees the same as CPython's, %d different, %d not decoded by orochi", n, same, differ, len(undecoded))
	for _, u := range undecoded {
		t.Logf("not decoded (a codec orochi does not have; not the _ast module's): %s", u)
	}
}

// astUndecoded reports whether got, the output of a corpus program for a
// file, says that orochi's tokenizer does not know the file's encoding,
// where CPython's output, want, does not.
func astUndecoded(got, want string) bool {
	return strings.HasPrefix(got, "raised SyntaxError unknown encoding: ") && !strings.HasPrefix(want, "raised ")
}

// TestASTLibCorpusCompile checks that compiling the tree that
// compile(src, path, 'exec', PyCF_ONLY_AST) returns makes the code object
// that compiling src makes, for each file of CPython's Lib: the program
// compares the two (their names, flags, counts, variables, positions and
// constants, all the way down) and prints "same", as it does in CPython.
func TestASTLibCorpusCompile(t *testing.T) {
	same, raised, differ := 0, 0, 0
	var undecoded []string
	var compilerGaps []string
	n := runASTCorpus(t, `
try:
    t = compile(src, p, 'exec', PyCF_ONLY_AST)
except Exception as e:
    print('raised', type(e).__name__, e)
    return
try:
    a = code_key(compile(src, p, 'exec'))
except Exception as e:
    a = 'raised %s: %s' % (type(e).__name__, e)
try:
    b = code_key(compile(t, p, 'exec'))
except Exception as e:
    b = 'raised %s: %s' % (type(e).__name__, e)
if a == b:
    print('same' if type(a) is tuple else 'both ' + a)
else:
    print('differ', first_diff(a, b))
`, func(file, got, want string) {
		switch {
		case got == want:
			same++
		case astUndecoded(got, want):
			undecoded = append(undecoded, file)
		case strings.HasPrefix(got, "both raised ") && want == "same\n":
			// Compiling the source raises what compiling its tree
			// raises: internal/compiler does not compile the file.
			raised++
			if len(compilerGaps) < 10 {
				compilerGaps = append(compilerGaps, file+": "+strings.TrimSpace(got))
			}
		default:
			differ++
			if differ <= 10 {
				t.Errorf("%s: compiling the tree differs from compiling the source:\n%s", file, lineDiff(got, want))
			}
		}
	})
	t.Logf("Lib corpus: %d files; compiling the tree is compiling the source for %d (as in CPython), %d different, %d where both raise what CPython does not (the compiler's), %d not decoded by orochi", n, same, differ, raised, len(undecoded))
	for _, g := range compilerGaps {
		t.Logf("compiler: %s", g)
	}
}

// TestASTModuleClasses checks the names of _ast, its constants, and each
// node class: its bases, module, _fields, _attributes, __match_args__,
// docstring, _field_types and the defaults that make_type and
// emit_defaults give it.
func TestASTModuleClasses(t *testing.T) {
	checkASTProgram(t, astPrelude+`
names = sorted(n for n in vars(_ast) if not n.startswith('__'))
print(names)
print(PyCF_ONLY_AST, PyCF_TYPE_COMMENTS, PyCF_ALLOW_TOP_LEVEL_AWAIT, PyCF_OPTIMIZED_AST)
print(AST.__name__, AST.__qualname__, AST.__module__, AST.__doc__, AST.__base__)
print(AST._fields, AST._attributes, AST.__match_args__)
print(AST.__dictoffset__, AST.__basicsize__, AST.__weakrefoffset__)
# orochi: ast.AST is a static type (see python_ast.go): its flags lack
# Py_TPFLAGS_HEAPTYPE and have Py_TPFLAGS_IMMUTABLETYPE and
# _Py_TPFLAGS_STATIC_BUILTIN, its __module__ is not in its __dict__, and
# neither are the wrappers of the slots it inherits from object
# (add_operators leaves them out for a static type).
static = {'__module__', '__getattribute__', '__setattr__', '__delattr__'}
print(sorted(k for k in AST.__dict__ if k not in static))
print(AST.__flags__ & ~(1 << 12 | 1 << 9 | 1 << 8 | 1 << 1))
print(AST.__replace__.__doc__)
print(AST.__reduce__.__doc__, AST.__init__.__doc__)
for name in names:
    c = getattr(_ast, name)
    if not isinstance(c, type) or c is AST:
        continue
    print(name, c.__module__, c.__qualname__, [b.__name__ for b in c.__mro__])
    print('  fields', c._fields, c._attributes, c.__match_args__)
    print('  doc', repr(c.__doc__))
    print('  dict', sorted(k for k in c.__dict__ if k != '__annotations_cache__'))
    print('  defaults', sorted(k for k, v in c.__dict__.items() if v is None and k != '__doc__'))
    if '_field_types' in c.__dict__:
        print('  types', [(k, repr(v)) for k, v in c._field_types.items()])
    print('  flags', c.__flags__ & ~(1 << 12), c.__dictoffset__, c.__weakrefoffset__, c.__basicsize__)
`)
}

// TestASTConstructors checks AST.__init__: fields by position and by
// keyword, attributes, and the errors and DeprecationWarnings of 3.13 for
// too many, repeated, unknown and missing arguments, with the defaults of
// the missing fields.
func TestASTConstructors(t *testing.T) {
	checkASTProgram(t, astPrelude+`
def d(f):
    return lambda: dump(f())
warnings('Name()', d(lambda: Name()))
warnings('Name(x)', d(lambda: Name('x')))
warnings('Name(x, Store())', d(lambda: Name('x', Store())))
warnings('Name(id=x, ctx=Del())', d(lambda: Name(id='x', ctx=Del())))
warnings('Name(1, 2, 3)', lambda: Name(1, 2, 3))
warnings('Pass(1)', lambda: Pass(1))
warnings('arg(1, 2, 3, 4)', lambda: arg(1, 2, 3, 4))
warnings('Name(x, id=y)', lambda: Name('x', id='y'))
warnings('Name(x, foo=1)', d(lambda: Name('x', foo=1)))
warnings('Name(x, lineno=3, end_col_offset=9)', d(lambda: Name('x', lineno=3, end_col_offset=9)))
warnings('Name(x).lineno', lambda: Name('x').lineno)
warnings('FunctionDef()', d(lambda: FunctionDef()))
warnings('FunctionDef(f, arguments())', d(lambda: FunctionDef('f', arguments())))
warnings('ClassDef(C)', d(lambda: ClassDef('C')))
warnings('arguments()', d(lambda: arguments()))
warnings('Constant()', d(lambda: Constant()))
warnings('Constant(1, u)', d(lambda: Constant(1, 'u')))
warnings('MatchSingleton()', d(lambda: MatchSingleton()))
warnings('Compare()', d(lambda: Compare()))
warnings('ImportFrom()', d(lambda: ImportFrom()))
warnings('alias()', d(lambda: alias()))
warnings('comprehension()', d(lambda: comprehension()))
warnings('TypeIgnore()', d(lambda: TypeIgnore()))
warnings('Attribute(Name(x))', d(lambda: Attribute(Name('x'))))
warnings('Load()', d(lambda: Load()))
warnings('Load(1)', lambda: Load(1))
warnings('AST()', d(lambda: AST()))
warnings('AST(1)', lambda: AST(1))
warnings('AST(x=1)', lambda: vars(AST(x=1)))
warnings('expr()', d(lambda: expr()))
warnings('expr(lineno=1)', lambda: vars(expr(lineno=1)))
warnings('stmt(x=1)', lambda: vars(stmt(x=1)))
warnings('mod()', lambda: vars(mod()))

class Custom(AST):
    _fields = ('a', 'b')
warnings('Custom()', lambda: vars(Custom()))
warnings('Custom(1)', lambda: vars(Custom(1)))
warnings('Custom(1, b=2, c=3)', lambda: vars(Custom(1, b=2, c=3)))
warnings('Custom(1, 2, 3)', lambda: Custom(1, 2, 3))

class Typed(AST):
    _fields = ('a', 'b', 'c', 'd')
    _field_types = {'a': int, 'b': list[int], 'c': int | None}
warnings('Typed()', lambda: vars(Typed()))

class NoFields(AST):
    _fields = 5
warnings('NoFields()', lambda: NoFields())

class Broken(AST):
    @property
    def _fields(self):
        raise KeyError('nope')
warnings('Broken()', lambda: vars(Broken()))

class MyName(Name):
    pass
warnings('MyName()', d(lambda: MyName()))
warnings('MyName(x, Store(), lineno=2)', d(lambda: MyName('x', Store(), lineno=2)))
print(type(MyName('x')).__module__, MyName.__mro__[1:3], MyName._fields, MyName.__match_args__)

class MyExpr(expr):
    _fields = ('value',)
warnings('MyExpr(Constant(1))', d(lambda: MyExpr(Constant(1))))
print(type(Name('x')).__module__, type(Name('x')).__name__)
`)
}

// TestASTNodeMethods checks repr (with its depth limit, the elision of
// long lists and recursion), __reduce__, __replace__, __dict__ and the
// singletons of the simple sums.
func TestASTNodeMethods(t *testing.T) {
	checkASTProgram(t, astPrelude+`
tree = compile('def f(a, b=1, *c, d, **e):\n    return g(a, [1, 2, 3, 4], (x, y), {k: v}, -a.b[c])\n', '<s>', 'exec', PyCF_ONLY_AST)
print(repr(tree))
print(repr(tree.body[0]))
print(repr(tree.body[0].body[0].value))
print(repr(tree.body[0].args))
print(repr(compile('x', '<s>', 'eval', PyCF_ONLY_AST)))
print(repr(compile('[1, 2]', '<s>', 'eval', PyCF_ONLY_AST).body))
print(repr(compile('(1,)', '<s>', 'eval', PyCF_ONLY_AST).body))
print(repr(compile('[]', '<s>', 'eval', PyCF_ONLY_AST).body))
print(repr(List(elts=(Constant(1), Constant(2), Constant(3)))))
print(repr(Load()), repr(AST()), repr(Constant(value='s', kind=None)))
print(repr(Constant(value=[1, 2, 3, 4])))
r = List(elts=[], ctx=Load())
r.elts.append(r)
r.elts.append(Constant(1))
r.elts.append(r)
print(repr(r))
n = Name('x')
n.ctx = n
print(repr(n))
show('repr(Name())', lambda: repr(Name.__new__(Name)))
class Custom(AST):
    _fields = ('a',)
show('repr(Custom())', lambda: repr(Custom()))
show('repr(Custom(1))', lambda: repr(Custom(1)))
class NoFields(AST):
    _fields = None
show('repr(NoFields())', lambda: repr(NoFields.__new__(NoFields)))

n = Name('x', Store(), lineno=1, col_offset=2)
print(repr(n.__reduce__()[:2]), sorted(n.__reduce__()[2]))
print(AST().__reduce__(), Load().__reduce__()[:2], Load().__reduce__()[2])
m = Name.__new__(Name)
print(m.__reduce__())
c = Constant(value=1)
print(c.__reduce__())
del c.value
print(c.__reduce__())
cls, args, state = n.__reduce__()
copy = cls(*args)
copy.__dict__.update(state)
print(dump(copy))

warnings('replace', lambda: dump(n.__replace__(id='y')))
warnings('replace ctx lineno', lambda: dump(n.__replace__(ctx=Load(), lineno=7)))
warnings('replace bad', lambda: n.__replace__(foo=1))
warnings('replace positional', lambda: n.__replace__(1))
del n.id
warnings('replace missing', lambda: n.__replace__())
warnings('replace given', lambda: dump(n.__replace__(id='z')))
f = FunctionDef.__new__(FunctionDef)
warnings('replace FunctionDef', lambda: f.__replace__())
warnings('replace FunctionDef 2', lambda: dump(f.__replace__(name='f', args=arguments(), body=[], decorator_list=[], type_params=[])))
warnings('replace AST', lambda: dump(AST().__replace__()))
warnings('replace Load', lambda: dump(Load().__replace__()))
warnings('replace Constant', lambda: dump(Constant(1).__replace__(value=2, kind='u')))

n = Name('x')
print(sorted(vars(n).items(), key=lambda kv: kv[0]) == sorted(n.__dict__.items(), key=lambda kv: kv[0]), sorted(vars(n)))
n.__dict__ = {'id': 'q', 'extra': 1}
print(dump(n), n.extra)
show('del __dict__', lambda: delattr(n, '__dict__'))
show('__dict__ = 1', lambda: setattr(n, '__dict__', 1))
print(vars(AST()), vars(Load()))
a = AST()
a.x = 1
print(vars(a))

print(Load() is Load(), type(Load()) is Load)
t1 = compile('a = b', '<s>', 'exec', PyCF_ONLY_AST)
t2 = compile('del c; d', '<s>', 'exec', PyCF_ONLY_AST)
print(t1.body[0].targets[0].ctx is compile('e = 1', '<s>', 'exec', PyCF_ONLY_AST).body[0].targets[0].ctx)
print(t1.body[0].value.ctx is t2.body[1].value.ctx, type(t1.body[0].value.ctx), type(t2.body[0].targets[0].ctx))
ops = compile('a + b - c * d < e <= f', '<s>', 'eval', PyCF_ONLY_AST).body
print(ops.ops, type(ops.ops[0]), ops.ops[0] is compile('g < h', '<s>', 'eval', PyCF_ONLY_AST).body.ops[0])
print(ops.left.op is compile('i * j - k', '<s>', 'eval', PyCF_ONLY_AST).body.op)
`)
}

// astTreePrelude adds to astPrelude fix(tree), which gives the nodes of
// tree that have no location line 1, columns 0 to 1 (as
// ast.fix_missing_locations does), Mod(*stmts), a fixed Module, and
// c(label, tree, mode), which prints what compiling tree gives: ok, or the
// type and message of the exception.
const astTreePrelude = astPrelude + `
def fix(node):
    if isinstance(node, AST):
        if 'lineno' in node._attributes:
            if not hasattr(node, 'lineno'):
                node.lineno = 1
            if getattr(node, 'end_lineno', None) is None:
                node.end_lineno = node.lineno
            if not hasattr(node, 'col_offset'):
                node.col_offset = 0
            if getattr(node, 'end_col_offset', None) is None:
                node.end_col_offset = node.col_offset + 1
        for f in node._fields:
            fix(getattr(node, f, None))
    elif isinstance(node, list):
        for x in node:
            fix(x)
    return node

def Mod(*stmts):
    return fix(Module(body=list(stmts), type_ignores=[]))

def c(label, tree, mode='exec', flags=0):
    try:
        compile(tree, '<t>', mode, flags)
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, 'ok')

def suffix(e):
    s = str(e)
    for w in (' while ', ' during '):
        if w in s:
            return s[s.index(w):]
    return s

x = lambda: Name('x', Load())
st = lambda: Name('x', Store())
one = lambda: Constant(1)
`

// TestASTObj2ModErrors checks the errors of turning AST objects into a
// tree (obj2ast_*, the checks of the node constructors and
// PyAst_CheckMode).
func TestASTObj2ModErrors(t *testing.T) {
	checkASTProgram(t, astTreePrelude+`
c('Module(body=[Expr()]) no location', Module(body=[Expr(value=one())], type_ignores=[]))
e = Expr.__new__(Expr)
c('Expr without value', Mod(e))
c('Module(body=1)', Mod(1) if False else fix(Module(body=1, type_ignores=[])))
c('Module(body=(Pass(),))', fix(Module(body=(Pass(),), type_ignores=[])))
c('Module(body=[Load()])', fix(Module(body=[Load()], type_ignores=[])))
c('Expr(Load())', Mod(Expr(value=Load())))
c('BinOp(op=Load())', Mod(Expr(BinOp(one(), Load(), one()))))
c('Compare(ops=[Load()])', Mod(Expr(Compare(one(), [Load()], [one()]))))
c('Name(id=1)', Mod(Expr(Name(1, Load()))))
c('Name(id=None)', Mod(Expr(Name(None, Load()))))
class S(str):
    pass
c('Name(id=S(x))', Mod(Expr(Name(S('x'), Load()))))
c('Constant(kind=1)', Mod(Expr(Constant(1, 1))))
c('Constant(kind=bytes)', Mod(Expr(Constant(1, b'u'))))
c('Pass(lineno=x)', Mod(Pass(lineno='x')))
c('Pass(lineno=2**40)', Mod(Pass(lineno=2**40)))
c('Pass(lineno=-2**40)', Mod(Pass(lineno=-2**40)))
c('Pass(lineno=True)', Mod(Pass(lineno=True)))
c('Pass(lineno=1.0)', Mod(Pass(lineno=1.0)))
c('Pass(col_offset=None)', Module(body=[Pass(lineno=1, col_offset=None, end_lineno=1, end_col_offset=1)], type_ignores=[]))
c('Pass(end_lineno=None)', Mod(Pass(lineno=1, col_offset=0, end_lineno=None, end_col_offset=None)))
c('Expr(value=None)', Mod(Expr(value=None)))
c('FunctionDef(name=None)', Mod(FunctionDef(None, arguments(), [Pass()], [], None, None, [])))
c('FunctionDef(args=None)', Mod(FunctionDef('f', None, [Pass()], [], None, None, [])))
c('arg without arg', Mod(FunctionDef('f', arguments(args=[arg.__new__(arg)]), [Pass()], [], None, None, [])))
c('alias(name=None)', Mod(Import([alias(None)])))
c('comprehension without is_async', Mod(Expr(ListComp(x(), [comprehension(st(), x(), [])]))))
c('TypeIgnore(tag=None)', fix(Module(body=[], type_ignores=[TypeIgnore(1, None)])))
c('TypeIgnore without lineno', fix(Module(body=[], type_ignores=[TypeIgnore.__new__(TypeIgnore)])))
fv = FormattedValue.__new__(FormattedValue)
fv.value = x()
c('FormattedValue without conversion', Mod(Expr(JoinedStr([fv]))))
a = Attribute.__new__(Attribute)
a.value = x()
a.attr = 'y'
c('Attribute without ctx', Mod(Expr(a)))
c('Attribute(ctx=None)', Mod(Expr(Attribute(x(), 'y', None))))
c('Attribute(attr=None)', Mod(Expr(Attribute(x(), None, Load()))))
c('keyword(arg=None)', Mod(Expr(Call(x(), [], [keyword(None, x())]))))
c('ImportFrom(module=None)', Mod(ImportFrom(None, [alias('y')], 1)))
c('ImportFrom(level=None)', Mod(ImportFrom('m', [alias('y')], None)))
c('Expression in exec', fix(Expression(one())), 'exec')
c('Module in eval', Mod(), 'eval')
c('Module in single', Mod(), 'single')
c('Name in exec', fix(x()), 'exec')
c('AST in exec', AST(), 'exec')
c('expr in eval', fix(expr()), 'eval')
c('5', 5)
c('Interactive in single', fix(Interactive([Expr(one())])), 'single')
c('Expression in eval', fix(Expression(one())), 'eval')

class MyName(Name):
    pass
c('MyName', Mod(Expr(MyName('x', Load()))))
class L(list):
    pass
c('list subclass', fix(Module(body=L([Pass()]), type_ignores=[])))

lst = []
class Evil(Pass):
    @property
    def lineno(self):
        lst.append(Pass())
        return 1
evil = Evil(col_offset=0)
lst.append(evil)
c('changed size', Module(body=lst, type_ignores=[]))
print(len(lst))
calls = []
class Evil2(expr):
    _fields = ()
    @property
    def lineno(self):
        calls.append(1)
        return 1
c('not an expr kind', Module(body=[Expr(Evil2(col_offset=0), lineno=1, col_offset=0)], type_ignores=[]))
print(len(calls))

class Raises(Pass):
    @property
    def lineno(self):
        raise ZeroDivisionError('boom')
c('attribute raises', Module(body=[Raises()], type_ignores=[]))

# Deep trees: where CPython runs out of stack depends on the size of the
# C stack (see TestASTRecursion for orochi's limits).
e = Constant(1, lineno=1, col_offset=0)
for i in range(100):
    e = UnaryOp(USub(), e, lineno=1, col_offset=0)
print(eval(compile(Expression(e), '<t>', 'eval')))
s = [Expr(Constant(2, lineno=1, col_offset=0), lineno=1, col_offset=0)]
for i in range(100):
    s = [If(Constant(1, lineno=1, col_offset=0), s, [], lineno=1, col_offset=0)]
exec(compile(Module(s, []), '<t>', 'exec'))
t = ()
for i in range(100):
    t = (t,)
print(eval(compile(Expression(Constant(t, lineno=1, col_offset=0)), '<t>', 'eval')) == t)
`)
}

// TestASTRecursion checks the RecursionErrors of trees too deep to convert
// or to validate. orochi counts the recursing calls (ceval.go), where
// CPython 3.14 checks the C stack, whose size decides how deep a tree must
// be: so this test is orochi's own, with the suffixes that CPython's
// messages have (" while traversing 'expr' node" from obj2ast_expr,
// " during compilation" from the validator).
func TestASTRecursion(t *testing.T) {
	if !astStartupImports() {
		t.Skip("import _ast does not work yet")
	}
	out, errOut, status := runOrochi(`import _ast
from _ast import *
e = Constant(1, lineno=1, col_offset=0)
for i in range(20000):
    e = UnaryOp(USub(), e, lineno=1, col_offset=0)
for flags in (0, PyCF_ONLY_AST):
    try:
        compile(Expression(e), '<t>', 'eval', flags)
    except RecursionError as err:
        print('expr', flags, err)
t = ()
for i in range(20000):
    t = (t,)
for flags in (0, PyCF_ONLY_AST):
    try:
        compile(Expression(Constant(t, lineno=1, col_offset=0)), '<t>', 'eval', flags)
    except RecursionError as err:
        print('tuple', flags, err)
# The deepest call is the attribute of the test of an If, an expr.
s = [Pass(lineno=1, col_offset=0)]
for i in range(20000):
    s = [If(Constant(1, lineno=1, col_offset=0), s, [], lineno=1, col_offset=0)]
try:
    compile(Module(s, []), '<t>', 'exec')
except RecursionError as err:
    print('stmt', err)
e = Constant(1, lineno=1, col_offset=0)
for i in range(100):
    e = UnaryOp(USub(), e, lineno=1, col_offset=0)
print(eval(compile(Expression(e), '<t>', 'eval')))
`)
	want := "expr 0 maximum recursion depth exceeded while traversing 'expr' node\n" +
		"expr 1024 maximum recursion depth exceeded while traversing 'expr' node\n" +
		"tuple 0 maximum recursion depth exceeded during compilation\n" +
		"tuple 1024 maximum recursion depth exceeded during compilation\n" +
		"stmt maximum recursion depth exceeded while traversing 'expr' node\n" +
		"1\n"
	if out != want || errOut != "" || status != 0 {
		t.Errorf("got status %d, stdout:\n%s\nstderr:\n%s\nwant stdout:\n%s", status, out, errOut, want)
	}
}

// TestASTValidate checks every error of _PyAST_Validate (Python/ast.c),
// and trees it accepts, compiling them with and without PyCF_ONLY_AST.
func TestASTValidate(t *testing.T) {
	checkASTProgram(t, astTreePrelude+`
def v(label, tree, mode='exec'):
    c(label, tree, mode)
    c(label + ' (only AST)', tree, mode, PyCF_ONLY_AST)

# Trees that the validator accepts but whose compilation is
# internal/compiler's business, where it differs from CPython's (t-strings
# of names not assigned before, the checks of patterns that CPython's
# compiler makes, except* without a type): only validated.
def vo(label, tree, mode='exec'):
    c(label + ' (only AST)', tree, mode, PyCF_ONLY_AST)

args = lambda **kw: arguments(**kw)
fd = lambda **kw: FunctionDef(**{'name': 'f', 'args': args(), 'body': [Pass()], 'decorator_list': [], 'returns': None, 'type_params': [], **kw})

# Positions.
v('line range', Mod(Pass(lineno=2, end_lineno=1)))
v('column range', Mod(Pass(lineno=-2, end_lineno=-1)))
v('negative column', Mod(Pass(lineno=1, end_lineno=1, col_offset=-1, end_col_offset=0)))
v('negative everything', Mod(Pass(lineno=-1, end_lineno=-1, col_offset=-1, end_col_offset=-1)))
v('column order', Mod(Pass(lineno=1, end_lineno=1, col_offset=5, end_col_offset=2)))
v('column order, two lines', Mod(Pass(lineno=1, end_lineno=2, col_offset=5, end_col_offset=2)))
v('expr positions', Mod(Expr(Constant(1, lineno=3, end_lineno=2))))
v('arg positions', Mod(fd(args=args(args=[arg('a', lineno=3, end_lineno=1)]))))
v('handler positions', Mod(Try([Pass()], [ExceptHandler(None, None, [Pass()], lineno=3, end_lineno=2)], [], [])))
vo('TryStar handler positions', Mod(TryStar([Pass()], [ExceptHandler(x(), None, [Pass()], lineno=3, end_lineno=2)], [], [])))
v('pattern positions', Mod(Match(x(), [match_case(MatchAs(lineno=2, end_lineno=1), None, [Pass()])])))
v('type param positions', Mod(fd(type_params=[TypeVar('T', lineno=4, end_lineno=3)])))

# Names and contexts.
for n in ('None', 'True', 'False', 'none', '__debug__'):
    v('Name ' + n, Mod(Expr(Name(n, Load()))))
v('Store in Load', Mod(Expr(Name('x', Store()))))
v('Load in Store', Mod(Assign([Name('x', Load())], one())))
v('Del in Store', Mod(Assign([Name('x', Del())], one())))
v('Constant in Store', Mod(Assign([one()], one())))
v('Call in Del', Mod(Delete([Call(x(), [], [])])))
v('Starred Load in Store', Mod(Assign([Starred(x(), Store())], one())))
v('Starred Store in Store', Mod(Assign([Tuple([Starred(st(), Store())], Store())], one())))
v('Starred value Load', Mod(Assign([Tuple([Starred(x(), Store())], Store())], one())))
v('List elt Load', Mod(Assign([List([x()], Store())], one())))
v('Attribute Load in Del', Mod(Delete([Attribute(x(), 'y', Load())])))
v('Subscript Store', Mod(Assign([Subscript(x(), one(), Store())], one())))
v('AugAssign Load target', Mod(AugAssign(x(), Add(), one())))
v('For Load target', Mod(For(x(), x(), [Pass()], [])))
v('comprehension Load target', Mod(Expr(ListComp(x(), [comprehension(x(), x(), [], 0)]))))
v('with Load target', Mod(With([withitem(x(), x())], [Pass()])))
v('NamedExpr target', Mod(Expr(NamedExpr(Attribute(x(), 'y', Store()), one()))))
v('NamedExpr Load', Mod(Expr(NamedExpr(x(), one()))))
v('MatchAs name None', Mod(Match(x(), [match_case(MatchAs(None, 'None'), None, [Pass()])])))
v('MatchStar name True', Mod(Match(x(), [match_case(MatchSequence([MatchStar('True')]), None, [Pass()])])))
v('TypeVar name None', Mod(fd(type_params=[TypeVar('None')])))
v('ParamSpec name False', Mod(fd(type_params=[ParamSpec('False')])))
v('TypeVarTuple name True', Mod(fd(type_params=[TypeVarTuple('True')])))
v('MatchClass kwd_attrs None', Mod(Match(x(), [match_case(MatchClass(x(), [], ['None'], [MatchAs()]), None, [Pass()])])))

# Expressions.
v('BoolOp 1 value', Mod(Expr(BoolOp(And(), [one()]))))
v('BoolOp None', Mod(Expr(BoolOp(And(), [one(), None]))))
v('Dict lengths', Mod(Expr(Dict([one()], []))))
v('Dict None key', Mod(Expr(Dict([None], [x()]))))
v('Dict None value', Mod(Expr(Dict([one()], [None]))))
v('Compare no comparators', Mod(Expr(Compare(one(), [], []))))
v('Compare lengths', Mod(Expr(Compare(one(), [Lt(), Lt()], [one()]))))
v('comprehension no generators', Mod(Expr(ListComp(x(), []))))
v('SetComp no generators', Mod(Expr(SetComp(x(), []))))
v('GeneratorExp no generators', Mod(Expr(GeneratorExp(x(), []))))
v('DictComp no generators', Mod(Expr(DictComp(x(), x(), []))))
v('comprehension if None', Mod(Expr(ListComp(x(), [comprehension(st(), x(), [None], 0)]))))
v('Lambda defaults', Mod(Expr(Lambda(args(defaults=[one()]), one()))))
v('kw_defaults length', Mod(Expr(Lambda(args(kwonlyargs=[arg('a')], kw_defaults=[]), one()))))
v('kw_defaults None', Mod(Expr(Lambda(args(kwonlyargs=[arg('a')], kw_defaults=[None]), one()))))
v('defaults None', Mod(Expr(Lambda(args(args=[arg('a')], defaults=[None]), one()))))
v('vararg annotation Store', Mod(fd(args=args(vararg=arg('a', Name('x', Store()))))))
v('kwarg annotation Store', Mod(fd(args=args(kwarg=arg('a', Name('x', Store()))))))
v('posonly annotation Store', Mod(fd(args=args(posonlyargs=[arg('a', Name('x', Store()))]))))
v('kwonly annotation Store', Mod(fd(args=args(kwonlyargs=[arg('a', Name('x', Store()))], kw_defaults=[None]))))
v('Yield Store', Mod(fd(body=[Expr(Yield(Name('x', Store())))])))
v('Yield None', Mod(fd(body=[Expr(Yield(None))])))
v('YieldFrom Store', Mod(fd(body=[Expr(YieldFrom(Name('x', Store())))])))
v('Await Store', Mod(AsyncFunctionDef('f', args(), [Expr(Await(Name('x', Store())))], [], None, None, [])))
v('Call keywords', Mod(Expr(Call(x(), [], [keyword('a', Name('x', Store()))]))))
v('Call args None', Mod(Expr(Call(x(), [None], []))))
v('IfExp orelse Store', Mod(Expr(IfExp(x(), x(), Name('x', Store())))))
v('JoinedStr', Mod(Expr(JoinedStr([FormattedValue(Name('x', Store()), -1, None)]))))
v('FormattedValue spec', Mod(Expr(JoinedStr([FormattedValue(x(), -1, Name('x', Store()))]))))
v('TemplateStr', Mod(Expr(TemplateStr([Interpolation(Name('x', Store()), 'x', -1, None)]))))
v('Interpolation spec', Mod(Expr(TemplateStr([Interpolation(x(), 'x', -1, Name('x', Store()))]))))
vo('Interpolation', Mod(Expr(TemplateStr([Interpolation(x(), 'x', 114, JoinedStr([Constant('>4')]))]))))
v('Slice', Mod(Expr(Subscript(x(), Slice(None, Name('x', Store()), None), Load()))))
v('Slice step', Mod(Expr(Subscript(x(), Slice(one(), one(), Name('x', Store())), Load()))))
v('Set None', Mod(Expr(Set([None]))))
v('Tuple None', Mod(Expr(Tuple([None], Load()))))
v('List None', Mod(Expr(List([None], Load()))))

# Constants.
for value in (None, True, False, 1, 2**100, -1.5, float('nan'), 1j, 'str', b'bytes', ...,
              (1, 'a', (b'', None)), frozenset({1, 2}), frozenset(), (), (1, (2, (3, frozenset({(4,)}))))):
    v('Constant(%r)' % (value,), Mod(Expr(Constant(value))))
class S(str):
    pass
class F(float):
    pass
for value in ([1], {}, {1: 2}, set(), object, len, (1, [2]), frozenset({(1, ())}) | {object}, S('s'), F(1), [(1, 2)], ((), [])):
    v('Constant(%s)' % type(value).__name__, Mod(Expr(Constant(value))))
show('eval constant', lambda: eval(compile(fix(Expression(Constant((1, frozenset({2}), b'x', None, ...)))), '<t>', 'eval')))

# Statements.
v('FunctionDef empty body', Mod(fd(body=[])))
v('AsyncFunctionDef empty body', Mod(AsyncFunctionDef('f', args(), [], [], None, None, [])))
v('ClassDef empty body', Mod(ClassDef('C', [], [], [], [], [])))
v('ClassDef keyword Store', Mod(ClassDef('C', [], [keyword('metaclass', Name('x', Store()))], [Pass()], [], [])))
v('ClassDef decorator None', Mod(ClassDef('C', [], [], [Pass()], [None], [])))
v('FunctionDef returns Store', Mod(fd(returns=Name('x', Store()))))
v('FunctionDef decorator Store', Mod(fd(decorator_list=[Name('x', Store())])))
v('Return Store', Mod(fd(body=[Return(Name('x', Store()))])))
v('Delete empty', Mod(Delete([])))
v('Assign empty', Mod(Assign([], one())))
v('AnnAssign simple Attribute', Mod(AnnAssign(Attribute(x(), 'y', Store()), x(), None, 1)))
v('AnnAssign value Store', Mod(AnnAssign(st(), x(), Name('y', Store()), 1)))
v('AnnAssign annotation Store', Mod(AnnAssign(st(), Name('y', Store()), None, 1)))
v('TypeAlias Attribute', Mod(TypeAlias(Attribute(x(), 'y', Store()), [], one())))
v('TypeAlias Load', Mod(TypeAlias(Name('X', Load()), [], one())))
v('TypeAlias bound Store', Mod(TypeAlias(Name('X', Store()), [TypeVar('T', Name('x', Store()))], one())))
v('For empty body', Mod(For(st(), x(), [], [])))
v('For orelse None', Mod(For(st(), x(), [Pass()], [None])))
v('AsyncFor empty body', Mod(AsyncFunctionDef('f', args(), [AsyncFor(st(), x(), [], [])], [], None, None, [])))
v('While empty body', Mod(While(x(), [], [])))
v('If empty body', Mod(If(x(), [], [])))
v('If orelse None', Mod(If(x(), [Pass()], [None])))
v('With empty items', Mod(With([], [Pass()])))
v('With empty body', Mod(With([withitem(x(), None)], [])))
v('AsyncWith empty items', Mod(AsyncFunctionDef('f', args(), [AsyncWith([], [Pass()])], [], None, None, [])))
v('AsyncWith Load target', Mod(AsyncFunctionDef('f', args(), [AsyncWith([withitem(x(), x())], [Pass()])], [], None, None, [])))
v('Match empty cases', Mod(Match(x(), [])))
v('Match subject Store', Mod(Match(st(), [match_case(MatchAs(), None, [Pass()])])))
v('match_case empty body', Mod(Match(x(), [match_case(MatchAs(), None, [])])))
v('match_case guard Store', Mod(Match(x(), [match_case(MatchAs(), st(), [Pass()])])))
v('Raise cause only', Mod(Raise(None, x())))
v('Raise cause Store', Mod(Raise(x(), st())))
v('Raise', Mod(Raise(None, None)))
v('Try empty body', Mod(Try([], [], [], [Pass()])))
v('Try nothing', Mod(Try([Pass()], [], [], [])))
v('Try orelse only', Mod(Try([Pass()], [], [Pass()], [Pass()])))
v('ExceptHandler empty body', Mod(Try([Pass()], [ExceptHandler(None, None, [])], [], [])))
v('ExceptHandler type Store', Mod(Try([Pass()], [ExceptHandler(st(), None, [Pass()])], [], [])))
v('Try finalbody None', Mod(Try([Pass()], [], [], [None])))
v('TryStar empty body', Mod(TryStar([], [], [], [Pass()])))
v('TryStar nothing', Mod(TryStar([Pass()], [], [], [])))
v('TryStar orelse only', Mod(TryStar([Pass()], [], [Pass()], [Pass()])))
v('TryStar ExceptHandler empty body', Mod(TryStar([Pass()], [ExceptHandler(None, None, [])], [], [])))
v('Assert msg Store', Mod(Assert(x(), st())))
v('Import empty', Mod(Import([])))
v('ImportFrom empty', Mod(ImportFrom('m', [], 0)))
v('ImportFrom level', Mod(ImportFrom('m', [alias('x')], -1)))
v('Global empty', Mod(Global([])))
v('Nonlocal empty', Mod(Nonlocal([])))
v('Module None', fix(Module([None], [])))
v('Interactive None', fix(Interactive([None])), 'single')
v('Interactive empty', fix(Interactive([])), 'single')
v('Expression Store', fix(Expression(st())), 'eval')
v('type params None', Mod(fd(type_params=[TypeVar('T'), None][:1])))

# Patterns.
def m(p, guard=None):
    return Mod(Match(x(), [match_case(p, guard, [Pass()])]))
for value in (one(), Constant(-1.5), Constant(1j), Constant(b'b'), Constant('s'), Constant(True), Constant(None), Constant(...), Constant((1,)), Constant(frozenset())):
    v('MatchValue %r' % (value.value,), m(MatchValue(value)))
v('MatchValue Attribute', m(MatchValue(Attribute(x(), 'y', Load()))))
v('MatchValue Name', m(MatchValue(x())))
v('MatchValue -1', m(MatchValue(UnaryOp(USub(), one()))))
v('MatchValue -1j', m(MatchValue(UnaryOp(USub(), Constant(1j)))))
v('MatchValue +1', m(MatchValue(UnaryOp(UAdd(), one()))))
v('MatchValue -x', m(MatchValue(UnaryOp(USub(), x()))))
v('MatchValue -True', m(MatchValue(UnaryOp(USub(), Constant(True)))))
v('MatchValue 1+2j', m(MatchValue(BinOp(one(), Add(), Constant(2j)))))
v('MatchValue -1-2j', m(MatchValue(BinOp(UnaryOp(USub(), one()), Sub(), Constant(2j)))))
v('MatchValue 1*2j', m(MatchValue(BinOp(one(), Mult(), Constant(2j)))))
v('MatchValue 1j+2j', m(MatchValue(BinOp(Constant(1j), Add(), Constant(2j)))))
v('MatchValue 1+2', m(MatchValue(BinOp(one(), Add(), Constant(2)))))
v('MatchValue x+2j', m(MatchValue(BinOp(x(), Add(), Constant(2j)))))
v('MatchValue 1+-2j', m(MatchValue(BinOp(one(), Add(), UnaryOp(USub(), Constant(2j))))))
vo('MatchValue f-string', m(MatchValue(JoinedStr([Constant('a')]))))
vo('MatchValue t-string', m(MatchValue(TemplateStr([Constant('a')]))))
v('MatchValue Store', m(MatchValue(Name('x', Store()))))
v('MatchValue list', m(MatchValue(Constant([1]))))
for value in (None, True, False, 0, 1.0, 'x', ...):
    v('MatchSingleton %r' % (value,), m(MatchSingleton(value)))
v('MatchSequence star', m(MatchSequence([MatchValue(one()), MatchStar('a')])))
vo('MatchSequence two stars', m(MatchSequence([MatchStar('a'), MatchStar(None)])))
v('MatchSequence nested star', m(MatchSequence([MatchSequence([MatchStar()])])))
v('MatchStar top', m(MatchStar('a')))
v('MatchStar _', m(MatchSequence([MatchStar('_')])))
v('MatchMapping lengths', m(MatchMapping([one()], [], None)))
v('MatchMapping rest _', m(MatchMapping([], [], '_')))
v('MatchMapping rest True', m(MatchMapping([], [], 'True')))
v('MatchMapping None key', m(MatchMapping([Constant(None), Constant(True), Constant(2)], [MatchAs(), MatchAs(), MatchAs()], 'r')))
vo('MatchMapping True and 1', m(MatchMapping([Constant(True), Constant(1)], [MatchAs(), MatchAs()], None)))
v('MatchMapping key Name', m(MatchMapping([x()], [MatchAs()], None)))
v('MatchMapping key Store', m(MatchMapping([Attribute(x(), 'y', Store())], [MatchAs()], None)))
v('MatchMapping star', m(MatchMapping([one()], [MatchStar()], None)))
v('MatchClass lengths', m(MatchClass(x(), [], ['a'], [])))
v('MatchClass cls Store', m(MatchClass(st(), [], [], [])))
v('MatchClass cls Call', m(MatchClass(Call(x(), [], []), [], [], [])))
v('MatchClass cls Attribute of Call', m(MatchClass(Attribute(Call(x(), [], []), 'y', Load()), [], [], [])))
v('MatchClass cls Attribute', m(MatchClass(Attribute(Attribute(x(), 'y', Load()), 'z', Load()), [], [], [])))
v('MatchClass star', m(MatchClass(x(), [MatchStar()], [], [])))
v('MatchClass kwd star', m(MatchClass(x(), [], ['a'], [MatchStar()])))
v('MatchAs _', m(MatchAs(None, '_')))
v('MatchAs pattern without name', m(MatchAs(MatchAs(), None)))
v('MatchAs pattern', m(MatchAs(MatchValue(one()), 'y')))
v('MatchAs bad pattern', m(MatchAs(MatchStar(), 'y')))
v('MatchOr 1', m(MatchOr([MatchAs()])))
v('MatchOr star', m(MatchOr([MatchStar(), MatchAs()])))
v('MatchOr', m(MatchOr([MatchValue(one()), MatchValue(Constant(2))])))
`)
}

// TestASTModes checks compile() with PyCF_ONLY_AST in each mode, with
// type comments, feature versions, future imports and the optimization
// levels that change nothing in the tree without PyCF_OPTIMIZED_AST (level
// 2 removes docstrings: see TestASTOptimize), and that the trees compile
// and run in each mode.
func TestASTModes(t *testing.T) {
	checkASTProgram(t, astTreePrelude+`
def p(label, src, mode='exec', flags=PyCF_ONLY_AST, **kw):
    try:
        t = compile(src, '<s>', mode, flags, **kw)
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
        return None
    print(label, '=', dump(t) if isinstance(t, AST) else type(t).__name__)
    return t

m = p('exec', 'x = [1, 2.5, 3j, "s", b"b", ..., None, True, 10**30]\nprint(x)\n')
exec(compile(m, '<s>', 'exec'))
e = p('eval', '1 + 2 * x', 'eval')
print(eval(compile(e, '<s>', 'eval'), {'x': 5}))
i = p('single', 'y = 7; y * 6', 'single')
exec(compile(i, '<s>', 'single'))
p('single expression', '40 + 2', 'single')
exec(compile(p('single for', 'for i in range(2):\n    i\n', 'single'), '<s>', 'single'))
p('single two statements', 'a = 1\nb = 2\n', 'single')
p('func_type', '(int, str) -> list[int]', 'func_type')
p('func_type no args', '() -> None', 'func_type')
p('func_type star', '(*int, **str) -> None', 'func_type')
p('func_type without ONLY_AST', '() -> None', 'func_type', 0)
p('func_type error', 'x = 1', 'func_type')
p('bad mode', 'x', 'nope')
p('bad mode without ONLY_AST', 'x', 'nope', 0)
p('exec empty', '')
p('bytes source', b'# coding: latin-1\nx = "\xe9"\n')
p('surrogates', 'x = "\\ud800" + "\\udfff"; b"\\xff"')
p('columns', 'z = "\u00e9\u00e9" + f"{a}\u00e9{b!r:>{c}}" + t"\u00e9{d=}"')
p('unicode names', '\u00e9t\u00e9 = \uff21 = 1')

tc = PyCF_ONLY_AST | PyCF_TYPE_COMMENTS
src = """\
import os  # type: ignore
x = []  # type: list[int]
def f(a,  # type: int
      b,  # type: str
      ):
    # type: (...) -> None
    pass
def g(a):  # type: (int) -> None
    for i in a:  # type: int
        pass
    with a as b:  # type: int
        pass
async def h():  # type: () -> None
    async for i in a:  # type: int
        pass
    async with a as b:  # type: int
        pass
y = 1  # type: ignore[assignment]
"""
p('type comments', src, 'exec', tc)
p('without type comments', src)
p('type comment eval', '1  # type: int', 'eval', tc)
m = p('type ignores compile', 'x = 1  # type: ignore\n', 'exec', tc)
exec(compile(m, '<s>', 'exec'))
print(x)

for v in (4, 7, 8, 9, 10, 11, 12, 13, 14, -1, 20):
    p('feature_version %d walrus' % v, '(a := 1)', _feature_version=v)
    p('feature_version %d match' % v, 'match x:\n    case 1: pass\n', _feature_version=v)
    p('feature_version %d type' % v, 'type X = int\ndef f[T](): pass\n', _feature_version=v)
    p('feature_version %d except*' % v, 'try:\n    pass\nexcept* E:\n    pass\n', _feature_version=v)
    p('feature_version %d async' % v, 'async def f():\n    await x\n    async for i in y: pass\n', _feature_version=v)
    p('feature_version %d posonly' % v, 'def f(a, /): pass\n', _feature_version=v)
    p('feature_version %d parenthesized with' % v, 'with (a as b, c as d):\n    pass\n', _feature_version=v)
p('feature_version without ONLY_AST', '(a := 1)', 'exec', 0, _feature_version=7)

p('future braces', 'from __future__ import braces')
p('future nonexistent', '"doc"\nfrom __future__ import nonexistent')
p('future annotations', 'from __future__ import annotations\nx: int')
p('future late', 'x = 1\nfrom __future__ import annotations')
p('top-level await', 'await x')
p('top-level await allowed', 'await x', 'exec', PyCF_ONLY_AST | PyCF_ALLOW_TOP_LEVEL_AWAIT)
p('return outside function', 'return 1')
p('break outside loop', 'break')
p('nonlocal at module level', 'nonlocal x')
p('return in finally', 'def f():\n    try:\n        pass\n    finally:\n        return 1\n')

# The trees of optimization level 2 and of PyCF_OPTIMIZED_AST are
# TestASTOptimize's.
src = '"doc"\nx = 1\nif __debug__:\n    y = "%s" % (x,)\nmatch x:\n    case -1: pass\n'
for o in (-1, 0, 1, 3, -2):
    p('optimize %d' % o, src, optimize=o)
docs = '"mod doc"\ndef f():\n    "f doc"\n    return 1\nclass C:\n    "C doc"\nassert x, "m"\nprint(__debug__)\n'
for o in (-1, 0, 1):
    ns = {'x': 0}
    try:
        exec(compile(compile(docs, '<s>', 'exec', PyCF_ONLY_AST), '<s>', 'exec', optimize=o), ns)
    except AssertionError as e:
        print('optimize %d: AssertionError' % o, e)
    else:
        print('optimize %d:' % o, ns.get('__doc__', 'unset'), ns['f'].__doc__, ns['C'].__doc__)

t = compile('def f(x):\n    return [i * 2 for i in x if i]\nprint(f(range(5)))\nclass C:\n    def m(self):\n        return __class__\nprint(C().m().__name__)\n', '<s>', 'exec', PyCF_ONLY_AST)
exec(compile(t, '<s>', 'exec'))
t2 = compile(t, '<s>', 'exec', PyCF_ONLY_AST)
print(t2 is t, dump(t2) == dump(t))
exec(compile(t2, '<s>', 'exec'))
`)
}

// TestASTOptimize checks the trees that the compiler's preprocessing
// (internal/compiler/preprocess.go, C's _PyAST_Preprocess) changes: with
// PyCF_OPTIMIZED_AST it folds __debug__, %-formats of str constants and
// the numbers of patterns, and at optimization level 2 it removes
// docstrings even from the trees of PyCF_ONLY_AST (C's astfold_body does
// not look at syntax_check_only).
func TestASTOptimize(t *testing.T) {
	if !astStartupImports() {
		t.Skip("the start-up does not import _ast")
	}
	checkASTProgram(t, astTreePrelude+`
def p(label, src, mode='exec', flags=PyCF_ONLY_AST, **kw):
    try:
        t = compile(src, '<s>', mode, flags, **kw)
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
        return None
    print(label, '=', dump(t))
    return t

docs = '"mod doc"\ndef f():\n    "f doc"\n    return 1\nclass C:\n    "C doc"\nasync def g():\n    """g\n    doc"""\n'
for o in (-1, 0, 1, 2):
    p('docstrings optimize %d' % o, docs, optimize=o)
    p('docstrings OPTIMIZED_AST optimize %d' % o, docs, 'exec', PyCF_OPTIMIZED_AST, optimize=o)
p('docstring single', '"doc"', 'single', optimize=2)
p('docstring eval', '"doc"', 'eval', optimize=2)

src = """\
x = __debug__
if not __debug__:
    __debug__
y = '%s|%r|%a|%5s|%-5r|%.3s|%5.2a|%%|%s%%' % (x, x, x, x, x, x, x, (1, 2))
z = 'a%sb' % (x,)
w = '%d %s' % (1, x)
v = '%s' % (*x,)
u = '%s %s' % (x,)
t = '%s' % (x, x)
s = '%(a)s' % {'a': 1}
r = '%1234s' % (x,)
q = b'%s' % (x,)
p = '' % ()
match x:
    case -1 | 1+2j | -1.5-3j | {-1: _, 2-3j: _}:
        pass
    case [-1j, 1.5+0j, -0, -0.0] if __debug__:
        pass
"""
for o in (-1, 0, 1, 2):
    p('OPTIMIZED_AST optimize %d' % o, src, 'exec', PyCF_OPTIMIZED_AST, optimize=o)
    p('ONLY_AST optimize %d' % o, src, 'exec', PyCF_ONLY_AST, optimize=o)
p('OPTIMIZED_AST eval', '__debug__ and "%s" % (a,)', 'eval', PyCF_OPTIMIZED_AST)
p('OPTIMIZED_AST single', '__debug__', 'single', PyCF_OPTIMIZED_AST, optimize=1)

t = fix(Module([Expr(Constant('doc')), Expr(Name('__debug__', Load())),
                Expr(BinOp(Constant('%s'), _ast.Mod(), Tuple([Name('x', Load())], Load())))], []))
c('tree OPTIMIZED_AST', t, 'exec', PyCF_OPTIMIZED_AST)
print(dump(compile(t, '<t>', 'exec', PyCF_OPTIMIZED_AST, optimize=2)))
print(dump(t))

docs = '"mod doc"\ndef f():\n    "f doc"\n    return 1\nclass C:\n    "C doc"\nassert x, "m"\nprint(__debug__)\n'
for o in (-1, 0, 1, 2):
    for flags in (PyCF_ONLY_AST, PyCF_OPTIMIZED_AST):
        ns = {'x': 0}
        try:
            exec(compile(compile(docs, '<s>', 'exec', flags, optimize=o), '<s>', 'exec', optimize=o), ns)
        except AssertionError as e:
            print('optimize %d: AssertionError' % o, e)
        else:
            print('optimize %d:' % o, ns.get('__doc__', 'unset'), ns['f'].__doc__, ns['C'].__doc__)
`)
}

// TestASTOptimizeDocstrings checks what compile() makes of docstrings at
// each optimization level: the code objects' constants and their
// CO_HAS_DOCSTRING flag, and the __doc__ of modules, classes and
// functions. At level 2 the preprocessing (internal/compiler/preprocess.go)
// removes the docstrings, putting a pass in place of a body that is only a
// docstring, and makes a string statement that follows a removed docstring
// an f-string, so that it does not become the docstring.
//
// orochi: the ints of range(256) are left out of the constants, which
// CPython 3.14 loads with LOAD_SMALL_INT and orochi from co_consts; and so
// is the case of a class body whose removed docstring is followed by a
// string, as orochi keeps the constant of an expression statement that
// CPython's flowgraph.c removes with its POP_TOP
// (remove_redundant_nops_and_pairs), unless it is the first constant.
func TestASTOptimizeDocstrings(t *testing.T) {
	checkSameAsCPython(t, `
CO_HAS_DOCSTRING = 0x4000000
CodeType = type((lambda: 0).__code__)

def show(co, depth=0):
    consts = [c for c in co.co_consts
              if not isinstance(c, CodeType) and not (type(c) is int and 0 <= c < 256)]
    print('  ' * depth + co.co_name, bool(co.co_flags & CO_HAS_DOCSTRING), consts)
    for c in co.co_consts:
        if isinstance(c, CodeType):
            show(c, depth + 1)

srcs = {
'full': """"mod doc"
def f():
    "f doc"
    return 1
class C:
    "C doc"
    def m(self):
        '''m
        doc'''
        return 2
async def g():
    "g doc"
    await x
""",
'only': '"only mod doc"\n',
'fonly': 'def f():\n    "f only"\nclass C:\n    "C only"\n',
'second': '"first"\n"second"\ndef f():\n    "f first"\n    "f second"\n    return 300\n',
'nodoc': """x = 1
def f():
    x = "not first"
    "not a doc"
    return b"bytes"
def g():
    f"fstr {x}"
def h():
    b"bytes doc"
lam = lambda: "lam"
""",
'concat': 'def f():\n    "a" "b"\n    return None\n',
'tabs': 'def f():\n\t"""first\n\tsecond\n\t\tthird"""\nclass C:\n    "  x\\n    y"\n',
'nested': 'def f():\n    "f"\n    def g():\n        "g"\n        class D:\n            "D"\n        return D\n    return g\n',
}
for name, src in srcs.items():
    for o in (-1, 0, 1, 2):
        print('==', name, o)
        co = compile(src, '<s>', 'exec', optimize=o)
        show(co)
        ns = {'x': 0}
        exec(co, ns)
        for k in ('f', 'g', 'h', 'C', 'lam'):
            if k in ns:
                print(' ', k, repr(ns[k].__doc__))
                if k == 'C' and 'm' in vars(ns[k]):
                    print('  C.m', repr(ns[k].m.__doc__))
                if name == 'nested' and k == 'f':
                    g = ns['f']()
                    print('  g', repr(g.__doc__), repr(g().__doc__))
        print('  module', repr(ns.get('__doc__', 'unset')))
`)
}

// TestASTOptimizeFinallyWarnings checks the SyntaxWarnings of PEP 765 that
// the preprocessing issues when compile() compiles (not for PyCF_ONLY_AST):
// for a return whose innermost function, loop or finally block is a
// finally block, and a break or continue whose innermost one is a finally
// block, and the SyntaxError that replaces a warning that a filter makes an
// error. A class body is no function there, and the else of a loop is
// outside it.
//
// orochi: the program uses _warnings, as orochi cannot import warnings
// yet; and no break or continue is outside every loop, which orochi's
// codegen does not reject yet in the else of a loop.
func TestASTOptimizeFinallyWarnings(t *testing.T) {
	checkSameAsCPython(t, `
import _warnings
srcs = [
"""def f():
    try:
        pass
    finally:
        return 1
""",
"""for x in y:
    try:
        pass
    finally:
        break
""",
"""while x:
    try:
        pass
    finally:
        continue
""",
"""for o in p:
    try:
        pass
    finally:
        for x in y:
            break
        while z:
            continue
        for x in y:
            pass
        else:
            break
""",
"""def f():
    try:
        pass
    finally:
        def g():
            return 1
        class C:
            return 2
        lambda: 3
        while 1:
            return 4
""",
"""for o in p:
    try:
        pass
    finally:
        try:
            pass
        finally:
            pass
        continue
""",
"""def f():
    try:
        pass
    except* E:
        pass
    finally:
        return
""",
"""async def f():
    async for x in y:
        try:
            pass
        finally:
            break
    try:
        pass
    finally:
        async for x in y:
            continue
        return
""",
"""def f():
    try:
        return 1
    except E:
        return 2
    else:
        return 3
    finally:
        x = 1
""",
"""try:
    pass
finally:
    return 0
""",
]
for src in srcs:
    print('==', flush=True)
    try:
        compile(src, '<s>', 'exec')
    except SyntaxError as e:
        print('SyntaxError', e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset)
    try:
        compile(src, '<s>', 'exec', 0x400)  # PyCF_ONLY_AST
    except SyntaxError as e:
        print('ONLY_AST SyntaxError', e.msg)
    _warnings.filters.insert(0, ('error', None, SyntaxWarning, None, 0))
    try:
        compile(src, '<s>', 'exec')
    except SyntaxError as e:
        print('error:', e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset, repr(e.text))
    del _warnings.filters[0]
`)
}

// TestASTOptimizeFolding checks the trees of PyCF_OPTIMIZED_AST for many
// %-formats (the rewrite into f-strings of optimize_format, and the units,
// flags, widths, precisions and item counts that it leaves alone) and
// pattern numbers (fold_const_match_patterns: signed zeros, the
// mixed-mode complex arithmetic of C11 Annex G, ints too large for a
// float, mapping keys, and hand-built trees).
func TestASTOptimizeFolding(t *testing.T) {
	checkASTProgram(t, astTreePrelude+`
def q(label, src, mode='exec', flags=PyCF_OPTIMIZED_AST, **kw):
    try:
        t = compile(src, '<s>', mode, flags, **kw)
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
        return
    print(label, '=', dump(t))

fmts = ['%s', '%r', '%a', '%5s', '%-5s', '%+5s', '% 5s', '%#5s', '%05s', '%-05s', '%10r', '%99a',
        '%100s', '%.s', '%.0s', '%.5s', '%.10s', '%.99s', '%.100s', '%5.s', '%5.2s', '%-5.2s',
        '%s%', '%', '%%', '%%%s', '%s%%', 'a%%b', '%(a)s', '%*s', '%.*s', '%c', '%d', '%i', '%x',
        '%e', '%f', '%g', '%u', '\u00e9%s\u00fc', '\U0001f600%r', '\ud800%s', '%\u00e9', '%5\u00e9',
        '', 'abc', '%s%s', '%s %s %s', '%-s', '%-.3s', '%0s', '%00s', '%010s', '%1', '%1.', '%1.2',
        '%l', '%ls', '%s\n%r\t%a']
for f in fmts:
    n = f.count('%') - 2 * f.count('%%')
    for k in sorted({max(n, 0), max(n - 1, 0), n + 1}):
        args = ', '.join('a%d' % i for i in range(k))
        src = repr(f) + ' % (' + args + (',' if k == 1 else '') + ')'
        q(repr(f) + ' k=%d' % k, src, 'eval')
q('starred', '"%s %s" % (*a, b)', 'eval')
q('list', '"%s" % [a]', 'eval')
q('name', '"%s" % a', 'eval')
q('bytes', 'b"%s" % (a,)', 'eval')
q('nested', '("%s" % (a,)) % (b,)', 'eval')
q('inner tuple', '"%s" % (("%r" % (b,)),)', 'eval')
q('implicit', '("%s"\n "x%r") % (a,\n b)', 'eval')
q('debug arg', '"%s" % (__debug__,)', 'eval')
q('kind u', 'u"%s" % (a,)', 'eval')
q('other ops', '"%s" + (a,)', 'eval')
q('ONLY_AST', '"%s" % (a,)', 'eval', PyCF_ONLY_AST)
q('optimize 2', '"%s" % (a,)', 'eval', PyCF_OPTIMIZED_AST, optimize=2)
q('fstring', 'f"{a}%s" % (b,)', 'eval')

big = '1' + '0' * 400
pats = ['-0', '-0.0', '-0j', '0j', '-0.0j', '0-0j', '0+0j', '-0-0j', '-0+0j', '-0.0-0j', '-0.0+0j',
        '0.0-0j', '-1', '-1.5', '-1e308', '-1e309', '1e308+1e308j', '-1e308-1e308j', '1e309-1j',
        '-' + big, big + '+1j', '-' + big + '-1j', big + '.0+1j', '0x10-2j', '-0b11+0o7j',
        '-1_000', '1_0.5_0-2_0j', '-9223372036854775808', '18446744073709551616+0j',
        '2**3', '"s"', 'b"b"', 'a.b', '-1 | 1+2j', '1+2j | -3-4j', 'None', 'True']
for p in pats:
    q('case ' + p, 'match x:\n    case ' + p + ':\n        pass\n')
for k in ['-1', '1+2j', '-0.0-0j', big + '+1j', '"s"', 'None', 'False', 'a.b', '-' + big]:
    q('key ' + k, 'match x:\n    case {' + k + ': _}:\n        pass\n')
q('nested', 'match x:\n    case [(-1 | 2-3j), {-1j: [-2, C(-3, a=-4+5j)]}] if __debug__:\n        pass\n')
q('ONLY_AST', 'match x:\n    case -1 | 1+2j:\n        pass\n', flags=PyCF_ONLY_AST)

# Hand-built trees: the validator lets only numbers through.
def Tm(pattern):
    return fix(Module([Match(Name('x', Load()), [match_case(pattern, None, [Pass()])])], []))
for v in [UnaryOp(USub(), Constant(5)), UnaryOp(USub(), Constant(2.5)), UnaryOp(USub(), Constant(3j)),
          BinOp(Constant(1), _ast.Add(), Constant(2j)),
          BinOp(UnaryOp(USub(), Constant(1.5)), Sub(), Constant(-0.0j)),
          BinOp(Constant(10**400), _ast.Add(), Constant(1j)), UnaryOp(USub(), Constant(True)),
          BinOp(Constant(1), _ast.Add(), Constant(2)), UnaryOp(UAdd(), Constant(1)),
          UnaryOp(USub(), Constant('s'))]:
    t = Tm(MatchValue(v))
    try:
        r = compile(t, '<t>', 'exec', PyCF_OPTIMIZED_AST)
    except Exception as e:
        print('tree ->', type(e).__name__ + ':', e)
    else:
        print('tree =', dump(r))
`)
}

// TestASTEveryField checks obj2ast's errors for every field and attribute
// of every node class (but FunctionType, whose trees crash CPython's
// compile()): each node of a valid tree gets, one field at a time, the
// field deleted, None, values of wrong types, lists with a wrong item and a
// list whose item adds an item to it while obj2ast converts it; the tree
// is compiled with PyCF_ONLY_AST, which converts and validates it.
func TestASTEveryField(t *testing.T) {
	checkASTProgram(t, astPrelude+`
L = dict(lineno=1, col_offset=0, end_lineno=1, end_col_offset=1)

def X():
    return Name('x', Load(), **L)

SAMPLES = {
    'expr': X,
    'stmt': lambda: Pass(**L),
    'expr_context': Load,
    'boolop': And,
    'operator': _ast.Add,
    'unaryop': Not,
    'cmpop': Eq,
    'comprehension': lambda: comprehension(Name('x', Store(), **L), X(), [], 0),
    'excepthandler': lambda: ExceptHandler(None, None, [Pass(**L)], **L),
    'arguments': arguments,
    'arg': lambda: arg('a', **L),
    'keyword': lambda: keyword('a', X(), **L),
    'alias': lambda: alias('a', **L),
    'withitem': lambda: withitem(X()),
    'match_case': lambda: match_case(MatchAs(**L), None, [Pass(**L)]),
    'pattern': lambda: MatchAs(**L),
    'type_ignore': lambda: TypeIgnore(1, ''),
    'type_param': lambda: TypeVar('T', **L),
}
SIMPLE = ('expr_context', 'boolop', 'operator', 'unaryop', 'cmpop')

def embed(kind, node):
    if kind == 'mod':
        return node
    if kind == 'stmt':
        return Module([node], [])
    if kind == 'expr':
        return Expression(node)
    if kind == 'excepthandler':
        return Module([Try([Pass(**L)], [node], [], [], **L)], [])
    if kind == 'arguments':
        return Expression(Lambda(node, X(), **L))
    if kind == 'arg':
        return Expression(Lambda(arguments(args=[node]), X(), **L))
    if kind == 'keyword':
        return Expression(Call(X(), [], [node], **L))
    if kind == 'alias':
        return Module([Import([node], **L)], [])
    if kind == 'withitem':
        return Module([With([node], [Pass(**L)], **L)], [])
    if kind == 'match_case':
        return Module([Match(X(), [node], **L)], [])
    if kind == 'pattern':
        return Module([Match(X(), [match_case(node, None, [Pass(**L)])], **L)], [])
    if kind == 'type_ignore':
        return Module([], [node])
    if kind == 'type_param':
        return Module([FunctionDef('f', arguments(), [Pass(**L)], [], None, None, [node], **L)], [])
    if kind == 'comprehension':
        return Expression(ListComp(X(), [node], **L))
    raise AssertionError(kind)

MODES = {'Module': 'exec', 'Interactive': 'single', 'Expression': 'eval'}

def field_type(cls, f):
    if f not in cls._fields:
        return False, f.startswith('end_'), 'int'
    r = repr(cls._field_types[f])
    opt = r.endswith(' | None')
    if opt:
        r = r[:-len(' | None')]
    lst = r.startswith('list[')
    if lst:
        r = r[len('list['):-1]
    if r.startswith("<class '"):
        r = r[len("<class '"):-2]
    if r.startswith('ast.'):
        r = r[len('ast.'):]
    return lst, opt, r

def good(lst, opt, r):
    if lst:
        return []
    if opt or r == 'object':
        return None
    if r == 'str':
        return 'x'
    if r == 'int':
        return 0
    return SAMPLES[r]()

class S(str):
    pass

class EvilOp:
    def __init__(self, items, cls):
        self.items, self.cls = items, cls
    @property
    def __class__(self):
        self.items.append(self.cls())
        return self.cls

def evil(kind, items):
    # An item of kind whose conversion adds an item to items.
    s = SAMPLES[kind]()
    base = type(s)
    if kind in SIMPLE:
        return EvilOp(items, base)
    p = base._fields[0] if base.__bases__[0] is AST else 'lineno'
    value = getattr(s, p)
    def get(self):
        items.append(SAMPLES[kind]())
        return value
    E = type('Evil' + base.__name__, (base,), {p: property(get)})
    e = E.__new__(E)
    for k in base._fields + base._attributes:
        if k != p and hasattr(s, k):
            setattr(e, k, getattr(s, k))
    return e

DELETE = object()

def mutations(cls, f, lst, opt, r):
    out = [('missing', DELETE), ('None', None)]
    if lst:
        out += [('not a list', 1), ('tuple', ()), ('item 1', [1])]
        if r != 'str':
            out.append(('item of another kind', [Pass(**L) if r != 'stmt' else X()]))
        if r in ('expr', 'stmt') and not (cls is MatchMapping and f == 'keys'):
            out.append(('item None', [None]))
        if r != 'str':
            items = []
            items.append(evil(r, items))
            out.append(('changed size', items))
    elif r == 'int':
        out += [('str', 'x'), ('big', 2**31), ('bool', True), ('float', 1.0)]
    elif r == 'str':
        out += [('int', 1), ('str subclass', S('x')), ('bytes', b'x')]
    elif r == 'object':
        out += [('list', [])]
    else:
        out += [('int', 1), ('wrong node', Pass(**L) if r != 'stmt' else X())]
    return out

def concrete():
    out = []
    for name in sorted(dir(_ast)):
        c = getattr(_ast, name)
        if isinstance(c, type) and issubclass(c, AST) and c is not AST and not c.__subclasses__():
            out.append(c)
    return out

count = 0
for cls in concrete():
    if cls is FunctionType:
        # CPython crashes compiling a FunctionType tree.
        continue
    base = cls.__bases__[0]
    kind = cls.__name__ if base is AST else base.__name__
    if kind in SIMPLE:
        continue
    names = list(cls._fields) + list(cls._attributes)
    for f in names:
        lst, opt, r = field_type(cls, f)
        for label, value in mutations(cls, f, lst, opt, r):
            kw = {}
            for g in names:
                kw[g] = good(*field_type(cls, g)) if g not in cls._attributes else L[g]
            node = cls(**kw)
            if value is DELETE:
                delattr(node, f)
            else:
                setattr(node, f, value)
            tree = embed(kind, node)
            mode = MODES.get(type(tree).__name__)
            try:
                compile(tree, '<t>', mode, PyCF_ONLY_AST)
            except Exception as e:
                print(cls.__name__, f, label, '->', type(e).__name__ + ':', e)
            else:
                print(cls.__name__, f, label, 'ok')
            count += 1
print(count, 'trees')
`)
}

// TestASTInterpolationStr checks the str of an Interpolation, which C's
// validator does not check: compile(tree, ..., PyCF_ONLY_AST) gives back
// any object there as CPython does, and compiling a tree whose str is not
// a constant raises SystemError in orochi (astCompilableConstants), where
// CPython compiles an object that it can hash.
func TestASTInterpolationStr(t *testing.T) {
	const prelude = `import _ast
from _ast import *
L = dict(lineno=1, col_offset=0, end_lineno=1, end_col_offset=1)
class H:
    def __repr__(self):
        return 'H()'
def tree(s):
    return Expression(TemplateStr([Interpolation(Name('x', Load(), **L), s, -1, None, **L)], **L))
`
	checkASTProgram(t, prelude+`
for s in ([], H(), {1: 2}, 1, 1.5, (1, (2,)), frozenset({1}), None, ..., b'x', 'x', '\ud800'):
    r = compile(tree(s), '<t>', 'eval', PyCF_ONLY_AST).body.values[0].str
    print(repr(s), type(r).__name__, r == s)
    if type(s) in (list, H, dict):
        print('    the same object:', r is s)
`)
	if !astStartupImports() {
		return
	}
	out, errOut, status := runOrochi(prelude + `
for s in ([], H()):
    try:
        compile(tree(s), '<t>', 'eval')
    except SystemError as e:
        print(e)
`)
	want := "orochi: compile() cannot compile an Interpolation whose str is a list object: " +
		"the compiler's constants are constants only\n" +
		"orochi: compile() cannot compile an Interpolation whose str is a H object: " +
		"the compiler's constants are constants only\n"
	if out != want || errOut != "" || status != 0 {
		t.Errorf("compile: got status %d, stdout:\n%s\nstderr:\n%s\nwant stdout:\n%s", status, out, errOut, want)
	}
}

// TestASTFeatureVersionZero checks compile() with PyCF_ONLY_AST and the
// feature versions 0 to 3, which CPython's parser takes as they are
// (_PyPegen_run_parser_from_string): with 0 it rejects what came after
// Python 3.0.
func TestASTFeatureVersionZero(t *testing.T) {
	if !astStartupImports() {
		t.Skip("the start-up does not import _ast")
	}
	checkASTProgram(t, astPrelude+`
for v in (0, 1, 2, 3):
    for src in ('(a := 1)', 'async def f(): await x', 'f"{x=}"', 'x = 1_000', 'def f(a, /): pass', 'print(1)'):
        show('%d %r' % (v, src), lambda: dump(compile(src, '<s>', 'exec', PyCF_ONLY_AST, _feature_version=v)))
`)
}
