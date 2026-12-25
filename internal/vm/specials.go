package vm

import (
	"github.com/i2y/orochi/internal/bytecode"
)

// The special methods that instructions enter as a call does. x[i], len(x) and the
// truth of x, where the class of x has a __getitem__, a __len__ or a __bool__ in
// Python, run it in a call of the interpreter loop from the slot function of the
// class. Here the instruction pushes the frame of the method (enterSpecial), evalFast
// goes on in it, and its return ends the instruction by the rule of the frame, which
// says what the instruction makes of the value.
//
// What an instruction enters is a property of the class (specialMethods), not of the
// site, as for the calls of classes (callinit.go): so these instructions have no
// cache and no form. A site that meets many classes hits as one that meets a single
// one, and one that has met a class has lost nothing for lists and dicts, which the
// case of the instruction answers first. The driver, which runs an instruction in
// full, notes the method.

// specialMethods are the Python functions that instructions enter for the objects of
// a class, or for a call of it. One is nil while it is not known. A class forgets
// them with its version tag, and one without a tag has none.
type specialMethods struct {
	item   *PyFunctionObject // __getitem__, for x[i]
	length *PyFunctionObject // __len__, for len()

	// truth is what PyObject_IsTrue runs, __bool__ or __len__, and truthRule the
	// rule for its value.
	truth     *PyFunctionObject
	truthRule uint8
}

// forgetMethods makes t forget its special methods: it has been modified.
func (t *TypeObject) forgetMethods() {
	t.init = nil
	if t.methods != nil {
		*t.methods = specialMethods{}
	}
}

// noSite is the cache of an OpEnterSpecial.
var noSite inlineCache

// pythonMethod returns the special method name of t when it is a Python function,
// which is then called with the object as the first argument and no binding, or nil.
// keep reports whether t may keep it until it is modified: not without a version tag,
// and not when the __eq__ of a key in the dict of a base has modified t during the
// lookup.
func pythonMethod(ts *ThreadState, t *TypeObject, name *StrObject) (fn *PyFunctionObject, keep bool) {
	meth, version := _PyType_LookupAndVersion(ts, t, name)
	if meth.IsNULL() || !Py_IS_TYPE(meth, &PyFunction_Type) {
		return nil, false
	}
	return asFunction(meth), version != 0 && version == t.TpVersionTag
}

// noteMethod returns pythonMethod when t may keep it and it can be entered with n
// arguments, and the special methods of t to note it in, or nil.
func noteMethod(ts *ThreadState, t *TypeObject, name *StrObject, n int32) (*specialMethods, *PyFunctionObject) {
	fn, keep := pythonMethod(ts, t, name)
	if !keep || fn.funcCode.coExactArgs != n {
		return nil, nil
	}
	if t.methods == nil {
		t.methods = new(specialMethods)
	}
	return t.methods, fn
}

// The rules of the frames of special methods: what the instruction that has entered
// one makes of the value that it returns, which is its result when there is no rule.
// evalFast knows the ordinary values, and specialResult all of them.
const (
	ruleLength        = 1 + iota // len(): the value of a __len__
	ruleTruth                    // the truth, of what a __bool__ returns
	ruleTruthOfLength            // the truth, of what a __len__ returns
)

// keepOperands keeps the operands of the instruction that the frame of f runs, if that
// can enter a special method, before a write through f_locals changes a register of
// the frame: what the instruction still does with them when the method returns is done
// with those that it has started with, which C has on its stack. Only the first write
// keeps them, and the entry of a method forgets those of an earlier instruction. That
// the method runs is not asked: it can be on the stack of another thread, or of a
// greenlet that does not run.
func keepOperands(f *PyFrameObject) {
	frame := f.fFrame
	if f.extras != nil && f.extras.operands != nil || frame.instrPtr < 0 || !PyCode_Check(objectValue(frame.fExecutable)) {
		return
	}
	code := cast[PyCodeObject](frame.fExecutable)
	if frame.instrPtr >= len(code.code) {
		return
	}
	in := instrAt(code.code, frame.instrPtr)
	b, c, ok := specialRegisters(instrBaseOp(code, in, frame.instrPtr), in)
	// frame.clear() can have taken the registers.
	if ok && int(max(b, c)) < len(frame.localsplus) {
		f.withExtras().operands = &[2]Value{frame.localsplus[b], frame.localsplus[c]}
	}
}

// specialRegisters returns the registers of the operands of in, an instruction op that
// can enter a special method: the same one twice when it has a single operand. ok is
// false for other instructions, and for len(), which has done with its operand.
func specialRegisters(op bytecode.Op, in *bytecode.Instr) (b, c int32, ok bool) {
	switch op {
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		return in.A, in.A, true
	case bytecode.OpNot, bytecode.OpToBool:
		return in.B, in.B, true
	}
	return 0, 0, false
}

// specialOperands returns the operands with which in, the instruction op of frame, has
// entered a special method.
func specialOperands(frame *_PyInterpreterFrame, op bytecode.Op, in *bytecode.Instr) (b, c Value) {
	if f := frame.frameObj; f != nil && f.extras != nil && f.extras.operands != nil {
		x := f.extras
		b, c = x.operands[0], x.operands[1]
		x.operands = nil
		return b, c
	}
	if rb, rc, ok := specialRegisters(op, in); ok {
		return frame.localsplus[rb], frame.localsplus[rc]
	}
	return NULL, NULL
}

// takeRule returns the rule of frame, or 0, and takes it off.
func (frame *_PyInterpreterFrame) takeRule() uint8 {
	if frame.special&frameRule == 0 {
		return 0
	}
	rule := frame.genSize
	frame.genSize = 0
	frame.special &^= frameRule
	return rule
}

// noteItem has the class t know the __getitem__ that x[i] of its objects enters.
func noteItem(ts *ThreadState, t *TypeObject) {
	if t.methods != nil && t.methods.item != nil || !isFunc(t.MpSubscript, slot_mp_subscript) {
		return
	}
	if m, fn := noteMethod(ts, t, _Py_ID.__getitem__, 2); m != nil {
		m.item = fn
	}
}

// noteLength has the class t know the __len__ that len() of its objects enters.
func noteLength(ts *ThreadState, t *TypeObject) {
	if t.methods != nil && t.methods.length != nil || t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		return
	}
	// PyObject_Size
	if !isFunc(t.SqLength, slot_sq_length) && (t.SqLength != nil || !isFunc(t.MpLength, slot_mp_length)) {
		return
	}
	if m, fn := noteMethod(ts, t, _Py_ID.__len__, 1); m != nil {
		m.length = fn
	}
}

// noteTruth has the class t know the method that the truth of its objects enters.
func noteTruth(ts *ThreadState, t *TypeObject) {
	if t.methods != nil && t.methods.truth != nil || t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		return
	}
	// PyObject_IsTrue
	name, rule := _Py_ID.__len__, uint8(ruleTruthOfLength)
	switch {
	case t.NbBool != nil:
		if !isFunc(t.NbBool, slot_nb_bool) {
			return
		}
		name, rule = _Py_ID.__bool__, ruleTruth
	case t.MpLength != nil:
		if !isFunc(t.MpLength, slot_mp_length) {
			return
		}
	case !isFunc(t.SqLength, slot_sq_length):
		return
	}
	if m, fn := noteMethod(ts, t, name, 1); m != nil {
		m.truth, m.truthRule = fn, rule
	}
}

// enterSpecialOf enters the special method for in, the instruction at pc: x[i], len()
// or one of those that want the truth of an object. evalFast could not come to its one
// call from the cases of these instructions but by a trip through the dispatch, for
// which it made an OpEnterSpecial of in. (A goto to the call would have Go store the
// loop's variables at each dispatch, and one to the switch costs each a jump.)
//
// It pushes the frame as OpCallPySimple does. When the frame needs more, nothing has
// happened. The choice of the method and the push are one function: a call between them
// would save and restore all that they have in registers.
func enterSpecialOf(ts *ThreadState, frame *_PyInterpreterFrame, in *bytecode.Instr, pc int, regs []Value) int {
	in.Op = ts.enterOp
	var fn *PyFunctionObject
	var rule uint8
	var self, arg Value
	n, r := int32(1), in.B
	switch in.Op {
	case bytecode.OpGetItem:
		self, arg, n = regLoad(regs, r), regLoad(regs, in.C), 2
		if m := Py_TYPE(self).methods; m != nil {
			fn = m.item
		}
	case bytecode.OpCallLen:
		if r++; regLoad(regs, r).IsNULL() {
			r++
		}
		self, rule = regLoad(regs, r), ruleLength
		if m := Py_TYPE(self).methods; m != nil {
			fn = m.length
		}
	default:
		if in.Op == bytecode.OpJumpIfTrue || in.Op == bytecode.OpJumpIfFalse {
			r = in.A
		}
		self = regLoad(regs, r)
		if m := Py_TYPE(self).methods; m != nil {
			fn, rule = m.truth, m.truthRule
		}
	}
	if fn == nil {
		return nativeCallMiss
	}
	callcode := fn.funcCode
	chunk, fchunk := ts.datastack, ts.framestack
	if callcode.coExactArgs != n ||
		ts.pyRecursionRemaining <= 0 || callcode.coInline == nil ||
		chunk == nil || chunk.top+callcode.coFramesize >= len(chunk.data) ||
		fchunk == nil {
		return nativeCallRefused
	}
	ftop := uint(fchunk.top)
	if ftop >= frameChunkLen {
		return nativeCallRefused
	}
	if ts.entryBreaker() && !ts.countEntry() {
		return nativeCallRefused
	}
	frame.instrPtr = pc
	if f := frame.frameObj; f != nil && f.extras != nil {
		f.extras.operands = nil
	}
	framestressBeforeCall(ts)
	next := &fchunk.frames[ftop]
	fchunk.top = int(ftop) + 1
	framestressCheckFree(next)
	top := chunk.top + callcode.coFramesize
	locals := chunk.data[chunk.top:top:top]
	chunk.top = top
	if top > chunk.dirty {
		chunk.dirty = top
	}
	globals, builtins := fn.funcGlobals, fn.funcBuiltins
	next.instrPtr = 0
	if rule != 0 {
		next.special, next.genSize = frameRule, rule
	}
	next.fExecutable = &callcode.Object
	next.previous = frame
	next.fFuncobj = &fn.Object
	next.fGlobals = globals
	next.fBuiltins = builtins
	next.localsplus = locals
	ts.currentFrame = next
	locals[0] = self
	if n == 2 {
		locals[1] = arg
	}
	for i := int(n); i < callcode.coNlocalsplus; i++ {
		locals[i].O = nil
	}
	framestressPoisonFrame(next)
	ts.pyRecursionRemaining--
	return nativeCallEntered
}

// specialResult returns what in, the instruction op of frame, makes of res, which the special method that it has entered with rule has returned:
// a length, or True or False. It returns NULL with an exception set for a value that
// is none.
func specialResult(ts *ThreadState, frame *_PyInterpreterFrame, rule uint8, op bytecode.Op, in *bytecode.Instr, res Value) Value {
	b, _ := specialOperands(frame, op, in)
	switch rule {
	case ruleTruth: // slot_nb_bool
		if PyBool_Check(res) {
			return res
		}
		return PyErr_Format(ts, PyExc_TypeError, "%T.__bool__() must return a bool, not %T", b, res)
	}
	n := len_result_as_ssize_t(ts, res)
	if n < 0 {
		return NULL
	}
	if rule == ruleTruthOfLength {
		return PyBool_FromLong(n != 0)
	}
	return MakeInt(int64(n))
}

// monitoringJumpOnTruth goes on after in, the jump on the truth of a value at pc,
// which is taken or not, with its BRANCH event: it returns the next instruction, or
// the complement of one at which an exception of the callback is raised.
func monitoringJumpOnTruth(ts *ThreadState, frame *_PyInterpreterFrame, pc int, in *bytecode.Instr, taken bool) int {
	if taken {
		return monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_RIGHT, pc, int(in.B), in.Flags&bytecode.InstrFlagJumpAfterTaken != 0)
	}
	return monitoringBranch(ts, frame, PY_MONITORING_EVENT_BRANCH_LEFT, pc, pc+1, in.Flags&bytecode.InstrFlagJumpAfterNotTaken != 0)
}
