package aot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/orochi/internal/ast"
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
    seq: Sequence[int], fn: Callable[[int], int], any: Any, obj: object, bytes_: bytes, num: 5, bad: "int[",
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
		"seq": "-", "fn": "-", "any": "-", "obj": "-", "bytes_": "-", "num": "-", "bad": "-",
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
	m, code, err := compileModuleSource("m.py", []byte(src), nil)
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
