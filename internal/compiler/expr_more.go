// Translated from CPython 3.15.3 Python/codegen.c: calls, formatted strings,
// await and yield-from lowering.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

func hasStarred(xs []ast.ExprTy) bool {
	for _, x := range xs {
		if _, ok := x.(*ast.Starred); ok {
			return true
		}
	}
	return false
}
func hasKwUnpack(xs []ast.KeywordTy) bool {
	for _, x := range xs {
		if x.Arg == "" {
			return true
		}
	}
	return false
}

// validateKeywords translates codegen_validate_keywords: a keyword argument
// that an earlier one of the call names is an error at the later one.
func (c *compiler) validateKeywords(keywords []ast.KeywordTy) *pyerr.Exception {
	for i, key := range keywords {
		if key.Arg == "" {
			continue
		}
		for _, other := range keywords[i+1:] {
			if other.Arg != "" && key.Arg == other.Arg {
				return c.error(LOC(other), "keyword argument repeated: %s", key.Arg)
			}
		}
	}
	return nil
}

// needsExCall reports whether codegen_call_helper_impl goes to ex_call:
// CALL and CALL_KW take neither * or ** arguments nor so many arguments
// that they would use much of the stack.
func needsExCall(args []ast.ExprTy, keywords []ast.KeywordTy) bool {
	return len(args)+len(keywords)*2 > _PY_STACK_USE_GUIDELINE || hasStarred(args) || hasKwUnpack(keywords)
}

// codegenCall translates codegen_call_helper. orochi: the operand run is a
// contiguous run of registers beginning at the callable, as OpCall requires;
// CPython's PUSH_NULL / method-or-self pair occupies B and B+1.
func (c *compiler) codegenCall(x *ast.Call, dst int32) *pyerr.Exception {
	if ex := c.validateKeywords(x.Keywords); ex != nil {
		return ex
	}
	if ex := c.checkCaller(x.Func); ex != nil {
		return ex
	}
	if needsExCall(x.Args, x.Keywords) {
		return c.codegenCallEx(x, dst)
	}
	nargs, nkw := len(x.Args), len(x.Keywords)
	runLen := nargs + nkw + 2
	end := c.u.seq.newLabel()
	optimized := false
	if nkw != 0 {
		runLen++
	}
	base := c.u.regs.allocRun(runLen)
	loc := LOC(x)
	kwLoc := loc
	if at, ok := x.Func.(*ast.Attribute); ok {
		ok, ex := c.emitSuperAttr(at, base, true)
		if ex != nil {
			return ex
		}
		if !ok {
			obj := c.u.regs.alloc()
			if ex := c.visitExpr(at.Value, obj); ex != nil {
				return ex
			}
			c.u.seq.emit(updateStartLocationToMatchAttr(LOC(at), at), bytecode.OpLoadMethod, 0, base, obj, c.addopName(string(at.Attr)))
		}
		if c.maybeOptimizeMethodCall(x, at) {
			// A method call whose attribute is on another line than the call
			// starts at the attribute name.
			loc = updateStartLocationToMatchAttr(loc, at)
			kwLoc = updateStartLocationToMatchAttr(LOC(at), at)
		} else {
			// orochi: the attribute is loaded as a method here, too, and
			// where C has LOAD_ATTR and PUSH_NULL only the locations are
			// those of codegen_call.
			c.stackOps(LOC(at), 1) // PUSH_NULL
		}
	} else {
		if ex := c.visitExpr(x.Func, base); ex != nil {
			return ex
		}
		var ex *pyerr.Exception
		if optimized, ex = c.maybeOptimizeFunctionCall(x, base, dst, end); ex != nil {
			return ex
		}
		c.u.seq.emit(LOC(x.Func), bytecode.OpLoadNull, 0, base+1, 0, 0)
	}
	if ex := c.callHelper(loc, kwLoc, dst, base, base+2, x.Args, "", x.Keywords); ex != nil {
		return ex
	}
	if optimized {
		c.u.seq.useLabel(end)
	}
	return nil
}

// maybeOptimizeMethodCall is the test of maybe_optimize_method_call: whether C
// makes LOAD_METHOD and CALL of the call e of the attribute meth. The caller
// has looked for * and ** arguments.
func (c *compiler) maybeOptimizeMethodCall(e *ast.Call, meth *ast.Attribute) bool {
	/* Check that the base object is not something that is imported */
	if c.isImportOriginated(meth.Value) {
		return false
	}
	/* Check that there aren't too many arguments */
	argsl, kwdsl := len(e.Args), len(e.Keywords)
	return argsl+kwdsl+boolInt(kwdsl != 0) < _PY_STACK_USE_GUIDELINE
}

// isImportOriginated is is_import_originated.
func (c *compiler) isImportOriginated(e ast.ExprTy) bool {
	/* Check whether the global scope has an import named
	e, if it is a Name object. For not traversing all the
	scope stack every time this function is called, it will
	only check the global scope to determine whether something
	is imported or not. */
	name, ok := e.(*ast.Name)
	if !ok {
		return false
	}
	flags, _ := c.st.StTop.SteSymbols.Get(string(name.Id))
	return flags&symtable.DEF_IMPORT != 0
}

// callHelper is the faster calling sequence of codegen_call_helper_impl, for
// calls with no * or ** args. orochi: the callable is in the register base, its
// self or NULL and the arguments that are there already in those up to next,
// and the other arguments go to those from next on. kwLoc is the location of
// the names of the keywords.
func (c *compiler) callHelper(loc, kwLoc location, dst, base, next int32, args []ast.ExprTy, injectedArg string, keywords []ast.KeywordTy) *pyerr.Exception {
	for _, a := range args {
		if ex := c.visitExpr(a, next); ex != nil {
			return ex
		}
		next++
	}
	if injectedArg != "" {
		c.loadName(loc, injectedArg, next)
		next++
	}
	if len(keywords) == 0 {
		c.u.seq.emit(loc, bytecode.OpCall, 0, dst, base, next-base-2)
		return nil
	}
	kwnames := make([]string, len(keywords))
	for i, kw := range keywords {
		if ex := c.visitExpr(kw.Value, next); ex != nil {
			return ex
		}
		kwnames[i] = string(kw.Arg)
		next++
	}
	// The tuple of keyword names is the extra register after the argument run.
	idx := c.addConst(tupleConstStrings(kwnames))
	c.u.seq.emit(kwLoc, bytecode.OpLoadConst, 0, next, int32(idx), 0)
	c.u.seq.emit(loc, bytecode.OpCallKw, 0, dst, base, next-base-2)
	return nil
}

// maybeOptimizeFunctionCall translates maybe_optimize_function_call: a call
// of all, any, tuple, list or set with one generator expression of the
// function's own scope is made inline, when the name is the builtin: the
// generator is iterated here, without the call of the builtin. fn is the
// register of the function that the call loads; the result goes to dst, and
// the normal call follows after the label end, to which the inlined code
// jumps. It reports whether it emitted the inlined code.
func (c *compiler) maybeOptimizeFunctionCall(e *ast.Call, fn, dst int32, end label) (bool, *pyerr.Exception) {
	name, ok := e.Func.(*ast.Name)
	if !ok || len(e.Args) != 1 || len(e.Keywords) != 0 {
		return false, nil
	}
	genexp, ok := e.Args[0].(*ast.GeneratorExp)
	if !ok {
		return false, nil
	}
	entry := symtable.PySymtableLookup(c.st, genexp)
	if entry == nil {
		return false, c.systemError("missing symtable entry for <genexpr>")
	}
	if entry.SteCoroutine {
		return false, nil
	}
	loc := LOC(name)
	constOparg := int32(-1)
	decideOp := bytecode.OpJumpIfFalse
	switch string(name.Id) {
	case "all":
		constOparg = bytecode.CommonConstantBuiltinAll
	case "any":
		constOparg = bytecode.CommonConstantBuiltinAny
		decideOp = bytecode.OpJumpIfTrue
	case "tuple":
		constOparg = bytecode.CommonConstantBuiltinTuple
	case "list":
		constOparg = bytecode.CommonConstantBuiltinList
	case "set":
		constOparg = bytecode.CommonConstantBuiltinSet
	}
	if constOparg == -1 {
		return false, nil
	}
	skip := c.u.seq.newLabel()
	// COPY 1, LOAD_COMMON_CONSTANT, IS_OP, POP_JUMP_IF_FALSE skip_optimization
	builtin := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, builtin, constOparg, 0)
	same := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpIs, 0, same, fn, builtin)
	c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, skip, same, 0)

	building := constOparg == bytecode.CommonConstantBuiltinTuple ||
		constOparg == bytecode.CommonConstantBuiltinList ||
		constOparg == bytecode.CommonConstantBuiltinSet
	container := int32(-1)
	if building {
		container = c.u.regs.alloc()
		if constOparg == bytecode.CommonConstantBuiltinSet {
			c.u.seq.emit(loc, bytecode.OpBuildSet, 0, container, container, 0)
		} else {
			c.u.seq.emit(loc, bytecode.OpBuildList, 0, container, container, 0)
		}
	}
	gen := c.u.regs.alloc()
	if ex := c.visitExpr(genexp, gen); ex != nil {
		return false, ex
	}
	loop, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel()
	item := c.u.regs.alloc()
	c.u.seq.useLabel(loop)
	c.u.seq.emitJump(loc, bytecode.OpForIter, cleanup, item, gen)
	switch {
	case constOparg == bytecode.CommonConstantBuiltinSet:
		c.u.seq.emit(loc, bytecode.OpSetAdd, 0, container, item, 0)
		c.u.seq.emitJump(loc, bytecode.OpJump, loop, 0, 0)
	case building:
		c.u.seq.emit(loc, bytecode.OpListAppend, 0, container, item, 0)
		c.u.seq.emitJump(loc, bytecode.OpJump, loop, 0, 0)
	default:
		// orochi: C continues the loop with a conditional jump backward
		// (TO_BOOL, POP_JUMP_IF_TRUE or POP_JUMP_IF_FALSE to the loop);
		// here the element that decides the result jumps forward, and the
		// others jump back unconditionally.
		decided := c.u.seq.newLabel()
		c.u.seq.emitJump(loc, decideOp, decided, item, 0)
		c.u.seq.emitJump(loc, bytecode.OpJump, loop, 0, 0)
		c.u.seq.useLabel(decided)
		// POP_ITER; the result of an element that decides it
		c.emitLoadConst(loc, dst, constOparg == bytecode.CommonConstantBuiltinAny)
		c.u.seq.emitJump(loc, bytecode.OpJump, end, 0, 0)
	}
	c.u.seq.useLabel(cleanup)
	switch {
	case constOparg == bytecode.CommonConstantBuiltinTuple:
		c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, dst, container, INTRINSIC_LIST_TO_TUPLE)
	case building:
		c.u.seq.emit(loc, bytecode.OpMove, 0, dst, container, 0)
	default:
		c.emitLoadConst(loc, dst, constOparg == bytecode.CommonConstantBuiltinAll)
	}
	c.u.seq.emitJump(loc, bytecode.OpJump, end, 0, 0)
	c.u.seq.useLabel(skip)
	return true, nil
}

func (c *compiler) codegenCallEx(x *ast.Call, dst int32) *pyerr.Exception {
	base := c.u.regs.allocRun(4)
	if ex := c.visitExpr(x.Func, base); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(x.Func), bytecode.OpLoadNull, 0, base+1, 0, 0)
	return c.callHelperEx(LOC(x), dst, base, nil, x.Args, "", x.Keywords)
}

// callHelperEx is the ex_call part of codegen_call_helper_impl. orochi: the
// callable and NULL are in the registers base and base+1, and pushed are the
// registers of the arguments that C has on the stack already.
func (c *compiler) callHelperEx(loc location, dst, base int32, pushed []int32, args []ast.ExprTy, injectedArg string, keywords []ast.KeywordTy) *pyerr.Exception {
	/* Do positional arguments. */
	if len(pushed)+len(args) == 0 && injectedArg == "" {
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, base+2, base+2, 0)
	} else if len(pushed) == 0 && len(args) == 1 && hasStarred(args) {
		// A lone *args is passed as it is, and CALL_FUNCTION_EX turns
		// anything but an exact tuple into one (and names the function when
		// the object is not iterable).
		if ex := c.visitExpr(args[0].(*ast.Starred).Value, base+2); ex != nil {
			return ex
		}
	} else if ex := c.starunpackHelperImpl(args, base+2, bytecode.OpBuildTuple, loc, pushed, injectedArg); ex != nil {
		return ex
	}
	/* Then keyword arguments */
	if len(keywords) != 0 {
		if ex := c.codegenCallExKeywords(loc, keywords, base+3, base); ex != nil {
			return ex
		}
	} else {
		c.u.seq.emit(loc, bytecode.OpLoadNull, 0, base+3, 0, 0)
	}
	c.u.seq.emit(loc, bytecode.OpCallEx, 0, dst, base, 0)
	return nil
}

// codegenCallExKeywords makes in dict the dict of the keyword arguments of
// a call with ** unpacking, as the keyword part of codegen_call_helper_impl
// makes it, all at loc: each run of name=value keywords is a dict of its
// own (codegenSubkwargs), and every run or ** mapping after the first one
// is merged into the dict with DictMerge, which refuses a repeated keyword
// and names the callable in callable when it does.
func (c *compiler) codegenCallExKeywords(loc location, keywords []ast.KeywordTy, dict, callable int32) *pyerr.Exception {
	haveDict := false
	nseen := 0 // the number of name=value keywords since the last **
	merge := func(begin, end int) *pyerr.Exception {
		if !haveDict {
			haveDict = true
			return c.codegenSubkwargs(loc, keywords, begin, end, dict)
		}
		mark := c.u.regs.mark()
		sub := c.u.regs.alloc()
		if ex := c.codegenSubkwargs(loc, keywords, begin, end, sub); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpDictMerge, 0, dict, sub, callable)
		c.u.regs.release(mark)
		return nil
	}
	for i, kw := range keywords {
		if kw.Arg != "" {
			nseen++
			continue
		}
		// A keyword argument unpacking.
		if nseen != 0 {
			if ex := merge(i-nseen, i); ex != nil {
				return ex
			}
			nseen = 0
		}
		if !haveDict {
			c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dict, dict, 0)
			haveDict = true
		}
		mark := c.u.regs.mark()
		v := c.u.regs.alloc()
		if ex := c.visitExpr(kw.Value, v); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpDictMerge, 0, dict, v, callable)
		c.u.regs.release(mark)
	}
	if nseen != 0 {
		// Pack up any trailing keyword arguments.
		return merge(len(keywords)-nseen, len(keywords))
	}
	return nil
}

// codegenSubkwargs is codegen_subkwargs: the dict of the name=value
// keywords begin..end-1 in dst. A run of more than _PY_STACK_USE_GUIDELINE
// operands is built one keyword at a time with BUILD_MAP 0 and MAP_ADD, at
// no location; a shorter one is a run of registers for one BUILD_MAP.
func (c *compiler) codegenSubkwargs(loc location, keywords []ast.KeywordTy, begin, end int, dst int32) *pyerr.Exception {
	n := end - begin
	key := func(kw ast.KeywordTy, reg int32) {
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(kw.Arg)})
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, reg, int32(idx), 0)
	}
	if n*2 > _PY_STACK_USE_GUIDELINE {
		c.u.seq.emit(noLocation, bytecode.OpBuildMap, 0, dst, dst, 0)
		for _, kw := range keywords[begin:end] {
			mark := c.u.regs.mark()
			k, v := c.u.regs.alloc(), c.u.regs.alloc()
			key(kw, k)
			if ex := c.visitExpr(kw.Value, v); ex != nil {
				return ex
			}
			c.u.seq.emit(noLocation, bytecode.OpMapAdd, 0, dst, k, v)
			c.u.regs.release(mark)
		}
		return nil
	}
	mark := c.u.regs.mark()
	run := c.u.regs.allocRun(2 * n)
	for i, kw := range keywords[begin:end] {
		key(kw, run+int32(2*i))
		if ex := c.visitExpr(kw.Value, run+int32(2*i)+1); ex != nil {
			return ex
		}
	}
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, run, int32(n))
	c.u.regs.release(mark)
	return nil
}

// The opargs of CONVERT_VALUE and the conversions of BUILD_INTERPOLATION
// (Include/internal/pycore_ceval.h).
const (
	FVC_NONE  = 0x0
	FVC_STR   = 0x1
	FVC_REPR  = 0x2
	FVC_ASCII = 0x3
)

// fvcOparg is the FVC_* code of an f-string or t-string conversion
// character, as codegen_formatted_value and codegen_interpolation choose
// it.
func (c *compiler) fvcOparg(conversion int) (int, *pyerr.Exception) {
	switch conversion {
	case 's':
		return FVC_STR, nil
	case 'r':
		return FVC_REPR, nil
	case 'a':
		return FVC_ASCII, nil
	}
	return 0, c.systemError("Unrecognized conversion character %d", conversion)
}

// codegenFormattedValue translates codegen_formatted_value.
func (c *compiler) codegenFormattedValue(e *ast.FormattedValue, dst int32) *pyerr.Exception {
	conversion := e.Conversion
	// The expression to be formatted.
	v := c.u.regs.alloc()
	if ex := c.visitExpr(e.Value, v); ex != nil {
		return ex
	}
	loc := LOC(e)
	if conversion != -1 {
		oparg, ex := c.fvcOparg(conversion)
		if ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpConvertValue, 0, v, v, int32(oparg))
	}
	if e.FormatSpec != nil {
		// Evaluate the format spec, and update our opcode arg.
		spec := c.u.regs.alloc()
		if ex := c.visitExpr(e.FormatSpec, spec); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpFormatWithSpec, 0, dst, v, spec)
	} else {
		c.u.seq.emit(loc, bytecode.OpFormatSimple, 0, dst, v, 0)
	}
	return nil
}

// codegenTemplateStr translates codegen_template_str: BUILD_TEMPLATE takes
// the tuple of the strings, with an empty string before an interpolation
// that follows an interpolation or starts the template and after one that
// ends it, and the tuple of the interpolations.
func (c *compiler) codegenTemplateStr(e *ast.TemplateStr, dst int32) *pyerr.Exception {
	loc := LOC(e)
	values := e.Values

	lastWasInterpolation := true
	stringslen := 0
	for _, value := range values {
		if _, ok := value.(*ast.Interpolation); ok {
			if lastWasInterpolation {
				stringslen++
			}
			lastWasInterpolation = true
		} else {
			stringslen++
			lastWasInterpolation = false
		}
	}
	if lastWasInterpolation {
		stringslen++
	}
	strings := c.u.regs.alloc()
	run := c.u.regs.allocRun(stringslen)
	i := int32(0)
	lastWasInterpolation = true
	for _, value := range values {
		if _, ok := value.(*ast.Interpolation); ok {
			if lastWasInterpolation {
				c.emitLoadConst(loc, run+i, ast.Str(""))
				i++
			}
			lastWasInterpolation = true
		} else {
			if ex := c.visitExpr(value, run+i); ex != nil {
				return ex
			}
			i++
			lastWasInterpolation = false
		}
	}
	if lastWasInterpolation {
		c.emitLoadConst(loc, run+i, ast.Str(""))
	}
	c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, strings, run, int32(stringslen))

	interpolationslen := 0
	for _, value := range values {
		if _, ok := value.(*ast.Interpolation); ok {
			interpolationslen++
		}
	}
	interpolations := c.u.regs.alloc()
	run = c.u.regs.allocRun(interpolationslen)
	i = 0
	for _, value := range values {
		if ip, ok := value.(*ast.Interpolation); ok {
			if ex := c.codegenInterpolation(ip, run+i); ex != nil {
				return ex
			}
			i++
		}
	}
	c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, interpolations, run, int32(interpolationslen))
	c.u.seq.emit(loc, bytecode.OpBuildTemplate, 0, dst, strings, interpolations)
	return nil
}

// codegenInterpolation translates codegen_interpolation: BUILD_INTERPOLATION
// reads the value, the expression's text and the format spec from a run of
// registers, and its flags are CPython's oparg (bit 0: a format spec; the
// conversion from bit 2).
func (c *compiler) codegenInterpolation(e *ast.Interpolation, dst int32) *pyerr.Exception {
	loc := LOC(e)
	n := 2
	if e.FormatSpec != nil {
		n = 3
	}
	run := c.u.regs.allocRun(n)

	if ex := c.visitExpr(e.Value, run); ex != nil {
		return ex
	}
	c.emitLoadConst(loc, run+1, e.Str)

	oparg := 2
	if e.FormatSpec != nil {
		oparg++
		if ex := c.visitExpr(e.FormatSpec, run+2); ex != nil {
			return ex
		}
	}

	conversion := e.Conversion
	if conversion != -1 {
		fvc, ex := c.fvcOparg(conversion)
		if ex != nil {
			return ex
		}
		oparg |= fvc << 2
	}

	c.u.seq.emit(loc, bytecode.OpBuildInterpolation, uint8(oparg), dst, run, 0)
	return nil
}

// codegenJoinedStr translates codegen_joined_str.
func (c *compiler) codegenJoinedStr(e *ast.JoinedStr, dst int32) *pyerr.Exception {
	loc := LOC(e)
	valueCount := len(e.Values)
	if valueCount > _PY_STACK_USE_GUIDELINE {
		// ''.join([values...]): the method and its self, then the list.
		empty := c.u.regs.alloc()
		c.emitLoadConst(loc, empty, ast.Str(""))
		base := c.u.regs.allocRun(3)
		c.u.seq.emit(loc, bytecode.OpLoadMethod, 0, base, empty, c.addopName("join"))
		c.u.seq.emit(loc, bytecode.OpBuildList, 0, base+2, base+2, 0)
		for _, value := range e.Values {
			mark := c.u.regs.mark()
			v := c.u.regs.alloc()
			if ex := c.visitExpr(value, v); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, bytecode.OpListAppend, 0, base+2, v, 0)
			c.u.regs.release(mark)
		}
		c.u.seq.emit(loc, bytecode.OpCall, 0, dst, base, 1)
		return nil
	}
	switch valueCount {
	case 0:
		c.emitLoadConst(loc, dst, ast.Str(""))
	case 1:
		// VISIT_SEQ of the one value leaves it as the result.
		return c.visitExpr(e.Values[0], dst)
	default:
		base := c.u.regs.allocRun(valueCount)
		for i, value := range e.Values {
			if ex := c.visitExpr(value, base+int32(i)); ex != nil {
				return ex
			}
		}
		c.u.seq.emit(loc, bytecode.OpBuildString, 0, dst, base, int32(valueCount))
	}
	return nil
}

// emitYieldFromReady is codegen_add_yield_from for an iterator/awaitable that
// is already in iter. The handler around OpYield is the register-bytecode form
// of SEND's SETUP_FINALLY and CLEANUP_THROW block.
func (c *compiler) emitYieldFromReady(loc location, iter, dst int32, await bool) *pyerr.Exception {
	send := c.u.regs.alloc()
	c.emitLoadNone(loc, send)
	loop, exit, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(loop)
	c.u.seq.emitJump(loc, bytecode.OpSend, exit, send, iter)
	ystart, yend := c.u.seq.newLabel(), c.u.seq.newLabel()
	c.u.seq.useLabel(ystart)
	c.u.seq.emit(loc, bytecode.OpYield, 1, send, send, iter)
	c.u.seq.useLabel(yend)
	c.u.seq.emitJumpNoInterrupt(loc, loop)
	c.u.seq.protect(ystart, yend, cleanup, exc, false)
	c.u.seq.useLabel(cleanup)
	c.u.seq.emit(loc, bytecode.OpCleanupThrow, 0, send, exc, 0)
	c.u.seq.useLabel(exit)
	if dst != send {
		c.u.seq.emit(loc, bytecode.OpMove, 0, dst, send, 0) // END_SEND
	}
	return nil
}

// codegenYieldFrom is the YieldFrom and Await cases of codegen_visit_expr,
// for the expression at loc.
func (c *compiler) codegenYieldFrom(loc location, value ast.ExprTy, dst int32, await bool) *pyerr.Exception {
	iter := c.u.regs.alloc()
	if ex := c.visitExpr(value, iter); ex != nil {
		return ex
	}
	if await {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, iter, iter, 0)
	} else {
		c.u.seq.emit(loc, bytecode.OpGetYieldFromIter, 0, iter, iter, 0)
	}
	return c.emitYieldFromReady(loc, iter, dst, await)
}

func (c *compiler) codegenAwait(x *ast.Await, dst int32) *pyerr.Exception {
	return c.codegenYieldFrom(LOC(x), x.Value, dst, true)
}
