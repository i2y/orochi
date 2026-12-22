// Translated from CPython 3.15.3 Python/codegen.c: statement code generation.

package compiler

import (
	"math"
	"slices"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

func (c *compiler) codegenModule(start location, body []ast.StmtTy, interactive bool) *pyerr.Exception {
	if interactive {
		c.interactive = true
	}
	// _PyCodegen_Module: module annotations may be partially executed, so the
	// conditional-annotation set is created before the module body.
	if c.u.ste.SteHasConditionalAnnotations {
		v := c.u.regs.alloc()
		c.u.seq.emit(start, bytecode.OpBuildSet, 0, v, v, 0)
		c.u.seq.emit(start, bytecode.OpStoreName, 0, v, int32(c.addName("__conditional_annotations__")), 0)
	}
	return c.codegenBody(start, body, interactive)
}

// codegenStmtSeq is CPython's VISIT_SEQ(c, stmt, ...), used for nested suites.
// Unlike codegen_body it neither handles a docstring nor processes deferred
// annotations: both are properties of the outermost body of a scope.
func (c *compiler) codegenStmtSeq(body []ast.StmtTy) *pyerr.Exception {
	for _, st := range body {
		if ex := c.codegenStmt(st); ex != nil {
			return ex
		}
		if c.err != nil {
			return c.err
		}
	}
	return nil
}

// codegenBody translates codegen_body.
func (c *compiler) codegenBody(loc location, body []ast.StmtTy, isInteractive bool) *pyerr.Exception {
	ste := c.u.ste
	futureAnnotations := c.future.FfFeatures&symtable.CO_FUTURE_ANNOTATIONS != 0
	if futureAnnotations && ste.SteAnnotationsUsed {
		c.u.seq.emit(loc, bytecode.OpSetupAnnotations, 0, 0, 0, 0)
	}
	if len(body) == 0 {
		return nil
	}
	firstInstr := 0
	if !isInteractive && ste.SteHasDocstring {
		doc, ok := getDocString(body)
		if !ok {
			return c.systemError("ste_has_docstring without a docstring")
		}
		firstInstr = 1
		exprStmt := body[0].(*ast.Expr)
		dr := c.u.regs.alloc()
		c.emitLoadConst(LOC(exprStmt.Value), dr, ast.Str(cleanDoc(string(doc))))
		c.storeName(noLocation, "__doc__", dr)
	}
	for _, st := range body[firstInstr:] {
		if ex := c.codegenStmt(st); ex != nil {
			return ex
		}
		if c.err != nil {
			return c.err
		}
	}
	if !futureAnnotations {
		return c.codegenProcessDeferredAnnotations(loc)
	}
	return nil
}

// codegenCondBlock is codegen.c's CODEGEN_COND_BLOCK.
func (c *compiler) codegenCondBlock(fn func() *pyerr.Exception) *pyerr.Exception {
	c.u.inConditionalBlock++
	ex := fn()
	c.u.inConditionalBlock--
	return ex
}

// codegenDeleteTarget is the Del case of codegen_visit_expr for target
// containers. Nested tuples and lists do not build a value; their elements are
// deleted recursively.
func (c *compiler) codegenDeleteTarget(t ast.ExprTy) *pyerr.Exception {
	switch x := t.(type) {
	case *ast.Name, *ast.Attribute, *ast.Subscript:
		return c.visitExpr(t, 0)
	case *ast.Tuple:
		for _, e := range x.Elts {
			if ex := c.codegenDeleteTarget(e); ex != nil {
				return ex
			}
		}
		return nil
	case *ast.List:
		for _, e := range x.Elts {
			if ex := c.codegenDeleteTarget(e); ex != nil {
				return ex
			}
		}
		return nil
	case *ast.Starred:
		return c.codegenDeleteTarget(x.Value)
	default:
		return c.error(LOC(t), "can't delete expression")
	}
}

// codegenStmtExpr is codegen_stmt_expr. orochi: the value's register
// stands for the stack entry that POP_TOP discards.
func (c *compiler) codegenStmtExpr(loc location, value ast.ExprTy) *pyerr.Exception {
	if c.isInteractiveTopLevel() {
		r := c.u.regs.alloc()
		if ex := c.visitExpr(value, r); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, r, r, INTRINSIC_PRINT)
		return nil
	}

	if _, ok := value.(*ast.Constant); ok {
		/* ignore constant statement */
		c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
		return nil
	}

	r := c.u.regs.alloc()
	if ex := c.visitExpr(value, r); ex != nil {
		return ex
	}
	c.stackOps(noLocation, 1) // POP_TOP
	return nil
}

// isInteractiveTopLevel is IS_INTERACTIVE_TOP_LEVEL: interactive input,
// outside any function or class it defines (c_nestlevel <= 1).
func (c *compiler) isInteractiveTopLevel() bool {
	return c.interactive && len(c.stack) == 0
}

// codegenStmt is codegen_visit_stmt. C's stack is as it was after a
// statement, and a statement frees its registers when the function has
// more than regAlloc.releaseOverflow lets it keep.
func (c *compiler) codegenStmt(st ast.StmtTy) *pyerr.Exception {
	mark := c.u.regs.mark()
	ex := c.codegenStmt1(st)
	c.u.regs.releaseOverflow(mark)
	return ex
}

func (c *compiler) codegenStmt1(st ast.StmtTy) *pyerr.Exception {
	loc := LOC(st)
	switch x := st.(type) {
	case *ast.Pass:
		c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	case *ast.Expr:
		return c.codegenStmtExpr(loc, x.Value)
	case *ast.Assign:
		if ok, ex := c.codegenTupleAssign(x); ok || ex != nil {
			return ex
		}
		v := c.u.regs.alloc()
		if ex := c.visitExpr(x.Value, v); ex != nil {
			return ex
		}
		for i, t := range x.Targets {
			if i < len(x.Targets)-1 {
				c.stackOps(loc, 1) // COPY 1
			}
			if ex := c.codegenStoreTarget(t, v); ex != nil {
				return ex
			}
		}
	case *ast.AnnAssign:
		return c.codegenAnnAssign(x)
	case *ast.AugAssign:
		return c.codegenAugAssign(x)
	case *ast.Delete:
		for _, t := range x.Targets {
			if ex := c.codegenDeleteTarget(t); ex != nil {
				return ex
			}
		}
	case *ast.If:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenIf(x) })
	case *ast.While:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenWhile(x) })
	case *ast.For:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenFor(x) })
	case *ast.AsyncFor:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenAsyncFor(x) })
	case *ast.Break:
		return c.codegenBreak(x)
	case *ast.Continue:
		return c.codegenContinue(x)
	case *ast.Return:
		return c.codegenReturn(x)
	case *ast.Raise:
		return c.codegenRaise(x)
	case *ast.Assert:
		return c.codegenAssert(x)
	case *ast.Import:
		return c.codegenImport(x)
	case *ast.ImportFrom:
		return c.codegenImportFrom(x)
	case *ast.Global, *ast.Nonlocal:
		// Binding declarations are symtable-only: codegen_visit_stmt
		// emits nothing for them, so they have no line of their own.
	case *ast.FunctionDef:
		return c.codegenFunctionDef(x, false)
	case *ast.AsyncFunctionDef:
		return c.codegenFunctionDef((*ast.FunctionDef)(nil), true, x)
	case *ast.ClassDef:
		return c.codegenClass(x)
	case *ast.Try:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenTry(x) })
	case *ast.TryStar:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenTryStar(x) })
	case *ast.With:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenWith(x) })
	case *ast.AsyncWith:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenAsyncWith(x) })
	case *ast.Match:
		return c.codegenCondBlock(func() *pyerr.Exception { return c.codegenMatch(x) })
	case *ast.TypeAlias:
		return c.codegenTypeAlias(x)
	}
	return nil
}

// codegenIf translates the If branch of codegen_visit_stmt.
func (c *compiler) codegenIf(x *ast.If) *pyerr.Exception {
	elseLbl, end := c.u.seq.newLabel(), c.u.seq.newLabel()
	if ex := c.codegenJumpIf(x.Test, elseLbl, false); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	if len(x.Orelse) != 0 {
		c.u.seq.emitJumpNoInterrupt(noLocation, end)
	}
	c.u.seq.useLabel(elseLbl)
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}

// tupleAssignTarget returns the targets of an exact unpacking of one to
// three items, the shape whose BUILD_TUPLE and UNPACK_SEQUENCE flowgraph.c
// turns into SWAPs or NOPs. A starred target makes the unpacking an
// UNPACK_EX, which the transformation does not cover.
func tupleAssignTarget(t ast.ExprTy) ([]ast.ExprTy, bool) {
	var elts []ast.ExprTy
	switch x := t.(type) {
	case *ast.Tuple:
		elts = x.Elts
	case *ast.List:
		elts = x.Elts
	default:
		return nil, false
	}
	if len(elts) < 1 || len(elts) > 3 {
		return nil, false
	}
	for _, e := range elts {
		if _, ok := e.(*ast.Starred); ok {
			return nil, false
		}
	}
	return elts, true
}

// codegenTupleAssign compiles the register form of flowgraph.c's
// BUILD_TUPLE n + UNPACK_SEQUENCE n transformation (n <= 3) for the one
// shape in which orochi makes that pair: an unpacking assignment whose
// right-hand side is a tuple display of the same length. The tuple object
// cannot be observed, so the elements can stay in the registers they were
// evaluated into. They are all evaluated before the first store, as the
// tuple display requires; the stores then run left to right through the
// ordinary target code, whose attribute and subscript side effects keep
// their order. Overlapping names (a, b = b, a) are therefore correct.
//
// The two NOPs stand where BUILD_TUPLE and UNPACK_SEQUENCE stood. On one
// line the NOP cleanup removes them; on a multi-line assignment it keeps
// whichever one is its line's only instruction, as flowgraph.c's NOPs do,
// so line tracing keeps the same events.
func (c *compiler) codegenTupleAssign(x *ast.Assign) (bool, *pyerr.Exception) {
	if len(x.Targets) != 1 {
		return false, nil
	}
	targets, ok := tupleAssignTarget(x.Targets[0])
	if !ok {
		return false, nil
	}
	tuple, ok := x.Value.(*ast.Tuple)
	if !ok || len(tuple.Elts) != len(targets) {
		return false, nil
	}
	if len(targets) > 3 && !slices.ContainsFunc(tuple.Elts, func(e ast.ExprTy) bool {
		_, ok := e.(*ast.Constant)
		return !ok
	}) {
		// optimize_basic_block leaves out the tuple for up to three
		// targets; for more, the constants are folded into one.
		return false, nil
	}
	for _, e := range tuple.Elts {
		if _, starred := e.(*ast.Starred); starred {
			return false, nil
		}
	}

	// When every target is a distinct fast local, no store can run Python
	// code. Constants can then be materialized at their stores (constant
	// evaluation is unobservable), and a name whose remaining right-hand
	// elements are all constants can load straight into its target: a failed
	// load writes nothing, and after a successful one no code can observe the
	// fast locals before the other stores have been made. This is the
	// register allocation form of CPython's SWAPs; the overlap cases still
	// stage their inputs in temporaries.
	fast := true
	assignLine := LOC(x.Targets[0]).Lineno
	for _, e := range tuple.Elts {
		if LOC(e).Lineno != assignLine || LOC(e).EndLineno != assignLine {
			fast = false
			break
		}
	}
	if LOC(x.Targets[0]).EndLineno != assignLine {
		fast = false
	}
	seenTargets := make(map[string]bool)
	for _, t := range targets {
		n, ok := t.(*ast.Name)
		if !ok {
			fast = false
			break
		}
		mangled := c.maybeMangle(string(n.Id))
		if seenTargets[mangled] || !c.inlineCompVar(mangled) && !c.fastLocal(mangled) {
			fast = false
			break
		}
		seenTargets[mangled] = true
	}
	// The registers of the targets are looked up after the elements that can
	// bind names (assignment expressions and inlined comprehensions):
	// co_varnames has the names in the order of their first use.
	var targetRegs []int32
	resolveTargets := func() {
		if targetRegs != nil {
			return
		}
		targetRegs = make([]int32, len(targets))
		for i, t := range targets {
			mangled := c.maybeMangle(string(t.(*ast.Name).Id))
			if c.inlineCompVar(mangled) {
				targetRegs[i] = c.hiddenFastReg(mangled)
			} else {
				targetRegs[i] = c.fastReg(mangled)
			}
		}
	}

	sourceRegs := make([]int32, len(targets))
	direct := make([]bool, len(targets))
	if fast {
		for i, e := range tuple.Elts {
			if k, ok := e.(*ast.Constant); ok {
				c.addConst(constFromPython(k.Value)) // in the order of C's LOAD_CONSTs
				continue
			}
			if n, ok := e.(*ast.Name); ok {
				c.nameScope(string(n.Id)) // its first use comes before those of the targets
				laterConstants := true
				for _, later := range tuple.Elts[i+1:] {
					if _, ok := later.(*ast.Constant); !ok {
						laterConstants = false
						break
					}
				}
				if laterConstants {
					resolveTargets()
					if ex := c.visitExpr(e, targetRegs[i]); ex != nil {
						return true, ex
					}
					direct[i] = true
					continue
				}
			}
			r := c.u.regs.alloc()
			if ex := c.visitExpr(e, r); ex != nil {
				return true, ex
			}
			sourceRegs[i] = r
		}
		resolveTargets()
	} else {
		base := c.u.regs.allocRun(len(targets))
		for i, e := range tuple.Elts {
			if ex := c.visitExpr(e, base+int32(i)); ex != nil {
				return true, ex
			}
			sourceRegs[i] = base + int32(i)
		}
	}

	// BUILD_TUPLE has the location of the tuple display (the opening
	// parenthesis of a parenthesized one), as starunpack_helper has it.
	c.u.seq.emit(LOC(x.Value), bytecode.OpNop, 0, 0, 0, 0)
	c.u.seq.emit(LOC(x.Targets[0]), bytecode.OpNop, 0, 0, 0, 0)
	for i, t := range targets {
		if fast {
			if _, ok := t.(*ast.Name); ok {
				loc := LOC(t)
				if _, isConst := tuple.Elts[i].(*ast.Constant); isConst {
					if ex := c.visitExpr(tuple.Elts[i], targetRegs[i]); ex != nil {
						return true, ex
					}
				} else if !direct[i] && targetRegs[i] != sourceRegs[i] {
					c.u.seq.emit(loc, bytecode.OpMove, 0, targetRegs[i], sourceRegs[i], 0)
				}
				continue
			}
		}
		if ex := c.codegenStoreTarget(t, sourceRegs[i]); ex != nil {
			return true, ex
		}
	}
	return true, nil
}

func (c *compiler) codegenStoreTarget(t ast.ExprTy, value int32) *pyerr.Exception {
	loc := LOC(t)
	switch x := t.(type) {
	case *ast.Name:
		c.storeName(loc, string(x.Id), value)
		return nil
	case *ast.Attribute:
		c.maybeAddStaticAttributeToClass(x)
		obj := c.u.regs.alloc()
		if ex := c.visitExpr(x.Value, obj); ex != nil {
			return ex
		}
		ni := c.addopName(string(x.Attr))
		c.u.seq.emit(updateStartLocationToMatchAttr(loc, x), bytecode.OpStoreAttr, 0, obj, ni, value)
		return nil
	case *ast.Subscript:
		if s, ok := twoElementSlice(x.Slice); ok {
			obj := c.u.regs.alloc()
			if ex := c.visitExpr(x.Value, obj); ex != nil {
				return ex
			}
			base, ex := c.codegenSliceTwoParts(s)
			if ex != nil {
				return ex
			}
			c.u.seq.emit(loc, bytecode.OpStoreSlice, 0, obj, base, value)
			return nil
		}
		obj, sl := c.u.regs.alloc(), c.u.regs.alloc()
		if ex := c.visitExpr(x.Value, obj); ex != nil {
			return ex
		}
		if ex := c.visitExpr(x.Slice, sl); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpStoreItem, 0, obj, sl, value)
		return nil
	case *ast.Tuple:
		return c.codegenUnpack(x.Elts, loc, value)
	case *ast.List:
		return c.codegenUnpack(x.Elts, loc, value)
	case *ast.Starred:
		return c.error(loc, "starred assignment target must be in a list or tuple")
	}
	return c.error(loc, "can't assign to %T", t)
}

func (c *compiler) codegenUnpack(elts []ast.ExprTy, loc location, value int32) *pyerr.Exception {
	star := -1
	for i, e := range elts {
		if _, ok := e.(*ast.Starred); ok {
			if star >= 0 {
				return c.error(loc, "multiple starred expressions in assignment")
			}
			star = i
		}
	}
	n := len(elts)
	if star < 0 {
		base := c.u.regs.allocRun(n)
		c.u.seq.emit(loc, bytecode.OpUnpackSequence, 0, base, value, int32(n))
		for i, e := range elts {
			if ex := c.codegenStoreTarget(e, base+int32(i)); ex != nil {
				return ex
			}
		}
		return nil
	}
	if star >= 1<<8 || n-star-1 >= math.MaxInt32>>8 {
		return c.error(loc, "too many expressions in star-unpacking assignment")
	}
	base := c.u.regs.allocRun(n)
	// OpUnpackEx's low byte is the number before the star and the high byte the
	// number after it.
	arg := int32(star + ((n - star - 1) << 8))
	c.u.seq.emit(loc, bytecode.OpUnpackEx, 0, base, value, arg)
	for i, e := range elts {
		if s, ok := e.(*ast.Starred); ok {
			e = s.Value
		}
		if ex := c.codegenStoreTarget(e, base+int32(i)); ex != nil {
			return ex
		}
	}
	return nil
}

func (c *compiler) codegenAugAssign(x *ast.AugAssign) *pyerr.Exception {
	loc := LOC(x)
	// Evaluate target object/subscript before the right-hand side, as CPython's
	// AUGSTORE form does.
	var loadTarget func(int32) *pyerr.Exception
	var storeTarget func(int32) *pyerr.Exception
	switch t := x.Target.(type) {
	case *ast.Name:
		loadTarget = func(r int32) *pyerr.Exception { c.loadName(LOC(t), string(t.Id), r); return nil }
		storeTarget = func(r int32) *pyerr.Exception { c.storeName(LOC(t), string(t.Id), r); return nil }
	case *ast.Attribute:
		obj := c.u.regs.alloc()
		if ex := c.visitExpr(t.Value, obj); ex != nil {
			return ex
		}
		ni := c.addopName(string(t.Attr))
		attrLoc := updateStartLocationToMatchAttr(LOC(t), t)
		loadTarget = func(r int32) *pyerr.Exception { c.u.seq.emit(attrLoc, bytecode.OpLoadAttr, 0, r, obj, ni); return nil }
		storeTarget = func(r int32) *pyerr.Exception { c.u.seq.emit(attrLoc, bytecode.OpStoreAttr, 0, obj, ni, r); return nil }
	case *ast.Subscript:
		if s, ok := twoElementSlice(t.Slice); ok {
			// codegen_augassign: the container, the start and the stop are
			// evaluated once; BINARY_SLICE reads them, STORE_SLICE reads
			// them again.
			obj := c.u.regs.alloc()
			if ex := c.visitExpr(t.Value, obj); ex != nil {
				return ex
			}
			base, ex := c.codegenSliceTwoParts(s)
			if ex != nil {
				return ex
			}
			loadTarget = func(r int32) *pyerr.Exception {
				c.u.seq.emit(LOC(t), bytecode.OpBinarySlice, 0, r, obj, base)
				return nil
			}
			storeTarget = func(r int32) *pyerr.Exception {
				c.u.seq.emit(LOC(t), bytecode.OpStoreSlice, 0, obj, base, r)
				return nil
			}
			break
		}
		obj, sl := c.u.regs.alloc(), c.u.regs.alloc()
		if ex := c.visitExpr(t.Value, obj); ex != nil {
			return ex
		}
		if ex := c.visitExpr(t.Slice, sl); ex != nil {
			return ex
		}
		loadTarget = func(r int32) *pyerr.Exception {
			c.u.seq.emit(LOC(t), bytecode.OpGetItem, operandsReadAgain, r, obj, sl)
			return nil
		}
		storeTarget = func(r int32) *pyerr.Exception {
			c.u.seq.emit(LOC(t), bytecode.OpStoreItem, 0, obj, sl, r)
			return nil
		}
	default:
		return c.error(LOC(x.Target), "illegal expression for augmented assignment")
	}
	old := c.u.regs.alloc()
	if ex := loadTarget(old); ex != nil {
		return ex
	}
	rhs := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, rhs); ex != nil {
		return ex
	}
	res := c.u.regs.alloc()
	c.u.seq.emit(loc, inplaceop(x.Op), 0, res, old, rhs)
	return storeTarget(res)
}

func (c *compiler) codegenWhile(x *ast.While) *pyerr.Exception {
	loop, end, orelse := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	if ex := c.pushFBlock(LOC(x), fblockWhileLoop, loop, end, nil); ex != nil {
		return ex
	}
	c.u.seq.useLabel(loop)
	if ex := c.codegenJumpIf(x.Test, orelse, false); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	// The else clause is outside the loop, so that break and continue there
	// belong to an enclosing loop: codegen_while pops the block before it.
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	c.u.seq.useLabel(orelse)
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenFor(x *ast.For) *pyerr.Exception {
	loc := LOC(x)
	loop, end, elseStart := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	if ex := c.pushFBlock(loc, fblockForLoop, loop, end, nil); ex != nil {
		return ex
	}
	iter := c.u.regs.alloc()
	c.currentFBlock().iterReg = iter
	if ex := c.visitExpr(x.Iter, iter); ex != nil {
		return ex
	}

	loc = LOC(x.Iter)
	c.u.seq.emit(loc, bytecode.OpGetIter, 0, iter, iter, 0)

	c.u.seq.useLabel(loop)
	val := c.u.regs.alloc()
	// Exhaustion enters the else clause; break jumps directly to end.
	c.u.seq.emitJump(loc, bytecode.OpForIter, elseStart, val, iter)

	/* Add NOP to ensure correct line tracing of multiline for statements.
	 * It will be removed later if redundant.
	 */
	c.emitNop(LOC(x.Target))

	if ex := c.codegenStoreTarget(x.Target, val); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	c.u.seq.useLabel(elseStart)
	c.stackOps(noLocation, 2) // END_FOR, POP_ITER
	// The else clause is outside the loop, so that break and continue there
	// belong to an enclosing loop: codegen_for pops the block before it.
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenBreak(x *ast.Break) *pyerr.Exception {
	loc := LOC(x)
	origin := loc
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	end := c.u.seq.newLabel()
	var loop *fblockinfo
	if ex := c.codegenUnwindFblockStack(&loc, false, &loop, end); ex != nil {
		return ex
	}
	if loop == nil {
		return c.error(origin, "'break' outside loop")
	}
	if ex := c.codegenUnwindFblock(&loc, *loop, false, end); ex != nil {
		return ex
	}
	c.u.seq.emitJump(loc, bytecode.OpJump, loop.exit, 0, 0)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenContinue(x *ast.Continue) *pyerr.Exception {
	loc := LOC(x)
	origin := loc
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	end := c.u.seq.newLabel()
	var loop *fblockinfo
	if ex := c.codegenUnwindFblockStack(&loc, false, &loop, end); ex != nil {
		return ex
	}
	if loop == nil {
		return c.error(origin, "'continue' not properly in loop")
	}
	c.u.seq.emitJump(loc, bytecode.OpJump, loop.block, 0, 0)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenReturn(x *ast.Return) *pyerr.Exception {
	if c.u.scopeType == COMPILE_SCOPE_MODULE || c.u.scopeType == COMPILE_SCOPE_CLASS {
		return c.error(LOC(x), "'return' outside function")
	}
	if x.Value != nil && c.u.ste.SteGenerator && c.u.ste.SteCoroutine {
		return c.error(LOC(x), "'return' with value in async generator")
	}
	loc := LOC(x)
	r := c.u.regs.alloc()
	constant, isConstant := x.Value.(*ast.Constant)
	preserveTos := x.Value != nil && !isConstant
	if preserveTos {
		if ex := c.visitExpr(x.Value, r); ex != nil {
			return ex
		}
	} else if x.Value != nil {
		/* Emit instruction with line number for return value */
		loc = LOC(x.Value)
		c.emitNop(loc)
	}
	if x.Value == nil || LOC(x.Value).Lineno != LOC(x).Lineno {
		loc = LOC(x)
		c.emitNop(loc)
	}
	end := c.u.seq.newLabel()
	if ex := c.codegenUnwindFblockStack(&loc, preserveTos, nil, end); ex != nil {
		return ex
	}
	if x.Value == nil {
		c.emitLoadNone(loc, r)
	} else if !preserveTos {
		c.emitLoadConst(loc, r, constant.Value)
	}
	c.u.seq.emit(loc, bytecode.OpReturn, 0, r, 0, 0)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenRaise(x *ast.Raise) *pyerr.Exception {
	loc := LOC(x)
	var exc, cause int32 = -1, -1
	if x.Exc != nil {
		exc = c.u.regs.alloc()
		if ex := c.visitExpr(x.Exc, exc); ex != nil {
			return ex
		}
	}
	if x.Cause != nil {
		cause = c.u.regs.alloc()
		if ex := c.visitExpr(x.Cause, cause); ex != nil {
			return ex
		}
	}
	c.u.seq.emit(loc, bytecode.OpRaise, 0, exc, cause, 0)
	return nil
}

func (c *compiler) codegenAssert(x *ast.Assert) *pyerr.Exception {
	/* Always emit a warning if the test is a non-zero length tuple */
	nonEmptyTuple := false
	switch t := x.Test.(type) {
	case *ast.Tuple:
		nonEmptyTuple = len(t.Elts) > 0
	case *ast.Constant:
		if tc, ok := t.Value.(ast.ConstTuple); ok {
			nonEmptyTuple = len(tc) > 0
		}
	}
	if nonEmptyTuple {
		if ex := c.warnAt(LOC(x), "assertion is always true, perhaps remove parentheses?"); ex != nil {
			return ex
		}
	}
	if c.optimize != 0 {
		return nil
	}
	end := c.u.seq.newLabel()
	if ex := c.codegenJumpIf(x.Test, end, true); ex != nil {
		return ex
	}
	loc := LOC(x)
	exc := c.u.regs.allocRun(3)
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, exc, 0, 0)
	if x.Msg != nil {
		c.u.seq.emit(loc, bytecode.OpLoadNull, 0, exc+1, 0, 0)
		if ex := c.visitExpr(x.Msg, exc+2); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpCall, 0, exc, exc, 1)
	}
	c.u.seq.emit(LOC(x.Test), bytecode.OpRaise, 0, exc, -1, 0)
	c.u.seq.useLabel(end)
	return nil
}
