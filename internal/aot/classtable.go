package aot

import (
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// This file makes the table of the classes of a program: their bases, their
// methods, and what their attributes hold. Like the types of annotations, all
// of it is a guess for the generated code, which tests at run time what an
// object is and what an attribute holds.

// classTable is the classes of a program (or of the module that Pick
// picks).
type classTable struct {
	classes map[string]*class // by their keys
	order   []*class          // in the order of the modules and of the qualnames
	// loose are the types of the values that the program stores in the
	// attributes of objects of which the analysis does not know the class, by
	// the names of the attributes.
	loose map[string]*attribute
	// bound are the methods that code loads from instances, by the names of
	// their types (KindBound).
	bound map[string]*boundMethod
	// withAttrs and withMethods keep what withAttr and withMethod return for a
	// name, as they look at every class: until a class gets the attribute.
	withAttrs, withMethods map[string][]*class
	// spaces are the memory of the analyses that have ended.
	spaces []*space
}

// attribute is what is known of the attribute that a class statement and its
// methods name.
type attribute struct {
	// declared is the type of an annotation; KindNever without one that
	// says something.
	declared Type
	// value is the type of the value that the class itself has, KindNever
	// for none.
	value Type
	// stored is the type of the values that the functions of the program
	// store in the attribute of instances of the class. It grows while they
	// are analyzed.
	stored Type
	// any is set when the program reads the attribute and nothing says that
	// it is there.
	any bool
	// property is set when the class statement makes the attribute by a call of
	// property: neither the object nor the class has its value then.
	property bool
}

// special reports whether an attribute of the instances of the class is no
// value of the object, as far as its class statement tells: a function, a
// property.
func (c *class) special(name string) bool {
	x := c.attrs[name]
	return c.defs[name] != nil || x != nil && x.property
}

// plainOutside are the names of the bases outside the program that add no
// attribute, and of decorators and metaclasses that change none.
var plainOutside = map[string]bool{
	"builtins.object": true, "abc.ABC": true, "abc.ABCMeta": true, "builtins.type": true, "typing.Generic": true, "typing.Protocol": true,
	"dataclasses.dataclass": true, "functools.total_ordering": true, "typing.final": true, "typing.runtime_checkable": true,
}

// enumBases are the names of the enumerations of the module enum.
var enumBases = map[string]bool{
	"enum.Enum": true, "enum.IntEnum": true, "enum.StrEnum": true, "enum.Flag": true, "enum.IntFlag": true, "enum.ReprEnum": true,
}

// exceptionBases are the builtin exceptions whose __init__ is that of
// BaseException, which keeps the arguments and does no more.
var exceptionBases = map[string]bool{
	"BaseException": true, "Exception": true, "ArithmeticError": true, "AssertionError": true, "BufferError": true, "EOFError": true,
	"FloatingPointError": true, "GeneratorExit": true, "IndexError": true, "KeyError": true, "KeyboardInterrupt": true, "LookupError": true,
	"NotImplementedError": true, "OverflowError": true, "RecursionError": true, "ReferenceError": true, "RuntimeError": true,
	"StopAsyncIteration": true, "SystemError": true, "TypeError": true, "ValueError": true, "ZeroDivisionError": true,
	"Warning": true, "UserWarning": true, "DeprecationWarning": true, "RuntimeWarning": true,
}

// linkClasses makes the class table of the modules.
func linkClasses(units []*pickUnit) *classTable {
	table := &classTable{classes: map[string]*class{}, loose: map[string]*attribute{}, bound: map[string]*boundMethod{},
		withAttrs: map[string][]*class{}, withMethods: map[string][]*class{}}
	for _, u := range units {
		defs := map[ast.StmtTy]*defInfo{}
		for _, d := range u.defs {
			defs[d.node.(ast.StmtTy)] = d
		}
		scope := u.mi.scope
		names := make([]string, 0, len(scope.classes))
		for q := range scope.classes {
			names = append(names, q)
		}
		slices.Sort(names)
		for _, q := range names {
			c := scope.classes[q]
			c.table = table
			c.link(defs)
			table.classes[c.key] = c
			table.order = append(table.order, c)
		}
		u.mi.classes = table
	}
	for _, c := range table.order {
		for _, b := range c.bases {
			b.subs = append(b.subs, c)
		}
	}
	for _, c := range table.order {
		c.linearize(map[*class]bool{})
	}
	for _, c := range table.order {
		seen := map[*class]bool{}
		var add func(d *class)
		add = func(d *class) {
			if seen[d] {
				return
			}
			seen[d] = true
			for _, b := range d.mro {
				if !slices.Contains(c.family, b) {
					c.family = append(c.family, b)
				}
			}
			for _, s := range d.subs {
				add(s)
			}
		}
		add(c)
	}
	return table
}

// link reads the class statement and its methods.
func (c *class) link(defs map[ast.StmtTy]*defInfo) {
	c.defs, c.attrs = map[string]*defInfo{}, map[string]*attribute{}
	for _, b := range c.node.Bases {
		if sub, ok := b.(*ast.Subscript); ok {
			b = sub.Value // Base[int]
		}
		switch x, ok := c.scope.symbol(b); {
		case !ok:
			c.outside = true
		case x.class != nil && x.class != c:
			if !slices.Contains(c.bases, x.class) {
				c.bases = append(c.bases, x.class)
			}
		case enumBases[x.name]:
			c.enum, c.outside = true, true
		case !plainOutside[x.name]:
			c.outside, c.exception = true, c.exception || exceptionBases[strings.TrimPrefix(x.name, "builtins.")]
		}
	}
	for _, kw := range c.node.Keywords {
		switch kw.Arg {
		default:
			continue // for __init_subclass__
		case "": // **keywords
		case "metaclass":
			if x, ok := c.scope.symbol(kw.Value); ok && plainOutside[x.name] {
				continue
			}
		}
		c.outside = true
	}
	for _, d := range c.node.DecoratorList {
		if call, ok := d.(*ast.Call); ok {
			d = call.Func
		}
		x, ok := c.scope.symbol(d)
		if !ok || !plainOutside[x.name] {
			c.outside = true
		}
		c.dataclass = c.dataclass || x.name == "dataclasses.dataclass"
	}
	c.collect(c.node.Body, defs)
}

// slotted reports whether c or one of its bases in the program has __slots__.
func (c *class) slotted() bool {
	return slices.ContainsFunc(c.mro, func(k *class) bool { return k.attrs["__slots__"] != nil })
}

// attr returns what is known of the attribute that c names, made when it is
// not there yet.
func (c *class) attr(name string) *attribute {
	x := c.attrs[name]
	if x == nil {
		x = &attribute{}
		c.attrs[name] = x
		delete(c.table.withAttrs, name)
	}
	return x
}

// mangle returns the name that the compiler gives the private name in the
// body of the class (_Py_Mangle): self.__x is self._C__x. The names of the
// bytecode have it already.
func (c *class) mangle(name string) string {
	own := strings.TrimLeft(c.qualname[strings.LastIndexByte(c.qualname, '.')+1:], "_")
	if !strings.HasPrefix(name, "__") || strings.HasSuffix(name, "__") || strings.Contains(name, ".") || own == "" {
		return name
	}
	return "_" + own + name
}

// collect reads the statements of the class body.
func (c *class) collect(body []ast.StmtTy, defs map[ast.StmtTy]*defInfo) {
	set := func(target, value ast.ExprTy) {
		if n, ok := target.(*ast.Name); ok && value != nil {
			name := c.mangle(n.Id)
			x := c.attr(name)
			x.value = Join(x.value, c.scope.valueType(value))
			x.property = false
			if call, ok := value.(*ast.Call); ok {
				f, _ := c.scope.symbol(call.Func)
				x.property = f.name == "builtins.property"
			}
			delete(c.defs, name)
		}
	}
	def := func(s ast.StmtTy, name string) {
		if d := defs[s]; d != nil {
			c.defs[c.mangle(name)] = d
		}
	}
	for _, s := range body {
		switch s := s.(type) {
		case *ast.FunctionDef:
			def(s, s.Name)
			if args := append(slices.Clone(s.Args.Posonlyargs), s.Args.Args...); len(args) > 0 {
				c.declarations(s.Body, args[0].Arg)
			}
		case *ast.AsyncFunctionDef:
			def(s, s.Name)
			if args := append(slices.Clone(s.Args.Posonlyargs), s.Args.Args...); len(args) > 0 {
				c.declarations(s.Body, args[0].Arg)
			}
		case *ast.ClassDef:
			c.attr(c.mangle(s.Name)).value = TypeObject
		case *ast.Assign:
			for _, t := range s.Targets {
				set(t, s.Value)
			}
		case *ast.AnnAssign:
			if n, ok := s.Target.(*ast.Name); ok {
				c.declare(n.Id, s.Annotation)
			}
			set(s.Target, s.Value)
		case *ast.If:
			c.collect(s.Body, defs)
			c.collect(s.Orelse, defs)
		case *ast.Try:
			c.collect(s.Body, defs)
			for _, h := range s.Handlers {
				if h, ok := h.(*ast.ExceptHandler); ok {
					c.collect(h.Body, defs)
				}
			}
			c.collect(s.Orelse, defs)
			c.collect(s.Finalbody, defs)
		}
	}
}

// declare notes the annotation of the attribute name.
func (c *class) declare(name string, annotation ast.ExprTy) {
	x := c.attr(c.mangle(name))
	if t, ok := c.scope.annotation(annotation); ok {
		x.declared = Join(x.declared, t)
	}
}

// declarations reads the annotations of the attributes of self in the
// statements of a method: self.x: int = 0.
func (c *class) declarations(body []ast.StmtTy, self string) {
	for _, s := range body {
		switch s := s.(type) {
		case *ast.AnnAssign:
			if t, ok := s.Target.(*ast.Attribute); ok {
				if n, ok := t.Value.(*ast.Name); ok && n.Id == self {
					c.declare(t.Attr, s.Annotation)
				}
			}
		case *ast.If:
			c.declarations(s.Body, self)
			c.declarations(s.Orelse, self)
		case *ast.For:
			c.declarations(s.Body, self)
			c.declarations(s.Orelse, self)
		case *ast.While:
			c.declarations(s.Body, self)
			c.declarations(s.Orelse, self)
		case *ast.With:
			c.declarations(s.Body, self)
		case *ast.Try:
			c.declarations(s.Body, self)
			for _, h := range s.Handlers {
				if h, ok := h.(*ast.ExceptHandler); ok {
					c.declarations(h.Body, self)
				}
			}
			c.declarations(s.Orelse, self)
			c.declarations(s.Finalbody, self)
		}
	}
}

// valueType returns the type of the value of the expression e in a class
// body.
func (s *classScope) valueType(e ast.ExprTy) Type {
	if c, ok := constantExpr(e); ok {
		switch c.Kind {
		case bytecode.ConstNone:
			return TypeNone
		case bytecode.ConstBool:
			return TypeBool
		case bytecode.ConstInt:
			return TypeInt
		case bytecode.ConstFloat:
			return TypeFloat
		case bytecode.ConstStr:
			return TypeStr
		}
		return TypeObject
	}
	switch e := e.(type) {
	case *ast.List:
		return ListOf(TypeObject)
	case *ast.Dict:
		return DictOf(TypeObject, TypeObject)
	case *ast.Set:
		return SetOf(TypeObject)
	case *ast.Tuple:
		items := make([]Type, len(e.Elts))
		for i, x := range e.Elts {
			items[i] = s.valueType(x)
		}
		return TupleOfItems(items...)
	}
	return TypeObject
}

// linearize computes the MRO of the class (C3). Where there is none, the
// class statement of the program raises TypeError.
func (c *class) linearize(running map[*class]bool) []*class {
	if c.mro != nil || running[c] {
		return c.mro
	}
	running[c] = true
	var lists [][]*class
	for _, b := range c.bases {
		if m := b.linearize(running); m != nil {
			lists = append(lists, slices.Clone(m))
		}
	}
	lists = append(lists, slices.Clone(c.bases))
	mro := []*class{c}
	for {
		var next *class
		for _, l := range lists {
			if len(l) > 0 && !slices.ContainsFunc(lists, func(m []*class) bool { return len(m) > 1 && slices.Contains(m[1:], l[0]) }) {
				next = l[0]
				break
			}
		}
		if next == nil {
			break
		}
		mro = append(mro, next)
		for i, l := range lists {
			if len(l) > 0 && l[0] == next {
				lists[i] = l[1:]
			}
		}
	}
	c.mro = mro
	return mro
}

// commonBase returns the class of the program that a and b both are or derive
// from, the nearest one in their orders of lookup, or nil.
func commonBase(a, b *class) *class {
	if a == nil || b == nil {
		return nil
	}
	var base *class
	least := 0
	for i, c := range a.mro {
		j := slices.Index(b.mro, c)
		if j >= 0 && (base == nil || i+j < least || i+j == least && c.key < base.key) {
			base, least = c, i+j
		}
	}
	return base
}

// method returns the def that the attribute name of an instance of exactly
// the class c is, as the class statements of the program say, or nil.
func (c *class) method(name string) *defInfo {
	for _, b := range c.mro {
		if d := b.defs[name]; d != nil {
			return d
		}
		if x := b.attrs[name]; x != nil && x.value.Kind != KindNever {
			return nil
		}
	}
	return nil
}

// methods returns the different defs that the attribute name is for the
// instances of c and of the classes that derive from it, the one of c first.
func (c *class) methods(name string) []*defInfo {
	var ds []*defInfo
	add := func(k *class) {
		if d := k.method(name); d != nil && !slices.Contains(ds, d) {
			ds = append(ds, d)
		}
	}
	add(c)
	for _, k := range c.family {
		if slices.Contains(k.mro, c) {
			add(k)
		}
	}
	return ds
}

// field returns the type of what the attribute name of the instances of c
// holds: a guess, and KindNever as long as nothing says what it holds. ok is
// false for a method and for what is found in another way than in the object
// or its class, as far as the class statements of the program tell.
func (c *class) field(name string) (t Type, ok bool) {
	var declared, seen Type
	known := false
	for _, k := range c.family {
		if k.special(name) || k.defs["__getattr__"] != nil || k.defs["__getattribute__"] != nil {
			return TypeObject, false
		}
		x := k.attrs[name]
		if x == nil {
			continue
		}
		if x.any {
			return TypeObject, false
		}
		known = true
		if declared.Kind == KindNever {
			declared = x.declared
		}
		seen = Join(Join(seen, x.value), x.stored)
	}
	if !known {
		return Type{}, true
	}
	if x := c.table.loose[name]; x != nil {
		seen = Join(seen, x.stored)
	}
	return refine(declared, seen), true
}

// refine returns the better guess of what an attribute holds that is
// declared to hold a declared (KindNever: it is not) and into which the
// program is seen to store a seen (KindNever: nothing).
func refine(declared, seen Type) Type {
	switch {
	case declared.Kind == KindNever, declared.Kind == KindObject:
		return seen
	case seen.Kind == KindNever, seen.Kind == KindObject:
		return declared
	case declared.Kind == KindOptional:
		// The None, or what is not None, can come from code that is not
		// seen.
		switch seen.Kind {
		case KindNone:
			return declared
		case KindOptional:
			return OptionalOf(refine(*declared.Elem, *seen.Elem))
		}
		return OptionalOf(refine(*declared.Elem, seen))
	case declared.Kind != seen.Kind:
		return seen
	case seen.Items != nil && declared.Items == nil && declared.Elem.Kind == KindObject:
		return seen
	case declared.Elem == nil || seen.Elem == nil || declared.Items != nil || seen.Items != nil:
		return declared
	}
	elem := refine(*declared.Elem, *seen.Elem)
	if declared.Key != nil && seen.Key != nil {
		key := refine(*declared.Key, *seen.Key)
		return typeOf(declared.Kind, &elem, &key)
	}
	return typeOf(declared.Kind, &elem, nil)
}
