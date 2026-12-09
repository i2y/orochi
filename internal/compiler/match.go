// Translated from CPython 3.14.6 Python/codegen.c: pattern matching.
//
// orochi: this implements the full set of runtime pattern forms with the
// register MATCH_* operations, but not CPython's pattern_context copy/restore
// machinery. Consequently a failed or-pattern alternative can leave a partially
// bound capture where CPython delays stores until the alternative is known to
// match. That deviation is documented for the report; the common irrefutable,
// value, sequence, mapping, class, guard and or-pattern control flow executes.

package compiler

import (
	"fmt"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func (c *compiler) emitInt(loc location, dst int32, v int) {
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, dst, int32(v), 0)
}

func patternCaptures(p ast.PatternTy, out map[string]bool) {
	switch x := p.(type) {
	case *ast.MatchAs:
		if x.Name != "" {
			out[string(x.Name)] = true
		}
		if x.Pattern != nil {
			patternCaptures(x.Pattern, out)
		}
	case *ast.MatchStar:
		if x.Name != "" {
			out[string(x.Name)] = true
		}
	case *ast.MatchSequence:
		for _, q := range x.Patterns {
			patternCaptures(q, out)
		}
	case *ast.MatchMapping:
		for _, q := range x.Patterns {
			patternCaptures(q, out)
		}
		if x.Rest != "" {
			out[string(x.Rest)] = true
		}
	case *ast.MatchClass:
		for _, q := range x.Patterns {
			patternCaptures(q, out)
		}
		for _, q := range x.KwdPatterns {
			patternCaptures(q, out)
		}
	case *ast.MatchOr:
		for _, q := range x.Patterns {
			patternCaptures(q, out)
		}
	}
}

func validatePatternNames(p ast.PatternTy, seen map[string]bool) error {
	switch x := p.(type) {
	case *ast.MatchAs:
		if x.Name != "" {
			if seen[string(x.Name)] {
				return fmt.Errorf("multiple assignments to name %q in pattern", string(x.Name))
			}
			seen[string(x.Name)] = true
		}
		if x.Pattern != nil {
			return validatePatternNames(x.Pattern, seen)
		}
	case *ast.MatchStar:
		if x.Name != "" {
			if seen[string(x.Name)] {
				return fmt.Errorf("multiple assignments to name %q in pattern", string(x.Name))
			}
			seen[string(x.Name)] = true
		}
	case *ast.MatchSequence:
		for _, q := range x.Patterns {
			if err := validatePatternNames(q, seen); err != nil {
				return err
			}
		}
	case *ast.MatchMapping:
		for _, q := range x.Patterns {
			if err := validatePatternNames(q, seen); err != nil {
				return err
			}
		}
		if x.Rest != "" {
			if seen[string(x.Rest)] {
				return fmt.Errorf("multiple assignments to name %q in pattern", string(x.Rest))
			}
			seen[string(x.Rest)] = true
		}
	case *ast.MatchClass:
		kw := map[string]bool{}
		for _, a := range x.KwdAttrs {
			if kw[string(a)] {
				return fmt.Errorf("attribute name repeated in class pattern: %s", string(a))
			}
			kw[string(a)] = true
		}
		for _, q := range x.Patterns {
			if err := validatePatternNames(q, seen); err != nil {
				return err
			}
		}
		for _, q := range x.KwdPatterns {
			if err := validatePatternNames(q, seen); err != nil {
				return err
			}
		}
	case *ast.MatchOr:
		// Alternatives are independent binding contexts but must bind the same set.
		var want map[string]bool
		for _, q := range x.Patterns {
			m := map[string]bool{}
			if err := validatePatternNames(q, m); err != nil {
				return err
			}
			if want == nil {
				want = m
				continue
			}
			if len(m) != len(want) {
				return fmt.Errorf("alternative patterns bind different names")
			}
			for k := range m {
				if !want[k] {
					return fmt.Errorf("alternative patterns bind different names")
				}
			}
		}
	}
	return nil
}

// codegenPattern compiles p subject to subject and jumps to fail when it does
// not match. It corresponds to codegen_pattern with fail_pop already chosen by
// the caller; because registers replace the value stack, failure is a plain jump.
func (c *compiler) codegenPattern(p ast.PatternTy, subject int32, fail label) *pyerr.Exception {
	loc := LOC(p)
	switch x := p.(type) {
	case *ast.MatchValue:
		v := c.u.regs.alloc()
		if ex := c.visitExpr(x.Value, v); ex != nil {
			return ex
		}
		r := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpEq, 0, r, subject, v)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, fail, r, 0)
	case *ast.MatchSingleton:
		v := c.u.regs.alloc()
		c.emitLoadConst(loc, v, x.Value)
		r := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpIs, 0, r, subject, v)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, fail, r, 0)
	case *ast.MatchAs:
		if x.Pattern != nil {
			if ex := c.codegenPattern(x.Pattern, subject, fail); ex != nil {
				return ex
			}
		}
		if x.Name != "" {
			c.storeName(loc, string(x.Name), subject)
		}
	case *ast.MatchStar:
		if x.Name != "" {
			c.storeName(loc, string(x.Name), subject)
		}
	case *ast.MatchOr:
		if len(x.Patterns) == 0 {
			return c.error(loc, "empty or pattern")
		}
		matched := c.u.seq.newLabel()
		for i, q := range x.Patterns {
			next := fail
			if i+1 != len(x.Patterns) {
				next = c.u.seq.newLabel()
			}
			if ex := c.codegenPattern(q, subject, next); ex != nil {
				return ex
			}
			c.u.seq.emitJump(noLocation, bytecode.OpJump, matched, 0, 0)
			if i+1 != len(x.Patterns) {
				c.u.seq.useLabel(next)
			}
		}
		c.u.seq.useLabel(matched)
	case *ast.MatchSequence:
		isseq := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpMatchSequence, 0, isseq, subject, 0)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, fail, isseq, 0)
		n := len(x.Patterns)
		star := -1
		for i, q := range x.Patterns {
			if _, ok := q.(*ast.MatchStar); ok {
				star = i
			}
		}
		length := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpGetLen, 0, length, subject, 0)
		want := c.u.regs.alloc()
		if star < 0 {
			c.emitInt(loc, want, n)
		} else {
			c.emitInt(loc, want, n-1)
		}
		cmp := c.u.regs.alloc()
		if star < 0 {
			c.u.seq.emit(loc, bytecode.OpEq, 0, cmp, length, want)
		} else {
			c.u.seq.emit(loc, bytecode.OpGe, 0, cmp, length, want)
		}
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, fail, cmp, 0)
		for i, q := range x.Patterns {
			if sq, ok := q.(*ast.MatchStar); ok {
				if sq.Name == "" {
					continue
				}
				// subject[i:len-(n-i-1)]
				start := c.u.regs.alloc()
				c.emitInt(loc, start, i)
				trail := n - i - 1
				stop := length
				if trail != 0 {
					tr := c.u.regs.alloc()
					c.emitInt(loc, tr, trail)
					stop = c.u.regs.alloc()
					c.u.seq.emit(loc, bytecode.OpSubtract, 0, stop, length, tr)
				}
				run := c.u.regs.allocRun(2)
				c.u.seq.emit(loc, bytecode.OpMove, 0, run, start, 0)
				c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, stop, 0)
				slice := c.u.regs.alloc()
				c.u.seq.emit(loc, bytecode.OpBuildSlice, 0, slice, run, 2)
				part := c.u.regs.alloc()
				c.u.seq.emit(loc, bytecode.OpGetItem, 0, part, subject, slice)
				c.storeName(loc, string(sq.Name), part)
				continue
			}
			idx := c.u.regs.alloc()
			if star < 0 || i < star {
				c.emitInt(loc, idx, i)
			} else {
				// len - (n-i)
				tr := c.u.regs.alloc()
				c.emitInt(loc, tr, n-i)
				c.u.seq.emit(loc, bytecode.OpSubtract, 0, idx, length, tr)
			}
			elt := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpGetItem, 0, elt, subject, idx)
			if ex := c.codegenPattern(q, elt, fail); ex != nil {
				return ex
			}
		}
	case *ast.MatchMapping:
		ismap := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpMatchMapping, 0, ismap, subject, 0)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, fail, ismap, 0)
		base := c.u.regs.allocRun(len(x.Keys))
		for i, k := range x.Keys {
			if ex := c.visitExpr(k, base+int32(i)); ex != nil {
				return ex
			}
		}
		keys := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, keys, base, int32(len(x.Keys)))
		vals := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpMatchKeys, 0, vals, subject, keys)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfNone, fail, vals, 0)
		for i, q := range x.Patterns {
			idx := c.u.regs.alloc()
			c.emitInt(loc, idx, i)
			elt := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpGetItem, 0, elt, vals, idx)
			if ex := c.codegenPattern(q, elt, fail); ex != nil {
				return ex
			}
		}
		if x.Rest != "" {
			rest := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpBuildMap, 0, rest, rest, 0)
			c.u.seq.emit(loc, bytecode.OpDictUpdate, 0, rest, subject, 0)
			for i := range x.Keys {
				c.u.seq.emit(loc, bytecode.OpDeleteItem, 0, rest, base+int32(i), 0)
			}
			c.storeName(loc, string(x.Rest), rest)
		}
	case *ast.MatchClass:
		cls := c.u.regs.alloc()
		if ex := c.visitExpr(x.Cls, cls); ex != nil {
			return ex
		}
		kwbase := c.u.regs.allocRun(len(x.KwdAttrs))
		for i, a := range x.KwdAttrs {
			idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(a)})
			c.u.seq.emit(loc, bytecode.OpLoadConst, 0, kwbase+int32(i), int32(idx), 0)
		}
		kwt := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpBuildTuple, 0, kwt, kwbase, int32(len(x.KwdAttrs)))
		run := c.u.regs.allocRun(3)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run, subject, 0)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, cls, 0)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run+2, kwt, 0)
		attrs := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpMatchClass, 0, attrs, run, int32(len(x.Patterns)))
		c.u.seq.emitJump(loc, bytecode.OpJumpIfNone, fail, attrs, 0)
		all := append(append([]ast.PatternTy(nil), x.Patterns...), x.KwdPatterns...)
		for i, q := range all {
			idx := c.u.regs.alloc()
			c.emitInt(loc, idx, i)
			elt := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpGetItem, 0, elt, attrs, idx)
			if ex := c.codegenPattern(q, elt, fail); ex != nil {
				return ex
			}
		}
	default:
		return c.systemError("unknown pattern %T", p)
	}
	return nil
}

// codegenMatch is codegen_match/codegen_match_inner. The subject owns a
// temporary for the duration of the statement, as CPython's subject value does.
func (c *compiler) codegenMatch(x *ast.Match) *pyerr.Exception {
	subject := c.u.regs.alloc()
	if ex := c.visitExpr(x.Subject, subject); ex != nil {
		return ex
	}
	end := c.u.seq.newLabel()
	irrefutable := false
	for ci, cs := range x.Cases {
		fail := c.u.seq.newLabel()
		if err := validatePatternNames(cs.Pattern, map[string]bool{}); err != nil {
			return c.error(LOC(cs.Pattern), "%s", err)
		}
		if ex := c.codegenPattern(cs.Pattern, subject, fail); ex != nil {
			return ex
		}
		if cs.Guard != nil {
			if ex := c.codegenJumpIf(cs.Guard, fail, false); ex != nil {
				return ex
			}
		}
		if ex := c.codegenStmtSeq(cs.Body); ex != nil {
			return ex
		}
		c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)
		c.u.seq.useLabel(fail)
		// A wildcard or unconditional capture is irrefutable (a guard can still
		// fail, so only mark it when there is no guard).
		if cs.Guard == nil && !irrefutable {
			if a, ok := cs.Pattern.(*ast.MatchAs); ok && a.Pattern == nil {
				irrefutable = true
			}
			if _, ok := cs.Pattern.(*ast.MatchStar); ok {
				irrefutable = true
			}
			if irrefutable && ci+1 != len(x.Cases) {
				return c.error(LOC(x.Cases[ci+1].Pattern), "wildcard makes remaining patterns unreachable")
			}
		}
	}
	c.u.seq.useLabel(end)
	return nil
}
