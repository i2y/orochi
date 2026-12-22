package aot

import "github.com/i2y/orochi/internal/bytecode"

// This file has the rule of the operators whose left operand is an instance of a
// class of the program, or whose right one is after an int or another value whose
// own operation does not know the class: a call of the special method, whose
// function is compiled (vm/aot_operator.go). gen_operator.go has the emitter.

// operatorMethods are the special methods of the operators, and that of the
// reflected operator, for the right operand. Those that have no entry do more
// than one call: x += y tries __iadd__ first, and pow has a third operand.
var operatorMethods = map[bytecode.Op]struct{ left, right string }{
	bytecode.OpAdd:         {"__add__", "__radd__"},
	bytecode.OpSubtract:    {"__sub__", "__rsub__"},
	bytecode.OpMultiply:    {"__mul__", "__rmul__"},
	bytecode.OpTrueDivide:  {"__truediv__", "__rtruediv__"},
	bytecode.OpFloorDivide: {"__floordiv__", "__rfloordiv__"},
	bytecode.OpRemainder:   {"__mod__", "__rmod__"},
	bytecode.OpLshift:      {"__lshift__", "__rlshift__"},
	bytecode.OpRshift:      {"__rshift__", "__rrshift__"},
	bytecode.OpAnd:         {"__and__", "__rand__"},
	bytecode.OpOr:          {"__or__", "__ror__"},
	bytecode.OpXor:         {"__xor__", "__rxor__"},
	bytecode.OpLt:          {"__lt__", "__gt__"},
	bytecode.OpLe:          {"__le__", "__ge__"},
	bytecode.OpEq:          {"__eq__", "__eq__"},
	bytecode.OpNe:          {"__ne__", "__ne__"},
	bytecode.OpGt:          {"__gt__", "__lt__"},
	bytecode.OpGe:          {"__ge__", "__le__"},
	bytecode.OpNegative:    {"__neg__", ""},
	bytecode.OpInvert:      {"__invert__", ""},
}

// operatorNames are the names of these methods.
var operatorNames = func() map[string]bool {
	names := map[string]bool{}
	for _, m := range operatorMethods {
		names[m.left], names[m.right] = true, true
	}
	delete(names, "")
	return names
}()

var operatorRules = []rule{
	{ops(bytecode.OpLoadGlobal), inferNotImplemented, emitNotImplemented},
	{operatorOps(), inferOperator, emitOperator},
}

// operatorOps are the operations with an entry in operatorMethods, in their
// order.
func operatorOps() []bytecode.Op {
	var list []bytecode.Op
	for _, group := range [][]bytecode.Op{unaryOps, binaryOps, comparisons} {
		for _, op := range group {
			if _, ok := operatorMethods[op]; ok {
				list = append(list, op)
			}
		}
	}
	return list
}

// operatorCall is the call that an operator makes: opInfo.Data.
type operatorCall struct {
	method *boundMethod
	// self is the register of the object whose method it is, and other that of
	// the other operand, or -1.
	self, other int32
}

func inferOperator(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	names := operatorMethods[in.Op]
	unary := names.right == ""
	o, name := &operatorCall{self: in.B, other: in.C}, names.left
	left := st.typ(in.B)
	switch {
	case unary:
		o.other = -1
	case left.Kind == KindBytes, left.Kind == KindByteArray, left.Kind == KindStr && in.Op == bytecode.OpRemainder:
		return opInfo{}, false // they format x in "..." % x, or look at its buffer
	case left.Kind.IsData() && !left.Kind.IsAny():
		// The class of the left operand is one of the builtin ones, whose
		// operation does not know the right one.
		o.self, o.other, name = in.C, in.B, names.right
	}
	c, info, done := st.object(o.self)
	if c == nil || done {
		return opInfo{}, false // the next rule
	}
	m, why := c.table.boundMethod(c, name, false)
	if m == nil || m.static {
		if m != nil {
			why = "which is a static method"
		}
		return st.refuse(ReasonOperandTypes, "%s of an instance of %s: a call of its %s, %s", in.Op, c.key, name, why)
	}
	o.method = m
	self := st.typ(o.self)
	if self.Kind == KindOptional {
		self = *self.Elem
	}
	args, stops := []Type{self}, []StopKind{StopMethod}
	if !unary {
		t, ok := st.data(o.other)
		if !ok {
			return opInfo{}, false
		}
		args = append(args, t)
		if t.Kind.IsAny() {
			stops = append(stops, StopOperator)
		}
	}
	proves := info.NextIs
	if o.self == in.A {
		proves = nil
	}
	call := &Call{Kind: CallMethod}
	info, ok := st.callFuncs(in, call, m, args, nil, append(stops, StopCallee, StopCRecursion)...)
	if !ok {
		return opInfo{}, false
	}
	info.NextIs, info.Data = append(info.NextIs, proves...), o
	return info, true
}

// inferNotImplemented is the rule of the name NotImplemented in a method of an
// operator, which returns it: the interpreter does that, and asks the other
// operand.
func inferNotImplemented(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.name(in.B) != "NotImplemented" || !st.a.returnsOperator() {
		return opInfo{}, false
	}
	return raises.opInfo, true
}

// returnsOperator reports whether the function of the analysis is a method of an
// operator, whose result can be NotImplemented.
func (a *analysis) returnsOperator() bool {
	return a.cand != nil && a.cand.def != nil && a.cand.def.class != "" && operatorNames[a.cand.def.name]
}
