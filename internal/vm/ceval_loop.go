// Translates the interpreter loop of Python/ceval.c and the instructions
// of Python/bytecodes.c of CPython 3.15.3 to orochi's register bytecode
// (internal/bytecode). Each case names the CPython instruction it stands
// for; its behavior and error messages are that instruction's.
//
// orochi: there is no tier 2. Attribute, method and global instructions have
// per-instruction inline caches (inlinecache.go); the events of
// sys.monitoring and sys.settrace are monitoring.go's.

package vm

import (
	"math"
	"math/bits"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// The error messages of Python/ceval_macros.h.
const (
	NAME_ERROR_MSG         = "name '%.200s' is not defined"
	UNBOUNDLOCAL_ERROR_MSG = "cannot access local variable '%s' where it is not associated with a value"
	UNBOUNDFREE_ERROR_MSG  = "cannot access free variable '%s' where it is not associated with a value in enclosing scope"
)

// _Py_EnterRecursivePy counts a Python frame, raising RecursionError when
// there are too many.
func _Py_EnterRecursivePy(ts *ThreadState) bool {
	ts.pyRecursionRemaining--
	return ts.pyRecursionRemaining < 0 && _Py_CheckRecursiveCallPy(ts) != 0
}

// _Py_LeaveRecursiveCallPy ends a frame that _Py_EnterRecursivePy counted.
func _Py_LeaveRecursiveCallPy(ts *ThreadState) { ts.pyRecursionRemaining++ }

// binaryOps are the binary operations of OpAdd to OpInplaceMatrixMultiply,
// in order (CPython's _PyEval_BinaryOps). orochi: init fills it and
// conversionFuncs, because the operations reach the evaluation loop, which
// reads both: as initializers they would depend on themselves.
var binaryOps [26]func(ts *ThreadState, v, w Value) Value

// conversionFuncs are the conversions of OpConvertValue (CPython's
// _PyEval_ConversionFuncs).
var conversionFuncs [4]func(ts *ThreadState, v Value) Value

func init() {
	binaryOps = [...]func(ts *ThreadState, v, w Value) Value{
		PyNumber_Add,
		PyNumber_Subtract,
		PyNumber_Multiply,
		PyNumber_TrueDivide,
		PyNumber_FloorDivide,
		PyNumber_Remainder,
		func(ts *ThreadState, v, w Value) Value { return PyNumber_Power(ts, v, w, Py_None) },
		PyNumber_Lshift,
		PyNumber_Rshift,
		PyNumber_And,
		PyNumber_Or,
		PyNumber_Xor,
		PyNumber_MatrixMultiply,
		PyNumber_InPlaceAdd,
		PyNumber_InPlaceSubtract,
		PyNumber_InPlaceMultiply,
		PyNumber_InPlaceTrueDivide,
		PyNumber_InPlaceFloorDivide,
		PyNumber_InPlaceRemainder,
		func(ts *ThreadState, v, w Value) Value { return PyNumber_InPlacePower(ts, v, w, Py_None) },
		PyNumber_InPlaceLshift,
		PyNumber_InPlaceRshift,
		PyNumber_InPlaceAnd,
		PyNumber_InPlaceOr,
		PyNumber_InPlaceXor,
		PyNumber_InPlaceMatrixMultiply,
	}
	conversionFuncs = [4]func(ts *ThreadState, v Value) Value{
		nil, PyObject_Str, PyObject_Repr, PyObject_ASCII,
	}
}

// inlineGenFrame prepares the frame of receiver, an exact generator or
// coroutine that SEND or FOR_ITER can run in this evaluation loop, and
// links it behind frame. It returns nil when the receiver does not have
// the type and state CPython's inline form requires. A suspended frame
// waits at its Yield, whose output receives v before execution resumes
// after it, as gen_send_ex2 does.
func inlineGenFrame(ts *ThreadState, frame *_PyInterpreterFrame, receiver, v Value, forIter bool) *_PyInterpreterFrame {
	if forIter {
		if !PyGen_CheckExact(receiver) {
			return nil
		}
	} else if !PyGen_CheckExact(receiver) && !PyCoro_CheckExact(receiver) &&
		(receiver.N != anextIter || !PyAsyncGen_CheckExact(receiver)) {
		return nil
	}
	gen := _PyGen_CAST(receiver)
	if gen.giFrameState >= FRAME_EXECUTING {
		return nil
	}
	genFrame := gen.iframe()
	if gen.giFrameState != FRAME_CREATED {
		if v.IsNULL() {
			v = Py_None
		}
		code := _PyFrame_GetCode(genFrame)
		yield := code.code[genFrame.instrPtr]
		genFrame.localsplus[yield.A] = v
	}
	genFrame.instrPtr++
	gen.giFrameState = FRAME_EXECUTING
	gen.running(ts)
	genFrame.previous = frame
	genFrame.special &^= frameEntry
	ts.currentFrame = genFrame
	return genFrame
}

// The ways the loop goes on after an instruction fails: CPython's labels.
const (
	loopError      = iota // error: add a traceback entry, then unwind
	loopUnwind            // exception_unwind: find a handler
	loopExitUnwind        // exit_unwind: leave the frame with the exception
)

// throwIntoFrame reports the PY_THROW event of the exception that gen.throw()
// raises where frame waits. aotError says that a call of compiled code raised
// it instead (AOTContinueError, aot.go).
//
//go:noinline
func throwIntoFrame(ts *ThreadState, frame *_PyInterpreterFrame, aotError bool) {
	ensureCodeInstrumentation(ts.interp, cast[PyCodeObject](frame.fExecutable))
	if !aotError {
		monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_PY_THROW, frame.instrPtr)
		monitoringThrown(frame, frame.instrPtr)
	}
}

// _PyEval_EvalFrameDefault is the interpreter loop. It runs frame, and the
// Python frames it calls, until frame returns, yields or raises. at is 0, or
// what evalFast returned beside frame when _PyEval_EvalFrame has begun the
// evaluation, which this ends.
func _PyEval_EvalFrameDefault(ts *ThreadState, frame *_PyInterpreterFrame, throwflag bool, at int) Value {
	var (
		regs []Value
		pc   int
		mode = -1 // the exception-handler state, used only after a failure
	)
	if at != 0 {
		// evalFast has done nothing of the instruction before at, and does
		// nothing of it again, so the loop has no other way in than its own.
		pc, regs = at-1, frame.localsplus
		if at == evalFastFailed {
			pc, mode = frame.instrPtr, loopError
			goto handle
		}
		goto resume
	}
	if _Py_EnterRecursiveCallTstate(ts, "") != 0 {
		_PyEval_FrameClearAndPop(ts, frame)
		return NULL
	}
	// Push frame
	frame.special |= frameEntry
	frame.previous = ts.currentFrame
	ts.currentFrame = frame

	if throwflag {
		// support for generator.throw()
		// orochi: and for the frame of compiled code whose callee raised
		// (AOTContinueError, aot.go), which is no throw: the interpreter
		// reports the error at the call, with no PY_THROW event.
		aotError := ts.aotThrow
		ts.aotThrow = false
		if _Py_EnterRecursivePy(ts) {
			_Py_LeaveRecursiveCallPy(ts)
			dying := frame
			ts.currentFrame = dying.previous
			_PyEval_FrameClearAndPop(ts, dying)
			_Py_LeaveRecursiveCallTstate(ts)
			return NULL
		}
		mode = loopError
		if ts.monitoringActive {
			throwIntoFrame(ts, frame, aotError)
		}
		_, _, regs, pc = loadFrame(frame)
	} else {
		// start_frame:
		pc = frame.instrPtr
		ts.pyRecursionRemaining--
		// The breaker word holds the monitoring bit too, so the frame entries
		// of the driver, like evalFast's, test one load when there is neither
		// pending work nor monitoring.
		if ts.pyRecursionRemaining < 0 && _Py_CheckRecursiveCallPy(ts) != 0 {
			mode = loopExitUnwind
		} else if ts.entryBreaker() {
			var entryFailed bool
			pc, entryFailed = resumeWork(ts, frame, pc)
			if entryFailed {
				mode = loopError
			}
		}
		regs = frame.localsplus
		if mode < 0 {
			pc = skipInitialNop(instrAt(cast[PyCodeObject](frame.fExecutable).code, pc), pc)
		}
	}

	if mode >= 0 {
		goto handle
	}

resume:
	for {
		frame, pc, regs = evalFast(ts, frame, pc, regs)
		if pc == evalFastFailed {
			pc = frame.instrPtr
			mode = loopError
			goto handle
		}
		code := cast[PyCodeObject](frame.fExecutable)
		instrs := code.code
		// evalFast returns with pc after the pending instruction; the slow
		// switch below expects pc at that instruction.
		pc--
	redo:
		{
			in := instrAt(instrs, pc)
			frame.instrPtr = pc
			if framestressCheckReads(ts, code, instrs, regs, pc) {
				goto fail
			}
			if pairStatsEnabled {
				pairStatsCount(in.Op, in.Flags)
			}
			switch in.Op {
			case opMonitoring:
				// An instruction that has events: they run first, then the
				// instruction runs in its generic form, which is read from the
				// generic array of the code for this one dispatch (a case of
				// the switch, so that the dispatch of every other instruction
				// has no test for this one, and the loop that comes back to
				// the top of the trip keeps what the trips need in memory).
				// The cases with events after the instruction (jumps,
				// branches, calls) know this trip by runsGeneric.
				newpc, step := monitoringBeforeInstruction(ts, frame, pc)
				if step == monStepFailed {
					pc = newpc
					monitoringForgetStore(frame)
					frame.monPending = 0
					monitoringNotRun(code, regs, pc)
					goto fail
				}
				if step == monStepUnwind {
					pc = newpc
					mode = loopUnwind
					goto handle
				}
				if step == monStepRedirect {
					pc = newpc
					continue
				}
				instrs = code.coMonitoring.generic
				goto redo

			case bytecode.OpNop:

			case bytecode.OpMove:
				regStore(regs, in.A, regLoad(regs, in.B))
				for in.Flags&bytecode.InstrFlagMoveChain != 0 {
					pc++
					in = instrAt(instrs, pc)
					regStore(regs, in.A, regLoad(regs, in.B))
				}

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
								pc++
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

			case bytecode.OpAddConst, bytecode.OpSubtractConst:
				// A constant-operand form (bytecode.OpAddConst): small ints
				// here; every other operand in the Add or Subtract after it,
				// once the constant's register is written as LoadConst
				// writes it.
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

			case bytecode.OpLtConst, bytecode.OpLtConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() < c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpLeConst, bytecode.OpLeConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() <= c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpEqConst, bytecode.OpEqConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() == c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpNeConst, bytecode.OpNeConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() != c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpGtConst, bytecode.OpGtConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() > c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpGeConst, bytecode.OpGeConstIntJump:
				// A constant-operand comparison. With InstrFlagFusedBranch it also
				// takes the branch after the comparison.
				c := code.consts[in.C&0xffff]
				regStore(regs, in.C>>16, c)
				if lhs := regs[in.B]; lhs.isSmallInt() && c.isSmallInt() {
					res := PyBool_FromLong(lhs.smallInt() >= c.smallInt())
					regs[in.A] = res
					if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
						branch := instrAt(instrs, pc+2)
						if Is(res, Py_True) == (branch.Op == bytecode.OpJumpIfTrue) {
							pc = int(branch.B)
						} else {
							pc += 3
						}
						continue
					}
					pc += 2
					continue
				}
				pc++
				continue

			case bytecode.OpLoadInt:
				regStore(regs, in.A, MakeInt(int64(in.B)))

			case bytecode.OpLoadNone:
				regStore(regs, in.A, Py_None)

			case bytecode.OpLoadNull:
				regStore(regs, in.A, NULL)

			case bytecode.OpLoadCommonConstant: // LOAD_COMMON_CONSTANT
				regStore(regs, in.A, ts.interp.commonConsts[in.B])

			case bytecode.OpCheckFast: // LOAD_FAST_CHECK
				value := regLoad(regs, in.A)
				if value.IsNULL() {
					_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError, UNBOUNDLOCAL_ERROR_MSG,
						code.varNameAt(int(in.A)))
					goto fail
				}
				// Fast-name loads are a check followed by a copy. Running the
				// copy here avoids a second dispatch; it cannot fail or have
				// any other observable effect.
				if pc+1 < len(instrs) {
					next := instrAt(instrs, pc+1)
					if next.Op == bytecode.OpMove && int(next.B) == int(in.A) {
						regs[next.A] = value
						pc++
					}
				}

			case bytecode.OpDeleteFast: // DELETE_FAST
				if regs[in.A].IsNULL() {
					_PyEval_FormatExcCheckArg(ts, PyExc_UnboundLocalError, UNBOUNDLOCAL_ERROR_MSG,
						code.varNameAt(int(in.A)))
					goto fail
				}
				regs[in.A] = NULL

			case bytecode.OpLoadDeref: // LOAD_DEREF
				value := PyCell_GetRef(asCell(regs[in.B]))
				if value.IsNULL() {
					_PyEval_FormatExcUnbound(ts, code, int(in.B))
					goto fail
				}
				regs[in.A] = value

			case bytecode.OpStoreDeref: // STORE_DEREF
				PyCell_SET(asCell(regs[in.B]), regs[in.A])

			case bytecode.OpDeleteDeref: // DELETE_DEREF
				cell := asCell(regs[in.A])
				if PyCell_GET(cell).IsNULL() {
					_PyEval_FormatExcUnbound(ts, code, int(in.A))
					goto fail
				}
				PyCell_SET(cell, NULL)

			case bytecode.OpLoadFromDictOrDeref: // LOAD_FROM_DICT_OR_DEREF
				name := code.varNameAt(int(in.C))
				var value Value
				if PyMapping_GetOptionalItem(ts, regs[in.B], name, &value) < 0 {
					goto fail
				}
				if value.IsNULL() {
					value = PyCell_GetRef(asCell(regs[in.C]))
					if value.IsNULL() {
						_PyEval_FormatExcUnbound(ts, code, int(in.C))
						goto fail
					}
				} else if PyLazyImport_CheckExact(value) {
					value = _PyLazyImport_Reify(ts, value, name, regs[in.B])
					if value.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = value

			case bytecode.OpMakeCell: // MAKE_CELL
				// "initial" is probably NULL but not if it's an arg (or set
				// via the f_locals proxy before MAKE_CELL has run).
				initial := regs[in.A]
				regs[in.A] = PyCell_New(initial)

			case bytecode.OpLoadName: // LOAD_NAME
				var v Value
				if Is(objectValue(frame.fLocals), frame.fGlobals.value()) && (Py_TYPE(objectValue(frame.fLocals)) == &PyDict_Type || Py_TYPE(objectValue(frame.fLocals)) == &PyFrozenDict_Type) {
					// Module-level locals are the globals dict. When it is an
					// exact dict, the first two namespaces of LOAD_NAME are one
					// lookup, exactly the lookup LOAD_GLOBAL performs. A dict
					// subclass may override __getitem__, which LOAD_NAME calls
					// for the locals through PyMapping_GetOptionalItem and
					// skips for the globals (PyDict_GetItemRef), so it takes
					// _PyEval_LoadName. The hit tests are the same ones LOAD_GLOBAL
					// runs in line; the wrapper remains for misses and revalidation.
					name := code.nameAt(int(in.B))
					c := cacheOf(code, in)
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
					if !hit {
						v = loadGlobalWithCache(ts, frame.fGlobals, frame.fBuiltins, name, c, code, pc)
					}
				} else {
					v = _PyEval_LoadName(ts, frame, asStr(code.nameAt(int(in.B))))
				}
				if v.IsNULL() {
					goto fail
				}
				regs[in.A] = v

			case bytecode.OpStoreName: // STORE_NAME
				name := code.nameAt(int(in.B))
				ns := objectValue(frame.fLocals)
				if ns.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals found when storing %R", name)
					goto fail
				}
				var err int
				// orochi: CPython's STORE_NAME has no cache. Only module-level
				// code, whose locals are its globals, keeps one here, as
				// LOAD_NAME does: a class body runs once, and a cache of its
				// namespace would keep the namespace, and through its
				// __classdictcell__ the class, alive.
				if PyDict_CheckExact(ns) && Is(ns, frame.fGlobals.value()) {
					mp, c, value := asDict(ns), cacheOf(code, in), regs[in.A]
					stored := false
					// A lazy import object takes the generic store: the hit
					// writes the entry without invalidating the dict's caches.
					if c.kind == cacheGlobal && cacheGlobalsIs(c, mp) && !PyLazyImport_CheckExact(value) && unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
						if entry := cacheDictEntry(c); entry != nil && entry.meKey == name.O {
							entry.meValue = value
							stored = true
						}
					}
					if !stored {
						err = storeDictWithCache(ts, mp, name, value, c)
					}
				} else {
					err = PyObject_SetItem(ts, ns, name, regs[in.A])
				}
				if err != 0 {
					goto fail
				}

			case bytecode.OpDeleteName: // DELETE_NAME
				name := code.nameAt(int(in.B))
				ns := objectValue(frame.fLocals)
				if ns.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals when deleting %R", name)
					goto fail
				}
				if PyObject_DelItem(ts, ns, name) != 0 {
					_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
					goto fail
				}

			case bytecode.OpLoadGlobal, bytecode.OpLoadGlobalModule, bytecode.OpLoadGlobalBuiltin: // LOAD_GLOBAL
				name := code.nameAt(int(in.B))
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
				if !hit {
					v = loadGlobalWithCache(ts, frame.fGlobals, frame.fBuiltins, name, c, code, pc)
					if v.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = v
				if in.Flags&bytecode.InstrFlagFusedNext != 0 {
					next := instrAt(instrs, pc+1)
					regs[next.A] = NULL
					pc++
				}

			case bytecode.OpStoreGlobal: // STORE_GLOBAL
				if storeDictWithCache(ts, frame.fGlobals, code.nameAt(int(in.B)), regs[in.A], cacheOf(code, in)) != 0 {
					goto fail
				}

			case bytecode.OpDeleteGlobal: // DELETE_GLOBAL
				name := code.nameAt(int(in.B))
				err := PyDict_Pop(ts, frame.fGlobals.value(), name, nil)
				if err < 0 {
					goto fail
				}
				if err == 0 {
					_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
					goto fail
				}

			case bytecode.OpLoadFromDictOrGlobals: // LOAD_FROM_DICT_OR_GLOBALS
				name := code.nameAt(int(in.C))
				var v Value
				if PyMapping_GetOptionalItem(ts, regs[in.B], name, &v) < 0 {
					goto fail
				}
				if v.IsNULL() {
					v = _PyEval_LoadGlobal(ts, frame.fGlobals, frame.fBuiltins, name)
					if v.IsNULL() {
						goto fail
					}
				} else if PyLazyImport_CheckExact(v) {
					v = _PyLazyImport_Reify(ts, v, name, regs[in.B])
					if v.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = v

			case bytecode.OpLoadLocals: // LOAD_LOCALS
				l := objectValue(frame.fLocals)
				if l.IsNULL() {
					PyErr_SetString(ts, PyExc_SystemError, "no locals found")
					goto fail
				}
				regs[in.A] = l

			case bytecode.OpSetupAnnotations: // SETUP_ANNOTATIONS
				locals := objectValue(frame.fLocals)
				if locals.IsNULL() {
					PyErr_Format(ts, PyExc_SystemError, "no locals found when setting up annotations")
					goto fail
				}
				// check if __annotations__ in locals()...
				var annDict Value
				if PyMapping_GetOptionalItem(ts, locals, _Py_ID.__annotations__.value(), &annDict) < 0 {
					goto fail
				}
				if annDict.IsNULL() {
					if PyObject_SetItem(ts, locals, _Py_ID.__annotations__.value(), PyDict_New()) != 0 {
						goto fail
					}
				}

			case bytecode.OpLoadAttr, bytecode.OpLoadAttrInstance, bytecode.OpLoadAttrSlot, bytecode.OpLoadAttrNondescriptor,
				bytecode.OpLoadAttrClass, bytecode.OpLoadAttrModule, bytecode.OpLoadAttrInstances,
				bytecode.OpLoadAttrProperty: // LOAD_ATTR
				obj := regs[in.B]
				c := cacheOf(code, in)
				if c.kind == cacheEmpty || attrCacheFull(c) {
					attr := loadAttrCacheMiss(ts, obj, asStr(code.nameAt(int(in.C))), c, code, pc)
					if attr.IsNULL() {
						goto fail
					}
					regs[in.A] = attr
					break
				}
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
						case cacheAttrProperty:
							// LOAD_ATTR_PROPERTY: run the frame of fget as a call of it.
							fn := asFunction(ce.value.get())
							if callcode := fn.funcCode; ce.entry.is(unsafe.Pointer(callcode)) &&
								pushPythonInlineFrame(ts, frame, fn, obj, NULL) {
								frame = ts.currentFrame
								code = callcode
								instrs = code.code
								regs = frame.localsplus
								pc = int(code.coEntry) // skipInitialNop
								continue resume
							}
						}
					}
				}
				if !hit {
					if c.kind == cacheAttrProperty && c.backoff != 0 {
						if fn := missedProperty(ts, tp, asStr(code.nameAt(int(in.C)))); fn != nil && pushPythonInlineFrame(ts, frame, fn, obj, NULL) {
							c.backoff--
							frame = ts.currentFrame
							code = fn.funcCode
							instrs = code.code
							regs = frame.localsplus
							pc = int(code.coEntry) // skipInitialNop
							continue resume
						}
					}
					// loadAttrWithCache, written out: c is not full.
					name := asStr(code.nameAt(int(in.C)))
					if attr, hit = loadAttrCacheHitPolymorphic(ts, obj, c, name); !hit {
						attr = loadAttrCacheMiss(ts, obj, name, c, code, pc)
					}
					if attr.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = attr

			case bytecode.OpLoadMethod, bytecode.OpLoadMethodWithValues, bytecode.OpLoadMethodNoDict, bytecode.OpLoadMethodModule,
				bytecode.OpLoadMethodLazyDict, bytecode.OpLoadMethods: // LOAD_ATTR with the method flag
				owner := regs[in.B]
				c := cacheOf(code, in)
				var meth Value
				isMeth := 0
				hit := false
				tp := Py_TYPE(owner)
				if c.kind == cacheModuleAttr {
					meth, hit = moduleAttrCacheHit(owner, c, asStr(code.nameAt(int(in.C))))
				} else if c.kind == cacheAttrMethod && cacheShape(c) == nil && attrCacheTypeValid(c, tp) {
					// The monomorphic method-descriptor hit of a type whose
					// instances have no attribute dict: str.upper, list.append
					// and the other calls that dominate built-in method use.
					meth, isMeth, hit = c.value.get(), 1, true
				} else if !attrCacheFull(c) {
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
						if !(cacheOwnerIs(ce, tp) && tp.TpVersionTag != 0 && tp.TpVersionTag == ce.version) || (ce.kind != cacheAttrMethod && ce.kind != cacheAttrClass && ce.kind != cacheAttrInstance && ce.kind != cacheAttrMethodLazyDict) {
							continue
						}
						if ce.kind == cacheAttrMethodLazyDict {
							if lazyDictAbsent(owner, tp.layout) {
								meth, isMeth, hit = ce.value.get(), 1, true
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
							}
						}
					}
				}
				if !hit {
					isMeth = loadMethodWithCache(ts, owner, asStr(code.nameAt(int(in.C))), c, &meth, code, pc)
					if meth.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = meth
				if isMeth != 0 {
					// We can bypass temporary bound method object.
					regs[in.A+1] = owner
				} else {
					regs[in.A+1] = NULL
				}
				if in.Flags&bytecode.InstrFlagFusedCall != 0 && isMeth != 0 && Py_IS_TYPE(meth, &PyMethodDescr_Type) {
					next := instrAt(instrs, pc+1)
					base, nargs := int(next.B), int(next.C)
					args := regs[base+1 : base+2+nargs]
					// The call, not the method load, is the instruction at which an
					// error or an eval-breaker sweep belongs. Advancing instrPtr before
					// the call also makes the ordinary increment skip it.
					pc++
					frame.instrPtr = pc
					framestressBeforeCall(ts)
					var res Value
					if direct, ok := callMethodDescrFast(ts, meth, args, nil); ok {
						res = direct
					} else {
						res = cast[PyMethodDescrObject](meth.O).vectorcall(ts, meth, args, nil)
					}
					res = _Py_CheckFunctionResult(ts, meth, res, "")
					if res.IsNULL() {
						goto fail
					}
					if !ts.evalBreaker() {
						regs[next.A] = res
					} else if storeAfterPeriodics(ts, pc, regs, next.A, res) != 0 {
						goto fail
					}
				}

			case bytecode.OpStoreAttr, bytecode.OpStoreAttrInstance, bytecode.OpStoreAttrAdd, bytecode.OpStoreAttrSlot: // STORE_ATTR
				obj := regs[in.A]
				value := regs[in.C]
				c := cacheOf(code, in)
				tp := Py_TYPE(obj)
				stored := false
				if isFunc(tp.TpSetattro, PyObject_GenericSetAttr) && !attrCacheFull(c) {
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
						ext, active := instanceShapeStorage(obj)
						if !active {
							break
						}
						switch ce.kind {
						case cacheStoreShape:
							if ext.shape == cacheShape(ce) && ce.index >= 0 && int(ce.index) < len(ext.shapeValues) {
								ext.shapeValues[ce.index] = value
								stored = true
							}
						case cacheStoreAdd:
							next := cacheShape(ce)
							if next != nil && next.parent == ext.shape && next.index >= 0 {
								appendShapeValue(ext, next, value)
								stored = true
							}
						}
					}
				}
				if !stored && storeAttrWithCache(ts, obj, asStr(code.nameAt(int(in.B))), value, code, pc) != 0 {
					goto fail
				}

			case bytecode.OpDeleteAttr: // DELETE_ATTR
				if PyObject_DelAttr(ts, regs[in.A], code.nameAt(int(in.B))) != 0 {
					goto fail
				}

			case bytecode.OpLoadSuperAttr: // LOAD_SUPER_ATTR
				if !loadSuperAttr(ts, code, regs, in, pc) {
					goto fail
				}

			case bytecode.OpLoadSpecial: // LOAD_SPECIAL
				owner := regs[in.B]
				special := &_Py_SpecialMethods[in.C]
				var meth, self Value
				tp, version := Py_TYPE(owner), uint32(0)
				if c := cacheOf(code, in); attrCacheMayFill(c) && assign_version_tag(ts, tp) {
					version = tp.TpVersionTag
				}
				err := _PyObject_LookupSpecialMethod(ts, _Py_SpecialMethodName(int(in.C)), owner, &meth, &self)
				if err <= 0 {
					if err == 0 {
						errfmt := special.error
						if _PyEval_SpecialMethodCanSuggest(ts, owner, int(in.C)) {
							errfmt = special.errorSuggestion
						}
						PyErr_Format(ts, PyExc_TypeError, errfmt, owner)
					}
					goto fail
				}
				if version != 0 && version == tp.TpVersionTag && !self.IsNULL() {
					// orochi: evalFast takes it from there the next time.
					c := cacheOf(code, in)
					noteAttrCacheFill(c)
					c.publishBorrowed(unsafe.Pointer(tp), nil, meth)
					c.version = version
					c.kind = cacheSpecial
				}
				regs[in.A] = meth
				regs[in.A+1] = self

			case bytecode.OpGetItem: // BINARY_OP NB_SUBSCR
				container, key := regs[in.B], regs[in.C]
				if tp := Py_TYPE(container); tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
					noteItem(ts, tp)
					c := cacheOf(code, in)
					if c.kind == cacheGetItemPy && attrCacheTypeValid(c, tp) {
						// BINARY_OP_SUBSCR_GETITEM: run the frame of __getitem__ as
						// a call of it.
						fn := asFunction(c.value.get())
						if callcode := fn.funcCode; c.entry.is(unsafe.Pointer(callcode)) &&
							pushPythonInlineFrame(ts, frame, fn, container, key) {
							frame = ts.currentFrame
							code = callcode
							instrs = code.code
							regs = frame.localsplus
							pc = int(code.coEntry) // skipInitialNop
							continue
						}
					}
					fillGetItemCache(ts, c, container, code, pc)
				}
				var res Value
				handled := false
				if key.isSmallInt() && Py_TYPE(container) == &PyList_Type {
					lst := asList(container)
					i := int(key.smallInt())
					if i < 0 {
						i += len(lst.ObItem)
					}
					if uint(i) < uint(len(lst.ObItem)) {
						res, handled = lst.ObItem[i], true
					}
				}
				if !handled {
					res, handled = quietGetItem(ts, container, key)
				}
				if !handled {
					res = PyObject_GetItem(ts, container, key)
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpStoreItem: // STORE_SUBSCR
				container, key, value := regs[in.A], regs[in.B], regs[in.C]
				err, handled := 0, false
				if key.isSmallInt() && Py_TYPE(container) == &PyList_Type {
					lst := asList(container)
					i := int(key.smallInt())
					if i < 0 {
						i += len(lst.ObItem)
					}
					if uint(i) < uint(len(lst.ObItem)) {
						lst.ObItem[i] = value
						handled = true
					}
				}
				if !handled {
					err, handled = quietSetItem(ts, container, key, value)
				}
				if !handled {
					err = PyObject_SetItem(ts, container, key, value)
				}
				if err != 0 {
					goto fail
				}

			case bytecode.OpBinarySlice: // BINARY_SLICE
				// container[start:stop]: _BINARY_SLICE builds the slice and
				// calls PyObject_GetItem. An exact list, str, tuple or bytes
				// with inline integer bounds is sliced without making the
				// slice object, as the subscript of its type would.
				container, start, stop := regs[in.B], regs[in.C], regs[in.C+1]
				var res Value
				if Py_TYPE(container) == &PyList_Type {
					if si, so, ok := smallSliceBounds(start, stop); ok {
						res = list_slice_wrap(ts, asList(container), si, so, 1)
						if res.IsNULL() {
							goto fail
						}
					}
				} else if si, so, ok := smallSliceBounds(start, stop); ok {
					res = binarySlice(container, si, so)
				}
				if res.IsNULL() {
					slice := PySlice_New(start, stop, NULL)
					if slice.IsNULL() {
						goto fail
					}
					var handled bool
					if res, handled = quietGetItem(ts, container, slice); !handled {
						res = PyObject_GetItem(ts, container, slice)
					}
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res

			case bytecode.OpStoreSlice: // STORE_SLICE
				// container[start:stop] = value, as _STORE_SLICE does with
				// PyObject_SetItem. An exact list assigned an exact list or
				// tuple with inline integer bounds skips the slice object
				// (list_ass_subscript's step 1 case).
				container, start, stop, value := regs[in.A], regs[in.B], regs[in.B+1], regs[in.C]
				if Py_TYPE(container) == &PyList_Type && (Py_TYPE(value) == &PyList_Type || Py_TYPE(value) == &PyTuple_Type) {
					if si, so, ok := smallSliceBounds(start, stop); ok {
						lst := asList(container)
						PySlice_AdjustIndices(len(lst.ObItem), &si, &so, 1)
						if list_ass_slice(ts, lst, si, so, value) != 0 {
							goto fail
						}
						break
					}
				}
				slice := PySlice_New(start, stop, NULL)
				if slice.IsNULL() {
					goto fail
				}
				err, handled := quietSetItem(ts, container, slice, value)
				if !handled {
					err = PyObject_SetItem(ts, container, slice, value)
				}
				if err != 0 {
					goto fail
				}

			case bytecode.OpDeleteItem: // DELETE_SUBSCR
				err, handled := quietSetItem(ts, regs[in.A], regs[in.B], NULL)
				if !handled {
					err = PyObject_DelItem(ts, regs[in.A], regs[in.B])
				}
				if err != 0 {
					goto fail
				}

			case bytecode.OpNegative: // UNARY_NEGATIVE
				res := PyNumber_Negative(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpPositive: // INTRINSIC_UNARY_POSITIVE
				res := PyNumber_Positive(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpInvert: // UNARY_INVERT
				res := PyNumber_Invert(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpNot: // TO_BOOL, UNARY_NOT
				v := regs[in.B] // before the lookup, whose __eq__ of a key can write the register
				noteTruth(ts, Py_TYPE(v))
				err := PyObject_IsTrue(ts, v)
				if err < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(err == 0)

			case bytecode.OpToBool: // TO_BOOL
				v := regs[in.B] // before the lookup, whose __eq__ of a key can write the register
				noteTruth(ts, Py_TYPE(v))
				err := PyObject_IsTrue(ts, v)
				if err < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(err != 0)

			case bytecode.OpAdd, bytecode.OpSubtract:
				lhs, rhs := regs[in.B], regs[in.C]
				if lhs.O == floatObject && rhs.O == floatObject {
					a, b := lhs.inlineFloat(), rhs.inlineFloat()
					if in.Op == bytecode.OpAdd {
						regs[in.A] = MakeFloat(a + b)
					} else {
						regs[in.A] = MakeFloat(a - b)
					}
					break
				}
				if lhs.isSmallInt() && rhs.isSmallInt() {
					a, b := lhs.smallInt(), rhs.smallInt()
					if in.Op == bytecode.OpAdd {
						if s := a + b; (s > a) == (b > 0) {
							regs[in.A] = MakeInt(s)
							break
						}
					} else if s := a - b; (s < a) == (b > 0) {
						regs[in.A] = MakeInt(s)
						break
					}
				}
				res, handled := quietFloatArith(in.Op, lhs, rhs)
				if !handled {
					res, handled = quietBinaryOp(ts, in.Op, lhs, rhs)
				}
				if !handled {
					if in.Op == bytecode.OpAdd {
						res = PyNumber_Add(ts, lhs, rhs)
					} else {
						res = PyNumber_Subtract(ts, lhs, rhs)
					}
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpMultiply, bytecode.OpTrueDivide, bytecode.OpFloorDivide,
				bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift, bytecode.OpRshift,
				bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor, bytecode.OpMatrixMultiply,
				bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
				bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide,
				bytecode.OpInplaceRemainder, bytecode.OpInplacePower, bytecode.OpInplaceLshift,
				bytecode.OpInplaceRshift, bytecode.OpInplaceAnd, bytecode.OpInplaceOr,
				bytecode.OpInplaceXor, bytecode.OpInplaceMatrixMultiply: // BINARY_OP
				lhs, rhs := regs[in.B], regs[in.C]
				if lhs.O == floatObject && rhs.O == floatObject {
					a, b := lhs.inlineFloat(), rhs.inlineFloat()
					base := in.Op
					if base >= bytecode.OpInplaceAdd {
						base -= bytecode.OpInplaceAdd - bytecode.OpAdd
					}
					done := true
					switch base {
					case bytecode.OpAdd:
						regs[in.A] = MakeFloat(a + b)
					case bytecode.OpSubtract:
						regs[in.A] = MakeFloat(a - b)
					case bytecode.OpMultiply:
						regs[in.A] = MakeFloat(a * b)
					case bytecode.OpTrueDivide:
						if b != 0 {
							regs[in.A] = MakeFloat(a / b)
						} else {
							done = false
						}
					default:
						done = false
					}
					if done {
						break
					}
				}
				if lhs.isSmallInt() && rhs.isSmallInt() {
					a, b := lhs.smallInt(), rhs.smallInt()
					if in.Op == bytecode.OpInplaceAdd {
						if s := a + b; (s > a) == (b > 0) {
							regs[in.A] = MakeInt(s)
							break
						}
					} else if in.Op == bytecode.OpInplaceSubtract {
						if s := a - b; (s < a) == (b > 0) {
							regs[in.A] = MakeInt(s)
							break
						}
					}
					base := in.Op
					if base >= bytecode.OpInplaceAdd {
						base -= bytecode.OpInplaceAdd - bytecode.OpAdd
					}
					done := true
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
								regs[in.A] = MakeInt(z)
							} else if negative && lo == 1<<63 {
								regs[in.A] = MakeInt(math.MinInt64)
							} else {
								done = false
							}
						} else {
							done = false
						}
					case bytecode.OpAnd:
						regs[in.A] = MakeInt(a & b)
					case bytecode.OpOr:
						regs[in.A] = MakeInt(a | b)
					case bytecode.OpXor:
						regs[in.A] = MakeInt(a ^ b)
					case bytecode.OpRemainder:
						if a >= 0 && b > 0 {
							regs[in.A] = MakeInt(a % b)
						} else {
							done = false
						}
					default:
						done = false
					}
					if done {
						break
					}
				}
				res, handled := quietFloatArith(in.Op, lhs, rhs)
				if !handled {
					res, handled = quietBinaryOp(ts, in.Op, lhs, rhs)
				}
				if !handled {
					res = binaryOps[in.Op-bytecode.OpAdd](ts, lhs, rhs)
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpLt, bytecode.OpLtIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() < rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() < rhs.inlineFloat())
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_LT)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpLe, bytecode.OpLeIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() <= rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() <= rhs.inlineFloat())
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_LE)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpEq, bytecode.OpEqIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() == rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() == rhs.inlineFloat())
				} else if lhs.O.ObType == &PyUnicode_Type && rhs.O.ObType == &PyUnicode_Type {
					// COMPARE_OP_STR
					res = PyBool_FromLong(unicode_eq(asStr(lhs), asStr(rhs)))
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_EQ)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpNe, bytecode.OpNeIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() != rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() != rhs.inlineFloat())
				} else if lhs.O.ObType == &PyUnicode_Type && rhs.O.ObType == &PyUnicode_Type {
					// COMPARE_OP_STR
					res = PyBool_FromLong(!unicode_eq(asStr(lhs), asStr(rhs)))
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_NE)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpGt, bytecode.OpGtIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() > rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() > rhs.inlineFloat())
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_GT)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpGe, bytecode.OpGeIntJump: // COMPARE_OP
				lhs, rhs := regs[in.B], regs[in.C]
				var res Value
				if lhs.isSmallInt() && rhs.isSmallInt() {
					// COMPARE_OP_INT
					res = PyBool_FromLong(lhs.smallInt() >= rhs.smallInt())
				} else if lhs.O == floatObject && rhs.O == floatObject {
					res = PyBool_FromLong(lhs.inlineFloat() >= rhs.inlineFloat())
				} else {
					res = richCompareSlow(ts, lhs, rhs, Py_GE)
					if res.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 && PyBool_Check(res) {
					next := instrAt(instrs, pc+1)
					// An exact bool needs no truth conversion. Running the
					// adjacent branch here avoids one dispatch; it cannot raise
					// or have another observable effect. (A rich comparison may
					// return an object whose __bool__ does have one.)
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpIs, bytecode.OpIsNot: // IS_OP
				res := PyBool_FromLong(Is(regs[in.B], regs[in.C]) != (in.Op == bytecode.OpIsNot))
				regs[in.A] = res
				if in.Flags&bytecode.InstrFlagFusedBranch != 0 {
					next := instrAt(instrs, pc+1)
					// Identity comparisons always produce an exact bool, so the
					// adjacent conditional branch can run here with no truth
					// conversion or other observable effect.
					if Is(res, Py_True) == (next.Op == bytecode.OpJumpIfTrue) {
						pc = int(next.B)
					} else {
						pc += 2
					}
					continue
				}

			case bytecode.OpIn, bytecode.OpNotIn: // CONTAINS_OP
				// Read before the call: __contains__ can set a trace function
				// or the events of a tool, which put another operation there.
				negated := in.Op == bytecode.OpNotIn
				res, handled := quietContains(ts, regs[in.B], regs[in.C])
				if !handled {
					res = PySequence_Contains(ts, regs[in.C], regs[in.B])
				}
				if res < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong((res != 0) != negated)

			case bytecode.OpJump:
				// A backward OpJump is JUMP_BACKWARD_NO_INTERRUPT, which has
				// no JUMP event.
				if runsGeneric(code, instrs) && int(in.A) > pc {
					dest := monitoringJump(ts, frame, PY_MONITORING_EVENT_JUMP, pc, int(in.A))
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					pc = dest
				} else {
					pc = int(in.A)
				}
				continue

			case opJumpBackwardAOT, opStartAOT:
				// orochi: compiled code can take the frame here (aot_loop.go).
				pc = aotRunFrame(ts, frame, code, pc)
				if pc < 0 {
					pc = frame.instrPtr
					goto fail
				}
				continue

			case bytecode.OpJumpBackward: // JUMP_BACKWARD
				if ts.evalBreaker() {
					if _Py_HandlePendingStep(ts) != 0 {
						goto fail
					}
				}
				if runsGeneric(code, instrs) {
					dest := monitoringJump(ts, frame, PY_MONITORING_EVENT_JUMP, pc, int(in.A))
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					pc = dest
				} else {
					pc = int(in.A)
				}
				continue

			case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse: // TO_BOOL, POP_JUMP_IF_TRUE/FALSE
				ifTrue := in.Op == bytecode.OpJumpIfTrue // before __bool__, as for OpNotIn
				cond := regs[in.A]
				var truth bool
				switch {
				case Is(cond, Py_True):
					truth = true
				case Is(cond, Py_False), Is(cond, Py_None):
					truth = false
				default:
					noteTruth(ts, Py_TYPE(cond))
					err := PyObject_IsTrue(ts, cond)
					if err < 0 {
						goto fail
					}
					truth = err != 0
				}
				if hasMonitoring(ts, code) {
					dest := monitoringJumpOnTruth(ts, frame, pc, in, truth == ifTrue)
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					pc = dest
				} else if truth == ifTrue {
					pc = int(in.B)
				} else {
					pc++
				}
				continue

			case bytecode.OpJumpIfNone: // POP_JUMP_IF_NONE
				if Is(regs[in.A], Py_None) {
					if runsGeneric(code, instrs) {
						dest := monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, int(in.B),
							in.Flags&bytecode.InstrFlagJumpAfterTaken != 0)
						if dest < 0 {
							pc = ^dest
							mode = loopUnwind
							goto handle
						}
						pc = dest
					} else {
						pc = int(in.B)
					}
					continue
				}
				if runsGeneric(code, instrs) {
					dest := monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_LEFT, pc, pc+1,
						in.Flags&bytecode.InstrFlagJumpAfterNotTaken != 0)
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					if dest != pc+1 {
						pc = dest
						continue
					}
				}

			case bytecode.OpJumpIfNotNone: // POP_JUMP_IF_NOT_NONE
				if !Is(regs[in.A], Py_None) {
					if runsGeneric(code, instrs) {
						dest := monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, int(in.B),
							in.Flags&bytecode.InstrFlagJumpAfterTaken != 0)
						if dest < 0 {
							pc = ^dest
							mode = loopUnwind
							goto handle
						}
						pc = dest
					} else {
						pc = int(in.B)
					}
					continue
				}
				if runsGeneric(code, instrs) {
					dest := monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_LEFT, pc, pc+1,
						in.Flags&bytecode.InstrFlagJumpAfterNotTaken != 0)
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					if dest != pc+1 {
						pc = dest
						continue
					}
				}

			case bytecode.OpGetIter: // GET_ITER
				iter := iterGenerator(ts, regs[in.B:in.B+1])
				if iter.IsNULL() {
					if iter = PyObject_GetIter(ts, regs[in.B]); iter.IsNULL() {
						goto fail
					}
				}
				if iterFillsList(code, pc) {
					listMakeRoom(regs[code.code[pc-1].A], iter)
				}
				regs[in.A] = iter

			case bytecode.OpForIter, bytecode.OpForIterRange, bytecode.OpForIterList, bytecode.OpForIterTuple,
				bytecode.OpForIterEnumerate, bytecode.OpForIterZip: // FOR_ITER
				iter := regs[in.B]
				if iterKind(in) != cacheForOther && !runsGeneric(code, instrs) {
					noteForIter(code, pc, iter)
				}
				if in.Flags&bytecode.InstrFlagForIterUnpack != 0 {
					if took, ended := forIterUnpack(ts, iter, in, instrAt(instrs, pc+1), regs); took {
						if !ended {
							// The items are in the unpacking's registers.
							pc += 2
							continue
						}
						if PyErr_Occurred(ts) != nil {
							if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
								goto fail
							}
							// The iterator may have turned a tool on.
							if ts.monitoringActive && monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, pc) != 0 {
								goto fail
							}
							PyErr_Clear(ts)
						}
						dest := int(in.C)
						if hasMonitoring(ts, code) {
							if dest = monitoringJump(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, dest); dest < 0 {
								pc = ^dest
								mode = loopUnwind
								goto handle
							}
						}
						pc = dest
						continue
					}
				}
				// The driver's own call is for the generators evalFast leaves
				// to it: one already executing, at the recursion limit, or
				// with the eval breaker set.
				inlined := false // whether CPython runs the generator's frame inline
				// INSTRUMENTED_FOR_ITER reports BRANCH_LEFT itself: a tool that begins
				// while it runs has none. (POP_ITER reports the other one.)
				branches := runsGeneric(code, instrs) && monitoringEventTools(code, PY_MONITORING_EVENT_BRANCH_LEFT, pc) != 0
				if Py_TYPE(iter).fastIter == fastIterGen {
					if runsGeneric(code, instrs) && (frame.monPending&monPendingWarmup != 0 || monitoringForIterEvents(code)) {
						inlined = monitoringForIterGen(frame, code, pc, iter)
					} else if genFrame := inlineGenFrame(ts, frame, iter, Py_None, true); genFrame != nil {
						if ts.monitoringActive {
							monitoringForIterEnters(frame, code, pc)
						}
						frame = genFrame
						code, instrs, regs, pc = loadFrame(frame)
						if _Py_EnterRecursivePy(ts) {
							mode = loopExitUnwind
							goto handle
						}
						if ts.entryBreaker() {
							var entryFailed bool
							pc, entryFailed = resumeWork(ts, frame, pc)
							instrs = code.code
							if entryFailed {
								mode = loopError
								goto handle
							}
						}
						pc = skipInitialNop(instrAt(instrs, pc), pc)
						continue
					}
				}
				var next Value
				handled := true
				switch Py_TYPE(iter) {
				case &PyListIter_Type:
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
				case &PyRangeIter_Type:
					it := cast[_PyRangeIterObject](iter.O)
					if it.len <= 0 {
						next = NULL
					} else {
						result := it.start
						it.start = result + it.step
						it.len--
						next = PyLong_FromLong(result)
					}
				default:
					next, handled = quietIterNext(ts, iter)
				}
				if !handled {
					fn := Py_TYPE(iter).TpIternext
					if fn == nil {
						PyErr_Format(ts, PyExc_TypeError, "'%.100s' object is not an iterator", Py_TYPE(iter).TpName)
						goto fail
					}
					next = fn(ts, iter)
				}
				if next.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
							goto fail
						}
						if ts.monitoringActive && !inlined && monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, pc) != 0 {
							goto fail
						}
						if !inlined {
							PyErr_Clear(ts)
						}
					}
					if inlined && monitoringEndForIterGen(ts, frame, pc) != 0 {
						goto fail
					}
					// iterator ended normally
					if hasMonitoring(ts, code) {
						dest := monitoringJump(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, int(in.C))
						if dest < 0 {
							pc = ^dest
							mode = loopUnwind
							goto handle
						}
						pc = dest
					} else {
						pc = int(in.C)
					}
					continue
				}
				if branches {
					// The callback comes before the store in C, and a jump of
					// its own leaves the item out.
					n, at := ts.holdResult(next), frame.instrPtr
					dest := monitoringJump(ts, frame, PY_MONITORING_EVENT_BRANCH_LEFT, pc, pc+1)
					ts.dropResults(n)
					if dest < 0 {
						pc = ^dest
						mode = loopUnwind
						goto handle
					}
					if dest != pc+1 || frame.instrPtr != at { // the jump can go to pc+1 too
						monitoringForgetStore(frame)
						pc = dest
						continue
					}
				}
				regs[in.A] = next

			case bytecode.OpGetYieldFromIter: // GET_YIELD_FROM_ITER
				iterable := regs[in.B]
				if PyCoro_CheckExact(iterable) {
					// `iterable` is a coroutine
					if code.coFlags&(CO_COROUTINE|CO_ITERABLE_COROUTINE) == 0 {
						// and it is used in a 'yield from' expression of a
						// regular generator.
						PyErr_SetString(ts, PyExc_TypeError,
							"cannot 'yield from' a coroutine object in a non-coroutine generator")
						goto fail
					}
					regs[in.A] = iterable
				} else if PyGen_CheckExact(iterable) {
					regs[in.A] = iterable
				} else {
					// `iterable` is not a generator.
					iter := iterGenerator(ts, regs[in.B:in.B+1])
					if iter.IsNULL() {
						if iter = PyObject_GetIter(ts, iterable); iter.IsNULL() {
							goto fail
						}
					}
					switch Py_TYPE(iterable) {
					case &PyList_Type, &PyTuple_Type, &PyUnicode_Type, &PyBytes_Type:
						iter.N = virtualIterator
					}
					regs[in.A] = iter
				}

			case bytecode.OpGetAIter: // GET_AITER
				iter := _PyEval_GetAIter(ts, regs[in.B])
				if iter.IsNULL() {
					goto fail
				}
				regs[in.A] = iter

			case bytecode.OpGetANext: // GET_ANEXT
				if aiter := regs[in.B]; PyAsyncGen_CheckExact(aiter) {
					if async_gen_init_hooks(ts, _PyGen_CAST(aiter)) != 0 {
						goto fail
					}
					aiter.N = anextInit
					regs[in.A] = aiter
					if ts.monitoringActive {
						anextAwaitable(&regs[in.A])
					}
					break
				}
				awaitable := _PyEval_GetANext(ts, regs[in.B])
				if awaitable.IsNULL() {
					goto fail
				}
				regs[in.A] = awaitable

			case bytecode.OpGetAwaitable: // GET_AWAITABLE
				iter := _PyEval_GetAwaitable(ts, regs[in.B], int(in.C))
				if iter.IsNULL() {
					goto fail
				}
				regs[in.A] = iter

			case bytecode.OpEndAsyncFor: // END_ASYNC_FOR
				exc := regs[in.A]
				if !PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_StopAsyncIteration)) {
					PyErr_SetRaisedException(ts, exc)
					monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RERAISE, pc)
					mode = loopUnwind
					goto handle
				}
				regs[in.A] = NULL

			case bytecode.OpCallPySimple, bytecode.OpCallPyGeneral: // adaptive CALL_PY_EXACT_ARGS, CALL_PY_GENERAL
				base := int(in.B)
				callable := regs[base]
				nargs := int(in.C)
				c := cacheOf(code, in)
				args0 := base + 2
				positional := nargs
				if !regs[base+1].IsNULL() {
					args0 = base + 1
					positional = nargs + 1
				} else if Py_IS_TYPE(callable, &PyMethod_Type) {
					// CALL_BOUND_METHOD_*: see evalFast.
					m := asMethod(callable)
					regs[base+1] = m.imSelf
					callable = m.imFunc
					regs[base] = callable
					args0 = base + 1
					positional = nargs + 1
				}
				hit := false
				generalHit := false
				var fn *PyFunctionObject
				var callcode *PyCodeObject
				if in.Op == bytecode.OpCallPySimple && Py_IS_TYPE(callable, &PyFunction_Type) {
					fn = asFunction(callable)
					callcode = fn.funcCode
					hit = callcode.coExactArgs == int32(positional)
				}
				if !hit && (c.kind == cacheCallPyGeneral || c.kind == cacheCallPyGeneralCells) && Py_IS_TYPE(callable, &PyFunction_Type) {
					generalFn := asFunction(callable)
					generalAux := (*pythonCallGeneralCache)(c.owner.pointer())
					generalHit = c.entry.is(unsafe.Pointer(generalFn.funcCode)) && positional == int(c.index) && pythonCallGeneralStateCurrent(generalFn, generalAux)
					if generalHit {
						// CALL_PY_GENERAL. A refused push (pending work, the
						// recursion limit) is no guard failure: the generic
						// call below owns those cases.
						if newFrame := pushGeneralCall(ts, frame, c, pc, regs, callable, args0, positional, nil); newFrame != nil {
							frame = newFrame
							code = cast[PyCodeObject](frame.fExecutable)
							instrs = code.code
							regs = frame.localsplus
							pc = skipInitialNop(instrAt(instrs, frame.instrPtr), frame.instrPtr)
							continue
						}
					}
				}
				if hit {
					framestressBeforeCall(ts)
					frame = pushExactCall(ts, fn, regs[args0:args0+positional], frame)
					ts.currentFrame = frame
					code = callcode
					instrs = code.code
					regs = frame.localsplus
					pc = frame.instrPtr
					ts.pyRecursionRemaining--
					if ts.pyRecursionRemaining < 0 && _Py_CheckRecursiveCallPy(ts) != 0 {
						mode = loopExitUnwind
						goto handle
					}
					if ts.entryBreaker() {
						var entryFailed bool
						pc, entryFailed = resumeWork(ts, frame, pc)
						instrs = code.code
						if entryFailed {
							goto fail
						}
					}
					pc = skipInitialNop(instrAt(instrs, pc), pc)
					continue
				} else if !generalHit {
					if callPySimpleMiss(ts, frame, code, pc, regs, callable, args0, positional) {
						continue
					}
				}
				fallthrough

			case bytecode.OpCallNative: // adaptive CALL_BUILTIN_*, CALL_METHOD_DESCRIPTOR_*, ...
				if in.Op == bytecode.OpCallNative {
					switch driveNativeCall(ts, frame, code, in, pc, regs) {
					case callSiteDone:
						pc++
						continue
					case callSiteRetry:
						continue
					case callSiteFail:
						goto fail
					}
				}
				fallthrough

			case bytecode.OpCallLen: // adaptive CALL_LEN
				if in.Op == bytecode.OpCallLen {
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
						default:
							fastLen = false
						}
						if tp := Py_TYPE(arg); !fastLen && tp.SqLength != nil && tp.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
							// What builtin_len does for it. The __len__ of
							// the referent of a proxy can change this
							// instruction: it is read before.
							a := in.A
							framestressBeforeCall(ts)
							if n = tp.SqLength(ts, arg); n < 0 {
								goto fail
							}
							regs[a] = MakeInt(int64(n))
							pc++
							continue
						}
						if fastLen {
							framestressBeforeCall(ts)
							regs[in.A] = MakeInt(int64(n))
							// CALL_LEN has no _CHECK_PERIODIC (bytecodes.c).
							pc++
							continue
						}
						noteLength(ts, Py_TYPE(arg))
						// A len call of another argument type is still a guard hit;
						// the generic entry owns its protocol and error messages,
						// and leaves out CALL's periodic check (callLenHit).
					} else {
						// A sweep can drop the strong builtin reference and leave
						// the specialized instruction behind. A still-valid len
						// call refills that entry without a miss; any other call
						// is a failure of the guard the opcode records.
						swept := c.kind == cacheEmpty
						if !(swept && builtinLenCallable(callable) && positional == 1) {
							noteSimpleCallMiss(code, pc)
						}
						if c.kind != cacheCallPySimpleMegamorphic && builtinLenCallable(callable) && positional == 1 {
							fillLenCallCache(ts, code, pc, callable, positional)
							continue
						}
					}
				}
				fallthrough

			case bytecode.OpCallKw: // CALL_KW
				// CALL_KW_PY and its specialization (evalFast takes the hits
				// of a callee without cells), in a case of its own so that
				// the generic call below keeps its registers. The cases above
				// fall through here into the generic call.
				if in.Op == bytecode.OpCallKw && cacheOf(code, in).kind != cacheCallPySimpleMegamorphic && !runsGeneric(code, instrs) {
					if newFrame := callKwSite(ts, frame, code, pc, in, regs); newFrame != nil {
						frame = newFrame
						code = cast[PyCodeObject](frame.fExecutable)
						instrs = code.code
						regs = frame.localsplus
						pc = skipInitialNop(instrAt(instrs, frame.instrPtr), frame.instrPtr)
						continue
					}
				}
				fallthrough

			case bytecode.OpCall: // CALL, and CALL_KW
				// instrAt is a pointer into the instruction array, which
				// adaptive specialization below rewrites. The periodic checks
				// must use the operation dispatched here, not the rewritten
				// operation visible through in later. OpCallLen and
				// OpCallPySimple are externally CALL: a fallback through this
				// generic path keeps CALL's periodic check, but for a hit of
				// CALL_LEN, which has none (bytecodes.c), of an argument whose
				// length the case of OpCallLen does not take itself.
				plainCall := in.Op == bytecode.OpCall || in.Op == bytecode.OpCallPySimple || in.Op == bytecode.OpCallPyGeneral || in.Op == bytecode.OpCallNative ||
					in.Op == bytecode.OpCallLen && !callLenHit(code, pc, in, regs)
				framestressBeforeCall(ts)
				base := int(in.B)
				callable := regs[base]
				nargs := int(in.C)
				var kwnames *TupleObject
				if in.Op == bytecode.OpCallKw {
					kwnames = asTuple(regs[base+2+nargs])
				}
				// _MAYBE_EXPAND_METHOD
				if Py_IS_TYPE(callable, &PyMethod_Type) && regs[base+1].IsNULL() {
					m := asMethod(callable)
					regs[base+1] = m.imSelf
					callable = m.imFunc
					regs[base] = callable
				}
				args := regs[base+2 : base+2+nargs]
				if !regs[base+1].IsNULL() {
					args = regs[base+1 : base+2+nargs]
				}
				positional := len(args)
				if kwnames != nil {
					positional -= len(kwnames.ObItem)
				}
				if in.Op == bytecode.OpCall && cacheOf(code, in).kind == cacheEmpty && !runsGeneric(code, instrs) {
					fillEmptyCallSite(ts, frame, code, pc, regs, callable, args, positional)
					// orochi: a site that calls compiled code now
					// (CALL_PY_AOT, aot.go) runs again, so that its first
					// call is compiled too.
					if cacheOf(code, in).kind == cacheCallPyAOT {
						continue
					}
				}

				// Check if the call can be inlined or not
				if Py_IS_TYPE(callable, &PyFunction_Type) {
					fn := asFunction(callable)
					if fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
						if code := fn.funcCode; aotHasEntry(code) && (kwnames != nil || positional != code.coArgcount || !code.coSimpleCall) {
							if res, entered := aotEnterBound(ts, frame, pc, fn, args, kwnames); entered {
								if res.IsNULL() {
									goto fail
								}
								regs[in.A] = res
								pc++
								continue
							}
						}
						var newFrame *_PyInterpreterFrame
						if kwnames == nil {
							callcode := fn.funcCode
							if positional == callcode.coArgcount && callcode.coSimpleCall {
								if aotHasEntry(callcode) {
									if res, entered := aotEnterGeneric(ts, frame, pc, fn, args); entered {
										if res.IsNULL() {
											goto fail
										}
										regs[in.A] = res
										pc++
										continue
									}
								}
								// A site that was given up gets the form that needs no
								// cache, for the exact functions among those that it
								// calls.
								if in.Op == bytecode.OpCall && cacheOf(code, in).kind == cacheCallPySimpleMegamorphic && callcode.coExactArgs >= 0 && !runsGeneric(code, instrs) {
									code.code[pc].Op = bytecode.OpCallPySimple
								}
								newFrame = pushExactCall(ts, fn, args[:positional], frame)
							} else if simpleFrame, ok := _PyEvalFramePushAndInitSimple(ts, fn, args, positional, frame); ok {
								newFrame = simpleFrame
							} else if variadicCallee(callable) {
								newFrame = pushPositional(ts, fn, args, nil, frame)
							}
						}
						if newFrame == nil {
							var locals Value
							if fn.funcCode.coFlags&CO_OPTIMIZED == 0 {
								locals = fn.funcGlobals.value()
							}
							newFrame = _PyEvalFramePushAndInit(ts, fn, locals, args, positional, kwnames, frame)
							if newFrame == nil {
								goto fail
							}
						}
						frame = newFrame
						ts.currentFrame = frame
						// start_frame
						code = cast[PyCodeObject](frame.fExecutable)
						instrs = code.code
						regs = frame.localsplus
						pc = frame.instrPtr
						ts.pyRecursionRemaining--
						if ts.pyRecursionRemaining < 0 && _Py_CheckRecursiveCallPy(ts) != 0 {
							mode = loopExitUnwind
							goto handle
						}
						// The RESUME of the new frame (RESUME_AT_FUNC_START):
						// _CHECK_PERIODIC_IF_NOT_YIELD_FROM.
						if ts.entryBreaker() {
							var entryFailed bool
							pc, entryFailed = resumeWork(ts, frame, pc)
							instrs = code.code
							if entryFailed {
								goto fail
							}
						}
						pc = skipInitialNop(instrAt(instrs, pc), pc)
						continue
					}
				}
				// A call that reports C_RETURN or C_RAISE runs the generic call
				// below: the shortcuts between here and there have no events.
				if runsGeneric(code, instrs) && monitoringCCallInfo(ts, frame, pc, base) {
					goto genericCall
				}
				// CALL_ALLOC_AND_ENTER_INIT: construct an ordinary object and
				// enter a Python __init__ frame without a second interpreter-loop
				// invocation. The NULL self slot of the class call becomes the
				// first argument of __init__, so no argument array is copied.
				// get_init_for_simple_managed_python_class also requires
				// tp_alloc == PyType_GenericAlloc: here it always is, since
				// TypeObject has no tp_alloc and object_new allocates with
				// PyType_GenericAlloc, as this path does.
				// A method object whose function is a class has put its self there,
				// which is the first argument of the class.
				if PyType_Check(callable) && regs[base+1].IsNULL() && isFunc(Py_TYPE(callable).TpCall, type_tp_call) {
					t := asType(callable)
					fn := t.init
					if fn == nil && isFunc(t.TpInit, slot_tp_init) && isFunc(t.TpNew, object_new) {
						fn = initOfClass(ts, t)
					}
					if fn != nil && fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
						obj := PyType_GenericAlloc(ts, t, 0)
						if obj.IsNULL() {
							goto fail
						}
						regs[base+1] = obj
						initArgs := regs[base+1 : base+2+nargs]
						if aotHasEntry(fn.funcCode) {
							if res, entered := aotEnterInit(ts, frame, pc, fn, initArgs, kwnames); entered {
								if res.IsNULL() {
									goto fail
								}
								regs[in.A] = res
								pc++
								continue
							}
						}
						initPositional := len(initArgs)
						if kwnames != nil {
							initPositional -= len(kwnames.ObItem)
						}
						var newFrame *_PyInterpreterFrame
						if kwnames == nil {
							if simpleFrame, ok := _PyEvalFramePushAndInitSimple(ts, fn, initArgs, initPositional, frame); ok {
								newFrame = simpleFrame
							} else if ordinaryCode(fn.funcCode) {
								newFrame = pushPositional(ts, fn, initArgs, nil, frame)
							}
						}
						if newFrame == nil {
							var locals Value
							if fn.funcCode.coFlags&CO_OPTIMIZED == 0 {
								locals = fn.funcGlobals.value()
							}
							newFrame = _PyEvalFramePushAndInit(ts, fn, locals, initArgs, initPositional, kwnames, frame)
							if newFrame == nil {
								goto fail
							}
						}
						newFrame.setInitObj(obj)
						frame = newFrame
						ts.currentFrame = frame
						code, instrs, regs, pc = loadFrame(frame)
						if _Py_EnterRecursivePy(ts) {
							mode = loopExitUnwind
							goto handle
						}
						if ts.entryBreaker() {
							var entryFailed bool
							pc, entryFailed = resumeWork(ts, frame, pc)
							instrs = code.code
							if entryFailed {
								goto fail
							}
						}
						pc = skipInitialNop(instrAt(instrs, pc), pc)
						continue
					}
				}
				// str of an exact immutable str or int is the conversion
				// itself; the exact type constructor cannot be mutated, and
				// its ordinary argument parsing has no observable effect.
				if kwnames == nil && positional == 1 && Is(callable, typeValue(&PyUnicode_Type)) {
					arg := args[0]
					fast := false
					var res Value
					if PyUnicode_CheckExact(arg) {
						res, fast = arg, true
					} else if PyLong_CheckExact(arg) {
						res = long_to_decimal_string(ts, arg)
						if res.IsNULL() {
							goto fail
						}
						fast = true
					}
					if fast {
						// orochi applies this fast path without CPython's adaptive
						// specialization, so it keeps the unspecialized CALL's
						// periodic check. CALL_STR_1 has one in CPython too.
						if !plainCall || !ts.evalBreaker() {
							regs[in.A] = res
						} else if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
							goto fail
						}
						pc++
						continue
					}
				}
				// int of one positional argument is PyNumber_Long of it:
				// the exact immutable type's constructor parses its argument
				// and forwards just so. Neither the parse nor the conversion
				// of the exact type can be mutated.
				if kwnames == nil && positional == 1 && Is(callable, typeValue(&PyLong_Type)) {
					res := PyNumber_Long(ts, args[0])
					if res.IsNULL() {
						goto fail
					}
					if !plainCall || !ts.evalBreaker() {
						regs[in.A] = res
					} else if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
						goto fail
					}
					pc++
					continue
				}
				// Exception classes whose immutable static type uses
				// BaseException's vectorcall can construct directly. This is
				// the same call type_tp_call would make, without the two
				// generic dispatch frames around it.
				if PyType_Check(callable) {
					if vc := asType(callable).TpVectorcall; vc != nil && isFunc(vc, BaseException_vectorcall) {
						res := _Py_CheckFunctionResult(ts, callable, BaseException_vectorcall(ts, callable, args, kwnames), "")
						if res.IsNULL() {
							goto fail
						}
						if !plainCall || !ts.evalBreaker() {
							regs[in.A] = res
						} else if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
							goto fail
						}
						pc++
						continue
					}
				}
				// Builtin functions of the common positional shapes are
				// the calls of the math module, of int and chr and of the
				// other C functions. Calling their method directly skips
				// the vectorcall indirection and its argument-shape
				// dispatch; shape mismatches fall through to the generic
				// vectorcall, which owns every error message. The recursion
				// accounting is the one cfunction_vectorcall performs.
				if kwnames == nil &&
					(Py_IS_TYPE(callable, &PyCFunction_Type) || Py_IS_TYPE(callable, &PyCMethod_Type)) {
					cf := cast[PyCFunctionObject](callable.O)
					ml := cf.mMl
					var res Value
					fast := true
					switch ml.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS | METH_O | METH_KEYWORDS | METH_METHOD | METH_STATIC) {
					case METH_O:
						if positional != 1 {
							fast = false
							break
						}
						if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
							goto fail
						}
						res = ml.MlMeth.(methO)(ts, cf.mSelf, args[0])
						_Py_LeaveRecursiveCallTstate(ts)
					case METH_NOARGS:
						if positional != 0 {
							fast = false
							break
						}
						if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
							goto fail
						}
						res = ml.MlMeth.(methNoargs)(ts, cf.mSelf)
						_Py_LeaveRecursiveCallTstate(ts)
					case METH_FASTCALL:
						if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
							goto fail
						}
						res = ml.MlMeth.(methFastcall)(ts, cf.mSelf, args)
						_Py_LeaveRecursiveCallTstate(ts)
					case METH_FASTCALL | METH_STATIC: // str.maketrans
						if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
							goto fail
						}
						res = ml.MlMeth.(methFastcall)(ts, NULL, args)
						_Py_LeaveRecursiveCallTstate(ts)
					default:
						fast = false
					}
					if fast {
						res = _Py_CheckFunctionResult(ts, callable, res, "")
						if res.IsNULL() {
							goto fail
						}
						if !plainCall || !ts.evalBreaker() {
							regs[in.A] = res
						} else if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
							goto fail
						}
						pc++
						continue
					}
				}
			genericCall:
				// Callable is not a normal Python function. Method
				// descriptors are the common call of exact built-in object
				// methods; calling their selected vectorcall directly skips
				// only the descriptor type's one forwarding call.
				var res Value
				if Py_IS_TYPE(callable, &PyMethodDescr_Type) {
					if direct, ok := callMethodDescrFast(ts, callable, args, kwnames); ok {
						res = direct
					} else {
						res = cast[PyMethodDescrObject](callable.O).vectorcall(ts, callable, args, kwnames)
					}
					res = _Py_CheckFunctionResult(ts, callable, res, "")
				} else {
					res = PyObject_Vectorcall(ts, callable, args, kwnames)
				}
				if res.IsNULL() {
					if runsGeneric(code, instrs) {
						monitoringFinishCCall(ts, frame, pc, true)
					}
					goto fail
				}
				if runsGeneric(code, instrs) && monitoringFinishCCall(ts, frame, pc, false) {
					goto fail
				}
				// _CHECK_PERIODIC, the end of CALL, which a call C inlines
				// leaves out: C inlines the call of any Python function
				// (that of a generator function returns its generator
				// through RETURN_GENERATOR), so orochi's call of a
				// generator function does not reach it either. CALL_KW
				// has none (of its specializations, CALL_KW_NON_PY has).
				if plainCall && ts.evalBreaker() &&
					!(Py_IS_TYPE(callable, &PyFunction_Type) &&
						asFunction(callable).plainVectorcall()) {
					if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
						goto fail
					}
				} else {
					regs[in.A] = res
				}

			case bytecode.OpCallEx: // CALL_FUNCTION_EX
				framestressBeforeCall(ts)
				base := int(in.B)
				fn := regs[base]
				callargs := regs[base+2]
				kwargs := regs[base+3]
				if Py_IS_TYPE(fn, &PyFunction_Type) && asFunction(fn).funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 || Py_IS_TYPE(fn, &PyMethod_Type) {
					if newFrame := callStar(ts, frame, pc, fn, callargs, kwargs); newFrame != nil {
						// CALL_EX_PY
						frame = newFrame
						code = cast[PyCodeObject](frame.fExecutable)
						instrs = code.code
						regs = frame.localsplus
						pc = int(code.coEntry)
						continue
					}
				}
				// _MAKE_CALLARGS_A_TUPLE
				if !PyTuple_CheckExact(callargs) {
					if _Py_Check_ArgsIterable(ts, fn, callargs) < 0 {
						goto fail
					}
					t := PySequence_Tuple(ts, callargs)
					if t.IsNULL() {
						goto fail
					}
					callargs = t
				}
				var kwdict *DictObject
				if !kwargs.IsNULL() {
					kwdict = asDict(kwargs)
				}
				// _DO_CALL_FUNCTION_EX: an exact Python function runs in a
				// frame of this loop (_PyEvalFramePushAndInit_Ex), not in a
				// nested evaluation. Generators and coroutines are made by
				// their function's entry and take the call below.
				if Py_IS_TYPE(fn, &PyFunction_Type) {
					pyfn := asFunction(fn)
					if pyfn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 {
						args := asTuple(callargs).ObItem
						positional := len(args)
						var kwnames *TupleObject
						var newFrame *_PyInterpreterFrame
						if kwdict != nil && kwdict.maUsed != 0 && !aotHasEntry(pyfn.funcCode) && kwargsNameNoParameter(pyfn, kwdict) {
							// The dict, which only this call has, is the
							// **kwargs.
							newFrame = pushFrameWithKwargs(ts, pyfn, args, kwdict, frame)
							if newFrame == nil {
								goto fail
							}
						} else if kwdict != nil && kwdict.maUsed != 0 {
							// The dict's values follow the positional arguments
							// and its keys are the keyword names.
							var stack []Value
							stack, kwnames = _PyStack_UnpackDict(ts, args, kwdict)
							if stack == nil {
								goto fail
							}
							args = stack
						}
						if code := pyfn.funcCode; newFrame == nil && aotHasEntry(code) && (kwnames != nil || positional != code.coArgcount || !code.coSimpleCall) {
							if res, entered := aotEnterBound(ts, frame, pc, pyfn, args, kwnames); entered {
								if res.IsNULL() {
									goto fail
								}
								regs[in.A] = res
								pc++
								continue
							}
						}
						if newFrame == nil && kwnames == nil {
							code := pyfn.funcCode
							if positional == code.coArgcount && code.coSimpleCall && aotHasEntry(code) {
								if res, entered := aotEnterGeneric(ts, frame, pc, pyfn, args); entered {
									if res.IsNULL() {
										goto fail
									}
									regs[in.A] = res
									pc++
									continue
								}
							}
							if simpleFrame, ok := _PyEvalFramePushAndInitSimple(ts, pyfn, args, positional, frame); ok {
								newFrame = simpleFrame
							}
						}
						if newFrame == nil {
							var locals Value
							if pyfn.funcCode.coFlags&CO_OPTIMIZED == 0 {
								locals = pyfn.funcGlobals.value()
							}
							newFrame = _PyEvalFramePushAndInit(ts, pyfn, locals, args, positional, kwnames, frame)
							if newFrame == nil {
								goto fail
							}
						}
						frame = newFrame
						ts.currentFrame = frame
						code, instrs, regs, pc = loadFrame(frame)
						if _Py_EnterRecursivePy(ts) {
							mode = loopExitUnwind
							goto handle
						}
						// The RESUME of the new frame (RESUME_AT_FUNC_START):
						// _CHECK_PERIODIC_IF_NOT_YIELD_FROM.
						if ts.entryBreaker() {
							var entryFailed bool
							pc, entryFailed = resumeWork(ts, frame, pc)
							instrs = code.code
							if entryFailed {
								goto fail
							}
						}
						pc = skipInitialNop(instrAt(instrs, pc), pc)
						continue
					}
				}
				res := PyObject_Call(ts, fn, asTuple(callargs), kwdict)
				if res.IsNULL() {
					if runsGeneric(code, instrs) {
						monitoringFinishCCall(ts, frame, pc, true)
					}
					goto fail
				}
				if runsGeneric(code, instrs) && monitoringFinishCCall(ts, frame, pc, false) {
					goto fail
				}
				// _CHECK_PERIODIC
				if !ts.evalBreaker() {
					regs[in.A] = res
				} else if storeAfterPeriodics(ts, pc, regs, in.A, res) != 0 {
					goto fail
				}

			case bytecode.OpLoadBuildClass: // LOAD_BUILD_CLASS
				var bc Value
				if PyMapping_GetOptionalItem(ts, builtinsValue(frame.fBuiltins), _Py_ID.__build_class__.value(), &bc) < 0 {
					goto fail
				}
				if bc.IsNULL() {
					PyErr_SetString(ts, PyExc_NameError, "__build_class__ not found")
					goto fail
				}
				regs[in.A] = bc

			case bytecode.OpMakeFunction: // MAKE_FUNCTION, SET_FUNCTION_ATTRIBUTE
				fv := PyFunction_New(ts, code.consts[in.B], frame.fGlobals)
				if fv.IsNULL() {
					goto fail
				}
				fn := asFunction(fv)
				r := int(in.C)
				// orochi: C asserts the types of the defaults. For a function with
				// type parameters they are the variables .defaults and .kwdefaults,
				// which frame.f_locals can change. The rare case does the whole
				// rest of the instruction, so that the others keep their values
				// in registers.
				if in.Flags&0x01 != 0 { // MAKE_FUNCTION_DEFAULTS
					d := regs[r]
					if !PyTuple_CheckExact(d) {
						if functionSetAttributes(ts, fv, regs, in) < 0 {
							goto fail
						}
						regs[in.A] = fv
						break
					}
					fn.funcDefaults = asTuple(d)
					r++
				}
				if in.Flags&0x02 != 0 { // MAKE_FUNCTION_KWDEFAULTS
					d := regs[r]
					if !PyDict_CheckExact(d) {
						if functionSetAttributes(ts, fv, regs, in) < 0 {
							goto fail
						}
						regs[in.A] = fv
						break
					}
					fn.funcKwdefaults = asDict(d)
					r++
				}
				if in.Flags&0x04 != 0 { // MAKE_FUNCTION_ANNOTATIONS
					fn.setAnnotations(regs[r])
					r++
				}
				if in.Flags&0x08 != 0 { // MAKE_FUNCTION_CLOSURE
					fn.funcClosure = asTuple(regs[r])
					r++
				}
				if in.Flags&0x10 != 0 { // MAKE_FUNCTION_ANNOTATE
					attr := regs[r]
					fn.setAnnotate(attr)
				}
				regs[in.A] = fv

			case bytecode.OpIntrinsic1: // CALL_INTRINSIC_1
				res := _PyIntrinsics_UnaryFunctions[in.C].fn(ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpIntrinsic2: // CALL_INTRINSIC_2
				res := _PyIntrinsics_BinaryFunctions[in.C].fn(ts, regs[in.B], regs[in.B+1])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpBuildTuple: // BUILD_TUPLE
				regs[in.A] = tupleFromRegs(regs[in.B : in.B+in.C]).value()

			case bytecode.OpBuildList: // BUILD_LIST
				regs[in.A] = listFromRegs(regs[in.B : in.B+in.C]).value()

			case bytecode.OpBuildSet: // BUILD_SET
				set := PySet_New(ts, NULL)
				if set.IsNULL() {
					goto fail
				}
				for _, item := range regs[in.B : in.B+in.C] {
					if set_add_key(ts, asSet(set), item) != 0 { // _PySet_AddTakeRef
						goto fail
					}
				}
				regs[in.A] = set

			case bytecode.OpBuildMap: // BUILD_MAP
				if in.Flags&bytecode.InstrFlagStarStarCall == 0 {
					// A dict display, or a call that is made step by step.
				} else if fn := regs[in.A-3]; Py_IS_TYPE(fn, &PyFunction_Type) && asFunction(fn).funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) == 0 || Py_IS_TYPE(fn, &PyMethod_Type) {
					if newFrame := callStarStar(ts, frame, pc, in, regs); newFrame != nil {
						frame = newFrame
						code = cast[PyCodeObject](frame.fExecutable)
						instrs = code.code
						regs = frame.localsplus
						pc = int(code.coEntry)
						continue
					}
				}
				d := dictFromPairs(ts, regs[in.B:int(in.B)+2*int(in.C)])
				if d.IsNULL() {
					goto fail
				}
				regs[in.A] = d

			case bytecode.OpBuildString: // BUILD_STRING
				s := _PyUnicode_JoinArray(ts, unicode_empty.value(), regs[in.B:in.B+in.C])
				if s.IsNULL() {
					goto fail
				}
				regs[in.A] = s

			case bytecode.OpBuildSlice: // BUILD_SLICE
				step := NULL
				if in.C == 3 {
					step = regs[in.B+2]
				}
				start, stop := regs[in.B], regs[in.B+1]
				slice := PySlice_New(start, stop, step)
				if slice.IsNULL() {
					goto fail
				}
				regs[in.A] = slice

			case bytecode.OpBuildInterpolation: // BUILD_INTERPOLATION
				format := unicode_empty.value()
				if in.Flags&1 != 0 {
					format = regs[in.B+2]
				}
				res := _PyInterpolation_Build(ts, regs[in.B], regs[in.B+1], int(in.Flags>>2), format)
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpBuildTemplate: // BUILD_TEMPLATE
				res := _PyTemplate_Build(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpListAppend: // LIST_APPEND
				if PyList_Append(ts, regs[in.A], regs[in.B]) != 0 {
					goto fail
				}

			case bytecode.OpSetAdd: // SET_ADD
				// gh-154902: user code can rebind __conditional_annotations__
				if !PySet_CheckExact(regs[in.A]) {
					PyErr_Format(ts, PyExc_TypeError,
						"'%T' object is not a set", regs[in.A])
					goto fail
				}
				if set_add_key(ts, asSet(regs[in.A]), regs[in.B]) != 0 { // _PySet_AddTakeRef
					goto fail
				}

			case bytecode.OpMapAdd: // MAP_ADD
				// dict[key] = value
				if PyDict_SetItem(ts, regs[in.A], regs[in.B], regs[in.C]) != 0 {
					goto fail
				}

			case bytecode.OpListExtend: // LIST_EXTEND
				iterable := regs[in.B]
				if list_extend(ts, regs[in.A], iterable).IsNULL() {
					if PyErr_ExceptionMatches(ts, PyExc_TypeError) &&
						Py_TYPE(iterable).TpIter == nil && !PySequence_Check(iterable) {
						PyErr_Clear(ts)
						PyErr_Format(ts, PyExc_TypeError, "Value after * must be an iterable, not %.200s",
							Py_TYPE(iterable).TpName)
					}
					goto fail
				}

			case bytecode.OpSetUpdate: // SET_UPDATE
				if _PySet_Update(ts, regs[in.A], regs[in.B]) < 0 {
					goto fail
				}

			case bytecode.OpDictUpdate: // DICT_UPDATE
				update := regs[in.B]
				if PyDict_Update(ts, regs[in.A], update) < 0 {
					if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
						exc := PyErr_GetRaisedException(ts)
						hasKeys := PyObject_HasAttrWithError(ts, update, _Py_ID.keys.value())
						if hasKeys == 0 {
							PyErr_Format(ts, PyExc_TypeError, "'%T' object is not a mapping", update)
						} else {
							_PyErr_ChainExceptions1(ts, exc)
						}
					}
					goto fail
				}

			case bytecode.OpDictMerge: // DICT_MERGE
				update := regs[in.B]
				var dupkey Value
				if _PyDict_MergeUniq(ts, regs[in.A], update, &dupkey) < 0 {
					_PyEval_FormatKwargsError(ts, regs[in.C], update, dupkey)
					goto fail
				}

			case bytecode.OpConvertValue: // CONVERT_VALUE
				res := conversionFuncs[in.C](ts, regs[in.B])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpFormatSimple: // FORMAT_SIMPLE
				value := regs[in.B]
				// If value is a unicode object, then we know the result of
				// format(value) is value itself. An exact int's empty format
				// is its decimal string; neither conversion can be overridden
				// or have another observable effect.
				if !PyUnicode_CheckExact(value) {
					if PyLong_CheckExact(value) {
						value = long_to_decimal_string(ts, value)
					} else {
						value = PyObject_Format(ts, value, NULL)
					}
					if value.IsNULL() {
						goto fail
					}
				}
				regs[in.A] = value

			case bytecode.OpFormatWithSpec: // FORMAT_WITH_SPEC
				res := PyObject_Format(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpUnpackSequence: // UNPACK_SEQUENCE
				seq := regs[in.B]
				n := int(in.C)
				out := regs[in.A : int(in.A)+n]
				if t, ok := tupleOrListItems(seq); ok && len(t) == n {
					// UNPACK_SEQUENCE_TUPLE, UNPACK_SEQUENCE_LIST
					copy(out, t)
					break
				}
				if _PyEval_UnpackIterable(ts, seq, n, -1, out) == 0 {
					goto fail
				}

			case bytecode.OpUnpackEx: // UNPACK_EX
				before, after := int(in.C)&0xff, int(in.C)>>8
				out := regs[in.A : int(in.A)+before+1+after]
				if _PyEval_UnpackIterable(ts, regs[in.B], before, after, out) == 0 {
					goto fail
				}

			case bytecode.OpReturn: // RETURN_VALUE
				retval := regs[in.A]
				// A constructor frame (CALL_ALLOC_AND_ENTER_INIT) returns the
				// new object in place of None. CPython's _Py_InitCleanup shim
				// frame checks the value in EXIT_INIT_CHECK once __init__ has
				// returned, so the TypeError belongs to the caller, at the
				// call instruction, and __init__'s frame and its handlers are
				// gone: the check follows the frame's removal below.
				badInit := ""
				if frame.initObj != nil {
					if Is(retval, Py_None) {
						retval = objectValue(frame.initObj)
					} else {
						badInit = Py_TYPE(retval).TpName
					}
				}
				_Py_LeaveRecursiveCallPy(ts)
				dying := frame
				frame = dying.previous
				ts.currentFrame = frame
				wasEntry, ofGenerator := dying.isEntry(), dying.ofGenerator()
				rule := dying.takeRule()
				asyncGen := runningAsyncGen(dying)
				if dying.owner == FRAME_OWNED_BY_THREAD && dying.frameObj == nil {
					// Its registers are not cleared here. The next push
					// initializes every frame field but the rare ones
					// (frameRare) and every fast local it does not bind;
					// temporaries are written before they are read. The GC
					// sweep drops the stale references left behind.
					chunk := ts.datastack
					if chunk == nil || chunk.previous != nil && chunk.top == len(dying.localsplus) {
						_PyThreadState_PopFrame(ts, dying)
					} else {
						chunk.top -= len(dying.localsplus)
						popFrameStruct(ts, dying)
					}
				} else {
					_PyEval_FrameClearAndPop(ts, dying)
				}
				if wasEntry {
					_Py_LeaveRecursiveCallTstate(ts)
					return retval
				}
				code = cast[PyCodeObject](frame.fExecutable)
				instrs = code.code
				regs = frame.localsplus
				pc = frame.instrPtr
				if badInit != "" {
					PyErr_Format(ts, PyExc_TypeError, "__init__() should return None, not '%.200s'", badInit)
					goto fail
				}
				if rule != 0 {
					// The end of the instruction that has entered a special method.
					in = instrAt(instrs, pc)
					op := instrBaseOp(code, in, pc)
					if retval = specialResult(ts, frame, rule, op, in, retval); retval.IsNULL() {
						goto fail
					}
					switch op {
					case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
						taken := Is(retval, Py_True) == (op == bytecode.OpJumpIfTrue)
						if hasMonitoring(ts, code) {
							dest := monitoringJumpOnTruth(ts, frame, pc, in, taken)
							if dest < 0 {
								pc = ^dest
								mode = loopUnwind
								goto handle
							}
							pc = dest
						} else if taken {
							pc = int(in.B)
						} else {
							pc++
						}
						continue
					case bytecode.OpNot:
						retval = PyBool_FromLong(!Is(retval, Py_True))
					}
					regs[in.A] = retval
					pc++
					continue
				}
				if ofGenerator {
					// A generator that SEND or FOR_ITER pushed inline completes:
					// SEND continues at its target with the return value, and a
					// return in FOR_ITER ends the loop. Neither makes a
					// StopIteration object.
					parentInstr := instrAt(instrs, pc)
					parentOp := instrBaseOp(code, parentInstr, pc)
					if parentOp == bytecode.OpSend && asyncGen != nil {
						// The end of an async for: StopAsyncIteration, which its
						// END_ASYNC_FOR drops. With no events nothing sees the
						// exception there, so there is none: the frame is as the
						// handler and the END_ASYNC_FOR would leave it.
						anextDone(regs[parentInstr.B])
						if h := get_exception_handler(code, pc); h != nil && !h.Lasti && !ts.monitoringActive {
							if end := &code.code[h.Target]; end.Op == bytecode.OpEndAsyncFor && end.A == h.Reg {
								asyncGen.giClosed = true
								asyncGen.giRunningAsync = false
								asyncgenFinished(ts, asyncGen)
								regs[end.A] = NULL
								pc = int(h.Target) + 1
								continue
							}
						}
						async_gen_unwrap_value(ts, asyncGen, NULL)
						goto fail
					}
					if parentOp == bytecode.OpSend {
						regs[parentInstr.A] = retval
						if ts.monitoringActive && monitorStopIteration(ts, frame, pc, retval) != 0 {
							goto fail
						}
					} else if parentOp != bytecode.OpForIter {
						PyErr_Format(ts, PyExc_SystemError, "orochi: generator returned to %s", parentInstr.Op.String())
						goto fail
					} else if hasMonitoring(ts, code) {
						// END_FOR and POP_ITER have events since the
						// generator began to run.
						if monitoringForIterReturns(ts, frame, pc, retval) != 0 {
							goto fail
						}
						dest := monitoringJump(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, int(parentInstr.C))
						if dest < 0 {
							pc = ^dest
							mode = loopUnwind
							goto handle
						}
						pc = dest
						continue
					}
					pc = int(parentInstr.C)
					continue
				}
				regs[instrs[pc].A] = retval
				pc++
				continue

			case bytecode.OpYield: // YIELD_VALUE
				// NOTE: It's important that YIELD_VALUE never raises an
				// exception! The compiler treats any exception raised here
				// as a failed close() or throw() call.
				gen := frame.gen
				gen.giFrameState = FRAME_SUSPENDED + int8(in.Flags&1)
				retval := regs[in.B]
				// A suspended generator frame is no longer in the thread's
				// frame chain, so the sweep cannot find it. Drop the
				// temporaries dead at suspension here. The common path is
				// only an atomic load of the per-code table and writes to
				// the dead registers; the first use computes it out of line.
				yl := code.yieldLiveness()
				if yl == nil {
					yl = python_compute_yield_liveness_slow(code)
				}
				dead := framestressDeadValue()
				for _, r := range yl.dead[pc] {
					regs[r].O = dead.O
				}
				excState := &gen.giFrame.excState
				ts.excInfo = excState.previous
				excState.previous = nil
				_Py_LeaveRecursiveCallPy(ts)
				genFrame := frame
				frame = genFrame.previous
				ts.currentFrame = frame
				genFrame.previous = nil
				gen.stopped()
				if genFrame.isEntry() {
					// A generator entered from Go (gen_send_ex2) returns the
					// yielded value to its caller.
					genFrame.special &^= frameEntry
					_Py_LeaveRecursiveCallTstate(ts)
					return retval
				}
				// SEND and FOR_ITER resume their own frame here: the yielded
				// value is the instruction's result, and execution falls through.
				code = cast[PyCodeObject](frame.fExecutable)
				instrs = code.code
				regs = frame.localsplus
				pc = frame.instrPtr
				parentInstr := instrAt(instrs, pc)
				if parentOp := instrBaseOp(code, parentInstr, pc); parentOp != bytecode.OpSend && parentOp != bytecode.OpForIter {
					PyErr_Format(ts, PyExc_SystemError, "orochi: generator yielded to %s", parentInstr.Op.String())
					goto fail
				}
				if gen.ObType == &PyAsyncGen_Type && _PyAsyncGenWrappedValue_CheckExact(retval) {
					// The value of an async for (async_gen_asend_result).
					gen.giRunningAsync = false
					anextDone(regs[parentInstr.B])
					regs[parentInstr.A] = cast[_PyAsyncGenWrappedValue](retval.O).agwVal
					pc = int(parentInstr.C)
					continue
				}
				regs[parentInstr.A] = retval
				pc++
				continue

			case bytecode.OpSend: // SEND, END_SEND
				receiver := regs[in.B]
				v := regs[in.A]
				if receiver.N != 0 && receiver.O.ObType == &PyAsyncGen_Type {
					// The awaitable of an async for (anextInit, anextIter).
					// Another async generator has no send().
					receiver = anextResume(ts, &regs[in.B])
				}
				if genFrame := inlineGenFrame(ts, frame, receiver, v, false); genFrame != nil {
					frame = genFrame
					code, instrs, regs, pc = loadFrame(frame)
					if _Py_EnterRecursivePy(ts) {
						mode = loopExitUnwind
						goto handle
					}
					if ts.entryBreaker() {
						var entryFailed bool
						pc, entryFailed = resumeWork(ts, frame, pc)
						instrs = code.code
						if entryFailed {
							mode = loopError
							goto handle
						}
					}
					pc = skipInitialNop(instrAt(instrs, pc), pc)
					continue
				}
				var retval Value
				if Is(v, Py_None) && receiver.O.ObType == &_PyAsyncGenASend_Type && !ts.monitoringActive {
					// orochi: the next value of an async for, without
					// the StopIteration of the iternext.
					switch _PyAsyncGenASend_Send(ts, receiver, NULL, &retval) {
					case PYGEN_RETURN:
						regs[in.A] = retval
						pc = int(in.C)
						continue
					case PYGEN_ERROR:
						goto fail
					}
				} else if Is(v, Py_None) && PyIter_Check(receiver) {
					retval = Py_TYPE(receiver).TpIternext(ts, receiver)
				} else {
					retval = PyObject_CallMethodOneArg(ts, virtualIterable(receiver), _Py_ID.send.value(), v)
				}
				if retval.IsNULL() {
					if _PyGen_FetchStopIterationValue(ts, &retval) == 0 {
						regs[in.A] = retval
						if ts.monitoringActive && (PyGen_Check(receiver) || PyCoro_CheckExact(receiver)) &&
							monitorStopIteration(ts, frame, pc, retval) != 0 {
							goto fail
						}
						pc = int(in.C)
						continue
					}
					goto fail
				}
				regs[in.A] = retval

			case bytecode.OpCleanupThrow: // CLEANUP_THROW
				excValue := regs[in.B]
				if PyErr_GivenExceptionMatches(ts, excValue, typeValue(PyExc_StopIteration)) {
					// orochi: None for a StopIteration that was made without its
					// __init__, as where SEND ends (_PyGen_FetchStopIterationValue).
					// C has NULL there.
					regs[in.A] = orNone(cast[PyStopIterationObject](excValue.O).value)
				} else {
					PyErr_SetRaisedException(ts, excValue)
					monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RERAISE, pc)
					mode = loopUnwind
					goto handle
				}

			case bytecode.OpRaise: // RAISE_VARARGS
				var exc, cause Value
				if in.A >= 0 {
					exc = regs[in.A]
				}
				if in.B >= 0 {
					cause = regs[in.B]
				}
				if do_raise(ts, exc, cause) != 0 {
					monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RERAISE, pc)
					mode = loopUnwind
					goto handle
				}
				goto fail

			case bytecode.OpReraise: // RERAISE
				exc := regs[in.A]
				if ts.heldFrame != nil {
					settleHeldTraceback(ts)
				}
				PyErr_SetRaisedException(ts, exc)
				if in.B >= 0 {
					lasti, _ := longValue(regs[in.B])
					monitoringSetLasti(frame, int(lasti))
				}
				monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RERAISE, pc)
				frame.monPending = 0
				mode = loopUnwind
				goto handle

			case bytecode.OpPushExcInfo: // PUSH_EXC_INFO
				if ts.heldFrame != nil {
					settleHeldTraceback(ts)
				}
				// Read before the write: A is the register of B when nothing
				// needs the exception there any more (a finally clause that
				// ends in raise, return or break).
				exc := regs[in.B].O
				excInfo := ts.excInfo
				if excInfo.excValue != nil {
					regs[in.A] = objectValue(excInfo.excValue)
				} else {
					regs[in.A] = Py_None
				}
				excInfo.excValue = exc

			case bytecode.OpPopExcept: // POP_EXCEPT
				if ts.heldFrame == frame {
					ts.forgetHeldTraceback()
				}
				handled := objectValue(ts.excInfo.excValue)
				excValue := regs[in.A]
				if Is(excValue, Py_None) {
					excValue = NULL
				}
				ts.excInfo.excValue = excValue.O
				// orochi: a handler that ends without raising, while the
				// Run of ts has a cancellation, may have swallowed its
				// interrupt, which is then raised again (cancel.go). A
				// POP_EXCEPT before RERAISE is the clean-up of a handler
				// that raised: the exception goes on.
				if ts.cancel != nil && !handled.IsNULL() &&
					(pc+1 >= len(code.code) || instrBaseOp(code, &code.code[pc+1], pc+1) != bytecode.OpReraise) &&
					_PyThreadState_CancelSwallowed(ts, handled) != 0 {
					goto fail
				}

			case bytecode.OpCheckExcMatch: // CHECK_EXC_MATCH
				right := regs[in.C]
				left := regs[in.B]
				if Is(right, typeValue(Py_TYPE(left))) {
					// The common except clause names the exact class of the
					// instance. That object is necessarily a valid exception
					// class, so neither the validation walk nor the MRO scan
					// can change the answer.
					regs[in.A] = Py_True
					break
				}
				if _PyEval_CheckExceptTypeValid(ts, right) < 0 {
					goto fail
				}
				regs[in.A] = PyBool_FromLong(PyErr_GivenExceptionMatches(ts, left, right))

			case bytecode.OpCheckEgMatch: // CHECK_EG_MATCH
				matchType := regs[in.C]
				if _PyEval_CheckExceptStarTypeValid(ts, matchType) < 0 {
					goto fail
				}
				var match, rest Value
				if _PyEval_ExceptionGroupMatch(ts, frame, regs[in.B], matchType, &match, &rest) < 0 {
					goto fail
				}
				if match.IsNULL() {
					goto fail
				}
				if !Is(match, Py_None) {
					PyErr_SetHandledException(ts, match)
				}
				regs[in.A] = match
				regs[in.A+1] = rest

			case bytecode.OpWithExceptStart: // WITH_EXCEPT_START
				exitFunc := regs[in.B]
				exitSelf := regs[in.B+1]
				val := regs[in.C]
				exc := typeValue(Py_TYPE(val))
				tb := PyException_GetTraceback(val)
				if tb.IsNULL() {
					tb = Py_None
				}
				var res Value
				if exitSelf.IsNULL() {
					res = vectorcallStack(ts, exitFunc, []Value{exc, val, tb}, nil)
				} else {
					res = vectorcallStack(ts, exitFunc, []Value{exitSelf, exc, val, tb}, nil)
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpImportName: // IMPORT_NAME
				// in.Flags is the lazy state of the import: 0, 1 (lazy) or 2
				// (eager by force), IMPORT_NAME's oparg bits 0x01 and 0x02.
				var res Value
				if in.Flags&0x02 == 0 {
					res = _PyEval_LazyImportName(ts, frame, code.nameAt(int(in.B)),
						regs[in.C+1], regs[in.C], int(in.Flags&0x01))
				} else {
					res = _PyEval_ImportName(ts, frame, code.nameAt(int(in.B)), regs[in.C+1], regs[in.C])
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpImportFrom: // IMPORT_FROM
				var res Value
				if PyLazyImport_CheckExact(regs[in.B]) {
					res = _PyEval_LazyImportFrom(ts, frame, regs[in.B], code.nameAt(int(in.C)))
				} else {
					res = _PyEval_ImportFrom(ts, regs[in.B], code.nameAt(int(in.C)))
				}
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpMatchClass: // MATCH_CLASS
				attrs := _PyEval_MatchClass(ts, regs[in.B], regs[in.B+1], int(in.C), regs[in.B+2])
				if attrs.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						goto fail // Error!
					}
					attrs = Py_None // Failure!
				}
				regs[in.A] = attrs

			case bytecode.OpMatchMapping: // MATCH_MAPPING
				regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_MAPPING != 0)

			case bytecode.OpMatchSequence: // MATCH_SEQUENCE
				regs[in.A] = PyBool_FromLong(Py_TYPE(regs[in.B]).TpFlags&Py_TPFLAGS_SEQUENCE != 0)

			case bytecode.OpMatchKeys: // MATCH_KEYS
				res := _PyEval_MatchKeys(ts, regs[in.B], regs[in.C])
				if res.IsNULL() {
					goto fail
				}
				regs[in.A] = res

			case bytecode.OpGetLen: // GET_LEN
				n, ok := quietLength(ts, regs[in.B])
				if !ok {
					n = PyObject_Length(ts, regs[in.B])
					if n < 0 {
						goto fail
					}
				}
				regs[in.A] = MakeInt(int64(n))

			default:
				PyErr_Format(ts, PyExc_SystemError, "orochi: unknown operation %s", in.Op.String())
				goto fail
			}
			pc++
		}
		continue
	fail:
		mode = loopError
		goto handle
	}

handle:
	for {
		switch mode {
		case loopError:
			if ts.unwinds {
				panic_goes_on(ts) // orochi: runtime_unwind.go
			}
			// Double-check exception status.
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_SystemError, "error return without exception set")
			}
			if ts.excFresh {
				ts.excFresh = false
				if !ts.unwinds { // no handler runs then (loopUnwind)
					if next := holdTraceback(ts, frame, cast[PyCodeObject](frame.fExecutable), regs, pc); next >= 0 {
						pc = next
						goto resume
					}
				}
			}
			// Log traceback info.
			if !_PyFrame_IsIncomplete(frame) {
				frame.instrPtr = pc
				if f := _PyFrame_GetFrameObject(frame); f != nil {
					PyTraceBack_Here(ts, f)
				}
			}
			monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, pc)
			mode = loopUnwind

		case loopUnwind:
			// We can't use frame->instr_ptr here, as RERAISE may have
			// set it
			hcode := cast[PyCodeObject](frame.fExecutable)
			h := get_exception_handler(hcode, pc)
			if h == nil || ts.unwinds && !import_undoes(ts, hcode) { // orochi: greenletThread.end
				// No handlers, so exit.
				monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_PY_UNWIND, pc)
				mode = loopExitUnwind
				continue
			}
			if h.Lasti {
				regs[h.Reg+1] = MakeInt(int64(monitoringLasti(frame)))
			}
			if frame.atStore() {
				frame.frameObj.fKeptAt = 0 // the frame goes on
			}
			// Make the raw exception data available to the handler, so
			// a program can emulate the Python main loop.
			regs[h.Reg] = PyErr_GetRaisedException(ts)
			pc = int(h.Target)
			if ts.monitoringActive {
				if monitoringExceptionHandled(ts, frame, pc, int(h.Reg)) != 0 {
					// orochi: CPython looks for the next handler from the
					// instruction before this one, whatever that is: from
					// a raise at the end of a try block it finds this
					// handler again.
					// The callback raised, so the handler does not start:
					// its PUSH_EXC_INFO does not save the handled
					// exception for the POP_EXCEPT of the handler's
					// clean-up, which may run next.
					monitoringNotRun(hcode, regs, pc)
					if in := &monitoringBaseInstructions(hcode)[pc]; in.Op == bytecode.OpPushExcInfo {
						if ts.heldFrame != nil {
							settleHeldTraceback(ts)
						}
						regs[in.A] = Py_None
						if handled := objectValue(ts.excInfo.excValue); !handled.IsNULL() {
							regs[in.A] = handled
						}
					}
					mode = loopUnwind
					continue
				}
			} else {
				frame.instrPtr = pc
				frame.monPending = 0
			}
			// Resume normal execution
			goto resume

		case loopExitUnwind:
			if ts.heldFrame == frame {
				// A trace function has raised where no handler covers the
				// end of a handler.
				settleHeldTraceback(ts)
			}
			_Py_LeaveRecursiveCallPy(ts)
			// GH-99729: We need to unlink the frame *before* clearing it:
			dying := frame
			frame = dying.previous
			ts.currentFrame = frame
			wasEntry := dying.isEntry()
			asyncGen := runningAsyncGen(dying)
			_PyEval_FrameClearAndPop(ts, dying)
			if wasEntry {
				// Restore previous frame and exit
				_Py_LeaveRecursiveCallTstate(ts)
				return NULL
			}
			regs = frame.localsplus
			pc = frame.instrPtr
			if asyncGen != nil {
				// The async for gets the exception (async_gen_asend_result).
				anextDone(regs[cast[PyCodeObject](frame.fExecutable).code[pc].B])
				async_gen_unwrap_value(ts, asyncGen, NULL)
			}
			mode = loopError
		}
	}
}

// functionSetAttributes gives the new function fv the attributes that the
// MakeFunction in names in regs (SET_FUNCTION_ATTRIBUTE), and checks the types
// of the defaults.
//
//go:noinline
func functionSetAttributes(ts *ThreadState, fv Value, regs []Value, in *bytecode.Instr) int {
	fn := asFunction(fv)
	r := int(in.C)
	if in.Flags&0x01 != 0 { // MAKE_FUNCTION_DEFAULTS
		if PyFunction_SetDefaults(ts, fv, regs[r]) < 0 {
			return -1
		}
		r++
	}
	if in.Flags&0x02 != 0 { // MAKE_FUNCTION_KWDEFAULTS
		if PyFunction_SetKwDefaults(ts, fv, regs[r]) < 0 {
			return -1
		}
		r++
	}
	if in.Flags&0x04 != 0 { // MAKE_FUNCTION_ANNOTATIONS
		fn.setAnnotations(regs[r])
		r++
	}
	if in.Flags&0x08 != 0 { // MAKE_FUNCTION_CLOSURE
		fn.funcClosure = asTuple(regs[r])
		r++
	}
	if in.Flags&0x10 != 0 { // MAKE_FUNCTION_ANNOTATE
		fn.setAnnotate(regs[r])
	}
	return 0
}

// resumeWork is what RESUME does at the instruction pc, where frame goes on,
// when the breaker word is set (entryBreaker): the pending work, and with
// monitoring on the instrumentation of the code and its events. It returns the
// instruction to go on at, or, with an exception set, the one that raised it
// and true. The instructions of the code may be other ones after it.
//
//go:noinline
func resumeWork(ts *ThreadState, frame *_PyInterpreterFrame, pc int) (int, bool) {
	code := cast[PyCodeObject](frame.fExecutable)
	if ts.monitoringActive {
		return monitoringResumeAndPending(ts, frame, code, pc)
	}
	if ts.evalBreaker() {
		if at, ok := resumeChecksPeriodic(code, pc); ok {
			frame.instrPtr = at
			if _Py_HandlePendingStep(ts) != 0 {
				return at, true
			}
		}
	}
	return pc, false
}

// resumeChecksPeriodic reports whether the RESUME a frame that starts at pc
// runs first checks the eval breaker (_CHECK_PERIODIC_IF_NOT_YIELD_FROM:
// RESUME_AT_FUNC_START and RESUME_AFTER_YIELD do, the RESUME after the
// yield of a yield from or an await does not), and the index of the
// instruction that stands for that RESUME. orochi: RESUME is no operation
// of its own. The code starts with a NOP at the location of C's first
// RESUME (compiler.go), and a generator resumes after its Yield, which has
// the location of the RESUME after it and, as for throw(), stands for it;
// its Flags&1 marks a yield from or an await.
func resumeChecksPeriodic(code *PyCodeObject, pc int) (int, bool) {
	if pc == int(code.coFirsttraceable) {
		return pc, true
	}
	prev := &code.code[pc-1]
	return pc - 1, instrBaseOp(code, prev, pc-1) == bytecode.OpYield && prev.Flags&1 == 0
}

// skipInitialNop steps over the NOP that carries RESUME's position, which is
// at the index coFirsttraceable (0 to 2): in is the instruction at pc. This is
// not a dispatch optimization of user code: the instruction cannot fail or
// have another effect, and compiler-generated control flow never jumps back
// to it. The caller does it only after the entry eval-breaker check. A NOP
// after a yield at such an index is one without events, which has no effect
// either.
//
// The compiler inlines it in _PyEval_EvalFrameDefault only while it is this
// small.
func skipInitialNop(in *bytecode.Instr, pc int) int {
	if in.Op == bytecode.OpNop && pc <= 2 {
		return pc + 1
	}
	return pc
}

// loadFrame returns what the loop caches of frame: its code, instructions,
// registers and the index of the instruction to run.
func loadFrame(frame *_PyInterpreterFrame) (*PyCodeObject, []bytecode.Instr, []Value, int) {
	code := _PyFrame_GetCode(frame)
	pc := frame.instrPtr
	return code, code.code, frame.localsplus, pc
}

// get_exception_handler returns the handler of the instruction at index,
// or nil.
func get_exception_handler(code *PyCodeObject, index int) *bytecode.Handler {
	table := code.coExceptiontable
	lo, hi := 0, len(table)
	for lo < hi {
		mid := (lo + hi) / 2
		if int(table[mid].End) <= index {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(table) && int(table[lo].Start) <= index && index < int(table[lo].End) {
		return &table[lo]
	}
	return nil
}

// callMethodDescrFast calls a positional method descriptor without the
// vectorcall dispatch layer. It keeps the descriptor's self check and the
// recursion accounting of that layer; argument-shape mismatches return
// ok=false so the ordinary vectorcall raises its exact error.
func callMethodDescrFast(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) (res Value, ok bool) {
	if kwnames != nil && len(kwnames.ObItem) != 0 {
		return NULL, false
	}
	if len(args) == 0 {
		return NULL, false
	}
	md := cast[PyMethodDescrObject](callable.O)
	if !PyObject_TypeCheck(args[0], md.dType) {
		return NULL, false
	}
	ml := md.dMethod
	// str.format's METH_VARARGS tuple is an implementation detail: the
	// format machinery only indexes it and cannot expose it. For the
	// common positional call, lend it a header over the argument registers
	// instead of allocating and copying a tuple. Other VARARGS methods
	// still get a real tuple: their implementations are under no such
	// constraint.
	flags := ml.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS | METH_O | METH_KEYWORDS | METH_METHOD)
	if flags == METH_VARARGS|METH_KEYWORDS && md.dType == &PyUnicode_Type && ml.MlName == "format" &&
		(kwnames == nil || len(kwnames.ObItem) == 0) {
		if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
			return NULL, true
		}
		var argstuple TupleObject
		argstuple.Object.ObType = &PyTuple_Type
		argstuple.ObItem = args[1:]
		argstuple.obHash = -1
		res = do_string_format(ts, args[0], &argstuple, nil)
		_Py_LeaveRecursiveCallTstate(ts)
		return res, true
	}
	switch flags {
	case METH_NOARGS:
		if len(args) != 1 {
			return NULL, false
		}
	case METH_O:
		if len(args) != 2 {
			return NULL, false
		}
	case METH_FASTCALL:
		if kwnames != nil {
			return NULL, false
		}
	case METH_FASTCALL | METH_KEYWORDS:
	default:
		return NULL, false
	}
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL, true
	}
	switch ml.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS | METH_O | METH_KEYWORDS | METH_METHOD) {
	case METH_NOARGS:
		res = ml.MlMeth.(methNoargs)(ts, args[0])
	case METH_O:
		res = ml.MlMeth.(methO)(ts, args[0], args[1])
	case METH_FASTCALL:
		res = ml.MlMeth.(methFastcall)(ts, args[0], args[1:])
	case METH_FASTCALL | METH_KEYWORDS:
		res = ml.MlMeth.(methFastcallKw)(ts, args[0], args[1:], kwnames)
	}
	_Py_LeaveRecursiveCallTstate(ts)
	return res, true
}

// richCompareSlow is the non-small-int and non-exact-float operand path of
// the comparison instructions. It is a call only off their fast paths.
func richCompareSlow(ts *ThreadState, lhs, rhs Value, op int) Value {
	res, handled := quietRichCompare(ts, lhs, rhs, op)
	if handled {
		return res
	}
	return PyObject_RichCompare(ts, lhs, rhs, op)
}

// regLoad and regStore access a validated register without a bounds check.
// bytecode.Validate proves that every register operand of the code is in
// the frame before it runs; the checks would otherwise be two comparisons
// and branches on every operand of every instruction.
// instrAt returns the instruction pc, whose validity bytecode.Validate
// guarantees: every jump target, exception-table target and fused skip is
// in range, and the loop never otherwise leaves the instruction array.
func instrAt(instrs []bytecode.Instr, pc int) *bytecode.Instr {
	return (*bytecode.Instr)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(instrs)), uintptr(pc)*unsafe.Sizeof(bytecode.Instr{})))
}

// instrAfter returns the instruction n after in, which must exist, as for
// instrAt.
func instrAfter(in *bytecode.Instr, n uintptr) *bytecode.Instr {
	return (*bytecode.Instr)(unsafe.Add(unsafe.Pointer(in), n*unsafe.Sizeof(bytecode.Instr{})))
}

// constOf returns the constant i of code, unchecked: bytecode.Validate proves
// the index of every load of a constant.
func constOf(code *PyCodeObject, i int32) *Value {
	return (*Value)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(code.consts)), uintptr(i)*unsafe.Sizeof(Value{})))
}

// hasMonitoring reports whether code can have events after an instruction that
// may have run Python code. A tool that has begun in there has them too: CPython
// reports the branch from an instruction after that one (POP_ITER, or the jump
// behind a TO_BOOL).
func hasMonitoring(ts *ThreadState, code *PyCodeObject) bool {
	return ts.monitoringActive && code.coMonitoring != nil
}

// runsGeneric reports whether the driver's trip runs an instruction that has
// events in its generic form: its opMonitoring case points instrs at the
// generic array of the code (coMonitoring.generic), which is never the code's
// own array. A test of the slice, and not a flag that each trip clears, keeps
// the trips of the other instructions as short as they are with no
// monitoring.
func runsGeneric(code *PyCodeObject, instrs []bytecode.Instr) bool {
	return unsafe.SliceData(instrs) != unsafe.SliceData(code.code)
}

func regLoad(regs []Value, i int32) Value {
	return *(*Value)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(regs)), uintptr(i)*unsafe.Sizeof(Value{})))
}

func regStore(regs []Value, i int32, v Value) {
	*(*Value)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(regs)), uintptr(i)*unsafe.Sizeof(Value{}))) = v
}

// smallSliceBounds unpacks the start and the stop of a slice without step
// when both are None or inline ints. It is the no-error fast case of
// PySlice_Unpack with step None; false means the general slice object path
// must handle a component (bool, an object with __index__, a large int).
func smallSliceBounds(start, stop Value) (int, int, bool) {
	si, so := 0, math.MaxInt
	if !Is(start, Py_None) {
		if !start.isSmallInt() {
			return 0, 0, false
		}
		si = int(start.smallInt())
	}
	if !Is(stop, Py_None) {
		if !stop.isSmallInt() {
			return 0, 0, false
		}
		so = int(stop.smallInt())
	}
	return si, so, true
}

// tupleOrListItems returns the items of an exact tuple or list.
func tupleOrListItems(v Value) ([]Value, bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject {
		return nil, false
	}
	switch v.O.ObType {
	case &PyTuple_Type:
		return asTuple(v).ObItem, true
	case &PyList_Type:
		return asList(v).ObItem, true
	}
	return nil, false
}

// _PyEval_LoadGlobal returns the global or builtin name, raising NameError
// when there is none (CPython's _PyEval_LoadGlobalStackRef).
func _PyEval_LoadGlobal(ts *ThreadState, globals, builtins *DictObject, name Value) Value {
	var namespace Value
	if PyAnyDict_CheckExact(globals.value()) && PyAnyDict_CheckExact(builtins.value()) {
		v, ns := _PyDict_LoadGlobal(ts, globals, builtins, name)
		if v.IsNULL() && PyErr_Occurred(ts) == nil {
			// _PyDict_LoadGlobal() returns NULL without raising an
			// exception if the key doesn't exist
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
		}
		if ns != nil {
			namespace = ns.value()
		}
		if !v.IsNULL() && PyLazyImport_CheckExact(v) {
			v = _PyLazyImport_Reify(ts, v, name, namespace)
		}
		return v
	}
	// Slow-path if globals or builtins is not a dict
	// namespace 1: globals
	var res Value
	namespace = globals.value()
	if PyMapping_GetOptionalItem(ts, globals.value(), name, &res) < 0 {
		return NULL
	}
	if res.IsNULL() {
		// namespace 2: builtins
		namespace = builtinsValue(builtins)
		if PyMapping_GetOptionalItem(ts, namespace, name, &res) < 0 {
			return NULL
		}
		if res.IsNULL() {
			_PyEval_FormatExcCheckArg(ts, PyExc_NameError, NAME_ERROR_MSG, name)
			return NULL
		}
	}
	if PyLazyImport_CheckExact(res) {
		res = _PyLazyImport_Reify(ts, res, name, namespace)
	}
	return res
}

// _PyEvalFramePushAndInitSimple pushes and initializes the frame of the
// common positional call: no keywords, no default or variadic binding and
// no cell or closure setup. Returning false leaves
// the call unchanged for _PyEvalFramePushAndInit.
func _PyEvalFramePushAndInitSimple(ts *ThreadState, fn *PyFunctionObject, args []Value, argcount int, previous *_PyInterpreterFrame) (*_PyInterpreterFrame, bool) {
	code := fn.funcCode
	if argcount != code.coArgcount || code.coKwonlyargcount != 0 ||
		code.coFlags&(CO_VARARGS|CO_VARKEYWORDS|CO_OPTIMIZED) != CO_OPTIMIZED ||
		code.coNcellvars != 0 || code.coNfreevars != 0 {
		return nil, false
	}
	return pushExactCall(ts, fn, args[:argcount], previous), true
}

// pushExactCall pushes the frame of a call of fn from the frame previous that
// binds each of args to its own parameter, where nothing else is to be bound
// (coSimpleCall).
func pushExactCall(ts *ThreadState, fn *PyFunctionObject, args []Value, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	frame := pushCallFrame(ts, fn, previous)
	for i := copy(frame.localsplus, args); i < fn.funcCode.coNlocalsplus; i++ {
		frame.localsplus[i].O = nil
	}
	framestressPoisonFrame(frame)
	return frame
}

// _PyEvalFramePushAndInit pushes a frame that calls fn with the arguments
// args (argcount positional ones, then the values of kwnames).
func _PyEvalFramePushAndInit(ts *ThreadState, fn *PyFunctionObject, locals Value, args []Value, argcount int, kwnames *TupleObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	frame := _PyThreadState_PushFrame(ts, code.coFramesize)
	_PyFrame_Initialize(ts, frame, fn, locals, code, previous)
	if !initializeLocalsSimple(fn, frame.localsplus, args, argcount, kwnames) &&
		initialize_locals(ts, fn, frame.localsplus, args, argcount, kwnames, nil) != 0 {
		clear_thread_frame(ts, frame)
		return nil
	}
	codeReady(ts, code) // the comparison of a keyword may have run other functions
	_PyFrame_MakeCellsAndFreeVars(frame, code, fn)
	framestressPoisonFrame(frame)
	return frame
}

// pushFrameWithKwargs is _PyEvalFramePushAndInit for a call with the positional
// arguments args and kwargs, the dict for the **kwargs of fn
// (kwargsNameNoParameter).
func pushFrameWithKwargs(ts *ThreadState, fn *PyFunctionObject, args []Value, kwargs *DictObject, previous *_PyInterpreterFrame) *_PyInterpreterFrame {
	code := fn.funcCode
	locals := NULL
	if code.coFlags&CO_OPTIMIZED == 0 {
		locals = fn.funcGlobals.value()
	}
	frame := _PyThreadState_PushFrame(ts, code.coFramesize)
	_PyFrame_Initialize(ts, frame, fn, locals, code, previous)
	if initialize_locals(ts, fn, frame.localsplus, args, len(args), nil, kwargs) != 0 {
		clear_thread_frame(ts, frame)
		return nil
	}
	codeReady(ts, code) // the comparison of a keyword may have run other functions
	_PyFrame_MakeCellsAndFreeVars(frame, code, fn)
	framestressPoisonFrame(frame)
	return frame
}

// clear_thread_frame pops frame, a frame of the thread.
func clear_thread_frame(ts *ThreadState, frame *_PyInterpreterFrame) {
	if frame.frameObj == nil {
		if _PyThreadState_PopFrameFast(ts, frame) {
			return
		}
		_PyThreadState_PopFrame(ts, frame)
		return
	}
	_PyFrame_ClearExceptCode(ts, frame)
	_PyThreadState_PopFrame(ts, frame)
}

// clear_gen_frame clears frame, the frame of a generator that finished. Another
// generator can have it afterwards.
func clear_gen_frame(ts *ThreadState, frame *_PyInterpreterFrame) {
	gen := frame.gen
	gen.giFrameState = FRAME_CLEARED
	ts.excInfo = gen.giFrame.excState.previous
	gen_clear_frame(ts, gen)
}

// _PyEval_FrameClearAndPop clears frame and gives it back.
func _PyEval_FrameClearAndPop(ts *ThreadState, frame *_PyInterpreterFrame) {
	if frame.owner == FRAME_OWNED_BY_THREAD {
		clear_thread_frame(ts, frame)
	} else {
		clear_gen_frame(ts, frame)
	}
}
