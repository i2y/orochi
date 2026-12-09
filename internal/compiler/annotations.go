// Translated from CPython 3.14.6 Python/codegen.c: the PEP 649/749 shape of
// deferred annotations. orochi: this is currently the common straight-line
// form. Annotations nested under control flow and the full conditional-index
// state machine are incomplete.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func collectDirectAnnotations(body []ast.StmtTy) []ast.StmtTy {
	var out []ast.StmtTy
	for _, st := range body {
		if _, ok := st.(*ast.AnnAssign); ok {
			out = append(out, st)
		}
	}
	return out
}

func annotationIndex(u *compilerUnit, x *ast.AnnAssign) int {
	for i, st := range u.deferredAnnotations {
		if st == x {
			return i
		}
	}
	return -1
}

// codegenAnnotateFunction builds the scope's __annotate__ function. Its key is
// the annotation-scope key used by symtable.c, parent ste id + 1.
func (c *compiler) codegenAnnotateFunction(parent *compilerUnit, first location) (*bytecode.Code, *pyerr.Exception) {
	key := uint64(parent.ste.SteId) + 1
	if !c.enterScope("__annotate__", COMPILE_SCOPE_FUNCTION, key, first.Lineno, "", 0, 1, 0) {
		return nil, c.err
	}
	anns := append([]ast.StmtTy(nil), parent.deferredAnnotations...)
	loc := first
	// if format > 2: raise NotImplementedError
	format := int32(0) // the sole positional parameter
	two := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, two, 2, 0)
	cmp := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGt, 0, cmp, format, two)
	cont := c.u.seq.newLabel()
	c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, cont, cmp, 0)
	err := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, err, 1, 0)
	c.u.seq.emit(loc, bytecode.OpRaise, 0, err, -1, 0)
	c.u.seq.useLabel(cont)
	result := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, result, result, 0)
	for i, st0 := range anns {
		st := st0.(*ast.AnnAssign)
		name, ok := st.Target.(*ast.Name)
		if !ok {
			continue
		}
		sloc := LOC(st)
		ir := c.u.regs.alloc()
		c.u.seq.emit(sloc, bytecode.OpLoadInt, 0, ir, int32(i), 0)
		cond := c.u.regs.alloc()
		c.loadName(sloc, "__conditional_annotations__", cond)
		in := c.u.regs.alloc()
		c.u.seq.emit(sloc, bytecode.OpIn, 0, in, ir, cond)
		next := c.u.seq.newLabel()
		c.u.seq.emitJump(sloc, bytecode.OpJumpIfFalse, next, in, 0)
		av := c.u.regs.alloc()
		if ex := c.visitExpr(st.Annotation, av); ex != nil {
			c.exitScope()
			return nil, ex
		}
		kr := c.u.regs.alloc()
		ki := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(name.Id)})
		c.u.seq.emit(sloc, bytecode.OpLoadConst, 0, kr, int32(ki), 0)
		c.u.seq.emit(sloc, bytecode.OpStoreItem, 0, result, kr, av)
		c.u.seq.useLabel(next)
	}
	c.u.seq.emit(noLocation, bytecode.OpReturn, 0, result, 0, 0)
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	return co, ex
}

func (c *compiler) codegenEnsureAnnotate(x *ast.AnnAssign) *pyerr.Exception {
	u := c.u
	if len(u.deferredAnnotations) == 0 || annotationIndex(u, x) < 0 {
		return nil
	}
	// Use a presence bit in conditionalAnnotationIndices: -1 means already emitted.
	if len(u.conditionalAnnotationIndices) == 0 {
		u.conditionalAnnotationIndices = []int{0}
	} else if u.conditionalAnnotationIndices[0] < 0 {
		return nil
	}
	loc := LOC(x)
	co, ex := c.codegenAnnotateFunction(u, loc)
	if ex != nil {
		return ex
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	fn := c.u.regs.alloc()
	// Closure for function/class scopes whose conditional set is a cell.
	flags := 0
	var closure int32 = -1
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags = MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(co, closure); ex != nil {
			return ex
		}
		run := c.u.regs.allocRun(1)
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, run, closure, 0)
		c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), fn, int32(ci), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, fn, int32(ci), -1)
	}
	c.storeName(loc, "__annotate__", fn)
	set := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpBuildSet, 0, set, set, 0)
	c.storeName(loc, "__conditional_annotations__", set)
	u.conditionalAnnotationIndices[0] = -1
	return nil
}

func (c *compiler) codegenRecordAnnotation(x *ast.AnnAssign) *pyerr.Exception {
	u := c.u
	idx := annotationIndex(u, x)
	if idx < 0 {
		return nil
	}
	if ex := c.codegenEnsureAnnotate(x); ex != nil {
		return ex
	}
	loc := LOC(x)
	set := c.u.regs.alloc()
	c.loadName(loc, "__conditional_annotations__", set)
	ir := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, ir, int32(idx), 0)
	c.u.seq.emit(loc, bytecode.OpSetAdd, 0, set, ir, 0)
	return nil
}
