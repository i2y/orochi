// Translated from CPython 3.14.6 Python/codegen.c: PEP 649/749 annotation
// scopes, deferred module and class annotations, and function annotations.
//
// orochi: CPython's visitors leave values on the stack. Here the value that
// an annotation scope returns is passed explicitly to
// codegenLeaveAnnotationsScope as a register.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

// addDeferredAnnotation translates _PyCompile_AddDeferredAnnotation. It
// returns the conditional index and whether that index is conditional (C
// returns a NULL PyObject in the unconditional case).
func (c *compiler) addDeferredAnnotation(st ast.StmtTy) (int, bool) {
	u := c.u
	idx := -1
	conditional := false
	if u.scopeType == COMPILE_SCOPE_MODULE || u.inConditionalBlock != 0 {
		idx = u.nextConditionalAnnotation
		u.nextConditionalAnnotation++
		conditional = true
	}
	u.deferredAnnotations = append(u.deferredAnnotations, st)
	u.conditionalAnnotationIndices = append(u.conditionalAnnotationIndices, idx)
	return idx, conditional
}

// codegenSetupAnnotationsScope translates codegen_setup_annotations_scope.
func (c *compiler) codegenSetupAnnotationsScope(loc location, key any, name string) *pyerr.Exception {
	if !c.enterScope(name, COMPILE_SCOPE_ANNOTATIONS, key, loc.Lineno, "", 0, 1, 0) {
		return c.err
	}
	// if .format > VALUE_WITH_FAKE_GLOBALS: raise NotImplementedError
	// .format is the sole positional-only parameter and therefore fast local 0.
	format := int32(0)
	limit := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, limit, 2, 0)
	cmp := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGt, 0, cmp, format, limit)
	body := c.u.seq.newLabel()
	c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, body, cmp, 0)
	err := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, err, 1, 0)
	c.u.seq.emit(loc, bytecode.OpRaise, 0, err, -1, 0)
	c.u.seq.useLabel(body)
	return nil
}

// codegenLeaveAnnotationsScope translates codegen_leave_annotations_scope.
// value is the register holding the annotation scope's result (the TOS in C).
// The returned register, now in the parent scope, holds the function object.
func (c *compiler) codegenLeaveAnnotationsScope(loc location, value int32) (int32, *pyerr.Exception) {
	c.u.seq.emit(loc, bytecode.OpReturn, 0, value, 0, 0)
	co, ex := c.optimizeAndAssemble(true)
	if ex != nil {
		c.exitScope()
		return 0, ex
	}
	// codegen.c rewrites the internal positional-only parameter name .format
	// to the public name format after assembling the annotation function.
	if len(co.LocalsPlusNames) != 0 && co.LocalsPlusNames[0] == ".format" {
		co.LocalsPlusNames[0] = "format"
	}
	c.exitScope()
	fn := c.u.regs.alloc()
	if ex := c.emitMakeFunction(loc, co, 0, fn, -1, -1, -1, -1); ex != nil {
		return 0, ex
	}
	return fn, nil
}

// codegenDeferredAnnotationsBody translates codegen_deferred_annotations_body
// and returns the register holding the annotations dict.
func (c *compiler) codegenDeferredAnnotationsBody(loc location, deferred []ast.StmtTy, indices []int, scopeType int) (int32, *pyerr.Exception) {
	result := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, result, result, 0)
	for i, st0 := range deferred {
		st := st0.(*ast.AnnAssign)
		name, ok := st.Target.(*ast.Name)
		if !ok {
			return 0, c.systemError("deferred annotation target is not a Name")
		}
		mangled := c.mangle(string(name.Id))
		idx := indices[i]
		notSet := c.u.seq.newLabel()
		sloc := LOC(st)
		if idx != -1 {
			ir := c.u.regs.alloc()
			ci := c.addConst(bytecode.Const{Kind: bytecode.ConstInt, Int: int64(idx)})
			c.u.seq.emit(sloc, bytecode.OpLoadConst, 0, ir, int32(ci), 0)
			cond := c.u.regs.alloc()
			if scopeType == COMPILE_SCOPE_CLASS {
				// ADDOP_NAME(c, LOC(st), LOAD_DEREF, __conditional_annotations__,
				// freevars): codegen_addop_name adds the name to this
				// __annotate__ unit's free variables; the class's cell is
				// passed in through the closure.
				op := c.addFreevar("__conditional_annotations__")
				c.u.seq.emit(sloc, bytecode.OpLoadDeref, 0, cond, op, 0)
			} else {
				c.u.seq.emit(sloc, bytecode.OpLoadGlobal, 0, cond, int32(c.addName("__conditional_annotations__")), 0)
			}
			in := c.u.regs.alloc()
			c.u.seq.emit(sloc, bytecode.OpIn, 0, in, ir, cond)
			c.u.seq.emitJump(sloc, bytecode.OpJumpIfFalse, notSet, in, 0)
		}
		av := c.u.regs.alloc()
		if ex := c.visitExpr(st.Annotation, av); ex != nil {
			return 0, ex
		}
		kr := c.u.regs.alloc()
		ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: mangled})
		c.u.seq.emit(sloc, bytecode.OpLoadConst, 0, kr, int32(ki), 0)
		c.u.seq.emit(loc, bytecode.OpStoreItem, 0, result, kr, av)
		c.u.seq.useLabel(notSet)
	}
	return result, nil
}

// startAnnotationSetup and endAnnotationSetup translate
// _PyCompile_StartAnnotationSetup and _PyCompile_EndAnnotationSetup.
func (c *compiler) startAnnotationSetup() {
	u := c.u
	u.stashedSeq = u.seq
	u.seq = newInstrSequence()
}

func (c *compiler) endAnnotationSetup() {
	u := c.u
	ann := u.seq
	parent := u.stashedSeq
	u.stashedSeq = nil
	u.seq = parent
	// The module's ANNOTATIONS_PLACEHOLDER immediately follows the leading
	// RESUME analogue (one NOP in orochi), so the setup sequence is inserted
	// at instruction index 1.
	parent.insertUnlabeledSequence(1, ann)
}

// codegenProcessDeferredAnnotations translates
// codegen_process_deferred_annotations.
func (c *compiler) codegenProcessDeferredAnnotations(loc location) *pyerr.Exception {
	u := c.u
	if len(u.deferredAnnotations) == 0 {
		return nil
	}
	deferred := append([]ast.StmtTy(nil), u.deferredAnnotations...)
	indices := append([]int(nil), u.conditionalAnnotationIndices...)
	scopeType := u.scopeType
	needSeparateBlock := scopeType == COMPILE_SCOPE_MODULE
	if needSeparateBlock {
		c.startAnnotationSetup()
	}
	ste := u.ste
	if ste.SteAnnotationBlock == nil {
		return c.systemError("deferred annotations without an annotation block")
	}
	key := uint64(ste.SteId) + 1
	if ex := c.codegenSetupAnnotationsScope(loc, key, ste.SteAnnotationBlock.SteName); ex != nil {
		return ex
	}
	result, ex := c.codegenDeferredAnnotationsBody(loc, deferred, indices, scopeType)
	if ex != nil {
		c.exitScope()
		return ex
	}
	annotate, ex := c.codegenLeaveAnnotationsScope(loc, result)
	if ex != nil {
		return ex
	}
	store := "__annotate__"
	if ste.SteType == symtable.ClassBlock {
		store = "__annotate_func__"
	}
	c.storeName(loc, store, annotate)
	if needSeparateBlock {
		c.endAnnotationSetup()
	}
	return nil
}

// sourceSegment returns the source slice denoted by line/column byte offsets.
// orochi: this is a temporary approximation of _PyAST_ExprAsUnicode for
// future annotations. The exact limited unparser is still to be translated;
// simple annotations (the great majority) are already spelled identically.
func sourceSegment(src []byte, e ast.ExprTy) string {
	loc := LOC(e)
	if len(src) == 0 || loc.Lineno <= 0 || loc.EndLineno <= 0 {
		return ""
	}
	offset := func(line, col int) int {
		at := 0
		for ln := 1; ln < line; ln++ {
			for at < len(src) && src[at] != '\n' {
				at++
			}
			if at == len(src) {
				return -1
			}
			at++
		}
		if at+col > len(src) {
			return -1
		}
		return at + col
	}
	start := offset(loc.Lineno, loc.ColOffset)
	end := offset(loc.EndLineno, loc.EndColOffset)
	if start < 0 || end < start || end > len(src) {
		return ""
	}
	return string(src[start:end])
}

// codegenVisitAnnexpr translates codegen_visit_annexpr.
func (c *compiler) codegenVisitAnnexpr(annotation ast.ExprTy, dst int32) *pyerr.Exception {
	loc := LOC(annotation)
	idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: sourceSegment(c.src, annotation)})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
	return nil
}

// codegenArgAnnotation translates codegen_argannotation into the key and
// value registers of one BUILD_MAP pair. It reports whether an annotation was present.
func (c *compiler) codegenArgAnnotation(id ast.Identifier, annotation ast.ExprTy, keyReg, valueReg int32, loc location) (bool, *pyerr.Exception) {
	if annotation == nil {
		return false, nil
	}
	mangled := c.maybeMangle(string(id))
	ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: mangled})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, keyReg, int32(ki), 0)
	if c.future.FfFeatures&symtable.CO_FUTURE_ANNOTATIONS != 0 {
		if ex := c.codegenVisitAnnexpr(annotation, valueReg); ex != nil {
			return false, ex
		}
	} else if st, ok := annotation.(*ast.Starred); ok {
		// *args: *Ts. See codegen_argannotation: evaluate the TypeVarTuple and
		// unpack its one-element annotation sequence.
		v := c.u.regs.alloc()
		if ex := c.visitExpr(st.Value, v); ex != nil {
			return false, ex
		}
		c.u.seq.emit(loc, bytecode.OpUnpackSequence, 0, valueReg, v, 1)
	} else {
		if ex := c.visitExpr(annotation, valueReg); ex != nil {
			return false, ex
		}
	}
	return true, nil
}

func countArgAnnotations(args []ast.ArgTy) int {
	n := 0
	for _, a := range args {
		if a.Annotation != nil {
			n++
		}
	}
	return n
}

func countFunctionAnnotations(args ast.ArgumentsTy, returns ast.ExprTy) int {
	if args == nil {
		if returns != nil {
			return 1
		}
		return 0
	}
	n := countArgAnnotations(args.Args) + countArgAnnotations(args.Posonlyargs) + countArgAnnotations(args.Kwonlyargs)
	if args.Vararg != nil && args.Vararg.Annotation != nil {
		n++
	}
	if args.Kwarg != nil && args.Kwarg.Annotation != nil {
		n++
	}
	if returns != nil {
		n++
	}
	return n
}

// codegenAnnotationsInScope translates codegen_annotations_in_scope. It
// returns the register of the constructed annotations dict.
func (c *compiler) codegenAnnotationsInScope(loc location, args ast.ArgumentsTy, returns ast.ExprTy) (int32, *pyerr.Exception) {
	count := countFunctionAnnotations(args, returns)
	base := c.u.regs.allocRun(2 * count)
	out := c.u.regs.alloc()
	pos := 0
	one := func(id ast.Identifier, annotation ast.ExprTy) *pyerr.Exception {
		if annotation == nil {
			return nil
		}
		ok, ex := c.codegenArgAnnotation(id, annotation, base+int32(2*pos), base+int32(2*pos+1), loc)
		if ex != nil {
			return ex
		}
		if ok {
			pos++
		}
		return nil
	}
	if args != nil {
		// CPython's order is args, posonlyargs, vararg, kwonlyargs, kwarg, return.
		for _, a := range args.Args {
			if ex := one(a.Arg, a.Annotation); ex != nil {
				return 0, ex
			}
		}
		for _, a := range args.Posonlyargs {
			if ex := one(a.Arg, a.Annotation); ex != nil {
				return 0, ex
			}
		}
		if args.Vararg != nil {
			if ex := one(args.Vararg.Arg, args.Vararg.Annotation); ex != nil {
				return 0, ex
			}
		}
		for _, a := range args.Kwonlyargs {
			if ex := one(a.Arg, a.Annotation); ex != nil {
				return 0, ex
			}
		}
		if args.Kwarg != nil {
			if ex := one(args.Kwarg.Arg, args.Kwarg.Annotation); ex != nil {
				return 0, ex
			}
		}
	}
	if ex := one("return", returns); ex != nil {
		return 0, ex
	}
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, out, base, int32(count))
	return out, nil
}

// codegenFunctionAnnotations translates codegen_function_annotations. The
// second result is the register of the __annotate__ function in the defining
// scope (or -1 when there are no annotations).
func (c *compiler) codegenFunctionAnnotations(loc location, args ast.ArgumentsTy, returns ast.ExprTy) (int, int32, *pyerr.Exception) {
	ste, ok := symtable.PySymtableLookupOptional(c.st, args)
	if !ok || ste == nil {
		return 0, -1, c.systemError("missing annotation symtable entry for function arguments")
	}
	if !ste.SteAnnotationsUsed {
		return 0, -1, nil
	}
	if ex := c.codegenSetupAnnotationsScope(loc, args, ste.SteName); ex != nil {
		return 0, -1, ex
	}
	result, ex := c.codegenAnnotationsInScope(loc, args, returns)
	if ex != nil {
		c.exitScope()
		return 0, -1, ex
	}
	annotate, ex := c.codegenLeaveAnnotationsScope(loc, result)
	if ex != nil {
		return 0, -1, ex
	}
	return MAKE_FUNCTION_ANNOTATE, annotate, nil
}

// codegenAnnAssign translates codegen_annassign's annotation bookkeeping.
// Non-simple annotation-expression warnings are handled separately by the
// expression checker; this is the runtime and deferred-annotation part.
func (c *compiler) codegenAnnAssign(x *ast.AnnAssign) *pyerr.Exception {
	loc := LOC(x)
	futureAnnotations := c.future.FfFeatures&symtable.CO_FUTURE_ANNOTATIONS != 0
	// The assignment itself is performed first.
	if x.Value != nil {
		v := c.u.regs.alloc()
		if ex := c.visitExpr(x.Value, v); ex != nil {
			return ex
		}
		if ex := c.codegenStoreTarget(x.Target, v); ex != nil {
			return ex
		}
	}
	targ, isName := x.Target.(*ast.Name)
	if isName && x.Simple != 0 && (c.u.scopeType == COMPILE_SCOPE_MODULE || c.u.scopeType == COMPILE_SCOPE_CLASS) {
		if futureAnnotations {
			av := c.u.regs.alloc()
			if ex := c.codegenVisitAnnexpr(x.Annotation, av); ex != nil {
				return ex
			}
			anns := c.u.regs.alloc()
			c.loadName(loc, "__annotations__", anns)
			kr := c.u.regs.alloc()
			mangled := c.maybeMangle(string(targ.Id))
			ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: mangled})
			c.u.seq.emit(loc, bytecode.OpLoadConst, 0, kr, int32(ki), 0)
			c.u.seq.emit(loc, bytecode.OpStoreItem, 0, anns, kr, av)
		} else {
			idx, conditional := c.addDeferredAnnotation(x)
			if conditional {
				set := c.u.regs.alloc()
				if c.u.scopeType == COMPILE_SCOPE_CLASS {
					// ADDOP_NAME(..., LOAD_DEREF, ..., cellvars)
					op := c.addCellvar("__conditional_annotations__")
					c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, set, op, 0)
				} else {
					c.u.seq.emit(loc, bytecode.OpLoadName, 0, set, int32(c.addName("__conditional_annotations__")), 0)
				}
				ir := c.u.regs.alloc()
				ci := c.addConst(bytecode.Const{Kind: bytecode.ConstInt, Int: int64(idx)})
				c.u.seq.emit(loc, bytecode.OpLoadConst, 0, ir, int32(ci), 0)
				c.u.seq.emit(loc, bytecode.OpSetAdd, 0, set, ir, 0)
			}
		}
	}
	return nil
}
