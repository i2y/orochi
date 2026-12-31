package aot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyimports"
)

// testScopes returns the scopes of the modules of a program made of the
// files, by the name of the module; the first file is the entry.
func testScopes(t *testing.T, entry string, files map[string]string) (*programPick, map[string]*classScope) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := newProgramDiscovery(filepath.Join(dir, entry), ProgramOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.discover(); err != nil {
		t.Fatal(err)
	}
	pp := &programPick{files: d.order, byName: d.byName}
	scopes := map[string]*classScope{}
	for name, f := range d.byName {
		scopes[name] = pp.scopeOf(f)
	}
	return pp, scopes
}

// parameterAnnotations returns the annotations of the parameters of the def
// f at the top level of the module.
func parameterAnnotations(t *testing.T, m *ast.Module) map[string]ast.ExprTy {
	t.Helper()
	out := map[string]ast.ExprTy{}
	for _, s := range m.Body {
		if fd, ok := s.(*ast.FunctionDef); ok && fd.Name == "f" {
			for _, a := range fd.Args.Args {
				out[a.Arg] = a.Annotation
			}
			return out
		}
	}
	t.Fatal("no def f")
	return nil
}

func TestAnnotations(t *testing.T) {
	pp, scopes := testScopes(t, "app.py", map[string]string{
		"app.py": `import typing as t
from typing import Optional, Union, List, Any, NewType, TYPE_CHECKING, TypedDict, Final
from collections.abc import Sequence, Callable
import shapes
import pkg.sub
from shapes import Point, Vec as V, Again
from pkg import Leaf, sub as s2
if TYPE_CHECKING:
    from late import Late

class Node:
    class Inner:
        pass
    def m(self): pass

class Movie(TypedDict):
    name: str

UserId = NewType("UserId", int)
Pair = tuple[int, "Node"]
type Tree = dict[str, Tree] | None
Loop = Loop2
Loop2 = Loop
Big = Union[int, str]

def f(
    int_: int, float_: float, bool_: bool, str_: str, none: None, quoted: "int",
    li: list[int], ll: list[list[float]], lu: list[Unknown], l: list, tl: List[str], ta: t.List["Node"],
    d: dict[str, int], dn: dict[str, Node], dd: dict, st: set[str],
    tu: tuple[int, str], ti: tuple[int, int], tv: tuple[int, ...], te: tuple[()], ts: tuple[int, *tuple[str, ...]],
    on: Optional[Node], n1: Node | None, n2: "Node | None", n3: None | Node, n4: Union[Node, None], n5: t.Optional[int],
    u1: int | str, u2: int | None | str, u3: Union[int, bool],
    c: Node, ci: Node.Inner, p: Point, sp: shapes.Point, v: V, ag: Again, leaf: Leaf, sub: pkg.sub.Deep, s2d: s2.Deep,
    late: Late, movie: Movie, uid: UserId, pair: Pair, tree: Tree, loop: Loop, big: Big,
    seq: Sequence[int], fn: Callable[[int], int], any: Any, obj: object, complex_: complex, bytes_: bytes, ba: bytearray, num: 5, bad: "int[",
    fin: Final[int], ann: t.Annotated[float, "x"],
    l5: list[list[list[list[list[int]]]]],
): pass
`,
		"shapes.py": `class Point:
    pass
Vec = tuple[float, float]
from again import Again
`,
		"again.py": `from shapes import Point as Again
`,
		"late.py": `class Late: pass
`,
		"pkg/__init__.py": `from .sub import Deep as Leaf
`,
		"pkg/sub.py": `class Deep: pass
`,
	})
	s := scopes["__main__"]
	got := parameterAnnotations(t, pp.byName["__main__"].ast)
	for name, want := range map[string]string{
		"int_": "int", "float_": "float", "bool_": "bool", "str_": "str", "none": "None", "quoted": "int",
		"li": "list[int]", "ll": "list[list[float]]", "lu": "list[object]", "l": "list[object]", "tl": "list[str]", "ta": "list[__main__:Node]",
		"d": "dict[str, int]", "dn": "dict[str, __main__:Node]", "dd": "dict[object, object]", "st": "set[str]",
		"tu": "tuple[int, str]", "ti": "tuple[int, int]", "tv": "tuple[int, ...]", "te": "tuple[()]", "ts": "tuple[object, ...]",
		"on": "__main__:Node | None", "n1": "__main__:Node | None", "n2": "__main__:Node | None", "n3": "__main__:Node | None",
		"n4": "__main__:Node | None", "n5": "int | None",
		"u1": "-", "u2": "-", "u3": "-",
		"c": "__main__:Node", "ci": "__main__:Node.Inner", "p": "shapes:Point", "sp": "shapes:Point", "v": "tuple[float, float]",
		"ag": "shapes:Point", "leaf": "pkg.sub:Deep", "sub": "pkg.sub:Deep", "s2d": "pkg.sub:Deep",
		"late": "late:Late", "movie": "dict[str, object]", "uid": "int", "pair": "tuple[int, __main__:Node]",
		"tree": "dict[str, object] | None", "loop": "-", "big": "-",
		"seq": "-", "fn": "-", "any": "-", "obj": "-", "complex_": "-", "bytes_": "bytes", "ba": "bytearray", "num": "-", "bad": "-",
		"fin": "int", "ann": "float", "l5": "list[list[list[object]]]",
	} {
		e := got[name]
		if e == nil {
			t.Errorf("%s: no such parameter", name)
			continue
		}
		typ, ok := s.annotation(e)
		have := typ.String()
		if !ok {
			have = "-"
			if typ.Kind != KindObject {
				t.Errorf("%s: %s without a type", name, typ)
			}
		}
		if have != want {
			t.Errorf("%s: %s, want %s", name, have, want)
		}
	}
}

// TestAnnotationsOfOneModule: a module picked by itself has its classes by
// their qualnames, and nothing of the modules that it imports.
func TestAnnotationsOfOneModule(t *testing.T) {
	src := `from shapes import Point
class Node: pass
def f(n: Node, p: Point, l: "list[Node]"): pass
`
	m, code, err := pyimports.Compile("m.py", []byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newClassScope(m, scanImportBindings(m, code, ""), nil, nil)
	es := parameterAnnotations(t, m)
	for name, want := range map[string]string{"n": "Node", "p": "object", "l": "list[Node]"} {
		if typ, _ := s.annotation(es[name]); typ.String() != want {
			t.Errorf("%s: %s, want %s", name, typ, want)
		}
	}
}

// classTableOf returns the class table of a program.
func classTableOf(t *testing.T, entry string, files map[string]string) *classTable {
	t.Helper()
	pp, _ := testScopes(t, entry, files)
	var units []*pickUnit
	for _, f := range pp.files {
		f.unit = preparePickUnit(f.path, f.ast, f.code, pp, f)
		units = append(units, f.unit)
	}
	return linkClasses(units)
}

func classNames(cs []*class) string {
	var names []string
	for _, c := range cs {
		names = append(names, c.key)
	}
	return strings.Join(names, " ")
}

func TestClassTable(t *testing.T) {
	table := classTableOf(t, "app.py", map[string]string{
		"app.py": `import enum
from abc import ABC, abstractmethod
from dataclasses import dataclass
from typing import ClassVar, Generic, TypeVar
from shapes import Shape as S
import shapes, threading

class Base(ABC):
    n = 0
    label: str = "base"
    def __init__(self, v):
        self.v: float = v
        if v:
            self.w: "list[int]" = []
        self.u = v
    @abstractmethod
    def run(self): ...
    def name(self): return self.label

class A(Base):
    def run(self): return 1
    def other(self): pass

class B(Base):
    def run(self): return 2
    name = None

class C(A, B):
    n = 1.5
    def run(self): return 3

class D(S):
    def area(self): return 0

class E(shapes.Shape):
    __private = 3
    def __hidden(self): pass

class G(Generic[TypeVar("T")]):
    pass

class H(G[int], tag=1):
    pass

class Color(enum.IntEnum):
    RED = 1

class T(threading.Thread):
    pass

class M(metaclass=ABC):
    pass

@dataclass(frozen=True)
class P:
    x: float
    y: float = 0.0
    kind: ClassVar[str] = "p"
    left: "P | None" = None
    pair: tuple = (1, "a")

@threading.local
class Q:
    pass

class X(A, Base): pass
class Y(Base, A): pass
class Loop(Loop): pass
`,
		"shapes.py": `class Shape:
    def area(self): raise NotImplementedError
    def scale(self): return self.area()
`,
	})
	for _, tt := range []struct{ key, mro, family, flags string }{
		{"__main__:Base", "__main__:Base", "__main__:Base __main__:A __main__:C __main__:B __main__:X __main__:Y", ""},
		{"__main__:C", "__main__:C __main__:A __main__:B __main__:Base", "__main__:C __main__:A __main__:B __main__:Base", ""},
		{"__main__:D", "__main__:D shapes:Shape", "__main__:D shapes:Shape", ""},
		{"shapes:Shape", "shapes:Shape", "shapes:Shape __main__:D __main__:E", ""},
		{"__main__:H", "__main__:H __main__:G", "__main__:H __main__:G", ""},
		{"__main__:Color", "__main__:Color", "__main__:Color", "outside enum"},
		{"__main__:T", "__main__:T", "__main__:T", "outside"},
		{"__main__:M", "__main__:M", "__main__:M", ""},
		{"__main__:P", "__main__:P", "__main__:P", ""},
		{"__main__:Q", "__main__:Q", "__main__:Q", "outside"},
		{"__main__:Loop", "__main__:Loop", "__main__:Loop", "outside"},
	} {
		c := table.classes[tt.key]
		if c == nil {
			t.Errorf("no class %s", tt.key)
			continue
		}
		if got := classNames(c.mro); got != tt.mro {
			t.Errorf("%s: MRO %s, want %s", tt.key, got, tt.mro)
		}
		family := strings.Fields(classNames(c.family))
		want := strings.Fields(tt.family)
		slices.Sort(family)
		slices.Sort(want)
		if !slices.Equal(family, want) {
			t.Errorf("%s: family %s, want %s", tt.key, family, want)
		}
		flags := strings.TrimSpace(map[bool]string{true: "outside "}[c.outside] + map[bool]string{true: "enum"}[c.enum])
		if flags != tt.flags {
			t.Errorf("%s: %q, want %q", tt.key, flags, tt.flags)
		}
	}
	for _, tt := range []struct{ class, name, want string }{
		{"Base", "run", "Base.run A.run C.run B.run"},
		{"A", "run", "A.run C.run"},
		{"C", "run", "C.run"},
		{"Base", "name", "Base.name"},
		{"B", "name", ""},
		{"D", "scale", "Shape.scale"},
		{"E", "_E__hidden", "E.__hidden"},
		{"E", "__hidden", ""},
		{"Base", "nothing", ""},
	} {
		var got []string
		for _, d := range table.classes["__main__:"+tt.class].methods(tt.name) {
			got = append(got, d.qualname)
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("%s.%s: %s, want %s", tt.class, tt.name, s, tt.want)
		}
	}
	for _, tt := range []struct{ class, name, want string }{
		{"Base", "n", "object"}, // 0 here and 1.5 in C
		{"Base", "label", "str"},
		{"Base", "v", "float"},
		{"A", "v", "float"},
		{"C", "w", "list[int]"},
		{"Base", "u", "-"}, // only a store says what it holds
		{"Base", "run", "-"},
		{"E", "_E__private", "int"},
		{"P", "x", "float"},
		{"P", "y", "float"},
		{"P", "kind", "str"},
		{"P", "left", "__main__:P | None"},
		{"P", "pair", "tuple[int, str]"},
	} {
		typ, ok := table.classes["__main__:"+tt.class].field(tt.name)
		got := typ.String()
		if !ok || typ.Kind == KindNever {
			got = "-"
		}
		if got != tt.want {
			t.Errorf("%s.%s: %s, want %s", tt.class, tt.name, got, tt.want)
		}
	}
}

func TestRefine(t *testing.T) {
	node := InstanceOf("Node")
	for _, tt := range []struct {
		declared, seen Type
		want           string
	}{
		{Type{}, Type{}, "never"},
		{Type{}, TypeInt, "int"},
		{TypeFloat, Type{}, "float"},
		{TypeFloat, TypeInt, "int"},
		{TypeFloat, TypeObject, "float"},
		{TypeObject, TypeInt, "int"},
		{OptionalOf(node), TypeNone, "Node | None"},
		{OptionalOf(node), node, "Node | None"},
		{OptionalOf(node), OptionalOf(node), "Node | None"},
		{node, InstanceOf("Other"), "Node"},
		{ListOf(node), ListOf(Type{}), "list[Node]"},
		{ListOf(node), ListOf(TypeObject), "list[Node]"},
		{ListOf(TypeObject), ListOf(TypeInt), "list[int]"},
		{DictOf(TypeStr, TypeObject), DictOf(TypeObject, TypeInt), "dict[str, int]"},
		{TupleOfItems(TypeInt, TypeInt), TupleOf(TypeInt), "tuple[int, int]"},
	} {
		if got := refine(tt.declared, tt.seen).String(); got != tt.want {
			t.Errorf("refine(%s, %s) = %s, want %s", tt.declared, tt.seen, got, tt.want)
		}
	}
}
