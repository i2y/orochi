// Translated from CPython 3.14.6 Python/codegen.c: function and class scopes.

package compiler

import (
	"sort"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

func argCounts(args ast.ArgumentsTy) (posonly, argsn, kwonly int) {
	if args == nil {
		return 0, 0, 0
	}
	return len(args.Posonlyargs), len(args.Args), len(args.Kwonlyargs)
}

// compileFunctionBody is the body half of codegen_function/codegen_make_closure.
func (c *compiler) compileFunctionBody(key any, name string, args ast.ArgumentsTy, body []ast.StmtTy, returns ast.ExprTy, loc location, async bool) (*bytecode.Code, *pyerr.Exception) {
	posonly, argc, kwonly := argCounts(args)
	scope := COMPILE_SCOPE_FUNCTION
	if async {
		scope = COMPILE_SCOPE_ASYNC_FUNCTION
	}
	if name == "<lambda>" {
		scope = COMPILE_SCOPE_LAMBDA
	}
	if !c.enterScope(name, scope, key, loc.Lineno, "", argc, posonly, kwonly) {
		return nil, c.err
	}
	firstInstr := 0
	if c.u.ste.SteHasDocstring {
		doc, ok := getDocString(body)
		if !ok {
			c.exitScope()
			return nil, c.systemError("ste_has_docstring without a docstring")
		}
		firstInstr = 1
		// In a function the docstring is only constant zero; unlike a module or
		// class body it is not stored into __doc__ at runtime.
		c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: cleanDoc(string(doc))})
	}
	addStop := c.u.ste.SteCoroutine || c.u.ste.SteGenerator
	if addStop {
		c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockStopIteration, block: noLabel, loc: noLocation})
	}
	if ex := c.codegenStmtSeq(body[firstInstr:]); ex != nil {
		c.exitScope()
		return nil, ex
	}
	if addStop {
		c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
		// codegen_wrap_in_stopiteration_handler. SETUP_CLEANUP is the handler
		// interval itself in orochi; it starts at instruction zero and ends at
		// the implicit fall-through return.
		start, end, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
		exc := c.u.regs.allocRun(2)
		c.u.seq.labels[start.id] = 0
		c.u.seq.protect(start, end, handler, exc, true)
		c.u.seq.useLabel(end)
		r := c.u.regs.alloc()
		c.emitLoadNone(noLocation, r)
		c.u.seq.emit(noLocation, bytecode.OpReturn, 0, r, 0, 0)
		c.u.seq.useLabel(handler)
		out := c.u.regs.alloc()
		c.u.seq.emit(noLocation, bytecode.OpIntrinsic1, 0, out, exc, INTRINSIC_STOPITERATION_ERROR)
		c.u.seq.emit(noLocation, bytecode.OpReraise, 0, out, exc+1, 0)
	}
	co, ex := c.optimizeAndAssemble(true)
	c.exitScope()
	if ex != nil {
		return nil, ex
	}
	return co, nil
}

// lookupArg is _PyCompile_LookupArg: the register of the cell that the
// closure of a nested code object takes for its free variable name.
func (c *compiler) lookupArg(name string) int32 {
	/* Special case: If a class contains a method with a
	 * free variable that has the same name as a method,
	 * the name will be considered free *and* local in the
	 * class.  It should be handled by the closure, as
	 * well as by the normal name lookup logic.
	 */
	reftype := c.getRefType(name)
	if reftype == symtable.CELL {
		if i, ok := c.u.metadata.cellvars.get(name); ok { // _PyCompile_LookupCellvar
			return cellReg(i)
		}
		return -1
	}
	return c.addFreevar(name) // _PyCompile_DictAddObj(u_freevars, name)
}

// getRefType is _PyCompile_GetRefType.
func (c *compiler) getRefType(name string) int64 {
	if c.u.scopeType == COMPILE_SCOPE_CLASS &&
		(name == "__class__" || name == "__classdict__" || name == "__conditional_annotations__") {
		return symtable.CELL
	}
	return symtable.PySTGetScope(c.u.ste, name)
}

func (c *compiler) closureTupleFor(loc location, co *bytecode.Code, dst int32) *pyerr.Exception {
	nfree := 0
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			nfree++
		}
	}
	if nfree == 0 {
		return nil
	}
	base := c.u.regs.allocRun(nfree)
	j := 0
	for i, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE == 0 {
			continue
		}
		name := co.LocalsPlusNames[i]
		r := c.lookupArg(name)
		if r < 0 {
			return c.systemError("_PyCompile_LookupArg(name=%q) failed in %s; freevars of code %s", name, c.u.metadata.name, co.Name)
		}
		c.u.seq.emit(loc, bytecode.OpMove, 0, base+int32(j), r, 0) // LOAD_CLOSURE
		j++
	}
	c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, dst, base, int32(nfree))
	return nil
}

// codegenFunctionDef translates codegen_function. Defaults and decorators are
// evaluated in the defining scope before the code object is assembled.
func (c *compiler) codegenFunctionDef(x *ast.FunctionDef, async bool, ax ...*ast.AsyncFunctionDef) *pyerr.Exception {
	var name ast.Identifier
	var args ast.ArgumentsTy
	var body []ast.StmtTy
	var decorators []ast.ExprTy
	var returns ast.ExprTy
	var key any
	var loc location
	var typeParams []ast.TypeParamTy
	if async {
		a := ax[0]
		name, args, body, decorators, returns, key, loc = a.Name, a.Args, a.Body, a.DecoratorList, a.Returns, a, LOC(a)
		typeParams = a.TypeParams
	} else {
		name, args, body, decorators, returns, key, loc = x.Name, x.Args, x.Body, x.DecoratorList, x.Returns, x, LOC(x)
		typeParams = x.TypeParams
	}
	// Decorators first, in source order.
	decregs := make([]int32, len(decorators))
	for i, d := range decorators {
		decregs[i] = c.u.regs.alloc()
		if ex := c.visitExpr(d, decregs[i]); ex != nil {
			return ex
		}
	}
	flags, defaults, kwdefaults, ex := c.codegenDefaultArguments(loc, args)
	if ex != nil {
		return ex
	}
	scopeLoc := loc
	if len(decorators) != 0 {
		// compile.c uses the first decorator's line as the function's firstlineno.
		scopeLoc = LOC(decorators[0])
	}
	isGeneric := len(typeParams) != 0
	outerDefaults, outerKwdefaults := defaults, kwdefaults
	numTypeparamArgs := 0
	if isGeneric {
		if flags&MAKE_FUNCTION_DEFAULTS != 0 {
			numTypeparamArgs++
		}
		if flags&MAKE_FUNCTION_KWDEFAULTS != 0 {
			numTypeparamArgs++
		}
		owner, _ := key.(ast.Node)
		if !c.enterTypeParametersScope(owner, string(name), scopeLoc.Lineno, "", numTypeparamArgs) {
			return c.err
		}
	}
	var typeParamTuple int32 = -1
	if isGeneric {
		var ex *pyerr.Exception
		typeParamTuple, ex = c.codegenTypeParams(typeParams)
		if ex != nil {
			return ex
		}
		// The wrapper receives the outer defaults as positional parameters.
		// They, rather than the outer temporary registers, are the attributes of
		// the nested function created inside the wrapper.
		index := int32(0)
		if flags&MAKE_FUNCTION_DEFAULTS != 0 {
			defaults = index
			index++
		}
		if flags&MAKE_FUNCTION_KWDEFAULTS != 0 {
			kwdefaults = index
		}
	}
	// Function annotations are compiled after the type-parameter scope and its
	// type-parameter objects are available, and before the function body scope.
	annotationFlag, annotate, annEx := c.codegenFunctionAnnotations(loc, args, returns)
	if annEx != nil {
		return annEx
	}
	flags |= annotationFlag
	co, ex := c.compileFunctionBody(key, string(name), args, body, returns, scopeLoc, async)
	if ex != nil {
		return ex
	}
	fn := c.u.regs.alloc()
	if ex := c.emitMakeFunction(loc, co, flags, fn, defaults, kwdefaults, -1, annotate); ex != nil {
		return ex
	}
	if isGeneric {
		c.emitIntrinsic2(loc, fn, fn, typeParamTuple, INTRINSIC_SET_FUNCTION_TYPE_PARAMS)
		var callArgs []int32
		if flags&MAKE_FUNCTION_DEFAULTS != 0 {
			callArgs = append(callArgs, outerDefaults)
		}
		if flags&MAKE_FUNCTION_KWDEFAULTS != 0 {
			callArgs = append(callArgs, outerKwdefaults)
		}
		out, ex := c.finishTypeParametersScopeCall(loc, fn, callArgs...)
		if ex != nil {
			return ex
		}
		fn = out
	}
	for i := len(decregs) - 1; i >= 0; i-- {
		base := c.u.regs.allocRun(3)
		c.u.seq.emit(LOC(decorators[i]), bytecode.OpMove, 0, base, decregs[i], 0)
		c.u.seq.emit(LOC(decorators[i]), bytecode.OpLoadNull, 0, base+1, 0, 0)
		c.u.seq.emit(LOC(decorators[i]), bytecode.OpMove, 0, base+2, fn, 0)
		c.u.seq.emit(LOC(decorators[i]), bytecode.OpCall, 0, fn, base, 1)
	}
	c.storeName(loc, string(name), fn)
	return nil
}

// codegenDefaults is codegen_defaults: the tuple of the positional
// defaults, into a new register.
func (c *compiler) codegenDefaults(args ast.ArgumentsTy, loc location) (int32, *pyerr.Exception) {
	n := len(args.Defaults)
	if allConstants(args.Defaults) {
		// flowgraph.c's fold_tuple_of_constants turns the LOAD_CONSTs and
		// the BUILD_TUPLE into one LOAD_CONST of the tuple, at the
		// BUILD_TUPLE's location (the def's), so the defaults' own lines
		// leave no line events.
		vals := make([]bytecode.Const, n)
		for i, d := range args.Defaults {
			vals[i], _ = constantValue(d)
		}
		dst := c.u.regs.alloc()
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstTuple, Items: vals})
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
		return dst, nil
	}
	base := c.u.regs.allocRun(n)
	for i, d := range args.Defaults { // VISIT_SEQ(c, expr, args->defaults)
		if ex := c.visitExpr(d, base+int32(i)); ex != nil {
			return -1, ex
		}
	}
	dst := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, dst, base, int32(n))
	return dst, nil
}

// codegenKwonlyDefaults is codegen_kwonlydefaults: the dict of the
// keyword-only default values, into a new register, or -1 when there are
// none (C: 0, no dict pushed).
func (c *compiler) codegenKwonlyDefaults(loc location, kwonlyargs []ast.ArgTy, kwDefaults []ast.ExprTy) (int32, *pyerr.Exception) {
	defaultCount := 0
	for i := range kwonlyargs {
		if kwDefaults[i] != nil {
			defaultCount++
		}
	}
	if defaultCount == 0 {
		return -1, nil
	}
	// The keys and values are pushed in order and BUILD_MAP takes them.
	base := c.u.regs.allocRun(2 * defaultCount)
	j := int32(0)
	for i, arg := range kwonlyargs {
		default_ := kwDefaults[i]
		if default_ == nil {
			continue
		}
		mangled := c.maybeMangle(string(arg.Arg))
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: mangled})
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, base+j, int32(idx), 0) // ADDOP_LOAD_CONST_NEW
		if ex := c.visitExpr(default_, base+j+1); ex != nil {
			return -1, ex
		}
		j += 2
	}
	dst := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, base, int32(defaultCount))
	return dst, nil
}

// codegenDefaultArguments is codegen_default_arguments: it evaluates the
// defaults of args and returns the MAKE_FUNCTION flags they need with the
// registers holding them (-1 for none).
func (c *compiler) codegenDefaultArguments(loc location, args ast.ArgumentsTy) (funcflags int, defaults, kwdefaults int32, ex *pyerr.Exception) {
	defaults, kwdefaults = -1, -1
	if args == nil {
		return 0, defaults, kwdefaults, nil
	}
	if len(args.Defaults) > 0 {
		if defaults, ex = c.codegenDefaults(args, loc); ex != nil {
			return 0, -1, -1, ex
		}
		funcflags |= MAKE_FUNCTION_DEFAULTS
	}
	if args.Kwonlyargs != nil {
		if kwdefaults, ex = c.codegenKwonlyDefaults(loc, args.Kwonlyargs, args.KwDefaults); ex != nil {
			return 0, -1, -1, ex
		}
		if kwdefaults >= 0 {
			funcflags |= MAKE_FUNCTION_KWDEFAULTS
		}
	}
	return funcflags, defaults, kwdefaults, nil
}

// codegenLambda is codegen_lambda.
func (c *compiler) codegenLambda(x *ast.Lambda, dst int32) *pyerr.Exception {
	args := x.Args
	loc := LOC(x)
	funcflags, defaults, kwdefaults, ex := c.codegenDefaultArguments(loc, args)
	if ex != nil {
		return ex
	}
	posonly, argc, kwonly := argCounts(args)
	if !c.enterScope("<lambda>", COMPILE_SCOPE_LAMBDA, x, loc.Lineno, "", argc, posonly, kwonly) {
		return c.err
	}
	r := c.u.regs.alloc()
	if ex := c.visitExpr(x.Body, r); ex != nil { // VISIT_IN_SCOPE
		c.exitScope()
		return ex
	}
	var co *bytecode.Code
	if c.u.ste.SteGenerator {
		// The body's value is what the RETURN_VALUE that
		// _PyCodegen_AddReturnAtEnd appends at NO_LOCATION returns: the
		// register form names it.
		c.u.seq.emit(noLocation, bytecode.OpReturn, 0, r, 0, 0)
		co, ex = c.optimizeAndAssemble(false)
	} else {
		c.u.seq.emit(LOC(x.Body), bytecode.OpReturn, 0, r, 0, 0)
		co, ex = c.optimizeAndAssemble(true)
	}
	c.exitScope()
	if ex != nil {
		return ex
	}
	return c.makeClosure(loc, co, funcflags, dst, defaults, kwdefaults)
}

// makeClosure is codegen_make_closure for a code object without
// annotations: the closure tuple, then MAKE_FUNCTION with the attributes
// funcflags names (SET_FUNCTION_ATTRIBUTE's order: defaults, kwdefaults,
// closure).
func (c *compiler) makeClosure(loc location, co *bytecode.Code, funcflags int, dst, defaults, kwdefaults int32) *pyerr.Exception {
	var closure int32 = -1
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			funcflags |= MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(loc, co, closure); ex != nil {
			return ex
		}
	}
	var attrs []int32
	if funcflags&MAKE_FUNCTION_DEFAULTS != 0 {
		attrs = append(attrs, defaults)
	}
	if funcflags&MAKE_FUNCTION_KWDEFAULTS != 0 {
		attrs = append(attrs, kwdefaults)
	}
	if funcflags&MAKE_FUNCTION_CLOSURE != 0 {
		attrs = append(attrs, closure)
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	var run int32 = -1
	if len(attrs) != 0 {
		run = c.u.regs.allocRun(len(attrs))
		for i, r := range attrs {
			c.u.seq.emit(loc, bytecode.OpMove, 0, run+int32(i), r, 0)
		}
	}
	c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(funcflags), dst, int32(ci), run)
	return nil
}

// collectStaticAttributes implements the visible part of compiler's
// u_static_attributes set: assignments to attributes of the first positional
// argument of methods directly in the class body. orochi: the scan is
// currently shallow inside control-flow statements.
func collectStaticAttributes(body []ast.StmtTy) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	var scanAssign func(ast.ExprTy, string)
	scanAssign = func(e ast.ExprTy, self string) {
		switch x := e.(type) {
		case *ast.Attribute:
			if n, ok := x.Value.(*ast.Name); ok && string(n.Id) == self {
				add(string(x.Attr))
			}
		case *ast.Tuple:
			for _, it := range x.Elts {
				scanAssign(it, self)
			}
		case *ast.List:
			for _, it := range x.Elts {
				scanAssign(it, self)
			}
		}
	}
	var scanStmts func([]ast.StmtTy, string)
	scanStmts = func(sts []ast.StmtTy, self string) {
		for _, st := range sts {
			switch x := st.(type) {
			case *ast.Assign:
				for _, t := range x.Targets {
					scanAssign(t, self)
				}
			case *ast.AnnAssign:
				scanAssign(x.Target, self)
			case *ast.AugAssign:
				scanAssign(x.Target, self)
			case *ast.If:
				scanStmts(x.Body, self)
				scanStmts(x.Orelse, self)
			case *ast.For:
				scanStmts(x.Body, self)
				scanStmts(x.Orelse, self)
			case *ast.While:
				scanStmts(x.Body, self)
				scanStmts(x.Orelse, self)
			}
		}
	}
	for _, st := range body {
		var fn *ast.FunctionDef
		switch x := st.(type) {
		case *ast.FunctionDef:
			fn = x
		case *ast.AsyncFunctionDef:
			fn = &ast.FunctionDef{Args: x.Args, Body: x.Body}
		}
		if fn == nil || fn.Args == nil || len(fn.Args.Posonlyargs)+len(fn.Args.Args) == 0 {
			continue
		}
		var self string
		if len(fn.Args.Posonlyargs) != 0 {
			self = string(fn.Args.Posonlyargs[0].Arg)
		} else {
			self = string(fn.Args.Args[0].Arg)
		}
		scanStmts(fn.Body, self)
	}
	return out
}

// emitCallRun calls callable with positional argument registers. It is the
// shared register form of CALL used by class construction and wrappers.
func (c *compiler) emitCallRun(loc location, dst, callable int32, args ...int32) {
	base := c.u.regs.allocRun(len(args) + 2)
	c.u.seq.emit(loc, bytecode.OpMove, 0, base, callable, 0)
	c.u.seq.emit(loc, bytecode.OpLoadNull, 0, base+1, 0, 0)
	for i, a := range args {
		c.u.seq.emit(loc, bytecode.OpMove, 0, base+2+int32(i), a, 0)
	}
	c.u.seq.emit(loc, bytecode.OpCall, 0, dst, base, int32(len(args)))
}

func (c *compiler) codegenClass(x *ast.ClassDef) *pyerr.Exception {
	loc := LOC(x)
	decregs := make([]int32, len(x.DecoratorList))
	for i, d := range x.DecoratorList {
		decregs[i] = c.u.regs.alloc()
		if ex := c.visitExpr(d, decregs[i]); ex != nil {
			return ex
		}
	}
	firstlineno := loc.Lineno
	if len(x.DecoratorList) != 0 {
		// codegen_class: a decorated class's first line is its first decorator.
		firstlineno = LOC(x.DecoratorList[0]).Lineno
	}
	isGeneric := len(x.TypeParams) != 0
	if isGeneric {
		if !c.enterTypeParametersScope(x, string(x.Name), firstlineno, string(x.Name), 0) {
			return c.err
		}
		tp, ex := c.codegenTypeParams(x.TypeParams)
		if ex != nil {
			return ex
		}
		c.storeName(loc, ".type_params", tp)
	}
	// Compile the class body scope. CPython passes the class name as the
	// private namespace used for mangling.
	if !c.enterScope(string(x.Name), COMPILE_SCOPE_CLASS, x, firstlineno, string(x.Name), 0, 0, 0) {
		return c.err
	}
	// codegen_class_body's preamble uses LOCATION(firstlineno, firstlineno, 0, 0),
	// not the class statement's location (which may differ after decorators).
	preLoc := location{Lineno: firstlineno, EndLineno: firstlineno, ColOffset: 0, EndColOffset: 0}
	// CPython initializes __module__, __qualname__ and __firstlineno__, then
	// stores the locals mapping in the implicit __classdict__ cell.
	v := c.u.regs.alloc()
	c.loadName(preLoc, "__name__", v)
	c.storeName(preLoc, "__module__", v)
	idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: c.u.metadata.qualname})
	c.u.seq.emit(preLoc, bytecode.OpLoadConst, 0, v, int32(idx), 0)
	c.storeName(preLoc, "__qualname__", v)
	idx = c.addConst(bytecode.Const{Kind: bytecode.ConstInt, Int: int64(firstlineno)})
	c.u.seq.emit(preLoc, bytecode.OpLoadConst, 0, v, int32(idx), 0)
	c.storeName(preLoc, "__firstlineno__", v)
	if len(x.TypeParams) != 0 {
		c.loadName(preLoc, ".type_params", v)
		c.storeName(preLoc, "__type_params__", v)
	}
	if c.u.ste.SteNeedsClassdict {
		c.u.seq.emit(preLoc, bytecode.OpLoadLocals, 0, v, 0, 0)
		if cd := c.cellOperand("__classdict__"); cd >= 0 {
			c.u.seq.emit(preLoc, bytecode.OpStoreDeref, 0, v, cd, 0)
		}
	}
	if c.u.ste.SteHasConditionalAnnotations {
		c.u.seq.emit(preLoc, bytecode.OpBuildSet, 0, v, v, 0)
		// ADDOP_N_IN_SCOPE(c, loc, STORE_DEREF, __conditional_annotations__, cellvars)
		c.u.seq.emit(preLoc, bytecode.OpStoreDeref, 0, v, c.addCellvar("__conditional_annotations__"), 0)
	}
	if ex := c.codegenBody(preLoc, x.Body, false); ex != nil {
		c.exitScope()
		return ex
	}
	// _PyCompile_StaticAttributesAsTuple sorts the set built while compiling
	// methods. It is stored after the class body, with no source position.
	attrs := make([]string, 0, len(c.u.staticAttributes))
	for name := range c.u.staticAttributes {
		attrs = append(attrs, name)
	}
	sort.Strings(attrs)
	si := c.addConst(tupleConstStrings(attrs))
	c.u.seq.emit(noLocation, bytecode.OpLoadConst, 0, v, int32(si), 0)
	c.storeName(noLocation, "__static_attributes__", v)
	if c.u.ste.SteNeedsClassdict {
		if cd := c.cellOperand("__classdict__"); cd >= 0 {
			// LOAD_CLOSURE of the classdict cell, then STORE_NAME __classdictcell__.
			c.u.seq.emit(noLocation, bytecode.OpMove, 0, v, cd, 0)
			c.storeName(noLocation, "__classdictcell__", v)
		}
	}
	if c.u.ste.SteNeedsClassClosure {
		if cc := c.cellOperand("__class__"); cc >= 0 {
			// LOAD_CLOSURE of __class__; store it as __classcell__ and return the
			// same cell object from the class-body function.
			c.u.seq.emit(noLocation, bytecode.OpMove, 0, v, cc, 0)
			c.storeName(noLocation, "__classcell__", v)
		}
	} else {
		c.emitLoadNone(noLocation, v)
	}
	c.u.seq.emit(noLocation, bytecode.OpReturn, 0, v, 0, 0)
	co, ex := c.optimizeAndAssemble(true)
	c.exitScope()
	if ex != nil {
		return ex
	}
	// Make the class-body function, including its closure when the class body
	// itself closes over names of an enclosing scope.
	flags := 0
	closure := int32(-1)
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags = MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(loc, co, closure); ex != nil {
			return ex
		}
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	fn := c.u.regs.alloc()
	if closure >= 0 {
		run := c.u.regs.allocRun(1)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run, closure, 0)
		c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), fn, int32(ci), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, fn, int32(ci), -1)
	}
	namereg := c.u.regs.alloc()
	idx = c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(x.Name)})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, namereg, int32(idx), 0)
	build := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadBuildClass, 0, build, 0, 0)
	// __build_class__(func, name, *bases, **keywords). Use the same
	// CALL_FUNCTION_EX shape as an ordinary call so starred bases and
	// keyword unpacking retain Python's evaluation and duplicate-key rules.
	call := c.u.regs.allocRun(4)
	c.u.seq.emit(loc, bytecode.OpMove, 0, call, build, 0)
	c.u.seq.emit(loc, bytecode.OpLoadNull, 0, call+1, 0, 0)
	if ex := c.validateKeywords(x.Keywords); ex != nil {
		return ex
	}
	star := false
	for _, xb := range x.Bases {
		if _, ok := xb.(*ast.Starred); ok {
			star = true
			break
		}
	}
	if !star {
		nbases := len(x.Bases)
		if isGeneric {
			nbases++
		}
		run := c.u.regs.allocRun(2 + nbases)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run, fn, 0)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, namereg, 0)
		for i, xb := range x.Bases {
			if ex := c.visitExpr(xb, run+2+int32(i)); ex != nil {
				return ex
			}
		}
		if isGeneric {
			tp := c.u.regs.alloc()
			c.loadName(loc, ".type_params", tp)
			gb := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, gb, tp, INTRINSIC_SUBSCRIPT_GENERIC)
			c.storeName(loc, ".generic_base", gb)
			c.u.seq.emit(loc, bytecode.OpMove, 0, run+1+int32(nbases), gb, 0)
		}
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, call+2, run, int32(2+nbases))
	} else {
		c.u.seq.emit(loc, bytecode.OpBuildList, 0, call+2, call+2, 0)
		c.u.seq.emit(loc, bytecode.OpListAppend, 0, call+2, fn, 0)
		c.u.seq.emit(loc, bytecode.OpListAppend, 0, call+2, namereg, 0)
		for _, xb := range x.Bases {
			v := c.u.regs.alloc()
			if st, ok := xb.(*ast.Starred); ok {
				if ex := c.visitExpr(st.Value, v); ex != nil {
					return ex
				}
				c.u.seq.emit(LOC(xb), bytecode.OpListExtend, 0, call+2, v, 0)
			} else {
				if ex := c.visitExpr(xb, v); ex != nil {
					return ex
				}
				c.u.seq.emit(LOC(xb), bytecode.OpListAppend, 0, call+2, v, 0)
			}
		}
		if isGeneric {
			tp := c.u.regs.alloc()
			c.loadName(loc, ".type_params", tp)
			gb := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, gb, tp, INTRINSIC_SUBSCRIPT_GENERIC)
			c.storeName(loc, ".generic_base", gb)
			c.u.seq.emit(loc, bytecode.OpListAppend, 0, call+2, gb, 0)
		}
		c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, call+2, call+2, INTRINSIC_LIST_TO_TUPLE)
	}
	if len(x.Keywords) != 0 {
		c.u.seq.emit(loc, bytecode.OpBuildMap, 0, call+3, call+3, 0)
		for _, kw := range x.Keywords {
			v := c.u.regs.alloc()
			if ex := c.visitExpr(kw.Value, v); ex != nil {
				return ex
			}
			if kw.Arg == "" {
				c.u.seq.emit(LOC(kw), bytecode.OpDictMerge, 0, call+3, v, call+3)
			} else {
				k := c.u.regs.alloc()
				ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(kw.Arg)})
				c.u.seq.emit(LOC(kw), bytecode.OpLoadConst, 0, k, int32(ki), 0)
				c.u.seq.emit(LOC(kw), bytecode.OpMapAdd, 0, call+3, k, v)
			}
		}
	} else {
		c.u.seq.emit(loc, bytecode.OpLoadNull, 0, call+3, 0, 0)
	}
	cls := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpCallEx, 0, cls, call, 0)
	if isGeneric {
		out, ex := c.finishTypeParametersScope(loc, cls)
		if ex != nil {
			return ex
		}
		cls = out
	}
	for i := len(decregs) - 1; i >= 0; i-- {
		c.emitCallRun(LOC(x.DecoratorList[i]), cls, decregs[i], cls)
	}
	c.storeName(loc, string(x.Name), cls)
	return nil
}
