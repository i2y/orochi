package vm

// Tests of sre.go and sre_lib.go: Python programs that use the _sre module
// run with orochi and with CPython 3.14, whose outputs must be the same.
// The programs do not import re (whose modules orochi cannot import yet):
// a generator run with CPython (sreGenerator) compiles the patterns with
// re._parser and re._compiler into the arguments of _sre.compile, as
// re._compiler.compile does, and parses the replacement templates with
// re._parser.parse_template, and the program installs a module re whose
// _compile_template makes the templates of those lists, as re's does.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// sreStartupImports reports whether the start-up installs the import
// system, so that a program run by the command line imports _sre.
var sreStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _sre\n")
	return status == 0
})

// sreEnv returns the environment of the runs of a program: CPython's
// (cpytest.Env), with the variables of extra (NAME=value) set.
func sreEnv(extra ...string) []string {
	env := cpytest.Env()
	for _, kv := range extra {
		name, _, _ := strings.Cut(kv, "=")
		env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") })
		env = append(env, kv)
	}
	return env
}

// checkSreProgram runs the program src, which imports _sre, with orochi
// and with CPython 3.14 in the environment env (sreEnv), and fails the
// test when their standard output or error differ. orochi runs it as
// CPython does, from the command line (py_BytesMain), when the start-up
// installs the import system (sreStartupImports); where it does not, an
// import statement finds only the modules in sys.modules, so the orochi
// run starts an interpreter as the start-up does and puts _sre in
// sys.modules itself (runSreProgram).
func checkSreProgram(t *testing.T, src string, env []string) {
	t.Helper()
	checkSreProgramAs(t, src, env, cpytest.Command)
}

// checkSreProgram315 is checkSreProgram with the CPython 3.15 reference,
// for the behavior that Unicode 17 and the _sre of CPython 3.15 changed.
func checkSreProgram315(t *testing.T, src string, env []string) {
	t.Helper()
	checkSreProgramAs(t, src, env, cpytest.Command315)
}

// checkSreProgramAs runs src with orochi and with the CPython of command
// in the environment env, and fails the test when their standard output
// or error differ.
func checkSreProgramAs(t *testing.T, src string, env []string, command func(testing.TB, ...string) *exec.Cmd) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "prog.py")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := command(t, file)
	cmd.Env = env
	var cout, cerr bytes.Buffer
	cmd.Stdout = &cout
	cmd.Stderr = &cerr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python3: %v\nstderr:\n%s", err, cerr.String())
	}
	wantOut, wantErr := cout.String(), cerr.String()
	var gotOut, gotErr string
	if sreStartupImports() {
		var stdout, stderr bytes.Buffer
		status := py_BytesMain([]string{"orochi", "-P", "-s", "-B", file}, strings.NewReader(""), &stdout, &stderr, env)
		if status != 0 {
			t.Errorf("exit status %d", status)
		}
		gotOut, gotErr = stdout.String(), stderr.String()
	} else {
		gotOut, gotErr = runSreProgram(t, src, env)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runSreProgram runs src in the __main__ module of a new interpreter,
// configured as the command line configures one (with -P -s -B) in the
// environment env, whose sys.modules has _sre (see checkSreProgram), and
// returns what it wrote to the standard output and error. A panic of the
// interpreter fails the test.
func runSreProgram(t *testing.T, src string, env []string) (string, string) {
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
		PyConfig_InitPythonConfig(&config)
		config.ParseArgv = 0
		config.SafePath = 1
		config.UserSiteDirectory = 0
		config.WriteBytecode = 0
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.Environ = env
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		mod := PyInit__sre(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "_sre", mod) < 0 {
			failure = fmt.Sprintf("module _sre: %s", formatExceptionForPanic(ts))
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

// srePrelude starts each program: show(label, f) prints ascii() of what
// f() returns, with each match object (and the matches in lists and
// tuples) written out by fmt, or the type and message of the exception f
// raises.
const srePrelude = `import sys
import _sre

def fmt(x):
    if type(x).__name__ == 'Match':
        return ('M', repr(x), x.span(), x.groups(), sorted(x.groupdict().items()),
                x.lastindex, x.lastgroup, x.regs, x.pos, x.endpos,
                [x.span(i) for i in range(len(x.regs))])
    if type(x) is list:
        return [fmt(y) for y in x]
    if type(x) is tuple:
        return tuple([fmt(y) for y in x])
    return x

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, ascii(str(e)))
    else:
        print(label, ascii(fmt(r)))
`

// TestSreModule compares the module: its constants and functions, the
// types of its objects, and their attributes, docstrings and text
// signatures.
func TestSreModule(t *testing.T) {
	checkSreProgram315(t, srePrelude+`
print(_sre.__name__, repr(_sre.__doc__))
print([k for k in dir(_sre) if not k.startswith('__')])
print(_sre.MAGIC, _sre.CODESIZE, _sre.MAXREPEAT, _sre.MAXGROUPS, repr(_sre.copyright))
print(_sre.getcodesize())

def describe(obj, names):
    # The kind, docstring and text signature of each attribute of obj.
    for name in names:
        m = getattr(obj, name)
        print(name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))

describe(_sre, ['compile', 'template', 'getcodesize', 'ascii_iscased',
                'unicode_iscased', 'ascii_tolower', 'unicode_tolower'])
p = _sre.compile('(a)(?P<n>b)?', 32, [14, 8, 1, 1, 2, 1, 0, 97, 0, 17, 0, 16, 97, 17, 1, 23, 9, 0, 1, 17, 2, 16, 98, 17, 3, 18, 1], 2, {'n': 2}, (None, None, 'n'))
m = p.match('ab')
sc = p.scanner('ab')
tm = _sre.template(p, ['x', 1, 'y'])
for tp in (type(p), type(m), type(sc), type(tm)):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    # orochi: the types are static types (see sre.go), whose flags lack
    # Py_TPFLAGS_HEAPTYPE and have _Py_TPFLAGS_STATIC_BUILTIN, and whose
    # dicts lack the __module__ of CPython's heap types.
    print(tp.__flags__ & ~(1 << 9 | 1 << 1))
    print(sorted(k for k in tp.__dict__ if k != '__module__'))
    for k in sorted(tp.__dict__):
        if k in ('__module__', '__doc__'):
            continue
        v = tp.__dict__[k]
        print(' ', k, type(v).__name__, repr(getattr(v, '__doc__', '?')), repr(getattr(v, '__text_signature__', '?')))
    show('new', lambda: tp())
    show('setattr', lambda: setattr(tp, 'x', 1))
print(p.pattern, p.flags, p.groups, p.groupindex, type(p.groupindex).__name__)
print(m.string, m.re is p, m.pos, m.endpos, m.lastindex, m.lastgroup, m.regs)
print(sc.pattern is p)
show('class_getitem', lambda: (type(p)[str], type(m)[bytes]))
show('copy', lambda: (p.__copy__() is p, p.__deepcopy__({}) is p, m.__copy__() is m, m.__deepcopy__(None) is m))
show('weakref', lambda: type(p).__weakrefoffset__)
show('setattr p', lambda: setattr(p, 'flags', 1))
show('setattr m', lambda: setattr(m, 'pos', 1))
show('setattr x', lambda: setattr(p, 'x', 1))
show('del', lambda: delattr(m, 'string'))
`, sreEnv())
}

// sreGenerator, run with CPython as sreGenerate runs it, writes the
// definitions of a program to its standard output: for each pattern,
// NAME_args, the arguments of _sre.compile as re._compiler.compile makes
// them, NAME, the compiled pattern, and T[NAME, repl], the list of
// re._parser.parse_template for each replacement repl (see sreTemplates).
// Its first argument is the mode:
//   - corpus RE_TESTS: the patterns of Lib/test/re_tests.py (the file
//     RE_TESTS) and of EXTRA, BEXTRA and BIG, each followed by a call of
//     run or run_big (sreCorpusPrelude) with its subjects and
//     replacements. A str pattern of re_tests.py runs on its subject and
//     on the subject made UCS-2 and UCS-4, and again as bytes when it is
//     Latin-1.
//   - testre: the patterns that Lib/test/test_re.py compiles, recorded
//     while its tests run, each followed by a call of runq
//     (sreCorpusPrelude) with the subjects and replacements that the
//     tests pass to the functions of re for it (at most four of each),
//     the pattern itself and a string of all character widths; nothing
//     when CPython has no module test.test_re.
//   - defs DEFS: the patterns of DEFS, a Python expression of a list of
//     (name, pattern, flags, repls), then NAMES, the list of their names.
const sreGenerator = `import contextlib, io, sys, warnings
import _sre
from re import _parser, _compiler

warnings.simplefilter('ignore')

def compile_args(pattern, flags):
    # The arguments of _sre.compile for pattern, as re._compiler.compile
    # makes them (parse dumps the pattern with the DEBUG flag).
    with contextlib.redirect_stdout(io.StringIO()):
        p = _parser.parse(pattern, flags)
    code = [int(c) for c in _compiler._code(p, flags)]
    groupindex = dict(p.state.groupdict)
    indexgroup = [None] * p.state.groups
    for k, i in groupindex.items():
        indexgroup[i] = k
    return (pattern, flags | p.state.flags, code, p.state.groups - 1,
            groupindex, tuple(indexgroup))

def define(name, pattern, flags=0, repls=None, quiet=False):
    # Writes the definitions of the pattern (see above) and returns the
    # replacements whose templates parse, or None when the pattern does
    # not compile. repls is a list, or a function of the arguments.
    try:
        args = compile_args(pattern, flags)
    except Exception as e:
        if not quiet:
            print('skipped', ascii(pattern), flags, type(e).__name__, e, file=sys.stderr)
        return None
    print('%s_args = (%s)' % (name, ', '.join(map(ascii, args))))
    print('%s = _sre.compile(*%s_args)' % (name, name))
    if callable(repls):
        repls = repls(args)
    compiled = _sre.compile(*args)
    ok = []
    for r in repls or ():
        try:
            template = _parser.parse_template(r, compiled)
        except Exception:
            continue
        print('T[%s, %s] = %s' % (name, ascii(r), ascii(template)))
        ok.append(r)
    return ok

def repls_for(args):
    pattern, groups, groupindex = args[0], args[3], args[4]
    rs = ['', '-', '<\\g<0>>']
    if groups >= 1:
        rs += ['\\1', '[\\g<1>]\\g<%d>' % groups]
    for name in groupindex:
        rs.append('(\\g<%s>)' % name)
        break
    if isinstance(pattern, bytes):
        rs = [r.encode() for r in rs]
    return rs

EXTRA = [
    # possessive repeats and atomic groups
    (r'a*+b', 0, ['aaab', 'aaa', 'b', 'xaab']),
    (r'a++a', 0, ['aaaa']),
    (r'a?+a', 0, ['a', 'aa']),
    (r'a{2,3}+a', 0, ['aaaa', 'aaa']),
    (r'(?:ab)*+c', 0, ['ababc', 'abab', 'c']),
    (r'(?:ab)++', 0, ['ababx', 'x']),
    (r'(a|ab)*+c', 0, ['aabc', 'ac', 'abac']),
    (r'(?>a+)b', 0, ['aaab', 'aaa']),
    (r'(?>(a)|b)*c', 0, ['abac', 'bbc']),
    (r'(?>x|xy)z', 0, ['xyz', 'xz']),
    (r'x?+y', 0, ['xy', 'y', 'xxy']),
    (r'(?:x|y)*+z', 0, ['xyxyz', 'xyx']),
    (r'.{2,}+$', 0, ['abc', 'a']),
    (r'(?:(a)|b)++', 0, ['abab', 'ba']),
    (r'(a)?+(?(1)b|c)', 0, ['ab', 'c']),
    # lazy repeats
    (r'(ab)*?c', 0, ['ababc', 'c', 'abab']),
    (r'a{2,5}?', 0, ['aaaaaa']),
    (r'(a|b)+?b', 0, ['aabab']),
    (r'.*?x', 0, ['abcx', 'abc', 'xx']),
    (r'(a+?)(a*?)(a+)', 0, ['aaaa']),
    (r'(?:a{0,2}?b)+?c', 0, ['abaabc', 'bbc']),
    (r'a??b', 0, ['ab', 'b']),
    (r'(?:(a)|b)*?c', 0, ['abac']),
    # repeats of groups with nested captures
    (r'((a)|(b))*', 0, ['abab', 'ba', '']),
    (r'(a(b)?)+', 0, ['aba', 'aab']),
    (r'(?:(a)|b)*', 0, ['ab', 'ba', 'bab']),
    (r'(a*)*', 0, ['aa', 'b']),
    (r'(a*)+', 0, ['aa', 'b']),
    (r'(a|)*b', 0, ['aab', 'b']),
    (r'(?:()|a)*b', 0, ['ab']),
    (r'(x?)*?y', 0, ['xxy']),
    (r'(a){2}(b){0}', 0, ['aab']),
    (r'(?:a(b)){1,3}', 0, ['abab']),
    (r'(?:(a)|(b)|c){3,}', 0, ['abcab', 'ab']),
    # lookarounds
    (r'(?<=ab)c', 0, ['abc', 'xbc', 'c']),
    (r'(?<!a)b', 0, ['ab', 'cb', 'b']),
    (r'(?=a)\w+', 0, ['abc', 'bc']),
    (r'(?!a)\w+', 0, ['abc', 'bc']),
    (r'(?<=(a))b', 0, ['ab']),
    (r'(?<=a(?=b))b', 0, ['ab', 'ac']),
    (r'\w+(?<!x)\b', 0, ['abx abc']),
    (r'(?<=\bfoo)bar', 0, ['foobar', 'xfoobar']),
    (r'(?=(a))a(?!\1b)', 0, ['ab', 'ac']),
    (r'(?<!(a)b)c', 0, ['abc', 'bc']),
    # conditional groups
    (r'(a)?(?(1)b|c)', 0, ['ab', 'c', 'b', 'ac']),
    (r'(?P<q>")?\w+(?(q)")', 0, ['"abc"', 'abc', '"abc']),
    (r'(a)?(?(1)b)', 0, ['ab', 'x']),
    (r'(?:(a)|b)(?(1)c|d)', 0, ['ac', 'bd', 'ad', 'bc']),
    # backreferences, also ignoring case
    (r'(a)\1', 0, ['aa', 'ab']),
    (r'(?i)(a)\1', 0, ['aA', 'Aa', 'ab']),
    (r'(?i)(\w+) \1', 0, ['Stra\xdfe STRASSE', 'ǅ ǆ', 'abc ABC', 'K k']),
    (r'(?P<w>\w)(?P=w)', 0, ['xyzzy']),
    (r'(?ai)(\w)\1', 0, ['\xe9\xc9', 'aA']),
    (r'(a)|\1', 0, ['x']),
    # Unicode case folding
    (r'(?i)\xdf', 0, ['\xdf', 'ẞ', 'ss']),
    (r'(?i)[k]', 0, ['K', 'k', 'K']),
    (r'(?i)k', 0, ['K', 'k', 'K']),
    (r'(?i)İ', 0, ['i', 'I', 'İ', 'ı']),
    (r'(?i)σ', 0, ['Σ', 'ς', 'σ']),
    (r'(?i)[a-zĀ-ſ]+', 0, ['ĀāĂsSſ', 'xyz']),
    (r'(?i)[^ſ]', 0, ['s', 'S', 'ſ']),
    (r'(?i)[Ѐ-Ԁ]+', 0, ['АаӁ']),
    (r'(?i)ẞ', 0, ['\xdf']),
    (r'(?i)[K-Å]', 0, ['k', '\xe5', 'K']),
    (r'(?ia)[k]', 0, ['K', 'K']),
    (r'(?i)\U0001044f', 0, ['\U00010427', '\U0001044f']),
    (r'(?i)[^k]', 0, ['K', 'K', 'x']),
    (r'(?i)[σİ]', 0, ['Σ', 'i', 'ς']),
    # character sets
    (r'[Ā-Ȁ̀Ѐ-Ԁ一]+', 0, ['Ő̀一x']),
    ('[' + ''.join(chr(c) for c in range(0x100, 0x400, 3)) + ']+', 0, ['Āăā']),
    ('[^' + ''.join(chr(c) for c in range(0x3000, 0x3400, 5)) + ']+', 0, ['ab々〆']),
    (r'[^\x00-\x7f]+', 0, ['abc\xe9€\U0001f600']),
    (r'[\d\s\w]+', 0, ['a1 _٠　 ']),
    (r'[^\W\d]+', 0, ['abc123٠def']),
    (r'(?a)[\w]+', 0, ['abc\xe9']),
    (r'(?a)\b\w+\b', 0, ['h\xe9llo world']),
    (r'\b\w+\b', 0, ['h\xe9llo w\xf6rld']),
    (r'\B\w', 0, ['ab cd']),
    (r'(?a)\B.', 0, ['\xe9a']),
    (r'[\s\S]', 0, ['\n']),
    (r'\d+', 0, ['12٠۱３x']),
    (r'(?a)\d+', 0, ['12٠']),
    (r'\s+', 0, ['a \t\n\x1c\x1d\x1e\x1f\x85\xa0 b']),
    (r'(?a)\s+', 0, ['a \t\x1c\x85b']),
    (r'[\x00-￿]', 0, ['\U00010000a']),
    (r'[^a]', 0, ['\U00010000']),
    (r'[\U00010000-\U0010ffff]', 0, ['a\U00012345']),
    (r'(?i)[\U00010400-\U0001044f]', 0, ['\U00010427']),
    (r'[\n\r]+', 0, ['a\r\nb']),
    (r'[^\n]+', 0, ['ab\ncd']),
    (r'[a-c\d]', 0, ['x5b']),
    (r'[\W\D]', 0, ['a1 ']),
    (r'[^\s\d]+', 0, ['12 ab3']),
    (r'[\wĀ]+', 0, ['Āāx']),
    # anchors and flags
    (r'(?m)^\w+$', 0, ['ab\ncd\n', 'x']),
    (r'(?m)$', 0, ['a\nb\n']),
    (r'(?s).+', 0, ['a\nb']),
    (r'.+', 0, ['a\nb']),
    (r'\Aab|cd\Z', 0, ['abcd', 'xcd']),
    (r'$', 0, ['a\n', '']),
    (r'^', 0, ['abc']),
    (r'a$', 0, ['a\n', 'a\n\n']),
    (r'(?m)^', 0, ['a\nb\n']),
    (r'\b|\B', 0, ['ab c']),
    # empty matches
    (r'x*', 0, ['abxd', '', 'xx']),
    (r'\b', 0, ['a b', '']),
    (r'(?:)', 0, ['abc']),
    (r'^|$', 0, ['abc']),
    (r'(a)|b', 0, ['abab']),
    (r'a|(b)', 0, ['ab']),
    (r'|a', 0, ['aa']),
    (r'(?=x)', 0, ['axbx']),
    (r'(?:x|)*?y', 0, ['xxy']),
    # literal prefixes and charset prefixes
    (r'abcabd', 0, ['abcabcabd']),
    (r'aaab', 0, ['aaaaab']),
    (r'abab(c|d)', 0, ['ababababd']),
    (r'[ab]c', 0, ['xbc']),
    (r'(?:a|b)c', 0, ['xbc']),
    (r'Āā', 0, ['ĀĀā']),
    (r'a\U00010000', 0, ['aa\U00010000']),
    (r'(?i)abc', 0, ['xABC']),
    (r'abc(?=d)', 0, ['abcabcd']),
    (r'a(?:b|c)d', 0, ['xacd']),
    (r'ab*c', 0, ['xabbc', 'xac']),
    (r'abc|abd', 0, ['xabd']),
    (r'(abc)', 0, ['zabc']),
    (r'(?:abc){2}', 0, ['abcabcabc']),
    # many groups and names
    ('(a)' * 30, 0, ['a' * 30]),
    (''.join('(?P<g%d>.)' % i for i in range(20)), 0, ['abcdefghijklmnopqrstuvwxyz']),
    (r'(?P<a>x)|(?P<b>y)', 0, ['y', 'x']),
    (r'(a)(?P<n>b)?(c)', 0, ['ac', 'abc']),
    (r'(?P<n>a)(?P<m>b)?', 0, ['ab', 'a']),
    # test_re's test_regression_gh94675
    (r'(?<=[({}])(((//[^\n]*)?[\n])([\000-\040])*)*'
     r'((/[^/\[\n]*(([^\n]|(\[\n]*(]*)*\]))'
     r'[^/\[]*)*/))((((//[^\n]*)?[\n])'
     r'([\000-\040]|(/\*[^*]*\*+'
     r'([^/*]\*+)*/))*)+(?=[^\000-\040);\]}]))', 0,
     ['a(function() {\n            ' + '/' * 67 + '\n        });']),
]

BEXTRA = [
    (rb'\w+', 0, [b'abc\xe9_1']),
    (rb'(?i)[a-z]+', 0, [b'HeLLo\xc0']),
    (rb'(?i)\xe0', 0, [b'\xc0', b'\xe0']),
    (rb'(?i)\xe0+', 0, [b'\xc0\xe0']),
    (rb'[\x80-\xff]+', 0, [b'a\x80\xffb']),
    (rb'\s+', 0, [b'a \x1c\x85\xa0b']),
    (rb'\d', 0, [b'1']),
    (rb'(?i)(a)\1', 0, [b'aA']),
    (rb'\b\w+\b', 0, [b'ab\xe9cd ef']),
    (rb'(?i)[^a]', 0, [b'A', b'b']),
    (rb'(?m)^.$', 0, [b'a\nb\n']),
    (rb'(?i)[\x00-\x7f]+', 0, [b'abc\x80']),
    (rb'a*+b', 0, [b'aab']),
    (rb'(?<=a)b', 0, [b'ab']),
    (rb'[^\x00-\x40]+', 0, [b'AB@\xff']),
]

BIG = [
    (r'(x)*', 0, "'x' * 50000"),
    (r'(?:(x)|y)*z', 0, "'xy' * 20000 + 'z'"),
    (r'(a|b)*?c', 0, "'ab' * 10000 + 'c'"),
    (r'(?:a|b)*c', 0, "'ab' * 30000 + 'c'"),
    (r'(?>a|b)*c', 0, "'ab' * 30000 + 'c'"),
    (r'(ab)+?c', 0, "'ab' * 20000 + 'c'"),
    (r'(?:(a)|(b))*', 0, "'ab' * 25000"),
    (r'((a)|b)*+c', 0, "'ab' * 25000 + 'c'"),
    (r'(x|y)*z', 0, "'\\U00010000' + 'xy' * 10000 + 'z'"),
    (r'(?:xĀ)*', 0, "'x\\u0100' * 20000"),
    (r'(?i)(?:ab)*', 0, "'aB' * 25000"),
    (r'(.)\1*', 0, "'z' * 60000"),
]

mode = sys.argv[1]
if mode == 'corpus':
    ns = {}
    with open(sys.argv[2], encoding='utf-8') as f:
        exec(f.read(), ns)
    for n, t in enumerate(ns['tests']):
        pattern, s, outcome = t[:3]
        if outcome == ns['SYNTAX_ERROR']:
            continue
        repls = define('p', pattern, 0, repls_for)
        if repls is None:
            continue
        print('run(%s, p, %s, %s)' % (ascii('t%d' % n), ascii([s, s + 'Ā', s + '\U00010000']), ascii(repls)))
        try:
            bpattern, bs = pattern.encode('latin-1'), s.encode('latin-1')
        except UnicodeEncodeError:
            continue
        repls = define('p', bpattern, 0, repls_for, quiet=True)
        if repls is not None:
            print('run(%s, p, %s, %s)' % (ascii('b%d' % n), ascii([bs]), ascii(repls)))
    for n, (pattern, flags, subjects) in enumerate(EXTRA + BEXTRA):
        repls = define('p', pattern, flags, repls_for)
        if repls is None:
            continue
        print('run(%s, p, %s, %s)' % (ascii('x%d' % n), ascii(subjects), ascii(repls)))
    for n, (pattern, flags, subject) in enumerate(BIG):
        if define('p', pattern, flags) is not None:
            print('run_big(%s, p, %s)' % (ascii('big%d' % n), subject))
elif mode == 'testre':
    import inspect, re, unittest
    try:
        from test import test_re
    except ImportError:
        # (A CPython without its test package writes nothing.)
        sys.exit(0)
    order = []
    found = {}
    compile_ = re._compile
    def record_compile(pattern, flags):
        p = compile_(pattern, flags)
        if type(pattern) in (str, bytes) and len(pattern) <= 2000:
            key = (pattern, int(flags))
            if key not in found:
                order.append(key)
                found[key] = ([], [])
        return p
    re._compile = record_compile
    def recorder(f):
        sig = inspect.signature(f)
        def wrapper(*args, **kw):
            r = f(*args, **kw)
            try:
                a = sig.bind(*args, **kw).arguments
                subjects, repls = found[a['pattern'], int(a.get('flags', 0))]
            except Exception:
                return r
            s = a['string']
            if type(s) is type(a['pattern']) and len(s) <= 300 and s not in subjects:
                subjects.append(s)
            repl = a.get('repl')
            if type(repl) is type(a['pattern']) and repl not in repls:
                repls.append(repl)
            return r
        return wrapper
    for fname in ('match', 'fullmatch', 'search', 'findall', 'finditer', 'split', 'sub', 'subn'):
        setattr(re, fname, recorder(getattr(re, fname)))
    def flatten(suite):
        for t in suite:
            if isinstance(t, unittest.TestSuite):
                yield from flatten(t)
            elif 'gh94675' not in t.id():
                # (test_regression_gh94675 starts a process; EXTRA has its
                # pattern.)
                yield t
    suite = unittest.TestSuite(flatten(unittest.defaultTestLoader.loadTestsFromModule(test_re)))
    out = io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
        unittest.TextTestRunner(stream=out, verbosity=0).run(suite)
    re._compile = compile_
    generic = {str: 'aB1 _\n\xe9\u0100\U00010000xyz', bytes: b'aB1 _\n\xe9xyz'}
    for n, (pattern, flags) in enumerate(order):
        subjects, repls = found[pattern, flags]
        subjects = subjects[:4] + [pattern, generic[type(pattern)]]
        repls = define('p', pattern, flags, [type(pattern)()] + repls[:4], quiet=True)
        if repls is not None:
            print('runq(%s, p, %s, %s)' % (ascii('q%d' % n), ascii(subjects), ascii(repls)))
elif mode == 'defs':
    names = []
    for name, pattern, flags, repls in eval(sys.argv[2], {}):
        if define(name, pattern, flags, repls) is not None:
            names.append(name)
    print('NAMES = %s' % ascii(names))
`

// sreGenerate runs sreGenerator with CPython with the arguments args and
// returns the definitions it writes. What it writes to its standard error
// (the patterns it skips) goes to the test log.
func sreGenerate(t *testing.T, args ...string) string {
	t.Helper()
	cmd := cpytest.Command(t, append([]string{"-c", sreGenerator}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the generator: %v\n%s", err, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Logf("the generator:\n%s", stderr.String())
	}
	return stdout.String()
}

// sreTemplates installs a module re whose _compile_template(pattern,
// repl) makes the template of the list T[pattern, repl] (which the
// generator writes), as re._compile_template makes it of
// re._parser.parse_template(repl, pattern), or returns T[pattern, repl]
// when it is not a list.
const sreTemplates = `
T = {}

def _compile_template(pattern, repl):
    t = T[pattern, repl]
    if type(t) is not list:
        return t
    return _sre.template(pattern, t)

re = type(sys)('re')
re._compile_template = _compile_template
sys.modules['re'] = re
`

// sreCorpusPrelude defines run(label, p, subjects, repls), which prints
// what each method of the pattern p and of its matches returns for each
// subject and replacement, runq, which prints what fewer methods return,
// and run_big(label, p, s), which prints the spans and groups of the
// matches of p in the long string s.
const sreCorpusPrelude = srePrelude + sreTemplates + `
def scan(p, s):
    sc = p.scanner(s)
    out = []
    for k in range(len(s) + 3):
        if k % 2:
            m = sc.match()
        else:
            m = sc.search()
        out.append(m)
        if m is None and k > 1:
            break
    return out

def run(label, p, subjects, repls):
    show(label, lambda: (repr(p), p.pattern, p.flags, p.groups, sorted(p.groupindex.items()), hash(p)))
    for i, s in enumerate(subjects):
        L = label + '.' + str(i)
        n = len(s)
        show(L + ' match', lambda: p.match(s))
        show(L + ' fullmatch', lambda: p.fullmatch(s))
        show(L + ' search', lambda: p.search(s))
        show(L + ' search 1', lambda: p.search(s, 1, n - 1))
        show(L + ' search -3', lambda: p.search(s, -3, n + 5))
        show(L + ' match 1', lambda: p.match(s, 1))
        show(L + ' fullmatch 0', lambda: p.fullmatch(s, endpos=n - 1))
        show(L + ' findall', lambda: p.findall(s))
        show(L + ' finditer', lambda: list(p.finditer(s, 1)))
        show(L + ' split', lambda: p.split(s))
        show(L + ' split 1', lambda: p.split(s, 1))
        show(L + ' scanner', lambda: scan(p, s))
        show(L + ' subfn', lambda: p.subn(lambda m: m.group()[::-1], s))
        show(L + ' subnone', lambda: p.sub(lambda m: None if m.start() % 2 else m.group() * 2, s))
        m = p.search(s)
        for j, r in enumerate(repls):
            show(L + ' sub ' + str(j), lambda: p.subn(r, s))
            show(L + ' sub 1 ' + str(j), lambda: p.sub(r, s, 1))
            if m is not None:
                show(L + ' expand ' + str(j), lambda: m.expand(r))

def runq(label, p, subjects, repls):
    show(label, lambda: (repr(p), p.groups, hash(p)))
    for i, s in enumerate(subjects):
        L = label + '.' + str(i)
        show(L + ' match', lambda: p.match(s))
        show(L + ' fullmatch', lambda: p.fullmatch(s))
        show(L + ' search', lambda: p.search(s, 1))
        show(L + ' findall', lambda: p.findall(s))
        show(L + ' finditer', lambda: list(p.finditer(s)))
        show(L + ' split', lambda: p.split(s))
        show(L + ' subfn', lambda: p.subn(lambda m: m.group()[::-1], s))
        for j, r in enumerate(repls):
            show(L + ' sub ' + str(j), lambda: p.subn(r, s))

def run_big(label, p, s):
    def spans(m):
        if m is None:
            return None
        return [m.span(i) for i in range(p.groups + 1)], m.lastindex
    show(label + ' match', lambda: spans(p.match(s)))
    show(label + ' search', lambda: spans(p.search(s, 1)))
    show(label + ' fullmatch', lambda: spans(p.fullmatch(s)))
    show(label + ' finditer', lambda: [spans(m) for m in p.finditer(s)][:5])
    show(label + ' sub', lambda: len(p.sub('', s)))
`

// TestSreCorpus runs the patterns of Lib/test/re_tests.py and those of
// sreGenerator's EXTRA, BEXTRA and BIG through every method of patterns,
// matches and scanners.
func TestSreCorpus(t *testing.T) {
	reTests := filepath.Join(testLibDir(), "test", "re_tests.py")
	if _, err := os.Stat(reTests); err != nil {
		t.Skipf("no %s: %v", reTests, err)
	}
	defs := sreGenerate(t, "corpus", reTests)
	checkSreProgram(t, sreCorpusPrelude+defs, sreEnv())
}

// TestSreTestRe runs the patterns that Lib/test/test_re.py compiles
// through the methods of patterns and matches (sreGenerator's testre).
func TestSreTestRe(t *testing.T) {
	defs := sreGenerate(t, "testre")
	if defs == "" {
		t.Skip("CPython has no test.test_re")
	}
	checkSreProgram315(t, sreCorpusPrelude+defs, sreEnv())
}

// sreAPIDefs are the patterns of TestSreAPI (see sreGenerator's defs).
const sreAPIDefs = `[
    ('P1', 'ab', 0, ['-', '<\\g<0>>', '<\\g<0>>\\g<0>']),
    ('B1', b'ab', 0, [b'-', b'<\\g<0>>']),
    ('P2', '(a)(?P<n>b)?', 0, ['<\\1>', '<\\1|\\g<n>>', '\\g<n>']),
    ('B2', b'(a)(?P<n>b)?', 0, [b'<\\1|\\g<n>>']),
    ('PL', '.+', 16, []),
    ('BL', b'.+', 16, []),
    ('PC', '(a)|(b)', 0, []),
    ('PE', 'x*', 0, ['-']),
]`

// TestSreAPI compares the methods and attributes of patterns, matches,
// scanners and templates, the functions of the module, and the errors of
// their arguments.
func TestSreAPI(t *testing.T) {
	defs := sreGenerate(t, "defs", sreAPIDefs)
	checkSreProgram315(t, srePrelude+sreTemplates+defs+sreAPIProgram, sreEnv())
}

// sreAPIProgram is the program of TestSreAPI, which follows the
// definitions of sreAPIDefs.
const sreAPIProgram = `
# The arguments of the methods of patterns.
show('match kw', lambda: P1.match(string='xab', pos=1))
show('match kw2', lambda: P1.match('xab', endpos=3, pos=1))
show('match none', lambda: P1.match())
show('match many', lambda: P1.match('a', 0, 1, 2))
show('match badkw', lambda: P1.match('a', foo=1))
show('match dup', lambda: P1.match('a', string='a'))
show('match float', lambda: P1.match('ab', 1.0))
show('match strpos', lambda: P1.match('ab', '1'))
show('match bigpos', lambda: P1.match('ab', 2**100))
show('match bigneg', lambda: P1.match('ab', -2**100))
show('match bool', lambda: P1.match('xab', True))
show('fullmatch kw', lambda: P1.fullmatch(string='xab', pos=1, endpos=3))
show('fullmatch short', lambda: P1.fullmatch('abc', 0, 2))
show('search kw', lambda: P1.search(endpos=2, string='abab'))
show('search neg', lambda: P1.search('abab', 0, -1))
show('search rev', lambda: P1.search('abab', 3, 1))
show('search negpos', lambda: P1.search('abab', -5))
show('findall kw', lambda: P1.findall(string='abab', pos=1, endpos=4))
show('findall none', lambda: P1.findall())
show('finditer kw', lambda: list(P1.finditer(string='abab', endpos=3)))
show('scanner kw', lambda: P1.scanner(string='ab', pos=0).search())
show('split kw', lambda: P1.split(string='xabyabz', maxsplit=1))
show('split neg', lambda: P1.split('xabyabz', -1))
show('split float', lambda: P1.split('xabyabz', 1.5))
show('split many', lambda: P1.split('a', 1, 2))
show('sub kw', lambda: P1.sub(repl='-', string='xabyab', count=1))
show('sub neg', lambda: P1.sub('-', 'xabyab', -1))
show('sub missing', lambda: P1.sub('-'))
show('subn kw', lambda: P1.subn('-', string='abab', count=1))
show('subn big', lambda: P1.subn('-', 'abab', 2**70))
show('sub badkw', lambda: P1.sub('-', 'ab', counts=1))
show('copy args', lambda: P1.__copy__(1))
show('deepcopy args', lambda: P1.__deepcopy__())

# The strings that patterns match.
show('match int', lambda: P1.match(1))
show('match None', lambda: P1.match(None))
show('str on bytes', lambda: P1.match(b'ab'))
show('bytes on str', lambda: B1.match('ab'))
show('findall int', lambda: P1.findall(1))
show('split bytes', lambda: P1.split(b'ab'))
show('sub bytes', lambda: P1.sub('-', b'ab'))
show('sub repl bytes', lambda: P1.sub(b'-', 'xab'))
show('sub repl str', lambda: B1.sub('-', b'xab'))
show('sub repl int', lambda: P1.sub(1, 'ab'))
show('sub fn int', lambda: P1.sub(lambda m: 1, 'ab'))
show('sub fn raise', lambda: P1.sub(lambda m: 1 / 0, 'ab'))
show('sub fn bytes', lambda: B1.sub(lambda m: m.group().upper(), b'xabab'))
show('sub fn str bytes', lambda: B1.sub(lambda m: 'x', b'ab'))
show('sub fn args', lambda: P1.sub(lambda: 'x', 'ab'))
show('sub empty', lambda: (P1.sub('-', ''), B1.sub(b'-', b''), P1.subn('-', 'x'), PE.sub('-', ''), PE.subn('-', 'ab')))

class S(str):
    pass

class Bs(bytes):
    pass

show('str subclass', lambda: [type(x).__name__ for x in (
    P1.search(S('xab')).group(), P1.search(S('xab')).string, P1.sub('-', S('xab')),
    P1.sub('-', S('xyz')), P1.sub('', S('ab')), P1.sub(S('-'), 'xab'))])
show('str subclass split', lambda: [type(x).__name__ for x in P1.split(S('xaby')) + P1.findall(S('abab'))])
show('bytes subclass', lambda: [type(x).__name__ for x in (
    B1.search(Bs(b'xab')).group(), B1.sub(b'-', Bs(b'xab')), B1.sub(b'-', Bs(b'xy')),
    B1.match(Bs(b'ab')).group(), B1.split(Bs(b'xaby'))[0])])
b = b'ab'
show('bytes exact', lambda: (B1.match(b).group() is b, B1.sub(b'-', b'xy') == b'xy'))

# Other bytes-like objects: the buffer that getstring exports, and that
# the calls release.
mv = memoryview(b'xabyab')
show('mv match', lambda: B1.match(mv, 1))
show('mv search', lambda: B2.search(mv))
show('mv string', lambda: B2.search(mv).string is mv)
show('mv findall', lambda: B2.findall(mv))
show('mv split', lambda: B2.split(mv))
show('mv subn', lambda: B1.subn(b'-', mv))
show('mv subn fn', lambda: B1.subn(lambda m: m.group()[::-1], mv))
show('mv subn none', lambda: B1.subn(b'-', memoryview(b'xyz')))
show('mv subn empty', lambda: B1.subn(b'-', memoryview(b'')))
show('mv cast', lambda: B1.search(memoryview(b'xxab').cast('H')))
show('mv strided', lambda: B1.search(memoryview(b'aabbcc')[::2]))
show('mv str pattern', lambda: P1.search(mv))
m = B2.search(mv)
show('mv release', lambda: mv.release())
show('mv group after release', lambda: m.group(1))
show('mv released', lambda: B1.search(mv))
mv = memoryview(b'abab')
sc = B1.scanner(mv)
show('mv scanner', lambda: (sc.search().span(), sc.search().span()))
show('mv release with scanner', lambda: mv.release())
mv = memoryview(b'abab')
it = B1.finditer(mv)
show('mv finditer', lambda: [m.span() for m in it])
show('mv release after finditer', lambda: mv.release())
show('mv finditer after release', lambda: list(it))
sc = B1.scanner(b'xab')
show('bytes scanner', lambda: (sc.search().span(), sc.search(), sc.search(), sc.match()))
sc = B1.scanner(memoryview(b'xab'))
show('mv scanner failed match', lambda: (sc.match(), sc.search(), sc.match()))
sc = B1.scanner(memoryview(b'ababx'))
show('mv scanner match', lambda: (sc.match().span(), sc.match().span(), sc.match(), sc.search()))

class S2(str):
    __hash__ = None

class B2s(bytes):
    __hash__ = None

show('unhashable repl', lambda: (P2.sub(S2('<\\1>'), 'xab'), B2.sub(B2s(b'<\\1|\\g<n>>'), b'xab')))
show('unhashable literal', lambda: P2.sub(S2('-'), 'xab'))

# Matches.
m = P2.search('xab')
show('group', lambda: (m.group(), m.group(0), m.group(1), m.group('n'), m.group(0, 1, 'n'), m.group(2)))
show('group 3', lambda: m.group(3))
show('group -1', lambda: m.group(-1))
show('group zz', lambda: m.group('zz'))
show('group float', lambda: m.group(1.5))
show('group list', lambda: m.group([]))
show('group True', lambda: m.group(True))
show('group big', lambda: m.group(2**100))
show('group bigneg', lambda: m.group(-2**100))
show('group many bad', lambda: m.group(0, 7))
show('group kw', lambda: m.group(x=1))
show('getitem', lambda: (m[0], m[1], m['n'], m[False]))
show('getitem bad', lambda: m[5])
show('getitem list', lambda: m[[]])
show('getitem slice', lambda: m[0:1])
m1 = P1.search('ab')
show('group noindex', lambda: m1.group('n'))
show('group noindex list', lambda: m1.group([]))
show('start', lambda: (m.start(), m.start(1), m.start('n'), m.end(), m.end(1), m.end('n'), m.span(), m.span(1), m.span('n')))
show('start bad', lambda: m.start(7))
show('end bad', lambda: m.end('q'))
show('span bad', lambda: m.span(-1))
show('start many', lambda: m.start(1, 2))
show('span kw', lambda: m.span(group=1))
show('start None', lambda: m.start(None))
show('groups', lambda: (m.groups(), m.groups('d'), m.groups(default=0), m.groups(None)))
show('groups many', lambda: m.groups(1, 2))
show('groups kw', lambda: m.groups(x=1))
show('groupdict', lambda: (m.groupdict(), m.groupdict('d'), m.groupdict(default=[])))
show('groupdict none', lambda: m1.groupdict())
show('groupdict many', lambda: m.groupdict(1, 2))
show('expand', lambda: (m.expand('<\\1>'), m.expand(template='<\\1|\\g<n>>')))
show('expand missing', lambda: m.expand())
show('expand many', lambda: m.expand('a', 'b'))
show('attrs', lambda: (m.string, m.re is P2, m.pos, m.endpos, m.lastindex, m.lastgroup, m.regs, m.regs is m.regs))
mm = P2.search('xa')
show('unmatched', lambda: (mm.group(2), mm.groups(), mm.groupdict(), mm.span(2), mm.start('n'),
                           mm.lastindex, mm.lastgroup, mm.regs, mm.expand('<\\1|\\g<n>>')))
show('bool', lambda: bool(m))
show('len', lambda: len(m))
show('iter', lambda: list(m))
show('setitem', lambda: m.__setitem__(0, 1))
show('contains', lambda: 'a' in m)
show('repr', lambda: (repr(m), repr(mm), repr(B2.search(b'xab'))))
show('repr long', lambda: (repr(PL.match('x' * 100)), repr(BL.match(b'\xff' * 100)),
                           repr(PL.match('\u0100\U00010000' * 40)), repr(PL.match('\'"' * 30))))
mc = PC.match('b')
show('lastindex', lambda: (mc.lastindex, mc.lastgroup, PC.match('a').lastindex, P1.match('ab').lastindex))
mb = B2.search(b'xab')
show('bytes match', lambda: (mb.group(0, 1, 'n'), mb.groups(), mb.groupdict(), mb.expand(b'<\\1|\\g<n>>'), mb.string))

# Scanners and finditer.
sc = P1.scanner('xabab')
show('scanner', lambda: [sc.search(), sc.search(), sc.search(), sc.search(), sc.match()])
show('scanner args', lambda: sc.search(1))
show('scanner kw', lambda: sc.match(x=1))
show('scanner kw2', lambda: sc.search(**{}))
sc2 = P1.scanner('abxab', 1)
show('scanner match', lambda: [sc2.match(), sc2.search(), sc2.match()])
sc3 = PE.scanner('abx')
show('scanner empty', lambda: [sc3.search() for i in range(6)])
show('scanner pattern', lambda: sc.pattern is P1)
show('finditer type', lambda: type(P1.finditer('ab')).__name__)
it = P1.finditer('abab')
show('finditer next', lambda: (next(it), next(it)))
show('finditer stop', lambda: next(it))
show('finditer stop again', lambda: next(it))

# Templates: _sre.template and what re._compile_template returns.
T[P2, '\\5'] = ['<', 5, '>']
show('template index', lambda: P2.sub('\\5', 'xab'))
T[P1, '\\x'] = 42
show('template not', lambda: P1.sub('\\x', 'ab'))
show('template not expand', lambda: m1.expand('\\x'))
T[P1, '\\e'] = ['', 0, '']
show('template empty literals', lambda: P1.sub('\\e', 'xaby'))
T[P1, '\\m'] = ['a', 0, 'b', 0, 'c', 0, 'd', 0, 'e', 0, 'f']
show('template many', lambda: P1.subn('\\m', 'xabyab'))
T[P1, '\\M'] = ['a', 0, 'b', 0, 'c', 0, 'd', 0, 'e', 0]
show('template even', lambda: P1.sub('\\M', 'ab'))
T[B1, b'\\m'] = [b'a', 0, b'b', 0, b'c']
show('template bytes', lambda: B1.sub(b'\\m', b'xaby'))
T[B1, b'\\e'] = [b'', 0, b'']
show('template bytes empty', lambda: B1.sub(b'\\e', b'xaby'))
T[P2, '\\n'] = ['', 2, '']
show('template unmatched', lambda: P2.sub('\\n', 'xa xab'))
T[P1, '\\s'] = ['x', 0, 1]
show('template int literal', lambda: P1.sub('\\s', 'ab'))
T[P1, '\\k'] = ['k']
show('template literal', lambda: (P1.sub('\\k', 'xab'), m1.expand('\\k')))
show('_sre.template', lambda: [type(_sre.template(P1, x)).__name__ for x in (['a'], ['a', 0, 'b'], ['', 0, ''])])
show('template []', lambda: _sre.template(P1, []))
show('template even list', lambda: _sre.template(P1, ['a', 1]))
show('template neg', lambda: _sre.template(P1, ['a', -1, 'b']))
show('template str index', lambda: _sre.template(P1, ['a', 'x', 'b']))
show('template float index', lambda: _sre.template(P1, ['a', 1.0, 'b']))
show('template big index', lambda: _sre.template(P1, ['a', 2**63, 'b']))
show('template tuple', lambda: _sre.template(P1, ('a',)))
show('template one', lambda: _sre.template(P1))
show('template three', lambda: _sre.template(P1, ['a'], 1))
show('template kw', lambda: _sre.template(P1, template=['a']))
show('template list subclass', lambda: type(_sre.template(P1, type('L', (list,), {})(['a']))).__name__)
show('template None', lambda: type(_sre.template(None, ['a'])).__name__)

# _sre.compile.
c = list(P1_args[2])
show('compile ok', lambda: _sre.compile('ab', 32, c, 0, {}, ()).match('ab'))
show('compile kw', lambda: _sre.compile(pattern='ab', flags=32, code=c, groups=0, groupindex={}, indexgroup=()).pattern)
show('compile missing', lambda: _sre.compile('ab', 32, c))
show('compile code tuple', lambda: _sre.compile('ab', 32, tuple(c), 0, {}, ()))
show('compile code str', lambda: _sre.compile('ab', 32, c[:-1] + ['x'], 0, {}, ()))
show('compile code float', lambda: _sre.compile('ab', 32, c[:-1] + [1.0], 0, {}, ()))
show('compile code neg', lambda: _sre.compile('ab', 32, c[:-1] + [-1], 0, {}, ()))
show('compile code 2**32', lambda: _sre.compile('ab', 32, c[:-1] + [2**32], 0, {}, ()))
show('compile code 2**64', lambda: _sre.compile('ab', 32, c[:-1] + [2**64], 0, {}, ()))
show('compile code bool', lambda: _sre.compile('ab', 32, c[:-1] + [True], 0, {}, ()).match('ab'))
show('compile groupindex list', lambda: _sre.compile('ab', 32, c, 0, [], ()))
show('compile indexgroup list', lambda: _sre.compile('ab', 32, c, 0, {}, []))
show('compile flags float', lambda: _sre.compile('ab', 1.5, c, 0, {}, ()))
show('compile flags big', lambda: _sre.compile('ab', 2**40, c, 0, {}, ()))
show('compile groups str', lambda: _sre.compile('ab', 32, c, '0', {}, ()))
show('compile groups big', lambda: _sre.compile('ab', 32, c, 2**70, {}, ()))
show('compile groups neg', lambda: _sre.compile('ab', 32, c, -1, {}, ()))
show('compile pattern int', lambda: _sre.compile(1, 32, c, 0, {}, ()))
show('compile pattern bytes', lambda: _sre.compile(b'ab', 0, c, 0, {}, ()).match(b'ab'))
show('compile empty', lambda: _sre.compile('', 0, [], 0, {}, ()))
show('compile success', lambda: _sre.compile('', 0, [1], 0, {}, ()).match('abc'))
show('compile invalid', lambda: _sre.compile('', 0, [2], 0, {}, ()))
show('compile subclasses', lambda: _sre.compile('ab', 32, type('L', (list,), {})(c), 0, type('D', (dict,), {})(), type('U', (tuple,), {})()).match('ab'))
show('compile no indexgroup', lambda: _sre.compile(*P2_args[:5], ()).search('xab').lastgroup)
show('compile empty groupindex', lambda: (_sre.compile(*P2_args[:4], {}, P2_args[5]).search('xab').lastgroup, _sre.compile(*P2_args[:4], {}, P2_args[5]).groupindex))
PN = _sre.compile(None, 0, c, 0, {}, ())
show('None', lambda: (repr(PN), PN.pattern, PN.match('ab'), PN.match(b'ab'), PN.sub('-', 'xab'), PN.sub(b'-', b'xab')))
show('None hash', lambda: hash(PN) == hash(_sre.compile(None, 0, c, 0, {}, ())))

# Comparing, hashing and repr of patterns.
P1b = _sre.compile(*P1_args)
show('eq', lambda: (P1 == P1b, P1 != P1b, hash(P1) == hash(P1b), P1 == P2, P1 != P2, P1 == 1, P1 != 'x', P1 == B1))
show('lt', lambda: P1 < P1b)
show('hash', lambda: (hash(P1), hash(B1), hash(P2), hash(PN)))
show('eq flags', lambda: P1 == _sre.compile(P1_args[0], P1_args[1] | 2, *P1_args[2:]))
show('eq pattern', lambda: P1 == _sre.compile('zz', *P1_args[1:]))
show('eq groups', lambda: P1 == _sre.compile(P1_args[0], P1_args[1], P1_args[2], 5, {}, ()))
show('eq isbytes', lambda: P1 == _sre.compile(b'ab', *P1_args[1:]))
show('eq code', lambda: P1 == _sre.compile('ab', 32, [1], 0, {}, ()))
show('dict key', lambda: {P1: 1}[P1b])
show('repr flags', lambda: [repr(_sre.compile(P1_args[0], f, *P1_args[2:])) for f in
                            (0, 2, 32, 34, 256, 4, 1 << 20, 2|8|16|64|128, 32|256, 32|4, 4|256|32|1, -1, 2**31 - 1)])
show('repr bytes flags', lambda: [repr(_sre.compile(b'ab', f, *P1_args[2:])) for f in (0, 32, 2|4)])
show('repr long', lambda: repr(_sre.compile('a' * 300, 0, *P1_args[2:])))
show('repr long bytes', lambda: repr(_sre.compile(b'\xff' * 300, 0, *P1_args[2:])))
show('repr quote', lambda: repr(_sre.compile("'\"\n\u0100\U00010000", 0, *P1_args[2:])))
show('repr subclass', lambda: repr(_sre.compile(S('ab'), 32, *P1_args[2:])))
show('groupindex', lambda: (P2.groupindex, type(P2.groupindex).__name__, P1.groupindex, P2.groupindex is P2.groupindex))
show('groupindex set', lambda: P2.groupindex.__setitem__('x', 1))

# The case helpers.
show('ascii_iscased', lambda: [c for c in range(-1, 300) if _sre.ascii_iscased(c)])
show('unicode_iscased', lambda: sum(1 for c in range(0x20000) if _sre.unicode_iscased(c)))
show('unicode_iscased some', lambda: [_sre.unicode_iscased(c) for c in (-1, 0x130, 0x131, 0x1e9e, 0x10ffff, 0x110000, 2**31 - 1)])
show('ascii_tolower', lambda: [_sre.ascii_tolower(c) for c in range(-1, 260)])
show('unicode_tolower', lambda: [_sre.unicode_tolower(c) for c in (-1, 0x41, 0x130, 0x212a, 0x10400, 0x1e9e, 0x110000, 2**31 - 1)])
show('unicode_tolower sum', lambda: sum(_sre.unicode_tolower(c) for c in range(0x20000)))
show('tolower str', lambda: _sre.ascii_tolower('a'))
show('tolower big', lambda: _sre.ascii_tolower(2**40))
show('iscased float', lambda: _sre.unicode_iscased(1.0))
show('iscased none', lambda: _sre.unicode_iscased())
show('getcodesize args', lambda: _sre.getcodesize(1))
`

// sreLocaleDefs are the patterns of TestSreLocale.
const sreLocaleDefs = `[
    ('W', rb'(?L)\w', 0, []),
    ('NW', rb'(?L)\W', 0, []),
    ('CW', rb'(?L)[\w]', 0, []),
    ('CNW', rb'(?L)[^\W]', 0, []),
    ('IW', rb'(?Li)\w', 0, []),
    ('B', rb'(?L)\b', 0, []),
    ('NB', rb'(?L)\B', 0, []),
    ('IA', rb'(?Li)a', 0, []),
    ('IE9', rb'(?Li)\xe9', 0, []),
    ('IC9', rb'(?Li)\xc9', 0, []),
    ('I80', rb'(?Li)\x80', 0, []),
    ('IAZ', rb'(?Li)[a-z]', 0, []),
    ('IHI', rb'(?Li)[\x80-\xff]', 0, []),
    ('IHI2', rb'(?Li)[\xe0-\xfe]', 0, []),
    ('INA', rb'(?Li)[^a]', 0, []),
    ('INE9', rb'(?Li)[^\xe9]', 0, []),
    ('ICH', rb'(?Li)[ab\xe9\xc9]', 0, []),
    ('REF', rb'(?L)(.)(?i:\1)', 0, []),
    ('IREF', rb'(?Li)(.)\1', 0, []),
    ('NLIT', rb'(?Li)[^b]x', 0, []),
    ('ILIT2', rb'(?Li)ab', 0, []),
    ('XS', rb'(?Li)[a-z\xe9]', 0, []),
]`

// TestSreLocale compares the patterns with the LOCALE flag, which read
// the C library's LC_CTYPE locale (sre_ctype.go), in some locales.
func TestSreLocale(t *testing.T) {
	defs := sreGenerate(t, "defs", sreLocaleDefs)
	prog := srePrelude + defs + sreLocaleProgram
	for _, loc := range []string{"C", "POSIX", "en_US.UTF-8", "C.UTF-8", "UTF-8"} {
		t.Run(loc, func(t *testing.T) {
			checkSreProgram(t, prog, sreEnv("LC_ALL="+loc))
		})
	}
}

// sreLocaleProgram is the program of TestSreLocale, which follows the
// definitions of sreLocaleDefs.
const sreLocaleProgram = `
def chars(p, prefix=b'', pos=0):
    return [c for c in range(256) if p.match(prefix + bytes([c]), pos)]

for name in NAMES:
    p = globals()[name]
    if name in ('B', 'NB'):
        print(name, chars(p, b'a', 1), chars(p, b'\xe9', 1), chars(p, b'_', 1))
    elif name in ('REF', 'IREF'):
        for x in (0x41, 0x61, 0x80, 0xc9, 0xe9, 0xff):
            print(name, x, [c for c in range(256) if p.match(bytes([x, c]))])
    elif name == 'NLIT':
        print(name, [c for c in range(256) if p.match(bytes([c]) + b'x')])
    elif name == 'XS':
        xs = _sre.compile('', XS_args[1], XS_args[2], XS_args[3], {}, ())
        print(name, chars(p), [c for c in (0x41, 0x61, 0xc9, 0xe9, 0x100, 0x130, 0x212a, 0x10000) if xs.match(chr(c))])
    else:
        print(name, chars(p))
    show(name + ' findall', lambda: p.findall(bytes(range(256)))[:20])
`

// sreValidateDefs are the patterns whose codes TestSreValidate changes.
const sreValidateDefs = `[
    ('V0', 'abc', 0, []),
    ('V1', 'a|b|cd', 0, []),
    ('V2', '(a)(b)?', 0, []),
    ('V3', 'a*', 0, []),
    ('V4', 'a*?b', 0, []),
    ('V5', 'a*+b', 0, []),
    ('V6', '(?:ab)*c', 0, []),
    ('V7', '(?:ab)*?c', 0, []),
    ('V8', '(?:ab)*+c', 0, []),
    ('V9', '(?>ab|a)c', 0, []),
    ('V10', '[abc]x', 0, []),
    ('V11', '[^a-z0-9]', 0, []),
    ('V12', '(?i)[a-z]', 0, []),
    ('V13', '[\u0100-\u0200\u4e00]', 0, []),
    ('V14', '[' + ''.join(chr(c) for c in range(0x100, 0x400, 7)) + ']', 0, []),
    # (Not \S: its category, 13, then FAILURE look like an IN of skip
    # 0 to crashes() in sreValidateProgram; V39 has the ASCII \S.)
    ('V15', r'\d\s\w\D\W', 0, []),
    ('V16', r'(?a)\w\b', 0, []),
    ('V17', r'\b\B\A\Z^$', 0, []),
    ('V18', '(?m)^a$', 0, []),
    ('V19', '(?s).x.', 0, []),
    ('V20', r'(a)\1', 0, []),
    ('V21', r'(?i)(a)\1', 0, []),
    ('V22', '(?P<n>a)(?(n)b|c)', 0, []),
    ('V23', '(a)?(?(1)b)', 0, []),
    ('V24', '(?=a)(?!b)(?<=c)(?<!d)', 0, []),
    ('V25', 'abcabd', 0, []),
    ('V26', '(?i)abc', 0, []),
    ('V27', '[ab]c', 0, []),
    ('V28', 'a{2,5}', 0, []),
    ('V29', '(?:a|b){3,}', 0, []),
    ('V30', 'x(?:a|bc|def)y', 0, []),
    ('V31', rb'(?L)\w\b', 0, []),
    ('V32', rb'(?Li)a[b-d](.)\1', 0, []),
    ('V33', '(?i)\u212a', 0, []),
    ('V34', '(?i)[k\u017f]', 0, []),
    ('V35', '(a)(?:b|(c))*', 0, []),
    ('V36', '(?:(a)|b)++', 0, []),
    ('V37', '(?i)[^\u0100-\u0200]', 0, []),
    ('V38', '[\U00010000-\U00010100]', 0, []),
    ('V39', r'(?a)\S\s', 0, []),
]`

// TestSreValidate compares the validation of codes (_validate) that
// differ from those that re._compiler makes in one word, in their length
// or in the number of groups.
func TestSreValidate(t *testing.T) {
	defs := sreGenerate(t, "defs", sreValidateDefs)
	checkSreProgram(t, srePrelude+defs+sreValidateProgram, sreEnv())
}

// sreValidateProgram is the program of TestSreValidate, which follows the
// definitions of sreValidateDefs.
const sreValidateProgram = `
IN_OPS = (13, 31, 35, 39)

def crashes(code):
    # CPython's validator reads far past the code of an IN whose skip is 0
    # or 1, where it crashes and orochi panics (see sre.go), and past the
    # code of an INFO with a prefix whose skip points before it: leave out
    # the codes where it could read them.
    for i in range(len(code) - 1):
        if code[i] in IN_OPS and code[i + 1] < 2:
            return True
        if code[i] == 14 and i + 5 < len(code) and code[i + 2] in (1, 3) and code[i + 5] > len(code):
            return True
    return False

def check(args):
    pattern, flags, code, groups, groupindex, indexgroup = args
    out = []
    def one(c, g=groups):
        if crashes(c):
            out.append('x')
            return
        try:
            _sre.compile(pattern, flags, c, g, groupindex, indexgroup)
        except Exception as e:
            out.append(type(e).__name__[0])
        else:
            out.append('.')
    one(code)
    for i, w in enumerate(code):
        for v in (0, 1, 2, 3, 4, w - 1, w + 1, w + 2, w + 7, w * 2, len(code), len(code) - i, 0x7fffffff, 0xffffffff):
            if v == w or v < 0:
                continue
            c = list(code)
            c[i] = v
            one(c)
    for k in range(len(code)):
        one(code[:k] + [1])
        one(code[:k] + code[k + 1:])
    for g in (groups - 1, groups + 1, -1, 0, 0x3fffffff, 0x40000000):
        one(code, g)
    return ''.join(out)

for name in NAMES:
    print(name, check(globals()[name + '_args']))
`
