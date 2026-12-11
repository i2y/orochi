// Translated from CPython 3.14.6 Python/codegen.c: PEP 634 structural
// pattern matching (codegen_pattern_* and codegen_match).
//
// orochi: C's pattern code works on the value stack; here the subject of
// each pattern is a register, which the codegen_pattern_* functions take
// as an argument (C's TOS). Nothing is popped from registers, but on_top
// counts the items C keeps on the stack as C counts them, because it
// chooses the fail_pop block that a failure jumps to. A captured value
// stays in its register: pc.storeRegs holds the register of each name of
// pc.stores. C's COPY, SWAP and POP_TOP move nothing here: each is a NOP
// at its location, which removeRedundantNops keeps only where its line
// would otherwise be missing, so the line table is C's.

package compiler

import (
	"math"
	"math/big"
	"slices"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

// patternContext is codegen.c's pattern_context.
type patternContext struct {
	// A list of strings corresponding to name captures. It is used to track:
	// - Repeated name assignments in the same pattern.
	// - Different name assignments in alternatives.
	// - The order of name assignments in alternatives.
	stores []string
	// orochi: the registers of the values of stores, which C keeps on the
	// stack.
	storeRegs []int32
	// If 0, any name captures against our subject will raise.
	allowIrrefutable bool
	// An array of blocks to jump to on failure. Jumping to fail_pop[i] will pop
	// i items off of the stack. The end result looks like this (with each block
	// falling through to the next):
	// fail_pop[4]: POP_TOP
	// fail_pop[3]: POP_TOP
	// fail_pop[2]: POP_TOP
	// fail_pop[1]: POP_TOP
	// fail_pop[0]: NOP
	// orochi: its length is C's fail_pop_size.
	failPop []label
	// The number of items on top of the stack that need to *stay* on top of the
	// stack. Variable captures go beneath these. All of them will be popped on
	// failure.
	onTop int
}

// wildcardCheck is WILDCARD_CHECK.
func wildcardCheck(n ast.PatternTy) bool {
	as, ok := n.(*ast.MatchAs)
	return ok && as.Name == ""
}

// wildcardStarCheck is WILDCARD_STAR_CHECK.
func wildcardStarCheck(n ast.PatternTy) bool {
	star, ok := n.(*ast.MatchStar)
	return ok && star.Name == ""
}

// matchValueExpr is MATCH_VALUE_EXPR: limit permitted subexpressions, even
// if the parser & AST validator let them through.
func matchValueExpr(n ast.ExprTy) bool {
	switch n.(type) {
	case *ast.Constant, *ast.Attribute:
		return true
	}
	return false
}

// emitLoadSsize is ADDOP_LOAD_CONST_NEW(c, loc, PyLong_FromSsize_t(n)).
func (c *compiler) emitLoadSsize(loc location, dst int32, n int) {
	c.emitLoadConst(loc, dst, big.NewInt(int64(n)))
}

// emitStackOp stands for C's COPY, SWAP and POP_TOP in pattern code: a NOP
// at loc (see the comment at the top of the file).
func (c *compiler) emitStackOp(loc location) {
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
}

// reprName is %R of an identifier: its repr.
func reprName(n string) string {
	s, _ := PyObject_Repr(ast.Str(n))
	return s
}

// ensureFailPop is ensure_fail_pop: allocate or resize pc->fail_pop to
// allow for n items to be popped on failure.
func (c *compiler) ensureFailPop(pc *patternContext, n int) {
	size := n + 1
	for len(pc.failPop) < size {
		pc.failPop = append(pc.failPop, c.u.seq.newLabel())
	}
}

// jumpToFailPop is jump_to_fail_pop: use op to jump to the correct
// fail_pop block. reg is the register that a conditional op tests.
func (c *compiler) jumpToFailPop(loc location, pc *patternContext, op bytecode.Op, reg int32) {
	// Pop any items on the top of the stack, plus any objects we were going to
	// capture on success:
	pops := pc.onTop + len(pc.stores)
	c.ensureFailPop(pc, pops)
	c.u.seq.emitJump(loc, op, pc.failPop[pops], reg, 0)
}

// emitAndResetFailPop is emit_and_reset_fail_pop: build all of the
// fail_pop blocks and reset fail_pop.
func (c *compiler) emitAndResetFailPop(loc location, pc *patternContext) {
	if len(pc.failPop) == 0 {
		return
	}
	for size := len(pc.failPop) - 1; size > 0; size-- {
		c.u.seq.useLabel(pc.failPop[size])
		c.emitStackOp(loc) // POP_TOP
	}
	c.u.seq.useLabel(pc.failPop[0])
	pc.failPop = nil
}

// codegenErrorDuplicateStore is codegen_error_duplicate_store.
func (c *compiler) codegenErrorDuplicateStore(loc location, n string) *pyerr.Exception {
	return c.error(loc, "multiple assignments to name %s in pattern", reprName(n))
}

// codegenPatternHelperRotate is codegen_pattern_helper_rotate: duplicate
// the effect of 3.10's ROT_* instructions using SWAPs.
func (c *compiler) codegenPatternHelperRotate(loc location, count int) {
	for 1 < count {
		c.emitStackOp(loc) // SWAP count
		count--
	}
}

// codegenPatternHelperStoreName is codegen_pattern_helper_store_name. v is
// the register of the value to capture (C's TOS).
func (c *compiler) codegenPatternHelperStoreName(loc location, n string, v int32, pc *patternContext) *pyerr.Exception {
	if n == "" {
		c.emitStackOp(loc) // POP_TOP
		return nil
	}
	// Can't assign to the same name twice:
	if slices.Contains(pc.stores, n) {
		return c.codegenErrorDuplicateStore(loc, n)
	}
	// Rotate this object underneath any items we need to preserve:
	rotations := pc.onTop + len(pc.stores) + 1
	c.codegenPatternHelperRotate(loc, rotations)
	pc.stores = append(pc.stores, n)
	pc.storeRegs = append(pc.storeRegs, v)
	return nil
}

// codegenPatternUnpackHelper is codegen_pattern_unpack_helper. It returns
// the first register of the run that receives the items of subject.
func (c *compiler) codegenPatternUnpackHelper(loc location, elts []ast.PatternTy, subject int32) (int32, *pyerr.Exception) {
	n := len(elts)
	run := c.u.regs.allocRun(max(n, 1))
	seenStar := false
	for i, elt := range elts {
		_, isStar := elt.(*ast.MatchStar)
		if isStar && !seenStar {
			if i >= 1<<8 || n-i-1 >= math.MaxInt32>>8 {
				return 0, c.error(loc, "too many expressions in star-unpacking sequence pattern")
			}
			c.u.seq.emit(loc, bytecode.OpUnpackEx, 0, run, subject, int32(i+((n-i-1)<<8)))
			seenStar = true
		} else if isStar {
			return 0, c.error(loc, "multiple starred expressions in sequence pattern")
		}
	}
	if !seenStar {
		c.u.seq.emit(loc, bytecode.OpUnpackSequence, 0, run, subject, int32(n))
	}
	return run, nil
}

// patternHelperSequenceUnpack is pattern_helper_sequence_unpack.
func (c *compiler) patternHelperSequenceUnpack(loc location, patterns []ast.PatternTy, star int, subject int32, pc *patternContext) *pyerr.Exception {
	run, ex := c.codegenPatternUnpackHelper(loc, patterns, subject)
	if ex != nil {
		return ex
	}
	size := len(patterns)
	// We've now got a bunch of new subjects on the stack. They need to remain
	// there after each subpattern match:
	pc.onTop += size
	for i, pattern := range patterns {
		// One less item to keep track of each time we loop through:
		pc.onTop--
		if ex := c.codegenPatternSubpattern(pattern, run+int32(i), pc); ex != nil {
			return ex
		}
	}
	return nil
}

// patternHelperSequenceSubscr is pattern_helper_sequence_subscr: like
// pattern_helper_sequence_unpack, but uses BINARY_OP/NB_SUBSCR instead of
// UNPACK_SEQUENCE / UNPACK_EX. This is more efficient for patterns with a
// starred wildcard like [first, *_] / [first, *_, last] / [*_, last] / etc.
func (c *compiler) patternHelperSequenceSubscr(loc location, patterns []ast.PatternTy, star int, subject int32, pc *patternContext) *pyerr.Exception {
	// We need to keep the subject around for extracting elements:
	pc.onTop++
	size := len(patterns)
	for i, pattern := range patterns {
		if wildcardCheck(pattern) {
			continue
		}
		if i == star {
			// assert(WILDCARD_STAR_CHECK(pattern));
			continue
		}
		c.emitStackOp(loc) // COPY 1
		index := c.u.regs.alloc()
		if i < star {
			c.emitLoadSsize(loc, index, i)
		} else {
			// The subject may not support negative indexing! Compute a
			// nonnegative index:
			length := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpGetLen, 0, length, subject, 0)
			k := c.u.regs.alloc()
			c.emitLoadSsize(loc, k, size-i)
			c.u.seq.emit(loc, bytecode.OpSubtract, 0, index, length, k)
		}
		item := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpGetItem, 0, item, subject, index)
		if ex := c.codegenPatternSubpattern(pattern, item, pc); ex != nil {
			return ex
		}
	}
	// Pop the subject, we're done with it:
	pc.onTop--
	c.emitStackOp(loc) // POP_TOP
	return nil
}

// codegenPatternSubpattern is codegen_pattern_subpattern: like
// codegen_pattern, but turn off checks for irrefutability.
func (c *compiler) codegenPatternSubpattern(p ast.PatternTy, subject int32, pc *patternContext) *pyerr.Exception {
	allowIrrefutable := pc.allowIrrefutable
	pc.allowIrrefutable = true
	if ex := c.codegenPattern(p, subject, pc); ex != nil {
		return ex
	}
	pc.allowIrrefutable = allowIrrefutable
	return nil
}

// codegenPatternAs is codegen_pattern_as.
func (c *compiler) codegenPatternAs(p *ast.MatchAs, subject int32, pc *patternContext) *pyerr.Exception {
	if p.Pattern == nil {
		// An irrefutable match:
		if !pc.allowIrrefutable {
			if p.Name != "" {
				return c.error(LOC(p), "name capture %s makes remaining patterns unreachable", reprName(string(p.Name)))
			}
			return c.error(LOC(p), "wildcard makes remaining patterns unreachable")
		}
		return c.codegenPatternHelperStoreName(LOC(p), string(p.Name), subject, pc)
	}
	// Need to make a copy for (possibly) storing later:
	pc.onTop++
	c.emitStackOp(LOC(p)) // COPY 1
	if ex := c.codegenPattern(p.Pattern, subject, pc); ex != nil {
		return ex
	}
	// Success! Store it:
	pc.onTop--
	return c.codegenPatternHelperStoreName(LOC(p), string(p.Name), subject, pc)
}

// codegenPatternStar is codegen_pattern_star.
func (c *compiler) codegenPatternStar(p *ast.MatchStar, subject int32, pc *patternContext) *pyerr.Exception {
	return c.codegenPatternHelperStoreName(LOC(p), string(p.Name), subject, pc)
}

// validateKwdAttrs is validate_kwd_attrs.
func (c *compiler) validateKwdAttrs(attrs []ast.Identifier, patterns []ast.PatternTy) *pyerr.Exception {
	// Any errors will point to the pattern rather than the arg name as the
	// parser is only supplying identifiers rather than Name or keyword nodes
	nattrs := len(attrs)
	for i := 0; i < nattrs; i++ {
		attr := attrs[i]
		for j := i + 1; j < nattrs; j++ {
			other := attrs[j]
			if attr == other {
				loc := LOC(patterns[j])
				return c.error(loc, "attribute name repeated in class pattern: %s", string(attr))
			}
		}
	}
	return nil
}

// codegenPatternClass is codegen_pattern_class.
func (c *compiler) codegenPatternClass(p *ast.MatchClass, subject int32, pc *patternContext) *pyerr.Exception {
	patterns := p.Patterns
	kwdAttrs := p.KwdAttrs
	kwdPatterns := p.KwdPatterns
	nargs := len(patterns)
	nattrs := len(kwdAttrs)
	nkwdPatterns := len(kwdPatterns)
	if nattrs != nkwdPatterns {
		// AST validator shouldn't let this happen, but if it does,
		// just fail, don't crash out of the interpreter
		return c.error(LOC(p), "kwd_attrs (%d) / kwd_patterns (%d) length mismatch in class pattern", nattrs, nkwdPatterns)
	}
	if math.MaxInt32 < nargs || math.MaxInt32 < nargs+nattrs-1 {
		// orochi: C formats the class expression with %R, which is no
		// object there; the expression's text stands for it.
		cls, ex := _PyAST_ExprAsUnicode(p.Cls)
		if ex != nil {
			return ex
		}
		return c.error(LOC(p), "too many sub-patterns in class pattern %s", cls)
	}
	if nattrs != 0 {
		if ex := c.validateKwdAttrs(kwdAttrs, kwdPatterns); ex != nil {
			return ex
		}
	}
	// MATCH_CLASS reads the subject, the class and the names from a run.
	run := c.u.regs.allocRun(3)
	if ex := c.visitExpr(p.Cls, run+1); ex != nil {
		return ex
	}
	names := make([]string, nattrs)
	for i, name := range kwdAttrs {
		names[i] = string(name)
	}
	idx := c.addConst(tupleConstStrings(names))
	c.u.seq.emit(LOC(p), bytecode.OpLoadConst, 0, run+2, int32(idx), 0)
	c.u.seq.emit(LOC(p), bytecode.OpMove, 0, run, subject, 0)
	attrs := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpMatchClass, 0, attrs, run, int32(nargs))
	c.emitStackOp(LOC(p)) // COPY 1
	// orochi: C's LOAD_CONST None, IS_OP 1 and POP_JUMP_IF_FALSE, which
	// optimize_basic_block (flowgraph.c) turns into NOPs and a
	// POP_JUMP_IF_NONE, are that POP_JUMP_IF_NONE.
	// TOS is now a tuple of (nargs + nattrs) attributes (or None):
	pc.onTop++
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfNone, attrs)
	n := nargs + nattrs
	items := c.u.regs.allocRun(max(n, 1))
	c.u.seq.emit(LOC(p), bytecode.OpUnpackSequence, 0, items, attrs, int32(n))
	pc.onTop += n - 1
	for i := 0; i < n; i++ {
		pc.onTop--
		var pattern ast.PatternTy
		if i < nargs {
			// Positional:
			pattern = patterns[i]
		} else {
			// Keyword:
			pattern = kwdPatterns[i-nargs]
		}
		if wildcardCheck(pattern) {
			c.emitStackOp(LOC(p)) // POP_TOP
			continue
		}
		if ex := c.codegenPatternSubpattern(pattern, items+int32(i), pc); ex != nil {
			return ex
		}
	}
	// Success! Pop the tuple of attributes:
	return nil
}

// codegenPatternMappingKey is codegen_pattern_mapping_key: it checks the
// key i of p and, unless fold is set, evaluates it into dst. seen holds
// the constant keys checked before it (C's set).
//
// orochi: fold is set when every key is a constant, whose LOAD_CONSTs and
// BUILD_TUPLE flowgraph.c's fold_tuple_of_constants makes one LOAD_CONST of
// the tuple of keys (see codegenPatternMapping).
func (c *compiler) codegenPatternMappingKey(seen *[]ast.ConstantValue, p *ast.MatchMapping, i int, dst int32, fold bool) *pyerr.Exception {
	keys := p.Keys
	patterns := p.Patterns
	key := keys[i]
	if key == nil {
		loc := LOC(patterns[i])
		return c.error(loc, "can't use NULL keys in MatchMapping (set 'rest' parameter instead)")
	}

	if k, ok := key.(*ast.Constant); ok {
		if constantSetContains(*seen, k.Value) {
			r, ex := PyObject_Repr(k.Value)
			if ex != nil {
				return ex
			}
			return c.error(LOC(p), "mapping pattern checks duplicate key (%s)", r)
		}
		*seen = append(*seen, k.Value)
	} else if _, ok := key.(*ast.Attribute); !ok {
		return c.error(LOC(p), "mapping pattern keys may only match literals and attribute lookups")
	}
	if fold {
		return nil
	}
	return c.visitExpr(key, dst)
}

// codegenPatternMapping is codegen_pattern_mapping.
func (c *compiler) codegenPatternMapping(p *ast.MatchMapping, subject int32, pc *patternContext) *pyerr.Exception {
	keys := p.Keys
	patterns := p.Patterns
	size := len(keys)
	npatterns := len(patterns)
	if size != npatterns {
		// AST validator shouldn't let this happen, but if it does,
		// just fail, don't crash out of the interpreter
		return c.error(LOC(p), "keys (%d) / patterns (%d) length mismatch in mapping pattern", size, npatterns)
	}
	// We have a double-star target if "rest" is set
	starTarget := string(p.Rest)
	// We need to keep the subject on top during the mapping and length checks:
	pc.onTop++
	isMapping := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpMatchMapping, 0, isMapping, subject, 0)
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, isMapping)
	if size == 0 && starTarget == "" {
		// If the pattern is just "{}", we're done! Pop the subject:
		pc.onTop--
		c.emitStackOp(LOC(p)) // POP_TOP
		return nil
	}
	if size != 0 {
		// If the pattern has any keys in it, perform a length check:
		length := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpGetLen, 0, length, subject, 0)
		k := c.u.regs.alloc()
		c.emitLoadSsize(LOC(p), k, size)
		ge := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpGe, 0, ge, length, k)
		c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, ge)
	}
	if math.MaxInt32 < size-1 {
		return c.error(LOC(p), "too many sub-patterns in mapping pattern")
	}
	// Collect all of the keys into a tuple for MATCH_KEYS and
	// **rest. They can either be dotted names or literals:

	// Maintaining a set of Constant_kind kind keys allows us to raise a
	// SyntaxError in the case of duplicates.
	fold := size <= _PY_STACK_USE_GUIDELINE
	for _, key := range keys {
		if _, ok := key.(*ast.Constant); !ok {
			fold = false
		}
	}
	var seen []ast.ConstantValue
	run := c.u.regs.allocRun(max(size, 1))
	for i := 0; i < size; i++ {
		if ex := c.codegenPatternMappingKey(&seen, p, i, run+int32(i), fold); ex != nil {
			return ex
		}
	}

	// all keys have been checked; there are no duplicates

	keysTuple := c.u.regs.alloc()
	if fold {
		items := make([]bytecode.Const, size)
		for i, key := range keys {
			items[i] = constFromPython(key.(*ast.Constant).Value)
		}
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstTuple, Items: items})
		c.u.seq.emit(LOC(p), bytecode.OpLoadConst, 0, keysTuple, int32(idx), 0)
	} else {
		c.u.seq.emit(LOC(p), bytecode.OpBuildTuple, 0, keysTuple, run, int32(size))
	}
	values := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpMatchKeys, 0, values, subject, keysTuple)
	// There's now a tuple of keys and a tuple of values on top of the subject:
	pc.onTop += 2
	c.emitStackOp(LOC(p)) // COPY 1
	// orochi: POP_JUMP_IF_NONE for C's LOAD_CONST None, IS_OP 1 and
	// POP_JUMP_IF_FALSE, as in codegenPatternClass.
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfNone, values)
	// So far so good. Use that tuple of values on the stack to match
	// sub-patterns against:
	items := c.u.regs.allocRun(max(size, 1))
	c.u.seq.emit(LOC(p), bytecode.OpUnpackSequence, 0, items, values, int32(size))
	pc.onTop += size - 1
	for i := 0; i < size; i++ {
		pc.onTop--
		pattern := patterns[i]
		if ex := c.codegenPatternSubpattern(pattern, items+int32(i), pc); ex != nil {
			return ex
		}
	}
	// If we get this far, it's a match! Whatever happens next should consume
	// the tuple of keys and the subject:
	pc.onTop -= 2
	if starTarget != "" {
		// If we have a starred name, bind a dict of remaining items to it (this may
		// seem a bit inefficient, but keys is rarely big enough to actually impact
		// runtime):
		// rest = dict(TOS1)
		// for key in TOS:
		//     del rest[key]
		rest := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpBuildMap, 0, rest, rest, 0)      // [subject, keys, empty]
		c.emitStackOp(LOC(p))                                            // SWAP 3: [empty, keys, subject]
		c.u.seq.emit(LOC(p), bytecode.OpDictUpdate, 0, rest, subject, 0) // [copy, keys]
		keyItems := c.u.regs.allocRun(max(size, 1))
		c.u.seq.emit(LOC(p), bytecode.OpUnpackSequence, 0, keyItems, keysTuple, int32(size)) // [copy, keys...]
		for i := 0; i < size; i++ {
			c.emitStackOp(LOC(p))                                                      // COPY 1 + size: [copy, keys..., copy]
			c.emitStackOp(LOC(p))                                                      // SWAP 2: [copy, keys..., copy, key]
			c.u.seq.emit(LOC(p), bytecode.OpDeleteItem, 0, rest, keyItems+int32(i), 0) // [copy, keys...]
		}
		if ex := c.codegenPatternHelperStoreName(LOC(p), starTarget, rest, pc); ex != nil {
			return ex
		}
	} else {
		c.emitStackOp(LOC(p)) // POP_TOP: Tuple of keys.
		c.emitStackOp(LOC(p)) // POP_TOP: Subject.
	}
	return nil
}

// codegenPatternOr is codegen_pattern_or.
//
// orochi: each alternative leaves its captures in registers of its own;
// on success it moves them, in the order of control, to the registers of
// the captures of the whole or-pattern, which C leaves at the same depths
// of the stack by its rotations.
func (c *compiler) codegenPatternOr(p *ast.MatchOr, subject int32, pc *patternContext) *pyerr.Exception {
	end := c.u.seq.newLabel()
	size := len(p.Patterns)
	// assert(size > 1);
	// We're going to be messing with pc. Keep the original info handy:
	oldPC := *pc
	// control is the list of names bound by the first alternative. It is used
	// for checking different name bindings in alternatives, and for correcting
	// the order in which extracted elements are placed on the stack.
	var control []string
	var controlRegs []int32
	for i, alt := range p.Patterns {
		pc.stores = nil
		pc.storeRegs = nil
		// An irrefutable sub-pattern must be last, if it is allowed at all:
		pc.allowIrrefutable = i == size-1 && oldPC.allowIrrefutable
		pc.failPop = nil
		pc.onTop = 0
		c.emitStackOp(LOC(alt)) // COPY 1
		if ex := c.codegenPattern(alt, subject, pc); ex != nil {
			return ex
		}
		// Success!
		nstores := len(pc.stores)
		if i == 0 {
			// This is the first alternative, so save its stores as a "control"
			// for the others (they can't bind a different set of names, and
			// might need to be reordered):
			control = slices.Clone(pc.stores)
			controlRegs = make([]int32, nstores)
			for j := range controlRegs {
				controlRegs[j] = c.u.regs.alloc()
			}
		} else if nstores != len(control) {
			return c.error(LOC(p), "alternative patterns bind different names")
		} else if nstores != 0 {
			// There were captures. Check to see if we differ from control:
			for icontrol := nstores - 1; icontrol >= 0; icontrol-- {
				name := control[icontrol]
				istores := slices.Index(pc.stores, name)
				if istores < 0 {
					return c.error(LOC(p), "alternative patterns bind different names")
				}
				if icontrol != istores {
					// Reorder the names on the stack to match the order of the
					// names in control. There's probably a better way of doing
					// this; the current solution is potentially very
					// inefficient when each alternative subpattern binds lots
					// of names in different orders. It's fine for reasonable
					// cases, though, and the peephole optimizer will ensure
					// that the final code is as efficient as possible.
					// assert(istores < icontrol);
					rotations := istores + 1
					// Perform the same rotation on pc->stores:
					// rotated = pc_stores[:rotations]
					// del pc_stores[:rotations]
					// pc_stores[icontrol-istores:icontrol-istores] = rotated
					rotated := slices.Clone(pc.stores[:rotations])
					rotatedRegs := slices.Clone(pc.storeRegs[:rotations])
					pc.stores = slices.Insert(pc.stores[rotations:], icontrol-istores, rotated...)
					pc.storeRegs = slices.Insert(pc.storeRegs[rotations:], icontrol-istores, rotatedRegs...)
					// Do the same thing to the stack, using several
					// rotations:
					for ; rotations > 0; rotations-- {
						c.codegenPatternHelperRotate(LOC(alt), icontrol+1)
					}
				}
			}
		}
		// assert(control);
		for j, r := range pc.storeRegs {
			c.u.seq.emit(LOC(alt), bytecode.OpMove, 0, controlRegs[j], r, 0)
		}
		c.u.seq.emitJump(LOC(alt), bytecode.OpJump, end, 0, 0)
		c.emitAndResetFailPop(LOC(alt), pc)
	}
	*pc = oldPC
	// No match. Pop the remaining copy of the subject and fail:
	c.emitStackOp(LOC(p)) // POP_TOP
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJump, 0)

	c.u.seq.useLabel(end)
	nstores := len(control)
	// There's a bunch of stuff on the stack between where the new stores
	// are and where they need to be:
	// - The other stores.
	// - A copy of the subject.
	// - Anything else that may be on top of the stack.
	// - Any previous stores we've already stashed away on the stack.
	nrots := nstores + 1 + pc.onTop + len(pc.stores)
	for i := 0; i < nstores; i++ {
		// Rotate this capture to its proper place on the stack:
		c.codegenPatternHelperRotate(LOC(p), nrots)
		// Update the list of previous stores with this new name, checking for
		// duplicates:
		name := control[i]
		if slices.Contains(pc.stores, name) {
			return c.codegenErrorDuplicateStore(LOC(p), name)
		}
		pc.stores = append(pc.stores, name)
		pc.storeRegs = append(pc.storeRegs, controlRegs[i])
	}
	// Pop the copy of the subject:
	c.emitStackOp(LOC(p)) // POP_TOP
	return nil
}

// codegenPatternSequence is codegen_pattern_sequence.
func (c *compiler) codegenPatternSequence(p *ast.MatchSequence, subject int32, pc *patternContext) *pyerr.Exception {
	patterns := p.Patterns
	size := len(patterns)
	star := -1
	onlyWildcard := true
	starWildcard := false
	// Find a starred name, if it exists. There may be at most one:
	for i, pattern := range patterns {
		if _, ok := pattern.(*ast.MatchStar); ok {
			if star >= 0 {
				return c.error(LOC(p), "multiple starred names in sequence pattern")
			}
			starWildcard = wildcardStarCheck(pattern)
			onlyWildcard = onlyWildcard && starWildcard
			star = i
			continue
		}
		onlyWildcard = onlyWildcard && wildcardCheck(pattern)
	}
	// We need to keep the subject on top during the sequence and length checks:
	pc.onTop++
	isSequence := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpMatchSequence, 0, isSequence, subject, 0)
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, isSequence)
	if star < 0 {
		// No star: len(subject) == size
		length := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpGetLen, 0, length, subject, 0)
		k := c.u.regs.alloc()
		c.emitLoadSsize(LOC(p), k, size)
		eq := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpEq, 0, eq, length, k)
		c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, eq)
	} else if size > 1 {
		// Star: len(subject) >= size - 1
		length := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpGetLen, 0, length, subject, 0)
		k := c.u.regs.alloc()
		c.emitLoadSsize(LOC(p), k, size-1)
		ge := c.u.regs.alloc()
		c.u.seq.emit(LOC(p), bytecode.OpGe, 0, ge, length, k)
		c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, ge)
	}
	// Whatever comes next should consume the subject:
	pc.onTop--
	if onlyWildcard {
		// Patterns like: [] / [_] / [_, _] / [*_] / [_, *_] / [_, _, *_] / etc.
		c.emitStackOp(LOC(p)) // POP_TOP
	} else if starWildcard {
		return c.patternHelperSequenceSubscr(LOC(p), patterns, star, subject, pc)
	} else {
		return c.patternHelperSequenceUnpack(LOC(p), patterns, star, subject, pc)
	}
	return nil
}

// codegenPatternValue is codegen_pattern_value.
func (c *compiler) codegenPatternValue(p *ast.MatchValue, subject int32, pc *patternContext) *pyerr.Exception {
	value := p.Value
	if !matchValueExpr(value) {
		return c.error(LOC(p), "patterns may only match literals and attribute lookups")
	}
	v := c.u.regs.alloc()
	if ex := c.visitExpr(value, v); ex != nil {
		return ex
	}
	// COMPARE_OP Eq and TO_BOOL: the conditional jump tests the truth of
	// the comparison's result.
	eq := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpEq, 0, eq, subject, v)
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, eq)
	return nil
}

// codegenPatternSingleton is codegen_pattern_singleton.
func (c *compiler) codegenPatternSingleton(p *ast.MatchSingleton, subject int32, pc *patternContext) *pyerr.Exception {
	v := c.u.regs.alloc()
	if _, isNone := p.Value.(ast.NoneType); isNone {
		c.emitLoadNone(LOC(p), v)
	} else {
		c.emitLoadConst(LOC(p), v, p.Value)
	}
	is := c.u.regs.alloc()
	c.u.seq.emit(LOC(p), bytecode.OpIs, 0, is, subject, v)
	c.jumpToFailPop(LOC(p), pc, bytecode.OpJumpIfFalse, is)
	return nil
}

// codegenPattern is codegen_pattern.
func (c *compiler) codegenPattern(p ast.PatternTy, subject int32, pc *patternContext) *pyerr.Exception {
	switch x := p.(type) {
	case *ast.MatchValue:
		return c.codegenPatternValue(x, subject, pc)
	case *ast.MatchSingleton:
		return c.codegenPatternSingleton(x, subject, pc)
	case *ast.MatchSequence:
		return c.codegenPatternSequence(x, subject, pc)
	case *ast.MatchMapping:
		return c.codegenPatternMapping(x, subject, pc)
	case *ast.MatchClass:
		return c.codegenPatternClass(x, subject, pc)
	case *ast.MatchStar:
		return c.codegenPatternStar(x, subject, pc)
	case *ast.MatchAs:
		return c.codegenPatternAs(x, subject, pc)
	case *ast.MatchOr:
		return c.codegenPatternOr(x, subject, pc)
	}
	// AST validator shouldn't let this happen, but if it does,
	// just fail, don't crash out of the interpreter
	return c.error(LOC(p), "invalid match pattern node in AST (kind=%d)", int(p.NodeKind()-ast.MatchValue_kind)+1)
}

// codegenMatchInner is codegen_match_inner.
func (c *compiler) codegenMatchInner(s *ast.Match, pc *patternContext) *pyerr.Exception {
	subject := c.u.regs.alloc()
	if ex := c.visitExpr(s.Subject, subject); ex != nil {
		return ex
	}
	end := c.u.seq.newLabel()
	cases := len(s.Cases)
	// assert(cases > 0);
	m := s.Cases[cases-1]
	hasDefault := 0
	if wildcardCheck(m.Pattern) && 1 < cases {
		hasDefault = 1
	}
	for i := 0; i < cases-hasDefault; i++ {
		// orochi: the registers of a case are free once it is done.
		mark := c.u.regs.mark()
		m = s.Cases[i]
		// Only copy the subject if we're *not* on the last case:
		if i != cases-hasDefault-1 {
			c.emitStackOp(LOC(m.Pattern)) // COPY 1
		}
		pc.stores = nil
		pc.storeRegs = nil
		// Irrefutable cases must be either guarded, last, or both:
		pc.allowIrrefutable = m.Guard != nil || i == cases-1
		pc.failPop = nil
		pc.onTop = 0
		if ex := c.codegenPattern(m.Pattern, subject, pc); ex != nil {
			return ex
		}
		// assert(!pc->on_top);
		// It's a match! Store all of the captured names (they're on the stack).
		for n, name := range pc.stores {
			c.storeName(LOC(m.Pattern), name, pc.storeRegs[n])
		}
		if m.Guard != nil {
			c.ensureFailPop(pc, 0)
			if ex := c.codegenJumpIf(m.Guard, pc.failPop[0], false); ex != nil {
				return ex
			}
		}
		// Success! Pop the subject off, we're done with it:
		// orochi: C's POP_TOP here has NEXT_LOCATION, the location of the
		// instruction after it, so it leaves no line of its own; nothing
		// stands for it.
		if ex := c.codegenStmtSeq(m.Body); ex != nil {
			return ex
		}
		c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)
		// If the pattern fails to match, we want the line number of the
		// cleanup to be associated with the failed pattern, not the last line
		// of the body
		c.emitAndResetFailPop(LOC(m.Pattern), pc)
		c.u.regs.release(mark)
	}
	if hasDefault != 0 {
		// A trailing "case _" is common, and lets us save a bit of redundant
		// pushing and popping in the loop above:
		m = s.Cases[cases-1]
		if cases == 1 {
			// No matches. Done with the subject:
			c.emitStackOp(LOC(m.Pattern)) // POP_TOP
		} else {
			// Show line coverage for default case (it doesn't create bytecode)
			c.u.seq.emit(LOC(m.Pattern), bytecode.OpNop, 0, 0, 0, 0)
		}
		if m.Guard != nil {
			if ex := c.codegenJumpIf(m.Guard, end, false); ex != nil {
				return ex
			}
		}
		if ex := c.codegenStmtSeq(m.Body); ex != nil {
			return ex
		}
	}
	c.u.seq.useLabel(end)
	return nil
}

// codegenMatch is codegen_match.
func (c *compiler) codegenMatch(s *ast.Match) *pyerr.Exception {
	var pc patternContext
	return c.codegenMatchInner(s, &pc)
}

// constantSetContains is PySet_Contains(seen, v) for the set of the
// constant keys of a mapping pattern: whether a key equal to v (by
// Python's ==, as the set compares keys of equal hashes) is in seen.
func constantSetContains(seen []ast.ConstantValue, v ast.ConstantValue) bool {
	for _, k := range seen {
		if constantEq(k, v) {
			return true
		}
	}
	return false
}

// constantEq is the comparison a == b of two constants of the AST, as
// PyObject_RichCompare(a, b, Py_EQ) gives it for these types: numbers
// (bool, int, float and complex) compare by value across their types, str
// with str, bytes with bytes, tuples item by item and frozensets as sets;
// None and Ellipsis are equal to themselves only.
func constantEq(a, b ast.ConstantValue) bool {
	if na, ok := toPyNumber(a); ok {
		if nb, ok := toPyNumber(b); ok {
			return na.eq(nb)
		}
		return false
	}
	switch x := a.(type) {
	case ast.NoneType:
		_, ok := b.(ast.NoneType)
		return ok
	case ast.EllipsisType:
		_, ok := b.(ast.EllipsisType)
		return ok
	case ast.Str:
		y, ok := b.(ast.Str)
		return ok && x == y
	case ast.Bytes:
		y, ok := b.(ast.Bytes)
		return ok && x == y
	case ast.ConstTuple:
		y, ok := b.(ast.ConstTuple)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !constantEq(x[i], y[i]) {
				return false
			}
		}
		return true
	case ast.ConstFrozenSet:
		y, ok := b.(ast.ConstFrozenSet)
		if !ok {
			return false
		}
		for _, item := range x {
			if !constantSetContains(y, item) {
				return false
			}
		}
		for _, item := range y {
			if !constantSetContains(x, item) {
				return false
			}
		}
		return true
	}
	return false
}

// pyNumber is a bool, int, float or complex constant for constantEq: an
// int's value (a bool's 0 or 1) in i, a float's in re, a complex's in re
// and im.
type pyNumber struct {
	kind   int // 0 int, 1 float, 2 complex
	i      *big.Int
	re, im float64
}

func toPyNumber(v ast.ConstantValue) (pyNumber, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return pyNumber{kind: 0, i: big.NewInt(1)}, true
		}
		return pyNumber{kind: 0, i: big.NewInt(0)}, true
	case *big.Int:
		return pyNumber{kind: 0, i: x}, true
	case float64:
		return pyNumber{kind: 1, re: x}, true
	case complex128:
		return pyNumber{kind: 2, re: real(x), im: imag(x)}, true
	}
	return pyNumber{}, false
}

// eq is a == b for numbers: long_richcompare between ints,
// float_richcompare between a float and an int or a float (exact, without
// converting the int to a float), and complex_richcompare with a complex,
// whose imaginary part must be 0 against an int or a float.
func (a pyNumber) eq(b pyNumber) bool {
	if a.kind < b.kind {
		a, b = b, a
	}
	switch a.kind {
	case 0:
		return a.i.Cmp(b.i) == 0
	case 1:
		if b.kind == 1 {
			return a.re == b.re
		}
		return floatEqInt(a.re, b.i)
	}
	switch b.kind {
	case 2:
		return a.re == b.re && a.im == b.im
	case 1:
		return a.im == 0 && a.re == b.re
	}
	return a.im == 0 && floatEqInt(a.re, b.i)
}

// floatEqInt is f == i, compared exactly as float_richcompare compares a
// float with an int.
func floatEqInt(f float64, i *big.Int) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	fr := new(big.Rat)
	fr.SetFloat64(f)
	return fr.Cmp(new(big.Rat).SetInt(i)) == 0
}
