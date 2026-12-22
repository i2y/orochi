package aot

import (
	"math/big"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// This file reads what a def statement says: the parameters, their
// annotations and defaults, and the class that a method belongs to.

// paramKind is how a call gives a parameter its value.
type paramKind uint8

const (
	paramPosOnly paramKind = iota // by position
	paramPlain                    // by position or by name
	paramKwOnly                   // by name
	paramArgs                     // *args: the tuple of the positional arguments left over
	paramKwargs                   // **kwargs: the dict of the keyword arguments left over
)

// param is a parameter of a def.
type param struct {
	name string
	kind paramKind
	line int
	// annotation and value are the expressions of the annotation and of the
	// default, nil without one. The value of a default is the one that the
	// def statement computed when it ran (func.__defaults__,
	// func.__kwdefaults__), and code can replace it.
	annotation ast.ExprTy
	value      ast.ExprTy
}

// constant returns the default of p when it is a constant.
func (p *param) constant() (bytecode.Const, bool) {
	if p.value == nil {
		return bytecode.Const{}, false
	}
	return constantExpr(p.value)
}

// constantExpr returns the value of the expression e when it is None, a bool,
// a number that is not complex (with a sign too), a str or a bytes.
func constantExpr(e ast.ExprTy) (bytecode.Const, bool) {
	switch e := e.(type) {
	case *ast.UnaryOp:
		c, ok := constantExpr(e.Operand)
		if !ok || e.Op != ast.USub {
			return bytecode.Const{}, false
		}
		switch {
		case c.Kind == bytecode.ConstFloat:
			return bytecode.Const{Kind: bytecode.ConstFloat, Float: -c.Float}, true
		case c.Kind == bytecode.ConstInt && c.Big == nil:
			return intConst(new(big.Int).Neg(big.NewInt(c.Int))), true
		case c.Kind == bytecode.ConstInt:
			return intConst(new(big.Int).Neg(c.Big)), true
		}
	case *ast.Constant:
		switch v := e.Value.(type) {
		case ast.NoneType:
			return bytecode.Const{Kind: bytecode.ConstNone}, true
		case bool:
			return bytecode.Const{Kind: bytecode.ConstBool, Bool: v}, true
		case *big.Int:
			return intConst(v), true
		case float64:
			return bytecode.Const{Kind: bytecode.ConstFloat, Float: v}, true
		case ast.Str:
			return bytecode.Const{Kind: bytecode.ConstStr, Str: string(v)}, true
		case ast.Bytes:
			return bytecode.Const{Kind: bytecode.ConstBytes, Str: string(v)}, true
		}
	}
	return bytecode.Const{}, false
}

func intConst(x *big.Int) bytecode.Const {
	if x.IsInt64() {
		return bytecode.Const{Kind: bytecode.ConstInt, Int: x.Int64()}
	}
	return bytecode.Const{Kind: bytecode.ConstInt, Big: x}
}

// signature returns the parameters of a def, in the order of their
// registers: those by position, those by name only, *args, **kwargs.
func signature(args *ast.Arguments) []param {
	var sig []param
	add := func(a ast.ArgTy, kind paramKind, value ast.ExprTy) {
		sig = append(sig, param{name: a.Arg, kind: kind, line: a.Lineno, annotation: a.Annotation, value: value})
	}
	for _, a := range args.Posonlyargs {
		add(a, paramPosOnly, nil)
	}
	for _, a := range args.Args {
		add(a, paramPlain, nil)
	}
	// The defaults are those of the last positional parameters.
	first := len(sig) - len(args.Defaults)
	for i, value := range args.Defaults {
		sig[first+i].value = value
	}
	for i, a := range args.Kwonlyargs {
		var value ast.ExprTy
		if i < len(args.KwDefaults) {
			value = args.KwDefaults[i]
		}
		add(a, paramKwOnly, value)
	}
	if args.Vararg != nil {
		add(args.Vararg, paramArgs, nil)
	}
	if args.Kwarg != nil {
		add(args.Kwarg, paramKwargs, nil)
	}
	return sig
}

// paramType returns the type of the parameter i of the def d of mi: a tuple
// and a dict for *args and **kwargs, which are always such; what its
// annotation says; for the first parameter of a method, an instance of the
// class; and any object otherwise.
func (mi *moduleInfo) paramType(d *defInfo, i int) Type {
	p := &d.sig[i]
	t := TypeObject
	if p.annotation != nil {
		// The annotation only chooses the specialization: the entry guards
		// check the arguments (an exact list or tuple), and the compiled code
		// checks each item that it reads. A kind without a guard is any
		// object.
		if a, ok := mi.scope.annotation(p.annotation); ok && layouts[a.Kind].arg != "" {
			t = a
		}
	}
	switch {
	case p.kind == paramArgs:
		return TupleOf(t)
	case p.kind == paramKwargs:
		return DictOf(TypeStr, t)
	case p.annotation == nil && i == 0 && p.kind != paramKwOnly && d.class != "" && !d.takesClass():
		return InstanceOf(functionKey(mi.file, d.class))
	}
	return t
}

// takesClass reports whether the first parameter of the method d is not an
// instance of its class: that of a static method, of a class method and of
// the methods that are one of these without a decorator.
func (d *defInfo) takesClass() bool {
	switch d.name {
	case "__new__", "__init_subclass__", "__class_getitem__":
		return true
	}
	return d.decorated("staticmethod") || d.decorated("classmethod")
}

// parts returns the parameters and the body of the def.
func (d *defInfo) parts() (*ast.Arguments, []ast.StmtTy) {
	if fd, ok := d.node.(*ast.AsyncFunctionDef); ok {
		return fd.Args, fd.Body
	}
	fd := d.node.(*ast.FunctionDef)
	return fd.Args, fd.Body
}

// decorated reports whether the def has the decorator name, a plain name.
func (d *defInfo) decorated(name string) bool {
	for _, e := range d.decorators() {
		if n, ok := e.(*ast.Name); ok && n.Id == name {
			return true
		}
	}
	return false
}

// decorators returns the decorators of the def.
func (d *defInfo) decorators() []ast.ExprTy {
	switch fd := d.node.(type) {
	case *ast.FunctionDef:
		return fd.DecoratorList
	case *ast.AsyncFunctionDef:
		return fd.DecoratorList
	}
	return nil
}

// firstLine is the first line of the def's code object: the one of its first
// decorator, or of the def.
func (d *defInfo) firstLine() int {
	if list := d.decorators(); len(list) > 0 {
		return list[0].GetLoc().Lineno
	}
	return d.line
}

// noEntry returns why no call reaches compiled code of the def, or "": a call
// enters it with positional arguments, one for each parameter
// (aotrt.Func.Entry).
func (d *defInfo) noEntry() (reason Reason, msg string, line int) {
	for i := range d.sig {
		switch p := &d.sig[i]; p.kind {
		case paramArgs:
			return ReasonVarargs, "the parameter *" + p.name, p.line
		case paramKwargs:
			return ReasonKwargs, "the parameter **" + p.name, p.line
		case paramKwOnly:
			return ReasonKwonly, "the keyword-only parameter " + p.name, p.line
		}
	}
	return "", "", 0
}
