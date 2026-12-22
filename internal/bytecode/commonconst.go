package bytecode

// The constants of OpLoadCommonConstant, its B (CPython's CONSTANT_*,
// pycore_opcode_utils.h).
const (
	CommonConstantAssertionError = iota
	CommonConstantNotImplementedError
	CommonConstantBuiltinTuple
	CommonConstantBuiltinAll
	CommonConstantBuiltinAny
	CommonConstantBuiltinList
	CommonConstantBuiltinSet
	CommonConstantNone
	CommonConstantEmptyStr
	CommonConstantTrue
	CommonConstantFalse
	CommonConstantMinusOne

	// NumCommonConstants is CPython's NUM_COMMON_CONSTANTS.
	NumCommonConstants
)

// NumCommonConstantValues is the number of the common constants that are
// values a constant of a code object can hold, from CommonConstantNone to
// CommonConstantMinusOne; the others are objects of the interpreter.
const NumCommonConstantValues = CommonConstantMinusOne - CommonConstantNone + 1

// CommonConstantValue returns the constant that the OpLoadCommonConstant
// of b loads, when it is one of the values None, the empty str, True,
// False and -1.
func CommonConstantValue(b int32) (Const, bool) {
	switch b {
	case CommonConstantNone:
		return Const{Kind: ConstNone}, true
	case CommonConstantEmptyStr:
		return Const{Kind: ConstStr}, true
	case CommonConstantTrue:
		return Const{Kind: ConstBool, Bool: true}, true
	case CommonConstantFalse:
		return Const{Kind: ConstBool}, true
	case CommonConstantMinusOne:
		return Const{Kind: ConstInt, Int: -1}, true
	}
	return Const{}, false
}

// CommonConstantOf returns the B of the OpLoadCommonConstant that loads
// the constant c, if there is one: CPython's
// maybe_instr_make_load_common_const, which makes LOAD_COMMON_CONSTANT of
// the LOAD_CONST of None, the empty str, True, False and -1.
func CommonConstantOf(c Const) (int32, bool) {
	switch c.Kind {
	case ConstNone:
		return CommonConstantNone, true
	case ConstStr:
		if c.Str == "" {
			return CommonConstantEmptyStr, true
		}
	case ConstBool:
		if c.Bool {
			return CommonConstantTrue, true
		}
		return CommonConstantFalse, true
	case ConstInt:
		if c.Big == nil && c.Int == -1 {
			return CommonConstantMinusOne, true
		}
	}
	return 0, false
}

// PoolConst is a constant that a specialized instruction loads by an index
// after those of the constants of its code object, since the generic
// instruction loads it without one: the B of an OpLoadInt (which is not
// negative), or the complement of the B of an OpLoadCommonConstant of a
// value.
type PoolConst int32

// poolConstOf returns the PoolConst of the load in, if it is such a load.
func poolConstOf(in *Instr) (PoolConst, bool) {
	switch {
	case in.Op == OpLoadInt && in.B >= 0:
		return PoolConst(in.B), true
	case in.Op == OpLoadCommonConstant && in.B >= CommonConstantNone && in.B <= CommonConstantMinusOne:
		return PoolConst(^in.B), true
	}
	return 0, false
}

// Common returns the B of the OpLoadCommonConstant that p stands for, or
// false for an int.
func (p PoolConst) Common() (int32, bool) { return ^int32(p), p < 0 }

// load returns the generic instruction that loads p into the register a.
func (p PoolConst) load(a int32) Instr {
	if b, ok := p.Common(); ok {
		return Instr{Op: OpLoadCommonConstant, A: a, B: b}
	}
	return Instr{Op: OpLoadInt, A: a, B: int32(p)}
}
