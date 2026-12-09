// Translated from CPython 3.14.6 Python/codegen.c: function and class scopes.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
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
	if doc, ok := getDocString(body); ok {
		c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: cleanDoc(string(doc))})
		body = body[1:]
	}
	addStop := c.u.ste.SteCoroutine || c.u.ste.SteGenerator
	if addStop {
		c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockStopIteration, block: noLabel, loc: noLocation})
	}
	if ex := c.codegenBody(body); ex != nil {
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

func (c *compiler) closureTupleFor(co *bytecode.Code, dst int32) *pyerr.Exception {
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
		r := c.cellOperand(c.mangle(name))
		if r < 0 {
			r = c.cellOperand(name)
		}
		if r < 0 {
			return c.systemError("missing closure cell for %s", name)
		}
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, base+int32(j), r, 0)
		j++
	}
	c.u.seq.emit(noLocation, bytecode.OpBuildTuple, 0, dst, base, int32(nfree))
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
	if async {
		a := ax[0]
		name, args, body, decorators, returns, key, loc = a.Name, a.Args, a.Body, a.DecoratorList, a.Returns, a, LOC(a)
	} else {
		name, args, body, decorators, returns, key, loc = x.Name, x.Args, x.Body, x.DecoratorList, x.Returns, x, LOC(x)
	}
	// Decorators first, in source order.
	decregs := make([]int32, len(decorators))
	for i, d := range decorators {
		decregs[i] = c.u.regs.alloc()
		if ex := c.visitExpr(d, decregs[i]); ex != nil {
			return ex
		}
	}
	var defaults, kwdefaults int32 = -1, -1
	flags := 0
	if args != nil && len(args.Defaults) != 0 {
		defaults = c.u.regs.alloc()
		base := c.u.regs.allocRun(len(args.Defaults))
		for i, d := range args.Defaults {
			if ex := c.visitExpr(d, base+int32(i)); ex != nil {
				return ex
			}
		}
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, defaults, base, int32(len(args.Defaults)))
		flags |= MAKE_FUNCTION_DEFAULTS
	}
	if args != nil {
		nonNil := 0
		for _, d := range args.KwDefaults {
			if d != nil {
				nonNil++
			}
		}
		if nonNil != 0 {
			kwdefaults = c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpBuildMap, 0, kwdefaults, kwdefaults, 0)
			for i, d := range args.KwDefaults {
				if d == nil {
					continue
				}
				k, v := c.u.regs.alloc(), c.u.regs.alloc()
				idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(args.Kwonlyargs[i].Arg)})
				c.u.seq.emit(loc, bytecode.OpLoadConst, 0, k, int32(idx), 0)
				if ex := c.visitExpr(d, v); ex != nil {
					return ex
				}
				c.u.seq.emit(loc, bytecode.OpMapAdd, 0, kwdefaults, k, v)
			}
			flags |= MAKE_FUNCTION_KWDEFAULTS
		}
	}
	scopeLoc := loc
	if len(decorators) != 0 {
		// compile.c uses the first decorator's line as the function's firstlineno.
		scopeLoc = LOC(decorators[0])
	}
	co, ex := c.compileFunctionBody(key, string(name), args, body, returns, scopeLoc, async)
	if ex != nil {
		return ex
	}
	var closure int32 = -1
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags |= MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(co, closure); ex != nil {
			return ex
		}
	}
	fn := c.u.regs.alloc()
	attrs := []int32{}
	if flags&MAKE_FUNCTION_DEFAULTS != 0 {
		attrs = append(attrs, defaults)
	}
	if flags&MAKE_FUNCTION_KWDEFAULTS != 0 {
		attrs = append(attrs, kwdefaults)
	}
	if flags&MAKE_FUNCTION_CLOSURE != 0 {
		attrs = append(attrs, closure)
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	var run int32 = -1
	if len(attrs) != 0 {
		run = c.u.regs.allocRun(len(attrs))
		for i, r := range attrs {
			c.u.seq.emit(noLocation, bytecode.OpMove, 0, run+int32(i), r, 0)
		}
	}
	c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), fn, int32(ci), run)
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

func (c *compiler) codegenLambda(x *ast.Lambda, dst int32) *pyerr.Exception {
	return c.codegenLambdaProper(x, dst)
}

func (c *compiler) codegenLambdaProper(x *ast.Lambda, dst int32) *pyerr.Exception {
	loc := LOC(x)
	posonly, argc, kwonly := argCounts(x.Args)
	if !c.enterScope("<lambda>", COMPILE_SCOPE_LAMBDA, x, loc.Lineno, "", argc, posonly, kwonly) {
		return c.err
	}
	r := c.u.regs.alloc()
	if ex := c.visitExpr(x.Body, r); ex != nil {
		c.exitScope()
		return ex
	}
	c.u.seq.emit(LOC(x.Body), bytecode.OpReturn, 0, r, 0, 0)
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	if ex != nil {
		return ex
	}
	var closure int32 = -1
	flags := 0
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags |= MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(co, closure); ex != nil {
			return ex
		}
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	if closure >= 0 {
		run := c.u.regs.allocRun(1)
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, run, closure, 0)
		c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), dst, int32(ci), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, dst, int32(ci), -1)
	}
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
	// Compile the class body scope.
	if !c.enterScope(string(x.Name), COMPILE_SCOPE_CLASS, x, loc.Lineno, "", 0, 0, 0) {
		return c.err
	}
	if doc, ok := getDocString(x.Body); ok {
		c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: cleanDoc(string(doc))})
	}
	// CPython initializes __module__, __qualname__ and __firstlineno__, then
	// stores the locals mapping in the implicit __classdict__ cell.
	v := c.u.regs.alloc()
	c.loadName(loc, "__name__", v)
	c.storeName(loc, "__module__", v)
	idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: c.u.metadata.qualname})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, v, int32(idx), 0)
	c.storeName(loc, "__qualname__", v)
	idx = c.addConst(bytecode.Const{Kind: bytecode.ConstInt, Int: int64(loc.Lineno)})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, v, int32(idx), 0)
	c.storeName(loc, "__firstlineno__", v)
	c.u.seq.emit(loc, bytecode.OpLoadLocals, 0, v, 0, 0)
	if cd := c.cellOperand("__classdict__"); cd >= 0 {
		c.u.seq.emit(loc, bytecode.OpStoreDeref, 0, v, cd, 0)
	}
	body := x.Body
	if doc, ok := getDocString(body); ok {
		// compiler_add_const already recorded the docstring as constant zero. In a
		// class it is also a real runtime assignment to __doc__.
		dr := c.u.regs.alloc()
		c.emitLoadConst(LOC(body[0]), dr, ast.Str(cleanDoc(string(doc))))
		c.storeName(LOC(body[0]), "__doc__", dr)
		body = body[1:]
	}
	if ex := c.codegenBody(body); ex != nil {
		c.exitScope()
		return ex
	}
	// __static_attributes__ is always created, even when the tuple is empty.
	attrs := collectStaticAttributes(body)
	si := c.addConst(tupleConstStrings(attrs))
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, v, int32(si), 0)
	c.storeName(loc, "__static_attributes__", v)
	if cd := c.cellOperand("__classdict__"); cd >= 0 {
		// The classdict cell itself (not its contents) becomes __classdictcell__.
		c.u.seq.emit(loc, bytecode.OpMove, 0, v, cd, 0)
		c.storeName(loc, "__classdictcell__", v)
	}
	if cc := c.cellOperand("__class__"); cc >= 0 {
		c.u.seq.emit(loc, bytecode.OpMove, 0, v, cc, 0)
		c.storeName(loc, "__classcell__", v)
	}
	co, ex := c.optimizeAndAssemble(true)
	c.exitScope()
	if ex != nil {
		return ex
	}
	// Make the class-body function and call builtins.__build_class__.
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	fn := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, fn, int32(ci), -1)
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
	star := false
	for _, xb := range x.Bases {
		if _, ok := xb.(*ast.Starred); ok {
			star = true
			break
		}
	}
	if !star {
		run := c.u.regs.allocRun(2 + len(x.Bases))
		c.u.seq.emit(loc, bytecode.OpMove, 0, run, fn, 0)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, namereg, 0)
		for i, xb := range x.Bases {
			if ex := c.visitExpr(xb, run+2+int32(i)); ex != nil {
				return ex
			}
		}
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, call+2, run, int32(2+len(x.Bases)))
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
	for i := len(decregs) - 1; i >= 0; i-- {
		c.emitCallRun(LOC(x.DecoratorList[i]), cls, decregs[i], cls)
	}
	c.storeName(loc, string(x.Name), cls)
	return nil
}
