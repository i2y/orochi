package aot

import (
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/parser"
)

// This file reads the names of types and the classes of a program: what an
// annotation says, and which class statement a name means. All of it is a
// guess that the generated code tests where it relies on it: a name can be
// bound to something else when the program runs.

// class is a class statement of the program that no function encloses.
type class struct {
	// key names the class in types (InstanceOf), as functionKey does.
	key      string
	qualname string
	scope    *classScope
	node     *ast.ClassDef

	// The rest is what linkClasses finds (classtable.go).

	// bases are the bases that are classes of the program, and subs the
	// classes of the program that have it as a base.
	bases, subs []*class
	// outside is set when a base, a decorator or the metaclass comes from
	// elsewhere, so that the class can have more attributes than the
	// program names.
	outside bool
	// enum is set for an enumeration, whose attributes are its members, and
	// dataclass for a class that the decorator dataclass gives an __init__,
	// unless it has one.
	enum, dataclass bool
	// exception is set when a base is one of exceptionBases.
	exception bool
	// mro are the class and its bases in the order in which an attribute is
	// looked up. family is mro and the classes that derive from the class,
	// with theirs: all whose methods an instance of the class can have.
	mro, family []*class
	table       *classTable
	// defs are the methods, and attrs what is known of the other attributes
	// that the statements of the class and of its methods name.
	defs  map[string]*defInfo
	attrs map[string]*attribute
}

// classScope is what the top level of a module says of the names of types.
type classScope struct {
	prog *programPick // nil for a module picked by Pick
	file *programFile // nil for a module picked by Pick
	// classes are the class statements by qualname. The first of a name
	// counts.
	classes map[string]*class
	// aliases are the values assigned to names (Vec = tuple[float, float])
	// and those of type statements.
	aliases map[string]*typeAlias
	imports map[string][]*importBinding
}

// typeAlias is a name bound to an expression that may be a type.
type typeAlias struct {
	scope *classScope
	value ast.ExprTy
	// state is 0 before the expression was read, 1 while it is read, and 2
	// after that, when typ and ok are what it says.
	state uint8
	typ   Type
	ok    bool
}

func newClassScope(m *ast.Module, imports map[string][]*importBinding, prog *programPick, file *programFile) *classScope {
	s := &classScope{prog: prog, file: file, classes: map[string]*class{}, aliases: map[string]*typeAlias{}, imports: imports}
	s.collect(m.Body, "")
	return s
}

// scopeOf returns the scope of the module file of the program.
func (pp *programPick) scopeOf(file *programFile) *classScope {
	if file.scope == nil {
		file.scope = newClassScope(file.ast, scanImportBindings(file.ast, file.code, file.packageName()), pp, file)
	}
	return file.scope
}

// collect adds the classes and the aliases of the statements of a module or,
// with the prefix of its qualname, of a class.
func (s *classScope) collect(body []ast.StmtTy, prefix string) {
	alias := func(target, value ast.ExprTy) {
		if n, ok := target.(*ast.Name); ok && value != nil && prefix == "" && s.aliases[n.Id] == nil {
			s.aliases[n.Id] = &typeAlias{scope: s, value: value}
		}
	}
	for _, x := range body {
		switch x := x.(type) {
		case *ast.ClassDef:
			q := prefix + x.Name
			if s.classes[q] == nil {
				s.classes[q] = &class{key: functionKey(s.file, q), qualname: q, scope: s, node: x}
				s.collect(x.Body, q+".")
			}
		case *ast.Assign:
			if len(x.Targets) == 1 {
				alias(x.Targets[0], x.Value)
			}
		case *ast.AnnAssign:
			alias(x.Target, x.Value)
		case *ast.TypeAlias:
			alias(x.Name, x.Value)
		case *ast.If:
			s.collect(x.Body, prefix)
			s.collect(x.Orelse, prefix)
		case *ast.With:
			s.collect(x.Body, prefix)
		case *ast.Try:
			s.collect(x.Body, prefix)
			for _, h := range x.Handlers {
				if h, ok := h.(*ast.ExceptHandler); ok {
					s.collect(h.Body, prefix)
				}
			}
			s.collect(x.Orelse, prefix)
			s.collect(x.Finalbody, prefix)
		}
	}
}

// symbol is what a name or a dotted name means: a class, an alias or a module
// of the program, or the full name of something else (typing.Optional,
// builtins.int).
type symbol struct {
	class  *class
	alias  *typeAlias
	module *classScope
	name   string
}

// maxReexports is how many modules a name is followed through.
const maxReexports = 32

// lookup returns what the name means at the top level of the module.
func (s *classScope) lookup(name string, depth int) symbol {
	if c := s.classes[name]; c != nil {
		return symbol{class: c}
	}
	if a := s.aliases[name]; a != nil {
		return symbol{alias: a}
	}
	if bs := s.imports[name]; len(bs) > 0 && depth < maxReexports {
		b := bs[0]
		if b.kind == bindModule {
			return s.moduleSymbol(b.module)
		}
		if s.prog != nil {
			if f := s.prog.byName[b.module]; f != nil {
				scope := s.prog.scopeOf(f)
				if x := scope.lookup(b.attr, depth+1); x.name != "builtins."+b.attr {
					return x
				}
			}
		}
		return s.moduleSymbol(b.module + "." + b.attr)
	}
	return symbol{name: "builtins." + name}
}

// moduleSymbol returns the module of the program with that name, or the name:
// for one of typing_extensions the one that it has in typing.
func (s *classScope) moduleSymbol(name string) symbol {
	if s.prog != nil {
		if f := s.prog.byName[name]; f != nil {
			return symbol{module: s.prog.scopeOf(f), name: name}
		}
	}
	if rest, ok := strings.CutPrefix(name, "typing_extensions."); ok {
		name = "typing." + rest
	}
	return symbol{name: name}
}

// symbol returns what the name or the dotted name e means.
func (s *classScope) symbol(e ast.ExprTy) (symbol, bool) {
	switch e := e.(type) {
	case *ast.Name:
		return s.lookup(e.Id, 0), true
	case *ast.Attribute:
		base, ok := s.symbol(e.Value)
		switch {
		case !ok:
			return symbol{}, false
		case base.class != nil:
			c := base.class.scope.classes[base.class.qualname+"."+e.Attr]
			return symbol{class: c}, c != nil
		case base.alias != nil:
			return symbol{}, false
		case base.module != nil:
			if x := base.module.lookup(e.Attr, 0); x.name != "builtins."+e.Attr {
				return x, true
			}
		}
		return s.moduleSymbol(base.name + "." + e.Attr), true
	}
	return symbol{}, false
}

// typeNames are the types of the names of types outside the program.
var typeNames = map[string]Type{
	"builtins.int":       TypeInt,
	"builtins.float":     TypeFloat,
	"builtins.bool":      TypeBool,
	"builtins.str":       TypeStr,
	"builtins.bytes":     TypeBytes,
	"builtins.bytearray": TypeByteArray,
	"typing.Text":        TypeStr,
	"builtins.list":      ListOf(TypeObject),
	"typing.List":        ListOf(TypeObject),
	"builtins.tuple":     TupleOf(TypeObject),
	"typing.Tuple":       TupleOf(TypeObject),
	"builtins.set":       SetOf(TypeObject),
	"typing.Set":         SetOf(TypeObject),
	"builtins.dict":      DictOf(TypeObject, TypeObject),
	"typing.Dict":        DictOf(TypeObject, TypeObject),
}

// annotation returns the type that the annotation e of the module says, a
// guess; false when it says nothing that the types here can hold, and the
// value is any object.
func (s *classScope) annotation(e ast.ExprTy) (Type, bool) {
	switch e := e.(type) {
	case *ast.Constant:
		switch v := e.Value.(type) {
		case ast.NoneType:
			return TypeNone, true
		case ast.Str:
			if x := parseAnnotation(string(v)); x != nil {
				return s.annotation(x)
			}
		}
	case *ast.Name, *ast.Attribute:
		x, ok := s.symbol(e)
		switch {
		case !ok:
		case x.class != nil:
			return x.class.typ()
		case x.alias != nil:
			return x.alias.annotation()
		case x.module == nil:
			if t, ok := typeNames[x.name]; ok {
				return t, true
			}
		}
	case *ast.BinOp:
		if e.Op == ast.BitOr {
			return s.union(e.Left, e.Right)
		}
	case *ast.Subscript:
		return s.subscript(e)
	case *ast.Call:
		// NewType("UserId", int): its values are ints.
		if x, ok := s.symbol(e.Func); ok && x.name == "typing.NewType" && len(e.Args) == 2 {
			return s.annotation(e.Args[1])
		}
	}
	return TypeObject, false
}

// item returns the type of the items of a container annotated with e.
func (s *classScope) item(e ast.ExprTy) Type {
	if t, ok := s.annotation(e); ok {
		return t
	}
	return TypeObject
}

// union returns the type of a value that one of the annotations says.
func (s *classScope) union(es ...ast.ExprTy) (Type, bool) {
	var t Type
	for _, e := range es {
		x, ok := s.annotation(e)
		if !ok {
			return TypeObject, false
		}
		t = Join(t, x)
	}
	return t, t.Kind != KindObject && t.Kind != KindNever
}

// subscript returns the type that a generic type with its arguments says.
func (s *classScope) subscript(e *ast.Subscript) (Type, bool) {
	args := []ast.ExprTy{e.Slice}
	tuple, isTuple := e.Slice.(*ast.Tuple)
	if isTuple {
		args = tuple.Elts
	}
	x, ok := s.symbol(e.Value)
	switch {
	case !ok:
		return TypeObject, false
	case x.class != nil:
		return x.class.typ()
	case x.alias != nil:
		return x.alias.annotation()
	}
	switch x.name {
	case "builtins.list", "typing.List":
		if len(args) == 1 {
			return ListOf(s.item(args[0])), true
		}
	case "builtins.set", "typing.Set":
		if len(args) == 1 {
			return SetOf(s.item(args[0])), true
		}
	case "builtins.dict", "typing.Dict":
		if len(args) == 2 {
			return DictOf(s.item(args[0]), s.item(args[1])), true
		}
	case "builtins.tuple", "typing.Tuple":
		if len(args) == 2 && isEllipsis(args[1]) && !isEllipsis(args[0]) {
			return TupleOf(s.item(args[0])), true
		}
		if slices.ContainsFunc(args, isEllipsis) {
			return TypeObject, false
		}
		items := make([]Type, len(args))
		for i, a := range args {
			if _, ok := a.(*ast.Starred); ok {
				return TupleOf(TypeObject), true
			}
			items[i] = s.item(a)
		}
		return TupleOfItems(items...), true
	case "typing.Optional":
		if len(args) == 1 {
			if t, ok := s.annotation(args[0]); ok {
				return OptionalOf(t), true
			}
		}
	case "typing.Union":
		return s.union(args...)
	case "typing.Final", "typing.ClassVar", "typing.Annotated", "dataclasses.InitVar":
		if len(args) > 0 {
			return s.annotation(args[0])
		}
	}
	return TypeObject, false
}

func isEllipsis(e ast.ExprTy) bool {
	c, ok := e.(*ast.Constant)
	return ok && c.Value == ast.Ellipsis
}

// parseAnnotation returns the expression that a quoted annotation holds, or
// nil.
func parseAnnotation(src string) ast.ExprTy {
	mod, exc := parser.ParseString([]byte(src), "<annotation>", parser.Py_eval_input,
		&parser.PyCompilerFlags{CfFlags: parser.PyCF_SOURCE_IS_UTF8, CfFeatureVersion: parser.PY_MINOR_VERSION}, nil)
	if exc != nil {
		return nil
	}
	if e, ok := mod.(*ast.Expression); ok {
		return e.Body
	}
	return nil
}

// annotation returns the type that the value of the alias says.
func (a *typeAlias) annotation() (Type, bool) {
	switch a.state {
	case 0:
		a.state = 1
		a.typ, a.ok = a.scope.annotation(a.value)
		a.state = 2
	case 1:
		// The alias names itself.
		return TypeObject, false
	}
	return a.typ, a.ok
}

// typ returns the type of the instances of the class.
func (c *class) typ() (Type, bool) {
	for _, b := range c.node.Bases {
		if x, ok := c.scope.symbol(b); ok && x.name == "typing.TypedDict" {
			return DictOf(TypeStr, TypeObject), true
		}
	}
	return c.instance(), true
}

// instance returns the type of an instance of the class.
func (c *class) instance() Type { return Type{Kind: KindInstance, Name: c.key, class: c} }
