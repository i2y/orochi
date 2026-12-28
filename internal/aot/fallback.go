package aot

import "github.com/i2y/orochi/internal/bytecode"

// This file says what is known of an instruction that no rule compiles: the
// types of its results when the interpreter's own code does it.

// fallback returns the generic form of the instruction in, before which st
// is what is known, or its form as an instruction that all code leaves for
// the interpreter.
func (a *analysis) fallback(st *state, in bytecode.Instr) opInfo {
	info := opInfo{Class: opGeneric, Flushes: true}
	switch in.Op {
	case bytecode.OpRaise, bytecode.OpReraise, bytecode.OpYield, bytecode.OpSend, bytecode.OpCleanupThrow,
		bytecode.OpEndAsyncFor, bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCheckExcMatch,
		bytecode.OpCheckEgMatch, bytecode.OpWithExceptStart:
		// These end or suspend the frame, or handle its exception. The
		// interpreter goes on after them, and may enter a loop there.
		info = opInfo{Class: opLeave}
	case bytecode.OpForIter:
		info.Next = []regType{{in.A, TypeObject}}
		return info
	}
	if v := a.variableOf(in); v != nil {
		a.uses(v)
		// Before the analysis has seen what the variable is given, nothing
		// goes on after the load.
		t, learns := a.items.shared(st.pc, v, v.typ)
		info.Writes, info.NoNext, info.Learns = []regType{{in.A, t}}, t.Kind == KindNever, learns
		return info
	}
	_, regs := bytecode.RegEffects(a.co, in)
	for _, r := range regs {
		if r < 0 || int(r) >= a.nregs {
			continue
		}
		t := TypeObject
		switch {
		case in.Op == bytecode.OpDeleteFast:
			t = Type{}
			info.MayNull = append(info.MayNull, r)
		case r == in.A:
			t = a.resultType(st, in)
		case r == in.A+1 && (in.Op == bytecode.OpLoadMethod || in.Op == bytecode.OpLoadSpecial || in.Op == bytecode.OpLoadSuperAttr):
			t = Type{Kind: KindSelf}
		case in.Op == bytecode.OpUnpackEx && r == in.A+in.C&0xff:
			t = ListOf(TypeObject)
		}
		info.Writes = append(info.Writes, regType{r, t})
	}
	if in.Op == bytecode.OpCall || in.Op == bytecode.OpCallKw {
		info.NoNext = info.Writes[0].Type.Kind == KindNever
	}
	return info
}

// variableOf returns the variable of the module that the instruction in loads,
// or nil.
func (a *analysis) variableOf(in bytecode.Instr) *variable {
	if in.Op == bytecode.OpLoadGlobal || in.Op == bytecode.OpLoadName && a.co == a.mod.code {
		return a.mod.variable(a.co.Names[in.B])
	}
	return nil
}

// resultType returns the type of what the interpreter's code of the
// instruction in writes into its register A.
func (a *analysis) resultType(st *state, in bytecode.Instr) Type {
	if t, ok := st.longResult(in); ok {
		return t
	}
	switch in.Op {
	case bytecode.OpNot, bytecode.OpToBool, bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn,
		bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpCheckExcMatch:
		return TypeBool
	case bytecode.OpLoadNull:
		return Type{Kind: KindNull}
	case bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadNone, bytecode.OpLoadCommonConstant:
		if c, ok := loadedConst(a.co, in); ok {
			return constType(c)
		}
	case bytecode.OpMove:
		return dataType(st.typ(in.B))
	case bytecode.OpMakeFunction:
		return a.madeType(in)
	case bytecode.OpBuildString:
		return TypeStr
	case bytecode.OpBuildList:
		return ListOf(st.join(in.B, in.C, 1))
	case bytecode.OpBuildSet:
		return SetOf(st.join(in.B, in.C, 1))
	case bytecode.OpBuildMap:
		return DictOf(st.join(in.B, in.C, 2), st.join(in.B+1, in.C, 2))
	case bytecode.OpBuildTuple:
		items := make([]Type, in.C)
		for i := range items {
			items[i] = dataType(st.typ(in.B + int32(i)))
		}
		return TupleOfItems(items...)
	case bytecode.OpCall, bytecode.OpCallKw:
		if callee := st.typ(in.B); callee.Kind == KindBuiltin && callee.Name == "isinstance" && st.typ(in.B+1).Kind == KindNull {
			return TypeBool
		}
		// A type that is only expected needs no test. Before the analysis has
		// seen the callee return, nothing goes on after the call.
		if t := a.expectedResult(st, in); t.Kind.IsAny() || t.Kind == KindNever {
			return t
		}
	}
	return TypeObject
}

// join returns the join of the types of the n registers r, r+step, ..., as
// those of the items of a container: any object for none.
func (st *state) join(r, n, step int32) Type {
	var t Type
	for i := range n {
		t = Join(t, dataType(st.typ(r+i*step)))
	}
	if t.Kind == KindNever {
		return TypeObject
	}
	return t
}

// constType returns the type of the constant c.
func constType(c bytecode.Const) Type {
	switch c.Kind {
	case bytecode.ConstNone:
		return TypeNone
	case bytecode.ConstBool:
		return TypeBool
	case bytecode.ConstInt:
		if c.Big == nil {
			return TypeInt
		}
		return typeLong
	case bytecode.ConstFloat:
		return TypeFloat
	case bytecode.ConstStr:
		return TypeStr
	case bytecode.ConstTuple:
		items := make([]Type, len(c.Items))
		for i, x := range c.Items {
			items[i] = constType(x)
		}
		return TupleOfItems(items...)
	}
	return TypeObject
}
