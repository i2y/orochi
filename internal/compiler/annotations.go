// Translated from CPython 3.15.3 Python/codegen.c: PEP 649/749 annotation
// scopes, deferred module and class annotations, and function annotations.
//
// orochi: CPython's visitors leave values on the stack. Here the value that
// an annotation scope returns is passed explicitly to
// codegenLeaveAnnotationsScope as a register.

package compiler

import (
	"math/big"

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
	c.emitLoadConst(loc, limit, big.NewInt(2))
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
				c.u.seq.emit(sloc, bytecode.OpLoadGlobal, 0, cond, c.addopName("__conditional_annotations__"), 0)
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

// codegenVisitAnnexpr translates codegen_visit_annexpr: it loads the
// annotation's string (ast_unparse.go) into dst.
func (c *compiler) codegenVisitAnnexpr(annotation ast.ExprTy, dst int32) *pyerr.Exception {
	loc := LOC(annotation)
	// ADDOP_LOAD_CONST_NEW(c, loc, _PyAST_ExprAsUnicode(annotation))
	str, ex := _PyAST_ExprAsUnicode(annotation)
	if ex != nil {
		return ex
	}
	idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: str})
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
		// CPython 3.15's order is posonlyargs, args, vararg, kwonlyargs, kwarg, return.
		for _, a := range args.Posonlyargs {
			if ex := one(a.Arg, a.Annotation); ex != nil {
				return 0, ex
			}
		}
		for _, a := range args.Args {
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

// codegenCheckAnnExpr translates codegen_check_ann_expr: the expression
// is evaluated and its value discarded. orochi: the POP_TOP is a NOP at
// its location, which keeps its line where no other instruction has it.
func (c *compiler) codegenCheckAnnExpr(e ast.ExprTy) *pyerr.Exception {
	v := c.u.regs.alloc()
	if ex := c.visitExpr(e, v); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(e), bytecode.OpNop, 0, 0, 0, 0)
	return nil
}

// codegenCheckAnnotation translates codegen_check_annotation.
func (c *compiler) codegenCheckAnnotation(s *ast.AnnAssign) *pyerr.Exception {
	// Annotations of complex targets does not produce anything
	// under annotations future.
	if c.future.FfFeatures&symtable.CO_FUTURE_ANNOTATIONS != 0 {
		return nil
	}
	// Annotations are only evaluated in a module or class.
	if c.u.scopeType == COMPILE_SCOPE_MODULE || c.u.scopeType == COMPILE_SCOPE_CLASS {
		return c.codegenCheckAnnExpr(s.Annotation)
	}
	return nil
}

// codegenCheckAnnSubscr translates codegen_check_ann_subscr.
func (c *compiler) codegenCheckAnnSubscr(e ast.ExprTy) *pyerr.Exception {
	// We check that everything in a subscript is defined at runtime.
	switch x := e.(type) {
	case *ast.Slice:
		if x.Lower != nil {
			if ex := c.codegenCheckAnnExpr(x.Lower); ex != nil {
				return ex
			}
		}
		if x.Upper != nil {
			if ex := c.codegenCheckAnnExpr(x.Upper); ex != nil {
				return ex
			}
		}
		if x.Step != nil {
			if ex := c.codegenCheckAnnExpr(x.Step); ex != nil {
				return ex
			}
		}
		return nil
	case *ast.Tuple:
		// extended slice
		for _, elt := range x.Elts {
			if ex := c.codegenCheckAnnSubscr(elt); ex != nil {
				return ex
			}
		}
		return nil
	default:
		return c.codegenCheckAnnExpr(e)
	}
}

// exprKindNumber is the value of e's kind in CPython's _expr_kind
// enumeration, which starts at BoolOp_kind = 1.
func exprKindNumber(e ast.ExprTy) int {
	return int(e.NodeKind()-ast.BoolOp_kind) + 1
}

// codegenAnnAssign translates codegen_annassign.
func (c *compiler) codegenAnnAssign(s *ast.AnnAssign) *pyerr.Exception {
	loc := LOC(s)
	targ := s.Target
	futureAnnotations := c.future.FfFeatures&symtable.CO_FUTURE_ANNOTATIONS != 0

	// We perform the actual assignment first.
	if s.Value != nil {
		v := c.u.regs.alloc()
		if ex := c.visitExpr(s.Value, v); ex != nil {
			return ex
		}
		if ex := c.codegenStoreTarget(targ, v); ex != nil {
			return ex
		}
	}
	switch t := targ.(type) {
	case *ast.Name:
		// If we have a simple name in a module or class, store annotation.
		if s.Simple != 0 &&
			(c.u.scopeType == COMPILE_SCOPE_MODULE || c.u.scopeType == COMPILE_SCOPE_CLASS) {
			if futureAnnotations {
				av := c.u.regs.alloc()
				if ex := c.codegenVisitAnnexpr(s.Annotation, av); ex != nil {
					return ex
				}
				anns := c.u.regs.alloc()
				c.u.seq.emit(loc, bytecode.OpLoadName, 0, anns, c.addopName("__annotations__"), 0)
				mangled := c.maybeMangle(string(t.Id))
				kr := c.u.regs.alloc()
				ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: mangled})
				c.u.seq.emit(loc, bytecode.OpLoadConst, 0, kr, int32(ki), 0)
				c.u.seq.emit(loc, bytecode.OpStoreItem, 0, anns, kr, av)
			} else {
				conditionalAnnotationIndex, conditional := c.addDeferredAnnotation(s)
				if conditional {
					set := c.u.regs.alloc()
					if c.u.scopeType == COMPILE_SCOPE_CLASS {
						c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, set, c.addCellvar("__conditional_annotations__"), 0)
					} else {
						c.u.seq.emit(loc, bytecode.OpLoadName, 0, set, c.addopName("__conditional_annotations__"), 0)
					}
					ir := c.u.regs.alloc()
					ci := c.addConst(bytecode.Const{Kind: bytecode.ConstInt, Int: int64(conditionalAnnotationIndex)})
					c.u.seq.emit(loc, bytecode.OpLoadConst, 0, ir, int32(ci), 0)
					// SET_ADD 1; POP_TOP: the set's register is not
					// read again.
					c.u.seq.emit(loc, bytecode.OpSetAdd, 0, set, ir, 0)
				}
			}
		}
	case *ast.Attribute:
		if s.Value == nil {
			if ex := c.codegenCheckAnnExpr(t.Value); ex != nil {
				return ex
			}
		}
	case *ast.Subscript:
		if s.Value == nil {
			if ex := c.codegenCheckAnnExpr(t.Value); ex != nil {
				return ex
			}
			if ex := c.codegenCheckAnnSubscr(t.Slice); ex != nil {
				return ex
			}
		}
	default:
		return c.systemError("invalid node type (%d) for annotated assignment", exprKindNumber(targ))
	}
	// Annotation is evaluated last.
	if futureAnnotations && s.Simple == 0 {
		if ex := c.codegenCheckAnnotation(s); ex != nil {
			return ex
		}
	}
	return nil
}
