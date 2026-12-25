package vm

import (
	"math"
	"math/bits"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// evalFastFailed is the pc that evalFast returns when an instruction it
// completed raised: the exception is set and frame.instrPtr is the instruction.
const evalFastFailed = -1

// evalFast runs the instructions whose exact fast paths need no Go call.
// pc is the pending instruction both inside the loop and at entry, matching
// the slow switch's numbering. A return is with pc after the first pending
// instruction evalFast cannot complete; none of that instruction's effects
// have been applied. The driver executes that instruction in full.
//
//go:noinline
func evalFast(ts *ThreadState, frame *_PyInterpreterFrame, pc int, regs []Value) (*_PyInterpreterFrame, int, []Value) {
	if pairStatsEnabled {
		// The driver counts the instruction it executes. Keeping evalFast
		// cold here avoids counting a cold instruction once in each loop.
		return frame, pc + 1, regs
	}
	code := cast[PyCodeObject](frame.fExecutable)
	instrs := code.code
frames:
	// ts, frame, code, instrs and regs are what they are here for the whole loop
	// that follows: an instruction that changes one of them comes back to this
	// label. So only pc is a value that the loop carries, and on amd64, which has
	// not enough registers, the others are stored here and not at each dispatch.
eval:
	for {
		in := instrAt(instrs, pc)
		if framestressBuild && in.Op != bytecode.OpEnterSpecial && framestressCheckReads(ts, code, instrs, regs, pc) {
			return frame, pc + 1, regs
		}
		var slot uint // for insertKey
	dispatch:
		switch in.Op {
		case bytecode.OpNop:
			pc++
			continue

		case bytecode.OpMove:
			regStore(regs, in.A, regLoad(regs, in.B))
			for in.Flags&bytecode.InstrFlagMoveChain != 0 {
				pc++
				in = instrAt(instrs, pc)
				regStore(regs, in.A, regLoad(regs, in.B))
			}
			pc++
			continue

		case bytecode.OpLoadConst:
			regStore(regs, in.A, code.consts[in.B])
			if in.Flags&bytecode.InstrFlagFusedNext != 0 {
				next := instrAt(instrs, pc+1)
				if next.Op == bytecode.OpAdd || next.Op == bytecode.OpSubtract {
					lhs, rhs := regs[next.B], regs[next.C]
					if lhs.isSmallInt() && rhs.isSmallInt() {
						a, b := lhs.smallInt(), rhs.smallInt()
						ok := true
						var z int64
						if next.Op == bytecode.OpAdd {
							z = a + b
							ok = (z > a) == (b > 0)
						} else {
							z = a - b
							ok = (z < a) == (b > 0)
						}
						if ok {
							regs[next.A] = MakeInt(z)
							pc += 2
							continue
						}
					}
				} else {
					lhs, rhs := regs[next.B], regs[next.C]
					if lhs.isSmallInt() && rhs.isSmallInt() {
						a, b := lhs.smallInt(), rhs.smallInt()
						truth, compare := false, true
						switch next.Op {
						case bytecode.OpLt:
							truth = a < b
						case bytecode.OpLe:
							truth = a <= b
						case bytecode.OpEq:
							truth = a == b
						case bytecode.OpNe:
							truth = a != b
						case bytecode.OpGt:
							truth = a > b
						case bytecode.OpGe:
							truth = a >= b
						default:
							compare = false
						}
						if compare {
							res := PyBool_FromLong(truth)
							regs[next.A] = res
							pc++
							if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
								branch := instrAt(instrs, pc+1)
								if truth == (branch.Op == bytecode.OpJumpIfTrue) {
									pc = int(branch.B)
								} else {
									pc += 2
								}
								continue
							}
						}
					}
				}
			}
			pc++
			continue

		case bytecode.OpAddConst, bytecode.OpSubtractConst:
			c := code.consts[in.C&0xffff]
			regStore(regs, in.C>>16, c)
			if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
				a, b := lhs.smallInt(), c.smallInt()
				var z int64
				var ok bool
				if in.Op == bytecode.OpAddConst {
					z = a + b
					ok = (z > a) == (b > 0)
				} else {
					z = a - b
					ok = (z < a) == (b > 0)
				}
				if ok {
					regs[in.A] = MakeInt(z)
					pc += 2
					continue
				}
			}
			pc++
			continue

		case bytecode.OpMultiplyConst:
			c := code.consts[in.C&0xffff]
			regStore(regs, in.C>>16, c)
			lhs := regs[in.B]
			if lhs.O == floatObject && c.O == floatObject {
				regs[in.A] = MakeFloat(lhs.inlineFloat() * c.inlineFloat())
				pc += 2
				continue
			}
			if lhs.isSmallInt() && c.isSmallInt() {
				a, b := lhs.smallInt(), c.smallInt()
				hi, lo := bits.Mul64(absUint64(a), absUint64(b))
				negative := (a < 0) != (b < 0)
				if hi == 0 {
					if lo <= math.MaxInt64 {
						z := int64(lo)
						if negative {
							z = -z
						}
						regs[in.A] = MakeInt(z)
						pc += 2
						continue
					} else if negative && lo == 1<<63 {
						regs[in.A] = MakeInt(math.MinInt64)
						pc += 2
						continue
					}
				}
			}
			pc++
			continue

		case bytecode.OpGetItemConst:
			c := code.consts[in.C&0xffff]
			regStore(regs, in.C>>16, c)
			container := regs[in.B]
			if c.isSmallInt() && Py_TYPE(container) == &PyList_Type {
				lst := asList(container)
				i := int(c.smallInt())
				if i < 0 {
					i += len(lst.ObItem)
				}
				if uint(i) < uint(len(lst.ObItem)) {
					regs[in.A] = lst.ObItem[i]
					pc += 2
					continue
				}
			}
			pc++
			continue

		case bytecode.OpLtConst, bytecode.OpLeConst, bytecode.OpEqConst,
			bytecode.OpNeConst, bytecode.OpGtConst, bytecode.OpGeConst:
			c, lhs := code.consts[in.C&0xffff], regs[in.B]
			if !lhs.isSmallInt() || !c.isSmallInt() {
				regStore(regs, in.C>>16, c)
				pc++
				continue
			}
			// The order is written out here and below: a call from this place
			// would cost every instruction (see OpCallNative).
			order := uint(orderEqual)
			if lhs.smallInt() < c.smallInt() {
				order = orderLess
			}
			if lhs.smallInt() > c.smallInt() {
				order = orderGreater
			}
			truth := compareTruth(in.Op-bytecode.OpLtConst, order)
			// The constant first: the result may have its register.
			constant, result := registerOf(regs, in.C>>16), registerOf(regs, in.A)
			constant.N = c.N
			result.N = 0
			constant.O, result.O = smallIntObject, boolObject(truth)
			if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
				branch := instrAt(instrs, pc+2)
				if truth == (branch.Op == bytecode.OpJumpIfTrue) {
					pc = int(branch.B)
				} else {
					pc += 3
				}
				continue
			}
			pc += 2
			continue

		case bytecode.OpLoadInt:
			regStore(regs, in.A, MakeInt(int64(in.B)))
			pc++
			continue

		case bytecode.OpLoadNone:
			regStore(regs, in.A, Py_None)
			pc++
			continue

		case bytecode.OpLoadNull:
			regStore(regs, in.A, NULL)
			pc++
			continue

		case bytecode.OpLoadCommonConstant:
			regStore(regs, in.A, ts.interp.commonConsts[in.B])
			pc++
			continue

		case bytecode.OpCheckFast:
			value := regLoad(regs, in.A)
			if value.IsNULL() {
				return frame, pc + 1, regs
			}
			// len(code.code), not len(instrs): the length of instrs is then
			// dead in the whole loop, which spares a register and a stack
			// slot across the call of OpCallNative.
			if pc+1 < len(code.code) {
				next := instrAt(instrs, pc+1)
				if next.Op == bytecode.OpMove && int(next.B) == int(in.A) {
					regs[next.A] = value
					pc++
				}
			}
			pc++
			continue

		case bytecode.OpDeleteFast:
			if regs[in.A].IsNULL() {
				return frame, pc + 1, regs
			}
			regs[in.A] = NULL
			pc++
			continue

		case bytecode.OpLoadDeref:
			value := PyCell_GetRef(asCell(regs[in.B]))
			if value.IsNULL() {
				return frame, pc + 1, regs
			}
			regs[in.A] = value
			pc++
			continue

		case bytecode.OpStoreDeref:
			PyCell_SET(asCell(regs[in.B]), regs[in.A])
			pc++
			continue

		case bytecode.OpDeleteDeref:
			cell := asCell(regs[in.A])
			if PyCell_GET(cell).IsNULL() {
				return frame, pc + 1, regs
			}
			PyCell_SET(cell, NULL)
			pc++
			continue

		case bytecode.OpAdd, bytecode.OpSubtract:
			lhs, rhs := regs[in.B], regs[in.C]
			if lhs.O == floatObject && rhs.O == floatObject {
				a, b := lhs.inlineFloat(), rhs.inlineFloat()
				if in.Op == bytecode.OpAdd {
					regs[in.A] = MakeFloat(a + b)
				} else {
					regs[in.A] = MakeFloat(a - b)
				}
				pc++
				continue
			}
			if lhs.isSmallInt() && rhs.isSmallInt() {
				a, b := lhs.smallInt(), rhs.smallInt()
				if in.Op == bytecode.OpAdd {
					if s := a + b; (s > a) == (b > 0) {
						regs[in.A] = MakeInt(s)
						pc++
						continue
					}
				} else if s := a - b; (s < a) == (b > 0) {
					regs[in.A] = MakeInt(s)
					pc++
					continue
				}
			} else {
				// A float and an int: float_add and float_sub.
				var a, b float64
				mixed := false
				if lhs.O == floatObject {
					if rhs.isSmallInt() && exactFloat64Int(rhs.smallInt()) {
						a, b, mixed = lhs.inlineFloat(), float64(rhs.smallInt()), true
					}
				} else if rhs.O == floatObject && lhs.isSmallInt() && exactFloat64Int(lhs.smallInt()) {
					a, b, mixed = float64(lhs.smallInt()), rhs.inlineFloat(), true
				}
				if mixed {
					if in.Op == bytecode.OpAdd {
						regs[in.A] = MakeFloat(a + b)
					} else {
						regs[in.A] = MakeFloat(a - b)
					}
					pc++
					continue
				}
			}

		case bytecode.OpMultiply, bytecode.OpTrueDivide, bytecode.OpFloorDivide,
			bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift, bytecode.OpRshift,
			bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor, bytecode.OpMatrixMultiply,
			bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
			bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide,
			bytecode.OpInplaceRemainder, bytecode.OpInplacePower, bytecode.OpInplaceLshift,
			bytecode.OpInplaceRshift, bytecode.OpInplaceAnd, bytecode.OpInplaceOr,
			bytecode.OpInplaceXor, bytecode.OpInplaceMatrixMultiply:
			lhs, rhs := regs[in.B], regs[in.C]
			base := in.Op
			if base >= bytecode.OpInplaceAdd {
				base -= bytecode.OpInplaceAdd - bytecode.OpAdd
			}
			if lhs.O == floatObject && rhs.O == floatObject {
				a, b := lhs.inlineFloat(), rhs.inlineFloat()
				done := true
				var res Value
				switch base {
				case bytecode.OpAdd:
					res = MakeFloat(a + b)
				case bytecode.OpSubtract:
					res = MakeFloat(a - b)
				case bytecode.OpMultiply:
					res = MakeFloat(a * b)
				case bytecode.OpTrueDivide:
					if b != 0 {
						res = MakeFloat(a / b)
					} else {
						done = false
					}
				default:
					done = false
				}
				if done {
					regs[in.A] = res
					pc++
					continue
				}
			}
			if lhs.isSmallInt() && rhs.isSmallInt() {
				a, b := lhs.smallInt(), rhs.smallInt()
				done := true
				var res Value
				if in.Op == bytecode.OpInplaceAdd {
					if s := a + b; (s > a) == (b > 0) {
						res = MakeInt(s)
					} else {
						done = false
					}
				} else if in.Op == bytecode.OpInplaceSubtract {
					if s := a - b; (s < a) == (b > 0) {
						res = MakeInt(s)
					} else {
						done = false
					}
				} else {
					switch base {
					case bytecode.OpMultiply:
						hi, lo := bits.Mul64(absUint64(a), absUint64(b))
						negative := (a < 0) != (b < 0)
						if hi == 0 {
							if lo <= math.MaxInt64 {
								z := int64(lo)
								if negative {
									z = -z
								}
								res = MakeInt(z)
							} else if negative && lo == 1<<63 {
								res = MakeInt(math.MinInt64)
							} else {
								done = false
							}
						} else {
							done = false
						}
					case bytecode.OpAnd:
						res = MakeInt(a & b)
					case bytecode.OpOr:
						res = MakeInt(a | b)
					case bytecode.OpXor:
						res = MakeInt(a ^ b)
					case bytecode.OpFloorDivide:
						// long_div's floor: the truncated quotient, one less
						// when the division is inexact and the remainder (of
						// the sign of a) and b differ in sign.
						// A zero divisor raises and MinInt64 // -1 is 2**63,
						// both in the general path.
						if b != 0 && (b != -1 || a != math.MinInt64) {
							q := a / b
							if r := a - q*b; r != 0 && (r < 0) != (b < 0) {
								q--
							}
							res = MakeInt(q)
						} else {
							done = false
						}
					case bytecode.OpRemainder:
						// long_mod: the remainder has the sign of the divisor.
						// Go's MinInt64 % -1 is 0, as Python's is.
						if b != 0 {
							r := a % b
							if r != 0 && (r < 0) != (b < 0) {
								r += b
							}
							res = MakeInt(r)
						} else {
							done = false
						}
					case bytecode.OpTrueDivide:
						// long_true_divide converts operands below 2**53 to
						// doubles and divides once, and is correctly rounded
						// for the others: with both at most 2**53 in magnitude
						// the conversions are exact and the one IEEE division is
						// the correctly rounded quotient, with its sign (0 / -1
						// is -0.0 in both). A zero divisor raises in the general
						// path.
						if b != 0 && exactFloat64Int(a) && exactFloat64Int(b) {
							res = MakeFloat(float64(a) / float64(b))
						} else {
							done = false
						}
					default:
						done = false
					}
				}
				if done {
					regs[in.A] = res
					pc++
					continue
				}
			} else {
				// A float and an int: float_add, float_sub, float_mul and
				// float_div, whose zero divisor raises in the general path.
				var a, b float64
				mixed := false
				if lhs.O == floatObject {
					if rhs.isSmallInt() && exactFloat64Int(rhs.smallInt()) {
						a, b, mixed = lhs.inlineFloat(), float64(rhs.smallInt()), true
					}
				} else if rhs.O == floatObject && lhs.isSmallInt() && exactFloat64Int(lhs.smallInt()) {
					a, b, mixed = float64(lhs.smallInt()), rhs.inlineFloat(), true
				}
				if mixed {
					done := true
					var res Value
					switch base {
					case bytecode.OpAdd:
						res = MakeFloat(a + b)
					case bytecode.OpSubtract:
						res = MakeFloat(a - b)
					case bytecode.OpMultiply:
						res = MakeFloat(a * b)
					case bytecode.OpTrueDivide:
						if b != 0 {
							res = MakeFloat(a / b)
						} else {
							done = false
						}
					default:
						done = false
					}
					if done {
						regs[in.A] = res
						pc++
						continue
					}
				}
			}

		case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe:
			lhs, rhs := regs[in.B], regs[in.C]
			truth := false
			fast := true
			if lhs.isSmallInt() && rhs.isSmallInt() {
				order := uint(orderEqual)
				if lhs.smallInt() < rhs.smallInt() {
					order = orderLess
				}
				if lhs.smallInt() > rhs.smallInt() {
					order = orderGreater
				}
				truth = compareTruth(in.Op-bytecode.OpLt, order)
			} else if lhs.O == floatObject && rhs.O == floatObject {
				a, b := lhs.inlineFloat(), rhs.inlineFloat()
				order := uint(orderNone)
				if a < b {
					order = orderLess
				}
				if a == b {
					order = orderEqual
				}
				if a > b {
					order = orderGreater
				}
				truth = compareTruth(in.Op-bytecode.OpLt, order)
			} else if lhs.O.ObType == &PyUnicode_Type && rhs.O.ObType == &PyUnicode_Type && (in.Op == bytecode.OpEq || in.Op == bytecode.OpNe) {
				// COMPARE_OP_STR: two exact strs. The same object is equal;
				// strs of another kind or length, or whose computed hashes
				// differ, are not. The comparison of the bytes is a call,
				// which the driver makes (PyUnicode_RichCompare).
				a, b := (*StrObject)(unsafe.Pointer(lhs.O)), (*StrObject)(unsafe.Pointer(rhs.O))
				switch {
				case a == b || len(a.data) == 0 && a.kind == b.kind && len(b.data) == 0:
					truth = in.Op == bytecode.OpEq
				case a.kind != b.kind || len(a.data) != len(b.data) || a.hash != b.hash && a.hash != -1 && b.hash != -1:
					truth = in.Op == bytecode.OpNe
				case len(a.data) <= 16:
					// the bytes, without a call: two loads that overlap (a
					// single byte for one)
					n := len(a.data)
					pa, pb := unsafe.Pointer(unsafe.StringData(a.data)), unsafe.Pointer(unsafe.StringData(b.data))
					var eq bool
					switch {
					case n >= 8:
						eq = *(*uint64)(pa) == *(*uint64)(pb) && *(*uint64)(unsafe.Add(pa, n-8)) == *(*uint64)(unsafe.Add(pb, n-8))
					case n >= 4:
						eq = *(*uint32)(pa) == *(*uint32)(pb) && *(*uint32)(unsafe.Add(pa, n-4)) == *(*uint32)(unsafe.Add(pb, n-4))
					case n >= 2:
						eq = *(*uint16)(pa) == *(*uint16)(pb) && *(*uint16)(unsafe.Add(pa, n-2)) == *(*uint16)(unsafe.Add(pb, n-2))
					default:
						eq = *(*byte)(pa) == *(*byte)(pb)
					}
					truth = eq == (in.Op == bytecode.OpEq)
				default:
					fast = false
				}
			} else if (in.Op == bytecode.OpEq || in.Op == bytecode.OpNe) &&
				(slotIs(&lhs.O.ObType.TpRichcompare, object_richcompare) || lhs.O == &_Py_NoneStruct) &&
				(slotIs(&rhs.O.ObType.TpRichcompare, object_richcompare) || rhs.O == &_Py_NoneStruct) {
				// Two instances of classes without an __eq__ or __ne__ of
				// their own, or None: object_richcompare answers
				// NotImplemented for two different objects, in both orders,
				// and do_richcompare then compares by identity.
				truth = Is(lhs, rhs) == (in.Op == bytecode.OpEq)
			} else {
				fast = false
			}
			if fast {
				regs[in.A] = Value{O: boolObject(truth)}
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
					next := instrAt(instrs, pc+1)
					if truth == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}
				pc++
				continue
			}

		case bytecode.OpLtIntJump:
			// Two ints and the jump after the comparison (bytecode.OpLtIntJump).
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpLt
				continue
			}
			if a.smallInt() < b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpLeIntJump:
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpLe
				continue
			}
			if a.smallInt() <= b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpEqIntJump:
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpEq
				continue
			}
			if a.smallInt() == b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpNeIntJump:
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpNe
				continue
			}
			if a.smallInt() != b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpGtIntJump:
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpGt
				continue
			}
			if a.smallInt() > b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpGeIntJump:
			a, b := registerOf(regs, in.B), registerOf(regs, in.C)
			if a.O != smallIntObject || b.O != smallIntObject {
				in.Op = bytecode.OpGe
				continue
			}
			if a.smallInt() >= b.smallInt() {
				goto compareTrue
			}
			goto compareFalse

		case bytecode.OpLtConstIntJump:
			// The same with a constant, for the three instructions.
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpLtConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() < c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpLeConstIntJump:
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpLeConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() <= c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpEqConstIntJump:
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpEqConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() == c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpNeConstIntJump:
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpNeConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() != c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpGtConstIntJump:
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpGtConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() > c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpGeConstIntJump:
			a, c := registerOf(regs, in.B), constOf(code, in.C&0xffff)
			if a.O != smallIntObject || c.O != smallIntObject {
				in.Op = bytecode.OpGeConst
				continue
			}
			registerOf(regs, in.C>>16).N = c.N
			if a.smallInt() >= c.smallInt() {
				goto compareConstTrue
			}
			goto compareConstFalse

		case bytecode.OpIs, bytecode.OpIsNot:
			res := PyBool_FromLong(Is(regs[in.B], regs[in.C]) != (in.Op == bytecode.OpIsNot))
			regs[in.A] = res
			if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
				next := instrAt(instrs, pc+1)
				if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
					pc = int(next.B)
				} else {
					pc += 2
				}
				continue
			}
			pc++
			continue

		case bytecode.OpJump:
			pc = int(in.A)
			continue

		case bytecode.OpJumpBackward:
			if ts.evalBreaker() {
				// orochi: the step of the budget of the Run (steps.go) is
				// taken here when it is all the work that is pending and
				// the budget has room for it; the driver takes the others.
				if uint32(ts.evalBreakerBits.Load()) != _PY_STEPS_BIT || ts.steps >= ts.stepsLimit {
					return frame, pc + 1, regs
				}
				ts.steps++
			}
			pc = int(in.A)
			continue

		case bytecode.OpJumpIfTrue:
			cond := registerOf(regs, in.A)
			if cond.O == &_Py_TrueStruct.Object {
				pc = int(in.B)
				continue
			}
			if cond.O == &_Py_FalseStruct.Object || cond.O == &_Py_NoneStruct {
				pc++
				continue
			}
			if cond.O != smallIntObject {
				goto jumpOnValue
			}
			if cond.N != 0 {
				pc = int(in.B)
				continue
			}
			pc++
			continue

		case bytecode.OpJumpIfFalse:
			cond := registerOf(regs, in.A)
			if cond.O == &_Py_TrueStruct.Object {
				pc++
				continue
			}
			if cond.O == &_Py_FalseStruct.Object || cond.O == &_Py_NoneStruct {
				pc = int(in.B)
				continue
			}
			if cond.O != smallIntObject {
				goto jumpOnValue
			}
			if cond.N != 0 {
				pc++
				continue
			}
			pc = int(in.B)
			continue

		case bytecode.OpJumpIfNone:
			if registerOf(regs, in.A).O == &_Py_NoneStruct {
				pc = int(in.B)
				continue
			}
			pc++
			continue

		case bytecode.OpJumpIfNotNone:
			if registerOf(regs, in.A).O == &_Py_NoneStruct {
				pc++
				continue
			}
			pc = int(in.B)
			continue

		case bytecode.OpGetItem:
			container, key := regs[in.B], regs[in.C]
			if key.isSmallInt() {
				if Py_TYPE(container) == &PyList_Type {
					lst := asList(container)
					i := int(key.smallInt())
					if i < 0 {
						i += len(lst.ObItem)
					}
					if uint(i) < uint(len(lst.ObItem)) {
						regs[in.A] = lst.ObItem[i]
						pc++
						continue
					}
				} else if Py_TYPE(container) == &PyTuple_Type {
					tup := asTuple(container)
					i := int(key.smallInt())
					if i < 0 {
						i += len(tup.ObItem)
					}
					if uint(i) < uint(len(tup.ObItem)) {
						regs[in.A] = tup.ObItem[i]
						pc++
						continue
					}
				} else if Py_TYPE(container) == &PyUnicode_Type {
					// BINARY_OP_SUBSCR_STR_INT, for the Latin-1 characters
					// (CPython's: the ASCII ones). PyUnicode_READ, written
					// out as FOR_ITER's does.
					seq := asStr(container)
					i := int(key.smallInt())
					if n := PyUnicode_GET_LENGTH(seq); i < 0 {
						i += n
					}
					if uint(i) < uint(PyUnicode_GET_LENGTH(seq)) {
						var chr rune
						switch data := unsafe.Pointer(unsafe.StringData(seq.data)); seq.kind {
						case PyUnicode_1BYTE_KIND:
							chr = rune(*(*uint8)(unsafe.Add(data, i)))
						case PyUnicode_2BYTE_KIND:
							chr = rune(*(*uint16)(unsafe.Add(data, 2*i)))
						default:
							chr = rune(*(*uint32)(unsafe.Add(data, 4*i)))
						}
						if uint32(chr) < 256 {
							regs[in.A] = latin1[chr].value()
							pc++
							continue
						}
					}
				} else if Py_TYPE(container) == &PyBytes_Type {
					b := PyBytes_AS_STRING(container)
					i := int(key.smallInt())
					if i < 0 {
						i += len(b)
					}
					if uint(i) < uint(len(b)) {
						regs[in.A] = MakeInt(int64(b[i]))
						pc++
						continue
					}
				} else if tp := Py_TYPE(container); tp.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 || tp == &PyFrozenDict_Type {
					// BINARY_OP_SUBSCR_DICT for a non-negative int, whose hash
					// is its value, in a table of mixed keys of up to 128
					// slots: dictProbeIndices without the calls. A miss, a key
					// of the same hash that is not an int, and every other
					// table or key are the driver's. A dict subclass whose
					// mp_subscript is dict's (defaultdict, OrderedDict,
					// Counter) returns what the dict holds, as dict_subscript
					// does for it; only a miss calls its __missing__. (The
					// slot is tested by itself: in a condition with &&, Go
					// makes its result a value and tests that.)
					if !slotIs(&tp.MpSubscript, dict_subscript) {
						goto item
					}
					dk := asDict(container).maKeys
					if dk.dkKind == DICT_KEYS_GENERAL && dk.dkLog2Size < 8 && key.N < _PyHASH_MODULUS {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(key.N)&mask, uint(key.N)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := generalEntryAt(ents, ix)
								if ep.meKey == smallIntObject {
									if ep.meHash == key.N {
										regs[in.A] = ep.meValue
										pc++
										continue eval
									}
								} else if ep.meHash == key.N || ep.meKey == floatObject {
									break
								}
							} else if ix == DKIX_EMPTY {
								break
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				} else if slotIs(&tp.MpSubscript, array_subscr) {
					// array_subscr for numbers of up to 64 bits, but not
					// for the unsigned of 64; the others are the driver's.
					ap := (*arrayobject)(unsafe.Pointer(container.O))
					i := int(key.smallInt())
					if i < 0 {
						i += ap.ob_size
					}
					if uint(i) < uint(ap.ob_size) {
						data := unsafe.Pointer(unsafe.SliceData(ap.ob_item))
						switch ap.ob_descr.typecode[0] {
						case 'd':
							regs[in.A] = MakeFloat(*(*float64)(unsafe.Add(data, 8*i)))
						case 'q', 'l':
							if array_SIZEOF_LONG != 8 {
								break dispatch
							}
							regs[in.A] = MakeInt(*(*int64)(unsafe.Add(data, 8*i)))
						case 'i':
							regs[in.A] = MakeInt(int64(*(*int32)(unsafe.Add(data, 4*i))))
						case 'B':
							regs[in.A] = MakeInt(int64(*(*uint8)(unsafe.Add(data, i))))
						case 'b':
							regs[in.A] = MakeInt(int64(*(*int8)(unsafe.Add(data, i))))
						case 'h':
							regs[in.A] = MakeInt(int64(*(*int16)(unsafe.Add(data, 2*i))))
						case 'H':
							regs[in.A] = MakeInt(int64(*(*uint16)(unsafe.Add(data, 2*i))))
						case 'I':
							regs[in.A] = MakeInt(int64(*(*uint32)(unsafe.Add(data, 4*i))))
						case 'f':
							regs[in.A] = MakeFloat(float64(*(*float32)(unsafe.Add(data, 4*i))))
						default:
							break dispatch
						}
						pc++
						continue
					}
				}
			} else if tp := Py_TYPE(container); key.O.ObType == &PyUnicode_Type && (tp.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 || tp == &PyFrozenDict_Type) {
				// BINARY_OP_SUBSCR_DICT for a str, in a table of str keys of
				// up to 128 slots: unicodekeys_lookup_unicode without the
				// calls, which compares the text of a key of the same hash
				// itself when it is short (a call of memequal would cost every
				// instruction its registers). A miss, a long key and every
				// other table are the driver's, and so is a str with no hash
				// yet: no key of a table has the hash -1, so the probe ends at
				// an empty slot. A dict subclass is probed as the int key's
				// case says.
				if !slotIs(&tp.MpSubscript, dict_subscript) {
					goto item
				}
				dk := asDict(container).maKeys
				if ks := asStr(key); dk.dkKind == DICT_KEYS_UNICODE && dk.dkLog2Size < 8 {
					indices, ents := dk.dkIndices, dk.dkEntries
					mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
					i, perturb := uint(ks.hash)&mask, uint(ks.hash)
					for {
						ix := int(*(*int8)(unsafe.Add(indices, i)))
						if ix >= 0 {
							ep := unicodeEntryAt(ents, ix)
							if ep.meKey == key.O {
								regs[in.A] = ep.meValue
								pc++
								continue eval
							}
							if es := ep.str(); es.hash == ks.hash && es.kind == ks.kind && len(es.data) == len(ks.data) {
								n := len(ks.data)
								if n > 32 {
									break
								}
								k := 0
								for k < n && es.data[k] == ks.data[k] {
									k++
								}
								if k == n {
									regs[in.A] = ep.meValue
									pc++
									continue eval
								}
							}
						} else if ix == DKIX_EMPTY {
							break
						}
						perturb >>= PERTURB_SHIFT
						i = mask & (i*5 + perturb + 1)
					}
				}
			}
		item:
			// BINARY_OP_SUBSCR_GETITEM
			if m := Py_TYPE(container).methods; m != nil && m.item != nil {
				goto enterMethod
			}

		case bytecode.OpStoreItem:
			container, key, value := regs[in.A], regs[in.B], regs[in.C]
			if key.isSmallInt() && Py_TYPE(container) == &PyList_Type {
				lst := asList(container)
				i := int(key.smallInt())
				if i < 0 {
					i += len(lst.ObItem)
				}
				if uint(i) < uint(len(lst.ObItem)) {
					lst.ObItem[i] = value
					pc++
					continue
				}
			} else if tp := Py_TYPE(container); tp.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 {
				// STORE_SUBSCR_DICT: insertdict replaces the value or adds a
				// new key (insertKey; the driver's when the table must grow).
				// The key is found as BINARY_OP_SUBSCR_DICT finds it, for an
				// int in a table of mixed keys and a str in a table of str
				// keys, of up to 128 slots. A dict subclass whose
				// mp_ass_subscript is dict's (defaultdict, or a class that
				// defines neither __setitem__ nor __delitem__) stores as
				// dict_ass_sub does for it.
				// orochi: the dict of a type changes through insertdict
				// (typeDictWrite).
				mp := asDict(container)
				if !slotIs(&tp.MpAssSubscript, dict_ass_sub) || mp.maOwner != nil {
					break
				}
				// A lazy import object over an entry of a watched dict
				// invalidates its caches (dictLazyStoreMustInvalidate): the
				// driver's.
				if mp.maVersion&dictLazyWatch != 0 && Py_TYPE(value) == lazyImportType {
					break
				}
				dk := mp.maKeys
				if key.O == smallIntObject {
					if dk.dkKind == DICT_KEYS_GENERAL && dk.dkLog2Size < 8 && key.N < _PyHASH_MODULUS {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(key.N)&mask, uint(key.N)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := generalEntryAt(ents, ix)
								if ep.meKey == smallIntObject {
									if ep.meHash == key.N {
										ep.meValue = value
										pc++
										continue eval
									}
								} else if ep.meHash == key.N || ep.meKey == floatObject {
									break
								}
							} else if ix == DKIX_EMPTY {
								slot = i
								goto insertKey
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				} else if key.O.ObType == &PyUnicode_Type {
					if ks := asStr(key); dk.dkKind == DICT_KEYS_UNICODE && dk.dkLog2Size < 8 {
						// Pointers in place of the strings: the loops have no
						// registers left for the lengths. The slots are
						// 1<<dkLog2Size, and an index that is not negative is
						// that of an entry.
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<dk.dkLog2Size - 1
						i, perturb := uint(ks.hash)&mask, uint(ks.hash)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := unicodeEntryAt(ents, ix)
								if ep.meKey == key.O {
									ep.meValue = value
									pc++
									continue eval
								}
								if es := ep.str(); es.hash == ks.hash && es.kind == ks.kind && len(es.data) == len(ks.data) {
									n := len(ks.data)
									if n > 32 {
										break
									}
									a, b := unsafe.Pointer(unsafe.StringData(ks.data)), unsafe.Pointer(unsafe.StringData(es.data))
									k := 0
									for k < n && *(*byte)(unsafe.Add(a, k)) == *(*byte)(unsafe.Add(b, k)) {
										k++
									}
									if k == n {
										ep.meValue = value
										pc++
										continue eval
									}
								}
							} else if ix == DKIX_EMPTY {
								slot = i
								goto insertKey
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				}
			} else if key.O == smallIntObject && value.O == floatObject && slotIs(&tp.MpAssSubscript, array_ass_subscr) {
				// A float in an array of doubles.
				ap := (*arrayobject)(unsafe.Pointer(container.O))
				i := int(key.smallInt())
				if i < 0 {
					i += ap.ob_size
				}
				if uint(i) < uint(ap.ob_size) && ap.ob_descr.typecode[0] == 'd' {
					*(*float64)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(ap.ob_item)), 8*i)) = value.inlineFloat()
					pc++
					continue
				}
			} else if key.O == smallIntObject && value.O == smallIntObject {
				i := int(key.smallInt())
				if slotIs(&tp.MpAssSubscript, bytearray_ass_subscript) {
					b := (*PyByteArrayObject)(unsafe.Pointer(container.O))
					if i < 0 {
						i += b.ob_size
					}
					// A bytearray may have no memory of its own: ob_bytes is nil then.
					if data := unsafe.Pointer(unsafe.SliceData(b.ob_bytes)); data != nil && uint(i) < uint(b.ob_size) && value.N <= 255 {
						*(*byte)(unsafe.Add(data, b.ob_start+i)) = byte(value.N)
						pc++
						continue
					}
				} else if slotIs(&tp.MpAssSubscript, array_ass_subscr) {
					ap := (*arrayobject)(unsafe.Pointer(container.O))
					if i < 0 {
						i += ap.ob_size
					}
					if uint(i) < uint(ap.ob_size) {
						data := unsafe.Pointer(unsafe.SliceData(ap.ob_item))
						switch n := value.smallInt(); ap.ob_descr.typecode[0] {
						case 'q', 'l':
							if array_SIZEOF_LONG != 8 {
								break dispatch
							}
							*(*int64)(unsafe.Add(data, 8*i)) = n
						case 'i':
							if n != int64(int32(n)) {
								break dispatch
							}
							*(*int32)(unsafe.Add(data, 4*i)) = int32(n)
						case 'B':
							if uint64(n) > 255 {
								break dispatch
							}
							*(*uint8)(unsafe.Add(data, i)) = uint8(n)
						default:
							break dispatch
						}
						pc++
						continue
					}
				}
			}

		case bytecode.OpMapAdd:
			// The dict of a comprehension, with the loops of STORE_SUBSCR_DICT.
			container, key, value := regs[in.A], regs[in.B], regs[in.C]
			if container.O.ObType == &PyDict_Type {
				mp := asDict(container)
				if mp.maOwner != nil || mp.maVersion&dictLazyWatch != 0 {
					break
				}
				dk := mp.maKeys
				if key.O == smallIntObject {
					if dk.dkKind == DICT_KEYS_GENERAL && dk.dkLog2Size < 8 && key.N < _PyHASH_MODULUS {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(key.N)&mask, uint(key.N)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := generalEntryAt(ents, ix)
								if ep.meKey == smallIntObject {
									if ep.meHash == key.N {
										ep.meValue = value
										pc++
										continue eval
									}
								} else if ep.meHash == key.N || ep.meKey == floatObject {
									break
								}
							} else if ix == DKIX_EMPTY {
								slot = i
								goto insertKey
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				} else if key.O.ObType == &PyUnicode_Type {
					if ks := asStr(key); dk.dkKind == DICT_KEYS_UNICODE && dk.dkLog2Size < 8 {
						// Pointers in place of the strings: the loops have no
						// registers left for the lengths. The slots are
						// 1<<dkLog2Size, and an index that is not negative is
						// that of an entry.
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<dk.dkLog2Size - 1
						i, perturb := uint(ks.hash)&mask, uint(ks.hash)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := unicodeEntryAt(ents, ix)
								if ep.meKey == key.O {
									ep.meValue = value
									pc++
									continue eval
								}
								if es := ep.str(); es.hash == ks.hash && es.kind == ks.kind && len(es.data) == len(ks.data) {
									n := len(ks.data)
									if n > 32 {
										break
									}
									a, b := unsafe.Pointer(unsafe.StringData(ks.data)), unsafe.Pointer(unsafe.StringData(es.data))
									k := 0
									for k < n && *(*byte)(unsafe.Add(a, k)) == *(*byte)(unsafe.Add(b, k)) {
										k++
									}
									if k == n {
										ep.meValue = value
										pc++
										continue eval
									}
								}
							} else if ix == DKIX_EMPTY {
								slot = i
								goto insertKey
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				}
			}

		case bytecode.OpIn, bytecode.OpNotIn:
			// CONTAINS_OP_DICT and CONTAINS_OP_SET for an int or a str of
			// known hash, with the probes of BINARY_OP_SUBSCR_DICT and of
			// set_lookkey, which run no Python code: found, or an unused
			// entry, decides. The driver decides on any key whose comparison
			// needs a call, and on every other container and key.
			key, container := regs[in.B], regs[in.C]
			if tp := Py_TYPE(container); tp.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 || tp == &PyFrozenDict_Type {
				// A dict subclass whose sq_contains is dict's (defaultdict,
				// OrderedDict) answers as PyDict_Contains does for it.
				if !slotIs(&tp.SqContains, PyDict_Contains) {
					break
				}
				dk := asDict(container).maKeys
				if key.O == smallIntObject {
					if dk.dkKind == DICT_KEYS_GENERAL && dk.dkLog2Size < 8 && key.N < _PyHASH_MODULUS {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(key.N)&mask, uint(key.N)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := generalEntryAt(ents, ix)
								if ep.meKey == smallIntObject {
									if ep.meHash == key.N {
										regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
										pc++
										continue eval
									}
								} else if ep.meHash == key.N || ep.meKey == floatObject {
									break
								}
							} else if ix == DKIX_EMPTY {
								regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpNotIn)
								pc++
								continue eval
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				} else if key.O.ObType == &PyUnicode_Type {
					if ks := asStr(key); dk.dkKind == DICT_KEYS_UNICODE && dk.dkLog2Size < 8 && ks.hash != -1 {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(ks.hash)&mask, uint(ks.hash)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix >= 0 {
								ep := unicodeEntryAt(ents, ix)
								if ep.meKey == key.O {
									regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
									pc++
									continue eval
								}
								if es := ep.str(); es.hash == ks.hash && es.kind == ks.kind && len(es.data) == len(ks.data) {
									n := len(ks.data)
									if n > 32 {
										break
									}
									k := 0
									for k < n && es.data[k] == ks.data[k] {
										k++
									}
									if k == n {
										regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
										pc++
										continue eval
									}
								}
							} else if ix == DKIX_EMPTY {
								regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpNotIn)
								pc++
								continue eval
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				}
			} else if tp := Py_TYPE(container); tp == &PySet_Type || tp == &PyFrozenSet_Type {
				so := asSet(container)
				var hash uint64
				ok := false
				if key.O == smallIntObject {
					hash, ok = key.N, key.N < _PyHASH_MODULUS
				}
				if ok {
					table := so.table
					mask := uint64(so.mask)
					i, perturb := hash&mask, hash
					for {
						j, probes := i, 0
						if i+LINEAR_PROBES <= mask {
							probes = LINEAR_PROBES
						}
						for {
							e := &table[j]
							if e.key.IsNULL() {
								regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpNotIn)
								pc++
								continue eval
							}
							if e.key.O == smallIntObject {
								if e.key.N == key.N {
									regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
									pc++
									continue eval
								}
							} else if e.key.N == key.N || e.key.O == floatObject {
								// Another key of the same hash, or one whose
								// hash is not at hand (tableKey).
								break dispatch
							}
							if probes == 0 {
								break
							}
							probes--
							j++
						}
						perturb >>= PERTURB_SHIFT
						i = (i*5 + 1 + perturb) & mask
					}
				}
				if ktp := key.O.ObType; ktp == &PyUnicode_Type {
					hash = uint64(asStr(key).hash)
				} else if slotIs(&ktp.TpHash, PyObject_GenericHash) && slotIs(&ktp.TpRichcompare, object_richcompare) {
					// _Py_HashPointer
					hash = bits.RotateLeft64(uint64(uintptr(unsafe.Pointer(key.O))), -4)
				} else {
					break
				}
				if hash == math.MaxUint64 {
					break
				}
				// Such a key is equal to no int and no float, whose hashes may
				// not be at hand, and comparing them runs no Python code. The
				// loop keeps few values: more of them than the registers hold
				// would be stored for every change of the frame.
				table, mask := unsafe.Pointer(unsafe.SliceData(so.table)), uint64(so.mask)
				i, perturb := hash&mask, hash
				for {
					j, last := i, i
					if i+LINEAR_PROBES <= mask {
						last = i + LINEAR_PROBES
					}
					for ; j <= last; j++ {
						e := (*setentry)(unsafe.Add(table, j*uint64(unsafe.Sizeof(setentry{}))))
						if e.key.O == key.O {
							if e.key.N != hash {
								// The hash of the key has changed since it was
								// added: a frozenset has it, a set need not.
								break dispatch
							}
							regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
							pc++
							continue eval
						}
						if e.key.O == nil {
							regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpNotIn)
							pc++
							continue eval
						}
						if e.key.N == hash {
							if key.O.ObType != &PyUnicode_Type || e.key.O.ObType != &PyUnicode_Type {
								break dispatch
							}
							// unicode_eq, as for a dict
							if ks, es := asStr(key), e.key.str(); es.kind == ks.kind && len(es.data) == len(ks.data) {
								n := len(ks.data)
								if n > 32 {
									break dispatch
								}
								a, b := unsafe.Pointer(unsafe.StringData(ks.data)), unsafe.Pointer(unsafe.StringData(es.data))
								k := 0
								for k < n && *(*byte)(unsafe.Add(a, k)) == *(*byte)(unsafe.Add(b, k)) {
									k++
								}
								if k == n {
									regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
									pc++
									continue eval
								}
							}
						}
					}
					perturb >>= PERTURB_SHIFT
					i = (i*5 + 1 + perturb) & mask
				}
			} else if tp == &PyList_Type || tp == &PyTuple_Type {
				// list_contains and tuple_contains for a few items whose
				// comparison with the key runs no Python code and needs no
				// call: the key itself, or one that is surely different. An
				// int, a str or an instance that compares by identity
				// (object_richcompare) is never equal to one of another of
				// these kinds, or to None.
				var items []Value
				if tp == &PyList_Type {
					items = asList(container).ObItem
				} else {
					items = asTuple(container).ObItem
				}
				str := key.O.ObType == &PyUnicode_Type
				identity := slotIs(&key.O.ObType.TpRichcompare, object_richcompare) || key.O == &_Py_NoneStruct
				if len(items) > 32 || !str && !identity && key.O != smallIntObject {
					break
				}
				for i := range items {
					item := &items[i]
					if item.O == key.O && item.N == key.N {
						regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpIn)
						pc++
						continue eval
					}
					if item.O == smallIntObject || item.O == &_Py_NoneStruct {
						continue
					}
					if item.O.ObType == &PyUnicode_Type {
						if !str {
							continue
						}
						a, b := asStr(key), asStr(*item)
						if a.kind != b.kind || len(a.data) != len(b.data) || a.hash != b.hash && a.hash != -1 && b.hash != -1 {
							continue
						}
						break dispatch
					}
					if !slotIs(&item.O.ObType.TpRichcompare, object_richcompare) {
						break dispatch
					}
				}
				regs[in.A] = PyBool_FromLong(in.Op == bytecode.OpNotIn)
				pc++
				continue
			}

		case bytecode.OpSetAdd:
			// set_add_entry_takeref of an int or a str of known hash while the
			// table needs no resize. Another key of the same hash, a float,
			// whose hash is not at hand (tableKey), and a deleted entry (whose N
			// is that of dummy) are the driver's.
			container, key := regs[in.A], regs[in.B]
			if container.O.ObType == &PySet_Type {
				so := asSet(container)
				var hash uint64
				if key.O == smallIntObject {
					if hash = key.N; hash >= _PyHASH_MODULUS {
						break
					}
				} else if key.O.ObType == &PyUnicode_Type {
					if hash = uint64(asStr(key).hash); hash == math.MaxUint64 {
						break
					}
				} else {
					break
				}
				table, mask := unsafe.Pointer(unsafe.SliceData(so.table)), uint64(so.mask)
				i, perturb := hash&mask, hash
				for {
					j, last := i, i
					if i+LINEAR_PROBES <= mask {
						last = i + LINEAR_PROBES
					}
					for ; j <= last; j++ {
						e := (*setentry)(unsafe.Add(table, j*uint64(unsafe.Sizeof(setentry{}))))
						if e.key.O == nil {
							if uint64(so.fill+1)*5 >= mask*3 {
								break dispatch
							}
							so.fill++
							so.used++
							e.key = tableKey{N: hash, O: key.O}
							pc++
							continue eval
						}
						if e.key.N == hash {
							if e.key.O != key.O {
								break dispatch
							}
							pc++
							continue eval
						}
						if e.key.O == floatObject || e.key.N == math.MaxUint64 {
							break dispatch
						}
					}
					perturb >>= PERTURB_SHIFT
					i = (i*5 + 1 + perturb) & mask
				}
			}

		case bytecode.OpForIterRange:
			// FOR_ITER_RANGE.
			iter := regLoad(regs, in.B).O
			if iter.ObType == &PyRangeIter_Type {
				it := (*_PyRangeIterObject)(unsafe.Pointer(iter))
				if it.len <= 0 {
					pc = int(in.C)
					continue
				}
				next := it.start
				it.start = next + it.step
				it.len--
				regStore(regs, in.A, MakeInt(next))
				pc++
				continue
			}

		case bytecode.OpForIterList:
			// FOR_ITER_LIST. The list may have changed since the last step.
			iter := regLoad(regs, in.B).O
			if iter.ObType == &PyListIter_Type {
				it := (*_PyListIterObject)(unsafe.Pointer(iter))
				seq, index := it.itSeq, it.itIndex
				if seq == nil {
					pc = int(in.C)
					continue
				}
				if uint(index) >= uint(len(seq.ObItem)) {
					it.itIndex = -1
					it.itSeq = nil
					pc = int(in.C)
					continue
				}
				next := seq.ObItem[index]
				it.itIndex = index + 1
				regStore(regs, in.A, next)
				pc++
				continue
			}

		case bytecode.OpForIterTuple:
			// FOR_ITER_TUPLE.
			iter := regLoad(regs, in.B).O
			if iter.ObType == &PyTupleIter_Type {
				it := (*_PyTupleIterObject)(unsafe.Pointer(iter))
				seq, index := it.itSeq, it.itIndex
				if seq == nil {
					pc = int(in.C)
					continue
				}
				if uint(index) >= uint(len(seq.ObItem)) {
					it.itSeq = nil
					pc = int(in.C)
					continue
				}
				next := seq.ObItem[index]
				it.itIndex = index + 1
				regStore(regs, in.A, next)
				pc++
				continue
			}

		case bytecode.OpForIterEnumerate:
			// enum_next over a list, a tuple or a range, without the tuple of
			// its result: forIterUnpack.
			// The loop that ends has written no register, nor has the step that
			// the driver takes: code from marshal may read them there.
			iter, un := regLoad(regs, in.B).O, instrAt(instrs, pc+1)
			if iter.ObType == &PyEnum_Type && un.C == 2 {
				en := (*enumobject)(unsafe.Pointer(iter))
				if index := en.en_index; index != math.MaxInt {
					inner := en.en_sit.O
					var item Value
					switch inner.ObType {
					case &PyListIter_Type:
						it := (*_PyListIterObject)(unsafe.Pointer(inner))
						if seq, i := it.itSeq, it.itIndex; seq != nil {
							if uint(i) < uint(len(seq.ObItem)) {
								item = seq.ObItem[i]
								it.itIndex = i + 1
							} else {
								it.itIndex = -1
								it.itSeq = nil
							}
						}
					case &PyTupleIter_Type:
						it := (*_PyTupleIterObject)(unsafe.Pointer(inner))
						if seq, i := it.itSeq, it.itIndex; seq != nil {
							if uint(i) < uint(len(seq.ObItem)) {
								item = seq.ObItem[i]
								it.itIndex = i + 1
							} else {
								it.itSeq = nil
							}
						}
					case &PyRangeIter_Type:
						it := (*_PyRangeIterObject)(unsafe.Pointer(inner))
						if it.len > 0 {
							item = MakeInt(it.start)
							it.start += it.step
							it.len--
						}
					default:
						return frame, pc + 1, regs
					}
					if item.O == nil {
						pc = int(in.C)
						continue
					}
					en.en_index = index + 1
					// None for the register of the item where the unpacking does
					// not write over it (bytecode's forIterUnpacks), before the
					// items, as it can be the second one's.
					if in.A != un.A {
						regStore(regs, in.A, Value{O: &_Py_NoneStruct})
					}
					first, second := registerOf(regs, un.A), registerOf(regs, un.A+1)
					first.N, second.N = uint64(index), item.N
					first.O, second.O = smallIntObject, item.O
					pc += 2
					continue
				}
			}

		case bytecode.OpForIterZip:
			// zip_next over up to maxForIterZip lists, tuples and ranges, without
			// the tuple of its result: forIterUnpack. The items wait in a, b and c
			// until all are in hand, as the loop that ends with a later one has
			// written no register.
			iter, un := regLoad(regs, in.B).O, instrAt(instrs, pc+1)
			if iter.ObType == &PyZip_Type {
				lz := (*zipobject)(unsafe.Pointer(iter))
				if its := (*TupleObject)(unsafe.Pointer(lz.ittuple.O)).ObItem; len(its) == int(un.C) && uint(len(its)-1) < maxForIterZip {
					// A strict zip leaves its end to the driver, which looks for the
					// longer one. The two must not be one iterator: its last item
					// could not be given back.
					if lz.strict != 0 && (len(its) != 2 || its[0].O == its[1].O) {
						return frame, pc + 1, regs
					}
					var a, b, c Value // the last item, and those before it
					for k := range its {
						inner := its[k].O
						var item Value
						switch inner.ObType {
						case &PyListIter_Type:
							it := (*_PyListIterObject)(unsafe.Pointer(inner))
							if seq, i := it.itSeq, it.itIndex; seq != nil {
								if uint(i) < uint(len(seq.ObItem)) {
									item = seq.ObItem[i]
									it.itIndex = i + 1
								} else {
									it.itIndex = -1
									it.itSeq = nil
								}
							}
						case &PyTupleIter_Type:
							it := (*_PyTupleIterObject)(unsafe.Pointer(inner))
							if seq, i := it.itSeq, it.itIndex; seq != nil {
								if uint(i) < uint(len(seq.ObItem)) {
									item = seq.ObItem[i]
									it.itIndex = i + 1
								} else {
									it.itSeq = nil
								}
							}
						case &PyRangeIter_Type:
							it := (*_PyRangeIterObject)(unsafe.Pointer(inner))
							if it.len > 0 {
								item = MakeInt(it.start)
								it.start += it.step
								it.len--
							}
						}
						if item.O == nil {
							switch inner.ObType {
							case &PyListIter_Type, &PyTupleIter_Type, &PyRangeIter_Type:
								if lz.strict == 0 {
									pc = int(in.C)
									continue eval
								}
							}
							// The driver takes the whole step, so the iterators
							// before this one get their items back. If this one is
							// of another type, the driver takes the form away too.
							for _, v := range its[:k] {
								switch v.O.ObType {
								case &PyListIter_Type:
									(*_PyListIterObject)(unsafe.Pointer(v.O)).itIndex--
								case &PyTupleIter_Type:
									(*_PyTupleIterObject)(unsafe.Pointer(v.O)).itIndex--
								default:
									it := (*_PyRangeIterObject)(unsafe.Pointer(v.O))
									it.start -= it.step
									it.len++
								}
							}
							return frame, pc + 1, regs
						}
						a, b, c = item, a, b
					}
					if in.A != un.A {
						regStore(regs, in.A, Value{O: &_Py_NoneStruct}) // as for enumerate
					}
					last := un.A + un.C - 1
					if len(its) > 2 {
						regStore(regs, last-2, c)
					}
					if len(its) > 1 {
						regStore(regs, last-1, b)
					}
					regStore(regs, last, a)
					pc += 2
					continue
				}
			}

		case bytecode.OpForIter:
			// The driver takes the first step over a list, a range or a tuple,
			// which gives the instruction its form (noteForIter).
			iter := regs[in.B]
			var next Value
			fast := true
			switch Py_TYPE(iter).fastIter {
			case fastIterList:
				if iterKind(in) == cacheEmpty {
					return frame, pc + 1, regs
				}
				it := cast[_PyListIterObject](iter.O)
				index := it.itIndex
				if index < 0 {
					next = NULL
				} else if !valid_index(index, len(it.itSeq.ObItem)) {
					it.itIndex = -1
					it.itSeq = nil
					next = NULL
				} else {
					it.itIndex = index + 1
					next = PyList_GET_ITEM(it.itSeq, index)
				}
			case fastIterRange:
				if iterKind(in) == cacheEmpty {
					return frame, pc + 1, regs
				}
				it := cast[_PyRangeIterObject](iter.O)
				if it.len <= 0 {
					next = NULL
				} else {
					result := it.start
					it.start = result + it.step
					it.len--
					next = PyLong_FromLong(result)
				}
			// The kinds below are the steps of their tp_iternext that need
			// no Go call. Each checks first for what makes its tp_iternext
			// raise (a set or dict that changed during the iteration) and
			// for a result that needs an allocation (a str character past
			// Latin-1), and leaves those to the driver with the iterator
			// unchanged.
			case fastIterTuple:
				if iterKind(in) == cacheEmpty {
					return frame, pc + 1, regs
				}
				it := cast[_PyTupleIterObject](iter.O)
				if seq := it.itSeq; seq == nil {
					next = NULL
				} else if index := it.itIndex; index < len(seq.ObItem) {
					it.itIndex = index + 1
					next = seq.ObItem[index]
				} else {
					it.itSeq = nil
					next = NULL
				}
			case fastIterDictKeys, fastIterDictValues:
				di := cast[dictiterobject](iter.O)
				if d := di.diDict; d == nil {
					next = NULL
				} else if di.diUsed != d.maUsed {
					fast = false
				} else {
					// The entries of either kind of table, by the address of
					// what they have in common (dictKeysSlots).
					slots, size := dictKeysSlots(d.maKeys)
					n := int(d.maKeys.dkNentries)
					i := di.diPos
					var entry *PyDictUnicodeEntry
					for ; i < n; i++ {
						entry = (*PyDictUnicodeEntry)(unsafe.Add(slots, uintptr(i)*size))
						if !entry.meValue.IsNULL() {
							break
						}
					}
					if i >= n {
						di.diDict = nil
						next = NULL
					} else if di.len == 0 {
						fast = false
					} else {
						di.diPos = i + 1
						di.len--
						if Py_TYPE(iter).fastIter == fastIterDictKeys {
							// PyDictKeyEntry.key, written out.
							next = Value{O: entry.meKey}
							if next.O == smallIntObject || next.O == floatObject {
								next.N = slotHash(entry)
							}
						} else {
							next = entry.meValue
						}
					}
				}
			case fastIterStr:
				// A character past Latin-1 needs a new string, which the
				// driver makes; a wider string's Latin-1 characters do not.
				it := cast[unicodeiterobject](iter.O)
				if seq := it.it_seq; seq == nil {
					next = NULL
				} else if index := it.it_index; index < PyUnicode_GET_LENGTH(seq) {
					// PyUnicode_READ, written out: the compiler inlines only
					// the smallest functions into one this large.
					var chr rune
					switch data := unsafe.Pointer(unsafe.StringData(seq.data)); seq.kind {
					case PyUnicode_1BYTE_KIND:
						chr = rune(*(*uint8)(unsafe.Add(data, index)))
					case PyUnicode_2BYTE_KIND:
						chr = rune(*(*uint16)(unsafe.Add(data, 2*index)))
					default:
						chr = rune(*(*uint32)(unsafe.Add(data, 4*index)))
					}
					if uint32(chr) < 256 {
						it.it_index = index + 1
						next = latin1[chr].value()
					} else {
						fast = false
					}
				} else {
					it.it_seq = nil
					next = NULL
				}
			case fastIterBytes:
				it := cast[striterobject](iter.O)
				if seq := it.itSeq; seq == nil {
					next = NULL
				} else if index := it.itIndex; index < len(seq.obSval) {
					it.itIndex = index + 1
					next = MakeInt(int64(seq.obSval[index]))
				} else {
					it.itSeq = nil
					next = NULL
				}
			case fastIterByteArray:
				it := cast[bytesiterobject](iter.O)
				if index := it.it_index; index < 0 {
					next = NULL
				} else if seq := it.it_seq; index < seq.ob_size {
					it.it_index = index + 1
					if seq.lent != nil {
						next = MakeInt(int64(seq.lent.obSval[index]))
					} else {
						next = MakeInt(int64(seq.ob_bytes[seq.ob_start+index]))
					}
				} else {
					it.it_index = -1
					it.it_seq = nil
					next = NULL
				}
			case fastIterSet:
				si := cast[setiterobject](iter.O)
				if so := si.siSet; so == nil {
					next = NULL
				} else if si.siUsed != so.used {
					fast = false
				} else {
					i := si.siPos
					table := so.table
					for i <= so.mask && (table[i].key.IsNULL() || table[i].key.O == &_dummy_struct) {
						i++
					}
					si.siPos = i + 1
					if i <= so.mask {
						si.len--
						// tableKey.value, written out.
						if k := &table[i].key; k.O == smallIntObject || k.O == floatObject {
							next = Value{N: k.N, O: k.O}
						} else {
							next = Value{O: k.O}
						}
					} else {
						si.siSet = nil
						next = NULL
					}
				}
			case fastIterDictItems:
				// Only into the registers of the unpacking that follows:
				// the plain step makes a tuple. The step is
				// dictiter_iternextitem's.
				if in.Flags&bytecode.InstrFlagForIterUnpack == 0 {
					fast = false
					break
				}
				un := instrAt(instrs, pc+1)
				di := cast[dictiterobject](iter.O)
				d := di.diDict
				if un.C != 2 || d == nil || di.diUsed != d.maUsed {
					fast = false
					break
				}
				slots, size := dictKeysSlots(d.maKeys)
				n := int(d.maKeys.dkNentries)
				i := di.diPos
				var entry *PyDictUnicodeEntry
				for ; i < n; i++ {
					entry = (*PyDictUnicodeEntry)(unsafe.Add(slots, uintptr(i)*size))
					if !entry.meValue.IsNULL() {
						break
					}
				}
				if i >= n {
					di.diDict = nil
					pc = int(in.C)
					continue
				}
				if di.len == 0 {
					fast = false
					break
				}
				di.diPos = i + 1
				di.len--
				// None for the register of the item where the unpacking does not
				// write over it, before the items, as it can still be the second
				// one's (bytecode's forIterUnpacks).
				if in.A != un.A {
					regStore(regs, in.A, Value{O: &_Py_NoneStruct})
				}
				first, second := registerOf(regs, un.A), registerOf(regs, un.A+1)
				key, value := entry.meKey, entry.meValue
				// The N of the key itself: PyDictKeyEntry.key.
				var bits uint64
				if key == smallIntObject || key == floatObject {
					bits = slotHash(entry)
				}
				first.N, second.N = bits, value.N
				first.O, second.O = key, value.O
				pc += 2
				continue
			case fastIterGen:
				// CPython's FOR_ITER_GEN: the generator runs in this loop
				// (see the OpYield and OpReturn cases); otherwise the driver
				// takes the step.
				gen := _PyGen_CAST(iter)
				if gen.giFrameState < FRAME_EXECUTING && ts.pyRecursionRemaining > 0 {
					genFrame := gen.iframe()
					genCode := cast[PyCodeObject](genFrame.fExecutable)
					genInstrs := genCode.code
					genPC := genFrame.instrPtr + 1
					created := gen.giFrameState == FRAME_CREATED
					// RESUME's _CHECK_PERIODIC_IF_NOT_YIELD_FROM: work that is
					// pending is for the driver, except for a resumption after a
					// yield from. INSTRUMENTED_RESUME has no such exception: with
					// a tool's events on, the driver fires PY_RESUME after every
					// yield. (With none, the instructions are the plain ones.)
					enter := !ts.entryBreaker()
					if !enter && !ts.monitoringActive {
						periodic := created
						if !created {
							prev := instrAt(genInstrs, genPC-1)
							periodic = prev.Op == bytecode.OpYield && prev.Flags&1 == 0
						}
						enter = !periodic
						if periodic && ts.evalBreakerBits.Load() == _PY_STEPS_BIT && ts.steps < ts.stepsLimit {
							// Only the budget of the Run is pending: its step
							// (countEntry).
							ts.steps++
							enter = true
						}
					}
					if enter {
						if !created {
							yieldInstr := instrAt(genInstrs, genPC-1)
							regStore(genFrame.localsplus, yieldInstr.A, Py_None)
						}
						genFrame.instrPtr = genPC
						gen.giFrameState = FRAME_EXECUTING
						frame.instrPtr = pc
						excState := &gen.giFrame.excState
						genFrame.gen = gen
						genFrame.previous = frame
						excState.previous = ts.excInfo
						ts.excInfo = excState
						frame = genFrame
						ts.currentFrame = frame
						ts.pyRecursionRemaining--
						code = genCode
						instrs = genInstrs
						regs = frame.localsplus
						pc = genPC
						if created && pc < len(instrs) && instrAt(instrs, pc).Op == bytecode.OpNop {
							pc++
						}
						goto frames
					}
				}
				fast = false
			case fastIterListReversed:
				it := cast[listreviterobject](iter.O)
				if index := it.itIndex; index < 0 {
					next = NULL
				} else if seq := it.itSeq; valid_index(index, len(seq.ObItem)) {
					it.itIndex = index - 1
					next = seq.ObItem[index]
				} else {
					it.itIndex = -1
					it.itSeq = nil
					next = NULL
				}
			default:
				fast = false
			}
			if fast {
				if next.IsNULL() {
					pc = int(in.C)
					continue
				}
				regs[in.A] = next
				pc++
				continue
			}
		case bytecode.OpGetIter, bytecode.OpGetYieldFromIter:
			// These are their own iterators: a generator, the iterator that
			// loopRange makes, an enumerate and a zip.
			v := regs[in.B]
			typ := Py_TYPE(v)
			if typ == &PyGen_Type || typ == &PyRangeIter_Type || typ == &PyEnum_Type || typ == &PyZip_Type {
				regs[in.A] = v
				pc++
				continue
			}

		case bytecode.OpGetANext:
			// GET_ANEXT of an async generator after its first step, which calls
			// the hooks (_PyEval_GetANext).
			if v := regs[in.B]; Py_IS_TYPE(v, &PyAsyncGen_Type) && _PyGen_CAST(v).giHooksInited {
				v.N = anextInit
				regs[in.A] = v
				pc++
				continue
			}

		case bytecode.OpIntrinsic1:
			// INTRINSIC_ASYNC_GEN_WRAP and the YIELD_VALUE after it, in an async
			// generator that the SEND of an async for entered in this loop. The
			// value goes to the end of that SEND, and nothing sees it wrapped.
			if gen := frame.gen; in.C == INTRINSIC_ASYNC_GEN_WRAP && gen != nil && frame.special&frameSlowYield == 0 {
				parent := frame.previous
				lazy := code.coLazy.Load()
				if parent != nil && lazy != nil && lazy.yieldLive.Load() != nil && instrAt(instrs, pc+1).Op == bytecode.OpYield {
					parentCode := cast[PyCodeObject](parent.fExecutable)
					to := instrAt(parentCode.code, parent.instrPtr)
					if to.Op != bytecode.OpSend {
						return frame, pc + 1, regs
					}
					if aw := registerOf(parent.localsplus, to.B); aw.N == anextIter && aw.O == valueOf(gen).O {
						retval := regs[in.B]
						dead := framestressDeadValue()
						excState := &gen.giFrame.excState
						gen.giFrameState = FRAME_SUSPENDED
						gen.giRunningAsync = false
						frame.instrPtr = pc + 1
						ts.excInfo = excState.previous
						ts.currentFrame = parent
						excState.previous = nil
						frame.previous = nil
						frame.gen = nil
						for _, r := range lazy.yieldLive.Load().dead[pc+1] {
							registerOf(regs, r).O = dead.O
						}
						ts.pyRecursionRemaining++
						frame, code, pc = parent, parentCode, int(to.C)
						instrs = code.code
						regs = frame.localsplus
						regStore(regs, to.A, retval)
						// The store of the loop's variable, as in FOR_ITER.
						if in = instrAt(instrs, pc); in.Op == bytecode.OpMove && in.B == to.A {
							regStore(regs, in.A, retval)
							pc++
						}
						goto frames
					}
				}
			}

		case bytecode.OpYield:
			// YIELD_VALUE of a generator that a SEND or a FOR_ITER of this loop
			// entered. The value goes to that instruction. When it is the SEND of
			// a yield from or an await, whose YIELD_VALUE follows it and only
			// passes the value on, so does this, to the first frame that does
			// more: a round of the loop for each generator on the way.
			// The driver unwraps the value of an async generator.
			if frame.gen != nil && (frame.special&(frameSlowYield|frameAsyncGen) == 0 ||
				frame.special&frameSlowYield == 0 && !Py_IS_TYPE(regs[in.B], &_PyAsyncGenWrappedValue_Type)) {
				retval := regs[in.B]
				dead := framestressDeadValue()
				exc := ts.excInfo
				left := 0
				a := in.A // of the instruction that gets the value
				for {
					parent := frame.previous
					lazy := code.coLazy.Load()
					if parent == nil || lazy == nil || lazy.yieldLive.Load() == nil {
						break
					}
					parentCode := cast[PyCodeObject](parent.fExecutable)
					to := instrAt(parentCode.code, parent.instrPtr)
					if to.Op != bytecode.OpSend && to.Op != bytecode.OpForIter {
						break
					}
					frame.gen.giFrameState = FRAME_SUSPENDED + int8(in.Flags&1)
					excState := &asGenFrame(frame).excState
					exc = excState.previous
					frame.instrPtr = pc
					// Next to each other, with one test of the write barrier.
					excState.previous = nil
					frame.previous = nil
					frame.gen = nil
					for _, r := range lazy.yieldLive.Load().dead[pc] {
						registerOf(frame.localsplus, r).O = dead.O
					}
					left++
					a = to.A
					frame, code, pc = parent, parentCode, parent.instrPtr+1
					in = instrAt(parentCode.code, pc)
					if to.Op == bytecode.OpForIter {
						// The store of the loop's variable, as in FOR_ITER.
						if in.Op == bytecode.OpMove && in.B == a {
							regStore(frame.localsplus, in.A, retval)
							pc++
						}
						break
					}
					if framestressBuild || in.Op != bytecode.OpYield || in.B != a || parent.gen == nil || parent.special&frameSlowYield != 0 {
						break
					}
				}
				if left != 0 {
					regStore(frame.localsplus, a, retval)
					ts.excInfo = exc
					ts.currentFrame = frame
					ts.pyRecursionRemaining += left
					instrs = code.code
					regs = frame.localsplus
					goto frames
				}
			}

		case bytecode.OpSend:
			// SEND to a generator or a coroutine. One that waits in a yield from
			// or an await goes on with the SEND of that, so this does it too: a
			// round of the loop for each generator down to the one that runs. So
			// is the async generator of an async for (anextInit).
			receiver := regs[in.B]
			if Py_IS_TYPE(receiver, &PyGen_Type) || Py_IS_TYPE(receiver, &PyCoro_Type) ||
				receiver.N != 0 && Py_IS_TYPE(receiver, &PyAsyncGen_Type) {
				v := regs[in.A]
				if v.IsNULL() {
					v = Py_None
				}
				exc := ts.excInfo
				remaining := ts.pyRecursionRemaining
				a := int32(-1) // the register that gets the value
				for {
					gen := _PyGen_CAST(receiver)
					if gen.giFrameState >= FRAME_EXECUTING || remaining <= 0 {
						break
					}
					genFrame := gen.iframe()
					genCode := cast[PyCodeObject](genFrame.fExecutable)
					genPC := genFrame.instrPtr
					at := instrAt(genCode.code, genPC)
					created := gen.giFrameState == FRAME_CREATED
					// RESUME's _CHECK_PERIODIC_IF_NOT_YIELD_FROM: work that is
					// pending is for the driver, except for a resumption after a
					// yield from. INSTRUMENTED_RESUME has no such exception: with
					// a tool's events on, the driver fires PY_RESUME after every
					// yield. (With none, the instructions are the plain ones.)
					if ts.entryBreaker() && (ts.monitoringActive || created || at.Op != bytecode.OpYield || at.Flags&1 == 0) {
						if ts.evalBreakerBits.Load() != _PY_STEPS_BIT || ts.steps >= ts.stepsLimit || !created && at.Op != bytecode.OpYield ||
							receiver.N == anextInit && gen.giRunningAsync {
							break
						}
						// Only the budget of the Run is pending: its step
						// (countEntry).
						ts.steps++
					}
					if receiver.N != 0 {
						// The async generator of an async for.
						if receiver.N == anextInit {
							// The first SEND, that of this frame.
							if gen.giRunningAsync {
								break
							}
							registerOf(regs, in.B).N = anextIter
						}
						gen.giRunningAsync = true
					}
					frame.instrPtr = pc
					gen.giFrameState = FRAME_EXECUTING
					excState := &gen.giFrame.excState
					genFrame.previous = frame
					genFrame.gen = gen
					excState.previous = exc
					exc = excState
					remaining--
					frame, code = genFrame, genCode
					pc = genPC + 1
					next := instrAt(genCode.code, pc)
					if created {
						if next.Op == bytecode.OpNop {
							pc++
						}
						a = -1
						break
					}
					a = at.A
					if at.Flags&1 == 0 || next.Op != bytecode.OpJump || framestressBuild {
						break
					}
					// The JUMP_BACKWARD_NO_INTERRUPT to the SEND.
					send := instrAt(genCode.code, int(next.A))
					if send.Op != bytecode.OpSend || send.A != a {
						break
					}
					receiver = *registerOf(genFrame.localsplus, send.B)
					pc = int(next.A)
					if !Py_IS_TYPE(receiver, &PyGen_Type) && !Py_IS_TYPE(receiver, &PyCoro_Type) &&
						(receiver.N != anextIter || !Py_IS_TYPE(receiver, &PyAsyncGen_Type)) {
						break
					}
				}
				if remaining != ts.pyRecursionRemaining {
					if a >= 0 {
						regStore(frame.localsplus, a, v)
					}
					frame.instrPtr = pc
					ts.excInfo = exc
					ts.currentFrame = frame
					ts.pyRecursionRemaining = remaining
					instrs = code.code
					regs = frame.localsplus
					goto frames
				}
			}

		case bytecode.OpLoadName:
			name := code.coNames.ObItem[in.B]
			c := cacheOf(code, in)
			hit := false
			var v Value
			if Is(objectValue(frame.fLocals), frame.fGlobals.value()) && (Py_TYPE(objectValue(frame.fLocals)) == &PyDict_Type || Py_TYPE(objectValue(frame.fLocals)) == &PyFrozenDict_Type) {
				if c.kind == cacheGlobal && cacheGlobalsIs(c, frame.fGlobals) {
					if mp := frame.fGlobals; mp != nil && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
						if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
							v, hit = entry.meValue, true
						}
					}
				} else if c.kind == cacheBuiltin && cacheGlobalsIs(c, frame.fGlobals) &&
					cacheBuiltins(c) == frame.fBuiltins &&
					frame.fGlobals.maVersion == c.globalsVersion() && frame.fBuiltins.maVersion == c.builtinsVersion() {
					if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
						v, hit = entry.meValue, true
					}
				}
			}
			if hit {
				regs[in.A] = v
				pc++
				continue
			}

		case bytecode.OpStoreName:
			name := code.coNames.ObItem[in.B]
			ns := objectValue(frame.fLocals)
			if !ns.IsNULL() && PyDict_CheckExact(ns) {
				mp, c, value := asDict(ns), cacheOf(code, in), regs[in.A]
				if c.kind == cacheGlobal && cacheGlobalsIs(c, mp) && Py_TYPE(value) != lazyImportType && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
					if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
						entry.meValue = value
						pc++
						continue
					}
				}
			}

		case bytecode.OpLoadGlobal:
			name := code.coNames.ObItem[in.B]
			c := cacheOf(code, in)
			var v Value
			hit := false
			if c.kind == cacheGlobal && cacheGlobalsIs(c, frame.fGlobals) {
				if mp := frame.fGlobals; mp != nil && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
					if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
						v, hit = entry.meValue, true
					}
				}
			} else if c.kind == cacheBuiltin && cacheGlobalsIs(c, frame.fGlobals) &&
				cacheBuiltins(c) == frame.fBuiltins &&
				frame.fGlobals.maVersion == c.globalsVersion() && frame.fBuiltins.maVersion == c.builtinsVersion() {
				if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
					v, hit = entry.meValue, true
				}
			}
			if hit {
				regs[in.A] = v
				if in.Flags&bytecode.InstrFlagFusedNext != 0 {
					next := instrAt(instrs, pc+1)
					regs[next.A] = NULL
					pc++
				}
				pc++
				continue
			}

		case bytecode.OpLoadGlobalModule:
			// LOAD_GLOBAL_MODULE. A table belongs to one dict, so it proves
			// the globals. Its entry may have got another key since.
			c := cacheOf(code, in)
			if unsafe.Pointer(frame.fGlobals.maKeys) == c.shapeOrBuiltins {
				if entry := cacheDictEntry(c); c.value.o.is(unsafe.Pointer(entry.meKey)) {
					if in.Flags&bytecode.InstrFlagFusedNext == 0 {
						regStore(regs, in.A, entry.meValue)
						pc++
						continue
					}
					v := entry.meValue
					null := instrAt(instrs, pc+1).A
					regStore(regs, in.A, v)
					regStore(regs, null, NULL)
					pc += 2
					continue
				}
			}

		case bytecode.OpLoadGlobalBuiltin:
			// LOAD_GLOBAL_BUILTIN. The versions prove that the globals still
			// lack the name, and that the entry of the builtins is still its.
			c := cacheOf(code, in)
			globals, builtins := frame.fGlobals, frame.fBuiltins
			if cacheGlobalsIs(c, globals) && globals.maVersion == c.globalsVersion() &&
				cacheBuiltins(c) == builtins && builtins.maVersion == c.builtinsVersion() {
				v := cacheDictEntry(c).meValue
				if in.Flags&bytecode.InstrFlagFusedNext == 0 {
					regStore(regs, in.A, v)
					pc++
					continue
				}
				null := instrAt(instrs, pc+1).A
				regStore(regs, in.A, v)
				regStore(regs, null, NULL)
				pc += 2
				continue
			}

		case bytecode.OpStoreGlobal:
			name := code.coNames.ObItem[in.B]
			mp, c, value := frame.fGlobals, cacheOf(code, in), regs[in.A]
			if c.kind == cacheGlobal && cacheGlobalsIs(c, mp) && Py_TYPE(value) != lazyImportType && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
				if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
					entry.meValue = value
					pc++
					continue
				}
			}

		case bytecode.OpCallPySimple:
			// CALL_PY_EXACT_ARGS. The guard is not the function, nor its code:
			// that each argument has its own parameter, with nothing else to
			// bind, is a property of the code (coExactArgs), so all functions
			// that a site calls hit if they have it. What else the frame needs
			// is taken from the function of this call.
			callable := regLoad(regs, in.B).O
			if callable.ObType == &PyFunction_Type {
				fn := (*PyFunctionObject)(unsafe.Pointer(callable))
				callcode := fn.funcCode
				args0, positional := uintptr(in.B)+1, in.C+1
				if regLoad(regs, in.B+1).O == nil {
					args0++
					positional--
				}
				chunk, fchunk := ts.datastack, ts.framestack
				// A full chunk, pending work, recursion and a callee whose
				// code has not run yet (codeReady) all need the slow
				// instruction's calls. Reject them before any effect. A frame that
				// would fill the chunk goes there too: no pointer to its registers
				// may be one past the end of the chunk, whatever its size.
				if callcode.coExactArgs != positional ||
					ts.pyRecursionRemaining <= 0 || callcode.coInline == nil ||
					chunk == nil || chunk.top+callcode.coFramesize >= len(chunk.data) || fchunk == nil {
					return frame, pc + 1, regs
				}
				if ftop := uint(fchunk.top); ftop < frameChunkLen {
					if pending := ts.evalBreakerBits.Load(); pending != 0 {
						// mayEnter: a callee without an event at its start, or
						// the step of a budget, which is counted here, where
						// only a Run that has one comes.
						if pending == _PY_MONITORING_ACTIVE_BIT {
							md := callcode.coMonitoring
							if md == nil || md.quietEntry != ts.interp.monitoring.version {
								return frame, pc + 1, regs
							}
							fchunk.frames[ftop].monNext, fchunk.frames[ftop].monPending = 0, 0
						} else {
							if pending != _PY_STEPS_BIT || ts.steps >= ts.stepsLimit {
								return frame, pc + 1, regs
							}
							ts.steps++
						}
					}
					if framestressBuild {
						// A stress sweep needs the liveness of the call.
						frame.instrPtr = pc
					}
					framestressBeforeCall(ts)
					next := &fchunk.frames[ftop]
					fchunk.top = int(ftop) + 1
					framestressCheckFree(next)
					size := callcode.coFramesize
					locals := unsafe.Add(unsafe.Pointer(unsafe.SliceData(chunk.data)), uintptr(chunk.top)*unsafe.Sizeof(Value{}))
					top := chunk.top + size
					chunk.top = top
					if top > chunk.dirty {
						chunk.dirty = top
					}
					// Go tests its write barrier once for up to four stores of
					// pointers that follow each other with nothing between
					// them. N is 0 in the Value of every object.
					globals, builtins := fn.funcGlobals, fn.funcBuiltins
					frame.instrPtr = pc
					next.instrPtr = 0
					next.fExecutable = &callcode.Object
					next.previous = frame
					next.fFuncobj = callable
					next.fGlobals = globals
					next.fBuiltins = builtins
					*(*registerSlice)(unsafe.Pointer(&next.localsplus)) = registerSlice{locals, size, size}
					ts.currentFrame = next
					// A call without arguments has no pointer to them: it would be one
					// past the end of regs where the call has the last of them.
					switch positional {
					case 0:
					case 1:
						*registerAt(locals, 0) = *registerAt(unsafe.Pointer(unsafe.SliceData(regs)), args0)
					case 2:
						args := unsafe.Pointer(registerAt(unsafe.Pointer(unsafe.SliceData(regs)), args0))
						a, b := *registerAt(args, 0), *registerAt(args, 1)
						*registerAt(locals, 0), *registerAt(locals, 1) = a, b
					case 3:
						args := unsafe.Pointer(registerAt(unsafe.Pointer(unsafe.SliceData(regs)), args0))
						a, b, c := *registerAt(args, 0), *registerAt(args, 1), *registerAt(args, 2)
						*registerAt(locals, 0), *registerAt(locals, 1), *registerAt(locals, 2) = a, b, c
					default:
						// A loop, not copy: a call would force evalFast to
						// spill its loop state around every instruction.
						args := unsafe.Pointer(registerAt(unsafe.Pointer(unsafe.SliceData(regs)), args0))
						for i := range uintptr(positional) {
							*registerAt(locals, i) = *registerAt(args, i)
						}
					}
					unbound, end := uintptr(positional), uintptr(callcode.coNlocalsplus)
					for ; unbound+1 < end; unbound += 2 {
						a, b := registerAt(locals, unbound), registerAt(locals, unbound+1)
						a.O, b.O = nil, nil
					}
					if unbound < end {
						registerAt(locals, unbound).O = nil
					}
					framestressPoisonFrame(next)
					ts.pyRecursionRemaining--
					frame = next
					code = callcode
					instrs = callcode.code
					regs = next.localsplus
					pc = int(callcode.coEntry) // skipInitialNop(next.instrPtr), which is 0
					goto frames
				}
			} else if callable.ObType == &PyMethod_Type && regLoad(regs, in.B+1).O == nil {
				// _INIT_CALL_BOUND_METHOD_EXACT_ARGS: see below.
				m := (*PyMethodObject)(unsafe.Pointer(callable))
				self, function := m.imSelf, m.imFunc
				regStore(regs, in.B+1, self)
				regStore(regs, in.B, function)
				continue
			}

		case bytecode.OpCallPyGeneral, bytecode.OpCallKw:
			// The nargs of a CALL_KW counts the keyword values, whose names
			// are in the register after them.
			base := int(in.B)
			callable := regs[base]
			nargs := int(in.C)
			c := cacheOf(code, in)
			args0 := base + 2
			positional := nargs
			if !regs[base+1].IsNULL() {
				args0 = base + 1
				positional = nargs + 1
			}
			if (c.kind == cacheCallPyGeneral || c.kind == cacheCallPyKw) && Py_IS_TYPE(callable, &PyFunction_Type) {
				// CALL_PY_GENERAL and CALL_KW_PY for a callee without cell
				// variables, whose binding needs no call (see the comment of
				// OpCallNative below for why evalFast makes none); the driver
				// binds the others (cacheCallPyGeneralCells,
				// cacheCallPyKwCells). The keyword names of a CALL_KW are the
				// constant that its cache was made for.
				fn := asFunction(callable)
				callcode := fn.funcCode
				aux := (*pythonCallGeneralCache)(c.owner.pointer())
				if c.entry.is(unsafe.Pointer(callcode)) && positional == int(c.index) &&
					fn.funcDefaults == aux.defaults && fn.funcKwdefaults == aux.kwdefaults &&
					(callcode.coNfreevars == 0 || fn.funcClosure != nil && len(fn.funcClosure.ObItem) == int(callcode.coNfreevars)) &&
					(aux.kwdefaults == nil || aux.kwdefaults.maVersion == aux.kwdefaultsVersion) {
					if framestressBuild {
						frame.instrPtr = pc
					}
					framestressBeforeCall(ts)
					if ts.pyRecursionRemaining <= 0 || callcode.coInline == nil {
						return frame, pc + 1, regs
					}
					chunk, fchunk := ts.datastack, ts.framestack
					if chunk == nil || chunk.top+callcode.coFramesize >= len(chunk.data) || fchunk == nil {
						return frame, pc + 1, regs
					}
					ftop := uint(fchunk.top)
					if ftop >= frameChunkLen {
						return frame, pc + 1, regs
					}
					if pending := ts.evalBreakerBits.Load(); pending != 0 {
						if pending == _PY_MONITORING_ACTIVE_BIT {
							md := callcode.coMonitoring
							if md == nil || md.quietEntry != ts.interp.monitoring.version {
								return frame, pc + 1, regs
							}
							fchunk.frames[ftop].monNext, fchunk.frames[ftop].monPending = 0, 0
						} else {
							if pending != _PY_STEPS_BIT || ts.steps >= ts.stepsLimit {
								return frame, pc + 1, regs
							}
							ts.steps++
						}
					}
					newFrame := &fchunk.frames[ftop]
					fchunk.top = int(ftop) + 1
					framestressCheckFree(newFrame)
					size := callcode.coFramesize
					registers := unsafe.Add(unsafe.Pointer(unsafe.SliceData(chunk.data)), uintptr(chunk.top)*unsafe.Sizeof(Value{}))
					top := chunk.top + size
					chunk.top = top
					if top > chunk.dirty {
						chunk.dirty = top
					}
					globals, builtins := fn.funcGlobals, fn.funcBuiltins
					newFrame.instrPtr = 0
					newFrame.fExecutable = &callcode.Object
					newFrame.previous = frame
					newFrame.fFuncobj = callable.O
					newFrame.fGlobals = globals
					newFrame.fBuiltins = builtins
					*(*registerSlice)(unsafe.Pointer(&newFrame.localsplus)) = registerSlice{registers, size, size}
					localsplus := newFrame.localsplus
					firstUnbound := callcode.coArgcount + int(callcode.coKwonlyargcount)
					endUnbound := callcode.coNlocalsplus - int(callcode.coNfreevars)
					for i := firstUnbound; i < endUnbound; i++ {
						localsplus[i].O = nil
					}
					npos := positional - len(aux.kwslots)
					for i := 0; i < npos; i++ {
						localsplus[i] = regs[args0+i]
					}
					if npos < callcode.coArgcount && aux.defaults != nil {
						defaults := aux.defaults.ObItem
						firstDefault := callcode.coArgcount - len(defaults)
						for i := max(npos, firstDefault); i < callcode.coArgcount; i++ {
							localsplus[i] = defaults[i-firstDefault]
						}
					}
					for i, entry := range aux.kwentries {
						localsplus[callcode.coArgcount+i] = entry.meValue
					}
					for k, slot := range aux.kwslots {
						localsplus[slot] = regs[args0+npos+k]
					}
					if n := int(callcode.coNfreevars); n != 0 {
						offset := callcode.coNlocalsplus - n
						closure := fn.funcClosure.ObItem
						for i := 0; i < n; i++ {
							localsplus[offset+i] = closure[i]
						}
					}
					framestressPoisonFrame(newFrame)
					frame.instrPtr = pc
					frame = newFrame
					ts.currentFrame = frame
					code = callcode
					instrs = code.code
					regs = frame.localsplus
					ts.pyRecursionRemaining--
					pc = int(code.coEntry) // skipInitialNop(newFrame.instrPtr), which is 0
					goto frames
				}
			}

			if regs[base+1].IsNULL() && Py_IS_TYPE(callable, &PyMethod_Type) {
				// _INIT_CALL_BOUND_METHOD_EXACT_ARGS: a bound method object
				// calls like the method-form call of its function. The
				// expansion is the generic CALL's _MAYBE_EXPAND_METHOD, so a
				// guard failure leaves the same registers to the slow
				// instruction. The instruction runs again with the expansion.
				m := asMethod(callable)
				regs[base+1] = m.imSelf
				regs[base] = m.imFunc
				continue
			}

		case bytecode.OpCallLen:
			base := int(in.B)
			callable := regs[base]
			nargs := int(in.C)
			c := cacheOf(code, in)
			args0 := base + 2
			positional := nargs
			if !regs[base+1].IsNULL() {
				args0 = base + 1
				positional = nargs + 1
			}
			if c.kind == cacheCallLen && c.value.is(callable) && positional == 1 {
				arg := regs[args0]
				n := 0
				fastLen := true
				switch Py_TYPE(arg) {
				case &PyList_Type:
					n = PyList_GET_SIZE(asList(arg))
				case &PyTuple_Type:
					n = PyTuple_GET_SIZE(asTuple(arg))
				case &PyUnicode_Type:
					n = PyUnicode_GET_LENGTH(asStr(arg))
				case &PyDict_Type, &PyFrozenDict_Type:
					n = asDict(arg).maUsed
				case &PyBytes_Type:
					n = PyBytes_GET_SIZE(arg)
				case &PySet_Type, &PyFrozenSet_Type:
					n = asSet(arg).used
				case &PyByteArray_Type:
					n = PyByteArray_GET_SIZE(arg)
				default:
					fastLen = false
				}
				if fastLen {
					if framestressBuild {
						frame.instrPtr = pc
					}
					framestressBeforeCall(ts)
					// CALL_LEN has no _CHECK_PERIODIC (bytecodes.c).
					regs[in.A] = MakeInt(int64(n))
					pc++
					continue
				}
				if Py_TYPE(arg).methods != nil {
					goto enterMethod
				}
			}

		case bytecode.OpCallNative, bytecode.OpLoadAttrProperty, bytecode.OpEnterSpecial:
			// The calls of C functions, and the instructions that enter a
			// Python function as a call does (specials.go). This case holds
			// the only call that evalFast makes: Go spills the loop state
			// around a call, and the spills of a value that lives across
			// several call sites move up to the block that dominates them
			// all, which is the dispatch of every instruction. With one call
			// site they stay in this case. The kinds with no call are written
			// out first. Only a call has a register after B, so nothing here
			// reads that one before it knows the kind. OpEnterSpecial is
			// another instruction, for this one trip: noSite is its cache.
			c := &noSite
			if in.Op != bytecode.OpEnterSpecial {
				c = cacheOf(code, in)
			}
			base := in.B
			switch c.kind {
			case cacheCallNativeListAppend:
				// CALL_LIST_APPEND, with room in the list's array.
				args0, total := base+2, in.C
				if !regLoad(regs, base+1).IsNULL() {
					args0, total = base+1, total+1
				}
				if total == 2 && c.value.is(regLoad(regs, base)) && Py_IS_TYPE(regLoad(regs, args0), &PyList_Type) {
					list := asList(regLoad(regs, args0))
					if n := len(list.ObItem); list.allocated > n {
						list.ObItem = list.ObItem[:n+1]
						list.ObItem[n] = regLoad(regs, args0+1)
						regStore(regs, in.A, Py_None)
						pc++
						continue
					}
				}
			case cacheCallNativeType1:
				// CALL_TYPE_1
				args0, total := base+2, in.C
				if !regLoad(regs, base+1).IsNULL() {
					args0, total = base+1, total+1
				}
				if total == 1 && Is(regLoad(regs, base), typeValue(&PyType_Type)) {
					regStore(regs, in.A, typeValue(Py_TYPE(regLoad(regs, args0))))
					pc++
					continue
				}
			case cacheCallNativeIsinstance:
				// CALL_ISINSTANCE, when the object's type is the class:
				// the quick test that PyObject_IsInstance starts with.
				args0, total := base+2, in.C
				if !regLoad(regs, base+1).IsNULL() {
					args0, total = base+1, total+1
				}
				if total == 2 && c.value.is(regLoad(regs, base)) && Is(typeValue(Py_TYPE(regLoad(regs, args0))), regLoad(regs, args0+1)) {
					regStore(regs, in.A, Py_True)
					pc++
					continue
				}
			}
			// The call is as narrow as it can be, and little of the loop
			// state is live across it. Go gives the loop's registers to
			// values that the call's arguments do not want, so a call with
			// many arguments makes extra moves in the integer cases, and
			// each value live across it is stored before it and loaded
			// after it. Hence callNativeRun takes the registers from the
			// frame, returns ts (an argument that stays live across the
			// call is stored at every entry of evalFast), and regs and
			// code are read from the frame again (the slices would cost
			// stack slots, a frame of more than 128 bytes another
			// instruction at entry); instrs keeps its pointer, the load
			// that dispatch waits for. Of the length of instrs nothing
			// else is live, see OpCheckFast.
			var res int
			res, ts = callNativeRun(ts, frame, pc, in, c)
			regs = frame.localsplus
			code = cast[PyCodeObject](frame.fExecutable)
			if res == nativeCallHit {
				pc++
				goto frames
			}
			switch res {
			case nativeCallAwaited:
				pc += 2
				goto frames
			case nativeCallEntered:
				frame = ts.currentFrame
				code = cast[PyCodeObject](frame.fExecutable)
				instrs = code.code
				regs = frame.localsplus
				pc = int(code.coEntry)
				goto frames
			case nativeCallInside:
				frame = ts.currentFrame
				regs = frame.localsplus
				if !ts.currentException.IsNULL() {
					return frame, evalFastFailed, regs
				}
				code = cast[PyCodeObject](frame.fExecutable)
				instrs = code.code
				pc = frame.instrPtr + 1
				goto frames
			case nativeCallFail:
				// The exception is set and frame.instrPtr is this
				// instruction: the driver unwinds from it.
				return frame, evalFastFailed, regs
			}
			// Not out of the switch, where a method that could not be entered
			// (at the recursion limit, or with a signal to handle) would be
			// tried again without end.
			return frame, pc + 1, regs

		case bytecode.OpReturn:
			retval := regLoad(regs, in.A)
			if frame.special != 0 {
				if frame.special == frameRare && frame.owner == FRAME_OWNED_BY_THREAD && frame.initObj != nil &&
					frame.fLocals == nil && frame.frameObj == nil && retval.O == Py_None.O && retval.N == Py_None.N {
					// The __init__ of a constructor call returns the new
					// object. This clears all that is special in the frame.
					retval = objectValue(frame.initObj)
					frame.initObj = nil
					frame.special = 0
				} else if frame.special == frameRule {
					// A special method: the ordinary values of the instruction
					// that has entered it. The other ones, and an instruction
					// that has events since, are the driver's.
					parent := frame.previous
					parentPC := parent.instrPtr
					parentInstr := instrAt(cast[PyCodeObject](parent.fExecutable).code, parentPC)
					truth := retval.O == &_Py_TrueStruct.Object
					if frame.genSize == ruleTruth {
						if !truth && retval.O != &_Py_FalseStruct.Object {
							return frame, pc + 1, regs
						}
					} else {
						if retval.O != smallIntObject || int64(retval.N) < 0 {
							return frame, pc + 1, regs
						}
						truth = retval.N != 0
					}
					switch parentInstr.Op {
					case bytecode.OpCallLen, bytecode.OpToBool, bytecode.OpNot:
						if parentInstr.Op != bytecode.OpCallLen {
							retval = Value{O: &_Py_FalseStruct.Object}
							if truth == (parentInstr.Op == bytecode.OpToBool) {
								retval.O = &_Py_TrueStruct.Object
							}
						}
						regStore(parent.localsplus, parentInstr.A, retval)
						parentPC++
					case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
						if truth == (parentInstr.Op == bytecode.OpJumpIfTrue) {
							parentPC = int(parentInstr.B)
						} else {
							parentPC++
						}
					default:
						return frame, pc + 1, regs
					}
					frame.special, frame.genSize = 0, 0
					ts.datastack.top -= len(regs)
					ts.framestack.top--
					ts.pyRecursionRemaining++
					ts.currentFrame = parent
					frame = parent
					code = cast[PyCodeObject](parent.fExecutable)
					instrs = code.code
					regs = parent.localsplus
					pc = parentPC
					goto frames
				} else {
					// A generator frame that SEND or FOR_ITER entered here
					// returns to that instruction (see the OpYield case).
					if gen := frame.gen; gen != nil && frame.special&(frameEntry|frameAsyncGen) == 0 && frame.frameObj == nil {
						parent := frame.previous
						if parent != nil && frame.genSize-1 < genSizes {
							parentCode := cast[PyCodeObject](parent.fExecutable)
							parentInstrs := parentCode.code
							parentPC := parent.instrPtr
							parentInstr := instrAt(parentInstrs, parentPC)
							if parentInstr.Op == bytecode.OpSend || parentInstr.Op == bytecode.OpForIter {
								// clear_gen_frame. The pointers one after the
								// other, for one test of the write barrier.
								excState := &gen.giFrame.excState
								ts.pyRecursionRemaining++
								gen.giFrameState = FRAME_CLEARED
								free := &ts.genFree[frame.genSize-1]
								waits := free.n < genFreeMax
								frame.owner = FRAME_OWNED_BY_THREAD
								frame.special = 0
								frame.monPending = 0
								frame.monNext = 0
								ts.excInfo = excState.previous
								ts.currentFrame = parent
								excState.previous = nil
								excState.excValue = nil
								if waits {
									free.frames[free.n] = gen.giFrame
								}
								gen.giFrame = nil
								frame.gen = nil
								frame.previous = nil
								frame.fLocals = nil
								frame.fFuncobj = nil
								frame.fExecutable = nil
								frame.fGlobals = nil
								frame.fBuiltins = nil
								if waits {
									free.n++
								}
								for i := range frame.localsplus {
									frame.localsplus[i].O = nil
								}
								frame = parent
								if parentInstr.Op == bytecode.OpSend {
									regStore(frame.localsplus, parentInstr.A, retval)
								}
								code = parentCode
								instrs = parentInstrs
								regs = frame.localsplus
								pc = int(parentInstr.C)
								goto frames
							}
						}
					}
					return frame, pc + 1, regs
				}
			}
			// The frame is in the chunks of the thread and the last one there,
			// but not the first one of a further chunk (frameFirst), and it has
			// no rare field to clear.
			parent := frame.previous
			chunk, fchunk := ts.datastack, ts.framestack
			chunk.top -= len(regs)
			fchunk.top--
			ts.pyRecursionRemaining++
			ts.currentFrame = parent
			frame = parent
			code = cast[PyCodeObject](parent.fExecutable)
			instrs = code.code
			regs = parent.localsplus
			pc = parent.instrPtr
			regStore(regs, instrAt(instrs, pc).A, retval)
			pc++
			goto frames

		case bytecode.OpLoadAttr:
			obj := regs[in.B]
			c := cacheOf(code, in)
			var attr Value
			hit := false
			tp := Py_TYPE(obj)
			for entryIndex := -1; !hit && entryIndex < 3; entryIndex++ {
				ce := c
				if entryIndex >= 0 {
					if !c.polymorphic {
						break
					}
					ce = &c.poly().entries[entryIndex]
					if ce.kind == cacheEmpty {
						break
					}
				}
				if !(cacheOwnerIs(ce, tp) && tp.TpVersionTag != 0 && tp.TpVersionTag == ce.version) {
					// The caches that the version of the receiver's type
					// does not guard.
					if ce.kind == cacheAttrClassObject {
						// LOAD_ATTR_CLASS and LOAD_ATTR_CLASS_WITH_METACLASS_CHECK:
						// ce.owner is the metatype, which the second kind guards
						// by version, as it does a heap metatype that is
						// immutable (planClassLoadAttrCache): it is checked
						// first, since the cache only borrows it, and only a
						// metatype that it proves makes obj a class. The class
						// version is the guard of the first; zero is no
						// version, and ce.version is never zero.
						if cacheOwnerIs(ce, tp) {
							if cls := asType(obj); (ce.auxVersion == 0 || tp.TpVersionTag == ce.auxVersion) &&
								cls.TpVersionTag == ce.version {
								if v := ce.value.get(); ce.entry == 0 || ce.entry.is(unsafe.Pointer(Py_TYPE(v))) && Py_TYPE(v).TpVersionTag == uint32(ce.index) {
									attr, hit = v, true
								}
							}
						}
					} else if ce.kind == cacheModuleAttr && PyModule_CheckExact(obj) && ce.owner.is(unsafe.Pointer(obj.O)) {
						// LOAD_ATTR_MODULE
						if mp := asModule(obj).mdDict; mp != nil && unsafe.Pointer(mp.maKeys) == ce.shapeOrBuiltins {
							if entry := cacheDictEntry(ce); entry != nil && entry.meKey == code.coNames.ObItem[in.C].O {
								attr, hit = entry.meValue, true
							}
						}
					}
					continue
				}
				if ce.kind == cacheAttrDictHint {
					// instanceDictHintEntry, written out: Go inlines nothing that
					// large into a function this large.
					if l := tp.layout; l.dictOffset != 0 {
						if mp := *(**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset)); mp != nil {
							if dk := mp.maKeys; dk.dkKind != DICT_KEYS_GENERAL && uint(ce.index) < uint(dk.dkNentries) {
								if ep := unicodeEntryAt(dk.dkEntries, int(ce.index)); ep.meKey == code.coNames.ObItem[in.C].O {
									attr, hit = ep.meValue, true
								}
							}
						}
					}
					continue
				}
				shapeOK := cacheShape(ce) == nil
				var ext *instExt
				if !shapeOK {
					if l := tp.layout; layoutHasManagedExtDict(l) {
						ext = instExtOf(obj, l)
						shapeOK = ext.shape == cacheShape(ce)
					}
				}
				if shapeOK {
					switch ce.kind {
					case cacheAttrInstance:
						if ext != nil && ce.index >= 0 && int(ce.index) < len(ext.shapeValues) {
							attr, hit = ext.shapeValues[ce.index], true
						}
					case cacheAttrClass:
						attr, hit = ce.value.get(), true
					default:
						if ce.kind == cacheAttrSlot {
							// LOAD_ATTR_SLOT: an unset slot is the full protocol's
							// to report.
							if l := tp.layout; l != nil && l.extOffset != 0 && ce.index >= 0 {
								slots := instExtOf(obj, l).slots
								if int(ce.index) < len(slots) && !slots[ce.index].IsNULL() {
									attr, hit = slots[ce.index], true
								}
							}
						} else if ce.kind == cacheAttrDunderClass {
							attr, hit = typeValue(tp), true
						} else if ce.kind == cacheAttrNonData {
							// sm_descr_get, written out, as its callable can be
							// replaced (staticmethod.__init__).
							if v := ce.value.get(); v.O.ObType == &PyStaticMethod_Type {
								attr = (*staticmethod)(unsafe.Pointer(v.O)).smCallable
								hit = attr.O != nil
							}
						} else if ce.kind == cacheAttrData {
							// tuplegetter_descr_get, written out: a field of a
							// namedtuple.
							if v := ce.value.get(); v.O.ObType == &tuplegetter_type && tp.TpFlags&Py_TPFLAGS_TUPLE_SUBCLASS != 0 {
								items := (*TupleObject)(unsafe.Pointer(obj.O)).ObItem
								if i := uint((*_tuplegetterobject)(unsafe.Pointer(v.O)).index); i < uint(len(items)) {
									attr, hit = items[i], true
								}
							}
						}
					}
				}
			}
			if hit {
				regs[in.A] = attr
				pc++
				continue
			}

		case bytecode.OpLoadAttrInstance:
			// LOAD_ATTR_INSTANCE_VALUE. The version proves the type of obj
			// and so where its instExt is, and the shape that index is in
			// shapeValues, which is as long as the shape says.
			obj := regLoad(regs, in.B).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version {
				ext := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion)))
				if ext.shape == cacheShape(c) {
					if i := uint(c.index); i < uint(len(ext.shapeValues)) {
						regStore(regs, in.A, ext.shapeValues[i])
						pc++
						continue
					}
				}
			}

		case bytecode.OpLoadMethod:
			owner := regs[in.B]
			c := cacheOf(code, in)
			var meth Value
			isMeth := 0
			hit := false
			var probeDict *DictObject
			tp := Py_TYPE(owner)
			if c.kind == cacheModuleAttr && PyModule_CheckExact(owner) && c.owner.is(unsafe.Pointer(owner.O)) {
				if mp := asModule(owner).mdDict; mp != nil && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
					if entry := cacheDictEntry(c); entry != nil && entry.meKey == code.coNames.ObItem[in.C].O {
						meth, hit = entry.meValue, true
					}
				}
			} else if c.kind == cacheAttrMethod && cacheShape(c) == nil && cacheOwnerIs(c, tp) && tp.TpVersionTag != 0 && tp.TpVersionTag == c.version {
				meth, isMeth, hit = c.value.get(), 1, true
			} else {
				for entryIndex := -1; !hit && entryIndex < 3; entryIndex++ {
					ce := c
					if entryIndex >= 0 {
						if !c.polymorphic {
							break
						}
						ce = &c.poly().entries[entryIndex]
						if ce.kind == cacheEmpty {
							break
						}
					}
					if !(cacheOwnerIs(ce, tp) && tp.TpVersionTag != 0 && tp.TpVersionTag == ce.version) {
						// LOAD_ATTR_CLASS and LOAD_ATTR_CLASS_WITH_METACLASS_CHECK,
						// as in OpLoadAttr.
						if (ce.kind == cacheAttrClassObject || ce.kind == cacheAttrClassMethod) && cacheOwnerIs(ce, tp) {
							if cls := asType(owner); (ce.auxVersion == 0 || tp.TpVersionTag == ce.auxVersion) &&
								cls.TpVersionTag == ce.version {
								if ce.kind == cacheAttrClassMethod {
									// classMethodFunction, written out: a call here would cost every
									// instruction two stores.
									if fn := (*classmethod)(ce.value.o.pointer()).cmCallable; fn.O != nil && fn.O.ObType == &PyFunction_Type {
										meth, isMeth, hit = fn, 1, true
									}
								} else if v := ce.value.get(); ce.entry == 0 || ce.entry.is(unsafe.Pointer(Py_TYPE(v))) && Py_TYPE(v).TpVersionTag == uint32(ce.index) {
									meth, hit = v, true
								}
							}
						}
						continue
					}
					if ce.kind != cacheAttrMethod && ce.kind != cacheAttrClass && ce.kind != cacheAttrInstance && ce.kind != cacheAttrDictHint && ce.kind != cacheAttrSlot && ce.kind != cacheAttrMethodLazyDict && ce.kind != cacheAttrMethodWithDict {
						if ce.kind == cacheAttrDunderClass {
							meth, hit = typeValue(tp), true
						} else if ce.kind == cacheAttrNonData &&
							(cacheShape(ce) == nil || layoutHasManagedExtDict(tp.layout) && instExtOf(owner, tp.layout).shape == cacheShape(ce)) {
							// A static method is its callable, and a class method
							// of a function that function, called with the class:
							// both are read here, as __init__ can replace them.
							if v := ce.value.get(); v.O.ObType == &PyStaticMethod_Type {
								meth = (*staticmethod)(unsafe.Pointer(v.O)).smCallable
								hit = meth.O != nil
							} else if v.O.ObType == &PyClassMethod_Type {
								if fn := (*classmethod)(unsafe.Pointer(v.O)).cmCallable; fn.O != nil && fn.O.ObType == &PyFunction_Type {
									meth, isMeth, hit = fn, 1, true
									owner = typeValue(tp)
								}
							}
						}
						continue
					}
					if ce.kind == cacheAttrMethodWithDict {
						// The instance's dict is probed below, once the
						// entries are no longer live. An instance that has a
						// shape can have another entry.
						ext := instExtOf(owner, tp.layout)
						if ext.shape != nil {
							continue
						}
						if ext.dict == nil {
							meth, isMeth, hit = ce.value.get(), 1, true
						} else {
							meth, probeDict = ce.value.get(), ext.dict
						}
						break
					}
					if ce.kind == cacheAttrMethodLazyDict {
						// lazyDictAbsent, written out.
						if l := tp.layout; l.dictOffset != 0 && *(**DictObject)(unsafe.Add(unsafe.Pointer(owner.O), l.dictOffset)) == nil {
							meth, isMeth, hit = ce.value.get(), 1, true
						}
						continue
					}
					if ce.kind == cacheAttrDictHint {
						// instanceDictHintEntry, written out: Go inlines nothing that
						// large into a function this large.
						if l := tp.layout; l.dictOffset != 0 {
							if mp := *(**DictObject)(unsafe.Add(unsafe.Pointer(owner.O), l.dictOffset)); mp != nil {
								if dk := mp.maKeys; dk.dkKind != DICT_KEYS_GENERAL && uint(ce.index) < uint(dk.dkNentries) {
									if ep := unicodeEntryAt(dk.dkEntries, int(ce.index)); ep.meKey == code.coNames.ObItem[in.C].O {
										meth, hit = ep.meValue, true
									}
								}
							}
						}
						continue
					}
					shapeOK := cacheShape(ce) == nil
					var ext *instExt
					if !shapeOK {
						if l := tp.layout; layoutHasManagedExtDict(l) {
							ext = instExtOf(owner, l)
							shapeOK = ext.shape == cacheShape(ce)
						}
					}
					if shapeOK {
						switch ce.kind {
						case cacheAttrMethod:
							meth, isMeth, hit = ce.value.get(), 1, true
						case cacheAttrClass:
							meth, hit = ce.value.get(), true
						case cacheAttrInstance:
							if ext != nil && ce.index >= 0 && int(ce.index) < len(ext.shapeValues) {
								meth, hit = ext.shapeValues[ce.index], true
							}
						default:
							if ce.kind == cacheAttrSlot {
								if l := tp.layout; l != nil && l.extOffset != 0 && ce.index >= 0 {
									slots := instExtOf(owner, l).slots
									if int(ce.index) < len(slots) && !slots[ce.index].IsNULL() {
										meth, hit = slots[ce.index], true
									}
								}
							}
						}
					}
				}
			}
			if probeDict != nil {
				// cacheAttrMethodWithDict: instanceDictLacks, written out, for
				// a table of up to 128 slots. A key of the name's hash, even
				// another one, is the driver's.
				if name := asStr(code.coNames.ObItem[in.C]); name.hash != -1 {
					if dk := probeDict.maKeys; dk.dkKind == DICT_KEYS_UNICODE && dk.dkLog2Size < 8 {
						indices, ents := dk.dkIndices, dk.dkEntries
						mask := uint(1)<<(dk.dkLog2Size&63) - 1 // the slots are 1<<dkLog2Size
						i, perturb := uint(name.hash)&mask, uint(name.hash)
						for {
							ix := int(*(*int8)(unsafe.Add(indices, i)))
							if ix == DKIX_EMPTY {
								isMeth, hit = 1, true
								break
							}
							if ix >= 0 && unicodeEntryAt(ents, ix).str().hash == name.hash {
								break
							}
							perturb >>= PERTURB_SHIFT
							i = mask & (i*5 + perturb + 1)
						}
					}
				}
			}
			if hit {
				regs[in.A] = meth
				if isMeth != 0 {
					regs[in.A+1] = owner
				} else {
					regs[in.A+1] = NULL
				}
				pc++
				continue
			}

		case bytecode.OpLoadAttrInstances:
			obj := regLoad(regs, in.B).O
			if version := obj.ObType.TpVersionTag; version != 0 {
				sites := &(*attrPolyCache)(cacheOf(code, in).more).sites
				for i := range sites {
					site := &sites[i]
					if site.version != version {
						continue
					}
					ext := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(site.offset)))
					if ext.shape != site.shape {
						continue // a further entry can have another shape of the type
					}
					if i := uint(site.index); i < uint(len(ext.shapeValues)) {
						regStore(regs, in.A, ext.shapeValues[i])
						pc++
						continue eval
					}
					break
				}
			}

		case bytecode.OpLoadAttrSlot:
			// LOAD_ATTR_SLOT. An unset slot is the full protocol's to report.
			obj := regLoad(regs, in.B).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version {
				ext := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion)))
				if i := uint(c.index); i < uint(len(ext.slots)) {
					if v := ext.slots[i]; v.O != nil {
						regStore(regs, in.A, v)
						pc++
						continue
					}
				}
			}

		case bytecode.OpLoadAttrNondescriptor:
			// LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES, whose shape proves that the
			// instance has no attribute of the name, and
			// LOAD_ATTR_NONDESCRIPTOR_NO_DICT.
			obj := regLoad(regs, in.B).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version &&
				(cacheShape(c) == nil || (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion))).shape == cacheShape(c)) {
				regStore(regs, in.A, c.value.get())
				pc++
				continue
			}

		case bytecode.OpLoadAttrClass:
			// LOAD_ATTR_CLASS and LOAD_ATTR_CLASS_WITH_METACLASS_CHECK; see the
			// general case for the order of the guards.
			obj := regLoad(regs, in.B).O
			c := cacheOf(code, in)
			if tp := obj.ObType; cacheOwnerIs(c, tp) && (c.auxVersion == 0 || tp.TpVersionTag == c.auxVersion) &&
				(*TypeObject)(unsafe.Pointer(obj)).TpVersionTag == c.version {
				if v := c.value.get(); c.entry == 0 || c.entry.is(unsafe.Pointer(v.O.ObType)) && v.O.ObType.TpVersionTag == uint32(c.index) {
					regStore(regs, in.A, v)
					pc++
					continue
				}
			}

		case bytecode.OpLoadAttrModule:
			// LOAD_ATTR_MODULE
			obj := regLoad(regs, in.B).O
			c := cacheOf(code, in)
			if c.owner.is(unsafe.Pointer(obj)) && obj.ObType == &PyModule_Type {
				if mp := (*PyModuleObject)(unsafe.Pointer(obj)).mdDict; mp != nil && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
					if entry := cacheDictEntry(c); c.value.o.is(unsafe.Pointer(entry.meKey)) {
						regStore(regs, in.A, entry.meValue)
						pc++
						continue
					}
				}
			}

		case bytecode.OpLoadMethods:
			owner := regLoad(regs, in.B)
			if version := owner.O.ObType.TpVersionTag; version != 0 {
				sites := &(*attrPolyCache)(cacheOf(code, in).more).sites
				for i := range sites {
					site := &sites[i]
					if site.version != version {
						continue
					}
					if site.shape != nil && (*instExt)(unsafe.Add(unsafe.Pointer(owner.O), uintptr(site.offset))).shape != site.shape {
						continue
					}
					regStore(regs, in.A, Value{O: (*Object)(site.value.pointer())})
					regStore(regs, in.A+1, owner)
					pc++
					continue eval
				}
			}

		case bytecode.OpLoadMethodLazyDict:
			// LOAD_ATTR_METHOD_LAZY_DICT: lazyDictAbsent, written out.
			owner := regLoad(regs, in.B)
			c := cacheOf(code, in)
			if tp := owner.O.ObType; tp.TpVersionTag == c.version {
				if *(**DictObject)(unsafe.Add(unsafe.Pointer(owner.O), tp.layout.dictOffset)) == nil {
					regStore(regs, in.A, c.value.get())
					regStore(regs, in.A+1, owner)
					pc++
					continue
				}
			}

		case bytecode.OpLoadMethodWithValues:
			// LOAD_ATTR_METHOD_WITH_VALUES. The shape proves that owner has
			// no attribute of the name.
			owner := regLoad(regs, in.B)
			c := cacheOf(code, in)
			if owner.O.ObType.TpVersionTag == c.version {
				if ext := (*instExt)(unsafe.Add(unsafe.Pointer(owner.O), uintptr(c.auxVersion))); ext.shape == cacheShape(c) {
					regStore(regs, in.A, c.value.get())
					regStore(regs, in.A+1, owner)
					pc++
					continue
				}
			}

		case bytecode.OpLoadMethodNoDict:
			// LOAD_ATTR_METHOD_NO_DICT
			owner := regLoad(regs, in.B)
			c := cacheOf(code, in)
			if owner.O.ObType.TpVersionTag == c.version {
				regStore(regs, in.A, c.value.get())
				regStore(regs, in.A+1, owner)
				pc++
				continue
			}

		case bytecode.OpLoadMethodModule:
			// LOAD_ATTR_MODULE: OpLoadGlobalModule with the dict of a module.
			owner := regLoad(regs, in.B)
			c := cacheOf(code, in)
			if owner.O.ObType == &PyModule_Type && unsafe.Pointer(asModule(owner).mdDict.maKeys) == c.shapeOrBuiltins {
				if entry := cacheDictEntry(c); c.value.o.is(unsafe.Pointer(entry.meKey)) {
					v := entry.meValue
					regStore(regs, in.A, v)
					regStore(regs, in.A+1, NULL)
					pc++
					continue
				}
			}

		case bytecode.OpStoreAttrInstance:
			// STORE_ATTR_INSTANCE_VALUE. The version proves that the type has
			// object's __setattr__ and no data descriptor of the name.
			obj := regLoad(regs, in.A).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version {
				ext := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion)))
				if ext.shape == cacheShape(c) {
					if i := uint(c.index); i < uint(len(ext.shapeValues)) {
						ext.shapeValues[i] = regLoad(regs, in.C)
						pc++
						continue
					}
				}
			}

		case bytecode.OpStoreAttrAdd:
			// The attributes that a constructor sets, while there is room for
			// them: appendShapeValue, written out as in OpStoreAttr.
			obj := regLoad(regs, in.A).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version {
				ext, next := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion))), cacheShape(c)
				if n := len(ext.shapeValues); ext.shape != nil && next.parent == ext.shape && next.index == n && n < cap(ext.shapeValues) {
					values := ext.shapeValues[:n+1]
					values[n] = regLoad(regs, in.C)
					ext.shapeValues = values
					ext.shape = next
					pc++
					continue
				}
			}

		case bytecode.OpStoreAttrSlot:
			// STORE_ATTR_SLOT
			obj := regLoad(regs, in.A).O
			c := cacheOf(code, in)
			if obj.ObType.TpVersionTag == c.version {
				ext := (*instExt)(unsafe.Add(unsafe.Pointer(obj), uintptr(c.auxVersion)))
				if i := uint(c.index); i < uint(len(ext.slots)) {
					ext.slots[i] = regLoad(regs, in.C)
					pc++
					continue
				}
			}

		case bytecode.OpStoreAttr:
			obj := regs[in.A]
			value := regs[in.C]
			c := cacheOf(code, in)
			tp := Py_TYPE(obj)
			stored := false
			if isFunc(tp.TpSetattro, PyObject_GenericSetAttr) {
				for entryIndex := -1; !stored && entryIndex < 3; entryIndex++ {
					ce := c
					if entryIndex >= 0 {
						if !c.polymorphic {
							break
						}
						ce = &c.poly().entries[entryIndex]
						if ce.kind == cacheEmpty {
							break
						}
					}
					if !(cacheOwnerIs(ce, tp) && tp.TpVersionTag != 0 && tp.TpVersionTag == ce.version) {
						continue
					}
					if ce.kind != cacheStoreShape {
						if ce.kind == cacheStoreSlot {
							// STORE_ATTR_SLOT. A deletion (value NULL) is the full
							// protocol's.
							if !value.IsNULL() {
								if l := tp.layout; l != nil && l.extOffset != 0 && ce.index >= 0 {
									slots := instExtOf(obj, l).slots
									if int(ce.index) < len(slots) {
										slots[ce.index] = value
										stored = true
									}
								}
							}
						} else if ce.kind == cacheStoreDictHint {
							// instanceDictHintEntry, written out: Go inlines nothing
							// that large into a function this large.
							if l := tp.layout; l.dictOffset != 0 {
								if mp := *(**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset)); mp != nil && mp.maOwner == nil {
									if dk := mp.maKeys; dk.dkKind != DICT_KEYS_GENERAL && uint(ce.index) < uint(dk.dkNentries) {
										if ep := unicodeEntryAt(dk.dkEntries, int(ce.index)); ep.meKey == code.coNames.ObItem[in.B].O && (mp.maVersion&dictLazyWatch == 0 || Py_TYPE(value) != lazyImportType) {
											ep.meValue = value
											stored = true
										}
									}
								}
							}
						} else if ce.kind == cacheStoreAdd && !value.IsNULL() {
							// The attributes that a constructor sets, while there
							// is room for them. appendShapeValue, written out for
							// this case: a call would make this function's frame
							// larger and every loop slower.
							if l := tp.layout; layoutHasManagedExtDict(l) {
								ext, next := instExtOf(obj, l), cacheShape(ce)
								if n := len(ext.shapeValues); next != nil && ext.shape != nil && next.parent == ext.shape && next.index == n && n < cap(ext.shapeValues) {
									ext.shapeValues = ext.shapeValues[:n+1]
									ext.shapeValues[n] = value
									ext.shape = next
									stored = true
								}
							}
						}
						continue
					}
					l := Py_TYPE(obj).layout
					if !layoutHasManagedExtDict(l) {
						break
					}
					ext := instExtOf(obj, l)
					if ext.shape == nil {
						break
					}
					if ext.shape == cacheShape(ce) && ce.index >= 0 && int(ce.index) < len(ext.shapeValues) {
						ext.shapeValues[ce.index] = value
						stored = true
					}
				}
			}
			if stored {
				pc++
				continue
			}

		case bytecode.OpNegative:
			v := regs[in.B]
			if v.O == floatObject {
				regs[in.A] = MakeFloat(-v.inlineFloat())
				pc++
				continue
			}
			if v.isSmallInt() {
				i := v.smallInt()
				if i != math.MinInt64 {
					regs[in.A] = MakeInt(-i)
					pc++
					continue
				}
			}

		case bytecode.OpPositive:
			v := regs[in.B]
			if v.isSmallInt() || v.O == floatObject {
				regs[in.A] = v
				pc++
				continue
			}

		case bytecode.OpInvert:
			v := regs[in.B]
			if v.isSmallInt() {
				regs[in.A] = MakeInt(^v.smallInt())
				pc++
				continue
			}

		case bytecode.OpNot, bytecode.OpToBool:
			v := regs[in.B]
			truth := false
			fast := true
			switch {
			case Is(v, Py_True):
				truth = true
			case Is(v, Py_False), Is(v, Py_None):
				truth = false
			case v.isSmallInt():
				truth = v.smallInt() != 0
			case v.O == floatObject:
				truth = v.inlineFloat() != 0
			case Py_TYPE(v) == &PyUnicode_Type:
				truth = PyUnicode_GET_LENGTH(asStr(v)) != 0
			case Py_TYPE(v) == &PyList_Type:
				truth = PyList_GET_SIZE(asList(v)) != 0
			case Py_TYPE(v) == &PyTuple_Type:
				truth = PyTuple_GET_SIZE(asTuple(v)) != 0
			case Py_TYPE(v) == &PyDict_Type, Py_TYPE(v) == &PyFrozenDict_Type:
				truth = asDict(v).maUsed != 0
			default:
				fast = false
			}
			if fast {
				if in.Op == bytecode.OpNot {
					truth = !truth
				}
				regs[in.A] = PyBool_FromLong(truth)
				pc++
				continue
			}
			if Py_TYPE(v).methods != nil {
				goto enterMethod
			}

		case bytecode.OpGetLen:
			v := regs[in.B]
			n := 0
			fast := true
			switch Py_TYPE(v) {
			case &PyList_Type:
				n = PyList_GET_SIZE(asList(v))
			case &PyTuple_Type:
				n = PyTuple_GET_SIZE(asTuple(v))
			case &PyUnicode_Type:
				n = PyUnicode_GET_LENGTH(asStr(v))
			case &PyDict_Type, &PyFrozenDict_Type:
				n = asDict(v).maUsed
			default:
				fast = false
			}
			if fast {
				regs[in.A] = MakeInt(int64(n))
				pc++
				continue
			}

		case bytecode.OpUnpackSequence:
			seq := regs[in.B]
			n := int(in.C)
			var t []Value
			if seq.O != nil && seq.O != smallIntObject && seq.O != floatObject {
				switch seq.O.ObType {
				case &PyTuple_Type:
					t = asTuple(seq).ObItem
				case &PyList_Type:
					t = asList(seq).ObItem
				}
			}
			if t != nil && len(t) == n {
				to := in.A
				for i, v := range t {
					regStore(regs, to+int32(i), v)
				}
				pc++
				continue
			}

		case bytecode.OpListAppend:
			// LIST_APPEND (_PyList_AppendTakeRef), with room in the list's
			// array; the driver grows it.
			if l := regs[in.A]; Py_TYPE(l) == &PyList_Type {
				list := asList(l)
				if n := len(list.ObItem); list.allocated > n {
					list.ObItem = list.ObItem[:n+1]
					list.ObItem[n] = regs[in.B]
					pc++
					continue
				}
			}

		case bytecode.OpMatchMapping:
			regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_MAPPING != 0)
			pc++
			continue

		case bytecode.OpMatchSequence:
			regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_SEQUENCE != 0)
			pc++
			continue

		// Cold padding: every opcode value is present once, so this switch
		// stays dense enough for Go to compile it as a jump table.
		case bytecode.OpLoadFromDictOrDeref, bytecode.OpMakeCell, bytecode.OpDeleteName, bytecode.OpDeleteGlobal, bytecode.OpLoadFromDictOrGlobals, bytecode.OpLoadLocals:
		case bytecode.OpLoadSpecial:
			// The method of the last type (cacheSpecial).
			if v, c := regs[in.B], cacheOf(code, in); c.kind == cacheSpecial {
				if tp := Py_TYPE(v); c.owner.is(unsafe.Pointer(tp)) && tp.TpVersionTag != 0 && tp.TpVersionTag == c.version {
					regs[in.A] = c.value.get()
					regs[in.A+1] = v
					pc++
					continue
				}
			}

		case bytecode.OpLoadSuperAttr:
			// A method for a call, found for the class and the type of self before
			// (superLookupCached).
			if c, args := cacheOf(code, in), regs[in.B:in.B+3]; c.kind == cacheSuperInstance && c.index != 0 && in.Flags&1 != 0 {
				if self := args[2]; self.O != nil && args[0].O == &PySuper_Type.Object && c.entry.is(unsafe.Pointer(args[1].O)) && !ts.monitoringActive {
					if tp := self.O.ObType; c.owner.is(unsafe.Pointer(tp)) && tp.TpVersionTag != 0 && tp.TpVersionTag == c.version {
						regs[in.A] = c.value.get()
						regs[in.A+1] = self
						pc++
						continue
					}
				}
			}

		case bytecode.OpSetupAnnotations, bytecode.OpDeleteAttr, bytecode.OpDeleteItem:
		case bytecode.OpGetAIter, bytecode.OpGetAwaitable:
		case bytecode.OpEndAsyncFor, bytecode.OpCall, bytecode.OpCallEx, bytecode.OpLoadBuildClass, bytecode.OpMakeFunction:
		case bytecode.OpIntrinsic2, bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildMap:
		case bytecode.OpBuildString, bytecode.OpBuildSlice, bytecode.OpBuildInterpolation, bytecode.OpBuildTemplate:
		case bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate, bytecode.OpDictMerge, bytecode.OpConvertValue:
		case bytecode.OpFormatSimple, bytecode.OpFormatWithSpec, bytecode.OpUnpackEx, bytecode.OpCleanupThrow:
		case bytecode.OpRaise, bytecode.OpReraise, bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch:
		case bytecode.OpWithExceptStart, bytecode.OpImportName, bytecode.OpImportFrom, bytecode.OpMatchClass, bytecode.OpMatchKeys, bytecode.OpBinarySlice:
		case bytecode.OpStoreSlice:
			// OpNop is the first and OpCallNative the last value of an Op, so Go
			// proves that every operation is in the jump table.
		}
		return frame, pc + 1, regs

	enterMethod:
		// A special method in Python: the case of OpCallNative has the call
		// (enterSpecialOf). One place for all the instructions that come here:
		// each that goes on by itself is one more way into the dispatch, and Go
		// stores more of the loop's variables there on amd64.
		ts.enterOp, in.Op = in.Op, bytecode.OpEnterSpecial
		continue

	insertKey:
		// insert_combined_dict for in, a STORE_SUBSCR or MAP_ADD whose probe has
		// ended at the slot of the indices: while the table holds one more entry
		// (which one made by new_keys_room may not, though dk_usable says so) and
		// nothing was deleted from it, since a new key takes the place of a
		// deleted one (find_empty_slot). The operands are read again here, so that
		// the probes need not keep them.
		{
			mp, key, value := asDict(regs[in.A]), regs[in.B], regs[in.C]
			dk := mp.maKeys
			n := dk.dkNentries
			if n >= dk.dkRoom || int(dk.dkUsable)+mp.maUsed != USABLE_FRACTION(1<<dk.dkLog2Size) {
				return frame, pc + 1, regs
			}
			// The probe of an int is one of a general table, that of a str one of
			// a table of str keys.
			var ep *PyDictUnicodeEntry
			if key.O == smallIntObject {
				e := generalEntryAt(dk.dkEntries, int(n))
				e.meHash = key.N
				ep = &e.PyDictUnicodeEntry
			} else if asStr(key).hash == -1 {
				return frame, pc + 1, regs
			} else {
				ep = unicodeEntryAt(dk.dkEntries, int(n))
			}
			*(*int8)(unsafe.Add(dk.dkIndices, slot)) = int8(n)
			ep.meKey = key.O
			ep.meValue = value
			dk.dkUsable--
			dk.dkNentries++
			mp.maUsed++
			mp.maVersion += dictVersionIncrement
			pc++
			continue
		}

	jumpOnValue:
		// in is a JumpIfTrue or JumpIfFalse on a value that is no bool, no small
		// int and not None. Each kind of value goes to one of the two ends
		// itself: where they meet, Go would load the addresses of all types.
		{
			cond := registerOf(regs, in.A)
			switch tp := cond.O.ObType; {
			case tp == &PyUnicode_Type:
				if len((*StrObject)(unsafe.Pointer(cond.O)).data) != 0 {
					goto jumpOnTrue
				}
				goto jumpOnFalse
			case tp == &PyList_Type:
				if len((*ListObject)(unsafe.Pointer(cond.O)).ObItem) != 0 {
					goto jumpOnTrue
				}
				goto jumpOnFalse
			case tp == &PyTuple_Type:
				if len((*TupleObject)(unsafe.Pointer(cond.O)).ObItem) != 0 {
					goto jumpOnTrue
				}
				goto jumpOnFalse
			case tp == &PyDict_Type, tp == &PyFrozenDict_Type:
				if (*DictObject)(unsafe.Pointer(cond.O)).maUsed != 0 {
					goto jumpOnTrue
				}
				goto jumpOnFalse
			case cond.O == floatObject:
				if cond.inlineFloat() != 0 {
					goto jumpOnTrue
				}
				goto jumpOnFalse
			case tp.NbBool != nil || tp.MpLength != nil || tp.SqLength != nil:
				if tp == &PyBytes_Type {
					if len((*PyBytesObject)(unsafe.Pointer(cond.O)).obSval) != 0 {
						goto jumpOnTrue
					}
					goto jumpOnFalse
				}
				if tp == &PySet_Type || tp == &PyFrozenSet_Type {
					if (*PySetObject)(unsafe.Pointer(cond.O)).used != 0 {
						goto jumpOnTrue
					}
					goto jumpOnFalse
				}
				if tp.methods != nil {
					goto enterMethod
				}
				return frame, pc + 1, regs
			}
			// PyObject_IsTrue: an object is true when its type has nothing to
			// say.
			goto jumpOnTrue
		}

	jumpOnTrue:
		if in.Op == bytecode.OpJumpIfTrue {
			pc = int(in.B)
			continue
		}
		pc++
		continue

	jumpOnFalse:
		if in.Op == bytecode.OpJumpIfFalse {
			pc = int(in.B)
			continue
		}
		pc++
		continue

		// The ends of the comparisons of ints with their jump: in is one that was
		// true, or false. The number of a constant is in its register already.
	compareTrue:
		*registerOf(regs, in.A) = Value{O: &_Py_TrueStruct.Object}
		if jump := instrAfter(in, 1); jump.Op == bytecode.OpJumpIfTrue {
			pc = int(jump.B)
		} else {
			pc += 2
		}
		continue

	compareFalse:
		*registerOf(regs, in.A) = Value{O: &_Py_FalseStruct.Object}
		if jump := instrAfter(in, 1); jump.Op == bytecode.OpJumpIfFalse {
			pc = int(jump.B)
		} else {
			pc += 2
		}
		continue

	compareConstTrue:
		{
			// The constant first: the result may have its register.
			constant, result := registerOf(regs, in.C>>16), registerOf(regs, in.A)
			result.N = 0
			constant.O, result.O = smallIntObject, &_Py_TrueStruct.Object
		}
		if jump := instrAfter(in, 2); jump.Op == bytecode.OpJumpIfTrue {
			pc = int(jump.B)
		} else {
			pc += 3
		}
		continue

	compareConstFalse:
		{
			// The constant first: the result may have its register.
			constant, result := registerOf(regs, in.C>>16), registerOf(regs, in.A)
			result.N = 0
			constant.O, result.O = smallIntObject, &_Py_FalseStruct.Object
		}
		if jump := instrAfter(in, 2); jump.Op == bytecode.OpJumpIfFalse {
			pc = int(jump.B)
		} else {
			pc += 3
		}
		continue
	}
}

// exactFloat64Int reports whether the int i converts to a float64 exactly
// (|i| <= 2**53), where every correctly rounded conversion, PyLong_AsDouble's
// among them, gives the same double.
func exactFloat64Int(i int64) bool {
	return i >= -1<<53 && i <= 1<<53
}
