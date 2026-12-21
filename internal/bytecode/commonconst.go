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

// CommonConstantPoolIndex returns the index of the common constant b among
// the values, from CommonConstantNone to CommonConstantMinusOne, if b is
// one of them. The interpreter keeps those values, in that order, after
// the constants of a code object whose specialized instructions load one
// (Specialize).
func CommonConstantPoolIndex(b int32) (int, bool) {
	if b < CommonConstantNone || b > CommonConstantMinusOne {
		return 0, false
	}
	return int(b - CommonConstantNone), true
}
