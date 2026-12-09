package symtable_test

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

//go:embed testdata/cpython_cases.json
var cpythonCasesJSON []byte

type extractedCase struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

func indent(src, prefix string) string {
	lines := strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	for i := range lines {
		if lines[i] != "" {
			lines[i] = prefix + lines[i]
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// edgeCases returns the generated edge corpus plus the cases extracted from
// CPython's test suite by extract_cpython_cases.py.
func edgeCases() []oracleCase {
	var cases []oracleCase
	seen := map[string]bool{}
	add := func(name, src string) {
		if !strings.HasSuffix(src, "\n") {
			src += "\n"
		}
		if seen[src] {
			return
		}
		seen[src] = true
		cases = append(cases, oracleCase{Name: name, Source: src, Filename: name + ".py", Mode: "exec"})
	}

	// Class scopes: __class__ and __classdict__ cells, super(), conditional
	// annotations, methods, nested functions, comprehensions and type aliases.
	classBodies := []string{
		"class A:\n  x=1\n",
		"class A:\n  def f(self):\n    return super().f()\n",
		"class A:\n  def f(self):\n    return __class__\n",
		"class A:\n  x: int\n",
		"class A:\n  if c:\n    x: int\n",
		"class A:\n  x=[i for i in xs]\n",
		"class A:\n  x=(i for i in xs)\n",
		"class A:\n  type T = int\n",
		"class A:\n  type T[U] = list[U]\n",
		"class A:\n  def f(self):\n    def g():\n      return super().f()\n",
		"class A:\n  def f(self):\n    return [super().x for _ in xs]\n",
		"class A:\n  __private=1\n  def f(self):\n    return self.__private\n",
	}
	for i, body := range classBodies {
		add(fmt.Sprintf("class-%02d", i), body)
		add(fmt.Sprintf("class-in-fn-%02d", i), "def outer():\n"+indent(body, "  "))
		add(fmt.Sprintf("class-in-class-%02d", i), "class Outer:\n"+indent(body, "  "))
	}

	// Global and nonlocal declarations: successful combinations and every
	// ordering/annotation error they can raise.
	for _, decl := range []string{"global", "nonlocal"} {
		add(decl+"-param", fmt.Sprintf("def f(x):\n  %s x\n", decl))
		add(decl+"-assign-before", fmt.Sprintf("def f():\n  x=1\n  %s x\n", decl))
		add(decl+"-use-before", fmt.Sprintf("def f():\n  print(x)\n  %s x\n", decl))
		add(decl+"-annot-before", fmt.Sprintf("def f():\n  x: int\n  %s x\n", decl))
		add(decl+"-annot-after", fmt.Sprintf("def f():\n  %s x\n  x: int\n", decl))
		add(decl+"-delete-before", fmt.Sprintf("def f():\n  del x\n  %s x\n", decl))
	}
	add("nonlocal-module", "nonlocal x\n")
	add("nonlocal-no-binding", "def f():\n  nonlocal x\n")
	add("nonlocal-outer", "def f():\n  x=1\n  def g():\n    nonlocal x\n    x=2\n")
	add("nonlocal-two-levels", "def f():\n  x=1\n  def g():\n    def h():\n      nonlocal x\n      x=2\n")
	add("nonlocal-class-not-bound", "def f():\n  x=1\n  class C:\n    def g(self):\n      nonlocal x\n")
	add("global-module", "global x\nx=1\n")
	add("global-and-nonlocal", "def f():\n  x=1\n  def g():\n    global x\n    nonlocal x\n")
	add("nonlocal-and-global", "def f():\n  x=1\n  def g():\n    nonlocal x\n    global x\n")
	add("global-in-class", "class C:\n  global x\n  x=1\n  def f(self):\n    return x\n")
	add("global-many", "def f():\n  global x, y, z\n  x=y=z=1\n")
	add("nonlocal-many", "def f():\n  x=y=1\n  def g():\n    nonlocal x, y\n    x=2\n")
	add("nonlocal-type-param", "def f[T]():\n  def g():\n    nonlocal T\n")
	add("global-unicode", "def f(é):\n  global é\n")
	add("nonlocal-unicode", "class A:\n  def f(self):\n    é=1\n    nonlocal é\n")

	// Comprehensions: PEP 709 inlining, nesting, class bodies, async forms and
	// walrus-target propagation/conflicts.
	compForms := map[string]string{
		"list": "[x for x in xs]", "set": "{x for x in xs}",
		"dict": "{x: x for x in xs}", "gen": "(x for x in xs)",
	}
	for kind, comp := range compForms {
		add("comp-"+kind+"-module", "r="+comp+"\n")
		add("comp-"+kind+"-fn", "def f():\n  r="+comp+"\n")
		add("comp-"+kind+"-class", "class C:\n  r="+comp+"\n")
		add("comp-"+kind+"-nested", "def f():\n  x=1\n  return "+strings.Replace(comp, "x for x", "x+z for x", 1)+"\n  z=2\n")
		add("comp-"+kind+"-walrus", "r=[(y:=x) for x in xs]\n")
	}
	add("comp-nested-two", "r=[[y for y in x] for x in xs]\n")
	add("comp-nested-closure", "def f():\n  x=1\n  return [y+x for y in xs]\n")
	add("comp-two-loops", "r=[x+y for x in xs for y in ys]\n")
	add("comp-ifs", "r=[x for x in xs if x if x+1]\n")
	add("comp-class-free", "def f():\n  v=1\n  class C:\n    r=[x+v for x in xs]\n")
	add("comp-inner-conflict", "r=[x for x in xs for (x := 1) in ys]\n")
	add("comp-rebind-iter", "r=[(x:=1) for x in xs]\n")
	add("comp-iter-walrus", "r=[x for x in (y := xs)]\n")
	add("comp-inner-iter-walrus", "r=[x for x in xs for z in (y := ys)]\n")
	add("comp-class-walrus", "class C:\n  r=[(y:=x) for x in xs]\n")
	add("comp-lambda-iter-walrus", "r=[x for x in (lambda: (y := xs))()]\n")
	add("comp-nested-walrus-ok", "def f():\n  r=[(y:=x) for x in xs]\n  return y\n")
	add("comp-walrus-in-if", "r=[x for x in xs if (y:=x)]\n")
	add("comp-walrus-in-elt-nested", "def f():\n  return [[(y:=z) for z in xs] for _ in ys]\n")
	add("comp-delete-target", "def f():\n  x=1\n  r=[x for x in xs]\n  del x\n")
	add("comp-star-target", "r=[x for *x, in xs]\n")
	add("comp-tuple-target", "r=[x+y for x, y in xs]\n")
	add("comp-async-for", "async def f():\n  return [x async for x in xs]\n")
	add("comp-async-outside", "r=[x async for x in xs]\n")
	add("comp-async-gen", "async def f():\n  return (x async for x in xs)\n")
	add("comp-await", "async def f():\n  return [x for x in xs if await c]\n")
	add("comp-await-outside", "r=[x for x in xs if await c]\n")
	add("yield-listcomp", "def f():\n  r=[(yield) for x in xs]\n")
	add("yield-listcomp-unparenthesized", "def f():\n  r=[yield for x in xs]\n")
	add("walrus-comp-conflict-local", "r=[i := 0 for i in range(5)]\n")
	add("walrus-comp-conflict-nested", "r=[[(j := 0) for i in range(5)] for j in range(5)]\n")
	add("walrus-comp-conflict-inner-target", "r=[(j := 0) for i in range(5) for j in range(5)]\n")
	add("walrus-comp-conflict-unpack", "r=[i := 0 for i, j in [(0, 1)]]\n")
	add("walrus-comp-conflict-condition", "r=[i+1 for i in range(5) if (i := 0)]\n")
	add("walrus-comp-conflict-unreachable", "r=[False or (i:=0) for i in range(5)]\n")
	add("walrus-comp-conflict-unreachable-nested", "r=[(i, j) for i in range(5) for j in range(5) if True or (i:=10)]\n")
	add("walrus-comp-inner-conflict-list", "r=[i for i in range(5) if (j := 0) for j in range(5)]\n")
	add("walrus-comp-inner-conflict-list-unpack", "r=[i for i in range(5) if (j := 0) for j, k in [(0, 1)]]\n")
	add("walrus-comp-inner-conflict-set", "r={i for i in range(5) if (j := 0) for j in range(5)}\n")
	add("walrus-comp-inner-conflict-dict", "r={i: 1 for i in range(5) if (j := 0) for j in range(5)}\n")
	add("yield-setcomp", "def f():\n  r={(yield) for x in xs}\n")
	add("yield-dictcomp", "def f():\n  r={(yield): x for x in xs}\n")
	add("yield-genexpr", "def f():\n  r=((yield) for x in xs)\n")

	// Lambdas, generators, coroutines, defaults and closures.
	add("lambda-closure", "def f():\n  x=1\n  return lambda: x\n")
	add("lambda-default-capture", "def f():\n  x=1\n  return lambda y=x: y\n")
	add("lambda-params", "f=lambda a, /, b=1, *c, d, e=2, **kw: a\n")
	add("lambda-dup", "f=lambda a, a: a\n")
	add("fn-dup", "def f(a, a): pass\n")
	add("gen-fn", "def f():\n  x=yield\n  yield from xs\n")
	add("gen-close-free", "def f():\n  x=1\n  def g():\n    yield x\n")
	add("await-outside-fn", "def f():\n  await x\n")
	add("await-module", "await x\n")
	add("await-async", "async def f():\n  await x\n")
	add("async-with-outside", "def f():\n  async with x: pass\n")
	add("async-for-outside", "def f():\n  async for x in y: pass\n")
	add("async-with", "async def f():\n  async with x: pass\n")
	add("async-for", "async def f():\n  async for x in y: pass\n")

	// __debug__ in every checked target position.
	add("debug-assign", "__debug__=1\n")
	add("debug-delete", "del __debug__\n")
	add("debug-aug", "__debug__ += 1\n")
	add("debug-attr-assign", "x.__debug__=1\n")
	add("debug-attr-delete", "del x.__debug__\n")
	add("debug-keyword", "f(__debug__=1)\n")
	add("debug-pattern", "match x:\n  case C(__debug__=y): pass\n")
	add("debug-load", "print(__debug__)\n")

	// Imports.
	add("import-dotted", "import a.b.c, d as e\n")
	add("import-from", "from a.b import c, d as e\n")
	add("import-star-module", "from a import *\n")
	add("import-star-function", "def f():\n  from a import *\n")
	add("import-star-class", "class C:\n  from a import *\n")
	add("import-mangle", "class C:\n  import __x.y\n")

	// Deletion and assignment forms.
	add("delete-free", "def f():\n  x=1\n  def g():\n    del x\n")
	add("delete-param", "def f(x):\n  del x\n")
	add("delete-closure-use", "def f():\n  x=1\n  def g():\n    x\n    del x\n")
	add("assign-tuple", "a, *b = xs\n")
	add("assign-attribute", "x.y = z\n")
	add("assign-subscript", "x[y] = z\n")
	add("aug-local", "def f():\n  x=1\n  x += 1\n")

	// PEP 649 annotation scopes and conditional annotations.
	annotations := []string{
		"x: int\n",
		"x: int = 1\n",
		"if c:\n  x: int\n",
		"while c:\n  x: int\n",
		"for x in xs:\n  y: int\n",
		"class C:\n  x: int\n",
		"class C:\n  if c:\n    x: int\n",
		"def f():\n  x: int\n",
		"def f():\n  x: int = 1\n",
		"def f(x: A) -> R: pass\n",
		"def f(x: A=1, *, y: B=2) -> R: pass\n",
		"def f(*args: A, **kw: B): pass\n",
		"async def f(x: A) -> R: pass\n",
		"class C:\n  def f(self, x: A) -> R: pass\n",
		"class C[T]:\n  def f(self, x: T) -> T: pass\n",
		"def f(x: (yield)): pass\n",
		"def f(x: (await x)): pass\n",
		"def f(x: (y := int)): pass\n",
		"x: (yield)\n",
		"x: (await x)\n",
		"x: (y := int)\n",
		"x.y: int\n",
		"(x): int\n",
		"x[0]: int\n",
	}
	for i, src := range annotations {
		add(fmt.Sprintf("annotation-%02d", i), src)
		add(fmt.Sprintf("annotation-future-%02d", i), "from __future__ import annotations\n"+src)
	}

	// PEP 695/696 type parameters, bounds, constraints, defaults and errors.
	typeCases := []string{
		"def f[T](): pass\n",
		"def f[T: int](): pass\n",
		"def f[T: (int, str)](): pass\n",
		"def f[T = int](): pass\n",
		"def f[T: int = bool](): pass\n",
		"def f[*Ts](): pass\n",
		"def f[*Ts = *tuple[int]](): pass\n",
		"def f[**P](): pass\n",
		"def f[**P = [int, str]](): pass\n",
		"def f[T, *Ts, **P](): pass\n",
		"class C[T]: pass\n",
		"class C[T: int]: pass\n",
		"class C[T = int]: pass\n",
		"class C[*Ts, **P]: pass\n",
		"type X = int\n",
		"type X[T] = list[T]\n",
		"type X[T: int] = T\n",
		"type X[T = int] = T\n",
		"def f[T](x: T) -> T: pass\n",
		"class C[T]:\n  def f(self, x: T) -> T: pass\n",
		"class C[T]:\n  x: T\n",
		"class C[T](Base[T]): pass\n",
		"class C[T](Base[T], metaclass=M): pass\n",
		"def f[T = list[T]](): pass\n",
		"class C[T = list[T]]: pass\n",
		"type X[T = list[T]] = T\n",
		"def f[T: (y := int)](): pass\n",
		"def f[T = (y := int)](): pass\n",
		"def f[T](x: (y := T)): pass\n",
		"def f[T: [x for x in xs]](): pass\n",
		"def f[T = [x for x in xs]](): pass\n",
		"type X = [x for x in xs]\n",
		"type X[T] = [x for x in xs]\n",
		"class C[T: [x for x in xs]]: pass\n",
		"type X = (yield)\n",
		"type X = (yield from x)\n",
		"type X = (await x)\n",
		"type X = (y := 3)\n",
		"class X[T: (yield)]: pass\n",
		"class X[T: (yield from x)]: pass\n",
		"class X[T: (await x)]: pass\n",
		"class X[T: (y := 3)]: pass\n",
		"class X[T](y := Sequence[T]): pass\n",
		"def f[T](y: (x := Sequence[T])): pass\n",
		"class X[T]([(x := 3) for _ in range(2)] and B): pass\n",
		"def f[T: [(x := 3) for _ in range(2)]](): pass\n",
		"type T = [(x := 3) for _ in range(2)]\n",
		"def f[T, T](): pass\n",
		"class C[T, T]: pass\n",
		"type X[T, T] = int\n",
		"def f[__classdict__](): pass\n",
		"class C[__classdict__]: pass\n",
		"type X[__classdict__] = int\n",
		"class C[__T]:\n  def f(self, x: __T): pass\n",
		"class __C[__T]:\n  x: __T\n",
	}
	for i, src := range typeCases {
		add(fmt.Sprintf("type-%02d", i), src)
	}

	// Private-name mangling in binding, use, annotations, imports, type params,
	// and places where it must not apply.
	mangleCases := []string{
		"class C:\n  __x=1\n  def f(self):\n    return __x\n",
		"class C:\n  def f(self):\n    __x=1\n    return __x\n",
		"class C:\n  def f(self, __x):\n    return __x\n",
		"class C:\n  __x: int\n",
		"class C:\n  def f(self):\n    global __x\n",
		"class C:\n  def f(self):\n    nonlocal __x\n",
		"class C:\n  import __x.y\n",
		"class C:\n  from __x import y\n",
		"class C:\n  x.__y = 1\n",
		"class C:\n  print(__x)\n",
		"class _C:\n  __x=1\n",
		"class __C:\n  __x=1\n",
		"class ___:\n  __x=1\n",
		"class C:\n  __x__=1\n  def f(self): return __x__\n",
		"class C:\n  class D:\n    __x=1\n",
		"class C:\n  def f(self):\n    class D:\n      __x=1\n",
		"class C:\n  lambda __x: __x\n",
	}
	for i, src := range mangleCases {
		add(fmt.Sprintf("mangle-%02d", i), src)
	}

	// Match bindings and a few remaining interactions.
	add("match-as", "match x:\n  case y: z=y\n")
	add("match-star", "match x:\n  case [a, *rest]: z=rest\n")
	add("match-map-rest", "match x:\n  case {'a': a, **rest}: z=rest\n")
	add("match-or", "match x:\n  case 1 | 2 as y: z=y\n")
	add("match-class", "match x:\n  case C(a=a, b=b): z=a+b\n")
	add("match-closure", "def f():\n  match x:\n    case y:\n      def g(): return y\n")

	// Cases extracted by script from CPython's own tests.
	var extracted []extractedCase
	if err := json.Unmarshal(cpythonCasesJSON, &extracted); err != nil {
		panic(err)
	}
	for _, c := range extracted {
		add("cpython/"+c.Name, c.Source)
	}
	return cases
}

func TestEdgeCases(t *testing.T) {
	cases := edgeCases()
	if len(cases) < 300 {
		t.Fatalf("edge corpus has %d cases, want at least 300", len(cases))
	}
	var parseRejected, symtableRejected, compared, mismatches int
	runOracle(t, "symtable-edgecases.jsonl", cases, func(i int, r *oracleReply) {
		c := cases[i]
		if r.ParseError != nil {
			parseRejected++
			return
		}
		if r.Error != nil {
			symtableRejected++
		}
		_, diff := buildAndCompare(t, c, r)
		if diff != "" {
			mismatches++
			if mismatches <= 40 {
				t.Errorf("%s:\n%s", c.Name, diff)
			}
			return
		}
		compared++
	})
	t.Logf("%d cases: %d matching outcomes (%d successful tables, %d matching errors), %d parser-rejected, %d mismatches",
		len(cases), compared, compared-symtableRejected, symtableRejected, parseRejected, mismatches)
	if mismatches != 0 {
		t.Fatalf("%d mismatches", mismatches)
	}
}
