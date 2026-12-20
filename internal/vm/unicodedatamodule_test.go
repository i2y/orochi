package vm

// Tests of unicodedatamodule.go: Python programs that use the unicodedata
// module run with orochi and with CPython 3.15, whose outputs must be the
// same, for the module (Unicode 17.0.0) and for ucd_3_2_0; the
// NormalizationTest-3.2.0.txt of CPython's test suite against ucd_3_2_0;
// and the C API of the _ucnhash_CAPI capsule.

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/pyunicode"
)

// unicodedataStartupImports reports whether the start-up installs the
// import system, so that a program run by runOrochi imports unicodedata.
var unicodedataStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import unicodedata\n")
	return status == 0
})

// checkUnicodedataProgram runs src, which imports unicodedata, with
// orochi and with CPython 3.15 and fails the test when their standard
// output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the module that PyInit_unicodedata makes in
// sys.modules, and runs src as the -c command runs it; once the start-up
// imports it, the test is checkSameAsCPython's.
func checkUnicodedataProgram(t *testing.T, src string) {
	t.Helper()
	if unicodedataStartupImports() {
		checkSameAsCPython315(t, src)
		return
	}
	wantOut, wantErr, _ := runCPython315Full(t, src)
	gotOut, gotErr := runUnicodedataProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runUnicodedataProgram runs src in the __main__ module of a new
// interpreter whose sys.modules has unicodedata (see
// checkUnicodedataProgram), and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runUnicodedataProgram(t *testing.T, src string) (string, string) {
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
		mod := PyInit_unicodedata(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "unicodedata", mod) < 0 {
			failure = "module unicodedata: " + formatExceptionForPanic(ts)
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

// TestUnicodedataInittab checks that unicodedata is in the table of
// built-in modules, which its init function adds it to.
func TestUnicodedataInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "unicodedata" && e.initfunc != nil {
			return
		}
	}
	t.Error("unicodedata is not in PyImport_Inittab")
}

// unicodedataDatabases are the databases that the programs check: the
// module's functions (the current version, self being the module) and the
// methods of ucd_3_2_0.
var unicodedataDatabases = []struct{ name, expr string }{
	{"unicodedata", "unicodedata"},
	{"ucd_3_2_0", "unicodedata.ucd_3_2_0"},
}

// checkUnicodedataDatabases runs src for each database in a subtest of
// its own, with @DB@ in src replaced by the database's expression.
func checkUnicodedataDatabases(t *testing.T, src string) {
	t.Helper()
	for _, db := range unicodedataDatabases {
		t.Run(db.name, func(t *testing.T) {
			checkUnicodedataProgram(t, strings.ReplaceAll(src, "@DB@", db.expr))
		})
	}
}

// unicodedataPropertiesProgram prints, for each property function, the
// code points where its value changes, with the value, over all code
// points.
const unicodedataPropertiesProgram = `
import unicodedata
db = @DB@
N = 0x110000
chars = [chr(i) for i in range(N)]
nones = [None] * N

def runs(label, values):
    out = []
    last = None
    i = 0
    for v in values:
        if i == 0 or v != last:
            out.append('%x %a' % (i, v))
            last = v
        i += 1
    print(label, len(out))
    print('\n'.join(out))

runs('decimal', map(db.decimal, chars, nones))
runs('digit', map(db.digit, chars, nones))
runs('numeric', map(db.numeric, chars, nones))
runs('category', map(db.category, chars))
runs('bidirectional', map(db.bidirectional, chars))
runs('combining', map(db.combining, chars))
runs('east_asian_width', map(db.east_asian_width, chars))
runs('mirrored', map(db.mirrored, chars))
runs('decomposition', map(db.decomposition, chars))
`

// TestUnicodedataProperties checks decimal, digit, numeric, category,
// bidirectional, combining, east_asian_width, mirrored and decomposition
// over all code points.
func TestUnicodedataProperties(t *testing.T) {
	checkUnicodedataDatabases(t, unicodedataPropertiesProgram)
}

// unicodedataBreakPropertiesProgram prints, for each property that
// unicodedata added in 3.15, the code points where its value changes,
// with the value, over all code points.
const unicodedataBreakPropertiesProgram = `
import unicodedata
db = unicodedata
N = 0x110000
chars = [chr(i) for i in range(N)]

def runs(label, values):
    out = []
    last = None
    i = 0
    for v in values:
        if i == 0 or v != last:
            out.append('%x %a' % (i, v))
            last = v
        i += 1
    print(label, len(out))
    print('\n'.join(out))

runs('isxidstart', map(db.isxidstart, chars))
runs('isxidcontinue', map(db.isxidcontinue, chars))
runs('block', map(db.block, chars))
runs('grapheme_cluster_break', map(db.grapheme_cluster_break, chars))
runs('indic_conjunct_break', map(db.indic_conjunct_break, chars))
runs('extended_pictographic', map(db.extended_pictographic, chars))
`

// TestUnicodedataBreakProperties checks isxidstart, isxidcontinue, block,
// grapheme_cluster_break, indic_conjunct_break and extended_pictographic
// over all code points.
func TestUnicodedataBreakProperties(t *testing.T) {
	checkUnicodedataProgram(t, unicodedataBreakPropertiesProgram)
}

// unicodedataIterGraphemesProgram prints the segments of strings that
// exercise the grapheme-cluster rules: CR and LF, controls, Hangul jamo,
// prepend, extend, spacing marks, ZWJ and extended pictographs, regional
// indicators, Indic conjuncts, slices, and deterministic mixtures of them.
const unicodedataIterGraphemesProgram = `
import unicodedata

def segments(s, *args):
    return [(x.start, x.end, str(x)) for x in unicodedata.iter_graphemes(s, *args)]

def show(s, *args):
    print(ascii(s), ascii(segments(s, *args)))

C = chr
cases = [
    '', 'a', 'ab', '\r', '\n', '\r\n', '\r\na', 'a\rb', 'a\nb', '\x07a\x07',
    '\u1100', '\u1100\u1161', '\u1100\u1161\u11a8', '\u1100\uac00', '\u1100\uac01',
    '\uac00\u1161', '\uac00\u11a8', '\uac01\u11a8', '\u1100\u1100', '\u1161\u1161', '\u11a8\u11a8',
    'a\u0300', 'a\u0300\u0301', 'a\u200d', 'a\u0903', '\u0600a', '\u0600\u0600a',
    '\U0001f600', '\U0001f600\u200d\U0001f466', '\U0001f600\ufe0f\u200d\U0001f466',
    '\U0001f600\u200d\u0300\U0001f466', '\U0001f600\u200d\U0001f466\u200d\U0001f48b',
    '❤\ufe0f\u200d\U0001f48b', '\U0001f600\U0001f3fb', '\U0001f600z\U0001f466',
    '\U0001f1fa', '\U0001f1fa\U0001f1f8', '\U0001f1fa\U0001f1f8\U0001f1e8',
    '\U0001f1fa\U0001f1f8\U0001f1e8\U0001f1e6', '\U0001f1fa\U0001f1f8x\U0001f1e8\U0001f1e6',
    '\u0915\u094d\u0915', '\u0915\u094d\u0937', '\u0915\u094d\u200d\u0915',
    '\u0915\u093e\u0915', '\u0915\u094d\u094d\u0915', '\u0915\u0300\u094d\u0915',
    '\u0915\u094d\u0300\u0915', '\u0915\u094d\u0915\u094d\u0915', 'x\u0915\u094d\u0915y',
    'a' + C(0xd800) + 'b', C(0x10ffff), C(0xe000) + '\u0300',
]
for s in cases:
    show(s)
for args in ((0,), (1,), (-1,), (-99,), (0, 0), (0, 1), (0, -1), (1, 2), (2, 0), (99,), (0, 99), (-99, -99)):
    show('abcdef', *args)

pool = [0x61, 0x20, 0x300, 0x200d, 0x1f600, 0x1f466, 0xfe0f, 0x1f3fb,
        0x1f1fa, 0x1f1f8, 0x1100, 0x1161, 0x11a8, 0xac00, 0xac01,
        0x0d, 0x0a, 0x07, 0x600, 0x903, 0x915, 0x94d, 0x93e, 0xd800]
# The high bits of the generator: its low bits repeat with short periods.
x = 1
def rand(n):
    global x
    x = (1103515245 * x + 12345) & 0x7fffffff
    return (x >> 16) % n
for k in range(400):
    show(''.join([chr(pool[rand(len(pool))]) for i in range(1 + rand(40))]))
`

// TestUnicodedataIterGraphemes checks iter_graphemes and the text and
// positions of its Segment objects.
func TestUnicodedataIterGraphemes(t *testing.T) {
	checkUnicodedataProgram(t, unicodedataIterGraphemesProgram)
}

// unicodedataNewFunctionsProgram prints the errors of the functions that
// unicodedata added in 3.15, the conversion of iter_graphemes' slice
// indices, and the behavior of the iterator and Segment objects.
const unicodedataNewFunctionsProgram = `
import unicodedata, sys

def show(label, f):
    try:
        print(label, ascii(f()))
    except Exception as e:
        print(label, type(e).__name__, ascii(str(e)))

for name in ('isxidstart', 'isxidcontinue', 'block', 'grapheme_cluster_break',
             'indic_conjunct_break', 'extended_pictographic'):
    f = getattr(unicodedata, name)
    for arg in ('', 'ab', 1, None):
        show(name + ' ' + ascii(arg), lambda f=f, arg=arg: f(arg))
    show(name + ' two', lambda f=f: f('a', 'x'))

for args in ((), ('ab', 0.0), ('ab', None), (1,), ('ab', 0, 2, 3),
             ('ab', 0, sys.maxsize + 1), ('ab', 0, -sys.maxsize - 1)):
    show('iter' + ascii(args), lambda args=args: list(unicodedata.iter_graphemes(*args)))
show('keyword unistr', lambda: unicodedata.iter_graphemes(unistr='a'))
show('keyword start', lambda: unicodedata.iter_graphemes('a', start=0))

class I:
    def __index__(self):
        return 1
class Bad:
    def __index__(self):
        # Raises rather than returning a non-int: the message for a
        # non-int comes from abstract.c, which 3.15 changed.
        raise ValueError('boom')
show('index objects', lambda: [(x.start, x.end) for x in unicodedata.iter_graphemes('abc', I(), I())])
show('bad index', lambda: list(unicodedata.iter_graphemes('abc', Bad())))

it = unicodedata.iter_graphemes('abc')
print('iter self', iter(it) is it, type(it).__name__, type(it).__module__)
first = next(it)
print('first before rest', type(first).__name__, type(first).__module__, repr(first), str(first), first.start, first.end)
rest = list(it)
print('rest', [(x.start, x.end, str(x)) for x in rest])
print('first after rest', repr(first), str(first), first.start, first.end)
print('exhausted', list(it))
s = first
show('set start', lambda: setattr(s, 'start', 4))
show('del start', lambda: delattr(s, 'start'))
show('missing attribute', lambda: s.missing)
show('len segment', lambda: len(s))
show('iter segment', lambda: list(s))
show('type instantiation', lambda: type(s)())
show('iterator instantiation', lambda: type(it)())
print('identity', s == s, s != s, s == object(), s is s)
print('ucd module-only', [hasattr(unicodedata.ucd_3_2_0, name) for name in
    ('isxidstart', 'isxidcontinue', 'block', 'grapheme_cluster_break',
     'indic_conjunct_break', 'extended_pictographic', 'iter_graphemes')])
`

// TestUnicodedataNewFunctions checks the argument handling and object
// behavior of the functions that unicodedata added in 3.15.
func TestUnicodedataNewFunctions(t *testing.T) {
	checkUnicodedataProgram(t, unicodedataNewFunctionsProgram)
}

// unicodedataNamesProgram prints the name of every code point that has
// one (the CJK unified ideographs, whose names are their code points, only
// counted when their names are those), and looks each name up again, also
// in lower case and as bytes, printing what does not give the code point
// back.
const unicodedataNamesProgram = `
import unicodedata
db = @DB@
out = []
named = cjk = 0
for i in range(0x110000):
    c = chr(i)
    name = db.name(c, None)
    if name is None:
        continue
    named += 1
    if name == 'CJK UNIFIED IDEOGRAPH-%X' % i:
        cjk += 1
    else:
        out.append('%x %s' % (i, name))
    for key in (name, name.lower(), name.encode('ascii')):
        try:
            found = db.lookup(key)
        except KeyError as e:
            out.append('lookup(%a): KeyError %a' % (key, str(e)))
            continue
        if found != c:
            out.append('lookup(%a) = %a' % (key, found))
print(named, 'names,', cjk, 'CJK unified ideographs')
print('\n'.join(out))
`

// TestUnicodedataNames checks name and lookup for every code point.
func TestUnicodedataNames(t *testing.T) {
	checkUnicodedataDatabases(t, unicodedataNamesProgram)
}

// unicodedataAliasNames returns the names of the name aliases and of the
// named sequences, in the order of the code points of the private use
// area that the name database gives them: CPython's namereplace error
// handler writes them, as it asks the capsule's getname for names with
// with_alias_and_seq.
func unicodedataAliasNames(t *testing.T) []string {
	t.Helper()
	out := runCPython315(t, `
for cp in range(0xF0000, 0xF0400):
    b = chr(cp).encode('ascii', 'namereplace')
    if b.startswith(b'\\N{'):
        print('%x %s' % (cp, b[3:-1].decode('ascii')))
`)
	var names []string
	for line := range strings.Lines(out) {
		_, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		names = append(names, name)
	}
	if len(names) != pyunicode.Aliases_end-pyunicode.Aliases_start+pyunicode.Named_sequences_end-pyunicode.Named_sequences_start {
		t.Fatalf("CPython gives %d aliases and named sequences:\n%s", len(names), out)
	}
	return names
}

// TestUnicodedataAliases looks up the name aliases and the named
// sequences, which ucd_3_2_0 does not have, in upper and lower case.
func TestUnicodedataAliases(t *testing.T) {
	var b strings.Builder
	b.WriteString("import unicodedata\nnames = [\n")
	for _, name := range unicodedataAliasNames(t) {
		fmt.Fprintf(&b, "    '%s',\n", name)
	}
	b.WriteString(`]
for name in names:
    for label, db in (('unicodedata', unicodedata), ('ucd_3_2_0', unicodedata.ucd_3_2_0)):
        for key in (name, name.lower(), name.encode('ascii')):
            try:
                print(label, ascii(key), ascii(db.lookup(key)))
            except KeyError as e:
                print(label, ascii(key), 'KeyError', ascii(str(e)))
`)
	checkUnicodedataProgram(t, b.String())
}

// unicodedataNormalizeProgram prints the four normal forms of strings,
// and whether the strings are in them: each code point alone, the
// canonical decompositions with combining marks of several classes around
// and inside them, Hangul syllables and jamo, pseudo-random strings of
// characters that compose, decompose, block or reorder, and runs of
// combining marks long enough for the counting sort of the canonical
// ordering.
const unicodedataNormalizeProgram = `
import unicodedata
db = @DB@
forms = ('NFC', 'NFD', 'NFKC', 'NFKD')

def show(s):
    r = [db.normalize(f, s) for f in forms]
    n = [db.is_normalized(f, s) for f in forms]
    return '%a %a %s' % (s, r, ''.join(['01'[b] for b in n]))

cps = (list(range(0x40000)) + list(range(0x40000, 0xE0000, 0x101)) +
       list(range(0xE0000, 0xE1000)) + list(range(0xE1000, 0x110000, 0x101)))
chars = [chr(i) for i in cps]
for f in forms:
    fs = [f] * len(chars)
    out = []
    for c, r, ok in zip(chars, map(db.normalize, fs, chars), map(db.is_normalized, fs, chars)):
        if r != c or not ok:
            out.append('%x %a %s' % (ord(c), r, ok))
    print(f, len(out))
    print('\n'.join(out))

marks = [chr(c) for c in (0x300, 0x308, 0x31B, 0x323, 0x327, 0x334, 0x345,
                          0x5B0, 0x94D, 0x3099, 0x1D165, 0x20D2)]
out = []
for i in range(0x30000):
    if 0xAC00 <= i < 0xD7A4:
        continue
    d = unicodedata.decomposition(chr(i))
    if not d or d[0] == '<':
        continue
    parts = ''.join([chr(int(h, 16)) for h in d.split()])
    out.append(show(chr(i)))
    out.append(show(parts))
    for m in marks:
        out.append(show(parts + m))
        out.append(show(parts[0] + m + parts[1:]))
print('decompositions', len(out))
print('\n'.join(out))

L = [chr(c) for c in (0x10FF, 0x1100, 0x1101, 0x1112, 0x1113)]
V = [chr(c) for c in (0x1160, 0x1161, 0x1162, 0x1175, 0x1176)]
T = [chr(c) for c in (0x11A6, 0x11A7, 0x11A8, 0x11A9, 0x11C2, 0x11C3)]
out = []
for l in L:
    for v in V:
        out.append(show(l + v))
        for t in T:
            out.append(show(l + v + t))
            out.append(show(l + v + t + v))
for i in range(0xAC00, 0xD7A4, 7):
    c = chr(i)
    out.append(show(c))
    for t in T:
        out.append(show(c + t))
        out.append(show(c + '̀' + t))
print('hangul', len(out))
print('\n'.join(out))

x = 1
def rand(n):
    global x
    x = (x * 1103515245 + 12345) & 0x7fffffff
    return (x >> 16) % n

pool = [chr(c) for c in (
    0x41, 0x61, 0x43, 0x45, 0x55, 0x20, 0xA8, 0xC0, 0xC5, 0xE9, 0x3A5, 0x3B1,
    0x3D2, 0x420, 0x5D0, 0x5E9, 0x627, 0x644, 0x64A, 0x915, 0x928, 0x930,
    0xB47, 0xB3E, 0xBC6, 0xBBE, 0xDD9, 0xDCF, 0x1025, 0x102E, 0x1100, 0x1112,
    0x1113, 0x1161, 0x1175, 0x1176, 0x11A7, 0x11A8, 0x11C2, 0x11C3, 0x1B05,
    0x1B35, 0x1E0A, 0x1E0B, 0x1E9B, 0x1EA0, 0x1F71, 0x1FED, 0x2126, 0x212B,
    0x2460, 0x2ADC, 0x3200, 0x320E, 0x30AB, 0x30CF, 0x3099, 0x309A, 0x958,
    0xAC00, 0xAC01, 0xD7A3, 0xF900, 0xFB01, 0xFB2C, 0xFDFA, 0xFE89, 0xFF76,
    0xFF9E, 0x300, 0x301, 0x302, 0x308, 0x30A, 0x30C, 0x313, 0x314, 0x323,
    0x327, 0x31B, 0x334, 0x338, 0x340, 0x341, 0x343, 0x344, 0x345, 0x5B0,
    0x5BC, 0x5C1, 0x5C2, 0x653, 0x654, 0x655, 0x93C, 0x94D, 0x9BC, 0xE38,
    0xE48, 0xF71, 0xF72, 0xF73, 0xF75, 0xF81, 0x1D15E, 0x1D165, 0x1D16E,
    0x1D1BC, 0x1109A, 0x11099, 0x110BA, 0x11935, 0x11930, 0x2F800, 0x1F213,
    0x16FF0, 0x1E94A, 0x9F, 0x10FFFF, 0xD800, 0xDC00)]
out = []
for k in range(6000):
    s = ''.join([pool[rand(len(pool))] for j in range(1 + rand(12))])
    out.append(show(s))
print('random', len(out))
print('\n'.join(out))

runmarks = [chr(c) for c in (0x300, 0x301, 0x308, 0x316, 0x31B, 0x323, 0x327,
                             0x334, 0x345, 0x5B0, 0x5C1, 0x5C2, 0x94D, 0xF71,
                             0xF72, 0xF74, 0x3099, 0x1D165, 0x1D16E, 0x20D2,
                             0x302A, 0x302E)]
bases = ['a', 'A', 'C', 'u', 'α', 'ا', 'ᄀ', 'क', 'ཀ', '']
out = []
for k in range(400):
    s = bases[rand(len(bases))] + ''.join([runmarks[rand(len(runmarks))] for j in range(15 + rand(50))])
    out.append(show(s))
for n in (9, 10, 19, 20, 21, 32, 40):
    out.append(show('a' + '̧̀' * n))
    out.append(show('a' + '̧' * n + '̀' * n))
    out.append(show('a' + '̧̀' * n + 'b' + '̧̀' * n))
print('runs', len(out))
print('\n'.join(out))
`

// TestUnicodedataNormalize checks normalize and is_normalized on strings
// made for them (the NormalizationTest.txt of Unicode 17.0.0 is not in
// CPython's source tree; see also TestUnicodedataNormalizationTest320).
func TestUnicodedataNormalize(t *testing.T) {
	checkUnicodedataDatabases(t, unicodedataNormalizeProgram)
}

// TestUnicodedataNormalizationTest320 runs the NormalizationTest-3.2.0.txt
// of CPython's Lib/test against ucd_3_2_0 as test_unicodedata's
// run_normalization_tests does: the invariants of the five columns of
// each line, is_normalized of the normal forms, and every code point that
// part 1 does not list unchanged by the four forms.
func TestUnicodedataNormalizationTest320(t *testing.T) {
	f, err := os.Open(filepath.Join(testLibDir(), "test", "NormalizationTest-3.2.0.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ts := newInitializedThreadState(t)
	mod := mustOK(t, ts, PyInit_unicodedata(ts))
	ucd := mustOK(t, ts, PyObject_GetAttrString(ts, mod, "ucd_3_2_0"))
	forms := map[string]Value{}
	for _, form := range []string{"NFC", "NFD", "NFKC", "NFKD"} {
		forms[form] = PyUnicode_FromString(form)
	}
	normalize := func(form string, s Value) Value {
		return mustOK(t, ts, unicodedata_UCD_normalize(ts, ucd, []Value{forms[form], s}))
	}
	isNormalized := func(form string, s Value) bool {
		return Is(mustOK(t, ts, unicodedata_UCD_is_normalized(ts, ucd, []Value{forms[form], s})), Py_True)
	}
	equal := func(a, b Value) bool { return PyUnicode_Compare(ts, a, b) == 0 }

	part := ""
	part1 := map[rune]bool{}
	lines, failures := 0, 0
	fail := func(format string, args ...any) {
		failures++
		if failures <= 20 {
			t.Errorf(format, args...)
		}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "@Part") {
			part = strings.Fields(line)[0]
			continue
		}
		fields := strings.Split(line, ";")
		var c [5]Value
		var first rune
		for i := range c {
			var units []uint32
			for _, h := range strings.Fields(fields[i]) {
				n, err := strconv.ParseUint(h, 16, 32)
				if err != nil {
					t.Fatalf("%s: %v", line, err)
				}
				units = append(units, uint32(n))
			}
			if i == 0 {
				first = rune(units[0])
			}
			c[i] = mustOK(t, ts, PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, units))
		}
		lines++
		c1, c2, c3, c4, c5 := c[0], c[1], c[2], c[3], c[4]
		for _, check := range []struct {
			form  string
			want  Value
			cases []Value
		}{
			{"NFC", c2, []Value{c1, c2, c3}},
			{"NFC", c4, []Value{c4, c5}},
			{"NFD", c3, []Value{c1, c2, c3}},
			{"NFD", c5, []Value{c4, c5}},
			{"NFKC", c4, []Value{c1, c2, c3, c4, c5}},
			{"NFKD", c5, []Value{c1, c2, c3, c4, c5}},
		} {
			for i, s := range check.cases {
				if got := normalize(check.form, s); !equal(got, check.want) {
					fail("%s: %s(column %d) = %s, want %s", line, check.form, i+1, reprOf(t, ts, got), reprOf(t, ts, check.want))
				}
			}
		}
		for _, check := range []struct {
			form string
			s    Value
		}{{"NFC", c2}, {"NFC", c4}, {"NFD", c3}, {"NFD", c5}, {"NFKC", c4}, {"NFKD", c5}} {
			if !isNormalized(check.form, check.s) {
				fail("%s: is_normalized(%s, %s) is False", line, check.form, reprOf(t, ts, check.s))
			}
		}
		if part == "@Part1" {
			part1[first] = true
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if lines < 16000 || len(part1) < 13000 {
		t.Fatalf("read %d lines, %d code points of part 1", lines, len(part1))
	}
	for cp := rune(0); cp < 0x110000; cp++ {
		if part1[cp] {
			continue
		}
		x := PyUnicode_FromOrdinal(ts, cp)
		for _, form := range []string{"NFC", "NFD", "NFKC", "NFKD"} {
			if got := normalize(form, x); !equal(got, x) {
				fail("%s(U+%04X) = %s", form, cp, reprOf(t, ts, got))
			}
		}
	}
	if failures > 20 {
		t.Errorf("%d failures in all", failures)
	}
}

// unicodedataCasesProgram prints what the test methods of CPython's
// Lib/test/test_unicodedata.py check (with the checks of
// UnicodeFunctionsTest made for both databases, as its subclass
// Unicode_3_2_0_FunctionsTest makes them), and more cases of the
// functions.
const unicodedataCasesProgram = `
import unicodedata
db = @DB@

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
    else:
        print(label, '->', ascii(r))

for c in ('\0', '\n', '\x1F', '\x7F', '\x9F', '￾', '￿', '\U0010FFFF',
          ' ', '1', 'A', '\xA0', 'ȡ', '㐀', '䶿', '一', '龥',
          '鿿', '가', '각', '퓛', '힣', '힤', '豈',
          '頻', 'ﯹ', '\U00013460', '\U000143FA', '\U00017000',
          '\U000187F7', '\U00018B00', '\U00018CD5', '\U00018CFF', '\U00018D00',
          '\U0001B170', '\U0001B2FB', '\U0001FBA8', '\U00020000', '\U0002A6D6',
          '\U0002A6DF', '\U0002FA1D', '\U000323AF', '\U0003134A', '\U00031350',
          '\U0003347F', '', '\U000F0000', '\U000F0200', '\U00100000',
          '\ud800', '\udfff', 'ᄀ', 'ᆧ', '༺', 'ʹ', '¼',
          'Ϲ', '∁', '⦡', '⑨', '⅛', '垓', '৶',
          '\U0001D7FD', '\U0001fbf9', '\U00016ac9', '\U0001e4f9', '\U0001012A',
          '߀', '꘧', '୲', '\U0001ed3c', '\xb2', '፩', '⃡',
          '͐', '\U0001e94a', 'ᪿ', '\U00016ff1', '఼', '\U0001e2ae',
          '\U00010efd', 'ࢗ', '≭', '⹜', '\U0001d7c3', 'ꭩ',
          '\U00011938', 'ꟲ', '\U000107ba', '\U0001e06d', '\U0001CCD6',
          '԰', '໏', '჆', '⃼', '꫊', '\U000107bd',
          '\U000115f2', '\U0002A6E0', '\U0002FA20', '\U0003134B', '\U0003FFFD',
          '﩮', '﫚', '', '\U000FFFEE', '\U0010FFF0', 'ᅚ',
          '⌚', '☔', '\U0001f19a', '\U0001f991', '\U0001f9c0',
          '㋿', '\U0001fa95', 'ㆻ', '鿽', '\U0002b738', '☰',
          '\U0001FAE9', '\x1e', '\x20', '좔', 'ｦ', '？', '‐',
          '+', '؝', 'ೳ', '\U0001fbef', '୕', '\U000e01ef'):
    print('%x' % ord(c), ascii([
        db.name(c, None), db.decimal(c, None), db.digit(c, None),
        db.numeric(c, None), db.category(c), db.bidirectional(c),
        db.combining(c), db.east_asian_width(c), db.mirrored(c),
        db.decomposition(c)]))
show('name 42', lambda: db.name('\U0010FFFF', 42))
show('decimal default', lambda: db.decimal('x', 'default'))
show('digit default', lambda: db.digit('x', []))
show('numeric default', lambda: db.numeric('x', 1.5))
show('numeric 1e20', lambda: db.numeric('垓', None))
show('numeric 3/16', lambda: db.numeric('৶'))

for name in ("LATIN SMLL LETR A", "OPEN HANDS SIGHS", "DREGS", "HANDBUG",
             "MODIFIER LETTER CYRILLIC SMALL QUESTION MARK", "???",
             "CJK UNIFIED IDEOGRAPH-03400", "CJK UNIFIED IDEOGRAPH-020000",
             "CJK UNIFIED IDEOGRAPH-33FF", "CJK UNIFIED IDEOGRAPH-F900",
             "CJK UNIFIED IDEOGRAPH-13460", "CJK UNIFIED IDEOGRAPH-17000",
             "CJK UNIFIED IDEOGRAPH-18B00", "CJK UNIFIED IDEOGRAPH-1B170",
             "CJK COMPATIBILITY IDEOGRAPH-3400", "TANGUT IDEOGRAPH-3400",
             "HANGUL SYLLABLE AC00", "GOTHIC LETTER FAIHU",
             "CJK UNIFIED IDEOGRAPH-4E00", "cjk unified ideograph-4e00",
             "CJK UNIFIED IDEOGRAPH-4e00", "CJK UNIFIED IDEOGRAPH-4E0",
             "CJK UNIFIED IDEOGRAPH-4E000", "CJK UNIFIED IDEOGRAPH-2A6D6",
             "CJK UNIFIED IDEOGRAPH-2A6DF", "CJK UNIFIED IDEOGRAPH-323AF",
             "CJK UNIFIED IDEOGRAPH-3134A", "CJK UNIFIED IDEOGRAPH-10FFFF",
             "CJK UNIFIED IDEOGRAPH-110000", "CJK UNIFIED IDEOGRAPH-FFFFFF",
             "CJK UNIFIED IDEOGRAPH-4E0G", "CJK UNIFIED IDEOGRAPH-+4E0",
             "CJK UNIFIED IDEOGRAPH- 4E0", "CJK UNIFIED IDEOGRAPH-",
             "CJK UNIFIED IDEOGRAPH", "TANGUT IDEOGRAPH-17000",
             "tangut ideograph-187f7", "TANGUT IDEOGRAPH-187F8",
             "TANGUT IDEOGRAPH-18D00", "TANGUT IDEOGRAPH-18D08",
             "TANGUT IDEOGRAPH-18D09", "TANGUT IDEOGRAPH-4E00",
             "HANGUL SYLLABLE GA", "HANGUL SYLLABLE GAG", "hangul syllable hih",
             "HANGUL SYLLABLE A", "HANGUL SYLLABLE YI", "HANGUL SYLLABLE I",
             "HANGUL SYLLABLE GGWAELH", "HANGUL SYLLABLE SSYEOLM",
             "HANGUL SYLLABLE NG", "HANGUL SYLLABLE GANGX", "HANGUL SYLLABLE G",
             "HANGUL SYLLABLE GX", "HANGUL SYLLABLE ", "HANGUL SYLLABLE",
             "HANGUL SYLLABLES GA", "HANGUL SYLLABLE GAGG", "HANGUL SYLLABLE GAGS",
             "HANGUL SYLLABLE JJWEOLB", "HANGUL SYLLABLE YEOH",
             "LATIN SMALL LETTER A", "latin small letter a", "Latin Small Letter A",
             "LATIN SMALL LETTER", "LATIN SMALL LETTER A ", " LATIN SMALL LETTER A",
             "LATIN SMALL  LETTER A", "LATIN SMALL LETTER AB", "SPACE", "space",
             "", " ", "A", "NULL", "NUL", "BYTE ORDER MARK", "BOM", "ZWJ",
             "LATIN CAPITAL LETTER GHA", "LATIN SMALL LETTER R WITH TILDE",
             "KEYCAP NUMBER SIGN", "KEYCAP NUMBER SIGNX", "TAMIL SYLLABLE KSSAA",
             "LINE FEED", "LF", "CHARACTER TABULATION", "TAB", "VS1",
             "VARIATION SELECTOR-1", "VARIATION SELECTOR-256",
             "VARIATION SELECTOR-257", "EGYPTIAN HIEROGLYPH-13460",
             "EGYPTIAN HIEROGLYPH-143FA", "EGYPTIAN HIEROGLYPH-143FB",
             "KHITAN SMALL SCRIPT CHARACTER-18B00", "NUSHU CHARACTER-1B170",
             "CJK COMPATIBILITY IDEOGRAPH-F900", "CJK COMPATIBILITY IDEOGRAPH-2FA1D",
             "BOX DRAWINGS LIGHT DIAGONAL UPPER CENTRE TO MIDDLE LEFT AND MIDDLE RIGHT TO LOWER CENTRE",
             "ARABIC LIGATURE UIGHUR KIRGHIZ YEH WITH HAMZA ABOVE WITH ALEF MAKSURA ISOLATED FORM",
             "SNOWMAN", "GRINNING FACE", "WINKING FACE", "LATIN SMALL LETTER A\0",
             "ABC\0DEF", "NO SUCH \xe9", "NO SUCH €", "NO SUCH \U0001F600",
             'A' * 255, 'A' * 256, 'A' * 257, 'HANGUL SYLLABLE ' + 'GA' * 200):
    show('lookup %a' % name, lambda: db.lookup(name))
    show('lookup %a bytes' % name, lambda: db.lookup(name.encode('utf-8')))
for b in (b'NO SUCH \xff', b'\xffAB', b'LATIN SMALL LETTER A\0x', b'GOTHIC LETTER FAIHU'):
    show('lookup %a' % b, lambda: db.lookup(b))

forms = ('NFC', 'NFD', 'NFKC', 'NFKD')
for s in ('', 'A', ' ', '\U0010ffff', 'abc', '̀', '̀', '\U0002fa1d',
          '\U0002a600', '̈́', '̈́', '\U0001d1bc',
          '\U0001d1ba\U0001d165', 'שּׁ', 'שּׁ', '\U0001d1c0',
          '\U0001d1ba\U0001d165\U0001d16f', '\xa0', ' ', '\U0001d7ff',
          '\xa8', ' ̈', '\xc0', 'À', '힣', '힣',
          '\xb4', '´', ' ́', '\xc5', 'Å', 'Å', 'ά',
          'ά', 'ά', 'Ǆ', 'DŽ', 'DŽ', '῭',
          '\xa8̀', ' ̈̀', '㉮', '㈎', '(가)',
          '(가)', '΅', '΅', '\xa8́', ' ̈́',
          '῟', '῟', '῾', ' ̔͂', 'ϓ',
          'ϓ', 'Ύ', 'Ύ', 'Ύ', 'ئ',
          'ئ', 'ﺉ', 'ﺊ', 'ﺋ', 'ﺌ', 'ﻹ',
          'ﻺ', 'ﻻ', 'ﻼ', 'لإ', 'لإ',
          'لا', '㉼', '참고', '참',
          '참고', '참ᄀ',
          '참', '차', 'ᄎ', '\U00011938',
          '\U00011935\U00011930', '㈝', '(오전)',
          '(오전)', '䵗', '䗗', '\U0002f9bf',
          'Σ', 'Ϲ', 'ᬆ', '\U0001f213', '郞', '\U0001fbf9',
          '\U000107ba', '\U0001e06d', '\U0001ccd6', 'େ̀ା',
          'ᄀ̀ᅡ', 'Li̍t-sṳ́',
          'मार्क ज़ुकेरबर्ग',
          'किर्गिज़स्तान',
          'C̸' * 20 + 'Ç', 'C̸' * 20 + '\xC7',
          'ᄀᅶᆨ', '기ᆧ', '기ᇃ',
          '한글', 'ḍ̇', 'q̣̇', '\ud800',
          'a\udc00̀', 'क़', '⫝̸', 'ཱི', 'ཱྀ', '\U0001d15e',
          'ୈ', 'ୈ', 'ொ', 'ේ', 'ဦ',
          'a' + '̧̀' * 32, 'a' + '̧̀' * 9 + '̀',
          'a' + '̧' * 30 + '̀' * 30):
    print(ascii(s), ascii([db.normalize(f, s) for f in forms]),
          [db.is_normalized(f, s) for f in forms])

class MyStr(str):
    pass

for f in forms:
    for s in ('', 'ascii', '\xe9', 'ḍ̇', 'q̣̇', '가'):
        r = db.normalize(f, s)
        print(f, ascii(s), r is s, type(r).__name__, type(db.normalize(f, MyStr(s))).__name__,
              db.is_normalized(f, MyStr(s)))
show('category MyStr', lambda: db.category(MyStr('a')))
show('lookup MyStr', lambda: db.lookup(MyStr('SPACE')))
`

// TestUnicodedataCases checks the cases of CPython's test_unicodedata.py.
func TestUnicodedataCases(t *testing.T) {
	checkUnicodedataDatabases(t, unicodedataCasesProgram)
}

// unicodedataErrorsProgram prints the errors of the functions: their
// argument parsing, the conversion of lookup's argument and the
// exceptions of the functions themselves.
const unicodedataErrorsProgram = `
import unicodedata
db = @DB@

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
        if isinstance(e, UnicodeError):
            print('   ', e.encoding, ascii(e.object), e.start, e.end, e.reason)
    else:
        print(label, '->', ascii(r))

for fname in ('decimal', 'digit', 'numeric', 'name'):
    f = getattr(db, fname)
    show(fname + '()', lambda: f())
    show(fname + "('')", lambda: f(''))
    show(fname + "('ab')", lambda: f('ab'))
    show(fname + '(1)', lambda: f(1))
    show(fname + '(None)', lambda: f(None))
    show(fname + "(b'a')", lambda: f(b'a'))
    show(fname + "('a', 1, 2)", lambda: f('a', 1, 2))
    show(fname + "(chr=)", lambda: f(chr='a'))
    show(fname + "('\\x00')", lambda: f('\x00'))
    show(fname + "('\\x00', None)", lambda: f('\x00', None))
for fname in ('category', 'bidirectional', 'combining', 'mirrored',
              'east_asian_width', 'decomposition'):
    f = getattr(db, fname)
    show(fname + '()', lambda: f())
    show(fname + "('')", lambda: f(''))
    show(fname + "('ab')", lambda: f('ab'))
    show(fname + "('a' * 100)", lambda: f('a' * 100))
    show(fname + '(1)', lambda: f(1))
    show(fname + "(b'a')", lambda: f(b'a'))
    show(fname + "('a', 'b')", lambda: f('a', 'b'))
    show(fname + "(chr=)", lambda: f(chr='a'))
for fname in ('normalize', 'is_normalized'):
    f = getattr(db, fname)
    show(fname + '()', lambda: f())
    show(fname + "('NFC')", lambda: f('NFC'))
    show(fname + "('NFC', 'a', 'b')", lambda: f('NFC', 'a', 'b'))
    show(fname + "(1, 'a')", lambda: f(1, 'a'))
    show(fname + "('NFC', 1)", lambda: f('NFC', 1))
    show(fname + "(b'NFC', 'a')", lambda: f(b'NFC', 'a'))
    show(fname + "('NFC', b'a')", lambda: f('NFC', b'a'))
    for form in ('SPAM', 'nfc', 'NFC ', 'NF', '', 'NFC\0', 'NFKD\0'):
        show(fname + '(%a, "a")' % form, lambda: f(form, 'a'))
        show(fname + '(%a, "")' % form, lambda: f(form, ''))
    show(fname + "(form=)", lambda: f(form='NFC', unistr='a'))
show('lookup()', lambda: db.lookup())
show("lookup('a', 'b')", lambda: db.lookup('a', 'b'))
show('lookup(1)', lambda: db.lookup(1))
show('lookup(None)', lambda: db.lookup(None))
show('lookup(1.5)', lambda: db.lookup(1.5))
show('lookup([])', lambda: db.lookup([]))
show("lookup(name=)", lambda: db.lookup(name='SPACE'))
for s in ('\ud800', 'x\ud800y\udfff', 'SPACE\udc80', 'A' * 300 + '\udfff',
          '\U0000d800\U0000d800', 'x\U0000dbff\U0000dfffy', 'SPACE' + '\U0000dc80' * 3):
    show('lookup(%a)' % s, lambda: db.lookup(s))
show('lookup 257', lambda: db.lookup('A' * 257))
show('lookup 257 bytes', lambda: db.lookup(b'A' * 257))
show('lookup 300 nonascii', lambda: db.lookup('\xe9' * 129))
show('lookup 128 nonascii', lambda: db.lookup('\xe9' * 128))
`

// TestUnicodedataErrors checks the errors of the functions.
func TestUnicodedataErrors(t *testing.T) {
	checkUnicodedataDatabases(t, unicodedataErrorsProgram)
}

// unicodedataModuleProgram prints the module's names, constants and
// documentation, and the unicodedata.UCD type and its instance ucd_3_2_0.
// orochi: it leaves out what differs because unicodedata.UCD is a static
// type and the module a built-in one (see the top of
// unicodedatamodule.go): of the flags, Py_TPFLAGS_HEAPTYPE (1 << 9),
// _Py_TPFLAGS_STATIC_BUILTIN (1 << 1) and Py_TPFLAGS_VALID_VERSION_TAG
// (1 << 19); of the type's __dict__, __module__ and __getattribute__ (the
// slot wrapper that add_operators does not give a static type for a slot
// that object has); and the module's __file__.
const unicodedataModuleProgram = `
import unicodedata

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
    else:
        print(label, '->', ascii(r))

u = unicodedata
UCD = u.UCD
ucd = u.ucd_3_2_0
show('module names', lambda: sorted(n for n in u.__dict__ if n != '__file__'))
show('unidata_version', lambda: u.unidata_version)
show('__name__', lambda: u.__name__)
show('__doc__', lambda: u.__doc__)
for name in ('decimal', 'digit', 'numeric', 'category', 'bidirectional',
             'combining', 'mirrored', 'east_asian_width', 'decomposition',
             'name', 'lookup', 'is_normalized', 'normalize'):
    f = getattr(u, name)
    m = getattr(ucd, name)
    show(name + ' doc', lambda: f.__doc__)
    show(name + ' signature', lambda: f.__text_signature__)
    show(name + ' module function', lambda: (type(f).__name__, f.__name__, f.__qualname__, f.__self__ is u, f.__module__))
    show(name + ' method', lambda: (type(m).__name__, m.__name__, m.__qualname__, m.__self__ is ucd, m.__doc__ == f.__doc__, m.__text_signature__))
    show(name + ' descriptor', lambda: (repr(UCD.__dict__[name]), UCD.__dict__[name].__doc__ == f.__doc__, UCD.__dict__[name].__text_signature__))
    show(name + ' unbound', lambda: ascii(getattr(UCD, name)(ucd, 'a') if name not in ('lookup', 'is_normalized', 'normalize') else None))
show('repr UCD', lambda: repr(UCD))
show('UCD name', lambda: (UCD.__name__, UCD.__qualname__, UCD.__module__))
show('UCD flags', lambda: hex(UCD.__flags__ & ~((1 << 9) | (1 << 1) | (1 << 19))))
show('UCD sizes', lambda: (UCD.__basicsize__, UCD.__itemsize__, UCD.__dictoffset__, UCD.__weakrefoffset__))
show('UCD bases', lambda: (UCD.__bases__, UCD.__mro__))
show('UCD doc', lambda: UCD.__doc__)
show('UCD dict', lambda: sorted(n for n in UCD.__dict__ if n not in ('__module__', '__getattribute__')))
show('UCD()', lambda: UCD())
show('UCD.__new__', lambda: UCD.__new__(UCD))
show('object.__new__', lambda: object.__new__(UCD))
show('subclass', lambda: type('X', (UCD,), {}))
show('set type attr', lambda: setattr(UCD, 'foo', 1))
show('del type attr', lambda: delattr(UCD, 'name'))
show('ucd type', lambda: type(ucd) is UCD)
show('ucd version', lambda: ucd.unidata_version)
show('ucd version descriptor', lambda: (type(UCD.__dict__['unidata_version']).__name__, UCD.__dict__['unidata_version'].__doc__))
show('ucd version from type', lambda: UCD.unidata_version.__get__(ucd))
show('set version', lambda: setattr(ucd, 'unidata_version', 'x'))
show('del version', lambda: delattr(ucd, 'unidata_version'))
show('set attr', lambda: setattr(ucd, 'foo', 'x'))
show('get attr', lambda: ucd.foo)
show('ucd dir', lambda: [n for n in dir(ucd) if not n.startswith('__')])
show('ucd sizeof', lambda: ucd.__sizeof__())
show('ucd eq', lambda: (ucd == ucd, ucd != ucd, ucd == u))
show('ucd hash', lambda: hash(ucd) == hash(ucd))
show('ucd reduce', lambda: ucd.__reduce_ex__(2))
show('ucd repr', lambda: repr(ucd).startswith('<unicodedata.UCD object at 0x'))
show('capsule', lambda: (type(u._ucnhash_CAPI).__name__, repr(u._ucnhash_CAPI).split(' at ')[0]))
show('functions', lambda: [type(getattr(u, n)).__name__ for n in sorted(u.__dict__) if not n.startswith('_')])
`

// TestUnicodedataModule checks the module and the unicodedata.UCD type.
func TestUnicodedataModule(t *testing.T) {
	checkUnicodedataProgram(t, unicodedataModuleProgram)
}

// unicodedataTestExporter is an object whose buffer is the bytes mem.
// Objects of unicodedataTestExporterType export it as bytes do, those of
// unicodedataTestReleasingType have a bf_releasebuffer, as bytearray and
// memoryview have.
type unicodedataTestExporter struct {
	Object
	mem []byte
}

var unicodedataTestExporterType, unicodedataTestReleasingType TypeObject

func unicodedataTestExporter_getbuffer(ts *ThreadState, obj Value, view *Py_buffer, flags int) int {
	return PyBuffer_FillInfo(ts, view, obj, cast[unicodedataTestExporter](obj.O).mem, 1, flags)
}

func unicodedataTestExporter_releasebuffer(ts *ThreadState, obj Value, view *Py_buffer) {}

func init() {
	unicodedataTestExporterType = TypeObject{
		TpName:        "exporter",
		TpBasicsize:   16,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		layout:        layoutOf[unicodedataTestExporter](0),
		PyBufferProcs: PyBufferProcs{BfGetbuffer: unicodedataTestExporter_getbuffer},
	}
	unicodedataTestReleasingType = unicodedataTestExporterType
	unicodedataTestReleasingType.TpName = "releasing"
	unicodedataTestReleasingType.BfReleasebuffer = unicodedataTestExporter_releasebuffer
}

// unicodedataException returns the type and the message of the exception
// raised, and clears it.
func unicodedataException(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("no exception raised")
	}
	return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
}

// TestUnicodedataLookupBuffer checks lookup's "s#" conversion of objects
// that export a buffer, which getargs.c accepts only when their type has
// no bf_releasebuffer (bytearray and memoryview, which have one, are not
// in orochi's builtins yet).
func TestUnicodedataLookupBuffer(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, typ := range []*TypeObject{&unicodedataTestExporterType, &unicodedataTestReleasingType} {
		if typ.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, typ) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	mod := mustOK(t, ts, PyInit_unicodedata(ts))
	ucd := mustOK(t, ts, PyObject_GetAttrString(ts, mod, "ucd_3_2_0"))
	for _, c := range []struct {
		typ  *TypeObject
		self Value
		name string
		want string
	}{
		{&unicodedataTestExporterType, mod, "LATIN SMALL LETTER A", "'a'"},
		{&unicodedataTestExporterType, mod, "latin capital letter gha", "'\u01a2'"},
		{&unicodedataTestExporterType, ucd, "latin capital letter gha", "KeyError: \"undefined character name 'latin capital letter gha'\""},
		{&unicodedataTestExporterType, mod, "NO SUCH\x00NAME", "KeyError: \"undefined character name 'NO SUCH'\""},
		{&unicodedataTestExporterType, mod, "NO SUCH \xff", "KeyError: \"undefined character name 'NO SUCH �'\""},
		{&unicodedataTestExporterType, mod, strings.Repeat("A", 257), "KeyError: 'name too long'"},
		{&unicodedataTestReleasingType, mod, "LATIN SMALL LETTER A", "TypeError: lookup() argument must be read-only bytes-like object, not releasing"},
		{&unicodedataTestReleasingType, ucd, "LATIN SMALL LETTER A", "TypeError: lookup() argument must be read-only bytes-like object, not releasing"},
	} {
		arg := valueOf(&unicodedataTestExporter{Object: Object{ObType: c.typ}, mem: []byte(c.name)})
		var got string
		if r := unicodedata_UCD_lookup(ts, c.self, arg); r.IsNULL() {
			got = unicodedataException(t, ts)
		} else {
			got = reprOf(t, ts, r)
		}
		if got != c.want {
			t.Errorf("lookup(%s(%q)) with self %s: %s, want %s", c.typ.TpName, c.name, Py_TYPE(c.self).TpName, got, c.want)
		}
	}
}

// TestUnicodedataCapsule checks the C API of the _ucnhash_CAPI capsule:
// getname over the private use area that holds the aliases and the named
// sequences, with and without with_alias_and_seq, against the names that
// CPython's namereplace error handler gives; getcode of those names with
// and without with_named_seq; and both for characters of each kind of
// name, with buffers too small for them.
func TestUnicodedataCapsule(t *testing.T) {
	names := unicodedataAliasNames(t)
	ts := newInitializedThreadState(t)
	mod := mustOK(t, ts, PyInit_unicodedata(ts))
	capsule := mustOK(t, ts, PyObject_GetAttrString(ts, mod, "_ucnhash_CAPI"))
	if PyCapsule_IsValid(capsule, cstr(PyUnicodeData_CAPSULE_NAME)) != 1 {
		t.Fatalf("PyCapsule_IsValid(%s) is not 1", reprOf(t, ts, capsule))
	}
	capi, ok := PyCapsule_GetPointer(ts, capsule, cstr(PyUnicodeData_CAPSULE_NAME)).(*_PyUnicode_Name_CAPI)
	if !ok || capi != &unicodedata_capi {
		t.Fatalf("the capsule's pointer is not &unicodedata_capi")
	}
	getname := func(code rune, buflen, with_alias_and_seq int) (string, bool) {
		buffer := make([]byte, buflen)
		if capi.getname(code, buffer, buflen, with_alias_and_seq) == 0 {
			return "", false
		}
		return cString(string(buffer)), true
	}

	var pua []rune
	for cp := rune(pyunicode.Aliases_start); cp < pyunicode.Aliases_end; cp++ {
		pua = append(pua, cp)
	}
	for cp := rune(pyunicode.Named_sequences_start); cp < pyunicode.Named_sequences_end; cp++ {
		pua = append(pua, cp)
	}
	for i, cp := range pua {
		if got, ok := getname(cp, 256, 1); !ok || got != names[i] {
			t.Errorf("getname(U+%04X, with_alias_and_seq=1) = %q, %v, want %q", cp, got, ok, names[i])
		}
		if got, ok := getname(cp, 256, 0); ok {
			t.Errorf("getname(U+%04X, with_alias_and_seq=0) = %q", cp, got)
		}
		alias := cp < pyunicode.Aliases_end
		for _, with_named_seq := range []int{0, 1} {
			var code rune
			ok := capi.getcode(names[i], len(names[i]), &code, with_named_seq) != 0
			switch {
			case alias && (!ok || code != rune(pyunicode.Name_aliases(int(cp-pyunicode.Aliases_start)))):
				t.Errorf("getcode(%q, with_named_seq=%d) = U+%04X, %v, want the alias's code point", names[i], with_named_seq, code, ok)
			case !alias && with_named_seq == 0 && ok:
				t.Errorf("getcode(%q, with_named_seq=0) = U+%04X", names[i], code)
			case !alias && with_named_seq == 1 && (!ok || code != cp):
				t.Errorf("getcode(%q, with_named_seq=1) = U+%04X, %v, want U+%04X", names[i], code, ok, cp)
			}
		}
	}

	for _, c := range []struct {
		code rune
		name string
	}{
		{'a', "LATIN SMALL LETTER A"},
		{0xAC00, "HANGUL SYLLABLE GA"},
		{0xD7A3, "HANGUL SYLLABLE HIH"},
		{0x4E00, "CJK UNIFIED IDEOGRAPH-4E00"},
		{0x323AF, "CJK UNIFIED IDEOGRAPH-323AF"},
		{0xFBF9, "ARABIC LIGATURE UIGHUR KIRGHIZ YEH WITH HAMZA ABOVE WITH ALEF MAKSURA ISOLATED FORM"},
		{0x17000, "TANGUT IDEOGRAPH-17000"},
		{0x2F800, "CJK COMPATIBILITY IDEOGRAPH-2F800"},
		{0x13460, "EGYPTIAN HIEROGLYPH-13460"},
		{0x18B00, "KHITAN SMALL SCRIPT CHARACTER-18B00"},
		{0x1B170, "NUSHU CHARACTER-1B170"},
		{0x0378, ""},
		{0xE000, ""},
		{0x110000, ""},
	} {
		got, ok := getname(c.code, 256, 1)
		if c.name == "" {
			if ok {
				t.Errorf("getname(U+%04X) = %q", c.code, got)
			}
			continue
		}
		if !ok || got != c.name {
			t.Errorf("getname(U+%04X) = %q, %v, want %q", c.code, got, ok, c.name)
		}
		// The buffer must hold the name and its NUL: 27 bytes for the
		// Hangul syllables, whatever their length, and a byte more for the
		// names of the DAWG (_inverse_dawg_lookup fails when the NUL would
		// take the last byte).
		need := len(c.name) + 1
		derived := false
		for _, prefix := range pyunicode.Derived_name_prefixes {
			if strings.HasPrefix(c.name, prefix) {
				derived = true
				break
			}
		}
		switch {
		case c.code >= 0xAC00 && c.code <= 0xD7A3:
			need = 27
		case !derived:
			need = len(c.name) + 2
		}
		if _, ok := getname(c.code, need-1, 1); ok {
			t.Errorf("getname(U+%04X) with a buffer of %d bytes succeeds", c.code, need-1)
		}
		if got, ok := getname(c.code, need, 1); !ok || got != c.name {
			t.Errorf("getname(U+%04X) with a buffer of %d bytes = %q, %v", c.code, need, got, ok)
		}
		var code rune
		lower := strings.ToLower(c.name)
		if capi.getcode(lower, len(lower), &code, 0) == 0 || code != c.code {
			t.Errorf("getcode(%q) = U+%04X, want U+%04X", lower, code, c.code)
		}
		// getcode reads namelen bytes of the name.
		if capi.getcode(c.name+"}", len(c.name), &code, 0) == 0 || code != c.code {
			t.Errorf("getcode(%q, %d) = U+%04X, want U+%04X", c.name+"}", len(c.name), code, c.code)
		}
	}
	for _, c := range []struct {
		name string
		code rune // -1: not found
	}{
		{"TANGUT IDEOGRAPH-17000", 0x17000},
		{"TANGUT IDEOGRAPH-18D08", 0x18D08},
		{"TANGUT IDEOGRAPH-18D09", 0x18D09},
		{"CJK UNIFIED IDEOGRAPH-110000", -1},
		{"HANGUL SYLLABLE", -1},
		{"", -1},
		{"NO SUCH NAME", -1},
	} {
		var code rune
		ok := capi.getcode(c.name, len(c.name), &code, 1) != 0
		if ok != (c.code >= 0) || ok && code != c.code {
			t.Errorf("getcode(%q) = U+%04X, %v, want %d", c.name, code, ok, c.code)
		}
	}
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&unicodedataTestExporterType)
	registerStaticType(&unicodedataTestReleasingType)
}
