package aot

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	gotypes "go/types"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// genModule picks src as the module name, whose path is path, and gives
// each accepted function a made-up hash (the tests of the package do not
// run the VM, whose code objects the real hashes are of).
func genModule(t *testing.T, name, path, src string) GenModule {
	t.Helper()
	rep := mustPick(t, src)
	hashes := make(map[FuncKey][32]byte)
	for _, fn := range rep.Accepted() {
		hashes[FuncKey{fn.QualName, fn.FirstLineNo}] = sha256.Sum256([]byte(path + "\x00" + fn.QualName + "\x00" + strconv.Itoa(fn.FirstLineNo)))
	}
	return GenModule{Name: name, Path: path, Report: rep, Hashes: hashes}
}

// topNames returns the names of the top-level functions and variables of
// the Go source src, which must parse.
func topNames(t *testing.T, src []byte) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "gen.go", src, 0)
	if err != nil {
		t.Fatalf("the generated code does not parse: %v", err)
	}
	var names []string
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.Name != "init" {
				names = append(names, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				if v, ok := s.(*ast.ValueSpec); ok {
					for _, n := range v.Names {
						names = append(names, n.Name)
					}
				}
			}
		}
	}
	return names
}

const genSameNames = `
def f(a: int) -> int:
    return a + 1


def F(a: int) -> int:
    return f(a) + 2


def a_b(x: float) -> float:
    return x * 2.0
`

// TestDroppedLoop checks that the generator leaves a loop for which it has no
// code to the interpreter, and generates the rest.
func TestDroppedLoop(t *testing.T) {
	m := genModule(t, "m", "m.py", `
def f(n: int) -> int:
    return n + 1


total = 0
for i in range(1000):
    total += i * 3
product = 1.5
for i in range(1000):
    product *= i + 0.5
`)
	if len(m.Report.Loops) != 2 {
		t.Fatalf("%d loops, want 2", len(m.Report.Loops))
	}
	for _, l := range m.Report.Loops {
		m.Hashes[l.Key] = sha256.Sum256([]byte("m.py"))
	}
	entries := func() int {
		t.Helper()
		src, err := Generate([]GenModule{m}, GenOptions{Package: "gen"})
		if err != nil {
			t.Fatal(err)
		}
		if names := topNames(t, src); !slices.ContainsFunc(names, func(n string) bool { return strings.Contains(n, "m_Sf") }) {
			t.Fatalf("no code of f in %q", names)
		}
		return strings.Count(string(src), "Header:")
	}
	if n := entries(); n != 2 {
		t.Fatalf("%d loops have code, want 2", n)
	}
	for i, l := range m.Report.Loops {
		l.Func.Instrs[l.Back[0]].rule = nil
		if n := entries(); n != 1-i {
			t.Fatalf("%d loops have code after %d lost a rule", n, i+1)
		}
	}
}

// TestLeftLoop looks at a loop that is left while its iterator has items: nothing
// reads the iterator after that, but the Go writes how far it has come into the
// object where it leaves, so the typed form says there what it is.
func TestLeftLoop(t *testing.T) {
	m := genModule(t, "m", "m.py", `
def f(n: int) -> int:
    return n + 1


items = [1, 2, 3]
total = 0
for i in items:
    total += i * 3
    if total > 10:
        break
print(total)
`)
	if len(m.Report.Loops) != 1 {
		t.Fatalf("%d loops, want 1", len(m.Report.Loops))
	}
	l := m.Report.Loops[0]
	iter := l.Func.Code.Instrs[l.Header].B
	left := 0
	for pc, ti := range l.Func.Instrs {
		if ti.Reachable && ti.info.Class == opLeave {
			left++
		}
		if ti.Reachable && !ti.In[iter].Type.Kind.isIter() {
			t.Errorf("instruction %d: the iterator of the loop, r%d, is %s", pc, iter, ti.In[iter])
		}
	}
	if left == 0 {
		t.Error("the loop is left nowhere")
	}
}

// TestFieldRuns checks which __init__ writes its attributes in one step: that of a
// class with __slots__, or with a base that has them, finds them one by one.
func TestFieldRuns(t *testing.T) {
	m := genModule(t, "m", "m.py", `
class Plain:
    def __init__(self, x: int, y: int):
        self.x = x
        self.y = y
class Slots:
    __slots__ = ("x", "y")
    def __init__(self, x: int, y: int):
        self.x = x
        self.y = y
class Below(Slots):
    def __init__(self, x: int, y: int):
        self.x = x
        self.y = y
def f(n: int) -> int:
    s = 0
    for i in range(n):
        p, q, r = Plain(i, 1), Slots(i, 2), Below(i, 3)
        s += p.x + p.y + q.x + q.y + r.x + r.y
    return s
f(3)
`)
	src, err := Generate([]GenModule{m}, GenOptions{Package: "gen"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"Plain": 1, "Slots": 0, "Below": 0} {
		_, code, ok := strings.Cut(string(src), "\nfunc aotFast_m_S"+name+"_0")
		if code, _, _ = strings.Cut(code, "\n}\n"); !ok || !strings.Contains(code, "Store") {
			t.Errorf("no code of the __init__ of %s:\n%s", name, src)
		} else if n := strings.Count(code, "aotrt.Fields["); n != want {
			t.Errorf("the __init__ of %s has %d runs of stores, want %d:\n%s", name, n, want, code)
		}
	}
}

// TestNamesOfLoops checks by which instruction the Go of a loop looks a variable
// of the module up: one that stores it, where the loop has one.
func TestNamesOfLoops(t *testing.T) {
	m := genModule(t, "m", "m.py", `
LIMIT = 10
STEP = 2
n = total = 0
def f(k: int) -> int:
    global n
    s = 0
    while n < LIMIT:
        n += k
        s += n
    return s
def g(k: int) -> int:
    s = 0
    while s < LIMIT * k:
        s += STEP + n
    return s
while total < LIMIT:
    total += STEP * n
f(1), g(1)
`)
	want := map[string]map[string]bool{
		"f":        {"n": true, "LIMIT": false},
		"g":        {"n": false, "LIMIT": false, "STEP": false},
		"<module>": {"total": true, "LIMIT": false, "STEP": false, "n": false},
	}
	for _, l := range m.Report.Loops {
		stores := want[l.Key.QualName]
		delete(want, l.Key.QualName)
		names := 0
		for i, name := range l.names {
			if name.index < 0 {
				continue
			}
			names++
			r, in := int32(l.firstName+i), l.Func.Code.Instrs[name.pc]
			stored, ok := stores[l.Func.Code.Names[name.index]]
			if !ok || in.Op != bytecode.OpMove || stored && in.A != r || !stored && in.B != r {
				t.Errorf("%s: %s is looked up by instruction %d, %v", l.Key.QualName, l.Func.Code.Names[name.index], name.pc, in)
			}
		}
		if names != len(stores) {
			t.Errorf("%s has %d names, want %d", l.Key.QualName, names, len(stores))
		}
	}
	if len(want) > 0 {
		t.Errorf("no loop of %v", want)
	}
}

// TestImportsUsed checks that the generated code uses each package that it
// imports, also where the only code that needs one is that of a loop left out.
func TestImportsUsed(t *testing.T) {
	m := genModule(t, "m", "m.py", `
def f(n: int) -> int:
    return n + 1


rest = 1.5
for i in range(1000):
    rest = abs(rest - i)
`)
	if len(m.Report.Loops) != 1 {
		t.Fatalf("%d loops, want 1", len(m.Report.Loops))
	}
	l := m.Report.Loops[0]
	m.Hashes[l.Key] = sha256.Sum256([]byte("m.py"))
	for _, dropped := range []bool{false, true} {
		if dropped {
			l.Func.Instrs[l.Back[0]].rule = nil
		}
		for _, opts := range []GenOptions{{Package: "gen"}, {Package: "gen", Counters: true}, {Package: "gen", ForceStops: true}} {
			src, err := Generate([]GenModule{m}, opts)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Contains(string(src), "Header:"); n == dropped {
				t.Fatalf("the loop has code: %t, dropped: %t", n, dropped)
			}
			file, err := parser.ParseFile(token.NewFileSet(), "gen.go", src, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				name := strings.Trim(imp.Path.Value, `"`)
				name = name[strings.LastIndex(name, "/")+1:]
				used := false
				ast.Inspect(file, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						x, ok := sel.X.(*ast.Ident)
						used = used || ok && x.Name == name
					}
					return true
				})
				if !used {
					t.Errorf("%+v, loop dropped %t: nothing uses the import %s", opts, dropped, imp.Path.Value)
				}
			}
		}
	}
}

// TestViewOfUnusedRegister has a temporary with an object that the code knows
// something of, isinstance's argument, which nothing reads any more where the
// next call goes on after pending work.
func TestViewOfUnusedRegister(t *testing.T) {
	m := genModule(t, "m", "m.py", `
class A:
    pass

class B:
    def f(self):
        if isinstance(unknown, A):
            items = []
            for i in range(2):
                1(1)
            if 1.5 < 1:
                pass
            made = {None: items[0], 1: None}
        1(None)
`)
	if _, err := Generate([]GenModule{m}, GenOptions{Package: "gen"}); err != nil {
		t.Fatal(err)
	}
}

// TestNotGenerated takes the rule of an instruction away, as a fault of the
// generator would: Generate says which function it is, and the program without
// that one compiles, also those that call it.
func TestNotGenerated(t *testing.T) {
	prog, gen := genProgram(t, genProgramFiles)
	for _, m := range prog.Modules {
		if m.Path == "m.py" {
			for pc := range m.Report.Verdict("f").Func.Instrs {
				m.Report.Verdict("f").Func.Instrs[pc].rule = nil
			}
		}
	}
	_, err := Generate(gen, GenOptions{Package: "gen"})
	var fault *NotGenerated
	if !errors.As(err, &fault) || fault.Path != "m.py" || fault.Key != (FuncKey{"f", 1}) {
		t.Fatalf("Generate returned %v, want the error about m.f", err)
	}
	prog, gen = genProgram(t, genProgramFiles, fault)
	src, err := Generate(gen, GenOptions{Package: "gen"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "aotFunc_m_Sf") || !strings.Contains(string(src), "aotFunc_n_Sf") {
		t.Errorf("the code has m.f or lacks n.f:\n%s", src)
	}
	for _, m := range prog.Modules {
		if v := m.Report.Verdict("f"); m.Path == "m.py" && (v.Accepted || v.Reason != ReasonNotGenerated || v.Message != fault.Error()) {
			t.Errorf("the verdict on m.f is %+v", v)
		} else if m.Path == "n.py" && !v.Accepted {
			t.Errorf("the verdict on n.f is %+v", v)
		}
	}
}

// TestUnreadResults generates code for operations whose results nothing reads.
// Go takes no variable that is only assigned.
func TestUnreadResults(t *testing.T) {
	const params = "a, b, n: int, x: float, i: int | None, f: float | None, t: bool | None, l: list, m: list[int], u: tuple[int, float], d: dict[str, int], s: str, c: C, o: C | None"
	src := "class C:\n    def __init__(self, x, y: int):\n        self.x = x\n        self.y = y\n"
	statements := []string{
		"z = i * i", "z = i + n", "z = n - i", "z = n // i", "z = f / n", "z = x - f", "z = -i", "z = -f", "z = not t", "z = i < n", "z = f == x",
		"z = a + b", "z = a * n", "z = n - a", "z = a / x", "z = -a", "z = not a", "z = a < n", "z = a == b", "z = n in a", "z = a[n]", "z = a[b]",
		"z = len(a)", "z = abs(a)", "z = float(a)", "z = int(a)", "z = bool(a)", "p, q = a", "if a:\n        pass", "for z in a:\n        pass",
		"z = l[n]", "z = m[n]", "z = l[i]", "p, q = l", "p, q = u", "z = d[s]", "z = d.get(s)", "z = s[n]", "z = l.pop()", "z = m.pop()", "z = m.index(n)",
		"z = s.find(s)", "for z in l:\n        pass", "for z in m:\n        pass", "for z in d:\n        pass", "for z in s:\n        pass",
		"z = c.x", "z = c.y", "z = o.x", "z = o.y", "z = o.y + n", "z = c.x + n", "z = C(n, n)", "z = f0(a, b, n, x, i, f, t, l, m, u, d, s, c, o)",
		// Held as another type after the test, and from then on only in the frame.
		"k = 0\n    for v in range(n):\n        for w in range(n):\n            k += v * w\n    z = t\n    d.update(q=1)\n    if z:\n        print(sep=s)\n        return dict(k=k)",
	}
	for i, statement := range statements {
		src += fmt.Sprintf("def f%d(%s):\n    %s\n", i, params, statement)
	}
	checkUsed(t, mustPick(t, src))
}

// TestJumps generates code for tests whose outcome the types decide or leave
// open, of values of every kind, and for the other operations on what is no
// data, with every function compiled. Each instruction has to have a form: one
// that has none ends the generation. Go takes no label that nothing jumps to,
// and no jump to a label that is not there, so the emitters have to write a
// jump exactly where the form of the instruction has one (opInfo.NoNext,
// NoJump).
func TestJumps(t *testing.T) {
	const params = "a, b, n: int, x: float, i: int | None, f: float | None, t: bool, u: bool | None, l: list, m: list[int], p: tuple[int, float], d: dict[str, int], s: str, y: bytes, c: C, o: C | None, z: None"
	values := []string{"a", "n", "x", "i", "f", "t", "u", "l", "m", "p", "d", "s", "y", "c", "o", "z", "None", "True", "0", "1.5", "''", "()", "C", "f0", "len", "math", "math.pi",
		"n < 3", "a < b", "a is b", "i is None", "i is not None", "n is None", "z is None", "c is not None", "not a", "not i", "n in m", "s in d", "l[n]", "m[n]", "c.x", "o.y", "isinstance(a, int)", "isinstance(n, int)", "isinstance(n, str)", "callable(a)", "f1(n)"}
	statements := []string{
		"if V:\n        k = 2", "if not V:\n        k = 2", "if V:\n        k = 2\n    else:\n        k = 3", "if V:\n        return 2", "if V:\n        pass", "if V is None:\n        k = 2", "if V is not None:\n        k = 2\n    else:\n        k = 3",
		"k = V and n", "k = V or n", "k = 1 if V else 2", "assert V", "while V:\n        k += 1\n        if k > 5:\n            break", "while not V:\n        k += 1\n        if k > 5:\n            break\n    else:\n        k = 7",
		"for w in range(n):\n        if V:\n            k += w\n            continue\n        k += 1", "for w in range(n):\n        if V is None:\n            break\n        k += w", "for w in a:\n        if not V:\n            k += 1",
		"print(a)\n    if V:\n        print(b)\n        return n", "if V and n > 2 or t:\n        k = 2",
	}
	jumps := len(statements)
	for _, op := range []string{"not W", "W is a", "a is not W", "W in l", "a in W", "W not in a", "W == a", "a != W", "W < n", "-W", "~W", "W + n", "n * W", "W | a", "W[n]", "a[W]", "W[n:]", "f'{W}'", "f'{W!r:>3}'", "(W, n)", "[W]", "{W: n}", "{W}",
		"[*W]", "f0(W)", "f1(W)", "a(W)", "a(*W)", "a(k=W)", "W(n)", "W.x", "W.x(n)", "[q for q in W]", "(yield W)", "lambda: W", "W if a else n"} {
		statements = append(statements, "k = "+strings.ReplaceAll(op, "W", "V"), "for w in range(n):\n        k = "+strings.ReplaceAll(op, "W", "V"))
	}
	statements = append(statements, "return V", "yield V", "raise V", "raise a from V", "q, r = V", "q, *r = V", "for q in V:\n        k += 1", "V.x = n", "V[n] = a", "a.x = V", "a[n] = V", "del V[n]", "del V.x", "k += V", "with V as q:\n        k = q", "return not V", "global gl\n    gl = V",
		"try:\n        k = V\n    except V:\n        k = 3", "match V:\n        case None:\n            k = 2\n        case [q, *r]:\n            k = q\n        case {'a': q}:\n            k = q")
	src := "import math\nclass C:\n    def __init__(self, x, y: int):\n        self.x = x\n        self.y = y\n    def m(self):\n        return 1\ndef f0(a):\n    return a\ndef f1(n: int):\n    return n > 2\n"
	for i, statement := range statements {
		values := values
		if i >= jumps {
			values = []string{"C", "f0", "len", "math", "C.m", "c.m", "None"}
		}
		for j, value := range values {
			src += fmt.Sprintf("def g%d_%d(%s):\n    k = 1\n    %s\n    return k\n", i, j, params, strings.ReplaceAll(statement, "V", "("+value+")"))
		}
	}
	rep, err := PickEvery("m.py", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	checkUsed(t, rep)
}

// checkUsed generates the Go of the functions and loops of rep and looks for
// what Go refuses to have unused, and for labels that are missing.
func checkUsed(t *testing.T, rep *Report) {
	t.Helper()
	m := GenModule{Name: "m", Path: "m.py", Report: rep, Hashes: map[FuncKey][32]byte{}}
	for _, fn := range rep.Accepted() {
		m.Hashes[FuncKey{fn.QualName, fn.FirstLineNo}] = sha256.Sum256([]byte(fn.QualName))
	}
	for _, l := range rep.Loops {
		m.Hashes[l.Key] = sha256.Sum256([]byte(l.Key.QualName))
	}
	t.Logf("%d of %d functions compile", len(rep.Accepted()), len(rep.Verdicts))
	for _, opts := range []GenOptions{{}, {Framed: true}, {AllLoops: true}, {OnlyLoops: true, AllLoops: true}} {
		opts.Package = "gen"
		out, err := Generate([]GenModule{m}, opts)
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "gen.go", out, 0)
		if err != nil {
			t.Fatal(err)
		}
		conf := gotypes.Config{Importer: noImporter{}, Error: func(err error) {
			if msg := err.Error(); strings.Contains(msg, "declared and not used") || strings.Contains(msg, "label") {
				t.Errorf("%+v: %v", opts, err)
			}
		}}
		conf.Check("gen", fset, []*ast.File{file}, nil)
	}
}

// noImporter imports no package: what the code has from others is not known.
type noImporter struct{}

func (noImporter) Import(path string) (*gotypes.Package, error) {
	return nil, errors.New("not imported")
}

// TestGenerateIdentifiers checks the Go names of the functions of several
// modules: distinct for functions of the same name in two modules, for
// module names that differ only in punctuation (a_b and a.b) and for
// function names that differ only in case (f and F), and derived from the
// module's name and the qualname alone.
func TestGenerateIdentifiers(t *testing.T) {
	mods := []GenModule{
		genModule(t, "a_b", "a_b.py", genSameNames),
		genModule(t, "a.b", "a/b.py", genSameNames),
		genModule(t, "__main__", "main.py", genSameNames),
		genModule(t, "a_0b", "a_0b.py", genSameNames),
	}
	src, err := Generate(mods, GenOptions{Package: "gen", Framed: true})
	if err != nil {
		t.Fatal(err)
	}
	names := topNames(t, src)
	seen := make(map[string]bool)
	for _, n := range names {
		if seen[n] {
			t.Errorf("the generated code declares %s twice", n)
		}
		seen[n] = true
	}
	for _, want := range []string{
		"aotFunc_a__b_Sf", "aotFunc_a__b_SF", "aotFunc_a__b_Sa__b",
		"aotFunc_a_0b_Sf", "aotFunc_a_0b_SF", "aotFunc_a_0b_Sa__b",
		"aotFunc_____main_____Sf", "aotFunc_a__0b_Sf",
		"aotEntry_a__b_Sf", "aotBody_a_0b_SF",
	} {
		if !seen[want] {
			t.Errorf("the generated code has no %s; it has %v", want, names)
		}
	}
	// Each module's F calls its own f.
	for _, m := range []string{"a__b", "a_0b"} {
		call := "r = aotBody_" + m + "_Sf(ts, callee, "
		if !bytes.Contains(src, []byte(call)) || !calleeOf(string(src), "aotFunc_"+m+"_Sf") {
			t.Errorf("the F of %s does not call its own f:\n%s", m, src)
		}
	}
	for _, m := range mods {
		for _, fn := range m.Report.Accepted() {
			if !bytes.Contains(src, []byte("Path:        "+strconv.Quote(m.Path)+",\n\t\tQualname:    "+strconv.Quote(fn.QualName))) {
				t.Errorf("no registration of %s.%s with the path %s", m.Name, fn.QualName, m.Path)
			}
		}
	}
}

// calleeOf reports whether the code src with a frame takes the function fn from
// its closure and calls it.
func calleeOf(src, fn string) bool {
	return regexp.MustCompile(`aotrt\.Callee\(aotrt\.GlobalValue\(ts, &aotG_\d+\), &` + fn + `\)`).MatchString(src)
}

// TestIdentStem checks that identStem is one-to-one on names that differ
// in punctuation, case and the characters it escapes, and that its stems
// are Go identifiers without "_S" at a token start.
func TestIdentStem(t *testing.T) {
	names := []string{"a_b", "a.b", "a__b", "a_0b", "a._b", "a_.b", "ab", "aB", "Ab", "_", "__", ".", "_0",
		"_u61_", "a", "é", "_ue9_", "ü.x", "<lambda>", "f.<locals>.g", "x_S", "x_Sy", "S", "_S", ""}
	stems := make(map[string]string)
	for _, n := range names {
		s := identStem(n)
		if other, ok := stems[s]; ok {
			t.Errorf("identStem(%q) = identStem(%q) = %q", n, other, s)
		}
		stems[s] = n
		if n != "" && !isGoIdent("x"+s) {
			t.Errorf("identStem(%q) = %q is not part of an identifier", n, s)
		}
	}
	// A module and a qualname joined by _S: distinct pairs, distinct ids.
	ids := make(map[string][2]string)
	for _, m := range names {
		for _, q := range names {
			id := identStem(m) + "_S" + identStem(q)
			if other, ok := ids[id]; ok {
				t.Errorf("the ids of (%q, %q) and (%q, %q) are both %s", m, q, other[0], other[1], id)
			}
			ids[id] = [2]string{m, q}
		}
	}
}

// TestGenerateDeterministic checks that the output depends only on the
// arguments.
func TestGenerateDeterministic(t *testing.T) {
	gen := func(counters bool) []byte {
		mods := []GenModule{genModule(t, "m", "m.py", genSameNames), genModule(t, "n", "pkg/n.py", genSameNames)}
		src, err := Generate(mods, GenOptions{Package: "gen", Framed: true, Counters: counters})
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	for _, counters := range []bool{false, true} {
		first := gen(counters)
		for range 5 {
			if !bytes.Equal(gen(counters), first) {
				t.Fatalf("two runs of Generate (counters %v) differ", counters)
			}
		}
	}
	if bytes.Contains(gen(false), []byte("aotCount")) {
		t.Errorf("the code without counters counts")
	}
}

// TestGenerateErrors checks the errors of Generate's arguments.
func TestGenerateErrors(t *testing.T) {
	m := genModule(t, "m", "m.py", genSameNames)
	noHash := genModule(t, "n", "n.py", genSameNames)
	delete(noHash.Hashes, FuncKey{"F", 6})
	for _, test := range []struct {
		mods []GenModule
		opts GenOptions
		want string
	}{
		{[]GenModule{m}, GenOptions{Package: "1x"}, "not a Go package name"},
		{[]GenModule{m, m}, GenOptions{Package: "gen", Framed: true}, "module m is given twice"},
		{[]GenModule{noHash}, GenOptions{Package: "gen", Framed: true}, "no hash of n.F (line 6)"},
		{[]GenModule{{Name: "x", Path: "x.py"}}, GenOptions{Package: "gen", Framed: true}, "no name, path or report"},
	} {
		_, err := Generate(test.mods, test.opts)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Generate returned %v, want an error with %q", err, test.want)
		}
	}
	// A global or an attribute of a kind that the generator does not
	// handle, as a newer picker may resolve one, is an error.
	for _, test := range []struct {
		src    string
		change func(fn *Function, pc int)
		want   string
	}{
		{genSameNames, func(fn *Function, pc int) {
			if g := fn.Instrs[pc].Global; g != nil {
				fn.Instrs[pc].Global = &Global{Name: g.Name, Kind: GlobalKind(9)}
			}
		}, "m.F: instruction 1 (LoadGlobal): the global f of kind GlobalKind(9)"},
		{genSameNames, func(fn *Function, pc int) { fn.Instrs[pc].Global = nil }, "a global with no resolution"},
		{"import math\n\ndef r(x: float) -> float:\n    return math.sqrt(x)\n", func(fn *Function, pc int) {
			if fn.Instrs[pc].Attr != "" {
				fn.Instrs[pc].In[fn.Code.Instrs[pc].B].Type.Kind = KindFunc
			}
		}, "m.r: instruction 2 (LoadMethod): an attribute of function"},
	} {
		m := genModule(t, "m", "m.py", test.src)
		for _, fn := range m.Report.Accepted() {
			for pc, ins := range fn.Code.Instrs {
				if ins.Op == bytecode.OpLoadGlobal || ins.Op == bytecode.OpLoadMethod {
					test.change(fn, pc)
				}
			}
		}
		_, err := Generate([]GenModule{m}, GenOptions{Package: "gen", Framed: true})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Generate returned %v, want an error with %q", err, test.want)
		}
	}
}

// TestGenerateCalleeByFunction checks that a call's Go is the callee's of
// Call.Func, which may be a function of another module, and not the
// function of the callee's name in the caller's module: here g of module b
// calls f of module a, as the picker of a program resolves `from a import
// f`, although b has an f of its own.
func TestGenerateCalleeByFunction(t *testing.T) {
	a := genModule(t, "a", "a.py", "def f(x: int) -> int:\n    return x + 1\n")
	b := genModule(t, "b", "b.py", "def f(x: int) -> int:\n    return x + 2\n\n\ndef g(x: int) -> int:\n    return f(x) * 3\n")
	af := a.Report.Verdict("f").Func
	g := b.Report.Verdict("g").Func
	n := 0
	for pc := range g.Instrs {
		in := g.Instrs[pc]
		if in.Call != nil && in.Call.Kind == CallFunc {
			in.Call.Func = af
			n++
		}
		if in.Global != nil && in.Global.Kind == GlobalFunc {
			in.Global.Func = af
		}
	}
	if n != 1 {
		t.Fatalf("g has %d calls of compiled functions, want 1", n)
	}
	src, err := Generate([]GenModule{a, b}, GenOptions{Package: "gen", Framed: true})
	if err != nil {
		t.Fatal(err)
	}
	body := src[bytes.Index(src, []byte("func aotBody_b_Sg(")):]
	body = body[:bytes.Index(body, []byte("\n}\n"))]
	if !calleeOf(string(body), "aotFunc_a_Sf") || !bytes.Contains(body, []byte("r = aotBody_a_Sf(ts, callee, ")) ||
		bytes.Contains(body, []byte("_b_Sf")) {
		t.Errorf("b.g does not call a.f:\n%s", body)
	}
	// A callee that is no function of the program is an error.
	other := mustPick(t, "def f(x: int) -> int:\n    return x\n").Verdict("f").Func
	for pc := range g.Instrs {
		if c := g.Instrs[pc].Call; c != nil && c.Kind == CallFunc {
			c.Func = other
		}
	}
	if _, err := Generate([]GenModule{a, b}, GenOptions{Package: "gen", Framed: true}); err == nil || !strings.Contains(err.Error(), "not a function of the program") {
		t.Errorf("Generate of a call of a function outside the program returned %v", err)
	}
}

// TestGenerateFloatLiterals checks the Go of float constants: decimal for
// a positive zero and normal numbers, which convert to the constant, and
// the bits of the others (a negative zero, subnormals, infinities, NaNs).
func TestGenerateFloatLiterals(t *testing.T) {
	fg := &funcGen{g: &generator{}}
	for _, test := range []struct {
		x    float64
		want string
	}{
		{0, "0.0"},
		{1, "1.0"},
		{-3, "-3.0"},
		{0.1, "0.1"},
		{1e300, "1e+300"},
		{math.MaxFloat64, "1.7976931348623157e+308"},
		{0x1p-1022, "2.2250738585072014e-308"},
		{math.Copysign(0, -1), "math.Float64frombits(0x8000000000000000)"},
		{5e-324, "math.Float64frombits(0x0000000000000001)"},
		{math.Inf(-1), "math.Float64frombits(0xfff0000000000000)"},
		{math.Float64frombits(0x7ff80000deadbeef), "math.Float64frombits(0x7ff80000deadbeef)"},
	} {
		if got := fg.floatLit(test.x); got != test.want {
			t.Errorf("floatLit(%v) = %s, want %s", test.x, got, test.want)
		}
		if lit := fg.floatLit(test.x); !strings.HasPrefix(lit, "math.") {
			if y, err := strconv.ParseFloat(lit, 64); err != nil || math.Float64bits(y) != math.Float64bits(test.x) {
				t.Errorf("the literal %s of %v is %v", lit, test.x, y)
			}
		}
	}
}

// genProgram writes the files of a program to a directory, picks it from
// the entry main.py and returns it and the input of Generate, with
// made-up hashes.
func genProgram(t *testing.T, files map[string]string, refused ...*NotGenerated) (*Program, []GenModule) {
	t.Helper()
	root := t.TempDir()
	for name, src := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prog, err := PickProgram(filepath.Join(root, "main.py"), ProgramOptions{BuiltinModules: []string{"math", "sys"}, Refused: refused})
	if err != nil {
		t.Fatal(err)
	}
	gen, err := GenModules(prog, func(m *ProgramModule) (map[FuncKey][32]byte, error) {
		hashes := make(map[FuncKey][32]byte)
		for _, fn := range m.Report.Accepted() {
			hashes[FuncKey{fn.QualName, fn.FirstLineNo}] = sha256.Sum256([]byte(m.Path + "\x00" + fn.QualName))
		}
		return hashes, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return prog, gen
}

// genProgramFiles is a program whose entry calls functions of other
// modules by a module attribute (import m, import p.q as m), by a
// from-import, and through the entry imported under its own name; the
// modules m and n both have an f.
var genProgramFiles = map[string]string{
	"main.py": "import m\nimport n\nimport p.q as pq\nfrom n import f as nf\n\n\n" +
		"def g(x: int) -> int:\n    return m.f(x) + nf(x) + pq.h(x) + n.back(x)\n\n\n" +
		"def own(x: int) -> int:\n    return x * 5\n",
	"m.py":          "def f(x: int) -> int:\n    return x + 1\n",
	"n.py":          "import main\n\n\ndef f(x: int) -> int:\n    return x + 2\n\n\ndef back(x: int) -> int:\n    return main.own(x)\n",
	"p/__init__.py": "",
	"p/q.py":        "def h(x: int) -> int:\n    return x + 3\n",
}

// TestGenModules checks the input of Generate for a program: one module
// per file, in the program's order, named by its first name (the entry,
// reached as __main__ and as main, is one module named __main__), with the
// path in the program and the picker's report; and the errors.
func TestGenModules(t *testing.T) {
	prog, gen := genProgram(t, genProgramFiles)
	if len(gen) != len(prog.Modules) {
		t.Fatalf("GenModules gives %d modules for the %d files of the program", len(gen), len(prog.Modules))
	}
	var got []string
	for i, g := range gen {
		if g.Report != prog.Modules[i].Report || len(g.Hashes) != len(g.Report.Accepted()) {
			t.Errorf("GenModule %s has another report, or %d hashes", g.Name, len(g.Hashes))
		}
		got = append(got, g.Name+"="+g.Path)
	}
	want := []string{"__main__=main.py", "m=m.py", "n=n.py", "p=p/__init__.py", "p.q=p/q.py"}
	if !slices.Equal(got, want) {
		t.Errorf("GenModules gives %v, want %v", got, want)
	}
	if names := prog.Modules[0].Names; !slices.Equal(names, []string{"__main__", "main"}) {
		t.Errorf("the entry's names are %v", names)
	}
	// The hashes' error, and a program with a file twice.
	if _, err := GenModules(prog, func(*ProgramModule) (map[FuncKey][32]byte, error) {
		return nil, fmt.Errorf("no hashes")
	}); err == nil || err.Error() != "no hashes" {
		t.Errorf("GenModules returned %v, want the error of hashes", err)
	}
	twice := *prog
	twice.Modules = append(append([]*ProgramModule(nil), prog.Modules...), &ProgramModule{Names: []string{"main"}, Path: "main.py", Report: prog.Modules[0].Report})
	if _, err := GenModules(&twice, func(*ProgramModule) (map[FuncKey][32]byte, error) { return nil, nil }); err == nil ||
		!strings.Contains(err.Error(), "the file main.py is two modules") {
		t.Errorf("GenModules of a file twice returned %v", err)
	}
	// Generate refuses a path given twice: its functions would be
	// registered twice, the second time under another module's name.
	dup := append(append([]GenModule(nil), gen...), GenModule{Name: "main", Path: "main.py", Report: gen[0].Report, Hashes: gen[0].Hashes})
	if _, err := Generate(dup, GenOptions{Package: "gen", Framed: true}); err == nil || !strings.Contains(err.Error(), "the path main.py is given twice") {
		t.Errorf("Generate of a path given twice returned %v", err)
	}
}

// TestGenerateProgram checks the Go of the calls between the modules of a
// program: a module attribute is a name of the closure, which says that it is
// the compiled function of the attribute's typed form, and each call is the
// callee's own body, found by its *Function; a KindFunc's name in a Program
// (module:qualname) is not read.
func TestGenerateProgram(t *testing.T) {
	_, gen := genProgram(t, genProgramFiles)
	src, err := Generate(gen, GenOptions{Package: "gen", Framed: true})
	if err != nil {
		t.Fatal(err)
	}
	body := func(name string) string {
		b := src[bytes.Index(src, []byte("func "+name+"(")):]
		return string(b[:bytes.Index(b, []byte("\n}\n"))])
	}
	g := body("aotBody_____main_____Sg")
	for _, m := range []string{"m_Sf", "n_Sf", "p_0q_Sh", "n_Sback"} {
		if !calleeOf(g, "aotFunc_"+m) || !strings.Contains(g, "r = aotBody_"+m+"(ts, callee, ") {
			t.Errorf("__main__.g does not call %s:\n%s", m, g)
		}
	}
	if back := body("aotBody_n_Sback"); !calleeOf(back, "aotFunc_____main_____Sown") {
		t.Errorf("n.back does not call the entry's own through main:\n%s", back)
	}
	for _, name := range []string{
		`Kind: aotrt.GlobalModule, Path: "main.py", Name: "m"}`,
		`Name: "f", Func: &aotFunc_m_Sf, Of: &aotG_`,
		`Kind: aotrt.GlobalFunc, Path: "main.py", Name: "nf", Func: &aotFunc_n_Sf}`,
	} {
		if !bytes.Contains(src, []byte(name)) {
			t.Errorf("no closure has the name %s", name)
		}
	}
	// The names of the types are not read: renaming them changes nothing.
	for _, m := range gen {
		for _, fn := range m.Report.Accepted() {
			for pc := range fn.Instrs {
				in := fn.Instrs[pc]
				if in.Result.Kind == KindFunc {
					in.Result.Name = "renamed"
				}
				for r := range in.In {
					if in.In[r].Type.Kind == KindFunc {
						in.In[r].Type.Name = "renamed"
					}
				}
				if in.Call != nil && in.Call.Kind == CallFunc {
					in.Call.Name = "renamed"
				}
			}
		}
	}
	again, err := Generate(gen, GenOptions{Package: "gen", Framed: true})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, src) {
		t.Errorf("the names of the function types change the generated code")
	}
	// An attribute whose typed form is not a function of the program, or
	// that has none, is an error.
	for _, test := range []struct {
		change func(g *Global)
		want   string
	}{
		{func(g *Global) {
			g.AttrFuncs[0] = mustPick(t, "def f(x: int) -> int:\n    return x\n").Verdict("f").Func
		}, "m.f is not a function of the program"},
		{func(g *Global) { g.AttrFuncs[0] = nil }, "m.f is not a function of the program"},
		{func(g *Global) { g.Attrs[0] = "other" }, "m.f is not a function of the program"},
	} {
		_, gen := genProgram(t, genProgramFiles)
		fn := gen[0].Report.Verdict("g").Func
		for i := range fn.Globals {
			if fn.Globals[i].Name == "m" {
				test.change(&fn.Globals[i])
			}
		}
		if _, err := Generate(gen, GenOptions{Package: "gen", Framed: true}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Generate returned %v, want an error with %q", err, test.want)
		}
	}
}

// TestGenerateNames checks the calls in code with a frame of functions and
// modules that a register gets by one name, by several, and before Python code
// runs: in the first case the code tests the closure only, in the others what
// the register holds.
func TestGenerateNames(t *testing.T) {
	_, gen := genProgram(t, map[string]string{
		"main.py": `import m
import n
from m import f as mf, f as mg


def one(x: int) -> int:
    return mf(x)


def modules(c: bool, x: int) -> int:
    y = (m if c else n).f(x)
    return y + 1


def names(c: bool, x: int) -> int:
    y = (mf if c else mg)(x)
    return y + 1


def nested(x: int) -> int:
    return mf(m.f(x))
`,
		"m.py": "def f(x: int) -> int:\n    return x + 1\n",
		"n.py": "def f(x: int) -> int:\n    return x + 2\n",
	})
	src, err := Generate(gen, GenOptions{Package: "gen", Framed: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		held   bool // some call takes the function from the closure
		tested bool // some call takes the function from a variable
	}{
		{"one", true, false},
		{"names", false, true},
		{"nested", true, true},
	} {
		if v := gen[0].Report.Verdict(test.name); !v.Accepted {
			t.Fatalf("%s is rejected: %s: %s", test.name, v.Reason, v.Message)
		}
		b := src[bytes.Index(src, []byte("func aotBody_____main_____S"+test.name+"(")):]
		body := string(b[:bytes.Index(b, []byte("\n}\n"))])
		if held := calleeOf(body, "aotFunc_m_Sf"); held != test.held {
			t.Errorf("%s: calls of a function of the closure: %t, want %t:\n%s", test.name, held, test.held, body)
		}
		if tested := regexp.MustCompile(`aotrt\.Callee\(t\d+v, &aotFunc_m_Sf\)`).MatchString(body); tested != test.tested {
			t.Errorf("%s: calls of a function in a variable: %t, want %t:\n%s", test.name, tested, test.tested, body)
		}
	}
	// What two modules have in common is no attribute that the types know.
	if v := gen[0].Report.Verdict("modules"); v.Accepted {
		t.Errorf("the attribute of one of two modules has a type:\n%s", v.Func.Dump())
	}
}
