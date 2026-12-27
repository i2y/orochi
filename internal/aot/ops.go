package aot

import "github.com/i2y/orochi/internal/bytecode"

// OpInfo is one row of the table of the operations the picker accepts.
type OpInfo struct {
	Op bytecode.Op
	// Construct is the Python construct that orochi's compiler makes the
	// operation of, read from Disassemble of small functions.
	Construct string
	// Types are the operand types the picker accepts and the result each
	// gives; any other combination rejects the function.
	Types string
}

// orOperator is said of the operations that call a special method when an operand
// is an instance of a class of the program (infer_operator.go).
const orOperator = "; an instance: a call of its special method, or of the reflected one after a builtin value (StopMethod, StopOperator)"

// AcceptedOps is the table of the operations of the supported set, each
// with the construct that orochi's compiler makes it of (the tests compile
// one function per row and find the operation in its Disassemble). An
// instruction of another operation rejects its function, and so does one
// with flags (generic code has none on these operations). The compiler
// emits OpPositive and OpToBool only outside function bodies of the
// supported constructs (+x is OpIntrinsic1; ToBool ends a with statement or
// a condition of a comprehension), so they are not in the set. The in-place forms of the binary operations
// are those of augmented assignments; on int, float and bool, which have no in-place
// methods, they compute what the binary operations compute. In Types, an
// int operand of an arithmetic operation may also be a bool (True + 1 is
// the int 2), and "with a float" means that either operand is a float and
// the other an int, a bool or a float.
//
// Where an int or a float is expected, the operand can also be a value of which
// nothing is known, an "object", or one that may be None: the code tests it
// (StopOperand, rules_any.go). An operation of an object with a float gives a
// float, one with an int or another object gives an object.
var AcceptedOps = []OpInfo{
	{bytecode.OpNop, "the function's entry (RESUME), a line without code", "-"},
	{bytecode.OpMove, "loads and stores of locals, copies of temporaries (x = y, return x, a and b, chained comparisons)", "any type, copied"},
	{bytecode.OpLoadConst, "a constant; an operation of constants whose result is outside int64 (1 << 64) always stops", "int in int64, float, bool, None, str, a tuple, a frozenset, a slice; the names of keyword arguments"},
	{bytecode.OpLoadInt, "an int from 0 to 255 (LOAD_SMALL_INT)", "int"},
	{bytecode.OpLoadNone, "None, the implicit return None", "None"},
	{bytecode.OpLoadCommonConstant, "the constants True, False, -1 and '' (LOAD_COMMON_CONSTANT)", "bool, int, str"},
	{bytecode.OpLoadNull, "the empty self slot of a call f(...), a local that a comprehension binds", "NULL"},
	{bytecode.OpCheckFast, "a read of a local that may be unbound", "stop if unbound"},
	{bytecode.OpLoadGlobal, "a global name: an accepted function, math, a builtin, a class of the program, a variable", "function, module math, builtin, class (StopMethod for super), the type that the module stores"},
	{bytecode.OpStoreGlobal, "global x; x = ...", "any type"},
	{bytecode.OpLoadMethod, "math.f in math.f(...); xs.append in xs.append(...); a.f of an instance or a class of the program", "module math -> math function, NULL; list, tuple, dict, set -> a method of methods.go, the object; instance -> method, object (StopMethod); class -> function, NULL (StopMethod)"},
	{bytecode.OpLoadDeref, "a variable of the function around this one; __class__, for super()", "the type that the code gives the variable (StopCell)"},
	{bytecode.OpLoadSuperAttr, "super().f in a call super().f(...)", "instance -> method, object (it stops at the LoadGlobal of super)"},
	{bytecode.OpStoreDeref, "a = b with nonlocal a", "any data type"},
	{bytecode.OpDeleteDeref, "del a with nonlocal a", "stop if unbound (StopCell)"},
	{bytecode.OpMakeCell, "a comprehension's variable that a function in the comprehension uses", "a new cell"},
	{bytecode.OpMakeFunction, "a def or lambda in a function", "-> a function of the def, which a call calls directly (StopFunction, StopCallee)"},
	{bytecode.OpLoadAttr, "a.x of an instance of a class of the program", "instance -> the type that the program stores there (StopAttr, StopAttrType)"},
	{bytecode.OpStoreAttr, "a.x = y of an instance of a class of the program", "instance, any data type (StopAttr)"},
	{bytecode.OpNegative, "-x", "int -> int, bool -> int, float -> float, object -> object (StopOperand)" + orOperator},
	{bytecode.OpIntrinsic1, "+x (INTRINSIC_UNARY_POSITIVE only)", "int -> int, bool -> int, float -> float"},
	{bytecode.OpInvert, "~x", "int -> int (not bool: deprecated, it warns)" + orOperator},
	{bytecode.OpNot, "not x", "int, float, bool, None, str, a container, object (StopOperand) -> bool"},
	{bytecode.OpAdd, "a + b", "int, int -> int; with a float -> float; object, int -> object (StopOperand); str, str -> str (StopStr), of which one can be any object (StopOperand); two lists or two tuples (StopContainer)" + orOperator},
	{bytecode.OpSubtract, "a - b", "int, int -> int; with a float -> float" + orOperator},
	{bytecode.OpMultiply, "a * b", "int, int -> int; with a float -> float; str, int or int, str -> str (StopStr); a list or a tuple and an int (StopContainer)" + orOperator},
	{bytecode.OpTrueDivide, "a / b", "int, int -> float (correctly rounded, StopWideDivide); with a float -> float" + orOperator},
	{bytecode.OpFloorDivide, "a // b", "int, int -> int; with a float -> float" + orOperator},
	{bytecode.OpRemainder, "a % b", "int, int -> int; with a float -> float; str, one of int, float, bool, None and str -> str (StopStr)" + orOperator},
	{bytecode.OpPower, "a ** b", "int, int -> int; with a float -> float"},
	{bytecode.OpLshift, "a << b", "int, int -> int" + orOperator},
	{bytecode.OpRshift, "a >> b", "int, int -> int" + orOperator},
	{bytecode.OpAnd, "a & b", "bool, bool -> bool; int, int -> int" + orOperator},
	{bytecode.OpOr, "a | b", "bool, bool -> bool; int, int -> int" + orOperator},
	{bytecode.OpXor, "a ^ b", "bool, bool -> bool; int, int -> int" + orOperator},
	{bytecode.OpInplaceAdd, "a += b", "as Add; a list and a tuple too"},
	{bytecode.OpInplaceSubtract, "a -= b", "as Subtract"},
	{bytecode.OpInplaceMultiply, "a *= b", "as Multiply; a list in place"},
	{bytecode.OpInplaceTrueDivide, "a /= b", "as TrueDivide"},
	{bytecode.OpInplaceFloorDivide, "a //= b", "as FloorDivide"},
	{bytecode.OpInplaceRemainder, "a %= b", "as Remainder"},
	{bytecode.OpInplacePower, "a **= b", "as Power"},
	{bytecode.OpInplaceLshift, "a <<= b", "as Lshift"},
	{bytecode.OpInplaceRshift, "a >>= b", "as Rshift"},
	{bytecode.OpInplaceAnd, "a &= b", "as And"},
	{bytecode.OpInplaceOr, "a |= b", "as Or"},
	{bytecode.OpInplaceXor, "a ^= b", "as Xor"},
	{bytecode.OpLt, "a < b, chained too", "int, float, bool -> bool (an int and a float compare exactly); str, str; an object with any of these (StopOperand); two lists or two tuples (StopContainer)" + orOperator},
	{bytecode.OpLe, "a <= b", "as Lt" + orOperator},
	{bytecode.OpGt, "a > b", "as Lt" + orOperator},
	{bytecode.OpGe, "a >= b", "as Lt" + orOperator},
	{bytecode.OpEq, "a == b", "int, float, bool, None -> bool (as Lt; None equals only None); str and any of these, a list or a tuple -> bool; of a list or a tuple as of two lists" + orOperator},
	{bytecode.OpNe, "a != b", "as Eq" + orOperator},
	{bytecode.OpIs, "a is b", "None with any data type, two bools or two strs -> bool"},
	{bytecode.OpIsNot, "a is not b", "None with any data type, two bools or two strs -> bool"},
	{bytecode.OpJump, "if/else, break, continue, the end of a loop", "-"},
	{bytecode.OpJumpBackward, "the end of a loop body, continue", "stop on the eval breaker"},
	{bytecode.OpJumpIfTrue, "if, while, and, or, chained comparisons", "int, float, bool, None, str, a container, object (StopOperand); T | None is T where x is true (StopOperand)"},
	{bytecode.OpJumpIfFalse, "if, while, and, or, chained comparisons", "int, float, bool, None, str, a container, object (StopOperand); T | None is T where x is true (StopOperand)"},
	{bytecode.OpJumpIfNone, "if x is not None: (over the body when x is None)", "any data type; T | None is T where x is not None (StopOperand)"},
	{bytecode.OpJumpIfNotNone, "if x is None: (over the body when x is not None)", "any data type; T | None is T where x is not None (StopOperand)"},
	{bytecode.OpGetIter, "for ... in range(...), for ... in a list or a tuple", "range -> range iterator (StopLongRange); list[T] -> list iterator; tuple[T, ...] -> tuple iterator; str -> str iterator; dict, set, a view of a dict, enumerate, zip, reversed, any object -> their iterator (StopContainer)"},
	{bytecode.OpForIter, "for ... in range(...), for ... in a list or a tuple", "range iterator -> int; list or tuple iterator -> T (StopItemType), the live length read at each item; str iterator -> str; another iterator -> its item (StopContainer, StopItemType), two of a tuple when the code unpacks them at once"},
	{bytecode.OpGetItem, "xs[i], xs[1:], xs[i:j:k], d[k]", "list[T] or tuple[T, ...], int -> T (StopIndex, StopItemType), a slice -> list or tuple (StopContainer); str, int or a slice -> str (StopIndex, StopStr); bytes or bytearray, int -> int (StopIndex), a slice -> the same type (StopStr); dict[K, T], K -> T (StopKey, StopItemType); any object with any data type -> any object (StopOperand)"},
	{bytecode.OpStoreItem, "xs[i] = x, xs[1:] = ys, d[k] = x", "list, int, any data type (StopIndex); list, a constant slice, a list or a tuple (StopContainer); dict, K, any data type (StopKey); bytearray, int, int (StopIndex); any object, any data type, any data type (StopOperand)"},
	{bytecode.OpDeleteItem, "del xs[i], del d[k]", "list, int (StopIndex); list, a constant slice (StopContainer); dict, K (StopKey)"},
	{bytecode.OpBinarySlice, "xs[i:j]", "list or tuple, ints or None -> list or tuple (StopContainer); str, ints or None -> str; bytes or bytearray -> the same type (StopStr)"},
	{bytecode.OpBuildSlice, "xs[i:j:k], del xs[-1:]", "ints or None -> slice, for a subscript of a list, a tuple, a str, a bytes or a bytearray; for an assignment to one of a list, and without a step for a deletion, too"},
	{bytecode.OpStoreSlice, "xs[i:j] = ys", "list, ints or None, a list or a tuple (StopContainer)"},
	{bytecode.OpIn, "a in b, x in xs", "str or any object (StopOperand), str; any data type in a list or a tuple (StopContainer), K in a dict or a set (StopKey); bytes, bytearray or int (StopStr) in a bytes or a bytearray -> bool; any data type in any object -> bool (StopOperand)"},
	{bytecode.OpNotIn, "x not in xs", "as In"},
	{bytecode.OpFormatSimple, "f'{x}'", "int, float, bool, None, str -> str"},
	{bytecode.OpFormatWithSpec, "f'{x:.2f}'", "int, float, bool, None or str, and the format -> str (StopStr)"},
	{bytecode.OpConvertValue, "f'{x!r}'", "int, float, bool, None, str -> str"},
	{bytecode.OpBuildString, "f'{x}, {y}'", "strs -> str (StopStr)"},
	{bytecode.OpUnpackSequence, "a, b = xs", "list[T] or tuple[T, ...] -> T in each target (StopUnpackLength, StopItemType); any object -> any object in each target (StopOperand)"},
	{bytecode.OpBuildTuple, "(a, b), a, b", "any data types -> tuple[T, U]"},
	{bytecode.OpBuildList, "[a, b]", "any data types -> list[T], T of the items and of what the code stores later"},
	{bytecode.OpBuildMap, "{}, {a: b}", "any data types, no list, dict or set as a key -> dict[K, T] (StopKey)"},
	{bytecode.OpBuildSet, "{a, b}", "any data types but list, dict and set -> set[T] (StopKey)"},
	{bytecode.OpListExtend, "[1, 2, 3], [*xs, a]", "the items of a list or a tuple (StopContainer)"},
	{bytecode.OpSetUpdate, "{1, 2, 3}, {*xs, a}", "the items of a list, a tuple, a set or a constant frozenset (StopKey)"},
	{bytecode.OpListAppend, "[*xs, a], [x for x in xs]", "any data type (StopContainer)"},
	{bytecode.OpSetAdd, "{*xs, a}, {x for x in xs}", "any data type but list, dict and set (StopKey)"},
	{bytecode.OpMapAdd, "{x: y for x in xs}", "any data types, no list, dict or set as a key (StopKey)"},
	{bytecode.OpDictUpdate, "{**d, a: b}", "the items of a dict (StopKey)"},
	{bytecode.OpCall, "f(...) of an accepted function, math.f(...), a builtin; xs.append(...); a.f(...) of accepted methods; C(...) of a class whose __init__ is accepted or that has none", "see the call tables, and methods.go"},
	{bytecode.OpCallKw, "f(..., name=...) of an accepted function, method or class", "as OpCall of the function"},
	{bytecode.OpReturn, "return, the end of the function", "int, float, bool, None"},
}

var acceptedOp = func() map[bytecode.Op]bool {
	m := make(map[bytecode.Op]bool, len(AcceptedOps))
	for _, o := range AcceptedOps {
		m[o.Op] = true
	}
	return m
}()

// intrinsicUnaryPositive is CPython's INTRINSIC_UNARY_POSITIVE, the only
// OpIntrinsic1 the picker accepts.
const intrinsicUnaryPositive = 5

// intrinsicListToTuple is CPython's INTRINSIC_LIST_TO_TUPLE.
const intrinsicListToTuple = 6

// MathFunc is a function of the module math that the picker accepts in a
// call math.f(...) with the arguments converted to double (int and bool
// arguments as PyFloat_AsDouble converts them, exactly for every int64
// up to 2**53 and correctly rounded beyond).
type MathFunc struct {
	Name  string
	NArgs int
	// Result is the kind of the result: KindFloat, KindBool, or KindInt
	// (floor and ceil).
	Result Kind
	// Stop is the stop condition of a call, or 0 when the function cannot
	// fail on the arguments it accepts. floor and ceil have
	// StopIntConversion only for a float argument (an int or a bool is
	// returned as an int, as int.__floor__ does).
	Stop StopKind
}

// MathFuncs are the accepted functions of math: the ones of design.md's
// list that libm.go computes through the math module's checks (math_1,
// math_1a, math_2, loghelper and the implementations of fmod and pow), and
// sqrt, floor, ceil, fabs, isnan, isinf, isfinite, copysign. hypot (whose
// implementation is vector_norm, not libm_hypot), fma, ldexp, nextafter
// and the functions outside libm.go are not accepted. The stops are a
// superset: a function marked StopMathError may never fail (atan, cbrt).
var MathFuncs = []MathFunc{
	{"acos", 1, KindFloat, StopMathError},
	{"acosh", 1, KindFloat, StopMathError},
	{"asin", 1, KindFloat, StopMathError},
	{"asinh", 1, KindFloat, StopMathError},
	{"atan", 1, KindFloat, StopMathError},
	{"atan2", 2, KindFloat, StopMathError},
	{"atanh", 1, KindFloat, StopMathError},
	{"cbrt", 1, KindFloat, StopMathError},
	{"ceil", 1, KindInt, StopIntConversion},
	{"copysign", 2, KindFloat, 0},
	{"cos", 1, KindFloat, StopMathError},
	{"cosh", 1, KindFloat, StopMathError},
	{"erf", 1, KindFloat, StopMathError},
	{"erfc", 1, KindFloat, StopMathError},
	{"exp", 1, KindFloat, StopMathError},
	{"exp2", 1, KindFloat, StopMathError},
	{"expm1", 1, KindFloat, StopMathError},
	{"fabs", 1, KindFloat, 0},
	{"floor", 1, KindInt, StopIntConversion},
	{"fmod", 2, KindFloat, StopMathError},
	{"isfinite", 1, KindBool, 0},
	{"isinf", 1, KindBool, 0},
	{"isnan", 1, KindBool, 0},
	{"log", 1, KindFloat, StopMathError},
	{"log10", 1, KindFloat, StopMathError},
	{"log1p", 1, KindFloat, StopMathError},
	{"log2", 1, KindFloat, StopMathError},
	{"pow", 2, KindFloat, StopMathError},
	{"sin", 1, KindFloat, StopMathError},
	{"sinh", 1, KindFloat, StopMathError},
	{"sqrt", 1, KindFloat, StopMathError},
	{"tan", 1, KindFloat, StopMathError},
	{"tanh", 1, KindFloat, StopMathError},
}

var mathFuncs = func() map[string]*MathFunc {
	m := make(map[string]*MathFunc, len(MathFuncs))
	for i := range MathFuncs {
		m[MathFuncs[i].Name] = &MathFuncs[i]
	}
	return m
}()

// Builtins are the builtins the picker accepts, with their calls:
//
//	abs(x)       int -> int (StopIntOverflow), bool -> int, float -> float
//	min(a, b)    two arguments of one type of int, float, bool, or more of int
//	             or of float -> that type:
//	             b if b < a else a (min_max's order, so NaNs and signed
//	             zeros follow the arguments)
//	max(a, b)    as min: b if b > a else a
//	int(x)       int -> int, bool -> int, float -> int (StopIntConversion),
//	             str, and str and int -> int (StopStr)
//	float(x)     int, bool, float -> float, str -> float (StopStr)
//	str(x)       int, float, bool, None, str -> str
//	repr(x)      as str(x); ascii(x) too
//	format(x)    as str(x); format(x, s), s a str -> str (StopStr)
//	bool(x)      int, float, bool, None, str, list, tuple, dict, set, bytes,
//	             bytearray -> bool
//	range(...)   1 to 3 ints -> range (StopRangeZeroStep with 3), only for GetIter
//	len(xs)      list, tuple, dict, set, str, bytes, bytearray -> int
//	chr(i)       int, bool -> str (StopBuiltinError)
//	ord(c)       str -> int (StopBuiltinError)
//	bytes(x)     int, bytes, bytearray, list, tuple -> bytes (StopStr);
//	             bytearray(x) too, and both without an argument
//	sum(v), sum(v, start)  of an iterable of numbers (StopBuiltinError)
//	min(v), max(v), any(v), all(v), sorted(v)  of an iterable (StopBuiltinError),
//	             min and max with default=, sorted with reverse=
//	             These and sum also of d.keys(), d.values() and d.items(), sum of a range
//	divmod(a, b), pow(a, b), pow(a, b, m), round(x), round(x, n)  numbers
//	isinstance(x, t)  t one of bool, float, int, str -> bool
//	isinstance(x, C)  any data type, a class of the program -> bool (StopMethod)
//	isinstance(x, y), id(x)  of any objects, in a generic call (quickMixed)
//	super()      without arguments, only for super().method(...)
//	list(x), tuple(x), set(x), dict(x)  nothing, or an iterable: a list, a
//	             tuple, a dict, a set, a str, a range, d.keys(), d.values(),
//	             d.items(), or one of the next three; of pairs for a dict
//	enumerate(x, i), zip(x, y, ...)  of iterables, for an iteration
//	reversed(x)  a list or a range, for an iteration
var Builtins = []string{"abs", "all", "any", "ascii", "bool", "bytearray", "bytes", "chr", "dict", "divmod", "enumerate", "float", "format", "id", "int", "isinstance", "len", "list",
	"max", "min", "ord", "pow", "range", "repr", "reversed", "round", "set", "sorted", "str", "sum", "super", "tuple", "zip"}

var builtinNames = func() map[string]bool {
	m := make(map[string]bool, len(Builtins))
	for _, b := range Builtins {
		m[b] = true
	}
	return m
}()
