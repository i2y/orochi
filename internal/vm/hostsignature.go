// The declared parameters of the functions of the host (the root package's
// HostFunction.Signature and ClassDef.Signatures): their text, which is that of
// the parameters of a def, and the binding of the arguments of a call to them.
//
// orochi: CPython has no counterpart. Argument Clinic makes the parser of each C
// function before the program is built; here the function gets a def of its own,
// whose body is never run, and initialize_locals binds the arguments of a call to
// its parameters. So a call fails as a call of the def does.

package vm

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/compiler"
	"github.com/i2y/orochi/internal/parser"
)

// HostParams are the declared parameters of a function of the host, which all
// the interpreters share.
type HostParams struct {
	// names are the names of the parameters, in order. The first posonly are
	// positional-only, those from positional on are keyword-only.
	names               []string
	posonly, positional int
	// defaults has the default value of each parameter, or nil.
	defaults []ast.ConstantValue
	// text has the parameters as __text_signature__ shows them, but without
	// the parentheses.
	text string
}

// ParseHostParams returns the parameters that params declares: what stands in the
// parentheses of a def. A default value is a literal, and neither *args, **kwargs
// nor annotations are taken.
func ParseHostParams(params string) (*HostParams, error) {
	const before = "def f("
	// The line break ends a comment.
	src := before + params + "\n): pass\n"
	flags := PyCF_SOURCE_IS_UTF8
	mod, exc := parser.ParseString([]byte(src), "<signature>", Py_file_input,
		&parser.PyCompilerFlags{CfFlags: flags, CfFeatureVersion: _PyCompilerFlags_INIT().CfFeatureVersion}, nil)
	if exc != nil {
		return nil, errors.New(exc.Msg)
	}
	// Text that closes the parenthesis makes something else than the one def.
	m, ok := mod.(*ast.Module)
	if !ok || len(m.Body) != 1 {
		return nil, errors.New("it is not the parameters of a def")
	}
	f, ok := m.Body[0].(*ast.FunctionDef)
	if !ok || f.Returns != nil || len(f.Body) != 1 {
		return nil, errors.New("it is not the parameters of a def")
	}
	if _, ok := f.Body[0].(*ast.Pass); !ok {
		return nil, errors.New("it is not the parameters of a def")
	}
	a := f.Args
	if a.Vararg != nil || a.Kwarg != nil {
		return nil, errors.New("*args and **kwargs are not supported")
	}

	p := &HostParams{posonly: len(a.Posonlyargs), positional: len(a.Posonlyargs) + len(a.Args)}
	args := slices.Concat(a.Posonlyargs, a.Args, a.Kwonlyargs)
	exprs := make([]ast.ExprTy, p.positional-len(a.Defaults), len(args))
	exprs = append(append(exprs, a.Defaults...), a.KwDefaults...)
	lines := strings.SplitAfter(src, "\n")
	var parts []string
	for i, arg := range args {
		name := string(arg.Arg)
		if arg.Annotation != nil {
			return nil, fmt.Errorf("parameter %s has an annotation", name)
		}
		if name == "__debug__" || slices.Contains(p.names, name) {
			return nil, fmt.Errorf("parameter %s is not possible, or there twice", name)
		}
		if i == p.positional {
			parts = append(parts, "*")
		}
		part := name
		var value ast.ConstantValue
		if e := exprs[i]; e != nil {
			if value, ok = literalValue(e); !ok {
				return nil, fmt.Errorf("the default value of %s is not a literal", name)
			}
			loc := e.(interface{ GetLoc() *ast.Loc }).GetLoc()
			if loc.Lineno != loc.EndLineno {
				return nil, fmt.Errorf("the default value of %s has more than one line", name)
			}
			part += "=" + lines[loc.Lineno-1][loc.ColOffset:loc.EndColOffset]
		}
		p.names = append(p.names, name)
		p.defaults = append(p.defaults, value)
		if parts = append(parts, part); i == p.posonly-1 {
			parts = append(parts, "/")
		}
	}
	p.text = strings.Join(parts, ", ")
	return p, nil
}

// literalValue returns the value of e, a constant, a negative number or a tuple of
// such, and whether it is one.
func literalValue(e ast.ExprTy) (ast.ConstantValue, bool) {
	switch e := e.(type) {
	case *ast.Constant:
		return e.Value, true
	case *ast.UnaryOp:
		if e.Op != ast.USub {
			return nil, false
		}
		v, _ := literalValue(e.Operand)
		switch v := v.(type) {
		case *big.Int:
			return new(big.Int).Neg(v), true
		case float64:
			return -v, true
		case complex128:
			return -v, true
		}
	case *ast.Tuple:
		items := make(ast.ConstTuple, len(e.Elts))
		for i, elt := range e.Elts {
			v, ok := literalValue(elt)
			if !ok {
				return nil, false
			}
			items[i] = v
		}
		return items, true
	}
	return nil, false
}

// Names returns the names of the parameters, in order. It must not be changed.
func (p *HostParams) Names() []string { return p.names }

// Text returns the parameters in parentheses.
func (p *HostParams) Text() string { return "(" + p.text + ")" }

// Doc returns the doc of a PyMethodDef or of a type for a function with the
// parameters p: its __text_signature__, with self, "$self" say, as the first
// parameter unless it is "", and its __doc__.
func (p *HostParams) Doc(name, self, doc string) string {
	text := p.text
	if self != "" {
		if p.posonly == 0 {
			self += ", /"
		}
		if text != "" {
			self += ", "
		}
		text = self + text
	}
	return name + "(" + text + SIGNATURE_END_MARKER + doc
}

// function returns a function of ts's interpreter that a def (or, with prefix
// "async ", an async def) with the parameters p and the body makes, or nil with an
// exception set. Its first parameter is self, unless that is "". Its code is of
// the frozen module orochi._async, whose frames are not the program's.
func (p *HostParams) function(ts *ThreadState, prefix, name, qualname, self, body string, globals *DictObject) *PyFunctionObject {
	params := slices.Clone(p.names)
	posonly, positional := p.posonly, p.positional
	if self != "" {
		params = slices.Insert(params, 0, self)
		positional++
		if posonly != 0 {
			posonly++
		}
	}
	if positional < len(params) {
		params = slices.Insert(params, positional, "*")
	}
	if posonly != 0 {
		params = slices.Insert(params, posonly, "/")
	}
	src := prefix + "def f(" + strings.Join(params, ", ") + "): " + body + "\n"
	flags := PyCF_SOURCE_IS_UTF8
	const filename = "<frozen orochi._async>"
	mod, exc := parser.ParseString([]byte(src), filename, Py_file_input,
		&parser.PyCompilerFlags{CfFlags: flags, CfFeatureVersion: _PyCompilerFlags_INIT().CfFeatureVersion}, nil)
	if exc != nil {
		PyErr_SetString(ts, PyExc_SystemError, "the parameters of "+qualname+": "+exc.Msg)
		return nil
	}
	code, exc := compiler.Compile(mod, filename, "exec", &flags, 0, nil, nil)
	if exc != nil {
		PyErr_SetString(ts, PyExc_SystemError, "the parameters of "+qualname+": "+exc.Msg)
		return nil
	}
	module := _PyCode_FromBytecode(ts, code, unicodeFromString(filename))
	if module == nil {
		return nil
	}
	var co *PyCodeObject
	for _, c := range module.coConsts.ObItem {
		if PyCode_Check(c) {
			co = asCode(c)
		}
	}
	if co == nil {
		PyErr_SetString(ts, PyExc_SystemError, "the parameters of "+qualname+" have no code")
		return nil
	}
	co.coName = asStr(PyUnicode_InternFromString(ts, name).value())
	co.coQualname = asStr(PyUnicode_FromString(qualname))
	f := PyFunction_NewWithQualName(ts, co.value(), globals, NULL)
	if f.IsNULL() {
		return nil
	}

	var defaults []Value
	kwdefaults := PyDict_New()
	for i, d := range p.defaults {
		if d == nil {
			continue
		}
		v := ast2obj_constant(ts, nil, d)
		if v.IsNULL() {
			return nil
		}
		if i < p.positional {
			defaults = append(defaults, v)
		} else if PyDict_SetItem(ts, kwdefaults, PyUnicode_InternFromString(ts, p.names[i]).value(), v) < 0 {
			return nil
		}
	}
	if defaults != nil && PyFunction_SetDefaults(ts, f, tupleFromSlice(defaults).value()) < 0 {
		return nil
	}
	if PyDict_GET_SIZE(asDict(kwdefaults)) != 0 && PyFunction_SetKwDefaults(ts, f, kwdefaults) < 0 {
		return nil
	}
	return asFunction(f)
}

// coroutineFunction returns the coroutine function of def, which has declared
// parameters, or NULL with an exception set. newCall makes the awaitable of a
// call from the tuple of the values of the parameters and an empty dict.
func (p *HostParams) coroutineFunction(ts *ThreadState, def *HostFunctionDef, newCall Value) Value {
	name := "new"
	for slices.Contains(p.names, name) || name == def.Self {
		name += "_"
	}
	values := p.names
	if def.Self != "" {
		values = slices.Insert(slices.Clone(values), 0, def.Self)
	}
	body := "return await " + name + "(("
	for _, v := range values {
		body += v + ", "
	}
	body += "), {})"
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__name__", PyUnicode_FromString("orochi._async")) < 0 ||
		PyDict_SetItemString(ts, globals, name, newCall) < 0 {
		return NULL
	}
	f := p.function(ts, "async ", def.Name, def.Qualname, def.Self, body, asDict(globals))
	if f == nil {
		return NULL
	}
	f.funcModule = valueRefOf(PyUnicode_FromString(def.Module))
	f.funcDoc = valueRefOf(PyUnicode_FromString(def.Doc))
	return ValueOf(f)
}

// HostSignature binds the arguments of the calls of one function of the host, in
// one interpreter, to its parameters. It is used with the GIL.
type HostSignature struct {
	params               *HostParams
	name, qualname, self string
	// def is the def of the parameters, which the first call that needs it makes.
	def *PyFunctionObject
}

// NewHostSignature returns the HostSignature of the function name with the
// parameters p. The errors of its calls name it qualname. self is the name of the
// first parameter of a method, which is none of p, or "".
func NewHostSignature(p *HostParams, name, qualname, self string) *HostSignature {
	return &HostSignature{params: p, name: name, qualname: qualname, self: self}
}

// Bind returns the values of the parameters for a call with args, whose last are
// those of the keywords kwnames: one for each parameter, in the order of the
// declaration. For a method, self is the value of its first parameter, which
// neither args nor the result has. It returns false with an exception set, the
// TypeError that a call of a def raises, when the arguments do not fit. The result
// can be args.
func (s *HostSignature) Bind(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) ([]Value, bool) {
	p := s.params
	if kwnames == nil && len(args) == p.positional && len(args) == len(p.names) {
		return args, true
	}
	if s.def == nil {
		if s.def = p.function(ts, "", s.name, s.qualname, s.self, "pass", asDict(PyDict_New())); s.def == nil {
			return nil, false
		}
	}
	first := 0
	if s.self != "" {
		first = 1
		args = slices.Insert(slices.Clip(args), 0, self)
	}
	argcount := len(args)
	if kwnames != nil {
		argcount -= PyTuple_GET_SIZE(kwnames)
	}
	locals := make([]Value, s.def.funcCode.coNlocalsplus)
	if initialize_locals(ts, s.def, locals, args, argcount, kwnames, nil) < 0 {
		return nil, false
	}
	return locals[first:], true
}
